package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/node"
	"bot-hub/internal/project"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
	"weak"

	"github.com/jarvisluk/pebble-kit/procutil"
)

const (
	push413FirstBackoff             = 5 * time.Minute
	push413SecondBackoff            = 30 * time.Minute
	push413ResetAfter               = 6 * time.Hour
	defaultMirrorTmpCleanupInterval     = 5 * time.Minute
	standbyMirrorSyncTimeout            = 10 * time.Minute
	essentialMirrorFetchFallbackTimeout = 45 * time.Second
	essentialMirrorFetchChunkSize       = 128
	peerMirrorPushTimeout               = 90 * time.Second
	staleMirrorSyncCooldown             = 15 * time.Minute
)

type staleMirrorSyncKey struct {
	peerBaseURL string
	projectID   string
}

type staleMirrorSyncState struct {
	localDigest   string
	peerDigest    string
	suppressUntil time.Time
}

type staleMirrorSyncTracker struct {
	owner weak.Pointer[Hub]
	mu    sync.Mutex
	byKey map[staleMirrorSyncKey]staleMirrorSyncState
}

var hubStaleMirrorSyncs sync.Map // map[uintptr]*staleMirrorSyncTracker

func (h *Hub) staleMirrorTracker() *staleMirrorSyncTracker {
	if h == nil {
		return nil
	}
	key := uintptr(unsafe.Pointer(h))
	if v, ok := hubStaleMirrorSyncs.Load(key); ok {
		if t := v.(*staleMirrorSyncTracker); t.owner.Value() == h {
			return t
		}
	}
	t := &staleMirrorSyncTracker{
		owner: weak.Make(h),
		byKey: make(map[staleMirrorSyncKey]staleMirrorSyncState),
	}
	for {
		actual, loaded := hubStaleMirrorSyncs.LoadOrStore(key, t)
		if !loaded {
			runtime.AddCleanup(h, func(k uintptr) {
				if v, ok := hubStaleMirrorSyncs.Load(k); ok {
					if existing := v.(*staleMirrorSyncTracker); existing.owner.Value() == nil {
						hubStaleMirrorSyncs.CompareAndDelete(k, existing)
					}
				}
			}, key)
			return t
		}
		if existing := actual.(*staleMirrorSyncTracker); existing.owner.Value() == h {
			return existing
		}
		hubStaleMirrorSyncs.CompareAndDelete(key, actual)
	}
}

func (h *Hub) shouldSuppressStaleMirrorSync(peerBaseURL, projectID, localDigest, peerDigest string, now time.Time) bool {
	if localDigest == "" || peerDigest == "" {
		return false
	}
	t := h.staleMirrorTracker()
	if t == nil {
		return false
	}
	k := staleMirrorSyncKey{peerBaseURL: strings.TrimRight(strings.TrimSpace(peerBaseURL), "/"), projectID: projectID}
	t.mu.Lock()
	defer t.mu.Unlock()
	st, ok := t.byKey[k]
	if !ok {
		return false
	}
	if st.localDigest == localDigest && st.peerDigest == peerDigest && now.Before(st.suppressUntil) {
		return true
	}
	if !now.Before(st.suppressUntil) || st.localDigest != localDigest || st.peerDigest != peerDigest {
		delete(t.byKey, k)
	}
	return false
}

// recordStaleMirrorRejection records that a peer sync only yielded rejected stale/older refs
// for the given (localDigest, peerDigest) pair and returns true if a warning should be logged.
func (h *Hub) recordStaleMirrorRejection(peerBaseURL, projectID, localDigest, peerDigest string, now time.Time) bool {
	t := h.staleMirrorTracker()
	if t == nil {
		return true
	}
	k := staleMirrorSyncKey{peerBaseURL: strings.TrimRight(strings.TrimSpace(peerBaseURL), "/"), projectID: projectID}
	t.mu.Lock()
	defer t.mu.Unlock()
	st, ok := t.byKey[k]
	if ok && st.localDigest == localDigest && st.peerDigest == peerDigest && now.Before(st.suppressUntil) {
		return false
	}
	t.byKey[k] = staleMirrorSyncState{
		localDigest:   localDigest,
		peerDigest:    peerDigest,
		suppressUntil: now.Add(staleMirrorSyncCooldown),
	}
	return true
}

func (h *Hub) clearStaleMirrorSuppression(peerBaseURL, projectID string) {
	t := h.staleMirrorTracker()
	if t == nil {
		return
	}
	k := staleMirrorSyncKey{peerBaseURL: strings.TrimRight(strings.TrimSpace(peerBaseURL), "/"), projectID: projectID}
	t.mu.Lock()
	delete(t.byKey, k)
	t.mu.Unlock()
}

// cleanOrphanMirrorStagingRefs removes leftover loose staging refs directly from the
// filesystem (immune to packed-refs.lock and slow for-each-ref scans). Callers must hold
// LockProject(projectID) so no concurrent mirror fetch uses refs/pebble-staging.
func cleanOrphanMirrorStagingRefs(mirrorPath string) int {
	stagingDir := filepath.Join(mirrorPath, "refs", "pebble-staging")
	entries, err := os.ReadDir(stagingDir)
	if err != nil {
		return 0
	}
	removed := 0
	for _, ent := range entries {
		if err := os.RemoveAll(filepath.Join(stagingDir, ent.Name())); err == nil {
			removed++
		}
	}
	return removed
}

type push413BackoffState struct {
	digest        string
	attempts      int
	nextRetryAt   time.Time
	suppressed    bool
	lastErr       string
	lastLogAt     time.Time
	lastFailureAt time.Time
}

func push413PeerKey(peerBaseURL, projectID string) string {
	return "peer:" + strings.TrimRight(strings.TrimSpace(peerBaseURL), "/") + ":" + projectID
}

type push413BackoffTracker struct {
	owner weak.Pointer[Hub]
	mu    sync.Mutex
	byKey map[string]*push413BackoffState
}

var hubPush413Backoffs sync.Map // map[uintptr]*push413BackoffTracker

func (h *Hub) push413Tracker() *push413BackoffTracker {
	if h == nil {
		return nil
	}
	key := uintptr(unsafe.Pointer(h))
	if v, ok := hubPush413Backoffs.Load(key); ok {
		if t := v.(*push413BackoffTracker); t.owner.Value() == h {
			return t
		}
	}
	t := &push413BackoffTracker{
		owner: weak.Make(h),
		byKey: make(map[string]*push413BackoffState),
	}
	for {
		actual, loaded := hubPush413Backoffs.LoadOrStore(key, t)
		if !loaded {
			runtime.AddCleanup(h, func(k uintptr) {
				if v, ok := hubPush413Backoffs.Load(k); ok {
					if existing := v.(*push413BackoffTracker); existing.owner.Value() == nil {
						hubPush413Backoffs.CompareAndDelete(k, existing)
					}
				}
			}, key)
			return t
		}
		if existing := actual.(*push413BackoffTracker); existing.owner.Value() == h {
			return existing
		}
		hubPush413Backoffs.CompareAndDelete(key, actual)
	}
}

func isPayloadTooLargeError(err error) bool {
	return project.IsPayloadTooLargeError(err)
}

func shortDigestForLog(digest string) string {
	d := strings.TrimSpace(digest)
	if len(d) > 12 {
		return d[:12]
	}
	if d == "" {
		return "unknown"
	}
	return d
}

func (h *Hub) shouldSuppressPush413(key, digest string, now time.Time) bool {
	t := h.push413Tracker()
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	st, ok := t.byKey[key]
	if !ok {
		return false
	}
	if st.suppressed {
		if st.digest == digest {
			return true
		}
		// Keep suppressing unrelated ref churn during the reset window so
		// mirror-wide digest changes cannot reset the 413 backoff counter.
		return st.lastFailureAt.IsZero() || now.Sub(st.lastFailureAt) < push413ResetAfter
	}
	return !st.nextRetryAt.IsZero() && now.Before(st.nextRetryAt)
}

func (h *Hub) recordPush413Failure(key, projectID, digest string, now time.Time, err error) {
	t := h.push413Tracker()
	if t == nil {
		return
	}
	t.mu.Lock()
	st, ok := t.byKey[key]
	if !ok {
		st = &push413BackoffState{digest: digest}
		t.byKey[key] = st
	}
	st.digest = digest
	st.lastFailureAt = now
	st.attempts++
	st.lastErr = err.Error()
	var msg string
	switch st.attempts {
	case 1:
		st.nextRetryAt = now.Add(push413FirstBackoff)
		st.suppressed = false
		msg = fmt.Sprintf("[projects] git push hit HTTP 413 for %q (digest=%s, attempt=%d); backing off %s to avoid WAN storm: %s", projectID, shortDigestForLog(digest), st.attempts, push413FirstBackoff, st.lastErr)
	case 2:
		st.nextRetryAt = now.Add(push413SecondBackoff)
		st.suppressed = false
		msg = fmt.Sprintf("[projects] git push hit HTTP 413 again for %q (digest=%s, attempt=%d); backing off %s to avoid WAN storm: %s", projectID, shortDigestForLog(digest), st.attempts, push413SecondBackoff, st.lastErr)
	default:
		st.suppressed = true
		st.nextRetryAt = time.Time{}
		msg = fmt.Sprintf("[projects] git push hit HTTP 413 repeatedly for %q (digest=%s, attempt=%d); suppressing retries until push succeeds or reset window (%s) elapses: %s", projectID, shortDigestForLog(digest), st.attempts, push413ResetAfter, st.lastErr)
	}
	st.lastLogAt = now
	attempts := st.attempts
	suppressed := st.suppressed
	t.mu.Unlock()
	log.Print(msg)
	h.LogDiag("warn", "projects", msg, map[string]string{
		"projectId":  projectID,
		"digest":     shortDigestForLog(digest),
		"attempts":   strconv.Itoa(attempts),
		"suppressed": strconv.FormatBool(suppressed),
	})
}

func (h *Hub) clearPush413Backoff(key string) {
	t := h.push413Tracker()
	if t == nil {
		return
	}
	t.mu.Lock()
	delete(t.byKey, key)
	t.mu.Unlock()
}

