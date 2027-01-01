import Foundation
import XCTest
@testable import Pebble

final class BackgroundActivityFoldXCTests: XCTestCase {
    private func enTranslate(_ key: String, _ vars: [String: Any]) -> String {
        let templates: [String: String] = [
            "chatBgActivityTitle": "Background activity",
            "chatBgActivityRunning": "{count} running",
            "chatBgActivityCrossBot": "{count} cross-bot",
            "chatBgActivityCompleted": "{count} completed",
            "chatBgActivityCancelled": "{count} cancelled",
            "chatBgActivityFailed": "{count} failed"
        ]
        var result = templates[key] ?? key
        for (k, v) in vars {
            result = result.replacingOccurrences(of: "{\(k)}", with: "\(v)")
        }
        return result
    }

    private func zhTranslate(_ key: String, _ vars: [String: Any]) -> String {
        let templates: [String: String] = [
            "chatBgActivityTitle": "后台动态",
            "chatBgActivityRunning": "{count} 运行中",
            "chatBgActivityCrossBot": "{count} 跨 Bot",
            "chatBgActivityCompleted": "{count} 已完成",
            "chatBgActivityCancelled": "{count} 已取消",
            "chatBgActivityFailed": "{count} 失败"
        ]
        var result = templates[key] ?? key
        for (k, v) in vars {
            result = result.replacingOccurrences(of: "{\(k)}", with: "\(v)")
        }
        return result
    }

    func testSingleBackgroundItemIsNeverPacked() {
        let msgs: [ChatMessage] = [
            ChatMessage(id: "u1", botId: "forge", role: "user", text: "Check build", createdAt: "2026-12-31T10:00:00Z"),
            ChatMessage(id: "s1", botId: "forge", role: "stage", text: "", stage: StageRef(kind: "task", title: "Build iOS", taskId: "tsk_1"), createdAt: "2026-12-31T10:00:05Z"),
            ChatMessage(id: "a1", botId: "forge", role: "assistant", text: "Done", createdAt: "2026-12-31T10:00:20Z"),
            ChatMessage(id: "c1", botId: "forge", role: "bot_out", from: "bot:forge", to: "bot:prism", text: "Sync note", createdAt: "2026-12-31T10:00:30Z"),
            ChatMessage(id: "c2", botId: "forge", role: "bot_in", from: "bot:prism", to: "bot:forge", text: "Ack", createdAt: "2026-12-31T10:00:35Z"),
            ChatMessage(id: "a2", botId: "forge", role: "assistant", text: "Confirmed with Prism", createdAt: "2026-12-31T10:00:45Z"),
            ChatMessage(id: "s2", botId: "forge", role: "stage", text: "", stage: StageRef(kind: "task", title: "Cancelled task", taskId: "tsk_cancel"), createdAt: "2026-12-31T10:00:50Z")
        ]
        let tasksById: [String: BotTask] = [
            "tsk_1": BotTask(id: "tsk_1", botId: "forge", kind: "worker", prompt: "Build", status: "running"),
            "tsk_cancel": BotTask(id: "tsk_cancel", botId: "forge", kind: "worker", prompt: "Old", status: "cancelled")
        ]

        let built = buildTimelineEntries(from: msgs)
        let rows = HubDerivedCacheStore.buildRows(from: built.entries)
        let res = BackgroundActivityGrouper.buildStreamSegments(
            rows: rows,
            overlayByRowId: [:],
            trailingOverlays: [],
            botId: "forge",
            showTools: true,
            showSubagents: true,
            unreadDividerEntryId: nil,
            collabStatus: { _, _, _ in .completed },
            taskLookup: { tid, _ in tasksById[tid] },
            rippleLookup: { _, _ in nil }
        )

        XCTAssertEqual(res.segments.count, 6)
        for seg in res.segments {
            if case .bundle = seg {
                XCTFail("Single background item between prose bubbles must never be packed into a bundle")
            }
        }
    }

