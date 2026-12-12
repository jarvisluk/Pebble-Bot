package desktop

import (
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

const (
	OwnerIdle        = "idle"
	OwnerAI          = "ai"
	OwnerHuman       = "human"
	OwnerHumanManual = "human_manual"

	defaultControlLeaseTTL = 15 * time.Second
	defaultViewerFocusTTL  = 2 * time.Minute
)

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
	Target          string
	OwnerClientID   string
	OwnerClientName string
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

type takeoverWaiter struct {
	req    TakeoverRequest
	doneCh chan string
}

type aiLease struct {
	botID        string
	botName      string
	taskID       string
	originHostID string
	since        string
}

type manualLease struct {
	clientID   string
	clientName string
	since      string
	expiresAt  time.Time
	timer      *time.Timer
	releasedCh chan struct{}
}

type Coordinator struct {
	mu               sync.Mutex
	takeovers        map[string]*takeoverWaiter
	aiLeases         map[string]*aiLease
	manualLeases     map[string]*manualLease
	viewerFocus      map[string]*viewerFocusEntry
	controlTTL       time.Duration
	viewerFocusTTL   time.Duration
	onScreenChange   func(ScreenState)
	onTakeoverChange func([]TakeoverRequest)
	onControlRelease func(target string)
}

func NewCoordinator(
	onScreenChange func(ScreenState),
	onTakeoverChange func([]TakeoverRequest),
) *Coordinator {
	return &Coordinator{
		takeovers:        make(map[string]*takeoverWaiter),
		aiLeases:         make(map[string]*aiLease),
		manualLeases:     make(map[string]*manualLease),
		viewerFocus:      make(map[string]*viewerFocusEntry),
		controlTTL:       defaultControlLeaseTTL,
		viewerFocusTTL:   defaultViewerFocusTTL,
		onScreenChange:   onScreenChange,
		onTakeoverChange: onTakeoverChange,
	}
}

func (c *Coordinator) SetControlReleaseHook(fn func(target string)) {
	c.mu.Lock()
	c.onControlRelease = fn
	c.mu.Unlock()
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
	now := time.Now().UTC()
	mode := strings.ToLower(strings.TrimSpace(f.Mode))
	if mode != "grid" {
		mode = "single"
	}
	clientID := strings.TrimSpace(f.ClientID)
	if clientID == "" {
		clientID = "default"
	}
	clean := ViewerFocus{
		Mode:      mode,
		Target:    strings.TrimSpace(f.Target),
		Name:      strings.TrimSpace(f.Name),
		BotID:     strings.TrimSpace(f.BotID),
		ClientID:  clientID,
		UpdatedAt: now.Format(time.RFC3339),
	}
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
	if c.viewerFocus == nil {
		c.viewerFocus = make(map[string]*viewerFocusEntry)
	}
	c.pruneViewerFocusLocked(now)
	c.viewerFocus[clientID] = &viewerFocusEntry{
		focus:     clean,
		updatedAt: now,
	}
	c.mu.Unlock()
	return clean
}

func (c *Coordinator) ClearViewerFocus(clientID string) {
	key := strings.TrimSpace(clientID)
	if key == "" {
		key = "default"
	}
	c.mu.Lock()
	delete(c.viewerFocus, key)
	c.mu.Unlock()
}

func (c *Coordinator) ViewerFocus(botID string) *ViewerFocus {
	now := time.Now().UTC()
	wantBot := strings.TrimSpace(botID)

	c.mu.Lock()
	defer c.mu.Unlock()
	c.pruneViewerFocusLocked(now)

	var bestBot *viewerFocusEntry
	var bestAny *viewerFocusEntry
	for _, entry := range c.viewerFocus {
		if bestAny == nil || entry.updatedAt.After(bestAny.updatedAt) {
			bestAny = entry
		}
		if wantBot != "" && entry.focus.BotID == wantBot {
			if bestBot == nil || entry.updatedAt.After(bestBot.updatedAt) {
				bestBot = entry
			}
		}
	}
	chosen := bestBot
	if chosen == nil {
		chosen = bestAny
	}
	if chosen == nil {
		return nil
	}
	out := chosen.focus
	if len(out.Targets) > 0 {
		out.Targets = append([]string(nil), out.Targets...)
	}
	return &out
}

func (c *Coordinator) pruneViewerFocusLocked(now time.Time) {
	ttl := c.viewerFocusTTL
	if ttl <= 0 {
		ttl = defaultViewerFocusTTL
	}
	for k, e := range c.viewerFocus {
		if now.Sub(e.updatedAt) > ttl {
			delete(c.viewerFocus, k)
		}
	}
}

func (c *Coordinator) ScreenState(target string) ScreenState {
	t := NormalizeTarget(target)
	c.mu.Lock()
	defer c.mu.Unlock()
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
		return ScreenState{
			Target:       t,
			Owner:        OwnerHuman,
			BotID:        best.BotID,
			BotName:      best.BotName,
			TaskID:       best.TaskID,
			OriginHostID: best.OriginHostID,
			Since:        best.CreatedAt,
		}
	}
	if ml := c.manualLeases[t]; ml != nil {
		st := ScreenState{
			Target:          t,
			Owner:           OwnerHumanManual,
			OwnerClientID:   ml.clientID,
			OwnerClientName: ml.clientName,
			Since:           ml.since,
		}
		if ai := c.aiLeases[t]; ai != nil {
			st.BotID = ai.botID
			st.BotName = ai.botName
			st.TaskID = ai.taskID
			st.OriginHostID = ai.originHostID
		}
		return st
	}
	if ai := c.aiLeases[t]; ai != nil {
		return ScreenState{
			Target:       t,
			Owner:        OwnerAI,
			BotID:        ai.botID,
			BotName:      ai.botName,
			TaskID:       ai.taskID,
			OriginHostID: ai.originHostID,
			Since:        ai.since,
		}
	}
	return ScreenState{Target: t, Owner: OwnerIdle}
}

