package ai.pebble.android.data

import ai.pebble.android.i18n.L
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File
import java.io.InterruptedIOException
import java.nio.file.Files

class MessageOutboxTest {

    private fun botEntry(
        scope: String = "profile:s1",
        botId: String = "alpha",
        clientMsgId: String = "cid-1",
        text: String = "hello world",
        status: MessageSendStatus = MessageSendStatus.FAILED,
        error: String? = "Network unreachable",
        createdAt: String = "2026-12-26T10:00:00Z",
        attachments: List<OutboxAttachment> = emptyList(),
    ): OutboxBotEntry = OutboxBotEntry(
        scope = scope,
        botId = botId,
        clientMsgId = clientMsgId,
        text = text,
        attachments = attachments,
        createdAt = createdAt,
        status = status,
        error = error,
    )

    private fun taskEntry(
        scope: String = "profile:s1",
        botId: String = "alpha",
        taskId: String = "tsk-1",
        clientMsgId: String = "tcid-1",
        text: String = "follow up",
        status: MessageSendStatus = MessageSendStatus.FAILED,
        error: String? = "Timed out",
        createdAt: String = "2026-12-26T10:00:00Z",
        attachments: List<OutboxAttachment> = emptyList(),
    ): OutboxTaskEntry = OutboxTaskEntry(
        scope = scope,
        botId = botId,
        taskId = taskId,
        clientMsgId = clientMsgId,
        text = text,
        attachments = attachments,
        createdAt = createdAt,
        status = status,
        error = error,
    )

    @Test
    fun outboxPersistsDowngradesStaleSendingAndIsolatesScopes() {
        val tmpDir = Files.createTempDirectory("pebble-outbox-test").toFile()
        try {
            val storageFile = File(tmpDir, "message_outbox.json")
            val attDir = File(tmpDir, "failed-attachments")
            val store = MessageOutboxStore(storageFile, attDir)

            val imgBytes = byteArrayOf(1, 2, 3, 4, 5)
            val stagedName = store.stageAttachmentFile("cid-sending", 0, "photo.png", imgBytes)
            assertNotNull(stagedName)
            assertArrayEquals(imgBytes, store.readAttachmentBytes(stagedName))

            // Create an orphan file that should be cleaned up on load
            File(attDir, "orphan_file.bin").writeBytes(byteArrayOf(9, 9))

            val bots = listOf(
                botEntry(
                    scope = "profile:s1",
                    botId = "alpha",
                    clientMsgId = "cid-sending",
                    status = MessageSendStatus.SENDING,
                    error = null,
                    attachments = listOf(
                        OutboxAttachment(
                            mediaId = "m-1",
                            name = "photo.png",
                            mimeType = "image/png",
                            isImage = true,
                            url = "/api/media/m-1",
                            localFileName = stagedName,
                        ),
                    ),
                ),
                botEntry(
                    scope = "profile:s2",
                    botId = "beta",
                    clientMsgId = "cid-failed",
                    status = MessageSendStatus.FAILED,
                    error = "HTTP 502",
                ),
                botEntry(
                    scope = "ephemeral:http://127.0.0.1:3789",
                    botId = "alpha",
                    clientMsgId = "cid-ephemeral",
                    status = MessageSendStatus.FAILED,
                ),
            )
            val tasks = listOf(
                taskEntry(
                    scope = "profile:s1",
                    taskId = "tsk-1",
                    clientMsgId = "tcid-sending",
                    status = MessageSendStatus.SENDING,
                    error = null,
                ),
            )
            store.saveSnapshot(bots, tasks)

            // Simulate app restart
            val reloaded = store.loadAndDowngradeStaleSending(defaultError = "Failed to send")
            // Ephemeral entry must not have been persisted
            assertEquals(2, reloaded.bots.size)
            assertEquals(1, reloaded.tasks.size)

            val downgradedBot = reloaded.bots.first { it.clientMsgId == "cid-sending" }
            assertEquals(MessageSendStatus.FAILED, downgradedBot.status)
            assertEquals("Failed to send", downgradedBot.error)
            assertEquals("profile:s1", downgradedBot.scope)

            val preservedFailedBot = reloaded.bots.first { it.clientMsgId == "cid-failed" }
            assertEquals(MessageSendStatus.FAILED, preservedFailedBot.status)
            assertEquals("HTTP 502", preservedFailedBot.error)
            assertEquals("profile:s2", preservedFailedBot.scope)

            val downgradedTask = reloaded.tasks.first()
            assertEquals(MessageSendStatus.FAILED, downgradedTask.status)
            assertEquals("Failed to send", downgradedTask.error)

            // Referenced attachment kept, orphan deleted
            assertNotNull(store.readAttachmentBytes(stagedName))
            assertFalse(File(attDir, "orphan_file.bin").exists())

            // Path traversal rejected
            assertNull(store.readAttachmentBytes("../message_outbox.json"))
            assertNull(store.readAttachmentBytes("sub/file.png"))

            // Remove scope cleans up entries and attachments for that scope only
            val (afterBots, afterTasks) = store.removeScope("profile:s1", reloaded.bots, reloaded.tasks)
            assertEquals(listOf("cid-failed"), afterBots.map { it.clientMsgId })
            assertTrue(afterTasks.isEmpty())
            assertNull(store.readAttachmentBytes(stagedName))
        } finally {
            tmpDir.deleteRecursively()
        }
    }

