package desktophost

import (
	"bot-hub/internal/harness"
	"bot-hub/internal/memory"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/tunnel"
	"bot-hub/internal/update"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Prefs struct {
	Mode                    string               `json:"mode,omitempty"`
	Link                    string               `json:"link,omitempty"`
	RemoteToken             string               `json:"remoteToken,omitempty"`
	NodeID                  string               `json:"nodeId,omitempty"`
	NodeName                string               `json:"nodeName,omitempty"`
	LocalNodePriorityTier   string               `json:"localNodePriorityTier,omitempty"`
	LocalNodePriorityWeight int                  `json:"localNodePriorityWeight,omitempty"`
	AllowNode               bool                 `json:"allowNode,omitempty"`
	AutoUpdate              *bool                `json:"autoUpdate,omitempty"`
	NodePerms               []string             `json:"nodePerms"`
	NodeWorkspaces          []node.NodeWorkspace `json:"nodeWorkspaces,omitempty"`
	TailscaleBound          bool                 `json:"tailscaleBound,omitempty"`
	TailscaleControlURL     string               `json:"tailscaleControlUrl,omitempty"`
	FailoverActive          bool                 `json:"failoverActive,omitempty"`
}

type Snapshot struct {
	Mode                    string   `json:"mode"`
	Link                    string   `json:"link"`
	DataDir                 string   `json:"dataDir"`
	ActiveURL               string   `json:"activeUrl"`
	ActiveToken             string   `json:"activeToken"`
	Status                  string   `json:"status"`
	StatusState             string   `json:"statusState"`
	StatusError             string   `json:"statusError"`
	AllowNode               bool     `json:"allowNode"`
	NodeConnected           bool     `json:"nodeConnected"`
	NodeStatus              string   `json:"nodeStatus"`
	NodeError               string   `json:"nodeError"`
	NodeID                  string   `json:"nodeId"`
	NodeName                string   `json:"nodeName"`
	LocalNodePriorityTier   string   `json:"localNodePriorityTier,omitempty"`
	LocalNodePriorityWeight int      `json:"localNodePriorityWeight,omitempty"`
	HostID                  string   `json:"hostId,omitempty"`
	NodePerms               []string `json:"nodePerms"`
	CanFailover             bool     `json:"canFailover"`
	CanFailback             bool     `json:"canFailback"`
	FailoverActive          bool     `json:"failoverActive"`
	TailscaleBound          bool     `json:"tailscaleBound"`
	TailscaleControlURL     string   `json:"tailscaleControlUrl"`
	DaemonProtocol          int      `json:"daemonProtocol,omitempty"`
}

type RemoteTarget struct {
	Kind    string
	Link    string
	Token   string
	Addr    string
	BaseURL string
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
	dir   string
	hooks Hooks

	opMu              sync.Mutex
	startCancelMu     sync.Mutex
	activeStartCancel context.CancelFunc
	tsMu              sync.Mutex
	saveMu            sync.Mutex

	mu          sync.Mutex
	prefs       Prefs
	activeURL   string
	activeToken string
	status      string
	statusState string
	statusError string
	stop        func()
	nodeAgent   *node.Agent
	localEmbed  *memory.LocalLlamaManager
	tsNode      tailscaleNodeHandle

	newTailscaleNodeFn func(tunnel.TailscaleOptions) tailscaleNodeHandle
}

func New(dir string, hooks Hooks) *Host {
	return &Host{dir: dir, hooks: hooks}
}

func (h *Host) Dir() string {
	return h.dir
}

func (h *Host) Prefs() Prefs {
	h.mu.Lock()
	defer h.mu.Unlock()
	cp := h.prefs
	cp.NodePerms = append([]string(nil), h.prefs.NodePerms...)
	return cp
}

func (h *Host) Snapshot() Snapshot {
	h.mu.Lock()
	p := h.prefs
	perms := append([]string(nil), h.prefs.NodePerms...)
	activeURL := h.activeURL
	activeToken := h.activeToken
	status := h.status
	statusState := h.statusState
	statusError := h.statusError
	agent := h.nodeAgent
	h.mu.Unlock()

	nodeConnected := false
	nodeStatus := "disabled"
	nodeError := ""
	prioTier := protocol.EffectivePriorityTier(p.LocalNodePriorityTier)
	prioWeight := protocol.EffectivePriorityWeight(prioTier, p.LocalNodePriorityWeight)
	if agent != nil {
		st := agent.Status()
		nodeConnected = st.Connected
		nodeStatus = st.Status
		nodeError = st.Error
		if st.NodeID != "" {
			p.NodeID = st.NodeID
		}
		if st.Name != "" {
			p.NodeName = st.Name
		}
		if st.PriorityTier != "" {
			prioTier = protocol.EffectivePriorityTier(st.PriorityTier)
			prioWeight = protocol.EffectivePriorityWeight(prioTier, st.PriorityWeight)
		}
		if st.Permissions != nil {
			perms = append([]string(nil), st.Permissions...)
		}
	} else if p.AllowNode {
		nodeStatus = "idle"
	}

	linkTrimmed := strings.TrimSpace(p.Link)
	failoverActive := p.Mode == "local" && p.FailoverActive && linkTrimmed != ""
	return Snapshot{
		Mode:                    p.Mode,
		Link:                    p.Link,
		DataDir:                 h.dir,
		ActiveURL:               activeURL,
		ActiveToken:             activeToken,
		Status:                  status,
		StatusState:             statusState,
		StatusError:             statusError,
		AllowNode:               p.AllowNode,
		NodeConnected:           nodeConnected,
		NodeStatus:              nodeStatus,
		NodeError:               nodeError,
		NodeID:                  p.NodeID,
		NodeName:                p.NodeName,
		LocalNodePriorityTier:   prioTier,
		LocalNodePriorityWeight: prioWeight,
		HostID:                  readLocalHostID(h.dir),
		NodePerms:               perms,
		CanFailover:             p.Mode == "remote" && linkTrimmed != "",
		CanFailback:             failoverActive,
		FailoverActive:          failoverActive,
		TailscaleBound:          p.TailscaleBound,
		TailscaleControlURL:     p.TailscaleControlURL,
		DaemonProtocol:          protocol.CurrentProtocol,
	}
}

func (h *Host) notify() {
	if h.hooks.OnChange != nil {
		h.hooks.OnChange(h.Snapshot())
	}
}

func (h *Host) Load() {
	h.mu.Lock()
	if raw, err := os.ReadFile(filepath.Join(h.dir, "desktop.json")); err == nil {
		_ = json.Unmarshal(raw, &h.prefs)
	}
	defID, defName := node.DefaultIdentity()
	if strings.TrimSpace(h.prefs.NodeID) == "" {
		h.prefs.NodeID = defID
	}
	if strings.TrimSpace(h.prefs.NodeName) == "" {
		h.prefs.NodeName = defName
	}
	if h.prefs.NodePerms == nil {
		h.prefs.NodePerms = []string{node.PermFiles, node.PermExec, node.PermDesktop}
	} else {
		h.prefs.NodePerms = node.ValidPerms(h.prefs.NodePerms)
	}
	if strings.TrimSpace(h.prefs.LocalNodePriorityTier) != "" {
		h.prefs.LocalNodePriorityTier = protocol.EffectivePriorityTier(h.prefs.LocalNodePriorityTier)
	}
	if protocol.ValidatePriorityWeight(h.prefs.LocalNodePriorityWeight) != nil {
		h.prefs.LocalNodePriorityWeight = 0
	}
	h.mu.Unlock()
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
	tmpPath := tmp.Name()
	committed := false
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
	for _, id := range []string{"opencode", "codebuddy", "qoder", "codex", "claude", "grok", "trae", "pi", "dsh", "agy"} {
		if ok, _ := harness.DetectHarness(id); ok {
			k := id
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, _ = harness.DetectHarnessAuthCached(wctx, k)
			}()
		}
	}
	wg.Wait()
}

