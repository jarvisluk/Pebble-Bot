package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newMeshOnboardingPerfServer(tb testing.TB, apiToken string) (*HTTPServer, *hub.Hub) {
	tb.Helper()
	dir := tb.TempDir()
	if _, _, err := config.EnsureStarterConfig(dir, "opencode"); err != nil {
		tb.Fatalf("ensure starter config: %v", err)
	}
	cfg, _, err := config.Load(dir, "")
	if err != nil {
		tb.Fatalf("load config: %v", err)
	}
	enabled := true
	cfg.HTTP = config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: apiToken}
	cfg.Mesh = &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}
	st, err := state.NewStore(cfg.StateFile)
	if err != nil {
		tb.Fatalf("open state: %v", err)
	}
	tb.Cleanup(func() { _ = st.Close() })
	reg := harness.NewRegistry()
	reg.Register(sandboxAwareHarness{kind: "opencode"})
	h := hub.New(cfg, st, nil, reg)
	if err := h.StartMesh(); err != nil {
		tb.Fatalf("start mesh: %v", err)
	}
	tb.Cleanup(func() { h.Close() })
	srv := NewHTTPServer(h, cfg.HTTP)
	srv.SetOwnerAuthVerifier(func(context.Context, string) error { return nil })
	tb.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})
	return srv, h
}

func BenchmarkAuthMiddleware_DeviceToken_Parallel(b *testing.B) {
	const numDevices = 64
	tokens := make([]string, numDevices)
	dtConfigs := make([]config.DeviceTokenConfig, numDevices)
	for i := 0; i < numDevices; i++ {
		raw := fmt.Sprintf("pbd_perf_bench_device_token_%04d_abcdef0123456789", i)
		tokens[i] = raw
		sum := sha256.Sum256([]byte(raw))
		dtConfigs[i] = config.DeviceTokenConfig{
			ID:         fmt.Sprintf("dev_%04d", i),
			Name:       fmt.Sprintf("Device %d", i),
			DeviceName: fmt.Sprintf("Device %d", i),
			TokenHash:  "sha256:" + hex.EncodeToString(sum[:]),
			Scopes:     []string{"api"},
		}
	}

	srv := NewHTTPServer(nil, config.HTTPConfig{
		Host:         "127.0.0.1",
		Port:         3789,
		APIToken:     "bench-master-token",
		DeviceTokens: dtConfigs,
	})
	b.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})

	reqs := make([]*http.Request, numDevices)
	for i := 0; i < numDevices; i++ {
		r := httptest.NewRequest(http.MethodGet, "/api/bots", nil)
		r.Header.Set("Authorization", "Bearer "+tokens[i])
		reqs[i] = r
		p, _, ok := srv.authenticateRequest(r, false)
		if !ok || p.Kind != principalDevice || p.TokenID != dtConfigs[i].ID {
			b.Fatalf("sanity check failed for device %d: ok=%v p=%+v", i, ok, p)
		}
	}

	b.SetParallelism(16)
	b.ReportAllocs()
	var seq atomic.Uint64
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		idx := int(seq.Add(1))
		for pb.Next() {
			r := reqs[idx&(numDevices-1)]
			idx++
			p, _, ok := srv.authenticateRequest(r, false)
			if !ok || p.Kind != principalDevice {
				b.Errorf("auth failed: ok=%v kind=%v", ok, p.Kind)
			}
		}
	})
}

