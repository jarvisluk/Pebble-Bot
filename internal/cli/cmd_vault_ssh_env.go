package cli

import (
	"bot-hub/internal/hub"
	"bot-hub/internal/pebbleapi"
	"bot-hub/internal/secretstore"
	"bot-hub/internal/vault"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

func runVaultConfigCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	var co connOpts
	fs := newSubFlagSet("vault config", stderr, &co)
	var sshSockStr, extAgentStr string
	fs.StringVar(&sshSockStr, "ssh-agent-sock", "", "enable or disable persistent ~/.pebble/vault-ssh.sock (true|false)")
	fs.StringVar(&extAgentStr, "external-agent", "", "enable or disable local external agent access (true|false)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	var sshSockPtr, extAgentPtr *bool
	if strings.TrimSpace(sshSockStr) != "" {
		v, err := parseStrictBoolFlag("--ssh-agent-sock", sshSockStr)
		if err != nil {
			return err
		}
		sshSockPtr = &v
	}
	if strings.TrimSpace(extAgentStr) != "" {
		v, err := parseStrictBoolFlag("--external-agent", extAgentStr)
		if err != nil {
			return err
		}
		extAgentPtr = &v
	}
	if sshSockPtr == nil && extAgentPtr == nil {
		raw, err := resolveClient(co, cwd).VaultStatus(ctx)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, raw)
	}
	raw, err := resolveClient(co, cwd).UpdateVaultConfig(ctx, extAgentPtr, sshSockPtr)
	if err != nil {
		return err
	}
	return writeJSONOut(stdout, raw)
}

func parseStrictBoolFlag(flagName, raw string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "1", "yes", "on":
		return true, nil
	case "false", "0", "no", "off":
		return false, nil
	default:
		return false, fmt.Errorf("invalid %s value %q (expected true|false)", flagName, raw)
	}
}

func runVaultSSHConfigCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintln(stdout, `Usage:
  pebble vault ssh-config sync [--out <path>] [--ssh-config <path>] [--agent-sock <path>] [--pub-dir <path>] [--no-include] [--prepend] [--tag <tag>] [--query <text>] [--dry-run]`)
		return nil
	}
	sub, rest := args[0], args[1:]
	if sub != "sync" {
		return fmt.Errorf("unknown vault ssh-config subcommand %q (expected sync)", sub)
	}
	var co connOpts
	fs := newSubFlagSet("vault ssh-config sync", stderr, &co)
	outPath := fs.String("out", "", "generated SSH config path (default ~/.ssh/config.d/pebble-vault.conf)")
	mainCfg := fs.String("ssh-config", "", "main SSH config path for Include (default ~/.ssh/config)")
	agentSock := fs.String("agent-sock", "", "Pebble persistent SSH agent socket path (default ~/.pebble/vault-ssh.sock)")
	pubDir := fs.String("pub-dir", "", "directory for non-secret .pub stubs (default ~/.ssh/pebble-vault-keys; pass 'none' to disable)")
	noInclude := fs.Bool("no-include", false, "do not add Include block to main ~/.ssh/config")
	prepend := fs.Bool("prepend", false, "place Include block at top of ~/.ssh/config instead of bottom")
	dryRun := fs.Bool("dry-run", false, "preview generated config without writing files")
	query := fs.String("query", "", "optional search query filter")
	var tags stringSliceFlag
	fs.Var(&tags, "tag", "optional tag filter (repeatable)")
	if err := fs.Parse(rest); err != nil {
		return err
	}

	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return fmt.Errorf("resolve user home dir: %w", err)
	}
	resolvedOut := strings.TrimSpace(*outPath)
	if resolvedOut == "" {
		resolvedOut = filepath.Join(home, ".ssh", "config.d", "pebble-vault.conf")
	} else if !filepath.IsAbs(resolvedOut) && cwd != "" {
		resolvedOut = filepath.Join(cwd, resolvedOut)
	}
	resolvedMain := strings.TrimSpace(*mainCfg)
	if resolvedMain == "" {
		resolvedMain = filepath.Join(home, ".ssh", "config")
	} else if !filepath.IsAbs(resolvedMain) && cwd != "" {
		resolvedMain = filepath.Join(cwd, resolvedMain)
	}
	resolvedSock := strings.TrimSpace(*agentSock)
	if resolvedSock == "" {
		resolvedSock = filepath.Join(home, ".pebble", "vault-ssh.sock")
	} else if !filepath.IsAbs(resolvedSock) && cwd != "" {
		resolvedSock = filepath.Join(cwd, resolvedSock)
	}
	if !filepath.IsAbs(resolvedOut) {
		return fmt.Errorf("--out path %q must be absolute", resolvedOut)
	}
	if resolvedSock != "" && !filepath.IsAbs(resolvedSock) {
		return fmt.Errorf("--agent-sock path %q must be absolute", resolvedSock)
	}
	resolvedPubDir := strings.TrimSpace(*pubDir)
	if strings.EqualFold(resolvedPubDir, "none") {
		resolvedPubDir = ""
	} else if resolvedPubDir == "" {
		resolvedPubDir = filepath.Join(home, ".ssh", "pebble-vault-keys")
	} else if !filepath.IsAbs(resolvedPubDir) && cwd != "" {
		resolvedPubDir = filepath.Join(cwd, resolvedPubDir)
	}

	raw, err := resolveClient(co, cwd).ListVaultItems(ctx, vault.KindSSHKey, strings.TrimSpace(*query))
	if err != nil {
		return err
	}
	items, err := decodeVaultItemList(raw)
	if err != nil {
		return err
	}
	if len(tags) > 0 {
		items = filterVaultItemsByTags(items, tags)
	}

	res, err := vault.SyncSSHConfigFile(items, vault.SSHConfigSyncOptions{
		OutPath:       resolvedOut,
		MainSSHConfig: resolvedMain,
		AgentSockPath: resolvedSock,
		PubKeyDir:     resolvedPubDir,
		NoInclude:     *noInclude,
		Prepend:       *prepend,
		DryRun:        *dryRun,
	})
	if err != nil {
		return err
	}
	b, err := json.Marshal(res)
	if err != nil {
		return err
	}
	return writeJSONOut(stdout, b)
}

func runVaultEnvCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintln(stdout, `Usage:
  pebble vault env list [--tag <tag> ...] [--node <id>] [--query <text>]
  pebble vault env run [--item <id-or-name> ...] [--tag <tag> ...] [--node <id>] [--raw] -- <cmd> [args...]
  pebble vault env export [--item <id-or-name> ...] [--tag <tag> ...] [--node <id>] [--shell sh|bash|zsh|fish|powershell] [--unset] [--raw] [--allow-tty]`)
		return nil
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "list":
		return runVaultEnvListCmd(ctx, rest, cwd, stdout, stderr)
	case "run":
		return runVaultEnvRunCmd(ctx, rest, cwd, stdout, stderr)
	case "export":
		return runVaultEnvExportCmd(ctx, rest, cwd, stdout, stderr)
	default:
		return fmt.Errorf("unknown vault env subcommand %q (expected list|run|export)", sub)
	}
}

func runVaultEnvListCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	var co connOpts
	fs := newSubFlagSet("vault env list", stderr, &co)
	nodeID := fs.String("node", "", "optional target node ID filter")
	query := fs.String("query", "", "optional search query filter")
	var tags stringSliceFlag
	fs.Var(&tags, "tag", "optional tag filter (repeatable)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	items, err := fetchVaultAPIEnvItems(ctx, resolveClient(co, cwd), tags, *nodeID, *query)
	if err != nil {
		return err
	}
	type envListEntry struct {
		ID           string   `json:"id"`
		Title        string   `json:"title"`
		EnvKeys      []string `json:"envKeys"`
		Tags         []string `json:"tags,omitempty"`
		TargetNodeID string   `json:"targetNodeId,omitempty"`
	}
	out := make([]envListEntry, 0, len(items))
	for _, it := range items {
		out = append(out, envListEntry{
			ID:           it.ID,
			Title:        it.Title,
			EnvKeys:      it.EnvKeys,
			Tags:         it.Tags,
			TargetNodeID: it.TargetNodeID,
		})
	}
	b, _ := json.Marshal(map[string]any{"items": out, "count": len(out)})
	return writeJSONOut(stdout, b)
}

func runVaultEnvRunCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	var co connOpts
	fs := newSubFlagSet("vault env run", stderr, &co)
	var items, tags stringSliceFlag
	fs.Var(&items, "item", "vault item ID or title to inject (repeatable)")
	fs.Var(&tags, "tag", "vault api_env tag selector (repeatable)")
	nodeID := fs.String("node", "", "optional target node ID filter when selecting by --tag")
	keepRaw := fs.Bool("raw", false, "preserve trailing CR/LF")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cmdArgs := fs.Args()
	if len(cmdArgs) > 0 && cmdArgs[0] == "--" {
		cmdArgs = cmdArgs[1:]
	}
	if len(cmdArgs) == 0 {
		return errors.New("command is required after --")
	}
	c := resolveClient(co, cwd)
	targetItems, err := resolveEnvTargetItems(ctx, c, items, tags, *nodeID)
	if err != nil {
		return err
	}
	envMap, secrets, revokeIDs, err := loadValidatedVaultEnvMap(ctx, c, targetItems, cwd, *keepRaw)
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

	injected := make([]string, 0, len(envMap))
	for k, v := range envMap {
		injected = append(injected, k+"="+v)
	}
	outW, errW := secretstore.NewRedactWriter(stdout, secrets), secretstore.NewRedactWriter(stderr, secrets)
	cmd := exec.CommandContext(ctx, cmdArgs[0], cmdArgs[1:]...)
	cmd.Dir = cwd
	cmd.Env = append(os.Environ(), injected...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, outW, errW
	runErr := cmd.Run()
	_ = outW.Flush()
	_ = errW.Flush()
	return runErr
}

func runVaultEnvExportCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	var co connOpts
	fs := newSubFlagSet("vault env export", stderr, &co)
	var items, tags stringSliceFlag
	fs.Var(&items, "item", "vault item ID or title to export into shell memory (repeatable)")
	fs.Var(&tags, "tag", "vault api_env tag selector (repeatable)")
	nodeID := fs.String("node", "", "optional target node ID filter when selecting by --tag")
	shell := fs.String("shell", "sh", "target shell syntax: sh|bash|zsh|fish|powershell")
	unsetOnly := fs.Bool("unset", false, "emit unset statements using metadata only (no secret checkout)")
	keepRaw := fs.Bool("raw", false, "preserve trailing CR/LF")
	allowTTY := fs.Bool("allow-tty", false, "allow printing secret export statements directly to an interactive terminal")
	if err := fs.Parse(args); err != nil {
		return err
	}

	c := resolveClient(co, cwd)
	if *unsetOnly {
		matched, err := resolveEnvItemSummaries(ctx, c, items, tags, *nodeID)
		if err != nil {
			return err
		}
		var keys []string
		for _, it := range matched {
			if len(it.EnvKeys) > 0 {
				keys = append(keys, it.EnvKeys...)
			} else {
				keys = append(keys, sanitizeEnvVarFlagName(it.Title))
			}
		}
		out, err := vault.FormatEnvUnset(keys, *shell)
		if err != nil {
			return err
		}
		_, err = io.WriteString(stdout, out)
		return err
	}

	if !*allowTTY && isTerminalWriter(stdout) {
		return errors.New("refusing to print secret env exports directly to an interactive TTY; use eval \"$(pebble vault env export ...)\", or pass --allow-tty to override")
	}
	// Enforce Human-Viewable, Agent-Opaque boundary: VaultStatus requires owner principal
	// (rejects principalExternalAgent and principalScoped with 403 vault_forbidden).
	if _, err := c.VaultStatus(ctx); err != nil {
		return fmt.Errorf("vault env export requires owner privileges: %w", err)
	}

	targetItems, err := resolveEnvTargetItems(ctx, c, items, tags, *nodeID)
	if err != nil {
		return err
	}
	envMap, _, revokeIDs, err := loadValidatedVaultEnvMap(ctx, c, targetItems, cwd, *keepRaw)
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

	out, err := vault.FormatEnvExport(envMap, *shell)
	if err != nil {
		return err
	}
	_, err = io.WriteString(stdout, out)
	return err
}

