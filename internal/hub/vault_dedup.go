package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/secretstore"
	"bot-hub/internal/state"
	"bot-hub/internal/vault"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

const vaultMergeRedirectsMetaKey = "vault_merge_redirects"

var ErrVaultSystemManagedProtected = errors.New("system-managed vault item is protected from merge deletion")

// VaultSystemConfigRef identifies a global config APIKeyVaultRef slot binding.
type VaultSystemConfigRef struct {
	Slot     string `json:"slot"`
	LabelKey string `json:"labelKey"`
	ItemID   string `json:"itemId,omitempty"`
	FromID   string `json:"fromId,omitempty"`
	ToID     string `json:"toId,omitempty"`
}

// VaultBotRef identifies a bot EnvRefs binding.
type VaultBotRef struct {
	BotID   string `json:"botId"`
	BotName string `json:"botName"`
	ItemID  string `json:"itemId,omitempty"`
	FromID  string `json:"fromId,omitempty"`
	ToID    string `json:"toId,omitempty"`
}

// VaultRoutineRef identifies a routine schedule EnvRefs binding.
type VaultRoutineRef struct {
	BotID       string `json:"botId"`
	BotName     string `json:"botName"`
	RoutineID   string `json:"routineId"`
	RoutineName string `json:"routineName"`
	ItemID      string `json:"itemId,omitempty"`
	FromID      string `json:"fromId,omitempty"`
	ToID        string `json:"toId,omitempty"`
}

// VaultCustomHarnessRef identifies a custom harness EnvRefs binding.
type VaultCustomHarnessRef struct {
	HarnessID string `json:"harnessId"`
	Label     string `json:"label"`
	ItemID    string `json:"itemId,omitempty"`
	FromID    string `json:"fromId,omitempty"`
	ToID      string `json:"toId,omitempty"`
}

// VaultRefMigrationSummary enumerates all external and internal references
// affected by merging loser vault item IDs into winner item IDs.
type VaultRefMigrationSummary struct {
	TotalRefs       int                     `json:"totalRefs"`
	SystemConfigs   []VaultSystemConfigRef  `json:"systemConfigs"`
	Bots            []VaultBotRef           `json:"bots"`
	Routines        []VaultRoutineRef       `json:"routines"`
	CustomHarnesses []VaultCustomHarnessRef `json:"customHarnesses"`
	TrashedBots     int                     `json:"trashedBots"`
	PendingSecrets  int                     `json:"pendingSecrets"`
	IntraVaultRefs  int                     `json:"intraVaultRefs"`
}

func newEmptyVaultRefMigrationSummary() VaultRefMigrationSummary {
	return VaultRefMigrationSummary{
		SystemConfigs:   []VaultSystemConfigRef{},
		Bots:            []VaultBotRef{},
		Routines:        []VaultRoutineRef{},
		CustomHarnesses: []VaultCustomHarnessRef{},
	}
}

func (s *VaultRefMigrationSummary) recomputeTotal() {
	if s == nil {
		return
	}
	if s.SystemConfigs == nil {
		s.SystemConfigs = []VaultSystemConfigRef{}
	}
	if s.Bots == nil {
		s.Bots = []VaultBotRef{}
	}
	if s.Routines == nil {
		s.Routines = []VaultRoutineRef{}
	}
	if s.CustomHarnesses == nil {
		s.CustomHarnesses = []VaultCustomHarnessRef{}
	}
	s.TotalRefs = len(s.SystemConfigs) + len(s.Bots) + len(s.Routines) + len(s.CustomHarnesses) + s.TrashedBots + s.PendingSecrets + s.IntraVaultRefs
}

func (s *VaultRefMigrationSummary) mergeFrom(other VaultRefMigrationSummary) {
	if s == nil {
		return
	}
	s.SystemConfigs = append(s.SystemConfigs, other.SystemConfigs...)
	s.Bots = append(s.Bots, other.Bots...)
	s.Routines = append(s.Routines, other.Routines...)
	s.CustomHarnesses = append(s.CustomHarnesses, other.CustomHarnesses...)
	s.TrashedBots += other.TrashedBots
	s.PendingSecrets += other.PendingSecrets
	s.IntraVaultRefs += other.IntraVaultRefs
	s.recomputeTotal()
}

// VaultDedupScanRequest configures POST /api/vault/dedup/scan.
type VaultDedupScanRequest struct {
	Kind           string `json:"kind,omitempty"`
	IncludeIgnored bool   `json:"includeIgnored,omitempty"`
}

// VaultDedupScanSummary holds aggregate duplicate scan counters.
type VaultDedupScanSummary struct {
	TotalScanned   int `json:"totalScanned"`
	TotalGroups    int `json:"totalGroups"`
	SafeGroups     int `json:"safeGroups"`
	ConflictGroups int `json:"conflictGroups"`
	IgnoredCount   int `json:"ignoredCount"`
	ReducibleItems int `json:"reducibleItems"`
}

// VaultDedupGroupView extends vault.DedupGroup with Pebble reference migration metadata.
type VaultDedupGroupView struct {
	vault.DedupGroup
	Tier              string                   `json:"tier"`
	SystemManagedSlot string                   `json:"systemManagedSlot,omitempty"`
	RefUsageByItemID  map[string]int           `json:"refUsageByItemId"`
	RefMigrations     VaultRefMigrationSummary `json:"refMigrations"`
}

// VaultDedupScanResponse is returned by POST /api/vault/dedup/scan.
type VaultDedupScanResponse struct {
	Summary        VaultDedupScanSummary      `json:"summary"`
	SafeGroups     []VaultDedupGroupView      `json:"safeGroups"`
	ConflictGroups []VaultDedupGroupView      `json:"conflictGroups"`
	Groups         []VaultDedupGroupView      `json:"groups"`
	IgnoredPairs   []vault.DedupIgnorePayload `json:"ignoredPairs"`
}

// VaultDedupMergePlanInput specifies a single merge plan in preview/merge requests.
// Supports both pebble-kit field names (itemIds/winnerId/fieldSelections) and
// keepId/mergeIds/fieldChoices aliases.
type VaultDedupMergePlanInput struct {
	ItemIDs         []string          `json:"itemIds,omitempty"`
	WinnerID        string            `json:"winnerId,omitempty"`
	KeepID          string            `json:"keepId,omitempty"`
	MergeIDs        []string          `json:"mergeIds,omitempty"`
	FieldSelections map[string]string `json:"fieldSelections,omitempty"`
	FieldChoices    map[string]string `json:"fieldChoices,omitempty"`
	TitleOverride   *string           `json:"titleOverride,omitempty"`
	NoteOverride    *string           `json:"noteOverride,omitempty"`
}

func (p VaultDedupMergePlanInput) normalized() (itemIDs []string, winnerID string, selections map[string]string) {
	winnerID = strings.TrimSpace(p.WinnerID)
	if winnerID == "" {
		winnerID = strings.TrimSpace(p.KeepID)
	}
	seen := make(map[string]struct{}, len(p.ItemIDs)+len(p.MergeIDs)+1)
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" {
			return
		}
		if _, ok := seen[id]; ok {
			return
		}
		seen[id] = struct{}{}
		itemIDs = append(itemIDs, id)
	}
	if winnerID != "" {
		add(winnerID)
	}
	for _, id := range p.ItemIDs {
		add(id)
	}
	for _, id := range p.MergeIDs {
		add(id)
	}
	if len(p.FieldSelections) > 0 || len(p.FieldChoices) > 0 {
		selections = make(map[string]string, len(p.FieldSelections)+len(p.FieldChoices))
		for k, v := range p.FieldChoices {
			if tk := strings.TrimSpace(k); tk != "" && strings.TrimSpace(v) != "" {
				selections[tk] = strings.TrimSpace(v)
			}
		}
		for k, v := range p.FieldSelections {
			if tk := strings.TrimSpace(k); tk != "" && strings.TrimSpace(v) != "" {
				selections[tk] = strings.TrimSpace(v)
			}
		}
	}
	return itemIDs, winnerID, selections
}

// VaultDedupPreviewRequest configures POST /api/vault/dedup/preview.
type VaultDedupPreviewRequest struct {
	Mode                         string                     `json:"mode,omitempty"` // "safe_all" | "manual"
	GroupIDs                     []string                   `json:"groupIds,omitempty"`
	Plans                        []VaultDedupMergePlanInput `json:"plans,omitempty"`
	ItemIDs                      []string                   `json:"itemIds,omitempty"`
	WinnerID                     string                     `json:"winnerId,omitempty"`
	KeepID                       string                     `json:"keepId,omitempty"`
	MergeIDs                     []string                   `json:"mergeIds,omitempty"`
	FieldSelections              map[string]string          `json:"fieldSelections,omitempty"`
	FieldChoices                 map[string]string          `json:"fieldChoices,omitempty"`
	TitleOverride                *string                    `json:"titleOverride,omitempty"`
	NoteOverride                 *string                    `json:"noteOverride,omitempty"`
	RevealSecrets                bool                       `json:"revealSecrets,omitempty"`
	ConfirmSystemManagedSameSlot bool                       `json:"confirmSystemManagedSameSlot,omitempty"`
}

// VaultMergeWarning highlights non-blocking or confirmation-gated advisories.
type VaultMergeWarning struct {
	Code    string   `json:"code"`
	Message string   `json:"message"`
	ItemIDs []string `json:"itemIds,omitempty"`
}

