package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHTTPForwardMessageSuccessAndErrors(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "hub.db"))
	tbMust(t, err)
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "hub.db"),
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "opencode"},
			{ID: "beta", Name: "Beta", Workspace: filepath.Join(tmp, "workspaces", "beta"), Harness: "opencode"},
		},
	}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()

	att, err := h.SaveInboundAttachment("alpha", "spec.md", []byte("# Spec"))
	tbMust(t, err)
	srcMsg, err := store.AppendMessage(state.ChatMessage{
		BotID: "alpha",
		Role:  "assistant",
		Text:  "Here is the spec",
		Media: []state.MessageMedia{att.Media},
	})
	tbMust(t, err)
	sysMsg, err := store.AppendMessage(state.ChatMessage{
		BotID: "alpha",
		Role:  "system",
		Text:  "system notice",
	})
	tbMust(t, err)

	s := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "admin-tok"})
	defer s.Shutdown(t.Context())
	mux := s.srv.Handler

	// 1. Unauthenticated request rejected with 401
	unauthReq := httptest.NewRequest(http.MethodPost, "/api/bots/alpha/messages/"+srcMsg.ID+"/forward", bytes.NewBufferString(`{"targetBotId":"beta"}`))
	unauthReq.Host = "127.0.0.1:3789"
	unauthRec := httptest.NewRecorder()
	mux.ServeHTTP(unauthRec, unauthReq)
	tbFailIf(t, unauthRec.Code != http.StatusUnauthorized, "expected 401 without token, got %d %s", unauthRec.Code, unauthRec.Body.String())

	// 2. Scoped bot token rejected with 403
	scopedTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha", Role: "coordinator"})
	scopedReq := httptest.NewRequest(http.MethodPost, "/api/bots/alpha/messages/"+srcMsg.ID+"/forward", bytes.NewBufferString(`{"targetBotId":"beta"}`))
	scopedReq.Host = "127.0.0.1:3789"
	scopedReq.Header.Set("Authorization", "Bearer "+scopedTok)
	scopedRec := httptest.NewRecorder()
	mux.ServeHTTP(scopedRec, scopedReq)
	tbFailIf(t, scopedRec.Code != http.StatusForbidden, "expected 403 for scoped token, got %d %s", scopedRec.Code, scopedRec.Body.String())

	// 3. Valid sync forward with note, source attachment, and new user comment attachment
	commentAtt, err := h.SaveInboundAttachment("beta", "comment.txt", []byte("extra note"))
	tbMust(t, err)
	fwdBody := fmt.Sprintf(`{"targetBotId":"beta","note":"Please review","mediaIds":[%q],"async":false}`, commentAtt.Media.ID)
	req := httptest.NewRequest(http.MethodPost, "/api/bots/alpha/messages/"+srcMsg.ID+"/forward", bytes.NewBufferString(fwdBody))
	req.Host = "127.0.0.1:3789"
	req.Header.Set("Authorization", "Bearer admin-tok")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	tbFailIf(t, rec.Code != http.StatusOK, "expected 200 for sync forward, got %d %s", rec.Code, rec.Body.String())

	var out struct {
		OK            bool                        `json:"ok"`
		TargetBotID   string                      `json:"targetBotId"`
		MediaCount    int                         `json:"mediaCount"`
		ForwardedFrom *state.MessageForwardedFrom `json:"forwardedFrom"`
	}
	tbMust(t, json.Unmarshal(rec.Body.Bytes(), &out))
	tbFailIf(t, !out.OK || out.TargetBotID != "beta" || out.MediaCount != 2 || out.ForwardedFrom == nil || out.ForwardedFrom.BotID != "alpha" || out.ForwardedFrom.MessageID != srcMsg.ID || !out.ForwardedFrom.HasPayload || out.ForwardedFrom.Text != "Here is the spec" || out.ForwardedFrom.Comment != "Please review" || len(out.ForwardedFrom.MediaIDs) != 1, "unexpected forward response: %+v", out)

	betaMsgs, err := store.ListMessages("beta", 10)
	tbMust(t, err)
	var fwdUser *state.ChatMessage
	for i := range betaMsgs {
		if betaMsgs[i].Role == "user" {
			fwdUser = &betaMsgs[i]
			break
		}
	}
	tbFailIf(t, fwdUser == nil || fwdUser.ForwardedFrom == nil || fwdUser.ForwardedFrom.BotID != "alpha" || !fwdUser.ForwardedFrom.HasPayload || len(fwdUser.Media) != 2 || len(fwdUser.ForwardedFrom.MediaIDs) != 1 || fwdUser.ForwardedFrom.MediaIDs[0] != fwdUser.Media[0].ID || fwdUser.Media[1].ID != commentAtt.Media.ID || !strings.Contains(fwdUser.Text, "Please review") || !strings.Contains(fwdUser.Text, "Here is the spec"), "unexpected beta persisted msg: %+v", fwdUser)

	// 3b. Missing/expired comment mediaIds returns 410 Gone with attachment_expired code
	expReq := httptest.NewRequest(http.MethodPost, "/api/bots/alpha/messages/"+srcMsg.ID+"/forward", bytes.NewBufferString(`{"targetBotId":"beta","mediaIds":["med_missing_999"]}`))
	expReq.Host = "127.0.0.1:3789"
	expReq.Header.Set("Authorization", "Bearer admin-tok")
	expRec := httptest.NewRecorder()
	mux.ServeHTTP(expRec, expReq)
	tbFailIf(t, expRec.Code != http.StatusGone, "expected 410 for missing mediaIds, got %d %s", expRec.Code, expRec.Body.String())

	// 4. Async default returns 202 Accepted
	asyncReq := httptest.NewRequest(http.MethodPost, "/api/bots/alpha/messages/"+srcMsg.ID+"/forward", bytes.NewBufferString(`{"targetBotId":"beta"}`))
	asyncReq.Host = "127.0.0.1:3789"
	asyncReq.Header.Set("Authorization", "Bearer admin-tok")
	asyncRec := httptest.NewRecorder()
	mux.ServeHTTP(asyncRec, asyncReq)
	tbFailIf(t, asyncRec.Code != http.StatusAccepted, "expected 202 for default async forward, got %d %s", asyncRec.Code, asyncRec.Body.String())

	// 5. Same bot returns 400
	sameReq := httptest.NewRequest(http.MethodPost, "/api/bots/alpha/messages/"+srcMsg.ID+"/forward", bytes.NewBufferString(`{"targetBotId":"alpha"}`))
	sameReq.Host = "127.0.0.1:3789"
	sameReq.Header.Set("Authorization", "Bearer admin-tok")
	sameRec := httptest.NewRecorder()
	mux.ServeHTTP(sameRec, sameReq)
	tbFailIf(t, sameRec.Code != http.StatusBadRequest, "expected 400 for same bot, got %d %s", sameRec.Code, sameRec.Body.String())

	// 6. Missing message returns 404
	missReq := httptest.NewRequest(http.MethodPost, "/api/bots/alpha/messages/msg_missing/forward", bytes.NewBufferString(`{"targetBotId":"beta"}`))
	missReq.Host = "127.0.0.1:3789"
	missReq.Header.Set("Authorization", "Bearer admin-tok")
	missRec := httptest.NewRecorder()
	mux.ServeHTTP(missRec, missReq)
	tbFailIf(t, missRec.Code != http.StatusNotFound, "expected 404 for missing msg, got %d %s", missRec.Code, missRec.Body.String())

	// 7. Non-forwardable system message returns 400
	sysReq := httptest.NewRequest(http.MethodPost, "/api/bots/alpha/messages/"+sysMsg.ID+"/forward", bytes.NewBufferString(`{"targetBotId":"beta"}`))
	sysReq.Host = "127.0.0.1:3789"
	sysReq.Header.Set("Authorization", "Bearer admin-tok")
	sysRec := httptest.NewRecorder()
	mux.ServeHTTP(sysRec, sysReq)
	tbFailIf(t, sysRec.Code != http.StatusBadRequest, "expected 400 for system msg, got %d %s", sysRec.Code, sysRec.Body.String())
}

