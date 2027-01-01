package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/memory"
	"context"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"time"
)

type MemoryStatusResponse struct {
	Backend         string                          `json:"backend"`
	Config          RedactedMemoryConfig            `json:"config"`
	DocCount        int                             `json:"docCount"`
	ChunkCount      int                             `json:"chunkCount"`
	Counts          memory.Counts                   `json:"counts"`
	Semantic        *memory.SemanticStatus          `json:"semantic,omitempty"`
	LocalEmbed      *memory.LocalEmbedStatus        `json:"localEmbed,omitempty"`
	Magpie          *memory.MagpieStatus            `json:"magpie,omitempty"`
	RecentDreams    []memory.DreamRecord            `json:"recentDreams,omitempty"`
	SearchCache     *memory.SearchCacheStatsSnapshot `json:"searchCache,omitempty"`
	SearchTelemetry *memory.SearchTelemetrySnapshot  `json:"searchTelemetry,omitempty"`
}
type MemorySaveRequest struct {
	memory.SaveReq
	Supersedes string `json:"supersedes,omitempty"`
}

func resolveWorkspacesDir(cfg *config.HubConfig) string {
	if cfg == nil {
		return ""
	}
	if s := strings.TrimSpace(cfg.SharedDir); s != "" {
		return filepath.Dir(s)
	}
	if r := strings.TrimSpace(cfg.ProjectRoot); r != "" {
		return filepath.Join(r, "workspaces")
	}
	if len(cfg.Bots) > 0 && strings.TrimSpace(cfg.Bots[0].Workspace) != "" {
		return filepath.Dir(strings.TrimSpace(cfg.Bots[0].Workspace))
	}
	return ""
}
func mapMemoryCoexistence(m *config.MemoryConfig) string {
	if m.EffectiveCoexistence() == config.MemoryCoexistenceIsolated {
		return memory.CoexistenceIsolated
	}
	return memory.CoexistenceAuto
}
func buildMemoryEngineConfig(m *config.MemoryConfig, localEmbedDir string) memory.Config {
	return buildMemoryEngineConfigWithDreamLabel(m, localEmbedDir, "")
}
func buildMemoryEngineConfigWithDreamLabel(m *config.MemoryConfig, localEmbedDir, effectiveDreamLabel string) memory.Config {
	emb, dreamModel := m.EffectiveEmbedding(), strings.TrimSpace(effectiveDreamLabel)
	zzIf(dreamModel == "", func() { dreamModel = m.EffectiveDreamModel() })
	return memory.Config{
		Coexistence: mapMemoryCoexistence(m),
		Semantic: memory.EmbeddingConfig{
			Enabled:        emb.Enabled,
			Provider:       emb.Provider,
			LocalModel:     emb.LocalModel,
			PreferredHost:  strings.TrimSpace(emb.PreferredHost),
			OwnerHostID:    strings.TrimSpace(emb.OwnerHostID),
			IdleTimeoutSec: emb.IdleTimeoutSec,
			MirrorURL:      emb.MirrorURL,
			BaseURL:        emb.BaseURL,
			APIKey:         emb.APIKey,
			Model:          emb.Model,
		},
		SnapshotMaxChars: m.EffectiveSnapshotMaxChars(),
		DreamEnabled:     m.DreamEnabled(),
		DreamModel:       dreamModel,
		LocalEmbedDir:    localEmbedDir,
	}
}
func (h *Hub) buildMemoryEngineConfigResolved(m *config.MemoryConfig, localEmbedDir, effectiveDreamLabel string) memory.Config {
	cfg := buildMemoryEngineConfigWithDreamLabel(m, localEmbedDir, effectiveDreamLabel)
	emb := m.EffectiveEmbedding()
	if h != nil {
		cfg.Semantic.APIKey = h.ResolveConfigAPIKey(emb.APIKey, emb.APIKeyVaultRef)
		// Overlay strictly host-local embedding preferences (idle timeout, mirror URL,
		// and host-local custom endpoint when enabled on this host).
		if h.cfg != nil && h.cfg.Node != nil && h.cfg.Node.LocalEmbed != nil {
			le := h.cfg.Node.LocalEmbed
			if le.IdleTimeoutSec > 0 {
				cfg.Semantic.IdleTimeoutSec = le.IdleTimeoutSec
			}
			if strings.TrimSpace(le.MirrorURL) != "" {
				cfg.Semantic.MirrorURL = strings.TrimSpace(le.MirrorURL)
			}
			if le.IsActive() && strings.TrimSpace(cfg.Semantic.BaseURL) == "" {
				cfg.Semantic.BaseURL = strings.TrimSpace(le.BaseURL)
				if strings.TrimSpace(le.Model) != "" {
					cfg.Semantic.Model = strings.TrimSpace(le.Model)
				}
				if k := h.ResolveConfigAPIKey(le.APIKey, le.APIKeyVaultRef); k != "" {
					cfg.Semantic.APIKey = k
				}
			}
		}
	}
	return cfg
}
func (h *Hub) Memory() *memory.Store { return h.memory }
func (h *Hub) memoryEnabled() bool {
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	if h.cfg == nil {
		return true
	}
	return h.cfg.Memory.IsEnabled()
}
func (h *Hub) memoryDreamEnabled() bool {
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	if h.cfg == nil {
		return false
	}
	return h.cfg.Memory.DreamEnabled()
}
func (h *Hub) memoryDisableClaudeAutoMemory() bool {
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	if h.cfg == nil {
		return true
	}
	return h.cfg.Memory.ShouldDisableClaudeAutoMemory()
}
func (h *Hub) memorySnapshotMaxChars() int {
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	if h.cfg == nil {
		return config.DefaultMemorySnapshotMaxChars
	}
	return h.cfg.Memory.EffectiveSnapshotMaxChars()
}
func (h *Hub) buildMemorySnapshot(ctx context.Context, bot config.BotConfig, maxCharsOverride int) string {
	projID := ""
	if eff := strings.TrimSpace(h.EffectiveBotProjectTarget(bot.ID)); eff != "" {
		projID, _ = config.ParseProjectTarget(eff)
	}
	return h.buildMemorySnapshotForProject(ctx, bot, projID, maxCharsOverride)
}
func (h *Hub) buildMemorySnapshotForProject(ctx context.Context, bot config.BotConfig, projectID string, maxCharsOverride int) string {
	if h.memory == nil || !h.memoryEnabled() {
		return ""
	}
	projectID = strings.TrimSpace(projectID)
	if projectID != "" && !bot.CanAccessProject(projectID) {
		projectID = ""
	}
	h.lanesMu.RLock()
	memCfg := h.cfg.Memory
	h.lanesMu.RUnlock()
	maxChars := memCfg.EffectiveSnapshotMaxChars()
	zzIf(maxCharsOverride > 0 && maxCharsOverride < maxChars, func() { maxChars = maxCharsOverride })
	snap, err := h.memory.BuildSnapshot(ctx, memory.SnapshotOpts{BotID: bot.ID, ProjectID: projectID, Harness: bot.Harness, PrivateSessions: bot.PrivateSessions, Coexistence: mapMemoryCoexistence(memCfg), MaxChars: maxChars})
	if err != nil {
		log.Printf("[memory] build snapshot for %s (project=%q) failed: %v", bot.ID, projectID, err)
		return ""
	}
	return snap
}
func (h *Hub) buildProjectMemorySnapshot(ctx context.Context, bot config.BotConfig, projectID string, maxCharsOverride int) string {
	if projectID = strings.TrimSpace(projectID); h.memory == nil || !h.memoryEnabled() || projectID == "" || !bot.CanAccessProject(projectID) {
		return ""
	}
	h.lanesMu.RLock()
	memCfg := h.cfg.Memory
	h.lanesMu.RUnlock()
	maxChars := memCfg.EffectiveSnapshotMaxChars()
	zzIf(maxCharsOverride > 0 && maxCharsOverride < maxChars, func() { maxChars = maxCharsOverride })
	snap, err := h.memory.BuildSnapshot(ctx, memory.SnapshotOpts{ProjectID: projectID, Harness: bot.Harness, PrivateSessions: bot.PrivateSessions, Coexistence: mapMemoryCoexistence(memCfg), MaxChars: maxChars})
	if err != nil {
		log.Printf("[memory] build project snapshot for %s (%s) failed: %v", bot.ID, projectID, err)
		return ""
	}
	return snap
}
func ownerProjectFromMemoryPath(rawPath string) string {
	p := filepath.ToSlash(strings.TrimSpace(rawPath))
	p = strings.TrimPrefix(p, "./")
	p = strings.TrimPrefix(p, "workspaces/")
	cleaned := filepath.ToSlash(filepath.Clean(p))
	cleaned = strings.TrimPrefix(cleaned, "./")
	cleaned = strings.TrimPrefix(cleaned, "workspaces/")
	s0, rest, ok := strings.Cut(cleaned, "/")
	if !ok || s0 != "_shared" {
		return ""
	}
	s1, rest, ok := strings.Cut(rest, "/")
	if !ok || s1 != "projects" {
		return ""
	}
	s2, rest, ok := strings.Cut(rest, "/")
	if !ok {
		return ""
	}
	s3, _, _ := strings.Cut(rest, "/")
	if s3 == "memory" {
		return strings.TrimSpace(s2)
	}
	return ""
}
func (h *Hub) checkCallerProjectAccess(callerBotID, projectID string) error {
	callerBotID, projectID = strings.TrimSpace(callerBotID), strings.TrimSpace(projectID)
	if callerBotID == "" || projectID == "" || projectID == "*" {
		return nil
	}
	if bot, ok := h.GetBot(callerBotID); ok && !bot.CanAccessProject(projectID) {
		return fmt.Errorf("%w: bot %q cannot access project %q memory", ErrForbidden, callerBotID, projectID)
	}
	return nil
}
func (h *Hub) callerProjectACL(callerBotID string) (bool, []string) {
	if callerBotID = strings.TrimSpace(callerBotID); callerBotID == "" {
		return false, nil
	}
	bot, ok := h.GetBot(callerBotID)
	if !ok || len(bot.AllowedProjects) == 0 {
		return false, nil
	}
	return true, config.CloneAllowedProjects(bot.AllowedProjects)
}
func ownerBotFromMemoryPath(rawPath string) string {
	p := filepath.ToSlash(strings.TrimSpace(rawPath))
	p = strings.TrimPrefix(p, "./")
	p = strings.TrimPrefix(p, "workspaces/")
	cleaned := filepath.ToSlash(filepath.Clean(p))
	cleaned = strings.TrimPrefix(cleaned, "./")
	cleaned = strings.TrimPrefix(cleaned, "workspaces/")
	head, _, ok := strings.Cut(cleaned, "/")
	if !ok {
		return ""
	}
	head = strings.TrimSpace(head)
	switch head {
	case "", "_shared", "memory", "items", "daily", "dreams", "MEMORY.md", ".", "..":
		return ""
	default:
		return head
	}
}
func (h *Hub) MemorySearch(ctx context.Context, callerBotID string, opts memory.SearchOpts) (*memory.ListResponse, error) {
	if h.memory == nil {
		return &memory.ListResponse{Backend: memory.BackendPebble, Installed: true, Available: false, Error: "memory store unavailable", Items: []memory.Item{}}, nil
	}
	callerBotID = strings.TrimSpace(callerBotID)
	opts.BotID = strings.TrimSpace(opts.BotID)
	if opts.ProjectID = strings.TrimSpace(opts.ProjectID); opts.BotID != "" && opts.BotID != "*" {
		if _, ok := h.GetBot(opts.BotID); !ok {
			return nil, fmt.Errorf("bot %q not found: %w", opts.BotID, ErrBotNotFound)
		}
		if h.isPrivateFor(opts.BotID, callerBotID) {
			return nil, fmt.Errorf("%w: bot %q memory is private", ErrForbidden, opts.BotID)
		}
	}
	if err := h.checkCallerProjectAccess(callerBotID, opts.ProjectID); err != nil {
		return nil, err
	}
	if restricted, allowed := h.callerProjectACL(callerBotID); restricted {
		opts.ProjectACLRestricted, opts.AllowedProjects = true, allowed
	}
	opts.ExcludedBotIDs = append(opts.ExcludedBotIDs, h.privateBotIDsExcept(callerBotID)...)
	res, err := h.memory.Search(ctx, opts)
	zzIf(err == nil && res != nil && res.Semantic != nil, func() { h.enrichSemanticMeshStatus(ctx, res.Semantic) })
	return res, err
}
func (h *Hub) memoryItemOwner(ctx context.Context, id string) (botID, projectID string) {
	if id = strings.TrimSpace(id); id == "" || h.store == nil || h.store.DB() == nil {
		return "", ""
	}
	zzIf(h.memory != nil, func() { _, _ = h.memory.SyncFromDisk(ctx) })
	_ = h.store.DB().QueryRowContext(ctx, `SELECT bot_id, project_id FROM memory_docs WHERE doc_id = ? LIMIT 1`, id).Scan(&botID, &projectID)
	return strings.TrimSpace(botID), strings.TrimSpace(projectID)
}
func (h *Hub) MemoryGet(ctx context.Context, callerBotID string, opts memory.GetOpts) (*memory.GetResult, error) {
	if h.memory == nil {
		return nil, errors.New("memory store unavailable")
	}
	callerBotID = strings.TrimSpace(callerBotID)
	opts.BotID = strings.TrimSpace(opts.BotID)
	if opts.ProjectID = strings.TrimSpace(opts.ProjectID); opts.BotID != "" {
		if _, ok := h.GetBot(opts.BotID); !ok {
			return nil, fmt.Errorf("bot %q not found: %w", opts.BotID, ErrBotNotFound)
		}
		if h.isPrivateFor(opts.BotID, callerBotID) {
			return nil, fmt.Errorf("%w: bot %q memory is private", ErrForbidden, opts.BotID)
		}
	}
	if err := h.checkCallerProjectAccess(callerBotID, opts.ProjectID); err != nil {
		return nil, err
	}
	if owner := ownerBotFromMemoryPath(opts.Path); owner != "" && h.isPrivateFor(owner, callerBotID) {
		return nil, fmt.Errorf("%w: bot %q memory is private", ErrForbidden, owner)
	}
	if ownerProj := ownerProjectFromMemoryPath(opts.Path); ownerProj != "" {
		if err := h.checkCallerProjectAccess(callerBotID, ownerProj); err != nil {
			return nil, err
		}
	}
	if id := strings.TrimSpace(opts.ID); id != "" {
		ownerBot, ownerProj := h.memoryItemOwner(ctx, id)
		if ownerBot != "" && h.isPrivateFor(ownerBot, callerBotID) {
			return nil, fmt.Errorf("%w: bot %q memory is private", ErrForbidden, ownerBot)
		}
		if err := h.checkCallerProjectAccess(callerBotID, ownerProj); err != nil {
			return nil, err
		}
	}
	res, err := h.memory.Get(ctx, opts)
	if err != nil {
		return nil, err
	}
	if res.Item != nil {
		if res.Item.BotID != "" && h.isPrivateFor(res.Item.BotID, callerBotID) {
			return nil, fmt.Errorf("%w: bot %q memory is private", ErrForbidden, res.Item.BotID)
		}
		if err := h.checkCallerProjectAccess(callerBotID, res.Item.ProjectID); err != nil {
			return nil, err
		}
	}
	if owner := ownerBotFromMemoryPath(res.Path); owner != "" && h.isPrivateFor(owner, callerBotID) {
		return nil, fmt.Errorf("%w: bot %q memory is private", ErrForbidden, owner)
	}
	if ownerProj := ownerProjectFromMemoryPath(res.Path); ownerProj != "" {
		if err := h.checkCallerProjectAccess(callerBotID, ownerProj); err != nil {
			return nil, err
		}
	}
	return res, nil
}
func (h *Hub) MemorySave(ctx context.Context, callerBotID string, req MemorySaveRequest) (*memory.SaveResult, error) {
	if h.memory == nil {
		return nil, errors.New("memory store unavailable")
	}
	callerBotID = strings.TrimSpace(callerBotID)
	req.BotID = strings.TrimSpace(req.BotID)
	if req.ProjectID = strings.TrimSpace(req.ProjectID); req.BotID != "" {
		if _, ok := h.GetBot(req.BotID); !ok {
			return nil, fmt.Errorf("bot %q not found: %w", req.BotID, ErrBotNotFound)
		}
		if h.isPrivateFor(req.BotID, callerBotID) {
			return nil, fmt.Errorf("%w: bot %q memory is private", ErrForbidden, req.BotID)
		}
	}
	if err := h.checkCallerProjectAccess(callerBotID, req.ProjectID); err != nil {
		return nil, err
	}
	if id := strings.TrimSpace(req.ID); id != "" {
		ownerBot, ownerProj := h.memoryItemOwner(ctx, id)
		if ownerBot != "" && h.isPrivateFor(ownerBot, callerBotID) {
			return nil, fmt.Errorf("%w: bot %q memory is private", ErrForbidden, ownerBot)
		}
		if err := h.checkCallerProjectAccess(callerBotID, ownerProj); err != nil {
			return nil, err
		}
	}
	supersedes := strings.TrimSpace(req.Supersedes)
	if supersedes != "" {
		ownerBot, ownerProj := h.memoryItemOwner(ctx, supersedes)
		if ownerBot != "" && h.isPrivateFor(ownerBot, callerBotID) {
			return nil, fmt.Errorf("%w: bot %q memory is private", ErrForbidden, ownerBot)
		}
		if err := h.checkCallerProjectAccess(callerBotID, ownerProj); err != nil {
			return nil, err
		}
	}
	saved, err := h.memory.Save(ctx, req.SaveReq)
	if err != nil {
		return nil, err
	}
	if supersedes != "" && saved != nil && saved.Item.ID != "" && saved.Item.ID != supersedes {
		status, supBy, validUntil := memory.StatusSuperseded, saved.Item.ID, time.Now().UTC().Format(time.RFC3339)
		_, _ = h.memory.Patch(ctx, supersedes, memory.PatchReq{Status: &status, SupersededBy: &supBy, ValidUntil: &validUntil})
	}
	return saved, nil
}
func (h *Hub) MemoryItemOwnerBot(ctx context.Context, id string) string {
	ownerBot, _ := h.memoryItemOwner(ctx, id)
	return ownerBot
}
func (h *Hub) MemoryPatch(ctx context.Context, callerBotID, id string, req memory.PatchReq) (*memory.Item, error) {
	if h.memory == nil {
		return nil, errors.New("memory store unavailable")
	}
	ownerBot, ownerProj := h.memoryItemOwner(ctx, id)
	if ownerBot != "" && h.isPrivateFor(ownerBot, strings.TrimSpace(callerBotID)) {
		return nil, fmt.Errorf("%w: bot %q memory is private", ErrForbidden, ownerBot)
	}
	if err := h.checkCallerProjectAccess(callerBotID, ownerProj); err != nil {
		return nil, err
	}
	return h.memory.Patch(ctx, id, req)
}
func (h *Hub) MemoryForget(ctx context.Context, callerBotID, id string, opts memory.ForgetOpts) (*memory.ForgetResult, error) {
	if h.memory == nil {
		return nil, errors.New("memory store unavailable")
	}
	ownerBot, ownerProj := h.memoryItemOwner(ctx, id)
	if ownerBot != "" && h.isPrivateFor(ownerBot, strings.TrimSpace(callerBotID)) {
		return nil, fmt.Errorf("%w: bot %q memory is private", ErrForbidden, ownerBot)
	}
	if err := h.checkCallerProjectAccess(callerBotID, ownerProj); err != nil {
		return nil, err
	}
	return h.memory.Forget(ctx, id, opts)
}
func (h *Hub) SyncMemoryFromDisk(ctx context.Context) error {
	if h == nil || h.memory == nil {
		return nil
	}
	_, err := h.memory.SyncFromDisk(ctx)
	return err
}
func (h *Hub) MemoryReadIndex(ctx context.Context, callerBotID, scope, botID string) (*memory.IndexDoc, error) {
	return h.MemoryReadIndexFor(ctx, callerBotID, scope, botID, "")
}
func (h *Hub) MemoryReadIndexFor(ctx context.Context, callerBotID, scope, botID, projectID string) (*memory.IndexDoc, error) {
	if h.memory == nil {
		return nil, errors.New("memory store unavailable")
	}
	botID, projectID = strings.TrimSpace(botID), strings.TrimSpace(projectID)
	if botID != "" {
		if _, ok := h.GetBot(botID); !ok {
			return nil, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
		}
		if h.isPrivateFor(botID, strings.TrimSpace(callerBotID)) {
			return nil, fmt.Errorf("%w: bot %q memory is private", ErrForbidden, botID)
		}
	}
	if err := h.checkCallerProjectAccess(callerBotID, projectID); err != nil {
		return nil, err
	}
	return h.memory.ReadIndexFor(ctx, scope, botID, projectID)
}
func (h *Hub) MemoryWriteIndex(ctx context.Context, callerBotID, scope, botID, content string) (*memory.IndexDoc, error) {
	return h.MemoryWriteIndexFor(ctx, callerBotID, scope, botID, "", content)
}
func (h *Hub) MemoryWriteIndexFor(ctx context.Context, callerBotID, scope, botID, projectID, content string) (*memory.IndexDoc, error) {
	if h.memory == nil {
		return nil, errors.New("memory store unavailable")
	}
	botID, projectID = strings.TrimSpace(botID), strings.TrimSpace(projectID)
	if botID != "" {
		if _, ok := h.GetBot(botID); !ok {
			return nil, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
		}
		if h.isPrivateFor(botID, strings.TrimSpace(callerBotID)) {
			return nil, fmt.Errorf("%w: bot %q memory is private", ErrForbidden, botID)
		}
	}
	if err := h.checkCallerProjectAccess(callerBotID, projectID); err != nil {
		return nil, err
	}
	return h.memory.WriteIndexFor(ctx, scope, botID, projectID, content)
}
func (h *Hub) MemoryStatus(ctx context.Context, callerBotID, botID string) (*MemoryStatusResponse, error) {
	if h.memory == nil {
		return nil, errors.New("memory store unavailable")
	}
	h.ReconcileMeshEmbeddingPolicy()
	callerBotID, botID = strings.TrimSpace(callerBotID), strings.TrimSpace(botID)
	if botID != "" {
		if _, ok := h.GetBot(botID); !ok {
			return nil, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
		}
		if h.isPrivateFor(botID, callerBotID) {
			return nil, fmt.Errorf("%w: bot %q memory is private", ErrForbidden, botID)
		}
	}
	st, err := h.memory.Status(ctx)
	if err != nil {
		return nil, err
	}
	h.enrichSemanticMeshStatus(ctx, st.Semantic)
	counts, recent := st.Counts, st.RecentDreams
	if botID != "" {
		if list, err := h.memory.Search(ctx, memory.SearchOpts{Scope: memory.ScopeBot, BotID: botID, Limit: 1}); err == nil && list != nil {
			counts = list.Counts
		}
		filtered := make([]memory.DreamRecord, 0, len(recent))
		for _, rec := range recent {
			zzIf(rec.BotID == botID, func() { filtered = append(filtered, rec) })
		}
		recent = filtered
	} else if callerBotID != "" {
		if excluded := h.privateBotIDsExcept(callerBotID); len(excluded) > 0 {
			if list, err := h.memory.Search(ctx, memory.SearchOpts{Scope: memory.ScopeAll, ExcludedBotIDs: excluded, Limit: 1}); err == nil && list != nil {
				counts = list.Counts
			}
			filtered := make([]memory.DreamRecord, 0, len(recent))
			for _, rec := range recent {
				if rec.BotID != "" && h.isPrivateFor(rec.BotID, callerBotID) {
					continue
				}
				filtered = append(filtered, rec)
			}
			recent = filtered
		}
	}
	var localEmbed *memory.LocalEmbedStatus
	if st.Semantic != nil && st.Semantic.Local != nil {
		cp := *st.Semantic.Local
		localEmbed = &cp
	} else if h.memory.LocalLlama() != nil {
		ls := h.LocalEmbedStatus()
		localEmbed = &ls
	}
	scStats := h.memory.SearchCacheStats()
	stTele := h.memory.SearchTelemetry()
	return &MemoryStatusResponse{Backend: st.Backend, Config: h.MemoryConfig(), DocCount: st.DocCount, ChunkCount: st.ChunkCount, Counts: counts, Semantic: st.Semantic, LocalEmbed: localEmbed, Magpie: st.Magpie, RecentDreams: recent, SearchCache: &scStats, SearchTelemetry: &stTele}, nil
}
func (h *Hub) LocalEmbedStatus() memory.LocalEmbedStatus {
	if h == nil || h.memory == nil || h.memory.LocalLlama() == nil {
		return memory.LocalEmbedStatus{IdleTimeoutSec: config.DefaultMemoryEmbedIdleSec, Models: []memory.LocalEmbedModelInfo{}}
	}
	h.lanesMu.RLock()
	emb := h.cfg.Memory.EffectiveEmbedding()
	h.lanesMu.RUnlock()
	activeModel := ""
	zzIf(emb.Enabled && emb.Provider == config.MemoryEmbedProviderLocal, func() { activeModel = emb.LocalModel })
	return h.memory.LocalLlama().Status(activeModel)
}
func (h *Hub) StartLocalEmbedInstall(modelID, mirrorURL string, activate bool) (memory.LocalEmbedStatus, error) {
	if h == nil || h.memory == nil || h.memory.LocalLlama() == nil {
		return memory.LocalEmbedStatus{}, memory.ErrLocalEmbedUnsupported
	}
	if strings.TrimSpace(mirrorURL) == "" {
		h.lanesMu.RLock()
		mirrorURL = h.cfg.Memory.EffectiveEmbedding().MirrorURL
		h.lanesMu.RUnlock()
	}
	return h.memory.LocalLlama().StartInstall(h.bgCtx, modelID, mirrorURL, func(installedModel string, installErr error) {
		if installErr != nil {
			return
		}
		if !activate {
			h.maybeKickMeshBackgroundEmbed()
			h.broadcast(Event{Type: "settings_changed"})
			return
		}
		enabled, provider := true, config.MemoryEmbedProviderLocal
		patch := MemoryConfigPatch{Embedding: &MemoryEmbedConfigPatch{Enabled: &enabled, Provider: &provider, LocalModel: &installedModel}}
		if m := strings.TrimSpace(mirrorURL); m != "" {
			patch.Embedding.MirrorURL = &m
		}
		if err := h.SetMemoryConfig(patch); err != nil {
			log.Printf("[memory] activate local embedding %s failed: %v", installedModel, err)
			return
		}
		syncCtx, cancel := context.WithTimeout(h.bgCtx, 3*time.Minute)
		defer cancel()
		if _, err := h.memory.SyncEmbeddings(syncCtx); err != nil && syncCtx.Err() == nil {
			log.Printf("[memory] initial local embedding sync (%s) failed: %v", installedModel, err)
		}
		h.broadcast(Event{Type: "settings_changed"})
	})
}
func (h *Hub) CancelLocalEmbedInstall() bool {
	if h == nil || h.memory == nil || h.memory.LocalLlama() == nil {
		return false
	}
	return h.memory.LocalLlama().CancelInstall()
}
func (h *Hub) UninstallLocalEmbed(modelID string, removeRuntime bool) (memory.LocalEmbedStatus, error) {
	if h == nil || h.memory == nil || h.memory.LocalLlama() == nil {
		return memory.LocalEmbedStatus{}, memory.ErrLocalEmbedUnsupported
	}
	if st, err := h.memory.LocalLlama().Uninstall(modelID, removeRuntime); err != nil {
		return st, err
	}
	h.lanesMu.RLock()
	emb := h.cfg.Memory.EffectiveEmbedding()
	h.lanesMu.RUnlock()
	if normID := strings.ToLower(strings.TrimSpace(modelID)); emb.Enabled && emb.Provider == config.MemoryEmbedProviderLocal && (removeRuntime || normID == "" || normID == emb.LocalModel || !h.memory.LocalLlama().IsModelInstalled(emb.LocalModel)) {
		if len(h.MeshEmbedCandidates(context.Background(), emb.LocalModel)) == 0 {
			disabled := false
			_ = h.SetMemoryConfig(MemoryConfigPatch{Embedding: &MemoryEmbedConfigPatch{Enabled: &disabled}})
		}
		h.broadcast(Event{Type: "settings_changed"})
	}
	return h.LocalEmbedStatus(), nil
}
func (h *Hub) StopLocalEmbedServer() bool {
	if h == nil || h.memory == nil || h.memory.LocalLlama() == nil {
		return false
	}
	return h.memory.LocalLlama().StopServer()
}
func (h *Hub) MemoryReindex(ctx context.Context) (memory.SyncStats, error) {
	if h.memory == nil {
		return memory.SyncStats{}, errors.New("memory store unavailable")
	}
	return h.memory.Reindex(ctx)
}
func (h *Hub) MemoryImportMagpie(ctx context.Context, opts memory.ImportOpts) (*memory.ImportResult, error) {
	if h.memory == nil {
		return nil, errors.New("memory store unavailable")
	}
	if opts.BotID = strings.TrimSpace(opts.BotID); opts.BotID != "" {
		if _, ok := h.GetBot(opts.BotID); !ok {
			return nil, fmt.Errorf("bot %q not found: %w", opts.BotID, ErrBotNotFound)
		}
	}
	return h.memory.ImportFromMagpie(ctx, opts)
}