func (h *Host) SetLocalToken(tok string) {
	tok = strings.TrimSpace(tok)
	h.mu.Lock()
	changed := h.prefs.Mode == "local" && h.activeToken != tok
	if changed {
		h.activeToken = tok
	}
	h.mu.Unlock()
	if changed {
		h.notify()
	}
}

type LocalNodePatch struct {
	Enabled        *bool
	Name           *string
	Permissions    []string
	PriorityTier   *string
	PriorityWeight *int
}

func (h *Host) SetLocalNode(enabled *bool, name *string, perms []string) map[string]any {
	resp, _ := h.SetLocalNodePatch(LocalNodePatch{
		Enabled:     enabled,
		Name:        name,
		Permissions: perms,
	})
	return resp
}

func (h *Host) SetLocalNodePatch(patch LocalNodePatch) (map[string]any, error) {
	var normTier string
	if patch.PriorityTier != nil {
		var err error
		normTier, err = protocol.NormalizePriorityTier(*patch.PriorityTier)
		if err != nil {
			return nil, err
		}
		if normTier == "" {
			normTier = protocol.PeerPriorityStandard
		}
	}
	if patch.PriorityWeight != nil {
		if err := protocol.ValidatePriorityWeight(*patch.PriorityWeight); err != nil {
			return nil, err
		}
	}

	h.mu.Lock()
	configChanged := false
	if patch.Enabled != nil {
		h.prefs.AllowNode = *patch.Enabled
		configChanged = true
	}
	if patch.Name != nil {
		if n := strings.TrimSpace(*patch.Name); n != "" {
			h.prefs.NodeName = n
			configChanged = true
		}
	}
	if patch.Permissions != nil {
		h.prefs.NodePerms = node.ValidPerms(patch.Permissions)
		configChanged = true
	}
	priorityChanged := false
	if patch.PriorityTier != nil {
		h.prefs.LocalNodePriorityTier = normTier
		if patch.PriorityWeight == nil {
			h.prefs.LocalNodePriorityWeight = 0
		}
		priorityChanged = true
	}
	if patch.PriorityWeight != nil {
		h.prefs.LocalNodePriorityWeight = *patch.PriorityWeight
		priorityChanged = true
	}
	if protocol.EffectivePriorityTier(h.prefs.LocalNodePriorityTier) == protocol.PeerPriorityClientOnly {
		h.prefs.LocalNodePriorityWeight = 0
	}

	allow := h.prefs.AllowNode
	nodeID := h.prefs.NodeID
	nodeName := h.prefs.NodeName
	curPerms := append([]string(nil), h.prefs.NodePerms...)
	effTier := protocol.EffectivePriorityTier(h.prefs.LocalNodePriorityTier)
	effWeight := protocol.EffectivePriorityWeight(effTier, h.prefs.LocalNodePriorityWeight)
	agent := h.nodeAgent
	h.mu.Unlock()

	h.Save()
	defer h.notify()
	if agent != nil {
		if priorityChanged {
			agent.SetPriority(effTier, effWeight)
		}
		if configChanged || !priorityChanged {
			agent.Configure(allow, nodeName, curPerms)
		}
		st := agent.Status()
		stTier := protocol.EffectivePriorityTier(st.PriorityTier)
		stWeight := protocol.EffectivePriorityWeight(stTier, st.PriorityWeight)
		return map[string]any{
			"available":               true,
			"enabled":                 st.Enabled,
			"connected":               st.Connected,
			"status":                  st.Status,
			"error":                   st.Error,
			"nodeId":                  st.NodeID,
			"name":                    st.Name,
			"permissions":             st.Permissions,
			"priorityTier":            stTier,
			"priorityWeight":          stWeight,
			"localNodePriorityTier":   stTier,
			"localNodePriorityWeight": stWeight,
		}, nil
	}
	return map[string]any{
		"available":               false,
		"enabled":                 allow,
		"nodeId":                  nodeID,
		"name":                    nodeName,
		"permissions":             curPerms,
		"priorityTier":            effTier,
		"priorityWeight":          effWeight,
		"localNodePriorityTier":   effTier,
		"localNodePriorityWeight": effWeight,
	}, nil
}