func (c *Coordinator) BeginAITask(target, botID, botName, taskID, originHostID string) ScreenState {
	t := NormalizeTarget(target)
	c.mu.Lock()
	c.aiLeases[t] = &aiLease{
		botID:        strings.TrimSpace(botID),
		botName:      strings.TrimSpace(botName),
		taskID:       strings.TrimSpace(taskID),
		originHostID: strings.TrimSpace(originHostID),
		since:        time.Now().UTC().Format(time.RFC3339Nano),
	}
	st := c.screenStateLocked(t)
	cb := c.onScreenChange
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
	cur := c.aiLeases[t]
	changed := false
	if cur != nil && (taskID == "" || cur.taskID == "" || cur.taskID == taskID) {
		delete(c.aiLeases, t)
		changed = true
	}
	st := c.screenStateLocked(t)
	cb := c.onScreenChange
	c.mu.Unlock()
	if changed && cb != nil {
		go cb(st)
	}
	return st
}

func (c *Coordinator) ClaimControl(target, clientID, clientName string, force bool) (ScreenState, error) {
	t := NormalizeTarget(target)
	clientID = strings.TrimSpace(clientID)
	clientName = strings.TrimSpace(clientName)
	if clientID == "" {
		return ScreenState{}, errors.New("clientId is required")
	}
	c.mu.Lock()
	existing := c.manualLeases[t]
	if existing != nil && existing.clientID != clientID && !force {
		err := &ErrControlHeld{
			Target:          t,
			OwnerClientID:   existing.clientID,
			OwnerClientName: existing.clientName,
		}
		c.mu.Unlock()
		return ScreenState{}, err
	}
	var releaseHook func(string)
	switchedOwner := existing != nil && existing.clientID != clientID
	if existing != nil {
		if existing.timer != nil {
			existing.timer.Stop()
		}
		if switchedOwner {
			releaseHook = c.onControlRelease
		}
	}
	ttl := c.controlTTL
	if ttl <= 0 {
		ttl = defaultControlLeaseTTL
	}
	var releasedCh chan struct{}
	if existing != nil && existing.releasedCh != nil {
		releasedCh = existing.releasedCh
	} else {
		releasedCh = make(chan struct{})
	}
	ml := &manualLease{
		clientID:   clientID,
		clientName: clientName,
		since:      time.Now().UTC().Format(time.RFC3339Nano),
		expiresAt:  time.Now().Add(ttl),
		releasedCh: releasedCh,
	}
	ml.timer = time.AfterFunc(ttl, func() {
		c.expireManualLease(t, ml)
	})
	c.manualLeases[t] = ml
	st := c.screenStateLocked(t)
	cb := c.onScreenChange
	c.mu.Unlock()

	if releaseHook != nil {
		releaseHook(t)
	}
	if cb != nil {
		go cb(st)
	}
	return st, nil
}