    func testMixedTwoOrMoreBackgroundItemsPackIntoSingleRowWithFailureHighlight() {
        let msgs: [ChatMessage] = [
            ChatMessage(id: "u1", botId: "forge", role: "user", text: "Ship Wave 1", createdAt: "2026-12-31T10:00:00Z"),
            ChatMessage(id: "t_run", botId: "forge", role: "stage", text: "", stage: StageRef(kind: "task", title: "Apple build", taskId: "tsk_run"), createdAt: "2026-12-31T10:00:05Z"),
            ChatMessage(id: "c_bob", botId: "forge", role: "bot_out", from: "bot:forge", to: "bot:bob", text: "Check API", createdAt: "2026-12-31T10:00:10Z"),
            ChatMessage(id: "t_can", botId: "forge", role: "stage", text: "", stage: StageRef(kind: "task", title: "Stale job", taskId: "tsk_can"), createdAt: "2026-12-31T10:00:15Z"),
            ChatMessage(id: "t_fail", botId: "forge", role: "stage", text: "", stage: StageRef(kind: "task", title: "Android lint", taskId: "tsk_fail"), createdAt: "2026-12-31T10:00:20Z"),
            ChatMessage(id: "r_act", botId: "forge", role: "stage", text: "", stage: StageRef(kind: "ripple", title: "Sync ripple", rippleId: "rpl_1"), createdAt: "2026-12-31T10:00:25Z"),
            ChatMessage(id: "a1", botId: "forge", role: "assistant", text: "Summary ready", createdAt: "2026-12-31T10:01:00Z")
        ]
        let tasksById: [String: BotTask] = [
            "tsk_run": BotTask(id: "tsk_run", botId: "forge", kind: "worker", prompt: "Build", status: "running"),
            "tsk_can": BotTask(id: "tsk_can", botId: "forge", kind: "worker", prompt: "Stale", status: "cancelled"),
            "tsk_fail": BotTask(id: "tsk_fail", botId: "forge", kind: "worker", prompt: "Lint", status: "failed")
        ]
        let ripplesById: [String: Ripple] = [
            "rpl_1": Ripple(id: "rpl_1", botId: "forge", title: "Sync ripple", status: "active")
        ]

        let built = buildTimelineEntries(from: msgs)
        let rows = HubDerivedCacheStore.buildRows(from: built.entries)
        let res = BackgroundActivityGrouper.buildStreamSegments(
            rows: rows,
            overlayByRowId: [:],
            trailingOverlays: [],
            botId: "forge",
            showTools: true,
            showSubagents: true,
            unreadDividerEntryId: nil,
            collabStatus: { _, _, _ in .completed },
            taskLookup: { tid, _ in tasksById[tid] },
            rippleLookup: { rid, _ in ripplesById[rid] }
        )

        XCTAssertEqual(res.segments.count, 3)
        guard case let .bundle(bundle) = res.segments[1] else {
            return XCTFail("Expected middle segment to be a packed background activity bundle")
        }
        XCTAssertEqual(bundle.id, "bg_activity_task:tsk_run")
        XCTAssertEqual(bundle.anchorKey, "task:tsk_run")
        XCTAssertEqual(bundle.items.count, 5)
        XCTAssertEqual(bundle.summary.totalCount, 5)
        XCTAssertEqual(bundle.summary.runningCount, 2) // tsk_run + active rpl_1
        XCTAssertEqual(bundle.summary.crossBotCount, 1)
        XCTAssertEqual(bundle.summary.cancelledCount, 1)
        XCTAssertEqual(bundle.summary.failedCount, 1)
        XCTAssertEqual(bundle.summary.completedCount, 0)
        XCTAssertTrue(bundle.summary.hasRunning)
        XCTAssertTrue(bundle.summary.hasFailure)

        let enDisplay = BackgroundActivityGrouper.formatSummary(bundle.summary, translate: enTranslate)
        XCTAssertEqual(enDisplay.title, "Background activity")
        XCTAssertEqual(enDisplay.neutralParts, ["2 running", "1 cross-bot", "1 cancelled"])
        XCTAssertEqual(enDisplay.failedPart, "1 failed")
        XCTAssertTrue(enDisplay.hasFailure)

        let zhDisplay = BackgroundActivityGrouper.formatSummary(bundle.summary, translate: zhTranslate)
        XCTAssertEqual(zhDisplay.title, "后台动态")
        XCTAssertEqual(zhDisplay.neutralParts, ["2 运行中", "1 跨 Bot", "1 已取消"])
        XCTAssertEqual(zhDisplay.failedPart, "1 失败")
        XCTAssertTrue(zhDisplay.hasFailure)

        // Search jump helper locates the bundle for any contained row ID.
        XCTAssertEqual(BackgroundActivityGrouper.bundleId(containingItemId: "t_fail", in: res.segments), bundle.id)
        XCTAssertEqual(BackgroundActivityGrouper.bundleId(containingItemId: "collab_c_bob", in: res.segments), bundle.id)
        XCTAssertNil(BackgroundActivityGrouper.bundleId(containingItemId: "u1", in: res.segments))
    }

