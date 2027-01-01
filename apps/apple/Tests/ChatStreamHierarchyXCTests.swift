import Foundation
import XCTest
@testable import Pebble

final class ChatStreamHierarchyXCTests: XCTestCase {
    func testSpacingTierConstantsAndCardMetrics() {
        XCTAssertEqual(ChatSpacingTier.tight.points, 6)
        XCTAssertEqual(ChatSpacingTier.normal.points, 12)
        XCTAssertEqual(ChatSpacingTier.turn.points, 22)

        XCTAssertEqual(ChatStreamMetrics.l1MaxWidth, 600)
        XCTAssertEqual(ChatStreamMetrics.l3MaxWidth, 460)
        XCTAssertEqual(ChatStreamMetrics.l3CornerRadius, 14)
        XCTAssertEqual(ChatStreamMetrics.l4MaxWidth, 480)
        XCTAssertEqual(ChatStreamMetrics.l4CornerRadius, 16)
    }

    func testForgeReferenceTimelineMatches6_12_22Rhythm() {
        let pendingConfirm = ChatCard(id: "card_confirm", kind: "confirm", title: "Merge to main?", status: "pending")
        let msgs: [ChatMessage] = [
            // 0: User L2
            ChatMessage(id: "m1", botId: "forge", sessionId: "s1", turn: 1, role: "user", text: "Check fold bug", createdAt: "2026-12-31T10:00:00Z"),
            // 1: Tool history L1 (after user -> 22pt turn; distinct turn from m4 so shouldDisplayAgentReply keeps it visible)
            ChatMessage(id: "m2", botId: "forge", sessionId: "s1", turn: 1, role: "agent_reply", text: "Checked", createdAt: "2026-12-31T10:00:05Z", tools: ["rg", "git"]),
            // 2: Completed subtask L1 (after tool history -> 6pt tight)
            ChatMessage(id: "m3", botId: "forge", sessionId: "s1", turn: 2, role: "stage", text: "", stage: StageRef(kind: "task", title: "Audit fold bug", taskId: "tsk_1"), createdAt: "2026-12-31T10:00:10Z"),
            // 3: Bot bubble 1 L2 (after subtask -> 12pt normal)
            ChatMessage(id: "m4", botId: "forge", sessionId: "s1", turn: 2, role: "assistant", text: "Dispatched task", createdAt: "2026-12-31T10:00:20Z"),
            // 4: Cross-bot collab 1 L1 (after bot bubble -> 22pt turn)
            ChatMessage(id: "m5", botId: "forge", sessionId: "s1", turn: 3, role: "bot_out", from: "bot:forge", to: "bot:prism", text: "Receipt 1", createdAt: "2026-12-31T10:00:30Z"),
            // 5: Bot bubble 2 L2 (after collab -> 12pt normal)
            ChatMessage(id: "m6", botId: "forge", sessionId: "s1", turn: 3, role: "assistant", text: "Merged collab fix", createdAt: "2026-12-31T10:00:40Z"),
            // 6: Cross-bot collab 2 L1 (after bot bubble -> 22pt turn)
            ChatMessage(id: "m7", botId: "forge", sessionId: "s1", turn: 4, role: "bot_in", from: "bot:prism", to: "bot:forge", text: "Receipt 2", createdAt: "2026-12-31T10:00:50Z"),
            // 7: Active Ripple L3 (after collab -> 6pt tight)
            ChatMessage(id: "m8", botId: "forge", sessionId: "s1", turn: 4, role: "stage", text: "", stage: StageRef(kind: "ripple", title: "Fix 3 clients", rippleId: "rpl_1"), createdAt: "2026-12-31T10:00:55Z"),
            // 8: Bot bubble 3 L2 (after ripple -> 12pt normal)
            ChatMessage(id: "m9", botId: "forge", sessionId: "s1", turn: 4, role: "assistant", text: "Root cause found", createdAt: "2026-12-31T10:01:05Z"),
            // 9: Active Subtask L3 (after bot bubble -> 12pt normal)
            ChatMessage(id: "m10", botId: "forge", sessionId: "s1", turn: 4, role: "stage", text: "", stage: StageRef(kind: "task", title: "Monitor CI", taskId: "tsk_2"), createdAt: "2026-12-31T10:01:10Z"),
            // 10: User 2 L2 (after bot subtask -> 22pt turn)
            ChatMessage(id: "m11", botId: "forge", sessionId: "s1", turn: 5, role: "user", text: "Prepare TestFlight", createdAt: "2026-12-31T10:01:20Z"),
            // 11: Pending Decision Card L4 (after user -> 22pt turn)
            ChatMessage(id: "m12", botId: "forge", sessionId: "s1", turn: 5, role: "card", text: "", card: pendingConfirm, createdAt: "2026-12-31T10:01:25Z"),
            // 12: Stage jump L3 (after decision card -> 12pt normal)
            ChatMessage(id: "m13", botId: "forge", sessionId: "s1", turn: 5, role: "stage", text: "", stage: StageRef(kind: "terminal", title: "Build logs", terminalId: "term_1"), createdAt: "2026-12-31T10:01:30Z"),
        ]

        let built = buildTimelineEntries(from: msgs)
        let rows = HubDerivedCacheStore.buildRows(from: built.entries)
        XCTAssertEqual(rows.count, 13)
        XCTAssertTrue(rows[0].isFirstRow)
        XCTAssertEqual(rows[1].spacingBefore, .turn)
        XCTAssertEqual(rows[2].spacingBefore, .tight)
        XCTAssertEqual(rows[3].spacingBefore, .normal)
        XCTAssertEqual(rows[4].spacingBefore, .turn)
        XCTAssertEqual(rows[5].spacingBefore, .normal)
        XCTAssertEqual(rows[6].spacingBefore, .turn)
        XCTAssertEqual(rows[7].spacingBefore, .tight)
        XCTAssertEqual(rows[8].spacingBefore, .normal)
        XCTAssertEqual(rows[9].spacingBefore, .normal)
        XCTAssertEqual(rows[10].spacingBefore, .turn)
        XCTAssertEqual(rows[11].spacingBefore, .turn)
        XCTAssertEqual(rows[12].spacingBefore, .normal)
    }

