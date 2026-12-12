package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	StateIdle      = "idle"
	StateChecking  = "checking"
	StateUpToDate  = "up_to_date"
	StateAvailable = "available"
	StateError     = "error"

	DefaultInterval = "6h"
	defaultInitWait = 15 * time.Second
)

type Config struct {
	AutoCheck       bool   `json:"autoCheck"`
	AutoFollowPeers bool   `json:"autoFollowPeers"`
	Interval        string `json:"interval"`
	Channel         string `json:"channel"`
	Proxy           string `json:"proxy,omitempty"`
}

type ConfigPatch struct {
	AutoCheck       *bool   `json:"autoCheck,omitempty"`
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
}

type Options struct {
	StateDir            string
	CurrentVersion      string
	Repo                string
	ManifestURL         string
	WebBase             string
	APIBase             string
	InitialDelay        time.Duration
	OnChange            func(Status)
	InstallTargetPath   string
	Drain               *DrainHooks
	OnRestart           func(RestartRequest)
	SkipCodesignVerify  bool
	ExpectedBundleID    string
	ExpectedTeamID      string
	CodesignRequirement string
	AllowPrivateHosts   bool
	RestartGrace        time.Duration
}

type persistedConfig struct {
	AutoCheck       bool   `json:"autoCheck"`
	AutoFollowPeers *bool  `json:"autoFollowPeers,omitempty"`
	Interval        string `json:"interval"`
	Channel         string `json:"channel"`
	Proxy           string `json:"proxy,omitempty"`
}

type persistedState struct {
	Config        persistedConfig `json:"config"`
	ETag          string          `json:"etag,omitempty"`
	ETagChannel   string          `json:"etagChannel,omitempty"`
	Latest        *ReleaseInfo    `json:"latest,omitempty"`
	LatestChannel string          `json:"latestChannel,omitempty"`
	CheckedAt     string          `json:"checkedAt,omitempty"`
}

func DefaultConfig() Config {
	return Config{
		AutoCheck:       true,
		AutoFollowPeers: true,
		Interval:        DefaultInterval,
		Channel:         ChannelStable,
	}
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
	if iv == "" {
		iv = DefaultInterval
	}
	if _, ok := IntervalDuration(iv); !ok {
		return Config{}, fmt.Errorf("invalid update interval %q (expected 30m, 1h, 6h, or 24h)", cfg.Interval)
	}
	ch := strings.ToLower(strings.TrimSpace(cfg.Channel))
	if ch == "" {
		ch = ChannelStable
	}
	if ch != ChannelStable && ch != ChannelPrerelease {
		return Config{}, fmt.Errorf("invalid update channel %q (expected stable or prerelease)", cfg.Channel)
	}
	proxy, err := ValidateProxyURL(cfg.Proxy)
	if err != nil {
		return Config{}, err
	}
	return Config{
		AutoCheck:       cfg.AutoCheck,
		AutoFollowPeers: cfg.AutoFollowPeers,
		Interval:        iv,
		Channel:         ch,
		Proxy:           proxy,
	}, nil
}

type inflightCheck struct {
	key    string
	done   chan struct{}
	result Status
	err    error
}

type Manager struct {
	statePath          string
	currentVersion     string
	checker            *Checker
	initialDelay       time.Duration
	onChange           func(Status)
	installTargetPath  string
	drainHooks         *DrainHooks
	onRestart          func(RestartRequest)
	skipCodesignVerify bool
	codesignPolicy     codesignPolicy
	restartGrace       time.Duration

	mu            sync.Mutex
	inFlight      *inflightCheck
	cfg           Config
	etag          string
	etagCh        string
	latest        *ReleaseInfo
	latestCh      string
	checked       string
	state         string
	errMsg        string
	errCode       string
	installTarget InstallTarget
	targetVer     string
	sourcePeer    string
	localSource   bool
	progress      int
	drain         *DrainStatus
	applyID       uint64
	applyCancel   context.CancelFunc
	applyDone     chan struct{}
	applyErr      error
	peerFailures  map[string]peerFailureRecord

	bundleMu    sync.Mutex
	bundleCache map[string]cachedSelfBundle

	wakeCh chan struct{}
	wg     sync.WaitGroup
}

