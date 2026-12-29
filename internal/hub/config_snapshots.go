package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"github.com/jarvisluk/pebble-kit/procutil"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	configSnapshotAuthorName  = "Pebble Config Guard"
	configSnapshotAuthorEmail = "pebble@local"
	defaultSnapshotListLimit  = 30
	maxSnapshotListLimit      = 200
)

// ConfigSnapshotEntry describes one Git commit in the sanitized portable
// configuration history repository.
type ConfigSnapshotEntry struct {
	Rev         string   `json:"rev"`
	ShortRev    string   `json:"shortRev"`
	Timestamp   string   `json:"timestamp"`
	Subject     string   `json:"subject"`
	Trigger     string   `json:"trigger,omitempty"`
	Actor       string   `json:"actor,omitempty"`
	ContentHash string   `json:"contentHash,omitempty"`
	Files       []string `json:"files,omitempty"`
}

// ConfigSnapshotStatus is returned by GET /api/config/snapshots.
type ConfigSnapshotStatus struct {
	Enabled                  bool                  `json:"enabled"`
	RepoDir                  string                `json:"repoDir,omitempty"`
	RollbackScope            string                `json:"rollbackScope"`
	RollbackPropagatesToMesh bool                  `json:"rollbackPropagatesToMesh"`
	OnlinePeerCount          int                   `json:"onlinePeerCount"`
	OnlinePeerNames          []string              `json:"onlinePeerNames,omitempty"`
	Items                    []ConfigSnapshotEntry `json:"items"`
}

// ConfigSnapshotImpact describes the cluster-wide impact of rolling back to a
// historical portable config snapshot, distinguishing globally propagated
// domains from host-local settings preserved untouched on every node.
type ConfigSnapshotImpact struct {
	Scope                string   `json:"scope"`
	PropagatesToMesh     bool     `json:"propagatesToMesh"`
	OnlinePeerCount      int      `json:"onlinePeerCount"`
	OnlinePeerNames      []string `json:"onlinePeerNames,omitempty"`
	GlobalFieldsChanged  []string `json:"globalFieldsChanged,omitempty"`
	LocalFieldsPreserved []string `json:"localFieldsPreserved"`
	WillDeleteBots       []string `json:"willDeleteBots,omitempty"`
	WillRestoreBots      []string `json:"willRestoreBots,omitempty"`
	WillUpdateBots       []string `json:"willUpdateBots,omitempty"`
	WillDeleteProjects   []string `json:"willDeleteProjects,omitempty"`
	WillRestoreProjects  []string `json:"willRestoreProjects,omitempty"`
	WillUpdateProjects   []string `json:"willUpdateProjects,omitempty"`
}

// ConfigSnapshotBotDiff summarizes field-level changes for a single bot between
// the current live config and a historical snapshot.
type ConfigSnapshotBotDiff struct {
	ID      string   `json:"id"`
	Changes []string `json:"changes"`
}

// ConfigSnapshotDiff describes what rolling back to a snapshot would change
// relative to the current live configuration.
type ConfigSnapshotDiff struct {
	Rev                 string                  `json:"rev"`
	ShortRev            string                  `json:"shortRev"`
	Timestamp           string                  `json:"timestamp,omitempty"`
	Subject             string                  `json:"subject,omitempty"`
	HasChanges          bool                    `json:"hasChanges"`
	SettingsChanged     bool                    `json:"settingsChanged"`
	MeshScheduleChanged bool                    `json:"meshScheduleChanged"`
	ProjectsChanged     bool                    `json:"projectsChanged"`
	BotsAdded           []string                `json:"botsAdded,omitempty"`
	BotsRemoved         []string                `json:"botsRemoved,omitempty"`
	BotsChanged         []ConfigSnapshotBotDiff `json:"botsChanged,omitempty"`
	UnifiedDiff         string                  `json:"unifiedDiff,omitempty"`
	Impact              ConfigSnapshotImpact    `json:"impact"`
}

// ConfigRollbackOptions controls how RollbackConfigSnapshot executes.
type ConfigRollbackOptions struct {
	DryRun bool     `json:"dryRun,omitempty"`
	BotIDs []string `json:"botIds,omitempty"`
	Actor  string   `json:"actor,omitempty"`
}

// ConfigRollbackResult summarizes a rollback (or dry-run preview).
type ConfigRollbackResult struct {
	Applied         bool                 `json:"applied"`
	DryRun          bool                 `json:"dryRun"`
	Rev             string               `json:"rev"`
	ShortRev        string               `json:"shortRev"`
	PreRollbackRev  string               `json:"preRollbackRev,omitempty"`
	PostRollbackRev string               `json:"postRollbackRev,omitempty"`
	Changed         bool                 `json:"changed"`
	Added           []string             `json:"added,omitempty"`
	Updated         []string             `json:"updated,omitempty"`
	Deleted         []string             `json:"deleted,omitempty"`
	Diff            ConfigSnapshotDiff   `json:"diff"`
	Impact          ConfigSnapshotImpact `json:"impact"`
}

type configSnapshotRequest struct {
	trigger string
	actor   string
	detail  string
	done    chan struct{}
}

type configSnapshotManager struct {
	hub     *Hub
	repoDir string

	opMu        sync.Mutex
	initialized bool
	lastHash    string

	queueMu sync.Mutex
	closed  bool
	queue   chan configSnapshotRequest
	wg      sync.WaitGroup
}

func shouldAutoEnableConfigSnapshots(cfg *config.HubConfig) bool {
	if cfg == nil {
		return false
	}
	if !cfg.ConfigHistory.IsEnabled() {
		return false
	}
	if config.EffectiveConfigHistoryDir(cfg) == "" {
		return false
	}
	// In unit tests, only auto-enable when ConfigHistory is explicitly configured
	// so hundreds of unrelated hub tests don't spawn git subprocesses.
	if testing.Testing() && cfg.ConfigHistory == nil {
		return false
	}
	return true
}

