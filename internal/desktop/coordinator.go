package desktop

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

const OwnerIdle, OwnerAI, OwnerHuman, OwnerHumanManual, defaultControlLeaseTTL, defaultViewerFocusTTL, DefaultPhysicalUserIdleMin, DefaultPhysicalUserIdlePoll = "idle", "ai", "human", "human_manual", 15 * time.Second, 2 * time.Minute, 5 * time.Second, 250 * time.Millisecond

var physicalIdleMu sync.RWMutex
var physicalIdleFunc = nativePhysicalUserIdleDuration

func PhysicalUserIdleDuration() (time.Duration, bool) {
	physicalIdleMu.RLock()
	fn := physicalIdleFunc
	physicalIdleMu.RUnlock()
	if fn == nil {
		return 0, false
	}
	return fn()
}
func SetPhysicalIdleFunc(fn func() (time.Duration, bool)) func() {
	physicalIdleMu.Lock()
	prev := physicalIdleFunc
	physicalIdleFunc = zzPick(fn == nil, nativePhysicalUserIdleDuration, fn)
	physicalIdleMu.Unlock()
	return func() {
		physicalIdleMu.Lock()
		physicalIdleFunc = prev
		physicalIdleMu.Unlock()
	}
}

type ViewerFocus struct {
	Mode      string   `json:"mode"`
	Target    string   `json:"target,omitempty"`
	Targets   []string `json:"targets,omitempty"`
	Name      string   `json:"name,omitempty"`
	BotID     string   `json:"botId,omitempty"`
	ClientID  string   `json:"clientId,omitempty"`
	UpdatedAt string   `json:"updatedAt,omitempty"`
}
type viewerFocusEntry struct {
	focus     ViewerFocus
	updatedAt time.Time
}
type ErrControlHeld struct {
	Target, OwnerClientID, OwnerClientName string
}

func (e *ErrControlHeld) Error() string {
	if e.OwnerClientName != "" {
		return fmt.Sprintf("screen %q is currently controlled by %s", e.Target, e.OwnerClientName)
	}
	return fmt.Sprintf("screen %q is currently controlled by another client", e.Target)
}

type ScreenState struct {
	Target          string `json:"target"`
	Owner           string `json:"owner"`
	OwnerClientID   string `json:"ownerClientId,omitempty"`
	OwnerClientName string `json:"ownerClientName,omitempty"`
	BotID           string `json:"botId,omitempty"`
	BotName         string `json:"botName,omitempty"`
	TaskID          string `json:"taskId,omitempty"`
	OriginHostID    string `json:"originHostId,omitempty"`
	Since           string `json:"since,omitempty"`
}
type TakeoverRequest struct {
	ID           string `json:"id"`
	Target       string `json:"target"`
	BotID        string `json:"botId"`
	BotName      string `json:"botName,omitempty"`
	TaskID       string `json:"taskId,omitempty"`
	DeviceID     string `json:"deviceId,omitempty"`
	OriginHostID string `json:"originHostId,omitempty"`
	Reason       string `json:"reason"`
	App          string `json:"app,omitempty"`
	CreatedAt    string `json:"createdAt"`
}
type TakeoverResult struct {
	Note     string
	Replaced bool
}
type TakeoverHandle struct {
	ID       string
	Req      TakeoverRequest
	ResultCh <-chan TakeoverResult
}
type takeoverWaiter struct {
	req    TakeoverRequest
	doneCh chan TakeoverResult
}
type aiLease struct {
	botID, botName, taskID, originHostID, since string
}
type manualLease struct {
	clientID, clientName, since string
	expiresAt                   time.Time
	timer                       *time.Timer
	releasedCh                  chan struct{}
}
type Coordinator struct {
	mu                         sync.RWMutex
	takeovers                  map[string]*takeoverWaiter
	aiLeases                   map[string]*aiLease
	manualLeases               map[string]*manualLease
	viewerFocus                map[string]*viewerFocusEntry
	controlTTL, viewerFocusTTL time.Duration
	onScreenChange             func(ScreenState)
	onTakeoverChange           func([]TakeoverRequest)
	onControlRelease           func(target string)
	physicalIdleFn             func() (time.Duration, bool)
}

