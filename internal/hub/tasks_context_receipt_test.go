package hub

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/runnerd"
	"bot-hub/internal/state"
)

func TestTaskContextReceiptLocalTurnAndFrozenReuse(t *testing.T) {
	th := &perfDiagTestHarness{kind: "claude"}
	botWorkspace := t.TempDir()
	h, nowPtr, clockMu := newPerfDiagTestHub(t, th, []config.BotConfig{
		{
			ID:              "coder",
			Name:            "Coder",
			Harness:         "claude",
			Model:           "claude-sonnet-4-6",
			Workspace:       botWorkspace,
			PrivateSessions: true,
		},
	}, nil, nil)
	clockMu.Lock()
	*nowPtr = time.Now().UTC()
	clockMu.Unlock()

	turn1Usage := harness.Usage{}
	turn1Usage.RecordStep(120, 45, 0, 30)
	turn1Usage.ContextUsedTokens = 150

	turn2Usage := harness.Usage{}
	turn2Usage.RecordStep(80, 25, 400, 0)
	turn2Usage.ContextUsedTokens = 480

	th.nextSpecs = []perfDiagTurnSpec{
		{model: "claude-sonnet-4-6", usage: turn1Usage},
		{model: "claude-sonnet-4-6", usage: turn2Usage},
	}

	task := &state.BotTask{
		ID:          "tsk_receipt_local_1",
		BotID:       "coder",
		Kind:        state.TaskKindWorker,
		ProjectID:   "proj_alpha",
		Harness:     "claude",
		Model:       "claude-sonnet-4-6",
		Status:      state.TaskStatusRunning,
		DispatchSeq: 1,
	}
	if _, err := h.store.CreateBotTask(*task); err != nil {
		t.Fatalf("CreateBotTask: %v", err)
	}

	secretVal := "super-secret-env-value-998877"
	rawPrompt := "UNIQUE_RAW_PROMPT_SENTINEL_12345"
	req := TaskSpawnRequest{
		BotID:           "coder",
		ProjectID:       "proj_alpha",
		RelatedProjects: []string{"proj_beta", "proj_gamma"},
		ExtraEnv:        map[string]string{"MY_SECRET_TOKEN": secretVal},
	}

	if _, err := h.executeBotTaskTurn(context.Background(), task, rawPrompt, nil, req, 1, false, 1, nil); err != nil {
		t.Fatalf("executeBotTaskTurn turn 1: %v", err)
	}

	rec1, err := h.GetTaskContextReceipt(task.ID)
	if err != nil {
		t.Fatalf("GetTaskContextReceipt turn 1: %v", err)
	}
	if rec1 == nil {
		t.Fatalf("expected context receipt for turn 1, got nil")
	}
	if rec1.OwnerKind != "task" {
		t.Errorf("OwnerKind = %q, want %q", rec1.OwnerKind, "task")
	}
	if rec1.OwnerID != task.ID {
		t.Errorf("OwnerID = %q, want %q", rec1.OwnerID, task.ID)
	}
	if rec1.BotID != "coder" {
		t.Errorf("BotID = %q, want %q", rec1.BotID, "coder")
	}
	if rec1.Harness != "claude" {
		t.Errorf("Harness = %q, want %q", rec1.Harness, "claude")
	}
	if rec1.Turn != 1 {
		t.Errorf("Turn = %d, want 1", rec1.Turn)
	}
	if len(rec1.PrefixHash) != 16 {
		t.Errorf("PrefixHash len = %d (%q), want 16 hex chars", len(rec1.PrefixHash), rec1.PrefixHash)
	}
	if len(rec1.CreatedAt) != 30 {
		t.Errorf("CreatedAt len = %d (%q), want 30-char FixedWidthUTCFormat", len(rec1.CreatedAt), rec1.CreatedAt)
	}
	if _, parseErr := time.Parse(state.FixedWidthUTCFormat, rec1.CreatedAt); parseErr != nil {
		t.Errorf("CreatedAt %q failed FixedWidthUTCFormat parse: %v", rec1.CreatedAt, parseErr)
	}
	if rec1.WarmCacheHit != 0 {
		t.Errorf("WarmCacheHit = %d, want 0 (input>0, cacheRead==0)", rec1.WarmCacheHit)
	}
	if strings.Contains(rec1.ReceiptJSON, secretVal) {
		t.Errorf("ReceiptJSON leaked secret env value: %s", rec1.ReceiptJSON)
	}
	if strings.Contains(rec1.ReceiptJSON, rawPrompt) {
		t.Errorf("ReceiptJSON leaked raw prompt text: %s", rec1.ReceiptJSON)
	}

	var meta1 map[string]any
	if err := json.Unmarshal([]byte(rec1.ReceiptJSON), &meta1); err != nil {
		t.Fatalf("unmarshal ReceiptJSON turn 1: %v", err)
	}
	wantKeys := []string{
		"taskKind",
		"projectId",
		"relatedProjectsCount",
		"subagentContractIncluded",
		"projectMemoryInjected",
		"reusedFrozenSysPrompt",
		"sysAppendBytes",
		"privateSession",
		"remoteBrain",
		"inputTokens",
		"outputTokens",
		"cacheReadTokens",
		"cacheWriteTokens",
		"contextTokens",
	}
	for _, k := range wantKeys {
		if _, ok := meta1[k]; !ok {
			t.Errorf("ReceiptJSON missing key %q: %s", k, rec1.ReceiptJSON)
		}
	}
	if meta1["taskKind"] != state.TaskKindWorker {
		t.Errorf("taskKind = %v, want %q", meta1["taskKind"], state.TaskKindWorker)
	}
	if meta1["projectId"] != "proj_alpha" {
		t.Errorf("projectId = %v, want %q", meta1["projectId"], "proj_alpha")
	}
	if meta1["relatedProjectsCount"] != float64(2) {
		t.Errorf("relatedProjectsCount = %v, want 2", meta1["relatedProjectsCount"])
	}
	if meta1["reusedFrozenSysPrompt"] != false {
		t.Errorf("reusedFrozenSysPrompt = %v, want false on turn 1", meta1["reusedFrozenSysPrompt"])
	}
	if meta1["privateSession"] != true {
		t.Errorf("privateSession = %v, want true", meta1["privateSession"])
	}
	if meta1["remoteBrain"] != false {
		t.Errorf("remoteBrain = %v, want false", meta1["remoteBrain"])
	}
	if meta1["inputTokens"] != float64(120) || meta1["outputTokens"] != float64(45) || meta1["cacheWriteTokens"] != float64(30) || meta1["contextTokens"] != float64(150) {
		t.Errorf("unexpected turn 1 token fields: %+v", meta1)
	}

	// Follow-up turn reusing frozen sysPromptAppend must preserve identical prefix_hash
	// and set reusedFrozenSysPrompt: true.
	task.RuntimeSessionID = "sess_frozen_1"
	if _, err := h.executeBotTaskTurn(context.Background(), task, "follow up prompt", nil, req, 2, true, 2, nil); err != nil {
		t.Fatalf("executeBotTaskTurn turn 2: %v", err)
	}
	rec2, err := h.GetTaskContextReceipt(task.ID)
	if err != nil {
		t.Fatalf("GetTaskContextReceipt turn 2: %v", err)
	}
	if rec2 == nil {
		t.Fatalf("expected context receipt for turn 2, got nil")
	}
	if rec2.PrefixHash != rec1.PrefixHash {
		t.Errorf("turn 2 PrefixHash = %q, want %q (identical to turn 1)", rec2.PrefixHash, rec1.PrefixHash)
	}
	if rec2.WarmCacheHit != 1 {
		t.Errorf("turn 2 WarmCacheHit = %d, want 1 (cacheReadTokens > 0)", rec2.WarmCacheHit)
	}
	if rec2.Turn != 2 {
		t.Errorf("turn 2 Turn = %d, want 2", rec2.Turn)
	}
	var meta2 map[string]any
	if err := json.Unmarshal([]byte(rec2.ReceiptJSON), &meta2); err != nil {
		t.Fatalf("unmarshal ReceiptJSON turn 2: %v", err)
	}
	if meta2["reusedFrozenSysPrompt"] != true {
		t.Errorf("reusedFrozenSysPrompt = %v, want true on turn 2", meta2["reusedFrozenSysPrompt"])
	}
	if meta2["cacheReadTokens"] != float64(400) || meta2["contextTokens"] != float64(480) {
		t.Errorf("unexpected turn 2 token fields: %+v", meta2)
	}
}

