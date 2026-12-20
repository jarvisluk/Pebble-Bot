package channel

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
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

type gzipDeadlineSpy struct {
	*httptest.ResponseRecorder
	deadlines      []time.Time
	activeDeadline time.Time
	writeDeadlines []time.Time
}

func (s *gzipDeadlineSpy) SetWriteDeadline(t time.Time) error {
	s.deadlines = append(s.deadlines, t)
	s.activeDeadline = t
	return nil
}

func (s *gzipDeadlineSpy) Write(p []byte) (int, error) {
	s.writeDeadlines = append(s.writeDeadlines, s.activeDeadline)
	return s.ResponseRecorder.Write(p)
}

func TestWithSyncGetWriteDeadlineWrapsGzipFlush(t *testing.T) {
	paths := []string{"/api/sync/manifest", "/api/sync/portable", "/api/sync/vault", "/api/git/pebble.git/info/refs"}
	for _, p := range paths {
		t.Run(p, func(t *testing.T) {
			spy := &gzipDeadlineSpy{ResponseRecorder: httptest.NewRecorder()}
			payload := strings.Repeat(`{"k":"value"},`, 256)
			h := withSyncGetWriteDeadline(withGzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("[" + payload + "{}]"))
			})))
			req := httptest.NewRequest(http.MethodGet, p, nil)
			req.Header.Set("Accept-Encoding", "gzip")
			h.ServeHTTP(spy, req)

			if len(spy.deadlines) != 2 {
				t.Fatalf("expected set+reset (2 calls), got %d: %v", len(spy.deadlines), spy.deadlines)
			}
			if spy.deadlines[0].IsZero() || !spy.deadlines[1].IsZero() {
				t.Fatalf("expected non-zero then zero deadline, got %v", spy.deadlines)
			}
			if len(spy.writeDeadlines) == 0 {
				t.Fatalf("expected at least one underlying Write")
			}
			for i, dl := range spy.writeDeadlines {
				if dl.IsZero() {
					t.Fatalf("underlying Write #%d ran after write deadline was cleared", i)
				}
			}
		})
	}
	// Streaming git pack POST endpoints must NOT be bounded by the GET deadline.
	if got := syncGetWriteTimeoutFor(httptest.NewRequest(http.MethodPost, "/api/git/pebble.git/git-upload-pack", nil)); got != 0 {
		t.Fatalf("expected no write deadline for git-upload-pack POST, got %v", got)
	}
}

func TestWSNetConnSetWriteDeadlineExpired(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := &wsNetConn{ctx: ctx, cancel: cancel, label: "test-peer"}
	// SetWriteDeadline in the past must return os.ErrDeadlineExceeded without touching ws.
	_ = c.SetWriteDeadline(time.Now().Add(-time.Second))
	if _, err := c.Write([]byte("hello")); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("expected os.ErrDeadlineExceeded on expired write deadline, got %v", err)
	}
	// SetDeadline applies to reads as well.
	_ = c.SetDeadline(time.Now().Add(-time.Second))
	if _, err := c.Read(make([]byte, 4)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("expected os.ErrDeadlineExceeded on expired read deadline, got %v", err)
	}
}

func TestWaitPortableExportFlightRespectsContextCancellation(t *testing.T) {
	fl := &portableExportFlight{done: make(chan struct{})}
	wantEntry := &portableExportCacheEntry{}

	ctxCancel, cancel := context.WithCancel(context.Background())
	cancel()
	if got, err := waitPortableExportFlight(ctxCancel, fl); !errors.Is(err, context.Canceled) || got != nil {
		t.Fatalf("expected context.Canceled, got entry=%v err=%v", got, err)
	}

	// Completing the shared flight still delivers the result to other waiters.
	waiterDone := make(chan struct{})
	var gotEntry *portableExportCacheEntry
	var gotErr error
	go func() {
		defer close(waiterDone)
		gotEntry, gotErr = waitPortableExportFlight(context.Background(), fl)
	}()
	fl.entry, fl.err = wantEntry, nil
	close(fl.done)
	<-waiterDone
	if gotErr != nil || gotEntry != wantEntry {
		t.Fatalf("shared waiter failed: entry=%v err=%v", gotEntry, gotErr)
	}
}

type failingResponseWriter struct {
	*httptest.ResponseRecorder
	err error
}

func (f *failingResponseWriter) Write(p []byte) (int, error) {
	return 0, f.err
}

func TestStatusRecorderCapturesTTFBAndWriteErr(t *testing.T) {
	wantErr := os.ErrDeadlineExceeded
	rec := &statusRecorder{
		ResponseWriter: &failingResponseWriter{ResponseRecorder: httptest.NewRecorder(), err: wantErr},
		status:         http.StatusOK,
	}
	rec.WriteHeader(http.StatusOK)
	if rec.ttfb.IsZero() {
		t.Fatalf("expected ttfb to be recorded on WriteHeader")
	}
	if _, err := rec.Write([]byte("payload")); !errors.Is(err, wantErr) {
		t.Fatalf("expected %v, got %v", wantErr, err)
	}
	if !errors.Is(rec.writeErr, wantErr) {
		t.Fatalf("expected recorded writeErr=%v, got %v", wantErr, rec.writeErr)
	}
}
