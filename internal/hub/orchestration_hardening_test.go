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

type hardeningFakeHarness struct {
	kind            string
	supportsCompact bool
	mu              sync.Mutex
	calls           []harness.RunOptions
	runFn           func(ctx context.Context, opts harness.RunOptions, callIdx int) (*harness.TurnResult, error)
}

func (f *hardeningFakeHarness) Kind() string {
	if f.kind != "" {
		return f.kind
	}
	return "fake"
}
func (f *hardeningFakeHarness) Label() string           { return "Hardening Fake" }
func (f *hardeningFakeHarness) SupportsCompact() bool   { return f.supportsCompact }
func (f *hardeningFakeHarness) Close()                  {}
func (f *hardeningFakeHarness) Models(context.Context) ([]string, error) {
	return []string{"fake-model"}, nil
}
func (f *hardeningFakeHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	f.mu.Lock()
	idx := len(f.calls)
	f.calls = append(f.calls, opts)
	fn := f.runFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, opts, idx)
	}
	sid := opts.SessionID
	if sid == "" {
		sid = "rt-default"
	}
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: sid, Model: "fake-model", Text: "ok"}, nil
}
func (f *hardeningFakeHarness) snapshotCalls() []harness.RunOptions {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]harness.RunOptions, len(f.calls))
	copy(out, f.calls)
	return out
}

func newHardeningHub(t *testing.T, root, dbPath string, cfg *config.HubConfig, h harness.Harness) (*Hub, *state.Store) {
	t.Helper()
	store, err := state.NewStore(dbPath)
	if err != nil {
		t.Fatalf("state.NewStore: %v", err)
	}
	reg := harness.NewRegistry()
	reg.Register(h)
	hubInst := NewWithOptions(cfg, store, nil, reg, HubOptions{DisableAutoRecovery: true})
	return hubInst, store
}

func TestOrchestrationHardeningScopedTokenPersistence(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	cfgPath := filepath.Join(root, "config", "bots.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatalf("mkdir config: %v", err)
	}
	if err := os.WriteFile(cfgPath, []byte(`{"http":{"host":"127.0.0.1","port":3789,"apiToken":"master-1"},"bots":[]}`), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	dbPath := filepath.Join(root, "state", "sessions.json")
	wsAlpha := filepath.Join(root, "workspaces", "alpha")
	if err := os.MkdirAll(wsAlpha, 0o755); err != nil {
		t.Fatalf("mkdir ws: %v", err)
	}

	makeCfg := func() *config.HubConfig {
		return &config.HubConfig{
			ProjectRoot:    root,
			ConfigPath:     cfgPath,
			SharedDir:      filepath.Join(root, "workspaces", "_shared"),
			StateFile:      dbPath,
			DefaultHarness: "fake",
			HTTP:           config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: "master-1"},
			Bots: []config.BotConfig{
				{ID: "alpha", Name: "Alpha", Workspace: wsAlpha, Harness: "fake"},
			},
		}
	}

	// Hub 1: issue token and insert an orphan row in SQLite.
	h1, st1 := newHardeningHub(t, root, dbPath, makeCfg(), &hardeningFakeHarness{})
	tok1 := h1.GetOrIssueBotToken("alpha")
	if !strings.HasPrefix(tok1, ScopedTokenPrefix) {
		t.Fatalf("expected scoped token, got %q", tok1)
	}
	if err := st1.UpsertBotScopedToken(state.BotScopedTokenRecord{
		BotID:     "orphan-bot",
		Token:     ScopedTokenPrefix + "orphan0000",
		TokenHash: HashScopedTokenHex(ScopedTokenPrefix + "orphan0000"),
	}); err != nil {
		t.Fatalf("insert orphan token: %v", err)
	}
	h1.Close()
	_ = st1.Close()

	// Hub 2: restart on same DB — alpha token survives, orphan row is cleaned up.
	h2, st2 := newHardeningHub(t, root, dbPath, makeCfg(), &hardeningFakeHarness{})
	if got := h2.GetOrIssueBotToken("alpha"); got != tok1 {
		t.Fatalf("expected persisted token %q after restart, got %q", tok1, got)
	}
	if claims, ok := h2.LookupScopedToken(tok1); !ok || claims.BotID != "alpha" {
		t.Fatalf("expected LookupScopedToken(%q) to succeed after restart, ok=%v claims=%+v", tok1, ok, claims)
	}
	if _, orphanExists, err := st2.GetBotScopedToken("orphan-bot"); err != nil || orphanExists {
		t.Fatalf("expected orphan bot token to be pruned on startup, exists=%v err=%v", orphanExists, err)
	}

	// Rotate via SetAPIToken and verify new token persists across restart.
	h2.SetAPIToken("master-2")
	tok2 := h2.GetOrIssueBotToken("alpha")
	if tok2 == "" || tok2 == tok1 {
		t.Fatalf("expected rotated token distinct from %q, got %q", tok1, tok2)
	}
	h2.Close()
	_ = st2.Close()

	h3, st3 := newHardeningHub(t, root, dbPath, makeCfg(), &hardeningFakeHarness{})
	defer func() {
		h3.Close()
		_ = st3.Close()
	}()
	if got := h3.GetOrIssueBotToken("alpha"); got != tok2 {
		t.Fatalf("expected rotated token %q to survive restart, got %q", tok2, got)
	}
	if _, oldValid := h3.LookupScopedToken(tok1); oldValid {
		t.Fatalf("expected old token %q to be invalid after rotation + restart", tok1)
	}

	// Revoke via DeleteBot (or RevokeBotToken) removes row from SQLite.
	h3.RevokeBotToken("alpha")
	if _, exists, err := st3.GetBotScopedToken("alpha"); err != nil || exists {
		t.Fatalf("expected alpha token deleted from SQLite on RevokeBotToken, exists=%v err=%v", exists, err)
	}
}

