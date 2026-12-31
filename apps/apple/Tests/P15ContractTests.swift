import Foundation
#if canImport(AppKit)
import AppKit; typealias PlatformImage = NSImage
#elseif canImport(UIKit)
import UIKit; typealias PlatformImage = UIImage
#endif
@main
enum P15ContractTests {
    private static var passed = 0; private static var failed = 0; private static func expectEqual<T: Equatable>(_ actual: T, _ expected: T, _ label: String, file: StaticString = #file, line: UInt = #line) { if actual == expected { passed += 1 } else { failed += 1; fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected)\n  actual:   \(actual)\n", stderr) } }; private static func expectTrue(_ cond: Bool, _ label: String, file: StaticString = #file, line: UInt = #line) { expectEqual(cond, true, label, file: file, line: line) }; private static func decode<T: Decodable>(_ type: T.Type, _ json: String, _ label: String) -> T? { do { let value = try JSONDecoder().decode(T.self, from: Data(json.utf8)); passed += 1; return value } catch { failed += 1; fputs("FAIL [\(label)] decode error: \(error)\n", stderr); return nil } }; static func main() { testBotAllowedProjectsAndQueued(); testCloneAttributionModels(); testClusterJoinDTOs(); testDesktopControlHeldMapping(); testLiveTurnInsertIndexWithQueuedMessages(); testMidTurnSteerToolHistoryAndBottomLiveTurn(); testLiveActivityCloneTracker(); testLiveActivityStatePlannerMultiBotAndReuse(); print("P15ContractTests: \(passed) passed, \(failed) failed"); if failed > 0 { exit(1) } }
    private static func testBotAllowedProjectsAndQueued() {
        if let bot = decode(
            BotStatus.self,
            """
            {
              "id": "coder",
              "name": "Coder",
              "busy": true,
              "queued": 2,
              "allowedProjects": ["proj-a", "proj-b"]
            }
            """,
            "BotStatus allowedProjects + queued"
        ) { expectEqual(bot.allowedProjects, ["proj-a", "proj-b"], "BotStatus.allowedProjects decoded"); expectEqual(bot.queued, 2, "BotStatus.queued decoded"); expectEqual(bot.isBusy, true, "BotStatus.isBusy decoded") }
        if let unrestricted = decode(
            BotStatus.self,
            """
            { "id": "general", "queued": 0 }
            """,
            "BotStatus unrestricted"
        ) { expectEqual(unrestricted.allowedProjects, nil, "BotStatus.allowedProjects nil when omitted"); expectEqual(unrestricted.queued, 0, "BotStatus.queued == 0") }
    }
    private static func testCloneAttributionModels() {
        if let apr = decode(
            PendingApproval.self,
            """
            {
              "id": "apr-1",
              "botId": "coder",
              "taskId": "task-42",
              "taskAlias": "reviewer",
              "taskTitle": "Review PR #12",
              "rippleId": "rip-7",
              "toolName": "Bash",
              "kind": "shell"
            }
            """,
            "PendingApproval clone attribution"
        ) { expectEqual(apr.taskAlias, "reviewer", "approval.taskAlias"); expectEqual(apr.taskTitle, "Review PR #12", "approval.taskTitle"); expectEqual(apr.rippleId, "rip-7", "approval.rippleId"); expectEqual(apr.taskId, "task-42", "approval.taskId") }
        if let q = decode(
            PendingQuestion.self,
            """
            {
              "id": "q-1",
              "botId": "coder",
              "taskId": "task-99",
              "taskAlias": "worker-1",
              "taskTitle": "Migrate DB",
              "rippleId": "rip-3",
              "fields": []
            }
            """,
            "PendingQuestion clone attribution"
        ) { expectEqual(q.taskAlias, "worker-1", "question.taskAlias"); expectEqual(q.taskTitle, "Migrate DB", "question.taskTitle"); expectEqual(q.rippleId, "rip-3", "question.rippleId") }
    }
    private static func testClusterJoinDTOs() {
        let previewJSON = """
        {
          "ok": true,
          "dryRun": true,
          "remoteHostId": "studio-mac",
          "plan": {
            "localHostId": "laptop",
            "remoteHostId": "studio-mac",
            "generatedAt": "2026-12-12T10:00:00Z",
            "bots": [
              {
                "botId": "assistant",
                "classification": "collision",
                "localName": "Local Assistant",
                "remoteName": "Studio Assistant",
                "suggestedRenameId": "assistant-laptop",
                "defaultStrategy": "merge",
                "strategyOptions": ["keep_remote", "rename_local", "merge"],
                "diffFields": ["name", "allowedProjects"]
              },
              {
                "botId": "ops",
                "classification": "add_from_remote",
                "remoteName": "Ops"
              }
            ],
            "projects": [
              {
                "projectId": "web",
                "localProjectId": "web",
                "remoteProjectId": "web",
                "classification": "id_collision_different_repo",
                "localName": "Web A",
                "remoteName": "Web B",
                "suggestedRenameId": "web-laptop",
                "defaultStrategy": "keep_local",
                "strategyOptions": ["keep_local", "rename_local", "rename_remote", "skip"]
              },
              {
                "projectId": "pebble-main",
                "localProjectId": "bot-hub",
                "remoteProjectId": "pebble-main",
                "classification": "same_repo_different_id",
                "defaultStrategy": "unify_remote_id",
                "strategyOptions": ["unify_remote_id", "unify_local_id", "skip"]
              }
            ],
            "summary": {
              "botsAddFromRemote": 1,
              "botsKeepLocalOnly": 0,
              "botsIdentical": 0,
              "botsCollision": 1,
              "projectsAddFromRemote": 0,
              "projectsKeepLocalOnly": 0,
              "projectsIdentical": 0,
              "projectsUpdateFromRemote": 0,
              "projectsIdCollisionDifferentRepo": 1,
              "projectsSameRepoDifferentId": 1,
              "requiresResolution": true
            }
          },
          "remoteManifest": {
            "clusterId": "cls-1",
            "epoch": 3,
            "hosts": [{ "hostId": "studio-mac", "name": "Studio Mac", "priority": 10 }]
          }
        }
        """
        if let resp = decode(ClusterJoinPreviewResponse.self, previewJSON, "ClusterJoinPreviewResponse") { expectEqual(resp.remoteHostId, "studio-mac", "preview.remoteHostId"); expectEqual(resp.plan.bots.count, 2, "preview.plan.bots.count"); expectEqual(resp.plan.projects.count, 2, "preview.plan.projects.count"); expectEqual(resp.plan.projects[1].resolutionKey, "pebble-main", "same_repo_different_id resolutionKey uses remoteProjectId"); expectEqual(resp.plan.summary.totalNew, 1, "summary.totalNew"); expectEqual(resp.plan.summary.totalConflicts, 3, "summary.totalConflicts"); expectTrue(resp.plan.summary.requiresResolution, "summary.requiresResolution") }
        let joinJSON = """
        {
          "ok": true,
          "peer": { "id": "studio-mac", "label": "Studio Mac", "url": "http://10.0.0.2:3789", "priority": 10 },
          "applied": { "changed": true, "added": ["ops"] },
          "pull": { "direction": "pull", "filesSynced": 3, "messagesSynced": 12 },
          "push": { "direction": "push", "filesSynced": 1, "messagesSynced": 4 }
        }
        """
        if let joinResp = decode(ClusterJoinResponse.self, joinJSON, "ClusterJoinResponse") { expectEqual(joinResp.peer?.label, "Studio Mac", "join.peer.label"); expectEqual((joinResp.pull?.messagesSynced ?? 0) + (joinResp.push?.messagesSynced ?? 0), 16, "total messages synced"); expectEqual((joinResp.pull?.filesSynced ?? 0) + (joinResp.push?.filesSynced ?? 0), 4, "total files synced") }
    }
    private static func testDesktopControlHeldMapping() {
        expectEqual(DesktopV2ErrorMapper.i18nKey(for: "control_held"), "deskControlHeld", "DesktopV2ErrorMapper maps control_held"); expectTrue(DesktopV2ErrorMapper.allErrorCodes.count >= 13, "v2 error-code table preserved")
        if let screen = decode(
            ScreenState.self,
            """
            {
              "target": "local",
              "owner": "user",
              "ownerClientId": "cli-a",
              "ownerClientName": "MacBook Pro"
            }
            """,
            "ScreenState with ownerClientName"
        ) { expectEqual(screen.ownerClientId, "cli-a", "screen.ownerClientId"); expectEqual(screen.ownerClientName, "MacBook Pro", "screen.ownerClientName") }
        let heldJSON = Data("""
        {
          "error": "control is held by another client",
          "code": "control_held",
          "ownerClientId": "cli-a",
          "ownerClientName": "Studio Mac"
        }
        """.utf8)
        let heldErr = HubError.fromHTTPResponse(status: 409, data: heldJSON); expectEqual(heldErr.status, 409, "control_held status"); expectEqual(heldErr.code, "control_held", "control_held code"); expectEqual(heldErr.ownerClientId, "cli-a", "control_held ownerClientId"); expectEqual(heldErr.ownerClientName, "Studio Mac", "control_held ownerClientName")
    }
    private static func msg(_ id: String, role: String, session: String = "s1", turn: Int = 1, ts: String? = nil, text: String? = nil, tools: [String]? = nil, steered: Bool? = nil) -> ChatMessage { ChatMessage(id: id, botId: "b1", sessionId: session, turn: turn, role: role, text: text, createdAt: ts, tools: tools, steered: steered) }; private static func anchor(_ list: [ChatMessage], live: LiveTurn?, isBusy: Bool = true, queued: Int = 0, compacting: Bool = false) -> Int { findLiveTurnInsertIndex(count: list.count, messageAt: { list[$0] }, live: live, isBusy: isBusy, queuedCount: queued, isCompacting: compacting) }
    private static func testMidTurnSteerToolHistoryAndBottomLiveTurn() {
        let tStart: Int64 = 1_765_000_005_000
        let liveSteer = LiveTurn(turnId: "s1:5:\(tStart):s1", sessionId: "s1", turn: 5, startedAt: tStart)
        let u1 = msg("u1", role: "user", turn: 5, ts: "2025-12-06T05:46:39.000Z", text: "first")
        let rPre = msg("r_pre", role: "agent_reply", turn: 5, ts: "2025-12-06T05:46:42.000Z", text: "Inspecting cache metrics", tools: ["read_file", "shell"])
        let u2 = msg("u2", role: "user", turn: 5, ts: "2025-12-06T05:46:43.000Z", text: "switch approach", steered: true)
        let mid = orderMessagesForDisplay([u1, rPre, u2])
        expectEqual(mid.map(\.id), ["u1", "r_pre", "u2"], "mid-turn steer preserves chronological order u1 -> r_pre -> u2")
        expectEqual(shouldDisplayAgentReply(at: 1, in: mid), true, "pre-steer tool history is displayed between u1 and steered u2")
        expectEqual(anchor(mid, live: liveSteer, queued: 0), 3, "active LiveTurnCard stays at bottom after steered u2")

        let aFinal = msg("a_final", role: "assistant", turn: 5, ts: "2025-12-06T05:46:55.000Z", text: "final reply")
        let completed = mid + [aFinal]
        expectEqual(shouldDisplayAgentReply(at: 1, in: completed), true, "pre-steer tool history remains visible after final assistant reply")

        let rPre2 = msg("r_pre2", role: "agent_reply", turn: 5, ts: "2025-12-06T05:46:48.000Z", tools: ["grep"])
        let u3 = msg("u3", role: "user", turn: 5, ts: "2025-12-06T05:46:49.000Z", text: "one more", steered: true)
        let multi = mid + [rPre2, u3]
        expectEqual(shouldDisplayAgentReply(at: 1, in: multi), true, "multi-steer keeps first pre-steer tool history")
        expectEqual(shouldDisplayAgentReply(at: 3, in: multi), true, "multi-steer keeps second pre-steer tool history")
        expectEqual(anchor(multi, live: liveSteer, queued: 0), 5, "multi-steer keeps active LiveTurnCard at bottom after u3")

        let legacyShadowed = [u1, msg("r_legacy", role: "agent_reply", turn: 5, text: "trace", tools: ["shell"]), aFinal]
        expectEqual(shouldDisplayAgentReply(at: 1, in: legacyShadowed), false, "legacy non-steered agent_reply shadowed by same-turn assistant stays hidden")

        let emptyCheckpoint = [u1, msg("r_empty", role: "agent_reply", turn: 5, text: "   ", tools: []), u2]
        expectEqual(shouldDisplayAgentReply(at: 1, in: emptyCheckpoint), false, "empty agent_reply checkpoint is hidden")

        let aMid = msg("a_mid", role: "assistant", turn: 5, ts: "2025-12-06T05:46:44.000Z", text: "progress update")
        let stMid = msg("st_mid", role: "stage", turn: 5, ts: "2025-12-06T05:46:45.000Z", text: "Worker task")
        let liveAfterSend = LiveTurn(turnId: "s1:5:\(tStart + 4000):s2", sessionId: "s1", turn: 5, startedAt: tStart + 4000)
        let liveAfterTask = LiveTurn(turnId: "s1:5:\(tStart + 5000):s3", sessionId: "s1", turn: 5, startedAt: tStart + 5000)
        expectEqual(anchor([u1, aMid], live: liveAfterSend, queued: 0), 2, "live turn started at/after mid-turn assistant stays below assistant")
        expectEqual(anchor([u1, aMid, stMid], live: liveAfterTask, queued: 0), 3, "live turn started at/after task stage card stays below stage card")

        // Explicit afterMessageId hard boundary stops even with skewed startedAt and allows queued follow-ups below
        let stMid2 = msg("st_mid_2", role: "stage", turn: 5, ts: "2025-12-06T05:46:46.500Z", text: "Worker task 2")
        let skewedLive = LiveTurn(turnId: "s1:5:\(tStart):s4", sessionId: "s1", turn: 5, startedAt: tStart, afterMessageId: "st_mid_2")
        expectEqual(anchor([u1, stMid, stMid2], live: skewedLive, queued: 0), 3, "afterMessageId stops hard below st_mid_2 even when startedAt is skewed earlier")
        let uQueuedAfterSt2 = msg("uq_after_st2", role: "user", turn: 5, ts: "2025-12-06T05:46:49.000Z", text: "queued")
        expectEqual(anchor([u1, stMid, stMid2, uQueuedAfterSt2], live: skewedLive, queued: 1), 3, "afterMessageId keeps live turn between st_mid_2 and trailing queued user message")

        // orderMessagesForDisplay must not cross stage/card boundaries when rewinding agent_reply
        let stageBoundaryOrder = orderMessagesForDisplay([u1, aMid, stMid, msg("r_after_st", role: "agent_reply", turn: 5)]).map(\.id)
        expectEqual(stageBoundaryOrder, ["u1", "a_mid", "st_mid", "r_after_st"], "orderMessagesForDisplay keeps agent_reply below stage boundary")
        let cardBoundaryOrder = orderMessagesForDisplay([u1, msg("c1", role: "card", turn: 5), msg("r_after_card", role: "agent_reply", turn: 5)]).map(\.id)
        expectEqual(cardBoundaryOrder, ["u1", "c1", "r_after_card"], "orderMessagesForDisplay keeps agent_reply below card boundary")

        // groupTimelineOverlays uses deterministic secondary key sort when timestamps tie
        let tiedTasks = [
            BotTask(id: "tsk_z", botId: "b1", kind: "worker", prompt: "z", status: "running", createdAt: "2025-12-06T05:46:41.000Z"),
            BotTask(id: "tsk_a", botId: "b1", kind: "worker", prompt: "a", status: "running", createdAt: "2025-12-06T05:46:41.000Z"),
        ]
        let tiedPlan = groupTimelineOverlays(count: 2, entryDateAt: { idx in parseISO([u1, aMid][idx].createdAt) }, startIdx: 0, tasks: tiedTasks, approvals: [], questions: [], secrets: [])
        expectEqual(tiedPlan.byRowIndex[1]?.map(\.id), ["live-task-tsk_a", "live-task-tsk_z"], "groupTimelineOverlays breaks equal-timestamp ties deterministically by key")

        // upsertBotTaskOrdered maintains (createdAt DESC, id DESC)
        let tOld = BotTask(id: "tsk_1", botId: "b1", kind: "worker", prompt: "old", status: "running", createdAt: "2025-12-06T05:46:40.000Z")
        let tNewA = BotTask(id: "tsk_a", botId: "b1", kind: "worker", prompt: "newA", status: "running", createdAt: "2025-12-06T05:46:45.000Z")
        let tNewB = BotTask(id: "tsk_b", botId: "b1", kind: "worker", prompt: "newB", status: "running", createdAt: "2025-12-06T05:46:45.000Z")
        var orderedTasks: [BotTask] = []
        orderedTasks = upsertBotTaskOrdered(orderedTasks, tNewA)
        orderedTasks = upsertBotTaskOrdered(orderedTasks, tOld)
        orderedTasks = upsertBotTaskOrdered(orderedTasks, tNewB)
        expectEqual(orderedTasks.map(\.id), ["tsk_b", "tsk_a", "tsk_1"], "upsertBotTaskOrdered sorts by (createdAt DESC, id DESC)")
    }
    private static func testLiveTurnInsertIndexWithQueuedMessages() {
        let tStart: Int64 = 1_765_000_000_000; let tsBefore = "2025-12-06T05:46:39.000Z"; let tsAfter1 = "2025-12-06T05:46:42.000Z"; let tsAfter2 = "2025-12-06T05:46:45.000Z"; let live1 = LiveTurn(turnId: "s1:1:\(tStart)", sessionId: "s1", turn: 1, startedAt: tStart); expectEqual(anchor([msg("u1", role: "user", turn: 1, ts: tsBefore)], live: live1, queued: 0), 1, "normal turn: live card after user prompt"); expectEqual(anchor([msg("u1", role: "user", turn: 1, ts: tsBefore), msg("u2", role: "user", turn: 1, ts: tsAfter1)], live: live1, queued: 1), 1, "1 queued user bubble: live card stays above queued bubble"); expectEqual(anchor([msg("u1", role: "user", turn: 1, ts: tsBefore), msg("u2", role: "user", turn: 1, ts: tsAfter1), msg("u3", role: "user", turn: 1, ts: tsAfter2)], live: live1, queued: 2), 1, "2 queued user bubbles: live card stays above both"); expectEqual(anchor([ msg("u1", role: "user", turn: 1, ts: tsBefore), msg("a1", role: "assistant", turn: 1, ts: tsAfter1), msg("u2", role: "user", turn: 1, ts: tsAfter1), msg("a2", role: "assistant", turn: 1, ts: tsAfter2) ], live: live1, queued: 1), 1, "mid-turn assistant + queued user + mid-turn assistant: anchored right after u1")
        expectEqual(anchor([msg("a0", role: "assistant", turn: 0, ts: tsBefore), msg("u1", role: "user", turn: 1, ts: tsBefore)], live: live1, queued: 1), 2, "non-user queued job does not pull live card above u1"); expectEqual(anchor([msg("u1", role: "user", turn: 1, ts: tsBefore), msg("u2", role: "user", turn: 1, ts: tsAfter1)], live: nil, isBusy: true, queued: 1), 1, "live==nil busy fallback keeps card above queued bubble"); let afterInterrupted = [msg("u_fail", role: "user", turn: 1, ts: "2025-12-06T04:01:00.000Z"), msg("err1", role: "system", turn: 1, ts: "2025-12-06T04:02:00.000Z"), msg("u_retry", role: "user", turn: 1, ts: tsBefore)]; expectEqual(anchor(afterInterrupted, live: live1, queued: 0), 3, "after interrupted turn, live card stays below retry prompt when queued=0"); expectEqual(anchor(afterInterrupted, live: live1, queued: 1), 3, "after interrupted turn, non-user queued job does not pull live card above retry prompt"); expectEqual(anchor(afterInterrupted + [msg("a_retry", role: "assistant", turn: 1, ts: tsAfter1)], live: live1, queued: 0), 3, "after interrupted turn + mid-turn assistant, live card stays between retry prompt and assistant"); expectEqual(anchor(afterInterrupted + [msg("uq1", role: "user", turn: 1, ts: tsAfter1)], live: live1, queued: 1), 3, "after interrupted turn + queued user follow-up, live card stays between retry prompt and queued follow-up")
        expectEqual(anchor([msg("u1", role: "user", turn: 1, ts: "2025-12-06T04:01:00.000Z"), msg("u2", role: "user", turn: 1, ts: tsBefore)], live: live1, queued: 0), 2, "same-turn retry without system divider stays below latest user prompt when queued=0"); expectEqual(anchor([msg("u1", role: "user", turn: 1, ts: tsBefore), msg("uq1", role: "user", turn: 1, ts: tsAfter1)], live: live1, queued: 0), 1, "SSE race: queued user bubble created after live start anchors below live card even when queued=0"); let live2 = LiveTurn(turnId: "s1:2:\(tStart)", sessionId: "s1", turn: 2, startedAt: tStart); expectEqual(anchor([ msg("u1", role: "user", turn: 1, ts: "2025-12-06T04:01:00.000Z"), msg("a1", role: "assistant", turn: 1, ts: "2025-12-06T04:02:00.000Z"), msg("uq1", role: "user", turn: 2, ts: tsAfter1) ], live: live2, queued: 1), 2, "routine wakeup + queued user message after start anchors live card above queued bubble"); let retryHistory = [msg("u_fail", role: "user", turn: 3, ts: "2025-12-06T04:01:00.000Z"), msg("a_partial", role: "assistant", turn: 3, ts: "2025-12-06T04:01:30.000Z"), msg("err1", role: "system", turn: 3, ts: "2025-12-06T04:02:00.000Z"), msg("u_retry", role: "user", turn: 3, ts: tsBefore), msg("r_retry", role: "agent_reply", turn: 3, ts: tsAfter1)]; expectEqual(isRedundantAgentReply(retryHistory[4], in: retryHistory), false, "agent_reply after interrupted turn must not be shadowed by previous attempt assistant")
        expectEqual(pickLastPreviewMessage(from: retryHistory)?.id, "r_retry", "pickLastPreviewMessage keeps retry agent_reply instead of falling back to user prompt"); let interleavedOrder = orderMessagesForDisplay([msg("u1", role: "user", turn: 3), msg("a1", role: "assistant", turn: 3), msg("uq1", role: "user", turn: 3), msg("a2", role: "assistant", turn: 3), msg("r1", role: "agent_reply", turn: 3)]).map(\.id); expectEqual(interleavedOrder, ["u1", "r1", "a1", "uq1", "a2"], "orderMessagesForDisplay floats agent_reply above queued user bubble and same-turn assistants"); let turnZeroOrder = orderMessagesForDisplay([msg("a0", role: "assistant", session: "", turn: 0), msg("r0", role: "agent_reply", session: "", turn: 0)]).map(\.id); expectEqual(turnZeroOrder, ["a0", "r0"], "orderMessagesForDisplay does not float turn=0 agent_reply"); let subKinds = ["user", "steps", "user"]; expectEqual(findSubBotLiveInsertIndex( count: subKinds.count, isUserAt: { subKinds[$0] == "user" }, isRunContentAt: { subKinds[$0] == "steps" }, isBarrierAt: { subKinds[$0] == "assistant" || subKinds[$0] == "error" } ), 2, "sub-bot live status anchors above queued follow-up user prompt")
    }
    private static func makeTask(_ id: String, status: String) -> BotTask { BotTask(id: id, botId: "b1", kind: "worker", prompt: "do work", status: status) }; private static func testLiveActivityCloneTracker() { let tasks = [makeTask("t1", status: "running"), makeTask("t2", status: "queued"), makeTask("t3", status: "waiting_approval"), makeTask("t4", status: "waiting_question"), makeTask("t5", status: "waiting_takeover"), makeTask("t6", status: "waiting"), makeTask("t7", status: "paused_quota"), makeTask("t8", status: "completed"), makeTask("t9", status: "failed"), makeTask("t10", status: "cancelled")]; expectEqual(LiveActivityCloneTracker.activeCloneCount(in: tasks), 4, "only 4 active running/waiting-input clone statuses count (excluding queued)"); expectTrue(LiveActivityCloneTracker.shouldKeepBotActivityAlive(mainBusy: false, activeCloneCount: 1), "idle main + active clone stays alive"); expectTrue(LiveActivityCloneTracker.shouldKeepBotActivityAlive(mainBusy: true, activeCloneCount: 0), "busy main + 0 clones stays alive"); expectEqual(LiveActivityCloneTracker.shouldKeepBotActivityAlive(mainBusy: false, activeCloneCount: 0), false, "idle main + 0 clones ends activity") }
    private static func makeBotSnap(id: String, name: String, phase: String = "running", status: String = "Thinking…", startedAt: Double = 1000, steps: Int = 1, summary: String? = nil, tools: [String] = []) -> LiveActivityBotSnapshot { LiveActivityBotSnapshot(botId: id, botName: name, botAvatar: "pebble-1", botColor: "#7aaa98", phase: phase, statusText: status, startedAt: startedAt, stepCount: steps, activeTaskCount: 0, queuedCount: 0, summary: summary, recentTools: tools) }
    private static func testLiveActivityStatePlannerMultiBotAndReuse() {
        let single = LiveActivityStatePlanner.aggregateActive([makeBotSnap(id: "alpha", name: "Alpha", status: "Running bash", startedAt: 100, steps: 3, tools: ["read_file", "bash"])], now: 200); expectEqual(single?.totalActiveBots, 1, "single bot totalActiveBots=1"); expectEqual(single?.botId, "alpha", "single bot primary id"); expectEqual(single?.recentTools, ["read_file", "bash"], "single bot preserves recentTools"); let multi = LiveActivityStatePlanner.aggregateActive([ makeBotSnap(id: "gamma", name: "Gamma", startedAt: 130, steps: 2, tools: ["grep"]), makeBotSnap(id: "beta", name: "Beta", phase: "approval", status: "Approval required", startedAt: 120, steps: 4, summary: "bash: deploy"), makeBotSnap(id: "alpha", name: "Alpha", startedAt: 100, steps: 1, tools: ["read_file"]), makeBotSnap(id: "delta", name: "Delta", startedAt: 140, steps: 1), makeBotSnap(id: "epsilon", name: "Epsilon", startedAt: 150, steps: 1) ], now: 200)
        expectEqual(multi?.totalActiveBots, 5, "multi bot preserves full totalActiveBots=5"); expectEqual(multi?.bots.count, 4, "multi bot caps rendered items to 4"); expectEqual(multi?.phase, "approval", "multi bot elevates approval phase"); expectEqual(multi?.bots.map(\.botId), ["beta", "alpha", "gamma", "delta"], "approval bot first, then earliest startedAt"); expectEqual(multi?.startedAt, 100, "multi bot uses earliest startedAt"); expectEqual(multi?.stepCount, 9, "multi bot sums stepCount"); expectEqual(multi?.recentTools, nil, "multi bot omits recentTools to keep payload compact")
        if let single { expectEqual(LiveActivityStatePlanner.planActiveUpdate(hasReusableActivity: false, next: single, lastApplied: nil), .startNew, "no existing activity -> startNew"); expectEqual(LiveActivityStatePlanner.planActiveUpdate(hasReusableActivity: true, next: single, lastApplied: single), .noop, "identical active state -> noop"); let completed = LiveActivityStatePlanner.completedSnapshot(lastBot: makeBotSnap(id: "alpha", name: "Alpha", startedAt: 100, steps: 3), completedStatusText: "Completed", latestSummary: String(repeating: "a", count: 120)); expectEqual(completed.phase, "completed", "completed phase"); expectEqual(completed.totalActiveBots, 0, "completed clears totalActiveBots"); expectEqual(completed.summary?.count, 90, "completed summary capped at 90 chars"); if let nextBeta = LiveActivityStatePlanner.aggregateActive([makeBotSnap(id: "beta", name: "Beta", startedAt: 300, steps: 0)], now: 300) { expectEqual(LiveActivityStatePlanner.planActiveUpdate(hasReusableActivity: true, next: nextBeta, lastApplied: completed), .reuseExisting, "new turn during completed cooldown reuses existing activity") } }
    }
}
