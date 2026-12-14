package desktophost

import (
	"bot-hub/internal/config"
	"bot-hub/internal/node"
	"bot-hub/internal/state"
	"bot-hub/internal/syncer"
	"bot-hub/internal/tunnel"
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func canonicalRemoteLink(raw string) string {
	clean, _ := tunnel.ExtractTokenFromLink(raw)
	clean = strings.TrimSpace(clean)
	if clean == "" {
		return ""
	}
	lower := strings.ToLower(clean)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		if u, err := url.Parse(clean); err == nil && u.Host != "" {
			return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host) + strings.TrimRight(u.Path, "/")
		}
	}
	if strings.HasPrefix(lower, "tailscale://") {
		if addr, err := tunnel.ParseTailscaleLink(clean); err == nil {
			return "tailscale://" + strings.ToLower(addr)
		}
	}
	if strings.HasPrefix(lower, "mesh://") {
		return "mesh://" + strings.TrimRight(clean[len("mesh://"):], "/")
	}
	if strings.HasPrefix(lower, "tailcat://") {
		return "tailcat://" + strings.TrimRight(clean[len("tailcat://"):], "/")
	}
	return strings.TrimRight(clean, "/")
}

func remoteLinkChanged(prevLink, nextLink string) bool {
	return canonicalRemoteLink(prevLink) != canonicalRemoteLink(nextLink)
}

func (h *Host) Start(p Prefs) {
	h.preemptActiveStart()
	h.opMu.Lock()
	modeURL, ok := h.startLocked(p)
	h.opMu.Unlock()
	if ok && h.hooks.OnModeURL != nil {
		h.hooks.OnModeURL(modeURL)
	}
}

func (h *Host) startLocked(p Prefs) (string, bool) {
	h.haltLocked()
	h.setStatusState("starting", "")

	var linkChanged bool
	if p.Mode == "remote" {
		cleanLink, _ := tunnel.ExtractTokenFromLink(p.Link)
		h.mu.Lock()
		linkChanged = remoteLinkChanged(h.prefs.Link, cleanLink)
		if linkChanged {
			h.prefs.AllowNode = false
		}
		h.mu.Unlock()
		if linkChanged {
			p.AllowNode = false
			h.Save()
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	h.setActiveStartCancel(cancel)
	defer h.setActiveStartCancel(nil)

	done := make(chan struct{})
	var (
		modeURL string
		tok     string
		err     error
	)
	switch p.Mode {
	case "local":
		modeURL, tok, err = h.startLocal(ctx, done)
	case "remote":
		modeURL, tok, err = h.startRemote(ctx, p.Link, p.RemoteToken, done)
	default:
		close(done)
		err = errors.New("unknown mode")
	}
	if err != nil {
		preempted := ctx.Err() != nil
		cancel()
		<-done
		if !preempted {
			h.setStatusState("error", err.Error())
		}
		return "", false
	}
	if ctx.Err() != nil {
		cancel()
		<-done
		return "", false
	}

	h.mu.Lock()
	h.prefs.Mode = p.Mode
	if p.Mode == "remote" {
		cleanLink, linkTok := tunnel.ExtractTokenFromLink(p.Link)
		if linkChanged || remoteLinkChanged(h.prefs.Link, cleanLink) {
			h.prefs.AllowNode = false
			if linkTok == "" && strings.TrimSpace(p.RemoteToken) == "" {
				h.prefs.RemoteToken = ""
			}
		}
		h.prefs.Link = cleanLink
		if tok != "" {
			h.prefs.RemoteToken = tok
		}
		h.prefs.FailoverActive = false
	} else {
		h.prefs.FailoverActive = p.FailoverActive && strings.TrimSpace(h.prefs.Link) != ""
	}
	h.activeURL = strings.TrimRight(modeURL, "/")
	h.activeToken = tok
	h.stop = func() { cancel(); <-done }
	h.mu.Unlock()

	h.Save()
	h.setStatusState("", "")
	return modeURL, true
}

func (h *Host) startLocal(ctx context.Context, done chan struct{}) (string, string, error) {
	if h.hooks.ServeLocal == nil {
		close(done)
		return "", "", errors.New("local server handler not configured")
	}
	if err := EnsureConfig(h.dir); err != nil {
		close(done)
		return "", "", err
	}
	cfg, _, err := config.Load(h.dir, "")
	if err != nil {
		close(done)
		return "", "", err
	}
	base := cfg.HTTP.BaseURL()
	errc := make(chan error, 1)
	go func() { errc <- h.hooks.ServeLocal(ctx, h.dir); close(done) }()
	warmClient := &http.Client{Timeout: 3 * time.Second}
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if err := ctx.Err(); err != nil {
			return "", "", err
		}
		select {
		case err := <-errc:
			return "", "", fmt.Errorf("local service exited: %v", err)
		default:
		}
		if req, rerr := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/meta", nil); rerr == nil {
			if cfg.HTTP.APIToken != "" {
				req.Header.Set("Authorization", "Bearer "+cfg.HTTP.APIToken)
			}
			if r, err := warmClient.Do(req); err == nil {
				pidHdr := strings.TrimSpace(r.Header.Get("X-Pebble-PID"))
				r.Body.Close()
				if r.StatusCode == http.StatusOK && (pidHdr == "" || pidHdr == strconv.Itoa(os.Getpid())) {
					if sreq, serr := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/settings", nil); serr == nil {
						if cfg.HTTP.APIToken != "" {
							sreq.Header.Set("Authorization", "Bearer "+cfg.HTTP.APIToken)
						}
						if sr, serr := warmClient.Do(sreq); serr == nil {
							sr.Body.Close()
						}
					}
					return base + "/", cfg.HTTP.APIToken, nil
				}
			}
		}
	}
	return "", "", errors.New("local service did not respond")
}