    func testPromptReferenceSummaryFormatting2Running3CrossBot1Failed() {
        let descriptors: [BackgroundActivityDescriptor] = [
            BackgroundActivityDescriptor(stableKey: "task:t1", kind: .task, state: .running),
            BackgroundActivityDescriptor(stableKey: "task:t2", kind: .task, state: .running),
            BackgroundActivityDescriptor(stableKey: "collab_c1", kind: .collab, state: .completed),
            BackgroundActivityDescriptor(stableKey: "collab_c2", kind: .collab, state: .completed),
            BackgroundActivityDescriptor(stableKey: "collab_c3", kind: .collab, state: .completed),
            BackgroundActivityDescriptor(stableKey: "task:t3", kind: .task, state: .failed)
        ]
        let summary = BackgroundActivityGrouper.summarize(descriptors)
        XCTAssertEqual(summary.runningCount, 2)
        XCTAssertEqual(summary.crossBotCount, 3)
        XCTAssertEqual(summary.failedCount, 1)
        XCTAssertEqual(summary.completedCount, 0)
        XCTAssertEqual(summary.cancelledCount, 0)
        XCTAssertTrue(summary.hasFailure)

        let en = BackgroundActivityGrouper.formatSummary(summary, translate: enTranslate)
        XCTAssertEqual("\(en.title) · \(en.neutralLine) · \(en.failedPart ?? "")", "Background activity · 2 running · 3 cross-bot · 1 failed")

        let zh = BackgroundActivityGrouper.formatSummary(summary, translate: zhTranslate)
        XCTAssertEqual("\(zh.title) · \(zh.neutralLine) · \(zh.failedPart ?? "")", "后台动态 · 2 运行中 · 3 跨 Bot · 1 失败")
    }

    func testProseBubblesAndDecisionCardsSplitBundlesAndTrailingStreamPacks() {
        let confirmCard = ChatCard(id: "card_1", kind: "confirm", title: "Deploy?", status: "pending")
        let msgs: [ChatMessage] = [
            ChatMessage(id: "u1", botId: "forge", role: "user", text: "Start", createdAt: "2026-12-31T10:00:00Z"),
            ChatMessage(id: "s1", botId: "forge", role: "stage", text: "", stage: StageRef(kind: "task", title: "Job 1", taskId: "t1"), createdAt: "2026-12-31T10:00:05Z"),
            ChatMessage(id: "s2", botId: "forge", role: "stage", text: "", stage: StageRef(kind: "task", title: "Job 2", taskId: "t2"), createdAt: "2026-12-31T10:00:10Z"),
            ChatMessage(id: "a1", botId: "forge", role: "assistant", text: "Halfway done", createdAt: "2026-12-31T10:00:20Z"),
            ChatMessage(id: "s3", botId: "forge", role: "stage", text: "", stage: StageRef(kind: "task", title: "Job 3", taskId: "t3"), createdAt: "2026-12-31T10:00:25Z"),
            ChatMessage(id: "card1", botId: "forge", role: "card", text: "", card: confirmCard, createdAt: "2026-12-31T10:00:30Z"),
            ChatMessage(id: "s4", botId: "forge", role: "stage", text: "", stage: StageRef(kind: "task", title: "Job 4", taskId: "t4"), createdAt: "2026-12-31T10:00:35Z")
        ]
        let trailingLive = BotTask(id: "t5", botId: "forge", kind: "worker", prompt: "Tail job", status: "running")

        let built = buildTimelineEntries(from: msgs)
        let rows = HubDerivedCacheStore.buildRows(from: built.entries)
        let res = BackgroundActivityGrouper.buildStreamSegments(
            rows: rows,
            overlayByRowId: [:],
            trailingOverlays: [.task(trailingLive)],
            botId: "forge",
            showTools: true,
            showSubagents: true,
            unreadDividerEntryId: nil,
            collabStatus: { _, _, _ in .completed },
            taskLookup: { _, _ in nil },
            rippleLookup: { _, _ in nil }
        )

        // Expected: [u1, bundle(s1,s2), a1, single(s3), single(card1), bundle(s4, trailing t5)]
        XCTAssertEqual(res.segments.count, 6)
        guard case let .bundle(firstBundle) = res.segments[1] else {
            return XCTFail("Expected first bundle between u1 and a1")
        }
        XCTAssertEqual(firstBundle.items.map(\.id), ["s1", "s2"])
        XCTAssertEqual(firstBundle.summary.completedCount, 2)
        XCTAssertFalse(firstBundle.summary.hasFailure)

        if case let .single(.row(r3)) = res.segments[3] {
            XCTAssertEqual(r3.id, "s3")
        } else {
            XCTFail("Expected s3 to stay single because decision card splits run")
        }
        if case let .single(.row(rc)) = res.segments[4] {
            XCTAssertEqual(rc.id, "card1")
        } else {
            XCTFail("Expected decision card to stay unpacked")
        }

        guard case let .bundle(tailBundle) = res.segments[5] else {
            return XCTFail("Expected trailing s4 + live task overlay t5 to pack after last boundary")
        }
        XCTAssertEqual(tailBundle.items.map(\.id), ["s4", "live-task-t5"])
        XCTAssertEqual(tailBundle.summary.completedCount, 1)
        XCTAssertEqual(tailBundle.summary.runningCount, 1)
    }

