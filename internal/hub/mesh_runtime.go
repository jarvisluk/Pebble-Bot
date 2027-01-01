package hub

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/execplane"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"bot-hub/internal/tunnel"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jarvisluk/pebble-kit/mesh"
	"log"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	hubClusterManifestMetaKey = cluster.ManifestMetaKey
	// GenesisMeshIDMetaKey persists the immutable genesis meshId for this node's
	// current mesh membership so all peers in a cluster report the same meshId
	// across topology changes while legacy nodes preserve their existing ID.
	GenesisMeshIDMetaKey = "mesh_id"
	// GenesisMeshIDAutoConvergedMetaKey records that the persisted meshId was
	// auto-converged from legacy peer sync (rather than explicitly joined or
	// configured) so an authoritative explicit peer or lexicographically smaller
	// legacy peer can still converge deterministically.
	GenesisMeshIDAutoConvergedMetaKey = "mesh_id_auto_converged"
)

type MeshSecurityStatus struct {
	KEX                 string `json:"kex"`
	PostQuantumKEX      bool   `json:"postQuantumKEX"`
	IdentityAuth        string `json:"identityAuth"`
	PQPubKeyFingerprint string `json:"pqPubKeyFingerprint,omitempty"`
}
type MeshStatus struct {
	Enabled              bool                     `json:"enabled"`
	MeshID               string                   `json:"meshId,omitempty"`
	PeerID               string                   `json:"peerId,omitempty"`
	Link                 string                   `json:"link,omitempty"`
	ListenAddrs          []string                 `json:"listenAddrs"`
	RelayAddr            string                   `json:"relayAddr,omitempty"`
	TailcatAddr          string                   `json:"tailcatAddr,omitempty"`
	Security             *MeshSecurityStatus      `json:"security,omitempty"`
	ConnectedPeers       []string                 `json:"connectedPeers"`
	EventLogCount        int64                    `json:"eventLogCount"`
	CallerPeerRegistered *bool                    `json:"callerPeerRegistered,omitempty"`
	LinuxFwmark          uint32                   `json:"linuxFwmark,omitempty"`
	LinuxFwmarkError     string                   `json:"linuxFwmarkError,omitempty"`
	IPv6DirectWarnings   []mesh.IPv6DirectWarning `json:"ipv6DirectWarnings,omitempty"`
	Transport            *mesh.TransportStats     `json:"transport,omitempty"`
	Error                string                   `json:"error,omitempty"`
}

func (h *Hub) meshStateDir() string {
	if h == nil {
		return ""
	}
	dbPath := ""
	if h.store != nil {
		dbPath = h.store.DBPath()
	}
	h.lanesMu.RLock()
	cfg := h.cfg
	h.lanesMu.RUnlock()
	return config.StateDir(cfg, dbPath)
}
func (h *Hub) MeshNode() *mesh.Node {
	if h == nil {
		return nil
	}
	h.meshMu.Lock()
	defer h.meshMu.Unlock()
	return h.meshNode
}
func (h *Hub) MeshSync() *eventlog.MeshSync {
	if h == nil {
		return nil
	}
	h.meshMu.Lock()
	defer h.meshMu.Unlock()
	return h.meshSync
}
func (h *Hub) MeshSSHServer() *mesh.SSHServer {
	if h == nil {
		return nil
	}
	h.meshMu.Lock()
	defer h.meshMu.Unlock()
	return h.meshSSH
}
func (h *Hub) MeshTurnServer() *execplane.MeshTurnServer {
	if h == nil {
		return nil
	}
	h.meshMu.Lock()
	defer h.meshMu.Unlock()
	return h.meshTurnSrv
}
func (h *Hub) IsMeshPeerRevoked(peer mesh.PeerID) bool {
	return h.isMeshPeerRevoked(peer)
}
func (h *Hub) IsMeshPeerTrusted(peer mesh.PeerID) bool {
	return h.isMeshPeerTrusted(peer)
}
func (h *Hub) RegisterDeviceMeshPeer(deviceID string, peer mesh.PeerID, addrs ...string) {
	if h == nil || peer.IsZero() {
		return
	}
	id := strings.ToLower(strings.TrimSpace(deviceID))
	h.meshMu.Lock()
	mn := h.meshNode
	if id != "" {
		if h.meshDevicePeers == nil {
			h.meshDevicePeers = make(map[string]mesh.PeerID)
		}
		h.meshDevicePeers[id] = peer
	}
	h.meshMu.Unlock()
	h.rebuildMeshTrustSnapshot()
	if mn != nil && len(addrs) > 0 && peer != mn.PeerID() {
		mn.AddPeer(peer, addrs...)
	}
}
func (h *Hub) ResolveDeviceMeshPeer(deviceID string) (mesh.PeerID, bool) {
	if h == nil {
		return mesh.ZeroPeerID, false
	}
	id := strings.TrimSpace(deviceID)
	if id == "" || strings.EqualFold(id, "local") {
		return mesh.ZeroPeerID, false
	}
	if strings.HasPrefix(strings.ToLower(id), "host:") {
		id = strings.TrimSpace(id[len("host:"):])
	} else if strings.HasPrefix(strings.ToLower(id), "node:") {
		id = strings.TrimSpace(id[len("node:"):])
	}
	if id == "" || strings.EqualFold(id, "local") {
		return mesh.ZeroPeerID, false
	}
	mn := h.MeshNode()
	notSelf := func(p mesh.PeerID) bool {
		if p.IsZero() {
			return false
		}
		if mn != nil && p == mn.PeerID() {
			return false
		}
		return true
	}
	if parsed, err := mesh.ParsePeerID(id); err == nil && notSelf(parsed) {
		return parsed, true
	}
	h.meshMu.Lock()
	mapped := h.meshDevicePeers[strings.ToLower(id)]
	h.meshMu.Unlock()
	if notSelf(mapped) {
		return mapped, true
	}
	if h.nodes != nil {
		if info, ok := h.nodes.Get(id); ok && strings.TrimSpace(info.MeshPeerID) != "" {
			if parsed, err := mesh.ParsePeerID(info.MeshPeerID); err == nil && notSelf(parsed) {
				if mn != nil && len(info.MeshListenAddrs) > 0 {
					mn.AddPeer(parsed, info.MeshListenAddrs...)
				}
				return parsed, true
			}
		}
	}
	h.lanesMu.RLock()
	var syncPeers []config.SyncPeerConfig
	if h.cfg != nil && h.cfg.Sync != nil && len(h.cfg.Sync.Peers) > 0 {
		syncPeers = append([]config.SyncPeerConfig(nil), h.cfg.Sync.Peers...)
	}
	h.lanesMu.RUnlock()
	for _, sp := range syncPeers {
		if strings.EqualFold(strings.TrimSpace(sp.ID), id) {
			if parsed, ok := extractMeshURLPeerID(sp.URL); ok && notSelf(parsed) {
				return parsed, true
			}
		}
	}
	var peerIDFromName string
	h.projectsMu.Lock()
	for _, st := range h.meshPeerWorkspaces {
		if strings.EqualFold(strings.TrimSpace(st.PeerName), id) {
			peerIDFromName = strings.ToLower(strings.TrimSpace(st.PeerID))
			break
		}
	}
	h.projectsMu.Unlock()
	if peerIDFromName != "" {
		h.meshMu.Lock()
		mapped = h.meshDevicePeers[peerIDFromName]
		h.meshMu.Unlock()
		if notSelf(mapped) {
			return mapped, true
		}
	}
	return mesh.ZeroPeerID, false
}
func (h *Hub) HasRemoteMeshPeer(deviceID string) bool {
	if h == nil || h.MeshNode() == nil {
		return false
	}
	_, ok := h.ResolveDeviceMeshPeer(deviceID)
	return ok
}
func (h *Hub) MeshManifest() *mesh.ClusterManifest {
	if h == nil {
		return nil
	}
	h.meshMu.Lock()
	defer h.meshMu.Unlock()
	if h.meshManifest == nil {
		h.meshManifest = mesh.NewClusterManifest()
	}
	return h.meshManifest
}
func (h *Hub) RevokeMeshPeer(peer mesh.PeerID) {
	if h == nil || peer.IsZero() {
		return
	}
	h.meshMu.Lock()
	if h.meshManifest == nil {
		h.meshManifest = mesh.NewClusterManifest()
	}
	h.meshManifest.Revoke(peer)
	mn := h.meshNode
	h.meshMu.Unlock()
	h.rebuildMeshTrustSnapshot()
	if mn != nil {
		mn.DisconnectPeer(peer)
	}
}
func (h *Hub) SetMeshRevocationChecker(fn func(mesh.PeerID) bool) {
	if h == nil {
		return
	}
	h.meshMu.Lock()
	h.meshRevokedFn = fn
	if fn == nil {
		h.meshRevokedFnPtr.Store(nil)
	} else {
		f := fn
		h.meshRevokedFnPtr.Store(&f)
	}
	h.meshMu.Unlock()
}
func (h *Hub) SetMeshTrustedChecker(fn func(mesh.PeerID) bool) {
	if h == nil {
		return
	}
	h.meshMu.Lock()
	h.meshTrustedFn = fn
	if fn == nil {
		h.meshTrustedFnPtr.Store(nil)
	} else {
		f := fn
		h.meshTrustedFnPtr.Store(&f)
	}
	h.meshMu.Unlock()
}
func (h *Hub) FlushConfig() error {
	return h.FlushConfigPersist()
}
func (h *Hub) UpsertDeviceToken(dt config.DeviceTokenConfig) error {
	if h == nil {
		return errors.New("hub is nil")
	}
	h.lanesMu.Lock()
	if h.cfg == nil {
		h.lanesMu.Unlock()
		return errors.New("hub config unavailable")
	}
	replaced := false
	targetID := strings.TrimSpace(dt.ID)
	hadPeerID := false
	for i := range h.cfg.HTTP.DeviceTokens {
		if strings.TrimSpace(h.cfg.HTTP.DeviceTokens[i].ID) == targetID && targetID != "" {
			if strings.TrimSpace(h.cfg.HTTP.DeviceTokens[i].PeerID) != "" {
				hadPeerID = true
			}
			h.cfg.HTTP.DeviceTokens[i] = dt
			replaced = true
			break
		}
	}
	if !replaced {
		h.cfg.HTTP.DeviceTokens = append(h.cfg.HTTP.DeviceTokens, dt)
	}
	h.deviceTokensGen++
	cfgPath, projectRoot := h.cfg.ConfigPath, h.cfg.ProjectRoot
	h.lanesMu.Unlock()

	if hadPeerID || strings.TrimSpace(dt.PeerID) != "" {
		h.rebuildMeshTrustSnapshot()
	}

	if projectRoot != "" {
		if cfgPath == "" || strings.HasSuffix(cfgPath, "bots.example.json") {
			cfgPath = filepath.Join(projectRoot, "config", "bots.json")
		}
		if h.cfgPersist != nil {
			h.cfgPersist.enqueue(cfgPath, projectRoot, "device_tokens", func(raw *config.HubConfig) error {
				h.lanesMu.RLock()
				var snap []config.DeviceTokenConfig
				if h.cfg != nil {
					snap = append([]config.DeviceTokenConfig(nil), h.cfg.HTTP.DeviceTokens...)
				}
				h.lanesMu.RUnlock()
				raw.HTTP.DeviceTokens = snap
				return nil
			})
		} else {
			h.lanesMu.RLock()
			cfgCopy := *h.cfg
			cfgCopy.HTTP.DeviceTokens = append([]config.DeviceTokenConfig(nil), h.cfg.HTTP.DeviceTokens...)
			h.lanesMu.RUnlock()
			if _, err := config.SaveLocal(&cfgCopy); err != nil {
				return err
			}
		}
	}
	h.notifyLocalSyncChange("portable", "device_token")
	return nil
}
func (h *Hub) RevokeDeviceToken(id string) (config.DeviceTokenConfig, bool, error) {
	if h == nil {
		return config.DeviceTokenConfig{}, false, errors.New("hub is nil")
	}
	targetID := strings.TrimSpace(id)
	if targetID == "" {
		return config.DeviceTokenConfig{}, false, nil
	}
	h.lanesMu.Lock()
	if h.cfg == nil {
		h.lanesMu.Unlock()
		return config.DeviceTokenConfig{}, false, errors.New("hub config unavailable")
	}
	idx := -1
	for i := range h.cfg.HTTP.DeviceTokens {
		if strings.TrimSpace(h.cfg.HTTP.DeviceTokens[i].ID) == targetID {
			idx = i
			break
		}
	}
	if idx < 0 {
		h.lanesMu.Unlock()
		return config.DeviceTokenConfig{}, false, nil
	}
	h.cfg.HTTP.DeviceTokens[idx].Revoked = true
	h.deviceTokensGen++
	revoked := h.cfg.HTTP.DeviceTokens[idx]
	cfgPath, projectRoot := h.cfg.ConfigPath, h.cfg.ProjectRoot
	h.lanesMu.Unlock()

	if strings.TrimSpace(revoked.PeerID) != "" {
		h.rebuildMeshTrustSnapshot()
	}

	if projectRoot != "" {
		if cfgPath == "" || strings.HasSuffix(cfgPath, "bots.example.json") {
			cfgPath = filepath.Join(projectRoot, "config", "bots.json")
		}
		if h.cfgPersist != nil {
			h.cfgPersist.enqueue(cfgPath, projectRoot, "device_tokens", func(raw *config.HubConfig) error {
				h.lanesMu.RLock()
				var snap []config.DeviceTokenConfig
				if h.cfg != nil {
					snap = append([]config.DeviceTokenConfig(nil), h.cfg.HTTP.DeviceTokens...)
				}
				h.lanesMu.RUnlock()
				raw.HTTP.DeviceTokens = snap
				return nil
			})
		} else {
			h.lanesMu.RLock()
			cfgCopy := *h.cfg
			cfgCopy.HTTP.DeviceTokens = append([]config.DeviceTokenConfig(nil), h.cfg.HTTP.DeviceTokens...)
			h.lanesMu.RUnlock()
			if _, err := config.SaveLocal(&cfgCopy); err != nil {
				return revoked, true, err
			}
		}
	}
	h.notifyLocalSyncChange("portable", "device_token")
	return revoked, true, nil
}
func (h *Hub) OnMeshReady(fn func(*mesh.Node)) {
	if h == nil || fn == nil {
		return
	}
	h.meshMu.Lock()
	if h.meshClosed {
		h.meshMu.Unlock()
		return
	}
	mn := h.meshNode
	if mn == nil {
		h.meshReadyHooks = append(h.meshReadyHooks, fn)
		h.meshMu.Unlock()
		return
	}
	h.meshMu.Unlock()
	fn(mn)
}
func clusterManifestRevokesPeer(m cluster.ClusterManifest, peer mesh.PeerID) bool {
	if peer.IsZero() || len(m.RevokedHostIDs) == 0 {
		return false
	}
	peerHex, peerB64, revokedSet := strings.ToLower(peer.String()), base64.StdEncoding.EncodeToString(peer[:]), make(map[string]struct{}, len(m.RevokedHostIDs))
	for _, raw := range m.RevokedHostIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if strings.EqualFold(id, peerHex) || id == peerB64 {
			return true
		}
		revokedSet[id] = struct{}{}
	}
	for _, host := range m.Hosts {
		if strings.TrimSpace(host.PubKey) == peerB64 {
			if _, ok := revokedSet[strings.TrimSpace(host.HostID)]; ok {
				return true
			}
		}
	}
	return false
}
func extractMeshURLPeerID(rawURL string) (mesh.PeerID, bool) {
	u := strings.TrimSpace(rawURL)
	var rest string
	if len(u) >= len(mesh.CanonicalMeshURLPrefix)+64 && strings.EqualFold(u[:len(mesh.CanonicalMeshURLPrefix)], mesh.CanonicalMeshURLPrefix) {
		rest = u[len(mesh.CanonicalMeshURLPrefix):]
	} else if len(u) >= len(mesh.LegacyMeshURLPrefix)+64 && strings.EqualFold(u[:len(mesh.LegacyMeshURLPrefix)], mesh.LegacyMeshURLPrefix) {
		rest = u[len(mesh.LegacyMeshURLPrefix):]
	} else {
		return mesh.ZeroPeerID, false
	}
	for i, ch := range rest {
		if ch == '@' || ch == '/' || ch == '?' || ch == '#' {
			rest = rest[:i]
			break
		}
	}
	pid, err := mesh.ParsePeerID(rest)
	if err != nil || pid.IsZero() {
		return mesh.ZeroPeerID, false
	}
	return pid, true
}

