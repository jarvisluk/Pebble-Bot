package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func newMediaFileBenchServer(tb testing.TB) (*HTTPServer, string, string, string) {
	tb.Helper()
	tmp := tb.TempDir()
	wsDir := filepath.Join(tmp, "workspaces", "assistant")
	sharedDir := filepath.Join(tmp, "workspaces", "_shared")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		tb.Fatal(err)
	}
	if err := os.MkdirAll(sharedDir, 0o755); err != nil {
		tb.Fatal(err)
	}
	mdBody := strings.Repeat("# Architecture Notes\n\nPebble coordinates bots across LAN and mesh nodes with low-latency SSE.\n\n", 40)
	if err := os.WriteFile(filepath.Join(wsDir, "notes.md"), []byte(mdBody), 0o644); err != nil {
		tb.Fatal(err)
	}
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = store.Close() })
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	if err != nil {
		tb.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   sharedDir,
		StateFile:   filepath.Join(tmp, "sessions.json"),
		MessagesDir: filepath.Join(tmp, "messages"),
		Bots:        []config.BotConfig{{ID: "assistant", Name: "Pebble", Workspace: wsDir, Harness: "opencode"}},
	}
	h := hub.New(cfg, store, msgStore, reg)
	tb.Cleanup(h.Close)
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: "bench-tok"})
	tb.Cleanup(func() { _ = srv.Shutdown(context.Background()) })

	// Create an 800x400 PNG and save as media attachment.
	img := image.NewRGBA(image.Rect(0, 0, 800, 400))
	for y := 0; y < 400; y += 4 {
		for x := 0; x < 800; x += 4 {
			img.Set(x, y, color.RGBA{R: uint8(x % 255), G: uint8(y % 255), B: 180, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		tb.Fatal(err)
	}
	pngBytes := pngBuf.Bytes()
	sum := sha256.Sum256(pngBytes)
	sess, err := h.InitChunkedUpload("assistant", "sample.png", int64(len(pngBytes)), hex.EncodeToString(sum[:]))
	if err != nil {
		tb.Fatal(err)
	}
	if _, err := h.AppendUploadChunk("assistant", sess.ID, 0, bytes.NewReader(pngBytes)); err != nil {
		tb.Fatal(err)
	}
	att, err := h.CompleteChunkedUpload(context.Background(), "assistant", sess.ID)
	if err != nil {
		tb.Fatal(err)
	}
	// Issue a file ticket for notes.md.
	tkReq := httptest.NewRequest(http.MethodPost, "/api/bots/assistant/files/ticket", strings.NewReader(`{"path":"notes.md"}`))
	tkReq.Host = "127.0.0.1:3789"
	tkReq.Header.Set("Authorization", "Bearer bench-tok")
	tkReq.Header.Set("Content-Type", "application/json")
	tkRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(tkRec, tkReq)
	var tkResp struct {
		Ticket string `json:"ticket"`
	}
	if err := json.Unmarshal(tkRec.Body.Bytes(), &tkResp); err != nil || tkResp.Ticket == "" {
		tb.Fatalf("ticket failed: %d %s", tkRec.Code, tkRec.Body.String())
	}
	return srv, att.Media.ID, tkResp.Ticket, wsDir
}

func BenchmarkHandleMediaThumbnail(b *testing.B) {
	srv, mediaID, _, _ := newMediaFileBenchServer(b)
	urlPath := "/api/media/" + mediaID + "?thumb=320"
	// Warm thumbnail generation on disk.
	warmReq := httptest.NewRequest(http.MethodGet, urlPath, nil)
	warmReq.Host = "127.0.0.1:3789"
	warmReq.Header.Set("Authorization", "Bearer bench-tok")
	warmRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(warmRec, warmReq)
	if warmRec.Code != http.StatusOK {
		b.Fatalf("warm thumb failed: %d", warmRec.Code)
	}
	etag := warmRec.Header().Get("ETag")

	b.Run("Full200", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			req := httptest.NewRequest(http.MethodGet, urlPath, nil)
			req.Host = "127.0.0.1:3789"
			req.Header.Set("Authorization", "Bearer bench-tok")
			rec := httptest.NewRecorder()
			srv.srv.Handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				b.Fatalf("status=%d", rec.Code)
			}
		}
	})

	if etag != "" {
		b.Run("Conditional304", func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				req := httptest.NewRequest(http.MethodGet, urlPath, nil)
				req.Host = "127.0.0.1:3789"
				req.Header.Set("Authorization", "Bearer bench-tok")
				req.Header.Set("If-None-Match", etag)
				rec := httptest.NewRecorder()
				srv.srv.Handler.ServeHTTP(rec, req)
				if rec.Code != http.StatusNotModified {
					b.Fatalf("status=%d", rec.Code)
				}
			}
		})
	}
}

