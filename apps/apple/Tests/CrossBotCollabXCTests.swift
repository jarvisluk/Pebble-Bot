import XCTest
@testable import Pebble

final class CrossBotCollabXCTests: XCTestCase {
    @MainActor
    func testCrossBotCollabExcludedFromSubBotSummariesDockAndSummaryChannel() throws {
        let collabRunningJSON = """
        {
          "id": "cb_run",
          "botId": "worker",
          "kind": "worker",
          "prompt": "Cross-bot running",
          "status": "running",
          "replyToBotId": "flint",
          "replyDelivery": "wake"
        }
        """
        let collabBlockedJSON = """
        {
          "id": "cb_blk",
          "botId": "worker",
          "kind": "worker",
          "prompt": "Cross-bot blocked",
          "status": "waiting_approval",
          "replyToBotId": "flint",
          "replyDelivery": "record"
        }
        """
        let collabRunning = try JSONDecoder().decode(BotTask.self, from: Data(collabRunningJSON.utf8))
        let collabBlocked = try JSONDecoder().decode(BotTask.self, from: Data(collabBlockedJSON.utf8))
        XCTAssertTrue(collabRunning.isCrossBotCollab)
        XCTAssertEqual(collabRunning.replyToBotId, "flint")
        XCTAssertEqual(collabRunning.replyDelivery, "wake")
        XCTAssertTrue(collabBlocked.isCrossBotCollab)

        let regularWorker = BotTask(id: "reg_run", botId: "worker", kind: "worker", prompt: "Regular worker", status: "running")
        let regularDesktop = BotTask(id: "reg_blk", botId: "worker", kind: "desktop", prompt: "Regular desktop", status: "waiting_takeover")
        var regularRipple = BotTask(id: "reg_rpl", botId: "worker", kind: "worker", prompt: "Ripple worker", status: "running")
        regularRipple.rippleId = "rpl_1"
        let regularRoutine = BotTask(id: "reg_rt", botId: "worker", kind: "routine", prompt: "Nightly", status: "queued")
        let regularDone = BotTask(id: "reg_done", botId: "worker", kind: "worker", prompt: "Done", status: "completed")

        let mixed = [collabRunning, collabBlocked, regularWorker, regularDesktop, regularRipple, regularRoutine, regularDone]

        let summary = subBotHeaderSummary(mixed)
        XCTAssertEqual(summary.runningCount, 2)
        XCTAssertEqual(summary.blockedCount, 1)
        XCTAssertEqual(summary.totalLiveCount, 3)
        XCTAssertEqual(summary.firstRunning?.id, "reg_run")
        XCTAssertEqual(summary.firstBlocked?.id, "reg_blk")

        let dock = blockedTasksForDock(mixed)
        XCTAssertEqual(dock.map(\.id), ["reg_blk"])

        let channel = BotTaskSummaryChannel()
        channel.sync(from: mixed)
        XCTAssertEqual(channel.headerSummary, summary)
        XCTAssertEqual(channel.blockedDockTasks.map(\.id), ["reg_blk"])
        XCTAssertEqual(channel.liveStandaloneTasks.map(\.id), ["reg_run", "reg_blk"])

        let crossBotOnly = [collabRunning, collabBlocked]
        let emptySummary = subBotHeaderSummary(crossBotOnly)
        XCTAssertEqual(emptySummary.runningCount, 0)
        XCTAssertEqual(emptySummary.blockedCount, 0)
        XCTAssertEqual(emptySummary.totalLiveCount, 0)
        XCTAssertNil(emptySummary.firstRunning)
        XCTAssertNil(emptySummary.firstBlocked)
        XCTAssertTrue(blockedTasksForDock(crossBotOnly).isEmpty)

        channel.sync(from: crossBotOnly)
        XCTAssertEqual(channel.headerSummary.totalLiveCount, 0)
        XCTAssertTrue(channel.blockedDockTasks.isEmpty)
        XCTAssertTrue(channel.liveStandaloneTasks.isEmpty)
    }

