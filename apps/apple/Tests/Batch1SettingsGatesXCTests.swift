import XCTest
@testable import Pebble

final class Batch1SettingsGatesXCTests: XCTestCase {
    private let mockStrings: [String: String] = [
        "permMode_auto": "Auto",
        "permMode_ask": "Ask",
        "permMode_plan": "Plan",
        "deviceGatesAdminOnlyHint": "Only an administrator or full-access device can change device gates.",
        "deviceGateUnsupportedNode": "This node version does not support remote gate updates. Upgrade it first.",
        "saveFailed": "Save failed",
        "taskPermClampedBanner": "Permissions capped on {device}: {requested} → {effective}",
        "taskPermClampedParentBanner": "Permissions capped by parent task: {requested} → {effective}",
        "taskPermClampedBadge": "Capped: {effective}",
        "taskPermClampedDetail": "{effective} (capped from {requested} by {device})",
        "permMode": "Permission mode",
    ]

    private func translate(_ key: String, _ vars: [String: Any] = [:]) -> String {
        let raw = mockStrings[key] ?? key
        return vars.isEmpty ? raw : L.interpolate(raw, vars: vars, lang: "en")
    }

    // MARK: - 1.1 Global Default Engine & Model Inheritance

    func testBotStatusHarnessInheritedDecodingAndResolution() throws {
        let json = """
        {
          "id": "bot-alpha",
          "name": "Alpha",
          "harness": "claude",
          "harnessInherited": true,
          "model": "claude-sonnet-4",
          "modelInherited": true,
          "coordinatorCanApprove": null,
          "effectiveCoordinatorCanApprove": true
        }
        """
        let bot = try JSONDecoder().decode(BotStatus.self, from: Data(json.utf8))
        XCTAssertEqual(bot.harnessInherited, true)
        XCTAssertEqual(bot.modelInherited, true)
        XCTAssertNil(bot.coordinatorCanApprove)
        XCTAssertEqual(bot.effectiveCoordinatorCanApprove, true)

        let settings = SettingsData(
            defaultHarness: "codex",
            defaultModel: "o3-high",
            defaultModels: ["claude": "claude-sonnet-4", "codex": "o3-high"]
        )
        XCTAssertEqual(resolveExplicitBotHarness(bot), "")
        XCTAssertEqual(resolveEffectiveBotHarness(bot, settings: settings), "codex")
        XCTAssertFalse(isBotCustomHarness(bot, settings: settings))
        XCTAssertFalse(isBotOverridingGlobalEngineOrModel(bot, settings: settings))
        // When modelInherited == true, resolveEffectiveBotModel must prefer live settings over stale bot.model.
        XCTAssertEqual(resolveEffectiveBotModel(bot, settings: settings), "o3-high")
    }

    func testCustomHarnessAndCustomModelOverrideDetection() {
        let settings = SettingsData(
            defaultHarness: "claude",
            defaultModel: "claude-sonnet-4",
            defaultModels: ["claude": "claude-sonnet-4", "codex": "o3"]
        )
        let customHarnessBot = BotStatus(
            id: "bot-codex",
            harness: "codex",
            model: "",
            harnessInherited: false,
            modelInherited: true
        )
        XCTAssertEqual(resolveExplicitBotHarness(customHarnessBot), "codex")
        XCTAssertEqual(resolveEffectiveBotHarness(customHarnessBot, settings: settings), "codex")
        XCTAssertTrue(isBotCustomHarness(customHarnessBot, settings: settings))
        XCTAssertTrue(isBotOverridingGlobalEngineOrModel(customHarnessBot, settings: settings))
        XCTAssertEqual(resolveEffectiveBotModel(customHarnessBot, settings: settings), "o3")

        let customModelBot = BotStatus(
            id: "bot-opus",
            harness: "claude",
            model: "claude-opus-4",
            harnessInherited: true,
            modelInherited: false
        )
        XCTAssertFalse(isBotCustomHarness(customModelBot, settings: settings))
        XCTAssertTrue(isBotOverridingGlobalEngineOrModel(customModelBot, settings: settings))
        XCTAssertEqual(resolveEffectiveBotModel(customModelBot, settings: settings), "claude-opus-4")
    }