type meshTrustSnapshot struct {
	trusted map[mesh.PeerID]struct{}
	revoked map[mesh.PeerID]struct{}
}

func (h *Hub) InvalidateMeshTrustSnapshot() {
	if h == nil {
		return
	}
	h.rebuildMeshTrustSnapshot()
}

func (h *Hub) loadMeshTrustSnapshot() *meshTrustSnapshot {
	if h == nil {
		return nil
	}
	if snap := h.meshTrustSnap.Load(); snap != nil {
		return snap
	}
	return h.rebuildMeshTrustSnapshot()
}

func (h *Hub) rebuildMeshTrustSnapshot() *meshTrustSnapshot {
	if h == nil {
		return nil
	}
	h.meshTrustBuildMu.Lock()
	defer h.meshTrustBuildMu.Unlock()
	trusted := make(map[mesh.PeerID]struct{}, 16)
	revoked := make(map[mesh.PeerID]struct{}, 4)

	h.meshMu.Lock()
	mn := h.meshNode
	id := h.meshIdentity
	manifest := h.meshManifest
	for _, mapped := range h.meshDevicePeers {
		if !mapped.IsZero() {
			trusted[mapped] = struct{}{}
		}
	}
	h.meshMu.Unlock()

	if mn != nil && !mn.PeerID().IsZero() {
		trusted[mn.PeerID()] = struct{}{}
	}
	if id != nil && !id.PeerID.IsZero() {
		trusted[id.PeerID] = struct{}{}
	}
	if manifest != nil {
		for _, rp := range manifest.RevokedPeers() {
			if !rp.IsZero() {
				revoked[rp] = struct{}{}
			}
		}
	}

	h.lanesMu.RLock()
	cfg := h.cfg
	if cfg != nil {
		for _, dt := range cfg.HTTP.DeviceTokens {
			if dt.Revoked {
				continue
			}
			if raw := strings.TrimSpace(dt.PeerID); raw != "" {
				if parsed, err := mesh.ParsePeerID(raw); err == nil && !parsed.IsZero() {
					trusted[parsed] = struct{}{}
				}
			}
		}
		if cfg.Sync != nil {
			for _, sp := range cfg.Sync.Peers {
				if parsed, ok := extractMeshURLPeerID(sp.URL); ok && !parsed.IsZero() {
					trusted[parsed] = struct{}{}
				}
			}
		}
	}
	h.lanesMu.RUnlock()

	if h.store != nil {
		if raw := h.getClusterManifestMeta(); raw != "" {
			var cm cluster.ClusterManifest
			if json.Unmarshal([]byte(raw), &cm) == nil {
				revokedHostIDs := make(map[string]struct{}, len(cm.RevokedHostIDs))
				for _, rraw := range cm.RevokedHostIDs {
					rid := strings.TrimSpace(rraw)
					if rid == "" {
						continue
					}
					revokedHostIDs[rid] = struct{}{}
					if parsed, err := mesh.ParsePeerID(rid); err == nil && !parsed.IsZero() {
						revoked[parsed] = struct{}{}
					} else if rawKey, err := base64.StdEncoding.DecodeString(rid); err == nil && len(rawKey) == len(mesh.ZeroPeerID) {
						var pid mesh.PeerID
						copy(pid[:], rawKey)
						if !pid.IsZero() {
							revoked[pid] = struct{}{}
						}
					}
				}
				for _, host := range cm.Hosts {
					pk := strings.TrimSpace(host.PubKey)
					if pk == "" {
						continue
					}
					rawKey, err := base64.StdEncoding.DecodeString(pk)
					if err != nil || len(rawKey) != len(mesh.ZeroPeerID) {
						continue
					}
					var pid mesh.PeerID
					copy(pid[:], rawKey)
					if pid.IsZero() {
						continue
					}
					if _, isRev := revokedHostIDs[strings.TrimSpace(host.HostID)]; isRev {
						revoked[pid] = struct{}{}
						continue
					}
					if _, isRev := revoked[pid]; !isRev {
						trusted[pid] = struct{}{}
					}
				}
			}
		}
	}

	for rp := range revoked {
		delete(trusted, rp)
	}
	snap := &meshTrustSnapshot{trusted: trusted, revoked: revoked}
	h.meshTrustSnap.Store(snap)
	return snap
}

