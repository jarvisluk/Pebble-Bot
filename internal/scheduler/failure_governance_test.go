package scheduler

import (
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/project"
	"bot-hub/internal/protocol"
	"bot-hub/internal/push"
	"bot-hub/internal/state"
	"context"
	"errors"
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

type recordingPushSender struct {
	mu   sync.Mutex
	reqs []push.SendRequest
}

func (r *recordingPushSender) Mode() string { return "test" }
func (r *recordingPushSender) Send(_ context.Context, req push.SendRequest) error {
	r.mu.Lock()
	r.reqs = append(r.reqs, req)
	r.mu.Unlock()
	return nil
}
func (r *recordingPushSender) snapshot() []push.SendRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]push.SendRequest(nil), r.reqs...)
}

func attachTestPushManager(t *testing.T, h *hub.Hub, store *state.Store) (*push.Manager, *recordingPushSender) {
	t.Helper()
	tbMust(t, store.UpsertPushDevice(state.PushDevice{
		DeviceID:  "dev_test_iphone",
		Platform:  "ios",
		Env:       "development",
		BundleID:  "com.pebble.app",
		PushToken: "apns-test-token-001",
		Enabled:   true,
	}))
	sender := &recordingPushSender{}
	mgr := push.NewManagerWithSender(store, sender)
	h.SetPushManager(mgr)
	t.Cleanup(mgr.Close)
	return mgr, sender
}

func waitForCondition(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	if timeout < 10*time.Second {
		timeout = 10 * time.Second
	}
	if cond() {
		return
	}
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-deadline.C:
			if cond() {
				return
			}
			t.Fatalf("timed out after %s waiting for %s", timeout, desc)
		case <-ticker.C:
			if cond() {
				return
			}
		}
	}
}

type govTestHarness struct {
	kind       string
	mu         sync.Mutex
	routineFn  func(opts harness.RunOptions) (*harness.TurnResult, error)
	triageFn   func(opts harness.RunOptions) (*harness.TurnResult, error)
	mainFn     func(opts harness.RunOptions) (*harness.TurnResult, error)
	calls      []harness.RunOptions
	triageDone chan struct{}
}

func (g *govTestHarness) Kind() string                             { return g.kind }
func (g *govTestHarness) Label() string                            { return g.kind }
func (g *govTestHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (g *govTestHarness) Close()                                   {}
func (g *govTestHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	g.mu.Lock()
	g.calls = append(g.calls, opts)
	rFn, tFn, mFn, tDone := g.routineFn, g.triageFn, g.mainFn, g.triageDone
	g.mu.Unlock()

	if strings.Contains(opts.Prompt, "[Routine Failure ") {
		defer func() {
			if tDone != nil {
				select {
				case <-tDone:
				default:
					close(tDone)
				}
			}
		}()
		if tFn != nil {
			return tFn(opts)
		}
		return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "triage_1", Text: "Root cause: upstream service certificate expired."}, nil
	}
	if opts.Ephemeral {
		if rFn != nil {
			return rFn(opts)
		}
		return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_1", Text: "ok"}, nil
	}
	if mFn != nil {
		return mFn(opts)
	}
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "main_1", Text: "Your scheduled check needs attention because the service stopped responding."}, nil
}

func (g *govTestHarness) snapshotCalls() []harness.RunOptions {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]harness.RunOptions(nil), g.calls...)
}

func newGovTestHub(t *testing.T, gh harness.Harness, bots []config.BotConfig, mutate func(*config.HubConfig)) (*hub.Hub, *state.Store) {
	t.Helper()
	tmp := t.TempDir()
	for i := range bots {
		if bots[i].Workspace == "" {
			bots[i].Workspace = filepath.Join(tmp, "workspaces", bots[i].ID)
		}
		tbMust(t, os.MkdirAll(bots[i].Workspace, 0o755))
	}
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	t.Cleanup(func() { _ = store.Close() })
	reg := harness.NewRegistry()
	reg.Register(gh)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots:        bots,
	}
	if mutate != nil {
		mutate(cfg)
	}
	h := hub.New(cfg, store, nil, reg)
	t.Cleanup(h.Close)
	return h, store
}

