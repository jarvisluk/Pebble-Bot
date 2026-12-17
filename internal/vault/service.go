package vault

import (
	"bot-hub/internal/mesh"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type StorageBackend interface {
	ListVaultRecords(includeDeleted bool) ([]StoredRecord, error)
	GetVaultRecord(id string, includeDeleted bool) (StoredRecord, bool, error)
	UpsertVaultRecord(rec StoredRecord) error
	TouchVaultUsage(id, actor, usedAt string) error
	AppendVaultAudit(entry AuditEntry) error
	ListVaultAudit(limit int) ([]AuditEntry, error)
	GetVaultMeta(key string) string
	SetVaultMeta(key, val string) error
}

const (
	metaExternalAgentEnabled = "vault_external_agent_enabled"
	metaExternalAgentToken   = "vault_external_agent_token"
	metaSSHAgentSockEnabled  = "vault_ssh_agent_sock_enabled"
)

type usageOverlayEntry struct {
	lastUsedAt string
	lastUsedBy string
	delta      int
}

type vaultMetaCache struct {
	extEnabled bool
	extToken   string
	sshEnabled bool
}

type vaultIndex struct {
	records          []StoredRecord
	summaries        []ItemSummary
	searchBlobs      []string
	trigrams         map[[3]byte][]int
	byID             map[string]int
	byTitleLower     map[string][]int
	byKind           map[string][]int
	bySubkind        map[string][]int
	bySingleEnvLower map[string][]int
	bySSHHostLower   map[string][]int
	envByKeyExact    map[string][]int
	envByKeyLower    map[string][]int
	passkeyIndices   []int
	passkeyByCredID  map[string][]int
	passkeyByRPID    map[string][]int
	hostIndices      []int
	totpIndices      []int
	sysCount         int
	sshCount         int
	loginCount       int
	passkeyCount     int
}

type Service struct {
	stateDir    string
	store       StorageBackend
	keyring     *Keyring
	mu          sync.Mutex
	identityFn  func() *mesh.Identity
	peerPQKeyFn func(peer mesh.PeerID) *mldsa.PublicKey
	hostIDFn    func() string
	sshSockSrv  *SSHAgentServer
	sshSockPath,
	agentTokPath string
	signedKEMMu     sync.RWMutex
	signedKEMPeerID string
	signedKEMCached SignedKEMPublic
	signedKEMValid  bool

	indexMu         sync.RWMutex
	indexGen        uint64
	indexPtr        atomic.Pointer[vaultIndex]
	usageOverlay    map[string]usageOverlayEntry
	hasUsageOverlay atomic.Bool
	metaCache       atomic.Pointer[vaultMetaCache]
}
type ServiceOptions struct {
	StateDir          string
	Store             StorageBackend
	IdentityProvider  func() *mesh.Identity
	PeerPQKeyProvider func(peer mesh.PeerID) *mldsa.PublicKey
	HostIDProvider    func() string
	ExternalTokenPath,
	SSHSocketPath string
}

func NewService(opts ServiceOptions) (*Service, error) {
	if opts.Store == nil {
		return nil, fmt.Errorf("vault storage backend is required")
	}
	kr, err := LoadOrCreateKeyring(opts.StateDir)
	if err != nil {
		return nil, err
	}
	tokPath := strings.TrimSpace(opts.ExternalTokenPath)
	if tokPath == "" && strings.TrimSpace(opts.StateDir) != "" {
		tokPath = filepath.Join(opts.StateDir, "agent-vault.token")
	}
	sshSockPath := strings.TrimSpace(opts.SSHSocketPath)
	if sshSockPath == "" && strings.TrimSpace(opts.StateDir) != "" {
		sshSockPath = filepath.Join(opts.StateDir, "vault-ssh.sock")
	}
	svc := &Service{stateDir: strings.TrimSpace(opts.StateDir), store: opts.Store, keyring: kr, identityFn: opts.IdentityProvider, peerPQKeyFn: opts.PeerPQKeyProvider, hostIDFn: opts.HostIDProvider, agentTokPath: tokPath, sshSockPath: sshSockPath}
	if _ = svc.ensureExternalAgentToken(); svc.IsSSHAgentSockEnabled() {
		_ = svc.reconcilePersistentSSHAgent()
	}
	return svc, nil
}
func (s *Service) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	srv := s.sshSockSrv
	s.sshSockSrv = nil
	s.mu.Unlock()
	if srv != nil {
		srv.Close()
	}
	s.invalidateIndex()
	s.invalidateMetaCache()
	if s.keyring != nil {
		s.keyring.ClearDecryptCache()
	}
}

func (s *Service) loadMetaCache() *vaultMetaCache {
	if mc := s.metaCache.Load(); mc != nil {
		return mc
	}
	extV := strings.ToLower(strings.TrimSpace(s.store.GetVaultMeta(metaExternalAgentEnabled)))
	sshV := strings.ToLower(strings.TrimSpace(s.store.GetVaultMeta(metaSSHAgentSockEnabled)))
	mc := &vaultMetaCache{
		extEnabled: extV == "" || extV == "1" || extV == "true",
		extToken:   strings.TrimSpace(s.store.GetVaultMeta(metaExternalAgentToken)),
		sshEnabled: sshV == "1" || sshV == "true",
	}
	s.metaCache.Store(mc)
	return mc
}

func (s *Service) invalidateMetaCache() {
	if s != nil {
		s.metaCache.Store(nil)
	}
}

func (s *Service) invalidateIndex() {
	if s == nil {
		return
	}
	s.indexMu.Lock()
	s.indexGen++
	s.indexPtr.Store(nil)
	s.usageOverlay = nil
	s.hasUsageOverlay.Store(false)
	s.indexMu.Unlock()
}

func (s *Service) loadIndex() (*vaultIndex, error) {
	if idx := s.indexPtr.Load(); idx != nil {
		return idx, nil
	}
	s.indexMu.RLock()
	gen := s.indexGen
	s.indexMu.RUnlock()

	recs, err := s.store.ListVaultRecords(false)
	if err != nil {
		return nil, err
	}
	idx := buildVaultIndex(recs)

	s.indexMu.Lock()
	if s.indexGen == gen {
		s.indexPtr.Store(idx)
		s.usageOverlay = nil
		s.hasUsageOverlay.Store(false)
	}
	s.indexMu.Unlock()
	return idx, nil
}

func buildSearchBlob(r StoredRecord) string {
	var b strings.Builder
	writeField := func(s string) {
		if s == "" {
			return
		}
		b.WriteString(strings.ToLower(s))
		b.WriteByte(0)
	}
	writeField(r.Title)
	writeField(r.Subtitle)
	writeField(r.Username)
	writeField(r.URL)
	writeField(r.SSHHost)
	writeField(r.TargetNodeID)
	writeField(r.SSHFingerprint)
	writeField(r.PasskeyRPID)
	writeField(r.PasskeyRPName)
	writeField(r.PasskeyCredentialID)
	writeField(r.PasskeyUserDisplayName)
	writeField(r.ExternalSource)
	for _, h := range r.Hosts {
		writeField(h)
	}
	for _, k := range r.EnvKeys {
		writeField(k)
	}
	for _, tag := range r.Tags {
		writeField(tag)
	}
	return b.String()
}

func buildVaultIndex(recs []StoredRecord) *vaultIndex {
	n := len(recs)
	idx := &vaultIndex{
		records:          recs,
		summaries:        make([]ItemSummary, n),
		searchBlobs:      make([]string, n),
		trigrams:         make(map[[3]byte][]int, n*8),
		byID:             make(map[string]int, n),
		byTitleLower:     make(map[string][]int, n),
		byKind:           make(map[string][]int, 4),
		bySubkind:        make(map[string][]int, 2),
		bySingleEnvLower: make(map[string][]int),
		bySSHHostLower:   make(map[string][]int),
		envByKeyExact:    make(map[string][]int),
		envByKeyLower:    make(map[string][]int),
		passkeyByCredID:  make(map[string][]int),
		passkeyByRPID:    make(map[string][]int),
	}
	for i, r := range recs {
		idx.summaries[i] = r.Summary()
		blob := buildSearchBlob(r)
		idx.searchBlobs[i] = blob
		for j := 0; j+3 <= len(blob); j++ {
			b0, b1, b2 := blob[j], blob[j+1], blob[j+2]
			if b0 == 0 || b1 == 0 || b2 == 0 {
				continue
			}
			tri := [3]byte{b0, b1, b2}
			list := idx.trigrams[tri]
			if len(list) == 0 || list[len(list)-1] != i {
				idx.trigrams[tri] = append(list, i)
			}
		}
		idx.byID[r.ID] = i
		if tl := strings.ToLower(r.Title); tl != "" {
			idx.byTitleLower[tl] = append(idx.byTitleLower[tl], i)
		}
		idx.byKind[r.Kind] = append(idx.byKind[r.Kind], i)
		if r.Subkind != "" {
			idx.bySubkind[r.Subkind] = append(idx.bySubkind[r.Subkind], i)
		}
		switch r.Kind {
		case KindSystemKey:
			idx.sysCount++
			if len(r.EnvKeys) == 1 {
				el := strings.ToLower(r.EnvKeys[0])
				idx.bySingleEnvLower[el] = append(idx.bySingleEnvLower[el], i)
			}
			if r.Subkind == SubkindAPIEnv {
				for _, ek := range r.EnvKeys {
					idx.envByKeyExact[ek] = append(idx.envByKeyExact[ek], i)
					ekl := strings.ToLower(ek)
					idx.envByKeyLower[ekl] = append(idx.envByKeyLower[ekl], i)
				}
			}
		case KindSSHKey:
			idx.sshCount++
		case KindWebsiteLogin:
			idx.loginCount++
			idx.hostIndices = append(idx.hostIndices, i)
		case KindPasskey:
			idx.passkeyCount++
			idx.passkeyIndices = append(idx.passkeyIndices, i)
			idx.hostIndices = append(idx.hostIndices, i)
			if r.PasskeyCredentialID != "" {
				idx.passkeyByCredID[r.PasskeyCredentialID] = append(idx.passkeyByCredID[r.PasskeyCredentialID], i)
			}
			if r.PasskeyRPID != "" {
				rpl := strings.ToLower(r.PasskeyRPID)
				idx.passkeyByRPID[rpl] = append(idx.passkeyByRPID[rpl], i)
			}
		}
		if r.SSHHost != "" {
			shl := strings.ToLower(r.SSHHost)
			idx.bySSHHostLower[shl] = append(idx.bySSHHostLower[shl], i)
		}
		if r.HasTOTP {
			idx.totpIndices = append(idx.totpIndices, i)
		}
	}
	return idx
}

func matchesQueryIndexed(idx *vaultIndex, i int, q string) bool {
	if strings.IndexByte(q, 0) >= 0 {
		return matchesQuery(idx.records[i], q)
	}
	return strings.Contains(idx.searchBlobs[i], q)
}

// trigramCandidates returns the shortest trigram posting list for q (len >= 3, no NUL).
// Returns (list, true) when trigram narrowing applies, or (nil, false) to fall back to full scan.
func (idx *vaultIndex) trigramCandidates(q string) ([]int, bool) {
	if len(q) < 3 || strings.IndexByte(q, 0) >= 0 {
		return nil, false
	}
	t1 := [3]byte{q[0], q[1], q[2]}
	best := idx.trigrams[t1]
	if len(best) == 0 {
		return nil, true
	}
	if len(q) > 3 {
		t2 := [3]byte{q[len(q)-3], q[len(q)-2], q[len(q)-1]}
		if t2 != t1 {
			l2 := idx.trigrams[t2]
			if len(l2) < len(best) {
				best = l2
				if len(best) == 0 {
					return nil, true
				}
			}
		}
		if len(q) >= 6 {
			mid := len(q)/2 - 1
			t3 := [3]byte{q[mid], q[mid+1], q[mid+2]}
			if t3 != t1 && t3 != t2 {
				l3 := idx.trigrams[t3]
				if len(l3) < len(best) {
					best = l3
				}
			}
		}
	}
	return best, true
}
func (s *Service) Keyring() *Keyring {
	if s == nil {
		return nil
	}
	return s.keyring
}
func (s *Service) originHost() string {
	if s != nil && s.hostIDFn != nil {
		if h := strings.TrimSpace(s.hostIDFn()); h != "" {
			return h
		}
	}
	return "local"
}
func (s *Service) meshIdentity() *mesh.Identity {
	if s != nil && s.identityFn != nil {
		return s.identityFn()
	}
	return nil
}
func nowTimestampUTC() string {
	return time.Now().UTC().Format("2006-01-02T15:04:05.000000000Z")
}
func (s *Service) IsExternalAgentEnabled() bool {
	if s == nil || s.store == nil {
		return false
	}
	return s.loadMetaCache().extEnabled
}
func (s *Service) IsSSHAgentSockEnabled() bool {
	if s == nil || s.store == nil {
		return false
	}
	return s.loadMetaCache().sshEnabled
}
func boolMeta(v bool) string {
	if v {
		return "1"
	}
	return "0"
}

