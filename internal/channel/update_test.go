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
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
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
	t.Parallel()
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
			BeginDrain: func(string) update.DrainStatus { return update.DrainStatus{ActiveTurns: 1} },
			WaitDrained: func(ctx context.Context, _ func(update.DrainStatus)) error {
				<-ctx.Done()
				return ctx.Err()
			},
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

func waitCondition(t *testing.T, timeout time.Duration, desc string, fn func() bool) {
	t.Helper()
	if fn() {
		return
	}
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-deadline.C:
			t.Fatalf("timed out waiting for %s", desc)
			return
		case <-ticker.C:
			if fn() {
				return
			}
		}
	}
}

func TestBotUpdateApplyApprovalFlowApprovedRejectedTamperedAndTimeout(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("unix shell stub test")
	}
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer store.Close()

	coordApprove := true
	cfg := &config.HubConfig{
		ProjectRoot:  tmp,
		SharedDir:    filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:    filepath.Join(tmp, "sessions.json"),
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

	stagedBinV2 := filepath.Join(tmp, "staged-pebble-v2")
	stagedBodyV2 := []byte("#!/bin/sh\necho '{\"version\":\"0.4.7\",\"commit\":\"v22222\"}'\n")
	tbMust(t, os.WriteFile(stagedBinV2, stagedBodyV2, 0o755))

	restartCh := make(chan update.RestartRequest, 4)
	stateDir := filepath.Join(tmp, "state")
	var drainHold atomic.Bool
	mgr := update.NewManager(update.Options{
		StateDir:          stateDir,
		CurrentVersion:    "0.4.5",
		InstallTargetPath: targetBin,
		RestartGrace:      time.Millisecond,
		Drain: &update.DrainHooks{
			WaitIdle: func(ctx context.Context, _ time.Duration, _ func(update.DrainStatus)) error {
				<-ctx.Done()
				return ctx.Err()
			},
			BeginDrain: func(string) update.DrainStatus {
				if drainHold.Load() {
					return update.DrainStatus{ActiveTurns: 1}
				}
				return update.DrainStatus{}
			},
			WaitDrained: func(ctx context.Context, _ func(update.DrainStatus)) error {
				if drainHold.Load() {
					<-ctx.Done()
					return ctx.Err()
				}
				return nil
			},
		},
		OnRestart: func(req update.RestartRequest) {
			restartCh <- req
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
	stagedPathOf := func(ap hub.PendingApproval) string {
		p, _ := ap.RawInput["stagedPath"].(string)
		return p
	}

	// 1. computer_use, watch_probe, and sub-task tokens remain strictly forbidden without emitting any approval card.
	for _, tc := range []struct {
		name string
		tok  string
	}{{"computer_use", cuTok}, {"watch_probe", watchTok}, {"sub_task", taskTok}} {
		rec := doApply(t.Context(), tc.tok, map[string]any{"localPath": stagedBin, "idleSeconds": 30})
		tbFailIf(t, rec.Code != http.StatusForbidden, "%s expected 403, got %d %s", tc.name, rec.Code, rec.Body.String())
		tbFailIf(t, len(h.ListApprovals("")) != 0, "%s must not create approval card", tc.name)
	}

	// 2. Default async flow: HTTP returns 202 pending_approval IMMEDIATELY (no blocking),
	//    persists staged copy, survives original request ending + caller file deletion,
	//    and when Hub is BUSY immediately enters graceful draining on approval (never livelocking WaitIdle).
	drainHold.Store(true)
	endRoutine := h.BeginRoutineExecution()
	applyRec := doApply(t.Context(), opsTok, map[string]any{"localPath": stagedBin, "idleSeconds": 30})
	tbFailIf(t, applyRec.Code != http.StatusAccepted, "expected immediate 202 pending_approval, got %d %s", applyRec.Code, applyRec.Body.String())
	var pendingSt update.Status
	tbMust(t, json.Unmarshal(applyRec.Body.Bytes(), &pendingSt))
	tbFailIf(t, pendingSt.State != update.StatePendingApproval || !pendingSt.LocalSource || pendingSt.TargetVersion != "0.4.6+new999" || pendingSt.ApprovalID == "" || pendingSt.ApprovalExpiresAt == "", "unexpected pending_approval status: %+v", pendingSt)

	ap := waitPendingUpdateApproval(t, h, "ops")
	tbFailIf(t, ap.ID != pendingSt.ApprovalID || ap.Kind != hub.UpdateApprovalKind || ap.ToolName != hub.UpdateApprovalToolName, "unexpected approval kind/tool/id: %+v", ap)
	tbFailIf(t, !strings.Contains(ap.Title, "0.4.6+new999"), "approval title should include target version: %q", ap.Title)
	tbFailIf(t, !strings.Contains(ap.Summary, stagedBin) || !strings.Contains(ap.Summary, wantSHAHex) || !strings.Contains(ap.Summary, "0.4.6+new999") || !strings.Contains(ap.Summary, "30s"), "approval summary missing key details:\n%s", ap.Summary)
	tbFailIf(t, ap.RawInput["sha256"] != wantSHAHex || ap.RawInput["localPath"] != stagedBin, "unexpected rawInput: %#v", ap.RawInput)
	stagedCopyPath := stagedPathOf(ap)
	tbFailIf(t, stagedCopyPath == "" || stagedCopyPath == stagedBin, "expected dedicated Pebble staged copy path, got %q", stagedCopyPath)
	_, statErr := os.Stat(stagedCopyPath)
	tbMust(t, statErr)
	for _, opt := range ap.Options {
		tbFailIf(t, opt.Kind == "allow_always", "update approval must never expose allow_always option: %+v", ap.Options)
	}

	// Coordinator bot must not be able to self-approve update cards.
	coordReply := replyApproval(opsTok, ap.ID, "allow_once", "")
	tbFailIf(t, coordReply.Code != http.StatusForbidden, "coordinator must be forbidden from approving update card, got %d %s", coordReply.Code, coordReply.Body.String())

	// Interrupt / session approval cancel must NOT discard persistent update approval card.
	_, _ = h.Interrupt("ops")
	h.CancelApprovalsByBot("ops")
	tbFailIf(t, len(h.ListApprovals("ops")) != 1, "persistent update approval must survive interrupt/session cancel")

	// Even if caller removes original localPath after 202, Pebble's staged copy stays valid.
	tbMust(t, os.Remove(stagedBin))

	// Human approves while Hub is BUSY -> callback directly enters graceful drain (never livelocking WaitIdle).
	humanReply := replyApproval("admin-tok", ap.ID, "allow_once", "")
	tbFailIf(t, humanReply.Code != http.StatusOK, "human approval failed: %d %s", humanReply.Code, humanReply.Body.String())
	waitCondition(t, 3*time.Second, "mgr draining after detached approval", func() bool {
		st := mgr.Status()
		return st.State == update.StateDraining && st.LocalSource && st.TargetVersion == "0.4.6+new999" && st.ApplyMode == update.ApplyModeGraceful && st.ApprovalID == ap.ID && st.ApprovalBotID == "ops"
	})
	waitCondition(t, 3*time.Second, "pending staged copy cleaned up after StartApply", func() bool {
		_, err := os.Stat(filepath.Dir(stagedCopyPath))
		return os.IsNotExist(err)
	})
	endRoutine()
	drainHold.Store(false)
	_, err = mgr.CancelApply()
	tbMust(t, err)
	// Restore stagedBin for subsequent sub-cases.
	tbMust(t, os.WriteFile(stagedBin, stagedBody, 0o755))

	// 3. New version automatically supersedes old pending_approval card and cleans up old staged file.
	recV1 := doApply(t.Context(), opsTok, map[string]any{"localPath": stagedBin, "idleSeconds": 30})
	tbFailIf(t, recV1.Code != http.StatusAccepted, "expected 202 for v1, got %d %s", recV1.Code, recV1.Body.String())
	apV1 := waitPendingUpdateApproval(t, h, "ops")
	stagedV1Path := stagedPathOf(apV1)
	_, statErr = os.Stat(stagedV1Path)
	tbMust(t, statErr)

	recV2 := doApply(t.Context(), opsTok, map[string]any{"localPath": stagedBinV2, "idleSeconds": 30})
	tbFailIf(t, recV2.Code != http.StatusAccepted, "expected 202 for v2, got %d %s", recV2.Code, recV2.Body.String())
	itemsAfterSupersede := h.ListApprovals("")
	tbFailIf(t, len(itemsAfterSupersede) != 1 || itemsAfterSupersede[0].ID == apV1.ID || !strings.Contains(itemsAfterSupersede[0].Summary, "0.4.7+v22222"), "expected only v2 pending approval after supersede, got %+v", itemsAfterSupersede)
	apV2 := itemsAfterSupersede[0]
	stagedV2Path := stagedPathOf(apV2)
	_, statErr = os.Stat(filepath.Dir(stagedV1Path))
	tbFailIf(t, !os.IsNotExist(statErr), "superseded v1 staging dir must be removed, got err=%v", statErr)
	// Clicking old v1 card must fail with 409 update_approval_superseded (cannot accidentally apply older version).
	oldClick := replyApproval("admin-tok", apV1.ID, "allow_once", "")
	tbFailIf(t, oldClick.Code != http.StatusConflict || !strings.Contains(oldClick.Body.String(), "update_approval_superseded"), "expected 409 update_approval_superseded approving superseded card, got %d %s", oldClick.Code, oldClick.Body.String())

	// 4. Human rejects v2 -> cleans up staged file and does NOT apply.
	rejReply := replyApproval("admin-tok", apV2.ID, "reject", "not during trading hours")
	tbFailIf(t, rejReply.Code != http.StatusOK, "human reject failed: %d %s", rejReply.Code, rejReply.Body.String())
	_, statErr = os.Stat(filepath.Dir(stagedV2Path))
	tbFailIf(t, !os.IsNotExist(statErr), "rejected v2 staging dir must be removed, got err=%v", statErr)
	tbFailIf(t, update.IsApplyingState(mgr.Status().State), "update must remain idle after rejection: %+v", mgr.Status())

	// 5. TOCTOU protection: tampering with Pebble's staged copy before approval aborts with checksum_mismatch and cleans up.
	recTamper := doApply(t.Context(), opsTok, map[string]any{"localPath": stagedBin, "idleSeconds": 15})
	tbFailIf(t, recTamper.Code != http.StatusAccepted, "expected 202 for tamper test, got %d", recTamper.Code)
	apTamper := waitPendingUpdateApproval(t, h, "ops")
	tamperStagePath := stagedPathOf(apTamper)
	tbMust(t, os.WriteFile(tamperStagePath, []byte("#!/bin/sh\necho '{\"version\":\"0.4.6\",\"commit\":\"evil666\"}'\n"), 0o755))
	tbFailIf(t, replyApproval("admin-tok", apTamper.ID, "allow_once", "").Code != http.StatusOK, "human approve for tamper test failed")
	waitCondition(t, 3*time.Second, "tampered staging dir cleaned up", func() bool {
		_, err := os.Stat(filepath.Dir(tamperStagePath))
		return os.IsNotExist(err)
	})
	tbFailIf(t, update.IsApplyingState(mgr.Status().State), "tampered artifact must not start apply")
	rawTarget, err := os.ReadFile(targetBin)
	tbFailIf(t, err != nil || string(rawTarget) != origTarget, "target binary must be untouched after tamper abort: err=%v body=%q", err, string(rawTarget))

	// 6. Chief bot also goes through human approval (never silent binary replacement).
	recChief := doApply(t.Context(), chiefTok, map[string]any{"localPath": stagedBin, "idleSeconds": 10})
	tbFailIf(t, recChief.Code != http.StatusAccepted, "expected 202 for chief update, got %d %s", recChief.Code, recChief.Body.String())
	apChief := waitPendingUpdateApproval(t, h, "chief")
	chiefStagePath := stagedPathOf(apChief)
	tbFailIf(t, apChief.BotID != "chief", "expected chief approval card, got %+v", apChief)
	tbFailIf(t, replyApproval("admin-tok", apChief.ID, "reject", "later").Code != http.StatusOK, "human reject chief update failed")
	_, statErr = os.Stat(filepath.Dir(chiefStagePath))
	tbFailIf(t, !os.IsNotExist(statErr), "rejected chief staging dir must be removed")

	// 7. Expiry automatically removes card and cleans up staging file.
	s.updateApprovalTTL = 120 * time.Millisecond
	recExp := doApply(t.Context(), opsTok, map[string]any{"localPath": stagedBin, "idleSeconds": 10})
	tbFailIf(t, recExp.Code != http.StatusAccepted, "expected 202 for expiry test, got %d", recExp.Code)
	apExp := waitPendingUpdateApproval(t, h, "ops")
	expStagePath := stagedPathOf(apExp)
	waitCondition(t, 3*time.Second, "expired approval card and staging dir cleaned up", func() bool {
		if len(h.ListApprovals("ops")) != 0 {
			return false
		}
		_, err := os.Stat(filepath.Dir(expStagePath))
		return os.IsNotExist(err)
	})
	s.updateApprovalTTL = 0

	// 8. Optional synchronous wait=true mode returns 403 on reject and 409 on supersede.
	waitCh := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		waitCh <- doApply(t.Context(), opsTok, map[string]any{"localPath": stagedBin, "idleSeconds": 15, "wait": true})
	}()
	apWait := waitPendingUpdateApproval(t, h, "ops")
	tbFailIf(t, replyApproval("admin-tok", apWait.ID, "reject", "busy now").Code != http.StatusOK, "reject wait=true failed")
	waitRec := <-waitCh
	tbFailIf(t, waitRec.Code != http.StatusForbidden || !strings.Contains(waitRec.Body.String(), "busy now"), "expected 403 for rejected wait=true, got %d %s", waitRec.Code, waitRec.Body.String())

	// 9. When Hub is IDLE and human clicks Confirm, switch happens IMMEDIATELY (no waiting 30s idleSeconds!).
	recIdle := doApply(t.Context(), opsTok, map[string]any{"localPath": stagedBinV2, "idleSeconds": 30})
	tbFailIf(t, recIdle.Code != http.StatusAccepted, "expected 202 for idle fast-switch test, got %d %s", recIdle.Code, recIdle.Body.String())
	apIdle := waitPendingUpdateApproval(t, h, "ops")
	idleStagePath := stagedPathOf(apIdle)
	tbFailIf(t, replyApproval("admin-tok", apIdle.ID, "allow_once", "").Code != http.StatusOK, "human approve for idle fast-switch failed")
	select {
	case req := <-restartCh:
		tbFailIf(t, req.NewVersion != "0.4.7+v22222", "expected immediate restart to 0.4.7+v22222, got %+v", req)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for immediate restart when hub is idle")
	}
	swappedTarget, err := os.ReadFile(targetBin)
	tbFailIf(t, err != nil || !strings.Contains(string(swappedTarget), "0.4.7"), "expected target binary swapped to 0.4.7, got %q err=%v", string(swappedTarget), err)
	waitCondition(t, 3*time.Second, "idle fast-switch staging dir cleaned up", func() bool {
		_, err := os.Stat(filepath.Dir(idleStagePath))
		return os.IsNotExist(err)
	})
}

func TestBotUpdateApplyApprovalConcurrentSupersedeAndResolve(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("unix shell stub test")
	}
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer store.Close()

	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots:        []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "fake"}},
	}
	h := hub.New(cfg, store, nil, harness.NewRegistry())
	defer h.Close()

	targetBin := filepath.Join(tmp, "pebble")
	tbMust(t, os.WriteFile(targetBin, []byte("#!/bin/sh\necho '{\"version\":\"0.4.5\",\"commit\":\"old000\"}'\n"), 0o755))
	stagedBin := filepath.Join(tmp, "staged-pebble")
	tbMust(t, os.WriteFile(stagedBin, []byte("#!/bin/sh\necho '{\"version\":\"0.4.9\",\"commit\":\"race99\"}'\n"), 0o755))

	stateDir := filepath.Join(tmp, "state")
	var restartCount atomic.Int32
	mgr := update.NewManager(update.Options{
		StateDir:          stateDir,
		CurrentVersion:    "0.4.5",
		InstallTargetPath: targetBin,
		RestartGrace:      time.Millisecond,
		Drain: &update.DrainHooks{
			WaitIdle: func(ctx context.Context, _ time.Duration, _ func(update.DrainStatus)) error {
				<-ctx.Done()
				return ctx.Err()
			},
			BeginDrain:  func(string) update.DrainStatus { return update.DrainStatus{} },
			WaitDrained: func(context.Context, func(update.DrainStatus)) error { return nil },
		},
		OnRestart: func(req update.RestartRequest) {
			restartCount.Add(1)
		},
	})
	s := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "admin-tok"})
	s.SetUpdater(mgr)
	defer s.Shutdown(t.Context())

	opsTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops"})
	defer h.RevokeScopedToken(opsTok)

	// Keep hub busy so approvals arm waiting_idle safely without mutating targetBin mid-race.
	endRoutine := h.BeginRoutineExecution()
	defer endRoutine()

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			raw, _ := json.Marshal(map[string]any{"localPath": stagedBin, "idleSeconds": 30})
			req := httptest.NewRequest(http.MethodPost, "/api/update/apply", bytes.NewReader(raw))
			req.Host, req.RemoteAddr = "127.0.0.1:3789", "127.0.0.1:55123"
			req.Header.Set("Authorization", "Bearer "+opsTok)
			rec := httptest.NewRecorder()
			s.srv.Handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusAccepted {
				t.Errorf("worker %d expected 202, got %d %s", idx, rec.Code, rec.Body.String())
			}
		}(i)
	}
	wg.Wait()

	// Exactly one active pending approval must remain after 8 concurrent requests.
	items := h.ListApprovals("ops")
	tbFailIf(t, len(items) != 1, "expected exactly 1 pending update approval after concurrent supersedes, got %d", len(items))

	// Concurrently attempt to reject and cancel the surviving card.
	var resolveWG sync.WaitGroup
	for i := 0; i < 4; i++ {
		resolveWG.Add(1)
		go func(idx int) {
			defer resolveWG.Done()
			if idx%2 == 0 {
				_, _ = h.ReplyApproval(items[0].ID, "reject", "", "race")
			} else {
				h.CancelPendingUpdateApprovals("race-cancel")
			}
		}(i)
	}
	resolveWG.Wait()

	tbFailIf(t, len(h.ListApprovals("")) != 0, "expected 0 pending approvals after concurrent resolve")
	tbFailIf(t, restartCount.Load() != 0, "expected 0 restarts after reject/cancel")

	// Zero leaked staging dirs must remain under stateDir/pending-update-approvals.
	pendingBase := filepath.Join(stateDir, "pending-update-approvals")
	waitCondition(t, 3*time.Second, "all pending staging dirs cleaned up", func() bool {
		entries, err := os.ReadDir(pendingBase)
		return os.IsNotExist(err) || len(entries) == 0
	})
}