func (h *Hub) initConfigSnapshots() {
	if h == nil || h.cfg == nil {
		return
	}
	if !shouldAutoEnableConfigSnapshots(h.cfg) {
		return
	}
	repoDir := config.EffectiveConfigHistoryDir(h.cfg)
	if repoDir == "" {
		return
	}
	h.configSnapMu.Lock()
	defer h.configSnapMu.Unlock()
	if h.configSnap != nil {
		return
	}
	m := &configSnapshotManager{
		hub:     h,
		repoDir: repoDir,
		queue:   make(chan configSnapshotRequest, 16),
	}
	m.wg.Add(1)
	go m.worker()
	h.configSnap = m
}

func (h *Hub) getConfigSnapshotManager() *configSnapshotManager {
	if h == nil {
		return nil
	}
	h.configSnapMu.Lock()
	m := h.configSnap
	h.configSnapMu.Unlock()
	return m
}

func (h *Hub) closeConfigSnapshots() {
	if h == nil {
		return
	}
	h.configSnapMu.Lock()
	m := h.configSnap
	h.configSnap = nil
	h.configSnapMu.Unlock()
	if m == nil {
		return
	}
	m.close()
}

func (m *configSnapshotManager) close() {
	m.queueMu.Lock()
	if m.closed {
		m.queueMu.Unlock()
		return
	}
	m.closed = true
	close(m.queue)
	m.queueMu.Unlock()
	m.wg.Wait()
}

func (m *configSnapshotManager) enqueue(trigger, actor, detail string) {
	if m == nil {
		return
	}
	m.queueMu.Lock()
	if m.closed {
		m.queueMu.Unlock()
		return
	}
	req := configSnapshotRequest{trigger: trigger, actor: actor, detail: detail}
	select {
	case m.queue <- req:
	default:
		// Queue saturated: drop oldest non-barrier item and push latest.
		select {
		case old := <-m.queue:
			if old.done != nil {
				close(old.done)
			}
		default:
		}
		select {
		case m.queue <- req:
		default:
		}
	}
	m.queueMu.Unlock()
}

