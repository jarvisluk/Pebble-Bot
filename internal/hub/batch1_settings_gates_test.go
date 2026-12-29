package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type capStubHarness struct {
	kind string
	caps harness.PermissionCapabilities
}

func (c *capStubHarness) Kind() string  { return c.kind }
func (c *capStubHarness) Label() string { return c.kind }
func (c *capStubHarness) Models(context.Context) ([]string, error) {
	return nil, nil
}
func (c *capStubHarness) PermissionCapabilities() harness.PermissionCapabilities {
	return c.caps
}
func (c *capStubHarness) Close() {}
func (c *capStubHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: "ok"}, nil
}

func TestGlobalModelHarnessLinkageAndAllBuiltinHarnessesAudit(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config", "bots.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	initJSON := `{
		"defaultHarness": "claude",
		"defaultModel": "sonnet",
		"defaultModels": {"claude": "sonnet", "codex": "gpt-5"},
		"defaultPermissionMode": "ask",
		"bots": [
			{"id": "inherit-bot", "name": "Inherit", "workspace": "./workspaces/inherit", "harness": "", "model": "", "workspaceSandbox": true},
			{"id": "pinned-bot", "name": "Pinned", "workspace": "./workspaces/pinned", "harness": "claude", "model": "opus"}
		]
	}`
	if err := os.WriteFile(cfgPath, []byte(initJSON), 0o600); err != nil {
		t.Fatalf("write bots.json: %v", err)
	}
	cfg, _, err := config.Load(tmp, cfgPath)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	if err != nil {
		t.Fatalf("NewMessageStore: %v", err)
	}
	reg := harness.NewRegistry()
	reg.Register(&capStubHarness{
		kind: "claude",
		caps: harness.PermissionCapabilities{Modes: []string{config.PermissionModeAuto, config.PermissionModeAsk, config.PermissionModePlan}, SupportsNativeSandbox: true},
	})
	reg.Register(&capStubHarness{
		kind: "codex",
		caps: harness.PermissionCapabilities{Modes: []string{config.PermissionModeAuto}, SupportsNativeSandbox: false},
	})

	h := New(cfg, store, msgStore, reg)
	defer h.Close()

	// Seed an active session for inherit-bot so SwitchActiveSessionHarness is exercised.
	if _, err := store.EnsureActiveSession("inherit-bot", "claude", "sonnet"); err != nil {
		t.Fatalf("EnsureActiveSession: %v", err)
	}

	// 1. Verify BotStatus exposes harnessInherited & saving unrelated fields does NOT lock harness on disk.
	sts, err := h.Status("inherit-bot")
	if err != nil || len(sts) != 1 || !sts[0].HarnessInherited || !sts[0].ModelInherited {
		t.Fatalf("expected inherit-bot HarnessInherited=true ModelInherited=true, got %+v err=%v", sts, err)
	}
	newName := "Inherit Renamed"
	updatedSt, err := h.UpdateBot("inherit-bot", BotUpdate{Name: &newName})
	if err != nil || !updatedSt.HarnessInherited || !updatedSt.ModelInherited {
		t.Fatalf("UpdateBot(name) lost inheritance: st=%+v err=%v", updatedSt, err)
	}
	if err := h.FlushConfigPersistNoSync(); err != nil {
		t.Fatalf("FlushConfigPersistNoSync: %v", err)
	}
	rawDisk, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read bots.json: %v", err)
	}
	var diskCfg config.HubConfig
	if err := json.Unmarshal(rawDisk, &diskCfg); err != nil {
		t.Fatalf("unmarshal bots.json: %v", err)
	}
	for _, rb := range diskCfg.Bots {
		if rb.ID == "inherit-bot" && (rb.Harness != "" || rb.Model != "") {
			t.Fatalf("saving unrelated field wrote concrete harness/model to disk: %+v", rb)
		}
	}

	// 2. Switching global default harness+models propagates live to inherit-bot (clamping perm & sandbox, switching session harness), leaving pinned-bot untouched.
	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)
	if err := h.SetDefaultHarnessAndModels("codex", "gpt-5", map[string]string{"claude": "sonnet", "codex": "gpt-5"}); err != nil {
		t.Fatalf("SetDefaultHarnessAndModels: %v", err)
	}
	var gotBotStatus *BotStatus
	var gotSettingsChanged bool
	deadline := time.After(3 * time.Second)
	for gotBotStatus == nil || !gotSettingsChanged {
		select {
		case ev := <-evCh:
			if ev.Type == "bot_status" && ev.BotID == "inherit-bot" {
				if st, ok := ev.Payload.(BotStatus); ok {
					gotBotStatus = &st
				}
			}
			if ev.Type == "settings_changed" {
				gotSettingsChanged = true
			}
		case <-deadline:
			t.Fatalf("timed out waiting for SSE updates: botStatus=%v settingsChanged=%v", gotBotStatus, gotSettingsChanged)
		}
	}
	if gotBotStatus.Harness != "codex" || gotBotStatus.Model != "gpt-5" || !gotBotStatus.HarnessInherited || !gotBotStatus.ModelInherited {
		t.Fatalf("inherit-bot did not follow global switch: %+v", gotBotStatus)
	}
	if gotBotStatus.PermissionMode != config.PermissionModeAuto || gotBotStatus.WorkspaceSandbox {
		t.Fatalf("expected codex capability clamping (perm=auto, sandbox=false), got perm=%q sandbox=%v", gotBotStatus.PermissionMode, gotBotStatus.WorkspaceSandbox)
	}
	sessAfter, ok := store.Get("inherit-bot")
	if !ok || sessAfter.Harness != "codex" {
		t.Fatalf("expected active session switched to codex, got %+v", sessAfter)
	}
	pinnedBot, ok := h.GetBot("pinned-bot")
	if !ok || pinnedBot.Harness != "claude" || pinnedBot.Model != "opus" || pinnedBot.HarnessInherited {
		t.Fatalf("pinned-bot must not follow global switch: %+v", pinnedBot)
	}

	// 3. ValidateBotUpdate & UpdateBot support harness: "" to switch pinned-bot back to follow global.
	empty := ""
	preview, err := h.ValidateBotUpdate(context.Background(), "pinned-bot", BotUpdate{Harness: &empty, Model: &empty}, false)
	if err != nil || !preview.HarnessInherited || !preview.ModelInherited || preview.Harness != "codex" || preview.Model != "gpt-5" {
		t.Fatalf("unexpected ValidateBotUpdate preview: %+v err=%v", preview, err)
	}
	pinnedAfter, err := h.UpdateBot("pinned-bot", BotUpdate{Harness: &empty, Model: &empty})
	if err != nil || !pinnedAfter.HarnessInherited || !pinnedAfter.ModelInherited || pinnedAfter.Harness != "codex" || pinnedAfter.Model != "gpt-5" {
		t.Fatalf("failed to reset pinned-bot to follow global: %+v err=%v", pinnedAfter, err)
	}

	// 4. ConfigSnapshotForJoin exports DefaultHarnessUpdatedAt, DefaultModels, DefaultModelsUpdatedAt.
	joinSnap := h.ConfigSnapshotForJoin()
	if joinSnap == nil || joinSnap.DefaultHarnessUpdatedAt == "" || joinSnap.DefaultModels["claude"] != "sonnet" || joinSnap.DefaultModels["codex"] != "gpt-5" || joinSnap.DefaultModelsUpdatedAt == "" {
		t.Fatalf("ConfigSnapshotForJoin missing harness/model metadata: %+v", joinSnap)
	}

	// 5. Audit all 14 built-in harnesses in NewDefaultRegistry for DefaultModelFor + CapabilitiesOf + SetDefaultHarness compatibility.
	defaultReg := harness.NewDefaultRegistry(nil)
	allBuiltins := defaultReg.All()
	if len(allBuiltins) < 14 {
		t.Fatalf("expected at least 14 built-in harnesses, got %d", len(allBuiltins))
	}
	auditStore, err := state.NewStore(filepath.Join(tmp, "audit.db"))
	if err != nil {
		t.Fatalf("NewStore audit: %v", err)
	}
	defer auditStore.Close()
	auditCfg := &config.HubConfig{
		ProjectRoot:           tmp,
		SharedDir:             filepath.Join(tmp, "_shared"),
		DefaultHarness:        allBuiltins[0].Kind(),
		DefaultPermissionMode: config.PermissionModePlan,
		DefaultModels:         map[string]string{},
		Bots: []config.BotConfig{{
			ID:                      "audit-bot",
			Name:                    "Audit",
			Workspace:               filepath.Join(tmp, "ws-audit"),
			Harness:                 allBuiltins[0].Kind(),
			HarnessInherited:        true,
			ModelInherited:          true,
			PermissionMode:          config.PermissionModePlan,
			PermissionModeInherited: true,
		}},
	}
	for _, r := range allBuiltins {
		auditCfg.DefaultModels[r.Kind()] = "model-" + r.Kind()
	}
	auditHub := New(auditCfg, auditStore, nil, defaultReg)
	defer auditHub.Close()
	for _, r := range allBuiltins {
		kind := r.Kind()
		if err := auditHub.SetDefaultHarness(kind); err != nil {
			t.Fatalf("SetDefaultHarness(%q) failed: %v", kind, err)
		}
		b, ok := auditHub.GetBot("audit-bot")
		if !ok || b.Harness != kind || b.Model != "model-"+kind || !b.HarnessInherited || !b.ModelInherited {
			t.Fatalf("audit-bot failed linkage on harness %q: %+v", kind, b)
		}
		caps := harness.CapabilitiesOf(r)
		if !caps.SupportsMode(b.EffectivePermissionMode()) {
			t.Fatalf("harness %q effective permission mode %q not supported by CapabilitiesOf(%+v)", kind, b.EffectivePermissionMode(), caps)
		}
	}
}