// VaultMergePlanPreview describes one merged group preview and its reference migrations.
type VaultMergePlanPreview struct {
	GroupID               string                   `json:"groupId,omitempty"`
	Kind                  string                   `json:"kind"`
	Subkind               string                   `json:"subkind,omitempty"`
	WinnerID              string                   `json:"winnerId"`
	LoserIDs              []string                 `json:"loserIds"`
	HasUnresolvedConflict bool                     `json:"hasUnresolvedConflict"`
	UnresolvedFields      []string                 `json:"unresolvedFields"`
	FieldDiffs            []vault.FieldDiff        `json:"fieldDiffs"`
	ResultSummary         vault.ItemSummary        `json:"resultSummary"`
	RefMigrations         VaultRefMigrationSummary `json:"refMigrations"`
	SystemManagedSlot     string                   `json:"systemManagedSlot,omitempty"`
}

// VaultDedupPreviewResponse is returned by POST /api/vault/dedup/preview.
type VaultDedupPreviewResponse struct {
	Groups            []VaultMergePlanPreview  `json:"groups"`
	TotalMergedGroups int                      `json:"totalMergedGroups"`
	TotalRemovedItems int                      `json:"totalRemovedItems"`
	RefMigrations     VaultRefMigrationSummary `json:"refMigrations"`
	Warnings          []VaultMergeWarning      `json:"warnings"`
}

// VaultDedupMergeRequest configures POST /api/vault/dedup/merge.
type VaultDedupMergeRequest struct {
	Mode                         string                     `json:"mode,omitempty"` // "safe_all" | "manual"
	GroupIDs                     []string                   `json:"groupIds,omitempty"`
	Plans                        []VaultDedupMergePlanInput `json:"plans,omitempty"`
	ItemIDs                      []string                   `json:"itemIds,omitempty"`
	WinnerID                     string                     `json:"winnerId,omitempty"`
	KeepID                       string                     `json:"keepId,omitempty"`
	MergeIDs                     []string                   `json:"mergeIds,omitempty"`
	FieldSelections              map[string]string          `json:"fieldSelections,omitempty"`
	FieldChoices                 map[string]string          `json:"fieldChoices,omitempty"`
	TitleOverride                *string                    `json:"titleOverride,omitempty"`
	NoteOverride                 *string                    `json:"noteOverride,omitempty"`
	ConfirmSystemManagedSameSlot bool                       `json:"confirmSystemManagedSameSlot,omitempty"`
}

// VaultDedupMergeResponse is returned by POST /api/vault/dedup/merge.
type VaultDedupMergeResponse struct {
	OK                     bool                     `json:"ok"`
	MergedGroups           int                      `json:"mergedGroups"`
	EliminatedItems        int                      `json:"eliminatedItems"`
	RemovedItemIDs         []string                 `json:"removedItemIds"`
	ReplacedMap            map[string]string        `json:"replacedMap"`
	Winners                []vault.ItemSummary      `json:"winners"`
	SkippedGroups          []string                 `json:"skippedGroups"`
	InternalRefsUpdated    []string                 `json:"internalRefsUpdated"`
	RefMigrations          VaultRefMigrationSummary `json:"refMigrations"`
	SSHConfigSynced        bool                     `json:"sshConfigSynced"`
	SSHConfigSyncAvailable bool                     `json:"sshConfigSyncAvailable"`
}

// --- Canonical Merge Redirects (for snapshot restore & cross-host task compatibility) ---

func (h *Hub) loadVaultMergeRedirectsLocked() map[string]string {
	if h.vaultRedirectsLoaded {
		if h.vaultRedirects == nil {
			h.vaultRedirects = make(map[string]string)
		}
		return h.vaultRedirects
	}
	h.vaultRedirectsLoaded = true
	h.vaultRedirects = make(map[string]string)
	if h.store != nil {
		if raw := strings.TrimSpace(h.store.GetMeta(vaultMergeRedirectsMetaKey)); raw != "" {
			var parsed map[string]string
			if json.Unmarshal([]byte(raw), &parsed) == nil {
				for k, v := range parsed {
					tk, tv := strings.TrimSpace(k), strings.TrimSpace(v)
					if tk != "" && tv != "" && tk != tv {
						h.vaultRedirects[tk] = tv
					}
				}
			}
		}
	}
	return h.vaultRedirects
}

func resolveRedirectChain(redirects map[string]string, id string) string {
	cur := strings.TrimSpace(id)
	if cur == "" || len(redirects) == 0 {
		return cur
	}
	seen := make(map[string]struct{}, 4)
	for hop := 0; hop < 16; hop++ {
		next, ok := redirects[cur]
		if !ok || next == "" || next == cur {
			break
		}
		if _, cycle := seen[next]; cycle {
			break
		}
		seen[cur] = struct{}{}
		cur = next
	}
	return cur
}

func (h *Hub) recordVaultMergeRedirects(replacedMap map[string]string) error {
	if h == nil || len(replacedMap) == 0 {
		return nil
	}
	h.vaultMu.Lock()
	redirects := h.loadVaultMergeRedirectsLocked()
	changed := false
	for loser, winner := range replacedMap {
		l, w := strings.TrimSpace(loser), strings.TrimSpace(winner)
		if l == "" || w == "" || l == w {
			continue
		}
		w = resolveRedirectChain(redirects, w)
		if w == l {
			continue
		}
		if redirects[l] != w {
			redirects[l] = w
			changed = true
		}
	}
	if changed {
		// Collapse transitive chains (A -> B -> C becomes A -> C).
		for k, v := range redirects {
			final := resolveRedirectChain(redirects, v)
			if final != "" && final != k && final != v {
				redirects[k] = final
			}
		}
	}
	var encoded string
	if changed {
		if raw, err := json.Marshal(redirects); err == nil {
			encoded = string(raw)
		}
	}
	h.vaultMu.Unlock()
	if changed && encoded != "" && h.store != nil {
		return h.store.SetMeta(vaultMergeRedirectsMetaKey, encoded)
	}
	return nil
}

// ResolveCanonicalVaultID follows persisted merge redirects (A -> B -> C) to
// return the canonical active Vault item ID. Safe for concurrent use by
// runtime env injection, config key resolution, snapshot rollback, and remote tasks.
func (h *Hub) ResolveCanonicalVaultID(id string) string {
	clean := strings.TrimSpace(id)
	if h == nil || clean == "" {
		return clean
	}
	h.vaultMu.Lock()
	redirects := h.loadVaultMergeRedirectsLocked()
	res := resolveRedirectChain(redirects, clean)
	h.vaultMu.Unlock()
	return res
}

// --- Reference Inventory & System-Managed Protection ---

type vaultRefInventory struct {
	refCounts         map[string]int
	activeConfigSlots map[string]string // itemID -> slot ("background_model" | ...)
	systemConfigs     []VaultSystemConfigRef
	bots              []VaultBotRef
	routines          []VaultRoutineRef
	customHarnesses   []VaultCustomHarnessRef
	trashedBots       map[string]int // itemID -> count of trashed bot references
	pendingSecrets    map[string]int // itemID -> count of pending secret references
	intraVaultRefs    map[string]int // itemID -> count of payment_card.BillingAddressID refs
}

func systemConfigSlotLabelKey(slot string) string {
	switch slot {
	case "background_model":
		return "vaultRefSlotBackgroundModel"
	case "voice_polish":
		return "vaultRefSlotVoicePolish"
	case "voice_asr":
		return "vaultRefSlotVoiceASR"
	case "memory_embedding":
		return "vaultRefSlotMemoryEmbedding"
	default:
		return "vaultRefMigrateSystemConfig"
	}
}

func systemConfigSlotByTitle(title string) string {
	switch strings.TrimSpace(title) {
	case configVaultSlotBackgroundModel:
		return "background_model"
	case configVaultSlotVoicePolish:
		return "voice_polish"
	case configVaultSlotVoiceASR:
		return "voice_asr"
	case configVaultSlotMemoryEmbed:
		return "memory_embedding"
	default:
		if strings.HasPrefix(strings.TrimSpace(title), "pebble.config.") {
			return strings.TrimSpace(title)
		}
		return ""
	}
}

func systemManagedSlotForRecord(rec vault.StoredRecord, activeConfigSlots map[string]string) string {
	if slot := strings.TrimSpace(activeConfigSlots[rec.ID]); slot != "" {
		return slot
	}
	if slot := systemConfigSlotByTitle(rec.Title); slot != "" {
		return slot
	}
	if strings.EqualFold(strings.TrimSpace(rec.ExternalSource), vault.ExternalSourcePebbleSystem) {
		return "managed:" + rec.ID
	}
	for _, t := range rec.Tags {
		if strings.EqualFold(strings.TrimSpace(t), configVaultManagedTag) ||
			strings.EqualFold(strings.TrimSpace(t), vault.TagSystemManaged) {
			return "managed:" + rec.ID
		}
	}
	return ""
}

func isHardKitProtected(rec vault.StoredRecord) bool {
	if strings.EqualFold(strings.TrimSpace(rec.ExternalSource), vault.ExternalSourcePebbleSystem) {
		return true
	}
	for _, t := range rec.Tags {
		if strings.EqualFold(strings.TrimSpace(t), vault.TagSystemManaged) {
			return true
		}
	}
	return false
}

