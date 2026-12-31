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
	// Plan A: Send must NOT auto-trigger composer prediction in the background.
	waitComposerPredIdle(t, h, "alpha", 2*time.Second)
	if calls.Load() != 0 {
		t.Fatalf("expected 0 automatic background calls after Send, got %d", calls.Load())
	}

	trigRes, err := h.TriggerComposerPrediction("alpha", "")
	if err != nil {
		t.Fatalf("TriggerComposerPrediction failed: %v", err)
	}
	if trigRes.Status != "triggered" || trigRes.Reason != "started" {
		t.Fatalf("TriggerComposerPrediction = %+v, want triggered/started", trigRes)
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

	// Subsequent trigger for the same (sessionID, messageID) returns cached without calling model.
	cachedRes, err := h.TriggerComposerPrediction("alpha", pred.SessionID)
	if err != nil {
		t.Fatalf("cached TriggerComposerPrediction failed: %v", err)
	}
	if cachedRes.Status != "cached" || cachedRes.Prediction == nil || cachedRes.Prediction.Text != pred.Text {
		t.Fatalf("cached TriggerComposerPrediction = %+v, want cached prediction %q", cachedRes, pred.Text)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected cached trigger to make 0 extra LLM calls, got %d", calls.Load())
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
	res, err := h.TriggerComposerPrediction("alpha", "")
	if err != nil || res.Status != "skipped" {
		t.Fatalf("empty session trigger = (%+v, %v), want skipped", res, err)
	}

	// 2. NO_REPLY assistant message -> 0 calls.
	if _, err := h.Send(context.Background(), "alpha", "ping", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Send failed: %v", err)
	}
	res, err = h.TriggerComposerPrediction("alpha", "")
	if err != nil || res.Status != "skipped" {
		t.Fatalf("NO_REPLY trigger = (%+v, %v), want skipped", res, err)
	}

	// 3. Toggle disabled -> 0 calls even with normal assistant message.
	runner.reply = func(_ string) string { return "Pick option A or option B?" }
	if err := h.SetComposerPredictionsEnabled(false); err != nil {
		t.Fatalf("disable failed: %v", err)
	}
	if _, err := h.Send(context.Background(), "alpha", "show options", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Send failed: %v", err)
	}
	res, err = h.TriggerComposerPrediction("alpha", "")
	if err != nil || res.Status != "skipped" || res.Reason != "disabled" {
		t.Fatalf("disabled trigger = (%+v, %v), want skipped/disabled", res, err)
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
	res, err = h.TriggerComposerPrediction("alpha", "")
	if err != nil || res.Status != "skipped" || res.Reason != "last_message_not_assistant" {
		t.Fatalf("last-user trigger = (%+v, %v), want skipped/last_message_not_assistant", res, err)
	}

	// 5. Unconfigured background model -> 0 calls.
	hNoBG, _ := newComposerPredTestHub(t, "", runner)
	if _, err := hNoBG.Send(context.Background(), "alpha", "hello", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Send no-bg failed: %v", err)
	}
	res, err = hNoBG.TriggerComposerPrediction("alpha", "")
	if err != nil || res.Status != "skipped" || res.Reason != "background_model_unconfigured" {
		t.Fatalf("no-bg trigger = (%+v, %v), want skipped/background_model_unconfigured", res, err)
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
	res, err := h.TriggerComposerPrediction("alpha", "")
	if err != nil || res.Status != "triggered" {
		t.Fatalf("TriggerComposerPrediction = (%+v, %v), want triggered", res, err)
	}
	select {
	case <-called:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for background call")
	}
	waitComposerPredIdle(t, h, "alpha", 3*time.Second)

	// Re-triggering same message after intentional silence must skip without another LLM call.
	res2, err := h.TriggerComposerPrediction("alpha", "")
	if err != nil || res2.Status != "skipped" || res2.Reason != "empty_cached" {
		t.Fatalf("second TriggerComposerPrediction after silence = (%+v, %v), want skipped/empty_cached", res2, err)
	}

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
	if res, err := h.TriggerComposerPrediction("alpha", ""); err != nil || res.Status != "triggered" {
		t.Fatalf("TriggerComposerPrediction = (%+v, %v), want triggered", res, err)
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
	if !strings.Contains(composerPredictionSystemPrompt, "Silence first") || !strings.Contains(composerPredictionSystemPrompt, "needReply") {
		t.Fatal("expected silence-first two-gate guidance in composerPredictionSystemPrompt")
	}
	if strings.Contains(composerPredictionSystemPrompt, "Be proactive") {
		t.Fatal("did not expect legacy proactive wording in composerPredictionSystemPrompt")
	}
	cases := []struct {
		name      string
		raw       string
		lastAsst  string
		activeBg  bool
		want      string
	}{
		{name: "chinese ok filtered", raw: `{"prediction":"好的"}`, want: ""},                                                     // i18n:allow-cjk
		{name: "chinese received with punct filtered", raw: `{"prediction":"收到。"}`, want: ""},                                  // i18n:allow-cjk
		{name: "chinese multi clause pleasantry filtered", raw: `{"needReply":true,"prediction":"好的，收到，辛苦了！"}`, want: ""}, // i18n:allow-cjk
		{name: "chinese thanks filtered", raw: `{"prediction":"谢谢！"}`, want: ""},                                               // i18n:allow-cjk
		{name: "chinese wait ack filtered", raw: `{"needReply":true,"prediction":"好，我等结果"}`, want: ""},                       // i18n:allow-cjk
		{name: "english ok filtered", raw: `{"prediction":"OK!"}`, want: ""},
		{name: "english thanks filtered", raw: `{"prediction":"Thanks."}`, want: ""},
		{name: "english got it thanks filtered", raw: `{"needReply":true,"prediction":"Got it, thanks!"}`, want: ""},
		{name: "english sounds good filtered", raw: `{"prediction":"Sounds good!"}`, want: ""},
		{name: "needReply false overrides non-empty prediction", raw: `{"needReply":false,"prediction":"按方案 A 拍板"}`, want: ""}, // i18n:allow-cjk
		{name: "sentinel silence filtered", raw: `{"needReply":true,"prediction":"无需回复"}`, want: ""},                         // i18n:allow-cjk
		{name: "progress nudge rejected while bg task active", raw: `{"needReply":true,"prediction":"后台排查进展怎么样了？"}`, activeBg: true, want: ""}, // i18n:allow-cjk
		{name: "english progress nudge rejected while bg task active", raw: `{"needReply":true,"prediction":"Any update on the background task?"}`, activeBg: true, want: ""},
		{name: "verbatim echo of assistant rejected", raw: `{"needReply":true,"prediction":"已完成登录修复并合并到 main"}`, lastAsst: "已完成登录修复并合并到 main。", want: ""}, // i18n:allow-cjk
		{name: "option excerpt from longer A/B prompt kept", raw: `{"needReply":true,"prediction":"先发 staging 验证"}`, lastAsst: "有两个方案：方案 A 先发 staging 验证，方案 B 直接合并到 main 并发布，你选哪个？", want: "先发 staging 验证"}, // i18n:allow-cjk
		{name: "substantive chinese decision kept", raw: `{"needReply":true,"prediction":"按方案 A 拍板"}`, want: "按方案 A 拍板"}, // i18n:allow-cjk
		{name: "substantive chinese after ok kept", raw: `{"prediction":"好的，按方案一直接改"}`, want: "好的，按方案一直接改"},          // i18n:allow-cjk
		{name: "substantive english after ok kept", raw: `{"prediction":"OK, deploy to staging and run checks"}`, want: "OK, deploy to staging and run checks"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseComposerPredictionResponseForContext(tc.raw, tc.lastAsst, tc.activeBg); got != tc.want {
				t.Fatalf("parseComposerPredictionResponseForContext(%q, %q, %v) = %q, want %q", tc.raw, tc.lastAsst, tc.activeBg, got, tc.want)
			}
		})
	}
}

func TestComposerPredictionSilenceFirstGates(t *testing.T) {
	var (
		calls      atomic.Int32
		promptMu   sync.Mutex
		lastPrompt string
		bgReplyMu  sync.Mutex
		bgReply    = `{"needReply":true,"prediction":"按方案 A 拍板"}` // i18n:allow-cjk
	)
	bgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var reqBody struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&reqBody)
		promptMu.Lock()
		if len(reqBody.Messages) > 0 {
			lastPrompt = reqBody.Messages[len(reqBody.Messages)-1].Content
		}
		promptMu.Unlock()
		bgReplyMu.Lock()
		replyText := bgReply
		bgReplyMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "gpt-4o-mini",
			"choices": []map[string]any{
				{"message": map[string]any{"content": replyText}},
			},
		})
	}))
	defer bgSrv.Close()

	var replyMu sync.Mutex
	curReply := "有两个方案：方案 A 最小改动，方案 B 全量重构，按哪个来？" // i18n:allow-cjk
	runner := &composerPredFakeRunner{
		kind: "fake-silence-first",
		reply: func(_ string) string {
			replyMu.Lock()
			defer replyMu.Unlock()
			return curReply
		},
	}
	h, _ := newComposerPredTestHub(t, bgSrv.URL, runner)
	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	// 1. Explicit A/B question -> generates single actionable suggestion.
	if _, err := h.Send(context.Background(), "alpha", "给下方案", SendOptions{Source: "web"}); err != nil { // i18n:allow-cjk
		t.Fatalf("Send failed: %v", err)
	}
	res, err := h.TriggerComposerPrediction("alpha", "")
	if err != nil || res.Status != "triggered" {
		t.Fatalf("TriggerComposerPrediction(question) = (%+v, %v), want triggered", res, err)
	}
	pred := waitComposerPredictionEvent(t, evCh, 3*time.Second, func(p ComposerPrediction) bool {
		return p.BotID == "alpha" && p.Text == "按方案 A 拍板" // i18n:allow-cjk
	})
	if pred.Text != "按方案 A 拍板" { // i18n:allow-cjk
		t.Fatalf("pred.Text = %q", pred.Text)
	}
	waitComposerPredIdle(t, h, "alpha", 3*time.Second)

	// 2. Active background task running + transitional reply -> clears old prediction & skips with 0 LLM calls.
	callsBefore := calls.Load()
	bgTask := state.BotTask{
		ID:       "tsk_bg_1",
		BotID:    "alpha",
		Kind:     state.TaskKindWorker,
		Title:    "Investigate logs",
		Prompt:   "Check error logs",
		Status:   state.TaskStatusRunning,
		Delivery: state.TaskDeliveryWake,
	}
	if _, err := h.store.CreateBotTask(bgTask); err != nil {
		t.Fatalf("CreateBotTask: %v", err)
	}
	replyMu.Lock()
	curReply = "已派后台排查日志，有结果第一时间同步你。" // i18n:allow-cjk
	replyMu.Unlock()
	if _, err := h.Send(context.Background(), "alpha", "帮我查下报错", SendOptions{Source: "web"}); err != nil { // i18n:allow-cjk
		t.Fatalf("Send transitional failed: %v", err)
	}
	res, err = h.TriggerComposerPrediction("alpha", "")
	if err != nil || res.Status != "skipped" || res.Reason != "active_background_tasks" {
		t.Fatalf("active bg task + transitional trigger = (%+v, %v), want skipped/active_background_tasks", res, err)
	}
	if calls.Load() != callsBefore {
		t.Fatalf("expected 0 LLM calls during active background task, got +%d", calls.Load()-callsBefore)
	}
	if got := h.ComposerPredictionForBot("alpha"); got != nil {
		t.Fatalf("expected nil prediction while active bg task runs, got %+v", got)
	}

	// 3. Active background task running + explicit blocking decision question -> allowed, injects runtime context, filters progress nudge.
	replyMu.Lock()
	curReply = "后台正在排查日志，但需要先确认一下：定位后要直接合 main 还是先发 staging？" // i18n:allow-cjk
	replyMu.Unlock()
	if _, err := h.Send(context.Background(), "alpha", "有进展吗", SendOptions{Source: "web"}); err != nil { // i18n:allow-cjk
		t.Fatalf("Send blocking question failed: %v", err)
	}
	bgReplyMu.Lock()
	bgReply = `{"needReply":true,"prediction":"先发 staging 验证"}` // i18n:allow-cjk
	bgReplyMu.Unlock()
	res, err = h.TriggerComposerPrediction("alpha", "")
	if err != nil || res.Status != "triggered" {
		t.Fatalf("active bg task + explicit blocker trigger = (%+v, %v), want triggered", res, err)
	}
	_ = waitComposerPredictionEvent(t, evCh, 3*time.Second, func(p ComposerPrediction) bool {
		return p.BotID == "alpha" && p.Text == "先发 staging 验证" // i18n:allow-cjk
	})
	waitComposerPredIdle(t, h, "alpha", 3*time.Second)
	promptMu.Lock()
	gotPrompt := lastPrompt
	promptMu.Unlock()
	if !strings.Contains(gotPrompt, "Runtime status:") || !strings.Contains(gotPrompt, "Active background work running") {
		t.Fatalf("expected runtime status context injected into prompt, got: %s", gotPrompt)
	}

	// Mark task completed so subsequent gates are tested cleanly.
	bgTask.Status = state.TaskStatusCompleted
	if err := h.store.UpdateBotTask(bgTask); err != nil {
		t.Fatalf("UpdateBotTask: %v", err)
	}

	// 4. Active Ripple clears existing prediction and skips non-question reply with 0 LLM calls.
	if _, err := h.store.CreateRipple(state.Ripple{
		ID:     "rpl_bg_1",
		BotID:  "alpha",
		Title:  "Refactor auth",
		Goal:   "Refactor auth flow",
		Status: state.RippleStatusActive,
	}); err != nil {
		t.Fatalf("CreateRipple: %v", err)
	}
	replyMu.Lock()
	curReply = "已把任务拆给团队成员并行处理，完成后汇总给你。" // i18n:allow-cjk
	replyMu.Unlock()
	if _, err := h.Send(context.Background(), "alpha", "拆任务开工", SendOptions{Source: "web"}); err != nil { // i18n:allow-cjk
		t.Fatalf("Send ripple ack failed: %v", err)
	}
	callsBefore = calls.Load()
	res, err = h.TriggerComposerPrediction("alpha", "")
	if err != nil || res.Status != "skipped" || res.Reason != "active_background_tasks" {
		t.Fatalf("active ripple trigger = (%+v, %v), want skipped/active_background_tasks", res, err)
	}
	if calls.Load() != callsBefore {
		t.Fatalf("expected 0 LLM calls during active ripple, got +%d", calls.Load()-callsBefore)
	}
	rpl, ok, _ := h.store.GetRipple("rpl_bg_1")
	if ok {
		rpl.Status = state.RippleStatusCompleted
		_ = h.store.UpdateRipple(rpl)
	}

	// 5. Transitional dispatch ack even without local BotTask skips deterministically with 0 LLM calls.
	replyMu.Lock()
	curReply = "已转交后端同事排查，稍后同步你。" // i18n:allow-cjk
	replyMu.Unlock()
	if _, err := h.Send(context.Background(), "alpha", "转交处理", SendOptions{Source: "web"}); err != nil { // i18n:allow-cjk
		t.Fatalf("Send handoff ack failed: %v", err)
	}
	callsBefore = calls.Load()
	res, err = h.TriggerComposerPrediction("alpha", "")
	if err != nil || res.Status != "skipped" || res.Reason != "transitional_reply" {
		t.Fatalf("transitional reply trigger = (%+v, %v), want skipped/transitional_reply", res, err)
	}
	if calls.Load() != callsBefore {
		t.Fatalf("expected 0 LLM calls on transitional dispatch ack, got +%d", calls.Load()-callsBefore)
	}

	// 6. Pending interactive ChatCard in current turn -> 0 LLM calls (both as last message and followed by assistant text).
	if _, err := h.CreateChatCard("alpha", ChatCardCreateRequest{
		Kind:  "confirm",
		Title: "Confirm production deploy",
	}); err != nil {
		t.Fatalf("CreateChatCard: %v", err)
	}
	callsBefore = calls.Load()
	res, err = h.TriggerComposerPrediction("alpha", "")
	if err != nil || res.Status != "skipped" || res.Reason != "last_message_not_assistant" {
		t.Fatalf("pending card as latest msg = (%+v, %v), want skipped/last_message_not_assistant", res, err)
	}
	sess, _ := h.store.Get("alpha")
	h.appendMessage(state.ChatMessage{
		BotID:     "alpha",
		SessionID: sess.ID,
		Role:      "assistant",
		From:      "bot:alpha",
		Text:      "Please confirm using the card above?",
	})
	res, err = h.TriggerComposerPrediction("alpha", "")
	if err != nil || res.Status != "skipped" || res.Reason != "pending_interaction" {
		t.Fatalf("pending card in current turn = (%+v, %v), want skipped/pending_interaction", res, err)
	}
	if calls.Load() != callsBefore {
		t.Fatalf("expected 0 LLM calls with pending chat card, got +%d", calls.Load()-callsBefore)
	}

	// 7. Pending NextSteps card on latest assistant message -> 0 LLM calls.
	h.appendMessage(state.ChatMessage{
		BotID:     "alpha",
		SessionID: sess.ID,
		Role:      "user",
		From:      "web",
		Text:      "next turn",
	})
	h.appendMessage(state.ChatMessage{
		BotID:     "alpha",
		SessionID: sess.ID,
		Role:      "assistant",
		From:      "bot:alpha",
		Text:      "Pick one of the options below?",
		NextSteps: &state.NextStepCard{
			Title:   "Next move",
			Options: []state.NextStepOption{{ID: "a", Label: "Ship", Prompt: "Ship it"}},
		},
	})
	callsBefore = calls.Load()
	res, err = h.TriggerComposerPrediction("alpha", "")
	if err != nil || res.Status != "skipped" || res.Reason != "pending_interaction" {
		t.Fatalf("pending NextSteps trigger = (%+v, %v), want skipped/pending_interaction", res, err)
	}
	if calls.Load() != callsBefore {
		t.Fatalf("expected 0 LLM calls with pending NextSteps card, got +%d", calls.Load()-callsBefore)
	}

	// 8. Pending approval clears existing prediction and blocks trigger with 0 LLM calls.
	replyMu.Lock()
	curReply = "Should we proceed with cleanup?"
	replyMu.Unlock()
	bgReplyMu.Lock()
	bgReply = `{"needReply":true,"prediction":"Proceed with cleanup"}`
	bgReplyMu.Unlock()
	if _, err := h.Send(context.Background(), "alpha", "clean up?", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Send failed: %v", err)
	}
	res, err = h.TriggerComposerPrediction("alpha", "")
	if err != nil || res.Status != "triggered" {
		t.Fatalf("TriggerComposerPrediction before approval = (%+v, %v), want triggered", res, err)
	}
	_ = waitComposerPredictionEvent(t, evCh, 3*time.Second, func(p ComposerPrediction) bool {
		return p.BotID == "alpha" && p.Text == "Proceed with cleanup"
	})
	waitComposerPredIdle(t, h, "alpha", 3*time.Second)

	apCtx, apCancel := context.WithCancel(context.Background())
	apDone := make(chan struct{})
	botCfg, _ := h.GetBot("alpha")
	go func() {
		defer close(apDone)
		_, _ = h.RequestApproval(apCtx, botCfg, "ask", harness.PermissionRequest{
			ToolName: "bash",
			Title:    "Run rm",
		})
	}()
	// Wait for approval to register and verify prediction was immediately cleared.
	waitForHubCondition(t, 2*time.Second, func() bool {
		return len(h.ListApprovals("alpha")) > 0
	}, "pending approval registered")
	if got := h.ComposerPredictionForBot("alpha"); got != nil {
		t.Fatalf("expected approval creation to clear prediction immediately, got %+v", got)
	}
	callsBefore = calls.Load()
	res, err = h.TriggerComposerPrediction("alpha", "")
	if err != nil || res.Status != "skipped" || res.Reason != "pending_interaction" {
		t.Fatalf("pending approval trigger = (%+v, %v), want skipped/pending_interaction", res, err)
	}
	if calls.Load() != callsBefore {
		t.Fatalf("expected 0 LLM calls with pending approval, got +%d", calls.Load()-callsBefore)
	}
	apCancel()
	<-apDone

	// 9. Concluded wrap-up where model obeys Gate 1 (needReply=false) -> empty cached, composer stays clean.
	replyMu.Lock()
	curReply = "已合并到 main 并验证完成，所有检查通过。" // i18n:allow-cjk
	replyMu.Unlock()
	bgReplyMu.Lock()
	bgReply = `{"needReply":false,"prediction":""}`
	bgReplyMu.Unlock()
	if _, err := h.Send(context.Background(), "alpha", "合完告诉我", SendOptions{Source: "web"}); err != nil { // i18n:allow-cjk
		t.Fatalf("Send wrap-up failed: %v", err)
	}
	res, err = h.TriggerComposerPrediction("alpha", "")
	if err != nil || res.Status != "triggered" {
		t.Fatalf("wrap-up trigger = (%+v, %v), want triggered", res, err)
	}
	waitComposerPredIdle(t, h, "alpha", 3*time.Second)
	if got := h.ComposerPredictionForBot("alpha"); got != nil {
		t.Fatalf("expected nil prediction on concluded wrap-up, got %+v", got)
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
	if res, err := h1.TriggerComposerPrediction("alpha", ""); err != nil || res.Status != "triggered" {
		t.Fatalf("TriggerComposerPrediction = (%+v, %v), want triggered", res, err)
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

func TestComposerPredictionSilentTurnsZeroCallsAndInternalWakeupPreservesPrediction(t *testing.T) {
	var calls atomic.Int32
	bgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "gpt-4o-mini",
			"choices": []map[string]any{
				{"message": map[string]any{"content": `{"prediction":"Deploy to staging now"}`}},
			},
		})
	}))
	defer bgSrv.Close()

	var replyMu sync.Mutex
	curReply := "Root cause identified. Ready to deploy?"
	runner := &composerPredFakeRunner{
		kind: "fake-silent-turn",
		reply: func(_ string) string {
			replyMu.Lock()
			defer replyMu.Unlock()
			return curReply
		},
	}
	h, _ := newComposerPredTestHub(t, bgSrv.URL, runner)
	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	// 1. User turn, routine wakeup, task wakeup, and ripple wakeup must NOT auto-trigger background calls.
	if _, err := h.Send(context.Background(), "alpha", "Check deploy readiness", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Send web failed: %v", err)
	}
	replyMu.Lock()
	curReply = "NO_REPLY"
	replyMu.Unlock()
	for _, src := range []string{"routine:daily", "task:sub1", "ripple:r1"} {
		if _, err := h.Send(context.Background(), "alpha", "internal wakeup "+src, SendOptions{Source: src}); err != nil {
			t.Fatalf("Send %s failed: %v", src, err)
		}
	}
	waitComposerPredIdle(t, h, "alpha", 2*time.Second)
	if calls.Load() != 0 {
		t.Fatalf("expected 0 auto background calls across web/routine/task/ripple turns, got %d", calls.Load())
	}

	// 2. On-demand trigger skips trailing internal messages and generates prediction for latest visible assistant reply.
	res, err := h.TriggerComposerPrediction("alpha", "")
	if err != nil || res.Status != "triggered" || res.Reason != "started" {
		t.Fatalf("TriggerComposerPrediction = (%+v, %v), want triggered/started", res, err)
	}
	pred1 := waitComposerPredictionEvent(t, evCh, 3*time.Second, func(p ComposerPrediction) bool {
		return p.BotID == "alpha" && p.Text == "Deploy to staging now"
	})
	if calls.Load() != 1 {
		t.Fatalf("expected 1 background call after on-demand trigger, got %d", calls.Load())
	}

	// 3. Another silent internal wakeup (NO_REPLY) must NOT clear the valid existing prediction.
	if _, err := h.Send(context.Background(), "alpha", "silent routine tick", SendOptions{Source: "routine:watch"}); err != nil {
		t.Fatalf("Send silent routine failed: %v", err)
	}
	if got := h.ComposerPredictionForBot("alpha"); got == nil || got.Text != pred1.Text || got.MessageID != pred1.MessageID {
		t.Fatalf("silent internal wakeup must preserve valid prediction, got %+v (want %+v)", got, pred1)
	}
	sts, err := h.Status("alpha")
	if err != nil || len(sts) != 1 || sts[0].ComposerPrediction == nil || sts[0].ComposerPrediction.Text != pred1.Text {
		t.Fatalf("BotStatus must retain prediction after silent internal wakeup, got %+v err=%v", sts, err)
	}
	if calls.Load() != 1 {
		t.Fatalf("silent internal wakeup must not trigger extra background calls, got %d", calls.Load())
	}

	// 4. An internal wakeup that DOES emit a new visible assistant message clears the stale prediction.
	replyMu.Lock()
	curReply = "Alert: disk usage crossed 90% on prod."
	replyMu.Unlock()
	if _, err := h.Send(context.Background(), "alpha", "loud routine alert", SendOptions{Source: "routine:alert"}); err != nil {
		t.Fatalf("Send loud routine failed: %v", err)
	}
	if got := h.ComposerPredictionForBot("alpha"); got != nil {
		t.Fatalf("loud internal wakeup emitting visible assistant reply must clear stale prediction, got %+v", got)
	}
	if calls.Load() != 1 {
		t.Fatalf("loud internal wakeup must still not auto-trigger background call, got %d", calls.Load())
	}

	// 5. Triggering on the new visible assistant message generates a fresh prediction;
	// sending a new visible user message clears it.
	res2, err := h.TriggerComposerPrediction("alpha", "")
	if err != nil || res2.Status != "triggered" {
		t.Fatalf("second TriggerComposerPrediction = (%+v, %v), want triggered", res2, err)
	}
	pred2 := waitComposerPredictionEvent(t, evCh, 3*time.Second, func(p ComposerPrediction) bool {
		return p.BotID == "alpha" && p.Text == "Deploy to staging now" && p.MessageID != pred1.MessageID
	})
	if pred2.MessageID == pred1.MessageID {
		t.Fatalf("expected new messageID for fresh prediction, got same %q", pred2.MessageID)
	}
	replyMu.Lock()
	curReply = "Cleaned up logs."
	replyMu.Unlock()
	if _, err := h.Send(context.Background(), "alpha", "Clean old logs", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Send user turn failed: %v", err)
	}
	if got := h.ComposerPredictionForBot("alpha"); got != nil {
		t.Fatalf("new visible user turn must clear previous prediction, got %+v", got)
	}
}