const defaultHubProjectPollInterval, defaultHubProjectDebounce, defaultHubProjectStandbyInterval = 2 * time.Second, 3 * time.Second, 60 * time.Second

type peerMirrorPushReq struct {
	refNS        string
	sourceNodeID string
}

func (h *Hub) Mirrors() *project.MirrorManager {
	if h == nil {
		return nil
	}
	return h.mirrors
}

func (h *Hub) SetStandbyMirrorSyncFunc(fn func(ctx context.Context)) {
	if h == nil {
		return
	}
	h.projectsMu.Lock()
	h.standbyMirrorSyncFn = fn
	h.projectsMu.Unlock()
}

func (h *Hub) SetPeerMirrorPushFunc(fn func(ctx context.Context, projectID, refNamespace, sourceNodeID string)) {
	if h == nil {
		return
	}
	h.projectsMu.Lock()
	h.peerMirrorPushFn = fn
	h.projectsMu.Unlock()
}

func (h *Hub) EnsureKnownProjectMirror(ctx context.Context, projectID string) error {
	if h == nil || h.mirrors == nil {
		return nil
	}
	if _, ok := h.findProjectConfig(projectID); !ok {
		return nil
	}
	_, err := h.mirrors.EnsureMirror(ctx, projectID)
	if err == nil {
		h.invalidateMirrorDigest(projectID)
	}
	return err
}

func (h *Hub) SetProjectSyncIntervals(poll, debounce, standby time.Duration) {
	if h == nil {
		return
	}
	h.projectsMu.Lock()
	h.projectPollInterval, h.projectDebounce, h.projectStandbyInterval = poll, debounce, standby
	h.projectsMu.Unlock()
	h.wakeProjectSyncLoop()
}

func (h *Hub) wakeProjectSyncLoop() {
	if h == nil || h.projectSyncWake == nil {
		return
	}
	select {
	case h.projectSyncWake <- struct{}{}:
	default:
	}
}

func (h *Hub) OnMirrorPush(projectID, sourceNodeID string, updatedRefs []project.RefUpdate) {
	if h == nil || h.isClosed() {
		return
	}
	h.invalidateMirrorDigest(projectID)
	refNames := make([]string, 0, len(updatedRefs))
	for _, u := range updatedRefs {
		if u.Ref != "" {
			refNames = append(refNames, u.Ref)
		}
	}
	proj, ok := h.findProjectConfig(projectID)
	if !ok {
		proj = project.ProjectConfig{ID: projectID, Relay: project.RelayConfig{Mode: project.RelayModeHubMirror, RefNamespace: project.DefaultRefNamespace}}
	}
	if sourceNodeID != "" {
		h.recordMountSync(projectID, sourceNodeID, "", "", false, nil)
	}
	h.notifyAfterPush(proj, sourceNodeID, refNames)
}

func (h *Hub) handleProjectSyncPushed(nodeID string, payload node.ProjectSyncPushedPayload) {
	if h == nil || h.isClosed() {
		return
	}
	pid := strings.TrimSpace(payload.ProjectID)
	if pid == "" {
		return
	}
	proj, ok := h.findProjectConfig(pid)
	if !ok {
		return
	}
	if payload.RootCommit != "" && proj.RootCommit == "" {
		_ = h.updateProjectMetadataFromProbe(pid, &project.RepoProbe{IsGit: true, RootCommit: payload.RootCommit})
	}
	h.recordMountSync(pid, nodeID, "", "", false, nil)
	h.notifyAfterPush(proj, nodeID, payload.PushedRefs)
}

func (h *Hub) notifyAfterPush(proj project.ProjectConfig, sourceNodeID string, updatedRefs []string) {
	h.invalidateMirrorDigest(proj.ID)
	h.broadcastProjectPolicyToNodes(context.Background(), proj, "node", sourceNodeID, updatedRefs)
	localID := h.localProjectNodeID()
	if sourceNodeID != localID {
		h.queueLocalProjectFetch(proj.ID)
	} else if sourceNodeID != "" && proj.Relay.EffectiveMode() == project.RelayModeHubMirror {
		h.schedulePeerMirrorPush(proj.ID, proj.Relay.EffectiveRefNamespace(), sourceNodeID)
	}
	h.broadcast(Event{Type: "project_synced", Payload: map[string]any{"projectId": proj.ID, "source": "node", "nodeId": sourceNodeID, "updatedRefs": updatedRefs, "updatedAt": time.Now().UTC().Format(time.RFC3339)}})
	h.checkProjectDivergenceAsync(proj)
}

func (h *Hub) schedulePeerMirrorPush(projectID, refNS, sourceNodeID string) {
	if h == nil || h.isClosed() || strings.TrimSpace(projectID) == "" || strings.TrimSpace(sourceNodeID) == "" {
		return
	}
	h.projectsMu.Lock()
	fn := h.peerMirrorPushFn
	if fn == nil {
		h.projectsMu.Unlock()
		return
	}
	if h.projectPeerPushInFlight == nil {
		h.projectPeerPushInFlight = make(map[string]bool)
	}
	if h.projectPeerPushPending == nil {
		h.projectPeerPushPending = make(map[string]peerMirrorPushReq)
	}
	if h.projectPeerPushInFlight[projectID] {
		h.projectPeerPushPending[projectID] = peerMirrorPushReq{refNS: refNS, sourceNodeID: sourceNodeID}
		h.projectsMu.Unlock()
		return
	}
	h.projectPeerPushInFlight[projectID] = true
	h.projectsMu.Unlock()
	if !h.GoBackground(func() {
		curRefNS, curSourceNodeID := refNS, sourceNodeID
		for {
			baseCtx := h.bgCtx
			if baseCtx == nil {
				baseCtx = context.Background()
			}
			pctx, cancel := context.WithTimeout(baseCtx, peerMirrorPushTimeout)
			fn(pctx, projectID, curRefNS, curSourceNodeID)
			cancel()
			h.projectsMu.Lock()
			next, hasPending := h.projectPeerPushPending[projectID]
			if !hasPending || h.isClosed() {
				delete(h.projectPeerPushInFlight, projectID)
				delete(h.projectPeerPushPending, projectID)
				h.projectsMu.Unlock()
				return
			}
			delete(h.projectPeerPushPending, projectID)
			curRefNS, curSourceNodeID = next.refNS, next.sourceNodeID
			h.projectsMu.Unlock()
		}
	}) {
		h.projectsMu.Lock()
		delete(h.projectPeerPushInFlight, projectID)
		delete(h.projectPeerPushPending, projectID)
		h.projectsMu.Unlock()
	}
}

func (h *Hub) buildNotifyPayload(proj project.ProjectConfig, source, sourceNodeID string, updatedRefs []string) node.ProjectSyncNotifyPayload {
	sw, swUntracked := proj.Sync.ShadowWIP, proj.Sync.IsShadowWIPUntracked()
	return node.ProjectSyncNotifyPayload{ProjectID: proj.ID, SourceNodeID: sourceNodeID, Source: source, RefNamespace: proj.Relay.EffectiveRefNamespace(), RelayMode: proj.Relay.EffectiveMode(), RelayURL: proj.Relay.URL, CredEnvVar: proj.Relay.CredEnvVar, AutoPush: cloneBoolPtrHub(proj.Sync.AutoPush), AutoFetch: cloneBoolPtrHub(proj.Sync.AutoFetch), IntervalSec: proj.Sync.EffectiveIntervalSec(), ShadowWIP: &sw, ShadowWIPUntracked: &swUntracked, AutoFastForward: proj.Sync.EffectiveAutoFastForward(), ExpectedRoot: proj.RootCommit, UpdatedRefs: append([]string(nil), updatedRefs...), Timestamp: time.Now().Unix()}
}

func (h *Hub) broadcastProjectPolicyToNodes(ctx context.Context, proj project.ProjectConfig, source, excludeNodeID string, updatedRefs []string) {
	if h.nodes == nil {
		return
	}
	payload := h.buildNotifyPayload(proj, source, excludeNodeID, updatedRefs)
	h.nodes.BroadcastProjectSyncNotify(ctx, payload, excludeNodeID)
}

func (h *Hub) onNodeReconnectedProjects(nodeID string, info node.NodeInfo) {
	if h == nil || h.nodes == nil || h.isClosed() {
		return
	}
	h.ResetProjectHandoffPeer(nodeID)
	boundProjects := make(map[string]bool)
	for _, ws := range info.Workspaces {
		if pid := strings.TrimSpace(ws.ProjectID); pid != "" && ws.IsSyncEnabled() {
			boundProjects[pid] = true
		}
	}
	if len(boundProjects) == 0 {
		return
	}
	for _, proj := range h.snapshotProjectConfigs() {
		if !boundProjects[proj.ID] {
			continue
		}
		payload := h.buildNotifyPayload(proj, "reconnect", "", nil)
		_ = h.nodes.SendProjectSyncNotify(context.Background(), nodeID, payload)
	}
}

func (h *Hub) queueLocalProjectFetch(projectID string) {
	localID, workspaces, queued := h.localProjectNodeID(), h.snapshotLocalWorkspaces(), false
	h.projectsMu.Lock()
	if h.projectMounts == nil {
		h.projectMounts = make(map[string]*projectMountRuntime)
	}
	for _, ws := range workspaces {
		if strings.TrimSpace(ws.ProjectID) != projectID || !ws.IsSyncEnabled() {
			continue
		}
		key := h.mountRuntimeKey(projectID, localID, ws.Path)
		st, ok := h.projectMounts[key]
		if !ok {
			st = &projectMountRuntime{}
			h.projectMounts[key] = st
		}
		st.fetchQueued, queued = true, true
	}
	h.projectsMu.Unlock()
	if queued {
		h.wakeProjectSyncLoop()
	}
}

func (h *Hub) startProjectSyncLoops() { h.GoBackground(func() { h.runProjectSyncLoop(h.bgCtx) }) }

func (h *Hub) runProjectSyncLoop(ctx context.Context) {
	for {
		h.projectsMu.Lock()
		poll := h.projectPollInterval
		h.projectsMu.Unlock()
		if poll <= 0 {
			poll = defaultHubProjectPollInterval
		}
		timer := time.NewTimer(poll)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
			h.projectSyncTick(ctx)
		case <-h.projectSyncWake:
			timer.Stop()
			h.projectSyncTick(ctx)
		}
	}
}