    @Test
    fun reconcileBotMessagesDeduplicatesByClientMsgIdAndQueuedItems() {
        val remoteM1 = ChatMessage(
            id = "srv-1",
            botId = "alpha",
            role = "user",
            text = "already delivered",
            createdAt = "2026-12-26T10:00:00Z",
            clientMsgId = "cid-delivered",
        )
        val staleLocalDelivered = botEntry(
            clientMsgId = "cid-delivered",
            text = "already delivered",
            createdAt = "2026-12-26T10:00:00Z",
        ).toChatMessage()
        val entryDelivered = botEntry(
            clientMsgId = "cid-delivered",
            text = "already delivered",
            createdAt = "2026-12-26T10:00:00Z",
        )
        val entryQueued = botEntry(
            clientMsgId = "cid-queued",
            text = "in server queue",
            createdAt = "2026-12-26T10:01:00Z",
        )
        val entryStillFailed = botEntry(
            clientMsgId = "cid-failed",
            text = "still failed",
            status = MessageSendStatus.FAILED,
            error = "Timeout",
            createdAt = "2026-12-26T10:02:00Z",
        )

        val res = reconcileBotMessagesWithOutbox(
            messages = listOf(remoteM1, staleLocalDelivered),
            outboxEntries = listOf(entryDelivered, entryQueued, entryStillFailed),
            queuedClientMsgIds = setOf("cid-queued"),
        )

        assertEquals(listOf("srv-1", "local_cid-failed"), res.messages.map { it.id })
        assertEquals(MessageSendStatus.FAILED, res.messages[1].sendStatus)
        assertEquals("Timeout", res.messages[1].sendError)
        assertEquals(listOf("cid-failed"), res.remainingOutbox.map { it.clientMsgId })
        assertEquals(setOf("cid-delivered", "cid-queued"), res.resolvedEntries.map { it.clientMsgId }.toSet())
    }

    @Test
    fun sseIncomingReplacesLocalPlaceholderInPlaceByClientMsgId() {
        val m0 = ChatMessage(id = "srv-0", botId = "alpha", role = "assistant", text = "hi", createdAt = "2026-12-26T09:59:00Z")
        val localSending = botEntry(
            clientMsgId = "cid-42",
            text = "my message",
            status = MessageSendStatus.SENDING,
            error = null,
            createdAt = "2026-12-26T10:00:00Z",
        ).toChatMessage()
        val incomingServer = ChatMessage(
            id = "srv-42",
            botId = "alpha",
            role = "user",
            text = "my message",
            createdAt = "2026-12-26T10:00:01Z",
            clientMsgId = "cid-42",
        )

        val (next, replaced) = replaceOrInsertIncomingWithClientMsgId(listOf(m0, localSending), incomingServer)
        assertTrue(replaced)
        assertEquals(listOf("srv-0", "srv-42"), next.map { it.id })
        assertNull(next[1].sendStatus)
        assertEquals("cid-42", next[1].clientMsgId)
    }

    @Test
    fun mergeFetchedAndCacheStripResolvedLocalMessagesAndNeverCacheSending() {
        val localA = botEntry(clientMsgId = "cid-a", text = "A", status = MessageSendStatus.SENDING, error = null).toChatMessage()
        val localB = botEntry(clientMsgId = "cid-b", text = "B", status = MessageSendStatus.FAILED, error = "err").toChatMessage()
        val srvA = ChatMessage(id = "srv-a", botId = "alpha", role = "user", text = "A", createdAt = "2026-12-26T10:00:00Z", clientMsgId = "cid-a")

        // prepareMessagesForCache must exclude local sending/failed entries
        val cached = prepareMessagesForCache(listOf(srvA, localA, localB))
        assertEquals(listOf("srv-a"), cached.map { it.id })

        // mergeFetchedMessages drops localA (same clientMsgId as srvA) and preserves unresolved localB
        val merged = mergeFetchedMessages(
            fetched = listOf(srvA),
            current = listOf(localA, localB),
            preFetchIds = setOf(localA.id, localB.id),
        )
        assertEquals(listOf("srv-a", "local_cid-b"), merged.messages.map { it.id })

        // mergeCachedWithInMemory likewise drops localA when srvA is already cached
        val hydrated = mergeCachedWithInMemory(cached = listOf(srvA), inMemory = listOf(localA, localB))
        assertEquals(listOf("srv-a", "local_cid-b"), hydrated.messages.map { it.id })
    }

    @Test
    fun reconcileTaskOutboxMatchesEventPayloadAndQueueClientMsgId() {
        val e1 = taskEntry(clientMsgId = "tcid-1", text = "one")
        val e2 = taskEntry(clientMsgId = "tcid-2", text = "two")
        val e3 = taskEntry(clientMsgId = "tcid-3", text = "three")
        val events = listOf(
            BotTaskEvent(
                seq = 10L,
                taskId = "tsk-1",
                botId = "alpha",
                eventType = "message",
                payload = JsonObject(
                    mapOf(
                        "role" to JsonPrimitive("user"),
                        "text" to JsonPrimitive("one"),
                        "clientMsgId" to JsonPrimitive("tcid-1"),
                    ),
                ),
                createdAt = "2026-12-26T10:00:05Z",
            ),
        )
        val res = reconcileTaskOutboxWithEvents(
            outboxEntries = listOf(e1, e2, e3),
            events = events,
            queuedClientMsgIds = setOf("tcid-2"),
        )
        assertEquals(listOf("tcid-3"), res.remainingOutbox.map { it.clientMsgId })
        assertEquals(setOf("tcid-1", "tcid-2"), res.resolvedEntries.map { it.clientMsgId }.toSet())
    }

