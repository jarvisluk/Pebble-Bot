package desktop

import (
	"strings"
	"sync"
	"time"
)

// TransportClass describes the network path characteristics for adaptive QoS initial bounds.
type TransportClass string

const (
	TransportLAN       TransportClass = "lan"
	TransportTailscale TransportClass = "tailscale"
	TransportTailcat   TransportClass = "tailcat"
	TransportWAN       TransportClass = "wan"
)

// PresetBitrateBounds returns the (floor, initial, ceiling) bitrates in kbps for a video preset tier.
func PresetBitrateBounds(preset string) (floorKbps, initialKbps, ceilingKbps int) {
	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "ultra":
		return 10000, 25000, 35000
	case "high":
		return 5000, 12000, 16000
	case "medium":
		return 1500, 3000, 6000
	case "low":
		return 500, 1200, 2500
	case "preview":
		return 250, 600, 1000
	default:
		return 1500, 3000, 6000
	}
}

// InitialAutoProfile computes conservative auto-mode starting tier, initial bitrate,
// maximum allowed preset, and maximum bitrate ceiling for a given transport class.
func InitialAutoProfile(transport TransportClass, maxViewportDim int) (preset string, initialKbps int, maxPreset string, maxCeilingKbps int) {
	switch transport {
	case TransportTailcat:
		return "medium", 2500, "medium", 4000
	case TransportLAN:
		if maxViewportDim > 1920 {
			return "medium", 4000, "ultra", 25000
		}
		return "medium", 4000, "high", 12000
	case TransportTailscale, TransportWAN:
		return "medium", 3000, "high", 10000
	default:
		return "medium", 3000, "high", 10000
	}
}

// QoSOptions configures a per-viewer QoSController.
type QoSOptions struct {
	RequestedPreset string
	Transport       TransportClass
	MaxViewportDim  int
	Now             func() time.Time
}

// QoSFeedback carries client-reported telemetry from qos_feedback JSON messages.
type QoSFeedback struct {
	RTTMs         float64 `json:"rttMs"`
	DecodeMs      float64 `json:"decodeMs"`
	DecodedFPS    float64 `json:"decodedFps"`
	DroppedFrames int     `json:"droppedFrames"`
	QueueDepth    int     `json:"queueDepth"`
}

// QoSAction reports a bitrate and/or preset tier transition recommended by QoSController.
type QoSAction struct {
	BitrateChanged bool
	NewBitrateKbps int
	PresetChanged  bool
	NewPreset      string
}

const (
	qosBackoffMinGap       = 1500 * time.Millisecond
	qosEWMAHoldDuration    = 1500 * time.Millisecond
	qosFloorStepDownHold   = 4 * time.Second
	qosRampInterval        = 3 * time.Second
	qosPresetUpHoldLAN     = 3 * time.Second
	qosPresetUpHoldWAN     = 6 * time.Second
	qosSlowWriteThreshold  = 100 * time.Millisecond
	qosCatastrophicWrite   = 800 * time.Millisecond
	qosHealthyWriteMax     = 50 * time.Millisecond
	qosEWMAAlpha           = 0.25
	qosEWMACongestedMs     = 80.0
	qosEWMAHealthyMs       = 35.0
	qosSlowWritesForAction = 3
)

// QoSController implements RustDesk-inspired bitrate-first adaptive QoS for a single viewer.
// It starts conservatively (auto: 3 Mbps @ 30fps on WAN/Tailscale, 2.5 Mbps on Tailcat, 4 Mbps on LAN),
// ignores Frame #1 IDR and isolated write jitter (<800ms), backs off bitrate in 25% steps before
// stepping down preset tier, and smoothly ramps bitrate/preset up during healthy streaming.
type QoSController struct {
	mu                 sync.Mutex
	nowFn              func() time.Time
	transport          TransportClass
	maxViewportDim     int
	autoMode           bool
	curPreset          string
	maxPreset          string
	maxCeilingKbps     int
	curBitrateKbps     int
	framesWritten      uint64
	ewmaInit           bool
	ewmaWriteMs        float64
	consecutiveSlow    int
	ewmaHighSince      time.Time
	healthySince       time.Time
	atFloorSince       time.Time
	lastBackoffAt      time.Time
	lastRampAt         time.Time
	lastPresetChangeAt time.Time
	lastClientBadAt    time.Time
}

// NewQoSController constructs a QoSController initialized according to opts.
func NewQoSController(opts QoSOptions) *QoSController {
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	transport := opts.Transport
	if transport == "" {
		transport = TransportWAN
	}
	c := &QoSController{
		nowFn:          nowFn,
		transport:      transport,
		maxViewportDim: opts.MaxViewportDim,
	}
	c.applyProfileLocked(opts.RequestedPreset, opts.MaxViewportDim, nowFn())
	return c
}