func TestCoordinatorCanApproveSingleSourceOfTruthAndLiveSync(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(&capStubHarness{kind: "opencode", caps: harness.PermissionCapabilities{Modes: []string{config.PermissionModeAuto, config.PermissionModeAsk, config.PermissionModePlan}}})
	explicitFalse := false
	cfg := &config.HubConfig{
		ProjectRoot:  tmp,
		SharedDir:    filepath.Join(tmp, "_shared"),
		PrimaryBotID: "chief",
		Bots: []config.BotConfig{
			{ID: "chief", Name: "Chief", Workspace: filepath.Join(tmp, "ws-chief"), Harness: "opencode"},
			{ID: "helper", Name: "Helper", Workspace: filepath.Join(tmp, "ws-helper"), Harness: "opencode"},
			{ID: "locked", Name: "Locked", Workspace: filepath.Join(tmp, "ws-locked"), Harness: "opencode", CoordinatorCanApprove: &explicitFalse},
		},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	chiefTok := h.GetOrIssueBotToken("chief")
	helperTok := h.GetOrIssueBotToken("helper")
	lockedTok := h.GetOrIssueBotToken("locked")

	// Default off: Chief must NOT have implicit CanApprove=true.
	if claims, ok := h.LookupScopedToken(chiefTok); !ok || !claims.IsChief || !claims.CanManageBots || claims.CanApprove {
		t.Fatalf("chief token should have CanApprove=false by default, got ok=%v claims=%+v", ok, claims)
	}
	if sts, err := h.Status("chief"); err != nil || len(sts) != 1 || sts[0].EffectiveCoordinatorCanApprove || sts[0].CoordinatorCanApprove != nil {
		t.Fatalf("chief BotStatus should report effectiveCoordinatorCanApprove=false, got %+v err=%v", sts, err)
	}

	// Enable global coordinatorCanApprove: chief & helper inherit true immediately; locked stays false.
	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)
	if err := h.SetCoordinatorCanApprove(true); err != nil {
		t.Fatalf("SetCoordinatorCanApprove(true): %v", err)
	}
	if !h.CoordinatorCanApprove() {
		t.Fatal("expected CoordinatorCanApprove()=true")
	}
	if claims, ok := h.LookupScopedToken(chiefTok); !ok || !claims.CanApprove {
		t.Fatalf("chief token should inherit CanApprove=true, got ok=%v claims=%+v", ok, claims)
	}
	if claims, ok := h.LookupScopedToken(helperTok); !ok || !claims.CanApprove {
		t.Fatalf("helper token should inherit CanApprove=true, got ok=%v claims=%+v", ok, claims)
	}
	if claims, ok := h.LookupScopedToken(lockedTok); !ok || claims.CanApprove {
		t.Fatalf("locked bot with explicit false must stay CanApprove=false, got ok=%v claims=%+v", ok, claims)
	}

	// Expect bot_status broadcasts for inherited bots.
	seenStatus := map[string]bool{}
	deadline := time.After(3 * time.Second)
	for !seenStatus["chief"] || !seenStatus["helper"] {
		select {
		case ev := <-evCh:
			if ev.Type == "bot_status" {
				if st, ok := ev.Payload.(BotStatus); ok && st.EffectiveCoordinatorCanApprove {
					seenStatus[st.ID] = true
				}
			}
		case <-deadline:
			t.Fatalf("timed out waiting for bot_status broadcast on SetCoordinatorCanApprove, saw %v", seenStatus)
		}
	}

	// Clearing locked bot's explicit override via JSON null restores global inheritance.
	var clearUpd BotUpdate
	if err := json.Unmarshal([]byte(`{"coordinatorCanApprove":null}`), &clearUpd); err != nil {
		t.Fatalf("unmarshal null coordinatorCanApprove: %v", err)
	}
	if !clearUpd.ClearCoordinatorCanApprove || clearUpd.CoordinatorCanApprove != nil {
		t.Fatalf("expected ClearCoordinatorCanApprove=true from JSON null, got %+v", clearUpd)
	}
	stLocked, err := h.UpdateBot("locked", clearUpd)
	if err != nil || stLocked.CoordinatorCanApprove != nil || !stLocked.EffectiveCoordinatorCanApprove {
		t.Fatalf("expected locked bot to follow global true after null clear, got %+v err=%v", stLocked, err)
	}
	if claims, ok := h.LookupScopedToken(lockedTok); !ok || !claims.CanApprove {
		t.Fatalf("locked token should now inherit CanApprove=true, got ok=%v claims=%+v", ok, claims)
	}
	if strings.TrimSpace(h.cfg.CoordinatorCanApproveUpdatedAt) == "" {
		t.Fatal("expected CoordinatorCanApproveUpdatedAt timestamp populated")
	}
}
