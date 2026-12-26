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
        hub.msgs["alpha"] = [entry.toChatMessage()]

        let serverMsg = makeMessage(id: "m_srv_99", role: "user", text: "hello world", createdAt: "2026-12-26T10:00:06Z", clientMsgId: cid)
        hub.pushIncoming("alpha", serverMsg)

        XCTAssertEqual(hub.msgs["alpha"]?.count, 1)
        XCTAssertEqual(hub.msgs["alpha"]?.first?.id, "m_srv_99")
        XCTAssertNil(hub.msgs["alpha"]?.first?.sendStatus)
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

    func testSendTimeoutsConvergedTo20Seconds() throws {
        let appleRoot = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
        let botsSwift = try String(contentsOf: appleRoot.appendingPathComponent("Pebble/Store/HubStore+Bots.swift"), encoding: .utf8)
        XCTAssertFalse(botsSwift.contains("timeout: 3600"), "sendMessage must not use 3600s timeout")
        XCTAssertTrue(botsSwift.contains("method: \"POST\", body: body, timeout: 20"), "sendMessage/sendToTask must use 20s timeout")
    }
}
