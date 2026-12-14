package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"bot-hub/internal/secretstore"
	"bot-hub/internal/state"
	"bot-hub/internal/vault"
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

const (
	SecretPresetWebsiteLogin = "website_login"
	SecretPresetTerminal     = "terminal_secret"
	SecretPresetOTP          = "otp"
	SecretPresetAPIToken     = "api_token"

	SecretDeliveryFile = "file"
	SecretDeliveryRef  = "secretRef"

	SecretStatusSaved             = "saved"
	SecretStatusDeclined          = "declined"
	SecretStatusCancelled         = "cancelled"
	SecretStatusTimedOut          = "timed_out"
	SecretStatusTakeoverRequested = "takeover_requested"

	defaultSecretTimeoutSec = 600
	maxSecretTimeoutSec     = 3600
	minSecretTimeoutSec     = 10
	maxSecretFields         = 8
)

var (
	ErrSecretNotFound               = errors.New("secret request not found")
	ErrSecretAlreadyResolved        = errors.New("secret request is already resolved")
	ErrInteractiveSecretUnavailable = errors.New("interactive_secret_unavailable")
)

type SecretFieldSpec struct {
	Name        string `json:"name"`
	Label       string `json:"label"`
	Kind        string `json:"kind,omitempty"`
	Secret      bool   `json:"secret"`
	Placeholder string `json:"placeholder,omitempty"`
	Required    bool   `json:"required"`
}

type SecretFieldInput struct {
	Name        string `json:"name"`
	Label       string `json:"label"`
	Kind        string `json:"kind,omitempty"`
	Secret      *bool  `json:"secret,omitempty"`
	Placeholder string `json:"placeholder,omitempty"`
	Required    *bool  `json:"required,omitempty"`
}

type PendingSecretRequest struct {
	ID              string                      `json:"id"`
	BotID           string                      `json:"botId"`
	BotName         string                      `json:"botName,omitempty"`
	TaskID          string                      `json:"taskId,omitempty"`
	TaskAlias       string                      `json:"taskAlias,omitempty"`
	TaskTitle       string                      `json:"taskTitle,omitempty"`
	RippleID        string                      `json:"rippleId,omitempty"`
	NodeID          string                      `json:"nodeId,omitempty"`
	NodeName        string                      `json:"nodeName,omitempty"`
	Label           string                      `json:"label"`
	Reason          string                      `json:"reason,omitempty"`
	Preset          string                      `json:"preset,omitempty"`
	Delivery        string                      `json:"delivery"`
	URL             string                      `json:"url,omitempty"`
	Host            string                      `json:"host,omitempty"`
	Placeholder     string                      `json:"placeholder,omitempty"`
	Multiline       bool                        `json:"multiline,omitempty"`
	Fields          []SecretFieldSpec           `json:"fields,omitempty"`
	CanTakeover        bool                        `json:"canTakeover,omitempty"`
	DefaultSaveToVault bool                        `json:"defaultSaveToVault,omitempty"`
	ProviderMatches    []secretstore.ProviderMatch `json:"providerMatches,omitempty"`
	TTLSec             int                         `json:"ttlSec,omitempty"`
	TimeoutSec      int                         `json:"timeoutSec,omitempty"`
	ExpiresAt       string                      `json:"expiresAt,omitempty"`
	CreatedAt       string                      `json:"createdAt"`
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
	AllowTakeover   *bool              `json:"allowTakeover,omitempty"`
	VaultItemID     string             `json:"vaultItemId,omitempty"`
	ForcePrompt     bool               `json:"forcePrompt,omitempty"`
	CallerLabel     string             `json:"callerLabel,omitempty"`
	ForceFileOnly   bool               `json:"-"`
}

type SecretRequestResult struct {
	Status      string            `json:"status"`
	SecretID    string            `json:"secretId,omitempty"`
	VaultItemID string            `json:"vaultItemId,omitempty"`
	NodeID      string            `json:"nodeId,omitempty"`
	File        string            `json:"file,omitempty"`
	Files       map[string]string `json:"files,omitempty"`
	SecretRef   string            `json:"secretRef,omitempty"`
	ExpiresAt   string            `json:"expiresAt,omitempty"`
	Note        string            `json:"note,omitempty"`
}

