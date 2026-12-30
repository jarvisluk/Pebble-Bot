package harness

import (
	"context"
	"sync"
	"time"
)

type pauseGroupCtxKey struct{}
type pausableDeadlineCtxKey struct{}
type TurnTimeoutPauseGroup struct {
	parent       *TurnTimeoutPauseGroup
	parentDL     *pausableDeadline
	opMu, mu     sync.Mutex
	paused       int
	pauseStart   time.Time
	pausedTotal  time.Duration
	entries      map[*pausableDeadline]struct{}
	parentResume func()
}

func NewTurnTimeoutPauseGroup() *TurnTimeoutPauseGroup {
	return &TurnTimeoutPauseGroup{entries: make(map[*pausableDeadline]struct{})}
}
func WithTurnTimeoutPauseGroup(ctx context.Context) (context.Context, *TurnTimeoutPauseGroup) {
	zzIf(ctx == nil, func() { ctx = context.Background() })
	parentGroup, _ := ctx.Value(pauseGroupCtxKey{}).(*TurnTimeoutPauseGroup)
	parentDL, _ := ctx.Value(pausableDeadlineCtxKey{}).(*pausableDeadline)
	g := &TurnTimeoutPauseGroup{parent: parentGroup, parentDL: parentDL, entries: make(map[*pausableDeadline]struct{})}
	return context.WithValue(ctx, pauseGroupCtxKey{}, g), g
}
func (g *TurnTimeoutPauseGroup) register(d *pausableDeadline) {
	if g == nil || d == nil {
		return
	}
	g.opMu.Lock()
	defer g.opMu.Unlock()
	g.mu.Lock()
	zzIf(g.entries == nil, func() { g.entries = make(map[*pausableDeadline]struct{}) })
	g.entries[d] = struct{}{}
	isPaused := g.paused > 0
	g.mu.Unlock()
	zzIf(isPaused, func() { d.pause() })
}
func (g *TurnTimeoutPauseGroup) unregister(d *pausableDeadline) {
	if g == nil || d == nil {
		return
	}
	g.mu.Lock()
	delete(g.entries, d)
	g.mu.Unlock()
}
func (g *TurnTimeoutPauseGroup) snapshot() []*pausableDeadline {
	if len(g.entries) == 0 {
		return nil
	}
	out := make([]*pausableDeadline, 0, len(g.entries))
	for d := range g.entries {
		out = append(out, d)
	}
	return out
}
func (g *TurnTimeoutPauseGroup) pauseAncestors() func() {
	if g == nil {
		return nil
	}
	if g.parent != nil {
		return g.parent.Pause()
	}
	if g.parentDL == nil {
		return nil
	}
	var paused []*pausableDeadline
	for d := g.parentDL; d != nil; d = d.parent {
		d.pause()
		paused = append(paused, d)
	}
	if len(paused) == 0 {
		return nil
	}
	return func() {
		for i := len(paused) - 1; i >= 0; i-- {
			paused[i].resume()
		}
	}
}
func (g *TurnTimeoutPauseGroup) IsPaused() bool {
	if g == nil {
		return false
	}
	g.mu.Lock()
	paused := g.paused > 0
	g.mu.Unlock()
	return paused
}
func (g *TurnTimeoutPauseGroup) Pause() func() {
	if g == nil {
		return func() {}
	}
	g.opMu.Lock()
	g.mu.Lock()
	g.paused++
	first := g.paused == 1
	var snap []*pausableDeadline
	if first {
		g.pauseStart = time.Now()
		snap = g.snapshot()
	}
	g.mu.Unlock()
	for _, d := range snap {
		d.pause()
	}
	zzIf(first, func() { g.parentResume = g.pauseAncestors() })
	g.opMu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			g.opMu.Lock()
			defer g.opMu.Unlock()
			g.mu.Lock()
			if g.paused == 0 {
				g.mu.Unlock()
				return
			}
			g.paused--
			last := g.paused == 0
			var snap []*pausableDeadline
			var parentResume func()
			if last {
				if !g.pauseStart.IsZero() {
					if elapsed := time.Since(g.pauseStart); elapsed > 0 {
						g.pausedTotal += elapsed
					}
					g.pauseStart = time.Time{}
				}
				snap = g.snapshot()
				parentResume, g.parentResume = g.parentResume, nil
			}
			g.mu.Unlock()
			for _, d := range snap {
				d.resume()
			}
			zzIf(parentResume != nil, func() { parentResume() })
		})
	}
}
func (g *TurnTimeoutPauseGroup) Extend(d time.Duration) {
	if g == nil || d <= 0 {
		return
	}
	g.opMu.Lock()
	g.mu.Lock()
	snap := g.snapshot()
	parent := g.parent
	parentDL := g.parentDL
	g.mu.Unlock()
	for _, entry := range snap {
		entry.extend(d)
	}
	g.opMu.Unlock()
	if parent != nil {
		parent.Extend(d)
	} else if parentDL != nil {
		for cur := parentDL; cur != nil; cur = cur.parent {
			cur.extend(d)
		}
	}
}
func (g *TurnTimeoutPauseGroup) PausedDuration() time.Duration {
	if g == nil {
		return 0
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	total := g.pausedTotal
	if g.paused > 0 && !g.pauseStart.IsZero() {
		if elapsed := time.Since(g.pauseStart); elapsed > 0 {
			total += elapsed
		}
	}
	return total
}

type pausableDeadline struct {
	context.Context
	group                               *TurnTimeoutPauseGroup
	parent                              *pausableDeadline
	done                                chan struct{}
	stopParent                          func() bool
	mu                                  sync.Mutex
	idleBudget, maxRemaining, remaining time.Duration
	startedAt, pauseStart               time.Time
	pausedTotal                         time.Duration
	timer                               *time.Timer
	timerGen                            uint64
	paused                              int
	doneClosed                          bool
	err                                 error
}

func NewPausableTimeout(parent context.Context, budget time.Duration) (context.Context, context.CancelFunc) {
	return newPausableTimeout(parent, budget, 0, 0)
}
func NewIdlePausableTimeout(parent context.Context, idleBudget, maxBudget time.Duration) (context.Context, context.CancelFunc) {
	if idleBudget <= 0 {
		zzIf(parent == nil, func() { parent = context.Background() })
		return context.WithCancel(parent)
	}
	maxBudget = max(maxBudget, idleBudget)
	return newPausableTimeout(parent, idleBudget, idleBudget, maxBudget)
}
func newPausableTimeout(parent context.Context, initialBudget, idleBudget, maxBudget time.Duration) (context.Context, context.CancelFunc) {
	zzIf(parent == nil, func() { parent = context.Background() })
	if initialBudget <= 0 {
		return context.WithCancel(parent)
	}
	if err := parent.Err(); err != nil {
		done := make(chan struct{})
		close(done)
		return &pausableDeadline{Context: parent, done: done, doneClosed: true, err: err}, func() {}
	}
	group, _ := parent.Value(pauseGroupCtxKey{}).(*TurnTimeoutPauseGroup)
	parentDL, _ := parent.Value(pausableDeadlineCtxKey{}).(*pausableDeadline)
	d := &pausableDeadline{Context: parent, group: group, parent: parentDL, done: make(chan struct{}), idleBudget: idleBudget, maxRemaining: maxBudget, remaining: initialBudget}
	zzIf(group != nil, func() { group.register(d) })
	d.mu.Lock()
	if !d.doneClosed && d.paused == 0 && d.timer == nil {
		d.startedAt = time.Now()
		d.timerGen++
		gen := d.timerGen
		d.timer = time.AfterFunc(d.remaining, func() { d.onTimerFire(gen) })
	}
	d.mu.Unlock()
	stopParent := context.AfterFunc(parent, func() { d.finish(parent.Err()) })
	d.mu.Lock()
	if d.doneClosed {
		d.mu.Unlock()
		stopParent()
	} else {
		d.stopParent = stopParent
		d.mu.Unlock()
	}
	return d, func() { d.finish(context.Canceled) }
}
func (d *pausableDeadline) Deadline() (time.Time, bool) {
	d.mu.Lock()
	paused, startedAt, remaining := d.paused > 0, d.startedAt, d.remaining
	d.mu.Unlock()
	pdl, pOK := d.Context.Deadline()
	if paused {
		if pOK {
			return pdl, true
		}
		return time.Time{}, false
	}
	var dl time.Time
	if startedAt.IsZero() {
		dl = time.Now().Add(remaining)
	} else {
		dl = startedAt.Add(remaining)
	}
	if pOK && pdl.Before(dl) {
		return pdl, true
	}
	return dl, true
}
func (d *pausableDeadline) Done() <-chan struct{} { return d.done }
func (d *pausableDeadline) Err() error {
	d.mu.Lock()
	err := d.err
	d.mu.Unlock()
	return err
}
func (d *pausableDeadline) Value(key any) any {
	if key == (pausableDeadlineCtxKey{}) {
		return d
	}
	return d.Context.Value(key)
}
func (d *pausableDeadline) onTimerFire(gen uint64) {
	d.mu.Lock()
	if d.doneClosed || d.paused > 0 || d.timerGen != gen {
		d.mu.Unlock()
		return
	}
	changed, stopParent := d.finishLocked(context.DeadlineExceeded), d.stopParent
	d.stopParent = nil
	d.mu.Unlock()
	zzIf(changed && stopParent != nil, func() { stopParent() })
	zzIf(changed && d.group != nil, func() { d.group.unregister(d) })
}
func (d *pausableDeadline) finishLocked(err error) bool {
	if d.doneClosed {
		return false
	}
	if d.paused > 0 && !d.pauseStart.IsZero() {
		if elapsed := time.Since(d.pauseStart); elapsed > 0 {
			d.pausedTotal += elapsed
		}
		d.pauseStart = time.Time{}
	}
	zzIf(err == nil, func() { err = context.Canceled })
	d.doneClosed, d.err = true, err
	d.timerGen++
	if d.timer != nil {
		d.timer.Stop()
		d.timer = nil
	}
	close(d.done)
	return true
}
func (d *pausableDeadline) finish(err error) {
	d.mu.Lock()
	changed, stopParent := d.finishLocked(err), d.stopParent
	d.stopParent = nil
	d.mu.Unlock()
	zzIf(changed && stopParent != nil, func() { stopParent() })
	zzIf(changed && d.group != nil, func() { d.group.unregister(d) })
}
func (d *pausableDeadline) pause() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.doneClosed {
		return
	}
	d.paused++
	if d.paused != 1 {
		return
	}
	d.pauseStart = time.Now()
	d.timerGen++
	if d.timer != nil {
		d.timer.Stop()
		d.timer = nil
	}
	if !d.startedAt.IsZero() {
		if elapsed := time.Since(d.startedAt); elapsed > 0 {
			d.remaining -= elapsed
			if d.idleBudget > 0 {
				d.maxRemaining -= elapsed
				d.maxRemaining = max(d.maxRemaining, 0)
			}
		}
		d.startedAt = time.Time{}
	}
	d.remaining = max(d.remaining, 0)
}
func (d *pausableDeadline) resume() {
	d.mu.Lock()
	if d.doneClosed || d.paused == 0 {
		d.mu.Unlock()
		return
	}
	d.paused--
	if d.paused != 0 {
		d.mu.Unlock()
		return
	}
	if !d.pauseStart.IsZero() {
		if elapsed := time.Since(d.pauseStart); elapsed > 0 {
			d.pausedTotal += elapsed
		}
		d.pauseStart = time.Time{}
	}
	if d.idleBudget > 0 {
		// Completing a paused interactive wait (approval/question/takeover) is
		// an explicit progress event, so grant a fresh idle window capped by
		// maxRemaining rather than firing immediately on pre-pause idle time.
		if d.maxRemaining <= 0 {
			d.remaining = 0
		} else {
			d.remaining = min(d.idleBudget, d.maxRemaining)
		}
	}
	if d.remaining <= 0 {
		changed, stopParent := d.finishLocked(context.DeadlineExceeded), d.stopParent
		d.stopParent = nil
		d.mu.Unlock()
		zzIf(changed && stopParent != nil, func() { stopParent() })
		zzIf(changed && d.group != nil, func() { d.group.unregister(d) })
		return
	}
	d.startedAt = time.Now()
	d.timerGen++
	gen := d.timerGen
	d.timer = time.AfterFunc(d.remaining, func() { d.onTimerFire(gen) })
	d.mu.Unlock()
}
func (d *pausableDeadline) extend(extra time.Duration) {
	if d == nil || extra <= 0 {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.doneClosed {
		return
	}
	if d.paused > 0 {
		d.remaining += extra
		if d.idleBudget > 0 {
			d.maxRemaining += extra
		}
		return
	}
	now := time.Now()
	if !d.startedAt.IsZero() {
		if elapsed := now.Sub(d.startedAt); elapsed > 0 {
			d.remaining -= elapsed
			if d.idleBudget > 0 {
				d.maxRemaining -= elapsed
				d.maxRemaining = max(d.maxRemaining, 0)
			}
		}
	}
	if d.remaining < 0 {
		d.remaining = 0
	}
	d.remaining += extra
	if d.idleBudget > 0 {
		d.maxRemaining += extra
		if d.remaining > d.maxRemaining {
			d.remaining = d.maxRemaining
		}
	}
	d.startedAt = now
	d.timerGen++
	gen := d.timerGen
	if d.timer != nil {
		d.timer.Stop()
	}
	d.timer = time.AfterFunc(d.remaining, func() { d.onTimerFire(gen) })
}
func (d *pausableDeadline) touch() {
	d.mu.Lock()
	if d.doneClosed || d.paused > 0 || d.idleBudget <= 0 || d.startedAt.IsZero() {
		d.mu.Unlock()
		return
	}
	elapsed := time.Since(d.startedAt)
	if elapsed <= 0 {
		d.mu.Unlock()
		return
	}
	minGap := d.idleBudget / 4
	zzIf(minGap > 5*time.Second, func() { minGap = 5 * time.Second })
	if elapsed < minGap {
		d.mu.Unlock()
		return
	}
	d.maxRemaining -= elapsed
	if d.maxRemaining <= 0 {
		d.maxRemaining = 0
		changed, stopParent := d.finishLocked(context.DeadlineExceeded), d.stopParent
		d.stopParent = nil
		d.mu.Unlock()
		zzIf(changed && stopParent != nil, func() { stopParent() })
		zzIf(changed && d.group != nil, func() { d.group.unregister(d) })
		return
	}
	next := d.idleBudget
	zzIf(d.maxRemaining < next, func() { next = d.maxRemaining })
	d.remaining, d.startedAt = next, time.Now()
	d.timerGen++
	gen := d.timerGen
	zzIf(d.timer != nil, func() { d.timer.Stop() })
	d.timer = time.AfterFunc(d.remaining, func() { d.onTimerFire(gen) })
	d.mu.Unlock()
}
func TouchTurnTimeout(ctx context.Context) {
	if ctx == nil {
		return
	}
	for d, _ := ctx.Value(pausableDeadlineCtxKey{}).(*pausableDeadline); d != nil; d = d.parent {
		d.touch()
	}
}
func (d *pausableDeadline) pausedDuration() time.Duration {
	if d == nil {
		return 0
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	total := d.pausedTotal
	if d.paused > 0 && !d.pauseStart.IsZero() {
		if elapsed := time.Since(d.pauseStart); elapsed > 0 {
			total += elapsed
		}
	}
	return total
}
func TurnTimeoutPausedMs(ctx context.Context) int64 {
	if ctx == nil {
		return 0
	}
	if g, _ := ctx.Value(pauseGroupCtxKey{}).(*TurnTimeoutPauseGroup); g != nil {
		return g.PausedDuration().Milliseconds()
	}
	if d, _ := ctx.Value(pausableDeadlineCtxKey{}).(*pausableDeadline); d != nil {
		return d.pausedDuration().Milliseconds()
	}
	return 0
}
func PauseTurnTimeout(ctx context.Context) func() {
	if ctx == nil {
		return func() {}
	}
	if g, _ := ctx.Value(pauseGroupCtxKey{}).(*TurnTimeoutPauseGroup); g != nil {
		return g.Pause()
	}
	var paused []*pausableDeadline
	for d, _ := ctx.Value(pausableDeadlineCtxKey{}).(*pausableDeadline); d != nil; d = d.parent {
		d.pause()
		paused = append(paused, d)
	}
	if len(paused) == 0 {
		return func() {}
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			for i := len(paused) - 1; i >= 0; i-- {
				paused[i].resume()
			}
		})
	}
}
