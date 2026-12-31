package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

type loadTestHarness struct {
	kind string
}

func (l *loadTestHarness) Kind() string                                { return l.kind }
func (l *loadTestHarness) Label() string                               { return l.kind }
func (l *loadTestHarness) Models(context.Context) ([]string, error)    { return nil, nil }
func (l *loadTestHarness) Close()                                      {}
func (l *loadTestHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: "ok"}, nil
}

func TestHTTPListBotsAndMessageBotReceiptsIncludeTargetLoad(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	defer store.Close()

	reg := harness.NewRegistry()
	reg.Register(&loadTestHarness{kind: "httpcb"})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		StateFile:   filepath.Join(tmp, "sessions.json"),
		HTTP:        config.HTTPConfig{Host: "127.0.0.1"},
		Bots: []config.BotConfig{
			{ID: "caller", Name: "Caller", Harness: "httpcb", Workspace: filepath.Join(tmp, "caller")},
			{ID: "target", Name: "Target", Harness: "httpcb", Workspace: filepath.Join(tmp, "target")},
		},
	}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()

	baseNow := time.Now().UTC()

	// Seed a queued task on target bot waiting 90s so targetLoad is non-trivial.
	if _, err := store.CreateBotTask(state.BotTask{
		ID:        "tsk_target_q1",
		BotID:     "target",
		Kind:      state.TaskKindWorker,
		Title:     "queued work",
		Prompt:    "p",
		Status:    state.TaskStatusQueued,
		CreatedAt: baseNow.Add(-90 * time.Second).Format(state.FixedWidthUTCFormat),
	}); err != nil {
		t.Fatalf("create queued task: %v", err)
	}

	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()

	// 1. GET /api/bots?view=roster exposes all 4 load/health fields.
	resp, err := http.Get(ts.URL + "/api/bots?view=roster")
	if err != nil {
		t.Fatalf("GET roster: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("roster status=%d", resp.StatusCode)
	}
	var rosterBody struct {
		Bots []hub.BotRosterEntry `json:"bots"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rosterBody); err != nil {
		t.Fatalf("decode roster: %v", err)
	}
	foundTarget := false
	for _, b := range rosterBody.Bots {
		if b.ID == "target" {
			foundTarget = true
			if b.LoadState != hub.BotLoadStateBusy || b.QueuedCount != 1 || b.MaxQueueWaitSec < 85 || b.RecentConsecutiveErrors != 0 {
				t.Fatalf("unexpected target roster load: %+v", b)
			}
		}
	}
	if !foundTarget {
		t.Fatalf("target bot missing from roster: %+v", rosterBody.Bots)
	}

	// 2. POST /api/bots/target/message (async=true) receipt includes targetLoad.
	reqBody, _ := json.Marshal(map[string]any{
		"fromBotId": "caller",
		"message":   "run async task",
		"async":     true,
	})
	asyncResp, err := http.Post(ts.URL+"/api/bots/target/message", "application/json", bytes.NewReader(reqBody))
	if err != nil {
		t.Fatalf("POST async message: %v", err)
	}
	defer asyncResp.Body.Close()
	if asyncResp.StatusCode != http.StatusAccepted {
		t.Fatalf("async status=%d", asyncResp.StatusCode)
	}
	var asyncPayload struct {
		Async      bool              `json:"async"`
		TargetLoad hub.BotLoadHealth `json:"targetLoad"`
	}
	if err := json.NewDecoder(asyncResp.Body).Decode(&asyncPayload); err != nil {
		t.Fatalf("decode async receipt: %v", err)
	}
	if !asyncPayload.Async || asyncPayload.TargetLoad.State == "" || asyncPayload.TargetLoad.QueuedCount < 1 || asyncPayload.TargetLoad.MaxQueueWaitSec < 85 {
		t.Fatalf("unexpected async targetLoad: %+v", asyncPayload.TargetLoad)
	}

	// 3. POST /api/bots/target/message (mode=steer) receipt includes targetLoad.
	steerBody, _ := json.Marshal(map[string]any{
		"fromBotId": "caller",
		"message":   "steer update",
		"mode":      "steer",
	})
	steerResp, err := http.Post(ts.URL+"/api/bots/target/message", "application/json", bytes.NewReader(steerBody))
	if err != nil {
		t.Fatalf("POST steer message: %v", err)
	}
	defer steerResp.Body.Close()
	if steerResp.StatusCode != http.StatusAccepted {
		t.Fatalf("steer status=%d", steerResp.StatusCode)
	}
	var steerPayload struct {
		Accepted   bool              `json:"accepted"`
		TargetLoad hub.BotLoadHealth `json:"targetLoad"`
	}
	if err := json.NewDecoder(steerResp.Body).Decode(&steerPayload); err != nil {
		t.Fatalf("decode steer receipt: %v", err)
	}
	if !steerPayload.Accepted || steerPayload.TargetLoad.State == "" || steerPayload.TargetLoad.QueuedCount < 1 {
		t.Fatalf("unexpected steer targetLoad: %+v", steerPayload.TargetLoad)
	}

	// 4. POST /api/bots/target/message (sync) also includes targetLoad alongside TurnResult.
	syncBody, _ := json.Marshal(map[string]any{
		"fromBotId": "caller",
		"message":   "quick sync check",
	})
	syncResp, err := http.Post(ts.URL+"/api/bots/target/message", "application/json", bytes.NewReader(syncBody))
	if err != nil {
		t.Fatalf("POST sync message: %v", err)
	}
	defer syncResp.Body.Close()
	if syncResp.StatusCode != http.StatusOK {
		t.Fatalf("sync status=%d", syncResp.StatusCode)
	}
	var syncPayload struct {
		Text       string            `json:"text"`
		TargetLoad hub.BotLoadHealth `json:"targetLoad"`
	}
	if err := json.NewDecoder(syncResp.Body).Decode(&syncPayload); err != nil {
		t.Fatalf("decode sync receipt: %v", err)
	}
	if syncPayload.Text != "ok" || syncPayload.TargetLoad.State == "" || syncPayload.TargetLoad.QueuedCount < 1 {
		t.Fatalf("unexpected sync receipt: %+v", syncPayload)
	}
}
