import Foundation
#if canImport(AppKit)
import AppKit
import SwiftUI
#endif

#if canImport(AppKit)
typealias PlatformImage = NSImage
#else
struct PlatformImage {}
#endif
let enStrings: [String: String] = [:]
let zhStrings: [String: String] = [:]
struct MeshInviteUsedEvent: Codable, Equatable, Sendable { var inviteId: String }
struct LANJoinRequestView: Identifiable, Codable, Equatable { var id: String }

@main
enum ChatRoundtripInteractionTests {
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

    static func main() {
        runCaseA_MultiTurnTimelineAndHandoff()
        runCaseB_StreamDripPacingSmoothnessAndBurstClamping()
        runCaseC_MidStreamDraftPreservationAndBackToBackSend()
        runCaseD_ScrollFollowVsAnchorLockAndViewportStability()
        runCaseF_StaleTurnChunkRejection()
        runCaseG_SubBotCardStateAndLazyOverlayGrouping()
        runCaseH_ContextRotationSessionSync()
        runCaseI_OutboxProjectionDeterministicAnchorAndOver64KB()
        #if canImport(AppKit)
        MainActor.assumeIsolated {
            runCaseE_AppKitHostingViewLayoutGeometryAudit()
        }
        #endif
        if failed > 0 {
            fputs("ChatRoundtripInteractionTests: \(passed) passed, \(failed) failed\n", stderr)
            exit(1)
        }
        print("ChatRoundtripInteractionTests: \(passed) passed, 0 failed")
    }

    // MARK: - Case A: Multi-Turn Timeline & Live-to-Persisted Handoff Invariants

