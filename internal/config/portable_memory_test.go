package config

import "testing"

func TestPortableMemoryEmbeddingSeparatesGlobalAndDeviceLocalFields(t *testing.T) {
	srcCfg := &HubConfig{Memory: &MemoryConfig{Embedding: &MemoryEmbedConfig{Enabled: true, Provider: MemoryEmbedProviderLocal, LocalModel: "embeddinggemma-300m", IdleTimeoutSec: 1800, MirrorURL: "https://predator-mirror.example", APIKey: "secret-a", UpdatedAt: "2026-12-13T10:00:00.000000000Z"}}}
	bundle := ExportPortable(srcCfg, "predator")
	tbFailIf(t, bundle.Memory == nil || bundle.Memory.Embedding == nil, "expected exported portable memory embedding")
	tbFailIf(t, bundle.Memory.Embedding.IdleTimeoutSec != 0, "expected portable export to omit device-local idleTimeoutSec, got %d", bundle.Memory.Embedding.IdleTimeoutSec)
	tbFailIf(t, bundle.Memory.Embedding.MirrorURL != "", "expected portable export to omit device-local mirrorUrl, got %q", bundle.Memory.Embedding.MirrorURL)
	tbFailIf(t, bundle.Memory.Embedding.APIKey != "", "expected portable export to omit apiKey")
	dstCfg := &HubConfig{Memory: &MemoryConfig{Embedding: &MemoryEmbedConfig{Enabled: false, Provider: MemoryEmbedProviderLocal, LocalModel: "qwen3-embedding-0.6b", IdleTimeoutSec: 60, MirrorURL: "https://macbook-mirror.example", APIKey: "secret-b", UpdatedAt: "2026-12-13T09:00:00.000000000Z"}}}
	changed, _, _, err := ApplyPortable(dstCfg, bundle)
	tbFailIf(t, err != nil, "ApplyPortable: %v", err)
	tbFailIf(t, !changed, "expected portable memory embedding update to apply")
	emb := dstCfg.Memory.Embedding
	tbFailIf(t, !emb.Enabled || emb.Provider != MemoryEmbedProviderLocal || emb.LocalModel != "embeddinggemma-300m", "unexpected cluster embedding policy after apply: %+v", emb)
	tbFailIf(t, emb.IdleTimeoutSec != 60 || emb.MirrorURL != "https://macbook-mirror.example" || emb.APIKey != "secret-b", "expected device-local fields preserved, got idle=%d mirror=%q key=%q", emb.IdleTimeoutSec, emb.MirrorURL, emb.APIKey)
	staleBundle := ExportPortable(&HubConfig{Memory: &MemoryConfig{Embedding: &MemoryEmbedConfig{Enabled: false, Provider: MemoryEmbedProviderLocal, LocalModel: "qwen3-embedding-0.6b", UpdatedAt: "2026-12-13T08:00:00.000000000Z"}}}, "old-peer")
	changed, _, _, err = ApplyPortable(dstCfg, staleBundle)
	tbFailIf(t, err != nil, "ApplyPortable stale: %v", err)
	tbFailIf(t, changed, "expected stale remote embedding policy not to overwrite newer local policy")
	tbFailIf(t, !dstCfg.Memory.Embedding.Enabled || dstCfg.Memory.Embedding.LocalModel != "embeddinggemma-300m", "expected newer cluster policy kept, got %+v", dstCfg.Memory.Embedding)
}
