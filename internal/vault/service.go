package vault

import (
	"bot-hub/internal/config"
	"github.com/jarvisluk/pebble-kit/mesh"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type vaultUsageRecorder interface {
	RecordVaultUsage(id, actor, usedAt string, entry AuditEntry) error
}

type vaultVersionedStore interface {
	VaultRecordsVersion() uint64
}

type vaultRecordCache struct {
	version       uint64
	all           []StoredRecord
	byID          map[string]int
	byTitle       map[string][]int
	bySingleEnv   map[string][]int
	byPasskeyCred map[string][]int
	bySSHHost     map[string][]int
	byHost        map[string][]int
	passkeys      []int
	totp          []int
	apiEnv        []int
	byEnvKey      map[string][]int
	sysCount      int
	sshCount      int
	loginCount    int
	passkeyCount  int
	searchOnce    sync.Once
	searchBlobs   []string
}

func (c *vaultRecordCache) getSearchBlobs() []string {
	c.searchOnce.Do(func() {
		blobs := make([]string, len(c.all))
		var b strings.Builder
		for i := range c.all {
			r := &c.all[i]
			b.Reset()
			writeLower := func(s string) {
				if s == "" {
					return
				}
				if b.Len() > 0 {
					b.WriteByte(0)
				}
				for j := 0; j < len(s); j++ {
					ch := s[j]
					if ch >= 'A' && ch <= 'Z' {
						b.WriteByte(ch + ('a' - 'A'))
					} else if ch < 0x80 {
						b.WriteByte(ch)
					} else {
						b.WriteString(strings.ToLower(s[j:]))
						return
					}
				}
			}
			writeLower(r.Title)
			writeLower(r.Subtitle)
			writeLower(r.Username)
			writeLower(r.URL)
			writeLower(r.SSHHost)
			writeLower(r.TargetNodeID)
			writeLower(r.SSHFingerprint)
			writeLower(r.PasskeyRPID)
			writeLower(r.PasskeyRPName)
			writeLower(r.PasskeyCredentialID)
			writeLower(r.PasskeyUserDisplayName)
			writeLower(r.ExternalSource)
			for _, h := range r.Hosts {
				writeLower(h)
			}
			for _, k := range r.EnvKeys {
				writeLower(k)
			}
			for _, tag := range r.Tags {
				writeLower(tag)
			}
			blobs[i] = b.String()
		}
		c.searchBlobs = blobs
	})
	return c.searchBlobs
}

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

	cacheMu          sync.Mutex
	recCache         *vaultRecordCache
	recCacheSnap     atomic.Pointer[vaultRecordCache]
	extEnabledLoaded atomic.Bool
	extEnabledVal    atomic.Bool
	sshSockLoaded    atomic.Bool
	sshSockVal       atomic.Bool
	extTokenMu       sync.RWMutex
	extTokenLoaded   bool
	extTokenVal      string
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
func indexHostKeys(host string) []string {
	h := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(host)), "www.")
	if h == "" {
		return nil
	}
	keys := []string{h}
	for {
		dot := strings.IndexByte(h, '.')
		if dot < 0 || dot+1 >= len(h) {
			break
		}
		h = h[dot+1:]
		if strings.IndexByte(h, '.') >= 0 {
			keys = append(keys, h)
		}
	}
	return keys
}

func (s *Service) invalidateRecordCache() {
	if s == nil {
		return
	}
	s.cacheMu.Lock()
	s.recCache = nil
	s.recCacheSnap.Store(nil)
	s.cacheMu.Unlock()
}

