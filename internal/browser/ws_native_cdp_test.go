package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/coder/websocket"
)

type recordedWSRequest struct {
	ID        int64          `json:"id"`
	SessionID string         `json:"sessionId"`
	Method    string         `json:"method"`
	Params    map[string]any `json:"params"`
}

type mockWSOnlyCDPServer struct {
	srv         *httptest.Server
	httpEnabled bool

	mu             sync.Mutex
	targets        []TargetInfo
	activeTargetID string
	nextTargetSeq  int
	nextSessionSeq int
	sessions       map[string]string // sessionID -> targetID
	requests       []recordedWSRequest
	spawnTabOnClick bool
}

func startMockWSOnlyCDPServer(t *testing.T, httpEnabled bool) *mockWSOnlyCDPServer {
	t.Helper()
	m := &mockWSOnlyCDPServer{
		httpEnabled:    httpEnabled,
		activeTargetID: "page-1",
		targets: []TargetInfo{
			{ID: "page-1", Type: "page", Title: "Initial Page", URL: "https://example.com/start"},
		},
		sessions: make(map[string]string),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/json/version", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		enabled := m.httpEnabled
		m.mu.Unlock()
		if !enabled {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(VersionInfo{
			Browser:              "Chrome/144.0.0.0",
			ProtocolVersion:      "1.3",
			WebSocketDebuggerURL: m.browserWSURL(),
		})
	})
	mux.HandleFunc("/json/list", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})
	mux.HandleFunc("/devtools/browser/test-guid", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "")
		ctx := r.Context()
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var req recordedWSRequest
			if err := json.Unmarshal(data, &req); err != nil {
				continue
			}
			m.mu.Lock()
			m.requests = append(m.requests, req)
			result, errResp := m.handleMethodLocked(req)
			m.mu.Unlock()

			resp := map[string]any{"id": req.ID}
			if req.SessionID != "" {
				resp["sessionId"] = req.SessionID
			}
			if errResp != nil {
				resp["error"] = errResp
			} else {
				resp["result"] = result
			}
			payload, _ := json.Marshal(resp)
			if err := conn.Write(ctx, websocket.MessageText, payload); err != nil {
				return
			}
			if req.Method == "Page.navigate" {
				ev, _ := json.Marshal(map[string]any{
					"method":    "Page.loadEventFired",
					"sessionId": req.SessionID,
					"params":    map[string]any{"timestamp": 1},
				})
				_ = conn.Write(ctx, websocket.MessageText, ev)
			}
		}
	})

	m.srv = httptest.NewServer(mux)
	t.Cleanup(m.srv.Close)
	return m
}

func (m *mockWSOnlyCDPServer) browserWSURL() string {
	return "ws" + strings.TrimPrefix(m.srv.URL, "http") + "/devtools/browser/test-guid"
}

func (m *mockWSOnlyCDPServer) recordedRequests() []recordedWSRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]recordedWSRequest, len(m.requests))
	copy(out, m.requests)
	return out
}