    @MainActor
    func testRunningCountExcludesQueuedWaitingDepsWhileKeepingTasksVisible() {
        var tasks: [BotTask] = [
            BotTask(id: "run_1", botId: "forge", kind: "worker", prompt: "Batch merge", status: "running"),
            BotTask(id: "run_2", botId: "forge", kind: "worker", prompt: "Ripple fix", status: "running"),
        ]
        for idx in 1...8 {
            var dep = BotTask(id: "queued_\(idx)", botId: "forge", kind: "worker", prompt: "Queued \(idx)", status: "queued")
            dep.currentAction = "waiting_deps"
            dep.dependsOn = ["run_1"]
            dep.waitingOnDeps = ["run_1"]
            tasks.append(dep)
        }

        XCTAssertTrue(isSubBotRunning("running"))
        XCTAssertFalse(isSubBotRunning("queued"))
        XCTAssertFalse(isSubBotLive("queued"))

        let summary = subBotHeaderSummary(tasks)
        XCTAssertEqual(summary.runningCount, 2)
        XCTAssertEqual(summary.blockedCount, 0)
        XCTAssertEqual(summary.totalLiveCount, 2)

        let channel = BotTaskSummaryChannel()
        channel.sync(from: tasks)
        XCTAssertEqual(channel.headerSummary.runningCount, 2)
        XCTAssertEqual(channel.headerSummary.totalLiveCount, 2)
        XCTAssertEqual(channel.liveStandaloneTasks.map(\.id), ["run_1", "run_2"])

        let queuedRipple = Ripple(id: "rpl_dep", botId: "forge", title: "Dep Ripple", status: "active", activeCount: 0, waitingDepsCount: 8)
        var queuedMember = BotTask(id: "qm_1", botId: "forge", kind: "worker", prompt: "Wait", status: "queued")
        queuedMember.rippleId = "rpl_dep"
        queuedMember.currentAction = "waiting_deps"
        XCTAssertFalse(isRippleIdle(queuedRipple, tasks: [queuedMember]))
        XCTAssertFalse(isRippleIdle(queuedRipple, tasks: []))

        let snap = RippleMembersSnapshot.build(tasks: [queuedMember], fallbackMembers: [], rippleId: "rpl_dep")
        XCTAssertEqual(snap.runningAnyCount, 0)
    }

    func testChatMessageTaskIdCodableBackwardCompatible() throws {
        let legacyJSON = """
        {
          "id": "m_legacy",
          "botId": "alice",
          "role": "bot_out",
          "to": "bot:bob",
          "text": "hello",
          "createdAt": "2026-12-31T10:00:00Z"
        }
        """
        let legacy = try JSONDecoder().decode(ChatMessage.self, from: Data(legacyJSON.utf8))
        XCTAssertEqual(legacy.id, "m_legacy")
        XCTAssertNil(legacy.taskId)

        let withTaskJSON = """
        {
          "id": "m_task",
          "botId": "alice",
          "role": "bot_out",
          "to": "bot:bob",
          "text": "delegate work",
          "createdAt": "2026-12-31T10:00:00Z",
          "taskId": "tsk_collab_42"
        }
        """
        let decoded = try JSONDecoder().decode(ChatMessage.self, from: Data(withTaskJSON.utf8))
        XCTAssertEqual(decoded.taskId, "tsk_collab_42")

        let roundTripped = try JSONDecoder().decode(ChatMessage.self, from: try JSONEncoder().encode(decoded))
        XCTAssertEqual(roundTripped.taskId, "tsk_collab_42")
    }

    func testCollabTimelineGroupingMergesAcrossTurnsSessionsAndOverFiveMinutes() {
        let msgs: [ChatMessage] = [
            ChatMessage(id: "c1", botId: "alice", sessionId: "s1", turn: 1, role: "bot_out", from: "bot:alice", to: "bot:bob", text: "Start work", createdAt: "2026-12-31T10:00:00Z", taskId: "tsk_1"),
            ChatMessage(id: "int1", botId: "alice", sessionId: "s1", turn: 1, role: "internal", text: "hidden internal", createdAt: "2026-12-31T10:01:00Z"),
            ChatMessage(id: "ar_hidden", botId: "alice", sessionId: "s1", turn: 1, role: "agent_reply", text: "   ", createdAt: "2026-12-31T10:02:00Z"),
            ChatMessage(id: "c2", botId: "alice", sessionId: "s2", turn: 9, role: "bot_in", from: "bot:bob", to: "bot:alice", text: "Finished 15 minutes later", createdAt: "2026-12-31T10:15:00Z", taskId: "tsk_1"),
            ChatMessage(id: "c3", botId: "alice", sessionId: "s2", turn: 9, role: "bot_out", from: "bot:alice", to: "bot:charlie", text: "Ping Charlie", createdAt: "2026-12-31T10:16:00Z")
        ]

        let built = buildTimelineEntries(from: msgs)
        XCTAssertEqual(built.entries.count, 2)

        guard case let .collab(id1, peer1, items1, _) = built.entries[0] else {
            return XCTFail("Expected first entry to be collab group for bob")
        }
        XCTAssertEqual(id1, "collab_c1")
        XCTAssertEqual(peer1, "bob")
        XCTAssertEqual(items1.map(\.id), ["c1", "c2"])
        XCTAssertEqual(built.entryIdByMessageId["c1"], id1)
        XCTAssertEqual(built.entryIdByMessageId["c2"], id1)
        XCTAssertEqual(built.lastCollabEntryIdByPeer["bob"], id1)

        guard case let .collab(id2, peer2, items2, _) = built.entries[1] else {
            return XCTFail("Expected second entry to be collab group for charlie")
        }
        XCTAssertEqual(id2, "collab_c3")
        XCTAssertEqual(peer2, "charlie")
        XCTAssertEqual(items2.map(\.id), ["c3"])
        XCTAssertEqual(built.lastCollabEntryIdByPeer["charlie"], id2)
    }

