package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type autoOnlyPermHarness struct {
	kind string
}

func (a autoOnlyPermHarness) Kind() string                             { return a.kind }
func (a autoOnlyPermHarness) Label() string                            { return a.kind }
func (a autoOnlyPermHarness) Models(context.Context) ([]string, error) { return []string{"m1"}, nil }
func (a autoOnlyPermHarness) Close()                                   {}
func (a autoOnlyPermHarness) RunTurn(context.Context, harness.RunOptions) (*harness.TurnResult, error) {
	return &harness.TurnResult{Text: "ok"}, nil
}
func (a autoOnlyPermHarness) PermissionCapabilities() harness.PermissionCapabilities {
	return harness.PermissionCapabilities{Modes: []string{config.PermissionModeAuto}}
}

type fullModePermHarness struct {
	kind string
}

func (f fullModePermHarness) Kind() string                             { return f.kind }
func (f fullModePermHarness) Label() string                            { return f.kind }
func (f fullModePermHarness) Models(context.Context) ([]string, error) { return []string{"m1"}, nil }
func (f fullModePermHarness) Close()                                   {}
func (f fullModePermHarness) RunTurn(context.Context, harness.RunOptions) (*harness.TurnResult, error) {
	return &harness.TurnResult{Text: "ok"}, nil
}
func (f fullModePermHarness) PermissionCapabilities() harness.PermissionCapabilities {
	return harness.PermissionCapabilities{
		Modes:               []string{config.PermissionModeAuto, config.PermissionModeAsk, config.PermissionModePlan},
		InteractiveApproval: true,
		SupportsAllowAlways: true,
	}
}