type channelBlockingHarness struct {
	started chan string
	release chan struct{}
}

func (h *channelBlockingHarness) Kind() string                             { return "opencode" }
func (h *channelBlockingHarness) Label() string                            { return "OpenCode" }
func (h *channelBlockingHarness) Close()                                   {}
func (h *channelBlockingHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (h *channelBlockingHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	select {
	case h.started <- opts.Prompt:
	default:
	}
	select {
	case <-h.release:
		return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: "ok: " + opts.Prompt}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestRuntimeUpgrade1A2A3AEndToEnd(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("unix shell stub test")
	}
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer store.Close()

	runner := &channelBlockingHarness{started: make(chan string, 8), release: make(chan struct{})}
	reg := harness.NewRegistry()
	reg.Register(runner)

	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:      filepath.Join(tmp, "sessions.json"),
		MessagesDir:    filepath.Join(tmp, "messages"),
		DefaultHarness: "opencode",
		PrimaryBotID:   "chief",
		Bots: []config.BotConfig{
			{ID: "chief", Name: "Chief", Workspace: filepath.Join(tmp, "workspaces", "chief"), Harness: "opencode"},
			{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode"},
		},
	}
	msgStore, err := state.NewMessageStore(cfg.MessagesDir)
	tbMust(t, err)
	h := hub.New(cfg, store, msgStore, reg)
	defer h.Close()

	targetBin := filepath.Join(tmp, "pebble")
	tbMust(t, os.WriteFile(targetBin, []byte("#!/bin/sh\necho '{\"version\":\"0.4.5\",\"commit\":\"old000\"}'\n"), 0o755))
	stagedV1 := filepath.Join(tmp, "staged-v1")
	tbMust(t, os.WriteFile(stagedV1, []byte("#!/bin/sh\necho '{\"version\":\"0.4.6\",\"commit\":\"v111\"}'\n"), 0o755))
	stagedV2 := filepath.Join(tmp, "staged-v2")
	tbMust(t, os.WriteFile(stagedV2, []byte("#!/bin/sh\necho '{\"version\":\"0.4.7\",\"commit\":\"v222\"}'\n"), 0o755))

	restartCh := make(chan update.RestartRequest, 2)
	mgr := update.NewManager(update.Options{
		StateDir:          filepath.Join(tmp, "state"),
		CurrentVersion:    "0.4.5",
		InstallTargetPath: targetBin,
		RestartGrace:      time.Millisecond,
		Drain: &update.DrainHooks{
			BeginDrain: func(reason string) update.DrainStatus {
				a := h.BeginDrain(reason)
				return update.DrainStatus{ActiveTurns: a.ActiveTurns, QueuedTurns: a.QueuedTurns, ActiveTasks: a.ActiveTasks, PendingInputs: a.PendingInputs}
			},
			EndDrain: h.EndDrain,
			WaitDrained: func(ctx context.Context, onChange func(update.DrainStatus)) error {
				return h.WaitDrained(ctx, func(a hub.DrainActivity) {
					if onChange != nil {
						onChange(update.DrainStatus{ActiveTurns: a.ActiveTurns, QueuedTurns: a.QueuedTurns, ActiveTasks: a.ActiveTasks, PendingInputs: a.PendingInputs})
					}
				})
			},
		},
		OnRestart: func(req update.RestartRequest) { restartCh <- req },
		OnChange:  func(st update.Status) { h.BroadcastUpdateStatus(st) },
	})
	s := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "admin-tok"})
	s.SetUpdater(mgr)
	defer s.Shutdown(t.Context())

	opsTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops", CanApprove: true})
	defer h.RevokeScopedToken(opsTok)
	chiefTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "chief", IsChief: true})
	defer h.RevokeScopedToken(chiefTok)

	doReq := func(ctx context.Context, method, path, tok string, body any) *httptest.ResponseRecorder {
		var rBody io.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			rBody = bytes.NewReader(raw)
		}
		req := httptest.NewRequest(method, path, rBody).WithContext(ctx)
		req.Host, req.RemoteAddr = "127.0.0.1:3789", "127.0.0.1:55200"
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		rec := httptest.NewRecorder()
		s.srv.Handler.ServeHTTP(rec, req)
		return rec
	}

	// Start a genuinely active turn on "chief" so drain has 1 active job to wait for.
	turnDone := make(chan error, 1)
	go func() {
		_, err := h.Send(context.Background(), "chief", "busy-work", hub.SendOptions{Source: "web"})
		turnDone <- err
	}()
	select {
	case <-runner.started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for busy turn")
	}

	// 1. 3A Supersede: request V1 (with wait=true) then request V2 before approval -> V1 auto-superseded (409), V2 returns 202 pending_approval immediately.
	v1Ch := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		v1Ch <- doReq(t.Context(), http.MethodPost, "/api/update/apply", opsTok, map[string]any{"localPath": stagedV1, "wait": true})
	}()
	ap1 := waitPendingUpdateApproval(t, h, "ops")
	tbFailIf(t, ap1.ExpiresAt == "", "expected ExpiresAt on update approval")

	v2Rec := doReq(t.Context(), http.MethodPost, "/api/update/apply", opsTok, map[string]any{"localPath": stagedV2})
	tbFailIf(t, v2Rec.Code != http.StatusAccepted, "expected immediate 202 pending_approval for V2, got %d %s", v2Rec.Code, v2Rec.Body.String())
	v1Rec := <-v1Ch
	tbFailIf(t, v1Rec.Code != http.StatusConflict || !strings.Contains(v1Rec.Body.String(), "update_approval_superseded"), "expected 409 update_approval_superseded for V1, got %d %s", v1Rec.Code, v1Rec.Body.String())

	// Wait for V2 approval card.
	var ap2 hub.PendingApproval
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		for _, item := range h.ListApprovals("ops") {
			if item.ToolName == hub.UpdateApprovalToolName && item.ID != ap1.ID {
				ap2 = item
			}
		}
		if ap2.ID != "" {
			break
		}
		select {
		case <-deadline.C:
			t.Fatal("timed out waiting for V2 update approval")
		case <-ticker.C:
		}
	}

	// 2. 1A Approve V2 with graceful option -> OnResolve enters draining immediately, blocks new HTTP messages with 503 hub_draining.
	rep := doReq(t.Context(), http.MethodPost, "/api/approvals/"+ap2.ID+"/reply", "admin-tok", map[string]any{
		"decision": "allow_once",
		"optionId": hub.UpdateApprovalOptionGraceful,
	})
	tbFailIf(t, rep.Code != http.StatusOK, "graceful approve failed: %d %s", rep.Code, rep.Body.String())
	waitCondition(t, 3*time.Second, "hub enters draining after graceful approval callback", func() bool {
		return h.IsDraining() && mgr.Status().State == update.StateDraining && mgr.Status().ApprovalID == ap2.ID
	})

	// New chat message over HTTP must be blocked with 503 hub_draining.
	blockedMsg := doReq(t.Context(), http.MethodPost, "/api/bots/ops/message", "admin-tok", map[string]any{"message": "blocked during drain"})
	tbFailIf(t, blockedMsg.Code != http.StatusServiceUnavailable || !strings.Contains(blockedMsg.Body.String(), "hub_draining"), "expected 503 hub_draining during drain, got %d %s", blockedMsg.Code, blockedMsg.Body.String())

	// 2A Bootstrap hydration returns fresh draining state immediately.
	bootRec := doReq(t.Context(), http.MethodGet, "/api/bootstrap", "admin-tok", nil)
	tbFailIf(t, bootRec.Code != http.StatusOK, "bootstrap failed: %d", bootRec.Code)
	var bootPayload struct {
		Update update.Status `json:"update"`
	}
	tbMust(t, json.Unmarshal(bootRec.Body.Bytes(), &bootPayload))
	tbFailIf(t, bootPayload.Update.State != update.StateDraining || bootPayload.Update.ApprovalBotID != "ops" || bootPayload.Update.ApprovalID != ap2.ID, "bootstrap missing live draining update state: %+v", bootPayload.Update)

	// Security boundary: Bot & Chief tokens are strictly forbidden from calling /api/update/restart-now or /api/update/cancel.
	for _, tc := range []struct {
		name, tok, path string
	}{
		{"scoped-restart-now", opsTok, "/api/update/restart-now"},
		{"chief-restart-now", chiefTok, "/api/update/restart-now"},
		{"scoped-cancel", opsTok, "/api/update/cancel"},
		{"chief-cancel", chiefTok, "/api/update/cancel"},
	} {
		frec := doReq(t.Context(), http.MethodPost, tc.path, tc.tok, map[string]any{})
		tbFailIf(t, frec.Code != http.StatusForbidden, "%s must be 403, got %d %s", tc.name, frec.Code, frec.Body.String())
	}

	// 3. Human clicks Cancel mid-drain -> exits drain and restores service.
	cancelRec := doReq(t.Context(), http.MethodPost, "/api/update/cancel", "admin-tok", map[string]any{})
	tbFailIf(t, cancelRec.Code != http.StatusOK, "human cancel failed: %d %s", cancelRec.Code, cancelRec.Body.String())
	tbFailIf(t, h.IsDraining(), "expected drain cleared after cancel")

	// 4. Re-request V2, approve graceful, then human clicks "Restart now" mid-drain -> restarts immediately without waiting for busy turn!
	v2AgainRec := doReq(t.Context(), http.MethodPost, "/api/update/apply", opsTok, map[string]any{"localPath": stagedV2})
	tbFailIf(t, v2AgainRec.Code != http.StatusAccepted, "expected immediate 202 for V2 re-request, got %d %s", v2AgainRec.Code, v2AgainRec.Body.String())
	ap3 := waitPendingUpdateApproval(t, h, "ops")
	tbFailIf(t, doReq(t.Context(), http.MethodPost, "/api/approvals/"+ap3.ID+"/reply", "admin-tok", map[string]any{
		"decision": "allow_once",
		"optionId": hub.UpdateApprovalOptionGraceful,
	}).Code != http.StatusOK, "re-approve graceful failed")
	waitCondition(t, 3*time.Second, "hub enters draining after re-approved graceful callback", func() bool {
		return h.IsDraining() && mgr.Status().State == update.StateDraining
	})

	rnRec := doReq(t.Context(), http.MethodPost, "/api/update/restart-now", "admin-tok", map[string]any{})
	tbFailIf(t, rnRec.Code != http.StatusOK, "human restart-now failed: %d %s", rnRec.Code, rnRec.Body.String())
	select {
	case req := <-restartCh:
		tbFailIf(t, req.NewVersion != "0.4.7+v222", "expected V2 restart req, got %+v", req)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for OnRestart after human restart-now")
	}

	// 5. Direct immediate option on approval card skips drain and restarts immediately while busy turn is still active.
	restartCh2 := make(chan update.RestartRequest, 1)
	mgr2 := update.NewManager(update.Options{
		StateDir:          filepath.Join(tmp, "state-imm"),
		CurrentVersion:    "0.4.5",
		InstallTargetPath: targetBin,
		RestartGrace:      time.Millisecond,
		Drain: &update.DrainHooks{
			BeginDrain: func(reason string) update.DrainStatus {
				a := h.BeginDrain(reason)
				return update.DrainStatus{ActiveTurns: a.ActiveTurns, QueuedTurns: a.QueuedTurns, ActiveTasks: a.ActiveTasks, PendingInputs: a.PendingInputs}
			},
			EndDrain: h.EndDrain,
			WaitDrained: func(ctx context.Context, onChange func(update.DrainStatus)) error {
				return h.WaitDrained(ctx, func(a hub.DrainActivity) {
					if onChange != nil {
						onChange(update.DrainStatus{ActiveTurns: a.ActiveTurns, QueuedTurns: a.QueuedTurns, ActiveTasks: a.ActiveTasks, PendingInputs: a.PendingInputs})
					}
				})
			},
		},
		OnRestart: func(req update.RestartRequest) { restartCh2 <- req },
		OnChange:  func(st update.Status) { h.BroadcastUpdateStatus(st) },
	})
	h.EndDrain()
	s.SetUpdater(mgr2)
	v2ImmRec := doReq(t.Context(), http.MethodPost, "/api/update/apply", opsTok, map[string]any{"localPath": stagedV2, "force": true})
	tbFailIf(t, v2ImmRec.Code != http.StatusAccepted, "expected immediate 202 for V2 immediate-mode request, got %d %s", v2ImmRec.Code, v2ImmRec.Body.String())
	ap4 := waitPendingUpdateApproval(t, h, "ops")
	tbFailIf(t, doReq(t.Context(), http.MethodPost, "/api/approvals/"+ap4.ID+"/reply", "admin-tok", map[string]any{
		"decision": "allow_once",
		"optionId": hub.UpdateApprovalOptionImmediate,
	}).Code != http.StatusOK, "immediate approve failed")
	select {
	case req := <-restartCh2:
		tbFailIf(t, req.NewVersion != "0.4.7+v222", "expected V2 immediate restart req, got %+v", req)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for OnRestart after immediate option approval")
	}

	close(runner.release)
	<-turnDone
}