func (s *Service) loadRecordCache() (*vaultRecordCache, error) {
	vs, versioned := s.store.(vaultVersionedStore)
	var curVer uint64
	if versioned {
		curVer = vs.VaultRecordsVersion()
		if c := s.recCacheSnap.Load(); c != nil && c.version == curVer {
			return c, nil
		}
	}
	recs, err := s.store.ListVaultRecords(false)
	if err != nil {
		return nil, err
	}
	built := &vaultRecordCache{
		version:       curVer,
		all:           recs,
		byID:          make(map[string]int, len(recs)),
		byTitle:       make(map[string][]int, len(recs)),
		bySingleEnv:   make(map[string][]int),
		byPasskeyCred: make(map[string][]int),
		bySSHHost:     make(map[string][]int),
		byHost:        make(map[string][]int),
		byEnvKey:      make(map[string][]int),
	}
	for i := range recs {
		r := &recs[i]
		built.byID[r.ID] = i
		if tl := strings.ToLower(r.Title); tl != "" {
			built.byTitle[tl] = append(built.byTitle[tl], i)
		}
		switch r.Kind {
		case KindSystemKey:
			built.sysCount++
			if len(r.EnvKeys) == 1 {
				ek := strings.ToLower(r.EnvKeys[0])
				built.bySingleEnv[ek] = append(built.bySingleEnv[ek], i)
			}
			if r.Subkind == SubkindAPIEnv {
				built.apiEnv = append(built.apiEnv, i)
				seenEK := make(map[string]struct{}, len(r.EnvKeys))
				for _, ek := range r.EnvKeys {
					ekl := strings.ToLower(ek)
					if _, dup := seenEK[ekl]; !dup {
						seenEK[ekl] = struct{}{}
						built.byEnvKey[ekl] = append(built.byEnvKey[ekl], i)
					}
				}
			}
		case KindSSHKey:
			built.sshCount++
		case KindWebsiteLogin:
			built.loginCount++
		case KindPasskey:
			built.passkeyCount++
			built.passkeys = append(built.passkeys, i)
			if r.PasskeyCredentialID != "" {
				built.byPasskeyCred[r.PasskeyCredentialID] = append(built.byPasskeyCred[r.PasskeyCredentialID], i)
			}
		}
		if r.HasTOTP {
			built.totp = append(built.totp, i)
		}
		if r.SSHHost != "" {
			sh := strings.ToLower(r.SSHHost)
			built.bySSHHost[sh] = append(built.bySSHHost[sh], i)
		}
		if r.Kind == KindWebsiteLogin || r.Kind == KindPasskey {
			seenH := make(map[string]struct{}, len(r.Hosts)+2)
			addHost := func(raw string) {
				for _, k := range indexHostKeys(raw) {
					if _, dup := seenH[k]; !dup {
						seenH[k] = struct{}{}
						built.byHost[k] = append(built.byHost[k], i)
					}
				}
			}
			if r.Kind == KindPasskey && r.PasskeyRPID != "" {
				addHost(r.PasskeyRPID)
			}
			for _, h := range r.Hosts {
				addHost(h)
			}
		}
	}
	if versioned && vs.VaultRecordsVersion() == curVer {
		s.cacheMu.Lock()
		if s.recCache == nil || s.recCache.version < curVer {
			s.recCache = built
			s.recCacheSnap.Store(built)
		}
		s.cacheMu.Unlock()
	}
	return built, nil
}

