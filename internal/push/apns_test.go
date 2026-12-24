package push

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func generateTestP8PEM(t *testing.T) string {
	t.Helper()
	key := tbVal(ecdsa.GenerateKey(elliptic.P256(), rand.Reader))(t)
	der := tbVal(x509.MarshalPKCS8PrivateKey(key))(t)
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}
func TestAPNsSenderHeadersJWTAnd410(t *testing.T) {
	t.Parallel()
	var gotPath, gotAuth, gotPushType, gotTopic, gotCollapse string
	var gotPayload map[string]any
	var respStatus, respBody = http.StatusOK, ""
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotPushType = r.Header.Get("apns-push-type")
		gotTopic = r.Header.Get("apns-topic")
		gotCollapse = r.Header.Get("apns-collapse-id")
		_ = json.NewDecoder(r.Body).Decode(&gotPayload)
		w.WriteHeader(respStatus)
		tbIf(respBody != "", func() { _, _ = w.Write([]byte(respBody)) })
	}))
	defer srv.Close()
	sender, err := NewAPNsSender(APNsSenderOptions{KeyPEM: generateTestP8PEM(t), KeyID: "KEY1234567", TeamID: "TEAM123456", DefaultBundle: "local.pebble.mobile", BaseURLProd: srv.URL, BaseURLSandbox: srv.URL, HTTPClient: srv.Client()})
	tbFailIf(t, err != nil, "NewAPNsSender: %v", err)
	err = sender.Send(context.Background(), SendRequest{Platform: "ios", Env: "sandbox", PushType: PushTypeLiveActivity, Token: "deadbeef", Priority: 10, CollapseID: "bot-alpha", Payload: APNSPayload{APS: APSBody{Event: "update", ContentState: &LiveActivityContentState{Phase: "running", StatusText: "正在运行 bash", StepCount: 2}}}})
	tbFailIf(t, err != nil, "Send: %v", err)
	tbFailIf(t, gotPath != "/3/device/deadbeef", "unexpected path: %s", gotPath)
	tbFailIf(t, !strings.HasPrefix(gotAuth, "bearer ") || strings.Count(gotAuth, ".") != 2, "unexpected JWT auth header: %s", gotAuth)
	tbFailIf(t, gotPushType != "liveactivity", "unexpected push-type: %s", gotPushType)
	tbFailIf(t, gotTopic != "local.pebble.mobile.push-type.liveactivity", "unexpected topic: %s", gotTopic)
	tbFailIf(t, gotCollapse != "bot-alpha", "unexpected collapse-id: %s", gotCollapse)
	respStatus, respBody = http.StatusGone, `{"reason":"Unregistered"}`
	err = sender.Send(context.Background(), SendRequest{Platform: "ios", Env: "production", PushType: PushTypeAlert, Token: "deadbeef01234567", Payload: APNSPayload{APS: APSBody{Alert: &APSAlert{Title: "hi"}}}})
	tbFailIf(t, !errors.Is(err, ErrInvalidToken), "expected ErrInvalidToken, got %v", err)
}
func TestAPNsLiveActivityContentStateJSONParity(t *testing.T) {
	t.Parallel()
	cs := &LiveActivityContentState{
		Phase:           "running",
		StatusText:      "4 sub-bots · @bench: running",
		StepCount:       1060,
		StartedAt:       1735040000.5,
		Summary:         "bench summary",
		TakeoverReason:  "none",
		ActiveTaskCount: 4,
		QueuedCount:     2,
		RecentTools:     []string{"bash", "rg"},
		BotID:           "forge",
		BotName:         "Forge",
		BotAvatar:       "pebble",
		BotColor:        "#6366f1",
		TotalActiveBots: 1,
		Bots: []LiveActivityBotItem{{
			BotID:              "forge",
			BotName:            "Forge",
			BotAvatar:          "pebble",
			BotColor:           "#6366f1",
			Phase:              "running",
			StatusText:         "4 sub-bots working",
			StartedAt:          1735040000.5,
			Summary:            "summary",
			RecentTools:        []string{"bash"},
			ActiveSubBotCount:  4,
			BlockedSubBotCount: 1,
		}},
		SubBots: []LiveActivitySubBotItem{
			{TaskID: "t1", Label: "@bench", Avatar: "a1", Color: "#0ea5e9", Phase: "running", StatusText: "Running bench"},
			{TaskID: "t2", Label: "@audit", Phase: "approval", StatusText: "Approval required"},
		},
		OverflowSubBotCount: 2,
		BlockedSubBotCount:  1,
	}
	fastBytes, ok := appendLiveActivityContentStateJSON(nil, cs)
	tbFailIf(t, !ok, "appendLiveActivityContentStateJSON returned ok=false")
	stdBytes, err := json.Marshal(cs)
	tbMust(t, err)
	tbFailIf(t, string(fastBytes) != string(stdBytes), "fast JSON mismatch:\ngot:  %s\nwant: %s", string(fastBytes), string(stdBytes))
}
func TestAPNsRejectsNonP256KeysWithoutPanic(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		curve elliptic.Curve
	}{{name: "P384", curve: elliptic.P384()}, {name: "P521", curve: elliptic.P521()}} {
		t.Run(tc.name, func(t *testing.T) {
			key, err := ecdsa.GenerateKey(tc.curve, rand.Reader)
			tbMust(t, err)
			derPKCS8, err := x509.MarshalPKCS8PrivateKey(key)
			tbMust(t, err)
			pemPKCS8 := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: derPKCS8}))
			if _, err := NewAPNsSender(APNsSenderOptions{KeyPEM: pemPKCS8, KeyID: "KEY1234567", TeamID: "TEAM123456"}); err == nil || !strings.Contains(err.Error(), "P-256") {
				t.Fatalf("%s PKCS8: expected P-256 rejection error, got %v", tc.name, err)
			}
			derEC, err := x509.MarshalECPrivateKey(key)
			tbMust(t, err)
			pemEC := string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: derEC}))
			if _, err := NewAPNsSender(APNsSenderOptions{KeyPEM: pemEC, KeyID: "KEY1234567", TeamID: "TEAM123456"}); err == nil || !strings.Contains(err.Error(), "P-256") {
				t.Fatalf("%s SEC1 EC: expected P-256 rejection error, got %v", tc.name, err)
			}
		})
	}
}
func TestAPNsJWTWallClockExpiry403RefreshAndTokenValidation(t *testing.T) {
	t.Parallel()
	var attempts atomic.Int32
	var seenAuths []string
	var lastCollapse string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		seenAuths = append(seenAuths, r.Header.Get("Authorization"))
		if lastCollapse = r.Header.Get("apns-collapse-id"); n == 2 {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"reason":"ExpiredProviderToken"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	baseTime := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	curTime := baseTime
	sender, err := NewAPNsSender(APNsSenderOptions{KeyPEM: generateTestP8PEM(t), KeyID: "KEY1234567", TeamID: "TEAM123456", DefaultBundle: "local.pebble.mobile", BaseURLProd: srv.URL, BaseURLSandbox: srv.URL, HTTPClient: srv.Client()})
	tbMust(t, err)
	sender.nowFn = func() time.Time { return curTime }
	for _, badTok := range []string{"../../evil", "not-hex-token", "abcd?foo=bar", "abcd 1234"} {
		tbFailIf(t, (sender.Send(context.Background(), SendRequest{Platform: "ios", Token: badTok, Payload: APNSPayload{APS: APSBody{Alert: &APSAlert{Title: "hi"}}}})) == nil, "expected invalid token %q rejected", badTok)
	}
	tbLazyF(t, attempts.Load() != 0, "expected 0 HTTP requests for invalid tokens, got %d", func() []any { return []any{attempts.Load()} })
	if err := sender.Send(context.Background(), SendRequest{Platform: "android", Token: "deadbeef", Payload: APNSPayload{APS: APSBody{Alert: &APSAlert{Title: "hi"}}}}); !errors.Is(err, ErrUnsupportedPlatform) || errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected ErrUnsupportedPlatform (not ErrInvalidToken), got %v", err)
	}
	longCollapse := "takeover-" + strings.Repeat("a", 80)
	tbMustf(t, sender.Send(context.Background(), SendRequest{Platform: "ios", Token: "deadbeef", CollapseID: longCollapse, Payload: APNSPayload{APS: APSBody{Alert: &APSAlert{Title: "hi"}}}}), "first send failed: %v")
	tbFailIf(t, len(lastCollapse) == 0 || len(lastCollapse) > 64, "expected collapse-id capped <=64 bytes, got len=%d (%q)", len(lastCollapse), lastCollapse)
	firstJWT := seenAuths[0]
	curTime = baseTime.Add(2 * time.Hour)
	tbMustf(t, sender.Send(context.Background(), SendRequest{Platform: "ios", Token: "deadbeef", Payload: APNSPayload{APS: APSBody{Alert: &APSAlert{Title: "after-sleep"}}}}), "send after 403 ExpiredProviderToken retry failed: %v")
	tbLazyF(t, attempts.Load() != 3, "expected 3 total HTTP attempts (1 + 403 + retry), got %d", func() []any { return []any{attempts.Load()} })
	tbFailIf(t, seenAuths[1] == firstJWT, "wall-clock jump >50m must rotate cached JWT")
	tbFailIf(t, seenAuths[2] == seenAuths[1], "403 ExpiredProviderToken must invalidate and re-sign JWT before retry")
	curTime = baseTime.Add(-10 * time.Minute)
	tokAfterBackJump := tbVal(sender.bearerJWT())(t)
	tbFailIf(t, "bearer "+tokAfterBackJump == seenAuths[2], "backward wall-clock jump must re-sign JWT")
}
func TestRelaySenderRejectsInsecureAndPrivateURLs(t *testing.T) {
	t.Parallel()
	for _, badURL := range []string{"http://relay.example.com/push", "https://127.0.0.1:8443/push", "https://169.254.169.254/latest", "https://localhost/push"} {
		if _, err := NewRelaySender(badURL, nil); err == nil {
			t.Fatalf("expected NewRelaySender(%q, nil) rejected", badURL)
		}
	}
	rs := tbVal(NewRelaySender("https://push.example.com/v1/send", nil))(t, "expected valid public HTTPS relay accepted, got %v")
	tbFailIf(t, !rs.SupportsPlatform("android") || !rs.SupportsPlatform("ios"), "expected RelaySender to support both android and ios")
}