func (m *configSnapshotManager) flush(ctx context.Context) {
	if m == nil {
		return
	}
	done := make(chan struct{})
	m.queueMu.Lock()
	if m.closed {
		m.queueMu.Unlock()
		return
	}
	select {
	case m.queue <- configSnapshotRequest{done: done}:
	case <-ctx.Done():
		m.queueMu.Unlock()
		return
	}
	m.queueMu.Unlock()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

func (m *configSnapshotManager) worker() {
	defer m.wg.Done()
	for req := range m.queue {
		if req.done != nil {
			close(req.done)
			continue
		}
		// Coalesce any immediately queued non-barrier requests so rapid bursts
		// commit the latest state once.
		latest := req
		var barriers []chan struct{}
	drain:
		for {
			select {
			case next, ok := <-m.queue:
				if !ok {
					break drain
				}
				if next.done != nil {
					barriers = append(barriers, next.done)
					break drain
				}
				latest = next
			default:
				break drain
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		bundle := m.hub.ExportPortableBundle(m.hub.HostID())
		if _, _, err := m.recordSync(ctx, latest.trigger, latest.actor, latest.detail, bundle); err != nil {
			log.Printf("[config-history] snapshot (%s) failed: %v", latest.trigger, err)
		}
		cancel()
		for _, ch := range barriers {
			close(ch)
		}
	}
}

// ScheduleConfigSnapshot enqueues a best-effort asynchronous snapshot of the
// current sanitized portable config.
func (h *Hub) ScheduleConfigSnapshot(trigger, actor, detail string) {
	if m := h.getConfigSnapshotManager(); m != nil {
		m.enqueue(trigger, actor, detail)
	}
}

// FlushConfigSnapshots waits for all queued async config snapshots to finish.
func (h *Hub) FlushConfigSnapshots(ctx context.Context) {
	if m := h.getConfigSnapshotManager(); m != nil {
		m.flush(ctx)
	}
}

// RecordConfigSnapshotNow synchronously records a sanitized portable config
// snapshot and returns the resulting entry and whether a new commit was created.
func (h *Hub) RecordConfigSnapshotNow(ctx context.Context, trigger, actor, detail string) (ConfigSnapshotEntry, bool, error) {
	m := h.getConfigSnapshotManager()
	if m == nil {
		return ConfigSnapshotEntry{}, false, errors.New("config history is disabled")
	}
	m.flush(ctx)
	bundle := h.ExportPortableBundle(h.HostID())
	return m.recordSync(ctx, trigger, actor, detail, bundle)
}

func (h *Hub) snapshotOnlinePeersSummary() (int, []string) {
	if h == nil {
		return 0, nil
	}
	seen := make(map[string]struct{})
	var names []string
	add := func(id, name string) {
		key := strings.ToLower(strings.TrimSpace(id))
		if key == "" {
			key = strings.ToLower(strings.TrimSpace(name))
		}
		if key == "" {
			return
		}
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		label := strings.TrimSpace(name)
		if label == "" {
			label = strings.TrimSpace(id)
		}
		names = append(names, label)
	}
	selfID := strings.TrimSpace(h.HostID())
	selfName := strings.TrimSpace(h.NodeSettings().Name)
	add(selfID, selfName)
	if h.nodes != nil {
		for _, n := range h.nodes.List() {
			if n.Connected && !n.Reconnecting {
				add(n.ID, n.Name)
			}
		}
	}
	if mn := h.MeshNode(); mn != nil {
		selfPID := mn.PeerID()
		capsByID := make(map[string]string)
		for _, c := range h.PeerCapabilities(context.Background()) {
			if pid := strings.TrimSpace(c.PeerID); pid != "" {
				if dn := strings.TrimSpace(c.DisplayName()); dn != "" {
					capsByID[strings.ToLower(pid)] = dn
				}
			}
		}
		for _, pid := range mn.ConnectedPeers() {
			if pid.IsZero() || pid == selfPID {
				continue
			}
			pidStr := pid.String()
			label := capsByID[strings.ToLower(pidStr)]
			if label == "" && len(pidStr) > 12 {
				label = pidStr[:12]
			}
			add(pidStr, label)
		}
	}
	sort.Strings(names)
	return len(names), names
}

// ListConfigSnapshots returns recent commits from the config history Git repo.
func (h *Hub) ListConfigSnapshots(ctx context.Context, limit int) (ConfigSnapshotStatus, error) {
	peerCount, peerNames := h.snapshotOnlinePeersSummary()
	m := h.getConfigSnapshotManager()
	if m == nil {
		return ConfigSnapshotStatus{
			Enabled:                  false,
			RollbackScope:            "global",
			RollbackPropagatesToMesh: true,
			OnlinePeerCount:          peerCount,
			OnlinePeerNames:          peerNames,
			Items:                    []ConfigSnapshotEntry{},
		}, nil
	}
	m.flush(ctx)
	items, err := m.list(ctx, limit)
	if err != nil {
		return ConfigSnapshotStatus{
			Enabled:                  true,
			RepoDir:                  m.repoDir,
			RollbackScope:            "global",
			RollbackPropagatesToMesh: true,
			OnlinePeerCount:          peerCount,
			OnlinePeerNames:          peerNames,
			Items:                    []ConfigSnapshotEntry{},
		}, err
	}
	return ConfigSnapshotStatus{
		Enabled:                  true,
		RepoDir:                  m.repoDir,
		RollbackScope:            "global",
		RollbackPropagatesToMesh: true,
		OnlinePeerCount:          peerCount,
		OnlinePeerNames:          peerNames,
		Items:                    items,
	}, nil
}

// DiffConfigSnapshot compares a historical snapshot against the current live
// portable configuration.
func (h *Hub) DiffConfigSnapshot(ctx context.Context, rev string) (ConfigSnapshotDiff, error) {
	m := h.getConfigSnapshotManager()
	if m == nil {
		return ConfigSnapshotDiff{}, errors.New("config history is disabled")
	}
	m.flush(ctx)
	snapBundle, entry, err := m.readBundle(ctx, rev)
	if err != nil {
		return ConfigSnapshotDiff{}, err
	}
	curBundle := h.ExportPortableBundle(h.HostID())
	diff := computeConfigSnapshotDiff(entry, curBundle, snapBundle)
	peerCount, peerNames := h.snapshotOnlinePeersSummary()
	diff.Impact = computeConfigSnapshotImpact(curBundle, snapBundle, diff, false, peerCount, peerNames)
	if unified, uerr := m.unifiedDiffAgainstCurrent(ctx, entry.Rev, curBundle); uerr == nil {
		diff.UnifiedDiff = unified
	}
	return diff, nil
}

// RollbackConfigSnapshot restores portable configuration from a historical
// snapshot commit, preserving all local-only secrets and node settings while
// bumping sync metadata so the rollback propagates cleanly across the mesh.
func (h *Hub) RollbackConfigSnapshot(ctx context.Context, rev string, opts ConfigRollbackOptions) (ConfigRollbackResult, error) {
	m := h.getConfigSnapshotManager()
	if m == nil {
		return ConfigRollbackResult{}, errors.New("config history is disabled")
	}
	m.flush(ctx)
	snapBundle, entry, err := m.readBundle(ctx, rev)
	if err != nil {
		return ConfigRollbackResult{}, err
	}
	curBundle := h.ExportPortableBundle(h.HostID())
	targetBundle, applyOpts, err := buildRollbackBundle(curBundle, snapBundle, opts.BotIDs, h.HostID(), time.Now())
	if err != nil {
		return ConfigRollbackResult{}, err
	}
	h.rewritePortableBundleVaultRefs(&targetBundle)

	previewTarget := snapBundle
	if len(opts.BotIDs) > 0 {
		previewTarget = mergeSelectivePreviewBundle(curBundle, snapBundle, opts.BotIDs)
	}
	diff := computeConfigSnapshotDiff(entry, curBundle, previewTarget)
	peerCount, peerNames := h.snapshotOnlinePeersSummary()
	impact := computeConfigSnapshotImpact(curBundle, previewTarget, diff, len(opts.BotIDs) > 0, peerCount, peerNames)
	diff.Impact = impact
	if len(opts.BotIDs) == 0 {
		if unified, uerr := m.unifiedDiffAgainstCurrent(ctx, entry.Rev, curBundle); uerr == nil {
			diff.UnifiedDiff = unified
		}
	}

	res := ConfigRollbackResult{
		DryRun:   opts.DryRun,
		Rev:      entry.Rev,
		ShortRev: entry.ShortRev,
		Changed:  diff.HasChanges,
		Diff:     diff,
		Impact:   impact,
	}
	if opts.DryRun {
		return res, nil
	}

	actor := strings.TrimSpace(opts.Actor)
	if actor == "" {
		actor = h.HostID()
	}
	preEntry, _, preErr := m.recordSync(ctx, "pre-rollback", actor, "before restoring "+entry.ShortRev, curBundle)
	if preErr == nil {
		res.PreRollbackRev = preEntry.Rev
	}

	applyRes, _, err := h.applyPortableBundleInternal(targetBundle, applyOpts, true)
	if err != nil {
		return res, err
	}
	res.Applied = true
	res.Changed = applyRes.Changed
	res.Added = applyRes.Added
	res.Updated = applyRes.Updated
	res.Deleted = applyRes.Deleted

	if applyRes.Changed {
		h.notifyLocalSyncChange("portable", "rollback")
	}
	afterBundle := h.ExportPortableBundle(h.HostID())
	detail := "restore " + entry.ShortRev
	if len(opts.BotIDs) > 0 {
		detail += " (bots: " + strings.Join(opts.BotIDs, ", ") + ")"
	}
	postEntry, _, postErr := m.recordSync(ctx, "rollback", actor, detail, afterBundle)
	if postErr == nil {
		res.PostRollbackRev = postEntry.Rev
	}
	return res, nil
}

func buildRollbackBundle(current, snapshot config.PortableBundle, botIDs []string, hostID string, now time.Time) (config.PortableBundle, config.PortableApplyOptions, error) {
	nowStr := now.UTC().Format(state.FixedWidthUTCFormat)
	host := strings.TrimSpace(hostID)
	snap := config.SanitizePortableBundleForSnapshot(snapshot)
	cur := config.SanitizePortableBundleForSnapshot(current)

	applyOpts := config.PortableApplyOptions{
		LocalHost:       host,
		ForceRemoteBots: make(map[string]bool),
	}

	if len(botIDs) > 0 {
		snapByID := make(map[string]config.PortableBotConfig, len(snap.Bots))
		for _, b := range snap.Bots {
			snapByID[b.ID] = b
		}
		out := config.PortableBundle{
			Version:    1,
			UpdatedAt:  nowStr,
			SourceHost: host,
			Bots:       make([]config.PortableBotConfig, 0, len(botIDs)),
		}
		seen := make(map[string]bool, len(botIDs))
		for _, rawID := range botIDs {
			id := strings.TrimSpace(rawID)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			b, ok := snapByID[id]
			if !ok {
				return config.PortableBundle{}, config.PortableApplyOptions{}, fmt.Errorf("bot %q not found in snapshot", id)
			}
			b.UpdatedAt = nowStr
			b.UpdatedBy = host
			out.Bots = append(out.Bots, b)
			applyOpts.ForceRemoteBots[id] = true
		}
		if len(out.Bots) == 0 {
			return config.PortableBundle{}, config.PortableApplyOptions{}, errors.New("botIds contains no valid bot IDs")
		}
		return out, applyOpts, nil
	}

	// Full portable rollback: stamp all fields with nowStr so rollback wins over
	// any stale peer timestamps when propagated across the mesh.
	out := snap
	out.Version = 1
	out.UpdatedAt = nowStr
	out.SourceHost = host
	out.PrimaryBotUpdatedAt = nowStr
	out.PinnedBotsUpdatedAt = nowStr
	out.DefaultHarnessUpdatedAt = nowStr
	out.CustomHarnessesUpdatedAt = nowStr
	out.DefaultModelsUpdatedAt = nowStr
	out.DesktopWorkerUpdatedAt = nowStr
	out.SubagentWorkerUpdatedAt = nowStr
	out.DefaultPermissionModeUpdatedAt = nowStr
	out.DefaultRunningSendModeUpdatedAt = nowStr
	out.DefaultTimezoneUpdatedAt = nowStr
	out.CoordinatorCanApproveUpdatedAt = nowStr
	out.ComposerPredictionsEnabledUpdatedAt = nowStr
	if out.SessionContext != nil {
		out.SessionContext.UpdatedAt = nowStr
	}
	if out.Memory != nil {
		out.Memory.UpdatedAt = nowStr
		if out.Memory.Embedding != nil {
			out.Memory.Embedding.UpdatedAt = nowStr
		}
	}
	if out.BackgroundModel != nil {
		out.BackgroundModel.UpdatedAt = nowStr
	}
	if out.VoicePolishModel != nil {
		out.VoicePolishModel.UpdatedAt = nowStr
	}
	if out.VoiceASR != nil {
		out.VoiceASR.UpdatedAt = nowStr
	}
	if out.MeshSchedule != nil {
		out.MeshSchedule.UpdatedAt = nowStr
	}
	if out.VaultSecurity != nil {
		out.VaultSecurity.UpdatedAt = nowStr
		out.VaultSecurity.UpdatedBy = host
	}
	if out.UIMode != nil {
		out.UIMode.UpdatedAt = nowStr
		out.UIMode.UpdatedBy = host
	}
	if out.QuotaAlerts != nil {
		out.QuotaAlerts.UpdatedAt = nowStr
		out.QuotaAlerts.UpdatedBy = host
	}
	if out.PushCategories != nil {
		out.PushCategoriesUpdatedAt = nowStr
		out.PushCategoriesUpdatedBy = host
	}
	out.MCPPolicyUpdatedAt = nowStr
	for i := range out.Projects {
		out.Projects[i].UpdatedAt = nowStr
	}

	snapBotSet := make(map[string]bool, len(out.Bots))
	for i := range out.Bots {
		out.Bots[i].UpdatedAt = nowStr
		out.Bots[i].UpdatedBy = host
		snapBotSet[out.Bots[i].ID] = true
		applyOpts.ForceRemoteBots[out.Bots[i].ID] = true
	}
	// Bots present in current config but absent in the snapshot should be deleted
	// during a full rollback.
	for _, cb := range cur.Bots {
		if !snapBotSet[cb.ID] {
			out.Bots = append(out.Bots, config.PortableBotConfig{
				ID:        cb.ID,
				Deleted:   true,
				UpdatedAt: nowStr,
				UpdatedBy: host,
			})
			applyOpts.ForceRemoteBots[cb.ID] = true
		}
	}

	// Projects present in current config but absent in the snapshot should be tombstoned.
	snapProjSet := make(map[string]bool, len(out.Projects))
	for _, p := range out.Projects {
		snapProjSet[p.ID] = true
	}
	for _, cp := range cur.Projects {
		if !snapProjSet[cp.ID] {
			out.DeletedProjects = append(out.DeletedProjects, config.PortableDeletedProject{
				ID:        cp.ID,
				DeletedAt: nowStr,
				UpdatedBy: host,
			})
		}
	}

	return out, applyOpts, nil
}

func mergeSelectivePreviewBundle(current, snapshot config.PortableBundle, botIDs []string) config.PortableBundle {
	out := config.SanitizePortableBundleForSnapshot(current)
	snap := config.SanitizePortableBundleForSnapshot(snapshot)
	want := make(map[string]bool, len(botIDs))
	for _, id := range botIDs {
		if id = strings.TrimSpace(id); id != "" {
			want[id] = true
		}
	}
	snapByID := make(map[string]config.PortableBotConfig, len(snap.Bots))
	for _, b := range snap.Bots {
		snapByID[b.ID] = b
	}
	replaced := make(map[string]bool, len(want))
	for i := range out.Bots {
		if want[out.Bots[i].ID] {
			if sb, ok := snapByID[out.Bots[i].ID]; ok {
				out.Bots[i] = sb
				replaced[out.Bots[i].ID] = true
			}
		}
	}
	for id := range want {
		if !replaced[id] {
			if sb, ok := snapByID[id]; ok {
				out.Bots = append(out.Bots, sb)
			}
		}
	}
	sort.Slice(out.Bots, func(i, j int) bool { return out.Bots[i].ID < out.Bots[j].ID })
	return out
}

func (m *configSnapshotManager) runGit(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	procutil.HideWindow(cmd)
	cmd.Dir = m.repoDir
	cmd.Env = append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_AUTHOR_NAME="+configSnapshotAuthorName,
		"GIT_AUTHOR_EMAIL="+configSnapshotAuthorEmail,
		"GIT_COMMITTER_NAME="+configSnapshotAuthorName,
		"GIT_COMMITTER_EMAIL="+configSnapshotAuthorEmail,
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
	}
	return stdout.String(), nil
}

func (m *configSnapshotManager) ensureRepoLocked(ctx context.Context) error {
	if m.initialized {
		if _, err := os.Stat(filepath.Join(m.repoDir, ".git")); err == nil {
			return nil
		}
		m.initialized = false
	}
	if err := os.MkdirAll(m.repoDir, 0o700); err != nil {
		return fmt.Errorf("create config history dir: %w", err)
	}
	if _, err := os.Stat(filepath.Join(m.repoDir, ".git")); os.IsNotExist(err) {
		if _, err := m.runGit(ctx, "init", "-q"); err != nil {
			return err
		}
		_, _ = m.runGit(ctx, "config", "user.name", configSnapshotAuthorName)
		_, _ = m.runGit(ctx, "config", "user.email", configSnapshotAuthorEmail)
		_, _ = m.runGit(ctx, "config", "commit.gpgsign", "false")
		_, _ = m.runGit(ctx, "config", "core.autocrlf", "false")
	}
	gitignorePath := filepath.Join(m.repoDir, ".gitignore")
	if _, err := os.Stat(gitignorePath); os.IsNotExist(err) {
		_ = os.WriteFile(gitignorePath, []byte(".DS_Store\n*.tmp\n"), 0o600)
	}
	// Hydrate lastHash from existing HEAD if present so restarts don't create
	// duplicate commits.
	if m.lastHash == "" {
		if raw, err := m.runGit(ctx, "show", "HEAD:bundle.json"); err == nil && len(raw) > 0 {
			var prev config.PortableBundle
			if json.Unmarshal([]byte(raw), &prev) == nil {
				if _, h, err := config.RenderSnapshotFiles(prev); err == nil {
					m.lastHash = h
				}
			}
		}
	}
	m.initialized = true
	return nil
}

func (m *configSnapshotManager) recordSync(ctx context.Context, trigger, actor, detail string, bundle config.PortableBundle) (ConfigSnapshotEntry, bool, error) {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	if err := m.ensureRepoLocked(ctx); err != nil {
		return ConfigSnapshotEntry{}, false, err
	}
	files, contentHash, err := config.RenderSnapshotFiles(bundle)
	if err != nil {
		return ConfigSnapshotEntry{}, false, err
	}
	if contentHash == m.lastHash && m.lastHash != "" {
		// No effective portable config change; return latest HEAD entry.
		if latest, lerr := m.readHeadEntryLocked(ctx); lerr == nil {
			return latest, false, nil
		}
		return ConfigSnapshotEntry{ContentHash: contentHash}, false, nil
	}

	if err := m.syncWorkingTreeLocked(files); err != nil {
		return ConfigSnapshotEntry{}, false, err
	}
	if _, err := m.runGit(ctx, "add", "-A"); err != nil {
		return ConfigSnapshotEntry{}, false, err
	}
	statusOut, err := m.runGit(ctx, "status", "--porcelain")
	if err != nil {
		return ConfigSnapshotEntry{}, false, err
	}
	if strings.TrimSpace(statusOut) == "" {
		m.lastHash = contentHash
		if latest, lerr := m.readHeadEntryLocked(ctx); lerr == nil {
			return latest, false, nil
		}
		return ConfigSnapshotEntry{ContentHash: contentHash}, false, nil
	}

	trig := strings.TrimSpace(trigger)
	if trig == "" {
		trig = "manual"
	}
	act := strings.TrimSpace(actor)
	if act == "" {
		act = "local"
	}
	det := strings.TrimSpace(detail)
	if det == "" {
		det = "portable config snapshot"
	}
	subject := fmt.Sprintf("%s(%s): %s", trig, act, det)
	commitMsg := fmt.Sprintf("%s\n\nPebble-Trigger: %s\nPebble-Actor: %s\nPebble-Content-Hash: %s\n", subject, trig, act, contentHash)
	if _, err := m.runGit(ctx, "commit", "-q", "-m", commitMsg); err != nil {
		return ConfigSnapshotEntry{}, false, err
	}
	m.lastHash = contentHash
	entry, err := m.readHeadEntryLocked(ctx)
	if err != nil {
		return ConfigSnapshotEntry{Subject: subject, Trigger: trig, Actor: act, ContentHash: contentHash}, true, nil
	}
	return entry, true, nil
}

func (m *configSnapshotManager) syncWorkingTreeLocked(files map[string][]byte) error {
	botsDir := filepath.Join(m.repoDir, "bots")
	if err := os.MkdirAll(botsDir, 0o700); err != nil {
		return err
	}
	// Remove stale bot files that no longer exist in the current snapshot.
	if entries, err := os.ReadDir(botsDir); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
				continue
			}
			rel := "bots/" + e.Name()
			if _, ok := files[rel]; !ok {
				_ = os.Remove(filepath.Join(botsDir, e.Name()))
			}
		}
	}
	for rel, data := range files {
		dst := filepath.Join(m.repoDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(dst, data, 0o600); err != nil {
			return err
		}
	}
	return nil
}

