package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bot-hub/internal/tunnel"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
	"github.com/jarvisluk/pebble-kit/pairing"
)

type planATestHarness struct {
	t           *testing.T
	srv         *HTTPServer
	hub         *hub.Hub
	adminToken  string
	deviceToken string
	deviceID    string
	localCalls  atomic.Int32
	clockMu     sync.Mutex
	now         time.Time
}

func newPlanATestHarness(t *testing.T, apiToken string) *planATestHarness {
	t.Helper()
	dir := t.TempDir()
	tbMustf(t, tbDrop2(config.EnsureStarterConfig(dir, "opencode")), "ensure starter config: %v")
	cfg, _ := tbVal2(config.Load(dir, ""))(t, "load config: %v")
	enabled := true
	cfg.HTTP = config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: apiToken}
	cfg.Mesh = &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}
	cfg.Sync = &config.SyncConfig{
		Priority: 10,
		Peers: []config.SyncPeerConfig{
			{ID: "peer-mac-mini", Label: "Mac mini", URL: "http://127.0.0.1:19991", Priority: 20},
			{ID: "peer-predator", Label: "Predator", URL: "http://127.0.0.1:19992", Priority: 30},
			{ID: "peer-studio", Label: "Mac Studio", URL: "http://127.0.0.1:19993", Priority: 40},
			{ID: "peer-linux", Label: "Linux Box", URL: "http://127.0.0.1:19994", Priority: 50},
			{ID: "peer-extra-1", Label: "Extra 1", URL: "http://127.0.0.1:19995", Priority: 60},
			{ID: "peer-extra-2", Label: "Extra 2", URL: "http://127.0.0.1:19996", Priority: 70},
		},
	}

	st := tbVal(state.NewStore(cfg.StateFile))(t, "open state: %v")
	t.Cleanup(func() { _ = st.Close() })

	reg := harness.NewRegistry()
	reg.Register(sandboxAwareHarness{kind: "opencode"})
	h := hub.New(cfg, st, nil, reg)
	tbMustf(t, h.StartMesh(), "start mesh: %v")
	t.Cleanup(func() { h.Close() })

	srv := NewHTTPServer(h, cfg.HTTP)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})

	baseTime := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	th := &planATestHarness{
		t:          t,
		srv:        srv,
		hub:        h,
		adminToken: apiToken,
		now:        baseTime,
	}
	srv.setOwnerAuthClock(th.Now)

	// Mint a real paired full-scope trusted remote device token.
	id := tbVal(mesh.GenerateIdentity())(t, "gen paired device id: %v")
	rawTok, dt, err := srv.mintPairedDeviceToken(id.PeerID.String(), "iPhone Air", "ios", "client")
	tbMustf(t, err, "mint paired device token: %v")
	th.deviceToken = rawTok
	th.deviceID = dt.ID

	// Seed one vault item via HTTP so POST /api/vault/export produces data.
	seedRec := th.doReq(
		http.MethodPost,
		"/api/vault/items",
		`{"kind":"website_login","title":"Example","url":"https://example.com","username":"owner","password":"secret-password"}`,
		apiToken,
		"127.0.0.1:50000",
		nil,
		nil,
	)
	if seedRec.Code != http.StatusCreated {
		t.Fatalf("seed vault item failed: %d %s", seedRec.Code, seedRec.Body.String())
	}

	return th
}

func (th *planATestHarness) Now() time.Time {
	th.clockMu.Lock()
	defer th.clockMu.Unlock()
	return th.now
}

func (th *planATestHarness) Advance(d time.Duration) {
	th.clockMu.Lock()
	th.now = th.now.Add(d)
	th.clockMu.Unlock()
}

func (th *planATestHarness) mintExtraPairedDevice(name, platform string) (string, string) {
	th.t.Helper()
	id := tbVal(mesh.GenerateIdentity())(th.t, "gen extra device id: %v")
	rawTok, dt, err := th.srv.mintPairedDeviceToken(id.PeerID.String(), name, platform, "client")
	tbMustf(th.t, err, "mint extra device: %v")
	return rawTok, dt.ID
}

