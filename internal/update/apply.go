package update

import (
	"bot-hub/internal/fetchutil"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	StateDownloading = "downloading"
	StateVerifying   = "verifying"
	StateWaitingIdle = "waiting_idle"
	StateDraining    = "draining"
	StateRestarting  = "restarting"

	ErrCodeSelfUpdateUnsupported = "self_update_unsupported"
	ErrCodeNotWritable           = "not_writable"
	ErrCodeAssetNotFound         = "asset_not_found"
	ErrCodeChecksumMismatch      = "checksum_mismatch"
	ErrCodeVerifyFailed          = "verify_failed"
	ErrCodeDrainTimeout          = "drain_timeout"
	ErrCodeApplyFailed           = "apply_failed"
	ErrCodeBusy                  = "update_in_progress"
	ErrCodeLocalUpdateForbidden  = "local_update_forbidden"
	ErrCodeInvalidLocalArtifact  = "invalid_local_artifact"

	restartNotifyGrace = 150 * time.Millisecond
)

// DrainStatus describes in-flight work the hub is waiting on before restarting.
type DrainStatus struct {
	ActiveTurns   int    `json:"activeTurns"`
	QueuedTurns   int    `json:"queuedTurns"`
	ActiveTasks   int    `json:"activeTasks"`
	PendingInputs int    `json:"pendingInputs"`
	StartedAt     string `json:"startedAt,omitempty"`
	IdleSeconds   int    `json:"idleSeconds,omitempty"`
}

// Total returns active turns + queued turns + active tasks.
func (d DrainStatus) Total() int {
	return d.ActiveTurns + d.QueuedTurns + d.ActiveTasks
}

// DrainHooks connects Manager's L1 self-update flow to the Hub's graceful drain gate.
type DrainHooks struct {
	BeginDrain  func(reason string) DrainStatus
	EndDrain    func()
	WaitDrained func(ctx context.Context, onChange func(DrainStatus)) error
	WaitIdle    func(ctx context.Context, quiet time.Duration, onChange func(DrainStatus)) error
}

// ApplyOptions configures Manager.StartApply / Manager.ApplySync.
type ApplyOptions struct {
	Version         string
	Channel         string
	Proxy           string
	LocalPath       string
	IdleSeconds     int
	IdleWait        time.Duration
	DrainTimeoutSec int
	Force           bool
	NoRestart       bool
}

func (o ApplyOptions) effectiveIdleWait() (time.Duration, int) {
	if o.IdleWait > 0 {
		sec := o.IdleSeconds
		if sec <= 0 {
			sec = int((o.IdleWait + time.Second - 1) / time.Second)
			if sec < 1 {
				sec = 1
			}
		}
		return o.IdleWait, sec
	}
	if o.IdleSeconds > 0 {
		return time.Duration(o.IdleSeconds) * time.Second, o.IdleSeconds
	}
	return 0, 0
}

// IsApplyingState reports whether state is an active self-update lifecycle stage.
func IsApplyingState(state string) bool {
	switch state {
	case StateDownloading, StateVerifying, StateWaitingIdle, StateDraining, StateRestarting:
		return true
	default:
		return false
	}
}

// lockForApply acquires m.mu after superseding any armed waiting_idle update.
// If another applying stage is active, it unlocks m.mu and returns (snap, true).
// When busy is false, m.mu remains locked for the caller.
func (m *Manager) lockForApply() (Status, bool) {
	for {
		m.mu.Lock()
		if m.state == StateWaitingIdle && m.applyCancel != nil {
			prevCancel := m.applyCancel
			prevDone := m.applyDone
			m.mu.Unlock()
			prevCancel()
			if prevDone != nil {
				select {
				case <-prevDone:
				case <-time.After(3 * time.Second):
					// Previous waiting_idle goroutine did not exit promptly; report busy rather than overlapping.
					return m.Status(), true
				}
			}
			continue
		}
		if IsApplyingState(m.state) {
			snap := m.snapshotLocked()
			m.mu.Unlock()
			return snap, true
		}
		return Status{}, false
	}
}

