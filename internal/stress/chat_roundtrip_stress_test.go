package stress

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newChatStressFixture(tb testing.TB, apiToken, botID string, chunks int, tools []string) (*hub.Hub, *state.Store, *isolatedServer, *stressMockHarness) {
	tb.Helper()
	tmp := tb.TempDir()
	sharedDir := filepath.Join(tmp, "workspaces", "_shared")
	if err := os.MkdirAll(sharedDir, 0o755); err != nil {
		tb.Fatal(err)
	}
	wsDir := filepath.Join(tmp, "workspaces", botID)
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		tb.Fatal(err)
	}
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		tb.Fatal(err)
	}
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "state", "messages"))
	if err != nil {
		_ = store.Close()
		tb.Fatal(err)
	}
	mockH := &stressMockHarness{
		kind:      "stress-mock",
		baseDelay: 0,
		chunks:    chunks,
		tools:     tools,
	}
	reg := harness.NewRegistry()
	reg.Register(mockH)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   sharedDir,
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		MessagesDir: filepath.Join(tmp, "state", "messages"),
		HTTP:        config.HTTPConfig{Host: "127.0.0.1", APIToken: apiToken},
		Bots: []config.BotConfig{
			{ID: botID, Name: "Chat Stress Bot", Workspace: wsDir, Harness: "stress-mock"},
		},
	}
	h := hub.New(cfg, store, msgStore, reg)
	iso := startIsolatedHTTPServer(tb, h, config.HTTPConfig{Host: "127.0.0.1", APIToken: apiToken})
	return h, store, iso, mockH
}

func parseSSESeq(idLine string) uint64 {
	raw := strings.TrimSpace(strings.TrimPrefix(idLine, "id: "))
	if idx := strings.IndexByte(raw, ':'); idx >= 0 {
		raw = raw[idx+1:]
	}
	seq, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return 0
	}
	return seq
}