    func testConsecutiveBubblesAndBoundariesSpacing() {
        let msgs: [ChatMessage] = [
            ChatMessage(id: "u1", botId: "forge", sessionId: "s1", turn: 1, role: "user", text: "One", createdAt: "2026-12-31T10:00:00Z"),
            ChatMessage(id: "u2", botId: "forge", sessionId: "s1", turn: 1, role: "user", text: "Two", createdAt: "2026-12-31T10:00:05Z"),
            ChatMessage(id: "a1", botId: "forge", sessionId: "s1", turn: 1, role: "assistant", text: "Reply 1", createdAt: "2026-12-31T10:00:10Z"),
            ChatMessage(id: "a2", botId: "forge", sessionId: "s1", turn: 1, role: "assistant", text: "Reply 1b", createdAt: "2026-12-31T10:00:12Z"),
            ChatMessage(id: "a3", botId: "forge", sessionId: "s1", turn: 2, role: "assistant", text: "Autonomous turn 2", createdAt: "2026-12-31T10:00:20Z"),
            ChatMessage(id: "rot", botId: "forge", role: "context_rotation", text: "", createdAt: "2026-12-31T10:00:30Z", rotation: ContextRotationRecord(id: "rot_1", botId: "forge", reason: "ttl", createdAt: "2026-12-31T10:00:30Z")),
            ChatMessage(id: "a4", botId: "forge", sessionId: "s2", turn: 1, role: "assistant", text: "Fresh session", createdAt: "2026-12-31T10:00:35Z"),
        ]

        let built = buildTimelineEntries(from: msgs)
        let rows = HubDerivedCacheStore.buildRows(from: built.entries)
        XCTAssertEqual(rows.count, 7)
        XCTAssertEqual(rows[1].spacingBefore, .tight)   // user -> user
        XCTAssertEqual(rows[2].spacingBefore, .turn)    // user -> assistant
        XCTAssertEqual(rows[3].spacingBefore, .tight)   // assistant -> assistant (same turn)
        XCTAssertEqual(rows[4].spacingBefore, .turn)    // assistant -> assistant (distinct turn)
        XCTAssertEqual(rows[5].spacingBefore, .turn)    // assistant -> context rotation
        XCTAssertEqual(rows[6].spacingBefore, .normal)  // context rotation -> assistant
    }