func ParseRemoteTarget(rawLink string) (RemoteTarget, error) {
	link, tok := tunnel.ExtractTokenFromLink(rawLink)
	trimmed := strings.TrimSpace(link)
	if trimmed == "" {
		return RemoteTarget{}, errors.New("remote address is required")
	}
	if strings.HasPrefix(strings.ToLower(trimmed), "mesh://") {
		trimmed = strings.TrimRight(trimmed, "/")
		if _, _, err := tunnel.ParseMeshLink(trimmed); err != nil {
			return RemoteTarget{}, err
		}
		return RemoteTarget{Kind: "mesh", Link: trimmed, Token: tok}, nil
	}
	if strings.HasPrefix(trimmed, "tailcat://") {
		if _, _, err := tunnel.ParseLink(trimmed); err != nil {
			return RemoteTarget{}, err
		}
		return RemoteTarget{Kind: "tailcat", Link: trimmed, Token: tok}, nil
	}
	if strings.HasPrefix(trimmed, "tailscale://") {
		addr, err := tunnel.ParseTailscaleLink(trimmed)
		if err != nil {
			return RemoteTarget{}, err
		}
		return RemoteTarget{
			Kind:    "tailscale",
			Link:    trimmed,
			Token:   tok,
			Addr:    addr,
			BaseURL: "http://" + addr,
		}, nil
	}
	if strings.HasPrefix(trimmed, "http://") || strings.HasPrefix(trimmed, "https://") {
		u, err := url.Parse(trimmed)
		if err != nil || u.Host == "" {
			return RemoteTarget{}, fmt.Errorf("invalid remote address: %s", trimmed)
		}
		return RemoteTarget{
			Kind:    "http",
			Link:    trimmed,
			Token:   tok,
			BaseURL: u.Scheme + "://" + u.Host,
		}, nil
	}
	return RemoteTarget{}, errors.New("expected mesh://, tailcat://, tailscale://, or http(s):// address")
}

