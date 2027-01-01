import Foundation
#if canImport(AppKit)
import AppKit
typealias PlatformImage = NSImage
#elseif canImport(UIKit)
import UIKit
typealias PlatformImage = UIImage
#endif

@main
enum LiveActivityV2Tests {
    private static var passed = 0
    private static var failed = 0

    private static func expectEqual<T: Equatable>(_ actual: T, _ expected: T, _ label: String, file: StaticString = #file, line: UInt = #line) {
        if actual == expected {
            passed += 1
        } else {
            failed += 1
            fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected)\n  actual:   \(actual)\n", stderr)
        }
    }

    private static func expectTrue(_ cond: Bool, _ label: String, file: StaticString = #file, line: UInt = #line) {
        expectEqual(cond, true, label, file: file, line: line)
    }

    static func main() {
        testToolSemanticStateE1ClassificationAndL10n()
        testTextCompactionAndRedundancyFiltering()
        testSubBotSnapshotsSortingColorAndOverflow()
        testCrossBotCollabExcludedFromLiveActivityClones()
        testPlannerSingleAndMultiBotSubBotElevation()
        testContentStateSubBotCodableRoundTrip()
        testTakeoverPlannerBotAndSubBotIdentityAndTargetDisplay()
        testUnifiedSingleCardTakeoverWithOtherBotsAndDowngrade()
        testTakeoverReasonNoiseCompactionAndUnifiedJSONRoundTrip()
        testLiveActivityTokenRelayBufferingAndReconnectReplay()
        testPebbleHexEncoding()
        print("LiveActivityV2Tests: \(passed) passed, \(failed) failed")
        if failed > 0 { exit(1) }
    }

    private static func testToolSemanticStateE1ClassificationAndL10n() {
        // 1. Verify obsolete 1fps dot TTF files are removed
        for oldFont in ["PebbleDotsBright.ttf", "PebbleDotsMid.ttf", "PebbleDotsDim.ttf"] {
            let path = "apps/apple/PebbleLiveActivity/\(oldFont)"
            expectTrue(!FileManager.default.fileExists(atPath: path), "\(oldFont) removed in Tool-State E1")
        }

        // 2. Verify all 9 semantic tool states map to expected SF Symbols and l10n keys
        expectEqual(PebbleLiveActivityToolKind.thinking.sfSymbolName, "sparkles", "thinking SF Symbol")
        expectEqual(PebbleLiveActivityToolKind.searching.sfSymbolName, "magnifyingglass", "searching SF Symbol")
        expectEqual(PebbleLiveActivityToolKind.reading.sfSymbolName, "doc.text", "reading SF Symbol")
        expectEqual(PebbleLiveActivityToolKind.editing.sfSymbolName, "pencil.line", "editing SF Symbol")
        expectEqual(PebbleLiveActivityToolKind.terminal.sfSymbolName, "terminal", "terminal SF Symbol")
        expectEqual(PebbleLiveActivityToolKind.browsing.sfSymbolName, "globe", "browsing SF Symbol")
        expectEqual(PebbleLiveActivityToolKind.subBots.sfSymbolName, "square.stack.3d.up", "subBots SF Symbol")
        expectEqual(PebbleLiveActivityToolKind.extensionTool.sfSymbolName, "puzzlepiece.extension", "extension SF Symbol")
        expectEqual(PebbleLiveActivityToolKind.desktop.sfSymbolName, "display", "desktop SF Symbol")

        // 3. Verify comprehensive statusText -> PebbleLiveActivityToolKind classification
        let cases: [(String, Bool, Bool, Int, PebbleLiveActivityToolKind)] = [
            ("", false, false, 0, .thinking),
            ("Thinking…", false, false, 0, .thinking),
            ("Thinking...", false, false, 0, .thinking),
            ("正在思考…", false, false, 0, .thinking),
            ("Queued", false, false, 0, .thinking),
            ("Automation resumed", false, false, 0, .thinking),
            ("Running", false, false, 0, .thinking),
            ("Running", false, false, 2, .subBots),
            ("Running rg LiveActivity apps/apple", false, false, 0, .searching),
            ("Running grep -rn Pebble internal/", false, false, 0, .searching),
            ("Running batch_search", false, false, 0, .searching),
            ("Running glob **/*.swift", false, false, 0, .searching),
            ("Running memory_search", false, false, 0, .searching),
            ("Running read_file PebbleLiveActivityView.swift", false, false, 0, .reading),
            ("Running view_file DESIGN.md", false, false, 0, .reading),
            ("Running read_slices", false, false, 0, .reading),
            ("Running ls -la apps/apple", false, false, 0, .reading),
            ("Running edit_file PebbleLiveActivityView.swift", false, false, 0, .editing),
            ("Running write_file LiveActivityV2Tests.swift", false, false, 0, .editing),
            ("Running apply_patch", false, false, 0, .editing),
            ("Running MultiEdit", false, false, 0, .editing),
            ("Running bash", false, false, 0, .terminal),
            ("Running /bin/zsh -lc 'go test ./internal/push'", false, false, 0, .terminal),
            ("Running run_command", false, false, 0, .terminal),
            ("Running go test -race ./internal/push/...", false, false, 0, .terminal),
            ("Running xcodebuild -scheme Pebble", false, false, 0, .terminal),
            ("正在运行 git status", false, false, 0, .terminal),
            ("Running web_search ActivityKit HIG", false, false, 0, .browsing),
            ("Running WebFetch https://developer.apple.com", false, false, 0, .browsing),
            ("Running google:search", false, false, 0, .browsing),
            ("Running agent-browser", false, false, 0, .browsing),
            ("Running task", false, false, 1, .subBots),
            ("Running invoke_subagent", false, false, 1, .subBots),
            ("1 sub-bot working", false, false, 1, .subBots),
            ("2 sub-bots working", false, false, 2, .subBots),
            ("2 sub-bots · @audit: rg", false, false, 2, .subBots),
            ("2 个分身工作中", false, false, 2, .subBots),
            ("Running mcp__pebble__notify", false, false, 0, .extensionTool),
            ("Running custom_mcp__0af1:execute", false, false, 0, .extensionTool),
            ("Running lookup_skills", false, false, 0, .extensionTool),
            ("Running linear_create_issue", false, false, 0, .extensionTool),
            ("Running rg", false, true, 0, .subBots),
            ("Running", true, false, 0, .desktop)
        ]

        for (status, isDesk, isMulti, subCount, expected) in cases {
            let actual = PebbleLiveActivityToolKind.resolve(
                isDesktop: isDesk,
                isMultiBot: isMulti,
                statusText: status,
                activeSubBotCount: subCount
            )
            expectEqual(actual, expected, "classify(\"\(status)\", desk:\(isDesk), multi:\(isMulti), subs:\(subCount))")
        }

        // 4. Verify bilingual Localizable.strings coverage for every PebbleLiveActivityToolKind
        let enText = (try? String(contentsOfFile: "apps/apple/PebbleLiveActivity/en.lproj/Localizable.strings", encoding: .utf8)) ?? ""
        let zhText = (try? String(contentsOfFile: "apps/apple/PebbleLiveActivity/zh-Hans.lproj/Localizable.strings", encoding: .utf8)) ?? ""
        for kind in PebbleLiveActivityToolKind.allCases {
            let needle = "\"\(kind.l10nKey)\" ="
            expectTrue(enText.contains(needle), "en Localizable contains \(kind.l10nKey)")
            expectTrue(zhText.contains(needle), "zh-Hans Localizable contains \(kind.l10nKey)")
        }
        for zhExpected in ["思考中", "搜索中", "读取中", "编辑中", "执行命令", "浏览网页", "分身并行", "调用扩展"] {
            expectTrue(zhText.contains("\"\(zhExpected)\""), "zh-Hans contains short label \(zhExpected)")
        }
    }

    private static func testTextCompactionAndRedundancyFiltering() {
        // Prefix stripping (EN & ZH)
        expectEqual(PebbleLiveActivityText.stripRunningPrefix("Running go test ./internal/push"), "go test ./internal/push", "strip EN Running prefix")
        expectEqual(PebbleLiveActivityText.stripRunningPrefix("正在运行 git status"), "git status", "strip ZH running prefix")
        expectEqual(PebbleLiveActivityText.stripRunningPrefix("edit_file main.swift"), "edit_file main.swift", "preserve bare tool expression")

        // Redundant generic status detection
        expectTrue(PebbleLiveActivityText.isRedundantGenericStatus("", hasSubBots: false), "empty is redundant")
        expectTrue(PebbleLiveActivityText.isRedundantGenericStatus("Thinking…", hasSubBots: false), "Thinking is redundant")
        expectTrue(PebbleLiveActivityText.isRedundantGenericStatus("正在思考…", hasSubBots: false), "ZH Thinking is redundant")
        expectTrue(PebbleLiveActivityText.isRedundantGenericStatus("2 sub-bots working", hasSubBots: true), "sub-bot count redundant when sub-bot tray visible")
        expectTrue(PebbleLiveActivityText.isRedundantGenericStatus("2 个分身工作中", hasSubBots: true), "ZH sub-bot count redundant when sub-bot tray visible")
        expectTrue(!PebbleLiveActivityText.isRedundantGenericStatus("Running go test ./internal/push", hasSubBots: false), "concrete tool command is not redundant")

        // Deep path compaction & tool chip labeling
        expectEqual(
            PebbleLiveActivityText.compactActionTarget("Running read_file apps/apple/PebbleLiveActivity/PebbleLiveActivityView.swift"),
            "read_file · PebbleLiveActivityView.swift",
            "deep path compacted to readable filename"
        )
        expectEqual(
            PebbleLiveActivityText.compactActionTarget("Running go test ./internal/push"),
            "go test ./internal/push",
            "command with args preserved cleanly"
        )
        expectEqual(PebbleLiveActivityText.shortToolChipLabel("mcp__pebble__notify"), "notify", "MCP tool chip shortened")
        expectEqual(PebbleLiveActivityText.shortToolChipLabel("/bin/zsh -lc 'ls'"), "zsh", "path-prefixed shell chip shortened")
        expectEqual(PebbleLiveActivityText.shortToolChipLabel("default_api:read_file"), "read_file", "namespaced tool chip shortened")
    }

    private static func testSubBotSnapshotsSortingColorAndOverflow() {
        var t1 = BotTask(id: "t1", botId: "dev", kind: "worker", prompt: "UI pass", status: "running")
        t1.alias = "swift-ui"
        var t2 = BotTask(id: "t2", botId: "dev", kind: "worker", prompt: "Queue job", status: "queued")
        t2.title = "Run benchmarks"
        var t3 = BotTask(id: "t3", botId: "dev", kind: "worker", prompt: "Deploy", status: "waiting_approval")
        t3.alias = "@deploy"
        var t4 = BotTask(id: "t4", botId: "dev", kind: "worker", prompt: "Research", status: "running")
        t4.alias = "research"
        t4.tools = ["read_file push/types.go"]

        let res = LiveActivityCloneTracker.buildSubBotSnapshots(
            tasks: [t1, t2, t3, t4],
            liveToolsByTaskId: ["t1": "edit_file LiveActivityView"],
            taskApprovalSummaries: ["t3": "bash: systemctl restart"],
            parentBotColor: "#7aaa98"
        )
        expectEqual(res.totalActive, 3, "3 active sub-bots (queued t2 excluded)")
        expectEqual(res.blockedCount, 1, "1 blocked sub-bot")
        expectEqual(res.displayed.count, 3, "3 active sub-bots displayed")
        expectEqual(res.displayed.map(\.taskId), ["t3", "t1", "t4"], "blocked first, then running; queued excluded")
        expectEqual(res.displayed[0].label, "@deploy", "preserves @ prefix without doubling")
        expectEqual(res.displayed[0].phase, "approval", "blocked sub-bot phase=approval")
        expectEqual(res.displayed[0].statusText, "bash: systemctl restart", "approval summary surfaced")
        expectEqual(res.displayed[1].label, "@swift-ui", "adds @ prefix to bare alias")
        expectEqual(res.displayed[1].statusText, "edit_file LiveActivityView", "live tool surfaced")
        expectEqual(res.displayed[2].statusText, "read_file push/types.go", "fallback last tool surfaced")
        for sub in res.displayed {
            expectTrue(sub.color != "#7aaa98", "sub-bot color contrasts with parent bot color")
        }

        // Regression: 2 running + 8 queued (waiting_deps) must count as 2 active sub-bots, never 10.
        var mixed2And8: [BotTask] = [
            BotTask(id: "r1", botId: "forge", kind: "worker", prompt: "Merge", status: "running"),
            BotTask(id: "r2", botId: "forge", kind: "worker", prompt: "Ripple", status: "running"),
        ]
        var queuedOnly: [BotTask] = []
        for idx in 1...8 {
            var q = BotTask(id: "q\(idx)", botId: "forge", kind: "worker", prompt: "Dep \(idx)", status: "queued")
            q.currentAction = "waiting_deps"
            q.dependsOn = ["r1"]
            q.waitingOnDeps = ["r1"]
            mixed2And8.append(q)
            queuedOnly.append(q)
        }
        expectEqual(LiveActivityCloneTracker.activeCloneCount(in: mixed2And8), 2, "2 running + 8 queued waiting_deps -> activeCloneCount=2")
        let snap2And8 = LiveActivityCloneTracker.buildSubBotSnapshots(tasks: mixed2And8)
        expectEqual(snap2And8.totalActive, 2, "2 running + 8 queued waiting_deps -> totalActive=2")
        expectEqual(snap2And8.displayed.map(\.taskId), ["r1", "r2"], "only running tasks included in Live Activity snapshots")
        expectEqual(LiveActivityCloneTracker.activeCloneCount(in: queuedOnly), 0, "queued waiting_deps only -> activeCloneCount=0")
    }

    private static func testCrossBotCollabExcludedFromLiveActivityClones() {
        let collabJSON = """
        {
          "id": "tsk_cb_1",
          "botId": "worker",
          "kind": "worker",
          "title": "Async collab",
          "prompt": "Check logs",
          "status": "running",
          "replyToBotId": "flint",
          "replyDelivery": "wake"
        }
        """
        let blankCollabJSON = """
        {
          "id": "tsk_reg_1",
          "botId": "worker",
          "kind": "worker",
          "prompt": "Regular subtask",
          "status": "running",
          "replyToBotId": "   "
        }
        """
        do {
            let collab = try JSONDecoder().decode(BotTask.self, from: Data(collabJSON.utf8))
            expectEqual(collab.replyToBotId, "flint", "decoded replyToBotId")
            expectEqual(collab.replyDelivery, "wake", "decoded replyDelivery")
            expectTrue(collab.isCrossBotCollab, "non-blank replyToBotId marks cross-bot collab")
            expectTrue(!LiveActivityCloneTracker.isActiveClone(collab), "running cross-bot task is not active clone")

            var collabBlocked = collab
            collabBlocked.id = "tsk_cb_2"
            collabBlocked.status = "waiting_approval"
            expectTrue(!LiveActivityCloneTracker.isActiveClone(collabBlocked), "blocked cross-bot task is not active clone")
            expectTrue(!LiveActivityCloneTracker.isBlockedClone(collabBlocked), "blocked cross-bot task is not blocked clone")

            let regular = try JSONDecoder().decode(BotTask.self, from: Data(blankCollabJSON.utf8))
            expectTrue(!regular.isCrossBotCollab, "whitespace replyToBotId is treated as regular sub-task")
            expectTrue(LiveActivityCloneTracker.isActiveClone(regular), "regular running sub-task remains active clone")

            var regularBlocked = BotTask(id: "tsk_reg_2", botId: "worker", kind: "desktop", prompt: "Login", status: "waiting_takeover")
            regularBlocked.alias = "desk"

            let mixed = [collab, collabBlocked, regular, regularBlocked]
            expectEqual(LiveActivityCloneTracker.activeCloneCount(in: mixed), 2, "activeCloneCount excludes cross-bot tasks")
            expectEqual(LiveActivityCloneTracker.blockedCloneCount(in: mixed), 1, "blockedCloneCount excludes cross-bot tasks")

            let snap = LiveActivityCloneTracker.buildSubBotSnapshots(tasks: mixed)
            expectEqual(snap.totalActive, 2, "buildSubBotSnapshots totalActive excludes cross-bot tasks")
            expectEqual(snap.blockedCount, 1, "buildSubBotSnapshots blockedCount excludes cross-bot tasks")
            expectEqual(snap.displayed.map(\.taskId), ["tsk_reg_2", "tsk_reg_1"], "displayed sub-bots contain only regular sub-tasks")

            let collabOnlySnap = LiveActivityCloneTracker.buildSubBotSnapshots(tasks: [collab, collabBlocked])
            expectEqual(collabOnlySnap.totalActive, 0, "cross-bot only tasks produce zero active clones")
            expectTrue(collabOnlySnap.displayed.isEmpty, "cross-bot only tasks produce empty displayed list")
        } catch {
            expectTrue(false, "BotTask cross-bot JSON decode failed: \(error)")
        }
    }

    private static func testPlannerSingleAndMultiBotSubBotElevation() {
        let subBlocked = LiveActivitySubBotSnapshot(
            taskId: "t-apr",
            label: "@deploy",
            avatar: nil,
            color: "#d9774b",
            phase: "approval",
            statusText: "bash: systemctl restart"
        )
        let subRunning = LiveActivitySubBotSnapshot(
            taskId: "t-run",
            label: "@audit",
            avatar: nil,
            color: "#5b8bb5",
            phase: "running",
            statusText: "grep /var/log"
        )
        let botA = LiveActivityBotSnapshot(
            botId: "ops",
            botName: "Ops Agent",
            botAvatar: "pebble-1",
            botColor: "#d9774b",
            phase: "running",
            statusText: "Running check",
            startedAt: 200,
            stepCount: 4,
            activeTaskCount: 4,
            queuedCount: 0,
            summary: nil,
            recentTools: ["grep"],
            subBots: [subBlocked, subRunning],
            blockedSubBotCount: 1
        )
        let single = LiveActivityStatePlanner.aggregateActive([botA], now: 250)
        expectEqual(single?.phase, "approval", "blocked sub-bot elevates single-bot session phase to approval")
        expectEqual(single?.subBots?.count, 2, "single-bot preserves subBots list")
        expectEqual(single?.overflowSubBotCount, 2, "single-bot computes overflowSubBotCount = 4 - 2 = 2")
        expectEqual(single?.blockedSubBotCount, 1, "single-bot preserves blockedSubBotCount = 1")

        let botB = LiveActivityBotSnapshot(
            botId: "dev",
            botName: "Pebble Dev",
            botAvatar: "pebble-4",
            botColor: "#7aaa98",
            phase: "running",
            statusText: "Running go test",
            startedAt: 100,
            stepCount: 2,
            activeTaskCount: 2,
            queuedCount: 0,
            summary: nil,
            recentTools: ["bash"],
            subBots: [subRunning],
            blockedSubBotCount: 0
        )
        let multi = LiveActivityStatePlanner.aggregateActive([botB, botA], now: 250)
        expectEqual(multi?.phase, "approval", "blocked sub-bot elevates multi-bot session phase")
        expectEqual(multi?.bots.map(\.botId), ["ops", "dev"], "bot with blocked sub-bot sorted first ahead of earlier bot")
        expectEqual(multi?.activeTaskCount, 6, "multi-bot sums active sub-bot count across bots")
        expectEqual(multi?.blockedSubBotCount, 1, "multi-bot sums blocked sub-bot count")
        expectEqual(multi?.subBots, nil, "multi-bot omits top-level subBots array for compact APNs payload")
    }

    private static func testContentStateSubBotCodableRoundTrip() {
        let goJSON = """
        {
          "phase": "approval",
          "statusText": "Running go test ./internal/mesh",
          "stepCount": 5,
          "startedAt": 1765857600.0,
          "activeTaskCount": 4,
          "botId": "dev",
          "botName": "Pebble Dev",
          "botColor": "#7aaa98",
          "subBots": [
            {
              "taskId": "t3",
              "label": "@deploy",
              "color": "#d9774b",
              "phase": "approval",
              "statusText": "bash: systemctl restart"
            },
            {
              "taskId": "t1",
              "label": "@swift-ui",
              "color": "#5b8bb5",
              "phase": "running",
              "statusText": "edit_file LiveActivityView"
            }
          ],
          "overflowSubBotCount": 2,
          "blockedSubBotCount": 1
        }
        """
        do {
            let decoded = try JSONDecoder().decode(PebbleActivityAttributes.ContentState.self, from: Data(goJSON.utf8))
            expectEqual(decoded.subBots?.count, 2, "decoded 2 Go APNs subBots")
            expectEqual(decoded.subBots?.first?.label, "@deploy", "decoded first subBot label")
            expectEqual(decoded.overflowSubBotCount, 2, "decoded overflowSubBotCount")
            expectEqual(decoded.blockedSubBotCount, 1, "decoded blockedSubBotCount")
        } catch {
            expectTrue(false, "ContentState decode Go JSON failed: \(error)")
        }
    }

    private static func testTakeoverPlannerBotAndSubBotIdentityAndTargetDisplay() {
        var subTask = BotTask(id: "tsk_ph_1", botId: "beacon", kind: "desktop", prompt: "Login PostHog", status: "waiting_takeover")
        subTask.alias = "posthog"
        let subReq = TakeoverRequest(
            id: "to_ph_1",
            target: "host:predator-a0c1",
            targetName: "Predator",
            botId: "beacon",
            botName: "Beacon",
            taskId: "tsk_ph_1",
            deviceId: "host:predator-a0c1",
            reason: "PostHog CAPTCHA required",
            app: "Chrome",
            createdAt: nil
        )
        let builtSub = LiveActivityTakeoverPlanner.buildSnapshot(
            item: subReq,
            botName: "Beacon",
            botAvatar: "pebble-2",
            botColor: "#c4605e",
            task: subTask,
            startedAt: 1_767_183_960
        )
        expectEqual(builtSub.target, "host:predator-a0c1", "sub-bot takeover keeps target key")
        expectEqual(builtSub.phase, "takeover", "takeover snapshot phase=takeover")
        expectEqual(builtSub.botId, "beacon", "takeover snapshot botId=beacon")
        expectEqual(builtSub.botName, "Beacon", "takeover snapshot botName=Beacon")
        expectEqual(builtSub.botAvatar, "pebble-2", "takeover snapshot botAvatar=pebble-2")
        expectEqual(builtSub.botColor, "#c4605e", "takeover snapshot botColor=#c4605e")
        expectEqual(builtSub.targetName, "Predator", "takeover snapshot targetName=Predator")
        expectEqual(builtSub.takeoverReason, "PostHog CAPTCHA required", "takeover snapshot reason matches")
        expectEqual(builtSub.subBots?.count, 1, "sub-bot takeover carries 1 SubBotSnapshot")
        expectEqual(builtSub.subBots?.first?.taskId, "tsk_ph_1", "sub-bot taskId matches")
        expectEqual(builtSub.subBots?.first?.label, "@posthog", "sub-bot label uses @alias")
        expectEqual(builtSub.subBots?.first?.phase, "takeover", "sub-bot phase=takeover")
        expectTrue(builtSub.subBots?.first?.color != "#c4605e", "sub-bot color contrasts with parent coral red")

        let mainReq = TakeoverRequest(
            id: "to_main_1",
            target: "local",
            targetName: "Mac mini",
            botId: "beacon",
            botName: "Beacon",
            taskId: nil,
            deviceId: "local",
            reason: "Scan QR",
            app: nil,
            createdAt: nil
        )
        let builtMain = LiveActivityTakeoverPlanner.buildSnapshot(
            item: mainReq,
            botName: "Beacon",
            botAvatar: "pebble-2",
            botColor: "#c4605e",
            task: nil,
            startedAt: 1_767_183_960
        )
        expectEqual(builtMain.target, "local", "main takeover target=local")
        expectEqual(builtMain.targetName, "Mac mini", "main takeover uses friendly targetName")
        expectEqual(builtMain.subBots, nil, "main takeover has no subBots")

        let goTakeoverJSON = """
        {
          "phase": "takeover",
          "statusText": "Waiting for takeover",
          "stepCount": 0,
          "startedAt": 1767183960.0,
          "takeoverReason": "PostHog CAPTCHA required",
          "activeTaskCount": 1,
          "botId": "beacon",
          "botName": "Beacon",
          "botAvatar": "pebble-2",
          "botColor": "#c4605e",
          "targetName": "Predator",
          "subBots": [
            {
              "taskId": "tsk_ph_1",
              "label": "@posthog",
              "color": "#5b8bb5",
              "phase": "takeover",
              "statusText": "PostHog CAPTCHA required"
            }
          ],
          "blockedSubBotCount": 1
        }
        """
        do {
            let decoded = try JSONDecoder().decode(PebbleActivityAttributes.ContentState.self, from: Data(goTakeoverJSON.utf8))
            expectEqual(decoded.botId, "beacon", "decoded takeover Go botId")
            expectEqual(decoded.botColor, "#c4605e", "decoded takeover Go botColor")
            expectEqual(decoded.targetName, "Predator", "decoded takeover Go targetName")
            expectEqual(decoded.subBots?.first?.label, "@posthog", "decoded takeover Go subBot label")
        } catch {
            expectTrue(false, "takeover ContentState Go JSON decode failed: \(error)")
        }
    }

    private static func testLiveActivityTokenRelayBufferingAndReconnectReplay() {
        var relay = LiveActivityTokenRelayState()

        // 1. Token observed before hub connection is configured must be buffered, not dropped.
        expectTrue(relay.recordToken(key: "bots", token: "act-hex-1"), "records initial activity token before connect")
        expectEqual(relay.pendingTokensToReport().map(\.token), ["act-hex-1"], "buffered token awaits connection")

        // 2. Connecting to hub A requires device registration and reports buffered token.
        relay.onConnectionConfigured(base: "https://hub-a.local")
        expectTrue(relay.needsRegistration(for: "https://hub-a.local"), "new hub requires push registration first")
        expectEqual(relay.pendingTokensToReport().map(\.key), ["bots"], "pending token preserved after configureConnection")

        relay.markRegistered(base: "https://hub-a.local")
        expectTrue(!relay.needsRegistration(for: "https://hub-a.local"), "registration tracked for hub A")
        relay.markReported(key: "bots", token: "act-hex-1")
        expectTrue(relay.pendingTokensToReport().isEmpty, "reported token cleared from pending list")
        expectTrue(!relay.recordToken(key: "bots", token: "act-hex-1"), "identical token is deduplicated")

        // 3. Reconnecting or failing over to hub B clears reported cache and replays active token.
        relay.onConnectionConfigured(base: "https://hub-b.local")
        expectTrue(relay.needsRegistration(for: "https://hub-b.local"), "hub B requires fresh registration")
        expectEqual(relay.pendingTokensToReport().map(\.token), ["act-hex-1"], "active token replayed on hub switch")
        relay.markRegistered(base: "https://hub-b.local")
        relay.markReported(key: "bots", token: "act-hex-1")

        // 4. Clearing an ended activity token reports empty once and does not linger on later reconnects.
        expectTrue(relay.recordToken(key: "bots", token: ""), "clearing previously reported token sends clear request")
        expectEqual(relay.pendingTokensToReport().map(\.token), [""], "pending clear queued")
        relay.markReported(key: "bots", token: "")
        expectTrue(relay.pendingTokensToReport().isEmpty, "cleared token removed")
        relay.onConnectionConfigured(base: "https://hub-c.local")
        expectTrue(relay.pendingTokensToReport().isEmpty, "cleared token is not replayed after reconnect")
    }

    private static func testPebbleHexEncoding() {
        expectEqual(PebbleHex.encode(Data()), "", "empty data encodes to empty string")
        expectEqual(PebbleHex.encode(Data([0x00])), "00", "single zero byte encodes with leading zero")
        expectEqual(PebbleHex.encode(Data([0x00, 0x0f, 0x10, 0xab, 0xff])), "000f10abff", "edge bytes encode lowercase hex")
        let bytes = Data((0..<32).map { UInt8(($0 * 37 + 13) & 0xFF) })
        let expected = bytes.map { String(format: "%02x", $0) }.joined()
        expectEqual(PebbleHex.encode(bytes), expected, "32-byte token matches String(format:)")
    }

    private static func testUnifiedSingleCardTakeoverWithOtherBotsAndDowngrade() {
        let forgeBot = LiveActivityBotSnapshot(
            botId: "forge",
            botName: "Forge",
            botAvatar: "pebble-1",
            botColor: "#d9774b",
            phase: "running",
            statusText: "Running go test",
            startedAt: 100,
            stepCount: 3,
            activeTaskCount: 1,
            queuedCount: 0,
            summary: nil,
            recentTools: ["go test"],
            subBots: [],
            blockedSubBotCount: 0
        )
        let prismBot = LiveActivityBotSnapshot(
            botId: "prism",
            botName: "Prism",
            botAvatar: "pebble-3",
            botColor: "#5b8bb5",
            phase: "running",
            statusText: "Thinking…",
            startedAt: 120,
            stepCount: 1,
            activeTaskCount: 0,
            queuedCount: 0,
            summary: nil,
            recentTools: [],
            subBots: [],
            blockedSubBotCount: 0
        )
        let beaconBot = LiveActivityBotSnapshot(
            botId: "beacon",
            botName: "Beacon",
            botAvatar: "pebble-2",
            botColor: "#c4605e",
            phase: "approval",
            statusText: "Waiting for takeover",
            startedAt: 110,
            stepCount: 2,
            activeTaskCount: 1,
            queuedCount: 0,
            summary: nil,
            recentTools: [],
            subBots: [],
            blockedSubBotCount: 1
        )
        var subTask = BotTask(id: "tsk_ph_uni", botId: "beacon", kind: "desktop", prompt: "Login", status: "waiting_takeover")
        subTask.alias = "posthog"
        let req = TakeoverRequest(
            id: "to_uni",
            target: "host:predator-a0c1",
            targetName: "Predator",
            botId: "beacon",
            botName: "Beacon",
            taskId: "tsk_ph_uni",
            deviceId: "host:predator-a0c1",
            reason: "Solve CAPTCHA at https://us.posthog.com/login?next=/project/12345 (/Users/zippy/Library/Application Support/bot-hub/profile)",
            app: "Chrome",
            createdAt: nil
        )
        let takeoverSnap = LiveActivityTakeoverPlanner.buildSnapshot(
            item: req,
            botName: "Beacon",
            botAvatar: "pebble-2",
            botColor: "#c4605e",
            task: subTask,
            startedAt: 130
        )

        // 1. Both takeover + running bots merge into a SINGLE unified session snapshot with takeover pinned on top.
        let unified = LiveActivityStatePlanner.aggregateUnified(
            takeovers: [takeoverSnap],
            bots: [forgeBot, prismBot, beaconBot],
            now: 140
        )
        expectEqual(unified?.phase, "takeover", "unified phase is takeover")
        expectEqual(unified?.botId, "beacon", "primary takeover bot is beacon")
        expectEqual(unified?.takeoverTarget, "host:predator-a0c1", "unified carries takeoverTarget")
        expectEqual(unified?.targetName, "Predator", "unified carries targetName")
        expectEqual(unified?.takeoverCount, 1, "unified carries takeoverCount=1")
        expectEqual(unified?.totalActiveBots, 2, "unified excludes takeover bot from other active bots count")
        expectEqual(unified?.bots.map(\.botId), ["forge", "prism"], "unified summarizes other active bots")
        expectEqual(unified?.subBots?.first?.label, "@posthog", "unified preserves takeover sub-bot")
        let reason = unified?.takeoverReason ?? ""
        expectTrue(!reason.contains("https://") && !reason.contains("/Users/zippy"), "unified strips URL/path noise from reason: \(reason)")
        expectTrue(reason.contains("us.posthog.com"), "unified retains clean domain in reason: \(reason)")

        // 2. Takeover-only (no other running bots) produces clean single-card takeover with 0 other bots.
        let takeoverOnly = LiveActivityStatePlanner.aggregateUnified(
            takeovers: [takeoverSnap],
            bots: [],
            now: 140
        )
        expectEqual(takeoverOnly?.phase, "takeover", "takeover-only phase=takeover")
        expectEqual(takeoverOnly?.totalActiveBots, 0, "takeover-only has 0 other bots")
        expectTrue(takeoverOnly?.bots.isEmpty == true, "takeover-only bots array is empty")

        // 3. Clearing takeover while other bots remain immediately downgrades back to running multi-bot card.
        let downgraded = LiveActivityStatePlanner.aggregateUnified(
            takeovers: [],
            bots: [forgeBot, prismBot],
            now: 150
        )
        expectEqual(downgraded?.phase, "running", "clearing takeover with active bots downgrades to running")
        expectEqual(downgraded?.totalActiveBots, 2, "downgraded preserves 2 running bots")
        expectEqual(downgraded?.takeoverTarget, nil, "downgraded clears takeoverTarget")

        // 4. Clearing takeover with NO other active bots returns nil (triggering immediate end).
        let idle = LiveActivityStatePlanner.aggregateUnified(takeovers: [], bots: [], now: 160)
        expectEqual(idle, nil, "clearing takeover with no active bots yields nil for immediate dismissal")
    }

    private static func testTakeoverReasonNoiseCompactionAndUnifiedJSONRoundTrip() {
        let noisy = "Please complete 2FA at https://www.github.com/sessions/two-factor/app?return_to=%2Fsettings (/Users/zippy/Library/Application Support/bot-hub/browser/default)"
        let cleanPlanner = LiveActivityTakeoverPlanner.compactReason(noisy)
        let cleanWidget = PebbleLiveActivityText.compactTakeoverReason(noisy)
        expectEqual(cleanPlanner, cleanWidget, "planner and widget takeover reason compaction stay identical")
        expectTrue(!cleanWidget.contains("https://") && !cleanWidget.contains("return_to") && !cleanWidget.contains("/Users/zippy"), "stripped noisy URL query and path: \(cleanWidget)")
        expectTrue(cleanWidget.contains("github.com"), "kept readable host: \(cleanWidget)")
        expectEqual(PebbleLiveActivityText.compactTakeoverReason("Scan QR code"), "Scan QR code", "short clean reason stays untouched")

        let unifiedGoJSON = """
        {
          "phase": "takeover",
          "statusText": "Waiting for takeover",
          "stepCount": 4,
          "startedAt": 1767183960.0,
          "takeoverReason": "Solve CAPTCHA at us.posthog.com",
          "takeoverTarget": "host:predator-a0c1",
          "takeoverCount": 2,
          "activeTaskCount": 1,
          "botId": "beacon",
          "botName": "Beacon",
          "botAvatar": "pebble-2",
          "botColor": "#c4605e",
          "targetName": "Predator",
          "bots": [
            {
              "botId": "forge",
              "botName": "Forge",
              "botAvatar": "pebble-1",
              "botColor": "#d9774b",
              "phase": "running",
              "statusText": "Running go test",
              "startedAt": 1767183900.0
            }
          ],
          "totalActiveBots": 2,
          "subBots": [
            {
              "taskId": "tsk_ph_1",
              "label": "@posthog",
              "color": "#5b8bb5",
              "phase": "takeover",
              "statusText": "Solve CAPTCHA at us.posthog.com"
            }
          ],
          "blockedSubBotCount": 1
        }
        """
        do {
            let decoded = try JSONDecoder().decode(PebbleActivityAttributes.ContentState.self, from: Data(unifiedGoJSON.utf8))
            expectEqual(decoded.phase, "takeover", "decoded unified takeover phase")
            expectEqual(decoded.takeoverTarget, "host:predator-a0c1", "decoded unified takeoverTarget")
            expectEqual(decoded.takeoverCount, 2, "decoded unified takeoverCount")
            expectEqual(decoded.totalActiveBots, 2, "decoded unified other bots count")
            expectEqual(decoded.bots?.first?.botName, "Forge", "decoded unified other bot item")
            expectEqual(decoded.subBots?.first?.label, "@posthog", "decoded unified subBot")
        } catch {
            expectTrue(false, "unified takeover ContentState decode failed: \(error)")
        }

        let enText = (try? String(contentsOfFile: "apps/apple/PebbleLiveActivity/en.lproj/Localizable.strings", encoding: .utf8)) ?? ""
        let zhText = (try? String(contentsOfFile: "apps/apple/PebbleLiveActivity/zh-Hans.lproj/Localizable.strings", encoding: .utf8)) ?? ""
        for key in ["la.takeover.otherBotsOne", "la.takeover.otherBotsMany", "la.takeover.moreCount"] {
            let needle = "\"\(key)\" ="
            expectTrue(enText.contains(needle), "en Localizable contains \(key)")
            expectTrue(zhText.contains(needle), "zh-Hans Localizable contains \(key)")
        }
    }
}
