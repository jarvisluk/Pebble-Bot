package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func setupMultiBotSwitchServer(t testing.TB, botCount int) (*HTTPServer, []string, func()) {
	t.Helper()
	tmp := t.TempDir()
	sharedDir := filepath.Join(tmp, "workspaces", "_shared")
	if err := os.MkdirAll(sharedDir, 0o755); err != nil {
		t.Fatal(err)
	}

	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	if err != nil {
		store.Close()
		t.Fatal(err)
	}

	bots := make([]config.BotConfig, 0, botCount)
	botIDs := make([]string, 0, botCount)
	for i := range botCount {
		id := fmt.Sprintf("bot-%d", i+1)
		wsDir := filepath.Join(tmp, "workspaces", id)
		if err := os.MkdirAll(wsDir, 0o755); err != nil {
			store.Close()
			t.Fatal(err)
		}
		fileName := fmt.Sprintf("%s-notes.md", id)
		content := fmt.Sprintf("# %s\nBOT_MARKER:%s\n", id, id)
		if err := os.WriteFile(filepath.Join(wsDir, fileName), []byte(content), 0o644); err != nil {
			store.Close()
			t.Fatal(err)
		}
		for m := range 5 {
			if _, err := store.AppendMessage(state.ChatMessage{
				BotID: id,
				Role:  "assistant",
				Text:  fmt.Sprintf("MSG_MARKER:%s:%d", id, m),
			}); err != nil {
				store.Close()
				t.Fatal(err)
			}
		}
		bots = append(bots, config.BotConfig{
			ID:        id,
			Name:      fmt.Sprintf("Bot %d", i+1),
			Workspace: wsDir,
			Harness:   "opencode",
		})
		botIDs = append(botIDs, id)
	}

	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   sharedDir,
		StateFile:   filepath.Join(tmp, "sessions.json"),
		MessagesDir: filepath.Join(tmp, "messages"),
		Bots:        bots,
	}
	h := hub.New(cfg, store, msgStore, reg)
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: "stress-token"})

	cleanup := func() {
		_ = srv.Shutdown(t.Context())
		h.Close()
		_ = store.Close()
	}
	return srv, botIDs, cleanup
}

func TestStageBotSwitchConcurrentStress(t *testing.T) {
	t.Parallel()
	const (
		botCount   = 6
		workers    = 24
		iterations = 40
	)
	srv, botIDs, cleanup := setupMultiBotSwitchServer(t, botCount)
	defer cleanup()

	doGet := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Origin", "http://127.0.0.1:3789")
		req.Header.Set("Authorization", "Bearer stress-token")
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		return rec
	}

	var totalReqs atomic.Int64
	var wg sync.WaitGroup
	errCh := make(chan error, workers*iterations)

	for w := range workers {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			for i := range iterations {
				botID := botIDs[(workerID+i)%len(botIDs)]
				otherID := botIDs[(workerID+i+1)%len(botIDs)]

				msgRec := doGet("/api/bots/" + botID + "/messages?limit=200")
				totalReqs.Add(1)
				if msgRec.Code != http.StatusOK {
					errCh <- fmt.Errorf("messages %s: status %d", botID, msgRec.Code)
					return
				}
				var msgResp struct {
					Messages []state.ChatMessage `json:"messages"`
				}
				if err := json.Unmarshal(msgRec.Body.Bytes(), &msgResp); err != nil {
					errCh <- fmt.Errorf("messages %s decode: %w", botID, err)
					return
				}
				if len(msgResp.Messages) != 5 {
					errCh <- fmt.Errorf("messages %s len=%d want 5", botID, len(msgResp.Messages))
					return
				}
				for _, m := range msgResp.Messages {
					if !strings.Contains(m.Text, "MSG_MARKER:"+botID+":") {
						errCh <- fmt.Errorf("cross-bot message leak for %s: %q", botID, m.Text)
						return
					}
				}

				taskRec := doGet("/api/bots/" + botID + "/tasks?limit=50")
				totalReqs.Add(1)
				if taskRec.Code != http.StatusOK {
					errCh <- fmt.Errorf("tasks %s: status %d", botID, taskRec.Code)
					return
				}

				cmdRec := doGet("/api/bots/" + botID + "/commands")
				totalReqs.Add(1)
				if cmdRec.Code != http.StatusOK {
					errCh <- fmt.Errorf("commands %s: status %d", botID, cmdRec.Code)
					return
				}

				filesRec := doGet("/api/bots/" + botID + "/files")
				totalReqs.Add(1)
				if filesRec.Code != http.StatusOK {
					errCh <- fmt.Errorf("files %s: status %d", botID, filesRec.Code)
					return
				}
				filesBody := filesRec.Body.String()
				if !strings.Contains(filesBody, botID+"-notes.md") || strings.Contains(filesBody, otherID+"-notes.md") {
					errCh <- fmt.Errorf("cross-bot files leak for %s: %s", botID, filesBody)
					return
				}

				contentRec := doGet("/api/bots/" + botID + "/files/content?path=" + botID + "-notes.md")
				totalReqs.Add(1)
				if contentRec.Code != http.StatusOK {
					errCh <- fmt.Errorf("file content %s: status %d", botID, contentRec.Code)
					return
				}
				if !strings.Contains(contentRec.Body.String(), "BOT_MARKER:"+botID) {
					errCh <- fmt.Errorf("cross-bot file content leak for %s: %s", botID, contentRec.Body.String())
					return
				}
			}
		}(w)
	}

	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
	wantReqs := int64(workers * iterations * 5)
	if got := totalReqs.Load(); got != wantReqs {
		t.Fatalf("total requests = %d, want %d", got, wantReqs)
	}
}

func BenchmarkStageBotSwitchBurst(b *testing.B) {
	srv, botIDs, cleanup := setupMultiBotSwitchServer(b, 6)
	defer cleanup()

	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		i := 0
		for pb.Next() {
			botID := botIDs[i%len(botIDs)]
			i++
			for _, path := range []string{
				"/api/bots/" + botID + "/messages?limit=200",
				"/api/bots/" + botID + "/tasks?limit=50",
				"/api/bots/" + botID + "/files",
				"/api/bots/" + botID + "/files/content?path=" + botID + "-notes.md",
			} {
				req := httptest.NewRequest(http.MethodGet, path, nil)
				req.Host = "127.0.0.1:3789"
				req.Header.Set("Origin", "http://127.0.0.1:3789")
				req.Header.Set("Authorization", "Bearer stress-token")
				rec := httptest.NewRecorder()
				srv.srv.Handler.ServeHTTP(rec, req)
				if rec.Code != http.StatusOK {
					b.Fatalf("GET %s status = %d", path, rec.Code)
				}
			}
		}
	})
}
