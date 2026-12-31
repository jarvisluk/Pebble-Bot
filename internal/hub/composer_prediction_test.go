package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"crypto/ed25519"
	"crypto/rand"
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

func TestComposerPredictionPleasantryFilterAndPrompt(t *testing.T) {
	if !strings.Contains(composerPredictionSystemPrompt, "Be proactive") {
		t.Fatal("expected proactive guidance in composerPredictionSystemPrompt")
	}
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{name: "chinese ok filtered", raw: `{"prediction":"好的"}`, want: ""},                          // i18n:allow-cjk
		{name: "chinese received with punct filtered", raw: `{"prediction":"收到。"}`, want: ""},       // i18n:allow-cjk
		{name: "chinese thanks filtered", raw: `{"prediction":"谢谢！"}`, want: ""},                    // i18n:allow-cjk
		{name: "english ok filtered", raw: `{"prediction":"OK!"}`, want: ""},
		{name: "english thanks filtered", raw: `{"prediction":"Thanks."}`, want: ""},
		{name: "english got it filtered", raw: `{"prediction":"Got it~"}`, want: ""},
		{name: "english sounds good filtered", raw: `{"prediction":"Sounds good!"}`, want: ""},
		{name: "substantive chinese after ok kept", raw: `{"prediction":"好的，按方案一直接改"}`, want: "好的，按方案一直接改"}, // i18n:allow-cjk
		{name: "substantive english after ok kept", raw: `{"prediction":"OK, deploy to staging and run checks"}`, want: "OK, deploy to staging and run checks"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseComposerPredictionResponse(tc.raw); got != tc.want {
				t.Fatalf("parseComposerPredictionResponse(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestComposerPredictionLatestMessageHeadTailRetention(t *testing.T) {
	runner := &composerPredFakeRunner{kind: "fake-tail"}
	h, _ := newComposerPredTestHub(t, "", runner)

	longTailMarker := "CONCLUSION_NEXT_STEP_DEPLOY_NOW"
	longHeadMarker := "HEAD_DIAGNOSIS_START"
	longReply := longHeadMarker + " " + strings.Repeat("x", 1500) + " " + longTailMarker

	runner.reply = func(_ string) string { return longReply }
	if _, err := h.Send(context.Background(), "alpha", "Investigate this issue", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Send failed: %v", err)
	}
	pctx, ok := h.collectComposerPredictionContext("alpha")
	if !ok {
		t.Fatal("expected collectComposerPredictionContext to succeed")
	}
	if !strings.Contains(pctx.prompt, longHeadMarker) {
		t.Fatalf("expected head marker in prompt, got: %s", pctx.prompt)
	}
	if !strings.Contains(pctx.prompt, longTailMarker) {
		t.Fatalf("expected tail marker in prompt, got: %s", pctx.prompt)
	}
}

func TestComposerPredictionPersistsAcrossRestartAndClears(t *testing.T) {
	bgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "gpt-4o-mini",
			"choices": []map[string]any{
				{"message": map[string]any{"content": `{"prediction":"Run checks and merge"}`}},
			},
		})
	}))
	defer bgSrv.Close()

	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "bots.json")
	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		ConfigPath:     cfgPath,
		SharedDir:      filepath.Join(tmp, "_shared"),
		StateFile:      filepath.Join(tmp, "hub.db"),
		DefaultHarness: "fake-restart",
		BackgroundModel: &config.BackgroundModelConfig{
			Provider: config.BackgroundModelProviderOpenAI,
			BaseURL:  bgSrv.URL,
			Model:    "gpt-4o-mini",
			APIKey:   "test-key",
		},
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "fake-restart"},
		},
	}
	rawCfg, _ := json.MarshalIndent(cfg, "", "  ")
	if err := os.WriteFile(cfgPath, rawCfg, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	openHub := func() *Hub {
		reg := harness.NewRegistry()
		reg.Register(&composerPredFakeRunner{kind: "fake-restart"})
		st, err := state.NewStore(cfg.StateFile)
		if err != nil {
			t.Fatalf("NewStore: %v", err)
		}
		return New(cfg, st, nil, reg)
	}

	h1 := openHub()
	subID, evCh := h1.Subscribe()
	if _, err := h1.Send(context.Background(), "alpha", "Ready?", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Send failed: %v", err)
	}
	pred := waitComposerPredictionEvent(t, evCh, 3*time.Second, func(p ComposerPrediction) bool {
		return p.BotID == "alpha" && p.Text != ""
	})
	h1.Unsubscribe(subID)
	h1.Close()

	// Reopen Hub on the same SQLite DB: prediction must hydrate automatically.
	h2 := openHub()
	sts, err := h2.Status("alpha")
	if err != nil || len(sts) != 1 || sts[0].ComposerPrediction == nil {
		t.Fatalf("expected hydrated prediction after restart, got sts=%+v err=%v", sts, err)
	}
	if sts[0].ComposerPrediction.Text != pred.Text || sts[0].ComposerPrediction.Epoch != pred.Epoch {
		t.Fatalf("restart hydrated prediction mismatch: %+v vs %+v", sts[0].ComposerPrediction, pred)
	}

	// ResetSession on reopened hub must persist a clear tombstone.
	if _, _, err := h2.ResetSession("alpha"); err != nil {
		t.Fatalf("ResetSession: %v", err)
	}
	h2.Close()

	// Reopen again: prediction must stay cleared.
	h3 := openHub()
	defer h3.Close()
	if got := h3.ComposerPredictionForBot("alpha"); got != nil {
		t.Fatalf("expected nil prediction after clear + restart, got %+v", got)
	}
}