func (h *Hub) collectVaultRefInventory(allActive []vault.StoredRecord) vaultRefInventory {
	inv := vaultRefInventory{
		refCounts:         make(map[string]int),
		activeConfigSlots: make(map[string]string),
		trashedBots:       make(map[string]int),
		pendingSecrets:    make(map[string]int),
		intraVaultRefs:    make(map[string]int),
	}
	if h == nil {
		return inv
	}

	h.lanesMu.RLock()
	if h.cfg != nil {
		addConfigRef := func(slot, vaultRef string) {
			if itemID := parseConfigVaultItemID(vaultRef); itemID != "" {
				inv.activeConfigSlots[itemID] = slot
				inv.refCounts[itemID]++
				inv.systemConfigs = append(inv.systemConfigs, VaultSystemConfigRef{
					Slot:     slot,
					LabelKey: systemConfigSlotLabelKey(slot),
					ItemID:   itemID,
				})
			}
		}
		if h.cfg.BackgroundModel != nil {
			addConfigRef("background_model", h.cfg.BackgroundModel.APIKeyVaultRef)
		}
		if h.cfg.VoicePolishModel != nil {
			addConfigRef("voice_polish", h.cfg.VoicePolishModel.APIKeyVaultRef)
		}
		if h.cfg.VoiceASR != nil {
			addConfigRef("voice_asr", h.cfg.VoiceASR.APIKeyVaultRef)
		}
		if h.cfg.Memory != nil && h.cfg.Memory.Embedding != nil {
			addConfigRef("memory_embedding", h.cfg.Memory.Embedding.APIKeyVaultRef)
		}
		for _, ch := range h.cfg.CustomHarnesses {
			label := strings.TrimSpace(ch.Label)
			if label == "" {
				label = ch.ID
			}
			for _, ref := range ch.EnvRefs {
				if isVaultItemID(ref) {
					id := strings.TrimSpace(ref)
					inv.refCounts[id]++
					inv.customHarnesses = append(inv.customHarnesses, VaultCustomHarnessRef{
						HarnessID: ch.ID,
						Label:     label,
						ItemID:    id,
					})
				}
			}
		}
		for _, b := range h.cfg.Bots {
			botName := strings.TrimSpace(b.Name)
			if botName == "" {
				botName = b.ID
			}
			for _, ref := range b.EnvRefs {
				if isVaultItemID(ref) {
					id := strings.TrimSpace(ref)
					inv.refCounts[id]++
					inv.bots = append(inv.bots, VaultBotRef{
						BotID:   b.ID,
						BotName: botName,
						ItemID:  id,
					})
				}
			}
			for _, sc := range b.Schedules {
				rID := sc.EffectiveID()
				rName := strings.TrimSpace(sc.Name)
				if rName == "" {
					rName = rID
				}
				for _, ref := range sc.EnvRefs {
					if isVaultItemID(ref) {
						id := strings.TrimSpace(ref)
						inv.refCounts[id]++
						inv.routines = append(inv.routines, VaultRoutineRef{
							BotID:       b.ID,
							BotName:     botName,
							RoutineID:   rID,
							RoutineName: rName,
							ItemID:      id,
						})
					}
				}
			}
		}
	}
	h.lanesMu.RUnlock()

	if h.store != nil {
		if trashed, err := h.store.ListTrashedBots(); err == nil {
			for _, tb := range trashed {
				var bc config.BotConfig
				if json.Unmarshal([]byte(tb.BotJSON), &bc) != nil {
					continue
				}
				seenInTrash := make(map[string]bool)
				for _, ref := range bc.EnvRefs {
					if isVaultItemID(ref) {
						id := strings.TrimSpace(ref)
						inv.trashedBots[id]++
						if !seenInTrash[id] {
							inv.refCounts[id]++
							seenInTrash[id] = true
						}
					}
				}
				for _, sc := range bc.Schedules {
					for _, ref := range sc.EnvRefs {
						if isVaultItemID(ref) {
							id := strings.TrimSpace(ref)
							inv.trashedBots[id]++
							if !seenInTrash[id] {
								inv.refCounts[id]++
								seenInTrash[id] = true
							}
						}
					}
				}
			}
		}
	}

	h.secretsMu.Lock()
	for _, entry := range h.secrets {
		if entry == nil {
			continue
		}
		seenInEntry := make(map[string]bool)
		if id := strings.TrimSpace(entry.updateVaultItemID); id != "" {
			inv.pendingSecrets[id]++
			seenInEntry[id] = true
		}
		for _, pm := range entry.item.ProviderMatches {
			if strings.EqualFold(strings.TrimSpace(pm.Provider), "vault") {
				if id := strings.TrimSpace(pm.ItemID); id != "" && !seenInEntry[id] {
					inv.pendingSecrets[id]++
					seenInEntry[id] = true
				}
			}
		}
	}
	h.secretsMu.Unlock()

	for _, r := range allActive {
		if r.Kind == vault.KindPaymentCard {
			if addrID := strings.TrimSpace(r.BillingAddressID); addrID != "" {
				inv.intraVaultRefs[addrID]++
			}
		}
	}

	return inv
}

func (inv vaultRefInventory) migrationSummaryForMap(replacedMap map[string]string) VaultRefMigrationSummary {
	out := newEmptyVaultRefMigrationSummary()
	if len(replacedMap) == 0 {
		return out
	}
	for _, sc := range inv.systemConfigs {
		if toID, ok := replacedMap[sc.ItemID]; ok && toID != "" && toID != sc.ItemID {
			out.SystemConfigs = append(out.SystemConfigs, VaultSystemConfigRef{
				Slot:     sc.Slot,
				LabelKey: sc.LabelKey,
				FromID:   sc.ItemID,
				ToID:     toID,
			})
		}
	}
	for _, b := range inv.bots {
		if toID, ok := replacedMap[b.ItemID]; ok && toID != "" && toID != b.ItemID {
			out.Bots = append(out.Bots, VaultBotRef{
				BotID:   b.BotID,
				BotName: b.BotName,
				FromID:  b.ItemID,
				ToID:    toID,
			})
		}
	}
	for _, r := range inv.routines {
		if toID, ok := replacedMap[r.ItemID]; ok && toID != "" && toID != r.ItemID {
			out.Routines = append(out.Routines, VaultRoutineRef{
				BotID:       r.BotID,
				BotName:     r.BotName,
				RoutineID:   r.RoutineID,
				RoutineName: r.RoutineName,
				FromID:      r.ItemID,
				ToID:        toID,
			})
		}
	}
	for _, ch := range inv.customHarnesses {
		if toID, ok := replacedMap[ch.ItemID]; ok && toID != "" && toID != ch.ItemID {
			out.CustomHarnesses = append(out.CustomHarnesses, VaultCustomHarnessRef{
				HarnessID: ch.HarnessID,
				Label:     ch.Label,
				FromID:    ch.ItemID,
				ToID:      toID,
			})
		}
	}
	for loserID, toID := range replacedMap {
		if toID == "" || toID == loserID {
			continue
		}
		out.TrashedBots += inv.trashedBots[loserID]
		out.PendingSecrets += inv.pendingSecrets[loserID]
		out.IntraVaultRefs += inv.intraVaultRefs[loserID]
	}
	out.recomputeTotal()
	return out
}

func (inv vaultRefInventory) buildProtectedMap(allActive []vault.StoredRecord) (protected map[string]string, slotByID map[string]string) {
	protected = make(map[string]string)
	slotByID = make(map[string]string)
	for _, r := range allActive {
		if vault.IsInternalKind(r.Kind) {
			continue
		}
		if slot := systemManagedSlotForRecord(r, inv.activeConfigSlots); slot != "" {
			protected[r.ID] = slot
			slotByID[r.ID] = slot
		}
	}
	return protected, slotByID
}

func dedupGroupTier(g vault.DedupGroup) string {
	if g.Severity == vault.DedupSeveritySafe {
		if g.SubStatus == vault.DedupSubStatusIdentical {
			return "safe_identical"
		}
		return "safe_enrichable"
	}
	return "conflict"
}

