package channel

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/pebbleapi"
	"bot-hub/internal/state"
)

type e2eCardFakeHarness struct {
	kind   string
	models []string
	mu     sync.Mutex
	calls  []harness.RunOptions
	callCh chan harness.RunOptions
}

func (f *e2eCardFakeHarness) Kind() string  { return f.kind }
func (f *e2eCardFakeHarness) Label() string { return f.kind }
func (f *e2eCardFakeHarness) Models(context.Context) ([]string, error) {
	return append([]string(nil), f.models...), nil
}
func (f *e2eCardFakeHarness) Close() {}
func (f *e2eCardFakeHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	f.mu.Lock()
	f.calls = append(f.calls, opts)
	f.mu.Unlock()
	if f.callCh != nil {
		select {
		case f.callCh <- opts:
		default:
		}
	}
	return &harness.TurnResult{
		BotID:     opts.Bot.ID,
		SessionID: "sess_e2e_card",
		Provider:  f.kind,
		Model:     opts.Bot.Model,
		Text:      "card-ack",
	}, nil
}

func startE2ECardServer(t *testing.T) (*httptest.Server, *hub.Hub, *e2eCardFakeHarness, string, string) {
	t.Helper()
	tmp := t.TempDir()
	wsOps := filepath.Join(tmp, "workspaces", "ops")
	wsOther := filepath.Join(tmp, "workspaces", "other")
	sharedDir := filepath.Join(tmp, "workspaces", "_shared")
	for _, d := range []string{wsOps, wsOther, sharedDir} {
		tbMust(t, os.MkdirAll(d, 0o755))
	}
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	t.Cleanup(func() { _ = store.Close() })
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	tbMust(t, err)

	fh := &e2eCardFakeHarness{
		kind:   "agy",
		models: []string{"gemini-pro", "gemini-flash"},
		callCh: make(chan harness.RunOptions, 4),
	}
	reg := harness.NewRegistry()
	reg.Register(fh)

	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      sharedDir,
		StateFile:      filepath.Join(tmp, "sessions.json"),
		MessagesDir:    filepath.Join(tmp, "messages"),
		ConfigPath:     filepath.Join(tmp, "bots.json"),
		DefaultHarness: "agy",
		DefaultModel:   "gemini-pro",
		DesktopHarness: "agy",
		DesktopModel:   "gemini-pro",
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops", Workspace: wsOps, Harness: "agy", Model: "gemini-pro"},
			{ID: "other", Name: "Other", Workspace: wsOther, Harness: "agy", Model: "gemini-pro"},
		},
	}
	tbMust(t, tbDrop1(config.SaveLocal(cfg)))
	h := hub.New(cfg, store, msgStore, reg)
	t.Cleanup(func() { h.Close() })
	h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })

	const adminTok = "admin-e2e-token"
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", Port: 0, APIToken: adminTok})
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })

	ts := httptest.NewServer(srv.srv.Handler)
	t.Cleanup(ts.Close)

	cuTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops", Role: "computer_use"})
	t.Cleanup(func() { h.RevokeScopedToken(cuTok) })
	return ts, h, fh, adminTok, cuTok
}

func httpDoJSON(t *testing.T, method, url, token, body string) (int, []byte) {
	t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, url, rdr)
	tbMust(t, err)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	tbMust(t, err)
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	tbMust(t, err)
	return resp.StatusCode, data
}