func TestHTTPForwardMessageWarmRoutePreservesStructuredPromptAndRemapsMediaIDs(t *testing.T) {
	t.Parallel()

	hAImpl := &recordingWarmHarness{kind: "agy", host: "host-a"}
	hBImpl := &recordingWarmHarness{kind: "agy", host: "host-b"}

	rawA := `{
  "primaryBotId": "alpha",
  "bots": [
    {"id": "alpha", "name": "Alpha", "workspace": "./workspaces/alpha", "harness": "agy", "model": "gemini-4-neon-medium"},
    {"id": "beta", "name": "Beta", "workspace": "./workspaces/beta", "harness": "agy", "model": "gemini-4-neon-medium"}
  ],
  "sync": {"autoSync": true}
}`
	hubA, _, tsA := setupLiveSyncNode(t, "host-a", rawA, hAImpl)

	rawB := fmt.Sprintf(`{
  "primaryBotId": "alpha",
  "bots": [
    {"id": "alpha", "name": "Alpha", "workspace": "./workspaces/alpha", "harness": "agy", "model": "gemini-4-neon-medium"},
    {"id": "beta", "name": "Beta", "workspace": "./workspaces/beta", "harness": "agy", "model": "gemini-4-neon-medium"}
  ],
  "sync": {
    "autoSync": true,
    "peers": [
      {"id": %q, "label": "Host A", "url": %q, "token": "sync-tok", "priority": 10}
    ]
  }
}`, hubA.HostID(), tsA.URL)
	hubB, _, tsB := setupLiveSyncNode(t, "host-b", rawB, hBImpl)

	// Warm up beta on Host A and sync session/messages to Host B so Host B routes beta -> Host A.
	warmBody := bytes.NewBufferString(`{"message":"warm up beta on host A","source":"web","async":false}`)
	warmReq, err := http.NewRequest(http.MethodPost, tsA.URL+"/api/bots/beta/message", warmBody)
	tbMust(t, err)
	warmReq.Header.Set("Authorization", "Bearer sync-tok")
	warmReq.Header.Set("Content-Type", "application/json")
	warmResp, err := http.DefaultClient.Do(warmReq)
	tbMust(t, err)
	_ = warmResp.Body.Close()
	tbFailIf(t, warmResp.StatusCode != http.StatusOK, "warm up turn failed with status %d", warmResp.StatusCode)

	expSess, _, err := hubA.Store().ExportSessionsSince("", 100)
	tbMust(t, err)
	expMsgs, _, err := hubA.Store().ExportMessagesSince(0, 100)
	tbMust(t, err)
	_, err = hubB.Store().ImportSessions(expSess)
	tbMust(t, err)
	_, err = hubB.Store().ImportMessages(expMsgs)
	tbMust(t, err)

	// Seed a source message with an attachment on Host B's alpha bot, plus a user comment attachment on beta.
	srcAtt, err := hubB.SaveInboundAttachment("alpha", "forwarded-spec.txt", []byte("forwarded-file-payload"))
	tbMust(t, err)
	srcMsg, err := hubB.Store().AppendMessage(state.ChatMessage{
		BotID: "alpha",
		Role:  "assistant",
		Text:  "## Architecture Spec\nUse **single-turn** forwarding.",
		Media: []state.MessageMedia{srcAtt.Media},
	})
	tbMust(t, err)
	commentAtt, err := hubB.SaveInboundAttachment("beta", "reviewer-note.txt", []byte("comment-file-payload"))
	tbMust(t, err)

	// Send forward request to Host B; it must warm-route to Host A.
	fwdJSON := fmt.Sprintf(`{"targetBotId":"beta","note":"Please double-check section 2","mediaIds":[%q],"source":"web","async":false}`, commentAtt.Media.ID)
	fwdReq, err := http.NewRequest(http.MethodPost, tsB.URL+"/api/bots/alpha/messages/"+srcMsg.ID+"/forward", bytes.NewBufferString(fwdJSON))
	tbMust(t, err)
	fwdReq.Header.Set("Authorization", "Bearer sync-tok")
	fwdReq.Header.Set("Content-Type", "application/json")
	fwdResp, err := http.DefaultClient.Do(fwdReq)
	tbMust(t, err)
	defer fwdResp.Body.Close()
	tbFailIf(t, fwdResp.StatusCode != http.StatusOK, "expected 200 from warm-routed forward, got %d", fwdResp.StatusCode)
	tbFailIf(t, fwdResp.Header.Get(headerWarmRoutedHost) != hubA.HostID(), "expected routed host %q, got %q", hubA.HostID(), fwdResp.Header.Get(headerWarmRoutedHost))

	// Host B must NOT have executed locally; Host A must have executed 1 warm-up + 1 forwarded turn.
	callsB, _ := hBImpl.snapshotCalls()
	tbFailIf(t, len(callsB) != 0, "expected 0 local turns on host-b, got %d", len(callsB))
	callsA, _ := hAImpl.snapshotCalls()
	tbFailIf(t, len(callsA) != 2, "expected 2 turns on host-a (1 warmup + 1 forward), got %d", len(callsA))
	fwdCall := callsA[1]

	wantHeader := `[Forwarded from bot "Alpha" (id: alpha), original assistant message ` + srcMsg.ID + `, at ` + srcMsg.CreatedAt + `]`
	tbFailIf(t, !strings.Contains(fwdCall.Prompt, wantHeader) || !strings.Contains(fwdCall.Prompt, "Forwarded content:\n## Architecture Spec\nUse **single-turn** forwarding.") || !strings.Contains(fwdCall.Prompt, "User comment:\nPlease double-check section 2"), "remote warm-routed prompt lost structured forward context:\n%s", fwdCall.Prompt)
	tbFailIf(t, len(fwdCall.Attachments) != 2, "expected 2 attachments on remote harness turn, got %d", len(fwdCall.Attachments))
	got0, err := os.ReadFile(fwdCall.Attachments[0].Path)
	tbMust(t, err)
	got1, err := os.ReadFile(fwdCall.Attachments[1].Path)
	tbMust(t, err)
	tbFailIf(t, string(got0) != "forwarded-file-payload" || string(got1) != "comment-file-payload", "unexpected remote attachment contents: %q / %q", string(got0), string(got1))

	// Verify Host A persisted message has remapped remote MediaIDs inside ForwardedFrom.
	msgsA, err := hubA.Store().ListMessages("beta", 20)
	tbMust(t, err)
	var persisted *state.ChatMessage
	for i := range msgsA {
		if msgsA[i].Role == "user" && msgsA[i].ForwardedFrom != nil {
			persisted = &msgsA[i]
			break
		}
	}
	tbFailIf(t, persisted == nil, "expected persisted forwarded user message on host-a")
	tbFailIf(t, len(persisted.Media) != 2, "expected 2 persisted media on host-a, got %+v", persisted.Media)
	tbFailIf(t, !persisted.ForwardedFrom.HasPayload || persisted.ForwardedFrom.Text != "## Architecture Spec\nUse **single-turn** forwarding." || persisted.ForwardedFrom.Comment != "Please double-check section 2" || persisted.ForwardedFrom.CreatedAt != srcMsg.CreatedAt, "unexpected remote persisted forwardedFrom: %+v", persisted.ForwardedFrom)
	tbFailIf(t, len(persisted.ForwardedFrom.MediaIDs) != 1 || persisted.ForwardedFrom.MediaIDs[0] != persisted.Media[0].ID || persisted.ForwardedFrom.MediaIDs[0] == srcAtt.Media.ID || persisted.ForwardedFrom.MediaIDs[0] == commentAtt.Media.ID, "expected forwardedFrom.mediaIds remapped to remote forwarded media ID %q, got %v (all=%+v)", persisted.Media[0].ID, persisted.ForwardedFrom.MediaIDs, persisted.Media)

	// Host B should have kept user's comment attachment staged (only copied forward media cleaned up).
	_, stillStaged, _ := hubB.Store().GetAttachment(commentAtt.Media.ID)
	tbFailIf(t, !stillStaged, "expected host-b user-staged comment attachment to remain intact after warm-route")
}