// inspectPlanSystemManagedProtection validates system-managed protection rules for a
// merge plan and returns the tailored DedupOptions, enforced winnerID, slot name, and
// optional warning.
func (h *Hub) inspectPlanSystemManagedProtection(
	itemIDs []string,
	explicitWinnerID string,
	allowSameSlot bool,
	isPreview bool,
	recByID map[string]vault.StoredRecord,
	inv vaultRefInventory,
	baseProtected map[string]string,
	slotByID map[string]string,
) (opts vault.DedupOptions, resolvedWinnerID string, managedSlot string, warning *VaultMergeWarning, err error) {
	opts = vault.DedupOptions{
		ProtectedItemIDs:  make(map[string]string, len(baseProtected)),
		ExternalRefCounts: inv.refCounts,
	}
	for k, v := range baseProtected {
		opts.ProtectedItemIDs[k] = v
	}
	resolvedWinnerID = strings.TrimSpace(explicitWinnerID)

	var managedIDs []string
	slots := make(map[string]struct{})
	hasHardKitProtectedLoser := false
	for _, id := range itemIDs {
		if slot := slotByID[id]; slot != "" {
			managedIDs = append(managedIDs, id)
			slots[slot] = struct{}{}
		}
	}
	if len(managedIDs) == 0 {
		return opts, resolvedWinnerID, "", nil, nil
	}

	// Single system-managed item: it must be the winner, never a loser.
	if len(managedIDs) == 1 {
		onlyManaged := managedIDs[0]
		slot := slotByID[onlyManaged]
		if resolvedWinnerID != "" && resolvedWinnerID != onlyManaged {
			return opts, "", slot, nil, fmt.Errorf("%w: %s cannot be deleted as a merge loser", ErrVaultSystemManagedProtected, onlyManaged)
		}
		resolvedWinnerID = onlyManaged
		return opts, resolvedWinnerID, slot, nil, nil
	}

	// Multiple system-managed items: ONLY allowed if all share the exact same named
	// pebble.config.* slot (offline concurrent creation), never across different slots.
	if len(slots) > 1 {
		return opts, "", "", nil, fmt.Errorf("%w: cannot merge items from different system-managed config slots", ErrVaultSystemManagedProtected)
	}
	for s := range slots {
		managedSlot = s
	}
	if strings.HasPrefix(managedSlot, "managed:") {
		return opts, "", managedSlot, nil, fmt.Errorf("%w: cannot merge multiple protected system items", ErrVaultSystemManagedProtected)
	}

	// Find active config-bound item for this slot; it MUST remain the winner.
	requiredWinner := ""
	for _, id := range managedIDs {
		if inv.activeConfigSlots[id] == managedSlot {
			requiredWinner = id
			break
		}
	}
	if requiredWinner == "" {
		// Fall back to explicit winner if it is one of the managed items, else first sorted managed item.
		if resolvedWinnerID != "" && slices.Contains(managedIDs, resolvedWinnerID) {
			requiredWinner = resolvedWinnerID
		} else {
			sorted := append([]string(nil), managedIDs...)
			sort.Strings(sorted)
			requiredWinner = sorted[0]
		}
	}
	if resolvedWinnerID != "" && resolvedWinnerID != requiredWinner {
		return opts, "", managedSlot, nil, fmt.Errorf("%w: active config-bound item %s must remain the winner for slot %s", ErrVaultSystemManagedProtected, requiredWinner, managedSlot)
	}
	resolvedWinnerID = requiredWinner

	for _, id := range managedIDs {
		if id == requiredWinner {
			continue
		}
		if rec, ok := recByID[id]; ok && isHardKitProtected(rec) {
			hasHardKitProtectedLoser = true
		}
	}
	if hasHardKitProtectedLoser {
		return opts, "", managedSlot, nil, fmt.Errorf("%w: cannot delete pebble-kit managed item in slot %s", ErrVaultSystemManagedProtected, managedSlot)
	}

	if !isPreview && !allowSameSlot {
		return opts, "", managedSlot, nil, fmt.Errorf("%w: merging duplicate items in system-managed slot %s requires confirmSystemManagedSameSlot=true", ErrVaultSystemManagedProtected, managedSlot)
	}

	// Keep only requiredWinner protected so pebble-kit permits consolidating same-slot duplicates.
	for _, id := range managedIDs {
		if id != requiredWinner {
			delete(opts.ProtectedItemIDs, id)
		}
	}
	warning = &VaultMergeWarning{
		Code:    "system_managed_same_slot",
		Message: fmt.Sprintf("Consolidating duplicate items in system-managed slot %s; active item %s will be kept as winner.", managedSlot, requiredWinner),
		ItemIDs: managedIDs,
	}
	return opts, resolvedWinnerID, managedSlot, warning, nil
}

// --- Public Hub Dedup Operations ---

// ScanVaultDuplicates runs pebble-kit duplicate scanning enriched with Pebble's
// system-managed protection metadata and per-group external reference statistics.
func (h *Hub) ScanVaultDuplicates(req VaultDedupScanRequest) (VaultDedupScanResponse, error) {
	svc, err := h.EnsureVault()
	if err != nil {
		return VaultDedupScanResponse{}, err
	}
	allActive, err := h.store.ListVaultRecords(false)
	if err != nil {
		return VaultDedupScanResponse{}, err
	}
	inv := h.collectVaultRefInventory(allActive)
	protected, slotByID := inv.buildProtectedMap(allActive)

	scanRes, err := svc.ScanDuplicates(vault.DedupOptions{
		KindFilter:        strings.TrimSpace(req.Kind),
		ProtectedItemIDs:  protected,
		ExternalRefCounts: inv.refCounts,
		IncludeIgnored:    req.IncludeIgnored,
	})
	if err != nil {
		return VaultDedupScanResponse{}, err
	}
	ignoredPairs, err := svc.ListIgnoredPairs()
	if err != nil {
		ignoredPairs = []vault.DedupIgnorePayload{}
	}

	enrichGroup := func(g vault.DedupGroup) VaultDedupGroupView {
		if g.Items == nil {
			g.Items = []vault.ItemSummary{}
		}
		if g.ConflictFields == nil {
			g.ConflictFields = []string{}
		}
		if g.EnrichableFields == nil {
			g.EnrichableFields = []string{}
		}
		if g.FieldDiffs == nil {
			g.FieldDiffs = []vault.FieldDiff{}
		}
		refUsage := make(map[string]int, len(g.Items))
		replaced := make(map[string]string, len(g.Items))
		managedSlot := ""
		for _, it := range g.Items {
			refUsage[it.ID] = inv.refCounts[it.ID]
			if it.ID != g.RecommendedWinnerID && g.RecommendedWinnerID != "" {
				replaced[it.ID] = g.RecommendedWinnerID
			}
			if managedSlot == "" {
				if s := slotByID[it.ID]; s != "" && !strings.HasPrefix(s, "managed:") {
					managedSlot = s
				}
			}
		}
		return VaultDedupGroupView{
			DedupGroup:        g,
			Tier:              dedupGroupTier(g),
			SystemManagedSlot: managedSlot,
			RefUsageByItemID:  refUsage,
			RefMigrations:     inv.migrationSummaryForMap(replaced),
		}
	}

	safeViews := make([]VaultDedupGroupView, 0, len(scanRes.SafeGroups))
	conflictViews := make([]VaultDedupGroupView, 0, len(scanRes.ConflictGroups))
	allGroups := make([]VaultDedupGroupView, 0, len(scanRes.SafeGroups)+len(scanRes.ConflictGroups))
	reducible := 0
	for _, g := range scanRes.SafeGroups {
		v := enrichGroup(g)
		safeViews = append(safeViews, v)
		allGroups = append(allGroups, v)
		if len(g.Items) > 1 {
			reducible += len(g.Items) - 1
		}
	}
	for _, g := range scanRes.ConflictGroups {
		v := enrichGroup(g)
		conflictViews = append(conflictViews, v)
		allGroups = append(allGroups, v)
		if len(g.Items) > 1 {
			reducible += len(g.Items) - 1
		}
	}

	return VaultDedupScanResponse{
		Summary: VaultDedupScanSummary{
			TotalScanned:   scanRes.TotalScanned,
			TotalGroups:    len(allGroups),
			SafeGroups:     len(safeViews),
			ConflictGroups: len(conflictViews),
			IgnoredCount:   scanRes.IgnoredCount,
			ReducibleItems: reducible,
		},
		SafeGroups:     safeViews,
		ConflictGroups: conflictViews,
		Groups:         allGroups,
		IgnoredPairs:   ignoredPairs,
	}, nil
}

func (h *Hub) resolvePlansFromRequest(mode string, groupIDs []string, plans []VaultDedupMergePlanInput, topItemIDs []string, topWinner, topKeep string, topMergeIDs []string, topSel, topChoices map[string]string, topTitle, topNote *string, svc *vault.Service, inv vaultRefInventory, protected map[string]string) ([]VaultDedupMergePlanInput, []string, error) {
	normMode := strings.ToLower(strings.TrimSpace(mode))
	if normMode == "safe_all" {
		scan, err := svc.ScanDuplicates(vault.DedupOptions{
			ProtectedItemIDs:  protected,
			ExternalRefCounts: inv.refCounts,
		})
		if err != nil {
			return nil, nil, err
		}
		want := make(map[string]bool, len(groupIDs))
		for _, gid := range groupIDs {
			if t := strings.TrimSpace(gid); t != "" {
				want[t] = true
			}
		}
		var out []VaultDedupMergePlanInput
		var gids []string
		for _, g := range scan.SafeGroups {
			if len(want) > 0 && !want[g.GroupID] {
				continue
			}
			ids := make([]string, len(g.Items))
			for i, it := range g.Items {
				ids[i] = it.ID
			}
			out = append(out, VaultDedupMergePlanInput{
				ItemIDs:  ids,
				WinnerID: g.RecommendedWinnerID,
			})
			gids = append(gids, g.GroupID)
		}
		return out, gids, nil
	}

	if len(plans) > 0 {
		return plans, make([]string, len(plans)), nil
	}
	if len(topItemIDs) > 0 || len(topMergeIDs) > 0 {
		return []VaultDedupMergePlanInput{{
			ItemIDs:         topItemIDs,
			WinnerID:        topWinner,
			KeepID:          topKeep,
			MergeIDs:        topMergeIDs,
			FieldSelections: topSel,
			FieldChoices:    topChoices,
			TitleOverride:   topTitle,
			NoteOverride:    topNote,
		}}, []string{""}, nil
	}
	return nil, nil, fmt.Errorf("%w: plans or itemIds are required", vault.ErrInvalidInput)
}