func TestTaskContextReceiptHelperGuardsAndNoLeak(t *testing.T) {
	th := &perfDiagTestHarness{kind: "claude"}
	h, nowPtr, clockMu := newPerfDiagTestHub(t, th, []config.BotConfig{
		{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-6"},
	}, nil, nil)
	clockMu.Lock()
	*nowPtr = time.Now().UTC()
	clockMu.Unlock()

	bot := config.BotConfig{ID: "coder", Harness: "claude", PrivateSessions: false}

	// Empty task.ID must not insert a row.
	h.recordTaskContextReceipt(&state.BotTask{ID: "   ", Kind: state.TaskKindWorker}, bot, 1, "proj_x", 0, "sys", false, false, false, false, nil)
	// Empty bot.ID must not insert a row.
	h.recordTaskContextReceipt(&state.BotTask{ID: "tsk_empty_bot", Kind: state.TaskKindWorker}, config.BotConfig{ID: " ", Harness: "claude"}, 1, "proj_x", 0, "sys", false, false, false, false, nil)
	if got, err := h.GetTaskContextReceipt("tsk_empty_bot"); err != nil || got != nil {
		t.Fatalf("expected nil receipt for empty bot.ID, got %+v err=%v", got, err)
	}

	// Valid call with no usage telemetry -> warmHit == -1, no raw sysPromptAppend leak, exact prefix hash.
	rawSys := "RAW_SYS_PROMPT_CONTRACT_SECRET_TOKEN_XYZ"
	h.recordTaskContextReceipt(
		&state.BotTask{ID: "tsk_guard_ok", BotID: "coder", Kind: state.TaskKindWorker, RuntimeSessionID: "sess_1"},
		bot,
		3,
		"proj_z",
		1,
		rawSys,
		true,
		true,
		false,
		true,
		nil,
	)
	rec, err := h.GetTaskContextReceipt("tsk_guard_ok")
	if err != nil || rec == nil {
		t.Fatalf("expected receipt for tsk_guard_ok, got %+v err=%v", rec, err)
	}
	wantSum := sha256.Sum256([]byte("claude\x00proj_z\x00" + rawSys))
	wantHash := hex.EncodeToString(wantSum[:8])
	if rec.PrefixHash != wantHash {
		t.Errorf("PrefixHash = %q, want %q", rec.PrefixHash, wantHash)
	}
	if rec.WarmCacheHit != -1 {
		t.Errorf("WarmCacheHit = %d, want -1 when no telemetry", rec.WarmCacheHit)
	}
	if strings.Contains(rec.ReceiptJSON, rawSys) {
		t.Errorf("ReceiptJSON leaked raw sysPromptAppend: %s", rec.ReceiptJSON)
	}
	var meta map[string]any
	if err := json.Unmarshal([]byte(rec.ReceiptJSON), &meta); err != nil {
		t.Fatalf("unmarshal ReceiptJSON: %v", err)
	}
	if meta["remoteBrain"] != true || meta["subagentContractIncluded"] != true || meta["projectMemoryInjected"] != true {
		t.Errorf("unexpected flags in ReceiptJSON: %+v", meta)
	}
	if meta["sysAppendBytes"] != float64(len(rawSys)) {
		t.Errorf("sysAppendBytes = %v, want %d", meta["sysAppendBytes"], len(rawSys))
	}
}

func TestTaskContextReceiptSkipsDetachedTurn(t *testing.T) {
	th := &perfDiagTestHarness{kind: "claude"}
	h, nowPtr, clockMu := newPerfDiagTestHub(t, th, []config.BotConfig{
		{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-6"},
	}, nil, nil)
	clockMu.Lock()
	*nowPtr = time.Now().UTC()
	clockMu.Unlock()

	th.nextSpecs = []perfDiagTurnSpec{
		{err: runnerd.ErrRunDetached},
	}

	task := &state.BotTask{
		ID:          "tsk_detached_1",
		BotID:       "coder",
		Kind:        state.TaskKindWorker,
		Harness:     "claude",
		Model:       "claude-sonnet-4-6",
		Status:      state.TaskStatusRunning,
		DispatchSeq: 1,
	}
	if _, err := h.store.CreateBotTask(*task); err != nil {
		t.Fatalf("CreateBotTask: %v", err)
	}

	_, err := h.executeBotTaskTurn(context.Background(), task, "detached work", nil, TaskSpawnRequest{BotID: "coder"}, 0, false, 1, nil)
	if err == nil || err != runnerd.ErrRunDetached {
		t.Fatalf("expected ErrRunDetached, got %v", err)
	}
	rec, qErr := h.GetTaskContextReceipt(task.ID)
	if qErr != nil {
		t.Fatalf("GetTaskContextReceipt: %v", qErr)
	}
	if rec != nil {
		t.Fatalf("expected no receipt for detached turn, got %+v", rec)
	}
}
