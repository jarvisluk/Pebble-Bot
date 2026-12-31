import AppKit
import Foundation

typealias PlatformImage = NSImage
let enStrings: [String: String] = [:]
let zhStrings: [String: String] = [:]
struct MeshInviteUsedEvent: Codable, Equatable, Sendable { var inviteId: String }
struct LANJoinRequestView: Identifiable, Codable, Equatable { var id: String }

@main
enum LiveTimelineTests {
    private static var passed = 0
    private static var failed = 0

    private static func expect(_ cond: Bool, _ label: String, file: StaticString = #file, line: UInt = #line) {
        if cond { passed += 1 } else { failed += 1; fputs("FAIL [\(label)] (\(file):\(line))\n", stderr) }
    }

    private static func expectEqual<T: Equatable>(_ actual: T, _ expected: T, _ label: String, file: StaticString = #file, line: UInt = #line) {
        if actual == expected { passed += 1 } else {
            failed += 1
            fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected)\n  actual:   \(actual)\n", stderr)
        }
    }

    static func main() {
        runWireDecodingTests()
        runOrderedTimelineTests()
        runLegacyFallbackTests()
        runDeduplicationAndStableIdTests()
        runCollapsedVisibilityTests()
        runThinkingVisibilityTests()
        runStreamDripPacerTests()
        runNoReplySuppressionTests()
        runOverlayAnchorAndUserQueueFilterTests()
        if failed > 0 {
            fputs("LiveTimelineTests: \(passed) passed, \(failed) failed\n", stderr)
            exit(1)
        }
        print("LiveTimelineTests: \(passed) passed, 0 failed")
    }

    private static func runWireDecodingTests() {
        let dec = JSONDecoder()

        let liveJSON = Data(#"""
        {
          "turnId": "t-100",
          "sessionId": "s-1",
          "turn": 3,
          "startedAt": 1797253793000,
          "segmentSeq": 2,
          "interimKind": "prose",
          "interimText": "Working on it",
          "interimOrder": 5,
          "steps": [
            {"seq": 1, "kind": "tool", "tool": "read_file", "createdAt": 1797253793100, "order": 2},
            {"seq": 2, "kind": "tool", "tool": "grep_search", "createdAt": 1797253793200, "order": 3}
          ],
          "segments": [
            {"seq": 1, "kind": "thought", "text": "Checking layout", "createdAt": 1797253793050, "order": 1}
          ]
        }
        """#.utf8)
        let decoded = try? dec.decode(LiveTurn.self, from: liveJSON)
        expect(decoded != nil, "decodes LiveTurn with order and interimOrder")
        expectEqual(decoded?.interimOrder, 5, "decodes LiveTurn.interimOrder")
        expectEqual(decoded?.steps?.first?.order, 2, "decodes LiveTurnStep.order")
        expectEqual(decoded?.segments?.first?.order, 1, "decodes LiveTurnSegment.order")

        let toolUseJSON = Data(#"""
        {"seq": 10, "payload": {"botId": "b1", "turnId": "t-100", "tool": "read_file", "seq": 4, "order": 7, "interimOrder": 8, "segmentSeq": 3, "interimKind": "prose", "interimText": "Done"}}
        """#.utf8)
        if case let .toolUse(payload) = SSEEventDecoder.decode(event: "tool_use", rawData: toolUseJSON, decoder: dec)?.event {
            expectEqual(payload.order, 7, "decodes SSEToolUsePayload.order")
            expectEqual(payload.interimOrder, 8, "decodes SSEToolUsePayload.interimOrder")
        } else {
            expect(false, "expected toolUse event")
        }

        let chunkJSON = Data(#"""
        {"seq": 11, "payload": {"botId": "b1", "turnId": "t-100", "chunk": "hi", "segmentSeq": 3, "interimKind": "prose", "interimText": "hi", "interimOrder": 9, "textOffset": 42, "interimOffset": 7}}
        """#.utf8)
        if case let .turnChunk(payload, _) = SSEEventDecoder.decode(event: "turn_chunk", rawData: chunkJSON, decoder: dec)?.event {
            expectEqual(payload.interimOrder, 9, "decodes SSETurnChunkPayload.interimOrder")
            expectEqual(payload.textOffset, 42, "decodes SSETurnChunkPayload.textOffset via fastDecodeTurnChunk")
            expectEqual(payload.interimOffset, 7, "decodes SSETurnChunkPayload.interimOffset via fastDecodeTurnChunk")
        } else {
            expect(false, "expected turnChunk event")
        }

        let liveWithOffsetsJSON = Data(#"""
        {"turnId": "t-off", "text": "hello", "textOffset": 5, "interimText": "hello", "interimOffset": 5}
        """#.utf8)
        let liveWithOffsets = try? dec.decode(LiveTurn.self, from: liveWithOffsetsJSON)
        expectEqual(liveWithOffsets?.textOffset, 5, "decodes LiveTurn.textOffset")
        expectEqual(liveWithOffsets?.interimOffset, 5, "decodes LiveTurn.interimOffset")

        let legacyJSON = Data(#"""
        {"turnId": "t-legacy", "steps": [{"seq": 1, "tool": "bash"}], "segments": [{"seq": 1, "kind": "thought", "text": "old"}]}
        """#.utf8)
        let legacy = try? dec.decode(LiveTurn.self, from: legacyJSON)
        expect(legacy != nil, "decodes legacy LiveTurn without order/interimOrder")
        expectEqual(legacy?.interimOrder, nil, "legacy interimOrder is nil")
        expectEqual(legacy?.textOffset, nil, "legacy textOffset is nil")
        expectEqual(legacy?.interimOffset, nil, "legacy interimOffset is nil")
        expectEqual(legacy?.steps?.first?.order, nil, "legacy step order is nil")
        expectEqual(legacy?.segments?.first?.order, nil, "legacy segment order is nil")
    }

    private static func runOrderedTimelineTests() {
        let live = LiveTurn(
            turnId: "t-1",
            startedAt: 1000,
            steps: [
                LiveTurnStep(seq: 1, kind: "tool", tool: "read_file", createdAt: 1010, order: 2),
                LiveTurnStep(seq: 2, kind: "tool", tool: "read_file", createdAt: 1020, order: 3),
                LiveTurnStep(seq: 3, kind: "tool", tool: "grep", createdAt: 1030, order: 4),
                LiveTurnStep(seq: 4, kind: "tool", tool: "edit_file", createdAt: 1050, order: 6)
            ],
            segmentSeq: 3,
            interimKind: "prose",
            interimText: "Final answer streaming...",
            interimOrder: 7,
            segments: [
                LiveTurnSegment(seq: 1, kind: "thought", text: "First I should inspect files", createdAt: 1005, order: 1),
                LiveTurnSegment(seq: 2, kind: "prose", text: "Found the issue, patching now.", createdAt: 1040, order: 5)
            ]
        )

        let items = buildLiveTimeline(for: live)
        expectEqual(items.count, 5, "interleaves thought, tool burst 1, prose, tool burst 2, active prose")

        if case let .thought(id, seq, text, isStreaming, _) = items[0] {
            expectEqual(id, "seg-1-thought", "thought item stable id")
            expectEqual(seq, 1, "thought seq")
            expectEqual(text, "First I should inspect files", "thought text")
            expectEqual(isStreaming, false, "archived thought is not streaming")
        } else { expect(false, "item 0 should be thought") }

        if case let .toolBurst(id, chips, count, latest, isActive) = items[1] {
            expectEqual(id, "tools-1", "first tool burst anchored to seq 1")
            expectEqual(chips, ["read_file \u{00d7}2", "grep"], "consecutive tools collapse into chips")
            expectEqual(count, 3, "first tool burst step count")
            expectEqual(latest, "grep", "first tool burst latest tool")
            expectEqual(isActive, false, "non-tail tool burst is not active")
        } else { expect(false, "item 1 should be toolBurst") }

        if case let .prose(id, seq, text, isStreaming, _) = items[2] {
            expectEqual(id, "seg-2-prose", "archived prose stable id")
            expectEqual(seq, 2, "archived prose seq")
            expectEqual(text, "Found the issue, patching now.", "archived prose text")
            expectEqual(isStreaming, false, "archived prose is not streaming")
        } else { expect(false, "item 2 should be prose") }

        if case let .toolBurst(id, chips, count, latest, isActive) = items[3] {
            expectEqual(id, "tools-4", "second tool burst anchored to seq 4")
            expectEqual(chips, ["edit_file"], "second tool burst chips")
            expectEqual(count, 1, "second tool burst count")
            expectEqual(latest, "edit_file", "second tool burst latest")
            expectEqual(isActive, false, "tool burst before streaming prose is not active")
        } else { expect(false, "item 3 should be toolBurst") }

        if case let .prose(id, seq, text, isStreaming, _) = items[4] {
            expectEqual(id, "seg-3-prose", "active prose stable id")
            expectEqual(seq, 3, "active prose seq")
            expectEqual(text, "Final answer streaming...", "active prose text")
            expectEqual(isStreaming, true, "active prose is streaming")
        } else { expect(false, "item 4 should be streaming prose") }
    }

    private static func runLegacyFallbackTests() {
        let legacy = LiveTurn(
            turnId: "t-legacy",
            startedAt: 2000,
            steps: [
                LiveTurnStep(seq: 1, kind: "tool", tool: "bash", createdAt: 2020, order: nil)
            ],
            segmentSeq: 2,
            interimKind: "prose",
            interimText: "Streaming on legacy server",
            interimOrder: nil,
            segments: [
                LiveTurnSegment(seq: 1, kind: "thought", text: "Legacy thought", createdAt: 2010, order: nil)
            ]
        )
        let items = buildLiveTimeline(for: legacy)
        expectEqual(items.count, 3, "legacy fallback produces thought, tool burst, streaming prose")
        if case .thought = items[0] { expect(true, "legacy item 0 sorted by createdAt is thought") } else { expect(false, "expected thought at 0") }
        if case .toolBurst = items[1] { expect(true, "legacy item 1 sorted by createdAt is toolBurst") } else { expect(false, "expected toolBurst at 1") }
        if case let .prose(_, _, _, isStreaming, _) = items[2] {
            expectEqual(isStreaming, true, "legacy interim without interimOrder placed at tail")
        } else { expect(false, "expected streaming prose at tail") }

        let fallbackToolsOnly = LiveTurn(
            turnId: "t-fallback-tools",
            tools: ["read_file \u{00d7}2"],
            lastTool: "read_file",
            text: "Plain legacy text"
        )
        let fbItems = buildLiveTimeline(for: fallbackToolsOnly)
        expectEqual(fbItems.count, 2, "fallback tools + live.text produces burst then prose")
        if case let .toolBurst(_, chips, _, _, isActive) = fbItems[0] {
            expectEqual(chips, ["read_file \u{00d7}2"], "fallback tools preserved")
            expectEqual(isActive, false, "fallback tool burst before text is not active")
        } else { expect(false, "expected fallback toolBurst") }
        if case let .prose(_, _, text, isStreaming, _) = fbItems[1] {
            expectEqual(text, "Plain legacy text", "falls back to live.text when interimText empty")
            expectEqual(isStreaming, true, "fallback live.text is streaming")
        } else { expect(false, "expected fallback prose") }
    }

    private static func runDeduplicationAndStableIdTests() {
        let streaming = LiveTurn(
            turnId: "t-dup",
            segmentSeq: 2,
            interimKind: "prose",
            interimText: "Hello world",
            interimOrder: 2,
            segments: [
                LiveTurnSegment(seq: 1, kind: "thought", text: "Thinking", order: 1)
            ]
        )
        let archived = LiveTurn(
            turnId: "t-dup",
            steps: [LiveTurnStep(seq: 1, kind: "tool", tool: "bash", order: 3)],
            segmentSeq: 2,
            interimKind: "prose",
            interimText: "Hello world",
            interimOrder: 2,
            segments: [
                LiveTurnSegment(seq: 1, kind: "thought", text: "Thinking", order: 1),
                LiveTurnSegment(seq: 2, kind: "prose", text: "Hello world", order: 2)
            ]
        )
        let before = buildLiveTimeline(for: streaming)
        let after = buildLiveTimeline(for: archived)
        expectEqual(before.count, 2, "streaming state has 2 items")
        expectEqual(after.count, 3, "archived state deduplicates seq 2 and appends active tool burst")
        expectEqual(before[1].id, after[1].id, "segment id stays identical when transitioning from streaming to archived")
        if case let .toolBurst(_, _, _, _, isActive) = after[2] {
            expectEqual(isActive, true, "tail tool burst with no active text after it is active")
        } else { expect(false, "expected active tail toolBurst") }
    }

    private static func runCollapsedVisibilityTests() {
        let items: [LiveTimelineItem] = [
            .thought(id: "t1", seq: 1, text: "First thought", isStreaming: false, createdAt: 1000),
            .toolBurst(id: "b1", chips: ["read_file"], stepCount: 1, latestTool: "read_file", isActive: false),
            .thought(id: "t2", seq: 2, text: "Second thought", isStreaming: false, createdAt: 1010),
            .prose(id: "p1", seq: 3, text: "Mid-turn update", isStreaming: false, createdAt: 1020),
            .toolBurst(id: "b2", chips: ["bash", "grep"], stepCount: 2, latestTool: "grep", isActive: true)
        ]

        let collapsed = visibleLiveTimelineItems(from: items, expanded: false)
        expectEqual(collapsed.map(\.id), ["p1", "b2"], "collapsed mode keeps prose items and only the single tail process item")

        let expanded = visibleLiveTimelineItems(from: items, expanded: true)
        expectEqual(expanded.map(\.id), items.map(\.id), "expanded mode returns full linear timeline")

        let trailingProse: [LiveTimelineItem] = [
            .thought(id: "t1", seq: 1, text: "Reasoning", isStreaming: false, createdAt: 1000),
            .toolBurst(id: "b1", chips: ["bash"], stepCount: 1, latestTool: "bash", isActive: false),
            .prose(id: "p1", seq: 2, text: "Streaming reply", isStreaming: true, createdAt: 1010)
        ]
        expectEqual(visibleLiveTimelineItems(from: trailingProse, expanded: false).map(\.id), ["p1"], "collapsed mode with trailing prose folds all earlier process steps")

        let processOnly: [LiveTimelineItem] = [
            .thought(id: "t1", seq: 1, text: "Thought 1", isStreaming: false, createdAt: 1000),
            .toolBurst(id: "b1", chips: ["read_file"], stepCount: 1, latestTool: "read_file", isActive: false),
            .thought(id: "t2", seq: 2, text: "Thought 2", isStreaming: true, createdAt: 1010)
        ]
        expectEqual(visibleLiveTimelineItems(from: processOnly, expanded: false).map(\.id), ["t2"], "collapsed mode with only process items keeps only latest tail item")

        let thoughtAndTool: [LiveTimelineItem] = [
            .thought(id: "t1", seq: 1, text: "Old thought", isStreaming: false, createdAt: 1000),
            .toolBurst(id: "b1", chips: ["read_file"], stepCount: 1, latestTool: "read_file", isActive: false),
            .thought(id: "t2", seq: 2, text: "Checking magpie config", isStreaming: false, createdAt: 1010),
            .toolBurst(id: "b2", chips: ["grep -rn magpie /tmp/a | head -n 35"], stepCount: 1, latestTool: "grep", isActive: true)
        ]
        expectEqual(visibleLiveTimelineItems(from: thoughtAndTool, expanded: false).map(\.id), ["t2", "b2"], "collapsed mode pairs trailing tool burst with latest thought")
    }

    private static func runThinkingVisibilityTests() {
        let mixed: [LiveTimelineItem] = [
            .thought(id: "t1", seq: 1, text: "Initial plan", isStreaming: false, createdAt: 1000),
            .toolBurst(id: "b1", chips: ["read_file"], stepCount: 1, latestTool: "read_file", isActive: false),
            .thought(id: "t2", seq: 2, text: "Refining approach", isStreaming: false, createdAt: 1010),
            .prose(id: "p1", seq: 3, text: "Patching now.", isStreaming: false, createdAt: 1020),
            .toolBurst(id: "b2", chips: ["edit_file"], stepCount: 1, latestTool: "edit_file", isActive: true)
        ]
        expectEqual(filterLiveTimelineItems(mixed, showThinking: true).map(\.id), ["t1", "b1", "t2", "p1", "b2"], "showThinking=true keeps all timeline items")
        expectEqual(filterLiveTimelineItems(mixed, showThinking: false).map(\.id), ["b1", "p1", "b2"], "showThinking=false strips all thought items while keeping prose and tools")
        expectEqual(visibleLiveTimelineItems(from: mixed, expanded: true, showThinking: false).map(\.id), ["b1", "p1", "b2"], "expanded view with showThinking=false hides thoughts but keeps prose and tools")
        expectEqual(visibleLiveTimelineItems(from: mixed, expanded: false, showThinking: false).map(\.id), ["p1", "b2"], "collapsed view with showThinking=false keeps prose and active tool burst")

        let thoughtAndTool: [LiveTimelineItem] = [
            .thought(id: "t1", seq: 1, text: "Analyzing", isStreaming: false, createdAt: 1000),
            .toolBurst(id: "b1", chips: ["grep"], stepCount: 1, latestTool: "grep", isActive: true)
        ]
        expectEqual(visibleLiveTimelineItems(from: thoughtAndTool, expanded: false, showThinking: false).map(\.id), ["b1"], "showThinking=false does not pair thought before trailing tool burst")

        let thoughtOnly: [LiveTimelineItem] = [
            .thought(id: "t1", seq: 1, text: "Streaming thought", isStreaming: true, createdAt: 1000)
        ]
        expectEqual(filterLiveTimelineItems(thoughtOnly, showThinking: false).isEmpty, true, "thought-only live turn becomes empty when showThinking=false")
        expectEqual(visibleLiveTimelineItems(from: thoughtOnly, expanded: false, showThinking: false).isEmpty, true, "collapsed thought-only live turn hides thought when showThinking=false")
        expectEqual(visibleLiveTimelineItems(from: thoughtOnly, expanded: true, showThinking: false).isEmpty, true, "expanded thought-only live turn hides thought when showThinking=false")
        expectEqual(visibleLiveTimelineItems(from: thoughtOnly, expanded: false, showThinking: true).map(\.id), ["t1"], "thought-only live turn renders thought when showThinking=true")
    }

    private static func runStreamDripPacerTests() {
        let zero = StreamDripPacer.computeStep(backlog: 0, dtMs: 16.67)
        expectEqual(zero.count, 0, "drip step is 0 when backlog is empty")

        let normal = StreamDripPacer.computeStep(backlog: 20, dtMs: 50)
        expect(normal.count >= 2 && normal.count <= 4, "normal drip advances at ~54 chars/s")

        let med = StreamDripPacer.computeStep(backlog: 50, dtMs: 50)
        expect(med.count > normal.count, "backlog > 28 accelerates drip cadence")

        let burst = StreamDripPacer.computeStep(backlog: 140, dtMs: 50)
        expect(burst.count > med.count, "backlog > 96 enters fast catch-up")

        let inactive = StreamDripPacer.advance(
            displayed: "Hel",
            target: "Hello world",
            dtMs: 16,
            carry: 0,
            isActive: false,
            reduceMotion: false
        )
        expectEqual(inactive.displayed, "Hello world", "inactive stream flushes immediately")
        expectEqual(inactive.done, true, "inactive stream marks done")

        let reduced = StreamDripPacer.advance(
            displayed: "",
            target: "Reduce motion target",
            dtMs: 16,
            carry: 0,
            isActive: true,
            reduceMotion: true
        )
        expectEqual(reduced.displayed, "Reduce motion target", "reduceMotion flushes immediately")

        let reset = StreamDripPacer.advance(
            displayed: "Old segment text",
            target: "New",
            dtMs: 16,
            carry: 0.4,
            isActive: true,
            reduceMotion: false
        )
        expectEqual(reset.displayed, "New", "non-prefix target snaps immediately")
        expectEqual(reset.nextCarry, 0, "reset clears fractional carry")

        var cursor = StreamDripPacer.CursorState(target: "")
        var carry = 0.0
        let first = StreamDripPacer.advanceCursor(
            state: &cursor,
            target: "Hello, pebble streaming world!",
            dtMs: 100,
            carry: carry,
            isActive: true,
            reduceMotion: false
        )
        carry = first.nextCarry
        expectEqual(first.displayed, "Hell", "advanceCursor drips incrementally from empty")
        expectEqual(first.done, false, "advanceCursor reports not done while backlog remains")

        let second = StreamDripPacer.advanceCursor(
            state: &cursor,
            target: "Hello, pebble streaming world! More text.",
            dtMs: 100,
            carry: carry,
            isActive: true,
            reduceMotion: false
        )
        expect(second.displayed.hasPrefix("Hell"), "advanceCursor preserves prefix across appends")
        expect(second.displayed.count > first.displayed.count, "advanceCursor advances past prior offset")
    }

    private static func runNoReplySuppressionTests() {
        expectEqual(isNoReplyMarker("NO_REPLY"), true, "exact NO_REPLY matches")
        expectEqual(isNoReplyMarker("  `no_reply`. "), true, "wrapped lowercase NO_REPLY matches")
        expectEqual(isNoReplyMarker("NO_REPLY is a sentinel"), false, "sentence containing NO_REPLY does not match")
        expectEqual(isNoReplyMarkerOrPrefix("NO_REPLY"), true, "exact NO_REPLY matches prefix helper")
        expectEqual(isNoReplyMarkerOrPrefix("NO_R"), true, "partial NO_REPLY drip matches prefix helper")
        expectEqual(isNoReplyMarkerOrPrefix("  `n` "), true, "wrapped single-char prefix matches prefix helper")
        expectEqual(isNoReplyMarkerOrPrefix("   "), true, "whitespace-only treated as silent")
        expectEqual(isNoReplyMarkerOrPrefix("Normal prose"), false, "normal prose is not NO_REPLY prefix")
        expectEqual(isNoReplyMarkerOrPrefix("NO_REPLY is a sentinel"), false, "sentence is not NO_REPLY prefix")
        expectEqual(isNoReplyMarker("No problem"), false, "normal prefix does not match")

        let activeNoReply = LiveTurn(
            turnId: "t-nr-1",
            startedAt: 1000,
            steps: [LiveTurnStep(seq: 1, kind: "tool", tool: "MCP Tool call_tool", createdAt: 1001, order: 1)],
            segmentSeq: 2,
            interimKind: "prose",
            interimText: "NO_REPLY",
            interimOrder: 2
        )
        let items1 = buildLiveTimeline(for: activeNoReply)
        expectEqual(items1.count, 1, "active NO_REPLY prose is suppressed from timeline")
        if case .toolBurst = items1[0] { expect(true, "only tool burst remains") } else { expect(false, "expected toolBurst") }

        let fallbackNoReply = LiveTurn(turnId: "t-nr-2", startedAt: 1000, text: "`NO_REPLY`")
        expectEqual(buildLiveTimeline(for: fallbackNoReply).isEmpty, true, "fallback NO_REPLY text is suppressed")

        let archivedNoReply = LiveTurn(
            turnId: "t-nr-3",
            startedAt: 1000,
            segments: [
                LiveTurnSegment(seq: 1, kind: "prose", text: "NO_REPLY", createdAt: 1001, order: 1),
                LiveTurnSegment(seq: 2, kind: "prose", text: "No problem, done.", createdAt: 1002, order: 2),
            ]
        )
        let items3 = buildLiveTimeline(for: archivedNoReply)
        expectEqual(items3.count, 1, "archived NO_REPLY prose is filtered while normal prose stays")
    }

    private static func runOverlayAnchorAndUserQueueFilterTests() {
        let dates: [Date?] = [
            parseISO("2026-12-24T11:20:00Z"),
            parseISO("2026-12-24T11:25:00Z"),
            parseISO("2026-12-24T11:28:00Z"),
        ]
        expectEqual(
            findTimelineOverlayInsertIndex(count: dates.count, entryDateAt: { dates[$0] }, overlayCreatedAt: "2026-12-24T11:19:00Z"),
            0,
            "overlay earlier than all messages anchors at index 0"
        )
        expectEqual(
            findTimelineOverlayInsertIndex(count: dates.count, entryDateAt: { dates[$0] }, overlayCreatedAt: "2026-12-24T11:26:00Z"),
            2,
            "overlay created before new user message stays above new user message"
        )
        expectEqual(
            findTimelineOverlayInsertIndex(count: dates.count, entryDateAt: { dates[$0] }, overlayCreatedAt: "2026-12-24T11:29:00Z"),
            3,
            "overlay created after latest message appends at tail"
        )
        expectEqual(
            findTimelineOverlayInsertIndex(count: dates.count, entryDateAt: { dates[$0] }, overlayCreatedAt: nil),
            3,
            "overlay without timestamp defaults to tail"
        )

        let items: [QueuedItem] = [
            QueuedItem(id: 1, text: "User follow-up", preview: nil, kind: "user", editable: true, mode: "queue", priority: 20, source: "app", fromBotId: nil, createdAt: nil, mediaCount: nil),
            QueuedItem(id: 2, text: "Full subtask reply...", preview: nil, kind: "bot", editable: false, mode: "queue", priority: 20, source: "bot_reply:tsk_1", fromBotId: "forge", createdAt: nil, mediaCount: nil),
            QueuedItem(id: 3, text: "Task result", preview: nil, kind: "task", editable: false, mode: "queue", priority: 20, source: "task:tsk_2", fromBotId: nil, createdAt: nil, mediaCount: nil),
            QueuedItem(id: 4, text: "Legacy subtask reply", preview: nil, kind: nil, editable: nil, mode: "queue", priority: 20, source: "bot_reply:tsk_3", fromBotId: nil, createdAt: nil, mediaCount: nil),
            QueuedItem(id: 5, text: "Ripple callback", preview: nil, kind: nil, editable: nil, mode: "queue", priority: 20, source: "ripple:r1", fromBotId: nil, createdAt: nil, mediaCount: nil),
        ]
        expectEqual(visibleUserQueuedItems(items).map(\.id), [1], "visibleUserQueuedItems keeps only user-authored queued messages")
        expectEqual(effectiveUserQueuedCount(items: items, rawQueuedCount: 5), 1, "effectiveUserQueuedCount ignores non-user callbacks")
        expectEqual(effectiveUserQueuedCount(items: Array(items.dropFirst()), rawQueuedCount: 4), 0, "effectiveUserQueuedCount is 0 when only subtask/system items are queued")
        expectEqual(effectiveUserQueuedCount(items: [], rawQueuedCount: 2), 2, "effectiveUserQueuedCount falls back to raw count when items list is empty")
    }
}