func TestE2EBrowserResultToSendCardSSEAndCallback(t *testing.T) {
	t.Parallel()
	ts, h, fh, adminTok, cuTok := startE2ECardServer(t)

	// Open SSE stream before sending card
	sseCtx, sseCancel := context.WithCancel(context.Background())
	defer sseCancel()
	sseReq, err := http.NewRequestWithContext(sseCtx, http.MethodGet, ts.URL+"/api/events", nil)
	tbMust(t, err)
	sseReq.Header.Set("Authorization", "Bearer "+adminTok)
	sseResp, err := http.DefaultClient.Do(sseReq)
	tbMust(t, err)
	defer sseResp.Body.Close()
	if sseResp.StatusCode != http.StatusOK {
		t.Fatalf("SSE /api/events status=%d", sseResp.StatusCode)
	}

	sseLines := make(chan string, 64)
	go func() {
		scanner := bufio.NewScanner(sseResp.Body)
		for scanner.Scan() {
			line := scanner.Text()
			if strings.Contains(line, "message") {
				select {
				case sseLines <- line:
				default:
				}
			}
		}
	}()

	// Scenario B: Send extracted browser result via real pebbleapi.Client.SendCard
	wake := true
	apiClient := pebbleapi.NewClient(pebbleapi.Options{
		HubURL: ts.URL,
		BotID:  "ops",
		Token:  cuTok,
		Role:   "computer_use",
	})
	rawResp, err := apiClient.SendCard(context.Background(), pebbleapi.SendCardRequest{
		Kind:        "confirm",
		Badge:       "Browser Result",
		Title:       "Order ORD-42 Extracted",
		Description: "Extracted from synthetic store page",
		Fields: []pebbleapi.CardField{
			{Label: "Item", Value: "Mechanical Keyboard"},
			{Label: "Status", Value: "Shipped"},
			{Label: "Price", Value: "$149.00", Mono: true},
			{Label: "URL", Value: "http://127.0.0.1/item?id=ORD-42", Mono: true},
		},
		Options: []pebbleapi.CardOption{
			{ID: "track", Label: "Track Shipment", Payload: map[string]any{"action": "track"}},
			{ID: "save", Label: "Save to Notes", Payload: map[string]any{"action": "save"}},
		},
		Actions: []pebbleapi.CardAction{
			{ID: "dismiss", Label: "Dismiss", Style: "secondary", Kind: "dismiss"},
			{ID: "confirm", Label: "Proceed", Style: "primary", Kind: "confirm"},
		},
		WakeOnResolve: &wake,
	})
	tbMust(t, err)

	var created struct {
		Card state.ChatCard `json:"card"`
	}
	tbMust(t, json.Unmarshal(rawResp, &created))
	if created.Card.ID == "" || created.Card.Status != state.ChatCardStatusPending || len(created.Card.Fields) != 4 {
		t.Fatalf("unexpected created card: %+v", created.Card)
	}

	// Verify persisted in message store
	msgs, err := h.Messages("ops", 20)
	tbMust(t, err)
	var found bool
	for _, m := range msgs {
		if m.ID == created.Card.ID && m.Card != nil && m.Card.Title == "Order ORD-42 Extracted" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("created card %q not found in hub messages", created.Card.ID)
	}

	// Verify SSE delivered card message event
	sawSSECreate := false
	sseDeadline := time.NewTimer(3 * time.Second)
	defer sseDeadline.Stop()
	for !sawSSECreate {
		select {
		case line := <-sseLines:
			if strings.Contains(line, created.Card.ID) {
				sawSSECreate = true
			}
		case <-sseDeadline.C:
			t.Fatalf("timed out waiting for SSE delivery of card %s", created.Card.ID)
		}
	}

	// Respond as admin (click Proceed with selectedOption=save)
	status, respBody := httpDoJSON(t, http.MethodPost, ts.URL+"/api/cards/"+created.Card.ID+"/respond", adminTok, `{"actionId":"confirm","selectedOption":"save"}`)
	if status != http.StatusOK {
		t.Fatalf("respond card status=%d body=%s", status, string(respBody))
	}
	if !strings.Contains(string(respBody), `"status":"confirmed"`) {
		t.Fatalf("expected confirmed status, got %s", string(respBody))
	}

	// Verify duplicate respond rejected with 409
	dupStatus, _ := httpDoJSON(t, http.MethodPost, ts.URL+"/api/cards/"+created.Card.ID+"/respond", adminTok, `{"actionId":"confirm"}`)
	if dupStatus != http.StatusConflict {
		t.Fatalf("expected duplicate respond 409, got %d", dupStatus)
	}

	// Verify fake harness woken with card callback
	select {
	case call := <-fh.callCh:
		if !strings.Contains(call.Prompt, "Order ORD-42 Extracted") || !strings.Contains(call.Prompt, "Save to Notes") {
			t.Fatalf("unexpected wake prompt: %q", call.Prompt)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for harness wake after card confirm")
	}
}

func TestE2ETakeoverSecretCanaryAndScopeEnforcement(t *testing.T) {
	t.Parallel()
	ts, h, _, adminTok, cuTok := startE2ECardServer(t)

	// Scenario C1: Takeover request & resolve from computer_use token
	tkStatus, tkBody := httpDoJSON(t, http.MethodPost, ts.URL+"/api/desktop/takeover/request", cuTok, `{"target":"local","botId":"ops","reason":"CAPTCHA verification required","app":"Chrome","async":true}`)
	if tkStatus != http.StatusOK && tkStatus != http.StatusAccepted {
		t.Fatalf("takeover request status=%d body=%s", tkStatus, string(tkBody))
	}
	listStatus, listBody := httpDoJSON(t, http.MethodGet, ts.URL+"/api/desktop/takeovers", adminTok, "")
	if listStatus != http.StatusOK {
		t.Fatalf("list takeovers status=%d body=%s", listStatus, string(listBody))
	}
	var tkList struct {
		Items []struct {
			ID     string `json:"id"`
			Reason string `json:"reason"`
		} `json:"items"`
	}
	tbMust(t, json.Unmarshal(listBody, &tkList))
	if len(tkList.Items) != 1 || !strings.Contains(tkList.Items[0].Reason, "CAPTCHA") {
		t.Fatalf("unexpected takeovers list: %s", string(listBody))
	}
	resStatus, resBody := httpDoJSON(t, http.MethodPost, ts.URL+"/api/desktop/takeover/resolve", adminTok, `{"id":"`+tkList.Items[0].ID+`","note":"CAPTCHA solved"}`)
	if resStatus != http.StatusOK {
		t.Fatalf("resolve takeover status=%d body=%s", resStatus, string(resBody))
	}

	// Scenario C2: Secret request with canary leak check + computer_use coercion
	const canary = "CANARY_SECRET_TOKEN_9f3a8b21"
	secRespCh := make(chan struct {
		code int
		body []byte
	}, 1)
	go func() {
		code, body := httpDoJSON(t, http.MethodPost, ts.URL+"/api/bots/ops/secrets", cuTok, `{"label":"E2E Portal Login","delivery":"secretRef","preset":"website_login","url":"http://127.0.0.1/login"}`)
		secRespCh <- struct {
			code int
			body []byte
		}{code: code, body: body}
	}()

	var secID string
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	for secID == "" {
		code, body := httpDoJSON(t, http.MethodGet, ts.URL+"/api/secrets?botId=ops", adminTok, "")
		if code == http.StatusOK {
			var list struct {
				Items []struct {
					ID       string `json:"id"`
					Delivery string `json:"delivery"`
				} `json:"items"`
			}
			if json.Unmarshal(body, &list) == nil && len(list.Items) == 1 {
				if list.Items[0].Delivery != hub.SecretDeliveryFile {
					t.Fatalf("expected computer_use delivery coerced to file, got %q", list.Items[0].Delivery)
				}
				secID = list.Items[0].ID
				break
			}
		}
		select {
		case <-ticker.C:
		case <-deadline.C:
			t.Fatal("timed out waiting for pending secret request")
		}
	}

	// computer_use token cannot respond to secret requests
	forbCode, _ := httpDoJSON(t, http.MethodPost, ts.URL+"/api/secrets/"+secID+"/respond", cuTok, `{"action":"submit","values":{"username":"alice","password":"injected"}}`)
	if forbCode != http.StatusForbidden {
		t.Fatalf("expected 403 for scoped token secret respond, got %d", forbCode)
	}

	// Admin submits canary secret
	okCode, okBody := httpDoJSON(t, http.MethodPost, ts.URL+"/api/secrets/"+secID+"/respond", adminTok, `{"action":"submit","values":{"username":"alice","password":"`+canary+`"}}`)
	if okCode != http.StatusOK {
		t.Fatalf("admin secret respond status=%d body=%s", okCode, string(okBody))
	}
	if bytes.Contains(okBody, []byte(canary)) {
		t.Fatalf("canary secret leaked in respond HTTP body")
	}

	secRes := <-secRespCh
	if secRes.code != http.StatusOK {
		t.Fatalf("secret request status=%d body=%s", secRes.code, string(secRes.body))
	}
	if bytes.Contains(secRes.body, []byte(canary)) {
		t.Fatalf("canary secret leaked in secret request HTTP body")
	}

	// Check messages/cards store does not contain canary
	msgs, err := h.Messages("ops", 50)
	tbMust(t, err)
	rawMsgs, _ := json.Marshal(msgs)
	if bytes.Contains(rawMsgs, []byte(canary)) {
		t.Fatalf("canary secret leaked into persisted messages/cards store")
	}

	// Revoke ephemeral secret file
	var parsedSec hub.SecretRequestResult
	tbMust(t, json.Unmarshal(secRes.body, &parsedSec))
	if parsedSec.SecretID == "" {
		t.Fatalf("expected SecretID in result: %s", string(secRes.body))
	}
	revCode, _ := httpDoJSON(t, http.MethodDelete, ts.URL+"/api/secrets/"+parsedSec.SecretID, cuTok, "")
	if revCode != http.StatusOK {
		t.Fatalf("revoke secret status=%d", revCode)
	}

	// Scenario C3: Scope escalation rejections for computer_use token
	if c, _ := httpDoJSON(t, http.MethodPost, ts.URL+"/api/bots/other/cards", cuTok, `{"title":"Cross"}`); c != http.StatusForbidden {
		t.Fatalf("expected cross-bot card 403, got %d", c)
	}
	if c, _ := httpDoJSON(t, http.MethodPost, ts.URL+"/api/bots/ops/cards", cuTok, `{"kind":"settings","title":"Bad","settings":[{"key":"desktop.model"}]}`); c != http.StatusForbidden {
		t.Fatalf("expected settings card 403, got %d", c)
	}
	if c, _ := httpDoJSON(t, http.MethodPost, ts.URL+"/api/bots/ops/cards", cuTok, `{"kind":"config","title":"Bad","actions":[{"id":"a","label":"A","kind":"set_desktop_worker"}]}`); c != http.StatusForbidden {
		t.Fatalf("expected admin action card 403, got %d", c)
	}
}

func TestE2ECardMalformedPayloadRejection(t *testing.T) {
	t.Parallel()
	ts, _, _, adminTok, cuTok := startE2ECardServer(t)

	cases := []struct {
		name string
		body string
		want int
	}{
		{"invalid json", `{broken`, http.StatusBadRequest},
		{"empty title", `{"kind":"confirm","title":"   "}`, http.StatusBadRequest},
		{"field missing value", `{"title":"T","fields":[{"label":"Price","value":""}]}`, http.StatusBadRequest},
		{"duplicate option id", `{"title":"T","options":[{"id":"a","label":"A"},{"id":"a","label":"B"}]}`, http.StatusBadRequest},
		{"unmatched selectedOption", `{"title":"T","options":[{"id":"a","label":"A"}],"selectedOption":"missing"}`, http.StatusBadRequest},
		{"duplicate action id", `{"title":"T","actions":[{"id":"x","label":"X","kind":"confirm"},{"id":"x","label":"Y","kind":"dismiss"}]}`, http.StatusBadRequest},
		{"unknown action kind", `{"title":"T","actions":[{"id":"x","label":"X","kind":"drop_database"}]}`, http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, body := httpDoJSON(t, http.MethodPost, ts.URL+"/api/bots/ops/cards", cuTok, tc.body)
			if code != tc.want {
				t.Fatalf("got status %d (want %d) body=%s", code, tc.want, string(body))
			}
		})
	}

	// Admin also gets 400 on unknown action kind
	if code, body := httpDoJSON(t, http.MethodPost, ts.URL+"/api/bots/ops/cards", adminTok, `{"title":"T","actions":[{"id":"x","label":"X","kind":"drop_database"}]}`); code != http.StatusBadRequest {
		t.Fatalf("expected 400 for admin unknown action kind, got %d body=%s", code, string(body))
	}

	// Unknown actionId on respond returns 400
	code, raw := httpDoJSON(t, http.MethodPost, ts.URL+"/api/bots/ops/cards", cuTok, `{"kind":"confirm","title":"Valid Card"}`)
	if code != http.StatusOK {
		t.Fatalf("create valid card failed: %d %s", code, string(raw))
	}
	var created struct {
		Card state.ChatCard `json:"card"`
	}
	tbMust(t, json.Unmarshal(raw, &created))
	if rcode, _ := httpDoJSON(t, http.MethodPost, ts.URL+"/api/cards/"+created.Card.ID+"/respond", adminTok, `{"actionId":"nope"}`); rcode != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown actionId, got %d", rcode)
	}
	if rcode, _ := httpDoJSON(t, http.MethodPost, ts.URL+"/api/cards/card_missing/respond", adminTok, `{"actionId":"confirm"}`); rcode != http.StatusNotFound {
		t.Fatalf("expected 404 for missing card, got %d", rcode)
	}
}