func TestGlobalPermissionModeLinkageCreateUpdateClampAndSync(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config", "bots.json")
	tbMust(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
	raw := `{
		"defaultHarness": "fullh",
		"defaultPermissionMode": "auto",
		"bots": [
			{"id": "inh-full", "name": "InhFull", "harness": "fullh", "permissionMode": "auto"},
			{"id": "inh-clamp", "name": "InhClamp", "harness": "autoonly"},
			{"id": "exp-plan", "name": "ExpPlan", "harness": "fullh", "permissionMode": "plan"}
		]
	}`
	tbMust(t, os.WriteFile(cfgPath, []byte(raw), 0o600))

	cfg, _, err := config.Load(tmp, cfgPath)
	tbMust(t, err)
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	tbMust(t, err)
	defer store.Close()

	reg := harness.NewRegistry()
	reg.Register(fullModePermHarness{kind: "fullh"})
	reg.Register(autoOnlyPermHarness{kind: "autoonly"})

	h := New(cfg, store, nil, reg)
	defer h.Close()

	// Subscribe to SSE events to verify settings_changed + bot_status broadcasts.
	subID, subCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	// 1. After load migration: inh-full & inh-clamp inherit global; exp-plan stays explicit override.
	stFull, err := h.statusOne("inh-full")
	tbMust(t, err)
	tbFailIf(t, !stFull.PermissionModeInherited || stFull.PermissionMode != config.PermissionModeAuto,
		"inh-full initial status mismatch: %+v", stFull)
	stClamp, err := h.statusOne("inh-clamp")
	tbMust(t, err)
	tbFailIf(t, !stClamp.PermissionModeInherited || stClamp.PermissionMode != config.PermissionModeAuto,
		"inh-clamp initial status mismatch: %+v", stClamp)
	stPlan, err := h.statusOne("exp-plan")
	tbMust(t, err)
	tbFailIf(t, stPlan.PermissionModeInherited || stPlan.PermissionMode != config.PermissionModePlan,
		"exp-plan initial status mismatch: %+v", stPlan)

	// 2. Switching global DefaultPermissionMode -> "ask" updates inh-full immediately, clamps inh-clamp to "auto"
	//    WITHOUT clearing PermissionModeInherited, and leaves exp-plan untouched!
	tbMust(t, h.SetDefaultPermissionMode(config.PermissionModeAsk))

	gotSettingsChanged := false
	gotInhFullStatus := false
	deadline := time.After(2 * time.Second)
	for !(gotSettingsChanged && gotInhFullStatus) {
		select {
		case ev := <-subCh:
			if ev.Type == "settings_changed" {
				gotSettingsChanged = true
			}
			if ev.Type == "bot_status" && ev.BotID == "inh-full" {
				if st, ok := ev.Payload.(BotStatus); ok && st.PermissionMode == config.PermissionModeAsk && st.PermissionModeInherited {
					gotInhFullStatus = true
				}
			}
		case <-deadline:
			t.Fatalf("timed out waiting for settings_changed (%v) and bot_status for inh-full (%v)", gotSettingsChanged, gotInhFullStatus)
		}
	}

	stFull, _ = h.statusOne("inh-full")
	tbFailIf(t, !stFull.PermissionModeInherited || stFull.PermissionMode != config.PermissionModeAsk,
		"inh-full should follow global ask, got %+v", stFull)
	stClamp, _ = h.statusOne("inh-clamp")
	tbFailIf(t, !stClamp.PermissionModeInherited || stClamp.PermissionMode != config.PermissionModeAuto,
		"inh-clamp should clamp effective mode to auto while keeping PermissionModeInherited=true, got %+v", stClamp)
	stPlan, _ = h.statusOne("exp-plan")
	tbFailIf(t, stPlan.PermissionModeInherited || stPlan.PermissionMode != config.PermissionModePlan,
		"exp-plan must stay isolated at plan, got %+v", stPlan)

	// 3. Switching inh-clamp harness to fullh re-clamps from global ("ask") and keeps PermissionModeInherited=true!
	fullHarness := "fullh"
	updClamp, err := h.UpdateBot("inh-clamp", BotUpdate{Harness: &fullHarness})
	tbMust(t, err)
	tbFailIf(t, !updClamp.PermissionModeInherited || updClamp.PermissionMode != config.PermissionModeAsk,
		"switching inherited bot to fullh must restore global ask, got %+v", updClamp)

	// 4. Switching exp-plan back to "" restores inheritance to current global ("ask") and clears disk permissionMode.
	emptyPM := ""
	updPlan, err := h.UpdateBot("exp-plan", BotUpdate{PermissionMode: &emptyPM})
	tbMust(t, err)
	tbFailIf(t, !updPlan.PermissionModeInherited || updPlan.PermissionMode != config.PermissionModeAsk,
		"clearing exp-plan permissionMode must restore inheritance to ask, got %+v", updPlan)

	// 5. CreateBot with empty permissionMode creates inherited bot (clamped on autoonly without losing inheritance).
	createdInh, err := h.CreateBot(CreateBotRequest{ID: "new-inh", Name: "NewInh", Harness: "autoonly"})
	tbMust(t, err)
	tbFailIf(t, !createdInh.PermissionModeInherited || createdInh.PermissionMode != config.PermissionModeAuto,
		"CreateBot empty permissionMode on autoonly should inherit and clamp to auto, got %+v", createdInh)
	createdExp, err := h.CreateBot(CreateBotRequest{ID: "new-exp", Name: "NewExp", Harness: "fullh", PermissionMode: config.PermissionModePlan})
	tbMust(t, err)
	tbFailIf(t, createdExp.PermissionModeInherited || createdExp.PermissionMode != config.PermissionModePlan,
		"CreateBot explicit plan should not inherit, got %+v", createdExp)

	// Flush async config persistence and verify disk bots.json keeps permissionMode="" for all inherited bots.
	tbMust(t, h.cfgPersist.flush())
	diskRaw, err := os.ReadFile(cfgPath)
	tbMust(t, err)
	var diskCfg config.HubConfig
	tbMust(t, json.Unmarshal(diskRaw, &diskCfg))
	diskByID := map[string]config.BotConfig{}
	for _, b := range diskCfg.Bots {
		diskByID[b.ID] = b
	}
	for _, id := range []string{"inh-full", "inh-clamp", "exp-plan", "new-inh"} {
		tbFailIf(t, diskByID[id].PermissionMode != "", "disk bot %q must keep empty permissionMode, got %q", id, diskByID[id].PermissionMode)
	}
	tbFailIf(t, diskByID["new-exp"].PermissionMode != config.PermissionModePlan, "disk bot new-exp must persist plan, got %q", diskByID["new-exp"].PermissionMode)

	// 6. Portable settings-only sync updates inherited bots in memory and clamps per harness.
	futureTS := time.Now().UTC().Add(5 * time.Minute).Format(time.RFC3339Nano)
	bundle := config.ExportPortableSettings(&config.HubConfig{
		DefaultPermissionMode:          config.PermissionModePlan,
		DefaultPermissionModeUpdatedAt: futureTS,
	}, "peer-remote")
	changed, _, _, _, err := h.ApplyPortableBundle(bundle)
	tbMust(t, err)
	tbFailIf(t, !changed, "expected settings-only portable sync to apply")
	stFull, _ = h.statusOne("inh-full")
	tbFailIf(t, !stFull.PermissionModeInherited || stFull.PermissionMode != config.PermissionModePlan,
		"after portable sync, inh-full must update to plan, got %+v", stFull)
	stNewInh, _ := h.statusOne("new-inh")
	tbFailIf(t, !stNewInh.PermissionModeInherited || stNewInh.PermissionMode != config.PermissionModeAuto,
		"after portable sync, autoonly new-inh must stay clamped at auto with PermissionModeInherited=true, got %+v", stNewInh)

	// 7. send_card(kind="settings") with bot.permissionMode="" succeeds and restores inheritance on new-exp.
	cardMsg, err := h.CreateChatCard("new-exp", ChatCardCreateRequest{
		Title:         "Follow global permission mode",
		Settings:      []state.ChatCardSetting{{Key: "bot.permissionMode", Value: ""}},
		WakeOnResolve: boolPtr(false),
	})
	tbMust(t, err)
	_, err = h.RespondChatCard(context.Background(), cardMsg.Card.ID, ChatCardRespondRequest{ActionID: "apply"})
	tbMust(t, err)
	stNewExp, _ := h.statusOne("new-exp")
	tbFailIf(t, !stNewExp.PermissionModeInherited || stNewExp.PermissionMode != config.PermissionModePlan,
		"send_card bot.permissionMode='' must restore inheritance to current global plan, got %+v", stNewExp)
}
