package harness

import "strings"

type stepTextTracker struct {
	curID        string
	cur          strings.Builder
	lastNonEmpty string
	sealed       bool
}

func (t *stepTextTracker) hasCurrentText() bool {
	return !t.sealed && strings.TrimSpace(t.cur.String()) != ""
}
func (t *stepTextTracker) markBoundary() {
	if t.sealed {
		return
	}
	if s := strings.TrimSpace(t.cur.String()); s != "" {
		t.lastNonEmpty = s
	}
	t.curID, t.sealed = "", true
}
func (t *stepTextTracker) appendChunk(msgID, chunk string) bool {
	if chunk == "" {
		return false
	}
	msgID = strings.TrimSpace(msgID)
	broke, idChanged := false, msgID != "" && t.curID != "" && msgID != t.curID
	if idChanged || t.sealed {
		hadCur := false
		if s := strings.TrimSpace(t.cur.String()); s != "" {
			t.lastNonEmpty, hadCur = s, true
		}
		zzIf(hadCur || t.lastNonEmpty != "", func() { broke = true })
		t.cur.Reset()
		t.sealed = false
	}
	zzIf(msgID != "", func() { t.curID = msgID })
	t.cur.WriteString(chunk)
	return broke
}
func (t *stepTextTracker) finalText() string {
	if s := strings.TrimSpace(t.cur.String()); s != "" {
		return s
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