func fallbackStr(cur, prev string) string {
	if cur != "" {
		return cur
	}
	return prev
}

func joinNonEmpty(sep string, parts ...string) string {
	var nonEmpty []string
	for _, p := range parts {
		if p != "" {
			nonEmpty = append(nonEmpty, p)
		}
	}
	return strings.Join(nonEmpty, sep)
}

func (s *Service) SetConfig(externalAgentEnabled *bool, sshAgentSockEnabled *bool) (VaultStatus, error) {
	if s == nil {
		return VaultStatus{}, ErrInvalidInput
	}
	if externalAgentEnabled != nil {
		if err := s.store.SetVaultMeta(metaExternalAgentEnabled, boolMeta(*externalAgentEnabled)); err != nil {
			return VaultStatus{}, err
		}
		s.invalidateMetaCache()
		_ = s.ensureExternalAgentToken()
	}
	if sshAgentSockEnabled != nil {
		if err := s.store.SetVaultMeta(metaSSHAgentSockEnabled, boolMeta(*sshAgentSockEnabled)); err != nil {
			return VaultStatus{}, err
		}
		s.invalidateMetaCache()
		if err := s.reconcilePersistentSSHAgent(); err != nil {
			return VaultStatus{}, err
		}
	}
	return s.Status()
}
func (s *Service) ensureExternalAgentToken() error {
	if s == nil || s.store == nil {
		return nil
	}
	if !s.IsExternalAgentEnabled() {
		if s.agentTokPath != "" {
			_ = os.Remove(s.agentTokPath)
		}
		return nil
	}
	tok := s.loadMetaCache().extToken
	if !strings.HasPrefix(tok, ExternalAgentTokenPrefix) || len(tok) < len(ExternalAgentTokenPrefix)+32 {
		var b [24]byte
		if _, err := rand.Read(b[:]); err != nil {
			return err
		}
		tok = ExternalAgentTokenPrefix + hex.EncodeToString(b[:])
		if err := s.store.SetVaultMeta(metaExternalAgentToken, tok); err != nil {
			return err
		}
		s.invalidateMetaCache()
	}
	if s.agentTokPath != "" {
		if err := os.MkdirAll(filepath.Dir(s.agentTokPath), 0o700); err == nil {
			_ = os.WriteFile(s.agentTokPath, []byte(tok+"\n"), 0o600)
			_ = os.Chmod(s.agentTokPath, 0o600)
		}
	}
	return nil
}
func (s *Service) VerifyExternalAgentToken(got string) bool {
	if s == nil || s.store == nil {
		return false
	}
	mc := s.loadMetaCache()
	if !mc.extEnabled || mc.extToken == "" {
		return false
	}
	if got = strings.TrimSpace(got); !strings.HasPrefix(got, ExternalAgentTokenPrefix) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(mc.extToken)) == 1
}
func (s *Service) ExternalAgentTokenPath() string {
	if s == nil {
		return ""
	}
	return s.agentTokPath
}
func (s *Service) Status() (VaultStatus, error) {
	idx, err := s.loadIndex()
	if err != nil {
		return VaultStatus{}, err
	}
	audits, _ := s.store.ListVaultAudit(15)
	if audits == nil {
		audits = []AuditEntry{}
	}
	s.mu.Lock()
	sockRunning := s.sshSockSrv != nil
	sockPath := ""
	if sockRunning {
		sockPath = s.sshSockSrv.SocketPath()
	}
	s.mu.Unlock()
	extEnabled := s.IsExternalAgentEnabled()
	tokPath := ""
	if extEnabled {
		tokPath = s.agentTokPath
	}
	return VaultStatus{
		Unlocked:               true,
		Suite:                  PQCSuiteV1,
		ActiveKeyID:            s.keyring.ActiveKeyID(),
		KeyCount:               s.keyring.KeyCount(),
		KEMPublicFingerprint:   s.keyring.KEMPublicFingerprint(),
		TotalItems:             len(idx.records),
		SystemKeyCount:         idx.sysCount,
		SSHKeyCount:            idx.sshCount,
		WebsiteLoginCount:      idx.loginCount,
		PasskeyCount:           idx.passkeyCount,
		ExternalAgentEnabled:   extEnabled,
		ExternalAgentTokenPath: tokPath,
		SSHAgentSockEnabled:    sockRunning,
		SSHAgentSockPath:       sockPath,
		RecentAudit:            audits,
	}, nil
}
func (s *Service) ListItems(kindFilter, query, callerBotID string) ([]ItemSummary, error) {
	idx, err := s.loadIndex()
	if err != nil {
		return nil, err
	}
	kf := strings.ToLower(strings.TrimSpace(kindFilter))
	q := strings.ToLower(strings.TrimSpace(query))
	botID := strings.TrimSpace(callerBotID)

	var indices []int
	useAll := kf == "" || kf == "all"
	filterByKind := false
	if !useAll {
		if ks, ok := idx.byKind[kf]; ok {
			indices = ks
		} else if sks, ok := idx.bySubkind[kf]; ok {
			indices = sks
		} else {
			return []ItemSummary{}, nil
		}
	}
	if q != "" {
		if triCands, ok := idx.trigramCandidates(q); ok {
			if len(triCands) == 0 {
				return []ItemSummary{}, nil
			}
			if useAll || len(triCands) < len(indices) {
				filterByKind = !useAll
				useAll = false
				indices = triCands
			}
		}
	}

	var overlay map[string]usageOverlayEntry
	if s.hasUsageOverlay.Load() {
		s.indexMu.RLock()
		if len(s.usageOverlay) > 0 {
			overlay = make(map[string]usageOverlayEntry, len(s.usageOverlay))
			for k, v := range s.usageOverlay {
				overlay[k] = v
			}
		}
		s.indexMu.RUnlock()
	}

	capHint := len(idx.records)
	if !useAll {
		capHint = len(indices)
	}
	if q != "" && capHint > 4 {
		capHint = 4
	}
	out := make([]ItemSummary, 0, capHint)
	appendIfMatch := func(i int) {
		r := idx.records[i]
		if filterByKind && r.Kind != kf && r.Subkind != kf {
			return
		}
		if botID != "" && !botAllowed(r.AllowedBots, botID) {
			return
		}
		if q != "" && !matchesQueryIndexed(idx, i, q) {
			return
		}
		sum := idx.summaries[i]
		if ov, ok := overlay[r.ID]; ok {
			sum.LastUsedAt = ov.lastUsedAt
			sum.LastUsedBy = ov.lastUsedBy
			sum.UsageCount += ov.delta
		}
		out = append(out, sum)
	}
	if useAll {
		for i := range idx.records {
			appendIfMatch(i)
		}
	} else {
		for _, i := range indices {
			appendIfMatch(i)
		}
	}
	return out, nil
}
func botAllowed(allowed []string, botID string) bool {
	if len(allowed) == 0 || botID == "" {
		return true
	}
	for _, a := range allowed {
		if a == "*" || strings.EqualFold(strings.TrimSpace(a), botID) {
			return true
		}
	}
	return false
}
func matchesQuery(r StoredRecord, q string) bool {
	for _, f := range []string{
		r.Title, r.Subtitle, r.Username, r.URL, r.SSHHost, r.TargetNodeID,
		r.SSHFingerprint, r.PasskeyRPID, r.PasskeyRPName, r.PasskeyCredentialID,
		r.PasskeyUserDisplayName, r.ExternalSource,
	} {
		if f != "" && strings.Contains(strings.ToLower(f), q) {
			return true
		}
	}
	for _, list := range [][]string{r.Hosts, r.EnvKeys, r.Tags} {
		for _, item := range list {
			if strings.Contains(strings.ToLower(item), q) {
				return true
			}
		}
	}
	return false
}
func (s *Service) UpsertItem(in UpsertInput) (ItemSummary, error) {
	id := strings.TrimSpace(in.ID)
	var existing StoredRecord
	var isUpdate bool
	if id != "" {
		rec, ok, err := s.store.GetVaultRecord(id, false)
		if err != nil {
			return ItemSummary{}, err
		}
		if ok {
			existing = rec
			isUpdate = true
		}
	}
	if id == "" {
		id = NewItemID()
	}
	var prevPayload SecretPayload
	if isUpdate {
		if dec, err := s.keyring.DecryptPayload(existing); err == nil {
			prevPayload = dec
		}
	}
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	if kind == "" && isUpdate {
		kind = existing.Kind
	}
	switch kind {
	case KindSystemKey, KindSSHKey, KindWebsiteLogin, KindPasskey:
	default:
		return ItemSummary{}, fmt.Errorf("%w: %q", ErrInvalidKind, in.Kind)
	}
	subkind := strings.ToLower(strings.TrimSpace(in.Subkind))
	if kind == KindSystemKey {
		if subkind == "" {
			if isUpdate && existing.Subkind != "" {
				subkind = existing.Subkind
			} else if len(in.Env) > 0 {
				subkind = SubkindAPIEnv
			} else {
				subkind = SubkindOSPassword
			}
		}
		if subkind != SubkindOSPassword && subkind != SubkindAPIEnv {
			return ItemSummary{}, fmt.Errorf("%w: system_key subkind %q", ErrInvalidInput, subkind)
		}
	} else {
		subkind = ""
	}
	title := strings.TrimSpace(in.Title)
	if title == "" && isUpdate {
		title = existing.Title
	}
	payload := prevPayload
	if in.Note != nil {
		payload.Note = strings.TrimSpace(*in.Note)
	}
	if in.CustomFields != nil {
		payload.CustomFields = in.CustomFields
	}
	var (
		rawURL            = strings.TrimSpace(in.URL)
		hosts             []string
		username          = strings.TrimSpace(in.Username)
		envKeys           []string
		sshPub            string
		sshFP             string
		sshAlg            string
		sshHost           = strings.TrimSpace(in.SSHHost)
		sshPort           = in.SSHPort
		targetNodeID      = strings.TrimSpace(in.TargetNodeID)
		subtitle          string
		pkRPID            = strings.ToLower(strings.TrimSpace(in.PasskeyRPID))
		pkRPName          = strings.TrimSpace(in.PasskeyRPName)
		pkCredID          = strings.TrimSpace(in.PasskeyCredentialID)
		pkUserHandle      = strings.TrimSpace(in.PasskeyUserHandle)
		pkUserDisplayName = strings.TrimSpace(in.PasskeyUserDisplayName)
		pkAlg             = in.PasskeyAlgorithm
		pkSignCount       = in.PasskeySignCount
		pkTransports      = normalizeStringList(in.PasskeyTransports)
		pkBackupEligible  bool
		pkBackupState     bool
		otpType           = strings.ToLower(strings.TrimSpace(in.OTPType))
		otpCounter        uint64
		externalSource    = strings.ToLower(strings.TrimSpace(in.ExternalSource))
	)
	if isUpdate {
		rawURL = fallbackStr(rawURL, existing.URL)
		if in.Username == "" {
			username = fallbackStr(username, existing.Username)
		}
		sshHost = fallbackStr(sshHost, existing.SSHHost)
		if sshPort == 0 {
			sshPort = existing.SSHPort
		}
		targetNodeID = fallbackStr(targetNodeID, existing.TargetNodeID)
		pkRPID = fallbackStr(pkRPID, existing.PasskeyRPID)
		pkRPName = fallbackStr(pkRPName, existing.PasskeyRPName)
		pkCredID = fallbackStr(pkCredID, existing.PasskeyCredentialID)
		pkUserHandle = fallbackStr(pkUserHandle, existing.PasskeyUserHandle)
		pkUserDisplayName = fallbackStr(pkUserDisplayName, existing.PasskeyUserDisplayName)
		if pkAlg == 0 {
			pkAlg = existing.PasskeyAlgorithm
		}
		if pkSignCount < existing.PasskeySignCount {
			pkSignCount = existing.PasskeySignCount
		}
		if in.PasskeyTransports == nil {
			pkTransports = existing.PasskeyTransports
		}
		pkBackupEligible = existing.PasskeyBackupEligible
		pkBackupState = existing.PasskeyBackupState
		otpType = fallbackStr(otpType, existing.OTPType)
		otpCounter = existing.OTPCounter
		externalSource = fallbackStr(externalSource, existing.ExternalSource)
	}
	if in.PasskeyBackupEligible != nil {
		pkBackupEligible = *in.PasskeyBackupEligible
	}
	if in.PasskeyBackupState != nil {
		pkBackupState = *in.PasskeyBackupState
	}
	if in.OTPCounter != nil {
		otpCounter = *in.OTPCounter
	}
	if in.RecoveryCodes != nil {
		payload.RecoveryCodes = NormalizeRecoveryCodes(in.RecoveryCodes)
	}
	switch kind {
	case KindSystemKey:
		if subkind == SubkindOSPassword {
			if in.Password != nil {
				payload.Password = *in.Password
			}
			if strings.TrimSpace(payload.Password) == "" {
				return ItemSummary{}, fmt.Errorf("%w: system password is required", ErrInvalidInput)
			}
			if payload.Env = nil; title == "" {
				if targetNodeID != "" {
					title = targetNodeID + " sudo"
				} else {
					title = "System Password"
				}
			}
			subtitle = joinNonEmpty(" · ", username, targetNodeID)
		} else {
			if in.Env != nil {
				cleanedEnv := make(map[string]string, len(in.Env))
				for k, v := range in.Env {
					if k = strings.TrimSpace(k); k == "" {
						continue
					}
					if !isValidEnvKey(k) || isDangerousEnvKey(k) {
						return ItemSummary{}, fmt.Errorf("%w: invalid or dangerous environment variable name %q", ErrInvalidInput, k)
					}
					cleanedEnv[k] = v
				}
				payload.Env = cleanedEnv
			} else if in.Password != nil && username != "" && isValidEnvKey(username) {
				payload.Env = map[string]string{username: *in.Password}
				username = ""
			}
			if len(payload.Env) == 0 {
				return ItemSummary{}, fmt.Errorf("%w: at least one environment variable is required", ErrInvalidInput)
			}
			payload.Password = ""
			for k := range payload.Env {
				envKeys = append(envKeys, k)
			}
			sort.Strings(envKeys)
			if title == "" {
				if len(envKeys) == 1 {
					title = envKeys[0]
				} else {
					title = fmt.Sprintf("Env Bundle (%d keys)", len(envKeys))
				}
			}
			if len(envKeys) <= 3 {
				subtitle = strings.Join(envKeys, ", ")
			} else {
				subtitle = fmt.Sprintf("%s +%d", strings.Join(envKeys[:2], ", "), len(envKeys)-2)
			}
		}
	case KindSSHKey:
		if in.GenerateSSH {
			comment := title
			if comment == "" {
				comment = "pebble-vault"
			}
			privPEM, pubLine, fp, alg, gErr := GenerateEd25519SSHKey(comment)
			if gErr != nil {
				return ItemSummary{}, gErr
			}
			payload.PrivateKey = privPEM
			payload.Passphrase = ""
			sshPub = strings.TrimSpace(pubLine)
			sshFP = fp
			sshAlg = alg
		} else {
			if in.PrivateKey != nil {
				payload.PrivateKey = strings.TrimSpace(*in.PrivateKey) + "\n"
			}
			if in.Passphrase != nil {
				payload.Passphrase = *in.Passphrase
			}
			if strings.TrimSpace(payload.PrivateKey) == "" {
				return ItemSummary{}, fmt.Errorf("%w: SSH private key is required", ErrInvalidInput)
			}
			_, pubLine, fp, alg, pErr := ParseSSHPrivateKey(payload.PrivateKey, payload.Passphrase)
			if pErr != nil {
				return ItemSummary{}, fmt.Errorf("%w: %v", ErrInvalidInput, pErr)
			}
			sshPub = strings.TrimSpace(pubLine)
			sshFP = fp
			sshAlg = alg
		}
		if sshPort <= 0 {
			sshPort = 22
		}
		if title == "" {
			if sshHost != "" {
				title = sshHost
			} else {
				title = "SSH Key"
			}
		}
		var hostSpec, shortFP string
		if sshHost != "" {
			hostSpec = sshHost
			if username != "" {
				hostSpec = username + "@" + hostSpec
			}
			if sshPort != 22 && sshPort > 0 {
				hostSpec = fmt.Sprintf("%s:%d", hostSpec, sshPort)
			}
		}
		if sshFP != "" {
			shortFP = sshFP
			if len(shortFP) > 22 {
				shortFP = shortFP[:22] + "..."
			}
		}
		subtitle = joinNonEmpty(" · ", hostSpec, shortFP)
	case KindWebsiteLogin:
		if in.Password != nil {
			payload.Password = *in.Password
		}
		if in.TOTPSecret != nil {
			totpRaw := strings.TrimSpace(*in.TOTPSecret)
			if totpRaw != "" {
				cfg, tErr := ParseTOTPSecret(totpRaw)
				if tErr != nil {
					return ItemSummary{}, fmt.Errorf("%w: %v", ErrInvalidInput, tErr)
				}
				if otpType == "" {
					otpType = cfg.Type
				}
				if in.OTPCounter == nil && cfg.Counter > 0 {
					otpCounter = cfg.Counter
				}
				if payload.OTPAlgorithm == "" {
					payload.OTPAlgorithm = cfg.Alg
				}
				if payload.OTPDigits == 0 {
					payload.OTPDigits = cfg.Digits
				}
				if payload.OTPPeriod == 0 {
					payload.OTPPeriod = cfg.Period
				}
			} else {
				otpType = ""
				otpCounter = 0
				payload.OTPType = ""
				payload.OTPCounter = 0
				payload.OTPAlgorithm = ""
				payload.OTPDigits = 0
				payload.OTPPeriod = 0
			}
			payload.TOTPSecret = totpRaw
		}
		if strings.TrimSpace(payload.TOTPSecret) != "" {
			if otpType == "" {
				otpType = OTPTypeTOTP
			} else {
				otpType = NormalizeOTPType(otpType)
			}
			payload.OTPType = otpType
			payload.OTPCounter = otpCounter
			if strings.TrimSpace(in.OTPAlgorithm) != "" {
				payload.OTPAlgorithm = strings.ToUpper(strings.TrimSpace(in.OTPAlgorithm))
			}
			if in.OTPDigits > 0 {
				payload.OTPDigits = in.OTPDigits
			}
			if in.OTPPeriod > 0 {
				payload.OTPPeriod = in.OTPPeriod
			}
		}
		if strings.TrimSpace(payload.Password) == "" && strings.TrimSpace(payload.TOTPSecret) == "" && len(payload.RecoveryCodes) == 0 {
			return ItemSummary{}, fmt.Errorf("%w: password, OTP secret, or recovery codes required", ErrInvalidInput)
		}
		extraHosts := in.Hosts
		if extraHosts == nil && isUpdate {
			extraHosts = existing.Hosts
		}
		if hosts = NormalizeHosts(rawURL, extraHosts); title == "" {
			if len(hosts) > 0 {
				title = hosts[0]
			} else if username != "" {
				title = username
			} else {
				title = "Website Login"
			}
		}
		var primaryHost string
		if len(hosts) > 0 {
			primaryHost = hosts[0]
		}
		subtitle = joinNonEmpty(" · ", primaryHost, username)
	case KindPasskey:
		if pkRPID == "" && rawURL != "" {
			pkRPID = ExtractHost(rawURL)
		}
		if in.GeneratePasskey {
			mat, gErr := GeneratePasskey(pkRPID, pkRPName, username, pkUserDisplayName, pkAlg)
			if gErr != nil {
				return ItemSummary{}, gErr
			}
			pkRPID = mat.RPID
			pkRPName = mat.RPName
			pkCredID = mat.CredentialID
			pkUserHandle = mat.UserHandle
			pkUserDisplayName = mat.DisplayName
			pkAlg = mat.Algorithm
			if len(pkTransports) == 0 {
				pkTransports = mat.Transports
			}
			if in.PasskeyBackupEligible == nil {
				pkBackupEligible = mat.BackupEligible
			}
			if in.PasskeyBackupState == nil {
				pkBackupState = mat.BackupState
			}
			payload.PasskeyPrivateKey = mat.PrivateKeyPEM
		} else {
			if in.PasskeyPrivateKey != nil {
				normPEM, detAlg, pErr := NormalizePasskeyPrivateKeyPEM(*in.PasskeyPrivateKey)
				if pErr != nil {
					return ItemSummary{}, fmt.Errorf("%w: %v", ErrInvalidInput, pErr)
				}
				payload.PasskeyPrivateKey = normPEM
				if pkAlg == 0 {
					pkAlg = detAlg
				}
			}
			if strings.TrimSpace(payload.PasskeyPrivateKey) == "" {
				return ItemSummary{}, fmt.Errorf("%w: passkey private key is required (or set generatePasskey=true)", ErrInvalidInput)
			}
			if pkRPID == "" {
				return ItemSummary{}, fmt.Errorf("%w: passkey rpId is required", ErrInvalidInput)
			}
			if pkAlg == 0 {
				if _, detAlg, pErr := ParsePasskeyPrivateKey(payload.PasskeyPrivateKey); pErr == nil {
					pkAlg = detAlg
				}
			}
			if len(pkTransports) == 0 {
				pkTransports = []string{"internal", "hybrid"}
			}
		}
		if rawURL == "" && pkRPID != "" {
			rawURL = "https://" + pkRPID
		}
		extraHosts := in.Hosts
		if extraHosts == nil && isUpdate {
			extraHosts = existing.Hosts
		}
		hosts = NormalizeHosts(rawURL, append(extraHosts, pkRPID))
		if title == "" {
			if pkRPName != "" {
				title = pkRPName
			} else if pkRPID != "" {
				title = pkRPID
			} else {
				title = "Passkey"
			}
		}
		subtitle = joinNonEmpty(" · ", pkRPID, fallbackStr(username, pkUserDisplayName))
	}
	autoApprove := true
	if isUpdate {
		autoApprove = existing.AutoApprove
	}
	if in.AutoApprove != nil {
		autoApprove = *in.AutoApprove
	}
	tags := existing.Tags
	if in.Tags != nil {
		tags = normalizeStringList(in.Tags)
	}
	allowedBots := existing.AllowedBots
	if in.AllowedBots != nil {
		allowedBots = normalizeStringList(in.AllowedBots)
	}
	keyID, saltHex, nonceHex, cipherB64, err := s.keyring.EncryptPayload(id, kind, subkind, payload)
	if err != nil {
		return ItemSummary{}, err
	}
	nowStr := nowTimestampUTC()
	createdAt := nowStr
	if isUpdate && existing.CreatedAt != "" {
		createdAt = existing.CreatedAt
	}
	rec := StoredRecord{
		ID:                     id,
		Kind:                   kind,
		Subkind:                subkind,
		Title:                  title,
		Subtitle:               subtitle,
		URL:                    rawURL,
		Hosts:                  hosts,
		Username:               username,
		EnvKeys:                envKeys,
		SSHPublicKey:           sshPub,
		SSHFingerprint:         sshFP,
		SSHAlgorithm:           sshAlg,
		SSHHost:                sshHost,
		SSHPort:                sshPort,
		TargetNodeID:           targetNodeID,
		Tags:                   tags,
		AutoApprove:            autoApprove,
		AllowedBots:            allowedBots,
		HasTOTP:                strings.TrimSpace(payload.TOTPSecret) != "",
		HasNote:                strings.TrimSpace(payload.Note) != "",
		PasskeyRPID:            pkRPID,
		PasskeyRPName:          pkRPName,
		PasskeyCredentialID:    pkCredID,
		PasskeyUserHandle:      pkUserHandle,
		PasskeyUserDisplayName: pkUserDisplayName,
		PasskeyAlgorithm:       pkAlg,
		PasskeySignCount:       pkSignCount,
		PasskeyTransports:      pkTransports,
		PasskeyBackupEligible:  pkBackupEligible,
		PasskeyBackupState:     pkBackupState,
		OTPType:                otpType,
		OTPCounter:             otpCounter,
		HasRecoveryCodes:       len(payload.RecoveryCodes) > 0,
		ExternalSource:         externalSource,
		KeyID:                  keyID,
		SaltHex:                saltHex,
		NonceHex:               nonceHex,
		CiphertextB64:          cipherB64,
		OriginHost:             s.originHost(),
		LastUsedAt:             existing.LastUsedAt,
		LastUsedBy:             existing.LastUsedBy,
		UsageCount:             existing.UsageCount,
		CreatedAt:              createdAt,
		UpdatedAt:              nowStr,
	}
	if err := s.saveSignedRecord(&rec, true); err != nil {
		return ItemSummary{}, err
	}
	if kind == KindSSHKey && s.IsSSHAgentSockEnabled() {
		_ = s.reconcilePersistentSSHAgent()
	}
	return rec.Summary(), nil
}
func (s *Service) DeleteItem(id string) error {
	id = strings.TrimSpace(id)
	rec, ok, err := s.store.GetVaultRecord(id, false)
	if err != nil {
		return err
	}
	if !ok {
		return ErrItemNotFound
	}
	nowStr := nowTimestampUTC()
	rec.UpdatedAt = nowStr
	rec.DeletedAt = nowStr
	rec.OriginHost = s.originHost()
	if err := s.saveSignedRecord(&rec, true); err != nil {
		return err
	}
	if rec.Kind == KindSSHKey && s.IsSSHAgentSockEnabled() {
		_ = s.reconcilePersistentSSHAgent()
	}
	return nil
}
func (s *Service) RevealItem(id string) (RevealedItem, error) {
	rec, ok, err := s.store.GetVaultRecord(strings.TrimSpace(id), false)
	if err != nil {
		return RevealedItem{}, err
	}
	if !ok {
		return RevealedItem{}, ErrItemNotFound
	}
	payload, err := s.keyring.DecryptPayload(rec)
	if err != nil {
		return RevealedItem{}, err
	}
	out := RevealedItem{Item: rec.Summary(), Secret: payload}
	if strings.TrimSpace(payload.TOTPSecret) != "" {
		otpType := payload.OTPType
		if otpType == "" {
			otpType = rec.OTPType
		}
		counter := payload.OTPCounter
		if rec.OTPCounter > counter {
			counter = rec.OTPCounter
		}
		if otpRes, tErr := GenerateOTP(payload.TOTPSecret, otpType, counter, payload.OTPAlgorithm, payload.OTPDigits, payload.OTPPeriod, time.Now().UTC()); tErr == nil {
			out.TOTPCode = otpRes.Code
			out.TOTPNextCode = otpRes.NextCode
			out.TOTPRemainingSec = otpRes.RemainingSec
			out.OTPType = otpRes.OTPType
		}
	}
	return out, nil
}
func (s *Service) resolveWantNode(targetNodeID string) string {
	wantNode := strings.ToLower(strings.TrimSpace(targetNodeID))
	if wantNode == "local" {
		wantNode = strings.ToLower(s.originHost())
	}
	return wantNode
}

