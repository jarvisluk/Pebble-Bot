package channel

import (
	"net/http/httptest"
	"testing"
	"time"
)

type writeDeadlineRecorder struct {
	*httptest.ResponseRecorder
	deadlines []time.Time
}

func (r *writeDeadlineRecorder) SetWriteDeadline(t time.Time) error {
	r.deadlines = append(r.deadlines, t)
	return nil
}

func TestSetResponseWriteDeadlineSetsAndResets(t *testing.T) {
	rec := &writeDeadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	before := time.Now()
	reset := setResponseWriteDeadline(rec, 10*time.Second)
	if len(rec.deadlines) != 1 {
		t.Fatalf("expected 1 SetWriteDeadline call, got %d", len(rec.deadlines))
	}
	if rec.deadlines[0].Before(before.Add(9*time.Second)) || rec.deadlines[0].After(before.Add(11*time.Second)) {
		t.Fatalf("unexpected write deadline: %v (before=%v)", rec.deadlines[0], before)
	}
	reset()
	if len(rec.deadlines) != 2 || !rec.deadlines[1].IsZero() {
		t.Fatalf("expected reset to zero time, got %v", rec.deadlines)
	}

	// Non-deadline ResponseWriter must safely no-op.
	plain := httptest.NewRecorder()
	setResponseWriteDeadline(plain, 10*time.Second)()
	setResponseWriteDeadline(nil, 10*time.Second)()
}