    @Test
    fun parsesAttachmentExpired410WithMissingMediaIdsAndTimeoutErrors() {
        val body = """{"error":"attachment expired","code":"attachment_expired","missingMediaIds":["med_1","med_2"]}"""
        val parsed = parseHubErrorDetails(body.toByteArray(Charsets.UTF_8))
        assertEquals("attachment expired", parsed.message)
        assertEquals("attachment_expired", parsed.code)
        assertEquals(listOf("med_1", "med_2"), parsed.missingMediaIds)

        val ex = HubException(
            message = parsed.message ?: "HTTP 410",
            status = 410,
            code = parsed.code,
            missingMediaIds = parsed.missingMediaIds,
        )
        assertTrue(ex.isAttachmentExpired)
        assertTrue(isAttachmentExpiredError(ex))
        assertEquals(setOf("med_1", "med_2"), extractMissingMediaIds(ex))

        // Code-only detection (even if status differs)
        val codeOnly = HubException(message = "expired", status = 400, code = "attachment_expired")
        assertTrue(isAttachmentExpiredError(codeOnly))
        assertTrue(extractMissingMediaIds(codeOnly).isEmpty())

        // Non-expired error
        val other = HubException(message = "bad gateway", status = 502, code = "tunnel_bad_gateway")
        assertFalse(isAttachmentExpiredError(other))
        assertTrue(extractMissingMediaIds(other).isEmpty())

        // OkHttp callTimeout throws InterruptedIOException("timeout")
        L.lang = "en"
        assertEquals(L.t("netTimeout"), errText(InterruptedIOException("timeout"), "fallback"))
    }

    @Test
    fun modelsAndQueuedModeContractSerializeCleanly() {
        val resp = HubJson.decodeFromString<TextResp>(
            """{"async":true,"accepted":true,"messageId":"m-99","appliedMode":"queued_front","queueItemId":7,"deduplicated":true}""",
        )
        assertEquals(true, resp.accepted)
        assertEquals("m-99", resp.messageId)
        assertEquals("queued_front", resp.appliedMode)
        assertEquals(7L, resp.queueItemId)
        assertEquals(true, resp.deduplicated)

        assertTrue(isQueuedAppliedMode("queued"))
        assertTrue(isQueuedAppliedMode("queued_front"))
        assertFalse(isQueuedAppliedMode("steer"))
        assertFalse(isQueuedAppliedMode(null))

        val qItem = HubJson.decodeFromString<QueuedItem>(
            """{"id":5,"text":"hi","mode":"queue","clientMsgId":"cid-q5"}""",
        )
        assertEquals("cid-q5", qItem.clientMsgId)

        val msg = ChatMessage(
            id = "local_cid-1",
            role = "user",
            text = "retry me",
            clientMsgId = "cid-1",
            sendStatus = MessageSendStatus.FAILED,
            sendError = "Network unreachable",
        )
        val roundTripped = HubJson.decodeFromString<ChatMessage>(HubJson.encodeToString(msg))
        assertEquals(msg, roundTripped)
    }

    @Test
    fun sendPathsUseShortSendTimeoutAndStoreScope() {
        val dataDir = File("src/main/java/ai/pebble/android/data")
        val storeBotsKt = File(dataDir, "PebbleStoreBots.kt").readText()
        val apiClientKt = File(dataDir, "ApiClient.kt").readText()
        val chatScreenKt = File("src/main/java/ai/pebble/android/ui/chat/ChatScreen.kt").readText()
        val taskViewKt = File("src/main/java/ai/pebble/android/ui/desktop/StageTaskView.kt").readText()

        assertTrue(apiClientKt.contains("val sendMessageClient: OkHttpClient"))
        assertTrue(apiClientKt.contains(".callTimeout(20, TimeUnit.SECONDS)"))
        assertTrue(storeBotsKt.contains("sendTimeout = true"))
        assertFalse(storeBotsKt.contains("longTimeout = true"))
        assertTrue(chatScreenKt.contains("store.submitChatMessage("))
        assertTrue(taskViewKt.contains("store.submitTaskMessage("))
    }

