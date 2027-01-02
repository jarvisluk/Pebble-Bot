package update

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const StateIdle, StateChecking, StateUpToDate, StateAvailable, StateError, DefaultInterval, defaultInitWait = "idle", "checking", "up_to_date", "available", "error", "6h", 15 * time.Second

type Config struct {
	AutoCheck       bool   `json:"autoCheck"`
	AutoApply       bool   `json:"autoApply"`
	AutoFollowPeers bool   `json:"autoFollowPeers"`
	Interval        string `json:"interval"`
	Channel         string `json:"channel"`
	Proxy           string `json:"proxy,omitempty"`
}
type ConfigPatch struct {
	AutoCheck       *bool   `json:"autoCheck,omitempty"`
	AutoApply       *bool   `json:"autoApply,omitempty"`
	AutoFollowPeers *bool   `json:"autoFollowPeers,omitempty"`
	Interval        *string `json:"interval,omitempty"`
	Channel         *string `json:"channel,omitempty"`
	Proxy           *string `json:"proxy,omitempty"`
}
type Status struct {
	CurrentVersion      string       `json:"currentVersion"`
	State               string       `json:"state"`
	HasUpdate           bool         `json:"hasUpdate"`
	Latest              *ReleaseInfo `json:"latest,omitempty"`
	CheckedAt           string       `json:"checkedAt,omitempty"`
	Error               string       `json:"error,omitempty"`
	ErrorCode           string       `json:"errorCode,omitempty"`
	Config              Config       `json:"config"`
	SelfUpdateSupported bool         `json:"selfUpdateSupported"`
	SelfUpdateReason    string       `json:"selfUpdateReason,omitempty"`
	InstallKind         string       `json:"installKind,omitempty"`
	TargetVersion       string       `json:"targetVersion,omitempty"`
	SourcePeer          string       `json:"sourcePeer,omitempty"`
	LocalSource         bool         `json:"localSource,omitempty"`
	Progress            int          `json:"progress,omitempty"`
	Drain               *DrainStatus `json:"drain,omitempty"`
	ApprovalID          string       `json:"approvalId,omitempty"`
	ApprovalBotID       string       `json:"approvalBotId,omitempty"`
	ApprovalTaskID      string       `json:"approvalTaskId,omitempty"`
	ApprovalExpiresAt   string       `json:"approvalExpiresAt,omitempty"`
	HostID              string       `json:"hostId,omitempty"`
	HostName            string       `json:"hostName,omitempty"`
	ApplyMode           string       `json:"applyMode,omitempty"`
	RolledBackFrom      string       `json:"rolledBackFrom,omitempty"`
	RollbackReason      string       `json:"rollbackReason,omitempty"`
}
type Options struct {
	StateDir, CurrentVersion, Repo, ManifestURL, WebBase, APIBase string
	CurrentBuild                                                  int64
	InstallID                                                     string
	ManifestPublicKeys                                            []string
	RequireManifestSignature                                      bool
	FallbackURLs                                                  []string
	InitialDelay                                                  time.Duration
	OnChange                                                      func(Status)
	InstallTargetPath                                             string
	Drain                                                         *DrainHooks
	OnRestart                                                     func(RestartRequest)
	SkipCodesignVerify                                            bool
	ExpectedBundleID, ExpectedTeamID, CodesignRequirement         string
	AllowPrivateHosts                                             bool
	SkipRollbackGuard                                             bool
	RestartGrace                                                  time.Duration
}
type persistedConfig struct {
	AutoCheck       *bool  `json:"autoCheck,omitempty"`
	AutoApply       *bool  `json:"autoApply,omitempty"`
	AutoFollowPeers *bool  `json:"autoFollowPeers,omitempty"`
	Interval        string `json:"interval"`
	Channel         string `json:"channel"`
	Proxy           string `json:"proxy,omitempty"`
}
type persistedState struct {
	Config        persistedConfig `json:"config"`
	InstallID     string          `json:"installId,omitempty"`
	ETag          string          `json:"etag,omitempty"`
	ETagChannel   string          `json:"etagChannel,omitempty"`
	Latest        *ReleaseInfo    `json:"latest,omitempty"`
	LatestChannel string          `json:"latestChannel,omitempty"`
	CheckedAt     string          `json:"checkedAt,omitempty"`
}

