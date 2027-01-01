package channel

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/hub"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	localHostNameCacheTTL    = 30 * time.Second
	localDeskStatusCacheTTL  = 2500 * time.Millisecond
	localDeskStatusErrorTTL  = 1 * time.Second
	localDeskStatusTimeout   = 500 * time.Millisecond
)

type localDeskStatusSnapshot struct {
	eng           *desktop.Engine
	status        *desktop.HostStatus
	expiresAtNano int64
}

type localDeskStatusCacheState struct {
	mu      sync.Mutex
	snap    *localDeskStatusSnapshot
	sf      singleflightGroup[*desktop.Engine, *desktop.HostStatus]
	probeFn func(context.Context) (*desktop.HostStatus, error)
	nowFn   func() time.Time
}

func (s *HTTPServer) cachedLocalDeskStatus(ctx context.Context, eng *desktop.Engine) *desktop.HostStatus {
	nowFn := time.Now
	s.localDeskStatus.mu.Lock()
	if s.localDeskStatus.nowFn != nil {
		nowFn = s.localDeskStatus.nowFn
	}
	probeFn := s.localDeskStatus.probeFn
	now := nowFn()
	if snap := s.localDeskStatus.snap; snap != nil && snap.eng == eng && now.UnixNano() < snap.expiresAtNano {
		st := snap.status
		s.localDeskStatus.mu.Unlock()
		return st
	}
	s.localDeskStatus.mu.Unlock()

	val, _, _ := s.localDeskStatus.sf.Do(ctx, eng, func() (*desktop.HostStatus, error) {
		s.localDeskStatus.mu.Lock()
		now := nowFn()
		if snap := s.localDeskStatus.snap; snap != nil && snap.eng == eng && now.UnixNano() < snap.expiresAtNano {
			st := snap.status
			s.localDeskStatus.mu.Unlock()
			return st, nil
		}
		var prev *desktop.HostStatus
		if snap := s.localDeskStatus.snap; snap != nil && snap.eng == eng {
			prev = snap.status
		}
		s.localDeskStatus.mu.Unlock()

		stCtx, stCancel := context.WithTimeout(context.WithoutCancel(ctx), localDeskStatusTimeout)
		var (
			st  *desktop.HostStatus
			err error
		)
		if probeFn != nil {
			st, err = probeFn(stCtx)
		} else if eng != nil {
			st, err = eng.Status(stCtx)
		}
		stCancel()

		var stored *desktop.HostStatus
		ttl := localDeskStatusCacheTTL
		if err != nil {
			ttl = localDeskStatusErrorTTL
			if st != nil {
				copied := *st
				stored = &copied
			} else {
				stored = prev
			}
		} else if st != nil {
			copied := *st
			stored = &copied
		}

		s.localDeskStatus.mu.Lock()
		s.localDeskStatus.snap = &localDeskStatusSnapshot{
			eng:           eng,
			status:        stored,
			expiresAtNano: nowFn().Add(ttl).UnixNano(),
		}
		s.localDeskStatus.mu.Unlock()
		return stored, err
	})
	return val
}

var localHostNameMu sync.Mutex
var localHostNameCached string
var localHostNameExpires time.Time

func hasLocalFFmpeg() bool {
	_, err := exec.LookPath("ffmpeg")
	return err == nil
}

func localDesktopVideoCaps(goos string, hasFFmpeg func() bool) []string {
	if goos == "darwin" || (hasFFmpeg != nil && hasFFmpeg()) {
		return []string{"ws_h264", "ws_hevc", "grid_thumb"}
	}
	return []string{"grid_thumb"}
}

func cachedOSHostName() string {
	now := time.Now()
	localHostNameMu.Lock()
	if now.Before(localHostNameExpires) {
		val := localHostNameCached
		localHostNameMu.Unlock()
		return val
	}
	localHostNameMu.Unlock()
	hn, err := os.Hostname()
	trimmed := ""
	if err == nil {
		trimmed = strings.TrimSpace(hn)
	}
	localHostNameMu.Lock()
	localHostNameCached = trimmed
	localHostNameExpires = time.Now().Add(localHostNameCacheTTL)
	localHostNameMu.Unlock()
	return trimmed
}
func (s *HTTPServer) desktopCoord() *desktop.Coordinator {
	if s.hub != nil && s.hub.Desktop() != nil {
		return s.hub.Desktop()
	}
	s.deskCoordOnce.Do(func() { s.fallbackDesk = desktop.NewCoordinator(nil, nil) })
	return s.fallbackDesk
}