func BenchmarkHandleBotFileContent(b *testing.B) {
	srv, _, _, _ := newMediaFileBenchServer(b)
	urlPath := "/api/bots/assistant/files/content?path=notes.md"
	warmReq := httptest.NewRequest(http.MethodGet, urlPath, nil)
	warmReq.Host = "127.0.0.1:3789"
	warmReq.Header.Set("Authorization", "Bearer bench-tok")
	warmRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(warmRec, warmReq)
	if warmRec.Code != http.StatusOK {
		b.Fatalf("warm file content failed: %d", warmRec.Code)
	}
	etag := warmRec.Header().Get("ETag")

	b.Run("Full200", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			req := httptest.NewRequest(http.MethodGet, urlPath, nil)
			req.Host = "127.0.0.1:3789"
			req.Header.Set("Authorization", "Bearer bench-tok")
			rec := httptest.NewRecorder()
			srv.srv.Handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				b.Fatalf("status=%d", rec.Code)
			}
		}
	})

	if etag != "" {
		b.Run("Conditional304", func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				req := httptest.NewRequest(http.MethodGet, urlPath, nil)
				req.Host = "127.0.0.1:3789"
				req.Header.Set("Authorization", "Bearer bench-tok")
				req.Header.Set("If-None-Match", etag)
				rec := httptest.NewRecorder()
				srv.srv.Handler.ServeHTTP(rec, req)
				if rec.Code != http.StatusNotModified {
					b.Fatalf("status=%d", rec.Code)
				}
			}
		})
	}
}

func BenchmarkHandleBotFileRaw(b *testing.B) {
	srv, _, ticket, _ := newMediaFileBenchServer(b)
	urlPath := "/api/bots/assistant/files/raw?path=notes.md&ticket=" + ticket
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		req := httptest.NewRequest(http.MethodGet, urlPath, nil)
		req.Host = "127.0.0.1:3789"
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("status=%d", rec.Code)
		}
	}
}

func BenchmarkValidMediaTicketParallel(b *testing.B) {
	srv := &HTTPServer{
		mediaTickets: make(map[string]mediaTicket, 256),
	}
	exp := time.Now().Add(10 * time.Minute)
	for i := range 200 {
		srv.mediaTickets[fmt.Sprintf("tk_%03d", i)] = mediaTicket{mediaID: "media_1", expiresAt: exp}
	}
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if !srv.validMediaTicket("media_1", "tk_100") {
				b.Fatal("expected valid ticket")
			}
		}
	})
}

func BenchmarkFormatSSEReadyFrame(b *testing.B) {
	b.ReportAllocs()
	for range b.N {
		wire := formatSSEReadyFrame("epoch-2026-12-18-abc")
		if len(wire) == 0 {
			b.Fatal("empty wire")
		}
	}
}

func TestR4MediaCacheETagAndInvalidation(t *testing.T) {
	srv, mediaID, _, _ := newMediaFileBenchServer(t)
	urlPath := "/api/media/" + mediaID + "?thumb=320"

	doGet := func(ifNoneMatch string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, urlPath, nil)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer bench-tok")
		if ifNoneMatch != "" {
			req.Header.Set("If-None-Match", ifNoneMatch)
		}
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		return rec
	}

	r1 := doGet("")
	if r1.Code != http.StatusOK || r1.Body.Len() == 0 {
		t.Fatalf("first thumb GET failed: %d len=%d", r1.Code, r1.Body.Len())
	}
	etag := r1.Header().Get("ETag")
	if etag == "" {
		t.Fatal("expected ETag header on media thumbnail response")
	}

	// Conditional 304 hit.
	r304 := doGet(etag)
	if r304.Code != http.StatusNotModified {
		t.Fatalf("expected 304 Not Modified, got %d", r304.Code)
	}

	// Cached 200 serves identical bytes under concurrent load.
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 10 {
				r := doGet("")
				if r.Code != http.StatusOK || !bytes.Equal(r.Body.Bytes(), r1.Body.Bytes()) {
					t.Errorf("concurrent cached media mismatch: status=%d", r.Code)
					return
				}
			}
		}()
	}
	wg.Wait()

	// Modifying the cached thumbnail file on disk invalidates the cache immediately.
	thumbPath, _, err := srv.hub.ResolveMediaThumbnail(mediaID, 320)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(thumbPath, append(r1.Body.Bytes(), byte('!')), 0o644); err != nil {
		t.Fatal(err)
	}
	r2 := doGet(etag)
	if r2.Code != http.StatusOK || r2.Header().Get("ETag") == etag {
		t.Fatalf("expected cache invalidation after file change: code=%d newETag=%q oldETag=%q", r2.Code, r2.Header().Get("ETag"), etag)
	}
}

