package desktop

import (
	"cmp"
	"strings"
	"sync"
	"time"
)

type TransportClass string

const TransportLAN, TransportTailscale, TransportTailcat, TransportWAN, TransportCellular TransportClass = "lan", "tailscale", "tailcat", "wan", "cellular"

func TransportRank(t TransportClass) int {
	switch t {
	case TransportCellular:
		return 0
	case TransportTailcat:
		return 1
	case TransportWAN:
		return 2
	case TransportTailscale:
		return 3
	case TransportLAN:
		return 4
	default:
		return 2
	}
}
func ParseTransportClass(raw string) (TransportClass, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(TransportLAN):
		return TransportLAN, true
	case string(TransportTailscale):
		return TransportTailscale, true
	case string(TransportTailcat):
		return TransportTailcat, true
	case string(TransportWAN):
		return TransportWAN, true
	case string(TransportCellular):
		return TransportCellular, true
	default:
		return "", false
	}
}
func MinTransportClass(a, b TransportClass) TransportClass {
	if a == "" {
		return b
	}
	return zzPick(b == "" || TransportRank(a) <= TransportRank(b), a, b)
}
func PresetBitrateBounds(preset string) (floorKbps, initialKbps, ceilingKbps int) {
	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "ultra":
		return 10000, 30000, 50000
	case "high":
		return 3500, 14000, 25000
	case "medium":
		return 1200, 4500, 9000
	case "low":
		return 450, 1800, 3500
	case "preview":
		return 250, 600, 1000
	default:
		return 1200, 4500, 9000
	}
}
func PresetBitrateBoundsForTransport(preset string, transport TransportClass) (floorKbps, initialKbps, ceilingKbps int) {
	floorKbps, initialKbps, ceilingKbps = PresetBitrateBounds(preset)
	if transport == TransportCellular {
		switch strings.ToLower(strings.TrimSpace(preset)) {
		case "ultra":
			return 8000, 18000, 25000
		case "low":
			floorKbps = 300
		}
	}
	return floorKbps, initialKbps, ceilingKbps
}
func InitialAutoProfile(transport TransportClass, maxViewportDim int) (preset string, initialKbps int, maxPreset string, maxCeilingKbps int) {
	switch transport {
	case TransportCellular:
		if maxViewportDim > 0 && maxViewportDim <= 1080 {
			return "high", 5000, "high", 16000
		}
		return "high", 6000, "ultra", 24000
	case TransportTailcat:
		if maxViewportDim > 0 && maxViewportDim <= 1080 {
			return "high", 5500, "high", 18000
		}
		return "high", 6500, "ultra", 25000
	case TransportLAN:
		if maxViewportDim == 0 || maxViewportDim > 2560 {
			return "high", 16000, "ultra", 50000
		}
		if maxViewportDim > 1920 {
			return "high", 16000, "ultra", 40000
		}
		return "high", 14000, "high", 22000
	case TransportTailscale:
		if maxViewportDim > 0 && maxViewportDim <= 1080 {
			return "high", 8000, "high", 20000
		}
		return "high", 12000, "ultra", 35000
	case TransportWAN:
		if maxViewportDim > 0 && maxViewportDim <= 1080 {
			return "high", 6500, "high", 18000
		}
		return "high", 8000, "ultra", 30000
	default:
		return "high", 8000, "ultra", 30000
	}
}

type QoSOptions struct {
	RequestedPreset    string
	Transport          TransportClass
	MaxViewportDim     int
	Now                func() time.Time
	ExtremeNetworkMode bool
}
type QoSFeedback struct {
	RTTMs         float64 `json:"rttMs"`
	DecodeMs      float64 `json:"decodeMs"`
	DecodedFPS    float64 `json:"decodedFps"`
	DroppedFrames int     `json:"droppedFrames"`
	QueueDepth    int     `json:"queueDepth"`
	LossRate      float64 `json:"lossRate,omitempty"`
	QueueDelayMs  float64 `json:"queueDelayMs,omitempty"`
	AvailableKbps int     `json:"availableKbps,omitempty"`
}
type QoSAction struct {
	BitrateChanged  bool
	NewBitrateKbps  int
	PresetChanged   bool
	NewPreset       string
	TargetFPS       int
	CompactIDR      bool
	ExtremeMode     bool
	Reason          string
	PrevPreset      string
	PrevBitrateKbps int
	RTTMs           float64
	RTTInflationMs  float64
	DropRatio       float64
	QueueDepth      int
	IdleResume      bool
}

