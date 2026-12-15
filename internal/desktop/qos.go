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
		return 5000, 16000, 25000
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
func InitialAutoProfile(transport TransportClass, maxViewportDim int) (preset string, initialKbps int, maxPreset string, maxCeilingKbps int) {
	switch transport {
	case TransportCellular:
		if maxViewportDim > 0 && maxViewportDim <= 1080 {
			return "medium", 2200, "high", 10000
		}
		return "medium", 2800, "high", 12000
	case TransportTailcat:
		if maxViewportDim > 0 && maxViewportDim <= 1080 {
			return "medium", 2400, "high", 9000
		}
		return "medium", 3000, "high", 10000
	case TransportLAN:
		if maxViewportDim == 0 || maxViewportDim > 2560 {
			return "ultra", 30000, "ultra", 50000
		}
		if maxViewportDim > 1920 {
			return "high", 16000, "ultra", 40000
		}
		return "high", 14000, "high", 22000
	case TransportTailscale:
		if maxViewportDim > 0 && maxViewportDim <= 1080 {
			return "medium", 4000, "high", 16000
		}
		return "high", 10000, "ultra", 35000
	case TransportWAN:
		if maxViewportDim > 0 && maxViewportDim <= 1080 {
			return "medium", 3200, "high", 10000
		}
		return "medium", 4000, "high", 14000
	default:
		return "medium", 4000, "high", 14000
	}
}

type QoSOptions struct {
	RequestedPreset string
	Transport       TransportClass
	MaxViewportDim  int
	Now             func() time.Time
}
type QoSFeedback struct {
	RTTMs         float64 `json:"rttMs"`
	DecodeMs      float64 `json:"decodeMs"`
	DecodedFPS    float64 `json:"decodedFps"`
	DroppedFrames int     `json:"droppedFrames"`
	QueueDepth    int     `json:"queueDepth"`
}
type QoSAction struct {
	BitrateChanged bool
	NewBitrateKbps int
	PresetChanged  bool
	NewPreset      string
}

const qosBackoffMinGap, qosSevereBackoffMinGap, qosEWMAHoldDuration, qosFloorStepDownHold, qosSevereStepDownHold, qosRampInterval, qosPresetUpHoldLAN, qosPresetUpHoldWAN, qosSlowWriteThreshold, qosCatastrophicWrite, qosHealthyWriteMax, qosEWMAAlpha = 1500 * time.Millisecond, 800 * time.Millisecond, 1500 * time.Millisecond, 4 * time.Second, 2 * time.Second, 3 * time.Second, 3 * time.Second, 6 * time.Second, 100 * time.Millisecond, 800 * time.Millisecond, 50 * time.Millisecond, 0.25
const qosEWMACongestedMs, qosEWMAHealthyMs, qosSlowWritesForAction, qosSevereRTTMs = 80.0, 35.0, 3, 500.0

type QoSController struct {
	mu                                                                                                        sync.Mutex
	nowFn                                                                                                     func() time.Time
	transport                                                                                                 TransportClass
	maxViewportDim                                                                                            int
	autoMode                                                                                                  bool
	curPreset, maxPreset                                                                                      string
	maxCeilingKbps, curBitrateKbps                                                                            int
	framesWritten                                                                                             uint64
	ewmaInit                                                                                                  bool
	ewmaWriteMs                                                                                               float64
	consecutiveSlow                                                                                           int
	ewmaHighSince, healthySince, atFloorSince, lastBackoffAt, lastRampAt, lastPresetChangeAt, lastClientBadAt time.Time
}