func matchesNodeBinding(recNode, wantNode, rawTargetNode string) bool {
	if recNode == "" {
		return true
	}
	if wantNode == "" {
		return false
	}
	return strings.EqualFold(recNode, wantNode) || strings.EqualFold(recNode, rawTargetNode)
}

func (s *Service) LoadItemForExecution(idOrQuery, kind, targetNodeID, callerBotID string) ([]StoredRecord, error) {
	idx, err := s.loadIndex()
	if err != nil {
		return nil, err
	}
	target := strings.TrimSpace(idOrQuery)
	targetLower := strings.ToLower(target)
	targetHost := ExtractHost(target)
	wantNode := s.resolveWantNode(targetNodeID)

	eligible := func(r StoredRecord) bool {
		if callerBotID != "" && !botAllowed(r.AllowedBots, callerBotID) {
			return false
		}
		if kind != "" && r.Kind != kind && r.Subkind != kind {
			return false
		}
		return matchesNodeBinding(r.TargetNodeID, wantNode, targetNodeID)
	}
	pickNodeSpecific := func(cands []StoredRecord) []StoredRecord {
		if wantNode == "" || len(cands) <= 1 {
			return cands
		}
		var bound []StoredRecord
		for _, c := range cands {
			if strings.EqualFold(c.TargetNodeID, wantNode) || (targetNodeID != "" && strings.EqualFold(c.TargetNodeID, targetNodeID)) {
				bound = append(bound, c)
			}
		}
		if len(bound) > 0 {
			return bound
		}
		return cands
	}

	if target == "" {
		var fuzzy []StoredRecord
		indices := idx.records
		if kind != "" {
			var subset []int
			if ks, ok := idx.byKind[kind]; ok {
				subset = ks
			} else if sks, ok := idx.bySubkind[kind]; ok {
				subset = sks
			}
			for _, i := range subset {
				if r := idx.records[i]; eligible(r) {
					fuzzy = append(fuzzy, r)
				}
			}
			return pickNodeSpecific(fuzzy), nil
		}
		for _, r := range indices {
			if eligible(r) {
				fuzzy = append(fuzzy, r)
			}
		}
		return pickNodeSpecific(fuzzy), nil
	}

	// O(1) exact match lookup across indexed fields.
	var exactIdx []int
	seenExact := func(i int) bool {
		for _, x := range exactIdx {
			if x == i {
				return true
			}
		}
		return false
	}
	addExact := func(i int) {
		if !seenExact(i) && eligible(idx.records[i]) {
			exactIdx = append(exactIdx, i)
		}
	}
	if i, ok := idx.byID[target]; ok {
		addExact(i)
	}
	for _, i := range idx.byTitleLower[targetLower] {
		addExact(i)
	}
	for _, i := range idx.bySingleEnvLower[targetLower] {
		addExact(i)
	}
	for _, i := range idx.passkeyByCredID[target] {
		addExact(i)
	}
	for _, i := range idx.bySSHHostLower[targetLower] {
		r := idx.records[i]
		if targetHost != "" && (r.Kind == KindWebsiteLogin || r.Kind == KindPasskey) {
			continue
		}
		addExact(i)
	}
	if len(exactIdx) > 0 {
		if len(exactIdx) > 1 {
			sort.Ints(exactIdx)
		}
		exact := make([]StoredRecord, len(exactIdx))
		for k, i := range exactIdx {
			exact[k] = idx.records[i]
		}
		return pickNodeSpecific(exact), nil
	}

	if targetHost != "" {
		var hostMatches []StoredRecord
		for _, i := range idx.hostIndices {
			r := idx.records[i]
			if !eligible(r) {
				continue
			}
			matched := r.Kind == KindPasskey && r.PasskeyRPID != "" && HostsMatch(targetHost, r.PasskeyRPID)
			if !matched {
				for _, h := range r.Hosts {
					if HostsMatch(targetHost, h) {
						matched = true
						break
					}
				}
			}
			if matched {
				hostMatches = append(hostMatches, r)
			}
		}
		if len(hostMatches) > 0 {
			return hostMatches, nil
		}
	}

	var fuzzy []StoredRecord
	checkFuzzy := func(i int) {
		r := idx.records[i]
		if !eligible(r) {
			return
		}
		if targetHost != "" && (r.Kind == KindWebsiteLogin || r.Kind == KindPasskey) {
			return
		}
		if matchesQueryIndexed(idx, i, targetLower) {
			fuzzy = append(fuzzy, r)
		}
	}
	if kind != "" {
		if ks, ok := idx.byKind[kind]; ok {
			for _, i := range ks {
				checkFuzzy(i)
			}
		} else if sks, ok := idx.bySubkind[kind]; ok {
			for _, i := range sks {
				checkFuzzy(i)
			}
		}
	} else {
		for i := range idx.records {
			checkFuzzy(i)
		}
	}
	return pickNodeSpecific(fuzzy), nil
}
func (s *Service) saveSignedRecord(rec *StoredRecord, evictDecrypt bool) error {
	if err := SignRecordHybrid(rec, s.meshIdentity()); err != nil {
		return err
	}
	if err := s.store.UpsertVaultRecord(*rec); err != nil {
		return err
	}
	if evictDecrypt {
		s.keyring.EvictDecryptCache(rec.ID)
	}
	s.invalidateIndex()
	return nil
}
func (s *Service) DecryptRecord(rec StoredRecord) (SecretPayload, error) {
	return s.keyring.DecryptPayload(rec)
}
func (s *Service) ResolveEnvRefs(refs []string, targetNodeID, callerBotID string) (map[string]string, []StoredRecord, []string, error) {
	if len(refs) == 0 {
		return nil, nil, nil, nil
	}
	idx, err := s.loadIndex()
	if err != nil {
		return nil, nil, nil, err
	}
	wantNode := s.resolveWantNode(targetNodeID)
	isEligibleEnv := func(r *StoredRecord) bool {
		if r.Kind != KindSystemKey || r.Subkind != SubkindAPIEnv {
			return false
		}
		if callerBotID != "" && !botAllowed(r.AllowedBots, callerBotID) {
			return false
		}
		return matchesNodeBinding(r.TargetNodeID, wantNode, targetNodeID)
	}
	isNodeMatch := func(r *StoredRecord) bool {
		return wantNode != "" && r.TargetNodeID != "" && (strings.EqualFold(r.TargetNodeID, wantNode) || strings.EqualFold(r.TargetNodeID, targetNodeID))
	}
	pickBestIndex := func(indices []int) (int, bool) {
		best := -1
		for _, i := range indices {
			c := &idx.records[i]
			if !isEligibleEnv(c) {
				continue
			}
			if best < 0 {
				best = i
				continue
			}
			b := &idx.records[best]
			bm, cm := isNodeMatch(b), isNodeMatch(c)
			if cm && !bm {
				best = i
				continue
			}
			if bm == cm && c.UpdatedAt > b.UpdatedAt {
				best = i
			}
		}
		return best, best >= 0
	}
	resolved := make(map[string]string, len(refs))
	used := make([]StoredRecord, 0, len(refs))
	var missing []string
	addUsed := func(rec *StoredRecord) {
		for i := range used {
			if used[i].ID == rec.ID {
				return
			}
		}
		used = append(used, *rec)
	}
	resolveByID := func(rec *StoredRecord, ref string) {
		added := false
		dErr := s.keyring.decryptPayloadView(rec, func(sec SecretPayload) {
			for k, v := range sec.Env {
				if k = strings.TrimSpace(k); k != "" && !isDangerousEnvKey(k) {
					resolved[k] = v
					added = true
				}
			}
		})
		if dErr != nil || !added {
			missing = append(missing, ref)
			return
		}
		addUsed(rec)
	}
	for _, rawRef := range refs {
		ref := strings.TrimSpace(rawRef)
		if ref == "" {
			continue
		}
		if i, ok := idx.byID[ref]; ok {
			if rec := &idx.records[i]; isEligibleEnv(rec) {
				resolveByID(rec, ref)
				continue
			}
		}
		chosenIdx, ok := pickBestIndex(idx.envByKeyExact[ref])
		if !ok {
			chosenIdx, ok = pickBestIndex(idx.envByKeyLower[strings.ToLower(ref)])
		}
		if !ok {
			// Fallback for records written directly to store bypassing Service.
			if rec, foundInStore, gErr := s.store.GetVaultRecord(ref, false); gErr == nil && foundInStore {
				s.invalidateIndex()
				if reloaded, rErr := s.loadIndex(); rErr == nil {
					idx = reloaded
				}
				if isEligibleEnv(&rec) {
					resolveByID(&rec, ref)
					continue
				}
			}
			missing = append(missing, ref)
			continue
		}
		chosen := &idx.records[chosenIdx]
		var envKey, val string
		found := false
		dErr := s.keyring.decryptPayloadView(chosen, func(sec SecretPayload) {
			if v, ok := sec.Env[ref]; ok {
				envKey, val, found = ref, v, true
				return
			}
			for k, v := range sec.Env {
				if strings.EqualFold(k, ref) {
					envKey, val, found = k, v, true
					return
				}
			}
		})
		if dErr != nil || !found || isDangerousEnvKey(envKey) {
			missing = append(missing, ref)
			continue
		}
		resolved[envKey] = val
		addUsed(chosen)
	}
	if len(used) > 1 {
		sort.Slice(used, func(i, j int) bool { return used[i].ID < used[j].ID })
	}
	return resolved, used, missing, nil
}
func (s *Service) RecordUsage(rec StoredRecord, actorKind, actorID, callerCwd, action string) {
	nowStr := nowTimestampUTC()
	_ = s.store.TouchVaultUsage(rec.ID, actorID, nowStr)
	_ = s.store.AppendVaultAudit(AuditEntry{ItemID: rec.ID, ItemTitle: rec.Title, ActorKind: actorKind, ActorID: actorID, CallerCwd: callerCwd, Action: action, CreatedAt: nowStr})
	s.indexMu.Lock()
	if s.usageOverlay == nil {
		s.usageOverlay = make(map[string]usageOverlayEntry, 4)
	}
	ov := s.usageOverlay[rec.ID]
	ov.lastUsedAt = nowStr
	ov.lastUsedBy = actorID
	ov.delta++
	s.usageOverlay[rec.ID] = ov
	s.hasUsageOverlay.Store(true)
	s.indexMu.Unlock()
}