// desktopSessionCoord returns the shared host-side SessionCoordinator for a
// local desktop slot so multiple concurrent viewers share a single capture/encode
// stream and enforce the single-active-controller + takeover policy.
func (s *HTTPServer) desktopSessionCoord(slot string) *desktop.SessionCoordinator {
	key := strings.TrimSpace(slot)
	if key == "" {
		key = "main"
	}
	s.desktopSessionCoordsMu.Lock()
	defer s.desktopSessionCoordsMu.Unlock()
	if s.desktopSessionCoords == nil {
		s.desktopSessionCoords = make(map[string]*desktop.SessionCoordinator)
	}
	if existing, ok := s.desktopSessionCoords[key]; ok && existing != nil {
		return existing
	}
	sc := desktop.NewSessionCoordinator(nil, nil)
	s.desktopSessionCoords[key] = sc
	return sc
}
func (s *HTTPServer) peekLocalDeskPool() *desktop.EnginePool {
	if s.hub != nil {
		if pool := s.hub.PeekLocalDesktopPool(); pool != nil {
			return pool
		}
	}
	s.fallbackEngineMu.Lock()
	defer s.fallbackEngineMu.Unlock()
	return s.fallbackEngine
}
func (s *HTTPServer) localDeskStatusEngine() *desktop.Engine {
	if s.hub != nil {
		if eng := s.hub.LocalDesktopStatusEngine(); eng != nil {
			return eng
		}
	}
	s.fallbackEngineMu.Lock()
	defer s.fallbackEngineMu.Unlock()
	if s.fallbackEngine != nil {
		return s.fallbackEngine.Default()
	}
	if s.fallbackStatusEngine == nil {
		s.fallbackStatusEngine = desktop.NewEngine()
	}
	return s.fallbackStatusEngine
}
func (s *HTTPServer) localDeskEngineForRead(slot string) (*desktop.Engine, error) {
	if strings.TrimSpace(slot) == "" {
		if eng := s.localDeskStatusEngine(); eng != nil {
			return eng, nil
		}
	}
	return s.localDeskPool().ForSlot(slot)
}
func (s *HTTPServer) localDeskPool() *desktop.EnginePool {
	if s.hub != nil && s.hub.LocalDesktopPool() != nil {
		return s.hub.LocalDesktopPool()
	}
	s.deskPoolOnce.Do(func() {
		s.fallbackEngineMu.Lock()
		if s.fallbackEngine == nil {
			s.fallbackEngine = desktop.NewEnginePool(desktop.VirtualConfig{})
		}
		s.fallbackEngineMu.Unlock()
	})
	s.fallbackEngineMu.Lock()
	defer s.fallbackEngineMu.Unlock()
	return s.fallbackEngine
}
func (s *HTTPServer) localDesk() *desktop.Engine { return s.localDeskPool().Default() }
func (s *HTTPServer) resolveDesktopTarget(r *http.Request, bodyTarget string) string {
	t := strings.TrimSpace(bodyTarget)
	if t == "" {
		t = strings.TrimSpace(r.URL.Query().Get("target"))
	}
	return desktop.NormalizeTarget(t)
}
func desktopClientIDFromRequest(r *http.Request, bodyClientID string) string {
	if id := strings.TrimSpace(bodyClientID); id != "" {
		return id
	}
	if r == nil {
		return ""
	}
	if id := strings.TrimSpace(r.Header.Get("X-Pebble-Client-Id")); id != "" {
		return id
	}
	return strings.TrimSpace(r.URL.Query().Get("clientId"))
}
func (s *HTTPServer) normalizeCoordTarget(target string) string {
	spec := desktop.ParseTarget(target)
	if selfID := s.selfHostID(); spec.IsLocalFor(selfID) || (spec.Kind == desktop.TargetKindNode && selfID != "" && spec.NodeID == selfID) {
		if spec.IsVirtualSlot() {
			return "virtual:" + spec.VirtualSlot
		}
		return "local"
	}
	if spec.Kind == desktop.TargetKindNode && spec.NodeID != "" {
		for _, peer := range s.configuredPeerHosts() {
			if peer.ID != "" && peer.ID == spec.NodeID {
				if spec.IsVirtualSlot() {
					return "host:" + peer.ID + ":virtual:" + spec.VirtualSlot
				}
				return "host:" + peer.ID
			}
		}
		if spec.IsVirtualSlot() {
			return spec.NodeID + ":virtual:" + spec.VirtualSlot
		}
		return spec.NodeID
	}
	return spec.Raw
}
func writeControlHeldErr(w http.ResponseWriter, err error) {
	var held *desktop.ErrControlHeld
	if errors.As(err, &held) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "code": "control_held", "ownerClientId": held.OwnerClientID, "ownerClientName": held.OwnerClientName})
		return
	}
	writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "code": "control_held"})
}
func withSlotArg(args map[string]any, slot string) map[string]any {
	if slot == "" {
		return args
	}
	out := make(map[string]any, len(args)+1)
	for k, v := range args {
		out[k] = v
	}
	out["slot"] = slot
	return out
}
func withSlotInput(ev desktop.UnifiedInput, slot string) any {
	if slot == "" {
		return ev
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return ev
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return ev
	}
	m["slot"] = slot
	return m
}
func writeNodeUpgradeErr(w http.ResponseWriter, status int, msg, reqCap string) {
	payload := map[string]any{"error": msg, "code": protocol.ErrCodeNodeUpgradeRequired, "minProtocol": protocol.CurrentProtocol}
	if reqCap != "" {
		payload["requiredCapability"] = reqCap
	}
	writeJSON(w, status, payload)
}
func (s *HTTPServer) checkRemoteDesktopCapability(nodeID, slot, requiredCap string) (status int, msg, reqCap string, ok bool) {
	n, found := s.nodes().Get(nodeID)
	if !found || !n.Connected {
		return 0, "", "", true
	}
	if slot != "" && !n.HasCapability(protocol.CapNodeVirtualSlots) {
		if n.OS != "linux" {
			return http.StatusUnprocessableEntity, fmt.Sprintf("remote node %q (%s) does not support dedicated virtual screens", nodeID, n.OS), protocol.CapNodeVirtualSlots, false
		}
		return http.StatusUnprocessableEntity, fmt.Sprintf("remote node %q is outdated and does not support dedicated virtual screens; upgrade the node or bind its main desktop in Bot Details", nodeID), protocol.CapNodeVirtualSlots, false
	}
	if requiredCap != "" && !n.HasCapability(requiredCap) {
		return http.StatusNotImplemented, fmt.Sprintf("remote node %q is outdated and does not support this desktop action; please upgrade the node", nodeID), requiredCap, false
	}
	return 0, "", "", true
}
func isDarwinPlatformName(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "darwin", "macos", "osx":
		return true
	default:
		return false
	}
}
func normalizeDesktopPermissionsResponse(resp *desktop.PermissionsResponse) {
	if resp == nil {
		return
	}
	if resp.Items == nil {
		resp.Items = []desktop.PermissionItem{}
	}
	plat := strings.TrimSpace(resp.Platform)
	if plat != "" && !isDarwinPlatformName(plat) {
		for i := range resp.Items {
			st := strings.TrimSpace(resp.Items[i].Status)
			if st == "" || strings.EqualFold(st, "unsupported") || strings.EqualFold(st, "not_determined") {
				resp.Items[i].Status = "not_required"
			}
			resp.Items[i].CanPrompt = false
			resp.Items[i].CanOpenSettings = false
			resp.Items[i].NeedsRestart = false
		}
		resp.NeedsRestart = false
		return
	}
	for i := range resp.Items {
		if strings.EqualFold(strings.TrimSpace(resp.Items[i].Status), "unsupported") {
			resp.Items[i].Status = "not_required"
			resp.Items[i].CanPrompt = false
			resp.Items[i].CanOpenSettings = false
			resp.Items[i].NeedsRestart = false
		}
	}
}
func isDesktopPeerTimeoutErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}
func synthesizePermissionsFromStatus(target string, st desktop.HostStatus, fallbackOS string) desktop.PermissionsResponse {
	plat, items := cmp.Or(strings.TrimSpace(st.Platform), fallbackOS), make([]desktop.PermissionItem, 0, 2)
	isDarwin := isDarwinPlatformName(plat)
	sr := strings.TrimSpace(st.ScreenRecording)
	if sr == "" || strings.EqualFold(sr, "unsupported") || (!isDarwin && strings.EqualFold(sr, "not_determined")) {
		sr = "not_required"
	}
	items = append(items, desktop.PermissionItem{ID: "screen_recording", Name: "Screen Recording", Description: "Capture this device's desktop screen for live remote desktop preview.", Status: sr, CanOpenSettings: isDarwin && sr != "not_required"})
	ax := strings.TrimSpace(st.Accessibility)
	if ax == "" || strings.EqualFold(ax, "unsupported") || (!isDarwin && strings.EqualFold(ax, "not_determined")) {
		ax = "not_required"
	}
	items = append(items, desktop.PermissionItem{ID: "accessibility", Name: "Accessibility", Description: "Inject remote mouse, scroll, and keyboard input and inspect desktop windows.", Status: ax, CanOpenSettings: isDarwin && ax != "not_required"})
	return desktop.PermissionsResponse{Target: target, Platform: plat, Items: items}
}
func (s *HTTPServer) callRemoteDesktop(ctx context.Context, nodeID, action string, args any, timeout time.Duration, out any) error {
	res, _, err := s.nodes().Call(ctx, nodeID, action, args, timeout)
	if err != nil {
		return err
	}
	if !res.OK {
		if res.Error != "" {
			return errors.New(res.Error)
		}
		return errors.New("remote desktop action failed")
	}
	if out != nil && strings.TrimSpace(res.Output) != "" {
		return json.Unmarshal([]byte(res.Output), out)
	}
	return nil
}
func isActiveVirtualPowerState(ps string) bool {
	switch strings.ToLower(strings.TrimSpace(ps)) {
	case string(desktop.PowerRunning), string(desktop.PowerFrozen):
		return true
	default:
		return false
	}
}

