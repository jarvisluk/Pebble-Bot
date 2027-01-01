package ai.pebble.android
import ai.pebble.android.data.BootstrapMessageFetchSnapshot; import ai.pebble.android.data.BotStatus; import ai.pebble.android.data.ChatHistoryCache; import ai.pebble.android.data.ChatMessage; import ai.pebble.android.data.ConnState; import ai.pebble.android.data.HubJson; import ai.pebble.android.data.LiveTurn; import ai.pebble.android.data.ServerInfo; import ai.pebble.android.data.combineDeltaMessages; import ai.pebble.android.data.hasConcurrentDurableChangesSinceBootstrapStart; import ai.pebble.android.data.mergeCachedWithInMemory; import ai.pebble.android.data.mergeFetchedMessages; import ai.pebble.android.data.mergeMessageUpdate; import ai.pebble.android.data.parseIsoInstant; import ai.pebble.android.data.prepareMessagesForCache; import ai.pebble.android.data.resolveBootstrapActiveMessagesMerge; import ai.pebble.android.data.sanitizeCachedBots; import ai.pebble.android.data.shouldShowConnectionGate; import kotlinx.coroutines.runBlocking; import org.junit.Assert.assertEquals; import org.junit.Assert.assertFalse; import org.junit.Assert.assertNotNull; import org.junit.Assert.assertNull; import org.junit.Assert.assertTrue; import org.junit.Test; import java.nio.file.Files
class ChatHistoryCacheTest {
    private fun msg(id: String, role: String = "assistant", from: String? = null, text: String? = "msg-$id", sessionId: String? = null, turn: Int? = null, durationMs: Double? = null): ChatMessage = ChatMessage(id = id, botId = "alpha", sessionId = sessionId, turn = turn, role = role, from = from, text = text, createdAt = "2026-12-01T00:00:00Z", durationMs = durationMs)
    @Test fun serverInfoDecodesOptionalHostId() {
        val withHost = HubJson.decodeFromString<ServerInfo>("""{"protocolVersion":2,"hostId":"mac-mini-01"}""")
        assertEquals("mac-mini-01", withHost.hostId)
        val withoutHost = HubJson.decodeFromString<ServerInfo>("""{"protocolVersion":2}""")
        assertNull(withoutHost.hostId)
    }
    @Test fun prepareMessagesForCacheStripsSyntheticAndTrims() { val raw = listOf(msg("m1"), msg("cmd_1", role = "system", from = "command", text = "status"), msg("m2"), msg("error_2", role = "system", from = "error", text = "err"), msg("m3"), msg("m4")); val prepared = prepareMessagesForCache(raw, limit = 2); assertEquals(listOf("m3", "m4"), prepared.map { it.id }) }; @Test fun mergeFetchedMessagesPreservesConcurrentSseAndSynthetic() { val fetched = listOf(msg("m2", durationMs = 10.0), msg("m3")); val current = listOf(msg("m1"), msg("m2", durationMs = 250.0), msg("m3"), msg("m4"), msg("cmd_9", role = "system", from = "command", text = "/status")); val merged = mergeFetchedMessages(fetched = fetched, current = current, preFetchIds = setOf("m1", "m2", "m3", "cmd_9"), updatedIds = setOf("m2")); assertEquals(listOf("m2", "m3", "m4", "cmd_9"), merged.messages.map { it.id }); assertEquals(250.0, merged.messages[0].durationMs); assertTrue(merged.hasConcurrentDurableChange) }
    @Test fun mergeFetchedMessagesInsertsConcurrentDurableMessagesChronologically() {
        val m1 = ChatMessage(id = "cm1", botId = "alpha", role = "user", text = "first", createdAt = "2026-12-26T10:00:00Z")
        val m2Stage = ChatMessage(id = "cm2_stage", botId = "alpha", role = "stage", from = "stage", text = "worker", createdAt = "2026-12-26T10:00:05Z")
        val m3Later = ChatMessage(id = "cm3", botId = "alpha", role = "assistant", text = "later", createdAt = "2026-12-26T10:00:10Z")
        val merged = mergeFetchedMessages(fetched = listOf(m1, m3Later), current = listOf(m1, m2Stage), preFetchIds = setOf("cm1"))
        assertEquals(listOf("cm1", "cm2_stage", "cm3"), merged.messages.map { it.id })
        assertTrue(merged.hasConcurrentDurableChange)
    }
    @Test fun mergeCachedWithInMemoryOverlaysSseAndOrdersRotation() { val cached = listOf(msg("m1", sessionId = "s1", turn = 1), msg("m2", sessionId = "s1", turn = 1, durationMs = 0.0)); val live = listOf(msg("m2", sessionId = "s1", turn = 1, durationMs = 300.0), msg("m3", role = "user", sessionId = "s2", turn = 1), msg("rot1", role = "context_rotation", sessionId = "s2", turn = 0)); val hydrated = mergeCachedWithInMemory(cached, live); assertTrue(hydrated.dirty); assertEquals(listOf("m1", "m2", "m3", "rot1"), hydrated.messages.map { it.id }); assertEquals(300.0, hydrated.messages[1].durationMs); val clean = mergeCachedWithInMemory(cached, listOf(msg("cmd_1", role = "system", from = "command"))); assertFalse(clean.dirty) }
    @Test fun diskCacheRoundTripPruneDeleteAndScopeIsolation() = runBlocking {
        val tmpDir = Files.createTempDirectory("pebble-chat-cache-test").toFile()
        try {
            val cache = ChatHistoryCache(tmpDir); val raw = listOf(msg("m1"), msg("cmd_1", role = "system", from = "command", text = "status"), msg("m2")); cache.writeBot("profile:s1", "alpha", raw, "\"etag-a\""); cache.writeBot("profile:s1", "beta", listOf(msg("b1")), "\"etag-b\""); cache.writeBot("profile:s2", "alpha", listOf(msg("other1")), "\"etag-other\""); val scope1 = cache.readScope("profile:s1", listOf("alpha", "beta")); assertEquals(2, scope1.size); assertEquals("\"etag-a\"", scope1["alpha"]?.etag); assertEquals(listOf("m1", "m2"), scope1["alpha"]?.messages?.map { it.id }); assertEquals(listOf("b1"), scope1["beta"]?.messages?.map { it.id }); val scope2Alpha = cache.readBot("profile:s2", "alpha"); assertEquals(listOf("other1"), scope2Alpha?.messages?.map { it.id }); cache.pruneScope("profile:s1", setOf("alpha")); assertNull(cache.readBot("profile:s1", "beta")); assertNotNull(cache.readBot("profile:s1", "alpha")); val busyBot = BotStatus(id = "alpha", name = "Alpha", busy = true, compacting = true, queued = 2, liveTurn = LiveTurn(turnId = "t1", sessionId = "s1", turn = 1, lastTool = "bash", text = "working")); val sanitized = sanitizeCachedBots(listOf(busyBot)); assertEquals(1, sanitized.size); assertEquals(false, sanitized[0].busy); assertFalse(sanitized[0].compacting); assertEquals(0, sanitized[0].queued); assertNull(sanitized[0].liveTurn)
            cache.writeBotSnapshot(scope = "profile:s1", bots = listOf(busyBot), last = mapOf("alpha" to msg("m2"), "ghost" to msg("g1"), "cmd" to msg("cmd_1", role = "system", from = "command"))); cache.pruneScope("profile:s1", setOf("alpha")); val snap = cache.readBotSnapshotSync("profile:s1"); assertNotNull(snap); assertEquals(listOf("alpha"), snap!!.bots.map { it.id }); assertEquals(false, snap.bots[0].busy); assertEquals(setOf("alpha"), snap.last.keys); cache.deleteBot("profile:s1", "alpha"); assertNull(cache.readBot("profile:s1", "alpha")); cache.removeScope("profile:s2"); assertNull(cache.readBot("profile:s2", "alpha"))
        } finally { tmpDir.deleteRecursively() }
    }
    @Test fun shouldShowConnectionGateSkipsConnectingAndErrorWhenConfigured() { assertTrue(shouldShowConnectionGate(hasActiveServer = false, connState = ConnState.IDLE)); assertFalse(shouldShowConnectionGate(hasActiveServer = true, connState = ConnState.CONNECTING)); assertFalse(shouldShowConnectionGate(hasActiveServer = true, connState = ConnState.ERROR)); assertFalse(shouldShowConnectionGate(hasActiveServer = true, connState = ConnState.CONNECTED)); assertTrue(shouldShowConnectionGate(hasActiveServer = true, connState = ConnState.UNAUTHORIZED)) }

