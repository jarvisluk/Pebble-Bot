import Foundation

// Reproducible microbenchmark for Run 20261229c Apple client optimizations.
// Measures:
//   1. Tool summary aggregation (steps -> label)
//   2. buildLiveTimeline (archived segments + multi-burst tool steps + streaming interim)
//   3. computeReadUserMessageIds (200 messages with sessionId & botReadAt)
//   4. SSEEventDecoder.fastDecodeTaskToolUse (string createdAt)
//   5. BotListLayoutState.resolve (100 bots, search query)
//
// Also verifies boundary safety of fastDecodeToolUse / fastDecodeTaskToolUse on truncated escapes.
//
// Run with:
//   swiftc -O -parse-as-library \
//     apps/apple/Pebble/Models.swift \
//     apps/apple/Pebble/Voice/VoicePolishModels.swift \
//     apps/apple/Pebble/Store/StoreHelpers.swift \
//     apps/apple/Pebble/Store/ChatHistoryCache.swift \
//     apps/apple/Pebble/Store/MessageOutboxStore.swift \
//     apps/apple/Pebble/Store/SSEEventDecoder.swift \
//     apps/apple/Pebble/BotListLayout.swift \
//     <stubs> apps/apple/Bench/Run20261229cPerfBench.swift -o /tmp/perf20261229c && /tmp/perf20261229c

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
    print(String(format: "%-52s %8.2f ms (iters=%d, sink=%d)", (label as NSString).utf8String!, dtMs, iters, sink))
}