func (s *Service) AssertPasskey(req PasskeyAssertRequest, callerBotID, actorKind, actorID, callerCwd string, isOwner bool) (PasskeyAssertResponse, error) {
	idx, err := s.loadIndex()
	if err != nil {
		return PasskeyAssertResponse{}, err
	}
	wantID := strings.TrimSpace(req.ItemID)
	wantCred := strings.TrimSpace(req.CredentialID)
	wantRP := strings.ToLower(strings.TrimSpace(req.RPID))
	if wantRP == "" && strings.TrimSpace(req.Origin) != "" {
		wantRP = ExtractHost(req.Origin)
	}

	var matched []StoredRecord
	var deniedByBot bool
	checkCand := func(r StoredRecord) {
		if r.Kind != KindPasskey {
			return
		}
		if callerBotID != "" && !botAllowed(r.AllowedBots, callerBotID) {
			deniedByBot = true
			return
		}
		matched = append(matched, r)
	}
	switch {
	case wantID != "":
		if i, ok := idx.byID[wantID]; ok {
			checkCand(idx.records[i])
		}
	case wantCred != "":
		for _, i := range idx.passkeyByCredID[wantCred] {
			checkCand(idx.records[i])
		}
	case wantRP != "":
		for _, i := range idx.passkeyIndices {
			r := idx.records[i]
			if strings.EqualFold(r.PasskeyRPID, wantRP) || HostsMatch(wantRP, r.PasskeyRPID) {
				checkCand(r)
			}
		}
	}
	if len(matched) == 0 {
		if deniedByBot {
			return PasskeyAssertResponse{}, ErrPermissionDenied
		}
		return PasskeyAssertResponse{}, ErrPasskeyNotFound
	}
	// Prefer exact credentialId or exact rpId match when multiple passkeys exist.
	chosen := matched[0]
	if len(matched) > 1 {
		for _, m := range matched {
			if wantCred != "" && m.PasskeyCredentialID == wantCred {
				chosen = m
				break
			}
			if wantRP != "" && strings.EqualFold(m.PasskeyRPID, wantRP) {
				chosen = m
				break
			}
		}
	}
	if !isOwner && !chosen.AutoApprove {
		return PasskeyAssertResponse{}, ErrAutoApproveDenied
	}
	sec, err := s.keyring.DecryptPayload(chosen)
	if err != nil {
		return PasskeyAssertResponse{}, err
	}
	resp, nextCount, err := BuildPasskeyAssertion(chosen, sec, req)
	if err != nil {
		return PasskeyAssertResponse{}, err
	}
	chosen.PasskeySignCount = nextCount
	chosen.UpdatedAt = nowTimestampUTC()
	chosen.OriginHost = s.originHost()
	if err := s.saveSignedRecord(&chosen, false); err != nil {
		return PasskeyAssertResponse{}, err
	}
	s.RecordUsage(chosen, actorKind, actorID, callerCwd, "passkey_assert")
	return resp, nil
}