func (m *mockWSOnlyCDPServer) handleMethodLocked(req recordedWSRequest) (any, *cdpError) {
	switch req.Method {
	case "Browser.getVersion":
		return map[string]any{
			"protocolVersion": "1.3",
			"product":         "Chrome/144.0.7559.1",
			"revision":        "abc",
			"userAgent":       "Chrome/144",
			"jsVersion":       "14.4",
		}, nil
	case "Target.getTargets":
		infos := make([]map[string]any, 0, len(m.targets))
		for _, t := range m.targets {
			infos = append(infos, map[string]any{
				"targetId": t.ID,
				"type":     t.Type,
				"title":    t.Title,
				"url":      t.URL,
			})
		}
		return map[string]any{"targetInfos": infos}, nil
	case "Target.createTarget":
		m.nextTargetSeq++
		id := fmt.Sprintf("page-created-%d", m.nextTargetSeq)
		u, _ := req.Params["url"].(string)
		if u == "" {
			u = "about:blank"
		}
		m.targets = append(m.targets, TargetInfo{ID: id, Type: "page", Title: "New Tab", URL: u})
		return map[string]any{"targetId": id}, nil
	case "Target.activateTarget":
		if id, ok := req.Params["targetId"].(string); ok {
			m.activeTargetID = id
		}
		return map[string]any{}, nil
	case "Target.closeTarget":
		id, _ := req.Params["targetId"].(string)
		kept := m.targets[:0]
		found := false
		for _, t := range m.targets {
			if t.ID == id {
				found = true
				continue
			}
			kept = append(kept, t)
		}
		m.targets = kept
		return map[string]any{"success": found}, nil
	case "Target.attachToTarget":
		if flatten, _ := req.Params["flatten"].(bool); !flatten {
			return nil, &cdpError{Code: -32602, Message: "expected flatten:true"}
		}
		tid, _ := req.Params["targetId"].(string)
		m.nextSessionSeq++
		sid := fmt.Sprintf("flat-sess-%d", m.nextSessionSeq)
		m.sessions[sid] = tid
		return map[string]any{"sessionId": sid}, nil
	case "Page.navigate":
		tid := m.sessions[req.SessionID]
		u, _ := req.Params["url"].(string)
		for i := range m.targets {
			if m.targets[i].ID == tid {
				m.targets[i].URL = u
				m.targets[i].Title = "Navigated"
			}
		}
		return map[string]any{"frameId": "frame-1"}, nil
	case "Runtime.evaluate":
		tid := m.sessions[req.SessionID]
		var cur TargetInfo
		for _, t := range m.targets {
			if t.ID == tid {
				cur = t
				break
			}
		}
		expr, _ := req.Params["expression"].(string)
		switch {
		case strings.Contains(expr, "location.href") && strings.Contains(expr, "document.title"):
			return map[string]any{"result": map[string]any{"type": "object", "value": map[string]any{"u": cur.URL, "t": cur.Title}}}, nil
		case expr == "location.href":
			return map[string]any{"result": map[string]any{"type": "string", "value": cur.URL}}, nil
		case expr == "1 + 1":
			return map[string]any{"result": map[string]any{"type": "number", "value": 2}}, nil
		default:
			return map[string]any{"result": map[string]any{"type": "string", "value": "ok"}}, nil
		}
	case "DOM.getDocument":
		return map[string]any{"root": map[string]any{"nodeId": 1}}, nil
	case "DOM.querySelector":
		return map[string]any{"nodeId": 10}, nil
	case "DOM.describeNode":
		return map[string]any{"node": map[string]any{"backendNodeId": 100}}, nil
	case "DOM.resolveNode":
		return map[string]any{"object": map[string]any{"objectId": "obj-100"}}, nil
	case "DOM.getBoxModel":
		return map[string]any{"model": map[string]any{"content": []float64{10, 10, 50, 10, 50, 30, 10, 30}}}, nil
	case "Runtime.callFunctionOn":
		fn, _ := req.Params["functionDeclaration"].(string)
		if strings.Contains(fn, "obscured") {
			return map[string]any{"result": map[string]any{"value": map[string]any{"disabled": false, "obscured": false}}}, nil
		}
		return map[string]any{"result": map[string]any{"value": false}}, nil
	case "Input.dispatchMouseEvent":
		if typ, _ := req.Params["type"].(string); typ == "mouseReleased" && m.spawnTabOnClick {
			m.spawnTabOnClick = false
			m.targets = append(m.targets, TargetInfo{ID: "page-popup", Type: "page", Title: "Popup", URL: "https://example.com/popup"})
		}
		return map[string]any{}, nil
	default:
		return map[string]any{}, nil
	}
}

