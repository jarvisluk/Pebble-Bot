package syncer

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"testing"
)

type benchSyncRoundTripper struct {
	respBody []byte
}

func (b *benchSyncRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		_, _ = io.Copy(io.Discard, req.Body)
		_ = req.Body.Close()
	}
	return &http.Response{
		StatusCode:    http.StatusOK,
		Header:        http.Header{"Content-Type": []string{"application/json"}},
		ContentLength: int64(len(b.respBody)),
		Body:          io.NopCloser(bytes.NewReader(b.respBody)),
		Request:       req,
	}, nil
}

func BenchmarkPerf20270101a_DoJSONRequestWithOptions(b *testing.B) {
	type item struct {
		Path   string `json:"path"`
		SHA256 string `json:"sha256"`
		Size   int64  `json:"size"`
	}
	type payload struct {
		HostID string `json:"hostId"`
		Items  []item `json:"items"`
	}
	items := make([]item, 32)
	for i := range items {
		items[i] = item{
			Path:   "workspaces/demo/src/service/handler.go",
			SHA256: "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
			Size:   12345,
		}
	}
	reqBody := payload{HostID: "macbook-pro", Items: items}
	cli := &http.Client{Transport: &benchSyncRoundTripper{respBody: []byte(`{"ok":true}`)}}
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var out struct {
			OK bool `json:"ok"`
		}
		if err := doJSONRequestWithOptions(ctx, cli, http.MethodPost, "http://peer.local/api/sync/batch", "tok", reqBody, &out, false, nil); err != nil {
			b.Fatal(err)
		}
		if !out.OK {
			b.Fatal("expected ok=true")
		}
	}
}
