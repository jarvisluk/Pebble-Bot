package cluster

import (
	"bot-hub/internal/protocol"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type RoleState string

const (
	RoleStandalone, RoleActive, RoleStandby, RoleOfflineLocal, RoleRejoining, RoleHandingBack RoleState = "standalone", "active", "standby", "offline_local", "rejoining", "handing_back"

	// ManifestMetaKey is the canonical store metadata key for the persisted cluster manifest.
	ManifestMetaKey = "cluster_manifest_v1"
	// LegacyManifestMetaKey is retained for backwards-compatible fallback reads and cleanup.
	LegacyManifestMetaKey = "cluster_manifest"
)

type HostIdentity struct {
	HostID     string             `json:"hostId"`
	PublicKey  ed25519.PublicKey  `json:"publicKey"`
	PrivateKey ed25519.PrivateKey `json:"-"`
}
type persistedKeyFile struct {
	HostID        string `json:"hostId"`
	PublicKeyB64  string `json:"publicKey"`
	PrivateKeyB64 string `json:"privateKey"`
}

func LoadOrCreateIdentity(keyPath, hostID string) (*HostIdentity, error) {
	if strings.TrimSpace(keyPath) == "" {
		return nil, errors.New("keyPath is required")
	}
	if raw, err := os.ReadFile(keyPath); err == nil {
		var f persistedKeyFile
		if err := json.Unmarshal(raw, &f); err == nil {
			pub, err1 := base64.StdEncoding.DecodeString(f.PublicKeyB64)
			if priv, err2 := base64.StdEncoding.DecodeString(f.PrivateKeyB64); err1 == nil && err2 == nil && len(pub) == ed25519.PublicKeySize && len(priv) == ed25519.PrivateKeySize {
				id := strings.TrimSpace(f.HostID)
				zzSet(id == "", &id, strings.TrimSpace(hostID))
				return &HostIdentity{HostID: id, PublicKey: ed25519.PublicKey(pub), PrivateKey: ed25519.PrivateKey(priv)}, nil
			}
		}
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(keyPath), 0o700); err != nil {
		return nil, err
	}
	f := persistedKeyFile{HostID: strings.TrimSpace(hostID), PublicKeyB64: base64.StdEncoding.EncodeToString(pub), PrivateKeyB64: base64.StdEncoding.EncodeToString(priv)}
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(keyPath, data, 0o600); err != nil {
		return nil, err
	}
	return &HostIdentity{HostID: f.HostID, PublicKey: pub, PrivateKey: priv}, nil
}
func (h *HostIdentity) PublicKeyBase64() string {
	if h == nil || len(h.PublicKey) == 0 {
		return ""
	}
	return base64.StdEncoding.EncodeToString(h.PublicKey)
}
func (h *HostIdentity) Sign(payload []byte) string {
	if h == nil || len(h.PrivateKey) != ed25519.PrivateKeySize {
		return ""
	}
	return base64.StdEncoding.EncodeToString(ed25519.Sign(h.PrivateKey, payload))
}

type ManifestHost struct {
	HostID       string   `json:"hostId"`
	Name         string   `json:"name"`
	OS           string   `json:"os,omitempty"`
	Arch         string   `json:"arch,omitempty"`
	Priority     int      `json:"priority"`
	PriorityTier string   `json:"priorityTier,omitempty"`
	AlwaysOn     *bool    `json:"alwaysOn,omitempty"`
	URL          string   `json:"url,omitempty"`
	Addresses    []string `json:"addresses,omitempty"`
	PubKey       string   `json:"pubKey,omitempty"`
}
type ClusterManifest struct {
	ClusterID      string         `json:"clusterId"`
	Epoch          int64          `json:"epoch"`
	PrevHash       string         `json:"prevHash,omitempty"`
	RootPubKey     string         `json:"rootPubKey,omitempty"`
	UpdatedAt      string         `json:"updatedAt"`
	Hosts          []ManifestHost `json:"hosts"`
	RevokedHostIDs []string       `json:"revokedHostIds,omitempty"`
	Signature      string         `json:"signature,omitempty"`
}

func manifestHostsSorted(hosts []ManifestHost) bool {
	for i := 1; i < len(hosts); i++ {
		if hosts[i-1].Priority != hosts[i].Priority {
			if hosts[i-1].Priority > hosts[i].Priority {
				return false
			}
		} else if hosts[i-1].HostID > hosts[i].HostID {
			return false
		}
	}
	return true
}

func (m ClusterManifest) CanonicalBytes() ([]byte, error) {
	clone := m
	clone.Signature = ""
	if len(m.Hosts) > 1 && !manifestHostsSorted(m.Hosts) {
		clone.Hosts = append([]ManifestHost(nil), m.Hosts...)
		sort.Slice(clone.Hosts, func(i, j int) bool {
			if clone.Hosts[i].Priority != clone.Hosts[j].Priority {
				return clone.Hosts[i].Priority < clone.Hosts[j].Priority
			}
			return clone.Hosts[i].HostID < clone.Hosts[j].HostID
		})
	}
	if len(m.RevokedHostIDs) > 1 && !sort.StringsAreSorted(m.RevokedHostIDs) {
		clone.RevokedHostIDs = append([]string(nil), m.RevokedHostIDs...)
		sort.Strings(clone.RevokedHostIDs)
	}
	return json.Marshal(clone)
}
func (m ClusterManifest) Hash() (string, error) {
	b, err := m.CanonicalBytes()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}
func (m ClusterManifest) ClusterFingerprint() string {
	if root := strings.TrimSpace(m.RootPubKey); root != "" {
		sum := sha256.Sum256([]byte(root))
		return hex.EncodeToString(sum[:])[:12]
	}
	if cid := strings.TrimSpace(m.ClusterID); cid != "" {
		sum := sha256.Sum256([]byte("cluster:" + cid))
		return hex.EncodeToString(sum[:])[:12]
	}
	return ""
}
func (m *ClusterManifest) SignWithRoot(rootPriv ed25519.PrivateKey) error {
	if len(rootPriv) != ed25519.PrivateKeySize {
		return errors.New("invalid root private key")
	}
	pub := rootPriv.Public().(ed25519.PublicKey)
	m.RootPubKey = base64.StdEncoding.EncodeToString(pub)
	b, err := m.CanonicalBytes()
	if err != nil {
		return err
	}
	m.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(rootPriv, b))
	return nil
}
func (m ClusterManifest) VerifyRootSignature(expectedRootPubKey string) error {
	pubB64 := strings.TrimSpace(expectedRootPubKey)
	zzSet(pubB64 == "", &pubB64, strings.TrimSpace(m.RootPubKey))
	if pubB64 == "" || strings.TrimSpace(m.Signature) == "" {
		return errors.New("manifest signature or root public key missing")
	}
	pubBytes, err := base64.StdEncoding.DecodeString(pubB64)
	if err != nil || len(pubBytes) != ed25519.PublicKeySize {
		return errors.New("invalid root public key")
	}
	sigBytes, err := base64.StdEncoding.DecodeString(m.Signature)
	if err != nil || len(sigBytes) != ed25519.SignatureSize {
		return errors.New("invalid manifest signature encoding")
	}
	b, err := m.CanonicalBytes()
	if err != nil {
		return err
	}
	if !ed25519.Verify(ed25519.PublicKey(pubBytes), b, sigBytes) {
		return errors.New("manifest signature verification failed")
	}
	return nil
}
func VerifyManifestUpdate(cur, next ClusterManifest) error {
	if cur.ClusterID != "" && next.ClusterID != cur.ClusterID {
		return errors.New("cluster id mismatch")
	}
	if next.Epoch <= cur.Epoch {
		return fmt.Errorf("manifest epoch %d must exceed current epoch %d", next.Epoch, cur.Epoch)
	}
	if cur.RootPubKey != "" && next.RootPubKey != cur.RootPubKey {
		return errors.New("root public key mismatch")
	}
	curHash, err := cur.Hash()
	if err != nil {
		return err
	}
	if next.PrevHash != curHash {
		return errors.New("manifest hash chain broken")
	}
	return next.VerifyRootSignature(cur.RootPubKey)
}
func (m ClusterManifest) IsHostRevoked(hostID string) bool {
	want := strings.TrimSpace(hostID)
	for _, id := range m.RevokedHostIDs {
		if id == want {
			return true
		}
	}
	return false
}