    func testBuildGlobalDefaultModelPatchPreservesPerEngineMap() {
        let withModel = buildGlobalDefaultModelPatch(harnessId: " codex ", modelId: " o3-high ")
        XCTAssertEqual(withModel.defaultHarness, "codex")
        XCTAssertEqual(withModel.defaultModel, "o3-high")
        XCTAssertEqual(withModel.defaultModelsPatch, ["codex": "o3-high"])

        let clearedModel = buildGlobalDefaultModelPatch(harnessId: "claude", modelId: "  ")
        XCTAssertEqual(clearedModel.defaultHarness, "claude")
        XCTAssertEqual(clearedModel.defaultModel, "")
        XCTAssertEqual(clearedModel.defaultModelsPatch, ["claude": ""])
    }

    // MARK: - 1.2 Device Gates & Remote Permission Clamp

    func testDeviceGatesDecodingAndPolicyHelpers() throws {
        let nodeSnapJSON = """
        {
          "id": "mac-mini",
          "name": "Mac mini",
          "priorityTier": "standard",
          "permissions": ["agent", "files"],
          "permissionsExplicit": true,
          "maxPermissionMode": "ask"
        }
        """
        let snap = try JSONDecoder().decode(NodeSettingsSnapshot.self, from: Data(nodeSnapJSON.utf8))
        XCTAssertEqual(snap.permissions, ["agent", "files"])
        XCTAssertEqual(snap.permissionsExplicit, true)
        XCTAssertEqual(snap.maxPermissionMode, "ask")

        let hostJSON = """
        {
          "hostId": "mac-mini",
          "name": "Mac mini",
          "priority": 1,
          "rank": 1,
          "isSelf": false,
          "roleState": "active",
          "online": true,
          "permissions": [],
          "maxPermissionMode": "plan"
        }
        """
        let host = try JSONDecoder().decode(ClusterHostView.self, from: Data(hostJSON.utf8))
        XCTAssertEqual(host.permissions, [])
        XCTAssertEqual(host.maxPermissionMode, "plan")

        // Nil permissions defaults to all four capabilities; explicit empty array means all disabled.
        XCTAssertEqual(DeviceGatesPolicy.effectivePermissions(raw: nil), ["agent", "exec", "files", "desktop"])
        XCTAssertEqual(DeviceGatesPolicy.effectivePermissions(raw: []), [])
        XCTAssertEqual(DeviceGatesPolicy.normalizeMaxPermMode("ASK"), "ask")
        XCTAssertEqual(DeviceGatesPolicy.normalizeMaxPermMode("plan"), "plan")
        XCTAssertEqual(DeviceGatesPolicy.normalizeMaxPermMode("auto"), "")
        XCTAssertEqual(DeviceGatesPolicy.normalizeMaxPermMode(""), "")

        let toggledOff = DeviceGatesPolicy.togglePermission(current: ["agent", "exec", "files", "desktop"], perm: "exec", enabled: false)
        XCTAssertEqual(toggledOff, ["agent", "files", "desktop"])
        let toggledOn = DeviceGatesPolicy.togglePermission(current: ["files"], perm: "agent", enabled: true)
        XCTAssertEqual(toggledOn, ["agent", "files"])

        let soleHost = MeshPeerItem(
            id: "mac-mini",
            name: "Mac mini",
            isSelf: true,
            online: true,
            os: "darwin",
            arch: "arm64",
            scheduleMode: "auto",
            scheduleRank: 1,
            priorityTier: "primary",
            permissions: ["agent", "exec"]
        )
        let clientPeer = MeshPeerItem(
            id: "iphone",
            name: "iPhone",
            isSelf: false,
            online: true,
            os: "ios",
            arch: "arm64",
            scheduleMode: "client_only",
            scheduleRank: 0,
            priorityTier: "client_only"
        )
        XCTAssertEqual(DeviceGatesPolicy.countOnlineExecutableHosts([soleHost, clientPeer]), 1)
        XCTAssertTrue(DeviceGatesPolicy.wouldLeaveNoExecutableHost(peer: soleHost, patch: PeerGatesPatch(priorityTier: "client_only"), onlineExecutableHostCount: 1))
        XCTAssertTrue(DeviceGatesPolicy.wouldLeaveNoExecutableHost(peer: soleHost, patch: PeerGatesPatch(permissions: ["exec"]), onlineExecutableHostCount: 1))
        XCTAssertFalse(DeviceGatesPolicy.wouldLeaveNoExecutableHost(peer: soleHost, patch: PeerGatesPatch(maxPermissionMode: "ask"), onlineExecutableHostCount: 1))
        XCTAssertFalse(DeviceGatesPolicy.wouldLeaveNoExecutableHost(peer: soleHost, patch: PeerGatesPatch(priorityTier: "client_only"), onlineExecutableHostCount: 2))
        XCTAssertTrue(DeviceGatesPolicy.canEditGates(for: clientPeer))
    }