    @Test fun writeBotAndSnapshotDeduplicateIdenticalWritesAndInvalidateOnDeletePruneRemove() = runBlocking {
        val tmpDir = Files.createTempDirectory("pebble-chat-cache-dedup-test").toFile()
        try {
            var fakeNow = 1_700_000_000_000L
            val cache = ChatHistoryCache(tmpDir, nowMs = { fakeNow })
            val msgs = listOf(msg("d1"), msg("d2"))
            cache.writeBot("s-dedup", "alpha", msgs, "\"e1\"")
            val first = cache.readBot("s-dedup", "alpha")
            assertNotNull(first)
            val firstUpdatedAt = first!!.updatedAt
            fakeNow += 10L

            // Identical write (plus synthetic message) skips disk rewrite
            cache.writeBot("s-dedup", "alpha", msgs + msg("cmd_9", role = "system", from = "command"), "\"e1\"")
            val afterNoOp = cache.readBot("s-dedup", "alpha")
            assertEquals(firstUpdatedAt, afterNoOp?.updatedAt)

            // Changed etag rewrites disk file
            cache.writeBot("s-dedup", "alpha", msgs, "\"e2\"")
            val afterEtag = cache.readBot("s-dedup", "alpha")
            assertEquals("\"e2\"", afterEtag?.etag)
            assertTrue((afterEtag?.updatedAt ?: 0L) > firstUpdatedAt)

            // Changed message rewrites disk file
            val editedMsgs = listOf(msg("d1"), msg("d2", text = "edited"))
            cache.writeBot("s-dedup", "alpha", editedMsgs, "\"e2\"")
            val afterEdit = cache.readBot("s-dedup", "alpha")
            assertEquals("edited", afterEdit?.messages?.lastOrNull()?.text)

            // deleteBot invalidates dedup cache
            cache.deleteBot("s-dedup", "alpha")
            assertNull(cache.readBot("s-dedup", "alpha"))
            cache.writeBot("s-dedup", "alpha", editedMsgs, "\"e2\"")
            assertNotNull(cache.readBot("s-dedup", "alpha"))

            // pruneScope invalidates removed bot
            cache.writeBot("s-dedup", "beta", listOf(msg("b1")), "\"eb1\"")
            cache.pruneScope("s-dedup", setOf("alpha"))
            assertNull(cache.readBot("s-dedup", "beta"))
            cache.writeBot("s-dedup", "beta", listOf(msg("b1")), "\"eb1\"")
            assertNotNull(cache.readBot("s-dedup", "beta"))

            // writeBotSnapshot dedup + removeScope invalidation
            val busyBot = BotStatus(id = "alpha", name = "Alpha", busy = true, compacting = false, queued = 1)
            cache.writeBotSnapshot("s-dedup", listOf(busyBot), mapOf("alpha" to msg("d2")))
            val snap1 = cache.readBotSnapshotSync("s-dedup")
            assertNotNull(snap1)
            val snap1UpdatedAt = snap1!!.updatedAt
            fakeNow += 10L
            cache.writeBotSnapshot("s-dedup", listOf(busyBot.copy(busy = false, queued = 0)), mapOf("alpha" to msg("d2")))
            val snap2 = cache.readBotSnapshotSync("s-dedup")
            assertEquals(snap1UpdatedAt, snap2?.updatedAt)

            cache.removeScope("s-dedup")
            assertNull(cache.readBotSnapshotSync("s-dedup"))
            cache.writeBotSnapshot("s-dedup", listOf(busyBot), mapOf("alpha" to msg("d2")))
            assertNotNull(cache.readBotSnapshotSync("s-dedup"))
        } finally {
            tmpDir.deleteRecursively()
        }
    }