func (m *configSnapshotManager) readHeadEntryLocked(ctx context.Context) (ConfigSnapshotEntry, error) {
	items, err := m.listLocked(ctx, 1)
	if err != nil {
		return ConfigSnapshotEntry{}, err
	}
	if len(items) == 0 {
		return ConfigSnapshotEntry{}, errors.New("no snapshots recorded yet")
	}
	return items[0], nil
}

func (m *configSnapshotManager) list(ctx context.Context, limit int) ([]ConfigSnapshotEntry, error) {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	if err := m.ensureRepoLocked(ctx); err != nil {
		return nil, err
	}
	return m.listLocked(ctx, limit)
}

func (m *configSnapshotManager) listLocked(ctx context.Context, limit int) ([]ConfigSnapshotEntry, error) {
	if limit <= 0 {
		limit = defaultSnapshotListLimit
	}
	if limit > maxSnapshotListLimit {
		limit = maxSnapshotListLimit
	}
	// Check if repository has any commits yet.
	if _, err := m.runGit(ctx, "rev-parse", "--verify", "HEAD"); err != nil {
		return []ConfigSnapshotEntry{}, nil
	}
	const sep = "\x1e"
	const fieldSep = "\x1f"
	format := "%H" + fieldSep + "%h" + fieldSep + "%aI" + fieldSep + "%s" + fieldSep + "%b" + sep
	out, err := m.runGit(ctx, "log", "-n", strconv.Itoa(limit), "--format="+format)
	if err != nil {
		return nil, err
	}
	records := strings.Split(out, sep)
	items := make([]ConfigSnapshotEntry, 0, len(records))
	for _, rec := range records {
		rec = strings.TrimSpace(rec)
		if rec == "" {
			continue
		}
		parts := strings.SplitN(rec, fieldSep, 5)
		if len(parts) < 4 {
			continue
		}
		entry := ConfigSnapshotEntry{
			Rev:       strings.TrimSpace(parts[0]),
			ShortRev:  strings.TrimSpace(parts[1]),
			Timestamp: strings.TrimSpace(parts[2]),
			Subject:   strings.TrimSpace(parts[3]),
		}
		if len(parts) == 5 {
			parseSnapshotTrailers(parts[4], &entry)
		}
		items = append(items, entry)
	}
	return items, nil
}