    func testPeerGatesAPIPathAndBodyAndErrorFormatting() {
        XCTAssertEqual(APIClient.peerGatesPath(peerId: "mac-mini", isSelf: true, sourceKind: "host"), "/api/cluster/hosts/local")
        XCTAssertEqual(APIClient.peerGatesPath(peerId: "mac-mini", isSelf: false, sourceKind: "host"), "/api/cluster/hosts/mac-mini")
        XCTAssertEqual(APIClient.peerGatesPath(peerId: "thin/node 1", isSelf: false, sourceKind: "node"), "/api/nodes/thin%2Fnode%201")

        let patch = PeerGatesPatch(
            priorityTier: "standard",
            permissions: ["agent", "files"],
            maxPermissionMode: "ask",
            allowPeerView: true,
            allowPeerControl: false,
            allowPeerIntranet: true
        )
        let hostBody = patch.requestBody(forSourceKind: "host")
        XCTAssertEqual(hostBody["priorityTier"] as? String, "standard")
        XCTAssertEqual(hostBody["permissions"] as? [String], ["agent", "files"])
        XCTAssertEqual(hostBody["maxPermissionMode"] as? String, "ask")
        XCTAssertEqual(hostBody["allowPeerView"] as? Bool, true)
        XCTAssertEqual(hostBody["allowPeerControl"] as? Bool, false)
        XCTAssertEqual(hostBody["allowPeerIntranet"] as? Bool, true)

        let nodeBody = patch.requestBody(forSourceKind: "node")
        XCTAssertEqual(nodeBody["maxPermissionMode"] as? String, "ask")
        XCTAssertNil(nodeBody["allowPeerView"])
        XCTAssertNil(nodeBody["allowPeerControl"])
        XCTAssertNil(nodeBody["allowPeerIntranet"])

        let adminErr = HubError(message: "forbidden", status: 403, code: HubError.codeDeviceGateAdminRequired)
        XCTAssertEqual(DeviceGatesPolicy.formatGateError(adminErr) { translate($0) }, mockStrings["deviceGatesAdminOnlyHint"])

        let unsupErr = HubError(message: "old node", status: 400, code: HubError.codeUnsupportedRemoteGateUpdate)
        XCTAssertEqual(DeviceGatesPolicy.formatGateError(unsupErr) { translate($0) }, mockStrings["deviceGateUnsupportedNode"])
    }

