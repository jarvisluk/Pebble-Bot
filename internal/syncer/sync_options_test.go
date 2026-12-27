package syncer

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestSyncerManifestCacheKeyIncludesMedia(t *testing.T) {
	t.Parallel()

	var withMediaHits, withoutMediaHits atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/sync/manifest" {
			http.NotFound(w, r)
			return
		}
		incMedia := r.URL.Query().Get("media") == "1"
		etag := `"no-media-etag"`
		files := []FileEntry{{Path: "workspaces/alpha/note.md", SHA256: "aaa", Size: 3}}
		if incMedia {
			withMediaHits.Add(1)
			etag = `"with-media-etag"`
			files = append(files, FileEntry{Path: config.DefaultMediaRelDir + "/shot.png", SHA256: "bbb", Size: 4})
		} else {
			withoutMediaHits.Add(1)
		}
		w.Header().Set("ETag", etag)
		if r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(Manifest{HostID: "peer-1", Files: files})
	}))
	defer ts.Close()

	svc := New(&config.HubConfig{})
	ctx := context.Background()

	// Fetch with media=1, then without media: ETags must not cross-contaminate.
	mWith, err := svc.fetchPeerManifest(ctx, ts.Client(), ts.URL, "tok", true)
	tbMust(t, err)
	if len(mWith.Files) != 2 {
		t.Fatalf("expected 2 files with media=1, got %+v", mWith.Files)
	}

	mWithout, err := svc.fetchPeerManifest(ctx, ts.Client(), ts.URL, "tok", false)
	tbMust(t, err)
	if len(mWithout.Files) != 1 || mWithout.Files[0].Path != "workspaces/alpha/note.md" {
		t.Fatalf("expected 1 non-media file with includeMedia=false, got %+v", mWithout.Files)
	}

	// Second fetch of each mode should hit 304 independently without returning the wrong manifest.
	mWith2, err := svc.fetchPeerManifest(ctx, ts.Client(), ts.URL, "tok", true)
	tbMust(t, err)
	if len(mWith2.Files) != 2 {
		t.Fatalf("expected cached 2 files with media=1, got %+v", mWith2.Files)
	}
	mWithout2, err := svc.fetchPeerManifest(ctx, ts.Client(), ts.URL, "tok", false)
	tbMust(t, err)
	if len(mWithout2.Files) != 1 {
		t.Fatalf("expected cached 1 file with includeMedia=false, got %+v", mWithout2.Files)
	}
	if withMediaHits.Load() != 2 || withoutMediaHits.Load() != 2 {
		t.Fatalf("expected 2 hits each, got withMedia=%d withoutMedia=%d", withMediaHits.Load(), withoutMediaHits.Load())
	}
}

