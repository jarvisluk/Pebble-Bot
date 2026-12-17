package desktop

import (
	"sync"
	"sync/atomic"
	"time"
)

// Extreme-network QoS & PLI tuning constants targeting enterprise networks
// (S2–S6: TCP-443 WSS, 3% loss + 120ms RTT, 1200B MTU, 256kbps DPI throttle).
const (
	// ExtremeFloorBitrateKbps is the ultra-lean survival floor (200 kbps) so
	// 256kbps DPI-throttled links stay smooth without bufferbloat stalls.
	ExtremeFloorBitrateKbps = 200

	// ExtremeSmoothCeilingKbps is the upper bound of the ultra-lean smooth band.
	ExtremeSmoothCeilingKbps = 400

	// ExtremeBackoffMinGap allows sub-100ms reaction to loss, queueing delay,
	// or bandwidth-cap signals instead of waiting 1500ms between steps.
	ExtremeBackoffMinGap = 80 * time.Millisecond

	// ExtremeStepDownHold is the fast floor hold before stepping down presets
	// under extreme congestion (vs 4s in normal mode).
	ExtremeStepDownHold = 150 * time.Millisecond

	// ExtremeRampInterval is the smooth upward probe cadence once loss clears.
	ExtremeRampInterval = 600 * time.Millisecond

	// ExtremeLossThreshold triggers fast AIMD downshift at >=2% packet loss
	// (catches S4 3% loss + 120ms RTT immediately instead of ignoring <=5%).
	ExtremeLossThreshold = 0.02

	// ExtremeQueueDelayMs triggers fast downshift when one-way/queue delay >= 60ms.
	ExtremeQueueDelayMs = 60.0

	// ExtremeRTTGradientMs triggers proactive downshift on rapid RTT spikes.
	ExtremeRTTGradientMs = 40.0

	// DefaultBackpressurePLIGap is the fast PLI cooldown after an IDR arrives,
	// allowing ~1 RTT packet-loss recovery instead of a 1000ms freeze.
	DefaultBackpressurePLIGap = 60 * time.Millisecond

	// DefaultExplicitPLIGap is the fast PLI cooldown for explicit client PLI/join.
	DefaultExplicitPLIGap = 40 * time.Millisecond

	// DefaultPLIInFlightCooldown coalesces concurrent PLI requests while an IDR
	// is already in flight, preventing PLI storms under burst loss.
	DefaultPLIInFlightCooldown = 120 * time.Millisecond
)

// KeyframeGate deduplicates and rate-limits PLI (ForceKeyframe) requests so
// single-packet loss recovers in ~1 RTT while burst loss across multiple
// subscribers never triggers a PLI storm.
type KeyframeGate struct {
	mu               sync.Mutex
	minGap           time.Duration
	inFlightCooldown time.Duration
	inFlight         bool
	lastReqAt        time.Time
	lastIDRAt        time.Time
	requestsSent     atomic.Uint64
	requestsCoalesced atomic.Uint64
}

// NewKeyframeGate creates a deduplicated PLI gate with fast recovery defaults.
func NewKeyframeGate(minGap, inFlightCooldown time.Duration) *KeyframeGate {
	if minGap <= 0 {
		minGap = DefaultBackpressurePLIGap
	}
	if inFlightCooldown <= 0 {
		inFlightCooldown = DefaultPLIInFlightCooldown
	}
	return &KeyframeGate{
		minGap:           minGap,
		inFlightCooldown: inFlightCooldown,
	}
}

// SetMinGap updates the minimum gap between completed IDR cycles.
func (g *KeyframeGate) SetMinGap(d time.Duration) {
	if g == nil || d <= 0 {
		return
	}
	g.mu.Lock()
	g.minGap = d
	if g.inFlightCooldown < d {
		g.inFlightCooldown = d * 2
	}
	g.mu.Unlock()
}

// Request returns true if a new keyframe should be requested from the encoder at now.
// When overrideGap > 0 and smaller than the gate's default minGap, overrideGap is used
// if no IDR request is currently in flight.
func (g *KeyframeGate) Request(now time.Time, overrideGap time.Duration) bool {
	if g == nil {
		return true
	}
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.inFlight {
		// An IDR is already on the way: coalesce burst PLIs until inFlightCooldown elapses.
		cooldown := g.inFlightCooldown
		if cooldown <= 0 {
			cooldown = DefaultPLIInFlightCooldown
		}
		if !g.lastReqAt.IsZero() && now.Sub(g.lastReqAt) < cooldown {
			g.requestsCoalesced.Add(1)
			return false
		}
	} else {
		gap := g.minGap
		if overrideGap > 0 && overrideGap < gap {
			gap = overrideGap
		}
		if !g.lastReqAt.IsZero() && now.Sub(g.lastReqAt) < gap {
			g.requestsCoalesced.Add(1)
			return false
		}
	}

	g.inFlight = true
	g.lastReqAt = now
	g.requestsSent.Add(1)
	return true
}