func (th *planATestHarness) ensurePendingJoinRequest(name string) string {
	th.t.Helper()
	if pending := th.srv.listPendingMeshJoinRequests(); len(pending) > 0 {
		return pending[0].ID
	}
	joinerID := tbVal(mesh.GenerateIdentity())(th.t, "gen joiner id: %v")
	body, _ := json.Marshal(map[string]any{
		"peerId": joinerID.PeerID.String(),
		"name":   name,
		"os":     "ios",
		"role":   "client_only",
		"nonce":  fmt.Sprintf("nonce-%d-%s", time.Now().UnixNano(), name),
	})
	req := httptest.NewRequest(http.MethodPost, "/api/mesh/join-requests", bytes.NewReader(body))
	req.Host = "127.0.0.1:3789"
	// Use unique LAN IPs so test helper never hits per-IP rate limit.
	req.RemoteAddr = fmt.Sprintf("192.168.50.%d:45000", 10+th.srv.meshOnboardCountForTest())
	rec := httptest.NewRecorder()
	th.srv.srv.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		th.t.Fatalf("seed join request failed: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		ID        string `json:"id"`
		RequestID string `json:"requestId"`
	}
	tbMustf(th.t, json.Unmarshal(rec.Body.Bytes(), &out), "decode join req: %v")
	if out.RequestID != "" {
		return out.RequestID
	}
	return out.ID
}

func (s *HTTPServer) meshOnboardCountForTest() int {
	s.meshOnboard.mu.Lock()
	defer s.meshOnboard.mu.Unlock()
	return len(s.meshOnboard.joinReqs)
}

func (th *planATestHarness) doReq(
	method, path, body, bearerToken, remoteAddr string,
	headers map[string]string,
	mutateReq func(*http.Request),
) *httptest.ResponseRecorder {
	th.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = "127.0.0.1:3789"
	req.RemoteAddr = remoteAddr
	if bearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+bearerToken)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if mutateReq != nil {
		mutateReq(req)
	}
	rec := httptest.NewRecorder()
	th.srv.srv.Handler.ServeHTTP(rec, req)
	return rec
}

func decodeErrorCode(t *testing.T, rec *httptest.ResponseRecorder) (string, map[string]any) {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("invalid JSON response (status=%d): %q err=%v", rec.Code, rec.Body.String(), err)
	}
	code, _ := payload["code"].(string)
	return code, payload
}

func (th *planATestHarness) onDeviceHeaders(method, action string, verifiedAt time.Time, signed bool) map[string]string {
	h := map[string]string{
		pairing.HeaderOwnerAuthMode:       pairing.OwnerAuthModeOnDevice,
		pairing.HeaderOwnerAuthMethod:     method,
		pairing.HeaderOwnerAuthVerifiedAt: verifiedAt.UTC().Format(time.RFC3339),
	}
	if action != "" {
		h[pairing.HeaderOwnerAuthAction] = action
	}
	if signed {
		nonce := "nonce-plan-a-1234"
		h[pairing.HeaderOwnerAuthNonce] = nonce
		h[pairing.HeaderOwnerAuthProof] = pairing.ComputeOnDeviceOwnerAuthProof(
			th.deviceToken,
			th.deviceID,
			action,
			method,
			verifiedAt,
			nonce,
		)
	}
	return h
}