func (s *Service) GetOTP(req OTPRequest, callerBotID, actorKind, actorID, callerCwd string, isOwner bool) (OTPResult, error) {
	idx, err := s.loadIndex()
	if err != nil {
		return OTPResult{}, err
	}
	wantID := strings.TrimSpace(req.ItemID)
	wantHost := ExtractHost(req.URL)
	if wantHost == "" {
		wantHost = ExtractHost(req.Domain)
	}
	if wantHost == "" {
		wantHost = strings.ToLower(strings.TrimSpace(req.Domain))
	}
	wantUser := strings.ToLower(strings.TrimSpace(req.Username))

	var matched []StoredRecord
	var deniedByBot bool
	checkOTP := func(r StoredRecord) {
		if !r.HasTOTP {
			return
		}
		if wantUser != "" && !strings.EqualFold(strings.TrimSpace(r.Username), wantUser) {
			return
		}
		if callerBotID != "" && !botAllowed(r.AllowedBots, callerBotID) {
			deniedByBot = true
			return
		}
		matched = append(matched, r)
	}
	if wantID != "" {
		if i, ok := idx.byID[wantID]; ok {
			checkOTP(idx.records[i])
		}
		if len(matched) == 0 {
			for _, i := range idx.byTitleLower[strings.ToLower(wantID)] {
				if idx.records[i].ID != wantID {
					checkOTP(idx.records[i])
				}
			}
		}
	} else if wantHost != "" {
		for _, i := range idx.totpIndices {
			r := idx.records[i]
			isMatch := false
			for _, h := range r.Hosts {
				if HostsMatch(wantHost, h) {
					isMatch = true
					break
				}
			}
			if !isMatch && strings.Contains(strings.ToLower(r.Title), wantHost) {
				isMatch = true
			}
			if isMatch {
				checkOTP(r)
			}
		}
	}
	if len(matched) == 0 {
		if deniedByBot {
			return OTPResult{}, ErrPermissionDenied
		}
		if wantID != "" {
			if i, ok := idx.byID[wantID]; ok {
				rec := idx.records[i]
				if callerBotID != "" && !botAllowed(rec.AllowedBots, callerBotID) {
					return OTPResult{}, ErrPermissionDenied
				}
				return OTPResult{}, ErrOTPNotConfigured
			}
		}
		return OTPResult{}, ErrItemNotFound
	}
	chosen := matched[0]
	if !isOwner && !chosen.AutoApprove {
		return OTPResult{}, ErrAutoApproveDenied
	}
	sec, err := s.keyring.DecryptPayload(chosen)
	if err != nil {
		return OTPResult{}, err
	}
	if strings.TrimSpace(sec.TOTPSecret) == "" {
		return OTPResult{}, ErrOTPNotConfigured
	}
	otpType := sec.OTPType
	if otpType == "" {
		otpType = chosen.OTPType
	}
	counter := sec.OTPCounter
	if chosen.OTPCounter > counter {
		counter = chosen.OTPCounter
	}
	res, err := GenerateOTP(sec.TOTPSecret, otpType, counter, sec.OTPAlgorithm, sec.OTPDigits, sec.OTPPeriod, time.Now().UTC())
	if err != nil {
		return OTPResult{}, err
	}
	res.ItemID = chosen.ID
	res.Title = chosen.Title
	res.RecoveryCodesCount = len(sec.RecoveryCodes)
	if res.OTPType == OTPTypeHOTP && req.AdvanceCounter {
		nextCounter := counter + 1
		chosen.OTPCounter = nextCounter
		sec.OTPCounter = nextCounter
		keyID, saltHex, nonceHex, cipherB64, encErr := s.keyring.EncryptPayload(chosen.ID, chosen.Kind, chosen.Subkind, sec)
		if encErr != nil {
			return OTPResult{}, encErr
		}
		chosen.KeyID = keyID
		chosen.SaltHex = saltHex
		chosen.NonceHex = nonceHex
		chosen.CiphertextB64 = cipherB64
		chosen.UpdatedAt = nowTimestampUTC()
		chosen.OriginHost = s.originHost()
		if err := s.saveSignedRecord(&chosen, true); err != nil {
			return OTPResult{}, err
		}
	}
	s.RecordUsage(chosen, actorKind, actorID, callerCwd, "otp")
	return res, nil
}

