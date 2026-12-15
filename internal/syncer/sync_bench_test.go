package syncer

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func BenchmarkPullFromPeer_50FilesAnd500Msgs(b *testing.B) {
	ctx := context.Background()
	remoteRoot := b.TempDir()
	localRoot := b.TempDir()

	remoteStore, err := state.NewStore(filepath.Join(remoteRoot, "state", "sessions.json"))
	if err != nil {
		b.Fatalf("open remote store: %v", err)
	}
	defer remoteStore.Close()

	for i := 0; i < 50; i++ {
		p := filepath.Join(remoteRoot, "workspaces", "bot-a", fmt.Sprintf("file-%02d.txt", i))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			b.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(p, []byte(fmt.Sprintf("payload-%d-%s", i, string(make([]byte, 4096)))), 0o644); err != nil {
			b.Fatalf("write: %v", err)
		}
	}
	msgs := make([]state.SyncMessageRow, 0, 500)
	baseTime := time.Now().UTC().Add(-time.Hour)
	for i := 0; i < 500; i++ {
		msgs = append(msgs, state.SyncMessageRow{
			MsgUID:     fmt.Sprintf("msg-%04d", i),
			SessionID:  "sess-bench",
			BotID:      "bot-a",
			Turn:       i + 1,
			Role:       "user",
			Text:       fmt.Sprintf("benchmark message %d", i),
			OriginHost: "remote-host",
			CreatedAt:  baseTime.Add(time.Duration(i) * time.Second).Format(time.RFC3339Nano),
		})
	}
	if _, err := remoteStore.ImportMessages(msgs); err != nil {
		b.Fatalf("seed msgs: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/sync/portable":
			_ = json.NewEncoder(w).Encode(config.PortableBundle{SourceHost: "remote-host"})
		case "/api/sync/manifest":
			m, _ := BuildManifest(remoteRoot, "remote-host", true)
			_ = json.NewEncoder(w).Encode(m)
		case "/api/sync/file":
			rel := r.URL.Query().Get("path")
			data, entry, ferr := ReadSyncedFile(remoteRoot, rel)
			if ferr != nil {
				http.Error(w, ferr.Error(), http.StatusNotFound)
				return
			}
			w.Header().Set("X-Sync-SHA256", entry.SHA256)
			_, _ = w.Write(data)
		case "/api/sync/delta":
			after := int64(0)
			_, _ = fmt.Sscanf(r.URL.Query().Get("afterMsgId"), "%d", &after)
			rows, next, _ := remoteStore.ExportMessagesSinceExcludingOrigin(after, 1000, "")
			_ = json.NewEncoder(w).Encode(state.SyncDelta{Messages: rows, NextMsgCursor: next})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		iterRoot := filepath.Join(localRoot, fmt.Sprintf("iter-%d", i))
		localStore, err := state.NewStore(filepath.Join(iterRoot, "state", "sessions.json"))
		if err != nil {
			b.Fatalf("open local store: %v", err)
		}
		localSync := NewWithStore(&config.HubConfig{ProjectRoot: iterRoot}, localStore)
		localSync.SetApplyPortableFunc(func(bundle config.PortableBundle) (bool, []string, []string, *config.HubConfig, error) {
			return false, nil, nil, &config.HubConfig{ProjectRoot: iterRoot}, nil
		})
		b.StartTimer()

		sum, err := localSync.PullFromPeer(ctx, srv.Client(), srv.URL, "")
		if err != nil {
			b.Fatalf("PullFromPeer: %v", err)
		}
		if sum.FilesSynced != 50 || sum.MessagesSynced != 500 {
			b.Fatalf("unexpected summary: files=%d msgs=%d", sum.FilesSynced, sum.MessagesSynced)
		}
		b.StopTimer()
		_ = localStore.Close()
	}
}
