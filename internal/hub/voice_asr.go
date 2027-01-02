package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/secretstore"
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	defaultVoiceASRTimeoutSec = 60
	testVoiceASRTimeoutSec    = 15
	maxVoiceASRAudioBytes     = 25 << 20 // 25 MiB (OpenAI Whisper API limit)
	maxVoiceASRRespBytes      = 4 << 20
	maxVoiceASRPromptRunes    = 1024
)

var (
	ErrVoiceASRNotConfigured = errors.New("custom voice ASR API is not configured")
	ErrVoiceASRHostOffline   = errors.New("voice ASR host is offline")
	ErrVoiceASRTimeout       = errors.New("voice ASR request timed out")
	ErrVoiceASRAudioEmpty    = errors.New("audio file is empty")
	ErrVoiceASRAudioTooLarge = errors.New("audio file exceeds 25 MB limit")

	// Shared pooled transport for Custom ASR API requests so consecutive dictations
	// and progressive VAD chunks reuse TCP/TLS connections instead of paying full
	// handshake latency on every request.
	voiceASRHTTPTransport = &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	voiceASRHTTPClient = &http.Client{
		Transport: voiceASRHTTPTransport,
	}
)

type MeshASRPeerInfo struct {
	PeerID         string   `json:"peerId"`
	Name           string   `json:"name"`
	IsLocal        bool     `json:"isLocal,omitempty"`
	Warm           bool     `json:"warm,omitempty"`
	Models         []string `json:"models,omitempty"`
	OnBattery      bool     `json:"onBattery,omitempty"`
	HasDiscreteGPU bool     `json:"hasDiscreteGpu,omitempty"`
	GPUName        string   `json:"gpuName,omitempty"`
	MemoryGB       int      `json:"memoryGb,omitempty"`
	ComputeScore   int      `json:"computeScore,omitempty"`
	Recommended    bool     `json:"recommended,omitempty"`
}

type RedactedVoiceASRConfig struct {
	Provider            string            `json:"provider,omitempty"`
	LocalModel          string            `json:"localModel,omitempty"`
	PreferredHost       string            `json:"preferredHost,omitempty"`
	OwnerHostID         string            `json:"ownerHostId,omitempty"`
	OwnerHostName       string            `json:"ownerHostName,omitempty"`
	IdleTimeoutSec      int               `json:"idleTimeoutSec,omitempty"`
	MirrorURL           string            `json:"mirrorUrl,omitempty"`
	BaseURL             string            `json:"baseUrl,omitempty"`
	Model               string            `json:"model,omitempty"`
	HasAPIKey           bool              `json:"hasApiKey,omitempty"`
	APIKeyConfigured    bool              `json:"apiKeyConfigured,omitempty"`
	APIKeyVaultRef      string            `json:"apiKeyVaultRef,omitempty"`
	APIKeySynced        bool              `json:"apiKeySynced,omitempty"`
	APIKeySyncMode      string            `json:"apiKeySyncMode,omitempty"`
	APIKeyEnvRef        string            `json:"apiKeyEnvRef,omitempty"`
	Configured          bool              `json:"configured"`
	Available           bool              `json:"available"`
	HostOffline         bool              `json:"hostOffline,omitempty"`
	EffectiveLabel      string            `json:"effectiveLabel,omitempty"`
	RoutePeerID         string            `json:"routePeerId,omitempty"`
	RoutePeerName       string            `json:"routePeerName,omitempty"`
	RouteIsLocal        bool              `json:"routeIsLocal,omitempty"`
	RecommendedHostID   string            `json:"recommendedHostId,omitempty"`
	RecommendedHostName string            `json:"recommendedHostName,omitempty"`
	MeshPeers           []MeshASRPeerInfo `json:"meshPeers,omitempty"`
	Local               *LocalASRStatus   `json:"local,omitempty"`
}

type VoiceASRConfigPatch struct {
	Provider       *string `json:"provider,omitempty"`
	LocalModel     *string `json:"localModel,omitempty"`
	PreferredHost  *string `json:"preferredHost,omitempty"`
	OwnerHostID    *string `json:"ownerHostId,omitempty"`
	IdleTimeoutSec *int    `json:"idleTimeoutSec,omitempty"`
	MirrorURL      *string `json:"mirrorUrl,omitempty"`
	BaseURL        *string `json:"baseUrl,omitempty"`
	Model          *string `json:"model,omitempty"`
	APIKey         *string `json:"apiKey,omitempty"`
	APIKeyVaultRef *string `json:"apiKeyVaultRef,omitempty"`
	ClearAPIKey    *bool   `json:"clearApiKey,omitempty"`
}

type VoiceASRTestResult struct {
	OK        bool   `json:"ok"`
	Endpoint  string `json:"endpoint,omitempty"`
	Model     string `json:"model,omitempty"`
	LatencyMs int64  `json:"latencyMs,omitempty"`
	Error     string `json:"error,omitempty"`
}

type VoiceTranscribeRequest struct {
	Audio       []byte
	Filename    string
	ContentType string
	Language    string
	Prompt      string
	Hotwords    []string
}

type VoiceTranscribeResult struct {
	Text          string `json:"text"`
	Model         string `json:"model,omitempty"`
	Language      string `json:"language,omitempty"`
	DurationMs    int64  `json:"durationMs,omitempty"`
	Provider      string `json:"provider,omitempty"`
	RoutePeerID   string `json:"routePeerId,omitempty"`
	RoutePeerName string `json:"routePeerName,omitempty"`
	RouteIsLocal  bool   `json:"routeIsLocal,omitempty"`
	FallbackUsed  bool   `json:"fallbackUsed,omitempty"`
}

// NormalizeOpenAITranscriptionEndpoint normalizes a user-supplied base URL
// (such as http://127.0.0.1:8000, http://127.0.0.1:8000/v1, or a full
// .../v1/audio/transcriptions URL) into the concrete OpenAI-compatible
// audio transcriptions endpoint.
func NormalizeOpenAITranscriptionEndpoint(baseURL string) string {
	u := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if u == "" {
		return ""
	}
	if strings.HasSuffix(u, "/audio/transcriptions") {
		return u
	}
	if strings.HasSuffix(u, "/v1") {
		return u + "/audio/transcriptions"
	}
	return u + "/v1/audio/transcriptions"
}

func formatVoiceASREffectiveLabel(v *config.VoiceASRConfig) string {
	if v == nil || !v.IsConfigured() {
		return ""
	}
	if v.EffectiveProvider() == config.VoiceASRProviderLocal {
		if preset, ok := FindLocalASRPreset(v.EffectiveLocalModel()); ok {
			return preset.Name
		}
		return v.EffectiveLocalModel()
	}
	model := strings.TrimSpace(v.Model)
	host := ""
	if parsed, err := url.Parse(strings.TrimSpace(v.BaseURL)); err == nil && parsed.Host != "" {
		host = parsed.Host
	} else if owner := strings.TrimSpace(v.OwnerHostID); owner != "" {
		host = owner
	}
	if model != "" && host != "" {
		return host + " · " + model
	}
	if model != "" {
		return model
	}
	return host
}