func TestPlanAOwnerAuthAllEndpointsMatrix(t *testing.T) {
	t.Setenv(pairing.EnvOwnerPINHash, "")
	t.Setenv(pairing.EnvOwnerPIN, "654321")
	t.Setenv(pairing.EnvHostPIN, "")

	type endpointSpec struct {
		name      string
		action    string
		buildCall func(th *planATestHarness) (method, path, body string)
	}

	endpoints := []endpointSpec{
		{
			name:   "mesh_join_approve",
			action: ownerAuthActionMeshJoinApprove,
			buildCall: func(th *planATestHarness) (string, string, string) {
				reqID := th.ensurePendingJoinRequest("iPad-" + strconv.Itoa(th.srv.meshOnboardCountForTest()+1))
				return http.MethodPost, "/api/mesh/join-requests/" + reqID + "/approve", `{}`
			},
		},
		{
			name:   "mesh_device_revoke",
			action: ownerAuthActionMeshDeviceRevoke,
			buildCall: func(th *planATestHarness) (string, string, string) {
				_, devID := th.mintExtraPairedDevice("Temp Device", "android")
				return http.MethodDelete, "/api/mesh/devices/" + devID, ""
			},
		},
		{
			name:   "cluster_host_remove_post",
			action: ownerAuthActionClusterHostRemove,
			buildCall: func(th *planATestHarness) (string, string, string) {
				return http.MethodPost, "/api/cluster/hosts/remove", `{"hostId":"peer-mac-mini","confirmLocalAuth":true}`
			},
		},
		{
			name:   "cluster_host_remove_delete",
			action: ownerAuthActionClusterHostRemove,
			buildCall: func(th *planATestHarness) (string, string, string) {
				return http.MethodDelete, "/api/cluster/hosts/peer-predator", ""
			},
		},
		{
			name:   "vault_config",
			action: ownerAuthActionVaultConfig,
			buildCall: func(th *planATestHarness) (string, string, string) {
				svc, err := th.hub.EnsureVault()
				tbMustf(th.t, err, "ensure vault: %v")
				st, err := svc.Status()
				tbMustf(th.t, err, "vault status: %v")
				return http.MethodPost, "/api/vault/config", fmt.Sprintf(`{"externalAgentEnabled":%t}`, !st.ExternalAgentEnabled)
			},
		},
		{
			name:   "vault_export",
			action: ownerAuthActionVaultExport,
			buildCall: func(th *planATestHarness) (string, string, string) {
				return http.MethodPost, "/api/vault/export", `{"format":"cxf"}`
			},
		},
	}

	for _, ep := range endpoints {
		t.Run(ep.name, func(t *testing.T) {
			th := newPlanATestHarness(t, "admin-secret-tok")

			// 1. Local host OS auth: success, cancel (no PIN bypass), bounded timeout (no hang / no PIN bypass).
			t.Run("local_os_auth", func(t *testing.T) {
				var verifierErr error
				th.localCalls.Store(0)
				th.srv.SetOwnerAuthVerifier(func(ctx context.Context, _ string) error {
					th.localCalls.Add(1)
					return verifierErr
				})

				// Cancel blocks even when valid PIN header is present.
				verifierErr = ErrOwnerAuthCancelled
				m, p, b := ep.buildCall(th)
				rec := th.doReq(m, p, b, th.adminToken, "127.0.0.1:50001", map[string]string{
					pairing.HeaderOwnerPIN: "654321",
				}, nil)
				if rec.Code != http.StatusForbidden {
					t.Fatalf("cancel: status=%d body=%s", rec.Code, rec.Body.String())
				}
				if code, _ := decodeErrorCode(t, rec); code != pairing.ErrCodeOwnerAuthCancelled {
					t.Fatalf("cancel: code=%q want %q", code, pairing.ErrCodeOwnerAuthCancelled)
				}
				if th.localCalls.Load() != 1 {
					t.Fatalf("cancel: expected 1 local verifier call, got %d", th.localCalls.Load())
				}

				// Bounded timeout: blocking OS verifier times out cleanly and never hangs.
				th.srv.SetOwnerAuthTimeout(80 * time.Millisecond)
				started := make(chan struct{})
				unblocked := make(chan struct{})
				th.srv.SetOwnerAuthVerifier(func(ctx context.Context, _ string) error {
					th.localCalls.Add(1)
					close(started)
					<-ctx.Done()
					close(unblocked)
					return ctx.Err()
				})
				m, p, b = ep.buildCall(th)
				recTimeout := th.doReq(m, p, b, th.adminToken, "127.0.0.1:50001", map[string]string{
					pairing.HeaderOwnerPIN: "654321",
				}, nil)
				<-started
				<-unblocked
				if recTimeout.Code != http.StatusForbidden {
					t.Fatalf("timeout: status=%d body=%s", recTimeout.Code, recTimeout.Body.String())
				}
				if code, _ := decodeErrorCode(t, recTimeout); code != pairing.ErrCodeOwnerAuthTimeout {
					t.Fatalf("timeout: code=%q want %q", code, pairing.ErrCodeOwnerAuthTimeout)
				}
				th.srv.SetOwnerAuthTimeout(0)

				// Success on local OS auth -> 200 OK.
				th.srv.SetOwnerAuthVerifier(func(_ context.Context, _ string) error {
					th.localCalls.Add(1)
					return nil
				})
				m, p, b = ep.buildCall(th)
				recOK := th.doReq(m, p, b, th.adminToken, "127.0.0.1:50001", nil, nil)
				if recOK.Code != http.StatusOK {
					t.Fatalf("local success: status=%d body=%s", recOK.Code, recOK.Body.String())
				}
			})

			// 2. Paired trusted remote device: on-device assertion accepted without PIN & without host OS verifier.
			t.Run("paired_remote_on_device", func(t *testing.T) {
				th.localCalls.Store(0)
				th.srv.SetOwnerAuthVerifier(func(_ context.Context, _ string) error {
					th.localCalls.Add(1)
					return nil
				})

				// Missing on-device assertion -> 403 owner_auth_device_verification_required (0 host OS calls).
				m, p, b := ep.buildCall(th)
				recMissing := th.doReq(m, p, b, th.deviceToken, "198.51.100.42:52000", nil, nil)
				if recMissing.Code != http.StatusForbidden {
					t.Fatalf("missing assertion: status=%d body=%s", recMissing.Code, recMissing.Body.String())
				}
				if code, _ := decodeErrorCode(t, recMissing); code != pairing.ErrCodeOwnerAuthDeviceVerificationRequired {
					t.Fatalf("missing assertion: code=%q want %q", code, pairing.ErrCodeOwnerAuthDeviceVerificationRequired)
				}

				// Action mismatch -> 403 owner_auth_failed.
				m, p, b = ep.buildCall(th)
				recMismatch := th.doReq(m, p, b, th.deviceToken, "198.51.100.42:52000",
					th.onDeviceHeaders("ios_face_id", "wrong_action", th.Now().Add(-5*time.Second), false), nil)
				if recMismatch.Code != http.StatusForbidden {
					t.Fatalf("action mismatch: status=%d body=%s", recMismatch.Code, recMismatch.Body.String())
				}
				if code, _ := decodeErrorCode(t, recMismatch); code != pairing.ErrCodeOwnerAuthFailed {
					t.Fatalf("action mismatch: code=%q want %q", code, pairing.ErrCodeOwnerAuthFailed)
				}

				// Bad HMAC proof signature -> 403 owner_auth_failed.
				m, p, b = ep.buildCall(th)
				badSigHdrs := th.onDeviceHeaders("android_biometric", ep.action, th.Now().Add(-5*time.Second), true)
				badSigHdrs[pairing.HeaderOwnerAuthProof] = strings.Repeat("0", 64)
				recBadSig := th.doReq(m, p, b, th.deviceToken, "198.51.100.42:52000", badSigHdrs, nil)
				if recBadSig.Code != http.StatusForbidden {
					t.Fatalf("bad hmac: status=%d body=%s", recBadSig.Code, recBadSig.Body.String())
				}
				if code, _ := decodeErrorCode(t, recBadSig); code != pairing.ErrCodeOwnerAuthFailed {
					t.Fatalf("bad hmac: code=%q want %q", code, pairing.ErrCodeOwnerAuthFailed)
				}

				// Valid fresh on-device biometric assertion (with HMAC proof, over Mesh tunnel) -> 200 OK without PIN!
				m, p, b = ep.buildCall(th)
				recSigned := th.doReq(m, p, b, th.deviceToken, "127.0.0.1:52001",
					th.onDeviceHeaders("ios_face_id", ep.action, th.Now().Add(-10*time.Second), true),
					func(r *http.Request) {
						*r = *r.WithContext(tunnel.WithPeerMeta(r.Context(), tunnel.PeerMeta{Scheme: "mesh"}))
					})
				if recSigned.Code != http.StatusOK {
					t.Fatalf("signed on-device: status=%d body=%s", recSigned.Code, recSigned.Body.String())
				}

				// Valid unsigned on-device assertion over remote LAN -> 200 OK without PIN!
				m, p, b = ep.buildCall(th)
				recUnsigned := th.doReq(m, p, b, th.deviceToken, "198.51.100.42:52002",
					th.onDeviceHeaders("android_biometric", ep.action, th.Now().Add(-10*time.Second), false), nil)
				if recUnsigned.Code != http.StatusOK {
					t.Fatalf("unsigned on-device: status=%d body=%s", recUnsigned.Code, recUnsigned.Body.String())
				}

				// Unpaired / fake token with spoofed on-device headers -> 401 auth_revoked!
				m, p, b = ep.buildCall(th)
				recUnpaired := th.doReq(m, p, b, "pbd_unpaired_forged_token", "198.51.100.42:52003",
					th.onDeviceHeaders("ios_face_id", ep.action, th.Now(), false), nil)
				if recUnpaired.Code != http.StatusUnauthorized {
					t.Fatalf("unpaired token: expected 401, got %d %s", recUnpaired.Code, recUnpaired.Body.String())
				}

				if th.localCalls.Load() != 0 {
					t.Fatalf("paired remote device must NEVER invoke host OS verifier, got %d calls", th.localCalls.Load())
				}
			})

			// 3. Remote Web caller: ignores spoofed on-device headers, never invokes host OS verifier, enforces PIN + lockout.
			t.Run("remote_web_pin_and_lockout", func(t *testing.T) {
				th.srv.ownerPINLockout.reset()
				th.localCalls.Store(0)
				th.srv.SetOwnerAuthVerifier(func(_ context.Context, _ string) error {
					th.localCalls.Add(1)
					return nil
				})

				// Spoofed on-device headers without PIN -> 403 owner_auth_pin_required (does NOT burn lockout attempts).
				m, p, b := ep.buildCall(th)
				recNoPIN := th.doReq(m, p, b, th.adminToken, "203.0.113.25:53000",
					th.onDeviceHeaders("ios_face_id", ep.action, th.Now(), false), nil)
				if recNoPIN.Code != http.StatusForbidden {
					t.Fatalf("remote web no PIN: status=%d body=%s", recNoPIN.Code, recNoPIN.Body.String())
				}
				if code, _ := decodeErrorCode(t, recNoPIN); code != pairing.ErrCodeOwnerAuthPINRequired {
					t.Fatalf("remote web no PIN: code=%q want %q", code, pairing.ErrCodeOwnerAuthPINRequired)
				}

				// Attempts 1 & 2 with wrong PIN -> owner_auth_invalid_pin.
				for attempt := 1; attempt <= 2; attempt++ {
					m, p, b = ep.buildCall(th)
					recBad := th.doReq(m, p, b, th.adminToken, "203.0.113.25:53000", map[string]string{
						pairing.HeaderOwnerPIN: "000000",
					}, nil)
					if recBad.Code != http.StatusForbidden {
						t.Fatalf("wrong PIN attempt %d: status=%d body=%s", attempt, recBad.Code, recBad.Body.String())
					}
					if code, _ := decodeErrorCode(t, recBad); code != pairing.ErrCodeOwnerAuthInvalidPIN {
						t.Fatalf("wrong PIN attempt %d: code=%q want %q", attempt, code, pairing.ErrCodeOwnerAuthInvalidPIN)
					}
				}

				// Attempt 3 with wrong PIN -> owner_auth_locked + Retry-After + retryAfterSec.
				m, p, b = ep.buildCall(th)
				recLock := th.doReq(m, p, b, th.adminToken, "203.0.113.25:53000", map[string]string{
					pairing.HeaderOwnerPIN: "000000",
				}, nil)
				if recLock.Code != http.StatusForbidden {
					t.Fatalf("wrong PIN attempt 3: status=%d body=%s", recLock.Code, recLock.Body.String())
				}
				code, payload := decodeErrorCode(t, recLock)
				if code != pairing.ErrCodeOwnerAuthLocked {
					t.Fatalf("wrong PIN attempt 3: code=%q want %q", code, pairing.ErrCodeOwnerAuthLocked)
				}
				if recLock.Header().Get("Retry-After") == "" || payload["retryAfterSec"] == nil {
					t.Fatalf("expected Retry-After header and retryAfterSec payload on lockout, headers=%v payload=%v", recLock.Header(), payload)
				}

				// Even with the CORRECT PIN while locked -> STILL owner_auth_locked.
				m, p, b = ep.buildCall(th)
				recStillLocked := th.doReq(m, p, b, th.adminToken, "203.0.113.25:53000", map[string]string{
					pairing.HeaderOwnerPIN: "654321",
				}, nil)
				if recStillLocked.Code != http.StatusForbidden {
					t.Fatalf("locked correct PIN: status=%d body=%s", recStillLocked.Code, recStillLocked.Body.String())
				}
				if code, _ := decodeErrorCode(t, recStillLocked); code != pairing.ErrCodeOwnerAuthLocked {
					t.Fatalf("locked correct PIN: code=%q want %q", code, pairing.ErrCodeOwnerAuthLocked)
				}

				// While PIN is locked out, paired trusted remote device on-device auth STILL works!
				m, p, b = ep.buildCall(th)
				recDeviceDuringLock := th.doReq(m, p, b, th.deviceToken, "198.51.100.42:53005",
					th.onDeviceHeaders("ios_face_id", ep.action, th.Now(), false), nil)
				if recDeviceDuringLock.Code != http.StatusOK {
					t.Fatalf("paired device during PIN lockout: status=%d body=%s", recDeviceDuringLock.Code, recDeviceDuringLock.Body.String())
				}

				// Advance deterministic clock past lockout cooldown -> correct PIN succeeds again!
				th.Advance(defaultOwnerPINLockoutDuration + time.Second)
				m, p, b = ep.buildCall(th)
				recRecovered := th.doReq(m, p, b, th.adminToken, "203.0.113.25:53000", map[string]string{
					pairing.HeaderOwnerPIN: "654321",
				}, nil)
				if recRecovered.Code != http.StatusOK {
					t.Fatalf("post-cooldown valid PIN: status=%d body=%s", recRecovered.Code, recRecovered.Body.String())
				}

				if th.localCalls.Load() != 0 {
					t.Fatalf("remote Web must NEVER invoke host OS verifier, got %d calls", th.localCalls.Load())
				}
			})
		})
	}
}

