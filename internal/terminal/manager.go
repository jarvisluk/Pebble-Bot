package terminal

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const StatusRunning, StatusExited, StatusDisconnected, defaultReplayCapBytes, defaultTranscriptCapBytes, defaultMaxSessionsPerBot, defaultIdleTTL, defaultContextMaxBytes, defaultContextMaxLines = "running", "exited", "disconnected", 256 * 1024, 256 * 1024, 8, 30 * time.Minute, 4096, 80

var ErrSessionNotFound, ErrSessionClosed, ErrManagerClosed = errors.New("terminal session not found"), errors.New("terminal session is closed"), errors.New("terminal manager is closed")

// DisconnectError signals that a remote terminal backend lost its transport or
// target host (distinct from a normal process exit code such as 0).
type DisconnectError struct {
	Reason string
	Err    error
}

func (e *DisconnectError) Error() string {
	if e == nil {
		return "terminal disconnected"
	}
	if e.Err != nil {
		return fmt.Sprintf("terminal disconnected (%s): %v", cmp.Or(e.Reason, "host_offline"), e.Err)
	}
	return fmt.Sprintf("terminal disconnected (%s)", cmp.Or(e.Reason, "host_offline"))
}

func (e *DisconnectError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// NewDisconnectError wraps a transport/host disconnect so waitLoop marks the
// session disconnected rather than faking Exited (0).
func NewDisconnectError(reason string, err error) error {
	return &DisconnectError{
		Reason: cmp.Or(strings.TrimSpace(reason), "host_offline"),
		Err:    err,
	}
}

type Backend interface {
	Read(p []byte) (int, error)
	Write(p []byte) (int, error)
	Resize(cols, rows uint16) error
	Wait() (int, error)
	Close() error
}
type OpenResult struct {
	Backend                               Backend
	Target, TargetName, Cwd, Shell, Title string
}
type RemoteOpener func(ctx context.Context, opts CreateOptions) (*OpenResult, error)
type localPTYBackend struct {
	cmd       *exec.Cmd
	ptmx      *os.File
	closeOnce sync.Once
}

func (b *localPTYBackend) Read(p []byte) (int, error)     { return b.ptmx.Read(p) }
func (b *localPTYBackend) Write(p []byte) (int, error)    { return b.ptmx.Write(p) }
func (b *localPTYBackend) Resize(cols, rows uint16) error { return resizeShellPTY(b.ptmx, cols, rows) }
func (b *localPTYBackend) Wait() (int, error) {
	err, code := b.cmd.Wait(), 0
	if err != nil {
		code = 1
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		}
	}
	return code, err
}
func (b *localPTYBackend) Close() error {
	var err error
	b.closeOnce.Do(func() {
		if b.ptmx != nil {
			err = b.ptmx.Close()
		}
		terminateProcessTree(b.cmd)
	})
	return err
}

type SessionInfo struct {
	ID               string `json:"id"`
	BotID            string `json:"botId"`
	TaskID           string `json:"taskId,omitempty"`
	Title            string `json:"title"`
	Target           string `json:"target"`
	TargetName       string `json:"targetName,omitempty"`
	Cwd              string `json:"cwd"`
	Shell            string `json:"shell"`
	Status           string `json:"status"`
	DisconnectReason string `json:"disconnectReason,omitempty"`
	ExitCode         *int   `json:"exitCode,omitempty"`
	Cols             uint16 `json:"cols"`
	Rows             uint16 `json:"rows"`
	CreatedAt        string `json:"createdAt"`
	LastActivityAt   string `json:"lastActivityAt"`
}
type CreateOptions struct {
	BotID, TaskID, Title, Target, TargetName, Cwd, Shell string
	HubURL, ConfigPath                                   string
	Cols, Rows                                           uint16
	InitialCommand                                       string
	RemoteOpener                                         RemoteOpener
}
type EventCallback func(eventType, botID string, info SessionInfo)
type Manager struct {
	mu                     sync.RWMutex
	sessions               map[string]*Session
	closed                 bool
	maxPerBot              int
	idleTTL                time.Duration
	onEvent                EventCallback
	reapStopCh, reapDoneCh chan struct{}
	closeOnce              sync.Once
}