    func testCardTierDemotionTransitions() {
        // Sub-bot task: active -> L3, terminal (without pendingSummary) -> L1
        XCTAssertEqual(ChatCardTierResolver.subBotTaskTier(status: "running", pendingSummary: false), .l3ActiveCard)
        XCTAssertEqual(ChatCardTierResolver.subBotTaskTier(status: "queued", pendingSummary: false), .l3ActiveCard)
        XCTAssertEqual(ChatCardTierResolver.subBotTaskTier(status: "waiting_approval", pendingSummary: false), .l3ActiveCard)
        XCTAssertEqual(ChatCardTierResolver.subBotTaskTier(status: "waiting_takeover", pendingSummary: false), .l3ActiveCard)
        XCTAssertEqual(ChatCardTierResolver.subBotTaskTier(status: "completed", pendingSummary: true), .l3ActiveCard)
        XCTAssertEqual(ChatCardTierResolver.subBotTaskTier(status: "completed", pendingSummary: false), .l1LightRow)
        XCTAssertEqual(ChatCardTierResolver.subBotTaskTier(status: "failed", pendingSummary: false), .l1LightRow)
        XCTAssertEqual(ChatCardTierResolver.subBotTaskTier(status: "cancelled", pendingSummary: false), .l1LightRow)

        // Ripple: active -> L3, settled -> L1
        XCTAssertEqual(ChatCardTierResolver.rippleTier(isActive: true), .l3ActiveCard)
        XCTAssertEqual(ChatCardTierResolver.rippleTier(isActive: false), .l1LightRow)

        // Next steps: active -> L3, selected -> L1
        XCTAssertEqual(ChatCardTierResolver.nextStepTier(isSelected: false), .l3ActiveCard)
        XCTAssertEqual(ChatCardTierResolver.nextStepTier(isSelected: true), .l1LightRow)

        // ActionCard: pending/interactive -> L4, terminal/receipt -> L1
        let pendingConfirm = ChatCard(id: "c1", kind: "confirm", title: "Deploy?", status: "pending")
        let confirmedCard = ChatCard(id: "c2", kind: "confirm", title: "Deploy?", status: "confirmed")
        let dismissedCard = ChatCard(id: "c3", kind: "settings", title: "Model", status: "dismissed")
        let vaultAuto = ChatCard(id: "c4", kind: "secret_receipt", code: "vault_auto_reused", title: "GitHub", status: "confirmed")
        let secretReceipt = ChatCard(id: "c5", kind: "secret_receipt", title: "API Key", status: "pending")
        let pendingTakeover = ChatCard(id: "c6", kind: "confirm", code: "takeover_progress", title: "Takeover", status: "pending")
        let resolvedTakeover = ChatCard(id: "c7", kind: "confirm", code: "takeover_progress", title: "Takeover", status: "resolved")
        let resolvedTakeoverByAction = ChatCard(id: "c7b", kind: "confirm", code: "takeover_progress", title: "Takeover", status: "pending", resolvedActionId: "resolved")
        let pendingStall = ChatCard(id: "c8", kind: "confirm", code: "task_stalled", title: "Stalled", status: "pending")
        let dismissedStall = ChatCard(id: "c9", kind: "confirm", code: "task_stalled", title: "Stalled", status: "dismissed")

        XCTAssertEqual(ChatCardTierResolver.actionCardTier(pendingConfirm), .l4DecisionCard)
        XCTAssertEqual(ChatCardTierResolver.actionCardTier(confirmedCard), .l1LightRow)
        XCTAssertEqual(ChatCardTierResolver.actionCardTier(dismissedCard), .l1LightRow)
        XCTAssertEqual(ChatCardTierResolver.actionCardTier(vaultAuto), .l1LightRow)
        XCTAssertEqual(ChatCardTierResolver.actionCardTier(secretReceipt), .l1LightRow)
        XCTAssertEqual(ChatCardTierResolver.actionCardTier(pendingTakeover), .l4DecisionCard)
        XCTAssertEqual(ChatCardTierResolver.actionCardTier(resolvedTakeover), .l1LightRow)
        XCTAssertEqual(ChatCardTierResolver.actionCardTier(resolvedTakeoverByAction), .l1LightRow)
        XCTAssertEqual(ChatCardTierResolver.actionCardTier(pendingStall), .l4DecisionCard)
        XCTAssertEqual(ChatCardTierResolver.actionCardTier(dismissedStall), .l1LightRow)
    }