func (c *QoSController) now() time.Time {
	return c.nowFn()
}

func (c *QoSController) applyProfileLocked(requestedPreset string, maxViewportDim int, now time.Time) {
	if maxViewportDim > 0 {
		c.maxViewportDim = maxViewportDim
	}
	want := strings.ToLower(strings.TrimSpace(requestedPreset))
	if want == "" || want == "auto" {
		c.autoMode = true
		p, initKbps, maxP, maxCeil := InitialAutoProfile(c.transport, c.maxViewportDim)
		c.curPreset = p
		c.curBitrateKbps = initKbps
		c.maxPreset = maxP
		c.maxCeilingKbps = maxCeil
	} else {
		c.autoMode = false
		resolved, _ := ResolveVideoPreset(want)
		_, initKbps, ceilKbps := PresetBitrateBounds(resolved)
		c.curPreset = resolved
		c.maxPreset = resolved
		c.curBitrateKbps = initKbps
		c.maxCeilingKbps = ceilKbps
	}
	c.ewmaInit = false
	c.ewmaWriteMs = 0
	c.consecutiveSlow = 0
	c.ewmaHighSince = time.Time{}
	c.atFloorSince = time.Time{}
	c.healthySince = now
	c.lastRampAt = now
	c.lastPresetChangeAt = now
}

func (c *QoSController) tierBoundsLocked() (floorKbps, initKbps, ceilKbps int) {
	floorKbps, initKbps, ceilKbps = PresetBitrateBounds(c.curPreset)
	if c.maxCeilingKbps > 0 && ceilKbps > c.maxCeilingKbps {
		ceilKbps = c.maxCeilingKbps
	}
	// On LAN auto-mode, allow medium to step up to high after 3s smooth streaming at 4 Mbps.
	if c.autoMode && c.transport == TransportLAN && c.curPreset == "medium" && ceilKbps > 4000 {
		ceilKbps = 4000
	}
	if initKbps > ceilKbps {
		initKbps = ceilKbps
	}
	if floorKbps > ceilKbps {
		floorKbps = ceilKbps
	}
	return floorKbps, initKbps, ceilKbps
}

// CurrentPreset returns the active preset tier name.
func (c *QoSController) CurrentPreset() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.curPreset
}

// CurrentBitrateKbps returns the active target bitrate in kbps.
func (c *QoSController) CurrentBitrateKbps() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.curBitrateKbps
}

// Transport returns the configured TransportClass.
func (c *QoSController) Transport() TransportClass {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.transport
}

// IsAuto reports whether the controller is running in adaptive auto preset mode.
func (c *QoSController) IsAuto() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.autoMode
}

// SetProfile updates the requested preset ("auto" or explicit tier) and optional viewport max dimension.
func (c *QoSController) SetProfile(requestedPreset string, maxViewportDim int) QoSAction {
	c.mu.Lock()
	defer c.mu.Unlock()
	prevPreset := c.curPreset
	prevBitrate := c.curBitrateKbps
	c.applyProfileLocked(requestedPreset, maxViewportDim, c.now())
	return QoSAction{
		PresetChanged:  c.curPreset != prevPreset,
		NewPreset:      c.curPreset,
		BitrateChanged: c.curBitrateKbps != prevBitrate,
		NewBitrateKbps: c.curBitrateKbps,
	}
}