func rejectVoiceASRPatchEnvRefs(patch VoiceASRConfigPatch) error {
	if patch.APIKey != nil {
		if rawKey := strings.TrimSpace(*patch.APIKey); !isRedactedPlaceholder(rawKey) && config.ContainsEnvRef(rawKey) {
			return errors.New("voiceAsr.apiKey cannot contain ${VAR} environment references via API; edit config/bots.json or .env directly")
		}
	}
	return nil
}

func mergeVoiceASRExpanded(cur *config.VoiceASRConfig, patch VoiceASRConfigPatch) *config.VoiceASRConfig {
	next := config.CloneVoiceASRConfig(cur)
	if next == nil {
		next = &config.VoiceASRConfig{}
	}
	if patch.Provider != nil {
		next.Provider = strings.ToLower(strings.TrimSpace(*patch.Provider))
	}
	if patch.LocalModel != nil {
		next.LocalModel = strings.ToLower(strings.TrimSpace(*patch.LocalModel))
	}
	if patch.PreferredHost != nil {
		next.PreferredHost = strings.TrimSpace(*patch.PreferredHost)
	}
	if patch.OwnerHostID != nil {
		next.OwnerHostID = strings.TrimSpace(*patch.OwnerHostID)
	}
	if patch.IdleTimeoutSec != nil {
		next.IdleTimeoutSec = *patch.IdleTimeoutSec
	}
	if patch.MirrorURL != nil {
		next.MirrorURL = strings.TrimSpace(*patch.MirrorURL)
	}
	if patch.BaseURL != nil {
		next.BaseURL = strings.TrimSpace(*patch.BaseURL)
	}
	if patch.Model != nil {
		next.Model = strings.TrimSpace(*patch.Model)
	}
	if patch.ClearAPIKey != nil && *patch.ClearAPIKey {
		next.APIKey = ""
		next.APIKeyVaultRef = ""
	} else if patch.APIKeyVaultRef != nil {
		ref := strings.TrimSpace(*patch.APIKeyVaultRef)
		next.APIKeyVaultRef = ref
		if ref != "" {
			next.APIKey = ""
		}
	} else if patch.APIKey != nil {
		rawKey := strings.TrimSpace(*patch.APIKey)
		if !isRedactedPlaceholder(rawKey) {
			next.APIKey = rawKey
			if rawKey != "" {
				next.APIKeyVaultRef = ""
			}
		}
	}
	return next
}

func applyVoiceASROwnerSemantics(prev, next *config.VoiceASRConfig, patch VoiceASRConfigPatch, selfID string, clearOnEmptyClearKey bool) {
	if next == nil {
		return
	}
	if patch.BaseURL != nil {
		base := strings.TrimSpace(next.BaseURL)
		if config.IsLoopbackURL(base) {
			if patch.OwnerHostID == nil || strings.TrimSpace(*patch.OwnerHostID) == "" {
				next.OwnerHostID = selfID
			}
			if patch.Provider == nil {
				next.Provider = config.VoiceASRProviderCustom
			}
		} else if patch.OwnerHostID == nil {
			// On a non-owner node whose saved config already has an empty BaseURL and
			// routes to a remote OwnerHostID, UI forms submit baseUrl="" when testing
			// or editing model/apiKey. Preserve the remote OwnerHostID unless the user
			// entered a new non-empty baseUrl, switched to local, or explicitly cleared.
			isClear := clearOnEmptyClearKey && patch.ClearAPIKey != nil && *patch.ClearAPIKey && strings.TrimSpace(next.Model) == ""
			keepRemoteOwner := base == "" &&
				next.EffectiveProvider() == config.VoiceASRProviderCustom &&
				prev != nil &&
				strings.TrimSpace(prev.BaseURL) == "" &&
				strings.TrimSpace(prev.OwnerHostID) != "" &&
				!strings.EqualFold(strings.TrimSpace(prev.OwnerHostID), selfID) &&
				!isClear
			if !keepRemoteOwner {
				next.OwnerHostID = ""
			}
		}
	} else if patch.Provider != nil && strings.EqualFold(strings.TrimSpace(*patch.Provider), config.VoiceASRProviderLocal) && patch.OwnerHostID == nil {
		next.OwnerHostID = ""
	}
}

func mergeVoiceASROnDisk(curDisk, prevExpanded, nextExpanded *config.VoiceASRConfig, patch VoiceASRConfigPatch) *config.VoiceASRConfig {
	out := config.CloneVoiceASRConfig(curDisk)
	if out == nil {
		out = &config.VoiceASRConfig{}
	}
	out.Provider = nextExpanded.Provider
	out.LocalModel = nextExpanded.LocalModel
	out.PreferredHost = nextExpanded.PreferredHost
	out.OwnerHostID = nextExpanded.OwnerHostID
	if patch.IdleTimeoutSec != nil || nextExpanded.IdleTimeoutSec > 0 {
		out.IdleTimeoutSec = nextExpanded.IdleTimeoutSec
	}
	if patch.MirrorURL != nil {
		out.MirrorURL = strings.TrimSpace(*patch.MirrorURL)
	}
	out.APIKeyVaultRef = strings.TrimSpace(nextExpanded.APIKeyVaultRef)
	if nextExpanded.UpdatedAt != "" {
		out.UpdatedAt = nextExpanded.UpdatedAt
	}
	prevBase, prevModel, prevKey := "", "", ""
	if prevExpanded != nil {
		prevBase = strings.TrimSpace(prevExpanded.BaseURL)
		prevModel = strings.TrimSpace(prevExpanded.Model)
		prevKey = strings.TrimSpace(prevExpanded.APIKey)
	}
	if patch.BaseURL != nil {
		submitted := strings.TrimSpace(*patch.BaseURL)
		if !(submitted == prevBase && config.ContainsEnvRef(out.BaseURL)) {
			out.BaseURL = submitted
		}
	}
	if patch.Model != nil {
		submitted := strings.TrimSpace(*patch.Model)
		if !(submitted == prevModel && config.ContainsEnvRef(out.Model)) {
			out.Model = submitted
		}
	}
	if patch.ClearAPIKey != nil && *patch.ClearAPIKey {
		out.APIKey = ""
		out.APIKeyVaultRef = ""
	} else if out.APIKeyVaultRef != "" {
		if !config.ContainsEnvRef(out.APIKey) {
			out.APIKey = ""
		}
	} else if patch.APIKey != nil {
		if submitted := strings.TrimSpace(*patch.APIKey); !isRedactedPlaceholder(submitted) {
			if !(submitted == prevKey && config.ContainsEnvRef(out.APIKey)) {
				out.APIKey = submitted
			}
		}
	}
	return out
}

