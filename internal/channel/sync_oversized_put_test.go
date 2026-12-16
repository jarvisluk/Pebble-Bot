package channel

import (
	"bot-hub/internal/syncer"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type trackingReader struct {
	data   []byte
	offset int
	reads  int
}

func (r *trackingReader) Read(p []byte) (int, error) {
	r.reads++
	if r.offset >= len(r.data) {
		return 0, io.EOF
	}
	n := copy(p, r.data[r.offset:])
	r.offset += n
	return n, nil
}

func TestSyncFilePutOversizedLocalReturns413BeforeReadingBody(t *testing.T) {
	t.Parallel()

	srv, h := newTestServer(t, `{"http":{"apiToken":"tok"},"bots":[{"id":"ops","name":"Ops"}]}`)
	rel := "workspaces/ops/live-records/part01.flv"
	bigAbs := filepath.Join(h.Config().ProjectRoot, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(bigAbs), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	f, err := os.Create(bigAbs)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := f.Truncate(syncer.MaxSyncFileSize + 1024); err != nil {
		f.Close()
		t.Fatalf("Truncate: %v", err)
	}
	f.Close()

	body := &trackingReader{data: []byte("pretend-49mb-payload")}
	req := httptest.NewRequest(http.MethodPut, "/api/sync/file?path="+rel+"&host=peer-1", body)
	req.Host = "127.0.0.1:3789"
	req.Header.Set("Origin", "http://127.0.0.1:3789")
	req.Header.Set("Authorization", "Bearer tok")
	rec := httptest.NewRecorder()

	srv.srv.Handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("PUT oversized local file status = %d (%s), want 413", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("X-Pebble-Sync-Skip"); got != "local_oversized" {
		t.Fatalf("X-Pebble-Sync-Skip = %q, want local_oversized", got)
	}
	if !strings.Contains(rec.Body.String(), "exceeds max sync size") {
		t.Fatalf("response body = %q, want exceeds max sync size", rec.Body.String())
	}
	if body.reads != 0 {
		t.Fatalf("request body Read() called %d times, want 0 (must reject before reading body)", body.reads)
	}
}
