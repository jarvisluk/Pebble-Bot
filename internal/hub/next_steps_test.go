package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestExtractNextStepCard(t *testing.T) {
	t.Parallel()

	t.Run("valid object with defaults", func(t *testing.T) {
		raw := "I finished the draft.\n\n```pebble-next\n{\"title\":\"Choose next step\",\"options\":[{\"label\":\"Ship it\",\"description\":\"Push PR now\",\"prompt\":\"Open a pull request with these changes.\"},{\"label\":\"Add tests\",\"prompt\":\"Write unit tests first.\"}]}\n```\n"
		clean, card := extractNextStepCard(raw)
		if clean != "I finished the draft." {
			t.Fatalf("unexpected cleanText: %q", clean)
		}
		if card == nil {
			t.Fatal("expected non-nil card")
		}
		if card.Title != "Choose next step" {
			t.Fatalf("unexpected title: %q", card.Title)
		}
		if len(card.Options) != 2 {
			t.Fatalf("expected 2 options, got %d", len(card.Options))
		}
		if card.Options[0].ID != "a" || card.Options[0].Style != "primary" || card.Options[0].Label != "Ship it" || card.Options[0].Description != "Push PR now" {
			t.Fatalf("unexpected option[0]: %+v", card.Options[0])
		}
		if card.Options[1].ID != "b" || card.Options[1].Style != "secondary" || card.Options[1].Label != "Add tests" {
			t.Fatalf("unexpected option[1]: %+v", card.Options[1])
		}
	})

	t.Run("valid bare array", func(t *testing.T) {
		raw := "Ready.\n```pebble-next\n[{\"id\":\"fast\",\"label\":\"Quick fix\",\"prompt\":\"Apply quick fix\",\"style\":\"secondary\"},{\"id\":\"full\",\"label\":\"Full refactor\",\"prompt\":\"Do full refactor\",\"style\":\"primary\"}]\n```"
		clean, card := extractNextStepCard(raw)
		if clean != "Ready." {
			t.Fatalf("unexpected cleanText: %q", clean)
		}
		if card == nil || len(card.Options) != 2 || card.Options[0].ID != "fast" || card.Options[0].Style != "secondary" || card.Options[1].ID != "full" || card.Options[1].Style != "primary" {
			t.Fatalf("unexpected card: %+v", card)
		}
	})

	t.Run("malformed JSON strips broken fence", func(t *testing.T) {
		raw := "Here is the summary.\n\n```pebble-next\n{\"title\":\"Broken\", options: [}\n```"
		clean, card := extractNextStepCard(raw)
		if card != nil {
			t.Fatalf("expected nil card, got %+v", card)
		}
		if clean != "Here is the summary." {
			t.Fatalf("expected broken fence stripped, got %q", clean)
		}
	})

	t.Run("wrong option count strips fence", func(t *testing.T) {
		for _, body := range []string{
			`{"options":[{"label":"Only one","prompt":"Do one"}]}`,
			`{"options":[{"label":"One","prompt":"P1"},{"label":"Two","prompt":"P2"},{"label":"Three","prompt":"P3"}]}`,
		} {
			raw := "Summary text.\n```pebble-next\n" + body + "\n```"
			clean, card := extractNextStepCard(raw)
			if card != nil {
				t.Fatalf("expected nil card for %s, got %+v", body, card)
			}
			if clean != "Summary text." {
				t.Fatalf("expected fence stripped, got %q", clean)
			}
		}
	})

	t.Run("unclosed fence strips broken tail", func(t *testing.T) {
		raw := "Done with analysis.\n\n```pebble-next\n{\"title\":\"Cut off\",\"options\":[{\"label\":\"A\""
		clean, card := extractNextStepCard(raw)
		if card != nil {
			t.Fatalf("expected nil card, got %+v", card)
		}
		if clean != "Done with analysis." {
			t.Fatalf("expected unclosed fence stripped, got %q", clean)
		}
	})

	t.Run("empty body guard preserves original text on invalid fence", func(t *testing.T) {
		raw := "```pebble-next\nnot valid json\n```"
		clean, card := extractNextStepCard(raw)
		if card != nil {
			t.Fatalf("expected nil card, got %+v", card)
		}
		if clean != raw {
			t.Fatalf("expected original text preserved when stripping would empty body, got %q", clean)
		}
	})

	t.Run("non-trailing fence left untouched", func(t *testing.T) {
		raw := "Example:\n```pebble-next\n[{\"label\":\"A\",\"prompt\":\"PA\"},{\"label\":\"B\",\"prompt\":\"PB\"}]\n```\nMore text after."
		clean, card := extractNextStepCard(raw)
		if card != nil {
			t.Fatalf("expected nil card for non-trailing fence, got %+v", card)
		}
		if clean != raw {
			t.Fatalf("expected untouched text, got %q", clean)
		}
	})
}