// PreviewVaultMerge computes a read-only merge preview (for safe_all, single group,
// or manual multi-select 2+ same-kind items) along with exact external reference migrations.
func (h *Hub) PreviewVaultMerge(req VaultDedupPreviewRequest) (VaultDedupPreviewResponse, error) {
	svc, err := h.EnsureVault()
	if err != nil {
		return VaultDedupPreviewResponse{}, err
	}
	allActive, err := h.store.ListVaultRecords(false)
	if err != nil {
		return VaultDedupPreviewResponse{}, err
	}
	recByID := make(map[string]vault.StoredRecord, len(allActive))
	for _, r := range allActive {
		recByID[r.ID] = r
	}
	inv := h.collectVaultRefInventory(allActive)
	protected, slotByID := inv.buildProtectedMap(allActive)

	plans, planGroupIDs, err := h.resolvePlansFromRequest(
		req.Mode, req.GroupIDs, req.Plans,
		req.ItemIDs, req.WinnerID, req.KeepID, req.MergeIDs,
		req.FieldSelections, req.FieldChoices, req.TitleOverride, req.NoteOverride,
		svc, inv, protected,
	)
	if err != nil {
		return VaultDedupPreviewResponse{}, err
	}

	out := VaultDedupPreviewResponse{
		Groups:        make([]VaultMergePlanPreview, 0, len(plans)),
		RefMigrations: newEmptyVaultRefMigrationSummary(),
		Warnings:      []VaultMergeWarning{},
	}

	for idx, p := range plans {
		itemIDs, winnerID, selections := p.normalized()
		opts, resolvedWinner, managedSlot, warn, pErr := h.inspectPlanSystemManagedProtection(
			itemIDs, winnerID, req.ConfirmSystemManagedSameSlot, true,
			recByID, inv, protected, slotByID,
		)
		if pErr != nil {
			return VaultDedupPreviewResponse{}, pErr
		}
		if warn != nil {
			out.Warnings = append(out.Warnings, *warn)
		}
		prev, mErr := svc.PreviewMerge(vault.MergeRequest{
			ItemIDs:         itemIDs,
			WinnerID:        resolvedWinner,
			FieldSelections: selections,
			TitleOverride:   p.TitleOverride,
			NoteOverride:    p.NoteOverride,
			RevealSecrets:   req.RevealSecrets,
			Options:         opts,
		})
		if mErr != nil {
			return VaultDedupPreviewResponse{}, mErr
		}
		replaced := make(map[string]string, len(prev.LoserIDs))
		for _, lid := range prev.LoserIDs {
			replaced[lid] = prev.WinnerID
		}
		mig := inv.migrationSummaryForMap(replaced)
		if prev.UnresolvedFields == nil {
			prev.UnresolvedFields = []string{}
		}
		if prev.FieldDiffs == nil {
			prev.FieldDiffs = []vault.FieldDiff{}
		}
		if prev.LoserIDs == nil {
			prev.LoserIDs = []string{}
		}
		gid := ""
		if idx < len(planGroupIDs) {
			gid = planGroupIDs[idx]
		}
		out.Groups = append(out.Groups, VaultMergePlanPreview{
			GroupID:               gid,
			Kind:                  prev.Kind,
			Subkind:               prev.Subkind,
			WinnerID:              prev.WinnerID,
			LoserIDs:              prev.LoserIDs,
			HasUnresolvedConflict: prev.HasUnresolvedConflict,
			UnresolvedFields:      prev.UnresolvedFields,
			FieldDiffs:            prev.FieldDiffs,
			ResultSummary:         prev.ResultSummary,
			RefMigrations:         mig,
			SystemManagedSlot:     managedSlot,
		})
		out.TotalMergedGroups++
		out.TotalRemovedItems += len(prev.LoserIDs)
		out.RefMigrations.mergeFrom(mig)
	}
	return out, nil
}

// MergeVaultItems executes one or more vault merge plans (safe_all or manual),
// atomically migrates all external references (system config, bots, routines,
// custom harnesses, trashed bots, pending secrets), reconciles managed SSH config,
// and broadcasts state updates.
func (h *Hub) MergeVaultItems(req VaultDedupMergeRequest, actorKind, actorID string) (VaultDedupMergeResponse, error) {
	svc, err := h.EnsureVault()
	if err != nil {
		return VaultDedupMergeResponse{}, err
	}
	allActive, err := h.store.ListVaultRecords(false)
	if err != nil {
		return VaultDedupMergeResponse{}, err
	}
	recByID := make(map[string]vault.StoredRecord, len(allActive))
	for _, r := range allActive {
		recByID[r.ID] = r
	}
	inv := h.collectVaultRefInventory(allActive)
	protected, slotByID := inv.buildProtectedMap(allActive)

	normMode := strings.ToLower(strings.TrimSpace(req.Mode))
	out := VaultDedupMergeResponse{
		OK:                  true,
		RemovedItemIDs:      []string{},
		ReplacedMap:         make(map[string]string),
		Winners:             []vault.ItemSummary{},
		SkippedGroups:       []string{},
		InternalRefsUpdated: []string{},
		RefMigrations:       newEmptyVaultRefMigrationSummary(),
	}

	var hasSSHKind bool
	internalUpdatedSet := make(map[string]struct{})
	winnerIDs := make([]string, 0)

	if normMode == "safe_all" {
		batchRes, bErr := svc.BatchMergeSafe(vault.BatchMergeSafeRequest{
			GroupIDs: req.GroupIDs,
			Options: vault.DedupOptions{
				ProtectedItemIDs:  protected,
				ExternalRefCounts: inv.refCounts,
			},
		}, actorKind, actorID)
		if bErr != nil {
			return VaultDedupMergeResponse{}, bErr
		}
		out.MergedGroups = batchRes.MergedGroups
		out.EliminatedItems = batchRes.EliminatedItems
		if batchRes.SkippedGroups != nil {
			out.SkippedGroups = batchRes.SkippedGroups
		}
		for k, v := range batchRes.ReplacedMap {
			out.ReplacedMap[k] = v
			out.RemovedItemIDs = append(out.RemovedItemIDs, k)
		}
		for _, cid := range batchRes.InternalRefsUpdated {
			internalUpdatedSet[cid] = struct{}{}
		}
		for _, r := range batchRes.Results {
			out.Winners = append(out.Winners, r.Winner)
			winnerIDs = append(winnerIDs, r.Winner.ID)
			if r.Winner.Kind == vault.KindSSHKey {
				hasSSHKind = true
			}
		}
	} else {
		plans, _, rErr := h.resolvePlansFromRequest(
			req.Mode, req.GroupIDs, req.Plans,
			req.ItemIDs, req.WinnerID, req.KeepID, req.MergeIDs,
			req.FieldSelections, req.FieldChoices, req.TitleOverride, req.NoteOverride,
			svc, inv, protected,
		)
		if rErr != nil {
			return VaultDedupMergeResponse{}, rErr
		}
		if len(plans) == 0 {
			return VaultDedupMergeResponse{}, fmt.Errorf("%w: no merge plans provided", vault.ErrInvalidInput)
		}
		for _, p := range plans {
			itemIDs, winnerID, selections := p.normalized()
			opts, resolvedWinner, _, _, pErr := h.inspectPlanSystemManagedProtection(
				itemIDs, winnerID, req.ConfirmSystemManagedSameSlot, false,
				recByID, inv, protected, slotByID,
			)
			if pErr != nil {
				return VaultDedupMergeResponse{}, pErr
			}
			mRes, mErr := svc.ExecuteMerge(vault.MergeRequest{
				ItemIDs:         itemIDs,
				WinnerID:        resolvedWinner,
				FieldSelections: selections,
				TitleOverride:   p.TitleOverride,
				NoteOverride:    p.NoteOverride,
				Options:         opts,
			}, actorKind, actorID)
			if mErr != nil {
				return VaultDedupMergeResponse{}, mErr
			}
			out.MergedGroups++
			out.EliminatedItems += len(mRes.LoserIDs)
			out.Winners = append(out.Winners, mRes.Winner)
			winnerIDs = append(winnerIDs, mRes.Winner.ID)
			if mRes.Winner.Kind == vault.KindSSHKey {
				hasSSHKind = true
			}
			for _, lid := range mRes.LoserIDs {
				out.RemovedItemIDs = append(out.RemovedItemIDs, lid)
			}
			for k, v := range mRes.ReplacedMap {
				out.ReplacedMap[k] = v
			}
			for _, cid := range mRes.InternalRefsUpdated {
				internalUpdatedSet[cid] = struct{}{}
			}
		}
	}

	sort.Strings(out.RemovedItemIDs)
	for cid := range internalUpdatedSet {
		out.InternalRefsUpdated = append(out.InternalRefsUpdated, cid)
	}
	sort.Strings(out.InternalRefsUpdated)

	// Step 2: Atomically rebind all external references based on ReplacedMap.
	if len(out.ReplacedMap) > 0 {
		migSummary, rebErr := h.RebindVaultReferences(out.ReplacedMap)
		if rebErr != nil {
			return out, rebErr
		}
		migSummary.IntraVaultRefs = len(out.InternalRefsUpdated)
		migSummary.recomputeTotal()
		out.RefMigrations = migSummary
	}

	// Step 3: Refresh managed SSH config if an SSH key was merged and user opted in.
	if hasSSHKind {
		out.SSHConfigSynced, out.SSHConfigSyncAvailable = h.maybeSyncManagedSSHConfigAfterMerge(svc)
	}

	// Step 4: Broadcast vault_updated (with merge payload) & trigger E2EE Mesh sync.
	if out.MergedGroups > 0 {
		h.BroadcastVaultMerged(out.RemovedItemIDs, winnerIDs, out.ReplacedMap)
		h.notifyLocalVaultSync()
	}

	return out, nil
}

