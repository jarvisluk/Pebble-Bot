package hub

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestVoicePolishGoldenContract(t *testing.T) {
	t.Parallel()

	raw, err := os.ReadFile("../../testdata/voice/voice_polish_golden.json")
	if err != nil {
		t.Fatalf("read golden contract: %v", err)
	}

	var golden struct {
		SchemaVersion  int                        `json:"schemaVersion"`
		Configs        map[string]json.RawMessage `json:"configs"`
		PolishRequests map[string]json.RawMessage `json:"polishRequests"`
		PolishResults  map[string]json.RawMessage `json:"polishResults"`
	}
	if err := json.Unmarshal(raw, &golden); err != nil {
		t.Fatalf("unmarshal golden contract: %v", err)
	}
	if golden.SchemaVersion != 1 {
		t.Fatalf("expected schemaVersion=1, got %d", golden.SchemaVersion)
	}

	assertRoundTrip := func(t *testing.T, name string, src json.RawMessage, typed any) {
		t.Helper()
		var wantMap, gotMap map[string]any
		if err := json.Unmarshal(src, &wantMap); err != nil {
			t.Fatalf("%s: unmarshal src map: %v", name, err)
		}
		encoded, err := json.Marshal(typed)
		if err != nil {
			t.Fatalf("%s: marshal typed: %v", name, err)
		}
		if err := json.Unmarshal(encoded, &gotMap); err != nil {
			t.Fatalf("%s: unmarshal encoded map: %v", name, err)
		}
		if !reflect.DeepEqual(wantMap, gotMap) {
			t.Fatalf("%s: JSON round-trip mismatch\nwant: %v\ngot:  %v", name, wantMap, gotMap)
		}
	}

	wantConfigs := map[string]RedactedVoicePolishModelConfig{
		"unconfigured": {
			Provider:           "harness",
			Configured:         false,
			InheritsBackground: false,
		},
		"inherited": {
			Provider:           "harness",
			Configured:         false,
			InheritsBackground: true,
			EffectiveLabel:     "claude · haiku",
		},
		"dedicated_harness": {
			Provider:           "harness",
			Harness:            "codex",
			Model:              "gpt-5-mini",
			Configured:         true,
			InheritsBackground: false,
			EffectiveLabel:     "codex · gpt-5-mini",
		},
		"dedicated_openai": {
			Provider:           "openai",
			Model:              "qwen-turbo",
			BaseURL:            "https://dashscope.aliyuncs.com/compatible-mode/v1",
			HasAPIKey:          true,
			Configured:         true,
			InheritsBackground: false,
			EffectiveLabel:     "OpenAI API · qwen-turbo",
		},
		"dedicated_envref": {
			Provider:           "openai",
			Model:              "gpt-4o-mini",
			BaseURL:            "https://api.openai.com/v1",
			HasAPIKey:          true,
			APIKeyEnvRef:       "${VOICE_POLISH_KEY}",
			Configured:         true,
			InheritsBackground: false,
			EffectiveLabel:     "OpenAI API · gpt-4o-mini",
		},
	}
	if len(golden.Configs) != len(wantConfigs) {
		t.Fatalf("expected %d golden configs, got %d", len(wantConfigs), len(golden.Configs))
	}
	for name, msg := range golden.Configs {
		var got RedactedVoicePolishModelConfig
		if err := json.Unmarshal(msg, &got); err != nil {
			t.Fatalf("configs.%s: unmarshal: %v", name, err)
		}
		want, ok := wantConfigs[name]
		if !ok {
			t.Fatalf("unexpected golden config key %q", name)
		}
		if got != want {
			t.Fatalf("configs.%s mismatch:\nwant: %+v\ngot:  %+v", name, want, got)
		}
		assertRoundTrip(t, "configs."+name, msg, got)
	}

	wantRequests := map[string]VoicePolishRequest{
		"bilingual_hotwords": {
			Text:     "um 帮我看看 pebble hub 的 voice polish model 配置",
			Language: "zh-CN",
			Hotwords: []string{"Pebble Hub", "VoicePolishModel"},
		},
	}
	if len(golden.PolishRequests) != len(wantRequests) {
		t.Fatalf("expected %d golden polishRequests, got %d", len(wantRequests), len(golden.PolishRequests))
	}
	for name, msg := range golden.PolishRequests {
		var got VoicePolishRequest
		if err := json.Unmarshal(msg, &got); err != nil {
			t.Fatalf("polishRequests.%s: unmarshal: %v", name, err)
		}
		want, ok := wantRequests[name]
		if !ok {
			t.Fatalf("unexpected golden polishRequest key %q", name)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("polishRequests.%s mismatch:\nwant: %+v\ngot:  %+v", name, want, got)
		}
		assertRoundTrip(t, "polishRequests."+name, msg, got)
	}

	wantResults := map[string]VoicePolishResult{
		"changed": {
			Text:       "帮我看看 Pebble Hub 的 VoicePolishModel 配置。",
			RawText:    "um 帮我看看 pebble hub 的 voice polish model 配置",
			Changed:    true,
			Provider:   "openai",
			Model:      "qwen-turbo",
			DurationMs: 240,
		},
		"unchanged": {
			Text:       "Hello Pebble.",
			RawText:    "Hello Pebble.",
			Changed:    false,
			Provider:   "harness",
			Harness:    "claude",
			Model:      "haiku",
			DurationMs: 185,
		},
	}
	if len(golden.PolishResults) != len(wantResults) {
		t.Fatalf("expected %d golden polishResults, got %d", len(wantResults), len(golden.PolishResults))
	}
	for name, msg := range golden.PolishResults {
		var got VoicePolishResult
		if err := json.Unmarshal(msg, &got); err != nil {
			t.Fatalf("polishResults.%s: unmarshal: %v", name, err)
		}
		want, ok := wantResults[name]
		if !ok {
			t.Fatalf("unexpected golden polishResult key %q", name)
		}
		if got != want {
			t.Fatalf("polishResults.%s mismatch:\nwant: %+v\ngot:  %+v", name, want, got)
		}
		assertRoundTrip(t, "polishResults."+name, msg, got)
	}
}
