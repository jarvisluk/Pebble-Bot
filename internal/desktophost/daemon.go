package desktophost

import (
	"bot-hub/internal/channel"
	"bot-hub/internal/desktop"
	"bot-hub/internal/protocol"
	"bot-hub/internal/update"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

type DaemonOptions struct {
	Dir                   string
	ServeLocal            func(ctx context.Context, dir string) error
	ServeLocalWithRestart func(ctx context.Context, dir string, onRestart func(update.RestartRequest)) error
	Out                   io.Writer
	Stdin                 io.Reader
}
type sseClient struct {
	ch chan sseEvent
}
type sseEvent struct {
	name, data string
}
type controlServer struct {
	host        *Host
	secret      string
	secretBytes []byte
	mu          sync.RWMutex
	clients     map[*sseClient]struct{}
}

func newControlServer(host *Host, secret string) *controlServer {
	return &controlServer{host: host, secret: secret, secretBytes: []byte(secret), clients: make(map[*sseClient]struct{})}
}
func (s *controlServer) broadcast(name string, payload any) {
	s.mu.RLock()
	if len(s.clients) == 0 {
		s.mu.RUnlock()
		return
	}
	s.mu.RUnlock()
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	ev := sseEvent{name: name, data: string(raw)}
	s.mu.RLock()
	for c := range s.clients {
		select {
		case c.ch <- ev:
		default:
			select {
			case <-c.ch:
			default:
			}
			select {
			case c.ch <- ev:
			default:
			}
		}
	}
	s.mu.RUnlock()
}
func (s *controlServer) addClient() *sseClient {
	c := &sseClient{ch: make(chan sseEvent, 32)}
	s.mu.Lock()
	s.clients[c] = struct{}{}
	s.mu.Unlock()
	return c
}
func (s *controlServer) removeClient(c *sseClient) {
	s.mu.Lock()
	delete(s.clients, c)
	s.mu.Unlock()
}
func (s *controlServer) authorize(w http.ResponseWriter, r *http.Request) bool {
	if !isLoopbackHost(r.Host) {
		http.Error(w, `{"error":"forbidden host"}`, http.StatusForbidden)
		return false
	}
	got := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	if got == "" {
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
		return false
	}
	var tokStack [128]byte
	var gotBytes []byte
	if len(got) <= len(tokStack) {
		n := copy(tokStack[:], got)
		gotBytes = tokStack[:n]
	} else {
		gotBytes = []byte(got)
	}
	if subtle.ConstantTimeCompare(gotBytes, s.secretBytes) != 1 {
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
		return false
	}
	return true
}
func (s *controlServer) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/control/status", func(w http.ResponseWriter, r *http.Request) {
		if !s.authorize(w, r) {
			return
		}
		if r.Method != http.MethodGet {
			http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
			return
		}
		if s.host.Prefs().Mode == "local" {
			force := r.URL.Query().Get("refreshToken") == "1" || r.URL.Query().Get("force") == "1"
			s.host.RefreshLocalToken(force)
		}
		WriteJSON(w, s.host.Snapshot())
	})
	mux.HandleFunc("/control/events", func(w http.ResponseWriter, r *http.Request) {
		if !s.authorize(w, r) {
			return
		}
		if r.Method != http.MethodGet {
			http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
			return
		}
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, `{"error":"streaming unsupported"}`, http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		c := s.addClient()
		defer s.removeClient(c)
		if raw, err := json.Marshal(s.host.Snapshot()); err == nil {
			fmt.Fprintf(w, "event: status\ndata: %s\n\n", raw)
			flusher.Flush()
		}
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case ev := <-c.ch:
				_, _ = io.WriteString(w, "event: ")
				_, _ = io.WriteString(w, ev.name)
				_, _ = io.WriteString(w, "\ndata: ")
				_, _ = io.WriteString(w, ev.data)
				_, _ = io.WriteString(w, "\n\n")
				flusher.Flush()
			case <-ticker.C:
				fmt.Fprint(w, ": ping\n\n")
				flusher.Flush()
			}
		}
	})
	mux.HandleFunc("/control/start", func(w http.ResponseWriter, r *http.Request) {
		if !s.authorize(w, r) {
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Mode         string `json:"mode"`
			DeviceName   string `json:"deviceName"`
			PriorityTier string `json:"priorityTier"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			http.Error(w, `{"error":"bad request"}`, http.StatusBadRequest)
			return
		}
		mode := strings.ToLower(strings.TrimSpace(req.Mode))
		if mode = cmp.Or(mode, "local"); mode != "local" {
			writeControlJSON(w, http.StatusBadRequest, map[string]any{"error": "remote proxy mode has been removed; use /control/join to join an existing mesh as a peer", "code": "remote_mode_removed"})
			return
		}
		go s.host.StartCreateMesh(req.DeviceName, req.PriorityTier)
		WriteJSON(w, map[string]any{"ok": true})
	})
	mux.HandleFunc("/control/link-local-sibling", func(w http.ResponseWriter, r *http.Request) {
		if !s.authorize(w, r) {
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			DeviceName   string `json:"deviceName"`
			PriorityTier string `json:"priorityTier"`
		}
		if r.Body != nil {
			_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&req)
		}
		if err := s.host.StartLinkLocalSibling(req.DeviceName, req.PriorityTier); err != nil {
			writeControlJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
			return
		}
		WriteJSON(w, map[string]any{"ok": true})
	})
	mux.HandleFunc("/control/join", func(w http.ResponseWriter, r *http.Request) {
		if !s.authorize(w, r) {
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
			return
		}
		var req JoinMeshRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			http.Error(w, `{"error":"bad request"}`, http.StatusBadRequest)
			return
		}
		go s.host.StartJoinMesh(req)
		WriteJSON(w, map[string]any{"ok": true})
	})
	mux.HandleFunc("/control/lan-peers", func(w http.ResponseWriter, r *http.Request) {
		if !s.authorize(w, r) {
			return
		}
		if r.Method != http.MethodGet {
			http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
			return
		}
		timeout := 1500 * time.Millisecond
		if raw := strings.TrimSpace(r.URL.Query().Get("timeoutMs")); raw != "" {
			if ms, err := strconv.Atoi(raw); err == nil && ms >= 200 && ms <= 5000 {
				timeout = time.Duration(ms) * time.Millisecond
			}
		}
		WriteJSON(w, s.host.DiscoverLANPeers(r.Context(), timeout))
	})
	mux.HandleFunc("/control/lan-join/start", func(w http.ResponseWriter, r *http.Request) {
		if !s.authorize(w, r) {
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			TargetLink   string `json:"targetLink"`
			DeviceName   string `json:"deviceName"`
			PriorityTier string `json:"priorityTier"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&req); err != nil {
			writeControlJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
			return
		}
		pending, err := s.host.StartLANJoinRequest(r.Context(), req.TargetLink, req.DeviceName, req.PriorityTier)
		if err != nil {
			writeControlJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
			return
		}
		WriteJSON(w, pending)
	})
	mux.HandleFunc("/control/lan-join/cancel", func(w http.ResponseWriter, r *http.Request) {
		if !s.authorize(w, r) {
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
			return
		}
		s.host.CancelLANJoinRequest()
		WriteJSON(w, map[string]any{"ok": true})
	})
	mux.HandleFunc("/control/retry", func(w http.ResponseWriter, r *http.Request) {
		if !s.authorize(w, r) {
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
			return
		}
		p := s.host.Prefs()
		if strings.TrimSpace(p.Mode) == "" {
			writeControlJSON(w, http.StatusBadRequest, map[string]any{"error": "no mode configured"})
			return
		}
		go s.host.Start(p)
		WriteJSON(w, map[string]any{"ok": true})
	})
	mux.HandleFunc("/control/reset", func(w http.ResponseWriter, r *http.Request) {
		if !s.authorize(w, r) {
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
			return
		}
		go s.host.Reset()
		WriteJSON(w, map[string]any{"ok": true})
	})
	mux.HandleFunc("/control/permissions", func(w http.ResponseWriter, r *http.Request) {
		if !s.authorize(w, r) {
			return
		}
		if r.Method != http.MethodGet {
			writeControlJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
		defer cancel()
		resp, err := desktop.ListPermissions(ctx)
		if err != nil {
			writeControlJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		WriteJSON(w, resp)
	})
	mux.HandleFunc("/control/permissions/request", func(w http.ResponseWriter, r *http.Request) {
		if !s.authorize(w, r) {
			return
		}
		if r.Method != http.MethodPost {
			writeControlJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		var req struct {
			Permission   string `json:"permission"`
			OpenSettings bool   `json:"openSettings"`
			Reset        bool   `json:"reset"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil || strings.TrimSpace(req.Permission) == "" {
			writeControlJSON(w, http.StatusBadRequest, map[string]any{"error": "permission is required"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		res, err := desktop.RequestSystemPermissionWithOptions(ctx, desktop.PermissionRequestOptions{ID: req.Permission, OpenSettings: req.OpenSettings, Reset: req.Reset})
		if err != nil {
			writeControlJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		WriteJSON(w, res)
	})
	return mux
}
func writeControlJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func generateControlSecret() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
func RunDaemon(ctx context.Context, opts DaemonOptions) error {
	dir := opts.Dir
	if dir == "" {
		var err error
		if dir, err = DataDir(); err != nil {
			return err
		}
	}
	out := opts.Out
	zzIf(out == nil, func() { out = os.Stdout })
	stdin := opts.Stdin
	zzIf(stdin == nil, func() { stdin = os.Stdin })
	secret, err := generateControlSecret()
	if err != nil {
		return err
	}
	dctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var restartMu sync.Mutex
	var pendingRestart *update.RestartRequest
	var cs *controlServer
	triggerUpdateRestart := func(req update.RestartRequest) {
		restartMu.Lock()
		cp := req
		pendingRestart = &cp
		restartMu.Unlock()
		if cs != nil && req.Kind == update.InstallKindMacOSApp {
			cs.broadcast("update_restart", map[string]any{"version": req.NewVersion})
			time.Sleep(100 * time.Millisecond)
		}
		cancel()
	}
	serveLocal := opts.ServeLocal
	if opts.ServeLocalWithRestart != nil {
		serveLocal = func(sctx context.Context, dir string) error {
			return opts.ServeLocalWithRestart(sctx, dir, triggerUpdateRestart)
		}
	}
	host := New(dir, Hooks{
		ServeLocal: serveLocal, OnUpdateRestart: triggerUpdateRestart, OnChange: func(snap Snapshot) { zzIf(cs != nil, func() { cs.broadcast("status", snap) }) },
		OnOpenURL: func(raw string) {
			zzIf(cs != nil, func() { cs.broadcast("open_url", map[string]string{"url": raw}) })
		},
	})
	cs = newControlServer(host, secret)
	host.Load()
	channel.DesktopResetFunc = func() { go host.Reset() }
	channel.OnAPITokenChanged = func(tok string) { host.SetLocalToken(tok) }
	defer func() { channel.DesktopResetFunc, channel.OnAPITokenChanged = nil, nil }()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: cs.handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		_, _ = io.Copy(io.Discard, stdin)
		cancel()
	}()
	errCh := make(chan error, 1)
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()
	handshake := map[string]any{"url": "http://" + ln.Addr().String(), "token": secret, "dataDir": dir, "protocolVersion": protocol.CurrentProtocol, "capabilities": protocol.DaemonCapabilities(), "version": protocol.AppVersion}
	rawHS, _ := json.Marshal(handshake)
	if _, err := fmt.Fprintf(out, "%s\n", rawHS); err != nil {
		cancel()
	}
	go host.WarmupCaches()
	if p := host.Prefs(); p.Mode == "local" {
		go host.Start(p)
	} else if strings.TrimSpace(p.LegacyRemoteLink) != "" {
		go host.StartJoinMesh(JoinMeshRequest{Link: p.LegacyRemoteLink, Token: p.LegacyRemoteToken, DeviceName: p.DeviceName, PriorityTier: p.PriorityTier, LegacyMigrate: true})
	}
	select {
	case <-dctx.Done():
	case err := <-errCh:
		cancel()
		host.Halt()
		return err
	}
	sctx, scancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer scancel()
	_ = srv.Shutdown(sctx)
	host.Halt()
	restartMu.Lock()
	req := pendingRestart
	restartMu.Unlock()
	if req != nil && req.Exec != nil {
		if err := req.Exec(); err != nil {
			return fmt.Errorf("update restart failed: %w", err)
		}
	}
	return nil
}
