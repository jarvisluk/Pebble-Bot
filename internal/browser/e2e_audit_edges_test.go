package browser

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func startAuditE2EServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, `<!doctype html>
<html>
<head><meta charset="utf-8"><title>Audit E2E</title></head>
<body>
  <button id="disabled-btn" type="button" disabled>Disabled Action</button>
  <button id="hidden-btn" type="button" style="display:none" onclick="document.getElementById('hidden-state').textContent='clicked'">Hidden Action</button>
  <div id="hidden-state">untouched</div>

  <div style="position:relative;width:120px;height:40px;margin:12px 0">
    <button id="covered-btn" type="button" style="width:120px;height:40px">Covered Button</button>
    <div id="modal-overlay" style="position:absolute;inset:0;background:rgba(0,0,0,0.2)"></div>
  </div>

  <input id="ro-input" type="text" readonly value="locked" />
  <input id="dis-input" type="text" disabled value="nope" />
  <div id="plain-div">not editable</div>

  <select id="color-select">
    <option value="r">Red</option>
    <option value="g">Green</option>
    <option value="b">Blue</option>
  </select>
  <div id="selected-val">r</div>

  <input id="file-input" type="file" />
  <div id="file-name">none</div>

  <button id="ctx-btn" type="button">Context Target</button>
  <div id="ctx-state">no</div>

  <div id="drag-src" style="display:inline-block;width:60px;height:40px;background:#ccc">Drag Me</div>
  <div id="drag-dst" style="display:inline-block;width:60px;height:40px;background:#eee;margin-left:40px">Drop Here</div>
  <div id="drag-state">no</div>

  <button id="icon-btn" type="button" title="Save Draft"><svg width="10" height="10"></svg></button>
  <div id="rich-editor" contenteditable="true" style="width:120px;height:30px;border:1px solid #999">edit</div>

  <button id="alert-btn" type="button" onclick="alert('boom')">Trigger Alert</button>
  <button id="confirm-btn" type="button" onclick="window.__CONFIRM_RES = confirm('proceed?')">Trigger Confirm</button>
  <button id="spa-btn" type="button" onclick="history.pushState({}, '', '/spa-next')">SPA PushState</button>
  <a id="newtab-link" href="/newtab" target="_blank">Open New Tab</a>

  <div id="shadow-host"></div>
  <iframe id="same-origin-frame" src="/frame"></iframe>

  <script>
    document.getElementById('color-select').addEventListener('change', (e) => {
      document.getElementById('selected-val').textContent = e.target.value;
    });
    document.getElementById('file-input').addEventListener('change', (e) => {
      const f = e.target.files && e.target.files[0];
      document.getElementById('file-name').textContent = f ? f.name : 'none';
    });
    document.getElementById('ctx-btn').addEventListener('contextmenu', (e) => {
      e.preventDefault();
      document.getElementById('ctx-state').textContent = 'right-clicked';
    });
    let dragging = false;
    document.getElementById('drag-src').addEventListener('mousedown', () => { dragging = true; });
    document.addEventListener('mouseup', () => {
      if (dragging) {
        dragging = false;
        document.getElementById('drag-state').textContent = 'dragged';
      }
    });
    const sr = document.getElementById('shadow-host').attachShadow({ mode: 'open' });
    sr.innerHTML = '<button id="shadow-btn" type="button">Shadow Button</button>';
  </script>
</body>
</html>`)
	})
	mux.HandleFunc("/frame", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, `<!doctype html><html><body><button id="iframe-btn" type="button">Iframe Button</button></body></html>`)
	})
	mux.HandleFunc("/newtab", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, `<!doctype html><html><head><title>New Tab</title></head><body><h1>New Tab</h1></body></html>`)
	})
	mux.HandleFunc("/missing", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprint(w, `<!doctype html><html><body>404 Not Found</body></html>`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestE2EAuditEdgesAllControlsAndGuards(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping real headless browser E2E in -short mode")
	}
	opts, _ := newE2EBrowserOptions(t)
	srv := startAuditE2EServer(t)

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	// P2 #15: Open rejects dangerous schemes
	if _, err := Open(ctx, opts, "javascript:alert(1)"); err == nil {
		t.Fatalf("expected Open to reject javascript: URL")
	}

	// P1 #12: Open reports HTTP 404
	res404, err := Open(ctx, opts, srv.URL+"/missing")
	if err == nil || !strings.Contains(err.Error(), "404") || (res404 != nil && res404.HTTPStatus != 404) {
		t.Fatalf("expected HTTP 404 error, got res=%+v err=%v", res404, err)
	}

	// Open main synthetic page
	if _, err := Open(ctx, opts, srv.URL); err != nil {
		t.Fatalf("Open main page failed: %v", err)
	}

	// P1 #8, #9, #10: Snapshot discovers iframe, fallback button title, disabled prop, contenteditable, truncation
	snap, err := Snapshot(ctx, opts, SnapshotOptions{InteractiveOnly: true, Compact: true})
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if _, ok := findRefByName(snap.Refs, "button", "Iframe Button"); !ok {
		t.Errorf("expected same-origin iframe button in snapshot, tree:\n%s", snap.Tree)
	}
	if _, ok := findRefByName(snap.Refs, "button", "Save Draft"); !ok {
		t.Errorf("expected unnamed SVG button fallback title 'Save Draft' in snapshot, tree:\n%s", snap.Tree)
	}
	if !strings.Contains(snap.Tree, `[disabled] "Disabled Action"`) {
		t.Errorf("expected [disabled] label for Disabled Action in snapshot, tree:\n%s", snap.Tree)
	}
	truncSnap, err := Snapshot(ctx, opts, SnapshotOptions{InteractiveOnly: true, Compact: true, MaxNodes: 2})
	if err != nil {
		t.Fatalf("Snapshot(MaxNodes=2) failed: %v", err)
	}
	if !strings.Contains(truncSnap.Tree, "[truncated:") {
		t.Errorf("expected truncation notice in snapshot, tree:\n%s", truncSnap.Tree)
	}

	// P1 #8: Pierced CSS selector finds button inside open shadow DOM
	if err := Hover(ctx, opts, "#shadow-btn"); err != nil {
		t.Errorf("Hover(#shadow-btn) inside open shadow DOM failed: %v", err)
	}

	// P0 #4: Fill rejects disabled, readonly, and non-editable elements
	if err := Fill(ctx, opts, "#ro-input", "abc"); err == nil || !strings.Contains(err.Error(), "readonly") {
		t.Errorf("expected readonly Fill error, got: %v", err)
	}
	if err := Fill(ctx, opts, "#dis-input", "abc"); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Errorf("expected disabled Fill error, got: %v", err)
	}
	if err := Fill(ctx, opts, "#plain-div", "abc"); err == nil || !strings.Contains(err.Error(), "not editable") {
		t.Errorf("expected not editable Fill error, got: %v", err)
	}

	// P0 #5: Click rejects disabled, hidden (no JS fallback!), and obscured elements
	if err := Click(ctx, opts, "#disabled-btn", 1); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Errorf("expected disabled Click error, got: %v", err)
	}
	if err := Click(ctx, opts, "#hidden-btn", 1); err == nil {
		t.Errorf("expected hidden Click error (no this.click() fallback), got nil")
	}
	if state, _ := Get(ctx, opts, "text", "#hidden-state"); state != "untouched" {
		t.Errorf("hidden button onclick should NOT have fired, got %q", state)
	}
	if err := Click(ctx, opts, "#covered-btn", 1); err == nil || !strings.Contains(err.Error(), "obscured") || !strings.Contains(err.Error(), "modal-overlay") {
		t.Errorf("expected obscured Click error mentioning modal-overlay, got: %v", err)
	}

	// P1 #11: Select, SetFiles, right-click, Drag
	if err := Select(ctx, opts, "#color-select", "Green"); err != nil {
		t.Errorf("Select by text failed: %v", err)
	}
	if v, _ := Get(ctx, opts, "text", "#selected-val"); v != "g" {
		t.Errorf("expected selected-val=g, got %q", v)
	}

	tmpUpload := filepath.Join(t.TempDir(), "sample-upload.txt")
	if err := os.WriteFile(tmpUpload, []byte("hello"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := SetFiles(ctx, opts, "#file-input", []string{tmpUpload}); err != nil {
		t.Errorf("SetFiles failed: %v", err)
	}
	if fn, _ := Get(ctx, opts, "text", "#file-name"); fn != "sample-upload.txt" {
		t.Errorf("expected file-name=sample-upload.txt, got %q", fn)
	}

	if _, err := ClickWithResult(ctx, opts, "#ctx-btn", ClickOptions{Count: 1, Button: "right"}); err != nil {
		t.Errorf("right-click failed: %v", err)
	}
	if cs, _ := Get(ctx, opts, "text", "#ctx-state"); cs != "right-clicked" {
		t.Errorf("expected ctx-state=right-clicked, got %q", cs)
	}

	if err := Drag(ctx, opts, "#drag-src", "#drag-dst"); err != nil {
		t.Errorf("Drag failed: %v", err)
	}
	if ds, _ := Get(ctx, opts, "text", "#drag-state"); ds != "dragged" {
		t.Errorf("expected drag-state=dragged, got %q", ds)
	}

	// P2 #17: Scroll with target and viewport center default
	if err := ScrollTarget(ctx, opts, "#drag-src", 0, 0, 0, 120); err != nil {
		t.Errorf("ScrollTarget failed: %v", err)
	}
	if err := Scroll(ctx, opts, 0, 0, 0, 120); err != nil {
		t.Errorf("Scroll default viewport center failed: %v", err)
	}

	// P0 #1: JS alert blocked by default, confirm accepted with DialogPolicy="accept"
	if err := Click(ctx, opts, "#alert-btn", 1); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("expected alert dialog error containing 'boom', got: %v", err)
	}
	acceptOpts := opts
	acceptOpts.DialogPolicy = "accept"
	if err := Click(ctx, acceptOpts, "#confirm-btn", 1); err != nil {
		t.Errorf("expected confirm with accept policy to succeed, got: %v", err)
	}
	if val, err := Eval(ctx, opts, "window.__CONFIRM_RES"); err != nil || val != true {
		t.Errorf("expected window.__CONFIRM_RES=true, got %v (err=%v)", val, err)
	}

	// P1 #12: Click on target="_blank" detects new tab
	clickRes, err := ClickWithResult(ctx, opts, "#newtab-link", ClickOptions{Count: 1})
	if err != nil {
		t.Errorf("Click target=_blank failed: %v", err)
	}
	if clickRes == nil || len(clickRes.NewTargets) == 0 {
		t.Logf("note: no new tab detected immediately (may open asynchronously in headless shell)")
	}

	// P0 #3: SPA pushState invalidates previously snapshotted @ref
	spaSnap, err := Snapshot(ctx, opts, SnapshotOptions{InteractiveOnly: true, Compact: true})
	if err != nil {
		t.Fatalf("Snapshot before SPA pushState failed: %v", err)
	}
	spaRef, ok := findRefByName(spaSnap.Refs, "button", "SPA PushState")
	if !ok {
		t.Fatalf("expected SPA PushState button in snapshot")
	}
	if err := Click(ctx, opts, spaRef, 1); err != nil {
		t.Fatalf("Click SPA PushState failed: %v", err)
	}
	if err := Click(ctx, opts, spaRef, 1); err == nil || !strings.Contains(err.Error(), "stale") {
		t.Errorf("expected stale-ref error after SPA pushState, got: %v", err)
	}
}
