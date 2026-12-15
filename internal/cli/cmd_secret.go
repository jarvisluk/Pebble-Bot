package cli

import (
	"bot-hub/internal/pebbleapi"
	"bot-hub/internal/secretstore"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

type stringSliceFlag []string

func (s *stringSliceFlag) String() string { return strings.Join(*s, ",") }
func (s *stringSliceFlag) Set(v string) error {
	*s = append(*s, v)
	return nil
}
func runSecretCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintln(stdout, `Usage:
  pebble secret request --label <title> [--reason <text>] [--preset website_login|terminal_secret|otp|api_token] [--delivery file|secretRef] [--node <id>] [--url <url>] [--placeholder <text>] [--multiline] [--fields-json <json>] [--ttl-sec N] [--timeout-sec N] [--value <raw>] [--client-request-id <id>]
  pebble secret revoke <secretId>
  pebble secret exec [--env NAME=FILE ...] [--vault <itemIdOrName> ...] [--raw] [--revoke <secretId>] -- <cmd> [args...]`)
		return nil
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "request":
		return runSecretRequestCmd(ctx, rest, cwd, stdout, stderr)
	case "revoke":
		return runSecretRevokeCmd(ctx, rest, cwd, stdout, stderr)
	case "exec":
		return runSecretExecCmd(ctx, rest, cwd, stdout, stderr)
	default:
		return fmt.Errorf("unknown secret subcommand %q (expected request|revoke|exec)", sub)
	}
}
func runSecretRequestCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	var co connOpts
	fs := newSubFlagSet("secret request", stderr, &co)
	label, reason, preset, delivery, nodeID, rawURL, placeholder, multiline, fieldsJSON, ttlSec := fs.String("label", "", "card title"), fs.String("reason", "", "one-sentence reason"), fs.String("preset", "", "website_login|terminal_secret|otp|api_token"), fs.String("delivery", "file", "file|secretRef"), fs.String("node", "", "target node ID"), fs.String("url", "", "login URL"), fs.String("placeholder", "", "input placeholder"), fs.Bool("multiline", false, "multiline secret input"), fs.String("fields-json", "", "JSON array of field specs"), fs.Int("ttl-sec", 0, "file/ref TTL in seconds")
	timeoutSec, value, clientReqID, taskID := fs.Int("timeout-sec", 0, "wait timeout in seconds"), fs.String("value", "", "direct value escape hatch"), fs.String("client-request-id", "", "idempotency key"), fs.String("task-id", "", "associated task ID")
	if err := fs.Parse(args); err != nil {
		return err
	}
	req := pebbleapi.SecretRequest{BotID: co.botID, TaskID: strings.TrimSpace(*taskID), Label: *label, Reason: *reason, Preset: *preset, Delivery: *delivery, NodeID: *nodeID, URL: *rawURL, Placeholder: *placeholder, Multiline: *multiline, TTLSec: *ttlSec, TimeoutSec: *timeoutSec, Value: *value, ClientRequestID: *clientReqID}
	if strings.TrimSpace(*fieldsJSON) != "" {
		if err := json.Unmarshal([]byte(*fieldsJSON), &req.Fields); err != nil {
			return fmt.Errorf("invalid --fields-json: %w", err)
		}
	}
	c := resolveClient(co, cwd)
	raw, err := c.RequestSecret(ctx, req)
	if err != nil {
		return err
	}
	return writeJSONOut(stdout, raw)
}
func runSecretRevokeCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	var co connOpts
	fs := newSubFlagSet("secret revoke", stderr, &co)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return errors.New("secretId is required")
	}
	c := resolveClient(co, cwd)
	raw, err := c.RevokeSecret(ctx, fs.Arg(0))
	if err != nil {
		return err
	}
	return writeJSONOut(stdout, raw)
}
func runSecretExecCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	var co connOpts
	fs := newSubFlagSet("secret exec", stderr, &co)
	var envSpecs, vaultItems stringSliceFlag
	fs.Var(&envSpecs, "env", "inject NAME=FILE into child environment (repeatable)")
	fs.Var(&vaultItems, "vault", "inject Pebble Vault item ID or title into child environment (repeatable)")
	keepRaw, revokeID := fs.Bool("raw", false, "preserve trailing CR/LF from secret files"), fs.String("revoke", "", "revoke secretId after command exits")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cmdArgs := fs.Args()
	if len(cmdArgs) == 0 {
		return errors.New("command is required after --")
	}
	if len(envSpecs) == 0 && len(vaultItems) == 0 {
		return errors.New("at least one --env NAME=FILE or --vault <item> is required")
	}
	env, secrets := os.Environ(), make([]string, 0, len(envSpecs)+len(vaultItems))
	if len(vaultItems) > 0 {
		c := resolveClient(co, cwd)
		vEnv, vSecrets, vRevokes, vErr := loadVaultEnvIntoProcess(ctx, c, vaultItems, cwd, *keepRaw)
		for _, rid := range vRevokes {
			_, _ = c.RevokeSecret(context.Background(), rid)
		}
		if vErr != nil {
			return vErr
		}
		env, secrets = append(env, vEnv...), append(secrets, vSecrets...)
	}
	for _, spec := range envSpecs {
		eq := strings.IndexByte(spec, '=')
		if eq <= 0 || eq >= len(spec)-1 {
			return fmt.Errorf("invalid --env %q (expected NAME=FILE)", spec)
		}
		name, path := strings.TrimSpace(spec[:eq]), strings.TrimSpace(spec[eq+1:])
		if name == "" || path == "" {
			return fmt.Errorf("invalid --env %q (expected NAME=FILE)", spec)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read secret file for %s: %w", name, err)
		}
		val := string(data)
		zzSet(!*keepRaw, &val, strings.TrimRight(val, "\r\n"))
		env = append(env, name+"="+val)
		if val != "" {
			secrets = append(secrets, val)
		}
	}
	outW, errW, cmd := secretstore.NewRedactWriter(stdout, secrets), secretstore.NewRedactWriter(stderr, secrets), exec.CommandContext(ctx, cmdArgs[0], cmdArgs[1:]...)
	cmd.Dir, cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = cwd, env, os.Stdin, outW, errW
	runErr := cmd.Run()
	_ = outW.Flush()
	_ = errW.Flush()
	if id := strings.TrimSpace(*revokeID); id != "" {
		c := resolveClient(co, cwd)
		_, _ = c.RevokeSecret(ctx, id)
	}
	return runErr
}
