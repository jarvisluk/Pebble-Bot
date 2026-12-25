import AppKit
import Foundation
import Observation
import SwiftUI

struct MeshInviteUsedEvent: Codable, Equatable, Sendable { var inviteId: String }
struct LANJoinRequestView: Identifiable, Codable, Equatable { var id: String }
struct IntranetDevicePickPrompt {
    struct Candidate: Identifiable { var id: String; var target: String; var port: Int; var deviceName: String; var title: String? }
    var botId: String; var port: Int; var path: String; var candidates: [Candidate]
}
@Observable
final class HubStore {
    var bots: [BotStatus] = []
    var pendingIntranetPick: IntranetDevicePickPrompt? = nil
    func bot(for id: String) -> BotStatus? { bots.first { $0.id == id } }
    func t(_ key: String, _ vars: [String: Any] = [:]) -> String { L.t(key, vars) }
    func showToast(_ msg: String) {}
    func routeLoopbackLink(_ loopback: ParsedLoopbackLink, botId: String, taskId: String?, messageRole: String?, originHost: String?, router: Router) {}
}
@Observable
final class Router {
    var selected: String? = nil
    func openStage(botId: String, tab: StageTab, replaceNew: Bool) {}
}
enum StageStateOps {
    static func fileTab(path: String) -> StageTab { StageTab(id: path, kind: .file, rawKind: "file", title: path) }
    static func filesTab(title: String, path: String) -> StageTab { StageTab(id: path, kind: .files, rawKind: "files", title: title) }
    static func browserTab(target: String, port: Int, deviceName: String, title: String?, path: String, botId: String, defaultTitle: String) -> StageTab { StageTab(id: "\(target):\(port)", kind: .browser, rawKind: "browser", title: title ?? defaultTitle) }
    static func basename(of path: String) -> String { (path as NSString).lastPathComponent }
}
typealias PlatformImage = NSImage
func platformColorToHex(_ c: Color) -> String? { nil }
let platformIsTouch = false
let platformMinHitTarget: CGFloat = 28
func copyToClipboard(_ text: String) {}
let enStrings: [String: String] = [:]
let zhStrings: [String: String] = [:]
enum AppFont {
    enum Role { case caption, secondary, body, cardTitle, title, hero }
    static let body: CGFloat = 14
    static func font(_ role: Role, weight: Font.Weight = .regular, design: Font.Design = .default) -> Font { .system(size: 14, weight: weight, design: design) }
    static func platformFont(_ role: Role, weight: NSFont.Weight = .regular, for _: DynamicTypeSize? = nil) -> NSFont { NSFont.systemFont(ofSize: 14, weight: weight) }
    static func platformMonospacedFont(_ role: Role, weight: NSFont.Weight = .regular, for _: DynamicTypeSize? = nil) -> NSFont { NSFont.monospacedSystemFont(ofSize: 13, weight: weight) }
    static func scaledPointSize(_ role: Role, for dynamicTypeSize: DynamicTypeSize) -> CGFloat { 14 }
}
// Minimal view stubs replacing MarkdownBlocks.swift (which uses SwiftUI @State macros unavailable to standalone swiftc)
struct DetailsBlockView<Content: View>: View {
    var summary: String; var initiallyOpen: Bool; @ViewBuilder var content: () -> Content
    var body: some View { VStack(alignment: .leading) { Text(summary); content() } }
}
struct TableBlockView<Cell: View>: View {
    var headers: [String]; var aligns: [MarkdownText.TableAlign]; var rows: [[String]]; var inlineBuilder: (String, Bool, Bool) -> Cell
    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 8) {
                ForEach(Array(headers.enumerated()), id: \.offset) { _, h in
                    inlineBuilder(h, true, true)
                }
            }
            ForEach(Array(rows.enumerated()), id: \.offset) { _, row in
                HStack(spacing: 8) {
                    ForEach(Array(row.enumerated()), id: \.offset) { _, cell in
                        inlineBuilder(cell, false, true)
                    }
                }
            }
        }
        .padding(8)
        .fixedSize(horizontal: false, vertical: true)
    }
}
struct MarkdownImageView: View {
    var alt: String; var urlString: String
    var body: some View { Text(alt) }
}
struct CodeCard: View, Equatable {
    var lang: String; var code: String
    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(lang.isEmpty ? "code" : lang)
            Text(code)
                .font(.system(size: 13, design: .monospaced))
        }
        .padding(10)
        .fixedSize(horizontal: false, vertical: true)
    }
}

@main
enum ChatRoundtripStressBenchTests {
    private static var passed = 0
    private static var failed = 0

    private static func expect(_ cond: Bool, _ label: String, file: StaticString = #file, line: UInt = #line) {
        if cond {
            passed += 1
        } else {
            failed += 1
            fputs("FAIL [\(label)] (\(file):\(line))\n", stderr)
        }
    }