func (h *Hub) projectSyncTick(ctx context.Context) {
	if ctx.Err() != nil || h.isClosed() {
		return
	}
	projects := h.snapshotProjectConfigs()
	if len(projects) == 0 {
		return
	}
	projByID := make(map[string]project.ProjectConfig, len(projects))
	for _, p := range projects {
		projByID[p.ID] = p
	}
	h.projectsMu.Lock()
	debounce, standbyInterval, standbyFn, lastStandby := h.projectDebounce, h.projectStandbyInterval, h.standbyMirrorSyncFn, h.projectStandbyLastSync
	h.projectsMu.Unlock()
	if debounce <= 0 {
		debounce = defaultHubProjectDebounce
	}
	if standbyInterval <= 0 {
		standbyInterval = defaultHubProjectStandbyInterval
	}
	now, localNodeID := time.Now(), h.localProjectNodeID()
	for _, ws := range h.snapshotLocalWorkspaces() {
		if ctx.Err() != nil {
			return
		}
		if !ws.IsSyncEnabled() || strings.TrimSpace(ws.Path) == "" {
			continue
		}
		proj, ok := projByID[strings.TrimSpace(ws.ProjectID)]
		if !ok {
			continue
		}
		remoteURL, credEnv, err := h.localRelayURLForProject(ctx, proj)
		if err != nil {
			continue
		}
		refNS, autoFF := proj.Relay.EffectiveRefNamespace(), strings.ToLower(strings.TrimSpace(ws.AutoFastForward))
		if autoFF == "" {
			autoFF = proj.Sync.EffectiveAutoFastForward()
		}
		shadowWIP := proj.Sync.ShadowWIP
		if ws.ShadowWIP != nil {
			shadowWIP = *ws.ShadowWIP
		}
		reconcileInterval, key := time.Duration(proj.Sync.EffectiveIntervalSec())*time.Second, h.mountRuntimeKey(proj.ID, localNodeID, ws.Path)
		wipInterval := defaultHubProjectDebounce
		if debounce > 0 && debounce < wipInterval {
			wipInterval = debounce
		}
		h.projectsMu.Lock()
		if h.projectMounts == nil {
			h.projectMounts = make(map[string]*projectMountRuntime)
		}
		st, exists := h.projectMounts[key]
		if !exists {
			st = &projectMountRuntime{lastReconcile: now}
			h.projectMounts[key] = st
		}
		needFetch, lastDigest, pendingDigest, pendingSince, dueReconcile := st.fetchQueued, st.lastDigest, st.pendingDigest, st.pendingSince, !st.lastReconcile.IsZero() && now.Sub(st.lastReconcile) >= reconcileInterval
		lastWIPDigest, pendingWIPDigest := st.lastWIPDigest, st.pendingWIPDigest
		dueWIPCheck := st.lastWIPCheck.IsZero() || now.Sub(st.lastWIPCheck) >= wipInterval
		h.projectsMu.Unlock()
		if (needFetch || dueReconcile) && proj.Sync.IsAutoFetch() {
			if busy, busyOp := project.IsRepoBusy(ws.Path); busy {
				if strings.HasSuffix(busyOp, "_lock") {
					h.checkAndAlertGitCrashLocks(ctx, ws.Path, proj.ID, "project_fetch")
				}
			}
			if busy, _ := project.IsRepoBusy(ws.Path); !busy {
				fctx, fcancel := context.WithTimeout(ctx, 45*time.Second)
				fres, ferr := project.FetchNodeRefs(fctx, project.FetchOptions{Dir: ws.Path, SelfNodeID: localNodeID, RemoteName: project.DefaultRemoteName, RemoteURL: remoteURL, RefNamespace: refNS, CredEnvVar: credEnv, AutoFastForward: autoFF})
				fcancel()
				if ferr != nil {
					h.recordMountSync(proj.ID, localNodeID, ws.Path, "", false, ferr)
					h.projectsMu.Lock()
					st.fetchQueued = false
					if dueReconcile {
						st.lastReconcile = now
					}
					h.projectsMu.Unlock()
				} else if fres == nil || !fres.Deferred {
					h.projectsMu.Lock()
					st.fetchQueued = false
					st.lastError = ""
					if dueReconcile {
						st.lastReconcile = now
					}
					h.projectsMu.Unlock()
				}
			}
		} else if dueReconcile {
			h.projectsMu.Lock()
			st.lastReconcile = now
			h.projectsMu.Unlock()
		}
		if !proj.Sync.IsAutoPush() {
			continue
		}
		// Startup sync-first gate: do not auto-push local refs to the cluster
		// before initial cluster reconciliation finishes (AutoFetch above still
		// runs first so a rejoining node pulls newer cluster commits before pushing).
		if !h.IsClusterSyncReady() {
			continue
		}
		dctx, dcancel := context.WithTimeout(ctx, 10*time.Second)
		digest, derr := project.ComputeSyncRefsDigest(dctx, ws.Path, true)
		dcancel()
		if derr != nil {
			h.recordMountSync(proj.ID, localNodeID, ws.Path, "", false, derr)
			continue
		}
		if digest == "" {
			continue
		}
		effectiveWIPDigest := lastWIPDigest
		if dueWIPCheck {
			if busy, _ := project.IsRepoBusy(ws.Path); !busy {
				wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
				wipDigest, werr := project.ComputeWorktreesWIPDigest(wctx, ws.Path, shadowWIP, true)
				wcancel()
				if werr == nil && wipDigest != "" {
					h.projectsMu.Lock()
					st.lastWIPCheck = now
					if st.lastWIPDigest == "" && wipDigest == project.WIPCleanDigest {
						st.lastWIPDigest = project.WIPCleanDigest
						lastWIPDigest = project.WIPCleanDigest
					}
					h.projectsMu.Unlock()
					effectiveWIPDigest = wipDigest
				}
			}
		} else if pendingWIPDigest != "" {
			effectiveWIPDigest = pendingWIPDigest
		}
		refsChanged := digest != lastDigest
		wipChanged := effectiveWIPDigest != "" && effectiveWIPDigest != lastWIPDigest
		shouldPush := false
		if refsChanged || wipChanged {
			if pendingDigest != digest || pendingWIPDigest != effectiveWIPDigest {
				h.projectsMu.Lock()
				st.pendingDigest, st.pendingWIPDigest, st.pendingSince = digest, effectiveWIPDigest, now
				h.projectsMu.Unlock()
			} else if now.Sub(pendingSince) >= debounce {
				shouldPush = true
			}
		} else if dueReconcile && shadowWIP {
			shouldPush = true
		}
		if !shouldPush {
			continue
		}
		push413Digest := digest
		if effectiveWIPDigest != "" {
			push413Digest = digest + ":" + effectiveWIPDigest
		}
		if h.shouldSuppressPush413(proj.ID, push413Digest, now) {
			continue
		}
		if busy, busyOp := project.IsRepoBusy(ws.Path); busy {
			if strings.HasSuffix(busyOp, "_lock") {
				h.checkAndAlertGitCrashLocks(ctx, ws.Path, proj.ID, "project_push")
				busy, _ = project.IsRepoBusy(ws.Path)
			}
			if busy {
				continue
			}
		}
		pctx, pcancel := context.WithTimeout(ctx, 60*time.Second)
		pres, perr := project.PushNodeRefs(pctx, project.PushOptions{Dir: ws.Path, NodeID: localNodeID, RemoteName: project.DefaultRemoteName, RemoteURL: remoteURL, RefNamespace: refNS, CredEnvVar: credEnv, ShadowWIP: shadowWIP, IncludeUntracked: shadowWIP && proj.Sync.IsShadowWIPUntracked(), SyncWorktrees: true, ExpectedRoot: proj.RootCommit})
		pcancel()
		if perr != nil {
			h.recordMountSync(proj.ID, localNodeID, ws.Path, "", false, perr)
			if isPayloadTooLargeError(perr) {
				h.recordPush413Failure(proj.ID, proj.ID, push413Digest, now, perr)
			}
			continue
		}
		if pres == nil || pres.Deferred {
			continue
		}
		h.clearPush413Backoff(proj.ID)
		h.projectsMu.Lock()
		if pres.RefsDigest != "" {
			st.lastDigest = pres.RefsDigest
		}
		if effectiveWIPDigest != "" {
			st.lastWIPDigest = effectiveWIPDigest
		}
		st.pendingDigest, st.pendingWIPDigest, st.lastReconcile = "", "", now
		h.projectsMu.Unlock()
		h.recordMountSync(proj.ID, localNodeID, ws.Path, "", false, nil)
		if pres.Pushed {
			h.notifyAfterPush(proj, localNodeID, pres.PushedRefs)
		}
	}
	if h.mirrors != nil {
		for _, proj := range projects {
			if ctx.Err() != nil {
				return
			}
			if proj.Relay.EffectiveMode() != project.RelayModeHubMirror || !proj.Upstream.ShouldMirrorFetch() {
				continue
			}
			if config.ContainsEnvRef(proj.Upstream.URL) {
				continue
			}
			interval := time.Duration(proj.Upstream.EffectiveIntervalSec()) * time.Second
			fp := projectUpstreamFingerprint(proj.Upstream)
			h.projectsMu.Lock()
			if h.projectUpstreamState == nil {
				h.projectUpstreamState = make(map[string]*projectUpstreamSyncState)
			}
			ust, seen := h.projectUpstreamState[proj.ID]
			if !seen {
				h.projectUpstreamState[proj.ID] = &projectUpstreamSyncState{lastFetch: now, fingerprint: fp}
				h.projectsMu.Unlock()
				continue
			}
			if ust.fingerprint != fp {
				ust.fingerprint, ust.consecFailures, ust.nextRetryAt, ust.lastErr, ust.lastLogAt, ust.suppressedLogs = fp, 0, time.Time{}, "", time.Time{}, 0
			}
			var due bool
			if ust.consecFailures > 0 {
				due = !now.Before(ust.nextRetryAt)
			} else {
				due = now.Sub(ust.lastFetch) >= interval
			}
			if due {
				ust.lastFetch = now
			}
			h.projectsMu.Unlock()
			if !due {
				continue
			}
			uctx, ucancel := context.WithTimeout(ctx, 60*time.Second)
			upRes, upErr := h.mirrors.FetchUpstream(uctx, proj.ID, proj.Upstream.URL, proj.Upstream.CredEnvVar)
			ucancel()
			if upErr != nil {
				h.recordProjectUpstreamFailure(proj.ID, fp, interval, now, upErr)
				continue
			}
			if recoveredFrom := h.recordProjectUpstreamSuccess(proj.ID, proj.Upstream, now); recoveredFrom > 0 {
				log.Printf("[projects] periodic upstream fetch recovered for %q after %d failure(s)", proj.ID, recoveredFrom)
			}
			if upRes != nil && upRes.Changed {
				h.invalidateMirrorDigest(proj.ID)
				if upRes.RootCommit != "" || upRes.DefaultBranch != "" {
					_ = h.updateProjectMetadataFromProbe(proj.ID, &project.RepoProbe{IsGit: true, RootCommit: upRes.RootCommit, DefaultBranch: upRes.DefaultBranch})
				}
				h.broadcastProjectPolicyToNodes(ctx, proj, "upstream", "", nil)
				h.queueLocalProjectFetch(proj.ID)
				h.broadcast(Event{Type: "project_synced", Payload: map[string]any{"projectId": proj.ID, "source": "upstream", "updatedAt": upRes.UpdatedAt}})
				h.checkProjectDivergenceAsync(proj)
			}
		}
	}
	if h.mirrors != nil {
		dueTmpClean := false
		h.projectsMu.Lock()
		if h.projectTmpCleanLastAt.IsZero() || now.Sub(h.projectTmpCleanLastAt) >= defaultMirrorTmpCleanupInterval {
			h.projectTmpCleanLastAt = now
			dueTmpClean = true
		}
		h.projectsMu.Unlock()
		if dueTmpClean {
			if removed, reclaimed := h.mirrors.CleanAllStaleTmpArtifacts(project.DefaultStaleTmpPackThreshold); removed > 0 {
				log.Printf("[projects] cleaned %d stale mirror temp artifact(s), reclaimed %.1f MiB", removed, float64(reclaimed)/(1<<20))
			}
		}
	}
	if standbyFn != nil {
		due := false
		if lastStandby.IsZero() {
			h.projectsMu.Lock()
			h.projectStandbyLastSync = now
			h.projectsMu.Unlock()
		} else if now.Sub(lastStandby) >= standbyInterval {
			h.projectsMu.Lock()
			if !h.projectStandbyInFlight {
				h.projectStandbyLastSync = now
				h.projectStandbyInFlight = true
				due = true
			}
			h.projectsMu.Unlock()
		}
		if due {
			if !h.GoBackground(func() {
				defer func() {
					h.projectsMu.Lock()
					h.projectStandbyInFlight = false
					h.projectStandbyLastSync = time.Now()
					h.projectsMu.Unlock()
				}()
				baseCtx := h.bgCtx
				if baseCtx == nil {
					baseCtx = context.Background()
				}
				sctx, scancel := context.WithTimeout(baseCtx, standbyMirrorSyncTimeout)
				standbyFn(sctx)
				scancel()
			}) {
				h.projectsMu.Lock()
				h.projectStandbyInFlight = false
				h.projectsMu.Unlock()
			}
		}
	}
}