func DefaultConfig() Config {
	return Config{AutoCheck: true, AutoApply: true, AutoFollowPeers: true, Interval: DefaultInterval, Channel: ChannelStable}
}
func IntervalDuration(interval string) (time.Duration, bool) {
	switch strings.ToLower(strings.TrimSpace(interval)) {
	case "30m":
		return 30 * time.Minute, true
	case "1h":
		return time.Hour, true
	case "6h":
		return 6 * time.Hour, true
	case "24h":
		return 24 * time.Hour, true
	default:
		return 0, false
	}
}
func ValidateConfig(cfg Config) (Config, error) {
	iv := strings.ToLower(strings.TrimSpace(cfg.Interval))
	iv = cmp.Or(iv, DefaultInterval)
	if _, ok := IntervalDuration(iv); !ok {
		return Config{}, fmt.Errorf("invalid update interval %q (expected 30m, 1h, 6h, or 24h)", cfg.Interval)
	}
	ch := strings.ToLower(strings.TrimSpace(cfg.Channel))
	if ch = cmp.Or(ch, ChannelStable); ch != ChannelStable && ch != ChannelPrerelease {
		return Config{}, fmt.Errorf("invalid update channel %q (expected stable or prerelease)", cfg.Channel)
	}
	proxy, err := ValidateProxyURL(cfg.Proxy)
	if err != nil {
		return Config{}, err
	}
	return Config{AutoCheck: cfg.AutoCheck, AutoApply: cfg.AutoApply, AutoFollowPeers: cfg.AutoFollowPeers, Interval: iv, Channel: ch, Proxy: proxy}, nil
}

type inflightCheck struct {
	key    string
	done   chan struct{}
	result Status
	err    error
}
type Manager struct {
	statePath, currentVersion                 string
	currentBuild                              int64
	installID                                 string
	rollbackEvent                             *RollbackEvent
	checker                                   *Checker
	initialDelay                              time.Duration
	onChange                                  func(Status)
	installTargetPath                         string
	drainHooks                                *DrainHooks
	onRestart                                 func(RestartRequest)
	skipCodesignVerify                        bool
	codesignPolicy                            codesignPolicy
	restartGrace                              time.Duration
	mu                                        sync.Mutex
	inFlight                                  *inflightCheck
	cfg                                       Config
	etag, etagCh                              string
	latest                                    *ReleaseInfo
	latestCh, checked, state, errMsg, errCode string
	installTarget                             InstallTarget
	installTargetEnv                          string
	targetVer, sourcePeer                     string
	localSource                               bool
	progress                                  int
	drain                                     *DrainStatus
	approvalID, approvalBotID, approvalTaskID string
	hostID, hostName, applyMode               string
	forceRestartCh                            chan struct{}
	forceRestarted                            bool
	applyID                                   uint64
	applyCancel                               context.CancelFunc
	applyDone                                 chan struct{}
	applyErr                                  error
	lastAutoApplyVer                          string
	autoApplyIdleWait                         time.Duration
	peerFailures                              map[string]peerFailureRecord
	bundleMu                                  sync.RWMutex
	bundleCache                               map[string]cachedSelfBundle
	bundleInflight                            map[string]*inflightSelfBundle
	relayMu                                   sync.RWMutex
	relayInflight                             map[string]*inflightRelay
	relayCacheMaxBytes                        int64
	relayIdx                                  *relayCacheIndex
	relayIdxDir                               string
	sumsMu                                    sync.Mutex
	sumsCache                                 map[string]cachedSHA256Sums
	sumsInflight                              map[string]*inflightSHA256Sums
	wakeCh                                    chan struct{}
	wg                                        sync.WaitGroup
}