type PeerVirtualScreen struct {
	Slot       string `json:"slot"`
	PowerState string `json:"powerState,omitempty"`
}

type PeerObservation struct {
	HostID              string              `json:"hostId"`
	Priority            int                 `json:"priority"`
	Online              bool                `json:"online"`
	RoleState           RoleState           `json:"roleState,omitempty"`
	ActiveHostID        string              `json:"activeHostId,omitempty"`
	ActiveHostOnline    bool                `json:"activeHostOnline,omitempty"`
	Version             string              `json:"version,omitempty"`
	ProtocolVersion     int                 `json:"protocolVersion,omitempty"`
	MinSupportedVersion string              `json:"minSupportedVersion,omitempty"`
	ClusterFingerprint  string              `json:"clusterFingerprint,omitempty"`
	ManifestEpoch       int64               `json:"manifestEpoch,omitempty"`
	Commit              string              `json:"commit,omitempty"`
	OS                  string              `json:"os,omitempty"`
	Arch                string              `json:"arch,omitempty"`
	InstallKind         string              `json:"installKind,omitempty"`
	MinPeerVersion      string              `json:"minPeerVersion,omitempty"`
	UpdateState            string           `json:"updateState,omitempty"`
	SelfBundleSupported    bool             `json:"selfBundleSupported,omitempty"`
	ArtifactRelaySupported bool             `json:"artifactRelaySupported,omitempty"`
	CompatStatus           string           `json:"compatStatus,omitempty"`
	CompatReason        string              `json:"compatReason,omitempty"`
	RequiredVersion     string              `json:"requiredVersion,omitempty"`
	Incompatible        bool                `json:"incompatible,omitempty"`
	AllowPeerView       *bool               `json:"allowPeerView,omitempty"`
	AllowPeerControl    *bool               `json:"allowPeerControl,omitempty"`
	AllowPeerIntranet   *bool               `json:"allowPeerIntranet,omitempty"`
	VirtualScreens      []PeerVirtualScreen `json:"virtualScreens,omitempty"`
	PriorityTier        string          `json:"priorityTier,omitempty"`
	PriorityWeight      int             `json:"priorityWeight,omitempty"`
	AlwaysOn            *bool           `json:"alwaysOn,omitempty"`
	OnBattery           bool            `json:"onBattery,omitempty"`
	ActiveTaskCount     int             `json:"activeTaskCount,omitempty"`
	Harnesses           []string        `json:"harnesses,omitempty"`
	InstalledBins       []string        `json:"installedBins,omitempty"`
	Workspaces          []PeerWorkspace `json:"workspaces,omitempty"`
	RestrictWorkspaces  bool            `json:"restrictWorkspaces,omitempty"`
	Permissions         []string        `json:"permissions,omitempty"`
	PermsKnown          bool            `json:"permsKnown,omitempty"`
	MaxPermissionMode   string          `json:"maxPermissionMode,omitempty"`
	Capabilities        []string        `json:"capabilities,omitempty"`
	EmbeddingModels     []string        `json:"embeddingModels,omitempty"`
	EmbeddingWarm       bool            `json:"embeddingWarm,omitempty"`
	ASRModels           []string        `json:"asrModels,omitempty"`
	ASRWarm             bool            `json:"asrWarm,omitempty"`
	CPUCores            int             `json:"cpuCores,omitempty"`
	MemoryGB            int             `json:"memoryGb,omitempty"`
	AvailableMemoryMB   int             `json:"availableMemoryMb,omitempty"`
	HasDiscreteGPU      bool            `json:"hasDiscreteGpu,omitempty"`
	GPUName             string          `json:"gpuName,omitempty"`
	GPUMemoryGB         int             `json:"gpuMemoryGb,omitempty"`
	ComputeScore        int             `json:"computeScore,omitempty"`
	SlotCap             int             `json:"slotCap,omitempty"`
	Load1m              float64         `json:"load1m,omitempty"`
	LastSeenAt          time.Time       `json:"lastSeenAt"`
}
type PeerWorkspace struct {
	ID              string `json:"id"`
	Name            string `json:"name,omitempty"`
	Path            string `json:"path"`
	IsGit           bool   `json:"isGit,omitempty"`
	ProjectID       string `json:"projectId,omitempty"`
	DefaultBranch   string `json:"defaultBranch,omitempty"`
	CurrentBranch   string `json:"currentBranch,omitempty"`
	Dirty           bool   `json:"dirty,omitempty"`
	SyncEnabled     *bool  `json:"syncEnabled,omitempty"`
	AutoFastForward string `json:"autoFastForward,omitempty"`
	ShadowWIP       *bool  `json:"shadowWip,omitempty"`
	LastSyncAt      string `json:"lastSyncAt,omitempty"`
	LastError       string `json:"lastError,omitempty"`
}
type OwnershipDecision struct {
	State                RoleState
	ActiveHostID, Reason string
}

