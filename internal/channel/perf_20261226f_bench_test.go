package channel

import (
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"fmt"
	"net/http"
	"testing"
)

func BenchmarkStatusGETSteadyState(b *testing.B) {
	srv, _, _ := newPerfR2TestServer(b, "tok")
	rec := doPerfReq(srv, http.MethodGet, "/api/status", "tok", "")
	if rec.Code != http.StatusOK {
		b.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w := doPerfReq(srv, http.MethodGet, "/api/status", "tok", "")
		if w.Code != http.StatusOK {
			b.Fatalf("status=%d", w.Code)
		}
	}
}

func BenchmarkCompactBotStatusPreviews_AlreadyCompact(b *testing.B) {
	sts := make([]hub.BotStatus, 16)
	for i := range sts {
		sts[i] = hub.BotStatus{
			ID:   fmt.Sprintf("bot-%02d", i),
			Name: "Bot",
			LastMessage: &state.ChatMessage{
				ID:   fmt.Sprintf("m-%02d", i),
				Role: "assistant",
				Text: "Short reply that is already compact.",
			},
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = compactBotStatusPreviews(sts)
	}
}
