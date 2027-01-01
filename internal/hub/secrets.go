package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"bot-hub/internal/secretstore"
	"bot-hub/internal/state"
	"bot-hub/internal/vault"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const SecretPresetWebsiteLogin, SecretPresetTerminal, SecretPresetOTP, SecretPresetAPIToken, SecretPresetPersonalInfo, SecretDeliveryFile, SecretDeliveryRef, SecretStatusPending, SecretStatusSaved, SecretStatusDeclined, SecretStatusCancelled, SecretStatusTimedOut, SecretStatusTakeoverRequested = "website_login", "terminal_secret", "otp", "api_token", "personal_info", "file", "secretRef", "pending", "saved", "declined", "cancelled", "timed_out", "takeover_requested"
const (
	SecretModeCollect      = "collect"
	SecretModeVaultApprove = "vault_approve"
)
const (
	CardCodeVaultAutoReused = "vault_auto_reused"
	CardCodeVaultApproved   = "vault_approved"
)
const VaultSavePolicyAuto, VaultSavePolicyDefaultOn, VaultSavePolicyDefaultOff, VaultSavePolicyOff = "auto", "default_on", "default_off", "off"
const VaultOutcomeSaved, VaultOutcomeReused, VaultOutcomeNotSaved, VaultOutcomeFailed = "saved", "reused", "not_saved", "failed"
const maxSecretTimeoutSec, minSecretTimeoutSec, maxSecretFields = 3600, 10, 8

var secretDedupeWindow = 5 * time.Second
var secretNowFunc = time.Now

var ErrSecretNotFound, ErrSecretAlreadyResolved, ErrInteractiveSecretUnavailable = errors.New("secret request not found"), errors.New("secret request is already resolved"), errors.New("interactive_secret_unavailable")

type SecretFieldSpec struct {
	Name         string `json:"name"`
	Label        string `json:"label"`
	Kind         string `json:"kind,omitempty"`
	Secret       bool   `json:"secret"`
	Placeholder  string `json:"placeholder,omitempty"`
	Value        string `json:"value,omitempty"`
	DefaultValue string `json:"defaultValue,omitempty"`
	Required     bool   `json:"required"`
}
type SecretFieldInput struct {
	Name         string `json:"name"`
	Label        string `json:"label"`
	Kind         string `json:"kind,omitempty"`
	Secret       *bool  `json:"secret,omitempty"`
	Placeholder  string `json:"placeholder,omitempty"`
	Value        string `json:"value,omitempty"`
	DefaultValue string `json:"defaultValue,omitempty"`
	Required     *bool  `json:"required,omitempty"`
}
type VaultApprovalCandidate struct {
	ItemID   string `json:"itemId"`
	Title    string `json:"title"`
	Kind     string `json:"kind,omitempty"`
	Subkind  string `json:"subkind,omitempty"`
	Host     string `json:"host,omitempty"`
	URL      string `json:"url,omitempty"`
	Username string `json:"username,omitempty"`
	HasOTP   bool   `json:"hasOtp,omitempty"`
}
type PendingSecretRequest struct {
	ID                 string                      `json:"id"`
	BotID              string                      `json:"botId"`
	BotName            string                      `json:"botName,omitempty"`
	TaskID             string                      `json:"taskId,omitempty"`
	TaskAlias          string                      `json:"taskAlias,omitempty"`
	TaskTitle          string                      `json:"taskTitle,omitempty"`
	TaskRequestSeq     int                         `json:"taskRequestSeq,omitempty"`
	RippleID           string                      `json:"rippleId,omitempty"`
	ParentSecretID     string                      `json:"parentSecretId,omitempty"`
	NodeID             string                      `json:"nodeId,omitempty"`
	NodeName           string                      `json:"nodeName,omitempty"`
	Label              string                      `json:"label"`
	Reason             string                      `json:"reason,omitempty"`
	Preset             string                      `json:"preset,omitempty"`
	Mode               string                      `json:"mode,omitempty"`
	Delivery           string                      `json:"delivery"`
	URL                string                      `json:"url,omitempty"`
	Host               string                      `json:"host,omitempty"`
	Placeholder        string                      `json:"placeholder,omitempty"`
	Multiline          bool                        `json:"multiline,omitempty"`
	Fields             []SecretFieldSpec           `json:"fields,omitempty"`
	CanTakeover        bool                        `json:"canTakeover,omitempty"`
	VaultSave          string                      `json:"vaultSave,omitempty"`
	DefaultSaveToVault bool                        `json:"defaultSaveToVault,omitempty"`
	VaultCandidates    []VaultApprovalCandidate    `json:"vaultCandidates,omitempty"`
	ProviderMatches    []secretstore.ProviderMatch `json:"providerMatches,omitempty"`
	TTLSec             int                         `json:"ttlSec,omitempty"`
	TimeoutSec         int                         `json:"timeoutSec,omitempty"`
	WaitingSec         int64                       `json:"waitingSec,omitempty"`
	ExpiresAt          string                      `json:"expiresAt,omitempty"`
	CreatedAt          string                      `json:"createdAt"`
	OriginHost         string                      `json:"originHost,omitempty"`
}
type SecretRequestParams struct {
	TaskID          string             `json:"taskId,omitempty"`
	Label           string             `json:"label"`
	Reason          string             `json:"reason,omitempty"`
	Preset          string             `json:"preset,omitempty"`
	Delivery        string             `json:"delivery,omitempty"`
	NodeID          string             `json:"nodeId,omitempty"`
	URL             string             `json:"url,omitempty"`
	Placeholder     string             `json:"placeholder,omitempty"`
	Multiline       bool               `json:"multiline,omitempty"`
	Fields          []SecretFieldInput `json:"fields,omitempty"`
	TTLSec          int                `json:"ttlSec,omitempty"`
	TimeoutSec      int                `json:"timeoutSec,omitempty"`
	Value           string             `json:"value,omitempty"`
	Values          map[string]string  `json:"values,omitempty"`
	ClientRequestID string             `json:"clientRequestId,omitempty"`
	ParentSecretID  string             `json:"parentSecretId,omitempty"`
	AllowTakeover   *bool              `json:"allowTakeover,omitempty"`
	VaultSave            string                                                      `json:"vaultSave,omitempty"`
	VaultItemID          string                                                      `json:"vaultItemId,omitempty"`
	ForcePrompt          bool                                                        `json:"forcePrompt,omitempty"`
	Async                bool                                                        `json:"async,omitempty"`
	CallerLabel          string                                                      `json:"callerLabel,omitempty"`
	ForceFileOnly        bool                                                        `json:"-"`
	VaultMatchCandidates []vault.StoredRecord                                        `json:"-"`
	AsyncPostProcess     func(context.Context, SecretRequestResult) SecretRequestResult `json:"-"`
}
type SecretVaultOutcome struct {
	Policy  string `json:"policy,omitempty"`
	Toggle  *bool  `json:"toggle,omitempty"`
	Outcome string `json:"outcome"`
	ItemID  string `json:"itemId,omitempty"`
	Title   string `json:"title,omitempty"`
	Error   string `json:"error,omitempty"`
}
type SecretRequestResult struct {
	Status      string              `json:"status"`
	Async       bool                `json:"async,omitempty"`
	SecretID    string              `json:"secretId,omitempty"`
	VaultItemID string              `json:"vaultItemId,omitempty"`
	Vault       *SecretVaultOutcome `json:"vault,omitempty"`
	NodeID      string              `json:"nodeId,omitempty"`
	File        string              `json:"file,omitempty"`
	Files       map[string]string   `json:"files,omitempty"`
	SSHAuthSock string              `json:"sshAuthSock,omitempty"`
	SecretRef   string              `json:"secretRef,omitempty"`
	ExpiresAt   string              `json:"expiresAt,omitempty"`
	Note        string              `json:"note,omitempty"`
}
type SecretRespondParams struct {
	Action                string            `json:"action"`
	Value                 string            `json:"value,omitempty"`
	Values                map[string]string `json:"values,omitempty"`
	Provider              string            `json:"provider,omitempty"`
	ItemID                string            `json:"itemId,omitempty"`
	SaveToVault           *bool             `json:"saveToVault,omitempty"`
	VaultConflictAction   string            `json:"vaultConflictAction,omitempty"`
	VaultConflictTargetID string            `json:"vaultConflictTargetId,omitempty"`
	Note                  string            `json:"note,omitempty"`
	OriginHost            string            `json:"originHost,omitempty"`
}

// VaultDuplicateDetectedError is returned by RespondSecret when saving a
// submitted credential hits a high-confidence duplicate (enrichable or conflict)
// and the caller has not yet selected overwrite / merge_enrich / create_new.
type VaultDuplicateDetectedError struct {
	MatchStatus       string                    `json:"matchStatus"`
	RecommendedAction string                    `json:"recommendedAction"`
	Candidates        []vault.PreWriteCandidate `json:"candidates"`
}

func (e *VaultDuplicateDetectedError) Error() string {
	return "A matching credential already exists in Vault"
}
type pendingSecretEntry struct {
	item                               PendingSecretRequest
	clientRequestID, updateVaultItemID string
	createdAt                          time.Time
	ttl                                time.Duration
	waiters                            []chan SecretRequestResult
}