func TestRoutineGovernanceTier1SingleTransientFailureCompletelySilent(t *testing.T) {
	t.Parallel()
	gh := &govTestHarness{
		kind: "gov",
		routineFn: func(opts harness.RunOptions) (*harness.TurnResult, error) {
			return nil, errors.New("upstream check timed out after 30s")
		},
	}
	h, store := newGovTestHub(t, gh, []config.BotConfig{{ID: "ops", Name: "Ops", Harness: "gov"}}, nil)
	_, sender := attachTestPushManager(t, h, store)
	s := New(h)
	now := time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC)
	s.nowFn = func() time.Time { return now }

	sched, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:           "health-patrol",
		Name:         "Health Patrol",
		EveryMinutes: 15,
		Prompt:       "Check health.",
		MainDelivery: config.RoutineDeliveryNotify,
		OnError:      config.RoutineOnErrorAutoHeal,
	})
	tbMust(t, err)

	run, runErr := s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", now, "interval")
	tbFailIf(t, runErr == nil || run == nil || run.Status != "error", "expected error run, got run=%+v err=%v", run, runErr)
	s.Wait()

	// Recorded in history & failure state.
	st, ok := store.GetRoutineFailureState("ops", "health-patrol")
	tbFailIf(t, !ok || st.ConsecutiveFailures != 1, "expected consecutive=1, got ok=%v st=%+v", ok, st)

	// Completely silent: 0 chat messages, 0 triage/main calls, 0 phone pushes.
	msgs, _ := store.ListMessages("ops", 50)
	tbFailIf(t, len(msgs) != 0, "expected 0 chat messages on single transient failure, got %+v", msgs)
	calls := gh.snapshotCalls()
	for _, c := range calls {
		tbFailIf(t, !c.Ephemeral, "expected 0 main bot wakes on single transient failure, got %+v", c)
		tbFailIf(t, strings.Contains(c.Prompt, "[Routine Failure "), "expected 0 triage calls on single transient failure")
	}
	tbFailIf(t, len(sender.snapshot()) != 0, "expected 0 phone pushes on single transient failure, got %+v", sender.snapshot())
}

func TestRoutineGovernanceAutoHealResolvesSilently(t *testing.T) {
	t.Parallel()
	triageDone := make(chan struct{})
	gh := &govTestHarness{
		kind:       "gov",
		triageDone: triageDone,
		routineFn: func(opts harness.RunOptions) (*harness.TurnResult, error) {
			return nil, errors.New("local worker health check timed out")
		},
		triageFn: func(opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{
				BotID:     opts.Bot.ID,
				SessionID: "heal_1",
				Text:      "Cleared stale lock file and verified service responds.\n" + autoHealResolvedMarker,
			}, nil
		},
	}
	h, store := newGovTestHub(t, gh, []config.BotConfig{{ID: "ops", Name: "Ops", Harness: "gov"}}, nil)
	_, sender := attachTestPushManager(t, h, store)
	s := New(h)
	now := time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC)
	var clockMu sync.Mutex
	s.nowFn = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) time.Time {
		clockMu.Lock()
		now = now.Add(d)
		cur := now
		clockMu.Unlock()
		return cur
	}

	sched, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:           "worker-watch",
		Name:         "Worker Watch",
		EveryMinutes: 10,
		Prompt:       "Check local worker.",
		MainDelivery: config.RoutineDeliveryNotify,
		OnError:      config.RoutineOnErrorAutoHeal,
	})
	tbMust(t, err)

	// Failures 1 & 2 stay silent.
	for i := 0; i < 2; i++ {
		_, _ = s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", advance(10*time.Minute), "interval")
	}
	// Failure 3 triggers silent AUTO_HEAL which resolves cleanly.
	_, _ = s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", advance(10*time.Minute), "interval")
	select {
	case <-triageDone:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for auto-heal worker to complete")
	}
	s.Wait()

	// Error acked, failure state cleared, ZERO chat messages, ZERO main wakes, ZERO pushes.
	if sts, stErr := h.Status("ops"); stErr != nil || len(sts) != 1 || sts[0].RoutineErrorCount != 0 {
		t.Fatalf("expected RoutineErrorCount=0 after silent auto-heal, got %+v err=%v", sts, stErr)
	}
	if _, exists := store.GetRoutineFailureState("ops", "worker-watch"); exists {
		t.Fatal("expected failure state cleared after silent auto-heal")
	}
	msgs, _ := store.ListMessages("ops", 50)
	tbFailIf(t, len(msgs) != 0, "expected 0 chat messages after silent auto-heal, got %+v", msgs)
	tbFailIf(t, len(sender.snapshot()) != 0, "expected 0 phone pushes after silent auto-heal, got %+v", sender.snapshot())
}

