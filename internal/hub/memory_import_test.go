package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/memory"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMemoryImportMergeFallbackToAppend(t *testing.T) {
	ctx := context.Background()
	h, _ := newMemoryTestHub(t, &memoryCaptureHarness{}, nil)

	// Case 1: unconfigured background model -> fallback to append
	res, err := h.MemoryImportCommit(ctx, memory.PortableImportReq{
		Raw:      `[{"kind":"preference","title":"Editor","text":"Uses VS Code and Neovim"}]`,
		Source:   "chatgpt",
		Strategy: memory.PortableImportStrategyMerge,
		Scope:    memory.ScopeGlobal,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.FallbackUsed || res.StrategyUsed != memory.PortableImportStrategyAppend || res.Imported != 1 {
		t.Fatalf("expected unconfigured merge fallback to append with 1 imported, got %+v", res)
	}

	// Case 2: background model returns invalid JSON -> fallback to append
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"tiny","choices":[{"message":{"content":"Sorry I cannot parse this."}}]}`))
	}))
	defer badSrv.Close()

	h.lanesMu.Lock()
	h.cfg.BackgroundModel = &config.BackgroundModelConfig{
		Provider: config.BackgroundModelProviderOpenAI,
		BaseURL:  badSrv.URL,
		Model:    "tiny",
		APIKey:   "test-key",
	}
	h.lanesMu.Unlock()

	res2, err := h.MemoryImportCommit(ctx, memory.PortableImportReq{
		Raw:      `[{"kind":"fact","title":"Timezone","text":"Works in UTC+8"}]`,
		Source:   "claude",
		Strategy: memory.PortableImportStrategyMerge,
		Scope:    memory.ScopeGlobal,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res2.FallbackUsed || res2.StrategyUsed != memory.PortableImportStrategyAppend || res2.Imported != 1 {
		t.Fatalf("expected invalid-JSON merge fallback to append with 1 imported, got %+v", res2)
	}

	// Case 3: background model returns valid consolidated JSON -> merge succeeds
	goodSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"tiny","choices":[{"message":{"content":"[{\"kind\":\"preference\",\"title\":\"Coffee Preference\",\"text\":\"Prefers pour-over black coffee.\"}]"}}]}`))
	}))
	defer goodSrv.Close()

	h.lanesMu.Lock()
	h.cfg.BackgroundModel.BaseURL = goodSrv.URL
	h.lanesMu.Unlock()

	res3, err := h.MemoryImportCommit(ctx, memory.PortableImportReq{
		Raw:      `[{"kind":"preference","title":"Coffee","text":"Likes pour-over"},{"kind":"preference","title":"Black coffee","text":"No sugar in coffee"}]`,
		Source:   "gemini",
		Strategy: memory.PortableImportStrategyMerge,
		Scope:    memory.ScopeGlobal,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res3.FallbackUsed || res3.StrategyUsed != memory.PortableImportStrategyMerge || res3.Imported != 1 {
		t.Fatalf("expected merge success with 1 consolidated item, got %+v", res3)
	}
}