// OnIDRArrived marks any in-flight keyframe request as satisfied so the next
// packet loss event can immediately fire a fresh PLI without waiting for a stale timer.
func (g *KeyframeGate) OnIDRArrived(now time.Time) {
	if g == nil {
		return
	}
	g.mu.Lock()
	g.inFlight = false
	g.lastIDRAt = now
	g.mu.Unlock()
}

// Stats returns (sent, coalesced) PLI request counts.
func (g *KeyframeGate) Stats() (sent, coalesced uint64) {
	if g == nil {
		return 0, 0
	}
	return g.requestsSent.Load(), g.requestsCoalesced.Load()
}

// isExtremeFeedback reports whether fb carries explicit extreme-network telemetry
// (packet loss >= 2%, queueing delay >= 60ms, or bandwidth cap below current bitrate).
func (c *QoSController) isExtremeFeedbackLocked(fb QoSFeedback, rttGradient float64) bool {
	if fb.LossRate >= ExtremeLossThreshold {
		return true
	}
	if fb.QueueDelayMs >= ExtremeQueueDelayMs {
		return true
	}
	if fb.AvailableKbps > 0 && fb.AvailableKbps < c.curBitrateKbps {
		return true
	}
	if c.extremeEnabled && (fb.DroppedFrames > 0 || fb.QueueDepth >= 2 || rttGradient >= ExtremeRTTGradientMs) {
		return true
	}
	return false
}

// extremeTargetFPS returns the recommended smooth FPS for a given bitrate under
// extreme enterprise congestion (keeps motion fluid at 20-30fps instead of stalling).
func extremeTargetFPS(bitrateKbps int) int {
	switch {
	case bitrateKbps <= 450:
		return 20
	case bitrateKbps <= 1200:
		return 24
	case bitrateKbps <= 3000:
		return 30
	default:
		return 0
	}
}

// applyExtremeBackoffLocked performs sub-100ms Fast-AIMD / BWE-clamped downshift
// with immediate preset stepping (never jumping bitrate upward on step-down).
func (c *QoSController) applyExtremeBackoffLocked(now time.Time, fb QoSFeedback, rttGradient float64) QoSAction {
	if !c.lastBackoffAt.IsZero() && now.Sub(c.lastBackoffAt) < ExtremeBackoffMinGap {
		return QoSAction{}
	}
	c.lastBackoffAt = now
	c.lastClientBadAt = now
	c.healthySince = now
	c.consecutiveSlow = 0
	c.extremeActive = true

	prevPreset, prevBitrate := c.curPreset, c.curBitrateKbps

	// 1. Compute target bitrate using BWE cap + loss/queue-delay multiplicative decrease.
	target := prevBitrate
	if fb.AvailableKbps > 0 {
		// Leave 15% headroom below estimated link capacity for HID + headers + jitter.
		bweTarget := (fb.AvailableKbps * 85) / 100
		if bweTarget < target {
			target = bweTarget
		}
	}
	if fb.LossRate >= ExtremeLossThreshold {
		// Multiplicative decrease proportional to loss rate:
		// 3% loss -> 0.65x (fast convergence), 5%+ loss -> 0.50x, 10%+ -> 0.35x.
		factor := 1.0 - (6.0 * fb.LossRate)
		if factor > 0.72 {
			factor = 0.72
		}
		if factor < 0.35 {
			factor = 0.35
		}
		lossTarget := int(float64(prevBitrate) * factor)
		if lossTarget < target {
			target = lossTarget
		}
	}
	if fb.QueueDelayMs >= ExtremeQueueDelayMs || rttGradient >= ExtremeRTTGradientMs || fb.QueueDepth >= 4 {
		qTarget := (prevBitrate * 60) / 100
		if fb.QueueDelayMs >= 150.0 || fb.QueueDepth >= 6 {
			qTarget = prevBitrate / 2
		}
		if qTarget < target {
			target = qTarget
		}
	}
	if target >= prevBitrate {
		target = (prevBitrate * 70) / 100
	}
	if target < ExtremeFloorBitrateKbps {
		target = ExtremeFloorBitrateKbps
	}

	// 2. Step down preset immediately if autoMode is on and target is below current tier floor,
	// without ever jumping bitrate back upward!
	if c.autoMode {
		for {
			floorKbps, _, _ := c.tierBoundsLocked()
			if target >= floorKbps {
				break
			}
			nextPreset, ok := StepDownPreset(c.curPreset)
			if !ok {
				break
			}
			c.curPreset = nextPreset
			c.lastPresetChangeAt = now
		}
	} else {
		// Manual preset: respect tier floor unless extreme survival floor is explicitly needed.
		floorKbps, _, _ := c.tierBoundsLocked()
		if !c.extremeEnabled && target < floorKbps {
			target = floorKbps
		}
	}

	c.curBitrateKbps = target
	c.atFloorSince = time.Time{}
	c.ewmaHighSince = time.Time{}

	return QoSAction{
		BitrateChanged: c.curBitrateKbps != prevBitrate,
		NewBitrateKbps: c.curBitrateKbps,
		PresetChanged:  c.curPreset != prevPreset,
		NewPreset:      c.curPreset,
		TargetFPS:      extremeTargetFPS(c.curBitrateKbps),
		CompactIDR:     c.curBitrateKbps <= 600,
		ExtremeMode:    true,
	}
}