func TestRoutineGovernanceAutoHealUnresolvedWakesMainBotAndFolds(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{config.RoutineOnErrorAutoHeal, config.RoutineOnErrorTriage} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			triageDone := make(chan struct{})
			gh := &govTestHarness{
				kind:       "gov",
				triageDone: triageDone,
				routineFn: func(opts harness.RunOptions) (*harness.TurnResult, error) {
					return nil, errors.New("upstream sync check timed out on tsk_999_secret")
				},
				triageFn: func(opts harness.RunOptions) (*harness.TurnResult, error) {
					return &harness.TurnResult{
						BotID:     opts.Bot.ID,
						SessionID: "triage_1",
						Text:      "Checked logs: billing quota exhausted on external provider; manual renewal required.",
					}, nil
				},
				mainFn: func(opts harness.RunOptions) (*harness.TurnResult, error) {
					return &harness.TurnResult{
						BotID:     opts.Bot.ID,
						SessionID: "main_1",
						Text:      "Daily sync failed 3 times because the external provider needs manual renewal.",
					}, nil
				},
			}
			h, store := newGovTestHub(t, gh, []config.BotConfig{{ID: "ops", Name: "Ops", Harness: "gov"}}, nil)
			_, sender := attachTestPushManager(t, h, store)
			s := New(h)
			now := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
			var clockMu sync.Mutex
			s.nowFn = func() time.Time {
				clockMu.Lock()
				defer clockMu.Unlock()
				return now
			}
			advance := func(d time.Duration) time.Time {
				clockMu.Lock()
				now = now.Add(d)
				cur := now
				clockMu.Unlock()
				return cur
			}

			sched, err := h.CreateRoutine("ops", config.ScheduleConfig{
				ID:           "sync-check",
				Name:         "Sync Check",
				EveryMinutes: 10,
				Prompt:       "Run sync check.",
				MainDelivery: config.RoutineDeliveryReceipt,
				OnError:      mode,
			})
			tbMust(t, err)

			// Failures #1..#3.
			for i := 0; i < 3; i++ {
				_, _ = s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", advance(10*time.Minute), "interval")
			}
			select {
			case <-triageDone:
			case <-time.After(10 * time.Second):
				t.Fatal("timed out waiting for triage worker")
			}
			s.Wait()

			// Wait for main Bot's single human-readable assistant summary and phone push.
			waitForCondition(t, 3*time.Second, "main bot summary and phone push", func() bool {
				reqs := sender.snapshot()
				return len(reqs) >= 1
			})

			// Failures #4..#5 within 6h cooldown must fold cleanly (no duplicate wakes or pushes).
			for i := 0; i < 2; i++ {
				_, _ = s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", advance(10*time.Minute), "interval")
			}
			s.Wait()

			// Inspect main Bot wake calls (non-ephemeral) AND verify user-visible chat has ONLY 1 assistant summary (0 raw error bars, 0 leaked internal prompts).
			var mainWakePrompts []string
			for _, c := range gh.snapshotCalls() {
				if !c.Ephemeral && strings.Contains(c.Prompt, "[Background Failure Alert: Sync Check]") {
					mainWakePrompts = append(mainWakePrompts, c.Prompt)
				}
			}
			tbGotEq(t, len(mainWakePrompts), 1, "expected exactly 1 folded main bot wake, got %d")
			tbFailIf(t, !strings.Contains(mainWakePrompts[0], "manual renewal required"), "expected triage findings in wake prompt:\n%s", mainWakePrompts[0])
			tbFailIf(t, strings.Contains(mainWakePrompts[0], "tsk_999_secret"), "wake prompt must strip internal task IDs:\n%s", mainWakePrompts[0])

			msgs, _ := store.ListMessages("ops", 50)
			var assistantReplies, rawErrBars int
			for _, m := range msgs {
				tbFailIf(t, m.Role == "user" && strings.Contains(m.Text, "[Background Failure Alert:"), "wake prompt must never leak as user bubble: %+v", m)
				if m.Role == "assistant" {
					assistantReplies++
				}
				if m.Role == "system" && m.From == "error" {
					rawErrBars++
				}
			}
			tbGotEq(t, assistantReplies, 1, "expected exactly 1 plain-language assistant reply, got %d")
			tbGotEq(t, rawErrBars, 0, "expected 0 raw system error bars in chat, got %d")

			reqs := sender.snapshot()
			tbGotEq(t, len(reqs), 1, "expected exactly 1 phone push from main bot summary, got %d")
			if pl, ok := reqs[0].Payload.(push.APNSPayload); !ok || pl.Kind != "bot_message" || pl.BotID != "ops" {
				t.Fatalf("expected bot_message push to ops, got %+v", reqs[0].Payload)
			}
		})
	}
}