// BroadcastVaultMerged emits a `vault_updated` event carrying merge metadata so
// connected clients can evict stale revealed items and refresh AutoFill stores.
func (h *Hub) BroadcastVaultMerged(removedItemIDs, winnerIDs []string, replacedMap map[string]string) {
	if h == nil {
		return
	}
	h.broadcast(Event{
		Type: "vault_updated",
		Payload: map[string]any{
			"updatedAt":      time.Now().UTC().Format(time.RFC3339Nano),
			"action":         "merged",
			"removedItemIds": removedItemIDs,
			"winnerIds":      winnerIDs,
			"replacedMap":    replacedMap,
		},
	})
}

// --- Atomic External Reference Rebinding ---

func rewriteEnvRefsSlice(refs []string, redirects map[string]string) (next []string, rewrites [][2]string) {
	if len(refs) == 0 || len(redirects) == 0 {
		return refs, nil
	}
	seen := make(map[string]struct{}, len(refs))
	out := make([]string, 0, len(refs))
	changed := false
	for _, raw := range refs {
		r := strings.TrimSpace(raw)
		if r == "" {
			continue
		}
		if target, ok := redirects[r]; ok && target != "" && target != r {
			rewrites = append(rewrites, [2]string{r, target})
			r = target
			changed = true
		}
		if _, dup := seen[r]; dup {
			changed = true
			continue
		}
		seen[r] = struct{}{}
		out = append(out, r)
	}
	if !changed {
		return refs, nil
	}
	return out, rewrites
}

func rewriteConfigVaultRef(cur string, redirects map[string]string) (next string, fromID, toID string, changed bool) {
	itemID := parseConfigVaultItemID(cur)
	if itemID == "" {
		return cur, "", "", false
	}
	target, ok := redirects[itemID]
	if !ok || target == "" || target == itemID {
		return cur, "", "", false
	}
	return ConfigAPIKeyVaultPrefix + target, itemID, target, true
}