func TestPlanAOwnerAuthTransportAndPrincipalAntiSpoofing(t *testing.T) {
	t.Setenv(pairing.EnvOwnerPINHash, "")
	t.Setenv(pairing.EnvOwnerPIN, "")
	t.Setenv(pairing.EnvHostPIN, "")

	th := newPlanATestHarness(t, "admin-secret-tok")
	th.srv.SetOwnerAuthVerifier(func(_ context.Context, _ string) error {
		th.localCalls.Add(1)
		return nil
	})

	// 1. Admin over Tailcat, Tailscale, Mesh tunnel, X-Forwarded-For, or X-Pebble-Forwarded
	// must NEVER be treated as local_host (never calls local OS verifier; fails with owner_auth_unavailable when PIN unset).
	remoteTransports := []struct {
		name   string
		mutate func(*http.Request)
	}{
		{
			name: "tailcat",
			mutate: func(r *http.Request) {
				*r = *r.WithContext(context.WithValue(r.Context(), viaTailcatKey, true))
			},
		},
		{
			name: "tailscale",
			mutate: func(r *http.Request) {
				*r = *r.WithContext(context.WithValue(r.Context(), viaTailscaleKey, true))
			},
		},
		{
			name: "mesh_tunnel",
			mutate: func(r *http.Request) {
				*r = *r.WithContext(tunnel.WithPeerMeta(r.Context(), tunnel.PeerMeta{Scheme: "mesh"}))
			},
		},
		{
			name: "x_forwarded_for",
			mutate: func(r *http.Request) {
				r.Header.Set("X-Forwarded-For", "203.0.113.88")
			},
		},
		{
			name: "peer_forwarded",
			mutate: func(r *http.Request) {
				r.Header.Set(headerPeerForwarded, "1")
			},
		},
	}

	for _, rt := range remoteTransports {
		t.Run("remote_admin_"+rt.name, func(t *testing.T) {
			rec := th.doReq(http.MethodPost, "/api/vault/export", `{"format":"cxf"}`, th.adminToken, "127.0.0.1:50001",
				th.onDeviceHeaders("ios_face_id", ownerAuthActionVaultExport, th.Now(), false), rt.mutate)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("%s: expected 403, got %d %s", rt.name, rec.Code, rec.Body.String())
			}
			if code, _ := decodeErrorCode(t, rec); code != pairing.ErrCodeOwnerAuthUnavailable {
				t.Fatalf("%s: code=%q want %q", rt.name, code, pairing.ErrCodeOwnerAuthUnavailable)
			}
		})
	}

	// 2. Chief token (bot-scoped principal with IsChief=true) MUST be classified as untrusted
	// even on loopback with valid PIN and spoofed on-device headers.
	t.Run("chief_token_rejected_untrusted", func(t *testing.T) {
		t.Setenv(pairing.EnvOwnerPIN, "654321")
		chiefTok := th.hub.IssueScopedToken(hub.ScopedTokenClaims{
			BotID:   "chief",
			IsChief: true,
		})
		hdrs := th.onDeviceHeaders("ios_face_id", ownerAuthActionVaultExport, th.Now(), false)
		hdrs[pairing.HeaderOwnerPIN] = "654321"
		rec := th.doReq(http.MethodPost, "/api/vault/export", `{"format":"cxf"}`, chiefTok, "127.0.0.1:50001", hdrs, nil)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("chief export: expected 403, got %d %s", rec.Code, rec.Body.String())
		}
		if code, _ := decodeErrorCode(t, rec); code != pairing.ErrCodeOwnerAuthUntrustedCaller {
			t.Fatalf("chief export: code=%q want %q", code, pairing.ErrCodeOwnerAuthUntrustedCaller)
		}
	})

	// 3. Revoked paired device token MUST be rejected even with fresh on-device proof.
	t.Run("revoked_device_rejected", func(t *testing.T) {
		tok, devID := th.mintExtraPairedDevice("Stolen iPhone", "ios")
		_, _, err := th.hub.RevokeDeviceToken(devID)
		tbMustf(t, err, "revoke device: %v")
		th.srv.syncAuthDeviceTokensFromHub()

		rec := th.doReq(http.MethodPost, "/api/vault/export", `{"format":"cxf"}`, tok, "198.51.100.77:51000",
			th.onDeviceHeaders("ios_face_id", ownerAuthActionVaultExport, th.Now(), false), nil)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("revoked device: expected 401, got %d %s", rec.Code, rec.Body.String())
		}
	})

	// 4. Restricted-scope device token (e.g. scopes=["mcp"]) MUST be rejected.
	t.Run("restricted_device_token_rejected", func(t *testing.T) {
		restrictedTok := "pbd_restricted_mcp_only_token_123456"
		tbMustf(t, th.hub.UpsertDeviceToken(config.DeviceTokenConfig{
			ID:     "dt_restricted_mcp",
			Name:   "MCP Only",
			Token:  restrictedTok,
			Scopes: []string{"mcp"},
		}), "upsert restricted token: %v")
		th.srv.syncAuthDeviceTokensFromHub()

		rec := th.doReq(http.MethodPost, "/api/vault/export", `{"format":"cxf"}`, restrictedTok, "198.51.100.77:51001",
			th.onDeviceHeaders("ios_face_id", ownerAuthActionVaultExport, th.Now(), false), nil)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("restricted device: expected 401, got %d %s", rec.Code, rec.Body.String())
		}
	})

	if th.localCalls.Load() != 0 {
		t.Fatalf("anti-spoofing tests must NEVER invoke host OS verifier, got %d calls", th.localCalls.Load())
	}
}