const (
	qosBackoffMinGap       = 1500 * time.Millisecond
	qosSevereBackoffMinGap = 800 * time.Millisecond
	qosEWMAHoldDuration    = 1500 * time.Millisecond
	qosFloorStepDownHold   = 4 * time.Second
	qosSevereStepDownHold  = 2 * time.Second
	qosRampInterval            = 2 * time.Second
	qosLANRecoveryRampInterval = 1 * time.Second
	qosPresetUpHoldLAN         = 2 * time.Second
	qosPresetUpHoldWAN         = 3500 * time.Millisecond
	qosSlowWriteThreshold      = 100 * time.Millisecond
	qosCatastrophicWrite       = 800 * time.Millisecond
	qosHealthyWriteMax         = 50 * time.Millisecond
	qosIdleThreshold           = 5 * time.Second
	qosIdleResumeGrace         = 1500 * time.Millisecond
	qosStartupRTTGrace         = 1500 * time.Millisecond
	qosMinRTTBucketWindow      = 30 * time.Second
	qosMinRTTDecayWindow       = 60 * time.Second
	qosEWMAAlpha           = 0.25
	qosEWMACongestedMs     = 80.0
	qosEWMAHealthyMs       = 35.0
	qosSlowWritesForAction = 3
	qosSevereRTTMs         = 500.0
	qosActiveFrameMinBytes = 1536
)

type QoSController struct {
	mu                                                                                                        sync.Mutex
	nowFn                                                                                                     func() time.Time
	transport                                                                                                 TransportClass
	maxViewportDim                                                                                            int
	sourceMaxDim                                                                                              int
	autoMode                                                                                                  bool
	curPreset, maxPreset                                                                                      string
	maxCeilingKbps, curBitrateKbps                                                                            int
	framesWritten                                                                                             uint64
	ewmaInit                                                                                                  bool
	ewmaWriteMs                                                                                               float64
	consecutiveSlow                                                                                           int
	minRTTMs                                                                                                  float64
	minRTTAt                                                                                                  time.Time
	minRTTBucketStart                                                                                         time.Time
	curMinRTTMs                                                                                               float64
	prevMinRTTMs                                                                                              float64
	lastRTTMs                                                                                                 float64
	rttGradientMs                                                                                             float64
	extremeEnabled                                                                                            bool
	extremeActive                                                                                             bool
	windowStart                                                                                               time.Time
	windowBytes                                                                                               int64
	windowFrames                                                                                              int
	recentWindowFrames                                                                                        int
	recentActualKbps                                                                                          int
	lastActiveWriteAt, idleResumeUntil, startupGraceUntil                                                     time.Time
	ewmaHighSince, healthySince, atFloorSince, lastBackoffAt, lastRampAt, lastPresetChangeAt, lastClientBadAt time.Time
}

func NewQoSController(opts QoSOptions) *QoSController {
	nowFn := opts.Now
	zzSet(nowFn == nil, &nowFn, time.Now)
	transport := opts.Transport
	transport = cmp.Or(transport, TransportWAN)
	c := &QoSController{nowFn: nowFn, transport: transport, maxViewportDim: opts.MaxViewportDim, extremeEnabled: opts.ExtremeNetworkMode}
	c.applyProfileLocked(opts.RequestedPreset, opts.MaxViewportDim, nowFn())
	return c
}

