package browser

import (
	"cmp"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DiscoveredCDP describes a verified running Chromium CDP endpoint.
type DiscoveredCDP struct {
	HTTPBase     string `json:"httpBase,omitempty"`
	BrowserWSURL string `json:"browserWsUrl,omitempty"`
	Port         int    `json:"port,omitempty"`
	Source       string `json:"source,omitempty"`
	Browser      string `json:"browser,omitempty"`
	WSOnly       bool   `json:"wsOnly,omitempty"`
}

type runningBrowserProc struct {
	PID         int
	Name        string
	CommandLine string
	Args        []string
}

type activePortCandidate struct {
	path    string
	browser string
}

type rawCDPCandidate struct {
	port    int
	wsPath  string
	source  string
	browser string
}

type cdpDiscoverEnv struct {
	goos             string
	getenv           func(string) string
	userHomeDir      func() (string, error)
	readFile         func(string) ([]byte, error)
	listProcesses    func(context.Context) []runningBrowserProc
	probeHTTP        func(context.Context, string) (*VersionInfo, error)
	probeWS          func(context.Context, string) (*BrowserVersionInfo, error)
	scanPorts        []int
	probeTimeout     time.Duration
	scanProbeTimeout time.Duration
}

var defaultCDPScanPorts = []int{9222, 9223, 9224, 9225, 9226, 9227, 9228, 9229, 9333}

const (
	defaultCDPProbeTimeout     = 600 * time.Millisecond
	defaultCDPScanProbeTimeout = 250 * time.Millisecond
	maxCDPScanConcurrency      = 6
)

func defaultCDPDiscoverEnv() cdpDiscoverEnv {
	return cdpDiscoverEnv{
		goos:             runtime.GOOS,
		getenv:           os.Getenv,
		userHomeDir:      os.UserHomeDir,
		readFile:         os.ReadFile,
		listProcesses:    listRunningBrowserProcesses,
		probeHTTP:        FetchCDPVersion,
		probeWS:          FetchBrowserVersionOverWS,
		scanPorts:        defaultCDPScanPorts,
		probeTimeout:     defaultCDPProbeTimeout,
		scanProbeTimeout: defaultCDPScanProbeTimeout,
	}
}

// DiscoverRunningCDPCandidates discovers all reachable running Chromium CDP endpoints
// across process inspection, expanded DevToolsActivePort locations, and loopback port scan.
func DiscoverRunningCDPCandidates(ctx context.Context) []DiscoveredCDP {
	return discoverRunningCDPCandidatesWith(ctx, defaultCDPDiscoverEnv(), false)
}

// DiscoverRunningCDPEndpoint discovers the highest-priority reachable Chromium CDP endpoint.
func DiscoverRunningCDPEndpoint(ctx context.Context) (*DiscoveredCDP, error) {
	list := discoverRunningCDPCandidatesWith(ctx, defaultCDPDiscoverEnv(), true)
	if len(list) == 0 {
		return nil, errNoRunningCDPEndpoint
	}
	ep := list[0]
	return &ep, nil
}

func discoverRunningCDPCandidatesWith(ctx context.Context, env cdpDiscoverEnv, firstOnly bool) []DiscoveredCDP {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return nil
	}
	if env.probeTimeout <= 0 {
		env.probeTimeout = defaultCDPProbeTimeout
	}
	if env.scanProbeTimeout <= 0 {
		env.scanProbeTimeout = defaultCDPScanProbeTimeout
	}
	if len(env.scanPorts) == 0 {
		env.scanPorts = defaultCDPScanPorts
	}

	var verified []DiscoveredCDP
	verifiedPorts := make(map[int]struct{})
	verifiedWS := make(map[string]struct{})
	failedHTTPPorts := make(map[int]struct{})

	recordVerified := func(ep DiscoveredCDP) {
		if ep.Port > 0 {
			if _, exists := verifiedPorts[ep.Port]; exists {
				return
			}
			verifiedPorts[ep.Port] = struct{}{}
		}
		if ep.BrowserWSURL != "" {
			if _, exists := verifiedWS[ep.BrowserWSURL]; exists {
				return
			}
			verifiedWS[ep.BrowserWSURL] = struct{}{}
		}
		verified = append(verified, ep)
	}

	probeRawCandidates := func(cands []rawCDPCandidate, timeout time.Duration) bool {
		deduped := deduplicateRawCDPCandidates(cands, verifiedPorts)
		for _, cand := range deduped {
			if ctx.Err() != nil {
				return false
			}
			if _, done := verifiedPorts[cand.port]; done {
				continue
			}
			ep, httpFailed := probeCDPCandidate(ctx, env, cand, timeout)
			if httpFailed {
				failedHTTPPorts[cand.port] = struct{}{}
			}
			if ep != nil {
				recordVerified(*ep)
				if firstOnly {
					return true
				}
			}
		}
		return false
	}

	// Tier 1: Running browser process inspection.
	if env.listProcesses != nil {
		var procCands []rawCDPCandidate
		for _, proc := range env.listProcesses(ctx) {
			procCands = append(procCands, extractProcessCDPCandidates(proc, env.readFile)...)
		}
		if probeRawCandidates(procCands, env.probeTimeout) {
			return verified
		}
	}

	// Tier 2: Expanded default DevToolsActivePort lookup.
	if env.readFile != nil {
		var fileCands []rawCDPCandidate
		for _, target := range defaultDevToolsActivePortPaths(env) {
			raw, err := env.readFile(target.path)
			if err != nil {
				continue
			}
			port, wsPath, ok := parseDevToolsActivePort(raw)
			if !ok {
				continue
			}
			fileCands = append(fileCands, rawCDPCandidate{
				port:    port,
				wsPath:  wsPath,
				source:  "devtools-active-port",
				browser: target.browser,
			})
		}
		if probeRawCandidates(fileCands, env.probeTimeout) {
			return verified
		}
	}

	// Tier 3: Bounded-concurrency loopback port scan fallback.
	if ctx.Err() != nil {
		return verified
	}
	var scanPorts []int
	seenScan := make(map[int]struct{}, len(env.scanPorts))
	for _, port := range env.scanPorts {
		if port <= 0 || port > 65535 {
			continue
		}
		if _, exists := seenScan[port]; exists {
			continue
		}
		seenScan[port] = struct{}{}
		if _, done := verifiedPorts[port]; done {
			continue
		}
		if _, failed := failedHTTPPorts[port]; failed {
			continue
		}
		scanPorts = append(scanPorts, port)
	}
	if len(scanPorts) == 0 {
		return verified
	}

	results := make([]*DiscoveredCDP, len(scanPorts))
	sem := make(chan struct{}, maxCDPScanConcurrency)
	var wg sync.WaitGroup
	for idx, port := range scanPorts {
		wg.Add(1)
		go func(i, p int) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			ep, _ := probeCDPCandidate(ctx, env, rawCDPCandidate{
				port:   p,
				source: "port-scan",
			}, env.scanProbeTimeout)
			if ep != nil {
				results[i] = ep
			}
		}(idx, port)
	}
	wg.Wait()

	for _, ep := range results {
		if ep == nil {
			continue
		}
		recordVerified(*ep)
		if firstOnly {
			return verified
		}
	}
	return verified
}