    func testFailedCrossBotCollabTriggersFailureAlertAndHiddenRowsDoNotSplit() {
        var crossBotStageTask = BotTask(id: "t_cb_hidden", botId: "forge", kind: "worker", prompt: "Cross-bot", status: "running")
        crossBotStageTask.replyToBotId = "prism"

        let msgs: [ChatMessage] = [
            ChatMessage(id: "u1", botId: "forge", role: "user", text: "Coordinate", createdAt: "2026-12-31T10:00:00Z"),
            ChatMessage(id: "c1", botId: "forge", role: "bot_out", from: "bot:forge", to: "bot:prism", text: "Check", createdAt: "2026-12-31T10:00:05Z"),
            // Hidden cross-bot stage row must not break the contiguous run or inflate count.
            ChatMessage(id: "s_hidden", botId: "forge", role: "stage", text: "", stage: StageRef(kind: "task", title: "Hidden collab", taskId: "t_cb_hidden"), createdAt: "2026-12-31T10:00:06Z"),
            // Hidden agent_reply when showTools == false must not break the run.
            ChatMessage(id: "ar_hidden", botId: "forge", sessionId: "s1", turn: 1, role: "agent_reply", text: "Tool trace", createdAt: "2026-12-31T10:00:07Z", tools: ["rg"]),
            ChatMessage(id: "s_done", botId: "forge", role: "stage", text: "", stage: StageRef(kind: "task", title: "Audit", taskId: "t_done"), createdAt: "2026-12-31T10:00:10Z"),
            ChatMessage(id: "a1", botId: "forge", role: "assistant", text: "Result", createdAt: "2026-12-31T10:00:20Z")
        ]

        let built = buildTimelineEntries(from: msgs)
        let rows = HubDerivedCacheStore.buildRows(from: built.entries)
        let res = BackgroundActivityGrouper.buildStreamSegments(
            rows: rows,
            overlayByRowId: [:],
            trailingOverlays: [],
            botId: "forge",
            showTools: false,
            showSubagents: true,
            unreadDividerEntryId: nil,
            collabStatus: { entryId, _, _ in
                entryId == "collab_c1" ? .failed : .completed
            },
            taskLookup: { tid, _ in
                tid == "t_cb_hidden" ? crossBotStageTask : BotTask(id: "t_done", botId: "forge", kind: "worker", prompt: "Audit", status: "completed")
            },
            rippleLookup: { _, _ in nil }
        )

        XCTAssertEqual(res.segments.count, 3)
        guard case let .bundle(bundle) = res.segments[1] else {
            return XCTFail("Hidden rows must not split adjacent visible background items")
        }
        XCTAssertEqual(bundle.items.count, 2)
        XCTAssertEqual(bundle.summary.crossBotCount, 1)
        XCTAssertEqual(bundle.summary.completedCount, 1)
        XCTAssertEqual(bundle.summary.failedCount, 1)
        XCTAssertTrue(bundle.summary.hasFailure)
    }

