package channel

import (
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func waitForCondition(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	if cond() {
		return
	}
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case <-ticker.C:
			if cond() {
				return
			}
		case <-timer.C:
			if cond() {
				return
			}
			t.Fatalf("timed out waiting for %s", desc)
		}
	}
}

func proxyForwardToTarget(targetBase string, r *http.Request) (*http.Response, []byte, error) {
	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, nil, err
	}
	upReq, err := http.NewRequestWithContext(context.Background(), r.Method, targetBase+r.URL.RequestURI(), bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, nil, err
	}
	for k, vals := range r.Header {
		if http.CanonicalHeaderKey(k) == "Accept-Encoding" {
			continue
		}
		for _, v := range vals {
			upReq.Header.Add(k, v)
		}
	}
	resp, err := http.DefaultClient.Do(upReq)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	return resp, raw, err
}

func setupWarmProxyNodes(t *testing.T, proxyURL string, peerHostID string) (*hub.Hub, *HTTPServer, *httptest.Server, *recordingWarmHarness) {
	t.Helper()
	hLocal := &recordingWarmHarness{kind: "agy", host: "host-local"}
	rawLocal := fmt.Sprintf(`{
  "primaryBotId": "pebble",
  "bots": [
    {"id": "pebble", "name": "Pebble", "workspace": "./workspaces/pebble", "harness": "agy", "model": "gemini-4-neon-medium"}
  ],
  "sync": {
    "autoSync": true,
    "peers": [
      {"id": %q, "label": "Peer", "url": %q, "token": "sync-tok", "priority": 10}
    ]
  }
}`, peerHostID, proxyURL)
	hubLocal, srvLocal, tsLocal := setupLiveSyncNode(t, "host-local", rawLocal, hLocal)
	srvLocal.warmAsyncTimeoutOverride = 250 * time.Millisecond
	srvLocal.warmConfirmTimeoutOverride = 3 * time.Second
	srvLocal.warmConfirmBackoffOverride = 30 * time.Millisecond
	srvLocal.warmControlTimeoutOverride = 250 * time.Millisecond

	_, err := hubLocal.Store().ImportSessions([]state.SyncSessionRow{{
		ID:           "ses_warm_idem_" + peerHostID,
		BotID:        "pebble",
		Status:       "active",
		Harness:      "agy",
		OwnerHost:    peerHostID,
		TurnCount:    1,
		CreatedAt:    time.Now().UTC().Add(-2 * time.Minute).Format(state.FixedWidthUTCFormat),
		LastActiveAt: time.Now().UTC().Add(-5 * time.Second).Format(state.FixedWidthUTCFormat),
	}})
	if err != nil {
		t.Fatal(err)
	}
	return hubLocal, srvLocal, tsLocal, hLocal
}

func countBotUserMessagesByClientID(t *testing.T, h *hub.Hub, botID, clientMsgID string) (int, string) {
	t.Helper()
	msgs, err := h.Store().ListMessages(botID, 100)
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	count := 0
	lastID := ""
	for _, m := range msgs {
		if m.Role == "user" && m.ClientMsgID == clientMsgID {
			count++
			lastID = m.ID
		}
	}
	return count, lastID
}

