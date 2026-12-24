import Foundation
#if canImport(AppKit)
import AppKit; typealias PlatformImage = NSImage
#elseif canImport(UIKit)
import UIKit; typealias PlatformImage = UIImage
#endif
@main
enum MeshContractTests {
    private static var passed = 0; private static var failed = 0; private static func expectEqual<T: Equatable>(_ actual: T, _ expected: T, _ label: String, file: StaticString = #file, line: UInt = #line) { if actual == expected { passed += 1 } else { failed += 1; fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected)\n  actual:   \(actual)\n", stderr) } }; private static func expectTrue(_ cond: Bool, _ label: String, file: StaticString = #file, line: UInt = #line) { expectEqual(cond, true, label, file: file, line: line) }; private static func decode<T: Decodable>(_ type: T.Type, _ json: String, _ label: String) -> T? { do { let value = try JSONDecoder().decode(T.self, from: Data(json.utf8)); passed += 1; return value } catch { failed += 1; fputs("FAIL [\(label)] decode error: \(error)\n", stderr); return nil } }; static func main() { testBotWorkspaceSandboxAndHarnessCapabilities(); testSettingsNodeAndMeshStatusDecoding(); testNodePriorityTiersAndTelemetry(); testTaskPlacementAndRoutingFormatting(); testClusterStatusMeshAndPriority(); testPairingPreflightCircuitBreaker(); print("MeshContractTests: \(passed) passed, \(failed) failed"); if failed > 0 { exit(1) } }
    private static func testBotWorkspaceSandboxAndHarnessCapabilities() {
        if let bot = decode(
            BotStatus.self,
            """
            {
              "id": "dev",
              "name": "Dev",
              "harness": "claude",
              "workspaceSandbox": true
            }
            """,
            "BotStatus workspaceSandbox=true"
        ) { expectEqual(bot.workspaceSandbox, true, "bot.workspaceSandbox true"); expectTrue(bot.isWorkspaceSandboxEnabled, "bot.isWorkspaceSandboxEnabled true") }
        if let bot = decode(
            BotStatus.self,
            """
            {
              "id": "legacy",
              "harness": "opencode"
            }
            """,
            "BotStatus workspaceSandbox omitted"
        ) { expectEqual(bot.workspaceSandbox, nil, "bot.workspaceSandbox nil"); expectEqual(bot.isWorkspaceSandboxEnabled, false, "bot.isWorkspaceSandboxEnabled false") }
        if let h1 = decode(
            HarnessInfo.self,
            """
            {
              "id": "claude",
              "label": "Claude Code",
              "permissions": {
                "modes": ["auto", "ask", "plan"],
                "supportsNativeSandbox": true
              }
            }
            """,
            "HarnessInfo permissions.supportsNativeSandbox"
        ) { expectTrue(h1.supportsNativeSandbox, "h1 supportsNativeSandbox via permissions") }
        if let h2 = decode(
            HarnessInfo.self,
            """
            {
              "id": "codex",
              "permissionCapabilities": {
                "modes": ["auto", "ask"],
                "supportsNativeSandbox": true
              }
            }
            """,
            "HarnessInfo permissionCapabilities.supportsNativeSandbox"
        ) { expectTrue(h2.supportsNativeSandbox, "h2 supportsNativeSandbox via permissionCapabilities") }
        if let h3 = decode(
            HarnessInfo.self,
            """
            {
              "id": "opencode",
              "permissions": {
                "modes": ["auto"],
                "supportsNativeSandbox": false
              }
            }
            """,
            "HarnessInfo unsupported sandbox"
        ) { expectEqual(h3.supportsNativeSandbox, false, "h3 supportsNativeSandbox false") }
    }
    private static func testSettingsNodeAndMeshStatusDecoding() {
        let json = """
        {
          "defaultHarness": "claude",
          "node": {
            "id": "mac-studio",
            "name": "Mac Studio",
            "priorityTier": "primary",
            "priorityWeight": 100
          },
          "mesh": {
            "enabled": true,
            "peerId": "12D3KooWTestPeer",
            "listenAddrs": ["127.0.0.1:41234"],
            "relayAddr": "relay.example:443",
            "connectedPeers": ["peer-a", "peer-b"],
            "eventLogCount": 42
          }
        }
        """
        if let s = decode(SettingsData.self, json, "SettingsData node + mesh") { expectEqual(s.node?.id, "mac-studio", "settings.node.id"); expectEqual(s.node?.priorityTier, "primary", "settings.node.priorityTier"); expectEqual(s.node?.priorityWeight, 100, "settings.node.priorityWeight"); expectEqual(s.mesh?.enabled, true, "settings.mesh.enabled"); expectEqual(s.mesh?.peerId, "12D3KooWTestPeer", "settings.mesh.peerId"); expectEqual(s.mesh?.listenAddrs, ["127.0.0.1:41234"], "settings.mesh.listenAddrs"); expectEqual(s.mesh?.relayAddr, "relay.example:443", "settings.mesh.relayAddr"); expectEqual(s.mesh?.connectedPeers, ["peer-a", "peer-b"], "settings.mesh.connectedPeers"); expectEqual(s.mesh?.eventLogCount, 42, "settings.mesh.eventLogCount") }; if let emptyMesh = decode(MeshStatus.self, "{}", "MeshStatus empty fallback") { expectEqual(emptyMesh.enabled, false, "empty mesh enabled false"); expectEqual(emptyMesh.peerId, "", "empty mesh peerId empty"); expectEqual(emptyMesh.connectedPeers, [], "empty mesh connectedPeers empty"); expectEqual(emptyMesh.eventLogCount, 0, "empty mesh eventLogCount 0") }
    }
    private static func testNodePriorityTiersAndTelemetry() {
        expectEqual(NodePriorityTiers.normalize("primary"), "primary", "normalize primary"); expectEqual(NodePriorityTiers.normalize("ON_DEMAND"), "on_demand", "normalize on_demand"); expectEqual(NodePriorityTiers.normalize("client_only"), "client_only", "normalize client_only"); expectEqual(NodePriorityTiers.normalize("unknown"), "standard", "normalize unknown -> standard"); expectEqual(NodePriorityTiers.labelKey("primary"), "nodePriorityPrimary", "labelKey primary"); expectEqual(NodePriorityTiers.descKey("client_only"), "nodePriorityClientOnlyDesc", "descKey client_only")
        let nodeJSON = """
        {
          "id": "gpu-1",
          "name": "Linux-GPU",
          "os": "linux",
          "arch": "amd64",
          "connected": true,
          "priorityTier": "on_demand",
          "priorityWeight": 25,
          "activeTaskCount": 2,
          "onBattery": true,
          "rttMs": 18
        }
        """
        if let n = decode(NodeInfo.self, nodeJSON, "NodeInfo priority + telemetry") { expectEqual(n.priorityTier, "on_demand", "node.priorityTier"); expectEqual(n.priorityWeight, 25, "node.priorityWeight"); expectEqual(n.activeTaskCount, 2, "node.activeTaskCount"); expectEqual(n.onBattery, true, "node.onBattery"); expectEqual(n.rttMs, 18, "node.rttMs") }
    }
    private static func testTaskPlacementAndRoutingFormatting() {
        let enTable: [String: String] = ["taskDeviceLocal": "Local", "taskRoutingLocalSamePeer": "Direct (Local)", "taskRoutingRemoteSamePeer": "Direct on Target", "taskRoutingSplitGitSync": "Git Sync", "taskRoutingSplitRemoteShell": "Remote Shell", "taskRoutingSplitRemoteTools": "Remote Tools", "taskRoutingSplitSummary": "Runs on {host} → {target}"]; let translate: (String, [String: Any]) -> String = { key, vars in var s = enTable[key] ?? key; for (k, v) in vars { s = s.replacingOccurrences(of: "{\(k)}", with: "\(v)") }; return s }; let nodes = [NodeInfo(id: "gpu-1", name: "Linux-GPU")]
        let splitJSON = """
        {
          "id": "task-1",
          "botId": "dev",
          "kind": "worker",
          "prompt": "run bench",
          "status": "running",
          "deviceId": "gpu-1",
          "placement": {
            "mode": "split_remote_shell",
            "agentHostId": "mac-studio",
            "agentHostName": "Mac Studio",
            "targetDeviceId": "gpu-1",
            "targetDeviceName": "Linux-GPU",
            "reason": "cli_unavailable_on_target"
          }
        }
        """
        if let tk = decode(BotTask.self, splitJSON, "BotTask split placement") { let info = TaskRoutingInfo.resolve(placement: tk.placement, nodes: nodes, translate: translate); expectEqual(info?.modeLabel, "Remote Shell", "split modeLabel"); expectEqual(info?.summary, "Runs on Mac Studio → Linux-GPU", "split summary"); expectEqual(info?.agentHost, "Mac Studio", "split agentHost"); expectEqual(info?.targetDevice, "Linux-GPU", "split targetDevice"); expectEqual(info?.isSplit, true, "split isSplit"); expectEqual(info?.isRemote, true, "split isRemote") }; let localPlacement = TaskPlacementView(mode: "local_same_peer", agentHostId: "local", agentHostName: "Main Mac", targetDeviceId: "local", targetDeviceName: "Main Mac"); let localInfo = TaskRoutingInfo.resolve(placement: localPlacement, nodes: nodes, translate: translate); expectEqual(localInfo?.modeLabel, "Direct (Local)", "local modeLabel"); expectEqual(localInfo?.summary, nil, "local summary nil"); expectEqual(localInfo?.isSplit, false, "local isSplit false"); expectEqual(localInfo?.isRemote, false, "local isRemote false"); let remoteSamePlacement = TaskPlacementView(mode: "remote_same_peer", agentHostId: "gpu-1", targetDeviceId: "gpu-1"); let remoteInfo = TaskRoutingInfo.resolve(placement: remoteSamePlacement, nodes: nodes, translate: translate); expectEqual(remoteInfo?.modeLabel, "Direct on Target", "remote modeLabel")
        expectEqual(remoteInfo?.agentHost, "Linux-GPU", "remote resolves node name fallback"); expectEqual(remoteInfo?.summary, nil, "remote same peer summary nil"); expectEqual(remoteInfo?.isRemote, true, "remote isRemote true"); let gitSyncPlacement = TaskPlacementView(mode: "split_git_sync", agentHostId: "local", targetDeviceId: "gpu-1"); let gitInfo = TaskRoutingInfo.resolve(placement: gitSyncPlacement, nodes: nodes, translate: translate); expectEqual(gitInfo?.modeLabel, "Git Sync", "git sync modeLabel"); expectEqual(gitInfo?.summary, "Runs on Local → Linux-GPU", "git sync fallback names"); let remoteToolsPlacement = TaskPlacementView(mode: "split_remote_tools", agentHostId: "mac-studio", agentHostName: "Mac Studio", targetDeviceId: "gpu-1", targetDeviceName: "Linux-GPU"); let toolsInfo = TaskRoutingInfo.resolve(placement: remoteToolsPlacement, nodes: nodes, translate: translate); expectEqual(toolsInfo?.modeLabel, "Remote Tools", "remote tools modeLabel"); expectEqual(toolsInfo?.summary, "Runs on Mac Studio → Linux-GPU", "remote tools summary")
    }
    private static func testClusterStatusMeshAndPriority() {
        let json = """
        {
          "selfHostId": "h1",
          "activeHostId": "h1",
          "roleState": "active",
          "hosts": [
            {
              "hostId": "h1",
              "name": "Mac Studio",
              "priority": 10,
              "rank": 1,
              "isSelf": true,
              "roleState": "active",
              "online": true,
              "priorityTier": "primary",
              "priorityWeight": 100
            }
          ],
          "nodes": [
            {
              "id": "n1",
              "name": "GPU Box",
              "online": true,
              "priorityTier": "standard",
              "priorityWeight": 50,
              "activeTaskCount": 1,
              "onBattery": false,
              "rttMs": 12
            }
          ],
          "mobileClients": [],
          "mesh": {
            "enabled": true,
            "peerId": "12D3KooWCluster",
            "listenAddrs": [],
            "connectedPeers": ["n1"],
            "eventLogCount": 7
          }
        }
        """
        if let st = decode(ClusterStatus.self, json, "ClusterStatus mesh + priority") { expectEqual(st.hosts.first?.priorityTier, "primary", "cluster host priorityTier"); expectEqual(st.nodes.first?.priorityTier, "standard", "cluster node priorityTier"); expectEqual(st.nodes.first?.rttMs, 12, "cluster node rttMs"); expectEqual(st.mesh?.peerId, "12D3KooWCluster", "cluster mesh peerId"); expectEqual(st.mesh?.eventLogCount, 7, "cluster mesh eventLogCount") }
    }
    private static func testPairingPreflightCircuitBreaker() {
        let localMulti = PebblePairingNodeContext(peerId: "peer-local", meshId: "a1b2c3d4e5f6", meshName: "Main", meshSize: 3, peerCount: 2, pebbleLinked: true)
        let standaloneHost = PebblePairingNodeContext(peerId: "peer-win", meshId: "f6e5d4c3b2a1", meshName: "WinPC", meshSize: 1, peerCount: 0, pebbleLinked: false)
        let healthyPeer = PebblePairingNodeContext(peerId: "peer-mac", meshId: "112233445566", meshName: "Mac", meshSize: 2, peerCount: 1, pebbleLinked: true)
        let freshPebble = PebblePairingNodeContext(peerId: "peer-new", meshId: "665544332211", meshName: "NewMac", meshSize: 1, peerCount: 0, pebbleLinked: true)

        // Standalone desktop host (pebbleLinked=false) must route to joinTarget and hard-block pullEnroll.
        expectEqual(PebblePairingPreflight.resolveDirection(local: localMulti, target: standaloneHost), .joinTarget, "standalone target resolves to joinTarget")
        if case .failure(let err) = PebblePairingPreflight.validatePullEnroll(local: localMulti, target: standaloneHost) {
            expectEqual(err.code, .standalonePullUnsupported, "standalone target pull error code")
        } else {
            expectTrue(false, "expected standalone target pullEnroll to fail")
        }

        // Empty or placeholder meshId fails closed to .choose and blocks pullEnroll.
        expectEqual(PebblePairingDirection.resolve(localMeshID: "", localMeshSize: 3, targetMeshID: "665544332211", targetMeshSize: 1), .choose, "empty local meshId fails closed")
        expectEqual(PebblePairingDirection.resolve(localMeshID: "a1b2c3d4e5f6", localMeshSize: 3, targetMeshID: "default", targetMeshSize: 1), .choose, "placeholder target meshId fails closed")

        // Healthy non-empty target mesh blocks silent pullEnroll unless allowReplaceNonEmptyMesh=true.
        expectEqual(PebblePairingPreflight.resolveDirection(local: localMulti, target: healthyPeer), .choose, "non-empty target resolves to choose")
        if case .failure(let err) = PebblePairingPreflight.validatePullEnroll(local: localMulti, target: healthyPeer) {
            expectEqual(err.code, .nonEmptyMeshSwitchBlocked, "non-empty target pull error code")
            expectTrue(err.requireConfirmation, "non-empty target requires confirmation")
        } else {
            expectTrue(false, "expected non-empty target pullEnroll without confirm to fail")
        }
        if case .success = PebblePairingPreflight.validatePullEnroll(local: localMulti, target: healthyPeer, options: .init(allowReplaceNonEmptyMesh: true)) {
            passed += 1
        } else {
            expectTrue(false, "expected non-empty target pullEnroll with confirm to succeed")
        }

        // Fresh pebble-linked single node allows pullTarget.
        expectEqual(PebblePairingPreflight.resolveDirection(local: localMulti, target: freshPebble), .pullTarget, "fresh pebble node resolves to pullTarget")
        if case .success = PebblePairingPreflight.validatePullEnroll(local: localMulti, target: freshPebble) {
            passed += 1
        } else {
            expectTrue(false, "expected fresh pebble node pullEnroll to succeed")
        }

        // Parse pl=0 / pl=1 / pc query params from pebble://join URI.
        if let parsedStandalone = PebbleParsedMeshInviteURI.parse("pebble://join?p=peer-win&t=tok123&m=f6e5d4c3b2a1&s=1&pl=0") {
            expectEqual(parsedStandalone.pebbleLinked, false, "parsed pl=0")
        } else {
            expectTrue(false, "expected standalone invite URI to parse")
        }
        if let parsedLinked = PebbleParsedMeshInviteURI.parse("pebble://join?p=peer-mac&t=tok456&m=112233445566&s=3&pc=2&pl=1") {
            expectEqual(parsedLinked.pebbleLinked, true, "parsed pl=1")
            expectEqual(parsedLinked.peerCount, 2, "parsed pc=2")
        } else {
            expectTrue(false, "expected pebbleLinked invite URI to parse")
        }
    }
}