func deduplicateRawCDPCandidates(cands []rawCDPCandidate, skipPorts map[int]struct{}) []rawCDPCandidate {
	var out []rawCDPCandidate
	indexByPort := make(map[int]int, len(cands))
	for _, c := range cands {
		if c.port <= 0 || c.port > 65535 {
			continue
		}
		if _, skip := skipPorts[c.port]; skip {
			continue
		}
		if idx, exists := indexByPort[c.port]; exists {
			if out[idx].wsPath == "" && c.wsPath != "" {
				out[idx].wsPath = c.wsPath
			}
			if out[idx].browser == "" && c.browser != "" {
				out[idx].browser = c.browser
			}
			continue
		}
		indexByPort[c.port] = len(out)
		out = append(out, c)
	}
	return out
}

func loopbackWSURL(host string, port int, wsPath string) string {
	path := strings.TrimSpace(wsPath)
	if path != "" && !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return "ws://" + net.JoinHostPort(host, strconv.Itoa(port)) + path
}

func probeCDPCandidate(ctx context.Context, env cdpDiscoverEnv, cand rawCDPCandidate, timeout time.Duration) (*DiscoveredCDP, bool) {
	if cand.port <= 0 || cand.port > 65535 {
		return nil, false
	}
	hosts := []string{loopbackIP, "::1"}
	httpFailed := false
	if env.probeHTTP != nil {
		for _, host := range hosts {
			if ctx.Err() != nil {
				return nil, httpFailed
			}
			base := "http://" + net.JoinHostPort(host, strconv.Itoa(cand.port))
			pctx, cancel := context.WithTimeout(ctx, timeout)
			ver, err := env.probeHTTP(pctx, base)
			cancel()
			if err == nil && ver != nil {
				wsURL := strings.TrimSpace(ver.WebSocketDebuggerURL)
				if wsURL == "" && cand.wsPath != "" {
					wsURL = loopbackWSURL(host, cand.port, cand.wsPath)
				}
				return &DiscoveredCDP{
					HTTPBase:     base,
					BrowserWSURL: wsURL,
					Port:         cand.port,
					Source:       cand.source,
					Browser:      cmp.Or(strings.TrimSpace(ver.Browser), cand.browser),
					WSOnly:       false,
				}, false
			}
			httpFailed = true
		}
	}

	if cand.wsPath != "" && env.probeWS != nil {
		for _, host := range hosts {
			if ctx.Err() != nil {
				return nil, httpFailed
			}
			wsURL := loopbackWSURL(host, cand.port, cand.wsPath)
			pctx, cancel := context.WithTimeout(ctx, timeout)
			ver, err := env.probeWS(pctx, wsURL)
			cancel()
			if err == nil && ver != nil {
				return &DiscoveredCDP{
					BrowserWSURL: wsURL,
					Port:         cand.port,
					Source:       cand.source,
					Browser:      cmp.Or(strings.TrimSpace(ver.Product), cand.browser),
					WSOnly:       true,
				}, httpFailed
			}
		}
	}
	return nil, httpFailed
}

