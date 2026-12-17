package desktophost

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestR8ControlServerBroadcastAndAuthorize(t *testing.T) {
	t.Parallel()
	h := New(t.TempDir(), Hooks{})
	cs := newControlServer(h, "secret-token-r8")

	// Zero-client broadcast must be a safe no-op.
	cs.broadcast("status", map[string]any{"ok": true})

	// With a connected client, broadcast delivers JSON payload.
	c := cs.addClient()
	defer cs.removeClient(c)
	cs.broadcast("status", map[string]any{"ok": true})
	select {
	case ev := <-c.ch:
		if ev.name != "status" || ev.data != `{"ok":true}` {
			t.Fatalf("unexpected sse event: %+v", ev)
		}
	default:
		t.Fatal("expected sse event on client channel")
	}

	// Authorize checks loopback + constant-time secret.
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/control/status", nil)
	req.Host = "127.0.0.1:8080"
	req.Header.Set("Authorization", "Bearer secret-token-r8")
	rec := httptest.NewRecorder()
	if !cs.authorize(rec, req) {
		t.Fatalf("expected valid loopback request to authorize, status=%d", rec.Code)
	}

	badReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/control/status", nil)
	badReq.Host = "127.0.0.1:8080"
	badReq.Header.Set("Authorization", "Bearer wrong")
	badRec := httptest.NewRecorder()
	if cs.authorize(badRec, badReq) {
		t.Fatal("expected invalid bearer token to fail authorization")
	}
}

func BenchmarkR8HostSnapshot(b *testing.B) {
	dir := b.TempDir()
	stateDir := filepath.Join(dir, "state")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "cluster-identity.json"), []byte(`{"hostId":"mac-mini-r8"}`), 0o600); err != nil {
		b.Fatal(err)
	}
	h := New(dir, Hooks{})
	h.mu.Lock()
	h.prefs.Mode = "local"
	h.prefs.DeviceName = "Mac Mini"
	h.mu.Unlock()
	_ = h.Snapshot()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = h.Snapshot()
	}
}

func BenchmarkR8ControlBroadcastNoClients(b *testing.B) {
	h := New(b.TempDir(), Hooks{})
	cs := newControlServer(h, "secret-token-r8")
	payload := h.Snapshot()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cs.broadcast("status", payload)
	}
}