func NewManager(onEvent EventCallback) *Manager {
	m := &Manager{sessions: make(map[string]*Session), maxPerBot: defaultMaxSessionsPerBot, idleTTL: defaultIdleTTL, onEvent: onEvent, reapStopCh: make(chan struct{}), reapDoneCh: make(chan struct{})}
	go m.reapLoop()
	return m
}
func (m *Manager) reapLoop() {
	defer close(m.reapDoneCh)
	ticker := time.NewTicker(1 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-m.reapStopCh:
			return
		case now := <-ticker.C:
			m.reapIdle(now)
		}
	}
}
func (m *Manager) reapIdle(now time.Time) {
	if m.idleTTL <= 0 {
		return
	}
	var toClose []*Session
	m.mu.Lock()
	for id, s := range m.sessions {
		if s.shouldReap(now, m.idleTTL) {
			delete(m.sessions, id)
			toClose = append(toClose, s)
		}
	}
	m.mu.Unlock()
	for _, s := range toClose {
		info := s.Info()
		s.Close()
		m.emit("terminal_closed", info.BotID, info)
	}
}
func (m *Manager) emit(eventType, botID string, info SessionInfo) {
	if m.onEvent != nil {
		m.onEvent(eventType, botID, info)
	}
}
func (m *Manager) Create(opts CreateOptions) (*Session, error) {
	botID := strings.TrimSpace(opts.BotID)
	if botID == "" {
		return nil, errors.New("botId is required")
	}
	target, targetName, cols := cmp.Or(strings.TrimSpace(opts.Target), "local"), strings.TrimSpace(opts.TargetName), opts.Cols
	zzSet(cols == 0, &cols, 80)
	rows := opts.Rows
	zzSet(rows == 0, &rows, 24)
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, ErrManagerClosed
	}
	evicted := m.evictExcessLocked(botID)
	m.mu.Unlock()
	for _, old := range evicted {
		info := old.Info()
		old.Close()
		m.emit("terminal_closed", info.BotID, info)
	}
	var backend Backend
	var cwd, shellPath string
	var title = strings.TrimSpace(opts.Title)
	if opts.RemoteOpener != nil {
		openOpts := opts
		openOpts.BotID, openOpts.Target, openOpts.TargetName, openOpts.Cols, openOpts.Rows = botID, target, targetName, cols, rows
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		res, err := opts.RemoteOpener(ctx, openOpts)
		cancel()
		if err != nil {
			return nil, err
		}
		if res == nil || res.Backend == nil {
			return nil, errors.New("remote terminal opener returned nil backend")
		}
		backend = res.Backend
		zzSet((strings.TrimSpace(res.Target)) != "", &target, strings.TrimSpace(res.Target))
		zzSet((strings.TrimSpace(res.TargetName)) != "", &targetName, strings.TrimSpace(res.TargetName))
		cwd, shellPath = strings.TrimSpace(res.Cwd), strings.TrimSpace(res.Shell)
		zzSet(title == "", &title, strings.TrimSpace(res.Title))
	} else {
		if cwd = strings.TrimSpace(opts.Cwd); cwd != "" {
			if st, err := os.Stat(cwd); err != nil || !st.IsDir() {
				cwd = ""
			}
		}
		if cwd == "" {
			if home, err := os.UserHomeDir(); err == nil {
				cwd = home
			}
		}
		if shellPath = strings.TrimSpace(opts.Shell); shellPath == "" {
			shellPath = defaultShellBinary()
		}
		env := buildShellEnv(opts)
		cmd, ptmx, err := startShellPTY(shellPath, cwd, env, cols, rows)
		if err != nil {
			return nil, err
		}
		backend = &localPTYBackend{cmd: cmd, ptmx: ptmx}
	}
	now, id := time.Now().UTC(), newTerminalID()
	if title == "" {
		if base := filepath.Base(cwd); cwd == "" || base == "" || base == "." || base == "/" {
			if targetName != "" {
				title = targetName
			} else {
				title = target
			}
		} else {
			title = base
		}
	}
	sess := &Session{
		id: id, botID: botID, taskID: strings.TrimSpace(opts.TaskID), title: title, target: target, targetName: targetName, cwd: cwd, shell: shellPath, status: StatusRunning, cols: cols, rows: rows, createdAt: now, createdAtStr: now.Format(time.RFC3339), lastActivityAt: now, backend: backend, replay: newByteRing(defaultReplayCapBytes), transcript: newByteRing(defaultTranscriptCapBytes), subs: make(map[uint64]chan []byte), doneCh: make(chan struct{}),
		onExit: func(s *Session) {
			info := s.Info()
			m.emit("terminal_updated", info.BotID, info)
		},
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		sess.Close()
		return nil, ErrManagerClosed
	}
	m.sessions[id] = sess
	m.mu.Unlock()
	go sess.readLoop(backend)
	go sess.waitLoop(backend)
	if initCmd := normalizeExecCommand(opts.InitialCommand); initCmd != "" {
		go func() {
			time.Sleep(150 * time.Millisecond)
			_ = sess.WriteInput([]byte(initCmd))
		}()
	}
	info := sess.Info()
	m.emit("terminal_updated", botID, info)
	return sess, nil
}
func (m *Manager) evictExcessLocked(botID string) []*Session {
	if m.maxPerBot <= 0 {
		return nil
	}
	var owned []*Session
	for _, s := range m.sessions {
		if s.botID == botID {
			owned = append(owned, s)
		}
	}
	if len(owned) < m.maxPerBot {
		return nil
	}
	type evictCandidate struct {
		sess         *Session
		exited       bool
		lastActivity time.Time
	}
	cands := make([]evictCandidate, len(owned))
	for i, s := range owned {
		s.mu.Lock()
		cands[i] = evictCandidate{
			sess:         s,
			exited:       s.status == StatusExited || s.status == StatusDisconnected,
			lastActivity: s.lastActivityAt,
		}
		s.mu.Unlock()
	}
	slices.SortFunc(cands, func(a, b evictCandidate) int {
		if a.exited != b.exited {
			if a.exited {
				return -1
			}
			return 1
		}
		return a.lastActivity.Compare(b.lastActivity)
	})
	drop := len(cands) - m.maxPerBot + 1
	out := make([]*Session, 0, drop)
	for i := 0; i < drop; i++ {
		delete(m.sessions, cands[i].sess.id)
		out = append(out, cands[i].sess)
	}
	return out
}
func (m *Manager) Get(id string) (*Session, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.sessions[strings.TrimSpace(id)]
	return s, ok
}
func (m *Manager) List(botID string) []SessionInfo {
	botID = strings.TrimSpace(botID)
	m.mu.RLock()
	out := make([]SessionInfo, 0, len(m.sessions))
	for _, s := range m.sessions {
		if botID == "" || s.botID == botID {
			out = append(out, s.Info())
		}
	}
	m.mu.RUnlock()
	slices.SortFunc(out, func(a, b SessionInfo) int { return cmp.Compare(a.CreatedAt, b.CreatedAt) })
	return out
}
func (m *Manager) FindReusable(botID, taskID, target string) (*Session, bool) {
	botID, taskID, target = strings.TrimSpace(botID), strings.TrimSpace(taskID), strings.TrimSpace(target)
	target = cmp.Or(target, "local")
	m.mu.RLock()
	defer m.mu.RUnlock()
	var best *Session
	var bestAt time.Time
	for _, s := range m.sessions {
		if s.botID != botID || s.taskID != taskID || s.target != target {
			continue
		}
		running, at := s.runningAndLastActivity()
		if !running {
			continue
		}
		if best == nil || at.After(bestAt) {
			best, bestAt = s, at
		}
	}
	return best, best != nil
}
func (m *Manager) Delete(id string) error {
	id = strings.TrimSpace(id)
	m.mu.Lock()
	s, ok := m.sessions[id]
	if !ok {
		m.mu.Unlock()
		return ErrSessionNotFound
	}
	delete(m.sessions, id)
	m.mu.Unlock()
	info := s.Info()
	s.Close()
	m.emit("terminal_closed", info.BotID, info)
	return nil
}

