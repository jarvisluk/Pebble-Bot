import Foundation
import XCTest
@testable import Pebble

@MainActor
final class MessageOutboxXCTests: XCTestCase {
    private func makeTempDir(_ suffix: String) -> URL {
        let dir = FileManager.default.temporaryDirectory
            .appendingPathComponent("pebble-outbox-xctest-\(suffix)-\(UUID().uuidString)", isDirectory: true)
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        return dir
    }

    private func makeMessage(
        id: String,
        role: String = "user",
        text: String = "hello",
        createdAt: String = "2026-12-26T10:00:00Z",
        clientMsgId: String? = nil,
        sendStatus: MessageSendStatus? = nil,
        sendError: String? = nil
    ) -> ChatMessage {
        ChatMessage(
            id: id,
            botId: "alpha",
            sessionId: "s1",
            turn: 1,
            role: role,
            from: nil,
            to: nil,
            text: text,
            media: nil,
            stage: nil,
            createdAt: createdAt,
            tools: nil,
            durationMs: nil,
            costUsd: nil,
            contextTokens: nil,
            cacheReadTokens: nil,
            cacheWriteTokens: nil,
            cacheHitRate: nil,
            rotation: nil,
            clientMsgId: clientMsgId,
            sendStatus: sendStatus,
            sendError: sendError
        )
    }

    private func makeEntry(
        clientMsgId: String,
        scope: String = "profile:s1",
        targetKind: String = "bot",
        targetId: String = "alpha",
        botId: String = "alpha",
        text: String = "hello",
        mediaIds: [String] = [],
        media: [MessageMedia] = [],
        attachments: [OutboxAttachmentRef] = [],
        status: MessageSendStatus = .sending,
        error: String? = nil,
        createdAt: String = "2026-12-26T10:00:05Z"
    ) -> OutboxEntry {
        OutboxEntry(
            clientMsgId: clientMsgId,
            scope: scope,
            targetKind: targetKind,
            targetId: targetId,
            botId: botId,
            text: text,
            mediaIds: mediaIds,
            media: media,
            attachments: attachments,
            mode: nil,
            replyTo: nil,
            status: status,
            error: error,
            createdAt: createdAt
        )
    }