// maybeExtremeRampUpLocked probes upward smoothly when extreme congestion clears
// (zero loss, low queue delay, stable RTT) without oscillating.
func (c *QoSController) maybeExtremeRampUpLocked(now time.Time, fb QoSFeedback) QoSAction {
	if !c.extremeActive {
		return QoSAction{}
	}
	if fb.LossRate >= 0.005 || fb.DroppedFrames > 0 || fb.QueueDepth > 1 || fb.QueueDelayMs >= 20.0 {
		return QoSAction{}
	}
	if !c.lastRampAt.IsZero() && now.Sub(c.lastRampAt) < ExtremeRampInterval {
		return QoSAction{}
	}
	if !c.lastClientBadAt.IsZero() && now.Sub(c.lastClientBadAt) < ExtremeRampInterval {
		return QoSAction{}
	}

	prevPreset, prevBitrate := c.curPreset, c.curBitrateKbps
	_, _, ceilKbps := c.tierBoundsLocked()

	// Conservative smooth probe: +15% (+35% on clean low-RTT LAN recovery) or +100 kbps.
	scalePct := 115
	if c.transport == TransportLAN && fb.LossRate == 0 && fb.QueueDelayMs < 15 && fb.RTTMs > 0 && fb.RTTMs < 30 {
		scalePct = 135
	}
	next := (prevBitrate * scalePct) / 100
	if next < prevBitrate+100 {
		next = prevBitrate + 100
	}
	if fb.AvailableKbps > 0 {
		maxProbe := (fb.AvailableKbps * 92) / 100
		if maxProbe < ExtremeFloorBitrateKbps {
			maxProbe = ExtremeFloorBitrateKbps
		}
		if next > maxProbe {
			next = maxProbe
		}
	}
	if next > ceilKbps {
		next = ceilKbps
	}

	// Step up preset smoothly if we hit the ceiling of the current preset.
	if c.autoMode && next >= ceilKbps && c.curPreset != c.maxPreset {
		if c.lastPresetChangeAt.IsZero() || now.Sub(c.lastPresetChangeAt) >= ExtremeRampInterval*2 {
			if nextPreset, ok := StepUpPreset(c.curPreset); ok && PresetRank(nextPreset) <= PresetRank(c.maxPreset) {
				c.curPreset = nextPreset
				c.lastPresetChangeAt = now
			}
		}
	}

	// Exit extreme survival mode once bitrate comfortably recovers above 1200 kbps
	// or reaches the current tier ceiling on a clean link.
	if (next >= 1200 || next >= ceilKbps) && fb.LossRate == 0 && fb.QueueDelayMs < 15 {
		c.extremeActive = false
	}

	if next <= prevBitrate && c.curPreset == prevPreset {
		return QoSAction{}
	}
	c.curBitrateKbps = next
	c.lastRampAt = now
	return QoSAction{
		BitrateChanged: c.curBitrateKbps != prevBitrate,
		NewBitrateKbps: c.curBitrateKbps,
		PresetChanged:  c.curPreset != prevPreset,
		NewPreset:      c.curPreset,
		TargetFPS:      extremeTargetFPS(c.curBitrateKbps),
		CompactIDR:     c.curBitrateKbps <= 600,
		ExtremeMode:    c.extremeActive,
	}
}