    func testCollabTimelineGroupingSplitsOnBoundariesAndNeverFoldsCards() {
        let card = ChatCard(id: "card_1", kind: "confirm", title: "Approve deploy", status: "pending")
        let stage = StageRef(kind: "file", title: "README.md", path: "README.md")
        let rotation = ContextRotationRecord(id: "rot_1", botId: "alice", reason: "ttl", createdAt: "2026-12-31T10:05:00Z")

        let boundaries: [(String, ChatMessage)] = [
            ("user", ChatMessage(id: "b_user", botId: "alice", role: "user", text: "Hi", createdAt: "2026-12-31T10:01:00Z")),
            ("assistant", ChatMessage(id: "b_asst", botId: "alice", role: "assistant", text: "Hello", createdAt: "2026-12-31T10:01:00Z")),
            ("card", ChatMessage(id: "b_card", botId: "alice", role: "card", text: "", card: card, createdAt: "2026-12-31T10:01:00Z")),
            ("bot_out_card", ChatMessage(id: "b_bot_card", botId: "alice", role: "bot_out", to: "bot:bob", text: "Card payload", card: card, createdAt: "2026-12-31T10:01:00Z")),
            ("stage", ChatMessage(id: "b_stage", botId: "alice", role: "stage", text: "", stage: stage, createdAt: "2026-12-31T10:01:00Z")),
            ("system", ChatMessage(id: "b_sys", botId: "alice", role: "system", text: "Notice", createdAt: "2026-12-31T10:01:00Z")),
            ("context_rotation", ChatMessage(id: "b_rot", botId: "alice", role: "context_rotation", text: "", createdAt: "2026-12-31T10:01:00Z", rotation: rotation)),
            ("visible_agent_reply", ChatMessage(id: "b_ar", botId: "alice", sessionId: "s1", turn: 2, role: "agent_reply", text: "Visible trace", createdAt: "2026-12-31T10:01:00Z", tools: ["shell"]))
        ]

        for (label, boundary) in boundaries {
            let msgs: [ChatMessage] = [
                ChatMessage(id: "c_before", botId: "alice", role: "bot_out", to: "bot:bob", text: "Before", createdAt: "2026-12-31T10:00:00Z"),
                boundary,
                ChatMessage(id: "c_after", botId: "alice", role: "bot_in", from: "bot:bob", text: "After", createdAt: "2026-12-31T10:02:00Z")
            ]
            let built = buildTimelineEntries(from: msgs)
            XCTAssertEqual(built.entries.count, 3, "Boundary \(label) must split adjacent collab messages into 3 timeline entries")
            if case let .collab(firstId, _, firstItems, _) = built.entries[0] {
                XCTAssertEqual(firstId, "collab_c_before")
                XCTAssertEqual(firstItems.map(\.id), ["c_before"])
            } else {
                XCTFail("Expected leading collab entry for boundary \(label)")
            }
            if case let .message(midMsg) = built.entries[1] {
                XCTAssertEqual(midMsg.id, boundary.id, "Boundary \(label) must remain an unfolded message")
            } else {
                XCTFail("Boundary \(label) must never be folded into collab")
            }
            if case let .collab(lastId, _, lastItems, _) = built.entries[2] {
                XCTAssertEqual(lastId, "collab_c_after")
                XCTAssertEqual(lastItems.map(\.id), ["c_after"])
                XCTAssertEqual(built.lastCollabEntryIdByPeer["bob"], lastId)
            } else {
                XCTFail("Expected trailing collab entry for boundary \(label)")
            }
        }
    }