func (h *Hub) LocalASRCapabilities() (models []string, warm bool) {
	if h == nil {
		return nil, false
	}
	if h.localWhisper != nil {
		models = h.localWhisper.InstalledModelIDs()
		warm = h.localWhisper.IsWarm("")
	}
	h.lanesMu.RLock()
	var hostLocalActive bool
	var hostLocalModel string
	if h.cfg != nil && h.cfg.Node != nil && h.cfg.Node.LocalASR != nil && h.cfg.Node.LocalASR.IsActive() {
		hostLocalActive = true
		hostLocalModel = strings.TrimSpace(h.cfg.Node.LocalASR.Model)
	}
	var isCustom bool
	var customBaseURL, customModel string
	if h.cfg != nil && h.cfg.VoiceASR != nil {
		isCustom = h.cfg.VoiceASR.EffectiveProvider() == config.VoiceASRProviderCustom
		customBaseURL = strings.TrimSpace(h.cfg.VoiceASR.BaseURL)
		customModel = strings.TrimSpace(h.cfg.VoiceASR.Model)
	}
	h.lanesMu.RUnlock()
	if hostLocalActive {
		tag := cmp.Or(hostLocalModel, "local-asr")
		found := false
		for _, m := range models {
			if strings.EqualFold(m, tag) {
				found = true
				break
			}
		}
		if !found {
			models = append(models, tag)
		}
		warm = true
	}
	if isCustom && customBaseURL != "" {
		customTag := cmp.Or(customModel, "custom")
		found := false
		for _, m := range models {
			if strings.EqualFold(m, customTag) {
				found = true
				break
			}
		}
		if !found {
			models = append(models, customTag)
		}
		warm = true
	}
	return models, warm
}

func (h *Hub) LocalASRStatus() LocalASRStatus {
	if h == nil || h.localWhisper == nil {
		return LocalASRStatus{IdleTimeoutSec: config.DefaultVoiceASRIdleSec, Models: []LocalASRModelInfo{}}
	}
	h.lanesMu.RLock()
	active := ""
	if h.cfg != nil && h.cfg.VoiceASR != nil && h.cfg.VoiceASR.EffectiveProvider() == config.VoiceASRProviderLocal {
		active = h.cfg.VoiceASR.EffectiveLocalModel()
	}
	h.lanesMu.RUnlock()
	return h.localWhisper.Status(active)
}

func (h *Hub) StartLocalASRInstall(modelID, mirrorURL string, activate bool) (LocalASRStatus, error) {
	if h == nil || h.localWhisper == nil {
		return LocalASRStatus{}, ErrLocalASRUnsupported
	}
	if strings.TrimSpace(mirrorURL) == "" {
		h.lanesMu.RLock()
		if la := h.effectiveHostLocalASRLocked(); la != nil {
			mirrorURL = strings.TrimSpace(la.MirrorURL)
		}
		h.lanesMu.RUnlock()
	}
	return h.localWhisper.StartInstall(h.bgCtx, modelID, mirrorURL, func(installedID string, err error) error {
		if err != nil || !activate {
			return nil
		}
		prov := config.VoiceASRProviderLocal
		id := installedID
		if setErr := h.SetVoiceASRConfig(VoiceASRConfigPatch{
			Provider:   &prov,
			LocalModel: &id,
		}); setErr != nil {
			log.Printf("[local-asr] failed to activate downloaded model %s: %v", installedID, setErr)
			h.LogDiag("error", "voice_asr", fmt.Sprintf("activate local ASR model %s failed: %v", installedID, setErr), map[string]string{
				"modelId": installedID,
				"err":     setErr.Error(),
			})
			return setErr
		}
		return nil
	})
}

func (h *Hub) CancelLocalASRInstall() bool {
	if h == nil || h.localWhisper == nil {
		return false
	}
	return h.localWhisper.CancelInstall()
}

func (h *Hub) UninstallLocalASR(modelID string, removeRuntime bool) (LocalASRStatus, error) {
	if h == nil || h.localWhisper == nil {
		return LocalASRStatus{}, ErrLocalASRUnsupported
	}
	return h.localWhisper.Uninstall(modelID, removeRuntime)
}

func (h *Hub) StopLocalASRServer() bool {
	if h == nil || h.localWhisper == nil {
		return false
	}
	return h.localWhisper.StopServer()
}

func (h *Hub) SetLocalASRTranscribeHookForTesting(fn func(ctx context.Context, modelID string, req VoiceTranscribeRequest) (*VoiceTranscribeResult, error)) {
	if h == nil || h.localWhisper == nil {
		return
	}
	h.localWhisper.SetTranscribeHook(fn)
}

func appendUniqueASRCandidates(primary, fallback []execplane.PeerCapability) []execplane.PeerCapability {
	if len(fallback) == 0 {
		return primary
	}
	seen := make(map[string]struct{}, len(primary)+len(fallback))
	out := make([]execplane.PeerCapability, 0, len(primary)+len(fallback))
	for _, c := range primary {
		key := strings.ToLower(strings.TrimSpace(c.PeerID))
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, c)
	}
	for _, c := range fallback {
		key := strings.ToLower(strings.TrimSpace(c.PeerID))
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, c)
	}
	return out
}

// ResolveVoiceASRBackupCandidates returns any online Mesh ASR-capable peers
// (excluding local) that can serve as a backup when a direct custom ASR endpoint
// is unreachable or times out.
func (h *Hub) ResolveVoiceASRBackupCandidates(ctx context.Context) []execplane.PeerCapability {
	if h == nil {
		return nil
	}
	peers := h.buildExecPlanePeers(ctx, "")
	all := h.ExecPlane().Router().SelectASRPeers(peers, "", "", "")
	var out []execplane.PeerCapability
	for _, c := range all {
		if !c.IsLocal {
			out = append(out, c)
		}
	}
	return out
}

// ResolveVoiceASRCandidates returns ordered online peers capable of serving the
// active VoiceASR configuration (either local managed Whisper or loopback-owned
// custom ASR), with automatic backup ASR peers appended for offline/timeout
// failover. Returns nil when a public custom URL is used directly or no peer
// is available.
func (h *Hub) ResolveVoiceASRCandidates(ctx context.Context) (provider string, candidates []execplane.PeerCapability, needsMesh bool) {
	prov, cands, mesh, _ := h.ResolveVoiceASRCandidatesWithPatch(ctx, nil)
	return prov, cands, mesh
}

