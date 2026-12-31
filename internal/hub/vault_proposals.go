package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"bot-hub/internal/vault"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
)

const (
	CardCodeVaultSaveProposal  = "vault_save_proposal"
	CardCodeVaultSaveOverwrite = "vault_save_overwrite"

	CardActionVaultSaveApprove = "vault_save_approve"
	CardActionVaultSaveReject  = "vault_save_reject"

	defaultVaultProposalTTLSec = 1800
	minVaultProposalTTLSec     = 60
	maxVaultProposalTTLSec     = 3600
	maxVaultProposalFileBytes  = 64 * 1024
	vaultProposalDedupWindow   = 5 * time.Second
)

var (
	ErrVaultProposalExpired = errors.New("vault save proposal has expired; ask the bot to propose it again")
	ErrVaultProposalInvalid = errors.New("invalid vault save proposal")
)

type VaultSaveProposalRequest struct {
	Title           string            `json:"title"`
	Kind            string            `json:"kind"`
	Subkind         string            `json:"subkind,omitempty"`
	Reason          string            `json:"reason,omitempty"`
	Source          string            `json:"source,omitempty"`
	TargetItemID    string            `json:"targetItemId,omitempty"`
	TargetNodeID    string            `json:"targetNodeId,omitempty"`
	URL             string            `json:"url,omitempty"`
	Username        string            `json:"username,omitempty"`
	Password        string            `json:"password,omitempty"`
	Env             map[string]string `json:"env,omitempty"`
	PrivateKey      string            `json:"privateKey,omitempty"`
	PrivateKeyFile  string            `json:"privateKeyFile,omitempty"`
	EnvFile         string            `json:"envFile,omitempty"`
	Passphrase      string            `json:"passphrase,omitempty"`
	SSHHost         string            `json:"sshHost,omitempty"`
	SSHPort         int               `json:"sshPort,omitempty"`
	TOTPSecret      string            `json:"totpSecret,omitempty"`
	CustomFields    map[string]string `json:"customFields,omitempty"`
	Note            string            `json:"note,omitempty"`
	Tags            []string          `json:"tags,omitempty"`
	AutoApprove     *bool             `json:"autoApprove,omitempty"`
	AllowedBots     []string          `json:"allowedBots,omitempty"`
	ClientRequestID string            `json:"clientRequestId,omitempty"`
	TaskID          string            `json:"taskId,omitempty"`
	WakeOnResolve   *bool             `json:"wakeOnResolve,omitempty"`
	TTLSec          int               `json:"ttlSec,omitempty"`

	// TTLDuration is an unexported test/internal override for expiry duration.
	TTLDuration time.Duration `json:"-"`
}

type VaultSaveProposalResult struct {
	Status         string            `json:"status"`
	Async          bool              `json:"async,omitempty"`
	ProposalID     string            `json:"proposalId"`
	CardID         string            `json:"cardId"`
	Title          string            `json:"title"`
	Kind           string            `json:"kind"`
	Subkind        string            `json:"subkind,omitempty"`
	IsOverwrite    bool              `json:"isOverwrite"`
	ExistingItemID string            `json:"existingItemId,omitempty"`
	ExistingTitle  string            `json:"existingTitle,omitempty"`
	ConflictFields []string          `json:"conflictFields,omitempty"`
	ExpiresAt      string            `json:"expiresAt"`
	Message        state.ChatMessage `json:"message"`
	Note           string            `json:"note,omitempty"`
}

type pendingVaultSaveEntry struct {
	proposalID      string
	cardID          string
	botID           string
	taskID          string
	clientRequestID string
	dedupKey        string
	input           vault.UpsertInput
	isOverwrite     bool
	existingItemID  string
	existingTitle   string
	conflictFields  []string
	reason          string
	source          string
	createdAt       time.Time
	expiresAt       time.Time
	timer           *time.Timer
}

func newVaultProposalID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "vsp_" + hex.EncodeToString(b[:])
}

func wipePendingVaultSaveEntry(e *pendingVaultSaveEntry) {
	if e == nil {
		return
	}
	if e.timer != nil {
		e.timer.Stop()
		e.timer = nil
	}
	if e.input.Password != nil {
		*e.input.Password = ""
		e.input.Password = nil
	}
	if e.input.Passphrase != nil {
		*e.input.Passphrase = ""
		e.input.Passphrase = nil
	}
	if e.input.PrivateKey != nil {
		*e.input.PrivateKey = ""
		e.input.PrivateKey = nil
	}
	if e.input.TOTPSecret != nil {
		*e.input.TOTPSecret = ""
		e.input.TOTPSecret = nil
	}
	if e.input.Note != nil {
		*e.input.Note = ""
		e.input.Note = nil
	}
	for k := range e.input.Env {
		e.input.Env[k] = ""
		delete(e.input.Env, k)
	}
	e.input.Env = nil
	for k := range e.input.CustomFields {
		e.input.CustomFields[k] = ""
		delete(e.input.CustomFields, k)
	}
	e.input.CustomFields = nil
}

func normalizeVaultProposalKind(rawKind, rawSubkind string) (kind string, subkind string, err error) {
	k := strings.ToLower(strings.TrimSpace(rawKind))
	sk := strings.ToLower(strings.TrimSpace(rawSubkind))
	switch k {
	case vault.KindWebsiteLogin, "login", "website":
		return vault.KindWebsiteLogin, "", nil
	case vault.KindSystemKey:
		if sk == "" {
			sk = vault.SubkindAPIEnv
		}
		if sk != vault.SubkindAPIEnv && sk != vault.SubkindOSPassword {
			return "", "", fmt.Errorf("%w: unsupported system_key subkind %q (expected api_env or os_password)", ErrVaultProposalInvalid, rawSubkind)
		}
		return vault.KindSystemKey, sk, nil
	case "api_env", "api_key", "token", "env":
		return vault.KindSystemKey, vault.SubkindAPIEnv, nil
	case "os_password", "sudo_password":
		return vault.KindSystemKey, vault.SubkindOSPassword, nil
	case vault.KindSSHKey, "ssh":
		return vault.KindSSHKey, "", nil
	case vault.KindPersonalInfo, "secret_note", "note":
		return vault.KindPersonalInfo, "", nil
	default:
		return "", "", fmt.Errorf("%w: unsupported credential kind %q (expected website_login, system_key, ssh_key, or personal_info)", ErrVaultProposalInvalid, rawKind)
	}
}