func TestComposerPredictionRemoteApplyOutOfOrderAndRemoteBusy(t *testing.T) {
	runner := &composerPredFakeRunner{kind: "fake-remote"}
	h, _ := newComposerPredTestHub(t, "", runner)

	if _, err := h.Send(context.Background(), "alpha", "Hello", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Send failed: %v", err)
	}
	sess, _ := h.store.Get("alpha")
	_, lastMsg, ok := h.latestVisibleSessionMessage("alpha")
	if !ok {
		t.Fatal("expected latest visible message")
	}

	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	// Self-origin must be ignored.
	if h.ApplyRemoteComposerPrediction(h.HostID(), state.ComposerPredictionRecord{
		BotID:     "alpha",
		SessionID: sess.ID,
		MessageID: lastMsg.ID,
		Text:      "self echo",
		Epoch:     uint64(time.Now().UnixMilli()) + 1000,
	}) {
		t.Fatal("expected self-origin remote prediction to be ignored")
	}

	// Valid remote prediction from node-a.
	baseEpoch := uint64(time.Now().UnixMilli()) + 2000
	if !h.ApplyRemoteComposerPrediction("node-a", state.ComposerPredictionRecord{
		BotID:      "alpha",
		SessionID:  sess.ID,
		MessageID:  lastMsg.ID,
		Text:       "Proceed with deploy",
		Epoch:      baseEpoch,
		CreatedAt:  time.Now().UTC().Format(state.FixedWidthUTCFormat),
		UpdatedAt:  time.Now().UTC().Format(state.FixedWidthUTCFormat),
		OriginHost: "node-a",
	}) {
		t.Fatal("expected remote prediction to be applied")
	}
	gotEv := waitComposerPredictionEvent(t, evCh, 2*time.Second, func(p ComposerPrediction) bool {
		return p.BotID == "alpha" && p.Text == "Proceed with deploy"
	})
	if gotEv.Epoch != baseEpoch {
		t.Fatalf("epoch = %d, want %d", gotEv.Epoch, baseEpoch)
	}

	// Remote bot becomes busy -> local prediction cleared and Status hides it.
	h.ApplyRemoteLiveBotState(RemoteBotLiveState{
		OriginHost: "node-a",
		BotID:      "alpha",
		Busy:       true,
		UpdatedAt:  time.Now().UnixMilli(),
	})
	_ = waitComposerPredictionEvent(t, evCh, 2*time.Second, func(p ComposerPrediction) bool {
		return p.BotID == "alpha" && p.Text == ""
	})
	sts, err := h.Status("alpha")
	if err != nil || len(sts) != 1 || sts[0].ComposerPrediction != nil {
		t.Fatalf("expected nil ComposerPrediction while remote busy, got %+v", sts)
	}

	// Clear remote live busy, apply tombstone, then try out-of-order older prediction.
	h.ClearRemoteLiveBot("alpha")
	tombEpoch := baseEpoch + 500
	if !h.ApplyRemoteComposerPrediction("node-a", state.ComposerPredictionRecord{
		BotID:      "alpha",
		Text:       "",
		Epoch:      tombEpoch,
		UpdatedAt:  time.Now().UTC().Format(state.FixedWidthUTCFormat),
		OriginHost: "node-a",
	}) {
		t.Fatal("expected remote tombstone to apply")
	}
	if h.ApplyRemoteComposerPrediction("node-a", state.ComposerPredictionRecord{
		BotID:      "alpha",
		SessionID:  sess.ID,
		MessageID:  lastMsg.ID,
		Text:       "stale resurrection",
		Epoch:      baseEpoch + 100,
		UpdatedAt:  time.Now().UTC().Format(state.FixedWidthUTCFormat),
		OriginHost: "node-a",
	}) {
		t.Fatal("expected out-of-order stale prediction to be rejected after tombstone")
	}
	if got := h.ComposerPredictionForBot("alpha"); got != nil {
		t.Fatalf("expected nil prediction after stale rejection, got %+v", got)
	}
}