    func testRemoteJSONDecodingSupportsClientMsgIdAndLeavesLocalStatusNil() throws {
        let remoteMsgJSON = Data(#"{"id":"m_100","botId":"alpha","role":"user","text":"hi","clientMsgId":"cmsg_abc","createdAt":"2026-12-26T10:00:00Z"}"#.utf8)
        let decoded = try JSONDecoder().decode(ChatMessage.self, from: remoteMsgJSON)
        XCTAssertEqual(decoded.id, "m_100")
        XCTAssertEqual(decoded.clientMsgId, "cmsg_abc")
        XCTAssertNil(decoded.sendStatus)
        XCTAssertNil(decoded.sendError)
        XCTAssertFalse(decoded.isLocalOutboxPlaceholder)

        let legacyMsgJSON = Data(#"{"id":"m_101","botId":"alpha","role":"assistant","text":"ok"}"#.utf8)
        let legacy = try JSONDecoder().decode(ChatMessage.self, from: legacyMsgJSON)
        XCTAssertNil(legacy.clientMsgId)
        XCTAssertNil(legacy.sendStatus)

        let queuedJSON = Data(#"{"id":42,"text":"queued","mode":"queue","priority":0,"clientMsgId":"cmsg_q1"}"#.utf8)
        let queued = try JSONDecoder().decode(QueuedItem.self, from: queuedJSON)
        XCTAssertEqual(queued.clientMsgId, "cmsg_q1")

        let respJSON = Data(#"{"accepted":true,"messageId":"m_200","appliedMode":"queued","queueItemId":7,"deduplicated":true}"#.utf8)
        let resp = try JSONDecoder().decode(TextResp.self, from: respJSON)
        XCTAssertEqual(resp.accepted, true)
        XCTAssertEqual(resp.messageId, "m_200")
        XCTAssertEqual(resp.appliedMode, "queued")
        XCTAssertEqual(resp.queueItemId, 7)
        XCTAssertEqual(resp.deduplicated, true)
    }

    func testOutboxPersistenceIsolationColdStartDowngradeAndAttachmentCleanup() {
        let baseDir = makeTempDir("persist")
        let attDir = makeTempDir("att")
        defer {
            try? FileManager.default.removeItem(at: baseDir)
            try? FileManager.default.removeItem(at: attDir)
        }

        let store1 = MessageOutboxStore(baseDirectory: baseDir, attachmentsDirectory: attDir)
        let savedFile = store1.saveAttachmentData(Data("image-bytes".utf8), clientMsgId: "cmsg_1", index: 0, filename: "photo.png")
        XCTAssertNotNil(savedFile)
        XCTAssertEqual(store1.loadAttachmentData(localFileName: savedFile), Data("image-bytes".utf8))

        let attRef = OutboxAttachmentRef(
            mediaId: "att_1",
            filename: "photo.png",
            mimeType: "image/png",
            isImage: true,
            size: 11,
            localFileName: savedFile
        )
        let media = MessageMedia(id: "att_1", kind: "image", url: "/api/media/att_1", mimeType: "image/png", name: "photo.png", alt: nil, size: 11)

        let sendingEntry = makeEntry(
            clientMsgId: "cmsg_1",
            scope: "profile:s1",
            targetKind: "bot",
            targetId: "alpha",
            text: "in flight",
            mediaIds: ["att_1"],
            media: [media],
            attachments: [attRef],
            status: .sending
        )
        let failedEntry = makeEntry(
            clientMsgId: "cmsg_2",
            scope: "profile:s1",
            targetKind: "bot",
            targetId: "alpha",
            text: "already failed",
            status: .failed,
            error: "Timed out"
        )
        let otherScopeEntry = makeEntry(
            clientMsgId: "cmsg_3",
            scope: "profile:s2",
            targetKind: "bot",
            targetId: "alpha",
            text: "other server",
            status: .failed
        )
        let taskEntry = makeEntry(
            clientMsgId: "cmsg_t1",
            scope: "profile:s1",
            targetKind: "task",
            targetId: "tsk_9",
            botId: "alpha",
            text: "sub-bot follow-up",
            status: .sending
        )

        store1.upsertEntry(sendingEntry)
        store1.upsertEntry(failedEntry)
        store1.upsertEntry(otherScopeEntry)
        store1.upsertEntry(taskEntry)

        // Same process load keeps active .sending untouched
        let sameSession = store1.loadEntries(scope: "profile:s1", targetKind: "bot", targetId: "alpha")
        XCTAssertEqual(sameSession.first(where: { $0.clientMsgId == "cmsg_1" })?.status, .sending)

        // Fresh store instance simulates cold app restart: .sending must downgrade to .failed
        let store2 = MessageOutboxStore(baseDirectory: baseDir, attachmentsDirectory: attDir)
        let afterRestartBot = store2.loadEntries(scope: "profile:s1", targetKind: "bot", targetId: "alpha")
        XCTAssertEqual(afterRestartBot.count, 2)
        XCTAssertEqual(afterRestartBot.first(where: { $0.clientMsgId == "cmsg_1" })?.status, .failed)
        XCTAssertEqual(afterRestartBot.first(where: { $0.clientMsgId == "cmsg_2" })?.status, .failed)
        XCTAssertEqual(afterRestartBot.first(where: { $0.clientMsgId == "cmsg_2" })?.error, "Timed out")

        let afterRestartOtherScope = store2.loadEntries(scope: "profile:s2", targetKind: "bot", targetId: "alpha")
        XCTAssertEqual(afterRestartOtherScope.map(\.clientMsgId), ["cmsg_3"])

        let afterRestartTask = store2.loadEntries(scope: "profile:s1", targetKind: "task", targetId: "tsk_9")
        XCTAssertEqual(afterRestartTask.count, 1)
        XCTAssertEqual(afterRestartTask[0].status, .failed)

        // Removing confirmed/deleted entry cleans up persisted attachment file
        let removed = store2.removeEntries(clientMsgIds: ["cmsg_1"], scope: "profile:s1", targetKind: "bot", targetId: "alpha")
        XCTAssertEqual(removed.remaining.map(\.clientMsgId), ["cmsg_2"])
        XCTAssertEqual(removed.removed.map(\.clientMsgId), ["cmsg_1"])
        XCTAssertNil(store2.loadAttachmentData(localFileName: savedFile))
    }

    func testClientMsgIdReconciliationDedupAcrossFetchCacheDeltaAndTaskEvents() {
        let durableConfirmed = makeMessage(
            id: "m_srv_1",
            role: "user",
            text: "confirmed",
            createdAt: "2026-12-26T10:00:05Z",
            clientMsgId: "cmsg_done"
        )
        let localConfirmed = makeMessage(
            id: OutboxEntry.localMessageId(for: "cmsg_done"),
            role: "user",
            text: "confirmed",
            createdAt: "2026-12-26T10:00:05Z",
            clientMsgId: "cmsg_done",
            sendStatus: .sending
        )
        let localFailed = makeMessage(
            id: OutboxEntry.localMessageId(for: "cmsg_fail"),
            role: "user",
            text: "still failed",
            createdAt: "2026-12-26T10:00:10Z",
            clientMsgId: "cmsg_fail",
            sendStatus: .failed,
            sendError: "Offline"
        )
        let entryDone = makeEntry(clientMsgId: "cmsg_done", text: "confirmed", status: .sending, createdAt: "2026-12-26T10:00:05Z")
        let entryQueued = makeEntry(clientMsgId: "cmsg_queued", text: "queued", status: .sending, createdAt: "2026-12-26T10:00:08Z")
        let entryFail = makeEntry(clientMsgId: "cmsg_fail", text: "still failed", status: .failed, error: "Offline", createdAt: "2026-12-26T10:00:10Z")

        // 1. Outbox reconciliation drops confirmed & queued, keeps failed
        let rec = MessageOutboxLogic.reconcileBotMessages(
            messages: [durableConfirmed, localConfirmed],
            outbox: [entryDone, entryQueued, entryFail],
            queuedClientMsgIds: ["cmsg_queued"]
        )
        XCTAssertEqual(rec.reconciledClientMsgIds, Set(["cmsg_done", "cmsg_queued"]))
        XCTAssertEqual(rec.remainingOutbox.map(\.clientMsgId), ["cmsg_fail"])
        XCTAssertEqual(rec.messages.map(\.id), ["m_srv_1", "local_cmsg_fail"])

        // 2. mergeFetchedMessages drops stale local placeholder matching fetched clientMsgId, preserves failed
        let (mergedFetched, _) = mergeFetchedMessages(
            fetched: [durableConfirmed],
            current: [localConfirmed, localFailed],
            preFetchIds: Set([localConfirmed.id, localFailed.id])
        )
        XCTAssertEqual(mergedFetched.map(\.id), ["m_srv_1", "local_cmsg_fail"])

        // 3. combineDeltaMessagesList strips matched local placeholder when delta arrives
        let combinedDelta = combineDeltaMessagesList(
            existing: [localConfirmed, localFailed],
            delta: [durableConfirmed]
        )
        XCTAssertEqual(combinedDelta.map(\.id), ["local_cmsg_fail", "m_srv_1"])

        // 4. prepareMessagesForCache strips synthetic local outbox messages
        let cachePrepared = prepareMessagesForCache([durableConfirmed, localConfirmed, localFailed])
        XCTAssertEqual(cachePrepared.map(\.id), ["m_srv_1"])

        // 5. computeReadUserMessageIds never marks sending/failed messages as read
        let reply = makeMessage(id: "m_bot_1", role: "assistant", text: "ok", createdAt: "2026-12-26T10:00:20Z")
        let readIds = computeReadUserMessageIds(messages: [durableConfirmed, localFailed, reply], liveTurn: nil)
        XCTAssertTrue(readIds.contains("m_srv_1"))
        XCTAssertFalse(readIds.contains(localFailed.id))

        // 6. Task outbox reconciliation via task_event payload clientMsgId and queuedClientMsgIds
        let ev = BotTaskEvent(
            seq: 11,
            taskId: "tsk_1",
            botId: "alpha",
            eventType: "message",
            payload: .object(["role": .string("user"), "text": .string("hi"), "clientMsgId": .string("cmsg_t_done")]),
            createdAt: "2026-12-26T10:00:12Z"
        )
        let tDone = makeEntry(clientMsgId: "cmsg_t_done", targetKind: "task", targetId: "tsk_1", status: .sending)
        let tQueued = makeEntry(clientMsgId: "cmsg_t_q", targetKind: "task", targetId: "tsk_1", status: .sending)
        let tFail = makeEntry(clientMsgId: "cmsg_t_fail", targetKind: "task", targetId: "tsk_1", status: .failed)
        let taskRec = MessageOutboxLogic.reconcileTaskOutbox(
            outbox: [tDone, tQueued, tFail],
            events: [ev],
            queuedClientMsgIds: ["cmsg_t_q"]
        )
        XCTAssertEqual(taskRec.reconciledClientMsgIds, Set(["cmsg_t_done", "cmsg_t_q"]))
        XCTAssertEqual(taskRec.remainingOutbox.map(\.clientMsgId), ["cmsg_t_fail"])
    }

    func testHubStorePushIncomingReplacesLocalPlaceholderInPlace() {
        let hub = HubStore(autoConnect: false, ephemeralPrefs: true, initialLangPref: "en")
        let cid = "cmsg_inplace"
        let entry = makeEntry(clientMsgId: cid, scope: "default", text: "hello world", status: .sending)
        hub.botOutbox["alpha"] = [entry]
        hub.msgs["alpha"] = []
        XCTAssertEqual(hub.projectedMessages(for: "alpha").map(\.id), [entry.id])

        let serverMsg = makeMessage(id: "m_srv_99", role: "user", text: "hello world", createdAt: "2026-12-26T10:00:06Z", clientMsgId: cid)
        hub.pushIncoming("alpha", serverMsg)

        XCTAssertEqual(hub.msgs["alpha"]?.count, 1)
        XCTAssertEqual(hub.msgs["alpha"]?.first?.id, "m_srv_99")
        XCTAssertNil(hub.msgs["alpha"]?.first?.sendStatus)
        XCTAssertEqual(hub.projectedMessages(for: "alpha").map(\.id), ["m_srv_99"])
        XCTAssertNil(hub.botOutbox["alpha"])
    }

    func testAttachmentExpired410ParsingAndSelectiveReuploadRetryStateMachine() async {
        let body = Data(#"{"error":"staged attachment expired","code":"attachment_expired","missingMediaIds":["att_2"]}"#.utf8)
        let parsed = HubError.fromHTTPResponse(status: 410, data: body)
        XCTAssertEqual(parsed.status, 410)
        XCTAssertEqual(parsed.code, "attachment_expired")
        XCTAssertTrue(parsed.isAttachmentExpired)
        XCTAssertEqual(parsed.missingMediaIds, ["att_2"])

        let media1 = MessageMedia(id: "att_1", kind: "image", url: "/api/media/att_1", mimeType: "image/png", name: "a.png", alt: nil, size: 4)
        let media2 = MessageMedia(id: "att_2", kind: "image", url: "/api/media/att_2", mimeType: "image/png", name: "b.png", alt: nil, size: 4)
        let ref1 = OutboxAttachmentRef(mediaId: "att_1", filename: "a.png", mimeType: "image/png", isImage: true, size: 4, localFileName: "f1.png")
        let ref2 = OutboxAttachmentRef(mediaId: "att_2", filename: "b.png", mimeType: "image/png", isImage: true, size: 4, localFileName: "f2.png")
        let entry = makeEntry(
            clientMsgId: "cmsg_retry_410",
            text: "check photos",
            mediaIds: ["att_1", "att_2"],
            media: [media1, media2],
            attachments: [ref1, ref2],
            status: .sending
        )

        var sentPayloads: [(clientMsgId: String, mediaIds: [String])] = []
        var uploadedFilenames: [String] = []
        var refreshedCalled = false

        let result = await MessageOutboxLogic.executeSendWithAttachmentRecovery(
            entry: entry,
            send: { cur in
                sentPayloads.append((cur.clientMsgId, cur.mediaIds))
                if sentPayloads.count == 1 {
                    throw parsed
                }
                return "ok"
            },
            loadAttachmentData: { ref in
                ref.localFileName == "f2.png" ? Data("new-b".utf8) : Data("orig-a".utf8)
            },
            uploadAttachment: { _, _, filename, mime in
                uploadedFilenames.append(filename)
                return InboundAttachmentResponse(
                    media: MessageMedia(id: "att_2_new", kind: "image", url: "/api/media/att_2_new", mimeType: mime, name: filename, alt: nil, size: 5),
                    workspacePath: nil,
                    deduplicated: false
                )
            },
            onAttachmentsRefreshed: { refreshed in
                refreshedCalled = true
                XCTAssertEqual(refreshed.mediaIds, ["att_1", "att_2_new"])
                XCTAssertEqual(refreshed.clientMsgId, "cmsg_retry_410")
            }
        )

        guard case let .succeeded(finalEntry, resp) = result else {
            return XCTFail("Expected 410 recovery to succeed on second attempt")
        }
        XCTAssertEqual(resp, "ok")
        XCTAssertTrue(refreshedCalled)
        XCTAssertEqual(uploadedFilenames, ["b.png"])
        XCTAssertEqual(sentPayloads.count, 2)
        XCTAssertEqual(sentPayloads[0].clientMsgId, "cmsg_retry_410")
        XCTAssertEqual(sentPayloads[0].mediaIds, ["att_1", "att_2"])
        XCTAssertEqual(sentPayloads[1].clientMsgId, "cmsg_retry_410")
        XCTAssertEqual(sentPayloads[1].mediaIds, ["att_1", "att_2_new"])
        XCTAssertEqual(finalEntry.mediaIds, ["att_1", "att_2_new"])

        // Repeated 410 must not loop infinitely
        var repeatedAttempts = 0
        let loopResult: OutboxSendAttemptResult<String> = await MessageOutboxLogic.executeSendWithAttachmentRecovery(
            entry: entry,
            send: { _ in
                repeatedAttempts += 1
                throw parsed
            },
            loadAttachmentData: { _ in Data("bytes".utf8) },
            uploadAttachment: { _, _, filename, mime in
                InboundAttachmentResponse(
                    media: MessageMedia(id: "att_2_re", kind: "image", url: "/api/media/att_2_re", mimeType: mime, name: filename, alt: nil, size: 5),
                    workspacePath: nil,
                    deduplicated: false
                )
            }
        )
        if case .succeeded = loopResult {
            XCTFail("Expected repeated 410 to fail without infinite retry")
        }
        XCTAssertEqual(repeatedAttempts, 2)
    }

    func testSendTimeoutsConvergedTo20Seconds() {
        XCTAssertEqual(HubStore.sendRequestTimeout, 20, "sendMessage/sendToTask/postRippleBoard must use 20s timeout instead of 3600s")
    }

    func testLegacyBackendWithoutClientMsgIdDeduplicatesAcrossSSEFetchCacheDeltaAndPreservesRealFailures() throws {
        // 0. TextResp decodes echoed clientMsgId
        let respJSON = Data(#"{"accepted":true,"messageId":"m_echo","clientMsgId":"cmsg_echo_1","appliedMode":"started"}"#.utf8)
        let decodedResp = try JSONDecoder().decode(TextResp.self, from: respJSON)
        XCTAssertEqual(decodedResp.clientMsgId, "cmsg_echo_1")

        // 1. SSE arrives BEFORE HTTP response on legacy backend (no clientMsgId on server ChatMessage)
        let sendingEntry = makeEntry(
            clientMsgId: "cmsg_voice_1",
            text: "why does voice recognition start on release",
            status: .sending,
            createdAt: "2026-12-27T10:00:00Z"
        )
        let localSending = sendingEntry.toChatMessage()
        let legacyServerMsg = makeMessage(
            id: "m_legacy_1",
            role: "user",
            text: "why does voice recognition start on release",
            createdAt: "2026-12-27T10:00:01Z",
            clientMsgId: nil
        )

        let matchedIdx = MessageOutboxLogic.findMatchingLocalPlaceholderIndex(
            in: [localSending],
            forIncoming: legacyServerMsg
        )
        XCTAssertEqual(matchedIdx, 0, "Legacy SSE user message without clientMsgId must match in-flight local placeholder")

        // 2. reconcileBotMessages, mergeFetchedMessages, mergeCachedWithInMemory, combineDeltaMessagesList all drop matched local placeholder
        let recLegacy = MessageOutboxLogic.reconcileBotMessages(
            messages: [localSending, legacyServerMsg],
            outbox: [sendingEntry]
        )
        XCTAssertEqual(recLegacy.messages.map(\.id), ["m_legacy_1"])
        XCTAssertTrue(recLegacy.remainingOutbox.isEmpty)
        XCTAssertEqual(recLegacy.reconciledClientMsgIds, Set(["cmsg_voice_1"]))

        let (fetchedMerged, _) = mergeFetchedMessages(
            fetched: [legacyServerMsg],
            current: [localSending],
            preFetchIds: Set([localSending.id])
        )
        XCTAssertEqual(fetchedMerged.map(\.id), ["m_legacy_1"])

        let (cachedMerged, _) = mergeCachedWithInMemory(
            cached: [legacyServerMsg],
            inMemory: [localSending]
        )
        XCTAssertEqual(cachedMerged.map(\.id), ["m_legacy_1"])

        let deltaMerged = combineDeltaMessagesList(
            existing: [localSending],
            delta: [legacyServerMsg]
        )
        XCTAssertEqual(deltaMerged.map(\.id), ["m_legacy_1"])

        // 3. Orphaned failed placeholder (already removed from outbox) is dropped instead of lingering
        let orphanFailed = makeEntry(
            clientMsgId: "cmsg_orphan",
            text: "removed failed",
            status: .failed,
            error: "Offline",
            createdAt: "2026-12-27T10:02:00Z"
        ).toChatMessage()
        let recOrphan = MessageOutboxLogic.reconcileBotMessages(
            messages: [legacyServerMsg, orphanFailed],
            outbox: []
        )
        XCTAssertEqual(recOrphan.messages.map(\.id), ["m_legacy_1"])

        // 4. HubStore pushIncoming: SSE before HTTP (legacy) replaces local bubble and clears outbox;
        //    HTTP-upgraded message + later SSE merges server metadata in-place without duplicating.
        let store = HubStore(autoConnect: false, ephemeralPrefs: true, initialLangPref: "en")
        store.botOutbox["alpha"] = [sendingEntry]
        store.msgs["alpha"] = []
        XCTAssertEqual(store.projectedMessages(for: "alpha").map(\.id), [localSending.id])
        store.pushIncoming("alpha", legacyServerMsg)
        XCTAssertEqual(store.msgs["alpha"]?.map(\.id), ["m_legacy_1"])
        XCTAssertEqual(store.projectedMessages(for: "alpha").map(\.id), ["m_legacy_1"])
        XCTAssertNil(store.msgs["alpha"]?.first?.sendStatus)
        XCTAssertNil(store.botOutbox["alpha"])

        // HTTP upgraded placeholder (id = m_http_first, sendStatus = nil, no sessionId yet) -> SSE arrives later without clientMsgId
        let upgradedPlaceholder = ChatMessage(
            id: "m_http_first",
            botId: "alpha",
            sessionId: nil,
            turn: nil,
            role: "user",
            from: nil,
            to: nil,
            text: "http first",
            media: nil,
            stage: nil,
            createdAt: "2026-12-27T10:03:00Z",
            tools: nil,
            durationMs: nil,
            costUsd: nil,
            contextTokens: nil,
            cacheReadTokens: nil,
            cacheWriteTokens: nil,
            cacheHitRate: nil,
            rotation: nil,
            clientMsgId: "cmsg_http_first",
            sendStatus: nil,
            sendError: nil
        )
        let sseForUpgraded = makeMessage(
            id: "m_http_first",
            role: "user",
            text: "http first",
            createdAt: "2026-12-27T10:03:00.500Z",
            clientMsgId: nil
        )
        store.msgs["alpha"] = [upgradedPlaceholder]
        store.pushIncoming("alpha", sseForUpgraded)
        XCTAssertEqual(store.msgs["alpha"]?.count, 1)
        XCTAssertEqual(store.msgs["alpha"]?.first?.id, "m_http_first")
        XCTAssertEqual(store.msgs["alpha"]?.first?.sessionId, "s1")
        XCTAssertEqual(store.msgs["alpha"]?.first?.turn, 1)

        // 5. Real failure MUST NOT be falsely swallowed:
        // 5a. Pre-existing earlier identical message in history before second send failed
        let oldPing = makeMessage(id: "m_old_ping", role: "user", text: "ping", createdAt: "2026-12-27T10:00:00Z", clientMsgId: nil)
        let secondFailedEntry = makeEntry(
            clientMsgId: "cmsg_ping_2",
            text: "ping",
            status: .failed,
            error: "Offline",
            createdAt: "2026-12-27T10:00:10Z"
        )
        let secondFailedMsg = secondFailedEntry.toChatMessage()
        let (keepFailedFetch, _) = mergeFetchedMessages(
            fetched: [oldPing],
            current: [oldPing, secondFailedMsg],
            preFetchIds: Set([oldPing.id, secondFailedMsg.id])
        )
        XCTAssertEqual(keepFailedFetch.map(\.id), ["m_old_ping", "local_cmsg_ping_2"])

        let keepFailedOutbox = MessageOutboxLogic.reconcileBotMessages(
            messages: [oldPing, secondFailedMsg],
            outbox: [secondFailedEntry]
        )
        XCTAssertEqual(keepFailedOutbox.messages.map(\.id), ["m_old_ping", "local_cmsg_ping_2"])
        XCTAssertEqual(keepFailedOutbox.remainingOutbox.map(\.clientMsgId), ["cmsg_ping_2"])

        // 5b. Server message with a DIFFERENT non-empty clientMsgId must NOT swallow failed message
        let diffCidServer = makeMessage(id: "m_diff_cid", role: "user", text: "ping", createdAt: "2026-12-27T10:00:10.500Z", clientMsgId: "cmsg_ping_1")
        XCTAssertNil(MessageOutboxLogic.findMatchingLocalPlaceholderIndex(in: [secondFailedMsg], forIncoming: diffCidServer))

        // 5c. Different attachment count must NOT match
        let attMedia = MessageMedia(id: "att_x", kind: "image", url: "/api/media/att_x", mimeType: "image/png", name: "x.png", alt: nil, size: 10)
        let failedWithAtt = makeEntry(
            clientMsgId: "cmsg_att_1",
            text: "look",
            mediaIds: ["att_x"],
            media: [attMedia],
            status: .failed,
            error: "Timeout",
            createdAt: "2026-12-27T10:05:00Z"
        ).toChatMessage()
        let serverNoAtt = makeMessage(id: "m_no_att", role: "user", text: "look", createdAt: "2026-12-27T10:05:01Z", clientMsgId: nil)
        XCTAssertNil(MessageOutboxLogic.findMatchingLocalPlaceholderIndex(in: [failedWithAtt], forIncoming: serverNoAtt))

        // 6. Legacy task event without clientMsgId reconciles matching sending task outbox entry
        let taskEntry = makeEntry(
            clientMsgId: "cmsg_task_legacy",
            targetKind: "task",
            targetId: "tsk_legacy",
            text: "continue task",
            status: .sending,
            createdAt: "2026-12-27T10:10:00Z"
        )
        let legacyTaskEv = BotTaskEvent(
            seq: 12,
            taskId: "tsk_legacy",
            botId: "alpha",
            eventType: "message",
            payload: .object(["role": .string("user"), "text": .string("continue task")]),
            createdAt: "2026-12-27T10:10:02Z"
        )
        let taskRec = MessageOutboxLogic.reconcileTaskOutbox(outbox: [taskEntry], events: [legacyTaskEv])
        XCTAssertTrue(taskRec.remainingOutbox.isEmpty)
        XCTAssertEqual(taskRec.reconciledClientMsgIds, Set(["cmsg_task_legacy"]))
    }

    @MainActor
    func testPendingUploadAttachmentsUploadBeforeSendAndPreservePartialProgress() async {
        XCTAssertTrue(MessageOutboxLogic.isPendingMediaId(""))
        XCTAssertTrue(MessageOutboxLogic.isPendingMediaId("pending_cid_0"))
        XCTAssertFalse(MessageOutboxLogic.isPendingMediaId("med_real_1"))

        let p1 = MessageMedia(id: "pending_cid_0", kind: "image", url: "/api/media/pending_cid_0", mimeType: "image/png", name: "a.png", alt: nil, size: 4)
        let p2 = MessageMedia(id: "pending_cid_1", kind: "image", url: "/api/media/pending_cid_1", mimeType: "image/png", name: "b.png", alt: nil, size: 4)
        let entry = makeEntry(
            clientMsgId: "cmsg_pending_img",
            text: "",
            mediaIds: [p1.id, p2.id],
            media: [p1, p2],
            attachments: [
                OutboxAttachmentRef(mediaId: p1.id, filename: "a.png", mimeType: "image/png", isImage: true, size: 4, localFileName: "a.png"),
                OutboxAttachmentRef(mediaId: p2.id, filename: "b.png", mimeType: "image/png", isImage: true, size: 4, localFileName: "b.png"),
            ],
            status: .sending
        )

        var sentMediaIds: [[String]] = []
        var uploadedNames: [String] = []
        var refreshedEntries: [OutboxEntry] = []

        // Attempt 1: first uses in-flight handoff, second fails upload -> send not called, partial progress saved
        let firstAttempt: OutboxSendAttemptResult<String> = await MessageOutboxLogic.executeSendWithAttachmentRecovery(
            entry: entry,
            send: { cur in
                sentMediaIds.append(cur.mediaIds)
                return "ok"
            },
            loadAttachmentData: { _ in Data([1, 2, 3, 4]) },
            uploadAttachment: { _, _, filename, _ in
                uploadedNames.append(filename)
                throw HubError(message: "upload failed")
            },
            inFlightUpload: { ref in
                if ref.mediaId == "pending_cid_0" {
                    return InboundAttachmentResponse(media: MessageMedia(id: "srv_a", kind: "image", url: "/api/media/srv_a", mimeType: "image/png", name: "a.png", alt: nil, size: 4))
                }
                return nil
            },
            onAttachmentsRefreshed: { updated in
                refreshedEntries.append(updated)
            }
        )

        guard case let .failed(partialEntry, _) = firstAttempt else {
            return XCTFail("Expected first attempt to fail on second pending upload")
        }
        XCTAssertTrue(sentMediaIds.isEmpty)
        XCTAssertEqual(uploadedNames, ["b.png"])
        XCTAssertEqual(partialEntry.mediaIds, ["srv_a", "pending_cid_1"])
        XCTAssertEqual(refreshedEntries.last?.mediaIds, ["srv_a", "pending_cid_1"])

        // Attempt 2 (retry): only b.png uploads, then send receives ["srv_a", "srv_b"]
        uploadedNames = []
        let secondAttempt: OutboxSendAttemptResult<String> = await MessageOutboxLogic.executeSendWithAttachmentRecovery(
            entry: partialEntry,
            send: { cur in
                sentMediaIds.append(cur.mediaIds)
                return "sent-ok"
            },
            loadAttachmentData: { _ in Data([1, 2, 3, 4]) },
            uploadAttachment: { _, _, filename, _ in
                uploadedNames.append(filename)
                return InboundAttachmentResponse(media: MessageMedia(id: "srv_b", kind: "image", url: "/api/media/srv_b", mimeType: "image/png", name: filename, alt: nil, size: 4))
            },
            onAttachmentsRefreshed: { updated in
                refreshedEntries.append(updated)
            }
        )

        guard case let .succeeded(finalEntry, response) = secondAttempt else {
            return XCTFail("Expected retry to succeed")
        }
        XCTAssertEqual(response, "sent-ok")
        XCTAssertEqual(uploadedNames, ["b.png"])
        XCTAssertEqual(sentMediaIds, [["srv_a", "srv_b"]])
        XCTAssertEqual(finalEntry.media.map(\.url), ["/api/media/srv_a", "/api/media/srv_b"])
    }

    @MainActor
    func testQueuedRevealControllerRevealsImmediatelyAtZeroDelay() {
        let controller = QueuedRevealController()
        controller.sync(itemIds: [101, 102], queuedCount: 2, queueHeld: false)
        XCTAssertTrue(controller.revealedIds.contains(101))
        XCTAssertTrue(controller.revealedIds.contains(102))
    }

    func testPureProjectionNeverDropsAcceptedQueuedAcrossDequeueGap() {
        let entry = OutboxEntry(
            clientMsgId: "cid_xc_1",
            scope: "s1",
            targetKind: "bot",
            targetId: "b1",
            botId: "b1",
            text: "never vanish",
            mediaIds: [],
            media: [],
            attachments: [],
            mode: "queue",
            replyTo: nil,
            status: .acceptedQueued,
            error: nil,
            createdAt: "2026-12-27T12:00:00Z",
            queueItemId: 55,
            serverMsgId: nil
        )
        let beforeTray = MessageOutboxLogic.projectBotMessages(durable: [], queuedItems: [], outbox: [entry], serverSupportsClientMsgIDEcho: true)
        XCTAssertEqual(beforeTray.count, 1)

        let qItem = QueuedItem(id: 55, text: "never vanish", preview: nil, kind: "user", editable: true, mode: "queue", priority: 0, source: nil, fromBotId: nil, createdAt: "2026-12-27T12:00:00Z", mediaCount: nil, replyTo: nil, clientMsgId: "cid_xc_1")
        let inTray = MessageOutboxLogic.projectBotMessages(durable: [], queuedItems: [qItem], outbox: [entry], serverSupportsClientMsgIDEcho: true)
        XCTAssertEqual(inTray.count, 0)

        let dequeuedGap = MessageOutboxLogic.projectBotMessages(durable: [], queuedItems: [], outbox: [entry], serverSupportsClientMsgIDEcho: true)
        XCTAssertEqual(dequeuedGap.count, 1)
    }

    func testWarmRouteAmbiguousErrorAndCrossHostDurableClientMsgIdDedup() {
        let ambig = HubError.fromHTTPResponse(
            status: 504,
            data: Data(#"{"error":"uncertain","code":"warm_route_ambiguous","retryable":false}"#.utf8)
        )
        XCTAssertTrue(ambig.isWarmRouteAmbiguous)
        XCTAssertFalse(ambig.isTunnelTransient)
        XCTAssertFalse(isRetryableTunnelError(ambig))
        XCTAssertFalse(isDefinitelyPreExecutionError(ambig))

        let mismatch = HubError(message: "mismatch", unauthorized: true, status: 401, code: HubError.codePeerTokenMismatch)
        XCTAssertTrue(isDefinitelyPreExecutionError(mismatch))
        XCTAssertTrue(isDefinitelyPreExecutionError(URLError(.cannotConnectToHost)))
        XCTAssertFalse(isDefinitelyPreExecutionError(URLError(.timedOut)))

        let mA = makeMessage(id: "msg_predator_1", role: "user", text: "do", createdAt: "2026-12-28T05:11:45.599Z", clientMsgId: "cmsg_dup_ios")
        var mB = makeMessage(id: "msg_macmini_2", role: "user", text: "do", createdAt: "2026-12-28T05:11:50.507Z", clientMsgId: "cmsg_dup_ios")
        mB.botReadAt = "2026-12-28T05:11:51.000Z"

        let (merged, _) = mergeFetchedMessages(fetched: [mA, mB], current: [], preFetchIds: [])
        XCTAssertEqual(merged.count, 1)
        XCTAssertEqual(merged[0].id, "msg_predator_1")
        XCTAssertEqual(merged[0].botReadAt, "2026-12-28T05:11:51.000Z")

        let hub = HubStore(autoConnect: false, ephemeralPrefs: true, initialLangPref: "en")
        hub.pushIncoming("slate", mA)
        hub.pushIncoming("slate", mB)
        XCTAssertEqual(hub.msgs["slate"]?.count, 1)
        XCTAssertEqual(hub.msgs["slate"]?.first?.id, "msg_predator_1")
        XCTAssertEqual(hub.msgs["slate"]?.first?.botReadAt, "2026-12-28T05:11:51.000Z")
    }

    func testMutuallyExclusiveUserStatusesAndComposerSlashAndVaultCandidates() {
        var queuedEntry = makeEntry(clientMsgId: "cmsg_qf", text: "front", status: .acceptedQueued)
        queuedEntry.mode = "steer"
        queuedEntry.appliedMode = "queued_front"
        let queuedMsg = queuedEntry.toChatMessage()
        XCTAssertNil(queuedMsg.steered)
        XCTAssertEqual(queuedMsg.appliedMode, "queued_front")

        let durableU1 = makeMessage(id: "m_u1", role: "user", text: "q1", clientMsgId: "c1")
        let durableA1 = makeMessage(id: "m_a1", role: "assistant", text: "a1")
        let durableU2 = makeMessage(id: "m_u2", role: "user", text: "q2", clientMsgId: "c2")
        let statusesBusy = computeUserMessageStatuses(
            messages: [durableU1, durableA1, durableU2, queuedMsg],
            botBusy: true,
            botCompacting: false,
            liveTurn: nil
        )
        XCTAssertEqual(statusesBusy["m_u1"], .replied)
        XCTAssertEqual(statusesBusy["m_u2"], .processing)
        XCTAssertNil(statusesBusy[queuedMsg.id])

        let statusesIdle = computeUserMessageStatuses(
            messages: [durableU1, durableA1, durableU2],
            botBusy: false,
            botCompacting: false,
            liveTurn: nil
        )
        XCTAssertEqual(statusesIdle["m_u1"], .replied)
        XCTAssertEqual(statusesIdle["m_u2"], .delivered)

        let q1 = QueuedItem(id: 10, text: "q2", preview: nil, kind: "user", editable: true, mode: "queue", priority: 0, source: nil, fromBotId: nil, createdAt: nil, mediaCount: nil, clientMsgId: "c2")
        let q2 = QueuedItem(id: 11, text: "q3", preview: nil, kind: "user", editable: true, mode: "queued_front", priority: 1, source: nil, fromBotId: nil, createdAt: nil, mediaCount: nil, clientMsgId: "c3")
        XCTAssertEqual(filterUnpersistedQueuedItems([q1, q2], durableMessages: [durableU1, durableU2]).map(\.id), [11])

        let taskEv = BotTaskEvent(seq: 5, taskId: "tsk_x", botId: "alpha", eventType: "message", payload: .object(["role": .string("user"), "clientMsgId": .string("c2")]), createdAt: nil)
        XCTAssertEqual(filterUnpersistedTaskQueuedItems([q1, q2], events: [taskEv]).map(\.id), [11])

        XCTAssertTrue(ChatComposerView.isImmediateSlashCommandText("/new"))
        XCTAssertTrue(ChatComposerView.isImmediateSlashCommandText("  /new   "))
        XCTAssertFalse(ChatComposerView.isImmediateSlashCommandText("/new hello"))
        XCTAssertFalse(ChatComposerView.isImmediateSlashCommandText("/new\nhello world"))
        XCTAssertTrue(ChatComposerView.isImmediateSlashCommandText("/status"))

        let reqFallback = PendingSecretRequest(
            id: "sec_fb",
            botId: "alpha",
            label: "Login",
            delivery: "env",
            url: "https://example.com",
            host: "example.com",
            mode: "vault_approve",
            vaultCandidates: nil,
            providerMatches: [
                SecretProviderMatch(provider: "1password", itemId: "op_1", title: "OP", username: "opuser"),
                SecretProviderMatch(provider: "vault", itemId: "v_9", title: "Example", username: "alice")
            ]
        )
        let resolved = SecretRequestCardView.resolveVaultCandidates(for: reqFallback)
        XCTAssertEqual(resolved.map(\.itemId), ["v_9"])
        XCTAssertEqual(resolved.first?.host, "example.com")
    }

    func testQueuedLocalDeleteCrossDeviceDeleteEditWritebackHandoffAndContextMenuAlignment() throws {
        // 0. Backward-compatible JSON decoding when legacy persisted OutboxEntry omits seenInServerQueue
        let legacyOutboxJSON = Data("""
        {
          "clientMsgId": "cmsg_legacy_seen",
          "scope": "profile:s1",
          "targetKind": "bot",
          "targetId": "alpha",
          "botId": "alpha",
          "text": "legacy",
          "mediaIds": [],
          "media": [],
          "attachments": [],
          "status": "failed",
          "createdAt": "2026-12-29T10:00:00Z"
        }
        """.utf8)
        let decodedLegacy = try JSONDecoder().decode(OutboxEntry.self, from: legacyOutboxJSON)
        XCTAssertFalse(decodedLegacy.seenInServerQueue)

        // 1. Local delete immediately retires matching bot & task outbox entries with zero ghost bubbles
        let hub = HubStore(autoConnect: false, ephemeralPrefs: true, initialLangPref: "en")
        let localDelEntry = OutboxEntry(
            clientMsgId: "cmsg_local_del",
            scope: "default",
            targetKind: "bot",
            targetId: "alpha",
            botId: "alpha",
            text: "to delete locally",
            mediaIds: [],
            media: [],
            attachments: [],
            mode: "queue",
            replyTo: nil,
            status: .acceptedQueued,
            error: nil,
            createdAt: "2026-12-29T10:00:00Z",
            queueItemId: 101,
            appliedMode: "queued",
            seenInServerQueue: false
        )
        hub.botOutbox["alpha"] = [localDelEntry]
        hub.msgs["alpha"] = []
        XCTAssertEqual(hub.projectedMessages(for: "alpha").count, 1)
        hub.retireBotOutboxByQueueId(botId: "alpha", itemId: 101, clientMsgId: "cmsg_local_del")
        XCTAssertNil(hub.botOutbox["alpha"])
        XCTAssertEqual(hub.projectedMessages(for: "alpha").count, 0)

        let taskLocalDelEntry = OutboxEntry(
            clientMsgId: "cmsg_task_local_del",
            scope: "default",
            targetKind: "task",
            targetId: "tsk_del",
            botId: "alpha",
            text: "task delete locally",
            mediaIds: [],
            media: [],
            attachments: [],
            mode: "queue",
            replyTo: nil,
            status: .acceptedQueued,
            error: nil,
            createdAt: "2026-12-29T10:00:00Z",
            queueItemId: 201,
            appliedMode: "queued",
            seenInServerQueue: false
        )
        hub.taskOutbox["tsk_del"] = [taskLocalDelEntry]
        hub.retireTaskOutboxByQueueId(taskId: "tsk_del", itemId: 201, clientMsgId: "cmsg_task_local_del")
        XCTAssertNil(hub.taskOutbox["tsk_del"])
        XCTAssertTrue(MessageOutboxLogic.projectTaskOutboxEntries(events: [], queuedItems: [], outbox: hub.taskOutbox["tsk_del"] ?? [], serverSupportsClientMsgIDEcho: true).isEmpty)

        // 2. Cross-device delete via seenInServerQueue (bot & task):
        //    pre-observation projects -> observed sets seenInServerQueue=true -> absent in next snapshot retires with zero ghost bubble!
        let crossEntry = OutboxEntry(
            clientMsgId: "cmsg_xdev_1",
            scope: "default",
            targetKind: "bot",
            targetId: "alpha",
            botId: "alpha",
            text: "queued from mac",
            mediaIds: [],
            media: [],
            attachments: [],
            mode: "queue",
            replyTo: nil,
            status: .acceptedQueued,
            error: nil,
            createdAt: "2026-12-29T10:01:00Z",
            queueItemId: 301,
            appliedMode: "queued",
            seenInServerQueue: false
        )
        let crossQueuedItem = QueuedItem(
            id: 301,
            text: "queued from mac",
            preview: nil,
            kind: "user",
            editable: true,
            mode: "queue",
            priority: 0,
            source: nil,
            fromBotId: nil,
            createdAt: "2026-12-29T10:01:00Z",
            mediaCount: nil,
            replyTo: nil,
            clientMsgId: "cmsg_xdev_1"
        )
        hub.botOutbox["alpha"] = [crossEntry]
        // Before first server observation: still projects as dashed queued bubble (no flicker)
        XCTAssertEqual(hub.projectedMessages(for: "alpha").map(\.sendStatus), [.acceptedQueued])

        // First authoritative server snapshot includes it -> marks seenInServerQueue = true
        hub.reconcileBotOutboxFromQueuedItems(botId: "alpha", queuedItems: [crossQueuedItem])
        XCTAssertEqual(hub.botOutbox["alpha"]?.first?.seenInServerQueue, true)
        // Belt-and-suspenders: even pure projection with seenInServerQueue == true and empty queuedItems must NOT resurrect ghost bubble
        XCTAssertTrue(
            MessageOutboxLogic.projectBotMessages(
                durable: [],
                queuedItems: [],
                outbox: hub.botOutbox["alpha"] ?? [],
                serverSupportsClientMsgIDEcho: true
            ).isEmpty
        )

        // Subsequent authoritative snapshot drops it (deleted on another device, no durable message arrived) -> immediately retired!
        hub.reconcileBotOutboxFromQueuedItems(botId: "alpha", queuedItems: [])
        XCTAssertNil(hub.botOutbox["alpha"])
        XCTAssertTrue(hub.projectedMessages(for: "alpha").isEmpty)

        // Same cross-device delete flow for task outbox
        let taskCrossEntry = OutboxEntry(
            clientMsgId: "cmsg_task_xdev",
            scope: "default",
            targetKind: "task",
            targetId: "tsk_xdev",
            botId: "alpha",
            text: "task queued",
            mediaIds: [],
            media: [],
            attachments: [],
            mode: "queue",
            replyTo: nil,
            status: .acceptedQueued,
            error: nil,
            createdAt: "2026-12-29T10:02:00Z",
            queueItemId: 401,
            appliedMode: "queued",
            seenInServerQueue: false
        )
        let taskCrossItem = QueuedItem(
            id: 401,
            text: "task queued",
            preview: nil,
            kind: "user",
            editable: true,
            mode: "queue",
            priority: 0,
            source: nil,
            fromBotId: nil,
            createdAt: "2026-12-29T10:02:00Z",
            mediaCount: nil,
            replyTo: nil,
            clientMsgId: "cmsg_task_xdev"
        )
        hub.taskOutbox["tsk_xdev"] = [taskCrossEntry]
        hub.reconcileTaskOutboxFromQueuedItems(taskId: "tsk_xdev", queuedItems: [taskCrossItem])
        XCTAssertEqual(hub.taskOutbox["tsk_xdev"]?.first?.seenInServerQueue, true)
        XCTAssertTrue(
            MessageOutboxLogic.projectTaskOutboxEntries(
                events: [],
                queuedItems: [],
                outbox: hub.taskOutbox["tsk_xdev"] ?? [],
                serverSupportsClientMsgIDEcho: true
            ).isEmpty
        )
        hub.reconcileTaskOutboxFromQueuedItems(taskId: "tsk_xdev", queuedItems: [])
        XCTAssertNil(hub.taskOutbox["tsk_xdev"])

        // 3. Queue edit writeback (local & cross-device) prevents stale text flashback
        var editEntry = crossEntry
        editEntry.clientMsgId = "cmsg_edit_1"
        editEntry.queueItemId = 501
        editEntry.text = "original typo"
        hub.botOutbox["alpha"] = [editEntry]
        hub.updateBotOutboxTextByQueueId(botId: "alpha", itemId: 501, clientMsgId: nil, text: "edited text")
        XCTAssertEqual(hub.botOutbox["alpha"]?.first?.text, "edited text")

        // Cross-device edit observed via serverQueuedItems also syncs text and appliedMode
        let editedOnOtherDevice = QueuedItem(
            id: 501,
            text: "edited on iphone",
            preview: nil,
            kind: "user",
            editable: true,
            mode: "queued_front",
            priority: 10,
            source: nil,
            fromBotId: nil,
            createdAt: "2026-12-29T10:03:00Z",
            mediaCount: nil,
            replyTo: nil,
            clientMsgId: "cmsg_edit_1"
        )
        hub.reconcileBotOutboxFromQueuedItems(botId: "alpha", queuedItems: [editedOnOtherDevice])
        XCTAssertEqual(hub.botOutbox["alpha"]?.first?.text, "edited on iphone")
        XCTAssertEqual(hub.botOutbox["alpha"]?.first?.appliedMode, "queued_front")

        var taskEditEntry = taskCrossEntry
        taskEditEntry.clientMsgId = "cmsg_task_edit_1"
        taskEditEntry.queueItemId = 601
        taskEditEntry.text = "old task text"
        hub.taskOutbox["tsk_edit"] = [taskEditEntry]
        hub.updateTaskOutboxTextByQueueId(taskId: "tsk_edit", itemId: 601, clientMsgId: "cmsg_task_edit_1", text: "new task text")
        XCTAssertEqual(hub.taskOutbox["tsk_edit"]?.first?.text, "new task text")

        // 4. QueuedTrayView handoff action state immediately disables & hides edit/delete/promote buttons
        let idleState = QueuedTrayLogic.resolveActionState(
            item: editedOnOtherDevice,
            inFlightIds: [],
            handoffIds: [],
            outboxEntries: hub.botOutbox["alpha"] ?? [],
            hasSteerHandler: true,
            hasEditHandler: true,
            hasDeleteHandler: true
        )
        XCTAssertFalse(idleState.isInHandoff)
        XCTAssertTrue(idleState.showActions)
        XCTAssertTrue(idleState.canSteer && idleState.canEdit && idleState.canDelete)

        let localHandoffState = QueuedTrayLogic.resolveActionState(
            item: editedOnOtherDevice,
            inFlightIds: [501],
            handoffIds: [501],
            outboxEntries: hub.botOutbox["alpha"] ?? [],
            hasSteerHandler: true,
            hasEditHandler: true,
            hasDeleteHandler: true
        )
        XCTAssertTrue(localHandoffState.isInHandoff)
        XCTAssertFalse(localHandoffState.showActions)
        XCTAssertFalse(localHandoffState.canSteer || localHandoffState.canEdit || localHandoffState.canDelete)

        var pendingDurableOutbox = editEntry
        pendingDurableOutbox.status = .acceptedDurablePending
        let outboxHandoffState = QueuedTrayLogic.resolveActionState(
            item: editedOnOtherDevice,
            inFlightIds: [],
            handoffIds: [],
            outboxEntries: [pendingDurableOutbox],
            hasSteerHandler: true,
            hasEditHandler: true,
            hasDeleteHandler: true
        )
        XCTAssertTrue(outboxHandoffState.isInHandoff)
        XCTAssertFalse(outboxHandoffState.showActions)
        XCTAssertFalse(outboxHandoffState.canSteer || outboxHandoffState.canEdit || outboxHandoffState.canDelete)

        // 5. MessageBubble context menu alignment: .acceptedQueued NEVER exposes reply/quote/forward/selectText, ONLY queue actions
        let queuedChatMsg = editEntry.toChatMessage()
        XCTAssertEqual(queuedChatMsg.sendStatus, .acceptedQueued)
        XCTAssertEqual(queuedChatMsg.queueItemId, 501)
        let queuedMenu = MessageBubble.buildActionCallbacks(
            msg: queuedChatMsg,
            onReply: { _, _ in },
            onForward: { _ in },
            onSelectText: { _ in },
            onRetryFailed: { _ in },
            onDeleteFailed: { _ in },
            onSteerQueued: { _ in },
            steerQueuedLabel: "Send now",
            onDeleteQueued: { _ in },
            copyAction: { _ in }
        )
        XCTAssertNotNil(queuedMenu)
        XCTAssertNil(queuedMenu?.onReply)
        XCTAssertNil(queuedMenu?.onQuoteSelection)
        XCTAssertNil(queuedMenu?.onForward)
        XCTAssertNil(queuedMenu?.onSelectText)
        XCTAssertNil(queuedMenu?.onRetry)
        XCTAssertNil(queuedMenu?.onDeleteFailed)
        XCTAssertNotNil(queuedMenu?.onCopy)
        XCTAssertNotNil(queuedMenu?.onSteerQueued)
        XCTAssertNotNil(queuedMenu?.onDeleteQueued)

        // Durable message exposes normal message actions and NO queue actions
        let durableChatMsg = makeMessage(id: "m_dur_menu", role: "user", text: "durable", clientMsgId: "cmsg_dur_menu")
        let durableMenu = MessageBubble.buildActionCallbacks(
            msg: durableChatMsg,
            onReply: { _, _ in },
            onForward: { _ in },
            onSelectText: { _ in },
            onRetryFailed: { _ in },
            onDeleteFailed: { _ in },
            onSteerQueued: { _ in },
            onDeleteQueued: { _ in },
            copyAction: { _ in }
        )
        XCTAssertNotNil(durableMenu?.onReply)
        XCTAssertNotNil(durableMenu?.onQuoteSelection)
        XCTAssertNotNil(durableMenu?.onForward)
        XCTAssertNotNil(durableMenu?.onSelectText)
        XCTAssertNil(durableMenu?.onSteerQueued)
        XCTAssertNil(durableMenu?.onDeleteQueued)

        // 6. Status transitions across sending -> acceptedQueued -> durable delivered -> processing -> replied
        let sendingMsg = makeEntry(clientMsgId: "cmsg_life", text: "lifecycle", status: .sending).toChatMessage()
        var acceptedQEntry = makeEntry(clientMsgId: "cmsg_life", text: "lifecycle", status: .acceptedQueued)
        acceptedQEntry.appliedMode = "queued"
        let acceptedQMsg = acceptedQEntry.toChatMessage()
        let durableLife = makeMessage(id: "m_life_1", role: "user", text: "lifecycle", clientMsgId: "cmsg_life")
        let replyLife = makeMessage(id: "m_life_reply", role: "assistant", text: "done")

        XCTAssertNil(computeUserMessageStatuses(messages: [sendingMsg], botBusy: true)[sendingMsg.id])
        XCTAssertNil(computeUserMessageStatuses(messages: [acceptedQMsg], botBusy: true)[acceptedQMsg.id])
        XCTAssertEqual(computeUserMessageStatuses(messages: [durableLife], botBusy: false)[durableLife.id], .delivered)
        XCTAssertEqual(computeUserMessageStatuses(messages: [durableLife], botBusy: true)[durableLife.id], .processing)
        XCTAssertEqual(computeUserMessageStatuses(messages: [durableLife, replyLife], botBusy: false)[durableLife.id], .replied)
    }

    func testMessageForwardV2PayloadDecodingAndPartsResolution() throws {
        let v2JSON = Data(#"{"id":"m_fwd_v2","botId":"beta","role":"user","text":"Please review\n\nOriginal spec","media":[{"id":"med_fwd_img","kind":"image","url":"/api/media/med_fwd_img","name":"chart.png"},{"id":"med_fwd_doc","kind":"file","url":"/api/media/med_fwd_doc","name":"spec.pdf"},{"id":"med_comment_txt","kind":"file","url":"/api/media/med_comment_txt","name":"notes.txt"}],"forwardedFrom":{"botId":"alpha","botName":"Alpha","messageId":"msg_1","role":"assistant","text":"Original spec","mediaIds":["med_fwd_img","med_fwd_doc"],"comment":"Please review","hasPayload":true},"createdAt":"2026-12-29T10:00:00Z"}"#.utf8)
        let v2Msg = try JSONDecoder().decode(ChatMessage.self, from: v2JSON)
        XCTAssertEqual(v2Msg.forwardedFrom?.hasPayload, true)
        XCTAssertEqual(v2Msg.forwardedFrom?.text, "Original spec")
        XCTAssertEqual(v2Msg.forwardedFrom?.comment, "Please review")
        XCTAssertEqual(v2Msg.forwardedFrom?.mediaIds, ["med_fwd_img", "med_fwd_doc"])

        let v2Parts = MessageForwardLogic.resolveForwardedMessageParts(v2Msg)
        XCTAssertTrue(v2Parts.isStructured)
        XCTAssertEqual(v2Parts.forwardedText, "Original spec")
        XCTAssertEqual(v2Parts.commentText, "Please review")
        XCTAssertEqual(v2Parts.forwardedMedia.map(\.id), ["med_fwd_img", "med_fwd_doc"])
        XCTAssertEqual(v2Parts.commentMedia.map(\.id), ["med_comment_txt"])

        let v1JSON = Data(#"{"id":"m_fwd_v1","botId":"beta","role":"user","text":"Legacy forwarded body","media":[{"id":"med_legacy","kind":"file","url":"/api/media/med_legacy","name":"a.txt"}],"forwardedFrom":{"botId":"alpha","botName":"Alpha","messageId":"msg_legacy","role":"assistant"},"createdAt":"2026-12-29T10:00:00Z"}"#.utf8)
        let v1Msg = try JSONDecoder().decode(ChatMessage.self, from: v1JSON)
        XCTAssertNil(v1Msg.forwardedFrom?.hasPayload)
        let v1Parts = MessageForwardLogic.resolveForwardedMessageParts(v1Msg)
        XCTAssertFalse(v1Parts.isStructured)
        XCTAssertEqual(v1Parts.forwardedText, "")
        XCTAssertEqual(v1Parts.commentText, "")
        XCTAssertTrue(v1Parts.forwardedMedia.isEmpty)
        XCTAssertTrue(v1Parts.commentMedia.isEmpty)
    }

    func testBuildPendingForwardAndOutboxStructuredProjection() throws {
        let srcMedia = [MessageMedia(id: "med_src_1", kind: "file", url: "/api/media/med_src_1", name: "spec.md")]
        var srcMsg = makeMessage(id: "msg_src", role: "assistant", text: "  Line 1\n\n  Line 2  ", createdAt: "2026-12-29T10:00:00Z")
        srcMsg.media = srcMedia

        let pending = MessageForwardLogic.buildPendingForward(sourceBotId: "alpha", sourceBotName: "Alpha Bot", message: srcMsg)
        XCTAssertEqual(pending.sourceBotId, "alpha")
        XCTAssertEqual(pending.sourceBotName, "Alpha Bot")
        XCTAssertEqual(pending.messageId, "msg_src")
        XCTAssertEqual(pending.role, "assistant")
        XCTAssertEqual(pending.senderName, "Alpha Bot")
        XCTAssertEqual(pending.text, "Line 1\n\n  Line 2")
        XCTAssertEqual(pending.media?.map(\.id), ["med_src_1"])
        XCTAssertEqual(MessageForwardLogic.previewSnippet(pending.text, maxLen: 20), "Line 1 Line 2")
        XCTAssertEqual(MessageForwardLogic.previewSnippet("0123456789", maxLen: 5), "01234…")

        let userPending = MessageForwardLogic.buildPendingForward(
            sourceBotId: "alpha",
            sourceBotName: "Alpha Bot",
            message: makeMessage(id: "msg_u1", role: "user", text: "User note")
        )
        XCTAssertEqual(userPending.senderName, "user")

        let commentMedia = [MessageMedia(id: "med_comment_1", kind: "file", url: "/api/media/med_comment_1", name: "extra.txt")]
        let entry = OutboxEntry(
            clientMsgId: "cli_fwd_1",
            scope: "profile:s1",
            targetKind: "bot",
            targetId: "beta",
            botId: "beta",
            text: "Check section 2",
            mediaIds: ["med_comment_1"],
            media: commentMedia,
            attachments: [OutboxAttachmentRef(mediaId: "med_comment_1", filename: "extra.txt", mimeType: "text/plain", isImage: false, size: 10, localFileName: nil)],
            mode: nil,
            replyTo: MessageReplyTo(messageId: "ignored_reply", role: "assistant", senderName: "Beta", excerpt: "ignored", quote: nil),
            forward: pending,
            status: .failed,
            error: "Network error",
            createdAt: "2026-12-29T10:05:00Z"
        )

        let encoded = try JSONEncoder().encode(entry)
        let decoded = try JSONDecoder().decode(OutboxEntry.self, from: encoded)
        XCTAssertEqual(decoded.forward, pending)

        let projected = decoded.toChatMessage()
        XCTAssertEqual(projected.text, "Check section 2\n\nLine 1\n\n  Line 2")
        XCTAssertNil(projected.replyTo)
        XCTAssertEqual(projected.forwardedFrom?.hasPayload, true)
        XCTAssertEqual(projected.forwardedFrom?.botId, "alpha")
        XCTAssertEqual(projected.forwardedFrom?.comment, "Check section 2")
        XCTAssertEqual(projected.forwardedFrom?.mediaIds, ["med_src_1"])
        XCTAssertEqual(projected.media?.map(\.id), ["med_src_1", "med_comment_1"])

        let parts = MessageForwardLogic.resolveForwardedMessageParts(projected)
        XCTAssertTrue(parts.isStructured)
        XCTAssertEqual(parts.forwardedText, "Line 1\n\n  Line 2")
        XCTAssertEqual(parts.commentText, "Check section 2")
        XCTAssertEqual(parts.forwardedMedia.map(\.id), ["med_src_1"])
        XCTAssertEqual(parts.commentMedia.map(\.id), ["med_comment_1"])
    }

    func testForwardLogicRun20261230aEdgeCases() {
        // previewSnippet CRLF/CR/LF collapsing, empty lines, exact-fit & overflow truncation, CJK
        XCTAssertEqual(MessageForwardLogic.previewSnippet("", maxLen: 180), "")
        XCTAssertEqual(MessageForwardLogic.previewSnippet("   \r\n\t\r  ", maxLen: 180), "")
        XCTAssertEqual(MessageForwardLogic.previewSnippet("hello", maxLen: 0), "")
        XCTAssertEqual(MessageForwardLogic.previewSnippet("  a  \r\n\r\n  b\r  c  ", maxLen: 180), "a b c")
        XCTAssertEqual(MessageForwardLogic.previewSnippet("abc\ndef", maxLen: 3), "abc…")
        XCTAssertEqual(MessageForwardLogic.previewSnippet("abc\ndef", maxLen: 4), "abc …")
        XCTAssertEqual(MessageForwardLogic.previewSnippet("abc\n   \n", maxLen: 3), "abc")
        XCTAssertEqual(MessageForwardLogic.previewSnippet("  第一行  \r\n  第二行  ", maxLen: 3), "第一行…") // i18n:allow-cjk

        // resolveForwardedMessageParts: empty media, >4 mediaIds (Set path), and whitespace-only mediaIds
        let manyMedia = (0..<8).map { MessageMedia(id: "m\($0)", kind: "image", url: "/api/media/m\($0)", name: "m\($0).png") }
        let manyMsg = ChatMessage(
            id: "msg_many",
            role: "user",
            text: "",
            media: manyMedia,
            forwardedFrom: MessageForwardedFrom(
                botId: "alpha",
                messageId: "orig_many",
                text: "  body  ",
                mediaIds: [" m0 ", "m1", "m2", "m3", "m4", ""],
                comment: "  note  ",
                hasPayload: true
            )
        )
        let manyParts = MessageForwardLogic.resolveForwardedMessageParts(manyMsg)
        XCTAssertTrue(manyParts.isStructured)
        XCTAssertEqual(manyParts.forwardedText, "body")
        XCTAssertEqual(manyParts.commentText, "note")
        XCTAssertEqual(manyParts.forwardedMedia.map(\.id), ["m0", "m1", "m2", "m3", "m4"])
        XCTAssertEqual(manyParts.commentMedia.map(\.id), ["m5", "m6", "m7"])

        // isForwardable: whitespace-only vs non-empty vs media-only
        XCTAssertFalse(makeMessage(id: "ws_1", role: "user", text: "   \n\t  ").isForwardable)
        XCTAssertTrue(makeMessage(id: "ok_1", role: "user", text: "x").isForwardable)
        XCTAssertTrue(ChatMessage(id: "med_1", role: "assistant", text: "", media: [manyMedia[0]]).isForwardable)
    }

    func testMergedForwardAndMultiSelectHelpers() throws {
        let img = MessageMedia(id: "med_1", kind: "image", url: "/api/media/med_1", name: "chart.png")
        let m1 = ChatMessage(id: "m1", role: "user", text: "First question", media: [img], createdAt: "2026-12-30T10:00:00Z")
        let m2 = ChatMessage(id: "m2", role: "assistant", text: "Line 1\nLine 2", createdAt: "2026-12-30T10:01:00Z")

        let pending = MessageForwardLogic.buildMergedPendingForward(
            sourceBotId: "alpha",
            sourceBotName: "Alpha",
            messages: [m1, m2],
            youLabel: "You",
            attachmentFallback: "[Attachment]"
        )
        XCTAssertTrue(pending.isMerged)
        XCTAssertEqual(pending.messageIds, ["m1", "m2"])
        XCTAssertEqual(pending.items?.count, 2)
        XCTAssertEqual(pending.media?.map(\.id), ["med_1"])

        let commentAtt = MessageMedia(id: "med_comment", kind: "file", url: "/api/media/med_comment", name: "note.txt")
        let entry = OutboxEntry(
            clientMsgId: "cli_merged_1",
            scope: "profile:s1",
            targetKind: "bot",
            targetId: "beta",
            botId: "beta",
            text: "Review these",
            mediaIds: ["med_comment"],
            media: [commentAtt],
            attachments: [],
            mode: nil,
            replyTo: nil,
            forward: pending,
            status: .sending,
            error: nil,
            createdAt: "2026-12-30T10:05:00Z"
        )
        var projected = entry.toChatMessage()
        XCTAssertEqual(projected.forwardedFrom?.isMerged, true)
        XCTAssertEqual(projected.forwardedFrom?.items?.count, 2)
        let parts = MessageForwardLogic.resolveForwardedMessageParts(projected)
        XCTAssertTrue(parts.isMerged)
        XCTAssertEqual(parts.mergedItems.count, 2)
        XCTAssertEqual(parts.mergedItems[0].media.map(\.id), ["med_1"])
        XCTAssertEqual(parts.commentMedia.map(\.id), ["med_comment"])
        XCTAssertEqual(parts.commentText, "Review these")

        // Settled merged forward card must NOT be forwardable (no nested re-forwarding)
        projected.id = "msg_settled_merged"
        projected.sendStatus = nil
        XCTAssertFalse(projected.isForwardable)

        // Copy formatting
        let copyText = MessageForwardLogic.formatSelectedMessagesForCopy(
            messages: [m1, m2],
            botName: "Alpha",
            youLabel: "You",
            attachmentFallback: "[Attachment]"
        )
        XCTAssertEqual(copyText, "You: First question\n\nAlpha:\nLine 1\nLine 2")

        // Multi-select range with Shift+Click and maxCount
        let ids = ["m1", "m2", "m3", "m4", "m5"]
        let r1 = MessageForwardLogic.toggleMultiSelectRange(selectableIds: ids, selectedIds: ["m2"], clickedId: "m4", anchorId: "m2", shiftPressed: true, maxCount: 50)
        XCTAssertEqual(r1.next, Set(["m2", "m3", "m4"]))
        XCTAssertFalse(r1.hitLimit)
        let r2 = MessageForwardLogic.toggleMultiSelectRange(selectableIds: ids, selectedIds: ["m1", "m2"], clickedId: "m5", anchorId: "m2", shiftPressed: true, maxCount: 3)
        XCTAssertEqual(r2.next.count, 3)
        XCTAssertTrue(r2.hitLimit)
    }

    func testComputeVisibleUserStatusFlagsCollapsesConsecutiveSameStatusAndPreservesBoundaries() {
        // 1. Consecutive same-status user messages only show subscript on the latest bubble
        let sameReplied: [UserStatusVisibilityItem] = [
            UserStatusVisibilityItem(isUser: true, statusKey: .replied),
            UserStatusVisibilityItem(isUser: true, statusKey: .replied),
            UserStatusVisibilityItem(isUser: true, statusKey: .replied),
            UserStatusVisibilityItem(isUser: false),
        ]
        XCTAssertEqual(
            computeVisibleUserStatusFlags(count: sameReplied.count) { sameReplied[$0] },
            [false, false, true, false]
        )

        // 2. Adjacent user messages with different statuses stay independent
        let mixed: [UserStatusVisibilityItem] = [
            UserStatusVisibilityItem(isUser: true, statusKey: .replied),
            UserStatusVisibilityItem(isUser: true, statusKey: .processing),
            UserStatusVisibilityItem(isUser: true, statusKey: .processing),
            UserStatusVisibilityItem(isUser: true, statusKey: .queued),
            UserStatusVisibilityItem(isUser: true, statusKey: .queuedFront),
        ]
        XCTAssertEqual(
            computeVisibleUserStatusFlags(count: mixed.count) { mixed[$0] },
            [true, false, true, true, true]
        )

        // 3. Failed status always stays visible and never merges with adjacent messages
        let withFailed: [UserStatusVisibilityItem] = [
            UserStatusVisibilityItem(isUser: true, statusKey: .delivered),
            UserStatusVisibilityItem(isUser: true, alwaysShow: true, statusKey: nil),
            UserStatusVisibilityItem(isUser: true, alwaysShow: true, statusKey: nil),
            UserStatusVisibilityItem(isUser: true, statusKey: .delivered),
        ]
        XCTAssertEqual(
            computeVisibleUserStatusFlags(count: withFailed.count) { withFailed[$0] },
            [true, true, true, true]
        )

        // 4. Visual separators (timestamp, live turn, anchored overlay) break consecutive grouping
        let withSeparators: [UserStatusVisibilityItem] = [
            UserStatusVisibilityItem(isUser: true, statusKey: .delivered, hasSeparatorBefore: true),
            UserStatusVisibilityItem(isUser: true, statusKey: .delivered, hasSeparatorBefore: false),
            UserStatusVisibilityItem(isUser: true, statusKey: .delivered, hasSeparatorBefore: true),
            UserStatusVisibilityItem(isUser: true, statusKey: .delivered, hasSeparatorBefore: false),
        ]
        XCTAssertEqual(
            computeVisibleUserStatusFlags(count: withSeparators.count) { withSeparators[$0] },
            [false, true, false, true]
        )

        // 5. Hidden rows do not split adjacent user bubbles unless they carry a visible separator
        let withHidden: [UserStatusVisibilityItem] = [
            UserStatusVisibilityItem(isUser: true, statusKey: .replied),
            UserStatusVisibilityItem(isUser: false, hasSeparatorBefore: false, hidden: true),
            UserStatusVisibilityItem(isUser: true, statusKey: .replied),
            UserStatusVisibilityItem(isUser: false, hasSeparatorBefore: true, hidden: true),
            UserStatusVisibilityItem(isUser: true, statusKey: .replied),
        ]
        XCTAssertEqual(
            computeVisibleUserStatusFlags(count: withHidden.count) { withHidden[$0] },
            [false, false, true, false, true]
        )

        // 6. resolveUserMessageStatusGroupKey parity
        XCTAssertNil(resolveUserMessageStatusGroupKey(sendStatus: .failed, appliedMode: nil, durableStatus: nil))
        XCTAssertEqual(resolveUserMessageStatusGroupKey(sendStatus: .sending, appliedMode: nil, durableStatus: nil), .sending)
        XCTAssertEqual(resolveUserMessageStatusGroupKey(sendStatus: .acceptedQueued, appliedMode: "queue", durableStatus: nil), .queued)
        XCTAssertEqual(resolveUserMessageStatusGroupKey(sendStatus: .acceptedQueued, appliedMode: "queued_front", durableStatus: nil), .queuedFront)
        XCTAssertEqual(resolveUserMessageStatusGroupKey(sendStatus: .acceptedDurablePending, appliedMode: nil, durableStatus: nil), .delivered)
        XCTAssertEqual(resolveUserMessageStatusGroupKey(sendStatus: nil, appliedMode: nil, durableStatus: .processing), .processing)
        XCTAssertEqual(resolveUserMessageStatusGroupKey(sendStatus: nil, appliedMode: nil, durableStatus: .replied), .replied)
        XCTAssertEqual(resolveUserMessageStatusGroupKey(sendStatus: nil, appliedMode: nil, durableStatus: nil), .delivered)
    }

    func testBotReadAtWithoutDurableReplyNeverShowsReplied() {
        var readOnlyUser = makeMessage(id: "m_u_read", role: "user", text: "create specialist")
        readOnlyUser.sessionId = "s1"
        readOnlyUser.turn = 5
        readOnlyUser.botReadAt = "2026-12-30T14:36:46Z"

        // Idle without a later assistant/card/stage reply must stay .delivered, NEVER .replied.
        let idleStatuses = computeUserMessageStatuses(
            messages: [readOnlyUser],
            botBusy: false,
            botCompacting: false,
            liveTurn: nil
        )
        XCTAssertEqual(idleStatuses["m_u_read"], .delivered)

        // While bot is actively working, botReadAt marks .processing.
        let busyStatuses = computeUserMessageStatuses(
            messages: [readOnlyUser],
            botBusy: true,
            botCompacting: false,
            liveTurn: LiveTurn(turnId: "t5", sessionId: "s1", turn: 5, text: "streaming")
        )
        XCTAssertEqual(busyStatuses["m_u_read"], .processing)

        // Once a real assistant reply arrives after the user message, status flips to .replied.
        var reply = makeMessage(id: "m_a_5", role: "assistant", text: "done")
        reply.sessionId = "s1"
        reply.turn = 5
        let repliedStatuses = computeUserMessageStatuses(
            messages: [readOnlyUser, reply],
            botBusy: false,
            botCompacting: false,
            liveTurn: nil
        )
        XCTAssertEqual(repliedStatuses["m_u_read"], .replied)
    }

    @MainActor
    func testLiveTurnHandoffProbesLoadMessagesBeforeClearingAndCapsZombies() async {
        var u1 = makeMessage(id: "u1", role: "user", text: "q1")
        u1.sessionId = "s1"
        u1.turn = 1
        var a1 = makeMessage(id: "a1", role: "assistant", text: "r1")
        a1.sessionId = "s1"
        a1.turn = 1
        var u2 = makeMessage(id: "u2", role: "user", text: "q2")
        u2.sessionId = "s1"
        u2.turn = 2
        var a2 = makeMessage(id: "a2", role: "assistant", text: "r2")
        a2.sessionId = "s1"
        a2.turn = 2

        let lt2 = LiveTurn(turnId: "t2", sessionId: "s1", turn: 2, afterMessageId: "u2", text: "streaming r2")
        XCTAssertFalse(hasDurableReplyForLiveTurn(messages: [u1, a1, u2], liveTurn: lt2))
        XCTAssertTrue(hasDurableReplyForLiveTurn(messages: [u1, a1, u2, a2], liveTurn: lt2))

        // Probe 1 finds nothing -> keeps liveTurn alive; Probe 2 pulls a2 -> clears cleanly.
        var msgs: [ChatMessage] = [u1, a1, u2]
        var refreshes = 0
        var cleared = 0
        await runLiveTurnHandoff(
            delaysMs: [0, 0, 0],
            sleep: { _ in },
            isStillHolding: { true },
            hasDurableReply: { hasDurableReplyForLiveTurn(messages: msgs, liveTurn: lt2) },
            refreshMessages: {
                refreshes += 1
                if refreshes == 2 {
                    msgs.append(a2)
                }
            },
            clearLiveTurn: { cleared += 1 }
        )
        XCTAssertEqual(refreshes, 2)
        XCTAssertEqual(cleared, 1)

        // Aborted turn with no reply ever arriving -> exhausts probes and clears at final ceiling.
        var abortRefreshes = 0
        var abortCleared = 0
        await runLiveTurnHandoff(
            delaysMs: [0, 0, 0],
            sleep: { _ in },
            isStillHolding: { true },
            hasDurableReply: { false },
            refreshMessages: { abortRefreshes += 1 },
            clearLiveTurn: { abortCleared += 1 }
        )
        XCTAssertEqual(abortRefreshes, 3)
        XCTAssertEqual(abortCleared, 1)
    }

    func testSubtaskMessageOriginAndContextMenuActionGating() {
        let taskRef = StageRef(id: "task:tsk_redis", kind: "task", title: "Inspect Redis timeouts", subtitle: "completed", taskId: "tsk_redis", closable: true)
        var subMsg = makeMessage(id: "m_sub", role: "assistant", text: "Root cause found")
        subMsg.stage = taskRef
        subMsg.durationMs = 48_000

        let origin = MessageBubble.resolveSubtaskOrigin(msg: subMsg, liveTask: nil)
        XCTAssertEqual(origin?.taskId, "tsk_redis")
        XCTAssertEqual(origin?.title, "Inspect Redis timeouts")
        XCTAssertEqual(origin?.durationText, "48.0s")
        XCTAssertEqual(origin?.subtitle, "Inspect Redis timeouts · 48.0s")

        // Normal assistant, user, card, stage, file stage, and cross-bot collab tasks must return nil
        let plainMsg = makeMessage(id: "m_plain", role: "assistant", text: "Normal reply")
        XCTAssertNil(MessageBubble.resolveSubtaskOrigin(msg: plainMsg, liveTask: nil))

        var userMsg = makeMessage(id: "m_user", role: "user", text: "User")
        userMsg.stage = taskRef
        XCTAssertNil(MessageBubble.resolveSubtaskOrigin(msg: userMsg, liveTask: nil))

        var cardMsg = makeMessage(id: "m_card", role: "card", text: "Card")
        cardMsg.stage = taskRef
        XCTAssertNil(MessageBubble.resolveSubtaskOrigin(msg: cardMsg, liveTask: nil))

        var stageMsg = makeMessage(id: "m_stage", role: "stage", text: "Stage")
        stageMsg.stage = taskRef
        XCTAssertNil(MessageBubble.resolveSubtaskOrigin(msg: stageMsg, liveTask: nil))

        let collabTask = BotTask(id: "tsk_redis", botId: "alpha", kind: "worker", title: "Collab", prompt: "p", status: "completed", deviceId: "local", replyToBotId: "coordinator")
        XCTAssertNil(MessageBubble.resolveSubtaskOrigin(msg: subMsg, liveTask: collabTask))

        // Context menu callbacks expose onViewSubsession only for assistant messages when provided
        var opened = false
        let subActions = MessageBubble.buildActionCallbacks(
            msg: subMsg,
            onReply: { _, _ in },
            onViewSubsession: { opened = true },
            viewSubsessionSubtitle: origin?.subtitle
        )
        XCTAssertNotNil(subActions?.onViewSubsession)
        XCTAssertEqual(subActions?.viewSubsessionSubtitle, "Inspect Redis timeouts · 48.0s")
        subActions?.onViewSubsession?()
        XCTAssertTrue(opened)

        let plainActions = MessageBubble.buildActionCallbacks(msg: plainMsg, onReply: { _, _ in })
        XCTAssertNil(plainActions?.onViewSubsession)

        let userActions = MessageBubble.buildActionCallbacks(
            msg: userMsg,
            onReply: { _, _ in },
            onViewSubsession: { XCTFail("user message must not expose view subsession") },
            viewSubsessionSubtitle: "should not attach"
        )
        XCTAssertNil(userActions?.onViewSubsession)
        XCTAssertNil(userActions?.viewSubsessionSubtitle)
    }
}