func higherPriorityThan(prioA int, idA string, prioB int, idB string) bool {
	if prioA != prioB {
		return prioA < prioB
	}
	return idA < idB
}
func lookupPeerPriorityLinear(selfHostID string, selfPriority int, peers []PeerObservation, hostID string) (int, bool) {
	if hostID == selfHostID {
		return selfPriority, true
	}
	for i := range peers {
		if peers[i].HostID == hostID {
			return peers[i].Priority, true
		}
	}
	return 0, false
}

func peerRequiresLocalUpgrade(p *PeerObservation) bool {
	if p == nil {
		return false
	}
	if p.Incompatible && p.CompatReason == protocol.ErrCodeLocalVersionTooOld {
		return true
	}
	if p.ProtocolVersion > protocol.CurrentProtocol {
		return true
	}
	if strings.TrimSpace(p.MinSupportedVersion) != "" && protocol.IsVersionNewer(p.MinSupportedVersion, protocol.AppVersion) {
		return true
	}
	if strings.TrimSpace(p.MinPeerVersion) != "" && protocol.IsVersionNewer(p.MinPeerVersion, protocol.AppVersion) {
		return true
	}
	if strings.TrimSpace(p.Version) != "" && protocol.IsVersionNewer(p.Version, protocol.AppVersion) {
		return true
	}
	return false
}

