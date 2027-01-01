package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bot-hub/internal/pebbleapi"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestCrossHostSettingsCardAndZeroSilentBotWrites(t *testing.T) {
	t.Parallel()

	// Target host: Mac mini (starts with host.localAsr disabled).
	tsMac, _, hubMac := newNamedPeerTestHTTPServer(t, "mac-mini", nil)
	tbMust(t, hubMac.SetNodeName("Mac mini"))

	// Local host: Predator (peered with Mac mini).
	tsPred, _, hubPred := newNamedPeerTestHTTPServer(t, "predator", []config.SyncPeerConfig{
		{ID: "mac-mini", Label: "Mac mini", URL: tsMac.URL, Token: "admin-tok", Priority: 1},
	})
	tbMust(t, hubPred.SetNodeName("Predator"))

	chiefTok := hubPred.GetOrIssueBotToken("b1") // b1 is the sole/primary (Chief) bot on Predator.
	doJSON := func(base, method, path, tok string, body any) *http.Response {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			tbMust(t, json.NewEncoder(&buf).Encode(body))
		}
		req := tbVal(http.NewRequest(method, base+path, &buf))(t)
		req.Header.Set("Authorization", "Bearer "+tok)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		return tbVal(http.DefaultClient.Do(req))(t)
	}

	// 1. Zero silent settings writes: Chief bot is blocked on ALL global/host settings write routes.
	blockedRoutes := []struct {
		method, path string
		body         any
		wantCode     string
	}{
		{http.MethodPatch, "/api/settings", map[string]any{"defaultRunningSendMode": "queue"}, "settings_card_required"},
		{http.MethodPatch, "/api/settings?peerId=mac-mini", map[string]any{"voiceAsr": map[string]any{"provider": "local"}}, "settings_card_required"},
		{http.MethodPut, "/api/settings", map[string]any{"defaultRunningSendMode": "queue"}, "settings_card_required"},
		{http.MethodPatch, "/api/host/settings", map[string]any{"localAsr": map[string]any{"enabled": true}}, "settings_card_required"},
		{http.MethodPatch, "/api/host/settings?peerId=mac-mini", map[string]any{"localAsr": map[string]any{"enabled": true}}, "settings_card_required"},
		{http.MethodPatch, "/api/update/config", map[string]any{"autoCheck": false}, "settings_card_required"},
		{http.MethodPut, "/api/push/categories", map[string]any{"bot": false}, "settings_card_required"},
		{http.MethodPut, "/api/harnesses/quota/alerts/config", map[string]any{"enabled": true}, "settings_card_required"},
		{http.MethodPatch, "/api/cluster/hosts/mac-mini", map[string]any{"priorityTier": "on_demand"}, "device_gate_admin_required"},
	}
	for _, tc := range blockedRoutes {
		resp := doJSON(tsPred.URL, tc.method, tc.path, chiefTok, tc.body)
		var errBody map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&errBody)
		resp.Body.Close()
		tbFailIf(t, resp.StatusCode != http.StatusForbidden, "chief silent %s %s = %d (%+v), want 403", tc.method, tc.path, resp.StatusCode, errBody)
		tbFailIf(t, errBody["code"] != tc.wantCode, "chief silent %s %s code=%v, want %s", tc.method, tc.path, errBody["code"], tc.wantCode)
	}

	// Client-side pebbleapi policy also rejects scoped-token UpdateSettings (non-dry-run).
	scopedCli := pebbleapi.NewClient(pebbleapi.Options{HubURL: tsPred.URL, Token: chiefTok, BotID: "b1"})
	if _, err := scopedCli.UpdateSettings(context.Background(), map[string]any{"defaultRunningSendMode": "queue"}, false, false); err == nil || !strings.Contains(err.Error(), "send_card") {
		t.Fatalf("expected pebbleapi scoped UpdateSettings error mentioning send_card, got %v", err)
	}

	// Chief bot CAN read remote host settings before proposing a card.
	{
		rGet := doJSON(tsPred.URL, http.MethodGet, "/api/host/settings?peerId=mac-mini", chiefTok, nil)
		defer rGet.Body.Close()
		tbFailIf(t, rGet.StatusCode != http.StatusOK, "chief GET /api/host/settings?peerId=mac-mini = %d, want 200", rGet.StatusCode)
	}

	// 2. Global loopback URL rejected with clear 4-layer guidance.
	{
		rBad := doJSON(tsPred.URL, http.MethodPost, "/api/bots/b1/cards", chiefTok, map[string]any{
			"kind":  "settings",
			"scope": "global",
			"title": "Bad loopback global ASR",
			"settings": []map[string]any{
				{"key": "voice.asr.baseUrl", "value": "http://127.0.0.1:8787/v1"},
			},
		})
		var body map[string]any
		_ = json.NewDecoder(rBad.Body).Decode(&body)
		rBad.Body.Close()
		tbFailIf(t, rBad.StatusCode != http.StatusBadRequest, "expected 400 rejecting global loopback voice.asr.baseUrl, got %d (%+v)", rBad.StatusCode, body)
		errStr, _ := body["error"].(string)
		tbFailIf(t, !strings.Contains(errStr, "host.localAsr.baseUrl"), "expected hint pointing to host.localAsr.baseUrl, got %q", errStr)
	}

	// 3. Cross-host settings proposal card: Predator Chief proposes enabling Mac mini's local ASR!
	var cardResp struct {
		Card state.ChatCard `json:"card"`
	}
	{
		rCreate := doJSON(tsPred.URL, http.MethodPost, "/api/bots/b1/cards", chiefTok, map[string]any{
			"kind":          "settings",
			"scope":         "host",
			"targetHost":    "Mac mini",
			"title":         "Enable local STT on Mac mini",
			"wakeOnResolve": false,
			"settings": []map[string]any{
				{"key": "host.localAsr.enabled", "value": true},
				{"key": "host.localAsr.baseUrl", "value": "http://127.0.0.1:8787/v1"},
				{"key": "host.localAsr.model", "value": "mlx-whisper"},
			},
		})
		defer rCreate.Body.Close()
		tbFailIf(t, rCreate.StatusCode != http.StatusOK, "create cross-host settings card = %d", rCreate.StatusCode)
		tbMust(t, json.NewDecoder(rCreate.Body).Decode(&cardResp))
		c := cardResp.Card
		tbFailIf(t, c.Scope != "host" || c.TargetHostID != "mac-mini" || c.TargetHostName != "Mac mini", "unexpected card scope/host metadata: %+v", c)
		tbFailIf(t, len(c.Settings) != 3, "expected 3 settings, got %d", len(c.Settings))
		tbFailIf(t, !c.Settings[0].HasCurrent || c.Settings[0].CurrentValue != false, "expected live before value enabled=false from Mac mini, got %+v", c.Settings[0])
		tbFailIf(t, !c.Settings[1].HasCurrent || c.Settings[1].CurrentValue != "", "expected live before value baseUrl='' from Mac mini, got %+v", c.Settings[1])
		tbFailIf(t, c.Settings[0].Target != "mac-mini" || c.Settings[0].TargetName != "Mac mini", "expected resolved target host on setting row, got %+v", c.Settings[0])
	}

	// Bot token cannot self-confirm the card!
	{
		rBotAck := doJSON(tsPred.URL, http.MethodPost, "/api/cards/"+cardResp.Card.ID+"/respond", chiefTok, map[string]any{"actionId": "apply"})
		rBotAck.Body.Close()
		tbFailIf(t, rBotAck.StatusCode != http.StatusForbidden, "expected 403 when bot attempts to respond to card, got %d", rBotAck.StatusCode)
	}

	// Human/Admin confirms the card on Predator -> reliably persisted on Mac mini, Predator untouched!
	{
		rApply := doJSON(tsPred.URL, http.MethodPost, "/api/cards/"+cardResp.Card.ID+"/respond", "admin-tok", map[string]any{"actionId": "apply"})
		defer rApply.Body.Close()
		tbFailIf(t, rApply.StatusCode != http.StatusOK, "admin confirm cross-host card = %d", rApply.StatusCode)
		var res hub.ChatCardRespondResult
		tbMust(t, json.NewDecoder(rApply.Body).Decode(&res))
		tbFailIf(t, res.Message.Card == nil || res.Message.Card.Status != state.ChatCardStatusConfirmed, "expected confirmed status, got %+v", res.Message.Card)
	}

	macASR := hubMac.HostLocalASRConfig()
	tbFailIf(t, !macASR.Enabled || macASR.BaseURL != "http://127.0.0.1:8787/v1" || macASR.Model != "mlx-whisper", "expected Mac mini localAsr updated, got %+v", macASR)
	predASR := hubPred.HostLocalASRConfig()
	tbFailIf(t, predASR.Enabled || predASR.BaseURL != "", "expected Predator localAsr completely untouched, got %+v", predASR)

	// Verify Mac mini's updated localAsr is immediately visible via GET /api/host/settings?peerId=mac-mini!
	{
		rCheck := doJSON(tsPred.URL, http.MethodGet, "/api/host/settings?peerId=mac-mini", "admin-tok", nil)
		defer rCheck.Body.Close()
		var hs struct {
			LocalAsr hub.RedactedHostLocalASRConfig `json:"localAsr"`
		}
		tbMust(t, json.NewDecoder(rCheck.Body).Decode(&hs))
		tbFailIf(t, !hs.LocalAsr.Enabled || hs.LocalAsr.BaseURL != "http://127.0.0.1:8787/v1", "expected remote GET /api/host/settings to reflect new localAsr, got %+v", hs.LocalAsr)
	}

	// 4. Offline remote host error handling: card fails cleanly & stays retryable without partial mutation.
	{
		rOffCreate := doJSON(tsPred.URL, http.MethodPost, "/api/bots/b1/cards", chiefTok, map[string]any{
			"kind":          "settings",
			"scope":         "host",
			"targetHost":    "offline-host",
			"title":         "Configure offline host",
			"wakeOnResolve": false,
			"settings": []map[string]any{
				{"key": "host.localAsr.enabled", "value": true},
			},
		})
		defer rOffCreate.Body.Close()
		tbFailIf(t, rOffCreate.StatusCode != http.StatusOK, "create offline host card = %d", rOffCreate.StatusCode)
		var offCard struct {
			Card state.ChatCard `json:"card"`
		}
		tbMust(t, json.NewDecoder(rOffCreate.Body).Decode(&offCard))
		tbFailIf(t, offCard.Card.Settings[0].HasCurrent, "offline host should have HasCurrent=false")

		rOffApply := doJSON(tsPred.URL, http.MethodPost, "/api/cards/"+offCard.Card.ID+"/respond", "admin-tok", map[string]any{"actionId": "apply"})
		var errBody map[string]any
		_ = json.NewDecoder(rOffApply.Body).Decode(&errBody)
		rOffApply.Body.Close()
		tbFailIf(t, rOffApply.StatusCode == http.StatusOK, "expected error applying to offline host, got 200")
		errStr, _ := errBody["error"].(string)
		tbFailIf(t, !strings.Contains(strings.ToLower(errStr), "offline") && !strings.Contains(strings.ToLower(errStr), "not found"), "expected clear offline/not-found error, got %q", errStr)
	}

	// 5. Global voice ASR preference card works cleanly and syncs globally.
	{
		rGlobCreate := doJSON(tsPred.URL, http.MethodPost, "/api/bots/b1/cards", chiefTok, map[string]any{
			"kind":          "settings",
			"scope":         "global",
			"title":         "Use Mac mini for voice recognition",
			"wakeOnResolve": false,
			"settings": []map[string]any{
				{"key": "voice.asr.provider", "value": "local"},
				{"key": "voice.asr.preferredHost", "value": "mac-mini"},
				{"key": "voice.language", "value": "zh"},
			},
		})
		defer rGlobCreate.Body.Close()
		tbFailIf(t, rGlobCreate.StatusCode != http.StatusOK, "create global voice card = %d", rGlobCreate.StatusCode)
		var gCard struct {
			Card state.ChatCard `json:"card"`
		}
		tbMust(t, json.NewDecoder(rGlobCreate.Body).Decode(&gCard))
		tbFailIf(t, gCard.Card.Scope != "global", "expected scope=global, got %q", gCard.Card.Scope)
		rGlobApply := doJSON(tsPred.URL, http.MethodPost, "/api/cards/"+gCard.Card.ID+"/respond", "admin-tok", map[string]any{"actionId": "apply"})
		rGlobApply.Body.Close()
		tbFailIf(t, rGlobApply.StatusCode != http.StatusOK, "confirm global voice card = %d", rGlobApply.StatusCode)
		tbFailIf(t, hubPred.VoiceASRConfig().PreferredHost != "mac-mini", "expected global preferredHost=mac-mini, got %+v", hubPred.VoiceASRConfig())
		tbFailIf(t, hubPred.VoicePrefsConfig().Language != "zh", "expected global voice language=zh, got %+v", hubPred.VoicePrefsConfig())
	}
}
