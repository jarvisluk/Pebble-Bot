package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"crypto/ed25519"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func newInteractionBenchHub(b testing.TB, withEventLog bool, seedHistory int) (*Hub, string) {
	b.Helper()
	origDetect, origAuth := detectHarnessFunc, detectHarnessAuthFunc
	detectHarnessFunc = func(kind string) (bool, string) { return true, "/usr/bin/" + kind }
	detectHarnessAuthFunc = func(ctx context.Context, kind string) (string, string) { return "ready", "" }
	b.Cleanup(func() {
		detectHarnessFunc, detectHarnessAuthFunc = origDetect, origAuth
	})

	tmp := b.TempDir()
	ws := filepath.Join(tmp, "workspaces", "ops")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		b.Fatalf("mkdir ws: %v", err)
	}
	st, err := state.NewStore(filepath.Join(tmp, "state", "sessions.json"))
	if err != nil {
		b.Fatalf("state.NewStore: %v", err)
	}
	b.Cleanup(func() { _ = st.Close() })

	fh := &cardTestFakeHarness{kind: "agy", models: []string{"fake-pro", "fake-flash", "fake-mini"}}
	reg := harness.NewRegistry()
	reg.Register(fh)

	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:      filepath.Join(tmp, "state", "sessions.json"),
		ConfigPath:     filepath.Join(tmp, "config.json"),
		DefaultHarness: "agy",
		DefaultModel:   "fake-pro",
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops", Workspace: ws, Harness: "agy", Model: "fake-pro"},
		},
	}
	if _, err := config.SaveLocal(cfg); err != nil {
		b.Fatalf("SaveLocal: %v", err)
	}

	h := New(cfg, st, nil, reg)
	if withEventLog {
		_, priv, err := ed25519.GenerateKey(nil)
		if err != nil {
			b.Fatalf("ed25519.GenerateKey: %v", err)
		}
		if _, err := h.OpenEventLog(filepath.Join(tmp, "state", "eventlog.db"), priv); err != nil {
			b.Fatalf("OpenEventLog: %v", err)
		}
	}
	b.Cleanup(h.Close)

	if seedHistory > 0 {
		sess, err := st.EnsureActiveSession("ops", "agy", "fake-pro")
		if err != nil {
			b.Fatalf("EnsureActiveSession: %v", err)
		}
		for i := 0; i < seedHistory; i++ {
			_, err := st.AppendMessage(state.ChatMessage{
				BotID:     "ops",
				SessionID: sess.ID,
				Turn:      i + 1,
				Role:      "assistant",
				From:      "bot:ops",
				Text:      fmt.Sprintf("History message #%d with some realistic chat content for stage card lookup benchmark", i),
			})
			if err != nil {
				b.Fatalf("seed msg %d: %v", i, err)
			}
		}
	}
	return h, "ops"
}

func BenchmarkChatInteraction_CreateActionCard(b *testing.B) {
	h, botID := newInteractionBenchHub(b, true, 0)
	req := ChatCardCreateRequest{
		Kind:        "choice",
		Title:       "Choose deployment target",
		Description: "Select which environment to deploy.",
		Options: []state.ChatCardOption{
			{ID: "staging", Label: "Staging"},
			{ID: "prod", Label: "Production"},
		},
		Actions: []state.ChatCardAction{
			{ID: "dismiss", Label: "Dismiss", Kind: "dismiss"},
			{ID: "confirm", Label: "Confirm", Kind: "confirm"},
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := h.CreateChatCard(botID, req); err != nil {
			b.Fatalf("CreateChatCard: %v", err)
		}
	}
}

func BenchmarkChatInteraction_RespondConfirmCard(b *testing.B) {
	h, botID := newInteractionBenchHub(b, true, 0)
	wakeFalse := false
	cardIDs := make([]string, b.N)
	for i := 0; i < b.N; i++ {
		msg, err := h.CreateChatCard(botID, ChatCardCreateRequest{
			Kind:          "choice",
			Title:         "Confirm action",
			WakeOnResolve: &wakeFalse,
			Options: []state.ChatCardOption{
				{ID: "a", Label: "Option A"},
				{ID: "b", Label: "Option B"},
			},
			Actions: []state.ChatCardAction{
				{ID: "confirm", Label: "Confirm", Kind: "confirm"},
			},
		})
		if err != nil {
			b.Fatalf("CreateChatCard: %v", err)
		}
		cardIDs[i] = msg.ID
	}
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := h.RespondChatCard(ctx, cardIDs[i], ChatCardRespondRequest{ActionID: "confirm", SelectedOption: "b"}); err != nil {
			b.Fatalf("RespondChatCard: %v", err)
		}
	}
}