func (s *Service) ListMatchingPasskeys(urlOrDomain, callerBotID string) []PasskeySummary {
	targetHost := ExtractHost(urlOrDomain)
	if targetHost == "" {
		targetHost = strings.ToLower(strings.TrimSpace(urlOrDomain))
	}
	if targetHost == "" {
		return nil
	}
	idx, err := s.loadIndex()
	if err != nil {
		return nil
	}
	var out []PasskeySummary
	for _, i := range idx.passkeyIndices {
		r := idx.records[i]
		if callerBotID != "" && !botAllowed(r.AllowedBots, callerBotID) {
			continue
		}
		matched := r.PasskeyRPID != "" && HostsMatch(targetHost, r.PasskeyRPID)
		if !matched {
			for _, h := range r.Hosts {
				if HostsMatch(targetHost, h) {
					matched = true
					break
				}
			}
		}
		if matched {
			out = append(out, PasskeySummary{
				ID:           r.ID,
				RPID:         r.PasskeyRPID,
				CredentialID: r.PasskeyCredentialID,
				Username:     r.Username,
			})
		}
	}
	return out
}
func (s *Service) Export(req ExportRequest) (ExportResult, error) {
	recs, err := s.store.ListVaultRecords(false)
	if err != nil {
		return ExportResult{}, err
	}
	wantIDs := make(map[string]bool, len(req.ItemIDs))
	for _, id := range req.ItemIDs {
		if t := strings.TrimSpace(id); t != "" {
			wantIDs[t] = true
		}
	}
	entries := make([]ArchiveEntry, 0, len(recs))
	for _, r := range recs {
		if len(wantIDs) > 0 && !wantIDs[r.ID] {
			continue
		}
		sec, dErr := s.keyring.DecryptPayload(r)
		if dErr != nil {
			continue
		}
		entries = append(entries, ArchiveEntry{
			ID:                     r.ID,
			Kind:                   r.Kind,
			Subkind:                r.Subkind,
			Title:                  r.Title,
			URL:                    r.URL,
			Hosts:                  r.Hosts,
			Username:               r.Username,
			SSHPublicKey:           r.SSHPublicKey,
			SSHFingerprint:         r.SSHFingerprint,
			SSHAlgorithm:           r.SSHAlgorithm,
			SSHHost:                r.SSHHost,
			SSHPort:                r.SSHPort,
			TargetNodeID:           r.TargetNodeID,
			Tags:                   r.Tags,
			AutoApprove:            r.AutoApprove,
			AllowedBots:            r.AllowedBots,
			PasskeyRPID:            r.PasskeyRPID,
			PasskeyRPName:          r.PasskeyRPName,
			PasskeyCredentialID:    r.PasskeyCredentialID,
			PasskeyUserHandle:      r.PasskeyUserHandle,
			PasskeyUserDisplayName: r.PasskeyUserDisplayName,
			PasskeyAlgorithm:       r.PasskeyAlgorithm,
			PasskeySignCount:       r.PasskeySignCount,
			PasskeyTransports:      r.PasskeyTransports,
			PasskeyBackupEligible:  r.PasskeyBackupEligible,
			PasskeyBackupState:     r.PasskeyBackupState,
			OTPType:                r.OTPType,
			OTPCounter:             r.OTPCounter,
			HasRecoveryCodes:       r.HasRecoveryCodes,
			ExternalSource:         r.ExternalSource,
			Secret:                 sec,
			CreatedAt:              r.CreatedAt,
			UpdatedAt:              r.UpdatedAt,
		})
	}
	format := strings.ToLower(strings.TrimSpace(req.Format))
	if format == "" {
		format = ExportFormatVault
	}
	dateTag := time.Now().UTC().Format("20060102")
	switch format {
	case ExportFormatVault:
		raw, bErr := BuildArchive(entries, req.Mode, req.Passphrase, s.keyring, s.meshIdentity())
		if bErr != nil {
			return ExportResult{}, bErr
		}
		mode := strings.ToLower(strings.TrimSpace(req.Mode))
		if mode == "" {
			if strings.TrimSpace(req.Passphrase) != "" {
				mode = ExportModePassphrase
			} else {
				mode = ExportModeClusterKEM
			}
		}
		return ExportResult{Filename: "pebble-vault-" + dateTag + ".pebble-vault", MimeType: "application/json", Format: ExportFormatVault, Mode: mode, Count: len(entries), Content: string(raw)}, nil
	case ExportFormatCSV:
		csvText, cErr := ExportLoginCSV(entries)
		if cErr != nil {
			return ExportResult{}, cErr
		}
		loginCount := 0
		for _, e := range entries {
			if e.Kind == KindWebsiteLogin {
				loginCount++
			}
		}
		return ExportResult{Filename: "pebble-logins-" + dateTag + ".csv", MimeType: "text/csv", Format: ExportFormatCSV, Count: loginCount, Content: csvText}, nil
	case ExportFormatCXF:
		cxfText, cErr := ExportCXF(entries)
		if cErr != nil {
			return ExportResult{}, cErr
		}
		cxfCount := 0
		for _, e := range entries {
			if e.Kind == KindWebsiteLogin || e.Kind == KindPasskey {
				cxfCount++
			}
		}
		return ExportResult{Filename: "pebble-vault-" + dateTag + ".cxf.json", MimeType: "application/json", Format: ExportFormatCXF, Count: cxfCount, Content: cxfText}, nil
	case ExportFormatSSHPub:
		if len(entries) != 1 || entries[0].Kind != KindSSHKey {
			return ExportResult{}, fmt.Errorf("%w: select a single SSH key to export public key", ErrInvalidInput)
		}
		slug := sanitizeSlug(entries[0].Title, "id_ed25519")
		return ExportResult{Filename: slug + ".pub", MimeType: "text/plain", Format: ExportFormatSSHPub, Count: 1, Content: strings.TrimSpace(entries[0].SSHPublicKey) + "\n"}, nil
	case ExportFormatSSHKey:
		if len(entries) != 1 || entries[0].Kind != KindSSHKey {
			return ExportResult{}, fmt.Errorf("%w: select a single SSH key to export private key", ErrInvalidInput)
		}
		slug := sanitizeSlug(entries[0].Title, "id_ed25519")
		return ExportResult{Filename: slug, MimeType: "application/x-pem-file", Format: ExportFormatSSHKey, Count: 1, Content: strings.TrimSpace(entries[0].Secret.PrivateKey) + "\n"}, nil
	case ExportFormatDotEnv:
		merged := make(map[string]string)
		for _, e := range entries {
			if e.Kind == KindSystemKey && e.Subkind == SubkindAPIEnv {
				for k, v := range e.Secret.Env {
					merged[k] = v
				}
			}
		}
		return ExportResult{Filename: "pebble-" + dateTag + ".env", MimeType: "text/plain", Format: ExportFormatDotEnv, Count: len(merged), Content: FormatDotEnv(merged)}, nil
	default:
		return ExportResult{}, fmt.Errorf("unsupported export format %q", req.Format)
	}
}
func (s *Service) Import(req ImportRequest) (ImportResult, error) {
	format := strings.ToLower(strings.TrimSpace(req.Format))
	if format == "" || format == ImportFormatAuto {
		format = DetectImportFormat(req.Content, req.Filename)
	}
	var parsed []ArchiveEntry
	var availKeys []string
	switch format {
	case ImportFormatVault:
		arch, err := OpenArchive([]byte(req.Content), req.Passphrase, s.keyring)
		if err != nil {
			return ImportResult{}, err
		}
		parsed = arch.Items
	case ImportFormatCSV:
		items, _, err := ParseLoginCSVWithSource(req.Content, req.Filename, req.Source)
		if err != nil {
			return ImportResult{}, err
		}
		parsed = items
	case ImportFormatCXF:
		items, err := ParseCXF(req.Content)
		if err != nil {
			return ImportResult{}, err
		}
		parsed = items
	case ImportFormatSSHKey:
		_, pubLine, fp, alg, err := ParseSSHPrivateKey(req.Content, req.KeyPassphrase)
		if err != nil {
			return ImportResult{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
		}
		title := strings.TrimSpace(req.Title)
		if title == "" && req.Filename != "" {
			title = strings.TrimSuffix(filepath_Base(req.Filename), filepath.Ext(req.Filename))
		}
		if title == "" {
			title = "Imported SSH Key"
		}
		parsed = []ArchiveEntry{{Kind: KindSSHKey, Title: title, SSHPublicKey: strings.TrimSpace(pubLine), SSHFingerprint: fp, SSHAlgorithm: alg, SSHPort: 22, TargetNodeID: strings.TrimSpace(req.TargetNodeID), AutoApprove: true, Secret: SecretPayload{PrivateKey: strings.TrimSpace(req.Content) + "\n", Passphrase: req.KeyPassphrase}}}
	case ImportFormatDotEnv:
		pairs := ParseDotEnv(req.Content)
		if len(pairs) == 0 {
			return ImportResult{}, fmt.Errorf("%w: no KEY=VALUE entries found in .env content", ErrInvalidInput)
		}
		for _, p := range pairs {
			availKeys = append(availKeys, p.Key)
		}
		selected := make(map[string]bool, len(req.SelectedKeys))
		for _, k := range req.SelectedKeys {
			if t := strings.TrimSpace(k); t != "" {
				selected[t] = true
			}
		}
		var filtered []EnvPair
		for _, p := range pairs {
			if len(selected) == 0 || selected[p.Key] {
				filtered = append(filtered, p)
			}
		}
		if len(filtered) == 0 {
			return ImportResult{}, fmt.Errorf("%w: no environment keys selected", ErrInvalidInput)
		}
		if envMode := strings.ToLower(strings.TrimSpace(req.DotEnvMode)); envMode == DotEnvModeGroup {
			bundle := make(map[string]string, len(filtered))
			for _, p := range filtered {
				bundle[p.Key] = p.Value
			}
			title := strings.TrimSpace(req.Title)
			if title == "" && req.Filename != "" {
				title = filepath_Base(req.Filename)
			}
			if title == "" {
				title = fmt.Sprintf("Env Bundle (%d keys)", len(bundle))
			}
			parsed = []ArchiveEntry{{Kind: KindSystemKey, Subkind: SubkindAPIEnv, Title: title, TargetNodeID: strings.TrimSpace(req.TargetNodeID), AutoApprove: true, Secret: SecretPayload{Env: bundle}}}
		} else {
			for _, p := range filtered {
				parsed = append(parsed, ArchiveEntry{Kind: KindSystemKey, Subkind: SubkindAPIEnv, Title: p.Key, TargetNodeID: strings.TrimSpace(req.TargetNodeID), AutoApprove: true, Secret: SecretPayload{Env: map[string]string{p.Key: p.Value}}})
			}
		}
	default:
		return ImportResult{}, fmt.Errorf("unsupported import format %q", format)
	}
	idx, err := s.loadIndex()
	if err != nil {
		return ImportResult{}, err
	}
	existingRecs := idx.records
	recordDedupKey := func(r StoredRecord) string {
		fp := r.SSHFingerprint
		if r.Kind == KindPasskey {
			fp = r.PasskeyCredentialID
		}
		return NaturalDedupKey(r.Kind, r.Subkind, r.Hosts, r.Username, r.EnvKeys, fp, r.TargetNodeID, r.Title)
	}
	entryDedupKey := func(entry ArchiveEntry, hosts, envKeys []string) string {
		fp := entry.SSHFingerprint
		if entry.Kind == KindPasskey {
			fp = entry.PasskeyCredentialID
		}
		return NaturalDedupKey(entry.Kind, entry.Subkind, hosts, entry.Username, envKeys, fp, entry.TargetNodeID, entry.Title)
	}
	existingByDedup := make(map[string]StoredRecord, len(existingRecs))
	existingLoginByHostUser := make(map[string]StoredRecord, len(existingRecs))
	indexLoginHosts := func(r StoredRecord) {
		if r.Kind != KindWebsiteLogin || len(r.Hosts) == 0 {
			return
		}
		u := strings.ToLower(strings.TrimSpace(r.Username))
		for _, eh := range r.Hosts {
			hk := strings.TrimPrefix(strings.ToLower(eh), "www.") + "\x00" + u
			existingLoginByHostUser[hk] = r
		}
	}
	for _, r := range existingRecs {
		existingByDedup[recordDedupKey(r)] = r
		indexLoginHosts(r)
	}
	findExistingMatch := func(entry ArchiveEntry, hosts, envKeys []string) (StoredRecord, bool) {
		dk := entryDedupKey(entry, hosts, envKeys)
		if ex, ok := existingByDedup[dk]; ok {
			return ex, true
		}
		if entry.Kind == KindWebsiteLogin && len(hosts) > 0 {
			u := strings.ToLower(strings.TrimSpace(entry.Username))
			for _, nh := range hosts {
				hk := strings.TrimPrefix(strings.ToLower(nh), "www.") + "\x00" + u
				if ex, ok := existingLoginByHostUser[hk]; ok {
					return ex, true
				}
			}
		}
		return StoredRecord{}, false
	}
	onConflict := strings.ToLower(strings.TrimSpace(req.OnConflict))
	if onConflict == "" {
		onConflict = ConflictSkip
	}
	explicitSource := strings.ToLower(strings.TrimSpace(req.Source))
	res := ImportResult{DetectedFormat: format, DryRun: req.DryRun, Total: len(parsed), AvailableKeys: availKeys, Preview: make([]ImportPreviewItem, 0, len(parsed))}
	for _, entry := range parsed {
		if explicitSource != "" {
			entry.ExternalSource = explicitSource
		}
		if req.AutoApprove != nil {
			entry.AutoApprove = *req.AutoApprove
		}
		var envKeys []string
		for k := range entry.Secret.Env {
			envKeys = append(envKeys, k)
		}
		sort.Strings(envKeys)
		extraHosts := entry.Hosts
		if entry.Kind == KindPasskey && entry.PasskeyRPID != "" {
			extraHosts = append(extraHosts, entry.PasskeyRPID)
		}
		hosts := NormalizeHosts(entry.URL, extraHosts)
		ex, hasMatch := findExistingMatch(entry, hosts, envKeys)
		matchStatus := "new"
		conflictReason := ""
		var mergedFields []string
		isConflict := false
		var exSec SecretPayload
		if hasMatch {
			exSec, _ = s.keyring.DecryptPayload(ex)
			matchStatus, conflictReason, mergedFields = classifyImportMatch(ex, exSec, entry, hosts)
			switch matchStatus {
			case "identical":
				res.Identical++
			case "enrichable":
				res.Enriched++
			case "conflict":
				isConflict = true
				res.Conflicts++
			}
		}
		sub := entry.Username
		if entry.Kind == KindWebsiteLogin && len(hosts) > 0 {
			sub = joinNonEmpty(" · ", hosts[0], sub)
		} else if entry.Kind == KindPasskey && entry.PasskeyRPID != "" {
			sub = joinNonEmpty(" · ", entry.PasskeyRPID, sub)
		} else if len(envKeys) > 0 {
			sub = strings.Join(envKeys, ", ")
		} else if entry.SSHFingerprint != "" {
			sub = entry.SSHFingerprint
		}
		res.Preview = append(res.Preview, ImportPreviewItem{
			Title:          entry.Title,
			Kind:           entry.Kind,
			Subkind:        entry.Subkind,
			Subtitle:       sub,
			EnvKeys:        envKeys,
			Conflict:       isConflict || (hasMatch && onConflict != ConflictMerge),
			ExistingID:     ex.ID,
			MatchStatus:    matchStatus,
			ConflictReason: conflictReason,
			MergedFields:   mergedFields,
		})
		if req.DryRun {
			continue
		}
		targetID := ""
		if hasMatch {
			switch onConflict {
			case ConflictMerge:
				switch matchStatus {
				case "identical":
					res.Skipped++
					continue
				case "enrichable":
					mergedIn := buildEnrichedUpsertInput(ex, exSec, entry, hosts)
					saved, uErr := s.UpsertItem(mergedIn)
					if uErr != nil {
						return res, uErr
					}
					if updatedRec, ok, gErr := s.store.GetVaultRecord(saved.ID, false); gErr == nil && ok {
						existingByDedup[recordDedupKey(updatedRec)] = updatedRec
						indexLoginHosts(updatedRec)
					}
					res.Updated++
					continue
				case "conflict":
					res.Skipped++
					continue
				}
			case ConflictSkip:
				res.Skipped++
				continue
			case ConflictOverwrite:
				targetID = ex.ID
			case ConflictDuplicate:
				targetID = ""
			default:
				res.Skipped++
				continue
			}
		}
		in := archiveEntryToUpsertInput(targetID, entry, hosts)
		saved, uErr := s.UpsertItem(in)
		if uErr != nil {
			return res, uErr
		}
		if savedRec, ok, gErr := s.store.GetVaultRecord(saved.ID, false); gErr == nil && ok {
			existingByDedup[recordDedupKey(savedRec)] = savedRec
			indexLoginHosts(savedRec)
		}
		if targetID != "" {
			res.Updated++
		} else {
			res.Added++
		}
	}
	return res, nil
}

func classifyImportMatch(ex StoredRecord, exSec SecretPayload, entry ArchiveEntry, hosts []string) (matchStatus, conflictReason string, mergedFields []string) {
	switch entry.Kind {
	case KindWebsiteLogin:
		if exSec.Password != "" && entry.Secret.Password != "" && exSec.Password != entry.Secret.Password {
			return "conflict", "password differs from existing item", nil
		}
		if exSec.TOTPSecret != "" && entry.Secret.TOTPSecret != "" && strings.TrimSpace(exSec.TOTPSecret) != strings.TrimSpace(entry.Secret.TOTPSecret) {
			return "conflict", "OTP secret differs from existing item", nil
		}
		if exSec.Password == "" && entry.Secret.Password != "" {
			mergedFields = append(mergedFields, "password")
		}
		if strings.TrimSpace(exSec.TOTPSecret) == "" && strings.TrimSpace(entry.Secret.TOTPSecret) != "" {
			mergedFields = append(mergedFields, "totpSecret")
		}
		if strings.TrimSpace(exSec.Note) == "" && strings.TrimSpace(entry.Secret.Note) != "" {
			mergedFields = append(mergedFields, "note")
		}
		if len(entry.Secret.RecoveryCodes) > 0 && hasNewStringItems(exSec.RecoveryCodes, entry.Secret.RecoveryCodes) {
			mergedFields = append(mergedFields, "recoveryCodes")
		}
		if hasNewStringItems(ex.Hosts, hosts) {
			mergedFields = append(mergedFields, "hosts")
		}
		if hasNewStringItems(ex.Tags, entry.Tags) {
			mergedFields = append(mergedFields, "tags")
		}
		if len(mergedFields) > 0 {
			return "enrichable", "", mergedFields
		}
		return "identical", "", nil
	case KindPasskey:
		if exSec.PasskeyPrivateKey != "" && entry.Secret.PasskeyPrivateKey != "" && strings.TrimSpace(exSec.PasskeyPrivateKey) != strings.TrimSpace(entry.Secret.PasskeyPrivateKey) {
			return "conflict", "passkey private key differs from existing item", nil
		}
		if ex.PasskeyRPName == "" && entry.PasskeyRPName != "" {
			mergedFields = append(mergedFields, "passkeyRpName")
		}
		if ex.PasskeyUserDisplayName == "" && entry.PasskeyUserDisplayName != "" {
			mergedFields = append(mergedFields, "passkeyUserDisplayName")
		}
		if strings.TrimSpace(exSec.Note) == "" && strings.TrimSpace(entry.Secret.Note) != "" {
			mergedFields = append(mergedFields, "note")
		}
		if hasNewStringItems(ex.Tags, entry.Tags) {
			mergedFields = append(mergedFields, "tags")
		}
		if len(mergedFields) > 0 {
			return "enrichable", "", mergedFields
		}
		return "identical", "", nil
	case KindSSHKey:
		if strings.TrimSpace(exSec.PrivateKey) != strings.TrimSpace(entry.Secret.PrivateKey) {
			return "conflict", "SSH private key differs from existing item", nil
		}
		if ex.SSHHost == "" && entry.SSHHost != "" {
			mergedFields = append(mergedFields, "sshHost")
		}
		if strings.TrimSpace(exSec.Note) == "" && strings.TrimSpace(entry.Secret.Note) != "" {
			mergedFields = append(mergedFields, "note")
		}
		if len(mergedFields) > 0 {
			return "enrichable", "", mergedFields
		}
		return "identical", "", nil
	default:
		if ex.Subkind == SubkindAPIEnv {
			for k, v := range entry.Secret.Env {
				if oldV, ok := exSec.Env[k]; ok && oldV != v {
					return "conflict", fmt.Sprintf("environment variable %s differs from existing item", k), nil
				} else if !ok {
					mergedFields = append(mergedFields, "env."+k)
				}
			}
			if len(mergedFields) > 0 {
				sort.Strings(mergedFields)
				return "enrichable", "", mergedFields
			}
			return "identical", "", nil
		}
		if exSec.Password != entry.Secret.Password {
			return "conflict", "password differs from existing item", nil
		}
		return "identical", "", nil
	}
}

func hasNewStringItems(existing, incoming []string) bool {
	if len(incoming) == 0 {
		return false
	}
	seen := make(map[string]bool, len(existing))
	for _, s := range existing {
		seen[strings.ToLower(strings.TrimSpace(s))] = true
	}
	for _, s := range incoming {
		norm := strings.ToLower(strings.TrimSpace(s))
		if norm != "" && !seen[norm] {
			return true
		}
	}
	return false
}

func unionStrings(a, b []string) []string {
	seen := make(map[string]bool, len(a)+len(b))
	out := make([]string, 0, len(a)+len(b))
	for _, list := range [][]string{a, b} {
		for _, s := range list {
			t := strings.TrimSpace(s)
			key := strings.ToLower(t)
			if t != "" && !seen[key] {
				seen[key] = true
				out = append(out, t)
			}
		}
	}
	return out
}

func buildEnrichedUpsertInput(ex StoredRecord, exSec SecretPayload, entry ArchiveEntry, hosts []string) UpsertInput {
	in := UpsertInput{
		ID:           ex.ID,
		Kind:         ex.Kind,
		Subkind:      ex.Subkind,
		Title:        ex.Title,
		URL:          ex.URL,
		Hosts:        unionStrings(ex.Hosts, hosts),
		Username:     ex.Username,
		SSHHost:      ex.SSHHost,
		SSHPort:      ex.SSHPort,
		TargetNodeID: ex.TargetNodeID,
		Tags:         unionStrings(ex.Tags, entry.Tags),
		AllowedBots:  ex.AllowedBots,
	}
	if in.URL == "" {
		in.URL = entry.URL
	}
	if in.SSHHost == "" {
		in.SSHHost = entry.SSHHost
	}
	if exSec.Password == "" && entry.Secret.Password != "" {
		pw := entry.Secret.Password
		in.Password = &pw
	}
	if strings.TrimSpace(exSec.TOTPSecret) == "" && strings.TrimSpace(entry.Secret.TOTPSecret) != "" {
		tp := entry.Secret.TOTPSecret
		in.TOTPSecret = &tp
		in.OTPType = entry.Secret.OTPType
		if in.OTPType == "" {
			in.OTPType = entry.OTPType
		}
		if entry.Secret.OTPCounter > 0 {
			c := entry.Secret.OTPCounter
			in.OTPCounter = &c
		}
		in.OTPAlgorithm = entry.Secret.OTPAlgorithm
		in.OTPDigits = entry.Secret.OTPDigits
		in.OTPPeriod = entry.Secret.OTPPeriod
	}
	if strings.TrimSpace(exSec.Note) == "" && strings.TrimSpace(entry.Secret.Note) != "" {
		nt := entry.Secret.Note
		in.Note = &nt
	}
	if len(entry.Secret.RecoveryCodes) > 0 {
		in.RecoveryCodes = unionStrings(exSec.RecoveryCodes, entry.Secret.RecoveryCodes)
	}
	if ex.Kind == KindPasskey {
		if ex.PasskeyRPName == "" {
			in.PasskeyRPName = entry.PasskeyRPName
		}
		if ex.PasskeyUserDisplayName == "" {
			in.PasskeyUserDisplayName = entry.PasskeyUserDisplayName
		}
	}
	if ex.Kind == KindSystemKey && ex.Subkind == SubkindAPIEnv && len(entry.Secret.Env) > 0 {
		mergedEnv := make(map[string]string, len(exSec.Env)+len(entry.Secret.Env))
		for k, v := range exSec.Env {
			mergedEnv[k] = v
		}
		for k, v := range entry.Secret.Env {
			if _, exists := mergedEnv[k]; !exists {
				mergedEnv[k] = v
			}
		}
		in.Env = mergedEnv
	}
	return in
}

func archiveEntryToUpsertInput(targetID string, entry ArchiveEntry, hosts []string) UpsertInput {
	pw := entry.Secret.Password
	priv := entry.Secret.PrivateKey
	pp := entry.Secret.Passphrase
	totp := entry.Secret.TOTPSecret
	note := entry.Secret.Note
	aa := entry.AutoApprove
	in := UpsertInput{
		ID:                     targetID,
		Kind:                   entry.Kind,
		Subkind:                entry.Subkind,
		Title:                  entry.Title,
		URL:                    entry.URL,
		Hosts:                  hosts,
		Username:               entry.Username,
		Password:               &pw,
		Env:                    entry.Secret.Env,
		PrivateKey:             &priv,
		Passphrase:             &pp,
		SSHHost:                entry.SSHHost,
		SSHPort:                entry.SSHPort,
		TOTPSecret:             &totp,
		OTPType:                entry.Secret.OTPType,
		OTPAlgorithm:           entry.Secret.OTPAlgorithm,
		OTPDigits:              entry.Secret.OTPDigits,
		OTPPeriod:              entry.Secret.OTPPeriod,
		RecoveryCodes:          entry.Secret.RecoveryCodes,
		PasskeyRPID:            entry.PasskeyRPID,
		PasskeyRPName:          entry.PasskeyRPName,
		PasskeyCredentialID:    entry.PasskeyCredentialID,
		PasskeyUserHandle:      entry.PasskeyUserHandle,
		PasskeyUserDisplayName: entry.PasskeyUserDisplayName,
		PasskeyAlgorithm:       entry.PasskeyAlgorithm,
		PasskeySignCount:       entry.PasskeySignCount,
		PasskeyTransports:      entry.PasskeyTransports,
		ExternalSource:         entry.ExternalSource,
		CustomFields:           entry.Secret.CustomFields,
		Note:                   &note,
		TargetNodeID:           entry.TargetNodeID,
		Tags:                   entry.Tags,
		AutoApprove:            &aa,
		AllowedBots:            entry.AllowedBots,
	}
	if in.OTPType == "" {
		in.OTPType = entry.OTPType
	}
	if entry.Secret.OTPCounter > 0 || entry.OTPCounter > 0 {
		c := entry.Secret.OTPCounter
		if entry.OTPCounter > c {
			c = entry.OTPCounter
		}
		in.OTPCounter = &c
	}
	if entry.Kind == KindPasskey {
		pk := entry.Secret.PasskeyPrivateKey
		in.PasskeyPrivateKey = &pk
		be := entry.PasskeyBackupEligible
		bs := entry.PasskeyBackupState
		in.PasskeyBackupEligible = &be
		in.PasskeyBackupState = &bs
	}
	return in
}
func (s *Service) reconcilePersistentSSHAgent() error {
	if s == nil {
		return nil
	}
	want := s.IsSSHAgentSockEnabled()
	s.mu.Lock()
	if !want {
		srv := s.sshSockSrv
		s.sshSockSrv = nil
		s.mu.Unlock()
		if srv != nil {
			srv.Close()
		}
		return nil
	}
	srv := s.sshSockSrv
	if srv == nil && s.sshSockPath != "" {
		started, err := StartSSHAgent(s.sshSockPath)
		if err != nil {
			s.mu.Unlock()
			return err
		}
		s.sshSockSrv = started
		srv = started
	}
	s.mu.Unlock()
	if srv == nil {
		return nil
	}
	recs, err := s.store.ListVaultRecords(false)
	if err != nil {
		return err
	}
	var keys []struct {
		PrivPEM,
		Passphrase,
		Comment string
	}
	for _, r := range recs {
		if r.Kind != KindSSHKey {
			continue
		}
		sec, dErr := s.keyring.DecryptPayload(r)
		if dErr != nil {
			continue
		}
		keys = append(keys, struct {
			PrivPEM,
			Passphrase,
			Comment string
		}{
			PrivPEM:    sec.PrivateKey,
			Passphrase: sec.Passphrase,
			Comment:    r.Title,
		})
	}
	return srv.ReplaceAllKeys(keys)
}

type SyncBundle struct {
	PeerID    string          `json:"peerId,omitempty"`
	HostID    string          `json:"hostId,omitempty"`
	After     string          `json:"after,omitempty"`
	KEMPublic SignedKEMPublic `json:"kemPublic"`
	KeyIDs    []string        `json:"keyIds"`
	Grants    []VaultKeyGrant `json:"grants,omitempty"`
	Records   []StoredRecord  `json:"records,omitempty"`
}
type vaultAfterLister interface {
	ListVaultRecordsUpdatedAfter(afterUpdatedAt string) ([]StoredRecord, error)
}
type vaultBatchUpserter interface {
	UpsertVaultRecordsBatch(records []StoredRecord) error
}

func (s *Service) exportSignedKEMPublicCached(id *mesh.Identity) (SignedKEMPublic, error) {
	peerKey := ""
	if id != nil && !id.PeerID.IsZero() && id.PQPrivateKey != nil {
		peerKey = id.PeerID.String()
	}
	s.signedKEMMu.RLock()
	if s.signedKEMValid && s.signedKEMPeerID == peerKey {
		cached := s.signedKEMCached
		s.signedKEMMu.RUnlock()
		return cached, nil
	}
	s.signedKEMMu.RUnlock()
	signedPub, err := s.keyring.ExportSignedKEMPublic(id)
	if err != nil {
		return SignedKEMPublic{}, err
	}
	s.signedKEMMu.Lock()
	s.signedKEMPeerID = peerKey
	s.signedKEMCached = signedPub
	s.signedKEMValid = true
	s.signedKEMMu.Unlock()
	return signedPub, nil
}
func (s *Service) BuildSyncBundle(afterUpdatedAt string, recipientPub *HybridKEMPublic, recipientPeerID string, recipientHasKeys []string) (SyncBundle, error) {
	id := s.meshIdentity()
	signedPub, err := s.exportSignedKEMPublicCached(id)
	if err != nil {
		return SyncBundle{}, err
	}
	out := SyncBundle{HostID: s.originHost(), KEMPublic: signedPub, KeyIDs: s.keyring.KeyIDs()}
	if id != nil && !id.PeerID.IsZero() {
		out.PeerID = id.PeerID.String()
	}
	if recipientPub != nil && recipientPub.Suite == PQCSuiteV1 {
		excl := make(map[string]bool, len(recipientHasKeys))
		for _, k := range recipientHasKeys {
			excl[k] = true
		}
		if grants, gErr := s.keyring.CreateKeyGrantsForPeer(*recipientPub, recipientPeerID, id, excl); gErr == nil {
			out.Grants = grants
		}
	}
	after := strings.TrimSpace(afterUpdatedAt)
	if after != "" {
		if lister, ok := s.store.(vaultAfterLister); ok {
			recs, err := lister.ListVaultRecordsUpdatedAfter(after)
			if err != nil {
				return SyncBundle{}, err
			}
			out.Records = recs
			return out, nil
		}
	}
	allRecs, err := s.store.ListVaultRecords(true)
	if err != nil {
		return SyncBundle{}, err
	}
	for _, r := range allRecs {
		if after != "" && r.UpdatedAt <= after {
			continue
		}
		out.Records = append(out.Records, r)
	}
	return out, nil
}
func (s *Service) ApplySyncBundle(bundle SyncBundle) (importedKeys int, mergedItems int, err error) {
	var senderPQPub = s.lookupPeerPQKey(bundle.PeerID)
	if err := VerifySignedKEMPublic(bundle.KEMPublic, senderPQPub); err != nil {
		return 0, 0, err
	}
	for _, g := range bundle.Grants {
		gPub := s.lookupPeerPQKey(g.FromPeerID)
		added, gErr := s.keyring.AcceptKeyGrant(g, gPub)
		if gErr != nil {
			continue
		}
		if added {
			importedKeys++
		}
	}
	if len(bundle.Records) == 0 {
		return importedKeys, 0, nil
	}
	var localMap map[string]StoredRecord
	if len(bundle.Records) > 8 {
		if existing, lErr := s.store.ListVaultRecords(true); lErr == nil {
			localMap = make(map[string]StoredRecord, len(existing))
			for _, r := range existing {
				localMap[r.ID] = r
			}
		}
	}
	nowUTC := time.Now().UTC()
	candidates := make([]StoredRecord, 0, len(bundle.Records))
	for _, remote := range bundle.Records {
		if strings.TrimSpace(remote.ID) == "" || !validateRecordTimestamp(remote.UpdatedAt, nowUTC) {
			continue
		}
		var (
			local  StoredRecord
			exists bool
		)
		if localMap != nil {
			local, exists = localMap[remote.ID]
		} else {
			var gErr error
			if local, exists, gErr = s.store.GetVaultRecord(remote.ID, true); gErr != nil {
				continue
			}
		}
		if exists && !remoteWinsLWW(local, remote) {
			continue
		}
		candidates = append(candidates, remote)
	}
	if len(candidates) == 0 {
		return importedKeys, 0, nil
	}
	validFlags := make([]bool, len(candidates))
	if len(candidates) >= 4 {
		workers := runtime.GOMAXPROCS(0)
		if workers < 2 {
			workers = 2
		}
		if workers > len(candidates) {
			workers = len(candidates)
		}
		idxCh := make(chan int, len(candidates))
		for i := range candidates {
			idxCh <- i
		}
		close(idxCh)
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range idxCh {
					if recPub := s.lookupPeerPQKey(candidates[i].OriginPeerID); VerifyRecordHybrid(candidates[i], recPub) == nil {
						validFlags[i] = true
					}
				}
			}()
		}
		wg.Wait()
	} else {
		for i := range candidates {
			if recPub := s.lookupPeerPQKey(candidates[i].OriginPeerID); VerifyRecordHybrid(candidates[i], recPub) == nil {
				validFlags[i] = true
			}
		}
	}
	toWrite := make([]StoredRecord, 0, len(candidates))
	sshChanged := false
	for i, remote := range candidates {
		if !validFlags[i] {
			continue
		}
		if toWrite = append(toWrite, remote); remote.Kind == KindSSHKey {
			sshChanged = true
		}
	}
	if len(toWrite) > 0 {
		wroteBatch := false
		if batcher, ok := s.store.(vaultBatchUpserter); ok {
			if err := batcher.UpsertVaultRecordsBatch(toWrite); err == nil {
				mergedItems = len(toWrite)
				wroteBatch = true
			}
		}
		if !wroteBatch {
			for _, r := range toWrite {
				if uErr := s.store.UpsertVaultRecord(r); uErr == nil {
					mergedItems++
				}
			}
		}
		if mergedItems > 0 {
			for _, r := range toWrite {
				s.keyring.EvictDecryptCache(r.ID)
			}
			s.invalidateIndex()
		}
	}
	if sshChanged && s.IsSSHAgentSockEnabled() {
		_ = s.reconcilePersistentSSHAgent()
	}
	return importedKeys, mergedItems, nil
}
func (s *Service) lookupPeerPQKey(peerIDStr string) *mldsa.PublicKey {
	if s == nil || peerIDStr == "" {
		return nil
	}
	pid, err := mesh.ParsePeerID(peerIDStr)
	if err != nil || pid.IsZero() {
		return nil
	}
	if self := s.meshIdentity(); self != nil && self.PeerID == pid && self.PQPublicKey != nil {
		return self.PQPublicKey
	}
	if s.peerPQKeyFn != nil {
		return s.peerPQKeyFn(pid)
	}
	return nil
}

