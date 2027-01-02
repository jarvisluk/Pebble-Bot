package cli

import (
	"bot-hub/internal/channel"
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/desktophost"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/mcp"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/runnerd"
	"bot-hub/internal/runtimeenv"
	"bot-hub/internal/scheduler"
	"bot-hub/internal/state"
	"bot-hub/internal/tunnel"
	"bot-hub/internal/update"
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

func Main(args []string) {
	cwd, _ := os.Getwd()
	if code := runMain(args, cwd, os.Stdin, os.Stdout, os.Stderr); code != 0 {
		os.Exit(code)
	}
}
func runMain(args []string, cwd string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) < 1 {
		fmt.Fprintln(stdout, usageText())
		return 1
	}
	sub := args[0]
	if sub == "help" || sub == "-h" || sub == "--help" {
		fmt.Fprintln(stdout, usageText())
		return 0
	}
	if sub == "version" || sub == "--version" || sub == "-v" {
		return runVersion(args[1:], stdout, stderr)
	}
	if sub == "mcp" {
		return runMCP(args[1:], cwd, stdin, stdout, stderr)
	}
	if sub == "connect" {
		runConnect(args[1:])
		return 0
	}
	if sub == "host-daemon" {
		runHostDaemon(args[1:])
		return 0
	}
	if sub == "__perm-probe" {
		return desktop.RunPermissionProbe(stdout)
	}
	if sub == "runner-daemon" {
		return runRunnerDaemon(args[1:], cwd, stderr)
	}
	if sub == "worktree" {
		return runWorktreeMain(context.Background(), args[1:], cwd, stdout, stderr)
	}
	if sub == "init" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runInitMain(ctx, args[1:], cwd, stdout, stderr)
	}
	if sub == "join" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runJoinMain(ctx, args[1:], cwd, stdout, stderr)
	}
	if sub == "mesh" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runMeshMain(ctx, args[1:], cwd, stdout, stderr)
	}
	if sub == "ssh" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runSSHMain(ctx, args[1:], cwd, stdin, stdout, stderr)
	}
	if sub == "browser" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runBrowserMain(ctx, args[1:], stdout, stderr)
	}
	if sub == "gui" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runGUIMain(ctx, args[1:], stdout, stderr)
	}
	if sub == "open" {
		return runOpenMain(args[1:], cwd, stdout, stderr)
	}
	if sub == "chat" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err := runChatViaAPI(ctx, args[1:], cwd, stdin, stdout, stderr); err != nil {
			if !errors.Is(err, flag.ErrHelp) {
				fmt.Fprintf(stderr, "chat error: %v\n", err)
			}
			return 1
		}
		return 0
	}
	switch sub {
	case "bot", "stage", "terminal", "card", "secret", "vault", "settings", "session", "cache", "routine", "workload", "task", "ripple", "memory", "node", "project", "desktop", "health", "sync", "update":
		return runCommand(context.Background(), args, cwd, stdout, stderr)
	case "serve", "status":
	default:
		fmt.Fprintf(stderr, "unknown command: %s\n", sub)
		fmt.Fprintln(stdout, usageText())
		return 1
	}
	fs := flag.NewFlagSet(sub, flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgFlag := fs.String("config", "", "path to bots.json config file")
	var autoDesktop *bool
	if sub == "serve" {
		autoDesktop = fs.Bool("auto-desktop", false, "auto install headless Linux virtual desktop dependencies if missing")
	}
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if cwd == "" {
		var err error
		cwd, err = os.Getwd()
		if err != nil {
			log.Fatalf("getwd: %v", err)
		}
	}
	if sub == "status" {
		if err := runStatusReadOnly(cwd, *cfgFlag, stdout); err != nil {
			fmt.Fprintf(stderr, "status error: %v\n", err)
			return 1
		}
		return 0
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	h, cfgPath, err := loadWithRunner(ctx, cwd, *cfgFlag, true)
	if err != nil {
		fmt.Fprintf(stderr, "serve error: %v\n", err)
		return 1
	}
	if (autoDesktop != nil && *autoDesktop) || h.Config().Desktop.AutoInstall {
		go maybeAutoSetupDesktop(ctx, h)
	}
	restartReq, err := runServe(ctx, h, cfgPath)
	h.Close()
	if err != nil {
		log.Fatal(err)
	}
	if restartReq != nil && restartReq.Exec != nil {
		log.Printf("[update] restarting pebble into v%s", restartReq.NewVersion)
		if execErr := restartReq.Exec(); execErr != nil {
			log.Fatalf("[update] restart failed: %v", execErr)
		}
	}
	return 0
}
func usageText() string {
	return `Usage:
  pebble serve  [-config path] [-auto-desktop]                   Start Web UI, HTTP API, and scheduler
  pebble open   [--url url] [--config path] [--browser path] [--no-app] [--json] Open Pebble Web UI in a standalone Chromium --app window (or system browser fallback)
  pebble chat   [-config path] [bot]                             Interactive terminal chat with a bot
  pebble status [-config path]                                   Show configured bots and persisted sessions
  pebble mcp     [--hub-url url] [--bot-id id] [--config path] [--toolset core|full|vault] [--vault] Run stdio MCP server exposing runtime or vault primitives
  pebble connect [-listen addr] [-node] <tailcat-link>           Reach a remote Pebble hub over Tailcat (optionally register as a node)
  pebble mesh     <id|listen|ping|relay> [flags]                 Inspect mesh peer identity, run a listener/relay, or ping a peer
  pebble ssh      [flags] <peer-addr-or-id> [-- <cmd>]           Run commands or open a persistent shell over encrypted QUIC StreamSSH
  pebble bot      <list|get|create|update|delete|preflight|bootstrap|message|send> [flags] Manage bots or send messages via running Hub API
  pebble stage    <open> [flags]                                 Submit a Stage side tab and chat jump card
  pebble terminal <list|read> [flags]                            Inspect read-only Stage terminal sessions and output
  pebble card     <send> [flags]                                 Post a persistent interactive confirmation card in chat
  pebble secret   <request|revoke|exec> [flags]                  Request private credentials, revoke temp files, or exec with redacted output
  pebble vault    <status|list|add|delete|reveal|checkout|exec|ssh|sudo|import|export|install-agent> [flags] Post-quantum synced credential vault & zero-plaintext agent injection
  pebble settings <get|models|set> [flags]                       Read or update global Pebble settings and list available models
  pebble session  <list|recall|rotate|search> [flags]            Inspect, recall, rotate, or search bot sessions
  pebble cache    <list|probe|cancel|delete> [flags]             Inspect or manually probe prompt cache TTL windows
  pebble routine  <list|create|upsert|update|delete|run|preflight> [flags] Manage and trigger scheduled routines
  pebble workload <list|claim|heartbeat|release> [flags]         Manage Mesh-replicated stateful workload leases
  pebble task     <list|get|spawn|read|send|cancel|keep-waiting|approve|diff|rollback|land|update> [flags] Manage durable background bot tasks
  pebble ripple   <start|list|status|add|post|read|diff|model|land|retire|close|pause|resume> [flags] Coordinate parallel named sub-sessions over a shared board
  pebble worktree <list|prune|remove> [flags]                    Inspect and garbage-collect isolated task/Ripple worktrees
  pebble memory   <search|list|get|save|forget|status|dream|reindex|import-magpie|embed> [flags] Manage native Pebble memories
  pebble node     <list|exec|file> [flags]                       List or invoke remote computer nodes
  pebble project  <list|get|create|update|delete|attach|checkout|sync|status|log|diff|context> [flags] Manage and inspect cross-node synced Git projects & context
  pebble browser  <open|snapshot|click|fill|type|press|scroll|get|eval|screenshot|wait|tab|close|sessions> [flags] Native pure-Go CDP browser automation
  pebble gui      <apps|windows|launch|close-app|snapshot|click|dblclick|set-value|type|press|scroll|screenshot> [flags] Native OS accessibility & GUI automation
  pebble desktop  <task|takeover|setup|power|targets|focus|window> [flags] Delegate desktop GUI tasks, borrow virtual display windows, setup, or power
  pebble health   [--only-issues] [--json] [--stuck-sec N] [--no-harnesses] Check fleet health (harnesses, stuck lanes/tasks, routine/watch errors)
  pebble sync     conflicts <list|resolve> [flags]               Inspect or resolve cross-node file sync conflicts
  pebble update   [check|apply|cancel|status|auto|peer|channel|proxy] [flags] Check, apply (graceful drain + restart), and configure updates
  pebble version  [--json]                                       Print Pebble version and build metadata`
}
func printUsage() { fmt.Println(usageText()) }
func runVersion(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	fs.SetOutput(stderr)
	jsonFlag := fs.Bool("json", false, "output version info as JSON")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := writeVersion(stdout, *jsonFlag); err != nil {
		fmt.Fprintf(stderr, "version error: %v\n", err)
		return 1
	}
	return 0
}
func writeVersion(w io.Writer, jsonOut bool) error {
	return writeVersionInfo(w, jsonOut, protocol.AppVersion, protocol.BuildCommit, protocol.BuildDate, protocol.CurrentProtocol)
}

func writeVersionInfo(w io.Writer, jsonOut bool, version, commit, buildDate string, protoVer int) error {
	if jsonOut {
		payload := struct {
			Version         string `json:"version"`
			Commit          string `json:"commit,omitempty"`
			BuildDate       string `json:"buildDate,omitempty"`
			ProtocolVersion int    `json:"protocolVersion"`
		}{Version: version, Commit: commit, BuildDate: buildDate, ProtocolVersion: protoVer}
		enc := json.NewEncoder(w)
		return enc.Encode(payload)
	}
	var meta []string
	if commit != "" {
		meta = append(meta, commit)
	}
	if buildDate != "" {
		meta = append(meta, "built "+buildDate)
	}
	if len(meta) > 0 {
		_, err := fmt.Fprintf(w, "pebble %s (%s)\n", version, strings.Join(meta, ", "))
		return err
	}
	_, err := fmt.Fprintf(w, "pebble %s\n", version)
	return err
}
func runHostDaemon(args []string) {
	runtimeenv.ConfigureProcessMemoryOnce(runtimeenv.ProfileServer)
	fs := flag.NewFlagSet("host-daemon", flag.ExitOnError)
	dirFlag := fs.String("dir", "", "override desktop host data directory")
	_ = fs.Parse(args)
	desktophost.ShellEnv()
	dir := strings.TrimSpace(*dirFlag)
	if dir == "" {
		var err error
		dir, err = desktophost.DataDir()
		if err != nil {
			log.Fatal(err)
		}
	} else if err := os.MkdirAll(dir, 0o700); err != nil {
		log.Fatal(err)
	}
	_ = os.Chdir(dir)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := desktophost.RunDaemon(ctx, desktophost.DaemonOptions{Dir: dir, ServeLocal: Serve, ServeLocalWithRestart: ServeWithRestart}); err != nil {
		log.Fatal(err)
	}
}
func isLoopbackHost(hostport string) bool {
	host := strings.TrimSpace(hostport)
	if host == "" {
		return false
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	} else if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	host = strings.ToLower(host)
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}
func requireLoopbackHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLoopbackHost(r.Host) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"invalid host"}`))
			return
		}
		next.ServeHTTP(w, r)
	})
}
func newConnectProxyHandler(tr http.RoundTripper) http.Handler {
	rp := &httputil.ReverseProxy{
		Transport: tr, FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = "http"
			pr.Out.URL.Host = pr.In.Host
			pr.Out.Host = pr.In.Host
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, proxyErr error) {
			if errors.Is(proxyErr, context.Canceled) || r.Context().Err() != nil {
				return
			}
			w.WriteHeader(http.StatusBadGateway)
		},
	}
	return requireLoopbackHost(rp)
}
func serveConnectProxy(ctx context.Context, ln net.Listener, tr http.RoundTripper) error {
	srv, errCh := &http.Server{Handler: newConnectProxyHandler(tr), ReadHeaderTimeout: 10 * time.Second, BaseContext: func(net.Listener) context.Context { return ctx }}, make(chan error, 1)
	go func() { errCh <- srv.Serve(ln) }()
	select {
	case <-ctx.Done():
		sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := srv.Shutdown(sctx); err != nil {
			_ = srv.Close()
		}
		<-errCh
		return ctx.Err()
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return ctx.Err()
		}
		return err
	}
}
func runConnect(args []string) {
	fs := flag.NewFlagSet("connect", flag.ExitOnError)
	listen, asNode, autoUpdate, token, nodeID, perms := fs.String("listen", "127.0.0.1:3790", "local address to serve the remote Pebble hub on"), fs.Bool("node", false, "also expose this computer as a remote device node"), fs.Bool("auto-update", true, "automatically follow hub updates when registered as a node"), fs.String("token", "", "hub apiToken for node registration (or PEBBLE_API_TOKEN)"), fs.String("node-id", "", "node ID (defaults to hostname)"), fs.String("perms", "files,exec,desktop", "comma-separated node permissions: files,exec,desktop")
	_ = fs.Parse(args)
	if fs.NArg() != 1 {
		printUsage()
		os.Exit(1)
	}
	link, linkTok := tunnel.ExtractTokenFromLink(fs.Arg(0))
	isMesh := tunnel.IsMeshURL(link)
	if isMesh {
		link = strings.TrimRight(strings.TrimSpace(link), "/")
		if _, _, err := tunnel.ParseMeshLink(link); err != nil {
			log.Fatal(err)
		}
	} else if _, _, err := tunnel.ParseLink(link); err != nil {
		log.Fatal(err)
	}
	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancelRun := context.WithCancel(sigCtx)
	defer cancelRun()
	if isMesh {
		log.Printf("[mesh] connecting...")
	} else {
		log.Printf("[tailcat] connecting...")
	}
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatal(err)
	}
	defer ln.Close()
	var dial func(context.Context) (net.Conn, error)
	var closeClient func() error
	if isMesh {
		dial, closeClient, err = tunnel.ConnectMesh(ctx, link, tunnel.MeshTransportOptions{})
	} else {
		dial, closeClient, err = tunnel.Connect(ctx, link)
	}
	if err != nil {
		log.Fatalf("%v", err)
	}
	defer closeClient()
	tr := &http.Transport{DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) { return dial(dctx) }}
	defer tr.CloseIdleConnections()
	var restartMu sync.Mutex
	var restartReq *update.RestartRequest
	var nodeAgent *node.Agent
	if *asNode {
		tok := strings.TrimSpace(*token)
		if tok == "" {
			tok = config.LookupEnv("PEBBLE_API_TOKEN", "BOT_HUB_API_TOKEN")
		}
		tok = cmp.Or(tok, linkTok)
		nodeAgent = node.NewAgent(node.AgentOptions{
			NodeID: *nodeID, BaseURL: "http://" + ln.Addr().String(), Token: tok, Permissions: node.ValidPerms(strings.Split(*perms, ",")), Enabled: true, HTTPClient: &http.Client{Transport: tr}, AutoUpdate: *autoUpdate,
			OnUpdateRestart: func(req update.RestartRequest) {
				restartMu.Lock()
				cp := req
				restartReq = &cp
				restartMu.Unlock()
				cancelRun()
			},
			OnState: nil,
		})
		st := nodeAgent.Status()
		log.Printf("[tailcat] connected: open http://%s (node=%s perms=%v)", ln.Addr().String(), st.NodeID, st.Permissions)
		runtimeenv.StartIdleMemoryScrubber(ctx, runtimeenv.IdleMemoryScrubberOptions{
			OnIdleTrim: func(context.Context) { nodeAgent.PurgeIdleCaches() },
		})
	} else {
		log.Printf("[tailcat] connected: open http://%s", ln.Addr().String())
	}
	proxyErr := serveConnectProxy(ctx, ln, tr)
	if nodeAgent != nil {
		nodeAgent.Close()
	}
	restartMu.Lock()
	pendingRestart := restartReq
	restartMu.Unlock()
	if pendingRestart != nil && pendingRestart.Exec != nil {
		log.Printf("[update] restarting node into v%s", pendingRestart.NewVersion)
		if execErr := pendingRestart.Exec(); execErr != nil {
			log.Fatalf("[update] node restart failed: %v", execErr)
		}
		return
	}
	if proxyErr != nil && ctx.Err() == nil {
		log.Fatalf("%v", proxyErr)
	}
}
func parseMCPServerOptions(args []string, cwd string, errOut io.Writer) (mcp.ServerOptions, error) {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	if errOut != nil {
		fs.SetOutput(errOut)
	}
	hubURL, botID, cfgPath, token, toolset, vaultOnly := fs.String("hub-url", "", "running Pebble HTTP base URL (defaults to env, .pebble/context.json, or http://127.0.0.1:3789)"), fs.String("bot-id", "", "caller bot ID"), fs.String("config", "", "path to bots.json config file"), fs.String("token", "", "pebble API token"), fs.String("toolset", "", "MCP toolset preset: core (default), full, or vault"), fs.Bool("vault", false, "run vault-only MCP server for external host agents")
	hostMCPCfg := fs.String("host-mcp-config", "", "optional path to canonical host MCP server config JSON")
	extAllow := fs.String("external-allow", "", "comma-separated allowlist of external host MCP servers/tools (empty = deny all)")
	extDeny := fs.String("external-deny", "", "comma-separated denylist of external host MCP servers/tools (overrides allow)")
	extEager := fs.Bool("external-eager", false, "include allowed external MCP tools directly in tools/list instead of discover_tools only")
	if err := fs.Parse(args); err != nil {
		return mcp.ServerOptions{}, err
	}
	ts := *toolset
	if *vaultOnly {
		ts = mcp.ToolsetVault
	}
	splitCSV := func(raw string) []string {
		if strings.TrimSpace(raw) == "" {
			return nil
		}
		var out []string
		for _, p := range strings.Split(raw, ",") {
			if t := strings.TrimSpace(p); t != "" {
				out = append(out, t)
			}
		}
		return out
	}
	return mcp.ServerOptions{
		HubURL:            *hubURL,
		SelfBotID:         *botID,
		ConfigPath:        *cfgPath,
		Token:             *token,
		Cwd:               cwd,
		Toolset:           ts,
		HostMCPConfigPath: *hostMCPCfg,
		ExternalMCPAllow:  splitCSV(*extAllow),
		ExternalMCPDeny:   splitCSV(*extDeny),
		ExternalMCPEager:  *extEager,
	}, nil
}
func runMCPWithContext(ctx context.Context, args []string, cwd string, stdin io.Reader, stdout, stderr io.Writer) int {
	runtimeenv.ConfigureProcessMemoryOnce(runtimeenv.ProfileLightDaemon)
	opts, err := parseMCPServerOptions(args, cwd, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	srv := mcp.NewServerWithOptions(opts)
	if err := srv.ServeStdio(ctx, stdin, stdout); err != nil {
		if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
			return 0
		}
		fmt.Fprintf(stderr, "mcp server error: %v\n", err)
		return 1
	}
	return 0
}
func runMCP(args []string, cwd string, stdin io.Reader, stdout, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return runMCPWithContext(ctx, args, cwd, stdin, stdout, stderr)
}
func isFilesystemRoot(p string) bool {
	p = strings.TrimSpace(p)
	if p == "" {
		return false
	}
	clean := filepath.Clean(p)
	return filepath.Dir(clean) == clean
}
func resolveAbsFrom(cwd, p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	zzSet(!filepath.IsAbs(p) && strings.TrimSpace(cwd) != "", &p, filepath.Join(cwd, p))
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return filepath.Clean(p)
}
func inferConfigProjectRoot(cwd, stateDir, cfgFlag string) string {
	if cfgAbs := resolveAbsFrom(cwd, cfgFlag); cfgAbs != "" {
		if cfgDir := filepath.Dir(cfgAbs); strings.EqualFold(filepath.Base(cfgDir), "config") {
			if parent := filepath.Dir(cfgDir); !isFilesystemRoot(parent) {
				return parent
			}
		}
	}
	if stateAbs := resolveAbsFrom(cwd, stateDir); stateAbs != "" {
		if strings.EqualFold(filepath.Base(stateAbs), "state") {
			if parent := filepath.Dir(stateAbs); !isFilesystemRoot(parent) {
				return parent
			}
		}
	}
	if cfgAbs := resolveAbsFrom(cwd, cfgFlag); cfgAbs != "" {
		if cfgDir := filepath.Dir(cfgAbs); !isFilesystemRoot(cfgDir) {
			return cfgDir
		}
	}
	if c := strings.TrimSpace(cwd); c != "" && !isFilesystemRoot(c) {
		return filepath.Clean(c)
	}
	if dir, err := desktophost.DataDir(); err == nil && strings.TrimSpace(dir) != "" {
		return filepath.Clean(dir)
	}
	return strings.TrimSpace(cwd)
}
func resolveRunnerDaemonConfig(cwd, stateDirFlag, cfgFlag string) (string, *config.HubConfig) {
	stateDir, cfgPath := resolveAbsFrom(cwd, stateDirFlag), resolveAbsFrom(cwd, cfgFlag)
	projectRoot := inferConfigProjectRoot(cwd, stateDir, cfgPath)
	var cfg *config.HubConfig
	if cfgPath != "" {
		if loaded, _, err := config.Load(projectRoot, cfgPath); err == nil {
			cfg = loaded
		}
	}
	if cfg == nil && projectRoot != "" && !isFilesystemRoot(projectRoot) {
		if loaded, _, err := config.Load(projectRoot, ""); err == nil {
			cfg = loaded
		}
	}
	if cfg == nil {
		cfg = &config.HubConfig{}
		if projectRoot != "" && !isFilesystemRoot(projectRoot) {
			cfg.ProjectRoot = projectRoot
		}
	}
	if stateDir == "" {
		if sd := config.StateDir(cfg, ""); sd != "" && !isFilesystemRoot(sd) {
			stateDir = sd
		} else if dir, err := desktophost.DataDir(); err == nil && dir != "" {
			stateDir = filepath.Join(dir, "state")
		}
	}
	if stateDir != "" {
		zzSet(strings.TrimSpace(cfg.StateFile) == "" || filepath.Clean(filepath.Dir(cfg.StateFile)) != filepath.Clean(stateDir), &cfg.StateFile, filepath.Join(stateDir, "sessions.json"))
	}
	return stateDir, cfg
}
func resolveConfigRootAndPath(root, cfgFlag string) (string, string) {
	if strings.TrimSpace(cfgFlag) != "" {
		cfgAbs := resolveAbsFrom(root, cfgFlag)
		if strings.EqualFold(filepath.Base(filepath.Dir(cfgAbs)), "config") || isFilesystemRoot(root) {
			root = inferConfigProjectRoot(root, "", cfgAbs)
		}
		cfgFlag = cfgAbs
	}
	return root, cfgFlag
}
var hubInstanceLockWaitTimeout = 10 * time.Second

func loadWithRunner(ctx context.Context, root, cfgFlag string, enableRunnerDaemon bool) (*hub.Hub, string, error) {
	root, cfgFlag = resolveConfigRootAndPath(root, cfgFlag)
	if cfgFlag == "" {
		if _, err := config.ResolvePath(root, ""); err != nil {
			if path, created, cerr := config.EnsureStarterConfig(root, harness.PreferredInstalledHarness()); cerr == nil && created {
				log.Printf("[pebble] initialized starter config at %s", path)
			}
		}
	}
	cfg, cfgPath, err := config.Load(root, cfgFlag)
	if err != nil {
		return nil, "", fmt.Errorf("load config: %w", err)
	}
	stateDir := config.StateDir(cfg, "")
	if stateDir == "" && strings.TrimSpace(cfg.StateFile) != "" {
		stateDir = filepath.Dir(cfg.StateFile)
	}
	var instLock *hub.InstanceLock
	if stateDir != "" {
		instLock, err = hub.AcquireInstanceLockWithRetry(ctx, stateDir, hubInstanceLockWaitTimeout)
		if err != nil {
			return nil, "", fmt.Errorf("acquire hub instance lock: %w", err)
		}
	}
	store, err := state.NewStore(cfg.StateFile)
	if err != nil {
		if instLock != nil {
			instLock.Close()
		}
		return nil, "", fmt.Errorf("load state: %w", err)
	}
	msgStore, err := state.NewMessageStore(cfg.MessagesDir)
	if err != nil {
		_ = store.Close()
		if instLock != nil {
			instLock.Close()
		}
		return nil, "", fmt.Errorf("load message store: %w", err)
	}
	hubOpts := hub.HubOptions{
		SkipStartupSettlement: !enableRunnerDaemon,
		InstanceLock:          instLock,
	}
	if enableRunnerDaemon && strings.TrimSpace(os.Getenv("PEBBLE_RUNNER_DAEMON")) != "0" {
		if stateDir == "" {
			stateDir = config.StateDir(cfg, store.DBPath())
		}
		if stateDir != "" {
			exePath, _ := os.Executable()
			hubOpts.RunnerClient = runnerd.NewClient(runnerd.ClientOptions{StateDir: stateDir, ConfigPath: cfgPath, BinaryPath: exePath, Version: protocol.AppVersion, Commit: protocol.BuildCommit, AutoSpawn: true})
		}
	}
	return hub.NewWithOptions(cfg, store, msgStore, harness.NewDefaultRegistry(cfg), hubOpts), cfgPath, nil
}
func runRunnerDaemon(args []string, cwd string, stderr io.Writer) int {
	runtimeenv.ConfigureProcessMemoryOnce(runtimeenv.ProfileLightDaemon)
	fs := flag.NewFlagSet("runner-daemon", flag.ContinueOnError)
	fs.SetOutput(stderr)
	stateDirFlag, cfgFlag := fs.String("state-dir", "", "state directory for runner daemon socket and metadata"), fs.String("config", "", "path to bots.json config file")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	desktophost.ShellEnv()
	stateDir, cfg := resolveRunnerDaemonConfig(cwd, *stateDirFlag, *cfgFlag)
	if stateDir == "" {
		fmt.Fprintln(stderr, "runner-daemon: --state-dir is required")
		return 1
	}
	reg := harness.NewDefaultRegistry(cfg)
	defer reg.Close()
	exePath, _ := os.Executable()
	srv, err := runnerd.NewServer(runnerd.ServerOptions{StateDir: stateDir, Version: protocol.AppVersion, Commit: protocol.BuildCommit, BinaryPath: exePath, Registry: reg})
	if err != nil {
		fmt.Fprintf(stderr, "runner-daemon: %v\n", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.Printf("[runnerd] listening on %s (%s) pid=%d version=%s commit=%s", srv.Meta().Address, srv.Meta().Network, srv.Meta().PID, protocol.AppVersion, protocol.BuildCommit)
	if err := srv.Serve(ctx); err != nil {
		fmt.Fprintf(stderr, "runner-daemon: %v\n", err)
		return 1
	}
	return 0
}
func Serve(ctx context.Context, root string) error { return ServeWithRestart(ctx, root, nil) }
func ServeWithRestart(ctx context.Context, root string, onRestart func(update.RestartRequest)) error {
	h, cfgPath, err := loadWithRunner(ctx, root, "", true)
	if err != nil {
		return err
	}
	restartReq, serveErr := runServe(ctx, h, cfgPath)
	h.Close()
	if serveErr != nil {
		return serveErr
	}
	if restartReq != nil {
		if onRestart != nil {
			onRestart(*restartReq)
		} else if restartReq.Exec != nil {
			log.Printf("[update] restarting pebble into v%s", restartReq.NewVersion)
			return restartReq.Exec()
		}
	}
	return nil
}
func maybeAutoSetupDesktop(ctx context.Context, h *hub.Hub) {
	if h == nil {
		return
	}
	statusEng := h.LocalDesktopStatusEngine()
	if statusEng == nil {
		return
	}
	st, err := statusEng.Status(ctx)
	if err != nil || st == nil || !st.Virtual || !st.Installable || len(st.MissingDeps) == 0 {
		return
	}
	eng := h.LocalDesktop()
	if eng == nil {
		return
	}
	log.Printf("[desktop] headless virtual desktop missing deps (%s); attempting auto-install...", strings.Join(st.MissingDeps, ", "))
	setupCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	res, err := eng.Setup(setupCtx)
	if err != nil {
		log.Printf("[desktop] auto-install failed: %v", err)
		return
	}
	if res != nil && !res.OK {
		log.Printf("[desktop] auto-install incomplete: %s", res.Error)
		return
	}
	log.Printf("[desktop] virtual desktop dependencies ready")
}

const defaultShutdownDrainSec = 30

var shutdownComponentWaitTimeout = 10 * time.Second

func waitShutdownComponent(name string, timeout time.Duration, waitFn func()) bool {
	if waitFn == nil {
		return true
	}
	if timeout <= 0 {
		waitFn()
		return true
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		waitFn()
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C:
		log.Printf("[pebble] %s shutdown timed out after %s; proceeding with shutdown", name, timeout)
		return false
	}
}

func shutdownDrainTimeout() time.Duration {
	raw := strings.TrimSpace(os.Getenv("PEBBLE_SHUTDOWN_DRAIN_SEC"))
	if raw == "" {
		return defaultShutdownDrainSec * time.Second
	}
	sec, err := strconv.Atoi(raw)
	if err != nil {
		log.Printf("[pebble] invalid PEBBLE_SHUTDOWN_DRAIN_SEC=%q; using default %ds", raw, defaultShutdownDrainSec)
		return defaultShutdownDrainSec * time.Second
	}
	if sec <= 0 {
		return 0
	}
	return time.Duration(sec) * time.Second
}
func runServe(parent context.Context, h *hub.Hub, cfgPath string) (*update.RestartRequest, error) {
	return runServeWithDrain(parent, h, cfgPath, shutdownDrainTimeout(), nil)
}
func runServeWithDrain(parent context.Context, h *hub.Hub, cfgPath string, drainTimeout time.Duration, abortDrain <-chan struct{}) (*update.RestartRequest, error) {
	runtimeenv.ConfigureProcessMemoryOnce(runtimeenv.ProfileServer)
	if recovered, rErr := desktop.RecoverStaleCurtain(parent); rErr != nil {
		log.Printf("[desktop] privacy curtain crash recovery warning: %v", rErr)
	} else if recovered {
		log.Printf("[desktop] restored physical display brightness after prior abnormal exit")
	}
	ensurePebbleInPath(h.Config().ProjectRoot)
	serviceCtx, cancelService := context.WithCancel(context.Background())
	defer cancelService()
	runtimeenv.StartIdleMemoryScrubber(serviceCtx, runtimeenv.IdleMemoryScrubberOptions{
		IsIdle:     func() bool { return h.DrainActivity().IsIdle() },
		OnIdleTrim: h.ShrinkMemory,
	})
	ctx, stop := context.WithCancel(parent)
	defer stop()
	log.Printf("[pebble] loaded config %s (%d bots)", cfgPath, len(h.Bots()))
	for _, b := range h.Bots() {
		log.Printf("[pebble] bot=%s workspace=%s model=%s", b.ID, b.Workspace, b.Model)
	}
	var httpSrv *channel.HTTPServer
	var httpLn net.Listener
	if h.Config().HTTP.IsEnabled() {
		httpSrv = channel.NewHTTPServer(h, h.Config().HTTP)
		var lerr error
		httpLn, lerr = httpSrv.Listen(ctx)
		if lerr != nil {
			if ctx.Err() != nil {
				return nil, nil
			}
			log.Printf("[http] server error: %v", lerr)
			return nil, lerr
		}
	}
	if err := h.StartMesh(); err != nil {
		log.Printf("[mesh] failed to start peer mesh: %v", err)
	}
	sched := scheduler.New(h)
	h.SetOnSchedulesChanged(sched.Sync)
	sched.Start(serviceCtx)
	var restartMu sync.Mutex
	var restartReq *update.RestartRequest
	upd := update.NewManager(update.Options{
		StateDir:       filepath.Dir(h.Config().StateFile),
		CurrentVersion: protocol.AppVersion,
		Drain: &update.DrainHooks{
			BeginDrain: func(reason string) update.DrainStatus {
				a := h.BeginDrain(reason)
				return update.DrainStatus{ActiveTurns: a.ActiveTurns, QueuedTurns: a.QueuedTurns, ActiveTasks: a.ActiveTasks, PendingInputs: a.PendingInputs}
			},
			EndDrain: h.EndDrain,
			WaitDrained: func(wctx context.Context, onChange func(update.DrainStatus)) error {
				return h.WaitDrained(wctx, func(a hub.DrainActivity) {
					if onChange != nil {
						onChange(update.DrainStatus{ActiveTurns: a.ActiveTurns, QueuedTurns: a.QueuedTurns, ActiveTasks: a.ActiveTasks, PendingInputs: a.PendingInputs})
					}
				})
			},
			WaitIdle: func(wctx context.Context, quiet time.Duration, onChange func(update.DrainStatus)) error {
				return h.WaitIdle(wctx, quiet, func(a hub.DrainActivity) {
					if onChange != nil {
						onChange(update.DrainStatus{ActiveTurns: a.ActiveTurns, QueuedTurns: a.QueuedTurns, ActiveTasks: a.ActiveTasks, PendingInputs: a.PendingInputs})
					}
				})
			},
		},
		OnRestart: func(req update.RestartRequest) {
			restartMu.Lock()
			cp := req
			restartReq = &cp
			restartMu.Unlock()
			stop()
		},
		OnChange: func(st update.Status) {
			if httpSrv != nil {
				httpSrv.OnUpdateStatusChanged(st)
				return
			}
			h.BroadcastUpdateStatus(st)
		},
	})
	httpErr := make(chan error, 1)
	if httpSrv != nil && httpLn != nil {
		httpSrv.SetScheduler(sched)
		httpSrv.SetUpdater(upd)
		go func() {
			if err := httpSrv.Serve(httpLn); err != nil {
				log.Printf("[http] server error: %v", err)
				httpErr <- err
				stop()
			}
		}()
	}
	upd.Start(serviceCtx)
	if err := upd.ConfirmHealthy(); err != nil {
		log.Printf("[update] confirm healthy warning: %v", err)
	}
	<-ctx.Done()
	log.Printf("[pebble] shutting down...")
	restartMu.Lock()
	pendingRestart := restartReq
	restartMu.Unlock()
	if pendingRestart == nil {
		_, _ = upd.CancelApply()
	}
	var srvStartErr error
	select {
	case srvStartErr = <-httpErr:
	default:
	}
	if pendingRestart == nil && srvStartErr == nil {
		detachCleanly := func(cur hub.DrainActivity, waitLimit time.Duration) {
			log.Printf("[pebble] detaching %d active runner-daemon run(s) cleanly for restart (turns=%d tasks=%d)", h.DetachedRunnerRuns(), cur.ActiveTurns, cur.ActiveTasks)
			h.BeginDetach()
			if waitLimit > 0 {
				detachCtx, detachCancel := context.WithTimeout(context.Background(), waitLimit)
				_ = h.WaitDrained(detachCtx, nil)
				detachCancel()
			}
		}
		if act := h.BeginDrain("shutdown"); act.Total() > 0 && h.HasOnlyDetachedRunnerActivity(act) {
			detachCleanly(act, 5*time.Second)
		} else if drainTimeout > 0 && act.Total() > 0 {
			log.Printf("[pebble] draining in-flight work (turns=%d queued=%d tasks=%d, timeout=%s; send signal again to force immediate shutdown)...", act.ActiveTurns, act.QueuedTurns, act.ActiveTasks, drainTimeout)
			drainCtx, drainCancel := context.WithTimeout(context.Background(), drainTimeout)
			abortSigCh := make(chan os.Signal, 1)
			signal.Notify(abortSigCh, os.Interrupt, syscall.SIGTERM)
			abortDone := make(chan struct{})
			var abortWG sync.WaitGroup
			abortWG.Add(1)
			go func() {
				defer abortWG.Done()
				select {
				case sig := <-abortSigCh:
					log.Printf("[pebble] received second signal (%v); aborting graceful drain", sig)
					drainCancel()
				case <-abortDrain:
					log.Printf("[pebble] drain abort requested; forcing immediate shutdown")
					drainCancel()
				case <-abortDone:
				}
			}()
			waitErr := h.WaitDrainedOrDetachable(drainCtx, func(cur hub.DrainActivity) {
				if cur.Total() > 0 {
					log.Printf("[pebble] draining in-flight work (turns=%d queued=%d tasks=%d)...", cur.ActiveTurns, cur.QueuedTurns, cur.ActiveTasks)
				}
			})
			close(abortDone)
			signal.Stop(abortSigCh)
			abortWG.Wait()
			drainCancel()
			if waitErr == nil {
				if rem := h.DrainActivity(); rem.Total() > 0 && h.HasOnlyDetachedRunnerActivity(rem) {
					detachCleanly(rem, 5*time.Second)
				} else {
					log.Printf("[pebble] graceful drain completed cleanly")
				}
			} else if errors.Is(waitErr, context.DeadlineExceeded) {
				rem := h.DrainActivity()
				log.Printf("[pebble] graceful drain timed out after %s (remaining turns=%d queued=%d tasks=%d); forcing shutdown", drainTimeout, rem.ActiveTurns, rem.QueuedTurns, rem.ActiveTasks)
				if h.DetachedRunnerRuns() > 0 {
					detachCleanly(rem, 2*time.Second)
				}
			} else {
				log.Printf("[pebble] graceful drain aborted: %v", waitErr)
				if rem := h.DrainActivity(); h.DetachedRunnerRuns() > 0 {
					detachCleanly(rem, 2*time.Second)
				}
			}
		} else if act.Total() > 0 && h.DetachedRunnerRuns() > 0 {
			detachCleanly(act, 2*time.Second)
		}
	}
	cancelService()
	if httpSrv != nil {
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = httpSrv.Shutdown(shutCtx)
		cancel()
	}
	waitShutdownComponent("scheduler", shutdownComponentWaitTimeout, sched.Wait)
	waitShutdownComponent("updater", shutdownComponentWaitTimeout, upd.Wait)
	log.Printf("[pebble] stopped")
	if srvStartErr != nil {
		return nil, srvStartErr
	}
	select {
	case err := <-httpErr:
		return nil, err
	default:
		return pendingRestart, nil
	}
}
func runChatViaAPI(ctx context.Context, args []string, cwd string, stdin io.Reader, stdout, stderr io.Writer) error {
	var co connOpts
	fs := newSubFlagSet("chat", stderr, &co)
	if err := fs.Parse(args); err != nil {
		return err
	}
	rest := fs.Args()
	client := resolveClient(co, cwd)
	botID := strings.TrimSpace(co.botID)
	if len(rest) > 0 && strings.TrimSpace(rest[0]) != "" {
		botID = strings.TrimSpace(rest[0])
	}
	listCtx, cancelList := context.WithTimeout(ctx, 5*time.Second)
	rawBots, err := client.ListBots(listCtx)
	cancelList()
	if err != nil {
		return fmt.Errorf("connect to running Pebble hub (start `pebble serve` first): %w", err)
	}
	var listDoc struct {
		Bots []struct {
			ID        string `json:"id"`
			Name      string `json:"name"`
			Workspace string `json:"workspace"`
		} `json:"bots"`
	}
	if err := json.Unmarshal(rawBots, &listDoc); err != nil {
		return fmt.Errorf("parse bots list: %w", err)
	}
	if len(listDoc.Bots) == 0 {
		return errors.New("no bots configured on running Pebble hub")
	}
	var selectedName, selectedWorkspace string
	if botID == "" {
		botID = listDoc.Bots[0].ID
		selectedName = listDoc.Bots[0].Name
		selectedWorkspace = listDoc.Bots[0].Workspace
	} else {
		found := false
		for _, b := range listDoc.Bots {
			if b.ID == botID {
				selectedName = b.Name
				selectedWorkspace = b.Workspace
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("bot %q not found on running Pebble hub", botID)
		}
	}
	fmt.Fprintf(stdout, "Connected to bot %q (%s)\n", cmp.Or(selectedName, botID), botID)
	if selectedWorkspace != "" {
		fmt.Fprintf(stdout, "Workspace: %s\n", selectedWorkspace)
	}
	fmt.Fprintf(stdout, "Commands: /status, /reset, /bots, /ask <bot> <msg>, /exit\n\n")
	sc := bufio.NewScanner(stdin)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for {
		fmt.Fprintf(stdout, "[%s] > ", botID)
		if !sc.Scan() {
			fmt.Fprintln(stdout)
			return nil
		}
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if line == "/exit" || line == "/quit" {
			return nil
		}
		raw, err := client.ChatBot(ctx, botID, line, "cli")
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			fmt.Fprintf(stderr, "Error: %v\n\n", err)
			continue
		}
		var res struct {
			Text       string `json:"text"`
			SessionID  string `json:"sessionId"`
			DurationMs int64  `json:"durationMs"`
			Usage      struct {
				CostUSD float64 `json:"costUsd"`
			} `json:"usage"`
		}
		if json.Unmarshal(raw, &res) == nil {
			fmt.Fprintf(stdout, "\n%s\n", res.Text)
			if res.DurationMs > 0 {
				fmt.Fprintf(stdout, "  (session=%s | %dms | $%.4f)\n", res.SessionID, res.DurationMs, res.Usage.CostUSD)
			}
			fmt.Fprintln(stdout)
		} else {
			fmt.Fprintf(stdout, "\n%s\n\n", strings.TrimSpace(string(raw)))
		}
	}
}
func runStatusReadOnly(root, cfgFlag string, stdout io.Writer) error {
	root, cfgFlag = resolveConfigRootAndPath(root, cfgFlag)
	cfg, cfgPath, err := config.Load(root, cfgFlag)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	var store *state.Store
	if strings.TrimSpace(cfg.StateFile) != "" {
		roStore, sErr := state.NewReadOnlyStore(cfg.StateFile)
		if sErr == nil {
			store = roStore
			defer store.Close()
		} else if !errors.Is(sErr, os.ErrNotExist) {
			return fmt.Errorf("load state (read-only): %w", sErr)
		}
	}
	fmt.Fprintf(stdout, "Config: %s\n\n", cfgPath)
	defHarness := cfg.EffectiveDefaultHarness()
	for _, b := range cfg.Bots {
		effHarness := strings.TrimSpace(b.Harness)
		if b.HarnessInherited || effHarness == "" {
			effHarness = defHarness
		}
		effModel := strings.TrimSpace(b.Model)
		if b.ModelInherited {
			effModel = cfg.DefaultModelFor(effHarness)
		}
		sess, turns, cost := "(none)", 0, 0.0
		if store != nil {
			if rec, ok := store.Get(b.ID); ok {
				sess, turns, cost = rec.SessionID, rec.TurnCount, rec.TotalCostUSD
			}
		}
		fmt.Fprintf(stdout, "- %s (%s)\n", b.ID, b.Name)
		fmt.Fprintf(stdout, "  workspace: %s\n", b.Workspace)
		fmt.Fprintf(stdout, "  model:     %s\n", effModel)
		fmt.Fprintf(stdout, "  session:   %s (turns=%d, cost=$%.4f)\n", sess, turns, cost)
	}
	return nil
}
func ensurePebbleInPath(projectRoot string) {
	bin := config.ResolvePebbleBinary(projectRoot)
	if bin == "" {
		return
	}
	if _, err := os.Stat(bin); err != nil {
		return
	}
	dir, cur := filepath.Clean(filepath.Dir(bin)), os.Getenv("PATH")
	for _, seg := range strings.Split(cur, string(os.PathListSeparator)) {
		if seg != "" && filepath.Clean(seg) == dir {
			return
		}
	}
	if cur == "" {
		_ = os.Setenv("PATH", dir)
	} else {
		_ = os.Setenv("PATH", dir+string(os.PathListSeparator)+cur)
	}
}