func BenchmarkPairingApprovalToClientReady_Latency(b *testing.B) {
	srv, _ := newMeshOnboardingPerfServer(b, "bench-admin-tok")
	// High burst for loopback benchmark server while preserving limiter code path.
	srv.meshJoinLimiter = newIPRateLimiter(1_000_000, time.Nanosecond)

	ts := httptest.NewServer(srv.srv.Handler)
	b.Cleanup(ts.Close)
	client := ts.Client()

	const fallbackPollInterval = 50 * time.Millisecond

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()

		// 1. Create invite.
		invReq, err := http.NewRequest(http.MethodPost, ts.URL+"/api/mesh/invites", strings.NewReader(`{"maxUses":1,"ttlSeconds":120}`))
		if err != nil {
			b.Fatalf("new invite req: %v", err)
		}
		invReq.Header.Set("Authorization", "Bearer bench-admin-tok")
		invResp, err := client.Do(invReq)
		if err != nil || invResp.StatusCode != http.StatusOK {
			b.Fatalf("create invite failed: err=%v resp=%v", err, invResp)
		}
		var inv meshInviteRecord
		if err := json.NewDecoder(invResp.Body).Decode(&inv); err != nil {
			b.Fatalf("decode invite: %v", err)
		}
		_ = invResp.Body.Close()
		parsed, err := mesh.ParseInviteURI(inv.URI)
		if err != nil {
			b.Fatalf("parse invite uri: %v", err)
		}

		// 2. Client joins -> 202 Pending.
		joinBody, _ := json.Marshal(map[string]any{
			"enrollToken": parsed.EnrollToken,
			"name":        fmt.Sprintf("Mobile-%d", i),
			"os":          "ios",
			"role":        "client_only",
		})
		joinResp, err := client.Post(ts.URL+"/api/mesh/join", "application/json", bytes.NewReader(joinBody))
		if err != nil || joinResp.StatusCode != http.StatusAccepted {
			b.Fatalf("join failed: err=%v resp=%v", err, joinResp)
		}
		var pend struct {
			RequestID string `json:"requestId"`
			PollNonce string `json:"pollNonce"`
		}
		if err := json.NewDecoder(joinResp.Body).Decode(&pend); err != nil {
			b.Fatalf("decode pending: %v", err)
		}
		_ = joinResp.Body.Close()

		// 3. Start client poller with ?wait=1 before Host approves.
		firstReqWritten := make(chan struct{})
		doneCh := make(chan string, 1)
		errCh := make(chan error, 1)
		go func() {
			var once sync.Once
			for {
				ctx := context.Background()
				ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
					WroteRequest: func(httptrace.WroteRequestInfo) {
						once.Do(func() { close(firstReqWritten) })
					},
				})
				pReq, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/mesh/join-requests/"+pend.RequestID+"?wait=1", nil)
				if err != nil {
					errCh <- err
					return
				}
				pReq.Header.Set("X-Pebble-Join-Nonce", pend.PollNonce)
				pResp, err := client.Do(pReq)
				if err != nil {
					errCh <- err
					return
				}
				raw, _ := io.ReadAll(pResp.Body)
				_ = pResp.Body.Close()
				if pResp.StatusCode != http.StatusOK {
					errCh <- fmt.Errorf("poll status %d: %s", pResp.StatusCode, string(raw))
					return
				}
				var polled struct {
					Status    string             `json:"status"`
					Bootstrap *meshJoinBootstrap `json:"bootstrap"`
				}
				if err := json.Unmarshal(raw, &polled); err != nil {
					errCh <- err
					return
				}
				if polled.Status == "approved" && polled.Bootstrap != nil && polled.Bootstrap.Token != "" {
					doneCh <- polled.Bootstrap.Token
					return
				}
				if polled.Status != "pending" {
					errCh <- fmt.Errorf("unexpected status %q", polled.Status)
					return
				}
				timer := time.NewTimer(fallbackPollInterval)
				<-timer.C
			}
		}()

		<-firstReqWritten

		// Measure exact latency from Host clicking Approve to Client receiving bootstrap token.
		b.StartTimer()
		appReq, err := http.NewRequest(http.MethodPost, ts.URL+"/api/mesh/join-requests/"+pend.RequestID+"/approve", nil)
		if err != nil {
			b.Fatalf("new approve req: %v", err)
		}
		appReq.Header.Set("Authorization", "Bearer bench-admin-tok")
		appResp, err := client.Do(appReq)
		if err != nil || appResp.StatusCode != http.StatusOK {
			b.Fatalf("approve failed: err=%v resp=%v", err, appResp)
		}
		_, _ = io.Copy(io.Discard, appResp.Body)
		_ = appResp.Body.Close()

		select {
		case tok := <-doneCh:
			b.StopTimer()
			if !strings.HasPrefix(tok, "pbd_") {
				b.Fatalf("expected pbd_ token, got %q", tok)
			}
		case err := <-errCh:
			b.StopTimer()
			b.Fatalf("client poller error: %v", err)
		}
	}
}