    @Test
    fun legacyBackendWithoutClientMsgIdDeduplicatesAndPreservesRealFailures() {
        // 0. TextResp decodes echoed clientMsgId
        val echoed = HubJson.decodeFromString<TextResp>(
            """{"async":true,"accepted":true,"messageId":"m-echo","clientMsgId":"cid-echo-1","appliedMode":"started"}""",
        )
        assertEquals("cid-echo-1", echoed.clientMsgId)

        // 1. SSE arrives BEFORE HTTP response on legacy backend (no clientMsgId on server message)
        val sendingEntry = botEntry(
            clientMsgId = "cid-voice-1",
            text = "why does voice recognition start on release",
            status = MessageSendStatus.SENDING,
            error = null,
            createdAt = "2026-12-27T10:00:00Z",
        )
        val localSending = sendingEntry.toChatMessage()
        val legacyServerMsg = ChatMessage(
            id = "srv-legacy-1",
            botId = "alpha",
            role = "user",
            text = "why does voice recognition start on release",
            createdAt = "2026-12-27T10:00:01Z",
            clientMsgId = null,
        )

        val incomingRes = reconcileIncomingMessageWithLocal(listOf(localSending), legacyServerMsg)
        assertTrue(incomingRes.replaced)
        assertEquals("cid-voice-1", incomingRes.matchedClientMsgId)
        assertEquals(listOf("srv-legacy-1"), incomingRes.messages.map { it.id })
        assertNull(incomingRes.messages[0].sendStatus)

        // 2. Reconcile, fetch, cache, and delta all deduplicate legacy server echo without clientMsgId
        val recLegacy = reconcileBotMessagesWithOutbox(
            messages = listOf(localSending, legacyServerMsg),
            outboxEntries = listOf(sendingEntry),
        )
        assertEquals(listOf("srv-legacy-1"), recLegacy.messages.map { it.id })
        assertTrue(recLegacy.remainingOutbox.isEmpty())
        assertEquals(listOf("cid-voice-1"), recLegacy.resolvedEntries.map { it.clientMsgId })

        val fetchedMerged = mergeFetchedMessages(
            fetched = listOf(legacyServerMsg),
            current = listOf(localSending),
            preFetchIds = setOf(localSending.id),
        )
        assertEquals(listOf("srv-legacy-1"), fetchedMerged.messages.map { it.id })

        val cachedMerged = mergeCachedWithInMemory(
            cached = listOf(legacyServerMsg),
            inMemory = listOf(localSending),
        )
        assertEquals(listOf("srv-legacy-1"), cachedMerged.messages.map { it.id })

        val deltaMerged = combineDeltaMessages(
            existing = listOf(localSending),
            delta = listOf(legacyServerMsg),
        )
        assertEquals(listOf("srv-legacy-1"), deltaMerged.map { it.id })

        // 3. Orphaned failed placeholder (already removed from outbox) is dropped on reconcile
        val orphanFailed = botEntry(
            clientMsgId = "cid-orphan",
            text = "deleted failed",
            status = MessageSendStatus.FAILED,
            error = "Offline",
            createdAt = "2026-12-27T10:02:00Z",
        ).toChatMessage()
        val recOrphan = reconcileBotMessagesWithOutbox(
            messages = listOf(legacyServerMsg, orphanFailed),
            outboxEntries = emptyList(),
        )
        assertEquals(listOf("srv-legacy-1"), recOrphan.messages.map { it.id })

        // 4. Real failure MUST NOT be falsely swallowed:
        // 4a. Pre-existing earlier identical message in history before a second send failed
        val oldPing = ChatMessage(
            id = "srv-old-ping",
            botId = "alpha",
            role = "user",
            text = "ping",
            createdAt = "2026-12-27T10:00:00Z",
            clientMsgId = null,
        )
        val secondFailedEntry = botEntry(
            clientMsgId = "cid-ping-2",
            text = "ping",
            status = MessageSendStatus.FAILED,
            error = "Offline",
            createdAt = "2026-12-27T10:00:10Z",
        )
        val secondFailedMsg = secondFailedEntry.toChatMessage()

        val keepFailedFetch = mergeFetchedMessages(
            fetched = listOf(oldPing),
            current = listOf(oldPing, secondFailedMsg),
            preFetchIds = setOf(oldPing.id, secondFailedMsg.id),
        )
        assertEquals(listOf("srv-old-ping", "local_cid-ping-2"), keepFailedFetch.messages.map { it.id })

        val keepFailedOutbox = reconcileBotMessagesWithOutbox(
            messages = listOf(oldPing, secondFailedMsg),
            outboxEntries = listOf(secondFailedEntry),
        )
        assertEquals(listOf("srv-old-ping", "local_cid-ping-2"), keepFailedOutbox.messages.map { it.id })
        assertEquals(listOf("cid-ping-2"), keepFailedOutbox.remainingOutbox.map { it.clientMsgId })

        // 4b. Server message with a DIFFERENT non-empty clientMsgId must NOT swallow failed message
        val diffCidServer = ChatMessage(
            id = "srv-diff-cid",
            botId = "alpha",
            role = "user",
            text = "ping",
            createdAt = "2026-12-27T10:00:10.500Z",
            clientMsgId = "cid-ping-1",
        )
        val noCrossMatch = reconcileIncomingMessageWithLocal(listOf(secondFailedMsg), diffCidServer)
        assertFalse(noCrossMatch.replaced)
        assertEquals(listOf("local_cid-ping-2"), noCrossMatch.messages.map { it.id })

        // 4c. Different attachment count must NOT match
        val failedWithAtt = botEntry(
            clientMsgId = "cid-att-fail",
            text = "look",
            status = MessageSendStatus.FAILED,
            error = "Timeout",
            createdAt = "2026-12-27T10:05:00Z",
            attachments = listOf(
                OutboxAttachment(mediaId = "m-att", name = "a.png", mimeType = "image/png", isImage = true),
            ),
        ).toChatMessage()
        val serverNoAtt = ChatMessage(
            id = "srv-no-att",
            botId = "alpha",
            role = "user",
            text = "look",
            createdAt = "2026-12-27T10:05:01Z",
            clientMsgId = null,
        )
        assertFalse(reconcileIncomingMessageWithLocal(listOf(failedWithAtt), serverNoAtt).replaced)

        // 5. Legacy task event without clientMsgId reconciles matching sending task outbox entry
        val legacyTaskEntry = taskEntry(
            clientMsgId = "tcid-legacy-1",
            taskId = "tsk-legacy",
            text = "continue work",
            status = MessageSendStatus.SENDING,
            error = null,
            createdAt = "2026-12-27T10:10:00Z",
        )
        val legacyTaskEvent = BotTaskEvent(
            seq = 12L,
            taskId = "tsk-legacy",
            botId = "alpha",
            eventType = "message",
            payload = JsonObject(mapOf("role" to JsonPrimitive("user"), "text" to JsonPrimitive("continue work"))),
            createdAt = "2026-12-27T10:10:02Z",
        )
        val taskRec = reconcileTaskOutboxWithEvents(listOf(legacyTaskEntry), listOf(legacyTaskEvent))
        assertTrue(taskRec.remainingOutbox.isEmpty())
        assertEquals(listOf("tcid-legacy-1"), taskRec.resolvedEntries.map { it.clientMsgId })
    }