const maxRecordFutureSkew = 5 * time.Minute

func validateRecordTimestamp(updatedAt string, nowUTC time.Time) bool {
	ts, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(updatedAt))
	if err != nil {
		return false
	}
	return !ts.After(nowUTC.Add(maxRecordFutureSkew))
}

func isDangerousEnvKey(key string) bool {
	upper := strings.ToUpper(strings.TrimSpace(key))
	if strings.HasPrefix(upper, "LD_") || strings.HasPrefix(upper, "DYLD_") {
		return true
	}
	switch upper {
	case "PATH", "IFS", "NODE_OPTIONS", "PYTHONPATH", "PYTHONHOME", "RUBYOPT", "PERL5OPT",
		"BASH_ENV", "ENV", "PROMPT_COMMAND", "SHELLOPTS", "PS4", "GCONV_PATH", "LOCPATH",
		"HOSTALIASES", "RES_OPTIONS", "TMPDIR":
		return true
	default:
		return false
	}
}

func remoteWinsLWW(local, remote StoredRecord) bool {
	rt, rErr := time.Parse(time.RFC3339Nano, strings.TrimSpace(remote.UpdatedAt))
	if rErr != nil {
		return false
	}
	lt, lErr := time.Parse(time.RFC3339Nano, strings.TrimSpace(local.UpdatedAt))
	if lErr != nil {
		return true
	}
	if !rt.Equal(lt) {
		return rt.After(lt)
	}
	if remote.DeletedAt != "" && local.DeletedAt == "" {
		return true
	}
	if remote.DeletedAt == "" && local.DeletedAt != "" {
		return false
	}
	return remote.OriginHost > local.OriginHost
}

