package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bot-hub/internal/syncer"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestSyncManifestHotPath200And304AndGzipAndInvalidation(t *testing.T) {
	t.Parallel()
	srv, h := newTestServer(t, `{
		"http":{"apiToken":"sync-tok"},
		"bots":[{"id":"alpha","name":"Alpha"}]
	}`)
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })

	root := h.Config().ProjectRoot
	wsDir := filepath.Join(root, "workspaces", "alpha")
	tbMust(t, os.MkdirAll(wsDir, 0o755))
	for i := 0; i < 40; i++ {
		tbMust(t, os.WriteFile(filepath.Join(wsDir, fmt.Sprintf("f-%02d.md", i)), []byte("hello manifest content"), 0o644))
	}

	doManifest := func(ifNoneMatch string, gzipOK bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/sync/manifest?media=1", nil)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer sync-tok")
		if ifNoneMatch != "" {
			req.Header.Set("If-None-Match", ifNoneMatch)
		}
		if gzipOK {
			req.Header.Set("Accept-Encoding", "gzip")
		}
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		return rec
	}

	// 1. Cold 200 raw JSON.
	rec1 := doManifest("", false)
	if rec1.Code != http.StatusOK {
		t.Fatalf("cold GET /api/sync/manifest = %d: %s", rec1.Code, rec1.Body.String())
	}
	etag1 := rec1.Header().Get("ETag")
	if etag1 == "" {
		t.Fatalf("expected non-empty ETag")
	}
	var m1 syncer.Manifest
	tbMust(t, json.Unmarshal(rec1.Body.Bytes(), &m1))
	baseCount := len(m1.Files)
	if baseCount < 40 {
		t.Fatalf("expected at least 40 files, got %d", baseCount)
	}

	// 2. Warm 200 pre-compressed gzip.
	recGz := doManifest("", true)
	if recGz.Code != http.StatusOK || recGz.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("expected gzip 200, got status=%d ce=%q", recGz.Code, recGz.Header().Get("Content-Encoding"))
	}
	gr, err := gzip.NewReader(bytes.NewReader(recGz.Body.Bytes()))
	tbMust(t, err)
	rawFromGz, err := io.ReadAll(gr)
	tbMust(t, gr.Close())
	tbMust(t, err)
	if !bytes.Equal(rawFromGz, rec1.Body.Bytes()) {
		t.Fatalf("gzip decoded manifest differs from raw JSON")
	}

	// 3. Warm 304 Not Modified (concurrently under -race).
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec304 := doManifest(etag1, true)
			if rec304.Code != http.StatusNotModified || rec304.Body.Len() != 0 {
				t.Errorf("expected 304 empty body, got status=%d len=%d", rec304.Code, rec304.Body.Len())
			}
		}()
	}
	wg.Wait()

	// 4. Local PUT /api/sync/file immediately invalidates manifest cache and changes ETag.
	payload := []byte("brand new synced file")
	sum := sha256.Sum256(payload)
	putReq := httptest.NewRequest(
		http.MethodPut,
		"/api/sync/file?path=workspaces/alpha/new.md&host=peer-b&sha256="+hex.EncodeToString(sum[:]),
		bytes.NewReader(payload),
	)
	putReq.Host = "127.0.0.1:3789"
	putReq.Header.Set("Authorization", "Bearer sync-tok")
	putRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/sync/file = %d: %s", putRec.Code, putRec.Body.String())
	}

	recAfter := doManifest(etag1, false)
	if recAfter.Code != http.StatusOK {
		t.Fatalf("expected 200 after PUT invalidation, got %d", recAfter.Code)
	}
	if recAfter.Header().Get("ETag") == etag1 {
		t.Fatalf("expected new ETag after PUT invalidation")
	}
	var m2 syncer.Manifest
	tbMust(t, json.Unmarshal(recAfter.Body.Bytes(), &m2))
	if len(m2.Files) != baseCount+1 {
		t.Fatalf("expected %d files after PUT, got %d", baseCount+1, len(m2.Files))
	}
}

