import Foundation

// Reproducible microbenchmark and correctness checks for Run 20261229e Apple client optimizations.
// Measures:
//   1. fastBoundedSuffixAppendInPlace (16KB ASCII, and 16KB x 500 stream)
//   2. mergeLiveTurnSteps (200->201 trim, and 500 sequential appends capped at 200)
//   3. mergeLiveTurnSegments (40->41 trim)
//   4. orderMessagesForDisplay (210 msgs / 70 agent_reply, and 1002 msgs / 334 agent_reply)
//   5. SSEFrameParser.feed (500 frames in 256B chunks)
//
// Run with:
//   swiftc -O -j8 -parse-as-library \
//     apps/apple/Pebble/Models.swift \
//     apps/apple/Pebble/Voice/VoicePolishModels.swift \
//     apps/apple/Pebble/Store/StoreHelpers.swift \
//     apps/apple/Pebble/Store/ChatHistoryCache.swift \
//     apps/apple/Pebble/Store/MessageOutboxStore.swift \
//     apps/apple/Pebble/Store/SSEEventDecoder.swift \
//     <stubs> apps/apple/Bench/Run20261229ePerfBench.swift -o /tmp/perf20261229e && /tmp/perf20261229e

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
    print(String(format: "%-54s %8.2f ms (iters=%d, sink=%d)", (label as NSString).utf8String!, dtMs, iters, sink))
}

