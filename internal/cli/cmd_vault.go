package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"bot-hub/internal/hub"
	"bot-hub/internal/pebbleapi"
	"bot-hub/internal/secretstore"
	"bot-hub/internal/vault"
)

func runVaultCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintln(stdout, `Usage:
  pebble vault status
  pebble vault list [--kind all|system_key|ssh_key|website_login] [--query <text>]
  pebble vault add --kind <system_key|ssh_key|website_login> [--subkind os_password|api_env] [--title <title>] [--url <url>] [--username <user>] [--password <pw>] [--env KEY=VAL ...] [--generate-ssh] [--private-key-file <path>] [--ssh-host <host>] [--ssh-port N] [--totp <secret>] [--node <id>] [--note <text>] [--auto-approve=true|false]
  pebble vault delete <itemId>
  pebble vault reveal <itemId>
  pebble vault checkout [--item <id-or-name>] [--url <url>] [--kind <kind>] [--node <id>] [--ssh-agent]
  pebble vault exec --item <id-or-name> [--item <id2> ...] [--raw] -- <cmd> [args...]
  pebble vault ssh --item <id-or-name> [--] [ssh-flags-and-target...]
  pebble vault sudo [--item <id-or-name>] -- <cmd> [args...]
  pebble vault import --file <path> [--format auto|pebble_vault|csv|dotenv|ssh_key] [--passphrase <pw>] [--dotenv-mode group|split] [--on-conflict skip|overwrite|duplicate] [--title <title>] [--dry-run]
  pebble vault export [--out <path>] [--format pebble_vault|csv|dotenv|ssh_pub|ssh_key] [--mode cluster_kem|passphrase|plain] [--passphrase <pw>] [--item <id>]
  pebble vault install-agent [--home <dir>]`)
		return nil
	}

	sub := args[0]
	rest := args[1:]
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
		kind := fs.String("kind", "", "credential kind filter")
		query := fs.String("query", "", "search query")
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

	case "exec":
		return runVaultExecCmd(ctx, rest, cwd, stdout, stderr)

	case "ssh":
		return runVaultSSHCmd(ctx, rest, cwd, stdout, stderr)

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
	kind := fs.String("kind", "", "system_key|ssh_key|website_login")
	subkind := fs.String("subkind", "", "os_password|api_env")
	title := fs.String("title", "", "credential title")
	rawURL := fs.String("url", "", "website login URL")
	username := fs.String("username", "", "username or email")
	password := fs.String("password", "", "password or secret")
	var envPairs stringSliceFlag
	fs.Var(&envPairs, "env", "KEY=VALUE environment variable (repeatable)")
	genSSH := fs.Bool("generate-ssh", false, "generate new Ed25519 SSH keypair")
	privKeyFile := fs.String("private-key-file", "", "path to OpenSSH private key file")
	passphrase := fs.String("passphrase", "", "SSH private key passphrase")
	sshHost := fs.String("ssh-host", "", "default SSH host")
	sshPort := fs.Int("ssh-port", 22, "default SSH port")
	totp := fs.String("totp", "", "TOTP Base32 or otpauth:// URI")
	nodeID := fs.String("node", "", "bound target node ID")
	note := fs.String("note", "", "optional note")
	autoApprove := fs.Bool("auto-approve", true, "allow automatic agent checkout")
	if err := fs.Parse(args); err != nil {
		return err
	}

	in := vault.UpsertInput{
		Kind:         strings.TrimSpace(*kind),
		Subkind:      strings.TrimSpace(*subkind),
		Title:        strings.TrimSpace(*title),
		URL:          strings.TrimSpace(*rawURL),
		Username:     strings.TrimSpace(*username),
		GenerateSSH:  *genSSH,
		SSHHost:      strings.TrimSpace(*sshHost),
		SSHPort:      *sshPort,
		TargetNodeID: strings.TrimSpace(*nodeID),
		AutoApprove:  autoApprove,
	}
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
		if !filepath.IsAbs(p) && cwd != "" {
			p = filepath.Join(cwd, p)
		}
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
	if name == "" {
		return "cli"
	}
	return name
}

func runVaultCheckoutCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	var co connOpts
	fs := newSubFlagSet("vault checkout", stderr, &co)
	item := fs.String("item", "", "vault item ID or title")
	rawURL := fs.String("url", "", "website login URL")
	kind := fs.String("kind", "", "credential kind filter")
	nodeID := fs.String("node", "", "target node ID")
	ttlSec := fs.Int("ttl-sec", 900, "ephemeral file/socket TTL in seconds")
	sshAgent := fs.Bool("ssh-agent", false, "start ephemeral SSH_AUTH_SOCK for local SSH key")
	forcePrompt := fs.Bool("force-prompt", false, "prompt user to update stale credential")
	if err := fs.Parse(args); err != nil {
		return err
	}
	raw, err := resolveClient(co, cwd).CheckoutVault(ctx, pebbleapi.VaultCheckoutRequest{
		ItemID:        strings.TrimSpace(*item),
		Query:         strings.TrimSpace(*item),
		URL:           strings.TrimSpace(*rawURL),
		Kind:          strings.TrimSpace(*kind),
		NodeID:        strings.TrimSpace(*nodeID),
		CallerProcess: detectCallerProcessName(),
		CallerCwd:     cwd,
		TTLSec:        *ttlSec,
		UseSSHAgent:   *sshAgent,
		ForcePrompt:   *forcePrompt,
	})
	if err != nil {
		return err
	}
	return writeJSONOut(stdout, raw)
}

