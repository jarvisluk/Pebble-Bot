package terminal

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const StatusRunning, StatusExited, defaultReplayCapBytes, defaultTranscriptCapBytes, defaultMaxSessionsPerBot, defaultIdleTTL, defaultContextMaxBytes, defaultContextMaxLines = "running", "exited", 256 * 1024, 256 * 1024, 8, 30 * time.Minute, 4096, 80

var ErrSessionNotFound, ErrSessionClosed, ErrManagerClosed = errors.New("terminal session not found"), errors.New("terminal session is closed"), errors.New("terminal manager is closed")

type SessionInfo struct {
	ID             string `json:"id"`
	BotID          string `json:"botId"`
	TaskID         string `json:"taskId,omitempty"`
	Title          string `json:"title"`
	Target         string `json:"target"`
	Cwd            string `json:"cwd"`
	Shell          string `json:"shell"`
	Status         string `json:"status"`
	ExitCode       *int   `json:"exitCode,omitempty"`
	Cols           uint16 `json:"cols"`
	Rows           uint16 `json:"rows"`
	CreatedAt      string `json:"createdAt"`
	LastActivityAt string `json:"lastActivityAt"`
}
type CreateOptions struct {
	BotID, TaskID, Title, Target, Cwd, Shell string
	Cols, Rows                               uint16
	InitialCommand                           string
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
	zzIf(m.onEvent != nil, func() { m.onEvent(eventType, botID, info) })
}
func (m *Manager) Create(opts CreateOptions) (*Session, error) {
	botID := strings.TrimSpace(opts.BotID)
	if botID == "" {
		return nil, errors.New("botId is required")
	}
	target, cwd := cmp.Or(strings.TrimSpace(opts.Target), "local"), strings.TrimSpace(opts.Cwd)
	if cwd != "" {
		if st, err := os.Stat(cwd); err != nil || !st.IsDir() {
			cwd = ""
		}
	}
	if cwd == "" {
		if home, err := os.UserHomeDir(); err == nil {
			cwd = home
		}
	}
	shellPath := strings.TrimSpace(opts.Shell)
	zzIf(shellPath == "", func() { shellPath = defaultShellBinary() })
	cols := opts.Cols
	zzIf(cols == 0, func() { cols = 80 })
	rows := opts.Rows
	zzIf(rows == 0, func() { rows = 24 })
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
	env := buildShellEnv(botID, opts.TaskID)
	cmd, ptmx, err := startShellPTY(shellPath, cwd, env, cols, rows)
	if err != nil {
		return nil, err
	}
	now, id, title := time.Now().UTC(), newTerminalID(), strings.TrimSpace(opts.Title)
	if title == "" {
		base := filepath.Base(cwd)
		title = zzPick(base == "" || base == "." || base == "/", target, base)
	}
	sess := &Session{
		id: id, botID: botID, taskID: strings.TrimSpace(opts.TaskID), title: title, target: target, cwd: cwd, shell: shellPath, status: StatusRunning, cols: cols, rows: rows, createdAt: now, lastActivityAt: now, cmd: cmd, ptmx: ptmx, subs: make(map[uint64]chan []byte), doneCh: make(chan struct{}),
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
	go sess.readLoop(ptmx)
	go sess.waitLoop()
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
		zzIf(s.botID == botID, func() { owned = append(owned, s) })
	}
	if len(owned) < m.maxPerBot {
		return nil
	}
	sort.Slice(owned, func(i, j int) bool {
		ii := owned[i].Info()
		if ij := owned[j].Info(); (ii.Status == StatusExited) != (ij.Status == StatusExited) {
			return ii.Status == StatusExited
		}
		return owned[i].lastActivityTime().Before(owned[j].lastActivityTime())
	})
	drop := len(owned) - m.maxPerBot + 1
	out := make([]*Session, 0, drop)
	for i := 0; i < drop; i++ {
		delete(m.sessions, owned[i].id)
		out = append(out, owned[i])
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
		zzIf(botID == "" || s.botID == botID, func() { out = append(out, s.Info()) })
	}
	m.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt < out[j].CreatedAt })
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
		if !s.IsRunning() {
			continue
		}
		at := s.lastActivityTime()
		zzIf(best == nil || at.After(bestAt), func() { best, bestAt = s, at })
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
	zzIf(maxBytes <= 0, func() { maxBytes = defaultContextMaxBytes })
	m.mu.RLock()
	var candidates []*Session
	for _, s := range m.sessions {
		zzIf(s.botID == botID && s.taskID == taskID, func() { candidates = append(candidates, s) })
	}
	m.mu.RUnlock()
	if len(candidates) == 0 {
		return "", nil
	}
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].lastActivityTime().Before(candidates[j].lastActivityTime())
	})
	cursors := make(map[string]int64)
	var sections []string
	budget := maxBytes
	for _, s := range candidates {
		delta, seq, trunc := s.peekUnreadDelta(defaultContextMaxLines, budget)
		if delta == "" {
			zzIf(seq > 0, func() { cursors[s.id] = seq })
			continue
		}
		cursors[s.id] = seq
		info := s.Info()
		hdr := fmt.Sprintf("Terminal %s (%s, cwd: %s, status: %s):", info.ID, info.Target, info.Cwd, info.Status)
		block := hdr + "\n```text\n" + delta + "\n```"
		if trunc {
			block += fmt.Sprintf("\n[output truncated; inspect full tail via `pebble terminal read %s`]", info.ID)
		}
		sections = append(sections, block)
		budget -= len(delta)
		budget = max(budget, 512)
	}
	if len(sections) == 0 {
		return "", cursors
	}
	return "[Recent terminal output — user executed commands in Stage terminal]\n" + strings.Join(sections, "\n\n"), cursors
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

