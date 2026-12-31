import Foundation
import XCTest
@testable import Pebble

@MainActor
final class TelegramP0XCTests: XCTestCase {
    private func makeMessage(
        id: String,
        botId: String = "alpha",
        role: String = "assistant",
        text: String = "hello",
        createdAt: String = "2026-12-20T08:00:00Z"
    ) -> ChatMessage {
        ChatMessage(
            id: id,
            botId: botId,
            sessionId: "ses_1",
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
            rotation: nil
        )
    }

    func testCapabilityGatingDefaultsOffForLegacyServer() {
        let store = HubStore(autoConnect: false, ephemeralPrefs: true)
        XCTAssertFalse(store.serverSupportsMessagePagination)
        XCTAssertFalse(store.serverSupportsReadSync)
        XCTAssertFalse(store.serverSupportsGlobalSearch)

        store.serverInfo = ServerInfo(
            protocolVersion: 2,
            minClientProtocol: 2,
            minNodeProtocol: 2,
            version: "0.3.178",
            commit: nil,
            hostId: "h1",
            capabilities: ["stage.files", "chat.client_msg_id_echo"]
        )
        XCTAssertFalse(store.serverSupportsMessagePagination)
        XCTAssertFalse(store.serverSupportsReadSync)
        XCTAssertFalse(store.serverSupportsGlobalSearch)

        store.serverInfo = ServerInfo(
            protocolVersion: 2,
            minClientProtocol: 2,
            minNodeProtocol: 2,
            version: "0.3.179",
            commit: nil,
            hostId: "h1",
            capabilities: ["chat.message_pagination", "chat.read_sync", "chat.global_search"]
        )
        XCTAssertTrue(store.serverSupportsMessagePagination)
        XCTAssertTrue(store.serverSupportsReadSync)
        XCTAssertTrue(store.serverSupportsGlobalSearch)
    }

    func testMessagesAndBootstrapPaginationDecoding() throws {
        let pageJSON = """
        {
          "messages": [
            {"id":"m10","botId":"alpha","role":"assistant","text":"hi","createdAt":"2026-12-20T08:00:10Z"}
          ],
          "hasMoreBefore": true,
          "hasMoreAfter": true,
          "oldestId": "m10",
          "newestId": "m10",
          "anchorFound": true
        }
        """
        let page = try JSONDecoder().decode(MessagesResp.self, from: Data(pageJSON.utf8))
        XCTAssertEqual(page.messages?.map(\.id), ["m10"])
        XCTAssertEqual(page.hasMoreBefore, true)
        XCTAssertEqual(page.hasMoreAfter, true)
        XCTAssertEqual(page.oldestId, "m10")
        XCTAssertEqual(page.newestId, "m10")
        XCTAssertEqual(page.anchorFound, true)

        let missingJSON = """
        {"messages": [], "hasMoreBefore": false, "hasMoreAfter": false, "anchorFound": false}
        """
        let missing = try JSONDecoder().decode(MessagesResp.self, from: Data(missingJSON.utf8))
        XCTAssertEqual(missing.anchorFound, false)
        XCTAssertEqual(missing.messages?.isEmpty, true)

        let bootJSON = """
        {
          "bots": [{"id":"alpha","name":"Alpha","unreadCount":3,"lastReadMsgId":"m5","firstUnreadMsgId":"m6","manualUnread":false}],
          "activeBotId": "alpha",
          "activeMessagesHasMoreBefore": true,
          "activeMessages": [{"id":"m6","botId":"alpha","role":"assistant","text":"new","createdAt":"2026-12-20T08:00:06Z"}]
        }
        """
        let boot = try JSONDecoder().decode(BootstrapResp.self, from: Data(bootJSON.utf8))
        XCTAssertEqual(boot.activeMessagesHasMoreBefore, true)
        XCTAssertEqual(boot.bots?.first?.unreadCount, 3)
        XCTAssertEqual(boot.bots?.first?.lastReadMsgId, "m5")
        XCTAssertEqual(boot.bots?.first?.firstUnreadMsgId, "m6")
        XCTAssertEqual(boot.bots?.first?.manualUnread, false)
    }