// parseDevToolsActivePort parses Chromium's DevToolsActivePort file, returning
// line 1 (port) and optional line 2 (WebSocket path, e.g. /devtools/browser/...).
func parseDevToolsActivePort(raw []byte) (int, string, bool) {
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	text = strings.TrimSpace(text)
	if text == "" {
		return 0, "", false
	}
	lines := strings.Split(text, "\n")
	port, err := strconv.Atoi(strings.TrimSpace(lines[0]))
	if err != nil || port <= 0 || port > 65535 {
		return 0, "", false
	}
	wsPath := ""
	if len(lines) >= 2 {
		p := strings.TrimSpace(lines[1])
		if strings.HasPrefix(p, "/") {
			wsPath = p
		}
	}
	return port, wsPath, true
}

func extractProcessCDPCandidates(proc runningBrowserProc, readFile func(string) ([]byte, error)) []rawCDPCandidate {
	info, ok := parseProcessBrowserFlags(proc)
	if !ok {
		return nil
	}
	if info.userDataDir != "" && isSafeTempProfileDir(info.userDataDir) {
		return nil
	}

	var out []rawCDPCandidate
	var activePort int
	var activeWSPath string
	if info.userDataDir != "" && readFile != nil {
		pf := filepath.Join(info.userDataDir, "DevToolsActivePort")
		if raw, err := readFile(pf); err == nil {
			if port, wsPath, parsed := parseDevToolsActivePort(raw); parsed {
				activePort, activeWSPath = port, wsPath
				out = append(out, rawCDPCandidate{
					port:    port,
					wsPath:  wsPath,
					source:  "process-devtools-active-port",
					browser: info.browser,
				})
			}
		}
	}
	if info.debugPort > 0 {
		wsPath := ""
		if activePort == info.debugPort {
			wsPath = activeWSPath
		}
		out = append(out, rawCDPCandidate{
			port:    info.debugPort,
			wsPath:  wsPath,
			source:  "process-flag",
			browser: info.browser,
		})
	}
	return out
}

type parsedProcessBrowser struct {
	browser     string
	debugPort   int
	userDataDir string
}