func EvaluateOwnership(selfHostID string, selfPriority int, peers []PeerObservation, now time.Time, failoverGrace time.Duration) OwnershipDecision {
	return EvaluateOwnershipWithCluster(selfHostID, selfPriority, "", 0, peers, now, failoverGrace)
}

func EvaluateOwnershipWithCluster(selfHostID string, selfPriority int, selfClusterFP string, selfManifestEpoch int64, peers []PeerObservation, now time.Time, failoverGrace time.Duration) OwnershipDecision {
	if len(peers) == 0 {
		return OwnershipDecision{State: RoleStandalone, ActiveHostID: selfHostID, Reason: "single_host"}
	}
	selfClusterFP = strings.TrimSpace(selfClusterFP)
	zzSet(failoverGrace <= 0, &failoverGrace, 25*time.Second)
	var prioByHost map[string]int
	if len(peers) > 16 {
		prioByHost = make(map[string]int, len(peers)+1)
		prioByHost[selfHostID] = selfPriority
	}
	anyPeerReachable, bestHigherOnline, bestHigherPrio := false, "", 0
	bestUpgradePeer, bestUpgradePrio := "", 0
	for i := range peers {
		p := &peers[i]
		if prioByHost != nil {
			prioByHost[p.HostID] = p.Priority
		}
		if p.Online {
			anyPeerReachable = true
			if peerFP := strings.TrimSpace(p.ClusterFingerprint); selfClusterFP != "" && peerFP != "" && peerFP != selfClusterFP {
				return OwnershipDecision{State: RoleStandby, ActiveHostID: p.HostID, Reason: "split_brain_cluster_fingerprint_mismatch"}
			}
			if selfManifestEpoch > 0 && p.ManifestEpoch > selfManifestEpoch && higherPriorityThan(p.Priority, p.HostID, selfPriority, selfHostID) {
				return OwnershipDecision{State: RoleStandby, ActiveHostID: p.HostID, Reason: "split_brain_manifest_epoch_behind"}
			}
			if higherPriorityThan(p.Priority, p.HostID, selfPriority, selfHostID) && peerRequiresLocalUpgrade(p) {
				if bestUpgradePeer == "" || higherPriorityThan(p.Priority, p.HostID, bestUpgradePrio, bestUpgradePeer) {
					bestUpgradePrio, bestUpgradePeer = p.Priority, p.HostID
				}
				continue
			}
			if p.Incompatible && p.CompatReason == "peer_version_too_old" {
				continue
			}
			if higherPriorityThan(p.Priority, p.HostID, selfPriority, selfHostID) {
				if bestHigherOnline == "" || higherPriorityThan(p.Priority, p.HostID, bestHigherPrio, bestHigherOnline) {
					bestHigherPrio, bestHigherOnline = p.Priority, p.HostID
				}
			}
		}
	}
	if bestUpgradePeer != "" {
		return OwnershipDecision{State: RoleStandby, ActiveHostID: bestUpgradePeer, Reason: "upgrade_required_newer_higher_priority_peer"}
	}
	if !anyPeerReachable {
		return OwnershipDecision{State: RoleOfflineLocal, ActiveHostID: selfHostID, Reason: "all_peers_unreachable"}
	}
	for i := range peers {
		p := &peers[i]
		if !p.Online || p.ActiveHostID == "" || p.ActiveHostID == selfHostID {
			continue
		}
		if p.Incompatible && p.CompatReason == "peer_version_too_old" {
			continue
		}
		if p.RoleState != RoleActive && !p.ActiveHostOnline {
			continue
		}
		var ap int
		var ok bool
		if prioByHost != nil {
			ap, ok = prioByHost[p.ActiveHostID]
		} else {
			ap, ok = lookupPeerPriorityLinear(selfHostID, selfPriority, peers, p.ActiveHostID)
		}
		if ok && higherPriorityThan(ap, p.ActiveHostID, selfPriority, selfHostID) {
			if bestHigherOnline == "" || higherPriorityThan(ap, p.ActiveHostID, bestHigherPrio, bestHigherOnline) {
				bestHigherPrio, bestHigherOnline = ap, p.ActiveHostID
			}
		}
	}
	if bestHigherOnline != "" {
		return OwnershipDecision{State: RoleStandby, ActiveHostID: bestHigherOnline, Reason: "higher_priority_online"}
	}
	bestGraceHost, bestGracePrio := "", 0
	for i := range peers {
		p := &peers[i]
		if !p.Online && higherPriorityThan(p.Priority, p.HostID, selfPriority, selfHostID) && !p.LastSeenAt.IsZero() && now.Sub(p.LastSeenAt) < failoverGrace {
			if bestGraceHost == "" || higherPriorityThan(p.Priority, p.HostID, bestGracePrio, bestGraceHost) {
				bestGraceHost, bestGracePrio = p.HostID, p.Priority
			}
		}
	}
	if bestGraceHost != "" {
		return OwnershipDecision{State: RoleStandby, ActiveHostID: bestGraceHost, Reason: "failover_grace_wait"}
	}
	return OwnershipDecision{State: RoleActive, ActiveHostID: selfHostID, Reason: "highest_online_priority"}
}