func matchesHostTarget(sessionTarget, offlineHostID string) bool {
	target := strings.TrimSpace(sessionTarget)
	host := strings.TrimSpace(offlineHostID)
	if target == "" || host == "" || strings.EqualFold(target, "local") {
		return false
	}
	if strings.EqualFold(target, host) {
		return true
	}
	normTarget := strings.TrimPrefix(strings.TrimPrefix(strings.ToLower(target), "host:"), "node:")
	normHost := strings.TrimPrefix(strings.TrimPrefix(strings.ToLower(host), "host:"), "node:")
	return normTarget != "" && normHost != "" && normTarget == normHost
}

// CleanupOfflineHost transitions active remote sessions targeting hostID to
// StatusDisconnected (never faking Exited(0)) and removes zombie sessions with
// no active attached viewers so stale Stage terminal tabs are cleaned up.
func (m *Manager) CleanupOfflineHost(hostID string) (disconnected []SessionInfo, closed []SessionInfo) {
	if m == nil || strings.TrimSpace(hostID) == "" {
		return nil, nil
	}
	var toDisconnect []*Session
	var toClose []*Session
	m.mu.Lock()
	for id, s := range m.sessions {
		if !matchesHostTarget(s.target, hostID) {
			continue
		}
		if s.subCount.Load() == 0 {
			delete(m.sessions, id)
			toClose = append(toClose, s)
		} else {
			toDisconnect = append(toDisconnect, s)
		}
	}
	m.mu.Unlock()
	for _, s := range toDisconnect {
		s.MarkDisconnected("host_offline")
		info := s.Info()
		disconnected = append(disconnected, info)
		m.emit("terminal_updated", info.BotID, info)
	}
	for _, s := range toClose {
		s.MarkDisconnected("host_offline")
		info := s.Info()
		s.Close()
		closed = append(closed, info)
		m.emit("terminal_closed", info.BotID, info)
	}
	return disconnected, closed
}
func (m *Manager) Close() {
	m.closeOnce.Do(func() {
		close(m.reapStopCh)
		<-m.reapDoneCh
		m.mu.Lock()
		m.closed = true
		all := make([]*Session, 0, len(m.sessions))
		for id, s := range m.sessions {
			all = append(all, s)
			delete(m.sessions, id)
		}
		m.mu.Unlock()
		for _, s := range all {
			s.Close()
		}
	})
}
func (m *Manager) PeekDeltas(botID, taskID string, maxBytes int) (string, map[string]int64) {
	botID, taskID = strings.TrimSpace(botID), strings.TrimSpace(taskID)
	if botID == "" {
		return "", nil
	}
	zzSet(maxBytes <= 0, &maxBytes, defaultContextMaxBytes)
	m.mu.RLock()
	var (
		single     *Session
		candidates []*Session
	)
	for _, s := range m.sessions {
		if s.botID != botID || s.taskID != taskID || !s.unread.Load() {
			continue
		}
		if single == nil && candidates == nil {
			single = s
		} else {
			if candidates == nil {
				candidates = []*Session{single, s}
				single = nil
			} else {
				candidates = append(candidates, s)
			}
		}
	}
	m.mu.RUnlock()
	if single == nil && len(candidates) == 0 {
		return "", nil
	}
	if len(candidates) > 1 {
		type deltaCand struct {
			sess         *Session
			lastActivity time.Time
		}
		cands := make([]deltaCand, len(candidates))
		for i, s := range candidates {
			cands[i] = deltaCand{sess: s, lastActivity: s.lastActivityTime()}
		}
		slices.SortFunc(cands, func(a, b deltaCand) int {
			return a.lastActivity.Compare(b.lastActivity)
		})
		for i, c := range cands {
			candidates[i] = c.sess
		}
	}
	var (
		cursors      map[string]int64
		out          strings.Builder
		sectionCount int
		budget       = maxBytes
	)
	processSession := func(s *Session) {
		delta, seq, trunc := s.peekUnreadDelta(defaultContextMaxLines, budget)
		if delta == "" {
			if seq > 0 {
				if cursors == nil {
					cursors = make(map[string]int64, 1)
				}
				cursors[s.id] = seq
			}
			return
		}
		if cursors == nil {
			cursors = make(map[string]int64, max(1, len(candidates)))
		}
		cursors[s.id] = seq
		info := s.Info()
		if sectionCount == 0 {
			out.WriteString("[Recent terminal output — user executed commands in Stage terminal]\n")
		} else {
			out.WriteString("\n\n")
		}
		out.WriteString("Terminal ")
		out.WriteString(info.ID)
		out.WriteString(" (")
		out.WriteString(info.Target)
		out.WriteString(", cwd: ")
		out.WriteString(info.Cwd)
		out.WriteString(", status: ")
		out.WriteString(info.Status)
		out.WriteString("):\n```text\n")
		out.WriteString(delta)
		out.WriteString("\n```")
		if trunc {
			out.WriteString("\n[output truncated; inspect full tail via `pebble terminal read ")
			out.WriteString(info.ID)
			out.WriteString("`]")
		}
		sectionCount++
		budget -= len(delta)
		budget = max(budget, 512)
	}
	if single != nil {
		processSession(single)
	} else {
		for _, s := range candidates {
			processSession(s)
		}
	}
	if sectionCount == 0 {
		return "", cursors
	}
	return out.String(), cursors
}
func (m *Manager) CommitDeltas(cursors map[string]int64) {
	if len(cursors) == 0 {
		return
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	for id, seq := range cursors {
		if s, ok := m.sessions[id]; ok {
			s.commitSyncedSeq(seq)
		}
	}
}

type byteRing struct {
	buf   []byte
	cap   int
	head  int
	count int
}

func newByteRing(capacity int) byteRing {
	return byteRing{cap: capacity}
}

func (r *byteRing) len() int { return r.count }

func (r *byteRing) clear() {
	r.buf = nil
	r.head = 0
	r.count = 0
}

func (r *byteRing) write(p []byte) int {
	if len(p) == 0 || r.cap <= 0 {
		return 0
	}
	if len(p) >= r.cap {
		dropped := r.count + len(p) - r.cap
		if len(r.buf) < r.cap {
			r.buf = make([]byte, r.cap)
		}
		copy(r.buf, p[len(p)-r.cap:])
		r.head = 0
		r.count = r.cap
		return dropped
	}
	if r.head == 0 && r.count+len(p) <= r.cap {
		if len(r.buf) == r.cap {
			copy(r.buf[r.count:], p)
			r.count += len(p)
			return 0
		}
		r.buf = append(r.buf[:r.count], p...)
		r.count = len(r.buf)
		return 0
	}
	if len(r.buf) < r.cap {
		ring := make([]byte, r.cap)
		copy(ring, r.buf[:r.count])
		r.buf = ring
		r.head = 0
	}
	writePos := r.head + r.count
	if writePos >= r.cap {
		writePos -= r.cap
	}
	first := min(len(p), r.cap-writePos)
	copy(r.buf[writePos:], p[:first])
	if first < len(p) {
		copy(r.buf[0:], p[first:])
	}
	if total := r.count + len(p); total > r.cap {
		dropped := total - r.cap
		r.head += dropped
		if r.head >= r.cap {
			r.head -= r.cap
		}
		r.count = r.cap
		return dropped
	}
	r.count += len(p)
	return 0
}

func (r *byteRing) snapshot() []byte {
	if r.count == 0 {
		return nil
	}
	out := make([]byte, r.count)
	if r.head == 0 {
		copy(out, r.buf[:r.count])
		return out
	}
	first := min(r.count, r.cap-r.head)
	copy(out, r.buf[r.head:r.head+first])
	if first < r.count {
		copy(out[first:], r.buf[:r.count-first])
	}
	return out
}

func (r *byteRing) sliceString(startOffset int64) string {
	if startOffset < 0 {
		startOffset = 0
	}
	if startOffset >= int64(r.count) {
		return ""
	}
	n := r.count - int(startOffset)
	if r.head == 0 {
		off := int(startOffset)
		return string(r.buf[off : off+n])
	}
	pos := r.head + int(startOffset)
	if pos >= r.cap {
		pos -= r.cap
	}
	first := min(n, r.cap-pos)
	if first == n {
		return string(r.buf[pos : pos+n])
	}
	var b strings.Builder
	b.Grow(n)
	b.Write(r.buf[pos : pos+first])
	b.Write(r.buf[:n-first])
	return b.String()
}

type Session struct {
	id, botID, taskID, target, targetName, cwd, shell string
	createdAt                                         time.Time
	createdAtStr                                      string
	backend                                           Backend
	mu                                                sync.Mutex
	title, status, disconnectReason                   string
	exitCode                                          *int
	cols, rows                                        uint16
	lastActivityAt                                    time.Time
	lastActivityStr                                   string
	lastActivityStrUnix                               int64
	closed                                            bool
	replay, transcript                                byteRing
	transcriptBase, transcriptEnd, lastSyncedSeq      int64
	unread                                            atomic.Bool
	subs                                              map[uint64]chan []byte
	subCount                                          atomic.Int32
	nextSubID                                         uint64
	doneCh                                            chan struct{}
	doneOnce                                          sync.Once
	onExit                                            func(*Session)
}

func (s *Session) ID() string     { return s.id }
func (s *Session) BotID() string  { return s.botID }
func (s *Session) TaskID() string { return s.taskID }
func (s *Session) IsRunning() bool {
	s.mu.Lock()
	running := s.status == StatusRunning && !s.closed
	s.mu.Unlock()
	return running
}
func (s *Session) runningAndLastActivity() (bool, time.Time) {
	s.mu.Lock()
	running, at := s.status == StatusRunning && !s.closed, s.lastActivityAt
	s.mu.Unlock()
	return running, at
}
func (s *Session) lastActivityTime() time.Time {
	s.mu.Lock()
	at := s.lastActivityAt
	s.mu.Unlock()
	return at
}
func (s *Session) shouldReap(now time.Time, ttl time.Duration) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.subs) > 0 {
		return false
	}
	return now.Sub(s.lastActivityAt) > ttl
}
func (s *Session) Info() SessionInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ec *int
	if s.exitCode != nil {
		v := *s.exitCode
		ec = &v
	}
	createdStr := s.createdAtStr
	if createdStr == "" {
		createdStr = s.createdAt.Format(time.RFC3339)
		s.createdAtStr = createdStr
	}
	lastUnix := s.lastActivityAt.Unix()
	if s.lastActivityStr == "" || s.lastActivityStrUnix != lastUnix {
		s.lastActivityStr = s.lastActivityAt.Format(time.RFC3339)
		s.lastActivityStrUnix = lastUnix
	}
	return SessionInfo{ID: s.id, BotID: s.botID, TaskID: s.taskID, Title: s.title, Target: s.target, TargetName: s.targetName, Cwd: s.cwd, Shell: s.shell, Status: s.status, DisconnectReason: s.disconnectReason, ExitCode: ec, Cols: s.cols, Rows: s.rows, CreatedAt: createdStr, LastActivityAt: s.lastActivityStr}
}
func (s *Session) WriteInput(data []byte) error {
	if len(data) == 0 {
		return nil
	}
	s.mu.Lock()
	if s.closed || s.status != StatusRunning || s.backend == nil {
		s.mu.Unlock()
		return ErrSessionClosed
	}
	b := s.backend
	s.lastActivityAt = time.Now().UTC()
	s.mu.Unlock()
	_, err := b.Write(data)
	return err
}
func (s *Session) ExecCommand(command string) error {
	payload := normalizeExecCommand(command)
	if payload == "" {
		return errors.New("command is required")
	}
	return s.WriteInput([]byte(payload))
}
func (s *Session) Resize(cols, rows uint16) error {
	if cols == 0 || rows == 0 {
		return nil
	}
	s.mu.Lock()
	if s.closed || s.backend == nil {
		s.mu.Unlock()
		return ErrSessionClosed
	}
	s.cols, s.rows = cols, rows
	b := s.backend
	s.mu.Unlock()
	return b.Resize(cols, rows)
}
func (s *Session) ClearDisplay() {
	s.mu.Lock()
	s.replay.clear()
	s.mu.Unlock()
}
func (s *Session) Subscribe() ([]byte, <-chan []byte, <-chan struct{}, func()) {
	ch := make(chan []byte, 128)
	s.mu.Lock()
	replay := s.replay.snapshot()
	var id uint64
	if !s.closed {
		s.nextSubID++
		id = s.nextSubID
		s.subs[id] = ch
		s.subCount.Store(int32(len(s.subs)))
	} else {
		close(ch)
	}
	s.mu.Unlock()
	var unsubOnce sync.Once
	unsub := func() {
		unsubOnce.Do(func() {
			s.mu.Lock()
			if c, ok := s.subs[id]; ok {
				delete(s.subs, id)
				s.subCount.Store(int32(len(s.subs)))
				close(c)
			}
			s.mu.Unlock()
		})
	}
	return replay, ch, s.doneCh, unsub
}
func (r *byteRing) byteAt(logicalIdx int) byte {
	pos := r.head + logicalIdx
	if pos >= r.cap {
		pos -= r.cap
	}
	return r.buf[pos]
}