    func testAnchoredOverlayAndLiveTurnSpacing() {
        let taskOverlay = TimelineAnchoredOverlay.task(BotTask(id: "t1", botId: "forge", kind: "worker", prompt: "Work", status: "running"))
        let approvalOverlay = TimelineAnchoredOverlay.approval(PendingApproval(id: "a1", botId: "forge", botName: nil, toolName: "bash"))
        let questionOverlay = TimelineAnchoredOverlay.question(PendingQuestion(id: "q1", botId: "forge", botName: nil, fields: []))
        let secretOverlay = TimelineAnchoredOverlay.secret(PendingSecretRequest(id: "s1", botId: "forge", botName: nil, label: "Token", delivery: "env"))

        // After user bubble -> always 22pt turn break
        XCTAssertEqual(ChatTimelineSpacingLogic.spacingBeforeOverlay(taskOverlay, previousBlock: .userBubble), .turn)
        XCTAssertEqual(ChatTimelineSpacingLogic.spacingBeforeOverlay(approvalOverlay, previousBlock: .userBubble), .turn)
        XCTAssertEqual(ChatTimelineSpacingLogic.spacingBeforeOverlay(questionOverlay, previousBlock: .userBubble), .turn)
        XCTAssertEqual(ChatTimelineSpacingLogic.spacingBeforeOverlay(secretOverlay, previousBlock: .userBubble), .turn)

        // Consecutive live task overlays -> 6pt tight
        XCTAssertEqual(ChatTimelineSpacingLogic.spacingBeforeOverlay(taskOverlay, previousBlock: .botAuxiliary), .tight)
        // Live task after bot bubble -> 12pt normal
        XCTAssertEqual(ChatTimelineSpacingLogic.spacingBeforeOverlay(taskOverlay, previousBlock: .botBubble), .normal)
        // Decision overlays after bot bubble / auxiliary / decision -> 12pt normal
        XCTAssertEqual(ChatTimelineSpacingLogic.spacingBeforeOverlay(approvalOverlay, previousBlock: .botBubble), .normal)
        XCTAssertEqual(ChatTimelineSpacingLogic.spacingBeforeOverlay(questionOverlay, previousBlock: .botAuxiliary), .normal)
        XCTAssertEqual(ChatTimelineSpacingLogic.spacingBeforeOverlay(secretOverlay, previousBlock: .botDecisionCard), .normal)

        // Live turn section spacing
        let userEntry = CachedTimelineEntry.message(ChatMessage(id: "u1", botId: "forge", role: "user", text: "Hi", createdAt: "2026-12-31T10:00:00Z"))
        let botEntry = CachedTimelineEntry.message(ChatMessage(id: "a1", botId: "forge", role: "assistant", text: "Hello", createdAt: "2026-12-31T10:00:05Z"))
        XCTAssertEqual(ChatTimelineSpacingLogic.spacingBeforeLiveTurn(previous: userEntry), .turn)
        XCTAssertEqual(ChatTimelineSpacingLogic.spacingBeforeLiveTurn(previous: botEntry), .normal)
    }

    func testIncrementalAppendPreservesSpacingBefore() {
        let m1 = ChatMessage(id: "u1", botId: "forge", sessionId: "s1", turn: 1, role: "user", text: "Hi", createdAt: "2026-12-31T10:00:00Z")
        let m2 = ChatMessage(id: "a1", botId: "forge", sessionId: "s1", turn: 1, role: "assistant", text: "Hello", createdAt: "2026-12-31T10:00:05Z")
        let m3 = ChatMessage(id: "s1", botId: "forge", sessionId: "s1", turn: 1, role: "stage", text: "", stage: StageRef(kind: "task", title: "Task", taskId: "tsk_1"), createdAt: "2026-12-31T10:00:10Z")

        let initialBuilt = buildTimelineEntries(from: [m1, m2])
        let initialKey = HubTimelineCacheKey(
            count: 2,
            firstId: m1.id,
            lastId: m2.id,
            lastBodyCount: m2.body.utf8.count,
            lastRole: m2.role,
            lastToolsCount: 0,
            updateSeq: 1,
            showContextStats: false,
            lang: "en",
            minuteBucket: 100
        )
        var snap = HubTimelineSnapshot(
            key: initialKey,
            entries: initialBuilt.entries,
            rows: HubDerivedCacheStore.buildRows(from: initialBuilt.entries),
            stageTaskIds: initialBuilt.stageTaskIds,
            entryIdByMessageId: initialBuilt.entryIdByMessageId,
            latestTurnMsgId: initialBuilt.latestTurnMsgId,
            lastCollabEntryIdByPeer: initialBuilt.lastCollabEntryIdByPeer
        )

        let nextKey = HubTimelineCacheKey(
            count: 3,
            firstId: m1.id,
            lastId: m3.id,
            lastBodyCount: m3.body.utf8.count,
            lastRole: m3.role,
            lastToolsCount: 0,
            updateSeq: 1,
            showContextStats: false,
            lang: "en",
            minuteBucket: 100
        )
        let applied = HubDerivedCacheStore.tryIncrementalUpdateInPlace(
            previous: &snap,
            list: [m1, m2, m3],
            newKey: nextKey,
            lastMsgUpdatedVer: 0
        )
        XCTAssertTrue(applied)
        XCTAssertEqual(snap.rows.count, 3)
        XCTAssertEqual(snap.rows[2].spacingBefore, .normal)
        XCTAssertFalse(snap.rows[2].isFirstRow)
    }

    func testWorkspacePanelMetricsBaselineAlignment() {
        XCTAssertEqual(WorkspacePanelMetrics.outerHorizontalPadding, 16)
        XCTAssertEqual(WorkspacePanelMetrics.cardHorizontalPadding, 16)
        XCTAssertEqual(WorkspacePanelMetrics.cardCornerRadius, 20)
        XCTAssertEqual(
            WorkspacePanelMetrics.rowHoverInset + WorkspacePanelMetrics.rowInnerHorizontalPadding,
            WorkspacePanelMetrics.cardHorizontalPadding
        )
    }
}