var peerMirrorDigestClient = &http.Client{}

const (
	defaultMirrorDigestCacheTTL    = 2 * time.Minute
	maxMirrorDigestParallelWorkers = 8
	maxPeerDigestETagCacheEntries  = 64
)

type cachedMirrorDigest struct {
	refNamespace string
	digest       string
	ok           bool
	computedAt   time.Time
}

type mirrorDigestTarget struct {
	id string
	ns string
}

type mirrorDigestFlight struct {
	done   chan struct{}
	result map[string]string
}

type mirrorDigestCache struct {
	owner weak.Pointer[Hub]

	mu                  sync.RWMutex
	ttl                 time.Duration
	gen                 uint64
	snapshot            map[string]string
	snapshotTargetsHash uint64
	snapshotAt          time.Time
	snapshotValid       bool
	perProject          map[string]cachedMirrorDigest
	projectGen          map[string]uint64

	sfMu     sync.Mutex
	sfFlight *mirrorDigestFlight
}

var hubMirrorDigestCaches sync.Map // map[uintptr]*mirrorDigestCache

func (h *Hub) mirrorDigestCache() *mirrorDigestCache {
	if h == nil {
		return nil
	}
	key := uintptr(unsafe.Pointer(h))
	if v, ok := hubMirrorDigestCaches.Load(key); ok {
		if c := v.(*mirrorDigestCache); c.owner.Value() == h {
			return c
		}
	}
	c := &mirrorDigestCache{
		owner:      weak.Make(h),
		ttl:        defaultMirrorDigestCacheTTL,
		perProject: make(map[string]cachedMirrorDigest),
		projectGen: make(map[string]uint64),
	}
	for {
		actual, loaded := hubMirrorDigestCaches.LoadOrStore(key, c)
		if !loaded {
			runtime.AddCleanup(h, func(k uintptr) {
				if v, ok := hubMirrorDigestCaches.Load(k); ok {
					if existing := v.(*mirrorDigestCache); existing.owner.Value() == nil {
						hubMirrorDigestCaches.CompareAndDelete(k, existing)
					}
				}
			}, key)
			return c
		}
		if existing := actual.(*mirrorDigestCache); existing.owner.Value() == h {
			return existing
		}
		hubMirrorDigestCaches.CompareAndDelete(key, actual)
	}
}

// InvalidateMirrorDigest invalidates cached mirror digest entries for projectID
// (or all projects when projectID is empty) so the next read recomputes fresh refs.
func (h *Hub) InvalidateMirrorDigest(projectID string) {
	h.invalidateMirrorDigest(projectID)
}

func (h *Hub) invalidateMirrorDigest(projectID string) {
	c := h.mirrorDigestCache()
	if c == nil {
		return
	}
	pid := strings.TrimSpace(projectID)
	c.mu.Lock()
	c.gen++
	c.snapshotValid = false
	c.snapshot = nil
	if pid == "" {
		clear(c.perProject)
		for k := range c.projectGen {
			c.projectGen[k]++
		}
	} else {
		c.projectGen[pid]++
		delete(c.perProject, pid)
	}
	c.mu.Unlock()
}

func (h *Hub) setMirrorDigestCacheTTLForTest(ttl time.Duration) {
	if c := h.mirrorDigestCache(); c != nil {
		c.mu.Lock()
		c.ttl = ttl
		c.mu.Unlock()
	}
}

func hashMirrorDigestTarget(hw *uint64, id, ns string) {
	const prime64 = 1099511628211
	v := *hw
	for i := 0; i < len(id); i++ {
		v ^= uint64(id[i])
		v *= prime64
	}
	v ^= 0
	v *= prime64
	for i := 0; i < len(ns); i++ {
		v ^= uint64(ns[i])
		v *= prime64
	}
	v ^= 0xff
	v *= prime64
	*hw = v
}