func TestComposerPredictionConcurrentDedupeCacheAndDismissAcrossRestart(t *testing.T) {
	var calls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	var startOnce sync.Once

	bgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if n == 1 {
			startOnce.Do(func() { close(started) })
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "gpt-4o-mini",
			"choices": []map[string]any{
				{"message": map[string]any{"content": `{"prediction":"Merge and run CI"}`}},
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
		DefaultHarness: "fake-dedupe",
		BackgroundModel: &config.BackgroundModelConfig{
			Provider: config.BackgroundModelProviderOpenAI,
			BaseURL:  bgSrv.URL,
			Model:    "gpt-4o-mini",
			APIKey:   "test-key",
		},
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "fake-dedupe"},
		},
	}
	rawCfg, _ := json.MarshalIndent(cfg, "", "  ")
	if err := os.WriteFile(cfgPath, rawCfg, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	openHub := func() *Hub {
		reg := harness.NewRegistry()
		reg.Register(&composerPredFakeRunner{kind: "fake-dedupe"})
		st, err := state.NewStore(cfg.StateFile)
		if err != nil {
			t.Fatalf("NewStore: %v", err)
		}
		return New(cfg, st, nil, reg)
	}

	h := openHub()
	subID, evCh := h.Subscribe()

	if _, err := h.Send(context.Background(), "alpha", "Ready to merge?", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Send failed: %v", err)
	}
	sess, ok := h.store.Get("alpha")
	if !ok || sess.ID == "" {
		t.Fatal("expected active session")
	}

	// Session mismatch skips cleanly.
	mismatch, err := h.TriggerComposerPrediction("alpha", "ses_wrong")
	if err != nil || mismatch.Status != "skipped" || mismatch.Reason != "session_mismatch" {
		t.Fatalf("session mismatch trigger = (%+v, %v), want skipped/session_mismatch", mismatch, err)
	}

	// Fan out 20 concurrent triggers for the exact same (sessionID, messageID) under -race.
	const workers = 20
	results := make([]ComposerPredictionTriggerResult, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	gate := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-gate
			results[idx], errs[idx] = h.TriggerComposerPrediction("alpha", sess.ID)
		}(i)
	}
	close(gate)
	wg.Wait()

	startedCount, inFlightCount := 0, 0
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d err: %v", i, errs[i])
		}
		if results[i].Status != "triggered" {
			t.Fatalf("worker %d status = %+v, want triggered", i, results[i])
		}
		switch results[i].Reason {
		case "started":
			startedCount++
		case "in_flight":
			inFlightCount++
		default:
			t.Fatalf("worker %d unexpected reason: %+v", i, results[i])
		}
	}
	if startedCount != 1 || inFlightCount != workers-1 {
		t.Fatalf("coalescing mismatch: started=%d in_flight=%d (want 1 and %d)", startedCount, inFlightCount, workers-1)
	}

	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for single background prediction request")
	}
	close(release)

	pred := waitComposerPredictionEvent(t, evCh, 3*time.Second, func(p ComposerPrediction) bool {
		return p.BotID == "alpha" && p.Text == "Merge and run CI"
	})
	waitComposerPredIdle(t, h, "alpha", 3*time.Second)
	if calls.Load() != 1 {
		t.Fatalf("expected exactly 1 background call across %d concurrent triggers, got %d", workers, calls.Load())
	}

	// Cache reuse: subsequent trigger returns cached + prediction without calling model.
	cached, err := h.TriggerComposerPrediction("alpha", sess.ID)
	if err != nil || cached.Status != "cached" || cached.Prediction == nil || cached.Prediction.Text != pred.Text || cached.Prediction.MessageID != pred.MessageID {
		t.Fatalf("cached trigger = (%+v, %v), want cached prediction %+v", cached, err, pred)
	}
	if calls.Load() != 1 {
		t.Fatalf("cache hit must not call background model, got %d calls", calls.Load())
	}

	// Manual dismiss suppresses re-generation for the same (sessionID, messageID).
	if _, err := h.DismissComposerPrediction("alpha"); err != nil {
		t.Fatalf("DismissComposerPrediction: %v", err)
	}
	dismissed, err := h.TriggerComposerPrediction("alpha", sess.ID)
	if err != nil || dismissed.Status != "skipped" || dismissed.Reason != "dismissed" {
		t.Fatalf("post-dismiss trigger = (%+v, %v), want skipped/dismissed", dismissed, err)
	}
	if calls.Load() != 1 {
		t.Fatalf("dismissed trigger must not call background model, got %d calls", calls.Load())
	}

	// Restart Hub on the same SQLite DB: dismissed key must persist and still skip.
	h.Unsubscribe(subID)
	h.Close()

	h2 := openHub()
	defer h2.Close()
	dismissedAfterRestart, err := h2.TriggerComposerPrediction("alpha", sess.ID)
	if err != nil || dismissedAfterRestart.Status != "skipped" || dismissedAfterRestart.Reason != "dismissed" {
		t.Fatalf("post-restart dismissed trigger = (%+v, %v), want skipped/dismissed", dismissedAfterRestart, err)
	}
	if calls.Load() != 1 {
		t.Fatalf("post-restart dismissed trigger must not call background model, got %d calls", calls.Load())
	}

	// New assistant message breaks the old dismiss and allows fresh prediction.
	sub2, evCh2 := h2.Subscribe()
	defer h2.Unsubscribe(sub2)
	if _, err := h2.Send(context.Background(), "alpha", "Next step?", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Send after dismiss failed: %v", err)
	}
	fresh, err := h2.TriggerComposerPrediction("alpha", sess.ID)
	if err != nil || fresh.Status != "triggered" || fresh.Reason != "started" {
		t.Fatalf("fresh trigger after new message = (%+v, %v), want triggered/started", fresh, err)
	}
	_ = waitComposerPredictionEvent(t, evCh2, 3*time.Second, func(p ComposerPrediction) bool {
		return p.BotID == "alpha" && p.Text == "Merge and run CI" && p.MessageID != pred.MessageID
	})
	if calls.Load() != 2 {
		t.Fatalf("expected 2 total background calls after new assistant message, got %d", calls.Load())
	}
}

