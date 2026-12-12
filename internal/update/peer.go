package update

import (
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
	PeerID           string
	PeerName         string
	Version          string
	AutoTriggered    bool
	IdleSeconds      int
	IdleWait         time.Duration
	DrainTimeoutSec  int
	Force            bool
	NoRestart        bool
	FallbackToGitHub bool
	FetchBundle      func(ctx context.Context, target InstallTarget, destPath string, onProgress func(int)) (BundleMeta, string, error)
	BeforeRestart    func(ctx context.Context) error
}

func isPermanentPeerFailure(code string) bool {
	switch code {
	case ErrCodeSelfUpdateUnsupported, ErrCodeNotWritable, ErrCodeVerifyFailed, ErrCodeInvalidLocalArtifact, ErrCodeAssetNotFound:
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
	if m.peerFailures == nil {
		m.peerFailures = make(map[string]peerFailureRecord)
	}
	rec := m.peerFailures[ver]
	rec.Attempts++
	rec.ErrorCode = code
	if isPermanentPeerFailure(code) {
		rec.Permanent = true
	} else {
		rec.NextRetryAt = time.Now().Add(peerRetryBackoff(rec.Attempts))
	}
	m.peerFailures[ver] = rec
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
	targetTag := "v" + targetVer
	target := DetectInstallTarget(m.installTargetPath)

	m.mu.Lock()
	m.installTarget = target
	if opts.AutoTriggered && !m.cfg.AutoFollowPeers {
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
		return snap, &CheckError{
			Code:    ErrCodeInvalidResponse,
			Message: fmt.Sprintf("prerelease %q is not allowed on stable channel", targetTag),
		}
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
		code := ErrCodeSelfUpdateUnsupported
		msg := fmt.Sprintf("in-place self-update is not supported for this installation (%s)", target.Reason)
		if target.Reason == ReasonNotWritable {
			code = ErrCodeNotWritable
			msg = fmt.Sprintf("installation path %s is not writable", target.Path)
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

	if !opts.AutoTriggered {
		m.ClearPeerFailures()
	}

	if busySnap, busy := m.lockForApply(); busy {
		if opts.AutoTriggered {
			return busySnap, nil
		}
		return busySnap, &CheckError{Code: ErrCodeBusy, Message: "an update is already in progress"}
	}

	peerLabel := strings.TrimSpace(opts.PeerName)
	if peerLabel == "" {
		peerLabel = strings.TrimSpace(opts.PeerID)
	}
	if peerLabel == "" {
		peerLabel = "peer"
	}

	applyCtx, applyCancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	m.applyID++
	id := m.applyID
	m.state = StateDownloading
	m.targetVer = targetVer
	m.sourcePeer = peerLabel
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

func (m *Manager) runPeerApply(
	ctx context.Context,
	id uint64,
	done chan struct{},
	target InstallTarget,
	targetVer, targetTag, proxy string,
	opts PeerApplyOptions,
) {
	defer close(done)

	applyOpts := ApplyOptions{
		Version:         targetVer,
		IdleSeconds:     opts.IdleSeconds,
		IdleWait:        opts.IdleWait,
		DrainTimeoutSec: opts.DrainTimeoutSec,
		Force:           opts.Force,
		NoRestart:       opts.NoRestart,
	}

	handleFallback := func() {
		m.mu.Lock()
		if m.applyID == id {
			m.sourcePeer = ""
			m.progress = 0
		}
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
		if opts.AutoTriggered {
			m.recordPeerAutoFailure(targetVer, err)
		}
		m.failApply(id, err, false)
		return
	}

	tmpFile, err := os.CreateTemp("", "pebble-peer-bundle-*")
	if err != nil {
		ferr := &CheckError{Code: ErrCodeApplyFailed, Message: err.Error(), Err: err}
		if opts.AutoTriggered {
			m.recordPeerAutoFailure(targetVer, ferr)
		}
		m.failApply(id, ferr, false)
		return
	}
	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()
	defer os.Remove(tmpPath)

	meta, _, err := opts.FetchBundle(ctx, target, tmpPath, func(pct int) {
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
		if ErrorCodeOf(err) == ErrCodeBundleIncompatible && opts.FallbackToGitHub {
			_ = os.Remove(tmpPath)
			handleFallback()
			return
		}
		if opts.AutoTriggered {
			m.recordPeerAutoFailure(targetVer, err)
		}
		m.failApply(id, err, false)
		return
	}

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

	stageDir, stagedPath, err := stageAndVerifyPeerBundle(ctx, tmpPath, meta.Format, target, targetVer, skipCodesign, policy)
	if err != nil {
		if ctx.Err() != nil {
			m.cancelApplyCleanup(id, false)
			return
		}
		if opts.AutoTriggered {
			m.recordPeerAutoFailure(targetVer, err)
		}
		m.failApply(id, err, false)
		return
	}

	_ = os.Remove(tmpPath)
	if err := m.finishStagedApplyWithHook(ctx, id, target, targetVer, stagedPath, stageDir, applyOpts, false, "", opts.BeforeRestart); err != nil && opts.AutoTriggered && ctx.Err() == nil {
		m.recordPeerAutoFailure(targetVer, err)
	}
}

func stageAndVerifyPeerBundle(
	ctx context.Context,
	bundlePath, format string,
	target InstallTarget,
	expectedVer string,
	skipCodesign bool,
	policy codesignPolicy,
) (stageDir, stagedPath string, err error) {
	switch target.Kind {
	case InstallKindBinary:
		if format != BundleFormatBinary {
			return "", "", &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("expected binary bundle format, got %q", format)}
		}
		stagedPath, err = stageLocalBinary(bundlePath, target.Path)
		if err != nil {
			return "", "", err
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
		stageDir, stagedPath, err = extractMacOSAppFromZip(ctx, bundlePath, filepath.Dir(target.Path))
		if err != nil {
			cleanupStagedArtifact(stageDir, stagedPath)
			return "", "", err
		}
		policy.TargetApp = target.Path
		if _, err := verifyStagedMacOSApp(ctx, stagedPath, expectedVer, skipCodesign, policy); err != nil {
			cleanupStagedArtifact(stageDir, stagedPath)
			return "", "", err
		}
		return stageDir, stagedPath, nil
	default:
		return "", "", &CheckError{Code: ErrCodeSelfUpdateUnsupported, Message: "unsupported install target kind"}
	}
}
