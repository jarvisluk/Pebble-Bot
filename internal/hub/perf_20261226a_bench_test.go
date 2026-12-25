package hub

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
)

func benchPrefixHashOld(a, b, c, d string) string {
	sum := sha256.Sum256([]byte(a + "\x00" + b + "\x00" + c + "\x00" + d))
	return hex.EncodeToString(sum[:8])
}

func BenchmarkContextReceiptPrefixHash(b *testing.B) {
	harnessName := "claude"
	agentsDigest := "abcdef0123456789"
	memSnap := strings.Repeat("memory item line with context\n", 400)
	projCtx := strings.Repeat("project context line with paths\n", 400)

	b.Run("LegacyConcat", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = benchPrefixHashOld(harnessName, agentsDigest, memSnap, projCtx)
		}
	})
	b.Run("StreamingSHA256", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = computeContextPrefixHash(harnessName, agentsDigest, memSnap, projCtx)
		}
	})
}

func BenchmarkContextReceiptMarshal(b *testing.B) {
	hitRate := 0.85
	b.Run("MapStringAny", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			m := map[string]any{
				"agentsDigest":              "abcdef0123456789",
				"agentsInstructionsChanged": false,
				"projectsDelta":             true,
				"focusedProject":            true,
				"terminal":                  false,
				"contextTokens":             18400,
				"firstStepContextTokens":    17200,
				"prefixHashCarriedForward":  true,
				"privateSession":            false,
				"memorySnapshot":            true,
				"memSnapshotBytes":          12000,
				"receipts":                  true,
				"tasks":                     true,
				"semanticRecall":            false,
				"sysAppendBytes":            4096,
				"toolSchemaEstTokens":       1200,
				"loadedSkillsCount":         3,
				"cacheReadTokens":           15000,
				"cacheWriteTokens":          2200,
				"turnIdleSec":               45,
				"passiveRecorded":           true,
				"passiveSkipReason":         "",
				"rotateDecision":            "stay",
				"cacheHitRate":              hitRate,
			}
			_, _ = json.Marshal(m)
		}
	})
	b.Run("TypedStruct", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			v := sessionContextReceiptMeta{
				AgentsDigest:              "abcdef0123456789",
				AgentsInstructionsChanged: false,
				ProjectsDelta:             true,
				FocusedProject:            true,
				Terminal:                  false,
				ContextTokens:             18400,
				FirstStepContextTokens:    17200,
				PrefixHashCarriedForward:  true,
				PrivateSession:            false,
				MemorySnapshot:            true,
				MemSnapshotBytes:          12000,
				Receipts:                  true,
				Tasks:                     true,
				SemanticRecall:            false,
				SysAppendBytes:            4096,
				ToolSchemaEstTokens:       1200,
				LoadedSkillsCount:         3,
				CacheReadTokens:           15000,
				CacheWriteTokens:          2200,
				TurnIdleSec:               45,
				PassiveRecorded:           true,
				PassiveSkipReason:         "",
				RotateDecision:            "stay",
				CacheHitRate:              &hitRate,
			}
			_, _ = json.Marshal(v)
		}
	})
}