func (c *Coordinator) HeartbeatControl(target, clientID string) bool {
	t := NormalizeTarget(target)
	clientID = strings.TrimSpace(clientID)
	c.mu.Lock()
	defer c.mu.Unlock()
	ml := c.manualLeases[t]
	if ml == nil || (clientID != "" && ml.clientID != clientID) {
		return false
	}
	ttl := c.controlTTL
	if ttl <= 0 {
		ttl = defaultControlLeaseTTL
	}
	ml.expiresAt = time.Now().Add(ttl)
	if ml.timer != nil {
		ml.timer.Reset(ttl)
	}
	return true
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
	if ml.timer != nil {
		ml.timer.Stop()
	}
	delete(c.manualLeases, t)
	if ml.releasedCh != nil {
		close(ml.releasedCh)
	}
	st := c.screenStateLocked(t)
	cb := c.onScreenChange
	releaseHook := c.onControlRelease
	c.mu.Unlock()

	if releaseHook != nil {
		releaseHook(t)
	}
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
	delete(c.manualLeases, t)
	if cur.releasedCh != nil {
		close(cur.releasedCh)
	}
	st := c.screenStateLocked(t)
	cb := c.onScreenChange
	releaseHook := c.onControlRelease
	c.mu.Unlock()

	if releaseHook != nil {
		releaseHook(t)
	}
	if cb != nil {
		go cb(st)
	}
}

func (c *Coordinator) WaitHumanYield(ctx context.Context, target string) error {
	t := NormalizeTarget(target)
	for {
		c.mu.Lock()
		ml := c.manualLeases[t]
		var waitCh chan struct{}
		if ml != nil {
			waitCh = ml.releasedCh
		}
		c.mu.Unlock()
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

func (c *Coordinator) RequestTakeoverWithOrigin(ctx context.Context, target, botID, botName, reason, app, taskID, deviceID, originHostID string) (string, error) {
	t := NormalizeTarget(target)
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "Manual confirmation or sign-in required on screen"
	}
	taskID = strings.TrimSpace(taskID)
	deviceID = strings.TrimSpace(deviceID)
	originHostID = strings.TrimSpace(originHostID)
	id := newTakeoverID()
	w := &takeoverWaiter{
		req: TakeoverRequest{
			ID:           id,
			Target:       t,
			BotID:        botID,
			BotName:      botName,
			TaskID:       taskID,
			DeviceID:     deviceID,
			OriginHostID: originHostID,
			Reason:       reason,
			App:          app,
			CreatedAt:    time.Now().UTC().Format(time.RFC3339Nano),
		},
		doneCh: make(chan string, 1),
	}

	c.mu.Lock()
	for oldID, oldW := range c.takeovers {
		sameTask := taskID != "" && oldW.req.TaskID == taskID
		sameUntaggedBot := taskID == "" && oldW.req.TaskID == "" && botID != "" && oldW.req.BotID == botID
		if sameTask || sameUntaggedBot {
			delete(c.takeovers, oldID)
			select {
			case oldW.doneCh <- "replaced by newer takeover request":
			default:
			}
		}
	}
	c.takeovers[id] = w
	st := c.screenStateLocked(t)
	list := c.snapshotTakeoversLocked()
	c.mu.Unlock()

	if c.onScreenChange != nil {
		go c.onScreenChange(st)
	}
	if c.onTakeoverChange != nil {
		go c.onTakeoverChange(list)
	}

	select {
	case note, ok := <-w.doneCh:
		if !ok {
			return "", context.Canceled
		}
		return note, nil
	case <-ctx.Done():
		c.removeTakeover(id)
		return "", ctx.Err()
	}
}

func (c *Coordinator) ResolveTakeover(idOrBotID, note string) bool {
	key := strings.TrimSpace(idOrBotID)
	if key == "" {
		return false
	}
	note = strings.TrimSpace(note)
	if note == "" {
		note = "Manual action completed; please continue."
	}
	c.mu.Lock()
	var resolved []*takeoverWaiter
	targets := make(map[string]struct{})
	if w, ok := c.takeovers[key]; ok {
		resolved = append(resolved, w)
		targets[w.req.Target] = struct{}{}
		delete(c.takeovers, key)
	} else {
		for id, w := range c.takeovers {
			if w.req.BotID == key {
				resolved = append(resolved, w)
				targets[w.req.Target] = struct{}{}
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
		case w.doneCh <- note:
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
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return
	}
	c.mu.Lock()
	changed := false
	targets := make(map[string]struct{})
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

func (c *Coordinator) CancelTakeoversByBot(botID string) {
	if strings.TrimSpace(botID) == "" {
		return
	}
	c.mu.Lock()
	changed := false
	targets := make(map[string]struct{})
	for id, w := range c.takeovers {
		if w.req.BotID == botID {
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
	if ok {
		target = w.req.Target
	}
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
