package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func BenchmarkR11_TruncateRunesWithEllipsis_Large(b *testing.B) {
	// Simulate 64KB terminal task output truncated to 512 runes in /api/bootstrap.
	large := strings.Repeat("Benchmark output line with unicode 日本語 and status OK.\n", 1024)
	b.ReportAllocs()
	b.SetBytes(int64(len(large)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := truncateRunesWithEllipsis(large, bootstrapTerminalTaskTextLimit)
		if len(out) == 0 {
			b.Fatal("empty truncated output")
		}
	}
}

func BenchmarkR11_ParseMessagesETagRewrite(b *testing.B) {
	inm := `W/"m-bot-alpha-abc123-42-r7-200"`
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ep, rw, ok := parseMessagesETagRewrite(inm, "bot-alpha")
		if !ok || ep != "abc123" || rw != 7 {
			b.Fatalf("unexpected parse: ep=%q rw=%d ok=%v", ep, rw, ok)
		}
	}
}

func BenchmarkR11_HandleListBotTasks_QueryFast(b *testing.B) {
	dir := b.TempDir()
	st, err := state.NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	cfg := &config.HubConfig{
		Bots: []config.BotConfig{{ID: "bot-1", Name: "Alpha", Workspace: dir}},
	}
	h := hub.New(cfg, st, nil, nil)
	for i := 0; i < 10; i++ {
		_, err := st.CreateBotTask(state.BotTask{
			BotID:  "bot-1",
			Title:  "Task",
			Status: state.TaskStatusCompleted,
		})
		if err != nil {
			b.Fatal(err)
		}
	}
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "tok"})
	req := httptest.NewRequest(http.MethodGet, "/api/bots/bot-1/tasks?status=completed&limit=20&kind=worker", nil)
	req.SetPathValue("id", "bot-1")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		srv.handleListBotTasks(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	}
}

func BenchmarkR11_HandleListRoutines_DTO(b *testing.B) {
	dir := b.TempDir()
	st, err := state.NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	schedules := make([]config.ScheduleConfig, 12)
	for i := range schedules {
		rid := "rt-" + string(rune('a'+i))
		schedules[i] = config.ScheduleConfig{
			ID:           rid,
			Name:         "Routine " + rid,
			EveryMinutes: 15,
			WatchCommand: "echo ok",
			Prompt:       "check status",
		}
		_, _ = st.RecordRoutineRun(state.RoutineRun{BotID: "bot-1", RoutineID: rid, Status: "error", Error: "boom"})
		_ = st.UpsertRoutineWatchState(state.RoutineWatchState{BotID: "bot-1", RoutineID: rid, LastExitCode: 1})
		_, _ = st.AckRoutineError("bot-1", rid, "run-0", "")
	}
	cfg := &config.HubConfig{
		Bots: []config.BotConfig{{ID: "bot-1", Name: "Alpha", Workspace: dir, Schedules: schedules}},
	}
	h := hub.New(cfg, st, nil, nil)
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "tok"})
	req := httptest.NewRequest(http.MethodGet, "/api/bots/bot-1/routines", nil)
	req.SetPathValue("id", "bot-1")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		srv.handleListRoutines(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	}
}

func BenchmarkR11_HandleGetRipple_Scoped(b *testing.B) {
	dir := b.TempDir()
	st, err := state.NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	rp, err := st.CreateRipple(state.Ripple{ID: "rpl-1", BotID: "bot-1", Title: "Swarm"})
	if err != nil {
		b.Fatal(err)
	}
	_, _ = st.AppendRipplePost(state.RipplePost{RippleID: rp.ID, BotID: "bot-1", AuthorAlias: "spec1", Body: "hi"})
	cfg := &config.HubConfig{
		Bots: []config.BotConfig{{ID: "bot-1", Name: "Alpha", Workspace: dir}},
	}
	h := hub.New(cfg, st, nil, nil)
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "tok"})
	req := httptest.NewRequest(http.MethodGet, "/api/ripples/rpl-1", nil)
	req.SetPathValue("rippleId", "rpl-1")
	req = req.WithContext(withAuthPrincipal(req.Context(), authPrincipal{Kind: principalScoped, BotID: "bot-1"}))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		srv.handleGetRipple(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	}
}