func isLoopbackHost(hostport string) bool {
	host := strings.TrimSpace(hostport)
	if host == "" {
		return false
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(strings.ToLower(host), "[]")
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

func (h *Host) preemptActiveStart() {
	h.startCancelMu.Lock()
	cancel := h.activeStartCancel
	h.startCancelMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (h *Host) setActiveStartCancel(cancel context.CancelFunc) {
	h.startCancelMu.Lock()
	h.activeStartCancel = cancel
	h.startCancelMu.Unlock()
}

func (h *Host) ensureLocalEmbed() *memory.LocalLlamaManager {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.localEmbed == nil && strings.TrimSpace(h.dir) != "" {
		h.localEmbed = memory.NewLocalLlamaManager(filepath.Join(h.dir, "state", "local-embed"))
	}
	return h.localEmbed
}

func (h *Host) haltLocked() {
	h.mu.Lock()
	stop := h.stop
	h.stop = nil
	embedMgr := h.localEmbed
	h.localEmbed = nil
	h.activeURL = ""
	h.activeToken = ""
	h.mu.Unlock()
	if stop != nil {
		stop()
	}
	if embedMgr != nil {
		embedMgr.Close()
	}
}

func (h *Host) Halt() {
	h.preemptActiveStart()
	h.opMu.Lock()
	h.haltLocked()
	h.opMu.Unlock()
	h.notify()
}

func (h *Host) Reset() {
	h.preemptActiveStart()
	h.opMu.Lock()
	h.haltLocked()
	h.mu.Lock()
	h.prefs.Mode = ""
	h.prefs.FailoverActive = false
	h.activeURL = ""
	h.activeToken = ""
	h.status = ""
	h.statusState = ""
	h.statusError = ""
	h.mu.Unlock()
	h.Save()
	h.opMu.Unlock()
	h.notify()
	if h.hooks.OnReset != nil {
		h.hooks.OnReset()
	}
}

func (h *Host) StayLocal() {
	h.opMu.Lock()
	h.mu.Lock()
	changed := h.prefs.FailoverActive
	h.prefs.FailoverActive = false
	h.mu.Unlock()
	if changed {
		h.Save()
	}
	h.opMu.Unlock()
	if changed {
		h.notify()
	}
}

func (h *Host) setStatus(s string) {
	h.mu.Lock()
	h.status = s
	h.statusState = ""
	h.statusError = ""
	h.mu.Unlock()
	h.notify()
}

func (h *Host) setStatusState(state, errMsg string) {
	h.mu.Lock()
	h.status = ""
	h.statusState = state
	h.statusError = errMsg
	h.mu.Unlock()
	h.notify()
}

func (h *Host) currentNodeID() string {
	h.mu.Lock()
	nid := strings.TrimSpace(h.prefs.NodeID)
	agent := h.nodeAgent
	h.mu.Unlock()
	if agent != nil {
		if st := strings.TrimSpace(agent.Status().NodeID); st != "" {
			return st
		}
	}
	return nid
}

func readLocalHostID(dir string) string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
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