type SecretRespondParams struct {
	Action      string            `json:"action"`
	Value       string            `json:"value,omitempty"`
	Values      map[string]string `json:"values,omitempty"`
	Provider    string            `json:"provider,omitempty"`
	ItemID      string            `json:"itemId,omitempty"`
	SaveToVault *bool             `json:"saveToVault,omitempty"`
	Note        string            `json:"note,omitempty"`
}

type pendingSecretEntry struct {
	item              PendingSecretRequest
	clientRequestID   string
	updateVaultItemID string
	ttl               time.Duration
	waiters           []chan SecretRequestResult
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
	case SecretPresetWebsiteLogin, SecretPresetTerminal, SecretPresetOTP, SecretPresetAPIToken:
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
	raw = strings.TrimSpace(raw)
	if raw == "" {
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
	seen := make(map[string]bool, len(inputs))
	out := make([]SecretFieldSpec, 0, len(inputs))
	for _, in := range inputs {
		name := strings.TrimSpace(in.Name)
		if name == "" {
			return nil, fmt.Errorf("field name is required")
		}
		if seen[name] {
			return nil, fmt.Errorf("duplicate field name %q", name)
		}
		seen[name] = true
		label := strings.TrimSpace(in.Label)
		if label == "" {
			label = name
		}
		isSecret := true
		if in.Secret != nil {
			isSecret = *in.Secret
		}
		required := true
		if in.Required != nil {
			required = *in.Required
		}
		out = append(out, SecretFieldSpec{
			Name:        name,
			Label:       label,
			Kind:        normalizeSecretFieldKind(in.Kind, isSecret),
			Secret:      isSecret,
			Placeholder: strings.TrimSpace(in.Placeholder),
			Required:    required,
		})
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
	if lookupID == "" && spec.Kind == desktop.TargetKindHost {
		lookupID = strings.TrimSpace(spec.HostID)
	}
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
	name := strings.TrimSpace(info.Name)
	if name == "" {
		name = info.ID
	}
	return info.ID, name, nil
}

func (h *Hub) canOfferSecretTakeover(bot config.BotConfig, taskID, nodeID, preset string, explicit *bool) bool {
	if explicit != nil && !*explicit {
		return false
	}
	if explicit == nil && preset != SecretPresetWebsiteLogin {
		return false
	}
	if h.desktop == nil {
		return false
	}
	if nodeID != "" && nodeID != "local" {
		_, ok := h.findRemoteDesktopNode(nodeID)
		return ok
	}
	if h.localDeskPool != nil {
		return true
	}
	if taskID != "" && h.store != nil {
		if tk, ok, err := h.store.GetBotTask(taskID); err == nil && ok && tk.Kind == state.TaskKindDesktop {
			return true
		}
	}
	return strings.TrimSpace(bot.DesktopTarget) != ""
}

func (h *Hub) listSecretsLocked(botID string) []PendingSecretRequest {
	items := make([]PendingSecretRequest, 0, len(h.secrets))
	for _, entry := range h.secrets {
		if botID != "" && entry.item.BotID != botID {
			continue
		}
		items = append(items, entry.item)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].CreatedAt != items[j].CreatedAt {
			return items[i].CreatedAt < items[j].CreatedAt
		}
		return items[i].ID < items[j].ID
	})
	return items
}

func (h *Hub) ListSecrets(botID string) []PendingSecretRequest {
	h.secretsMu.Lock()
	defer h.secretsMu.Unlock()
	return h.listSecretsLocked(botID)
}

func (h *Hub) broadcastSecrets(items []PendingSecretRequest) {
	h.broadcast(Event{
		Type:    "secret_requests",
		Payload: map[string]any{"items": items},
	})
	h.notifyDrainState()
}