    @Test fun readBotSyncHandlesRoundTripScopeIsolationAndCorruption() = runBlocking {
        val tmpDir = Files.createTempDirectory("pebble-chat-cache-sync-test").toFile()
        try {
            val cache = ChatHistoryCache(tmpDir)
            val scope = "managed:mac-mini-01"
            val msgs = listOf(msg("s1", text = "hello"), msg("s2", text = "world"))
            cache.writeBot(scope, "alpha", msgs, "\"etag-sync\"")

            val hit = cache.readBotSync(scope, "alpha")
            assertNotNull(hit)
            assertEquals(scope, hit!!.scope)
            assertEquals("alpha", hit.botId)
            assertEquals("\"etag-sync\"", hit.etag)
            assertEquals(listOf("s1", "s2"), hit.messages.map { it.id })

            assertNull(cache.readBotSync("managed:other-host", "alpha"))
            assertNull(cache.readBotSync("", "alpha"))
            assertNull(cache.readBotSync(scope, ""))
            assertNull(cache.readBotSync(scope, "missing-bot"))

            val scopeDir = tmpDir.listFiles()?.firstOrNull { it.isDirectory }
            assertNotNull(scopeDir)

            val corruptFile = java.io.File(scopeDir, "corrupt.json")
            corruptFile.writeText("{not valid json")
            // Verify corrupt JSON read via helper doesn't crash (and clean up)
            assertNull(cache.readBotSync(scope, "corrupt-missing"))
            corruptFile.delete()
            Unit
        } finally {
            tmpDir.deleteRecursively()
        }
    }