func readBoundedProposalFile(path string) (string, error) {
	clean := strings.TrimSpace(path)
	if clean == "" {
		return "", nil
	}
	info, err := os.Stat(clean)
	if err != nil {
		return "", fmt.Errorf("%w: read file %q: %v", ErrVaultProposalInvalid, clean, err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%w: %q is not a regular file", ErrVaultProposalInvalid, clean)
	}
	if info.Size() > maxVaultProposalFileBytes {
		return "", fmt.Errorf("%w: file %q exceeds %d bytes limit", ErrVaultProposalInvalid, clean, maxVaultProposalFileBytes)
	}
	f, err := os.Open(clean)
	if err != nil {
		return "", fmt.Errorf("%w: open file %q: %v", ErrVaultProposalInvalid, clean, err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxVaultProposalFileBytes+1))
	if err != nil {
		return "", fmt.Errorf("%w: read file %q: %v", ErrVaultProposalInvalid, clean, err)
	}
	if len(data) > maxVaultProposalFileBytes {
		return "", fmt.Errorf("%w: file %q exceeds %d bytes limit", ErrVaultProposalInvalid, clean, maxVaultProposalFileBytes)
	}
	return string(data), nil
}

func parseProposalEnvFileContent(raw string) (map[string]string, error) {
	out := make(map[string]string)
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		trimmed = strings.TrimPrefix(trimmed, "export ")
		k, v, ok := strings.Cut(trimmed, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
			v = v[1 : len(v)-1]
		}
		if k == "" {
			continue
		}
		out[k] = v
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: envFile contains no KEY=VALUE entries", ErrVaultProposalInvalid)
	}
	return out, nil
}

func hasReservedSystemVaultTags(tags []string) bool {
	for _, t := range tags {
		lt := strings.ToLower(strings.TrimSpace(t))
		if lt == strings.ToLower(vault.TagSystemManaged) || lt == strings.ToLower(configVaultManagedTag) {
			return true
		}
	}
	return false
}

func (h *Hub) isVaultItemIDInActiveConfigSlots(itemID string) bool {
	if h == nil || itemID == "" {
		return false
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	if h.cfg == nil {
		return false
	}
	if h.cfg.BackgroundModel != nil && parseConfigVaultItemID(h.cfg.BackgroundModel.APIKeyVaultRef) == itemID {
		return true
	}
	if h.cfg.VoicePolishModel != nil && parseConfigVaultItemID(h.cfg.VoicePolishModel.APIKeyVaultRef) == itemID {
		return true
	}
	if h.cfg.VoiceASR != nil && parseConfigVaultItemID(h.cfg.VoiceASR.APIKeyVaultRef) == itemID {
		return true
	}
	if h.cfg.Memory != nil && h.cfg.Memory.Embedding != nil && parseConfigVaultItemID(h.cfg.Memory.Embedding.APIKeyVaultRef) == itemID {
		return true
	}
	return false
}

func (h *Hub) isRecordSystemManagedProtected(rec vault.StoredRecord) bool {
	if systemManagedSlotForRecord(rec, nil) != "" {
		return true
	}
	return h.isVaultItemIDInActiveConfigSlots(rec.ID)
}

func maskEnvSecretValue(val string) string {
	n := len([]rune(val))
	if n == 0 {
		return "••••"
	}
	// Only reveal last 4 ASCII non-space characters when length >= 12 so at least 8 chars remain hidden.
	if len(val) >= 12 {
		tail := val[len(val)-4:]
		allSafeASCII := true
		for i := 0; i < len(tail); i++ {
			c := tail[i]
			if c <= 0x20 || c >= 0x7f {
				allSafeASCII = false
				break
			}
		}
		if allSafeASCII {
			return "••••" + tail
		}
	}
	return fmt.Sprintf("•••• (%d chars)", n)
}

func vaultKindCardValue(kind, subkind string) string {
	switch kind {
	case vault.KindWebsiteLogin:
		return vault.KindWebsiteLogin
	case vault.KindSystemKey:
		if subkind == vault.SubkindOSPassword {
			return vault.SubkindOSPassword
		}
		return vault.SubkindAPIEnv
	case vault.KindSSHKey:
		return vault.KindSSHKey
	case vault.KindPersonalInfo:
		return vault.KindPersonalInfo
	default:
		return kind
	}
}

func extractHostFromURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(u.Host)
}

func buildVaultSaveRedactedSummary(in vault.UpsertInput, sshAlgo, sshFP string) (summary string, mono bool) {
	switch in.Kind {
	case vault.KindWebsiteLogin:
		var parts []string
		if host := extractHostFromURL(in.URL); host != "" {
			parts = append(parts, host)
		}
		if u := strings.TrimSpace(in.Username); u != "" {
			parts = append(parts, u)
		}
		if in.Password != nil && *in.Password != "" {
			parts = append(parts, "password: ••••••••")
		}
		if in.TOTPSecret != nil && strings.TrimSpace(*in.TOTPSecret) != "" {
			parts = append(parts, "2FA")
		}
		if len(in.CustomFields) > 0 {
			keys := sortedMapKeys(in.CustomFields)
			parts = append(parts, "fields: "+strings.Join(limitStrings(keys, 4), ", "))
		}
		if in.Note != nil && strings.TrimSpace(*in.Note) != "" {
			parts = append(parts, fmt.Sprintf("note (%d chars)", len([]rune(strings.TrimSpace(*in.Note)))))
		}
		return strings.Join(parts, " · "), false

	case vault.KindSystemKey:
		if in.Subkind == vault.SubkindOSPassword {
			var parts []string
			if node := strings.TrimSpace(in.TargetNodeID); node != "" {
				parts = append(parts, "node: "+node)
			}
			if u := strings.TrimSpace(in.Username); u != "" {
				parts = append(parts, "user: "+u)
			}
			if in.Password != nil && *in.Password != "" {
				parts = append(parts, "password: ••••••••")
			}
			return strings.Join(parts, " · "), false
		}
		keys := sortedMapKeys(in.Env)
		const maxShown = 6
		shown := make([]string, 0, min(len(keys), maxShown)+1)
		for i, k := range keys {
			if i >= maxShown {
				shown = append(shown, fmt.Sprintf("+%d more", len(keys)-maxShown))
				break
			}
			shown = append(shown, k+"="+maskEnvSecretValue(in.Env[k]))
		}
		return strings.Join(shown, ", "), true

	case vault.KindSSHKey:
		var parts []string
		if sshAlgo != "" {
			parts = append(parts, sshAlgo)
		}
		if sshFP != "" {
			parts = append(parts, sshFP)
		}
		if host := strings.TrimSpace(in.SSHHost); host != "" {
			target := host
			if u := strings.TrimSpace(in.Username); u != "" {
				target = u + "@" + target
			}
			if in.SSHPort > 0 && in.SSHPort != 22 {
				target = fmt.Sprintf("%s:%d", target, in.SSHPort)
			}
			parts = append(parts, target)
		}
		if in.Passphrase != nil && *in.Passphrase != "" {
			parts = append(parts, "passphrase: ••••••••")
		}
		return strings.Join(parts, " · "), true

	case vault.KindPersonalInfo:
		var parts []string
		if len(in.CustomFields) > 0 {
			keys := sortedMapKeys(in.CustomFields)
			parts = append(parts, "fields: "+strings.Join(limitStrings(keys, 6), ", "))
		}
		if in.Note != nil && strings.TrimSpace(*in.Note) != "" {
			parts = append(parts, fmt.Sprintf("note (%d chars)", len([]rune(strings.TrimSpace(*in.Note)))))
		}
		return strings.Join(parts, " · "), false

	default:
		return "••••••••", false
	}
}

func sortedMapKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func limitStrings(items []string, limit int) []string {
	if len(items) <= limit {
		return items
	}
	out := make([]string, 0, limit+1)
	out = append(out, items[:limit]...)
	out = append(out, fmt.Sprintf("+%d more", len(items)-limit))
	return out
}

func sanitizeSingleLineField(s string, maxRunes int) string {
	cleaned := strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	cleaned = strings.Join(strings.Fields(cleaned), " ")
	runes := []rune(cleaned)
	if len(runes) > maxRunes {
		return string(runes[:maxRunes-1]) + "…"
	}
	return cleaned
}

func vaultProposalTitleMatchCompatible(rec vault.StoredRecord, in vault.UpsertInput) bool {
	if vault.NormalizeNodeID(rec.TargetNodeID) != vault.NormalizeNodeID(in.TargetNodeID) {
		return false
	}
	switch in.Kind {
	case vault.KindWebsiteLogin:
		if vault.NormalizeUsername(rec.Username) != vault.NormalizeUsername(in.Username) {
			return false
		}
		exHosts := vault.NormalizeHostSet(rec.URL, rec.Hosts)
		inHosts := vault.NormalizeHostSet(in.URL, in.Hosts)
		if len(exHosts) > 0 && len(inHosts) > 0 && !vaultStringSlicesOverlap(exHosts, inHosts) {
			return false
		}
	case vault.KindSystemKey:
		exSub := effectiveSystemKeySubkind(rec.Subkind, len(rec.EnvKeys) > 0)
		inSub := effectiveSystemKeySubkind(in.Subkind, len(in.Env) > 0)
		if exSub != inSub {
			return false
		}
		if inSub == vault.SubkindOSPassword {
			if vault.NormalizeUsername(rec.Username) != vault.NormalizeUsername(in.Username) {
				return false
			}
		} else {
			exKeys := make([]string, 0, len(rec.EnvKeys))
			for _, k := range rec.EnvKeys {
				if up := strings.ToUpper(strings.TrimSpace(k)); up != "" {
					exKeys = append(exKeys, up)
				}
			}
			inKeys := make([]string, 0, len(in.Env))
			for k := range in.Env {
				if up := strings.ToUpper(strings.TrimSpace(k)); up != "" {
					inKeys = append(inKeys, up)
				}
			}
			if len(exKeys) > 0 && len(inKeys) > 0 && !vaultStringSlicesOverlap(exKeys, inKeys) {
				return false
			}
		}
	case vault.KindSSHKey:
		if vault.NormalizeUsername(rec.Username) != vault.NormalizeUsername(in.Username) {
			return false
		}
		exHost := strings.ToLower(strings.TrimSpace(rec.SSHHost))
		inHost := strings.ToLower(strings.TrimSpace(in.SSHHost))
		if exHost != "" && inHost != "" && exHost != inHost {
			return false
		}
	}
	return true
}

func (h *Hub) detectVaultProposalConflict(svc *vault.Service, in vault.UpsertInput, explicitTargetID string) (isOverwrite bool, existingID, existingTitle string, conflictFields []string, err error) {
	if systemConfigSlotByTitle(in.Title) != "" || hasReservedSystemVaultTags(in.Tags) {
		return false, "", "", nil, ErrVaultSystemManagedProtected
	}
	if tid := strings.TrimSpace(explicitTargetID); tid != "" {
		canonical := h.ResolveCanonicalVaultID(tid)
		rec, found, gErr := h.store.GetVaultRecord(canonical, false)
		if gErr != nil {
			return false, "", "", nil, gErr
		}
		if !found {
			return false, "", "", nil, fmt.Errorf("%w: target item %q not found", vault.ErrItemNotFound, tid)
		}
		if rec.Kind != in.Kind {
			return false, "", "", nil, fmt.Errorf("%w: target item kind %q does not match proposal kind %q", ErrVaultProposalInvalid, rec.Kind, in.Kind)
		}
		if h.isRecordSystemManagedProtected(rec) {
			return false, "", "", nil, ErrVaultSystemManagedProtected
		}
		if checkRes, cErr := svc.CheckDuplicateBeforeWrite(in, false); cErr == nil {
			for _, cand := range checkRes.Candidates {
				if cand.Existing.ID == rec.ID {
					conflictFields = slices.Clone(cand.ConflictFields)
					break
				}
			}
		}
		return true, rec.ID, rec.Title, conflictFields, nil
	}

	// Tier 1: semantic duplicate check via pebble-kit/vault.
	if checkRes, cErr := svc.CheckDuplicateBeforeWrite(in, false); cErr == nil && checkRes.HasDuplicate && len(checkRes.Candidates) > 0 {
		best := checkRes.Candidates[0]
		if rec, found, _ := h.store.GetVaultRecord(best.Existing.ID, false); found {
			if h.isRecordSystemManagedProtected(rec) {
				return false, "", "", nil, ErrVaultSystemManagedProtected
			}
			return true, rec.ID, rec.Title, slices.Clone(best.ConflictFields), nil
		}
	}

	// Tier 2: exact case-insensitive title match within same kind/subkind and compatible identity anchors.
	allActive, lErr := h.store.ListVaultRecords(false)
	if lErr != nil {
		return false, "", "", nil, lErr
	}
	normTitle := strings.TrimSpace(in.Title)
	for _, rec := range allActive {
		if rec.Kind != in.Kind {
			continue
		}
		if in.Subkind != "" && rec.Subkind != "" && rec.Subkind != in.Subkind {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(rec.Title), normTitle) {
			continue
		}
		if !vaultProposalTitleMatchCompatible(rec, in) {
			continue
		}
		if h.isRecordSystemManagedProtected(rec) {
			return false, "", "", nil, ErrVaultSystemManagedProtected
		}
		return true, rec.ID, rec.Title, nil, nil
	}
	return false, "", "", nil, nil
}