func (h *Hub) hasPendingSecretForTask(taskID string) bool {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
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
		return SecretRequestResult{
			Status:    SecretStatusSaved,
			SecretID:  secretID,
			NodeID:    "local",
			SecretRef: ref,
			ExpiresAt: exp.Format(time.RFC3339),
		}, nil
	}

	if nodeID != "" && nodeID != "local" {
		if h.nodes == nil {
			return SecretRequestResult{}, fmt.Errorf("remote node %q is unavailable", nodeID)
		}
		args := node.SecretWriteArgs{
			SecretID: secretID,
			TTLSec:   int(secretstore.NormalizeTTL(ttl).Seconds()),
		}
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
		return SecretRequestResult{
			Status:    SecretStatusSaved,
			SecretID:  secretID,
			NodeID:    nodeID,
			File:      out.File,
			Files:     out.Files,
			ExpiresAt: out.ExpiresAt,
		}, nil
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
		return SecretRequestResult{
			Status:    SecretStatusSaved,
			SecretID:  secretID,
			NodeID:    "local",
			Files:     files,
			ExpiresAt: exp.Format(time.RFC3339),
		}, nil
	}
	path, exp, err := st.WriteFile(secretID, value, ttl)
	if err != nil {
		return SecretRequestResult{}, err
	}
	h.recordSecretNode(secretID, "local")
	return SecretRequestResult{
		Status:    SecretStatusSaved,
		SecretID:  secretID,
		NodeID:    "local",
		File:      path,
		ExpiresAt: exp.Format(time.RFC3339),
	}, nil
}

func (h *Hub) recordSecretNode(secretID, nodeID string) {
	h.secretsMu.Lock()
	if h.secretNodes == nil {
		h.secretNodes = make(map[string]string)
	}
	h.secretNodes[secretID] = nodeID
	h.secretsMu.Unlock()
}