// tailStartOffset scans backward from the end of the ring to find a '\n'-aligned
// logical start offset covering at least wantNewlines newlines (capped by
// maxWindowBytes). Returns 0 when the full ring should be read.
func (r *byteRing) tailStartOffset(wantNewlines, maxWindowBytes int) int64 {
	if r.count <= 0 || maxWindowBytes <= 0 {
		return 0
	}
	limit := 0
	if r.count > maxWindowBytes {
		limit = r.count - maxWindowBytes
	}
	length := r.count - limit
	physStart := r.head + limit
	if physStart >= r.cap {
		physStart -= r.cap
	}
	var seg1, seg2 []byte
	var seg1Logical, seg2Logical int
	if physStart+length <= r.cap {
		seg1 = r.buf[physStart : physStart+length]
		seg1Logical = limit
	} else {
		firstLen := r.cap - physStart
		seg1 = r.buf[physStart:r.cap]
		seg1Logical = limit
		seg2 = r.buf[:length-firstLen]
		seg2Logical = limit + firstLen
	}
	nlCount := 0
	scanBack := func(seg []byte, logicalStart int) (int64, bool) {
		end := len(seg)
		for end > 0 {
			idx := bytes.LastIndexByte(seg[:end], '\n')
			if idx < 0 {
				return 0, false
			}
			nlCount++
			if nlCount >= wantNewlines {
				return int64(logicalStart + idx + 1), true
			}
			end = idx
		}
		return 0, false
	}
	if len(seg2) > 0 {
		if off, ok := scanBack(seg2, seg2Logical); ok {
			return off
		}
	}
	if off, ok := scanBack(seg1, seg1Logical); ok {
		return off
	}
	if limit == 0 {
		return 0
	}
	if idx := bytes.IndexByte(seg1, '\n'); idx >= 0 {
		return int64(seg1Logical + idx + 1)
	}
	if len(seg2) > 0 {
		if idx := bytes.IndexByte(seg2, '\n'); idx >= 0 {
			return int64(seg2Logical + idx + 1)
		}
	}
	return 0
}

