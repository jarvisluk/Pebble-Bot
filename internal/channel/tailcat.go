package channel

import (
	"bot-hub/internal/config"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/tunnel"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"rsc.io/qr"
	"strings"
	"sync"
	"tailscale.com/tailcfg"
	"time"
)

var (
	tailcatDERPInitialReprobeDelay = 60 * time.Second
	tailcatDERPReprobeInterval     = 5 * time.Minute
	tailcatRetryInitialDelay       = 2 * time.Second
	tailcatRetryMaxDelay           = 60 * time.Second
	tailcatProbeBetterDERPFn       = tunnel.ProbeBetterDERPRegion
	tailcatListenHandleFn          = tunnel.ListenHandle
)

type ctxKey int

const viaTailcatKey ctxKey = 0

func viaTailcat(r *http.Request) bool { v, _ := r.Context().Value(viaTailcatKey).(bool); return v }

type tailcatServe struct {
	mu               sync.Mutex
	gen              uint64
	state, link, err string
	srv              *http.Server
	handle           *tunnel.TailcatHandle
	stop             func()
	reprobeCancel    context.CancelFunc
	retryCancel      context.CancelFunc
}

func (s *HTTPServer) attachTailcatMeshUnderlay(mn *mesh.Node) {
	if s == nil || mn == nil {
		return
	}
	tunnel.RegisterTailcatUnderlayDialer(mn)
	t := &s.tailcat
	t.mu.Lock()
	state, handle := t.state, t.handle
	t.mu.Unlock()
	if state == "ready" && handle != nil {
		if err := handle.AttachMesh(s.serverBaseContext(), mn); err != nil && !errors.Is(err, net.ErrClosed) && !errors.Is(err, context.Canceled) {
			log.Printf("[tailcat] attach mesh underlay: %v", err)
		}
	}
}
func (s *HTTPServer) startTailcat(handler http.Handler) {
	s.cfgMu.RLock()
	enabled := s.cfg.TailcatEnabled()
	s.cfgMu.RUnlock()
	t := &s.tailcat
	t.mu.Lock()
	if !enabled {
		if t.retryCancel != nil {
			t.retryCancel()
			t.retryCancel = nil
		}
		t.gen++
		t.state = "disabled"
		t.mu.Unlock()
		return
	}
	if t.state == "connecting" || t.state == "ready" {
		t.mu.Unlock()
		return
	}
	if t.retryCancel != nil {
		t.retryCancel()
		t.retryCancel = nil
	}
	t.gen++
	gen := t.gen
	t.mu.Unlock()
	s.launchTailcatAttempt(gen, handler, 0)
}