func TestOrchestrationHardeningPersistedContextWatermarksSurviveRestart(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	dbPath := filepath.Join(root, "state", "sessions.json")
	wsAlpha := filepath.Join(root, "workspaces", "alpha")
	projDir := filepath.Join(root, "projects", "proj-a")
	projBDir := filepath.Join(root, "projects", "proj-b")
	if err := os.MkdirAll(wsAlpha, 0o755); err != nil {
		t.Fatalf("mkdir ws: %v", err)
	}
	initHubTestRepo(t, projDir, "AGENTS.md", "# Project Alpha\nFollow strict rules.\n")
	initHubTestRepo(t, projBDir, "AGENTS.md", "# Project Beta\nBeta rules.\n")

	makeCfg := func() *config.HubConfig {
		return &config.HubConfig{
			ProjectRoot:    root,
			SharedDir:      filepath.Join(root, "workspaces", "_shared"),
			StateFile:      dbPath,
			DefaultHarness: "fake",
			Node:           &config.NodeConfig{ID: "hub-main", Name: "Hub Main"},
			Bots: []config.BotConfig{
				{
					ID:              "alpha",
					Name:            "Alpha",
					Workspace:       wsAlpha,
					Harness:         "fake",
					ProjectTarget:   "proj-a",
					AllowedProjects: []string{"proj-a", "proj-b"},
				},
			},
		}
	}

	// Hub 1: Turn 1 injects focused project block and projects list, persists watermarks.
	fh1 := &hardeningFakeHarness{
		runFn: func(_ context.Context, opts harness.RunOptions, _ int) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt-water-1", Model: "fake-model", Text: "reply-1"}, nil
		},
	}
	h1, st1 := newHardeningHub(t, root, dbPath, makeCfg(), fh1)
	if _, err := h1.AddProject(context.Background(), ProjectCreateRequest{ID: "proj-a", Name: "Proj A", InitialMount: &ProjectInitialMount{NodeID: "local", Path: projDir}}); err != nil {
		t.Fatalf("AddProject proj-a: %v", err)
	}
	if _, err := h1.Send(context.Background(), "alpha", "first turn", SendOptions{}); err != nil {
		t.Fatalf("turn 1 failed: %v", err)
	}
	calls1 := fh1.snapshotCalls()
	if len(calls1) != 1 {
		t.Fatalf("expected 1 call on hub 1, got %d", len(calls1))
	}
	if !strings.Contains(calls1[0].Prompt, "Follow strict rules.") {
		t.Fatalf("expected focused project context on turn 1, prompt:\n%s", calls1[0].Prompt)
	}
	sess1, ok := st1.Get("alpha")
	if !ok {
		t.Fatalf("expected active session for alpha")
	}
	b1, ok, err := st1.GetHarnessBinding(state.HarnessBindingOwnerSession, sess1.ID, "fake")
	if err != nil || !ok {
		t.Fatalf("expected harness binding after turn 1, ok=%v err=%v", ok, err)
	}
	if b1.InjectedProjectTarget != "proj-a" || b1.InjectedProjectDigest == "" || b1.InjectedProjectsDigest == "" {
		t.Fatalf("expected persisted watermarks on binding, got target=%q digest=%q projectsDigest=%q", b1.InjectedProjectTarget, b1.InjectedProjectDigest, b1.InjectedProjectsDigest)
	}
	h1.Close()
	_ = st1.Close()

	// Hub 2 (restart): Turn 2 with identical project context must NOT duplicate focused project block or projects delta.
	fh2 := &hardeningFakeHarness{
		runFn: func(_ context.Context, opts harness.RunOptions, _ int) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt-water-1", Model: "fake-model", Text: "reply-2"}, nil
		},
	}
	h2, st2 := newHardeningHub(t, root, dbPath, makeCfg(), fh2)
	if _, err := h2.AddProject(context.Background(), ProjectCreateRequest{ID: "proj-a", Name: "Proj A", InitialMount: &ProjectInitialMount{NodeID: "local", Path: projDir}}); err != nil {
		t.Fatalf("AddProject proj-a on h2: %v", err)
	}
	if _, err := h2.Send(context.Background(), "alpha", "second turn", SendOptions{}); err != nil {
		t.Fatalf("turn 2 failed: %v", err)
	}
	calls2 := fh2.snapshotCalls()
	if len(calls2) != 1 {
		t.Fatalf("expected 1 call on hub 2, got %d", len(calls2))
	}
	if strings.Contains(calls2[0].Prompt, "Follow strict rules.") {
		t.Fatalf("focused project block should NOT be re-injected after Hub restart when digest is unchanged:\n%s", calls2[0].Prompt)
	}
	if strings.Contains(calls2[0].Prompt, "[Projects context updated") {
		t.Fatalf("projects list delta should NOT be injected after Hub restart when digest is unchanged:\n%s", calls2[0].Prompt)
	}
	h2.Close()
	_ = st2.Close()

	// Hub 3 (restart with an added project): Turn 3 SHOULD inject [Projects context updated].
	fh3 := &hardeningFakeHarness{
		runFn: func(_ context.Context, opts harness.RunOptions, _ int) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt-water-1", Model: "fake-model", Text: "reply-3"}, nil
		},
	}
	h3, st3 := newHardeningHub(t, root, dbPath, makeCfg(), fh3)
	defer func() {
		h3.Close()
		_ = st3.Close()
	}()
	if _, err := h3.AddProject(context.Background(), ProjectCreateRequest{ID: "proj-a", Name: "Proj A", InitialMount: &ProjectInitialMount{NodeID: "local", Path: projDir}}); err != nil {
		t.Fatalf("AddProject proj-a on h3: %v", err)
	}
	if _, err := h3.AddProject(context.Background(), ProjectCreateRequest{ID: "proj-b", Name: "Proj B", InitialMount: &ProjectInitialMount{NodeID: "local", Path: projBDir}}); err != nil {
		t.Fatalf("AddProject proj-b on h3: %v", err)
	}
	if _, err := h3.Send(context.Background(), "alpha", "third turn", SendOptions{}); err != nil {
		t.Fatalf("turn 3 failed: %v", err)
	}
	calls3 := fh3.snapshotCalls()
	if len(calls3) != 1 {
		t.Fatalf("expected 1 call on hub 3, got %d", len(calls3))
	}
	if !strings.Contains(calls3[0].Prompt, "[Projects context updated") {
		t.Fatalf("expected projects context delta when projects list changed across restart, prompt:\n%s", calls3[0].Prompt)
	}
}

