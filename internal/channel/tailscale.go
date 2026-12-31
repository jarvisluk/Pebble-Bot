package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/tunnel"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"rsc.io/qr"
	"strconv"
	"strings"
	"sync"
	"time"
)

const viaTailscaleKey ctxKey = 1
const systemTailscaleCacheTTL = 5 * time.Second

var probeHostSystemTailscaleFn = tunnel.ProbeSystemTailscale

func viaTailscale(r *http.Request) bool {
	if r == nil {
		return false
	}
	if v, _ := r.Context().Value(viaTailscaleKey).(bool); v {
		return true
	}
	return tunnel.IsTailscaleCGNATAddr(r.RemoteAddr)
}

type tailscaleServe struct {
	mu          sync.Mutex
	node        *tunnel.TailscaleNode
	srv         *http.Server
	err         string
	serveActive bool
	listenPort  int
	sysCache    tunnel.SystemTailscaleStatus
	sysCacheAt  time.Time
	sysIP       string
	sysPort     int
	sysSrv      *http.Server
	sysLn       net.Listener
}

func (s *HTTPServer) tailscaleStateDir() string {
	if s.hub != nil {
		return filepath.Join(filepath.Dir(s.hub.Config().StateFile), "tsnet")
	}
	return filepath.Join("state", "tsnet")
}
func (s *HTTPServer) effectiveTailscalePort() int {
	s.tailscale.mu.Lock()
	lp := s.tailscale.listenPort
	s.tailscale.mu.Unlock()
	if lp > 0 {
		return lp
	}
	s.cfgMu.RLock()
	p := s.cfg.Port
	s.cfgMu.RUnlock()
	if p > 0 {
		return p
	}
	return int(tunnel.Port)
}
func (s *HTTPServer) probeSystemTailscaleCached(ctx context.Context, force bool) tunnel.SystemTailscaleStatus {
	ts := &s.tailscale
	now := time.Now()
	ts.mu.Lock()
	if !force && !ts.sysCacheAt.IsZero() && now.Sub(ts.sysCacheAt) < systemTailscaleCacheTTL {
		cached := ts.sysCache
		ts.mu.Unlock()
		return cached
	}
	ts.mu.Unlock()

	sys := probeHostSystemTailscaleFn(ctx)

	ts.mu.Lock()
	ts.sysCache = sys
	ts.sysCacheAt = time.Now()
	ts.mu.Unlock()
	return sys
}
func (s *HTTPServer) syncSystemTailscaleListener(ctx context.Context, handler http.Handler, sys tunnel.SystemTailscaleStatus) {
	if s == nil || handler == nil {
		return
	}
	ts := &s.tailscale
	s.cfgMu.RLock()
	isLoopback := s.cfg.IsLoopback()
	tok := s.cfg.APIToken
	s.cfgMu.RUnlock()

	// When system Tailscale is running, ensure no duplicate embedded tsnet node stays running.
	if sys.State == "running" {
		ts.mu.Lock()
		dupNode, dupSrv := ts.node, ts.srv
		if dupNode != nil || dupSrv != nil {
			ts.node, ts.srv, ts.err = nil, nil, ""
		}
		ts.mu.Unlock()
		if dupSrv != nil {
			sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			if err := dupSrv.Shutdown(sctx); err != nil {
				_ = dupSrv.Close()
			}
			cancel()
		}
		if dupNode != nil {
			_ = dupNode.Close()
		}
	}

	ts.mu.Lock()
	active := ts.serveActive
	port := ts.listenPort
	curIP, curPort, curSrv := ts.sysIP, ts.sysPort, ts.sysSrv
	ts.mu.Unlock()

	if !active || port <= 0 {
		return
	}

	// Only bind a dedicated listener on the system Tailscale IP when the main HTTP server
	// is loopback-only and an API token is configured. Non-loopback servers (0.0.0.0 / ::)
	// already accept Tailscale interface traffic directly.
	wantBind := sys.State == "running" && strings.TrimSpace(sys.IP) != "" && isLoopback && strings.TrimSpace(tok) != ""
	wantIP := strings.TrimSpace(sys.IP)
	if !wantBind {
		if curSrv != nil {
			ts.shutdownSystemListener(ctx)
		}
		return
	}
	if curSrv != nil && curIP == wantIP && curPort == port {
		return
	}
	if curSrv != nil {
		ts.shutdownSystemListener(ctx)
	}

	addr := net.JoinHostPort(wantIP, strconv.Itoa(port))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		log.Printf("[tailscale] reuse system tailscale listen %s: %v", addr, err)
		return
	}
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 30 * time.Second,
		Protocols:         newH2CServerProtocols(),
		BaseContext:       func(net.Listener) context.Context { return s.serverBaseContext() },
		ConnContext: func(cctx context.Context, _ net.Conn) context.Context {
			return context.WithValue(cctx, viaTailscaleKey, true)
		},
	}
	ts.mu.Lock()
	if !ts.serveActive || ts.sysSrv != nil {
		ts.mu.Unlock()
		_ = ln.Close()
		return
	}
	ts.sysIP, ts.sysPort, ts.sysSrv, ts.sysLn = wantIP, port, srv, ln
	ts.mu.Unlock()

	log.Printf("[tailscale] reusing host system Tailscale on %s", addr)
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("[tailscale] system listener serve: %v", err)
		}
		ts.mu.Lock()
		if ts.sysSrv == srv {
			ts.sysIP, ts.sysPort, ts.sysSrv, ts.sysLn = "", 0, nil, nil
		}
		ts.mu.Unlock()
	}()
}
func (s *HTTPServer) syncSystemTailscaleListenerAsync() {
	if s == nil || s.srv == nil {
		return
	}
	s.tailscale.mu.Lock()
	active := s.tailscale.serveActive
	s.tailscale.mu.Unlock()
	if !active {
		return
	}
	handler := s.srv.Handler
	go func() {
		ctx, cancel := context.WithTimeout(s.serverBaseContext(), 3*time.Second)
		defer cancel()
		sys := s.probeSystemTailscaleCached(ctx, true)
		s.syncSystemTailscaleListener(ctx, handler, sys)
	}()
}
func (s *HTTPServer) startTailscale(handler http.Handler) {
	s.startTailscaleWithPort(handler, s.effectiveTailscalePort(), false)
}
func (s *HTTPServer) startTailscaleWithPort(handler http.Handler, listenPort int, markServeActive bool) {
	ts := &s.tailscale
	ts.mu.Lock()
	if markServeActive {
		ts.serveActive = true
	}
	if listenPort > 0 {
		ts.listenPort = listenPort
	}
	ts.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(s.serverBaseContext(), 3*time.Second)
		defer cancel()
		sys := s.probeSystemTailscaleCached(ctx, true)
		s.syncSystemTailscaleListener(ctx, handler, sys)
		// Reuse host system Tailscale whenever running; never spawn a duplicate tsnet node.
		if sys.State == "running" {
			return
		}
		s.startLegacyEmbeddedTailscale(handler)
	}()
}
func (s *HTTPServer) startLegacyEmbeddedTailscale(handler http.Handler) {
	s.cfgMu.RLock()
	enabled := s.cfg.TailscaleEnabled()
	var tc config.TailscaleConfig
	if s.cfg.Tailscale != nil {
		tc = *s.cfg.Tailscale
	}
	s.cfgMu.RUnlock()
	ts := &s.tailscale
	ts.mu.Lock()
	if !enabled {
		ts.mu.Unlock()
		return
	}
	if ts.node != nil {
		ts.mu.Unlock()
		return
	}
	hostname := strings.TrimSpace(tc.Hostname)
	if hostname == "" {
		hostname = tunnel.DefaultTailscaleHostname("pebble")
	}
	node := tunnel.NewTailscaleNode(tunnel.TailscaleOptions{StateDir: s.tailscaleStateDir(), Hostname: hostname, ControlURL: tc.ControlURL, AuthKey: tc.AuthKey})
	srv := &http.Server{
		Handler: handler, ReadHeaderTimeout: 30 * time.Second, Protocols: newH2CServerProtocols(), BaseContext: func(net.Listener) context.Context { return s.serverBaseContext() },
		ConnContext: func(ctx context.Context, _ net.Conn) context.Context {
			return context.WithValue(ctx, viaTailscaleKey, true)
		},
	}
	ts.node, ts.srv, ts.err = node, srv, ""
	ts.mu.Unlock()
	go func() {
		if err := node.Start(); err != nil {
			ts.mu.Lock()
			if ts.node == node {
				ts.err, ts.node, ts.srv = err.Error(), nil, nil
			}
			ts.mu.Unlock()
			log.Printf("[tailscale] start: %v", err)
			return
		}
		ln, err := node.Listen(tunnel.Port)
		if err != nil {
			_ = node.Close()
			ts.mu.Lock()
			if ts.node == node {
				ts.err, ts.node, ts.srv = err.Error(), nil, nil
			}
			ts.mu.Unlock()
			log.Printf("[tailscale] listen: %v", err)
			return
		}
		log.Printf("[tailscale] listening on :%d as %s", tunnel.Port, hostname)
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("[tailscale] serve: %v", err)
		}
	}()
}
func (ts *tailscaleServe) shutdownSystemListener(ctx context.Context) {
	ts.mu.Lock()
	srv, ln := ts.sysSrv, ts.sysLn
	ts.sysIP, ts.sysPort, ts.sysSrv, ts.sysLn = "", 0, nil, nil
	ts.mu.Unlock()
	if srv != nil {
		if ctx == nil {
			ctx = context.Background()
		}
		if err := srv.Shutdown(ctx); err != nil {
			_ = srv.Close()
		}
	} else if ln != nil {
		_ = ln.Close()
	}
}
func (ts *tailscaleServe) shutdown(ctx context.Context) {
	ts.shutdownSystemListener(ctx)
	ts.mu.Lock()
	node, srv := ts.node, ts.srv
	ts.node, ts.srv, ts.err, ts.serveActive = nil, nil, "", false
	ts.mu.Unlock()
	if srv != nil {
		if err := srv.Shutdown(ctx); err != nil {
			_ = srv.Close()
		}
	}
	if node != nil {
		_ = node.Close()
	}
}
func (ts *tailscaleServe) logout(ctx context.Context) error {
	ts.mu.Lock()
	node, srv := ts.node, ts.srv
	ts.node, ts.srv, ts.err = nil, nil, ""
	ts.mu.Unlock()
	if srv != nil {
		if err := srv.Shutdown(ctx); err != nil {
			_ = srv.Close()
		}
	}
	if node != nil {
		return node.Logout(ctx)
	}
	return nil
}
func (s *HTTPServer) tailscaleStatus(ctx context.Context, reveal bool) map[string]any {
	s.cfgMu.RLock()
	enabled := s.cfg.TailscaleEnabled()
	var hostname, controlURL string
	if s.cfg.Tailscale != nil {
		hostname, controlURL = s.cfg.Tailscale.Hostname, s.cfg.Tailscale.ControlURL
	}
	s.cfgMu.RUnlock()

	sys := s.probeSystemTailscaleCached(ctx, reveal)
	if s.srv != nil {
		s.syncSystemTailscaleListener(ctx, s.srv.Handler, sys)
	}

	ts := &s.tailscale
	ts.mu.Lock()
	node, lastErr := ts.node, ts.err
	ts.mu.Unlock()

	tok := s.apiToken()
	var tokenEnvRef, authKeyEnvRef string
	if s.hub != nil {
		cfgPath := s.hub.Config().ConfigPath
		tokenEnvRef = config.RawAPITokenEnvRef(cfgPath)
		authKeyEnvRef = config.RawTailscaleAuthKeyEnvRef(cfgPath)
	}

	port := s.effectiveTailscalePort()
	mode := "none"
	st := tunnel.TailscaleState{State: "not_installed", Hostname: hostname, Error: lastErr}
	effectiveEnabled := false

	switch {
	case sys.State == "running":
		mode = "system"
		effectiveEnabled = true
		st = tunnel.TailscaleState{
			State:    "running",
			Hostname: cmp.Or(sys.Hostname, hostname),
			DNSName:  sys.DNSName,
			IP:       sys.IP,
			Tailnet:  sys.Tailnet,
			Account:  sys.Account,
		}
		if target := cmp.Or(sys.DNSName, sys.IP); target != "" {
			st.Link = fmt.Sprintf("tailscale://%s:%d", target, port)
		}
	case node != nil:
		mode = "embedded"
		effectiveEnabled = enabled
		st = node.Status(ctx, false)
	case lastErr != "":
		mode = "embedded"
		effectiveEnabled = enabled
		st.State = "error"
	case sys.Installed:
		mode = "system"
		effectiveEnabled = false
		st = tunnel.TailscaleState{
			State:    cmp.Or(sys.State, "stopped"),
			Hostname: cmp.Or(sys.Hostname, hostname),
			DNSName:  sys.DNSName,
			IP:       sys.IP,
			Tailnet:  sys.Tailnet,
			Account:  sys.Account,
		}
	default:
		mode = "none"
		effectiveEnabled = false
		st.State = "not_installed"
	}

	out := map[string]any{
		"mode":          mode,
		"installed":     sys.Installed,
		"enabled":       effectiveEnabled,
		"state":         st.State,
		"authUrl":       st.AuthURL,
		"hostname":      st.Hostname,
		"dnsName":       st.DNSName,
		"ip":            st.IP,
		"tailnet":       st.Tailnet,
		"account":       st.Account,
		"link":          st.Link,
		"installUrl":    tunnel.TailscaleInstallURL,
		"controlUrl":    controlURL,
		"error":         st.Error,
		"hasToken":      tok != "",
		"tokenEnvRef":   tokenEnvRef,
		"authKeyEnvRef": authKeyEnvRef,
	}
	if reveal && tokenEnvRef == "" && tok != "" {
		out["apiToken"] = tok
	}
	return out
}
func (s *HTTPServer) handleTailscale(w http.ResponseWriter, r *http.Request) {
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	reveal := r.URL.Query().Get("reveal") == "1"
	writeJSON(w, http.StatusOK, s.tailscaleStatus(r.Context(), reveal))
}
func (s *HTTPServer) handleSetTailscale(w http.ResponseWriter, r *http.Request) {
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	var req struct {
		Enabled    *bool   `json:"enabled"`
		Hostname   *string `json:"hostname"`
		ControlURL *string `json:"controlUrl"`
		AuthKey    *string `json:"authKey"`
		Logout     bool    `json:"logout"`
		APIToken   string  `json:"apiToken"`
		ResetToken bool    `json:"resetToken"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	if req.APIToken = strings.TrimSpace(req.APIToken); req.APIToken != "" && config.ContainsEnvRef(req.APIToken) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "apiToken cannot contain ${VAR} environment references via API; edit config/bots.json or .env directly"})
		return
	}
	if req.AuthKey != nil && config.ContainsEnvRef(strings.TrimSpace(*req.AuthKey)) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "authKey cannot contain ${VAR} environment references via API; edit config/bots.json or .env directly"})
		return
	}
	if req.ControlURL != nil && config.ContainsEnvRef(strings.TrimSpace(*req.ControlURL)) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "controlUrl cannot contain ${VAR} environment references via API; edit config/bots.json or .env directly"})
		return
	}
	var cfgPath string
	if s.hub != nil {
		cfgPath = s.hub.Config().ConfigPath
	}
	if (req.ResetToken || req.APIToken != "") && cfgPath != "" {
		if envRef := config.RawAPITokenEnvRef(cfgPath); envRef != "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("token is provided by environment variable %s; edit .env to change it", envRef)})
			return
		}
	}
	if req.AuthKey != nil && strings.TrimSpace(*req.AuthKey) != "" && cfgPath != "" {
		if envRef := config.RawTailscaleAuthKeyEnvRef(cfgPath); envRef != "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("Auth Key is provided by environment variable %s; edit .env to change it", envRef)})
			return
		}
	}
	s.cfgMu.RLock()
	curEnabled, prevToken := s.cfg.TailscaleEnabled(), s.cfg.APIToken
	var prevTS config.TailscaleConfig
	if s.cfg.Tailscale != nil {
		prevTS = *s.cfg.Tailscale
	}
	s.cfgMu.RUnlock()
	enable := curEnabled
	if req.Logout {
		enable = false
	} else if req.Enabled != nil {
		enable = *req.Enabled
	}
	nextTS := prevTS
	if nextTS.Enabled = enable; req.Hostname != nil {
		nextTS.Hostname = strings.TrimSpace(*req.Hostname)
	}
	if req.ControlURL != nil {
		nextTS.ControlURL = strings.TrimSpace(*req.ControlURL)
	}
	if req.Logout {
		nextTS.AuthKey = ""
	} else if req.AuthKey != nil {
		if ak := strings.TrimSpace(*req.AuthKey); ak != "" {
			nextTS.AuthKey = ak
		}
	}
	token := prevToken
	if req.ResetToken {
		var err error
		if token, err = newAPIToken(); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
	} else if req.APIToken != "" {
		token = req.APIToken
	} else if enable && token == "" {
		var err error
		if token, err = newAPIToken(); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
	}
	if s.hub != nil {
		if err := config.UpdateRaw(s.hub.Config(), func(raw *config.HubConfig) error {
			if raw.HTTP.Tailscale == nil {
				raw.HTTP.Tailscale = &config.TailscaleConfig{}
			}
			if raw.HTTP.Tailscale.Enabled = enable; req.Hostname != nil {
				if !(nextTS.Hostname == prevTS.Hostname && config.ContainsEnvRef(raw.HTTP.Tailscale.Hostname)) {
					raw.HTTP.Tailscale.Hostname = nextTS.Hostname
				}
			}
			if req.ControlURL != nil {
				if !(nextTS.ControlURL == prevTS.ControlURL && config.ContainsEnvRef(raw.HTTP.Tailscale.ControlURL)) {
					raw.HTTP.Tailscale.ControlURL = nextTS.ControlURL
				}
			}
			if req.Logout {
				if config.RawTailscaleAuthKeyEnvRef(cfgPath) == "" {
					raw.HTTP.Tailscale.AuthKey = ""
				}
			} else if req.AuthKey != nil && strings.TrimSpace(*req.AuthKey) != "" {
				raw.HTTP.Tailscale.AuthKey = nextTS.AuthKey
			}
			if token != prevToken {
				raw.HTTP.APIToken = token
			}
			return nil
		}); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": fmt.Sprintf("save config: %v", err)})
			return
		}
	}
	s.cfgMu.Lock()
	s.cfg.Tailscale, s.cfg.APIToken = &nextTS, token
	s.rebuildAuthTokenIndexLocked()
	s.cfgMu.Unlock()
	if token != prevToken {
		if s.hub != nil {
			s.hub.SetAPIToken(token)
		}
		s.notifyTokenChanged(token)
	}
	if token != "" && (token != prevToken || enable) {
		http.SetCookie(w, &http.Cookie{Name: authCookie, Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil, MaxAge: 30 * 24 * 3600})
	}
	if req.Logout {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		_ = s.tailscale.logout(ctx)
	} else if !enable {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		s.tailscale.shutdown(ctx)
	} else if s.srv != nil {
		if req.Hostname != nil || req.ControlURL != nil || (req.AuthKey != nil && strings.TrimSpace(*req.AuthKey) != "") {
			ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
			s.tailscale.shutdown(ctx)
			cancel()
		}
		s.startTailscale(s.srv.Handler)
		s.tailscale.mu.Lock()
		node := s.tailscale.node
		s.tailscale.mu.Unlock()
		if node != nil {
			wctx, wcancel := context.WithTimeout(r.Context(), 1500*time.Millisecond)
			_ = node.WaitStateChange(wctx)
			wcancel()
		}
	}
	writeJSON(w, http.StatusOK, s.tailscaleStatus(r.Context(), token != prevToken))
}
func (s *HTTPServer) handleTailscaleQR(w http.ResponseWriter, r *http.Request) {
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	st := s.tailscaleStatus(r.Context(), false)
	stateStr, _ := st["state"].(string)
	link, _ := st["link"].(string)
	if stateStr != "running" || link == "" {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "tailscale not ready"})
		return
	}
	qrData := link
	if tok := s.apiToken(); tok != "" {
		qrData = link + "#token=" + url.QueryEscape(tok)
	}
	code, err := qr.Encode(qrData, qr.M)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	code.Scale = 6
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(code.PNG())
}
