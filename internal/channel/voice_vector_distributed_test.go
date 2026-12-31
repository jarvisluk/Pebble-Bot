package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/memory"
	"bot-hub/internal/state"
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
	"sync/atomic"
	"testing"
	"time"
)

func newNamedPeerTestHTTPServerDir(t *testing.T, hostID string, peers []config.SyncPeerConfig) (*httptest.Server, *HTTPServer, *hub.Hub, string) {
	t.Helper()
	dir := t.TempDir()
	ws := filepath.Join(dir, "ws")
	tbMust(t, os.MkdirAll(ws, 0o755))
	cfgPath := filepath.Join(dir, "bots.json")
	rawCfg := `{"defaultHarness":"opencode","bots":[{"id":"b1","name":"BotOne","workspace":"` + ws + `","harness":"opencode"}]}`
	tbMust(t, os.WriteFile(cfgPath, []byte(rawCfg), 0o600))
	st, err := state.NewStore(filepath.Join(dir, "state.db"))
	tbMust(t, err)
	tbMust(t, st.SetMeta("sync_host_id", hostID))
	t.Cleanup(func() { _ = st.Close() })

	cfg := &config.HubConfig{
		ConfigPath:     cfgPath,
		ProjectRoot:    dir,
		DefaultHarness: "opencode",
		Node:           &config.NodeConfig{ID: hostID, Name: hostID},
		HTTP:           config.HTTPConfig{Host: "127.0.0.1", Port: 0, APIToken: "admin-tok"},
		Sync:           &config.SyncConfig{Peers: peers},
		Bots:           []config.BotConfig{{ID: "b1", Name: "BotOne", Workspace: ws, Harness: "opencode"}},
	}
	reg := harness.NewDefaultRegistry(cfg)
	h := hub.New(cfg, st, nil, reg)
	t.Cleanup(func() { h.Close() })
	srv := NewHTTPServer(h, cfg.HTTP)
	ts := httptest.NewServer(srv.srv.Handler)
	t.Cleanup(func() {
		ts.Close()
		_ = srv.Shutdown(context.Background())
	})
	return ts, srv, h, dir
}

func newNamedPeerTestHTTPServer(t *testing.T, hostID string, peers []config.SyncPeerConfig) (*httptest.Server, *HTTPServer, *hub.Hub) {
	t.Helper()
	ts, srv, h, _ := newNamedPeerTestHTTPServerDir(t, hostID, peers)
	return ts, srv, h
}