    @Test
    fun pendingUploadAttachmentsAllowOptimisticSendAndUpgradeToServerUrls() {
        assertTrue(isPendingOutboxMediaId(""))
        assertTrue(isPendingOutboxMediaId("pending_cid_0"))
        assertFalse(isPendingOutboxMediaId("med_real_1"))
        assertEquals("med_real_1", extractMediaIdFromPath("/api/media/med_real_1?thumb=320"))
        assertEquals("pending_cid_0", extractMediaIdFromPath("/api/media/pending_cid_0"))

        val loadingFromDisk = PendingAttachment(id = "a1", name = "photo.jpg", isImage = true, uploading = true, uploadBytes = null, media = null)
        val uploadingOverNet = PendingAttachment(id = "a2", name = "photo.jpg", isImage = true, uploading = true, uploadBytes = byteArrayOf(1, 2, 3), media = null)
        val failedAtt = PendingAttachment(id = "a3", name = "bad.jpg", isImage = true, uploading = false, uploadBytes = byteArrayOf(1), error = "Upload failed")

        assertTrue(hasBlockingAttachmentLoad(listOf(loadingFromDisk)))
        assertFalse(hasBlockingAttachmentLoad(listOf(uploadingOverNet)))
        assertEquals(listOf("a2"), sendableAttachments(listOf(loadingFromDisk, uploadingOverNet, failedAtt)).map { it.id })

        // Confirming an image message must upgrade local placeholder URLs to real server /api/media/... URLs (never pebble-outbox://)
        val entryWithUploadedAtt = botEntry(
            clientMsgId = "cid-img-1",
            text = "",
            status = MessageSendStatus.SENDING,
            error = null,
            attachments = listOf(
                OutboxAttachment(
                    mediaId = "srv_img_1",
                    name = "photo.png",
                    mimeType = "image/png",
                    isImage = true,
                    url = "/api/media/srv_img_1",
                    localFileName = "staged_0_photo.png",
                ),
            ),
        )
        val localWithOutboxUrl = entryWithUploadedAtt.toChatMessage().copy(
            media = listOf(
                MessageMedia(
                    id = "pending_cid-img-1_0",
                    kind = "image",
                    url = "pebble-outbox://staged_0_photo.png",
                    mimeType = "image/png",
                    name = "photo.png",
                ),
            ),
        )
        val confirmed = upgradeLocalMessageOnConfirm(localWithOutboxUrl, "srv_msg_9", entryWithUploadedAtt)
        assertEquals("srv_msg_9", confirmed.id)
        assertNull(confirmed.sendStatus)
        assertNull(confirmed.sendError)
        assertEquals(listOf("srv_img_1"), confirmed.media?.map { it.id })
        assertEquals(listOf("/api/media/srv_img_1"), confirmed.media?.map { it.url })

        // UI sending-state contracts for Android bubbles and sub-bot task rows
        val bubbleKt = File("src/main/java/ai/pebble/android/ui/chat/MessageBubble.kt").readText()
        val taskKt = File("src/main/java/ai/pebble/android/ui/desktop/StageTaskView.kt").readText()
        assertTrue(bubbleKt.contains("alpha = if (isSending) 0.78f else 1f"))
        assertTrue(bubbleKt.contains("CircularProgressIndicator(modifier = Modifier.size(11.dp)"))
        assertTrue(taskKt.contains("alpha = if (isSending) 0.78f else 1f"))
        assertTrue(taskKt.contains("CircularProgressIndicator(modifier = Modifier.size(11.dp)"))
    }