func parseSnapshotTrailers(body string, entry *ConfigSnapshotEntry) {
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "Pebble-Trigger:"):
			entry.Trigger = strings.TrimSpace(strings.TrimPrefix(line, "Pebble-Trigger:"))
		case strings.HasPrefix(line, "Pebble-Actor:"):
			entry.Actor = strings.TrimSpace(strings.TrimPrefix(line, "Pebble-Actor:"))
		case strings.HasPrefix(line, "Pebble-Content-Hash:"):
			entry.ContentHash = strings.TrimSpace(strings.TrimPrefix(line, "Pebble-Content-Hash:"))
		}
	}
}

func validateSnapshotRev(rev string) (string, error) {
	rev = strings.TrimSpace(rev)
	if rev == "" {
		return "", errors.New("snapshot revision is required")
	}
	if strings.HasPrefix(rev, "-") || strings.Contains(rev, "..") {
		return "", fmt.Errorf("invalid snapshot revision %q", rev)
	}
	for _, r := range rev {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			r == '.' || r == '_' || r == '/' || r == '~' || r == '^' || r == '-' {
			continue
		}
		return "", fmt.Errorf("invalid snapshot revision %q", rev)
	}
	return rev, nil
}

func (m *configSnapshotManager) readBundle(ctx context.Context, rev string) (config.PortableBundle, ConfigSnapshotEntry, error) {
	cleanRev, err := validateSnapshotRev(rev)
	if err != nil {
		return config.PortableBundle{}, ConfigSnapshotEntry{}, err
	}
	m.opMu.Lock()
	defer m.opMu.Unlock()
	if err := m.ensureRepoLocked(ctx); err != nil {
		return config.PortableBundle{}, ConfigSnapshotEntry{}, err
	}
	fullRev, err := m.runGit(ctx, "rev-parse", "--verify", cleanRev+"^{commit}")
	if err != nil {
		return config.PortableBundle{}, ConfigSnapshotEntry{}, fmt.Errorf("snapshot %q not found", cleanRev)
	}
	fullRev = strings.TrimSpace(fullRev)
	raw, err := m.runGit(ctx, "show", fullRev+":bundle.json")
	if err != nil {
		return config.PortableBundle{}, ConfigSnapshotEntry{}, fmt.Errorf("read snapshot %q bundle: %w", cleanRev, err)
	}
	var bundle config.PortableBundle
	if err := json.Unmarshal([]byte(raw), &bundle); err != nil {
		return config.PortableBundle{}, ConfigSnapshotEntry{}, fmt.Errorf("decode snapshot %q bundle: %w", cleanRev, err)
	}
	const fieldSep = "\x1f"
	metaOut, _ := m.runGit(ctx, "show", "-s", "--format=%H"+fieldSep+"%h"+fieldSep+"%aI"+fieldSep+"%s"+fieldSep+"%b", fullRev)
	entry := ConfigSnapshotEntry{Rev: fullRev}
	if len(fullRev) >= 7 {
		entry.ShortRev = fullRev[:7]
	}
	if parts := strings.SplitN(strings.TrimSpace(metaOut), fieldSep, 5); len(parts) >= 4 {
		entry.Rev = strings.TrimSpace(parts[0])
		entry.ShortRev = strings.TrimSpace(parts[1])
		entry.Timestamp = strings.TrimSpace(parts[2])
		entry.Subject = strings.TrimSpace(parts[3])
		if len(parts) == 5 {
			parseSnapshotTrailers(parts[4], &entry)
		}
	}
	return bundle, entry, nil
}