func BenchmarkChatInteraction_RespondSettingsCard(b *testing.B) {
	h, botID := newInteractionBenchHub(b, true, 0)
	wakeFalse := false
	models := []string{"fake-pro", "fake-flash"}
	cardIDs := make([]string, b.N)
	for i := 0; i < b.N; i++ {
		m := models[i%len(models)]
		msg, err := h.CreateChatCard(botID, ChatCardCreateRequest{
			Kind:          "settings",
			Title:         "Update runtime settings",
			WakeOnResolve: &wakeFalse,
			Settings: []state.ChatCardSetting{
				{Key: "bot.model", Target: botID, Value: m},
				{Key: "desktop.model", Value: m},
				{Key: "defaults.model", Value: m},
			},
		})
		if err != nil {
			b.Fatalf("CreateChatCard settings: %v", err)
		}
		cardIDs[i] = msg.ID
	}
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := h.RespondChatCard(ctx, cardIDs[i], ChatCardRespondRequest{ActionID: "apply"}); err != nil {
			b.Fatalf("RespondChatCard settings: %v", err)
		}
	}
}

func BenchmarkChatInteraction_SelectNextStep(b *testing.B) {
	h, botID := newInteractionBenchHub(b, true, 0)
	msgIDs := make([]string, b.N)
	for i := 0; i < b.N; i++ {
		m := h.appendMessage(state.ChatMessage{
			BotID: botID,
			Role:  "assistant",
			From:  "bot:" + botID,
			Text:  "Done.",
			NextSteps: &state.NextStepCard{
				Title: "Next step",
				Options: []state.NextStepOption{
					{ID: "a", Label: "Run tests", Prompt: "Run all unit tests", Style: "primary"},
					{ID: "b", Label: "Deploy", Prompt: "Deploy to staging", Style: "secondary"},
				},
			},
		})
		msgIDs[i] = m.ID
	}
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := h.SelectNextStep(ctx, msgIDs[i], "a", "web"); err != nil {
			b.Fatalf("SelectNextStep: %v", err)
		}
	}
}

func BenchmarkChatInteraction_ApprovalRoundtrip(b *testing.B) {
	h, botID := newInteractionBenchHub(b, true, 0)
	bot, _ := h.GetBot(botID)
	ctx := context.Background()
	req := harness.PermissionRequest{
		ToolName: "bash",
		Kind:     "exec",
		Title:    "Run command",
		Summary:  "echo hello",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		done := make(chan error, 1)
		go func() {
			_, err := h.RequestApproval(ctx, bot, config.PermissionModeAsk, req)
			done <- err
		}()
		var id string
		for {
			items := h.ListApprovals(botID)
			if len(items) > 0 {
				id = items[0].ID
				break
			}
		}
		if _, err := h.ReplyApproval(id, "allow_once", "", ""); err != nil {
			b.Fatalf("ReplyApproval: %v", err)
		}
		if err := <-done; err != nil {
			b.Fatalf("RequestApproval: %v", err)
		}
	}
}