func (h *Host) startRemote(ctx context.Context, rawLink, overrideToken string, done chan struct{}) (string, string, error) {
	target, err := ParseRemoteTarget(rawLink)
	if err != nil {
		close(done)
		return "", "", err
	}

	var (
		tr          *http.Transport
		closeClient func() error
		upstream    *url.URL
	)
	if target.Kind == "mesh" {
		dial, cfn, err := tunnel.ConnectMesh(ctx, target.Link, tunnel.MeshTransportOptions{})
		if err != nil {
			close(done)
			return "", "", err
		}
		closeClient = cfn
		tr = &http.Transport{
			DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) { return dial(dctx) },
		}
	} else if target.Kind == "tailcat" {
		dial, cfn, err := tunnel.Connect(ctx, target.Link)
		if err != nil {
			close(done)
			return "", "", err
		}
		closeClient = cfn
		tr = &http.Transport{
			DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) { return dial(dctx) },
		}
	} else if target.Kind == "tailscale" {
		u, err := url.Parse(target.BaseURL)
		if err != nil {
			close(done)
			return "", "", err
		}
		upstream = u
		closeClient = func() error { return nil }
		tsNode := h.ensureTailscaleNodeForDial(ctx)
		if tsNode != nil {
			wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
			werr := tsNode.WaitRunning(wctx)
			wcancel()
			if werr == nil {
				dialAddr := target.Addr
				tr = &http.Transport{
					DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) {
						return tsNode.Dial(dctx, dialAddr)
					},
				}
			}
		}
		if tr == nil {
			tr = &http.Transport{}
		}
		probeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		req, _ := http.NewRequestWithContext(probeCtx, http.MethodGet, target.BaseURL+"/healthz", nil)
		resp, err := (&http.Client{Transport: tr}).Do(req)
		cancel()
		if err != nil {
			tr.CloseIdleConnections()
			close(done)
			return "", "", fmt.Errorf("cannot reach %s: %w", target.BaseURL, err)
		}
		resp.Body.Close()
	} else {
		u, err := url.Parse(target.BaseURL)
		if err != nil {
			close(done)
			return "", "", err
		}
		upstream = u
		closeClient = func() error { return nil }
		tr = &http.Transport{}
		probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		req, _ := http.NewRequestWithContext(probeCtx, http.MethodGet, target.BaseURL+"/healthz", nil)
		resp, err := (&http.Client{Transport: tr}).Do(req)
		cancel()
		if err != nil {
			tr.CloseIdleConnections()
			close(done)
			return "", "", fmt.Errorf("cannot reach %s: %w", target.BaseURL, err)
		}
		resp.Body.Close()
	}

	link := target.Link
	tok := strings.TrimSpace(target.Token)
	if tok == "" {
		tok = strings.TrimSpace(overrideToken)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:3790")
	if err != nil {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
	}
	if err != nil {
		_ = closeClient()
		close(done)
		return "", "", err
	}

	localURL := "http://" + ln.Addr().String()
	if tr == nil {
		tr = &http.Transport{}
	}

	h.mu.Lock()
	linkChanged := remoteLinkChanged(h.prefs.Link, link)
	nodeID, nodeName := h.prefs.NodeID, h.prefs.NodeName
	allowNode := h.prefs.AllowNode && !linkChanged
	if linkChanged {
		h.prefs.AllowNode = false
	}
	if tok == "" && !linkChanged {
		tok = h.prefs.RemoteToken
	}
	perms := append([]string(nil), h.prefs.NodePerms...)
	workspaces := append([]node.NodeWorkspace(nil), h.prefs.NodeWorkspaces...)
	prioTier := h.prefs.LocalNodePriorityTier
	prioWeight := h.prefs.LocalNodePriorityWeight
	autoUpdate := h.prefs.AutoUpdate == nil || *h.prefs.AutoUpdate
	h.mu.Unlock()

	agent := node.NewAgent(node.AgentOptions{
		NodeID:          nodeID,
		Name:            nodeName,
		PriorityTier:    prioTier,
		PriorityWeight:  prioWeight,
		BaseURL:         localURL,
		Token:           tok,
		Permissions:     perms,
		Workspaces:      workspaces,
		Enabled:         allowNode,
		HTTPClient:      &http.Client{Transport: tr},
		AutoUpdate:      autoUpdate,
		UpdateStateDir:  filepath.Join(h.dir, "state"),
		EmbedProvider:   h.ensureLocalEmbed(),
		OnUpdateRestart: h.hooks.OnUpdateRestart,
		OnState:         func() { h.notify() },
		OnWorkspacesChanged: func(ws []node.NodeWorkspace) {
			h.mu.Lock()
			h.prefs.NodeWorkspaces = append([]node.NodeWorkspace(nil), ws...)
			h.mu.Unlock()
			h.Save()
			h.notify()
		},
	})
	h.mu.Lock()
	h.nodeAgent = agent
	if linkChanged || tok != "" {
		h.prefs.RemoteToken = tok
	}
	h.mu.Unlock()

	srv := &http.Server{
		Handler: newRemoteProxyHandlerWithIdentity(upstream, tr, func(resp *http.Response) error {
			h.syncRemoteTokenFromResponse(resp)
			return nil
		}, func() (string, string) {
			return readLocalHostID(h.dir), h.currentNodeID()
		}),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		defer close(done)
		defer func() {
			h.mu.Lock()
			if h.nodeAgent == agent {
				h.nodeAgent = nil
			}
			h.mu.Unlock()
			agent.Close()
			tr.CloseIdleConnections()
			_ = closeClient()
			h.notify()
		}()
		<-ctx.Done()
		sctx, scancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer scancel()
		_ = srv.Shutdown(sctx)
	}()

	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("[remote-proxy] %v", err)
		}
	}()
	return localURL + "/", tok, nil
}

func requireSameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if origin := r.Header.Get("Origin"); origin != "" {
			u, err := url.Parse(origin)
			if err != nil || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host != r.Host {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":"cross-origin request rejected"}`))
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func isMobileProxyRequest(r *http.Request) bool {
	if r == nil {
		return false
	}
	client := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Pebble-Client")))
	if client == "android" || client == "ios" || client == "ipados" {
		return true
	}
	plat := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Pebble-Client-Platform")))
	if plat == "ios" || plat == "ipados" || plat == "android" {
		return true
	}
	ua := strings.ToLower(r.UserAgent())
	return strings.Contains(ua, "iphone") ||
		strings.Contains(ua, "ipad") ||
		strings.Contains(ua, "ipod") ||
		strings.Contains(ua, "android") ||
		strings.Contains(ua, "mobile")
}

func newRemoteProxyHandler(upstream *url.URL, tr http.RoundTripper, modifyResponse func(*http.Response) error) http.Handler {
	return newRemoteProxyHandlerWithIdentity(upstream, tr, modifyResponse, nil)
}

func newRemoteProxyHandlerWithIdentity(
	upstream *url.URL,
	tr http.RoundTripper,
	modifyResponse func(*http.Response) error,
	clientIdentity func() (hostID, nodeID string),
) http.Handler {
	rp := &httputil.ReverseProxy{
		Transport:     tr,
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			if clientIdentity != nil && !isMobileProxyRequest(pr.In) {
				hostID, nodeID := clientIdentity()
				if hostID != "" && strings.TrimSpace(pr.Out.Header.Get("X-Pebble-Client-Host-Id")) == "" {
					pr.Out.Header.Set("X-Pebble-Client-Host-Id", hostID)
				}
				if nodeID != "" && strings.TrimSpace(pr.Out.Header.Get("X-Pebble-Client-Node-Id")) == "" {
					pr.Out.Header.Set("X-Pebble-Client-Node-Id", nodeID)
				}
			}
			if upstream != nil {
				pr.Out.URL.Scheme = upstream.Scheme
				pr.Out.URL.Host = upstream.Host
				pr.Out.Host = upstream.Host
				if pr.In.Header.Get("Origin") != "" {
					pr.Out.Header.Set("Origin", upstream.Scheme+"://"+upstream.Host)
				}
				return
			}
			pr.Out.URL.Scheme = "http"
			pr.Out.URL.Host = pr.In.Host
			pr.Out.Host = pr.In.Host
		},
		ModifyResponse: modifyResponse,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/api/local-node", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"local-node control is not exposed on remote proxy"}`))
	})
	mux.Handle("/", rp)

	return requireLoopbackHost(requireSameOrigin(mux))
}