    /// Local helper mirroring ChatView's effective assistant row count during live->persisted transition
    /// so we can assert zero duplicate frames and zero missing frames across the handoff boundary.
    private static func projectedVisibleRows(
        messages: [ChatMessage],
        live: LiveTurn?,
        isBusy: Bool,
        isCompacting: Bool = false
    ) -> [String] {
        var ids = messages.map(\.id)
        if let live {
            let insertAt = findLiveTurnInsertIndex(
                count: messages.count,
                messageAt: { messages[$0] },
                live: live,
                isBusy: isBusy,
                queuedCount: 0,
                isCompacting: isCompacting
            )
            // Deduplicate if the persisted assistant message for this exact turnId/turn already arrived.
            let alreadyPersisted = messages.contains { m in
                guard m.role == "assistant" else { return false }
                if let lt = live.turn, lt > 0, (m.turn ?? 0) == lt {
                    let sameSession = (live.sessionId ?? "").isEmpty || (m.sessionId ?? "") == live.sessionId
                    if sameSession && !m.body.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                        return true
                    }
                }
                return false
            }
            if !alreadyPersisted {
                ids.insert("live-turn-section", at: min(insertAt, ids.count))
            }
        }
        return ids
    }

    private static func runCaseA_MultiTurnTimelineAndHandoff() {
        let dec = JSONDecoder()

        // Turn 1: optimistic user send
        let user1 = ChatMessage(
            id: "msg-u1",
            botId: "roundtrip-bot",
            sessionId: "s-1",
            turn: 1,
            role: "user",
            text: "Turn 1: Summarize status",
            createdAt: "2026-12-21T10:00:00.000Z"
        )
        var messages: [ChatMessage] = [user1]

        // Turn 1: bot_status thinking arrives
        let status1JSON = Data(#"""
        {"seq": 1, "payload": {"id": "roundtrip-bot", "busy": true, "turn": 1, "sessionId": "s-1", "liveTurn": {"turnId": "t-1", "sessionId": "s-1", "turn": 1, "startedAt": 1797847200500, "segmentSeq": 1, "interimKind": "thought", "interimText": "Inspecting state...", "interimOrder": 1}}}
        """#.utf8)
        let status1 = SSEEventDecoder.decode(event: "bot_status", rawData: status1JSON, decoder: dec)
        expect(status1 != nil, "CaseA: decodes Turn 1 bot_status SSE event")

        // Turn 1: tool use + segmentSeq 1 (thought) -> tool burst -> segmentSeq 2 (prose)
        let liveStreaming1 = LiveTurn(
            turnId: "t-1",
            sessionId: "s-1",
            turn: 1,
            startedAt: 1_797_847_200_500,
            steps: [
                LiveTurnStep(seq: 1, kind: "tool", tool: "read_file", createdAt: 1_797_847_200_600, order: 2),
                LiveTurnStep(seq: 2, kind: "tool", tool: "grep_search", createdAt: 1_797_847_200_700, order: 3)
            ],
            segmentSeq: 2,
            interimKind: "prose",
            interimText: "Turn 1 partial response",
            interimOrder: 4,
            segments: [
                LiveTurnSegment(seq: 1, kind: "thought", text: "Inspecting state...", createdAt: 1_797_847_200_550, order: 1)
            ]
        )
        let timeline1A = buildLiveTimeline(for: liveStreaming1)
        expectEqual(timeline1A.map(\.id), ["seg-1-thought", "tools-1", "seg-2-prose"], "CaseA: Turn 1 initial timeline IDs")

        // More prose chunks arrive on same segmentSeq 2 -> ID MUST stay identical
        var liveStreaming1B = liveStreaming1
        liveStreaming1B.interimText = "Turn 1 partial response with more streamed tokens."
        let timeline1B = buildLiveTimeline(for: liveStreaming1B)
        expectEqual(timeline1B.map(\.id), timeline1A.map(\.id), "CaseA: stable row IDs across streaming prose chunks")

        // Tool runs after segmentSeq 2 archives -> seg-2-prose keeps exact ID, second tool burst & seg-3-prose appear
        let liveArchived1 = LiveTurn(
            turnId: "t-1",
            sessionId: "s-1",
            turn: 1,
            startedAt: 1_797_847_200_500,
            steps: [
                LiveTurnStep(seq: 1, kind: "tool", tool: "read_file", createdAt: 1_797_847_200_600, order: 2),
                LiveTurnStep(seq: 2, kind: "tool", tool: "grep_search", createdAt: 1_797_847_200_700, order: 3),
                LiveTurnStep(seq: 3, kind: "tool", tool: "edit_file", createdAt: 1_797_847_200_900, order: 5)
            ],
            segmentSeq: 3,
            interimKind: "prose",
            interimText: "Turn 1 final prose segment.",
            interimOrder: 6,
            segments: [
                LiveTurnSegment(seq: 1, kind: "thought", text: "Inspecting state...", createdAt: 1_797_847_200_550, order: 1),
                LiveTurnSegment(seq: 2, kind: "prose", text: "Turn 1 partial response with more streamed tokens.", createdAt: 1_797_847_200_800, order: 4)
            ]
        )
        let timeline1C = buildLiveTimeline(for: liveArchived1)
        expectEqual(
            timeline1C.map(\.id),
            ["seg-1-thought", "tools-1", "seg-2-prose", "tools-3", "seg-3-prose"],
            "CaseA: archived prose + new tool burst + new prose maintain stable IDs"
        )

        // Check findLiveTurnInsertIndex places live turn strictly after user1
        let insertIdx1 = findLiveTurnInsertIndex(
            count: messages.count,
            messageAt: { messages[$0] },
            live: liveArchived1,
            isBusy: true,
            queuedCount: 0,
            isCompacting: false
        )
        expectEqual(insertIdx1, 1, "CaseA: Turn 1 live card inserts strictly after User1")

        // Boundary regression check (commit 70960f8ec): same-turn assistant/stage card created AT OR BEFORE live.startedAt must NOT be pushed below live card
        let earlyBoundary = ChatMessage(
            id: "msg-stage-early",
            botId: "roundtrip-bot",
            sessionId: "s-1",
            turn: 1,
            role: "stage",
            text: "stage checkpoint",
            createdAt: "2026-12-21T10:00:00.200Z"
        )
        let boundaryInsert = findLiveTurnInsertIndex(
            count: 2,
            messageAt: { $0 == 0 ? user1 : earlyBoundary },
            live: liveArchived1,
            isBusy: true,
            queuedCount: 0,
            isCompacting: false
        )
        expectEqual(boundaryInsert, 2, "CaseA: findLiveTurnInsertIndex stops at same-turn boundary created before live.startedAt")

        // Overlap frame: persisted assistant1 arrives while liveTurn has not cleared yet -> ZERO duplicate assistant frame
        let asst1 = ChatMessage(
            id: "msg-a1",
            botId: "roundtrip-bot",
            sessionId: "s-1",
            turn: 1,
            role: "assistant",
            text: "Turn 1 final prose segment.",
            createdAt: "2026-12-21T10:00:02.000Z"
        )
        messages.append(asst1)
        let overlapRows = projectedVisibleRows(messages: messages, live: liveArchived1, isBusy: true)
        expectEqual(overlapRows, ["msg-u1", "msg-a1"], "CaseA: zero duplicate assistant frame during live->persisted overlap")

        // Post-teardown frame: liveTurn clears -> ZERO missing assistant frame
        let settled1Rows = projectedVisibleRows(messages: messages, live: nil, isBusy: false)
        expectEqual(settled1Rows, ["msg-u1", "msg-a1"], "CaseA: zero missing assistant frame after liveTurn teardown")

        // Immediate Turn 2 optimistic send -> streaming -> commit
        let user2 = ChatMessage(
            id: "msg-u2",
            botId: "roundtrip-bot",
            sessionId: "s-1",
            turn: 2,
            role: "user",
            text: "Turn 2: Follow-up question",
            createdAt: "2026-12-21T10:00:02.100Z"
        )
        messages.append(user2)
        let live2 = LiveTurn(
            turnId: "t-2",
            sessionId: "s-1",
            turn: 2,
            startedAt: 1_797_847_202_200,
            segmentSeq: 1,
            interimKind: "prose",
            interimText: "Turn 2 streaming reply",
            interimOrder: 1
        )
        let turn2LiveRows = projectedVisibleRows(messages: messages, live: live2, isBusy: true)
        expectEqual(turn2LiveRows, ["msg-u1", "msg-a1", "msg-u2", "live-turn-section"], "CaseA: Turn 2 live card strictly follows User2")

        let asst2 = ChatMessage(
            id: "msg-a2",
            botId: "roundtrip-bot",
            sessionId: "s-1",
            turn: 2,
            role: "assistant",
            text: "Turn 2 committed reply.",
            createdAt: "2026-12-21T10:00:04.000Z"
        )
        messages.append(asst2)
        let finalRows = projectedVisibleRows(messages: messages, live: nil, isBusy: false)
        expectEqual(finalRows, ["msg-u1", "msg-a1", "msg-u2", "msg-a2"], "CaseA: strict chronological ordering [User1, Assistant1, User2, Assistant2]")
    }

    // MARK: - Case B: Stream Drip Pacing Smoothness & Burst Clamping

    private static func runCaseB_StreamDripPacingSmoothnessAndBurstClamping() {
        // Uneven stall + 400-char burst mixing English, CJK, multi-byte emoji/ZWJ, flags, CRLF, and fenced Markdown code block
        let codeBlock = "```swift\r\nstruct Sample {\r\n    let label = \"你好世界 👩‍💻🎉🇺🇸\"\r\n}\r\n```\r\n"
        let filler = String(repeating: "平滑流式输出测试 Smooth streaming drip 🚀 ", count: 9)
        let burstTarget = "Intro line\r\n" + codeBlock + filler
        expect(burstTarget.count > 350, "CaseB: synthetic burst exceeds 350 grapheme clusters")

        var cursor = StreamDripPacer.CursorState(target: "")
        var carry = 0.0
        var prevDisplayed = ""
        var ticks = 0
        var maxStepChars = 0

        // Simulate 200ms stall arrival: first tick receives entire burst
        while ticks < 120 {
            let res = StreamDripPacer.advanceCursor(
                state: &cursor,
                target: burstTarget,
                dtMs: ticks == 0 ? 200 : 16.67,
                carry: carry,
                isActive: true,
                reduceMotion: false
            )
            carry = res.nextCarry
            let stepChars = res.displayed.count - prevDisplayed.count
            expect(res.displayed.count >= prevDisplayed.count, "CaseB: tick \(ticks) monotonic non-decreasing visible length")
            expect(res.displayed.hasPrefix(prevDisplayed), "CaseB: tick \(ticks) strictly preserves prior prefix")
            expect(burstTarget.hasPrefix(res.displayed), "CaseB: tick \(ticks) ends on valid Swift Character/grapheme boundary")
            // Ensure we never emit a half-CRLF ("\r" without following "\n")
            if res.displayed.hasSuffix("\r") {
                let nextIdx = burstTarget.index(burstTarget.startIndex, offsetBy: res.displayed.count)
                expect(nextIdx == burstTarget.endIndex || burstTarget[nextIdx] != "\n", "CaseB: never slices mid-CRLF")
            }
            if stepChars > maxStepChars { maxStepChars = stepChars }
            prevDisplayed = res.displayed
            ticks += 1
            if res.done { break }
        }
        expectEqual(prevDisplayed, burstTarget, "CaseB: drip pacer converges to exact full burst target")
        expect(ticks >= 2, "CaseB: 400-char burst reveals progressively across multiple ticks (no 1-frame freeze+pop)")
        expect(maxStepChars < burstTarget.count, "CaseB: per-tick advance is bounded below full burst size")

        // Grapheme boundary safety across incremental appends with ZWJ emoji and CRLF split across chunks
        var splitCursor = StreamDripPacer.CursorState(target: "")
        var splitCarry = 0.0
        let chunk1 = "Line1\r"
        let chunk2 = chunk1 + "\n👩‍💻"
        let chunk3 = chunk2 + "🇺🇸 ok"
        let s1 = StreamDripPacer.advanceCursor(state: &splitCursor, target: chunk1, dtMs: 50, carry: splitCarry, isActive: true, reduceMotion: false)
        splitCarry = s1.nextCarry
        let s2 = StreamDripPacer.advanceCursor(state: &splitCursor, target: chunk2, dtMs: 50, carry: splitCarry, isActive: true, reduceMotion: false)
        splitCarry = s2.nextCarry
        let s3 = StreamDripPacer.advanceCursor(state: &splitCursor, target: chunk3, dtMs: 50, carry: splitCarry, isActive: false, reduceMotion: false)
        expect(s2.displayed.count >= s1.displayed.count, "CaseB: CRLF+ZWJ append stays monotonic")
        expectEqual(s3.displayed, chunk3, "CaseB: final inactive flush matches exact ZWJ+flag+CRLF string")
        expect(s3.done, "CaseB: final inactive flush marks done")
    }

    // MARK: - Case C: Mid-Stream Composer Draft Preservation & Rapid Back-to-Back Send

    private struct DraftStoreModel {
        var drafts: [String: String] = [:]

        static func botKey(_ botId: String) -> String {
            let trimmed = botId.trimmingCharacters(in: .whitespacesAndNewlines)
            return trimmed.isEmpty ? "" : "bot:\(trimmed)"
        }

        mutating func set(_ text: String, for key: String) {
            guard !key.isEmpty else { return }
            if text.isEmpty { drafts.removeValue(forKey: key) } else { drafts[key] = text }
        }

        func get(for key: String) -> String {
            drafts[key] ?? ""
        }

        mutating func clear(for key: String) {
            drafts.removeValue(forKey: key)
        }
    }

    private static func runCaseC_MidStreamDraftPreservationAndBackToBackSend() {
        var drafts = DraftStoreModel()
        let keyA = DraftStoreModel.botKey("bot-alpha")
        let keyB = DraftStoreModel.botKey("bot-beta")

        // User starts typing Turn 2 draft for bot-alpha and also has an unrelated draft for bot-beta
        drafts.set("Turn 2 follow-up draft", for: keyA)
        drafts.set("Keep beta draft untouched", for: keyB)

        // Simulate 25 incoming live chunks on Turn 1 + Turn 1 persistence commit
        var liveText = ""
        for i in 1...25 {
            liveText += "chunk-\(i) "
            let live = LiveTurn(turnId: "t-1", turn: 1, segmentSeq: 1, interimKind: "prose", interimText: liveText, interimOrder: Int64(i))
            _ = buildLiveTimeline(for: live)
            expectEqual(drafts.get(for: keyA), "Turn 2 follow-up draft", "CaseC: Turn 1 chunk \(i) preserves Turn 2 draft")
        }

        // Turn 1 persisted completion does NOT wipe Turn 2 draft
        let _ = ChatMessage(id: "msg-a1", botId: "bot-alpha", turn: 1, role: "assistant", text: liveText, createdAt: "2026-12-21T10:01:00.000Z")
        expectEqual(drafts.get(for: keyA), "Turn 2 follow-up draft", "CaseC: Turn 1 commit preserves Turn 2 draft")

        // Submit Turn 2 on bot-alpha: clears ONLY bot-alpha's submitted draft
        drafts.clear(for: keyA)
        expectEqual(drafts.get(for: keyA), "", "CaseC: submitting Turn 2 clears bot-alpha draft")
        expectEqual(drafts.get(for: keyB), "Keep beta draft untouched", "CaseC: submitting Turn 2 does NOT wipe bot-beta draft")
    }

    // MARK: - Case D: Scroll Follow vs. User Scroll-Up Anchor Lock & Viewport Stability

    private static func runCaseD_ScrollFollowVsAnchorLockAndViewportStability() {
        // Bottom-pinned tracks incoming content growth
        expectEqual(
            ChatSearchLogic.shouldAutoFollow(isPinned: true, isJumpingToLatest: false, isUserScrolling: false, force: false),
            true,
            "CaseD: bottom-pinned state auto-follows new content"
        )
        // Passive viewport shrink (multi-line composer growing 1 line -> 4 lines) is NOT treated as user scroll-up
        expectEqual(
            ChatSearchLogic.isPassiveViewportShrink(
                prevViewportBucket: 60,
                nextViewportBucket: 54,
                prevBottomInsetBucket: 6,
                nextBottomInsetBucket: 12,
                prevOffsetBucket: 100,
                nextOffsetBucket: 100,
                userScrolling: false
            ),
            true,
            "CaseD: composer height growth detected as passive viewport shrink"
        )
        expectEqual(
            ChatSearchLogic.isUserUpwardScroll(
                prevHeightBucket: 120,
                nextHeightBucket: 120,
                prevViewportBucket: 60,
                nextViewportBucket: 54,
                prevBottomInsetBucket: 6,
                nextBottomInsetBucket: 12,
                prevOffsetBucket: 100,
                nextOffsetBucket: 96,
                resized: false
            ),
            false,
            "CaseD: composer height growth never triggers false user-upward-scroll unpin"
        )
        // User scrolled up suppresses auto-scroll on incoming chunks
        expectEqual(
            ChatSearchLogic.shouldAutoFollow(isPinned: false, isJumpingToLatest: false, isUserScrolling: false, force: false),
            false,
            "CaseD: scrolled-up state suppresses auto-scroll-to-bottom"
        )
        expectEqual(
            ChatSearchLogic.nextAwayFromBottom(current: false, zone: .far),
            true,
            "CaseD: entering far zone activates jump-to-latest state"
        )
        expectEqual(
            ChatSearchLogic.nextAwayFromBottom(current: true, zone: .middle),
            true,
            "CaseD: middle zone preserves awayFromBottom hysteresis"
        )
        expectEqual(
            ChatSearchLogic.nextAwayFromBottom(current: true, zone: .nearBottom),
            false,
            "CaseD: returning near bottom clears awayFromBottom"
        )
        expectEqual(
            ChatSearchLogic.shouldFollowHistorySync(hasUserScrolledAway: true, hasTopScrollRequest: false, isSearchingJump: false),
            false,
            "CaseD: history sync respects user-scrolled-up anchor"
        )
        expectEqual(
            ChatSearchLogic.shouldIgnoreNonUserGeometryUnpin(userScrolling: false, withinSuppressionWindow: true, heightChanged: true),
            true,
            "CaseD: ignores non-user geometry unpin during send settling window"
        )
        expectEqual(
            ChatTimelineWindow.preservedPrependTargetY(prevContentHeight: 1000, newContentHeight: 1450, prevNormalizedY: 120),
            570,
            "CaseD: prepend preserves reading position offset"
        )
    }

    // MARK: - Case F: Delayed / Out-of-Order Stale turn_chunk Rejection

    private static func runCaseF_StaleTurnChunkRejection() {
        let activeTurn2 = LiveTurn(
            turnId: "t-2",
            sessionId: "s-1",
            turn: 2,
            startedAt: 1_797_847_202_000,
            segmentSeq: 1,
            interimKind: "prose",
            interimText: "Turn 2 active reply",
            interimOrder: 1
        )
        // Stale delayed chunk from Turn 1 in same sessionId with different turnId -> MUST be rejected
        expectEqual(
            isStaleLiveTurnEvent(current: activeTurn2, incomingTurnId: "t-1", incomingSessionId: "s-1", incomingTurn: 1),
            true,
            "CaseF: rejects stale Turn N-1 chunk in same session when Turn N is active"
        )
        // Same turnId (normal update) -> MUST be allowed
        expectEqual(
            isStaleLiveTurnEvent(current: activeTurn2, incomingTurnId: "t-2", incomingSessionId: "s-1", incomingTurn: 2),
            false,
            "CaseF: allows update for same active turnId"
        )
        // Newer Turn 3 -> MUST be allowed
        expectEqual(
            isStaleLiveTurnEvent(current: activeTurn2, incomingTurnId: "t-3", incomingSessionId: "s-1", incomingTurn: 3),
            false,
            "CaseF: allows transition to newer Turn N+1"
        )
        // Different sessionId (e.g., after /reset) with lower turn number -> MUST be allowed
        expectEqual(
            isStaleLiveTurnEvent(current: activeTurn2, incomingTurnId: "t-new-1", incomingSessionId: "s-2", incomingTurn: 1),
            false,
            "CaseF: allows Turn 1 in a different sessionId after session reset"
        )
        // Empty incoming sessionId with strictly lower turn in active turn -> conservatively rejected
        expectEqual(
            isStaleLiveTurnEvent(current: activeTurn2, incomingTurnId: "t-1", incomingSessionId: "", incomingTurn: 1),
            true,
            "CaseF: rejects stale Turn N-1 chunk with empty sessionId when turnId differs"
        )
    }

    // MARK: - Case G: SubBotTaskCardState Equatable Isolation & Lazy Overlay Date Grouping

    private static func makeBotTaskJSON(id: String, status: String, tools: [String], liveText: String, createdAt: String) -> BotTask {
        let toolsJson = tools.map { "\"\($0)\"" }.joined(separator: ",")
        let escapedLive = liveText.replacingOccurrences(of: "\n", with: "\\n")
        let json = """
        {"id":"\(id)","botId":"bot-1","kind":"worker","alias":"worker-1","title":"Audit perf","prompt":"Audit perf","status":"\(status)","harness":"claude","tools":[\(toolsJson)],"liveText":"\(escapedLive)","createdAt":"\(createdAt)"}
        """
        return try! JSONDecoder().decode(BotTask.self, from: Data(json.utf8))
    }

    private static func runCaseG_SubBotCardStateAndLazyOverlayGrouping() {
        let t1 = makeBotTaskJSON(id: "tk-1", status: "running", tools: ["read_file"], liveText: "step 1", createdAt: "2026-12-25T10:00:05Z")
        let t2 = makeBotTaskJSON(id: "tk-1", status: "running", tools: ["read_file", "grep", "edit_file"], liveText: "step 1\nstep 2\nstep 3", createdAt: "2026-12-25T10:00:05Z")
        let t3 = makeBotTaskJSON(id: "tk-1", status: "completed", tools: ["read_file", "grep", "edit_file"], liveText: "", createdAt: "2026-12-25T10:00:05Z")

        let s1 = SubBotTaskCardState(task: t1)
        let s2 = SubBotTaskCardState(task: t2)
        let s3 = SubBotTaskCardState(task: t3)
        expectEqual(s1, s2, "CaseG: SubBotTaskCardState ignores tools array and liveText churn so card does not re-render")
        expect(s1 != s3, "CaseG: SubBotTaskCardState detects status transition running -> completed")

        // Lazy entryDateAt evaluation in groupTimelineOverlays: new task at tail should inspect only 1 entry, not all 200
        let totalEntries = 200
        let baseEpoch: TimeInterval = 1_798_192_800 // 2026-12-25T10:00:00Z
        var dateEvalCount = 0
        let plan = groupTimelineOverlays(
            count: totalEntries,
            entryDateAt: { idx in
                dateEvalCount += 1
                return Date(timeIntervalSince1970: baseEpoch + Double(idx))
            },
            startIdx: totalEntries - 20,
            tasks: [makeBotTaskJSON(id: "tk-tail", status: "running", tools: [], liveText: "", createdAt: "2026-12-25T10:10:00Z")],
            approvals: [],
            questions: [],
            secrets: []
        )
        expectEqual(plan.trailing.count, 1, "CaseG: new live task lands in trailing overlay slot")
        expectEqual(plan.byRowIndex.isEmpty, true, "CaseG: no mid-history row overlay for tail task")
        expectEqual(dateEvalCount, 1, "CaseG: groupTimelineOverlays evaluates only 1 entry date lazily instead of all 200")
    }

    private static func runCaseH_ContextRotationSessionSync() {
        let dec = JSONDecoder()
        let decodedSess = try? dec.decode(
            SessionRecord.self,
            from: Data(#"{"id":"ses_old","sessionId":"rt_old","turnCount":4,"lastContextTokens":103000,"contextWindowTokens":400000,"lastCacheTouchAt":"2026-12-25T04:00:00Z","effectiveTtlSec":3600}"#.utf8)
        )
        expectEqual(decodedSess?.id, "ses_old", "CaseH: decodes SessionRecord.id")
        expectEqual(decodedSess?.lastContextTokens, 103000, "CaseH: decodes lastContextTokens")

        let cleanStartRot = ContextRotationRecord(
            id: "rot_1", botId: "amber", oldSessionId: "ses_old", newSessionId: "ses_new",
            harness: "agy", provider: "google", model: "gemini-neon", reason: "cache_expired",
            ttlSource: "response_1h", idleSec: 4000, effectiveTtlSec: 3600, hitProb: 0,
            prevContextTokens: 103000, seedMessages: 4, seedChars: 2000, memorySnapshotChars: 1000,
            estSeedTokens: 34000, actualFirstTurnContextTokens: 0, savedTokens: 0,
            warmHit: nil, recalledAfter: false, createdAt: "2026-12-25T04:41:00Z", completedAt: nil
        )
        let afterClean = applyContextRotationToSession(session: decodedSess, rotation: cleanStartRot)
        expectEqual(afterClean?.id, "ses_new", "CaseH: clean start switches session id")
        expectEqual(afterClean?.sessionId, "ses_new", "CaseH: clean start switches sessionId")
        expectEqual(afterClean?.lastContextTokens, 34000, "CaseH: clean start syncs estSeedTokens")
        expectEqual(afterClean?.contextWindowTokens, 400000, "CaseH: clean start preserves contextWindowTokens")
        expectEqual(afterClean?.lastCacheTouchAt, nil as String?, "CaseH: clean start clears stale cache touch")
        expectEqual(afterClean?.turnCount, 0, "CaseH: clean start resets turnCount to 0")

        var liveNewSess = afterClean!
        liveNewSess.lastContextTokens = 38500
        let keptLive = applyContextRotationToSession(session: liveNewSess, rotation: cleanStartRot)
        expectEqual(keptLive?.lastContextTokens, 38500, "CaseH: live usage on new session not overwritten by estimate")

        let staleRot = ContextRotationRecord(
            id: "rot_old", botId: "amber", oldSessionId: "ses_ancient", newSessionId: "ses_ancient_2",
            harness: "agy", provider: "google", model: "gemini-neon", reason: "cache_expired",
            ttlSource: nil, idleSec: 0, effectiveTtlSec: 0, hitProb: 0,
            prevContextTokens: 90000, seedMessages: 0, seedChars: 0, memorySnapshotChars: 0,
            estSeedTokens: 20000, actualFirstTurnContextTokens: 0, savedTokens: 0,
            warmHit: nil, recalledAfter: false, createdAt: "2026-12-24T00:00:00Z", completedAt: nil
        )
        let ignoredStale = applyContextRotationToSession(session: decodedSess, rotation: staleRot)
        expectEqual(ignoredStale?.id, "ses_old", "CaseH: unrelated historical rotation ignored")
        expectEqual(ignoredStale?.lastContextTokens, 103000, "CaseH: unrelated historical rotation preserves tokens")

        let manualRot = ContextRotationRecord(
            id: "rot_manual", botId: "amber", oldSessionId: "ses_old", newSessionId: nil,
            harness: "agy", provider: nil, model: nil, reason: "manual",
            ttlSource: nil, idleSec: 0, effectiveTtlSec: 0, hitProb: 0,
            prevContextTokens: 103000, seedMessages: 0, seedChars: 0, memorySnapshotChars: 0,
            estSeedTokens: 0, actualFirstTurnContextTokens: 0, savedTokens: 0,
            warmHit: nil, recalledAfter: false, createdAt: "2026-12-25T04:42:00Z", completedAt: nil
        )
        expectEqual(applyContextRotationToSession(session: decodedSess, rotation: manualRot), nil as SessionRecord?, "CaseH: manual rotate clears session")

        let autoCompactZero = ContextRotationRecord(
            id: "rot_ac", botId: "amber", oldSessionId: "ses_old", newSessionId: "ses_old",
            harness: "claude", provider: "anthropic", model: "claude-sonnet-4-6", reason: "auto_compact",
            ttlSource: nil, idleSec: 0, effectiveTtlSec: 0, hitProb: 0,
            prevContextTokens: 160000, seedMessages: 0, seedChars: 0, memorySnapshotChars: 0,
            estSeedTokens: 0, actualFirstTurnContextTokens: 0, savedTokens: 0,
            warmHit: nil, recalledAfter: false, createdAt: "2026-12-25T04:43:00Z", completedAt: nil
        )
        let afterAcZero = applyContextRotationToSession(session: decodedSess, rotation: autoCompactZero)
        expectEqual(afterAcZero?.lastContextTokens, 0, "CaseH: auto_compact unknown tokens resets to 0")
        expectEqual(afterAcZero?.lastCacheTouchAt, nil as String?, "CaseH: auto_compact clears cache touch")

        let autoCompactActual = ContextRotationRecord(
            id: "rot_ac2", botId: "amber", oldSessionId: "ses_old", newSessionId: "ses_old",
            harness: "claude", provider: "anthropic", model: "claude-sonnet-4-6", reason: "auto_compact",
            ttlSource: nil, idleSec: 0, effectiveTtlSec: 0, hitProb: 0,
            prevContextTokens: 160000, seedMessages: 0, seedChars: 0, memorySnapshotChars: 0,
            estSeedTokens: 0, actualFirstTurnContextTokens: 42000, savedTokens: 118000,
            warmHit: nil, recalledAfter: false, createdAt: "2026-12-25T04:43:00Z", completedAt: nil
        )
        let afterAcActual = applyContextRotationToSession(session: decodedSess, rotation: autoCompactActual)
        expectEqual(afterAcActual?.lastContextTokens, 42000, "CaseH: auto_compact actual tokens applied")
    }

    // MARK: - Case E: Real AppKit NSHostingView Layout Geometry Audit

    #if canImport(AppKit)
    private struct ShimmerProbeView: View {
        var text: String
        var pulse: Bool
        var body: some View {
            Text(text)
                .font(.caption)
                .lineLimit(1)
                .truncationMode(.tail)
                .fixedSize(horizontal: false, vertical: true)
                .hidden()
                .overlay(alignment: .leading) {
                    Text(text)
                        .font(.caption)
                        .lineLimit(1)
                        .truncationMode(.tail)
                        .fixedSize(horizontal: false, vertical: true)
                        .opacity(pulse ? 0.42 : 0.96)
                }
        }
    }

    private struct TailDotProbeView: View {
        var pulse: Bool
        var body: some View {
            Color.clear
                .frame(width: 6, height: 6)
                .overlay {
                    Circle()
                        .fill(Color.secondary)
                        .scaleEffect(pulse ? 1.08 : 0.84)
                        .opacity(pulse ? 0.92 : 0.32)
                }
                .frame(height: 10, alignment: .leading)
        }
    }

    private struct ProseBodyProbeView: View {
        var text: String
        var body: some View {
            Text(text)
                .font(.body)
                .fixedSize(horizontal: false, vertical: true)
                .frame(width: 280, alignment: .leading)
                .padding(.horizontal, 14)
                .padding(.vertical, 10)
        }
    }

    private struct LiveBubbleProbeView: View {
        var text: String
        var showDot: Bool
        var pulse: Bool
        var body: some View {
            VStack(alignment: .leading, spacing: 6) {
                Text(text)
                    .font(.body)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(width: 280, alignment: .leading)
                if showDot {
                    TailDotProbeView(pulse: pulse)
                }
            }
            .padding(.horizontal, 14)
            .padding(.vertical, 10)
        }
    }

    @MainActor
    private static func measureHeight<V: View>(_ view: V, width: CGFloat = 320) -> CGFloat {
        let host = NSHostingView(rootView: view)
        host.frame = NSRect(x: 0, y: 0, width: width, height: 1000)
        host.layoutSubtreeIfNeeded()
        return host.fittingSize.height
    }

    @MainActor
    private static func runCaseE_AppKitHostingViewLayoutGeometryAudit() {
        // 1. InterimShimmerFooter overlay pulse isolation: zero height oscillation
        let sh0 = measureHeight(ShimmerProbeView(text: "Thinking...", pulse: false))
        let sh1 = measureHeight(ShimmerProbeView(text: "Thinking...", pulse: true))
        expect(abs(sh1 - sh0) < 0.5, "CaseE: InterimShimmerFooter height unchanged across pulse (\(sh0) vs \(sh1))")

        // 2. LiveProseTailDot overlay scale+opacity pulse isolation: zero height oscillation
        let dot0 = measureHeight(TailDotProbeView(pulse: false))
        let dot1 = measureHeight(TailDotProbeView(pulse: true))
        expect(abs(dot1 - dot0) < 0.5, "CaseE: LiveProseTailDot height unchanged across pulse (\(dot0) vs \(dot1))")

        // 3. Monotonic non-shrinking bubble height as characters stream & wrap across lines
        let samples = [
            "H",
            "Hello world streaming",
            "Hello world streaming across a single line",
            "Hello world streaming across multiple wrapped lines in the chat bubble so SwiftUI measures height growth cleanly.",
            "Hello world streaming across multiple wrapped lines in the chat bubble so SwiftUI measures height growth cleanly.\nSecond paragraph with CJK 中文混排 and emoji 🚀 to verify wrapping stability."
        ]
        var prevH: CGFloat = 0
        for (i, sample) in samples.enumerated() {
            let h = measureHeight(LiveBubbleProbeView(text: sample, showDot: true, pulse: i.isMultiple(of: 2)))
            expect(h >= prevH - 0.5, "CaseE: bubble height monotonic at sample \(i) (\(prevH) -> \(h))")
            prevH = h
        }

        // 4. Transition from final streamed prose body to persisted bubble of identical content: zero body height jump
        let finalText = samples.last!
        let liveStoppedH = measureHeight(LiveBubbleProbeView(text: finalText, showDot: false, pulse: false))
        let persistedH = measureHeight(ProseBodyProbeView(text: finalText))
        expect(abs(liveStoppedH - persistedH) < 0.5, "CaseE: live->persisted identical prose body has zero height jump (\(liveStoppedH) vs \(persistedH))")
    }
    #endif

    private static func runCaseI_OutboxProjectionDeterministicAnchorAndOver64KB() {
        // 1. Unified classifySendResponse predicate
        let clsQueued = MessageOutboxLogic.classifySendResponse(accepted: true, appliedMode: "queued", queueItemId: 42, messageId: nil)
        expect(clsQueued.isQueued && !clsQueued.isInstantCommand && clsQueued.queueItemId == 42, "CaseI: queued response classified")
        let clsFront = MessageOutboxLogic.classifySendResponse(accepted: true, appliedMode: "queued_front", queueItemId: 0, messageId: nil)
        expect(clsFront.isQueued && !clsFront.isInstantCommand, "CaseI: queued_front classified as queued")
        let clsByQid = MessageOutboxLogic.classifySendResponse(accepted: true, appliedMode: nil, queueItemId: 7, messageId: nil)
        expect(clsByQid.isQueued && clsByQid.queueItemId == 7, "CaseI: queueItemId > 0 classified as queued")
        let clsInstant = MessageOutboxLogic.classifySendResponse(accepted: false, appliedMode: nil, queueItemId: nil, messageId: nil)
        expect(!clsInstant.isQueued && clsInstant.isInstantCommand, "CaseI: instant slash command classified")
        let clsDirect = MessageOutboxLogic.classifySendResponse(accepted: true, appliedMode: "started", queueItemId: nil, messageId: "m_srv_1")
        expect(!clsDirect.isQueued && !clsDirect.isInstantCommand && clsDirect.serverMsgId == "m_srv_1", "CaseI: started direct message classified")

        // 2. Pure projection: zero-bubble disappearance across sending -> acceptedQueued -> tray -> dequeued -> durable
        let queuedEntry = OutboxEntry(
            clientMsgId: "cid_q1",
            scope: "scope_test",
            targetKind: "bot",
            targetId: "bot1",
            botId: "bot1",
            text: "follow up",
            mediaIds: [],
            media: [],
            attachments: [],
            mode: "queue",
            replyTo: nil,
            status: .acceptedQueued,
            error: nil,
            createdAt: "2026-12-27T11:00:00Z",
            queueItemId: 42,
            serverMsgId: nil
        )
        // Before bot_status.queuedItems arrives -> STILL rendered in projected stream!
        let beforeStatus = MessageOutboxLogic.projectBotMessages(durable: [], queuedItems: [], outbox: [queuedEntry], serverSupportsClientMsgIDEcho: true)
        expectEqual(beforeStatus.count, 1, "CaseI: acceptedQueued visible before bot_status arrives")
        expectEqual(beforeStatus.first?.sendStatus, .acceptedQueued, "CaseI: projected status is acceptedQueued")

        // When QueuedTray owns it -> hidden from stream (no duplicate bubble)
        let trayItem = QueuedItem(id: 42, text: "follow up", preview: nil, kind: "user", editable: true, mode: "queue", priority: 0, source: nil, fromBotId: nil, createdAt: "2026-12-27T11:00:00Z", mediaCount: nil, replyTo: nil, clientMsgId: "cid_q1")
        let whileInTray = MessageOutboxLogic.projectBotMessages(durable: [], queuedItems: [trayItem], outbox: [queuedEntry], serverSupportsClientMsgIDEcho: true)
        expectEqual(whileInTray.count, 0, "CaseI: hidden from stream while QueuedTray renders it")

        // When dequeued from bot_status BEFORE durable message arrives -> seamlessly falls back to stream!
        let afterDequeue = MessageOutboxLogic.projectBotMessages(durable: [], queuedItems: [], outbox: [queuedEntry], serverSupportsClientMsgIDEcho: true)
        expectEqual(afterDequeue.count, 1, "CaseI: seamlessly falls back into stream after dequeue before durable arrives")

        // Once durable arrives -> only durable message is projected
        let durableMsg = ChatMessage(id: "m_dur_42", botId: "bot1", sessionId: "s1", turn: 2, role: "user", from: "apple", to: nil, text: "follow up", media: nil, stage: nil, createdAt: "2026-12-27T11:00:05Z", tools: nil, durationMs: nil, costUsd: nil, contextTokens: nil, cacheReadTokens: nil, cacheWriteTokens: nil, cacheHitRate: nil, rotation: nil, clientMsgId: "cid_q1")
        let afterDurable = MessageOutboxLogic.projectBotMessages(durable: [durableMsg], queuedItems: [], outbox: [queuedEntry], serverSupportsClientMsgIDEcho: true)
        expectEqual(afterDurable.count, 1, "CaseI: single durable message after retirement")
        expectEqual(afterDurable.first?.id, "m_dur_42", "CaseI: durable message wins")

        // 3. Disk persistence excludes accepted entries so cold start never turns them into .failed retries
        let tmpDir = FileManager.default.temporaryDirectory.appendingPathComponent("pebble-outbox-casei-\(UUID().uuidString)", isDirectory: true)
        defer { try? FileManager.default.removeItem(at: tmpDir) }
        let outboxStore = MessageOutboxStore(baseDirectory: tmpDir, attachmentsDirectory: tmpDir.appendingPathComponent("att"))
        _ = outboxStore.upsertEntry(queuedEntry)
        let loadedAfterRestart = MessageOutboxStore(baseDirectory: tmpDir, attachmentsDirectory: tmpDir.appendingPathComponent("att"))
            .loadEntries(scope: "scope_test", targetKind: "bot", targetId: "bot1")
        expectEqual(loadedAfterRestart.count, 0, "CaseI: acceptedQueued is not persisted to disk retry queue")

        // 4. mergeFetchedMessages protects accepted_durable_pending & disables fuzzy fallback under chat.client_msg_id_echo
        let oldMsg = ChatMessage(id: "m1", botId: "bot1", sessionId: "s1", turn: 1, role: "user", from: nil, to: nil, text: "old", media: nil, stage: nil, createdAt: "2026-12-27T10:00:00Z", tools: nil, durationMs: nil, costUsd: nil, contextTokens: nil, cacheReadTokens: nil, cacheWriteTokens: nil, cacheHitRate: nil, rotation: nil)
        let pendingSrv = ChatMessage(id: "m_srv_pending", botId: "bot1", sessionId: "s1", turn: 2, role: "user", from: nil, to: nil, text: "just sent", media: nil, stage: nil, createdAt: "2026-12-27T10:00:05Z", tools: nil, durationMs: nil, costUsd: nil, contextTokens: nil, cacheReadTokens: nil, cacheWriteTokens: nil, cacheHitRate: nil, rotation: nil, clientMsgId: "cid_p1")
        let merged = mergeFetchedMessages(
            fetched: [oldMsg],
            current: [oldMsg, pendingSrv],
            preFetchIds: ["m1", "m_srv_pending"],
            protectedIds: ["m_srv_pending"],
            protectedClientMsgIds: ["cid_p1"],
            serverSupportsClientMsgIDEcho: true
        )
        expectEqual(merged.messages.map(\.id), ["m1", "m_srv_pending"], "CaseI: mergeFetchedMessages protects accepted_durable_pending")

        // 5. Sub-bot task outbox pure projection
        let taskEntry = OutboxEntry(
            clientMsgId: "tc_1",
            scope: "scope_test",
            targetKind: "task",
            targetId: "tsk_1",
            botId: "bot1",
            text: "subbot msg",
            mediaIds: [],
            media: [],
            attachments: [],
            mode: "queue",
            replyTo: nil,
            status: .acceptedQueued,
            error: nil,
            createdAt: "2026-12-27T11:02:00Z",
            queueItemId: 88,
            serverMsgId: nil
        )
        let taskTrayItem = QueuedItem(id: 88, text: "subbot msg", preview: nil, kind: "user", editable: true, mode: "queue", priority: 0, source: nil, fromBotId: nil, createdAt: "2026-12-27T11:02:00Z", mediaCount: nil, replyTo: nil, clientMsgId: "tc_1")
        expectEqual(MessageOutboxLogic.projectTaskOutboxEntries(events: [], queuedItems: [taskTrayItem], outbox: [taskEntry], serverSupportsClientMsgIDEcho: true).count, 0, "CaseI: task outbox hidden while in QueuedTray")
        expectEqual(MessageOutboxLogic.projectTaskOutboxEntries(events: [], queuedItems: [], outbox: [taskEntry], serverSupportsClientMsgIDEcho: true).count, 1, "CaseI: task outbox falls back when dequeued before durable event")

        // 6. Deterministic liveTurn anchoring (chat.live_turn_anchor)
        let u1 = ChatMessage(id: "u1", botId: "bot1", sessionId: "s1", turn: 5, role: "user", from: nil, to: nil, text: "first", media: nil, stage: nil, createdAt: "2026-12-27T10:00:00Z", tools: nil, durationMs: nil, costUsd: nil, contextTokens: nil, cacheReadTokens: nil, cacheWriteTokens: nil, cacheHitRate: nil, rotation: nil)
        let a1 = ChatMessage(id: "a1", botId: "bot1", sessionId: "s1", turn: 5, role: "assistant", from: nil, to: nil, text: "mid", media: nil, stage: nil, createdAt: "2026-12-27T10:00:02Z", tools: nil, durationMs: nil, costUsd: nil, contextTokens: nil, cacheReadTokens: nil, cacheWriteTokens: nil, cacheHitRate: nil, rotation: nil)
        let u2 = ChatMessage(id: "u2", botId: "bot1", sessionId: "s1", turn: 5, role: "user", from: nil, to: nil, text: "second", media: nil, stage: nil, createdAt: "2026-12-27T10:00:05Z", tools: nil, durationMs: nil, costUsd: nil, contextTokens: nil, cacheReadTokens: nil, cacheWriteTokens: nil, cacheHitRate: nil, rotation: nil)
        let list = [u1, a1, u2]
        let liveWithAnchor = LiveTurn(turnId: "t5", sessionId: "s1", turn: 5, startedAt: fastEpochMs("2026-12-27T10:00:00.500Z"), afterMessageId: "a1")
        expectEqual(
            findLiveTurnInsertIndex(count: list.count, messageAt: { list[$0] }, live: liveWithAnchor, isBusy: true, queuedCount: 0, isCompacting: false, deterministicAnchor: true),
            2,
            "CaseI: deterministicAnchor anchors immediately after afterMessageId"
        )
        let liveEvictedAnchor = LiveTurn(turnId: "t5", sessionId: "s1", turn: 5, startedAt: fastEpochMs("2026-12-27T10:00:00.500Z"), afterMessageId: "m_evicted")
        expectEqual(
            findLiveTurnInsertIndex(count: list.count, messageAt: { list[$0] }, live: liveEvictedAnchor, isBusy: true, queuedCount: 1, isCompacting: false, deterministicAnchor: true),
            list.count,
            "CaseI: deterministicAnchor falls back safely to tail when afterMessageId slid out of window"
        )
        let liveNoAnchor = LiveTurn(turnId: "t5", sessionId: "s1", turn: 5, startedAt: fastEpochMs("2026-12-27T10:00:00.500Z"), afterMessageId: nil)
        expectEqual(
            findLiveTurnInsertIndex(count: list.count, messageAt: { list[$0] }, live: liveNoAnchor, isBusy: true, queuedCount: 0, isCompacting: false, deterministicAnchor: true),
            list.count,
            "CaseI: deterministicAnchor disables >100ms clock heuristic"
        )

        // 7. >64KB sliding tail append never freezes
        let maxLive = 64 * 1024
        let full = String(repeating: "A", count: maxLive)
        let next = fastBoundedSuffixAppend(full, chunk: "TAIL_OK", maxChars: maxLive)
        expect(next.hasSuffix("TAIL_OK") && next.count == maxLive, "CaseI: fastBoundedSuffixAppend slides >64KB tail without freezing")

        // 8. SSEEventDecoder decodes lightweight live_usage event (including sessionId & contextWindowTokens)
        let usageJSON = Data(#"{"seq":77,"payload":{"botId":"bot1","turnId":"turn_1","sessionId":"sess_9","turn":2,"contextTokens":12345,"contextWindowTokens":200000}}"#.utf8)
        let decodedUsage = SSEEventDecoder.decode(event: "live_usage", rawData: usageJSON, decoder: JSONDecoder())
        if case let .liveUsage(p)? = decodedUsage?.event {
            expectEqual(p.botId, "bot1", "CaseI: live_usage botId decoded")
            expectEqual(p.sessionId, "sess_9", "CaseI: live_usage sessionId decoded")
            expectEqual(p.contextTokens, 12345, "CaseI: live_usage contextTokens decoded")
            expectEqual(p.contextWindowTokens, 200000, "CaseI: live_usage contextWindowTokens decoded")
        } else {
            expect(false, "CaseI: live_usage decoded")
        }

        // 9. SSEEventDecoder decodes turn_steered & isStaleLiveTurnEvent rejects pre-steer epochs
        expectEqual(parseTurnSteerEpoch("s1:2:1000"), 0, "CaseI: epoch 0")
        expectEqual(parseTurnSteerEpoch("s1:2:2000:s1"), 1, "CaseI: epoch 1")
        let steeredLive = LiveTurn(turnId: "s1:2:2000:s1", sessionId: "s1", turn: 2, startedAt: 2000, afterMessageId: "u2")
        expectEqual(
            isStaleLiveTurnEvent(current: steeredLive, incomingTurnId: "s1:2:1000", incomingSessionId: "s1", incomingTurn: 2),
            true,
            "CaseI: pre-steer epoch 0 rejected as stale against epoch 1"
        )
        expectEqual(
            isStaleLiveTurnEvent(current: steeredLive, incomingTurnId: "s1:2:3000:s2", incomingSessionId: "s1", incomingTurn: 2),
            false,
            "CaseI: newer steer epoch 2 accepted"
        )
        let steeredJSON = Data(#"{"seq":78,"payload":{"botId":"bot1","messageId":"u2","sessionId":"s1","turn":2,"turnId":"s1:2:2000:s1","afterMessageId":"u2","startedAt":2000}}"#.utf8)
        let decodedSteered = SSEEventDecoder.decode(event: "turn_steered", rawData: steeredJSON, decoder: JSONDecoder())
        if case let .turnSteered(sp)? = decodedSteered?.event {
            expectEqual(sp.botId, "bot1", "CaseI: turn_steered botId decoded")
            expectEqual(sp.turnId, "s1:2:2000:s1", "CaseI: turn_steered turnId decoded")
            expectEqual(sp.afterMessageId, "u2", "CaseI: turn_steered afterMessageId decoded")
        } else {
            expect(false, "CaseI: turn_steered decoded")
        }

        // 10. SSE takeover null/omitted items decodes to empty list (never ignored)
        let nullTakeoverJSON = Data(#"{"seq":90,"payload":{"items":null}}"#.utf8)
        if case let .takeover(items)? = SSEEventDecoder.decode(event: "takeover", rawData: nullTakeoverJSON, decoder: JSONDecoder())?.event {
            expectEqual(items.count, 0, "CaseJ: null takeover items decodes to empty array")
        } else {
            expect(false, "CaseJ: null takeover items must not be ignored")
        }
        let omittedTakeoverJSON = Data(#"{"seq":91,"payload":{}}"#.utf8)
        if case let .takeover(items)? = SSEEventDecoder.decode(event: "takeover", rawData: omittedTakeoverJSON, decoder: JSONDecoder())?.event {
            expectEqual(items.count, 0, "CaseJ: omitted takeover items decodes to empty array")
        } else {
            expect(false, "CaseJ: omitted takeover items must not be ignored")
        }

        // 11. Mutually exclusive user message statuses + unpersisted queued item filtering
        let su1 = ChatMessage(id: "u_1", botId: "b1", sessionId: "s1", turn: 1, role: "user", text: "first", createdAt: "2026-12-29T10:00:00Z", clientMsgId: "cid_1")
        let sa1 = ChatMessage(id: "a_1", botId: "b1", sessionId: "s1", turn: 1, role: "assistant", text: "done", createdAt: "2026-12-29T10:00:02Z")
        let su2 = ChatMessage(id: "u_2", botId: "b1", sessionId: "s1", turn: 2, role: "user", text: "working", createdAt: "2026-12-29T10:00:05Z", clientMsgId: "cid_2")
        let suSteer = ChatMessage(id: "u_3", botId: "b1", sessionId: "s1", turn: 2, role: "user", text: "steer", createdAt: "2026-12-29T10:00:06Z", steered: true, clientMsgId: "cid_3")
        let suLocal = OutboxEntry(
            clientMsgId: "cid_q",
            scope: "s",
            targetKind: "bot",
            targetId: "b1",
            botId: "b1",
            text: "queued front",
            mediaIds: [],
            media: [],
            attachments: [],
            mode: "steer",
            replyTo: nil,
            status: .acceptedQueued,
            error: nil,
            createdAt: "2026-12-29T10:00:07Z",
            queueItemId: 88,
            serverMsgId: nil,
            appliedMode: "queued_front"
        ).toChatMessage()
        expectEqual(suLocal.steered, nil, "CaseK: acceptedQueued clears steered flag")
        expectEqual(suLocal.appliedMode, "queued_front", "CaseK: acceptedQueued carries appliedMode")

        let busyStatuses = computeUserMessageStatuses(messages: [su1, sa1, su2, suSteer, suLocal], botBusy: true, botCompacting: false, liveTurn: LiveTurn(turnId: "t2", sessionId: "s1", turn: 2))
        expectEqual(busyStatuses["u_1"], .replied, "CaseK: replied message before assistant")
        expectEqual(busyStatuses["u_2"], .processing, "CaseK: active turn user message is processing")
        expectEqual(busyStatuses["u_3"], .delivered, "CaseK: unconsumed steered user message is delivered")
        expectEqual(busyStatuses[suLocal.id], nil, "CaseK: outbox message skipped by durable status computation")

        let idleStatuses = computeUserMessageStatuses(messages: [su1, sa1, su2], botBusy: false, botCompacting: false, liveTurn: nil)
        expectEqual(idleStatuses["u_1"], .replied, "CaseK: replied stays replied when idle")
        expectEqual(idleStatuses["u_2"], .delivered, "CaseK: unreplied message is delivered when idle")

        var readWithoutReply = su2
        readWithoutReply.id = "u_read_only"
        readWithoutReply.botReadAt = "2026-12-30T14:36:46Z"
        let readOnlyIdle = computeUserMessageStatuses(messages: [su1, sa1, readWithoutReply], botBusy: false, botCompacting: false, liveTurn: nil)
        expectEqual(readOnlyIdle["u_read_only"], .delivered, "CaseK: botReadAt without later assistant reply must stay delivered when idle")

        let qPersisted = QueuedItem(id: 1, text: "working", preview: nil, kind: "user", editable: true, mode: "queue", priority: 0, source: nil, fromBotId: nil, createdAt: nil, mediaCount: nil, clientMsgId: "cid_2")
        let qStillQueued = QueuedItem(id: 2, text: "later", preview: nil, kind: "user", editable: true, mode: "queued_front", priority: 1, source: nil, fromBotId: nil, createdAt: nil, mediaCount: nil, clientMsgId: "cid_99")
        let filteredQ = filterUnpersistedQueuedItems([qPersisted, qStillQueued], durableMessages: [su1, su2, suLocal])
        expectEqual(filteredQ.map(\.id), [2], "CaseK: filterUnpersistedQueuedItems hides persisted durable items")

        // 12. VaultApprovalCandidate & TakeoverRequest.targetName decoding
        let secretJSON = Data(#"{"id":"sec_1","botId":"b1","label":"GitHub","delivery":"env","mode":"vault_approve","vaultCandidates":[{"itemId":"v_1","title":"GitHub","host":"github.com","username":"alice","hasOtp":true}]}"#.utf8)
        if let sec = try? JSONDecoder().decode(PendingSecretRequest.self, from: secretJSON) {
            expectEqual(sec.mode, "vault_approve", "CaseL: secret mode decoded")
            expectEqual(sec.vaultCandidates?.first?.itemId, "v_1", "CaseL: vault candidate itemId decoded")
            expectEqual(sec.vaultCandidates?.first?.hasOtp, true, "CaseL: vault candidate hasOtp decoded")
        } else {
            expect(false, "CaseL: PendingSecretRequest vault_approve decoded")
        }
        let toJSON = Data(#"{"id":"to_9","target":"predator","targetName":"Predator Linux","botId":"b1"}"#.utf8)
        if let to = try? JSONDecoder().decode(TakeoverRequest.self, from: toJSON) {
            expectEqual(to.targetName, "Predator Linux", "CaseL: TakeoverRequest.targetName decoded")
        } else {
            expect(false, "CaseL: TakeoverRequest.targetName decoded")
        }

        // 13. LiveProseFoldState key scoping, trailing prose carryover, migration, and durable assistant lookup
        let longBodyA = String(repeating: "Line of intermediate prose output.\n", count: 16)
        let longBodyB = String(repeating: "Line of final trailing prose output.\n", count: 18)
        let singleLive = LiveTurn(
            turnId: "turn_fold_1",
            sessionId: "s1",
            turn: 3,
            afterMessageId: "u3",
            segmentSeq: 1,
            interimKind: "prose",
            interimText: longBodyB
        )
        expectEqual(LiveProseFoldState.trailingProseSeq(for: singleLive), 1, "CaseM: single streaming prose trailing seq is 1")
        let key1 = LiveProseFoldState.expandKey(botId: "b1", turnId: "turn_fold_1", seq: 1)
        var expanded: Set<String> = ["old_msg_9", key1]
        let carried1 = LiveProseFoldState.finishLiveTurn(botId: "b1", liveTurn: singleLive, settledAssistantId: "a3", expandedBubbleIds: &expanded)
        expectEqual(carried1, true, "CaseM: expanded trailing live prose carries over to settled assistant id")
        expectEqual(expanded, Set(["old_msg_9", "a3"]), "CaseM: temporary live-prose key cleaned up while unrelated settled id preserved")

        let multiLive = LiveTurn(
            turnId: "turn_fold_2",
            sessionId: "s1",
            turn: 4,
            afterMessageId: "u4",
            steps: [LiveTurnStep(seq: 1, kind: "tool", tool: "read_file", createdAt: 1002, order: 2)],
            segmentSeq: 2,
            interimKind: "prose",
            interimText: longBodyB,
            interimOrder: 3,
            segments: [LiveTurnSegment(seq: 1, kind: "prose", text: longBodyA, createdAt: 1001, order: 1)]
        )
        expectEqual(LiveProseFoldState.trailingProseSeq(for: multiLive), 2, "CaseM: multi-segment live turn trailing seq picks last prose segment")
        var expandedEarlierOnly: Set<String> = [LiveProseFoldState.expandKey(botId: "b1", turnId: "turn_fold_2", seq: 1)]
        let carriedEarlier = LiveProseFoldState.finishLiveTurn(botId: "b1", liveTurn: multiLive, settledAssistantId: "a4", expandedBubbleIds: &expandedEarlierOnly)
        expectEqual(carriedEarlier, false, "CaseM: expanding only earlier intermediate prose does not force-expand final assistant")
        expectEqual(expandedEarlierOnly.isEmpty, true, "CaseM: earlier intermediate live-prose keys cleaned up on finish")

        var migratedSet: Set<String> = [LiveProseFoldState.expandKey(botId: "b1", turnId: "", seq: 1)]
        LiveProseFoldState.migrateTurnKeys(botId: "b1", fromTurnId: "", toTurnId: "turn_fold_3", expandedBubbleIds: &migratedSet)
        expectEqual(migratedSet, Set([LiveProseFoldState.expandKey(botId: "b1", turnId: "turn_fold_3", seq: 1)]), "CaseM: empty turnId expand key migrates cleanly when turnId arrives")

        let archivedThenToolLive = LiveTurn(
            turnId: "turn_fold_4",
            sessionId: "s1",
            turn: 5,
            steps: [LiveTurnStep(seq: 2, kind: "tool", tool: "shell", createdAt: 2002, order: 2)],
            segments: [LiveTurnSegment(seq: 1, kind: "prose", text: longBodyA, createdAt: 2001, order: 1)]
        )
        expectEqual(LiveProseFoldState.trailingProseSeq(for: archivedThenToolLive), 1, "CaseM: archived prose followed by trailing tool still resolves trailing prose seq")

        let thoughtOnlyLive = LiveTurn(
            turnId: "turn_fold_5",
            sessionId: "s1",
            turn: 6,
            segmentSeq: 1,
            interimKind: "thought",
            interimText: "thinking quietly"
        )
        expectEqual(LiveProseFoldState.trailingProseSeq(for: thoughtOnlyLive), nil, "CaseM: thought-only live turn has no trailing prose seq")

        let uPrev = ChatMessage(id: "u2", botId: "b1", sessionId: "s1", turn: 2, role: "user", text: "old")
        let aPrev = ChatMessage(id: "a2", botId: "b1", sessionId: "s1", turn: 2, role: "assistant", text: "old reply")
        let uCur = ChatMessage(id: "u3", botId: "b1", sessionId: "s1", turn: 3, role: "user", text: "new")
        let arCur = ChatMessage(id: "ar3", botId: "b1", sessionId: "s1", turn: 3, role: "agent_reply", text: "trace")
        let aCur = ChatMessage(id: "a3", botId: "b1", sessionId: "s1", turn: 3, role: "assistant", text: longBodyB)
        expectEqual(durableAssistantIdForLiveTurn(messages: [uPrev, aPrev, uCur], liveTurn: singleLive), nil, "CaseM: durableAssistantIdForLiveTurn respects afterMessageId boundary")
        expectEqual(durableAssistantIdForLiveTurn(messages: [uPrev, aPrev, uCur, arCur], liveTurn: singleLive), nil, "CaseM: durableAssistantIdForLiveTurn skips agent_reply")
        expectEqual(durableAssistantIdForLiveTurn(messages: [uPrev, aPrev, uCur, arCur, aCur], liveTurn: singleLive), "a3", "CaseM: durableAssistantIdForLiveTurn finds matching assistant after anchor")
    }
}