func TestChatMultiTurnSSEFanoutAndReconnectStress(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping stress test in -short mode")
	}
	const (
		apiToken     = "stress-chat-roundtrip-token"
		botID        = "chat-stress-bot"
		stableSubs   = 8
		churnSubs    = 8
		totalTurns   = 20
		chunksPerRun = 16
	)
	baseGoroutines := goroutineBaseline()
	memBefore := readMemSnap()

	h, store, iso, mockH := newChatStressFixture(t, apiToken, botID, chunksPerRun, []string{"read_file", "grep_search"})
	mockH.baseDelay = 4 * time.Millisecond
	mockH.jitter = 2 * time.Millisecond
	sseClient, sseTr := newIsolatedHTTPClient(0, stableSubs+churnSubs+16)
	restClient, restTr := newIsolatedHTTPClient(10*time.Second, 16)
	var closedOnce sync.Once
	shutdownAll := func() {
		closedOnce.Do(func() {
			sseTr.CloseIdleConnections()
			restTr.CloseIdleConnections()
			_, _ = iso.Shutdown(5 * time.Second)
			h.Close()
		})
	}
	defer shutdownAll()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var readyWG sync.WaitGroup
	var workersWG sync.WaitGroup
	var stableFrames, stableSeqViolations, stableDialErrs atomic.Int64
	var churnConnects, churnFrames, churnSeqViolations, churnDeltaOK atomic.Int64
	var lastKnownSeq atomic.Uint64

	// 8 stable SSE subscribers checking monotonic event_seq.
	for range stableSubs {
		readyWG.Add(1)
		workersWG.Add(1)
		go func() {
			defer workersWG.Done()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, iso.BaseURL+"/api/events", nil)
			if err != nil {
				readyWG.Done()
				stableDialErrs.Add(1)
				return
			}
			req.Header.Set("Authorization", "Bearer "+apiToken)
			resp, err := sseClient.Do(req)
			if err != nil || resp.StatusCode != http.StatusOK {
				if resp != nil {
					_ = resp.Body.Close()
				}
				readyWG.Done()
				stableDialErrs.Add(1)
				return
			}
			defer resp.Body.Close()
			sc := bufio.NewScanner(resp.Body)
			sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
			signaled := false
			var prevSeq uint64
			for sc.Scan() {
				line := sc.Text()
				if !signaled && strings.HasPrefix(line, "event: ready") {
					signaled = true
					readyWG.Done()
				}
				if strings.HasPrefix(line, "id: ") {
					seq := parseSSESeq(line)
					if seq > 0 {
						if prevSeq > 0 && seq < prevSeq {
							stableSeqViolations.Add(1)
						}
						prevSeq = seq
						for {
							cur := lastKnownSeq.Load()
							if seq <= cur || lastKnownSeq.CompareAndSwap(cur, seq) {
								break
							}
						}
					}
				} else if strings.HasPrefix(line, "data:") {
					stableFrames.Add(1)
				}
			}
			if !signaled {
				readyWG.Done()
			}
		}()
	}

	readyDone := make(chan struct{})
	go func() {
		readyWG.Wait()
		close(readyDone)
	}()
	select {
	case <-readyDone:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for stable SSE subscribers")
	}

	// 8 churning SSE subscribers doing cold disconnect + reconnect + /messages delta sync.
	churnStop := make(chan struct{})
	var churnWG sync.WaitGroup
	for i := range churnSubs {
		churnWG.Add(1)
		go func(idx int) {
			defer churnWG.Done()
			var lastID string
			var prevSeq uint64
			var lastMsgID string
			var lastETag string
			for iter := 0; ; iter++ {
				select {
				case <-churnStop:
					return
				default:
				}
				cctx, ccancel := context.WithTimeout(ctx, 2*time.Second)
				evURL := iso.BaseURL + "/api/events"
				if lastID != "" && iter%2 == 0 {
					evURL += "?since=" + url.QueryEscape(lastID)
				}
				req, err := http.NewRequestWithContext(cctx, http.MethodGet, evURL, nil)
				if err != nil {
					ccancel()
					continue
				}
				req.Header.Set("Authorization", "Bearer "+apiToken)
				if lastID != "" && iter%2 == 1 {
					req.Header.Set("Last-Event-ID", lastID)
				}
				resp, err := sseClient.Do(req)
				if err == nil && resp.StatusCode == http.StatusOK {
					churnConnects.Add(1)
					sc := bufio.NewScanner(resp.Body)
					sc.Buffer(make([]byte, 0, 32*1024), 512*1024)
					seen := 0
					for sc.Scan() {
						line := sc.Text()
						if strings.HasPrefix(line, "id: ") {
							raw := strings.TrimSpace(strings.TrimPrefix(line, "id: "))
							seq := parseSSESeq(line)
							if seq > 0 && prevSeq > 0 && seq < prevSeq {
								// Allow a reset only on resync_required frame; track normal monotonicity.
								if raw != lastID {
									churnSeqViolations.Add(1)
								}
							}
							if seq > prevSeq {
								prevSeq = seq
							}
							lastID = raw
						} else if strings.HasPrefix(line, "data:") {
							churnFrames.Add(1)
							seen++
							if seen >= 4+(idx%4) {
								break
							}
						}
					}
					_ = resp.Body.Close()
				} else if resp != nil {
					_ = resp.Body.Close()
				}
				ccancel()

				// Cold reconnect delta sync against /api/bots/{id}/messages.
				mURL := iso.BaseURL + "/api/bots/" + botID + "/messages?limit=200"
				if lastMsgID != "" && lastETag != "" {
					mURL += "&afterId=" + url.QueryEscape(lastMsgID)
				}
				mReq, err := http.NewRequestWithContext(ctx, http.MethodGet, mURL, nil)
				if err != nil {
					continue
				}
				mReq.Header.Set("Authorization", "Bearer "+apiToken)
				if lastETag != "" {
					mReq.Header.Set("If-None-Match", lastETag)
				}
				mResp, err := restClient.Do(mReq)
				if err == nil {
					if mResp.StatusCode == http.StatusOK {
						body, _ := io.ReadAll(mResp.Body)
						if et := mResp.Header.Get("ETag"); et != "" {
							lastETag = et
						}
						var parsed struct {
							Delta    bool                `json:"delta"`
							Messages []state.ChatMessage `json:"messages"`
						}
						if json.Unmarshal(body, &parsed) == nil {
							if parsed.Delta {
								churnDeltaOK.Add(1)
							}
							if len(parsed.Messages) > 0 {
								lastMsgID = parsed.Messages[len(parsed.Messages)-1].ID
							}
						}
					} else if mResp.StatusCode == http.StatusNotModified {
						_, _ = io.Copy(io.Discard, mResp.Body)
						churnDeltaOK.Add(1)
					} else {
						_, _ = io.Copy(io.Discard, mResp.Body)
					}
					_ = mResp.Body.Close()
				}
			}
		}(i)
	}

	// Drive 20 rapid back-and-forth turns, including concurrent queued follow-ups every 5th turn.
	turnMarkers := make([]string, 0, totalTurns)
	sendLat := newLatencyRecorder(totalTurns)
	var sendErrs atomic.Int64
	var queueWG sync.WaitGroup
	for turn := 1; turn <= totalTurns; turn++ {
		marker := fmt.Sprintf("[STRESS-TURN-%02d]", turn)
		turnMarkers = append(turnMarkers, marker)
		t0 := time.Now()
		body, _ := json.Marshal(map[string]any{"message": marker + " rapid streaming turn"})
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, iso.BaseURL+"/api/bots/"+botID+"/message", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+apiToken)
		req.Header.Set("Content-Type", "application/json")
		resp, err := restClient.Do(req)
		if err != nil {
			sendErrs.Add(1)
			t.Errorf("turn %d POST failed: %v", turn, err)
			continue
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusAccepted {
			sendErrs.Add(1)
			t.Errorf("turn %d POST status=%d", turn, resp.StatusCode)
			continue
		}
		sendLat.Record(time.Since(t0))

		// Fire a concurrent queued follow-up on every 5th turn using async=true.
		if turn%5 == 0 {
			qMarker := fmt.Sprintf("[STRESS-QUEUED-%02d]", turn)
			turnMarkers = append(turnMarkers, qMarker)
			queueWG.Add(1)
			go func(qm string) {
				defer queueWG.Done()
				qb, _ := json.Marshal(map[string]any{"message": qm + " follow-up", "async": true})
				qreq, err := http.NewRequestWithContext(ctx, http.MethodPost, iso.BaseURL+"/api/bots/"+botID+"/message", bytes.NewReader(qb))
				if err != nil {
					sendErrs.Add(1)
					return
				}
				qreq.Header.Set("Authorization", "Bearer "+apiToken)
				qreq.Header.Set("Content-Type", "application/json")
				qresp, err := restClient.Do(qreq)
				if err != nil {
					sendErrs.Add(1)
					return
				}
				_, _ = io.Copy(io.Discard, qresp.Body)
				_ = qresp.Body.Close()
				if qresp.StatusCode != http.StatusOK && qresp.StatusCode != http.StatusAccepted {
					sendErrs.Add(1)
				}
			}(qMarker)
		}
	}
	queueWG.Wait()

	// Wait until all turns (20 sync + 4 async = 24) are persisted and bot is idle.
	wantMarkers := len(turnMarkers)
	deadline := time.Now().Add(15 * time.Second)
	var persisted []state.ChatMessage
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		msgs, err := store.ListMessages(botID, 500)
		if err == nil {
			persisted = msgs
			userCount := 0
			asstCount := 0
			for _, m := range msgs {
				if m.Role == "user" {
					userCount++
				} else if m.Role == "assistant" {
					asstCount++
				}
			}
			if userCount >= wantMarkers && asstCount >= wantMarkers {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %d turns to persist (got %d total messages)", wantMarkers, len(persisted))
		}
		<-ticker.C
	}

	close(churnStop)
	churnWG.Wait()
	cancel()
	workersWG.Wait()
	shutdownAll()

	// Verify zero lost or duplicated persisted messages.
	seenIDs := make(map[string]bool, len(persisted))
	dupCount := 0
	for _, m := range persisted {
		if seenIDs[m.ID] {
			dupCount++
		}
		seenIDs[m.ID] = true
	}
	if dupCount > 0 {
		t.Errorf("detected %d duplicate persisted message IDs", dupCount)
	}
	for _, marker := range turnMarkers {
		found := false
		for _, m := range persisted {
			if m.Role == "user" && strings.Contains(m.Text, marker) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("lost persisted user message with marker %s", marker)
		}
	}

	if stableDialErrs.Load() > 0 {
		t.Errorf("stable SSE dial errors=%d", stableDialErrs.Load())
	}
	if stableSeqViolations.Load() > 0 {
		t.Errorf("stable SSE event_seq violations=%d", stableSeqViolations.Load())
	}
	if churnSeqViolations.Load() > 0 {
		t.Errorf("churn SSE event_seq violations=%d", churnSeqViolations.Load())
	}
	if sendErrs.Load() > 0 {
		t.Errorf("send errors=%d", sendErrs.Load())
	}
	if stableFrames.Load() == 0 {
		t.Errorf("stable SSE subscribers received 0 frames")
	}

	memAfter := readMemSnap()
	finalGoroutines, delta := waitGoroutinesSettle(baseGoroutines, 12, 3*time.Second)
	t.Logf("[Chat Multi-Turn SSE Stress] turns=%d persisted=%d stableFrames=%d churnConnects=%d churnFrames=%d churnDeltaOK=%d lastSeq=%d",
		wantMarkers, len(persisted), stableFrames.Load(), churnConnects.Load(), churnFrames.Load(), churnDeltaOK.Load(), lastKnownSeq.Load())
	t.Logf("  POST /message: %s", sendLat.Summary())
	t.Logf("  Goroutines: base=%d final=%d delta=%+d | Heap: %s -> %s (totalAlloc +%s)",
		baseGoroutines, finalGoroutines, delta, formatMB(memBefore.HeapAlloc), formatMB(memAfter.HeapAlloc), formatMB(memAfter.TotalAlloc-memBefore.TotalAlloc))
	if delta > 16 {
		t.Errorf("goroutine leak suspected: base=%d final=%d delta=%+d", baseGoroutines, finalGoroutines, delta)
	}
}

