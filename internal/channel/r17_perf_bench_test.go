package channel

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func legacyIsStreamingAPIPath(r *http.Request) bool {
	if r == nil {
		return true
	}
	if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") || containsASCIIFold(r.Header.Get("Accept"), "text/event-stream") {
		return true
	}
	p := r.URL.Path
	if !strings.HasPrefix(p, "/api/") {
		return true
	}
	for _, sub := range streamingAPIPathSubs {
		if strings.Contains(p, sub) {
			return true
		}
	}
	return false
}

func legacyExtractTopLevelJSONStringField(raw []byte, targetKey string) (string, bool) {
	n := len(raw)
	i := 0
	for i < n && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\n' || raw[i] == '\r') {
		i++
	}
	if i >= n || raw[i] != '{' {
		return "", false
	}
	i++
	depth := 1
	for i < n && depth > 0 {
		for i < n && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\n' || raw[i] == '\r' || raw[i] == ',') {
			i++
		}
		if i >= n {
			return "", false
		}
		c := raw[i]
		if c == '}' {
			depth--
			i++
			continue
		}
		if depth != 1 || c != '"' {
			return "", false
		}
		keyStart := i + 1
		i++
		keyEscaped := false
		for i < n {
			if raw[i] == '\\' {
				keyEscaped = true
				i += 2
				continue
			}
			if raw[i] == '"' {
				break
			}
			i++
		}
		if i >= n {
			return "", false
		}
		keyEnd := i
		i++
		keyMatch := !keyEscaped && keyEnd-keyStart == len(targetKey) && string(raw[keyStart:keyEnd]) == targetKey
		for i < n && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\n' || raw[i] == '\r') {
			i++
		}
		if i >= n || raw[i] != ':' {
			return "", false
		}
		i++
		for i < n && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\n' || raw[i] == '\r') {
			i++
		}
		if i >= n {
			return "", false
		}
		vc := raw[i]
		if vc == '"' {
			valStart := i + 1
			i++
			valEscaped := false
			for i < n {
				if raw[i] == '\\' {
					valEscaped = true
					i += 2
					continue
				}
				if raw[i] == '"' {
					break
				}
				i++
			}
			if i >= n {
				return "", false
			}
			valEnd := i
			i++
			if keyMatch {
				if !valEscaped {
					return string(raw[valStart:valEnd]), true
				}
				var decoded string
				if err := json.Unmarshal(raw[valStart-1:valEnd+1], &decoded); err == nil {
					return decoded, true
				}
				return "", false
			}
			continue
		}
		if keyMatch {
			return "", false
		}
		if vc == '{' || vc == '[' {
			subDepth := 1
			i++
			for i < n && subDepth > 0 {
				switch raw[i] {
				case '"':
					i++
					for i < n {
						if raw[i] == '\\' {
							i += 2
							continue
						}
						if raw[i] == '"' {
							i++
							break
						}
						i++
					}
				case '{', '[':
					subDepth++
					i++
				case '}', ']':
					subDepth--
					i++
				default:
					i++
				}
			}
		} else {
			for i < n && raw[i] != ',' && raw[i] != '}' && raw[i] != ' ' && raw[i] != '\t' && raw[i] != '\n' && raw[i] != '\r' {
				i++
			}
		}
	}
	return "", false
}

func makeR17LargePortableJSON() []byte {
	var buf bytes.Buffer
	buf.WriteString(`{"version":1,"bots":[`)
	for i := 0; i < 64; i++ {
		if i > 0 {
			buf.WriteByte(',')
		}
		buf.WriteString(`{"id":"bot-`)
		buf.WriteString(strings.Repeat("x", 16))
		buf.WriteString(`","description":"escaped \"quote\" and \\ backslash `)
		buf.WriteString(strings.Repeat("payload-data-", 40))
		buf.WriteString(`","schedules":[{"id":"s1","prompt":"`)
		buf.WriteString(strings.Repeat("schedule-body-", 30))
		buf.WriteString(`"}]}`)
	}
	buf.WriteString(`],"contentHash":"abcdef0123456789"}`)
	return buf.Bytes()
}