func parseProcessBrowserFlags(proc runningBrowserProc) (parsedProcessBrowser, bool) {
	cmdLine := strings.TrimSpace(proc.CommandLine)
	if cmdLine == "" && len(proc.Args) > 0 {
		cmdLine = strings.Join(proc.Args, " ")
	}
	if cmdLine == "" {
		return parsedProcessBrowser{}, false
	}

	var debugPort int
	var hasDebugPortFlag bool
	var userDataDir string
	var isHelperSubprocess bool

	if len(proc.Args) > 0 {
		if isHeadlessShellExecutable(proc.Args[0]) {
			return parsedProcessBrowser{}, false
		}
		for i := 1; i < len(proc.Args); i++ {
			arg := proc.Args[i]
			switch {
			case strings.HasPrefix(arg, "--type="):
				if strings.TrimSpace(strings.TrimPrefix(arg, "--type=")) != "" {
					isHelperSubprocess = true
				}
			case arg == "--type" && i+1 < len(proc.Args):
				if strings.TrimSpace(proc.Args[i+1]) != "" {
					isHelperSubprocess = true
				}
				i++
			case strings.HasPrefix(arg, "--remote-debugging-port="):
				hasDebugPortFlag = true
				if p, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(arg, "--remote-debugging-port="))); err == nil && p > 0 && p <= 65535 {
					debugPort = p
				}
			case arg == "--remote-debugging-port" && i+1 < len(proc.Args):
				hasDebugPortFlag = true
				if p, err := strconv.Atoi(strings.TrimSpace(proc.Args[i+1])); err == nil && p > 0 && p <= 65535 {
					debugPort = p
				}
				i++
			case strings.HasPrefix(arg, "--user-data-dir="):
				userDataDir = stripSurroundingQuotes(strings.TrimPrefix(arg, "--user-data-dir="))
			case arg == "--user-data-dir" && i+1 < len(proc.Args):
				userDataDir = stripSurroundingQuotes(proc.Args[i+1])
				i++
			}
		}
	} else {
		lower := strings.ToLower(cmdLine)
		if strings.Contains(lower, "chrome-headless-shell") {
			return parsedProcessBrowser{}, false
		}
		if hasFlagValueInCommandLine(cmdLine, "--type") {
			isHelperSubprocess = true
		}
		if portVal, ok := extractFlagValueFromCommandLine(cmdLine, "--remote-debugging-port"); ok {
			hasDebugPortFlag = true
			if p, err := strconv.Atoi(strings.TrimSpace(portVal)); err == nil && p > 0 && p <= 65535 {
				debugPort = p
			}
		}
		if dirVal, ok := extractFlagValueFromCommandLine(cmdLine, "--user-data-dir"); ok {
			userDataDir = strings.TrimSpace(dirVal)
		}
	}

	if isHelperSubprocess {
		return parsedProcessBrowser{}, false
	}

	browserName, knownBrowser := classifyBrowserProcess(proc.Name, cmdLine, proc.Args)
	if !knownBrowser && !hasDebugPortFlag {
		return parsedProcessBrowser{}, false
	}
	if debugPort <= 0 && userDataDir == "" {
		return parsedProcessBrowser{}, false
	}
	if browserName == "" {
		browserName = "Chromium"
	}
	return parsedProcessBrowser{
		browser:     browserName,
		debugPort:   debugPort,
		userDataDir: userDataDir,
	}, true
}

func hasFlagValueInCommandLine(cmdLine, flag string) bool {
	val, ok := extractFlagValueFromCommandLine(cmdLine, flag)
	return ok && strings.TrimSpace(val) != ""
}

func extractFlagValueFromCommandLine(cmdLine, flag string) (string, bool) {
	n := len(cmdLine)
	fLen := len(flag)
	for i := 0; i < n; i++ {
		if !strings.HasPrefix(cmdLine[i:], flag) {
			continue
		}
		if i > 0 && !isCommandLineBoundary(cmdLine[i-1]) {
			continue
		}
		pos := i + fLen
		if pos >= n {
			continue
		}
		sep := cmdLine[pos]
		if sep != '=' && sep != ' ' && sep != '\t' {
			continue
		}
		pos++
		for sep != '=' && pos < n && (cmdLine[pos] == ' ' || cmdLine[pos] == '\t') {
			pos++
		}
		if pos >= n {
			return "", true
		}
		if cmdLine[pos] == '"' || cmdLine[pos] == '\'' {
			quote := cmdLine[pos]
			start := pos + 1
			end := start
			for end < n && cmdLine[end] != quote {
				end++
			}
			return cmdLine[start:end], true
		}
		// Unquoted value: may contain spaces (e.g. macOS "Application Support"),
		// so terminate at whitespace before the next CLI flag or trailing URL.
		start := pos
		end := start
		for end < n {
			if cmdLine[end] == ' ' || cmdLine[end] == '\t' {
				rest := strings.TrimLeft(cmdLine[end:], " \t")
				if rest == "" ||
					strings.HasPrefix(rest, "-") ||
					strings.HasPrefix(rest, "http://") ||
					strings.HasPrefix(rest, "https://") ||
					strings.HasPrefix(rest, "about:") ||
					strings.HasPrefix(rest, "file://") {
					break
				}
			}
			end++
		}
		return strings.TrimSpace(cmdLine[start:end]), true
	}
	return "", false
}