    func testPermissionClampDecodingAndFormattingAndTaskStream() throws {
        let taskJSON = """
        {
          "id": "tsk_1",
          "botId": "bot-dev",
          "kind": "worker",
          "prompt": "Run tests",
          "status": "running",
          "deviceId": "mac-mini",
          "permissionMode": "ask",
          "permissionClamp": {
            "requestedMode": "auto",
            "effectiveMode": "ask",
            "ceilingMode": "ask",
            "deviceId": "mac-mini",
            "deviceName": "Mac mini",
            "reason": "device_max_permission_mode"
          }
        }
        """
        let task = try JSONDecoder().decode(BotTask.self, from: Data(taskJSON.utf8))
        let clamp = try XCTUnwrap(resolveTaskPermissionClamp(task: task))
        XCTAssertEqual(clamp.requestedMode, "auto")
        XCTAssertEqual(clamp.effectiveMode, "ask")
        XCTAssertEqual(clamp.deviceId, "mac-mini")
        XCTAssertFalse(clamp.isParentCeiling)

        XCTAssertEqual(
            formatPermissionClampBannerText(clamp, translate: translate),
            "Permissions capped on Mac mini: Auto → Ask"
        )
        XCTAssertEqual(
            formatPermissionClampDetailText(clamp, translate: translate),
            "Ask (capped from Auto by Mac mini)"
        )
        XCTAssertEqual(
            formatPermissionClampBadgeText(clamp, translate: translate),
            "Capped: Ask"
        )

        let cardState = SubBotTaskCardState(task: task)
        XCTAssertEqual(cardState.permissionClamp, clamp)

        let parentClamp = PermissionClampInfo(
            requestedMode: "auto",
            effectiveMode: "plan",
            ceilingMode: "plan",
            reason: "parent_task_ceiling"
        )
        XCTAssertTrue(parentClamp.isParentCeiling)
        XCTAssertEqual(
            formatPermissionClampBannerText(parentClamp, translate: translate),
            "Permissions capped by parent task: Auto → Plan"
        )

        // Fallback to permission_clamped task event when task.permissionClamp is nil.
        let bareTask = BotTask(id: "tsk_2", botId: "bot-dev", kind: "worker", prompt: "Build", status: "running")
        let ev = BotTaskEvent(
            seq: 5,
            taskId: "tsk_2",
            botId: "bot-dev",
            eventType: "permission_clamped",
            payload: .object([
                "requestedMode": .string("auto"),
                "effectiveMode": .string("plan"),
                "deviceId": .string("predator"),
                "deviceName": .string("Predator"),
                "reason": .string("device_max_permission_mode"),
            ]),
            createdAt: nil
        )
        let fromEvent = try XCTUnwrap(resolveTaskPermissionClamp(task: bareTask, events: [ev]))
        XCTAssertEqual(fromEvent.effectiveMode, "plan")
        XCTAssertEqual(fromEvent.displayDeviceLabel, "Predator")
    }

    @MainActor
    func testTaskStreamItemsFormatsPermissionClampedEvent() {
        TaskStreamItemsCache.shared.resetForTesting()
        let task = BotTask(id: "tsk_clamp_stream", botId: "bot-dev", kind: "worker", prompt: "Audit", status: "running")
        let ev = BotTaskEvent(
            seq: 1,
            taskId: "tsk_clamp_stream",
            botId: "bot-dev",
            eventType: "permission_clamped",
            payload: .object([
                "requestedMode": .string("auto"),
                "effectiveMode": .string("ask"),
                "deviceId": .string("mac-mini"),
                "deviceName": .string("Mac mini"),
                "reason": .string("device_max_permission_mode"),
            ]),
            createdAt: "2026-12-29T10:00:00Z"
        )
        let items = TaskStreamItemsCache.shared.items(
            task: task,
            events: [ev],
            lang: "en",
            nodesSig: 1,
            translate: { self.mockStrings[$0] ?? $0 },
            statusText: { $0 },
            placementDetail: { _ in nil }
        )
        let stepTexts = items.flatMap { item -> [String] in
            if case let .steps(_, _, entries, _) = item { return entries.map(\.text) }
            return []
        }
        XCTAssertEqual(stepTexts, ["Permissions capped on Mac mini: Auto → Ask"])
    }

    // MARK: - 1.3 Legacy preExpiryWarmCompact Removal & coordinatorCanApprove

    func testSessionContextDecodesLegacyPreExpiryWarmCompactCleanly() throws {
        let legacyJSON = """
        {
          "autoRotate": true,
          "preExpiryWarmCompact": true,
          "preExpiryWarmHarnesses": ["claude"],
          "minRotateTokens": 24000
        }
        """
        let cfg = try JSONDecoder().decode(SessionContextConfig.self, from: Data(legacyJSON.utf8))
        XCTAssertEqual(cfg.autoRotate, true)
        XCTAssertEqual(cfg.minRotateTokens, 24000)
        XCTAssertTrue(cfg.hasAnyField)

        let reencoded = try JSONEncoder().encode(cfg)
        let str = String(decoding: reencoded, as: UTF8.self)
        XCTAssertFalse(str.contains("preExpiryWarmCompact"))
        XCTAssertFalse(str.contains("preExpiryWarmHarnesses"))

        let onlyLegacyJSON = """
        { "preExpiryWarmCompact": true }
        """
        let emptyCfg = try JSONDecoder().decode(SessionContextConfig.self, from: Data(onlyLegacyJSON.utf8))
        XCTAssertFalse(emptyCfg.hasAnyField)
    }