func TestSyncPortableHotPathETag304AndContentHashDedup(t *testing.T) {
	t.Parallel()
	srv, _ := newTestServer(t, `{
		"http":{"apiToken":"sync-tok"},
		"bots":[{"id":"alpha","name":"Alpha"}]
	}`)
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })

	// 1. GET /api/sync/portable returns ETag and supports 304 Not Modified.
	req1 := httptest.NewRequest(http.MethodGet, "/api/sync/portable", nil)
	req1.Host = "127.0.0.1:3789"
	req1.Header.Set("Authorization", "Bearer sync-tok")
	rec1 := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("GET /api/sync/portable = %d: %s", rec1.Code, rec1.Body.String())
	}
	etag := rec1.Header().Get("ETag")
	if etag == "" {
		t.Fatalf("expected ETag on GET /api/sync/portable")
	}

	req304 := httptest.NewRequest(http.MethodGet, "/api/sync/portable", nil)
	req304.Host = "127.0.0.1:3789"
	req304.Header.Set("Authorization", "Bearer sync-tok")
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec304, req304)
	if rec304.Code != http.StatusNotModified || rec304.Body.Len() != 0 {
		t.Fatalf("expected 304 empty body on GET /api/sync/portable, got %d len=%d", rec304.Code, rec304.Body.Len())
	}

	// 2. POST /api/sync/portable deduplicates by ContentHash even when UpdatedAt changes.
	var bundle config.PortableBundle
	tbMust(t, json.Unmarshal(rec1.Body.Bytes(), &bundle))
	bundle.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	body1, err := json.Marshal(bundle)
	tbMust(t, err)

	postPortable := func(raw []byte) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/sync/portable", bytes.NewReader(raw))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer sync-tok")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		return rec
	}
	p1 := postPortable(body1)
	if p1.Code != http.StatusOK {
		t.Fatalf("first POST /api/sync/portable = %d: %s", p1.Code, p1.Body.String())
	}
	// Change UpdatedAt (so rawBody FNV hash differs), keep ContentHash identical.
	bundle.UpdatedAt = time.Now().UTC().Add(5 * time.Second).Format(time.RFC3339)
	body2, err := json.Marshal(bundle)
	tbMust(t, err)
	p2 := postPortable(body2)
	if p2.Code != http.StatusOK {
		t.Fatalf("second POST /api/sync/portable = %d: %s", p2.Code, p2.Body.String())
	}
	var resp struct {
		OK      bool `json:"ok"`
		Changed bool `json:"changed"`
	}
	tbMust(t, json.Unmarshal(p2.Body.Bytes(), &resp))
	if !resp.OK || resp.Changed {
		t.Fatalf("expected unchanged fast-path response, got %+v", resp)
	}
}

func TestSyncFileGetETag304(t *testing.T) {
	t.Parallel()
	srv, h := newTestServer(t, `{
		"http":{"apiToken":"sync-tok"},
		"bots":[{"id":"alpha","name":"Alpha"}]
	}`)
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })

	abs := filepath.Join(h.Config().ProjectRoot, "workspaces", "alpha", "hello.txt")
	tbMust(t, os.MkdirAll(filepath.Dir(abs), 0o755))
	tbMust(t, os.WriteFile(abs, []byte("hello sync file"), 0o644))

	req1 := httptest.NewRequest(http.MethodGet, "/api/sync/file?path=workspaces/alpha/hello.txt", nil)
	req1.Host = "127.0.0.1:3789"
	req1.Header.Set("Authorization", "Bearer sync-tok")
	rec1 := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK || rec1.Body.String() != "hello sync file" {
		t.Fatalf("GET /api/sync/file = %d %q", rec1.Code, rec1.Body.String())
	}
	etag := rec1.Header().Get("ETag")
	if etag == "" {
		t.Fatalf("expected ETag on GET /api/sync/file")
	}

	req2 := httptest.NewRequest(http.MethodGet, "/api/sync/file?path=workspaces/alpha/hello.txt", nil)
	req2.Host = "127.0.0.1:3789"
	req2.Header.Set("Authorization", "Bearer sync-tok")
	req2.Header.Set("If-None-Match", etag)
	rec2 := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusNotModified || rec2.Body.Len() != 0 {
		t.Fatalf("expected 304 on GET /api/sync/file, got %d len=%d", rec2.Code, rec2.Body.Len())
	}
}

func setupSyncHotpathBenchServer(b *testing.B, fileCount int) (*HTTPServer, *hub.Hub) {
	b.Helper()
	tmp := b.TempDir()
	rawCfg := `{"http":{"apiToken":"bench-tok"},"bots":[{"id":"alpha","name":"Alpha","workspace":"./workspaces/alpha","harness":"opencode"}]}`
	cfgPath := filepath.Join(tmp, "bots.json")
	if err := os.WriteFile(cfgPath, []byte(rawCfg), 0o600); err != nil {
		b.Fatal(err)
	}
	cfg, _, err := config.Load(tmp, cfgPath)
	if err != nil {
		b.Fatal(err)
	}
	st, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	_ = st.GetOrCreateHostID("bench-host")
	msgStore, _ := state.NewMessageStore(filepath.Join(tmp, "messages"))
	reg := harness.NewRegistry()
	reg.Register(echoSyncHarness{kind: "opencode"})
	h := hub.New(cfg, st, msgStore, reg)
	b.Cleanup(func() { h.Close() })
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "bench-tok"})
	b.Cleanup(func() { _ = srv.Shutdown(context.Background()) })

	payload := bytes.Repeat([]byte("bench-workspace-file-content\n"), 64)
	for i := 0; i < fileCount; i++ {
		dir := filepath.Join(tmp, "workspaces", "alpha", fmt.Sprintf("sub-%d", i%10))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("doc-%04d.md", i)), payload, 0o644); err != nil {
			b.Fatal(err)
		}
	}
	return srv, h
}