func TestWarmRouteTimeoutPostPersistConfirmsIdempotentlySingleTurn(t *testing.T) {
	t.Parallel()

	hPeer := &recordingWarmHarness{kind: "agy", host: "host-peer"}
	rawPeer := `{
  "primaryBotId": "pebble",
  "bots": [
    {"id": "pebble", "name": "Pebble", "workspace": "./workspaces/pebble", "harness": "agy", "model": "gemini-4-neon-medium"}
  ],
  "sync": {"autoSync": true}
}`
	hubPeer, _, tsPeer := setupLiveSyncNode(t, "host-peer", rawPeer, hPeer)

	var (
		hits        atomic.Int32
		mu          sync.Mutex
		remoteAddrs []string
		idemHeaders []string
		releaseHang = make(chan struct{})
	)
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(releaseHang) }) }

	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/bots/pebble/message" {
			resp, raw, err := proxyForwardToTarget(tsPeer.URL, r)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadGateway)
				return
			}
			if ct := resp.Header.Get("Content-Type"); ct != "" {
				w.Header().Set("Content-Type", ct)
			}
			w.WriteHeader(resp.StatusCode)
			_, _ = w.Write(raw)
			return
		}
		n := hits.Add(1)
		mu.Lock()
		remoteAddrs = append(remoteAddrs, r.RemoteAddr)
		idemHeaders = append(idemHeaders, r.Header.Get(HeaderIdempotencyKey))
		mu.Unlock()

		resp, raw, err := proxyForwardToTarget(tsPeer.URL, r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		if n == 1 {
			// Real peer persisted the message and returned 202, now hang response
			// past warmAsyncTimeoutOverride (simulating hung mesh QUIC stream).
			select {
			case <-r.Context().Done():
			case <-releaseHang:
			}
			return
		}
		if ct := resp.Header.Get("Content-Type"); ct != "" {
			w.Header().Set("Content-Type", ct)
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(raw)
	}))
	defer func() {
		unblock()
		proxy.Close()
	}()

	_, _, tsLocal, hLocal := setupWarmProxyNodes(t, proxy.URL, hubPeer.HostID())

	const cid = "cmsg_timeout_post_persist_1"
	payload, _ := json.Marshal(map[string]any{
		"message":     "hello across flaky mesh",
		"source":      "mobile",
		"async":       true,
		"clientMsgId": cid,
	})
	req, err := http.NewRequest(http.MethodPost, tsLocal.URL+"/api/bots/pebble/message", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer sync-tok")
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST /message failed: %v", err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)

	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202 Accepted after same-peer timeout confirm, got status=%d body=%v", resp.StatusCode, out)
	}
	if resp.Header.Get(headerWarmRoutedHost) != hubPeer.HostID() {
		t.Fatalf("expected routed host %q, got %q", hubPeer.HostID(), resp.Header.Get(headerWarmRoutedHost))
	}
	if out["accepted"] != true || out["deduplicated"] != true || out["clientMsgId"] != cid {
		t.Fatalf("expected deduplicated 202 receipt for %s, got %v", cid, out)
	}
	if hits.Load() != 2 {
		t.Fatalf("expected 2 peer attempts (1 timed out + 1 confirm), got %d", hits.Load())
	}

	mu.Lock()
	addrs := append([]string(nil), remoteAddrs...)
	idems := append([]string(nil), idemHeaders...)
	mu.Unlock()
	if len(addrs) != 2 || addrs[0] == addrs[1] {
		t.Fatalf("expected evicted stale peer pool entry to dial a fresh connection on retry, addrs=%v", addrs)
	}
	if len(idems) != 2 || idems[0] != cid || idems[1] != cid {
		t.Fatalf("expected Idempotency-Key=%q on both attempts, got %v", cid, idems)
	}

	waitForCondition(t, 3*time.Second, "peer harness turn completion", func() bool {
		calls, _ := hPeer.snapshotCalls()
		return len(calls) >= 1
	})
	// Verify strictly 1 persisted user message and strictly 1 turn on peer, 0 on local.
	msgCount, persistedUID := countBotUserMessagesByClientID(t, hubPeer, "pebble", cid)
	if msgCount != 1 {
		t.Fatalf("expected exactly 1 persisted user message for %s, got %d", cid, msgCount)
	}
	if out["messageId"] != persistedUID {
		t.Fatalf("expected returned messageId %q to match persisted %q", out["messageId"], persistedUID)
	}
	if callsPeer, _ := hPeer.snapshotCalls(); len(callsPeer) != 1 {
		t.Fatalf("expected exactly 1 turn on peer, got %d", len(callsPeer))
	}
	if callsLocal, _ := hLocal.snapshotCalls(); len(callsLocal) != 0 {
		t.Fatalf("expected 0 local fallback turns, got %d", len(callsLocal))
	}
}