func (m *configSnapshotManager) unifiedDiffAgainstCurrent(ctx context.Context, rev string, currentBundle config.PortableBundle) (string, error) {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	if err := m.ensureRepoLocked(ctx); err != nil {
		return "", err
	}
	files, _, err := config.RenderSnapshotFiles(currentBundle)
	if err != nil {
		return "", err
	}
	// Diff current live bundle vs target snapshot using git diff --no-index in a
	// temp dir so we never mutate the working tree.
	tmpDir, err := os.MkdirTemp("", "pebble-snap-diff-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)
	curPath := filepath.Join(tmpDir, "current.json")
	snapPath := filepath.Join(tmpDir, "snapshot.json")
	if err := os.WriteFile(curPath, files["bundle.json"], 0o600); err != nil {
		return "", err
	}
	rawSnap, err := m.runGit(ctx, "show", rev+":bundle.json")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(snapPath, []byte(rawSnap), 0o600); err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, "git", "diff", "--no-index", "--unified=3", curPath, snapPath)
	procutil.HideWindow(cmd)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	_ = cmd.Run() // git diff --no-index exits 1 when differences exist
	return stdout.String(), nil
}

func computeConfigSnapshotDiff(entry ConfigSnapshotEntry, currentBundle, targetBundle config.PortableBundle) ConfigSnapshotDiff {
	cur := config.SanitizePortableBundleForSnapshot(currentBundle)
	tgt := config.SanitizePortableBundleForSnapshot(targetBundle)

	diff := ConfigSnapshotDiff{
		Rev:       entry.Rev,
		ShortRev:  entry.ShortRev,
		Timestamp: entry.Timestamp,
		Subject:   entry.Subject,
	}

	curSettings := cur
	curSettings.Bots, curSettings.Projects, curSettings.DeletedProjects = nil, nil, nil
	tgtSettings := tgt
	tgtSettings.Bots, tgtSettings.Projects, tgtSettings.DeletedProjects = nil, nil, nil
	curSB, _ := json.Marshal(curSettings)
	tgtSB, _ := json.Marshal(tgtSettings)
	diff.SettingsChanged = !bytes.Equal(curSB, tgtSB)

	curMB, _ := json.Marshal(cur.MeshSchedule)
	tgtMB, _ := json.Marshal(tgt.MeshSchedule)
	diff.MeshScheduleChanged = !bytes.Equal(curMB, tgtMB)

	curPB, _ := json.Marshal(cur.Projects)
	tgtPB, _ := json.Marshal(tgt.Projects)
	diff.ProjectsChanged = !bytes.Equal(curPB, tgtPB)

	curBots := make(map[string]config.PortableBotConfig, len(cur.Bots))
	for _, b := range cur.Bots {
		curBots[b.ID] = b
	}
	tgtBots := make(map[string]config.PortableBotConfig, len(tgt.Bots))
	for _, b := range tgt.Bots {
		tgtBots[b.ID] = b
	}

	for id, tb := range tgtBots {
		cb, exists := curBots[id]
		if !exists {
			diff.BotsAdded = append(diff.BotsAdded, id)
			continue
		}
		if changes := diffPortableBotFields(cb, tb); len(changes) > 0 {
			diff.BotsChanged = append(diff.BotsChanged, ConfigSnapshotBotDiff{ID: id, Changes: changes})
		}
	}
	for id := range curBots {
		if _, exists := tgtBots[id]; !exists {
			diff.BotsRemoved = append(diff.BotsRemoved, id)
		}
	}
	sort.Strings(diff.BotsAdded)
	sort.Strings(diff.BotsRemoved)
	sort.Slice(diff.BotsChanged, func(i, j int) bool { return diff.BotsChanged[i].ID < diff.BotsChanged[j].ID })

	diff.HasChanges = diff.SettingsChanged || diff.MeshScheduleChanged || diff.ProjectsChanged ||
		len(diff.BotsAdded) > 0 || len(diff.BotsRemoved) > 0 || len(diff.BotsChanged) > 0
	return diff
}