func TestR17IsStreamingAPIPathParity(t *testing.T) {
	paths := []string{
		"/api/bots",
		"/api/sync/portable",
		"/api/git/pebble.git/git-receive-pack",
		"/api/messages?botId=main",
		"/api/events",
		"/api/bots/main/stream",
		"/api/desktop/v2/ws",
		"/api/desktop/control",
		"/api/desktop/screen",
		"/api/debug/speedtest",
		"/api/update/self-bundle",
		"/api/terminals/1/pty",
		"/api/terminal/1",
		"/api/video/1",
		"/api/audio/1",
		"/api/node/ws",
		"/index.html",
	}
	for _, p := range paths {
		req := httptest.NewRequest(http.MethodGet, p, nil)
		if got, want := isStreamingAPIPath(req), legacyIsStreamingAPIPath(req); got != want {
			t.Fatalf("path %q: got %v, want %v", p, got, want)
		}
	}
	wsReq := httptest.NewRequest(http.MethodGet, "/api/bots", nil)
	wsReq.Header.Set("Upgrade", "WebSocket")
	if !isStreamingAPIPath(wsReq) {
		t.Fatal("expected websocket Upgrade header to be streaming")
	}
	sseReq := httptest.NewRequest(http.MethodGet, "/api/bots", nil)
	sseReq.Header.Set("Accept", "text/event-stream")
	if !isStreamingAPIPath(sseReq) {
		t.Fatal("expected text/event-stream Accept header to be streaming")
	}
}

func TestR17PortableScanParity(t *testing.T) {
	doc := makeR17LargePortableJSON()
	got, ok := extractTopLevelJSONStringField(doc, "contentHash")
	want, wok := legacyExtractTopLevelJSONStringField(doc, "contentHash")
	if ok != wok || got != want || got != "abcdef0123456789" {
		t.Fatalf("extractTopLevelJSONStringField mismatch: got (%q,%v), want (%q,%v)", got, ok, want, wok)
	}
	escDoc := []byte(`{"a":"foo\\\"bar","contentHash":"val\"1\\2"}`)
	gotEsc, okEsc := extractTopLevelJSONStringField(escDoc, "contentHash")
	wantEsc, wokEsc := legacyExtractTopLevelJSONStringField(escDoc, "contentHash")
	if okEsc != wokEsc || gotEsc != wantEsc {
		t.Fatalf("escaped field mismatch: got (%q,%v), want (%q,%v)", gotEsc, okEsc, wantEsc, wokEsc)
	}
}

func TestR17CachedLocalGitProxyReuse(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer upstream.Close()

	srv := &HTTPServer{}
	defer srv.closeLocalGitProxies()

	tr := &http.Transport{}
	addr1, cleanup1, err := srv.getOrStartLocalGitProxy("mesh://peer-1", upstream.URL, tr)
	if err != nil {
		t.Fatalf("first getOrStartLocalGitProxy failed: %v", err)
	}
	cleanup1()

	addr2, cleanup2, err := srv.getOrStartLocalGitProxy("mesh://peer-1", upstream.URL, tr)
	if err != nil {
		t.Fatalf("second getOrStartLocalGitProxy failed: %v", err)
	}
	cleanup2()

	if addr1 != addr2 {
		t.Fatalf("expected cached proxy address reuse: %q != %q", addr1, addr2)
	}
	resp, err := http.Get(addr2 + "/ping")
	if err != nil {
		t.Fatalf("GET through cached git proxy failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unexpected status %d", resp.StatusCode)
	}
}