func TestLiveAppendTextNextStepFenceHoldback(t *testing.T) {
	t.Parallel()
	h := &Hub{subs: make(map[uint64]chan Event)}
	subID, ch := h.Subscribe()
	defer h.Unsubscribe(subID)

	lane := &botLane{bot: config.BotConfig{ID: "bot1"}}
	h.startLiveTurn(lane, "ses_1", 1, time.Now())

	chunks := []string{
		"Here is the answer.\n\n",
		"`",
		"``pebble-",
		"next\n",
		`{"title":"Next","options":[{"id":"a","label":"Run tests","prompt":"Run tests"},{"id":"b","label":"Deploy","prompt":"Deploy"}]}`,
		"\n```",
	}
	for _, c := range chunks {
		h.liveAppendText(lane, c)
	}
	snap := h.endLiveTurn(lane)

	var streamed strings.Builder
	for {
		select {
		case evt := <-ch:
			if evt.Type == "turn_chunk" {
				switch payload := evt.Payload.(type) {
				case liveTurnChunkPayload:
					streamed.WriteString(payload.Chunk)
				case map[string]any:
					if c, ok := payload["chunk"].(string); ok {
						streamed.WriteString(c)
					}
				}
			}
		default:
			goto drained
		}
	}
drained:
	if strings.Contains(streamed.String(), "pebble-next") || strings.Contains(streamed.String(), "Run tests") {
		t.Fatalf("raw next-step fence leaked into live chunks: %q", streamed.String())
	}
	if strings.TrimSpace(streamed.String()) != "Here is the answer." {
		t.Fatalf("unexpected streamed prose: %q", streamed.String())
	}
	if strings.Contains(snap.activeProse, "pebble-next") {
		t.Fatalf("raw next-step fence leaked into activeProse: %q", snap.activeProse)
	}
	clean, card := extractNextStepCard(snap.activeProseFull)
	if clean != "Here is the answer." || card == nil || len(card.Options) != 2 {
		t.Fatalf("activeProseFullBuf should preserve full text for extraction; got activeProseFull=%q clean=%q card=%+v", snap.activeProseFull, clean, card)
	}

	// Non-matching backticks (normal code block) must flush immediately.
	h.startLiveTurn(lane, "ses_1", 2, time.Now())
	codeChunks := []string{"Code:\n", "``", "`go\n", "fmt.Println(1)\n", "```", "\nDone."}
	for _, c := range codeChunks {
		h.liveAppendText(lane, c)
	}
	snap2 := h.endLiveTurn(lane)
	if !strings.Contains(snap2.activeProse, "```go\nfmt.Println(1)\n```\nDone.") {
		t.Fatalf("normal code fence was not flushed to activeProse: %q", snap2.activeProse)
	}
}

type nextStepFakeHarness struct {
	mu      sync.Mutex
	prompts []string
	replies []string
}

func (f *nextStepFakeHarness) Kind() string                           { return "fake" }
func (f *nextStepFakeHarness) Label() string                          { return "fake" }
func (f *nextStepFakeHarness) Models(context.Context) ([]string, error) { return []string{"m1"}, nil }
func (f *nextStepFakeHarness) Close()                                 {}
func (f *nextStepFakeHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	f.mu.Lock()
	idx := len(f.prompts)
	f.prompts = append(f.prompts, opts.Prompt)
	reply := "done"
	if idx < len(f.replies) {
		reply = f.replies[idx]
	}
	f.mu.Unlock()
	if opts.OnText != nil {
		opts.OnText(reply)
	}
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "ses_ns", Provider: "fake", Model: "m1", Text: reply}, nil
}

