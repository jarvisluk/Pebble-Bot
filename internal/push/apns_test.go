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
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

func TestAPNsSenderHeadersJWTAnd410(t *testing.T) {
	t.Parallel()
	var (
		gotPath     string
		gotAuth     string
		gotPushType string
		gotTopic    string
		gotCollapse string
		gotPayload  map[string]any
		respStatus  = http.StatusOK
		respBody    = ""
	)

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotPushType = r.Header.Get("apns-push-type")
		gotTopic = r.Header.Get("apns-topic")
		gotCollapse = r.Header.Get("apns-collapse-id")
		_ = json.NewDecoder(r.Body).Decode(&gotPayload)
		w.WriteHeader(respStatus)
		if respBody != "" {
			_, _ = w.Write([]byte(respBody))
		}
	}))
	defer srv.Close()

	sender, err := NewAPNsSender(APNsSenderOptions{
		KeyPEM:         generateTestP8PEM(t),
		KeyID:          "KEY1234567",
		TeamID:         "TEAM123456",
		DefaultBundle:  "local.pebble.mobile",
		BaseURLProd:    srv.URL,
		BaseURLSandbox: srv.URL,
		HTTPClient:     srv.Client(),
	})
	if err != nil {
		t.Fatalf("NewAPNsSender: %v", err)
	}

	err = sender.Send(context.Background(), SendRequest{
		Platform:   "ios",
		Env:        "sandbox",
		PushType:   PushTypeLiveActivity,
		Token:      "deadbeef",
		Priority:   10,
		CollapseID: "bot-alpha",
		Payload: APNSPayload{
			APS: APSBody{
				Event: "update",
				ContentState: &LiveActivityContentState{
					Phase:      "running",
					StatusText: "正在运行 bash",
					StepCount:  2,
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if gotPath != "/3/device/deadbeef" {
		t.Fatalf("unexpected path: %s", gotPath)
	}
	if !strings.HasPrefix(gotAuth, "bearer ") || strings.Count(gotAuth, ".") != 2 {
		t.Fatalf("unexpected JWT auth header: %s", gotAuth)
	}
	if gotPushType != "liveactivity" {
		t.Fatalf("unexpected push-type: %s", gotPushType)
	}
	if gotTopic != "local.pebble.mobile.push-type.liveactivity" {
		t.Fatalf("unexpected topic: %s", gotTopic)
	}
	if gotCollapse != "bot-alpha" {
		t.Fatalf("unexpected collapse-id: %s", gotCollapse)
	}

	respStatus = http.StatusGone
	respBody = `{"reason":"Unregistered"}`
	err = sender.Send(context.Background(), SendRequest{
		Platform: "ios",
		Env:      "production",
		PushType: PushTypeAlert,
		Token:    "deadbeef01234567",
		Payload:  APNSPayload{APS: APSBody{Alert: &APSAlert{Title: "hi"}}},
	})
	if !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected ErrInvalidToken, got %v", err)
	}
}

func TestAPNsRejectsNonP256KeysWithoutPanic(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		curve elliptic.Curve
	}{
		{name: "P384", curve: elliptic.P384()},
		{name: "P521", curve: elliptic.P521()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key, err := ecdsa.GenerateKey(tc.curve, rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			derPKCS8, err := x509.MarshalPKCS8PrivateKey(key)
			if err != nil {
				t.Fatal(err)
			}
			pemPKCS8 := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: derPKCS8}))
			if _, err := NewAPNsSender(APNsSenderOptions{
				KeyPEM: pemPKCS8,
				KeyID:  "KEY1234567",
				TeamID: "TEAM123456",
			}); err == nil || !strings.Contains(err.Error(), "P-256") {
				t.Fatalf("%s PKCS8: expected P-256 rejection error, got %v", tc.name, err)
			}

			derEC, err := x509.MarshalECPrivateKey(key)
			if err != nil {
				t.Fatal(err)
			}
			pemEC := string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: derEC}))
			if _, err := NewAPNsSender(APNsSenderOptions{
				KeyPEM: pemEC,
				KeyID:  "KEY1234567",
				TeamID: "TEAM123456",
			}); err == nil || !strings.Contains(err.Error(), "P-256") {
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
		lastCollapse = r.Header.Get("apns-collapse-id")
		if n == 2 {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"reason":"ExpiredProviderToken"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	baseTime := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	curTime := baseTime
	sender, err := NewAPNsSender(APNsSenderOptions{
		KeyPEM:         generateTestP8PEM(t),
		KeyID:          "KEY1234567",
		TeamID:         "TEAM123456",
		DefaultBundle:  "local.pebble.mobile",
		BaseURLProd:    srv.URL,
		BaseURLSandbox: srv.URL,
		HTTPClient:     srv.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	sender.nowFn = func() time.Time { return curTime }

	for _, badTok := range []string{"../../evil", "not-hex-token", "abcd?foo=bar", "abcd 1234"} {
		if err := sender.Send(context.Background(), SendRequest{
			Platform: "ios",
			Token:    badTok,
			Payload:  APNSPayload{APS: APSBody{Alert: &APSAlert{Title: "hi"}}},
		}); err == nil {
			t.Fatalf("expected invalid token %q rejected", badTok)
		}
	}
	if attempts.Load() != 0 {
		t.Fatalf("expected 0 HTTP requests for invalid tokens, got %d", attempts.Load())
	}

	if err := sender.Send(context.Background(), SendRequest{
		Platform: "android",
		Token:    "deadbeef",
		Payload:  APNSPayload{APS: APSBody{Alert: &APSAlert{Title: "hi"}}},
	}); !errors.Is(err, ErrUnsupportedPlatform) || errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected ErrUnsupportedPlatform (not ErrInvalidToken), got %v", err)
	}

	longCollapse := "takeover-" + strings.Repeat("a", 80)
	if err := sender.Send(context.Background(), SendRequest{
		Platform:   "ios",
		Token:      "deadbeef",
		CollapseID: longCollapse,
		Payload:    APNSPayload{APS: APSBody{Alert: &APSAlert{Title: "hi"}}},
	}); err != nil {
		t.Fatalf("first send failed: %v", err)
	}
	if len(lastCollapse) == 0 || len(lastCollapse) > 64 {
		t.Fatalf("expected collapse-id capped <=64 bytes, got len=%d (%q)", len(lastCollapse), lastCollapse)
	}
	firstJWT := seenAuths[0]

	curTime = baseTime.Add(2 * time.Hour)
	if err := sender.Send(context.Background(), SendRequest{
		Platform: "ios",
		Token:    "deadbeef",
		Payload:  APNSPayload{APS: APSBody{Alert: &APSAlert{Title: "after-sleep"}}},
	}); err != nil {
		t.Fatalf("send after 403 ExpiredProviderToken retry failed: %v", err)
	}
	if attempts.Load() != 3 {
		t.Fatalf("expected 3 total HTTP attempts (1 + 403 + retry), got %d", attempts.Load())
	}
	if seenAuths[1] == firstJWT {
		t.Fatalf("wall-clock jump >50m must rotate cached JWT")
	}
	if seenAuths[2] == seenAuths[1] {
		t.Fatalf("403 ExpiredProviderToken must invalidate and re-sign JWT before retry")
	}

	curTime = baseTime.Add(-10 * time.Minute)
	tokAfterBackJump, err := sender.bearerJWT()
	if err != nil {
		t.Fatal(err)
	}
	if "bearer "+tokAfterBackJump == seenAuths[2] {
		t.Fatalf("backward wall-clock jump must re-sign JWT")
	}
}

func TestRelaySenderRejectsInsecureAndPrivateURLs(t *testing.T) {
	t.Parallel()
	for _, badURL := range []string{
		"http://relay.example.com/push",
		"https://127.0.0.1:8443/push",
		"https://169.254.169.254/latest",
		"https://localhost/push",
	} {
		if _, err := NewRelaySender(badURL, nil); err == nil {
			t.Fatalf("expected NewRelaySender(%q, nil) rejected", badURL)
		}
	}
	rs, err := NewRelaySender("https://push.example.com/v1/send", nil)
	if err != nil {
		t.Fatalf("expected valid public HTTPS relay accepted, got %v", err)
	}
	if !rs.SupportsPlatform("android") || !rs.SupportsPlatform("ios") {
		t.Fatalf("expected RelaySender to support both android and ios")
	}
}
