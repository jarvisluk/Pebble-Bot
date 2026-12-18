package harness

import (
	"bytes"
	"strings"
)

type stepTextTracker struct {
	curID        string
	cur          []byte
	lastNonEmpty string
	sealed       bool
}

func (t *stepTextTracker) hasCurrentText() bool {
	return !t.sealed && len(bytes.TrimSpace(t.cur)) > 0
}
func (t *stepTextTracker) markBoundary() {
	if t.sealed {
		return
	}
	if s := bytes.TrimSpace(t.cur); len(s) > 0 {
		t.lastNonEmpty = string(s)
	}
	t.curID, t.sealed = "", true
}
func (t *stepTextTracker) appendChunk(msgID, chunk string) bool {
	if chunk == "" {
		return false
	}
	if !t.sealed && msgID == t.curID {
		t.cur = append(t.cur, chunk...)
		return false
	}
	msgID = strings.TrimSpace(msgID)
	broke, idChanged := false, msgID != "" && t.curID != "" && msgID != t.curID
	if idChanged || t.sealed {
		hadCur := false
		if s := bytes.TrimSpace(t.cur); len(s) > 0 {
			t.lastNonEmpty, hadCur = string(s), true
		}
		if hadCur || t.lastNonEmpty != "" {
			broke = true
		}
		t.cur = t.cur[:0]
		t.sealed = false
	}
	if msgID != "" {
		t.curID = msgID
	}
	t.cur = append(t.cur, chunk...)
	return broke
}
func (t *stepTextTracker) finalText() string {
	if s := bytes.TrimSpace(t.cur); len(s) > 0 {
		return string(s)
	}
	return t.lastNonEmpty
}
func lastNonEmptyText(parts []string) string {
	for i := len(parts) - 1; i >= 0; i-- {
		if s := strings.TrimSpace(parts[i]); s != "" {
			return s
		}
	}
	return ""
}