// StartApply validates the installation target and starts an asynchronous L1
// self-update (download/local-stage -> verify -> optional idle wait -> graceful
// drain -> atomic swap -> restart).
// When the current version is already up to date (and !opts.Force and no
// opts.LocalPath), it returns the current Status with no error.
func (m *Manager) StartApply(ctx context.Context, opts ApplyOptions) (Status, error) {
	if ch := strings.ToLower(strings.TrimSpace(opts.Channel)); ch != "" && ch != ChannelStable && ch != ChannelPrerelease {
		return m.Status(), fmt.Errorf("invalid update channel %q (expected stable or prerelease)", opts.Channel)
	}
	if _, err := ValidateProxyURL(opts.Proxy); err != nil {
		return m.Status(), err
	}
	if opts.IdleSeconds < 0 || opts.IdleWait < 0 {
		return m.Status(), errors.New("idle wait duration must be >= 0")
	}

	target := DetectInstallTarget(m.installTargetPath)
	localPath := strings.TrimSpace(opts.LocalPath)

	m.mu.Lock()
	m.installTarget = target
	if IsApplyingState(m.state) && m.state != StateWaitingIdle {
		snap := m.snapshotLocked()
		m.mu.Unlock()
		return snap, &CheckError{Code: ErrCodeBusy, Message: "an update is already in progress"}
	}
	if !target.Supported {
		code := ErrCodeSelfUpdateUnsupported
		msg := fmt.Sprintf("in-place self-update is not supported for this installation (%s)", target.Reason)
		if target.Reason == ReasonNotWritable {
			code = ErrCodeNotWritable
			msg = fmt.Sprintf("installation path %s is not writable", target.Path)
		}
		snap := m.snapshotLocked()
		m.mu.Unlock()
		return snap, &CheckError{Code: code, Message: msg}
	}

	// Local artifact mode: stage and verify synchronously before arming so callers
	// (including Pebble bots) get immediate validation errors without disturbing
	// any existing waiting_idle update.
	if localPath != "" {
		skipCodesign := m.skipCodesignVerify
		policy := m.codesignPolicy
		m.mu.Unlock()

		stageDir, stagedPath, targetVer, err := stageAndVerifyLocalArtifact(ctx, localPath, target, skipCodesign, policy)
		if err != nil {
			return m.Status(), err
		}

		// Supersede any previously armed waiting_idle update cleanly.
		if busySnap, busy := m.lockForApply(); busy {
			cleanupStagedArtifact(stageDir, stagedPath)
			return busySnap, &CheckError{Code: ErrCodeBusy, Message: "an update is already in progress"}
		}

		idleWait, idleSec := opts.effectiveIdleWait()
		applyCtx, applyCancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		startedAt := time.Now().UTC().Format(time.RFC3339)

		m.applyID++
		id := m.applyID
		m.targetVer = targetVer
		m.localSource = true
		m.progress = 100
		m.errMsg = ""
		m.errCode = ""
		m.applyCancel = applyCancel
		m.applyDone = done
		m.applyErr = nil

		alreadyDraining := false
		if !opts.NoRestart && idleWait > 0 && m.drainHooks != nil && m.drainHooks.WaitIdle != nil {
			m.state = StateWaitingIdle
			m.drain = &DrainStatus{
				StartedAt:   startedAt,
				IdleSeconds: idleSec,
			}
		} else if !opts.NoRestart && m.drainHooks != nil && m.drainHooks.BeginDrain != nil {
			m.state = StateDraining
			m.drain = &DrainStatus{StartedAt: startedAt}
			alreadyDraining = true
		} else {
			m.state = StateVerifying
			m.drain = nil
		}
		snap := m.snapshotLocked()
		m.mu.Unlock()

		if alreadyDraining {
			initDrain := m.drainHooks.BeginDrain("update")
			initDrain.StartedAt = startedAt
			m.mu.Lock()
			if m.applyID == id && m.state == StateDraining {
				d := initDrain
				m.drain = &d
				snap = m.snapshotLocked()
			}
			m.mu.Unlock()
		}

		m.emit(snap)
		go m.runStagedApply(applyCtx, id, done, target, targetVer, stagedPath, stageDir, opts, alreadyDraining, startedAt)
		return snap, nil
	}

	proxy := m.cfg.Proxy
	if s := strings.TrimSpace(opts.Proxy); s != "" {
		proxy = s
	}
	wantCh := m.cfg.Channel
	if s := strings.ToLower(strings.TrimSpace(opts.Channel)); s != "" {
		wantCh = s
	}
	explicitVer := strings.TrimSpace(opts.Version)
	var targetVer, targetTag string
	needCheck := false
	if explicitVer != "" {
		v, ok := ParseVersion(explicitVer)
		if !ok {
			snap := m.snapshotLocked()
			m.mu.Unlock()
			return snap, &CheckError{Code: ErrCodeInvalidResponse, Message: fmt.Sprintf("invalid target version %q", explicitVer)}
		}
		if !opts.Force && !IsNewer(v.Normalized, m.currentVersion) {
			snap := m.snapshotLocked()
			m.mu.Unlock()
			return snap, &CheckError{
				Code:    ErrCodeVerifyFailed,
				Message: fmt.Sprintf("target version %s is not newer than current version %s (use force to downgrade or reinstall)", v.Normalized, m.currentVersion),
			}
		}
		targetVer = v.Normalized
		if strings.HasPrefix(explicitVer, "v") || strings.HasPrefix(explicitVer, "V") {
			targetTag = explicitVer
		} else {
			targetTag = "v" + v.Normalized
		}
	} else {
		cacheChannelMatches := (m.latestCh == wantCh) || (m.latestCh == "" && wantCh == m.cfg.Channel)
		cacheAllowedForChannel := m.latest != nil && cacheChannelMatches && !(wantCh == ChannelStable && m.latest.Prerelease)
		if cacheAllowedForChannel && (opts.Force || IsNewer(m.latest.Version, m.currentVersion)) {
			targetVer = m.latest.Version
			targetTag = m.latest.Tag
			if targetTag == "" {
				targetTag = "v" + targetVer
			}
		} else {
			needCheck = true
		}
	}
	m.mu.Unlock()

	if needCheck {
		cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		st := m.CheckNow(cctx, wantCh, opts.Proxy)
		cancel()
		if st.State == StateError {
			return st, &CheckError{Code: st.ErrorCode, Message: st.Error}
		}
		if st.Latest == nil || (!opts.Force && !st.HasUpdate) {
			return st, nil
		}
		if wantCh == ChannelStable && st.Latest.Prerelease {
			return st, &CheckError{Code: ErrCodeInvalidResponse, Message: fmt.Sprintf("prerelease %q is not allowed on stable channel", st.Latest.Tag)}
		}
		targetVer = st.Latest.Version
		targetTag = st.Latest.Tag
		if targetTag == "" {
			targetTag = "v" + targetVer
		}
	}

	// Supersede any previously armed waiting_idle update before starting a new download.
	if busySnap, busy := m.lockForApply(); busy {
		return busySnap, &CheckError{Code: ErrCodeBusy, Message: "an update is already in progress"}
	}
	applyCtx, applyCancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	m.applyID++
	id := m.applyID
	m.state = StateDownloading
	m.targetVer = targetVer
	m.localSource = false
	m.progress = 0
	m.drain = nil
	m.errMsg = ""
	m.errCode = ""
	m.applyCancel = applyCancel
	m.applyDone = done
	m.applyErr = nil
	snap := m.snapshotLocked()
	m.mu.Unlock()

	m.emit(snap)
	go m.runApply(applyCtx, id, done, target, targetVer, targetTag, proxy, opts)
	return snap, nil
}