func (s *HTTPServer) launchTailcatAttempt(gen uint64, handler http.Handler, attempt int) {
	s.cfgMu.RLock()
	enabled := s.cfg.TailcatEnabled()
	var derpMapURL string
	if s.cfg.Tailcat != nil {
		derpMapURL = s.cfg.Tailcat.DERPMapURL
	}
	s.cfgMu.RUnlock()
	t := &s.tailcat
	t.mu.Lock()
	if !enabled || t.gen != gen || s.serverBaseContext().Err() != nil {
		t.mu.Unlock()
		return
	}
	t.state, t.err, t.link, t.handle = "connecting", "", "", nil
	srv := &http.Server{
		Handler: handler, ReadHeaderTimeout: 30 * time.Second, Protocols: newH2CServerProtocols(), BaseContext: func(net.Listener) context.Context { return s.serverBaseContext() },
		ConnContext: func(ctx context.Context, _ net.Conn) context.Context {
			return context.WithValue(ctx, viaTailcatKey, true)
		},
	}
	t.srv = srv
	t.mu.Unlock()
	go func() {
		identity := filepath.Join(filepath.Dir(s.hub.Config().StateFile), "tailcat-identity.json")
		handle, err := tailcatListenHandleFn(s.serverBaseContext(), identity, derpMapURL)
		t.mu.Lock()
		if t.gen != gen || t.state != "connecting" || t.srv != srv {
			t.mu.Unlock()
			if handle != nil {
				_ = handle.Close()
			}
			return
		}
		if err != nil {
			t.state, t.err, t.link, t.srv, t.handle, t.stop = "error", err.Error(), "", nil, nil, nil
			t.mu.Unlock()
			log.Printf("[tailcat] start failed (attempt=%d): %v", attempt+1, err)
			s.scheduleTailcatRetry(gen, handler, attempt+1)
			return
		}
		reprobeCtx, reprobeCancel := context.WithCancel(s.serverBaseContext())
		if t.reprobeCancel != nil {
			t.reprobeCancel()
		}
		t.state, t.link, t.handle, t.stop, t.reprobeCancel = "ready", handle.Link, handle, func() { _ = handle.Close() }, reprobeCancel
		t.mu.Unlock()
		if s.hub != nil {
			if mn := s.hub.MeshNode(); mn != nil {
				s.attachTailcatMeshUnderlay(mn)
			}
		}
		s.invalidateMeshEntryLinksCache()
		if tunnel.ShouldReprobeDERPRegion(handle.Region, handle.RegionRTT) {
			go s.monitorTailcatDERPRegion(reprobeCtx, handler, identity, derpMapURL)
		} else {
			reprobeCancel()
		}
		log.Printf("[tailcat] ready; open the Web UI (Remote Access) for the link / QR code")
		s.serveTailcatHandle(gen, handler, srv, handle, "initial")
	}()
}

func (s *HTTPServer) serveTailcatHandle(gen uint64, handler http.Handler, srv *http.Server, handle *tunnel.TailcatHandle, label string) {
	err := srv.Serve(handle.TCPListener)
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Printf("[tailcat] serve (%s): %v", label, err)
	}
	t := &s.tailcat
	t.mu.Lock()
	stillCurrent := t.gen == gen && t.srv == srv
	var reprobeCancel context.CancelFunc
	if stillCurrent {
		errMsg := "tailcat listener exited"
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			errMsg = err.Error()
		}
		reprobeCancel = t.reprobeCancel
		t.state = "error"
		t.err = errMsg
		t.link = ""
		t.srv = nil
		t.handle = nil
		t.stop = nil
		t.reprobeCancel = nil
	}
	t.mu.Unlock()
	if !stillCurrent {
		return
	}
	if reprobeCancel != nil {
		reprobeCancel()
	}
	if handle != nil {
		_ = handle.Close()
	}
	s.invalidateMeshEntryLinksCache()
	s.scheduleTailcatRetry(gen, handler, 1)
}

func tailcatBackoffDelay(attempt int) time.Duration {
	base := tailcatRetryInitialDelay
	if base <= 0 {
		base = 2 * time.Second
	}
	maxDelay := tailcatRetryMaxDelay
	if maxDelay <= 0 {
		maxDelay = 60 * time.Second
	}
	shift := attempt - 1
	if shift < 0 {
		shift = 0
	}
	if shift > 10 {
		shift = 10
	}
	delay := base << shift
	if delay <= 0 || delay > maxDelay {
		delay = maxDelay
	}
	return delay
}

func (s *HTTPServer) scheduleTailcatRetry(gen uint64, handler http.Handler, attempt int) {
	if s == nil {
		return
	}
	baseCtx := s.serverBaseContext()
	if baseCtx.Err() != nil {
		return
	}
	s.cfgMu.RLock()
	enabled := s.cfg.TailcatEnabled()
	s.cfgMu.RUnlock()
	if !enabled {
		return
	}
	delay := tailcatBackoffDelay(attempt)
	t := &s.tailcat
	t.mu.Lock()
	if t.gen != gen || t.state != "error" {
		t.mu.Unlock()
		return
	}
	if t.retryCancel != nil {
		t.retryCancel()
	}
	rctx, rcancel := context.WithCancel(baseCtx)
	t.retryCancel = rcancel
	t.mu.Unlock()
	log.Printf("[tailcat] scheduling reconnect attempt %d in %s", attempt, delay)
	go func() {
		defer rcancel()
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-rctx.Done():
			return
		case <-timer.C:
		}
		s.launchTailcatAttempt(gen, handler, attempt)
	}()
}