func (h *Hub) mirrorDigestTargetsHash() (uint64, bool) {
	if h == nil || h.cfg == nil {
		return 0, false
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	const offset64 = 14695981039346656037
	var hash uint64 = offset64
	hasAny := false
	for i := range h.cfg.Projects {
		p := &h.cfg.Projects[i]
		if p.Relay.EffectiveMode() != project.RelayModeHubMirror {
			continue
		}
		hasAny = true
		hashMirrorDigestTarget(&hash, p.ID, p.Relay.EffectiveRefNamespace())
	}
	return hash, hasAny
}

func (h *Hub) snapshotMirrorDigestTargets() ([]mirrorDigestTarget, uint64) {
	if h == nil || h.cfg == nil {
		return nil, 0
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	const offset64 = 14695981039346656037
	var hash uint64 = offset64
	targets := make([]mirrorDigestTarget, 0, len(h.cfg.Projects))
	for i := range h.cfg.Projects {
		p := &h.cfg.Projects[i]
		if p.Relay.EffectiveMode() != project.RelayModeHubMirror {
			continue
		}
		ns := p.Relay.EffectiveRefNamespace()
		targets = append(targets, mirrorDigestTarget{id: p.ID, ns: ns})
		hashMirrorDigestTarget(&hash, p.ID, ns)
	}
	return targets, hash
}

func cloneMirrorDigestMap(src map[string]string) map[string]string {
	out := make(map[string]string, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func (h *Hub) mirrorRefsDigestCached(projectID, refNamespace string) (string, bool) {
	if h == nil || h.mirrors == nil {
		return "", false
	}
	c := h.mirrorDigestCache()
	if c == nil {
		return h.mirrors.MirrorRefsDigest(projectID, refNamespace)
	}
	now := time.Now()
	c.mu.RLock()
	ttl := c.ttl
	if entry, ok := c.perProject[projectID]; ok && entry.refNamespace == refNamespace && now.Sub(entry.computedAt) < ttl {
		c.mu.RUnlock()
		return entry.digest, entry.ok
	}
	startProjGen := c.projectGen[projectID]
	c.mu.RUnlock()

	digest, ok := h.mirrors.MirrorRefsDigest(projectID, refNamespace)
	computedAt := time.Now()

	c.mu.Lock()
	if c.projectGen[projectID] == startProjGen {
		c.perProject[projectID] = cachedMirrorDigest{
			refNamespace: refNamespace,
			digest:       digest,
			ok:           ok,
			computedAt:   computedAt,
		}
	}
	c.mu.Unlock()
	return digest, ok
}

func (h *Hub) ProjectMirrorDigests() map[string]string {
	if h == nil || h.mirrors == nil {
		return make(map[string]string)
	}
	targetsHash, hasAny := h.mirrorDigestTargetsHash()
	if !hasAny {
		return make(map[string]string)
	}
	c := h.mirrorDigestCache()
	now := time.Now()
	c.mu.RLock()
	if c.snapshotValid && c.snapshotTargetsHash == targetsHash && now.Sub(c.snapshotAt) < c.ttl {
		out := cloneMirrorDigestMap(c.snapshot)
		c.mu.RUnlock()
		return out
	}
	c.mu.RUnlock()

	c.sfMu.Lock()
	if flight := c.sfFlight; flight != nil {
		c.sfMu.Unlock()
		<-flight.done
		return cloneMirrorDigestMap(flight.result)
	}
	flight := &mirrorDigestFlight{done: make(chan struct{})}
	c.sfFlight = flight
	c.sfMu.Unlock()

	result := h.computeProjectMirrorDigestsLockedFlight(c)

	c.sfMu.Lock()
	flight.result = result
	c.sfFlight = nil
	close(flight.done)
	c.sfMu.Unlock()
	return cloneMirrorDigestMap(result)
}

func (h *Hub) computeProjectMirrorDigestsLockedFlight(c *mirrorDigestCache) map[string]string {
	targets, targetsHash := h.snapshotMirrorDigestTargets()
	if len(targets) == 0 {
		return make(map[string]string)
	}
	now := time.Now()
	c.mu.RLock()
	ttl := c.ttl
	if c.snapshotValid && c.snapshotTargetsHash == targetsHash && now.Sub(c.snapshotAt) < ttl {
		out := cloneMirrorDigestMap(c.snapshot)
		c.mu.RUnlock()
		return out
	}
	startGen := c.gen
	type missingItem struct {
		idx          int
		id           string
		ns           string
		startProjGen uint64
		digest       string
		ok           bool
	}
	resolved := make([]cachedMirrorDigest, len(targets))
	var missing []missingItem
	for i, t := range targets {
		if entry, ok := c.perProject[t.id]; ok && entry.refNamespace == t.ns && now.Sub(entry.computedAt) < ttl {
			resolved[i] = entry
		} else {
			missing = append(missing, missingItem{
				idx:          i,
				id:           t.id,
				ns:           t.ns,
				startProjGen: c.projectGen[t.id],
			})
		}
	}
	c.mu.RUnlock()

	if len(missing) == 1 {
		missing[0].digest, missing[0].ok = h.mirrors.MirrorRefsDigest(missing[0].id, missing[0].ns)
	} else if len(missing) > 1 {
		workers := maxMirrorDigestParallelWorkers
		if len(missing) < workers {
			workers = len(missing)
		}
		if cpu := runtime.NumCPU(); cpu > 0 && cpu < workers {
			workers = cpu
		}
		jobs := make(chan int, len(missing))
		for i := range missing {
			jobs <- i
		}
		close(jobs)
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range jobs {
					missing[i].digest, missing[i].ok = h.mirrors.MirrorRefsDigest(missing[i].id, missing[i].ns)
				}
			}()
		}
		wg.Wait()
	}

	computedAt := time.Now()
	out := make(map[string]string, len(targets))
	c.mu.Lock()
	for _, m := range missing {
		entry := cachedMirrorDigest{
			refNamespace: m.ns,
			digest:       m.digest,
			ok:           m.ok,
			computedAt:   computedAt,
		}
		resolved[m.idx] = entry
		if c.projectGen[m.id] == m.startProjGen {
			c.perProject[m.id] = entry
		}
	}
	for i, t := range targets {
		if resolved[i].ok {
			out[t.id] = resolved[i].digest
		}
	}
	if c.gen == startGen {
		c.snapshot = out
		c.snapshotTargetsHash = targetsHash
		c.snapshotAt = computedAt
		c.snapshotValid = true
	}
	c.mu.Unlock()
	return out
}

type peerDigestETagEntry struct {
	etag    string
	digests map[string]string
}

var (
	peerDigestETagMu    sync.RWMutex
	peerDigestETagCache = make(map[string]peerDigestETagEntry)
)

func peerDigestETagKey(baseURL, token string) string {
	h := fnv.New64a()
	_, _ = h.Write([]byte(baseURL))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(token))
	return fmt.Sprintf("%s#%x", baseURL, h.Sum64())
}

func fetchPeerMirrorDigests(ctx context.Context, cli *http.Client, baseURL, token string) (map[string]string, bool, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, baseURL+"/api/projects/mirrors/digests", nil)
	if err != nil {
		return nil, false, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	cacheKey := peerDigestETagKey(baseURL, token)
	peerDigestETagMu.RLock()
	cached, hasCached := peerDigestETagCache[cacheKey]
	peerDigestETagMu.RUnlock()
	if hasCached && cached.etag != "" {
		req.Header.Set("If-None-Match", cached.etag)
	}
	if cli == nil {
		cli = peerMirrorDigestClient
	}
	resp, err := cli.Do(req)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotModified && hasCached && cached.digests != nil {
		return cloneMirrorDigestMap(cached.digests), true, nil
	}
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusNotImplemented {
		return nil, false, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, false, fmt.Errorf("peer mirror digests returned HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Digests map[string]string `json:"digests"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil || payload.Digests == nil {
		return nil, false, nil
	}
	if etag := strings.TrimSpace(resp.Header.Get("ETag")); etag != "" {
		peerDigestETagMu.Lock()
		if len(peerDigestETagCache) >= maxPeerDigestETagCacheEntries {
			clear(peerDigestETagCache)
		}
		peerDigestETagCache[cacheKey] = peerDigestETagEntry{
			etag:    etag,
			digests: cloneMirrorDigestMap(payload.Digests),
		}
		peerDigestETagMu.Unlock()
	}
	return payload.Digests, true, nil
}

func (h *Hub) SyncProjectMirrorsFromPeer(ctx context.Context, peerBaseURL, peerToken string) (int, error) {
	return h.SyncProjectMirrorsFromPeerWithDigests(ctx, peerBaseURL, peerToken, nil, false)
}

func (h *Hub) ProjectMirrorsNeedSync(ctx context.Context, cli *http.Client, peerBaseURL, peerToken string) (map[string]string, bool, bool) {
	if h == nil || h.mirrors == nil {
		return nil, false, false
	}
	projects := h.snapshotProjectConfigs()
	if len(projects) == 0 {
		return nil, true, false
	}
	peerDigests, hasPeerDigests, digestErr := fetchPeerMirrorDigests(ctx, cli, strings.TrimRight(strings.TrimSpace(peerBaseURL), "/"), strings.TrimSpace(peerToken))
	if digestErr != nil {
		return nil, false, false
	}
	if !hasPeerDigests {
		for _, proj := range projects {
			if proj.Relay.EffectiveMode() == project.RelayModeHubMirror {
				return nil, false, true
			}
		}
		return nil, false, false
	}
	for _, proj := range projects {
		if proj.Relay.EffectiveMode() != project.RelayModeHubMirror {
			continue
		}
		peerDigest, existsOnPeer := peerDigests[proj.ID]
		if localDigest, hasLocal := h.mirrorRefsDigestCached(proj.ID, proj.Relay.EffectiveRefNamespace()); (!existsOnPeer && (!hasLocal || localDigest == "")) || (existsOnPeer && hasLocal && localDigest == peerDigest) {
			continue
		}
		return peerDigests, true, true
	}
	return peerDigests, true, false
}

func (h *Hub) SyncProjectMirrorsFromPeerWithDigests(ctx context.Context, peerBaseURL, peerToken string, preloadedDigests map[string]string, hasPreloadedDigests bool) (int, error) {
	if h == nil || h.mirrors == nil {
		return 0, errors.New("mirror manager unavailable")
	}
	base := strings.TrimRight(strings.TrimSpace(peerBaseURL), "/")
	if base == "" {
		return 0, errors.New("peer base URL is required")
	}
	if err := project.ValidateRemoteURL(base); err != nil {
		return 0, err
	}
	if parsedBase, perr := url.Parse(base); perr != nil || (parsedBase.Scheme != "http" && parsedBase.Scheme != "https") || parsedBase.Host == "" || parsedBase.User != nil || parsedBase.RawQuery != "" || parsedBase.Fragment != "" {
		return 0, &project.Error{Code: project.ErrCodeInvalidRemoteURL, Message: "peerBaseURL must be an http:// or https:// URL without credentials, query, or fragment"}
	}
	projects := h.snapshotProjectConfigs()
	if len(projects) == 0 {
		return 0, nil
	}
	var extraEnv []string
	tok := strings.TrimSpace(peerToken)
	if strings.ContainsAny(tok, "\r\n\x00") {
		return 0, errors.New("peer token contains invalid control characters")
	}
	if tok != "" {
		extraEnv = append(extraEnv, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.extraHeader", "GIT_CONFIG_VALUE_0=Authorization: Bearer "+tok)
	}
	peerDigests, hasPeerDigests := preloadedDigests, hasPreloadedDigests
	if !hasPeerDigests {
		var digestErr error
		peerDigests, hasPeerDigests, digestErr = fetchPeerMirrorDigests(ctx, nil, base, tok)
		if digestErr != nil {
			return 0, fmt.Errorf("fetch peer mirror digests: %w", digestErr)
		}
	}
	targets := make([]project.ProjectConfig, 0, len(projects))
	for _, proj := range projects {
		if proj.Relay.EffectiveMode() != project.RelayModeHubMirror {
			continue
		}
		if hasPeerDigests {
			peerDigest, existsOnPeer := peerDigests[proj.ID]
			localDigest, hasLocal := h.mirrorRefsDigestCached(proj.ID, proj.Relay.EffectiveRefNamespace())
			if !existsOnPeer && (!hasLocal || localDigest == "") {
				continue
			}
			if existsOnPeer && hasLocal && localDigest == peerDigest {
				h.clearStaleMirrorSuppression(base, proj.ID)
				continue
			}
			if existsOnPeer && hasLocal && h.shouldSuppressStaleMirrorSync(base, proj.ID, localDigest, peerDigest, time.Now()) {
				continue
			}
		}
		targets = append(targets, proj)
	}
	if len(targets) == 0 {
		return 0, nil
	}
	workers := 4
	if len(targets) < workers {
		workers = len(targets)
	}
	baseEnv := filterMirrorGitEnv(os.Environ())
	baseEnv = append(baseEnv, "GIT_TERMINAL_PROMPT=0")
	baseEnv = append(baseEnv, extraEnv...)
	var synced atomic.Int64
	var errMu sync.Mutex
	var firstErr error
	var jobs = make(chan project.ProjectConfig, len(targets))
	var wg sync.WaitGroup
	for _, proj := range targets {
		jobs <- proj
	}
	close(jobs)
	recordErr := func(err error) {
		if err == nil {
			return
		}
		errMu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		errMu.Unlock()
	}
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for proj := range jobs {
				if ctx.Err() != nil {
					recordErr(ctx.Err())
					return
				}
				mirrorPath, err := h.mirrors.EnsureMirror(ctx, proj.ID)
				if err != nil {
					recordErr(err)
					continue
				}
				ns := proj.Relay.EffectiveRefNamespace()
				beforeDigest, _ := h.mirrorRefsDigestCached(proj.ID, ns)
				peerDigest, hasPeerDigestForProj := "", false
				if hasPeerDigests {
					peerDigest, hasPeerDigestForProj = peerDigests[proj.ID]
				}
				peerGitURL := base + "/api/git/" + proj.ID + ".git"
				selfNodeID := h.localProjectNodeID()
				skipNotFound, rejectedRefs, partialUpdated, fetchErr := func() (bool, int, bool, error) {
					unlock := h.mirrors.LockProject(proj.ID)
					defer unlock()
					if hasPeerDigestForProj && peerDigest != "" {
						if curDigest, hasCur := h.mirrorRefsDigestCached(proj.ID, ns); hasCur && curDigest == peerDigest {
							return true, 0, false, nil
						}
					}
					skip, rej, updated, err := syncMirrorRefsSafelyFromPeer(ctx, mirrorPath, peerGitURL, ns, selfNodeID, tok, baseEnv)
					if updated || (!skip && err == nil) {
						h.mirrors.InvalidateInspectCache(proj.ID)
						h.invalidateMirrorDigest(proj.ID)
					}
					if err != nil {
						return false, rej, updated, fmt.Errorf("sync mirror %q from peer: %w", proj.ID, err)
					}
					return skip, rej, updated, nil
				}()
				if rejectedRefs > 0 {
					shouldLog := true
					if !partialUpdated && fetchErr == nil && hasPeerDigestForProj && peerDigest != "" {
						shouldLog = h.recordStaleMirrorRejection(base, proj.ID, beforeDigest, peerDigest, time.Now())
					}
					if shouldLog {
						h.LogDiag("warn", "projects", fmt.Sprintf("Rejected %d stale/older peer mirror ref(s) for project %q to prevent backfill", rejectedRefs, proj.ID), map[string]string{
							"projectId": proj.ID,
							"rejected":  strconv.Itoa(rejectedRefs),
						})
					}
				} else if partialUpdated || (!skipNotFound && fetchErr == nil) {
					h.clearStaleMirrorSuppression(base, proj.ID)
				}
				if skipNotFound {
					continue
				}
				if partialUpdated {
					h.invalidateMirrorDigest(proj.ID)
					if afterDigest, ok := h.mirrorRefsDigestCached(proj.ID, ns); !ok || afterDigest != beforeDigest {
						h.broadcastProjectPolicyToNodes(ctx, proj, "peer_mirror", "", nil)
						h.queueLocalProjectFetch(proj.ID)
					}
				}
				if fetchErr != nil {
					recordErr(fetchErr)
					continue
				}
				synced.Add(1)
				if !partialUpdated {
					h.invalidateMirrorDigest(proj.ID)
					if afterDigest, ok := h.mirrorRefsDigestCached(proj.ID, ns); !ok || afterDigest != beforeDigest {
						h.broadcastProjectPolicyToNodes(ctx, proj, "peer_mirror", "", nil)
						h.queueLocalProjectFetch(proj.ID)
					}
				}
			}
		}()
	}
	wg.Wait()
	return int(synced.Load()), firstErr
}

var mirrorStageSeq atomic.Uint64

type mirrorRefMeta struct {
	sha      string
	commitTS int64
	symref   string
}

func runMirrorGitCmd(ctx context.Context, mirrorPath string, env []string, stdin string, args ...string) (string, string, error) {
	fullArgs := append([]string{
		"-c", "core.quotepath=false",
		"-c", "core.hooksPath=" + os.DevNull,
		"-c", "core.fsmonitor=false",
		"-c", "protocol.ext.allow=never",
		"-C", mirrorPath,
	}, args...)
	cmd := exec.CommandContext(ctx, "git", fullArgs...)
	procutil.HideWindowNoConsole(cmd)
	project.ConfigureGitProcessGroup(cmd)
	cmd.Env = env
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if err != nil && cmd.Process != nil {
		project.WaitGitProcessGroupExit(cmd.Process.Pid, 2*time.Second)
	}
	return strings.TrimSpace(stdout.String()), strings.TrimSpace(stderr.String()), err
}

func listMirrorRefsWithTimestamps(ctx context.Context, mirrorPath string, env []string, prefixes ...string) map[string]mirrorRefMeta {
	args := append([]string{"for-each-ref", "--format=%(refname)\t%(objectname)\t%(committerdate:unix)\t%(symref)"}, prefixes...)
	out, _, err := runMirrorGitCmd(ctx, mirrorPath, env, "", args...)
	res := make(map[string]mirrorRefMeta)
	if err != nil || out == "" {
		return res
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 2 {
			continue
		}
		var ts int64
		if len(parts) >= 3 {
			ts, _ = strconv.ParseInt(strings.TrimSpace(parts[2]), 10, 64)
		}
		var sym string
		if len(parts) >= 4 {
			sym = strings.TrimSpace(parts[3])
		}
		res[strings.TrimSpace(parts[0])] = mirrorRefMeta{
			sha:      strings.TrimSpace(parts[1]),
			commitTS: ts,
			symref:   sym,
		}
	}
	return res
}

func isMirrorSymrefPath(refName string) bool {
	return refName == project.UpstreamRefsPrefix+"/HEAD" || strings.HasSuffix(refName, "/HEAD")
}

func isSyncableUpstreamMirrorRef(refName string) bool {
	return strings.HasPrefix(refName, project.UpstreamRefsPrefix+"/heads/") ||
		strings.HasPrefix(refName, project.UpstreamRefsPrefix+"/tags/")
}

// healMirrorUpstreamHeadSymref restores refs/upstream/HEAD to a proper symbolic
// ref if a prior run left it detached as a regular ref (or missing) while
// refs/upstream/heads/* branches exist.
func healMirrorUpstreamHeadSymref(ctx context.Context, mirrorPath string, env []string, localRefs map[string]mirrorRefMeta) {
	upstreamHead := project.UpstreamRefsPrefix + "/HEAD"
	if meta, exists := localRefs[upstreamHead]; exists && meta.symref != "" {
		return
	}
	headsPrefix := project.UpstreamRefsPrefix + "/heads/"
	var targetBranch string
	for _, preferred := range []string{"main", "master"} {
		cand := headsPrefix + preferred
		if _, ok := localRefs[cand]; ok {
			targetBranch = cand
			break
		}
	}
	if targetBranch == "" {
		// If refs/upstream/HEAD existed as a detached ref, prefer any branch matching its SHA.
		if meta, exists := localRefs[upstreamHead]; exists && meta.sha != "" {
			for refName, rMeta := range localRefs {
				if strings.HasPrefix(refName, headsPrefix) && strings.EqualFold(rMeta.sha, meta.sha) {
					if targetBranch == "" || refName < targetBranch {
						targetBranch = refName
					}
				}
			}
		}
	}
	if targetBranch != "" {
		_, _, _ = runMirrorGitCmd(ctx, mirrorPath, env, "", "symbolic-ref", upstreamHead, targetBranch)
	}
}

func isMirrorAncestor(ctx context.Context, mirrorPath string, env []string, olderSHA, newerSHA string) bool {
	if olderSHA == "" || newerSHA == "" {
		return false
	}
	_, _, err := runMirrorGitCmd(ctx, mirrorPath, env, "", "merge-base", "--is-ancestor", olderSHA, newerSHA)
	return err == nil
}

func isSelfNodeMirrorRef(refName, ns, selfNodeID string) bool {
	self := strings.TrimSpace(selfNodeID)
	if self == "" {
		return false
	}
	return strings.HasPrefix(refName, strings.TrimRight(ns, "/")+"/"+self+"/")
}

func isEssentialMirrorRef(refName, ns string) bool {
	if isMirrorSymrefPath(refName) {
		return false
	}
	if isSyncableUpstreamMirrorRef(refName) {
		return true
	}
	nsPrefix := strings.TrimRight(ns, "/") + "/"
	if !strings.HasPrefix(refName, nsPrefix) {
		return false
	}
	rest := strings.TrimPrefix(refName, nsPrefix)
	_, afterNode, ok := strings.Cut(rest, "/")
	if !ok {
		return false
	}
	category, _, ok := strings.Cut(afterNode, "/")
	if !ok {
		return false
	}
	return category == "heads" || category == "tags"
}

func essentialMirrorStageRefspec(refName, ns, stagePrefix string) (string, bool) {
	if isMirrorSymrefPath(refName) {
		return "", false
	}
	if isSyncableUpstreamMirrorRef(refName) {
		suffix := strings.TrimPrefix(refName, project.UpstreamRefsPrefix+"/")
		return fmt.Sprintf("+%s:%s/upstream/%s", refName, stagePrefix, suffix), true
	}
	nsPrefix := strings.TrimRight(ns, "/") + "/"
	if strings.HasPrefix(refName, nsPrefix) && isEssentialMirrorRef(refName, ns) {
		suffix := strings.TrimPrefix(refName, nsPrefix)
		return fmt.Sprintf("+%s:%s/pebble/%s", refName, stagePrefix, suffix), true
	}
	return "", false
}

func reconcileStagedMirrorRefs(ctx context.Context, mirrorPath, stagePrefix, ns, selfNodeID string, baseEnv []string) (int, bool, error) {
	stagedRefs := listMirrorRefsWithTimestamps(ctx, mirrorPath, baseEnv, stagePrefix)
	if len(stagedRefs) == 0 {
		return 0, false, nil
	}
	localRefs := listMirrorRefsWithTimestamps(ctx, mirrorPath, baseEnv, ns, project.UpstreamRefsPrefix)
	pebbleStagePrefix := stagePrefix + "/pebble/"
	upstreamStagePrefix := stagePrefix + "/upstream/"
	var updates strings.Builder
	rejected := 0
	for stageRef, peerMeta := range stagedRefs {
		var targetRef string
		switch {
		case strings.HasPrefix(stageRef, pebbleStagePrefix):
			targetRef = strings.TrimRight(ns, "/") + "/" + strings.TrimPrefix(stageRef, pebbleStagePrefix)
		case strings.HasPrefix(stageRef, upstreamStagePrefix):
			targetRef = project.UpstreamRefsPrefix + "/" + strings.TrimPrefix(stageRef, upstreamStagePrefix)
			if !isSyncableUpstreamMirrorRef(targetRef) {
				continue
			}
		default:
			continue
		}
		if isMirrorSymrefPath(targetRef) {
			continue
		}
		localMeta, exists := localRefs[targetRef]
		if exists && localMeta.symref != "" {
			// Never pass a symbolic ref to git update-ref --stdin: git dereferences
			// symrefs, causing fatal "multiple updates for '<target>' (including one
			// via symref '...')" collisions with the real target ref.
			continue
		}
		if !exists {
			updates.WriteString("update ")
			updates.WriteString(targetRef)
			updates.WriteByte(' ')
			updates.WriteString(peerMeta.sha)
			updates.WriteByte('\n')
			continue
		}
		if strings.EqualFold(localMeta.sha, peerMeta.sha) {
			continue
		}
		// Reject strict-ancestor backfill unconditionally.
		if isMirrorAncestor(ctx, mirrorPath, baseEnv, peerMeta.sha, localMeta.sha) {
			rejected++
			continue
		}
		// Accept strict fast-forward.
		if isMirrorAncestor(ctx, mirrorPath, baseEnv, localMeta.sha, peerMeta.sha) {
			updates.WriteString("update ")
			updates.WriteString(targetRef)
			updates.WriteByte(' ')
			updates.WriteString(peerMeta.sha)
			updates.WriteByte(' ')
			updates.WriteString(localMeta.sha)
			updates.WriteByte('\n')
			continue
		}
		// Diverged history: never let a remote peer overwrite this node's own
		// live namespace with a non-fast-forward ref; for other refs, require a
		// strictly newer committer generation watermark.
		if isSelfNodeMirrorRef(targetRef, ns, selfNodeID) {
			rejected++
			continue
		}
		if peerMeta.commitTS > localMeta.commitTS {
			updates.WriteString("update ")
			updates.WriteString(targetRef)
			updates.WriteByte(' ')
			updates.WriteString(peerMeta.sha)
			updates.WriteByte(' ')
			updates.WriteString(localMeta.sha)
			updates.WriteByte('\n')
		} else {
			rejected++
		}
	}
	if updates.Len() > 0 {
		if _, uStderr, uErr := runMirrorGitCmd(ctx, mirrorPath, baseEnv, updates.String(), "update-ref", "--stdin"); uErr != nil {
			return rejected, false, fmt.Errorf("apply safe mirror updates: %s (%w)", uStderr, uErr)
		}
		afterUpstream := listMirrorRefsWithTimestamps(ctx, mirrorPath, baseEnv, project.UpstreamRefsPrefix)
		healMirrorUpstreamHeadSymref(ctx, mirrorPath, baseEnv, afterUpstream)
		return rejected, true, nil
	}
	healMirrorUpstreamHeadSymref(ctx, mirrorPath, baseEnv, localRefs)
	return rejected, false, nil
}

func syncEssentialMirrorRefsFallback(ctx context.Context, mirrorPath, peerGitURL, stagePrefix, ns, selfNodeID string, baseEnv []string) (int, bool, error) {
	lsOut, lsStderr, lsErr := runMirrorGitCmd(ctx, mirrorPath, baseEnv, "",
		"ls-remote", "--refs", peerGitURL,
		strings.TrimRight(ns, "/")+"/*",
		project.UpstreamRefsPrefix+"/heads/*",
		project.UpstreamRefsPrefix+"/tags/*",
	)
	if lsErr != nil {
		if lsStderr != "" {
			return 0, false, errors.New(lsStderr)
		}
		return 0, false, lsErr
	}
	if lsOut == "" {
		return 0, false, nil
	}
	localRefs := listMirrorRefsWithTimestamps(ctx, mirrorPath, baseEnv, ns, project.UpstreamRefsPrefix)
	var refspecs []string
	for _, line := range strings.Split(lsOut, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		sha, refName, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		sha = strings.TrimSpace(sha)
		refName = strings.TrimSpace(refName)
		if sha == "" || refName == "" || strings.HasSuffix(refName, "^{}") {
			continue
		}
		if !isEssentialMirrorRef(refName, ns) {
			continue
		}
		if localMeta, exists := localRefs[refName]; exists && strings.EqualFold(localMeta.sha, sha) {
			continue
		}
		if spec, ok := essentialMirrorStageRefspec(refName, ns, stagePrefix); ok {
			refspecs = append(refspecs, spec)
		}
	}
	if len(refspecs) == 0 {
		return 0, false, nil
	}
	for i := 0; i < len(refspecs); i += essentialMirrorFetchChunkSize {
		end := i + essentialMirrorFetchChunkSize
		if end > len(refspecs) {
			end = len(refspecs)
		}
		preTmp := project.SnapshotMirrorTmpArtifacts(mirrorPath)
		fetchArgs := append([]string{"fetch", "--no-tags", peerGitURL}, refspecs[i:end]...)
		if _, fStderr, fErr := runMirrorGitCmd(ctx, mirrorPath, baseEnv, "", fetchArgs...); fErr != nil {
			_, _ = project.CleanOrphanMirrorTmpArtifacts(mirrorPath, preTmp)
			if fStderr != "" {
				return 0, false, errors.New(fStderr)
			}
			return 0, false, fErr
		}
	}
	return reconcileStagedMirrorRefs(ctx, mirrorPath, stagePrefix, ns, selfNodeID, baseEnv)
}

// syncMirrorRefsSafelyFromPeer fetches peer refs into an isolated staging
// namespace first, then reconciles each ref against the local mirror using
// strict-ancestor anti-backfill and generation timestamp checks so an offline
// reconnecting node can never overwrite or prune newer cluster refs.
func syncMirrorRefsSafelyFromPeer(ctx context.Context, mirrorPath, peerGitURL, ns, selfNodeID, tok string, baseEnv []string) (bool, int, bool, error) {
	// Reap any orphaned staging directories from prior crashed/timed-out syncs
	// before fetching. Safe because the caller holds LockProject(projectID).
	if removed := cleanOrphanMirrorStagingRefs(mirrorPath); removed > 0 {
		log.Printf("[projects] cleaned %d orphaned staging dir(s) in %s before peer mirror fetch", removed, mirrorPath)
	}
	stagePrefix := fmt.Sprintf("refs/pebble-staging/s%d", mirrorStageSeq.Add(1))
	defer func() {
		stageRel := filepath.Join(mirrorPath, filepath.FromSlash(stagePrefix))
		_ = os.RemoveAll(stageRel)
		// Fast path: skip slow git for-each-ref / update-ref when packed-refs has no staging refs.
		if packedData, err := os.ReadFile(filepath.Join(mirrorPath, "packed-refs")); err != nil || !bytes.Contains(packedData, []byte("refs/pebble-staging/")) {
			return
		}
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		staged := listMirrorRefsWithTimestamps(cleanupCtx, mirrorPath, baseEnv, stagePrefix)
		if len(staged) == 0 {
			return
		}
		var sb strings.Builder
		for refName := range staged {
			sb.WriteString("delete ")
			sb.WriteString(refName)
			sb.WriteByte('\n')
		}
		_, _, _ = runMirrorGitCmd(cleanupCtx, mirrorPath, baseEnv, sb.String(), "update-ref", "--stdin")
	}()

	preTmp := project.SnapshotMirrorTmpArtifacts(mirrorPath)
	_, stderr, err := runMirrorGitCmd(ctx, mirrorPath, baseEnv, "",
		"fetch", "--no-tags", peerGitURL,
		fmt.Sprintf("+%s/*:%s/pebble/*", ns, stagePrefix),
		fmt.Sprintf("+%s/heads/*:%s/upstream/heads/*", project.UpstreamRefsPrefix, stagePrefix),
		fmt.Sprintf("+%s/tags/*:%s/upstream/tags/*", project.UpstreamRefsPrefix, stagePrefix),
	)
	if err != nil {
		orphanRemoved, orphanReclaimed := project.CleanOrphanMirrorTmpArtifacts(mirrorPath, preTmp)
		staleRemoved, staleReclaimed := project.CleanStaleTmpPacks(mirrorPath, project.DefaultStaleTmpPackThreshold)
		if totalRemoved := orphanRemoved + staleRemoved; totalRemoved > 0 {
			log.Printf("[projects] peer mirror fetch aborted for %s; cleaned %d orphan/stale tmp artifact(s) (%.1f MiB)", mirrorPath, totalRemoved, float64(orphanReclaimed+staleReclaimed)/(1<<20))
		}
		msg := stderr
		if tok != "" && len(tok) >= 4 {
			msg = strings.ReplaceAll(msg, tok, "[REDACTED]")
		}
		if msg == "" {
			msg = err.Error()
		}
		if ctxErr := ctx.Err(); ctxErr != nil && !strings.Contains(strings.ToLower(msg), strings.ToLower(ctxErr.Error())) {
			msg = fmt.Sprintf("%v (%s)", ctxErr, msg)
		}
		if lower := strings.ToLower(msg); strings.Contains(lower, "404") || strings.Contains(lower, "not found") {
			return true, 0, false, nil
		}
		// Degraded recovery on fetch deadline: if a bloated wip/ or tasks/ ref
		// prevented the full fetch from completing within budget, sync essential
		// heads/tags/upstream refs once on a bounded context so branch sync stays
		// fresh while still returning the timeout error to trigger peer backoff.
		if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
			fbCtx, fbCancel := context.WithTimeout(context.WithoutCancel(ctx), essentialMirrorFetchFallbackTimeout)
			fbRejected, fbUpdated, fbErr := syncEssentialMirrorRefsFallback(fbCtx, mirrorPath, peerGitURL, stagePrefix, ns, selfNodeID, baseEnv)
			fbCancel()
			if fbErr == nil && fbUpdated {
				log.Printf("[projects] degraded fallback synced essential refs (heads/tags/upstream) for %s after full peer fetch timeout", mirrorPath)
			}
			return false, fbRejected, fbUpdated, errors.New(msg)
		}
		return false, 0, false, errors.New(msg)
	}

	rejected, updated, recErr := reconcileStagedMirrorRefs(ctx, mirrorPath, stagePrefix, ns, selfNodeID, baseEnv)
	if recErr != nil {
		return false, rejected, false, recErr
	}
	return false, rejected, updated, nil
}

