package syncer

import (
	"bot-hub/internal/config"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestReadBoundedBodyPooled(t *testing.T) {
	t.Run("chunked", func(t *testing.T) {
		want := bytes.Repeat([]byte("z"), 8192)
		data, pb, tooLarge, err := readBoundedBodyPooled(bytes.NewReader(want), -1, 16384)
		defer putSyncerBodyBuf(pb)
		if err != nil || tooLarge {
			t.Fatalf("unexpected err=%v tooLarge=%v", err, tooLarge)
		}
		if pb == nil {
			t.Fatal("expected pooled buffer for chunked response")
		}
		if !bytes.Equal(data, want) {
			t.Fatalf("len mismatch: got %d want %d", len(data), len(want))
		}
	})

	t.Run("chunked_oversized", func(t *testing.T) {
		data, pb, tooLarge, err := readBoundedBodyPooled(bytes.NewReader(bytes.Repeat([]byte("x"), 20)), -1, 10)
		defer putSyncerBodyBuf(pb)
		if err != nil {
			t.Fatalf("unexpected err=%v", err)
		}
		if !tooLarge || data != nil {
			t.Fatalf("expected tooLarge=true data=nil, got tooLarge=%v len=%d", tooLarge, len(data))
		}
	})

	t.Run("exact_content_length", func(t *testing.T) {
		want := []byte("hello world")
		data, pb, tooLarge, err := readBoundedBodyPooled(bytes.NewReader(want), int64(len(want)), 100)
		defer putSyncerBodyBuf(pb)
		if err != nil || tooLarge || pb == nil || !bytes.Equal(data, want) {
			t.Fatalf("got data=%q pb=%v tooLarge=%v err=%v", data, pb, tooLarge, err)
		}
	})

	t.Run("zero_with_unexpected_bytes", func(t *testing.T) {
		want := []byte("unexpected")
		data, pb, tooLarge, err := readBoundedBodyPooled(bytes.NewReader(want), 0, 100)
		defer putSyncerBodyBuf(pb)
		if err != nil || tooLarge || pb == nil || !bytes.Equal(data, want) {
			t.Fatalf("got data=%q pb=%v tooLarge=%v err=%v", data, pb, tooLarge, err)
		}
	})
}

type failFirstCancelTransport struct {
	started      atomic.Int32
	sawCtx       atomic.Int32
	readyOnce    sync.Once
	siblingReady chan struct{}
}

func newFailFirstCancelTransport() *failFirstCancelTransport {
	return &failFirstCancelTransport{
		siblingReady: make(chan struct{}),
	}
}

func (rt *failFirstCancelTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	n := rt.started.Add(1)
	if n == 1 {
		select {
		case <-rt.siblingReady:
		case <-req.Context().Done():
			return nil, req.Context().Err()
		case <-time.After(2 * time.Second):
		}
		return &http.Response{
			StatusCode:    http.StatusInternalServerError,
			Header:        make(http.Header),
			ContentLength: 4,
			Body:          io.NopCloser(strings.NewReader("boom")),
			Request:       req,
		}, nil
	}
	rt.readyOnce.Do(func() { close(rt.siblingReady) })
	select {
	case <-req.Context().Done():
		rt.sawCtx.Add(1)
		return nil, req.Context().Err()
	case <-time.After(2 * time.Second):
		return &http.Response{
			StatusCode:    http.StatusOK,
			Header:        make(http.Header),
			ContentLength: 2,
			Body:          io.NopCloser(strings.NewReader("{}")),
			Request:       req,
		}, nil
	}
}

func TestPullFilesAgainstManifest_CancelsSiblingsOnError(t *testing.T) {
	root := t.TempDir()
	s := &Syncer{cfg: &config.HubConfig{ProjectRoot: root}}
	rt := newFailFirstCancelTransport()
	cli := &http.Client{Transport: rt}

	remote := Manifest{HostID: "peer"}
	for i := 0; i < 4; i++ {
		remote.Files = append(remote.Files, FileEntry{
			Path:   fmt.Sprintf("workspaces/f%d.txt", i),
			Size:   10,
			SHA256: fmt.Sprintf("sha%d", i),
		})
	}
	start := time.Now()
	_, _, err := s.pullFilesAgainstManifest(context.Background(), cli, "http://peer.local", "tok", "local", nil, remote, &Manifest{})
	if err == nil {
		t.Fatal("expected error")
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("expected sibling cancellation quickly, took %v", d)
	}
	if rt.sawCtx.Load() == 0 {
		t.Fatalf("expected sibling requests to observe context cancellation")
	}
}

func TestPushFilesAgainstManifest_CancelsSiblingsOnError(t *testing.T) {
	root := t.TempDir()
	wsDir := filepath.Join(root, "workspaces")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	local := &Manifest{HostID: "local"}
	for i := 0; i < 4; i++ {
		rel := fmt.Sprintf("workspaces/f%d.txt", i)
		data := []byte("content")
		if err := os.WriteFile(filepath.Join(root, rel), data, 0o644); err != nil {
			t.Fatal(err)
		}
		local.Files = append(local.Files, FileEntry{
			Path:   rel,
			Size:   int64(len(data)),
			SHA256: fmt.Sprintf("sha%d", i),
		})
	}
	s := &Syncer{cfg: &config.HubConfig{ProjectRoot: root}}
	rt := newFailFirstCancelTransport()
	cli := &http.Client{Transport: rt}

	start := time.Now()
	_, _, err := s.pushFilesAgainstManifest(context.Background(), cli, "http://peer.local", "tok", "local", nil, local, Manifest{})
	if err == nil {
		t.Fatal("expected error")
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("expected sibling cancellation quickly, took %v", d)
	}
	if rt.sawCtx.Load() == 0 {
		t.Fatalf("expected sibling requests to observe context cancellation")
	}
}

func makeBenchmarkManifestJSON(n int) []byte {
	files := make([]FileEntry, n)
	for i := 0; i < n; i++ {
		files[i] = FileEntry{
			Path:        fmt.Sprintf("workspaces/proj-%02d/file-%03d.md", i%10, i),
			Size:        4096 + int64(i),
			ModTimeUnix: 1735000000 + int64(i),
			SHA256:      "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		}
	}
	raw, _ := MarshalManifestJSON(&Manifest{
		HostID:      "peer-a",
		GeneratedAt: "2026-12-28T00:00:00Z",
		Files:       files,
	})
	return raw
}

func BenchmarkR29_DoPeerJSON_Chunked64KB(b *testing.B) {
	payload := makeBenchmarkManifestJSON(450)
	cli := &http.Client{Transport: &fixedBodyTransport{body: payload, contentLength: -1, contentType: "application/json"}}
	ctx := context.Background()
	var out Manifest
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := doJSONRequestWithOptions(ctx, cli, http.MethodGet, "http://peer.local/api/sync/manifest", "tok", nil, &out, false, nil); err != nil {
			b.Fatalf("doJSONRequestWithOptions: %v", err)
		}
	}
}

func BenchmarkR29_PushPeerFileWithGzip_RespPool(b *testing.B) {
	respPayload := []byte(`{"ok":true}`)
	cli := &http.Client{Transport: &fixedBodyTransport{body: respPayload, contentLength: -1, contentType: "application/json"}}
	ctx := context.Background()
	entry := FileEntry{Path: "workspaces/a.txt", Size: 12, ModTimeUnix: 1735000000, SHA256: "abc"}
	data := []byte("hello world\n")
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := pushPeerFileWithGzip(ctx, cli, "http://peer.local", "tok", "host-a", entry, data, false); err != nil {
			b.Fatalf("pushPeerFileWithGzip: %v", err)
		}
	}
}