func TestLocalGitProxyTransportRotationDoesNotLeakListeners(t *testing.T) {
	srv := &HTTPServer{}
	defer srv.closeLocalGitProxies()

	up1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("backend-1"))
	}))
	defer up1.Close()
	up2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("backend-2"))
	}))
	defer up2.Close()

	rtTo := func(target string) http.RoundTripper {
		return roundTripFunc(func(req *http.Request) (*http.Response, error) {
			clone := req.Clone(req.Context())
			u, _ := http.NewRequestWithContext(req.Context(), req.Method, target+req.URL.RequestURI(), req.Body)
			u.Header = clone.Header
			return http.DefaultTransport.RoundTrip(u)
		})
	}

	peerA1 := "pebble://mesh/4908b6bec6d8967480e65a9a3ca761425dcfd335db454c9d022b1caccbbeed9c@10.0.0.1:4433#token=tok1"
	peerA2 := "pebble://mesh/4908b6bec6d8967480e65a9a3ca761425dcfd335db454c9d022b1caccbbeed9c@10.0.0.2:4433#token=tok2"
	peerB := "pebble://mesh/e36449b4788556698260e35d8de8c049f8ffa91ec9e3f1954bc7fbdc0a398c9c@10.0.0.3:4433#token=tok3"

	addr1, c1, err := srv.getOrStartLocalGitProxy(peerA1, "http://mesh.local", rtTo(up1.URL))
	if err != nil {
		t.Fatalf("first proxy failed: %v", err)
	}
	c1()

	// Rotating transport + roaming IP + rotated token for the SAME mesh peer must
	// reuse the existing listener and swap its underlying RoundTripper without leaking.
	addr2, c2, err := srv.getOrStartLocalGitProxy(peerA2, "http://mesh.local", rtTo(up2.URL))
	if err != nil {
		t.Fatalf("rotated proxy failed: %v", err)
	}
	c2()
	if addr1 != addr2 {
		t.Fatalf("expected same local git proxy listener across transport rotation: %q != %q", addr1, addr2)
	}

	resp, err := http.Get(addr2 + "/check")
	if err != nil {
		t.Fatalf("GET through rotated proxy failed: %v", err)
	}
	var bodyBuf bytes.Buffer
	_, _ = bodyBuf.ReadFrom(resp.Body)
	_ = resp.Body.Close()
	if bodyBuf.String() != "backend-2" {
		t.Fatalf("expected rotated transport response backend-2, got %q", bodyBuf.String())
	}

	// A distinct mesh peer sharing base http://mesh.local must get its own proxy listener.
	addrB, cB, err := srv.getOrStartLocalGitProxy(peerB, "http://mesh.local", rtTo(up1.URL))
	if err != nil {
		t.Fatalf("peerB proxy failed: %v", err)
	}
	cB()
	if addrB == addr1 {
		t.Fatalf("distinct mesh peers must not share proxy listener: %q", addrB)
	}
	srv.localGitProxyMu.Lock()
	count := len(srv.localGitProxies)
	srv.localGitProxyMu.Unlock()
	if count != 2 {
		t.Fatalf("expected exactly 2 cached local git proxies, got %d", count)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func BenchmarkR17IsStreamingAPIPath_Before(b *testing.B) {
	req := httptest.NewRequest(http.MethodPost, "/api/sync/portable", nil)
	req.Header.Set("Accept", "application/json")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if legacyIsStreamingAPIPath(req) {
			b.Fatal("unexpected streaming")
		}
	}
}

func BenchmarkR17IsStreamingAPIPath_After(b *testing.B) {
	req := httptest.NewRequest(http.MethodPost, "/api/sync/portable", nil)
	req.Header.Set("Accept", "application/json")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if isStreamingAPIPath(req) {
			b.Fatal("unexpected streaming")
		}
	}
}

func BenchmarkR17ExtractTopLevelJSONField_Before(b *testing.B) {
	doc := makeR17LargePortableJSON()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok := legacyExtractTopLevelJSONStringField(doc, "contentHash"); !ok {
			b.Fatal("missing contentHash")
		}
	}
}

func BenchmarkR17ExtractTopLevelJSONField_After(b *testing.B) {
	doc := makeR17LargePortableJSON()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok := extractTopLevelJSONStringField(doc, "contentHash"); !ok {
			b.Fatal("missing contentHash")
		}
	}
}

func BenchmarkR17LocalGitProxyAcquire_Before(b *testing.B) {
	tr := &http.Transport{}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, cleanup, err := startLocalGitProxy("mesh://peer-1", "http://mesh.local", tr)
		if err != nil {
			b.Fatal(err)
		}
		cleanup()
	}
}

func BenchmarkR17LocalGitProxyAcquire_After(b *testing.B) {
	srv := &HTTPServer{}
	defer srv.closeLocalGitProxies()
	tr := &http.Transport{}
	// Warm the cache once.
	if _, cleanup, err := srv.getOrStartLocalGitProxy("mesh://peer-1", "http://mesh.local", tr); err != nil {
		b.Fatal(err)
	} else {
		cleanup()
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, cleanup, err := srv.getOrStartLocalGitProxy("mesh://peer-1", "http://mesh.local", tr)
		if err != nil {
			b.Fatal(err)
		}
		cleanup()
	}
}
