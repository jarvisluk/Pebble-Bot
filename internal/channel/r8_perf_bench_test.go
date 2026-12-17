package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func setupR8BenchServer(b testing.TB, cfgJSON string) (*HTTPServer, *hub.Hub) {
	b.Helper()
	tmp := b.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	if err := os.WriteFile(cfgPath, []byte(cfgJSON), 0o600); err != nil {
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
	_ = st.GetOrCreateHostID("r8-bench-host")
	msgStore, _ := state.NewMessageStore(filepath.Join(tmp, "messages"))
	reg := harness.NewRegistry()
	reg.Register(echoSyncHarness{kind: "opencode"})
	h := hub.New(cfg, st, msgStore, reg)
	b.Cleanup(func() { h.Close() })
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "r8-bench-tok"})
	b.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	return srv, h
}

func buildR8PortableBenchConfigJSON(numBots, numProjects int) string {
	var b strings.Builder
	b.WriteString(`{"http":{"apiToken":"r8-bench-tok"},"bots":[`)
	for i := 0; i < numBots; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"id":"bot-%02d","name":"Bot %02d","harness":"opencode","model":"claude-opus-4.6","systemPrompt":"You are specialist bot %02d handling production engineering and cluster coordination tasks."}`, i, i, i)
	}
	b.WriteString(`],"projects":[`)
	for i := 0; i < numProjects; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"id":"proj-%02d","name":"Project %02d","defaultBranch":"main","repoUrl":"https://github.com/example/proj-%02d.git"}`, i, i, i)
	}
	b.WriteString(`]}`)
	return b.String()
}

func BenchmarkR8_SyncPortableGet_200(b *testing.B) {
	srv, _ := setupR8BenchServer(b, buildR8PortableBenchConfigJSON(25, 10))

	req0 := httptest.NewRequest(http.MethodGet, "/api/sync/portable", nil)
	req0.Host = "127.0.0.1:3789"
	req0.Header.Set("Authorization", "Bearer r8-bench-tok")
	rec0 := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec0, req0)
	if rec0.Code != http.StatusOK {
		b.Fatalf("GET /api/sync/portable = %d: %s", rec0.Code, rec0.Body.String())
	}

	b.ReportAllocs()
	b.SetBytes(int64(rec0.Body.Len()))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/sync/portable", nil)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer r8-bench-tok")
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("GET /api/sync/portable = %d", rec.Code)
		}
	}
}

func BenchmarkR8_SyncPortableGet_200Gzip(b *testing.B) {
	srv, _ := setupR8BenchServer(b, buildR8PortableBenchConfigJSON(25, 10))

	req0 := httptest.NewRequest(http.MethodGet, "/api/sync/portable", nil)
	req0.Host = "127.0.0.1:3789"
	req0.Header.Set("Authorization", "Bearer r8-bench-tok")
	req0.Header.Set("Accept-Encoding", "gzip")
	rec0 := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec0, req0)
	if rec0.Code != http.StatusOK {
		b.Fatalf("GET /api/sync/portable gzip = %d: %s", rec0.Code, rec0.Body.String())
	}

	b.ReportAllocs()
	b.SetBytes(int64(rec0.Body.Len()))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/sync/portable", nil)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer r8-bench-tok")
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("GET /api/sync/portable gzip = %d", rec.Code)
		}
	}
}

func BenchmarkR8_SyncPortableGet_304(b *testing.B) {
	srv, _ := setupR8BenchServer(b, buildR8PortableBenchConfigJSON(25, 10))

	req0 := httptest.NewRequest(http.MethodGet, "/api/sync/portable", nil)
	req0.Host = "127.0.0.1:3789"
	req0.Header.Set("Authorization", "Bearer r8-bench-tok")
	rec0 := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec0, req0)
	if rec0.Code != http.StatusOK {
		b.Fatalf("GET /api/sync/portable = %d", rec0.Code)
	}
	etag := rec0.Header().Get("ETag")
	if etag == "" {
		b.Fatal("expected ETag")
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/sync/portable", nil)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer r8-bench-tok")
		req.Header.Set("If-None-Match", etag)
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotModified {
			b.Fatalf("expected 304, got %d", rec.Code)
		}
	}
}