func BenchmarkHTTP_SyncManifest_Cold_500Files(b *testing.B) {
	srv, _ := setupSyncHotpathBenchServer(b, 500)
	// Warm SQLite sync_files once.
	req0 := httptest.NewRequest(http.MethodGet, "/api/sync/manifest?media=1", nil)
	req0.Host = "127.0.0.1:3789"
	req0.Header.Set("Authorization", "Bearer bench-tok")
	srv.srv.Handler.ServeHTTP(httptest.NewRecorder(), req0)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		srv.syncService().InvalidateManifestCache()
		req := httptest.NewRequest(http.MethodGet, "/api/sync/manifest?media=1", nil)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer bench-tok")
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("status=%d", rec.Code)
		}
	}
}

func BenchmarkHTTP_SyncManifest_304_Warm_500Files(b *testing.B) {
	srv, _ := setupSyncHotpathBenchServer(b, 500)
	req0 := httptest.NewRequest(http.MethodGet, "/api/sync/manifest?media=1", nil)
	req0.Host = "127.0.0.1:3789"
	req0.Header.Set("Authorization", "Bearer bench-tok")
	rec0 := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec0, req0)
	etag := rec0.Header().Get("ETag")

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/sync/manifest?media=1", nil)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer bench-tok")
		req.Header.Set("If-None-Match", etag)
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotModified {
			b.Fatalf("status=%d", rec.Code)
		}
	}
}

func BenchmarkHTTP_SyncManifest_200_Warm_500Files(b *testing.B) {
	srv, _ := setupSyncHotpathBenchServer(b, 500)
	req0 := httptest.NewRequest(http.MethodGet, "/api/sync/manifest?media=1", nil)
	req0.Host = "127.0.0.1:3789"
	req0.Header.Set("Authorization", "Bearer bench-tok")
	srv.srv.Handler.ServeHTTP(httptest.NewRecorder(), req0)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/sync/manifest?media=1", nil)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer bench-tok")
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("status=%d", rec.Code)
		}
	}
}

func BenchmarkHTTP_SyncManifest_200Gzip_Warm_500Files(b *testing.B) {
	srv, _ := setupSyncHotpathBenchServer(b, 500)
	req0 := httptest.NewRequest(http.MethodGet, "/api/sync/manifest?media=1", nil)
	req0.Host = "127.0.0.1:3789"
	req0.Header.Set("Authorization", "Bearer bench-tok")
	req0.Header.Set("Accept-Encoding", "gzip")
	srv.srv.Handler.ServeHTTP(httptest.NewRecorder(), req0)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/sync/manifest?media=1", nil)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer bench-tok")
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != "gzip" {
			b.Fatalf("status=%d ce=%q", rec.Code, rec.Header().Get("Content-Encoding"))
		}
	}
}

func BenchmarkHTTP_SyncManifest_Concurrent304_500Files(b *testing.B) {
	srv, _ := setupSyncHotpathBenchServer(b, 500)
	req0 := httptest.NewRequest(http.MethodGet, "/api/sync/manifest?media=1", nil)
	req0.Host = "127.0.0.1:3789"
	req0.Header.Set("Authorization", "Bearer bench-tok")
	rec0 := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec0, req0)
	etag := rec0.Header().Get("ETag")

	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			req := httptest.NewRequest(http.MethodGet, "/api/sync/manifest?media=1", nil)
			req.Host = "127.0.0.1:3789"
			req.Header.Set("Authorization", "Bearer bench-tok")
			req.Header.Set("If-None-Match", etag)
			rec := httptest.NewRecorder()
			srv.srv.Handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotModified {
				b.Errorf("status=%d", rec.Code)
				return
			}
		}
	})
}

func BenchmarkHTTP_SyncPortablePost_UnchangedContentHash(b *testing.B) {
	srv, _ := setupSyncHotpathBenchServer(b, 5)
	req0 := httptest.NewRequest(http.MethodGet, "/api/sync/portable", nil)
	req0.Host = "127.0.0.1:3789"
	req0.Header.Set("Authorization", "Bearer bench-tok")
	rec0 := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec0, req0)

	var bundle config.PortableBundle
	if err := json.Unmarshal(rec0.Body.Bytes(), &bundle); err != nil {
		b.Fatal(err)
	}
	// Seed first apply.
	raw1, _ := json.Marshal(bundle)
	p0 := httptest.NewRequest(http.MethodPost, "/api/sync/portable", bytes.NewReader(raw1))
	p0.Host = "127.0.0.1:3789"
	p0.Header.Set("Authorization", "Bearer bench-tok")
	srv.srv.Handler.ServeHTTP(httptest.NewRecorder(), p0)

	// Prepare a payload with different UpdatedAt (defeats rawBody FNV) but same ContentHash.
	bundle.UpdatedAt = time.Now().UTC().Add(time.Minute).Format(time.RFC3339)
	raw2, _ := json.Marshal(bundle)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/sync/portable", bytes.NewReader(raw2))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer bench-tok")
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("status=%d", rec.Code)
		}
	}
}