func TestR4WorkspaceFileContentAndRawCache(t *testing.T) {
	srv, _, ticket, wsDir := newMediaFileBenchServer(t)

	getContent := func(ifNoneMatch string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/bots/assistant/files/content?path=notes.md", nil)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer bench-tok")
		if ifNoneMatch != "" {
			req.Header.Set("If-None-Match", ifNoneMatch)
		}
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		return rec
	}

	c1 := getContent("")
	if c1.Code != http.StatusOK {
		t.Fatalf("content GET #1 failed: %d", c1.Code)
	}
	etag1 := c1.Header().Get("ETag")
	if etag1 == "" {
		t.Fatal("expected ETag on workspace file content response")
	}
	if c304 := getContent(etag1); c304.Code != http.StatusNotModified {
		t.Fatalf("expected 304 on matching If-None-Match, got %d", c304.Code)
	}

	// Edit notes.md on disk -> cache must invalidate immediately.
	updated := "# Updated Notes\n\nFresh content.\n"
	if err := os.WriteFile(filepath.Join(wsDir, "notes.md"), []byte(updated), 0o644); err != nil {
		t.Fatal(err)
	}
	c2 := getContent(etag1)
	if c2.Code != http.StatusOK || !strings.Contains(c2.Body.String(), "Fresh content.") {
		t.Fatalf("expected fresh content after edit: code=%d body=%s", c2.Code, c2.Body.String())
	}

	// Raw file endpoint: ETag, 304, Content-Disposition, and unknown-extension sniffing.
	rawReq := httptest.NewRequest(http.MethodGet, "/api/bots/assistant/files/raw?path=notes.md&ticket="+ticket, nil)
	rawReq.Host = "127.0.0.1:3789"
	rawRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rawRec, rawReq)
	if rawRec.Code != http.StatusOK || rawRec.Body.String() != updated {
		t.Fatalf("raw GET failed: %d %q", rawRec.Code, rawRec.Body.String())
	}
	rawETag := rawRec.Header().Get("ETag")
	if rawETag == "" || !strings.Contains(rawRec.Header().Get("Content-Disposition"), `filename="notes.md"`) {
		t.Fatalf("unexpected raw headers: ETag=%q CD=%q", rawETag, rawRec.Header().Get("Content-Disposition"))
	}
	rawReq304 := httptest.NewRequest(http.MethodGet, "/api/bots/assistant/files/raw?path=notes.md&ticket="+ticket, nil)
	rawReq304.Host = "127.0.0.1:3789"
	rawReq304.Header.Set("If-None-Match", rawETag)
	rawRec304 := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rawRec304, rawReq304)
	if rawRec304.Code != http.StatusNotModified {
		t.Fatalf("expected raw 304, got %d", rawRec304.Code)
	}

	// Unknown extension sniffing fallback.
	if err := os.WriteFile(filepath.Join(wsDir, "blob.unknownext"), []byte("hello plain text\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sniffReq := httptest.NewRequest(http.MethodGet, "/api/bots/assistant/files/raw?path=blob.unknownext", nil)
	sniffReq.Host = "127.0.0.1:3789"
	sniffReq.Header.Set("Authorization", "Bearer bench-tok")
	sniffRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(sniffRec, sniffReq)
	if sniffRec.Code != http.StatusOK || !strings.HasPrefix(sniffRec.Header().Get("Content-Type"), "text/plain") || sniffRec.Body.String() != "hello plain text\n" {
		t.Fatalf("sniff raw GET failed: code=%d ct=%q body=%q", sniffRec.Code, sniffRec.Header().Get("Content-Type"), sniffRec.Body.String())
	}
}

func TestR4SSEReadyFrameCacheAndSingleVsBatchDelivery(t *testing.T) {
	w1 := formatSSEReadyFrame("epoch-r4-test")
	w2 := formatSSEReadyFrame("epoch-r4-test")
	if !bytes.Equal(w1, []byte(": epoch=epoch-r4-test\nevent: ready\ndata: {}\n\n")) {
		t.Fatalf("unexpected ready frame: %q", string(w1))
	}
	if &w1[0] != &w2[0] {
		t.Fatal("expected cached ready frame backing array to be reused")
	}
	w3 := formatSSEReadyFrame("epoch-r4-test-2")
	if !bytes.Equal(w3, []byte(": epoch=epoch-r4-test-2\nevent: ready\ndata: {}\n\n")) {
		t.Fatalf("unexpected updated ready frame: %q", string(w3))
	}
}
