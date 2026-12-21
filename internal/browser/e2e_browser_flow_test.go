package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

func e2eHeadedFromEnv() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("PEBBLE_BROWSER_TEST_HEADED"))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func skipIfHeadedBrowserUnavailable(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping real headed browser E2E in -short mode")
	}
	if runtime.GOOS == "linux" && strings.TrimSpace(os.Getenv("DISPLAY")) == "" && strings.TrimSpace(os.Getenv("WAYLAND_DISPLAY")) == "" {
		t.Skip("skipping headed browser E2E: no DISPLAY or WAYLAND_DISPLAY on Linux")
	}
	exe, err := FindBrowserExecutableForMode(true)
	if err != nil {
		t.Skipf("skipping real headed browser E2E: %v", err)
	}
	if isHeadlessShellExecutable(exe) {
		t.Skipf("skipping real headed browser E2E: %q is headless-only", exe)
	}
}

func newE2EBrowserOptionsForMode(t *testing.T, headed bool) (Options, string) {
	t.Helper()
	if headed {
		skipIfHeadedBrowserUnavailable(t)
	} else if _, err := FindBrowserExecutableForMode(false); err != nil {
		t.Skipf("skipping real headless browser E2E: %v", err)
	}
	dir := t.TempDir()
	mode := "headless"
	if headed {
		mode = "headed"
	}
	opts := Options{
		Session:  "e2e-" + mode + "-" + strings.ReplaceAll(strings.ToLower(t.Name()), "/", "-"),
		StateDir: dir,
		Headed:   headed,
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = CloseSessionInDir(ctx, opts.StateDir, opts.Session)
	})
	return opts, dir
}

func newE2EBrowserOptions(t *testing.T) (Options, string) {
	t.Helper()
	return newE2EBrowserOptionsForMode(t, e2eHeadedFromEnv())
}

func startSyntheticAppServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, `<!doctype html>
<html>
<head><meta charset="utf-8"><title>Pebble E2E Store</title></head>
<body>
  <main>
    <h1>Order Lookup</h1>
    <form id="lookup-form">
      <label for="order-input">Order ID</label>
      <input id="order-input" type="text" placeholder="Enter order id" />
      <button id="submit-btn" type="submit">Check Order</button>
    </form>
    <button id="disabled-btn" type="button" disabled>Disabled Action</button>
    <button id="hidden-btn" type="button" style="display:none" onclick="document.getElementById('hidden-clicked').textContent='yes'">Hidden Action</button>
    <div id="hidden-clicked">no</div>
    <button id="mutate-btn" type="button">Mutate Target</button>
    <div id="ephemeral-slot"><button id="temp-btn" type="button">Temporary Button</button></div>
    <div id="result-area" aria-live="polite"></div>
    <div id="shadow-host"></div>
    <iframe id="child-frame" title="Child Frame" src="/frame"></iframe>
    <a id="details-link" href="/item?id=ORD-42">View Item Details</a>
  </main>
  <script>
    const input = document.getElementById('order-input');
    const result = document.getElementById('result-area');
    let inputEvents = 0, changeEvents = 0;
    input.addEventListener('input', () => { inputEvents++; });
    input.addEventListener('change', () => { changeEvents++; });

    document.getElementById('lookup-form').addEventListener('submit', (e) => {
      e.preventDefault();
      const id = input.value.trim();
      result.innerHTML = '<div id="status-badge">Ready</div>';
      setTimeout(() => {
        const card = {
          id: id || 'UNKNOWN',
          title: 'Mechanical Keyboard',
          status: 'Shipped',
          price: '$149.00',
          url: location.origin + '/item?id=' + encodeURIComponent(id || 'UNKNOWN'),
          inputEvents: inputEvents,
          changeEvents: changeEvents
        };
        result.innerHTML =
          '<article id="extracted-item">' +
          '<h2 id="item-title">' + card.title + '</h2>' +
          '<span id="item-status">' + card.status + '</span>' +
          '<span id="item-price">' + card.price + '</span>' +
          '<span id="item-id">' + card.id + '</span>' +
          '<span id="event-counts">' + inputEvents + '/' + changeEvents + '</span>' +
          '<a id="action-link" href="' + card.url + '">Open Order</a>' +
          '</article>';
        window.__LAST_CARD_DATA__ = card;
      }, 60);
    });

    document.getElementById('mutate-btn').addEventListener('click', () => {
      const slot = document.getElementById('ephemeral-slot');
      slot.innerHTML = '<span id="replaced">Replaced</span>';
    });

    const host = document.getElementById('shadow-host');
    const sr = host.attachShadow({ mode: 'open' });
    sr.innerHTML = '<button id="shadow-btn" type="button">Shadow Button</button>';
  </script>
</body>
</html>`)
	})
	mux.HandleFunc("/frame", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, `<!doctype html><html><body><button id="iframe-btn" type="button">Iframe Button</button></body></html>`)
	})
	mux.HandleFunc("/item", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		id := r.URL.Query().Get("id")
		_, _ = fmt.Fprintf(w, `<!doctype html><html><head><title>Item %s</title></head><body><h1>Item Detail: %s</h1><p id="detail-status">Shipped</p></body></html>`, id, id)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func findRefByName(refs map[string]RefEntry, role, name string) (string, bool) {
	for ref, e := range refs {
		if (role == "" || e.Role == role) && e.Name == name {
			return ref, true
		}
	}
	return "", false
}

func TestE2EBrowserDiscoveryClickFormAndNavigation(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping real headless browser E2E in -short mode")
	}
	opts, _ := newE2EBrowserOptions(t)
	srv := startSyntheticAppServer(t)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Scenario A: Open -> Snapshot -> Fill -> Click -> Wait DOM update -> Navigate -> Screenshot
	openRes, err := Open(ctx, opts, srv.URL)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	if openRes.Title != "Pebble E2E Store" {
		t.Fatalf("unexpected title: %q", openRes.Title)
	}

	snap, err := Snapshot(ctx, opts, SnapshotOptions{InteractiveOnly: true, Compact: true})
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	inputRef, ok := findRefByName(snap.Refs, "textbox", "Order ID")
	if !ok {
		t.Fatalf("expected textbox 'Order ID' in snapshot, tree:\n%s", snap.Tree)
	}
	submitRef, ok := findRefByName(snap.Refs, "button", "Check Order")
	if !ok {
		t.Fatalf("expected button 'Check Order' in snapshot, tree:\n%s", snap.Tree)
	}

	if err := Fill(ctx, opts, inputRef, "ORD-42"); err != nil {
		t.Fatalf("Fill(%s) failed: %v", inputRef, err)
	}
	if err := Click(ctx, opts, submitRef, 1); err != nil {
		t.Fatalf("Click(%s) failed: %v", submitRef, err)
	}
	if err := Wait(ctx, opts, 0, "#extracted-item", "", 5*time.Second); err != nil {
		t.Fatalf("Wait(#extracted-item) failed: %v", err)
	}

	itemText, err := Get(ctx, opts, "text", "#extracted-item")
	if err != nil {
		t.Fatalf("Get text failed: %v", err)
	}
	for _, want := range []string{"Mechanical Keyboard", "Shipped", "$149.00", "ORD-42", "1/1"} {
		if !strings.Contains(itemText, want) {
			t.Fatalf("extracted item missing %q: %q", want, itemText)
		}
	}

	rawCard, err := Eval(ctx, opts, "JSON.stringify(window.__LAST_CARD_DATA__)")
	if err != nil {
		t.Fatalf("Eval failed: %v", err)
	}
	var cardData map[string]any
	if err := json.Unmarshal([]byte(fmt.Sprint(rawCard)), &cardData); err != nil {
		t.Fatalf("failed to parse extracted card JSON %v: %v", rawCard, err)
	}
	if cardData["title"] != "Mechanical Keyboard" || cardData["status"] != "Shipped" || cardData["price"] != "$149.00" {
		t.Fatalf("unexpected cardData: %+v", cardData)
	}

	shot, err := Screenshot(ctx, opts, "", false)
	if err != nil {
		t.Fatalf("Screenshot failed: %v", err)
	}
	if shot.Bytes < 100 || !bytes.HasPrefix([]byte(shot.DataBase64[:12]), []byte("iVBORw0KGgo")) {
		t.Fatalf("unexpected screenshot output: bytes=%d", shot.Bytes)
	}

	// Follow link navigation via refreshed snapshot
	snap2, err := Snapshot(ctx, opts, SnapshotOptions{InteractiveOnly: true, Compact: true})
	if err != nil {
		t.Fatalf("Snapshot 2 failed: %v", err)
	}
	linkRef, ok := findRefByName(snap2.Refs, "link", "Open Order")
	if !ok {
		t.Fatalf("expected link 'Open Order' in snapshot 2, tree:\n%s", snap2.Tree)
	}
	if err := Click(ctx, opts, linkRef, 1); err != nil {
		t.Fatalf("Click(%s) failed: %v", linkRef, err)
	}
	if err := Wait(ctx, opts, 0, "#detail-status", "Shipped", 5*time.Second); err != nil {
		t.Fatalf("Wait after navigation failed: %v", err)
	}
	navURL, err := Get(ctx, opts, "url", "")
	if err != nil {
		t.Fatalf("Get url failed: %v", err)
	}
	if !strings.Contains(navURL, "/item?id=ORD-42") {
		t.Fatalf("expected navigated URL to contain /item?id=ORD-42, got %q", navURL)
	}
}

