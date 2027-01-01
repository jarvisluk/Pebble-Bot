package hub

import (
	"testing"
)

func TestCardSettingsHostCacheStatsTracking(t *testing.T) {
	ResetCardSettingsHostCacheStats()
	var h Hub
	cache := map[string]*RemoteHostSettingsSnapshot{
		"peer-a": {HostID: "peer-a", Name: "Peer A"},
	}

	// Cache hit (case-insensitive key match).
	if got := h.fetchRemoteHostSnapshotCached(" Peer-A ", cache); got == nil || got.HostID != "peer-a" {
		t.Fatalf("expected cached snapshot hit, got %+v", got)
	}
	// Empty host ID should not count as hit or miss.
	if got := h.fetchRemoteHostSnapshotCached("  ", cache); got != nil {
		t.Fatalf("expected nil for empty hostID, got %+v", got)
	}
	// Cache miss with no peer transport configured -> fetch error, cached as nil.
	if got := h.fetchRemoteHostSnapshotCached("peer-missing", cache); got != nil {
		t.Fatalf("expected nil on missing peer fetch, got %+v", got)
	}
	// Subsequent lookup of failed key should be a cache hit.
	if got := h.fetchRemoteHostSnapshotCached("peer-missing", cache); got != nil {
		t.Fatalf("expected nil cached entry hit, got %+v", got)
	}

	st := GetCardSettingsHostCacheStats()
	if st.CacheHits != 2 || st.CacheMisses != 1 || st.FetchErrors != 1 {
		t.Fatalf("unexpected cache stats: %+v", st)
	}
	if st.TotalFetchDurationNs < 0 || st.LastFetchDurationNs < 0 {
		t.Fatalf("expected non-negative duration metrics: %+v", st)
	}
}