    func testAnchorIdRemainsStableAcrossStreamingAppendsAndOverlayToStageTransition() {
        let liveTask1 = BotTask(id: "tsk_live_1", botId: "forge", kind: "worker", prompt: "Step 1", status: "running")
        let liveTask2 = BotTask(id: "tsk_live_2", botId: "forge", kind: "worker", prompt: "Step 2", status: "running")
        let liveTask3 = BotTask(id: "tsk_live_3", botId: "forge", kind: "worker", prompt: "Step 3", status: "queued")

        // Phase 1: Two trailing live task overlays before durable stage messages persist.
        let userMsg = ChatMessage(id: "u1", botId: "forge", role: "user", text: "Go", createdAt: "2026-12-31T10:00:00Z")
        let rows1 = HubDerivedCacheStore.buildRows(from: buildTimelineEntries(from: [userMsg]).entries)
        let phase1 = BackgroundActivityGrouper.buildStreamSegments(
            rows: rows1,
            overlayByRowId: [:],
            trailingOverlays: [.task(liveTask1), .task(liveTask2)],
            botId: "forge",
            showTools: true,
            showSubagents: true,
            unreadDividerEntryId: nil,
            collabStatus: { _, _, _ in .completed },
            taskLookup: { _, _ in nil },
            rippleLookup: { _, _ in nil }
        )

        // Phase 2: tsk_live_1 persists as a durable stage message and tsk_live_3 joins at the tail.
        let stage1 = ChatMessage(id: "m_stage_1", botId: "forge", role: "stage", text: "", stage: StageRef(kind: "task", title: "Step 1", taskId: "tsk_live_1"), createdAt: "2026-12-31T10:00:05Z")
        let rows2 = HubDerivedCacheStore.buildRows(from: buildTimelineEntries(from: [userMsg, stage1]).entries)
        let phase2 = BackgroundActivityGrouper.buildStreamSegments(
            rows: rows2,
            overlayByRowId: [:],
            trailingOverlays: [.task(liveTask2), .task(liveTask3)],
            botId: "forge",
            showTools: true,
            showSubagents: true,
            unreadDividerEntryId: nil,
            collabStatus: { _, _, _ in .completed },
            taskLookup: { tid, _ in tid == "tsk_live_1" ? liveTask1 : nil },
            rippleLookup: { _, _ in nil }
        )

        guard case let .bundle(b1) = phase1.segments.last,
              case let .bundle(b2) = phase2.segments.last else {
            return XCTFail("Expected trailing bundles in both phases")
        }
        XCTAssertEqual(b1.id, "bg_activity_task:tsk_live_1")
        XCTAssertEqual(b2.id, b1.id, "Anchor ID must stay identical when overlay transitions to durable stage and new items append")
        XCTAssertEqual(b2.items.count, 3)
    }

    func testUnreadDividerSplitsMidRunWithoutSwallowingUnreadBoundary() {
        let msgs: [ChatMessage] = [
            ChatMessage(id: "u1", botId: "forge", role: "user", text: "Go", createdAt: "2026-12-31T10:00:00Z"),
            ChatMessage(id: "s1", botId: "forge", role: "stage", text: "", stage: StageRef(kind: "task", title: "Read task", taskId: "t1"), createdAt: "2026-12-31T10:00:05Z"),
            ChatMessage(id: "s2", botId: "forge", role: "stage", text: "", stage: StageRef(kind: "task", title: "Unread 1", taskId: "t2"), createdAt: "2026-12-31T10:00:10Z"),
            ChatMessage(id: "s3", botId: "forge", role: "stage", text: "", stage: StageRef(kind: "task", title: "Unread 2", taskId: "t3"), createdAt: "2026-12-31T10:00:15Z")
        ]
        let rows = HubDerivedCacheStore.buildRows(from: buildTimelineEntries(from: msgs).entries)
        let res = BackgroundActivityGrouper.buildStreamSegments(
            rows: rows,
            overlayByRowId: [:],
            trailingOverlays: [],
            botId: "forge",
            showTools: true,
            showSubagents: true,
            unreadDividerEntryId: "s2",
            collabStatus: { _, _, _ in .completed },
            taskLookup: { _, _ in nil },
            rippleLookup: { _, _ in nil }
        )

        XCTAssertEqual(res.unreadDividerElementId, "s2")
        XCTAssertEqual(res.segments.count, 3) // u1, single(s1), bundle(s2, s3)
        if case let .single(.row(r1)) = res.segments[1] {
            XCTAssertEqual(r1.id, "s1")
        } else {
            XCTFail("Expected read item s1 to stay above unread divider")
        }
        guard case let .bundle(unreadBundle) = res.segments[2] else {
            return XCTFail("Expected unread items s2 and s3 to pack below unread divider")
        }
        XCTAssertEqual(unreadBundle.items.map(\.id), ["s2", "s3"])
        XCTAssertEqual(BackgroundActivityGrouper.firstElementId(of: res.segments[2]), "s2")
    }
}