    func testSSEBotReadDecodingFramingAndCoalescing() {
        let raw = Data("""
        {"seq":14,"payload":{"botId":"alpha","lastReadAt":"2026-12-20T08:05:00Z","lastReadMsgId":"m50","firstUnreadMsgId":"m51","unreadCount":2,"manualUnread":false}}
        """.utf8)
        let frame = SSEEventDecoder.decode(event: "bot_read", rawData: raw, decoder: JSONDecoder())
        XCTAssertEqual(frame?.seq, 14)
        if case let .botRead(payload)? = frame?.event {
            XCTAssertEqual(payload.botId, "alpha")
            XCTAssertEqual(payload.lastReadMsgId, "m50")
            XCTAssertEqual(payload.firstUnreadMsgId, "m51")
            XCTAssertEqual(payload.unreadCount, 2)
            XCTAssertEqual(payload.manualUnread, false)
        } else {
            XCTFail("expected .botRead event")
        }

        // Frame parser round-trip with interned "bot_read" event name
        var parser = SSEFrameParser()
        var parsedEvents: [(String, String, Data)] = []
        let wire = "event: bot_read\nid: 15\ndata: {\"botId\":\"alpha\",\"unreadCount\":0,\"lastReadMsgId\":\"m52\"}\n\n"
        parser.feed(Data(wire.utf8)) { ev, id, data, hasData in
            if hasData { parsedEvents.append((ev, id, data)) }
        }
        XCTAssertEqual(parsedEvents.count, 1)
        XCTAssertEqual(parsedEvents[0].0, "bot_read")
        XCTAssertEqual(parsedEvents[0].1, "15")

        // Coalescing consecutive bot_read for the same bot keeps latest payload
        let p1 = BotReadPayload(botId: "alpha", lastReadMsgId: "m50", unreadCount: 2)
        let p2 = BotReadPayload(botId: "alpha", lastReadMsgId: "m52", unreadCount: 0)
        let coalesced = SSEEventDecoder.coalesceDecodedEvents([
            (event: .botRead(p1), needsResync: false),
            (event: .botRead(p2), needsResync: true),
        ])
        XCTAssertEqual(coalesced.count, 1)
        XCTAssertEqual(coalesced[0].needsResync, true)
        if case let .botRead(merged) = coalesced[0].event {
            XCTAssertEqual(merged.lastReadMsgId, "m52")
            XCTAssertEqual(merged.unreadCount, 0)
        } else {
            XCTFail("expected coalesced .botRead")
        }
    }

    func testStoreReadSyncAndDetachedHistoryWindowBehavior() throws {
        let store = HubStore(autoConnect: false, ephemeralPrefs: true)
        store.serverInfo = ServerInfo(
            protocolVersion: 2,
            minClientProtocol: 2,
            minNodeProtocol: 2,
            version: "0.3.179",
            commit: nil,
            hostId: "h1",
            capabilities: ["chat.message_pagination", "chat.read_sync", "chat.global_search"]
        )

        let botsJSON = """
        [
          {"id":"alpha","name":"Alpha","unreadCount":3,"lastReadMsgId":"m10","firstUnreadMsgId":"m11","manualUnread":false},
          {"id":"beta","name":"Beta","unreadCount":0,"manualUnread":true}
        ]
        """
        let decodedBots = try JSONDecoder().decode([BotStatus].self, from: Data(botsJSON.utf8))
        store.bots = decodedBots
        store.syncReadStatesFromBots(decodedBots)
        XCTAssertEqual(store.unread["alpha"], 3)
        XCTAssertEqual(store.unread["beta"], 1)
        XCTAssertEqual(store.botReadStates["alpha"]?.firstUnreadMsgId, "m11")

        // Multi-device read sync clears badge when another device reads alpha
        store.applyBotReadPayload(BotReadPayload(botId: "alpha", lastReadMsgId: "m13", unreadCount: 0, manualUnread: false))
        XCTAssertNil(store.unread["alpha"])
        XCTAssertEqual(store.botReadStates["alpha"]?.unreadCount, 0)
        XCTAssertEqual(store.bot(for: "alpha")?.unreadCount, 0)

        // Detached aroundId history window isolates live incoming SSE messages from historical slice
        store.msgs["alpha"] = [
            makeMessage(id: "m1", text: "historic 1", createdAt: "2026-12-10T08:00:01Z"),
            makeMessage(id: "m2", text: "historic 2", createdAt: "2026-12-10T08:00:02Z"),
        ]
        store.messageWindows["alpha"] = ChatMessageWindowState(
            hasMoreBefore: true,
            hasMoreAfter: true,
            oldestId: "m1",
            newestId: "m2"
        )
        let incomingLive = makeMessage(id: "m999", role: "assistant", text: "brand new reply", createdAt: "2026-12-20T09:00:00Z")
        store.pushIncoming("alpha", incomingLive)

        XCTAssertEqual(store.msgs["alpha"]?.map(\.id), ["m1", "m2"], "live message must not append into detached history window")
        XCTAssertEqual(store.last["alpha"]?.id, "m999", "sidebar preview still updates to latest message")
        XCTAssertEqual(store.messageWindows["alpha"]?.detachedNewMessageCount, 1)
        XCTAssertEqual(store.unread["alpha"], 1)
    }

