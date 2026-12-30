package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/memory"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	CardCodeDreamGlobalRule       = "dream_global_rule"
	dreamPendingNoticesMetaKey    = "memory_dream_pending_global_notices"
	DefaultDreamMorningNoticeTime = "08:30"
	maxPendingDreamGlobalNotices  = 32
)

type PendingDreamGlobalNotice struct {
	MemoryID        string   `json:"memoryId"`
	Kind            string   `json:"kind"`
	Title           string   `json:"title"`
	Text            string   `json:"text"`
	Why             string   `json:"why,omitempty"`
	Tags            []string `json:"tags,omitempty"`
	Confidence      float64  `json:"confidence,omitempty"`
	SourceBotID     string   `json:"sourceBotId,omitempty"`
	SourceProjectID string   `json:"sourceProjectId,omitempty"`
	ActivatedAt     string   `json:"activatedAt"`
	DreamDate       string   `json:"dreamDate"`
}

func (h *Hub) ListPendingDreamGlobalNotices() []PendingDreamGlobalNotice {
	if h == nil || h.store == nil {
		return nil
	}
	h.dreamMu.Lock()
	defer h.dreamMu.Unlock()
	return h.loadPendingDreamGlobalNoticesLocked()
}

func (h *Hub) loadPendingDreamGlobalNoticesLocked() []PendingDreamGlobalNotice {
	if h == nil || h.store == nil {
		return nil
	}
	raw := strings.TrimSpace(h.store.GetMeta(dreamPendingNoticesMetaKey))
	if raw == "" {
		return nil
	}
	var items []PendingDreamGlobalNotice
	if json.Unmarshal([]byte(raw), &items) != nil || len(items) == 0 {
		return nil
	}
	return items
}

func (h *Hub) savePendingDreamGlobalNoticesLocked(items []PendingDreamGlobalNotice) error {
	if h == nil || h.store == nil {
		return nil
	}
	if len(items) == 0 {
		return h.store.SetMeta(dreamPendingNoticesMetaKey, "")
	}
	if len(items) > maxPendingDreamGlobalNotices {
		items = items[len(items)-maxPendingDreamGlobalNotices:]
	}
	raw, err := json.Marshal(items)
	if err != nil {
		return err
	}
	return h.store.SetMeta(dreamPendingNoticesMetaKey, string(raw))
}