// IsExtremeMode reports whether the controller is currently operating in the
// ultra-lean extreme-network survival profile.
func (c *QoSController) IsExtremeMode() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.extremeActive
}
func (c *QoSController) now() time.Time { return c.nowFn() }
func (c *QoSController) applyProfileLocked(requestedPreset string, maxViewportDim int, now time.Time) {
	if maxViewportDim > 0 {
		c.maxViewportDim = maxViewportDim
	}
	if want := strings.ToLower(strings.TrimSpace(requestedPreset)); want == "" || want == "auto" {
		c.autoMode = true
		p, initKbps, maxP, maxCeil := InitialAutoProfile(c.transport, c.maxViewportDim)
		c.curPreset, c.curBitrateKbps, c.maxPreset, c.maxCeilingKbps = p, initKbps, maxP, maxCeil
	} else {
		c.autoMode = false
		resolved, _ := ResolveVideoPreset(want)
		_, initKbps, ceilKbps := PresetBitrateBoundsForTransport(resolved, c.transport)
		c.curPreset, c.maxPreset, c.curBitrateKbps, c.maxCeilingKbps = resolved, resolved, initKbps, ceilKbps
	}
	c.ewmaInit, c.ewmaWriteMs, c.consecutiveSlow, c.ewmaHighSince, c.atFloorSince, c.healthySince, c.lastRampAt, c.lastPresetChangeAt, c.idleResumeUntil, c.startupGraceUntil = false, 0, 0, time.Time{}, time.Time{}, now, now, now, time.Time{}, now.Add(qosStartupRTTGrace)
}
func (c *QoSController) tierBoundsLocked() (floorKbps, initKbps, ceilKbps int) {
	floorKbps, initKbps, ceilKbps = PresetBitrateBoundsForTransport(c.curPreset, c.transport)
	zzSet(c.maxCeilingKbps > 0 && ceilKbps > c.maxCeilingKbps, &ceilKbps, c.maxCeilingKbps)
	initKbps, floorKbps = min(initKbps, ceilKbps), min(floorKbps, ceilKbps)
	return floorKbps, initKbps, ceilKbps
}
func (c *QoSController) CurrentPreset() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.curPreset
}
func (c *QoSController) CurrentBitrateKbps() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.curBitrateKbps
}
func (c *QoSController) MinRTTMs() float64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.minRTTMs
}
func (c *QoSController) Transport() TransportClass {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.transport
}
func (c *QoSController) IsAuto() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.autoMode
}
func (c *QoSController) SetSourceMaxDim(maxDim int) {
	if maxDim <= 0 {
		return
	}
	c.mu.Lock()
	c.sourceMaxDim = maxDim
	c.mu.Unlock()
}
func (c *QoSController) SetProfile(requestedPreset string, maxViewportDim int) QoSAction {
	c.mu.Lock()
	defer c.mu.Unlock()
	prevPreset, prevBitrate := c.curPreset, c.curBitrateKbps
	c.applyProfileLocked(requestedPreset, maxViewportDim, c.now())
	return QoSAction{
		PresetChanged:   c.curPreset != prevPreset,
		NewPreset:       c.curPreset,
		BitrateChanged:  c.curBitrateKbps != prevBitrate,
		NewBitrateKbps:  c.curBitrateKbps,
		Reason:          "profile",
		PrevPreset:      prevPreset,
		PrevBitrateKbps: prevBitrate,
	}
}
// OnInputActivity wakes QoS state immediately when HID mouse/scroll/key input
// arrives after an idle pause, clearing stale write EWMA and arming a brief
// resume grace window so the burst of 60fps wake frames is never misread as
// congestion.
func (c *QoSController) OnInputActivity() QoSAction {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	wasIdle := !c.lastActiveWriteAt.IsZero() && now.Sub(c.lastActiveWriteAt) >= qosIdleThreshold
	c.lastActiveWriteAt = now
	if !wasIdle {
		return QoSAction{}
	}
	c.ewmaInit, c.ewmaWriteMs, c.consecutiveSlow, c.ewmaHighSince = false, 0, 0, time.Time{}
	c.idleResumeUntil = now.Add(qosIdleResumeGrace)
	if c.healthySince.IsZero() {
		c.healthySince = now
	}
	return QoSAction{
		NewPreset:       c.curPreset,
		NewBitrateKbps:  c.curBitrateKbps,
		PrevPreset:      c.curPreset,
		PrevBitrateKbps: c.curBitrateKbps,
		Reason:          "hid_input_wake",
		IdleResume:      true,
	}
}
func (c *QoSController) OnFrameWrite(writeDur time.Duration, isKey bool, frameBytes int) QoSAction {
	return c.OnFrameWriteEx(writeDur, isKey, frameBytes, false)
}
func (c *QoSController) OnFrameWriteEx(writeDur time.Duration, isKey bool, frameBytes int, idleHeartbeat bool) QoSAction {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	c.framesWritten++
	if !idleHeartbeat {
		if c.windowStart.IsZero() || now.Sub(c.windowStart) >= qosIdleThreshold {
			c.windowStart, c.windowBytes, c.windowFrames, c.recentWindowFrames, c.recentActualKbps = now, int64(max(0, frameBytes)), 1, 0, 0
		} else {
			c.windowBytes += int64(max(0, frameBytes))
			c.windowFrames++
			if elapsed := now.Sub(c.windowStart); elapsed >= time.Second {
				c.recentActualKbps = int((c.windowBytes * 8) / elapsed.Milliseconds())
				c.recentWindowFrames = c.windowFrames
				c.windowStart, c.windowBytes, c.windowFrames = now, 0, 0
			}
		}
	}
	motionFrame := !idleHeartbeat && !isKey && frameBytes >= qosActiveFrameMinBytes
	if c.framesWritten == 1 {
		if c.healthySince.IsZero() {
			c.healthySince = now
		}
		if c.startupGraceUntil.Before(now.Add(qosStartupRTTGrace)) {
			c.startupGraceUntil = now.Add(qosStartupRTTGrace)
		}
		if motionFrame {
			c.lastActiveWriteAt = now
		}
		return QoSAction{}
	}
	resumedFromIdle := motionFrame && !c.lastActiveWriteAt.IsZero() && now.Sub(c.lastActiveWriteAt) >= qosIdleThreshold
	if motionFrame {
		c.lastActiveWriteAt = now
	}
	if resumedFromIdle {
		c.ewmaInit, c.ewmaWriteMs, c.consecutiveSlow, c.ewmaHighSince = false, 0, 0, time.Time{}
		c.idleResumeUntil = now.Add(qosIdleResumeGrace)
		c.healthySince = now
		if c.transport != TransportLAN {
			floorKbps, _, _ := c.tierBoundsLocked()
			_, initAutoKbps, _, _ := InitialAutoProfile(c.transport, c.maxViewportDim)
			softCap := max(floorKbps, initAutoKbps)
			if softTarget := (c.curBitrateKbps * 65) / 100; softTarget > softCap {
				softCap = softTarget
			}
			if c.curBitrateKbps > softCap {
				prevBitrate := c.curBitrateKbps
				c.curBitrateKbps = softCap
				c.lastRampAt = now
				return QoSAction{
					BitrateChanged:  true,
					NewBitrateKbps:  c.curBitrateKbps,
					NewPreset:       c.curPreset,
					Reason:          "idle_resume_soft_cap",
					PrevPreset:      c.curPreset,
					PrevBitrateKbps: prevBitrate,
					IdleResume:      true,
				}
			}
		}
		if writeDur >= qosCatastrophicWrite {
			act := c.applyBackoffLocked(now, true, "catastrophic_write_backoff")
			act.IdleResume = true
			return act
		}
		return QoSAction{}
	}
	if durMs := float64(writeDur) / float64(time.Millisecond); !c.ewmaInit {
		c.ewmaWriteMs, c.ewmaInit = durMs, true
	} else {
		c.ewmaWriteMs = (1.0-qosEWMAAlpha)*c.ewmaWriteMs + qosEWMAAlpha*durMs
	}
	inResumeGrace := !c.idleResumeUntil.IsZero() && now.Before(c.idleResumeUntil)
	if writeDur > qosSlowWriteThreshold {
		if !inResumeGrace {
			c.consecutiveSlow++
		}
	} else if writeDur <= 60*time.Millisecond {
		c.consecutiveSlow = 0
	}
	if c.ewmaWriteMs > qosEWMACongestedMs && !inResumeGrace {
		if c.ewmaHighSince.IsZero() {
			c.ewmaHighSince = now
		}
	} else {
		c.ewmaHighSince = time.Time{}
	}
	ewmaSustained, burstSlow := !c.ewmaHighSince.IsZero() && now.Sub(c.ewmaHighSince) >= qosEWMAHoldDuration, c.consecutiveSlow >= qosSlowWritesForAction
	if catastrophic := writeDur >= qosCatastrophicWrite; ewmaSustained || burstSlow || catastrophic {
		reason := "write_ewma_backoff"
		if catastrophic {
			reason = "catastrophic_write_backoff"
		} else if burstSlow {
			reason = "burst_slow_write_backoff"
		}
		return c.applyBackoffLocked(now, catastrophic, reason)
	}
	if !motionFrame {
		return QoSAction{}
	}
	if writeDur <= qosHealthyWriteMax && c.ewmaWriteMs < qosEWMAHealthyMs {
		if c.lastClientBadAt.IsZero() || now.Sub(c.lastClientBadAt) >= qosRampInterval {
			c.atFloorSince = time.Time{}
			if c.healthySince.IsZero() {
				c.healthySince = now
			}
			return c.maybeRampUpLocked(now, "healthy_write_ramp")
		}
	} else if writeDur > 80*time.Millisecond {
		c.healthySince = now
	}
	return QoSAction{}
}
func (c *QoSController) isBelowInitialAutoPresetLocked() (string, int, bool) {
	if !c.autoMode {
		return "", 0, false
	}
	initPreset, initKbps, _, _ := InitialAutoProfile(c.transport, c.maxViewportDim)
	return initPreset, initKbps, PresetRank(c.curPreset) < PresetRank(initPreset)
}
func (c *QoSController) isBelowInitialAutoBitrateLocked() (int, bool) {
	if !c.autoMode {
		return 0, false
	}
	initPreset, initKbps, _, _ := InitialAutoProfile(c.transport, c.maxViewportDim)
	return initKbps, c.curPreset == initPreset && initKbps > 0 && c.curBitrateKbps < initKbps
}
func (c *QoSController) updateMinRTTLocked(now time.Time, rttMs float64) {
	if rttMs <= 0 {
		return
	}
	if c.minRTTBucketStart.IsZero() {
		c.minRTTBucketStart = now
		c.curMinRTTMs = rttMs
		c.prevMinRTTMs = 0
	} else if elapsed := now.Sub(c.minRTTBucketStart); elapsed >= 2*qosMinRTTBucketWindow {
		c.minRTTBucketStart = now
		c.prevMinRTTMs = 0
		c.curMinRTTMs = rttMs
	} else if elapsed >= qosMinRTTBucketWindow {
		c.minRTTBucketStart = now
		c.prevMinRTTMs = c.curMinRTTMs
		c.curMinRTTMs = rttMs
	} else if c.curMinRTTMs <= 0 || rttMs < c.curMinRTTMs {
		c.curMinRTTMs = rttMs
	}
	switch {
	case c.prevMinRTTMs > 0 && c.curMinRTTMs > 0:
		c.minRTTMs = min(c.prevMinRTTMs, c.curMinRTTMs)
	case c.curMinRTTMs > 0:
		c.minRTTMs = c.curMinRTTMs
	default:
		c.minRTTMs = c.prevMinRTTMs
	}
	c.minRTTAt = now
}
func (c *QoSController) hasSufficientLoadToRampLocked(now time.Time) bool {
	if c.framesWritten == 0 {
		return true
	}
	if c.lastActiveWriteAt.IsZero() || now.Sub(c.lastActiveWriteAt) > qosIdleThreshold {
		return false
	}
	if c.recentWindowFrames >= 8 && c.recentActualKbps > 0 {
		minDemand := max(600, (c.curBitrateKbps*30)/100)
		if c.recentActualKbps < minDemand {
			return false
		}
	}
	return true
}
func (c *QoSController) OnClientFeedback(fb QoSFeedback) QoSAction {
	c.mu.Lock()
	defer c.mu.Unlock()
	now, total, dropRatio := c.now(), fb.DecodedFPS+float64(fb.DroppedFrames), 0.0
	if fb.DroppedFrames > 0 {
		if total > 0 {
			dropRatio = float64(fb.DroppedFrames) / total
		} else {
			dropRatio = 1.0
		}
	}
	congestedRTT, healthyRTT, inflationThreshold, minCongestedRTT := 350.0, 180.0, 120.0, 180.0
	if c.transport == TransportLAN {
		congestedRTT, healthyRTT, inflationThreshold, minCongestedRTT = 200.0, 80.0, 60.0, 80.0
	}
	// Ignore pure RTT spikes during the initial session startup grace window
	// (when cold handshake / first-IDR serialization latency inflates the first
	// ping RTT) without suppressing real packet loss, queue buildup, or BWE caps,
	// and without letting the startup spike pollute minRTTMs/lastRTTMs.
	inStartupGrace := !c.startupGraceUntil.IsZero() && now.Before(c.startupGraceUntil)
	if inStartupGrace && fb.RTTMs > congestedRTT &&
		dropRatio <= 0.05 && fb.QueueDepth < 4 &&
		fb.LossRate < ExtremeLossThreshold && fb.QueueDelayMs < ExtremeQueueDelayMs &&
		(fb.AvailableKbps <= 0 || fb.AvailableKbps >= c.curBitrateKbps) {
		return QoSAction{}
	}
	if fb.RTTMs > 0 {
		if c.lastRTTMs > 0 {
			grad := fb.RTTMs - c.lastRTTMs
			c.rttGradientMs = 0.5*c.rttGradientMs + 0.5*grad
		}
		c.lastRTTMs = fb.RTTMs
		c.updateMinRTTLocked(now, fb.RTTMs)
	}
	if c.isExtremeFeedbackLocked(fb, c.rttGradientMs) || (fb.DecodedFPS <= 5 && (dropRatio >= 0.50 || fb.RTTMs >= 400.0)) {
		prevPreset, prevBitrate := c.curPreset, c.curBitrateKbps
		act := c.applyExtremeBackoffLocked(now, fb, c.rttGradientMs)
		if act.PresetChanged || act.BitrateChanged {
			rttInf := 0.0
			if fb.RTTMs > 0 && c.minRTTMs > 0 && fb.RTTMs > c.minRTTMs {
				rttInf = fb.RTTMs - c.minRTTMs
			}
			act.Reason = "extreme_fast_aimd"
			act.PrevPreset = prevPreset
			act.PrevBitrateKbps = prevBitrate
			act.RTTMs = fb.RTTMs
			act.RTTInflationMs = rttInf
			act.DropRatio = max(dropRatio, fb.LossRate)
			act.QueueDepth = fb.QueueDepth
		}
		return act
	}
	if c.extremeActive {
		prevPreset, prevBitrate := c.curPreset, c.curBitrateKbps
		if act := c.maybeExtremeRampUpLocked(now, fb); act.PresetChanged || act.BitrateChanged {
			rttInf := 0.0
			if fb.RTTMs > 0 && c.minRTTMs > 0 && fb.RTTMs > c.minRTTMs {
				rttInf = fb.RTTMs - c.minRTTMs
			}
			act.Reason = "extreme_smooth_probe"
			act.PrevPreset = prevPreset
			act.PrevBitrateKbps = prevBitrate
			act.RTTMs = fb.RTTMs
			act.RTTInflationMs = rttInf
			act.DropRatio = dropRatio
			act.QueueDepth = fb.QueueDepth
			return act
		}
	}
	rttInflation := 0.0
	if fb.RTTMs > 0 && c.minRTTMs > 0 && fb.RTTMs > c.minRTTMs {
		rttInflation = fb.RTTMs - c.minRTTMs
	}
	rttCongested := fb.RTTMs > congestedRTT || (c.minRTTMs > 0 && rttInflation >= inflationThreshold && fb.RTTMs >= minCongestedRTT)
	if congested := dropRatio > 0.05 || fb.QueueDepth >= 4 || rttCongested; congested {
		severe := fb.RTTMs >= qosSevereRTTMs || dropRatio >= 0.35 || fb.QueueDepth >= 6
		c.lastClientBadAt, c.healthySince = now, now
		reason := "client_congestion_backoff"
		if severe {
			reason = "client_severe_congestion_backoff"
		}
		act := c.applyBackoffLocked(now, severe, reason)
		act.RTTMs = fb.RTTMs
		act.RTTInflationMs = rttInflation
		act.DropRatio = dropRatio
		act.QueueDepth = fb.QueueDepth
		return act
	}
	_, _, recoveringPreset := c.isBelowInitialAutoPresetLocked()
	_, recoveringBitrate := c.isBelowInitialAutoBitrateLocked()
	hasActiveContent := fb.DecodedFPS >= 5 && (recoveringPreset || recoveringBitrate || c.hasSufficientLoadToRampLocked(now))
	rttHealthy := fb.RTTMs <= 0 || fb.RTTMs < healthyRTT || (c.minRTTMs > 0 && rttInflation < 45.0 && fb.RTTMs < 280.0)
	if healthy := hasActiveContent && fb.DroppedFrames == 0 && fb.QueueDepth <= 1 && rttHealthy; healthy {
		c.atFloorSince = time.Time{}
		if c.healthySince.IsZero() {
			c.healthySince = now
		}
		act := c.maybeRampUpLocked(now, "client_healthy_ramp")
		act.RTTMs = fb.RTTMs
		act.RTTInflationMs = rttInflation
		act.DropRatio = dropRatio
		act.QueueDepth = fb.QueueDepth
		return act
	}
	return QoSAction{}
}
func (c *QoSController) OnCongestionSignal() QoSAction {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	prevPreset, prevBitrate := c.curPreset, c.curBitrateKbps
	c.lastClientBadAt, c.healthySince = now, now
	// Sender-side queue overflow (FlagDiscontinuity) is direct evidence that the
	// transport CWND is saturated below the current bitrate/FPS. React fast so
	// lossy high-RTT links converge to a sustainable preset instead of looping
	// in backpressure IDR storms.
	if !c.lastBackoffAt.IsZero() && now.Sub(c.lastBackoffAt) < 400*time.Millisecond {
		return QoSAction{}
	}
	c.lastBackoffAt, c.consecutiveSlow = now, 0
	floorKbps, _, _ := c.tierBoundsLocked()
	if c.curBitrateKbps > floorKbps {
		next := max(c.curBitrateKbps/2, floorKbps)
		if next == floorKbps && c.atFloorSince.IsZero() {
			c.atFloorSince = now
		}
		changed := next != c.curBitrateKbps
		c.curBitrateKbps = next
		return QoSAction{
			BitrateChanged:  changed,
			NewBitrateKbps:  c.curBitrateKbps,
			NewPreset:       c.curPreset,
			Reason:          "congestion_signal",
			PrevPreset:      prevPreset,
			PrevBitrateKbps: prevBitrate,
		}
	}
	if c.atFloorSince.IsZero() {
		c.atFloorSince = now
	}
	if c.autoMode && now.Sub(c.atFloorSince) >= 400*time.Millisecond {
		if nextPreset, ok := StepDownPreset(c.curPreset); ok {
			prevKbps := c.curBitrateKbps
			c.curPreset = nextPreset
			_, initKbps, ceilKbps := c.tierBoundsLocked()
			initKbps = min(initKbps, ceilKbps)
			if prevKbps > 0 && initKbps > prevKbps {
				initKbps = prevKbps
			}
			c.curBitrateKbps, c.atFloorSince, c.ewmaHighSince, c.lastPresetChangeAt = initKbps, time.Time{}, time.Time{}, now
			return QoSAction{
				PresetChanged:   true,
				NewPreset:       nextPreset,
				BitrateChanged:  true,
				NewBitrateKbps:  c.curBitrateKbps,
				Reason:          "congestion_signal_step_down",
				PrevPreset:      prevPreset,
				PrevBitrateKbps: prevBitrate,
			}
		}
	}
	return QoSAction{}
}
func (c *QoSController) applyBackoffLocked(now time.Time, severe bool, reason string) QoSAction {
	if minGap := zzPick(severe, qosSevereBackoffMinGap, qosBackoffMinGap); !c.lastBackoffAt.IsZero() && now.Sub(c.lastBackoffAt) < minGap {
		return QoSAction{}
	}
	prevPreset, prevBitrate := c.curPreset, c.curBitrateKbps
	c.lastBackoffAt, c.healthySince, c.consecutiveSlow = now, now, 0
	if floorKbps, _, _ := c.tierBoundsLocked(); c.curBitrateKbps > floorKbps {
		var next int
		if severe {
			next = c.curBitrateKbps / 2
		} else {
			next = (c.curBitrateKbps * 3) / 4
		}
		next = max(next, floorKbps)
		if next == floorKbps && c.atFloorSince.IsZero() {
			c.atFloorSince = now
		}
		changed := next != c.curBitrateKbps
		c.curBitrateKbps = next
		return QoSAction{
			BitrateChanged:  changed,
			NewBitrateKbps:  c.curBitrateKbps,
			NewPreset:       c.curPreset,
			Reason:          reason,
			PrevPreset:      prevPreset,
			PrevBitrateKbps: prevBitrate,
		}
	}
	if c.atFloorSince.IsZero() {
		c.atFloorSince = now
		return QoSAction{}
	}
	if stepHold := zzPick(severe || c.transport == TransportCellular, qosSevereStepDownHold, qosFloorStepDownHold); c.autoMode && now.Sub(c.atFloorSince) >= stepHold {
		if nextPreset, ok := StepDownPreset(c.curPreset); ok {
			prevKbps := c.curBitrateKbps
			c.curPreset = nextPreset
			_, initKbps, ceilKbps := c.tierBoundsLocked()
			initKbps = min(initKbps, ceilKbps)
			if prevKbps > 0 && initKbps > prevKbps {
				initKbps = prevKbps
			}
			c.curBitrateKbps, c.atFloorSince, c.ewmaHighSince, c.lastPresetChangeAt = initKbps, time.Time{}, time.Time{}, now
			return QoSAction{
				PresetChanged:   true,
				NewPreset:       nextPreset,
				BitrateChanged:  true,
				NewBitrateKbps:  c.curBitrateKbps,
				Reason:          reason + "_step_down",
				PrevPreset:      prevPreset,
				PrevBitrateKbps: prevBitrate,
			}
		}
	}
	return QoSAction{}
}
func (c *QoSController) maybeRampUpLocked(now time.Time, reason string) QoSAction {
	prevPreset, prevBitrate := c.curPreset, c.curBitrateKbps
	initAutoPreset, initAutoKbps, recoveringPreset := c.isBelowInitialAutoPresetLocked()
	if recoveringPreset {
		if hold := zzPick(c.transport == TransportLAN, qosPresetUpHoldLAN, qosPresetUpHoldWAN); now.Sub(c.healthySince) >= hold && (c.lastPresetChangeAt.IsZero() || now.Sub(c.lastPresetChangeAt) >= hold) {
			if nextPreset, ok := StepUpPreset(c.curPreset); ok && PresetRank(nextPreset) <= PresetRank(c.maxPreset) {
				c.curPreset = nextPreset
				_, initKbps, nextCeil := c.tierBoundsLocked()
				if nextPreset == initAutoPreset && initAutoKbps > 0 && initAutoKbps < initKbps {
					initKbps = initAutoKbps
				}
				initKbps = min(initKbps, nextCeil)
				c.curBitrateKbps, c.lastRampAt, c.lastPresetChangeAt, c.healthySince = initKbps, now, now, now
				return QoSAction{
					PresetChanged:   true,
					NewPreset:       nextPreset,
					BitrateChanged:  true,
					NewBitrateKbps:  c.curBitrateKbps,
					Reason:          reason + "_recover_preset",
					PrevPreset:      prevPreset,
					PrevBitrateKbps: prevBitrate,
				}
			}
		}
		return QoSAction{}
	}
	_, recoveringBitrate := c.isBelowInitialAutoBitrateLocked()
	hasLoad := c.hasSufficientLoadToRampLocked(now)
	if !recoveringBitrate && !hasLoad {
		return QoSAction{}
	}
	rampInterval := qosRampInterval
	if recoveringBitrate && c.transport == TransportLAN {
		rampInterval = qosLANRecoveryRampInterval
	}
	if !c.lastRampAt.IsZero() && now.Sub(c.lastRampAt) < rampInterval || now.Sub(c.healthySince) < rampInterval {
		return QoSAction{}
	}
	if _, _, ceilKbps := c.tierBoundsLocked(); c.curBitrateKbps < ceilKbps {
		var next int
		if recoveringBitrate && c.transport == TransportLAN {
			next = (c.curBitrateKbps * 3) / 2
		} else {
			next = (c.curBitrateKbps * 27) / 20
		}
		zzSet(next < c.curBitrateKbps+500, &next, c.curBitrateKbps+500)
		targetCeil := ceilKbps
		if recoveringBitrate && !hasLoad && initAutoKbps > 0 && initAutoKbps < targetCeil {
			targetCeil = initAutoKbps
		}
		next = min(next, targetCeil)
		if next <= c.curBitrateKbps {
			return QoSAction{}
		}
		c.curBitrateKbps, c.lastRampAt = next, now
		return QoSAction{
			BitrateChanged:  true,
			NewBitrateKbps:  next,
			NewPreset:       c.curPreset,
			Reason:          reason,
			PrevPreset:      prevPreset,
			PrevBitrateKbps: prevBitrate,
		}
	}
	if c.autoMode && c.curPreset != c.maxPreset {
		if hold := zzPick(c.transport == TransportLAN, qosPresetUpHoldLAN, qosPresetUpHoldWAN); now.Sub(c.healthySince) >= hold && (c.lastPresetChangeAt.IsZero() || now.Sub(c.lastPresetChangeAt) >= hold) {
			if nextPreset, ok := StepUpPreset(c.curPreset); ok && PresetRank(nextPreset) <= PresetRank(c.maxPreset) {
				_, curCfg := ResolveVideoPreset(c.curPreset)
				_, nextCfg := ResolveVideoPreset(nextPreset)
				if nextCfg.FPS <= curCfg.FPS && c.sourceMaxDim > 0 && c.sourceMaxDim < curCfg.MaxDim {
					return QoSAction{}
				}
				c.curPreset = nextPreset
				_, initKbps, nextCeil := c.tierBoundsLocked()
				if nextPreset == initAutoPreset && initAutoKbps > 0 && initAutoKbps < initKbps {
					initKbps = initAutoKbps
				}
				initKbps = min(initKbps, nextCeil)
				c.curBitrateKbps, c.lastRampAt, c.lastPresetChangeAt, c.healthySince = initKbps, now, now, now
				return QoSAction{
					PresetChanged:   true,
					NewPreset:       nextPreset,
					BitrateChanged:  true,
					NewBitrateKbps:  c.curBitrateKbps,
					Reason:          reason + "_step_up",
					PrevPreset:      prevPreset,
					PrevBitrateKbps: prevBitrate,
				}
			}
		}
	}
	return QoSAction{}
}
