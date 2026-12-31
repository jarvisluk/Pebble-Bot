package ai.pebble.android

import ai.pebble.android.data.BotTask
import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.DesktopTarget
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.LiveTurn
import ai.pebble.android.data.MessageSendStatus
import ai.pebble.android.data.NodeInfo
import ai.pebble.android.data.OutboxBotEntry
import ai.pebble.android.data.PendingSecretRequest
import ai.pebble.android.data.QueuedItem
import ai.pebble.android.data.SecretProviderMatch
import ai.pebble.android.data.StageRef
import ai.pebble.android.data.TakeoverRequest
import ai.pebble.android.data.TaskPlacementView
import ai.pebble.android.data.VaultApprovalCandidate
import ai.pebble.android.data.decodeTakeoverEventItems
import ai.pebble.android.data.hasDurableReplyForLiveTurn
import ai.pebble.android.data.runLiveTurnHandoff
import ai.pebble.android.ui.chat.TimelineEntry
import ai.pebble.android.ui.chat.UserMessageDeliveryStatus
import ai.pebble.android.ui.chat.UserMessageStatusGroupKey
import ai.pebble.android.ui.chat.UserStatusVisibilityItem
import ai.pebble.android.ui.chat.computeUserMessageStatuses
import ai.pebble.android.ui.chat.computeVisibleUserStatusFlags
import ai.pebble.android.ui.chat.resolveUserMessageStatusGroupKey
import ai.pebble.android.ui.chat.isImmediateSlashDraft
import ai.pebble.android.ui.chat.isQueuedItemInHandoff
import ai.pebble.android.ui.chat.isVaultApproveCardActive
import ai.pebble.android.ui.chat.resolveSubtaskMessageOrigin
import ai.pebble.android.ui.chat.resolveUserMessageMenuPolicy
import ai.pebble.android.ui.chat.resolveVaultApprovalCandidates
import ai.pebble.android.ui.desktop.StageStateOps
import ai.pebble.android.ui.desktop.SubBotStreamItem
import ai.pebble.android.ui.desktop.computeSubBotUserMessageStatuses
import ai.pebble.android.ui.nav.PebbleRouter
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class UserMessageStatusTest {

    @Test
    fun computeUserMessageStatusesIsMutuallyExclusiveAndSkipsOutbox() {
        val u1 = ChatMessage(id = "u1", role = "user", sessionId = "s1", turn = 1, text = "first")
        val a1 = ChatMessage(id = "a1", role = "assistant", sessionId = "s1", turn = 1, text = "done")
        val u2 = ChatMessage(id = "u2", role = "user", sessionId = "s1", turn = 2, text = "working on this")
        val uSteerUnread = ChatMessage(id = "u_steer_1", role = "user", sessionId = "s1", turn = 2, text = "wait", steered = true)
        val uSteerRead = ChatMessage(id = "u_steer_2", role = "user", sessionId = "s1", turn = 2, text = "read", steered = true, botReadAt = "2026-12-29T10:01:00Z")
        val uFuture = ChatMessage(id = "u_future", role = "user", sessionId = "s1", turn = 3, text = "next")
        val uSending = ChatMessage(id = "local_s", role = "user", sessionId = "s1", text = "sending", sendStatus = MessageSendStatus.SENDING)
        val uQueued = ChatMessage(id = "local_q", role = "user", sessionId = "s1", text = "queued", sendStatus = MessageSendStatus.ACCEPTED_QUEUED, appliedMode = "queued_front")
        val uPending = ChatMessage(id = "srv_p", role = "user", sessionId = "s1", text = "pending", sendStatus = MessageSendStatus.ACCEPTED_DURABLE_PENDING)

        val live = LiveTurn(turnId = "s1:2:1000", sessionId = "s1", turn = 2, text = "thinking")
        val busyStatuses = computeUserMessageStatuses(
            messages = listOf(u1, a1, u2, uSteerUnread, uSteerRead, uFuture, uSending, uQueued, uPending),
            botBusy = true,
            botCompacting = false,
            liveTurn = live,
        )
        assertEquals(UserMessageDeliveryStatus.REPLIED, busyStatuses["u1"])
        assertEquals(UserMessageDeliveryStatus.PROCESSING, busyStatuses["u2"])
        assertEquals(UserMessageDeliveryStatus.DELIVERED, busyStatuses["u_steer_1"])
        assertEquals(UserMessageDeliveryStatus.PROCESSING, busyStatuses["u_steer_2"])
        assertEquals(UserMessageDeliveryStatus.DELIVERED, busyStatuses["u_future"])
        assertNull(busyStatuses["local_s"])
        assertNull(busyStatuses["local_q"])
        assertNull(busyStatuses["srv_p"])

        val idleStatuses = computeUserMessageStatuses(
            messages = listOf(u1, a1, u2, uSteerRead),
            botBusy = false,
            botCompacting = false,
            liveTurn = null,
        )
        assertEquals(UserMessageDeliveryStatus.REPLIED, idleStatuses["u1"])
        assertEquals(UserMessageDeliveryStatus.DELIVERED, idleStatuses["u2"])
        // Even when botReadAt is populated, an idle user message with no subsequent reply must NOT show REPLIED.
        assertEquals(UserMessageDeliveryStatus.DELIVERED, idleStatuses["u_steer_2"])

        val idleEntryStatuses = computeUserMessageStatuses(
            entries = listOf(
                TimelineEntry.Message(u1),
                TimelineEntry.Message(a1),
                TimelineEntry.Message(uSteerRead),
            ),
            botBusy = false,
            botCompacting = false,
            liveState = null,
        )
        assertEquals(UserMessageDeliveryStatus.REPLIED, idleEntryStatuses["u1"])
        assertEquals(UserMessageDeliveryStatus.DELIVERED, idleEntryStatuses["u_steer_2"])

        val compactingStatuses = computeUserMessageStatuses(
            messages = listOf(u1, a1, u2),
            botBusy = false,
            botCompacting = true,
            liveTurn = null,
        )
        assertEquals(UserMessageDeliveryStatus.PROCESSING, compactingStatuses["u2"])
    }

    @Test
    fun computeSubBotUserMessageStatusesCoversDeliveredProcessingRepliedAndSkipsDelegatedAndOutbox() {
        val items = listOf(
            SubBotStreamItem.UserMsg(id = "prompt_1", text = "delegated", media = emptyList(), createdAt = null, delegated = true),
            SubBotStreamItem.UserMsg(id = "msg_1", text = "first", media = emptyList(), createdAt = null, delegated = false),
            SubBotStreamItem.AssistantMsg(id = "msg_2", text = "reply", media = emptyList(), createdAt = null),
            SubBotStreamItem.UserMsg(id = "msg_3", text = "follow up", media = emptyList(), createdAt = null, delegated = false),
            SubBotStreamItem.UserMsg(id = "msg_4", text = "steered", media = emptyList(), createdAt = null, delegated = false, steered = true),
            SubBotStreamItem.UserMsg(id = "local_q", text = "queued", media = emptyList(), createdAt = null, delegated = false, sendStatus = MessageSendStatus.ACCEPTED_QUEUED, appliedMode = "queued_front"),
        )
        val runningMap = computeSubBotUserMessageStatuses(items, running = true)
        assertNull(runningMap["prompt_1"])
        assertNull(runningMap["local_q"])
        assertEquals(UserMessageDeliveryStatus.REPLIED, runningMap["msg_1"])
        assertEquals(UserMessageDeliveryStatus.PROCESSING, runningMap["msg_3"])
        assertEquals(UserMessageDeliveryStatus.DELIVERED, runningMap["msg_4"])

        val idleMap = computeSubBotUserMessageStatuses(items, running = false)
        assertEquals(UserMessageDeliveryStatus.REPLIED, idleMap["msg_1"])
        assertEquals(UserMessageDeliveryStatus.DELIVERED, idleMap["msg_3"])

        val readOnlySubItems = listOf(
            SubBotStreamItem.UserMsg(
                id = "msg_read_only",
                text = "waiting",
                media = emptyList(),
                createdAt = null,
                delegated = false,
                botReadAt = "2026-12-30T14:36:46Z",
            ),
        )
        assertEquals(
            UserMessageDeliveryStatus.DELIVERED,
            computeSubBotUserMessageStatuses(readOnlySubItems, running = false)["msg_read_only"],
        )
    }

    @Test
    fun liveTurnHandoffProbesRefreshBeforeClearingAndCapsZombies() = runBlocking {
        val u1 = ChatMessage(id = "u1", role = "user", sessionId = "s1", turn = 1, text = "q1")
        val a1 = ChatMessage(id = "a1", role = "assistant", sessionId = "s1", turn = 1, text = "r1")
        val u2 = ChatMessage(id = "u2", role = "user", sessionId = "s1", turn = 2, text = "q2")
        val a2 = ChatMessage(id = "a2", role = "assistant", sessionId = "s1", turn = 2, text = "r2")
        val lt2 = LiveTurn(turnId = "s1:2", sessionId = "s1", turn = 2, afterMessageId = "u2", text = "streaming r2")

        assertFalse(hasDurableReplyForLiveTurn(listOf(u1, a1, u2), lt2))
        assertTrue(hasDurableReplyForLiveTurn(listOf(u1, a1, u2, a2), lt2))

        // Reply absent on probe 1, arrives on probe 2 via refreshMessages -> clears smoothly only after probe 2.
        val msgs = mutableListOf(u1, a1, u2)
        var refreshes = 0
        var cleared = 0
        var clearedAtRefresh = -1
        runLiveTurnHandoff(
            delaysMs = longArrayOf(0L, 0L, 0L),
            sleep = { },
            isStillHolding = { true },
            hasDurableReply = { hasDurableReplyForLiveTurn(msgs, lt2) },
            refreshMessages = {
                refreshes += 1
                if (refreshes == 2) msgs.add(a2)
            },
            clearLiveTurn = {
                cleared += 1
                clearedAtRefresh = refreshes
            },
        )
        assertEquals(2, refreshes)
        assertEquals(1, cleared)
        assertEquals(2, clearedAtRefresh)

        // Aborted turn with no durable reply -> probes all intervals then clears cleanly at final ceiling.
        var abortRefreshes = 0
        var abortCleared = 0
        runLiveTurnHandoff(
            delaysMs = longArrayOf(0L, 0L, 0L),
            sleep = { },
            isStillHolding = { true },
            hasDurableReply = { false },
            refreshMessages = { abortRefreshes += 1 },
            clearLiveTurn = { abortCleared += 1 },
        )
        assertEquals(3, abortRefreshes)
        assertEquals(1, abortCleared)

        // Holding stops (new turn started) -> does not clear the new turn.
        var stoppedRefreshes = 0
        var stoppedCleared = 0
        runLiveTurnHandoff(
            delaysMs = longArrayOf(0L, 0L),
            sleep = { },
            isStillHolding = { false },
            hasDurableReply = { false },
            refreshMessages = { stoppedRefreshes += 1 },
            clearLiveTurn = { stoppedCleared += 1 },
        )
        assertEquals(0, stoppedRefreshes)
        assertEquals(0, stoppedCleared)
    }

    @Test
    fun computeVisibleUserStatusFlagsCollapsesConsecutiveSameStatusAndPreservesBoundaries() {
        // 1. Consecutive same-status user messages only show subscript on the latest bubble
        val sameReplied = listOf(
            UserStatusVisibilityItem(isUser = true, statusKey = UserMessageStatusGroupKey.REPLIED),
            UserStatusVisibilityItem(isUser = true, statusKey = UserMessageStatusGroupKey.REPLIED),
            UserStatusVisibilityItem(isUser = true, statusKey = UserMessageStatusGroupKey.REPLIED),
            UserStatusVisibilityItem(isUser = false),
        )
        assertEquals(
            listOf(false, false, true, false),
            computeVisibleUserStatusFlags(sameReplied.size) { sameReplied[it] }.toList(),
        )

        // 2. Adjacent user messages with different statuses stay independent
        val mixed = listOf(
            UserStatusVisibilityItem(isUser = true, statusKey = UserMessageStatusGroupKey.REPLIED),
            UserStatusVisibilityItem(isUser = true, statusKey = UserMessageStatusGroupKey.PROCESSING),
            UserStatusVisibilityItem(isUser = true, statusKey = UserMessageStatusGroupKey.PROCESSING),
            UserStatusVisibilityItem(isUser = true, statusKey = UserMessageStatusGroupKey.QUEUED),
            UserStatusVisibilityItem(isUser = true, statusKey = UserMessageStatusGroupKey.QUEUED_FRONT),
        )
        assertEquals(
            listOf(true, false, true, true, true),
            computeVisibleUserStatusFlags(mixed.size) { mixed[it] }.toList(),
        )

        // 3. Failed status always stays visible and never merges with adjacent messages
        val withFailed = listOf(
            UserStatusVisibilityItem(isUser = true, statusKey = UserMessageStatusGroupKey.DELIVERED),
            UserStatusVisibilityItem(isUser = true, alwaysShow = true, statusKey = null),
            UserStatusVisibilityItem(isUser = true, alwaysShow = true, statusKey = null),
            UserStatusVisibilityItem(isUser = true, statusKey = UserMessageStatusGroupKey.DELIVERED),
        )
        assertEquals(
            listOf(true, true, true, true),
            computeVisibleUserStatusFlags(withFailed.size) { withFailed[it] }.toList(),
        )

        // 4. Visual separators (timestamp, live turn, anchored overlay) break consecutive grouping
        val withSeparators = listOf(
            UserStatusVisibilityItem(isUser = true, statusKey = UserMessageStatusGroupKey.DELIVERED, hasSeparatorBefore = true),
            UserStatusVisibilityItem(isUser = true, statusKey = UserMessageStatusGroupKey.DELIVERED, hasSeparatorBefore = false),
            UserStatusVisibilityItem(isUser = true, statusKey = UserMessageStatusGroupKey.DELIVERED, hasSeparatorBefore = true),
            UserStatusVisibilityItem(isUser = true, statusKey = UserMessageStatusGroupKey.DELIVERED, hasSeparatorBefore = false),
        )
        assertEquals(
            listOf(false, true, false, true),
            computeVisibleUserStatusFlags(withSeparators.size) { withSeparators[it] }.toList(),
        )

        // 5. Hidden rows do not split adjacent user bubbles unless they carry a visible separator
        val withHidden = listOf(
            UserStatusVisibilityItem(isUser = true, statusKey = UserMessageStatusGroupKey.REPLIED),
            UserStatusVisibilityItem(isUser = false, hasSeparatorBefore = false, hidden = true),
            UserStatusVisibilityItem(isUser = true, statusKey = UserMessageStatusGroupKey.REPLIED),
            UserStatusVisibilityItem(isUser = false, hasSeparatorBefore = true, hidden = true),
            UserStatusVisibilityItem(isUser = true, statusKey = UserMessageStatusGroupKey.REPLIED),
        )
        assertEquals(
            listOf(false, false, true, false, true),
            computeVisibleUserStatusFlags(withHidden.size) { withHidden[it] }.toList(),
        )

        // 6. resolveUserMessageStatusGroupKey parity
        assertNull(resolveUserMessageStatusGroupKey(MessageSendStatus.FAILED, null, null))
        assertEquals(UserMessageStatusGroupKey.SENDING, resolveUserMessageStatusGroupKey(MessageSendStatus.SENDING, null, null))
        assertEquals(UserMessageStatusGroupKey.QUEUED, resolveUserMessageStatusGroupKey(MessageSendStatus.ACCEPTED_QUEUED, "queue", null))
        assertEquals(UserMessageStatusGroupKey.QUEUED_FRONT, resolveUserMessageStatusGroupKey(MessageSendStatus.ACCEPTED_QUEUED, "queued_front", null))
        assertEquals(UserMessageStatusGroupKey.DELIVERED, resolveUserMessageStatusGroupKey(MessageSendStatus.ACCEPTED_DURABLE_PENDING, null, null))
        assertEquals(UserMessageStatusGroupKey.PROCESSING, resolveUserMessageStatusGroupKey(null, null, UserMessageDeliveryStatus.PROCESSING))
        assertEquals(UserMessageStatusGroupKey.REPLIED, resolveUserMessageStatusGroupKey(null, null, UserMessageDeliveryStatus.REPLIED))
        assertEquals(UserMessageStatusGroupKey.DELIVERED, resolveUserMessageStatusGroupKey(null, null, null))
    }

    @Test
    fun takeoverEventClearsOnMissingOrNullItems() {
        assertTrue(decodeTakeoverEventItems(JsonObject(emptyMap())).isEmpty())
        assertTrue(decodeTakeoverEventItems(JsonObject(mapOf("items" to JsonNull))).isEmpty())
        val populated = HubJson.parseToJsonElement(
            """{"items":[{"id":"to_1","target":"predator","targetName":"Predator Linux","botId":"ops","reason":"2FA"}]}""",
        ).jsonObject
        val decoded = decodeTakeoverEventItems(populated)
        assertEquals(1, decoded.size)
        assertEquals("Predator Linux", decoded[0].targetName)
    }

    @Test
    fun takeoverTargetResolutionDeviceNameAndCanonicalMatching() {
        val task = BotTask(
            id = "tsk_remote",
            botId = "ops",
            kind = "desktop",
            status = "waiting_takeover",
            deviceId = "fallback-node",
            placement = TaskPlacementView(
                mode = "remote",
                targetDeviceId = "predator-a0c1",
                targetDeviceName = "Predator",
            ),
        )
        assertEquals(
            "predator-a0c1",
            StageStateOps.resolveTakeoverTarget(
                TakeoverRequest(id = "to1", target = "local", deviceId = "local"),
                task,
            ),
        )
        assertEquals(
            "mac-mini",
            StageStateOps.resolveTakeoverTarget(
                TakeoverRequest(id = "to2", target = "local", deviceId = "mac-mini"),
                task,
            ),
        )
        assertEquals(
            "local",
            StageStateOps.resolveTakeoverTarget(
                TakeoverRequest(id = "to3", target = "local", deviceId = "local"),
                null,
            ),
        )

        val targets = listOf(
            DesktopTarget(id = "local", canonicalId = "host:self-1", hostId = "self-1", name = "MacBook Pro", local = true, isSelf = true),
            DesktopTarget(id = "host:predator-a0c1", canonicalId = "predator-a0c1", hostId = "predator-a0c1", name = "Predator Linux", local = false),
        )
        val nodes = listOf(NodeInfo(id = "node-extra", name = "Studio"))

        assertEquals(
            "Explicit Name",
            StageStateOps.resolveTakeoverDeviceName(
                TakeoverRequest(id = "t1", target = "predator-a0c1", targetName = "Explicit Name"),
                desktopTargets = targets,
                nodes = nodes,
                selfDeviceName = "MacBook Pro",
            ),
        )
        assertEquals(
            "Predator Linux",
            StageStateOps.resolveTakeoverDeviceName(
                TakeoverRequest(id = "t2", target = "predator-a0c1"),
                desktopTargets = targets,
                nodes = nodes,
                selfDeviceName = "MacBook Pro",
            ),
        )
        assertEquals(
            "Studio",
            StageStateOps.resolveTakeoverDeviceName(
                TakeoverRequest(id = "t3", target = "node-extra"),
                desktopTargets = targets,
                nodes = nodes,
                selfDeviceName = "MacBook Pro",
            ),
        )
        assertEquals(
            "MacBook Pro",
            StageStateOps.resolveTakeoverDeviceName(
                TakeoverRequest(id = "t4", target = "local"),
                desktopTargets = emptyList(),
                nodes = nodes,
                selfDeviceName = "MacBook Pro",
            ),
        )

        val remoteTo = TakeoverRequest(id = "to_rem", target = "predator-a0c1")
        assertTrue(StageStateOps.matchesTakeoverTarget(remoteTo, "host:predator-a0c1", desktopTargets = targets, selfHostId = "self-1"))
        assertFalse(StageStateOps.matchesTakeoverTarget(remoteTo, "local", desktopTargets = targets, selfHostId = "self-1"))

        val localTo = TakeoverRequest(id = "to_loc", target = "local")
        assertTrue(StageStateOps.matchesTakeoverTarget(localTo, "host:self-1", desktopTargets = targets, selfHostId = "self-1"))
        assertFalse(StageStateOps.matchesTakeoverTarget(localTo, "host:predator-a0c1", desktopTargets = targets, selfHostId = "self-1"))

        val router = PebbleRouter()
        router.translate = { it }
        router.openDesktop(target = "predator-a0c1", botId = "ops")
        val seq1 = router.desktop!!.openSeq
        assertEquals("predator-a0c1", router.desktop!!.target)
        router.openDesktop(target = "mac-mini", botId = "ops")
        val seq2 = router.desktop!!.openSeq
        assertTrue(seq2 > seq1)
        assertEquals("mac-mini", router.desktop!!.target)
        router.openStandaloneDesktop(target = "predator-a0c1")
        val seq3 = router.desktop!!.openSeq
        assertTrue(seq3 > seq2)
        assertTrue(router.desktop!!.standalone)
    }

    @Test
    fun vaultApproveCandidateResolutionAndSlashNewDraftLogic() {
        val decoded = HubJson.decodeFromString<PendingSecretRequest>(
            """
            {
              "id": "sec_1",
              "botId": "ops",
              "label": "GitHub Login",
              "mode": "vault_approve",
              "vaultCandidates": [
                {"itemId": "v_1", "title": "GitHub", "host": "github.com", "username": "alice", "hasOtp": true}
              ]
            }
            """.trimIndent(),
        )
        assertEquals("vault_approve", decoded.mode)
        val explicit = resolveVaultApprovalCandidates(decoded)
        assertEquals(listOf(VaultApprovalCandidate(itemId = "v_1", title = "GitHub", host = "github.com", username = "alice", hasOtp = true)), explicit)
        assertTrue(isVaultApproveCardActive(decoded, manualMode = false))
        assertFalse(isVaultApproveCardActive(decoded, manualMode = true))

        val fallbackReq = PendingSecretRequest(
            id = "sec_2",
            botId = "ops",
            label = "Fallback",
            mode = "vault_approve",
            providerMatches = listOf(
                SecretProviderMatch(provider = "1password", itemId = "op_1", title = "OP"),
                SecretProviderMatch(provider = "vault", itemId = "v_2", title = "Vault Item", username = "bob"),
            ),
        )
        val fallback = resolveVaultApprovalCandidates(fallbackReq)
        assertEquals(1, fallback.size)
        assertEquals("v_2", fallback[0].itemId)
        assertEquals("bob", fallback[0].username)
        assertTrue(isVaultApproveCardActive(fallbackReq, manualMode = false))

        // Item 5: /new + body must NOT be treated as immediate slash draft
        assertTrue(isImmediateSlashDraft("/new"))
        assertTrue(isImmediateSlashDraft("  /new   "))
        assertTrue(isImmediateSlashDraft("/NEW"))
        assertFalse(isImmediateSlashDraft("/new hello"))
        assertFalse(isImmediateSlashDraft("/new\nfirst prompt"))
        assertTrue(isImmediateSlashDraft("/status"))
        assertTrue(isImmediateSlashDraft("/mode plan"))
        assertFalse(isImmediateSlashDraft("hello /new"))
    }

    @Test
    fun queuedMessageMenuPolicyNeverExposesNormalActionsAndHandoffLocksQueueControls() {
        val queuedWithId = OutboxBotEntry(
            scope = "profile:s1",
            botId = "alpha",
            clientMsgId = "cid_q",
            text = "queued prompt",
            mode = "queue",
            createdAt = "2026-12-29T12:10:00Z",
            status = MessageSendStatus.ACCEPTED_QUEUED,
            queueItemId = 55L,
            appliedMode = "queued",
        ).toChatMessage()
        val queuedPolicy = resolveUserMessageMenuPolicy(
            msg = queuedWithId,
            hasReply = true,
            hasForward = true,
            hasSelectText = true,
            hasRetryFailed = true,
            hasDeleteFailed = true,
            hasSteerQueued = true,
            hasDeleteQueued = true,
        )
        assertFalse(queuedPolicy.allowReply)
        assertFalse(queuedPolicy.allowForward)
        assertFalse(queuedPolicy.allowSelectText)
        assertFalse(queuedPolicy.allowCopy)
        assertFalse(queuedPolicy.allowRetryFailed)
        assertFalse(queuedPolicy.allowDeleteFailed)
        assertTrue(queuedPolicy.allowSteerQueued)
        assertTrue(queuedPolicy.allowDeleteQueued)
        assertTrue(queuedPolicy.hasAnyAction)

        // Queued message without valid queueItemId exposes zero menu actions
        val queuedWithoutId = queuedWithId.copy(queueItemId = null)
        val noIdPolicy = resolveUserMessageMenuPolicy(
            msg = queuedWithoutId,
            hasReply = true,
            hasForward = true,
            hasSelectText = true,
            hasRetryFailed = true,
            hasDeleteFailed = true,
            hasSteerQueued = true,
            hasDeleteQueued = true,
        )
        assertFalse(noIdPolicy.hasAnyAction)

        // Pending / Sending never expose reply, quote, or forward
        val durablePending = queuedWithId.copy(sendStatus = MessageSendStatus.ACCEPTED_DURABLE_PENDING)
        val pendingPolicy = resolveUserMessageMenuPolicy(
            msg = durablePending,
            hasReply = true,
            hasForward = true,
            hasSelectText = true,
            hasRetryFailed = true,
            hasDeleteFailed = true,
            hasSteerQueued = true,
            hasDeleteQueued = true,
        )
        assertFalse(pendingPolicy.allowReply)
        assertFalse(pendingPolicy.allowForward)
        assertFalse(pendingPolicy.allowSelectText)
        assertTrue(pendingPolicy.allowCopy)
        assertFalse(pendingPolicy.allowSteerQueued)
        assertFalse(pendingPolicy.allowDeleteQueued)

        // Durable message exposes standard actions and never queue/failed actions
        val durableMsg = ChatMessage(id = "srv_10", botId = "alpha", role = "user", text = "hello durable")
        val durablePolicy = resolveUserMessageMenuPolicy(
            msg = durableMsg,
            hasReply = true,
            hasForward = true,
            hasSelectText = true,
            hasRetryFailed = true,
            hasDeleteFailed = true,
            hasSteerQueued = true,
            hasDeleteQueued = true,
        )
        assertTrue(durablePolicy.allowReply)
        assertTrue(durablePolicy.allowForward)
        assertTrue(durablePolicy.allowSelectText)
        assertTrue(durablePolicy.allowCopy)
        assertFalse(durablePolicy.allowSteerQueued)
        assertFalse(durablePolicy.allowDeleteQueued)
        assertFalse(durablePolicy.allowRetryFailed)
        assertFalse(durablePolicy.allowDeleteFailed)

        // QueuedTray handoff state locks/hides edit, delete, promote buttons immediately
        val normalItem = QueuedItem(id = 10L, text = "wait", mode = "queue", kind = "user")
        val promotingItem = normalItem.copy(status = "promoting")
        val inFlightItem = normalItem.copy(status = "in_flight")
        assertFalse(isQueuedItemInHandoff(normalItem, handoffIds = emptySet(), resuming = false))
        assertTrue(isQueuedItemInHandoff(normalItem, handoffIds = setOf(10L), resuming = false))
        assertTrue(isQueuedItemInHandoff(normalItem, handoffIds = emptySet(), resuming = true))
        assertTrue(isQueuedItemInHandoff(promotingItem, handoffIds = emptySet(), resuming = false))
        assertTrue(isQueuedItemInHandoff(inFlightItem, handoffIds = emptySet(), resuming = false))
    }

    @Test
    fun fullUserMessageStatusTransitionLifecycle() {
        val sending = ChatMessage(id = "local_c1", role = "user", text = "hi", clientMsgId = "c1", sendStatus = MessageSendStatus.SENDING)
        val queued = ChatMessage(id = "local_c1", role = "user", text = "hi", clientMsgId = "c1", sendStatus = MessageSendStatus.ACCEPTED_QUEUED, appliedMode = "queued")
        val durable = ChatMessage(id = "srv_1", role = "user", sessionId = "s1", turn = 1, text = "hi", clientMsgId = "c1")
        val reply = ChatMessage(id = "srv_2", role = "assistant", sessionId = "s1", turn = 1, text = "hello")

        // Sending & AcceptedQueued are skipped (never masquerade as Delivered/Replied)
        assertTrue(computeUserMessageStatuses(listOf(sending), botBusy = true, botCompacting = false, liveTurn = null).isEmpty())
        assertTrue(computeUserMessageStatuses(listOf(queued), botBusy = true, botCompacting = false, liveTurn = null).isEmpty())

        // Durable while bot idle -> DELIVERED
        assertEquals(
            UserMessageDeliveryStatus.DELIVERED,
            computeUserMessageStatuses(listOf(durable), botBusy = false, botCompacting = false, liveTurn = null)["srv_1"],
        )
        // Durable while bot busy -> PROCESSING
        assertEquals(
            UserMessageDeliveryStatus.PROCESSING,
            computeUserMessageStatuses(listOf(durable), botBusy = true, botCompacting = false, liveTurn = LiveTurn(turnId = "s1:1", sessionId = "s1", turn = 1))["srv_1"],
        )
        // After assistant reply arrives -> REPLIED
        assertEquals(
            UserMessageDeliveryStatus.REPLIED,
            computeUserMessageStatuses(listOf(durable, reply), botBusy = false, botCompacting = false, liveTurn = null)["srv_1"],
        )
    }

    @Test
    fun subtaskMessageOriginOnlyMatchesNonCollabAssistantTaskMessages() {
        val taskRef = StageRef(id = "task:tsk_redis", kind = "task", title = "Inspect Redis timeouts", subtitle = "completed", taskId = "tsk_redis")
        val subMsg = ChatMessage(id = "m_sub", botId = "alpha", role = "assistant", text = "All clear", stage = taskRef, durationMs = 48_000.0)
        val resolved = resolveSubtaskMessageOrigin(subMsg, null)
        assertNotNull(resolved)
        assertEquals("tsk_redis", resolved!!.taskId)
        assertEquals("Inspect Redis timeouts", resolved.title)
        assertEquals("48.0s", resolved.durationText)
        assertEquals("Inspect Redis timeouts · 48.0s", resolved.subtitle)

        val liveTask = BotTask(id = "tsk_live", botId = "alpha", kind = "worker", title = "Cursor batch fix", prompt = "fix", durationMs = 65_000.0)
        val fallback = resolveSubtaskMessageOrigin(
            ChatMessage(id = "m_sub2", botId = "alpha", role = "assistant", text = "Done", stage = StageRef(kind = "task", taskId = "tsk_live")),
            liveTask,
        )
        assertNotNull(fallback)
        assertEquals("Cursor batch fix · 1m 5s", fallback!!.subtitle)

        // Normal assistant bubble, user message, card, stage, file ref, and cross-bot collab must return null
        assertNull(resolveSubtaskMessageOrigin(ChatMessage(id = "m_plain", botId = "alpha", role = "assistant", text = "plain")))
        assertNull(resolveSubtaskMessageOrigin(ChatMessage(id = "m_user", botId = "alpha", role = "user", text = "hi", stage = taskRef)))
        assertNull(resolveSubtaskMessageOrigin(ChatMessage(id = "m_card", botId = "alpha", role = "card", text = "approve", stage = taskRef)))
        assertNull(resolveSubtaskMessageOrigin(ChatMessage(id = "m_stage", botId = "alpha", role = "stage", text = "card", stage = taskRef)))
        assertNull(resolveSubtaskMessageOrigin(ChatMessage(id = "m_file", botId = "alpha", role = "assistant", text = "see file", stage = StageRef(kind = "file", path = "README.md"))))
        val collabTask = liveTask.copy(id = "tsk_redis", replyToBotId = "coordinator")
        assertNull(resolveSubtaskMessageOrigin(subMsg, collabTask))
    }
}