func BenchmarkChatInteraction_QuestionRoundtrip(b *testing.B) {
	h, botID := newInteractionBenchHub(b, true, 0)
	bot, _ := h.GetBot(botID)
	ctx := context.Background()
	req := harness.QuestionRequest{
		Title: "Pick branch",
		Fields: []harness.QuestionField{
			{Key: "branch", Title: "Branch", Type: "text"},
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		done := make(chan error, 1)
		go func() {
			_, err := h.AskQuestion(ctx, bot, req)
			done <- err
		}()
		var id string
		for {
			items := h.ListQuestions(botID)
			if len(items) > 0 {
				id = items[0].ID
				break
			}
		}
		if _, err := h.AnswerQuestion(id, map[string]any{"branch": "main"}, false, ""); err != nil {
			b.Fatalf("AnswerQuestion: %v", err)
		}
		if err := <-done; err != nil {
			b.Fatalf("AskQuestion: %v", err)
		}
	}
}

func BenchmarkChatInteraction_SecretRespond(b *testing.B) {
	h, botID := newInteractionBenchHub(b, true, 0)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		done := make(chan error, 1)
		go func() {
			_, err := h.RequestSecret(ctx, botID, SecretRequestParams{
				Label:     "API Key",
				Preset:    SecretPresetAPIToken,
				VaultSave: VaultSavePolicyOff,
			})
			done <- err
		}()
		var id string
		for {
			items := h.ListSecrets(botID)
			if len(items) > 0 {
				id = items[0].ID
				break
			}
		}
		if _, err := h.RespondSecret(ctx, id, SecretRespondParams{Action: "decline"}); err != nil {
			b.Fatalf("RespondSecret: %v", err)
		}
		if err := <-done; err != nil {
			b.Fatalf("RequestSecret: %v", err)
		}
	}
}

func BenchmarkChatInteraction_TaskStageCardBroadcast(b *testing.B) {
	h, botID := newInteractionBenchHub(b, false, 1500)
	task := state.BotTask{
		ID:     "tsk_bench_stage_1",
		BotID:  botID,
		Status: state.TaskStatusRunning,
	}
	h.appendMessage(state.ChatMessage{
		BotID: botID,
		Role:  "stage",
		From:  "bot:" + botID,
		Text:  "Stage card",
		Stage: &state.StageRef{
			Kind:     "task",
			TaskID:   task.ID,
			Title:    "Build task",
			Subtitle: "queued",
		},
	})
	statuses := []string{state.TaskStatusRunning, state.TaskStatusRunning, state.TaskStatusRunning, state.TaskStatusCompleted}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		task.Status = statuses[i%len(statuses)]
		h.broadcastInternal(Event{Type: "task_updated", BotID: botID, Payload: task}, true)
	}
}