    func testResolveCollabGroupStatusStep1ByTaskId() {
        let activeStatuses = [
            "queued", "running", "waiting", "paused_quota",
            "waiting_approval", "waiting_question", "waiting_secret",
            "waiting_takeover", "waiting_confirm"
        ]
        for st in activeStatuses {
            let msg = ChatMessage(id: "m1", botId: "alice", role: "bot_out", to: "bot:bob", text: "Run", createdAt: "2026-12-31T10:00:00Z", taskId: "tsk_active")
            let peerTask = BotTask(id: "tsk_active", botId: "bob", kind: "worker", prompt: "Run", status: st)
            let resolved = resolveCollabGroupStatus(
                activeBotId: "alice",
                peerId: "bob",
                items: [msg],
                isLastGroupForPeer: false,
                activeBotTasks: [],
                peerBotTasks: [peerTask]
            )
            XCTAssertEqual(resolved, .running, "Task status \(st) must resolve to .running")
        }

        // Any active task in group wins over latest completed task.
        let mOld = ChatMessage(id: "m_old", botId: "alice", role: "bot_out", to: "bot:bob", text: "Old", createdAt: "2026-12-31T10:00:00Z", taskId: "tsk_1")
        let mNew = ChatMessage(id: "m_new", botId: "alice", role: "bot_in", from: "bot:bob", text: "New", createdAt: "2026-12-31T10:01:00Z", taskId: "tsk_2")
        let tRunning = BotTask(id: "tsk_1", botId: "bob", kind: "worker", prompt: "Old", status: "running")
        let tOldDone = BotTask(id: "tsk_1", botId: "bob", kind: "worker", prompt: "Old", status: "completed")
        let tDone = BotTask(id: "tsk_2", botId: "alice", kind: "worker", prompt: "New", status: "completed")
        let tFailed = BotTask(id: "tsk_2", botId: "bob", kind: "worker", prompt: "New", status: "failed")
        let tCancelled = BotTask(id: "tsk_2", botId: "bob", kind: "worker", prompt: "New", status: "cancelled")
        let tOldFailed = BotTask(id: "tsk_1", botId: "bob", kind: "worker", prompt: "Old", status: "failed")

        XCTAssertEqual(
            resolveCollabGroupStatus(activeBotId: "alice", peerId: "bob", items: [mOld, mNew], isLastGroupForPeer: true, activeBotTasks: [tDone], peerBotTasks: [tRunning]),
            .running
        )
        // Latest matched task wins when none are active.
        XCTAssertEqual(
            resolveCollabGroupStatus(activeBotId: "alice", peerId: "bob", items: [mOld, mNew], isLastGroupForPeer: true, activeBotTasks: [tDone], peerBotTasks: [tOldFailed]),
            .completed
        )
        XCTAssertEqual(
            resolveCollabGroupStatus(activeBotId: "alice", peerId: "bob", items: [mOld, mNew], isLastGroupForPeer: true, activeBotTasks: [], peerBotTasks: [tOldDone, tFailed]),
            .failed
        )
        XCTAssertEqual(
            resolveCollabGroupStatus(activeBotId: "alice", peerId: "bob", items: [mNew], isLastGroupForPeer: true, activeBotTasks: [], peerBotTasks: [tCancelled]),
            .failed
        )
    }

