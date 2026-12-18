package channel

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
)

type benchResponseWriter struct {
	header http.Header
	code   int
	buf    bytes.Buffer
}

func (w *benchResponseWriter) Header() http.Header         { return w.header }
func (w *benchResponseWriter) WriteHeader(statusCode int)  { w.code = statusCode }
func (w *benchResponseWriter) Write(p []byte) (int, error) { return w.buf.Write(p) }

func BenchmarkHTTPMeshUpgradeStatus(b *testing.B) {
	tmp := b.TempDir()
	stateDir := filepath.Join(tmp, "state")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		b.Fatal(err)
	}
	enabled := true
	store, err := state.NewStore(filepath.Join(stateDir, "sessions.json"))
	if err != nil {
		b.Fatal(err)
	}
	h := hub.New(&config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "shared"),
		StateFile:   filepath.Join(stateDir, "sessions.json"),
		Mesh:        &config.MeshConfig{Enabled: &enabled},
	}, store, nil, harness.NewRegistry())
	defer h.Close()

	srv := &HTTPServer{hub: h}
	req := httptest.NewRequest(http.MethodGet, "/api/mesh/upgrade-status", nil)

	// Warm up one-time migration and caches.
	warm := httptest.NewRecorder()
	srv.handleMeshUpgradeStatus(warm, req)
	if warm.Code != http.StatusOK {
		b.Fatalf("warmup status=%d body=%s", warm.Code, warm.Body.String())
	}

	rw := &benchResponseWriter{header: make(http.Header, 2)}
	rw.buf.Grow(warm.Body.Len())

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rw.buf.Reset()
		rw.code = 0
		srv.handleMeshUpgradeStatus(rw, req)
		if rw.code != http.StatusOK || rw.buf.Len() == 0 {
			b.Fatalf("status=%d len=%d", rw.code, rw.buf.Len())
		}
	}
}