func TestComposerPredictionMeshEventLogSync(t *testing.T) {
	runner := &composerPredFakeRunner{kind: "fake-mesh-cp"}
	hB, _ := newComposerPredTestHub(t, "", runner)
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	evLog, err := eventlog.Open(filepath.Join(t.TempDir(), "eventlog.db"), priv)
	if err != nil {
		t.Fatalf("eventlog.Open: %v", err)
	}
	t.Cleanup(func() { _ = evLog.Close() })
	hB.durableMu.Lock()
	hB.durableEventLog = evLog
	hB.durableMu.Unlock()

	subID, evCh := hB.Subscribe()
	defer hB.Unsubscribe(subID)

	epoch1 := uint64(time.Now().UnixMilli()) + 1000
	now1 := time.Now().UTC().Format(state.FixedWidthUTCFormat)
	raw1, err := json.Marshal(meshComposerPredictionEvent{
		OriginHost: "node-a",
		UpdatedAt:  now1,
		Record: state.ComposerPredictionRecord{
			BotID:      "alpha",
			SessionID:  "ses_mesh_1",
			MessageID:  "msg_mesh_1",
			Text:       "Deploy via mesh",
			Epoch:      epoch1,
			CreatedAt:  now1,
			UpdatedAt:  now1,
			OriginHost: "node-a",
		},
	})
	if err != nil {
		t.Fatalf("marshal event 1: %v", err)
	}
	if _, err := evLog.AppendLocal(context.Background(), meshComposerPredStreamID, meshComposerPredUpdatedKind, raw1); err != nil {
		t.Fatalf("AppendLocal 1: %v", err)
	}

	hB.SyncMeshComposerPredictions(context.Background())
	got1 := waitComposerPredictionEvent(t, evCh, 2*time.Second, func(p ComposerPrediction) bool {
		return p.BotID == "alpha" && p.Text == "Deploy via mesh"
	})
	if got1.Epoch != epoch1 {
		t.Fatalf("synced mesh prediction epoch = %d, want %d", got1.Epoch, epoch1)
	}

	// Publish clear tombstone from node-a and verify SyncMeshComposerPredictions clears node-b.
	epoch2 := epoch1 + 500
	now2 := time.Now().UTC().Add(time.Second).Format(state.FixedWidthUTCFormat)
	raw2, err := json.Marshal(meshComposerPredictionEvent{
		OriginHost: "node-a",
		UpdatedAt:  now2,
		Record: state.ComposerPredictionRecord{
			BotID:      "alpha",
			Text:       "",
			Epoch:      epoch2,
			UpdatedAt:  now2,
			OriginHost: "node-a",
		},
	})
	if err != nil {
		t.Fatalf("marshal event 2: %v", err)
	}
	if _, err := evLog.AppendLocal(context.Background(), meshComposerPredStreamID, meshComposerPredUpdatedKind, raw2); err != nil {
		t.Fatalf("AppendLocal 2: %v", err)
	}

	hB.SyncMeshComposerPredictions(context.Background())
	got2 := waitComposerPredictionEvent(t, evCh, 2*time.Second, func(p ComposerPrediction) bool {
		return p.BotID == "alpha" && p.Text == ""
	})
	if got2.Epoch != epoch2 {
		t.Fatalf("synced mesh clear epoch = %d, want %d", got2.Epoch, epoch2)
	}
	if pred := hB.ComposerPredictionForBot("alpha"); pred != nil {
		t.Fatalf("expected nil prediction after mesh tombstone, got %+v", pred)
	}
}