func hasCrossBoundaryTailConstruct(raw string) bool {
	if endIdx := strings.Index(raw, "-----END "); endIdx >= 0 {
		beginIdx := strings.Index(raw, "-----BEGIN ")
		if beginIdx < 0 || beginIdx > endIdx {
			return true
		}
	}
	if stIdx := strings.Index(raw, "\x1b\\"); stIdx >= 0 {
		oscIdx := strings.Index(raw, "\x1b]")
		if oscIdx < 0 || oscIdx > stIdx {
			return true
		}
	}
	return false
}

func (s *Session) ReadOutput(tailLines, maxBytes int) (string, int64, bool) {
	zzSet(tailLines <= 0, &tailLines, 120)
	zzSet(maxBytes <= 0, &maxBytes, 16*1024)
	windowBytes := max(maxBytes*4, 32*1024)
	s.mu.Lock()
	startOff := int64(0)
	if s.transcript.len() > windowBytes {
		startOff = s.transcript.tailStartOffset(tailLines+8, windowBytes)
	}
	raw, seq := s.transcript.sliceString(startOff), s.transcriptEnd
	s.mu.Unlock()
	if startOff > 0 {
		if !hasCrossBoundaryTailConstruct(raw) {
			cleaned := CleanForBot(raw)
			trimmed, truncated := TailLinesAndBytes(cleaned, tailLines, maxBytes)
			if truncated {
				return trimmed, seq, true
			}
		}
		// Tail window crossed a multi-line construct or had too few surviving
		// lines/bytes (e.g. collapsed blank lines); fall back to the full
		// transcript to guarantee exact output.
		s.mu.Lock()
		raw, seq = s.transcript.sliceString(0), s.transcriptEnd
		s.mu.Unlock()
	}
	cleaned := CleanForBot(raw)
	trimmed, truncated := TailLinesAndBytes(cleaned, tailLines, maxBytes)
	return trimmed, seq, truncated
}
func (s *Session) peekUnreadDelta(maxLines, maxBytes int) (string, int64, bool) {
	s.mu.Lock()
	if s.transcriptEnd <= s.lastSyncedSeq {
		seq := s.transcriptEnd
		s.mu.Unlock()
		return "", seq, false
	}
	startOffset := s.lastSyncedSeq - s.transcriptBase
	startOffset = max(startOffset, 0)
	tLen := int64(s.transcript.len())
	zzSet(startOffset > tLen, &startOffset, tLen)
	raw, seq := s.transcript.sliceString(startOffset), s.transcriptEnd
	s.mu.Unlock()
	cleaned := CleanForBot(raw)
	if cleaned == "" {
		return "", seq, false
	}
	trimmed, truncated := TailLinesAndBytes(cleaned, maxLines, maxBytes)
	return trimmed, seq, truncated
}
func (s *Session) commitSyncedSeq(seq int64) {
	s.mu.Lock()
	zzSet(seq > s.lastSyncedSeq, &s.lastSyncedSeq, seq)
	if s.lastSyncedSeq >= s.transcriptEnd {
		s.unread.Store(false)
	}
	s.mu.Unlock()
}
func (s *Session) ConsumeHandback(selection string, maxLines, maxBytes int) (string, int, bool) {
	zzSet(maxLines <= 0, &maxLines, defaultContextMaxLines)
	zzSet(maxBytes <= 0, &maxBytes, defaultContextMaxBytes)
	if sel := strings.TrimSpace(selection); sel != "" {
		cleaned := CleanForBot(sel)
		trimmed, trunc := TailLinesAndBytes(cleaned, maxLines, maxBytes)
		s.mu.Lock()
		s.lastSyncedSeq = s.transcriptEnd
		s.unread.Store(false)
		s.mu.Unlock()
		return trimmed, countLines(trimmed), trunc
	}
	if delta, seq, trunc := s.peekUnreadDelta(maxLines, maxBytes); delta != "" {
		s.commitSyncedSeq(seq)
		return delta, countLines(delta), trunc
	}
	tail, endSeq, tailTrunc := s.ReadOutput(maxLines, maxBytes)
	s.commitSyncedSeq(endSeq)
	return tail, countLines(tail), tailTrunc
}
func (s *Session) readLoop(b Backend) {
	buf := make([]byte, 32*1024)
	for {
		n, err := b.Read(buf)
		if n > 0 {
			s.appendOutput(buf[:n])
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				return
			}
			return
		}
	}
}
func (s *Session) appendOutput(data []byte) {
	now := time.Now().UTC()
	var chunk []byte
	if s.subCount.Load() > 0 {
		chunk = make([]byte, len(data))
		copy(chunk, data)
	}
	s.mu.Lock()
	if s.replay.cap == 0 {
		s.replay.cap = defaultReplayCapBytes
	}
	if s.transcript.cap == 0 {
		s.transcript.cap = defaultTranscriptCapBytes
	}
	s.lastActivityAt = now
	s.replay.write(data)
	excess := s.transcript.write(data)
	s.transcriptEnd += int64(len(data))
	if excess > 0 {
		s.transcriptBase += int64(excess)
	}
	if s.transcriptEnd > s.lastSyncedSeq {
		s.unread.Store(true)
	}
	if len(s.subs) > 0 {
		if chunk == nil {
			chunk = make([]byte, len(data))
			copy(chunk, data)
		}
		for _, ch := range s.subs {
			select {
			case ch <- chunk:
			default:
			}
		}
	}
	s.mu.Unlock()
}
func (s *Session) MarkDisconnected(reason string) {
	reason = cmp.Or(strings.TrimSpace(reason), "host_offline")
	s.mu.Lock()
	if s.status == StatusExited {
		s.mu.Unlock()
		return
	}
	s.status = StatusDisconnected
	s.disconnectReason = reason
	s.exitCode = nil
	s.lastActivityAt = time.Now().UTC()
	cur := s.backend
	s.backend = nil
	s.mu.Unlock()
	if cur != nil {
		_ = cur.Close()
	}
	s.doneOnce.Do(func() { close(s.doneCh) })
}
func (s *Session) waitLoop(b Backend) {
	code, err := b.Wait()
	var discErr *DisconnectError
	isDisc := errors.As(err, &discErr)
	s.mu.Lock()
	if s.status == StatusDisconnected {
		// Already transitioned by CleanupOfflineHost; never overwrite with Exited(0).
	} else if isDisc {
		s.status = StatusDisconnected
		s.disconnectReason = cmp.Or(strings.TrimSpace(discErr.Reason), "host_offline")
		s.exitCode = nil
	} else {
		s.status, s.exitCode = StatusExited, &code
		s.disconnectReason = ""
	}
	s.lastActivityAt = time.Now().UTC()
	cur := s.backend
	s.backend = nil
	s.mu.Unlock()
	if cur != nil {
		_ = cur.Close()
	}
	s.doneOnce.Do(func() { close(s.doneCh) })
	if s.onExit != nil {
		s.onExit(s)
	}
}
func (s *Session) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	b := s.backend
	s.backend = nil
	for id, ch := range s.subs {
		delete(s.subs, id)
		close(ch)
	}
	s.subCount.Store(0)
	s.mu.Unlock()
	if b != nil {
		_ = b.Close()
	}
	s.doneOnce.Do(func() { close(s.doneCh) })
}
func normalizeExecCommand(raw string) string {
	cleaned := strings.ReplaceAll(raw, "\r\n", "\n")
	if cleaned = strings.TrimRight(cleaned, "\r\n"); strings.TrimSpace(cleaned) == "" {
		return ""
	}
	return cleaned + "\n"
}
func countLines(s string) int {
	if s == "" {
		return 0
	}
	return strings.Count(s, "\n") + 1
}
var stageTerminalStrippedEnvKeys = map[string]bool{
	"PEBBLE_BOT_ID":                 true,
	"BOT_HUB_BOT_ID":                true,
	"PEBBLE_TASK_ID":                true,
	"PEBBLE_TASK_KIND":              true,
	"PEBBLE_REPLY_TO_BOT_ID":        true,
	"PEBBLE_API_TOKEN":              true,
	"BOT_HUB_API_TOKEN":             true,
	"PEBBLE_API_TOKEN_FILE":         true,
	"BOT_HUB_API_TOKEN_FILE":        true,
	"PEBBLE_MCP_ROLE":               true,
	"BOT_HUB_MCP_ROLE":              true,
	"PEBBLE_MCP_TOOLSET":            true,
	"PEBBLE_HOP":                    true,
	"BOT_HUB_HOP":                   true,
	"PEBBLE_DEVICE_ID":              true,
	"PEBBLE_RIPPLE_ID":              true,
	"PEBBLE_RIPPLE_ALIAS":           true,
	"PEBBLE_RIPPLE_ROLE":            true,
	"PEBBLE_COORDINATOR_CAN_APPROVE": true,
}