// OnFrameWrite records the duration of writing one video frame to the viewer's WebSocket
// and returns any recommended bitrate or preset tier adjustment.
func (c *QoSController) OnFrameWrite(writeDur time.Duration, isKey bool, frameBytes int) QoSAction {
	_ = isKey
	_ = frameBytes
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.now()
	c.framesWritten++
	// Always ignore Frame #1 (initial IDR cold-start write) for congestion scoring.
	if c.framesWritten == 1 {
		if c.healthySince.IsZero() {
			c.healthySince = now
		}
		return QoSAction{}
	}

	durMs := float64(writeDur) / float64(time.Millisecond)
	if !c.ewmaInit {
		c.ewmaWriteMs = durMs
		c.ewmaInit = true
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

	ewmaSustained := !c.ewmaHighSince.IsZero() && now.Sub(c.ewmaHighSince) >= qosEWMAHoldDuration
	burstSlow := c.consecutiveSlow >= qosSlowWritesForAction
	catastrophic := writeDur >= qosCatastrophicWrite

	if ewmaSustained || burstSlow || catastrophic {
		return c.applyBackoffLocked(now)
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

// OnClientFeedback incorporates periodic client qos_feedback telemetry.
func (c *QoSController) OnClientFeedback(fb QoSFeedback) QoSAction {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.now()
	total := fb.DecodedFPS + float64(fb.DroppedFrames)
	dropRatio := 0.0
	if fb.DroppedFrames > 0 {
		if total > 0 {
			dropRatio = float64(fb.DroppedFrames) / total
		} else {
			dropRatio = 1.0
		}
	}
	congested := dropRatio > 0.05 || fb.QueueDepth >= 4 || fb.RTTMs > 250
	if congested {
		c.lastClientBadAt = now
		c.healthySince = now
		return c.applyBackoffLocked(now)
	}

	healthy := fb.DroppedFrames == 0 && fb.QueueDepth <= 1 && (fb.RTTMs <= 0 || fb.RTTMs < 80)
	if healthy {
		c.atFloorSince = time.Time{}
		if c.healthySince.IsZero() {
			c.healthySince = now
		}
		return c.maybeRampUpLocked(now)
	}
	return QoSAction{}
}

// OnCongestionSignal handles an explicit congestion notification (e.g., subscriber queue drop).
func (c *QoSController) OnCongestionSignal() QoSAction {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	c.lastClientBadAt = now
	c.healthySince = now
	return c.applyBackoffLocked(now)
}

func (c *QoSController) applyBackoffLocked(now time.Time) QoSAction {
	if !c.lastBackoffAt.IsZero() && now.Sub(c.lastBackoffAt) < qosBackoffMinGap {
		return QoSAction{}
	}
	c.lastBackoffAt = now
	c.healthySince = now
	c.consecutiveSlow = 0

	floorKbps, _, _ := c.tierBoundsLocked()
	if c.curBitrateKbps > floorKbps {
		next := (c.curBitrateKbps * 3) / 4
		if next < floorKbps {
			next = floorKbps
		}
		if next == floorKbps && c.atFloorSince.IsZero() {
			c.atFloorSince = now
		}
		changed := next != c.curBitrateKbps
		c.curBitrateKbps = next
		return QoSAction{
			BitrateChanged: changed,
			NewBitrateKbps: c.curBitrateKbps,
		}
	}

	// Already pinned at the current tier's floor: wait qosFloorStepDownHold before switching preset tier.
	if c.atFloorSince.IsZero() {
		c.atFloorSince = now
		return QoSAction{}
	}
	if c.autoMode && now.Sub(c.atFloorSince) >= qosFloorStepDownHold {
		if nextPreset, ok := StepDownPreset(c.curPreset); ok {
			c.curPreset = nextPreset
			_, initKbps, ceilKbps := c.tierBoundsLocked()
			if initKbps > ceilKbps {
				initKbps = ceilKbps
			}
			c.curBitrateKbps = initKbps
			c.atFloorSince = time.Time{}
			c.ewmaHighSince = time.Time{}
			c.lastPresetChangeAt = now
			return QoSAction{
				PresetChanged:  true,
				NewPreset:      nextPreset,
				BitrateChanged: true,
				NewBitrateKbps: c.curBitrateKbps,
			}
		}
	}
	return QoSAction{}
}

func (c *QoSController) maybeRampUpLocked(now time.Time) QoSAction {
	if !c.lastRampAt.IsZero() && now.Sub(c.lastRampAt) < qosRampInterval {
		return QoSAction{}
	}
	if now.Sub(c.healthySince) < qosRampInterval {
		return QoSAction{}
	}

	_, _, ceilKbps := c.tierBoundsLocked()
	if c.curBitrateKbps < ceilKbps {
		next := (c.curBitrateKbps * 5) / 4
		if next < c.curBitrateKbps+250 {
			next = c.curBitrateKbps + 250
		}
		if next > ceilKbps {
			next = ceilKbps
		}
		c.curBitrateKbps = next
		c.lastRampAt = now
		return QoSAction{
			BitrateChanged: true,
			NewBitrateKbps: next,
		}
	}

	if c.autoMode && c.curPreset != c.maxPreset {
		hold := qosPresetUpHoldWAN
		if c.transport == TransportLAN {
			hold = qosPresetUpHoldLAN
		}
		if now.Sub(c.healthySince) >= hold && (c.lastPresetChangeAt.IsZero() || now.Sub(c.lastPresetChangeAt) >= hold) {
			if nextPreset, ok := StepUpPreset(c.curPreset); ok && PresetRank(nextPreset) <= PresetRank(c.maxPreset) {
				c.curPreset = nextPreset
				_, initKbps, nextCeil := c.tierBoundsLocked()
				if initKbps > nextCeil {
					initKbps = nextCeil
				}
				c.curBitrateKbps = initKbps
				c.lastRampAt = now
				c.lastPresetChangeAt = now
				c.healthySince = now
				return QoSAction{
					PresetChanged:  true,
					NewPreset:      nextPreset,
					BitrateChanged: true,
					NewBitrateKbps: c.curBitrateKbps,
				}
			}
		}
	}
	return QoSAction{}
}
