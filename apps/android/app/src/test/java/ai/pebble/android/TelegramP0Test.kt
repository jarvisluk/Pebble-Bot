package ai.pebble.android

import ai.pebble.android.data.BotReadPayload
import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.BotUnreadState
import ai.pebble.android.data.BootstrapResp
import ai.pebble.android.data.CAP_CHAT_GLOBAL_SEARCH
import ai.pebble.android.data.CAP_CHAT_MESSAGE_PAGINATION
import ai.pebble.android.data.CAP_CHAT_READ_SYNC
import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.HistoryHit
import ai.pebble.android.data.HistorySearchResp
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.MessageWindowState
import ai.pebble.android.data.MessagesResp
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.PresenceSnapshot
import ai.pebble.android.data.ServerInfo
import ai.pebble.android.data.appendNewerMessages
import ai.pebble.android.data.applyBotReadPayloadToStatus
import ai.pebble.android.data.applyIncomingMessageToReadState
import ai.pebble.android.data.buildEventsStreamPath
import ai.pebble.android.data.buildMessagePagePath
import ai.pebble.android.data.clearMessageWindowLoading
import ai.pebble.android.data.computeDesiredPresence
import ai.pebble.android.data.globalSearchMessagesPath
import ai.pebble.android.data.isMessageCoveredByReadCursor
import ai.pebble.android.data.newestDurableMessageId
import ai.pebble.android.data.oldestDurableMessageId
import ai.pebble.android.data.prependOlderMessages
import ai.pebble.android.data.preserveLoadedOlderPrefix
import ai.pebble.android.data.resolveFirstUnreadMessageId
import ai.pebble.android.data.shouldLoadNewerOnScroll
import ai.pebble.android.data.shouldLoadOlderOnScroll
import ai.pebble.android.data.shouldReportReadCursor
import ai.pebble.android.data.shouldSendPresenceUpdate
import ai.pebble.android.data.shouldSuppressLiveAppend
import ai.pebble.android.data.unreadStateFromBotStatus
import ai.pebble.android.data.unreadStateFromPayload
import ai.pebble.android.i18n.L
import ai.pebble.android.ui.chat.ChatSearchHit
import ai.pebble.android.ui.chat.hitPosition
import ai.pebble.android.ui.chat.lazyIndexForEntry
import ai.pebble.android.ui.chat.stepHit
import ai.pebble.android.ui.nav.PebbleRouter
import kotlinx.serialization.decodeFromString
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class TelegramP0Test {
    private fun msg(
        id: String,
        role: String = "assistant",
        createdAt: String? = null,
    ) = ChatMessage(id = id, role = role, createdAt = createdAt)

    // -------------------------------------------------------------------------
    // 1. Capabilities & Backward Compatibility
    // -------------------------------------------------------------------------

    @Test
    fun capabilitiesDefaultFalseBeforeServerInfoAndMatchNegotiatedCaps() {
        assertFalse(PebbleStore.supportsCapability(CAP_CHAT_MESSAGE_PAGINATION, serverInfo = null))
        assertFalse(PebbleStore.supportsCapability(CAP_CHAT_READ_SYNC, serverInfo = null))
        assertFalse(PebbleStore.supportsCapability(CAP_CHAT_GLOBAL_SEARCH, serverInfo = null))

        val legacyServer = ServerInfo(protocolVersion = 2, capabilities = listOf("stage.files"))
        assertFalse(PebbleStore.supportsCapability(CAP_CHAT_MESSAGE_PAGINATION, serverInfo = legacyServer))
        assertFalse(PebbleStore.supportsCapability(CAP_CHAT_READ_SYNC, serverInfo = legacyServer))
        assertFalse(PebbleStore.supportsCapability(CAP_CHAT_GLOBAL_SEARCH, serverInfo = legacyServer))

        val modernServer = ServerInfo(
            protocolVersion = 2,
            capabilities = listOf(CAP_CHAT_MESSAGE_PAGINATION, CAP_CHAT_READ_SYNC, CAP_CHAT_GLOBAL_SEARCH),
        )
        assertTrue(PebbleStore.supportsCapability(CAP_CHAT_MESSAGE_PAGINATION, serverInfo = modernServer))
        assertTrue(PebbleStore.supportsCapability(CAP_CHAT_READ_SYNC, serverInfo = modernServer))
        assertTrue(PebbleStore.supportsCapability(CAP_CHAT_GLOBAL_SEARCH, serverInfo = modernServer))

        assertFalse(
            PebbleStore.supportsCapability(
                CAP_CHAT_GLOBAL_SEARCH,
                serverInfo = modernServer,
                unsupportedCaps = setOf(CAP_CHAT_GLOBAL_SEARCH),
            ),
        )
    }

    // -------------------------------------------------------------------------
    // 2. Cursor Pagination, Window Preservation & Around Jump
    // -------------------------------------------------------------------------

    @Test
    fun buildMessagePagePathEncodesAllCursorModes() {
        assertEquals(
            "/api/bots/bot%201/messages?limit=50&beforeId=msg_40",
            buildMessagePagePath(botId = "bot 1", limit = 50, beforeId = "msg_40"),
        )
        assertEquals(
            "/api/bots/alpha/messages?limit=50&afterId=msg_24&direction=after",
            buildMessagePagePath(botId = "alpha", limit = 50, afterId = "msg_24", direction = "after"),
        )
        assertEquals(
            "/api/bots/alpha/messages?aroundId=msg_30&before=30&after=30",
            buildMessagePagePath(botId = "alpha", aroundId = "msg_30", before = 30, after = 30),
        )
    }

    @Test
    fun prependAndAppendBreak200CapWithoutDuplicates() {
        val initial = (101..300).map { msg("m$it") }
        val older = (51..105).map { msg("m$it") } // overlaps m101..m105
        val mergedOlder = prependOlderMessages(initial, older)
        assertEquals(250, mergedOlder.size)
        assertEquals("m51", mergedOlder.first().id)
        assertEquals("m300", mergedOlder.last().id)

        val newer = (298..340).map { msg("m$it") } // overlaps m298..m300
        val mergedNewer = appendNewerMessages(mergedOlder, newer)
        assertEquals(290, mergedNewer.size)
        assertEquals("m51", mergedNewer.first().id)
        assertEquals("m340", mergedNewer.last().id)
    }

    @Test
    fun preserveLoadedOlderPrefixKeepsExtendedHistoryWhenAttachedToLatest() {
        val existing = (1..250).map { msg("m$it") }
        val refreshedLatest = (51..252).map { msg("m$it") }
        val (merged, keptPrefix) = preserveLoadedOlderPrefix(
            existing = existing,
            latestWindow = refreshedLatest,
            wasDetachedFromLatest = false,
        )
        assertTrue(keptPrefix)
        assertEquals(252, merged.size)
        assertEquals("m1", merged.first().id)
        assertEquals("m252", merged.last().id)

        val (detachedMerged, detachedKept) = preserveLoadedOlderPrefix(
            existing = existing,
            latestWindow = refreshedLatest,
            wasDetachedFromLatest = true,
        )
        assertFalse(detachedKept)
        assertEquals(refreshedLatest, detachedMerged)
    }

    @Test
    fun paginationScrollTriggersAndDetachedSuppression() {
        val attached = MessageWindowState(hasMoreBefore = true, hasMoreAfter = false)
        assertFalse(shouldSuppressLiveAppend(attached))
        assertTrue(shouldLoadOlderOnScroll(firstVisibleIndex = 2, totalItemCount = 60, window = attached, supportsPagination = true, didInitialScroll = true))
        assertFalse(shouldLoadOlderOnScroll(firstVisibleIndex = 8, totalItemCount = 60, window = attached, supportsPagination = true, didInitialScroll = true))
        assertFalse(shouldLoadOlderOnScroll(firstVisibleIndex = 1, totalItemCount = 60, window = attached, supportsPagination = false, didInitialScroll = true))
        assertFalse(shouldLoadOlderOnScroll(firstVisibleIndex = 1, totalItemCount = 60, window = attached, supportsPagination = true, didInitialScroll = false))
        assertFalse(shouldLoadOlderOnScroll(firstVisibleIndex = 1, totalItemCount = 60, window = attached.copy(loadingOlder = true), supportsPagination = true, didInitialScroll = true))

        val detached = MessageWindowState(hasMoreBefore = true, hasMoreAfter = true)
        assertTrue(shouldSuppressLiveAppend(detached))
        assertTrue(shouldLoadNewerOnScroll(lastVisibleIndex = 57, totalItemCount = 60, window = detached, supportsPagination = true, didInitialScroll = true))
        assertFalse(shouldLoadNewerOnScroll(lastVisibleIndex = 40, totalItemCount = 60, window = detached, supportsPagination = true, didInitialScroll = true))
        assertFalse(shouldLoadNewerOnScroll(lastVisibleIndex = 59, totalItemCount = 60, window = detached.copy(loadingNewer = true), supportsPagination = true, didInitialScroll = true))
    }

    @Test
    fun durableBoundaryAndLazyIndexTopOffset() {
        val list = listOf(
            ChatMessage(id = "local_1", role = "user"),
            msg("m10", "user"),
            msg("m11", "assistant"),
            ChatMessage(id = "cmd_2", role = "system", from = "command"),
        )
        assertEquals("m10", oldestDurableMessageId(list))
        assertEquals("m11", newestDurableMessageId(list))
        assertEquals(3, lazyIndexForEntry(entryIndex = 2, liveInsertIdx = null, entryCount = 5, topOffset = 1))
        assertEquals(5, lazyIndexForEntry(entryIndex = 3, liveInsertIdx = 3, entryCount = 5, topOffset = 1))
    }

    @Test
    fun searchSteppingAllowsUnloadedHitsWhenPaginationSupported() {
        val hits = listOf(
            ChatSearchHit(HistoryHit(messageId = "m1"), entryIndex = 5),
            ChatSearchHit(HistoryHit(messageId = "old1"), entryIndex = null),
            ChatSearchHit(HistoryHit(messageId = "old2"), entryIndex = null),
        )
        // Legacy mode: skips unloaded hits
        assertEquals(0, stepHit(hits, -1, older = true, allowRemoteJump = false))
        assertEquals(0, stepHit(hits, 0, older = true, allowRemoteJump = false))
        assertEquals("1/1", hitPosition(hits, 0, allowRemoteJump = false).label)

        // Modern pagination mode: steps through all hits including >200 old hits
        assertEquals(0, stepHit(hits, -1, older = true, allowRemoteJump = true))
        assertEquals(1, stepHit(hits, 0, older = true, allowRemoteJump = true))
        assertEquals(2, stepHit(hits, 1, older = true, allowRemoteJump = true))
        assertEquals(1, stepHit(hits, 2, older = false, allowRemoteJump = true))
        assertEquals("2/3", hitPosition(hits, 1, allowRemoteJump = true).label)
    }

    // -------------------------------------------------------------------------
    // 3. Read Sync & Unread Divider
    // -------------------------------------------------------------------------

    @Test
    fun readStateDecodingAndBotStatusReconciliation() {
        val payloadJson = """
            {"botId":"alpha","lastReadAt":"2026-12-20T08:00:57.000000000Z","lastReadMsgId":"m57","firstUnreadMsgId":"m58","unreadCount":2,"manualUnread":false}
        """.trimIndent()
        val payload = HubJson.decodeFromString<BotReadPayload>(payloadJson)
        val state = unreadStateFromPayload(payload)
        assertEquals(2, state.unreadCount)
        assertEquals(2, state.effectiveBadgeCount)
        assertTrue(state.hasUnread)
        assertEquals("m58", state.firstUnreadMsgId)

        val manualOnly = BotUnreadState(unreadCount = 0, manualUnread = true)
        assertTrue(manualOnly.hasUnread)
        assertEquals(1, manualOnly.effectiveBadgeCount)

        val cleared = BotUnreadState(unreadCount = 0, manualUnread = false)
        assertFalse(cleared.hasUnread)
        assertEquals(0, cleared.effectiveBadgeCount)

        val bot = BotStatus(id = "alpha", name = "Alpha")
        val updatedBot = applyBotReadPayloadToStatus(bot, payload)
        assertEquals(state, unreadStateFromBotStatus(updatedBot))

        // Backward compatible decoding when legacy server omits pagination/read fields
        val legacyBot = HubJson.decodeFromString<BotStatus>("""{"id":"legacy","name":"Legacy"}""")
        assertEquals(0, legacyBot.unreadCount)
        assertFalse(legacyBot.manualUnread)
        assertNull(legacyBot.firstUnreadMsgId)

        val page = HubJson.decodeFromString<MessagesResp>(
            """{"messages":[],"hasMoreBefore":true,"hasMoreAfter":true,"oldestId":"m10","newestId":"m20","anchorFound":true}""",
        )
        assertTrue(page.hasMoreBefore)
        assertTrue(page.hasMoreAfter)
        assertEquals(true, page.anchorFound)

        val boot = HubJson.decodeFromString<BootstrapResp>("""{"activeMessagesHasMoreBefore":true}""")
        assertEquals(true, boot.activeMessagesHasMoreBefore)
    }

    @Test
    fun resolveFirstUnreadDividerIdAndReportCursorPolicy() {
        val messages = listOf(
            msg("m1", "user", "2026-12-20T08:00:01Z"),
            msg("m2", "assistant", "2026-12-20T08:00:02Z"),
            msg("m3", "user", "2026-12-20T08:00:03Z"),
            msg("m4", "assistant", "2026-12-20T08:00:04Z"),
            msg("m5", "stage", "2026-12-20T08:00:05Z"),
        )

        // Explicit firstUnreadMsgId present in loaded messages
        assertEquals(
            "m4",
            resolveFirstUnreadMessageId(
                BotUnreadState(unreadCount = 2, lastReadMsgId = "m2", firstUnreadMsgId = "m4"),
                messages,
            ),
        )

        // Fallback via lastReadMsgId skips user messages and finds first visible unread role
        assertEquals(
            "m4",
            resolveFirstUnreadMessageId(
                BotUnreadState(unreadCount = 2, lastReadMsgId = "m2"),
                messages,
            ),
        )

        // Fallback via lastReadAt timestamp
        assertEquals(
            "m4",
            resolveFirstUnreadMessageId(
                BotUnreadState(unreadCount = 2, lastReadAt = "2026-12-20T08:00:02Z"),
                messages,
            ),
        )

        // Zero unread -> no divider
        assertNull(
            resolveFirstUnreadMessageId(
                BotUnreadState(unreadCount = 0, manualUnread = true, firstUnreadMsgId = "m4"),
                messages,
            ),
        )

        // Read cursor reporting guards
        assertTrue(
            shouldReportReadCursor(
                botId = "alpha",
                candidateMsgId = "m5",
                lastReportedMsgId = "m2",
                unreadState = BotUnreadState(unreadCount = 2, lastReadMsgId = "m2"),
                window = MessageWindowState(hasMoreBefore = true, hasMoreAfter = false),
                isNearBottom = true,
                awayFromLatest = false,
                inForeground = true,
            ),
        )
        // Must NOT report read while viewing a detached historical window
        assertFalse(
            shouldReportReadCursor(
                botId = "alpha",
                candidateMsgId = "m5",
                lastReportedMsgId = "m2",
                unreadState = BotUnreadState(unreadCount = 2, lastReadMsgId = "m2"),
                window = MessageWindowState(hasMoreBefore = true, hasMoreAfter = true),
                isNearBottom = true,
                awayFromLatest = false,
                inForeground = true,
            ),
        )
        // Must NOT report read when scrolled up or in background
        assertFalse(
            shouldReportReadCursor(
                botId = "alpha",
                candidateMsgId = "m5",
                lastReportedMsgId = "m2",
                unreadState = BotUnreadState(unreadCount = 2, lastReadMsgId = "m2"),
                window = MessageWindowState(),
                isNearBottom = false,
                awayFromLatest = true,
                inForeground = true,
            ),
        )
        assertFalse(
            shouldReportReadCursor(
                botId = "alpha",
                candidateMsgId = "m5",
                lastReportedMsgId = "m2",
                unreadState = BotUnreadState(unreadCount = 2, lastReadMsgId = "m2"),
                window = MessageWindowState(),
                isNearBottom = true,
                awayFromLatest = false,
                inForeground = false,
            ),
        )
        // Deduplicate already-reported cursor when unread is 0
        assertFalse(
            shouldReportReadCursor(
                botId = "alpha",
                candidateMsgId = "m5",
                lastReportedMsgId = "m5",
                unreadState = BotUnreadState(unreadCount = 0, lastReadMsgId = "m5"),
                window = MessageWindowState(),
                isNearBottom = true,
                awayFromLatest = false,
                inForeground = true,
            ),
        )
    }

    // -------------------------------------------------------------------------
    // 4. Presence Lifecycle & SSE clientId
    // -------------------------------------------------------------------------

    @Test
    fun presenceTransitionsAndEventsStreamClientId() {
        assertEquals("/api/events", buildEventsStreamPath(lastEventId = "", clientId = ""))
        assertEquals("/api/events?clientId=android_1", buildEventsStreamPath(lastEventId = "", clientId = "android_1"))
        assertEquals(
            "/api/events?since=ep%3A42&clientId=android_1",
            buildEventsStreamPath(lastEventId = "ep:42", clientId = "android_1"),
        )

        val idle = computeDesiredPresence(isConnected = true, inForeground = true, activeChatBotId = null)
        assertFalse(idle.focused)
        assertEquals("", idle.activeBotId)
        assertFalse(shouldSendPresenceUpdate(desired = idle, lastSent = null, isHeartbeat = false))

        val viewingAlpha = computeDesiredPresence(isConnected = true, inForeground = true, activeChatBotId = "alpha")
        assertTrue(viewingAlpha.focused)
        assertEquals("alpha", viewingAlpha.activeBotId)
        assertTrue(shouldSendPresenceUpdate(desired = viewingAlpha, lastSent = null, isHeartbeat = false))
        assertFalse(shouldSendPresenceUpdate(desired = viewingAlpha, lastSent = viewingAlpha, isHeartbeat = false))
        assertTrue(shouldSendPresenceUpdate(desired = viewingAlpha, lastSent = viewingAlpha, isHeartbeat = true))

        // Switch to beta -> immediate update
        val viewingBeta = computeDesiredPresence(isConnected = true, inForeground = true, activeChatBotId = "beta")
        assertTrue(shouldSendPresenceUpdate(desired = viewingBeta, lastSent = viewingAlpha, isHeartbeat = false))

        // App goes background -> immediate unfocused update, heartbeat stops
        val backgrounded = computeDesiredPresence(isConnected = true, inForeground = false, activeChatBotId = "beta")
        assertFalse(backgrounded.focused)
        assertEquals("", backgrounded.activeBotId)
        assertTrue(shouldSendPresenceUpdate(desired = backgrounded, lastSent = viewingBeta, isHeartbeat = false))
        assertFalse(shouldSendPresenceUpdate(desired = backgrounded, lastSent = backgrounded, isHeartbeat = true))
    }

    // -------------------------------------------------------------------------
    // 5. Global Search & Cross-Bot Message Navigation
    // -------------------------------------------------------------------------

    @Test
    fun globalSearchPathDecodingAndRouterJump() {
        assertEquals(
            "/api/search/messages?q=deploy%20plan&limit=20&maxChars=140",
            globalSearchMessagesPath(query = " deploy plan "),
        )
        assertEquals(
            "/api/search/messages?q=deploy&botId=alpha&before=2026-12-20T08%3A00%3A00Z&limit=10&maxChars=200",
            globalSearchMessagesPath(
                query = "deploy",
                botId = "alpha",
                before = "2026-12-20T08:00:00Z",
                limit = 10,
                maxChars = 200,
            ),
        )

        val decoded = HubJson.decodeFromString<HistorySearchResp>(
            """{"query":"deploy","total":12,"returned":2,"hasMore":true,"nextBefore":"2026-12-20T08:00:10Z","hits":[{"messageId":"m10","botId":"alpha","role":"assistant","excerpt":"deploy done","createdAt":"2026-12-20T08:00:10Z"}]}""",
        )
        assertEquals(12, decoded.total)
        assertEquals(true, decoded.hasMore)
        assertEquals("2026-12-20T08:00:10Z", decoded.nextBefore)
        assertEquals("alpha", decoded.hits?.first()?.botId)

        val router = PebbleRouter()
        router.openBotAtMessage(botId = "beta", messageId = "msg_old_99")
        assertEquals("beta", router.selectedBotId)
        assertEquals("beta", router.pendingChatScroll?.botId)
        assertEquals("message", router.pendingChatScroll?.position)
        assertEquals("msg_old_99", router.pendingChatScroll?.targetMessageId)

        assertEquals("zh-CN", L.normalizeLangTag("zh-CN"))
        assertEquals("zh-TW", L.normalizeLangTag("zh-Hant"))
        assertEquals("en", L.normalizeLangTag("en"))
        val prevLang = L.lang
        try {
            for (loc in L.supportedLangs) {
                L.lang = loc
                for (key in listOf(
                    "chatUnreadDivider",
                    "chatLoadingOlder",
                    "chatLoadingNewer",
                    "chatMessageNotFound",
                    "searchBotAndMessages",
                    "searchSectionBots",
                    "searchSectionMessages",
                    "searchLoadMore",
                    "searchNoMatches",
                )) {
                    val resolved = L.t(key)
                    assertTrue("Expected localized string for $loc:$key", resolved.isNotBlank() && resolved != key)
                }
            }
        } finally {
            L.lang = prevLang
        }
    }

    @Test
    fun clearMessageWindowLoadingResetsOnlyRequestedFlags() {
        assertEquals(null, clearMessageWindowLoading(null, older = true))

        val olderBusy = MessageWindowState(hasMoreBefore = true, loadingOlder = true)
        val clearedOlder = clearMessageWindowLoading(olderBusy, older = true)
        assertEquals(MessageWindowState(hasMoreBefore = true, loadingOlder = false), clearedOlder)
        assertTrue(clearedOlder === clearMessageWindowLoading(clearedOlder, older = true))

        val newerBusy = MessageWindowState(hasMoreAfter = true, loadingNewer = true)
        val clearedNewer = clearMessageWindowLoading(newerBusy, newer = true)
        assertEquals(MessageWindowState(hasMoreAfter = true, loadingNewer = false), clearedNewer)

        val aroundBusy = MessageWindowState(hasMoreBefore = true, hasMoreAfter = true, loadingAround = true, loadingOlder = true)
        val clearedAround = clearMessageWindowLoading(aroundBusy, around = true)
        assertEquals(
            MessageWindowState(hasMoreBefore = true, hasMoreAfter = true, loadingAround = false, loadingOlder = true),
            clearedAround,
        )
        assertTrue(
            shouldLoadOlderOnScroll(
                firstVisibleIndex = 0,
                totalItemCount = 20,
                window = clearMessageWindowLoading(aroundBusy, older = true, around = true),
                supportsPagination = true,
                didInitialScroll = true,
            ),
        )
    }

    @Test
    fun botReadBeforeSseMessageDoesNotIncrementUnreadCount() {
        val readState = unreadStateFromPayload(
            BotReadPayload(
                botId = "alpha",
                lastReadAt = "2026-12-30T10:00:05.000000000Z",
                lastReadMsgId = "m05",
                unreadCount = 0,
                manualUnread = false,
            ),
        )

        // Messages at or before the read cursor must not create ghost unread badges.
        val older = msg("m04", "assistant", "2026-12-30T10:00:04.000000000Z")
        val sameExact = msg("m05", "assistant", "2026-12-30T10:00:05Z")
        val sameTsEarlierId = msg("m04_tie", "assistant", "2026-12-30T10:00:05.000000000Z")
        assertTrue(isMessageCoveredByReadCursor(older, readState))
        assertTrue(isMessageCoveredByReadCursor(sameExact, readState))
        assertTrue(isMessageCoveredByReadCursor(sameTsEarlierId, readState))
        assertTrue(
            isMessageCoveredByReadCursor(
                msg("any_id", "assistant", "2026-12-30T10:00:05.000000000Z"),
                BotUnreadState(lastReadAt = "2026-12-30T10:00:05Z", lastReadMsgId = ""),
            ),
        )

        assertEquals(readState, applyIncomingMessageToReadState(readState, older))
        assertEquals(readState, applyIncomingMessageToReadState(readState, sameExact))
        assertEquals(readState, applyIncomingMessageToReadState(readState, sameTsEarlierId))

        // Messages strictly after the read cursor DO increment unreadCount and set firstUnreadMsgId.
        val sameTsNewerId = msg("m06", "assistant", "2026-12-30T10:00:05.000000000Z")
        assertFalse(isMessageCoveredByReadCursor(sameTsNewerId, readState))
        val afterSameTs = applyIncomingMessageToReadState(readState, sameTsNewerId)
        assertEquals(1, afterSameTs.unreadCount)
        assertEquals("m06", afterSameTs.firstUnreadMsgId)

        val laterNs = msg("m07", "assistant", "2026-12-30T10:00:05.000000001Z")
        assertFalse(isMessageCoveredByReadCursor(laterNs, readState))
        val afterLater = applyIncomingMessageToReadState(readState, laterNs)
        assertEquals(1, afterLater.unreadCount)
        assertEquals("m07", afterLater.firstUnreadMsgId)
    }
}