func (h *Hub) enqueuePendingDreamGlobalNotices(items []memory.DreamAutoActivatedGlobalItem, now time.Time) {
	if h == nil || h.store == nil || len(items) == 0 {
		return
	}
	if now.IsZero() {
		now = h.now()
	}
	dreamDate := now.UTC().Format("2006-01-02")

	h.dreamMu.Lock()
	defer h.dreamMu.Unlock()
	existing := h.loadPendingDreamGlobalNoticesLocked()
	seen := make(map[string]bool, len(existing))
	for _, ex := range existing {
		if id := strings.TrimSpace(ex.MemoryID); id != "" {
			seen[id] = true
		}
	}
	added := false
	for _, it := range items {
		id := strings.TrimSpace(it.ID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		existing = append(existing, PendingDreamGlobalNotice{
			MemoryID:        id,
			Kind:            memory.NormalizeKind(it.Kind),
			Title:           strings.TrimSpace(it.Title),
			Text:            strings.TrimSpace(it.Text),
			Why:             strings.TrimSpace(it.Why),
			Tags:            append([]string(nil), it.Tags...),
			Confidence:      it.Confidence,
			SourceBotID:     strings.TrimSpace(it.SourceBotID),
			SourceProjectID: strings.TrimSpace(it.SourceProjectID),
			ActivatedAt:     strings.TrimSpace(it.ActivatedAt),
			DreamDate:       dreamDate,
		})
		added = true
	}
	if added {
		_ = h.savePendingDreamGlobalNoticesLocked(existing)
	}
}

func (h *Hub) removePendingDreamGlobalNotice(memoryID string) {
	memoryID = strings.TrimSpace(memoryID)
	if h == nil || h.store == nil || memoryID == "" {
		return
	}
	h.dreamMu.Lock()
	defer h.dreamMu.Unlock()
	existing := h.loadPendingDreamGlobalNoticesLocked()
	if len(existing) == 0 {
		return
	}
	kept := make([]PendingDreamGlobalNotice, 0, len(existing))
	removed := false
	for _, it := range existing {
		if strings.TrimSpace(it.MemoryID) == memoryID {
			removed = true
			continue
		}
		kept = append(kept, it)
	}
	if removed {
		_ = h.savePendingDreamGlobalNoticesLocked(kept)
	}
}

func (h *Hub) resolveDreamNoticeTargetBot(items []PendingDreamGlobalNotice) string {
	bots := h.Bots()
	if len(bots) == 0 {
		return ""
	}
	isPublicBot := func(id string) bool {
		if strings.TrimSpace(id) == "" {
			return false
		}
		b, ok := h.GetBot(id)
		return ok && !b.PrivateSessions
	}
	// If all pending items share one valid non-private source bot, deliver there.
	sharedBot := ""
	allSame := true
	for _, it := range items {
		sb := strings.TrimSpace(it.SourceBotID)
		if sb == "" {
			allSame = false
			break
		}
		if sharedBot == "" {
			sharedBot = sb
		} else if sharedBot != sb {
			allSame = false
			break
		}
	}
	if allSame && isPublicBot(sharedBot) {
		return sharedBot
	}
	// Otherwise prefer coordinator/assistant if public, else the first public bot.
	for _, preferred := range []string{"coordinator", "assistant"} {
		if isPublicBot(preferred) {
			return preferred
		}
	}
	for _, b := range bots {
		if !b.PrivateSessions {
			return b.ID
		}
	}
	return ""
}

func (h *Hub) resolveNoticeProjectID(item PendingDreamGlobalNotice) string {
	if pid := strings.TrimSpace(item.SourceProjectID); pid != "" {
		if h.ProjectExists(pid) || len(h.snapshotProjectConfigs()) == 0 {
			return pid
		}
	}
	if sb := strings.TrimSpace(item.SourceBotID); sb != "" {
		if bot, ok := h.GetBot(sb); ok && !bot.PrivateSessions {
			if eff := strings.TrimSpace(h.EffectiveBotProjectTarget(sb)); eff != "" {
				pid, _ := config.ParseProjectTarget(eff)
				if pid != "" && (h.ProjectExists(pid) || len(h.snapshotProjectConfigs()) == 0) {
					return pid
				}
			}
			if projs := h.dreamProjectsForBot(bot); len(projs) > 0 {
				return projs[0]
			}
		}
	}
	return ""
}

// FlushPendingDreamGlobalNotices delivers a single minimal morning notice card
// when nightly Dream auto-activated one or more global rules/lessons.
// When there are no active pending items, it stays completely silent (returns 0, nil).
func (h *Hub) FlushPendingDreamGlobalNotices(ctx context.Context, _ time.Time) (int, error) {
	if h == nil || h.store == nil || h.memory == nil {
		return 0, nil
	}
	h.dreamMu.Lock()
	pending := h.loadPendingDreamGlobalNoticesLocked()
	h.dreamMu.Unlock()
	if len(pending) == 0 {
		return 0, nil
	}

	// Verify each queued global memory is still active in ScopeGlobal.
	active := make([]PendingDreamGlobalNotice, 0, len(pending))
	for _, it := range pending {
		got, err := h.memory.Get(ctx, memory.GetOpts{ID: it.MemoryID, Scope: memory.ScopeGlobal})
		if err != nil || got == nil || got.Item == nil {
			continue
		}
		if got.Item.Scope != memory.ScopeGlobal || memory.NormalizeStatus(got.Item.Status) != memory.StatusActive {
			continue
		}
		it.Title = strings.TrimSpace(firstNonEmpty(got.Item.Title, it.Title))
		it.Text = strings.TrimSpace(firstNonEmpty(got.Item.Text, it.Text))
		it.SourceProjectID = h.resolveNoticeProjectID(it)
		active = append(active, it)
	}
	if len(active) == 0 {
		h.dreamMu.Lock()
		_ = h.savePendingDreamGlobalNoticesLocked(nil)
		h.dreamMu.Unlock()
		return 0, nil
	}

	targetBotID := h.resolveDreamNoticeTargetBot(active)
	if targetBotID == "" {
		return 0, nil
	}

	wakeFalse := false
	req := ChatCardCreateRequest{
		Code:          CardCodeDreamGlobalRule,
		Badge:         "Dream",
		Title:         "Global rule auto-activated",
		Description:   "Active by default. Revert or move back to its project anytime.",
		WakeOnResolve: &wakeFalse,
	}

	if len(active) == 1 {
		it := active[0]
		req.Kind = "confirm"
		summaryVal := it.Title
		if txt := truncateRunes(strings.Join(strings.Fields(it.Text), " "), 240); txt != "" && !strings.EqualFold(txt, it.Title) {
			summaryVal = it.Title + " — " + txt
		}
		req.Fields = append(req.Fields, state.ChatCardField{Label: "Rule", Value: summaryVal})
		if it.SourceProjectID != "" {
			req.Fields = append(req.Fields, state.ChatCardField{Label: "Project", Value: it.SourceProjectID})
		} else if it.SourceBotID != "" {
			req.Fields = append(req.Fields, state.ChatCardField{Label: "Source", Value: "@" + it.SourceBotID})
		}
		if it.SourceProjectID != "" {
			req.Actions = append(req.Actions, state.ChatCardAction{
				ID:      "demote",
				Label:   "Keep in project only",
				Style:   "secondary",
				Kind:    "memory_demote_to_project",
				Payload: map[string]any{"memoryId": it.MemoryID, "projectId": it.SourceProjectID},
			})
		}
		req.Actions = append(req.Actions, state.ChatCardAction{
			ID:      "revert",
			Label:   "Revert",
			Style:   "danger",
			Kind:    "memory_revert_global",
			Payload: map[string]any{"memoryId": it.MemoryID},
		})
	} else {
		req.Kind = "choice"
		if len(active) > maxCardOptions {
			active = active[:maxCardOptions]
		}
		allHaveProject := true
		for _, it := range active {
			optPayload := map[string]any{"memoryId": it.MemoryID}
			if it.SourceProjectID != "" {
				optPayload["projectId"] = it.SourceProjectID
			} else {
				allHaveProject = false
			}
			req.Options = append(req.Options, state.ChatCardOption{
				ID:          it.MemoryID,
				Label:       truncateRunes(it.Title, maxCardOptionLabelLen),
				Description: truncateRunes(strings.Join(strings.Fields(it.Text), " "), 240),
				Badge:       it.SourceProjectID,
				Payload:     optPayload,
			})
		}
		req.SelectedOption = active[0].MemoryID
		if allHaveProject {
			req.Actions = append(req.Actions, state.ChatCardAction{
				ID:    "demote",
				Label: "Keep in project only",
				Style: "secondary",
				Kind:  "memory_demote_to_project",
			})
		}
		req.Actions = append(req.Actions, state.ChatCardAction{
			ID:    "revert",
			Label: "Revert",
			Style: "danger",
			Kind:  "memory_revert_global",
		})
	}

	if _, err := h.CreateChatCard(targetBotID, req); err != nil {
		return 0, err
	}

	flushedIDs := make(map[string]bool, len(active))
	for _, it := range active {
		flushedIDs[it.MemoryID] = true
	}
	h.dreamMu.Lock()
	curPending := h.loadPendingDreamGlobalNoticesLocked()
	remaining := make([]PendingDreamGlobalNotice, 0, len(curPending))
	for _, it := range curPending {
		if flushedIDs[it.MemoryID] {
			continue
		}
		remaining = append(remaining, it)
	}
	_ = h.savePendingDreamGlobalNoticesLocked(remaining)
	h.dreamMu.Unlock()
	return len(active), nil
}

// RevertGlobalMemoryRule deletes and dismisses an auto-activated global rule
// so Dream will not re-create it, and rebuilds the global index immediately.
func (h *Hub) RevertGlobalMemoryRule(ctx context.Context, memoryID, reason string) (*memory.ForgetResult, string, error) {
	if h == nil || h.memory == nil {
		return nil, "", errors.New("memory store unavailable")
	}
	memoryID = strings.TrimSpace(memoryID)
	if memoryID == "" {
		return nil, "", fmt.Errorf("%w: memoryId is required", memory.ErrInvalidRequest)
	}
	got, err := h.memory.Get(ctx, memory.GetOpts{ID: memoryID, Scope: memory.ScopeGlobal})
	if err != nil {
		return nil, "", err
	}
	if got == nil || got.Item == nil {
		return nil, "", memory.ErrNotFound
	}
	if got.Item.Scope != memory.ScopeGlobal {
		return nil, "", fmt.Errorf("%w: memory %q is not in global scope", memory.ErrInvalidScope, memoryID)
	}
	if reason = strings.TrimSpace(reason); reason == "" {
		reason = "reverted by user from dream notice"
	}
	title := got.Item.Title
	res, err := h.memory.Forget(ctx, memoryID, memory.ForgetOpts{
		HardDelete: true,
		Dismiss:    true,
		Reason:     reason,
	})
	if err != nil {
		return nil, "", err
	}
	_, _ = h.memory.RebuildIndex(ctx, memory.ScopeGlobal, "")
	h.removePendingDreamGlobalNotice(memoryID)
	return res, title, nil
}

// DemoteGlobalMemoryToProject moves an auto-activated global rule back into a
// specific project's active memory, removes & dismisses the global copy, and
// rebuilds both the global and target project indexes immediately.
func (h *Hub) DemoteGlobalMemoryToProject(ctx context.Context, memoryID, projectID string) (*memory.Item, error) {
	if h == nil || h.memory == nil {
		return nil, errors.New("memory store unavailable")
	}
	memoryID = strings.TrimSpace(memoryID)
	projectID = strings.TrimSpace(projectID)
	if memoryID == "" {
		return nil, fmt.Errorf("%w: memoryId is required", memory.ErrInvalidRequest)
	}
	if projectID == "" {
		return nil, fmt.Errorf("%w: projectId is required", memory.ErrInvalidRequest)
	}
	if len(h.snapshotProjectConfigs()) > 0 && !h.ProjectExists(projectID) {
		return nil, fmt.Errorf("project %q not found", projectID)
	}
	got, err := h.memory.Get(ctx, memory.GetOpts{ID: memoryID, Scope: memory.ScopeGlobal})
	if err != nil {
		return nil, err
	}
	if got == nil || got.Item == nil {
		return nil, memory.ErrNotFound
	}
	if got.Item.Scope != memory.ScopeGlobal {
		return nil, fmt.Errorf("%w: memory %q is not in global scope", memory.ErrInvalidScope, memoryID)
	}

	nowISO := h.now().UTC().Format(time.RFC3339)
	conf := got.Item.Confidence
	if conf <= 0 {
		conf = memory.DefaultConfidence
	}
	saved, err := h.memory.Save(ctx, memory.SaveReq{
		Scope:           memory.ScopeProject,
		ProjectID:       projectID,
		Kind:            memory.NormalizeKind(got.Item.Kind),
		Title:           got.Item.Title,
		Text:            got.Item.Text,
		Why:             got.Item.Why,
		Tags:            got.Item.Tags,
		Status:          memory.StatusActive,
		Explicit:        got.Item.Explicit,
		Confidence:      &conf,
		LastConfirmedAt: nowISO,
		SourceAuthor:    memory.AuthorDream,
	})
	if err != nil {
		return nil, err
	}
	if _, fErr := h.memory.Forget(ctx, memoryID, memory.ForgetOpts{
		HardDelete: true,
		Dismiss:    true,
		Reason:     "demoted to project " + projectID,
	}); fErr != nil {
		return nil, fErr
	}
	_, _ = h.memory.RebuildIndex(ctx, memory.ScopeGlobal, "")
	_, _ = h.memory.RebuildIndexFor(ctx, memory.ScopeProject, "", projectID)
	h.removePendingDreamGlobalNotice(memoryID)
	return &saved.Item, nil
}