    func testSettingsAndBotCoordinatorCanApproveTriStateDecoding() throws {
        let settings = try JSONDecoder().decode(
            SettingsData.self,
            from: Data(#"{"defaultHarness":"claude","coordinatorCanApprove":true}"#.utf8)
        )
        XCTAssertEqual(settings.coordinatorCanApprove, true)

        let allowBot = try JSONDecoder().decode(
            BotStatus.self,
            from: Data(#"{"id":"b1","coordinatorCanApprove":true,"effectiveCoordinatorCanApprove":true}"#.utf8)
        )
        XCTAssertEqual(allowBot.coordinatorCanApprove, true)
        XCTAssertEqual(allowBot.effectiveCoordinatorCanApprove, true)

        let denyBot = try JSONDecoder().decode(
            BotStatus.self,
            from: Data(#"{"id":"b2","coordinatorCanApprove":false,"effectiveCoordinatorCanApprove":false}"#.utf8)
        )
        XCTAssertEqual(denyBot.coordinatorCanApprove, false)
        XCTAssertEqual(denyBot.effectiveCoordinatorCanApprove, false)

        let inheritBot = try JSONDecoder().decode(
            BotStatus.self,
            from: Data(#"{"id":"b3","effectiveCoordinatorCanApprove":true}"#.utf8)
        )
        XCTAssertNil(inheritBot.coordinatorCanApprove)
        XCTAssertEqual(inheritBot.effectiveCoordinatorCanApprove, true)
    }

    // MARK: - 1.4 Chat Detail Single Gate (contextCache / devChips / thinking)

    @MainActor
    func testContextCacheSingleGateIgnoresLegacyShowContextStats() throws {
        // Legacy configs with showContextStats must continue decoding cleanly.
        let legacyCfg = try JSONDecoder().decode(
            SessionContextConfig.self,
            from: Data(#"{"autoRotate":true,"showContextStats":true}"#.utf8)
        )
        XCTAssertEqual(legacyCfg.showContextStats, true)
        XCTAssertTrue(legacyCfg.hasAnyField)

        let hub = HubStore(autoConnect: false, ephemeralPrefs: true, initialLangPref: "en")
        let botOverrideOn = SessionContextConfig(showContextStats: true)
        let botOverrideOff = SessionContextConfig(showContextStats: false)
        hub.bots = [BotStatus(id: "bot-a", name: "Alpha", sessionContext: botOverrideOn)]

        // Case 1: contextCache=true must show stats even when legacy showContextStats=false globally and per-bot.
        let standardMode = ResolvedUIMode(mode: "focus", chatDetail: "standard")
        hub.settings = SettingsData(
            sessionContext: SessionContextConfig(showContextStats: false),
            resolvedUiMode: standardMode
        )
        XCTAssertTrue(ChatDetailVisibility.showContextCache(uiMode: standardMode))
        XCTAssertTrue(ChatDetailVisibility.showRotationDividerMetrics(uiMode: standardMode))
        XCTAssertFalse(ChatDetailVisibility.showRotationDebugTelemetry(uiMode: standardMode))
        XCTAssertTrue(hub.showContextStatsInChat)
        XCTAssertTrue(hub.showContextStatsInChat(for: "bot-a", override: botOverrideOff))

        // Case 2: contextCache=false must hide stats even when legacy showContextStats=true globally and per-bot.
        let compactMode = ResolvedUIMode(mode: "focus", chatDetail: "compact")
        hub.settings = SettingsData(
            sessionContext: SessionContextConfig(showContextStats: true),
            resolvedUiMode: compactMode
        )
        XCTAssertFalse(ChatDetailVisibility.showContextCache(uiMode: compactMode))
        XCTAssertFalse(ChatDetailVisibility.showRotationDividerMetrics(uiMode: compactMode))
        XCTAssertFalse(ChatDetailVisibility.showRotationDebugTelemetry(uiMode: compactMode))
        XCTAssertFalse(hub.showContextStatsInChat)
        XCTAssertFalse(hub.showContextStatsInChat(for: "bot-a", override: botOverrideOn))

        // Case 3: rotation debug telemetry is gated strictly by devChips.
        let detailedMode = ResolvedUIMode(mode: "developer", chatDetail: "detailed")
        XCTAssertTrue(ChatDetailVisibility.showContextCache(uiMode: detailedMode))
        XCTAssertTrue(ChatDetailVisibility.showRotationDividerMetrics(uiMode: detailedMode))
        XCTAssertTrue(ChatDetailVisibility.showRotationDebugTelemetry(uiMode: detailedMode))

        let customDevOnly = ResolvedUIMode(
            mode: "focus",
            chatDetail: "compact",
            chatFlags: ["tools": true, "thinking": false, "subagents": true, "usageMetrics": false, "contextCache": false, "devChips": true],
            chatCustom: true
        )
        XCTAssertFalse(ChatDetailVisibility.showRotationDividerMetrics(uiMode: customDevOnly))
        XCTAssertTrue(ChatDetailVisibility.showRotationDebugTelemetry(uiMode: customDevOnly))
    }

    func testThinkingFlagFiltersLiveTurnThoughtsPreservingProseAndTools() {
        let minimalMode = ResolvedUIMode(mode: "focus", chatDetail: "minimal")
        let compactMode = ResolvedUIMode(mode: "focus", chatDetail: "compact")
        let standardMode = ResolvedUIMode(mode: "focus", chatDetail: "standard")
        let detailedMode = ResolvedUIMode(mode: "developer", chatDetail: "detailed")
        let customThinkingOn = ResolvedUIMode(
            mode: "focus",
            chatDetail: "compact",
            chatFlags: ["tools": true, "thinking": true, "subagents": true, "usageMetrics": false, "contextCache": false, "devChips": false],
            chatCustom: true
        )
        let customThinkingOff = ResolvedUIMode(
            mode: "focus",
            chatDetail: "standard",
            chatFlags: ["tools": true, "thinking": false, "subagents": true, "usageMetrics": true, "contextCache": true, "devChips": false],
            chatCustom: true
        )

        XCTAssertFalse(ChatDetailVisibility.showThinking(uiMode: minimalMode))
        XCTAssertFalse(ChatDetailVisibility.showThinking(uiMode: compactMode))
        XCTAssertTrue(ChatDetailVisibility.showThinking(uiMode: standardMode))
        XCTAssertTrue(ChatDetailVisibility.showThinking(uiMode: detailedMode))
        XCTAssertTrue(ChatDetailVisibility.showThinking(uiMode: customThinkingOn))
        XCTAssertFalse(ChatDetailVisibility.showThinking(uiMode: customThinkingOff))

        let live = LiveTurn(
            turnId: "turn-think-1",
            startedAt: 1000,
            steps: [
                LiveTurnStep(seq: 1, kind: "tool", tool: "read_file", createdAt: 1010, order: 2),
                LiveTurnStep(seq: 2, kind: "tool", tool: "edit_file", createdAt: 1040, order: 5),
            ],
            segmentSeq: 4,
            interimKind: "thought",
            interimText: "Checking edge cases...",
            interimOrder: 6,
            segments: [
                LiveTurnSegment(seq: 1, kind: "thought", text: "Inspecting files", createdAt: 1005, order: 1),
                LiveTurnSegment(seq: 2, kind: "prose", text: "Applying patch now.", createdAt: 1020, order: 3),
                LiveTurnSegment(seq: 3, kind: "thought", text: "Verifying imports", createdAt: 1030, order: 4),
            ]
        )
        let rawTimeline = buildLiveTimeline(for: live)

        let shown = filterLiveTimelineItems(rawTimeline, showThinking: ChatDetailVisibility.showThinking(uiMode: standardMode))
        XCTAssertEqual(shown.count, 6)
        XCTAssertTrue(shown.contains { if case .thought = $0 { return true }; return false })

        let hidden = filterLiveTimelineItems(rawTimeline, showThinking: ChatDetailVisibility.showThinking(uiMode: compactMode))
        XCTAssertEqual(hidden.count, 3)
        XCTAssertFalse(hidden.contains { if case .thought = $0 { return true }; return false })
        XCTAssertEqual(hidden.map(\.id), ["tools-1", "seg-2-prose", "tools-2"])

        let collapsedHidden = visibleLiveTimelineItems(from: rawTimeline, expanded: false, showThinking: false)
        XCTAssertEqual(collapsedHidden.map(\.id), ["seg-2-prose", "tools-2"])

        let expandedHidden = visibleLiveTimelineItems(from: rawTimeline, expanded: true, showThinking: false)
        XCTAssertEqual(expandedHidden.map(\.id), ["tools-1", "seg-2-prose", "tools-2"])
    }
}