func TestChatInteraction_AsyncEventLogMirrorAndFlush(t *testing.T) {
	h, botID := newInteractionBenchHub(t, true, 0)
	wakeFalse := false
	cardMsg, err := h.CreateChatCard(botID, ChatCardCreateRequest{
		Kind:          "confirm",
		Title:         "Confirm async mirror",
		WakeOnResolve: &wakeFalse,
		Actions:       []state.ChatCardAction{{ID: "ok", Label: "OK", Kind: "confirm", Style: "primary"}},
	})
	if err != nil {
		t.Fatalf("CreateChatCard: %v", err)
	}
	nextMsg := h.appendMessage(state.ChatMessage{
		BotID: botID,
		Role:  "bot",
		From:  "bot:" + botID,
		Text:  "Choose next step",
		NextSteps: &state.NextStepCard{
			Title: "Next",
			Options: []state.NextStepOption{
				{ID: "a", Label: "Option A", Prompt: "run A"},
				{ID: "b", Label: "Option B", Prompt: "run B"},
			},
		},
	})
	if _, _, err := h.SelectNextStep(context.Background(), nextMsg.ID, "a", "web"); err != nil {
		t.Fatalf("SelectNextStep: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h.FlushEventLog(ctx); err != nil {
		t.Fatalf("FlushEventLog: %v", err)
	}
	evLog := h.EventLog()
	if evLog == nil {
		t.Fatalf("expected non-nil EventLog")
	}
	events, err := evLog.QueryStream(ctx, state.MessageStreamID(botID), eventlog.HLC{}, 0)
	if err != nil {
		t.Fatalf("QueryStream: %v", err)
	}
	if len(events) < 3 {
		t.Fatalf("expected >= 3 mirrored chat events (card, nextMsg, updated nextMsg), got %d (card=%s next=%s)", len(events), cardMsg.ID, nextMsg.ID)
	}
}

func TestChatInteraction_CardMutationHintsAndBatchedPersist(t *testing.T) {
	h, botID := newInteractionBenchHub(t, false, 0)
	wakeFalse := false
	confirmMsg, err := h.CreateChatCard(botID, ChatCardCreateRequest{
		Kind:          "confirm",
		Title:         "Simple confirm",
		WakeOnResolve: &wakeFalse,
		Actions:       []state.ChatCardAction{{ID: "ok", Label: "OK", Kind: "confirm", Style: "primary"}},
	})
	if err != nil {
		t.Fatalf("CreateChatCard confirm: %v", err)
	}
	confirmRes, err := h.RespondChatCard(context.Background(), confirmMsg.ID, ChatCardRespondRequest{ActionID: "ok"})
	if err != nil {
		t.Fatalf("RespondChatCard confirm: %v", err)
	}
	if confirmRes.MutatedBots || confirmRes.MutatedSettings {
		t.Fatalf("confirm card should not set mutation hints, got bots=%v settings=%v", confirmRes.MutatedBots, confirmRes.MutatedSettings)
	}

	settingsMsg, err := h.CreateChatCard(botID, ChatCardCreateRequest{
		Kind:          "settings",
		Title:         "Batch settings",
		WakeOnResolve: &wakeFalse,
		Settings: []state.ChatCardSetting{
			{Key: "bot.model", Target: botID, Value: "fake-flash"},
			{Key: "desktop.model", Value: "fake-mini"},
			{Key: "defaults.model", Value: "fake-flash"},
		},
	})
	if err != nil {
		t.Fatalf("CreateChatCard settings: %v", err)
	}
	settingsRes, err := h.RespondChatCard(context.Background(), settingsMsg.ID, ChatCardRespondRequest{ActionID: "apply"})
	if err != nil {
		t.Fatalf("RespondChatCard settings: %v", err)
	}
	if !settingsRes.MutatedBots || !settingsRes.MutatedSettings {
		t.Fatalf("settings card should set both mutation hints, got bots=%v settings=%v", settingsRes.MutatedBots, settingsRes.MutatedSettings)
	}
	reloaded, _, err := config.Load(h.cfg.ProjectRoot, h.cfg.ConfigPath)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if reloaded.DesktopModel != "fake-mini" || reloaded.DefaultModel != "fake-flash" {
		t.Fatalf("unexpected persisted config: desktop=%q default=%q", reloaded.DesktopModel, reloaded.DefaultModel)
	}
	if len(reloaded.Bots) == 0 || reloaded.Bots[0].Model != "fake-flash" {
		t.Fatalf("unexpected persisted bot model: %+v", reloaded.Bots)
	}
}

func TestChatInteraction_StageCardCacheAndInvalidation(t *testing.T) {
	h, botID := newInteractionBenchHub(t, false, 0)
	if _, updated, err := h.store.UpdateTaskStageCard(botID, "tsk_missing", "running"); err != nil || updated {
		t.Fatalf("expected negative cache miss without error, got updated=%v err=%v", updated, err)
	}
	h.appendMessage(state.ChatMessage{
		BotID: botID,
		Role:  "stage",
		From:  "bot:" + botID,
		Text:  "Stage card",
		Stage: &state.StageRef{Kind: "task", TaskID: "tsk_1", Title: "Build", Subtitle: "queued"},
	})
	msg, updated, err := h.store.UpdateTaskStageCard(botID, "tsk_1", "running")
	if err != nil || !updated || msg.Stage == nil || msg.Stage.Subtitle != "running" {
		t.Fatalf("expected stage update to running, got updated=%v stage=%+v err=%v", updated, msg.Stage, err)
	}
	if _, updatedAgain, err := h.store.UpdateTaskStageCard(botID, "tsk_1", "running"); err != nil || updatedAgain {
		t.Fatalf("expected unchanged subtitle no-op, got updated=%v err=%v", updatedAgain, err)
	}
	if err := h.store.PurgeBotData(botID); err != nil {
		t.Fatalf("PurgeBotData: %v", err)
	}
	if _, updatedAfterPurge, err := h.store.UpdateTaskStageCard(botID, "tsk_1", "completed"); err != nil || updatedAfterPurge {
		t.Fatalf("expected cache invalidated after PurgeBotData, got updated=%v err=%v", updatedAfterPurge, err)
	}
}
