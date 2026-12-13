package config

import "testing"

func TestPortableMemoryEmbeddingSeparatesGlobalAndDeviceLocalFields(t *testing.T) {
	srcCfg := &HubConfig{
		Memory: &MemoryConfig{
			Embedding: &MemoryEmbedConfig{
				Enabled:        true,
				Provider:       MemoryEmbedProviderLocal,
				LocalModel:     "embeddinggemma-300m",
				IdleTimeoutSec: 1800,
				MirrorURL:      "https://predator-mirror.example",
				APIKey:         "secret-a",
				UpdatedAt:      "2026-12-13T10:00:00.000000000Z",
			},
		},
	}

	bundle := ExportPortable(srcCfg, "predator")
	if bundle.Memory == nil || bundle.Memory.Embedding == nil {
		t.Fatalf("expected exported portable memory embedding")
	}
	if bundle.Memory.Embedding.IdleTimeoutSec != 0 {
		t.Fatalf("expected portable export to omit device-local idleTimeoutSec, got %d", bundle.Memory.Embedding.IdleTimeoutSec)
	}
	if bundle.Memory.Embedding.MirrorURL != "" {
		t.Fatalf("expected portable export to omit device-local mirrorUrl, got %q", bundle.Memory.Embedding.MirrorURL)
	}
	if bundle.Memory.Embedding.APIKey != "" {
		t.Fatalf("expected portable export to omit apiKey")
	}

	dstCfg := &HubConfig{
		Memory: &MemoryConfig{
			Embedding: &MemoryEmbedConfig{
				Enabled:        false,
				Provider:       MemoryEmbedProviderLocal,
				LocalModel:     "qwen3-embedding-0.6b",
				IdleTimeoutSec: 60,
				MirrorURL:      "https://macbook-mirror.example",
				APIKey:         "secret-b",
				UpdatedAt:      "2026-12-13T09:00:00.000000000Z",
			},
		},
	}

	changed, _, _, err := ApplyPortable(dstCfg, bundle)
	if err != nil {
		t.Fatalf("ApplyPortable: %v", err)
	}
	if !changed {
		t.Fatalf("expected portable memory embedding update to apply")
	}
	emb := dstCfg.Memory.Embedding
	if !emb.Enabled || emb.Provider != MemoryEmbedProviderLocal || emb.LocalModel != "embeddinggemma-300m" {
		t.Fatalf("unexpected cluster embedding policy after apply: %+v", emb)
	}
	if emb.IdleTimeoutSec != 60 || emb.MirrorURL != "https://macbook-mirror.example" || emb.APIKey != "secret-b" {
		t.Fatalf("expected device-local fields preserved, got idle=%d mirror=%q key=%q", emb.IdleTimeoutSec, emb.MirrorURL, emb.APIKey)
	}

	staleBundle := ExportPortable(&HubConfig{
		Memory: &MemoryConfig{
			Embedding: &MemoryEmbedConfig{
				Enabled:    false,
				Provider:   MemoryEmbedProviderLocal,
				LocalModel: "qwen3-embedding-0.6b",
				UpdatedAt:  "2026-12-13T08:00:00.000000000Z",
			},
		},
	}, "old-peer")
	changed, _, _, err = ApplyPortable(dstCfg, staleBundle)
	if err != nil {
		t.Fatalf("ApplyPortable stale: %v", err)
	}
	if changed {
		t.Fatalf("expected stale remote embedding policy not to overwrite newer local policy")
	}
	if !dstCfg.Memory.Embedding.Enabled || dstCfg.Memory.Embedding.LocalModel != "embeddinggemma-300m" {
		t.Fatalf("expected newer cluster policy kept, got %+v", dstCfg.Memory.Embedding)
	}
}