func TestE2EBrowserEdgeCasesStaleHiddenDisabledShadowAndIframe(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping real headless browser E2E in -short mode")
	}
	opts, _ := newE2EBrowserOptions(t)
	srv := startSyntheticAppServer(t)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if _, err := Open(ctx, opts, srv.URL); err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	snap, err := Snapshot(ctx, opts, SnapshotOptions{InteractiveOnly: true, Compact: true})
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	// 1. Unknown ref rejected
	if err := Click(ctx, opts, "@e999", 1); err == nil || !strings.Contains(err.Error(), "unknown ref") {
		t.Fatalf("expected unknown ref error, got: %v", err)
	}

	// 2. Stale ref after DOM mutation rejected
	tempRef, ok := findRefByName(snap.Refs, "button", "Temporary Button")
	if !ok {
		t.Fatalf("expected Temporary Button in snapshot, tree:\n%s", snap.Tree)
	}
	mutateRef, ok := findRefByName(snap.Refs, "button", "Mutate Target")
	if !ok {
		t.Fatalf("expected Mutate Target in snapshot, tree:\n%s", snap.Tree)
	}
	if err := Click(ctx, opts, mutateRef, 1); err != nil {
		t.Fatalf("Click mutateRef failed: %v", err)
	}
	if err := Wait(ctx, opts, 0, "#replaced", "Replaced", 5*time.Second); err != nil {
		t.Fatalf("Wait(#replaced) failed: %v", err)
	}
	if err := Click(ctx, opts, tempRef, 1); err == nil {
		t.Fatalf("expected stale ref error clicking %s after DOM removal, got nil", tempRef)
	}

	// 3. Report actual AX discovery status for hidden / disabled / shadow DOM / iframe
	_, hasHidden := findRefByName(snap.Refs, "button", "Hidden Action")
	_, hasDisabled := findRefByName(snap.Refs, "button", "Disabled Action")
	_, hasShadow := findRefByName(snap.Refs, "button", "Shadow Button")
	_, hasIframe := findRefByName(snap.Refs, "button", "Iframe Button")
	t.Logf("AX discovery flags: hidden=%v disabled=%v shadow=%v iframe=%v", hasHidden, hasDisabled, hasShadow, hasIframe)

	if hasHidden {
		t.Errorf("hidden display:none button should not appear in interactive snapshot")
	}

	// 4. Hidden CSS selector click behavior (record whether fallback triggers JS click)
	if err := Click(ctx, opts, "#hidden-btn", 1); err != nil {
		t.Logf("Click(#hidden-btn) returned error (good): %v", err)
	} else {
		hiddenState, _ := Get(ctx, opts, "text", "#hidden-clicked")
		t.Logf("Click(#hidden-btn) succeeded via fallback; hidden-clicked=%q", hiddenState)
	}

	// 5. Disabled button click behavior
	if hasDisabled {
		disRef, _ := findRefByName(snap.Refs, "button", "Disabled Action")
		if err := Click(ctx, opts, disRef, 1); err != nil {
			t.Logf("Click(disabled %s) returned error: %v", disRef, err)
		} else {
			t.Logf("Click(disabled %s) returned nil (no disabled guard in Click)", disRef)
		}
	}

	// 6. Wait timeout behaves deterministically for missing selector
	if err := Wait(ctx, opts, 0, "#never-exists-element", "", 350*time.Millisecond); err == nil {
		t.Fatalf("expected wait timeout error for missing selector")
	}
}