// RebindVaultReferences atomically migrates all external Pebble references from
// merged loser Vault IDs to their canonical winner IDs across global config slots,
// bots, routines, custom harnesses, trashed bots, pending secrets, and caches.
func (h *Hub) RebindVaultReferences(replacedMap map[string]string) (VaultRefMigrationSummary, error) {
	summary := newEmptyVaultRefMigrationSummary()
	if h == nil || len(replacedMap) == 0 {
		return summary, nil
	}

	// Normalize and collapse redirect chains.
	redirects := make(map[string]string, len(replacedMap))
	for k, v := range replacedMap {
		tk, tv := strings.TrimSpace(k), strings.TrimSpace(v)
		if tk != "" && tv != "" && tk != tv {
			redirects[tk] = tv
		}
	}
	if len(redirects) == 0 {
		return summary, nil
	}
	for k, v := range redirects {
		if final := resolveRedirectChain(redirects, v); final != "" && final != k {
			redirects[k] = final
		}
	}

	if err := h.recordVaultMergeRedirects(redirects); err != nil {
		return summary, fmt.Errorf("persist vault merge redirects: %w", err)
	}

	type routineBroadcast struct {
		botID   string
		routine config.ScheduleConfig
	}

	var (
		cfgPath, projectRoot string
		bgChanged            bool
		bgSnap               *config.BackgroundModelConfig
		vpChanged            bool
		vpSnap               *config.BackgroundModelConfig
		asrChanged           bool
		asrSnap              *config.VoiceASRConfig
		embedChanged         bool
		embedSnap            *config.MemoryEmbedConfig
		harnessesChanged     bool
		harnessesSnap        []config.CustomHarnessConfig
		harnessesUpdatedAt   string
		changedBots          = make(map[string]config.BotConfig)
		changedBotOrder      []string
		changedRoutines      []routineBroadcast
		anyConfigChanged     bool
	)

	h.lanesMu.Lock()
	if h.cfg != nil {
		cfgPath, projectRoot = h.cfg.ConfigPath, h.cfg.ProjectRoot

		if h.cfg.BackgroundModel != nil {
			if nextRef, fromID, toID, ok := rewriteConfigVaultRef(h.cfg.BackgroundModel.APIKeyVaultRef, redirects); ok {
				h.cfg.BackgroundModel.APIKeyVaultRef = nextRef
				h.cfg.BackgroundModel.UpdatedAt = nextMonotonicEmbedTimestamp(h.cfg.BackgroundModel.UpdatedAt)
				bgChanged = true
				bgSnap = config.CloneBackgroundModelConfig(h.cfg.BackgroundModel)
				summary.SystemConfigs = append(summary.SystemConfigs, VaultSystemConfigRef{
					Slot:     "background_model",
					LabelKey: systemConfigSlotLabelKey("background_model"),
					FromID:   fromID,
					ToID:     toID,
				})
				anyConfigChanged = true
			}
		}
		if h.cfg.VoicePolishModel != nil {
			if nextRef, fromID, toID, ok := rewriteConfigVaultRef(h.cfg.VoicePolishModel.APIKeyVaultRef, redirects); ok {
				h.cfg.VoicePolishModel.APIKeyVaultRef = nextRef
				h.cfg.VoicePolishModel.UpdatedAt = nextMonotonicEmbedTimestamp(h.cfg.VoicePolishModel.UpdatedAt)
				vpChanged = true
				vpSnap = config.CloneBackgroundModelConfig(h.cfg.VoicePolishModel)
				summary.SystemConfigs = append(summary.SystemConfigs, VaultSystemConfigRef{
					Slot:     "voice_polish",
					LabelKey: systemConfigSlotLabelKey("voice_polish"),
					FromID:   fromID,
					ToID:     toID,
				})
				anyConfigChanged = true
			}
		}
		if h.cfg.VoiceASR != nil {
			if nextRef, fromID, toID, ok := rewriteConfigVaultRef(h.cfg.VoiceASR.APIKeyVaultRef, redirects); ok {
				h.cfg.VoiceASR.APIKeyVaultRef = nextRef
				h.cfg.VoiceASR.UpdatedAt = nextMonotonicEmbedTimestamp(h.cfg.VoiceASR.UpdatedAt)
				asrChanged = true
				asrSnap = config.CloneVoiceASRConfig(h.cfg.VoiceASR)
				summary.SystemConfigs = append(summary.SystemConfigs, VaultSystemConfigRef{
					Slot:     "voice_asr",
					LabelKey: systemConfigSlotLabelKey("voice_asr"),
					FromID:   fromID,
					ToID:     toID,
				})
				anyConfigChanged = true
			}
		}
		if h.cfg.Memory != nil && h.cfg.Memory.Embedding != nil {
			if nextRef, fromID, toID, ok := rewriteConfigVaultRef(h.cfg.Memory.Embedding.APIKeyVaultRef, redirects); ok {
				h.cfg.Memory.Embedding.APIKeyVaultRef = nextRef
				h.cfg.Memory.Embedding.UpdatedAt = nextMonotonicEmbedTimestamp(h.cfg.Memory.Embedding.UpdatedAt)
				cp := *h.cfg.Memory.Embedding
				embedChanged = true
				embedSnap = &cp
				summary.SystemConfigs = append(summary.SystemConfigs, VaultSystemConfigRef{
					Slot:     "memory_embedding",
					LabelKey: systemConfigSlotLabelKey("memory_embedding"),
					FromID:   fromID,
					ToID:     toID,
				})
				anyConfigChanged = true
			}
		}

		for i := range h.cfg.CustomHarnesses {
			ch := &h.cfg.CustomHarnesses[i]
			if nextRefs, rewrites := rewriteEnvRefsSlice(ch.EnvRefs, redirects); len(rewrites) > 0 {
				ch.EnvRefs = nextRefs
				harnessesChanged = true
				anyConfigChanged = true
				label := strings.TrimSpace(ch.Label)
				if label == "" {
					label = ch.ID
				}
				for _, rw := range rewrites {
					summary.CustomHarnesses = append(summary.CustomHarnesses, VaultCustomHarnessRef{
						HarnessID: ch.ID,
						Label:     label,
						FromID:    rw[0],
						ToID:      rw[1],
					})
				}
			}
		}
		if harnessesChanged {
			harnessesUpdatedAt = nextMonotonicEmbedTimestamp(h.cfg.CustomHarnessesUpdatedAt)
			h.cfg.CustomHarnessesUpdatedAt = harnessesUpdatedAt
			harnessesSnap = config.CloneCustomHarnesses(h.cfg.CustomHarnesses)
			h.syncCustomHarnessesLocked()
		}

		for i := range h.cfg.Bots {
			b := &h.cfg.Bots[i]
			botChanged := false
			botName := strings.TrimSpace(b.Name)
			if botName == "" {
				botName = b.ID
			}
			if nextRefs, rewrites := rewriteEnvRefsSlice(b.EnvRefs, redirects); len(rewrites) > 0 {
				b.EnvRefs = nextRefs
				botChanged = true
				for _, rw := range rewrites {
					summary.Bots = append(summary.Bots, VaultBotRef{
						BotID:   b.ID,
						BotName: botName,
						FromID:  rw[0],
						ToID:    rw[1],
					})
				}
			}
			for j := range b.Schedules {
				sc := &b.Schedules[j]
				if nextRefs, rewrites := rewriteEnvRefsSlice(sc.EnvRefs, redirects); len(rewrites) > 0 {
					sc.EnvRefs = nextRefs
					botChanged = true
					rID := sc.EffectiveID()
					rName := strings.TrimSpace(sc.Name)
					if rName == "" {
						rName = rID
					}
					for _, rw := range rewrites {
						summary.Routines = append(summary.Routines, VaultRoutineRef{
							BotID:       b.ID,
							BotName:     botName,
							RoutineID:   rID,
							RoutineName: rName,
							FromID:      rw[0],
							ToID:        rw[1],
						})
					}
					changedRoutines = append(changedRoutines, routineBroadcast{
						botID:   b.ID,
						routine: cloneSingleScheduleConfig(*sc),
					})
				}
			}
			if botChanged {
				anyConfigChanged = true
				if lane, ok := h.lanes[b.ID]; ok && lane != nil {
					lane.bot.EnvRefs = config.CloneEnvRefs(b.EnvRefs)
					lane.bot.Schedules = cloneScheduleConfigSlice(b.Schedules)
				}
				changedBots[b.ID] = cloneBotsSlice([]config.BotConfig{*b})[0]
				changedBotOrder = append(changedBotOrder, b.ID)
			}
		}
	}
	h.lanesMu.Unlock()

	// Persist all bots.json changes in a single atomic write.
	if anyConfigChanged && cfgPath != "" {
		h.cfgPersist.enqueue(cfgPath, projectRoot, "vault_dedup_rebind", func(raw *config.HubConfig) error {
			if bgChanged && bgSnap != nil {
				if raw.BackgroundModel == nil {
					raw.BackgroundModel = &config.BackgroundModelConfig{}
				}
				raw.BackgroundModel.APIKeyVaultRef = bgSnap.APIKeyVaultRef
				raw.BackgroundModel.UpdatedAt = bgSnap.UpdatedAt
			}
			if vpChanged && vpSnap != nil {
				if raw.VoicePolishModel == nil {
					raw.VoicePolishModel = &config.BackgroundModelConfig{}
				}
				raw.VoicePolishModel.APIKeyVaultRef = vpSnap.APIKeyVaultRef
				raw.VoicePolishModel.UpdatedAt = vpSnap.UpdatedAt
			}
			if asrChanged && asrSnap != nil {
				if raw.VoiceASR == nil {
					raw.VoiceASR = &config.VoiceASRConfig{}
				}
				raw.VoiceASR.APIKeyVaultRef = asrSnap.APIKeyVaultRef
				raw.VoiceASR.UpdatedAt = asrSnap.UpdatedAt
			}
			if embedChanged && embedSnap != nil {
				if raw.Memory == nil {
					raw.Memory = &config.MemoryConfig{}
				}
				if raw.Memory.Embedding == nil {
					raw.Memory.Embedding = &config.MemoryEmbedConfig{}
				}
				raw.Memory.Embedding.APIKeyVaultRef = embedSnap.APIKeyVaultRef
				raw.Memory.Embedding.UpdatedAt = embedSnap.UpdatedAt
			}
			if harnessesChanged {
				raw.CustomHarnesses = config.CloneCustomHarnesses(harnessesSnap)
				raw.CustomHarnessesUpdatedAt = harnessesUpdatedAt
			}
			if len(changedBots) > 0 {
				for i := range raw.Bots {
					if updated, ok := changedBots[raw.Bots[i].ID]; ok {
						raw.Bots[i].EnvRefs = config.CloneEnvRefs(updated.EnvRefs)
						if len(raw.Bots[i].Schedules) == len(updated.Schedules) {
							for j := range raw.Bots[i].Schedules {
								raw.Bots[i].Schedules[j].EnvRefs = config.CloneEnvRefs(updated.Schedules[j].EnvRefs)
							}
						} else {
							raw.Bots[i].Schedules = cloneScheduleConfigSlice(updated.Schedules)
						}
					}
				}
			}
			return nil
		})
	}

	// Rebind trashed_bots in SQLite within a single transaction.
	if h.store != nil {
		if trashed, err := h.store.ListTrashedBots(); err == nil && len(trashed) > 0 {
			var updates []state.TrashedBotRecord
			for _, tb := range trashed {
				var bc config.BotConfig
				if json.Unmarshal([]byte(tb.BotJSON), &bc) != nil {
					continue
				}
				changed := false
				if nextRefs, rewrites := rewriteEnvRefsSlice(bc.EnvRefs, redirects); len(rewrites) > 0 {
					bc.EnvRefs = nextRefs
					summary.TrashedBots += len(rewrites)
					changed = true
				}
				for j := range bc.Schedules {
					if nextRefs, rewrites := rewriteEnvRefsSlice(bc.Schedules[j].EnvRefs, redirects); len(rewrites) > 0 {
						bc.Schedules[j].EnvRefs = nextRefs
						summary.TrashedBots += len(rewrites)
						changed = true
					}
				}
				if changed {
					if b, mErr := json.Marshal(bc); mErr == nil {
						tb.BotJSON = string(b)
						updates = append(updates, tb)
					}
				}
			}
			if len(updates) > 0 {
				if err := h.store.UpdateTrashedBotsBatch(updates); err != nil {
					return summary, fmt.Errorf("rebind trashed bots: %w", err)
				}
			}
		}
	}

	// Rebind in-memory pending secrets and clear stale vaultAutoCache entries.
	var updatedSecrets []PendingSecretRequest
	secretsChanged := false
	h.secretsMu.Lock()
	for _, entry := range h.secrets {
		if entry == nil {
			continue
		}
		entryChanged := false
		if target, ok := redirects[strings.TrimSpace(entry.updateVaultItemID)]; ok && target != "" {
			entry.updateVaultItemID = target
			summary.PendingSecrets++
			entryChanged = true
		}
		if len(entry.item.ProviderMatches) > 0 {
			seenPM := make(map[string]struct{}, len(entry.item.ProviderMatches))
			deduped := make([]secretstore.ProviderMatch, 0, len(entry.item.ProviderMatches))
			for _, pm := range entry.item.ProviderMatches {
				if strings.EqualFold(strings.TrimSpace(pm.Provider), "vault") {
					if target, ok := redirects[strings.TrimSpace(pm.ItemID)]; ok && target != "" {
						pm.ItemID = target
						summary.PendingSecrets++
						entryChanged = true
					}
				}
				key := strings.ToLower(strings.TrimSpace(pm.Provider)) + "|" + strings.TrimSpace(pm.ItemID)
				if _, dup := seenPM[key]; dup {
					entryChanged = true
					continue
				}
				seenPM[key] = struct{}{}
				deduped = append(deduped, pm)
			}
			if entryChanged {
				entry.item.ProviderMatches = deduped
			}
		}
		if entryChanged {
			secretsChanged = true
		}
	}
	if secretsChanged {
		updatedSecrets = h.listSecretsLocked("")
	}
	h.secretsMu.Unlock()
	if secretsChanged {
		h.broadcastSecrets(updatedSecrets)
	}

	h.vaultMu.Lock()
	for k := range h.vaultAutoCache {
		if idx := strings.LastIndexByte(k, '|'); idx >= 0 {
			if _, isLoser := redirects[k[idx+1:]]; isLoser {
				delete(h.vaultAutoCache, k)
			}
		}
	}
	h.vaultMu.Unlock()

	// Refresh memory engine & MeshEmbeddingPolicy if embedding vault ref changed.
	if embedChanged && embedSnap != nil {
		h.recordMeshEmbeddingPolicyToEventLog(embedSnap)
		h.RefreshMemoryEngineAfterVaultSync()
	}

	// Invalidate caches, broadcast updates, and trigger Portable Config Sync.
	if harnessesChanged {
		harness.InvalidateDetectCache()
	}
	for _, botID := range changedBotOrder {
		h.InvalidateBotStatusCache(botID)
		if st, err := h.statusOne(botID); err == nil {
			h.broadcast(Event{Type: "bot_status", BotID: botID, Payload: st})
		}
		h.SyncPortableMetaSnapshotForBot(botID)
	}
	for _, rb := range changedRoutines {
		redacted, webhookSet := rb.routine, strings.TrimSpace(rb.routine.WebhookSecret) != ""
		redacted.WebhookSecret = ""
		h.broadcast(Event{
			Type:  "routine_updated",
			BotID: rb.botID,
			Payload: map[string]any{
				"botId":            rb.botID,
				"routine":          redacted,
				"webhookSecretSet": webhookSet,
			},
		})
		h.SyncPortableMetaSnapshotForSchedule(rb.botID, rb.routine.EffectiveID())
	}
	if len(changedRoutines) > 0 {
		h.notifySchedulesChanged()
	}
	if anyConfigChanged {
		h.InvalidateAppliedPortableHashes()
		h.broadcast(Event{Type: "settings_changed"})
		h.notifyLocalSettingsSync()
		if len(changedBotOrder) > 0 {
			h.notifyLocalSyncChange("portable", "vault_dedup")
		}
	}

	summary.recomputeTotal()
	return summary, nil
}

