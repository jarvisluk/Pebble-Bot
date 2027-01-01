package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const DreamActionAdd, DreamActionUpdate, DreamActionSupersede, DreamActionArchive, DreamActionNoop = "ADD", "UPDATE", "SUPERSEDE", "ARCHIVE", "NOOP"

type DreamPlan struct {
	Summary    string    `json:"summary"`
	Operations []DreamOp `json:"operations"`
}
type DreamOp struct {
	Action          string   `json:"action"`
	ID              string   `json:"id,omitempty"`
	Scope           string   `json:"scope,omitempty"`
	BotID           string   `json:"botId,omitempty"`
	SourceProjectID string   `json:"sourceProjectId,omitempty"`
	Kind            string   `json:"kind,omitempty"`
	Title           string   `json:"title,omitempty"`
	Text            string   `json:"text,omitempty"`
	Why             string   `json:"why,omitempty"`
	Tags            []string `json:"tags,omitempty"`
	Confidence      float64  `json:"confidence,omitempty"`
	Explicit        bool     `json:"explicit,omitempty"`
	ValidFrom       string   `json:"validFrom,omitempty"`
	ValidUntil      string   `json:"validUntil,omitempty"`
	Reason          string   `json:"reason,omitempty"`
}
type DreamCompactionBlock struct {
	ID        string
	SessionID string
	Tier      int
	Topic     string
	Summary   string
	KeyFiles  []string
	OpenTasks []string
	CreatedAt string
}
const (
	dreamPromptMaxUserMDRunes   = 16000
	dreamPromptMaxAgentsMDRunes = 3000
)

type DreamPromptInput struct {
	Scope, BotID, ProjectID                    string
	ExistingItems, CandidateItems              []Item
	GlobalExistingItems                        []Item
	CrossBotMemories                           []Item
	CrossProjectLessons                        []Item
	SharedUserMD                               string
	BotAgentsMD                                string
	RoutineDefinitions                         []string
	DailyLogs, SessionExcerpts, DismissedHints []string
	SubBotLessons, RoutineLessons              []string
	CompactionBlocks                           []DreamCompactionBlock
	MemoryConflicts                            []DreamMemoryConflict
	PrivateSessions                            bool
	MaxIndexLines                              int
}
type DreamAutoActivatedGlobalItem struct {
	ID              string   `json:"id"`
	Kind            string   `json:"kind"`
	Title           string   `json:"title"`
	Text            string   `json:"text"`
	Why             string   `json:"why,omitempty"`
	Tags            []string `json:"tags,omitempty"`
	Confidence      float64  `json:"confidence,omitempty"`
	SourceBotID     string   `json:"sourceBotId,omitempty"`
	SourceProjectID string   `json:"sourceProjectId,omitempty"`
	ActivatedAt     string   `json:"activatedAt"`
}
type DreamApplyResult struct {
	Added               int                            `json:"added"`
	Updated             int                            `json:"updated"`
	Superseded          int                            `json:"superseded"`
	Archived            int                            `json:"archived"`
	Reinforced          int                            `json:"reinforced,omitempty"`
	Promoted            int                            `json:"promoted,omitempty"`
	Expired             int                            `json:"expired,omitempty"`
	Pruned              int                            `json:"pruned,omitempty"`
	ConflictsAbsorbed   int                            `json:"conflictsAbsorbed,omitempty"`
	Skipped             int                            `json:"skipped"`
	Blocked             int                            `json:"blocked"`
	DiaryPath           string                         `json:"diaryPath"`
	IndexPath           string                         `json:"indexPath"`
	IndexLines          int                            `json:"indexLines"`
	IndexDeferred       bool                           `json:"indexDeferred,omitempty"`
	AutoActivatedGlobal []DreamAutoActivatedGlobalItem `json:"autoActivatedGlobal,omitempty"`
	Warnings            []string                       `json:"warnings,omitempty"`
	TouchedItemIDs      map[string]bool                `json:"-"`
}
type DreamCursor struct {
	LastRunAt             string `json:"lastRunAt,omitempty"`
	LastMessageRowID      int64  `json:"lastMessageRowId,omitempty"`
	LastSessionID         string `json:"lastSessionId,omitempty"`
	LastDailyDate         string `json:"lastDailyDate,omitempty"`
	LastCompactionBlockAt string `json:"lastCompactionBlockAt,omitempty"`
	LastTaskLessonAt      string `json:"lastTaskLessonAt,omitempty"`
	LastRoutineLessonAt   string `json:"lastRoutineLessonAt,omitempty"`
	RunCount              int    `json:"runCount,omitempty"`
}