// ProposeVaultSave creates a zero-plaintext Vault save approval card in the bot's chat stream
// while keeping the sensitive payload exclusively in memory until approved, rejected, cancelled, or expired.
func (h *Hub) ProposeVaultSave(ctx context.Context, botID string, req VaultSaveProposalRequest) (VaultSaveProposalResult, error) {
	if h == nil || h.store == nil {
		return VaultSaveProposalResult{}, errors.New("hub unavailable")
	}
	botID = strings.TrimSpace(botID)
	h.lanesMu.RLock()
	lane, ok := h.lanes[botID]
	laneBot := config.BotConfig{}
	if ok {
		laneBot = lane.bot
	}
	h.lanesMu.RUnlock()
	if !ok {
		return VaultSaveProposalResult{}, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
	}

	title := strings.TrimSpace(req.Title)
	if title == "" {
		return VaultSaveProposalResult{}, fmt.Errorf("%w: title is required", ErrVaultProposalInvalid)
	}
	if err := validateCardText("title", title, maxCardTitleLen, false); err != nil {
		return VaultSaveProposalResult{}, fmt.Errorf("%w: %v", ErrVaultProposalInvalid, err)
	}
	kind, subkind, err := normalizeVaultProposalKind(req.Kind, req.Subkind)
	if err != nil {
		return VaultSaveProposalResult{}, err
	}

	// Build vault.UpsertInput with full validation before touching state.
	in := vault.UpsertInput{
		Kind:         kind,
		Subkind:      subkind,
		Title:        title,
		URL:          strings.TrimSpace(req.URL),
		Username:     strings.TrimSpace(req.Username),
		TargetNodeID: strings.TrimSpace(req.TargetNodeID),
		SSHHost:      strings.TrimSpace(req.SSHHost),
		SSHPort:      req.SSHPort,
		Tags:         slices.Clone(req.Tags),
		AllowedBots:  slices.Clone(req.AllowedBots),
		AutoApprove:  req.AutoApprove,
	}
	if in.URL != "" {
		if err := validateCardText("url", in.URL, maxCardFieldValueLen, true); err != nil {
			return VaultSaveProposalResult{}, fmt.Errorf("%w: %v", ErrVaultProposalInvalid, err)
		}
	}
	if req.Password != "" {
		pw := req.Password
		in.Password = &pw
	}
	if req.Passphrase != "" {
		pp := req.Passphrase
		in.Passphrase = &pp
	}
	if req.TOTPSecret != "" {
		tp := strings.TrimSpace(req.TOTPSecret)
		if _, pErr := vault.ParseTOTPSecret(tp); pErr != nil {
			return VaultSaveProposalResult{}, fmt.Errorf("%w: invalid totpSecret: %v", ErrVaultProposalInvalid, pErr)
		}
		in.TOTPSecret = &tp
	}
	if req.Note != "" {
		nt := req.Note
		in.Note = &nt
	}
	if len(req.Env) > 0 {
		envCopy := make(map[string]string, len(req.Env))
		for k, v := range req.Env {
			envCopy[strings.TrimSpace(k)] = v
		}
		in.Env = envCopy
	} else if strings.TrimSpace(req.EnvFile) != "" {
		rawEnv, fErr := readBoundedProposalFile(req.EnvFile)
		if fErr != nil {
			return VaultSaveProposalResult{}, fErr
		}
		parsedEnv, pErr := parseProposalEnvFileContent(rawEnv)
		if pErr != nil {
			return VaultSaveProposalResult{}, pErr
		}
		in.Env = parsedEnv
	}
	if req.PrivateKey != "" {
		pk := req.PrivateKey
		in.PrivateKey = &pk
	} else if strings.TrimSpace(req.PrivateKeyFile) != "" {
		rawPK, fErr := readBoundedProposalFile(req.PrivateKeyFile)
		if fErr != nil {
			return VaultSaveProposalResult{}, fErr
		}
		if strings.TrimSpace(rawPK) == "" {
			return VaultSaveProposalResult{}, fmt.Errorf("%w: privateKeyFile is empty", ErrVaultProposalInvalid)
		}
		in.PrivateKey = &rawPK
	}
	if len(req.CustomFields) > 0 {
		cfCopy := make(map[string]string, len(req.CustomFields))
		for k, v := range req.CustomFields {
			if tk := strings.TrimSpace(k); tk != "" {
				cfCopy[tk] = v
			}
		}
		in.CustomFields = cfCopy
	}

	var sshAlgo, sshFP string
	switch kind {
	case vault.KindWebsiteLogin:
		hasSecret := (in.Password != nil && *in.Password != "") ||
			(in.TOTPSecret != nil && *in.TOTPSecret != "") ||
			len(in.CustomFields) > 0 ||
			(in.Note != nil && strings.TrimSpace(*in.Note) != "")
		if !hasSecret {
			return VaultSaveProposalResult{}, fmt.Errorf("%w: website_login requires password, totpSecret, customFields, or note", ErrVaultProposalInvalid)
		}
	case vault.KindSystemKey:
		if subkind == vault.SubkindOSPassword {
			if in.Password == nil || *in.Password == "" {
				return VaultSaveProposalResult{}, fmt.Errorf("%w: os_password requires a non-empty password", ErrVaultProposalInvalid)
			}
			if in.TargetNodeID == "" {
				in.TargetNodeID = h.HostID()
			}
		} else {
			if len(in.Env) == 0 {
				return VaultSaveProposalResult{}, fmt.Errorf("%w: system_key (api_env) requires at least one env key-value pair", ErrVaultProposalInvalid)
			}
			for k, v := range in.Env {
				if err := vault.ValidateEnvVarName(k); err != nil {
					return VaultSaveProposalResult{}, fmt.Errorf("%w: invalid env var name %q: %v", ErrVaultProposalInvalid, k, err)
				}
				if err := vault.ValidateEnvValue(v); err != nil {
					return VaultSaveProposalResult{}, fmt.Errorf("%w: invalid env value for %q: %v", ErrVaultProposalInvalid, k, err)
				}
			}
		}
	case vault.KindSSHKey:
		if in.PrivateKey == nil || strings.TrimSpace(*in.PrivateKey) == "" {
			return VaultSaveProposalResult{}, fmt.Errorf("%w: ssh_key requires privateKey or privateKeyFile", ErrVaultProposalInvalid)
		}
		pass := ""
		if in.Passphrase != nil {
			pass = *in.Passphrase
		}
		_, _, fp, algo, pErr := vault.ParseSSHPrivateKey(*in.PrivateKey, pass)
		if pErr != nil {
			return VaultSaveProposalResult{}, fmt.Errorf("%w: invalid SSH private key: %v", ErrVaultProposalInvalid, pErr)
		}
		sshAlgo, sshFP = algo, fp
	case vault.KindPersonalInfo:
		if len(in.CustomFields) == 0 && (in.Note == nil || strings.TrimSpace(*in.Note) == "") {
			return VaultSaveProposalResult{}, fmt.Errorf("%w: personal_info requires customFields or note", ErrVaultProposalInvalid)
		}
	}

	svc, err := h.EnsureVault()
	if err != nil {
		return VaultSaveProposalResult{}, err
	}
	isOverwrite, existingID, existingTitle, conflictFields, err := h.detectVaultProposalConflict(svc, in, req.TargetItemID)
	if err != nil {
		return VaultSaveProposalResult{}, err
	}

	taskID := strings.TrimSpace(req.TaskID)
	clientReqID := strings.TrimSpace(req.ClientRequestID)
	now := h.now().UTC()
	ttl := req.TTLDuration
	if ttl <= 0 {
		ttlSec := req.TTLSec
		if ttlSec <= 0 {
			ttlSec = defaultVaultProposalTTLSec
		}
		if ttlSec < minVaultProposalTTLSec {
			ttlSec = minVaultProposalTTLSec
		}
		if ttlSec > maxVaultProposalTTLSec {
			ttlSec = maxVaultProposalTTLSec
		}
		ttl = time.Duration(ttlSec) * time.Second
	}
	dedupKey := strings.Join([]string{
		botID,
		taskID,
		in.Kind,
		in.Subkind,
		strings.ToLower(strings.TrimSpace(in.Title)),
		existingID,
	}, "|")

	// Check idempotency / short-window dedup before allocating a new card.
	h.vaultSaveMu.Lock()
	if h.vaultSaveProposals == nil {
		h.vaultSaveProposals = make(map[string]*pendingVaultSaveEntry)
	}
	for _, existing := range h.vaultSaveProposals {
		if existing.botID != botID || !existing.expiresAt.After(now) {
			continue
		}
		matchedClient := clientReqID != "" && existing.clientRequestID == clientReqID
		matchedWindow := existing.dedupKey == dedupKey && now.Sub(existing.createdAt) < vaultProposalDedupWindow
		if matchedClient || matchedWindow {
			existingCardID := existing.cardID
			res := VaultSaveProposalResult{
				Status:         "pending",
				Async:          true,
				ProposalID:     existing.proposalID,
				CardID:         existing.cardID,
				Title:          existing.input.Title,
				Kind:           existing.input.Kind,
				Subkind:        existing.input.Subkind,
				IsOverwrite:    existing.isOverwrite,
				ExistingItemID: existing.existingItemID,
				ExistingTitle:  existing.existingTitle,
				ConflictFields: slices.Clone(existing.conflictFields),
				ExpiresAt:      existing.expiresAt.UTC().Format(time.RFC3339),
				Note:           "Vault save proposal is already pending user confirmation. Stop calling tools and wait for user approval or rejection.",
			}
			h.vaultSaveMu.Unlock()
			if msg, found, _ := h.store.GetMessageByUID(existingCardID); found {
				res.Message = msg
			}
			return res, nil
		}
	}
	h.vaultSaveMu.Unlock()

	// Build zero-plaintext card fields.
	sourceSummary := sanitizeSingleLineField(cmp.Or(strings.TrimSpace(req.Source), strings.TrimSpace(req.Reason)), 240)
	if strings.TrimSpace(req.Source) != "" && strings.TrimSpace(req.Reason) != "" && !strings.EqualFold(strings.TrimSpace(req.Source), strings.TrimSpace(req.Reason)) {
		sourceSummary = sanitizeSingleLineField(strings.TrimSpace(req.Source)+" — "+strings.TrimSpace(req.Reason), 240)
	}
	redactedSummary, summaryMono := buildVaultSaveRedactedSummary(in, sshAlgo, sshFP)

	fields := make([]state.ChatCardField, 0, 5)
	fields = append(fields, state.ChatCardField{Label: "Item", Value: in.Title})
	fields = append(fields, state.ChatCardField{Label: "Type", Value: vaultKindCardValue(in.Kind, in.Subkind)})
	if sourceSummary != "" {
		fields = append(fields, state.ChatCardField{Label: "Source", Value: sourceSummary})
	}
	if isOverwrite && existingTitle != "" {
		targetVal := existingTitle
		if len(conflictFields) > 0 {
			targetVal = fmt.Sprintf("%s (%s)", existingTitle, strings.Join(limitStrings(conflictFields, 5), ", "))
		}
		fields = append(fields, state.ChatCardField{Label: "Existing item", Value: targetVal})
	}
	if redactedSummary != "" {
		fields = append(fields, state.ChatCardField{Label: "Summary", Value: redactedSummary, Mono: summaryMono})
	}

	proposalID := newVaultProposalID()
	cardID := newCardID()
	cardCode := CardCodeVaultSaveProposal
	cardBadge := "Vault"
	approveLabel := "Approve & Save"
	if isOverwrite {
		cardCode = CardCodeVaultSaveOverwrite
		cardBadge = "Vault · Overwrite"
		approveLabel = "Approve & Overwrite"
	}

	wakeOnResolve := true
	if req.WakeOnResolve != nil {
		wakeOnResolve = *req.WakeOnResolve
	}
	var taskAlias, taskTitle, rippleID string
	if taskID != "" {
		taskAlias, taskTitle, rippleID = h.lookupTaskAttribution(taskID)
	}

	card := state.ChatCard{
		ID:     cardID,
		Kind:   "confirm",
		Code:   cardCode,
		Badge:  cardBadge,
		Title:  in.Title,
		Fields: fields,
		Actions: []state.ChatCardAction{
			{
				ID:      "reject",
				Label:   "Reject",
				Style:   "secondary",
				Kind:    CardActionVaultSaveReject,
				Payload: map[string]any{"proposalId": proposalID},
			},
			{
				ID:    "approve",
				Label: approveLabel,
				Style: "primary",
				Kind:  CardActionVaultSaveApprove,
				Payload: map[string]any{
					"proposalId": proposalID,
					"overwrite":  isOverwrite,
				},
			},
		},
		Status:        state.ChatCardStatusPending,
		WakeOnResolve: wakeOnResolve,
		TaskID:        taskID,
		TaskAlias:     taskAlias,
		TaskTitle:     taskTitle,
		RippleID:      rippleID,
	}

	expiresAt := now.Add(ttl)
	entry := &pendingVaultSaveEntry{
		proposalID:      proposalID,
		cardID:          cardID,
		botID:           botID,
		taskID:          taskID,
		clientRequestID: clientReqID,
		dedupKey:        dedupKey,
		input:           in,
		isOverwrite:     isOverwrite,
		existingItemID:  existingID,
		existingTitle:   existingTitle,
		conflictFields:  slices.Clone(conflictFields),
		reason:          strings.TrimSpace(req.Reason),
		source:          strings.TrimSpace(req.Source),
		createdAt:       now,
		expiresAt:       expiresAt,
	}

	// Register in memory before persisting the card so an immediate click finds the proposal,
	// then start the expiry timer AFTER the card is persisted to avoid expiry racing ahead of persistence.
	h.vaultSaveMu.Lock()
	if h.vaultSaveProposals == nil {
		h.vaultSaveProposals = make(map[string]*pendingVaultSaveEntry)
	}
	h.vaultSaveProposals[proposalID] = entry
	h.vaultSaveMu.Unlock()

	h.persistAndSyncVaultSaveProposal(svc, entry)

	lane.turnMu.Lock()
	sessID, turn := lane.activeSessionID, lane.activeTurn
	lane.turnMu.Unlock()
	if sessID == "" {
		if sess, sErr := h.store.EnsureActiveSession(botID, laneBot.Harness, laneBot.Model); sErr == nil {
			h.onActiveSessionEnsured(botID, sess, laneBot.Harness, laneBot.Model)
			sessID, turn = sess.ID, sess.TurnCount
		}
	}

	saved := h.appendBoundaryMessageAndCheckpoint(botID, state.ChatMessage{
		ID:        cardID,
		BotID:     botID,
		SessionID: sessID,
		Turn:      turn,
		Role:      "card",
		From:      "bot:" + botID,
		Text:      formatCardFallbackText(card),
		Card:      &card,
	})
	h.vaultSaveMu.Lock()
	if cur, exists := h.vaultSaveProposals[proposalID]; exists && cur == entry {
		entry.timer = time.AfterFunc(ttl, func() {
			h.expireVaultSaveProposal(proposalID)
		})
	}
	h.vaultSaveMu.Unlock()
	if taskID == "" {
		lane.recordUserOutbound()
	} else {
		h.tasksMu.Lock()
		h.taskStateLocked(taskID).cardSent++
		h.tasksMu.Unlock()
	}
	if taskID != "" && wakeOnResolve {
		if run := h.lookupTaskRun(taskID); run != nil {
			run.setPendingCard(newTaskCardHandle(cardID))
			h.setTaskWaitingState(taskID, botID, state.TaskStatusWaitingQuestion, state.TaskEventQuestion, map[string]any{
				"cardId": cardID,
				"title":  card.Title,
			})
		}
	}

	return VaultSaveProposalResult{
		Status:         "pending",
		Async:          true,
		ProposalID:     proposalID,
		CardID:         cardID,
		Title:          in.Title,
		Kind:           in.Kind,
		Subkind:        in.Subkind,
		IsOverwrite:    isOverwrite,
		ExistingItemID: existingID,
		ExistingTitle:  existingTitle,
		ConflictFields: slices.Clone(conflictFields),
		ExpiresAt:      expiresAt.UTC().Format(time.RFC3339),
		Message:        saved,
		Note:           "Vault save approval card sent to the user. Stop calling tools and end this turn so you resume automatically once the user approves or rejects.",
	}, nil
}

