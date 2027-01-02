package hub

import (
	"bot-hub/internal/project"
	"context"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"
	"weak"

	"github.com/jarvisluk/pebble-kit/procutil"
)

const (
	// DefaultBatteryCacheTTL caches pmset battery power detection results for 60 seconds.
	DefaultBatteryCacheTTL = 60 * time.Second
	// DefaultBatteryMirrorBackoffMultiplier lengthens mirror git fetch intervals when on battery.
	DefaultBatteryMirrorBackoffMultiplier = 3
)

// BatteryPowerSource reports whether the host is currently running on battery power.
type BatteryPowerSource interface {
	IsOnBattery() bool
}

// BatteryPowerFunc adapts a plain function to BatteryPowerSource.
type BatteryPowerFunc func() bool

func (f BatteryPowerFunc) IsOnBattery() bool {
	if f == nil {
		return false
	}
	return f()
}

type cachedBatteryDetector struct {
	mu       sync.Mutex
	ttl      time.Duration
	now      func() time.Time
	probe    func() bool
	cached   bool
	cachedAt time.Time
	hasValue bool
}

func newCachedBatteryDetector(ttl time.Duration, now func() time.Time, probe func() bool) *cachedBatteryDetector {
	if ttl <= 0 {
		ttl = DefaultBatteryCacheTTL
	}
	if now == nil {
		now = time.Now
	}
	if probe == nil {
		probe = probeDarwinBatteryPower
	}
	return &cachedBatteryDetector{
		ttl:   ttl,
		now:   now,
		probe: probe,
	}
}

func (d *cachedBatteryDetector) IsOnBattery() bool {
	if d == nil {
		return false
	}
	now := d.now()
	d.mu.Lock()
	if d.hasValue && now.Sub(d.cachedAt) < d.ttl {
		val := d.cached
		d.mu.Unlock()
		return val
	}
	probe := d.probe
	d.mu.Unlock()

	val := probe()
	d.mu.Lock()
	d.cached = val
	d.cachedAt = now
	d.hasValue = true
	d.mu.Unlock()
	return val
}

func parsePmsetBatteryOutput(out string) bool {
	return strings.Contains(out, "Battery Power")
}

func probeDarwinBatteryPower() bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "pmset", "-g", "batt")
	procutil.HideWindowNoConsole(cmd)
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	return parsePmsetBatteryOutput(string(out))
}

type hubBatteryState struct {
	owner  weak.Pointer[Hub]
	mu     sync.RWMutex
	source BatteryPowerSource
}

var (
	hubBatteryStates   sync.Map // map[uintptr]*hubBatteryState
	defaultHostBattery = newCachedBatteryDetector(DefaultBatteryCacheTTL, time.Now, probeDarwinBatteryPower)
)

func (h *Hub) batteryState() *hubBatteryState {
	if h == nil {
		return nil
	}
	key := uintptr(unsafe.Pointer(h))
	if v, ok := hubBatteryStates.Load(key); ok {
		if s := v.(*hubBatteryState); s.owner.Value() == h {
			return s
		}
	}
	s := &hubBatteryState{owner: weak.Make(h)}
	for {
		actual, loaded := hubBatteryStates.LoadOrStore(key, s)
		if !loaded {
			runtime.AddCleanup(h, func(k uintptr) {
				if v, ok := hubBatteryStates.Load(k); ok {
					if existing := v.(*hubBatteryState); existing.owner.Value() == nil {
						hubBatteryStates.CompareAndDelete(k, existing)
					}
				}
			}, key)
			return s
		}
		if existing := actual.(*hubBatteryState); existing.owner.Value() == h {
			return existing
		}
		hubBatteryStates.CompareAndDelete(key, actual)
	}
}

// SetBatteryPowerSource overrides the battery detector for this Hub (useful in tests).
// Passing nil restores the default cached host detector.
func (h *Hub) SetBatteryPowerSource(src BatteryPowerSource) {
	st := h.batteryState()
	if st == nil {
		return
	}
	st.mu.Lock()
	st.source = src
	st.mu.Unlock()
}

func (h *Hub) isOnBatteryPower() bool {
	if st := h.batteryState(); st != nil {
		st.mu.RLock()
		src := st.source
		st.mu.RUnlock()
		if src != nil {
			return src.IsOnBattery()
		}
	}
	return defaultHostBattery.IsOnBattery()
}

// effectiveUpstreamFetchInterval applies battery backoff when the host is on battery power.
func (h *Hub) effectiveUpstreamFetchInterval(base time.Duration) (time.Duration, bool) {
	if base <= 0 {
		return base, false
	}
	if h.isOnBatteryPower() {
		return base * DefaultBatteryMirrorBackoffMultiplier, true
	}
	return base, false
}

// MirrorFetchSummary returns the current daemon_mirror_fetch_summary metrics snapshot.
func (h *Hub) MirrorFetchSummary() project.MirrorFetchSummary {
	if h == nil || h.mirrors == nil {
		return project.MirrorFetchSummary{Event: project.MirrorFetchSummaryEvent}
	}
	return h.mirrors.MirrorFetchSummary()
}
