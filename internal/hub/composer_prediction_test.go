package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type composerPredFakeRunner struct {
	kind  string
	reply func(prompt string) string
}

func (f *composerPredFakeRunner) Kind() string                           { return f.kind }
func (f *composerPredFakeRunner) Label() string                          { return f.kind }
func (f *composerPredFakeRunner) Models(context.Context) ([]string, error) { return nil, nil }
func (f *composerPredFakeRunner) Close()                                 {}
func (f *composerPredFakeRunner) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	text := "Should we deploy to staging first or go straight to prod?"
	if f.reply != nil {
		text = f.reply(opts.Prompt)
	}
	sessID := opts.SessionID
	if sessID == "" {
		sessID = "rt_ses_" + opts.Bot.ID
	}
	return &harness.TurnResult{
		BotID:     opts.Bot.ID,
		SessionID: sessID,
		Text:      text,
	}, nil
}

func newComposerPredTestHub(t *testing.T, bgServerURL string, runner *composerPredFakeRunner) (*Hub, string) {
	t.Helper()
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "bots.json")
	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		ConfigPath:     cfgPath,
		SharedDir:      filepath.Join(tmp, "_shared"),
		StateFile:      filepath.Join(tmp, "sessions.json"),
		DefaultHarness: runner.Kind(),
		Bots: []config.BotConfig{
			{
				ID:        "alpha",
				Name:      "Alpha",
				Workspace: filepath.Join(tmp, "workspaces", "alpha"),
				Harness:   runner.Kind(),
			},
		},
	}
	if bgServerURL != "" {
		cfg.BackgroundModel = &config.BackgroundModelConfig{
			Provider: config.BackgroundModelProviderOpenAI,
			BaseURL:  bgServerURL,
			Model:    "gpt-4o-mini",
			APIKey:   "test-key",
		}
	}
	rawCfg, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	if err := os.WriteFile(cfgPath, rawCfg, 0o600); err != nil {
		t.Fatalf("save config: %v", err)
	}
	reg := harness.NewRegistry()
	reg.Register(runner)
	st, err := state.NewStore(cfg.StateFile)
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	h := New(cfg, st, nil, reg)
	t.Cleanup(func() { h.Close() })
	return h, cfgPath
}

func waitComposerPredictionEvent(t *testing.T, ch <-chan Event, timeout time.Duration, match func(ComposerPrediction) bool) ComposerPrediction {
	t.Helper()
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		select {
		case ev := <-ch:
			if ev.Type != "composer_prediction" {
				continue
			}
			pred, ok := ev.Payload.(ComposerPrediction)
			if !ok {
				continue
			}
			if match == nil || match(pred) {
				return pred
			}
		case <-deadline.C:
			t.Fatal("timed out waiting for composer_prediction event")
		}
	}
}

func TestComposerPredictionParseAndSanitize(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "plain json",
			raw:  `{"prediction":"先发 staging 验证下"}`,
			want: "先发 staging 验证下",
		},
		{
			name: "fenced json with quotes and newlines",
			raw:  "```json\n{\"prediction\": \"\\\"Deploy to staging\\nfirst\\\"\"}\n```",
			want: "Deploy to staging first",
		},
		{
			name: "chinese corner quotes",
			raw:  `{"prediction":"「直接合并到 main 吧」"}`,
			want: "直接合并到 main 吧",
		},
		{
			name: "intentional silence empty",
			raw:  `{"prediction":""}`,
			want: "",
		},
		{
			name: "no reply rejected",
			raw:  `{"prediction":"NO_REPLY"}`,
			want: "",
		},
		{
			name: "invalid non json rejected",
			raw:  `Just say OK to continue.`,
			want: "",
		},
		{
			name: "length capped to 120 runes",
			raw:  `{"prediction":"` + strings.Repeat("测", 150) + `"}`,
			want: strings.Repeat("测", 120),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseComposerPredictionResponse(tc.raw); got != tc.want {
				t.Fatalf("parseComposerPredictionResponse(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestComposerPredictionHappyPathAndHydration(t *testing.T) {
	var calls atomic.Int32
	bgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "gpt-4o-mini",
			"choices": []map[string]any{
				{"message": map[string]any{"content": `{"prediction":"先部署 staging 验证"}`}},
			},
		})
	}))
	defer bgSrv.Close()

	runner := &composerPredFakeRunner{kind: "fake-cp"}
	h, _ := newComposerPredTestHub(t, bgSrv.URL, runner)

	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	if !h.ComposerPredictionsEnabled() {
		t.Fatal("expected composerPredictionsEnabled default true")
	}

	if _, err := h.Send(context.Background(), "alpha", "Ready to release?", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Send failed: %v", err)
	}

	pred := waitComposerPredictionEvent(t, evCh, 3*time.Second, func(p ComposerPrediction) bool {
		return p.BotID == "alpha" && p.Text != ""
	})
	if pred.Text != "先部署 staging 验证" {
		t.Fatalf("prediction text = %q, want %q", pred.Text, "先部署 staging 验证")
	}
	if pred.SessionID == "" || pred.MessageID == "" || pred.Epoch == 0 {
		t.Fatalf("expected session/message/epoch metadata, got %+v", pred)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected 1 background call, got %d", calls.Load())
	}

	// Verify BotStatus hydration includes the matching prediction.
	sts, err := h.Status("alpha")
	if err != nil || len(sts) != 1 || sts[0].ComposerPrediction == nil {
		t.Fatalf("expected ComposerPrediction in BotStatus, got sts=%+v err=%v", sts, err)
	}
	if sts[0].ComposerPrediction.Text != pred.Text || sts[0].ComposerPrediction.MessageID != pred.MessageID {
		t.Fatalf("hydrated prediction mismatch: %+v vs %+v", sts[0].ComposerPrediction, pred)
	}

	// Disabling the global toggle immediately clears stored prediction and broadcasts empty text.
	if err := h.SetComposerPredictionsEnabled(false); err != nil {
		t.Fatalf("SetComposerPredictionsEnabled(false): %v", err)
	}
	cleared := waitComposerPredictionEvent(t, evCh, 3*time.Second, func(p ComposerPrediction) bool {
		return p.BotID == "alpha" && p.Text == ""
	})
	if cleared.Epoch <= pred.Epoch {
		t.Fatalf("expected monotonic clear epoch > %d, got %d", pred.Epoch, cleared.Epoch)
	}
	sts, _ = h.Status("alpha")
	if sts[0].ComposerPrediction != nil {
		t.Fatalf("expected nil ComposerPrediction after disable, got %+v", sts[0].ComposerPrediction)
	}
}

