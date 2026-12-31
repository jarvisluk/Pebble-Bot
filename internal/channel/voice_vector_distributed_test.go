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
)

func newNamedPeerTestHTTPServer(t *testing.T, hostID string, peers []config.SyncPeerConfig) (*httptest.Server, *HTTPServer, *hub.Hub) {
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