func BenchmarkMeshJoinAndApprove_Throughput(b *testing.B) {
	runCycle := func(b *testing.B, handler http.Handler, id int) {
		b.Helper()
		remoteAddr := fmt.Sprintf("10.%d.%d.%d:45000", (id>>16)&0xff, (id>>8)&0xff, id&0xff)

		invReq := httptest.NewRequest(http.MethodPost, "/api/mesh/invites", strings.NewReader(`{"maxUses":1,"ttlSeconds":120}`))
		invReq.Host, invReq.RemoteAddr = "127.0.0.1:3789", remoteAddr
		invReq.Header.Set("Authorization", "Bearer bench-admin-tok")
		invRec := httptest.NewRecorder()
		handler.ServeHTTP(invRec, invReq)
		if invRec.Code != http.StatusOK {
			b.Fatalf("create invite failed: %d %s", invRec.Code, invRec.Body.String())
		}
		var inv meshInviteRecord
		if err := json.Unmarshal(invRec.Body.Bytes(), &inv); err != nil {
			b.Fatalf("unmarshal invite: %v", err)
		}
		parsed, err := mesh.ParseInviteURI(inv.URI)
		if err != nil {
			b.Fatalf("parse invite: %v", err)
		}

		joinPayload, _ := json.Marshal(map[string]any{
			"enrollToken": parsed.EnrollToken,
			"name":        fmt.Sprintf("Dev-%d", id),
			"os":          "ios",
			"role":        "client_only",
		})
		joinReq := httptest.NewRequest(http.MethodPost, "/api/mesh/join", bytes.NewReader(joinPayload))
		joinReq.Host, joinReq.RemoteAddr = "127.0.0.1:3789", remoteAddr
		joinRec := httptest.NewRecorder()
		handler.ServeHTTP(joinRec, joinReq)
		if joinRec.Code != http.StatusAccepted {
			b.Fatalf("join failed: %d %s", joinRec.Code, joinRec.Body.String())
		}
		var pend struct {
			RequestID string `json:"requestId"`
		}
		if err := json.Unmarshal(joinRec.Body.Bytes(), &pend); err != nil {
			b.Fatalf("unmarshal pending: %v", err)
		}

		appReq := httptest.NewRequest(http.MethodPost, "/api/mesh/join-requests/"+pend.RequestID+"/approve", nil)
		appReq.Host, appReq.RemoteAddr = "127.0.0.1:3789", "127.0.0.1:50000"
		appReq.Header.Set("Authorization", "Bearer bench-admin-tok")
		appRec := httptest.NewRecorder()
		handler.ServeHTTP(appRec, appReq)
		if appRec.Code != http.StatusOK {
			b.Fatalf("approve failed: %d %s", appRec.Code, appRec.Body.String())
		}
	}

	b.Run("Serial", func(b *testing.B) {
		srv, _ := newMeshOnboardingPerfServer(b, "bench-admin-tok")
		handler := srv.srv.Handler
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			runCycle(b, handler, i+1)
		}
	})

	b.Run("Concurrent", func(b *testing.B) {
		srv, _ := newMeshOnboardingPerfServer(b, "bench-admin-tok")
		handler := srv.srv.Handler
		// Bound concurrent in-flight pending joins to <= maxPendingLANJoinRequests (5).
		sem := make(chan struct{}, maxPendingLANJoinRequests-1)
		var seq atomic.Int64
		b.ReportAllocs()
		b.ResetTimer()
		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				sem <- struct{}{}
				id := int(seq.Add(1))
				runCycle(b, handler, id)
				<-sem
			}
		})
	})
}

func BenchmarkIPRateLimiter_Parallel(b *testing.B) {
	lim := newIPRateLimiter(1_000_000, time.Nanosecond)
	const numKeys = 256
	keys := make([]string, numKeys)
	for i := 0; i < numKeys; i++ {
		keys[i] = fmt.Sprintf("192.168.%d.%d", i/16, i%16)
	}
	now := time.Now()
	b.SetParallelism(16)
	b.ReportAllocs()
	var seq atomic.Uint64
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		idx := int(seq.Add(1))
		for pb.Next() {
			k := keys[idx&(numKeys-1)]
			idx++
			_ = lim.Allow(k, now)
		}
	})
}

