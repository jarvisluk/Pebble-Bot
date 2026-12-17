package diaglog

import (
	"path/filepath"
	"testing"
)

func TestKitAliasSmoke(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "diag.jsonl"), DefaultCapacity)
	defer store.Close()
	store.Append(Entry{Level: LevelInfo, Source: "hub", Category: CategoryDesktop, Message: "smoke"})
	res := store.Query(QueryFilter{Limit: 10})
	if len(res.Entries) != 1 || res.Entries[0].Message != "smoke" {
		t.Fatalf("unexpected query result: %+v", res.Entries)
	}
}