func TestOrchestrationHardeningAutoCompactCooldownSurvivesRestart(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	dbPath := filepath.Join(root, "state", "sessions.json")
	wsAlpha := filepath.Join(root, "workspaces", "alpha")
	if err := os.MkdirAll(wsAlpha, 0o755); err != nil {
		t.Fatalf("mkdir ws: %v", err)
	}
	makeCfg := func() *config.HubConfig {
		return &config.HubConfig{
			ProjectRoot:    root,
			SharedDir:      filepath.Join(root, "workspaces", "_shared"),
			StateFile:      dbPath,
			DefaultHarness: "fake",
			SessionContext: &config.SessionContextConfig{
				ContextWindowTokens:     100000,
				AutoCompactThresholdPct: 70,
			},
			Bots: []config.BotConfig{
				{ID: "alpha", Name: "Alpha", Workspace: wsAlpha, Harness: "fake"},
			},
		}
	}

	compactDone := make(chan struct{}, 1)
	fh1 := &hardeningFakeHarness{
		supportsCompact: true,
		runFn: func(_ context.Context, opts harness.RunOptions, _ int) (*harness.TurnResult, error) {
			if strings.TrimSpace(opts.Prompt) == "/compact" {
				select {
				case compactDone <- struct{}{}:
				default:
				}
				return &harness.TurnResult{
					BotID:     opts.Bot.ID,
					SessionID: "rt-ac-1",
					Model:     "fake-model",
					Text:      "compacted",
					Usage:     harness.Usage{ContextUsedTokens: 30000, ContextWindowTokens: 100000},
				}, nil
			}
			return &harness.TurnResult{
				BotID:     opts.Bot.ID,
				SessionID: "rt-ac-1",
				Model:     "fake-model",
				Text:      "big reply",
				Usage:     harness.Usage{InputTokens: 80000, ContextUsedTokens: 80000, ContextWindowTokens: 100000},
			}, nil
		},
	}
	h1, st1 := newHardeningHub(t, root, dbPath, makeCfg(), fh1)
	if _, err := h1.Send(context.Background(), "alpha", "turn 1", SendOptions{}); err != nil {
		t.Fatalf("turn 1 failed: %v", err)
	}
	select {
	case <-compactDone:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for auto-compact on hub 1")
	}
	// Wait briefly for auto-compact finishAutoCompact to persist binding.
	deadline := time.Now().Add(3 * time.Second)
	sess1, _ := st1.Get("alpha")
	for time.Now().Before(deadline) {
		if b, ok, _ := st1.GetHarnessBinding(state.HarnessBindingOwnerSession, sess1.ID, "fake"); ok && b.LastCompactTurn > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	b1, ok, err := st1.GetHarnessBinding(state.HarnessBindingOwnerSession, sess1.ID, "fake")
	if err != nil || !ok || b1.LastCompactTurn <= 0 || b1.LastCompactAfterTokens != 30000 {
		t.Fatalf("expected persisted compact outcome on binding, ok=%v err=%v binding=%+v", ok, err, b1)
	}
	h1.Close()
	_ = st1.Close()

	// Hub 2 (restart): Turn 2 is only 1 turn after compact (< 3 turn cooldown), so it must NOT trigger /compact.
	compactOnHub2 := make(chan struct{}, 1)
	fh2 := &hardeningFakeHarness{
		supportsCompact: true,
		runFn: func(_ context.Context, opts harness.RunOptions, _ int) (*harness.TurnResult, error) {
			if strings.TrimSpace(opts.Prompt) == "/compact" {
				select {
				case compactOnHub2 <- struct{}{}:
				default:
				}
			}
			return &harness.TurnResult{
				BotID:     opts.Bot.ID,
				SessionID: "rt-ac-1",
				Model:     "fake-model",
				Text:      "turn 2 reply",
				Usage:     harness.Usage{InputTokens: 80000, ContextUsedTokens: 80000, ContextWindowTokens: 100000},
			}, nil
		},
	}
	h2, st2 := newHardeningHub(t, root, dbPath, makeCfg(), fh2)
	defer func() {
		h2.Close()
		_ = st2.Close()
	}()
	if _, err := h2.Send(context.Background(), "alpha", "turn 2", SendOptions{}); err != nil {
		t.Fatalf("turn 2 failed: %v", err)
	}
	select {
	case <-compactOnHub2:
		t.Fatal("auto-compact should NOT have been enqueued during persisted cooldown after Hub restart")
	case <-time.After(250 * time.Millisecond):
	}
}

func TestOrchestrationHardeningResumeUnavailableTriggersHandoffAndColdReason(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	dbPath := filepath.Join(root, "state", "sessions.json")
	wsAlpha := filepath.Join(root, "workspaces", "alpha")
	if err := os.MkdirAll(wsAlpha, 0o755); err != nil {
		t.Fatalf("mkdir ws: %v", err)
	}
	cfg := &config.HubConfig{
		ProjectRoot:    root,
		SharedDir:      filepath.Join(root, "workspaces", "_shared"),
		StateFile:      dbPath,
		DefaultHarness: "fake",
		Bots:           []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: wsAlpha, Harness: "fake"}},
	}

	fh := &hardeningFakeHarness{
		runFn: func(_ context.Context, opts harness.RunOptions, callIdx int) (*harness.TurnResult, error) {
			switch callIdx {
			case 0:
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt-stale", Model: "fake-model", Text: "first answer"}, nil
			case 1:
				if opts.SessionID != "rt-stale" {
					t.Errorf("expected call 1 to attempt resume of rt-stale, got %q", opts.SessionID)
				}
				return nil, harness.WrapSessionResumeUnavailable("fake", "rt-stale", "deleted_on_disk", errors.New("rollout missing"))
			default:
				if opts.SessionID != "" {
					t.Errorf("expected retry call to start fresh (empty SessionID), got %q", opts.SessionID)
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt-fresh", Model: "fake-model", Text: "recovered answer"}, nil
			}
		},
	}
	h, st := newHardeningHub(t, root, dbPath, cfg, fh)
	defer func() {
		h.Close()
		_ = st.Close()
	}()

	if _, err := h.Send(context.Background(), "alpha", "hello", SendOptions{}); err != nil {
		t.Fatalf("turn 1 failed: %v", err)
	}
	res2, err := h.Send(context.Background(), "alpha", "follow up", SendOptions{})
	if err != nil {
		t.Fatalf("turn 2 failed: %v", err)
	}
	if res2.Text != "recovered answer" {
		t.Fatalf("unexpected turn 2 text: %q", res2.Text)
	}
	calls := fh.snapshotCalls()
	if len(calls) != 3 {
		t.Fatalf("expected 3 harness calls (turn1, failed resume, handoff retry), got %d", len(calls))
	}
	if !strings.Contains(calls[2].Prompt, "first answer") {
		t.Fatalf("expected handoff retry prompt to seed prior conversation, got:\n%s", calls[2].Prompt)
	}

	sess, ok := st.Get("alpha")
	if !ok {
		t.Fatal("expected active session")
	}
	b, ok, err := st.GetHarnessBinding(state.HarnessBindingOwnerSession, sess.ID, "fake")
	if err != nil || !ok {
		t.Fatalf("GetHarnessBinding: ok=%v err=%v", ok, err)
	}
	if b.RuntimeSessionID != "rt-fresh" || b.LastColdReason != state.ColdReasonResumeFailedFallback {
		t.Fatalf("binding mismatch: runtime=%q coldReason=%q", b.RuntimeSessionID, b.LastColdReason)
	}
	msgs, err := st.ListMessages("alpha", 10)
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	foundColdMsg := false
	for _, m := range msgs {
		if m.Role == "assistant" && m.Text == "recovered answer" {
			foundColdMsg = true
			if m.ColdReason != state.ColdReasonResumeFailedFallback {
				t.Fatalf("expected assistant message ColdReason=%q, got %q", state.ColdReasonResumeFailedFallback, m.ColdReason)
			}
		}
	}
	if !foundColdMsg {
		t.Fatalf("did not find recovered assistant message in %+v", msgs)
	}
}