func filterActivePeerVirtualScreens(in []cluster.PeerVirtualScreen) []cluster.PeerVirtualScreen {
	if len(in) == 0 {
		return nil
	}
	out := make([]cluster.PeerVirtualScreen, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, vs := range in {
		slot := strings.TrimSpace(vs.Slot)
		ps := strings.ToLower(strings.TrimSpace(vs.PowerState))
		if slot == "" || seen[slot] || !isActiveVirtualPowerState(ps) {
			continue
		}
		seen[slot] = true
		out = append(out, cluster.PeerVirtualScreen{Slot: slot, PowerState: ps})
	}
	return out
}

func (s *HTTPServer) activeLocalVirtualSlots() []desktop.VirtualSlotSnapshot {
	pool := s.peekLocalDeskPool()
	if pool == nil {
		return nil
	}
	raw := pool.ListSlots()
	if len(raw) == 0 {
		return nil
	}
	out := make([]desktop.VirtualSlotSnapshot, 0, len(raw))
	for _, slot := range raw {
		if !isActiveVirtualPowerState(string(slot.PowerState)) {
			continue
		}
		out = append(out, slot)
	}
	return out
}

func (s *HTTPServer) activeLocalPeerVirtualScreens() []cluster.PeerVirtualScreen {
	slots := s.activeLocalVirtualSlots()
	if len(slots) == 0 {
		return nil
	}
	out := make([]cluster.PeerVirtualScreen, 0, len(slots))
	for _, slot := range slots {
		out = append(out, cluster.PeerVirtualScreen{
			Slot:       slot.Slot,
			PowerState: strings.ToLower(strings.TrimSpace(string(slot.PowerState))),
		})
	}
	return out
}

func (s *HTTPServer) buildLocalVirtualScreenEntries(selfHostID string, boundByCanonical map[string][]string) []map[string]any {
	coord := s.desktopCoord()
	slots := s.activeLocalVirtualSlots()
	out := make([]map[string]any, 0, len(slots))
	seen := make(map[string]bool, len(slots))
	for _, slot := range slots {
		if seen[slot.Target] {
			continue
		}
		seen[slot.Target] = true
		canonSlot := desktop.CanonicalTarget(slot.Target, selfHostID)
		entry := map[string]any{
			"id":          slot.Target,
			"canonicalId": canonSlot,
			"name":        "Virtual Screen · " + slot.Slot,
			"local":       true,
			"hostId":      selfHostID,
			"slot":        slot.Slot,
			"virtual":     true,
			"selfControl": false,
			"supported":   true,
			"powerState":  strings.ToLower(strings.TrimSpace(string(slot.PowerState))),
			"screen":      coord.ScreenState(slot.Target),
		}
		if boundByCanonical != nil && len(boundByCanonical[canonSlot]) > 0 {
			entry["boundBotIds"] = boundByCanonical[canonSlot]
		}
		out = append(out, entry)
	}
	return out
}

func (s *HTTPServer) buildPeerVirtualScreenEntries(peerID, peerName string, slots []cluster.PeerVirtualScreen, boundByCanonical map[string][]string) []map[string]any {
	coord := s.desktopCoord()
	active := filterActivePeerVirtualScreens(slots)
	out := make([]map[string]any, 0, len(active))
	displayPeer := cmp.Or(strings.TrimSpace(peerName), peerID)
	for _, vs := range active {
		targetID := "host:" + peerID + ":virtual:" + vs.Slot
		entry := map[string]any{
			"id":          targetID,
			"canonicalId": targetID,
			"name":        displayPeer + " · Virtual Screen " + vs.Slot,
			"local":       false,
			"isSelf":      false,
			"peer":        true,
			"hostId":      peerID,
			"slot":        vs.Slot,
			"virtual":     true,
			"selfControl": false,
			"supported":   true,
			"powerState":  vs.PowerState,
			"screen":      coord.ScreenState(s.normalizeCoordTarget(targetID)),
		}
		if boundByCanonical != nil && len(boundByCanonical[targetID]) > 0 {
			entry["boundBotIds"] = boundByCanonical[targetID]
		}
		out = append(out, entry)
	}
	return out
}

func (s *HTTPServer) buildNodeVirtualScreenEntries(n node.NodeInfo, slots []node.NodeVirtualScreen, boundByCanonical map[string][]string) []map[string]any {
	coord := s.desktopCoord()
	out := make([]map[string]any, 0, len(slots))
	seen := make(map[string]bool, len(slots))
	for _, vs := range slots {
		slot := strings.TrimSpace(vs.Slot)
		ps := strings.ToLower(strings.TrimSpace(vs.PowerState))
		if slot == "" || seen[slot] || !isActiveVirtualPowerState(ps) {
			continue
		}
		seen[slot] = true
		targetID := n.ID + ":virtual:" + slot
		canonSlot := "node:" + n.ID + ":virtual:" + slot
		entry := map[string]any{
			"id":          targetID,
			"canonicalId": canonSlot,
			"name":        cmp.Or(strings.TrimSpace(n.Name), n.ID) + " · Virtual Screen " + slot,
			"local":       false,
			"hostId":      n.ID,
			"slot":        slot,
			"os":          n.OS,
			"arch":        n.Arch,
			"virtual":     true,
			"selfControl": false,
			"supported":   true,
			"powerState":  ps,
			"screen":      coord.ScreenState(s.normalizeCoordTarget(targetID)),
		}
		if boundByCanonical != nil && len(boundByCanonical[canonSlot]) > 0 {
			entry["boundBotIds"] = boundByCanonical[canonSlot]
		}
		out = append(out, entry)
	}
	return out
}

func (s *HTTPServer) handleDesktopTargets(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	coord, selfHostID := s.desktopCoord(), s.selfHostID()
	localCanonical, statusEng := desktop.CanonicalTarget("local", selfHostID), s.localDeskStatusEngine()
	localSt := s.cachedLocalDeskStatus(ctx, statusEng)
	backend := ""
	if localSt != nil {
		backend = localSt.Backend
	}
	localVirtualSupported := statusEng != nil && statusEng.VirtualSupported()
	localHostName := cmp.Or(s.localDeviceDisplayName(), selfHostID)
	localAllowView, localAllowControl := s.peerDesktopViewAllowed(), s.peerDesktopControlAllowed()
	localEntry, localSelfControl := map[string]any{"id": localCanonical, "canonicalId": localCanonical, "name": localHostName, "local": true, "isSelf": true, "hostId": selfHostID, "os": runtime.GOOS, "arch": runtime.GOARCH, "supported": localSt == nil || localSt.Supported, "backend": backend, "virtualSupported": localVirtualSupported, "allowPeerView": localAllowView, "allowPeerControl": localAllowControl, "screen": coord.ScreenState("local")}, s.isSelfControlTarget(r, localCanonical)
	if localSt != nil {
		if localSt.Virtual {
			localEntry["virtual"], localSelfControl = true, false
		}
		if localSt.PowerState != "" {
			localEntry["powerState"] = localSt.PowerState
		}
		if localSt.Installable {
			localEntry["installable"] = true
		}
	}
	localEntry["selfControl"] = localSelfControl
	targets, seenTargets, remoteNodes, boundByCanonical := []map[string]any{localEntry}, map[string]bool{"local": true, localCanonical: true}, make(map[string]node.NodeInfo), make(map[string][]string)
	var hubBots []hub.BotStatus
	if s.hub != nil {
		if bots, err := s.hub.Status(""); err == nil {
			hubBots = bots
			for _, b := range hubBots {
				if strings.TrimSpace(b.DesktopTarget) == "" {
					continue
				}
				canon := desktop.CanonicalTarget(b.DesktopTarget, selfHostID)
				boundByCanonical[canon] = append(boundByCanonical[canon], b.ID)
			}
		}
	}
	localCaps := localDesktopVideoCaps(runtime.GOOS, hasLocalFFmpeg)
	if localVirtualSupported {
		localCaps = append(localCaps, "virtual_slots")
	}
	localPower := "awake"
	if localSt != nil && localSt.PowerState != "" {
		localPower = localSt.PowerState
	}
	localPriority := 10
	if s.hub != nil {
		if sc := s.hub.SyncConfigSnapshot(); sc != nil {
			localPriority = sc.EffectivePriority()
		}
	}
	localVirtualList := make([]map[string]any, 0)
	if localVirtualSupported {
		localVirtualList = s.buildLocalVirtualScreenEntries(selfHostID, boundByCanonical)
	}
	machines := []map[string]any{{"machineId": localCanonical, "kind": "host", "hostId": selfHostID, "priority": localPriority, "roleState": "active", "name": localHostName, "os": runtime.GOOS, "arch": runtime.GOARCH, "online": true, "powerState": localPower, "capabilities": localCaps, "primaryTargetId": localCanonical, "canonicalId": localCanonical, "isSelf": true, "allowPeerView": localAllowView, "allowPeerControl": localAllowControl, "boundBotIds": boundByCanonical[localCanonical], "screen": coord.ScreenState("local"), "virtualScreens": localVirtualList}}
	machines[0]["selfControl"] = localSelfControl
	s.fleetObsMu.Lock()
	peerObsSnap := make(map[string]cluster.PeerObservation, len(s.fleetPeerObs))
	for k, v := range s.fleetPeerObs {
		peerObsSnap[k] = v
	}
	s.fleetObsMu.Unlock()
	connectedMeshPeers := s.connectedMeshPeerSet()
	peerHostIDs := make(map[string]bool)
	for _, peer := range s.configuredPeerHosts() {
		if peer.ID == "" || peer.ID == selfHostID {
			continue
		}
		peerHostIDs[peer.ID] = true
		peerTarget, peerName := "host:"+peer.ID, strings.TrimSpace(peer.Label)
		peerName = cmp.Or(peerName, peer.ID)
		obs, hasObs := peerObsSnap[peer.ID]
		peerOnline := s.isPeerTargetOnline(peer, obs, hasObs, connectedMeshPeers)
		peerAllowView := true
		if obs.AllowPeerView != nil {
			peerAllowView = *obs.AllowPeerView
		}
		peerAllowControl := peerAllowView
		if obs.AllowPeerControl != nil {
			peerAllowControl = *obs.AllowPeerControl
		}
		seenTargets[peerTarget] = true
		peerSelfControl := s.isSelfControlTarget(r, peerTarget)
		entry := map[string]any{"id": peerTarget, "canonicalId": peerTarget, "name": peerName, "local": false, "isSelf": false, "peer": true, "hostId": peer.ID, "priority": peer.Priority, "roleState": "standby", "online": peerOnline, "supported": true, "virtualSupported": false, "allowPeerView": peerAllowView, "allowPeerControl": peerAllowControl, "screen": coord.ScreenState(peerTarget), "selfControl": peerSelfControl}
		targets = append(targets, entry)
		peerVirtualList := make([]map[string]any, 0)
		if peerOnline {
			peerVirtualList = s.buildPeerVirtualScreenEntries(peer.ID, peerName, obs.VirtualScreens, boundByCanonical)
		}
		peerMachine := map[string]any{"machineId": peerTarget, "kind": "host", "hostId": peer.ID, "priority": peer.Priority, "roleState": "standby", "name": peerName, "online": peerOnline, "powerState": "awake", "capabilities": []string{"grid_thumb", "peer_relay"}, "primaryTargetId": peerTarget, "canonicalId": peerTarget, "isSelf": false, "allowPeerView": peerAllowView, "allowPeerControl": peerAllowControl, "boundBotIds": boundByCanonical[peerTarget], "screen": coord.ScreenState(peerTarget), "virtualScreens": peerVirtualList, "selfControl": peerSelfControl}
		machines = append(machines, peerMachine)
	}
	for _, n := range s.nodes().List() {
		if !n.Connected {
			continue
		}
		if peerHostIDs[n.ID] {
			continue
		}
		hasDesk := false
		for _, p := range n.Permissions {
			if p == node.PermDesktop {
				hasDesk = true
				break
			}
		}
		if !hasDesk {
			continue
		}
		remoteNodes[n.ID] = n
		canonNode := "node:" + n.ID
		seenTargets[n.ID], seenTargets[canonNode] = true, true
		nodeSelfControl := s.isSelfControlTarget(r, n.ID)
		entry := map[string]any{"id": n.ID, "canonicalId": canonNode, "name": n.Name, "local": false, "os": n.OS, "arch": n.Arch, "supported": true, "virtualSupported": n.HasCapability(protocol.CapNodeVirtualSlots), "protocolVersion": n.ProtocolVersion, "screen": coord.ScreenState(n.ID), "selfControl": nodeSelfControl}
		if n.IsOutdated() {
			entry["outdated"] = true
		}
		targets = append(targets, entry)
		caps := []string{"grid_thumb"}
		if n.HasCapability(protocol.CapNodeDesktopV2Video) {
			if caps = append(caps, "ws_h264"); n.OS == "darwin" {
				caps = append(caps, "ws_hevc")
			}
		}
		nodeVirtualList := make([]map[string]any, 0)
		if n.HasCapability(protocol.CapNodeVirtualSlots) {
			caps = append(caps, "virtual_slots")
			nodeVirtualList = s.buildNodeVirtualScreenEntries(n, n.VirtualScreens, boundByCanonical)
		}
		nodeMachine := map[string]any{"machineId": canonNode, "kind": "node", "nodeId": n.ID, "name": n.Name, "os": n.OS, "arch": n.Arch, "online": true, "capabilities": caps, "primaryTargetId": n.ID, "canonicalId": canonNode, "boundBotIds": boundByCanonical[canonNode], "screen": coord.ScreenState(n.ID), "virtualScreens": nodeVirtualList, "selfControl": nodeSelfControl}
		machines = append(machines, nodeMachine)
	}
	_ = remoteNodes
	activeTarget := hub.ActiveDesktopTarget{Target: localCanonical, Name: localHostName, Temporary: false}
	if s.hub != nil {
		activeTarget = s.hub.ActiveDesktopTarget()
	}
	resp := map[string]any{"clusterActiveHostId": selfHostID, "machines": machines, "targets": targets, "activeTarget": activeTarget, "viewerFocus": coord.ViewerFocus(r.URL.Query().Get("botId")), "takeovers": s.listTakeoversMerged(), "clientSameHost": s.isSameHostInteractiveClient(r)}
	writeJSON(w, http.StatusOK, resp)
}
func (s *HTTPServer) handleDesktopViewerGet(w http.ResponseWriter, r *http.Request) {
	coord, botID := s.desktopCoord(), strings.TrimSpace(r.URL.Query().Get("botId"))
	writeJSON(w, http.StatusOK, map[string]any{"viewerFocus": coord.ViewerFocus(botID)})
}
func (s *HTTPServer) handleDesktopViewerSet(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ClientID string   `json:"clientId"`
		BotID    string   `json:"botId"`
		Mode     string   `json:"mode"`
		Target   string   `json:"target"`
		Targets  []string `json:"targets"`
		Name     string   `json:"name"`
		Clear    bool     `json:"clear"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	coord := s.desktopCoord()
	if body.Clear {
		coord.ClearViewerFocus(body.ClientID)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "viewerFocus": nil})
		return
	}
	f := coord.SetViewerFocus(desktop.ViewerFocus{ClientID: body.ClientID, BotID: body.BotID, Mode: body.Mode, Target: body.Target, Targets: body.Targets, Name: body.Name})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "viewerFocus": f})
}
func (s *HTTPServer) handleDesktopTargetSet(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	var body struct {
		Target     string `json:"target"`
		TTLMinutes int    `json:"ttlMinutes"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	var ttl time.Duration
	if body.TTLMinutes > 0 {
		ttl = time.Duration(body.TTLMinutes) * time.Minute
	}
	snap, err := s.hub.SetActiveDesktopTarget(body.Target, ttl)
	if err != nil {
		if errors.Is(err, hub.ErrNodeUpgradeRequired) {
			writeNodeUpgradeErr(w, http.StatusUnprocessableEntity, err.Error(), protocol.CapNodeVirtualSlots)
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"activeTarget": snap})
}
func (s *HTTPServer) handleDesktopState(w http.ResponseWriter, r *http.Request) {
	target := s.resolveDesktopTarget(r, "")
	coordTarget, spec, coord := s.normalizeCoordTarget(target), desktop.ParseTarget(target), s.desktopCoord()
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	var st desktop.HostStatus
	var err error
	virtualScreens := make([]map[string]any, 0)
	selfHostID, isSelf, allowPeerView, allowPeerControl := s.selfHostID(), false, true, true
	if spec.IsLocalFor(selfHostID) {
		isSelf = true
		allowPeerView = s.peerDesktopViewAllowed()
		allowPeerControl = s.peerDesktopControlAllowed()
		statusEng := s.localDeskStatusEngine()
		if statusEng != nil && statusEng.VirtualSupported() {
			virtualScreens = s.buildLocalVirtualScreenEntries(selfHostID, nil)
		}
		if spec.IsVirtualSlot() {
			if err = config.ValidateVirtualSlot(spec.VirtualSlot); err == nil {
				pool := s.peekLocalDeskPool()
				if pool == nil || pool.PeekSlot(spec.VirtualSlot) == nil {
					st = desktop.HostStatus{
						Platform:   runtime.GOOS,
						Supported:  statusEng != nil && statusEng.VirtualSupported(),
						Virtual:    true,
						PowerState: string(desktop.PowerStopped),
					}
				} else if eng := pool.PeekSlot(spec.VirtualSlot); eng != nil {
					var lp *desktop.HostStatus
					stCtx, stCancel := context.WithTimeout(ctx, 500*time.Millisecond)
					lp, err = eng.Status(stCtx)
					stCancel()
					if lp != nil {
						st = *lp
					}
				}
			}
		} else {
			var eng *desktop.Engine
			if eng, err = s.localDeskEngineForRead(""); err == nil {
				var lp *desktop.HostStatus
				stCtx, stCancel := context.WithTimeout(ctx, 500*time.Millisecond)
				lp, err = eng.Status(stCtx)
				stCancel()
				if lp != nil {
					st = *lp
				}
			}
		}
	} else if spec.IsPeerHost(selfHostID) {
		var peerResp struct {
			Status           desktop.HostStatus          `json:"status"`
			AllowPeerView    *bool                       `json:"allowPeerView"`
			AllowPeerControl *bool                       `json:"allowPeerControl"`
			VirtualScreens   []cluster.PeerVirtualScreen `json:"virtualScreens"`
		}
		q := ""
		if spec.VirtualSlot != "" {
			q = "?slot=" + url.QueryEscape(spec.VirtualSlot)
		}
		if err = s.callPeerDesktopJSON(ctx, spec.HostID, http.MethodGet, "/api/peer/desktop/state"+q, nil, &peerResp); err == nil {
			if st = peerResp.Status; peerResp.AllowPeerView != nil {
				allowPeerView = *peerResp.AllowPeerView
			}
			if peerResp.AllowPeerControl != nil {
				allowPeerControl = *peerResp.AllowPeerControl
			} else {
				allowPeerControl = allowPeerView
			}
			activePeerSlots := filterActivePeerVirtualScreens(peerResp.VirtualScreens)
			s.fleetObsMu.Lock()
			if s.fleetPeerObs != nil {
				if obs, ok := s.fleetPeerObs[spec.HostID]; ok {
					obs.VirtualScreens = activePeerSlots
					s.fleetPeerObs[spec.HostID] = obs
				}
			}
			s.fleetObsMu.Unlock()
			peerName := spec.HostID
			if p, ok := s.findPeerHost(spec.HostID); ok && strings.TrimSpace(p.Label) != "" {
				peerName = strings.TrimSpace(p.Label)
			}
			virtualScreens = s.buildPeerVirtualScreenEntries(spec.HostID, peerName, activePeerSlots, nil)
		}
	} else {
		if status, msg, reqCap, ok := s.checkRemoteDesktopCapability(spec.NodeID, spec.VirtualSlot, ""); !ok {
			writeNodeUpgradeErr(w, status, msg, reqCap)
			return
		}
		err = s.callRemoteDesktop(ctx, spec.NodeID, "desktop_status", withSlotArg(map[string]any{}, spec.VirtualSlot), 6*time.Second, &st)
		if err == nil {
			if n, found := s.nodes().Get(spec.NodeID); found && n.Connected && n.HasCapability(protocol.CapNodeVirtualSlots) {
				var slotResp struct {
					VirtualScreens []node.NodeVirtualScreen `json:"virtualScreens"`
				}
				if serr := s.callRemoteDesktop(ctx, spec.NodeID, "desktop_virtual_slots", map[string]any{}, 2*time.Second, &slotResp); serr == nil {
					s.nodes().SetVirtualScreens(spec.NodeID, slotResp.VirtualScreens)
					virtualScreens = s.buildNodeVirtualScreenEntries(n, slotResp.VirtualScreens, nil)
				} else {
					virtualScreens = s.buildNodeVirtualScreenEntries(n, n.VirtualScreens, nil)
				}
			}
		}
	}
	if err != nil {
		errPayload := map[string]any{"error": err.Error(), "target": target, "isSelf": isSelf, "allowPeerView": allowPeerView, "allowPeerControl": allowPeerControl, "screen": coord.ScreenState(coordTarget), "takeovers": s.listTakeoversMerged(), "virtualScreens": virtualScreens}
		var pe *peerHTTPError
		if errors.As(err, &pe) {
			if pe.Code != "" {
				errPayload["code"] = pe.Code
			}
			if pe.Code == "peer_view_disabled" {
				errPayload["allowPeerView"], errPayload["allowPeerControl"] = false, false
			}
		}
		writeJSON(w, http.StatusBadRequest, errPayload)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"target": target, "isSelf": isSelf, "allowPeerView": allowPeerView, "allowPeerControl": allowPeerControl, "status": st, "screen": coord.ScreenState(coordTarget), "takeovers": s.listTakeoversMerged(), "virtualScreens": virtualScreens})
}
func (s *HTTPServer) handleDesktopPermissions(w http.ResponseWriter, r *http.Request) {
	target := s.resolveDesktopTarget(r, "")
	spec := desktop.ParseTarget(target)
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	var resp desktop.PermissionsResponse
	if selfHostID := s.selfHostID(); spec.IsLocalFor(selfHostID) {
		eng, err := s.localDeskEngineForRead(spec.VirtualSlot)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		pCtx, pCancel := context.WithTimeout(ctx, 2*time.Second)
		lp, err := eng.Permissions(pCtx)
		pCancel()
		if err != nil {
			if isDesktopPeerTimeoutErr(err) {
				writeJSON(w, http.StatusGatewayTimeout, map[string]any{"error": "timed out checking desktop permissions on target device", "code": "peer_timeout"})
				return
			}
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		if lp != nil {
			resp = *lp
		}
	} else if spec.IsPeerHost(selfHostID) {
		q := ""
		if spec.VirtualSlot != "" {
			q = "?slot=" + url.QueryEscape(spec.VirtualSlot)
		}
		if err := s.callPeerDesktopJSON(ctx, spec.HostID, http.MethodGet, "/api/peer/desktop/permissions"+q, nil, &resp); err != nil {
			var pe *peerHTTPError
			if errors.As(err, &pe) {
				writePeerHTTPError(w, pe)
				return
			}
			if isDesktopPeerTimeoutErr(err) {
				writeJSON(w, http.StatusGatewayTimeout, map[string]any{"error": "timed out checking desktop permissions on target device", "code": "peer_timeout"})
				return
			}
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	} else {
		if status, msg, reqCap, ok := s.checkRemoteDesktopCapability(spec.NodeID, spec.VirtualSlot, ""); !ok {
			writeNodeUpgradeErr(w, status, msg, reqCap)
			return
		}
		if n, found := s.nodes().Get(spec.NodeID); found && n.Connected && !n.HasCapability(protocol.CapNodeDesktopPermissions) {
			var st desktop.HostStatus
			if err := s.callRemoteDesktop(ctx, spec.NodeID, "desktop_status", withSlotArg(map[string]any{}, spec.VirtualSlot), 6*time.Second, &st); err != nil {
				if isDesktopPeerTimeoutErr(err) {
					writeJSON(w, http.StatusGatewayTimeout, map[string]any{"error": "timed out checking desktop permissions on target device", "code": "peer_timeout"})
					return
				}
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
			resp = synthesizePermissionsFromStatus(target, st, n.OS)
		} else if err := s.callRemoteDesktop(ctx, spec.NodeID, "desktop_permissions", withSlotArg(map[string]any{}, spec.VirtualSlot), 6*time.Second, &resp); err != nil {
			if isDesktopPeerTimeoutErr(err) {
				writeJSON(w, http.StatusGatewayTimeout, map[string]any{"error": "timed out checking desktop permissions on target device", "code": "peer_timeout"})
				return
			}
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	resp.Target = target
	normalizeDesktopPermissionsResponse(&resp)
	writeJSON(w, http.StatusOK, resp)
}
func (s *HTTPServer) handleDesktopPermissionRequest(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Target       string `json:"target"`
		Permission   string `json:"permission"`
		OpenSettings bool   `json:"openSettings"`
		Reset        bool   `json:"reset"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil || strings.TrimSpace(body.Permission) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "permission is required"})
		return
	}
	target := s.resolveDesktopTarget(r, body.Target)
	spec := desktop.ParseTarget(target)
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	var res desktop.PermissionRequestResult
	if selfHostID := s.selfHostID(); spec.IsLocalFor(selfHostID) {
		eng, err := s.localDeskEngineForRead(spec.VirtualSlot)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		rp, err := eng.RequestPermissionWithOptions(ctx, desktop.PermissionRequestOptions{ID: body.Permission, OpenSettings: body.OpenSettings, Reset: body.Reset})
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		if rp != nil {
			res = *rp
		}
	} else if spec.IsPeerHost(selfHostID) {
		reqBody := map[string]any{"permission": body.Permission, "openSettings": body.OpenSettings, "reset": body.Reset}
		if spec.VirtualSlot != "" {
			reqBody["slot"] = spec.VirtualSlot
		}
		if err := s.callPeerDesktopJSON(ctx, spec.HostID, http.MethodPost, "/api/peer/desktop/permissions/request", reqBody, &res); err != nil {
			var pe *peerHTTPError
			if errors.As(err, &pe) {
				writePeerHTTPError(w, pe)
				return
			}
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	} else {
		if status, msg, reqCap, ok := s.checkRemoteDesktopCapability(spec.NodeID, spec.VirtualSlot, protocol.CapNodeDesktopPermissions); !ok {
			writeNodeUpgradeErr(w, status, msg, reqCap)
			return
		}
		if err := s.callRemoteDesktop(ctx, spec.NodeID, "desktop_permission_request", withSlotArg(map[string]any{"permission": body.Permission, "openSettings": body.OpenSettings, "reset": body.Reset}, spec.VirtualSlot), 10*time.Second, &res); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if res.Items == nil {
		res.Items = []desktop.PermissionItem{}
	}
	writeJSON(w, http.StatusOK, res)
}
func (s *HTTPServer) handleDesktopWindows(w http.ResponseWriter, r *http.Request) {
	target := s.resolveDesktopTarget(r, "")
	spec := desktop.ParseTarget(target)
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	if spec.IsLocalFor(s.selfHostID()) {
		eng, err := s.localDeskPool().ForSlot(spec.VirtualSlot)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		wins, err := eng.Windows(ctx)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		if wins == nil {
			wins = []desktop.WindowInfo{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"windows": wins})
		return
	}
	if spec.IsPeerHost(s.selfHostID()) {
		var out struct {
			Windows []desktop.WindowInfo `json:"windows"`
		}
		q := ""
		if spec.VirtualSlot != "" {
			q = "?slot=" + url.QueryEscape(spec.VirtualSlot)
		}
		if err := s.callPeerDesktopJSON(ctx, spec.HostID, http.MethodGet, "/api/peer/desktop/windows"+q, nil, &out); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		if out.Windows == nil {
			out.Windows = []desktop.WindowInfo{}
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	if status, msg, reqCap, ok := s.checkRemoteDesktopCapability(spec.NodeID, spec.VirtualSlot, ""); !ok {
		writeNodeUpgradeErr(w, status, msg, reqCap)
		return
	}
	var out struct {
		Windows []desktop.WindowInfo `json:"windows"`
	}
	if err := s.callRemoteDesktop(ctx, spec.NodeID, "desktop_windows", withSlotArg(map[string]any{}, spec.VirtualSlot), 6*time.Second, &out); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if out.Windows == nil {
		out.Windows = []desktop.WindowInfo{}
	}
	writeJSON(w, http.StatusOK, out)
}
func (s *HTTPServer) handleDesktopFocus(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Target   string `json:"target"`
		ClientID string `json:"clientId"`
		App      string `json:"app"`
		WindowID string `json:"windowId"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	target := s.resolveDesktopTarget(r, body.Target)
	if s.isSelfControlTarget(r, target) {
		writeSelfControlBlockedErr(w)
		return
	}
	coordTarget, clientID := s.normalizeCoordTarget(target), desktopClientIDFromRequest(r, body.ClientID)
	if err := s.desktopCoord().AllowManualInput(coordTarget, clientID); err != nil {
		writeControlHeldErr(w, err)
		return
	}
	spec := desktop.ParseTarget(target)
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	var err error
	if selfHostID := s.selfHostID(); spec.IsLocalFor(selfHostID) {
		var eng *desktop.Engine
		if eng, err = s.localDeskEngineForRead(spec.VirtualSlot); err == nil {
			err = eng.Focus(ctx, body.App, body.WindowID)
		}
	} else if spec.IsPeerHost(selfHostID) {
		err = s.callPeerDesktopJSON(ctx, spec.HostID, http.MethodPost, "/api/peer/desktop/focus", map[string]any{"slot": spec.VirtualSlot, "app": body.App, "windowId": body.WindowID}, nil)
	} else {
		if status, msg, reqCap, ok := s.checkRemoteDesktopCapability(spec.NodeID, spec.VirtualSlot, ""); !ok {
			writeNodeUpgradeErr(w, status, msg, reqCap)
			return
		}
		err = s.callRemoteDesktop(ctx, spec.NodeID, "desktop_focus", withSlotArg(map[string]any{"app": body.App, "windowId": body.WindowID}, spec.VirtualSlot), 6*time.Second, nil)
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
func (s *HTTPServer) resolveWindowBorrowTarget(r *http.Request, bodyTarget string) string {
	t := strings.TrimSpace(bodyTarget)
	if t == "" && r != nil {
		t = strings.TrimSpace(r.URL.Query().Get("target"))
	}
	if t == "" {
		return "virtual:default"
	}
	return desktop.NormalizeTarget(t)
}
func (s *HTTPServer) handleDesktopWindowBorrow(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Target   string `json:"target"`
		App      string `json:"app"`
		WindowID string `json:"windowId"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	if strings.TrimSpace(body.App) == "" && strings.TrimSpace(body.WindowID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "app or windowId is required"})
		return
	}
	target := s.resolveWindowBorrowTarget(r, body.Target)
	spec := desktop.ParseTarget(target)
	if !spec.IsLocalFor(s.selfHostID()) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "window borrowing currently supports local virtual display slots only"})
		return
	}
	if !spec.IsVirtualSlot() {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "target must be a virtual display slot (virtual:<slot>)"})
		return
	}
	eng, err := s.localDeskPool().ForSlot(spec.VirtualSlot)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	bw, err := eng.BorrowWindow(ctx, body.App, body.WindowID)
	if err != nil {
		status, code := http.StatusBadRequest, ""
		if desktop.IsAccessibilityDeniedError(err) {
			status, code = http.StatusForbidden, "accessibility_denied"
		}
		payload := map[string]any{"error": err.Error()}
		if code != "" {
			payload["code"] = code
		}
		writeJSON(w, status, payload)
		return
	}
	metrics := eng.DisplayMetrics(ctx)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "target": spec.Raw, "displayId": eng.VirtualDisplayID(), "displayMetrics": metrics, "borrowed": bw})
}
func (s *HTTPServer) handleDesktopWindowReturn(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Target string `json:"target"`
		ID     string `json:"id"`
		All    bool   `json:"all"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	target := s.resolveWindowBorrowTarget(r, body.Target)
	spec := desktop.ParseTarget(target)
	if !spec.IsLocalFor(s.selfHostID()) || !spec.IsVirtualSlot() {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "target must be a local virtual display slot (virtual:<slot>)"})
		return
	}
	eng := s.localDeskPool().PeekSlot(spec.VirtualSlot)
	if eng == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "target": spec.Raw, "remaining": 0, "displayStopped": true})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	var err error
	if body.All || strings.TrimSpace(body.ID) == "" {
		err = eng.ReturnAllWindows(ctx)
	} else {
		err = eng.ReturnWindow(ctx, body.ID)
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "target": spec.Raw, "remaining": len(eng.BorrowedWindows()), "displayStopped": eng.VirtualDisplayID() == 0})
}
func (s *HTTPServer) handleDesktopWindowBorrowed(w http.ResponseWriter, r *http.Request) {
	target := s.resolveWindowBorrowTarget(r, "")
	spec := desktop.ParseTarget(target)
	if !spec.IsLocalFor(s.selfHostID()) || !spec.IsVirtualSlot() {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "target must be a local virtual display slot (virtual:<slot>)"})
		return
	}
	eng := s.localDeskPool().PeekSlot(spec.VirtualSlot)
	if eng == nil {
		writeJSON(w, http.StatusOK, map[string]any{"target": spec.Raw, "displayId": 0, "windows": []desktop.BorrowedWindow{}})
		return
	}
	wins := eng.BorrowedWindows()
	if wins == nil {
		wins = []desktop.BorrowedWindow{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"target": spec.Raw, "displayId": eng.VirtualDisplayID(), "windows": wins})
}