    private static func expectEqual<T: Equatable>(
        _ actual: T,
        _ expected: T,
        _ label: String,
        file: StaticString = #file,
        line: UInt = #line
    ) {
        if actual == expected {
            passed += 1
        } else {
            failed += 1
            fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected)\n  actual:   \(actual)\n", stderr)
        }
    }

    private static func msSince(_ start: CFAbsoluteTime) -> Double {
        (CFAbsoluteTimeGetCurrent() - start) * 1000.0
    }

    static func main() {
        let a = runBenchA_ChunkBatchIngestion()
        let b = runBenchB_DripPacerAndIncrementalMarkdown()
        let c = MainActor.assumeIsolated {
            let res = runBenchC_Timeline500AndOffscreenLayout()
            runStreamingLayoutWidthRegression()
            runCollapsedBubbleHeightClampRegression()
            return res
        }
        print(
            String(
                format: "BENCH A_chunk_ingest=%.2fms (%.1f us/ev, %.0f ev/s) B_drip_md=%.2fms (parse=%.2fms inline=%.2fms timeline=%.2fms chips=%.2fms) C_500msg=%.2fms (order=%.2fms insert=%.2fms layout=%.2fms)",
                a.totalMs, a.usPerEvent, a.eventsPerSec,
                b.totalMs, b.parseMs, b.inlineMs, b.timelineMs, b.chipsMs,
                c.totalMs, c.orderMs, c.insertMs, c.layoutMs
            )
        )
        if failed > 0 {
            fputs("ChatRoundtripStressBenchTests: \(passed) passed, \(failed) failed\n", stderr)
            exit(1)
        }
        print("ChatRoundtripStressBenchTests: \(passed) passed, 0 failed")
    }

    // MARK: - Benchmark A: High-Frequency Chunk Batch Ingestion
    private struct BenchAResult {
        let totalMs: Double
        let usPerEvent: Double
        let eventsPerSec: Double
    }

    private static func runBenchA_ChunkBatchIngestion() -> BenchAResult {
        let totalTurns = 25
        let chunksPerTurn = 48 // 25 * 48 = 1,200 turn_chunk events
        let totalChunks = totalTurns * chunksPerTurn
        let totalToolEvents = 90
        let totalEvents = totalChunks + totalToolEvents
        let maxLiveChars = 64 * 1024

        let toolNames = ["read_file", "grep_search", "edit_file", "run_command", "batch_search"]
        let chunkFragments = [
            "Analyzing repository structure ",
            "and verifying streaming invariants. ",
            "CJK mixed text 🚀 ",
            "`func applyTurnChunkBatch()` ",
            "with **bold** status updates.\n"
        ]

        // Pre-build realistic SSE JSON payloads so benchmark measures ingestion hot path + decoder
        var chunkFrames: [Data] = []
        chunkFrames.reserveCapacity(totalChunks)
        var seqCounter: UInt64 = 1
        for turn in 1...totalTurns {
            let turnId = "turn-\(turn)"
            for i in 0..<chunksPerTurn {
                let frag = chunkFragments[(turn + i) % chunkFragments.count]
                let segSeq = (i < 16) ? 1 : ((i < 32) ? 2 : 3)
                let kind = (segSeq == 1) ? "thought" : "prose"
                let json = #"{"seq":\#(seqCounter),"payload":{"botId":"stress-bot","turnId":"\#(turnId)","sessionId":"sess-1","turn":\#(turn),"startedAt":1797847200000,"chunk":"\#(frag.replacingOccurrences(of: "\n", with: "\\n"))","segmentSeq":\#(segSeq),"interimKind":"\#(kind)","interimOrder":\#(segSeq)}}"#
                chunkFrames.append(Data(json.utf8))
                seqCounter += 1
            }
        }

        let decoder = JSONDecoder()
        let start = CFAbsoluteTimeGetCurrent()

        var live: LiveTurn? = nil
        var committedCount = 0
        var rejectedStaleCount = 0
        var toolCursor = 0
        var toolEventsEmitted = 0

        for turn in 1...totalTurns {
            let turnId = "turn-\(turn)"
            let baseOffset = (turn - 1) * chunksPerTurn

            live = LiveTurn(
                turnId: turnId,
                sessionId: "sess-1",
                turn: turn,
                startedAt: 1_797_847_200_000 + Int64(turn * 1000)
            )

            // Coalesce consecutive same-segment chunks just like HubStore+Events pendingTurnChunks
            var pendingChunk = ""
            var pendingSegSeq = 0
            var pendingKind = ""

            func flushPending() {
                guard !pendingChunk.isEmpty || pendingSegSeq > 0 else { return }
                guard var cur = live else { return }
                if !pendingChunk.isEmpty {
                    cur.text = fastBoundedAppend(cur.text ?? "", chunk: pendingChunk, maxChars: maxLiveChars)
                }
                let curSeq = cur.segmentSeq ?? 0
                if pendingSegSeq > curSeq {
                    cur.segmentSeq = pendingSegSeq
                    cur.interimKind = pendingKind
                    cur.interimText = fastTrimWhitespace(pendingChunk)
                    cur.interimOrder = Int64(pendingSegSeq)
                } else {
                    cur.interimText = fastBoundedAppend(cur.interimText ?? "", chunk: pendingChunk, maxChars: maxLiveChars)
                }
                live = cur
                pendingChunk = ""
                pendingSegSeq = 0
                pendingKind = ""
            }

            for i in 0..<chunksPerTurn {
                let raw = chunkFrames[baseOffset + i]
                guard let decoded = SSEEventDecoder.decode(event: "turn_chunk", rawData: raw, decoder: decoder),
                      case let .turnChunk(payload, _) = decoded.event else {
                    expect(false, "BenchA: failed to decode chunk \(turn):\(i)")
                    continue
                }
                if let cur = live, isStaleLiveTurnEvent(
                    current: cur,
                    incomingTurnId: payload.turnId ?? "",
                    incomingSessionId: payload.sessionId,
                    incomingTurn: payload.turn
                ) {
                    rejectedStaleCount += 1
                    continue
                }
                let inSeq = payload.segmentSeq ?? 0
                if pendingSegSeq > 0 && inSeq > pendingSegSeq {
                    flushPending()
                }
                pendingChunk += (payload.chunk ?? "")
                pendingSegSeq = max(pendingSegSeq, inSeq)
                pendingKind = payload.interimKind ?? pendingKind

                // Interleave up to 90 tool events across turns
                if toolEventsEmitted < totalToolEvents && (i == 12 || i == 24 || i == 36 || (turn <= 15 && i == 40)) {
                    flushPending()
                    toolCursor += 1
                    toolEventsEmitted += 1
                    let tool = toolNames[toolCursor % toolNames.count]
                    let step = LiveTurnStep(seq: toolCursor, kind: "tool", tool: tool, createdAt: 1_797_847_200_000 + Int64(toolCursor * 10), order: Int64(toolCursor))
                    if var cur = live {
                        let merged = mergeLiveTurnSteps(existing: cur.steps ?? [], incoming: [step])
                        cur.steps = merged
                        cur.toolCount = max(cur.toolCount ?? 0, merged.count)
                        cur.lastTool = tool
                        live = cur
                    }
                }
            }
            flushPending()

            // Verify stale turn N-1 event is rejected once turn N is active
            if turn > 1, let cur = live {
                if isStaleLiveTurnEvent(current: cur, incomingTurnId: "turn-\(turn - 1)", incomingSessionId: "sess-1", incomingTurn: turn - 1) {
                    rejectedStaleCount += 1
                }
            }

            // Commit handoff
            committedCount += 1
            live = nil
        }

        let elapsedMs = msSince(start)
        let usPerEvent = (elapsedMs * 1000.0) / Double(totalEvents)
        let eventsPerSec = Double(totalEvents) / max(0.0001, elapsedMs / 1000.0)

        expectEqual(committedCount, totalTurns, "BenchA: committed all 25 turns")
        expectEqual(toolEventsEmitted, totalToolEvents, "BenchA: emitted all 90 tool events")
        expectEqual(rejectedStaleCount, totalTurns - 1, "BenchA: rejected 24 stale turn N-1 events")
        expect(elapsedMs < 5000.0, "BenchA: chunk batch ingestion finished within budget (\(String(format: "%.2f", elapsedMs))ms)")

        return BenchAResult(totalMs: elapsedMs, usPerEvent: usPerEvent, eventsPerSec: eventsPerSec)
    }

    // MARK: - Benchmark B: 120Hz StreamDripPacer + Incremental Markdown Streaming
    private struct BenchBResult {
        let totalMs: Double
        let parseMs: Double
        let inlineMs: Double
        let timelineMs: Double
        let chipsMs: Double
    }

    private static func buildMixed8KBMarkdown() -> String {
        let codeBlock = """
        ```swift
        struct StreamSample {
            let id: Int
            let text: String = "hello world 🚀👩‍💻"
        }
        ```

        """
        let proseOnly = """
        ### Incremental Section

        Continuous **markdown** prose with *emphasis*, `fastTrimWhitespace`, inline math $\\sum_{i=1}^{n} x_i$, and emoji 🎉👩‍💻🇺🇸.
        Check https://example.com/pebble/perf for detailed benchmarks.

        | Col A | Col B | Col C |
        | :--- | :---: | ---: |
        | Alpha | 42 | 128 |
        | Beta | 99 | 256 |

        - Item one with `code`
        - Item two with **bold**
        - Item three with emoji 🎉

        """
        // Exact 3 fenced code blocks + ~8KB mixed Markdown payload
        return codeBlock + proseOnly + codeBlock + proseOnly + codeBlock
            + String(repeating: proseOnly, count: 14)
    }

    private static func runBenchB_DripPacerAndIncrementalMarkdown() -> BenchBResult {
        let doc = buildMixed8KBMarkdown()
        expect(doc.utf8.count >= 6000, "BenchB: mixed markdown doc is ~8KB (\(doc.utf8.count) bytes)")

        let steps = (1...60).map { i in
            LiveTurnStep(
                seq: i,
                kind: "tool",
                tool: ["read_file", "grep_search", "edit_file", "run_command"][i % 4],
                createdAt: 1_797_847_200_000 + Int64(i * 10),
                order: Int64(i)
            )
        }
        let archivedSegments = [
            LiveTurnSegment(seq: 1, kind: "thought", text: "Planning 120Hz markdown optimization...", createdAt: 1_797_847_200_050, order: 1),
            LiveTurnSegment(seq: 2, kind: "prose", text: "Initial summary completed.", createdAt: 1_797_847_200_200, order: 2)
        ]

        let pal = Palette.light
        let ticks = 300
        let totalStart = CFAbsoluteTimeGetCurrent()
        var parseMs = 0.0
        var inlineMs = 0.0
        var timelineMs = 0.0
        var chipsMs = 0.0

        var cursor = StreamDripPacer.CursorState(target: "")
        var carry = 0.0
        var lastDisplayed = ""
        var parsedBlockCount = 0

        for tick in 0..<ticks {
            let targetFraction = min(1.0, Double(tick + 1) / 150.0)
            let targetBytes = Int(Double(doc.utf8.count) * targetFraction)
            let targetEnd = doc.utf8.index(doc.utf8.startIndex, offsetBy: min(targetBytes, doc.utf8.count))
            let alignedTarget = String(doc[..<(doc.rangeOfComposedCharacterSequence(at: targetEnd == doc.endIndex ? doc.index(before: doc.endIndex) : targetEnd).lowerBound)])
            let effectiveTarget = tick >= 149 ? doc : alignedTarget

            let res = StreamDripPacer.advanceCursor(
                state: &cursor,
                target: effectiveTarget,
                dtMs: 8.33,
                carry: carry,
                isActive: tick < ticks - 1,
                reduceMotion: false,
                baseCharsPerSec: 1200
            )
            carry = res.nextCarry
            let displayed = res.displayed
            expect(displayed.count >= lastDisplayed.count, "BenchB: tick \(tick) monotonic reveal")
            lastDisplayed = displayed

            let live = LiveTurn(
                turnId: "bench-b",
                sessionId: "sess-b",
                turn: 1,
                startedAt: 1_797_847_200_000,
                steps: steps,
                toolCount: steps.count,
                lastTool: steps.last?.tool,
                segmentSeq: 3,
                interimKind: "prose",
                interimText: displayed,
                interimOrder: 65,
                segments: archivedSegments
            )

            let t0 = CFAbsoluteTimeGetCurrent()
            let sortedSteps = live.sortedSteps
            let chips = aggregateToolChips(steps: sortedSteps, fallbackTools: live.tools)
            chipsMs += msSince(t0)
            expect(!chips.isEmpty, "BenchB: tick \(tick) aggregated tool chips non-empty")

            let t1 = CFAbsoluteTimeGetCurrent()
            let timeline = buildLiveTimeline(for: live, preSortedSteps: sortedSteps)
            timelineMs += msSince(t1)
            expect(!timeline.isEmpty, "BenchB: tick \(tick) timeline non-empty")

            let t2 = CFAbsoluteTimeGetCurrent()
            let blocks = MarkdownText.parse(displayed, useCache: false)
            parseMs += msSince(t2)
            parsedBlockCount = blocks.count

            let t3 = CFAbsoluteTimeGetCurrent()
            if let lastBlock = blocks.last {
                switch lastBlock {
                case let .para(s), let .heading(_, s), let .quote(_, s), let .footnote(_, s):
                    _ = MarkdownText.buildInlineAttributed(s, palette: pal, baseColor: pal.text, colorTag: 1, useCache: false)
                default:
                    break
                }
            }
            inlineMs += msSince(t3)
        }

        let totalMs = msSince(totalStart)
        expectEqual(lastDisplayed, doc, "BenchB: 120Hz drip revealed full 8KB doc")
        expect(parsedBlockCount >= 5, "BenchB: parsed multiple markdown blocks (\(parsedBlockCount))")
        expect(totalMs < 15000.0, "BenchB: 300 120Hz ticks completed within budget (\(String(format: "%.2f", totalMs))ms)")

        return BenchBResult(totalMs: totalMs, parseMs: parseMs, inlineMs: inlineMs, timelineMs: timelineMs, chipsMs: chipsMs)
    }

    // MARK: - Benchmark C: 500-Message Timeline & Offscreen NSHostingView Layout Stress
    private struct BenchCResult {
        let totalMs: Double
        let orderMs: Double
        let insertMs: Double
        let layoutMs: Double
    }

    private struct StressBubbleProbe: View {
        var title: String
        var bodyText: String
        var isUser: Bool
        var body: some View {
            VStack(alignment: isUser ? .trailing : .leading, spacing: 6) {
                Text(title)
                    .font(.caption)
                    .foregroundStyle(.secondary)
                Text(bodyText)
                    .font(.body)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: 300, alignment: isUser ? .trailing : .leading)
            }
            .padding(.horizontal, 14)
            .padding(.vertical, 10)
            .frame(width: 340, alignment: isUser ? .trailing : .leading)
        }
    }

    @MainActor
    private static func runBenchC_Timeline500AndOffscreenLayout() -> BenchCResult {
        let count = 500
        var messages: [ChatMessage] = []
        messages.reserveCapacity(count)

        let roles = ["user", "agent_reply", "assistant", "bot_out", "bot_in"]
        for i in 0..<count {
            let turn = (i / 3) + 1
            let role = roles[i % roles.count]
            let tsSec = i % 60
            let tsMin = (i / 60) % 60
            let ts = String(format: "2026-12-21T10:%02d:%02d.000Z", tsMin, tsSec)
            let body: String
            if role == "assistant" {
                body = "Turn \(turn) reply with **markdown**, `code_\(i)`, and emoji 🚀. Everything completed cleanly."
            } else if role == "agent_reply" {
                body = "Intermediate tool summary for turn \(turn)."
            } else if role == "user" {
                body = "User prompt #\(turn): inspect latency and optimize streaming."
            } else {
                body = "Collab handoff message #\(i) for turn \(turn)."
            }
            messages.append(
                ChatMessage(
                    id: "m-\(i)",
                    botId: "stress-bot",
                    sessionId: "sess-500",
                    turn: turn,
                    role: role,
                    text: body,
                    createdAt: ts,
                    tools: role == "agent_reply" ? ["read_file", "edit_file"] : nil
                )
            )
        }

        let totalStart = CFAbsoluteTimeGetCurrent()

        let t0 = CFAbsoluteTimeGetCurrent()
        let ordered = orderMessagesForDisplay(messages)
        var visibleAgentReplies = 0
        for idx in ordered.indices {
            if shouldDisplayAgentReply(at: idx, in: ordered) {
                visibleAgentReplies += 1
            }
        }
        let orderMs = msSince(t0)

        let t1 = CFAbsoluteTimeGetCurrent()
        var lastInsert = 0
        for turn in 1...25 {
            let live = LiveTurn(
                turnId: "lt-\(turn)",
                sessionId: "sess-500",
                turn: (count / 3) + turn,
                startedAt: 1_797_847_900_000 + Int64(turn * 100),
                segmentSeq: 1,
                interimKind: "prose",
                interimText: "Streaming turn \(turn)...",
                interimOrder: 1
            )
            lastInsert = findLiveTurnInsertIndex(
                count: ordered.count,
                messageAt: { ordered[$0] },
                live: live,
                isBusy: true,
                queuedCount: 0,
                isCompacting: false
            )
        }
        let insertMs = msSince(t1)

        let t2 = CFAbsoluteTimeGetCurrent()
        let host = NSHostingView(rootView: StressBubbleProbe(title: "Turn 0", bodyText: "Init", isUser: false))
        host.frame = NSRect(x: 0, y: 0, width: 340, height: 1000)
        var prevMaxH: CGFloat = 0
        var negativeHeightCount = 0
        for i in stride(from: 0, to: ordered.count, by: 10) {
            let m = ordered[i]
            host.rootView = StressBubbleProbe(
                title: "Turn \(m.turn ?? 0) · \(m.role)",
                bodyText: m.body,
                isUser: m.role == "user"
            )
            host.layoutSubtreeIfNeeded()
            let h = host.fittingSize.height
            if h < 0 { negativeHeightCount += 1 }
            if h > prevMaxH { prevMaxH = h }
        }
        let layoutMs = msSince(t2)
        let totalMs = msSince(totalStart)

        expectEqual(ordered.count, count, "BenchC: ordered preserves all 500 messages")
        expect(visibleAgentReplies >= 0, "BenchC: computed visibleAgentReplies (\(visibleAgentReplies))")
        expectEqual(lastInsert, ordered.count, "BenchC: live turn inserts at tail for newest turn")
        expectEqual(negativeHeightCount, 0, "BenchC: zero negative NSHostingView heights across transitions")
        expect(prevMaxH > 20, "BenchC: measured positive NSHostingView bubble height (\(prevMaxH))")
        expect(totalMs < 10000.0, "BenchC: 500-msg timeline + layout stress within budget (\(String(format: "%.2f", totalMs))ms)")

        return BenchCResult(totalMs: totalMs, orderMs: orderMs, insertMs: insertMs, layoutMs: layoutMs)
    }

    private struct StreamingProseProbe: View {
        var blocks: [MarkdownText.Block]
        var useInlineCache: Bool
        var body: some View {
            HubSelectableMarkdownProse(blocks: blocks, baseColor: nil, useInlineCache: useInlineCache) {
                EmptyView()
            }
            .frame(width: 508, alignment: .leading)
            .environment(\.palette, Palette.dark)
        }
    }

    @Observable
    @MainActor
    final class DynamicDripModel {
        var text: String
        init(_ text: String) { self.text = text }
    }

    private struct DynamicDripChild: View {
        var model: DynamicDripModel
        var body: some View {
            MarkdownText(text: model.text, isStreaming: true)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal, 16)
                .padding(.vertical, 10)
        }
    }

    private struct DynamicDripRowProbe: View {
        var model: DynamicDripModel
        var body: some View {
            ChatBubbleRowLayout(alignment: .leading, maxWidthFraction: 0.80, maxBubbleWidth: 540) {
                DynamicDripChild(model: model)
            }
            .frame(width: 700, alignment: .leading)
            .environment(\.palette, Palette.dark)
        }
    }

    @MainActor
    private static func findSelectableTextView(in view: NSView) -> HubSelectableNSTextView? {
        if let tv = view as? HubSelectableNSTextView { return tv }
        for sub in view.subviews {
            if let hit = findSelectableTextView(in: sub) { return hit }
        }
        return nil
    }

    @MainActor
    private static func runStreamingLayoutWidthRegression() {
        let pal = Palette.dark
        let initialMd = "### "
        let fullMd = """
        ### 1. Capture and encoding pipeline

        - macOS native ScreenCaptureKit + VideoToolbox zero-copy pipeline running smoothly at 108 fps with zero stalls.
        - Windows DXGI Desktop Duplication with D3D11 hardware encoding.
        - Linux PipeWire DMA-BUF zero-copy hardware encoding.
        """
        let emptyBlocks = MarkdownText.parse(initialMd, useCache: false)
        let fullBlocks = MarkdownText.parse(fullMd, useCache: false)
        let emptyAttr = buildMacMarkdownAttributedString(blocks: emptyBlocks, palette: pal, fg: pal.text, fgTag: 1, dynamicTypeSize: .medium, useCache: false)
        let fullAttr = buildMacMarkdownAttributedString(blocks: fullBlocks, palette: pal, fg: pal.text, fgTag: 1, dynamicTypeSize: .medium, useCache: false)
        let tv = HubSelectableNSTextView.makeTextKit1()
        tv.applyAttributedTextIfNeeded(emptyAttr, renderKey: MacSelectableRenderKey(id: "reg-empty", textLength: emptyAttr.length), invalidateIntrinsic: false)
        let s0 = tv.measureForSwiftUI(proposedWidth: 508, cacheMeasure: false)
        tv.frame = NSRect(origin: .zero, size: s0)
        tv.layout()
        tv.applyAttributedTextIfNeeded(fullAttr, renderKey: MacSelectableRenderKey(id: "reg-full", textLength: fullAttr.length), invalidateIntrinsic: false)
        let s1 = tv.measureForSwiftUI(proposedWidth: 508, cacheMeasure: false)
        expect(s1.width >= 500 && s1.height > 60, "StreamingWidth: measureForSwiftUI expands after empty heading (\(s1.width)x\(s1.height))")
        tv.frame = NSRect(origin: .zero, size: s1)
        tv.layout()
        _ = tv.measureForSwiftUI(proposedWidth: 1, cacheMeasure: false)
        if let rep = NSBitmapImageRep(
            bitmapDataPlanes: nil,
            pixelsWide: max(1, Int(ceil(s1.width))),
            pixelsHigh: max(1, Int(ceil(s1.height))),
            bitsPerSample: 8,
            samplesPerPixel: 4,
            hasAlpha: true,
            isPlanar: false,
            colorSpaceName: .deviceRGB,
            bytesPerRow: 0,
            bitsPerPixel: 0
        ), let ctx = NSGraphicsContext(bitmapImageRep: rep) {
            NSGraphicsContext.saveGraphicsState()
            NSGraphicsContext.current = ctx
            tv.draw(NSRect(origin: .zero, size: s1))
            NSGraphicsContext.restoreGraphicsState()
        }
        if let tc = tv.textContainer, let lm = tv.layoutManager {
            expect(tc.containerSize.width >= 500, "StreamingWidth: draw repairs container width after narrow probe (\(tc.containerSize.width))")
            expect(lm.usedRect(for: tc).height <= s1.height + 2, "StreamingWidth: repaired layout height matches measured height (\(lm.usedRect(for: tc).height) vs \(s1.height))")
        }

        let host = NSHostingView(rootView: StreamingProseProbe(blocks: emptyBlocks, useInlineCache: false))
        host.frame = NSRect(x: 0, y: 0, width: 508, height: 1000)
        host.layoutSubtreeIfNeeded()
        _ = host.fittingSize
        host.rootView = StreamingProseProbe(blocks: fullBlocks, useInlineCache: false)
        host.layoutSubtreeIfNeeded()
        let hostedFitting = host.fittingSize
        expect(hostedFitting.height > 40, "StreamingWidth: NSHostingView fittingSize expands for streamed markdown (\(hostedFitting.width)x\(hostedFitting.height))")
        let hostedTV = findSelectableTextView(in: host)
        expect(hostedTV != nil, "StreamingWidth: NSHostingView mounts HubSelectableNSTextView")
        if let hostedTV {
            expect(hostedTV.bounds.width > 300, "StreamingWidth: hosted text view expands past narrow initial width (\(hostedTV.bounds.width))")
            let tcW = hostedTV.textContainer?.containerSize.width ?? 0
            expect(tcW > 300, "StreamingWidth: hosted textContainer width matches expanded bounds (\(tcW))")
            expect(hostedTV.bounds.height > 40, "StreamingWidth: hosted text view height fits streamed markdown (\(hostedTV.bounds.height))")
        }

        // Regression test: ChatBubbleRowLayout must not return stale cached height/width when
        // a nested streaming child grows via internal state without re-evaluating the parent Layout.
        let dripModel = DynamicDripModel("Hi")
        let dripHost = NSHostingView(rootView: DynamicDripRowProbe(model: dripModel))
        dripHost.frame = NSRect(x: 0, y: 0, width: 700, height: 1000)
        dripHost.layoutSubtreeIfNeeded()
        let initialRowH = dripHost.fittingSize.height
        dripModel.text = fullMd + "\n\n" + fullMd
        RunLoop.current.run(until: Date().addingTimeInterval(0.05))
        dripHost.layoutSubtreeIfNeeded()
        let grownRowH = dripHost.fittingSize.height
        expect(grownRowH > initialRowH + 80, "StreamingWidth: ChatBubbleRowLayout grows when nested streaming state updates (\(initialRowH) -> \(grownRowH))")
    }

    @Observable
    @MainActor
    final class FoldToggleModel {
        var isExpanded: Bool
        init(isExpanded: Bool = false) { self.isExpanded = isExpanded }
    }

    private struct CollapsedRichMarkdownBubbleProbe: View {
        var text: String
        var model: FoldToggleModel
        var containerWidth: CGFloat
        var compact: Bool
        var body: some View {
            let maxFrac: CGFloat = compact ? 0.94 : 0.80
            let maxCap: CGFloat? = compact ? nil : 540
            ChatBubbleRowLayout(alignment: .leading, maxWidthFraction: maxFrac, maxBubbleWidth: maxCap) {
                Group {
                    if !model.isExpanded {
                        CollapsedHeightClampLayout(maxHeight: CGFloat(ChatBubbleFold.collapsedMaxHeight)) {
                            MarkdownText(text: text, isStreaming: false)
                        }
                        .clipped()
                        .contentShape(Rectangle())
                    } else {
                        MarkdownText(text: text, isStreaming: false)
                    }
                }
                .padding(.horizontal, compact ? 14 : 16)
                .padding(.vertical, 10)
            }
            .frame(width: containerWidth, alignment: .leading)
            .environment(\.palette, Palette.dark)
        }
    }

    private struct IOSFixedSizeBlocksProbe: View {
        var collapsed: Bool
        var width: CGFloat
        private var blocksBody: some View {
            VStack(alignment: .leading, spacing: 10) {
                ForEach(0..<10, id: \.self) { idx in
                    Text("• List item #\(idx + 1): long wrapped list row verifying vertical fixedSize never defeats hard height clamping.")
                        .fixedSize(horizontal: false, vertical: true)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                VStack(alignment: .leading, spacing: 4) {
                    Text("func clamp(_ h: CGFloat) -> CGFloat {\n    return min(h, 240)\n}\n// line 4\n// line 5\n// line 6\n// line 7\n// line 8")
                        .font(.system(size: 13, design: .monospaced))
                }
                .padding(10)
                .fixedSize(horizontal: false, vertical: true)
                VStack(alignment: .leading, spacing: 4) {
                    ForEach(0..<8, id: \.self) { r in
                        HStack(spacing: 12) {
                            Text("Row \(r + 1)")
                            Text("Metric \(r * 17)")
                            Text("PASS")
                        }
                    }
                }
                .padding(8)
                .fixedSize(horizontal: false, vertical: true)
            }
        }
        var body: some View {
            Group {
                if collapsed {
                    CollapsedHeightClampLayout(maxHeight: CGFloat(ChatBubbleFold.collapsedMaxHeight)) {
                        blocksBody
                    }
                    .clipped()
                    .contentShape(Rectangle())
                } else {
                    blocksBody
                }
            }
            .frame(width: width, alignment: .leading)
        }
    }

    @MainActor
    private static func runCollapsedBubbleHeightClampRegression() {
        let richMarkdown = """
        ## Sub-bot Delivery Summary

        Task completed across all affected modules with full verification:

        - Implemented `CollapsedHeightClampLayout` to decouple child measurement (`height: nil`) from collapsed container height (`min(child.height, 240)`).
        - Verified iOS list items, blockquotes, code cards, and Markdown tables cannot expand the collapsed bubble past 240pt.
        - Verified macOS `HubMacSelectableTextView` text measurement respects the hard 240pt clamp without clipping ellipsis artifacts.
        - Audited `CollabEntryRow` in `CollabSheetView` and migrated it to the shared clamp layout.

        > Note: Collapsing applies to settled assistant messages including `from: "task:..."` sub-bot receipts while preserving live streaming readability.

        ```swift
        struct CollapsedHeightClampLayout: Layout {
            var maxHeight: CGFloat
            func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
                guard let child = subviews.first else { return .zero }
                let w = proposal.width.flatMap { $0.isFinite ? $0 : nil }
                let s = child.sizeThatFits(ProposedViewSize(width: w, height: nil))
                return CGSize(width: w ?? s.width, height: min(s.height, maxHeight))
            }
        }
        ```

        | Platform | Block Mix | Collapsed Limit | Status |
        | --- | --- | --- | --- |
        | iOS | List + Quote + Code + Table | <= 240pt | PASS |
        | iPadOS | List + Quote + Code + Table | <= 240pt | PASS |
        | macOS | Selectable Text + Code + Table | <= 240pt | PASS |
        | Compact 375pt | Narrow Wrapped Markdown | <= 240pt | PASS |
        | Sub-bot Task | `from: "task:sub-fold-1"` | <= 240pt | PASS |

        Final verification marker: FOLD_HEIGHT_CLAMP_TAIL_MARKER
        """

        let taskMsg = ChatMessage(
            id: "fold-task-msg-1",
            botId: "alpha",
            sessionId: "s-fold",
            turn: 3,
            role: "assistant",
            from: "task:sub-fold-1",
            to: nil,
            text: richMarkdown,
            media: nil,
            stage: nil,
            createdAt: "2026-12-25T10:00:00Z",
            tools: nil,
            durationMs: 1200,
            costUsd: nil,
            contextTokens: nil,
            cacheReadTokens: nil,
            cacheWriteTokens: nil,
            cacheHitRate: nil,
            rotation: nil
        )
        expectEqual(
            ChatBubbleFold.shouldCollapse(role: taskMsg.role, text: taskMsg.body, isLive: false),
            true,
            "BubbleFold: long task-sourced assistant markdown qualifies for collapse"
        )

        let maxBodyH = CGFloat(ChatBubbleFold.collapsedMaxHeight)
        let rowPaddingH: CGFloat = 20 // vPad = 10 top + 10 bottom

        // 1. Desktop width (700pt container -> 540pt bubble): collapsed -> expanded -> re-collapsed
        let desktopModel = FoldToggleModel(isExpanded: false)
        let desktopHost = NSHostingView(rootView: CollapsedRichMarkdownBubbleProbe(
            text: taskMsg.body,
            model: desktopModel,
            containerWidth: 700,
            compact: false
        ))
        desktopHost.frame = NSRect(x: 0, y: 0, width: 700, height: 1200)
        desktopHost.layoutSubtreeIfNeeded()
        let collapsedDesktopH = desktopHost.fittingSize.height
        expect(
            collapsedDesktopH <= maxBodyH + rowPaddingH + 0.5 && collapsedDesktopH >= maxBodyH,
            "BubbleFold: desktop collapsed rich markdown bubble height stays within 240pt budget (\(collapsedDesktopH))"
        )

        desktopModel.isExpanded = true
        RunLoop.current.run(until: Date().addingTimeInterval(0.05))
        desktopHost.layoutSubtreeIfNeeded()
        let expandedDesktopH = desktopHost.fittingSize.height
        expect(
            expandedDesktopH > collapsedDesktopH + 200,
            "BubbleFold: desktop expanded rich markdown bubble grows significantly (\(collapsedDesktopH) -> \(expandedDesktopH))"
        )

        desktopModel.isExpanded = false
        RunLoop.current.run(until: Date().addingTimeInterval(0.05))
        desktopHost.layoutSubtreeIfNeeded()
        let recollapsedDesktopH = desktopHost.fittingSize.height
        expect(
            recollapsedDesktopH <= maxBodyH + rowPaddingH + 0.5,
            "BubbleFold: desktop re-collapsed rich markdown bubble returns to 240pt budget (\(recollapsedDesktopH))"
        )

        // 2. Compact narrow width (375pt iPhone viewport)
        let compactModel = FoldToggleModel(isExpanded: false)
        let compactHost = NSHostingView(rootView: CollapsedRichMarkdownBubbleProbe(
            text: taskMsg.body,
            model: compactModel,
            containerWidth: 375,
            compact: true
        ))
        compactHost.frame = NSRect(x: 0, y: 0, width: 375, height: 1200)
        compactHost.layoutSubtreeIfNeeded()
        let collapsedCompactH = compactHost.fittingSize.height
        expect(
            collapsedCompactH <= maxBodyH + rowPaddingH + 0.5 && collapsedCompactH >= maxBodyH,
            "BubbleFold: compact 375pt collapsed rich markdown bubble stays within 240pt budget (\(collapsedCompactH))"
        )

        // 3. Explicit iOS-style fixedSize(horizontal: false, vertical: true) multi-block child stack
        let iosCollapsedHost = NSHostingView(rootView: IOSFixedSizeBlocksProbe(collapsed: true, width: 320))
        iosCollapsedHost.frame = NSRect(x: 0, y: 0, width: 320, height: 1200)
        iosCollapsedHost.layoutSubtreeIfNeeded()
        let iosCollapsedH = iosCollapsedHost.fittingSize.height

        let iosExpandedHost = NSHostingView(rootView: IOSFixedSizeBlocksProbe(collapsed: false, width: 320))
        iosExpandedHost.frame = NSRect(x: 0, y: 0, width: 320, height: 1200)
        iosExpandedHost.layoutSubtreeIfNeeded()
        let iosExpandedH = iosExpandedHost.fittingSize.height

        expect(
            iosCollapsedH <= maxBodyH + 0.5 && iosCollapsedH >= maxBodyH - 1,
            "BubbleFold: fixedSize multi-block stack hard-clamps to <= 240pt (\(iosCollapsedH))"
        )
        expect(
            iosExpandedH > iosCollapsedH + 250,
            "BubbleFold: fixedSize multi-block stack expands well past 240pt (\(iosCollapsedH) -> \(iosExpandedH))"
        )

        // 4. Short content (< 240pt) must NOT be stretched to 240pt
        let shortHost = NSHostingView(rootView: CollapsedHeightClampLayout(maxHeight: maxBodyH) {
            Text("Short line 1\nShort line 2")
                .fixedSize(horizontal: false, vertical: true)
        }.frame(width: 320, alignment: .leading))
        shortHost.frame = NSRect(x: 0, y: 0, width: 320, height: 400)
        shortHost.layoutSubtreeIfNeeded()
        let shortH = shortHost.fittingSize.height
        expect(
            shortH > 10 && shortH < 120,
            "BubbleFold: short content preserves natural height instead of padding to 240pt (\(shortH))"
        )
    }
}