func TestWebhookPermanent4xxAndOneShotFailureTruthfulStatus(t *testing.T) {
	t.Parallel()
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	gh := &govTestHarness{
		kind: "gov",
		routineFn: func(opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_wh", Text: "report payload"}, nil
		},
	}
	h, store := newGovTestHub(t, gh, []config.BotConfig{{ID: "ops", Name: "Ops", Harness: "gov"}}, nil)
	_, sender := attachTestPushManager(t, h, store)
	s := New(h)
	s.webhookBackoffs = []time.Duration{time.Millisecond}
	now := time.Date(2027, 1, 2, 11, 0, 0, 0, time.UTC)
	s.nowFn = func() time.Time { return now }

	onceSched, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:           "once-webhook",
		Name:         "Once Webhook",
		RunAt:        "2027-01-02T11:00:00Z",
		Timezone:     "UTC",
		Prompt:       "Send webhook.",
		MainDelivery: config.RoutineDeliveryNone,
		WebhookURL:   srv.URL,
	})
	tbMust(t, err)

	run, runErr := s.executeWithSlotKind(context.Background(), "ops", onceSched, "schedule", "", now, "once")
	tbFailIf(t, runErr == nil || run == nil || run.Status != "error", "expected truthful error status on 401 webhook failure, got run=%+v err=%v", run, runErr)
	tbFailIf(t, run.SlotKey != "", "failed one-shot webhook must not poison slotKey, got %q", run.SlotKey)
	tbGotEq(t, attempts.Load(), 1, "expected fail-fast 1 attempt on HTTP 401, got %d")

	// One-shot routine must remain enabled when webhook delivery failed.
	list, _ := h.ListRoutines("ops")
	tbFailIf(t, len(list) != 1 || !list[0].IsEnabled(), "failed one-shot webhook routine must stay enabled, got %+v", list)

	// DB record must truthfully store status="error".
	latest, ok := store.LatestRoutineRun("ops", "once-webhook")
	tbFailIf(t, !ok || latest.Status != "error" || !strings.Contains(latest.Error, "webhook delivery failed:"), "expected persisted status=error, got ok=%v latest=%+v", ok, latest)

	// Permanent 401 auth error immediately wakes main Bot once -> 1 push to real bot ops.
	waitForCondition(t, 3*time.Second, "main bot wake push for 401 webhook", func() bool {
		return len(sender.snapshot()) >= 1
	})
	reqs := sender.snapshot()
	tbGotEq(t, len(reqs), 1, "expected 1 push for permanent 401 webhook, got %d")
	if pl, ok := reqs[0].Payload.(push.APNSPayload); !ok || pl.Kind != "bot_message" || pl.BotID != "ops" {
		t.Fatalf("expected bot_message push to ops, got %+v", reqs[0].Payload)
	}
}