func (s *Service) IsExternalAgentEnabled() bool {
	if s == nil || s.store == nil {
		return false
	}
	if s.extEnabledLoaded.Load() {
		return s.extEnabledVal.Load()
	}
	v := strings.ToLower(strings.TrimSpace(s.store.GetVaultMeta(metaExternalAgentEnabled)))
	enabled := v == "" || v == "1" || v == "true"
	s.extEnabledVal.Store(enabled)
	s.extEnabledLoaded.Store(true)
	return enabled
}
func (s *Service) IsSSHAgentSockEnabled() bool {
	if s == nil || s.store == nil {
		return false
	}
	if s.sshSockLoaded.Load() {
		return s.sshSockVal.Load()
	}
	v := strings.ToLower(strings.TrimSpace(s.store.GetVaultMeta(metaSSHAgentSockEnabled)))
	enabled := v == "1" || v == "true"
	s.sshSockVal.Store(enabled)
	s.sshSockLoaded.Store(true)
	return enabled
}
func (s *Service) SetConfig(externalAgentEnabled *bool, sshAgentSockEnabled *bool) (VaultStatus, error) {
	if s == nil {
		return VaultStatus{}, ErrInvalidInput
	}
	if externalAgentEnabled != nil {
		val := "0"
		if *externalAgentEnabled {
			val = "1"
		}
		if err := s.store.SetVaultMeta(metaExternalAgentEnabled, val); err != nil {
			return VaultStatus{}, err
		}
		s.extEnabledVal.Store(*externalAgentEnabled)
		s.extEnabledLoaded.Store(true)
		_ = s.ensureExternalAgentToken()
	}
	if sshAgentSockEnabled != nil {
		val := "0"
		if *sshAgentSockEnabled {
			val = "1"
		}
		if err := s.store.SetVaultMeta(metaSSHAgentSockEnabled, val); err != nil {
			return VaultStatus{}, err
		}
		s.sshSockVal.Store(*sshAgentSockEnabled)
		s.sshSockLoaded.Store(true)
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
	tok := strings.TrimSpace(s.store.GetVaultMeta(metaExternalAgentToken))
	if !strings.HasPrefix(tok, ExternalAgentTokenPrefix) || len(tok) < len(ExternalAgentTokenPrefix)+32 {
		var b [24]byte
		if _, err := rand.Read(b[:]); err != nil {
			return err
		}
		tok = ExternalAgentTokenPrefix + hex.EncodeToString(b[:])
		if err := s.store.SetVaultMeta(metaExternalAgentToken, tok); err != nil {
			return err
		}
	}
	s.extTokenMu.Lock()
	s.extTokenVal = tok
	s.extTokenLoaded = true
	s.extTokenMu.Unlock()
	if s.agentTokPath != "" {
		if err := os.MkdirAll(filepath.Dir(s.agentTokPath), 0o700); err == nil {
			_ = os.WriteFile(s.agentTokPath, []byte(tok+"\n"), 0o600)
			_ = os.Chmod(s.agentTokPath, 0o600)
		}
	}
	return nil
}
func (s *Service) VerifyExternalAgentToken(got string) bool {
	if s == nil || s.store == nil || !s.IsExternalAgentEnabled() {
		return false
	}
	if got = strings.TrimSpace(got); !strings.HasPrefix(got, ExternalAgentTokenPrefix) {
		return false
	}
	s.extTokenMu.RLock()
	loaded, expected := s.extTokenLoaded, s.extTokenVal
	s.extTokenMu.RUnlock()
	if !loaded {
		expected = strings.TrimSpace(s.store.GetVaultMeta(metaExternalAgentToken))
		s.extTokenMu.Lock()
		s.extTokenVal = expected
		s.extTokenLoaded = true
		s.extTokenMu.Unlock()
	}
	if expected == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(expected)) == 1
}
func (s *Service) ExternalAgentTokenPath() string {
	if s == nil {
		return ""
	}
	return s.agentTokPath
}
func (s *Service) Status() (VaultStatus, error) {
	cache, err := s.loadRecordCache()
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
	return VaultStatus{Unlocked: true, Suite: PQCSuiteV1, ActiveKeyID: s.keyring.ActiveKeyID(), KeyCount: s.keyring.KeyCount(), KEMPublicFingerprint: s.keyring.KEMFingerprint(), TotalItems: len(cache.all), SystemKeyCount: cache.sysCount, SSHKeyCount: cache.sshCount, WebsiteLoginCount: cache.loginCount, PasskeyCount: cache.passkeyCount, ExternalAgentEnabled: extEnabled, ExternalAgentTokenPath: tokPath, SSHAgentSockEnabled: sockRunning, SSHAgentSockPath: sockPath, RecentAudit: audits}, nil
}
func (s *Service) ListItems(kindFilter, query, callerBotID string) ([]ItemSummary, error) {
	cache, err := s.loadRecordCache()
	if err != nil {
		return nil, err
	}
	recs := cache.all
	kf := strings.ToLower(strings.TrimSpace(kindFilter))
	q := strings.ToLower(strings.TrimSpace(query))
	botID := strings.TrimSpace(callerBotID)
	var searchBlobs []string
	useBlobs := q != "" && strings.IndexByte(q, 0) < 0
	if useBlobs {
		searchBlobs = cache.getSearchBlobs()
	}
	initCap := len(recs)
	if q != "" && initCap > 16 {
		initCap = 16
	}
	out := make([]ItemSummary, 0, initCap)
	for i := range recs {
		r := &recs[i]
		if kf != "" && kf != "all" && r.Kind != kf && r.Subkind != kf {
			continue
		}
		if botID != "" && !botAllowed(r.AllowedBots, botID) {
			continue
		}
		if q != "" {
			if useBlobs {
				if !strings.Contains(searchBlobs[i], q) {
					continue
				}
			} else if !matchesQuery(*r, q) {
				continue
			}
		}
		out = append(out, r.Summary())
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
	if strings.Contains(strings.ToLower(r.Title), q) ||
		strings.Contains(strings.ToLower(r.Subtitle), q) ||
		strings.Contains(strings.ToLower(r.Username), q) ||
		strings.Contains(strings.ToLower(r.URL), q) ||
		strings.Contains(strings.ToLower(r.SSHHost), q) ||
		strings.Contains(strings.ToLower(r.TargetNodeID), q) ||
		strings.Contains(strings.ToLower(r.SSHFingerprint), q) ||
		strings.Contains(strings.ToLower(r.PasskeyRPID), q) ||
		strings.Contains(strings.ToLower(r.PasskeyRPName), q) ||
		strings.Contains(strings.ToLower(r.PasskeyCredentialID), q) ||
		strings.Contains(strings.ToLower(r.PasskeyUserDisplayName), q) ||
		strings.Contains(strings.ToLower(r.ExternalSource), q) {
		return true
	}
	for _, h := range r.Hosts {
		if strings.Contains(strings.ToLower(h), q) {
			return true
		}
	}
	for _, k := range r.EnvKeys {
		if strings.Contains(strings.ToLower(k), q) {
			return true
		}
	}
	for _, tag := range r.Tags {
		if strings.Contains(strings.ToLower(tag), q) {
			return true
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
		if rawURL == "" {
			rawURL = existing.URL
		}
		if username == "" && in.Username == "" {
			username = existing.Username
		}
		if sshHost == "" {
			sshHost = existing.SSHHost
		}
		if sshPort == 0 {
			sshPort = existing.SSHPort
		}
		if targetNodeID == "" {
			targetNodeID = existing.TargetNodeID
		}
		if pkRPID == "" {
			pkRPID = existing.PasskeyRPID
		}
		if pkRPName == "" {
			pkRPName = existing.PasskeyRPName
		}
		if pkCredID == "" {
			pkCredID = existing.PasskeyCredentialID
		}
		if pkUserHandle == "" {
			pkUserHandle = existing.PasskeyUserHandle
		}
		if pkUserDisplayName == "" {
			pkUserDisplayName = existing.PasskeyUserDisplayName
		}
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
		if otpType == "" {
			otpType = existing.OTPType
		}
		otpCounter = existing.OTPCounter
		if externalSource == "" {
			externalSource = existing.ExternalSource
		}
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
			parts := make([]string, 0, 2)
			if username != "" {
				parts = append(parts, username)
			}
			if targetNodeID != "" {
				parts = append(parts, targetNodeID)
			}
			subtitle = strings.Join(parts, " · ")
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
		var subParts []string
		if sshHost != "" {
			hostSpec := sshHost
			if username != "" {
				hostSpec = username + "@" + hostSpec
			}
			if sshPort != 22 && sshPort > 0 {
				hostSpec = fmt.Sprintf("%s:%d", hostSpec, sshPort)
			}
			subParts = append(subParts, hostSpec)
		}
		if sshFP != "" {
			shortFP := sshFP
			if len(shortFP) > 22 {
				shortFP = shortFP[:22] + "..."
			}
			subParts = append(subParts, shortFP)
		}
		subtitle = strings.Join(subParts, " · ")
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
		var subParts []string
		if len(hosts) > 0 {
			subParts = append(subParts, hosts[0])
		}
		if username != "" {
			subParts = append(subParts, username)
		}
		subtitle = strings.Join(subParts, " · ")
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
		var subParts []string
		if pkRPID != "" {
			subParts = append(subParts, pkRPID)
		}
		if username != "" {
			subParts = append(subParts, username)
		} else if pkUserDisplayName != "" {
			subParts = append(subParts, pkUserDisplayName)
		}
		subtitle = strings.Join(subParts, " · ")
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
	if err := SignRecordHybrid(&rec, s.meshIdentity()); err != nil {
		return ItemSummary{}, err
	}
	if err := s.store.UpsertVaultRecord(rec); err != nil {
		return ItemSummary{}, err
	}
	s.invalidateRecordCache()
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
	if err := SignRecordHybrid(&rec, s.meshIdentity()); err != nil {
		return err
	}
	if err := s.store.UpsertVaultRecord(rec); err != nil {
		return err
	}
	s.invalidateRecordCache()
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
func (s *Service) LoadItemForExecution(idOrQuery, kind, targetNodeID, callerBotID string) ([]StoredRecord, error) {
	cache, err := s.loadRecordCache()
	if err != nil {
		return nil, err
	}
	target := strings.TrimSpace(idOrQuery)
	targetLower := strings.ToLower(target)
	targetHost := ExtractHost(target)
	wantNode := strings.ToLower(strings.TrimSpace(targetNodeID))
	if wantNode == "local" {
		wantNode = strings.ToLower(s.originHost())
	}
	eligible := func(r *StoredRecord) bool {
		if callerBotID != "" && !botAllowed(r.AllowedBots, callerBotID) {
			return false
		}
		if kind != "" && r.Kind != kind && r.Subkind != kind {
			return false
		}
		if r.TargetNodeID != "" && (wantNode == "" || (!strings.EqualFold(r.TargetNodeID, wantNode) && !strings.EqualFold(r.TargetNodeID, targetNodeID))) {
			return false
		}
		return true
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
	if target != "" {
		// O(1) indexed fast path for exact matches (ID, Title, single EnvKey, PasskeyCredentialID, SSHHost).
		var exact []StoredRecord
		var seen map[int]struct{}
		addExact := func(idx int) {
			if len(exact) > 0 {
				if seen == nil {
					seen = make(map[int]struct{}, 4)
				}
				if _, dup := seen[idx]; dup {
					return
				}
				seen[idx] = struct{}{}
			}
			r := &cache.all[idx]
			if eligible(r) {
				if len(exact) == 0 && seen == nil {
					exact = append(exact, *r)
					seen = map[int]struct{}{idx: {}}
				} else {
					exact = append(exact, *r)
				}
			}
		}
		if idx, ok := cache.byID[target]; ok {
			addExact(idx)
		}
		for _, idx := range cache.byTitle[targetLower] {
			addExact(idx)
		}
		for _, idx := range cache.bySingleEnv[targetLower] {
			addExact(idx)
		}
		for _, idx := range cache.byPasskeyCred[target] {
			addExact(idx)
		}
		for _, idx := range cache.bySSHHost[targetLower] {
			addExact(idx)
		}
		if len(exact) > 0 {
			return pickNodeSpecific(exact), nil
		}
		// O(1) indexed fast path for host matches.
		if targetHost != "" {
			var hostMatches []StoredRecord
			var seenH map[int]struct{}
			for _, hk := range indexHostKeys(targetHost) {
				for _, idx := range cache.byHost[hk] {
					if seenH != nil {
						if _, dup := seenH[idx]; dup {
							continue
						}
					}
					r := &cache.all[idx]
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
						if seenH == nil {
							seenH = make(map[int]struct{}, 4)
						}
						seenH[idx] = struct{}{}
						hostMatches = append(hostMatches, *r)
					}
				}
			}
			if len(hostMatches) > 0 {
				return hostMatches, nil
			}
		}
	}
	var fuzzy []StoredRecord
	for i := range cache.all {
		r := &cache.all[i]
		if !eligible(r) {
			continue
		}
		if target == "" {
			fuzzy = append(fuzzy, *r)
			continue
		}
		if targetHost != "" && (r.Kind == KindWebsiteLogin || r.Kind == KindPasskey) {
			continue
		}
		if matchesQuery(*r, targetLower) {
			fuzzy = append(fuzzy, *r)
		}
	}
	return pickNodeSpecific(fuzzy), nil
}
func (s *Service) DecryptRecord(rec StoredRecord) (SecretPayload, error) {
	return s.keyring.DecryptPayload(rec)
}
func (s *Service) ResolveEnvRefs(refs []string, targetNodeID, callerBotID string) (map[string]string, []StoredRecord, []string, error) {
	if len(refs) == 0 {
		return nil, nil, nil, nil
	}
	cache, err := s.loadRecordCache()
	if err != nil {
		return nil, nil, nil, err
	}
	wantNode := strings.ToLower(strings.TrimSpace(targetNodeID))
	if wantNode == "local" {
		wantNode = strings.ToLower(s.originHost())
	}
	isEligibleEnv := func(r *StoredRecord) bool {
		if r.Kind != KindSystemKey || r.Subkind != SubkindAPIEnv {
			return false
		}
		if callerBotID != "" && !botAllowed(r.AllowedBots, callerBotID) {
			return false
		}
		if r.TargetNodeID != "" && (wantNode == "" || (!strings.EqualFold(r.TargetNodeID, wantNode) && !strings.EqualFold(r.TargetNodeID, targetNodeID))) {
			return false
		}
		return true
	}
	pickBest := func(cands []StoredRecord) (StoredRecord, bool) {
		if len(cands) == 0 {
			return StoredRecord{}, false
		}
		best := cands[0]
		isNodeMatch := func(r StoredRecord) bool {
			return wantNode != "" && r.TargetNodeID != "" && (strings.EqualFold(r.TargetNodeID, wantNode) || strings.EqualFold(r.TargetNodeID, targetNodeID))
		}
		for _, c := range cands[1:] {
			bm, cm := isNodeMatch(best), isNodeMatch(c)
			if cm && !bm {
				best = c
				continue
			}
			if bm == cm && c.UpdatedAt > best.UpdatedAt {
				best = c
			}
		}
		return best, true
	}
	resolved := make(map[string]string, len(refs))
	usedByID := make(map[string]StoredRecord, len(refs))
	decrypted := make(map[string]SecretPayload, len(refs))
	var missing []string
	decryptCached := func(rec StoredRecord) (SecretPayload, error) {
		if sec, ok := decrypted[rec.ID]; ok {
			return sec, nil
		}
		sec, dErr := s.DecryptRecord(rec)
		if dErr != nil {
			return SecretPayload{}, dErr
		}
		decrypted[rec.ID] = sec
		return sec, nil
	}
	for _, rawRef := range refs {
		ref := strings.TrimSpace(rawRef)
		if ref == "" {
			continue
		}
		if idx, ok := cache.byID[ref]; ok {
			r := &cache.all[idx]
			if isEligibleEnv(r) {
				sec, dErr := decryptCached(*r)
				if dErr != nil || len(sec.Env) == 0 {
					missing = append(missing, ref)
					continue
				}
				added := false
				for k, v := range sec.Env {
					if k = strings.TrimSpace(k); k != "" && !isDangerousEnvKey(k) {
						resolved[k] = v
						added = true
					}
				}
				if added {
					usedByID[r.ID] = *r
				} else {
					missing = append(missing, ref)
				}
				continue
			}
		}
		var exactCands, foldCands []StoredRecord
		for _, idx := range cache.byEnvKey[strings.ToLower(ref)] {
			r := &cache.all[idx]
			if !isEligibleEnv(r) {
				continue
			}
			for _, ek := range r.EnvKeys {
				if ek == ref {
					exactCands = append(exactCands, *r)
					break
				}
				if strings.EqualFold(ek, ref) {
					foldCands = append(foldCands, *r)
					break
				}
			}
		}
		chosen, ok := pickBest(exactCands)
		if !ok {
			chosen, ok = pickBest(foldCands)
		}
		if !ok {
			missing = append(missing, ref)
			continue
		}
		sec, dErr := decryptCached(chosen)
		if dErr != nil {
			missing = append(missing, ref)
			continue
		}
		val, found := sec.Env[ref]
		envKey := ref
		if !found {
			for k, v := range sec.Env {
				if strings.EqualFold(k, ref) {
					envKey, val, found = k, v, true
					break
				}
			}
		}
		if !found || isDangerousEnvKey(envKey) {
			missing = append(missing, ref)
			continue
		}
		resolved[envKey] = val
		usedByID[chosen.ID] = chosen
	}
	used := make([]StoredRecord, 0, len(usedByID))
	for _, r := range usedByID {
		used = append(used, r)
	}
	sort.Slice(used, func(i, j int) bool { return used[i].ID < used[j].ID })
	return resolved, used, missing, nil
}
func (s *Service) RecordUsage(rec StoredRecord, actorKind, actorID, callerCwd, action string) {
	nowStr := nowTimestampUTC()
	entry := AuditEntry{ItemID: rec.ID, ItemTitle: rec.Title, ActorKind: actorKind, ActorID: actorID, CallerCwd: callerCwd, Action: action, CreatedAt: nowStr}
	if recStore, ok := s.store.(vaultUsageRecorder); ok {
		_ = recStore.RecordVaultUsage(rec.ID, actorID, nowStr, entry)
		return
	}
	_ = s.store.TouchVaultUsage(rec.ID, actorID, nowStr)
	_ = s.store.AppendVaultAudit(entry)
}

func (s *Service) AssertPasskey(req PasskeyAssertRequest, callerBotID, actorKind, actorID, callerCwd string, isOwner bool) (PasskeyAssertResponse, error) {
	cache, err := s.loadRecordCache()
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
	for _, idx := range cache.passkeys {
		r := cache.all[idx]
		isMatch := false
		switch {
		case wantID != "":
			isMatch = r.ID == wantID
		case wantCred != "":
			isMatch = r.PasskeyCredentialID == wantCred
		case wantRP != "":
			isMatch = strings.EqualFold(r.PasskeyRPID, wantRP) || HostsMatch(wantRP, r.PasskeyRPID)
		}
		if !isMatch {
			continue
		}
		if callerBotID != "" && !botAllowed(r.AllowedBots, callerBotID) {
			deniedByBot = true
			continue
		}
		matched = append(matched, r)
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
	if err := SignRecordHybrid(&chosen, s.meshIdentity()); err != nil {
		return PasskeyAssertResponse{}, err
	}
	if err := s.store.UpsertVaultRecord(chosen); err != nil {
		return PasskeyAssertResponse{}, err
	}
	s.invalidateRecordCache()
	s.RecordUsage(chosen, actorKind, actorID, callerCwd, "passkey_assert")
	return resp, nil
}

func (s *Service) GetOTP(req OTPRequest, callerBotID, actorKind, actorID, callerCwd string, isOwner bool) (OTPResult, error) {
	cache, err := s.loadRecordCache()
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
	for _, idx := range cache.totp {
		r := cache.all[idx]
		isMatch := false
		if wantID != "" {
			isMatch = r.ID == wantID || strings.EqualFold(r.Title, wantID)
		} else if wantHost != "" {
			for _, h := range r.Hosts {
				if HostsMatch(wantHost, h) {
					isMatch = true
					break
				}
			}
			if !isMatch && strings.Contains(strings.ToLower(r.Title), wantHost) {
				isMatch = true
			}
		}
		if !isMatch {
			continue
		}
		if wantUser != "" && !strings.EqualFold(strings.TrimSpace(r.Username), wantUser) {
			continue
		}
		if callerBotID != "" && !botAllowed(r.AllowedBots, callerBotID) {
			deniedByBot = true
			continue
		}
		matched = append(matched, r)
	}
	if len(matched) == 0 {
		if deniedByBot {
			return OTPResult{}, ErrPermissionDenied
		}
		if wantID != "" {
			if rec, ok, gErr := s.store.GetVaultRecord(wantID, false); gErr == nil && ok {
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
		if err := SignRecordHybrid(&chosen, s.meshIdentity()); err != nil {
			return OTPResult{}, err
		}
		if err := s.store.UpsertVaultRecord(chosen); err != nil {
			return OTPResult{}, err
		}
		s.invalidateRecordCache()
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
	cache, err := s.loadRecordCache()
	if err != nil {
		return nil
	}
	var out []PasskeySummary
	for _, idx := range cache.passkeys {
		r := cache.all[idx]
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
	existingRecs, err := s.store.ListVaultRecords(false)
	if err != nil {
		return ImportResult{}, err
	}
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
	existingByID := make(map[string]StoredRecord, len(existingRecs))
	for _, r := range existingRecs {
		existingByDedup[recordDedupKey(r)] = r
		existingByID[r.ID] = r
	}
	findExistingMatch := func(entry ArchiveEntry, hosts, envKeys []string) (StoredRecord, bool) {
		dk := entryDedupKey(entry, hosts, envKeys)
		if ex, ok := existingByDedup[dk]; ok {
			return ex, true
		}
		if entry.Kind == KindWebsiteLogin && len(hosts) > 0 {
			for _, ex := range existingByID {
				if ex.Kind != KindWebsiteLogin {
					continue
				}
				if !strings.EqualFold(strings.TrimSpace(ex.Username), strings.TrimSpace(entry.Username)) {
					continue
				}
				for _, eh := range ex.Hosts {
					for _, nh := range hosts {
						if strings.TrimPrefix(strings.ToLower(eh), "www.") == strings.TrimPrefix(strings.ToLower(nh), "www.") {
							return ex, true
						}
					}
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
			if sub != "" {
				sub = hosts[0] + " · " + sub
			} else {
				sub = hosts[0]
			}
		} else if entry.Kind == KindPasskey && entry.PasskeyRPID != "" {
			if sub != "" {
				sub = entry.PasskeyRPID + " · " + sub
			} else {
				sub = entry.PasskeyRPID
			}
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
						existingByID[updatedRec.ID] = updatedRec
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
			existingByID[savedRec.ID] = savedRec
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
		started, err := StartReadOnlySSHAgent(s.sshSockPath, func(fp string) {
			s.recordSSHAgentSignAudit(fp)
		})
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
	localHost := strings.TrimSpace(s.originHost())
	var keys []struct {
		PrivPEM,
		Passphrase,
		Comment string
	}
	for _, r := range recs {
		if r.Kind != KindSSHKey {
			continue
		}
		// Persistent UID-wide SSH agent only loads auto-approved, non-bot-restricted keys
		// matching this host (or unbound). Confirm-policy & bot-scoped keys stay gated by
		// ephemeral per-session `pebble vault ssh` checkouts.
		if !r.AutoApprove || len(r.AllowedBots) > 0 {
			continue
		}
		if r.TargetNodeID != "" && localHost != "" && !strings.EqualFold(r.TargetNodeID, localHost) {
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

func (s *Service) recordSSHAgentSignAudit(fingerprint string) {
	if s == nil || s.store == nil || strings.TrimSpace(fingerprint) == "" {
		return
	}
	recs, err := s.store.ListVaultRecords(false)
	if err != nil {
		return
	}
	for _, r := range recs {
		if r.Kind == KindSSHKey && strings.EqualFold(strings.TrimSpace(r.SSHFingerprint), strings.TrimSpace(fingerprint)) {
			s.RecordUsage(r, "ssh_agent", "vault-ssh.sock", "", "ssh_agent_sign")
			return
		}
	}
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
		if batcher, ok := s.store.(vaultBatchUpserter); ok {
			if err := batcher.UpsertVaultRecordsBatch(toWrite); err == nil {
				mergedItems = len(toWrite)
			} else {
				for _, r := range toWrite {
					if uErr := s.store.UpsertVaultRecord(r); uErr == nil {
						mergedItems++
					}
				}
			}
		} else {
			for _, r := range toWrite {
				if uErr := s.store.UpsertVaultRecord(r); uErr == nil {
					mergedItems++
				}
			}
		}
	}
	if mergedItems > 0 {
		s.invalidateRecordCache()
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
	return ValidateEnvVarName(strings.TrimSpace(key)) != nil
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
	pebbleBin = resolveStableExternalPebbleBin(pebbleBin)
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
  %s vault list
- Run a command with injected API / .env secrets (stdout/stderr automatically redacted):
  %s vault exec --item <id-or-name> -- <command> [args...]
- Run an SSH or Git command using a stored SSH key via in-memory SSH agent:
  %s vault ssh --item <id-or-name> -- <ssh-target-or-command>
- Run a privileged host command with the machine's stored sudo password:
  %s vault sudo -- <command> [args...]
- Check out ephemeral 0600 login/OTP files for browser automation:
  %s vault checkout --url <https://...>
- If a credential is missing, stale, or not yet stored, request it interactively from the user:
  %s vault checkout --url <https://...> --force-prompt
  %s secret request --title <name> --kind <kind>
`, pebbleBin, pebbleBin, pebbleBin, pebbleBin, pebbleBin, pebbleBin, pebbleBin)
	if cur, err := os.ReadFile(skillPath); err != nil || string(cur) != skillDoc {
		if err := os.WriteFile(skillPath, []byte(skillDoc), 0o644); err != nil {
			return ExternalAgentInstallResult{}, err
		}
	}
	return ExternalAgentInstallResult{SkillPath: skillPath, TokenPath: homeTokPath, MCPCommand: mcpCmd, MCPConfigJSON: mcpSnippet}, nil
}

func isUnstablePebbleBinPath(p string) bool {
	p = strings.TrimSpace(p)
	if p == "" {
		return true
	}
	slash := filepath.ToSlash(p)
	lower := strings.ToLower(slash)
	if strings.Contains(lower, "go-build") || strings.Contains(lower, "/cellar/") || strings.Contains(lower, "/staging/") || strings.Contains(lower, "/var/folders/") || strings.HasPrefix(lower, "/tmp/") || strings.HasPrefix(lower, "/private/tmp/") {
		return true
	}
	if tmpDir := strings.TrimSpace(os.TempDir()); tmpDir != "" {
		cleanTmp := filepath.ToSlash(filepath.Clean(tmpDir))
		if cleanTmp != "/" && strings.HasPrefix(slash, cleanTmp+"/") {
			return true
		}
	}
	base := strings.ToLower(filepath.Base(p))
	return strings.HasSuffix(base, ".test") || strings.HasSuffix(base, ".tmp") || strings.HasSuffix(base, ".new") || strings.HasSuffix(base, ".old") || strings.HasSuffix(base, ".bak")
}

func resolveStableExternalPebbleBin(explicit string) string {
	if b := strings.TrimSpace(explicit); b != "" && !isUnstablePebbleBinPath(b) {
		return b
	}
	if _, err := exec.LookPath("pebble"); err == nil {
		return "pebble"
	}
	if cwd, err := os.Getwd(); err == nil {
		if cand := strings.TrimSpace(config.ResolvePebbleBinary(cwd)); cand != "" && !isUnstablePebbleBinPath(cand) {
			if info, serr := os.Stat(cand); serr == nil && !info.IsDir() {
				return cand
			}
		}
	}
	return "pebble"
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
