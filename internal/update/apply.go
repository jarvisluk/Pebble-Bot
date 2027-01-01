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
	"sync/atomic"
	"time"
)

// ApplyStats captures lock-free runtime metrics for update apply operations.
type ApplyStats struct {
	StartCalls       int64
	StartSuccess     int64
	StartErrors      int64
	ApplySuccess     int64
	ApplyErrors      int64
	ApplyCancelled   int64
	RestartNowCalls  int64
	RestartNowErrors int64
	TotalDurationNs  int64
	LastDurationNs   int64
}

var (
	applyStartCalls       atomic.Int64
	applyStartSuccess     atomic.Int64
	applyStartErrors      atomic.Int64
	applySuccess          atomic.Int64
	applyErrors           atomic.Int64
	applyCancelled        atomic.Int64
	applyRestartNowCalls  atomic.Int64
	applyRestartNowErrors atomic.Int64
	applyTotalDurationNs  atomic.Int64
	applyLastDurationNs   atomic.Int64
)

func GetApplyStats() ApplyStats {
	return ApplyStats{
		StartCalls:       applyStartCalls.Load(),
		StartSuccess:     applyStartSuccess.Load(),
		StartErrors:      applyStartErrors.Load(),
		ApplySuccess:     applySuccess.Load(),
		ApplyErrors:      applyErrors.Load(),
		ApplyCancelled:   applyCancelled.Load(),
		RestartNowCalls:  applyRestartNowCalls.Load(),
		RestartNowErrors: applyRestartNowErrors.Load(),
		TotalDurationNs:  applyTotalDurationNs.Load(),
		LastDurationNs:   applyLastDurationNs.Load(),
	}
}

func ResetApplyStats() {
	applyStartCalls.Store(0)
	applyStartSuccess.Store(0)
	applyStartErrors.Store(0)
	applySuccess.Store(0)
	applyErrors.Store(0)
	applyCancelled.Store(0)
	applyRestartNowCalls.Store(0)
	applyRestartNowErrors.Store(0)
	applyTotalDurationNs.Store(0)
	applyLastDurationNs.Store(0)
}

func recordApplyDuration(start time.Time) {
	d := time.Since(start).Nanoseconds()
	applyTotalDurationNs.Add(d)
	applyLastDurationNs.Store(d)
}

const StatePendingApproval, StateDownloading, StateVerifying, StateWaitingIdle, StateDraining, StateRestarting, ErrCodeSelfUpdateUnsupported, ErrCodeNotWritable, ErrCodeAssetNotFound, ErrCodeChecksumMismatch, ErrCodeVerifyFailed, ErrCodeDrainTimeout, ErrCodeApplyFailed = "pending_approval", "downloading", "verifying", "waiting_idle", "draining", "restarting", "self_update_unsupported", "not_writable", "asset_not_found", "checksum_mismatch", "verify_failed", "drain_timeout", "apply_failed"
const ErrCodeBusy, ErrCodeLocalUpdateForbidden, ErrCodeInvalidLocalArtifact, restartNotifyGrace = "update_in_progress", "local_update_forbidden", "invalid_local_artifact", 25 * time.Millisecond

const (
	ApplyModeGraceful  = "graceful"
	ApplyModeImmediate = "immediate"
)

func NormalizeApplyMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case ApplyModeGraceful:
		return ApplyModeGraceful
	case ApplyModeImmediate:
		return ApplyModeImmediate
	default:
		return ""
	}
}

type DrainStatus struct {
	ActiveTurns   int    `json:"activeTurns"`
	QueuedTurns   int    `json:"queuedTurns"`
	ActiveTasks   int    `json:"activeTasks"`
	PendingInputs int    `json:"pendingInputs"`
	StartedAt     string `json:"startedAt,omitempty"`
	IdleSeconds   int    `json:"idleSeconds,omitempty"`
}

func (d DrainStatus) Total() int { return d.ActiveTurns + d.QueuedTurns + d.ActiveTasks }

type DrainHooks struct {
	BeginDrain  func(reason string) DrainStatus
	EndDrain    func()
	WaitDrained func(ctx context.Context, onChange func(DrainStatus)) error
	WaitIdle    func(ctx context.Context, quiet time.Duration, onChange func(DrainStatus)) error
}
type ApplyOptions struct {
	Version, Channel, Proxy, LocalPath        string
	Mode                                      string
	ApprovalID, ApprovalBotID, ApprovalTaskID string
	HostID, HostName                          string
	IdleSeconds                               int
	IdleWait                                  time.Duration
	DrainTimeoutSec                           int
	Force, NoRestart                          bool
}