// ResolveVoiceASRCandidatesWithPatch resolves Mesh candidates for the effective
// VoiceASR config obtained by overlaying an optional draft patch on the saved
// config (used by /api/settings/voice-asr/test). Returns an error if the patch
// fails validation.
func (h *Hub) ResolveVoiceASRCandidatesWithPatch(ctx context.Context, patch *VoiceASRConfigPatch) (provider string, candidates []execplane.PeerCapability, needsMesh bool, err error) {
	if h == nil {
		return "", nil, false, nil
	}
	h.lanesMu.RLock()
	prev := config.CloneVoiceASRConfig(h.cfg.VoiceASR)
	hostLocal := h.effectiveHostLocalASRLocked()
	selfID := strings.TrimSpace(h.HostID())
	h.lanesMu.RUnlock()

	var v *config.VoiceASRConfig
	if patch != nil {
		if err := rejectVoiceASRPatchEnvRefs(*patch); err != nil {
			return "", nil, false, err
		}
		v = mergeVoiceASRExpanded(prev, *patch)
		applyVoiceASROwnerSemantics(prev, v, *patch, selfID, false)
		if err := config.ValidateVoiceASRConfig(v); err != nil {
			return "", nil, false, err
		}
	} else {
		v = prev
	}
	if v == nil || !v.IsConfigured() {
		if patch == nil && hostLocal != nil && hostLocal.IsActive() {
			peers := h.buildExecPlanePeers(ctx, "")
			router := h.ExecPlane().Router()
			return config.VoiceASRProviderLocal, router.SelectASRPeers(peers, "", "local", ""), true, nil
		}
		return "", nil, false, nil
	}
	prov := v.EffectiveProvider()
	peers := h.buildExecPlanePeers(ctx, "")
	router := h.ExecPlane().Router()
	if prov == config.VoiceASRProviderLocal {
		pref := strings.TrimSpace(v.PreferredHost)
		if pref != "" && strings.EqualFold(pref, selfID) {
			pref = "local"
		}
		// Match preferred host or exact managed Whisper model first, then any online
		// Mesh host exposing a local ASR service (host.localAsr.enabled) or Whisper model.
		var primary []execplane.PeerCapability
		if pref != "" {
			prefPeers := router.SelectASRPeers(peers, "", pref, "")
			for _, c := range prefPeers {
				if (pref == "local" && c.IsLocal) || strings.EqualFold(strings.TrimSpace(c.PeerID), pref) || strings.EqualFold(strings.TrimSpace(c.Name), pref) {
					primary = append(primary, c)
					break
				}
			}
		}
		exact := router.SelectASRPeers(peers, v.EffectiveLocalModel(), pref, "")
		primary = appendUniqueASRCandidates(primary, exact)
		anyASR := router.SelectASRPeers(peers, "", pref, "")
		primary = appendUniqueASRCandidates(primary, anyASR)
		return prov, primary, true, nil
	}
	// Custom provider with an explicit non-empty BaseURL in the draft runs directly
	// on this host unless the patch explicitly pins a different remote ownerHostId.
	if patch != nil && strings.TrimSpace(v.BaseURL) != "" {
		explicitRemoteOwner := patch.OwnerHostID != nil &&
			strings.TrimSpace(*patch.OwnerHostID) != "" &&
			!strings.EqualFold(strings.TrimSpace(*patch.OwnerHostID), selfID) &&
			!strings.EqualFold(strings.TrimSpace(*patch.OwnerHostID), "local")
		if !explicitRemoteOwner {
			return prov, nil, false, nil
		}
	}
	owner := strings.TrimSpace(v.OwnerHostID)
	if owner == "" && config.IsLoopbackURL(v.BaseURL) {
		owner = selfID
	}
	if owner != "" {
		ownerTarget := owner
		if strings.EqualFold(ownerTarget, selfID) {
			ownerTarget = "local"
		}
		primary := router.SelectASRPeers(peers, v.Model, "", ownerTarget)
		if patch == nil {
			// When the primary owner host (e.g. Mac mini) is offline or times out,
			// automatically include any other online Mesh ASR-capable peers as backups.
			backup := router.SelectASRPeers(peers, "", "", "")
			primary = appendUniqueASRCandidates(primary, backup)
		}
		return prov, primary, true, nil
	}
	return prov, nil, false, nil
}

func (h *Hub) VoiceASRConfig() RedactedVoiceASRConfig {
	h.lanesMu.RLock()
	v := config.CloneVoiceASRConfig(h.cfg.VoiceASR)
	hostLocal := h.effectiveHostLocalASRLocked()
	cfgPath := h.cfg.ConfigPath
	h.lanesMu.RUnlock()

	envRef := config.RawVoiceASRAPIKeyEnvRef(cfgPath)
	hostLocalActive := hostLocal != nil && hostLocal.IsActive()
	effIdle := config.DefaultVoiceASRIdleSec
	effMirror := ""
	if hostLocal != nil {
		if hostLocal.IdleTimeoutSec > 0 {
			effIdle = hostLocal.IdleTimeoutSec
		}
		effMirror = strings.TrimSpace(hostLocal.MirrorURL)
	}
	out := RedactedVoiceASRConfig{
		Configured:     (v != nil && v.IsConfigured()) || hostLocalActive,
		EffectiveLabel: cmp.Or(formatVoiceASREffectiveLabel(v), formatHostLocalASREffectiveLabel(hostLocal)),
		APIKeyEnvRef:   envRef,
		IdleTimeoutSec: effIdle,
		MirrorURL:      effMirror,
	}
	rawKey, vaultRef := "", ""
	if v != nil {
		out.Provider = v.EffectiveProvider()
		out.LocalModel = v.EffectiveLocalModel()
		out.PreferredHost = strings.TrimSpace(v.PreferredHost)
		out.OwnerHostID = strings.TrimSpace(v.OwnerHostID)
		if out.OwnerHostID != "" {
			out.OwnerHostName = h.resolveHostDisplayName(out.OwnerHostID)
		}
		if v.IdleTimeoutSec > 0 && effIdle == config.DefaultVoiceASRIdleSec {
			out.IdleTimeoutSec = v.IdleTimeoutSec
		}
		if effMirror == "" {
			out.MirrorURL = strings.TrimSpace(v.MirrorURL)
		}
		out.BaseURL = strings.TrimSpace(v.BaseURL)
		out.Model = strings.TrimSpace(v.Model)
		rawKey, vaultRef = strings.TrimSpace(v.APIKey), strings.TrimSpace(v.APIKeyVaultRef)
	} else if hostLocalActive {
		out.Provider = config.VoiceASRProviderLocal
	}
	configured, synced, syncMode := computeAPIKeySyncMeta(rawKey, vaultRef, envRef, h.HasVaultAPIKey(vaultRef))
	out.HasAPIKey = configured
	out.APIKeyConfigured = configured
	out.APIKeyVaultRef = vaultRef
	out.APIKeySynced = synced
	out.APIKeySyncMode = syncMode
	if h.localWhisper != nil {
		st := h.LocalASRStatus()
		out.Local = &st
	}

	ctx := context.Background()
	peers := h.buildExecPlanePeers(ctx, "")
	router := h.ExecPlane().Router()
	recHost, hasRec := router.RecommendPrimaryModelHost(peers)
	if hasRec {
		recID := recHost.PeerID
		if recHost.IsLocal {
			recID = cmp.Or(strings.TrimSpace(h.HostID()), "local")
		}
		out.RecommendedHostID = recID
		out.RecommendedHostName = recHost.DisplayName()
	}
	if allASR := router.SelectASRPeers(peers, "", "", ""); len(allASR) > 0 {
		meshList := make([]MeshASRPeerInfo, 0, len(allASR))
		for _, c := range allASR {
			isRec := hasRec && strings.EqualFold(c.PeerID, recHost.PeerID)
			meshList = append(meshList, MeshASRPeerInfo{
				PeerID:         c.PeerID,
				Name:           c.DisplayName(),
				IsLocal:        c.IsLocal,
				Warm:           c.ASRWarm,
				Models:         append([]string(nil), c.ASRModels...),
				OnBattery:      c.OnBattery,
				HasDiscreteGPU: c.HasDiscreteGPU,
				GPUName:        c.GPUName,
				MemoryGB:       c.MemoryGB,
				ComputeScore:   c.ComputeScore,
				Recommended:    isRec,
			})
		}
		out.MeshPeers = meshList
	}

	if out.Configured {
		_, cands, needsMesh := h.ResolveVoiceASRCandidates(ctx)
		if needsMesh {
			if len(cands) > 0 {
				best := cands[0]
				out.Available = true
				out.RoutePeerID = best.PeerID
				out.RoutePeerName = best.DisplayName()
				out.RouteIsLocal = best.IsLocal
			} else {
				out.Available = false
				out.HostOffline = true
			}
		} else if out.BaseURL != "" {
			out.Available = true
			out.RouteIsLocal = true
		}
	}
	return out
}