func TestHTTPForwardMergedMessagesAndWarmRouteRemapsItemMediaIDs(t *testing.T) {
	t.Parallel()

	hAImpl := &recordingWarmHarness{kind: "agy", host: "host-a"}
	hBImpl := &recordingWarmHarness{kind: "agy", host: "host-b"}

	rawA := `{
  "primaryBotId": "alpha",
  "bots": [
    {"id": "alpha", "name": "Alpha", "workspace": "./workspaces/alpha", "harness": "agy", "model": "gemini-4-neon-medium"},
    {"id": "beta", "name": "Beta", "workspace": "./workspaces/beta", "harness": "agy", "model": "gemini-4-neon-medium"}
  ],
  "sync": {"autoSync": true}
}`
	hubA, _, tsA := setupLiveSyncNode(t, "host-a", rawA, hAImpl)

	rawB := fmt.Sprintf(`{
  "primaryBotId": "alpha",
  "bots": [
    {"id": "alpha", "name": "Alpha", "workspace": "./workspaces/alpha", "harness": "agy", "model": "gemini-4-neon-medium"},
    {"id": "beta", "name": "Beta", "workspace": "./workspaces/beta", "harness": "agy", "model": "gemini-4-neon-medium"}
  ],
  "sync": {
    "autoSync": true,
    "peers": [
      {"id": %q, "label": "Host A", "url": %q, "token": "sync-tok", "priority": 10}
    ]
  }
}`, hubA.HostID(), tsA.URL)
	hubB, _, tsB := setupLiveSyncNode(t, "host-b", rawB, hBImpl)

	// Warm up beta on Host A and sync to Host B
	warmReq, err := http.NewRequest(http.MethodPost, tsA.URL+"/api/bots/beta/message", bytes.NewBufferString(`{"message":"warm beta","source":"web","async":false}`))
	tbMust(t, err)
	warmReq.Header.Set("Authorization", "Bearer sync-tok")
	warmReq.Header.Set("Content-Type", "application/json")
	warmResp, err := http.DefaultClient.Do(warmReq)
	tbMust(t, err)
	_ = warmResp.Body.Close()
	tbFailIf(t, warmResp.StatusCode != http.StatusOK, "warm up failed: %d", warmResp.StatusCode)

	expSess, _, err := hubA.Store().ExportSessionsSince("", 100)
	tbMust(t, err)
	expMsgs, _, err := hubA.Store().ExportMessagesSince(0, 100)
	tbMust(t, err)
	_, err = hubB.Store().ImportSessions(expSess)
	tbMust(t, err)
	_, err = hubB.Store().ImportMessages(expMsgs)
	tbMust(t, err)

	// Seed 2 messages on Host B alpha (one with attachment) + comment attachment on beta
	att1, err := hubB.SaveInboundAttachment("alpha", "notes.txt", []byte("merged-item-file"))
	tbMust(t, err)
	m1, err := hubB.Store().AppendMessage(state.ChatMessage{
		BotID:     "alpha",
		Role:      "user",
		Text:      "First message",
		Media:     []state.MessageMedia{att1.Media},
		CreatedAt: "2026-12-30T11:00:00Z",
	})
	tbMust(t, err)
	m2, err := hubB.Store().AppendMessage(state.ChatMessage{
		BotID:     "alpha",
		Role:      "assistant",
		Text:      "Second message",
		CreatedAt: "2026-12-30T11:01:00Z",
	})
	tbMust(t, err)
	commentAtt, err := hubB.SaveInboundAttachment("beta", "extra.txt", []byte("merged-comment-file"))
	tbMust(t, err)

	// 1. Unauthenticated request rejected with 401
	unauthReq, err := http.NewRequest(http.MethodPost, tsB.URL+"/api/bots/alpha/messages/forward", bytes.NewBufferString(`{"messageIds":["a"],"targetBotId":"beta"}`))
	tbMust(t, err)
	unauthResp, err := http.DefaultClient.Do(unauthReq)
	tbMust(t, err)
	_ = unauthResp.Body.Close()
	tbFailIf(t, unauthResp.StatusCode != http.StatusUnauthorized, "expected 401, got %d", unauthResp.StatusCode)

	// 2. Merged forward warm-routed to Host A
	body := fmt.Sprintf(`{"messageIds":[%q,%q],"targetBotId":"beta","note":"Review both","mediaIds":[%q],"source":"web","async":false}`, m2.ID, m1.ID, commentAtt.Media.ID)
	fwdReq, err := http.NewRequest(http.MethodPost, tsB.URL+"/api/bots/alpha/messages/forward", bytes.NewBufferString(body))
	tbMust(t, err)
	fwdReq.Header.Set("Authorization", "Bearer sync-tok")
	fwdReq.Header.Set("Content-Type", "application/json")
	fwdResp, err := http.DefaultClient.Do(fwdReq)
	tbMust(t, err)
	defer fwdResp.Body.Close()
	tbFailIf(t, fwdResp.StatusCode != http.StatusOK, "expected 200 from warm-routed merged forward, got %d", fwdResp.StatusCode)
	tbFailIf(t, fwdResp.Header.Get(headerWarmRoutedHost) != hubA.HostID(), "expected routed host %q, got %q", hubA.HostID(), fwdResp.Header.Get(headerWarmRoutedHost))

	callsA, _ := hAImpl.snapshotCalls()
	tbFailIf(t, len(callsA) != 2, "expected 2 turns on host-a, got %d", len(callsA))
	tbFailIf(t, !strings.Contains(callsA[1].Prompt, "First message") || !strings.Contains(callsA[1].Prompt, "Second message") || !strings.Contains(callsA[1].Prompt, "Review both"), "remote merged prompt incomplete:\n%s", callsA[1].Prompt)
	tbFailIf(t, len(callsA[1].Attachments) != 2, "expected 2 attachments on remote merged turn, got %d", len(callsA[1].Attachments))

	msgsA, err := hubA.Store().ListMessages("beta", 20)
	tbMust(t, err)
	var persisted *state.ChatMessage
	for i := range msgsA {
		if msgsA[i].Role == "user" && msgsA[i].ForwardedFrom.IsMerged() {
			persisted = &msgsA[i]
			break
		}
	}
	tbFailIf(t, persisted == nil || len(persisted.ForwardedFrom.Items) != 2 || len(persisted.Media) != 2, "unexpected remote persisted merged message: %+v", persisted)
	tbFailIf(t, len(persisted.ForwardedFrom.Items[0].MediaIDs) != 1 || persisted.ForwardedFrom.Items[0].MediaIDs[0] != persisted.Media[0].ID || persisted.ForwardedFrom.Items[0].MediaIDs[0] == att1.Media.ID, "expected item[0].mediaIds remapped to remote media ID %q, got %+v", persisted.Media[0].ID, persisted.ForwardedFrom.Items)

	// 3. Reject nested re-forwarding of persisted merged card on Host A
	nestReq, err := http.NewRequest(http.MethodPost, tsA.URL+"/api/bots/beta/messages/forward", bytes.NewBufferString(fmt.Sprintf(`{"messageIds":[%q],"targetBotId":"alpha"}`, persisted.ID)))
	tbMust(t, err)
	nestReq.Header.Set("Authorization", "Bearer sync-tok")
	nestReq.Header.Set("Content-Type", "application/json")
	nestResp, err := http.DefaultClient.Do(nestReq)
	tbMust(t, err)
	_ = nestResp.Body.Close()
	tbFailIf(t, nestResp.StatusCode != http.StatusBadRequest, "expected 400 rejecting nested merged forward, got %d", nestResp.StatusCode)
}