func BenchmarkLiveTurnChunkIngestAndSnapshot(b *testing.B) {
	const (
		apiToken = "bench-live-turn-token"
		botID    = "bench-bot"
	)
	h, _, iso, mockH := newChatStressFixture(b, apiToken, botID, 32, []string{"read_file"})
	defer func() {
		_, _ = iso.Shutdown(5 * time.Second)
		h.Close()
	}()
	// Attach 1 SSE subscriber so live turn chunks go through SSE encoding as in production.
	subID, ch, _ := h.SubscribeSSEWithResume("")
	stopDrain := make(chan struct{})
	go func() {
		for {
			select {
			case <-stopDrain:
				return
			case _, ok := <-ch:
				if !ok {
					return
				}
			}
		}
	}()
	defer func() {
		close(stopDrain)
		h.Unsubscribe(subID)
	}()
	mockH.baseDelay = 0
	mockH.chunks = 32
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := h.Send(context.Background(), botID, "bench turn", hub.SendOptions{}); err != nil {
			b.Fatal(err)
		}
		if _, err := h.Status(botID); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSSEBroadcastTurnChunkFanout16(b *testing.B) {
	const (
		apiToken = "bench-sse-fanout-token"
		botID    = "bench-sse-bot"
		subs     = 16
	)
	h, _, iso, _ := newChatStressFixture(b, apiToken, botID, 1, nil)
	defer func() {
		_, _ = iso.Shutdown(5 * time.Second)
		h.Close()
	}()
	subIDs := make([]uint64, 0, subs)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range subs {
		id, ch, _ := h.SubscribeSSEWithResume("")
		subIDs = append(subIDs, id)
		wg.Add(1)
		go func(c <-chan hub.SSEFrame) {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				case _, ok := <-c:
					if !ok {
						return
					}
				}
			}
		}(ch)
	}
	payload := map[string]any{
		"botId":      botID,
		"turnId":     "sess-1:1:1700000000000",
		"sessionId":  "sess-1",
		"turn":       1,
		"chunk":      "streaming token chunk payload with realistic text length for SSE broadcast benchmark ",
		"startedAt":  int64(1700000000000),
		"segmentSeq": int64(1),
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h.BroadcastEvent("turn_chunk", botID, payload)
	}
	b.StopTimer()
	close(stop)
	for _, id := range subIDs {
		h.Unsubscribe(id)
	}
	wg.Wait()
}