func (h *Hub) takeVaultSaveProposal(proposalID string) (*pendingVaultSaveEntry, bool) {
	if h == nil {
		return nil, false
	}
	id := strings.TrimSpace(proposalID)
	if id == "" {
		return nil, false
	}
	h.vaultSaveMu.Lock()
	entry, ok := h.vaultSaveProposals[id]
	if ok {
		delete(h.vaultSaveProposals, id)
	}
	h.vaultSaveMu.Unlock()
	if !ok || entry == nil {
		return nil, false
	}
	if entry.timer != nil {
		entry.timer.Stop()
		entry.timer = nil
	}
	return entry, true
}

func (h *Hub) expireVaultSaveProposal(proposalID string) {
	entry, ok := h.takeVaultSaveProposal(proposalID)
	if !ok {
		return
	}
	cardID := entry.cardID
	title := entry.input.Title
	taskID := entry.taskID
	wipePendingVaultSaveEntry(entry)
	if h.isClosed() || h.store == nil || cardID == "" {
		return
	}
	h.markSyncedVaultSaveProposalTerminal(proposalID, state.VaultProposalStatusExpired)
	h.resolvePendingVaultProposalCard(cardID, "expired", "Expired", title)
	if taskID != "" {
		h.resolveTaskCard(taskID, cardID, buildVaultSaveExpiredWakePrompt(title))
	}
}

