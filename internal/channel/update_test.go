package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"bot-hub/internal/update"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestUpdateRoutesAndCapability(t *testing.T) {
	t.Parallel()
	ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/repos/jarvisluk/Pebble-Bot/releases/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": "v9.1.0", "name": "Pebble v9.1.0", "body": "- Added update notifications", "html_url": "https://github.com/jarvisluk/Pebble-Bot/releases/tag/v9.1.0", "published_at": "2026-11-26T00:00:00Z"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ghSrv.Close()
	stateDir := t.TempDir()
	mgr, s := update.NewManager(update.Options{StateDir: stateDir, CurrentVersion: "0.1.0", APIBase: ghSrv.URL}), NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", APIToken: "tok-1"})
	s.SetUpdater(mgr)
	defer s.Shutdown(t.Context())
	mux := s.srv.Handler
	do := func(method, path, body, auth string) *httptest.ResponseRecorder {
		var rBody *bytes.Buffer
		if body != "" {
			rBody = bytes.NewBufferString(body)
		} else {
			rBody = &bytes.Buffer{}
		}
		req := httptest.NewRequest(method, path, rBody)
		req.Host = "127.0.0.1:3789"
		tbIf(auth != "", func() { req.Header.Set("Authorization", auth) })
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	if rec := do(http.MethodGet, "/api/update", "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", rec.Code)
	}
	metaRec := do(http.MethodGet, "/api/meta", "", "Bearer tok-1")
	tbFailIf(t, metaRec.Code != http.StatusOK, "GET /api/meta status = %d", metaRec.Code)
	var info protocol.ServerInfo
	tbMustf(t, json.Unmarshal(metaRec.Body.Bytes(), &info), "decode meta: %v")
	tbLazyF(t, !slices.Contains(info.Capabilities, protocol.CapUpdateCheck), "expected capability %q in %v", func() []any { return []any{protocol.CapUpdateCheck, info.Capabilities} })
	chkRec := do(http.MethodPost, "/api/update/check", `{}`, "Bearer tok-1")
	tbLazyF(t, chkRec.Code != http.StatusOK, "POST /api/update/check failed: %d %s", func() []any { return []any{chkRec.Code, chkRec.Body.String()} })
	var st update.Status
	tbMustf(t, json.Unmarshal(chkRec.Body.Bytes(), &st), "decode status: %v")
	tbFailIf(t, !st.HasUpdate || st.State != update.StateAvailable || st.Latest == nil || st.Latest.Version != "9.1.0", "unexpected check status: %+v", st)
	getRec := do(http.MethodGet, "/api/update", "", "Bearer tok-1")
	tbFailIf(t, getRec.Code != http.StatusOK, "GET /api/update failed: %d", getRec.Code)
	var st2 update.Status
	_ = json.Unmarshal(getRec.Body.Bytes(), &st2)
	tbFailIf(t, !st2.HasUpdate || st2.Latest == nil || st2.Latest.Version != "9.1.0", "unexpected GET /api/update status: %+v", st2)
	if badRec := do(http.MethodPatch, "/api/update/config", `{"interval":"2m"}`, "Bearer tok-1"); badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on bad interval, got %d", badRec.Code)
	}
	cfgRec := do(http.MethodPatch, "/api/update/config", `{"autoCheck":false,"interval":"24h","channel":"prerelease"}`, "Bearer tok-1")
	tbLazyF(t, cfgRec.Code != http.StatusOK, "PATCH /api/update/config failed: %d %s", func() []any { return []any{cfgRec.Code, cfgRec.Body.String()} })
	var st3 update.Status
	_ = json.Unmarshal(cfgRec.Body.Bytes(), &st3)
	tbFailIf(t, st3.Config.AutoCheck || st3.Config.Interval != "24h" || st3.Config.Channel != update.ChannelPrerelease, "unexpected updated config: %+v", st3.Config)
}
func TestUpdateApplyAndCancelHTTPRoutes(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	targetBin, mgrUnsupported, s1 := tmp+"/pebble", update.NewManager(update.Options{StateDir: tmp + "/s1", CurrentVersion: "0.1.0"}), NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", APIToken: "tok-1"})
	s1.SetUpdater(mgrUnsupported)
	defer s1.Shutdown(t.Context())
	req := httptest.NewRequest(http.MethodPost, "/api/update/apply", bytes.NewBufferString(`{}`))
	req.Host = "127.0.0.1:3789"
	req.Header.Set("Authorization", "Bearer tok-1")
	rec := httptest.NewRecorder()
	s1.srv.Handler.ServeHTTP(rec, req)
	tbLazyF(t, rec.Code != http.StatusNotImplemented, "expected 501 for dev_build apply, got %d %s", func() []any { return []any{rec.Code, rec.Body.String()} })
	var errPayload map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &errPayload)
	tbFailIf(t, errPayload["code"] != update.ErrCodeSelfUpdateUnsupported, "expected error code %q, got %+v", update.ErrCodeSelfUpdateUnsupported, errPayload)
	metaReq := httptest.NewRequest(http.MethodGet, "/api/meta", nil)
	metaReq.Host = "127.0.0.1:3789"
	metaReq.Header.Set("Authorization", "Bearer tok-1")
	metaRec := httptest.NewRecorder()
	s1.srv.Handler.ServeHTTP(metaRec, metaReq)
	var info protocol.ServerInfo
	_ = json.Unmarshal(metaRec.Body.Bytes(), &info)
	tbLazyF(t, !slices.Contains(info.Capabilities, protocol.CapUpdateApply), "expected capability %q in %v", func() []any { return []any{protocol.CapUpdateApply, info.Capabilities} })
	cancelReq := httptest.NewRequest(http.MethodPost, "/api/update/cancel", bytes.NewBufferString(`{}`))
	cancelReq.Host = "127.0.0.1:3789"
	cancelReq.Header.Set("Authorization", "Bearer tok-1")
	cancelRec := httptest.NewRecorder()
	s1.srv.Handler.ServeHTTP(cancelRec, cancelReq)
	tbLazyF(t, cancelRec.Code != http.StatusOK, "expected 200 on idle cancel, got %d %s", func() []any { return []any{cancelRec.Code, cancelRec.Body.String()} })
	_ = targetBin
}
func TestUpdateApplyLocalPathLoopbackGuardAndIdleWait(t *testing.T) {
	tmp := t.TempDir()
	targetBin := filepath.Join(tmp, "pebble")
	tbMust(t, os.WriteFile(targetBin, []byte("#!/bin/sh\necho '{\"version\":\"0.4.5\",\"commit\":\"old000\"}'\n"), 0o755))
	localBuild := filepath.Join(tmp, "staged-pebble")
	tbMust(t, os.WriteFile(localBuild, []byte("#!/bin/sh\necho '{\"version\":\"0.4.5\",\"commit\":\"new999\"}'\n"), 0o755))
	mgr := update.NewManager(update.Options{
		StateDir:          filepath.Join(tmp, "state"),
		CurrentVersion:    "0.4.5",
		InstallTargetPath: targetBin,
		Drain: &update.DrainHooks{
			WaitIdle: func(ctx context.Context, _ time.Duration, _ func(update.DrainStatus)) error {
				<-ctx.Done()
				return ctx.Err()
			},
			BeginDrain: func(string) update.DrainStatus { return update.DrainStatus{} },
		},
	})
	s := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", APIToken: "tok-1"})
	s.SetUpdater(mgr)
	defer s.Shutdown(t.Context())
	bodyJSON, _ := json.Marshal(map[string]any{"localPath": localBuild, "idleSeconds": 30})
	remoteReq := httptest.NewRequest(http.MethodPost, "/api/update/apply", bytes.NewReader(bodyJSON))
	remoteReq.Host, remoteReq.RemoteAddr = "127.0.0.1:3789", "192.0.2.10:55555"
	remoteReq.Header.Set("Authorization", "Bearer tok-1")
	remoteRec := httptest.NewRecorder()
	s.srv.Handler.ServeHTTP(remoteRec, remoteReq)
	tbLazyF(t, remoteRec.Code != http.StatusForbidden, "expected 403 for non-loopback localPath, got %d %s", func() []any { return []any{remoteRec.Code, remoteRec.Body.String()} })
	var errPayload map[string]any
	_ = json.Unmarshal(remoteRec.Body.Bytes(), &errPayload)
	tbFailIf(t, errPayload["code"] != update.ErrCodeLocalUpdateForbidden, "expected code %q, got %+v", update.ErrCodeLocalUpdateForbidden, errPayload)
	fwdReq := httptest.NewRequest(http.MethodPost, "/api/update/apply", bytes.NewReader(bodyJSON))
	fwdReq.Host, fwdReq.RemoteAddr = "127.0.0.1:3789", "127.0.0.1:55555"
	fwdReq.Header.Set("X-Forwarded-For", "203.0.113.5")
	fwdReq.Header.Set("Authorization", "Bearer tok-1")
	fwdRec := httptest.NewRecorder()
	s.srv.Handler.ServeHTTP(fwdRec, fwdReq)
	tbLazyF(t, fwdRec.Code != http.StatusForbidden, "expected 403 for forwarded localPath, got %d %s", func() []any { return []any{fwdRec.Code, fwdRec.Body.String()} })
	localReq := httptest.NewRequest(http.MethodPost, "/api/update/apply", bytes.NewReader(bodyJSON))
	localReq.Host, localReq.RemoteAddr = "127.0.0.1:3789", "127.0.0.1:55555"
	localReq.Header.Set("Authorization", "Bearer tok-1")
	localRec := httptest.NewRecorder()
	s.srv.Handler.ServeHTTP(localRec, localReq)
	tbLazyF(t, localRec.Code != http.StatusAccepted, "expected 202 for loopback localPath apply, got %d %s", func() []any { return []any{localRec.Code, localRec.Body.String()} })
	var st update.Status
	_ = json.Unmarshal(localRec.Body.Bytes(), &st)
	tbFailIf(t, st.State != update.StateWaitingIdle || !st.LocalSource || st.TargetVersion != "0.4.5+new999" || st.Drain == nil || st.Drain.IdleSeconds != 30, "unexpected waiting_idle status: %+v", st)
	cancelReq := httptest.NewRequest(http.MethodPost, "/api/update/cancel", bytes.NewBufferString(`{}`))
	cancelReq.Host, cancelReq.RemoteAddr = "127.0.0.1:3789", "127.0.0.1:55555"
	cancelReq.Header.Set("Authorization", "Bearer tok-1")
	cancelRec := httptest.NewRecorder()
	s.srv.Handler.ServeHTTP(cancelRec, cancelReq)
	tbLazyF(t, cancelRec.Code != http.StatusOK, "expected 200 on cancel, got %d %s", func() []any { return []any{cancelRec.Code, cancelRec.Body.String()} })
}