// ApplySync starts an update and blocks until completion, cancellation, or error.
func (m *Manager) ApplySync(ctx context.Context, opts ApplyOptions) (Status, error) {
	st, err := m.StartApply(ctx, opts)
	if err != nil {
		return st, err
	}
	if !IsApplyingState(st.State) {
		return st, nil
	}

	m.mu.Lock()
	id := m.applyID
	done := m.applyDone
	m.mu.Unlock()
	if done == nil {
		return m.Status(), nil
	}

	select {
	case <-done:
	case <-ctx.Done():
		m.mu.Lock()
		stillMine := m.applyID == id
		m.mu.Unlock()
		if stillMine {
			_, _ = m.CancelApply()
		}
		return m.Status(), ctx.Err()
	}

	m.mu.Lock()
	finalSt := m.snapshotLocked()
	applyErr := m.applyErr
	m.mu.Unlock()
	return finalSt, applyErr
}

// CancelApply cancels an in-progress download, verification, or drain phase and
// restores normal hub operation without interrupting any running work.
func (m *Manager) CancelApply() (Status, error) {
	m.mu.Lock()
	if m.state == StateRestarting {
		snap := m.snapshotLocked()
		m.mu.Unlock()
		return snap, &CheckError{Code: ErrCodeBusy, Message: "update restart is already underway and cannot be cancelled"}
	}
	cancel := m.applyCancel
	done := m.applyDone
	if cancel == nil {
		snap := m.snapshotLocked()
		m.mu.Unlock()
		return snap, nil
	}
	m.mu.Unlock()

	cancel()
	if done != nil {
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
	}
	return m.Status(), nil
}