func TestDistributedVoiceASRLoopbackMeshForwardAndOfflineFallback(t *testing.T) {
	t.Parallel()
	var (
		mu        sync.Mutex
		gotPrompt string
		gotLang   string
		hits      int
	)
	localSelfHostedASR := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseMultipartForm(4 << 20)
		if f, _, err := r.FormFile("file"); err == nil {
			_, _ = io.Copy(io.Discard, f)
			_ = f.Close()
		}
		mu.Lock()
		hits++
		gotPrompt = r.FormValue("prompt")
		gotLang = r.FormValue("language")
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text":"Forwarded to primary host loopback ASR"}`))
	}))
	defer localSelfHostedASR.Close()

	// Host A owns the loopback ASR service.
	tsA, _, hubA := newNamedPeerTestHTTPServer(t, "host-a", nil)

	// Host B peers with Host A.
	tsB, srvB, hubB := newNamedPeerTestHTTPServer(t, "host-b", []config.SyncPeerConfig{
		{ID: "host-a", Label: "Host A", URL: tsA.URL, Token: "admin-tok", Priority: 1},
	})

	doJSON := func(base, method, path string, body any) *http.Response {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			tbMust(t, json.NewEncoder(&buf).Encode(body))
		}
		req := tbVal(http.NewRequest(method, base+path, &buf))(t)
		req.Header.Set("Authorization", "Bearer admin-tok")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		return tbVal(http.DefaultClient.Do(req))(t)
	}

	// 1. Configure Host A with loopback custom ASR + global voicePrefs.
	resp := doJSON(tsA.URL, http.MethodPatch, "/api/settings", map[string]any{
		"voiceAsr": map[string]any{
			"provider": "custom",
			"baseUrl":  localSelfHostedASR.URL,
			"model":    "whisper-local-custom",
		},
		"voicePrefs": map[string]any{
			"language":         "zh",
			"polishEnabled":    true,
			"customVocabulary": []string{"Pebble", "Tailcat"},
		},
	})
	resp.Body.Close()
	tbFailIf(t, resp.StatusCode != http.StatusOK, "Host A PATCH /api/settings status=%d", resp.StatusCode)

	// 2. Portable sync Host A -> Host B MUST strip 127.0.0.1 and set ownerHostId="host-a".
	bundle := hubA.ExportPortableBundle("host-a")
	tbFailIf(t, bundle.VoiceASR == nil || bundle.VoiceASR.BaseURL != "", "loopback BaseURL leaked in portable export: %+v", bundle.VoiceASR)
	tbFailIf(t, bundle.VoiceASR.OwnerHostID != "host-a", "expected ownerHostId=host-a, got %q", bundle.VoiceASR.OwnerHostID)
	tbFailIf(t, bundle.VoicePrefs == nil || bundle.VoicePrefs.Language != "zh" || len(bundle.VoicePrefs.CustomVocabulary) != 2, "expected voicePrefs exported, got %+v", bundle.VoicePrefs)

	changed, _, _, _, err := hubB.ApplyPortableBundle(bundle)
	tbMust(t, err)
	tbFailIf(t, !changed, "expected Host B to apply portable bundle")

	// Register Host A as online peer capability on Host B (simulating fleet probe).
	hubB.SetDeviceMeshCapability("host-a", execplane.PeerCapability{
		PeerID:         "host-a",
		Name:           "Host A",
		Online:         true,
		PriorityTier:   execplane.PriorityPrimary,
		PriorityWeight: 150,
		HasDiscreteGPU: true,
		GPUName:        "RTX 4090",
		ComputeScore:   1500,
		HasASR:         true,
		ASRModels:      []string{"whisper-local-custom"},
	})

	// 3. Check Host B GET /api/settings shows synced voicePrefs + routed host-a (without localhost URL).
	{
		rGet := doJSON(tsB.URL, http.MethodGet, "/api/settings", nil)
		defer rGet.Body.Close()
		var settingsResp struct {
			VoiceASR   hub.RedactedVoiceASRConfig   `json:"voiceAsr"`
			VoicePrefs hub.RedactedVoicePrefsConfig `json:"voicePrefs"`
		}
		tbMust(t, json.NewDecoder(rGet.Body).Decode(&settingsResp))
		tbFailIf(t, settingsResp.VoiceASR.BaseURL != "", "Host B must never hold raw localhost URL, got %q", settingsResp.VoiceASR.BaseURL)
		tbFailIf(t, settingsResp.VoiceASR.OwnerHostID != "host-a", "expected Host B ownerHostId=host-a, got %q", settingsResp.VoiceASR.OwnerHostID)
		tbFailIf(t, !settingsResp.VoiceASR.Available || settingsResp.VoiceASR.RoutePeerID != "host-a", "expected Host B route via host-a, got %+v", settingsResp.VoiceASR)
		tbFailIf(t, settingsResp.VoicePrefs.Language != "zh" || len(settingsResp.VoicePrefs.CustomVocabulary) != 2, "expected synced voicePrefs on Host B, got %+v", settingsResp.VoicePrefs)
	}

	// 4. Client posts audio to Host B -> Mesh-forwarded to Host A -> succeeds & receives global voicePrefs!
	{
		body, ct := buildMultipartTranscribeBody(t, []byte("RIFF0000WAVEdata"), "dictate.wav", map[string]string{
			"hotwords": "BotOne",
		})
		req := tbVal(http.NewRequest(http.MethodPost, tsB.URL+"/api/voice/transcribe", body))(t)
		req.Header.Set("Authorization", "Bearer admin-tok")
		req.Header.Set("Content-Type", ct)
		rTr := tbVal(http.DefaultClient.Do(req))(t)
		defer rTr.Body.Close()
		tbFailIf(t, rTr.StatusCode != http.StatusOK, "expected Mesh-forwarded transcribe 200, got %d", rTr.StatusCode)
		var out hub.VoiceTranscribeResult
		tbMust(t, json.NewDecoder(rTr.Body).Decode(&out))
		tbFailIf(t, out.Text != "Forwarded to primary host loopback ASR", "unexpected transcript: %q", out.Text)
		mu.Lock()
		hCount, pVal, lVal := hits, gotPrompt, gotLang
		mu.Unlock()
		tbFailIf(t, hCount != 1, "expected 1 hit on Host A loopback ASR, got %d", hCount)
		tbFailIf(t, lVal != "zh", "expected synced language zh merged, got %q", lVal)
		tbFailIf(t, !strings.Contains(pVal, "Pebble") || !strings.Contains(pVal, "Tailcat") || !strings.Contains(pVal, "BotOne"), "expected merged global+request hotwords, got %q", pVal)
	}

	// 5. Remote control Host A's local ASR status & localAsrPrefs from Host B via ?peerId=host-a!
	{
		rAsr := doJSON(tsB.URL, http.MethodGet, "/api/voice/local-asr?peerId=host-a", nil)
		defer rAsr.Body.Close()
		tbFailIf(t, rAsr.StatusCode != http.StatusOK, "remote GET /api/voice/local-asr?peerId=host-a expected 200, got %d", rAsr.StatusCode)
		var st hub.LocalASRStatus
		tbMust(t, json.NewDecoder(rAsr.Body).Decode(&st))
		tbFailIf(t, len(st.Models) < 3, "expected curated local ASR catalog on remote host, got %d", len(st.Models))

		rPatch := doJSON(tsB.URL, http.MethodPatch, "/api/host/settings?peerId=host-a", map[string]any{
			"localAsrPrefs": map[string]any{"idleTimeoutSec": 420},
		})
		defer rPatch.Body.Close()
		tbFailIf(t, rPatch.StatusCode != http.StatusOK, "remote PATCH /api/host/settings?peerId=host-a expected 200, got %d", rPatch.StatusCode)
		tbFailIf(t, hubA.VoiceASRConfig().IdleTimeoutSec != 420, "expected Host A idleTimeoutSec=420, got %d", hubA.VoiceASRConfig().IdleTimeoutSec)
	}

	// 6. When Host A goes offline -> Host B returns 503 voice_asr_host_offline (client degrades seamlessly).
	hubB.SetDeviceMeshCapability("host-a", execplane.PeerCapability{
		PeerID: "host-a",
		Name:   "Host A",
		Online: false,
	})
	_ = srvB
	{
		body, ct := buildMultipartTranscribeBody(t, []byte("RIFF0000WAVEdata"), "dictate.wav", nil)
		req := tbVal(http.NewRequest(http.MethodPost, tsB.URL+"/api/voice/transcribe", body))(t)
		req.Header.Set("Authorization", "Bearer admin-tok")
		req.Header.Set("Content-Type", ct)
		rOff := tbVal(http.DefaultClient.Do(req))(t)
		defer rOff.Body.Close()
		tbFailIf(t, rOff.StatusCode != http.StatusServiceUnavailable, "expected 503 when owner host offline, got %d", rOff.StatusCode)
		var errResp map[string]string
		tbMust(t, json.NewDecoder(rOff.Body).Decode(&errResp))
		tbFailIf(t, errResp["code"] != "voice_asr_host_offline", "expected code=voice_asr_host_offline, got %+v", errResp)
	}
}