func TestOrchestrationHardeningFatalSessionErrorClassification(t *testing.T) {
	t.Parallel()
	nonFatal := []error{
		errors.New("HTTP 429: too many tokens per minute"),
		errors.New("rate limit exceeded: too many tokens in current window"),
		errors.New("TPM limit reached: too many tokens"),
		errors.New("quota exceeded: too many tokens"),
		errors.New("tool_use and tool_result logged normally"),
		errors.New("401 unauthorized: invalid api key"),
		errors.New("503 service unavailable"),
		context.Canceled,
		context.DeadlineExceeded,
	}
	for _, err := range nonFatal {
		if isFatalSessionError(err) {
			t.Errorf("expected isFatalSessionError(%q) == false, got true", err)
		}
	}

	fatal := []error{
		harness.WrapSessionResumeUnavailable("claude", "rt-1", "missing", errors.New("gone")),
		errors.New("context_length_exceeded: maximum context length reached"),
		errors.New("messages.4: tool_use ids were found without tool_result blocks"),
		errors.New("each tool_use block must be followed by a corresponding tool_result"),
		errors.New("unexpected tool_use_id in tool_result"),
	}
	for _, err := range fatal {
		if !isFatalSessionError(err) {
			t.Errorf("expected isFatalSessionError(%q) == true, got false", err)
		}
	}

	// Verify end-to-end: a 429/TPM error on a warm session does NOT archive the session.
	root := t.TempDir()
	dbPath := filepath.Join(root, "state", "sessions.json")
	wsAlpha := filepath.Join(root, "workspaces", "alpha")
	if err := os.MkdirAll(wsAlpha, 0o755); err != nil {
		t.Fatalf("mkdir ws: %v", err)
	}
	cfg := &config.HubConfig{
		ProjectRoot:    root,
		SharedDir:      filepath.Join(root, "workspaces", "_shared"),
		StateFile:      dbPath,
		DefaultHarness: "fake",
		Bots:           []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: wsAlpha, Harness: "fake"}},
	}
	fh := &hardeningFakeHarness{
		runFn: func(_ context.Context, opts harness.RunOptions, callIdx int) (*harness.TurnResult, error) {
			if callIdx == 0 {
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt-keep", Model: "fake-model", Text: "ok"}, nil
			}
			return nil, errors.New("HTTP 429: too many tokens per minute")
		},
	}
	h, st := newHardeningHub(t, root, dbPath, cfg, fh)
	h.setTurnRetryBackoff(func(int) time.Duration { return time.Millisecond })
	defer func() {
		h.Close()
		_ = st.Close()
	}()

	if _, err := h.Send(context.Background(), "alpha", "turn 1", SendOptions{}); err != nil {
		t.Fatalf("turn 1 failed: %v", err)
	}
	sessBefore, _ := st.Get("alpha")
	if _, err := h.Send(context.Background(), "alpha", "turn 2", SendOptions{}); err == nil {
		t.Fatal("expected turn 2 to fail with 429/TPM")
	}
	sessAfter, ok := st.Get("alpha")
	if !ok || sessAfter.ID != sessBefore.ID || sessAfter.Status != "active" {
		t.Fatalf("429/TPM error must NOT archive session: before=%+v after=%+v", sessBefore, sessAfter)
	}
}

