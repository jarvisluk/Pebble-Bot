package channel

import (
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestPostRotationRecallTrackingHTTP(t *testing.T) {
	t.Parallel()
	newFixture := func(t *testing.T) (*HTTPServer, *hub.Hub) {
		t.Helper()
		srv, h := newTestServer(t, `{"http":{"host":"127.0.0.1","port":3789,"apiToken":"master-tok"},"bots":[{"id":"alpha","name":"Alpha"}]}`)
		store := h.Store()
		oldSess, err := store.EnsureActiveSession("alpha", "claude", "m1")
		tbMust(t, err)
		_, err = store.AppendMessage(state.ChatMessage{BotID: "alpha", SessionID: oldSess.ID, Turn: 1, Role: "user", From: "user", Text: "archived routine needle"})
		tbMust(t, err)
		archived, existed, err := store.ArchiveActive("alpha", "reset", "", "")
		tbFailIf(t, err != nil || !existed, "ArchiveActive: existed=%v err=%v", existed, err)
		active, err := store.EnsureActiveSession("alpha", "claude", "m1")
		tbMust(t, err)
		tbMust(t, tbDrop1(store.RecordTurnDetail(active.ID, state.TurnRecordUpdate{IncrementTurn: true})))
		active, _ = store.Get("alpha")
		tbMust(t, tbDrop1(store.InsertContextRotation(state.ContextRotationRecord{
			ID:           state.NewContextRotationID(),
			BotID:        "alpha",
			OldSessionID: archived.ID,
			NewSessionID: active.ID,
			Harness:      "claude",
			Model:        "m1",
			Reason:       "cache_expired",
			CreatedAt:    time.Now().UTC().Format(time.RFC3339Nano),
		})))
		return srv, h
	}

	recalledCount := func(t *testing.T, h *hub.Hub) int {
		t.Helper()
		stats, err := h.Store().GetContextStats("alpha", 7, 10)
		tbMust(t, err)
		return stats.PostRotationRecallCount
	}

	doGET := func(t *testing.T, srv *HTTPServer, tok, target string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		tbFailIf(t, rec.Code != http.StatusOK, "GET %s status=%d body=%s", target, rec.Code, rec.Body.String())
	}

	t.Run("scoped task token skips tracking", func(t *testing.T) {
		t.Parallel()
		srv, h := newFixture(t)
		taskTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha", TaskID: "tsk_routine_1"})
		doGET(t, srv, taskTok, "/api/sessions/previous?botId=alpha&tail=5")
		doGET(t, srv, taskTok, "/api/bots/alpha/history?query=archived&limit=5")
		tbFailIf(t, recalledCount(t, h) != 0, "expected background scoped token not to mark recalled, got %d", recalledCount(t, h))
	})

	t.Run("isBackgroundRecallCaller helper classifies roles and callerTaskId", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name string
			p    authPrincipal
			rawQ string
			want bool
		}{
			{"task scoped", authPrincipal{Kind: principalScoped, BotID: "alpha", TaskID: "tsk_1"}, "", true},
			{"computer_use scoped", authPrincipal{Kind: principalScoped, BotID: "alpha", Role: "computer_use"}, "", true},
			{"watch_probe scoped", authPrincipal{Kind: principalScoped, BotID: "alpha", Role: "WATCH_PROBE"}, "", true},
			{"main bot with callerTaskId", authPrincipal{Kind: principalScoped, BotID: "alpha"}, "callerTaskId=tsk_2", true},
			{"admin with callerTaskId", authPrincipal{Kind: principalAdmin}, "query=a&callerTaskId=tsk_3", true},
			{"main bot", authPrincipal{Kind: principalScoped, BotID: "alpha"}, "tail=5", false},
			{"main bot blank callerTaskId", authPrincipal{Kind: principalScoped, BotID: "alpha"}, "callerTaskId=%20", false},
			{"admin", authPrincipal{Kind: principalAdmin}, "query=a", false},
		}
		for _, tc := range cases {
			req := httptest.NewRequest(http.MethodGet, "/api/sessions/previous?"+tc.rawQ, nil)
			req = req.WithContext(withAuthPrincipal(req.Context(), tc.p))
			got := isBackgroundRecallCaller(req, tc.rawQ)
			tbFailIf(t, got != tc.want, "%s: isBackgroundRecallCaller()=%v, want %v", tc.name, got, tc.want)
		}
	})

	t.Run("callerTaskId query param skips tracking", func(t *testing.T) {
		t.Parallel()
		srv, h := newFixture(t)
		mainTok := h.GetOrIssueBotToken("alpha")
		doGET(t, srv, mainTok, "/api/sessions/previous?botId=alpha&callerTaskId=tsk_sub_1&tail=5")
		doGET(t, srv, "master-tok", "/api/bots/alpha/history?query=archived&callerBotId=alpha&callerTaskId=tsk_sub_2&limit=5")
		tbFailIf(t, recalledCount(t, h) != 0, "expected callerTaskId query param not to mark recalled, got %d", recalledCount(t, h))
	})

	t.Run("main bot token recalling previous marks recalled", func(t *testing.T) {
		t.Parallel()
		srv, h := newFixture(t)
		mainTok := h.GetOrIssueBotToken("alpha")
		doGET(t, srv, mainTok, "/api/sessions/previous?botId=alpha&tail=5")
		tbFailIf(t, recalledCount(t, h) != 1, "expected main bot recall to mark recalled=1, got %d", recalledCount(t, h))
	})

	t.Run("main bot token searching history marks recalled", func(t *testing.T) {
		t.Parallel()
		srv, h := newFixture(t)
		mainTok := h.GetOrIssueBotToken("alpha")
		doGET(t, srv, mainTok, "/api/bots/alpha/history?query=archived&limit=5")
		tbFailIf(t, recalledCount(t, h) != 1, "expected main bot history search to mark recalled=1, got %d", recalledCount(t, h))
	})
}