func (h *Hub) ValidateVoiceASRPatch(patch VoiceASRConfigPatch) error {
	if err := rejectVoiceASRPatchEnvRefs(patch); err != nil {
		return err
	}
	h.lanesMu.RLock()
	prev := config.CloneVoiceASRConfig(h.cfg.VoiceASR)
	merged := mergeVoiceASRExpanded(prev, patch)
	applyVoiceASROwnerSemantics(prev, merged, patch, strings.TrimSpace(h.HostID()), true)
	h.lanesMu.RUnlock()
	return config.ValidateVoiceASRConfig(merged)
}

func (h *Hub) SetVoiceASRConfig(patch VoiceASRConfigPatch) error {
	if err := rejectVoiceASRPatchEnvRefs(patch); err != nil {
		return err
	}
	if patch.APIKey != nil {
		if rawKey := strings.TrimSpace(*patch.APIKey); strings.HasPrefix(rawKey, secretstore.RefPrefix) {
			resolved, err := h.ConsumeSecretRef(rawKey, "")
			if err != nil {
				return fmt.Errorf("resolve voiceAsr.apiKey secretRef: %w", err)
			}
			patch.APIKey = &resolved
		}
	}
	if patch.APIKeyVaultRef != nil && (patch.ClearAPIKey == nil || !*patch.ClearAPIKey) {
		if err := h.ValidateConfigVaultRef(*patch.APIKeyVaultRef); err != nil {
			return err
		}
	} else if patch.APIKey != nil && (patch.ClearAPIKey == nil || !*patch.ClearAPIKey) {
		if rawKey := strings.TrimSpace(*patch.APIKey); !isRedactedPlaceholder(rawKey) {
			h.lanesMu.RLock()
			curRef := ""
			if h.cfg.VoiceASR != nil {
				curRef = h.cfg.VoiceASR.APIKeyVaultRef
			}
			h.lanesMu.RUnlock()
			if ref, ok, vErr := h.StoreConfigAPIKeyInVault(configVaultSlotVoiceASR, curRef, rawKey); vErr == nil && ok {
				patch.APIKeyVaultRef = &ref
				patch.APIKey = nil
			}
		}
	}
	// Keep host-local idleTimeoutSec and mirrorUrl strictly in Node.LocalASR
	// rather than mixing them into global VoiceASR.
	var hostLocalPatch *HostLocalASRConfigPatch
	if patch.IdleTimeoutSec != nil || patch.MirrorURL != nil {
		hostLocalPatch = &HostLocalASRConfigPatch{
			IdleTimeoutSec: patch.IdleTimeoutSec,
			MirrorURL:      patch.MirrorURL,
		}
	}
	h.lanesMu.Lock()
	prevExpanded := config.CloneVoiceASRConfig(h.cfg.VoiceASR)
	nextExpanded := mergeVoiceASRExpanded(prevExpanded, patch)
	applyVoiceASROwnerSemantics(prevExpanded, nextExpanded, patch, strings.TrimSpace(h.HostID()), true)
	if err := config.ValidateVoiceASRConfig(nextExpanded); err != nil {
		h.lanesMu.Unlock()
		return err
	}
	// If a legacy caller submitted a loopback BaseURL via global VoiceASR, also mirror
	// it into this host's Node.LocalASR so this host owns its local endpoint cleanly.
	if patch.BaseURL != nil && config.IsLoopbackURL(strings.TrimSpace(nextExpanded.BaseURL)) {
		en := true
		bu := strings.TrimSpace(nextExpanded.BaseURL)
		md := strings.TrimSpace(nextExpanded.Model)
		if hostLocalPatch == nil {
			hostLocalPatch = &HostLocalASRConfigPatch{}
		}
		hostLocalPatch.Enabled = &en
		hostLocalPatch.BaseURL = &bu
		hostLocalPatch.Model = &md
		if nextExpanded.APIKeyVaultRef != "" {
			vr := nextExpanded.APIKeyVaultRef
			hostLocalPatch.APIKeyVaultRef = &vr
		} else if nextExpanded.APIKey != "" {
			ak := nextExpanded.APIKey
			hostLocalPatch.APIKey = &ak
		}
	} else if patch.BaseURL != nil && strings.TrimSpace(*patch.BaseURL) == "" && patch.ClearAPIKey != nil && *patch.ClearAPIKey && strings.TrimSpace(nextExpanded.Model) == "" && nextExpanded.EffectiveProvider() != config.VoiceASRProviderLocal {
		if curHost := h.effectiveHostLocalASRLocked(); curHost != nil && curHost.IsActive() {
			en := false
			empty := ""
			clr := true
			if hostLocalPatch == nil {
				hostLocalPatch = &HostLocalASRConfigPatch{}
			}
			hostLocalPatch.Enabled = &en
			hostLocalPatch.BaseURL = &empty
			hostLocalPatch.Model = &empty
			hostLocalPatch.ClearAPIKey = &clr
		}
	}
	if hostLocalPatch != nil {
		if h.cfg.Node == nil {
			h.cfg.Node = &config.NodeConfig{}
		}
		h.cfg.Node.LocalASR = mergeHostLocalASRExpanded(h.effectiveHostLocalASRLocked(), *hostLocalPatch)
		nextExpanded.IdleTimeoutSec = 0
		nextExpanded.MirrorURL = ""
	}
	prevAt := ""
	if prevExpanded != nil {
		prevAt = strings.TrimSpace(prevExpanded.UpdatedAt)
	}
	nextExpanded.UpdatedAt = nextMonotonicEmbedTimestamp(prevAt)
	cfgPath, projectRoot := h.cfg.ConfigPath, h.cfg.ProjectRoot
	h.cfg.VoiceASR = nextExpanded
	nextExpandedSnap := config.CloneVoiceASRConfig(nextExpanded)
	hostLocalSnap := config.CloneHostLocalASRConfig(h.effectiveHostLocalASRLocked())
	whisperMgr := h.localWhisper
	h.lanesMu.Unlock()

	if whisperMgr != nil {
		activeModel := ""
		if nextExpandedSnap.EffectiveProvider() == config.VoiceASRProviderLocal {
			activeModel = nextExpandedSnap.EffectiveLocalModel()
		}
		idleSec := config.DefaultVoiceASRIdleSec
		if hostLocalSnap != nil && hostLocalSnap.IdleTimeoutSec > 0 {
			idleSec = hostLocalSnap.IdleTimeoutSec
		}
		whisperMgr.SetConfig(activeModel, idleSec)
	}

	if cfgPath != "" {
		h.cfgPersist.enqueue(cfgPath, projectRoot, "", func(raw *config.HubConfig) error {
			raw.VoiceASR = mergeVoiceASROnDisk(raw.VoiceASR, prevExpanded, nextExpandedSnap, patch)
			if hostLocalPatch != nil {
				if raw.Node == nil {
					raw.Node = &config.NodeConfig{}
				}
				raw.Node.LocalASR = mergeHostLocalASROnDisk(raw.Node.LocalASR, nil, hostLocalSnap, *hostLocalPatch)
				if raw.VoiceASR != nil {
					raw.VoiceASR.IdleTimeoutSec = 0
					raw.VoiceASR.MirrorURL = ""
				}
			}
			return nil
		})
	}
	h.InvalidateAppliedPortableHashes()
	h.broadcast(Event{Type: "settings_changed"})
	h.notifyLocalSettingsSync()
	return nil
}