func NewQoSController(opts QoSOptions) *QoSController {
	nowFn := opts.Now
	zzSet(nowFn == nil, &nowFn, time.Now)
	transport := opts.Transport
	transport = cmp.Or(transport, TransportWAN)
	c := &QoSController{nowFn: nowFn, transport: transport, maxViewportDim: opts.MaxViewportDim}
	c.applyProfileLocked(opts.RequestedPreset, opts.MaxViewportDim, nowFn())
	return c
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
		_, initKbps, ceilKbps := PresetBitrateBounds(resolved)
		c.curPreset, c.maxPreset, c.curBitrateKbps, c.maxCeilingKbps = resolved, resolved, initKbps, ceilKbps
	}
	c.ewmaInit, c.ewmaWriteMs, c.consecutiveSlow, c.ewmaHighSince, c.atFloorSince, c.healthySince, c.lastRampAt, c.lastPresetChangeAt = false, 0, 0, time.Time{}, time.Time{}, now, now, now
}
func (c *QoSController) tierBoundsLocked() (floorKbps, initKbps, ceilKbps int) {
	floorKbps, initKbps, ceilKbps = PresetBitrateBounds(c.curPreset)
	zzSet(c.transport == TransportCellular && c.curPreset == "low", &floorKbps, 300)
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
func (c *QoSController) SetProfile(requestedPreset string, maxViewportDim int) QoSAction {
	c.mu.Lock()
	defer c.mu.Unlock()
	prevPreset, prevBitrate := c.curPreset, c.curBitrateKbps
	c.applyProfileLocked(requestedPreset, maxViewportDim, c.now())
	return QoSAction{PresetChanged: c.curPreset != prevPreset, NewPreset: c.curPreset, BitrateChanged: c.curBitrateKbps != prevBitrate, NewBitrateKbps: c.curBitrateKbps}
}
func (c *QoSController) OnFrameWrite(writeDur time.Duration, isKey bool, frameBytes int) QoSAction {
	_ = isKey
	_ = frameBytes
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	c.framesWritten++
	if c.framesWritten == 1 {
		if c.healthySince.IsZero() {
			c.healthySince = now
		}
		return QoSAction{}
	}
	if durMs := float64(writeDur) / float64(time.Millisecond); !c.ewmaInit {
		c.ewmaWriteMs, c.ewmaInit = durMs, true
	} else {
		c.ewmaWriteMs = (1.0-qosEWMAAlpha)*c.ewmaWriteMs + qosEWMAAlpha*durMs
	}
	if writeDur > qosSlowWriteThreshold {
		c.consecutiveSlow++
	} else if writeDur <= 60*time.Millisecond {
		c.consecutiveSlow = 0
	}
	if c.ewmaWriteMs > qosEWMACongestedMs {
		if c.ewmaHighSince.IsZero() {
			c.ewmaHighSince = now
		}
	} else {
		c.ewmaHighSince = time.Time{}
	}
	ewmaSustained, burstSlow := !c.ewmaHighSince.IsZero() && now.Sub(c.ewmaHighSince) >= qosEWMAHoldDuration, c.consecutiveSlow >= qosSlowWritesForAction
	if catastrophic := writeDur >= qosCatastrophicWrite; ewmaSustained || burstSlow || catastrophic {
		return c.applyBackoffLocked(now, catastrophic)
	}
	if writeDur <= qosHealthyWriteMax && c.ewmaWriteMs < qosEWMAHealthyMs {
		if c.lastClientBadAt.IsZero() || now.Sub(c.lastClientBadAt) >= qosRampInterval {
			c.atFloorSince = time.Time{}
			if c.healthySince.IsZero() {
				c.healthySince = now
			}
			return c.maybeRampUpLocked(now)
		}
	} else if writeDur > 80*time.Millisecond {
		c.healthySince = now
	}
	return QoSAction{}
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
	congestedRTT, healthyRTT := 320.0, 160.0
	if c.transport == TransportLAN {
		congestedRTT, healthyRTT = 220.0, 80.0
	}
	if congested := dropRatio > 0.05 || fb.QueueDepth >= 4 || fb.RTTMs > congestedRTT; congested {
		severe := fb.RTTMs >= qosSevereRTTMs || dropRatio >= 0.35 || fb.QueueDepth >= 6
		c.lastClientBadAt, c.healthySince = now, now
		return c.applyBackoffLocked(now, severe)
	}
	if healthy := fb.DroppedFrames == 0 && fb.QueueDepth <= 1 && (fb.RTTMs <= 0 || fb.RTTMs < healthyRTT); healthy {
		c.atFloorSince = time.Time{}
		if c.healthySince.IsZero() {
			c.healthySince = now
		}
		return c.maybeRampUpLocked(now)
	}
	return QoSAction{}
}
func (c *QoSController) OnCongestionSignal() QoSAction {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	c.lastClientBadAt, c.healthySince = now, now
	return c.applyBackoffLocked(now, false)
}
func (c *QoSController) applyBackoffLocked(now time.Time, severe bool) QoSAction {
	if minGap := zzPick(severe, qosSevereBackoffMinGap, qosBackoffMinGap); !c.lastBackoffAt.IsZero() && now.Sub(c.lastBackoffAt) < minGap {
		return QoSAction{}
	}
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
		return QoSAction{BitrateChanged: changed, NewBitrateKbps: c.curBitrateKbps}
	}
	if c.atFloorSince.IsZero() {
		c.atFloorSince = now
		return QoSAction{}
	}
	if stepHold := zzPick(severe || c.transport == TransportCellular, qosSevereStepDownHold, qosFloorStepDownHold); c.autoMode && now.Sub(c.atFloorSince) >= stepHold {
		if nextPreset, ok := StepDownPreset(c.curPreset); ok {
			c.curPreset = nextPreset
			_, initKbps, ceilKbps := c.tierBoundsLocked()
			initKbps = min(initKbps, ceilKbps)
			c.curBitrateKbps, c.atFloorSince, c.ewmaHighSince, c.lastPresetChangeAt = initKbps, time.Time{}, time.Time{}, now
			return QoSAction{PresetChanged: true, NewPreset: nextPreset, BitrateChanged: true, NewBitrateKbps: c.curBitrateKbps}
		}
	}
	return QoSAction{}
}
func (c *QoSController) maybeRampUpLocked(now time.Time) QoSAction {
	if !c.lastRampAt.IsZero() && now.Sub(c.lastRampAt) < qosRampInterval || now.Sub(c.healthySince) < qosRampInterval {
		return QoSAction{}
	}
	if _, _, ceilKbps := c.tierBoundsLocked(); c.curBitrateKbps < ceilKbps {
		next := (c.curBitrateKbps * 27) / 20
		zzSet(next < c.curBitrateKbps+500, &next, c.curBitrateKbps+500)
		next = min(next, ceilKbps)
		c.curBitrateKbps, c.lastRampAt = next, now
		return QoSAction{BitrateChanged: true, NewBitrateKbps: next}
	}
	if c.autoMode && c.curPreset != c.maxPreset {
		if hold := zzPick(c.transport == TransportLAN, qosPresetUpHoldLAN, qosPresetUpHoldWAN); now.Sub(c.healthySince) >= hold && (c.lastPresetChangeAt.IsZero() || now.Sub(c.lastPresetChangeAt) >= hold) {
			if nextPreset, ok := StepUpPreset(c.curPreset); ok && PresetRank(nextPreset) <= PresetRank(c.maxPreset) {
				c.curPreset = nextPreset
				_, initKbps, nextCeil := c.tierBoundsLocked()
				initKbps = min(initKbps, nextCeil)
				c.curBitrateKbps, c.lastRampAt, c.lastPresetChangeAt, c.healthySince = initKbps, now, now, now
				return QoSAction{PresetChanged: true, NewPreset: nextPreset, BitrateChanged: true, NewBitrateKbps: c.curBitrateKbps}
			}
		}
	}
	return QoSAction{}
}