@main
struct Run20261229ePerfBench {
    static func main() {
        // --- Correctness assertions ---
        // 1. ASCII suffix append (exact word boundary & non-aligned lengths)
        var sAscii = String(repeating: "a", count: 100)
        fastBoundedSuffixAppendInPlace(&sAscii, chunk: "0123456789", maxChars: 100)
        precondition(sAscii.count == 100 && sAscii.hasSuffix("0123456789"), "ASCII trim mismatch")

        // 2. Non-ASCII UTF-8 boundary (must NOT split multibyte characters)
        var sUtf8 = "你好世界" + String(repeating: "x", count: 10) // i18n:allow-cjk
        fastBoundedSuffixAppendInPlace(&sUtf8, chunk: "🚀🎉", maxChars: 12)
        precondition(sUtf8.count == 12 && sUtf8.hasSuffix("🚀🎉"), "UTF-8 trim mismatch")

        // 3. CRLF handling (must NOT treat \r\n as 2 separate characters)
        var sCrlf = "abcdef\r\nghi"
        fastBoundedSuffixAppendInPlace(&sCrlf, chunk: "jkl", maxChars: 6)
        precondition(sCrlf.count == 6 && sCrlf.hasSuffix("jkl"), "CRLF trim mismatch")

        // 4. mergeLiveTurnSteps trim + empty-incoming trim
        let fullSteps: [LiveTurnStep] = (1...205).map { LiveTurnStep(seq: $0, kind: "tool", tool: "Read") }
        let trimmedEmpty = mergeLiveTurnSteps(existing: fullSteps, incoming: [], maxSteps: 200)
        precondition(trimmedEmpty.count == 200 && trimmedEmpty.first?.seq == 6 && trimmedEmpty.last?.seq == 205, "empty incoming trim mismatch")
        let trimmedOne = mergeLiveTurnSteps(existing: Array(fullSteps.prefix(200)), incoming: [LiveTurnStep(seq: 201, kind: "tool", tool: "Bash")], maxSteps: 200)
        precondition(trimmedOne.count == 200 && trimmedOne.first?.seq == 2 && trimmedOne.last?.seq == 201, "single append trim mismatch")

        // 5. mergeLiveTurnSegments trim + empty-incoming trim
        let fullSegs: [LiveTurnSegment] = (1...45).map { LiveTurnSegment(seq: $0, kind: "prose", text: "seg \($0)") }
        let trimmedSegsEmpty = mergeLiveTurnSegments(existing: fullSegs, incoming: [], maxSegments: 40)
        precondition(trimmedSegsEmpty.count == 40 && trimmedSegsEmpty.first?.seq == 6 && trimmedSegsEmpty.last?.seq == 45, "segment empty trim mismatch")
        let trimmedSegsOne = mergeLiveTurnSegments(existing: Array(fullSegs.prefix(40)), incoming: [LiveTurnSegment(seq: 41, kind: "prose", text: "seg 41")], maxSegments: 40)
        precondition(trimmedSegsOne.count == 40 && trimmedSegsOne.first?.seq == 2 && trimmedSegsOne.last?.seq == 41, "segment single append trim mismatch")

        // --- Benchmarks ---
        let asciiBase = String(repeating: "x", count: 16_000)
        let asciiChunk = String(repeating: "y", count: 64)
        measureMs("fastBoundedSuffixAppendInPlace (16KB ASCII)", iters: 4000) {
            var s = asciiBase
            fastBoundedSuffixAppendInPlace(&s, chunk: asciiChunk, maxChars: 16_000)
            return s.utf8.count
        }
        measureMs("fastBoundedSuffixAppendInPlace (16KB x 500 stream)", iters: 20) {
            var s = asciiBase
            for _ in 0..<500 {
                fastBoundedSuffixAppendInPlace(&s, chunk: asciiChunk, maxChars: 16_000)
            }
            return s.utf8.count
        }

        let steps200: [LiveTurnStep] = (1...200).map { LiveTurnStep(seq: $0, kind: "tool", tool: "Read") }
        let nextStep = [LiveTurnStep(seq: 201, kind: "tool", tool: "Bash")]
        measureMs("mergeLiveTurnSteps (200->201 trimmed to 200)", iters: 5000) {
            mergeLiveTurnSteps(existing: steps200, incoming: nextStep, maxSteps: 200).count
        }
        measureMs("mergeLiveTurnSteps (500 sequential appends, max=200)", iters: 200) {
            var steps: [LiveTurnStep] = []
            for seq in 1...500 {
                steps = mergeLiveTurnSteps(existing: steps, incoming: [LiveTurnStep(seq: seq, kind: "tool", tool: "Read")], maxSteps: 200)
            }
            return steps.count
        }

        let segs40: [LiveTurnSegment] = (1...40).map { LiveTurnSegment(seq: $0, kind: "prose", text: "Segment \($0)") }
        let nextSeg = [LiveTurnSegment(seq: 41, kind: "prose", text: "Segment 41")]
        measureMs("mergeLiveTurnSegments (40->41 trimmed to 40)", iters: 5000) {
            mergeLiveTurnSegments(existing: segs40, incoming: nextSeg, maxSegments: 40).count
        }

        func makeMessages(turns: Int) -> [ChatMessage] {
            var msgs: [ChatMessage] = []
            msgs.reserveCapacity(turns * 3)
            for t in 1...turns {
                msgs.append(ChatMessage(id: "u\(t)", botId: "b", sessionId: "s1", turn: t, role: "user", text: "q\(t)"))
                msgs.append(ChatMessage(id: "a\(t)", botId: "b", sessionId: "s1", turn: t, role: "assistant", text: "ans\(t)"))
                msgs.append(ChatMessage(id: "r\(t)", botId: "b", sessionId: "s1", turn: t, role: "agent_reply", text: "rep\(t)"))
            }
            return msgs
        }
        let msgs210 = makeMessages(turns: 70)
        let msgs1002 = makeMessages(turns: 334)
        measureMs("orderMessagesForDisplay (210 msgs, 70 agent_reply)", iters: 2000) {
            orderMessagesForDisplay(msgs210).count
        }
        measureMs("orderMessagesForDisplay (1002 msgs, 334 agent_reply)", iters: 300) {
            orderMessagesForDisplay(msgs1002).count
        }

        var sseStream = ""
        for i in 0..<500 {
            sseStream += "id: \(i)\nevent: message_delta\ndata: {\"botId\":\"b1\",\"text\":\"hello chunk \(i)\"}\n\n"
        }
        let sseBytes = Array(sseStream.utf8)
        measureMs("SSEFrameParser.feed (500 frames, 256B chunks)", iters: 200) {
            var parser = SSEFrameParser()
            var count = 0
            var offset = 0
            while offset < sseBytes.count {
                let end = min(offset + 256, sseBytes.count)
                let slice = Data(sseBytes[offset..<end])
                parser.feed(slice) { _, _, _, _ in count += 1 }
                offset = end
            }
            return count
        }
    }
}