func NewCoordinator(onScreenChange func(ScreenState), onTakeoverChange func([]TakeoverRequest)) *Coordinator {
	return &Coordinator{takeovers: make(map[string]*takeoverWaiter), aiLeases: make(map[string]*aiLease), manualLeases: make(map[string]*manualLease), viewerFocus: make(map[string]*viewerFocusEntry), controlTTL: defaultControlLeaseTTL, viewerFocusTTL: defaultViewerFocusTTL, onScreenChange: onScreenChange, onTakeoverChange: onTakeoverChange}
}
func (c *Coordinator) SetControlReleaseHook(fn func(target string)) {
	c.mu.Lock()
	c.onControlRelease = fn
	c.mu.Unlock()
}
func (c *Coordinator) SetPhysicalIdleFunc(fn func() (time.Duration, bool)) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.physicalIdleFn = fn
	c.mu.Unlock()
}
func (c *Coordinator) physicalUserIdleDuration() (time.Duration, bool) {
	if c != nil {
		c.mu.Lock()
		fn := c.physicalIdleFn
		c.mu.Unlock()
		if fn != nil {
			return fn()
		}
	}
	return PhysicalUserIdleDuration()
}
func (c *Coordinator) WaitPhysicalUserIdle(ctx context.Context, minIdle, pollInterval time.Duration) error {
	if minIdle <= 0 {
		return nil
	}
	zzIf(ctx == nil, func() { ctx = context.Background() })
	zzIf(pollInterval <= 0, func() { pollInterval = DefaultPhysicalUserIdlePoll })
	for {
		idle, supported := c.physicalUserIdleDuration()
		if !supported || idle >= minIdle {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		wait := pollInterval
		if rem := minIdle - idle; rem > 0 && rem < wait {
			wait = rem
		}
		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
		case <-ctx.Done():
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			return ctx.Err()
		}
	}
}
func (c *Coordinator) SetControlLeaseTTL(d time.Duration) {
	if d <= 0 {
		return
	}
	c.mu.Lock()
	c.controlTTL = d
	c.mu.Unlock()
}
func (c *Coordinator) SetViewerFocusTTL(d time.Duration) {
	if d <= 0 {
		return
	}
	c.mu.Lock()
	c.viewerFocusTTL = d
	c.mu.Unlock()
}
func (c *Coordinator) SetViewerFocus(f ViewerFocus) ViewerFocus {
	now, mode := time.Now().UTC(), strings.ToLower(strings.TrimSpace(f.Mode))
	zzIf(mode != "grid", func() { mode = "single" })
	clientID := cmp.Or(strings.TrimSpace(f.ClientID), "default")
	clean := ViewerFocus{Mode: mode, Target: strings.TrimSpace(f.Target), Name: strings.TrimSpace(f.Name), BotID: strings.TrimSpace(f.BotID), ClientID: clientID, UpdatedAt: now.Format(time.RFC3339)}
	if mode == "single" {
		clean.Target = NormalizeTarget(clean.Target)
		clean.Targets = nil
	} else {
		clean.Target = ""
		for _, t := range f.Targets {
			if nt := strings.TrimSpace(t); nt != "" {
				clean.Targets = append(clean.Targets, NormalizeTarget(nt))
			}
		}
	}
	c.mu.Lock()
	zzIf(c.viewerFocus == nil, func() { c.viewerFocus = make(map[string]*viewerFocusEntry) })
	c.pruneViewerFocusLocked(now)
	c.viewerFocus[clientID] = &viewerFocusEntry{focus: clean, updatedAt: now}
	c.mu.Unlock()
	return clean
}
func (c *Coordinator) ClearViewerFocus(clientID string) {
	key := cmp.Or(strings.TrimSpace(clientID), "default")
	c.mu.Lock()
	delete(c.viewerFocus, key)
	c.mu.Unlock()
}
func (c *Coordinator) ViewerFocus(botID string) *ViewerFocus {
	now, wantBot := time.Now().UTC(), strings.TrimSpace(botID)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pruneViewerFocusLocked(now)
	var bestBot, bestAny *viewerFocusEntry
	for _, entry := range c.viewerFocus {
		zzIf(bestAny == nil || entry.updatedAt.After(bestAny.updatedAt), func() { bestAny = entry })
		if wantBot != "" && entry.focus.BotID == wantBot {
			zzIf(bestBot == nil || entry.updatedAt.After(bestBot.updatedAt), func() { bestBot = entry })
		}
	}
	chosen := bestBot
	zzIf(chosen == nil, func() { chosen = bestAny })
	if chosen == nil {
		return nil
	}
	out := chosen.focus
	zzIf(len(out.Targets) > 0, func() { out.Targets = append([]string(nil), out.Targets...) })
	return &out
}
func (c *Coordinator) pruneViewerFocusLocked(now time.Time) {
	ttl := c.viewerFocusTTL
	zzIf(ttl <= 0, func() { ttl = defaultViewerFocusTTL })
	for k, e := range c.viewerFocus {
		zzIf(now.Sub(e.updatedAt) > ttl, func() { delete(c.viewerFocus, k) })
	}
}
func (c *Coordinator) ScreenState(target string) ScreenState {
	t := NormalizeTarget(target)
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.screenStateLocked(t)
}
func (c *Coordinator) screenStateLocked(t string) ScreenState {
	var best *TakeoverRequest
	for _, w := range c.takeovers {
		if w.req.Target != t {
			continue
		}
		if best == nil || w.req.CreatedAt < best.CreatedAt {
			req := w.req
			best = &req
		}
	}
	if best != nil {
		return ScreenState{Target: t, Owner: OwnerHuman, BotID: best.BotID, BotName: best.BotName, TaskID: best.TaskID, OriginHostID: best.OriginHostID, Since: best.CreatedAt}
	}
	if ml := c.manualLeases[t]; ml != nil {
		st := ScreenState{Target: t, Owner: OwnerHumanManual, OwnerClientID: ml.clientID, OwnerClientName: ml.clientName, Since: ml.since}
		if ai := c.aiLeases[t]; ai != nil {
			st.BotID, st.BotName, st.TaskID, st.OriginHostID = ai.botID, ai.botName, ai.taskID, ai.originHostID
		}
		return st
	}
	if ai := c.aiLeases[t]; ai != nil {
		return ScreenState{Target: t, Owner: OwnerAI, BotID: ai.botID, BotName: ai.botName, TaskID: ai.taskID, OriginHostID: ai.originHostID, Since: ai.since}
	}
	return ScreenState{Target: t, Owner: OwnerIdle}
}
func (c *Coordinator) BeginAITask(target, botID, botName, taskID, originHostID string) ScreenState {
	t := NormalizeTarget(target)
	c.mu.Lock()
	c.aiLeases[t] = &aiLease{botID: strings.TrimSpace(botID), botName: strings.TrimSpace(botName), taskID: strings.TrimSpace(taskID), originHostID: strings.TrimSpace(originHostID), since: time.Now().UTC().Format(time.RFC3339Nano)}
	st, cb := c.screenStateLocked(t), c.onScreenChange
	c.mu.Unlock()
	if cb != nil {
		go cb(st)
	}
	return st
}
func (c *Coordinator) EndAITask(target, taskID string) ScreenState {
	t := NormalizeTarget(target)
	taskID = strings.TrimSpace(taskID)
	c.mu.Lock()
	cur, changed := c.aiLeases[t], false
	if cur != nil && (taskID == "" || cur.taskID == "" || cur.taskID == taskID) {
		delete(c.aiLeases, t)
		changed = true
	}
	st, cb := c.screenStateLocked(t), c.onScreenChange
	c.mu.Unlock()
	if changed && cb != nil {
		go cb(st)
	}
	return st
}
func (c *Coordinator) ClaimControl(target, clientID, clientName string, force bool) (ScreenState, error) {
	t := NormalizeTarget(target)
	clientID, clientName = strings.TrimSpace(clientID), strings.TrimSpace(clientName)
	if clientID == "" {
		return ScreenState{}, errors.New("clientId is required")
	}
	c.mu.Lock()
	existing := c.manualLeases[t]
	if existing != nil && existing.clientID != clientID && !force {
		err := &ErrControlHeld{Target: t, OwnerClientID: existing.clientID, OwnerClientName: existing.clientName}
		c.mu.Unlock()
		return ScreenState{}, err
	}
	var releaseHook func(string)
	if switchedOwner := existing != nil && existing.clientID != clientID; existing != nil {
		zzIf(existing.timer != nil, func() { existing.timer.Stop() })
		zzIf(switchedOwner, func() { releaseHook = c.onControlRelease })
	}
	ttl := c.controlTTL
	zzIf(ttl <= 0, func() { ttl = defaultControlLeaseTTL })
	var releasedCh chan struct{}
	if existing != nil && existing.releasedCh != nil {
		releasedCh = existing.releasedCh
	} else {
		releasedCh = make(chan struct{})
	}
	ml := &manualLease{clientID: clientID, clientName: clientName, since: time.Now().UTC().Format(time.RFC3339Nano), expiresAt: time.Now().Add(ttl), releasedCh: releasedCh}
	ml.timer = time.AfterFunc(ttl, func() { c.expireManualLease(t, ml) })
	c.manualLeases[t] = ml
	st, cb := c.screenStateLocked(t), c.onScreenChange
	c.mu.Unlock()
	zzIf(releaseHook != nil, func() { releaseHook(t) })
	if cb != nil {
		go cb(st)
	}
	return st, nil
}
func (c *Coordinator) refreshManualLeaseLocked(ml *manualLease) {
	ttl := c.controlTTL
	zzIf(ttl <= 0, func() { ttl = defaultControlLeaseTTL })
	ml.expiresAt = time.Now().Add(ttl)
}
func (c *Coordinator) HeartbeatControl(target, clientID string) bool {
	if c == nil {
		return false
	}
	t := NormalizeTarget(target)
	clientID = strings.TrimSpace(clientID)
	c.mu.Lock()
	defer c.mu.Unlock()
	ml := c.manualLeases[t]
	if ml == nil || (clientID != "" && ml.clientID != clientID) {
		return false
	}
	c.refreshManualLeaseLocked(ml)
	return true
}
func (c *Coordinator) AllowManualInput(target, clientID string) error {
	if c == nil {
		return nil
	}
	t := NormalizeTarget(target)
	clientID = strings.TrimSpace(clientID)
	c.mu.RLock()
	ml := c.manualLeases[t]
	if ml == nil {
		c.mu.RUnlock()
		return nil
	}
	if clientID == "" || ml.clientID != clientID {
		err := &ErrControlHeld{Target: t, OwnerClientID: ml.clientID, OwnerClientName: ml.clientName}
		c.mu.RUnlock()
		return err
	}
	c.mu.RUnlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	ml = c.manualLeases[t]
	if ml == nil {
		return nil
	}
	if clientID != "" && ml.clientID == clientID {
		c.refreshManualLeaseLocked(ml)
		return nil
	}
	return &ErrControlHeld{Target: t, OwnerClientID: ml.clientID, OwnerClientName: ml.clientName}
}
func (c *Coordinator) ReleaseControl(target, clientID string) ScreenState {
	t := NormalizeTarget(target)
	clientID = strings.TrimSpace(clientID)
	c.mu.Lock()
	ml := c.manualLeases[t]
	if ml == nil || (clientID != "" && ml.clientID != clientID) {
		st := c.screenStateLocked(t)
		c.mu.Unlock()
		return st
	}
	zzIf(ml.timer != nil, func() { ml.timer.Stop() })
	delete(c.manualLeases, t)
	zzIf(ml.releasedCh != nil, func() { close(ml.releasedCh) })
	st := c.screenStateLocked(t)
	cb, releaseHook := c.onScreenChange, c.onControlRelease
	c.mu.Unlock()
	zzIf(releaseHook != nil, func() { releaseHook(t) })
	if cb != nil {
		go cb(st)
	}
	return st
}
func (c *Coordinator) expireManualLease(t string, expected *manualLease) {
	c.mu.Lock()
	cur := c.manualLeases[t]
	if cur != expected {
		c.mu.Unlock()
		return
	}
	if rem := time.Until(cur.expiresAt); rem > 0 {
		if cur.timer != nil {
			cur.timer.Reset(rem)
		}
		c.mu.Unlock()
		return
	}
	delete(c.manualLeases, t)
	zzIf(cur.releasedCh != nil, func() { close(cur.releasedCh) })
	st, cb, releaseHook := c.screenStateLocked(t), c.onScreenChange, c.onControlRelease
	c.mu.Unlock()
	zzIf(releaseHook != nil, func() { releaseHook(t) })
	if cb != nil {
		go cb(st)
	}
}
func (c *Coordinator) WaitHumanYield(ctx context.Context, target string) error {
	if c == nil {
		return nil
	}
	zzIf(ctx == nil, func() { ctx = context.Background() })
	t := NormalizeTarget(target)
	for {
		c.mu.RLock()
		ml := c.manualLeases[t]
		var waitCh chan struct{}
		zzIf(ml != nil, func() { waitCh = ml.releasedCh })
		c.mu.RUnlock()
		if waitCh == nil {
			return nil
		}
		select {
		case <-waitCh:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
func (c *Coordinator) ListTakeovers() []TakeoverRequest {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.snapshotTakeoversLocked()
}
func (c *Coordinator) RequestTakeover(ctx context.Context, target, botID, botName, reason, app string) (string, error) {
	return c.RequestTakeoverWithTask(ctx, target, botID, botName, reason, app, "", "")
}
func (c *Coordinator) RequestTakeoverWithTask(ctx context.Context, target, botID, botName, reason, app, taskID, deviceID string) (string, error) {
	return c.RequestTakeoverWithOrigin(ctx, target, botID, botName, reason, app, taskID, deviceID, "")
}
func (c *Coordinator) StartTakeover(target, botID, botName, reason, app, taskID, deviceID, originHostID string) *TakeoverHandle {
	t := NormalizeTarget(target)
	reason = strings.TrimSpace(reason)
	reason, taskID, deviceID, originHostID = cmp.Or(reason, "Manual confirmation or sign-in required on screen"), strings.TrimSpace(taskID), strings.TrimSpace(deviceID), strings.TrimSpace(originHostID)
	id := newTakeoverID()
	w := &takeoverWaiter{req: TakeoverRequest{ID: id, Target: t, BotID: botID, BotName: botName, TaskID: taskID, DeviceID: deviceID, OriginHostID: originHostID, Reason: reason, App: app, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}, doneCh: make(chan TakeoverResult, 1)}
	c.mu.Lock()
	for oldID, oldW := range c.takeovers {
		sameTask, sameUntaggedBot := taskID != "" && oldW.req.TaskID == taskID, taskID == "" && oldW.req.TaskID == "" && botID != "" && oldW.req.BotID == botID
		if sameTask || sameUntaggedBot {
			delete(c.takeovers, oldID)
			select {
			case oldW.doneCh <- TakeoverResult{Note: "replaced by newer takeover request", Replaced: true}:
			default:
			}
		}
	}
	c.takeovers[id] = w
	st, list := c.screenStateLocked(t), c.snapshotTakeoversLocked()
	c.mu.Unlock()
	if c.onScreenChange != nil {
		go c.onScreenChange(st)
	}
	if c.onTakeoverChange != nil {
		go c.onTakeoverChange(list)
	}
	return &TakeoverHandle{ID: id, Req: w.req, ResultCh: w.doneCh}
}
func (c *Coordinator) RequestTakeoverWithOrigin(ctx context.Context, target, botID, botName, reason, app, taskID, deviceID, originHostID string) (string, error) {
	zzIf(ctx == nil, func() { ctx = context.Background() })
	h := c.StartTakeover(target, botID, botName, reason, app, taskID, deviceID, originHostID)
	select {
	case res, ok := <-h.ResultCh:
		if !ok {
			return "", context.Canceled
		}
		return res.Note, nil
	case <-ctx.Done():
		c.removeTakeover(h.ID)
		return "", ctx.Err()
	}
}
func (c *Coordinator) ResolveTakeover(idOrBotID, note string) bool {
	key := strings.TrimSpace(idOrBotID)
	if key == "" {
		return false
	}
	note = cmp.Or(strings.TrimSpace(note), "Manual action completed; please continue.")
	c.mu.Lock()
	var resolved []*takeoverWaiter
	targets := make(map[string]struct{})
	if w, ok := c.takeovers[key]; ok {
		resolved, targets[w.req.Target] = append(resolved, w), struct{}{}
		delete(c.takeovers, key)
	} else {
		for id, w := range c.takeovers {
			if w.req.BotID == key {
				resolved, targets[w.req.Target] = append(resolved, w), struct{}{}
				delete(c.takeovers, id)
			}
		}
	}
	if len(resolved) == 0 {
		c.mu.Unlock()
		return false
	}
	var states []ScreenState
	for t := range targets {
		states = append(states, c.screenStateLocked(t))
	}
	for _, w := range resolved {
		select {
		case w.doneCh <- TakeoverResult{Note: note}:
		default:
		}
	}
	list := c.snapshotTakeoversLocked()
	c.mu.Unlock()
	if c.onScreenChange != nil {
		for _, st := range states {
			st := st
			go c.onScreenChange(st)
		}
	}
	if c.onTakeoverChange != nil {
		go c.onTakeoverChange(list)
	}
	return true
}
func (c *Coordinator) CancelTakeoversByTask(taskID string) {
	if taskID = strings.TrimSpace(taskID); taskID == "" {
		return
	}
	c.mu.Lock()
	changed, targets := false, make(map[string]struct{})
	for id, w := range c.takeovers {
		if w.req.TaskID == taskID {
			targets[w.req.Target] = struct{}{}
			delete(c.takeovers, id)
			close(w.doneCh)
			changed = true
		}
	}
	var list []TakeoverRequest
	var states []ScreenState
	if changed {
		list = c.snapshotTakeoversLocked()
		for t := range targets {
			states = append(states, c.screenStateLocked(t))
		}
	}
	c.mu.Unlock()
	if changed {
		if c.onScreenChange != nil {
			for _, st := range states {
				st := st
				go c.onScreenChange(st)
			}
		}
		if c.onTakeoverChange != nil {
			go c.onTakeoverChange(list)
		}
	}
}
func (c *Coordinator) CancelTakeoversByBot(botID string) { c.cancelTakeoversByBot(botID, false) }
func (c *Coordinator) CancelMainSessionTakeoversByBot(botID string) {
	c.cancelTakeoversByBot(botID, true)
}
func (c *Coordinator) cancelTakeoversByBot(botID string, mainSessionOnly bool) {
	if strings.TrimSpace(botID) == "" {
		return
	}
	c.mu.Lock()
	changed, targets := false, make(map[string]struct{})
	for id, w := range c.takeovers {
		if w.req.BotID == botID && (!mainSessionOnly || strings.TrimSpace(w.req.TaskID) == "") {
			targets[w.req.Target] = struct{}{}
			delete(c.takeovers, id)
			close(w.doneCh)
			changed = true
		}
	}
	var list []TakeoverRequest
	var states []ScreenState
	if changed {
		list = c.snapshotTakeoversLocked()
		for t := range targets {
			states = append(states, c.screenStateLocked(t))
		}
	}
	c.mu.Unlock()
	if changed {
		if c.onScreenChange != nil {
			for _, st := range states {
				st := st
				go c.onScreenChange(st)
			}
		}
		if c.onTakeoverChange != nil {
			go c.onTakeoverChange(list)
		}
	}
}
func (c *Coordinator) removeTakeover(id string) {
	c.mu.Lock()
	w, ok := c.takeovers[id]
	var target string
	zzIf(ok, func() { target = w.req.Target })
	delete(c.takeovers, id)
	var list []TakeoverRequest
	var st ScreenState
	if ok {
		list = c.snapshotTakeoversLocked()
		st = c.screenStateLocked(target)
	}
	c.mu.Unlock()
	if ok {
		if c.onScreenChange != nil {
			go c.onScreenChange(st)
		}
		if c.onTakeoverChange != nil {
			go c.onTakeoverChange(list)
		}
	}
}
func (c *Coordinator) snapshotTakeoversLocked() []TakeoverRequest {
	out := make([]TakeoverRequest, 0, len(c.takeovers))
	for _, w := range c.takeovers {
		out = append(out, w.req)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt < out[j].CreatedAt })
	return out
}
func newTakeoverID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "to_" + hex.EncodeToString(b[:])
}