func (h *Hub) isMeshPeerTrusted(peer mesh.PeerID) bool {
	if h == nil || peer.IsZero() {
		return false
	}
	snap := h.loadMeshTrustSnapshot()
	if snap != nil {
		if _, revoked := snap.revoked[peer]; revoked {
			return false
		}
	}
	if fn := h.meshRevokedFnPtr.Load(); fn != nil && (*fn)(peer) {
		return false
	}
	if snap != nil {
		if _, ok := snap.trusted[peer]; ok {
			return true
		}
	}
	if h.nodes != nil && h.nodes.HasAnyMeshPeer() {
		for _, info := range h.nodes.List() {
			if raw := strings.TrimSpace(info.MeshPeerID); raw != "" {
				if parsed, err := mesh.ParsePeerID(raw); err == nil && parsed == peer {
					return true
				}
			}
		}
	}
	if fn := h.meshTrustedFnPtr.Load(); fn != nil && (*fn)(peer) {
		return true
	}
	return false
}
func (h *Hub) isMeshPeerRevoked(peer mesh.PeerID) bool {
	if h == nil || peer.IsZero() {
		return false
	}
	if snap := h.loadMeshTrustSnapshot(); snap != nil {
		if _, revoked := snap.revoked[peer]; revoked {
			return true
		}
	}
	if fn := h.meshRevokedFnPtr.Load(); fn != nil && (*fn)(peer) {
		return true
	}
	return false
}
var (
	meshDialRelayFn            = mesh.DialRelay
	meshStartRetryInitialDelay = 2 * time.Second
	meshStartRetryMaxDelay     = 60 * time.Second
)

func shouldPersistMeshListenPort(explicitListenAddr string, boundPort int) bool {
	return mesh.ShouldPersistMeshListenPort(explicitListenAddr, boundPort)
}

