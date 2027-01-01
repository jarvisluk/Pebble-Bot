package cli

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktophost"
	"bot-hub/internal/pebbleapi"
	"bot-hub/internal/protocol"
	"bot-hub/internal/update"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func runUpdateCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	action, rest := "check", args
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action, rest = strings.ToLower(strings.TrimSpace(args[0])), args[1:]
	}
	switch action {
	case "check":
		return runUpdateCheckCmd(ctx, rest, cwd, stdout, stderr)
	case "apply":
		return runUpdateApplyCmd(ctx, rest, cwd, stdout, stderr)
	case "cancel":
		return runUpdateCancelCmd(ctx, rest, cwd, stdout, stderr)
	case "status":
		return runUpdateStatusCmd(ctx, rest, cwd, stdout, stderr)
	case "auto":
		return runUpdateAutoCmd(ctx, rest, cwd, stdout, stderr)
	case "auto-apply":
		return runUpdateAutoApplyCmd(ctx, rest, cwd, stdout, stderr)
	case "peer":
		return runUpdatePeerCmd(ctx, rest, cwd, stdout, stderr)
	case "channel":
		return runUpdateChannelCmd(ctx, rest, cwd, stdout, stderr)
	case "proxy":
		return runUpdateProxyCmd(ctx, rest, cwd, stdout, stderr)
	case "__apply-app":
		return runUpdateApplyAppHelperCmd(rest, stderr)
	case "__apply-windows":
		return runUpdateApplyWindowsHelperCmd(rest, stderr)
	default:
		return fmt.Errorf("unknown update action %q (expected check|apply|cancel|status|auto|auto-apply|peer|channel|proxy)", action)
	}
}
func resolveUpdateStateDir(co connOpts, cwd string) string {
	if envDir := strings.TrimSpace(os.Getenv("PEBBLE_UPDATE_STATE_DIR")); envDir != "" {
		return envDir
	}
	cfgPath := strings.TrimSpace(co.cfg)
	if cfgPath == "" {
		cfgPath = config.LookupEnv("PEBBLE_CONFIG", "BOT_HUB_CONFIG")
	}
	if cfgPath == "" && strings.TrimSpace(cwd) != "" {
		if ws := pebbleapi.DiscoverWorkspaceContext(cwd); ws.ConfigPath != "" {
			cfgPath = ws.ConfigPath
		}
	}
	if cfgPath != "" {
		absCfg := cfgPath
		zzSet(!filepath.IsAbs(absCfg) && cwd != "", &absCfg, filepath.Join(cwd, absCfg))
		if raw, err := os.ReadFile(absCfg); err == nil {
			var doc struct {
				StateFile string `json:"stateFile"`
			}
			if json.Unmarshal(raw, &doc) == nil && strings.TrimSpace(doc.StateFile) != "" {
				root, sf := filepath.Dir(filepath.Dir(absCfg)), doc.StateFile
				zzSet(!filepath.IsAbs(sf), &sf, filepath.Join(root, sf))
				return filepath.Dir(sf)
			}
		}
		return filepath.Join(filepath.Dir(filepath.Dir(absCfg)), "state")
	}
	if cwd != "" {
		if _, err := os.Stat(filepath.Join(cwd, "config", "bots.json")); err == nil {
			return filepath.Join(cwd, "state")
		}
	}
	if dir, err := desktophost.DataDir(); err == nil && dir != "" {
		return filepath.Join(dir, "state")
	}
	return filepath.Join(cwd, "state")
}

var cliUpdateAllowPrivateHostsForTest bool