func TestHubTurnExtractsNextStepsAndSelectNextStep(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	ws, sharedDir := filepath.Join(tmp, "ws"), filepath.Join(tmp, "_shared")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sharedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	if err != nil {
		t.Fatal(err)
	}
	fh := &nextStepFakeHarness{
		replies: []string{
			"Draft ready.\n\n```pebble-next\n{\"title\":\"Next move\",\"options\":[{\"id\":\"a\",\"label\":\"Ship\",\"prompt\":\"Ship the release now\"},{\"id\":\"b\",\"label\":\"Test\",\"prompt\":\"Run the full test suite\"}]}\n```",
			"Shipping now!",
		},
	}
	reg := harness.NewRegistry()
	reg.Register(fh)
	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      sharedDir,
		StateFile:      filepath.Join(tmp, "sessions.json"),
		MessagesDir:    filepath.Join(tmp, "messages"),
		ConfigPath:     filepath.Join(tmp, "bots.json"),
		DefaultHarness: "fake",
		DefaultModel:   "m1",
		Bots:           []config.BotConfig{{ID: "bot1", Name: "Bot1", Workspace: ws, Harness: "fake", Model: "m1"}},
	}
	h := New(cfg, store, msgStore, reg)
	defer h.Close()

	_, err = h.Send(context.Background(), "bot1", "Prepare release", SendOptions{Source: "web"})
	if err != nil {
		t.Fatalf("Send failed: %v", err)
	}
	msgs, err := store.ListMessages("bot1", 20)
	if err != nil {
		t.Fatal(err)
	}
	var asst state.ChatMessage
	for _, m := range msgs {
		if m.Role == "assistant" {
			asst = m
		}
	}
	if asst.ID == "" {
		t.Fatalf("expected assistant message, got %+v", msgs)
	}
	if asst.Text != "Draft ready." {
		t.Fatalf("expected stripped assistant text, got %q", asst.Text)
	}
	if asst.NextSteps == nil || len(asst.NextSteps.Options) != 2 || asst.NextSteps.Title != "Next move" {
		t.Fatalf("expected extracted NextSteps, got %+v", asst.NextSteps)
	}

	if _, _, err := h.SelectNextStep(context.Background(), asst.ID, "missing", "web"); !errors.Is(err, ErrNextStepInvalidOption) {
		t.Fatalf("expected ErrNextStepInvalidOption, got %v", err)
	}
	if _, _, err := h.SelectNextStep(context.Background(), "msg_missing", "a", "web"); !errors.Is(err, ErrNextStepNotFound) {
		t.Fatalf("expected ErrNextStepNotFound, got %v", err)
	}

	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	updated, woke, err := h.SelectNextStep(context.Background(), asst.ID, "a", "")
	if err != nil {
		t.Fatalf("SelectNextStep failed: %v", err)
	}
	if !woke {
		t.Fatal("expected woke=true")
	}
	if updated.NextSteps == nil || updated.NextSteps.SelectedOptionID != "a" || updated.NextSteps.SelectedLabel != "Ship" || updated.NextSteps.SelectedAt == "" {
		t.Fatalf("unexpected updated NextSteps: %+v", updated.NextSteps)
	}
	if _, _, err := h.SelectNextStep(context.Background(), asst.ID, "b", "web"); !errors.Is(err, ErrNextStepAlreadySelected) {
		t.Fatalf("expected ErrNextStepAlreadySelected on double-click, got %v", err)
	}

	// Wait for the follow-up turn to complete and verify it ran as a real user message.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		fh.mu.Lock()
		n := len(fh.prompts)
		fh.mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	fh.mu.Lock()
	if len(fh.prompts) < 2 || fh.prompts[1] != "Ship the release now" {
		t.Fatalf("expected follow-up prompt dispatched, got %+v", fh.prompts)
	}
	fh.mu.Unlock()

	// Verify message_updated broadcast occurred.
	sawUpdated := false
	for {
		select {
		case ev := <-evCh:
			if ev.Type == "message_updated" {
				sawUpdated = true
			}
		default:
			goto doneEv
		}
	}
doneEv:
	if !sawUpdated {
		t.Fatal("expected message_updated broadcast after SelectNextStep")
	}
}