func (m *Manager) restoreIdleStateLocked() {
	m.targetVer = ""
	m.localSource = false
	m.progress = 0
	m.drain = nil
	m.errMsg = ""
	m.errCode = ""
	if m.latest != nil && IsNewer(m.latest.Version, m.currentVersion) {
		m.state = StateAvailable
	} else if m.checked != "" || m.latest != nil {
		m.state = StateUpToDate
	} else {
		m.state = StateIdle
	}
}

func (m *Manager) failApply(id uint64, err error, draining bool) {
	if draining && m.drainHooks != nil && m.drainHooks.EndDrain != nil {
		m.drainHooks.EndDrain()
	}
	code := ErrorCodeOf(err)
	if code == "" {
		if errors.Is(err, context.DeadlineExceeded) {
			code = ErrCodeDrainTimeout
		} else {
			code = ErrCodeApplyFailed
		}
	}
	m.mu.Lock()
	if m.applyID != id {
		m.mu.Unlock()
		return
	}
	m.state = StateError
	m.errMsg = err.Error()
	m.errCode = code
	m.targetVer = ""
	m.localSource = false
	m.progress = 0
	m.drain = nil
	m.applyCancel = nil
	m.applyErr = err
	snap := m.snapshotLocked()
	m.mu.Unlock()
	m.emit(snap)
}

func (m *Manager) cancelApplyCleanup(id uint64, draining bool) {
	if draining && m.drainHooks != nil && m.drainHooks.EndDrain != nil {
		m.drainHooks.EndDrain()
	}
	m.mu.Lock()
	if m.applyID != id {
		m.mu.Unlock()
		return
	}
	m.restoreIdleStateLocked()
	m.applyCancel = nil
	m.applyErr = context.Canceled
	snap := m.snapshotLocked()
	m.mu.Unlock()
	m.emit(snap)
}

func (m *Manager) runStagedApply(
	ctx context.Context,
	id uint64,
	done chan struct{},
	target InstallTarget,
	targetVer, stagedPath, stageDir string,
	opts ApplyOptions,
	alreadyDraining bool,
	startedAt string,
) {
	defer close(done)
	m.finishStagedApply(ctx, id, target, targetVer, stagedPath, stageDir, opts, alreadyDraining, startedAt)
}