func buildShellEnv(opts CreateOptions) []string {
	rawEnv := os.Environ()
	env := make([]string, 0, len(rawEnv)+8)
	for _, item := range rawEnv {
		if k, _, ok := strings.Cut(item, "="); ok && stageTerminalStrippedEnvKeys[k] {
			continue
		}
		env = append(env, item)
	}
	env = setEnvVar(env, "TERM", "xterm-256color")
	env = setEnvVar(env, "COLORTERM", "truecolor")
	env = setEnvVar(env, "PEBBLE_STAGE_TERMINAL", "1")
	if botID := strings.TrimSpace(opts.BotID); botID != "" {
		env = setEnvVar(env, "PEBBLE_STAGE_BOT_ID", botID)
	}
	if taskID := strings.TrimSpace(opts.TaskID); taskID != "" {
		env = setEnvVar(env, "PEBBLE_STAGE_TASK_ID", taskID)
	}
	if hubURL := strings.TrimRight(strings.TrimSpace(opts.HubURL), "/"); hubURL != "" {
		env = setEnvVar(env, "PEBBLE_URL", hubURL)
	}
	if cfgPath := strings.TrimSpace(opts.ConfigPath); cfgPath != "" {
		env = setEnvVar(env, "PEBBLE_CONFIG", cfgPath)
	}
	return env
}
func setEnvVar(env []string, key, val string) []string {
	prefix := key + "="
	for i, item := range env {
		if strings.HasPrefix(item, prefix) {
			env[i] = prefix + val
			return env
		}
	}
	return append(env, prefix+val)
}
func newTerminalID() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("term_%d_%s", time.Now().UTC().UnixMilli(), hex.EncodeToString(b[:]))
}