    @Test
    fun monotonicOutboxPureProjectionAndZeroBubbleDisappearance() {
        // 1. Unified classifySendResponse predicate
        val q1 = classifySendResponse(accepted = true, appliedMode = "queued", queueItemId = 42L, messageId = null)
        assertTrue(q1.isQueued && !q1.isInstantCommand && q1.queueItemId == 42L)
        val q2 = classifySendResponse(accepted = true, appliedMode = "queued_front", queueItemId = 0L, messageId = null)
        assertTrue(q2.isQueued && !q2.isInstantCommand)
        val q3 = classifySendResponse(accepted = true, appliedMode = null, queueItemId = 7L, messageId = null)
        assertTrue(q3.isQueued && q3.queueItemId == 7L)
        val cmd = classifySendResponse(accepted = false, appliedMode = null, queueItemId = null, messageId = null)
        assertTrue(!cmd.isQueued && cmd.isInstantCommand)
        val direct = classifySendResponse(accepted = true, appliedMode = "started", queueItemId = null, messageId = "m_srv_1")
        assertTrue(!direct.isQueued && !direct.isInstantCommand && direct.serverMsgId == "m_srv_1")

        // 2. Pure projection: accepted_queued -> QueuedTray -> dequeued gap -> durable retired
        val entry = OutboxBotEntry(
            scope = "profile:s1",
            botId = "alpha",
            clientMsgId = "cid_q1",
            text = "follow up",
            mode = "queue",
            createdAt = "2026-12-27T11:00:00Z",
            status = MessageSendStatus.ACCEPTED_QUEUED,
            queueItemId = 42L,
        )
        // Before bot_status arrives -> visible in message list
        val beforeStatus = projectBotMessages(durable = emptyList(), queuedItems = emptyList(), outboxEntries = listOf(entry), serverSupportsClientMsgIDEcho = true)
        assertEquals(1, beforeStatus.size)
        assertEquals(MessageSendStatus.ACCEPTED_QUEUED, beforeStatus[0].sendStatus)

        // While QueuedTray owns it -> hidden from message list
        val trayItem = QueuedItem(id = 42L, text = "follow up", mode = "queue", kind = "user", clientMsgId = "cid_q1")
        val whileInTray = projectBotMessages(durable = emptyList(), queuedItems = listOf(trayItem), outboxEntries = listOf(entry), serverSupportsClientMsgIDEcho = true)
        assertEquals(0, whileInTray.size)

        // Dequeued before durable arrives -> seamlessly falls back into message list!
        val dequeuedGap = projectBotMessages(durable = emptyList(), queuedItems = emptyList(), outboxEntries = listOf(entry), serverSupportsClientMsgIDEcho = true)
        assertEquals(1, dequeuedGap.size)
        assertEquals("cid_q1", dequeuedGap[0].clientMsgId)

        // Durable arrives -> retired, only durable shown
        val durable = ChatMessage(id = "m_dur_42", botId = "alpha", role = "user", text = "follow up", createdAt = "2026-12-27T11:00:05Z", clientMsgId = "cid_q1")
        val afterDurable = projectBotMessages(durable = listOf(durable), queuedItems = emptyList(), outboxEntries = listOf(entry), serverSupportsClientMsgIDEcho = true)
        assertEquals(1, afterDurable.size)
        assertEquals("m_dur_42", afterDurable[0].id)

        // 3. Disk persistence excludes accepted entries so cold start never turns them into FAILED
        val tmpDir = Files.createTempDirectory("pebble-outbox-mono").toFile()
        try {
            val store = MessageOutboxStore(File(tmpDir, "outbox.json"), File(tmpDir, "att"))
            store.saveSnapshot(listOf(entry), emptyList())
            val reloaded = store.loadAndDowngradeStaleSending("failed")
            assertTrue(reloaded.bots.isEmpty())
        } finally {
            tmpDir.deleteRecursively()
        }

        // 4. mergeFetchedMessages protects ACCEPTED_DURABLE_PENDING IDs & enforces exact matching when chat.client_msg_id_echo is on
        val m1 = ChatMessage(id = "m1", botId = "alpha", role = "user", text = "old", createdAt = "2026-12-27T10:00:00Z")
        val pendingSrv = ChatMessage(id = "m_srv_pending", botId = "alpha", role = "user", text = "just sent", createdAt = "2026-12-27T10:00:05Z", clientMsgId = "cid_p1")
        val merged = mergeFetchedMessages(
            fetched = listOf(m1),
            current = listOf(m1, pendingSrv),
            preFetchIds = setOf("m1", "m_srv_pending"),
            protectedIds = setOf("m_srv_pending"),
            protectedClientMsgIds = setOf("cid_p1"),
            serverSupportsClientMsgIDEcho = true,
        )
        assertEquals(listOf("m1", "m_srv_pending"), merged.messages.map { it.id })

        // 5. Sub-bot task outbox pure projection
        val taskEntry = OutboxTaskEntry(
            scope = "profile:s1",
            botId = "alpha",
            taskId = "tsk_1",
            clientMsgId = "tc_1",
            text = "subbot follow-up",
            mode = "queue",
            createdAt = "2026-12-27T11:02:00Z",
            status = MessageSendStatus.ACCEPTED_QUEUED,
            queueItemId = 88L,
        )
        val taskTray = QueuedItem(id = 88L, text = "subbot follow-up", mode = "queue", kind = "user", clientMsgId = "tc_1")
        assertEquals(0, projectTaskOutboxEntries(emptyList(), listOf(taskTray), listOf(taskEntry), serverSupportsClientMsgIDEcho = true).size)
        assertEquals(1, projectTaskOutboxEntries(emptyList(), emptyList(), listOf(taskEntry), serverSupportsClientMsgIDEcho = true).size)

        // 6. >64KB sliding tail in mergeLiveTurnStatus & reduceTurnChunkEvent never freezes
        val full = "A".repeat(MAX_LIVE_TEXT_CHARS)
        val existingLive = LiveTurn(turnId = "t_long", sessionId = "s1", turn = 1, text = full, segmentSeq = 1L, interimKind = "prose", interimText = full, interimOrder = 1L)
        val nextTail = "A".repeat(MAX_LIVE_TEXT_CHARS - 8) + "TAIL_END"
        val mergedStatus = mergeLiveTurnStatus(existingLive, existingLive.copy(text = nextTail, interimText = nextTail))
        assertNotNull(mergedStatus)
        assertTrue(mergedStatus!!.text!!.endsWith("TAIL_END"))
        assertTrue(mergedStatus.interimText!!.endsWith("TAIL_END"))
        val chunked = reduceTurnChunkEvent(
            existingLive,
            JsonObject(
                mapOf(
                    "turnId" to JsonPrimitive("t_long"),
                    "sessionId" to JsonPrimitive("s1"),
                    "turn" to JsonPrimitive(1),
                    "chunk" to JsonPrimitive("CHUNK_OK"),
                    "segmentSeq" to JsonPrimitive(1L),
                    "interimKind" to JsonPrimitive("prose"),
                ),
            ),
        )
        assertNotNull(chunked)
        assertTrue(chunked!!.text!!.endsWith("CHUNK_OK"))
        assertTrue(chunked.interimText!!.endsWith("CHUNK_OK"))

        // 7. QueuedTray 0ms reveal & deterministic anchor tests
        assertEquals(0L, ai.pebble.android.ui.chat.QUEUE_REVEAL_DELAY_MS)
        val u1 = ChatMessage(id = "u1", botId = "alpha", sessionId = "s1", turn = 5, role = "user", text = "first", createdAt = "2026-12-27T10:00:00Z")
        val a1 = ChatMessage(id = "a1", botId = "alpha", sessionId = "s1", turn = 5, role = "assistant", text = "mid", createdAt = "2026-12-27T10:00:02Z")
        val u2 = ChatMessage(id = "u2", botId = "alpha", sessionId = "s1", turn = 5, role = "user", text = "second", createdAt = "2026-12-27T10:00:05Z")
        val entries = listOf(
            ai.pebble.android.ui.chat.TimelineEntry.Message(u1),
            ai.pebble.android.ui.chat.TimelineEntry.Message(a1),
            ai.pebble.android.ui.chat.TimelineEntry.Message(u2),
        )
        val startMs = parseIsoInstant("2026-12-27T10:00:00.500Z")!!.toEpochMilli()
        assertEquals(2, ai.pebble.android.ui.chat.findLiveTurnInsertIndex(entries, "s1", 5, 0, startMs, "a1", deterministicAnchor = true))
        assertEquals(3, ai.pebble.android.ui.chat.findLiveTurnInsertIndex(entries, "s1", 5, 1, startMs, "m_evicted", deterministicAnchor = true))
        assertEquals(3, ai.pebble.android.ui.chat.findLiveTurnInsertIndex(entries, "s1", 5, 0, startMs, null, deterministicAnchor = true))
    }