func isCommandLineBoundary(c byte) bool {
	return c == ' ' || c == '\t' || c == '"' || c == '\''
}

func stripSurroundingQuotes(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return s[1 : len(s)-1]
	}
	return s
}

func classifyBrowserProcess(procName, cmdLine string, args []string) (string, bool) {
	exeHint := procName
	if len(args) > 0 && strings.TrimSpace(args[0]) != "" {
		exeHint = args[0]
	} else if exeHint == "" {
		exeHint = cmdLine
	}
	combined := strings.ToLower(exeHint + " " + cmdLine)
	switch {
	case strings.Contains(combined, "chrome-headless-shell"):
		return "chrome-headless-shell", false
	case strings.Contains(combined, "adspower") || strings.Contains(combined, "sunbrowser"):
		return "AdsPower", true
	case strings.Contains(combined, "bitbrowser"):
		return "BitBrowser", true
	case strings.Contains(combined, "hubstudio"):
		return "Hubstudio", true
	case strings.Contains(combined, "gologin") || strings.Contains(combined, "orbita"):
		return "GoLogin", true
	case strings.Contains(combined, "multilogin"):
		return "Multilogin", true
	case strings.Contains(combined, "dolphin") && strings.Contains(combined, "anty"):
		return "Dolphin Anty", true
	case strings.Contains(combined, "morelogin"):
		return "MoreLogin", true
	case strings.Contains(combined, "ixbrowser"):
		return "ixBrowser", true
	case strings.Contains(combined, "roxybrowser"):
		return "RoxyBrowser", true
	case strings.Contains(combined, "undetectable"):
		return "Undetectable", true
	case strings.Contains(combined, "google chrome canary") || strings.Contains(combined, "google-chrome-canary") || strings.Contains(combined, "chrome sxs"):
		return "Google Chrome Canary", true
	case strings.Contains(combined, "google chrome beta") || strings.Contains(combined, "google-chrome-beta"):
		return "Google Chrome Beta", true
	case strings.Contains(combined, "google chrome dev") || strings.Contains(combined, "google-chrome-unstable"):
		return "Google Chrome Dev", true
	case strings.Contains(combined, "google chrome for testing"):
		return "Google Chrome for Testing", true
	case strings.Contains(combined, "google chrome") || strings.Contains(combined, "google-chrome") || strings.Contains(combined, "chrome.exe"):
		return "Google Chrome", true
	case strings.Contains(combined, "microsoft edge canary") || strings.Contains(combined, "microsoft-edge-canary") || strings.Contains(combined, "edge sxs"):
		return "Microsoft Edge Canary", true
	case strings.Contains(combined, "microsoft edge beta") || strings.Contains(combined, "microsoft-edge-beta"):
		return "Microsoft Edge Beta", true
	case strings.Contains(combined, "microsoft edge dev") || strings.Contains(combined, "microsoft-edge-dev"):
		return "Microsoft Edge Dev", true
	case strings.Contains(combined, "microsoft edge") || strings.Contains(combined, "microsoft-edge") || strings.Contains(combined, "msedge"):
		return "Microsoft Edge", true
	case strings.Contains(combined, "brave"):
		return "Brave", true
	case strings.Contains(combined, "/arc.app/") || strings.Contains(combined, "arc.exe") || strings.HasSuffix(strings.ToLower(strings.TrimSpace(procName)), "arc"):
		return "Arc", true
	case strings.Contains(combined, "vivaldi"):
		return "Vivaldi", true
	case strings.Contains(combined, "opera"):
		return "Opera", true
	case strings.Contains(combined, "chromium"):
		return "Chromium", true
	case strings.Contains(combined, "electron"):
		return "Electron", true
	default:
		return "", false
	}
}

