package update

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const DefaultPeerIdleSeconds = 60

type peerFailureRecord struct {
	Attempts    int
	Permanent   bool
	ErrorCode   string
	NextRetryAt time.Time
}
type PeerApplyOptions struct {
	PeerID, PeerName, Version                 string
	Mode                                      string
	ApprovalID, ApprovalBotID, ApprovalTaskID string
	HostID, HostName                          string
	AutoTriggered                             bool
	IdleSeconds                               int
	IdleWait                                  time.Duration
	DrainTimeoutSec                           int
	Force, NoRestart, FallbackToGitHub        bool
	FetchBundle                               func(ctx context.Context, target InstallTarget, destPath string, onProgress func(int)) (BundleMeta, string, error)
	BeforeRestart                             func(ctx context.Context) error
}

func isPermanentPeerFailure(code string) bool {
	switch code {
	case ErrCodeSelfUpdateUnsupported, ErrCodeNotWritable, ErrCodeVerifyFailed, ErrCodeInvalidLocalArtifact:
		return true
	default:
		return false
	}
}
func peerRetryBackoff(attempts int) time.Duration {
	switch {
	case attempts <= 1:
		return 5 * time.Minute
	case attempts == 2:
		return 15 * time.Minute
	case attempts == 3:
		return time.Hour
	default:
		return 6 * time.Hour
	}
}
func (m *Manager) shouldSkipPeerAutoLocked(ver string, now time.Time) bool {
	if m.peerFailures == nil {
		return false
	}
	rec, ok := m.peerFailures[ver]
	if !ok {
		return false
	}
	if rec.Permanent || rec.Attempts >= 4 {
		return true
	}
	return !rec.NextRetryAt.IsZero() && now.Before(rec.NextRetryAt)
}
func (m *Manager) recordPeerAutoFailure(ver string, err error) {
	if strings.TrimSpace(ver) == "" || err == nil {
		return
	}
	code := ErrorCodeOf(err)
	m.mu.Lock()
	defer m.mu.Unlock()
	zzIf(m.peerFailures == nil, func() { m.peerFailures = make(map[string]peerFailureRecord) })
	rec := m.peerFailures[ver]
	rec.Attempts++
	if rec.ErrorCode = code; isPermanentPeerFailure(code) {
		rec.Permanent = true
	} else {
		rec.NextRetryAt = time.Now().Add(peerRetryBackoff(rec.Attempts))
	}
	m.peerFailures[ver] = rec
}
func (m *Manager) IsPeerVersionSkipped(ver string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.shouldSkipPeerAutoLocked(ver, time.Now())
}
func (m *Manager) IsPeerVersionPermanentlyFailed(ver string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.peerFailures == nil {
		return false
	}
	rec, ok := m.peerFailures[ver]
	return ok && rec.Permanent
}
func (m *Manager) ClearPeerFailure(ver string) {
	m.mu.Lock()
	if m.peerFailures != nil {
		delete(m.peerFailures, ver)
	}
	m.mu.Unlock()
}
func (m *Manager) ClearPeerFailures() {
	m.mu.Lock()
	m.peerFailures = nil
	m.mu.Unlock()
}
func (m *Manager) StartApplyFromPeer(ctx context.Context, opts PeerApplyOptions) (Status, error) {
	v, ok := ParseVersion(opts.Version)
	if !ok {
		return m.Status(), &CheckError{Code: ErrCodeInvalidResponse, Message: fmt.Sprintf("invalid peer version %q", opts.Version)}
	}
	targetVer := v.Normalized
	targetTag, target := "v"+targetVer, DetectInstallTarget(m.installTargetPath)
	m.mu.Lock()
	if m.installTarget = target; opts.AutoTriggered && !m.cfg.AutoFollowPeers {
		snap := m.snapshotLocked()
		m.mu.Unlock()
		return snap, nil
	}
	if !opts.Force && m.cfg.Channel == ChannelStable && len(v.Prerelease) > 0 {
		snap := m.snapshotLocked()
		m.mu.Unlock()
		if opts.AutoTriggered {
			return snap, nil
		}
		return snap, &CheckError{Code: ErrCodeInvalidResponse, Message: fmt.Sprintf("prerelease %q is not allowed on stable channel", targetTag)}
	}
	if !opts.Force && !IsNewer(targetVer, m.currentVersion) {
		snap := m.snapshotLocked()
		m.mu.Unlock()
		return snap, nil
	}
	if opts.AutoTriggered && m.shouldSkipPeerAutoLocked(targetVer, time.Now()) {
		snap := m.snapshotLocked()
		m.mu.Unlock()
		return snap, nil
	}
	if IsApplyingState(m.state) {
		if opts.AutoTriggered || m.state != StateWaitingIdle {
			snap := m.snapshotLocked()
			m.mu.Unlock()
			if opts.AutoTriggered {
				return snap, nil
			}
			return snap, &CheckError{Code: ErrCodeBusy, Message: "an update is already in progress"}
		}
	}
	if !target.Supported {
		code, msg := ErrCodeSelfUpdateUnsupported, fmt.Sprintf("in-place self-update is not supported for this installation (%s)", target.Reason)
		if target.Reason == ReasonNotWritable {
			code, msg = ErrCodeNotWritable, fmt.Sprintf("installation path %s is not writable", target.Path)
		}
		snap := m.snapshotLocked()
		m.mu.Unlock()
		err := &CheckError{Code: code, Message: msg}
		if opts.AutoTriggered {
			m.recordPeerAutoFailure(targetVer, err)
			return snap, nil
		}
		return snap, err
	}
	proxy := m.cfg.Proxy
	m.mu.Unlock()
	zzIf(!opts.AutoTriggered, func() { m.ClearPeerFailures() })
	if busySnap, busy := m.lockForApply(); busy {
		if opts.AutoTriggered {
			return busySnap, nil
		}
		return busySnap, &CheckError{Code: ErrCodeBusy, Message: "an update is already in progress"}
	}
	peerLabel := strings.TrimSpace(opts.PeerName)
	zzIf(peerLabel == "", func() { peerLabel = strings.TrimSpace(opts.PeerID) })
	peerLabel = cmp.Or(peerLabel, "peer")
	applyCtx, applyCancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	mode := NormalizeApplyMode(opts.Mode)
	m.applyID++
	id := m.applyID
	m.state, m.targetVer, m.sourcePeer, m.localSource, m.progress, m.drain, m.errMsg = StateDownloading, targetVer, peerLabel, false, 0, nil, ""
	m.approvalID, m.approvalBotID, m.approvalTaskID = strings.TrimSpace(opts.ApprovalID), strings.TrimSpace(opts.ApprovalBotID), strings.TrimSpace(opts.ApprovalTaskID)
	m.hostID, m.hostName, m.applyMode = strings.TrimSpace(opts.HostID), strings.TrimSpace(opts.HostName), mode
	m.forceRestartCh, m.forceRestarted = make(chan struct{}), mode == ApplyModeImmediate
	m.errCode, m.applyCancel, m.applyDone, m.applyErr = "", applyCancel, done, nil
	snap := m.snapshotLocked()
	m.mu.Unlock()
	m.emit(snap)
	go m.runPeerApply(applyCtx, id, done, target, targetVer, targetTag, proxy, opts)
	return snap, nil
}
func (m *Manager) ApplyFromPeerSync(ctx context.Context, opts PeerApplyOptions) (Status, error) {
	st, err := m.StartApplyFromPeer(ctx, opts)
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
func (m *Manager) runPeerApply(ctx context.Context, id uint64, done chan struct{}, target InstallTarget, targetVer, targetTag, proxy string, opts PeerApplyOptions) {
	defer close(done)
	applyOpts := ApplyOptions{Version: targetVer, Mode: opts.Mode, ApprovalID: opts.ApprovalID, ApprovalBotID: opts.ApprovalBotID, ApprovalTaskID: opts.ApprovalTaskID, HostID: opts.HostID, HostName: opts.HostName, IdleSeconds: opts.IdleSeconds, IdleWait: opts.IdleWait, DrainTimeoutSec: opts.DrainTimeoutSec, Force: opts.Force, NoRestart: opts.NoRestart}
	handleFallback := func() {
		m.mu.Lock()
		zzIf(m.applyID == id, func() { m.sourcePeer, m.progress = "", 0 })
		snap := m.snapshotLocked()
		m.mu.Unlock()
		m.emit(snap)
		if err := m.runApplyBody(ctx, id, target, targetVer, targetTag, proxy, applyOpts, opts.BeforeRestart, opts.AutoTriggered); err != nil && opts.AutoTriggered && ctx.Err() == nil {
			m.recordPeerAutoFailure(targetVer, err)
		}
	}
	if opts.FetchBundle == nil {
		if opts.FallbackToGitHub {
			handleFallback()
			return
		}
		err := &CheckError{Code: ErrCodeBundleIncompatible, Message: "peer bundle fetcher is not configured"}
		zzIf(opts.AutoTriggered, func() { m.recordPeerAutoFailure(targetVer, err) })
		m.failApply(id, err, false)
		return
	}
	var tmpPath string
	directBinaryStaged := false
	if target.Kind == InstallKindBinary {
		tmpPath = filepath.Join(filepath.Dir(target.Path), ".pebble-update-"+randomHexToken(6))
		directBinaryStaged = true
	} else {
		tmpFile, err := os.CreateTemp("", "pebble-peer-bundle-*")
		if err != nil {
			ferr := &CheckError{Code: ErrCodeApplyFailed, Message: err.Error(), Err: err}
			zzIf(opts.AutoTriggered, func() { m.recordPeerAutoFailure(targetVer, ferr) })
			m.failApply(id, ferr, false)
			return
		}
		tmpPath = tmpFile.Name()
		_ = tmpFile.Close()
	}
	cleanupTmp := true
	defer func() {
		if cleanupTmp && tmpPath != "" {
			_ = os.Remove(tmpPath)
		}
	}()
	meta, _, err := opts.FetchBundle(ctx, target, tmpPath, func(pct int) {
		m.mu.Lock()
		changed := m.applyID == id && m.state == StateDownloading && m.progress != pct
		zzIf(changed, func() { m.progress = pct })
		snap := m.snapshotLocked()
		m.mu.Unlock()
		zzIf(changed, func() { m.emit(snap) })
	})
	if err != nil {
		if ctx.Err() != nil {
			m.cancelApplyCleanup(id, false)
			return
		}
		if ErrorCodeOf(err) == ErrCodeBundleIncompatible && opts.FallbackToGitHub {
			_ = os.Remove(tmpPath)
			handleFallback()
			return
		}
		zzIf(opts.AutoTriggered, func() { m.recordPeerAutoFailure(targetVer, err) })
		m.failApply(id, err, false)
		return
	}
	m.mu.Lock()
	if m.applyID != id {
		m.mu.Unlock()
		return
	}
	m.state, m.progress = StateVerifying, 100
	skipCodesign, policy, verifySnap := m.skipCodesignVerify, m.codesignPolicy, m.snapshotLocked()
	m.mu.Unlock()
	m.emit(verifySnap)
	stageDir, stagedPath, err := stageAndVerifyPeerBundle(ctx, tmpPath, meta.Format, target, targetVer, skipCodesign, policy, directBinaryStaged)
	if err != nil {
		if ctx.Err() != nil {
			m.cancelApplyCleanup(id, false)
			return
		}
		zzIf(opts.AutoTriggered, func() { m.recordPeerAutoFailure(targetVer, err) })
		m.failApply(id, err, false)
		return
	}
	if directBinaryStaged && stagedPath == tmpPath {
		cleanupTmp = false
	} else {
		_ = os.Remove(tmpPath)
	}
	if err := m.finishStagedApplyWithHook(ctx, id, target, targetVer, stagedPath, stageDir, applyOpts, false, "", opts.BeforeRestart); err != nil && opts.AutoTriggered && ctx.Err() == nil {
		m.recordPeerAutoFailure(targetVer, err)
	}
}
func stageAndVerifyPeerBundle(ctx context.Context, bundlePath, format string, target InstallTarget, expectedVer string, skipCodesign bool, policy codesignPolicy, directBinaryStaged bool) (stageDir, stagedPath string, err error) {
	switch target.Kind {
	case InstallKindBinary:
		switch format {
		case BundleFormatBinary:
			if directBinaryStaged {
				if err := os.Chmod(bundlePath, 0o755); err != nil {
					return "", "", &CheckError{Code: ErrCodeApplyFailed, Message: err.Error(), Err: err}
				}
				stagedPath = bundlePath
			} else {
				if stagedPath, err = stageLocalBinary(bundlePath, target.Path); err != nil {
					return "", "", err
				}
			}
		case BundleFormatTarGz:
			if stagedPath, err = extractBinaryFromTarGz(bundlePath, filepath.Dir(target.Path)); err != nil {
				return "", "", err
			}
		case BundleFormatZip:
			if stagedPath, err = extractBinaryFromZip(bundlePath, filepath.Dir(target.Path)); err != nil {
				return "", "", err
			}
		default:
			return "", "", &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("expected binary, tar.gz, or zip bundle format, got %q", format)}
		}
		if _, err := verifyPebbleBinary(ctx, stagedPath, expectedVer); err != nil {
			_ = os.Remove(stagedPath)
			return "", "", err
		}
		return "", stagedPath, nil
	case InstallKindMacOSApp:
		if format != BundleFormatZip {
			return "", "", &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("expected zip bundle format for macOS app, got %q", format)}
		}
		if stageDir, stagedPath, err = extractMacOSAppFromZip(ctx, bundlePath, filepath.Dir(target.Path)); err != nil {
			cleanupStagedArtifact(stageDir, stagedPath)
			return "", "", err
		}
		policy.TargetApp = target.Path
		if _, err := verifyStagedMacOSApp(ctx, stagedPath, expectedVer, skipCodesign, policy); err != nil {
			cleanupStagedArtifact(stageDir, stagedPath)
			return "", "", err
		}
		return stageDir, stagedPath, nil
	case InstallKindWindowsApp:
		if format != BundleFormatZip {
			return "", "", &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("expected zip bundle format for Windows app, got %q", format)}
		}
		if stageDir, stagedPath, err = extractWindowsAppFromZip(ctx, bundlePath, filepath.Dir(target.Path)); err != nil {
			cleanupStagedArtifact(stageDir, stagedPath)
			return "", "", err
		}
		binPath := findWindowsAppBinary(stagedPath)
		if binPath == "" {
			cleanupStagedArtifact(stageDir, stagedPath)
			return "", "", &CheckError{Code: ErrCodeVerifyFailed, Message: "pebble binary not found inside Windows app bundle"}
		}
		if _, err := verifyPebbleBinary(ctx, binPath, expectedVer); err != nil {
			cleanupStagedArtifact(stageDir, stagedPath)
			return "", "", err
		}
		return stageDir, stagedPath, nil
	default:
		return "", "", &CheckError{Code: ErrCodeSelfUpdateUnsupported, Message: "unsupported install target kind"}
	}
}