func (h *Host) syncRemoteTokenFromResponse(resp *http.Response) {
	if resp == nil || resp.StatusCode != http.StatusOK || resp.Request == nil {
		return
	}
	if resp.Request.Method != http.MethodPost || resp.Request.URL.Path != "/api/login" {
		return
	}
	for _, c := range resp.Cookies() {
		if c.Name == "bot_hub_token" && strings.TrimSpace(c.Value) != "" {
			h.setRemoteToken(c.Value)
			break
		}
	}
}

func (h *Host) peerHTTPClient(ctx context.Context, rawLink, fallbackToken string) (*http.Client, string, string, func(), error) {
	link, linkTok := tunnel.ExtractTokenFromLink(rawLink)
	link = strings.TrimSpace(link)
	tok := strings.TrimSpace(linkTok)
	if tok == "" {
		tok = strings.TrimSpace(fallbackToken)
	}
	if strings.HasPrefix(strings.ToLower(link), "mesh://") {
		link = strings.TrimRight(link, "/")
		dial, closeClient, err := tunnel.ConnectMesh(ctx, link, tunnel.MeshTransportOptions{})
		if err != nil {
			return nil, "", "", nil, err
		}
		tr := &http.Transport{
			DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) { return dial(dctx) },
		}
		cli := &http.Client{
			Timeout:   15 * time.Second,
			Transport: tr,
		}
		return cli, "http://mesh.local", tok, func() {
			tr.CloseIdleConnections()
			_ = closeClient()
		}, nil
	}
	if strings.HasPrefix(link, "tailcat://") {
		dial, closeClient, err := tunnel.Connect(ctx, link)
		if err != nil {
			return nil, "", "", nil, err
		}
		tr := &http.Transport{
			DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) { return dial(dctx) },
		}
		cli := &http.Client{
			Timeout:   15 * time.Second,
			Transport: tr,
		}
		return cli, "http://tailcat.local", tok, func() {
			tr.CloseIdleConnections()
			_ = closeClient()
		}, nil
	}
	if strings.HasPrefix(link, "tailscale://") {
		addr, err := tunnel.ParseTailscaleLink(link)
		if err != nil {
			return nil, "", "", nil, err
		}
		tsNode := h.ensureTailscaleNodeForDial(ctx)
		var tr *http.Transport
		if tsNode != nil {
			wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
			werr := tsNode.WaitRunning(wctx)
			wcancel()
			if werr != nil {
				return nil, "", "", nil, fmt.Errorf("tailscale node not ready: %w", werr)
			}
			dialAddr := addr
			tr = &http.Transport{
				DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) {
					return tsNode.Dial(dctx, dialAddr)
				},
			}
		} else {
			tr = &http.Transport{}
		}
		cli := &http.Client{
			Timeout:   15 * time.Second,
			Transport: tr,
		}
		return cli, "http://" + addr, tok, func() { tr.CloseIdleConnections() }, nil
	}
	return &http.Client{Timeout: 15 * time.Second}, strings.TrimRight(link, "/"), tok, func() {}, nil
}