func BenchmarkR8_SyncPortablePost_SameContentHashNewTimestamp(b *testing.B) {
	srv, _ := setupR8BenchServer(b, buildR8PortableBenchConfigJSON(25, 10))

	req0 := httptest.NewRequest(http.MethodGet, "/api/sync/portable", nil)
	req0.Host = "127.0.0.1:3789"
	req0.Header.Set("Authorization", "Bearer r8-bench-tok")
	rec0 := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec0, req0)
	if rec0.Code != http.StatusOK {
		b.Fatalf("GET /api/sync/portable = %d", rec0.Code)
	}
	var bundle config.PortableBundle
	if err := json.Unmarshal(rec0.Body.Bytes(), &bundle); err != nil {
		b.Fatal(err)
	}
	raw0, err := json.Marshal(bundle)
	if err != nil {
		b.Fatal(err)
	}
	// Seed contentHash in applied hashes.
	seedReq := httptest.NewRequest(http.MethodPost, "/api/sync/portable", bytes.NewReader(raw0))
	seedReq.Host = "127.0.0.1:3789"
	seedReq.Header.Set("Authorization", "Bearer r8-bench-tok")
	seedRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(seedRec, seedReq)
	if seedRec.Code != http.StatusOK {
		b.Fatalf("seed POST /api/sync/portable = %d: %s", seedRec.Code, seedRec.Body.String())
	}

	// Pre-build 256 payloads with distinct UpdatedAt (so rawBody FNV hash misses)
	// but identical ContentHash (exercising the contentHash dedup path).
	payloads := make([][]byte, 256)
	baseTime := time.Date(2026, 12, 18, 5, 0, 0, 0, time.UTC)
	for i := range payloads {
		bundle.UpdatedAt = baseTime.Add(time.Duration(i+1) * time.Second).Format(time.RFC3339Nano)
		raw, merr := json.Marshal(bundle)
		if merr != nil {
			b.Fatal(merr)
		}
		payloads[i] = raw
	}

	b.ReportAllocs()
	b.SetBytes(int64(len(payloads[0])))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		raw := payloads[i%len(payloads)]
		req := httptest.NewRequest(http.MethodPost, "/api/sync/portable", bytes.NewReader(raw))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer r8-bench-tok")
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("POST /api/sync/portable = %d", rec.Code)
		}
	}
}

func BenchmarkR8_PeerDesktopFrame_FreshJSONEncode(b *testing.B) {
	b64 := strings.Repeat("QUFBQUFBQUFBQUFB", 8192) // 128KB base64 JPEG
	fr := desktop.FrameResult{
		JPEGBase64:    b64,
		ImageWidth:    1440,
		ImageHeight:   900,
		LogicalWidth:  1440,
		LogicalHeight: 900,
		Backend:       "sck-active-jpeg",
		Timestamp:     1760000000000,
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(b64)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		f := newCachedDesktopFrameFromResult(fr, int64(i+1))
		out, err := f.jsonPayload()
		if err != nil || len(out) == 0 {
			b.Fatalf("jsonPayload err=%v len=%d", err, len(out))
		}
	}
}

func BenchmarkR8_Middleware_MetaAPI(b *testing.B) {
	srv, _ := setupR8BenchServer(b, `{"http":{"apiToken":"r8-bench-tok"},"bots":[{"id":"alpha","name":"Alpha"}]}`)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/meta", nil)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer r8-bench-tok")
		req.Header.Set("Accept", "application/json, text/plain, */*")
		req.Header.Set("Accept-Encoding", "gzip, deflate")
		req.Header.Set("Connection", "keep-alive")
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("GET /api/meta = %d", rec.Code)
		}
	}
}

func BenchmarkR8_WriteJSONWithETag(b *testing.B) {
	type item struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Status string `json:"status"`
	}
	payload := map[string]any{
		"items": make([]item, 32),
	}
	for i := 0; i < 32; i++ {
		payload["items"].([]item)[i] = item{
			ID:     fmt.Sprintf("item-%02d", i),
			Name:   fmt.Sprintf("Item %02d", i),
			Status: "ready",
		}
	}
	req := httptest.NewRequest(http.MethodGet, "/api/bootstrap", nil)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		writeJSONWithETag(rec, req, payload)
		if rec.Code != http.StatusOK {
			b.Fatalf("status = %d", rec.Code)
		}
	}
}