type FleetRuntime struct {
	mu                             sync.RWMutex
	roleState                      RoleState
	activeHostID                   string
	yieldedUntil                   time.Time
	lastMergeSummary, lastMergedAt string
	statusCache                    StatusCache
}

func NewFleetRuntime(selfHostID string, hasPeers bool) *FleetRuntime {
	st := RoleStandalone
	if hasPeers {
		st = RoleActive
	}
	return &FleetRuntime{roleState: st, activeHostID: selfHostID}
}
func (f *FleetRuntime) Snapshot() (RoleState, string, string, string) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.roleState, f.activeHostID, f.lastMergeSummary, f.lastMergedAt
}
func (f *FleetRuntime) SetState(st RoleState, activeHostID string) {
	f.mu.Lock()
	if f.roleState = st; activeHostID != "" {
		f.activeHostID = activeHostID
	}
	if st != RoleHandingBack {
		f.yieldedUntil = time.Time{}
	}
	f.mu.Unlock()
	f.statusCache.InvalidateStore()
}
func (f *FleetRuntime) Yield(duration time.Duration, now time.Time) {
	zzSet(duration <= 0, &duration, 30*time.Second)
	if now.IsZero() {
		now = time.Now()
	}
	f.mu.Lock()
	f.roleState = RoleHandingBack
	f.yieldedUntil = now.Add(duration)
	f.mu.Unlock()
	f.statusCache.BumpVersion()
}
func (f *FleetRuntime) Evaluate(selfHostID string, selfPriority int, peers []PeerObservation, now time.Time, failoverGrace time.Duration) OwnershipDecision {
	if now.IsZero() {
		now = time.Now()
	}
	decision := EvaluateOwnership(selfHostID, selfPriority, peers, now, failoverGrace)
	f.mu.Lock()
	prevState, prevActive := f.roleState, f.activeHostID
	if f.roleState == RoleHandingBack && !f.yieldedUntil.IsZero() && now.Before(f.yieldedUntil) {
		if decision.State == RoleActive {
			activeID := f.activeHostID
			f.mu.Unlock()
			return OwnershipDecision{State: RoleHandingBack, ActiveHostID: activeID, Reason: "yield_window"}
		}
		f.yieldedUntil = time.Time{}
	} else if f.roleState == RoleHandingBack && !f.yieldedUntil.IsZero() && !now.Before(f.yieldedUntil) {
		f.yieldedUntil = time.Time{}
	}
	if f.roleState = decision.State; decision.ActiveHostID != "" {
		f.activeHostID = decision.ActiveHostID
	}
	changed := f.roleState != prevState || f.activeHostID != prevActive
	f.mu.Unlock()
	if changed {
		f.statusCache.BumpVersion()
	}
	return decision
}
func (f *FleetRuntime) RecordMerge(summary string) {
	f.mu.Lock()
	f.lastMergeSummary = summary
	f.lastMergedAt = time.Now().UTC().Format(time.RFC3339)
	f.mu.Unlock()
	f.statusCache.BumpVersion()
}
func (f *FleetRuntime) StatusCache() *StatusCache {
	return &f.statusCache
}
func (f *FleetRuntime) InvalidateStatus() {
	f.statusCache.InvalidateStore()
}