func loadVaultEnvIntoProcess(ctx context.Context, c *pebbleapi.Client, items []string, cwd string, keepRaw bool) (injected []string, redactSecrets []string, revokeIDs []string, err error) {
	callerProc := detectCallerProcessName()
	for _, it := range items {
		raw, cErr := c.CheckoutVault(ctx, pebbleapi.VaultCheckoutRequest{
			ItemID:        strings.TrimSpace(it),
			Query:         strings.TrimSpace(it),
			Kind:          vault.KindSystemKey,
			CallerProcess: callerProc,
			CallerCwd:     cwd,
			TTLSec:        300,
		})
		if cErr != nil {
			return nil, nil, revokeIDs, cErr
		}
		var res hub.VaultCheckoutResult
		if err := json.Unmarshal(raw, &res); err != nil {
			return nil, nil, revokeIDs, err
		}
		if res.Status != hub.SecretStatusSaved {
			return nil, nil, revokeIDs, fmt.Errorf("vault checkout for %q returned status %s", it, res.Status)
		}
		if res.SecretID != "" {
			revokeIDs = append(revokeIDs, res.SecretID)
		}
		if len(res.Files) > 0 {
			for k, p := range res.Files {
				b, rErr := os.ReadFile(p)
				if rErr != nil {
					return nil, nil, revokeIDs, fmt.Errorf("read vault secret file for %s: %w", k, rErr)
				}
				v := string(b)
				if !keepRaw {
					v = strings.TrimRight(v, "\r\n")
				}
				injected = append(injected, k+"="+v)
				if v != "" {
					redactSecrets = append(redactSecrets, v)
				}
			}
		} else if res.File != "" {
			b, rErr := os.ReadFile(res.File)
			if rErr != nil {
				return nil, nil, revokeIDs, rErr
			}
			v := string(b)
			if !keepRaw {
				v = strings.TrimRight(v, "\r\n")
			}
			keyName := sanitizeEnvVarFlagName(res.Title)
			injected = append(injected, keyName+"="+v)
			if v != "" {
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
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9' && b.Len() > 0) || c == '_' {
			b.WriteByte(c)
		} else if b.Len() > 0 {
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		return "VAULT_SECRET"
	}
	return out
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

	outW := secretstore.NewRedactWriter(stdout, secrets)
	errW := secretstore.NewRedactWriter(stderr, secrets)
	cmd := exec.CommandContext(ctx, cmdArgs[0], cmdArgs[1:]...)
	cmd.Dir = cwd
	cmd.Env = append(os.Environ(), injected...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = outW
	cmd.Stderr = errW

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
	raw, err := c.CheckoutVault(ctx, pebbleapi.VaultCheckoutRequest{
		ItemID:        strings.TrimSpace(*item),
		Query:         strings.TrimSpace(*item),
		Kind:          vault.KindSSHKey,
		CallerProcess: detectCallerProcessName(),
		CallerCwd:     cwd,
		TTLSec:        900,
		UseSSHAgent:   true,
	})
	if err != nil {
		return err
	}
	var res hub.VaultCheckoutResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return err
	}
	if res.Status != hub.SecretStatusSaved {
		return fmt.Errorf("vault SSH checkout status: %s", res.Status)
	}
	if res.SecretID != "" {
		defer func() {
			_, _ = c.RevokeSecret(context.Background(), res.SecretID)
		}()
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
		if res.SSHUser != "" {
			target = res.SSHUser + "@" + target
		}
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
	cmd.Env = env
	cmd.Stdin = os.Stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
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
	raw, err := c.CheckoutVault(ctx, pebbleapi.VaultCheckoutRequest{
		ItemID:        strings.TrimSpace(*item),
		Query:         strings.TrimSpace(*item),
		Kind:          vault.SubkindOSPassword,
		CallerProcess: detectCallerProcessName(),
		CallerCwd:     cwd,
		TTLSec:        120,
	})
	if err != nil {
		return err
	}
	var res hub.VaultCheckoutResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return err
	}
	if res.Status != hub.SecretStatusSaved || res.File == "" {
		return fmt.Errorf("vault sudo checkout status: %s", res.Status)
	}
	pwBytes, rErr := os.ReadFile(res.File)
	if res.SecretID != "" {
		_, _ = c.RevokeSecret(ctx, res.SecretID)
	}
	if rErr != nil {
		return rErr
	}
	pw := strings.TrimRight(string(pwBytes), "\r\n")

	sudoArgs := append([]string{"-S", "-p", ""}, cmdArgs...)
	outW := secretstore.NewRedactWriter(stdout, []string{pw})
	errW := secretstore.NewRedactWriter(stderr, []string{pw})
	cmd := exec.CommandContext(ctx, "sudo", sudoArgs...)
	cmd.Dir = cwd
	cmd.Stdin = io.MultiReader(bytes.NewReader([]byte(pw+"\n")), os.Stdin)
	cmd.Stdout = outW
	cmd.Stderr = errW
	runErr := cmd.Run()
	_ = outW.Flush()
	_ = errW.Flush()
	return runErr
}

func runVaultImportCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	var co connOpts
	fs := newSubFlagSet("vault import", stderr, &co)
	filePath := fs.String("file", "", "path to file to import")
	format := fs.String("format", "auto", "auto|pebble_vault|csv|dotenv|ssh_key")
	passphrase := fs.String("passphrase", "", "archive or SSH key passphrase")
	dotEnvMode := fs.String("dotenv-mode", "split", "group|split")
	onConflict := fs.String("on-conflict", "skip", "skip|overwrite|duplicate")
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
	if !filepath.IsAbs(p) && cwd != "" {
		p = filepath.Join(cwd, p)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return fmt.Errorf("read import file: %w", err)
	}
	raw, err := resolveClient(co, cwd).ImportVault(ctx, vault.ImportRequest{
		Format:        *format,
		Content:       string(b),
		Filename:      filepath.Base(p),
		Passphrase:    *passphrase,
		KeyPassphrase: *passphrase,
		Title:         *title,
		TargetNodeID:  *nodeID,
		DotEnvMode:    *dotEnvMode,
		OnConflict:    *onConflict,
		DryRun:        *dryRun,
	})
	if err != nil {
		return err
	}
	return writeJSONOut(stdout, raw)
}

func runVaultExportCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	var co connOpts
	fs := newSubFlagSet("vault export", stderr, &co)
	outPath := fs.String("out", "", "optional output file path")
	format := fs.String("format", "pebble_vault", "pebble_vault|csv|dotenv|ssh_pub|ssh_key")
	mode := fs.String("mode", "", "cluster_kem|passphrase|plain")
	passphrase := fs.String("passphrase", "", "optional archive passphrase")
	var itemIDs stringSliceFlag
	fs.Var(&itemIDs, "item", "optional item ID filter (repeatable)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	raw, err := resolveClient(co, cwd).ExportVault(ctx, vault.ExportRequest{
		Format:     *format,
		Mode:       *mode,
		Passphrase: *passphrase,
		ItemIDs:    itemIDs,
	})
	if err != nil {
		return err
	}
	if strings.TrimSpace(*outPath) != "" {
		var parsed vault.ExportResult
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return err
		}
		p := strings.TrimSpace(*outPath)
		if !filepath.IsAbs(p) && cwd != "" {
			p = filepath.Join(cwd, p)
		}
		if err := os.WriteFile(p, []byte(parsed.Content), 0o600); err != nil {
			return fmt.Errorf("write export file: %w", err)
		}
		parsed.Content = ""
		summary, _ := json.Marshal(map[string]any{
			"ok":       true,
			"path":     p,
			"format":   parsed.Format,
			"mode":     parsed.Mode,
			"count":    parsed.Count,
			"filename": parsed.Filename,
		})
		return writeJSONOut(stdout, summary)
	}
	return writeJSONOut(stdout, raw)
}