// checkAndAlertGitCrashLocks inspects a repository (and its linked worktrees)
// for residual Git crash lock files. Live-held or fresh locks are never touched;
// verified stale crash locks trigger a diagnostic warning, SSE alert, and
// controlled cleanup so sync and task dispatch can recover safely.
func (h *Hub) checkAndAlertGitCrashLocks(ctx context.Context, repoDir, projectID, stage string) *project.GitLockReport {
	if h == nil || strings.TrimSpace(repoDir) == "" {
		return nil
	}
	cleaned, report, err := project.CleanStaleGitCrashLocks(ctx, repoDir, project.GitLockCheckOptions{})
	if err != nil || report == nil {
		return report
	}
	if len(report.StaleCrashLocks) > 0 {
		summary := project.FormatGitLockSummary(report.StaleCrashLocks)
		h.LogDiag("warn", "git", fmt.Sprintf("Detected stale Git crash lock(s) in %s (%s): %s (cleaned=%d)", repoDir, stage, summary, len(cleaned)), map[string]string{
			"projectId": projectID,
			"repo":      repoDir,
			"stage":     stage,
			"detected":  strconv.Itoa(len(report.StaleCrashLocks)),
			"cleaned":   strconv.Itoa(len(cleaned)),
		})
		lockPaths := make([]string, 0, len(report.StaleCrashLocks))
		for _, l := range report.StaleCrashLocks {
			lockPaths = append(lockPaths, l.RelPath)
		}
		h.broadcast(Event{
			Type: "project_git_lock_alert",
			Payload: map[string]any{
				"projectId":    projectID,
				"repoRoot":     report.RepoRoot,
				"stage":        stage,
				"staleLocks":   lockPaths,
				"cleanedCount": len(cleaned),
				"activeLocks":  len(report.ActiveLocks),
				"detectedAt":   h.now().UTC().Format(time.RFC3339),
			},
		})
	}
	return report
}