func TestPairingAndAuthHighConcurrencyStress(t *testing.T) {
	srv, h := newMeshOnboardingPerfServer(t, "stress-admin-tok")
	handler := srv.srv.Handler

	const (
		totalGoroutines = 64
		pairingWorkers  = 16
		authWorkers     = 32
		trustWorkers    = 16
	)

	// Pre-pair a baseline set of devices so auth & trust workers have active tokens immediately.
	type pairedRec struct {
		deviceID string
		token    string
		peerID   mesh.PeerID
	}
	var (
		pairedMu sync.RWMutex
		paired   []pairedRec
	)

	pairOne := func(workerIdx int) (pairedRec, error) {
		id, err := mesh.GenerateIdentity()
		if err != nil {
			return pairedRec{}, err
		}
		remoteAddr := fmt.Sprintf("10.42.%d.%d:40000", (workerIdx>>8)&0xff, (workerIdx&0xff)+1)

		invReq := httptest.NewRequest(http.MethodPost, "/api/mesh/invites", strings.NewReader(`{"maxUses":1,"ttlSeconds":120}`))
		invReq.Host, invReq.RemoteAddr = "127.0.0.1:3789", remoteAddr
		invReq.Header.Set("Authorization", "Bearer stress-admin-tok")
		invRec := httptest.NewRecorder()
		handler.ServeHTTP(invRec, invReq)
		if invRec.Code != http.StatusOK {
			return pairedRec{}, fmt.Errorf("invite %d: %s", invRec.Code, invRec.Body.String())
		}
		var inv meshInviteRecord
		if err := json.Unmarshal(invRec.Body.Bytes(), &inv); err != nil {
			return pairedRec{}, err
		}
		parsed, err := mesh.ParseInviteURI(inv.URI)
		if err != nil {
			return pairedRec{}, err
		}

		joinPayload, _ := json.Marshal(map[string]any{
			"enrollToken": parsed.EnrollToken,
			"peerId":      id.PeerID.String(),
			"name":        fmt.Sprintf("StressDev-%d", workerIdx),
			"os":          "ios",
			"role":        "client_only",
		})
		joinReq := httptest.NewRequest(http.MethodPost, "/api/mesh/join", bytes.NewReader(joinPayload))
		joinReq.Host, joinReq.RemoteAddr = "127.0.0.1:3789", remoteAddr
		joinRec := httptest.NewRecorder()
		handler.ServeHTTP(joinRec, joinReq)
		if joinRec.Code != http.StatusAccepted {
			return pairedRec{}, fmt.Errorf("join %d: %s", joinRec.Code, joinRec.Body.String())
		}
		var pend struct {
			RequestID string `json:"requestId"`
			PollNonce string `json:"pollNonce"`
		}
		if err := json.Unmarshal(joinRec.Body.Bytes(), &pend); err != nil {
			return pairedRec{}, err
		}

		appReq := httptest.NewRequest(http.MethodPost, "/api/mesh/join-requests/"+pend.RequestID+"/approve", nil)
		appReq.Host, appReq.RemoteAddr = "127.0.0.1:3789", "127.0.0.1:50000"
		appReq.Header.Set("Authorization", "Bearer stress-admin-tok")
		appRec := httptest.NewRecorder()
		handler.ServeHTTP(appRec, appReq)
		if appRec.Code != http.StatusOK {
			return pairedRec{}, fmt.Errorf("approve %d: %s", appRec.Code, appRec.Body.String())
		}
		var appResp struct {
			DeviceID string `json:"deviceId"`
		}
		if err := json.Unmarshal(appRec.Body.Bytes(), &appResp); err != nil {
			return pairedRec{}, err
		}

		pollReq := httptest.NewRequest(http.MethodGet, "/api/mesh/join-requests/"+pend.RequestID, nil)
		pollReq.Host, pollReq.RemoteAddr = "127.0.0.1:3789", remoteAddr
		pollReq.Header.Set("X-Pebble-Join-Nonce", pend.PollNonce)
		pollRec := httptest.NewRecorder()
		handler.ServeHTTP(pollRec, pollReq)
		if pollRec.Code != http.StatusOK {
			return pairedRec{}, fmt.Errorf("poll %d: %s", pollRec.Code, pollRec.Body.String())
		}
		var pResp struct {
			Status    string             `json:"status"`
			Bootstrap *meshJoinBootstrap `json:"bootstrap"`
		}
		if err := json.Unmarshal(pollRec.Body.Bytes(), &pResp); err != nil {
			return pairedRec{}, err
		}
		if pResp.Status != "approved" || pResp.Bootstrap == nil || !strings.HasPrefix(pResp.Bootstrap.Token, "pbd_") {
			return pairedRec{}, fmt.Errorf("unexpected poll resp: %+v", pResp)
		}
		return pairedRec{deviceID: appResp.DeviceID, token: pResp.Bootstrap.Token, peerID: id.PeerID}, nil
	}

	// Seed 4 persistent paired devices (never revoked during stress).
	for i := 0; i < 4; i++ {
		rec, err := pairOne(1000 + i)
		if err != nil {
			t.Fatalf("seed pair %d: %v", i, err)
		}
		paired = append(paired, rec)
	}

	unknownID, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatalf("unknown id: %v", err)
	}

	// Semaphore limits concurrent pending join requests to <= maxPendingLANJoinRequests.
	joinSem := make(chan struct{}, maxPendingLANJoinRequests-1)
	var (
		wg       sync.WaitGroup
		errCount atomic.Int32
		firstErr atomic.Value
	)
	recordErr := func(e error) {
		if e == nil {
			return
		}
		if errCount.Add(1) == 1 {
			firstErr.Store(e)
		}
	}

	// 16 goroutines: pair -> verify trusted & auth -> revoke -> verify untrusted & 401.
	for w := 0; w < pairingWorkers; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for iter := 0; iter < 3; iter++ {
				joinSem <- struct{}{}
				rec, err := pairOne(worker*10 + iter + 1)
				<-joinSem
				if err != nil {
					recordErr(err)
					return
				}
				if !h.IsMeshPeerTrusted(rec.peerID) {
					recordErr(fmt.Errorf("newly paired peer %s not trusted", rec.peerID.ShortString()))
					return
				}
				authReq := httptest.NewRequest(http.MethodGet, "/api/bots", nil)
				authReq.Header.Set("Authorization", "Bearer "+rec.token)
				if p, _, ok := srv.authenticateRequest(authReq, false); !ok || p.Kind != principalDevice {
					recordErr(fmt.Errorf("newly paired token failed auth"))
					return
				}
				// Revoke the device.
				delReq := httptest.NewRequest(http.MethodDelete, "/api/mesh/devices/"+rec.deviceID, nil)
				delReq.Host, delReq.RemoteAddr = "127.0.0.1:3789", "127.0.0.1:50000"
				delReq.Header.Set("Authorization", "Bearer stress-admin-tok")
				delRec := httptest.NewRecorder()
				handler.ServeHTTP(delRec, delReq)
				if delRec.Code != http.StatusOK {
					recordErr(fmt.Errorf("revoke %s failed: %d %s", rec.deviceID, delRec.Code, delRec.Body.String()))
					return
				}
				if h.IsMeshPeerTrusted(rec.peerID) {
					recordErr(fmt.Errorf("revoked peer %s still trusted", rec.peerID.ShortString()))
					return
				}
				if _, status, ok := srv.authenticateRequest(authReq, false); ok || status != http.StatusUnauthorized {
					recordErr(fmt.Errorf("revoked token still authenticated: ok=%v status=%d", ok, status))
					return
				}
			}
		}(w)
	}

	// 32 goroutines: continuously authenticate using seeded paired device tokens + invalid tokens.
	for w := 0; w < authWorkers; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			badReq := httptest.NewRequest(http.MethodGet, "/api/bots", nil)
			badReq.Header.Set("Authorization", "Bearer pbd_invalid_token_xyz")
			for iter := 0; iter < 50; iter++ {
				pairedMu.RLock()
				rec := paired[(worker+iter)%len(paired)]
				pairedMu.RUnlock()

				goodReq := httptest.NewRequest(http.MethodGet, "/api/bots", nil)
				goodReq.Header.Set("Authorization", "Bearer "+rec.token)
				if p, _, ok := srv.authenticateRequest(goodReq, false); !ok || p.Kind != principalDevice || p.TokenID != rec.deviceID {
					recordErr(fmt.Errorf("seeded device %s auth failed: ok=%v p=%+v", rec.deviceID, ok, p))
					return
				}
				if _, _, ok := srv.authenticateRequest(badReq, false); ok {
					recordErr(fmt.Errorf("invalid token unexpectedly authenticated"))
					return
				}
			}
		}(w)
	}

	// 16 goroutines: continuously check IsMeshPeerTrusted + ipRateLimiter under load.
	lim := newIPRateLimiter(1000, time.Millisecond)
	for w := 0; w < trustWorkers; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			now := time.Now()
			for iter := 0; iter < 100; iter++ {
				pairedMu.RLock()
				rec := paired[(worker+iter)%len(paired)]
				pairedMu.RUnlock()
				if !h.IsMeshPeerTrusted(rec.peerID) {
					recordErr(fmt.Errorf("seeded peer %s unexpectedly untrusted", rec.peerID.ShortString()))
					return
				}
				if h.IsMeshPeerTrusted(unknownID.PeerID) {
					recordErr(fmt.Errorf("unknown peer unexpectedly trusted"))
					return
				}
				_ = lim.Allow(fmt.Sprintf("192.168.1.%d", (worker+iter)%64), now)
			}
		}(w)
	}

	if totalGoroutines != pairingWorkers+authWorkers+trustWorkers {
		t.Fatalf("goroutine count mismatch")
	}
	wg.Wait()
	if n := errCount.Load(); n > 0 {
		t.Fatalf("stress test encountered %d errors; first: %v", n, firstErr.Load())
	}
}
