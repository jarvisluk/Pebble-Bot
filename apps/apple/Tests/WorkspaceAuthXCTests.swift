import XCTest
@testable import Pebble

final class WorkspaceAuthXCTests: XCTestCase {
    private let mockStrings: [String: String] = [
        "approvalAllowOnce": "Allow once",
        "approvalAllowAlways": "Allow for session",
        "approvalReject": "Deny",
        "approvalWorkspaceAllowOnce": "Allow Once",
        "approvalWorkspaceAllowAlways": "Add Permanently",
    ]

    private func translate(_ key: String) -> String {
        mockStrings[key] ?? key
    }

    func testNodeWorkspacesResponseDecodingAndHelpers() throws {
        let json = """
        {
          "homeDir": "/Users/alice",
          "workspaces": [
            {
              "id": "ws-code",
              "name": "codespace",
              "path": "/Users/alice/codespace",
              "displayPath": "~/codespace",
              "exists": true
            },
            {
              "id": "ws-proj",
              "name": "Pebble Repo",
              "path": "/Users/alice/codespace/bot-hub",
              "projectId": "proj_pebble",
              "exists": false
            }
          ]
        }
        """
        let decoded = try JSONDecoder().decode(NodeWorkspacesResponse.self, from: Data(json.utf8))
        XCTAssertEqual(decoded.homeDir, "/Users/alice")
        XCTAssertEqual(decoded.workspaces.count, 2)

        let first = decoded.workspaces[0]
        XCTAssertEqual(first.id, "ws-code")
        XCTAssertEqual(first.displayLabel, "~/codespace")
        XCTAssertFalse(first.isSyncedProject)
        XCTAssertFalse(first.isMissing)

        let second = decoded.workspaces[1]
        XCTAssertEqual(second.id, "ws-proj")
        XCTAssertEqual(second.displayLabel, "/Users/alice/codespace/bot-hub")
        XCTAssertTrue(second.isSyncedProject)
        XCTAssertTrue(second.isMissing)

        // Null workspaces array should decode cleanly as empty list.
        let emptyResp = try JSONDecoder().decode(
            NodeWorkspacesResponse.self,
            from: Data(#"{"homeDir":"/home/ubuntu","workspaces":null}"#.utf8)
        )
        XCTAssertEqual(emptyResp.homeDir, "/home/ubuntu")
        XCTAssertEqual(emptyResp.workspaces, [])

        // Add / remove mutation envelopes.
        let addResp = try JSONDecoder().decode(
            NodeWorkspaceAddResponse.self,
            from: Data(#"{"workspace":{"id":"ws-1","name":"work","path":"/tmp/work"},"workspaces":[{"id":"ws-1","name":"work","path":"/tmp/work"}]}"#.utf8)
        )
        XCTAssertEqual(addResp.workspace?.id, "ws-1")
        XCTAssertEqual(addResp.workspaces?.count, 1)

        let rmResp = try JSONDecoder().decode(
            NodeWorkspaceRemoveResponse.self,
            from: Data(#"{"ok":true,"workspaces":[]}"#.utf8)
        )
        XCTAssertEqual(rmResp.ok, true)
        XCTAssertEqual(rmResp.workspaces, [])

        // Fallback conversion from decoded NodeWorkspace (including displayPath & exists).
        let nodeWsJSON = """
        {
          "id": "ws-fb",
          "name": "repo",
          "path": "/srv/repo",
          "projectId": "proj-1",
          "displayPath": "~/repo",
          "exists": false
        }
        """
        let decodedNodeWs = try JSONDecoder().decode(NodeWorkspace.self, from: Data(nodeWsJSON.utf8))
        let fallback = NodeAuthorizedWorkspace(from: decodedNodeWs)
        XCTAssertEqual(fallback.displayLabel, "~/repo")
        XCTAssertTrue(fallback.isSyncedProject)
        XCTAssertTrue(fallback.isMissing)

        XCTAssertEqual(workspacePathBasename("/Users/alice/codespace/"), "codespace")
        XCTAssertEqual(workspacePathBasename("C:\\Users\\alice\\work\\"), "work")
        XCTAssertEqual(workspacePathBasename("single"), "single")
    }

    func testNodeWorkspacesURLPathEncoding() {
        XCTAssertEqual(APIClient.nodeWorkspacesPath(), "/api/node/workspaces")
        XCTAssertEqual(APIClient.nodeWorkspacesPath(peerId: "   "), "/api/node/workspaces")
        XCTAssertEqual(
            APIClient.nodeWorkspacesPath(peerId: "peer/mac mini"),
            "/api/node/workspaces?peerId=peer%2Fmac%20mini"
        )
        XCTAssertEqual(
            APIClient.nodeWorkspacesPath(id: "ws/a b?c#d", peerId: nil),
            "/api/node/workspaces/ws%2Fa%20b%3Fc%23d"
        )
        XCTAssertEqual(
            APIClient.nodeWorkspacesPath(id: "ws:1/2", peerId: "host:alpha&1"),
            "/api/node/workspaces/ws%3A1%2F2?peerId=host%3Aalpha%261"
        )
    }

    func testWorkspaceBoundToProjectErrorDetection() {
        let body = Data(#"{"code":"workspace_bound_to_project","error":"workspace is bound to a project"}"#.utf8)
        let err = HubError.fromHTTPResponse(status: 409, data: body)
        XCTAssertEqual(err.status, 409)
        XCTAssertEqual(err.code, HubError.codeWorkspaceBoundToProject)
        XCTAssertTrue(err.isWorkspaceBoundToProject)

        let msgOnlyBody = Data(#"{"error":"cannot remove: workspace_bound_to_project"}"#.utf8)
        let msgOnlyErr = HubError.fromHTTPResponse(status: 409, data: msgOnlyBody)
        XCTAssertTrue(msgOnlyErr.isWorkspaceBoundToProject)

        let other409 = HubError.fromHTTPResponse(status: 409, data: Data(#"{"code":"land_conflict","error":"conflict"}"#.utf8))
        XCTAssertFalse(other409.isWorkspaceBoundToProject)
    }

    func testPendingApprovalWorkspaceAuthObjectAndStringRawInput() throws {
        let objectJSON = """
        {
          "id": "apr-1",
          "botId": "bot-dev",
          "deviceId": "peer-fallback",
          "taskTitle": "Fallback Title",
          "toolName": "workspace_auth",
          "kind": "workspace_auth",
          "rawInput": {
            "deviceId": "peer-mini",
            "deviceName": "Mac mini",
            "path": "/Users/alice/codespace/app",
            "taskTitle": "Run iOS build",
            "taskSummary": "Verify xcodebuild on remote Mac"
          },
          "options": [
            { "id": "opt-once", "kind": "allow_once" },
            { "id": "opt-always", "kind": "allow_always", "label": "Server custom always" },
            { "id": "opt-reject", "kind": "reject", "label": null }
          ]
        }
        """
        let fromObject = try JSONDecoder().decode(PendingApproval.self, from: Data(objectJSON.utf8))
        XCTAssertTrue(fromObject.isWorkspaceAuth)
        XCTAssertEqual(fromObject.options?.count, 3)
        XCTAssertEqual(fromObject.options?[0].label, "")
        XCTAssertEqual(fromObject.options?[2].label, "")

        let detailsObj = try XCTUnwrap(fromObject.workspaceAuthDetails)
        XCTAssertEqual(detailsObj.deviceId, "peer-mini")
        XCTAssertEqual(detailsObj.deviceName, "Mac mini")
        XCTAssertEqual(detailsObj.path, "/Users/alice/codespace/app")
        XCTAssertEqual(detailsObj.taskTitle, "Run iOS build")
        XCTAssertEqual(detailsObj.taskSummary, "Verify xcodebuild on remote Mac")
        XCTAssertTrue(detailsObj.hasDisplayContent)

        let stringJSON = """
        {
          "id": "apr-2",
          "botId": "bot-dev",
          "deviceId": "peer-linux",
          "taskTitle": "Deploy check",
          "toolName": "workspace_auth",
          "kind": "workspace_auth",
          "rawInput": "{\\"path\\":\\"/srv/workspace/demo\\",\\"taskSummary\\":\\"Inspect logs\\"}"
        }
        """
        let fromString = try JSONDecoder().decode(PendingApproval.self, from: Data(stringJSON.utf8))
        let detailsStr = try XCTUnwrap(fromString.workspaceAuthDetails)
        XCTAssertEqual(detailsStr.deviceId, "peer-linux")
        XCTAssertEqual(detailsStr.deviceName, "peer-linux")
        XCTAssertEqual(detailsStr.path, "/srv/workspace/demo")
        XCTAssertEqual(detailsStr.taskTitle, "Deploy check")
        XCTAssertEqual(detailsStr.taskSummary, "Inspect logs")

        let plainTextJSON = """
        {
          "id": "apr-3",
          "botId": "bot-dev",
          "toolName": "bash",
          "kind": "shell",
          "rawInput": "echo hello"
        }
        """
        let fromPlain = try JSONDecoder().decode(PendingApproval.self, from: Data(plainTextJSON.utf8))
        XCTAssertNil(fromPlain.workspaceAuthDetails)
        XCTAssertEqual(fromPlain.rawInputPretty, "echo hello")
    }

    func testApprovalActionLabelMapping() {
        let wsApproval = PendingApproval(
            id: "apr-ws-1",
            botId: "bot-1",
            toolName: "workspace_auth",
            kind: "workspace_auth",
            options: [
                PermissionOption(id: "o1", kind: "allow_once", label: "Custom Once"),
                PermissionOption(id: "o2", kind: "allow_always", label: "Custom Always"),
                PermissionOption(id: "o3", kind: "reject", label: "Custom Reject"),
            ]
        )
        let wsActions = wsApproval.resolvedActions(translate: translate)
        XCTAssertEqual(wsActions.allowOnceLabel, "Allow Once")
        XCTAssertEqual(wsActions.allowAlwaysLabel, "Add Permanently")
        XCTAssertEqual(wsActions.rejectLabel, "Deny")
        XCTAssertEqual(wsActions.allowOnceOpt?.id, "o1")
        XCTAssertEqual(wsActions.allowAlwaysOpt?.id, "o2")
        XCTAssertEqual(wsActions.rejectOpt?.id, "o3")
        XCTAssertTrue(wsActions.showAllowAlways)

        // workspace_auth with no explicit options still exposes Allow Once / Add Permanently / Deny.
        let wsEmptyOpts = PendingApproval(
            id: "apr-ws-2",
            botId: "bot-1",
            toolName: "workspace_auth",
            kind: "workspace_auth",
            options: []
        )
        let wsEmptyActions = wsEmptyOpts.resolvedActions(translate: translate)
        XCTAssertEqual(wsEmptyActions.allowOnceLabel, "Allow Once")
        XCTAssertEqual(wsEmptyActions.allowAlwaysLabel, "Add Permanently")
        XCTAssertEqual(wsEmptyActions.rejectLabel, "Deny")
        XCTAssertTrue(wsEmptyActions.showAllowAlways)

        // Non-workspace_auth respects non-empty option.label and falls back to localized text when blank.
        let shellApproval = PendingApproval(
            id: "apr-sh-1",
            botId: "bot-1",
            toolName: "bash",
            kind: "shell",
            options: [
                PermissionOption(id: "s1", kind: "allow_once", label: "Run command"),
                PermissionOption(id: "s2", kind: "allow_always", label: "   "),
                PermissionOption(id: "s3", kind: "reject", label: "Block"),
            ]
        )
        let shellActions = shellApproval.resolvedActions(translate: translate)
        XCTAssertEqual(shellActions.allowOnceLabel, "Run command")
        XCTAssertEqual(shellActions.allowAlwaysLabel, "Allow for session")
        XCTAssertEqual(shellActions.rejectLabel, "Block")
        XCTAssertTrue(shellActions.showAllowAlways)

        // Non-workspace_auth without allow_always hides allow_always button.
        let readApproval = PendingApproval(
            id: "apr-rd-1",
            botId: "bot-1",
            toolName: "read_file",
            kind: "read",
            options: [
                PermissionOption(id: "r1", kind: "allow_once", label: ""),
                PermissionOption(id: "r2", kind: "reject", label: ""),
            ]
        )
        let readActions = readApproval.resolvedActions(translate: translate)
        XCTAssertEqual(readActions.allowOnceLabel, "Allow once")
        XCTAssertEqual(readActions.rejectLabel, "Deny")
        XCTAssertFalse(readActions.showAllowAlways)

        // Update approval maps to 3 localized actions and extracts technical details.
        let updateApproval = PendingApproval(
            id: "apr-upd-1",
            botId: "chief",
            toolName: "pebble.update.apply",
            kind: "update",
            rawInput: [
                "hostName": .string("Mac mini"),
                "hostPlatform": .string("darwin/arm64"),
                "currentVersion": .string("0.8.9"),
                "targetVersion": .string("0.8.10"),
                "source": .string("local"),
                "localPath": .string("/tmp/Pebble.app"),
                "sha256": .string("abc123")
            ],
            options: [
                PermissionOption(id: "upgrade_graceful", kind: "allow_once", label: "Graceful upgrade"),
                PermissionOption(id: "upgrade_immediate", kind: "allow_once", label: "Restart now"),
                PermissionOption(id: "reject", kind: "reject", label: "Reject"),
            ],
            expiresAt: "2027-01-02T00:00:00Z"
        )
        XCTAssertTrue(updateApproval.isUpdateApproval)
        XCTAssertTrue(updateApproval.isHighRiskApproval)
        XCTAssertEqual(updateApproval.updateApprovalDetails?.hostLabel, "Mac mini")
        XCTAssertEqual(updateApproval.updateApprovalDetails?.versionChange, "0.8.9 -> 0.8.10")
        let updateActions = updateApproval.resolvedActions(translate: translate)
        XCTAssertTrue(updateActions.isUpdate)
        XCTAssertEqual(updateActions.allowOnceOpt?.id, "upgrade_graceful")
        XCTAssertEqual(updateActions.immediateOpt?.id, "upgrade_immediate")
        XCTAssertEqual(updateActions.rejectOpt?.id, "reject")
        XCTAssertFalse(updateActions.showAllowAlways)
    }

    func testPeerWorkspaceEditabilityPolicy() {
        let selfPeer = MeshPeerItem(id: "self", name: "MacBook", isSelf: true, online: false, os: nil, arch: nil, scheduleMode: "auto", scheduleRank: 1)
        XCTAssertTrue(selfPeer.isHostDevice)
        XCTAssertTrue(selfPeer.canEditWorkspaces)

        let onlineHost = MeshPeerItem(id: "mini", name: "Mac mini", isSelf: false, online: true, os: nil, arch: nil, scheduleMode: "on_demand", scheduleRank: 0)
        XCTAssertTrue(onlineHost.isHostDevice)
        XCTAssertTrue(onlineHost.canEditWorkspaces)

        let offlineHost = MeshPeerItem(id: "linux", name: "Predator", isSelf: false, online: false, os: nil, arch: nil, scheduleMode: "auto", scheduleRank: 2)
        XCTAssertTrue(offlineHost.isHostDevice)
        XCTAssertFalse(offlineHost.canEditWorkspaces)

        let mobilePeer = MeshPeerItem(id: "iphone", name: "iPhone", isSelf: false, online: true, os: nil, arch: nil, scheduleMode: "client_only", scheduleRank: 0)
        XCTAssertFalse(mobilePeer.isHostDevice)
        XCTAssertFalse(mobilePeer.canEditWorkspaces)
    }

    func testBotStatusPermissionModeInheritedDecoding() throws {
        let inheritedJSON = """
        {
          "id": "bot-follow",
          "name": "Follower",
          "permissionMode": "ask",
          "permissionModeInherited": true
        }
        """
        let inheritedBot = try JSONDecoder().decode(BotStatus.self, from: Data(inheritedJSON.utf8))
        XCTAssertEqual(inheritedBot.permissionMode, "ask")
        XCTAssertEqual(inheritedBot.permissionModeInherited, true)

        let explicitJSON = """
        {
          "id": "bot-explicit",
          "name": "Explicit",
          "permissionMode": "plan",
          "permissionModeInherited": false
        }
        """
        let explicitBot = try JSONDecoder().decode(BotStatus.self, from: Data(explicitJSON.utf8))
        XCTAssertEqual(explicitBot.permissionMode, "plan")
        XCTAssertEqual(explicitBot.permissionModeInherited, false)

        let omittedJSON = """
        {
          "id": "bot-legacy",
          "name": "Legacy",
          "permissionMode": "ask"
        }
        """
        let legacyBot = try JSONDecoder().decode(BotStatus.self, from: Data(omittedJSON.utf8))
        XCTAssertEqual(legacyBot.permissionMode, "ask")
        XCTAssertNil(legacyBot.permissionModeInherited)
        XCTAssertEqual(PermissionModes.resolveExplicitBotMode(for: legacyBot), "ask")
    }

    func testPermissionModeFollowGlobalAndOverrideHelpers() {
        let inheritedBot = BotStatus(
            id: "bot-follow",
            name: "Follower",
            permissionMode: "auto",
            permissionModeInherited: true
        )
        let explicitBot = BotStatus(
            id: "bot-ask",
            name: "Supervised",
            permissionMode: "ask",
            permissionModeInherited: false
        )
        let legacyEditBot = BotStatus(
            id: "bot-edit",
            name: "Legacy Edit",
            permissionMode: "edit",
            permissionModeInherited: nil
        )
        let emptyPermBot = BotStatus(
            id: "bot-empty",
            name: "Empty",
            permissionMode: "",
            permissionModeInherited: nil
        )

        // Follow-global resolves to empty explicit override; explicit modes normalize cleanly.
        XCTAssertEqual(PermissionModes.resolveExplicitBotMode(for: inheritedBot), "")
        XCTAssertEqual(PermissionModes.resolveExplicitBotMode(for: explicitBot), "ask")
        XCTAssertEqual(PermissionModes.resolveExplicitBotMode(for: legacyEditBot), "ask")
        XCTAssertEqual(PermissionModes.resolveExplicitBotMode(for: emptyPermBot), "")
        XCTAssertEqual(PermissionModes.resolveExplicitBotMode(for: nil), "")

        // Clamping bot selection preserves "" for follow-global and clamps unsupported overrides.
        XCTAssertEqual(PermissionModes.clampBotSelection("", availableModes: ["auto", "ask"]), "")
        XCTAssertEqual(PermissionModes.clampBotSelection("   ", availableModes: ["auto"]), "")
        XCTAssertEqual(PermissionModes.clampBotSelection("ask", availableModes: ["auto", "ask", "plan"]), "ask")
        XCTAssertEqual(PermissionModes.clampBotSelection("plan", availableModes: ["auto", "ask"]), "auto")
        XCTAssertEqual(PermissionModes.clampBotSelection("plan", availableModes: ["ask"]), "ask")

        // Global mode resolution and immediate linkage for bots following global.
        XCTAssertEqual(PermissionModes.resolveGlobalMode(defaultPermissionMode: "ask"), "ask")
        XCTAssertEqual(PermissionModes.resolveGlobalMode(defaultPermissionMode: "plan", availableModes: ["auto", "ask"]), "auto")
        XCTAssertEqual(PermissionModes.resolveGlobalMode(defaultPermissionMode: nil, fallbackMode: "plan"), "plan")

        // Switching global permission mode immediately updates inherited bots without affecting explicit overrides.
        XCTAssertEqual(PermissionModes.resolveEffectiveBotMode(for: inheritedBot, defaultPermissionMode: "ask"), "ask")
        XCTAssertEqual(PermissionModes.resolveEffectiveBotMode(for: inheritedBot, defaultPermissionMode: "plan"), "plan")
        XCTAssertEqual(PermissionModes.resolveEffectiveBotMode(for: inheritedBot, defaultPermissionMode: "plan", availableModes: ["auto", "ask"]), "auto")
        XCTAssertEqual(PermissionModes.resolveEffectiveBotMode(for: explicitBot, defaultPermissionMode: "plan"), "ask")
        XCTAssertEqual(PermissionModes.resolveEffectiveBotMode(for: explicitBot, defaultPermissionMode: "auto"), "ask")
        XCTAssertEqual(PermissionModes.resolveEffectiveBotMode(for: emptyPermBot, defaultPermissionMode: "plan"), "plan")
    }

    func testRestrictWorkspacesModelDecoding() throws {
        let onResp = try JSONDecoder().decode(
            NodeWorkspacesResponse.self,
            from: Data(#"{"homeDir":"/Users/alice","workspaces":[],"restrictWorkspaces":true}"#.utf8)
        )
        XCTAssertEqual(onResp.restrictWorkspaces, true)

        let offResp = try JSONDecoder().decode(
            NodeWorkspacesResponse.self,
            from: Data(#"{"homeDir":"/Users/alice","workspaces":[],"restrictWorkspaces":false}"#.utf8)
        )
        XCTAssertEqual(offResp.restrictWorkspaces, false)

        let omittedResp = try JSONDecoder().decode(
            NodeWorkspacesResponse.self,
            from: Data(#"{"homeDir":"/Users/alice","workspaces":[]}"#.utf8)
        )
        XCTAssertNil(omittedResp.restrictWorkspaces)

        let addResp = try JSONDecoder().decode(
            NodeWorkspaceAddResponse.self,
            from: Data(#"{"workspace":{"id":"ws-1","name":"work","path":"/tmp/work"},"workspaces":[],"restrictWorkspaces":true}"#.utf8)
        )
        XCTAssertEqual(addResp.restrictWorkspaces, true)

        let rmResp = try JSONDecoder().decode(
            NodeWorkspaceRemoveResponse.self,
            from: Data(#"{"ok":true,"workspaces":[],"restrictWorkspaces":false}"#.utf8)
        )
        XCTAssertEqual(rmResp.restrictWorkspaces, false)

        let peer = try JSONDecoder().decode(
            MeshPeerItem.self,
            from: Data(#"{"id":"mini","name":"Mac mini","isSelf":false,"online":true,"scheduleMode":"auto","scheduleRank":1,"restrictWorkspaces":true}"#.utf8)
        )
        XCTAssertEqual(peer.restrictWorkspaces, true)

        let peerOmitted = try JSONDecoder().decode(
            MeshPeerItem.self,
            from: Data(#"{"id":"linux","name":"Linux","isSelf":false,"online":false,"scheduleMode":"auto","scheduleRank":2}"#.utf8)
        )
        XCTAssertNil(peerOmitted.restrictWorkspaces)

        let host = try JSONDecoder().decode(
            ClusterHostView.self,
            from: Data(#"{"hostId":"h1","name":"Host1","priority":1,"rank":1,"isSelf":true,"roleState":"active","online":true,"restrictWorkspaces":true}"#.utf8)
        )
        XCTAssertEqual(host.restrictWorkspaces, true)

        let clusterNode = try JSONDecoder().decode(
            ClusterNodeView.self,
            from: Data(#"{"id":"n1","name":"Node1","online":true,"restrictWorkspaces":true}"#.utf8)
        )
        XCTAssertEqual(clusterNode.restrictWorkspaces, true)

        let nodeInfo = try JSONDecoder().decode(
            NodeInfo.self,
            from: Data(#"{"id":"n1","name":"Node1","restrictWorkspaces":true}"#.utf8)
        )
        XCTAssertEqual(nodeInfo.restrictWorkspaces, true)

        let nodeSettings = try JSONDecoder().decode(
            NodeSettingsSnapshot.self,
            from: Data(#"{"id":"self","name":"MacBook","restrictWorkspaces":true}"#.utf8)
        )
        XCTAssertEqual(nodeSettings.restrictWorkspaces, true)
    }

    func testNodeWorkspacePolicyURLPathAndBody() throws {
        XCTAssertEqual(APIClient.nodeWorkspacePolicyPath(), "/api/node/workspaces/policy")
        XCTAssertEqual(APIClient.nodeWorkspacePolicyPath(peerId: "   "), "/api/node/workspaces/policy")
        XCTAssertEqual(
            APIClient.nodeWorkspacePolicyPath(peerId: "peer/mac mini"),
            "/api/node/workspaces/policy?peerId=peer%2Fmac%20mini"
        )
        XCTAssertEqual(
            APIClient.nodeWorkspacePolicyPath(peerId: "host:alpha&1"),
            "/api/node/workspaces/policy?peerId=host%3Aalpha%261"
        )

        let enableBody = APIClient.nodeWorkspacePolicyBody(restrictWorkspaces: true)
        let enableData = try JSONSerialization.data(withJSONObject: enableBody)
        let enableObj = try XCTUnwrap(try JSONSerialization.jsonObject(with: enableData) as? [String: Bool])
        XCTAssertEqual(enableObj, ["restrictWorkspaces": true])

        let disableBody = APIClient.nodeWorkspacePolicyBody(restrictWorkspaces: false)
        let disableData = try JSONSerialization.data(withJSONObject: disableBody)
        let disableObj = try XCTUnwrap(try JSONSerialization.jsonObject(with: disableData) as? [String: Bool])
        XCTAssertEqual(disableObj, ["restrictWorkspaces": false])
    }
}
