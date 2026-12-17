package push

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func BenchmarkR10_CompactPreview_MultilineMarkdown(b *testing.B) {
	input := strings.Join([]string{
		"# Build Summary",
		"> Completed 12 checks across all 4 packages",
		"- [x] Audited `internal/channel` middleware",
		"- [ ] Follow up on [docs](https://example.com/docs)",
		"1. Reduced **allocations** by _40%_",
		"2. Verified `go test -race` passes cleanly",
	}, "\n")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := compactPreview(input, 160)
		if out == "" {
			b.Fatal("empty preview")
		}
	}
}

func BenchmarkR10_APNsSender_Send(b *testing.B) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		b.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		b.Fatal(err)
	}
	keyPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	cli := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			_, _ = io.Copy(io.Discard, r.Body)
			_ = r.Body.Close()
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader("")),
				Header:     make(http.Header),
			}, nil
		}),
	}
	sender, err := NewAPNsSender(APNsSenderOptions{
		KeyPEM:        keyPEM,
		KeyID:         "KEY1234567",
		TeamID:        "TEAM123456",
		DefaultBundle: "app.pebble.ios",
		HTTPClient:    cli,
	})
	if err != nil {
		b.Fatal(err)
	}
	req := SendRequest{
		Platform:   "ios",
		Env:        "production",
		PushType:   PushTypeAlert,
		Token:      "deadbeef0123456789abcdef0123456789abcdef0123456789abcdef01234567",
		Priority:   10,
		CollapseID: "bot-alpha",
		Payload: APNSPayload{
			APS: APSBody{
				Alert: &APSAlert{Title: "Alpha", Body: "Task finished"},
				Sound: "default",
			},
			BotID: "alpha",
			Kind:  "reply",
		},
	}
	ctx := context.Background()
	// Warm JWT cache.
	if err := sender.Send(ctx, req); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := sender.Send(ctx, req); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR10_RelaySender_Send(b *testing.B) {
	cli := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			_, _ = io.Copy(io.Discard, r.Body)
			_ = r.Body.Close()
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader("")),
				Header:     make(http.Header),
			}, nil
		}),
	}
	sender, err := NewRelaySender("http://127.0.0.1:9999/push", cli)
	if err != nil {
		b.Fatal(err)
	}
	req := SendRequest{
		Platform:   "ios",
		Env:        "production",
		BundleID:   "app.pebble.ios",
		PushType:   PushTypeAlert,
		Token:      "deadbeef0123456789abcdef",
		Priority:   10,
		CollapseID: "bot-alpha",
		Payload: APNSPayload{
			APS: APSBody{
				Alert: &APSAlert{Title: "Alpha", Body: "Task finished"},
				Sound: "default",
			},
			BotID: "alpha",
			Kind:  "reply",
		},
	}
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := sender.Send(ctx, req); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR10_DecodePayload(b *testing.B) {
	src := map[string]any{
		"items": []map[string]any{
			{"id": "q1", "botId": "alpha", "botName": "Alpha", "title": "Approve?", "prompt": "Run deploy"},
		},
	}
	var dst struct {
		Items []struct {
			ID      string `json:"id"`
			BotID   string `json:"botId"`
			BotName string `json:"botName"`
			Title   string `json:"title"`
			Prompt  string `json:"prompt"`
		} `json:"items"`
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !decodePayload(src, &dst) || len(dst.Items) != 1 {
			b.Fatal("decode failed")
		}
	}
}