func (m *Manager) runApply(
	ctx context.Context,
	id uint64,
	done chan struct{},
	target InstallTarget,
	targetVer, targetTag, proxy string,
	opts ApplyOptions,
) {
	defer close(done)

	client, cleanupClient, err := m.checker.downloadHTTPClient(proxy)
	if err != nil {
		m.failApply(id, err, false)
		return
	}
	defer cleanupClient()

	repo := m.checker.effectiveRepo()

	// 1. Download SHA256SUMS.txt and resolve matching asset.
	sumsRaw, err := m.checker.fetchReleaseAssetBytes(ctx, client, repo, targetTag, "SHA256SUMS.txt", maxSumsBytes)
	if err != nil {
		if ctx.Err() != nil {
			m.cancelApplyCleanup(id, false)
			return
		}
		m.failApply(id, err, false)
		return
	}
	sums := ParseSHA256Sums(string(sumsRaw))
	assetName, expectedSHA, ok := SelectAssetForTarget(sums, targetVer, target.Kind, runtime.GOOS, runtime.GOARCH)
	if !ok {
		m.failApply(id, &CheckError{
			Code:    ErrCodeAssetNotFound,
			Message: fmt.Sprintf("no release asset for %s (%s/%s) in %s", target.Kind, runtime.GOOS, runtime.GOARCH, targetTag),
		}, false)
		return
	}

	// 2. Stream-download release archive while computing SHA-256.
	tmpFile, err := os.CreateTemp("", "pebble-release-*")
	if err != nil {
		m.failApply(id, &CheckError{Code: ErrCodeApplyFailed, Message: err.Error(), Err: err}, false)
		return
	}
	tmpArchive := tmpFile.Name()
	_ = tmpFile.Close()
	defer os.Remove(tmpArchive)

	actualSHA, err := m.checker.downloadReleaseAssetToFile(ctx, client, repo, targetTag, assetName, tmpArchive, maxDownloadBytes, func(pct int) {
		m.mu.Lock()
		changed := m.applyID == id && m.state == StateDownloading && m.progress != pct
		if changed {
			m.progress = pct
		}
		snap := m.snapshotLocked()
		m.mu.Unlock()
		if changed {
			m.emit(snap)
		}
	})
	if err != nil {
		if ctx.Err() != nil {
			m.cancelApplyCleanup(id, false)
			return
		}
		m.failApply(id, err, false)
		return
	}

	// 3. Verify checksum, extract to staging location on target filesystem, and validate binary/signature.
	m.mu.Lock()
	if m.applyID != id {
		m.mu.Unlock()
		return
	}
	m.state = StateVerifying
	m.progress = 100
	skipCodesign := m.skipCodesignVerify
	policy := m.codesignPolicy
	verifySnap := m.snapshotLocked()
	m.mu.Unlock()
	m.emit(verifySnap)

	if err := fetchutil.VerifySHA256(actualSHA, expectedSHA); err != nil {
		m.failApply(id, &CheckError{
			Code:    ErrCodeChecksumMismatch,
			Message: fmt.Sprintf("SHA-256 mismatch for %s (expected %s, got %s)", assetName, expectedSHA, actualSHA),
		}, false)
		return
	}

	stageDir, stagedPath, err := stageAndVerifyReleaseArchive(ctx, tmpArchive, target, targetVer, skipCodesign, policy)
	if err != nil {
		if ctx.Err() != nil {
			m.cancelApplyCleanup(id, false)
			return
		}
		m.failApply(id, err, false)
		return
	}

	_ = os.Remove(tmpArchive)
	m.finishStagedApply(ctx, id, target, targetVer, stagedPath, stageDir, opts, false, "")
}