func (s *HTTPServer) monitorTailcatDERPRegion(ctx context.Context, handler http.Handler, identity, derpMapURL string) {
	wait := tailcatDERPInitialReprobeDelay
	if wait <= 0 {
		wait = 60 * time.Second
	}
	interval := tailcatDERPReprobeInterval
	if interval <= 0 {
		interval = 5 * time.Minute
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		t := &s.tailcat
		t.mu.Lock()
		if t.state != "ready" || t.handle == nil {
			t.mu.Unlock()
			return
		}
		curHandle := t.handle
		curRegion := curHandle.Region
		curRTT := curHandle.RegionRTT
		t.mu.Unlock()
		if !tunnel.ShouldReprobeDERPRegion(curRegion, curRTT) {
			return
		}
		better, betterRTT, switched := tailcatProbeBetterDERPFn(ctx, derpMapURL, curRegion)
		if ctx.Err() != nil {
			return
		}
		if switched && better != nil && betterRTT > 0 && (curRTT <= 0 || betterRTT < curRTT) {
			log.Printf("[tailcat] DERP reprobe found faster region id=%d code=%s rtt=%s (was rtt=%s); rotating tailcat server",
				better.RegionID, better.RegionCode, betterRTT.Round(time.Millisecond), curRTT.Round(time.Millisecond))
			if s.rotateTailcatHandle(ctx, handler, curHandle, identity, derpMapURL, better, betterRTT) {
				if !tunnel.ShouldReprobeDERPRegion(better, betterRTT) {
					return
				}
			}
		}
		timer.Reset(interval)
	}
}

