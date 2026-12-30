package ai.pebble.android
import ai.pebble.android.data.HubJson; import ai.pebble.android.data.LocalEmbedActionResp; import ai.pebble.android.data.LocalEmbedModelInfo; import ai.pebble.android.data.LocalEmbedStatus; import ai.pebble.android.data.MemoryEmbeddingConfig; import ai.pebble.android.data.MemoryImportResp; import ai.pebble.android.data.MemoryIndexDoc; import ai.pebble.android.data.MemoryList; import ai.pebble.android.data.MemoryPatchResp; import ai.pebble.android.data.MemoryReindexResp; import ai.pebble.android.data.MemorySaveResp; import ai.pebble.android.data.MemoryStatusResp; import ai.pebble.android.data.SettingsData; import ai.pebble.android.ui.settings.MEMORY_KINDS; import ai.pebble.android.ui.settings.countMemoryLines; import ai.pebble.android.ui.settings.formatLocalEmbedModelSpecs; import ai.pebble.android.ui.settings.formatLocalEmbedProgress; import ai.pebble.android.ui.settings.localEmbedStageKey; import ai.pebble.android.ui.settings.parseMemoryTags; import ai.pebble.android.ui.settings.resolveEmbeddingMode; import org.junit.Assert.assertEquals; import org.junit.Assert.assertFalse; import org.junit.Assert.assertNotNull; import org.junit.Assert.assertNull; import org.junit.Assert.assertTrue; import org.junit.Test
class MemoryModelsTest {
    @Test fun decodesFullNativeMemoryListAndItems() {
        val raw = """
            {
              "backend": "pebble",
              "installed": true,
              "available": true,
              "magpie": {
                "installed": true,
                "hasLegacyItems": true,
                "legacyCount": 7,
                "injectedHarnesses": ["claude", "codex"]
              },
              "semantic": {
                "enabled": true,
                "modelReady": true,
                "indexReady": true,
                "active": true,
                "model": "text-embedding-3-small"
              },
              "counts": {
                "active": 12,
                "candidate": 3,
                "superseded": 1,
                "archived": 2
              },
              "items": [
                {
                  "id": "mem-1",
                  "path": "workspaces/_shared/memory/items/use-sqlite-mem1.md",
                  "scope": "global",
                  "kind": "decision",
                  "title": "Use SQLite FTS5",
                  "text": "Keep derived index in hub.db with unicode61 + trigram.",
                  "snippet": "Keep derived index...",
                  "why": "Zero CGO dependency",
                  "tags": ["arch", "sqlite"],
                  "status": "candidate",
                  "pin": true,
                  "confidence": 0.92,
                  "validFrom": "2026-11-27",
                  "sourceSession": "sess-9",
                  "sourceAuthor": "dream",
                  "origin": "memory",
                  "score": 1.42,
                  "createdAt": "2026-11-27T10:00:00Z",
                  "updatedAt": "2026-11-27T12:00:00Z"
                }
              ]
            }
        """.trimIndent()
        val list = HubJson.decodeFromString<MemoryList>(raw); assertEquals("pebble", list.backend); assertEquals(true, list.available); assertEquals(true, list.magpie?.installed); assertEquals(7, list.magpie?.legacyCount); assertEquals(listOf("claude", "codex"), list.magpie?.injectedHarnesses); assertEquals(12, list.counts?.active); assertEquals(3, list.counts?.candidate); assertEquals(1, list.counts?.superseded); assertEquals(2, list.counts?.archived); val item = list.items!!.single(); assertEquals("mem-1", item.id); assertEquals("decision", item.kind); assertEquals("Use SQLite FTS5", item.title); assertEquals("Zero CGO dependency", item.why); assertEquals("candidate", item.status); assertEquals(true, item.pin); assertEquals(0.92, item.confidence ?: 0.0, 0.001); assertEquals("dream", item.sourceAuthor)
    }
    @Test fun decodesIndexStatusSettingsAndMutationResponses() {
        val idx = HubJson.decodeFromString<MemoryIndexDoc>(
            """{"ok":true,"path":"_shared/memory/MEMORY.md","content":"# Index\n- item 1","lines":2,"maxLines":100}""",
        )
        assertEquals(true, idx.ok); assertEquals(2, idx.lines); assertEquals(100, idx.maxLines)
        val status = HubJson.decodeFromString<MemoryStatusResp>(
            """
            {
              "backend": "pebble",
              "docCount": 14,
              "chunkCount": 42,
              "config": {
                "enabled": true,
                "coexistence": "isolated",
                "snapshotMaxChars": 8000,
                "disableClaudeAutoMemory": true,
                "dream": {"enabled": true, "dailyAt": "04:30", "model": "gpt-4o-mini", "minNewMessages": 5},
                "embedding": {"enabled": false, "baseUrl": "https://api.openai.com/v1", "hasApiKey": true, "model": "text-embedding-3-small"}
              },
              "recentDreams": [
                {"botId": "coder", "date": "2026-11-27", "path": "coder/memory/dreams/2026-11-27.md", "summary": "Consolidated 3 decisions"}
              ]
            }
            """.trimIndent(),
        )
        assertEquals(14, status.docCount); assertEquals(42, status.chunkCount); assertEquals("isolated", status.config?.coexistence); assertEquals("04:30", status.config?.dream?.dailyAt); assertEquals(true, status.config?.embedding?.hasApiKey); assertEquals("Consolidated 3 decisions", status.recentDreams?.single()?.summary)
        val settings = HubJson.decodeFromString<SettingsData>(
            """{"defaultHarness":"claude","memory":{"coexistence":"auto","dream":{"enabled":false,"dailyAt":"02:00"}}}""",
        )
        assertEquals("auto", settings.memory?.coexistence); assertEquals(false, settings.memory?.dream?.enabled)
        val saveObj = HubJson.decodeFromString<MemorySaveResp>(
            """{"ok":true,"id":"m1","similarExisting":{"id":"m0","text":"dup"}}""",
        )
        val saveArr = HubJson.decodeFromString<MemorySaveResp>(
            """{"ok":true,"id":"m2","similarExisting":[{"id":"m0","text":"dup"}]}""",
        )
        assertNotNull(saveObj.similarExisting); assertNotNull(saveArr.similarExisting)
        val patch = HubJson.decodeFromString<MemoryPatchResp>("""{"ok":true,"item":{"id":"m1","status":"active","pin":true}}""")
        assertEquals("active", patch.item?.status); assertEquals(true, patch.item?.pin)
        val reindex = HubJson.decodeFromString<MemoryReindexResp>("""{"ok":true,"docsIndexed":10,"chunksIndexed":30}""")
        assertEquals(10, reindex.docsIndexed); assertEquals(30, reindex.chunksIndexed)
        val imp = HubJson.decodeFromString<MemoryImportResp>("""{"ok":true,"imported":5,"skipped":2}""")
        assertEquals(5, imp.imported); assertEquals(2, imp.skipped)
    }
    @Test fun memoryHelpersCountLinesParseTagsAndIncludeDecisionKind() {
        assertEquals(0, countMemoryLines("")); assertEquals(0, countMemoryLines("\n\n")); assertEquals(1, countMemoryLines("hello")); assertEquals(3, countMemoryLines("a\nb\nc\n")); assertEquals(listOf("arch", "db", "ops"), parseMemoryTags(" arch, db , , ops ")); assertTrue("decision" in MEMORY_KINDS); assertTrue("lesson" in MEMORY_KINDS); assertEquals(9, MEMORY_KINDS.size)
        val minimal = HubJson.decodeFromString<MemoryList>("""{"items":[]}""")
        assertNull(minimal.error); assertFalse(minimal.magpie?.installed == true)
    }
    @Test fun decodesLocalEmbedModelsStatusAndActions() {
        val statusRaw = """
            {
              "backend": "pebble",
              "docCount": 8,
              "chunkCount": 24,
              "config": {
                "enabled": true,
                "coexistence": "auto",
                "embedding": {
                  "enabled": true,
                  "provider": "local",
                  "localModel": "embeddinggemma-300m",
                  "idleTimeoutSec": 180,
                  "mirrorUrl": "https://hf-mirror.com"
                }
              },
              "semantic": {
                "enabled": true,
                "provider": "local",
                "modelReady": true,
                "indexReady": true,
                "active": true,
                "model": "embeddinggemma-300m",
                "local": {
                  "supported": true,
                  "platform": "macos-arm64",
                  "runtimeTag": "b12859",
                  "runtimeInstalled": true,
                  "runtimeBytes": 16968100,
                  "running": true,
                  "runningModel": "embeddinggemma-300m",
                  "idleTimeoutSec": 180,
                  "install": {
                    "active": true,
                    "modelId": "qwen3-embedding-0.6b",
                    "stage": "model",
                    "bytesDone": 319575296,
                    "bytesTotal": 639150592
                  },
                  "models": [
                    {
                      "id": "embeddinggemma-300m",
                      "name": "EmbeddingGemma 300M (Q8_0)",
                      "filename": "embeddinggemma-300M-Q8_0.gguf",
                      "sizeBytes": 333590944,
                      "dims": 768,
                      "contextLen": 2048,
                      "recommended": true,
                      "installed": true,
                      "active": true
                    },
                    {
                      "id": "qwen3-embedding-0.6b",
                      "name": "Qwen3-Embedding 0.6B (Q8_0)",
                      "filename": "Qwen3-Embedding-0.6B-Q8_0.gguf",
                      "sizeBytes": 639150592,
                      "dims": 1024,
                      "contextLen": 8192,
                      "recommended": false,
                      "installed": false,
                      "active": false
                    }
                  ]
                }
              },
              "localEmbed": {
                "supported": true,
                "platform": "macos-arm64",
                "runtimeInstalled": true,
                "running": false,
                "idleTimeoutSec": 180,
                "models": []
              }
            }
        """.trimIndent()
        val resp = HubJson.decodeFromString<MemoryStatusResp>(statusRaw); assertEquals("local", resp.config?.embedding?.provider); assertEquals("embeddinggemma-300m", resp.config?.embedding?.localModel); assertEquals(180, resp.config?.embedding?.idleTimeoutSec); assertEquals("https://hf-mirror.com", resp.config?.embedding?.mirrorUrl); assertEquals("local", resp.semantic?.provider); assertNotNull(resp.localEmbed); assertTrue(resp.localEmbed?.supported == true); val local = resp.semantic?.local!!; assertTrue(local.runtimeInstalled); assertTrue(local.running); assertEquals("model", local.install?.stage); assertEquals(true, local.install?.active); assertEquals(2, local.models.size); assertTrue(local.models[0].recommended); assertTrue(local.models[0].active); assertEquals("~318 MB · 768d · 2K", formatLocalEmbedModelSpecs(local.models[0])); assertEquals("~610 MB · 1024d · 8K", formatLocalEmbedModelSpecs(local.models[1]))
        val action = HubJson.decodeFromString<LocalEmbedActionResp>(
            """{"ok":true,"stopped":true,"status":{"supported":true,"runtimeInstalled":true,"running":false,"idleTimeoutSec":300,"models":[]}}""",
        )
        assertEquals(true, action.ok); assertEquals(true, action.stopped); assertEquals(false, action.status?.running)
        val direct = HubJson.decodeFromString<LocalEmbedStatus>(
            """{"supported":false,"platform":"freebsd/amd64","runtimeInstalled":false,"running":false,"idleTimeoutSec":300,"install":{"active":false,"stage":"error","error":"network timeout"},"models":[]}""",
        )
        assertFalse(direct.supported); assertEquals("network timeout", direct.install?.error)
    }
    @Test fun localEmbedFormattingAndModeHelpers() {
        assertEquals("off", resolveEmbeddingMode(null)); assertEquals("off", resolveEmbeddingMode(MemoryEmbeddingConfig(enabled = false, provider = "local"))); assertEquals("local", resolveEmbeddingMode(MemoryEmbeddingConfig(enabled = true, provider = "local"))); assertEquals("custom", resolveEmbeddingMode(MemoryEmbeddingConfig(enabled = true, provider = "custom"))); assertEquals("custom", resolveEmbeddingMode(MemoryEmbeddingConfig(enabled = true, provider = null))); assertEquals("~318 MB · 768d · 2K", formatLocalEmbedModelSpecs( LocalEmbedModelInfo(id = "embeddinggemma-300m", name = "EmbeddingGemma 300M (Q8_0)", sizeBytes = 333590944L, dims = 768, contextLen = 2048), )); assertEquals("10.0 / 20.0 MB (50%)", formatLocalEmbedProgress(10L * 1024L * 1024L, 20L * 1024L * 1024L)); assertEquals("", formatLocalEmbedProgress(100L, 0L)); assertEquals("memLocalStageRuntime", localEmbedStageKey("runtime")); assertEquals("memLocalStageExtracting", localEmbedStageKey("extracting")); assertEquals("memLocalStageModel", localEmbedStageKey("model")); assertEquals("memLocalStageVerifying", localEmbedStageKey("verifying")); assertEquals("memLocalStageIndexing", localEmbedStageKey("indexing")); assertEquals("memLocalStageWorking", localEmbedStageKey("unknown"))
    }
}