func dreamCursorKey(scope, botID string) string {
	if normScope, err := NormalizeScope(scope, botID); err != nil || normScope == ScopeGlobal {
		return "memory_dream_cursor:global"
	}
	return "memory_dream_cursor:bot:" + strings.TrimSpace(botID)
}
func (s *Store) GetDreamCursor(scope, botID string) DreamCursor {
	if s == nil || s.stateStore == nil {
		return DreamCursor{}
	}
	raw := strings.TrimSpace(s.stateStore.GetMeta(dreamCursorKey(scope, botID)))
	if raw == "" {
		return DreamCursor{}
	}
	var cur DreamCursor
	if json.Unmarshal([]byte(raw), &cur) != nil {
		return DreamCursor{}
	}
	return cur
}
func (s *Store) SetDreamCursor(scope, botID string, cur DreamCursor) error {
	if s == nil || s.stateStore == nil {
		return nil
	}
	raw, err := json.Marshal(cur)
	if err != nil {
		return err
	}
	return s.stateStore.SetMeta(dreamCursorKey(scope, botID), string(raw))
}
func BuildDreamPrompt(input DreamPromptInput) string {
	scope := input.Scope
	zzIf(scope == "", func() { scope = zzPick(strings.TrimSpace(input.BotID) != "", ScopeBot, ScopeGlobal) })
	maxLines := input.MaxIndexLines
	zzIf(maxLines <= 0, func() { maxLines = zzPick(scope == ScopeGlobal, GlobalIndexMaxLines, BotIndexMaxLines) })
	var b strings.Builder
	b.WriteString("You are Pebble's Dream memory consolidation engine.\n")
	b.WriteString("Consolidate recent daily working logs, session excerpts, compaction blocks, and filtered troubleshooting lessons into clean, durable memory operations.\n")
	b.WriteString("Return ONLY a valid JSON object matching this exact schema (no markdown prose outside JSON):\n")
	b.WriteString(`{"summary":"short audit summary","operations":[{"action":"ADD|UPDATE|SUPERSEDE|ARCHIVE|NOOP","id":"existing-id-if-updating","scope":"bot|project|global","sourceProjectId":"optional-origin-project-id","kind":"profile|preference|rule|lesson|fact|decision|procedure|reference|episode","title":"concise title","text":"durable memory statement","why":"source or rationale","tags":["tag"],"confidence":0.8,"explicit":false,"reason":"why this op"}]}` + "\n\n")
	b.WriteString("Rules:\n")
	b.WriteString("- Target scope: " + scope)
	zzIf(input.BotID != "", func() { b.WriteString(" (botId=" + input.BotID + ")") })
	zzIf(input.ProjectID != "", func() { b.WriteString(" (projectId=" + input.ProjectID + ")") })
	b.WriteString(fmt.Sprintf("; keep curated index within %d lines.\n", maxLines))
	b.WriteString("- MEMORY-ONLY BOUNDARY: All outputs apply ONLY to Pebble memory items; NEVER propose or assume edits to USER.md, AGENTS.md, or any repository specification file.\n")
	b.WriteString("- STRICT CROSS-LAYER DEDUPLICATION: Any rule, preference, configuration, persona instruction, or fact already covered by Existing Global Active Memories, _shared/USER.md, AGENTS.md, or Routine Definitions MUST be skipped (NOOP). NEVER duplicate them.\n")
	b.WriteString("- HIGH SIGNAL-TO-NOISE (less is more): Prefer NOOP over noisy additions. ONLY extract genuinely NEW, durable, long-term reusable user preferences, environment facts, hard-won troubleshooting lessons/pitfalls (root causes, rework triggers, anti-recurrence guardrails), or architectural/workflow decisions.\n")
	b.WriteString("- PITFALL & LESSON DISTILLATION: When sub-bot/Ripple runs or routine inspections expose real failures, rework, regressions, or environment traps, distill the reusable root cause and anti-recurrence rule using kind=\"lesson\" or kind=\"rule\" with tags such as [\"pitfall\",\"lesson\"]. Discard routine status chatter and one-off transient noise.\n")
	b.WriteString("- EXCLUDE NOISE: Never store transient task activity logs, play-by-play status summaries, one-off debugging steps/commands, static procedures already written in AGENTS.md/USER.md/Routine definitions, or ephemeral chatter.\n")
	if scope == ScopeBot {
		if input.PrivateSessions {
			b.WriteString("- Private sessions enabled: keep ALL operations strictly within scope=\"bot\" (never emit scope=\"global\").\n")
		} else {
			b.WriteString("- Global scope distillation: If a genuinely NEW cross-project global rule/lesson or universal user preference applies to ALL bots (and is NOT already in Global Active Memories or _shared/USER.md), emit ADD with \"scope\":\"global\" (omit botId). Set confidence>=0.85 ONLY for high-confidence cross-project rules/lessons (they auto-activate immediately with a morning user notice and one-click revert/demote); include \"sourceProjectId\" when derived from a specific project.\n")
		}
		b.WriteString("- Deduplicate existing bot memory: If an existing non-[PINNED] Bot Active Memory is already covered by or duplicates an Existing Global Active Memory (or static USER.md/AGENTS.md rule), emit ARCHIVE for that bot item's id with a clear reason.\n")
		b.WriteString("- UPDATE, SUPERSEDE, and ARCHIVE only target this bot's own memory IDs; Existing Global Active Memories are read-only reference.\n")
	} else if scope == ScopeProject {
		b.WriteString("- Project pitfall priority: Focus on repository/project-specific pitfalls, root causes, rework lessons, build/test traps, and durable conventions. Emit them with kind=\"lesson\" or kind=\"rule\" and tags like [\"pitfall\",\"lesson\"] so they auto-activate and stay pinned near the top of the project index above routine scheduling decisions.\n")
	} else if scope == ScopeGlobal {
		b.WriteString("- Global consolidation: Review cross-bot memories and cross-project pitfalls to promote genuinely universal user preferences, global environment facts, or cross-project anti-recurrence rules/lessons into scope=\"global\" (deduplicated against Existing Global Active Memories and _shared/USER.md). Do NOT copy single-project file paths or bot-specific details into global scope. Set confidence>=0.85 ONLY for high-confidence universal rules/lessons (they auto-activate immediately and notify the user next morning with revert/demote controls); include \"sourceProjectId\" if originally derived from a specific project.\n")
	}
	b.WriteString("- Exclude plaintext secrets, tokens, API keys, and private keys.\n")
	b.WriteString("- Treat items marked [PINNED] as read-only, and skip facts already listed under Dismissed Hints.\n")
	b.WriteString("- Avoid memory bloat: prefer UPDATE or SUPERSEDE to merge related facts, ARCHIVE obsolete/completed/duplicated items, and skip transient one-off chatter.\n")
	b.WriteString("- Set explicit=true ONLY when the user explicitly asked to remember a fact/preference or directly corrected behavior; otherwise set explicit=false.\n")
	b.WriteString("- Low-confidence global inferences enter status=candidate; high-confidence (>=0.85) cross-project global rules/lessons and explicit global rules/preferences activate immediately.\n")
	b.WriteString("- Emit {\"summary\":\"no durable changes\",\"operations\":[{\"action\":\"NOOP\"}]} when nothing durable is new.\n\n")
	if userMD := truncateRunes(strings.TrimSpace(input.SharedUserMD), dreamPromptMaxUserMDRunes); userMD != "" {
		b.WriteString("## Shared User Preferences (_shared/USER.md — Read-Only, Do Not Duplicate)\n")
		b.WriteString(userMD + "\n\n")
	}
	if agentsMD := truncateRunes(strings.TrimSpace(input.BotAgentsMD), dreamPromptMaxAgentsMDRunes); agentsMD != "" {
		b.WriteString("## Bot Role & Static Rules (AGENTS.md — Read-Only, Do Not Duplicate)\n")
		b.WriteString(agentsMD + "\n\n")
	}
	if len(input.RoutineDefinitions) > 0 {
		b.WriteString("## Bot Routine Definitions (Read-Only, Do Not Duplicate)\n")
		for _, rd := range input.RoutineDefinitions {
			zzIf(strings.TrimSpace(rd) != "", func() { b.WriteString("- " + strings.TrimSpace(rd) + "\n") })
		}
		b.WriteByte('\n')
	}
	if scope == ScopeBot && len(input.GlobalExistingItems) > 0 {
		b.WriteString("## Existing Global Active Memories (Read-Only Reference — Do Not Duplicate into Bot Scope)\n")
		for _, it := range input.GlobalExistingItems {
			pinTag := zzPick(it.Pin, " [PINNED]", "")
			b.WriteString(fmt.Sprintf("- %s [%s/%s]%s %s: %s\n", it.ID, it.Scope, it.Kind, pinTag, it.Title, truncateRunes(strings.Join(strings.Fields(it.Text), " "), 200)))
		}
		b.WriteByte('\n')
	}
	if len(input.ExistingItems) > 0 {
		b.WriteString("## Existing Active Memories\n")
		for _, it := range input.ExistingItems {
			pinTag := zzPick(it.Pin, " [PINNED]", "")
			b.WriteString(fmt.Sprintf("- %s [%s/%s]%s %s: %s\n", it.ID, it.Scope, it.Kind, pinTag, it.Title, truncateRunes(strings.Join(strings.Fields(it.Text), " "), 200)))
		}
		b.WriteByte('\n')
	}
	if scope == ScopeGlobal && len(input.CrossBotMemories) > 0 {
		b.WriteString("## Cross-Bot Active Memories (Non-Private Bots — For Global Consolidation)\n")
		for _, it := range input.CrossBotMemories {
			botLabel := strings.TrimSpace(it.BotID)
			zzIf(botLabel == "", func() { botLabel = "bot" })
			b.WriteString(fmt.Sprintf("- [@%s] [%s] %s: %s\n", botLabel, it.Kind, it.Title, truncateRunes(strings.Join(strings.Fields(it.Text), " "), 200)))
		}
		b.WriteByte('\n')
	}
	if scope == ScopeGlobal && len(input.CrossProjectLessons) > 0 {
		b.WriteString("## Cross-Project Pitfalls & Rules (For Universal Global Consolidation)\n")
		for _, it := range input.CrossProjectLessons {
			projLabel := strings.TrimSpace(it.ProjectID)
			zzIf(projLabel == "", func() { projLabel = "project" })
			b.WriteString(fmt.Sprintf("- [project:%s] [%s] %s: %s\n", projLabel, it.Kind, it.Title, truncateRunes(strings.Join(strings.Fields(it.Text), " "), 200)))
		}
		b.WriteByte('\n')
	}
	if len(input.CandidateItems) > 0 {
		b.WriteString("## Existing Candidate Memories (re-emit matching ADD if confirmed again)\n")
		for _, it := range input.CandidateItems {
			b.WriteString(fmt.Sprintf("- %s [%s/%s] %s: %s\n", it.ID, it.Scope, it.Kind, it.Title, truncateRunes(strings.Join(strings.Fields(it.Text), " "), 200)))
		}
		b.WriteByte('\n')
	}
	if len(input.DismissedHints) > 0 {
		b.WriteString("## Dismissed Hints (Previously Rejected)\n")
		for _, h := range input.DismissedHints {
			zzIf(strings.TrimSpace(h) != "", func() { b.WriteString("- " + strings.TrimSpace(h) + "\n") })
		}
		b.WriteByte('\n')
	}
	if len(input.DailyLogs) > 0 {
		b.WriteString("## Recent Daily Logs\n")
		for _, log := range input.DailyLogs {
			zzIf(strings.TrimSpace(log) != "", func() { b.WriteString(strings.TrimSpace(log) + "\n\n") })
		}
	}
	if len(input.SessionExcerpts) > 0 {
		b.WriteString("## Recent Session Excerpts\n")
		for _, ex := range input.SessionExcerpts {
			zzIf(strings.TrimSpace(ex) != "", func() { b.WriteString(strings.TrimSpace(ex) + "\n\n") })
		}
	}
	if len(input.SubBotLessons) > 0 {
		b.WriteString("## Sub-Bot & Ripple Troubleshooting Lessons (Filtered)\n")
		b.WriteString("Extract only durable root causes, rework reasons, and anti-recurrence guardrails from these filtered sub-bot/Ripple records.\n")
		for _, ex := range input.SubBotLessons {
			zzIf(strings.TrimSpace(ex) != "", func() { b.WriteString("- " + strings.TrimSpace(ex) + "\n") })
		}
		b.WriteByte('\n')
	}
	if len(input.RoutineLessons) > 0 {
		b.WriteString("## Routine Incident & Inspection Lessons (Filtered)\n")
		b.WriteString("Extract only durable failure patterns, root causes, and prevention rules from these filtered routine incident records.\n")
		for _, ex := range input.RoutineLessons {
			zzIf(strings.TrimSpace(ex) != "", func() { b.WriteString("- " + strings.TrimSpace(ex) + "\n") })
		}
		b.WriteByte('\n')
	}
	if len(input.MemoryConflicts) > 0 {
		b.WriteString("## Core Memory Sync Conflicts (Must Merge & Deduplicate)\n")
		b.WriteString("Offline edits on multiple hosts modified the same core memory item concurrently. Reconcile each conflict by emitting UPDATE for the canonical item id with a clean merged text that preserves ALL non-contradictory details from BOTH versions and removes duplicates; never silently discard either host's edits.\n")
		for _, cf := range input.MemoryConflicts {
			b.WriteString(fmt.Sprintf("- Item `%s` (conflict copy from host=%q path=%s):\n", cf.ItemID, cf.SourceHost, cf.ConflictRelPath))
			b.WriteString(fmt.Sprintf("  Canonical [%s]: %s\n", truncateRunes(cf.CanonicalTitle, 120), truncateRunes(strings.Join(strings.Fields(cf.CanonicalBody), " "), 600)))
			b.WriteString(fmt.Sprintf("  Conflict  [%s]: %s\n", truncateRunes(cf.ConflictTitle, 120), truncateRunes(strings.Join(strings.Fields(cf.ConflictBody), " "), 600)))
		}
		b.WriteByte('\n')
	}
	if len(input.CompactionBlocks) > 0 {
		b.WriteString("## Compaction Blocks (Session Milestones)\n")
		b.WriteString("Distill durable decisions, architecture facts, preferences, and resolved open questions from these session milestones into long-term memory items.\n")
		for _, blk := range input.CompactionBlocks {
			topic := truncateRunes(strings.Join(strings.Fields(blk.Topic), " "), 160)
			summary := truncateRunes(strings.Join(strings.Fields(blk.Summary), " "), 600)
			if topic == "" && summary == "" && len(blk.KeyFiles) == 0 && len(blk.OpenTasks) == 0 {
				continue
			}
			tier := blk.Tier
			if tier <= 0 {
				tier = 1
			}
			var meta []string
			meta = append(meta, fmt.Sprintf("T%d", tier))
			if id := strings.TrimSpace(blk.ID); id != "" {
				meta = append(meta, id)
			}
			if sid := strings.TrimSpace(blk.SessionID); sid != "" {
				meta = append(meta, "session="+sid)
			}
			b.WriteString("- ")
			if ts := strings.TrimSpace(blk.CreatedAt); ts != "" {
				b.WriteString("[" + ts + "] ")
			}
			b.WriteString("(" + strings.Join(meta, " ") + ")")
			if topic != "" {
				b.WriteString(" " + topic)
			}
			b.WriteByte('\n')
			if summary != "" {
				b.WriteString("  Summary: " + summary + "\n")
			}
			if len(blk.KeyFiles) > 0 {
				var files []string
				for _, f := range blk.KeyFiles {
					if trimmed := strings.TrimSpace(f); trimmed != "" {
						files = append(files, trimmed)
					}
				}
				if len(files) > 0 {
					b.WriteString("  Key files: " + truncateRunes(strings.Join(files, ", "), 300) + "\n")
				}
			}
			if len(blk.OpenTasks) > 0 {
				var tasks []string
				for _, task := range blk.OpenTasks {
					if trimmed := strings.TrimSpace(task); trimmed != "" {
						tasks = append(tasks, trimmed)
					}
				}
				if len(tasks) > 0 {
					b.WriteString("  Open tasks: " + truncateRunes(strings.Join(tasks, "; "), 300) + "\n")
				}
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}
func (s *Store) ApplyDreamPlan(ctx context.Context, scope, botID string, plan *DreamPlan, now time.Time) (*DreamApplyResult, error) {
	return s.ApplyDreamPlanWithContext(ctx, scope, botID, plan, now, DreamApplyContext{SourceBotID: strings.TrimSpace(botID)})
}
func (s *Store) ApplyDreamPlanWithContext(ctx context.Context, scope, botID string, plan *DreamPlan, now time.Time, applyCtx DreamApplyContext) (*DreamApplyResult, error) {
	if s == nil {
		return nil, fmt.Errorf("%w: store is nil", ErrInvalidRequest)
	}
	if plan == nil {
		return nil, fmt.Errorf("%w: plan is nil", ErrInvalidRequest)
	}
	normScope, err := NormalizeScope(scope, botID)
	if err != nil {
		return nil, err
	}
	if normScope == ScopeAll {
		return nil, fmt.Errorf("%w: dream scope must be global or bot", ErrInvalidScope)
	}
	if botID = strings.TrimSpace(botID); normScope == ScopeGlobal {
		botID = ""
	} else if err := validateBotID(botID); err != nil {
		return nil, err
	}
	zzIf(strings.TrimSpace(applyCtx.SourceBotID) == "" && normScope == ScopeBot, func() { applyCtx.SourceBotID = botID })
	applyCtx.SessionIDs = dedupeTrimmed(applyCtx.SessionIDs, DreamMaxEvidenceEntries)
	zzIf(now.IsZero(), func() { now = s.now() })
	now = now.UTC()
	res := &DreamApplyResult{TouchedItemIDs: make(map[string]bool)}
	var diaryOps []string
	dedupIdx, globalActiveTouched, nowISO, todayStr := s.loadDreamDedupIndex(ctx), false, now.Format(time.RFC3339), now.Format("2006-01-02")
	var initBots []string
	if b := strings.TrimSpace(applyCtx.SourceBotID); b != "" {
		initBots = []string{b}
	}
	initSourceSession := ""
	zzIf(len(applyCtx.SessionIDs) > 0, func() { initSourceSession = applyCtx.SessionIDs[len(applyCtx.SessionIDs)-1] })
	for _, op := range plan.Operations {
		act := strings.ToUpper(strings.TrimSpace(op.Action))
		if act == DreamActionNoop || act == "" {
			res.Skipped++
			continue
		}
		opScope, opBotID := normScope, botID
		if act == DreamActionAdd {
			reqScope, reqBotID := strings.ToLower(strings.TrimSpace(op.Scope)), strings.TrimSpace(op.BotID)
			if normScope == ScopeGlobal {
				if (reqScope != "" && reqScope != ScopeGlobal) || reqBotID != "" {
					res.Blocked++
					res.Warnings = append(res.Warnings, fmt.Sprintf("blocked ADD: global dream cannot write into bot %q", reqBotID))
					continue
				}
				opScope, opBotID = ScopeGlobal, ""
			} else {
				if reqBotID != "" && reqBotID != botID {
					res.Blocked++
					res.Warnings = append(res.Warnings, fmt.Sprintf("blocked ADD: dream for bot %q cannot write into bot %q", botID, reqBotID))
					continue
				}
				if reqScope == ScopeGlobal {
					if applyCtx.PrivateSessions {
						res.Blocked++
						res.Warnings = append(res.Warnings, fmt.Sprintf("blocked ADD: private bot %q cannot write into global memory", botID))
						continue
					}
					opScope, opBotID = ScopeGlobal, ""
				} else if reqScope != "" && reqScope != ScopeBot {
					res.Blocked++
					res.Warnings = append(res.Warnings, fmt.Sprintf("blocked ADD: invalid scope %q", op.Scope))
					continue
				}
			}
		}
		if secErr := CheckFields(map[string]string{"title": op.Title, "text": op.Text, "why": op.Why, "tags": strings.Join(op.Tags, " ")}); secErr != nil {
			res.Blocked++
			res.Warnings = append(res.Warnings, fmt.Sprintf("blocked %s by secret guard: %v", act, secErr))
			continue
		}
		switch act {
		case DreamActionAdd:
			if strings.TrimSpace(op.Text) == "" {
				res.Skipped++
				continue
			}
			title := DeriveTitle(op.Title, op.Text)
			if s.IsDismissed(ctx, opScope, opBotID, title, op.Text) {
				res.Blocked++
				res.Warnings = append(res.Warnings, fmt.Sprintf("blocked ADD %q: matches dismissed memory", title))
				continue
			}
			if fp := Fingerprint(opScope, opBotID, title, op.Text); dedupIdx.activeFPs[fp] {
				res.Skipped++
				continue
			}
			if opScope == ScopeBot {
				if dupID, dupTitle := dedupIdx.matchGlobalActive(title, op.Text); dupID != "" {
					res.Skipped++
					res.Warnings = append(res.Warnings, fmt.Sprintf("skipped bot ADD %q: duplicates global active memory %s (%q)", title, dupID, dupTitle))
					diaryOps = append(diaryOps, fmt.Sprintf("- SKIP `%s` (duplicates global `%s`): %s", opBotID, dupID, title))
					continue
				}
			}
			if candID := dedupIdx.lookupCandidate(opScope, opBotID, title, op.Text); candID != "" {
				promoted, reinforced, promoteReason, updatedFM, rErr := s.reinforceOrPromoteCandidate(ctx, candID, op, applyCtx, now)
				if rErr != nil {
					res.Blocked++
					res.Warnings = append(res.Warnings, fmt.Sprintf("REINFORCE %s failed: %v", candID, rErr))
					continue
				}
				if promoted {
					dedupIdx.recordAdded(candID, opScope, opBotID, StatusActive, updatedFM.Title, op.Text)
					res.Promoted++
					if opScope == ScopeGlobal {
						globalActiveTouched = true
						if isAutoNotifiableGlobalKind(updatedFM.Kind) {
							res.AutoActivatedGlobal = append(res.AutoActivatedGlobal, DreamAutoActivatedGlobalItem{
								ID:              candID,
								Kind:            updatedFM.Kind,
								Title:           updatedFM.Title,
								Text:            strings.TrimSpace(firstNonEmpty(op.Text, updatedFM.Title)),
								Why:             updatedFM.Why,
								Tags:            append([]string(nil), updatedFM.Tags...),
								Confidence:      updatedFM.Confidence,
								SourceBotID:     strings.TrimSpace(applyCtx.SourceBotID),
								SourceProjectID: strings.TrimSpace(firstNonEmpty(op.SourceProjectID, applyCtx.SourceProjectID)),
								ActivatedAt:     nowISO,
							})
						}
					}
					diaryOps = append(diaryOps, fmt.Sprintf("- PROMOTE `%s` (%s/%s, %s): %s", candID, opScope, updatedFM.Kind, promoteReason, updatedFM.Title))
					continue
				}
				if reinforced {
					res.Reinforced++
					diaryOps = append(diaryOps, fmt.Sprintf("- REINFORCE `%s` (%s/%s, evidence=%d): %s", candID, opScope, updatedFM.Kind, updatedFM.EvidenceCount, updatedFM.Title))
					continue
				}
				res.Skipped++
				continue
			}
			if opScope == ScopeGlobal {
				if dupID, dupTitle := dedupIdx.matchGlobalActive(title, op.Text); dupID != "" {
					res.Skipped++
					res.Warnings = append(res.Warnings, fmt.Sprintf("skipped global ADD %q: duplicates global active memory %s (%q)", title, dupID, dupTitle))
					diaryOps = append(diaryOps, fmt.Sprintf("- SKIP global (duplicates `%s`): %s", dupID, title))
					continue
				}
			}
			normKind := NormalizeKind(op.Kind)
			status, conf := dreamNewItemStatus(opScope, normKind, op.Confidence, op.Explicit), op.Confidence
			zzIf(conf <= 0, func() { conf = DefaultConfidence })
			evidenceCount := 1
			zzIf(len(applyCtx.SessionIDs) > evidenceCount, func() { evidenceCount = len(applyCtx.SessionIDs) })
			saved, saveErr := s.Save(ctx, SaveReq{Scope: opScope, BotID: opBotID, Kind: normKind, Title: title, Text: strings.TrimSpace(op.Text), Why: strings.TrimSpace(firstNonEmpty(op.Why, op.Reason)), Tags: op.Tags, Status: status, Explicit: op.Explicit, Confidence: &conf, EvidenceCount: evidenceCount, EvidenceBots: initBots, EvidenceSessions: applyCtx.SessionIDs, EvidenceDates: []string{todayStr}, LastConfirmedAt: nowISO, ValidFrom: strings.TrimSpace(op.ValidFrom), ValidUntil: strings.TrimSpace(op.ValidUntil), SourceSession: initSourceSession, SourceAuthor: AuthorDream})
			if saveErr != nil {
				res.Blocked++
				res.Warnings = append(res.Warnings, fmt.Sprintf("ADD failed: %v", saveErr))
				continue
			}
			dedupIdx.recordAdded(saved.Item.ID, opScope, opBotID, saved.Item.Status, saved.Item.Title, saved.Item.Text)
			res.Added++
			if opScope == ScopeGlobal && saved.Item.Status == StatusActive {
				globalActiveTouched = true
				if isAutoNotifiableGlobalKind(saved.Item.Kind) {
					res.AutoActivatedGlobal = append(res.AutoActivatedGlobal, DreamAutoActivatedGlobalItem{
						ID:              saved.Item.ID,
						Kind:            saved.Item.Kind,
						Title:           saved.Item.Title,
						Text:            saved.Item.Text,
						Why:             saved.Item.Why,
						Tags:            append([]string(nil), saved.Item.Tags...),
						Confidence:      saved.Item.Confidence,
						SourceBotID:     strings.TrimSpace(applyCtx.SourceBotID),
						SourceProjectID: strings.TrimSpace(firstNonEmpty(op.SourceProjectID, applyCtx.SourceProjectID)),
						ActivatedAt:     nowISO,
					})
				}
			}
			diaryOps = append(diaryOps, fmt.Sprintf("- ADD `%s` (%s/%s, status=%s): %s", saved.Item.ID, opScope, saved.Item.Kind, saved.Item.Status, saved.Item.Title))
		case DreamActionUpdate:
			targetID := strings.TrimSpace(op.ID)
			if targetID == "" {
				res.Skipped++
				continue
			}
			_, _, existingFM, existingBody, loadErr := s.loadItemByID(ctx, targetID)
			if loadErr != nil {
				res.Skipped++
				res.Warnings = append(res.Warnings, fmt.Sprintf("UPDATE %s skipped: %v", targetID, loadErr))
				continue
			}
			if !dreamOwnsItem(normScope, botID, existingFM) {
				res.Blocked++
				res.Warnings = append(res.Warnings, fmt.Sprintf("blocked UPDATE %s: item outside dream scope (%s/%s)", targetID, normScope, botID))
				continue
			}
			if existingFM.Pin {
				res.Blocked++
				res.Warnings = append(res.Warnings, fmt.Sprintf("blocked UPDATE %s: item is pinned", targetID))
				continue
			}
			titleChanged := strings.TrimSpace(op.Title) != ""
			textChanged := strings.TrimSpace(op.Text) != ""
			if titleChanged || textChanged {
				checkText := existingBody
				if v := strings.TrimSpace(op.Text); v != "" {
					checkText = v
				}
				checkTitle := existingFM.Title
				if v := strings.TrimSpace(op.Title); v != "" {
					checkTitle = DeriveTitle(v, checkText)
				}
				ownerID := existingFM.BotID
				if existingFM.Scope == ScopeProject {
					ownerID = existingFM.ProjectID
				}
				if s.IsDismissed(ctx, existingFM.Scope, ownerID, checkTitle, checkText) {
					res.Blocked++
					res.Warnings = append(res.Warnings, fmt.Sprintf("blocked UPDATE %s: resulting item matches dismissed memory", targetID))
					continue
				}
			}
			patch := PatchReq{}
			if strings.TrimSpace(op.Title) != "" {
				v := strings.TrimSpace(op.Title)
				patch.Title = &v
			}
			if strings.TrimSpace(op.Text) != "" {
				v := strings.TrimSpace(op.Text)
				patch.Text = &v
			}
			if strings.TrimSpace(op.Kind) != "" {
				v := NormalizeKind(op.Kind)
				patch.Kind = &v
			}
			if strings.TrimSpace(op.Why) != "" {
				v := strings.TrimSpace(op.Why)
				patch.Why = &v
			}
			if len(op.Tags) > 0 {
				t := NormalizeTags(op.Tags)
				patch.Tags = &t
			}
			if op.Confidence > 0 {
				c := op.Confidence
				patch.Confidence = &c
			}
			if strings.TrimSpace(op.ValidUntil) != "" {
				v := strings.TrimSpace(op.ValidUntil)
				patch.ValidUntil = &v
			}
			updated, patchErr := s.Patch(ctx, targetID, patch)
			if patchErr != nil {
				res.Blocked++
				res.Warnings = append(res.Warnings, fmt.Sprintf("UPDATE %s failed: %v", targetID, patchErr))
				continue
			}
			res.Updated++
			res.TouchedItemIDs[updated.ID] = true
			diaryOps = append(diaryOps, fmt.Sprintf("- UPDATE `%s`: %s", updated.ID, updated.Title))
		case DreamActionSupersede:
			targetID := strings.TrimSpace(op.ID)
			if targetID == "" || strings.TrimSpace(op.Text) == "" {
				res.Skipped++
				continue
			}
			_, _, existingFM, _, loadErr := s.loadItemByID(ctx, targetID)
			if loadErr != nil {
				res.Skipped++
				res.Warnings = append(res.Warnings, fmt.Sprintf("SUPERSEDE %s skipped: %v", targetID, loadErr))
				continue
			}
			if !dreamOwnsItem(normScope, botID, existingFM) {
				res.Blocked++
				res.Warnings = append(res.Warnings, fmt.Sprintf("blocked SUPERSEDE %s: item outside dream scope (%s/%s)", targetID, normScope, botID))
				continue
			}
			if existingFM.Pin {
				res.Blocked++
				res.Warnings = append(res.Warnings, fmt.Sprintf("blocked SUPERSEDE %s: item is pinned", targetID))
				continue
			}
			created, blocked, saveErr := s.dreamSupersedeReplacement(ctx, existingFM, op, applyCtx, initBots, initSourceSession, nowISO, todayStr)
			if blocked {
				res.Blocked++
				res.Warnings = append(res.Warnings, fmt.Sprintf("blocked SUPERSEDE %s: replacement matches dismissed memory", targetID))
				continue
			}
			if saveErr != nil {
				res.Blocked++
				res.Warnings = append(res.Warnings, fmt.Sprintf("SUPERSEDE %s create failed: %v", targetID, saveErr))
				continue
			}
			if created.Item.Status == StatusActive {
				supStatus, supBy, validUntil := StatusSuperseded, created.Item.ID, nowISO
				if _, pErr := s.Patch(ctx, targetID, PatchReq{Status: &supStatus, SupersededBy: &supBy, ValidUntil: &validUntil}); pErr != nil {
					res.Warnings = append(res.Warnings, fmt.Sprintf("SUPERSEDE %s mark old failed: %v", targetID, pErr))
				}
				if existingFM.Scope == ScopeGlobal {
					globalActiveTouched = true
					if isAutoNotifiableGlobalKind(created.Item.Kind) {
						res.AutoActivatedGlobal = append(res.AutoActivatedGlobal, DreamAutoActivatedGlobalItem{
							ID:              created.Item.ID,
							Kind:            created.Item.Kind,
							Title:           created.Item.Title,
							Text:            created.Item.Text,
							Why:             created.Item.Why,
							Tags:            append([]string(nil), created.Item.Tags...),
							Confidence:      created.Item.Confidence,
							SourceBotID:     strings.TrimSpace(applyCtx.SourceBotID),
							SourceProjectID: strings.TrimSpace(firstNonEmpty(op.SourceProjectID, applyCtx.SourceProjectID)),
							ActivatedAt:     nowISO,
						})
					}
				}
			}
			res.Superseded++
			res.TouchedItemIDs[targetID] = true
			diaryOps = append(diaryOps, fmt.Sprintf("- SUPERSEDE `%s` -> `%s`: %s", targetID, created.Item.ID, created.Item.Title))
		case DreamActionArchive:
			targetID := strings.TrimSpace(op.ID)
			if targetID == "" {
				res.Skipped++
				continue
			}
			_, _, existingFM, _, loadErr := s.loadItemByID(ctx, targetID)
			if loadErr != nil {
				res.Skipped++
				res.Warnings = append(res.Warnings, fmt.Sprintf("ARCHIVE %s skipped: %v", targetID, loadErr))
				continue
			}
			if !dreamOwnsItem(normScope, botID, existingFM) {
				res.Blocked++
				res.Warnings = append(res.Warnings, fmt.Sprintf("blocked ARCHIVE %s: item outside dream scope (%s/%s)", targetID, normScope, botID))
				continue
			}
			if existingFM.Pin {
				res.Blocked++
				res.Warnings = append(res.Warnings, fmt.Sprintf("blocked ARCHIVE %s: item is pinned", targetID))
				continue
			}
			if _, fErr := s.Forget(ctx, targetID, ForgetOpts{Reason: op.Reason}); fErr != nil {
				res.Blocked++
				res.Warnings = append(res.Warnings, fmt.Sprintf("ARCHIVE %s failed: %v", targetID, fErr))
				continue
			}
			res.Archived++
			diaryOps = append(diaryOps, fmt.Sprintf("- ARCHIVE `%s`: %s", targetID, existingFM.Title))
		}
	}
	s.maintainScopeHygiene(ctx, normScope, botID, now, res, &diaryOps)
	if normScope == ScopeBot && !applyCtx.PrivateSessions {
		zzIf(s.maintainScopeHygiene(ctx, ScopeGlobal, "", now, res, &diaryOps), func() { globalActiveTouched = true })
	}
	if applyCtx.DeferIndexRewrite {
		res.IndexDeferred = true
	} else {
		idxDoc, err := s.RebuildIndex(ctx, normScope, botID)
		if err != nil {
			return res, err
		}
		res.IndexPath, res.IndexLines = idxDoc.Path, idxDoc.Lines
	}
	if globalActiveTouched && normScope != ScopeGlobal && !applyCtx.DeferGlobalIndexRewrite {
		if _, gErr := s.RebuildIndex(ctx, ScopeGlobal, ""); gErr != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("rebuild global index failed: %v", gErr))
		}
	}
	diaryPath, err := s.appendDreamDiary(ctx, normScope, botID, plan.Summary, diaryOps, res, now)
	if err != nil {
		return res, err
	}
	res.DiaryPath = diaryPath
	return res, nil
}

func (s *Store) dreamSupersedeReplacement(ctx context.Context, existingFM Frontmatter, op DreamOp, applyCtx DreamApplyContext, initBots []string, initSourceSession, nowISO, todayStr string) (*SaveResult, bool, error) {
	title := DeriveTitle(firstNonEmpty(op.Title, existingFM.Title), op.Text)
	ownerID := existingFM.BotID
	if existingFM.Scope == ScopeProject {
		ownerID = existingFM.ProjectID
	}
	if s.IsDismissed(ctx, existingFM.Scope, ownerID, title, op.Text) {
		return nil, true, nil
	}
	normKind := NormalizeKind(firstNonEmpty(op.Kind, existingFM.Kind))
	status, conf := dreamNewItemStatus(existingFM.Scope, normKind, op.Confidence, op.Explicit), op.Confidence
	zzIf(conf <= 0, func() { conf = DefaultConfidence })
	created, err := s.Save(ctx, SaveReq{
		Scope:            existingFM.Scope,
		BotID:            existingFM.BotID,
		ProjectID:        existingFM.ProjectID,
		Kind:             normKind,
		Title:            title,
		Text:             strings.TrimSpace(op.Text),
		Why:              strings.TrimSpace(firstNonEmpty(op.Why, op.Reason)),
		Tags:             mergeTags(existingFM.Tags, op.Tags),
		Status:           status,
		Explicit:         op.Explicit,
		Confidence:       &conf,
		EvidenceCount:    1,
		EvidenceBots:     initBots,
		EvidenceSessions: applyCtx.SessionIDs,
		EvidenceDates:    []string{todayStr},
		LastConfirmedAt:  nowISO,
		ValidFrom:        strings.TrimSpace(firstNonEmpty(op.ValidFrom, nowISO)),
		SourceSession:    initSourceSession,
		SourceAuthor:     AuthorDream,
	})
	return created, false, err
}