    func testResolveCollabGroupStatusStep2Fallbacks() {
        let outMsg = ChatMessage(id: "m1", botId: "alice", role: "bot_out", to: "bot:bob", text: "Please check", createdAt: "2026-12-31T10:00:00Z")
        let inMsg = ChatMessage(id: "m2", botId: "alice", role: "bot_in", from: "bot:bob", text: "Done", createdAt: "2026-12-31T10:01:00Z")

        var recentPeerTask = BotTask(id: "t_peer", botId: "bob", kind: "worker", prompt: "Please check", status: "running", createdAt: "2026-12-31T09:59:56Z")
        recentPeerTask.replyToBotId = "alice"
        var stalePeerTask = BotTask(id: "t_stale", botId: "bob", kind: "worker", prompt: "Old", status: "running", createdAt: "2026-12-31T09:59:40Z")
        stalePeerTask.replyToBotId = "alice"

        // Within -5000ms window and last group for peer -> .running.
        XCTAssertEqual(
            resolveCollabGroupStatus(activeBotId: "alice", peerId: "bob", items: [outMsg], isLastGroupForPeer: true, activeBotTasks: [], peerBotTasks: [recentPeerTask]),
            .running
        )
        // Not the last group for peer -> does NOT mark .running.
        XCTAssertEqual(
            resolveCollabGroupStatus(activeBotId: "alice", peerId: "bob", items: [outMsg], isLastGroupForPeer: false, activeBotTasks: [], peerBotTasks: [recentPeerTask]),
            .completed
        )
        // Stale task (> 5000ms before firstItemMs) -> .completed.
        XCTAssertEqual(
            resolveCollabGroupStatus(activeBotId: "alice", peerId: "bob", items: [outMsg], isLastGroupForPeer: true, activeBotTasks: [], peerBotTasks: [stalePeerTask]),
            .completed
        )

        // Peer queued item from activeBotId when last item is bot_out -> .running.
        let queued = QueuedItem(id: 1, text: "Please check", mode: "queue", priority: 0, fromBotId: "alice")
        XCTAssertEqual(
            resolveCollabGroupStatus(activeBotId: "alice", peerId: "bob", items: [outMsg], isLastGroupForPeer: true, activeBotTasks: [], peerBotTasks: [], peerQueuedItems: [queued]),
            .running
        )
        // Last item is bot_in -> peer queue does not trigger .running.
        XCTAssertEqual(
            resolveCollabGroupStatus(activeBotId: "alice", peerId: "bob", items: [outMsg, inMsg], isLastGroupForPeer: true, activeBotTasks: [], peerBotTasks: [], peerQueuedItems: [queued]),
            .completed
        )

        // Failure text prefixes (raw and wrapped), even on non-last group.
        for failText in [
            "Error: network timeout",
            "[Async reply from bot:bob]\nTask failed: build exited 1",
            "[User-facing handoff from bot:bob]\nTask cancelled by operator"
        ] {
            let failMsg = ChatMessage(id: "m_fail", botId: "alice", role: "bot_in", from: "bot:bob", text: failText, createdAt: "2026-12-31T10:02:00Z")
            XCTAssertEqual(
                resolveCollabGroupStatus(activeBotId: "alice", peerId: "bob", items: [outMsg, failMsg], isLastGroupForPeer: false, activeBotTasks: [], peerBotTasks: []),
                .failed,
                "Expected .failed for text: \(failText)"
            )
        }
    }

    func testSummarizeCollabGroupAndParticipants() {
        let items1 = [
            ChatMessage(id: "m0", botId: "alice", role: "bot_out", to: "bot:bob", text: "[Message from bot:alice]", createdAt: "2026-12-31T10:00:00Z"),
            ChatMessage(id: "m1", botId: "alice", role: "bot_out", to: "bot:bob", text: "[Message from bot:alice]\n### **Deploy** check\nSee [CI](https://example.com) and `logs`", createdAt: "2026-12-31T10:00:01Z")
        ]
        XCTAssertEqual(
            summarizeCollabGroup(items: items1, fallback: "Bot collaboration"),
            "Deploy check See CI and logs"
        )

        let items2 = [
            ChatMessage(id: "m2", botId: "alice", role: "bot_in", from: "bot:bob", text: "[Async reply from bot:bob]\nAll tests passed", createdAt: "2026-12-31T10:00:02Z")
        ]
        XCTAssertEqual(
            summarizeCollabGroup(items: items2, fallback: "Bot collaboration"),
            "All tests passed"
        )

        let items3 = [
            ChatMessage(id: "m3", botId: "alice", role: "bot_in", from: "bot:bob", text: "[User-facing handoff from bot:bob]\nReady for review", createdAt: "2026-12-31T10:00:03Z")
        ]
        XCTAssertEqual(
            summarizeCollabGroup(items: items3, fallback: "Bot collaboration"),
            "Ready for review"
        )

        let emptyItems = [
            ChatMessage(id: "m4", botId: "alice", role: "bot_out", to: "bot:bob", text: "[Message from bot:alice]\n   ", createdAt: "2026-12-31T10:00:04Z")
        ]
        XCTAssertEqual(
            summarizeCollabGroup(items: emptyItems, fallback: "Bot collaboration"),
            "Bot collaboration"
        )

        let outParticipants = resolveCollabParticipantNames(items: items1, activeBotName: "Alice", peerName: "Bob")
        XCTAssertEqual(outParticipants.firstSenderName, "Alice")
        XCTAssertEqual(outParticipants.firstTargetName, "Bob")

        let inParticipants = resolveCollabParticipantNames(items: items2, activeBotName: "Alice", peerName: "Bob")
        XCTAssertEqual(inParticipants.firstSenderName, "Bob")
        XCTAssertEqual(inParticipants.firstTargetName, "Alice")
    }
}