func TestMarshalAndUnmarshalCDPWithSessionID(t *testing.T) {
	t.Parallel()

	params := map[string]any{"expression": "1 + 1", "returnByValue": true}
	got, err := marshalCDPRequestInto(nil, 7, "flat-sess-1", "Runtime.evaluate", params)
	tbMustf(t, err, "marshalCDPRequestInto: %v")
	want, err := json.Marshal(cdpRequest{ID: 7, SessionID: "flat-sess-1", Method: "Runtime.evaluate", Params: params})
	tbMustf(t, err, "json.Marshal: %v")
	tbFailIf(t, string(got) != string(want), "sessionId marshal mismatch:\ngot:  %s\nwant: %s", got, want)

	gotNoParams, err := marshalCDPRequestInto(nil, 8, "flat-sess-2", "Page.enable", nil)
	tbMustf(t, err, "marshalCDPRequestInto nil params: %v")
	wantNoParams, err := json.Marshal(cdpRequest{ID: 8, SessionID: "flat-sess-2", Method: "Page.enable"})
	tbMustf(t, err, "json.Marshal nil params: %v")
	tbFailIf(t, string(gotNoParams) != string(wantNoParams), "sessionId nil params mismatch:\ngot:  %s\nwant: %s", gotNoParams, wantNoParams)

	rawEvent := []byte(`{"method":"Page.loadEventFired","sessionId":"flat-sess-1","params":{"timestamp":12}}`)
	msg, err := unmarshalCDPMessage(rawEvent)
	tbMustf(t, err, "unmarshalCDPMessage: %v")
	tbFailIf(t, msg.Method != "Page.loadEventFired" || msg.SessionID != "flat-sess-1", "unexpected unmarshaled msg: %+v", msg)
}

func TestResolveOptionsAutoConnectEnv(t *testing.T) {
	t.Setenv("PEBBLE_BROWSER_AUTO_CONNECT", "1")
	got := ResolveOptions(Options{})
	tbFailIf(t, !got.AutoConnect, "expected AutoConnect=true for PEBBLE_BROWSER_AUTO_CONNECT=1")

	t.Setenv("PEBBLE_BROWSER_AUTO_CONNECT", "true")
	got = ResolveOptions(Options{})
	tbFailIf(t, !got.AutoConnect, "expected AutoConnect=true for PEBBLE_BROWSER_AUTO_CONNECT=true")

	t.Setenv("PEBBLE_BROWSER_AUTO_CONNECT", "false")
	got = ResolveOptions(Options{})
	tbFailIf(t, got.AutoConnect, "expected AutoConnect=false for PEBBLE_BROWSER_AUTO_CONNECT=false")
}

func TestWSOnlyFlatSessionEndToEnd(t *testing.T) {
	stateDir := t.TempDir()
	mock := startMockWSOnlyCDPServer(t, false)
	opts := Options{
		Session:     "ws-only-sess",
		StateDir:    stateDir,
		CDPEndpoint: mock.browserWSURL(),
	}

	// 1. Open navigates via flat sessionId while Target.* uses empty sessionId (CallRoot).
	openRes, err := Open(context.Background(), opts, "https://example.com/dashboard")
	tbMustf(t, err, "Open over WS-only: %v")
	tbFailIf(t, openRes.TargetID != "page-1" || openRes.URL != "https://example.com/dashboard", "unexpected OpenResult: %+v", openRes)

	saved, err := LoadSessionState(stateDir, "ws-only-sess")
	tbFailIf(t, err != nil || saved == nil || !saved.WSOnly || saved.WSURL != mock.browserWSURL(), "expected persisted WSOnly session, got %+v err=%v", saved, err)

	// 2. Subsequent command reuses saved WS-only state without needing --cdp flag again.
	followOpts := Options{Session: "ws-only-sess", StateDir: stateDir}
	val, err := Eval(context.Background(), followOpts, "1 + 1")
	tbMustf(t, err, "Eval over persisted WS-only session: %v")
	tbFailIf(t, fmt.Sprint(val) != "2", "Eval(1+1) = %v, want 2", val)

	// 3. ClickWithResult detects newly spawned tab via WS Target.getTargets.
	mock.mu.Lock()
	mock.spawnTabOnClick = true
	mock.mu.Unlock()
	clickRes, err := ClickWithResult(context.Background(), followOpts, "#open-popup", ClickOptions{Count: 1})
	tbMustf(t, err, "ClickWithResult over WS-only: %v")
	tbFailIf(t, clickRes == nil || len(clickRes.NewTargets) != 1 || clickRes.NewTargets[0].ID != "page-popup", "expected new popup target, got %+v", clickRes)

	// 4. ListTabs / NewTab / SwitchTab / CloseTab all operate over WS Target.*.
	tabs, activeID, err := ListTabs(context.Background(), followOpts)
	tbMustf(t, err, "ListTabs over WS-only: %v")
	tbFailIf(t, len(tabs) != 2 || activeID != "page-1", "ListTabs got len=%d active=%q", len(tabs), activeID)

	created, err := NewTab(context.Background(), followOpts, "https://example.com/new")
	tbMustf(t, err, "NewTab over WS-only: %v")
	tbFailIf(t, created == nil || created.ID == "" || created.URL != "https://example.com/new", "unexpected NewTab: %+v", created)

	switched, err := SwitchTab(context.Background(), followOpts, "page-1")
	tbMustf(t, err, "SwitchTab over WS-only: %v")
	tbFailIf(t, switched.ID != "page-1", "SwitchTab got %+v", switched)

	tbMustf(t, CloseTab(context.Background(), followOpts, created.ID), "CloseTab over WS-only: %v")

	// Verify protocol invariant: Browser.* / Target.* used empty sessionId; page commands used non-empty flat sessionId.
	var sawRootTarget, sawFlatEval bool
	for _, req := range mock.recordedRequests() {
		if strings.HasPrefix(req.Method, "Target.") || strings.HasPrefix(req.Method, "Browser.") {
			tbFailIf(t, req.SessionID != "", "root method %s must send empty sessionId, got %q", req.Method, req.SessionID)
			if req.Method == "Target.attachToTarget" {
				sawRootTarget = true
			}
		} else {
			tbFailIf(t, req.SessionID == "", "page method %s must send flat sessionId", req.Method)
			if req.Method == "Runtime.evaluate" {
				sawFlatEval = true
			}
		}
	}
	tbFailIf(t, !sawRootTarget || !sawFlatEval, "missing expected WS requests: sawRootTarget=%v sawFlatEval=%v", sawRootTarget, sawFlatEval)
}

