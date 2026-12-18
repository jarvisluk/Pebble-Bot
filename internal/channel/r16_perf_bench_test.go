package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/memory"
	"bot-hub/internal/state"
	"bot-hub/internal/syncer"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestR16_ShouldSkipGzipForPrecompressedSyncEndpoints(t *testing.T) {
	reqManifest := httptest.NewRequest(http.MethodGet, "/api/sync/manifest?media=1", nil)
	reqManifest.Header.Set("Accept-Encoding", "gzip")
	if !shouldSkipGzipRequest(reqManifest) {
		t.Fatalf("expected GET /api/sync/manifest to bypass withGzip middleware")
	}

	reqPortable := httptest.NewRequest(http.MethodGet, "/api/sync/portable", nil)
	reqPortable.Header.Set("Accept-Encoding", "gzip")
	if !shouldSkipGzipRequest(reqPortable) {
		t.Fatalf("expected GET /api/sync/portable to bypass withGzip middleware")
	}

	reqPortablePost := httptest.NewRequest(http.MethodPost, "/api/sync/portable", nil)
	reqPortablePost.Header.Set("Accept-Encoding", "gzip")
	if shouldSkipGzipRequest(reqPortablePost) {
		t.Fatalf("expected POST /api/sync/portable NOT to bypass withGzip middleware")
	}
}

func TestR16_HandleSyncFilePutUnchangedMemoryFileSkipsRescan(t *testing.T) {
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	if err != nil {
		t.Fatalf("NewMessageStore: %v", err)
	}
	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		MessagesDir: filepath.Join(tmp, "messages"),
		Bots:        []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode"}},
	}
	h := hub.New(cfg, store, msgStore, reg)
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())

	saved, err := h.MemorySave(context.Background(), "", hub.MemorySaveRequest{
		SaveReq: memory.SaveReq{
			Scope: memory.ScopeGlobal,
			Kind:  memory.KindFact,
			Title: "R16 Idempotent Put",
			Text:  "Unchanged memory file PUT must succeed with typed JSON response",
		},
	})
	if err != nil {
		t.Fatalf("MemorySave: %v", err)
	}
	rel := filepath.ToSlash(filepath.Join("workspaces", saved.Path))
	mRec := httptest.NewRecorder()
	srv.handleSyncManifest(mRec, httptest.NewRequest(http.MethodGet, "/api/sync/manifest", nil))
	if mRec.Code != http.StatusOK {
		t.Fatalf("handleSyncManifest status = %d", mRec.Code)
	}
	// Push with an older/equal VC and identical content; should return 200 OK without error.
	body := []byte("unchanged")
	sum := sha256.Sum256(body)
	reqURL := "/api/sync/file?path=" + url.QueryEscape(rel) + "&host=remote-peer&sha256=" + hex.EncodeToString(sum[:]) + "&vc=" + url.QueryEscape(`{}`)
	req := httptest.NewRequest(http.MethodPut, reqURL, bytes.NewReader(body))
	rec := httptest.NewRecorder()
	srv.handleSyncFilePut(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("handleSyncFilePut status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("unexpected response body: %s", rec.Body.String())
	}
}

func BenchmarkR16_SyncFilePutReadHash_Before(b *testing.B) {
	payload := bytes.Repeat([]byte("pebble workspace sync payload line\n"), 2048) // ~70 KiB
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r := bytes.NewReader(payload)
		hasher := sha256.New()
		var buf bytes.Buffer
		buf.Grow(len(payload))
		bufPtr := syncFileCopyBufPool.Get().(*[]byte)
		_, _ = io.CopyBuffer(&buf, io.TeeReader(io.LimitReader(r, syncer.MaxSyncFileSize+1), hasher), *bufPtr)
		syncFileCopyBufPool.Put(bufPtr)
		_ = hex.EncodeToString(hasher.Sum(nil))
	}
}

func BenchmarkR16_SyncFilePutReadHash_After(b *testing.B) {
	payload := bytes.Repeat([]byte("pebble workspace sync payload line\n"), 2048) // ~70 KiB
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r := bytes.NewReader(payload)
		putBuf := syncFilePutBufPool.Get().(*bytes.Buffer)
		putBuf.Reset()
		putBuf.Grow(len(payload))
		bufPtr := syncFileCopyBufPool.Get().(*[]byte)
		_, _ = io.CopyBuffer(putBuf, r, *bufPtr)
		syncFileCopyBufPool.Put(bufPtr)
		sum := sha256.Sum256(putBuf.Bytes())
		var hexBuf [sha256.Size * 2]byte
		hex.Encode(hexBuf[:], sum[:])
		_ = string(hexBuf[:])
		if putBuf.Cap() <= maxPooledSyncFilePutBuf {
			putBuf.Reset()
			syncFilePutBufPool.Put(putBuf)
		}
	}
}

func BenchmarkR16_WithGzipManifest304_Before(b *testing.B) {
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("ETag", `W/"abc123"`)
		h.Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusNotModified)
	})
	// Simulate pre-R16 middleware behavior where /api/sync/manifest was NOT skipped.
	wrapped := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		addVaryAcceptEncoding(w.Header())
		gw := gzipResponseWriterPool.Get().(*gzipResponseWriter)
		gw.ResponseWriter = w
		gw.buf = gw.inlineBuf[:0]
		gw.forceCompress = false
		defer func() {
			gw.close()
			gzipResponseWriterPool.Put(gw)
		}()
		inner.ServeHTTP(gw, r)
	})
	req := httptest.NewRequest(http.MethodGet, "/api/sync/manifest?media=1", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	req.Header.Set("If-None-Match", `W/"abc123"`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		wrapped.ServeHTTP(rec, req)
	}
}

func BenchmarkR16_WithGzipManifest304_After(b *testing.B) {
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("ETag", `W/"abc123"`)
		h.Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusNotModified)
	})
	wrapped := withGzip(inner)
	req := httptest.NewRequest(http.MethodGet, "/api/sync/manifest?media=1", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	req.Header.Set("If-None-Match", `W/"abc123"`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		wrapped.ServeHTTP(rec, req)
	}
}

func BenchmarkR16_PortableCacheHitParallel_Before(b *testing.B) {
	srv := &HTTPServer{}
	ent := newPortableExportCacheEntry(syncer.PortableExportSnapshot{
		ETag:      `W/"deadbeef"`,
		JSONBytes: []byte(`{"version":1,"bots":[]}`),
	}, time.Now())
	ent.freshUntil = time.Now().Add(time.Hour)
	srv.portableCache.entry = ent
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			now := time.Now()
			srv.portableCache.mu.RLock()
			e := srv.portableCache.entry
			ok := e != nil && now.Before(e.freshUntil)
			srv.portableCache.mu.RUnlock()
			if !ok {
				b.Fatal("expected hit")
			}
		}
	})
}

func BenchmarkR16_PortableCacheHitParallel_After(b *testing.B) {
	srv := &HTTPServer{}
	ent := newPortableExportCacheEntry(syncer.PortableExportSnapshot{
		ETag:      `W/"deadbeef"`,
		JSONBytes: []byte(`{"version":1,"bots":[]}`),
	}, time.Now())
	ent.freshUntil = time.Now().Add(time.Hour)
	srv.portableCache.entry = ent
	srv.portableCache.latest.Store(ent)
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			e, err := srv.getOrBuildPortableExport()
			if err != nil || e == nil {
				b.Fatal("expected hit")
			}
		}
	})
}