func waitComposerPredIdle(t *testing.T, h *Hub, botID string, timeout time.Duration) {
	t.Helper()
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		h.composerPredMu.Lock()
		st := h.composerPreds[botID]
		busy := st != nil && st.cancel != nil
		h.composerPredMu.Unlock()
		if !busy {
			return
		}
		select {
		case <-deadline.C:
			t.Fatalf("timed out waiting for composer prediction goroutine for %s to finish", botID)
		case <-ticker.C:
		}
	}
}

func TestComposerPredictionPreGatesZeroCalls(t *testing.T) {
	var calls atomic.Int32
	bgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "gpt-4o-mini",
			"choices": []map[string]any{
				{"message": map[string]any{"content": `{"prediction":"should not run"}`}},
			},
		})
	}))
	defer bgSrv.Close()

	runner := &composerPredFakeRunner{
		kind:  "fake-gate",
		reply: func(_ string) string { return "NO_REPLY" },
	}
	h, _ := newComposerPredTestHub(t, bgSrv.URL, runner)

	// 1. Empty session -> 0 calls.
	h.TriggerComposerPredictionAsync("alpha")

	// 2. NO_REPLY assistant message -> 0 calls.
	if _, err := h.Send(context.Background(), "alpha", "ping", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Send failed: %v", err)
	}

	// 3. Toggle disabled -> 0 calls even with normal assistant message.
	runner.reply = func(_ string) string { return "Pick option A or option B?" }
	if err := h.SetComposerPredictionsEnabled(false); err != nil {
		t.Fatalf("disable failed: %v", err)
	}
	if _, err := h.Send(context.Background(), "alpha", "show options", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Send failed: %v", err)
	}

	// 4. Re-enable, but last visible message is user (not assistant) -> 0 calls.
	if err := h.SetComposerPredictionsEnabled(true); err != nil {
		t.Fatalf("re-enable failed: %v", err)
	}
	sess, _ := h.store.Get("alpha")
	h.appendMessage(state.ChatMessage{
		BotID:     "alpha",
		SessionID: sess.ID,
		Role:      "user",
		From:      "web",
		Text:      "pending user message",
	})
	h.TriggerComposerPredictionAsync("alpha")

	// 5. Unconfigured background model -> 0 calls.
	hNoBG, _ := newComposerPredTestHub(t, "", runner)
	if _, err := hNoBG.Send(context.Background(), "alpha", "hello", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Send no-bg failed: %v", err)
	}

	waitComposerPredIdle(t, h, "alpha", 3*time.Second)
	waitComposerPredIdle(t, hNoBG, "alpha", 3*time.Second)
	if calls.Load() != 0 {
		t.Fatalf("expected 0 background LLM calls across all pre-gates, got %d", calls.Load())
	}
}

func TestComposerPredictionIntentionalSilence(t *testing.T) {
	called := make(chan struct{}, 2)
	bgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case called <- struct{}{}:
		default:
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "gpt-4o-mini",
			"choices": []map[string]any{
				{"message": map[string]any{"content": `{"prediction":""}`}},
			},
		})
	}))
	defer bgSrv.Close()

	runner := &composerPredFakeRunner{
		kind:  "fake-silent",
		reply: func(_ string) string { return "All done." },
	}
	h, _ := newComposerPredTestHub(t, bgSrv.URL, runner)
	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	if _, err := h.Send(context.Background(), "alpha", "Thanks", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Send failed: %v", err)
	}
	select {
	case <-called:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for background call")
	}
	waitComposerPredIdle(t, h, "alpha", 3*time.Second)

	// Drain channel and confirm no composer_prediction event was emitted.
	for {
		select {
		case ev := <-evCh:
			if ev.Type == "composer_prediction" {
				t.Fatalf("unexpected composer_prediction event on empty prediction: %+v", ev)
			}
		default:
			goto checked
		}
	}