func newSecretID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "sec_" + hex.EncodeToString(b)
}
func (h *Hub) ensureSecretStore() (*secretstore.Store, error) {
	h.secretStoreMu.Lock()
	defer h.secretStoreMu.Unlock()
	if h.secretStore != nil {
		return h.secretStore, nil
	}
	st, err := secretstore.New(filepath.Join(h.stateDir(), "secrets"))
	if err != nil {
		return nil, err
	}
	h.secretStore = st
	return st, nil
}
func normalizeSecretPreset(raw string, hasURL bool, fields []SecretFieldSpec) string {
	p := strings.ToLower(strings.TrimSpace(raw))
	switch p {
	case SecretPresetWebsiteLogin, SecretPresetTerminal, SecretPresetOTP, SecretPresetAPIToken, SecretPresetPersonalInfo:
		return p
	case "":
		if len(fields) == 1 && strings.EqualFold(fields[0].Kind, "otp") {
			return SecretPresetOTP
		}
		if hasURL {
			return SecretPresetWebsiteLogin
		}
		return SecretPresetTerminal
	default:
		return SecretPresetTerminal
	}
}
func normalizeVaultSavePolicy(raw, preset string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	switch v {
	case "", VaultSavePolicyAuto:
		if preset == SecretPresetOTP {
			return VaultSavePolicyOff, nil
		}
		return VaultSavePolicyDefaultOn, nil
	case VaultSavePolicyDefaultOn, VaultSavePolicyDefaultOff, VaultSavePolicyOff:
		if preset == SecretPresetOTP {
			return VaultSavePolicyOff, nil
		}
		return v, nil
	default:
		return "", fmt.Errorf("invalid vaultSave %q (expected auto, default_on, default_off, or off)", raw)
	}
}
func defaultSecretForFieldKind(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "username", "email", "text":
		return false
	default:
		return true
	}
}
func inferSecretFieldKindByName(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "email":
		return "email"
	case "username", "user", "account", "login", "login_id", "phone", "mobile", "handle", "userid", "user_id":
		return "username"
	case "password", "passwd", "passphrase", "pwd":
		return "password"
	case "otp", "totp":
		return "otp"
	case "token", "api_key", "apikey", "access_token", "refresh_token":
		return "token"
	default:
		return ""
	}
}
func isSecretFieldSensitive(name, kind string, isSecret bool) bool {
	if isSecret {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "password", "otp", "token":
		return true
	}
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "password", "passwd", "passphrase", "pwd", "secret", "token", "otp", "totp", "pin", "cvv", "cvc",
		"api_key", "apikey", "access_token", "refresh_token", "private_key", "privatekey", "client_secret":
		return true
	}
	return false
}
func isAccountSecretFieldSpec(f SecretFieldSpec) bool {
	if isSecretFieldSensitive(f.Name, f.Kind, f.Secret) {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(f.Kind)) {
	case "username", "email":
		return true
	}
	switch strings.ToLower(strings.TrimSpace(f.Name)) {
	case "username", "user", "account", "email", "login", "login_id", "phone", "mobile", "handle", "userid", "user_id":
		return true
	}
	return false
}
func applyDefaultUsernamePrefill(fields []SecretFieldSpec, username string) ([]SecretFieldSpec, bool) {
	username = strings.TrimSpace(username)
	if username == "" || len(fields) == 0 {
		return fields, false
	}
	for i := range fields {
		if !isAccountSecretFieldSpec(fields[i]) {
			continue
		}
		if strings.TrimSpace(fields[i].Value) != "" || strings.TrimSpace(fields[i].DefaultValue) != "" {
			return fields, false
		}
		cloned := append([]SecretFieldSpec(nil), fields...)
		cloned[i].Value = username
		return cloned, true
	}
	return fields, false
}
func requestedAccountUsernameFromFields(fields []SecretFieldSpec) string {
	for _, f := range fields {
		if !isAccountSecretFieldSpec(f) {
			continue
		}
		if v := cmp.Or(strings.TrimSpace(f.Value), strings.TrimSpace(f.DefaultValue)); v != "" {
			return v
		}
	}
	return ""
}
func filterVaultCandidatesByRequestedAccount(cands []vault.StoredRecord, requestedUser string) []vault.StoredRecord {
	wantUser := vault.NormalizeUsername(requestedUser)
	if wantUser == "" || len(cands) == 0 {
		return cands
	}
	filtered := make([]vault.StoredRecord, 0, len(cands))
	for _, c := range cands {
		if c.Kind == vault.KindWebsiteLogin {
			if vault.NormalizeUsername(c.Username) != wantUser {
				continue
			}
		}
		filtered = append(filtered, c)
	}
	return filtered
}
func normalizeSecretFieldKind(raw string, isSecret bool) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "username", "email", "password", "otp", "token", "text":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		if isSecret {
			return "password"
		}
		return "text"
	}
}
func normalizeSecretURL(raw string) (string, string, error) {
	if raw = strings.TrimSpace(raw); raw == "" {
		return "", "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || strings.TrimSpace(u.Hostname()) == "" {
		return "", "", fmt.Errorf("url must be a valid http or https URL")
	}
	return u.String(), strings.ToLower(strings.TrimSpace(u.Hostname())), nil
}
func normalizeSecretFields(inputs []SecretFieldInput) ([]SecretFieldSpec, error) {
	if len(inputs) == 0 {
		return nil, nil
	}
	if len(inputs) > maxSecretFields {
		return nil, fmt.Errorf("at most %d fields are allowed", maxSecretFields)
	}
	seen, out := make(map[string]bool, len(inputs)), make([]SecretFieldSpec, 0, len(inputs))
	for _, in := range inputs {
		name := strings.TrimSpace(in.Name)
		if name == "" {
			return nil, fmt.Errorf("field name is required")
		}
		if seen[name] {
			return nil, fmt.Errorf("duplicate field name %q", name)
		}
		seen[name] = true
		effectiveKind := strings.TrimSpace(in.Kind)
		if effectiveKind == "" {
			inferred := inferSecretFieldKindByName(name)
			switch {
			case in.Secret == nil:
				effectiveKind = inferred
			case !*in.Secret:
				if inferred == "username" || inferred == "email" {
					effectiveKind = inferred
				}
			default:
				if inferred == "password" || inferred == "otp" || inferred == "token" {
					effectiveKind = inferred
				}
			}
		}
		label, isSecret := cmp.Or(strings.TrimSpace(in.Label), name), defaultSecretForFieldKind(effectiveKind)
		if in.Secret != nil {
			isSecret = *in.Secret
		}
		kind := normalizeSecretFieldKind(effectiveKind, isSecret)
		required := true
		if in.Required != nil {
			required = *in.Required
		}
		prefill := ""
		if !isSecretFieldSensitive(name, kind, isSecret) {
			prefill = cmp.Or(strings.TrimSpace(in.Value), strings.TrimSpace(in.DefaultValue))
		}
		out = append(out, SecretFieldSpec{Name: name, Label: label, Kind: kind, Secret: isSecret, Placeholder: strings.TrimSpace(in.Placeholder), Value: prefill, Required: required})
	}
	return out, nil
}
func (h *Hub) resolveSecretNodeTarget(nodeID, taskID string) (string, string, error) {
	target := strings.TrimSpace(nodeID)
	if target == "" && taskID != "" && h.store != nil {
		if tk, ok, err := h.store.GetBotTask(taskID); err == nil && ok {
			if dev := strings.TrimSpace(tk.DeviceID); dev != "" {
				target = dev
			}
		}
	}
	if target == "" {
		return "local", "", nil
	}
	spec := desktop.ParseTarget(target)
	if spec.IsLocalFor(h.HostID()) {
		return "local", "", nil
	}
	lookupID := strings.TrimSpace(spec.NodeID)
	zzSet(lookupID == "" && spec.Kind == desktop.TargetKindHost, &lookupID, strings.TrimSpace(spec.HostID))
	if lookupID == "" {
		return "local", "", nil
	}
	if h.nodes == nil {
		return "", "", fmt.Errorf("remote node %q is not available", lookupID)
	}
	info, ok := h.nodes.ResolveConnected(lookupID)
	if !ok {
		return "", "", fmt.Errorf("remote node %q is offline", lookupID)
	}
	name := cmp.Or(strings.TrimSpace(info.Name), info.ID)
	return info.ID, name, nil
}
func (h *Hub) canOfferSecretTakeover(bot config.BotConfig, taskID, nodeID, preset string, explicit *bool) bool {
	if explicit != nil && !*explicit {
		return false
	}
	isDesktopTask := false
	if taskID != "" && h.store != nil {
		if tk, ok, err := h.store.GetBotTask(taskID); err == nil && ok && tk.Kind == state.TaskKindDesktop {
			isDesktopTask = true
		}
	}
	if explicit == nil && !isDesktopTask {
		switch preset {
		case SecretPresetWebsiteLogin, SecretPresetOTP, SecretPresetTerminal:
		default:
			return false
		}
	}
	if h.desktop == nil {
		return false
	}
	if nodeID != "" && nodeID != "local" {
		_, ok := h.findRemoteDesktopNode(nodeID)
		return ok
	}
	if h.LocalDesktopStatusEngine() != nil || isDesktopTask {
		return true
	}
	return strings.TrimSpace(bot.DesktopTarget) != ""
}
func (h *Hub) listSecretsLocked(botID string) []PendingSecretRequest {
	now := h.now().UTC()
	items := make([]PendingSecretRequest, 0, len(h.secrets))
	for _, entry := range h.secrets {
		if botID != "" && entry.item.BotID != botID {
			continue
		}
		it := entry.item
		createdAt := entry.createdAt
		if createdAt.IsZero() {
			createdAt = parseCreatedAtOrZero(it.CreatedAt)
		}
		if !createdAt.IsZero() {
			it.WaitingSec = max(int64(0), int64(now.Sub(createdAt).Seconds()))
		}
		items = append(items, it)
	}
	if len(items) > 1 {
		sort.Slice(items, func(i, j int) bool {
			if items[i].CreatedAt != items[j].CreatedAt {
				return items[i].CreatedAt < items[j].CreatedAt
			}
			return items[i].ID < items[j].ID
		})
	}
	return items
}
func (h *Hub) ListSecrets(botID string) []PendingSecretRequest {
	h.secretsMu.Lock()
	localItems := h.listSecretsLocked(botID)
	h.secretsMu.Unlock()
	return h.mergeRemoteSecrets(localItems, botID)
}
func (h *Hub) countSecrets() int {
	if !h.hasRemotePendingSecrets() {
		h.secretsMu.Lock()
		n := len(h.secrets)
		h.secretsMu.Unlock()
		return n
	}
	h.secretsMu.Lock()
	localCount := len(h.secrets)
	var localIDs map[string]struct{}
	if localCount > 0 {
		localIDs = make(map[string]struct{}, localCount)
		for _, entry := range h.secrets {
			if id := entry.item.ID; id != "" {
				localIDs[id] = struct{}{}
			}
		}
	}
	h.secretsMu.Unlock()
	now := h.now()
	h.remoteLiveMu.RLock()
	n := h.remoteLiveSecrets.countLocked(localCount, localIDs, now, secretPendingSpec)
	h.remoteLiveMu.RUnlock()
	return n
}
func (h *Hub) SnapshotActiveLocalSecrets() []PendingSecretRequest {
	if h == nil {
		return nil
	}
	h.secretsMu.Lock()
	defer h.secretsMu.Unlock()
	if len(h.secrets) == 0 {
		return nil
	}
	return h.listSecretsLocked("")
}
func (h *Hub) broadcastSecrets(items []PendingSecretRequest) {
	if items == nil {
		items = []PendingSecretRequest{}
	}
	h.notifyLocalLiveEvent(Event{Type: "secret_requests", Payload: SecretRequestsPayload{Items: items}})
	merged := h.mergeRemoteSecrets(items, "")
	h.BroadcastLocalSSE("secret_requests", "", SecretRequestsPayload{Items: merged})
	if h.push != nil {
		h.push.EnqueueEvent("secret_requests", "", SecretRequestsPayload{Items: items})
	}
	h.notifyDrainState()
}
func (h *Hub) hasPendingSecretForTask(taskID string) bool {
	if taskID = strings.TrimSpace(taskID); taskID == "" {
		return false
	}
	h.secretsMu.Lock()
	defer h.secretsMu.Unlock()
	for _, entry := range h.secrets {
		if entry.item.TaskID == taskID {
			return true
		}
	}
	return false
}
func (h *Hub) writeSecretToTarget(ctx context.Context, secretID, botID, nodeID, delivery string, ttl time.Duration, value string, values map[string]string) (SecretRequestResult, error) {
	if delivery == SecretDeliveryRef {
		st, err := h.ensureSecretStore()
		if err != nil {
			return SecretRequestResult{}, err
		}
		ref, exp, err := st.SaveRef(secretID, botID, value, ttl)
		if err != nil {
			return SecretRequestResult{}, err
		}
		h.recordSecretNode(secretID, "local")
		return SecretRequestResult{Status: SecretStatusSaved, SecretID: secretID, NodeID: "local", SecretRef: ref, ExpiresAt: exp.Format(time.RFC3339)}, nil
	}
	if nodeID != "" && nodeID != "local" {
		if h.nodes == nil {
			return SecretRequestResult{}, fmt.Errorf("remote node %q is unavailable", nodeID)
		}
		args := node.SecretWriteArgs{SecretID: secretID, TTLSec: int(secretstore.NormalizeTTL(ttl).Seconds())}
		if len(values) > 0 {
			args.Values = values
		} else {
			args.Value = value
		}
		rpcCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		rpcRes, _, err := h.nodes.Call(rpcCtx, nodeID, "secret_write", args, 15*time.Second)
		if err != nil {
			return SecretRequestResult{}, fmt.Errorf("write secret on node %s: %w", nodeID, err)
		}
		if !rpcRes.OK {
			return SecretRequestResult{}, fmt.Errorf("write secret on node %s: %s", nodeID, rpcRes.Error)
		}
		var out node.SecretWriteResult
		if err := json.Unmarshal([]byte(rpcRes.Output), &out); err != nil {
			return SecretRequestResult{}, fmt.Errorf("parse node secret_write result: %w", err)
		}
		h.recordSecretNode(secretID, nodeID)
		return SecretRequestResult{Status: SecretStatusSaved, SecretID: secretID, NodeID: nodeID, File: out.File, Files: out.Files, ExpiresAt: out.ExpiresAt}, nil
	}
	st, err := h.ensureSecretStore()
	if err != nil {
		return SecretRequestResult{}, err
	}
	if len(values) > 0 {
		files, exp, err := st.WriteFiles(secretID, values, ttl)
		if err != nil {
			return SecretRequestResult{}, err
		}
		h.recordSecretNode(secretID, "local")
		return SecretRequestResult{Status: SecretStatusSaved, SecretID: secretID, NodeID: "local", Files: files, ExpiresAt: exp.Format(time.RFC3339)}, nil
	}
	path, exp, err := st.WriteFile(secretID, value, ttl)
	if err != nil {
		return SecretRequestResult{}, err
	}
	h.recordSecretNode(secretID, "local")
	return SecretRequestResult{Status: SecretStatusSaved, SecretID: secretID, NodeID: "local", File: path, ExpiresAt: exp.Format(time.RFC3339)}, nil
}
func isVaultItemID(s string) bool {
	if len(s) < 5 || !strings.HasPrefix(s, "vlt_") {
		return false
	}
	for i := 4; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}