func TestWarmRouteStreamDropAndReconnectConfirmsIdempotentlySingleTurn(t *testing.T) {
	t.Parallel()

	hPeer := &recordingWarmHarness{kind: "agy", host: "host-peer"}
	rawPeer := `{
  "primaryBotId": "pebble",
  "bots": [
    {"id": "pebble", "name": "Pebble", "workspace": "./workspaces/pebble", "harness": "agy", "model": "gemini-4-neon-medium"}
  ],
  "sync": {"autoSync": true}
}`
	hubPeer, _, tsPeer := setupLiveSyncNode(t, "host-peer", rawPeer, hPeer)

	var hits atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/bots/pebble/message" {
			resp, raw, err := proxyForwardToTarget(tsPeer.URL, r)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadGateway)
				return
			}
			if ct := resp.Header.Get("Content-Type"); ct != "" {
				w.Header().Set("Content-Type", ct)
			}
			w.WriteHeader(resp.StatusCode)
			_, _ = w.Write(raw)
			return
		}
		n := hits.Add(1)
		switch n {
		case 1:
			// Deliver to real peer (persists + starts turn), then drop stream mid-flight.
			_, _, err := proxyForwardToTarget(tsPeer.URL, r)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadGateway)
				return
			}
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, herr := hj.Hijack(); herr == nil {
					_ = conn.Close()
					return
				}
			}
			return
		case 2:
			// First confirm retry fails mid-reconnect.
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, herr := hj.Hijack(); herr == nil {
					_ = conn.Close()
					return
				}
			}
			return
		default:
			// Second confirm retry succeeds after backoff.
			resp, raw, err := proxyForwardToTarget(tsPeer.URL, r)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadGateway)
				return
			}
			if ct := resp.Header.Get("Content-Type"); ct != "" {
				w.Header().Set("Content-Type", ct)
			}
			w.WriteHeader(resp.StatusCode)
			_, _ = w.Write(raw)
		}
	}))
	defer proxy.Close()

	_, _, tsLocal, hLocal := setupWarmProxyNodes(t, proxy.URL, hubPeer.HostID())

	const cid = "cmsg_drop_reconnect_1"
	payload, _ := json.Marshal(map[string]any{
		"message":     "hello across reconnect flap",
		"source":      "mobile",
		"async":       true,
		"clientMsgId": cid,
	})
	req, err := http.NewRequest(http.MethodPost, tsLocal.URL+"/api/bots/pebble/message", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer sync-tok")
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST /message failed: %v", err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)

	if resp.StatusCode != http.StatusAccepted || out["deduplicated"] != true || out["clientMsgId"] != cid {
		t.Fatalf("expected 202 deduplicated receipt after reconnect confirm, got status=%d body=%v", resp.StatusCode, out)
	}
	if hits.Load() != 3 {
		t.Fatalf("expected 3 attempts (initial drop + confirm1 drop + confirm2 ok), got %d", hits.Load())
	}

	waitForCondition(t, 3*time.Second, "peer turn completion", func() bool {
		calls, _ := hPeer.snapshotCalls()
		return len(calls) >= 1
	})
	msgCount, persistedUID := countBotUserMessagesByClientID(t, hubPeer, "pebble", cid)
	if msgCount != 1 || out["messageId"] != persistedUID {
		t.Fatalf("expected 1 persisted user message matching %q, got count=%d id=%q", out["messageId"], msgCount, persistedUID)
	}
	if callsPeer, _ := hPeer.snapshotCalls(); len(callsPeer) != 1 {
		t.Fatalf("expected 1 peer turn, got %d", len(callsPeer))
	}
	if callsLocal, _ := hLocal.snapshotCalls(); len(callsLocal) != 0 {
		t.Fatalf("expected 0 local turns, got %d", len(callsLocal))
	}
}