func buildPeerMirrorPushBackoffKey(peerID, baseURL, projectID, sourceNodeID string) string {
	pid := strings.TrimSpace(peerID)
	if pid == "" {
		if u, err := url.Parse(strings.TrimSpace(baseURL)); err == nil {
			host := strings.ToLower(strings.TrimSpace(u.Hostname()))
			if host != "" && host != "127.0.0.1" && host != "localhost" && host != "::1" {
				pid = u.Host
			}
		}
	}
	if pid != "" {
		return "peer:" + pid + ":" + projectID + ":" + sourceNodeID
	}
	return "peer:" + projectID + ":" + sourceNodeID
}

func (h *Hub) PushProjectMirrorToPeer(ctx context.Context, peerBaseURL, peerToken, projectID, refNamespace, sourceNodeID string) error {
	return h.PushProjectMirrorToPeerID(ctx, "", peerBaseURL, peerToken, projectID, refNamespace, sourceNodeID)
}

func (h *Hub) PushProjectMirrorToPeerID(ctx context.Context, peerID, peerBaseURL, peerToken, projectID, refNamespace, sourceNodeID string) error {
	if h == nil || h.mirrors == nil {
		return errors.New("mirror manager unavailable")
	}
	if err := project.ValidateProjectID(projectID); err != nil {
		return err
	}
	if err := project.ValidateNodeID(sourceNodeID); err != nil {
		return err
	}
	ns, err := project.NormalizeRefNamespace(refNamespace)
	if err != nil {
		return err
	}
	base := strings.TrimRight(strings.TrimSpace(peerBaseURL), "/")
	if base == "" {
		return errors.New("peer base URL is required")
	}
	if err := project.ValidateRemoteURL(base); err != nil {
		return err
	}
	if parsedBase, perr := url.Parse(base); perr != nil || (parsedBase.Scheme != "http" && parsedBase.Scheme != "https") || parsedBase.Host == "" || parsedBase.User != nil || parsedBase.RawQuery != "" || parsedBase.Fragment != "" {
		return &project.Error{Code: project.ErrCodeInvalidRemoteURL, Message: "peerBaseURL must be an http:// or https:// URL without credentials, query, or fragment"}
	}
	tok := strings.TrimSpace(peerToken)
	if strings.ContainsAny(tok, "\r\n\x00") {
		return errors.New("peer token contains invalid control characters")
	}
	if !h.mirrors.MirrorExists(projectID) {
		return nil
	}
	mirrorPath, err := h.mirrors.MirrorPath(projectID)
	if err != nil {
		return err
	}
	sourcePrefix := ns + "/" + sourceNodeID
	peerKey := buildPeerMirrorPushBackoffKey(peerID, base, projectID, sourceNodeID)
	sourceDigest, _ := h.mirrors.MirrorPrefixRefsDigest(ctx, projectID, sourcePrefix)
	if sourceDigest == "" {
		sourceDigest, _ = h.mirrorRefsDigestCached(projectID, ns)
	}
	now := time.Now()
	if h.shouldSuppressPush413(peerKey, sourceDigest, now) {
		return fmt.Errorf("push mirror %q to peer suppressed after HTTP 413 (digest=%s)", projectID, shortDigestForLog(sourceDigest))
	}
	baseEnv := filterMirrorGitEnv(os.Environ())
	baseEnv = append(baseEnv, "GIT_TERMINAL_PROMPT=0")
	if tok != "" {
		baseEnv = append(baseEnv, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.extraHeader", "GIT_CONFIG_VALUE_0=Authorization: Bearer "+tok)
	}
	peerGitURL := base + "/api/git/" + projectID + ".git"
	runPush := func(pushCtx context.Context, prune bool, refspecs ...string) error {
		args := []string{"-c", "core.quotepath=false", "-c", "core.hooksPath=" + os.DevNull, "-c", "core.fsmonitor=false", "-c", "protocol.ext.allow=never", "-C", mirrorPath, "push"}
		if prune {
			args = append(args, "--prune")
		}
		args = append(args, "--no-tags", peerGitURL)
		args = append(args, refspecs...)
		cmd := exec.CommandContext(pushCtx, "git", args...)
		procutil.HideWindowNoConsole(cmd)
		project.ConfigureGitProcessGroup(cmd)
		cmd.Env = baseEnv
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			msg := strings.TrimSpace(stderr.String())
			if tok != "" && len(tok) >= 4 {
				msg = strings.ReplaceAll(msg, tok, "[REDACTED]")
			}
			if msg == "" {
				msg = err.Error()
			}
			return fmt.Errorf("push mirror %q to peer: %s", projectID, msg)
		}
		return nil
	}
	fullRefspec := fmt.Sprintf("+%s/*:%s/*", sourcePrefix, sourcePrefix)
	if pushErr := runPush(ctx, true, fullRefspec); pushErr != nil {
		if isPayloadTooLargeError(pushErr) {
			h.recordPush413Failure(peerKey, projectID, sourceDigest, now, pushErr)
			// Degraded recovery: if the source node namespace includes wip/ or tasks/
			// refs (which may contain bloated snapshots), push essential heads/tags
			// once without --prune so branch sync is not wedged by an oversized WIP ref.
			if mirrorHasNonEssentialNodeRefs(ctx, mirrorPath, baseEnv, sourcePrefix) {
				fbCtx, fbCancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
				headsRefspec := fmt.Sprintf("+%s/heads/*:%s/heads/*", sourcePrefix, sourcePrefix)
				tagsRefspec := fmt.Sprintf("+%s/tags/*:%s/tags/*", sourcePrefix, sourcePrefix)
				if fbErr := runPush(fbCtx, false, headsRefspec, tagsRefspec); fbErr == nil {
					log.Printf("[projects] degraded fallback pushed essential heads/tags for %q (%s) after HTTP 413 on full mirror push", projectID, sourceNodeID)
				}
				fbCancel()
			}
		}
		return pushErr
	}
	h.clearPush413Backoff(peerKey)
	return nil
}