func jsonEqualSnapshotField(a, b any) bool {
	ab, _ := json.Marshal(a)
	bb, _ := json.Marshal(b)
	return bytes.Equal(ab, bb)
}

func computeConfigSnapshotImpact(currentBundle, targetBundle config.PortableBundle, diff ConfigSnapshotDiff, botsOnly bool, peerCount int, peerNames []string) ConfigSnapshotImpact {
	cur := config.SanitizePortableBundleForSnapshot(currentBundle)
	tgt := config.SanitizePortableBundleForSnapshot(targetBundle)

	scope := "global"
	if botsOnly {
		scope = "bots_only"
	}
	impact := ConfigSnapshotImpact{
		Scope:                scope,
		PropagatesToMesh:     true,
		OnlinePeerCount:      peerCount,
		OnlinePeerNames:      slices.Clone(peerNames),
		LocalFieldsPreserved: []string{"node", "desktop", "intranet", "tunnels", "localSecrets", "localEmbed"},
		WillDeleteBots:       slices.Clone(diff.BotsRemoved),
		WillRestoreBots:      slices.Clone(diff.BotsAdded),
	}
	if len(diff.BotsChanged) > 0 {
		updated := make([]string, 0, len(diff.BotsChanged))
		for _, bc := range diff.BotsChanged {
			updated = append(updated, bc.ID)
		}
		sort.Strings(updated)
		impact.WillUpdateBots = updated
	}

	if !botsOnly {
		var fields []string
		check := func(name string, a, b any) {
			if !jsonEqualSnapshotField(a, b) {
				fields = append(fields, name)
			}
		}
		check("primaryBotId", cur.PrimaryBotID, tgt.PrimaryBotID)
		check("pinnedBots", cur.PinnedBots, tgt.PinnedBots)
		check("defaultHarness", cur.DefaultHarness, tgt.DefaultHarness)
		check("customHarnesses", cur.CustomHarnesses, tgt.CustomHarnesses)
		check("defaultModels", struct {
			M  *string            `json:"m"`
			Ms *map[string]string `json:"ms"`
		}{cur.DefaultModel, cur.DefaultModels}, struct {
			M  *string            `json:"m"`
			Ms *map[string]string `json:"ms"`
		}{tgt.DefaultModel, tgt.DefaultModels})
		check("desktopWorker", struct {
			H *string `json:"h"`
			M *string `json:"m"`
		}{cur.DesktopHarness, cur.DesktopModel}, struct {
			H *string `json:"h"`
			M *string `json:"m"`
		}{tgt.DesktopHarness, tgt.DesktopModel})
		check("subagentWorker", struct {
			H *string `json:"h"`
			M *string `json:"m"`
		}{cur.SubagentHarness, cur.SubagentModel}, struct {
			H *string `json:"h"`
			M *string `json:"m"`
		}{tgt.SubagentHarness, tgt.SubagentModel})
		check("defaultPermissionMode", cur.DefaultPermissionMode, tgt.DefaultPermissionMode)
		check("defaultRunningSendMode", cur.DefaultRunningSendMode, tgt.DefaultRunningSendMode)
		check("defaultTimezone", cur.DefaultTimezone, tgt.DefaultTimezone)
		check("coordinatorCanApprove", cur.CoordinatorCanApprove, tgt.CoordinatorCanApprove)
		check("composerPredictionsEnabled", cur.ComposerPredictionsEnabled, tgt.ComposerPredictionsEnabled)
		check("sessionContext", cur.SessionContext, tgt.SessionContext)
		check("memory", cur.Memory, tgt.Memory)
		check("backgroundModel", cur.BackgroundModel, tgt.BackgroundModel)
		check("voicePolishModel", cur.VoicePolishModel, tgt.VoicePolishModel)
		check("voiceAsr", cur.VoiceASR, tgt.VoiceASR)
		check("meshSchedule", cur.MeshSchedule, tgt.MeshSchedule)
		check("vaultSecurity", cur.VaultSecurity, tgt.VaultSecurity)
		check("uiMode", cur.UIMode, tgt.UIMode)
		check("quotaAlerts", cur.QuotaAlerts, tgt.QuotaAlerts)
		check("pushCategories", cur.PushCategories, tgt.PushCategories)
		check("mcpPolicy", struct {
			Allow []string `json:"allow"`
			Deny  []string `json:"deny"`
		}{cur.MCPAllow, cur.MCPDeny}, struct {
			Allow []string `json:"allow"`
			Deny  []string `json:"deny"`
		}{tgt.MCPAllow, tgt.MCPDeny})
		impact.GlobalFieldsChanged = fields

		curProjs := make(map[string]any, len(cur.Projects))
		for _, p := range cur.Projects {
			curProjs[p.ID] = p
		}
		tgtProjs := make(map[string]any, len(tgt.Projects))
		for _, p := range tgt.Projects {
			tgtProjs[p.ID] = p
		}
		for id, tp := range tgtProjs {
			cp, exists := curProjs[id]
			if !exists {
				impact.WillRestoreProjects = append(impact.WillRestoreProjects, id)
				continue
			}
			if !jsonEqualSnapshotField(cp, tp) {
				impact.WillUpdateProjects = append(impact.WillUpdateProjects, id)
			}
		}
		for id := range curProjs {
			if _, exists := tgtProjs[id]; !exists {
				impact.WillDeleteProjects = append(impact.WillDeleteProjects, id)
			}
		}
		sort.Strings(impact.WillDeleteProjects)
		sort.Strings(impact.WillRestoreProjects)
		sort.Strings(impact.WillUpdateProjects)
	}
	return impact
}