func newCLIUpdateManager(co connOpts, cwd string) *update.Manager {
	return update.NewManager(update.Options{
		StateDir:          resolveUpdateStateDir(co, cwd),
		CurrentVersion:    protocol.AppVersion,
		AllowPrivateHosts: cliUpdateAllowPrivateHostsForTest,
		SkipRollbackGuard: true,
	})
}
func isHubAuthOrPermissionError(err error) bool {
	var httpErr *pebbleapi.HTTPStatusError
	if errors.As(err, &httpErr) {
		return httpErr.StatusCode == http.StatusUnauthorized || httpErr.StatusCode == http.StatusForbidden
	}
	return false
}
func requireAdminUpdateClient(c *pebbleapi.Client, subcmd string) error {
	if err := c.Check(pebbleapi.CapUpdate, "update"); err != nil {
		return err
	}
	if c.Policy().ScopedToken {
		return fmt.Errorf("update %s requires admin credentials (scoped bot tokens cannot run offline or admin update commands; use 'pebble update apply' to request human approval or authenticate as admin with --config/--token)", subcmd)
	}
	return nil
}
func syncUpdateConfigToRunningHub(ctx context.Context, co connOpts, cwd string, patch update.ConfigPatch) (*update.Status, bool, error) {
	if strings.TrimSpace(os.Getenv("PEBBLE_UPDATE_STATE_DIR")) != "" && strings.TrimSpace(co.hubURL) == "" {
		return nil, false, nil
	}
	c := resolveClient(co, cwd)
	sctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	body, err := c.PatchUpdateConfig(sctx, patch)
	if err != nil {
		if isHubAuthOrPermissionError(err) {
			return nil, false, err
		}
		return nil, false, nil
	}
	var st update.Status
	if json.Unmarshal(body, &st) != nil {
		return nil, false, nil
	}
	return &st, true, nil
}
func runUpdateCheckCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	var co connOpts
	fs := newSubFlagSet("update check", stderr, &co)
	ch, proxy, jsonOut := fs.String("channel", "", "release channel: stable or prerelease"), fs.String("proxy", "", "http(s):// or socks5:// proxy URL"), fs.Bool("json", false, "output result as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireAdminUpdateClient(resolveClient(co, cwd), "check"); err != nil {
		return err
	}
	if c := strings.ToLower(strings.TrimSpace(*ch)); c != "" && c != update.ChannelStable && c != update.ChannelPrerelease {
		return fmt.Errorf("invalid --channel %q (expected stable or prerelease)", *ch)
	}
	if _, err := update.ValidateProxyURL(*proxy); err != nil {
		return err
	}
	var st update.Status
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	usedLiveHub := false
	if strings.TrimSpace(os.Getenv("PEBBLE_UPDATE_STATE_DIR")) == "" || strings.TrimSpace(co.hubURL) != "" {
		c := resolveClient(co, cwd)
		raw, err := c.CheckUpdate(cctx, *ch, *proxy)
		if err != nil {
			if isHubAuthOrPermissionError(err) {
				return err
			}
		} else if json.Unmarshal(raw, &st) == nil {
			usedLiveHub = true
		}
	}
	if !usedLiveHub {
		mgr := newCLIUpdateManager(co, cwd)
		st = mgr.CheckNow(cctx, *ch, *proxy)
	}
	if *jsonOut {
		b, err := json.MarshalIndent(st, "", "  ")
		if err != nil {
			return err
		}
		if _, err = fmt.Fprintln(stdout, string(b)); err != nil {
			return err
		}
		if st.State == update.StateError {
			return errors.New(st.Error)
		}
		return nil
	}
	if st.State == update.StateError {
		return errors.New(st.Error)
	}
	if st.HasUpdate && st.Latest != nil {
		fmt.Fprintf(stdout, "Update available: %s -> %s\n", st.CurrentVersion, st.Latest.Tag)
		fmt.Fprintf(stdout, "Release: %s\n", st.Latest.URL)
		if st.Latest.Notes != "" {
			fmt.Fprintf(stdout, "\n%s\n", st.Latest.Notes)
		}
		return nil
	}
	if st.Latest != nil {
		fmt.Fprintf(stdout, "Pebble %s is up to date (latest: %s)\n", st.CurrentVersion, st.Latest.Tag)
	} else {
		fmt.Fprintf(stdout, "Pebble %s is up to date (no published releases found)\n", st.CurrentVersion)
	}
	return nil
}
func runUpdateAutoCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	var co connOpts
	fs := newSubFlagSet("update auto", stderr, &co)
	jsonOut := fs.Bool("json", false, "output result as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireAdminUpdateClient(resolveClient(co, cwd), "auto"); err != nil {
		return err
	}
	pos := fs.Args()
	var patch update.ConfigPatch
	hasPatch := false
	for _, raw := range pos {
		arg := strings.ToLower(strings.TrimSpace(raw))
		switch arg {
		case "on", "true":
			v := true
			patch.AutoCheck, hasPatch = &v, true
		case "off", "false":
			v := false
			patch.AutoCheck, hasPatch = &v, true
		case "30m", "1h", "6h", "24h":
			v := arg
			patch.Interval, hasPatch = &v, true
		default:
			return fmt.Errorf("invalid argument %q (expected on|off or 30m|1h|6h|24h)", raw)
		}
	}
	var st update.Status
	if hasPatch {
		synced, ok, authErr := syncUpdateConfigToRunningHub(ctx, co, cwd, patch)
		if authErr != nil {
			return authErr
		}
		if ok {
			st = *synced
		} else {
			var err error
			if st, err = newCLIUpdateManager(co, cwd).UpdateConfig(patch); err != nil {
				return err
			}
		}
	} else {
		live, ok, authErr := fetchRunningHubUpdateStatus(ctx, co, cwd)
		if authErr != nil {
			return authErr
		}
		if ok {
			st = *live
		} else {
			st = newCLIUpdateManager(co, cwd).Status()
		}
	}
	if *jsonOut {
		b, _ := json.MarshalIndent(st.Config, "", "  ")
		_, err := fmt.Fprintln(stdout, string(b))
		return err
	}
	stateWord := zzPick(st.Config.AutoCheck, "on", "off")
	_, err := fmt.Fprintf(stdout, "autoCheck: %s (interval: %s)\n", stateWord, st.Config.Interval)
	return err
}
func runUpdateAutoApplyCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	var co connOpts
	fs := newSubFlagSet("update auto-apply", stderr, &co)
	jsonOut := fs.Bool("json", false, "output result as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireAdminUpdateClient(resolveClient(co, cwd), "auto-apply"); err != nil {
		return err
	}
	pos := fs.Args()
	if len(pos) > 1 {
		return errors.New("usage: pebble update auto-apply [on|off]")
	}
	var st update.Status
	if len(pos) == 1 {
		var val bool
		switch strings.ToLower(strings.TrimSpace(pos[0])) {
		case "on", "true":
			val = true
		case "off", "false":
			val = false
		default:
			return fmt.Errorf("invalid argument %q (expected on|off)", pos[0])
		}
		patch := update.ConfigPatch{AutoApply: &val}
		synced, ok, authErr := syncUpdateConfigToRunningHub(ctx, co, cwd, patch)
		if authErr != nil {
			return authErr
		}
		if ok {
			st = *synced
		} else {
			var err error
			if st, err = newCLIUpdateManager(co, cwd).UpdateConfig(patch); err != nil {
				return err
			}
		}
	} else {
		live, ok, authErr := fetchRunningHubUpdateStatus(ctx, co, cwd)
		if authErr != nil {
			return authErr
		}
		if ok {
			st = *live
		} else {
			st = newCLIUpdateManager(co, cwd).Status()
		}
	}
	if *jsonOut {
		b, _ := json.MarshalIndent(st.Config, "", "  ")
		_, err := fmt.Fprintln(stdout, string(b))
		return err
	}
	word := zzPick(st.Config.AutoApply, "on", "off")
	_, err := fmt.Fprintf(stdout, "autoApply: %s\n", word)
	return err
}
func runUpdatePeerCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	var co connOpts
	fs := newSubFlagSet("update peer", stderr, &co)
	jsonOut := fs.Bool("json", false, "output result as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireAdminUpdateClient(resolveClient(co, cwd), "peer"); err != nil {
		return err
	}
	pos := fs.Args()
	if len(pos) > 1 {
		return errors.New("usage: pebble update peer [on|off]")
	}
	var st update.Status
	if len(pos) == 1 {
		var val bool
		switch strings.ToLower(strings.TrimSpace(pos[0])) {
		case "on", "true":
			val = true
		case "off", "false":
			val = false
		default:
			return fmt.Errorf("invalid argument %q (expected on|off)", pos[0])
		}
		patch := update.ConfigPatch{AutoFollowPeers: &val}
		synced, ok, authErr := syncUpdateConfigToRunningHub(ctx, co, cwd, patch)
		if authErr != nil {
			return authErr
		}
		if ok {
			st = *synced
		} else {
			var err error
			if st, err = newCLIUpdateManager(co, cwd).UpdateConfig(patch); err != nil {
				return err
			}
		}
	} else {
		live, ok, authErr := fetchRunningHubUpdateStatus(ctx, co, cwd)
		if authErr != nil {
			return authErr
		}
		if ok {
			st = *live
		} else {
			st = newCLIUpdateManager(co, cwd).Status()
		}
	}
	if *jsonOut {
		b, _ := json.MarshalIndent(st.Config, "", "  ")
		_, err := fmt.Fprintln(stdout, string(b))
		return err
	}
	word := zzPick(st.Config.AutoFollowPeers, "on", "off")
	_, err := fmt.Fprintf(stdout, "autoFollowPeers: %s\n", word)
	return err
}
func runUpdateChannelCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	var co connOpts
	fs := newSubFlagSet("update channel", stderr, &co)
	jsonOut := fs.Bool("json", false, "output result as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireAdminUpdateClient(resolveClient(co, cwd), "channel"); err != nil {
		return err
	}
	pos := fs.Args()
	if len(pos) > 1 {
		return errors.New("usage: pebble update channel [stable|prerelease]")
	}
	var st update.Status
	if len(pos) == 1 {
		ch := strings.ToLower(strings.TrimSpace(pos[0]))
		patch := update.ConfigPatch{Channel: &ch}
		synced, ok, authErr := syncUpdateConfigToRunningHub(ctx, co, cwd, patch)
		if authErr != nil {
			return authErr
		}
		if ok {
			st = *synced
		} else {
			var err error
			if st, err = newCLIUpdateManager(co, cwd).UpdateConfig(patch); err != nil {
				return err
			}
		}
	} else {
		live, ok, authErr := fetchRunningHubUpdateStatus(ctx, co, cwd)
		if authErr != nil {
			return authErr
		}
		if ok {
			st = *live
		} else {
			st = newCLIUpdateManager(co, cwd).Status()
		}
	}
	if *jsonOut {
		b, _ := json.MarshalIndent(st.Config, "", "  ")
		_, err := fmt.Fprintln(stdout, string(b))
		return err
	}
	_, err := fmt.Fprintf(stdout, "channel: %s\n", st.Config.Channel)
	return err
}
func runUpdateProxyCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	var co connOpts
	fs := newSubFlagSet("update proxy", stderr, &co)
	jsonOut := fs.Bool("json", false, "output result as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireAdminUpdateClient(resolveClient(co, cwd), "proxy"); err != nil {
		return err
	}
	pos := fs.Args()
	if len(pos) > 1 {
		return errors.New("usage: pebble update proxy [<url>|off]")
	}
	var st update.Status
	if len(pos) == 1 {
		val := strings.TrimSpace(pos[0])
		zzSet(strings.EqualFold(val, "off") || strings.EqualFold(val, "none"), &val, "")
		patch := update.ConfigPatch{Proxy: &val}
		synced, ok, authErr := syncUpdateConfigToRunningHub(ctx, co, cwd, patch)
		if authErr != nil {
			return authErr
		}
		if ok {
			st = *synced
		} else {
			var err error
			if st, err = newCLIUpdateManager(co, cwd).UpdateConfig(patch); err != nil {
				return err
			}
		}
	} else {
		live, ok, authErr := fetchRunningHubUpdateStatus(ctx, co, cwd)
		if authErr != nil {
			return authErr
		}
		if ok {
			st = *live
		} else {
			st = newCLIUpdateManager(co, cwd).Status()
		}
	}
	if *jsonOut {
		b, _ := json.MarshalIndent(st.Config, "", "  ")
		_, err := fmt.Fprintln(stdout, string(b))
		return err
	}
	if st.Config.Proxy == "" {
		_, err := fmt.Fprintln(stdout, "proxy: off")
		return err
	}
	_, err := fmt.Fprintf(stdout, "proxy: %s\n", st.Config.Proxy)
	return err
}
func fetchRunningHubUpdateStatus(ctx context.Context, co connOpts, cwd string) (*update.Status, bool, error) {
	if strings.TrimSpace(os.Getenv("PEBBLE_UPDATE_STATE_DIR")) != "" && strings.TrimSpace(co.hubURL) == "" {
		return nil, false, nil
	}
	c := resolveClient(co, cwd)
	sctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	body, err := c.GetUpdateStatus(sctx)
	if err != nil {
		if isHubAuthOrPermissionError(err) {
			return nil, false, err
		}
		return nil, false, nil
	}
	var st update.Status
	if json.Unmarshal(body, &st) != nil {
		return nil, false, nil
	}
	return &st, true, nil
}
func runUpdateStatusCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	var co connOpts
	fs := newSubFlagSet("update status", stderr, &co)
	jsonOut := fs.Bool("json", false, "output result as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireAdminUpdateClient(resolveClient(co, cwd), "status"); err != nil {
		return err
	}
	var st update.Status
	live, ok, authErr := fetchRunningHubUpdateStatus(ctx, co, cwd)
	if authErr != nil {
		return authErr
	}
	if ok {
		st = *live
	} else {
		st = newCLIUpdateManager(co, cwd).Status()
	}
	if *jsonOut {
		b, err := json.MarshalIndent(st, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(stdout, string(b))
		return err
	}
	fmt.Fprintf(stdout, "Version: %s (state: %s)\n", st.CurrentVersion, st.State)
	if st.SelfUpdateSupported {
		fmt.Fprintf(stdout, "Self-update: supported (%s)\n", st.InstallKind)
	} else if st.SelfUpdateReason != "" {
		fmt.Fprintf(stdout, "Self-update: unavailable (%s)\n", st.SelfUpdateReason)
	}
	if st.TargetVersion != "" {
		if st.LocalSource {
			fmt.Fprintf(stdout, "Target: v%s (local build, progress: %d%%)\n", st.TargetVersion, st.Progress)
		} else if st.SourcePeer != "" {
			fmt.Fprintf(stdout, "Target: v%s (from peer %s, progress: %d%%)\n", st.TargetVersion, st.SourcePeer, st.Progress)
		} else {
			fmt.Fprintf(stdout, "Target: v%s (progress: %d%%)\n", st.TargetVersion, st.Progress)
		}
	}
	if st.Config.AutoApply {
		fmt.Fprintln(stdout, "Auto-apply when idle: on")
	} else {
		fmt.Fprintln(stdout, "Auto-apply when idle: off")
	}
	if st.Config.AutoFollowPeers {
		fmt.Fprintln(stdout, "Peer auto-update: on")
	} else {
		fmt.Fprintln(stdout, "Peer auto-update: off")
	}
	if st.RolledBackFrom != "" {
		fmt.Fprintf(stdout, "Rolled back from: v%s (%s)\n", st.RolledBackFrom, st.RollbackReason)
	}
	if st.Drain != nil {
		if st.State == update.StateWaitingIdle {
			fmt.Fprintf(stdout, "Waiting for idle (%ds): turns=%d queued=%d tasks=%d pendingInputs=%d\n", st.Drain.IdleSeconds, st.Drain.ActiveTurns, st.Drain.QueuedTurns, st.Drain.ActiveTasks, st.Drain.PendingInputs)
		} else {
			fmt.Fprintf(stdout, "Draining: turns=%d queued=%d tasks=%d pendingInputs=%d\n", st.Drain.ActiveTurns, st.Drain.QueuedTurns, st.Drain.ActiveTasks, st.Drain.PendingInputs)
		}
	}
	if st.HasUpdate && st.Latest != nil {
		fmt.Fprintf(stdout, "Available: %s (%s)\n", st.Latest.Tag, st.Latest.URL)
	}
	if st.Error != "" {
		fmt.Fprintf(stdout, "Error: %s\n", st.Error)
	}
	return nil
}
func parseIdleWaitSeconds(raw string) (int, error) {
	s := strings.TrimSpace(raw)
	if s == "" || s == "0" {
		return 0, nil
	}
	if sec, err := strconv.Atoi(s); err == nil {
		if sec < 0 {
			return 0, errors.New("--when-idle must be >= 0")
		}
		return sec, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("invalid --when-idle %q (expected seconds or duration like 30s, 2m)", raw)
	}
	if d < 0 {
		return 0, errors.New("--when-idle must be >= 0")
	}
	if d == 0 {
		return 0, nil
	}
	sec := int((d + time.Second - 1) / time.Second)
	sec = max(sec, 1)
	return sec, nil
}
func runUpdateApplyCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	var co connOpts
	fs := newSubFlagSet("update apply", stderr, &co)
	version, ch, proxy, fromPath, fromPeer, whenIdle, timeoutSec := fs.String("version", "", "target release version or tag (defaults to latest available)"), fs.String("channel", "", "release channel: stable or prerelease"), fs.String("proxy", "", "http(s):// or socks5:// proxy URL"), fs.String("from", "", "local Pebble.app bundle or pebble binary path to install instead of downloading"), fs.String("from-peer", "", "peer host ID to pull update bundle from over the node network"), fs.String("when-idle", "", "wait for continuous hub idle duration before restarting (e.g. 30s, 2m; 0 drains immediately)"), fs.Int("timeout", 0, "optional drain/idle wait timeout in seconds (0 waits until idle or cancelled)")
	force, noWait, waitFlag, jsonOut := fs.Bool("force", false, "re-apply even if already on target version"), fs.Bool("no-wait", false, "return immediately after starting update on running hub (auto-enabled inside bot turns)"), fs.Bool("wait", false, "wait synchronously for human approval before returning"), fs.Bool("json", false, "output result as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := rejectSubBotTask("update apply"); err != nil {
		return err
	}
	client := resolveClient(co, cwd)
	if err := client.Check(pebbleapi.CapUpdate, "update"); err != nil {
		return err
	}
	isScoped := client.Policy().ScopedToken
	if c := strings.ToLower(strings.TrimSpace(*ch)); c != "" && c != update.ChannelStable && c != update.ChannelPrerelease {
		return fmt.Errorf("invalid --channel %q (expected stable or prerelease)", *ch)
	}
	if _, err := update.ValidateProxyURL(*proxy); err != nil {
		return err
	}
	if *timeoutSec < 0 {
		return errors.New("--timeout must be >= 0")
	}
	idleSec, err := parseIdleWaitSeconds(*whenIdle)
	if err != nil {
		return err
	}
	absFrom := strings.TrimSpace(*fromPath)
	if absFrom != "" {
		zzSet(!filepath.IsAbs(absFrom) && strings.TrimSpace(cwd) != "", &absFrom, filepath.Join(cwd, absFrom))
		resolved, absErr := filepath.Abs(absFrom)
		if absErr != nil {
			return fmt.Errorf("resolve --from path: %w", absErr)
		}
		absFrom = filepath.Clean(resolved)
	}
	inBotTurn := strings.TrimSpace(os.Getenv("PEBBLE_BOT_ID")) != ""
	effectiveNoWait := *noWait || (!*waitFlag && (inBotTurn || isScoped))
	if isScoped {
		if !*jsonOut {
			if *waitFlag {
				fmt.Fprintln(stderr, "Requesting human approval in Pebble to apply update (waiting for confirmation)...")
			} else {
				fmt.Fprintln(stderr, "Sending persistent update approval card to Pebble...")
			}
		}
		reqBody := map[string]any{"version": strings.TrimSpace(*version), "channel": strings.TrimSpace(*ch), "proxy": strings.TrimSpace(*proxy), "localPath": absFrom, "fromPeer": strings.TrimSpace(*fromPeer), "idleSeconds": idleSec, "drainTimeoutSec": *timeoutSec, "force": *force, "wait": *waitFlag}
		raw, err := client.ApplyUpdate(ctx, reqBody)
		if err != nil {
			var httpErr *pebbleapi.HTTPStatusError
			if !errors.As(err, &httpErr) {
				return fmt.Errorf("update apply with a scoped bot token requires a running Pebble hub for human approval (offline fallback is disabled): %w", err)
			}
			return err
		}
		var st update.Status
		if err := json.Unmarshal(raw, &st); err != nil {
			return err
		}
		if *jsonOut {
			b, _ := json.MarshalIndent(st, "", "  ")
			_, err := fmt.Fprintln(stdout, string(b))
			return err
		}
		if st.State == update.StatePendingApproval {
			targetLabel := st.TargetVersion
			if targetLabel == "" {
				targetLabel = "latest"
			}
			if st.ApprovalExpiresAt != "" {
				fmt.Fprintf(stdout, "Persistent update approval card sent: %s -> %s (approvalId: %s, valid until %s). Confirm in Pebble anytime to apply automatically.\n", st.CurrentVersion, targetLabel, st.ApprovalID, st.ApprovalExpiresAt)
			} else {
				fmt.Fprintf(stdout, "Persistent update approval card sent: %s -> %s (approvalId: %s). Confirm in Pebble anytime to apply automatically.\n", st.CurrentVersion, targetLabel, st.ApprovalID)
			}
			return nil
		}
		if !update.IsApplyingState(st.State) {
			fmt.Fprintf(stdout, "Pebble %s is already up to date\n", st.CurrentVersion)
			return nil
		}
		if st.State == update.StateWaitingIdle && st.Drain != nil {
			fmt.Fprintf(stdout, "Update approved and armed: %s -> v%s (waiting for %ds idle before restart)\n", st.CurrentVersion, st.TargetVersion, st.Drain.IdleSeconds)
		} else {
			fmt.Fprintf(stdout, "Update approved and started: %s -> v%s (state: %s)\n", st.CurrentVersion, st.TargetVersion, st.State)
		}
		return nil
	}
	_, hubAlive, authErr := fetchRunningHubUpdateStatus(ctx, co, cwd)
	if authErr != nil {
		return authErr
	}
	if hubAlive {
		reqBody := map[string]any{"version": strings.TrimSpace(*version), "channel": strings.TrimSpace(*ch), "proxy": strings.TrimSpace(*proxy), "localPath": absFrom, "fromPeer": strings.TrimSpace(*fromPeer), "idleSeconds": idleSec, "drainTimeoutSec": *timeoutSec, "force": *force, "wait": *waitFlag}
		raw, err := client.ApplyUpdate(ctx, reqBody)
		if err != nil {
			return err
		}
		var st update.Status
		if err := json.Unmarshal(raw, &st); err != nil {
			return err
		}
		if st.State == update.StatePendingApproval {
			if *jsonOut {
				b, _ := json.MarshalIndent(st, "", "  ")
				_, err := fmt.Fprintln(stdout, string(b))
				return err
			}
			targetLabel := st.TargetVersion
			if targetLabel == "" {
				targetLabel = "latest"
			}
			if st.ApprovalExpiresAt != "" {
				fmt.Fprintf(stdout, "Persistent update approval card sent: %s -> %s (approvalId: %s, valid until %s). Confirm in Pebble anytime to apply automatically.\n", st.CurrentVersion, targetLabel, st.ApprovalID, st.ApprovalExpiresAt)
			} else {
				fmt.Fprintf(stdout, "Persistent update approval card sent: %s -> %s (approvalId: %s). Confirm in Pebble anytime to apply automatically.\n", st.CurrentVersion, targetLabel, st.ApprovalID)
			}
			return nil
		}
		if effectiveNoWait || !update.IsApplyingState(st.State) {
			if *jsonOut {
				b, _ := json.MarshalIndent(st, "", "  ")
				_, err := fmt.Fprintln(stdout, string(b))
				return err
			}
			if !update.IsApplyingState(st.State) {
				fmt.Fprintf(stdout, "Pebble %s is already up to date\n", st.CurrentVersion)
				return nil
			}
			if st.State == update.StateWaitingIdle && st.Drain != nil {
				fmt.Fprintf(stdout, "Update armed: %s -> v%s (waiting for %ds idle before restart)\n", st.CurrentVersion, st.TargetVersion, st.Drain.IdleSeconds)
			} else {
				fmt.Fprintf(stdout, "Update started: %s -> v%s (state: %s)\n", st.CurrentVersion, st.TargetVersion, st.State)
			}
			return nil
		}
		lastLine := ""
		printProgress := func(cur update.Status) {
			if *jsonOut {
				return
			}
			line := fmt.Sprintf("state=%s", cur.State)
			switch cur.State {
			case update.StateDownloading:
				line = fmt.Sprintf("Downloading v%s (%d%%)...", cur.TargetVersion, cur.Progress)
			case update.StateVerifying:
				line = fmt.Sprintf("Verifying v%s...", cur.TargetVersion)
			case update.StateWaitingIdle:
				if cur.Drain != nil {
					line = fmt.Sprintf("Waiting for %ds idle before restarting (turns=%d, queued=%d, tasks=%d, pendingInputs=%d)...", cur.Drain.IdleSeconds, cur.Drain.ActiveTurns, cur.Drain.QueuedTurns, cur.Drain.ActiveTasks, cur.Drain.PendingInputs)
				} else {
					line = "Waiting for hub to become idle before restarting..."
				}
			case update.StateDraining:
				if cur.Drain != nil {
					line = fmt.Sprintf("Waiting for %d active jobs to finish before restarting (turns=%d, queued=%d, tasks=%d, pendingInputs=%d)...", cur.Drain.Total(), cur.Drain.ActiveTurns, cur.Drain.QueuedTurns, cur.Drain.ActiveTasks, cur.Drain.PendingInputs)
				} else {
					line = "Draining active work before restarting..."
				}
			case update.StateRestarting:
				line = fmt.Sprintf("Restarting Pebble into v%s...", cur.TargetVersion)
			}
			if line != lastLine {
				lastLine = line
				fmt.Fprintln(stderr, line)
			}
		}
		printProgress(st)
		targetVer, ticker := st.TargetVersion, time.NewTicker(400*time.Millisecond)
		defer ticker.Stop()
		sawRestart := st.State == update.StateRestarting
		var restartDeadline time.Time
		if sawRestart {
			restartDeadline = time.Now().Add(30 * time.Second)
		}
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-ticker.C:
			}
			cur, ok, pollErr := fetchRunningHubUpdateStatus(ctx, co, cwd)
			if pollErr != nil {
				return pollErr
			}
			if !ok {
				if !sawRestart {
					sawRestart = true
					restartDeadline = time.Now().Add(30 * time.Second)
				}
				if time.Now().After(restartDeadline) {
					return errors.New("timed out waiting for hub to come back after restart")
				}
				continue
			}
			printProgress(*cur)
			if cur.State == update.StateRestarting {
				if !sawRestart {
					sawRestart = true
					restartDeadline = time.Now().Add(30 * time.Second)
				}
				continue
			}
			if sawRestart && !update.IsApplyingState(cur.State) {
				if *jsonOut {
					b, _ := json.MarshalIndent(cur, "", "  ")
					_, err := fmt.Fprintln(stdout, string(b))
					return err
				}
				fmt.Fprintf(stdout, "Pebble restarted cleanly on v%s\n", cur.CurrentVersion)
				return nil
			}
			if !update.IsApplyingState(cur.State) {
				if *jsonOut {
					b, _ := json.MarshalIndent(cur, "", "  ")
					_, _ = fmt.Fprintln(stdout, string(b))
				}
				if cur.State == update.StateError {
					return errors.New(cur.Error)
				}
				if !*jsonOut {
					if targetVer != "" && cur.CurrentVersion == targetVer {
						fmt.Fprintf(stdout, "Updated Pebble to v%s\n", cur.CurrentVersion)
					} else {
						fmt.Fprintf(stdout, "Update finished with state %s (version %s)\n", cur.State, cur.CurrentVersion)
					}
				}
				return nil
			}
		}
	}
	if strings.TrimSpace(*fromPeer) != "" {
		return errors.New("--from-peer requires a running Pebble hub")
	}
	mgr := newCLIUpdateManager(co, cwd)
	st, err := mgr.ApplySync(ctx, update.ApplyOptions{Version: strings.TrimSpace(*version), Channel: strings.TrimSpace(*ch), Proxy: strings.TrimSpace(*proxy), LocalPath: absFrom, Force: *force, NoRestart: true})
	if *jsonOut {
		b, _ := json.MarshalIndent(st, "", "  ")
		_, _ = fmt.Fprintln(stdout, string(b))
	}
	if err != nil {
		return err
	}
	if !*jsonOut {
		if absFrom != "" {
			fmt.Fprintf(stdout, "Updated Pebble from local build -> v%s\n", st.CurrentVersion)
		} else if st.State == update.StateUpToDate && st.CurrentVersion != protocol.AppVersion {
			fmt.Fprintf(stdout, "Updated Pebble: %s -> %s\n", protocol.AppVersion, st.CurrentVersion)
		} else {
			fmt.Fprintf(stdout, "Pebble %s is up to date\n", st.CurrentVersion)
		}
	}
	return nil
}
func runUpdateCancelCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	var co connOpts
	fs := newSubFlagSet("update cancel", stderr, &co)
	jsonOut := fs.Bool("json", false, "output result as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	client := resolveClient(co, cwd)
	if err := requireAdminUpdateClient(client, "cancel"); err != nil {
		return err
	}
	raw, err := client.CancelUpdate(ctx)
	if err != nil {
		return err
	}
	var st update.Status
	if err := json.Unmarshal(raw, &st); err != nil {
		return err
	}
	if *jsonOut {
		b, _ := json.MarshalIndent(st, "", "  ")
		_, err := fmt.Fprintln(stdout, string(b))
		return err
	}
	fmt.Fprintf(stdout, "Update cancelled (state: %s)\n", st.State)
	return nil
}