type Session struct {
	id, botID, taskID, target, cwd, shell        string
	createdAt                                    time.Time
	cmd                                          *exec.Cmd
	ptmx                                         *os.File
	mu                                           sync.Mutex
	title, status                                string
	exitCode                                     *int
	cols, rows                                   uint16
	lastActivityAt                               time.Time
	closed                                       bool
	replay, transcript                           []byte
	transcriptBase, transcriptEnd, lastSyncedSeq int64
	subs                                         map[uint64]chan []byte
	nextSubID                                    uint64
	doneCh                                       chan struct{}
	doneOnce                                     sync.Once
	onExit                                       func(*Session)
}

func (s *Session) ID() string     { return s.id }
func (s *Session) BotID() string  { return s.botID }
func (s *Session) TaskID() string { return s.taskID }
func (s *Session) IsRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status == StatusRunning && !s.closed
}
func (s *Session) lastActivityTime() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastActivityAt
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
	return SessionInfo{ID: s.id, BotID: s.botID, TaskID: s.taskID, Title: s.title, Target: s.target, Cwd: s.cwd, Shell: s.shell, Status: s.status, ExitCode: ec, Cols: s.cols, Rows: s.rows, CreatedAt: s.createdAt.Format(time.RFC3339), LastActivityAt: s.lastActivityAt.Format(time.RFC3339)}
}
func (s *Session) WriteInput(data []byte) error {
	if len(data) == 0 {
		return nil
	}
	s.mu.Lock()
	if s.closed || s.status != StatusRunning || s.ptmx == nil {
		s.mu.Unlock()
		return ErrSessionClosed
	}
	f := s.ptmx
	s.lastActivityAt = time.Now().UTC()
	s.mu.Unlock()
	_, err := f.Write(data)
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
	if s.closed || s.ptmx == nil {
		s.mu.Unlock()
		return ErrSessionClosed
	}
	s.cols, s.rows = cols, rows
	f := s.ptmx
	s.mu.Unlock()
	return resizeShellPTY(f, cols, rows)
}
func (s *Session) ClearDisplay() {
	s.mu.Lock()
	s.replay = nil
	s.mu.Unlock()
}
func (s *Session) Subscribe() ([]byte, <-chan []byte, <-chan struct{}, func()) {
	ch := make(chan []byte, 128)
	s.mu.Lock()
	replay := append([]byte(nil), s.replay...)
	var id uint64
	if !s.closed {
		s.nextSubID++
		id = s.nextSubID
		s.subs[id] = ch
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
				close(c)
			}
			s.mu.Unlock()
		})
	}
	return replay, ch, s.doneCh, unsub
}
func (s *Session) ReadOutput(tailLines, maxBytes int) (string, int64, bool) {
	zzIf(tailLines <= 0, func() { tailLines = 120 })
	zzIf(maxBytes <= 0, func() { maxBytes = 16 * 1024 })
	s.mu.Lock()
	raw, seq := string(s.transcript), s.transcriptEnd
	s.mu.Unlock()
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
	zzIf(startOffset > int64(len(s.transcript)), func() { startOffset = int64(len(s.transcript)) })
	raw, seq := string(s.transcript[startOffset:]), s.transcriptEnd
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
	zzIf(seq > s.lastSyncedSeq, func() { s.lastSyncedSeq = seq })
	s.mu.Unlock()
}
func (s *Session) ConsumeHandback(selection string, maxLines, maxBytes int) (string, int, bool) {
	zzIf(maxLines <= 0, func() { maxLines = defaultContextMaxLines })
	zzIf(maxBytes <= 0, func() { maxBytes = defaultContextMaxBytes })
	if sel := strings.TrimSpace(selection); sel != "" {
		cleaned := CleanForBot(sel)
		trimmed, trunc := TailLinesAndBytes(cleaned, maxLines, maxBytes)
		s.mu.Lock()
		s.lastSyncedSeq = s.transcriptEnd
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
func (s *Session) readLoop(ptmx *os.File) {
	buf := make([]byte, 8192)
	for {
		n, err := ptmx.Read(buf)
		if n > 0 {
			chunk := make([]byte, n)
			copy(chunk, buf[:n])
			s.appendOutput(chunk)
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				return
			}
			return
		}
	}
}
func appendCappedBytes(dst, chunk []byte, capBytes int) ([]byte, int) {
	if len(chunk) >= capBytes {
		dropped := len(dst) + len(chunk) - capBytes
		if cap(dst) < capBytes {
			dst = make([]byte, capBytes)
		} else {
			dst = dst[:capBytes]
		}
		copy(dst, chunk[len(chunk)-capBytes:])
		return dst, dropped
	}
	if total := len(dst) + len(chunk); total > capBytes {
		excess := total - capBytes
		keep := len(dst) - excess
		copy(dst, dst[excess:])
		dst = dst[:keep]
		dst = append(dst, chunk...)
		return dst, excess
	}
	return append(dst, chunk...), 0
}
func (s *Session) appendOutput(chunk []byte) {
	now := time.Now().UTC()
	s.mu.Lock()
	s.lastActivityAt = now
	s.replay, _ = appendCappedBytes(s.replay, chunk, defaultReplayCapBytes)
	var excess int
	s.transcript, excess = appendCappedBytes(s.transcript, chunk, defaultTranscriptCapBytes)
	s.transcriptEnd += int64(len(chunk))
	zzIf(excess > 0, func() { s.transcriptBase += int64(excess) })
	for _, ch := range s.subs {
		select {
		case ch <- chunk:
		default:
		}
	}
	s.mu.Unlock()
}
func (s *Session) waitLoop() {
	err, code := s.cmd.Wait(), 0
	if err != nil {
		code = 1
		var ee *exec.ExitError
		zzIf(errors.As(err, &ee), func() { code = ee.ExitCode() })
	}
	s.mu.Lock()
	s.status, s.exitCode = StatusExited, &code
	s.lastActivityAt = time.Now().UTC()
	if s.ptmx != nil {
		_ = s.ptmx.Close()
		s.ptmx = nil
	}
	s.mu.Unlock()
	s.doneOnce.Do(func() { close(s.doneCh) })
	zzIf(s.onExit != nil, func() { s.onExit(s) })
}
func (s *Session) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	f := s.ptmx
	s.ptmx = nil
	for id, ch := range s.subs {
		delete(s.subs, id)
		close(ch)
	}
	s.mu.Unlock()
	zzIf(f != nil, func() { _ = f.Close() })
	terminateProcessTree(s.cmd)
	s.doneOnce.Do(func() { close(s.doneCh) })
}
func normalizeExecCommand(raw string) string {
	cleaned := strings.ReplaceAll(raw, "\r\n", "\n")
	cleaned = strings.TrimRight(cleaned, "\r\n")
	if strings.TrimSpace(cleaned) == "" {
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
func buildShellEnv(botID, taskID string) []string {
	env := append([]string(nil), os.Environ()...)
	env = setEnvVar(env, "TERM", "xterm-256color")
	env = setEnvVar(env, "COLORTERM", "truecolor")
	zzIf(botID != "", func() { env = setEnvVar(env, "PEBBLE_BOT_ID", botID) })
	zzIf(taskID != "", func() { env = setEnvVar(env, "PEBBLE_TASK_ID", taskID) })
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