func TestR8_PortableExportCacheInvalidationAndGzip(t *testing.T) {
	t.Parallel()
	srv, _ := setupR8BenchServer(t, buildR8PortableBenchConfigJSON(5, 2))

	doGet := func(hdrs map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/sync/portable", nil)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer r8-bench-tok")
		for k, v := range hdrs {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		return rec
	}

	rec1 := doGet(nil)
	if rec1.Code != http.StatusOK {
		t.Fatalf("GET /api/sync/portable = %d: %s", rec1.Code, rec1.Body.String())
	}
	etag1 := rec1.Header().Get("ETag")
	if etag1 == "" {
		t.Fatal("expected ETag")
	}

	// Gzip response must decompress to identical JSON.
	recGz := doGet(map[string]string{"Accept-Encoding": "gzip"})
	if recGz.Code != http.StatusOK || recGz.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("expected 200 gzip, got code=%d enc=%q", recGz.Code, recGz.Header().Get("Content-Encoding"))
	}
	gr, err := gzip.NewReader(bytes.NewReader(recGz.Body.Bytes()))
	if err != nil {
		t.Fatalf("gzip.NewReader: %v", err)
	}
	unzipped, err := io.ReadAll(gr)
	_ = gr.Close()
	if err != nil {
		t.Fatalf("gunzip: %v", err)
	}
	if !bytes.Equal(unzipped, rec1.Body.Bytes()) {
		t.Fatalf("gzipped portable payload mismatch: len got=%d want=%d", len(unzipped), rec1.Body.Len())
	}

	// If-None-Match must return 304.
	rec304 := doGet(map[string]string{"If-None-Match": etag1})
	if rec304.Code != http.StatusNotModified || rec304.Body.Len() != 0 {
		t.Fatalf("expected 304 empty body, got %d len=%d", rec304.Code, rec304.Body.Len())
	}

	// Mutate via POST /api/sync/portable (add a new bot) -> cache must invalidate immediately.
	var bundle config.PortableBundle
	if err := json.Unmarshal(rec1.Body.Bytes(), &bundle); err != nil {
		t.Fatal(err)
	}
	harnessName := "opencode"
	bundle.Bots = append(bundle.Bots, config.PortableBotConfig{ID: "bot-new", Name: "Bot New", Harness: &harnessName})
	bundle.ContentHash = ""
	rawMut, err := json.Marshal(bundle)
	if err != nil {
		t.Fatal(err)
	}
	postReq := httptest.NewRequest(http.MethodPost, "/api/sync/portable", bytes.NewReader(rawMut))
	postReq.Host = "127.0.0.1:3789"
	postReq.Header.Set("Authorization", "Bearer r8-bench-tok")
	postRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(postRec, postReq)
	if postRec.Code != http.StatusOK {
		t.Fatalf("POST /api/sync/portable = %d: %s", postRec.Code, postRec.Body.String())
	}

	rec2 := doGet(nil)
	if rec2.Code != http.StatusOK {
		t.Fatalf("GET after mutation = %d", rec2.Code)
	}
	if rec2.Header().Get("ETag") == etag1 {
		t.Fatalf("expected new ETag after mutation, still got %q", etag1)
	}
	if !strings.Contains(rec2.Body.String(), `"bot-new"`) {
		t.Fatalf("expected new bot in portable export after cache invalidation")
	}
}

func TestR8_ExtractTopLevelJSONStringField(t *testing.T) {
	t.Parallel()
	// Nested "contentHash" inside bots array must be skipped; top-level matched.
	doc := []byte(`{"version":1,"bots":[{"id":"a","contentHash":"nested-wrong","note":"escaped \"quote\" } ]"}],"contentHash":"top-level-ok","updatedAt":"2026-12-18T00:00:00Z"}`)
	got, ok := extractTopLevelJSONStringField(doc, "contentHash")
	if !ok || got != "top-level-ok" {
		t.Fatalf("got (%q, %v), want (top-level-ok, true)", got, ok)
	}

	// Malformed JSON must still be rejected with 400 by POST /api/sync/portable.
	srv, _ := setupR8BenchServer(t, buildR8PortableBenchConfigJSON(1, 0))
	req := httptest.NewRequest(http.MethodPost, "/api/sync/portable", strings.NewReader(`{"contentHash":"abc", invalid`))
	req.Host = "127.0.0.1:3789"
	req.Header.Set("Authorization", "Bearer r8-bench-tok")
	rec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for malformed JSON, got %d", rec.Code)
	}
}