func TestDismissComposerPredictionAndMeshOutOfOrderHLC(t *testing.T) {
	runner := &composerPredFakeRunner{kind: "fake-dismiss"}
	h, _ := newComposerPredTestHub(t, "", runner)

	if _, err := h.DismissComposerPrediction("nonexistent"); err == nil {
		t.Fatal("expected error dismissing unknown bot")
	}

	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	// Explicit manual dismiss always persists a monotonic tombstone even if nothing was in memory.
	epoch, err := h.DismissComposerPrediction("alpha")
	if err != nil || epoch == 0 {
		t.Fatalf("DismissComposerPrediction = (%d, %v), want non-zero epoch", epoch, err)
	}
	gotEv := waitComposerPredictionEvent(t, evCh, 2*time.Second, func(p ComposerPrediction) bool {
		return p.BotID == "alpha" && p.Text == "" && p.Epoch == epoch
	})
	if gotEv.Epoch != epoch {
		t.Fatalf("dismiss event epoch = %d, want %d", gotEv.Epoch, epoch)
	}
	rec, found, err := h.store.GetComposerPrediction("alpha")
	if err != nil || !found || rec.Text != "" || rec.Epoch != epoch {
		t.Fatalf("expected persisted tombstone after dismiss, got (%+v, %v, %v)", rec, found, err)
	}

	// Verify SyncMeshComposerPredictionsFromStats handles out-of-order HLC arrivals without poisoning cursor.
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	evLog, err := eventlog.Open(filepath.Join(t.TempDir(), "eventlog-ooo.db"), priv)
	if err != nil {
		t.Fatalf("eventlog.Open: %v", err)
	}
	t.Cleanup(func() { _ = evLog.Close() })
	h.durableMu.Lock()
	h.durableEventLog = evLog
	h.durableMu.Unlock()

	// Warm initial cursor with an empty sync.
	h.SyncMeshComposerPredictions(context.Background())

	// Deliver a higher-HLC event first, then a lower-HLC event via ReceivedEvents.
	tsHigh := time.Now().UTC().Add(2 * time.Second).Format(state.FixedWidthUTCFormat)
	highEpoch := epoch + 100
	rawHigh, _ := json.Marshal(meshComposerPredictionEvent{
		OriginHost: "node-a",
		UpdatedAt:  tsHigh,
		Record: state.ComposerPredictionRecord{
			BotID:      "alpha",
			SessionID:  "ses_ooo",
			MessageID:  "msg_ooo",
			Text:       "Ship it",
			Epoch:      highEpoch,
			CreatedAt:  tsHigh,
			UpdatedAt:  tsHigh,
			OriginHost: "node-a",
		},
	})
	evHigh := eventlog.Event{
		StreamID: meshComposerPredStreamID,
		Kind:     meshComposerPredUpdatedKind,
		HLC:      eventlog.HLC{PhysicalMs: time.Now().UnixMilli() + 5000, Logical: 1},
		Payload:  rawHigh,
	}
	h.SyncMeshComposerPredictionsFromStats(context.Background(), eventlog.ReconcileStats{
		Received:       1,
		ReceivedEvents: []eventlog.Event{evHigh},
	})
	gotHigh := waitComposerPredictionEvent(t, evCh, 2*time.Second, func(p ComposerPrediction) bool {
		return p.BotID == "alpha" && p.Text == "Ship it"
	})
	if gotHigh.Epoch != highEpoch {
		t.Fatalf("got epoch = %d, want %d", gotHigh.Epoch, highEpoch)
	}

	// Late lower-HLC event carrying a newer clear tombstone still applies via ReceivedEvents.
	tsClear := time.Now().UTC().Add(3 * time.Second).Format(state.FixedWidthUTCFormat)
	clearEpoch := highEpoch + 50
	rawClear, _ := json.Marshal(meshComposerPredictionEvent{
		OriginHost: "node-b",
		UpdatedAt:  tsClear,
		Record: state.ComposerPredictionRecord{
			BotID:      "alpha",
			Text:       "",
			Epoch:      clearEpoch,
			UpdatedAt:  tsClear,
			OriginHost: "node-b",
		},
	})
	evLate := eventlog.Event{
		StreamID: meshComposerPredStreamID,
		Kind:     meshComposerPredUpdatedKind,
		HLC:      eventlog.HLC{PhysicalMs: time.Now().UnixMilli() + 1000, Logical: 1},
		Payload:  rawClear,
	}
	h.SyncMeshComposerPredictionsFromStats(context.Background(), eventlog.ReconcileStats{
		Received:       1,
		ReceivedEvents: []eventlog.Event{evLate},
	})
	_ = waitComposerPredictionEvent(t, evCh, 2*time.Second, func(p ComposerPrediction) bool {
		return p.BotID == "alpha" && p.Text == "" && p.Epoch == clearEpoch
	})
	if pred := h.ComposerPredictionForBot("alpha"); pred != nil {
		t.Fatalf("expected nil prediction after late lower-HLC clear tombstone, got %+v", pred)
	}
}