func (h *Hub) TestVoiceASR(ctx context.Context, override *VoiceASRConfigPatch) VoiceASRTestResult {
	h.lanesMu.RLock()
	var merged *config.VoiceASRConfig
	if override != nil {
		if err := rejectVoiceASRPatchEnvRefs(*override); err != nil {
			h.lanesMu.RUnlock()
			return VoiceASRTestResult{OK: false, Error: err.Error()}
		}
		prev := config.CloneVoiceASRConfig(h.cfg.VoiceASR)
		merged = mergeVoiceASRExpanded(prev, *override)
		applyVoiceASROwnerSemantics(prev, merged, *override, strings.TrimSpace(h.HostID()), false)
		if err := config.ValidateVoiceASRConfig(merged); err != nil {
			h.lanesMu.RUnlock()
			return VoiceASRTestResult{OK: false, Error: err.Error()}
		}
	} else {
		merged = config.CloneVoiceASRConfig(h.cfg.VoiceASR)
	}
	h.lanesMu.RUnlock()

	if merged == nil || !merged.IsConfigured() {
		return VoiceASRTestResult{OK: false, Error: ErrVoiceASRNotConfigured.Error()}
	}
	started := time.Now()
	testCtx, cancel := context.WithTimeout(ctx, testVoiceASRTimeoutSec*time.Second)
	defer cancel()
	silentWav := buildSilentWav16kHz(8000)
	if merged.EffectiveProvider() == config.VoiceASRProviderLocal {
		modelID := merged.EffectiveLocalModel()
		if h.localWhisper == nil || !h.localWhisper.IsModelInstalled(modelID) {
			return VoiceASRTestResult{OK: false, Model: modelID, Error: ErrLocalASRNotReady.Error()}
		}
		_, err := h.localWhisper.Transcribe(testCtx, modelID, VoiceTranscribeRequest{
			Audio:       silentWav,
			Filename:    "pebble-test.wav",
			ContentType: "audio/wav",
		})
		latencyMs := time.Since(started).Milliseconds()
		if err != nil {
			return VoiceASRTestResult{OK: false, Endpoint: "local:whisper-server", Model: modelID, LatencyMs: latencyMs, Error: err.Error()}
		}
		return VoiceASRTestResult{OK: true, Endpoint: "local:whisper-server", Model: modelID, LatencyMs: latencyMs}
	}
	if strings.TrimSpace(merged.BaseURL) == "" {
		return VoiceASRTestResult{OK: false, Model: strings.TrimSpace(merged.Model), Error: ErrVoiceASRHostOffline.Error()}
	}
	merged.APIKey = h.ResolveConfigAPIKey(merged.APIKey, merged.APIKeyVaultRef)
	endpoint := NormalizeOpenAITranscriptionEndpoint(merged.BaseURL)

	// Send a tiny valid 0.5 s 16 kHz mono silent WAV so every OpenAI-compatible
	// ASR backend (OpenAI, SiliconFlow, Groq, faster-whisper, FunASR, whisper.cpp)
	// validates endpoint reachability, authentication, and model availability.
	_, err := callOpenAITranscription(testCtx, merged, VoiceTranscribeRequest{
		Audio:       silentWav,
		Filename:    "pebble-test.wav",
		ContentType: "audio/wav",
	}, testVoiceASRTimeoutSec)
	latencyMs := time.Since(started).Milliseconds()
	if err != nil {
		return VoiceASRTestResult{
			OK:        false,
			Endpoint:  endpoint,
			Model:     strings.TrimSpace(merged.Model),
			LatencyMs: latencyMs,
			Error:     err.Error(),
		}
	}
	return VoiceASRTestResult{
		OK:        true,
		Endpoint:  endpoint,
		Model:     strings.TrimSpace(merged.Model),
		LatencyMs: latencyMs,
	}
}