func (h *Hub) recordSecretNode(secretID, nodeID string) {
	h.secretsMu.Lock()
	if h.secretNodes == nil {
		h.secretNodes = make(map[string]string)
	}
	h.secretNodes[secretID] = nodeID
	h.secretsMu.Unlock()
}
func (h *Hub) recordSecretTask(secretID, taskID string) {
	secretID, taskID = strings.TrimSpace(secretID), strings.TrimSpace(taskID)
	if secretID == "" || taskID == "" {
		return
	}
	h.secretsMu.Lock()
	if h.taskSecrets == nil {
		h.taskSecrets = make(map[string]map[string]struct{})
	}
	if h.secretTasks == nil {
		h.secretTasks = make(map[string]string)
	}
	set := h.taskSecrets[taskID]
	if set == nil {
		set = make(map[string]struct{})
		h.taskSecrets[taskID] = set
	}
	set[secretID] = struct{}{}
	h.secretTasks[secretID] = taskID
	h.secretsMu.Unlock()
}
func secretDedupeKey(botID, taskID, preset, normURL string) string {
	return botID + "\x00" + taskID + "\x00" + preset + "\x00" + normURL
}
func (h *Hub) pruneRecentSecretReqsLocked(now time.Time) {
	if len(h.recentSecretReqs) == 0 {
		return
	}
	cutoff := now.Add(-secretDedupeWindow)
	for k, ts := range h.recentSecretReqs {
		if ts.Before(cutoff) {
			delete(h.recentSecretReqs, k)
		}
	}
}
func appendSecretNote(existing, extra string) string {
	existing, extra = strings.TrimSpace(existing), strings.TrimSpace(extra)
	if existing == "" {
		return extra
	}
	if extra == "" || strings.Contains(existing, extra) {
		return existing
	}
	return existing + "; " + extra
}
func (h *Hub) RequestSecret(ctx context.Context, botID string, params SecretRequestParams) (SecretRequestResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	botID = strings.TrimSpace(botID)
	var botCfg config.BotConfig
	if botID == ExternalAgentVirtualBotID {
		callerName := cmp.Or(strings.TrimSpace(params.CallerLabel), "External Agent")
		botCfg = config.BotConfig{ID: ExternalAgentVirtualBotID, Name: callerName}
	} else {
		h.lanesMu.RLock()
		lane, ok := h.lanes[botID]
		if ok && lane != nil {
			botCfg = lane.bot
		}
		h.lanesMu.RUnlock()
		if !ok {
			return SecretRequestResult{}, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
		}
	}
	taskID := strings.TrimSpace(params.TaskID)
	fields, err := normalizeSecretFields(params.Fields)
	if err != nil {
		return SecretRequestResult{}, err
	}
	normURL, host, err := normalizeSecretURL(params.URL)
	if err != nil {
		return SecretRequestResult{}, err
	}
	ttl, delivery := secretstore.NormalizeTTL(time.Duration(params.TTLSec)*time.Second), strings.TrimSpace(params.Delivery)
	if delivery = cmp.Or(delivery, SecretDeliveryFile); delivery != SecretDeliveryFile && delivery != SecretDeliveryRef {
		return SecretRequestResult{}, fmt.Errorf("invalid delivery %q (expected file or secretRef)", delivery)
	}
	if params.ForceFileOnly || len(fields) > 0 || params.Value != "" || len(params.Values) > 0 {
		delivery = SecretDeliveryFile
	}
	nodeID, nodeName, err := h.resolveSecretNodeTarget(params.NodeID, taskID)
	if err != nil {
		return SecretRequestResult{}, err
	}
	if params.Value != "" || len(params.Values) > 0 {
		secID := newSecretID()
		res, wErr := h.writeSecretToTarget(ctx, secID, botID, nodeID, SecretDeliveryFile, ttl, params.Value, params.Values)
		if wErr != nil {
			return SecretRequestResult{}, wErr
		}
		h.recordSecretTask(secID, taskID)
		toggle := false
		res.Vault = &SecretVaultOutcome{Policy: VaultSavePolicyOff, Toggle: &toggle, Outcome: VaultOutcomeNotSaved}
		return res, nil
	}
	label := strings.TrimSpace(params.Label)
	if label == "" {
		return SecretRequestResult{}, fmt.Errorf("label is required")
	}
	preset := normalizeSecretPreset(params.Preset, normURL != "", fields)
	vaultSave, err := normalizeVaultSavePolicy(params.VaultSave, preset)
	if err != nil {
		return SecretRequestResult{}, err
	}
	var vaultMatches []secretstore.ProviderMatch
	var vaultCandidates []VaultApprovalCandidate
	var updateVaultItemID, vaultPrefillUser string
	mode := SecretModeCollect
	explicitVaultID := strings.TrimSpace(params.VaultItemID)
	labelIsVaultID := false
	if explicitVaultID == "" && isVaultItemID(label) {
		explicitVaultID = label
		labelIsVaultID = true
	}
	if svc, vErr := h.EnsureVault(); vErr == nil {
		var cands []vault.StoredRecord
		var lErr error
		if len(params.VaultMatchCandidates) > 0 && !params.ForcePrompt {
			cands = params.VaultMatchCandidates
		} else {
			vaultQuery, vaultKind := explicitVaultID, ""
			if vaultQuery == "" {
				if normURL != "" {
					vaultQuery, vaultKind = normURL, vault.KindWebsiteLogin
				} else if preset == SecretPresetAPIToken {
					vaultQuery, vaultKind = label, vault.SubkindAPIEnv
				} else if preset == SecretPresetPersonalInfo {
					vaultQuery, vaultKind = label, vault.KindPersonalInfo
				} else if preset != SecretPresetOTP {
					vaultQuery = label
				}
			}
			callerBot := botID
			zzSet(callerBot == ExternalAgentVirtualBotID, &callerBot, "")
			if vaultQuery != "" {
				cands, lErr = svc.LoadItemForExecution(vaultQuery, vaultKind, nodeID, callerBot)
				if lErr == nil && explicitVaultID == "" && len(cands) > 0 {
					if requestedUser := requestedAccountUsernameFromFields(fields); requestedUser != "" {
						cands = filterVaultCandidatesByRequestedAccount(cands, requestedUser)
					}
				}
			}
		}
		if lErr == nil && len(cands) > 0 {
			if len(cands) == 1 && !params.ForcePrompt && cands[0].AutoApprove && !h.wasVaultItemRecentlyServed(botID, taskID, cands[0].ID) {
				if sec, dErr := svc.DecryptRecord(cands[0]); dErr == nil {
					if single, multi, mErr := h.mapVaultRecordToFields(cands[0], sec, fields); mErr == nil {
						secID := newSecretID()
						effectiveDelivery := delivery
						if len(multi) > 0 {
							effectiveDelivery = SecretDeliveryFile
						}
						if autoRes, wErr := h.writeSecretToTarget(ctx, secID, botID, nodeID, effectiveDelivery, ttl, single, multi); wErr == nil {
							h.recordSecretTask(secID, taskID)
							autoRes.VaultItemID = cands[0].ID
							autoRes.Vault = &SecretVaultOutcome{Policy: vaultSave, Outcome: VaultOutcomeReused, ItemID: cands[0].ID, Title: cands[0].Title}
							h.markVaultItemServed(botID, taskID, cands[0].ID)
							actorKind, actorID := "bot", botCfg.ID
							if botID == ExternalAgentVirtualBotID {
								actorKind, actorID = "external_agent", botCfg.Name
							}
							svc.RecordUsage(cands[0], actorKind, actorID, "", "auto_secret")
							h.BroadcastVaultUpdated()
							taskAlias, taskTitle, rippleID := h.lookupTaskAttribution(taskID)
							recTitle := strings.TrimSpace(cands[0].Title)
							displayTitle := cmp.Or(recTitle, label)
							resolvedLabel := "Auto-reused Vault · " + displayTitle
							if displayTitle == "" {
								resolvedLabel = "Auto-reused Vault"
							}
							h.appendSecretReceiptWithMeta(PendingSecretRequest{ID: secID, BotID: botCfg.ID, BotName: botCfg.Name, TaskID: taskID, TaskAlias: taskAlias, TaskTitle: taskTitle, RippleID: rippleID, NodeID: nodeID, NodeName: nodeName, Label: displayTitle, Preset: preset}, SecretStatusSaved, resolvedLabel, CardCodeVaultAutoReused, recTitle, &autoRes)
							return autoRes, nil
						}
					}
				}
			}
			if !params.ForcePrompt || explicitVaultID != "" {
				for _, c := range cands {
					if u := strings.TrimSpace(c.Username); u != "" {
						vaultPrefillUser = u
						break
					}
				}
				if normURL == "" {
					if rawCandURL := strings.TrimSpace(cands[0].URL); rawCandURL != "" {
						if u, uHost, uErr := normalizeSecretURL(rawCandURL); uErr == nil {
							normURL = u
							host = cmp.Or(host, uHost)
						} else {
							normURL = rawCandURL
						}
					}
				}
				if host == "" {
					host = vaultRecordHost(cands[0])
				}
			}
			if labelIsVaultID && len(cands) == 1 && strings.TrimSpace(cands[0].Title) != "" {
				label = strings.TrimSpace(cands[0].Title)
			}
			if params.ForcePrompt {
				mode = SecretModeCollect
				if len(cands) == 1 && explicitVaultID != "" {
					updateVaultItemID = cands[0].ID
				}
			} else {
				mode = SecretModeVaultApprove
				vaultSave = VaultSavePolicyOff
				for _, c := range cands {
					vaultCandidates = append(vaultCandidates, vaultRecordToApprovalCandidate(c))
					vaultMatches = append(vaultMatches, secretstore.ProviderMatch{Provider: "vault", ItemID: c.ID, Title: c.Title, Username: c.Username, Vault: "Vault"})
				}
			}
		} else if explicitVaultID != "" {
			return SecretRequestResult{}, fmt.Errorf("vault item %q was not found on this host (Vault is host-local; it may exist on another Mesh host or have been deleted): %w", explicitVaultID, vault.ErrItemNotFound)
		}
	} else if explicitVaultID != "" {
		return SecretRequestResult{}, fmt.Errorf("vault item %q could not be loaded on this host: %w", explicitVaultID, vErr)
	}
	if mode != SecretModeVaultApprove && preset == SecretPresetWebsiteLogin && len(fields) == 0 {
		fields = []SecretFieldSpec{
			{Name: "username", Label: "Username", Kind: "username", Secret: false, Required: true},
			{Name: "password", Label: "Password", Kind: "password", Secret: true, Required: true},
		}
		delivery = SecretDeliveryFile
	}
	if vaultPrefillUser != "" && len(fields) > 0 {
		fields, _ = applyDefaultUsernamePrefill(fields, vaultPrefillUser)
	}
	useAsync := params.Async && botID != ExternalAgentVirtualBotID
	timeoutSec := 0
	if !useAsync && params.TimeoutSec > 0 {
		timeoutSec = min(max(params.TimeoutSec, minSecretTimeoutSec), maxSecretTimeoutSec)
	}
	clientReqID := strings.TrimSpace(params.ClientRequestID)
	parentSecretID := strings.TrimSpace(params.ParentSecretID)
	dedupeWarning := ""
	nowTime := secretNowFunc().UTC()
	if h.nowFunc.Load() != nil {
		nowTime = h.now().UTC()
	}
	if clientReqID != "" {
		h.secretsMu.Lock()
		for _, existing := range h.secrets {
			if existing.item.BotID == botID && existing.item.TaskID == taskID && existing.clientRequestID == clientReqID {
				if useAsync {
					res := SecretRequestResult{Status: SecretStatusPending, Async: true, SecretID: existing.item.ID, NodeID: existing.item.NodeID, Note: asyncSecretPendingNote(existing.item.ID, existing.item.Label, taskID != "", "deduped identical pending request")}
					h.secretsMu.Unlock()
					if taskID == "" {
						h.MarkBotUserOutbound(botCfg.ID)
					}
					return res, nil
				}
				waitCh := make(chan SecretRequestResult, 1)
				existing.waiters = append(existing.waiters, waitCh)
				h.secretsMu.Unlock()
				select {
				case res := <-waitCh:
					return res, nil
				case <-ctx.Done():
					if errors.Is(ctx.Err(), context.DeadlineExceeded) {
						return SecretRequestResult{Status: SecretStatusTimedOut}, ctx.Err()
					}
					return SecretRequestResult{Status: SecretStatusCancelled}, ctx.Err()
				}
			}
		}
		h.secretsMu.Unlock()
	} else if parentSecretID == "" {
		key := secretDedupeKey(botID, taskID, preset, normURL)
		h.secretsMu.Lock()
		h.pruneRecentSecretReqsLocked(nowTime)
		for _, existing := range h.secrets {
			if existing.item.ParentSecretID == "" &&
				existing.item.BotID == botID &&
				existing.item.TaskID == taskID &&
				existing.item.Preset == preset &&
				existing.item.URL == normURL &&
				nowTime.Sub(existing.createdAt) <= secretDedupeWindow {
				if useAsync {
					res := SecretRequestResult{Status: SecretStatusPending, Async: true, SecretID: existing.item.ID, NodeID: existing.item.NodeID, Note: asyncSecretPendingNote(existing.item.ID, existing.item.Label, taskID != "", "deduped identical pending request; pass clientRequestId or parentSecretId for distinct steps")}
					h.secretsMu.Unlock()
					if taskID == "" {
						h.MarkBotUserOutbound(botCfg.ID)
					}
					return res, nil
				}
				waitCh := make(chan SecretRequestResult, 1)
				existing.waiters = append(existing.waiters, waitCh)
				h.secretsMu.Unlock()
				select {
				case res := <-waitCh:
					res.Note = appendSecretNote(res.Note, "deduped identical pending request; pass clientRequestId or parentSecretId for distinct steps")
					return res, nil
				case <-ctx.Done():
					if errors.Is(ctx.Err(), context.DeadlineExceeded) {
						return SecretRequestResult{Status: SecretStatusTimedOut}, ctx.Err()
					}
					return SecretRequestResult{Status: SecretStatusCancelled}, ctx.Err()
				}
			}
		}
		if lastAt, seen := h.recentSecretReqs[key]; seen && nowTime.Sub(lastAt) <= secretDedupeWindow {
			dedupeWarning = "recent identical secret request without clientRequestId; pass clientRequestId or parentSecretId for distinct multi-step flows"
		}
		if h.recentSecretReqs == nil {
			h.recentSecretReqs = make(map[string]time.Time)
		}
		h.recentSecretReqs[key] = nowTime
		h.secretsMu.Unlock()
	}
	taskAlias, taskTitle, rippleID := h.lookupTaskAttribution(taskID)
	taskReqSeq := h.nextTaskInteractionSeq(taskID)
	id, now, canTakeover := newSecretID(), nowTime, h.canOfferSecretTakeover(botCfg, taskID, nodeID, preset, params.AllowTakeover)
	expiresAt := ""
	if timeoutSec > 0 {
		expiresAt = now.Add(time.Duration(timeoutSec) * time.Second).Format(time.RFC3339)
	}
	item := PendingSecretRequest{ID: id, BotID: botCfg.ID, BotName: botCfg.Name, TaskID: taskID, TaskAlias: taskAlias, TaskTitle: taskTitle, TaskRequestSeq: taskReqSeq, RippleID: rippleID, ParentSecretID: parentSecretID, NodeID: nodeID, NodeName: nodeName, Label: label, Reason: strings.TrimSpace(params.Reason), Preset: preset, Mode: mode, Delivery: delivery, URL: normURL, Host: host, Placeholder: strings.TrimSpace(params.Placeholder), Multiline: params.Multiline && len(fields) == 0, Fields: fields, CanTakeover: canTakeover, VaultSave: vaultSave, DefaultSaveToVault: vaultSave == VaultSavePolicyDefaultOn, VaultCandidates: vaultCandidates, ProviderMatches: vaultMatches, TTLSec: int(ttl.Seconds()), TimeoutSec: timeoutSec, ExpiresAt: expiresAt, CreatedAt: now.Format(time.RFC3339Nano), OriginHost: strings.TrimSpace(h.HostID())}
	if taskID == "" {
		h.MarkBotUserOutbound(botCfg.ID)
	}
	waitCh := make(chan SecretRequestResult, 1)
	entry := &pendingSecretEntry{item: item, clientRequestID: clientReqID, updateVaultItemID: updateVaultItemID, createdAt: now, ttl: ttl, waiters: []chan SecretRequestResult{waitCh}}
	if useAsync {
		h.secretsMu.Lock()
		h.secrets[id] = entry
		items := h.listSecretsLocked("")
		h.secretsMu.Unlock()
		if taskID != "" {
			evPayload := map[string]any{"secretId": id, "label": label, "preset": preset, "nodeId": nodeID, "status": "pending", "taskRequestSeq": taskReqSeq}
			if parentSecretID != "" {
				evPayload["parentSecretId"] = parentSecretID
			}
			if taskAlias != "" {
				evPayload["taskAlias"] = taskAlias
			}
			if taskTitle != "" {
				evPayload["taskTitle"] = taskTitle
			}
			if rippleID != "" {
				evPayload["rippleId"] = rippleID
			}
			h.setTaskWaitingState(taskID, botCfg.ID, state.TaskStatusWaitingSecret, state.TaskEventSecret, evPayload)
		}
		h.clearComposerPredictionIfActive(botCfg.ID)
		h.broadcastSecrets(items)
		if preset == SecretPresetWebsiteLogin && normURL != "" {
			go h.populateSecretProviderMatches(id, normURL)
		}
		if taskID != "" {
			if run := h.lookupTaskRun(taskID); run != nil && !run.isCancelled() && !run.isFinishing() {
				run.setPendingSecret(newTaskSecretHandle(id, item, waitCh, params.AsyncPostProcess))
				return SecretRequestResult{Status: SecretStatusPending, Async: true, SecretID: id, NodeID: nodeID, Note: asyncSecretPendingNote(id, label, true, dedupeWarning)}, nil
			}
			watched := func() {
				baseCtx := h.bgCtx
				if baseCtx == nil {
					baseCtx = context.Background()
				}
				defer h.restoreTaskRunningState(taskID, botCfg.ID, state.TaskStatusWaitingSecret)
				select {
				case res, ok := <-waitCh:
					if !ok || res.Status == SecretStatusCancelled || res.Status == SecretStatusTimedOut {
						return
					}
					if params.AsyncPostProcess != nil {
						res = params.AsyncPostProcess(baseCtx, res)
					}
					prompt := buildMainBotSecretResumePrompt(item, res)
					skipWarm := res.File != "" || len(res.Files) > 0
					if _, err := h.SendToTaskWithOptions(baseCtx, taskID, prompt, TaskSendOptions{Source: "system:secret"}); err != nil {
						_, _ = h.Send(baseCtx, botCfg.ID, prompt, SendOptions{Source: "system:secret", SkipWarmRoute: skipWarm})
					}
				case <-baseCtx.Done():
					h.cancelPendingSecretOnContext(id)
				}
			}
			if !h.GoBackground(watched) {
				h.cancelPendingSecretOnContext(id)
				h.restoreTaskRunningState(taskID, botCfg.ID, state.TaskStatusWaitingSecret)
				return SecretRequestResult{Status: SecretStatusCancelled, SecretID: id}, context.Canceled
			}
			return SecretRequestResult{Status: SecretStatusPending, Async: true, SecretID: id, NodeID: nodeID, Note: asyncSecretPendingNote(id, label, true, dedupeWarning)}, nil
		}
		watched := func() {
			baseCtx := h.bgCtx
			if baseCtx == nil {
				baseCtx = context.Background()
			}
			select {
			case res, ok := <-waitCh:
				if !ok || res.Status == SecretStatusCancelled || res.Status == SecretStatusTimedOut {
					return
				}
				if params.AsyncPostProcess != nil {
					res = params.AsyncPostProcess(baseCtx, res)
				}
				prompt := buildMainBotSecretResumePrompt(item, res)
				skipWarm := res.File != "" || len(res.Files) > 0
				_, _ = h.Send(baseCtx, botCfg.ID, prompt, SendOptions{Source: "system:secret", SkipWarmRoute: skipWarm})
			case <-baseCtx.Done():
				h.cancelPendingSecretOnContext(id)
			}
		}
		if !h.GoBackground(watched) {
			h.cancelPendingSecretOnContext(id)
			return SecretRequestResult{Status: SecretStatusCancelled, SecretID: id}, context.Canceled
		}
		return SecretRequestResult{Status: SecretStatusPending, Async: true, SecretID: id, NodeID: nodeID, Note: asyncSecretPendingNote(id, label, false, dedupeWarning)}, nil
	}
	resumeTurnTimeout := harness.PauseTurnTimeout(ctx)
	defer resumeTurnTimeout()
	resumeWaitTimeout := h.PauseTurnTimeoutForTakeover(taskID, botCfg.ID)
	defer resumeWaitTimeout()
	h.secretsMu.Lock()
	h.secrets[id] = entry
	items := h.listSecretsLocked("")
	h.secretsMu.Unlock()
	if taskID != "" {
		evPayload := map[string]any{"secretId": id, "label": label, "preset": preset, "nodeId": nodeID, "status": "pending"}
		if parentSecretID != "" {
			evPayload["parentSecretId"] = parentSecretID
		}
		if taskAlias != "" {
			evPayload["taskAlias"] = taskAlias
		}
		if taskTitle != "" {
			evPayload["taskTitle"] = taskTitle
		}
		if rippleID != "" {
			evPayload["rippleId"] = rippleID
		}
		h.setTaskWaitingState(taskID, botCfg.ID, state.TaskStatusWaitingSecret, state.TaskEventSecret, evPayload)
	}
	h.clearComposerPredictionIfActive(botCfg.ID)
	h.broadcastSecrets(items)
	if preset == SecretPresetWebsiteLogin && normURL != "" {
		go h.populateSecretProviderMatches(id, normURL)
	}
	defer func() {
		h.secretsMu.Lock()
		if _, existed := h.secrets[id]; existed {
			delete(h.secrets, id)
			rem := h.listSecretsLocked("")
			h.secretsMu.Unlock()
			h.broadcastSecrets(rem)
		} else {
			h.secretsMu.Unlock()
		}
		if taskID != "" {
			h.restoreTaskRunningState(taskID, botCfg.ID, state.TaskStatusWaitingSecret)
		}
	}()
	var timerCh <-chan time.Time
	if timeoutSec > 0 {
		timer := time.NewTimer(time.Duration(timeoutSec) * time.Second)
		defer timer.Stop()
		timerCh = timer.C
	}
	select {
	case res := <-waitCh:
		if dedupeWarning != "" {
			res.Note = appendSecretNote(res.Note, dedupeWarning)
		}
		return res, nil
	case <-timerCh:
		if h.expirePendingSecret(id) {
			h.appendSecretReceipt(item, SecretStatusTimedOut)
		}
		return SecretRequestResult{Status: SecretStatusTimedOut, SecretID: id}, nil
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			if h.expirePendingSecret(id) {
				h.appendSecretReceipt(item, SecretStatusTimedOut)
			}
			return SecretRequestResult{Status: SecretStatusTimedOut, SecretID: id}, ctx.Err()
		}
		if h.cancelPendingSecretOnContext(id) {
			h.appendSecretReceipt(item, SecretStatusCancelled)
		}
		return SecretRequestResult{Status: SecretStatusCancelled, SecretID: id}, ctx.Err()
	}
}
func (h *Hub) populateSecretProviderMatches(id, rawURL string) {
	ctx, cancel := context.WithTimeout(h.bgCtx, 4*time.Second)
	defer cancel()
	matches := secretstore.FindOnePasswordMatches(ctx, rawURL)
	if len(matches) == 0 {
		return
	}
	h.secretsMu.Lock()
	entry, ok := h.secrets[id]
	if !ok {
		h.secretsMu.Unlock()
		return
	}
	entry.item.ProviderMatches = append(append([]secretstore.ProviderMatch(nil), entry.item.ProviderMatches...), matches...)
	for _, m := range matches {
		if updated, ok := applyDefaultUsernamePrefill(entry.item.Fields, m.Username); ok {
			entry.item.Fields = updated
			break
		}
	}
	items := h.listSecretsLocked("")
	h.secretsMu.Unlock()
	h.broadcastSecrets(items)
}
func (h *Hub) expirePendingSecret(id string) bool {
	h.secretsMu.Lock()
	entry, ok := h.secrets[id]
	if !ok {
		h.secretsMu.Unlock()
		return false
	}
	delete(h.secrets, id)
	items := h.listSecretsLocked("")
	h.secretsMu.Unlock()
	deliverSecretResult(entry, SecretRequestResult{Status: SecretStatusTimedOut, SecretID: id})
	h.broadcastSecrets(items)
	return true
}
func (h *Hub) cancelPendingSecretOnContext(id string) bool {
	h.secretsMu.Lock()
	entry, ok := h.secrets[id]
	if !ok {
		h.secretsMu.Unlock()
		return false
	}
	delete(h.secrets, id)
	items := h.listSecretsLocked("")
	h.secretsMu.Unlock()
	deliverSecretResult(entry, SecretRequestResult{Status: SecretStatusCancelled, SecretID: id})
	h.broadcastSecrets(items)
	return true
}
func deliverSecretResult(entry *pendingSecretEntry, res SecretRequestResult) {
	if entry == nil {
		return
	}
	for _, ch := range entry.waiters {
		select {
		case ch <- res:
		default:
		}
	}
}
func (h *Hub) RespondSecret(ctx context.Context, id string, params SecretRespondParams) ([]PendingSecretRequest, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if id = strings.TrimSpace(id); id == "" {
		return nil, ErrSecretNotFound
	}
	action := strings.ToLower(strings.TrimSpace(params.Action))
	action = cmp.Or(action, "submit")
	h.secretsMu.Lock()
	entry, ok := h.secrets[id]
	if !ok {
		h.secretsMu.Unlock()
		return nil, ErrSecretNotFound
	}
	item, ttl, updateVaultID := entry.item, entry.ttl, entry.updateVaultItemID
	h.secretsMu.Unlock()
	var res SecretRequestResult
	var status, resolvedLabel, cardCode, resultSummary string
	var err error
	switch action {
	case "decline":
		status, res = SecretStatusDeclined, SecretRequestResult{Status: SecretStatusDeclined, SecretID: id, NodeID: item.NodeID, Note: strings.TrimSpace(params.Note)}
	case "takeover":
		status, res = SecretStatusTakeoverRequested, SecretRequestResult{Status: SecretStatusTakeoverRequested, SecretID: id, NodeID: item.NodeID, Note: strings.TrimSpace(params.Note)}
	case "provider":
		if prov := strings.ToLower(strings.TrimSpace(params.Provider)); prov == "vault" {
			svc, vErr := h.EnsureVault()
			if vErr != nil {
				return nil, vErr
			}
			rec, found, gErr := h.store.GetVaultRecord(strings.TrimSpace(params.ItemID), false)
			if gErr != nil {
				return nil, gErr
			}
			if !found {
				return nil, vault.ErrItemNotFound
			}
			sec, dErr := svc.DecryptRecord(rec)
			if dErr != nil {
				return nil, dErr
			}
			single, multi, mErr := h.mapVaultRecordToFields(rec, sec, item.Fields)
			if mErr != nil && item.Mode == SecretModeVaultApprove && len(item.Fields) > 0 {
				single, multi, mErr = h.mapVaultRecordToFields(rec, sec, nil)
			}
			if mErr != nil {
				return nil, mErr
			}
			if item.Mode == SecretModeVaultApprove && rec.Kind == vault.KindWebsiteLogin && len(item.Fields) > 0 {
				if _, fullMulti, fErr := h.mapVaultRecordToFields(rec, sec, nil); fErr == nil && len(fullMulti) > 0 {
					if multi == nil {
						multi = make(map[string]string, len(fullMulti))
					}
					for k, v := range fullMulti {
						if _, exists := multi[k]; !exists {
							multi[k] = v
						}
					}
					single = ""
				}
			}
			effectiveDelivery := item.Delivery
			if len(multi) > 0 {
				effectiveDelivery = SecretDeliveryFile
			}
			if res, err = h.writeSecretToTarget(ctx, id, item.BotID, item.NodeID, effectiveDelivery, ttl, single, multi); err != nil {
				return nil, err
			}
			h.recordSecretTask(id, item.TaskID)
			res.VaultItemID = rec.ID
			res.Vault = &SecretVaultOutcome{Policy: item.VaultSave, Outcome: VaultOutcomeReused, ItemID: rec.ID, Title: rec.Title}
			h.markVaultItemServed(item.BotID, item.TaskID, rec.ID)
			actorKind, actorID := "bot", item.BotID
			if item.BotID == ExternalAgentVirtualBotID {
				actorKind, actorID = "external_agent", item.BotName
			}
			recCopy := rec
			h.GoBackground(func() {
				svc.RecordUsage(recCopy, actorKind, actorID, "", "approved_secret")
				h.BroadcastVaultUpdated()
			})
			cardCode, resultSummary = CardCodeVaultApproved, strings.TrimSpace(rec.Title)
			status, resolvedLabel = SecretStatusSaved, "Vault · "+rec.Title
		} else if prov == "onepassword" {
			mappings := make([]secretstore.FieldMapping, 0, len(item.Fields))
			for _, f := range item.Fields {
				mappings = append(mappings, secretstore.FieldMapping{Name: f.Name, Kind: f.Kind, Secret: f.Secret})
			}
			loaded, pErr := secretstore.ReadOnePasswordItem(ctx, params.ItemID, mappings)
			if pErr != nil {
				return nil, pErr
			}
			if len(item.Fields) > 0 {
				res, err = h.writeSecretToTarget(ctx, id, item.BotID, item.NodeID, item.Delivery, ttl, "", loaded)
			} else {
				res, err = h.writeSecretToTarget(ctx, id, item.BotID, item.NodeID, item.Delivery, ttl, loaded[""], nil)
			}
			if err != nil {
				return nil, err
			}
			h.recordSecretTask(id, item.TaskID)
			toggle := false
			res.Vault = &SecretVaultOutcome{Policy: item.VaultSave, Toggle: &toggle, Outcome: VaultOutcomeNotSaved}
			status = SecretStatusSaved
		} else {
			return nil, fmt.Errorf("unsupported secret provider %q", params.Provider)
		}
	case "submit":
		var submitVals map[string]string
		saveParams := params
		if len(item.Fields) > 0 {
			submitVals = make(map[string]string, len(item.Fields))
			for _, f := range item.Fields {
				v, present := params.Values[f.Name]
				if !present && !isSecretFieldSensitive(f.Name, f.Kind, f.Secret) {
					v = cmp.Or(strings.TrimSpace(f.Value), strings.TrimSpace(f.DefaultValue))
				}
				if f.Required && strings.TrimSpace(v) == "" {
					return nil, fmt.Errorf("field %q is required", f.Label)
				}
				submitVals[f.Name] = v
			}
			saveParams.Values = submitVals
		} else if strings.TrimSpace(params.Value) == "" {
			return nil, fmt.Errorf("secret value is required")
		}

		policy := item.VaultSave
		if policy == "" {
			if item.DefaultSaveToVault {
				policy = VaultSavePolicyDefaultOn
			} else {
				policy = VaultSavePolicyOff
			}
		}
		shouldSave := false
		if policy != VaultSavePolicyOff {
			shouldSave = policy == VaultSavePolicyDefaultOn
			if params.SaveToVault != nil {
				shouldSave = *params.SaveToVault
			}
		} else if item.Mode == SecretModeVaultApprove && params.SaveToVault != nil && *params.SaveToVault {
			shouldSave = true
		}

		conflictAction, cActErr := NormalizeVaultConflictAction(params.VaultConflictAction)
		if cActErr != nil {
			return nil, cActErr
		}

		var reusedExisting *vault.ItemSummary
		effectiveUpdateVaultID := strings.TrimSpace(updateVaultID)
		if shouldSave {
			if upsertIn, canSave, _ := h.buildUpsertInputFromSubmittedSecret(item, saveParams, ""); canSave {
				if effectiveUpdateVaultID != "" {
					effectiveUpdateVaultID = h.resolveCompatibleUpdateVaultItemID(effectiveUpdateVaultID, upsertIn)
				}
				if effectiveUpdateVaultID == "" && conflictAction == "" {
					if svc, vErr := h.EnsureVault(); vErr == nil {
						if checkRes, cErr := svc.CheckDuplicateBeforeWrite(upsertIn, false); cErr == nil && checkRes.HasDuplicate && len(checkRes.Candidates) > 0 {
							if checkRes.MatchStatus == vault.MatchStatusIdentical {
								exCopy := checkRes.Candidates[0].Existing
								reusedExisting = &exCopy
							} else {
								return nil, &VaultDuplicateDetectedError{
									MatchStatus:       checkRes.MatchStatus,
									RecommendedAction: checkRes.RecommendedAction,
									Candidates:        checkRes.Candidates,
								}
							}
						}
					}
				}
			}
		}

		if len(item.Fields) > 0 {
			res, err = h.writeSecretToTarget(ctx, id, item.BotID, item.NodeID, item.Delivery, ttl, "", submitVals)
		} else {
			res, err = h.writeSecretToTarget(ctx, id, item.BotID, item.NodeID, item.Delivery, ttl, params.Value, nil)
		}
		if err != nil {
			return nil, err
		}
		h.recordSecretTask(id, item.TaskID)
		if shouldSave {
			if reusedExisting != nil {
				res.VaultItemID = reusedExisting.ID
				res.Vault = &SecretVaultOutcome{Policy: policy, Toggle: &shouldSave, Outcome: VaultOutcomeReused, ItemID: reusedExisting.ID, Title: reusedExisting.Title}
				h.markVaultItemServed(item.BotID, item.TaskID, reusedExisting.ID)
				if reusedExisting.Title != "" {
					resolvedLabel = "Vault · " + reusedExisting.Title
				} else {
					resolvedLabel = "Vault"
				}
				reusedID := reusedExisting.ID
				actorKind, actorID := "bot", item.BotID
				if item.BotID == ExternalAgentVirtualBotID {
					actorKind, actorID = "external_agent", item.BotName
				}
				h.GoBackground(func() {
					if svc, vErr := h.EnsureVault(); vErr == nil {
						if rec, found, gErr := h.store.GetVaultRecord(reusedID, false); gErr == nil && found {
							svc.RecordUsage(rec, actorKind, actorID, "", "reused_secret")
							h.BroadcastVaultUpdated()
						}
					}
				})
			} else {
				vID, vTitle, vOutcome, vErr := h.saveSubmittedSecretToVaultWithAction(item, saveParams, effectiveUpdateVaultID, conflictAction, strings.TrimSpace(params.VaultConflictTargetID))
				res.Vault = &SecretVaultOutcome{Policy: policy, Toggle: &shouldSave, Outcome: vOutcome, ItemID: vID, Title: vTitle, Error: vErr}
				if vID != "" {
					res.VaultItemID = vID
					h.markVaultItemServed(item.BotID, item.TaskID, vID)
					if vTitle != "" {
						resolvedLabel = "Vault · " + vTitle
					} else {
						resolvedLabel = "Saved to Vault"
					}
				} else if vOutcome == VaultOutcomeFailed {
					resolvedLabel = "Submitted · Vault save failed"
				} else {
					resolvedLabel = "Submitted · Not saved to Vault"
				}
			}
		} else {
			res.Vault = &SecretVaultOutcome{Policy: policy, Toggle: &shouldSave, Outcome: VaultOutcomeNotSaved}
			resolvedLabel = "Submitted · Not saved to Vault"
		}
		status = SecretStatusSaved
	default:
		return nil, fmt.Errorf("unsupported action %q", params.Action)
	}
	h.secretsMu.Lock()
	current, stillPending := h.secrets[id]
	if !stillPending {
		h.secretsMu.Unlock()
		if status == SecretStatusSaved {
			_, _ = h.RevokeSecret(ctx, id)
		}
		return nil, ErrSecretAlreadyResolved
	}
	delete(h.secrets, id)
	items := h.listSecretsLocked("")
	h.secretsMu.Unlock()
	deliverSecretResult(current, res)
	h.broadcastSecrets(items)
	h.appendSecretReceiptWithMeta(item, status, resolvedLabel, cardCode, resultSummary, &res)
	return items, nil
}
func (h *Hub) RevokeSecret(ctx context.Context, secretID string) (int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if secretID = strings.TrimSpace(secretID); secretID == "" {
		return 0, fmt.Errorf("secretId is required")
	}
	h.secretsMu.Lock()
	nodeID := h.secretNodes[secretID]
	delete(h.secretNodes, secretID)
	if tid, ok := h.secretTasks[secretID]; ok {
		delete(h.secretTasks, secretID)
		if set := h.taskSecrets[tid]; set != nil {
			delete(set, secretID)
			if len(set) == 0 {
				delete(h.taskSecrets, tid)
			}
		}
	}
	h.secretsMu.Unlock()
	removed := 0
	if nodeID != "" && nodeID != "local" && h.nodes != nil {
		rpcCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if res, _, err := h.nodes.Call(rpcCtx, nodeID, "secret_revoke", node.SecretRevokeArgs{SecretID: secretID}, 10*time.Second); err == nil && res.OK {
			var parsed struct {
				Removed int `json:"removed"`
			}
			if json.Unmarshal([]byte(res.Output), &parsed) == nil {
				removed += parsed.Removed
			}
		}
	}
	h.secretStoreMu.Lock()
	st := h.secretStore
	h.secretStoreMu.Unlock()
	if st != nil {
		removed += st.Revoke(secretID)
	}
	removed += h.revokeVaultSSHSocket(secretID)
	return removed, nil
}
func (h *Hub) ConsumeSecretRef(ref, botID string) (string, error) {
	h.secretStoreMu.Lock()
	st := h.secretStore
	h.secretStoreMu.Unlock()
	if st == nil {
		return "", secretstore.ErrRefNotFound
	}
	return st.ConsumeRef(ref, botID)
}
func (h *Hub) CancelSecretsByBot(botID string) int {
	botID = strings.TrimSpace(botID)
	h.secretsMu.Lock()
	var cancelled []*pendingSecretEntry
	for id, entry := range h.secrets {
		if botID == "" || entry.item.BotID == botID {
			delete(h.secrets, id)
			cancelled = append(cancelled, entry)
		}
	}
	items := h.listSecretsLocked("")
	h.secretsMu.Unlock()
	for _, entry := range cancelled {
		deliverSecretResult(entry, SecretRequestResult{Status: SecretStatusCancelled, SecretID: entry.item.ID})
		h.appendSecretReceipt(entry.item, SecretStatusCancelled)
	}
	if len(cancelled) > 0 {
		h.broadcastSecrets(items)
	}
	return len(cancelled)
}
func (h *Hub) CancelSecretsByTask(taskID string) int {
	if taskID = strings.TrimSpace(taskID); taskID == "" {
		return 0
	}
	h.secretsMu.Lock()
	var cancelled []*pendingSecretEntry
	for id, entry := range h.secrets {
		if entry.item.TaskID == taskID {
			delete(h.secrets, id)
			cancelled = append(cancelled, entry)
		}
	}
	var issuedIDs []string
	if set := h.taskSecrets[taskID]; len(set) > 0 {
		issuedIDs = make([]string, 0, len(set))
		for sid := range set {
			issuedIDs = append(issuedIDs, sid)
			delete(h.secretTasks, sid)
		}
		delete(h.taskSecrets, taskID)
	}
	items := h.listSecretsLocked("")
	h.secretsMu.Unlock()
	for _, entry := range cancelled {
		deliverSecretResult(entry, SecretRequestResult{Status: SecretStatusCancelled, SecretID: entry.item.ID})
		h.appendSecretReceipt(entry.item, SecretStatusCancelled)
	}
	for _, sid := range issuedIDs {
		_, _ = h.RevokeSecret(context.Background(), sid)
	}
	if len(cancelled) > 0 {
		h.broadcastSecrets(items)
	}
	return len(cancelled)
}
func (h *Hub) CancelSecretsByHost(hostID string) int {
	if hostID = strings.TrimSpace(hostID); hostID == "" {
		return 0
	}
	h.secretsMu.Lock()
	var cancelled []*pendingSecretEntry
	for id, entry := range h.secrets {
		if matchesOfflineHostTarget(entry.item.NodeID, hostID) || matchesOfflineHostTarget(entry.item.OriginHost, hostID) {
			delete(h.secrets, id)
			cancelled = append(cancelled, entry)
		}
	}
	items := h.listSecretsLocked("")
	h.secretsMu.Unlock()
	for _, entry := range cancelled {
		deliverSecretResult(entry, SecretRequestResult{Status: SecretStatusCancelled, SecretID: entry.item.ID})
		h.appendSecretReceipt(entry.item, SecretStatusCancelled)
	}
	if len(cancelled) > 0 {
		h.broadcastSecrets(items)
	}
	return len(cancelled)
}
func (h *Hub) cancelMainSessionSecretsByBot(botID string) int {
	if botID = strings.TrimSpace(botID); botID == "" {
		return 0
	}
	h.secretsMu.Lock()
	var cancelled []*pendingSecretEntry
	for id, entry := range h.secrets {
		if entry.item.BotID == botID && strings.TrimSpace(entry.item.TaskID) == "" {
			delete(h.secrets, id)
			cancelled = append(cancelled, entry)
		}
	}
	items := h.listSecretsLocked("")
	h.secretsMu.Unlock()
	for _, entry := range cancelled {
		deliverSecretResult(entry, SecretRequestResult{Status: SecretStatusCancelled, SecretID: entry.item.ID})
		h.appendSecretReceipt(entry.item, SecretStatusCancelled)
	}
	if len(cancelled) > 0 {
		h.broadcastSecrets(items)
	}
	return len(cancelled)
}
func secretReceiptFallbackLabel(status string) string {
	switch status {
	case SecretStatusSaved:
		return "Submitted"
	case SecretStatusDeclined:
		return "Declined"
	case SecretStatusTakeoverRequested:
		return "Remote desktop"
	case SecretStatusTimedOut:
		return "Timed out"
	default:
		return "Cancelled"
	}
}
func (h *Hub) appendSecretReceipt(item PendingSecretRequest, status string) {
	h.appendSecretReceiptWithNote(item, status, "", nil)
}
func (h *Hub) appendSecretReceiptWithNote(item PendingSecretRequest, status, customLabel string, res *SecretRequestResult) {
	h.appendSecretReceiptWithMeta(item, status, customLabel, "", "", res)
}
func (h *Hub) appendSecretReceiptWithMeta(item PendingSecretRequest, status, customLabel, code, resultSummary string, res *SecretRequestResult) {
	if h == nil || h.store == nil || strings.TrimSpace(item.BotID) == "" || item.BotID == ExternalAgentVirtualBotID {
		return
	}
	taskID := strings.TrimSpace(item.TaskID)
	taskAlias, taskTitle, rippleID := strings.TrimSpace(item.TaskAlias), strings.TrimSpace(item.TaskTitle), strings.TrimSpace(item.RippleID)
	if taskID != "" && taskAlias == "" && taskTitle == "" && rippleID == "" {
		taskAlias, taskTitle, rippleID = h.lookupTaskAttribution(taskID)
	}
	if taskID != "" {
		ev := map[string]any{"secretId": item.ID, "label": item.Label, "status": status, "nodeId": item.NodeID, "nodeName": item.NodeName}
		if res != nil {
			if res.Vault != nil {
				ev["vault"] = res.Vault
			}
			if res.VaultItemID != "" {
				ev["vaultItemId"] = res.VaultItemID
			}
		}
		_, _ = h.store.AppendBotTaskEvent(taskID, item.BotID, state.TaskEventSecret, ev)
	}
	h.lanesMu.RLock()
	lane, ok := h.lanes[item.BotID]
	var botCfg config.BotConfig
	if ok && lane != nil {
		botCfg = lane.bot
	}
	h.lanesMu.RUnlock()
	if !ok {
		return
	}
	lane.turnMu.Lock()
	sessID, turn := lane.activeSessionID, lane.activeTurn
	lane.turnMu.Unlock()
	if sessID == "" {
		if sess, err := h.store.EnsureActiveSession(item.BotID, botCfg.Harness, botCfg.Model); err == nil {
			h.onActiveSessionEnsured(item.BotID, sess, botCfg.Harness, botCfg.Model)
			sessID, turn = sess.ID, sess.TurnCount
		}
	}
	cardStatus := state.ChatCardStatusDismissed
	if status == SecretStatusSaved {
		cardStatus = state.ChatCardStatusConfirmed
	}
	badge := ""
	if taskAlias != "" {
		badge = "@" + strings.TrimPrefix(taskAlias, "@")
	} else if item.NodeName != "" {
		badge = item.NodeName
	}
	fallbackLbl := strings.TrimSpace(customLabel)
	if fallbackLbl == "" {
		fallbackLbl = secretReceiptFallbackLabel(status)
	}
	card := state.ChatCard{
		ID:               "rcpt_" + item.ID,
		Kind:             "secret_receipt",
		Code:             strings.TrimSpace(code),
		Badge:            badge,
		Title:            item.Label,
		Status:           cardStatus,
		ResolvedActionID: status,
		ResolvedLabel:    fallbackLbl,
		ResultSummary:    strings.TrimSpace(resultSummary),
		ResolvedAt:       time.Now().UTC().Format(time.RFC3339Nano),
		TaskID:           taskID,
		TaskAlias:        taskAlias,
		TaskTitle:        taskTitle,
		RippleID:         rippleID,
	}
	h.appendBoundaryMessageAndCheckpoint(item.BotID, state.ChatMessage{ID: card.ID, BotID: item.BotID, SessionID: sessID, Turn: turn, Role: "card", From: "bot:" + item.BotID, Text: fmt.Sprintf("[Secret] %s: %s", item.Label, fallbackLbl), Card: &card})
	if taskID == "" {
		lane.recordWorkAfterOutbound()
	}
}