// --- Managed SSH Config Refresh after SSH Key Merge ---

func (h *Hub) resolveManagedSSHConfigPaths() (outPath, pubDir, sockPath string, ok bool) {
	if h != nil && h.sshConfigSyncPathsFn != nil {
		return h.sshConfigSyncPathsFn()
	}
	if h != nil && isTempVaultPath(h.stateDir()) {
		return "", "", "", false
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", "", "", false
	}
	return filepath.Join(home, ".ssh", "config.d", "pebble-vault.conf"),
		filepath.Join(home, ".ssh", "pebble-vault-keys"),
		filepath.Join(home, ".pebble", "vault-ssh.sock"),
		true
}

// maybeSyncManagedSSHConfigAfterMerge refreshes ~/.ssh/config.d/pebble-vault.conf
// and prunes stale .pub stubs ONLY when the user has already created that managed file
// via `pebble vault ssh-config sync`. Never touches ~/.ssh/config (NoInclude: true).
func (h *Hub) maybeSyncManagedSSHConfigAfterMerge(svc *vault.Service) (synced bool, available bool) {
	if svc == nil {
		return false, false
	}
	outPath, pubDir, sockPath, ok := h.resolveManagedSSHConfigPaths()
	if !ok || strings.TrimSpace(outPath) == "" {
		return false, false
	}
	if _, err := os.Stat(outPath); err != nil {
		return false, true
	}
	items, err := svc.ListItems(vault.KindSSHKey, "", "")
	if err != nil {
		return false, true
	}
	_, err = vault.SyncSSHConfigFile(items, vault.SSHConfigSyncOptions{
		OutPath:       outPath,
		AgentSockPath: sockPath,
		PubKeyDir:     pubDir,
		NoInclude:     true,
	})
	return err == nil, true
}

// rewritePortableBundleVaultRefs rewrites any merged loser Vault item IDs inside
// a PortableBundle (e.g. during historical config snapshot rollback) to their
// current canonical winner IDs so restoring an older snapshot never breaks refs.
func (h *Hub) rewritePortableBundleVaultRefs(b *config.PortableBundle) {
	if h == nil || b == nil {
		return
	}
	h.vaultMu.Lock()
	redirects := h.loadVaultMergeRedirectsLocked()
	if len(redirects) == 0 {
		h.vaultMu.Unlock()
		return
	}
	snap := make(map[string]string, len(redirects))
	for k, v := range redirects {
		snap[k] = v
	}
	h.vaultMu.Unlock()

	if b.BackgroundModel != nil {
		if next, _, _, ok := rewriteConfigVaultRef(b.BackgroundModel.APIKeyVaultRef, snap); ok {
			b.BackgroundModel.APIKeyVaultRef = next
		}
	}
	if b.VoicePolishModel != nil {
		if next, _, _, ok := rewriteConfigVaultRef(b.VoicePolishModel.APIKeyVaultRef, snap); ok {
			b.VoicePolishModel.APIKeyVaultRef = next
		}
	}
	if b.VoiceASR != nil {
		if next, _, _, ok := rewriteConfigVaultRef(b.VoiceASR.APIKeyVaultRef, snap); ok {
			b.VoiceASR.APIKeyVaultRef = next
		}
	}
	if b.Memory != nil && b.Memory.Embedding != nil {
		if next, _, _, ok := rewriteConfigVaultRef(b.Memory.Embedding.APIKeyVaultRef, snap); ok {
			b.Memory.Embedding.APIKeyVaultRef = next
		}
	}
	if b.CustomHarnesses != nil {
		chs := *b.CustomHarnesses
		for i := range chs {
			if next, rw := rewriteEnvRefsSlice(chs[i].EnvRefs, snap); len(rw) > 0 {
				chs[i].EnvRefs = next
			}
		}
	}
	for i := range b.Bots {
		if len(b.Bots[i].EnvRefs) > 0 {
			if next, rw := rewriteEnvRefsSlice(b.Bots[i].EnvRefs, snap); len(rw) > 0 {
				b.Bots[i].EnvRefs = next
			}
		}
		for j := range b.Bots[i].Schedules {
			if next, rw := rewriteEnvRefsSlice(b.Bots[i].Schedules[j].EnvRefs, snap); len(rw) > 0 {
				b.Bots[i].Schedules[j].EnvRefs = next
			}
		}
	}
}

func cloneSingleScheduleConfig(sc config.ScheduleConfig) config.ScheduleConfig {
	cp := sc
	cp.EnvRefs = config.CloneEnvRefs(sc.EnvRefs)
	return cp
}

func cloneScheduleConfigSlice(in []config.ScheduleConfig) []config.ScheduleConfig {
	if len(in) == 0 {
		return nil
	}
	out := make([]config.ScheduleConfig, len(in))
	for i := range in {
		out[i] = cloneSingleScheduleConfig(in[i])
	}
	return out
}

// VaultListDedupMetadata returns system-managed protection slots and external
// reference counts for active vault items (used by owner UI list views to display
// system-managed badges and disable invalid multi-select merge targets).
func (h *Hub) VaultListDedupMetadata() (protectedItemIDs map[string]string, boundRefCounts map[string]int) {
	if h == nil || h.store == nil {
		return map[string]string{}, map[string]int{}
	}
	allActive, err := h.store.ListVaultRecords(false)
	if err != nil {
		return map[string]string{}, map[string]int{}
	}
	inv := h.collectVaultRefInventory(allActive)
	protected, _ := inv.buildProtectedMap(allActive)
	return protected, inv.refCounts
}

// NormalizeVaultConflictAction normalizes user-selected pre-write duplicate
// resolution actions (`""`, `"overwrite"`, `"merge_enrich"`, `"create_new"`).
func NormalizeVaultConflictAction(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return "", nil
	case "overwrite", "update_overwrite":
		return "overwrite", nil
	case "merge_enrich":
		return "merge_enrich", nil
	case "create_new":
		return "create_new", nil
	default:
		return "", fmt.Errorf("%w: unsupported vault conflict action %q (expected overwrite, merge_enrich, or create_new)", vault.ErrInvalidInput, raw)
	}
}

// ApplyVaultPreWriteAction executes a pre-write duplicate resolution action
// (`overwrite`, `merge_enrich`, or `create_new`) against the Vault service.
func (h *Hub) ApplyVaultPreWriteAction(in vault.UpsertInput, mode, targetID, actorKind, actorID string) (vault.ItemSummary, error) {
	svc, err := h.EnsureVault()
	if err != nil {
		return vault.ItemSummary{}, err
	}
	normMode, err := NormalizeVaultConflictAction(mode)
	if err != nil {
		return vault.ItemSummary{}, err
	}
	if normMode == "" || normMode == "create_new" {
		in.ID = ""
		saved, uErr := svc.UpsertItem(in)
		if uErr != nil {
			return vault.ItemSummary{}, uErr
		}
		h.BroadcastVaultUpdated()
		h.notifyLocalVaultSync()
		return saved, nil
	}

	tid := strings.TrimSpace(targetID)
	var candidateConflicts []string
	if checkRes, cErr := svc.CheckDuplicateBeforeWrite(in, false); cErr == nil && len(checkRes.Candidates) > 0 {
		if tid == "" {
			tid = checkRes.Candidates[0].Existing.ID
			candidateConflicts = checkRes.Candidates[0].ConflictFields
		} else {
			for _, cand := range checkRes.Candidates {
				if cand.Existing.ID == tid {
					candidateConflicts = cand.ConflictFields
					break
				}
			}
		}
	}
	if tid == "" {
		return vault.ItemSummary{}, fmt.Errorf("%w: dedupTargetId is required for %s", vault.ErrInvalidInput, normMode)
	}

	buildSelections := func(fields []string) map[string]string {
		if len(fields) == 0 {
			return nil
		}
		sel := make(map[string]string, len(fields))
		choice := tid
		if normMode == "overwrite" {
			choice = "incoming"
		}
		for _, f := range fields {
			if tf := strings.TrimSpace(f); tf != "" {
				sel[tf] = choice
			}
		}
		return sel
	}

	selections := buildSelections(candidateConflicts)
	merged, mErr := svc.MergeInputIntoItem(tid, in, selections, actorKind, actorID)
	if mErr != nil && errors.Is(mErr, vault.ErrUnresolvedConflict) {
		// Parse unresolved field list from ErrUnresolvedConflict suffix and retry once.
		msg := mErr.Error()
		if idx := strings.LastIndex(msg, ":"); idx >= 0 {
			extra := strings.Split(msg[idx+1:], ",")
			allFields := append(append([]string(nil), candidateConflicts...), extra...)
			merged, mErr = svc.MergeInputIntoItem(tid, in, buildSelections(allFields), actorKind, actorID)
		}
	}
	if mErr != nil {
		return vault.ItemSummary{}, mErr
	}
	h.BroadcastVaultUpdated()
	h.notifyLocalVaultSync()
	return merged, nil
}