func (h *Hub) TranscribeVoice(ctx context.Context, req VoiceTranscribeRequest) (*VoiceTranscribeResult, error) {
	if h.IsDraining() {
		return nil, ErrHubDraining
	}
	if len(req.Audio) == 0 {
		return nil, ErrVoiceASRAudioEmpty
	}
	if len(req.Audio) > maxVoiceASRAudioBytes {
		return nil, ErrVoiceASRAudioTooLarge
	}
	h.lanesMu.RLock()
	cfg := config.CloneVoiceASRConfig(h.cfg.VoiceASR)
	hostLocal := h.effectiveHostLocalASRLocked()
	h.lanesMu.RUnlock()
	hostLocalActive := hostLocal != nil && hostLocal.IsActive()
	if (cfg == nil || !cfg.IsConfigured()) && !hostLocalActive {
		return nil, ErrVoiceASRNotConfigured
	}
	mergedLang, mergedHotwords := h.mergeGlobalVoicePrefs(req.Language, req.Hotwords)
	req.Language = mergedLang
	req.Hotwords = mergedHotwords

	started := time.Now()
	runCtx, cancel := context.WithTimeout(ctx, defaultVoiceASRTimeoutSec*time.Second)
	defer cancel()
	var (
		res          *VoiceTranscribeResult
		err          error
		mdl          string
		effectivePrv = config.VoiceASRProviderLocal
		fallbackUsed bool
	)
	if cfg != nil && cfg.IsConfigured() {
		effectivePrv = cfg.EffectiveProvider()
	}
	transcribeLocalFallback := func(preferredModel string) (*VoiceTranscribeResult, string, bool, error) {
		if h.localWhisper == nil {
			return nil, preferredModel, false, ErrLocalASRNotReady
		}
		if preferredModel != "" && h.localWhisper.IsModelInstalled(preferredModel) {
			r, e := h.localWhisper.Transcribe(runCtx, preferredModel, req)
			return r, preferredModel, false, e
		}
		installed := h.localWhisper.InstalledModelIDs()
		if len(installed) > 0 {
			r, e := h.localWhisper.Transcribe(runCtx, installed[0], req)
			return r, installed[0], true, e
		}
		return nil, preferredModel, false, ErrLocalASRNotReady
	}
	transcribeHostLocalService := func() (*VoiceTranscribeResult, string, error) {
		if !hostLocalActive {
			return nil, "", ErrVoiceASRNotConfigured
		}
		localCfg := &config.VoiceASRConfig{
			Provider: config.VoiceASRProviderCustom,
			BaseURL:  strings.TrimSpace(hostLocal.BaseURL),
			Model:    strings.TrimSpace(hostLocal.Model),
			APIKey:   h.ResolveConfigAPIKey(hostLocal.APIKey, hostLocal.APIKeyVaultRef),
		}
		r, e := callOpenAITranscription(runCtx, localCfg, req, defaultVoiceASRTimeoutSec)
		return r, localCfg.Model, e
	}
	if effectivePrv == config.VoiceASRProviderLocal {
		if hostLocalActive {
			res, mdl, err = transcribeHostLocalService()
			if err != nil && h.localWhisper != nil && len(h.localWhisper.InstalledModelIDs()) > 0 {
				preferred := config.DefaultVoiceLocalModel
				if cfg != nil {
					preferred = cfg.EffectiveLocalModel()
				}
				if localRes, localMdl, _, localErr := transcribeLocalFallback(preferred); localErr == nil {
					res = localRes
					mdl = localMdl
					fallbackUsed = true
					err = nil
				}
			}
		} else {
			mdl = config.DefaultVoiceLocalModel
			if cfg != nil {
				mdl = cfg.EffectiveLocalModel()
			}
			res, mdl, fallbackUsed, err = transcribeLocalFallback(mdl)
		}
	} else if strings.TrimSpace(cfg.BaseURL) == "" {
		// Non-owner or migrated host receiving a Mesh request: prefer host-local custom
		// ASR service if enabled on this host, else installed managed Whisper.
		if hostLocalActive {
			res, mdl, err = transcribeHostLocalService()
		} else if h.localWhisper != nil && len(h.localWhisper.InstalledModelIDs()) > 0 {
			res, mdl, _, err = transcribeLocalFallback(cfg.EffectiveLocalModel())
			effectivePrv = config.VoiceASRProviderLocal
			fallbackUsed = true
		} else {
			return nil, ErrVoiceASRHostOffline
		}
	} else {
		mdl = cfg.Model
		cfg.APIKey = h.ResolveConfigAPIKey(cfg.APIKey, cfg.APIKeyVaultRef)
		res, err = callOpenAITranscription(runCtx, cfg, req, defaultVoiceASRTimeoutSec)
		if err != nil && (errors.Is(err, ErrVoiceASRHostOffline) || errors.Is(err, ErrVoiceASRTimeout)) {
			if hostLocalActive {
				if localRes, localMdl, localErr := transcribeHostLocalService(); localErr == nil {
					res = localRes
					mdl = localMdl
					effectivePrv = config.VoiceASRProviderLocal
					fallbackUsed = true
					err = nil
				}
			}
			if err != nil && h.localWhisper != nil && len(h.localWhisper.InstalledModelIDs()) > 0 {
				if localRes, localMdl, _, localErr := transcribeLocalFallback(cfg.EffectiveLocalModel()); localErr == nil {
					res = localRes
					mdl = localMdl
					effectivePrv = config.VoiceASRProviderLocal
					fallbackUsed = true
					err = nil
				}
			}
		}
	}
	durMs := time.Since(started).Milliseconds()
	if err != nil {
		status := "error"
		if errors.Is(err, ErrVoiceASRTimeout) || (runCtx.Err() != nil && errors.Is(runCtx.Err(), context.DeadlineExceeded)) {
			status = "timeout"
		} else if runCtx.Err() != nil {
			status = "cancelled"
		}
		if runCtx.Err() == nil {
			log.Printf("[voice-asr] model=%s failed in %dms: %v", mdl, durMs, err)
		}
		h.LogDiag("warn", "perf", fmt.Sprintf("voice_asr_perf %s (%dms)", status, durMs), map[string]string{
			"model":      mdl,
			"status":     status,
			"durationMs": strconv.FormatInt(durMs, 10),
			"audioBytes": strconv.Itoa(len(req.Audio)),
		})
		return nil, err
	}
	selfID := strings.TrimSpace(h.HostID())
	res.DurationMs = durMs
	res.Provider = effectivePrv
	res.RouteIsLocal = true
	if res.RoutePeerID == "" && selfID != "" {
		res.RoutePeerID = selfID
	}
	if res.RoutePeerName == "" && selfID != "" {
		res.RoutePeerName = h.resolveHostDisplayName(selfID)
	}
	if fallbackUsed {
		res.FallbackUsed = true
	}
	h.LogDiag("info", "perf", fmt.Sprintf("voice_asr_perf ok (%dms)", durMs), map[string]string{
		"model":      res.Model,
		"status":     "ok",
		"durationMs": strconv.FormatInt(durMs, 10),
		"audioBytes": strconv.Itoa(len(req.Audio)),
	})
	return res, nil
}

func normalizeVoiceASRLanguage(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || strings.EqualFold(s, "auto") {
		return ""
	}
	s = strings.ReplaceAll(s, "_", "-")
	if idx := strings.IndexByte(s, '-'); idx > 0 {
		s = s[:idx]
	}
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) < 2 || len(s) > 8 {
		return ""
	}
	for _, r := range s {
		if r < 'a' || r > 'z' {
			return ""
		}
	}
	return s
}

func buildVoiceASRPrompt(prompt string, hotwords []string) string {
	p := strings.TrimSpace(prompt)
	cleaned := sanitizeVoicePolishHotwords(hotwords)
	hw := strings.Join(cleaned, ", ")
	var combined string
	switch {
	case p != "" && hw != "":
		combined = p + "\n" + hw
	case p != "":
		combined = p
	default:
		combined = hw
	}
	return truncateRunes(strings.TrimSpace(combined), maxVoiceASRPromptRunes)
}

func sanitizeVoiceASRFilename(name, contentType string) string {
	base := strings.TrimSpace(filepath.Base(name))
	if base == "" || base == "." || base == "/" {
		switch {
		case strings.Contains(strings.ToLower(contentType), "webm"):
			return "audio.webm"
		case strings.Contains(strings.ToLower(contentType), "mp4"), strings.Contains(strings.ToLower(contentType), "m4a"):
			return "audio.m4a"
		case strings.Contains(strings.ToLower(contentType), "ogg"):
			return "audio.ogg"
		case strings.Contains(strings.ToLower(contentType), "mpeg"), strings.Contains(strings.ToLower(contentType), "mp3"):
			return "audio.mp3"
		default:
			return "audio.wav"
		}
	}
	base = strings.NewReplacer("\"", "_", "\r", "", "\n", "").Replace(base)
	return base
}

func normalizeVoiceASRContentType(contentType, filename string) string {
	ct := strings.TrimSpace(contentType)
	if semi := strings.IndexByte(ct, ';'); semi >= 0 {
		ct = strings.TrimSpace(ct[:semi])
	}
	if ct != "" && ct != "application/octet-stream" {
		return ct
	}
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".wav":
		return "audio/wav"
	case ".webm":
		return "audio/webm"
	case ".m4a", ".mp4":
		return "audio/mp4"
	case ".mp3", ".mpeg", ".mpga":
		return "audio/mpeg"
	case ".ogg", ".oga":
		return "audio/ogg"
	case ".flac":
		return "audio/flac"
	default:
		return "audio/wav"
	}
}

