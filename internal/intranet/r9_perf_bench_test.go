package intranet

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func BenchmarkR9ReverseProxySession(b *testing.B) {
	payload := bytes.Repeat([]byte("A"), 32*1024)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(payload)
	}))
	defer upstream.Close()

	u, err := url.Parse(upstream.URL)
	if err != nil {
		b.Fatal(err)
	}
	_, portStr, err := net.SplitHostPort(u.Host)
	if err != nil {
		b.Fatal(err)
	}
	var port int
	for _, ch := range portStr {
		port = port*10 + int(ch-'0')
	}

	mgr := NewSessionManager(func(ctx context.Context, target string, p int) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", upstream.Listener.Addr().String())
	})
	defer mgr.Close()

	sess, err := mgr.OpenOrReuse("local", "Local", port, "127.0.0.1", "127.0.0.1", "/")
	if err != nil {
		b.Fatal(err)
	}
	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Get(sess.URL)
	if err != nil {
		b.Fatal(err)
	}
	cookies := resp.Cookies()
	_ = resp.Body.Close()
	if len(cookies) == 0 {
		b.Fatal("expected session cookie")
	}
	sessURL, _ := url.Parse(sess.URL)
	reqURL := "http://" + sessURL.Host + "/"

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req, _ := http.NewRequest(http.MethodGet, reqURL, nil)
		req.AddCookie(cookies[0])
		r, err := client.Do(req)
		if err != nil {
			b.Fatalf("proxy request failed: %v", err)
		}
		_, _ = io.Copy(io.Discard, r.Body)
		_ = r.Body.Close()
	}
	b.StopTimer()
	client.CloseIdleConnections()
}