func TestOrchestrationHardeningAtomicCommitTurnOutcome(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	dbPath := filepath.Join(root, "state", "sessions.json")
	wsAlpha := filepath.Join(root, "workspaces", "alpha")
	if err := os.MkdirAll(wsAlpha, 0o755); err != nil {
		t.Fatalf("mkdir ws: %v", err)
	}
	cfg := &config.HubConfig{
		ProjectRoot:    root,
		SharedDir:      filepath.Join(root, "workspaces", "_shared"),
		StateFile:      dbPath,
		DefaultHarness: "fake",
		Bots:           []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: wsAlpha, Harness: "fake"}},
	}
	fh := &hardeningFakeHarness{
		runFn: func(_ context.Context, opts harness.RunOptions, _ int) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt-atomic-1", Model: "fake-model", Text: "atomic ok"}, nil
		},
	}
	h, st := newHardeningHub(t, root, dbPath, cfg, fh)
	defer func() {
		h.Close()
		_ = st.Close()
	}()

	if _, err := h.Send(context.Background(), "alpha", "hello atomic", SendOptions{}); err != nil {
		t.Fatalf("turn failed: %v", err)
	}

	// 1. Zero orphaned inflight_runs.
	inflight, err := st.ListRunningInFlightRuns()
	if err != nil {
		t.Fatalf("ListRunningInFlightRuns: %v", err)
	}
	if len(inflight) != 0 {
		t.Fatalf("expected 0 inflight_runs after atomic commit, got %d: %+v", len(inflight), inflight)
	}

	// 2. turn_outbox row written.
	sess, ok := st.Get("alpha")
	if !ok {
		t.Fatal("expected active session")
	}
	var outboxKind string
	if err := st.DB().QueryRow(`SELECT kind FROM turn_outbox WHERE bot_id = ? AND session_id = ? ORDER BY seq DESC LIMIT 1`, "alpha", sess.ID).Scan(&outboxKind); err != nil {
		t.Fatalf("expected turn_outbox row: %v", err)
	}
	if outboxKind != "turn_committed" {
		t.Fatalf("expected outbox kind turn_committed, got %q", outboxKind)
	}

	// 3. messages.cold_reason populated.
	msgs, err := st.ListMessages("alpha", 10)
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	foundAssistant := false
	for _, m := range msgs {
		if m.Role == "assistant" && m.Text == "atomic ok" {
			foundAssistant = true
			if m.ColdReason != state.ColdReasonNewSession {
				t.Fatalf("expected assistant cold_reason=%q, got %q", state.ColdReasonNewSession, m.ColdReason)
			}
		}
	}
	if !foundAssistant {
		t.Fatalf("assistant message not found in %+v", msgs)
	}

	// 4. harness_bindings.host_id & last_cold_reason populated.
	b, ok, err := st.GetHarnessBinding(state.HarnessBindingOwnerSession, sess.ID, "fake")
	if err != nil || !ok {
		t.Fatalf("GetHarnessBinding: ok=%v err=%v", ok, err)
	}
	if b.HostID != h.HostID() || b.HostID == "" {
		t.Fatalf("expected binding host_id=%q, got %q", h.HostID(), b.HostID)
	}
	if b.LastColdReason != state.ColdReasonNewSession {
		t.Fatalf("expected binding last_cold_reason=%q, got %q", state.ColdReasonNewSession, b.LastColdReason)
	}
}