func TestSyncerPullSkipMessagesIgnoresOldServerMessagesAndCursor(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	st, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	tbMust(t, err)
	t.Cleanup(func() { _ = st.Close() })

	var sawSkipMessagesQuery atomic.Bool
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/sync/portable":
			_ = json.NewEncoder(w).Encode(config.PortableBundle{Version: 1, SourceHost: "old-peer"})
		case "/api/sync/manifest":
			_ = json.NewEncoder(w).Encode(Manifest{HostID: "old-peer", Files: nil})
		case "/api/sync/delta":
			if r.URL.Query().Get("skipMessages") == "1" {
				sawSkipMessagesQuery.Store(true)
			}
			// Simulate an OLD server that ignores ?skipMessages=1 and still returns
			// messages + a high NextMsgCursor alongside sessions/runs/acks.
			now := time.Now().UTC().Format(time.RFC3339Nano)
			_ = json.NewEncoder(w).Encode(state.SyncDelta{
				Messages: []state.SyncMessageRow{
					{
						BotID:      "assistant",
						SessionID:  "sess-1",
						MsgUID:     "old-srv-msg-1",
						OriginHost: "old-peer",
						Role:       "assistant",
						Text:       "should not be imported when SkipMessages=true",
						CreatedAt:  now,
					},
				},
				NextMsgCursor: 999,
				Sessions: []state.SyncSessionRow{
					{
						ID:           "sess-1",
						BotID:        "assistant",
						Title:        "Synced Session",
						Status:       "active",
						CreatedAt:    now,
						LastActiveAt: now,
					},
				},
				NextSessionCursor: now,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	cfg := &config.HubConfig{ProjectRoot: tmp, StateFile: filepath.Join(tmp, "state", "hub.db")}
	svc := NewWithStore(cfg, st)

	sum, err := svc.PullFromPeerWithOptions(context.Background(), ts.Client(), ts.URL, "", SyncOptions{
		SkipPortable: true,
		SkipMedia:    true,
		SkipMessages: true,
	})
	tbMust(t, err)
	if !sawSkipMessagesQuery.Load() {
		t.Fatalf("expected GET /api/sync/delta to include skipMessages=1")
	}
	if sum.MessagesSynced != 0 {
		t.Fatalf("expected MessagesSynced=0 when SkipMessages=true, got %d", sum.MessagesSynced)
	}
	if sum.SessionsSynced != 1 {
		t.Fatalf("expected SessionsSynced=1 even when SkipMessages=true, got %d", sum.SessionsSynced)
	}
	msgs, err := st.ListMessages("assistant", 10)
	tbMust(t, err)
	if len(msgs) != 0 {
		t.Fatalf("old server messages must not be imported when SkipMessages=true, got %+v", msgs)
	}
	if cur := st.GetMeta("sync_cursor:pull_msg:old-peer"); cur != "" {
		t.Fatalf("pull_msg cursor must not advance when SkipMessages=true, got %q", cur)
	}
	if cur := st.GetMeta("sync_cursor:pull_session:old-peer"); cur == "" {
		t.Fatalf("expected pull_session cursor to advance")
	}
}

func TestSyncerPushSkipMessagesAndSkipMedia(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	wsFile := filepath.Join(tmp, "workspaces", "assistant", "hello.md")
	mediaFile := filepath.Join(tmp, config.DefaultMediaRelDir, "pic.png")
	tbMust(t, os.MkdirAll(filepath.Dir(wsFile), 0o755))
	tbMust(t, os.MkdirAll(filepath.Dir(mediaFile), 0o755))
	tbMust(t, os.WriteFile(wsFile, []byte("workspace doc"), 0o644))
	tbMust(t, os.WriteFile(mediaFile, []byte("png bytes"), 0o644))

	st, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	tbMust(t, err)
	t.Cleanup(func() { _ = st.Close() })
	_, err = st.EnsureActiveSession("assistant", "opencode", "gpt-5")
	tbMust(t, err)
	_, err = st.AppendMessage(state.ChatMessage{
		BotID:      "assistant",
		Role:       "user",
		Text:       "local message should be skipped",
		OriginHost: "local-host",
	})
	tbMust(t, err)

	var pushedFiles []string
	var pushedDeltaMsgs int
	var pushedDeltaSessions int
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/sync/manifest":
			if r.URL.Query().Get("media") == "1" {
				t.Errorf("expected manifest request without media=1 when SkipMedia=true")
			}
			_ = json.NewEncoder(w).Encode(Manifest{HostID: "remote-peer", Files: nil})
		case "/api/sync/file":
			pushedFiles = append(pushedFiles, r.URL.Query().Get("path"))
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case "/api/sync/delta":
			var d state.SyncDelta
			_ = json.NewDecoder(r.Body).Decode(&d)
			pushedDeltaMsgs += len(d.Messages)
			pushedDeltaSessions += len(d.Sessions)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "sessionsSynced": len(d.Sessions)})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	cfg := &config.HubConfig{ProjectRoot: tmp, StateFile: filepath.Join(tmp, "state", "hub.db")}
	svc := NewWithStore(cfg, st)

	sum, err := svc.PushToPeerWithOptions(context.Background(), ts.Client(), ts.URL, "", SyncOptions{
		SkipPortable: true,
		SkipMedia:    true,
		SkipMessages: true,
	})
	tbMust(t, err)
	if sum.FilesSynced != 1 || len(pushedFiles) != 1 || pushedFiles[0] != "workspaces/assistant/hello.md" {
		t.Fatalf("expected only workspace file pushed (media skipped), got files=%v sum=%+v", pushedFiles, sum)
	}
	if pushedDeltaMsgs != 0 {
		t.Fatalf("expected 0 messages pushed when SkipMessages=true, got %d", pushedDeltaMsgs)
	}
	if pushedDeltaSessions == 0 {
		t.Fatalf("expected sessions to still be pushed when SkipMessages=true")
	}
	if cur := st.GetMeta("sync_cursor:push_msg:remote-peer"); cur != "" {
		t.Fatalf("push_msg cursor must not advance when SkipMessages=true, got %q", cur)
	}
}