func TestComposerPredictionSilentInternalWakeupsPreserveAndDedup(t *testing.T) {
	var (
		calls atomic.Int32
		mu    sync.Mutex
		next  = "Deploy to staging first"
	)
	bgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		mu.Lock()
		pred := next
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "gpt-4o-mini",
			"choices": []map[string]any{
				{"message": map[string]any{"content": `{"prediction":"` + pred + `"}`}},
			},
		})
	}))
	defer bgSrv.Close()

	var (
		replyMu sync.Mutex
		replyFn = func(_ string) string { return "Staging build is ready. Proceed?" }
	)
	runner := &composerPredFakeRunner{
		kind: "fake-silent-dedup",
		reply: func(prompt string) string {
			replyMu.Lock()
			fn := replyFn
			replyMu.Unlock()
			return fn(prompt)
		},
	}
	h, _ := newComposerPredTestHub(t, bgSrv.URL, runner)

	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	// 1. Normal visible turn generates prediction P1 (1 background call).
	if _, err := h.Send(context.Background(), "alpha", "Status?", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Send visible turn 1 failed: %v", err)
	}
	pred1 := waitComposerPredictionEvent(t, evCh, 3*time.Second, func(p ComposerPrediction) bool {
		return p.BotID == "alpha" && p.Text == "Deploy to staging first"
	})
	waitComposerPredIdle(t, h, "alpha", 3*time.Second)
	if calls.Load() != 1 {
		t.Fatalf("expected 1 background call after first visible turn, got %d", calls.Load())
	}

	// Direct repeated trigger for the same (sessionID, assistantMsgID) must be a no-op.
	h.TriggerComposerPredictionAsync("alpha")
	waitComposerPredIdle(t, h, "alpha", 3*time.Second)
	if calls.Load() != 1 {
		t.Fatalf("expected direct duplicate trigger to be deduplicated, got %d calls", calls.Load())
	}

	// Drain any earlier non-prediction events before checking silent wakeups.
	drainEvents := func() []ComposerPrediction {
		var preds []ComposerPrediction
		for {
			select {
			case ev := <-evCh:
				if ev.Type == "composer_prediction" {
					if p, ok := ev.Payload.(ComposerPrediction); ok {
						preds = append(preds, p)
					}
				}
			default:
				return preds
			}
		}
	}
	_ = drainEvents()

	// 2. Multiple silent internal wakeups (NO_REPLY) must neither clear P1 nor re-call background LLM.
	replyMu.Lock()
	replyFn = func(_ string) string { return "NO_REPLY" }
	replyMu.Unlock()
	for _, src := range []string{"task:tsk_1", "ripple:rpl_1", "routine:rt_1", "system:wakeup"} {
		if _, err := h.Send(context.Background(), "alpha", "internal wakeup "+src, SendOptions{Source: src}); err != nil {
			t.Fatalf("Send internal wakeup (%s) failed: %v", src, err)
		}
	}
	waitComposerPredIdle(t, h, "alpha", 3*time.Second)

	if unexpected := drainEvents(); len(unexpected) != 0 {
		t.Fatalf("expected zero composer_prediction clear/re-emit events during silent wakeups, got %+v", unexpected)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected 1 total background call after 4 silent internal wakeups, got %d", calls.Load())
	}
	cur := h.ComposerPredictionForBot("alpha")
	if cur == nil || cur.Text != pred1.Text || cur.MessageID != pred1.MessageID || cur.Epoch != pred1.Epoch {
		t.Fatalf("expected P1 preserved after silent wakeups, got %+v vs %+v", cur, pred1)
	}
	sts, err := h.Status("alpha")
	if err != nil || len(sts) != 1 || sts[0].ComposerPrediction == nil || sts[0].ComposerPrediction.Text != pred1.Text {
		t.Fatalf("expected BotStatus to keep P1 after silent wakeups, got %+v (err=%v)", sts, err)
	}

	// 3. Internal wakeup that produces a NEW visible assistant message must clear P1 and predict P2.
	mu.Lock()
	next = "Inspect the two nightly errors"
	mu.Unlock()
	replyMu.Lock()
	replyFn = func(_ string) string { return "Nightly check found 2 errors in staging." }
	replyMu.Unlock()
	if _, err := h.Send(context.Background(), "alpha", "routine wakeup", SendOptions{Source: "routine:rt_2"}); err != nil {
		t.Fatalf("Send visible internal wakeup failed: %v", err)
	}
	cleared1 := waitComposerPredictionEvent(t, evCh, 3*time.Second, func(p ComposerPrediction) bool {
		return p.BotID == "alpha" && p.Text == ""
	})
	pred2 := waitComposerPredictionEvent(t, evCh, 3*time.Second, func(p ComposerPrediction) bool {
		return p.BotID == "alpha" && p.Text == "Inspect the two nightly errors"
	})
	waitComposerPredIdle(t, h, "alpha", 3*time.Second)
	if cleared1.Epoch <= pred1.Epoch || pred2.Epoch <= cleared1.Epoch {
		t.Fatalf("expected monotonic epochs pred1=%d < clear=%d < pred2=%d", pred1.Epoch, cleared1.Epoch, pred2.Epoch)
	}
	if pred2.MessageID == "" || pred2.MessageID == pred1.MessageID {
		t.Fatalf("expected new assistant messageId for P2, got %q (same as %q)", pred2.MessageID, pred1.MessageID)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected 2 background calls after visible internal wakeup, got %d", calls.Load())
	}

	// 4. Internal wakeup that emits a mid-turn outbound message and finishes NO_REPLY must clear P2 and predict P3.
	mu.Lock()
	next = "Approve the follow-up rollout"
	mu.Unlock()
	replyMu.Lock()
	replyFn = func(_ string) string {
		if _, err := h.SendOutboundMessage("alpha", "Background worker finished and staged artifacts.", nil); err != nil {
			t.Errorf("SendOutboundMessage failed: %v", err)
		}
		return "NO_REPLY"
	}
	replyMu.Unlock()
	if _, err := h.Send(context.Background(), "alpha", "task wakeup outbound", SendOptions{Source: "task:tsk_2"}); err != nil {
		t.Fatalf("Send outbound internal wakeup failed: %v", err)
	}
	_ = waitComposerPredictionEvent(t, evCh, 3*time.Second, func(p ComposerPrediction) bool {
		return p.BotID == "alpha" && p.Text == ""
	})
	pred3 := waitComposerPredictionEvent(t, evCh, 3*time.Second, func(p ComposerPrediction) bool {
		return p.BotID == "alpha" && p.Text == "Approve the follow-up rollout"
	})
	waitComposerPredIdle(t, h, "alpha", 3*time.Second)
	if pred3.MessageID == "" || pred3.MessageID == pred2.MessageID {
		t.Fatalf("expected new messageId for outbound P3, got %q", pred3.MessageID)
	}
	if calls.Load() != 3 {
		t.Fatalf("expected 3 background calls after outbound internal wakeup, got %d", calls.Load())
	}

	// 5. Internal wakeup that emits a visible non-assistant card must clear P3 and NOT call background LLM.
	replyMu.Lock()
	replyFn = func(_ string) string {
		if _, err := h.CreateChatCard("alpha", ChatCardCreateRequest{
			Title: "Confirm production cutover",
		}); err != nil {
			t.Errorf("CreateChatCard failed: %v", err)
		}
		return "NO_REPLY"
	}
	replyMu.Unlock()
	if _, err := h.Send(context.Background(), "alpha", "task wakeup card", SendOptions{Source: "task:tsk_3"}); err != nil {
		t.Fatalf("Send card internal wakeup failed: %v", err)
	}
	_ = waitComposerPredictionEvent(t, evCh, 3*time.Second, func(p ComposerPrediction) bool {
		return p.BotID == "alpha" && p.Text == ""
	})
	waitComposerPredIdle(t, h, "alpha", 3*time.Second)
	if got := h.ComposerPredictionForBot("alpha"); got != nil {
		t.Fatalf("expected P3 cleared after visible card message, got %+v", got)
	}
	if calls.Load() != 3 {
		t.Fatalf("expected 0 extra background calls after visible card message, got %d", calls.Load())
	}

	// 6. Normal user message clears and triggers prediction for the new assistant reply (P4).
	mu.Lock()
	next = "Run post-deploy smoke tests"
	mu.Unlock()
	replyMu.Lock()
	replyFn = func(_ string) string { return "Production cutover completed." }
	replyMu.Unlock()
	if _, err := h.Send(context.Background(), "alpha", "Go ahead", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Send normal user turn failed: %v", err)
	}
	pred4 := waitComposerPredictionEvent(t, evCh, 3*time.Second, func(p ComposerPrediction) bool {
		return p.BotID == "alpha" && p.Text == "Run post-deploy smoke tests"
	})
	waitComposerPredIdle(t, h, "alpha", 3*time.Second)
	if pred4.MessageID == "" || pred4.MessageID == pred3.MessageID {
		t.Fatalf("expected new messageId for P4, got %q", pred4.MessageID)
	}
	if calls.Load() != 4 {
		t.Fatalf("expected 4 total background calls, got %d", calls.Load())
	}
}

