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
func (s *Service) IsExternalAgentEnabled() bool {
	if s == nil || s.store == nil {
		return false
	}
	v := strings.ToLower(strings.TrimSpace(s.store.GetVaultMeta(metaExternalAgentEnabled)))
	return v == "" || v == "1" || v == "true"
}
func (s *Service) IsSSHAgentSockEnabled() bool {
	if s == nil || s.store == nil {
		return false
	}
	v := strings.ToLower(strings.TrimSpace(s.store.GetVaultMeta(metaSSHAgentSockEnabled)))
	return v == "1" || v == "true"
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
	expected := strings.TrimSpace(s.store.GetVaultMeta(metaExternalAgentToken))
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
	recs, err := s.store.ListVaultRecords(false)
	if err != nil {
		return VaultStatus{}, err
	}
	var sysCount, sshCount, loginCount int
	for _, r := range recs {
		switch r.Kind {
		case KindSystemKey:
			sysCount++
		case KindSSHKey:
			sshCount++
		case KindWebsiteLogin:
			loginCount++
		}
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
	return VaultStatus{Unlocked: true, Suite: PQCSuiteV1, ActiveKeyID: s.keyring.ActiveKeyID(), KeyCount: len(s.keyring.KeyIDs()), KEMPublicFingerprint: s.keyring.KEMPublic().Fingerprint(), TotalItems: len(recs), SystemKeyCount: sysCount, SSHKeyCount: sshCount, WebsiteLoginCount: loginCount, ExternalAgentEnabled: extEnabled, ExternalAgentTokenPath: tokPath, SSHAgentSockEnabled: sockRunning, SSHAgentSockPath: sockPath, RecentAudit: audits}, nil
}
func (s *Service) ListItems(kindFilter, query, callerBotID string) ([]ItemSummary, error) {
	recs, err := s.store.ListVaultRecords(false)
	if err != nil {
		return nil, err
	}
	kf := strings.ToLower(strings.TrimSpace(kindFilter))
	q := strings.ToLower(strings.TrimSpace(query))
	botID := strings.TrimSpace(callerBotID)
	out := make([]ItemSummary, 0, len(recs))
	for _, r := range recs {
		if kf != "" && kf != "all" && r.Kind != kf && r.Subkind != kf {
			continue
		}
		if botID != "" && !botAllowed(r.AllowedBots, botID) {
			continue
		}
		if q != "" && !matchesQuery(r, q) {
			continue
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
		strings.Contains(strings.ToLower(r.SSHFingerprint), q) {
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
	case KindSystemKey, KindSSHKey, KindWebsiteLogin:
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
		rawURL       = strings.TrimSpace(in.URL)
		hosts        []string
		username     = strings.TrimSpace(in.Username)
		envKeys      []string
		sshPub       string
		sshFP        string
		sshAlg       string
		sshHost      = strings.TrimSpace(in.SSHHost)
		sshPort      = in.SSHPort
		targetNodeID = strings.TrimSpace(in.TargetNodeID)
		subtitle     string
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
				if _, tErr := ParseTOTPSecret(totpRaw); tErr != nil {
					return ItemSummary{}, fmt.Errorf("%w: %v", ErrInvalidInput, tErr)
				}
			}
			payload.TOTPSecret = totpRaw
		}
		if strings.TrimSpace(payload.Password) == "" && strings.TrimSpace(payload.TOTPSecret) == "" {
			return ItemSummary{}, fmt.Errorf("%w: password or TOTP secret is required", ErrInvalidInput)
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
	rec := StoredRecord{ID: id, Kind: kind, Subkind: subkind, Title: title, Subtitle: subtitle, URL: rawURL, Hosts: hosts, Username: username, EnvKeys: envKeys, SSHPublicKey: sshPub, SSHFingerprint: sshFP, SSHAlgorithm: sshAlg, SSHHost: sshHost, SSHPort: sshPort, TargetNodeID: targetNodeID, Tags: tags, AutoApprove: autoApprove, AllowedBots: allowedBots, HasTOTP: strings.TrimSpace(payload.TOTPSecret) != "", HasNote: strings.TrimSpace(payload.Note) != "", KeyID: keyID, SaltHex: saltHex, NonceHex: nonceHex, CiphertextB64: cipherB64, OriginHost: s.originHost(), LastUsedAt: existing.LastUsedAt, LastUsedBy: existing.LastUsedBy, UsageCount: existing.UsageCount, CreatedAt: createdAt, UpdatedAt: nowStr}
	if err := SignRecordHybrid(&rec, s.meshIdentity()); err != nil {
		return ItemSummary{}, err
	}
	if err := s.store.UpsertVaultRecord(rec); err != nil {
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
	if err := SignRecordHybrid(&rec, s.meshIdentity()); err != nil {
		return err
	}
	if err := s.store.UpsertVaultRecord(rec); err != nil {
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
		if code, rem, tErr := GenerateTOTP(payload.TOTPSecret, time.Now().UTC()); tErr == nil {
			out.TOTPCode = code
			out.TOTPRemainingSec = rem
		}
	}
	return out, nil
}
func (s *Service) LoadItemForExecution(idOrQuery, kind, targetNodeID, callerBotID string) ([]StoredRecord, error) {
	recs, err := s.store.ListVaultRecords(false)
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
	var exact, hostMatches, fuzzy []StoredRecord
	for _, r := range recs {
		if callerBotID != "" && !botAllowed(r.AllowedBots, callerBotID) {
			continue
		}
		if kind != "" && r.Kind != kind && r.Subkind != kind {
			continue
		}
		if r.TargetNodeID != "" && (wantNode == "" || (!strings.EqualFold(r.TargetNodeID, wantNode) && !strings.EqualFold(r.TargetNodeID, targetNodeID))) {
			continue
		}
		if target == "" {
			fuzzy = append(fuzzy, r)
			continue
		}
		if r.ID == target || strings.EqualFold(r.Title, target) {
			exact = append(exact, r)
			continue
		}
		if r.Kind == KindSystemKey && len(r.EnvKeys) == 1 && strings.EqualFold(r.EnvKeys[0], target) {
			exact = append(exact, r)
			continue
		}
		if targetHost != "" && r.Kind == KindWebsiteLogin {
			for _, h := range r.Hosts {
				if HostsMatch(targetHost, h) {
					hostMatches = append(hostMatches, r)
					break
				}
			}
			continue
		}
		if r.SSHHost != "" && strings.EqualFold(r.SSHHost, target) {
			exact = append(exact, r)
			continue
		}
		if matchesQuery(r, targetLower) {
			fuzzy = append(fuzzy, r)
		}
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
	if len(exact) > 0 {
		return pickNodeSpecific(exact), nil
	}
	if len(hostMatches) > 0 {
		return hostMatches, nil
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
	recs, err := s.store.ListVaultRecords(false)
	if err != nil {
		return nil, nil, nil, err
	}
	wantNode := strings.ToLower(strings.TrimSpace(targetNodeID))
	if wantNode == "local" {
		wantNode = strings.ToLower(s.originHost())
	}
	eligible := make([]StoredRecord, 0, len(recs))
	for _, r := range recs {
		if r.Kind != KindSystemKey || r.Subkind != SubkindAPIEnv {
			continue
		}
		if callerBotID != "" && !botAllowed(r.AllowedBots, callerBotID) {
			continue
		}
		if r.TargetNodeID != "" && (wantNode == "" || (!strings.EqualFold(r.TargetNodeID, wantNode) && !strings.EqualFold(r.TargetNodeID, targetNodeID))) {
			continue
		}
		eligible = append(eligible, r)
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
	resolved := make(map[string]string)
	usedByID := make(map[string]StoredRecord)
	decrypted := make(map[string]SecretPayload)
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
		var byID *StoredRecord
		for i := range eligible {
			if eligible[i].ID == ref {
				byID = &eligible[i]
				break
			}
		}
		if byID != nil {
			sec, dErr := decryptCached(*byID)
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
				usedByID[byID.ID] = *byID
			} else {
				missing = append(missing, ref)
			}
			continue
		}
		var exactCands, foldCands []StoredRecord
		for _, r := range eligible {
			for _, ek := range r.EnvKeys {
				if ek == ref {
					exactCands = append(exactCands, r)
					break
				}
				if strings.EqualFold(ek, ref) {
					foldCands = append(foldCands, r)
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
	_ = s.store.TouchVaultUsage(rec.ID, actorID, nowStr)
	_ = s.store.AppendVaultAudit(AuditEntry{ItemID: rec.ID, ItemTitle: rec.Title, ActorKind: actorKind, ActorID: actorID, CallerCwd: callerCwd, Action: action, CreatedAt: nowStr})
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
		entries = append(entries, ArchiveEntry{ID: r.ID, Kind: r.Kind, Subkind: r.Subkind, Title: r.Title, URL: r.URL, Hosts: r.Hosts, Username: r.Username, SSHPublicKey: r.SSHPublicKey, SSHFingerprint: r.SSHFingerprint, SSHAlgorithm: r.SSHAlgorithm, SSHHost: r.SSHHost, SSHPort: r.SSHPort, TargetNodeID: r.TargetNodeID, Tags: r.Tags, AutoApprove: r.AutoApprove, AllowedBots: r.AllowedBots, Secret: sec, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt})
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
		items, err := ParseLoginCSV(req.Content)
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
	existingByDedup := make(map[string]StoredRecord, len(existingRecs))
	for _, r := range existingRecs {
		dk := NaturalDedupKey(r.Kind, r.Subkind, r.Hosts, r.Username, r.EnvKeys, r.SSHFingerprint, r.TargetNodeID, r.Title)
		existingByDedup[dk] = r
	}
	onConflict := strings.ToLower(strings.TrimSpace(req.OnConflict))
	if onConflict == "" {
		onConflict = ConflictSkip
	}
	res := ImportResult{DetectedFormat: format, DryRun: req.DryRun, Total: len(parsed), AvailableKeys: availKeys, Preview: make([]ImportPreviewItem, 0, len(parsed))}
	for _, entry := range parsed {
		var envKeys []string
		for k := range entry.Secret.Env {
			envKeys = append(envKeys, k)
		}
		sort.Strings(envKeys)
		hosts := NormalizeHosts(entry.URL, entry.Hosts)
		dk := NaturalDedupKey(entry.Kind, entry.Subkind, hosts, entry.Username, envKeys, entry.SSHFingerprint, entry.TargetNodeID, entry.Title)
		ex, isConflict := existingByDedup[dk]
		if isConflict {
			res.Conflicts++
		}
		sub := entry.Username
		if entry.Kind == KindWebsiteLogin && len(hosts) > 0 {
			if sub != "" {
				sub = hosts[0] + " · " + sub
			} else {
				sub = hosts[0]
			}
		} else if len(envKeys) > 0 {
			sub = strings.Join(envKeys, ", ")
		} else if entry.SSHFingerprint != "" {
			sub = entry.SSHFingerprint
		}
		if res.Preview = append(res.Preview, ImportPreviewItem{Title: entry.Title, Kind: entry.Kind, Subkind: entry.Subkind, Subtitle: sub, EnvKeys: envKeys, Conflict: isConflict, ExistingID: ex.ID}); req.DryRun {
			continue
		}
		targetID := ""
		if isConflict {
			switch onConflict {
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
		pw := entry.Secret.Password
		priv := entry.Secret.PrivateKey
		pp := entry.Secret.Passphrase
		totp := entry.Secret.TOTPSecret
		note := entry.Secret.Note
		aa := entry.AutoApprove
		if _, uErr := s.UpsertItem(UpsertInput{ID: targetID, Kind: entry.Kind, Subkind: entry.Subkind, Title: entry.Title, URL: entry.URL, Hosts: hosts, Username: entry.Username, Password: &pw, Env: entry.Secret.Env, PrivateKey: &priv, Passphrase: &pp, SSHHost: entry.SSHHost, SSHPort: entry.SSHPort, TOTPSecret: &totp, CustomFields: entry.Secret.CustomFields, Note: &note, TargetNodeID: entry.TargetNodeID, Tags: entry.Tags, AutoApprove: &aa, AllowedBots: entry.AllowedBots}); uErr != nil {
			return res, uErr
		}
		if targetID != "" {
			res.Updated++
		} else {
			res.Added++
		}
	}
	return res, nil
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
  %s vault list
- Run a command with injected API / .env secrets (stdout/stderr automatically redacted):
  %s vault exec --item <id-or-name> -- <command> [args...]
- Run an SSH or Git command using a stored SSH key via in-memory SSH agent:
  %s vault ssh --item <id-or-name> -- <ssh-target-or-command>
- Run a privileged host command with the machine's stored sudo password:
  %s vault sudo -- <command> [args...]
- Check out ephemeral 0600 login/OTP files for browser automation:
  %s vault checkout --url <https://...>
- If a credential is missing, stale, or not yet stored, request it interactively from the user instead of giving up:
  %s vault checkout --url <https://...> --force-prompt
  %s secret request --title <name> --kind <kind>
`, pebbleBin, pebbleBin, pebbleBin, pebbleBin, pebbleBin, pebbleBin, pebbleBin)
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