func (h *Hub) resolvePendingVaultProposalCard(cardID, resolvedActionID, resolvedLabel, summary string) {
	if h == nil || h.store == nil || cardID == "" {
		return
	}
	h.cardsMu.Lock()
	if h.resolvingCards == nil {
		h.resolvingCards = make(map[string]bool)
	}
	if h.resolvingCards[cardID] {
		h.cardsMu.Unlock()
		return
	}
	h.resolvingCards[cardID] = true
	h.cardsMu.Unlock()
	defer func() {
		h.cardsMu.Lock()
		delete(h.resolvingCards, cardID)
		h.cardsMu.Unlock()
	}()

	msg, found, err := h.store.GetMessageByUID(cardID)
	if err != nil || !found || msg.Role != "card" || msg.Card == nil {
		return
	}
	card := *msg.Card
	if card.Status == state.ChatCardStatusConfirmed || card.Status == state.ChatCardStatusDismissed {
		return
	}
	card.Status = state.ChatCardStatusDismissed
	card.ResolvedActionID = resolvedActionID
	card.ResolvedLabel = resolvedLabel
	card.ResultSummary = strings.TrimSpace(summary)
	card.ErrorText = ""
	card.ResolvedAt = h.now().UTC().Format(time.RFC3339)
	if updated, ok, uErr := h.store.UpdateMessageCardWithBase(msg, card); uErr == nil && ok {
		h.publishUpdatedMessage(updated)
	}
}

// CancelVaultSaveProposalsByBot wipes and cancels pending vault save proposals for botID
// (or all proposals when botID is empty, such as during Hub.Close).
func (h *Hub) CancelVaultSaveProposalsByBot(botID string) int {
	if h == nil {
		return 0
	}
	target := strings.TrimSpace(botID)
	var removed []*pendingVaultSaveEntry
	h.vaultSaveMu.Lock()
	for id, entry := range h.vaultSaveProposals {
		if target == "" || entry.botID == target {
			removed = append(removed, entry)
			delete(h.vaultSaveProposals, id)
		}
	}
	h.vaultSaveMu.Unlock()
	closing := h.isClosed()
	for _, entry := range removed {
		proposalID, cardID, title := entry.proposalID, entry.cardID, entry.input.Title
		wipePendingVaultSaveEntry(entry)
		if !closing && target != "" && cardID != "" {
			h.markSyncedVaultSaveProposalTerminal(proposalID, state.VaultProposalStatusCancelled)
			h.resolvePendingVaultProposalCard(cardID, "cancelled", "Cancelled", title)
		}
	}
	return len(removed)
}