type ExternalAgentInstallResult struct {
	SkillPath     string `json:"skillPath"`
	TokenPath     string `json:"tokenPath"`
	MCPCommand    string `json:"mcpCommand"`
	MCPConfigJSON string `json:"mcpConfigJson"`
}

func (s *Service) InstallExternalAgentIntegration(homeDir, pebbleBin, hubURL string) (ExternalAgentInstallResult, error) {
	en := true
	if _, err := s.SetConfig(&en, nil); err != nil {
		return ExternalAgentInstallResult{}, err
	}
	if strings.TrimSpace(homeDir) == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return ExternalAgentInstallResult{}, err
		}
		homeDir = h
	}
	if strings.TrimSpace(pebbleBin) == "" {
		if exe, err := os.Executable(); err == nil && strings.TrimSpace(exe) != "" {
			pebbleBin = exe
		} else {
			pebbleBin = "pebble"
		}
	}
	tok := strings.TrimSpace(s.store.GetVaultMeta(metaExternalAgentToken))
	homeTokDir := filepath.Join(homeDir, ".pebble")
	homeTokPath := filepath.Join(homeTokDir, "agent-vault.token")
	if err := os.MkdirAll(homeTokDir, 0o700); err == nil && tok != "" {
		_ = os.WriteFile(homeTokPath, []byte(tok+"\n"), 0o600)
		_ = os.Chmod(homeTokPath, 0o600)
	}
	skillDir := filepath.Join(homeDir, ".agents", "skills", "pebble-vault")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		return ExternalAgentInstallResult{}, err
	}
	skillPath := filepath.Join(skillDir, "SKILL.md")
	mcpCmd := fmt.Sprintf("%s mcp --vault", pebbleBin)
	mcpSnippet := fmt.Sprintf("{\n  \"mcpServers\": {\n    \"pebble-vault\": {\n      \"command\": %q,\n      \"args\": [\"mcp\", \"--vault\"]\n    }\n  }\n}\n", pebbleBin)
	skillDoc := fmt.Sprintf(`---
name: pebble-vault
description: Zero-plaintext post-quantum credential vault for system/sudo passwords, API/.env secrets, SSH keys, and website logins with TOTP.
---
# Pebble Vault Integration
Use Pebble Vault whenever a command, SSH session, deployment, or browser task needs credentials, API tokens, SSH keys, or sudo passwords. Secrets are injected directly into child environments, ephemeral SSH agent sockets, or short-lived 0600 files without exposing plaintext in LLM context.
## CLI Commands
- List available credentials (redacted metadata only):
  %[1]s vault list
- Run a command with injected API / .env secrets (stdout/stderr automatically redacted):
  %[1]s vault exec --item <id-or-name> -- <command> [args...]
- Run an SSH or Git command using a stored SSH key via in-memory SSH agent:
  %[1]s vault ssh --item <id-or-name> -- <ssh-target-or-command>
- Run a privileged host command with the machine's stored sudo password:
  %[1]s vault sudo -- <command> [args...]
- Check out ephemeral 0600 login/OTP files for browser automation:
  %[1]s vault checkout --url <https://...>
- If a credential is missing, stale, or not yet stored, request it interactively from the user instead of giving up:
  %[1]s vault checkout --url <https://...> --force-prompt
  %[1]s secret request --title <name> --kind <kind>
`, pebbleBin)
	if err := os.WriteFile(skillPath, []byte(skillDoc), 0o644); err != nil {
		return ExternalAgentInstallResult{}, err
	}
	return ExternalAgentInstallResult{SkillPath: skillPath, TokenPath: homeTokPath, MCPCommand: mcpCmd, MCPConfigJSON: mcpSnippet}, nil
}
func normalizeStringList(in []string) []string {
	seen := make(map[string]bool, len(in))
	var out []string
	for _, v := range in {
		if t := strings.TrimSpace(v); t != "" && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}
func sanitizeSlug(s, fallback string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			b.WriteByte(c)
		} else if c == ' ' || c == '.' {
			b.WriteByte('-')
		}
	}
	res := strings.Trim(b.String(), "-")
	if res == "" {
		return fallback
	}
	return res
}