func TestComposerPredictionConcurrentInFlightAndFailureRecovery(t *testing.T) {
	var (
		calls       atomic.Int32
		mu          sync.Mutex
		mode        = "block_first"
		started1    = make(chan struct{})
		startedOnce sync.Once
		release1    = make(chan struct{})
		canceled1   atomic.Bool
	)
	bgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		mu.Lock()
		curMode := mode
		mu.Unlock()
		switch curMode {
		case "block_first":
			startedOnce.Do(func() { close(started1) })
			select {
			case <-r.Context().Done():
				canceled1.Store(true)
				return
			case <-release1:
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model": "gpt-4o-mini",
				"choices": []map[string]any{
					{"message": map[string]any{"content": `{"prediction":"Merge the verified patch"}`}},
				},
			})
		case "fail_500":
			http.Error(w, "temporary backend failure", http.StatusInternalServerError)
		case "ok_after_fail":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model": "gpt-4o-mini",
				"choices": []map[string]any{
					{"message": map[string]any{"content": `{"prediction":"Retry deployment now"}`}},
				},
			})
		case "empty":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model": "gpt-4o-mini",
				"choices": []map[string]any{
					{"message": map[string]any{"content": `{"prediction":""}`}},
				},
			})
		case "dismiss_case":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model": "gpt-4o-mini",
				"choices": []map[string]any{
					{"message": map[string]any{"content": `{"prediction":"Open release notes"}`}},
				},
			})
		}
	}))
	defer bgSrv.Close()

	var (
		replyMu sync.Mutex
		replyFn = func(_ string) string { return "Patch verified and ready." }
	)
	runner := &composerPredFakeRunner{
		kind: "fake-conc-dedup",
		reply: func(prompt string) string {
			replyMu.Lock()
			fn := replyFn
			replyMu.Unlock()
			return fn(prompt)
		},
	}
	h, _ := newComposerPredTestHub(t, bgSrv.URL, runner)

	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	// Part A: Concurrent triggers while request #1 is in-flight must NOT cancel or duplicate it.
	if _, err := h.Send(context.Background(), "alpha", "Ready to merge?", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Send 1 failed: %v", err)
	}
	select {
	case <-started1:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for in-flight background request #1")
	}

	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			h.TriggerComposerPredictionAsync("alpha")
		}()
	}
	wg.Wait()
	if canceled1.Load() {
		t.Fatal("concurrent duplicate triggers must not cancel in-flight request for same target")
	}
	if calls.Load() != 1 {
		t.Fatalf("expected 1 in-flight call during concurrent triggers, got %d", calls.Load())
	}

	close(release1)
	pred1 := waitComposerPredictionEvent(t, evCh, 3*time.Second, func(p ComposerPrediction) bool {
		return p.BotID == "alpha" && p.Text == "Merge the verified patch"
	})
	waitComposerPredIdle(t, h, "alpha", 3*time.Second)

	// Second wave of concurrent triggers after completion must also be deduplicated.
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			h.TriggerComposerPredictionAsync("alpha")
		}()
	}
	wg.Wait()
	waitComposerPredIdle(t, h, "alpha", 3*time.Second)
	if calls.Load() != 1 {
		t.Fatalf("expected 1 total call after post-completion concurrent wave, got %d", calls.Load())
	}
	if pred1.MessageID == "" {
		t.Fatal("expected non-empty messageId on pred1")
	}

	// Part B: Failed background call must NOT permanently poison dedup for the target.
	mu.Lock()
	mode = "fail_500"
	mu.Unlock()
	replyMu.Lock()
	replyFn = func(_ string) string { return "Staging deploy hit a transient issue." }
	replyMu.Unlock()
	if _, err := h.Send(context.Background(), "alpha", "Check deploy", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Send 2 failed: %v", err)
	}
	waitComposerPredIdle(t, h, "alpha", 3*time.Second)
	if calls.Load() != 2 {
		t.Fatalf("expected 2nd call to hit fail_500, got %d calls", calls.Load())
	}
	if got := h.ComposerPredictionForBot("alpha"); got != nil {
		t.Fatalf("expected nil prediction after failed background call, got %+v", got)
	}

	// Subsequent retry succeeds once backend recovers, then deduplicates.
	mu.Lock()
	mode = "ok_after_fail"
	mu.Unlock()
	h.TriggerComposerPredictionAsync("alpha")
	_ = waitComposerPredictionEvent(t, evCh, 3*time.Second, func(p ComposerPrediction) bool {
		return p.BotID == "alpha" && p.Text == "Retry deployment now"
	})
	waitComposerPredIdle(t, h, "alpha", 3*time.Second)
	if calls.Load() != 3 {
		t.Fatalf("expected 3 calls after recovery retry, got %d", calls.Load())
	}
	h.TriggerComposerPredictionAsync("alpha")
	waitComposerPredIdle(t, h, "alpha", 3*time.Second)
	if calls.Load() != 3 {
		t.Fatalf("expected recovered target to deduplicate, got %d calls", calls.Load())
	}

	// Part C: Intentional empty prediction must also deduplicate against silent wakeups and direct retries.
	mu.Lock()
	mode = "empty"
	mu.Unlock()
	replyMu.Lock()
	replyFn = func(_ string) string { return "All tasks are finished." }
	replyMu.Unlock()
	if _, err := h.Send(context.Background(), "alpha", "Anything left?", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Send 3 failed: %v", err)
	}
	waitComposerPredIdle(t, h, "alpha", 3*time.Second)
	if calls.Load() != 4 {
		t.Fatalf("expected 4 calls after intentional silence turn, got %d", calls.Load())
	}
	replyMu.Lock()
	replyFn = func(_ string) string { return "NO_REPLY" }
	replyMu.Unlock()
	if _, err := h.Send(context.Background(), "alpha", "silent task wakeup", SendOptions{Source: "task:tsk_silent"}); err != nil {
		t.Fatalf("Send silent wakeup failed: %v", err)
	}
	h.TriggerComposerPredictionAsync("alpha")
	waitComposerPredIdle(t, h, "alpha", 3*time.Second)
	if calls.Load() != 4 {
		t.Fatalf("expected intentional silence target to stay deduplicated, got %d calls", calls.Load())
	}

	// Part D: Manual dismiss must NOT be resurrected by subsequent silent wakeups or duplicate triggers.
	mu.Lock()
	mode = "dismiss_case"
	mu.Unlock()
	replyMu.Lock()
	replyFn = func(_ string) string { return "Release v2 is tagged." }
	replyMu.Unlock()
	if _, err := h.Send(context.Background(), "alpha", "Tag status?", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Send 4 failed: %v", err)
	}
	_ = waitComposerPredictionEvent(t, evCh, 3*time.Second, func(p ComposerPrediction) bool {
		return p.BotID == "alpha" && p.Text == "Open release notes"
	})
	waitComposerPredIdle(t, h, "alpha", 3*time.Second)
	if calls.Load() != 5 {
		t.Fatalf("expected 5 calls before dismiss, got %d", calls.Load())
	}
	if _, err := h.DismissComposerPrediction("alpha"); err != nil {
		t.Fatalf("DismissComposerPrediction failed: %v", err)
	}
	replyMu.Lock()
	replyFn = func(_ string) string { return "NO_REPLY" }
	replyMu.Unlock()
	if _, err := h.Send(context.Background(), "alpha", "silent post-dismiss wakeup", SendOptions{Source: "ripple:rpl_post_dismiss"}); err != nil {
		t.Fatalf("Send post-dismiss silent wakeup failed: %v", err)
	}
	h.TriggerComposerPredictionAsync("alpha")
	waitComposerPredIdle(t, h, "alpha", 3*time.Second)
	if calls.Load() != 5 {
		t.Fatalf("expected dismissed target not to re-run background model, got %d calls", calls.Load())
	}
	if got := h.ComposerPredictionForBot("alpha"); got != nil {
		t.Fatalf("expected dismissed prediction to stay nil, got %+v", got)
	}
}