    func testDeltaUpdatePreservesHasMoreBeforeWhenNil() {
        let store = HubStore(autoConnect: false, ephemeralPrefs: true)
        store.serverInfo = ServerInfo(
            protocolVersion: 2,
            minClientProtocol: 2,
            minNodeProtocol: 2,
            version: "0.3.179",
            commit: nil,
            hostId: "h1",
            capabilities: ["chat.message_pagination"]
        )
        store.updateMessageWindowFromLatest("alpha", hasMoreBefore: true, hasMoreAfter: false, oldestId: "m50", newestId: "m250")
        XCTAssertEqual(store.messageWindow(for: "alpha").hasMoreBefore, true)

        // Delta fetch returns nil hasMoreBefore -> must preserve existing true!
        store.updateMessageWindowFromLatest("alpha", hasMoreBefore: nil, hasMoreAfter: false, oldestId: "m50", newestId: "m251", preserveHasMoreBeforeIfNil: true)
        XCTAssertEqual(store.messageWindow(for: "alpha").hasMoreBefore, true)
        XCTAssertEqual(store.messageWindow(for: "alpha").newestId, "m251")
    }

    func testBotReadBeforeMessageDoesNotCreateGhostUnread() {
        let store = HubStore(autoConnect: false, ephemeralPrefs: true)
        store.serverInfo = ServerInfo(
            protocolVersion: 2,
            minClientProtocol: 2,
            minNodeProtocol: 2,
            version: "0.3.192",
            commit: nil,
            hostId: "h1",
            capabilities: ["chat.message_pagination", "chat.read_sync", "chat.global_search"]
        )

        // bot_read arrives BEFORE SSE message for the same or earlier messages.
        store.applyBotReadPayload(BotReadPayload(
            botId: "alpha",
            lastReadAt: "2026-12-30T10:00:05.000000000Z",
            lastReadMsgId: "m05",
            firstUnreadMsgId: nil,
            unreadCount: 0,
            manualUnread: false
        ))

        let coveredEarlier = makeMessage(id: "m04", role: "assistant", text: "earlier", createdAt: "2026-12-30T10:00:04.000000000Z")
        let coveredExact = makeMessage(id: "m05", role: "assistant", text: "exact", createdAt: "2026-12-30T10:00:05Z")
        let coveredTie = makeMessage(id: "m04_tie", role: "assistant", text: "tie", createdAt: "2026-12-30T10:00:05.000000000Z")
        store.pushIncoming("alpha", coveredEarlier)
        store.pushIncoming("alpha", coveredExact)
        store.pushIncoming("alpha", coveredTie)

        XCTAssertNil(store.unread["alpha"], "covered messages must not create ghost unread badge")
        XCTAssertEqual(store.botReadStates["alpha"]?.unreadCount, 0)
        XCTAssertNil(store.botReadStates["alpha"]?.firstUnreadMsgId)

        // Detached history window must also ignore already-read messages.
        store.messageWindows["alpha"] = ChatMessageWindowState(hasMoreBefore: true, hasMoreAfter: true, oldestId: "m01", newestId: "m02")
        let coveredDetached = makeMessage(id: "m03", role: "assistant", text: "old detached", createdAt: "2026-12-30T10:00:03Z")
        store.pushIncoming("alpha", coveredDetached)
        XCTAssertNil(store.unread["alpha"])
        XCTAssertEqual(store.botReadStates["alpha"]?.unreadCount, 0)
        XCTAssertNil(store.botReadStates["alpha"]?.firstUnreadMsgId)

        // Message strictly after read cursor DOES increment unreadCount and set firstUnreadMsgId.
        store.messageWindows["alpha"] = ChatMessageWindowState(hasMoreBefore: false, hasMoreAfter: false)
        let newer = makeMessage(id: "m06", role: "assistant", text: "genuinely unread", createdAt: "2026-12-30T10:00:05.000000001Z")
        store.pushIncoming("alpha", newer)
        XCTAssertEqual(store.unread["alpha"], 1)
        XCTAssertEqual(store.botReadStates["alpha"]?.unreadCount, 1)
        XCTAssertEqual(store.botReadStates["alpha"]?.firstUnreadMsgId, "m06")
    }

