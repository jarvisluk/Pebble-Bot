package desktophost

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/memory"
	"bot-hub/internal/protocol"
	"bot-hub/internal/tunnel"
	"bot-hub/internal/update"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jarvisluk/pebble-kit/compat"
	"github.com/jarvisluk/pebble-kit/mesh"
)

type Prefs struct {
	Mode              string `json:"mode,omitempty"`
	Link              string `json:"link,omitempty"`
	RemoteToken       string `json:"remoteToken,omitempty"`
	LegacyRemoteLink  string `json:"legacyRemoteLink,omitempty"`
	LegacyRemoteToken string `json:"legacyRemoteToken,omitempty"`
	DeviceName        string `json:"deviceName,omitempty"`
	PriorityTier      string `json:"priorityTier,omitempty"`
	AutoUpdate        *bool  `json:"autoUpdate,omitempty"`
}
type Snapshot struct {
	Mode               string                 `json:"mode"`
	DataDir            string                 `json:"dataDir"`
	ActiveURL          string                 `json:"activeUrl"`
	ActiveToken        string                 `json:"activeToken"`
	Status             string                 `json:"status"`
	StatusState        string                 `json:"statusState"`
	StatusError        string                 `json:"statusError"`
	HostID             string                 `json:"hostId,omitempty"`
	DeviceName         string                 `json:"deviceName,omitempty"`
	PriorityTier       string                 `json:"priorityTier,omitempty"`
	LegacyRemoteLink   string                 `json:"legacyRemoteLink,omitempty"`
	PendingLANJoin     *tunnel.LANJoinPending `json:"pendingLanJoin,omitempty"`
	LocalSiblingMesh   *LocalSiblingMesh      `json:"localSiblingMesh,omitempty"`
	DaemonProtocol     int                    `json:"daemonProtocol,omitempty"`
	JoinCompat         *compat.Report         `json:"joinCompat,omitempty"`
	InitialSyncWarning string                 `json:"initialSyncWarning,omitempty"`
}
type Hooks struct {
	ServeLocal      func(ctx context.Context, dir string) error
	OnChange        func(Snapshot)
	OnModeURL       func(url string)
	OnReset         func()
	OnOpenURL       func(url string)
	OnUpdateRestart func(update.RestartRequest)
}
type Host struct {
	dir                                                      string
	hooks                                                    Hooks
	opMu, startCancelMu                                      sync.Mutex
	activeStartCancel                                        context.CancelFunc
	lanJoinMu                                                sync.Mutex
	lanJoinCancel                                            context.CancelFunc
	lanJoinPending                                           *tunnel.LANJoinPending
	saveMu, mu                                               sync.Mutex
	hostIDMu                                                 sync.RWMutex
	hostIDPath                                               string
	cachedHostID                                             string
	cachedHostIDMod                                          time.Time
	cachedHostIDSize                                         int64
	cachedHostIDValid                                        bool
	prefs                                                    Prefs
	activeURL, activeToken, status, statusState, statusError string
	joinCompat                                               *compat.Report
	initialSyncWarning                                       string
	localSessionGen                                          uint64
	stop                                                     func()
	localEmbed                                               *memory.LocalLlamaManager
	browseLANFn                                              func(ctx context.Context, timeout time.Duration, excludePeerID string) ([]mesh.LANDiscoveredPeer, error)
	joinInviteFn                                             func(ctx context.Context, rawLink string, opts tunnel.MeshJoinClientOptions) (tunnel.MeshBootstrapResult, error)
	reqLANJoinFn                                             func(ctx context.Context, targetLink string, opts tunnel.MeshJoinClientOptions) (tunnel.LANJoinPending, error)
	pollLANJoinFn                                            func(ctx context.Context, pending tunnel.LANJoinPending, id *mesh.Identity) (tunnel.LANJoinPollResult, error)
}

var (
	cachedOSHostnameOnce sync.Once
	cachedOSHostnameVal  string
)

func cachedOSHostname() string {
	cachedOSHostnameOnce.Do(func() {
		if hn, err := os.Hostname(); err == nil {
			cachedOSHostnameVal = strings.TrimSpace(hn)
		}
	})
	return cachedOSHostnameVal
}

