package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const BotTrashRetention = 7 * 24 * time.Hour
const botTrashGCInterval = time.Hour

var (
	ErrCannotDeletePrimaryBot = errors.New("cannot delete the primary bot; assign another primary bot first")
	ErrTrashedBotNotFound     = errors.New("trashed bot not found")
)

type TrashedBotSummary struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Tag             string `json:"tag,omitempty"`
	Description     string `json:"description,omitempty"`
	Avatar          string `json:"avatar,omitempty"`
	Color           string `json:"color,omitempty"`
	Harness         string `json:"harness,omitempty"`
	Model           string `json:"model,omitempty"`
	Workspace       string `json:"workspace,omitempty"`
	PrivateSessions bool   `json:"privateSessions,omitempty"`
	DeletedAt       string `json:"deletedAt"`
	ExpiresAt       string `json:"expiresAt"`
	DeletedBy       string `json:"deletedBy,omitempty"`
	RemainingSec    int64  `json:"remainingSec"`
}

func (h *Hub) isPrimaryBotLocked(botID string) bool {
	if h == nil || h.cfg == nil {
		return false
	}
	id := strings.TrimSpace(botID)
	if id == "" {
		return false
	}
	return h.cfg.EffectivePrimaryBotID() == id
}
func (h *Hub) PrimaryBotID() string {
	if h == nil {
		return ""
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	if h.cfg == nil {
		return ""
	}
	return h.cfg.EffectivePrimaryBotID()
}
func (h *Hub) IsPrimaryBot(botID string) bool {
	id := strings.TrimSpace(botID)
	return id != "" && h.PrimaryBotID() == id
}
func (h *Hub) SetPrimaryBotID(botID string) error {
	if h == nil || h.cfg == nil {
		return errors.New("hub unavailable")
	}
	target := strings.TrimSpace(botID)
	if target == "" {
		return errors.New("primaryBotId is required")
	}
	h.lanesMu.Lock()
	if h.isClosed() {
		h.lanesMu.Unlock()
		return ErrHubClosed
	}
	if _, ok := h.lanes[target]; !ok {
		h.lanesMu.Unlock()
		return fmt.Errorf("bot %q not found: %w", target, ErrBotNotFound)
	}
	prev := h.cfg.EffectivePrimaryBotID()
	if h.cfg.ConfigPath != "" {
		if err := h.cfgPersist.updateRawSync(h.cfg, func(raw *config.HubConfig) error {
			raw.PrimaryBotID = target
			return nil
		}); err != nil {
			h.lanesMu.Unlock()
			return fmt.Errorf("save config: %w", err)
		}
	}
	h.cfg.PrimaryBotID = target
	var affectedSnaps []botLaneSnapshot
	if prev != "" && prev != target {
		if lane, ok := h.lanes[prev]; ok {
			affectedSnaps = append(affectedSnaps, h.snapshotLaneLocked(lane))
		}
	}
	if lane, ok := h.lanes[target]; ok {
		affectedSnaps = append(affectedSnaps, h.snapshotLaneLocked(lane))
	}
	h.lanesMu.Unlock()
	if h.store != nil {
		nowStr := time.Now().UTC().Format(state.FixedWidthUTCFormat)
		_, _ = h.store.UpdatePortableMeta(func(meta *state.PortableMetaState) error {
			meta.PrimaryBotID, meta.PrimaryBotUpdatedAt = target, nowStr
			return nil
		})
	}
	for _, snap := range affectedSnaps {
		h.InvalidateBotStatusCache(snap.bot.ID)
		st := h.buildBotStatus(snap)
		h.broadcast(Event{Type: "bot_status", BotID: st.ID, Payload: st})
	}
	h.notifyLocalSyncChange("portable", "")
	return nil
}
func (h *Hub) canBotManageBotsNow(botID string) bool {
	if h == nil {
		return false
	}
	id := strings.TrimSpace(botID)
	if id == "" {
		return false
	}
	h.lanesMu.RLock()
	ok := h.isPrimaryBotLocked(id)
	h.lanesMu.RUnlock()
	return ok
}
func isPrimaryBotManageSource(opts SendOptions) bool {
	if !isUserDirectSource(opts) || opts.Hop > 0 {
		return false
	}
	return strings.ToLower(strings.TrimSpace(opts.Source)) != "desktop_task"
}
func (h *Hub) clearBotDirectUserTurn(botID string) {
	if h == nil {
		return
	}
	id := strings.TrimSpace(botID)
	if id == "" {
		return
	}
	h.lanesMu.RLock()
	lane := h.lanes[id]
	h.lanesMu.RUnlock()
	if lane != nil {
		lane.directUserTurn.Store(false)
	}
}
func summarizeTrashedBot(rec state.TrashedBotRecord, now time.Time) (TrashedBotSummary, config.BotConfig, error) {
	var b config.BotConfig
	if err := json.Unmarshal([]byte(rec.BotJSON), &b); err != nil {
		return TrashedBotSummary{}, config.BotConfig{}, err
	}
	if strings.TrimSpace(b.ID) == "" {
		b.ID = rec.ID
	}
	if strings.TrimSpace(b.Name) == "" {
		b.Name = b.ID
	}
	var remSec int64
	if exp, err := time.Parse(time.RFC3339Nano, rec.ExpiresAt); err == nil {
		if d := exp.Sub(now); d > 0 {
			remSec = int64(d.Seconds())
		}
	}
	return TrashedBotSummary{ID: b.ID, Name: b.Name, Tag: b.Tag, Description: b.Description, Avatar: b.Avatar, Color: b.Color, Harness: b.Harness, Model: b.Model, Workspace: b.Workspace, PrivateSessions: b.PrivateSessions, DeletedAt: rec.DeletedAt, ExpiresAt: rec.ExpiresAt, DeletedBy: rec.DeletedBy, RemainingSec: remSec}, b, nil
}
func (h *Hub) DeleteBotWithActor(botID, deletedBy string) error {
	h.lanesMu.Lock()
	lane, ok := h.lanes[botID]
	if !ok {
		h.lanesMu.Unlock()
		return fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
	}
	if len(h.order) <= 1 {
		h.lanesMu.Unlock()
		return errors.New("at least one bot is required")
	}
	if h.isPrimaryBotLocked(botID) {
		h.lanesMu.Unlock()
		return ErrCannotDeletePrimaryBot
	}
	rawBotSnapshot, pinnedChanged, nextPinned := lane.bot, false, make([]string, 0, len(h.cfg.PinnedBots))
	for _, pid := range h.cfg.PinnedBots {
		if pid == botID {
			pinnedChanged = true
			continue
		}
		nextPinned = append(nextPinned, pid)
	}
	nextPinnedAt := strings.TrimSpace(h.cfg.PinnedBotsUpdatedAt)
	if pinnedChanged {
		now := time.Now().UTC()
		if prevTime, ok := parseMeshScheduleTime(nextPinnedAt); ok && !now.After(prevTime) {
			now = prevTime.Add(time.Nanosecond)
		}
		nextPinnedAt = now.Format(state.FixedWidthUTCFormat)
	}
	if h.cfg.ConfigPath != "" {
		if err := h.cfgPersist.updateRawSync(
			h.cfg,
			func(raw *config.HubConfig) error {
				filtered, found := make([]config.BotConfig, 0, len(raw.Bots)), false
				for _, rb := range raw.Bots {
					if rb.ID == botID {
						rawBotSnapshot, found = rb, true
						continue
					}
					filtered = append(filtered, rb)
				}
				if !found {
					return fmt.Errorf("bot %q is not in %s", botID, h.cfg.ConfigPath)
				}
				if raw.Bots = filtered; pinnedChanged {
					if len(nextPinned) > 0 {
						raw.PinnedBots = append([]string(nil), nextPinned...)
					} else {
						raw.PinnedBots = nil
					}
					raw.PinnedBotsUpdatedAt = nextPinnedAt
				}
				return nil
			},
		); err != nil {
			h.lanesMu.Unlock()
			return fmt.Errorf("save config: %w", err)
		}
	}
	if pinnedChanged {
		if len(nextPinned) > 0 {
			h.cfg.PinnedBots = nextPinned
		} else {
			h.cfg.PinnedBots = nil
		}
		h.cfg.PinnedBotsUpdatedAt = nextPinnedAt
	}
	deletedWorkspace := strings.TrimSpace(lane.bot.Workspace)
	delete(h.lanes, botID)
	nextOrder := make([]string, 0, len(h.order)-1)
	for _, id := range h.order {
		if id != botID {
			nextOrder = append(nextOrder, id)
		}
	}
	h.order = nextOrder
	nextBots := make([]config.BotConfig, 0, len(h.cfg.Bots))
	for _, b := range h.cfg.Bots {
		if b.ID != botID {
			nextBots = append(nextBots, b)
		}
	}
	h.cfg.Bots = nextBots
	h.lanesMu.Unlock()
	lane.beginStop(errTurnUserStopped)
	h.cancelIsolatedByBot(botID)
	h.cancelTasksByBot(botID)
	h.cleanupBotRipplesAndWorktrees(botID, deletedWorkspace)
	if h.desktop != nil {
		h.desktop.CancelTakeoversByBot(botID)
	}
	h.CancelAllApprovalsByBot(botID)
	h.CancelQuestionsByBot(botID)
	h.CancelSecretsByBot(botID)
	h.CancelVaultSaveProposalsByBot(botID)
	h.clearSessionAllow(botID)
	h.RevokeBotToken(botID)
	if pool := h.PeekLocalDesktopPool(); pool != nil {
		pool.RemoveSlot(botID)
	}
	go closeBotBrowserSession(botID)
	lane.waitStopped()
	var instrBackup string
	if deletedWorkspace != "" {
		if raw, err := os.ReadFile(filepath.Join(deletedWorkspace, "AGENTS.md")); err == nil {
			instrBackup = string(raw)
		}
	}
	if h.store != nil {
		_, _, _ = h.store.Reset(botID)
		_ = h.store.DeleteBotLatestStage(botID)
		if botJSON, err := json.Marshal(rawBotSnapshot); err == nil {
			now := time.Now().UTC()
			rec := state.TrashedBotRecord{ID: botID, BotJSON: string(botJSON), Instructions: instrBackup, DeletedAt: now.Format(state.FixedWidthUTCFormat), ExpiresAt: now.Add(BotTrashRetention).Format(state.FixedWidthUTCFormat), DeletedBy: strings.TrimSpace(deletedBy)}
			_ = h.store.PutTrashedBot(rec)
			h.recordMeshBotTrashedToEventLog(rec, rawBotSnapshot)
		}
	}
	h.InvalidateBotStatusCache(botID)
	h.InvalidateBotCommandsCache(botID)
	h.deleteComposerPredictionState(botID)
	h.stageMu.Lock()
	delete(h.latestStages, botID)
	if h.stageGen == nil {
		h.stageGen = make(map[string]uint64)
	}
	h.stageGen[botID]++
	h.stageMu.Unlock()
	h.broadcast(Event{Type: "bot_deleted", BotID: botID, Payload: BotDeletedPayload{ID: botID, Trashed: true}})
	h.broadcast(Event{Type: "bot_trash_updated", BotID: botID, Payload: BotTrashUpdatedPayload{ID: botID, Action: "trashed"}})
	if pinnedChanged {
		h.broadcast(Event{Type: "settings_changed"})
	}
	h.notifySchedulesChanged()
	h.RecordBotDeletionTombstone(botID)
	h.notifyLocalSyncChange("portable", "")
	return nil
}
func (h *Hub) ListTrashedBots() ([]TrashedBotSummary, error) {
	if h == nil || h.store == nil {
		return []TrashedBotSummary{}, nil
	}
	now := time.Now().UTC()
	h.PurgeExpiredTrashedBots(now)
	recs, err := h.store.ListTrashedBots()
	if err != nil {
		return nil, err
	}
	out := make([]TrashedBotSummary, 0, len(recs))
	for _, rec := range recs {
		sum, _, err := summarizeTrashedBot(rec, now)
		if err != nil {
			continue
		}
		out = append(out, sum)
	}
	return out, nil
}
func (h *Hub) GetTrashedBot(botID string) (TrashedBotSummary, config.BotConfig, bool, error) {
	if h == nil || h.store == nil {
		return TrashedBotSummary{}, config.BotConfig{}, false, nil
	}
	rec, ok, err := h.store.GetTrashedBot(botID)
	if err != nil || !ok {
		return TrashedBotSummary{}, config.BotConfig{}, false, err
	}
	sum, cfgBot, err := summarizeTrashedBot(rec, time.Now().UTC())
	if err != nil {
		return TrashedBotSummary{}, config.BotConfig{}, false, err
	}
	return sum, cfgBot, true, nil
}
func (h *Hub) RestoreTrashedBot(botID string) (*BotStatus, error) {
	if h == nil || h.store == nil {
		return nil, ErrTrashedBotNotFound
	}
	id := strings.TrimSpace(botID)
	if id == "" {
		return nil, ErrTrashedBotNotFound
	}
	h.PurgeExpiredTrashedBots(time.Now().UTC())
	rec, ok, err := h.store.GetTrashedBot(id)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("trashed bot %q not found: %w", id, ErrTrashedBotNotFound)
	}
	var rawBot config.BotConfig
	if err := json.Unmarshal([]byte(rec.BotJSON), &rawBot); err != nil {
		return nil, fmt.Errorf("decode trashed bot %q: %w", id, err)
	}
	if rawBot.ID = id; strings.TrimSpace(rawBot.Name) == "" {
		rawBot.Name = id
	}
	if strings.TrimSpace(rawBot.Harness) == "" {
		rawBot.Harness = h.DefaultHarness()
	}
	runner, err := h.registry.Get(rawBot.Harness)
	if err != nil {
		rawBot.Harness = h.DefaultHarness()
		if runner, err = h.registry.Get(rawBot.Harness); err != nil {
			return nil, err
		}
	}
	h.lanesMu.Lock()
	if h.isClosed() {
		h.lanesMu.Unlock()
		return nil, ErrHubClosed
	}
	if _, exists := h.lanes[id]; exists {
		h.lanesMu.Unlock()
		return nil, fmt.Errorf("bot %q already exists", id)
	}
	runtimeBot := cloneBotsSlice([]config.BotConfig{rawBot})[0]
	config.NormalizeAndExpandBot(&runtimeBot, h.cfg)
	if !harness.CapabilitiesOf(runner).SupportsMode(runtimeBot.EffectivePermissionMode()) {
		runtimeBot.PermissionMode = config.PermissionModeAuto
	}
	if runtimeBot.WorkspaceSandbox && !harness.CapabilitiesOf(runner).SupportsNativeSandbox {
		runtimeBot.WorkspaceSandbox, rawBot.WorkspaceSandbox = false, false
	}
	scopedTok := h.GetOrIssueBotToken(runtimeBot.ID)
	if err := config.EnsureWorkspaceWithToken(&runtimeBot, h.cfg, rec.Instructions, scopedTok); err != nil {
		h.RevokeBotToken(runtimeBot.ID)
		h.lanesMu.Unlock()
		return nil, fmt.Errorf("restore workspace for %q: %w", id, err)
	}
	if h.cfg.ConfigPath != "" {
		if err := h.cfgPersist.updateRawSync(
			h.cfg,
			func(raw *config.HubConfig) error {
				for _, existing := range raw.Bots {
					if existing.ID == id {
						return fmt.Errorf("bot %q already exists", id)
					}
				}
				raw.Bots = append(raw.Bots, rawBot)
				return nil
			},
		); err != nil {
			h.RevokeBotToken(runtimeBot.ID)
			h.lanesMu.Unlock()
			return nil, fmt.Errorf("save config: %w", err)
		}
	}
	h.cfg.Bots = append(h.cfg.Bots, runtimeBot)
	h.startLaneLocked(runtimeBot)
	snap := h.snapshotLaneLocked(h.lanes[runtimeBot.ID])
	h.lanesMu.Unlock()
	_, _ = h.store.DeleteTrashedBot(id)
	h.recordMeshBotTrashClearedToEventLog(id, "restored")
	h.InvalidateBotStatusCache(id)
	h.InvalidateBotCommandsCache(id)
	st := h.buildBotStatus(snap)
	h.broadcast(Event{Type: "bot_created", BotID: id, Payload: st})
	h.broadcast(Event{Type: "bot_trash_updated", BotID: id, Payload: BotTrashUpdatedPayload{ID: id, Action: "restored"}})
	h.notifySchedulesChanged()
	h.SyncPortableMetaSnapshotForBot(id)
	h.notifyLocalSyncChange("portable", "")
	return &st, nil
}
func (h *Hub) isManagedBotWorkspacePath(workspacePath string) (string, bool) {
	if h == nil || h.cfg == nil {
		return "", false
	}
	root, ws := strings.TrimSpace(h.cfg.ProjectRoot), strings.TrimSpace(workspacePath)
	if root == "" || ws == "" {
		return "", false
	}
	if !filepath.IsAbs(ws) {
		ws = filepath.Join(root, ws)
	}
	wsAbs, err := filepath.Abs(ws)
	if err != nil {
		return "", false
	}
	workspacesRoot, err := filepath.Abs(filepath.Join(root, "workspaces"))
	if err != nil {
		return "", false
	}
	if rel, err := filepath.Rel(workspacesRoot, wsAbs); err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	if base := filepath.Base(wsAbs); base == "" || base == "." || base == ".." || base == "_shared" {
		return "", false
	}
	if info, lerr := os.Lstat(wsAbs); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
		return "", false
	}
	return wsAbs, true
}
func (h *Hub) purgeTrashedRecord(rec state.TrashedBotRecord) error {
	if h == nil || h.store == nil {
		return nil
	}
	id := strings.TrimSpace(rec.ID)
	var b config.BotConfig
	_ = json.Unmarshal([]byte(rec.BotJSON), &b)
	if _, err := h.store.DeleteTrashedBot(id); err != nil {
		return err
	}
	h.lanesMu.RLock()
	_, active := h.lanes[id]
	wsInUse := false
	wsTarget, managed := h.isManagedBotWorkspacePath(b.Workspace)
	if managed {
		for _, lane := range h.lanes {
			if abs, err := filepath.Abs(strings.TrimSpace(lane.bot.Workspace)); err == nil && abs == wsTarget {
				wsInUse = true
				break
			}
		}
	}
	h.lanesMu.RUnlock()
	if !active {
		if err := h.store.PurgeBotData(id); err != nil {
			log.Printf("[bot-trash] purge bot data %s failed: %v", id, err)
			h.LogDiag("warn", "storage", fmt.Sprintf("purge trashed bot data %s failed: %v", id, err), map[string]string{
				"botId": id,
				"err":   err.Error(),
			})
		}
		if managed && !wsInUse {
			if err := os.RemoveAll(wsTarget); err != nil {
				log.Printf("[bot-trash] remove workspace %s failed: %v", wsTarget, err)
				h.LogDiag("warn", "storage", fmt.Sprintf("remove trashed bot workspace %s failed: %v", wsTarget, err), map[string]string{
					"botId": id,
					"path":  wsTarget,
					"err":   err.Error(),
				})
			}
		}
	}
	return nil
}
func (h *Hub) PurgeTrashedBot(botID string) error {
	if h == nil || h.store == nil {
		return ErrTrashedBotNotFound
	}
	id := strings.TrimSpace(botID)
	rec, ok, err := h.store.GetTrashedBot(id)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("trashed bot %q not found: %w", id, ErrTrashedBotNotFound)
	}
	if err := h.purgeTrashedRecord(rec); err != nil {
		return err
	}
	h.recordMeshBotTrashClearedToEventLog(id, "purged")
	h.broadcast(Event{Type: "bot_trash_updated", BotID: id, Payload: BotTrashUpdatedPayload{ID: id, Action: "purged"}})
	return nil
}
func (h *Hub) PurgeExpiredTrashedBots(now time.Time) int {
	if h == nil || h.store == nil {
		return 0
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	expired, err := h.store.ListExpiredTrashedBots(now)
	if err != nil {
		log.Printf("[bot-trash] list expired trashed bots failed: %v", err)
		h.LogDiag("warn", "storage", fmt.Sprintf("list expired trashed bots failed: %v", err), map[string]string{
			"err": err.Error(),
		})
		return 0
	}
	if len(expired) == 0 {
		return 0
	}
	purged := 0
	for _, rec := range expired {
		if err := h.purgeTrashedRecord(rec); err != nil {
			log.Printf("[bot-trash] purge expired trashed bot %s failed: %v", rec.ID, err)
			h.LogDiag("warn", "storage", fmt.Sprintf("purge expired trashed bot %s failed: %v", rec.ID, err), map[string]string{
				"botId": rec.ID,
				"err":   err.Error(),
			})
			continue
		}
		purged++
		h.recordMeshBotTrashClearedToEventLog(rec.ID, "expired")
		h.broadcast(Event{Type: "bot_trash_updated", BotID: rec.ID, Payload: map[string]any{"id": rec.ID, "action": "expired"}})
	}
	return purged
}
func (h *Hub) startBotTrashGCLoop() {
	if h == nil || h.store == nil {
		return
	}
	h.GoBackground(func() {
		h.PurgeExpiredTrashedBots(time.Now().UTC())
		ticker := time.NewTicker(botTrashGCInterval)
		defer ticker.Stop()
		for {
			select {
			case <-h.bgCtx.Done():
				return
			case <-ticker.C:
				h.PurgeExpiredTrashedBots(time.Now().UTC())
			}
		}
	})
}