func BenchmarkBotMessagesReconnectFetch(b *testing.B) {
	const (
		apiToken = "bench-messages-token"
		botID    = "bench-msg-bot"
	)
	h, store, iso, _ := newChatStressFixture(b, apiToken, botID, 1, nil)
	defer func() {
		_, _ = iso.Shutdown(5 * time.Second)
		h.Close()
	}()
	var lastID string
	for i := 1; i <= 120; i++ {
		m, err := store.AppendMessage(state.ChatMessage{
			BotID: botID,
			Role:  "assistant",
			Text:  fmt.Sprintf("persisted message #%03d with representative markdown body for reconnect fetch benchmark", i),
		})
		if err != nil {
			b.Fatal(err)
		}
		lastID = m.ID
	}
	client, tr := newIsolatedHTTPClient(5*time.Second, 8)
	defer tr.CloseIdleConnections()
	// Prime ETag.
	req, _ := http.NewRequest(http.MethodGet, iso.BaseURL+"/api/bots/"+botID+"/messages?limit=200", nil)
	req.Header.Set("Authorization", "Bearer "+apiToken)
	resp, err := client.Do(req)
	if err != nil {
		b.Fatal(err)
	}
	etag := resp.Header.Get("ETag")
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()

	// Append 1 new message so delta fetch returns 1 item.
	if _, err := store.AppendMessage(state.ChatMessage{BotID: botID, Role: "user", Text: "delta follow-up"}); err != nil {
		b.Fatal(err)
	}
	deltaURL := iso.BaseURL + "/api/bots/" + botID + "/messages?limit=200&afterId=" + url.QueryEscape(lastID)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r, _ := http.NewRequest(http.MethodGet, deltaURL, nil)
		r.Header.Set("Authorization", "Bearer "+apiToken)
		r.Header.Set("If-None-Match", etag)
		res, err := client.Do(r)
		if err != nil {
			b.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, res.Body)
		_ = res.Body.Close()
		if res.StatusCode != http.StatusOK {
			b.Fatalf("expected 200 delta, got %d", res.StatusCode)
		}
	}
}
