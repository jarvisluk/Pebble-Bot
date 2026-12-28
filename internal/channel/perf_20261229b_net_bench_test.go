package channel

import (
	"bot-hub/internal/config"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func BenchmarkPerf20261229bMergeFastPeerSyncTask(b *testing.B) {
	prev := fastPeerSyncTask{
		peer:       config.SyncPeerConfig{ID: "peer-1", URL: "http://127.0.0.1:8080"},
		doMessages: true,
		msgUIDs:    []string{"m1", "m2", "m3", "m4", "m5", "m6", "m7", "m8"},
	}
	next := fastPeerSyncTask{
		peer:       config.SyncPeerConfig{ID: "peer-1", URL: "http://127.0.0.1:8080"},
		doMessages: true,
		msgUIDs:    []string{"m7", "m8", "m9", "m10", "m11", "m12"},
	}
	b.ReportAllocs()
	for b.Loop() {
		out := mergeFastPeerSyncTask(prev, next)
		if len(out.msgUIDs) != 12 {
			b.Fatalf("unexpected len %d", len(out.msgUIDs))
		}
	}
}

func BenchmarkPerf20261229bMergeFastPeerSyncTask_EmptyPrev(b *testing.B) {
	prev := fastPeerSyncTask{
		peer:       config.SyncPeerConfig{ID: "peer-1", URL: "http://127.0.0.1:8080"},
		doMessages: true,
	}
	next := fastPeerSyncTask{
		peer:       config.SyncPeerConfig{ID: "peer-1", URL: "http://127.0.0.1:8080"},
		doMessages: true,
		msgUIDs:    []string{"m1", "m2", "m3", "m4"},
	}
	b.ReportAllocs()
	for b.Loop() {
		out := mergeFastPeerSyncTask(prev, next)
		if len(out.msgUIDs) != 4 {
			b.Fatalf("unexpected len %d", len(out.msgUIDs))
		}
	}
}

func BenchmarkPerf20261229bHealthCacheWriteAndParse(b *testing.B) {
	body := []byte(`{"healthy":true,"checkedAt":"2026-12-29T00:00:00Z","stuckSec":300,"summary":{"bots":2},"issues":[]}`)
	req := httptest.NewRequest(http.MethodGet, "/api/health?stuckSec=300&checkHarnesses=false", nil)
	b.ReportAllocs()
	for b.Loop() {
		w := httptest.NewRecorder()
		writeHealthJSONBytes(w, body)
		stuckSec, checkHarnesses, fresh := parseHealthQuery(req)
		if stuckSec != 300 || checkHarnesses || fresh {
			b.Fatalf("unexpected query parse: %d %v %v", stuckSec, checkHarnesses, fresh)
		}
	}
}

func BenchmarkPerf20261229bHealthCacheHit_TTL(b *testing.B) {
	s := &HTTPServer{healthCacheTTL: 30 * time.Second}
	body := []byte(`{"healthy":true}`)
	key := healthCacheKey{stuckSec: 300, checkHarnesses: true, principalKind: principalAdmin}
	s.storeCachedHealthBody(key, s.healthCacheTTL, body)
	now := time.Now()
	b.ReportAllocs()
	for b.Loop() {
		if got, ok := s.getCachedHealthBody(key, s.healthCacheTTL, now); !ok || len(got) == 0 {
			b.Fatal("expected cache hit")
		}
	}
}