func callOpenAITranscription(ctx context.Context, cfg *config.VoiceASRConfig, req VoiceTranscribeRequest, timeoutSec int) (*VoiceTranscribeResult, error) {
	endpoint := NormalizeOpenAITranscriptionEndpoint(cfg.BaseURL)
	if endpoint == "" {
		return nil, ErrVoiceASRNotConfigured
	}
	filename := sanitizeVoiceASRFilename(req.Filename, req.ContentType)
	partContentType := normalizeVoiceASRContentType(req.ContentType, filename)

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)

	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, filename))
	h.Set("Content-Type", partContentType)
	part, err := mw.CreatePart(h)
	if err != nil {
		return nil, fmt.Errorf("create multipart audio part: %w", err)
	}
	if _, err := part.Write(req.Audio); err != nil {
		return nil, fmt.Errorf("write multipart audio: %w", err)
	}
	if model := strings.TrimSpace(cfg.Model); model != "" {
		if err := mw.WriteField("model", model); err != nil {
			return nil, fmt.Errorf("write model field: %w", err)
		}
	}
	normLang := normalizeVoiceASRLanguage(req.Language)
	if normLang != "" {
		if err := mw.WriteField("language", normLang); err != nil {
			return nil, fmt.Errorf("write language field: %w", err)
		}
	}
	if prompt := buildVoiceASRPrompt(req.Prompt, req.Hotwords); prompt != "" {
		if err := mw.WriteField("prompt", prompt); err != nil {
			return nil, fmt.Errorf("write prompt field: %w", err)
		}
	}
	if err := mw.Close(); err != nil {
		return nil, fmt.Errorf("finalize multipart form: %w", err)
	}

	reqCtx, reqCancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	defer reqCancel()
	httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, &body)
	if err != nil {
		return nil, fmt.Errorf("build voice ASR request: %w", err)
	}
	httpReq.Header.Set("Content-Type", mw.FormDataContentType())
	if key := strings.TrimSpace(cfg.APIKey); key != "" {
		httpReq.Header.Set("Authorization", "Bearer "+key)
	}

	resp, err := voiceASRHTTPClient.Do(httpReq)
	if err != nil {
		var netErr net.Error
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(reqCtx.Err(), context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) {
			return nil, fmt.Errorf("%w: %v", ErrVoiceASRTimeout, err)
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%w: %v", ErrVoiceASRHostOffline, err)
	}
	defer resp.Body.Close()

	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, maxVoiceASRRespBytes))
	if err != nil {
		return nil, fmt.Errorf("read voice ASR response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := extractVoiceASRErrorMessage(rawResp)
		if msg == "" {
			msg = http.StatusText(resp.StatusCode)
		}
		return nil, fmt.Errorf("voice ASR HTTP %d: %s", resp.StatusCode, msg)
	}

	text, respLang, err := parseVoiceASRSuccessResponse(rawResp, resp.Header.Get("Content-Type"))
	if err != nil {
		return nil, err
	}
	if respLang == "" {
		respLang = normLang
	}
	return &VoiceTranscribeResult{
		Text:     strings.TrimSpace(text),
		Model:    strings.TrimSpace(cfg.Model),
		Language: respLang,
	}, nil
}

func extractVoiceASRErrorMessage(raw []byte) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return ""
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(trimmed, &obj) == nil {
		if errField, ok := obj["error"]; ok {
			var nested struct {
				Message string `json:"message"`
			}
			if json.Unmarshal(errField, &nested) == nil && strings.TrimSpace(nested.Message) != "" {
				return truncateRunes(strings.TrimSpace(nested.Message), 240)
			}
			var asStr string
			if json.Unmarshal(errField, &asStr) == nil && strings.TrimSpace(asStr) != "" {
				return truncateRunes(strings.TrimSpace(asStr), 240)
			}
		}
		for _, key := range []string{"detail", "message"} {
			if field, ok := obj[key]; ok {
				var asStr string
				if json.Unmarshal(field, &asStr) == nil && strings.TrimSpace(asStr) != "" {
					return truncateRunes(strings.TrimSpace(asStr), 240)
				}
			}
		}
	}
	return truncateRunes(strings.TrimSpace(string(trimmed)), 240)
}

func parseVoiceASRSuccessResponse(raw []byte, contentType string) (string, string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return "", "", nil
	}
	if trimmed[0] == '{' {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(trimmed, &obj); err != nil {
			return "", "", fmt.Errorf("invalid JSON response from voice ASR API: %w", err)
		}
		if errMsg := extractVoiceASRErrorMessage(trimmed); errMsg != "" {
			if _, hasText := obj["text"]; !hasText {
				return "", "", fmt.Errorf("voice ASR API error: %s", errMsg)
			}
		}
		if rawText, ok := obj["text"]; ok {
			var text string
			if err := json.Unmarshal(rawText, &text); err != nil {
				return "", "", fmt.Errorf("invalid text field in voice ASR response: %w", err)
			}
			var lang string
			if rawLang, ok := obj["language"]; ok {
				_ = json.Unmarshal(rawLang, &lang)
			}
			return text, strings.TrimSpace(lang), nil
		}
		return "", "", errors.New("voice ASR JSON response missing 'text' field")
	}
	lower := strings.ToLower(string(trimmed[:min(len(trimmed), 64)]))
	if strings.HasPrefix(lower, "<!doctype") || strings.HasPrefix(lower, "<html") {
		return "", "", errors.New("voice ASR endpoint returned HTML instead of a transcription response")
	}
	ct := strings.ToLower(strings.TrimSpace(contentType))
	if strings.HasPrefix(ct, "text/html") {
		return "", "", errors.New("voice ASR endpoint returned HTML instead of a transcription response")
	}
	// Plain text response (e.g. response_format=text or lightweight local servers).
	return string(trimmed), "", nil
}

// buildSilentWav16kHz builds a valid 16-bit mono 16 kHz RIFF/WAVE payload
// containing numSamples zero-amplitude samples.
func buildSilentWav16kHz(numSamples int) []byte {
	const (
		sampleRate    = 16000
		numChannels   = 1
		bitsPerSample = 16
	)
	if numSamples < 0 {
		numSamples = 0
	}
	dataSize := uint32(numSamples * numChannels * (bitsPerSample / 8))
	byteRate := uint32(sampleRate * numChannels * (bitsPerSample / 8))
	blockAlign := uint16(numChannels * (bitsPerSample / 8))
	buf := make([]byte, 44+dataSize)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], 36+dataSize)
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(buf[22:24], numChannels)
	binary.LittleEndian.PutUint32(buf[24:28], sampleRate)
	binary.LittleEndian.PutUint32(buf[28:32], byteRate)
	binary.LittleEndian.PutUint16(buf[32:34], blockAlign)
	binary.LittleEndian.PutUint16(buf[34:36], bitsPerSample)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], dataSize)
	return buf
}