func mirrorHasNonEssentialNodeRefs(ctx context.Context, mirrorPath string, env []string, sourcePrefix string) bool {
	out, _, err := runMirrorGitCmd(ctx, mirrorPath, env, "", "for-each-ref", "--count=1", "--format=%(refname)", sourcePrefix+"/wip", sourcePrefix+"/tasks")
	return err == nil && strings.TrimSpace(out) != ""
}

func filterMirrorGitEnv(base []string) []string {
	out := make([]string, 0, len(base))
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		switch {
		case k == "GIT_DIR", k == "GIT_WORK_TREE", k == "GIT_INDEX_FILE", k == "GIT_OBJECT_DIRECTORY", k == "GIT_ALTERNATE_OBJECT_DIRECTORIES", k == "GIT_TERMINAL_PROMPT", k == "GIT_CONFIG_COUNT", k == "GIT_CONFIG_PARAMETERS", k == "GIT_EXTERNAL_DIFF", k == "GIT_CURL_VERBOSE", k == "GIT_TRACE_CURL", k == "GIT_TRACE_CURL_NO_DATA", strings.HasPrefix(k, "GIT_CONFIG_KEY_"), strings.HasPrefix(k, "GIT_CONFIG_VALUE_"):
			continue
		}
		out = append(out, kv)
	}
	return out
}