func TestR8_FrameResultFastJSONEquivalenceAndETag304(t *testing.T) {
	t.Parallel()
	rawJPEG := []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 0x4a, 0x46, 0x49, 0x46}
	b64 := base64.StdEncoding.EncodeToString(rawJPEG)
	fr := desktop.FrameResult{
		JPEGBase64:    b64,
		ImageWidth:    1440,
		ImageHeight:   900,
		LogicalX:      0,
		LogicalY:      25.5,
		LogicalWidth:  1440,
		LogicalHeight: 900,
		Backend:       "sck-active-jpeg",
		Timestamp:     1760000000123,
	}
	want, err := json.Marshal(fr)
	if err != nil {
		t.Fatal(err)
	}
	got1, err := marshalFrameResultJSON(fr, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got1, want) {
		t.Fatalf("marshalFrameResultJSON(b64) mismatch:\ngot:  %s\nwant: %s", got1, want)
	}
	frRaw := fr
	frRaw.JPEGBase64 = ""
	got2, err := marshalFrameResultJSON(frRaw, rawJPEG)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got2, want) {
		t.Fatalf("marshalFrameResultJSON(rawJPEG) mismatch:\ngot:  %s\nwant: %s", got2, want)
	}

	// Verify ETag + 304 on handlePeerDesktopFrame with distinct JSON vs raw ETags.
	s := &HTTPServer{}
	key := desktopFrameCacheKey{target: "local", maxDim: 1280, quality: 75}
	s.frameCache().put(key, newCachedDesktopFrameFromResult(fr, time.Now().Add(time.Minute).UnixNano()))

	reqJSON := httptest.NewRequest(http.MethodGet, "/api/peer/desktop/frame?maxDim=1280&quality=75", nil)
	recJSON := httptest.NewRecorder()
	s.handlePeerDesktopFrame(recJSON, reqJSON)
	if recJSON.Code != http.StatusOK {
		t.Fatalf("JSON status=%d", recJSON.Code)
	}
	jsonETag := recJSON.Header().Get("ETag")
	if jsonETag == "" {
		t.Fatal("expected ETag on JSON frame")
	}

	reqJSON304 := httptest.NewRequest(http.MethodGet, "/api/peer/desktop/frame?maxDim=1280&quality=75", nil)
	reqJSON304.Header.Set("If-None-Match", jsonETag)
	recJSON304 := httptest.NewRecorder()
	s.handlePeerDesktopFrame(recJSON304, reqJSON304)
	if recJSON304.Code != http.StatusNotModified || recJSON304.Body.Len() != 0 {
		t.Fatalf("expected 304 for JSON frame, got %d len=%d", recJSON304.Code, recJSON304.Body.Len())
	}

	// JSON ETag must NOT trigger 304 for ?raw=1.
	reqRawMismatch := httptest.NewRequest(http.MethodGet, "/api/peer/desktop/frame?maxDim=1280&quality=75&raw=1", nil)
	reqRawMismatch.Header.Set("If-None-Match", jsonETag)
	recRawMismatch := httptest.NewRecorder()
	s.handlePeerDesktopFrame(recRawMismatch, reqRawMismatch)
	if recRawMismatch.Code != http.StatusOK {
		t.Fatalf("expected 200 when JSON ETag sent to raw=1, got %d", recRawMismatch.Code)
	}
	rawETag := recRawMismatch.Header().Get("ETag")
	reqRaw304 := httptest.NewRequest(http.MethodGet, "/api/peer/desktop/frame?maxDim=1280&quality=75&raw=1", nil)
	reqRaw304.Header.Set("If-None-Match", rawETag)
	recRaw304 := httptest.NewRecorder()
	s.handlePeerDesktopFrame(recRaw304, reqRaw304)
	if recRaw304.Code != http.StatusNotModified || recRaw304.Body.Len() != 0 {
		t.Fatalf("expected 304 for raw=1 frame, got %d len=%d", recRaw304.Code, recRaw304.Body.Len())
	}
}