    @Test
    fun acceptedQueuedClearsSteeredProjectsAppliedModeAndFiltersPersistedQueueItems() {
        val degradedSteer = OutboxBotEntry(
            scope = "profile:s1",
            botId = "alpha",
            clientMsgId = "cid_qf",
            text = "steer degraded to front",
            mode = "steer",
            createdAt = "2026-12-29T10:00:00Z",
            status = MessageSendStatus.ACCEPTED_QUEUED,
            queueItemId = 99L,
            appliedMode = "queued_front",
        )
        val queuedMsg = degradedSteer.toChatMessage()
        assertNull(queuedMsg.steered)
        assertEquals("queued_front", queuedMsg.appliedMode)
        assertEquals(MessageSendStatus.ACCEPTED_QUEUED, queuedMsg.sendStatus)

        val steeredSending = degradedSteer.copy(status = MessageSendStatus.SENDING, appliedMode = null)
        assertEquals(true, steeredSending.toChatMessage().steered)

        val qPersisted = QueuedItem(id = 1L, text = "already persisted", mode = "queue", kind = "user", clientMsgId = "cid_done")
        val qPending = QueuedItem(id = 2L, text = "still queued", mode = "queued_front", kind = "user", clientMsgId = "cid_wait")
        val qNoCid = QueuedItem(id = 3L, text = "legacy item", mode = "queue", kind = "user", clientMsgId = null)
        val durableMsgs = listOf(
            ChatMessage(id = "srv_1", botId = "alpha", role = "user", text = "already persisted", clientMsgId = "cid_done"),
            ChatMessage(id = "local_cid_wait", botId = "alpha", role = "user", text = "still queued", clientMsgId = "cid_wait", sendStatus = MessageSendStatus.ACCEPTED_QUEUED),
        )
        val filteredBotQueue = filterUnpersistedQueuedItems(listOf(qPersisted, qPending, qNoCid), durableMsgs)
        assertEquals(listOf(2L, 3L), filteredBotQueue.map { it.id })

        val taskEvents = listOf(
            BotTaskEvent(
                seq = 5L,
                taskId = "tsk_1",
                botId = "alpha",
                eventType = "message",
                payload = JsonObject(mapOf("role" to JsonPrimitive("user"), "text" to JsonPrimitive("already persisted"), "clientMsgId" to JsonPrimitive("cid_done"))),
                createdAt = "2026-12-29T10:00:01Z",
            ),
        )
        val filteredTaskQueue = filterUnpersistedTaskQueuedItems(listOf(qPersisted, qPending, qNoCid), taskEvents)
        assertEquals(listOf(2L, 3L), filteredTaskQueue.map { it.id })
    }

    @Test
    fun localDeleteAndCrossDeviceDeleteViaSeenInServerQueueNeverResurrectGhostBubbles() {
        val entry = OutboxBotEntry(
            scope = "profile:s1",
            botId = "alpha",
            clientMsgId = "cid_q_del",
            text = "original queued text",
            mode = "queue",
            createdAt = "2026-12-29T12:00:00Z",
            status = MessageSendStatus.ACCEPTED_QUEUED,
            queueItemId = 77L,
            appliedMode = "queued",
            seenInServerQueue = false,
        )

        // Path (a): Local delete immediately retires matching outbox entry so empty server queue never resurrects it
        val (afterLocalDelete, locallyRemoved) = retireBotOutboxEntriesByQueueId(
            entries = listOf(entry),
            scope = "profile:s1",
            botId = "alpha",
            itemId = 77L,
            clientMsgId = "cid_q_del",
        )
        assertTrue(afterLocalDelete.isEmpty())
        assertEquals(listOf("cid_q_del"), locallyRemoved.map { it.clientMsgId })
        assertTrue(projectBotMessages(durable = emptyList(), queuedItems = emptyList(), outboxEntries = afterLocalDelete, serverSupportsClientMsgIDEcho = true).isEmpty())

        // Path (b): Cross-device delete via seenInServerQueue
        // Step 1: Before server queue ever reports it, empty snapshot keeps entry alive
        val preObserve = syncBotOutboxWithServerQueue(listOf(entry), emptyList())
        assertFalse(preObserve.changed)
        assertEquals(1, preObserve.updatedOutbox.size)
        assertFalse(preObserve.updatedOutbox[0].seenInServerQueue)
        assertEquals(1, projectBotMessages(emptyList(), emptyList(), preObserve.updatedOutbox, serverSupportsClientMsgIDEcho = true).size)

        // Step 2: Observed in authoritative serverQueuedItems -> seenInServerQueue becomes true, QueuedTray owns it
        val trayItem = QueuedItem(id = 77L, text = "original queued text", mode = "queue", kind = "user", clientMsgId = "cid_q_del")
        val observed = syncBotOutboxWithServerQueue(preObserve.updatedOutbox, listOf(trayItem))
        assertTrue(observed.changed)
        assertTrue(observed.retiredEntries.isEmpty())
        assertTrue(observed.updatedOutbox[0].seenInServerQueue)
        assertEquals(0, projectBotMessages(emptyList(), listOf(trayItem), observed.updatedOutbox, serverSupportsClientMsgIDEcho = true).size)

        // Defense-in-depth: even before outbox retirement propagates, projectBotMessages never resurrects seenInServerQueue entry
        assertEquals(0, projectBotMessages(emptyList(), emptyList(), observed.updatedOutbox, serverSupportsClientMsgIDEcho = true).size)

        // Step 3: Subsequent authoritative serverQueuedItems drops it (cross-device delete, no durable arrived) -> retired immediately
        val afterRemoteDelete = syncBotOutboxWithServerQueue(observed.updatedOutbox, emptyList())
        assertTrue(afterRemoteDelete.changed)
        assertTrue(afterRemoteDelete.updatedOutbox.isEmpty())
        assertEquals(listOf("cid_q_del"), afterRemoteDelete.retiredEntries.map { it.clientMsgId })
        assertTrue(projectBotMessages(emptyList(), emptyList(), afterRemoteDelete.updatedOutbox, serverSupportsClientMsgIDEcho = true).isEmpty())

        // Race: SENDING observes item in server queue, then remote deletes it before POST returns ACCEPTED_QUEUED
        val sendingEntry = entry.copy(status = MessageSendStatus.SENDING, queueItemId = null, seenInServerQueue = false)
        val sendingObserved = syncBotOutboxWithServerQueue(listOf(sendingEntry), listOf(trayItem))
        assertTrue(sendingObserved.updatedOutbox[0].seenInServerQueue)
        assertTrue(sendingObserved.retiredEntries.isEmpty())
        val sendingAfterRemoteDelete = syncBotOutboxWithServerQueue(sendingObserved.updatedOutbox, emptyList())
        // SENDING is never retired by queue snapshot until POST settles
        assertEquals(1, sendingAfterRemoteDelete.updatedOutbox.size)
        val postSettled = sendingAfterRemoteDelete.updatedOutbox[0].copy(status = MessageSendStatus.ACCEPTED_QUEUED, queueItemId = 77L)
        val retiredOnSettle = syncBotOutboxWithServerQueue(listOf(postSettled), emptyList())
        assertTrue(retiredOnSettle.updatedOutbox.isEmpty())
        assertEquals(listOf("cid_q_del"), retiredOnSettle.retiredEntries.map { it.clientMsgId })

        // Same lifecycle for Sub-Bot Task outbox (local delete + cross-device delete)
        val tEntry = OutboxTaskEntry(
            scope = "profile:s1",
            botId = "alpha",
            taskId = "tsk_9",
            clientMsgId = "tcid_9",
            text = "task queued",
            mode = "queue",
            createdAt = "2026-12-29T12:00:00Z",
            status = MessageSendStatus.ACCEPTED_QUEUED,
            queueItemId = 90L,
            appliedMode = "queued",
        )
        val (taskAfterLocalDel, taskRemoved) = retireTaskOutboxEntriesByQueueId(listOf(tEntry), "profile:s1", "tsk_9", 90L, "tcid_9")
        assertTrue(taskAfterLocalDel.isEmpty())
        assertEquals(1, taskRemoved.size)

        val tTray = QueuedItem(id = 90L, text = "task queued", mode = "queue", kind = "user", clientMsgId = "tcid_9")
        val tObserved = syncTaskOutboxWithServerQueue(listOf(tEntry), listOf(tTray))
        assertTrue(tObserved.updatedOutbox[0].seenInServerQueue)
        assertTrue(projectTaskOutboxEntries(emptyList(), emptyList(), tObserved.updatedOutbox, serverSupportsClientMsgIDEcho = true).isEmpty())
        val tAfterRemoteDel = syncTaskOutboxWithServerQueue(tObserved.updatedOutbox, emptyList())
        assertTrue(tAfterRemoteDel.updatedOutbox.isEmpty())
        assertEquals(listOf("tcid_9"), tAfterRemoteDel.retiredEntries.map { it.clientMsgId })
    }