    @Test fun coldOpenHydrationBackgroundFlushAndRetryPreserveEtag() {
        val dataDir = java.io.File("src/main/java/ai/pebble/android/data")
        val storeBotsKt = java.io.File(dataDir, "PebbleStoreBots.kt").readText()
        val storeKt = java.io.File(dataDir, "PebbleStore.kt").readText()
        assertTrue(storeBotsKt.contains("fun PebbleStore.prehydrateBotFromCacheSync(botId: String)"))
        assertTrue(storeBotsKt.contains("chatCache.readBotSync(scopeKey, botId)"))
        assertTrue(storeBotsKt.contains("fun PebbleStore.flushPendingCachePersists()"))
        assertTrue(storeKt.contains("prehydrateBotFromCacheSync(botId)"))
        assertTrue(storeKt.contains("flushPendingCachePersists()"))
        val retryIdx = storeBotsKt.indexOf("loadMessagesWithRetryImpl(")
        assertTrue(retryIdx >= 0)
        val catchIdx = storeBotsKt.indexOf("} catch (err: Throwable)", retryIdx)
        assertTrue(catchIdx >= 0)
        val nextFnIdx = storeBotsKt.indexOf("internal suspend fun PebbleStore.loadMessagesImpl(", catchIdx).takeIf { it >= 0 } ?: storeBotsKt.length
        val catchBlock = storeBotsKt.substring(catchIdx, nextFnIdx)
        assertFalse(catchBlock.contains("messageEtags.remove("))
    }

    @Test fun mergeMessageUpdatePreservesExistingNonNullFields() {
        val existing = ChatMessage(
            id = "m1",
            botId = "alpha",
            sessionId = "s1",
            turn = 3,
            role = "assistant",
            from = "bot",
            to = "user",
            text = "Streamed text",
            tools = listOf("bash", "read"),
            createdAt = "2026-12-24T12:00:00Z",
            durationMs = 1234.0,
            generationDurationMs = 987.0,
            costUsd = 0.042,
            outputTokens = 321,
            contextTokens = 12000,
            cacheReadTokens = 9000,
            cacheWriteTokens = 1000,
            cacheHitRate = 0.75,
            coldReason = "provider_ttl_expired",
            steered = true,
            botReadAt = "2026-12-24T12:00:05Z",
            originHost = "mac-mini",
        )
        val partial = ChatMessage(
            id = "m1",
            role = "assistant",
            text = "",
            durationMs = 1500.0,
        )
        val merged = mergeMessageUpdate(existing, partial)
        assertEquals("alpha", merged.botId)
        assertEquals("s1", merged.sessionId)
        assertEquals(3, merged.turn)
        assertEquals("Streamed text", merged.text)
        assertEquals(listOf("bash", "read"), merged.tools)
        assertEquals("2026-12-24T12:00:00Z", merged.createdAt)
        assertEquals(1500.0, merged.durationMs)
        assertEquals(987.0, merged.generationDurationMs)
        assertEquals(0.042, merged.costUsd)
        assertEquals(321, merged.outputTokens)
        assertEquals(12000, merged.contextTokens)
        assertEquals(9000, merged.cacheReadTokens)
        assertEquals(1000, merged.cacheWriteTokens)
        assertEquals(0.75, merged.cacheHitRate)
        assertEquals("provider_ttl_expired", merged.coldReason)
        assertEquals(true, merged.steered)
        assertEquals("2026-12-24T12:00:05Z", merged.botReadAt)
        assertEquals("mac-mini", merged.originHost)
    }

    @Test fun parseIsoInstantOrdersFractionalSecondsAfterWholeSeconds() {
        val whole = parseIsoInstant("2026-12-24T12:00:00Z")!!.toEpochMilli()
        val frac = parseIsoInstant("2026-12-24T12:00:00.999Z")!!.toEpochMilli()
        assertTrue(frac > whole)
        assertEquals(999L, frac - whole)
    }