// CancelVaultSaveProposalsByTask wipes and cancels pending vault save proposals associated with taskID.
func (h *Hub) CancelVaultSaveProposalsByTask(taskID string) int {
	if h == nil {
		return 0
	}
	target := strings.TrimSpace(taskID)
	if target == "" {
		return 0
	}
	var removed []*pendingVaultSaveEntry
	h.vaultSaveMu.Lock()
	for id, entry := range h.vaultSaveProposals {
		if entry.taskID == target {
			removed = append(removed, entry)
			delete(h.vaultSaveProposals, id)
		}
	}
	h.vaultSaveMu.Unlock()
	closing := h.isClosed()
	for _, entry := range removed {
		proposalID, cardID, title := entry.proposalID, entry.cardID, entry.input.Title
		wipePendingVaultSaveEntry(entry)
		if !closing && cardID != "" {
			h.markSyncedVaultSaveProposalTerminal(proposalID, state.VaultProposalStatusCancelled)
			h.resolvePendingVaultProposalCard(cardID, "cancelled", "Cancelled", title)
		}
	}
	return len(removed)
}

// IsVaultSaveProposalCardCode reports whether code belongs to a Vault save/overwrite
// confirmation card that must survive originating-host offline failover.
func IsVaultSaveProposalCardCode(code string) bool {
	c := strings.TrimSpace(code)
	return c == CardCodeVaultSaveProposal || c == CardCodeVaultSaveOverwrite
}

func (h *Hub) persistAndSyncVaultSaveProposal(svc *vault.Service, entry *pendingVaultSaveEntry) {
	if h == nil || h.store == nil || svc == nil || entry == nil {
		return
	}
	kr := svc.Keyring()
	if kr == nil {
		return
	}
	rawInput, err := json.Marshal(entry.input)
	if err != nil {
		return
	}
	keyID, saltHex, nonceHex, cipherB64, err := kr.EncryptPayload(
		entry.proposalID,
		"_vault_proposal",
		entry.input.Subkind,
		vault.SecretPayload{Note: string(rawInput)},
	)
	if err != nil {
		return
	}
	nowStr := entry.createdAt.UTC().Format(state.FixedWidthUTCFormat)
	synced := state.SyncedVaultSaveProposal{
		ProposalID:     entry.proposalID,
		CardID:         entry.cardID,
		BotID:          entry.botID,
		TaskID:         entry.taskID,
		Title:          entry.input.Title,
		Kind:           entry.input.Kind,
		Subkind:        entry.input.Subkind,
		IsOverwrite:    entry.isOverwrite,
		ExistingItemID: entry.existingItemID,
		ExistingTitle:  entry.existingTitle,
		ConflictFields: slices.Clone(entry.conflictFields),
		Reason:         entry.reason,
		Source:         entry.source,
		KeyID:          keyID,
		SaltHex:        saltHex,
		NonceHex:       nonceHex,
		CiphertextB64:  cipherB64,
		Status:         state.VaultProposalStatusPending,
		OriginHost:     h.selfCanonicalScheduleID(),
		CreatedAt:      nowStr,
		ExpiresAt:      entry.expiresAt.UTC().Format(time.RFC3339),
		UpdatedAt:      nowStr,
	}
	if _, err := h.store.UpsertSyncedVaultSaveProposal(synced); err == nil {
		h.publishMeshLedgerVaultProposal(synced)
	}
}

func (h *Hub) markSyncedVaultSaveProposalTerminal(proposalID, status string) {
	if h == nil || h.store == nil {
		return
	}
	id := strings.TrimSpace(proposalID)
	if id == "" {
		return
	}
	nowStr := h.now().UTC().Format(state.FixedWidthUTCFormat)
	rec, ok, _ := h.store.GetSyncedVaultSaveProposal(id)
	if !ok {
		rec = state.SyncedVaultSaveProposal{
			ProposalID: id,
			OriginHost: h.selfCanonicalScheduleID(),
			CreatedAt:  nowStr,
		}
	}
	rec.Status = status
	rec.KeyID = ""
	rec.SaltHex = ""
	rec.NonceHex = ""
	rec.CiphertextB64 = ""
	rec.UpdatedAt = nowStr
	if changed, err := h.store.UpsertSyncedVaultSaveProposal(rec); err == nil && changed {
		h.publishMeshLedgerVaultProposal(rec)
	}
}

func (h *Hub) loadSyncedVaultSaveProposalEntry(svc *vault.Service, proposalID string) (*pendingVaultSaveEntry, bool, error) {
	if h == nil || h.store == nil || svc == nil {
		return nil, false, nil
	}
	rec, found, err := h.store.GetSyncedVaultSaveProposal(proposalID)
	if err != nil || !found {
		return nil, false, err
	}
	if state.IsVaultProposalTerminalStatus(rec.Status) || strings.TrimSpace(rec.CiphertextB64) == "" {
		return nil, false, nil
	}
	expAt, pErr := time.Parse(time.RFC3339, strings.TrimSpace(rec.ExpiresAt))
	if pErr != nil || h.now().UTC().After(expAt) {
		h.markSyncedVaultSaveProposalTerminal(rec.ProposalID, state.VaultProposalStatusExpired)
		return nil, false, nil
	}
	kr := svc.Keyring()
	if kr == nil {
		return nil, false, errors.New("vault keyring unavailable")
	}
	secret, dErr := kr.DecryptPayload(vault.StoredRecord{
		ID:            rec.ProposalID,
		Kind:          "_vault_proposal",
		Subkind:       rec.Subkind,
		KeyID:         rec.KeyID,
		SaltHex:       rec.SaltHex,
		NonceHex:      rec.NonceHex,
		CiphertextB64: rec.CiphertextB64,
	})
	if dErr != nil {
		return nil, false, fmt.Errorf("decrypt synced vault save proposal: %w", dErr)
	}
	var in vault.UpsertInput
	if uErr := json.Unmarshal([]byte(secret.Note), &in); uErr != nil {
		return nil, false, fmt.Errorf("decode synced vault save proposal: %w", uErr)
	}
	createdAt, _ := time.Parse(state.FixedWidthUTCFormat, rec.CreatedAt)
	return &pendingVaultSaveEntry{
		proposalID:     rec.ProposalID,
		cardID:         rec.CardID,
		botID:          rec.BotID,
		taskID:         rec.TaskID,
		input:          in,
		isOverwrite:    rec.IsOverwrite,
		existingItemID: rec.ExistingItemID,
		existingTitle:  rec.ExistingTitle,
		conflictFields: slices.Clone(rec.ConflictFields),
		reason:         rec.Reason,
		source:         rec.Source,
		createdAt:      createdAt,
		expiresAt:      expAt,
	}, true, nil
}