func TestComposerPredictionRestartHydrationDedupAndLifecycleCleanup(t *testing.T) {
	var calls atomic.Int32
	bgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "gpt-4o-mini",
			"choices": []map[string]any{
				{"message": map[string]any{"content": `{"prediction":"Run full verification"}`}},
			},
		})
	}))
	defer bgSrv.Close()

	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "bots.json")
	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		ConfigPath:     cfgPath,
		SharedDir:      filepath.Join(tmp, "_shared"),
		StateFile:      filepath.Join(tmp, "hub.db"),
		PrimaryBotID:   "beta",
		DefaultHarness: "fake-restart-dedup",
		BackgroundModel: &config.BackgroundModelConfig{
			Provider: config.BackgroundModelProviderOpenAI,
			BaseURL:  bgSrv.URL,
			Model:    "gpt-4o-mini",
			APIKey:   "test-key",
		},
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "fake-restart-dedup"},
			{ID: "beta", Name: "Beta", Workspace: filepath.Join(tmp, "workspaces", "beta"), Harness: "fake-restart-dedup"},
		},
	}
	rawCfg, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	if err := os.WriteFile(cfgPath, rawCfg, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	openHub := func(replyFn func(string) string) *Hub {
		reg := harness.NewRegistry()
		reg.Register(&composerPredFakeRunner{kind: "fake-restart-dedup", reply: replyFn})
		st, err := state.NewStore(cfg.StateFile)
		if err != nil {
			t.Fatalf("NewStore: %v", err)
		}
		return New(cfg, st, nil, reg)
	}

	// Hub 1: visible turn generates persisted prediction (1 call).
	h1 := openHub(func(_ string) string { return "Build succeeded." })
	subID1, evCh1 := h1.Subscribe()
	if _, err := h1.Send(context.Background(), "alpha", "Build status?", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("h1 Send failed: %v", err)
	}
	pred1 := waitComposerPredictionEvent(t, evCh1, 3*time.Second, func(p ComposerPrediction) bool {
		return p.BotID == "alpha" && p.Text == "Run full verification"
	})
	waitComposerPredIdle(t, h1, "alpha", 3*time.Second)
	h1.Unsubscribe(subID1)
	h1.Close()
	if calls.Load() != 1 {
		t.Fatalf("expected 1 call on hub 1, got %d", calls.Load())
	}

	// Hub 2: reopened on same SQLite DB; silent wakeup and direct trigger must reuse persisted prediction without re-calling LLM.
	h2 := openHub(func(_ string) string { return "NO_REPLY" })
	defer h2.Close()
	if _, err := h2.Send(context.Background(), "alpha", "silent after restart", SendOptions{Source: "task:tsk_restart"}); err != nil {
		t.Fatalf("h2 silent wakeup failed: %v", err)
	}
	h2.TriggerComposerPredictionAsync("alpha")
	waitComposerPredIdle(t, h2, "alpha", 3*time.Second)
	if calls.Load() != 1 {
		t.Fatalf("expected 0 extra background calls after restart + silent wakeup, got %d total", calls.Load())
	}
	got := h2.ComposerPredictionForBot("alpha")
	if got == nil || got.Text != pred1.Text || got.MessageID != pred1.MessageID {
		t.Fatalf("expected persisted prediction preserved after restart + silent wakeup, got %+v vs %+v", got, pred1)
	}

	// ResetSession clears state cleanly; DeleteBot removes in-memory map entry with no leak.
	if _, _, err := h2.ResetSession("alpha"); err != nil {
		t.Fatalf("ResetSession failed: %v", err)
	}
	h2.composerPredMu.Lock()
	stAfterReset := h2.composerPreds["alpha"]
	resetClean := stAfterReset != nil && stAfterReset.current == nil && stAfterReset.completedTarget == (composerPredTarget{}) && stAfterReset.inFlightTarget == (composerPredTarget{})
	h2.composerPredMu.Unlock()
	if !resetClean {
		t.Fatalf("expected ResetSession to clear current/completed/inFlight targets, got %+v", stAfterReset)
	}

	if err := h2.DeleteBot("alpha"); err != nil {
		t.Fatalf("DeleteBot failed: %v", err)
	}
	h2.composerPredMu.Lock()
	_, leaked := h2.composerPreds["alpha"]
	h2.composerPredMu.Unlock()
	if leaked {
		t.Fatal("expected DeleteBot to remove bot entry from composerPreds map")
	}
}