func (o ApplyOptions) effectiveIdleWait() (time.Duration, int) {
	if o.IdleWait > 0 {
		sec := o.IdleSeconds
		if sec <= 0 {
			sec = int((o.IdleWait + time.Second - 1) / time.Second)
			sec = max(sec, 1)
		}
		return o.IdleWait, sec
	}
	if o.IdleSeconds > 0 {
		return time.Duration(o.IdleSeconds) * time.Second, o.IdleSeconds
	}
	return 0, 0
}
func IsApplyingState(state string) bool {
	switch state {
	case StateDownloading, StateVerifying, StateWaitingIdle, StateDraining, StateRestarting:
		return true
	default:
		return false
	}
}
func (m *Manager) lockForApply() (Status, bool) {
	for {
		m.mu.Lock()
		if m.state == StateWaitingIdle && m.applyCancel != nil {
			prevCancel, prevDone := m.applyCancel, m.applyDone
			m.mu.Unlock()
			prevCancel()
			if prevDone != nil {
				select {
				case <-prevDone:
				case <-time.After(3 * time.Second):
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
func (m *Manager) StartApply(ctx context.Context, opts ApplyOptions) (st Status, err error) {
	startTime := time.Now()
	applyStartCalls.Add(1)
	defer func() {
		recordApplyDuration(startTime)
		if err != nil {
			applyStartErrors.Add(1)
		} else {
			applyStartSuccess.Add(1)
		}
	}()
	if ch := strings.ToLower(strings.TrimSpace(opts.Channel)); ch != "" && ch != ChannelStable && ch != ChannelPrerelease {
		return m.Status(), fmt.Errorf("invalid update channel %q (expected stable or prerelease)", opts.Channel)
	}
	if _, err := ValidateProxyURL(opts.Proxy); err != nil {
		return m.Status(), err
	}
	if opts.IdleSeconds < 0 || opts.IdleWait < 0 {
		return m.Status(), errors.New("idle wait duration must be >= 0")
	}
	target, localPath := DetectInstallTarget(m.installTargetPath), strings.TrimSpace(opts.LocalPath)
	m.mu.Lock()
	if m.installTarget = target; IsApplyingState(m.state) && m.state != StateWaitingIdle {
		snap := m.snapshotLocked()
		m.mu.Unlock()
		return snap, &CheckError{Code: ErrCodeBusy, Message: "an update is already in progress"}
	}
	if !target.Supported {
		code, msg := ErrCodeSelfUpdateUnsupported, fmt.Sprintf("in-place self-update is not supported for this installation (%s)", target.Reason)
		if target.Reason == ReasonNotWritable {
			code, msg = ErrCodeNotWritable, fmt.Sprintf("installation path %s is not writable", target.Path)
		}
		snap := m.snapshotLocked()
		m.mu.Unlock()
		return snap, &CheckError{Code: code, Message: msg}
	}
	if localPath != "" {
		skipCodesign, policy := m.skipCodesignVerify, m.codesignPolicy
		m.mu.Unlock()
		stageDir, stagedPath, targetVer, err := stageAndVerifyLocalArtifact(ctx, localPath, target, skipCodesign, policy)
		if err != nil {
			return m.Status(), err
		}
		if busySnap, busy := m.lockForApply(); busy {
			cleanupStagedArtifact(stageDir, stagedPath)
			return busySnap, &CheckError{Code: ErrCodeBusy, Message: "an update is already in progress"}
		}
		idleWait, idleSec := opts.effectiveIdleWait()
		mode := NormalizeApplyMode(opts.Mode)
		applyCtx, applyCancel := context.WithCancel(context.Background())
		done, startedAt := make(chan struct{}), time.Now().UTC().Format(time.RFC3339)
		m.applyID++
		id := m.applyID
		m.targetVer, m.sourcePeer, m.localSource, m.progress, m.errMsg, m.errCode, m.applyCancel = targetVer, "", true, 100, "", "", applyCancel
		m.approvalID, m.approvalBotID, m.approvalTaskID = strings.TrimSpace(opts.ApprovalID), strings.TrimSpace(opts.ApprovalBotID), strings.TrimSpace(opts.ApprovalTaskID)
		m.hostID, m.hostName, m.applyMode = strings.TrimSpace(opts.HostID), strings.TrimSpace(opts.HostName), mode
		m.forceRestartCh, m.forceRestarted = make(chan struct{}), mode == ApplyModeImmediate
		m.applyDone, m.applyErr = done, nil
		alreadyDraining := false
		if mode == ApplyModeImmediate {
			m.state, m.drain = StateVerifying, nil
		} else if mode == ApplyModeGraceful && !opts.NoRestart && m.drainHooks != nil && m.drainHooks.BeginDrain != nil {
			m.state, m.drain, alreadyDraining = StateDraining, &DrainStatus{StartedAt: startedAt}, true
		} else if !opts.NoRestart && idleWait > 0 && m.drainHooks != nil && m.drainHooks.WaitIdle != nil {
			m.state, m.drain = StateWaitingIdle, &DrainStatus{StartedAt: startedAt, IdleSeconds: idleSec}
		} else if !opts.NoRestart && m.drainHooks != nil && m.drainHooks.BeginDrain != nil {
			m.state, m.drain, alreadyDraining = StateDraining, &DrainStatus{StartedAt: startedAt}, true
		} else {
			m.state, m.drain = StateVerifying, nil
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
	zzSet((strings.TrimSpace(opts.Proxy)) != "", &proxy, strings.TrimSpace(opts.Proxy))
	wantCh := m.cfg.Channel
	zzSet((strings.ToLower(strings.TrimSpace(opts.Channel))) != "", &wantCh, strings.ToLower(strings.TrimSpace(opts.Channel)))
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
			return snap, &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("target version %s is not newer than current version %s (use force to downgrade or reinstall)", v.Normalized, m.currentVersion)}
		}
		if targetVer = v.Normalized; strings.HasPrefix(explicitVer, "v") || strings.HasPrefix(explicitVer, "V") {
			targetTag = explicitVer
		} else {
			targetTag = "v" + v.Normalized
		}
	} else {
		cacheChannelMatches := (m.latestCh == wantCh) || (m.latestCh == "" && wantCh == m.cfg.Channel)
		if cacheAllowedForChannel := m.latest != nil && cacheChannelMatches && !(wantCh == ChannelStable && m.latest.Prerelease); cacheAllowedForChannel && (opts.Force || IsNewer(m.latest.Version, m.currentVersion)) {
			if !opts.Force && m.latest.Yanked {
				snap := m.snapshotLocked()
				m.mu.Unlock()
				return snap, &CheckError{Code: ErrCodeYanked, Message: fmt.Sprintf("release %s has been yanked and cannot be installed", m.latest.Tag)}
			}
			if !opts.Force && IsDowngrade(m.latest.Build, m.currentBuild) {
				snap := m.snapshotLocked()
				m.mu.Unlock()
				return snap, &CheckError{Code: ErrCodeDowngradeBlocked, Message: fmt.Sprintf("target build %d is older than current build %d", m.latest.Build, m.currentBuild)}
			}
			targetVer, targetTag = m.latest.Version, m.latest.Tag
			zzIf(targetTag == "", func() { targetTag = "v" + targetVer })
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
		targetVer, targetTag = st.Latest.Version, st.Latest.Tag
		zzIf(targetTag == "", func() { targetTag = "v" + targetVer })
	}
	if busySnap, busy := m.lockForApply(); busy {
		return busySnap, &CheckError{Code: ErrCodeBusy, Message: "an update is already in progress"}
	}
	applyCtx, applyCancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	mode := NormalizeApplyMode(opts.Mode)
	m.applyID++
	id := m.applyID
	m.state, m.targetVer, m.sourcePeer, m.localSource, m.progress, m.drain, m.errMsg = StateDownloading, targetVer, "", false, 0, nil, ""
	m.approvalID, m.approvalBotID, m.approvalTaskID = strings.TrimSpace(opts.ApprovalID), strings.TrimSpace(opts.ApprovalBotID), strings.TrimSpace(opts.ApprovalTaskID)
	m.hostID, m.hostName, m.applyMode = strings.TrimSpace(opts.HostID), strings.TrimSpace(opts.HostName), mode
	m.forceRestartCh, m.forceRestarted = make(chan struct{}), mode == ApplyModeImmediate
	m.errCode, m.applyCancel, m.applyDone, m.applyErr = "", applyCancel, done, nil
	snap := m.snapshotLocked()
	m.mu.Unlock()
	m.emit(snap)
	go m.runApply(applyCtx, id, done, target, targetVer, targetTag, proxy, opts)
	return snap, nil
}
func (m *Manager) ApplySync(ctx context.Context, opts ApplyOptions) (Status, error) {
	st, err := m.StartApply(ctx, opts)
	if err != nil {
		return st, err
	}
	if !IsApplyingState(st.State) {
		return st, nil
	}
	m.mu.Lock()
	id, done := m.applyID, m.applyDone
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
		zzIf(stillMine, func() { _, _ = m.CancelApply() })
		return m.Status(), ctx.Err()
	}
	m.mu.Lock()
	finalSt, applyErr := m.snapshotLocked(), m.applyErr
	m.mu.Unlock()
	return finalSt, applyErr
}
func (m *Manager) RestartNow() (Status, error) {
	applyRestartNowCalls.Add(1)
	m.mu.Lock()
	if m.state == StateRestarting {
		snap := m.snapshotLocked()
		m.mu.Unlock()
		return snap, nil
	}
	if m.state != StateDraining && m.state != StateWaitingIdle && m.state != StateDownloading && m.state != StateVerifying {
		snap := m.snapshotLocked()
		m.mu.Unlock()
		applyRestartNowErrors.Add(1)
		return snap, &CheckError{Code: ErrCodeApplyFailed, Message: "no pending update is waiting to restart"}
	}
	m.applyMode = ApplyModeImmediate
	if !m.forceRestarted {
		m.forceRestarted = true
		if m.forceRestartCh != nil {
			close(m.forceRestartCh)
		}
	}
	snap := m.snapshotLocked()
	m.mu.Unlock()
	m.emit(snap)
	return snap, nil
}
func (m *Manager) isForceRestarted(id uint64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.applyID == id && m.forceRestarted
}
func (m *Manager) forceRestartChan(id uint64) <-chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.applyID != id {
		return nil
	}
	return m.forceRestartCh
}
func (m *Manager) CancelApply() (Status, error) {
	m.mu.Lock()
	if m.state == StateRestarting {
		snap := m.snapshotLocked()
		m.mu.Unlock()
		return snap, &CheckError{Code: ErrCodeBusy, Message: "update restart is already underway and cannot be cancelled"}
	}
	cancel, done := m.applyCancel, m.applyDone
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
	m.targetVer, m.sourcePeer, m.localSource, m.progress, m.drain, m.errMsg, m.errCode = "", "", false, 0, nil, "", ""
	m.approvalID, m.approvalBotID, m.approvalTaskID, m.hostID, m.hostName, m.applyMode = "", "", "", "", "", ""
	m.forceRestartCh, m.forceRestarted = nil, false
	if m.latest != nil && IsNewer(m.latest.Version, m.currentVersion) {
		m.state = StateAvailable
	} else if m.checked != "" || m.latest != nil {
		m.state = StateUpToDate
	} else {
		m.state = StateIdle
	}
}
func (m *Manager) failApply(id uint64, err error, draining bool) {
	applyErrors.Add(1)
	zzIf(draining && m.drainHooks != nil && m.drainHooks.EndDrain != nil, func() { m.drainHooks.EndDrain() })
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
	m.state, m.errMsg = StateError, err.Error()
	m.errCode, m.targetVer, m.sourcePeer, m.localSource, m.progress, m.drain, m.applyCancel, m.applyErr = code, "", "", false, 0, nil, nil, err
	m.approvalID, m.approvalBotID, m.approvalTaskID, m.hostID, m.hostName, m.applyMode = "", "", "", "", "", ""
	m.forceRestartCh, m.forceRestarted = nil, false
	snap := m.snapshotLocked()
	m.mu.Unlock()
	m.emit(snap)
}
func (m *Manager) cancelApplyCleanup(id uint64, draining bool) {
	applyCancelled.Add(1)
	zzIf(draining && m.drainHooks != nil && m.drainHooks.EndDrain != nil, func() { m.drainHooks.EndDrain() })
	m.mu.Lock()
	if m.applyID != id {
		m.mu.Unlock()
		return
	}
	m.restoreIdleStateLocked()
	m.applyCancel, m.applyErr = nil, context.Canceled
	snap := m.snapshotLocked()
	m.mu.Unlock()
	m.emit(snap)
}
func (m *Manager) silentAutoSkip(id uint64) {
	m.mu.Lock()
	if m.applyID != id {
		m.mu.Unlock()
		return
	}
	m.restoreIdleStateLocked()
	m.applyCancel, m.applyErr = nil, nil
	snap := m.snapshotLocked()
	m.mu.Unlock()
	m.emit(snap)
}
func (m *Manager) runStagedApply(ctx context.Context, id uint64, done chan struct{}, target InstallTarget, targetVer, stagedPath, stageDir string, opts ApplyOptions, alreadyDraining bool, startedAt string) {
	defer close(done)
	m.finishStagedApply(ctx, id, target, targetVer, stagedPath, stageDir, opts, alreadyDraining, startedAt)
}
func (m *Manager) runApply(ctx context.Context, id uint64, done chan struct{}, target InstallTarget, targetVer, targetTag, proxy string, opts ApplyOptions) {
	defer close(done)
	m.runApplyBody(ctx, id, target, targetVer, targetTag, proxy, opts, nil, false)
}
func (m *Manager) runApplyBody(ctx context.Context, id uint64, target InstallTarget, targetVer, targetTag, proxy string, opts ApplyOptions, beforeRestart func(context.Context) error, silentAssetNotFound bool) error {
	client, cleanupClient, err := m.checker.downloadHTTPClient(proxy)
	if err != nil {
		m.failApply(id, err, false)
		return err
	}
	defer cleanupClient()
	repo := m.checker.effectiveRepo()
	m.mu.Lock()
	var fallbackURLs []string
	if m.latest != nil && (m.latest.Version == targetVer || m.latest.Tag == targetTag) && len(m.latest.FallbackURLs) > 0 {
		fallbackURLs = append([]string(nil), m.latest.FallbackURLs...)
	}
	m.mu.Unlock()
	sumsRaw, err := m.checker.fetchReleaseAssetBytes(ctx, client, repo, targetTag, "SHA256SUMS.txt", maxSumsBytes, fallbackURLs...)
	if err != nil {
		if ctx.Err() != nil {
			m.cancelApplyCleanup(id, false)
			return ctx.Err()
		}
		if silentAssetNotFound && ErrorCodeOf(err) == ErrCodeAssetNotFound {
			m.silentAutoSkip(id)
			return err
		}
		m.failApply(id, err, false)
		return err
	}
	sums := ParseSHA256Sums(string(sumsRaw))
	assetName, expectedSHA, ok := SelectAssetForTarget(sums, targetVer, target.Kind, runtime.GOOS, runtime.GOARCH)
	if !ok {
		aerr := &CheckError{Code: ErrCodeAssetNotFound, Message: fmt.Sprintf("no release asset for %s (%s/%s) in %s", target.Kind, runtime.GOOS, runtime.GOARCH, targetTag)}
		if silentAssetNotFound {
			m.silentAutoSkip(id)
			return aerr
		}
		m.failApply(id, aerr, false)
		return aerr
	}
	onPct := func(pct int) {
		m.mu.Lock()
		changed := m.applyID == id && m.state == StateDownloading && m.progress != pct
		zzIf(changed, func() { m.progress = pct })
		snap := m.snapshotLocked()
		m.mu.Unlock()
		zzIf(changed, func() { m.emit(snap) })
	}
	if target.Kind == InstallKindBinary && strings.HasSuffix(strings.ToLower(assetName), ".tar.gz") {
		stagedPath, actualSHA, err := m.checker.downloadAndExtractBinaryTarGz(ctx, client, repo, targetTag, assetName, filepath.Dir(target.Path), maxDownloadBytes, onPct, fallbackURLs...)
		if err != nil {
			if ctx.Err() != nil {
				m.cancelApplyCleanup(id, false)
				return ctx.Err()
			}
			m.failApply(id, err, false)
			return err
		}
		m.mu.Lock()
		if m.applyID != id {
			m.mu.Unlock()
			_ = os.Remove(stagedPath)
			return context.Canceled
		}
		m.state, m.progress = StateVerifying, 100
		verifySnap := m.snapshotLocked()
		m.mu.Unlock()
		m.emit(verifySnap)
		if err := fetchutil.VerifySHA256(actualSHA, expectedSHA); err != nil {
			_ = os.Remove(stagedPath)
			cerr := &CheckError{Code: ErrCodeChecksumMismatch, Message: fmt.Sprintf("SHA-256 mismatch for %s (expected %s, got %s)", assetName, expectedSHA, actualSHA)}
			m.failApply(id, cerr, false)
			return cerr
		}
		if _, err := verifyPebbleBinary(ctx, stagedPath, targetVer); err != nil {
			_ = os.Remove(stagedPath)
			if ctx.Err() != nil {
				m.cancelApplyCleanup(id, false)
				return ctx.Err()
			}
			m.failApply(id, err, false)
			return err
		}
		return m.finishStagedApplyWithHook(ctx, id, target, targetVer, stagedPath, "", opts, false, "", beforeRestart)
	}
	tmpFile, err := os.CreateTemp("", "pebble-release-*")
	if err != nil {
		ferr := &CheckError{Code: ErrCodeApplyFailed, Message: err.Error(), Err: err}
		m.failApply(id, ferr, false)
		return ferr
	}
	tmpArchive := tmpFile.Name()
	_ = tmpFile.Close()
	defer os.Remove(tmpArchive)
	actualSHA, err := m.checker.downloadReleaseAssetToFile(ctx, client, repo, targetTag, assetName, tmpArchive, maxDownloadBytes, onPct, fallbackURLs...)
	if err != nil {
		if ctx.Err() != nil {
			m.cancelApplyCleanup(id, false)
			return ctx.Err()
		}
		m.failApply(id, err, false)
		return err
	}
	m.mu.Lock()
	if m.applyID != id {
		m.mu.Unlock()
		return context.Canceled
	}
	m.state, m.progress = StateVerifying, 100
	skipCodesign, policy, verifySnap := m.skipCodesignVerify, m.codesignPolicy, m.snapshotLocked()
	m.mu.Unlock()
	m.emit(verifySnap)
	if err := fetchutil.VerifySHA256(actualSHA, expectedSHA); err != nil {
		cerr := &CheckError{Code: ErrCodeChecksumMismatch, Message: fmt.Sprintf("SHA-256 mismatch for %s (expected %s, got %s)", assetName, expectedSHA, actualSHA)}
		m.failApply(id, cerr, false)
		return cerr
	}
	stageDir, stagedPath, err := stageAndVerifyReleaseArchive(ctx, tmpArchive, target, targetVer, skipCodesign, policy)
	if err != nil {
		if ctx.Err() != nil {
			m.cancelApplyCleanup(id, false)
			return ctx.Err()
		}
		m.failApply(id, err, false)
		return err
	}
	_ = os.Remove(tmpArchive)
	return m.finishStagedApplyWithHook(ctx, id, target, targetVer, stagedPath, stageDir, opts, false, "", beforeRestart)
}
func (m *Manager) finishStagedApply(ctx context.Context, id uint64, target InstallTarget, targetVer, stagedPath, stageDir string, opts ApplyOptions, alreadyDraining bool, startedAt string) {
	_ = m.finishStagedApplyWithHook(ctx, id, target, targetVer, stagedPath, stageDir, opts, alreadyDraining, startedAt, nil)
}
func (m *Manager) finishStagedApplyWithHook(ctx context.Context, id uint64, target InstallTarget, targetVer, stagedPath, stageDir string, opts ApplyOptions, alreadyDraining bool, startedAt string, beforeRestart func(context.Context) error) error {
	cleanupStaged := func() { cleanupStagedArtifact(stageDir, stagedPath) }
	if ctx.Err() != nil {
		cleanupStaged()
		m.cancelApplyCleanup(id, alreadyDraining)
		return ctx.Err()
	}
	zzIf(startedAt == "", func() { startedAt = time.Now().UTC().Format(time.RFC3339) })
	draining := alreadyDraining
	mode := NormalizeApplyMode(opts.Mode)
	skipWaitForImmediate := func() bool {
		return mode == ApplyModeImmediate || m.isForceRestarted(id)
	}
	withForceRestartCancel := func(parent context.Context) (context.Context, context.CancelFunc) {
		forceCh := m.forceRestartChan(id)
		if forceCh == nil {
			return parent, func() {}
		}
		cctx, cancel := context.WithCancel(parent)
		doneWatch := make(chan struct{})
		go func() {
			select {
			case <-forceCh:
				cancel()
			case <-doneWatch:
			case <-cctx.Done():
			}
		}()
		return cctx, func() {
			close(doneWatch)
			cancel()
		}
	}
	if idleWait, idleSec := opts.effectiveIdleWait(); !draining && !opts.NoRestart && mode != ApplyModeGraceful && !skipWaitForImmediate() && idleWait > 0 && m.drainHooks != nil && m.drainHooks.WaitIdle != nil {
		baseWaitCtx := ctx
		var timeoutCancel context.CancelFunc
		if opts.DrainTimeoutSec > 0 {
			baseWaitCtx, timeoutCancel = context.WithTimeout(ctx, time.Duration(opts.DrainTimeoutSec)*time.Second)
		}
		defer func() { zzIf(timeoutCancel != nil, func() { timeoutCancel() }) }()
		waitCtx, releaseForceWatch := withForceRestartCancel(baseWaitCtx)
		defer releaseForceWatch()
		for {
			if skipWaitForImmediate() {
				break
			}
			m.mu.Lock()
			if m.applyID != id {
				m.mu.Unlock()
				cleanupStaged()
				return context.Canceled
			}
			if m.state = StateWaitingIdle; m.drain == nil {
				m.drain = &DrainStatus{StartedAt: startedAt, IdleSeconds: idleSec}
			} else {
				m.drain.StartedAt, m.drain.IdleSeconds = startedAt, idleSec
			}
			waitSnap := m.snapshotLocked()
			m.mu.Unlock()
			m.emit(waitSnap)
			if waitErr := m.drainHooks.WaitIdle(waitCtx, idleWait, func(cur DrainStatus) {
				cur.StartedAt, cur.IdleSeconds = startedAt, idleSec
				m.mu.Lock()
				if m.applyID == id && m.state == StateWaitingIdle {
					c := cur
					m.drain = &c
				}
				snap := m.snapshotLocked()
				m.mu.Unlock()
				m.emit(snap)
			}); waitErr != nil {
				if skipWaitForImmediate() && ctx.Err() == nil {
					break
				}
				cleanupStaged()
				if ctx.Err() != nil {
					m.cancelApplyCleanup(id, false)
					return ctx.Err()
				}
				if errors.Is(waitErr, context.DeadlineExceeded) {
					derr := &CheckError{Code: ErrCodeDrainTimeout, Message: "timed out waiting for hub to become idle; update cancelled without interrupting running work", Err: waitErr}
					m.failApply(id, derr, false)
					return derr
				}
				m.failApply(id, waitErr, false)
				return waitErr
			}
			if m.drainHooks.BeginDrain != nil {
				act := m.drainHooks.BeginDrain("update")
				if act.Total() > 0 {
					zzIf(m.drainHooks.EndDrain != nil, func() { m.drainHooks.EndDrain() })
					continue
				}
				draining, act.StartedAt = true, startedAt
				m.mu.Lock()
				if m.applyID != id {
					m.mu.Unlock()
					zzIf(m.drainHooks.EndDrain != nil, func() { m.drainHooks.EndDrain() })
					cleanupStaged()
					return context.Canceled
				}
				m.state, m.drain = StateDraining, &act
				drainSnap := m.snapshotLocked()
				m.mu.Unlock()
				m.emit(drainSnap)
			}
			break
		}
	}
	if !opts.NoRestart && beforeRestart != nil && !skipWaitForImmediate() {
		if err := beforeRestart(ctx); err != nil {
			cleanupStaged()
			if ctx.Err() != nil {
				m.cancelApplyCleanup(id, draining)
				return ctx.Err()
			}
			m.failApply(id, err, draining)
			return err
		}
	}
	if !opts.NoRestart && !skipWaitForImmediate() && m.drainHooks != nil && m.drainHooks.BeginDrain != nil {
		if !draining {
			initDrain := m.drainHooks.BeginDrain("update")
			initDrain.StartedAt, draining = startedAt, true
			m.mu.Lock()
			if m.applyID != id {
				m.mu.Unlock()
				zzIf(m.drainHooks.EndDrain != nil, func() { m.drainHooks.EndDrain() })
				cleanupStaged()
				return context.Canceled
			}
			m.state, m.drain = StateDraining, &initDrain
			drainSnap := m.snapshotLocked()
			m.mu.Unlock()
			m.emit(drainSnap)
		}
		if m.drainHooks.WaitDrained != nil && !skipWaitForImmediate() {
			baseDrainCtx := ctx
			var drainCancel context.CancelFunc
			if opts.DrainTimeoutSec > 0 {
				baseDrainCtx, drainCancel = context.WithTimeout(ctx, time.Duration(opts.DrainTimeoutSec)*time.Second)
			}
			drainCtx, releaseForceWatch := withForceRestartCancel(baseDrainCtx)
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
			releaseForceWatch()
			zzIf(drainCancel != nil, func() { drainCancel() })
			if waitErr != nil && !(skipWaitForImmediate() && ctx.Err() == nil) {
				cleanupStaged()
				if ctx.Err() != nil {
					m.cancelApplyCleanup(id, draining)
					return ctx.Err()
				}
				if errors.Is(waitErr, context.DeadlineExceeded) {
					derr := &CheckError{Code: ErrCodeDrainTimeout, Message: "timed out waiting for active tasks to finish; update cancelled without interrupting running work", Err: waitErr}
					m.failApply(id, derr, draining)
					return derr
				}
				m.failApply(id, waitErr, draining)
				return waitErr
			}
		}
	}
	if ctx.Err() != nil {
		cleanupStaged()
		m.cancelApplyCleanup(id, draining)
		return ctx.Err()
	}
	if !opts.NoRestart && m.onRestart == nil {
		cleanupStaged()
		rerr := &CheckError{Code: ErrCodeApplyFailed, Message: "restart handler is not configured for this process"}
		m.failApply(id, rerr, draining)
		return rerr
	}
	m.mu.Lock()
	if m.applyID != id {
		m.mu.Unlock()
		zzIf(draining && m.drainHooks != nil && m.drainHooks.EndDrain != nil, func() { m.drainHooks.EndDrain() })
		cleanupStaged()
		return context.Canceled
	}
	m.state, m.drain, m.applyCancel = StateRestarting, nil, nil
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
				return err
			}
			zzIf(backupPath != "", func() { _ = os.Remove(backupPath) })
		case InstallKindMacOSApp:
			if err := ApplyAppSwapHelper(AppSwapHelperOptions{TargetApp: target.Path, StagedApp: stagedPath, StageDir: stageDir, Relaunch: false}); err != nil {
				cleanupStaged()
				aerr := &CheckError{Code: ErrCodeApplyFailed, Message: err.Error(), Err: err}
				m.failApply(id, aerr, draining)
				return aerr
			}
		case InstallKindWindowsApp:
			if err := ApplyWindowsSwapHelper(WindowsSwapHelperOptions{TargetPath: target.Path, StagedPath: stagedPath, StageDir: stageDir, Relaunch: false}); err != nil {
				cleanupStaged()
				aerr := &CheckError{Code: ErrCodeApplyFailed, Message: err.Error(), Err: err}
				m.failApply(id, aerr, draining)
				return aerr
			}
		}
		m.checker.SetCurrentVersion(targetVer)
		m.mu.Lock()
		m.currentVersion = targetVer
		m.restoreIdleStateLocked()
		m.state = StateUpToDate
		doneSnap := m.snapshotLocked()
		m.mu.Unlock()
		applySuccess.Add(1)
		m.emit(doneSnap)
		return nil
	}
	var req RestartRequest
	switch target.Kind {
	case InstallKindBinary:
		if runtime.GOOS == "windows" {
			stateDir := ""
			zzIf(m.statePath != "", func() { stateDir = filepath.Dir(m.statePath) })
			targetPath, staged, sDir, prevVer := target.Path, stagedPath, stageDir, m.currentVersion
			req = RestartRequest{
				Kind: InstallKindBinary, TargetPath: targetPath, StagedPath: staged, StageDir: sDir, NewVersion: targetVer,
				Exec: func() error {
					return spawnDetachedWindowsSwapHelper(staged, targetPath, sDir, stateDir, prevVer, targetVer, []int{os.Getpid()})
				},
			}
			break
		}
		backupPath, err := swapBinaryAtomic(stagedPath, target.Path)
		if err != nil {
			cleanupStaged()
			m.failApply(id, err, draining)
			return err
		}
		if backupPath != "" && m.statePath != "" {
			_ = writePendingHealthMarker(filepath.Dir(m.statePath), pendingHealthMarker{
				TargetPath:      target.Path,
				BackupPath:      backupPath,
				PreviousVersion: m.currentVersion,
				NewVersion:      targetVer,
				StartedAt:       time.Now().UTC().Format(time.RFC3339),
				Attempts:        0,
			})
		}
		targetPath := target.Path
		req = RestartRequest{
			Kind: InstallKindBinary, TargetPath: targetPath, BackupPath: backupPath, NewVersion: targetVer,
			Exec: func() error {
				execErr := replaceCurrentProcess(targetPath, os.Args, os.Environ())
				zzIf(execErr != nil && backupPath != "", func() { _ = os.Rename(backupPath, targetPath) })
				return execErr
			},
		}
	case InstallKindMacOSApp:
		logDir := ""
		zzIf(m.statePath != "", func() { logDir = filepath.Dir(m.statePath) })
		targetPath, staged, sDir := target.Path, stagedPath, stageDir
		req = RestartRequest{
			Kind: InstallKindMacOSApp, TargetPath: targetPath, StagedPath: staged, StageDir: sDir, NewVersion: targetVer,
			Exec: func() error {
				waitPIDs := []int{os.Getpid()}
				if ppid := os.Getppid(); ppid > 1 && isPIDInsideBundle(ppid, targetPath) {
					waitPIDs = append(waitPIDs, ppid)
				}
				return spawnDetachedAppSwapHelper(staged, targetPath, sDir, logDir, waitPIDs)
			},
		}
	case InstallKindWindowsApp:
		stateDir := ""
		zzIf(m.statePath != "", func() { stateDir = filepath.Dir(m.statePath) })
		targetPath, staged, sDir, prevVer := target.Path, stagedPath, stageDir, m.currentVersion
		req = RestartRequest{
			Kind: InstallKindWindowsApp, TargetPath: targetPath, StagedPath: staged, StageDir: sDir, NewVersion: targetVer,
			Exec: func() error {
				return spawnDetachedWindowsSwapHelper(staged, targetPath, sDir, stateDir, prevVer, targetVer, []int{os.Getpid()})
			},
		}
	}
	zzIf(m.restartGrace > 0, func() { time.Sleep(m.restartGrace) })
	applySuccess.Add(1)
	m.onRestart(req)
	return nil
}
