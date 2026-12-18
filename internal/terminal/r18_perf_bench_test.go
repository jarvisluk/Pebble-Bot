package terminal

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func (m *Manager) peekDeltasBaseline(botID, taskID string, maxBytes int) (string, map[string]int64) {
	botID, taskID = strings.TrimSpace(botID), strings.TrimSpace(taskID)
	if botID == "" {
		return "", nil
	}
	zzSet(maxBytes <= 0, &maxBytes, defaultContextMaxBytes)
	m.mu.RLock()
	var candidates []*Session
	for _, s := range m.sessions {
		if s.botID == botID && s.taskID == taskID {
			candidates = append(candidates, s)
		}
	}
	m.mu.RUnlock()
	if len(candidates) == 0 {
		return "", nil
	}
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
	cursors := make(map[string]int64, len(cands))
	for _, c := range cands {
		s := c.sess
		delta, seq, _ := s.peekUnreadDelta(defaultContextMaxLines, maxBytes)
		if delta == "" {
			if seq > 0 {
				cursors[s.id] = seq
			}
			continue
		}
		cursors[s.id] = seq
	}
	return "", cursors
}

func TestR18PeekDeltasUnreadFastPath(t *testing.T) {
	m := NewManager(nil)
	defer m.Close()

	s := &Session{
		id:             "term-r18-1",
		botID:          "bot-1",
		taskID:         "task-1",
		target:         "local",
		cwd:            "/tmp",
		status:         StatusRunning,
		createdAt:      time.Now().UTC(),
		lastActivityAt: time.Now().UTC(),
		doneCh:         make(chan struct{}),
	}
	m.mu.Lock()
	m.sessions[s.id] = s
	m.mu.Unlock()

	if delta, cursors := m.PeekDeltas("bot-1", "task-1", 4096); delta != "" || len(cursors) != 0 {
		t.Fatalf("expected empty idle PeekDeltas, got delta=%q cursors=%v", delta, cursors)
	}
	s.appendOutput([]byte("hello world\n"))
	delta, cursors := m.PeekDeltas("bot-1", "task-1", 4096)
	if !strings.Contains(delta, "hello world") || cursors[s.id] == 0 {
		t.Fatalf("expected unread delta, got delta=%q cursors=%v", delta, cursors)
	}
	m.CommitDeltas(cursors)
	if delta2, cursors2 := m.PeekDeltas("bot-1", "task-1", 4096); delta2 != "" || len(cursors2) != 0 {
		t.Fatalf("expected empty PeekDeltas after CommitDeltas, got delta=%q cursors=%v", delta2, cursors2)
	}
}

func BenchmarkR18_PeekDeltasIdle_Before(b *testing.B) {
	m := NewManager(nil)
	defer m.Close()
	for i := 0; i < 4; i++ {
		s := &Session{
			id:             "term-" + string(rune('a'+i)),
			botID:          "bot-1",
			taskID:         "",
			target:         "local",
			cwd:            "/tmp",
			status:         StatusRunning,
			createdAt:      time.Now().UTC(),
			lastActivityAt: time.Now().UTC(),
		doneCh:         make(chan struct{}),
		}
		s.appendOutput([]byte("initial output\n"))
		s.commitSyncedSeq(s.transcriptEnd)
		m.mu.Lock()
		m.sessions[s.id] = s
		m.mu.Unlock()
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = m.peekDeltasBaseline("bot-1", "", 4096)
	}
}

func BenchmarkR18_PeekDeltasIdle_After(b *testing.B) {
	m := NewManager(nil)
	defer m.Close()
	for i := 0; i < 4; i++ {
		s := &Session{
			id:             "term-" + string(rune('a'+i)),
			botID:          "bot-1",
			taskID:         "",
			target:         "local",
			cwd:            "/tmp",
			status:         StatusRunning,
			createdAt:      time.Now().UTC(),
			lastActivityAt: time.Now().UTC(),
		doneCh:         make(chan struct{}),
		}
		s.appendOutput([]byte("initial output\n"))
		s.commitSyncedSeq(s.transcriptEnd)
		m.mu.Lock()
		m.sessions[s.id] = s
		m.mu.Unlock()
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = m.PeekDeltas("bot-1", "", 4096)
	}
}