func ptrStrVal(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func diffPortableBotFields(cur, tgt config.PortableBotConfig) []string {
	var changes []string
	if ptrStrVal(cur.Harness) != ptrStrVal(tgt.Harness) {
		changes = append(changes, fmt.Sprintf("harness: %q -> %q", ptrStrVal(cur.Harness), ptrStrVal(tgt.Harness)))
	}
	if ptrStrVal(cur.Model) != ptrStrVal(tgt.Model) {
		changes = append(changes, fmt.Sprintf("model: %q -> %q", ptrStrVal(cur.Model), ptrStrVal(tgt.Model)))
	}
	if cur.Name != tgt.Name {
		changes = append(changes, fmt.Sprintf("name: %q -> %q", cur.Name, tgt.Name))
	}
	if cur.PermissionMode != tgt.PermissionMode {
		changes = append(changes, fmt.Sprintf("permissionMode: %q -> %q", cur.PermissionMode, tgt.PermissionMode))
	}
	if cur.ProjectTarget != tgt.ProjectTarget {
		changes = append(changes, fmt.Sprintf("projectTarget: %q -> %q", cur.ProjectTarget, tgt.ProjectTarget))
	}
	if !slices.Equal(cur.AllowedProjects, tgt.AllowedProjects) {
		changes = append(changes, "allowedProjects changed")
	}
	curMO := map[string]string{}
	if cur.ModelOptions != nil {
		curMO = *cur.ModelOptions
	}
	tgtMO := map[string]string{}
	if tgt.ModelOptions != nil {
		tgtMO = *tgt.ModelOptions
	}
	if !maps.Equal(curMO, tgtMO) {
		changes = append(changes, "modelOptions changed")
	}
	curSchedB, _ := json.Marshal(cur.Schedules)
	tgtSchedB, _ := json.Marshal(tgt.Schedules)
	if !bytes.Equal(curSchedB, tgtSchedB) {
		changes = append(changes, fmt.Sprintf("schedules: %d -> %d", len(cur.Schedules), len(tgt.Schedules)))
	}
	if len(changes) == 0 {
		cb, _ := json.Marshal(cur)
		tb, _ := json.Marshal(tgt)
		if !bytes.Equal(cb, tb) {
			changes = append(changes, "other bot fields changed")
		}
	}
	return changes
}

func summarizePortableApplyResult(res config.PortableApplyResult) string {
	var parts []string
	if len(res.Added) > 0 {
		parts = append(parts, fmt.Sprintf("add %d bot(s): %s", len(res.Added), summarizeIDList(res.Added, 4)))
	}
	if len(res.Updated) > 0 {
		parts = append(parts, fmt.Sprintf("update %d bot(s): %s", len(res.Updated), summarizeIDList(res.Updated, 4)))
	}
	if len(res.Deleted) > 0 {
		parts = append(parts, fmt.Sprintf("delete %d bot(s): %s", len(res.Deleted), summarizeIDList(res.Deleted, 4)))
	}
	if len(parts) == 0 {
		return "update portable settings"
	}
	return strings.Join(parts, "; ")
}

func summarizeIDList(ids []string, maxShow int) string {
	if len(ids) <= maxShow {
		return strings.Join(ids, ", ")
	}
	return strings.Join(ids[:maxShow], ", ") + fmt.Sprintf(" +%d", len(ids)-maxShow)
}
