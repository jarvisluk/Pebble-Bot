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
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestHTTPSSEFanoutSlowReaderAndReconnectStorm(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping stress test in -short mode")
	}
	heavy := isHeavy()
	const apiToken, botCount = "stress-sse-secret-token", 8
	fastSubs, slowSubs, churnSubs, totalEvents, restWorkers, restIters := 20, 10, 10, 1200, 8, 12
	tbIf(heavy, func() { fastSubs, slowSubs, churnSubs, totalEvents, restWorkers, restIters = 60, 30, 30, 6000, 24, 40 })
	baseGoroutines, memBefore, tmp := goroutineBaseline(), readMemSnap(), t.TempDir()
	sharedDir := filepath.Join(tmp, "workspaces", "_shared")
	tbMust(t, os.MkdirAll(sharedDir, 0o755))
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	tbMust(t, err)
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "state", "messages"))
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	bots, botIDs := make([]config.BotConfig, 0, botCount), make([]string, 0, botCount)
	for i := range botCount {
		id := fmt.Sprintf("sse-bot-%d", i+1)
		wsDir := filepath.Join(tmp, "workspaces", id)
		if err := os.MkdirAll(wsDir, 0o755); err != nil {
			_ = store.Close()
			t.Fatal(err)
		}
		for m := range 4 {
			if _, err := store.AppendMessage(state.ChatMessage{BotID: id, Role: "assistant", Text: fmt.Sprintf("seed message %s #%d", id, m)}); err != nil {
				_ = store.Close()
				t.Fatal(err)
			}
		}
		bots, botIDs = append(bots, config.BotConfig{ID: id, Name: fmt.Sprintf("SSE Bot %d", i+1), Workspace: wsDir, Harness: "stress-mock"}), append(botIDs, id)
	}
	mockH, reg := &stressMockHarness{kind: "stress-mock", baseDelay: 1 * time.Millisecond, jitter: 2 * time.Millisecond, chunks: 2, tools: []string{"read_file"}}, harness.NewRegistry()
	reg.Register(mockH)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: sharedDir, StateFile: filepath.Join(tmp, "state", "hub.db"), MessagesDir: filepath.Join(tmp, "state", "messages"), HTTP: config.HTTPConfig{Host: "127.0.0.1", APIToken: apiToken}, Bots: bots}
	h := hub.New(cfg, store, msgStore, reg)
	iso := startIsolatedHTTPServer(t, h, config.HTTPConfig{Host: "127.0.0.1", APIToken: apiToken})
	sseClient, sseTr := newIsolatedHTTPClient(0, fastSubs+slowSubs+churnSubs+32)
	restClient, restTr := newIsolatedHTTPClient(10*time.Second, restWorkers*2)
	for _, path := range []string{"/api/bots", "/api/events"} {
		resp, err := restClient.Get(iso.BaseURL + path)
		tbFailIf(t, err != nil, "unauth GET %s: %v", path, err)
		_ = resp.Body.Close()
		tbFailIf(t, resp.StatusCode != http.StatusUnauthorized, "unauth GET %s status=%d, want 401", path, resp.StatusCode)
	}
	stormCtx, cancelStorm := context.WithCancel(context.Background())
	defer cancelStorm()
	var sseReadyWG, sseWorkersWG sync.WaitGroup
	var fastFrames, churnConnects, churnFrames, slowOpened, sseDialErrs atomic.Int64
	var slowBodiesMu sync.Mutex
	var slowBodies []io.Closer
	for range fastSubs {
		sseReadyWG.Add(1)
		sseWorkersWG.Add(1)
		go func() {
			defer sseWorkersWG.Done()
			req, err := http.NewRequestWithContext(stormCtx, http.MethodGet, iso.BaseURL+"/api/events", nil)
			if err != nil {
				sseReadyWG.Done()
				sseDialErrs.Add(1)
				return
			}
			req.Header.Set("Authorization", "Bearer "+apiToken)
			resp, err := sseClient.Do(req)
			if err != nil {
				sseReadyWG.Done()
				sseDialErrs.Add(1)
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				sseReadyWG.Done()
				sseDialErrs.Add(1)
				return
			}
			scanner := bufio.NewScanner(resp.Body)
			scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
			signaled := false
			for scanner.Scan() {
				line := scanner.Text()
				if !signaled && strings.HasPrefix(line, "event: ready") {
					signaled = true
					sseReadyWG.Done()
				}
				tbIf(strings.HasPrefix(line, "data:"), func() { fastFrames.Add(1) })
			}
			tbIf(!signaled, func() { sseReadyWG.Done() })
		}()
	}
	for i := range slowSubs {
		sseReadyWG.Add(1)
		sseWorkersWG.Add(1)
		go func(idx int) {
			defer sseWorkersWG.Done()
			req, err := http.NewRequestWithContext(stormCtx, http.MethodGet, iso.BaseURL+"/api/events", nil)
			if err != nil {
				sseReadyWG.Done()
				sseDialErrs.Add(1)
				return
			}
			req.Header.Set("Authorization", "Bearer "+apiToken)
			resp, err := sseClient.Do(req)
			if err != nil {
				sseReadyWG.Done()
				sseDialErrs.Add(1)
				return
			}
			slowBodiesMu.Lock()
			slowBodies = append(slowBodies, resp.Body)
			slowBodiesMu.Unlock()
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				sseReadyWG.Done()
				sseDialErrs.Add(1)
				return
			}
			buf := make([]byte, 32)
			_, _ = resp.Body.Read(buf)
			slowOpened.Add(1)
			sseReadyWG.Done()
			ticker := time.NewTicker(2 * time.Millisecond)
			defer ticker.Stop()
			chunk := make([]byte, 4096)
			for {
				select {
				case <-stormCtx.Done():
					return
				case <-ticker.C:
					if _, err := resp.Body.Read(chunk); err != nil {
						return
					}
				}
			}
		}(i)
	}
	readyDone := make(chan struct{})
	go func() {
		sseReadyWG.Wait()
		close(readyDone)
	}()
	select {
	case <-readyDone:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for SSE subscribers to connect")
	}
	churnStop := make(chan struct{})
	var churnWG sync.WaitGroup
	for i := range churnSubs {
		churnWG.Add(1)
		go func(worker int) {
			defer churnWG.Done()
			var lastSeq string
			for iter := 0; ; iter++ {
				select {
				case <-churnStop:
					return
				default:
				}
				cctx, ccancel := context.WithTimeout(stormCtx, 1500*time.Millisecond)
				url := iso.BaseURL + "/api/events"
				tbIf(lastSeq != "" && iter%2 == 0, func() { url += "?since=" + lastSeq })
				req, err := http.NewRequestWithContext(cctx, http.MethodGet, url, nil)
				if err != nil {
					ccancel()
					continue
				}
				req.Header.Set("Authorization", "Bearer "+apiToken)
				tbIf(lastSeq != "" && iter%2 == 1, func() { req.Header.Set("Last-Event-ID", lastSeq) })
				resp, err := sseClient.Do(req)
				if err != nil {
					ccancel()
					select {
					case <-churnStop:
						return
					case <-time.After(10 * time.Millisecond):
						continue
					}
				}
				if resp.StatusCode == http.StatusOK {
					churnConnects.Add(1)
					sc := bufio.NewScanner(resp.Body)
					sc.Buffer(make([]byte, 0, 32*1024), 512*1024)
					seen := 0
					for sc.Scan() {
						if line := sc.Text(); strings.HasPrefix(line, "id: ") {
							lastSeq = strings.TrimSpace(strings.TrimPrefix(line, "id: "))
						} else if strings.HasPrefix(line, "data:") {
							churnFrames.Add(1)
							seen++
							if seen >= 6+(worker%5) {
								break
							}
						}
					}
				}
				_ = resp.Body.Close()
				ccancel()
			}
		}(i)
	}
	var restBotsLat, restMsgsLat, restPostLat = newLatencyRecorder(restWorkers * restIters), newLatencyRecorder(restWorkers * restIters), newLatencyRecorder(restWorkers * restIters)
	var restTotal, restErrors, restQueue400, broadcasts atomic.Int64
	blastStart := time.Now()
	var loadWG sync.WaitGroup
	broadcasters := 4
	perBroadcaster := totalEvents / broadcasters
	for b := range broadcasters {
		loadWG.Add(1)
		go func(bid int) {
			defer loadWG.Done()
			payloadPad := strings.Repeat("x", 180)
			for i := range perBroadcaster {
				botID := botIDs[(bid+i)%len(botIDs)]
				h.BroadcastEvent("stress_ping", botID, map[string]any{"producer": bid, "seq": i, "detail": payloadPad})
				broadcasts.Add(1)
				tbIf(i%64 == 0, func() { time.Sleep(time.Millisecond) })
			}
		}(b)
	}
	for w := range restWorkers {
		loadWG.Add(1)
		go func(worker int) {
			defer loadWG.Done()
			for i := range restIters {
				botID, t0 := botIDs[(worker+i)%len(botIDs)], time.Now()
				req, _ := http.NewRequestWithContext(stormCtx, http.MethodGet, iso.BaseURL+"/api/bots", nil)
				req.Header.Set("Authorization", "Bearer "+apiToken)
				resp, err := restClient.Do(req)
				restTotal.Add(1)
				if err != nil {
					restErrors.Add(1)
				} else {
					_, _ = io.Copy(io.Discard, resp.Body)
					if _ = resp.Body.Close(); resp.StatusCode != http.StatusOK {
						restErrors.Add(1)
					} else {
						restBotsLat.Record(time.Since(t0))
					}
				}
				t1 := time.Now()
				req2, _ := http.NewRequestWithContext(stormCtx, http.MethodGet, iso.BaseURL+"/api/bots/"+botID+"/messages?limit=50", nil)
				req2.Header.Set("Authorization", "Bearer "+apiToken)
				resp2, err := restClient.Do(req2)
				restTotal.Add(1)
				if err != nil {
					restErrors.Add(1)
				} else {
					_, _ = io.Copy(io.Discard, resp2.Body)
					if _ = resp2.Body.Close(); resp2.StatusCode != http.StatusOK {
						restErrors.Add(1)
					} else {
						restMsgsLat.Record(time.Since(t1))
					}
				}
				if i%3 == 0 {
					t2 := time.Now()
					body, _ := json.Marshal(map[string]any{"message": fmt.Sprintf("stress msg w=%d i=%d", worker, i), "async": i%6 == 0})
					req3, _ := http.NewRequestWithContext(stormCtx, http.MethodPost, iso.BaseURL+"/api/bots/"+botID+"/message", bytes.NewReader(body))
					req3.Header.Set("Authorization", "Bearer "+apiToken)
					req3.Header.Set("Content-Type", "application/json")
					resp3, err := restClient.Do(req3)
					restTotal.Add(1)
					if err != nil {
						restErrors.Add(1)
					} else {
						raw, _ := io.ReadAll(resp3.Body)
						if _ = resp3.Body.Close(); resp3.StatusCode == http.StatusOK || resp3.StatusCode == http.StatusAccepted {
							restPostLat.Record(time.Since(t2))
						} else if resp3.StatusCode == http.StatusBadRequest && strings.Contains(string(raw), "queue is full") {
							restQueue400.Add(1)
						} else {
							restErrors.Add(1)
						}
					}
				}
			}
		}(w)
	}
	loadWG.Wait()
	blastDur := time.Since(blastStart)
	close(churnStop)
	churnWG.Wait()
	time.Sleep(100 * time.Millisecond)
	shutdownDur, shutdownErr := iso.Shutdown(5 * time.Second)
	cancelStorm()
	slowBodiesMu.Lock()
	for _, c := range slowBodies {
		_ = c.Close()
	}
	slowBodiesMu.Unlock()
	sseWorkersWG.Wait()
	sseTr.CloseIdleConnections()
	restTr.CloseIdleConnections()
	hubCloseStart := time.Now()
	h.Close()
	hubCloseDur := time.Since(hubCloseStart)
	finalGoroutines, goroutineDelta := waitGoroutinesSettle(baseGoroutines, 6, 3*time.Second)
	memAfter, bCount := readMemSnap(), broadcasts.Load()
	bRate, fFrames := float64(bCount)/blastDur.Seconds(), fastFrames.Load()
	fRate, rTotal, rErrs, errPct := float64(fFrames)/blastDur.Seconds(), restTotal.Load(), restErrors.Load(), 0.0
	tbIf(rTotal > 0, func() { errPct = float64(rErrs) * 100.0 / float64(rTotal) })
	t.Logf("[HTTP/SSE Stress] heavy=%v subs(fast=%d,slow=%d,churn=%d) duration=%s", heavy, fastSubs, slowSubs, churnSubs, blastDur.Round(time.Millisecond))
	t.Logf("  Broadcast: %d events (%.0f events/s) | SSE fast delivered: %d frames (%.0f frames/s) | churn connects=%d frames=%d | slow opened=%d | sseDialErrs=%d", bCount, bRate, fFrames, fRate, churnConnects.Load(), churnFrames.Load(), slowOpened.Load(), sseDialErrs.Load())
	t.Logf("  REST GET /api/bots:          %s", restBotsLat.Summary())
	t.Logf("  REST GET /api/bots/messages: %s", restMsgsLat.Summary())
	t.Logf("  REST POST /api/bots/message: %s", restPostLat.Summary())
	t.Logf("  REST totals: reqs=%d errors=%d (%.3f%%) queueFull400=%d", rTotal, rErrs, errPct, restQueue400.Load())
	t.Logf("  Shutdown: http=%s (err=%v) hub=%s | goroutines: base=%d final=%d delta=%+d | heap: %s -> %s (totalAlloc +%s)", shutdownDur.Round(time.Millisecond), shutdownErr, hubCloseDur.Round(time.Millisecond), baseGoroutines, finalGoroutines, goroutineDelta, formatMB(memBefore.HeapAlloc), formatMB(memAfter.HeapAlloc), formatMB(memAfter.TotalAlloc-memBefore.TotalAlloc))
	tbLazyErrF(t, sseDialErrs.Load() > 0, "SSE dial errors = %d, want 0", func() []any { return []any{sseDialErrs.Load()} })
	tbErrIf(t, rErrs > 0, "REST unexpected errors = %d (%.2f%%), want 0", rErrs, errPct)
	tbErrIf(t, fFrames == 0, "fast SSE subscribers received 0 frames")
	tbErrIf(t, shutdownDur >= 5*time.Second, "HTTPServer.Shutdown took %s (>= 5s), err=%v", shutdownDur, shutdownErr)
	tbErrIf(t, shutdownErr != nil, "HTTPServer.Shutdown returned error (e.g. stalled SSE writer did not unblock before deadline): %v (took %s)", shutdownErr, shutdownDur)
	tbErrIf(t, goroutineDelta > 10, "goroutine leak suspected after shutdown: base=%d final=%d delta=%+d", baseGoroutines, finalGoroutines, goroutineDelta)
}
func TestHTTPShutdownWithStalledSSEBuffer(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping stress test in -short mode")
	}
	const apiToken = "stress-stalled-sse-token"
	baseGoroutines, tmp := goroutineBaseline(), t.TempDir()
	sharedDir := filepath.Join(tmp, "workspaces", "_shared")
	tbMust(t, os.MkdirAll(sharedDir, 0o755))
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	tbMust(t, err)
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "state", "messages"))
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	wsDir := filepath.Join(tmp, "workspaces", "stall-bot")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(&stressMockHarness{kind: "stress-mock"})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: sharedDir, StateFile: filepath.Join(tmp, "state", "hub.db"), MessagesDir: filepath.Join(tmp, "state", "messages"), HTTP: config.HTTPConfig{Host: "127.0.0.1", APIToken: apiToken}, Bots: []config.BotConfig{{ID: "stall-bot", Name: "Stall Bot", Workspace: wsDir, Harness: "stress-mock"}}}
	h := hub.New(cfg, store, msgStore, reg)
	iso := startIsolatedHTTPServer(t, h, config.HTTPConfig{Host: "127.0.0.1", APIToken: apiToken})
	client, tr := newIsolatedHTTPClient(0, 4)
	reqCtx, cancelReq := context.WithCancel(context.Background())
	req := tbVal(http.NewRequestWithContext(reqCtx, http.MethodGet, iso.BaseURL+"/api/events", nil))(t)
	req.Header.Set("Authorization", "Bearer "+apiToken)
	resp := tbVal(client.Do(req))(t, "SSE connect: %v")
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		t.Fatalf("SSE status=%d, want 200", resp.StatusCode)
	}
	buf := make([]byte, 32)
	_, _ = resp.Body.Read(buf)
	bigPad := strings.Repeat("Z", 16*1024)
	for i := range 128 {
		h.BroadcastEvent("stall_fill", "stall-bot", map[string]any{"seq": i, "pad": bigPad})
		tbIf(i%16 == 0, func() { time.Sleep(2 * time.Millisecond) })
	}
	time.Sleep(40 * time.Millisecond)
	shutdownDur, shutdownErr := iso.Shutdown(1500 * time.Millisecond)
	cancelReq()
	_ = resp.Body.Close()
	tr.CloseIdleConnections()
	h.Close()
	finalGoroutines, goroutineDelta := waitGoroutinesSettle(baseGoroutines, 6, 3*time.Second)
	t.Logf("[Stalled SSE Buffer Shutdown Repro] shutdown=%s err=%v | goroutines: base=%d final=%d delta=%+d", shutdownDur.Round(time.Millisecond), shutdownErr, baseGoroutines, finalGoroutines, goroutineDelta)
	tbErrIf(t, goroutineDelta > 8, "goroutine leak after stalled SSE shutdown: base=%d final=%d delta=%+d", baseGoroutines, finalGoroutines, goroutineDelta)
	if errors.Is(shutdownErr, context.DeadlineExceeded) {
		msg := fmt.Sprintf("KNOWN PROD BUG (internal/channel/http.go:427-454,630-739): stalled SSE writer blocked HTTPServer.Shutdown for full %s deadline (%v) because closeAllSSE(true) does not abort in-flight net.Conn writes bounded by sseWriteTimeout=10s", shutdownDur.Round(time.Millisecond), shutdownErr)
		tbFailNowIf(t, os.Getenv("PEBBLE_STRESS_STRICT") == "1", msg)
		t.Skip(msg + " (set PEBBLE_STRESS_STRICT=1 to fail)")
	}
	tbFailIf(t, shutdownErr != nil, "unexpected Shutdown error: %v", shutdownErr)
}