func (h *Hub) RequestSecret(ctx context.Context, botID string, params SecretRequestParams) (SecretRequestResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	botID = strings.TrimSpace(botID)
	var botCfg config.BotConfig
	if botID == ExternalAgentVirtualBotID {
		callerName := strings.TrimSpace(params.CallerLabel)
		if callerName == "" {
			callerName = "External Agent"
		}
		botCfg = config.BotConfig{
			ID:   ExternalAgentVirtualBotID,
			Name: callerName,
		}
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
	ttl := secretstore.NormalizeTTL(time.Duration(params.TTLSec) * time.Second)
	delivery := strings.TrimSpace(params.Delivery)
	if delivery == "" {
		delivery = SecretDeliveryFile
	}
	if delivery != SecretDeliveryFile && delivery != SecretDeliveryRef {
		return SecretRequestResult{}, fmt.Errorf("invalid delivery %q (expected file or secretRef)", delivery)
	}
	if params.ForceFileOnly && delivery != SecretDeliveryFile {
		return SecretRequestResult{}, fmt.Errorf("computer_use workers only support delivery=file")
	}
	if len(fields) > 0 || params.Value != "" || len(params.Values) > 0 {
		delivery = SecretDeliveryFile
	}

	nodeID, nodeName, err := h.resolveSecretNodeTarget(params.NodeID, taskID)
	if err != nil {
		return SecretRequestResult{}, err
	}

	if params.Value != "" || len(params.Values) > 0 {
		secID := newSecretID()
		return h.writeSecretToTarget(ctx, secID, botID, nodeID, SecretDeliveryFile, ttl, params.Value, params.Values)
	}

	label := strings.TrimSpace(params.Label)
	if label == "" {
		return SecretRequestResult{}, fmt.Errorf("label is required")
	}

	preset := normalizeSecretPreset(params.Preset, normURL != "", fields)
	var (
		vaultMatches      []secretstore.ProviderMatch
		updateVaultItemID string
	)
	if svc, vErr := h.EnsureVault(); vErr == nil {
		vaultQuery := strings.TrimSpace(params.VaultItemID)
		vaultKind := ""
		if vaultQuery == "" {
			if normURL != "" {
				vaultQuery = normURL
				vaultKind = vault.KindWebsiteLogin
			} else if preset == SecretPresetAPIToken {
				vaultQuery = label
				vaultKind = vault.SubkindAPIEnv
			} else if preset != SecretPresetOTP {
				vaultQuery = label
			}
		}
		callerBot := botID
		if callerBot == ExternalAgentVirtualBotID {
			callerBot = ""
		}
		if vaultQuery != "" {
			if cands, lErr := svc.LoadItemForExecution(vaultQuery, vaultKind, nodeID, callerBot); lErr == nil && len(cands) > 0 {
				if len(cands) == 1 && !params.ForcePrompt && cands[0].AutoApprove && !h.wasVaultItemRecentlyServed(botID, taskID, cands[0].ID) {
					if sec, dErr := svc.DecryptRecord(cands[0]); dErr == nil {
						if single, multi, mErr := h.mapVaultRecordToFields(cands[0], sec, fields); mErr == nil {
							secID := newSecretID()
							if autoRes, wErr := h.writeSecretToTarget(ctx, secID, botID, nodeID, delivery, ttl, single, multi); wErr == nil {
								autoRes.VaultItemID = cands[0].ID
								h.markVaultItemServed(botID, taskID, cands[0].ID)
								actorKind := "bot"
								actorID := botCfg.ID
								if botID == ExternalAgentVirtualBotID {
									actorKind = "external_agent"
									actorID = botCfg.Name
								}
								svc.RecordUsage(cands[0], actorKind, actorID, "", "auto_secret")
								h.BroadcastVaultUpdated()
								taskAlias, taskTitle, rippleID := h.lookupTaskAttribution(taskID)
								h.appendSecretReceiptWithNote(PendingSecretRequest{
									ID:        secID,
									BotID:     botCfg.ID,
									BotName:   botCfg.Name,
									TaskID:    taskID,
									TaskAlias: taskAlias,
									TaskTitle: taskTitle,
									RippleID:  rippleID,
									NodeID:    nodeID,
									NodeName:  nodeName,
									Label:     label,
									Preset:    preset,
								}, SecretStatusSaved, "Vault · "+cands[0].Title)
								return autoRes, nil
							}
						}
					}
				}
				if len(cands) == 1 && (params.ForcePrompt || h.wasVaultItemRecentlyServed(botID, taskID, cands[0].ID)) {
					updateVaultItemID = cands[0].ID
				} else {
					for _, c := range cands {
						vaultMatches = append(vaultMatches, secretstore.ProviderMatch{
							Provider: "vault",
							ItemID:   c.ID,
							Title:    c.Title,
							Username: c.Username,
							Vault:    "Vault",
						})
					}
				}
			}
		}
	}

	if taskID != "" && h.store != nil {
		if tk, found, gErr := h.store.GetBotTask(taskID); gErr == nil && found && tk.Kind == state.TaskKindRoutine {
			return SecretRequestResult{}, ErrInteractiveSecretUnavailable
		}
	}
	timeoutSec := params.TimeoutSec
	if timeoutSec <= 0 {
		timeoutSec = defaultSecretTimeoutSec
	}
	if timeoutSec < minSecretTimeoutSec {
		timeoutSec = minSecretTimeoutSec
	}
	if timeoutSec > maxSecretTimeoutSec {
		timeoutSec = maxSecretTimeoutSec
	}

	clientReqID := strings.TrimSpace(params.ClientRequestID)
	if clientReqID != "" {
		h.secretsMu.Lock()
		for _, existing := range h.secrets {
			if existing.item.BotID == botID && existing.item.TaskID == taskID && existing.clientRequestID == clientReqID {
				waitCh := make(chan SecretRequestResult, 1)
				existing.waiters = append(existing.waiters, waitCh)
				h.secretsMu.Unlock()
				select {
				case res := <-waitCh:
					return res, nil
				case <-ctx.Done():
					return SecretRequestResult{Status: SecretStatusCancelled}, ctx.Err()
				}
			}
		}
		h.secretsMu.Unlock()
	}

	taskAlias, taskTitle, rippleID := h.lookupTaskAttribution(taskID)
	id := newSecretID()
	now := time.Now().UTC()
	canTakeover := h.canOfferSecretTakeover(botCfg, taskID, nodeID, preset, params.AllowTakeover)

	item := PendingSecretRequest{
		ID:          id,
		BotID:       botCfg.ID,
		BotName:     botCfg.Name,
		TaskID:      taskID,
		TaskAlias:   taskAlias,
		TaskTitle:   taskTitle,
		RippleID:    rippleID,
		NodeID:      nodeID,
		NodeName:    nodeName,
		Label:       label,
		Reason:      strings.TrimSpace(params.Reason),
		Preset:      preset,
		Delivery:    delivery,
		URL:         normURL,
		Host:        host,
		Placeholder: strings.TrimSpace(params.Placeholder),
		Multiline:   params.Multiline && len(fields) == 0,
		Fields:             fields,
		CanTakeover:        canTakeover,
		DefaultSaveToVault: preset != SecretPresetOTP,
		ProviderMatches:    vaultMatches,
		TTLSec:             int(ttl.Seconds()),
		TimeoutSec:         timeoutSec,
		ExpiresAt:          now.Add(time.Duration(timeoutSec) * time.Second).Format(time.RFC3339),
		CreatedAt:          now.Format(time.RFC3339Nano),
	}

	waitCh := make(chan SecretRequestResult, 1)
	entry := &pendingSecretEntry{
		item:              item,
		clientRequestID:   clientReqID,
		updateVaultItemID: updateVaultItemID,
		ttl:               ttl,
		waiters:           []chan SecretRequestResult{waitCh},
	}

	h.secretsMu.Lock()
	h.secrets[id] = entry
	items := h.listSecretsLocked("")
	h.secretsMu.Unlock()

	if taskID != "" {
		evPayload := map[string]any{
			"secretId": id,
			"label":    label,
			"preset":   preset,
			"nodeId":   nodeID,
			"status":   "pending",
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
	h.broadcastSecrets(items)

	if preset == SecretPresetWebsiteLogin && normURL != "" {
		go h.populateSecretProviderMatches(id, normURL)
	}

	defer func() {
		h.secretsMu.Lock()
		_, existed := h.secrets[id]
		if existed {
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

	resumeTurnTimeout := harness.PauseTurnTimeout(ctx)
	defer resumeTurnTimeout()
	resumeWaitTimeout := h.PauseTurnTimeoutForTakeover(taskID, botCfg.ID)
	defer resumeWaitTimeout()

	timer := time.NewTimer(time.Duration(timeoutSec) * time.Second)
	defer timer.Stop()

	select {
	case res := <-waitCh:
		return res, nil
	case <-timer.C:
		if h.expirePendingSecret(id) {
			h.appendSecretReceipt(item, SecretStatusTimedOut)
		}
		return SecretRequestResult{Status: SecretStatusTimedOut, SecretID: id}, nil
	case <-ctx.Done():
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
	entry.item.ProviderMatches = append(entry.item.ProviderMatches, matches...)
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
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, ErrSecretNotFound
	}
	action := strings.ToLower(strings.TrimSpace(params.Action))
	if action == "" {
		action = "submit"
	}

	h.secretsMu.Lock()
	entry, ok := h.secrets[id]
	if !ok {
		h.secretsMu.Unlock()
		return nil, ErrSecretNotFound
	}
	item := entry.item
	ttl := entry.ttl
	updateVaultID := entry.updateVaultItemID
	h.secretsMu.Unlock()

	var (
		res           SecretRequestResult
		status        string
		resolvedLabel string
		err           error
	)

	switch action {
	case "decline":
		status = SecretStatusDeclined
		res = SecretRequestResult{
			Status:   SecretStatusDeclined,
			SecretID: id,
			NodeID:   item.NodeID,
			Note:     strings.TrimSpace(params.Note),
		}
	case "takeover":
		status = SecretStatusTakeoverRequested
		res = SecretRequestResult{
			Status:   SecretStatusTakeoverRequested,
			SecretID: id,
			NodeID:   item.NodeID,
			Note:     strings.TrimSpace(params.Note),
		}
	case "provider":
		prov := strings.ToLower(strings.TrimSpace(params.Provider))
		if prov == "vault" {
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
			if mErr != nil {
				return nil, mErr
			}
			res, err = h.writeSecretToTarget(ctx, id, item.BotID, item.NodeID, item.Delivery, ttl, single, multi)
			if err != nil {
				return nil, err
			}
			res.VaultItemID = rec.ID
			h.markVaultItemServed(item.BotID, item.TaskID, rec.ID)
			actorKind := "bot"
			actorID := item.BotID
			if item.BotID == ExternalAgentVirtualBotID {
				actorKind = "external_agent"
				actorID = item.BotName
			}
			svc.RecordUsage(rec, actorKind, actorID, "", "approved_secret")
			h.BroadcastVaultUpdated()
			status = SecretStatusSaved
			resolvedLabel = "Vault · " + rec.Title
		} else if prov == "onepassword" {
			mappings := make([]secretstore.FieldMapping, 0, len(item.Fields))
			for _, f := range item.Fields {
				mappings = append(mappings, secretstore.FieldMapping{
					Name:   f.Name,
					Kind:   f.Kind,
					Secret: f.Secret,
				})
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
			status = SecretStatusSaved
		} else {
			return nil, fmt.Errorf("unsupported secret provider %q", params.Provider)
		}
	case "submit":
		if len(item.Fields) > 0 {
			vals := make(map[string]string, len(item.Fields))
			for _, f := range item.Fields {
				v := params.Values[f.Name]
				if f.Required && strings.TrimSpace(v) == "" {
					return nil, fmt.Errorf("field %q is required", f.Label)
				}
				vals[f.Name] = v
			}
			res, err = h.writeSecretToTarget(ctx, id, item.BotID, item.NodeID, item.Delivery, ttl, "", vals)
		} else {
			if strings.TrimSpace(params.Value) == "" {
				return nil, fmt.Errorf("secret value is required")
			}
			res, err = h.writeSecretToTarget(ctx, id, item.BotID, item.NodeID, item.Delivery, ttl, params.Value, nil)
		}
		if err != nil {
			return nil, err
		}
		shouldSave := item.DefaultSaveToVault
		if params.SaveToVault != nil {
			shouldSave = *params.SaveToVault
		}
		if shouldSave {
			if vID := h.saveSubmittedSecretToVault(item, params, updateVaultID); vID != "" {
				res.VaultItemID = vID
				h.markVaultItemServed(item.BotID, item.TaskID, vID)
			}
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
	h.appendSecretReceiptWithNote(item, status, resolvedLabel)
	h.broadcastSecrets(items)
	return items, nil
}

func (h *Hub) RevokeSecret(ctx context.Context, secretID string) (int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	secretID = strings.TrimSpace(secretID)
	if secretID == "" {
		return 0, fmt.Errorf("secretId is required")
	}

	h.secretsMu.Lock()
	nodeID := h.secretNodes[secretID]
	delete(h.secretNodes, secretID)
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
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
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
	botID = strings.TrimSpace(botID)
	if botID == "" {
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
	h.appendSecretReceiptWithNote(item, status, "")
}

func (h *Hub) appendSecretReceiptWithNote(item PendingSecretRequest, status, customLabel string) {
	if h == nil || h.store == nil || strings.TrimSpace(item.BotID) == "" || item.BotID == ExternalAgentVirtualBotID {
		return
	}
	if item.TaskID != "" {
		_, _ = h.store.AppendBotTaskEvent(item.TaskID, item.BotID, state.TaskEventSecret, map[string]any{
			"secretId": item.ID,
			"label":    item.Label,
			"status":   status,
			"nodeId":   item.NodeID,
			"nodeName": item.NodeName,
		})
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
	sessID := lane.activeSessionID
	turn := lane.activeTurn
	lane.turnMu.Unlock()
	if sessID == "" {
		if sess, err := h.store.EnsureActiveSession(item.BotID, botCfg.Harness, botCfg.Model); err == nil {
			h.onActiveSessionEnsured(item.BotID, sess, botCfg.Harness, botCfg.Model)
			sessID = sess.ID
			turn = sess.TurnCount
		}
	}

	cardStatus := state.ChatCardStatusDismissed
	if status == SecretStatusSaved {
		cardStatus = state.ChatCardStatusConfirmed
	}
	badge := ""
	if item.TaskAlias != "" {
		badge = "@" + strings.TrimPrefix(item.TaskAlias, "@")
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
		Badge:            badge,
		Title:            item.Label,
		Status:           cardStatus,
		ResolvedActionID: status,
		ResolvedLabel:    fallbackLbl,
		ResolvedAt:       time.Now().UTC().Format(time.RFC3339Nano),
	}

	h.appendMessage(state.ChatMessage{
		ID:        card.ID,
		BotID:     item.BotID,
		SessionID: sessID,
		Turn:      turn,
		Role:      "card",
		From:      "bot:" + item.BotID,
		Text:      fmt.Sprintf("[Secret] %s: %s", item.Label, fallbackLbl),
		Card:      &card,
	})
}