@main
struct Run20261229cPerfBench {
    static func main() {
        let toolNames = ["Read", "Grep", "Edit", "Bash", "Glob", "Write", "Read", "Bash"]
        let steps: [LiveTurnStep] = (0..<40).map { i in
            LiveTurnStep(
                seq: i + 1,
                kind: "tool",
                tool: toolNames[i % toolNames.count],
                createdAt: 1_798_517_000_000 + Int64(i * 100),
                order: Int64((i / 8) * 100 + (i % 8) + 1)
            )
        }
        let segments: [LiveTurnSegment] = (0..<6).map { i in
            LiveTurnSegment(
                seq: i + 1,
                kind: i % 2 == 0 ? "thought" : "prose",
                text: "  Intermediate segment \(i) with some markdown content and details.  ",
                createdAt: 1_798_517_000_000 + Int64(i * 800),
                order: Int64(i * 100)
            )
        }
        let live = LiveTurn(
            turnId: "sess_bench:42",
            sessionId: "sess_bench",
            turn: 42,
            startedAt: 1_798_517_000_000,
            afterMessageId: nil,
            steps: steps,
            tools: nil,
            toolCount: steps.count,
            lastTool: "Bash",
            text: "Streaming tail output...",
            segmentSeq: 7,
            interimKind: "prose",
            interimText: "Streaming tail output...",
            interimOrder: 0,
            segments: segments
        )
        let sortedSteps = live.sortedSteps

        let history: [ChatMessage] = (0..<200).map { i in
            let isUser = (i % 2 == 0)
            let ts = String(format: "2026-12-29T04:%02d:%02d.%03dZ", (i / 60) % 60, i % 60, (i * 7) % 1000)
            return ChatMessage(
                id: "msg_\(i)",
                botId: "bot_1",
                sessionId: "sess_bench",
                turn: (i / 2) + 1,
                role: isUser ? "user" : "assistant",
                text: isUser ? "Hello world \(i)" : "Reply message \(i) with some text",
                createdAt: ts,
                botReadAt: isUser && i < 180 ? ts : nil
            )
        }

        let taskToolUseJSON = Data(#"{"seq":991,"taskId":"task_123","botId":"bot_1","tool":"Read","tools":["Read","Grep"],"createdAt":"  2026-12-29T04:10:00.000Z  "}"#.utf8)
        let taskToolUseEpochStrJSON = Data(#"{"seq":992,"taskId":"task_123","botId":"bot_1","tool":"Bash","createdAt":"1798517400000"}"#.utf8)

        let bots: [BotStatus] = (0..<100).map { i in
            BotStatus(
                id: "bot_\(i)",
                name: "Assistant \(i)",
                tag: i % 3 == 0 ? "eng" : "ops",
                description: "Bench bot number \(i) handling daily workflows"
            )
        }
        var lastTimestamps: [String: String] = [:]
        for i in 0..<100 {
            lastTimestamps["bot_\(i)"] = String(format: "2026-12-29T04:%02d:%02dZ", (i / 60) % 60, i % 60)
        }
        let layout = BotListLayoutState(pinnedIds: ["bot_0", "bot_1", "bot_2"])

        let tStub: (String, [String: String]) -> String = { key, vars in
            if let c = vars["count"] { return "\(key):\(c)" }
            return key
        }

        measureMs("toolSummary_aggregateAndParse (40 steps)", iters: 5000) {
            let chips = aggregateToolChips(steps: sortedSteps, fallbackTools: live.tools)
            return formatToolSummary(chips, t: tStub).utf8.count
        }
        measureMs("toolSummary_directSteps (40 steps)", iters: 5000) {
            formatToolSummary(steps: sortedSteps, fallbackTools: live.tools, t: tStub).utf8.count
        }
        precondition(
            formatToolSummary(aggregateToolChips(steps: sortedSteps, fallbackTools: live.tools), t: tStub) ==
            formatToolSummary(steps: sortedSteps, fallbackTools: live.tools, t: tStub),
            "toolSummary mismatch"
        )
        measureMs("buildLiveTimeline (6 segs, 40 steps, 5 bursts)", iters: 5000) {
            buildLiveTimeline(for: live, preSortedSteps: sortedSteps).count
        }
        measureMs("computeReadUserMessageIds (200 msgs)", iters: 5000) {
            computeReadUserMessageIds(messages: history, liveTurn: live).count
        }
        measureMs("fastDecodeTaskToolUse (ISO string createdAt)", iters: 10000) {
            SSEEventDecoder.fastDecodeTaskToolUse(from: taskToolUseJSON) != nil ? 1 : 0
        }
        measureMs("fastDecodeTaskToolUse (epoch string createdAt)", iters: 10000) {
            SSEEventDecoder.fastDecodeTaskToolUse(from: taskToolUseEpochStrJSON) != nil ? 1 : 0
        }
        measureMs("BotListLayoutState.resolve (100 bots, search)", iters: 2000) {
            layout.resolve(bots: bots, lastTimestamps: lastTimestamps, sortMode: .recent, query: "  ASSISTANT 4  ").searchResults.count
        }

        // Boundary check: truncated escape sequences must return nil (never read past end).
        let truncatedToolUse = Data("{\"tool\":\"abc\\".utf8)
        let truncatedTaskToolUse = Data("{\"tool\":\"abc\\".utf8)
        let unterminatedEscapedQuote = Data("{\"tool\":\"abc\\\"".utf8)
        let tu1 = SSEEventDecoder.fastDecodeToolUse(from: truncatedToolUse)
        let tu2 = SSEEventDecoder.fastDecodeTaskToolUse(from: truncatedTaskToolUse)
        let tu3 = SSEEventDecoder.fastDecodeToolUse(from: unterminatedEscapedQuote)
        let tu4 = SSEEventDecoder.fastDecodeTaskToolUse(from: unterminatedEscapedQuote)
        print("BOUNDARY_CHECK fastDecodeToolUse(truncated_bs)=\(tu1 == nil ? "nil" : "BUG") fastDecodeTaskToolUse(truncated_bs)=\(tu2 == nil ? "nil" : "BUG") fastDecodeToolUse(unterm_esc)=\(tu3 == nil ? "nil" : "BUG") fastDecodeTaskToolUse(unterm_esc)=\(tu4 == nil ? "nil" : "BUG")")
    }
}