func TestMeshVectorLookupHeterogeneousLegacyPeerCooldown(t *testing.T) {
	t.Parallel()
	var legacyHits atomic.Int32
	legacyPeer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		legacyHits.Add(1)
		http.NotFound(w, r)
	}))
	defer legacyPeer.Close()

	_, srv, _ := newNamedPeerTestHTTPServer(t, "new-host", []config.SyncPeerConfig{
		{ID: "legacy-host", Label: "Legacy", URL: legacyPeer.URL, Token: "admin-tok", Priority: 2},
	})
	cache := newHTTPMeshVectorCache(srv)
	for round := 1; round <= 4; round++ {
		hits, err := cache.LookupMemoryVectors(context.Background(), memory.DefaultLocalEmbedModelID, []string{"abc123"})
		tbMust(t, err)
		tbFailIf(t, len(hits) != 0, "expected 0 hits from legacy 404 peer")
	}
	// Must only hit the legacy 404 peer ONCE; rounds 2..4 skip via cooldown!
	tbFailIf(t, legacyHits.Load() != 1, "expected 1 hit on legacy 404 peer across 4 rounds, got %d", legacyHits.Load())
}

func TestDistributedVoiceASRTestEndpointNonOwnerMeshForward(t *testing.T) {
	t.Parallel()
	var (
		muA       sync.Mutex
		hitsA     int
		gotModelA string
		gotAuthA  string
	)
	ownerASR := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseMultipartForm(4 << 20)
		if f, _, err := r.FormFile("file"); err == nil {
			_, _ = io.Copy(io.Discard, f)
			_ = f.Close()
		}
		muA.Lock()
		hitsA++
		gotModelA = r.FormValue("model")
		gotAuthA = r.Header.Get("Authorization")
		muA.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text":"owner ok"}`))
	}))
	defer ownerASR.Close()

	var (
		muAlt       sync.Mutex
		hitsAlt     int
		gotModelAlt string
		gotAuthAlt  string
	)
	altASR := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseMultipartForm(4 << 20)
		if f, _, err := r.FormFile("file"); err == nil {
			_, _ = io.Copy(io.Discard, f)
			_ = f.Close()
		}
		muAlt.Lock()
		hitsAlt++
		gotModelAlt = r.FormValue("model")
		gotAuthAlt = r.Header.Get("Authorization")
		muAlt.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text":"alt ok"}`))
	}))
	defer altASR.Close()

	tsA, _, hubA := newNamedPeerTestHTTPServer(t, "host-a", nil)
	tsB, _, hubB := newNamedPeerTestHTTPServer(t, "host-b", []config.SyncPeerConfig{
		{ID: "host-a", Label: "Host A", URL: tsA.URL, Token: "admin-tok", Priority: 1},
	})

	doJSON := func(base, method, path string, body any) *http.Response {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			tbMust(t, json.NewEncoder(&buf).Encode(body))
		}
		req := tbVal(http.NewRequest(method, base+path, &buf))(t)
		req.Header.Set("Authorization", "Bearer admin-tok")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		return tbVal(http.DefaultClient.Do(req))(t)
	}

	// Configure Host A with loopback custom ASR + API key, then sync portable bundle to Host B.
	{
		resp := doJSON(tsA.URL, http.MethodPatch, "/api/settings", map[string]any{
			"voiceAsr": map[string]any{
				"provider": "custom",
				"baseUrl":  ownerASR.URL,
				"model":    "whisper-local-custom",
				"apiKey":   "sk-owner-saved",
			},
		})
		resp.Body.Close()
		tbFailIf(t, resp.StatusCode != http.StatusOK, "Host A PATCH /api/settings status=%d", resp.StatusCode)
	}
	bundle := hubA.ExportPortableBundle("host-a")
	tbFailIf(t, bundle.VoiceASR == nil || bundle.VoiceASR.BaseURL != "" || bundle.VoiceASR.OwnerHostID != "host-a", "unexpected portable bundle: %+v", bundle.VoiceASR)
	changed, _, _, _, err := hubB.ApplyPortableBundle(bundle)
	tbMust(t, err)
	tbFailIf(t, !changed, "expected Host B to apply portable bundle")

	hubB.SetDeviceMeshCapability("host-a", execplane.PeerCapability{
		PeerID:         "host-a",
		Name:           "Host A",
		Online:         true,
		PriorityTier:   execplane.PriorityPrimary,
		PriorityWeight: 150,
		HasDiscreteGPU: true,
		ComputeScore:   1500,
		HasASR:         true,
		ASRModels:      []string{"whisper-local-custom"},
	})

	// 1. Empty JSON body `{}` on non-owner Host B forwards to Host A.
	{
		resp := doJSON(tsB.URL, http.MethodPost, "/api/settings/voice-asr/test", map[string]any{})
		defer resp.Body.Close()
		tbFailIf(t, resp.StatusCode != http.StatusOK, "empty body test status=%d", resp.StatusCode)
		var out hub.VoiceASRTestResult
		tbMust(t, json.NewDecoder(resp.Body).Decode(&out))
		tbFailIf(t, !out.OK || out.Model != "whisper-local-custom", "expected OK from Host A, got %+v", out)
		muA.Lock()
		tbFailIf(t, hitsA != 1 || gotModelA != "whisper-local-custom" || gotAuthA != "Bearer sk-owner-saved",
			"unexpected owner hit #1: hits=%d model=%q auth=%q", hitsA, gotModelA, gotAuthA)
		muA.Unlock()
	}

	// 2. Non-owner Host B submits full UI form payload with empty baseUrl="" -> forwards to Host A preserving Host A's loopback URL.
	{
		resp := doJSON(tsB.URL, http.MethodPost, "/api/settings/voice-asr/test", map[string]any{
			"provider":      "custom",
			"localModel":    "whisper-large-v3-turbo-q5",
			"preferredHost": "",
			"baseUrl":       "",
			"model":         "whisper-local-custom",
		})
		defer resp.Body.Close()
		tbFailIf(t, resp.StatusCode != http.StatusOK, "empty baseUrl patch status=%d", resp.StatusCode)
		var out hub.VoiceASRTestResult
		tbMust(t, json.NewDecoder(resp.Body).Decode(&out))
		tbFailIf(t, !out.OK || out.Model != "whisper-local-custom", "expected OK on empty baseUrl patch, got %+v", out)
		muA.Lock()
		tbFailIf(t, hitsA != 2 || gotModelA != "whisper-local-custom" || gotAuthA != "Bearer sk-owner-saved",
			"unexpected owner hit #2: hits=%d model=%q auth=%q", hitsA, gotModelA, gotAuthA)
		muA.Unlock()
	}

	// 3. Non-owner Host B modifies model + apiKey while keeping baseUrl="" -> forwards overrides to Host A without wiping Host A's loopback URL or mutating saved config.
	{
		resp := doJSON(tsB.URL, http.MethodPost, "/api/settings/voice-asr/test", map[string]any{
			"provider": "custom",
			"baseUrl":  "",
			"model":    "whisper-v3-draft",
			"apiKey":   "sk-draft-override",
		})
		defer resp.Body.Close()
		tbFailIf(t, resp.StatusCode != http.StatusOK, "draft override test status=%d", resp.StatusCode)
		var out hub.VoiceASRTestResult
		tbMust(t, json.NewDecoder(resp.Body).Decode(&out))
		tbFailIf(t, !out.OK || out.Model != "whisper-v3-draft", "expected OK with draft model, got %+v", out)
		muA.Lock()
		tbFailIf(t, hitsA != 3 || gotModelA != "whisper-v3-draft" || gotAuthA != "Bearer sk-draft-override",
			"unexpected owner hit #3: hits=%d model=%q auth=%q", hitsA, gotModelA, gotAuthA)
		muA.Unlock()
		tbFailIf(t, hubA.VoiceASRConfig().Model != "whisper-local-custom", "test must not mutate Host A saved model: %+v", hubA.VoiceASRConfig())
	}

	// 4. Non-owner Host B omits baseUrl completely and sets clearApiKey=true -> forwards to Host A with no Authorization header.
	{
		resp := doJSON(tsB.URL, http.MethodPost, "/api/settings/voice-asr/test", map[string]any{
			"model":       "whisper-nokey",
			"clearApiKey": true,
		})
		defer resp.Body.Close()
		tbFailIf(t, resp.StatusCode != http.StatusOK, "omitted baseUrl clearApiKey test status=%d", resp.StatusCode)
		var out hub.VoiceASRTestResult
		tbMust(t, json.NewDecoder(resp.Body).Decode(&out))
		tbFailIf(t, !out.OK || out.Model != "whisper-nokey", "expected OK on omitted baseUrl + clearApiKey, got %+v", out)
		muA.Lock()
		tbFailIf(t, hitsA != 4 || gotModelA != "whisper-nokey" || gotAuthA != "",
			"unexpected owner hit #4: hits=%d model=%q auth=%q", hitsA, gotModelA, gotAuthA)
		muA.Unlock()
	}

	// 5. Non-owner Host B supplies an explicit NEW baseUrl -> tests locally on Host B against altASR without forwarding to Host A.
	{
		resp := doJSON(tsB.URL, http.MethodPost, "/api/settings/voice-asr/test", map[string]any{
			"provider": "custom",
			"baseUrl":  altASR.URL,
			"model":    "alt-direct-model",
			"apiKey":   "sk-alt-direct",
		})
		defer resp.Body.Close()
		tbFailIf(t, resp.StatusCode != http.StatusOK, "explicit baseUrl test status=%d", resp.StatusCode)
		var out hub.VoiceASRTestResult
		tbMust(t, json.NewDecoder(resp.Body).Decode(&out))
		tbFailIf(t, !out.OK || out.Model != "alt-direct-model", "expected OK against altASR, got %+v", out)
		muA.Lock()
		aCount := hitsA
		muA.Unlock()
		tbFailIf(t, aCount != 4, "explicit baseUrl must NOT forward to Host A (hitsA=%d)", aCount)
		muAlt.Lock()
		tbFailIf(t, hitsAlt != 1 || gotModelAlt != "alt-direct-model" || gotAuthAlt != "Bearer sk-alt-direct",
			"unexpected altASR hit: hits=%d model=%q auth=%q", hitsAlt, gotModelAlt, gotAuthAlt)
		muAlt.Unlock()
	}

	// 6. Env ref in patch is rejected locally without forwarding to Host A.
	{
		resp := doJSON(tsB.URL, http.MethodPost, "/api/settings/voice-asr/test", map[string]any{
			"provider": "custom",
			"baseUrl":  "",
			"apiKey":   "${SHOULD_NOT_FORWARD}",
		})
		defer resp.Body.Close()
		tbFailIf(t, resp.StatusCode != http.StatusOK, "env ref test status=%d", resp.StatusCode)
		var out hub.VoiceASRTestResult
		tbMust(t, json.NewDecoder(resp.Body).Decode(&out))
		tbFailIf(t, out.OK || !strings.Contains(out.Error, "${VAR}"), "expected env ref error, got %+v", out)
		muA.Lock()
		aCount := hitsA
		muA.Unlock()
		tbFailIf(t, aCount != 4, "invalid env ref patch must NOT forward to Host A (hitsA=%d)", aCount)
	}

	// 7. When owner Host A goes offline, non-owner Host B patch with empty baseUrl returns ErrVoiceASRHostOffline.
	hubB.SetDeviceMeshCapability("host-a", execplane.PeerCapability{
		PeerID: "host-a",
		Name:   "Host A",
		Online: false,
	})
	{
		resp := doJSON(tsB.URL, http.MethodPost, "/api/settings/voice-asr/test", map[string]any{
			"provider": "custom",
			"baseUrl":  "",
			"model":    "whisper-v3-draft",
		})
		defer resp.Body.Close()
		tbFailIf(t, resp.StatusCode != http.StatusOK, "offline owner test status=%d", resp.StatusCode)
		var out hub.VoiceASRTestResult
		tbMust(t, json.NewDecoder(resp.Body).Decode(&out))
		tbFailIf(t, out.OK || out.Error != hub.ErrVoiceASRHostOffline.Error(), "expected host offline error, got %+v", out)
	}

	// 8. Saving model edit on non-owner Host B with baseUrl="" preserves ownerHostId="host-a", while explicit clear removes it.
	{
		patchResp := doJSON(tsB.URL, http.MethodPatch, "/api/settings", map[string]any{
			"voiceAsr": map[string]any{
				"provider": "custom",
				"baseUrl":  "",
				"model":    "whisper-edited-from-b",
			},
		})
		patchResp.Body.Close()
		tbFailIf(t, patchResp.StatusCode != http.StatusOK, "non-owner PATCH status=%d", patchResp.StatusCode)
		cfgB := hubB.VoiceASRConfig()
		tbFailIf(t, cfgB.OwnerHostID != "host-a" || cfgB.Model != "whisper-edited-from-b" || !cfgB.Configured,
			"expected non-owner save with empty baseUrl to preserve ownerHostId=host-a, got %+v", cfgB)

		clearResp := doJSON(tsB.URL, http.MethodPatch, "/api/settings", map[string]any{
			"voiceAsr": map[string]any{
				"provider":    "custom",
				"baseUrl":     "",
				"model":       "",
				"clearApiKey": true,
			},
		})
		clearResp.Body.Close()
		tbFailIf(t, clearResp.StatusCode != http.StatusOK, "non-owner clear PATCH status=%d", clearResp.StatusCode)
		cfgBCleared := hubB.VoiceASRConfig()
		tbFailIf(t, cfgBCleared.OwnerHostID != "" || cfgBCleared.Configured,
			"expected explicit clear on non-owner to clear ownerHostId, got %+v", cfgBCleared)
	}
}

