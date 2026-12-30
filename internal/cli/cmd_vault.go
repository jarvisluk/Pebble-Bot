package cli

import (
	"bot-hub/internal/hub"
	"bot-hub/internal/pebbleapi"
	"bot-hub/internal/secretstore"
	"bot-hub/internal/vault"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func runVaultCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintln(
			stdout,
			`Usage:
  pebble vault status
  pebble vault list [--kind all|system_key|ssh_key|website_login|passkey] [--query <text>]
  pebble vault add --kind <system_key|ssh_key|website_login|passkey> [--subkind os_password|api_env] [--title <title>] [--url <url>] [--username <user>] [--password <pw>] [--env KEY=VAL ...] [--generate-ssh] [--private-key-file <path>] [--ssh-host <host>] [--ssh-port N] [--totp <secret>] [--node <id>] [--note <text>] [--auto-approve=true|false]
  pebble vault propose-save [--bot <id>] --kind <system_key|ssh_key|website_login|personal_info> --title <title> [--subkind api_env|os_password] [--reason <text>] [--source <text>] [--target-item <vlt_id>] [--url <url>] [--username <user>] [--password <pw>] [--env KEY=VAL ...] [--env-file <path>] [--private-key-file <path>] [--passphrase <pw>] [--ssh-host <host>] [--ssh-port N] [--totp <secret>] [--node <id>] [--note <text>] [--ttl N] [--no-wake]
  pebble vault delete <itemId>
  pebble vault reveal <itemId>
  pebble vault checkout [--item <id-or-name>] [--url <url>] [--kind <kind>] [--node <id>] [--ssh-agent]
  pebble vault otp <id-or-domain> [--username <user>] [--advance-counter]
  pebble vault passkey generate --rp <rpId> --user <username> [--title <title>] [--rp-name <name>] [--display-name <name>] [--alg -7|-8] [--auto-approve=true|false]
  pebble vault passkey assert --rp <rpId> --origin <origin> --challenge <b64url> [--id <itemId>] [--credential-id <id>] [--uv required|preferred|discouraged]
  pebble vault exec --item <id-or-name> [--item <id2> ...] [--raw] -- <cmd> [args...]
  pebble vault env <list|run|export> [--item <id-or-name> ...] [--tag <tag> ...] [--node <id>] [--shell sh|bash|zsh|fish|powershell] [--unset] [-- <cmd> [args...]]
  pebble vault ssh --item <id-or-name> [--] [ssh-flags-and-target...]
  pebble vault ssh-config sync [--out <path>] [--ssh-config <path>] [--agent-sock <path>] [--no-include] [--prepend] [--tag <tag>] [--query <text>] [--dry-run]
  pebble vault config [--ssh-agent-sock=true|false] [--external-agent=true|false]
  pebble vault sudo [--item <id-or-name>] -- <cmd> [args...]
  pebble vault import --file <path> [--format auto|pebble_vault|cxf|csv|dotenv|ssh_key] [--source icloud|chrome|edge|...] [--passphrase <pw>] [--dotenv-mode group|split] [--on-conflict merge|skip|overwrite|duplicate] [--confirm-by-default] [--title <title>] [--dry-run]
  pebble vault export [--out <path>] [--format pebble_vault|cxf|csv|dotenv|ssh_pub|ssh_key] [--mode cluster_kem|passphrase|plain] [--passphrase <pw>] [--item <id>]
  pebble vault install-agent [--home <dir>]`,
		)
		return nil
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "status":
		var co connOpts
		fs := newSubFlagSet("vault status", stderr, &co)
		if err := fs.Parse(rest); err != nil {
			return err
		}
		raw, err := resolveClient(co, cwd).VaultStatus(ctx)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, raw)
	case "list":
		var co connOpts
		fs := newSubFlagSet("vault list", stderr, &co)
		kind, query := fs.String("kind", "", "credential kind filter"), fs.String("query", "", "search query")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		raw, err := resolveClient(co, cwd).ListVaultItems(ctx, *kind, *query)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, raw)
	case "add":
		return runVaultAddCmd(ctx, rest, cwd, stdout, stderr)
	case "propose-save":
		return runVaultProposeSaveCmd(ctx, rest, cwd, stdout, stderr)
	case "delete", "rm":
		var co connOpts
		fs := newSubFlagSet("vault delete", stderr, &co)
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if fs.NArg() < 1 {
			return errors.New("vault itemId is required")
		}
		raw, err := resolveClient(co, cwd).DeleteVaultItem(ctx, fs.Arg(0))
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, raw)
	case "reveal", "get":
		var co connOpts
		fs := newSubFlagSet("vault reveal", stderr, &co)
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if fs.NArg() < 1 {
			return errors.New("vault itemId is required")
		}
		raw, err := resolveClient(co, cwd).RevealVaultItem(ctx, fs.Arg(0))
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, raw)
	case "checkout":
		return runVaultCheckoutCmd(ctx, rest, cwd, stdout, stderr)
	case "otp":
		return runVaultOTPCmd(ctx, rest, cwd, stdout, stderr)
	case "passkey":
		return runVaultPasskeyCmd(ctx, rest, cwd, stdout, stderr)
	case "exec":
		return runVaultExecCmd(ctx, rest, cwd, stdout, stderr)
	case "env":
		return runVaultEnvCmd(ctx, rest, cwd, stdout, stderr)
	case "ssh":
		return runVaultSSHCmd(ctx, rest, cwd, stdout, stderr)
	case "ssh-config":
		return runVaultSSHConfigCmd(ctx, rest, cwd, stdout, stderr)
	case "config":
		return runVaultConfigCmd(ctx, rest, cwd, stdout, stderr)
	case "sudo":
		return runVaultSudoCmd(ctx, rest, cwd, stdout, stderr)
	case "import":
		return runVaultImportCmd(ctx, rest, cwd, stdout, stderr)
	case "export":
		return runVaultExportCmd(ctx, rest, cwd, stdout, stderr)
	case "install-agent":
		var co connOpts
		fs := newSubFlagSet("vault install-agent", stderr, &co)
		homeDir := fs.String("home", "", "optional home directory override")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		exe, _ := os.Executable()
		raw, err := resolveClient(co, cwd).InstallExternalVaultAgent(ctx, *homeDir, exe)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, raw)
	default:
		return fmt.Errorf("unknown vault subcommand %q", sub)
	}
}
func runVaultAddCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	var co connOpts
	fs := newSubFlagSet("vault add", stderr, &co)
	kind, subkind, title, rawURL, username, password := fs.String("kind", "", "system_key|ssh_key|website_login"), fs.String("subkind", "", "os_password|api_env"), fs.String("title", "", "credential title"), fs.String("url", "", "website login URL"), fs.String("username", "", "username or email"), fs.String("password", "", "password or secret")
	var envPairs stringSliceFlag
	fs.Var(&envPairs, "env", "KEY=VALUE environment variable (repeatable)")
	genSSH, privKeyFile, passphrase, sshHost, sshPort, totp, nodeID, note, autoApprove := fs.Bool("generate-ssh", false, "generate new Ed25519 SSH keypair"), fs.String("private-key-file", "", "path to OpenSSH private key file"), fs.String("passphrase", "", "SSH private key passphrase"), fs.String("ssh-host", "", "default SSH host"), fs.Int("ssh-port", 22, "default SSH port"), fs.String("totp", "", "TOTP Base32 or otpauth:// URI"), fs.String("node", "", "bound target node ID"), fs.String("note", "", "optional note"), fs.Bool("auto-approve", true, "allow automatic agent checkout")
	if err := fs.Parse(args); err != nil {
		return err
	}
	in := vault.UpsertInput{Kind: strings.TrimSpace(*kind), Subkind: strings.TrimSpace(*subkind), Title: strings.TrimSpace(*title), URL: strings.TrimSpace(*rawURL), Username: strings.TrimSpace(*username), GenerateSSH: *genSSH, SSHHost: strings.TrimSpace(*sshHost), SSHPort: *sshPort, TargetNodeID: strings.TrimSpace(*nodeID), AutoApprove: autoApprove}
	if *password != "" {
		pw := *password
		in.Password = &pw
	}
	if len(envPairs) > 0 {
		envMap := make(map[string]string, len(envPairs))
		for _, spec := range envPairs {
			k, v, ok := strings.Cut(spec, "=")
			if !ok || strings.TrimSpace(k) == "" {
				return fmt.Errorf("invalid --env %q (expected KEY=VALUE)", spec)
			}
			envMap[strings.TrimSpace(k)] = v
		}
		in.Env = envMap
	}
	if strings.TrimSpace(*privKeyFile) != "" {
		p := strings.TrimSpace(*privKeyFile)
		zzSet(!filepath.IsAbs(p) && cwd != "", &p, filepath.Join(cwd, p))
		b, err := os.ReadFile(p)
		if err != nil {
			return fmt.Errorf("read private key file: %w", err)
		}
		pk := string(b)
		in.PrivateKey = &pk
	}
	if *passphrase != "" {
		pp := *passphrase
		in.Passphrase = &pp
	}
	if *totp != "" {
		tp := *totp
		in.TOTPSecret = &tp
	}
	if *note != "" {
		nt := *note
		in.Note = &nt
	}
	raw, err := resolveClient(co, cwd).CreateVaultItem(ctx, in)
	if err != nil {
		return err
	}
	return writeJSONOut(stdout, raw)
}
func runVaultProposeSaveCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	var co connOpts
	fs := newSubFlagSet("vault propose-save", stderr, &co)
	botID := fs.String("bot", "", "target bot id (defaults to self bot)")
	kind := fs.String("kind", "", "website_login|system_key|ssh_key|personal_info")
	subkind := fs.String("subkind", "", "api_env|os_password")
	title := fs.String("title", "", "credential title")
	reason := fs.String("reason", "", "reason for saving or updating")
	source := fs.String("source", "", "credential source or origin")
	targetItem := fs.String("target-item", "", "optional existing vault item id (vlt_...) to overwrite")
	rawURL := fs.String("url", "", "website login URL")
	username := fs.String("username", "", "username or email")
	password := fs.String("password", "", "password or secret")
	var envPairs stringSliceFlag
	fs.Var(&envPairs, "env", "KEY=VALUE environment variable (repeatable)")
	envFile := fs.String("env-file", "", "path to KEY=VALUE file")
	privKeyFile := fs.String("private-key-file", "", "path to OpenSSH private key file")
	passphrase := fs.String("passphrase", "", "SSH private key passphrase")
	sshHost := fs.String("ssh-host", "", "default SSH host")
	sshPort := fs.Int("ssh-port", 0, "default SSH port")
	totp := fs.String("totp", "", "TOTP Base32 or otpauth:// URI")
	nodeID := fs.String("node", "", "bound target node ID")
	note := fs.String("note", "", "optional note")
	ttlSec := fs.Int("ttl", 0, "proposal expiry in seconds (60..3600)")
	noWake := fs.Bool("no-wake", false, "do not wake bot/task after user resolves card")
	clientReqID := fs.String("client-request-id", "", "optional idempotency key")
	if err := fs.Parse(args); err != nil {
		return err
	}
	req := pebbleapi.VaultSaveProposalRequest{
		Title:           strings.TrimSpace(*title),
		Kind:            strings.TrimSpace(*kind),
		Subkind:         strings.TrimSpace(*subkind),
		Reason:          strings.TrimSpace(*reason),
		Source:          strings.TrimSpace(*source),
		TargetItemID:    strings.TrimSpace(*targetItem),
		TargetNodeID:    strings.TrimSpace(*nodeID),
		URL:             strings.TrimSpace(*rawURL),
		Username:        strings.TrimSpace(*username),
		Password:        *password,
		Passphrase:      *passphrase,
		SSHHost:         strings.TrimSpace(*sshHost),
		SSHPort:         *sshPort,
		TOTPSecret:      strings.TrimSpace(*totp),
		Note:            *note,
		TTLSec:          *ttlSec,
		ClientRequestID: strings.TrimSpace(*clientReqID),
	}
	if *noWake {
		f := false
		req.WakeOnResolve = &f
	}
	if len(envPairs) > 0 {
		envMap := make(map[string]string, len(envPairs))
		for _, spec := range envPairs {
			k, v, ok := strings.Cut(spec, "=")
			if !ok || strings.TrimSpace(k) == "" {
				return fmt.Errorf("invalid --env %q (expected KEY=VALUE)", spec)
			}
			envMap[strings.TrimSpace(k)] = v
		}
		req.Env = envMap
	}
	if p := strings.TrimSpace(*envFile); p != "" {
		zzSet(!filepath.IsAbs(p) && cwd != "", &p, filepath.Join(cwd, p))
		req.EnvFile = p
	}
	if p := strings.TrimSpace(*privKeyFile); p != "" {
		zzSet(!filepath.IsAbs(p) && cwd != "", &p, filepath.Join(cwd, p))
		req.PrivateKeyFile = p
	}
	raw, err := resolveClient(co, cwd).ProposeVaultSave(ctx, strings.TrimSpace(*botID), req)
	if err != nil {
		return err
	}
	return writeJSONOut(stdout, raw)
}
func detectCallerProcessName() string {
	ppid := os.Getppid()
	if ppid <= 1 {
		return "cli"
	}
	out, err := exec.Command("ps", "-p", fmt.Sprintf("%d", ppid), "-o", "comm=").Output()
	if err != nil {
		return "cli"
	}
	name := filepath.Base(strings.TrimSpace(string(out)))
	return cmp.Or(name, "cli")
}
func wrapVaultCheckoutError(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%w (if missing or denied, ask the user via 'pebble secret request' or retry 'pebble vault checkout --force-prompt')", err)
}
func runVaultCheckoutCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	var co connOpts
	fs := newSubFlagSet("vault checkout", stderr, &co)
	item, rawURL, kind, nodeID, ttlSec, sshAgent, forcePrompt := fs.String("item", "", "vault item ID or title"), fs.String("url", "", "website login URL"), fs.String("kind", "", "credential kind filter"), fs.String("node", "", "target node ID"), fs.Int("ttl-sec", 900, "ephemeral file/socket TTL in seconds"), fs.Bool("ssh-agent", false, "start ephemeral SSH_AUTH_SOCK for local SSH key"), fs.Bool("force-prompt", false, "prompt user to update stale credential")
	if err := fs.Parse(args); err != nil {
		return err
	}
	raw, err := resolveClient(co, cwd).CheckoutVault(ctx, pebbleapi.VaultCheckoutRequest{ItemID: strings.TrimSpace(*item), Query: strings.TrimSpace(*item), URL: strings.TrimSpace(*rawURL), Kind: strings.TrimSpace(*kind), NodeID: strings.TrimSpace(*nodeID), CallerProcess: detectCallerProcessName(), CallerCwd: cwd, TTLSec: *ttlSec, UseSSHAgent: *sshAgent, ForcePrompt: *forcePrompt})
	if err != nil {
		return wrapVaultCheckoutError(err)
	}
	return writeJSONOut(stdout, raw)
}
func loadVaultEnvIntoProcess(ctx context.Context, c *pebbleapi.Client, items []string, cwd string, keepRaw bool) (injected []string, redactSecrets []string, revokeIDs []string, err error) {
	callerProc := detectCallerProcessName()
	for _, it := range items {
		raw, cErr := c.CheckoutVault(ctx, pebbleapi.VaultCheckoutRequest{ItemID: strings.TrimSpace(it), Query: strings.TrimSpace(it), Kind: vault.KindSystemKey, CallerProcess: callerProc, CallerCwd: cwd, TTLSec: 300})
		if cErr != nil {
			return nil, nil, revokeIDs, wrapVaultCheckoutError(cErr)
		}
		var res hub.VaultCheckoutResult
		if err := json.Unmarshal(raw, &res); err != nil {
			return nil, nil, revokeIDs, err
		}
		if res.Status != hub.SecretStatusSaved {
			return nil, nil, revokeIDs, fmt.Errorf("vault checkout for %q returned status %s (ask the user via 'pebble secret request' or retry 'pebble vault checkout --force-prompt')", it, res.Status)
		}
		if res.SecretID != "" {
			revokeIDs = append(revokeIDs, res.SecretID)
		}
		if len(res.Files) > 0 {
			for k, p := range res.Files {
				if err := vault.ValidateEnvVarName(k); err != nil {
					return nil, nil, revokeIDs, err
				}
				b, rErr := os.ReadFile(p)
				if rErr != nil {
					return nil, nil, revokeIDs, fmt.Errorf("read vault secret file for %s: %w", k, rErr)
				}
				v := string(b)
				zzSet(!keepRaw, &v, strings.TrimRight(v, "\r\n"))
				if err := vault.ValidateEnvValue(v); err != nil {
					return nil, nil, revokeIDs, fmt.Errorf("%s: %w", k, err)
				}
				if injected = append(injected, k+"="+v); v != "" {
					redactSecrets = append(redactSecrets, v)
				}
			}
		} else if res.File != "" {
			keyName := sanitizeEnvVarFlagName(res.Title)
			if err := vault.ValidateEnvVarName(keyName); err != nil {
				return nil, nil, revokeIDs, err
			}
			b, rErr := os.ReadFile(res.File)
			if rErr != nil {
				return nil, nil, revokeIDs, rErr
			}
			v := string(b)
			zzSet(!keepRaw, &v, strings.TrimRight(v, "\r\n"))
			if err := vault.ValidateEnvValue(v); err != nil {
				return nil, nil, revokeIDs, fmt.Errorf("%s: %w", keyName, err)
			}
			if injected = append(injected, keyName+"="+v); v != "" {
				redactSecrets = append(redactSecrets, v)
			}
		}
	}
	return injected, redactSecrets, revokeIDs, nil
}
func sanitizeEnvVarFlagName(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9' && b.Len() > 0) || c == '_' {
			b.WriteByte(c)
		} else if b.Len() > 0 {
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "_")
	return cmp.Or(out, "VAULT_SECRET")
}
func runVaultExecCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	var co connOpts
	fs := newSubFlagSet("vault exec", stderr, &co)
	var items stringSliceFlag
	fs.Var(&items, "item", "vault item ID or title to inject (repeatable)")
	keepRaw := fs.Bool("raw", false, "preserve trailing CR/LF")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cmdArgs := fs.Args()
	if len(cmdArgs) == 0 {
		return errors.New("command is required after --")
	}
	if len(items) == 0 {
		return errors.New("at least one --item is required")
	}
	c := resolveClient(co, cwd)
	injected, secrets, revokeIDs, err := loadVaultEnvIntoProcess(ctx, c, items, cwd, *keepRaw)
	defer func() {
		for _, id := range revokeIDs {
			_, _ = c.RevokeSecret(context.Background(), id)
		}
	}()
	if err != nil {
		return err
	}
	for _, id := range revokeIDs {
		_, _ = c.RevokeSecret(ctx, id)
	}
	revokeIDs = nil
	outW, errW, cmd := secretstore.NewRedactWriter(stdout, secrets), secretstore.NewRedactWriter(stderr, secrets), exec.CommandContext(ctx, cmdArgs[0], cmdArgs[1:]...)
	cmd.Dir = cwd
	cmd.Env = append(os.Environ(), injected...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, outW, errW
	runErr := cmd.Run()
	_ = outW.Flush()
	_ = errW.Flush()
	return runErr
}
func localOpenSSHSupportsPQKex() bool {
	out, err := exec.Command("ssh", "-Q", "kex").Output()
	if err != nil {
		return false
	}
	return strings.Contains(string(out), "mlkem768x25519-sha256")
}
func runVaultSSHCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	var co connOpts
	fs := newSubFlagSet("vault ssh", stderr, &co)
	item := fs.String("item", "", "vault SSH key item ID or title")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*item) == "" {
		return errors.New("--item is required")
	}
	sshArgs := fs.Args()
	if len(sshArgs) > 0 && sshArgs[0] == "--" {
		sshArgs = sshArgs[1:]
	}
	c := resolveClient(co, cwd)
	raw, err := c.CheckoutVault(ctx, pebbleapi.VaultCheckoutRequest{ItemID: strings.TrimSpace(*item), Query: strings.TrimSpace(*item), Kind: vault.KindSSHKey, CallerProcess: detectCallerProcessName(), CallerCwd: cwd, TTLSec: 900, UseSSHAgent: true})
	if err != nil {
		return wrapVaultCheckoutError(err)
	}
	var res hub.VaultCheckoutResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return err
	}
	if res.Status != hub.SecretStatusSaved {
		return fmt.Errorf("vault SSH checkout status: %s (ask the user via 'pebble secret request' or retry 'pebble vault checkout --force-prompt')", res.Status)
	}
	if res.SecretID != "" {
		defer func() { _, _ = c.RevokeSecret(context.Background(), res.SecretID) }()
	}
	var finalArgs []string
	if localOpenSSHSupportsPQKex() {
		finalArgs = append(finalArgs, "-o", "KexAlgorithms=+mlkem768x25519-sha256")
	}
	if res.SSHAuthSock == "" && res.File != "" {
		finalArgs = append(finalArgs, "-i", res.File)
	}
	if len(sshArgs) == 0 {
		if res.SSHHost == "" {
			return errors.New("target SSH host is required (or set default sshHost on the vault item)")
		}
		target := res.SSHHost
		zzSet(res.SSHUser != "", &target, res.SSHUser+"@"+target)
		if res.SSHPort > 0 && res.SSHPort != 22 {
			finalArgs = append(finalArgs, "-p", fmt.Sprintf("%d", res.SSHPort))
		}
		finalArgs = append(finalArgs, target)
	} else {
		finalArgs = append(finalArgs, sshArgs...)
	}
	cmd := exec.CommandContext(ctx, "ssh", finalArgs...)
	cmd.Dir = cwd
	env := os.Environ()
	if res.SSHAuthSock != "" {
		env = append(env, "SSH_AUTH_SOCK="+res.SSHAuthSock)
	}
	cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = env, os.Stdin, stdout, stderr
	return cmd.Run()
}
func runVaultSudoCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	var co connOpts
	fs := newSubFlagSet("vault sudo", stderr, &co)
	item := fs.String("item", "sudo", "vault os_password item ID or title")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cmdArgs := fs.Args()
	if len(cmdArgs) == 0 {
		return errors.New("command is required after --")
	}
	c := resolveClient(co, cwd)
	raw, err := c.CheckoutVault(ctx, pebbleapi.VaultCheckoutRequest{ItemID: strings.TrimSpace(*item), Query: strings.TrimSpace(*item), Kind: vault.SubkindOSPassword, CallerProcess: detectCallerProcessName(), CallerCwd: cwd, TTLSec: 120})
	if err != nil {
		return wrapVaultCheckoutError(err)
	}
	var res hub.VaultCheckoutResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return err
	}
	if res.Status != hub.SecretStatusSaved || res.File == "" {
		return fmt.Errorf("vault sudo checkout status: %s (ask the user via 'pebble secret request' or retry 'pebble vault checkout --force-prompt')", res.Status)
	}
	pwBytes, rErr := os.ReadFile(res.File)
	if res.SecretID != "" {
		_, _ = c.RevokeSecret(ctx, res.SecretID)
	}
	if rErr != nil {
		return rErr
	}
	pw, sudoArgs := strings.TrimRight(string(pwBytes), "\r\n"), append([]string{"-S", "-p", ""}, cmdArgs...)
	outW, errW, cmd := secretstore.NewRedactWriter(stdout, []string{pw}), secretstore.NewRedactWriter(stderr, []string{pw}), exec.CommandContext(ctx, "sudo", sudoArgs...)
	cmd.Dir = cwd
	cmd.Stdin = io.MultiReader(bytes.NewReader([]byte(pw+"\n")), os.Stdin)
	cmd.Stdout, cmd.Stderr = outW, errW
	runErr := cmd.Run()
	_ = outW.Flush()
	_ = errW.Flush()
	return runErr
}
func runVaultImportCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	var co connOpts
	fs := newSubFlagSet("vault import", stderr, &co)
	filePath := fs.String("file", "", "path to file to import")
	format := fs.String("format", "auto", "auto|pebble_vault|cxf|csv|dotenv|ssh_key")
	source := fs.String("source", "", "source hint: icloud|chrome|edge|bitwarden|1password|cxf")
	passphrase := fs.String("passphrase", "", "archive or SSH key passphrase")
	dotEnvMode := fs.String("dotenv-mode", "split", "group|split")
	onConflict := fs.String("on-conflict", "merge", "merge|skip|overwrite|duplicate")
	confirmByDefault := fs.Bool("confirm-by-default", false, "require owner confirmation (autoApprove=false) for imported items")
	title := fs.String("title", "", "optional title for imported SSH key or .env bundle")
	nodeID := fs.String("node", "", "optional target node ID")
	dryRun := fs.Bool("dry-run", false, "preview import without writing")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*filePath) == "" {
		return errors.New("--file is required")
	}
	p := strings.TrimSpace(*filePath)
	zzSet(!filepath.IsAbs(p) && cwd != "", &p, filepath.Join(cwd, p))
	b, err := os.ReadFile(p)
	if err != nil {
		return fmt.Errorf("read import file: %w", err)
	}
	req := vault.ImportRequest{
		Format:        *format,
		Source:        strings.TrimSpace(*source),
		Content:       string(b),
		Filename:      filepath.Base(p),
		Passphrase:    *passphrase,
		KeyPassphrase: *passphrase,
		Title:         *title,
		TargetNodeID:  *nodeID,
		DotEnvMode:    *dotEnvMode,
		OnConflict:    *onConflict,
		DryRun:        *dryRun,
	}
	if *confirmByDefault {
		f := false
		req.AutoApprove = &f
	}
	raw, err := resolveClient(co, cwd).ImportVault(ctx, req)
	if err != nil {
		return err
	}
	return writeJSONOut(stdout, raw)
}
func runVaultOTPCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	var co connOpts
	fs := newSubFlagSet("vault otp", stderr, &co)
	username := fs.String("username", "", "optional username filter")
	advanceCounter := fs.Bool("advance-counter", false, "advance HOTP counter after generating code")
	// Allow positional <id-or-domain> before flags as well as after flags.
	var positional string
	var flagArgs []string
	for i := 0; i < len(args); i++ {
		if !strings.HasPrefix(args[i], "-") && positional == "" {
			positional = strings.TrimSpace(args[i])
			continue
		}
		flagArgs = append(flagArgs, args[i])
	}
	if err := fs.Parse(flagArgs); err != nil {
		return err
	}
	if positional == "" && fs.NArg() > 0 {
		positional = strings.TrimSpace(fs.Arg(0))
	}
	if positional == "" {
		return errors.New("vault item ID or domain is required")
	}
	req := pebbleapi.VaultOTPRequest{
		Username:       strings.TrimSpace(*username),
		AdvanceCounter: *advanceCounter,
		CallerProcess:  detectCallerProcessName(),
		CallerCwd:      cwd,
	}
	switch {
	case strings.HasPrefix(positional, "vlt_"):
		req.ItemID = positional
	case strings.Contains(positional, "://"):
		req.URL = positional
	default:
		req.Domain = positional
	}
	raw, err := resolveClient(co, cwd).GetVaultOTP(ctx, req)
	if err != nil {
		return err
	}
	return writeJSONOut(stdout, raw)
}
func runVaultPasskeyCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintln(stdout, `Usage:
  pebble vault passkey generate --rp <rpId> --user <username> [--title <title>] [--rp-name <name>] [--display-name <name>] [--alg -7|-8] [--auto-approve=true|false]
  pebble vault passkey assert --rp <rpId> --origin <origin> --challenge <b64url> [--id <itemId>] [--credential-id <id>] [--uv required|preferred|discouraged]`)
		return nil
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "generate":
		var co connOpts
		fs := newSubFlagSet("vault passkey generate", stderr, &co)
		rpID := fs.String("rp", "", "Relying Party ID (e.g. github.com)")
		rpName := fs.String("rp-name", "", "optional Relying Party display name")
		user := fs.String("user", "", "username or email")
		displayName := fs.String("display-name", "", "optional user display name")
		title := fs.String("title", "", "optional vault item title")
		alg := fs.Int("alg", vault.COSEAlgES256, "COSE algorithm (-7 ES256, -8 EdDSA)")
		autoApprove := fs.Bool("auto-approve", true, "allow automatic agent passkey assertion")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if strings.TrimSpace(*rpID) == "" {
			return errors.New("--rp is required")
		}
		in := vault.UpsertInput{
			Kind:                   vault.KindPasskey,
			Title:                  strings.TrimSpace(*title),
			Username:               strings.TrimSpace(*user),
			GeneratePasskey:        true,
			PasskeyRPID:            strings.TrimSpace(*rpID),
			PasskeyRPName:          strings.TrimSpace(*rpName),
			PasskeyUserDisplayName: strings.TrimSpace(*displayName),
			PasskeyAlgorithm:       *alg,
			AutoApprove:            autoApprove,
		}
		raw, err := resolveClient(co, cwd).CreateVaultItem(ctx, in)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, raw)
	case "assert":
		var co connOpts
		fs := newSubFlagSet("vault passkey assert", stderr, &co)
		rpID := fs.String("rp", "", "Relying Party ID (e.g. github.com)")
		origin := fs.String("origin", "", "WebAuthn origin (e.g. https://github.com)")
		challenge := fs.String("challenge", "", "WebAuthn base64url challenge")
		itemID := fs.String("id", "", "optional vault item ID")
		credID := fs.String("credential-id", "", "optional credential ID")
		uv := fs.String("uv", "preferred", "user verification (required|preferred|discouraged)")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if strings.TrimSpace(*origin) == "" {
			return errors.New("--origin is required")
		}
		if strings.TrimSpace(*challenge) == "" {
			return errors.New("--challenge is required")
		}
		raw, err := resolveClient(co, cwd).AssertVaultPasskey(ctx, pebbleapi.VaultPasskeyAssertRequest{
			ItemID:           strings.TrimSpace(*itemID),
			RPID:             strings.TrimSpace(*rpID),
			CredentialID:     strings.TrimSpace(*credID),
			Origin:           strings.TrimSpace(*origin),
			Challenge:        strings.TrimSpace(*challenge),
			UserVerification: strings.TrimSpace(*uv),
			CallerProcess:    detectCallerProcessName(),
			CallerCwd:        cwd,
		})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, raw)
	default:
		return fmt.Errorf("unknown vault passkey subcommand %q", sub)
	}
}
func runVaultExportCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	var co connOpts
	fs := newSubFlagSet("vault export", stderr, &co)
	outPath, format, mode, passphrase := fs.String("out", "", "optional output file path"), fs.String("format", "pebble_vault", "pebble_vault|cxf|csv|dotenv|ssh_pub|ssh_key"), fs.String("mode", "", "cluster_kem|passphrase|plain"), fs.String("passphrase", "", "optional archive passphrase")
	var itemIDs stringSliceFlag
	fs.Var(&itemIDs, "item", "optional item ID filter (repeatable)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	raw, err := resolveClient(co, cwd).ExportVault(ctx, vault.ExportRequest{Format: *format, Mode: *mode, Passphrase: *passphrase, ItemIDs: itemIDs})
	if err != nil {
		return err
	}
	if strings.TrimSpace(*outPath) != "" {
		var parsed vault.ExportResult
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return err
		}
		p := strings.TrimSpace(*outPath)
		zzSet(!filepath.IsAbs(p) && cwd != "", &p, filepath.Join(cwd, p))
		if err := os.WriteFile(p, []byte(parsed.Content), 0o600); err != nil {
			return fmt.Errorf("write export file: %w", err)
		}
		parsed.Content = ""
		summary, _ := json.Marshal(map[string]any{"ok": true, "path": p, "format": parsed.Format, "mode": parsed.Mode, "count": parsed.Count, "filename": parsed.Filename})
		return writeJSONOut(stdout, summary)
	}
	return writeJSONOut(stdout, raw)
}