func TestUpdateConfigDefaultEnabledAndRemotePeerProxyParity(t *testing.T) {
	t.Parallel()
	remoteDir := t.TempDir()
	remoteSrv, _ := newTestServer(t, `{
		"http": {"host": "127.0.0.1", "port": 0, "apiToken": "tok-remote"},
		"bots": [{"id": "a", "name": "A", "harness": "opencode"}]
	}`)
	remoteSrv.SetUpdater(update.NewManager(update.Options{StateDir: filepath.Join(remoteDir, "state"), CurrentVersion: "0.3.274"}))
	remoteTS := httptest.NewServer(remoteSrv.srv.Handler)
	defer remoteTS.Close()

	localDir := t.TempDir()
	localSrv, _ := newTestServer(t, `{"http":{"host":"127.0.0.1","port":0,"apiToken":"tok-local"},"sync":{"peers":[{"id":"remote-a","label":"Remote A","url":"`+remoteTS.URL+`","token":"tok-remote"}]},"bots":[{"id":"a","name":"A","harness":"opencode"}]}`)
	localSrv.SetUpdater(update.NewManager(update.Options{StateDir: filepath.Join(localDir, "state"), CurrentVersion: "0.3.274"}))

	call := func(method, path, body string) update.Status {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer tok-local")
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		localSrv.srv.Handler.ServeHTTP(rec, req)
		tbLazyF(t, rec.Code != http.StatusOK, "%s %s failed: %d %s", func() []any { return []any{method, path, rec.Code, rec.Body.String()} })
		var st update.Status
		tbMustf(t, json.Unmarshal(rec.Body.Bytes(), &st), "decode status: %v")
		return st
	}

	// Both local and remote hosts default to autoCheck=true, autoApply=true, autoFollowPeers=true.
	localDefault := call(http.MethodGet, "/api/update", "")
	tbFailIf(t, !localDefault.Config.AutoCheck || !localDefault.Config.AutoApply || !localDefault.Config.AutoFollowPeers, "expected local defaults enabled: %+v", localDefault.Config)
	remoteDefault := call(http.MethodGet, "/api/update?peerId=remote-a", "")
	tbFailIf(t, !remoteDefault.Config.AutoCheck || !remoteDefault.Config.AutoApply || !remoteDefault.Config.AutoFollowPeers, "expected remote defaults enabled: %+v", remoteDefault.Config)

	// Explicit false on remote host does not affect local host and persists on remote.
	remotePatched := call(http.MethodPatch, "/api/update/config?peerId=remote-a", `{"autoApply":false}`)
	tbFailIf(t, remotePatched.Config.AutoApply || !remotePatched.Config.AutoCheck || !remotePatched.Config.AutoFollowPeers, "unexpected remote patched config: %+v", remotePatched.Config)
	localAfterRemote := call(http.MethodGet, "/api/update", "")
	tbFailIf(t, !localAfterRemote.Config.AutoApply, "remote patch should not alter local host config: %+v", localAfterRemote.Config)
	remoteAfter := call(http.MethodGet, "/api/update?peerId=remote-a", "")
	tbFailIf(t, remoteAfter.Config.AutoApply, "expected remote explicit false preserved: %+v", remoteAfter.Config)

	// Explicit false on local host persists cleanly.
	localPatched := call(http.MethodPatch, "/api/update/config", `{"autoApply":false}`)
	tbFailIf(t, localPatched.Config.AutoApply, "expected local explicit false: %+v", localPatched.Config)
	localAfter := call(http.MethodGet, "/api/update", "")
	tbFailIf(t, localAfter.Config.AutoApply, "expected local explicit false preserved: %+v", localAfter.Config)
}