func TestWarmRoutePostTransmit5xxConfirmsIdempotentlySingleTurn(t *testing.T) {
	t.Parallel()

	hPeer := &recordingWarmHarness{kind: "agy", host: "host-peer"}
	rawPeer := `{
  "primaryBotId": "pebble",
  "bots": [
    {"id": "pebble", "name": "Pebble", "workspace": "./workspaces/pebble", "harness": "agy", "model": "gemini-4-neon-medium"}
  ],
  "sync": {"autoSync": true}
}`
	hubPeer, _, tsPeer := setupLiveSyncNode(t, "host-peer", rawPeer, hPeer)

	var hits atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/bots/pebble/message" {
			resp, raw, err := proxyForwardToTarget(tsPeer.URL, r)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadGateway)
				return
			}
			if ct := resp.Header.Get("Content-Type"); ct != "" {
				w.Header().Set("Content-Type", ct)
			}
			w.WriteHeader(resp.StatusCode)
			_, _ = w.Write(raw)
			return
		}
		n := hits.Add(1)
		resp, raw, err := proxyForwardToTarget(tsPeer.URL, r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		if n == 1 {
			// Peer persisted, but intermediary/peer emitted transient 502.
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"error":"transient upstream 502"}`))
			return
		}
		if ct := resp.Header.Get("Content-Type"); ct != "" {
			w.Header().Set("Content-Type", ct)
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(raw)
	}))
	defer proxy.Close()

	_, _, tsLocal, hLocal := setupWarmProxyNodes(t, proxy.URL, hubPeer.HostID())

	const cid = "cmsg_502_post_persist_1"
	payload, _ := json.Marshal(map[string]any{
		"message":     "hello after transient 502",
		"source":      "mobile",
		"async":       true,
		"clientMsgId": cid,
	})
	req, err := http.NewRequest(http.MethodPost, tsLocal.URL+"/api/bots/pebble/message", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer sync-tok")
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST /message failed: %v", err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)

	if resp.StatusCode != http.StatusAccepted || out["deduplicated"] != true {
		t.Fatalf("expected 202 deduplicated receipt after transient 502 confirm, got status=%d body=%v", resp.StatusCode, out)
	}
	waitForCondition(t, 3*time.Second, "peer turn completion", func() bool {
		calls, _ := hPeer.snapshotCalls()
		return len(calls) >= 1
	})
	if msgCount, _ := countBotUserMessagesByClientID(t, hubPeer, "pebble", cid); msgCount != 1 {
		t.Fatalf("expected 1 persisted user message, got %d", msgCount)
	}
	if callsPeer, _ := hPeer.snapshotCalls(); len(callsPeer) != 1 {
		t.Fatalf("expected 1 peer turn, got %d", len(callsPeer))
	}
	if callsLocal, _ := hLocal.snapshotCalls(); len(callsLocal) != 0 {
		t.Fatalf("expected 0 local turns, got %d", len(callsLocal))
	}
}

func TestWarmRouteConcurrentTimeoutAndRetrySingleMessageSingleTurn(t *testing.T) {
	t.Parallel()

	hPeer := &recordingWarmHarness{kind: "agy", host: "host-peer"}
	rawPeer := `{
  "primaryBotId": "pebble",
  "bots": [
    {"id": "pebble", "name": "Pebble", "workspace": "./workspaces/pebble", "harness": "agy", "model": "gemini-4-neon-medium"}
  ],
  "sync": {"autoSync": true}
}`
	hubPeer, _, tsPeer := setupLiveSyncNode(t, "host-peer", rawPeer, hPeer)

	var (
		hits        atomic.Int32
		releaseHang = make(chan struct{})
		releaseOnce sync.Once
	)
	unblock := func() { releaseOnce.Do(func() { close(releaseHang) }) }

	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/bots/pebble/message" {
			resp, raw, err := proxyForwardToTarget(tsPeer.URL, r)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadGateway)
				return
			}
			if ct := resp.Header.Get("Content-Type"); ct != "" {
				w.Header().Set("Content-Type", ct)
			}
			w.WriteHeader(resp.StatusCode)
			_, _ = w.Write(raw)
			return
		}
		n := hits.Add(1)
		resp, raw, err := proxyForwardToTarget(tsPeer.URL, r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		if n == 1 {
			select {
			case <-r.Context().Done():
			case <-releaseHang:
			}
			return
		}
		if ct := resp.Header.Get("Content-Type"); ct != "" {
			w.Header().Set("Content-Type", ct)
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(raw)
	}))
	defer func() {
		unblock()
		proxy.Close()
	}()

	_, _, tsLocal, hLocal := setupWarmProxyNodes(t, proxy.URL, hubPeer.HostID())

	const cid = "cmsg_concurrent_timeout_1"
	type callRes struct {
		status int
		body   map[string]any
		err    error
	}
	results := make([]callRes, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			payload, _ := json.Marshal(map[string]any{
				"message":     "concurrent message with same clientMsgId",
				"source":      "mobile",
				"async":       true,
				"clientMsgId": cid,
			})
			req, err := http.NewRequest(http.MethodPost, tsLocal.URL+"/api/bots/pebble/message", bytes.NewReader(payload))
			if err != nil {
				results[idx] = callRes{err: err}
				return
			}
			req.Header.Set("Authorization", "Bearer sync-tok")
			req.Header.Set("Content-Type", "application/json")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				results[idx] = callRes{err: err}
				return
			}
			defer resp.Body.Close()
			var out map[string]any
			_ = json.NewDecoder(resp.Body).Decode(&out)
			results[idx] = callRes{status: resp.StatusCode, body: out}
		}(i)
	}
	wg.Wait()

	for i, res := range results {
		if res.err != nil {
			t.Fatalf("caller %d failed: %v", i, res.err)
		}
		if res.status != http.StatusAccepted {
			t.Fatalf("caller %d expected 202, got status=%d body=%v", i, res.status, res.body)
		}
	}
	if results[0].body["messageId"] == "" || results[0].body["messageId"] != results[1].body["messageId"] {
		t.Fatalf("expected both concurrent callers to receive same messageId, got %v vs %v", results[0].body["messageId"], results[1].body["messageId"])
	}

	waitForCondition(t, 3*time.Second, "peer turn completion", func() bool {
		calls, _ := hPeer.snapshotCalls()
		return len(calls) >= 1
	})
	if msgCount, _ := countBotUserMessagesByClientID(t, hubPeer, "pebble", cid); msgCount != 1 {
		t.Fatalf("expected strictly 1 persisted user message, got %d", msgCount)
	}
	if callsPeer, _ := hPeer.snapshotCalls(); len(callsPeer) != 1 {
		t.Fatalf("expected strictly 1 turn on peer, got %d", len(callsPeer))
	}
	if callsLocal, _ := hLocal.snapshotCalls(); len(callsLocal) != 0 {
		t.Fatalf("expected 0 local turns, got %d", len(callsLocal))
	}
}

func TestWarmRoutePostTransmitNonIdempotentBlocksRetryAndFallback(t *testing.T) {
	t.Parallel()

	var (
		hits        atomic.Int32
		releaseHang = make(chan struct{})
		releaseOnce sync.Once
	)
	unblock := func() { releaseOnce.Do(func() { close(releaseHang) }) }

	peerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/bots/pebble/message" {
			http.NotFound(w, r)
			return
		}
		hits.Add(1)
		select {
		case <-r.Context().Done():
		case <-releaseHang:
		}
	}))
	defer func() {
		unblock()
		peerSrv.Close()
	}()

	_, _, tsLocal, hLocal := setupWarmProxyNodes(t, peerSrv.URL, "host-peer")

	// Async message WITHOUT clientMsgId MUST NOT retry after post-transmit timeout.
	payload, _ := json.Marshal(map[string]any{
		"message": "non-idempotent message",
		"source":  "mobile",
		"async":   true,
	})
	req, err := http.NewRequest(http.MethodPost, tsLocal.URL+"/api/bots/pebble/message", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer sync-tok")
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST /message failed: %v", err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)

	if resp.StatusCode != http.StatusGatewayTimeout || out["code"] != errCodeWarmRouteAmbiguous {
		t.Fatalf("expected 504 %s for non-idempotent timeout, got status=%d body=%v", errCodeWarmRouteAmbiguous, resp.StatusCode, out)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected strictly 1 peer hit for non-idempotent request (no duplicate retry), got %d", hits.Load())
	}
	if callsLocal, _ := hLocal.snapshotCalls(); len(callsLocal) != 0 {
		t.Fatalf("expected 0 local turns for non-idempotent timeout, got %d", len(callsLocal))
	}
}

func TestWarmRouteCardAndRemoteTaskIdempotentConfirmAndGuard(t *testing.T) {
	t.Parallel()

	t.Run("card respond and next-step confirm after timeout", func(t *testing.T) {
		var (
			cardHits    atomic.Int32
			nsHits      atomic.Int32
			releaseHang = make(chan struct{})
			releaseOnce sync.Once
		)
		unblock := func() { releaseOnce.Do(func() { close(releaseHang) }) }

		peerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/cards/msg_card_timeout/respond":
				if cardHits.Add(1) == 1 {
					select {
					case <-r.Context().Done():
					case <-releaseHang:
					}
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"error":"interactive card is already resolved"}`))
			case "/api/messages/msg_ns_timeout/next-step":
				if nsHits.Add(1) == 1 {
					select {
					case <-r.Context().Done():
					case <-releaseHang:
					}
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"wokeBot":true}`))
			default:
				http.NotFound(w, r)
			}
		}))
		defer func() {
			unblock()
			peerSrv.Close()
		}()

		hubLocal, _, tsLocal, _ := setupWarmProxyNodes(t, peerSrv.URL, "host-peer")
		nowStr := time.Now().UTC().Format(state.FixedWidthUTCFormat)
		_, err := hubLocal.Store().AppendMessage(state.ChatMessage{
			ID: "msg_card_timeout", BotID: "pebble", SessionID: "ses_warm_idem_host-peer", Turn: 1,
			Role: "card", From: "bot:pebble", Text: "confirm", OriginHost: "host-peer", CreatedAt: nowStr,
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = hubLocal.Store().AppendMessage(state.ChatMessage{
			ID: "msg_ns_timeout", BotID: "pebble", SessionID: "ses_warm_idem_host-peer", Turn: 1,
			Role: "assistant", From: "bot:pebble", Text: "next", OriginHost: "host-peer", CreatedAt: nowStr,
		})
		if err != nil {
			t.Fatal(err)
		}

		// Card respond: attempt 1 times out after peer resolved -> attempt 2 gets definitive 409 (not 504 warm_route_ambiguous).
		cardReq, _ := http.NewRequest(http.MethodPost, tsLocal.URL+"/api/cards/msg_card_timeout/respond", bytes.NewReader([]byte(`{"actionId":"confirm"}`)))
		cardReq.Header.Set("Authorization", "Bearer sync-tok")
		cardReq.Header.Set("Content-Type", "application/json")
		cardResp, err := http.DefaultClient.Do(cardReq)
		if err != nil {
			t.Fatal(err)
		}
		_ = cardResp.Body.Close()
		if cardResp.StatusCode != http.StatusConflict || cardHits.Load() != 2 {
			t.Fatalf("expected card respond confirm 409 with 2 hits, got status=%d hits=%d", cardResp.StatusCode, cardHits.Load())
		}

		// Next-step: attempt 1 times out -> attempt 2 confirms and returns 200.
		nsReq, _ := http.NewRequest(http.MethodPost, tsLocal.URL+"/api/messages/msg_ns_timeout/next-step", bytes.NewReader([]byte(`{"optionId":"opt1","source":"mobile"}`)))
		nsReq.Header.Set("Authorization", "Bearer sync-tok")
		nsReq.Header.Set("Content-Type", "application/json")
		nsResp, err := http.DefaultClient.Do(nsReq)
		if err != nil {
			t.Fatal(err)
		}
		_ = nsResp.Body.Close()
		if nsResp.StatusCode != http.StatusOK || nsHits.Load() != 2 {
			t.Fatalf("expected next-step confirm 200 with 2 hits, got status=%d hits=%d", nsResp.StatusCode, nsHits.Load())
		}
	})

	t.Run("remote task send with clientMsgId confirms idempotently while non-idempotent blocks retry", func(t *testing.T) {
		hPeer := &recordingWarmHarness{
			kind:    "agy",
			host:    "host-peer",
			block:   make(chan struct{}),
			started: make(chan struct{}, 2),
		}
		rawPeer := `{
  "primaryBotId": "pebble",
  "bots": [
    {"id": "pebble", "name": "Pebble", "workspace": "./workspaces/pebble", "harness": "agy", "model": "gemini-4-neon-medium"}
  ],
  "sync": {"autoSync": true}
}`
		hubPeer, _, tsPeer := setupLiveSyncNode(t, "host-peer", rawPeer, hPeer)
		defer func() {
			select {
			case <-hPeer.block:
			default:
				close(hPeer.block)
			}
		}()

		task, err := hubPeer.SpawnTask(context.Background(), hub.TaskSpawnRequest{
			BotID:  "pebble",
			Title:  "remote worker task",
			Prompt: "initial task prompt",
		})
		if err != nil {
			t.Fatalf("SpawnTask: %v", err)
		}
		select {
		case <-hPeer.started:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for peer task to start")
		}

		var (
			idemHits      atomic.Int32
			nonIdemHits   atomic.Int32
			redispatchHit atomic.Int32
			releaseHang   = make(chan struct{})
			releaseOnce   sync.Once
		)
		unblock := func() { releaseOnce.Do(func() { close(releaseHang) }) }

		proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/tasks/"+task.ID+"/redispatch" {
				redispatchHit.Add(1)
				select {
				case <-r.Context().Done():
				case <-releaseHang:
				}
				return
			}
			if r.URL.Path == "/api/tasks/"+task.ID+"/send" {
				if r.Header.Get(HeaderIdempotencyKey) != "" {
					n := idemHits.Add(1)
					resp, raw, perr := proxyForwardToTarget(tsPeer.URL, r)
					if perr != nil {
						http.Error(w, perr.Error(), http.StatusBadGateway)
						return
					}
					if n == 1 {
						select {
						case <-r.Context().Done():
						case <-releaseHang:
						}
						return
					}
					if ct := resp.Header.Get("Content-Type"); ct != "" {
						w.Header().Set("Content-Type", ct)
					}
					w.WriteHeader(resp.StatusCode)
					_, _ = w.Write(raw)
					return
				}
				nonIdemHits.Add(1)
				select {
				case <-r.Context().Done():
				case <-releaseHang:
				}
				return
			}
			http.NotFound(w, r)
		}))
		defer func() {
			unblock()
			proxy.Close()
		}()

		hubLocal, _, tsLocal, _ := setupWarmProxyNodes(t, proxy.URL, hubPeer.HostID())
		hubLocal.ReconcileRemoteLiveHost(hubPeer.HostID(), nil, []state.BotTask{{
			ID:     task.ID,
			BotID:  "pebble",
			Kind:   state.TaskKindWorker,
			Status: state.TaskStatusRunning,
		}})

		// 1. Task send with Idempotency-Key header fallback (no JSON clientMsgId):
		// attempt 1 persists on peer then times out -> attempt 2 confirms with deduplicated=true.
		const taskCID = "cmsg_task_idem_1"
		sendReq, _ := http.NewRequest(http.MethodPost, tsLocal.URL+"/api/tasks/"+task.ID+"/send", bytes.NewReader([]byte(`{"message":"follow up once"}`)))
		sendReq.Header.Set("Authorization", "Bearer sync-tok")
		sendReq.Header.Set("Content-Type", "application/json")
		sendReq.Header.Set(HeaderIdempotencyKey, taskCID)
		sendResp, err := http.DefaultClient.Do(sendReq)
		if err != nil {
			t.Fatalf("POST /tasks/send failed: %v", err)
		}
		var sendOut map[string]any
		_ = json.NewDecoder(sendResp.Body).Decode(&sendOut)
		_ = sendResp.Body.Close()

		if sendResp.StatusCode != http.StatusOK || sendOut["deduplicated"] != true || sendOut["clientMsgId"] != taskCID {
			t.Fatalf("expected 200 deduplicated task send receipt, got status=%d body=%v", sendResp.StatusCode, sendOut)
		}
		if idemHits.Load() != 2 {
			t.Fatalf("expected 2 peer hits for idempotent task send, got %d", idemHits.Load())
		}
		// Verify peer queued only 1 pending delivery for taskCID.
		pending, err := hubPeer.Store().ListPendingDeliveries(state.DeliveryTargetTask, task.ID, 20)
		if err != nil {
			t.Fatalf("ListPendingDeliveries: %v", err)
		}
		if len(pending) != 1 {
			t.Fatalf("expected strictly 1 queued task delivery on peer, got %d", len(pending))
		}

		// 2. Task send WITHOUT clientMsgId / Idempotency-Key: MUST NOT retry after timeout.
		noKeyReq, _ := http.NewRequest(http.MethodPost, tsLocal.URL+"/api/tasks/"+task.ID+"/send", bytes.NewReader([]byte(`{"message":"no key"}`)))
		noKeyReq.Header.Set("Authorization", "Bearer sync-tok")
		noKeyReq.Header.Set("Content-Type", "application/json")
		noKeyResp, err := http.DefaultClient.Do(noKeyReq)
		if err != nil {
			t.Fatalf("POST /tasks/send (no key) failed: %v", err)
		}
		_ = noKeyResp.Body.Close()
		if noKeyResp.StatusCode != http.StatusBadGateway || nonIdemHits.Load() != 1 {
			t.Fatalf("expected 502 with strictly 1 hit for non-idempotent task send, got status=%d hits=%d", noKeyResp.StatusCode, nonIdemHits.Load())
		}

		// 3. Non-idempotent POST /redispatch: MUST NOT retry after timeout.
		redispReq, _ := http.NewRequest(http.MethodPost, tsLocal.URL+"/api/tasks/"+task.ID+"/redispatch", nil)
		redispReq.Header.Set("Authorization", "Bearer sync-tok")
		redispResp, err := http.DefaultClient.Do(redispReq)
		if err != nil {
			t.Fatalf("POST /tasks/redispatch failed: %v", err)
		}
		_ = redispResp.Body.Close()
		if redispResp.StatusCode != http.StatusBadGateway || redispatchHit.Load() != 1 {
			t.Fatalf("expected 502 with strictly 1 hit for non-idempotent redispatch, got status=%d hits=%d", redispResp.StatusCode, redispatchHit.Load())
		}
	})
}