func asyncSecretPendingNote(secretID, label string, isTask bool, extraNote string) string {
	var msg string
	if isTask {
		msg = fmt.Sprintf("Secret request card shown to the user (secretId=%s, label=%q). Stop calling tools and end this turn now; this task will stay paused in waiting_secret and automatically resume with the 0600 file path (or user response) as soon as the user responds.", secretID, label)
	} else {
		msg = fmt.Sprintf("Secret request card shown to the user (secretId=%s, label=%q). Stop calling tools and end this turn now; you will automatically be resumed with the 0600 file path (or user response) as soon as the user responds.", secretID, label)
	}
	return appendSecretNote(msg, extraNote)
}

func buildMainBotSecretResumePrompt(item PendingSecretRequest, res SecretRequestResult) string {
	lines := []string{
		"[Secret Request Resolved]",
		fmt.Sprintf("Label: %s", strings.TrimSpace(item.Label)),
		fmt.Sprintf("Secret ID: %s", cmp.Or(strings.TrimSpace(res.SecretID), strings.TrimSpace(item.ID))),
		fmt.Sprintf("Status: %s", strings.TrimSpace(res.Status)),
	}
	if nodeID := cmp.Or(strings.TrimSpace(res.NodeID), strings.TrimSpace(item.NodeID)); nodeID != "" {
		lines = append(lines, fmt.Sprintf("Node: %s", nodeID))
	}
	if res.VaultItemID != "" {
		lines = append(lines, fmt.Sprintf("Vault Item ID: %s", res.VaultItemID))
	}
	if res.SSHAuthSock != "" {
		lines = append(lines, fmt.Sprintf("SSH_AUTH_SOCK: %s", res.SSHAuthSock))
	}
	if len(res.Files) > 0 {
		keys := make([]string, 0, len(res.Files))
		for k := range res.Files {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			lines = append(lines, fmt.Sprintf("File (%s): %s", k, res.Files[k]))
		}
	} else if res.File != "" {
		lines = append(lines, fmt.Sprintf("File: %s", res.File))
	}
	if res.SecretRef != "" {
		lines = append(lines, fmt.Sprintf("SecretRef: %s", res.SecretRef))
	}
	if res.ExpiresAt != "" {
		lines = append(lines, fmt.Sprintf("Expires At: %s", res.ExpiresAt))
	}
	if note := strings.TrimSpace(res.Note); note != "" {
		lines = append(lines, fmt.Sprintf("Note: %s", note))
	}
	switch res.Status {
	case SecretStatusSaved:
		if res.SecretRef != "" {
			lines = append(lines, "The user submitted the requested credential as a one-time secretRef. Use it in the target configuration without printing plaintext values, and continue your task.")
		} else {
			lines = append(lines, fmt.Sprintf("The user submitted the requested credential. Read the 0600 file(s) directly (never print or echo secret contents in chat), continue your task, and run `pebble secret revoke %s` when finished.", cmp.Or(strings.TrimSpace(res.SecretID), strings.TrimSpace(item.ID))))
		}
	case SecretStatusTakeoverRequested:
		lines = append(lines, "The user requested Remote Desktop takeover instead of entering credentials in the card. Keep the relevant browser/app window foregrounded, take a screenshot if helpful, call `request_takeover`, and end this turn.")
	case SecretStatusDeclined:
		lines = append(lines, "The user declined providing this credential. Do not re-prompt automatically; inform the user or proceed with an alternative if possible.")
	default:
		lines = append(lines, "Inspect the status above and continue or report concisely.")
	}
	return strings.Join(lines, "\n")
}

func buildTaskSecretResumePrompt(task state.BotTask, item PendingSecretRequest, res SecretRequestResult) string {
	resumeBlock := buildMainBotSecretResumePrompt(item, res)
	if strings.TrimSpace(task.RuntimeSessionID) != "" {
		return resumeBlock + "\nYour previous session context and any already-fetched Vault credentials or temp files remain intact — do NOT re-fetch credentials or restart from step 1 unless the current page explicitly rejects them."
	}
	if task.Kind == state.TaskKindDesktop {
		var parts []string
		if orig := strings.TrimSpace(task.Prompt); orig != "" {
			parts = append(parts, orig)
		}
		if prevOut := strings.TrimSpace(task.Output); prevOut != "" {
			parts = append(parts, "[Progress Before Secret Request]\n"+truncateRunes(prevOut, 2000))
		}
		parts = append(parts, resumeBlock)
		return strings.Join(parts, "\n\n")
	}
	return resumeBlock
}