func New(dir string, hooks Hooks) *Host {
	trimmed := strings.TrimSpace(dir)
	var idPath string
	if trimmed != "" {
		idPath = filepath.Join(trimmed, "state", "cluster-identity.json")
	}
	return &Host{dir: dir, hostIDPath: idPath, hooks: hooks}
}
func (h *Host) Dir() string { return h.dir }
func (h *Host) Prefs() Prefs {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.prefs
}
func (h *Host) localHostID() string {
	if h == nil {
		return ""
	}
	path := h.hostIDPath
	if path == "" {
		trimmed := strings.TrimSpace(h.dir)
		if trimmed == "" {
			return ""
		}
		path = filepath.Join(trimmed, "state", "cluster-identity.json")
	}
	info, err := os.Stat(path)
	if err != nil {
		h.hostIDMu.RLock()
		valid := h.cachedHostIDValid
		h.hostIDMu.RUnlock()
		if valid {
			h.hostIDMu.Lock()
			h.cachedHostID = ""
			h.cachedHostIDValid = false
			h.hostIDMu.Unlock()
		}
		return ""
	}
	h.hostIDMu.RLock()
	if h.cachedHostIDValid && info.ModTime().Equal(h.cachedHostIDMod) && info.Size() == h.cachedHostIDSize {
		id := h.cachedHostID
		h.hostIDMu.RUnlock()
		return id
	}
	h.hostIDMu.RUnlock()

	id := readLocalHostID(h.dir)
	h.hostIDMu.Lock()
	h.cachedHostID = id
	h.cachedHostIDMod = info.ModTime()
	h.cachedHostIDSize = info.Size()
	h.cachedHostIDValid = true
	h.hostIDMu.Unlock()
	return id
}
func (h *Host) Snapshot() Snapshot {
	h.mu.Lock()
	p, activeURL, activeToken, status, statusState, statusError := h.prefs, h.activeURL, h.activeToken, h.status, h.statusState, h.statusError
	var joinCompatCopy *compat.Report
	if h.joinCompat != nil {
		cp := *h.joinCompat
		joinCompatCopy = &cp
	}
	initialSyncWarn := h.initialSyncWarning
	h.mu.Unlock()
	h.lanJoinMu.Lock()
	var pendingCopy *tunnel.LANJoinPending
	if h.lanJoinPending != nil {
		cp := *h.lanJoinPending
		cp.Nonce = ""
		pendingCopy = &cp
	}
	h.lanJoinMu.Unlock()
	devName := strings.TrimSpace(p.DeviceName)
	zzIf(devName == "", func() { devName = cachedOSHostname() })
	var localSibling *LocalSiblingMesh
	if strings.TrimSpace(p.Mode) == "" {
		localSibling = DetectLocalSiblingMesh("", h.dir)
	}
	return Snapshot{Mode: p.Mode, DataDir: h.dir, ActiveURL: activeURL, ActiveToken: activeToken, Status: status, StatusState: statusState, StatusError: statusError, HostID: h.localHostID(), DeviceName: devName, PriorityTier: protocol.EffectivePriorityTier(p.PriorityTier), LegacyRemoteLink: strings.TrimSpace(p.LegacyRemoteLink), PendingLANJoin: pendingCopy, LocalSiblingMesh: localSibling, DaemonProtocol: protocol.CurrentProtocol, JoinCompat: joinCompatCopy, InitialSyncWarning: initialSyncWarn}
}
func (h *Host) notify() { zzIf(h.hooks.OnChange != nil, func() { h.hooks.OnChange(h.Snapshot()) }) }
func (h *Host) Load() {
	h.mu.Lock()
	if raw, err := os.ReadFile(filepath.Join(h.dir, "desktop.json")); err == nil {
		_ = json.Unmarshal(raw, &h.prefs)
	}
	migrated := false
	if strings.EqualFold(strings.TrimSpace(h.prefs.Mode), "remote") {
		if strings.TrimSpace(h.prefs.LegacyRemoteLink) == "" && strings.TrimSpace(h.prefs.Link) != "" {
			h.prefs.LegacyRemoteLink = strings.TrimSpace(h.prefs.Link)
			h.prefs.LegacyRemoteToken = strings.TrimSpace(h.prefs.RemoteToken)
		}
		h.prefs.Mode, h.prefs.Link, h.prefs.RemoteToken, migrated = "", "", "", true
	}
	if strings.TrimSpace(h.prefs.DeviceName) == "" {
		if hn, err := os.Hostname(); err == nil {
			h.prefs.DeviceName = strings.TrimSpace(hn)
		}
	}
	h.mu.Unlock()
	zzIf(migrated, func() { h.Save() })
}
func (h *Host) Save() {
	h.saveMu.Lock()
	defer h.saveMu.Unlock()
	h.mu.Lock()
	raw, err := json.MarshalIndent(h.prefs, "", "  ")
	h.mu.Unlock()
	if err != nil {
		return
	}
	raw = append(raw, '\n')
	if err := os.MkdirAll(h.dir, 0o755); err != nil {
		return
	}
	tmp, err := os.CreateTemp(h.dir, ".desktop-*.json.tmp")
	if err != nil {
		return
	}
	tmpPath, committed := tmp.Name(), false
	defer func() {
		if !committed {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return
	}
	if _, err := tmp.Write(raw); err != nil {
		return
	}
	if err := tmp.Sync(); err != nil {
		return
	}
	if err := tmp.Close(); err != nil {
		return
	}
	if err := os.Rename(tmpPath, filepath.Join(h.dir, "desktop.json")); err != nil {
		return
	}
	committed = true
}
func (h *Host) WarmupCaches() {
	wctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for _, id := range []string{"opencode", "codebuddy", "qoder", "codex", "claude", "grok", "trae", "pi", "dsh", "agy", "copilot", "kimi", "qwen", "minimax"} {
		k := id
		wg.Add(1)
		go func() {
			defer wg.Done()
			if ok, _ := harness.DetectHarnessCached(k); ok {
				_, _ = harness.DetectHarnessAuthCached(wctx, k)
			}
		}()
	}
	wg.Wait()
}
func (h *Host) SetLocalToken(tok string) {
	tok = strings.TrimSpace(tok)
	h.mu.Lock()
	changed := h.prefs.Mode == "local" && h.activeToken != tok
	zzIf(changed, func() { h.activeToken = tok })
	h.mu.Unlock()
	zzIf(changed, func() { h.notify() })
}

// RefreshLocalToken re-reads http.apiToken from config/bots.json in local mode
// (covering out-of-process token rotations when reusing an external Pebble
// service or manual config edits). If the token changed, it updates activeToken
// and broadcasts a snapshot update.
func (h *Host) RefreshLocalToken(force bool) string {
	if h == nil {
		return ""
	}
	h.mu.Lock()
	isLocal := h.prefs.Mode == "local"
	cur := h.activeToken
	h.mu.Unlock()
	if !isLocal {
		return cur
	}
	cfgPath := filepath.Join(h.dir, "config", "bots.json")
	if tok, ok := config.ReadAPITokenChecked(cfgPath, force); ok {
		h.SetLocalToken(tok)
	}
	h.mu.Lock()
	cur = h.activeToken
	h.mu.Unlock()
	return cur
}
func isLoopbackHost(hostport string) bool {
	host := strings.TrimSpace(hostport)
	if host == "" {
		return false
	}
	if host[0] == '[' {
		end := strings.IndexByte(host, ']')
		if end < 0 {
			return false
		}
		// Must be either "[::1]" or "[::1]:port".
		if end+1 < len(host) && host[end+1] != ':' {
			return false
		}
		return host[1:end] == "::1"
	}
	if colon := strings.LastIndexByte(host, ':'); colon >= 0 {
		// If there is another ':', it's a bare IPv6 literal (e.g. "::1").
		if strings.IndexByte(host[:colon], ':') >= 0 {
			return host == "::1"
		}
		host = host[:colon]
	}
	if host == "127.0.0.1" || host == "localhost" {
		return true
	}
	return len(host) == len("localhost") && strings.EqualFold(host, "localhost")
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
func (h *Host) preemptActiveStart() {
	h.startCancelMu.Lock()
	cancel := h.activeStartCancel
	h.startCancelMu.Unlock()
	zzIf(cancel != nil, func() { cancel() })
}
func (h *Host) setActiveStartCancel(cancel context.CancelFunc) {
	h.startCancelMu.Lock()
	h.activeStartCancel = cancel
	h.startCancelMu.Unlock()
}
func (h *Host) haltLocked() {
	h.mu.Lock()
	stop := h.stop
	h.stop = nil
	embedMgr := h.localEmbed
	h.localEmbed, h.activeURL, h.activeToken = nil, "", ""
	h.mu.Unlock()
	zzIf(stop != nil, func() { stop() })
	zzIf(embedMgr != nil, func() { embedMgr.Close() })
}
func (h *Host) Halt() {
	h.CancelLANJoinRequest()
	h.preemptActiveStart()
	h.opMu.Lock()
	h.haltLocked()
	h.opMu.Unlock()
	h.notify()
}
func (h *Host) Reset() {
	h.CancelLANJoinRequest()
	h.preemptActiveStart()
	h.opMu.Lock()
	h.haltLocked()
	h.mu.Lock()
	h.prefs.Mode, h.activeURL, h.activeToken, h.status, h.statusState, h.statusError = "", "", "", "", "", ""
	h.mu.Unlock()
	h.Save()
	h.opMu.Unlock()
	h.notify()
	zzIf(h.hooks.OnReset != nil, func() { h.hooks.OnReset() })
}
func (h *Host) setStatus(s string) {
	h.mu.Lock()
	h.status, h.statusState, h.statusError = s, "", ""
	h.mu.Unlock()
	h.notify()
}
func (h *Host) setStatusState(state, errMsg string) {
	h.mu.Lock()
	h.status, h.statusState, h.statusError = "", state, errMsg
	h.mu.Unlock()
	h.notify()
}
func readLocalHostID(dir string) string {
	if dir = strings.TrimSpace(dir); dir == "" {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(dir, "state", "cluster-identity.json"))
	if err != nil {
		return ""
	}
	var payload struct {
		HostID string `json:"hostId"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		return ""
	}
	return strings.TrimSpace(payload.HostID)
}
func WriteJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
