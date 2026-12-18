package hub

import (
	"errors"
	"net"
	"os"
	"strconv"
	"strings"

	"github.com/jarvisluk/pebble-kit/mesh"
	"github.com/jarvisluk/pebble-kit/mesh/upgrade"
	"github.com/jarvisluk/pebble-kit/paths"

	"bot-hub/internal/config"
)

func (h *Hub) ensureMeshUpgradeReady() (*upgrade.Migrator, *upgrade.PeerCardStore, error) {
	if h == nil {
		return nil, nil, errors.New("hub is nil")
	}
	h.meshUpgradeOnce.Do(func() {
		stateDir := h.meshStateDir()
		cfgPath := ""
		h.lanesMu.RLock()
		if h.cfg != nil {
			cfgPath = strings.TrimSpace(h.cfg.ConfigPath)
		}
		h.lanesMu.RUnlock()

		m := upgrade.NewMigrator(stateDir)
		_, _ = m.Run(cfgPath, nil)
		store, err := upgrade.NewPeerCardStore(stateDir)
		h.meshMigrator = m
		h.peerCardStore = store
		h.meshUpgradeErr = err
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
	cfgPath := ""
	h.lanesMu.RLock()
	if h.cfg != nil {
		cfgPath = strings.TrimSpace(h.cfg.ConfigPath)
	}
	h.lanesMu.RUnlock()
	return m.Run(cfgPath, nil)
}

func (h *Hub) buildLocalPeerCard() *upgrade.PeerCard {
	if h == nil {
		return nil
	}
	h.meshMu.Lock()
	id := h.meshIdentity
	h.meshMu.Unlock()
	if id == nil {
		loaded, err := mesh.LoadIdentity(mesh.IdentityPath(h.meshStateDir()))
		if err != nil || loaded == nil {
			return nil
		}
		id = loaded
	}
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
	card, err := upgrade.BuildPeerCardFromIdentity(id, upgrade.PeerCardBuildOptions{
		DeviceName:  hostname,
		CardSeq:     1,
		ListenPort:  port,
		Endpoints:   st.ListenAddrs,
		TailcatAddr: st.TailcatAddr,
		RelayAddr:   st.RelayAddr,
	})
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
	stateDir := h.meshStateDir()
	res := paths.ResolveCanonicalPebbleDir(stateDir)
	return upgrade.BuildUpgradeStatusReport(upgrade.StatusReportOptions{
		App:        paths.AppPebble,
		State:      state,
		Resolution: res,
		PeerURLs:   peerURLs,
		PeerCards:  store.List(),
		LocalCard:  h.buildLocalPeerCard(),
	}), nil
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
		if parseErr != nil {
			return false
		}
		if h.IsMeshPeerRevoked(pid) {
			return false
		}
		if mn := h.MeshNode(); mn != nil && mn.PeerID() == pid {
			return true
		}
		h.meshMu.Lock()
		selfID := h.meshIdentity
		h.meshMu.Unlock()
		if selfID != nil && selfID.PeerID == pid {
			return true
		}
		return h.IsMeshPeerTrusted(pid)
	}

	updated, canonicalURL, err = store.Apply(card, isTrusted)
	if err != nil {
		return false, "", nil, err
	}

	pid, parseErr := mesh.ParsePeerID(card.PeerID)
	if parseErr == nil {
		if mn := h.MeshNode(); mn != nil && pid != mn.PeerID() && len(card.Endpoints) > 0 {
			mn.AddPeer(pid, card.Endpoints...)
		}
		if canonicalURL != "" {
			upgradedPeers = h.upgradeSyncPeerURLs(pid, canonicalURL)
		}
	}
	return updated, canonicalURL, upgradedPeers, nil
}

func (h *Hub) upgradeSyncPeerURLs(pid mesh.PeerID, canonicalURL string) []string {
	if h == nil || pid.IsZero() || canonicalURL == "" {
		return nil
	}
	pidStr := strings.ToLower(pid.String())
	var upgraded []string

	h.lanesMu.Lock()
	if h.cfg == nil || h.cfg.Sync == nil || len(h.cfg.Sync.Peers) == 0 {
		h.lanesMu.Unlock()
		return nil
	}
	for i := range h.cfg.Sync.Peers {
		curURL := strings.TrimSpace(h.cfg.Sync.Peers[i].URL)
		if curURL == "" || curURL == canonicalURL {
			continue
		}
		parsed, err := mesh.ParsePeerTargetFull(curURL)
		if err != nil || parsed.Peer == nil || !strings.EqualFold(parsed.Peer.String(), pidStr) {
			continue
		}
		h.cfg.Sync.Peers[i].URL = canonicalURL
		idLabel := h.cfg.Sync.Peers[i].ID
		if idLabel == "" {
			idLabel = pidStr
		}
		upgraded = append(upgraded, idLabel)
	}
	cfgPath := strings.TrimSpace(h.cfg.ConfigPath)
	cfgRef := h.cfg
	h.lanesMu.Unlock()

	if len(upgraded) > 0 && cfgPath != "" {
		_ = h.cfgPersist.updateRawNoSync(cfgRef, func(raw *config.HubConfig) error {
			if raw.Sync == nil {
				return nil
			}
			for i := range raw.Sync.Peers {
				curURL := strings.TrimSpace(raw.Sync.Peers[i].URL)
				parsed, err := mesh.ParsePeerTargetFull(curURL)
				if err != nil || parsed.Peer == nil || !strings.EqualFold(parsed.Peer.String(), pidStr) {
					continue
				}
				raw.Sync.Peers[i].URL = canonicalURL
			}
			return nil
		})
	}
	return upgraded
}
