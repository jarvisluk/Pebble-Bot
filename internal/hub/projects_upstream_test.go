package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/project"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestProjectUpstreamBackoffAndCompactError(t *testing.T) {
	base := 5 * time.Minute
	want := []time.Duration{
		5 * time.Minute,
		10 * time.Minute,
		20 * time.Minute,
		40 * time.Minute,
		time.Hour,
		time.Hour,
	}
	for i, w := range want {
		if got := projectUpstreamBackoff(base, i+1); got != w {
			t.Fatalf("consecFailures=%d: got %s, want %s", i+1, got, w)
		}
	}
	if got := projectUpstreamBackoff(2*time.Hour, 3); got != 2*time.Hour {
		t.Fatalf("expected base > 1h to be preserved, got %s", got)
	}
	compact := compactLogError(errors.New("line1\n\n  line2\t\tline3  "))
	if compact != "line1 line2 line3" {
		t.Fatalf("unexpected compactLogError: %q", compact)
	}
}

func TestRecordProjectUpstreamFailureDedupAndRecovery(t *testing.T) {
	h := &Hub{projectUpstreamState: make(map[string]*projectUpstreamSyncState)}
	up := &project.UpstreamConfig{URL: "https://github.com/org/repo.git"}
	fp := projectUpstreamFingerprint(up)
	t0 := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)

	h.recordProjectUpstreamFailure("p1", fp, 5*time.Minute, t0, errors.New("err A"))
	st := h.projectUpstreamState["p1"]
	if st.consecFailures != 1 || st.suppressedLogs != 0 || !st.nextRetryAt.Equal(t0.Add(5*time.Minute)) {
		t.Fatalf("unexpected state after 1st failure: %+v", st)
	}

	h.recordProjectUpstreamFailure("p1", fp, 5*time.Minute, t0.Add(5*time.Minute), errors.New("err A"))
	if st.consecFailures != 2 || st.suppressedLogs != 1 || !st.nextRetryAt.Equal(t0.Add(15*time.Minute)) {
		t.Fatalf("unexpected state after 2nd identical failure: %+v", st)
	}

	h.recordProjectUpstreamFailure("p1", fp, 5*time.Minute, t0.Add(15*time.Minute), errors.New("err B"))
	if st.consecFailures != 3 || st.suppressedLogs != 0 || st.lastErr != "err B" {
		t.Fatalf("expected error change to flush suppressed logs, got %+v", st)
	}

	prev := h.recordProjectUpstreamSuccess("p1", up, t0.Add(40*time.Minute))
	if prev != 3 || st.consecFailures != 0 || !st.nextRetryAt.IsZero() || st.lastErr != "" {
		t.Fatalf("expected clean reset on recovery, prev=%d state=%+v", prev, st)
	}
}

func TestSyncProjectMirrorsFromPeerFailsFastOnDigestError(t *testing.T) {
	var gitHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/git/") {
			gitHits.Add(1)
		}
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()

	h, _ := newTaskTestHub(t, &taskTestHarness{kind: "fake"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "hub-standby"}
	})
	if _, err := h.AddProject(context.Background(), ProjectCreateRequest{ID: "p-failfast"}); err != nil {
		t.Fatalf("AddProject failed: %v", err)
	}

	if _, _, needSync := h.ProjectMirrorsNeedSync(context.Background(), srv.Client(), srv.URL, "tok"); needSync {
		t.Fatal("expected ProjectMirrorsNeedSync to return false on 502 digest probe")
	}

	synced, err := h.SyncProjectMirrorsFromPeer(context.Background(), srv.URL, "tok")
	if err == nil {
		t.Fatal("expected SyncProjectMirrorsFromPeer to fail on 502 digest probe")
	}
	if synced != 0 {
		t.Fatalf("expected synced=0, got %d", synced)
	}
	if hits := gitHits.Load(); hits != 0 {
		t.Fatalf("expected zero git fetch attempts after digest probe failure, got %d", hits)
	}
}