func TestPlanAOwnerAuthLocalUnavailablePINFallbackAndLockoutConcurrency(t *testing.T) {
	t.Setenv(pairing.EnvOwnerPINHash, "")
	t.Setenv(pairing.EnvOwnerPIN, "135790")
	t.Setenv(pairing.EnvHostPIN, "")

	th := newPlanATestHarness(t, "admin-secret-tok")

	// Local host with unavailable OS verifier falls back cleanly to host PIN.
	th.srv.SetOwnerAuthVerifier(func(_ context.Context, _ string) error {
		return ErrOwnerAuthUnavailable
	})

	recNoPIN := th.doReq(http.MethodPost, "/api/vault/export", `{"format":"cxf"}`, th.adminToken, "127.0.0.1:50001", nil, nil)
	if recNoPIN.Code != http.StatusForbidden {
		t.Fatalf("local unavailable no PIN: status=%d body=%s", recNoPIN.Code, recNoPIN.Body.String())
	}
	if code, _ := decodeErrorCode(t, recNoPIN); code != pairing.ErrCodeOwnerAuthPINRequired {
		t.Fatalf("local unavailable no PIN: code=%q want %q", code, pairing.ErrCodeOwnerAuthPINRequired)
	}

	recGoodPIN := th.doReq(http.MethodPost, "/api/vault/export", `{"format":"cxf"}`, th.adminToken, "127.0.0.1:50001", map[string]string{
		pairing.HeaderOwnerPIN: "135790",
	}, nil)
	if recGoodPIN.Code != http.StatusOK {
		t.Fatalf("local unavailable good PIN: status=%d body=%s", recGoodPIN.Code, recGoodPIN.Body.String())
	}

	// Concurrent PIN brute-force from remote Web must atomically lock out after exactly 3 failed attempts.
	const workers = 10
	var invalidCount, lockedCount atomic.Int32
	var wg sync.WaitGroup
	startCh := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-startCh
			rec := th.doReq(http.MethodPost, "/api/vault/export", `{"format":"cxf"}`, th.adminToken, "203.0.113.99:54000", map[string]string{
				pairing.HeaderOwnerPIN: "999999",
			}, nil)
			code, _ := decodeErrorCode(t, rec)
			switch code {
			case pairing.ErrCodeOwnerAuthInvalidPIN:
				invalidCount.Add(1)
			case pairing.ErrCodeOwnerAuthLocked:
				lockedCount.Add(1)
			default:
				t.Errorf("unexpected error code under concurrent lockout: status=%d code=%q body=%s", rec.Code, code, rec.Body.String())
			}
		}()
	}
	close(startCh)
	wg.Wait()

	// Attempts 1 and 2 return invalid_pin; attempt 3 through 10 return locked.
	if invalidCount.Load() != 2 || lockedCount.Load() != workers-2 {
		t.Fatalf("concurrent lockout counts: invalid=%d locked=%d, want invalid=2 locked=%d",
			invalidCount.Load(), lockedCount.Load(), workers-2)
	}
}

