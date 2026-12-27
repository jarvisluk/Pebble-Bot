package syncer

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

type fixedBodyTransport struct {
	body          []byte
	contentLength int64
	contentType   string
}

func (t *fixedBodyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	hdr := make(http.Header)
	if t.contentType != "" {
		hdr.Set("Content-Type", t.contentType)
	}
	if t.contentLength >= 0 {
		hdr.Set("Content-Length", strconv.FormatInt(t.contentLength, 10))
	}
	return &http.Response{
		StatusCode:    http.StatusOK,
		Header:        hdr,
		ContentLength: t.contentLength,
		Body:          io.NopCloser(bytes.NewReader(t.body)),
		Request:       req,
	}, nil
}

func BenchmarkR27_FetchPeerFile_64KB(b *testing.B) {
	payload := bytes.Repeat([]byte("a"), 64<<10)
	cli := &http.Client{Transport: &fixedBodyTransport{body: payload, contentLength: int64(len(payload)), contentType: "application/octet-stream"}}
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got, err := fetchPeerFile(ctx, cli, "http://peer.local", "tok", "workspaces/demo.txt")
		if err != nil || len(got) != len(payload) {
			b.Fatalf("fetchPeerFile: len=%d err=%v", len(got), err)
		}
	}
}

func BenchmarkR27_FetchPeerFile_1MB(b *testing.B) {
	payload := bytes.Repeat([]byte("b"), 1<<20)
	cli := &http.Client{Transport: &fixedBodyTransport{body: payload, contentLength: int64(len(payload)), contentType: "application/octet-stream"}}
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got, err := fetchPeerFile(ctx, cli, "http://peer.local", "tok", "workspaces/big.bin")
		if err != nil || len(got) != len(payload) {
			b.Fatalf("fetchPeerFile: len=%d err=%v", len(got), err)
		}
	}
}

func BenchmarkR27_DoPeerJSON_Chunked(b *testing.B) {
	payload := []byte(`{"ok":true,"items":["a","b","c","d","e","f","g","h"]}`)
	cli := &http.Client{Transport: &fixedBodyTransport{body: payload, contentLength: -1, contentType: "application/json"}}
	ctx := context.Background()
	var out struct {
		OK    bool     `json:"ok"`
		Items []string `json:"items"`
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := doJSONRequestWithOptions(ctx, cli, http.MethodGet, "http://peer.local/api/sync/test", "tok", nil, &out, false, nil); err != nil {
			b.Fatalf("doJSONRequestWithOptions: %v", err)
		}
	}
}

func BenchmarkR27_ResolvePeer_NilClient(b *testing.B) {
	s := &Syncer{}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_, _, cli := s.resolvePeer(nil, "http://peer.local", "tok")
		if cli == nil {
			b.Fatal("nil client")
		}
	}
}

func BenchmarkR27_WebDAVPut_256KB(b *testing.B) {
	dir := b.TempDir()
	h := NewWebDAVHandler(dir, false)
	payload := bytes.Repeat([]byte("w"), 256<<10)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		req := httptest.NewRequest(http.MethodPut, "/workspaces/bench.bin", bytes.NewReader(payload))
		req.ContentLength = int64(len(payload))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated && rec.Code != http.StatusNoContent {
			b.Fatalf("PUT status=%d body=%s", rec.Code, rec.Body.String())
		}
	}
}