    func testScheduleMarkBotReadRollbackOnCancelAndFailure() async {
        let store = HubStore(autoConnect: false, ephemeralPrefs: true)
        store.serverInfo = ServerInfo(
            protocolVersion: 2,
            minClientProtocol: 2,
            minNodeProtocol: 2,
            version: "0.3.192",
            commit: nil,
            hostId: "h1",
            capabilities: ["chat.message_pagination", "chat.read_sync"]
        )
        store.baseURL = "http://127.0.0.1:1"
        store.connState = .connected

        let initialRead = BotReadStateSnapshot(
            unreadCount: 2,
            lastReadAt: "2026-12-30T10:00:01Z",
            lastReadMsgId: "m1",
            firstUnreadMsgId: "m2",
            manualUnread: false
        )
        store.botReadStates["alpha"] = initialRead
        store.unread["alpha"] = 2
        store.msgs["alpha"] = [
            makeMessage(id: "m1", role: "assistant", text: "1", createdAt: "2026-12-30T10:00:01Z"),
            makeMessage(id: "m2", role: "assistant", text: "2", createdAt: "2026-12-30T10:00:02Z"),
            makeMessage(id: "m3", role: "assistant", text: "3", createdAt: "2026-12-30T10:00:03Z"),
        ]

        // 1. Cancellation during debounce rolls back optimistic read state so subsequent mark-read can retry.
        store.scheduleMarkBotRead("alpha", immediate: false)
        XCTAssertNil(store.unread["alpha"], "expected immediate optimistic clear")
        XCTAssertEqual(store.botReadStates["alpha"]?.unreadCount, 0)
        XCTAssertEqual(store.botReadStates["alpha"]?.lastReadMsgId, "m3")

        let pendingTask = store.markReadTasks["alpha"]
        XCTAssertNotNil(pendingTask)
        pendingTask?.cancel()
        await pendingTask?.value

        XCTAssertEqual(store.botReadStates["alpha"], initialRead, "expected cancelled debounce task to rollback read state")
        XCTAssertEqual(store.unread["alpha"], 2, "expected cancelled debounce task to restore unread badge")
        XCTAssertTrue(
            ChatUnreadLogic.shouldSendMarkRead(
                supportsReadSync: true,
                isConnected: true,
                isDetachedHistoryWindow: false,
                readState: store.botReadStates["alpha"],
                latestServerMsgId: "m3",
                lastReportedMsgId: store.lastReportedReadMsgId["alpha"]
            )
        )

        // 2. Transient HTTP failure rolls back optimistic read state so retry succeeds later.
        store.scheduleMarkBotRead("alpha", immediate: true)
        XCTAssertNil(store.unread["alpha"])
        XCTAssertEqual(store.botReadStates["alpha"]?.unreadCount, 0)
        let failedTask = store.markReadTasks["alpha"]
        XCTAssertNotNil(failedTask)
        await failedTask?.value

        XCTAssertEqual(store.botReadStates["alpha"], initialRead, "expected failed PUT /read to rollback read state")
        XCTAssertEqual(store.unread["alpha"], 2, "expected failed PUT /read to restore unread badge")
        XCTAssertTrue(
            ChatUnreadLogic.shouldSendMarkRead(
                supportsReadSync: true,
                isConnected: true,
                isDetachedHistoryWindow: false,
                readState: store.botReadStates["alpha"],
                latestServerMsgId: "m3",
                lastReportedMsgId: store.lastReportedReadMsgId["alpha"]
            )
        )
    }
}
