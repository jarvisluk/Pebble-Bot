package hub

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
	"github.com/jarvisluk/pebble-kit/mesh/upgrade"
	"github.com/jarvisluk/pebble-kit/paths"

	"bot-hub/internal/config"
	"bot-hub/internal/protocol"
)

const meshUpgradeStatusCacheTTL = 2 * time.Second

type meshUpgradeStatusCache struct {
	raw       []byte
	expiresAt int64
}

func (h *Hub) meshConfigPath() string {
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	if h.cfg == nil {
		return ""
	}
	return strings.TrimSpace(h.cfg.ConfigPath)
}

func (h *Hub) ensureMeshUpgradeReady() (*upgrade.Migrator, *upgrade.PeerCardStore, error) {
	if h == nil {
		return nil, nil, errors.New("hub is nil")
	}
	h.meshUpgradeOnce.Do(func() {
		stateDir := h.meshStateDir()
		m := upgrade.NewMigrator(stateDir)
		if _, migErr := m.Run(h.meshConfigPath(), nil); migErr != nil {
			log.Printf("[mesh] startup mesh migration failed (stateDir=%s): %v", stateDir, migErr)
			h.LogDiag("error", "mesh", fmt.Sprintf("startup mesh migration failed: %v", migErr), map[string]string{
				"stateDir": stateDir,
				"err":      migErr.Error(),
			})
		}
		h.meshMigrator = m
		h.peerCardStore, h.meshUpgradeErr = upgrade.NewPeerCardStore(stateDir)
		if h.meshUpgradeErr != nil {
			log.Printf("[mesh] load peer card store failed (stateDir=%s): %v", stateDir, h.meshUpgradeErr)
			h.LogDiag("error", "mesh", fmt.Sprintf("load peer card store failed: %v", h.meshUpgradeErr), map[string]string{
				"stateDir": stateDir,
				"err":      h.meshUpgradeErr.Error(),
			})
		}
		if h.peerCardStore != nil {
			for _, card := range h.peerCardStore.List() {
				if pid, parseErr := mesh.ParsePeerID(card.PeerID); parseErr == nil && !pid.IsZero() && len(card.Capabilities) > 0 {
					h.recordMeshPeerCardCapabilities(pid, card.Capabilities)
				}
			}
		}
	})
	return h.meshMigrator, h.peerCardStore, h.meshUpgradeErr
}

// RunMeshMigration executes idempotent mesh schema migrations for the hub's
// state directory and config file with automatic pre-migration snapshot backups.
func (h *Hub) RunMeshMigration() (*upgrade.MigrationReport, error) {
	m, _, err := h.ensureMeshUpgradeReady()
	if err != nil {
		return nil, err
	}
	rep, err := m.Run(h.meshConfigPath(), nil)
	if err == nil {
		h.meshUpgradeJSON.Store(nil)
	}
	return rep, err
}

func (h *Hub) buildLocalPeerCard() *upgrade.PeerCard {
	if h == nil {
		return nil
	}
	h.meshMu.Lock()
	id := h.meshIdentity
	h.meshMu.Unlock()

	st := h.MeshStatus()
	hostname, _ := os.Hostname()
	port := 0
	for _, a := range st.ListenAddrs {
		if _, p, err := net.SplitHostPort(a); err == nil {
			if pn, err := strconv.Atoi(p); err == nil && pn > 0 {
				port = pn
				break
			}
		}
	}
	opts := upgrade.PeerCardBuildOptions{
		DeviceName:      hostname,
		CardSeq:         1,
		ProtocolVersion: protocol.CurrentProtocol,
		Capabilities:    h.LocalNodeCapabilities(),
		ListenPort:      port,
		Endpoints:       st.ListenAddrs,
		TailcatAddr:     st.TailcatAddr,
		RelayAddr:       st.RelayAddr,
	}
	var (
		card upgrade.PeerCard
		err  error
	)
	if id != nil {
		card, err = h.localCardCache.GetOrBuild(id, opts)
	} else {
		card, err = h.localCardCache.GetOrLoad(st.PeerID, opts, func() (*mesh.Identity, error) {
			return mesh.LoadIdentity(mesh.IdentityPath(h.meshStateDir()))
		})
	}
	if err != nil {
		return nil
	}
	return &card
}

// MeshUpgradeStatus returns the unified UpgradeStatusReport for GET /api/mesh/upgrade-status.
func (h *Hub) MeshUpgradeStatus() (upgrade.UpgradeStatusReport, error) {
	m, store, err := h.ensureMeshUpgradeReady()
	if err != nil {
		return upgrade.UpgradeStatusReport{}, err
	}
	state, err := m.LoadState()
	if err != nil {
		return upgrade.UpgradeStatusReport{}, err
	}
	var peerURLs []string
	if sc := h.SyncConfigSnapshot(); sc != nil {
		for _, p := range sc.Peers {
			if u := strings.TrimSpace(p.URL); u != "" {
				peerURLs = append(peerURLs, u)
			}
		}
		if u := strings.TrimSpace(sc.PeerURL); u != "" {
			peerURLs = append(peerURLs, u)
		}
	}
	return upgrade.BuildUpgradeStatusReport(upgrade.StatusReportOptions{
		App:        paths.AppPebble,
		State:      state,
		Resolution: paths.ResolveCanonicalPebbleDir(h.meshStateDir()),
		PeerURLs:   peerURLs,
		PeerCards:  store.List(),
		LocalCard:  h.buildLocalPeerCard(),
	}), nil
}

