package channel

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWithGzipRequestDecompressionAndSyncFileCompression(t *testing.T) {
	payload := strings.Repeat("hello pebble wan sync compression ", 128)
	h := withGzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(body)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte(payload))
	}))

	var gzBuf bytes.Buffer
	gzw := gzip.NewWriter(&gzBuf)
	_, _ = gzw.Write([]byte(payload))
	_ = gzw.Close()

	reqPost := httptest.NewRequest(http.MethodPost, "/api/sync/delta", bytes.NewReader(gzBuf.Bytes()))
	reqPost.Header.Set("Content-Encoding", "gzip")
	recPost := httptest.NewRecorder()
	h.ServeHTTP(recPost, reqPost)
	if recPost.Code != http.StatusOK || recPost.Body.String() != payload {
		t.Fatalf("gzip POST decoded = (%d, len=%d), want (200, len=%d)", recPost.Code, recPost.Body.Len(), len(payload))
	}

	reqBad := httptest.NewRequest(http.MethodPost, "/api/sync/delta", strings.NewReader("not-gzip"))
	reqBad.Header.Set("Content-Encoding", "gzip")
	recBad := httptest.NewRecorder()
	h.ServeHTTP(recBad, reqBad)
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("corrupt gzip POST status = %d, want 400", recBad.Code)
	}

	reqText := httptest.NewRequest(http.MethodGet, "/api/sync/file?path=workspaces/bot/README.md", nil)
	reqText.Header.Set("Accept-Encoding", "gzip")
	recText := httptest.NewRecorder()
	h.ServeHTTP(recText, reqText)
	if recText.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("expected gzip Content-Encoding for markdown /api/sync/file, got %q", recText.Header().Get("Content-Encoding"))
	}
	gzr, err := gzip.NewReader(recText.Body)
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	decoded, _ := io.ReadAll(gzr)
	_ = gzr.Close()
	if string(decoded) != payload {
		t.Fatalf("decoded /api/sync/file mismatch")
	}

	reqPNG := httptest.NewRequest(http.MethodGet, "/api/sync/file?path=media/img.png", nil)
	reqPNG.Header.Set("Accept-Encoding", "gzip")
	recPNG := httptest.NewRecorder()
	h.ServeHTTP(recPNG, reqPNG)
	if recPNG.Header().Get("Content-Encoding") != "" {
		t.Fatalf("expected no gzip for .png /api/sync/file, got %q", recPNG.Header().Get("Content-Encoding"))
	}

	for _, rel := range []string{
		"workspaces/echo/live-records/part01.flv",
		"workspaces/_shared/kb/lecture.pptx",
		"workspaces/_shared/kb/report.docx",
		"workspaces/_shared/kb/sheet.xlsx",
		"workspaces/echo/stream.ts",
		"workspaces/echo/voice.opus",
		"workspaces/echo/archive.br",
		"workspaces/echo/app.dmg",
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/sync/file?path="+rel, nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Header().Get("Content-Encoding") != "" {
			t.Fatalf("expected no gzip for precompressed %s, got %q", rel, rec.Header().Get("Content-Encoding"))
		}
		if rec.Body.String() != payload {
			t.Fatalf("raw body mismatch for %s", rel)
		}
	}
}