func (h *Hub) StartMesh() error {
	if h == nil {
		return errors.New("hub is nil")
	}
	if !h.ownsStateDir {
		return ErrHubInstanceLocked
	}
	if h.isClosed() {
		return ErrHubClosed
	}
	h.lanesMu.RLock()
	var meshCfg *config.MeshConfig
	if h.cfg != nil {
		meshCfg = h.cfg.Mesh
	}
	h.lanesMu.RUnlock()
	if !meshCfg.IsEnabled() {
		return nil
	}
	h.meshStartMu.Lock()
	defer h.meshStartMu.Unlock()
	h.meshMu.Lock()
	if h.meshClosed || h.isClosed() {
		h.meshMu.Unlock()
		return ErrHubClosed
	}
	if h.meshNode != nil {
		h.meshMu.Unlock()
		return nil
	}
	if h.meshManifest == nil {
		h.meshManifest = mesh.NewClusterManifest()
	}
	manifest := h.meshManifest
	h.meshMu.Unlock()
	stateDir := h.meshStateDir()
	if _, migErr := h.RunMeshMigration(); migErr != nil {
		log.Printf("[mesh] startup migration failed: %v", migErr)
		h.LogDiag("error", "mesh", fmt.Sprintf("mesh startup migration failed: %v", migErr), map[string]string{
			"err": migErr.Error(),
		})
	}
	var (
		id  *mesh.Identity
		err error
	)
	if stateDir != "" {
		id, err = mesh.LoadOrCreateIdentity(stateDir)
	} else {
		id, err = mesh.GenerateIdentity()
	}
	if err != nil {
		h.setMeshStartError(err)
		return fmt.Errorf("init mesh identity: %w", err)
	}
	evLog, openedEvLog := h.EventLog(), false
	if evLog == nil {
		evPath := ":memory:"
		if stateDir != "" {
			evPath = filepath.Join(stateDir, "eventlog.db")
		}
		if evLog, err = h.OpenEventLog(evPath, id.PrivateKey); err != nil {
			h.setMeshStartError(err)
			return fmt.Errorf("open mesh eventlog: %w", err)
		}
		openedEvLog = true
	}
	var relay mesh.RelayTransport
	if relayAddr := meshCfg.EffectiveRelayAddr(); relayAddr != "" {
		relayToken := meshCfg.EffectiveRelayToken()
		if relayToken == "" {
			relayToken = strings.TrimSpace(os.Getenv("PEBBLE_RELAY_TOKEN"))
		}
		rctx, rcancel := context.WithTimeout(context.Background(), 10*time.Second)
		rc, rerr := meshDialRelayFn(rctx, id.PeerID, relayAddr, relayToken)
		rcancel()
		if rerr != nil {
			h.setMeshStartError(rerr)
			return fmt.Errorf("connect mesh relay: %w", rerr)
		}
		relay = rc
	}
	explicitListenAddr := ""
	if meshCfg != nil {
		explicitListenAddr = strings.TrimSpace(meshCfg.ListenAddr)
	}
	var (
		udpConn    net.PacketConn
		listenAddr string
	)
	if explicitListenAddr == "" && stateDir != "" {
		preferredPort := 0
		if h.store != nil {
			if savedPort := strings.TrimSpace(h.store.GetMeta("mesh_listen_port")); savedPort != "" {
				if pnum, perr := strconv.Atoi(savedPort); perr == nil && pnum >= 1024 && pnum <= 65535 && pnum != 3789 {
					preferredPort = pnum
				}
			}
		}
		pc, lerr := mesh.ListenPersistentUDPPreferred(stateDir, "", preferredPort)
		if lerr != nil {
			if relay != nil {
				_ = relay.Close()
			}
			h.setMeshStartError(lerr)
			return fmt.Errorf("start mesh node: %w", lerr)
		}
		udpConn = pc
	} else {
		listenAddr = meshCfg.EffectiveListenAddr()
	}
	linuxFwmark := meshCfg.EffectiveLinuxFwmark()
	nodeCfg := mesh.NodeConfig{Identity: id, ListenAddr: listenAddr, PacketConn: udpConn, Relay: relay, Manifest: manifest, LinuxFwmark: linuxFwmark, IsRevoked: h.isMeshPeerRevoked, OnSlowStreamOpen: func(peer mesh.PeerID, kind mesh.StreamKind, dur time.Duration, openErr error) {
		fields := map[string]string{
			"method":     kind.String(),
			"peer":       peer.ShortString(),
			"durationMs": strconv.FormatInt(dur.Milliseconds(), 10),
		}
		if openErr != nil {
			fields["err"] = openErr.Error()
		}
		h.LogDiag("warn", "perf", fmt.Sprintf("slow_mesh_rpc %s (%dms)", kind.String(), dur.Milliseconds()), fields)
	}}
	tunnel.ApplyDefaultMeshQUICConfig(&nodeCfg)
	mn, err := mesh.NewNode(nodeCfg)
	if err != nil {
		if udpConn != nil {
			_ = udpConn.Close()
		}
		if relay != nil {
			_ = relay.Close()
		}
		h.setMeshStartError(err)
		return fmt.Errorf("start mesh node: %w", err)
	}
	listenPort := 0
	if la := mn.LocalAddr(); la != nil {
		if _, port, perr := net.SplitHostPort(la.String()); perr == nil {
			if pnum, nerr := strconv.Atoi(port); nerr == nil {
				listenPort = pnum
				if stateDir != "" && h.store != nil && shouldPersistMeshListenPort(explicitListenAddr, pnum) {
					_ = h.store.SetMeta("mesh_listen_port", port)
				}
			}
		}
	}
	appliedFwmark := linuxFwmark
	if fwErr := mn.LinuxFwmarkError(); fwErr != "" {
		appliedFwmark = 0
		log.Printf("[mesh] linux fwmark 0x%x failed (requires CAP_NET_ADMIN): %s", linuxFwmark, fwErr)
		h.LogDiag("warn", "mesh", fmt.Sprintf("linux fwmark 0x%x failed: %s", linuxFwmark, fwErr), map[string]string{"fwmark": fmt.Sprintf("0x%x", linuxFwmark)})
	}
	ipv6Warnings := mesh.DiagnoseIPv6DirectEgress(listenPort, appliedFwmark)
	for _, w := range ipv6Warnings {
		level := w.Severity
		if level != "info" {
			level = "warn"
		}
		if w.FixCommand != "" {
			log.Printf("[mesh] ipv6 direct warning [%s]: %s (fix: %s)", w.Code, w.Summary, strings.ReplaceAll(w.FixCommand, "\n", " | "))
		} else {
			log.Printf("[mesh] ipv6 direct warning [%s]: %s", w.Code, w.Summary)
		}
		h.LogDiag(level, "mesh", fmt.Sprintf("ipv6_direct_warning %s: %s", w.Code, w.Summary), map[string]string{"code": w.Code, "severity": level, "fix": w.FixCommand})
	}
	ms, err := eventlog.NewMeshSync(
		mn, evLog,
		eventlog.WithPeerAuthorizer(h.isMeshPeerTrusted),
		eventlog.WithGitPackAuthorizer(h.authorizeMeshGitPack),
		eventlog.WithSyncErrorHandler(func(kind mesh.StreamKind, peer mesh.PeerID, serr error) {
			if serr == nil || errors.Is(serr, context.Canceled) {
				return
			}
			peerHex := peer.String()
			if len(peerHex) > 12 {
				peerHex = peerHex[:12]
			}
			log.Printf("[mesh] sync stream kind=%d peer=%s failed: %v", kind, peerHex, serr)
			h.LogDiag("warn", "mesh", fmt.Sprintf("sync stream kind=%d peer=%s failed: %v", kind, peerHex, serr), map[string]string{
				"kind": strconv.Itoa(int(kind)),
				"peer": peerHex,
			})
		}),
		eventlog.WithEventSyncHook(func(peer mesh.PeerID, stats eventlog.ReconcileStats) {
			if stats.Received > 0 {
				needSched, needEmbed, needPush, needTrash := classifyMeshEventSyncStreams(stats)
				if len(stats.ReceivedEvents) == 0 {
					h.invalidateBotHostAffinityCache("")
				} else {
					for _, ev := range stats.ReceivedEvents {
						if strings.HasPrefix(ev.StreamID, botHostAffinityStreamPrefix) {
							h.invalidateBotHostAffinityCache(strings.TrimPrefix(ev.StreamID, botHostAffinityStreamPrefix))
						}
					}
				}
				if needSched {
					h.invalidateMeshScheduleCache()
					_ = h.MeshDeviceScheduleSnapshot()
				}
				if needEmbed {
					h.invalidateMeshEmbedPolicyCache()
					h.ReconcileMeshEmbeddingPolicy()
				}
				if needPush {
					h.SyncMeshPushDevicesFromStats(context.Background(), stats)
				}
				if hasMeshQuotaAlertStateEvents(stats) {
					h.SyncMeshQuotaAlertStateFromStats(context.Background(), stats)
				}
				if hasMeshBotReadStateEvents(stats) {
					h.SyncMeshBotReadStateFromStats(context.Background(), stats)
				}
				if hasMeshComposerPredictionEvents(stats) {
					h.SyncMeshComposerPredictionsFromStats(context.Background(), stats)
				}
				if hasMeshPinnedArtifactEvents(stats) {
					h.SyncMeshPinnedArtifactsFromStats(context.Background(), stats)
				}
				if hasMeshLedgerEvents(stats) {
					h.SyncMeshLedgerFromStats(context.Background(), stats)
				}
				if needTrash {
					h.SyncMeshBotTrashFromStats(context.Background(), stats)
				}
				h.notifyMeshEventSync(peer, stats)
			}
			h.signalClusterReconciled()
		}),
	)
	if err != nil {
		if _ = mn.Close(); relay != nil {
			_ = relay.Close()
		}
		h.setMeshStartError(err)
		return fmt.Errorf("mount mesh eventlog sync: %w", err)
	}
	sshSrv, err := mesh.NewSSHServer(id, h.authorizeMeshSSH)
	if err != nil {
		ms.Close()
		if _ = mn.Close(); relay != nil {
			_ = relay.Close()
		}
		h.setMeshStartError(err)
		return fmt.Errorf("init embedded mesh ssh: %w", err)
	}
	sshSrv.AttachToNode(mn)
	turnSrv := execplane.NewMeshTurnServer(h.ExecPlane().Local(), h.authorizeMeshAgentTurn)
	turnSrv.SetAttachmentMaterializer(h.MaterializeRemoteMeshAttachments)
	turnSrv.AttachToNode(mn)
	embedSrv := execplane.NewMeshEmbedServer(h.serveLocalMeshEmbed, h.authorizeMeshEmbedding)
	embedSrv.AttachToNode(mn)
	taskTraceSrv := newMeshTaskTraceServer(h)
	taskTraceSrv.AttachToNode(mn)
	diagLogSrv := newMeshDiagLogServer(h)
	diagLogSrv.AttachToNode(mn)
	projectRPCSrv := newMeshProjectRPCServer(h)
	projectRPCSrv.AttachToNode(mn)
	var hooks []func(*mesh.Node)
	h.meshMu.Lock()
	if h.meshClosed || h.isClosed() || h.meshNode != nil {
		wasClosed := h.meshClosed || h.isClosed()
		h.meshMu.Unlock()
		projectRPCSrv.Close()
		diagLogSrv.Close()
		taskTraceSrv.Close()
		embedSrv.Close()
		turnSrv.Close()
		sshSrv.Close()
		ms.Close()
		if _ = mn.Close(); relay != nil {
			_ = relay.Close()
		}
		if wasClosed && openedEvLog && evLog != nil {
			_ = evLog.Close()
		}
		if wasClosed {
			return ErrHubClosed
		}
		return nil
	}
	h.meshIdentity, h.meshNode, h.meshSync, h.meshSSH, h.meshTurnSrv, h.meshEmbedSrv, h.meshTaskTraceSrv, h.meshDiagLogSrv, h.meshProjectRPCSrv, h.meshRelay, h.meshErr, h.meshIPv6Warnings = id, mn, ms, sshSrv, turnSrv, embedSrv, taskTraceSrv, diagLogSrv, projectRPCSrv, relay, "", ipv6Warnings
	retryCancel := h.meshRetryCancel
	h.meshRetryCancel = nil
	if len(h.meshReadyHooks) > 0 {
		hooks = make([]func(*mesh.Node), len(h.meshReadyHooks))
		copy(hooks, h.meshReadyHooks)
		h.meshReadyHooks = nil
	}
	h.meshMu.Unlock()
	if retryCancel != nil {
		retryCancel()
	}
	h.rebuildMeshTrustSnapshot()
	for _, fn := range hooks {
		fn(mn)
	}
	_ = h.MeshDeviceScheduleSnapshot()
	h.ReconcileMeshEmbeddingPolicy()
	h.SyncMeshBotTrash(context.Background())
	h.SyncMeshBotReadState(context.Background())
	h.SyncMeshComposerPredictions(context.Background())
	h.SyncMeshPinnedArtifacts(context.Background())
	if bridge := h.EventLogBridge(); bridge != nil {
		_, _ = bridge.ReplayCompactionBlocks(context.Background(), "", eventlog.HLC{}, 0)
	}
	h.SyncMeshLedger(context.Background())
	addrStr := ""
	if la := mn.LocalAddr(); la != nil {
		addrStr = la.String()
	}
	if relay != nil {
		log.Printf("[mesh] started peer=%s listen=%s relay=%s", id.PeerID.ShortString(), addrStr, relay.URL())
	} else {
		log.Printf("[mesh] started peer=%s listen=%s", id.PeerID.ShortString(), addrStr)
	}
	return nil
}
func meshStartRetryBackoff(attempt int) time.Duration {
	base := meshStartRetryInitialDelay
	if base <= 0 {
		base = 2 * time.Second
	}
	maxDelay := meshStartRetryMaxDelay
	if maxDelay <= 0 {
		maxDelay = 60 * time.Second
	}
	shift := attempt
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

// scheduleMeshStartRetry launches a single background retry loop with
// exponential backoff when initial Mesh startup fails (e.g. relay unreachable
// at boot) so the node self-heals instead of staying permanently disconnected.
func (h *Hub) scheduleMeshStartRetry() {
	if h == nil || !h.ownsStateDir || h.isClosed() {
		return
	}
	h.lanesMu.RLock()
	enabled := h.cfg != nil && h.cfg.Mesh != nil && h.cfg.Mesh.IsEnabled()
	h.lanesMu.RUnlock()
	if !enabled {
		return
	}
	h.meshMu.Lock()
	if h.meshClosed || h.meshNode != nil || h.meshRetryCancel != nil {
		h.meshMu.Unlock()
		return
	}
	baseCtx := h.bgCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	rctx, rcancel := context.WithCancel(baseCtx)
	h.meshRetryCancel = rcancel
	h.meshMu.Unlock()

	h.GoBackground(func() {
		defer func() {
			rcancel()
			h.meshMu.Lock()
			if h.meshRetryCancel != nil {
				h.meshRetryCancel = nil
			}
			h.meshMu.Unlock()
		}()
		for attempt := 0; ; attempt++ {
			delay := meshStartRetryBackoff(attempt)
			timer := time.NewTimer(delay)
			select {
			case <-rctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			if h.isClosed() || h.MeshNode() != nil {
				return
			}
			h.lanesMu.RLock()
			stillEnabled := h.cfg != nil && h.cfg.Mesh != nil && h.cfg.Mesh.IsEnabled()
			h.lanesMu.RUnlock()
			if !stillEnabled {
				return
			}
			if err := h.StartMesh(); err != nil {
				if errors.Is(err, ErrHubClosed) || errors.Is(err, ErrHubInstanceLocked) {
					return
				}
				log.Printf("[mesh] background startup retry %d failed (next in %s): %v", attempt+1, meshStartRetryBackoff(attempt+1), err)
				continue
			}
			log.Printf("[mesh] background startup recovered after %d retry attempt(s)", attempt+1)
			h.LogDiag("info", "mesh", fmt.Sprintf("Mesh recovered after %d startup retry attempt(s)", attempt+1), map[string]string{
				"attempts": strconv.Itoa(attempt + 1),
			})
			return
		}
	})
}

func (h *Hub) setMeshStartError(err error) {
	if h == nil || err == nil {
		return
	}
	h.meshMu.Lock()
	h.meshErr = err.Error()
	h.meshMu.Unlock()
	h.LogDiag("error", "mesh", fmt.Sprintf("Mesh start failed: %v", err), map[string]string{
		"err": err.Error(),
	})
}

var (
	emptyMeshStringSlice = []string{}
	meshKEXName          = mesh.CurveIDName(tls.X25519MLKEM768)
	meshIdentityAuthName = "Ed25519+" + strings.ToUpper(mesh.PQSignatureAlgorithm)
)

func (h *Hub) MeshStatus() MeshStatus {
	st := MeshStatus{ListenAddrs: emptyMeshStringSlice, ConnectedPeers: emptyMeshStringSlice}
	if h == nil {
		return st
	}
	h.lanesMu.RLock()
	var relayAddr string
	if h.cfg != nil && h.cfg.Mesh != nil {
		relayAddr = h.cfg.Mesh.EffectiveRelayAddr()
	}
	h.lanesMu.RUnlock()
	st.RelayAddr = relayAddr
	h.meshMu.Lock()
	mn, meshErr, ipv6Warnings := h.meshNode, h.meshErr, append([]mesh.IPv6DirectWarning(nil), h.meshIPv6Warnings...)
	h.meshMu.Unlock()
	if evLog := h.EventLog(); evLog != nil {
		if count, err := evLog.CountEvents(context.Background()); err == nil {
			st.EventLogCount = count
		}
	}
	if mn == nil {
		st.Error = meshErr
		return st
	}
	st.Enabled = true
	st.MeshID = h.GenesisMeshID()
	st.PeerID = mn.PeerIDString()
	st.Link = mn.Link()
	st.TailcatAddr = mn.AdvertisedTailcatAddr()
	st.Security = &MeshSecurityStatus{KEX: meshKEXName, PostQuantumKEX: true, IdentityAuth: meshIdentityAuthName, PQPubKeyFingerprint: mn.PQPublicKeyFingerprint()}
	st.LinuxFwmark = mn.LinuxFwmark()
	st.LinuxFwmarkError = mn.LinuxFwmarkError()
	ts := mn.TransportStats()
	st.Transport = &ts
	if len(ipv6Warnings) > 0 {
		st.IPv6DirectWarnings = ipv6Warnings
	}
	if staticAddrs := mn.StaticListenAddrs(); len(staticAddrs) > 0 {
		st.ListenAddrs = staticAddrs
	} else if la := mn.LocalAddr(); la != nil {
		if raw := strings.TrimSpace(la.String()); raw != "" {
			var addrs []string
			if host, port, err := net.SplitHostPort(raw); err == nil && port != "" {
				h := strings.Trim(strings.TrimSpace(host), "[]")
				ip := net.ParseIP(h)
				if h == "" || h == "0.0.0.0" || h == "::" || (ip != nil && ip.IsUnspecified()) {
					for _, lanIP := range mesh.CollectLANIPv4s() {
						addrs = append(addrs, net.JoinHostPort(lanIP.String(), port))
					}
					for _, pubV6 := range mesh.CollectPublicIPv6s() {
						addrs = append(addrs, net.JoinHostPort(pubV6.String(), port))
					}
				}
			}
			if len(addrs) == 0 {
				st.ListenAddrs = []string{raw}
			} else {
				st.ListenAddrs = addrs
			}
		}
	}
	if peers := mn.ConnectedPeers(); len(peers) > 0 {
		st.ConnectedPeers = make([]string, 0, len(peers))
		for _, p := range peers {
			st.ConnectedPeers = append(st.ConnectedPeers, p.String())
		}
		sort.Strings(st.ConnectedPeers)
	}
	return st
}

// SyncConfigSnapshot returns a deep copy of the hub's current SyncConfig
// guarded by lanesMu so concurrent readers (such as syncer.Status and peer
// resolution) do not race with LeaveMeshNetwork or other sync config mutations.
func (h *Hub) SyncConfigSnapshot() *config.SyncConfig {
	if h == nil {
		return nil
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	if h.cfg == nil {
		return nil
	}
	return cloneSyncConfig(h.cfg.Sync)
}

type MeshLeaveResult struct {
	DisconnectedPeers    int `json:"disconnectedPeers"`
	RemovedSyncPeers     int `json:"removedSyncPeers"`
	RemovedNodes         int `json:"removedNodes"`
	RemovedMobileClients int `json:"removedMobileClients"`
}

// GenesisMeshID returns this node's immutable genesis meshId.
// Precedence:
//  1. Configured mesh.meshId (set on `pebble init`, `pebble join`, or adoption).
//  2. Persisted state meta `mesh_id`.
//  3. Legacy seed fallback from local PeerID (or HostID), lazily persisted to
//     state meta so existing clusters keep their exact current meshId and
//     mesh-profiles/<oldMeshId>/ backups stay valid.
//
// Membership changes (adding/removing peers) never mutate this value; use
// ClusterFingerprint() for membership-set equality / split-brain detection.
func (h *Hub) GenesisMeshID() string {
	if h == nil {
		return ""
	}
	h.lanesMu.RLock()
	var cfgMeshID string
	if h.cfg != nil && h.cfg.Mesh != nil {
		cfgMeshID = h.cfg.Mesh.EffectiveMeshID()
	}
	h.lanesMu.RUnlock()
	if cfgMeshID != "" {
		if clean, err := mesh.SanitizeProfileID(cfgMeshID); err == nil && clean != "" {
			if h.store != nil && strings.TrimSpace(h.store.GetMeta(GenesisMeshIDMetaKey)) == "" {
				_ = h.store.SetMeta(GenesisMeshIDMetaKey, clean)
			}
			return clean
		}
	}
	if h.store != nil {
		if stored := strings.TrimSpace(h.store.GetMeta(GenesisMeshIDMetaKey)); stored != "" {
			if clean, err := mesh.SanitizeProfileID(stored); err == nil && clean != "" {
				return clean
			}
		}
	}
	var seed string
	if mn := h.MeshNode(); mn != nil {
		if pid := mn.PeerID(); !pid.IsZero() {
			seed = pid.String()
		}
	}
	if seed == "" {
		seed = strings.TrimSpace(h.HostID())
	}
	derived := mesh.MeshIDFromSeed(seed)
	if derived != "" && h.store != nil {
		if clean, err := mesh.SanitizeProfileID(derived); err == nil && clean != "" {
			_ = h.store.SetMeta(GenesisMeshIDMetaKey, clean)
			return clean
		}
	}
	return derived
}

// SetGenesisMeshID validates and persists an adopted genesis meshId (used when
// joining an existing cluster via QR/invite, direction="pull" approval, or
// cluster join).
func (h *Hub) SetGenesisMeshID(raw string) (string, error) {
	if h == nil {
		return "", errors.New("hub is nil")
	}
	clean, err := mesh.SanitizeProfileID(strings.TrimSpace(raw))
	if err != nil {
		return "", err
	}
	if h.store != nil {
		if err := h.store.SetMeta(GenesisMeshIDMetaKey, clean); err != nil {
			return "", err
		}
		_ = h.store.SetMeta(GenesisMeshIDAutoConvergedMetaKey, "")
	}
	h.lanesMu.Lock()
	var cfgPath string
	if h.cfg != nil {
		if h.cfg.Mesh == nil {
			h.cfg.Mesh = &config.MeshConfig{}
		}
		h.cfg.Mesh.MeshID = clean
		cfgPath = strings.TrimSpace(h.cfg.ConfigPath)
	}
	h.lanesMu.Unlock()
	if cfgPath != "" {
		_ = h.cfgPersist.updateRawNoSync(h.cfg, func(rawCfg *config.HubConfig) error {
			if rawCfg.Mesh == nil {
				rawCfg.Mesh = &config.MeshConfig{}
			}
			rawCfg.Mesh.MeshID = clean
			return nil
		})
	}
	return clean, nil
}

// GenesisMeshIDWithAuthority returns this node's genesis meshId along with
// whether it was explicitly configured or adopted via join/enroll (as opposed
// to lazily derived from the node's own identity or auto-converged from legacy
// peer sync).
func (h *Hub) GenesisMeshIDWithAuthority() (string, bool) {
	if h == nil {
		return "", false
	}
	id := h.GenesisMeshID()
	if id == "" {
		return "", false
	}
	h.lanesMu.RLock()
	cfgExplicit := h.cfg != nil && h.cfg.Mesh != nil && h.cfg.Mesh.EffectiveMeshID() != ""
	h.lanesMu.RUnlock()
	if !cfgExplicit {
		return id, false
	}
	if h.store != nil && strings.TrimSpace(h.store.GetMeta(GenesisMeshIDAutoConvergedMetaKey)) == "1" {
		return id, false
	}
	return id, true
}

// ConvergeLegacyMeshID reconciles a legacy node's self-derived meshId with an
// authenticated sync peer's meshId. Explicitly configured/joined nodes are
// never overwritten; legacy self-derived nodes adopt any explicit peer's meshId
// immediately, or deterministically converge to the lexicographically smallest
// meshId when both peers are legacy self-derived.
func (h *Hub) ConvergeLegacyMeshID(peerMeshID string, peerExplicit bool) (string, bool) {
	if h == nil {
		return "", false
	}
	peerClean, err := mesh.SanitizeProfileID(strings.TrimSpace(peerMeshID))
	if err != nil || peerClean == "" {
		return "", false
	}
	localID, localExplicit := h.GenesisMeshIDWithAuthority()
	if localExplicit {
		return localID, false
	}
	if peerClean == localID {
		if peerExplicit {
			if adopted, err := h.SetGenesisMeshID(peerClean); err == nil {
				return adopted, true
			}
		}
		return localID, false
	}
	if peerExplicit {
		if adopted, err := h.SetGenesisMeshID(peerClean); err == nil {
			return adopted, true
		}
		return localID, false
	}
	// Both nodes are legacy non-explicit: converge via commutative, associative,
	// idempotent min(localID, peerClean) so all peers reach the same meshId
	// regardless of sync order.
	if localID != "" && peerClean >= localID {
		return localID, false
	}
	if h.store != nil {
		if err := h.store.SetMeta(GenesisMeshIDMetaKey, peerClean); err != nil {
			return localID, false
		}
		_ = h.store.SetMeta(GenesisMeshIDAutoConvergedMetaKey, "1")
	}
	h.lanesMu.Lock()
	var cfgPath string
	if h.cfg != nil {
		if h.cfg.Mesh == nil {
			h.cfg.Mesh = &config.MeshConfig{}
		}
		h.cfg.Mesh.MeshID = peerClean
		cfgPath = strings.TrimSpace(h.cfg.ConfigPath)
	}
	h.lanesMu.Unlock()
	if cfgPath != "" {
		_ = h.cfgPersist.updateRawNoSync(h.cfg, func(rawCfg *config.HubConfig) error {
			if rawCfg.Mesh == nil {
				rawCfg.Mesh = &config.MeshConfig{}
			}
			rawCfg.Mesh.MeshID = peerClean
			return nil
		})
	}
	return peerClean, true
}

// DeviceTokensSnapshot returns a copy of the hub's configured device tokens.
func (h *Hub) DeviceTokensSnapshot() []config.DeviceTokenConfig {
	snap, _ := h.DeviceTokensSnapshotWithGen()
	return snap
}

// DeviceTokensSnapshotWithGen returns a copy of the hub's configured device
// tokens paired with a monotonically increasing generation (>= 1 when h != nil)
// so callers can ignore stale out-of-order snapshots under concurrent updates.
func (h *Hub) DeviceTokensSnapshotWithGen() ([]config.DeviceTokenConfig, uint64) {
	if h == nil {
		return nil, 0
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	gen := h.deviceTokensGen + 1
	if h.cfg == nil || len(h.cfg.HTTP.DeviceTokens) == 0 {
		return nil, gen
	}
	return append([]config.DeviceTokenConfig(nil), h.cfg.HTTP.DeviceTokens...), gen
}

// ClearGenesisMeshID clears the persisted genesis meshId (used on leave so a
// newly-standalone node derives a fresh standalone genesis ID).
func (h *Hub) ClearGenesisMeshID() {
	if h == nil {
		return
	}
	if h.store != nil {
		_ = h.store.SetMeta(GenesisMeshIDMetaKey, "")
		_ = h.store.SetMeta(GenesisMeshIDAutoConvergedMetaKey, "")
	}
	h.lanesMu.Lock()
	var cfgPath string
	if h.cfg != nil && h.cfg.Mesh != nil {
		h.cfg.Mesh.MeshID = ""
		cfgPath = strings.TrimSpace(h.cfg.ConfigPath)
	}
	h.lanesMu.Unlock()
	if cfgPath != "" {
		_ = h.cfgPersist.updateRawNoSync(h.cfg, func(rawCfg *config.HubConfig) error {
			if rawCfg.Mesh != nil {
				rawCfg.Mesh.MeshID = ""
			}
			return nil
		})
	}
}

func (h *Hub) LeaveMeshNetwork() (MeshLeaveResult, error) {
	var res MeshLeaveResult
	if h == nil {
		return res, errors.New("hub is nil")
	}
	h.meshMu.Lock()
	mn := h.meshNode
	manifest := h.meshManifest
	if len(h.meshDevicePeers) > 0 {
		h.meshDevicePeers = nil
	}
	h.meshMu.Unlock()
	if manifest != nil {
		manifest.Clear()
	}
	if mn != nil {
		cleared := mn.ClearPeers()
		res.DisconnectedPeers = len(cleared)
	}
	if h.nodes != nil {
		removedNodes := h.nodes.ClearAll()
		res.RemovedNodes = len(removedNodes)
	}
	var syncDirty, meshDirty bool
	h.lanesMu.Lock()
	if h.cfg != nil {
		if sc := h.cfg.Sync; sc != nil {
			res.RemovedSyncPeers = len(sc.Peers)
			if res.RemovedSyncPeers == 0 && strings.TrimSpace(sc.PeerURL) != "" {
				res.RemovedSyncPeers = 1
			}
			syncDirty = len(sc.Peers) > 0 ||
				strings.TrimSpace(sc.PeerURL) != "" ||
				strings.TrimSpace(sc.PeerToken) != "" ||
				strings.TrimSpace(sc.ClusterName) != "" ||
				strings.TrimSpace(sc.Role) != "" ||
				sc.Priority != 0
		}
		if mc := h.cfg.Mesh; mc != nil {
			meshDirty = len(mc.DeviceOrder) > 0 ||
				len(mc.OnDemandDevices) > 0 ||
				strings.TrimSpace(mc.DeviceOrderUpdatedAt) != "" ||
				strings.TrimSpace(mc.MeshID) != ""
		}
		if syncDirty || meshDirty {
			var prevSync *config.SyncConfig
			var prevMesh *config.MeshConfig
			if syncDirty {
				prevSync = cloneSyncConfig(h.cfg.Sync)
				h.cfg.Sync.Peers = nil
				h.cfg.Sync.PeerURL = ""
				h.cfg.Sync.PeerToken = ""
				h.cfg.Sync.ClusterName = ""
				h.cfg.Sync.Role = ""
				h.cfg.Sync.Priority = 0
			}
			if meshDirty {
				prevMesh = config.CloneMeshConfig(h.cfg.Mesh)
				h.cfg.Mesh.MeshID = ""
				h.cfg.Mesh.DeviceOrder = nil
				h.cfg.Mesh.OnDemandDevices = nil
				h.cfg.Mesh.DeviceOrderUpdatedAt = ""
			}
			if strings.TrimSpace(h.cfg.ConfigPath) != "" {
				err := h.cfgPersist.updateRawNoSync(h.cfg, func(raw *config.HubConfig) error {
					if syncDirty {
						if raw.Sync == nil {
							raw.Sync = &config.SyncConfig{}
						}
						raw.Sync.Peers = nil
						raw.Sync.PeerURL = ""
						raw.Sync.PeerToken = ""
						raw.Sync.ClusterName = ""
						raw.Sync.Role = ""
						raw.Sync.Priority = 0
					}
					if meshDirty {
						if raw.Mesh == nil {
							raw.Mesh = &config.MeshConfig{}
						}
						raw.Mesh.MeshID = ""
						raw.Mesh.DeviceOrder = nil
						raw.Mesh.OnDemandDevices = nil
						raw.Mesh.DeviceOrderUpdatedAt = ""
					}
					return nil
				})
				if errors.Is(err, os.ErrNotExist) {
					_, err = config.SaveLocal(h.cfg)
				}
				if err != nil {
					if syncDirty {
						h.cfg.Sync = prevSync
					}
					if meshDirty {
						h.cfg.Mesh = prevMesh
					}
					h.lanesMu.Unlock()
					return res, fmt.Errorf("save mesh/sync config: %w", err)
				}
			}
		}
	}
	h.lanesMu.Unlock()
	var clearedMeta bool
	evLog := h.EventLog()
	alreadyChanged := meshDirty || syncDirty || res.DisconnectedPeers > 0 || res.RemovedNodes > 0
	var evDone chan struct{}
	if alreadyChanged && evLog != nil {
		evDone = make(chan struct{})
		go func() {
			defer close(evDone)
			emptySched := MeshDeviceSchedule{
				DeviceOrder:     emptyMeshStringSlice,
				OnDemandDevices: emptyMeshStringSlice,
				UpdatedAt:       time.Now().UTC().Format(time.RFC3339Nano),
			}
			if payload, err := json.Marshal(emptySched); err == nil {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				_, _ = evLog.AppendLocal(ctx, meshDeviceScheduleStreamID, meshDeviceScheduleEventKind, payload)
				cancel()
			}
		}()
	}
	if h.store != nil {
		removedPush, didClearMeta, _ := h.store.ClearMeshNetworkState(cluster.ManifestMetaKey, cluster.LegacyManifestMetaKey)
		res.RemovedMobileClients = removedPush
		clearedMeta = didClearMeta
	}
	if evDone != nil {
		<-evDone
	} else if (res.RemovedMobileClients > 0 || clearedMeta) && evLog != nil {
		emptySched := MeshDeviceSchedule{
			DeviceOrder:     emptyMeshStringSlice,
			OnDemandDevices: emptyMeshStringSlice,
			UpdatedAt:       time.Now().UTC().Format(time.RFC3339Nano),
		}
		if payload, err := json.Marshal(emptySched); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_, _ = evLog.AppendLocal(ctx, meshDeviceScheduleStreamID, meshDeviceScheduleEventKind, payload)
			cancel()
		}
	}
	return res, nil
}
func (h *Hub) closeMesh() {
	if h == nil {
		return
	}
	h.meshMu.Lock()
	if h.meshClosed {
		h.meshMu.Unlock()
		return
	}
	h.meshClosed = true
	retryCancel := h.meshRetryCancel
	ms, sshSrv, turnSrv, embedSrv, taskTraceSrv, diagLogSrv, projectRPCSrv, mn, relay := h.meshSync, h.meshSSH, h.meshTurnSrv, h.meshEmbedSrv, h.meshTaskTraceSrv, h.meshDiagLogSrv, h.meshProjectRPCSrv, h.meshNode, h.meshRelay
	h.meshRetryCancel, h.meshSync, h.meshSSH, h.meshTurnSrv, h.meshEmbedSrv, h.meshTaskTraceSrv, h.meshDiagLogSrv, h.meshProjectRPCSrv, h.meshNode, h.meshRelay, h.meshDevicePeers, h.meshReadyHooks = nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil
	h.meshMu.Unlock()
	if retryCancel != nil {
		retryCancel()
	}
	h.rebuildMeshTrustSnapshot()
	if projectRPCSrv != nil {
		projectRPCSrv.Close()
	}
	if diagLogSrv != nil {
		diagLogSrv.Close()
	}
	if taskTraceSrv != nil {
		taskTraceSrv.Close()
	}
	if embedSrv != nil {
		embedSrv.Close()
	}
	if turnSrv != nil {
		turnSrv.Close()
	}
	if ms != nil {
		ms.Close()
	}
	if sshSrv != nil {
		_ = sshSrv.Close()
	}
	if mn != nil {
		_ = mn.Close()
	}
	if relay != nil {
		_ = relay.Close()
	}
}
func expandMeshWorkspacePath(raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		return ""
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if p == "~" {
				p = home
			} else {
				p = filepath.Join(home, p[2:])
			}
		}
	}
	return p
}
func resolveExistingDir(raw string) (string, error) {
	p := expandMeshWorkspacePath(raw)
	if p == "" {
		return "", errors.New("workspace path is empty")
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	realPath, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	if st, err := os.Stat(realPath); err != nil || !st.IsDir() {
		return "", errors.New("workspace path is not an accessible directory")
	}
	return realPath, nil
}
func (h *Hub) localMeshNodePermissions() (tier string, perms []string, explicitPerms bool) {
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	if h.cfg == nil || h.cfg.Node == nil {
		return protocol.PeerPriorityStandard, nil, false
	}
	if tier = h.cfg.Node.EffectivePriorityTier(); h.cfg.Node.Permissions == nil {
		return tier, nil, false
	}
	out := make([]string, len(h.cfg.Node.Permissions))
	copy(out, h.cfg.Node.Permissions)
	return tier, out, true
}
func resolveDefaultUnrestrictedMeshDir() (string, error) {
	if home := userHomeDirBestEffort(); home != "" && !protocol.IsFilesystemRoot(home) {
		if dir, err := resolveExistingDir(home); err == nil && !protocol.IsFilesystemRoot(dir) {
			return dir, nil
		}
	}
	if tmp := strings.TrimSpace(os.TempDir()); tmp != "" {
		if dir, err := resolveExistingDir(tmp); err == nil && !protocol.IsFilesystemRoot(dir) {
			return dir, nil
		}
	}
	return "", errors.New("no accessible default directory available")
}
func (h *Hub) authorizeMeshWorkspace(peer mesh.PeerID, requested string) (string, string, []string, bool, error) {
	return h.authorizeMeshWorkspaceWithMode(peer, requested, "", "", true)
}
func (h *Hub) authorizeMeshWorkspaceForTask(peer mesh.PeerID, requested, taskID string) (string, string, []string, bool, error) {
	return h.authorizeMeshWorkspaceWithMode(peer, requested, taskID, "", true)
}
func (h *Hub) authorizeMeshWorkspaceWithMode(peer mesh.PeerID, requested, taskID, requestedPermMode string, consumeTempGrant bool) (string, string, []string, bool, error) {
	if peer.IsZero() {
		return "", "", nil, false, errors.New("missing authenticated mesh peer identity")
	}
	if h.isMeshPeerRevoked(peer) {
		return "", "", nil, false, fmt.Errorf("peer %s is revoked", peer.ShortString())
	}
	if !h.isMeshPeerTrusted(peer) {
		return "", "", nil, false, fmt.Errorf("%w: mesh peer %s is not paired or trusted", ErrMeshPolicyDenied, peer.ShortString())
	}
	tier, perms, explicitPerms := h.localMeshNodePermissions()
	if tier == protocol.PeerPriorityClientOnly {
		return "", "", nil, false, errors.New("client_only peer does not permit workspace execution or access")
	}
	effectiveMode := node.IntersectPermissionMode(requestedPermMode, h.localNodeMaxPermissionMode())
	enforceWhitelist := h.RestrictWorkspaces() || effectiveMode == config.PermissionModeAsk
	workspaces := h.snapshotLocalWorkspaces()
	reqWS := strings.TrimSpace(requested)
	if reqWS == "" {
		if len(workspaces) == 0 {
			if !enforceWhitelist {
				dir, derr := resolveDefaultUnrestrictedMeshDir()
				if derr != nil {
					return "", "", nil, false, derr
				}
				return dir, dir, perms, explicitPerms, nil
			}
			return "", "", nil, false, &protocol.WorkspaceNotAuthorizedError{
				Reason:  "no_authorized_workspaces",
				Message: "no authorized workspaces configured",
			}
		}
		for _, ws := range workspaces {
			if dir, err := resolveExistingDir(ws.Path); err == nil {
				return dir, dir, perms, explicitPerms, nil
			}
		}
		return "", "", nil, false, errors.New("no accessible authorized workspace available")
	}
	// 1. Direct match by workspace ID, ProjectID, or Name (when no path traversal segment).
	if !protocol.HasDotDotSegment(reqWS) {
		for _, ws := range workspaces {
			wsID, wsProj, wsName := strings.TrimSpace(ws.ID), strings.TrimSpace(ws.ProjectID), strings.TrimSpace(ws.Name)
			if (wsID != "" && wsID == reqWS) || (wsProj != "" && wsProj == reqWS) || (wsName != "" && strings.EqualFold(wsName, reqWS)) {
				wsExpanded := expandMeshWorkspacePath(ws.Path)
				if wsReal, err := protocol.ResolvePathFollowingSymlinks(wsExpanded); err == nil && wsReal != "" {
					return wsReal, wsReal, perms, explicitPerms, nil
				}
			}
		}
	}
	// 2. Path-based authorization: reject ".." traversal, relative paths, and filesystem root strictly.
	if protocol.HasDotDotSegment(reqWS) {
		return "", "", nil, false, fmt.Errorf("workspace path %q contains invalid path traversal segment", reqWS)
	}
	expanded := expandMeshWorkspacePath(reqWS)
	if !filepath.IsAbs(expanded) {
		return "", "", nil, false, fmt.Errorf("workspace path %q must be an absolute path or authorized workspace id", reqWS)
	}
	cleanCand := filepath.Clean(expanded)
	if protocol.IsFilesystemRoot(cleanCand) {
		return "", "", nil, false, fmt.Errorf("workspace path %q cannot be a filesystem root", reqWS)
	}
	reqReal, err := protocol.ResolvePathFollowingSymlinks(cleanCand)
	if err != nil {
		return "", "", nil, false, fmt.Errorf("workspace path %q cannot be resolved: %w", reqWS, err)
	}
	if protocol.IsFilesystemRoot(reqReal) {
		return "", "", nil, false, fmt.Errorf("workspace path %q resolves to a filesystem root", reqWS)
	}
	bestRoot := ""
	symlinkEscape := false
	for _, ws := range workspaces {
		wsExpanded := expandMeshWorkspacePath(ws.Path)
		if strings.TrimSpace(wsExpanded) == "" {
			continue
		}
		wsClean := filepath.Clean(wsExpanded)
		wsReal, werr := protocol.ResolvePathFollowingSymlinks(wsClean)
		if werr != nil || wsReal == "" {
			continue
		}
		if protocol.IsSubpath(wsReal, reqReal) {
			if len(wsReal) > len(bestRoot) {
				bestRoot = wsReal
			}
			continue
		}
		if protocol.IsLexicallyWithin(wsClean, cleanCand) || protocol.IsLexicallyWithin(wsReal, cleanCand) {
			symlinkEscape = true
		}
	}
	if bestRoot != "" {
		return bestRoot, reqReal, perms, explicitPerms, nil
	}
	if !enforceWhitelist {
		return reqReal, reqReal, perms, explicitPerms, nil
	}
	if symlinkEscape {
		return "", "", nil, false, fmt.Errorf("workspace path %q resolves outside authorized workspaces via symlink", reqWS)
	}
	if grantRoot, ok, grantEscape := h.matchTempWorkspaceGrant(peer.String(), reqReal, cleanCand, taskID, consumeTempGrant); ok {
		return grantRoot, reqReal, perms, explicitPerms, nil
	} else if grantEscape {
		return "", "", nil, false, fmt.Errorf("workspace path %q resolves outside authorized workspaces via symlink", reqWS)
	}
	if len(workspaces) == 0 {
		return "", "", nil, false, &protocol.WorkspaceNotAuthorizedError{
			Path:    cleanCand,
			Reason:  "no_authorized_workspaces",
			Message: fmt.Sprintf("workspace %q is rejected: no authorized workspaces configured", reqWS),
		}
	}
	return "", "", nil, false, &protocol.WorkspaceNotAuthorizedError{
		Path:    cleanCand,
		Reason:  "outside_authorized_workspaces",
		Message: fmt.Sprintf("workspace %q is not authorized", reqWS),
	}
}
func meshPermAllows(perms []string, explicit bool, want string) bool {
	if !explicit {
		return true
	}
	for _, p := range perms {
		if strings.TrimSpace(p) == want {
			return true
		}
	}
	return false
}
func (h *Hub) authorizeMeshSSH(peer mesh.PeerID, req mesh.SSHAuthReq) (mesh.SSHPolicy, error) {
	allowedRoot, workDir, perms, explicitPerms, err := h.authorizeMeshWorkspace(peer, req.Workspace)
	if err != nil {
		return mesh.SSHPolicy{}, err
	}
	allowExec, allowSFTP := meshPermAllows(perms, explicitPerms, node.PermExec), meshPermAllows(perms, explicitPerms, node.PermFiles)
	if !allowExec && !allowSFTP {
		return mesh.SSHPolicy{}, errors.New("node permissions do not permit SSH exec or SFTP access")
	}
	return mesh.SSHPolicy{AllowedRoot: allowedRoot, WorkDir: workDir, AllowExec: allowExec, AllowShell: allowExec, AllowSFTP: allowSFTP}, nil
}
func (h *Hub) authorizeMeshGitPack(peer mesh.PeerID, req eventlog.GitPackAuthReq) (eventlog.GitPackPolicy, error) {
	if strings.TrimSpace(req.Workspace) == "" {
		return eventlog.GitPackPolicy{}, errors.New("workspace is required for git pack transfer")
	}
	allowedRoot, _, perms, explicitPerms, err := h.authorizeMeshWorkspace(peer, req.Workspace)
	if err != nil {
		return eventlog.GitPackPolicy{}, err
	}
	if !meshPermAllows(perms, explicitPerms, node.PermFiles) {
		return eventlog.GitPackPolicy{}, errors.New("node permissions do not permit workspace file/git access")
	}
	return eventlog.GitPackPolicy{AllowedRoot: allowedRoot, RepoDir: allowedRoot}, nil
}
func managedTaskDirEntry(stateDir, realPath string) (string, bool) {
	cClean := evalCleanPath(realPath)
	if cClean == "" {
		return "", false
	}
	for _, sub := range []string{"worktrees", "task-dirs"} {
		root := evalCleanPath(filepath.Join(stateDir, sub))
		if root == "" || cClean == root {
			continue
		}
		if !isPathWithinDir(root, cClean) {
			continue
		}
		rel, err := filepath.Rel(root, cClean)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		seg, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
		if seg != "" {
			return seg, true
		}
	}
	return "", false
}
func gitWorktreeMainRepoRoot(wtDir string) string {
	raw, err := os.ReadFile(filepath.Join(wtDir, ".git"))
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(string(raw))
	if !strings.HasPrefix(strings.ToLower(line), "gitdir:") {
		return ""
	}
	gitDir := strings.TrimSpace(line[len("gitdir:"):])
	if gitDir == "" {
		return ""
	}
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(wtDir, gitDir)
	}
	gitDir = filepath.Clean(gitDir)
	if commonRaw, err := os.ReadFile(filepath.Join(gitDir, "commondir")); err == nil {
		commonDir := strings.TrimSpace(string(commonRaw))
		if commonDir != "" {
			if !filepath.IsAbs(commonDir) {
				commonDir = filepath.Join(gitDir, commonDir)
			}
			commonDir = evalCleanPath(commonDir)
			if filepath.Base(commonDir) == ".git" {
				return filepath.Dir(commonDir)
			}
			return commonDir
		}
	}
	return ""
}
func (h *Hub) authorizeManagedWorktreeDir(raw, taskID, allowedWorkspaceRoot string) (string, error) {
	wt := strings.TrimSpace(raw)
	if wt == "" {
		return "", errors.New("worktree path is empty")
	}
	sd := strings.TrimSpace(h.stateDir())
	if sd == "" {
		return "", errors.New("managed worktree directory is unavailable")
	}
	realWT, err := resolveExistingDir(wt)
	if err != nil {
		return "", fmt.Errorf("worktree directory %q is not accessible: %w", wt, err)
	}
	entrySeg, ok := managedTaskDirEntry(sd, realWT)
	if !ok {
		return "", fmt.Errorf("worktree path %q is outside managed worktree directory", wt)
	}
	tid := strings.TrimSpace(taskID)
	wsRoot := strings.TrimSpace(allowedWorkspaceRoot)
	if tid != "" {
		expectedSeg := sanitizeTaskPathSegment(tid)
		if entrySeg != expectedSeg {
			return "", fmt.Errorf("worktree path %q does not belong to task %q", wt, tid)
		}
		if wsRoot != "" {
			if mainRoot := gitWorktreeMainRepoRoot(realWT); mainRoot != "" && !isPathWithinDir(wsRoot, mainRoot) && !isPathWithinDir(mainRoot, wsRoot) {
				return "", fmt.Errorf("worktree path %q does not belong to authorized workspace", wt)
			}
		}
		return realWT, nil
	}
	if wsRoot != "" {
		mainRoot := gitWorktreeMainRepoRoot(realWT)
		if mainRoot == "" || (!isPathWithinDir(wsRoot, mainRoot) && !isPathWithinDir(mainRoot, wsRoot)) {
			return "", fmt.Errorf("worktree path %q does not belong to authorized workspace", wt)
		}
		return realWT, nil
	}
	return "", errors.New("taskId or authorized workspace is required to mount managed worktree")
}
func (h *Hub) authorizeMeshAgentTurn(peer mesh.PeerID, req *execplane.MeshTurnStartReq) (execplane.MeshTurnAuthPolicy, error) {
	if h == nil || peer.IsZero() {
		return execplane.MeshTurnAuthPolicy{}, errors.New("missing authenticated mesh peer identity")
	}
	if h.isMeshPeerRevoked(peer) {
		return execplane.MeshTurnAuthPolicy{}, fmt.Errorf("peer %s is revoked", peer.ShortString())
	}
	if !h.isMeshPeerTrusted(peer) {
		return execplane.MeshTurnAuthPolicy{}, fmt.Errorf("%w: mesh peer %s is not paired or trusted", ErrMeshPolicyDenied, peer.ShortString())
	}
	tier, perms, explicitPerms := h.localMeshNodePermissions()
	if tier == protocol.PeerPriorityClientOnly {
		return execplane.MeshTurnAuthPolicy{}, errors.New("client_only peer cannot run agent tasks")
	}
	if !meshPermAllows(perms, explicitPerms, node.PermAgent) {
		return execplane.MeshTurnAuthPolicy{}, errors.New("node permissions do not permit agent execution")
	}
	maxPerm := h.localNodeMaxPermissionMode()
	allowExec := meshPermAllows(perms, explicitPerms, node.PermExec)
	stateDir := strings.TrimSpace(h.stateDir())
	var taskID, wsID, wd, wtPath, iso, reqPerm string
	if req != nil {
		taskID = strings.TrimSpace(req.TaskID)
		wsID = strings.TrimSpace(req.WorkspaceID)
		wd = strings.TrimSpace(req.Workdir)
		wtPath = strings.TrimSpace(req.WorktreePath)
		iso = strings.ToLower(strings.TrimSpace(req.Isolation))
		reqPerm = strings.TrimSpace(req.PermissionMode)
		if reqPerm == "" {
			reqPerm = strings.TrimSpace(req.Bot.PermissionMode)
		}
	}
	isIsolated := iso == state.TaskIsolationWorktree || iso == state.TaskIsolationTempDir
	if isIsolated && wtPath == "" {
		return execplane.MeshTurnAuthPolicy{}, errors.New("isolated task workspace was removed or missing")
	}
	validateWorktreeGit := func(realWT string) error {
		if iso == state.TaskIsolationWorktree {
			if _, err := os.Stat(filepath.Join(realWT, ".git")); err != nil {
				return fmt.Errorf("isolated worktree directory %q is not a valid git worktree", realWT)
			}
		}
		return nil
	}
	effPerm := node.IntersectPermissionMode(reqPerm, maxPerm)
	var allowedWorkdir, baseWorkdir string
	switch {
	case wsID != "":
		allowedRoot, workDir, _, _, err := h.authorizeMeshWorkspaceWithMode(peer, wsID, taskID, effPerm, true)
		if err != nil {
			return execplane.MeshTurnAuthPolicy{}, err
		}
		allowedWorkdir = workDir
		if wd != "" {
			if protocol.HasDotDotSegment(wd) {
				return execplane.MeshTurnAuthPolicy{}, fmt.Errorf("workdir %q contains invalid path traversal segment", wd)
			}
			cand := expandMeshWorkspacePath(wd)
			if !filepath.IsAbs(cand) {
				cand = filepath.Join(allowedRoot, cand)
			}
			cand = filepath.Clean(cand)
			realSub, subErr := protocol.ResolvePathFollowingSymlinks(cand)
			if subErr != nil {
				return execplane.MeshTurnAuthPolicy{}, fmt.Errorf("workdir %q is not accessible: %w", wd, subErr)
			}
			if !protocol.IsSubpath(allowedRoot, realSub) {
				return execplane.MeshTurnAuthPolicy{}, fmt.Errorf("workdir %q escapes authorized workspace %q", wd, wsID)
			}
			allowedWorkdir = realSub
		}
		baseWorkdir = allowedWorkdir
		if wtPath != "" {
			realWT, err := h.authorizeManagedWorktreeDir(wtPath, taskID, allowedRoot)
			if err != nil {
				return execplane.MeshTurnAuthPolicy{}, err
			}
			if err := validateWorktreeGit(realWT); err != nil {
				return execplane.MeshTurnAuthPolicy{}, err
			}
			allowedWorkdir = realWT
		}
	case wd != "":
		allowedRoot, workDir, _, _, err := h.authorizeMeshWorkspaceWithMode(peer, wd, taskID, effPerm, true)
		if err != nil {
			return execplane.MeshTurnAuthPolicy{}, err
		}
		allowedWorkdir = workDir
		baseWorkdir = allowedWorkdir
		if wtPath != "" {
			realWT, err := h.authorizeManagedWorktreeDir(wtPath, taskID, allowedRoot)
			if err != nil {
				return execplane.MeshTurnAuthPolicy{}, err
			}
			if err := validateWorktreeGit(realWT); err != nil {
				return execplane.MeshTurnAuthPolicy{}, err
			}
			allowedWorkdir = realWT
		}
	case wtPath != "":
		realWT, err := h.authorizeManagedWorktreeDir(wtPath, taskID, "")
		if err != nil {
			return execplane.MeshTurnAuthPolicy{}, err
		}
		if err := validateWorktreeGit(realWT); err != nil {
			return execplane.MeshTurnAuthPolicy{}, err
		}
		allowedWorkdir = realWT
	default:
		return execplane.MeshTurnAuthPolicy{UseScratchDir: true, PermissionCeiling: maxPerm, AllowExec: allowExec, StateDir: stateDir}, nil
	}
	if strings.TrimSpace(allowedWorkdir) == "" {
		return execplane.MeshTurnAuthPolicy{}, errors.New("no authorized working directory available")
	}
	return execplane.MeshTurnAuthPolicy{AllowedWorkdir: allowedWorkdir, BaseWorkdir: baseWorkdir, PermissionCeiling: maxPerm, AllowExec: allowExec, StateDir: stateDir}, nil
}
