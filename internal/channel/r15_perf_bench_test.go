package channel

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/vault"
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http/httptest"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestR15_SyncPortablePost_StalledBodyTimesOutFast(t *testing.T) {
	srv, tok := setupR14BootstrapServer(t)

	prevTimeout := syncPortableBodyTimeout
	syncPortableBodyTimeout = 80 * time.Millisecond
	t.Cleanup(func() { syncPortableBodyTimeout = prevTimeout })

	ts := httptest.NewServer(srv.srv.Handler)
	t.Cleanup(ts.Close)

	// Open a raw TCP connection and send headers with Content-Length: 4096
	// followed by only a few bytes, simulating a stalled mesh/Tailscale upload.
	conn, err := net.DialTimeout("tcp", ts.Listener.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	rawReq := "POST /api/sync/portable HTTP/1.1\r\n" +
		"Host: " + ts.Listener.Addr().String() + "\r\n" +
		"Authorization: Bearer " + tok + "\r\n" +
		"Content-Type: application/json\r\n" +
		"Content-Length: 4096\r\n\r\n" +
		`{"version":1,"sourceHost":"stalled-peer"`
	start := time.Now()
	if _, err := io.WriteString(conn, rawReq); err != nil {
		t.Fatalf("write request: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 1024)
	n, err := conn.Read(buf)
	dur := time.Since(start)
	if err != nil && n == 0 {
		t.Fatalf("expected 408 response from server, got read err=%v after %v", err, dur)
	}
	resp := string(buf[:n])
	if !strings.Contains(resp, "408 Request Timeout") {
		t.Fatalf("expected 408 Request Timeout, got: %q (dur=%v)", resp, dur)
	}
	if dur > 1*time.Second {
		t.Fatalf("stalled body took too long: %v (expected < 1s)", dur)
	}
}

func TestR15_EphemeralBrowserSession_Parity(t *testing.T) {
	hexRe := regexp.MustCompile(`^[0-9a-f]{6,32}$`)
	taskRe := regexp.MustCompile(`^task-[a-zA-Z0-9._-]+$`)
	cases := []string{
		"", "abc", "12345", "123456", "deadbeef0123456789abcdef01234567",
		"deadbeef0123456789abcdef012345678", "DEADBEEF", "12345g",
		"task-", "task-1", "task-abc_123.def-4", "task-bad/slash", "task-bad space",
		"bot-alpha-deadbeef", "other-123456",
	}
	for _, tc := range cases {
		if got, want := isEphemeralBotSessionHex(tc), hexRe.MatchString(tc); got != want {
			t.Errorf("isEphemeralBotSessionHex(%q) = %v, want %v", tc, got, want)
		}
		if got, want := isEphemeralTaskSessionID(tc), taskRe.MatchString(tc); got != want {
			t.Errorf("isEphemeralTaskSessionID(%q) = %v, want %v", tc, got, want)
		}
	}
}

func TestR15_ManifestHostsEqual_Parity(t *testing.T) {
	a := []cluster.ManifestHost{
		{HostID: "h1", Name: "Mac Mini", OS: "darwin", Arch: "arm64", Priority: 10, URL: "https://h1.local", Addresses: []string{"10.0.0.1", "10.0.0.2"}, PubKey: "pk1"},
		{HostID: "h2", Name: "MacBook", OS: "darwin", Arch: "arm64", Priority: 20, URL: "https://h2.local", Addresses: []string{"10.0.0.3"}, PubKey: "pk2"},
	}
	b := []cluster.ManifestHost{
		{HostID: "h1", Name: "Mac Mini", OS: "darwin", Arch: "arm64", Priority: 10, URL: "https://h1.local", Addresses: []string{"10.0.0.1", "10.0.0.2"}, PubKey: "pk1"},
		{HostID: "h2", Name: "MacBook", OS: "darwin", Arch: "arm64", Priority: 20, URL: "https://h2.local", Addresses: []string{"10.0.0.3"}, PubKey: "pk2"},
	}
	if !manifestHostsEqual(a, b) {
		t.Fatalf("expected equal hosts")
	}
	b[1].Addresses[0] = "10.0.0.99"
	if manifestHostsEqual(a, b) {
		t.Fatalf("expected unequal hosts when address differs")
	}
}

func BenchmarkR15_EphemeralBrowserSession_Baseline(b *testing.B) {
	hexRe := regexp.MustCompile(`^[0-9a-f]{6,32}$`)
	taskRe := regexp.MustCompile(`^task-[a-zA-Z0-9._-]+$`)
	inputs := []string{"deadbeef1234", "task-tsk_001234.alpha", "bad/value"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s := inputs[i%len(inputs)]
		_ = hexRe.MatchString(s) || taskRe.MatchString(s)
	}
}

func BenchmarkR15_EphemeralBrowserSession_Optimized(b *testing.B) {
	inputs := []string{"deadbeef1234", "task-tsk_001234.alpha", "bad/value"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s := inputs[i%len(inputs)]
		_ = isEphemeralBotSessionHex(s) || isEphemeralTaskSessionID(s)
	}
}

func BenchmarkR15_ManifestHostsEqual_Baseline(b *testing.B) {
	a := []cluster.ManifestHost{
		{HostID: "h1", Name: "Mac Mini", OS: "darwin", Arch: "arm64", Priority: 10, URL: "https://h1.local", Addresses: []string{"10.0.0.1", "10.0.0.2"}, PubKey: "pk1"},
		{HostID: "h2", Name: "MacBook", OS: "darwin", Arch: "arm64", Priority: 20, URL: "https://h2.local", Addresses: []string{"10.0.0.3"}, PubKey: "pk2"},
		{HostID: "h3", Name: "Predator", OS: "linux", Arch: "amd64", Priority: 30, URL: "https://h3.local", Addresses: []string{"10.0.0.4"}, PubKey: "pk3"},
	}
	c := append([]cluster.ManifestHost(nil), a...)
	revA := []string{"rev1", "rev2"}
	revB := []string{"rev1", "rev2"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !reflect.DeepEqual(a, c) || !reflect.DeepEqual(revA, revB) {
			b.Fatal("mismatch")
		}
	}
}

func BenchmarkR15_ManifestHostsEqual_Optimized(b *testing.B) {
	a := []cluster.ManifestHost{
		{HostID: "h1", Name: "Mac Mini", OS: "darwin", Arch: "arm64", Priority: 10, URL: "https://h1.local", Addresses: []string{"10.0.0.1", "10.0.0.2"}, PubKey: "pk1"},
		{HostID: "h2", Name: "MacBook", OS: "darwin", Arch: "arm64", Priority: 20, URL: "https://h2.local", Addresses: []string{"10.0.0.3"}, PubKey: "pk2"},
		{HostID: "h3", Name: "Predator", OS: "linux", Arch: "amd64", Priority: 30, URL: "https://h3.local", Addresses: []string{"10.0.0.4"}, PubKey: "pk3"},
	}
	c := append([]cluster.ManifestHost(nil), a...)
	revA := []string{"rev1", "rev2"}
	revB := []string{"rev1", "rev2"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !manifestHostsEqual(a, c) || !slices.Equal(revA, revB) {
			b.Fatal("mismatch")
		}
	}
}

func BenchmarkR15_SyncVaultPostDecode_Baseline(b *testing.B) {
	payload, _ := json.Marshal(vault.SyncBundle{
		PeerID: "peer-alpha",
		After:  "2026-12-18T00:00:00Z",
		KeyIDs: []string{"vk_1", "vk_2", "vk_3"},
	})
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var incoming vault.SyncBundle
		if err := json.NewDecoder(bytes.NewReader(payload)).Decode(&incoming); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR15_SyncVaultPostDecode_Optimized(b *testing.B) {
	payload, _ := json.Marshal(vault.SyncBundle{
		PeerID: "peer-alpha",
		After:  "2026-12-18T00:00:00Z",
		KeyIDs: []string{"vk_1", "vk_2", "vk_3"},
	})
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf := syncVaultPostBufPool.Get().(*bytes.Buffer)
		buf.Reset()
		_, _ = buf.ReadFrom(bytes.NewReader(payload))
		var incoming vault.SyncBundle
		if err := json.Unmarshal(buf.Bytes(), &incoming); err != nil {
			b.Fatal(err)
		}
		buf.Reset()
		syncVaultPostBufPool.Put(buf)
	}
}