func TestPlanAOwnerAuthLocalParentCancelVsTimeout(t *testing.T) {
	th := newPlanATestHarness(t, "admin-secret-tok")
	th.srv.SetOwnerAuthTimeout(5 * time.Second)

	started := make(chan struct{})
	done := make(chan struct{})
	th.srv.SetOwnerAuthVerifier(func(ctx context.Context, _ string) error {
		close(started)
		<-ctx.Done()
		close(done)
		return ctx.Err()
	})

	reqCtx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodPost, "/api/vault/export", strings.NewReader(`{"format":"cxf"}`)).WithContext(reqCtx)
	req.Host, req.RemoteAddr = "127.0.0.1:3789", "127.0.0.1:50001"
	req.Header.Set("Authorization", "Bearer "+th.adminToken)
	req.Header.Set("Content-Type", "application/json")

	rec := httptest.NewRecorder()
	served := make(chan struct{})
	go func() {
		defer close(served)
		th.srv.srv.Handler.ServeHTTP(rec, req)
	}()

	<-started
	cancel()
	<-done
	<-served

	if rec.Code != http.StatusForbidden {
		t.Fatalf("parent cancel: status=%d body=%s", rec.Code, rec.Body.String())
	}
	if code, _ := decodeErrorCode(t, rec); code != pairing.ErrCodeOwnerAuthCancelled {
		t.Fatalf("parent cancel: code=%q want %q", code, pairing.ErrCodeOwnerAuthCancelled)
	}
}