func TestDreamProjectErrorNotMaskedAndNoSystemGhostPush(t *testing.T) {
	t.Parallel()
	var dreamCalls atomic.Int32
	gh := &govTestHarness{
		kind: "gov",
		routineFn: func(opts harness.RunOptions) (*harness.TurnResult, error) {
			n := dreamCalls.Add(1)
			// Project-level dream fails while bot-level dream succeeds!
			if strings.Contains(opts.Prompt, "Target project: alpha") {
				if n >= 6 {
					return nil, errors.New("HTTP 401 Unauthorized: token expired")
				}
				return nil, errors.New("project memory model timeout")
			}
			return &harness.TurnResult{
				BotID:     opts.Bot.ID,
				SessionID: "dream_ok",
				Text:      `{"summary":"Bot dream succeeded cleanly","operations":[]}`,
			}, nil
		},
	}
	memEnabled, dreamEnabled := true, true
	h, store := newGovTestHub(t, gh, []config.BotConfig{
		{ID: "secret", Name: "Secret", Harness: "gov", PrivateSessions: true},
		{ID: "coordinator", Name: "Coordinator", Harness: "gov", AllowedProjects: []string{"alpha"}},
	}, func(cfg *config.HubConfig) {
		cfg.Memory = &config.MemoryConfig{
			Enabled: &memEnabled,
			Dream:   &config.MemoryDreamConfig{Enabled: &dreamEnabled, DailyAt: "03:30", MinNewMessages: 1},
		}
		cfg.Projects = []project.ProjectConfig{{ID: "alpha", Name: "Alpha"}}
	})
	_, sender := attachTestPushManager(t, h, store)
	s := New(h)
	now := time.Date(2027, 1, 2, 3, 30, 0, 0, time.UTC)
	var clockMu sync.Mutex
	s.nowFn = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}

	// Seed new messages for coordinator so both bot dream and project dream run.
	for i := 0; i < 3; i++ {
		_, err := store.AppendMessage(state.ChatMessage{BotID: "coordinator", Role: "user", From: "web", Text: "project alpha decision note"})
		tbMust(t, err)
	}

	// Day 1: Bot-level dream succeeds, Project-level dream fails -> MUST be recorded as status="error", NOT masked as "ok"!
	ran, err := s.executeMemoryDream(context.Background(), now)
	tbFailIf(t, !ran || err == nil, "expected project dream error to surface (not masked by bot success), got ran=%v err=%v", ran, err)
	tbFailIf(t, !strings.Contains(err.Error(), "project:alpha"), "expected project:alpha in dream error, got %q", err.Error())

	latest, ok := store.LatestRoutineRun("_system", "memory_dream")
	tbFailIf(t, !ok || latest.Status != "error" || !strings.Contains(latest.Error, "project:alpha"), "expected _system/memory_dream error recorded truthfully, got ok=%v latest=%+v", ok, latest)

	// Day 1 transient failure: ZERO pushes (especially ZERO _system ghost pushes) and ZERO wakes!
	for _, req := range sender.snapshot() {
		t.Fatalf("expected 0 pushes on 1st transient dream failure (no _system ghost push!), got %+v", req.Payload)
	}

	// Day 2 & Day 3: persistent project dream failure (3 consecutive days) wakes REAL public bot "coordinator" (NEVER _system, NEVER private "secret").
	for day := 1; day <= 2; day++ {
		clockMu.Lock()
		now = now.Add(24 * time.Hour)
		cur := now
		clockMu.Unlock()
		_, err = s.executeMemoryDream(context.Background(), cur)
		tbFailIf(t, err == nil, "day %d: expected project dream error", day+1)
	}

	waitForCondition(t, 3*time.Second, "coordinator wake push for persistent dream failure", func() bool {
		return len(sender.snapshot()) >= 1
	})

	reqs := sender.snapshot()
	// Day 2 already crosses routineEscalateDuration (2h) and Day 3 crosses routineEscalateCountFirst (3)
	// and routineEscalateRepeatGap (4h), so 1 or 2 wakes may have been delivered by this point.
	tbFailIf(t, len(reqs) < 1 || len(reqs) > 2, "expected 1-2 pushes by 3rd consecutive dream failure, got %d", len(reqs))
	for _, req := range reqs {
		pl, ok := req.Payload.(push.APNSPayload)
		tbFailIf(t, !ok, "unexpected push payload type: %T", req.Payload)
		tbFailIf(t, pl.BotID == "_system" || strings.Contains(pl.DeepLink, "_system"), "must NEVER send _system ghost push, got %+v", pl)
		tbFailIf(t, pl.BotID != "coordinator" || pl.DeepLink != "pebble://bot/coordinator", "expected real coordinator deep link, got %+v", pl)
	}
	beforeNotice := len(reqs)

	// Verify private bot received nothing.
	privMsgs, _ := store.ListMessages("secret", 20)
	tbFailIf(t, len(privMsgs) != 0, "private bot must not receive system dream alerts, got %+v", privMsgs)

	// Also verify Morning Notice failure never emits a _system ghost push.
	s.notifySystemJobFailure(memoryDreamNoticeRoutineID, "Dream Morning Notice", state.RoutineRun{
		BotID:       memoryDreamBotID,
		RoutineID:   memoryDreamNoticeRoutineID,
		RoutineName: "Dream Morning Notice",
		Status:      "error",
		Error:       "HTTP 401 Unauthorized: storage access denied",
	}, RoutineFailureCodeDreamNoticeError, "HTTP 401 Unauthorized: storage access denied")
	waitForCondition(t, 3*time.Second, "coordinator wake push for hard dream notice failure", func() bool {
		return len(sender.snapshot()) >= beforeNotice+1
	})
	for _, req := range sender.snapshot() {
		if apl, ok := req.Payload.(push.APNSPayload); ok {
			tbFailIf(t, apl.BotID == "_system" || strings.Contains(apl.DeepLink, "_system"), "ghost _system push leaked: %+v", apl)
		}
	}
}