// MeshUpgradeStatusJSON returns a cached, pre-encoded JSON payload for
// GET /api/mesh/upgrade-status (2s TTL), invalidated immediately on ApplyPeerCard.
func (h *Hub) MeshUpgradeStatusJSON() ([]byte, error) {
	if h == nil {
		return nil, errors.New("hub is nil")
	}
	now := time.Now().UnixNano()
	if c := h.meshUpgradeJSON.Load(); c != nil && now < c.expiresAt {
		return c.raw, nil
	}
	report, err := h.MeshUpgradeStatus()
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(report)
	if err != nil {
		return nil, err
	}
	raw = append(raw, '\n')
	h.meshUpgradeJSON.Store(&meshUpgradeStatusCache{
		raw:       raw,
		expiresAt: now + int64(meshUpgradeStatusCacheTTL),
	})
	return raw, nil
}

// ApplyPeerCard verifies a signed PeerCard from a trusted peer, enforces
// monotonic cardSeq and PQ anti-downgrade ratchets, updates peer-cards.json,
// refreshes live mesh node addresses, and upgrades any matching legacy URL in
// sync.peers atomically.
func (h *Hub) ApplyPeerCard(card upgrade.PeerCard) (updated bool, canonicalURL string, upgradedPeers []string, err error) {
	_, store, err := h.ensureMeshUpgradeReady()
	if err != nil {
		return false, "", nil, err
	}

	isTrusted := func(peerIDStr string) bool {
		pid, parseErr := mesh.ParsePeerID(peerIDStr)
		if parseErr != nil || h.IsMeshPeerRevoked(pid) {
			return false
		}
		if mn := h.MeshNode(); mn != nil && mn.PeerID() == pid {
			return true
		}
		h.meshMu.Lock()
		selfID := h.meshIdentity
		h.meshMu.Unlock()
		return (selfID != nil && selfID.PeerID == pid) || h.IsMeshPeerTrusted(pid)
	}

	updated, canonicalURL, err = store.Apply(card, isTrusted)
	if err != nil {
		return false, "", nil, err
	}

	if pid, parseErr := mesh.ParsePeerID(card.PeerID); parseErr == nil {
		if len(card.Capabilities) > 0 {
			h.recordMeshPeerCardCapabilities(pid, card.Capabilities)
		}
		if mn := h.MeshNode(); mn != nil && pid != mn.PeerID() && len(card.Endpoints) > 0 {
			mn.AddPeer(pid, card.Endpoints...)
		}
		if canonicalURL != "" {
			upgradedPeers = h.upgradeSyncPeerURLs(pid, canonicalURL)
		}
	}
	h.meshUpgradeJSON.Store(nil)
	return updated, canonicalURL, upgradedPeers, nil
}

func (h *Hub) upgradeSyncPeerURLs(pid mesh.PeerID, canonicalURL string) []string {
	if h == nil || pid.IsZero() || canonicalURL == "" {
		return nil
	}
	pidStr := strings.ToLower(pid.String())

	h.lanesMu.Lock()
	if h.cfg == nil || h.cfg.Sync == nil || len(h.cfg.Sync.Peers) == 0 {
		h.lanesMu.Unlock()
		return nil
	}
	upgraded := rewriteMatchingPeerURLs(h.cfg.Sync.Peers, pidStr, canonicalURL)
	cfgPath := strings.TrimSpace(h.cfg.ConfigPath)
	cfgRef := h.cfg
	h.lanesMu.Unlock()

	if len(upgraded) > 0 && cfgPath != "" {
		_ = h.cfgPersist.updateRawNoSync(cfgRef, func(raw *config.HubConfig) error {
			if raw.Sync != nil {
				rewriteMatchingPeerURLs(raw.Sync.Peers, pidStr, canonicalURL)
			}
			return nil
		})
	}
	return upgraded
}

func rewriteMatchingPeerURLs(peers []config.SyncPeerConfig, pidStr, canonicalURL string) []string {
	var upgraded []string
	for i := range peers {
		curURL := strings.TrimSpace(peers[i].URL)
		if curURL == "" || curURL == canonicalURL {
			continue
		}
		parsed, err := mesh.ParsePeerTargetFull(curURL)
		if err != nil || parsed.Peer == nil || !strings.EqualFold(parsed.Peer.String(), pidStr) {
			continue
		}
		peers[i].URL = canonicalURL
		idLabel := peers[i].ID
		if idLabel == "" {
			idLabel = pidStr
		}
		upgraded = append(upgraded, idLabel)
	}
	return upgraded
}