func (h *Hub) approveVaultSaveProposal(ctx context.Context, botID, cardID string, payload map[string]any) (resolvedActionID, resolvedLabel, cardSummary, wakePrompt string, err error) {
	proposalID, _ := cardPayloadString(payload, "proposalId", "proposal_id")
	svc, sErr := h.EnsureVault()
	if sErr != nil {
		return "", "", "", "", sErr
	}
	entry, ok := h.takeVaultSaveProposal(proposalID)
	if !ok {
		syncedEntry, syncedOK, loadErr := h.loadSyncedVaultSaveProposalEntry(svc, proposalID)
		if loadErr != nil {
			return "", "", "", "", loadErr
		}
		if !syncedOK {
			return "expired", "Expired", "", "", ErrVaultProposalExpired
		}
		entry = syncedEntry
	}
	defer wipePendingVaultSaveEntry(entry)

	if entry.cardID != "" && entry.cardID != cardID {
		return "expired", "Expired", "", "", ErrVaultProposalExpired
	}
	if h.now().UTC().After(entry.expiresAt) {
		h.markSyncedVaultSaveProposalTerminal(proposalID, state.VaultProposalStatusExpired)
		return "expired", "Expired", "", "", ErrVaultProposalExpired
	}

	if systemConfigSlotByTitle(entry.input.Title) != "" || hasReservedSystemVaultTags(entry.input.Tags) {
		return "", "", "", "", ErrVaultSystemManagedProtected
	}

	actorID := cmp.Or(strings.TrimSpace(entry.botID), strings.TrimSpace(botID), "bot")
	var saved vault.ItemSummary
	wasOverwrite := false

	if entry.isOverwrite && strings.TrimSpace(entry.existingItemID) != "" {
		targetID := h.ResolveCanonicalVaultID(entry.existingItemID)
		rec, found, gErr := h.store.GetVaultRecord(targetID, false)
		if gErr != nil {
			return "", "", "", "", gErr
		}
		if found {
			if h.isRecordSystemManagedProtected(rec) {
				return "", "", "", "", ErrVaultSystemManagedProtected
			}
			merged, mErr := h.ApplyVaultPreWriteAction(entry.input, "overwrite", rec.ID, "bot", actorID)
			if mErr != nil {
				return "", "", "", "", mErr
			}
			saved = merged
			wasOverwrite = true
			_ = h.store.AppendVaultAudit(vault.AuditEntry{
				ItemID:    saved.ID,
				ItemTitle: saved.Title,
				ActorKind: "bot",
				ActorID:   actorID,
				Action:    "approved_propose_overwrite",
			})
		}
	}

	if !wasOverwrite {
		in := entry.input
		in.ID = ""
		created, uErr := svc.UpsertItem(in)
		if uErr != nil {
			return "", "", "", "", uErr
		}
		saved = created
		_ = h.store.AppendVaultAudit(vault.AuditEntry{
			ItemID:    saved.ID,
			ItemTitle: saved.Title,
			ActorKind: "bot",
			ActorID:   actorID,
			Action:    "approved_propose_save",
		})
		h.BroadcastVaultUpdated()
		h.notifyLocalVaultSync()
	}

	if wasOverwrite {
		resolvedActionID = "updated"
		resolvedLabel = "Updated"
	} else {
		resolvedActionID = "saved"
		resolvedLabel = "Saved"
	}
	h.markSyncedVaultSaveProposalTerminal(proposalID, state.VaultProposalStatusResolved)
	cardSummary = strings.TrimSpace(saved.Title)
	wakePrompt = buildVaultSaveApprovedWakePrompt(saved, wasOverwrite)
	return resolvedActionID, resolvedLabel, cardSummary, wakePrompt, nil
}

func (h *Hub) rejectVaultSaveProposal(cardTitle string, payload map[string]any) (resolvedActionID, resolvedLabel, cardSummary, wakePrompt string) {
	proposalID, _ := cardPayloadString(payload, "proposalId", "proposal_id")
	title := strings.TrimSpace(cardTitle)
	if entry, ok := h.takeVaultSaveProposal(proposalID); ok {
		if strings.TrimSpace(entry.input.Title) != "" {
			title = strings.TrimSpace(entry.input.Title)
		}
		wipePendingVaultSaveEntry(entry)
	}
	h.markSyncedVaultSaveProposalTerminal(proposalID, state.VaultProposalStatusRejected)
	return "rejected", "Rejected", title, buildVaultSaveRejectedWakePrompt(title)
}

func buildVaultSaveApprovedWakePrompt(saved vault.ItemSummary, wasOverwrite bool) string {
	action := "created"
	if wasOverwrite {
		action = "updated"
	}
	lines := []string{
		"[Vault Save Proposal Approved]",
		"The user approved saving this credential to Pebble Vault.",
		"status: saved",
		"action: " + action,
		"vaultItemId: " + sanitizeCardPromptInline(saved.ID),
		"title: " + sanitizeCardPromptInline(saved.Title),
		"kind: " + sanitizeCardPromptInline(saved.Kind),
		"Continue and finish your task concisely. Never repeat secret values in chat.",
	}
	return strings.Join(lines, "\n")
}

func buildVaultSaveRejectedWakePrompt(title string) string {
	lines := []string{
		"[Vault Save Proposal Rejected]",
		"The user declined saving this credential to Pebble Vault. The pending secret payload has been purged.",
		"status: rejected",
		"action: rejected",
		"title: " + sanitizeCardPromptInline(title),
		"Do not write or retry silently. Proceed without saving or report concisely to the user.",
	}
	return strings.Join(lines, "\n")
}

func buildVaultSaveExpiredWakePrompt(title string) string {
	lines := []string{
		"[Vault Save Proposal Expired]",
		"The Vault save approval card expired before the user responded. The pending secret payload has been purged.",
		"status: expired",
		"title: " + sanitizeCardPromptInline(title),
		"Do not retry silently unless the user asks.",
	}
	return strings.Join(lines, "\n")
}

// PendingVaultSaveProposalCount returns the number of active in-memory proposals (for tests/diagnostics).
func (h *Hub) PendingVaultSaveProposalCount() int {
	if h == nil {
		return 0
	}
	h.vaultSaveMu.Lock()
	n := len(h.vaultSaveProposals)
	h.vaultSaveMu.Unlock()
	return n
}