type captureBgHarness struct {
	kind   string
	mu     sync.Mutex
	calls  []config.BotConfig
	optDescs []harness.ModelOptionDescriptor
}

func (c *captureBgHarness) Kind() string                           { return c.kind }
func (c *captureBgHarness) Label() string                          { return c.kind }
func (c *captureBgHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (c *captureBgHarness) Close()                                 {}
func (c *captureBgHarness) ModelOptionDescriptors() []harness.ModelOptionDescriptor {
	return c.optDescs
}
func (c *captureBgHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	c.mu.Lock()
	botCopy := opts.Bot
	botCopy.ModelOptions = config.CloneModelOptions(opts.Bot.ModelOptions)
	c.calls = append(c.calls, botCopy)
	c.mu.Unlock()
	return &harness.TurnResult{
		BotID: opts.Bot.ID,
		Text:  `{"prediction":"Ship it"}`,
		Model: opts.Bot.Model,
	}, nil
}

func TestComposerPredictionAutoDowngradeAllDefaultRegistryHarnesses(t *testing.T) {
	// 1. Audit EVERY harness registered in harness.NewDefaultRegistry (all 14 built-ins).
	defaultReg := harness.NewDefaultRegistry(&config.HubConfig{})
	allHarnesses := defaultReg.All()
	if len(allHarnesses) < 14 {
		t.Fatalf("expected >=14 built-in harnesses in NewDefaultRegistry, got %d", len(allHarnesses))
	}

	type harnessExpect struct {
		inModel     string
		wantModel   string
		wantEffort  string
		keepModel   string
	}
	expectations := map[string]harnessExpect{
		"opencode":  {inModel: "openai/gpt-5.4:high", wantModel: "openai/gpt-5.4", wantEffort: "low", keepModel: "openai/gpt-5.4:low"},
		"codebuddy": {inModel: "claude-sonnet-4-6:high", wantModel: "claude-sonnet-4-6", wantEffort: "low", keepModel: "claude-sonnet-4-6:low"},
		"qoder":     {inModel: "qoder-pro:xhigh", wantModel: "qoder-pro", wantEffort: "low", keepModel: "qoder-pro"},
		"codex":     {inModel: "gpt-5.4:xhigh", wantModel: "gpt-5.4", wantEffort: "low", keepModel: "gpt-5.4:minimal"},
		"claude":    {inModel: "claude-opus-4-6[1m]:high", wantModel: "claude-opus-4-6[1m]", wantEffort: "low", keepModel: "haiku"},
		"grok":      {inModel: "grok-4:max", wantModel: "grok-4", wantEffort: "low", keepModel: "grok-4"},
		"trae":      {inModel: "trae-pro:medium", wantModel: "trae-pro", wantEffort: "low", keepModel: "trae-pro"},
		"pi":        {inModel: "anthropic/claude-sonnet-4-5:high", wantModel: "anthropic/claude-sonnet-4-5:off", wantEffort: "", keepModel: "anthropic/claude-sonnet-4-5:off"},
		"dsh":       {inModel: "deepseek-account/deepseek-v4-pro:high", wantModel: "deepseek-account/deepseek-v4-pro", wantEffort: "low", keepModel: "deepseek-account/deepseek-v4-pro"},
		"agy":       {inModel: "gemini-4-neon-high", wantModel: "gemini-4-neon-low", wantEffort: "low", keepModel: "gemini-4-neon-low"},
		"copilot":   {inModel: "claude-sonnet-4-6-high", wantModel: "claude-sonnet-4-6-low", wantEffort: "low", keepModel: "gpt-4o-mini"},
		"kimi":      {inModel: "kimi-k2.5:high", wantModel: "kimi-k2.5", wantEffort: "low", keepModel: "kimi-k2.5"},
		"qwen":      {inModel: "qwen3-coder:max", wantModel: "qwen3-coder", wantEffort: "low", keepModel: "qwen-max"},
		"minimax":   {inModel: "MiniMax-M2.5:medium", wantModel: "MiniMax-M2.5", wantEffort: "low", keepModel: "MiniMax-M2.5"},
	}

	for _, r := range allHarnesses {
		kind := r.Kind()
		exp, ok := expectations[kind]
		if !ok {
			t.Fatalf("built-in harness %q missing from downgrade audit table", kind)
		}
		gotModel, gotOpts := downgradeComposerPredictionModel(kind, exp.inModel, r)
		if gotModel != exp.wantModel {
			t.Errorf("harness %q downgrade(%q) model = %q, want %q", kind, exp.inModel, gotModel, exp.wantModel)
		}
		gotEffort := ""
		if gotOpts != nil {
			gotEffort = gotOpts[harness.ModelOptionIDEffort]
		}
		if gotEffort != exp.wantEffort {
			t.Errorf("harness %q downgrade(%q) effort = %q, want %q (opts=%v)", kind, exp.inModel, gotEffort, exp.wantEffort, gotOpts)
		}
		// Already low/off or non-thinking model (including qwen-max) must remain untouched.
		keptModel, keptOpts := downgradeComposerPredictionModel(kind, exp.keepModel, r)
		if keptModel != exp.keepModel || len(keptOpts) != 0 {
			t.Errorf("harness %q keep(%q) = (%q, %v), want (%q, nil)", kind, exp.keepModel, keptModel, keptOpts, exp.keepModel)
		}
	}

	// 2. Additional edge cases across thinking suffixes & harness formats.
	extraCases := []struct {
		name       string
		kind       string
		in         string
		runner     harness.Harness
		wantModel  string
		wantOptKey string
		wantOptVal string
	}{
		{name: "pi xhigh", kind: "pi", in: "openai/gpt-5.4:xhigh", wantModel: "openai/gpt-5.4:off"},
		{name: "pi max", kind: "pi", in: "magpie/auto/deepseek-v4.1-flash:max", wantModel: "magpie/auto/deepseek-v4.1-flash:off"},
		{name: "pi medium", kind: "pi", in: "anthropic/claude-sonnet-4-5:medium", wantModel: "anthropic/claude-sonnet-4-5:off"},
		{name: "pi dash untouched", kind: "pi", in: "openai/gpt-5-high", wantModel: "openai/gpt-5-high"},
		{name: "claude dash max", kind: "claude", in: "claude-opus-4-6-max", wantModel: "claude-opus-4-6", wantOptKey: "effort", wantOptVal: "low"},
		{name: "claude dash medium", kind: "claude", in: "claude-sonnet-4-6-medium", wantModel: "claude-sonnet-4-6", wantOptKey: "effort", wantOptVal: "low"},
		{name: "codex dash xhigh", kind: "codex", in: "gpt-5.4-xhigh", wantModel: "gpt-5.4", wantOptKey: "effort", wantOptVal: "low"},
		{name: "opencode dash high", kind: "opencode", in: "google/gemini-2.5-pro-high", wantModel: "google/gemini-2.5-pro-low", wantOptKey: "effort", wantOptVal: "low"},
		{name: "opencode qwen-max untouched", kind: "opencode", in: "qwen/qwen-max", wantModel: "qwen/qwen-max"},
		{name: "opencode qwen-max:high", kind: "opencode", in: "qwen/qwen-max:high", wantModel: "qwen/qwen-max", wantOptKey: "effort", wantOptVal: "low"},
		{name: "agy colon high", kind: "agy", in: "gemini-4-neon:high", wantModel: "gemini-4-neon-low", wantOptKey: "effort", wantOptVal: "low"},
		{
			name:       "custom acp boolean thinking descriptor",
			kind:       "custom-acp",
			in:         "my-model:high",
			runner:     &captureBgHarness{kind: "custom-acp", optDescs: []harness.ModelOptionDescriptor{{ID: "thinking", Kind: harness.ModelOptionKindBoolean}}},
			wantModel:  "my-model",
			wantOptKey: "thinking",
			wantOptVal: "false",
		},
		{
			name: "custom acp select with off choice",
			kind: "custom-acp",
			in:   "my-model:high",
			runner: &captureBgHarness{kind: "custom-acp", optDescs: []harness.ModelOptionDescriptor{{
				ID:   "reasoning_effort",
				Kind: harness.ModelOptionKindSelect,
				Options: []harness.OptionChoice{
					{Value: "high"}, {Value: "medium"}, {Value: "low"}, {Value: "off"},
				},
			}}},
			wantModel:  "my-model",
			wantOptKey: "reasoning_effort",
			wantOptVal: "off",
		},
	}
	for _, tc := range extraCases {
		t.Run(tc.name, func(t *testing.T) {
			gotModel, gotOpts := downgradeComposerPredictionModel(tc.kind, tc.in, tc.runner)
			if gotModel != tc.wantModel {
				t.Fatalf("model = %q, want %q", gotModel, tc.wantModel)
			}
			if tc.wantOptKey == "" {
				if len(gotOpts) != 0 {
					t.Fatalf("opts = %v, want empty", gotOpts)
				}
			} else if gotOpts[tc.wantOptKey] != tc.wantOptVal {
				t.Fatalf("opts[%q] = %q, want %q (all=%v)", tc.wantOptKey, gotOpts[tc.wantOptKey], tc.wantOptVal, gotOpts)
			}
		})
	}

	// 3. OpenAI provider downgrade only strips high/medium suffixes, preserves non-thinking models.
	if got := downgradeComposerPredictionOpenAIModel("gpt-5.4:high"); got != "gpt-5.4" {
		t.Fatalf("openai downgrade(gpt-5.4:high) = %q, want gpt-5.4", got)
	}
	if got := downgradeComposerPredictionOpenAIModel("o3-mini-high"); got != "o3-mini" {
		t.Fatalf("openai downgrade(o3-mini-high) = %q, want o3-mini", got)
	}
	if got := downgradeComposerPredictionOpenAIModel("qwen-max"); got != "qwen-max" {
		t.Fatalf("openai downgrade(qwen-max) = %q, want qwen-max", got)
	}

	// 4. End-to-end Hub.RunBackgroundTask isolation:
	// BgTaskComposerPrediction downgrades; BgTaskMemoryDream & BgTaskSessionFlush keep full high tier;
	// user's backgroundModel config is NEVER mutated.
	for _, tc := range []struct {
		kind          string
		cfgModel      string
		wantPredModel string
		wantPredEff   string
	}{
		{kind: "pi", cfgModel: "anthropic/claude-sonnet-4-5:high", wantPredModel: "anthropic/claude-sonnet-4-5:off", wantPredEff: ""},
		{kind: "codex", cfgModel: "gpt-5.4:xhigh", wantPredModel: "gpt-5.4", wantPredEff: "low"},
		{kind: "claude", cfgModel: "claude-opus-4-6[1m]:max", wantPredModel: "claude-opus-4-6[1m]", wantPredEff: "low"},
		{kind: "opencode", cfgModel: "openai/gpt-5.4:high", wantPredModel: "openai/gpt-5.4", wantPredEff: "low"},
		{kind: "agy", cfgModel: "gemini-4-neon-high", wantPredModel: "gemini-4-neon-low", wantPredEff: "low"},
	} {
		t.Run("e2e_"+tc.kind, func(t *testing.T) {
			capRunner := &captureBgHarness{kind: tc.kind}
			reg := harness.NewRegistry()
			reg.Register(capRunner)
			tmp := t.TempDir()
			cfg := &config.HubConfig{
				ProjectRoot:    tmp,
				DefaultHarness: tc.kind,
				BackgroundModel: &config.BackgroundModelConfig{
					Provider: config.BackgroundModelProviderHarness,
					Harness:  tc.kind,
					Model:    tc.cfgModel,
				},
				Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: tmp, Harness: tc.kind}},
			}
			h := New(cfg, nil, nil, reg)
			defer h.Close()

			if _, err := h.RunBackgroundTask(context.Background(), BackgroundRunOptions{Kind: BgTaskComposerPrediction, BotID: "alpha", Prompt: "predict"}); err != nil {
				t.Fatalf("BgTaskComposerPrediction: %v", err)
			}
			if _, err := h.RunBackgroundTask(context.Background(), BackgroundRunOptions{Kind: BgTaskMemoryDream, BotID: "alpha", Prompt: "dream"}); err != nil {
				t.Fatalf("BgTaskMemoryDream: %v", err)
			}
			if _, err := h.RunBackgroundTask(context.Background(), BackgroundRunOptions{Kind: BgTaskSessionFlush, BotID: "alpha", Prompt: "flush"}); err != nil {
				t.Fatalf("BgTaskSessionFlush: %v", err)
			}

			if len(capRunner.calls) != 3 {
				t.Fatalf("expected 3 calls, got %d", len(capRunner.calls))
			}
			// Call 0: composer_prediction -> downgraded.
			if capRunner.calls[0].Model != tc.wantPredModel {
				t.Fatalf("composer_prediction model = %q, want %q", capRunner.calls[0].Model, tc.wantPredModel)
			}
			if capRunner.calls[0].ModelOptions[harness.ModelOptionIDEffort] != tc.wantPredEff {
				t.Fatalf("composer_prediction effort = %q, want %q", capRunner.calls[0].ModelOptions[harness.ModelOptionIDEffort], tc.wantPredEff)
			}
			// Call 1 & 2: dream & session_flush -> untouched original high-thinking model.
			for idx, name := range []string{"memory_dream", "session_flush"} {
				got := capRunner.calls[idx+1]
				if got.Model != tc.cfgModel || len(got.ModelOptions) != 0 {
					t.Fatalf("%s must keep original model %q with nil options, got (%q, %v)", name, tc.cfgModel, got.Model, got.ModelOptions)
				}
			}
			// Config must NEVER be mutated.
			if gotCfg := h.BackgroundModelConfig().Model; gotCfg != tc.cfgModel {
				t.Fatalf("user backgroundModel config mutated: got %q, want %q", gotCfg, tc.cfgModel)
			}
		})
	}
}