func (h *Host) FailoverToLocal() {
	h.opMu.Lock()
	h.mu.Lock()
	p := h.prefs
	h.mu.Unlock()
	if p.Mode != "remote" || strings.TrimSpace(p.Link) == "" {
		h.opMu.Unlock()
		return
	}
	h.setStatus("Syncing data from remote peer and switching to local failover…")
	if err := EnsureConfig(h.dir); err != nil {
		h.opMu.Unlock()
		h.setStatus("Failed to initialize local config: " + err.Error())
		return
	}
	cfg, _, err := config.Load(h.dir, "")
	if err != nil {
		h.opMu.Unlock()
		h.setStatus("Failed to load local config: " + err.Error())
		return
	}
	store, err := state.NewStore(cfg.StateFile)
	if err != nil {
		h.opMu.Unlock()
		h.setStatus("Failed to open local state DB: " + err.Error())
		return
	}
	svc := syncer.NewWithStore(cfg, store)

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	cli, peerBase, peerTok, cleanup, dialErr := h.peerHTTPClient(ctx, p.Link, p.RemoteToken)
	pulled := false
	if dialErr == nil {
		if _, err := svc.PullFromPeer(ctx, cli, peerBase, peerTok); err == nil {
			pulled = true
		}
		cleanup()
	}
	cancel()
	if !pulled && cfg.Sync.GitEnabled() {
		gctx, gcancel := context.WithTimeout(context.Background(), 20*time.Second)
		_, _ = syncer.CheckpointPull(gctx, cfg)
		gcancel()
	}
	_ = store.Close()

	p.Mode = "local"
	p.FailoverActive = true
	modeURL, ok := h.startLocked(p)
	h.opMu.Unlock()
	if ok && h.hooks.OnModeURL != nil {
		h.hooks.OnModeURL(modeURL)
	}
}

func (h *Host) FailbackToRemote() {
	h.opMu.Lock()
	h.mu.Lock()
	p := h.prefs
	h.mu.Unlock()
	if p.Mode != "local" || strings.TrimSpace(p.Link) == "" {
		h.opMu.Unlock()
		return
	}
	h.setStatus("Syncing local changes back to remote peer…")
	cfg, _, err := config.Load(h.dir, "")
	if err != nil {
		h.opMu.Unlock()
		h.setStatus("Failed to load local config: " + err.Error())
		return
	}
	store, err := state.NewStore(cfg.StateFile)
	if err != nil {
		h.opMu.Unlock()
		h.setStatus("Failed to open local state DB: " + err.Error())
		return
	}
	svc := syncer.NewWithStore(cfg, store)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	cli, peerBase, peerTok, cleanup, err := h.peerHTTPClient(ctx, p.Link, p.RemoteToken)
	if err != nil {
		cancel()
		_ = store.Close()
		h.opMu.Unlock()
		h.setStatus("Failed to reach remote peer; staying in local mode: " + err.Error())
		return
	}
	_, pushErr := svc.PushToPeer(ctx, cli, peerBase, peerTok)
	cleanup()
	cancel()
	if pushErr != nil {
		_ = store.Close()
		h.opMu.Unlock()
		h.setStatus("Failed to sync changes; staying in local mode: " + pushErr.Error())
		return
	}
	if cfg.Sync.GitEnabled() {
		gctx, gcancel := context.WithTimeout(context.Background(), 20*time.Second)
		_, _ = syncer.CheckpointPush(gctx, cfg, svc.HostID())
		gcancel()
	}
	_ = store.Close()

	p.Mode = "remote"
	p.FailoverActive = false
	modeURL, ok := h.startLocked(p)
	h.opMu.Unlock()
	if ok && h.hooks.OnModeURL != nil {
		h.hooks.OnModeURL(modeURL)
	}
}

func (h *Host) setRemoteToken(tok string) {
	tok = strings.TrimSpace(tok)
	if tok == "" {
		return
	}
	h.mu.Lock()
	changed := h.prefs.RemoteToken != tok
	if changed {
		h.prefs.RemoteToken = tok
	}
	if h.prefs.Mode == "remote" {
		h.activeToken = tok
	}
	agent := h.nodeAgent
	h.mu.Unlock()
	if changed {
		h.Save()
		h.notify()
	}
	if agent != nil {
		agent.SetToken(tok)
	}
}