func (s *HTTPServer) rotateTailcatHandle(ctx context.Context, handler http.Handler, expectedOld *tunnel.TailcatHandle, identity, derpMapURL string, _ *tailcfg.DERPRegion, _ time.Duration) bool {
	newHandle, err := tailcatListenHandleFn(ctx, identity, derpMapURL)
	if err != nil {
		log.Printf("[tailcat] DERP rotation failed: %v", err)
		return false
	}
	newSrv := &http.Server{
		Handler: handler, ReadHeaderTimeout: 30 * time.Second, Protocols: newH2CServerProtocols(), BaseContext: func(net.Listener) context.Context { return s.serverBaseContext() },
		ConnContext: func(cctx context.Context, _ net.Conn) context.Context {
			return context.WithValue(cctx, viaTailcatKey, true)
		},
	}
	t := &s.tailcat
	t.mu.Lock()
	if t.state != "ready" || t.handle != expectedOld {
		t.mu.Unlock()
		_ = newHandle.Close()
		return false
	}
	oldSrv, oldStop := t.srv, t.stop
	gen := t.gen
	t.srv = newSrv
	t.handle = newHandle
	t.link = newHandle.Link
	t.stop = func() { _ = newHandle.Close() }
	t.mu.Unlock()

	if expectedOld != nil {
		expectedOld.DetachMesh()
	}
	if s.hub != nil {
		if mn := s.hub.MeshNode(); mn != nil {
			s.attachTailcatMeshUnderlay(mn)
		}
	}
	s.invalidateMeshEntryLinksCache()
	go s.serveTailcatHandle(gen, handler, newSrv, newHandle, "rotated")
	go func() {
		if oldSrv != nil {
			sctx, scancel := context.WithTimeout(context.Background(), 5*time.Second)
			if err := oldSrv.Shutdown(sctx); err != nil {
				_ = oldSrv.Close()
			}
			scancel()
		}
		if oldStop != nil {
			oldStop()
		}
	}()
	return true
}
func (t *tailcatServe) shutdown(ctx context.Context) {
	t.mu.Lock()
	srv, stop, reprobeCancel, retryCancel := t.srv, t.stop, t.reprobeCancel, t.retryCancel
	t.gen++
	t.srv, t.stop, t.handle, t.reprobeCancel, t.retryCancel, t.state, t.link, t.err = nil, nil, nil, nil, nil, "disabled", "", ""
	t.mu.Unlock()
	if retryCancel != nil {
		retryCancel()
	}
	if reprobeCancel != nil {
		reprobeCancel()
	}
	if srv != nil {
		if err := srv.Shutdown(ctx); err != nil {
			_ = srv.Close()
		}
	}
	if stop != nil {
		stop()
	}
}
func newAPIToken() (string, error) {
	b := make([]byte, 18)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
func (s *HTTPServer) tailcatStatus(reveal bool) map[string]any {
	t := &s.tailcat
	t.mu.Lock()
	state, link, errMsg := t.state, t.link, t.err
	t.mu.Unlock()
	state = cmp.Or(state, "disabled")
	tok, envRef := s.apiToken(), ""
	if s.hub != nil {
		envRef = config.RawAPITokenEnvRef(s.hub.Config().ConfigPath)
	}
	out := map[string]any{"state": state, "link": link, "error": errMsg, "hasToken": tok != "", "tokenEnvRef": envRef}
	if reveal && envRef == "" && tok != "" {
		out["apiToken"] = tok
	}
	return out
}
func (s *HTTPServer) handleTailcat(w http.ResponseWriter, r *http.Request) {
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	reveal := r.URL.Query().Get("reveal") == "1"
	writeJSON(w, http.StatusOK, s.tailcatStatus(reveal))
}
func (s *HTTPServer) handleSetTailcat(w http.ResponseWriter, r *http.Request) {
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	var req struct {
		Enabled    *bool  `json:"enabled"`
		APIToken   string `json:"apiToken"`
		ResetToken bool   `json:"resetToken"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	if req.APIToken = strings.TrimSpace(req.APIToken); req.APIToken != "" && config.ContainsEnvRef(req.APIToken) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "apiToken cannot contain ${VAR} environment references via API; edit config/bots.json or .env directly"})
		return
	}
	if (req.ResetToken || req.APIToken != "") && s.hub != nil {
		if envRef := config.RawAPITokenEnvRef(s.hub.Config().ConfigPath); envRef != "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("token is provided by environment variable %s; edit .env to change it", envRef)})
			return
		}
	}
	s.cfgMu.RLock()
	curEnabled, prevToken := s.cfg.TailcatEnabled(), s.cfg.APIToken
	s.cfgMu.RUnlock()
	enable := curEnabled
	if req.Enabled != nil {
		enable = *req.Enabled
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
	if err := config.UpdateRaw(s.hub.Config(), func(raw *config.HubConfig) error {
		if req.Enabled != nil {
			if enable {
				if raw.HTTP.Tailcat == nil {
					raw.HTTP.Tailcat = &config.TailcatConfig{}
				}
				raw.HTTP.Tailcat.Enabled = true
			} else if raw.HTTP.Tailcat != nil {
				raw.HTTP.Tailcat.Enabled = false
			}
		}
		if token != prevToken {
			raw.HTTP.APIToken = token
		}
		return nil
	}); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": fmt.Sprintf("save config: %v", err)})
		return
	}
	s.cfgMu.Lock()
	if req.Enabled != nil {
		if enable {
			if s.cfg.Tailcat == nil {
				s.cfg.Tailcat = &config.TailcatConfig{}
			}
			s.cfg.Tailcat.Enabled = true
		} else if s.cfg.Tailcat != nil {
			s.cfg.Tailcat.Enabled = false
		}
	}
	s.cfg.APIToken = token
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
	if req.Enabled != nil {
		if enable {
			if s.srv != nil {
				s.startTailcat(s.srv.Handler)
			}
		} else {
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			s.tailcat.shutdown(ctx)
		}
	}
	writeJSON(w, http.StatusOK, s.tailcatStatus(token != prevToken))
}
func (s *HTTPServer) handleTailcatQR(w http.ResponseWriter, r *http.Request) {
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	t := &s.tailcat
	t.mu.Lock()
	link := t.link
	t.mu.Unlock()
	if link == "" {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "tailcat not ready"})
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