func defaultDevToolsActivePortPaths(env cdpDiscoverEnv) []activePortCandidate {
	var home string
	if env.userHomeDir != nil {
		home, _ = env.userHomeDir()
	}
	var out []activePortCandidate
	seen := make(map[string]struct{})
	add := func(p, browser string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		clean := filepath.Clean(p)
		if _, ok := seen[clean]; ok {
			return
		}
		seen[clean] = struct{}{}
		out = append(out, activePortCandidate{path: clean, browser: browser})
	}

	switch env.goos {
	case "darwin":
		if home == "" {
			return nil
		}
		appSupport := filepath.Join(home, "Library", "Application Support")
		add(filepath.Join(appSupport, "Google", "Chrome", "DevToolsActivePort"), "Google Chrome")
		add(filepath.Join(appSupport, "Google", "Chrome Beta", "DevToolsActivePort"), "Google Chrome Beta")
		add(filepath.Join(appSupport, "Google", "Chrome Dev", "DevToolsActivePort"), "Google Chrome Dev")
		add(filepath.Join(appSupport, "Google", "Chrome Canary", "DevToolsActivePort"), "Google Chrome Canary")
		add(filepath.Join(appSupport, "Chromium", "DevToolsActivePort"), "Chromium")
		add(filepath.Join(appSupport, "Microsoft Edge", "DevToolsActivePort"), "Microsoft Edge")
		add(filepath.Join(appSupport, "Microsoft Edge Beta", "DevToolsActivePort"), "Microsoft Edge Beta")
		add(filepath.Join(appSupport, "Microsoft Edge Dev", "DevToolsActivePort"), "Microsoft Edge Dev")
		add(filepath.Join(appSupport, "Microsoft Edge Canary", "DevToolsActivePort"), "Microsoft Edge Canary")
		add(filepath.Join(appSupport, "BraveSoftware", "Brave-Browser", "DevToolsActivePort"), "Brave")
		add(filepath.Join(appSupport, "Arc", "User Data", "DevToolsActivePort"), "Arc")
		add(filepath.Join(appSupport, "Arc", "DevToolsActivePort"), "Arc")
		add(filepath.Join(appSupport, "Vivaldi", "DevToolsActivePort"), "Vivaldi")
		add(filepath.Join(appSupport, "com.operasoftware.Opera", "DevToolsActivePort"), "Opera")
	case "windows":
		var local string
		if env.getenv != nil {
			local = strings.TrimSpace(env.getenv("LOCALAPPDATA"))
		}
		if local == "" && home != "" {
			local = filepath.Join(home, "AppData", "Local")
		}
		if local == "" {
			return nil
		}
		add(filepath.Join(local, "Google", "Chrome", "User Data", "DevToolsActivePort"), "Google Chrome")
		add(filepath.Join(local, "Google", "Chrome Beta", "User Data", "DevToolsActivePort"), "Google Chrome Beta")
		add(filepath.Join(local, "Google", "Chrome Dev", "User Data", "DevToolsActivePort"), "Google Chrome Dev")
		add(filepath.Join(local, "Google", "Chrome SxS", "User Data", "DevToolsActivePort"), "Google Chrome Canary")
		add(filepath.Join(local, "Chromium", "User Data", "DevToolsActivePort"), "Chromium")
		add(filepath.Join(local, "Microsoft", "Edge", "User Data", "DevToolsActivePort"), "Microsoft Edge")
		add(filepath.Join(local, "Microsoft", "Edge Beta", "User Data", "DevToolsActivePort"), "Microsoft Edge Beta")
		add(filepath.Join(local, "Microsoft", "Edge Dev", "User Data", "DevToolsActivePort"), "Microsoft Edge Dev")
		add(filepath.Join(local, "Microsoft", "Edge SxS", "User Data", "DevToolsActivePort"), "Microsoft Edge Canary")
		add(filepath.Join(local, "BraveSoftware", "Brave-Browser", "User Data", "DevToolsActivePort"), "Brave")
		add(filepath.Join(local, "Vivaldi", "User Data", "DevToolsActivePort"), "Vivaldi")
	default:
		var configRoots []string
		if env.getenv != nil {
			if xdg := strings.TrimSpace(env.getenv("XDG_CONFIG_HOME")); xdg != "" {
				configRoots = append(configRoots, xdg)
			}
		}
		if home != "" {
			configRoots = append(configRoots, filepath.Join(home, ".config"))
		}
		for _, root := range configRoots {
			add(filepath.Join(root, "google-chrome", "DevToolsActivePort"), "Google Chrome")
			add(filepath.Join(root, "google-chrome-beta", "DevToolsActivePort"), "Google Chrome Beta")
			add(filepath.Join(root, "google-chrome-unstable", "DevToolsActivePort"), "Google Chrome Dev")
			add(filepath.Join(root, "google-chrome-canary", "DevToolsActivePort"), "Google Chrome Canary")
			add(filepath.Join(root, "chromium", "DevToolsActivePort"), "Chromium")
			add(filepath.Join(root, "microsoft-edge", "DevToolsActivePort"), "Microsoft Edge")
			add(filepath.Join(root, "microsoft-edge-beta", "DevToolsActivePort"), "Microsoft Edge Beta")
			add(filepath.Join(root, "microsoft-edge-dev", "DevToolsActivePort"), "Microsoft Edge Dev")
			add(filepath.Join(root, "microsoft-edge-canary", "DevToolsActivePort"), "Microsoft Edge Canary")
			add(filepath.Join(root, "BraveSoftware", "Brave-Browser", "DevToolsActivePort"), "Brave")
			add(filepath.Join(root, "vivaldi", "DevToolsActivePort"), "Vivaldi")
			add(filepath.Join(root, "opera", "DevToolsActivePort"), "Opera")
		}
		if home != "" {
			// Snap profiles
			add(filepath.Join(home, "snap", "chromium", "common", "chromium", "DevToolsActivePort"), "Chromium (Snap)")
			add(filepath.Join(home, "snap", "brave", "current", ".config", "BraveSoftware", "Brave-Browser", "DevToolsActivePort"), "Brave (Snap)")
			add(filepath.Join(home, "snap", "opera", "current", ".config", "opera", "DevToolsActivePort"), "Opera (Snap)")
			// Flatpak profiles
			varApp := filepath.Join(home, ".var", "app")
			add(filepath.Join(varApp, "com.google.Chrome", "config", "google-chrome", "DevToolsActivePort"), "Google Chrome (Flatpak)")
			add(filepath.Join(varApp, "org.chromium.Chromium", "config", "chromium", "DevToolsActivePort"), "Chromium (Flatpak)")
			add(filepath.Join(varApp, "com.microsoft.Edge", "config", "microsoft-edge", "DevToolsActivePort"), "Microsoft Edge (Flatpak)")
			add(filepath.Join(varApp, "com.brave.Browser", "config", "BraveSoftware", "Brave-Browser", "DevToolsActivePort"), "Brave (Flatpak)")
			add(filepath.Join(varApp, "com.vivaldi.Vivaldi", "config", "vivaldi", "DevToolsActivePort"), "Vivaldi (Flatpak)")
			add(filepath.Join(varApp, "com.opera.Opera", "config", "opera", "DevToolsActivePort"), "Opera (Flatpak)")
		}
	}
	return out
}