func NewManager(opts Options) *Manager {
	initDelay := opts.InitialDelay
	zzSet(initDelay <= 0, &initDelay, defaultInitWait)
	restartGrace := opts.RestartGrace
	zzSet(restartGrace <= 0, &restartGrace, restartNotifyGrace)
	statePath := ""
	if strings.TrimSpace(opts.StateDir) != "" {
		statePath = filepath.Join(opts.StateDir, "update.json")
	}
	envTarget := strings.TrimSpace(os.Getenv("PEBBLE_SELF_UPDATE_TARGET"))
	ver, target := cmp.Or(strings.TrimSpace(opts.CurrentVersion), "0.1.0"), DetectInstallTarget(opts.InstallTargetPath)
	var rbEvent *RollbackEvent
	if !opts.SkipRollbackGuard {
		rbEvent = RollbackGuard(opts.StateDir, ver)
		if target.Supported && target.Kind == InstallKindBinary {
			if mp := pendingHealthMarkerPath(opts.StateDir); mp == "" {
				CleanupStaleBackup(target.Path)
			} else if _, err := os.Stat(mp); os.IsNotExist(err) {
				CleanupStaleBackup(target.Path)
			}
		}
	}
	m := &Manager{statePath: statePath, currentVersion: ver, currentBuild: opts.CurrentBuild, installID: strings.TrimSpace(opts.InstallID), rollbackEvent: rbEvent, checker: &Checker{Repo: opts.Repo, ManifestURL: opts.ManifestURL, WebBase: opts.WebBase, APIBase: opts.APIBase, CurrentVersion: ver, CurrentBuild: opts.CurrentBuild, ManifestPublicKeys: opts.ManifestPublicKeys, RequireManifestSignature: opts.RequireManifestSignature, FallbackURLs: opts.FallbackURLs, AllowPrivateHosts: opts.AllowPrivateHosts}, initialDelay: initDelay, onChange: opts.OnChange, installTargetPath: opts.InstallTargetPath, drainHooks: opts.Drain, onRestart: opts.OnRestart, skipCodesignVerify: opts.SkipCodesignVerify, codesignPolicy: codesignPolicy{BundleID: strings.TrimSpace(opts.ExpectedBundleID), TeamID: strings.TrimSpace(opts.ExpectedTeamID), Requirement: strings.TrimSpace(opts.CodesignRequirement)}, restartGrace: restartGrace, cfg: DefaultConfig(), state: StateIdle, installTarget: target, installTargetEnv: envTarget, wakeCh: make(chan struct{}, 1)}
	m.load()
	return m
}
func (m *Manager) load() {
	if m.statePath == "" {
		return
	}
	raw, err := os.ReadFile(m.statePath)
	if err != nil {
		return
	}
	var ps persistedState
	if json.Unmarshal(raw, &ps) != nil {
		return
	}
	loadedCfg := DefaultConfig()
	if ps.Config.AutoCheck != nil {
		loadedCfg.AutoCheck = *ps.Config.AutoCheck
	}
	if ps.Config.AutoApply != nil {
		loadedCfg.AutoApply = *ps.Config.AutoApply
	}
	if ps.Config.AutoFollowPeers != nil {
		loadedCfg.AutoFollowPeers = *ps.Config.AutoFollowPeers
	}
	if strings.TrimSpace(ps.Config.Interval) != "" {
		loadedCfg.Interval = ps.Config.Interval
	}
	if strings.TrimSpace(ps.Config.Channel) != "" {
		loadedCfg.Channel = ps.Config.Channel
	}
	loadedCfg.Proxy = ps.Config.Proxy
	if m.installID == "" {
		m.installID = strings.TrimSpace(ps.InstallID)
	}
	if norm, err := ValidateConfig(loadedCfg); err == nil {
		m.cfg = norm
	}
	m.etag, m.etagCh, m.latest, m.latestCh = strings.TrimSpace(ps.ETag), strings.TrimSpace(ps.ETagChannel), ps.Latest, strings.TrimSpace(ps.LatestChannel)
	if m.latest != nil && m.latestCh == "" {
		if m.etagCh != "" {
			m.latestCh = m.etagCh
		} else {
			m.latestCh = m.cfg.Channel
		}
	}
	if m.checked = strings.TrimSpace(ps.CheckedAt); m.latest != nil {
		m.state = zzPick(m.hasUpdateLocked(m.latest), StateAvailable, StateUpToDate)
	} else if m.checked != "" {
		m.state = StateUpToDate
	}
}
func (m *Manager) saveLocked() error {
	if m.statePath == "" {
		return nil
	}
	dir := filepath.Dir(m.statePath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	var latestCopy *ReleaseInfo
	if m.latest != nil {
		cp := *m.latest
		latestCopy = &cp
	}
	autoCheck := m.cfg.AutoCheck
	autoApply := m.cfg.AutoApply
	autoFollow := m.cfg.AutoFollowPeers
	ps := persistedState{Config: persistedConfig{AutoCheck: &autoCheck, AutoApply: &autoApply, AutoFollowPeers: &autoFollow, Interval: m.cfg.Interval, Channel: m.cfg.Channel, Proxy: m.cfg.Proxy}, InstallID: m.installID, ETag: m.etag, ETagChannel: m.etagCh, Latest: latestCopy, LatestChannel: m.latestCh, CheckedAt: m.checked}
	raw, err := json.MarshalIndent(ps, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp, err := os.CreateTemp(dir, ".update-*.json.tmp")
	if err != nil {
		return err
	}
	tmpPath, committed := tmp.Name(), false
	defer func() {
		if !committed {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, m.statePath); err != nil {
		return err
	}
	committed = true
	return nil
}
func (m *Manager) hasUpdateLocked(info *ReleaseInfo) bool {
	if info == nil || info.Yanked {
		return false
	}
	if !IsNewer(info.Version, m.currentVersion) {
		return false
	}
	if IsDowngrade(info.Build, m.currentBuild) {
		return false
	}
	return IsRolloutEligible(m.installID, info.Version, info.RolloutPercent)
}
func (m *Manager) snapshotLocked() Status {
	var latestCopy *ReleaseInfo
	hasUpdate := false
	if m.latest != nil {
		cp := *m.latest
		latestCopy = &cp
		hasUpdate = m.hasUpdateLocked(&cp)
	}
	st := m.state
	if st = cmp.Or(st, StateIdle); st == StateUpToDate && hasUpdate {
		st = StateAvailable
	} else if st == StateAvailable && !hasUpdate {
		st = StateUpToDate
	}
	var drainCopy *DrainStatus
	if m.drain != nil {
		d := *m.drain
		drainCopy = &d
	}
	rbFrom, rbReason := "", ""
	if m.rollbackEvent != nil {
		rbFrom, rbReason = m.rollbackEvent.FromVersion, m.rollbackEvent.Reason
	}
	return Status{CurrentVersion: m.currentVersion, State: st, HasUpdate: hasUpdate, Latest: latestCopy, CheckedAt: m.checked, Error: m.errMsg, ErrorCode: m.errCode, Config: m.cfg, SelfUpdateSupported: m.installTarget.Supported, SelfUpdateReason: m.installTarget.Reason, InstallKind: m.installTarget.Kind, TargetVersion: m.targetVer, SourcePeer: m.sourcePeer, LocalSource: m.localSource, Progress: m.progress, Drain: drainCopy, ApprovalID: m.approvalID, ApprovalBotID: m.approvalBotID, ApprovalTaskID: m.approvalTaskID, HostID: m.hostID, HostName: m.hostName, ApplyMode: m.applyMode, RolledBackFrom: rbFrom, RollbackReason: rbReason}
}
func (m *Manager) emit(st Status) {
	if m.onChange != nil {
		m.onChange(st)
	}
}
func (m *Manager) signalWake() {
	select {
	case m.wakeCh <- struct{}{}:
	default:
	}
}
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.snapshotLocked()
}
func (m *Manager) CurrentVersion() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.currentVersion
}
func (m *Manager) InstallTarget() InstallTarget {
	envTarget := strings.TrimSpace(os.Getenv("PEBBLE_SELF_UPDATE_TARGET"))
	target := DetectInstallTarget(m.installTargetPath)
	m.mu.Lock()
	m.installTarget = target
	m.installTargetEnv = envTarget
	m.mu.Unlock()
	return target
}

func (m *Manager) cachedInstallTarget() InstallTarget {
	m.mu.Lock()
	cached := m.installTarget
	cachedEnv := m.installTargetEnv
	m.mu.Unlock()
	if cached.Supported {
		if m.installTargetPath != "" || strings.TrimSpace(os.Getenv("PEBBLE_SELF_UPDATE_TARGET")) == cachedEnv {
			return cached
		}
	}
	return m.InstallTarget()
}
func (m *Manager) UpdateConfig(patch ConfigPatch) (Status, error) {
	m.mu.Lock()
	next := m.cfg
	if patch.AutoCheck != nil {
		next.AutoCheck = *patch.AutoCheck
	}
	if patch.AutoApply != nil {
		next.AutoApply = *patch.AutoApply
	}
	if patch.AutoFollowPeers != nil {
		next.AutoFollowPeers = *patch.AutoFollowPeers
	}
	if patch.Interval != nil {
		next.Interval = *patch.Interval
	}
	if patch.Channel != nil {
		next.Channel = *patch.Channel
	}
	if patch.Proxy != nil {
		next.Proxy = *patch.Proxy
	}
	validated, err := ValidateConfig(next)
	if err != nil {
		m.mu.Unlock()
		return Status{}, err
	}
	channelChanged, autoFollowChanged := validated.Channel != m.cfg.Channel, validated.AutoFollowPeers != m.cfg.AutoFollowPeers
	autoApplyEnabled := !m.cfg.AutoApply && validated.AutoApply
	scheduleChanged := validated.AutoCheck != m.cfg.AutoCheck || validated.Interval != m.cfg.Interval || channelChanged || autoApplyEnabled
	if m.cfg = validated; channelChanged || autoFollowChanged {
		m.peerFailures = nil
	}
	if channelChanged || autoApplyEnabled {
		m.lastAutoApplyVer = ""
	}
	if channelChanged {
		m.etag, m.etagCh, m.latest, m.latestCh, m.checked, m.errMsg, m.errCode, m.state = "", "", nil, "", "", "", "", StateIdle
	}
	if err := m.saveLocked(); err != nil {
		m.mu.Unlock()
		return Status{}, err
	}
	snap := m.snapshotLocked()
	m.mu.Unlock()
	if scheduleChanged {
		m.signalWake()
	}
	m.emit(snap)
	return snap, nil
}
func (m *Manager) CheckNow(ctx context.Context, overrideChannel, overrideProxy string) Status {
	var ch, proxy, key, cachedETag string
	var cachedLatest *ReleaseInfo
	var isChannelOverride bool
	var call *inflightCheck
	for {
		m.mu.Lock()
		if IsApplyingState(m.state) {
			snap := m.snapshotLocked()
			m.mu.Unlock()
			return snap
		}
		ch = m.cfg.Channel
		if s := strings.ToLower(strings.TrimSpace(overrideChannel)); s != "" {
			ch = s
		}
		proxy = m.cfg.Proxy
		if s := strings.TrimSpace(overrideProxy); s != "" {
			proxy = s
		}
		isChannelOverride, key = ch != m.cfg.Channel, ch+"\x00"+proxy
		if existing := m.inFlight; existing != nil {
			m.mu.Unlock()
			select {
			case <-existing.done:
				if existing.key == key && !(errors.Is(existing.err, context.Canceled) && ctx.Err() == nil) {
					return existing.result
				}
				continue
			case <-ctx.Done():
				return m.Status()
			}
		}
		call = &inflightCheck{key: key, done: make(chan struct{})}
		m.inFlight, cachedETag, cachedLatest = call, "", nil
		if !isChannelOverride && m.etagCh == ch && m.latestCh == ch && m.latest != nil {
			cachedETag = m.etag
			cp := *m.latest
			cachedLatest = &cp
		}
		var checkingSnap Status
		if !isChannelOverride {
			m.state, m.errMsg, m.errCode = StateChecking, "", ""
			checkingSnap = m.snapshotLocked()
		}
		m.mu.Unlock()
		if !isChannelOverride {
			m.emit(checkingSnap)
		}
		break
	}
	var completed bool
	defer func() {
		if !completed {
			m.mu.Lock()
			if m.inFlight == call {
				m.inFlight = nil
			}
			call.result = m.snapshotLocked()
			close(call.done)
			m.mu.Unlock()
		}
	}()
	info, etag, err := m.checker.Check(ctx, ch, proxy, cachedETag, cachedLatest)
	m.mu.Lock()
	now, applying, channelOverride := time.Now().UTC().Format(time.RFC3339), IsApplyingState(m.state), ch != m.cfg.Channel
	var snap Status
	if channelOverride {
		snap = m.snapshotLocked()
		if snap.CheckedAt = now; err != nil {
			snap.State, snap.Error = StateError, err.Error()
			snap.ErrorCode = ErrorCodeOf(err)
			snap.ErrorCode, snap.Latest, snap.HasUpdate = cmp.Or(snap.ErrorCode, ErrCodeNetwork), nil, false
		} else {
			snap.Error, snap.ErrorCode = "", ""
			if info != nil {
				cp := *info
				snap.Latest = &cp
				snap.HasUpdate = IsNewer(cp.Version, m.currentVersion)
				snap.State = zzPick(snap.HasUpdate, StateAvailable, StateUpToDate)
			} else {
				snap.Latest, snap.HasUpdate, snap.State = nil, false, StateUpToDate
			}
		}
	} else {
		if err != nil {
			if !applying {
				m.state, m.errMsg = StateError, err.Error()
				m.errCode = ErrorCodeOf(err)
				m.errCode = cmp.Or(m.errCode, ErrCodeNetwork)
			}
			m.checked = now
		} else {
			changed := m.checked == "" || m.latestCh != ch || m.etag != etag || m.etagCh != ch || !releaseInfoEqual(m.latest, info)
			m.checked, m.latest, m.latestCh, m.etag, m.etagCh = now, info, ch, etag, ch
			if !applying {
				m.errMsg, m.errCode = "", ""
				m.state = zzPick(m.hasUpdateLocked(info), StateAvailable, StateUpToDate)
			}
			if changed {
				_ = m.saveLocked()
			}
		}
		snap = m.snapshotLocked()
	}
	call.result, call.err = snap, err
	if m.inFlight == call {
		m.inFlight = nil
	}
	completed = true
	close(call.done)
	m.mu.Unlock()
	if !channelOverride {
		m.emit(snap)
	}
	return snap
}
func releaseInfoEqual(a, b *ReleaseInfo) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Version == b.Version &&
		a.Tag == b.Tag &&
		a.Name == b.Name &&
		a.URL == b.URL &&
		a.Notes == b.Notes &&
		a.PublishedAt == b.PublishedAt &&
		a.Prerelease == b.Prerelease &&
		a.Build == b.Build &&
		a.MinClientVersion == b.MinClientVersion &&
		a.RolloutPercent == b.RolloutPercent &&
		a.Yanked == b.Yanked &&
		compatInfoEqual(a.Compat, b.Compat) &&
		stringSlicesEqual(a.FallbackURLs, b.FallbackURLs)
}

