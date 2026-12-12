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
	Backend      string                   `json:"backend"`
	Config       RedactedMemoryConfig     `json:"config"`
	DocCount     int                      `json:"docCount"`
	ChunkCount   int                      `json:"chunkCount"`
	Counts       memory.Counts            `json:"counts"`
	Semantic     *memory.SemanticStatus   `json:"semantic,omitempty"`
	LocalEmbed   *memory.LocalEmbedStatus `json:"localEmbed,omitempty"`
	Magpie       *memory.MagpieStatus     `json:"magpie,omitempty"`
	RecentDreams []memory.DreamRecord     `json:"recentDreams,omitempty"`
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
	emb := m.EffectiveEmbedding()
	return memory.Config{
		Coexistence: mapMemoryCoexistence(m),
		Semantic: memory.EmbeddingConfig{
			Enabled:        emb.Enabled,
			Provider:       emb.Provider,
			LocalModel:     emb.LocalModel,
			IdleTimeoutSec: emb.IdleTimeoutSec,
			MirrorURL:      emb.MirrorURL,
			BaseURL:        emb.BaseURL,
			APIKey:         emb.APIKey,
			Model:          emb.Model,
		},
		SnapshotMaxChars: m.EffectiveSnapshotMaxChars(),
		DreamEnabled:     m.DreamEnabled(),
		DreamModel:       m.EffectiveDreamModel(),
		LocalEmbedDir:    localEmbedDir,
	}
}

func (h *Hub) Memory() *memory.Store {
	return h.memory
}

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
	if h.memory == nil || !h.memoryEnabled() {
		return ""
	}
	h.lanesMu.RLock()
	memCfg := h.cfg.Memory
	h.lanesMu.RUnlock()

	maxChars := memCfg.EffectiveSnapshotMaxChars()
	if maxCharsOverride > 0 && maxCharsOverride < maxChars {
		maxChars = maxCharsOverride
	}
	snap, err := h.memory.BuildSnapshot(ctx, memory.SnapshotOpts{
		BotID:           bot.ID,
		Harness:         bot.Harness,
		PrivateSessions: bot.PrivateSessions,
		Coexistence:     mapMemoryCoexistence(memCfg),
		MaxChars:        maxChars,
	})
	if err != nil {
		log.Printf("[memory] build snapshot for %s failed: %v", bot.ID, err)
		return ""
	}
	return snap
}

func ownerBotFromMemoryPath(rawPath string) string {
	p := filepath.ToSlash(strings.TrimSpace(rawPath))
	p = strings.TrimPrefix(p, "./")
	p = strings.TrimPrefix(p, "workspaces/")
	cleaned := filepath.ToSlash(filepath.Clean(p))
	cleaned = strings.TrimPrefix(cleaned, "./")
	cleaned = strings.TrimPrefix(cleaned, "workspaces/")
	parts := strings.Split(cleaned, "/")
	if len(parts) < 2 {
		return ""
	}
	head := strings.TrimSpace(parts[0])
	switch head {
	case "", "_shared", "memory", "items", "daily", "dreams", "MEMORY.md", ".", "..":
		return ""
	default:
		return head
	}
}

func (h *Hub) MemorySearch(ctx context.Context, callerBotID string, opts memory.SearchOpts) (*memory.ListResponse, error) {
	if h.memory == nil {
		return &memory.ListResponse{
			Backend:   memory.BackendPebble,
			Installed: true,
			Available: false,
			Error:     "memory store unavailable",
			Items:     []memory.Item{},
		}, nil
	}
	callerBotID = strings.TrimSpace(callerBotID)
	opts.BotID = strings.TrimSpace(opts.BotID)
	if opts.BotID != "" && opts.BotID != "*" {
		if _, ok := h.GetBot(opts.BotID); !ok {
			return nil, fmt.Errorf("bot %q not found: %w", opts.BotID, ErrBotNotFound)
		}
		if h.isPrivateFor(opts.BotID, callerBotID) {
			return nil, fmt.Errorf("%w: bot %q memory is private", ErrForbidden, opts.BotID)
		}
	}
	opts.ExcludedBotIDs = append(opts.ExcludedBotIDs, h.privateBotIDsExcept(callerBotID)...)
	return h.memory.Search(ctx, opts)
}

func (h *Hub) memoryItemOwnerBot(ctx context.Context, id string) string {
	id = strings.TrimSpace(id)
	if id == "" || h.store == nil || h.store.DB() == nil {
		return ""
	}
	if h.memory != nil {
		_, _ = h.memory.SyncFromDisk(ctx)
	}
	var botID string
	_ = h.store.DB().QueryRowContext(ctx, `SELECT bot_id FROM memory_docs WHERE doc_id = ? LIMIT 1`, id).Scan(&botID)
	return strings.TrimSpace(botID)
}