func parseUnixPSOutput(raw []byte) []runningBrowserProc {
	var procs []runningBrowserProc
	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		idx := strings.IndexAny(trimmed, " \t")
		if idx <= 0 {
			continue
		}
		pid, err := strconv.Atoi(trimmed[:idx])
		if err != nil || pid <= 0 {
			continue
		}
		cmd := strings.TrimSpace(trimmed[idx+1:])
		if cmd == "" {
			continue
		}
		procs = append(procs, runningBrowserProc{
			PID:         pid,
			CommandLine: cmd,
		})
	}
	return procs
}

func parseWindowsProcessListJSON(raw []byte) []runningBrowserProc {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return nil
	}
	type winProc struct {
		ProcessId   int    `json:"ProcessId"`
		Name        string `json:"Name"`
		CommandLine string `json:"CommandLine"`
	}
	var items []winProc
	if strings.HasPrefix(trimmed, "[") {
		if err := json.Unmarshal([]byte(trimmed), &items); err != nil {
			return nil
		}
	} else if strings.HasPrefix(trimmed, "{") {
		var single winProc
		if err := json.Unmarshal([]byte(trimmed), &single); err != nil {
			return nil
		}
		items = []winProc{single}
	} else {
		return nil
	}
	out := make([]runningBrowserProc, 0, len(items))
	for _, item := range items {
		cmd := strings.TrimSpace(item.CommandLine)
		if cmd == "" {
			continue
		}
		out = append(out, runningBrowserProc{
			PID:         item.ProcessId,
			Name:        strings.TrimSpace(item.Name),
			CommandLine: cmd,
		})
	}
	return out
}