func TestDualTransportFallbackWhenHTTPTargetsFail(t *testing.T) {
	stateDir := t.TempDir()
	// HTTP /json/version succeeds, but /json/list returns 404 -> must fall back seamlessly to WS Target.* + flat session.
	mock := startMockWSOnlyCDPServer(t, true)
	st, cli, err := EnsureSession(context.Background(), Options{
		Session:     "dual-fallback",
		StateDir:    stateDir,
		CDPEndpoint: mock.srv.URL,
	}, true)
	tbMustf(t, err, "EnsureSession dual-transport fallback: %v")
	defer cli.Close()
	tbFailIf(t, !st.WSOnly || st.TargetID != "page-1" || cli.SessionID() == "", "expected WS fallback session, got st=%+v sid=%q", st, cli.SessionID())
}

func TestAutoConnectDiscoversWSOnlyEndpointViaEnv(t *testing.T) {
	stateDir := t.TempDir()
	mock := startMockWSOnlyCDPServer(t, false)

	origDiscoverEndpoint := discoverRunningCDPEndpointFn
	t.Cleanup(func() { discoverRunningCDPEndpointFn = origDiscoverEndpoint })
	discoverRunningCDPEndpointFn = func(_ context.Context) (*DiscoveredCDP, error) {
		return &DiscoveredCDP{
			BrowserWSURL: mock.browserWSURL(),
			Port:         parseHTTPBasePort(mock.srv.URL),
			Source:       "devtools-active-port",
			Browser:      "Chrome/144.0.7559.1",
			WSOnly:       true,
		}, nil
	}

	t.Setenv("PEBBLE_BROWSER_AUTO_CONNECT", "true")
	st, cli, err := EnsureSession(context.Background(), Options{
		Session:  "auto-ws-only",
		StateDir: stateDir,
	}, true)
	tbMustf(t, err, "EnsureSession auto-connect WS-only: %v")
	defer cli.Close()
	tbFailIf(t, st.Owned || !st.WSOnly || st.WSURL != mock.browserWSURL() || cli.SessionID() == "", "unexpected auto-connect WS-only state: %+v sid=%q", st, cli.SessionID())
}