func (h *Hub) MemoryGet(ctx context.Context, callerBotID string, opts memory.GetOpts) (*memory.GetResult, error) {
	if h.memory == nil {
		return nil, errors.New("memory store unavailable")
	}
	callerBotID = strings.TrimSpace(callerBotID)
	opts.BotID = strings.TrimSpace(opts.BotID)
	if opts.BotID != "" {
		if _, ok := h.GetBot(opts.BotID); !ok {
			return nil, fmt.Errorf("bot %q not found: %w", opts.BotID, ErrBotNotFound)
		}
		if h.isPrivateFor(opts.BotID, callerBotID) {
			return nil, fmt.Errorf("%w: bot %q memory is private", ErrForbidden, opts.BotID)
		}
	}
	if owner := ownerBotFromMemoryPath(opts.Path); owner != "" && h.isPrivateFor(owner, callerBotID) {
		return nil, fmt.Errorf("%w: bot %q memory is private", ErrForbidden, owner)
	}
	if id := strings.TrimSpace(opts.ID); id != "" {
		if owner := h.memoryItemOwnerBot(ctx, id); owner != "" && h.isPrivateFor(owner, callerBotID) {
			return nil, fmt.Errorf("%w: bot %q memory is private", ErrForbidden, owner)
		}
	}
	res, err := h.memory.Get(ctx, opts)
	if err != nil {
		return nil, err
	}
	if res.Item != nil && res.Item.BotID != "" && h.isPrivateFor(res.Item.BotID, callerBotID) {
		return nil, fmt.Errorf("%w: bot %q memory is private", ErrForbidden, res.Item.BotID)
	}
	if owner := ownerBotFromMemoryPath(res.Path); owner != "" && h.isPrivateFor(owner, callerBotID) {
		return nil, fmt.Errorf("%w: bot %q memory is private", ErrForbidden, owner)
	}
	return res, nil
}

func (h *Hub) MemorySave(ctx context.Context, callerBotID string, req MemorySaveRequest) (*memory.SaveResult, error) {
	if h.memory == nil {
		return nil, errors.New("memory store unavailable")
	}
	callerBotID = strings.TrimSpace(callerBotID)
	req.BotID = strings.TrimSpace(req.BotID)
	if req.BotID != "" {
		if _, ok := h.GetBot(req.BotID); !ok {
			return nil, fmt.Errorf("bot %q not found: %w", req.BotID, ErrBotNotFound)
		}
		if h.isPrivateFor(req.BotID, callerBotID) {
			return nil, fmt.Errorf("%w: bot %q memory is private", ErrForbidden, req.BotID)
		}
	}
	if id := strings.TrimSpace(req.ID); id != "" {
		if owner := h.memoryItemOwnerBot(ctx, id); owner != "" && h.isPrivateFor(owner, callerBotID) {
			return nil, fmt.Errorf("%w: bot %q memory is private", ErrForbidden, owner)
		}
	}
	supersedes := strings.TrimSpace(req.Supersedes)
	if supersedes != "" {
		if owner := h.memoryItemOwnerBot(ctx, supersedes); owner != "" && h.isPrivateFor(owner, callerBotID) {
			return nil, fmt.Errorf("%w: bot %q memory is private", ErrForbidden, owner)
		}
	}

	saved, err := h.memory.Save(ctx, req.SaveReq)
	if err != nil {
		return nil, err
	}
	if supersedes != "" && saved != nil && saved.Item.ID != "" && saved.Item.ID != supersedes {
		status := memory.StatusSuperseded
		supBy := saved.Item.ID
		validUntil := time.Now().UTC().Format(time.RFC3339)
		_, _ = h.memory.Patch(ctx, supersedes, memory.PatchReq{
			Status:       &status,
			SupersededBy: &supBy,
			ValidUntil:   &validUntil,
		})
	}
	return saved, nil
}

func (h *Hub) MemoryPatch(ctx context.Context, callerBotID, id string, req memory.PatchReq) (*memory.Item, error) {
	if h.memory == nil {
		return nil, errors.New("memory store unavailable")
	}
	if owner := h.memoryItemOwnerBot(ctx, id); owner != "" && h.isPrivateFor(owner, strings.TrimSpace(callerBotID)) {
		return nil, fmt.Errorf("%w: bot %q memory is private", ErrForbidden, owner)
	}
	return h.memory.Patch(ctx, id, req)
}

func (h *Hub) MemoryForget(ctx context.Context, callerBotID, id string, opts memory.ForgetOpts) (*memory.ForgetResult, error) {
	if h.memory == nil {
		return nil, errors.New("memory store unavailable")
	}
	if owner := h.memoryItemOwnerBot(ctx, id); owner != "" && h.isPrivateFor(owner, strings.TrimSpace(callerBotID)) {
		return nil, fmt.Errorf("%w: bot %q memory is private", ErrForbidden, owner)
	}
	return h.memory.Forget(ctx, id, opts)
}