type intSliceFlag []int

func (s *intSliceFlag) String() string { return fmt.Sprint([]int(*s)) }
func (s *intSliceFlag) Set(val string) error {
	n, err := strconv.Atoi(strings.TrimSpace(val))
	if err != nil {
		return err
	}
	*s = append(*s, n)
	return nil
}
func runUpdateApplyAppHelperCmd(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("update __apply-app", flag.ContinueOnError)
	fs.SetOutput(stderr)
	target, staged, stageDir, relaunch := fs.String("target", "", "target .app bundle path"), fs.String("staged", "", "staged .app bundle path"), fs.String("stage-dir", "", "staging parent directory to clean up"), fs.Bool("relaunch", false, "relaunch target app after swap")
	var waitPIDs intSliceFlag
	fs.Var(&waitPIDs, "wait-pid", "PID to wait for exit before swapping (repeatable)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return update.ApplyAppSwapHelper(update.AppSwapHelperOptions{TargetApp: *target, StagedApp: *staged, StageDir: *stageDir, WaitPIDs: waitPIDs, Relaunch: *relaunch})
}
func runUpdateApplyWindowsHelperCmd(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("update __apply-windows", flag.ContinueOnError)
	fs.SetOutput(stderr)
	target := fs.String("target", "", "target Windows .exe or app directory path")
	staged := fs.String("staged", "", "staged Windows .exe or app directory path")
	stageDir := fs.String("stage-dir", "", "staging parent directory to clean up")
	stateDir := fs.String("state-dir", "", "state directory for rollback health marker")
	prevVer := fs.String("prev-version", "", "previous version string")
	newVer := fs.String("new-version", "", "new version string")
	relaunch := fs.Bool("relaunch", false, "relaunch target after swap")
	var waitPIDs intSliceFlag
	fs.Var(&waitPIDs, "wait-pid", "PID to wait for exit before swapping (repeatable)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return update.ApplyWindowsSwapHelper(update.WindowsSwapHelperOptions{
		TargetPath:      *target,
		StagedPath:      *staged,
		StageDir:        *stageDir,
		StateDir:        *stateDir,
		PreviousVersion: *prevVer,
		NewVersion:      *newVer,
		WaitPIDs:        waitPIDs,
		Relaunch:        *relaunch,
	})
}