func (m *Manager) Start(ctx context.Context) {
	if os.Getenv("PEBBLE_UPDATE_DISABLE_AUTO") == "1" {
		return
	}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		m.runLoop(ctx)
	}()
}
func (m *Manager) Wait() { m.wg.Wait() }
func (m *Manager) runLoop(ctx context.Context) {
	if ctx.Err() == nil && strings.TrimSpace(m.statePath) != "" && m.installTarget.Supported {
		kind := m.installTarget.Kind
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			// Prewarm fast binary metadata first on macOS app hosts so binary peers
			// never wait behind .app zip packaging.
			if kind == InstallKindMacOSApp && ctx.Err() == nil {
				_, _ = m.PrepareSelfBundle(ctx, runtime.GOOS, runtime.GOARCH, InstallKindBinary)
			}
			if ctx.Err() == nil {
				_, _ = m.PrepareSelfBundle(ctx, runtime.GOOS, runtime.GOARCH, kind)
			}
		}()
	}
	delayTimer := time.NewTimer(m.initialDelay)
	defer delayTimer.Stop()
	select {
	case <-ctx.Done():
		return
	case <-delayTimer.C:
	case <-m.wakeCh:
	}
	for {
		if ctx.Err() != nil {
			return
		}
		waitFor := m.nextWaitDuration()
		if waitFor == 0 {
			cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			st := m.CheckNow(cctx, "", "")
			cancel()
			m.maybeStartAutoApply(ctx, st, true)
			waitFor = m.nextWaitDuration()
			zzSet(waitFor == 0, &waitFor, 6*time.Hour)
		} else {
			m.maybeStartAutoApply(ctx, m.Status(), false)
		}
		timer := time.NewTimer(waitFor)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-m.wakeCh:
			timer.Stop()
		case <-timer.C:
		}
	}
}
func (m *Manager) maybeStartAutoApply(ctx context.Context, st Status, fromFreshCheck bool) {
	if !st.HasUpdate || !st.Config.AutoApply || IsApplyingState(st.State) || !st.SelfUpdateSupported || st.Latest == nil {
		return
	}
	ver := strings.TrimSpace(st.Latest.Version)
	if ver == "" {
		return
	}
	if !fromFreshCheck && st.State != StateAvailable {
		return
	}
	m.mu.Lock()
	canAutoApply := m.onRestart != nil && m.drainHooks != nil && m.drainHooks.WaitIdle != nil
	if !canAutoApply || (!fromFreshCheck && m.lastAutoApplyVer == ver) {
		m.mu.Unlock()
		return
	}
	m.lastAutoApplyVer = ver
	idleWait := m.autoApplyIdleWait
	m.mu.Unlock()
	opts := ApplyOptions{
		IdleSeconds:     DefaultPeerIdleSeconds,
		DrainTimeoutSec: 300,
	}
	if idleWait > 0 {
		opts.IdleSeconds = 0
		opts.IdleWait = idleWait
	}
	_, _ = m.StartApply(ctx, opts)
}
func (m *Manager) nextWaitDuration() time.Duration {
	m.mu.Lock()
	cfg, checkedStr := m.cfg, m.checked
	m.mu.Unlock()
	if !cfg.AutoCheck {
		return 24 * time.Hour
	}
	iv, ok := IntervalDuration(cfg.Interval)
	if !ok {
		iv = 6 * time.Hour
	}
	if checkedStr == "" {
		return 0
	}
	last, err := time.Parse(time.RFC3339, checkedStr)
	if err != nil {
		return 0
	}
	elapsed := time.Since(last)
	if elapsed >= iv {
		return 0
	}
	return iv - elapsed
}