func (h *Hub) MemoryReadIndex(ctx context.Context, callerBotID, scope, botID string) (*memory.IndexDoc, error) {
	if h.memory == nil {
		return nil, errors.New("memory store unavailable")
	}
	botID = strings.TrimSpace(botID)
	if botID != "" {
		if _, ok := h.GetBot(botID); !ok {
			return nil, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
		}
		if h.isPrivateFor(botID, strings.TrimSpace(callerBotID)) {
			return nil, fmt.Errorf("%w: bot %q memory is private", ErrForbidden, botID)
		}
	}
	return h.memory.ReadIndex(ctx, scope, botID)
}

func (h *Hub) MemoryWriteIndex(ctx context.Context, callerBotID, scope, botID, content string) (*memory.IndexDoc, error) {
	if h.memory == nil {
		return nil, errors.New("memory store unavailable")
	}
	botID = strings.TrimSpace(botID)
	if botID != "" {
		if _, ok := h.GetBot(botID); !ok {
			return nil, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
		}
		if h.isPrivateFor(botID, strings.TrimSpace(callerBotID)) {
			return nil, fmt.Errorf("%w: bot %q memory is private", ErrForbidden, botID)
		}
	}
	return h.memory.WriteIndex(ctx, scope, botID, content)
}

func (h *Hub) MemoryStatus(ctx context.Context, callerBotID, botID string) (*MemoryStatusResponse, error) {
	if h.memory == nil {
		return nil, errors.New("memory store unavailable")
	}
	callerBotID = strings.TrimSpace(callerBotID)
	botID = strings.TrimSpace(botID)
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
	counts := st.Counts
	recent := st.RecentDreams
	if botID != "" {
		if list, err := h.memory.Search(ctx, memory.SearchOpts{
			Scope: memory.ScopeBot,
			BotID: botID,
			Limit: 1,
		}); err == nil && list != nil {
			counts = list.Counts
		}
		filtered := make([]memory.DreamRecord, 0, len(recent))
		for _, rec := range recent {
			if rec.BotID == botID {
				filtered = append(filtered, rec)
			}
		}
		recent = filtered
	} else if callerBotID != "" {
		excluded := h.privateBotIDsExcept(callerBotID)
		if len(excluded) > 0 {
			if list, err := h.memory.Search(ctx, memory.SearchOpts{
				Scope:          memory.ScopeAll,
				ExcludedBotIDs: excluded,
				Limit:          1,
			}); err == nil && list != nil {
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
	return &MemoryStatusResponse{
		Backend:      st.Backend,
		Config:       h.MemoryConfig(),
		DocCount:     st.DocCount,
		ChunkCount:   st.ChunkCount,
		Counts:       counts,
		Semantic:     st.Semantic,
		LocalEmbed:   localEmbed,
		Magpie:       st.Magpie,
		RecentDreams: recent,
	}, nil
}

func (h *Hub) LocalEmbedStatus() memory.LocalEmbedStatus {
	if h == nil || h.memory == nil || h.memory.LocalLlama() == nil {
		return memory.LocalEmbedStatus{
			IdleTimeoutSec: config.DefaultMemoryEmbedIdleSec,
			Models:         []memory.LocalEmbedModelInfo{},
		}
	}
	h.lanesMu.RLock()
	emb := h.cfg.Memory.EffectiveEmbedding()
	h.lanesMu.RUnlock()
	activeModel := ""
	if emb.Enabled && emb.Provider == config.MemoryEmbedProviderLocal {
		activeModel = emb.LocalModel
	}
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
		if installErr != nil || !activate {
			return
		}
		enabled := true
		provider := config.MemoryEmbedProviderLocal
		patch := MemoryConfigPatch{
			Embedding: &MemoryEmbedConfigPatch{
				Enabled:    &enabled,
				Provider:   &provider,
				LocalModel: &installedModel,
			},
		}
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
	st, err := h.memory.LocalLlama().Uninstall(modelID, removeRuntime)
	if err != nil {
		return st, err
	}
	h.lanesMu.RLock()
	emb := h.cfg.Memory.EffectiveEmbedding()
	h.lanesMu.RUnlock()
	normID := strings.ToLower(strings.TrimSpace(modelID))
	if emb.Enabled && emb.Provider == config.MemoryEmbedProviderLocal &&
		(removeRuntime || normID == "" || normID == emb.LocalModel || !h.memory.LocalLlama().IsModelInstalled(emb.LocalModel)) {
		disabled := false
		_ = h.SetMemoryConfig(MemoryConfigPatch{
			Embedding: &MemoryEmbedConfigPatch{Enabled: &disabled},
		})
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
	opts.BotID = strings.TrimSpace(opts.BotID)
	if opts.BotID != "" {
		if _, ok := h.GetBot(opts.BotID); !ok {
			return nil, fmt.Errorf("bot %q not found: %w", opts.BotID, ErrBotNotFound)
		}
	}
	return h.memory.ImportFromMagpie(ctx, opts)
}
