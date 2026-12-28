import Foundation

// Reproducible microbenchmark for Run 20261229b Apple client optimizations.
// Measures:
//   1. CachedTimelineEntry.id style clientMsgId trimming (trimmingCharacters vs fastTrimWhitespace)
//   2. pushIncoming reverse linear scan clientMsgId matching
//   3. deduplicateDurableMessagesByClientMsgId (no-dup fast path and dup path)
//   4. mergeFetchedMessages (201 fetched vs 200 current)
//   5. findLiveTurnInsertIndex (200 msgs, integer epoch ms vs Date parseISO)
//   6. MessageOutboxLogic.findMatchingLocalPlaceholderIndex (201 msgs, local placeholder at tail)
//
// Run with:
//   swiftc -O -parse-as-library apps/apple/Pebble/Models.swift \
//     apps/apple/Pebble/Voice/VoicePolishModels.swift \
//     apps/apple/Pebble/Store/StoreHelpers.swift \
//     apps/apple/Pebble/Store/ChatHistoryCache.swift \
//     apps/apple/Pebble/Store/MessageOutboxStore.swift \
//     apps/apple/Pebble/Store/SSEEventDecoder.swift \
//     <stubs> apps/apple/Bench/Run20261229bPerfBench.swift -o /tmp/perf20261229b && /tmp/perf20261229b

private func nowNs() -> UInt64 {
    var ts = timespec()
    clock_gettime(CLOCK_MONOTONIC, &ts)
    return UInt64(ts.tv_sec) * 1_000_000_000 + UInt64(ts.tv_nsec)
}

private func measureMs(_ label: String, iters: Int, _ body: () -> Int) {
    _ = body() // warmup
    let t0 = nowNs()
    var sink = 0
    for _ in 0..<iters {
        sink &+= body()
    }
    let dtMs = Double(nowNs() - t0) / 1_000_000.0
    print(String(format: "%-48s %8.2f ms (iters=%d, sink=%d)", (label as NSString).utf8String!, dtMs, iters, sink))
}

@main
struct Run20261229bPerfBench {
    static func main() {
        let history: [ChatMessage] = (0..<200).map { i in
            let isUser = (i % 2 == 0)
            let cid: String? = isUser ? "cmsg_12345678-1234-1234-1234-\(String(format: "%012d", i))" : nil
            let ts = String(format: "2026-12-29T04:%02d:%02d.%03dZ", (i / 60) % 60, i % 60, (i * 7) % 1000)
            return ChatMessage(
                id: "msg_\(i)",
                botId: "bot_1",
                sessionId: "sess_abc123",
                turn: (i / 2) + 1,
                role: isUser ? "user" : "assistant",
                text: isUser ? "Hello world \(i)" : "Reply message \(i) with some text",
                createdAt: ts,
                clientMsgId: cid
            )
        }

        let historyWithDup: [ChatMessage] = history + [
            ChatMessage(
                id: "msg_dup_tail",
                botId: "bot_1",
                sessionId: "sess_abc123",
                turn: 100,
                role: "user",
                text: "Hello world 198",
                createdAt: "2026-12-29T04:10:00.000Z",
                clientMsgId: "cmsg_12345678-1234-1234-1234-000000000198"
            )
        ]

        var preFetchIds = Set<String>()
        preFetchIds.reserveCapacity(history.count)
        for m in history { preFetchIds.insert(m.id) }

        let liveForInsert = LiveTurn(
            turnId: "sess_abc123:101",
            sessionId: "sess_abc123",
            turn: 101,
            startedAt: 1_798_517_000_000,
            afterMessageId: nil
        )

        let fetchedNew = history + [
            ChatMessage(
                id: "msg_200",
                botId: "bot_1",
                sessionId: "sess_abc123",
                turn: 101,
                role: "user",
                text: "New msg",
                createdAt: "2026-12-29T04:11:00.000Z",
                clientMsgId: "cmsg_12345678-1234-1234-1234-000000000200"
            )
        ]

        let targetCid = "cmsg_00000000-0000-0000-0000-000000000000"
        measureMs("entry_id_fastTrim (200 msgs)", iters: 5000) {
            var h = 0
            for m in history {
                if m.role == "user", let raw = m.clientMsgId, !raw.isEmpty {
                    let cid = fastTrimWhitespace(raw)
                    h &+= cid.isEmpty ? m.id.utf8.count : cid.utf8.count
                } else {
                    h &+= m.id.utf8.count
                }
            }
            return h
        }
        measureMs("pushIncoming_scan_fastTrim (200 msgs)", iters: 5000) {
            history.lastIndex {
                guard !isSyntheticLocalMessage($0), let raw = $0.clientMsgId, !raw.isEmpty else { return false }
                return fastTrimWhitespace(raw) == targetCid
            } ?? -1
        }
        measureMs("deduplicateDurable (200 msgs, no-dup)", iters: 2000) {
            deduplicateDurableMessagesByClientMsgId(history).count
        }
        measureMs("deduplicateDurable (201 msgs, with-dup)", iters: 1000) {
            deduplicateDurableMessagesByClientMsgId(historyWithDup).count
        }
        measureMs("mergeFetchedMessages (201 vs 200)", iters: 1000) {
            mergeFetchedMessages(fetched: fetchedNew, current: history, preFetchIds: preFetchIds, serverSupportsClientMsgIDEcho: true).messages.count
        }
        measureMs("findLiveTurnInsertIndex (200 msgs)", iters: 5000) {
            findLiveTurnInsertIndex(
                count: history.count,
                messageAt: { history[$0] },
                live: liveForInsert,
                isBusy: true,
                queuedCount: 0,
                isCompacting: false,
                deterministicAnchor: false
            )
        }
        let localMsg = ChatMessage(
            id: "local_cmsg_target",
            botId: "bot_1",
            role: "user",
            text: "hi",
            createdAt: "2026-12-29T04:12:00.000Z",
            clientMsgId: "cmsg_target",
            sendStatus: .sending
        )
        let msgsWithLocal = history + [localMsg]
        let remoteConfirm = ChatMessage(
            id: "msg_confirm",
            botId: "bot_1",
            role: "user",
            text: "hi",
            createdAt: "2026-12-29T04:12:01.000Z",
            clientMsgId: "cmsg_target"
        )
        measureMs("findMatchingLocalPlaceholderIndex (201 msgs)", iters: 5000) {
            MessageOutboxLogic.findMatchingLocalPlaceholderIndex(in: msgsWithLocal, forIncoming: remoteConfirm, serverSupportsClientMsgIDEcho: true) ?? -1
        }
    }
}