func TestMultiHostElectionVetoObservableStatusAndFoldedGovernance(t *testing.T) {
	t.Parallel()
	meshEnabled := true
	gh := &govTestHarness{kind: "gov"}
	hubB, _ := newGovTestHub(t, &govTestHarness{kind: "gov"}, []config.BotConfig{{ID: "coordinator", Name: "Coordinator", Harness: "gov"}}, func(cfg *config.HubConfig) {
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
		cfg.Node = &config.NodeConfig{ID: "predator-new", Name: "Predator", PriorityTier: config.PeerPriorityStandard, PriorityWeight: 100}
	})
	mnB := hubB.MeshNode()
	tbFailNowIf(t, mnB == nil, "expected hubB mesh node")

	hubA, storeA := newGovTestHub(t, gh, []config.BotConfig{{ID: "coordinator", Name: "Coordinator", Harness: "gov"}}, func(cfg *config.HubConfig) {
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
		cfg.Node = &config.NodeConfig{ID: "macbook-old", Name: "MacBook", PriorityTier: config.PeerPriorityPrimary, PriorityWeight: 1000}
	})
	_, sender := attachTestPushManager(t, hubA, storeA)
	hubA.RegisterDeviceMeshPeer("predator-new", mnB.PeerID(), mnB.LocalAddr().String())
	hubA.SetDeviceMeshCapability("predator-new", execplane.PeerCapability{
		PeerID:          "predator-new",
		Name:            "Predator",
		Online:          true,
		PriorityTier:    execplane.PriorityStandard,
		PriorityWeight:  100,
		ProtocolVersion: protocol.CurrentProtocol + 1,
	})

	sched1, err := hubA.CreateRoutine("coordinator", config.ScheduleConfig{
		ID: "job-1", Name: "Job 1", EveryMinutes: 10, Prompt: "check 1", FailoverPolicy: config.RoutineFailoverAuto,
	})
	tbMust(t, err)
	sched2, err := hubA.CreateRoutine("coordinator", config.ScheduleConfig{
		ID: "job-2", Name: "Job 2", EveryMinutes: 10, Prompt: "check 2", FailoverPolicy: config.RoutineFailoverAuto,
	})
	tbMust(t, err)

	s := New(hubA)
	now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	s.nowFn = func() time.Time { return now }

	// Both routines blocked by mesh upgrade_required anomaly -> fail closed (nil, nil), set ElectionVetoReason, record observable status, wake coordinator ONCE.
	run1, err1 := s.executeWithSlotKind(context.Background(), "coordinator", sched1, "schedule", "", now, "interval")
	tbFailIf(t, run1 != nil || err1 != nil, "expected vetoed execution to stay fail-closed, got run=%+v err=%v", run1, err1)
	run2, err2 := s.executeWithSlotKind(context.Background(), "coordinator", sched2, "schedule", "", now, "interval")
	tbFailIf(t, run2 != nil || err2 != nil, "expected vetoed execution to stay fail-closed, got run=%+v err=%v", run2, err2)
	// Repeat tick for job-1 must not duplicate error rows or wakes.
	_, _ = s.executeWithSlotKind(context.Background(), "coordinator", sched1, "schedule", "", now.Add(10*time.Minute), "interval")

	tbFailIf(t, !strings.Contains(s.ElectionVetoReason(), "upgrade_required"), "expected scheduler ElectionVetoReason set, got %q", s.ElectionVetoReason())
	tbFailIf(t, !strings.Contains(hubA.ElectionVetoReason(), "upgrade_required"), "expected hub ElectionVetoReason mirrored, got %q", hubA.ElectionVetoReason())

	// Observable routine_runs recorded for both blocked routines, deduplicated, with empty SlotKey.
	runs1, _ := storeA.ListRoutineRuns("coordinator", "job-1", 10)
	runs2, _ := storeA.ListRoutineRuns("coordinator", "job-2", 10)
	tbFailIf(t, len(runs1) != 1 || runs1[0].Status != "error" || runs1[0].SlotKey != "" || !strings.Contains(runs1[0].Error, "upgrade_required"), "unexpected job-1 veto run: %+v", runs1)
	tbFailIf(t, len(runs2) != 1 || runs2[0].Status != "error" || runs2[0].SlotKey != "" || !strings.Contains(runs2[0].Error, "upgrade_required"), "unexpected job-2 veto run: %+v", runs2)

	// Wait for single folded wake & phone push to coordinator.
	waitForCondition(t, 3*time.Second, "folded election veto push", func() bool {
		return len(sender.snapshot()) >= 1
	})
	reqs := sender.snapshot()
	tbGotEq(t, len(reqs), 1, "expected 1 folded phone push across 2 vetoed routines + repeat ticks, got %d")

	electionWakes := 0
	for _, c := range gh.snapshotCalls() {
		if !c.Ephemeral && strings.Contains(c.Prompt, "[Multi-Host Schedule Election Alert:") {
			electionWakes++
		}
	}
	tbGotEq(t, electionWakes, 1, "expected 1 folded election veto wake, got %d")

	// Once peer protocol version aligns, veto auto-clears and scheduled execution succeeds!
	hubA.SetDeviceMeshCapability("predator-new", execplane.PeerCapability{
		PeerID:          "predator-new",
		Name:            "Predator",
		Online:          true,
		PriorityTier:    execplane.PriorityStandard,
		PriorityWeight:  100,
		ProtocolVersion: protocol.CurrentProtocol,
	})
	recRun, recErr := s.executeWithSlotKind(context.Background(), "coordinator", sched1, "schedule", "", now.Add(20*time.Minute), "interval")
	tbFailIf(t, recErr != nil || recRun == nil || recRun.Status != "ok", "expected recovery execution to succeed, got run=%+v err=%v", recRun, recErr)
	tbFailIf(t, s.ElectionVetoReason() != "" || hubA.ElectionVetoReason() != "", "expected election veto cleared after recovery, got sched=%q hub=%q", s.ElectionVetoReason(), hubA.ElectionVetoReason())
}