func isTerminalWriter(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok || f == nil {
		return false
	}
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

func decodeVaultItemList(raw []byte) ([]vault.ItemSummary, error) {
	var wrapped struct {
		Items []vault.ItemSummary `json:"items"`
	}
	if err := json.Unmarshal(raw, &wrapped); err == nil && wrapped.Items != nil {
		return wrapped.Items, nil
	}
	var direct []vault.ItemSummary
	if err := json.Unmarshal(raw, &direct); err != nil {
		return nil, fmt.Errorf("decode vault items: %w", err)
	}
	return direct, nil
}

func filterVaultItemsByTags(items []vault.ItemSummary, wantTags []string) []vault.ItemSummary {
	if len(wantTags) == 0 {
		return items
	}
	normWant := make([]string, 0, len(wantTags))
	for _, t := range wantTags {
		if s := strings.ToLower(strings.TrimSpace(t)); s != "" {
			normWant = append(normWant, s)
		}
	}
	if len(normWant) == 0 {
		return items
	}
	out := make([]vault.ItemSummary, 0, len(items))
	for _, it := range items {
		matched := false
		for _, tag := range it.Tags {
			if slices.Contains(normWant, strings.ToLower(strings.TrimSpace(tag))) {
				matched = true
				break
			}
		}
		if matched {
			out = append(out, it)
		}
	}
	return out
}

func fetchVaultAPIEnvItems(ctx context.Context, c *pebbleapi.Client, tags []string, nodeID, query string) ([]vault.ItemSummary, error) {
	raw, err := c.ListVaultItems(ctx, vault.KindSystemKey, strings.TrimSpace(query))
	if err != nil {
		return nil, err
	}
	items, err := decodeVaultItemList(raw)
	if err != nil {
		return nil, err
	}
	wantNode := strings.ToLower(strings.TrimSpace(nodeID))
	filtered := make([]vault.ItemSummary, 0, len(items))
	for _, it := range items {
		if it.Kind != vault.KindSystemKey {
			continue
		}
		if it.Subkind != vault.SubkindAPIEnv {
			continue
		}
		if wantNode != "" && it.TargetNodeID != "" && !strings.EqualFold(it.TargetNodeID, wantNode) {
			continue
		}
		filtered = append(filtered, it)
	}
	return filterVaultItemsByTags(filtered, tags), nil
}

func resolveEnvTargetItems(ctx context.Context, c *pebbleapi.Client, items, tags []string, nodeID string) ([]string, error) {
	if len(items) == 0 && len(tags) == 0 && strings.TrimSpace(nodeID) == "" {
		return nil, errors.New("at least one --item, --tag, or --node selector is required")
	}
	var targets []string
	seen := make(map[string]bool)
	for _, it := range items {
		if s := strings.TrimSpace(it); s != "" && !seen[s] {
			seen[s] = true
			targets = append(targets, s)
		}
	}
	if len(tags) > 0 || strings.TrimSpace(nodeID) != "" {
		matched, err := fetchVaultAPIEnvItems(ctx, c, tags, nodeID, "")
		if err != nil {
			return nil, err
		}
		for _, it := range matched {
			if !seen[it.ID] {
				seen[it.ID] = true
				targets = append(targets, it.ID)
			}
		}
	}
	if len(targets) == 0 {
		return nil, errors.New("no matching api_env vault items found")
	}
	return targets, nil
}

func resolveEnvItemSummaries(ctx context.Context, c *pebbleapi.Client, items, tags []string, nodeID string) ([]vault.ItemSummary, error) {
	if len(items) == 0 && len(tags) == 0 && strings.TrimSpace(nodeID) == "" {
		return nil, errors.New("at least one --item, --tag, or --node selector is required")
	}
	all, err := fetchVaultAPIEnvItems(ctx, c, nil, nodeID, "")
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	var out []vault.ItemSummary
	for _, sel := range items {
		s := strings.TrimSpace(sel)
		for _, it := range all {
			if strings.EqualFold(it.ID, s) || strings.EqualFold(it.Title, s) {
				if !seen[it.ID] {
					seen[it.ID] = true
					out = append(out, it)
				}
			}
		}
	}
	if len(tags) > 0 || (len(items) == 0 && strings.TrimSpace(nodeID) != "") {
		for _, it := range filterVaultItemsByTags(all, tags) {
			if !seen[it.ID] {
				seen[it.ID] = true
				out = append(out, it)
			}
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no matching api_env vault items found")
	}
	return out, nil
}

func loadValidatedVaultEnvMap(ctx context.Context, c *pebbleapi.Client, items []string, cwd string, keepRaw bool) (map[string]string, []string, []string, error) {
	callerProc := detectCallerProcessName()
	envMap := make(map[string]string)
	var redactSecrets, revokeIDs []string
	for _, it := range items {
		raw, cErr := c.CheckoutVault(ctx, pebbleapi.VaultCheckoutRequest{
			ItemID:        strings.TrimSpace(it),
			Query:         strings.TrimSpace(it),
			Kind:          vault.KindSystemKey,
			CallerProcess: callerProc,
			CallerCwd:     cwd,
			TTLSec:        120,
		})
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
		if res.Subkind != "" && res.Subkind != vault.SubkindAPIEnv {
			return nil, nil, revokeIDs, fmt.Errorf("vault item %q has subkind %q (expected %q); refusing non-env secret checkout", it, res.Subkind, vault.SubkindAPIEnv)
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
				envMap[k] = v
				if v != "" {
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
			envMap[keyName] = v
			if v != "" {
				redactSecrets = append(redactSecrets, v)
			}
		}
	}
	return envMap, redactSecrets, revokeIDs, nil
}