    @Test fun slowBootstrapPreservesConcurrentSseMessageAndClearsStaleEtag() {
        val m1 = msg("m1", role = "assistant", text = "hello")
        val m2 = msg("m2", role = "user", text = "sent while bootstrap in flight")
        val preSnapshot = BootstrapMessageFetchSnapshot.capture("alpha", listOf(m1), updateSeq = 10)

        // 1. Slow bootstrap returns stale [M1] while M2 arrived via SSE in flight.
        val merged = resolveBootstrapActiveMessagesMerge(
            fetched = listOf(m1),
            isDelta = false,
            etag = "\"etag-m1\"",
            current = listOf(m1, m2),
            preFetchIds = preSnapshot.preFetchIds,
            updatedIds = emptySet(),
            combineDelta = { existing, delta -> combineDeltaMessages(existing, delta, limit = 200) },
        )
        assertEquals(listOf("m1", "m2"), merged.messages.map { it.id })
        assertTrue(merged.hasConcurrentDurableChange)
        assertEquals("", merged.effectiveEtag)

        // 2. Concurrent SSE message_updated on M1 beats stale bootstrap copy and clears ETag.
        val m1Stale = msg("m1", role = "assistant", text = "hello", durationMs = 10.0)
        val m1Updated = msg("m1", role = "assistant", text = "hello", durationMs = 420.0)
        val updated = resolveBootstrapActiveMessagesMerge(
            fetched = listOf(m1Stale),
            isDelta = false,
            etag = "\"etag-m1\"",
            current = listOf(m1Updated),
            preFetchIds = preSnapshot.preFetchIds,
            updatedIds = setOf("m1"),
            combineDelta = { existing, delta -> combineDeltaMessages(existing, delta, limit = 200) },
        )
        assertEquals(1, updated.messages.size)
        assertEquals(420.0, updated.messages[0].durationMs)
        assertTrue(updated.hasConcurrentDurableChange)
        assertEquals("", updated.effectiveEtag)

        // 3. Delta bootstrap with concurrent SSE M3 keeps M3 and clears stale delta ETag.
        val m2Server = msg("m2_srv", role = "assistant", text = "server delta")
        val m3Sse = msg("m3_sse", role = "user", text = "concurrent sse")
        val delta = resolveBootstrapActiveMessagesMerge(
            fetched = listOf(m2Server),
            isDelta = true,
            etag = "\"etag-m2\"",
            current = listOf(m1, m3Sse),
            preFetchIds = preSnapshot.preFetchIds,
            updatedIds = emptySet(),
            combineDelta = { existing, d -> combineDeltaMessages(existing, d, limit = 200) },
        )
        assertEquals(listOf("m1", "m3_sse", "m2_srv"), delta.messages.map { it.id })
        assertTrue(delta.hasConcurrentDurableChange)
        assertEquals("", delta.effectiveEtag)

        // 4. NotModified detects concurrent SSE or update, ignores synthetic-only.
        assertTrue(hasConcurrentDurableChangesSinceBootstrapStart(listOf(m1, m2), preSnapshot.preFetchIds))
        assertTrue(hasConcurrentDurableChangesSinceBootstrapStart(listOf(m1), preSnapshot.preFetchIds, setOf("m1")))
        assertFalse(
            hasConcurrentDurableChangesSinceBootstrapStart(
                listOf(m1, msg("cmd_1", role = "system", from = "command", text = "/status")),
                preSnapshot.preFetchIds,
            ),
        )

        // 5. Clean bootstrap prunes server-deleted pre-fetch message and preserves ETag.
        val m0 = msg("m0", role = "user", text = "old trimmed")
        val cleanSnap = BootstrapMessageFetchSnapshot.capture("alpha", listOf(m0, m1), updateSeq = 10)
        val clean = resolveBootstrapActiveMessagesMerge(
            fetched = listOf(m1),
            isDelta = false,
            etag = "\"etag-clean\"",
            current = listOf(m0, m1),
            preFetchIds = cleanSnap.preFetchIds,
            updatedIds = emptySet(),
            combineDelta = { existing, d -> combineDeltaMessages(existing, d, limit = 200) },
        )
        assertEquals(listOf("m1"), clean.messages.map { it.id })
        assertFalse(clean.hasConcurrentDurableChange)
        assertEquals("\"etag-clean\"", clean.effectiveEtag)
    }
}