func TestStandbyIsolatedIslandEscalatesAfterPersistenceAndRecovers(t *testing.T) {
	t.Parallel()
	meshEnabled := true
	gh := &govTestHarness{kind: "gov"}
	h, store := newGovTestHub(t, gh, []config.BotConfig{{ID: "coordinator", Name: "Coordinator", Harness: "gov"}}, func(cfg *config.HubConfig) {
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
		cfg.Node = &config.NodeConfig{ID: "standby-mini", Name: "Mac mini", PriorityTier: config.PeerPriorityPrimary, PriorityWeight: 999}
	})
	h.SetLocalBatteryHook(func() bool { return false })
	_, err := h.SetMeshDeviceSchedule([]string{"predator-a0c1", h.HostID()}, nil)
	tbMust(t, err)
	_, sender := attachTestPushManager(t, h, store)

	sched, err := h.CreateRoutine("coordinator", config.ScheduleConfig{
		ID: "standby-patrol", Name: "Standby Patrol", EveryMinutes: 15, Prompt: "check", FailoverPolicy: config.RoutineFailoverAuto,
	})
	tbMust(t, err)

	s := New(h)
	now := time.Date(2027, 1, 2, 13, 0, 0, 0, time.UTC)
	s.nowFn = func() time.Time { return now }
	s.standbyWaitFn = func(context.Context, time.Duration) bool { return true }
	var isolated atomic.Bool
	isolated.Store(true)
	s.SetStandbyIslandCheck(func(context.Context) (bool, string) {
		if isolated.Load() {
			return true, "mesh relay unreachable"
		}
		return false, ""
	})

	// Ticks 1 & 2: fail closed, record observable error run, but stay quiet (no wake spam for brief network blip).
	for i := 0; i < 2; i++ {
		run, rErr := s.executeWithSlotKind(context.Background(), "coordinator", sched, "schedule", "", now.Add(time.Duration(i*15)*time.Minute), "interval")
		tbFailIf(t, run != nil || rErr != nil, "tick %d: expected isolated standby blocked, got run=%+v err=%v", i+1, run, rErr)
	}
	tbFailIf(t, !strings.Contains(s.ElectionVetoReason(), "isolated_island"), "expected isolated_island veto, got %q", s.ElectionVetoReason())
	tbFailIf(t, len(sender.snapshot()) != 0, "expected 0 pushes on transient ticks 1-2 of isolated island, got %+v", sender.snapshot())

	// Tick 3: persistent isolated island -> escalates once to coordinator!
	_, _ = s.executeWithSlotKind(context.Background(), "coordinator", sched, "schedule", "", now.Add(30*time.Minute), "interval")
	waitForCondition(t, 3*time.Second, "isolated island escalation push", func() bool {
		return len(sender.snapshot()) >= 1
	})
	tbGotEq(t, len(sender.snapshot()), 1, "expected 1 push on 3rd consecutive isolated_island block, got %d")

	// Relay recovers -> veto clears automatically and scheduled execution succeeds!
	isolated.Store(false)
	okRun, okErr := s.executeWithSlotKind(context.Background(), "coordinator", sched, "schedule", "", now.Add(45*time.Minute), "interval")
	tbFailIf(t, okErr != nil || okRun == nil || okRun.Status != "ok", "expected recovery execution to succeed, got run=%+v err=%v", okRun, okErr)
	tbFailIf(t, s.ElectionVetoReason() != "" || h.ElectionVetoReason() != "", "expected isolated_island veto cleared on recovery, got sched=%q hub=%q", s.ElectionVetoReason(), h.ElectionVetoReason())
}