func NewManager(opts Options) *Manager {
	initDelay := opts.InitialDelay
	if initDelay <= 0 {
		initDelay = defaultInitWait
	}
	restartGrace := opts.RestartGrace
	if restartGrace <= 0 {
		restartGrace = restartNotifyGrace
	}
	statePath := ""
	if strings.TrimSpace(opts.StateDir) != "" {
		statePath = filepath.Join(opts.StateDir, "update.json")
	}
	ver := strings.TrimSpace(opts.CurrentVersion)
	if ver == "" {
		ver = "0.1.0"
	}
	target := DetectInstallTarget(opts.InstallTargetPath)
	if target.Supported && target.Kind == InstallKindBinary {
		CleanupStaleBackup(target.Path)
	}
	m := &Manager{
		statePath:      statePath,
		currentVersion: ver,
		checker: &Checker{
			Repo:              opts.Repo,
			ManifestURL:       opts.ManifestURL,
			WebBase:           opts.WebBase,
			APIBase:           opts.APIBase,
			CurrentVersion:    ver,
			AllowPrivateHosts: opts.AllowPrivateHosts,
		},
		initialDelay:       initDelay,
		onChange:           opts.OnChange,
		installTargetPath:  opts.InstallTargetPath,
		drainHooks:         opts.Drain,
		onRestart:          opts.OnRestart,
		skipCodesignVerify: opts.SkipCodesignVerify,
		codesignPolicy: codesignPolicy{
			BundleID:    strings.TrimSpace(opts.ExpectedBundleID),
			TeamID:      strings.TrimSpace(opts.ExpectedTeamID),
			Requirement: strings.TrimSpace(opts.CodesignRequirement),
		},
		restartGrace:  restartGrace,
		cfg:           DefaultConfig(),
		state:         StateIdle,
		installTarget: target,
		wakeCh:        make(chan struct{}, 1),
	}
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
	loadedCfg := Config{
		AutoCheck:       ps.Config.AutoCheck,
		AutoFollowPeers: true,
		Interval:        ps.Config.Interval,
		Channel:         ps.Config.Channel,
		Proxy:           ps.Config.Proxy,
	}
	if ps.Config.AutoFollowPeers != nil {
		loadedCfg.AutoFollowPeers = *ps.Config.AutoFollowPeers
	}
	if norm, err := ValidateConfig(loadedCfg); err == nil {
		m.cfg = norm
	}
	m.etag = strings.TrimSpace(ps.ETag)
	m.etagCh = strings.TrimSpace(ps.ETagChannel)
	m.latest = ps.Latest
	m.latestCh = strings.TrimSpace(ps.LatestChannel)
	if m.latest != nil && m.latestCh == "" {
		if m.etagCh != "" {
			m.latestCh = m.etagCh
		} else {
			m.latestCh = m.cfg.Channel
		}
	}
	m.checked = strings.TrimSpace(ps.CheckedAt)
	if m.latest != nil {
		if IsNewer(m.latest.Version, m.currentVersion) {
			m.state = StateAvailable
		} else {
			m.state = StateUpToDate
		}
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
	autoFollow := m.cfg.AutoFollowPeers
	ps := persistedState{
		Config: persistedConfig{
			AutoCheck:       m.cfg.AutoCheck,
			AutoFollowPeers: &autoFollow,
			Interval:        m.cfg.Interval,
			Channel:         m.cfg.Channel,
			Proxy:           m.cfg.Proxy,
		},
		ETag:          m.etag,
		ETagChannel:   m.etagCh,
		Latest:        latestCopy,
		LatestChannel: m.latestCh,
		CheckedAt:     m.checked,
	}
	raw, err := json.MarshalIndent(ps, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp, err := os.CreateTemp(dir, ".update-*.json.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	committed := false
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

func (m *Manager) snapshotLocked() Status {
	var latestCopy *ReleaseInfo
	hasUpdate := false
	if m.latest != nil {
		cp := *m.latest
		latestCopy = &cp
		hasUpdate = IsNewer(cp.Version, m.currentVersion)
	}
	st := m.state
	if st == "" {
		st = StateIdle
	}
	if st == StateUpToDate && hasUpdate {
		st = StateAvailable
	} else if st == StateAvailable && !hasUpdate {
		st = StateUpToDate
	}
	var drainCopy *DrainStatus
	if m.drain != nil {
		d := *m.drain
		drainCopy = &d
	}
	return Status{
		CurrentVersion:      m.currentVersion,
		State:               st,
		HasUpdate:           hasUpdate,
		Latest:              latestCopy,
		CheckedAt:           m.checked,
		Error:               m.errMsg,
		ErrorCode:           m.errCode,
		Config:              m.cfg,
		SelfUpdateSupported: m.installTarget.Supported,
		SelfUpdateReason:    m.installTarget.Reason,
		InstallKind:         m.installTarget.Kind,
		TargetVersion:       m.targetVer,
		SourcePeer:          m.sourcePeer,
		LocalSource:         m.localSource,
		Progress:            m.progress,
		Drain:               drainCopy,
	}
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
	target := DetectInstallTarget(m.installTargetPath)
	m.mu.Lock()
	m.installTarget = target
	m.mu.Unlock()
	return target
}

func (m *Manager) UpdateConfig(patch ConfigPatch) (Status, error) {
	m.mu.Lock()
	next := m.cfg
	if patch.AutoCheck != nil {
		next.AutoCheck = *patch.AutoCheck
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

	channelChanged := validated.Channel != m.cfg.Channel
	autoFollowChanged := validated.AutoFollowPeers != m.cfg.AutoFollowPeers
	scheduleChanged := validated.AutoCheck != m.cfg.AutoCheck || validated.Interval != m.cfg.Interval || channelChanged
	m.cfg = validated
	if channelChanged || autoFollowChanged {
		m.peerFailures = nil
	}
	if channelChanged {
		m.etag = ""
		m.etagCh = ""
		m.latest = nil
		m.latestCh = ""
		m.checked = ""
		m.errMsg = ""
		m.errCode = ""
		m.state = StateIdle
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
	var ch, proxy, key string
	var cachedETag string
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
		isChannelOverride = ch != m.cfg.Channel
		key = ch + "\x00" + proxy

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
		m.inFlight = call
		cachedETag = ""
		cachedLatest = nil
		if !isChannelOverride && m.etagCh == ch && m.latestCh == ch && m.latest != nil {
			cachedETag = m.etag
			cp := *m.latest
			cachedLatest = &cp
		}
		var checkingSnap Status
		if !isChannelOverride {
			m.state = StateChecking
			m.errMsg = ""
			m.errCode = ""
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
	now := time.Now().UTC().Format(time.RFC3339)
	applying := IsApplyingState(m.state)
	channelOverride := ch != m.cfg.Channel

	var snap Status
	if channelOverride {
		snap = m.snapshotLocked()
		snap.CheckedAt = now
		if err != nil {
			snap.State = StateError
			snap.Error = err.Error()
			snap.ErrorCode = ErrorCodeOf(err)
			if snap.ErrorCode == "" {
				snap.ErrorCode = ErrCodeNetwork
			}
			snap.Latest = nil
			snap.HasUpdate = false
		} else {
			snap.Error = ""
			snap.ErrorCode = ""
			if info != nil {
				cp := *info
				snap.Latest = &cp
				snap.HasUpdate = IsNewer(cp.Version, m.currentVersion)
				if snap.HasUpdate {
					snap.State = StateAvailable
				} else {
					snap.State = StateUpToDate
				}
			} else {
				snap.Latest = nil
				snap.HasUpdate = false
				snap.State = StateUpToDate
			}
		}
	} else {
		if err != nil {
			if !applying {
				m.state = StateError
				m.errMsg = err.Error()
				m.errCode = ErrorCodeOf(err)
				if m.errCode == "" {
					m.errCode = ErrCodeNetwork
				}
			}
			m.checked = now
		} else {
			m.checked = now
			m.latest = info
			m.latestCh = ch
			m.etag = etag
			m.etagCh = ch
			if !applying {
				m.errMsg = ""
				m.errCode = ""
				if info != nil && IsNewer(info.Version, m.currentVersion) {
					m.state = StateAvailable
				} else {
					m.state = StateUpToDate
				}
			}
			_ = m.saveLocked()
		}
		snap = m.snapshotLocked()
	}

	call.result = snap
	call.err = err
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

func (m *Manager) Wait() {
	m.wg.Wait()
}

func (m *Manager) runLoop(ctx context.Context) {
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
			_ = m.CheckNow(cctx, "", "")
			cancel()
			waitFor = m.nextWaitDuration()
			if waitFor == 0 {
				waitFor = 6 * time.Hour
			}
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

func (m *Manager) nextWaitDuration() time.Duration {
	m.mu.Lock()
	cfg := m.cfg
	checkedStr := m.checked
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
