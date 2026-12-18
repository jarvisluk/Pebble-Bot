package desktop

import (
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

const DefaultMaxVirtualSlots = 16

var ErrMaxVirtualSlots = errors.New("maximum virtual screen slots reached")

func isValidVirtualSlot(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

type VirtualSlotSnapshot struct {
	Slot       string     `json:"slot"`
	Target     string     `json:"target"`
	PowerState PowerState `json:"powerState"`
	Virtual    bool       `json:"virtual"`
	KeepAwake  bool       `json:"keepAwake"`
}
type EnginePool struct {
	cfg         VirtualConfig
	newBackend  func() virtualBackend
	defaultEng  *Engine
	mu          sync.RWMutex
	slots       map[string]*Engine
	maxSlots    int
	closed      bool
	hasTakeover func(target string) bool
}

func NewEnginePool(cfg VirtualConfig) *EnginePool { return NewEnginePoolWithFactory(cfg, nil) }
func NewEnginePoolWithFactory(cfg VirtualConfig, factory func() virtualBackend) *EnginePool {
	var defBackend virtualBackend
	if factory != nil {
		defBackend = factory()
	}
	p := &EnginePool{cfg: cfg, newBackend: factory, defaultEng: NewEngineWithBackend(cfg, defBackend), slots: make(map[string]*Engine)}
	if factory == nil && !testing.Testing() && runtime.GOOS == "darwin" && nativeCaptureAvailable() {
		p.defaultEng.PrewarmCaptureAsync()
	}
	return p
}
func (p *EnginePool) Default() *Engine {
	if p == nil {
		return nil
	}
	return p.defaultEng
}
func (p *EnginePool) VirtualSupported() bool {
	if p == nil || p.defaultEng == nil {
		return false
	}
	return p.defaultEng.VirtualSupported()
}
func (p *EnginePool) SetHasTakeover(fn func(target string) bool) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.hasTakeover = fn
	slotsCopy := make(map[string]*Engine, len(p.slots))
	for k, v := range p.slots {
		slotsCopy[k] = v
	}
	p.mu.Unlock()
	if p.defaultEng != nil {
		if fn != nil {
			p.defaultEng.SetHasTakeover(func() bool { return fn("local") })
		} else {
			p.defaultEng.SetHasTakeover(nil)
		}
	}
	for slot, eng := range slotsCopy {
		if target := "virtual:" + slot; fn != nil {
			eng.SetHasTakeover(func() bool { return fn(target) })
		} else {
			eng.SetHasTakeover(nil)
		}
	}
}
func (p *EnginePool) ForSlot(slot string) (*Engine, error) {
	if p == nil {
		return nil, errors.New("desktop engine unavailable")
	}
	s := strings.TrimSpace(slot)
	if s == "" {
		return p.defaultEng, nil
	}
	if !isValidVirtualSlot(s) {
		return nil, fmt.Errorf("invalid virtual screen slot %q (use 1-64 letters, digits, - or _)", s)
	}
	if !p.VirtualSupported() {
		return nil, errors.New("this host does not support dedicated virtual screens")
	}
	p.mu.RLock()
	if !p.closed {
		if eng, ok := p.slots[s]; ok && eng != nil {
			p.mu.RUnlock()
			return eng, nil
		}
	}
	p.mu.RUnlock()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil, errors.New("desktop engine pool closed")
	}
	if eng, ok := p.slots[s]; ok && eng != nil {
		return eng, nil
	}
	limit := p.maxSlots
	zzSet(limit <= 0, &limit, DefaultMaxVirtualSlots)
	if len(p.slots) >= limit {
		return nil, fmt.Errorf("%w (%d)", ErrMaxVirtualSlots, limit)
	}
	slotCfg := p.cfg
	slotCfg.Mode = "virtual"
	var backend virtualBackend
	if p.newBackend != nil {
		backend = p.newBackend()
	}
	eng := NewEngineWithBackend(slotCfg, backend)
	if eng.vm != nil {
		slotName := s
		eng.vm.SetOnAutoStop(func() { p.pruneStoppedSlot(slotName, eng) })
	}
	if fn := p.hasTakeover; fn != nil {
		target := "virtual:" + s
		eng.SetHasTakeover(func() bool { return fn(target) })
	}
	if p.slots == nil {
		p.slots = make(map[string]*Engine)
	}
	p.slots[s] = eng
	return eng, nil
}
func (p *EnginePool) pruneStoppedSlot(slot string, target *Engine) {
	if p == nil || target == nil || strings.TrimSpace(slot) == "" {
		return
	}
	p.mu.Lock()
	if p.slots[slot] != target {
		p.mu.Unlock()
		return
	}
	if !target.tryCloseIfStopped() {
		p.mu.Unlock()
		return
	}
	delete(p.slots, slot)
	p.mu.Unlock()
}
func (p *EnginePool) PeekSlot(slot string) *Engine {
	if p == nil {
		return nil
	}
	s := strings.TrimSpace(slot)
	if s == "" {
		return p.defaultEng
	}
	p.mu.RLock()
	eng := p.slots[s]
	p.mu.RUnlock()
	return eng
}
func (p *EnginePool) SlotEnv(slot string) []string {
	if p == nil {
		return nil
	}
	s := strings.TrimSpace(slot)
	if s == "" {
		if p.defaultEng != nil {
			return p.defaultEng.Env()
		}
		return nil
	}
	eng := p.PeekSlot(s)
	if eng == nil {
		return nil
	}
	return eng.Env()
}
func (p *EnginePool) ListSlots() []VirtualSlotSnapshot {
	if p == nil {
		return nil
	}
	p.mu.RLock()
	keys := make([]string, 0, len(p.slots))
	for k := range p.slots {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	engines := make([]*Engine, len(keys))
	for i, k := range keys {
		engines[i] = p.slots[k]
	}
	p.mu.RUnlock()
	out := make([]VirtualSlotSnapshot, 0, len(keys))
	for i, k := range keys {
		vst := engines[i].VirtualStatus()
		out = append(out, VirtualSlotSnapshot{Slot: k, Target: "virtual:" + k, PowerState: vst.PowerState, Virtual: vst.Virtual, KeepAwake: vst.KeepAwake})
	}
	return out
}
func (p *EnginePool) RemoveSlot(slot string) {
	if p == nil {
		return
	}
	s := strings.TrimSpace(slot)
	if s == "" {
		return
	}
	p.mu.Lock()
	eng := p.slots[s]
	delete(p.slots, s)
	p.mu.Unlock()
	if eng != nil {
		eng.Close()
	}
}
func (p *EnginePool) Close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.closed = true
	slots := make([]*Engine, 0, len(p.slots))
	for k, eng := range p.slots {
		slots = append(slots, eng)
		delete(p.slots, k)
	}
	p.mu.Unlock()
	for _, eng := range slots {
		if eng != nil {
			eng.Close()
		}
	}
	if p.defaultEng != nil {
		p.defaultEng.Close()
	}
}
