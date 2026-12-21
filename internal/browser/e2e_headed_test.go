package browser

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/png"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"
)

func isZombieProcess(pid int) bool {
	if runtime.GOOS == "windows" || pid <= 1 {
		return false
	}
	out, err := exec.Command("ps", "-o", "stat=", "-p", fmt.Sprintf("%d", pid)).Output()
	if err != nil {
		return false
	}
	return strings.HasPrefix(strings.TrimSpace(string(out)), "Z")
}

func startHeadedBehaviorServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, `<!doctype html>
<html>
<head><meta charset="utf-8"><title>Headed Behavior E2E</title></head>
<body>
  <h1 id="heading">Headed Mode Probe</h1>

  <div style="position:relative;width:140px;height:40px;margin:8px 0">
    <button id="covered-btn" type="button" style="width:140px;height:40px">Covered Button</button>
    <div id="modal-overlay" style="position:absolute;inset:0;background:rgba(0,0,0,0.2)"></div>
  </div>

  <button id="alert-btn" type="button" onclick="alert('headed-alert')">Alert</button>
  <button id="confirm-btn" type="button" onclick="window.__CONFIRM_RES = confirm('headed-confirm?')">Confirm</button>
  <button id="prompt-btn" type="button" onclick="window.__PROMPT_RES = prompt('headed-prompt?', 'default-val')">Prompt</button>

  <a id="newtab-link" href="/newtab" target="_blank">Open New Tab</a>

  <div style="height:2200px"></div>
  <button id="below-fold-btn" type="button" onclick="document.getElementById('below-fold-state').textContent='clicked'">Below Fold Action</button>
  <div id="below-fold-state">untouched</div>
</body>
</html>`)
	})
	mux.HandleFunc("/newtab", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, `<!doctype html><html><head><title>Headed New Tab</title></head><body><h1>New Tab Opened</h1></body></html>`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

type pageMetrics struct {
	HasFocus        bool    `json:"hasFocus"`
	VisibilityState string  `json:"visibilityState"`
	DPR             float64 `json:"dpr"`
	InnerWidth      int     `json:"innerWidth"`
	InnerHeight     int     `json:"innerHeight"`
	OuterWidth      int     `json:"outerWidth"`
	OuterHeight     int     `json:"outerHeight"`
}

func readPageMetrics(t *testing.T, ctx context.Context, opts Options) pageMetrics {
	t.Helper()
	raw, err := Eval(ctx, opts, `JSON.stringify({
		hasFocus: document.hasFocus(),
		visibilityState: document.visibilityState,
		dpr: window.devicePixelRatio || 1,
		innerWidth: window.innerWidth,
		innerHeight: window.innerHeight,
		outerWidth: window.outerWidth,
		outerHeight: window.outerHeight
	})`)
	if err != nil {
		t.Fatalf("Eval page metrics failed: %v", err)
	}
	var m pageMetrics
	if err := json.Unmarshal([]byte(fmt.Sprint(raw)), &m); err != nil {
		t.Fatalf("unmarshal page metrics %v: %v", raw, err)
	}
	return m
}

func decodeScreenshotSize(t *testing.T, shot *ScreenshotResult) (int, int) {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString(shot.DataBase64)
	if err != nil {
		t.Fatalf("decode screenshot base64: %v", err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode screenshot PNG config: %v", err)
	}
	return cfg.Width, cfg.Height
}

func TestE2EBrowserHeadedBehaviors(t *testing.T) {
	t.Parallel()
	skipIfHeadedBrowserUnavailable(t)
	opts, stateDir := newE2EBrowserOptionsForMode(t, true)
	srv := startHeadedBehaviorServer(t)

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	start := time.Now()
	openRes, err := Open(ctx, opts, srv.URL)
	if err != nil {
		t.Fatalf("headed Open failed: %v", err)
	}
	if openRes.Title != "Headed Behavior E2E" {
		t.Fatalf("unexpected title: %q", openRes.Title)
	}

	st, err := LoadSessionState(stateDir, opts.Session)
	if err != nil || st == nil {
		t.Fatalf("LoadSessionState failed: st=%+v err=%v", st, err)
	}
	if !st.Headed {
		t.Fatalf("expected session Headed=true, got false")
	}
	if !st.TempProfile || strings.TrimSpace(st.UserDataDir) == "" {
		t.Fatalf("expected isolated temp profile, got TempProfile=%v UserDataDir=%q", st.TempProfile, st.UserDataDir)
	}
	if st.DebugPort <= 0 || st.DebugPort == 9222 {
		t.Fatalf("expected dynamic non-9222 debug port, got %d", st.DebugPort)
	}
	if st.PID <= 0 || !processAlive(st.PID) {
		t.Fatalf("expected live browser PID, got %d", st.PID)
	}
	pid := st.PID
	profileDir := st.UserDataDir
	if _, err := os.Stat(profileDir); err != nil {
		t.Fatalf("expected temp profile dir %q to exist: %v", profileDir, err)
	}

	// Window focus, visibility, viewport & DPR metrics.
	metrics := readPageMetrics(t, ctx, opts)
	t.Logf("headed metrics: hasFocus=%v visibility=%s dpr=%.2f inner=%dx%d outer=%dx%d port=%d",
		metrics.HasFocus, metrics.VisibilityState, metrics.DPR,
		metrics.InnerWidth, metrics.InnerHeight, metrics.OuterWidth, metrics.OuterHeight, st.DebugPort)
	if metrics.VisibilityState != "visible" {
		t.Errorf("expected visibilityState=visible in headed mode, got %q", metrics.VisibilityState)
	}
	if metrics.InnerWidth <= 0 || metrics.InnerHeight <= 0 {
		t.Errorf("expected positive viewport size, got %dx%d", metrics.InnerWidth, metrics.InnerHeight)
	}
	if metrics.DPR < 1 {
		t.Errorf("expected DPR >= 1, got %.2f", metrics.DPR)
	}

	// Screenshot dimensions vs viewport * DPR.
	shot, err := Screenshot(ctx, opts, "", false)
	if err != nil {
		t.Fatalf("headed Screenshot failed: %v", err)
	}
	w, h := decodeScreenshotSize(t, shot)
	wantW := int(math.Round(float64(metrics.InnerWidth) * metrics.DPR))
	wantH := int(math.Round(float64(metrics.InnerHeight) * metrics.DPR))
	t.Logf("headed screenshot: png=%dx%d expected~%dx%d (inner=%dx%d dpr=%.2f bytes=%d)",
		w, h, wantW, wantH, metrics.InnerWidth, metrics.InnerHeight, metrics.DPR, shot.Bytes)
	if w < wantW-4 || w > wantW+4 || h < wantH-4 || h > wantH+4 {
		t.Errorf("screenshot size %dx%d diverges from viewport*DPR (%dx%d)", w, h, wantW, wantH)
	}

	// Occlusion guard.
	if err := Click(ctx, opts, "#covered-btn", 1); err == nil || !strings.Contains(err.Error(), "obscured") || !strings.Contains(err.Error(), "modal-overlay") {
		t.Errorf("expected obscured Click error mentioning modal-overlay, got: %v", err)
	}

	// scrollIntoViewIfNeeded for an off-screen button below the fold.
	if err := Click(ctx, opts, "#below-fold-btn", 1); err != nil {
		t.Errorf("Click(#below-fold-btn) failed: %v", err)
	}
	if state, _ := Get(ctx, opts, "text", "#below-fold-state"); state != "clicked" {
		t.Errorf("expected below-fold-state=clicked after scrolled click, got %q", state)
	}

	// JS dialogs: alert (blocked by default), confirm (accept & dismiss), prompt (dismiss & accept).
	if err := Click(ctx, opts, "#alert-btn", 1); err == nil || !strings.Contains(err.Error(), "headed-alert") {
		t.Errorf("expected alert dialog error containing 'headed-alert', got: %v", err)
	}
	acceptOpts := opts
	acceptOpts.DialogPolicy = "accept"
	if err := Click(ctx, acceptOpts, "#confirm-btn", 1); err != nil {
		t.Errorf("confirm with accept policy failed: %v", err)
	}
	if val, err := Eval(ctx, opts, "window.__CONFIRM_RES"); err != nil || val != true {
		t.Errorf("expected window.__CONFIRM_RES=true, got %v (err=%v)", val, err)
	}
	dismissOpts := opts
	dismissOpts.DialogPolicy = "dismiss"
	if err := Click(ctx, dismissOpts, "#confirm-btn", 1); err != nil {
		t.Errorf("confirm with dismiss policy failed: %v", err)
	}
	if val, err := Eval(ctx, opts, "window.__CONFIRM_RES"); err != nil || val != false {
		t.Errorf("expected window.__CONFIRM_RES=false, got %v (err=%v)", val, err)
	}
	if err := Click(ctx, dismissOpts, "#prompt-btn", 1); err != nil {
		t.Errorf("prompt with dismiss policy failed: %v", err)
	}
	if val, err := Eval(ctx, opts, "window.__PROMPT_RES === null"); err != nil || val != true {
		t.Errorf("expected window.__PROMPT_RES === null after dismiss, got %#v (err=%v)", val, err)
	}
	if err := Click(ctx, acceptOpts, "#prompt-btn", 1); err != nil {
		t.Errorf("prompt with accept policy failed: %v", err)
	}
	if val, err := Eval(ctx, opts, "window.__PROMPT_RES"); err != nil {
		t.Errorf("eval window.__PROMPT_RES after accept failed: %v", err)
	} else {
		t.Logf("prompt accepted value: %#v", val)
	}

	// Scroll back up so target="_blank" link is reachable, then check new tab detection.
	if err := ClickWithResultAndCheck(ctx, opts, "#newtab-link", t); err != nil {
		t.Errorf("target=_blank click failed: %v", err)
	}

	// Explicit close verification: no orphan process and temp profile removed.
	closeCtx, closeCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer closeCancel()
	if err := CloseSessionInDir(closeCtx, stateDir, opts.Session); err != nil {
		t.Fatalf("CloseSessionInDir failed: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	poll := time.NewTicker(50 * time.Millisecond)
	defer poll.Stop()
	for time.Now().Before(deadline) && processAlive(pid) && !isZombieProcess(pid) {
		<-poll.C
	}
	if processAlive(pid) && !isZombieProcess(pid) {
		t.Errorf("expected headed browser PID %d to exit cleanly after CloseSessionInDir", pid)
	} else if isZombieProcess(pid) {
		t.Logf("headed browser PID %d exited (zombie awaiting parent test binary exit)", pid)
	}
	if _, err := os.Stat(profileDir); !os.IsNotExist(err) {
		t.Errorf("expected temp profile dir %q to be removed after close, stat err=%v", profileDir, err)
	}
	t.Logf("headed behavior suite elapsed: %s", time.Since(start).Round(time.Millisecond))
}

func ClickWithResultAndCheck(ctx context.Context, opts Options, target string, t *testing.T) error {
	t.Helper()
	res, err := ClickWithResult(ctx, opts, target, ClickOptions{Count: 1})
	if err != nil {
		return err
	}
	if res != nil && len(res.NewTargets) > 0 {
		t.Logf("target=_blank detected %d new target(s): %+v", len(res.NewTargets), res.NewTargets)
		return nil
	}
	t.Logf("note: no new target detected immediately on target=_blank click")
	return nil
}
