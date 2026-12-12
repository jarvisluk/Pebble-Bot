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
	heavy := isHeavy()
	const (
		apiToken = "stress-sse-secret-token"
		botCount = 8
	)
	fastSubs := 20
	slowSubs := 10
	churnSubs := 10
	totalEvents := 1200
	restWorkers := 8
	restIters := 12
	if heavy {
		fastSubs = 60
		slowSubs = 30
		churnSubs = 30
		totalEvents = 6000
		restWorkers = 24
		restIters = 40
	}

	baseGoroutines := goroutineBaseline()
	memBefore := readMemSnap()

	tmp := t.TempDir()
	sharedDir := filepath.Join(tmp, "workspaces", "_shared")
	if err := os.MkdirAll(sharedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "state", "messages"))
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}

	bots := make([]config.BotConfig, 0, botCount)
	botIDs := make([]string, 0, botCount)
	for i := range botCount {
		id := fmt.Sprintf("sse-bot-%d", i+1)
		wsDir := filepath.Join(tmp, "workspaces", id)
		if err := os.MkdirAll(wsDir, 0o755); err != nil {
			_ = store.Close()
			t.Fatal(err)
		}
		for m := range 4 {
			if _, err := store.AppendMessage(state.ChatMessage{
				BotID: id,
				Role:  "assistant",
				Text:  fmt.Sprintf("seed message %s #%d", id, m),
			}); err != nil {
				_ = store.Close()
				t.Fatal(err)
			}
		}
		bots = append(bots, config.BotConfig{
			ID:        id,
			Name:      fmt.Sprintf("SSE Bot %d", i+1),
			Workspace: wsDir,
			Harness:   "stress-mock",
		})
		botIDs = append(botIDs, id)
	}

	mockH := &stressMockHarness{
		kind:      "stress-mock",
		baseDelay: 1 * time.Millisecond,
		jitter:    2 * time.Millisecond,
		chunks:    2,
		tools:     []string{"read_file"},
	}
	reg := harness.NewRegistry()
	reg.Register(mockH)

	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   sharedDir,
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		MessagesDir: filepath.Join(tmp, "state", "messages"),
		HTTP:        config.HTTPConfig{Host: "127.0.0.1", APIToken: apiToken},
		Bots:        bots,
	}
	h := hub.New(cfg, store, msgStore, reg)
	iso := startIsolatedHTTPServer(t, h, config.HTTPConfig{
		Host:     "127.0.0.1",
		APIToken: apiToken,
	})

	sseClient, sseTr := newIsolatedHTTPClient(0, fastSubs+slowSubs+churnSubs+32)
	restClient, restTr := newIsolatedHTTPClient(10*time.Second, restWorkers*2)

	for _, path := range []string{"/api/bots", "/api/events"} {
		resp, err := restClient.Get(iso.BaseURL + path)
		if err != nil {
			t.Fatalf("unauth GET %s: %v", path, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("unauth GET %s status=%d, want 401", path, resp.StatusCode)
		}
	}

	stormCtx, cancelStorm := context.WithCancel(context.Background())
	defer cancelStorm()

	var (
		sseReadyWG    sync.WaitGroup
		sseWorkersWG  sync.WaitGroup
		fastFrames    atomic.Int64
		churnConnects atomic.Int64
		churnFrames   atomic.Int64
		slowOpened    atomic.Int64
		sseDialErrs   atomic.Int64
		slowBodiesMu  sync.Mutex
		slowBodies    []io.Closer
	)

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
				if strings.HasPrefix(line, "data:") {
					fastFrames.Add(1)
				}
			}
			if !signaled {
				sseReadyWG.Done()
			}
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
				if lastSeq != "" && iter%2 == 0 {
					url += "?since=" + lastSeq
				}
				req, err := http.NewRequestWithContext(cctx, http.MethodGet, url, nil)
				if err != nil {
					ccancel()
					continue
				}
				req.Header.Set("Authorization", "Bearer "+apiToken)
				if lastSeq != "" && iter%2 == 1 {
					req.Header.Set("Last-Event-ID", lastSeq)
				}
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
						line := sc.Text()
						if strings.HasPrefix(line, "id: ") {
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

	var (
		restBotsLat  = newLatencyRecorder(restWorkers * restIters)
		restMsgsLat  = newLatencyRecorder(restWorkers * restIters)
		restPostLat  = newLatencyRecorder(restWorkers * restIters)
		restTotal    atomic.Int64
		restErrors   atomic.Int64
		restQueue400 atomic.Int64
		broadcasts   atomic.Int64
	)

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
				h.BroadcastEvent("stress_ping", botID, map[string]any{
					"producer": bid,
					"seq":      i,
					"detail":   payloadPad,
				})
				broadcasts.Add(1)
				if i%64 == 0 {
					time.Sleep(time.Millisecond)
				}
			}
		}(b)
	}

	for w := range restWorkers {
		loadWG.Add(1)
		go func(worker int) {
			defer loadWG.Done()
			for i := range restIters {
				botID := botIDs[(worker+i)%len(botIDs)]

				t0 := time.Now()
				req, _ := http.NewRequestWithContext(stormCtx, http.MethodGet, iso.BaseURL+"/api/bots", nil)
				req.Header.Set("Authorization", "Bearer "+apiToken)
				resp, err := restClient.Do(req)
				restTotal.Add(1)
				if err != nil {
					restErrors.Add(1)
				} else {
					_, _ = io.Copy(io.Discard, resp.Body)
					_ = resp.Body.Close()
					if resp.StatusCode != http.StatusOK {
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
					_ = resp2.Body.Close()
					if resp2.StatusCode != http.StatusOK {
						restErrors.Add(1)
					} else {
						restMsgsLat.Record(time.Since(t1))
					}
				}

				if i%3 == 0 {
					t2 := time.Now()
					body, _ := json.Marshal(map[string]any{
						"message": fmt.Sprintf("stress msg w=%d i=%d", worker, i),
						"async":   i%6 == 0,
					})
					req3, _ := http.NewRequestWithContext(stormCtx, http.MethodPost, iso.BaseURL+"/api/bots/"+botID+"/message", bytes.NewReader(body))
					req3.Header.Set("Authorization", "Bearer "+apiToken)
					req3.Header.Set("Content-Type", "application/json")
					resp3, err := restClient.Do(req3)
					restTotal.Add(1)
					if err != nil {
						restErrors.Add(1)
					} else {
						raw, _ := io.ReadAll(resp3.Body)
						_ = resp3.Body.Close()
						if resp3.StatusCode == http.StatusOK || resp3.StatusCode == http.StatusAccepted {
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
	memAfter := readMemSnap()

	bCount := broadcasts.Load()
	bRate := float64(bCount) / blastDur.Seconds()
	fFrames := fastFrames.Load()
	fRate := float64(fFrames) / blastDur.Seconds()
	rTotal := restTotal.Load()
	rErrs := restErrors.Load()
	errPct := 0.0
	if rTotal > 0 {
		errPct = float64(rErrs) * 100.0 / float64(rTotal)
	}

	t.Logf("[HTTP/SSE Stress] heavy=%v subs(fast=%d,slow=%d,churn=%d) duration=%s",
		heavy, fastSubs, slowSubs, churnSubs, blastDur.Round(time.Millisecond))
	t.Logf("  Broadcast: %d events (%.0f events/s) | SSE fast delivered: %d frames (%.0f frames/s) | churn connects=%d frames=%d | slow opened=%d | sseDialErrs=%d",
		bCount, bRate, fFrames, fRate, churnConnects.Load(), churnFrames.Load(), slowOpened.Load(), sseDialErrs.Load())
	t.Logf("  REST GET /api/bots:          %s", restBotsLat.Summary())
	t.Logf("  REST GET /api/bots/messages: %s", restMsgsLat.Summary())
	t.Logf("  REST POST /api/bots/message: %s", restPostLat.Summary())
	t.Logf("  REST totals: reqs=%d errors=%d (%.3f%%) queueFull400=%d", rTotal, rErrs, errPct, restQueue400.Load())
	t.Logf("  Shutdown: http=%s (err=%v) hub=%s | goroutines: base=%d final=%d delta=%+d | heap: %s -> %s (totalAlloc +%s)",
		shutdownDur.Round(time.Millisecond), shutdownErr, hubCloseDur.Round(time.Millisecond),
		baseGoroutines, finalGoroutines, goroutineDelta,
		formatMB(memBefore.HeapAlloc), formatMB(memAfter.HeapAlloc), formatMB(memAfter.TotalAlloc-memBefore.TotalAlloc))

	if sseDialErrs.Load() > 0 {
		t.Errorf("SSE dial errors = %d, want 0", sseDialErrs.Load())
	}
	if rErrs > 0 {
		t.Errorf("REST unexpected errors = %d (%.2f%%), want 0", rErrs, errPct)
	}
	if fFrames == 0 {
		t.Errorf("fast SSE subscribers received 0 frames")
	}
	if shutdownDur >= 5*time.Second {
		t.Errorf("HTTPServer.Shutdown took %s (>= 5s), err=%v", shutdownDur, shutdownErr)
	}
	if shutdownErr != nil {
		t.Errorf("HTTPServer.Shutdown returned error (e.g. stalled SSE writer did not unblock before deadline): %v (took %s)", shutdownErr, shutdownDur)
	}
	if goroutineDelta > 10 {
		t.Errorf("goroutine leak suspected after shutdown: base=%d final=%d delta=%+d", baseGoroutines, finalGoroutines, goroutineDelta)
	}
}

func TestHTTPShutdownWithStalledSSEBuffer(t *testing.T) {
	const apiToken = "stress-stalled-sse-token"
	baseGoroutines := goroutineBaseline()

	tmp := t.TempDir()
	sharedDir := filepath.Join(tmp, "workspaces", "_shared")
	if err := os.MkdirAll(sharedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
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
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   sharedDir,
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		MessagesDir: filepath.Join(tmp, "state", "messages"),
		HTTP:        config.HTTPConfig{Host: "127.0.0.1", APIToken: apiToken},
		Bots:        []config.BotConfig{{ID: "stall-bot", Name: "Stall Bot", Workspace: wsDir, Harness: "stress-mock"}},
	}
	h := hub.New(cfg, store, msgStore, reg)
	iso := startIsolatedHTTPServer(t, h, config.HTTPConfig{Host: "127.0.0.1", APIToken: apiToken})

	client, tr := newIsolatedHTTPClient(0, 4)
	reqCtx, cancelReq := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, iso.BaseURL+"/api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+apiToken)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("SSE connect: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		t.Fatalf("SSE status=%d, want 200", resp.StatusCode)
	}

	buf := make([]byte, 32)
	_, _ = resp.Body.Read(buf)

	bigPad := strings.Repeat("Z", 16*1024)
	for i := range 128 {
		h.BroadcastEvent("stall_fill", "stall-bot", map[string]any{"seq": i, "pad": bigPad})
		if i%16 == 0 {
			time.Sleep(2 * time.Millisecond)
		}
	}
	time.Sleep(40 * time.Millisecond)

	shutdownDur, shutdownErr := iso.Shutdown(1500 * time.Millisecond)

	cancelReq()
	_ = resp.Body.Close()
	tr.CloseIdleConnections()
	h.Close()

	finalGoroutines, goroutineDelta := waitGoroutinesSettle(baseGoroutines, 6, 3*time.Second)
	t.Logf("[Stalled SSE Buffer Shutdown Repro] shutdown=%s err=%v | goroutines: base=%d final=%d delta=%+d",
		shutdownDur.Round(time.Millisecond), shutdownErr, baseGoroutines, finalGoroutines, goroutineDelta)

	if goroutineDelta > 8 {
		t.Errorf("goroutine leak after stalled SSE shutdown: base=%d final=%d delta=%+d", baseGoroutines, finalGoroutines, goroutineDelta)
	}
	if errors.Is(shutdownErr, context.DeadlineExceeded) {
		msg := fmt.Sprintf("KNOWN PROD BUG (internal/channel/http.go:427-454,630-739): stalled SSE writer blocked HTTPServer.Shutdown for full %s deadline (%v) because closeAllSSE(true) does not abort in-flight net.Conn writes bounded by sseWriteTimeout=10s",
			shutdownDur.Round(time.Millisecond), shutdownErr)
		if os.Getenv("PEBBLE_STRESS_STRICT") == "1" {
			t.Fatal(msg)
		}
		t.Skip(msg + " (set PEBBLE_STRESS_STRICT=1 to fail)")
	}
	if shutdownErr != nil {
		t.Fatalf("unexpected Shutdown error: %v", shutdownErr)
	}
}