checked:
	if pred := h.ComposerPredictionForBot("alpha"); pred != nil {
		t.Fatalf("expected nil prediction when model returns empty, got %+v", pred)
	}
}

func TestComposerPredictionSingleFlightCancelAndStaleEpochDiscard(t *testing.T) {
	var (
		mu       sync.Mutex
		reqCount int
		started1 = make(chan struct{})
		release1 = make(chan struct{})
		ctxErr1  = make(chan error, 1)
	)
	bgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		reqCount++
		n := reqCount
		mu.Unlock()
		if n == 1 {
			close(started1)
			select {
			case <-r.Context().Done():
				ctxErr1 <- r.Context().Err()
				return
			case <-release1:
				ctxErr1 <- nil
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "gpt-4o-mini",
			"choices": []map[string]any{
				{"message": map[string]any{"content": `{"prediction":"stale prediction"}`}},
			},
		})
	}))
	defer bgSrv.Close()

	runner := &composerPredFakeRunner{kind: "fake-cancel"}
	h, _ := newComposerPredTestHub(t, bgSrv.URL, runner)

	if _, err := h.Send(context.Background(), "alpha", "Step 1?", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Send failed: %v", err)
	}
	select {
	case <-started1:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for first background prediction request")
	}

	// Session reset must immediately cancel in-flight prediction and advance epoch.
	if _, _, err := h.ResetSession("alpha"); err != nil {
		t.Fatalf("ResetSession failed: %v", err)
	}
	close(release1)

	select {
	case err := <-ctxErr1:
		// Either request context was cancelled or response was discarded due to stale epoch.
		_ = err
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for first request handler exit")
	}
	waitComposerPredIdle(t, h, "alpha", 3*time.Second)

	if pred := h.ComposerPredictionForBot("alpha"); pred != nil {
		t.Fatalf("expected stale prediction to be discarded after ResetSession, got %+v", pred)
	}
}

func TestComposerPredictionConfigPersistenceAndPortableSync(t *testing.T) {
	runner := &composerPredFakeRunner{kind: "fake-sync"}
	hA, cfgPathA := newComposerPredTestHub(t, "", runner)
	hB, _ := newComposerPredTestHub(t, "", runner)

	if !hA.ComposerPredictionsEnabled() || !hB.ComposerPredictionsEnabled() {
		t.Fatal("expected both hubs to default composerPredictionsEnabled=true")
	}

	// Toggle off on node A and verify disk persistence.
	if err := hA.SetComposerPredictionsEnabled(false); err != nil {
		t.Fatalf("SetComposerPredictionsEnabled(false): %v", err)
	}
	if err := hA.FlushConfigPersistNoSync(); err != nil {
		t.Fatalf("FlushConfigPersistNoSync: %v", err)
	}
	reloaded, _, err := config.Load(filepath.Dir(cfgPathA), cfgPathA)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if reloaded.EffectiveComposerPredictionsEnabled() {
		t.Fatal("expected persisted composerPredictionsEnabled=false after reload")
	}

	// Export portable settings bundle from A and apply to B.
	bundle := hA.ExportPortableSettingsBundle("node-a")
	if bundle.ComposerPredictionsEnabled == nil || *bundle.ComposerPredictionsEnabled {
		t.Fatalf("expected exported bundle ComposerPredictionsEnabled=false, got %v", bundle.ComposerPredictionsEnabled)
	}
	sanitized := config.SanitizePortableBundleForSnapshot(bundle)
	if sanitized.ComposerPredictionsEnabled == nil || *sanitized.ComposerPredictionsEnabled {
		t.Fatalf("expected sanitized snapshot ComposerPredictionsEnabled=false, got %v", sanitized.ComposerPredictionsEnabled)
	}

	changed, _, _, _, err := hB.ApplyPortableBundle(bundle)
	if err != nil {
		t.Fatalf("ApplyPortableBundle: %v", err)
	}
	if !changed || hB.ComposerPredictionsEnabled() {
		t.Fatalf("expected node B to converge to composerPredictionsEnabled=false, changed=%v enabled=%v", changed, hB.ComposerPredictionsEnabled())
	}

	// Verify card settings integration.
	msg, err := hB.CreateChatCard("alpha", ChatCardCreateRequest{
		Title: "Enable predictions",
		Settings: []state.ChatCardSetting{
			{Key: "defaults.composerPredictionsEnabled", Value: true},
		},
	})
	if err != nil {
		t.Fatalf("CreateChatCard: %v", err)
	}
	if _, err := hB.RespondChatCard(context.Background(), msg.Card.ID, ChatCardRespondRequest{ActionID: "apply"}); err != nil {
		t.Fatalf("RespondChatCard: %v", err)
	}
	if !hB.ComposerPredictionsEnabled() {
		t.Fatal("expected card setting to re-enable composerPredictionsEnabled")
	}
}
