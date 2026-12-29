package browser

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestValidateBrowserOpenURL(t *testing.T) {
	t.Parallel()
	allowed := []struct {
		in   string
		want string
	}{
		{"about:blank", "about:blank"},
		{"ABOUT:BLANK", "about:blank"},
		{"example.com", "https://example.com"},
		{"https://example.com/path?q=1", "https://example.com/path?q=1"},
		{"http://127.0.0.1:12345/test", "http://127.0.0.1:12345/test"},
		{"http://localhost:8080", "http://localhost:8080"},
	}
	for _, tc := range allowed {
		got, err := validateBrowserOpenURL(tc.in)
		if err != nil {
			t.Errorf("validateBrowserOpenURL(%q) unexpected error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("validateBrowserOpenURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	rejected := []string{
		"",
		"   ",
		"javascript:alert(1)",
		"JAVASCRIPT:void(0)",
		"data:text/html,<h1>hi</h1>",
		"file:///etc/passwd",
		"chrome://settings",
		"chrome-extension://abcdef/index.html",
		"vbscript:msgbox(1)",
		"view-source:https://example.com",
	}
	for _, in := range rejected {
		if got, err := validateBrowserOpenURL(in); err == nil {
			t.Errorf("validateBrowserOpenURL(%q) = %q, expected error", in, got)
		}
	}
}

func TestFormatAXTreeRootPropsContentEditableAndTruncation(t *testing.T) {
	t.Parallel()
	// Deliberately place a child node at index 0 so root is NOT nodes[0].
	nodes := []axNode{
		{
			NodeID:           "btn-dis",
			Role:             &axValue{Type: "role", Value: "button"},
			Name:             &axValue{Type: "string", Value: "Submit"},
			BackendDOMNodeID: 20,
			Properties: []axProperty{
				{Name: "disabled", Value: &axValue{Type: "boolean", Value: true}},
			},
		},
		{
			NodeID:           "root",
			Role:             &axValue{Type: "role", Value: "RootWebArea"},
			Name:             &axValue{Type: "string", Value: "Demo"},
			ChildIDs:         []string{"btn-dis", "ro-input", "chk", "exp", "sel", "ce", "icon-btn"},
		},
		{
			NodeID:           "ro-input",
			Role:             &axValue{Type: "role", Value: "textbox"},
			Name:             &axValue{Type: "string", Value: "Token"},
			BackendDOMNodeID: 21,
			Properties: []axProperty{
				{Name: "readonly", Value: &axValue{Type: "boolean", Value: true}},
			},
		},
		{
			NodeID:           "chk",
			Role:             &axValue{Type: "role", Value: "checkbox"},
			Name:             &axValue{Type: "string", Value: "Agree"},
			BackendDOMNodeID: 22,
			Properties: []axProperty{
				{Name: "checked", Value: &axValue{Type: "tristate", Value: "true"}},
			},
		},
		{
			NodeID:           "exp",
			Role:             &axValue{Type: "role", Value: "button"},
			Name:             &axValue{Type: "string", Value: "Menu"},
			BackendDOMNodeID: 23,
			Properties: []axProperty{
				{Name: "expanded", Value: &axValue{Type: "boolean", Value: true}},
			},
		},
		{
			NodeID:           "sel",
			Role:             &axValue{Type: "role", Value: "tab"},
			Name:             &axValue{Type: "string", Value: "Overview"},
			BackendDOMNodeID: 24,
			Properties: []axProperty{
				{Name: "selected", Value: &axValue{Type: "boolean", Value: true}},
			},
		},
		{
			NodeID:           "ce",
			Role:             &axValue{Type: "role", Value: "generic"},
			Name:             &axValue{Type: "string", Value: "Editor"},
			BackendDOMNodeID: 25,
			Properties: []axProperty{
				{Name: "editable", Value: &axValue{Type: "token", Value: "richtext"}},
			},
		},
		{
			NodeID:           "icon-btn",
			Role:             &axValue{Type: "role", Value: "button"},
			Description:      &axValue{Type: "string", Value: "Close panel"},
			BackendDOMNodeID: 26,
		},
	}

	fullTree, refs := formatAXTree(nodes, "Demo", "https://example.com/demo", SnapshotOptions{InteractiveOnly: true, Compact: true})
	if len(refs) != 7 {
		t.Fatalf("expected 7 interactive refs, got %d:\n%s", len(refs), fullTree)
	}
	for _, want := range []string{
		`[disabled] "Submit"`,
		`[readonly] "Token"`,
		`[checked=true] "Agree"`,
		`[expanded=true] "Menu"`,
		`[selected] "Overview"`,
		`[contenteditable] "Editor"`,
		`[button] "Close panel"`,
	} {
		if !strings.Contains(fullTree, want) {
			t.Errorf("snapshot tree missing %q:\n%s", want, fullTree)
		}
	}
	if !refs["@e1"].Disabled {
		t.Errorf("expected @e1 Disabled=true, got %+v", refs["@e1"])
	}
	if !refs["@e2"].ReadOnly {
		t.Errorf("expected @e2 ReadOnly=true, got %+v", refs["@e2"])
	}

	truncTree, truncRefs := formatAXTree(nodes, "Demo", "https://example.com/demo", SnapshotOptions{InteractiveOnly: true, Compact: true, MaxNodes: 3})
	if len(truncRefs) != 3 {
		t.Fatalf("expected 3 refs with MaxNodes=3, got %d", len(truncRefs))
	}
	if !strings.Contains(truncTree, "... [truncated: 4 more nodes]") {
		t.Fatalf("expected explicit truncation marker, got:\n%s", truncTree)
	}
}

func TestConcurrentSessionStateMutationsAndTempCleanup(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	const session = "race-test"
	const workers = 16
	var wg sync.WaitGroup
	errCh := make(chan error, workers*2)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			key := "@e" + string(rune('a'+idx))
			_, err := UpdateSessionState(dir, session, func(st *SessionState) error {
				if st.Refs == nil {
					st.Refs = make(map[string]RefEntry)
				}
				st.Refs[key] = RefEntry{Ref: key, BackendDOMNodeID: int64(idx + 1)}
				return nil
			})
			if err != nil {
				errCh <- err
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent UpdateSessionState error: %v", err)
	}
	loaded, err := LoadSessionState(dir, session)
	if err != nil || loaded == nil {
		t.Fatalf("LoadSessionState failed: st=%v err=%v", loaded, err)
	}
	if len(loaded.Refs) != workers {
		t.Fatalf("expected %d refs preserved under flock, got %d: %+v", workers, len(loaded.Refs), loaded.Refs)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir failed: %v", err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Errorf("leftover temp file found: %s", filepath.Join(dir, e.Name()))
		}
	}
}

func TestResolvePageTargetPinnedMissingErrors(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/json/list" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]TargetInfo{
				{ID: "OTHER-TAB", Type: "page", WebSocketDebuggerURL: "ws://127.0.0.1:9999/devtools/page/OTHER"},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	st := &SessionState{Session: "pinned", HTTPBase: srv.URL, TargetID: "PINNED-TAB", Pinned: true}
	if _, err := resolvePageTarget(context.Background(), st); err == nil || !strings.Contains(err.Error(), "pinned tab PINNED-TAB") {
		t.Fatalf("expected pinned tab error, got: %v", err)
	}
}

func TestEnsureSessionRetriesCDPVersionOnceBeforeKilling(t *testing.T) {
	t.Parallel()
	var versionCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/json/version":
			if versionCalls.Add(1) == 1 {
				http.Error(w, "temporary busy", http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(VersionInfo{Browser: "TestChrome", WebSocketDebuggerURL: "ws://127.0.0.1:9999/browser"})
		case "/json/list":
			wsURL := "ws" + strings.TrimPrefix(r.Host, "")
			_ = wsURL
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]TargetInfo{
				{ID: "T1", Type: "page", WebSocketDebuggerURL: "ws://" + r.Host + "/ws"},
			})
		case "/ws":
			c, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer c.Close(websocket.StatusNormalClosure, "")
			for {
				_, _, err := c.Read(r.Context())
				if err != nil {
					return
				}
			}
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	// Use os.Getpid() so ReapStaleSessions sees the session as alive (and EnsureSession must NOT kill it on transient 503).
	st := &SessionState{
		Session:  "retry-sess",
		PID:      os.Getpid(),
		Owned:    true,
		HTTPBase: srv.URL,
		TargetID: "T1",
	}
	if err := SaveSessionState(dir, st); err != nil {
		t.Fatalf("SaveSessionState: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	got, cli, err := EnsureSession(ctx, Options{Session: "retry-sess", StateDir: dir}, false)
	if err != nil {
		t.Fatalf("EnsureSession failed on transient CDP version hiccup: %v", err)
	}
	defer cli.Close()
	if got.TargetID != "T1" || versionCalls.Load() < 2 {
		t.Fatalf("expected retry succeeded with T1, calls=%d got=%+v", versionCalls.Load(), got)
	}
}

func TestCDPClientJavaScriptDialogPolicy(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		policy     string
		wantErr    bool
		wantAccept bool
	}{
		{name: "default error policy dismisses and returns error", policy: "error", wantErr: true, wantAccept: false},
		{name: "accept policy accepts silently", policy: "accept", wantErr: false, wantAccept: true},
		{name: "dismiss policy dismisses silently", policy: "dismiss", wantErr: false, wantAccept: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			acceptCh := make(chan bool, 1)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				c, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer c.Close(websocket.StatusNormalClosure, "")
				ctx := r.Context()
				for {
					_, data, err := c.Read(ctx)
					if err != nil {
						return
					}
					var req struct {
						ID     int64           `json:"id"`
						Method string          `json:"method"`
						Params json.RawMessage `json:"params"`
					}
					if json.Unmarshal(data, &req) != nil {
						continue
					}
					switch req.Method {
					case "Runtime.evaluate":
						ev := `{"method":"Page.javascriptDialogOpening","params":{"type":"confirm","message":"Delete item?"}}`
						_ = c.Write(ctx, websocket.MessageText, []byte(ev))
					case "Page.handleJavaScriptDialog":
						var p struct {
							Accept bool `json:"accept"`
						}
						_ = json.Unmarshal(req.Params, &p)
						acceptCh <- p.Accept
						_ = c.Write(ctx, websocket.MessageText, []byte(`{"id":`+jsonInt(req.ID)+`,"result":{}}`))
						// Unblock the held Runtime.evaluate call
						_ = c.Write(ctx, websocket.MessageText, []byte(`{"id":1,"result":{"result":{"type":"string","value":"ok"}}}`))
					default:
						_ = c.Write(ctx, websocket.MessageText, []byte(`{"id":`+jsonInt(req.ID)+`,"result":{}}`))
					}
				}
			}))
			defer srv.Close()

			wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cli, err := DialCDP(ctx, wsURL)
			if err != nil {
				t.Fatalf("DialCDP: %v", err)
			}
			defer cli.Close()
			cli.SetDialogPolicy(tc.policy)

			evalErr := cli.Call(ctx, "Runtime.evaluate", map[string]any{"expression": "confirm('Delete item?')"}, nil)
			select {
			case gotAccept := <-acceptCh:
				if gotAccept != tc.wantAccept {
					t.Fatalf("handleJavaScriptDialog accept=%v, want %v", gotAccept, tc.wantAccept)
				}
			case <-ctx.Done():
				t.Fatalf("timed out waiting for Page.handleJavaScriptDialog")
			}
			if tc.wantErr {
				if evalErr == nil || !strings.Contains(evalErr.Error(), "confirm") || !strings.Contains(evalErr.Error(), "Delete item?") {
					t.Fatalf("expected JavaScriptDialogError with type and message, got: %v", evalErr)
				}
			} else if evalErr != nil {
				t.Fatalf("unexpected error under policy %q: %v", tc.policy, evalErr)
			}
		})
	}
}

func jsonInt(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}