    @Test
    fun queueEditWritebackUpdatesOutboxTextAndModeWithoutStaleFlash() {
        val botOutbox = listOf(
            OutboxBotEntry(
                scope = "profile:s1",
                botId = "alpha",
                clientMsgId = "cid_edit_1",
                text = "stale draft",
                mode = "queue",
                createdAt = "2026-12-29T12:05:00Z",
                status = MessageSendStatus.ACCEPTED_QUEUED,
                queueItemId = 101L,
                appliedMode = "queued",
            ),
        )
        val editedByQueueId = updateBotOutboxTextByQueueId(
            entries = botOutbox,
            scope = "profile:s1",
            botId = "alpha",
            itemId = 101L,
            clientMsgId = null,
            newText = "freshly edited text",
        )
        assertEquals("freshly edited text", editedByQueueId[0].text)
        assertEquals(101L, editedByQueueId[0].toChatMessage().queueItemId)

        val editedByClientMsgId = updateBotOutboxTextByQueueId(
            entries = botOutbox,
            scope = "profile:s1",
            botId = "alpha",
            itemId = 0L,
            clientMsgId = "cid_edit_1",
            newText = "edited by cid",
        )
        assertEquals("edited by cid", editedByClientMsgId[0].text)

        val promotedFront = updateBotOutboxAppliedModeByQueueId(
            entries = editedByQueueId,
            scope = "profile:s1",
            botId = "alpha",
            itemId = 101L,
            appliedMode = "queued_front",
        )
        assertEquals("queued_front", promotedFront[0].appliedMode)

        // Cross-device edit reflected in serverQueuedItems also syncs back to outbox
        val remoteEditedTray = QueuedItem(id = 101L, text = "edited on desktop", mode = "queued_front", kind = "user", clientMsgId = "cid_edit_1")
        val synced = syncBotOutboxWithServerQueue(botOutbox, listOf(remoteEditedTray))
        assertTrue(synced.changed)
        assertEquals("edited on desktop", synced.updatedOutbox[0].text)
        assertEquals("queued_front", synced.updatedOutbox[0].appliedMode)
        assertTrue(synced.updatedOutbox[0].seenInServerQueue)

        // Task outbox edit writeback & mode update
        val taskOutbox = listOf(
            OutboxTaskEntry(
                scope = "profile:s1",
                botId = "alpha",
                taskId = "tsk_e1",
                clientMsgId = "tcid_e1",
                text = "old task text",
                mode = "queue",
                createdAt = "2026-12-29T12:05:00Z",
                status = MessageSendStatus.ACCEPTED_QUEUED,
                queueItemId = 202L,
                appliedMode = "queued",
            ),
        )
        val editedTask = updateTaskOutboxTextByQueueId(taskOutbox, "profile:s1", "tsk_e1", 202L, "tcid_e1", "new task text")
        assertEquals("new task text", editedTask[0].text)
        val promotedTask = updateTaskOutboxAppliedModeByQueueId(editedTask, "profile:s1", "tsk_e1", 202L, "tcid_e1", "queued_front")
        assertEquals("queued_front", promotedTask[0].appliedMode)
    }
}