func TestClusterUpdateOfferDedupAndPayloadLimit(t *testing.T) {
	t.Parallel()
	s := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", APIToken: "tok-1"})
	defer s.Shutdown(t.Context())

	sendOffer := func(body []byte) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/cluster/update-offer", bytes.NewReader(body))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer tok-1")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		s.srv.Handler.ServeHTTP(rec, req)
		return rec
	}

	// First offer is accepted.
	offer1 := []byte(`{"hostId":"peer-a","version":"0.9.1","os":"darwin","arch":"arm64"}`)
	rec1 := sendOffer(offer1)
	tbLazyF(t, rec1.Code != http.StatusAccepted, "first offer status = %d body=%s", func() []any { return []any{rec1.Code, rec1.Body.String()} })
	var resp1 map[string]any
	_ = json.Unmarshal(rec1.Body.Bytes(), &resp1)
	tbFailIf(t, resp1["deduped"] == true, "expected first offer not to be deduped: %+v", resp1)

	// Duplicate (hostId, version) within cooldown is deduped.
	rec2 := sendOffer(offer1)
	tbLazyF(t, rec2.Code != http.StatusAccepted, "duplicate offer status = %d body=%s", func() []any { return []any{rec2.Code, rec2.Body.String()} })
	var resp2 map[string]any
	_ = json.Unmarshal(rec2.Body.Bytes(), &resp2)
	tbFailIf(t, resp2["deduped"] != true, "expected duplicate offer to be deduped: %+v", resp2)

	// Different version from the same host is accepted normally.
	offerV2 := []byte(`{"hostId":"peer-a","version":"0.9.2","os":"darwin","arch":"arm64"}`)
	rec3 := sendOffer(offerV2)
	tbLazyF(t, rec3.Code != http.StatusAccepted, "new version offer status = %d body=%s", func() []any { return []any{rec3.Code, rec3.Body.String()} })
	var resp3 map[string]any
	_ = json.Unmarshal(rec3.Body.Bytes(), &resp3)
	tbFailIf(t, resp3["deduped"] == true, "expected new version offer not to be deduped: %+v", resp3)

	// Oversized payload (>16 KiB) is rejected with 413 Request Entity Too Large.
	big := append([]byte(`{"hostId":"peer-a","version":"0.9.3","commit":"`), bytes.Repeat([]byte("a"), 17*1024)...)
	big = append(big, []byte(`"}`)...)
	recBig := sendOffer(big)
	tbFailIf(t, recBig.Code != http.StatusRequestEntityTooLarge, "expected 413 for oversized offer payload, got %d", recBig.Code)
}