func TestDistributedVoiceASROfflineAndTimeoutFailoverToBackupPeer(t *testing.T) {
	t.Parallel()

	// Primary owner host ("mac-mini") has a custom loopback ASR that can hang to simulate sleep/timeout.
	hangRelease := make(chan struct{})
	var primaryHits atomic.Int32
	hangingPrimaryASR := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryHits.Add(1)
		select {
		case <-r.Context().Done():
		case <-hangRelease:
		}
	}))
	defer hangingPrimaryASR.Close()
	defer close(hangRelease)

	tsPrimary, _, hubPrimary := newNamedPeerTestHTTPServer(t, "mac-mini", nil)
	tsBackup, _, hubBackup, backupDir := newNamedPeerTestHTTPServerDir(t, "predator", nil)

	// Install a backup local Whisper model ("whisper-small-q5") on predator.
	backupModelPath := filepath.Join(backupDir, "local-asr", "models", "ggml-small-q5_0.bin")
	tbMust(t, os.MkdirAll(filepath.Dir(backupModelPath), 0o755))
	tbMust(t, os.WriteFile(backupModelPath, []byte("fake-whisper-small"), 0o600))
	var backupHits atomic.Int32
	hubBackup.SetLocalASRTranscribeHookForTesting(func(ctx context.Context, modelID string, req hub.VoiceTranscribeRequest) (*hub.VoiceTranscribeResult, error) {
		backupHits.Add(1)
		return &hub.VoiceTranscribeResult{
			Text:  "backup predator transcript",
			Model: modelID,
		}, nil
	})

	// Client-facing node ("mbp") peers with both mac-mini (primary) and predator (backup).
	tsClient, srvClient, hubClient := newNamedPeerTestHTTPServer(t, "mbp", []config.SyncPeerConfig{
		{ID: "mac-mini", Label: "Mac mini", URL: tsPrimary.URL, Token: "admin-tok", Priority: 1},
		{ID: "predator", Label: "Predator", URL: tsBackup.URL, Token: "admin-tok", Priority: 2},
	})
	// Keep failover timeout tight for fast deterministic race tests.
	srvClient.voiceASRFailoverTimeoutOverride = 150 * time.Millisecond
	srvClient.voiceASRForwardTimeoutOverride = 250 * time.Millisecond

	// Configure primary loopback custom ASR on mac-mini and sync portable bundle to both mbp & predator.
	prov := config.VoiceASRProviderCustom
	base := hangingPrimaryASR.URL
	mdl := "sensevoice-mac-mini"
	tbMust(t, hubPrimary.SetVoiceASRConfig(hub.VoiceASRConfigPatch{
		Provider: &prov,
		BaseURL:  &base,
		Model:    &mdl,
	}))
	bundle := hubPrimary.ExportPortableBundle("mac-mini")
	_, _, _, _, err := hubClient.ApplyPortableBundle(bundle)
	tbMust(t, err)
	_, _, _, _, err = hubBackup.ApplyPortableBundle(bundle)
	tbMust(t, err)

	// Scenario 1: mac-mini is OFFLINE, predator is ONLINE with local Whisper -> automatic failover!
	hubClient.SetDeviceMeshCapability("mac-mini", execplane.PeerCapability{
		PeerID: "mac-mini",
		Name:   "Mac mini",
		Online: false,
	})
	hubClient.SetDeviceMeshCapability("predator", execplane.PeerCapability{
		PeerID:         "predator",
		Name:           "Predator",
		Online:         true,
		PriorityTier:   execplane.PriorityPrimary,
		PriorityWeight: 120,
		ComputeScore:   1100,
		HasASR:         true,
		ASRModels:      []string{"whisper-small-q5"},
	})

	{
		cfgView := hubClient.VoiceASRConfig()
		tbFailIf(t, !cfgView.Available || cfgView.RoutePeerID != "predator",
			"expected client to route to online backup predator when mac-mini offline, got %+v", cfgView)

		body, ct := buildMultipartTranscribeBody(t, []byte("RIFF0000WAVEdata"), "dictate.wav", nil)
		req := tbVal(http.NewRequest(http.MethodPost, tsClient.URL+"/api/voice/transcribe", body))(t)
		req.Header.Set("Authorization", "Bearer admin-tok")
		req.Header.Set("Content-Type", ct)
		resp := tbVal(http.DefaultClient.Do(req))(t)
		defer resp.Body.Close()
		tbFailIf(t, resp.StatusCode != http.StatusOK, "expected 200 via backup predator, got %d", resp.StatusCode)
		var out hub.VoiceTranscribeResult
		tbMust(t, json.NewDecoder(resp.Body).Decode(&out))
		tbFailIf(t, out.Text != "backup predator transcript" || !out.FallbackUsed || out.RoutePeerID != "predator" || out.Model != "whisper-small-q5",
			"unexpected backup failover result: %+v", out)
		tbFailIf(t, backupHits.Load() != 1, "expected 1 hit on backup predator, got %d", backupHits.Load())
	}

	// Scenario 2: mac-mini appears ONLINE but HANGS / TIMES OUT -> fast failover to predator!
	hubClient.SetDeviceMeshCapability("mac-mini", execplane.PeerCapability{
		PeerID:         "mac-mini",
		Name:           "Mac mini",
		Online:         true,
		PriorityTier:   execplane.PriorityPrimary,
		PriorityWeight: 150,
		ComputeScore:   1500,
		HasASR:         true,
		ASRModels:      []string{"sensevoice-mac-mini"},
	})
	{
		body, ct := buildMultipartTranscribeBody(t, []byte("RIFF0000WAVEdata"), "dictate.wav", nil)
		req := tbVal(http.NewRequest(http.MethodPost, tsClient.URL+"/api/voice/transcribe", body))(t)
		req.Header.Set("Authorization", "Bearer admin-tok")
		req.Header.Set("Content-Type", ct)
		resp := tbVal(http.DefaultClient.Do(req))(t)
		defer resp.Body.Close()
		tbFailIf(t, resp.StatusCode != http.StatusOK, "expected 200 after primary timeout failover, got %d", resp.StatusCode)
		var out hub.VoiceTranscribeResult
		tbMust(t, json.NewDecoder(resp.Body).Decode(&out))
		tbFailIf(t, out.Text != "backup predator transcript" || !out.FallbackUsed || out.RoutePeerID != "predator",
			"unexpected timeout failover result: %+v", out)
		tbFailIf(t, primaryHits.Load() < 1, "expected hanging primary to be attempted first")
		tbFailIf(t, backupHits.Load() != 2, "expected 2nd hit on backup predator, got %d", backupHits.Load())
	}

	// Scenario 3: mac-mini HANGS and predator is OFFLINE -> returns 504 voice_asr_timeout!
	hubClient.SetDeviceMeshCapability("predator", execplane.PeerCapability{
		PeerID: "predator",
		Name:   "Predator",
		Online: false,
	})
	{
		body, ct := buildMultipartTranscribeBody(t, []byte("RIFF0000WAVEdata"), "dictate.wav", nil)
		req := tbVal(http.NewRequest(http.MethodPost, tsClient.URL+"/api/voice/transcribe", body))(t)
		req.Header.Set("Authorization", "Bearer admin-tok")
		req.Header.Set("Content-Type", ct)
		resp := tbVal(http.DefaultClient.Do(req))(t)
		defer resp.Body.Close()
		tbFailIf(t, resp.StatusCode != http.StatusGatewayTimeout, "expected 504 when sole primary times out, got %d", resp.StatusCode)
		var errResp map[string]string
		tbMust(t, json.NewDecoder(resp.Body).Decode(&errResp))
		tbFailIf(t, errResp["code"] != "voice_asr_timeout", "expected code=voice_asr_timeout, got %+v", errResp)
	}
}