func (m *Manager) finishStagedApply(
	ctx context.Context,
	id uint64,
	target InstallTarget,
	targetVer, stagedPath, stageDir string,
	opts ApplyOptions,
	alreadyDraining bool,
	startedAt string,
) {
	cleanupStaged := func() {
		cleanupStagedArtifact(stageDir, stagedPath)
	}

	if ctx.Err() != nil {
		cleanupStaged()
		m.cancelApplyCleanup(id, alreadyDraining)
		return
	}

	if startedAt == "" {
		startedAt = time.Now().UTC().Format(time.RFC3339)
	}

	draining := alreadyDraining
	idleWait, idleSec := opts.effectiveIdleWait()

	// 4a. Optional idle-wait phase: allow normal traffic until the hub stays
	// continuously idle for idleWait, then atomically acquire the drain gate.
	if !draining && !opts.NoRestart && idleWait > 0 && m.drainHooks != nil && m.drainHooks.WaitIdle != nil {
		waitCtx := ctx
		var waitCancel context.CancelFunc
		if opts.DrainTimeoutSec > 0 {
			waitCtx, waitCancel = context.WithTimeout(ctx, time.Duration(opts.DrainTimeoutSec)*time.Second)
		}
		defer func() {
			if waitCancel != nil {
				waitCancel()
			}
		}()

		for {
			m.mu.Lock()
			if m.applyID != id {
				m.mu.Unlock()
				cleanupStaged()
				return
			}
			m.state = StateWaitingIdle
			if m.drain == nil {
				m.drain = &DrainStatus{
					StartedAt:   startedAt,
					IdleSeconds: idleSec,
				}
			} else {
				m.drain.StartedAt = startedAt
				m.drain.IdleSeconds = idleSec
			}
			waitSnap := m.snapshotLocked()
			m.mu.Unlock()
			m.emit(waitSnap)

			waitErr := m.drainHooks.WaitIdle(waitCtx, idleWait, func(cur DrainStatus) {
				cur.StartedAt = startedAt
				cur.IdleSeconds = idleSec
				m.mu.Lock()
				if m.applyID == id && m.state == StateWaitingIdle {
					c := cur
					m.drain = &c
				}
				snap := m.snapshotLocked()
				m.mu.Unlock()
				m.emit(snap)
			})
			if waitErr != nil {
				cleanupStaged()
				if ctx.Err() != nil {
					m.cancelApplyCleanup(id, false)
					return
				}
				if errors.Is(waitErr, context.DeadlineExceeded) {
					m.failApply(id, &CheckError{
						Code:    ErrCodeDrainTimeout,
						Message: "timed out waiting for hub to become idle; update cancelled without interrupting running work",
						Err:     waitErr,
					}, false)
					return
				}
				m.failApply(id, waitErr, false)
				return
			}

			if m.drainHooks.BeginDrain != nil {
				act := m.drainHooks.BeginDrain("update")
				if act.Total() > 0 || act.PendingInputs > 0 {
					// Activity arrived right at the boundary; release gate and keep waiting.
					if m.drainHooks.EndDrain != nil {
						m.drainHooks.EndDrain()
					}
					continue
				}
				draining = true
				act.StartedAt = startedAt
				m.mu.Lock()
				if m.applyID != id {
					m.mu.Unlock()
					if m.drainHooks.EndDrain != nil {
						m.drainHooks.EndDrain()
					}
					cleanupStaged()
					return
				}
				m.state = StateDraining
				m.drain = &act
				drainSnap := m.snapshotLocked()
				m.mu.Unlock()
				m.emit(drainSnap)
			}
			break
		}
	}

	// 4b. L1 graceful drain: wait for all in-flight turns & tasks to finish without interrupting them.
	if !opts.NoRestart && m.drainHooks != nil && m.drainHooks.BeginDrain != nil {
		if !draining {
			initDrain := m.drainHooks.BeginDrain("update")
			initDrain.StartedAt = startedAt
			draining = true

			m.mu.Lock()
			if m.applyID != id {
				m.mu.Unlock()
				if m.drainHooks.EndDrain != nil {
					m.drainHooks.EndDrain()
				}
				cleanupStaged()
				return
			}
			m.state = StateDraining
			m.drain = &initDrain
			drainSnap := m.snapshotLocked()
			m.mu.Unlock()
			m.emit(drainSnap)
		}

		if m.drainHooks.WaitDrained != nil {
			drainCtx := ctx
			var drainCancel context.CancelFunc
			if opts.DrainTimeoutSec > 0 {
				drainCtx, drainCancel = context.WithTimeout(ctx, time.Duration(opts.DrainTimeoutSec)*time.Second)
			}
			waitErr := m.drainHooks.WaitDrained(drainCtx, func(cur DrainStatus) {
				cur.StartedAt = startedAt
				m.mu.Lock()
				if m.applyID == id && m.state == StateDraining {
					c := cur
					m.drain = &c
				}
				snap := m.snapshotLocked()
				m.mu.Unlock()
				m.emit(snap)
			})
			if drainCancel != nil {
				drainCancel()
			}
			if waitErr != nil {
				cleanupStaged()
				if ctx.Err() != nil {
					m.cancelApplyCleanup(id, draining)
					return
				}
				if errors.Is(waitErr, context.DeadlineExceeded) {
					m.failApply(id, &CheckError{
						Code:    ErrCodeDrainTimeout,
						Message: "timed out waiting for active tasks to finish; update cancelled without interrupting running work",
						Err:     waitErr,
					}, draining)
					return
				}
				m.failApply(id, waitErr, draining)
				return
			}
		}
	}

	// Final cancellation check before entering point-of-no-return swap + restart.
	if ctx.Err() != nil {
		cleanupStaged()
		m.cancelApplyCleanup(id, draining)
		return
	}

	// Refuse to enter StateRestarting or swap when restart is required but no restart hook is wired.
	if !opts.NoRestart && m.onRestart == nil {
		cleanupStaged()
		m.failApply(id, &CheckError{
			Code:    ErrCodeApplyFailed,
			Message: "restart handler is not configured for this process",
		}, draining)
		return
	}

	// 5. Point of no return: mark restarting and swap into place.
	m.mu.Lock()
	if m.applyID != id {
		m.mu.Unlock()
		if draining && m.drainHooks != nil && m.drainHooks.EndDrain != nil {
			m.drainHooks.EndDrain()
		}
		cleanupStaged()
		return
	}
	m.state = StateRestarting
	m.drain = nil
	m.applyCancel = nil
	restartSnap := m.snapshotLocked()
	m.mu.Unlock()
	m.emit(restartSnap)

	if opts.NoRestart {
		switch target.Kind {
		case InstallKindBinary:
			backupPath, err := swapBinaryAtomic(stagedPath, target.Path)
			if err != nil {
				cleanupStaged()
				m.failApply(id, err, draining)
				return
			}
			if backupPath != "" {
				_ = os.Remove(backupPath)
			}
		case InstallKindMacOSApp:
			if err := ApplyAppSwapHelper(AppSwapHelperOptions{
				TargetApp: target.Path,
				StagedApp: stagedPath,
				StageDir:  stageDir,
				Relaunch:  false,
			}); err != nil {
				cleanupStaged()
				m.failApply(id, &CheckError{Code: ErrCodeApplyFailed, Message: err.Error(), Err: err}, draining)
				return
			}
		}

		m.checker.SetCurrentVersion(targetVer)
		m.mu.Lock()
		m.currentVersion = targetVer
		m.restoreIdleStateLocked()
		m.state = StateUpToDate
		doneSnap := m.snapshotLocked()
		m.mu.Unlock()
		m.emit(doneSnap)
		return
	}

	var req RestartRequest
	switch target.Kind {
	case InstallKindBinary:
		backupPath, err := swapBinaryAtomic(stagedPath, target.Path)
		if err != nil {
			cleanupStaged()
			m.failApply(id, err, draining)
			return
		}
		targetPath := target.Path
		req = RestartRequest{
			Kind:       InstallKindBinary,
			TargetPath: targetPath,
			BackupPath: backupPath,
			NewVersion: targetVer,
			Exec: func() error {
				execErr := replaceCurrentProcess(targetPath, os.Args, os.Environ())
				if execErr != nil && backupPath != "" {
					_ = os.Rename(backupPath, targetPath)
				}
				return execErr
			},
		}
	case InstallKindMacOSApp:
		logDir := ""
		if m.statePath != "" {
			logDir = filepath.Dir(m.statePath)
		}
		targetPath := target.Path
		staged := stagedPath
		sDir := stageDir
		req = RestartRequest{
			Kind:       InstallKindMacOSApp,
			TargetPath: targetPath,
			StagedPath: staged,
			StageDir:   sDir,
			NewVersion: targetVer,
			Exec: func() error {
				waitPIDs := []int{os.Getpid()}
				if ppid := os.Getppid(); ppid > 1 && isPIDInsideBundle(ppid, targetPath) {
					waitPIDs = append(waitPIDs, ppid)
				}
				return spawnDetachedAppSwapHelper(staged, targetPath, sDir, logDir, waitPIDs)
			},
		}
	}

	if m.restartGrace > 0 {
		time.Sleep(m.restartGrace)
	}
	m.onRestart(req)
}