func waitPendingUpdateApproval(t *testing.T, h *hub.Hub, botID string) hub.PendingApproval {
	t.Helper()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		for _, item := range h.ListApprovals(botID) {
			if item.ToolName == hub.UpdateApprovalToolName {
				return item
			}
		}
		select {
		case <-deadline.C:
			t.Fatalf("timed out waiting for pending update approval for bot %q", botID)
			return hub.PendingApproval{}
		case <-ticker.C:
		}
	}
}

func TestBotUpdateApplyApprovalFlowApprovedRejectedTamperedAndTimeout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix shell stub test")
	}
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer store.Close()

	coordApprove := true
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		PrimaryBotID: "chief",
		Bots: []config.BotConfig{
			{ID: "chief", Name: "Chief", Workspace: filepath.Join(tmp, "workspaces", "chief"), Harness: "fake"},
			{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "fake", CoordinatorCanApprove: &coordApprove},
		},
	}
	h := hub.New(cfg, store, nil, harness.NewRegistry())
	defer h.Close()

	targetBin := filepath.Join(tmp, "pebble")
	origTarget := "#!/bin/sh\necho '{\"version\":\"0.4.5\",\"commit\":\"old000\"}'\n"
	tbMust(t, os.WriteFile(targetBin, []byte(origTarget), 0o755))
	stagedBin := filepath.Join(tmp, "staged-pebble")
	stagedBody := []byte("#!/bin/sh\necho '{\"version\":\"0.4.6\",\"commit\":\"new999\"}'\n")
	tbMust(t, os.WriteFile(stagedBin, stagedBody, 0o755))
	wantSHA := sha256.Sum256(stagedBody)
	wantSHAHex := hex.EncodeToString(wantSHA[:])

	mgr := update.NewManager(update.Options{
		StateDir:          filepath.Join(tmp, "state"),
		CurrentVersion:    "0.4.5",
		InstallTargetPath: targetBin,
		Drain: &update.DrainHooks{
			WaitIdle: func(ctx context.Context, _ time.Duration, _ func(update.DrainStatus)) error {
				<-ctx.Done()
				return ctx.Err()
			},
			BeginDrain: func(string) update.DrainStatus { return update.DrainStatus{} },
		},
	})
	s := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "admin-tok"})
	s.SetUpdater(mgr)
	defer s.Shutdown(t.Context())

	opsTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops", CanApprove: true})
	defer h.RevokeScopedToken(opsTok)
	chiefTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "chief", IsChief: true})
	defer h.RevokeScopedToken(chiefTok)
	cuTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops", Role: "computer_use", TaskID: "tsk_cu"})
	defer h.RevokeScopedToken(cuTok)
	watchTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops", Role: "watch_probe"})
	defer h.RevokeScopedToken(watchTok)
	taskTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops", TaskID: "tsk_worker_7"})
	defer h.RevokeScopedToken(taskTok)

	doApply := func(ctx context.Context, tok string, payload map[string]any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(payload)
		req := httptest.NewRequest(http.MethodPost, "/api/update/apply", bytes.NewReader(raw)).WithContext(ctx)
		req.Host, req.RemoteAddr = "127.0.0.1:3789", "127.0.0.1:55123"
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		s.srv.Handler.ServeHTTP(rec, req)
		return rec
	}
	replyApproval := func(tok, id, decision, reason string) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(map[string]any{"decision": decision, "reason": reason})
		req := httptest.NewRequest(http.MethodPost, "/api/approvals/"+id+"/reply", bytes.NewReader(raw))
		req.Host, req.RemoteAddr = "127.0.0.1:3789", "127.0.0.1:55124"
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		s.srv.Handler.ServeHTTP(rec, req)
		return rec
	}

	// 1. computer_use and watch_probe tokens remain strictly forbidden without emitting any approval card.
	for _, tc := range []struct {
		name string
		tok  string
	}{{"computer_use", cuTok}, {"watch_probe", watchTok}} {
		rec := doApply(t.Context(), tc.tok, map[string]any{"localPath": stagedBin, "idleSeconds": 30})
		tbFailIf(t, rec.Code != http.StatusForbidden, "%s expected 403, got %d %s", tc.name, rec.Code, rec.Body.String())
		tbFailIf(t, len(h.ListApprovals("")) != 0, "%s must not create approval card", tc.name)
	}

	// 2. Scoped bot triggers approval card -> coordinator cannot approve -> human approves -> update arms safely.
	resCh := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		resCh <- doApply(t.Context(), opsTok, map[string]any{"localPath": stagedBin, "idleSeconds": 30})
	}()
	ap := waitPendingUpdateApproval(t, h, "ops")
	tbFailIf(t, ap.Kind != hub.UpdateApprovalKind || ap.ToolName != hub.UpdateApprovalToolName, "unexpected approval kind/tool: %+v", ap)
	tbFailIf(t, !strings.Contains(ap.Summary, stagedBin) || !strings.Contains(ap.Summary, wantSHAHex) || !strings.Contains(ap.Summary, "0.4.6+new999") || !strings.Contains(ap.Summary, "30s"), "approval summary missing key details:\n%s", ap.Summary)
	tbFailIf(t, ap.RawInput["sha256"] != wantSHAHex || ap.RawInput["localPath"] != stagedBin, "unexpected rawInput: %#v", ap.RawInput)
	for _, opt := range ap.Options {
		tbFailIf(t, opt.Kind == "allow_always", "update approval must never expose allow_always option: %+v", ap.Options)
	}

	// Coordinator bot must not be able to self-approve update cards.
	coordReply := replyApproval(opsTok, ap.ID, "allow_once", "")
	tbFailIf(t, coordReply.Code != http.StatusForbidden, "coordinator must be forbidden from approving update card, got %d %s", coordReply.Code, coordReply.Body.String())

	// Human approves.
	humanReply := replyApproval("admin-tok", ap.ID, "allow_once", "")
	tbFailIf(t, humanReply.Code != http.StatusOK, "human approval failed: %d %s", humanReply.Code, humanReply.Body.String())
	applyRec := <-resCh
	tbFailIf(t, applyRec.Code != http.StatusAccepted, "expected 202 after human approval, got %d %s", applyRec.Code, applyRec.Body.String())
	var st update.Status
	tbMust(t, json.Unmarshal(applyRec.Body.Bytes(), &st))
	tbFailIf(t, st.State != update.StateWaitingIdle || !st.LocalSource || st.TargetVersion != "0.4.6+new999" || st.Drain == nil || st.Drain.IdleSeconds != 30, "unexpected armed update status: %+v", st)

	// Cancel armed update before next sub-case.
	_, err = mgr.CancelApply()
	tbMust(t, err)

	// 3. Human rejects -> returns 403 update_approval_denied and does NOT apply.
	resCh2 := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		resCh2 <- doApply(t.Context(), opsTok, map[string]any{"localPath": stagedBin, "idleSeconds": 15})
	}()
	ap2 := waitPendingUpdateApproval(t, h, "ops")
	rejReply := replyApproval("admin-tok", ap2.ID, "reject", "not during trading hours")
	tbFailIf(t, rejReply.Code != http.StatusOK, "human reject failed: %d %s", rejReply.Code, rejReply.Body.String())
	rejRec := <-resCh2
	tbFailIf(t, rejRec.Code != http.StatusForbidden || !strings.Contains(rejRec.Body.String(), "not during trading hours") || !strings.Contains(rejRec.Body.String(), "update_approval_denied"), "expected 403 update_approval_denied, got %d %s", rejRec.Code, rejRec.Body.String())
	tbFailIf(t, update.IsApplyingState(mgr.Status().State), "update must remain idle after rejection: %+v", mgr.Status())

	// 4. TOCTOU protection: modifying staged binary while waiting for approval aborts with 409 checksum_mismatch.
	resCh3 := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		resCh3 <- doApply(t.Context(), opsTok, map[string]any{"localPath": stagedBin, "idleSeconds": 15})
	}()
	ap3 := waitPendingUpdateApproval(t, h, "ops")
	tamperedBody := []byte("#!/bin/sh\necho '{\"version\":\"0.4.6\",\"commit\":\"evil666\"}'\n")
	tbMust(t, os.WriteFile(stagedBin, tamperedBody, 0o755))
	tbFailIf(t, replyApproval("admin-tok", ap3.ID, "allow_once", "").Code != http.StatusOK, "human approve for TOCTOU test failed")
	toctouRec := <-resCh3
	tbFailIf(t, toctouRec.Code != http.StatusConflict || !strings.Contains(toctouRec.Body.String(), update.ErrCodeChecksumMismatch), "expected 409 checksum_mismatch on tampered artifact, got %d %s", toctouRec.Code, toctouRec.Body.String())
	tbFailIf(t, update.IsApplyingState(mgr.Status().State), "tampered artifact must not start apply")
	// Restore original staged binary for subsequent checks.
	tbMust(t, os.WriteFile(stagedBin, stagedBody, 0o755))

	// 5. Sub-task worker includes taskId attribution and Coordinator still cannot approve it.
	resCh4 := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		resCh4 <- doApply(t.Context(), taskTok, map[string]any{"localPath": stagedBin, "idleSeconds": 10})
	}()
	ap4 := waitPendingUpdateApproval(t, h, "ops")
	tbFailIf(t, ap4.TaskID != "tsk_worker_7", "expected taskId attribution on approval card, got %+v", ap4)
	tbFailIf(t, replyApproval(opsTok, ap4.ID, "allow_once", "").Code != http.StatusForbidden, "coordinator must not approve sub-task update card")
	tbFailIf(t, replyApproval("admin-tok", ap4.ID, "reject", "stop").Code != http.StatusOK, "human reject sub-task update failed")
	<-resCh4

	// 6. Chief bot also goes through human approval (never silent binary replacement).
	resCh5 := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		resCh5 <- doApply(t.Context(), chiefTok, map[string]any{"localPath": stagedBin, "idleSeconds": 10})
	}()
	ap5 := waitPendingUpdateApproval(t, h, "chief")
	tbFailIf(t, ap5.BotID != "chief", "expected chief approval card, got %+v", ap5)
	tbFailIf(t, replyApproval("admin-tok", ap5.ID, "reject", "later").Code != http.StatusOK, "human reject chief update failed")
	chiefRec := <-resCh5
	tbFailIf(t, chiefRec.Code != http.StatusForbidden, "expected 403 when chief update rejected, got %d %s", chiefRec.Code, chiefRec.Body.String())

	// 7. Timeout aborts safely with 408 and cleans up approval card.
	timeoutCtx, cancel := context.WithTimeout(t.Context(), 120*time.Millisecond)
	defer cancel()
	timeoutRec := doApply(timeoutCtx, opsTok, map[string]any{"localPath": stagedBin, "idleSeconds": 10})
	tbFailIf(t, timeoutRec.Code != http.StatusRequestTimeout || !strings.Contains(timeoutRec.Body.String(), "update_approval_timeout"), "expected 408 update_approval_timeout, got %d %s", timeoutRec.Code, timeoutRec.Body.String())
	tbFailIf(t, len(h.ListApprovals("ops")) != 0, "timed out approval card must be cleaned up")

	// Target binary must remain completely untouched across all rejected/tampered/timed-out attempts.
	rawTarget, err := os.ReadFile(targetBin)
	tbFailIf(t, err != nil || string(rawTarget) != origTarget, "target binary was modified: err=%v body=%q", err, string(rawTarget))
}
