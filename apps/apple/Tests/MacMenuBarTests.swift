import Foundation
#if canImport(AppKit)
import AppKit
typealias PlatformImage = NSImage
#elseif canImport(UIKit)
import UIKit
typealias PlatformImage = UIImage
#endif

func parseISO(_ raw: String?) -> Date? {
    guard let raw, !raw.isEmpty else { return nil }
    return ISO8601DateFormatter().date(from: raw)
}

@main
enum MacMenuBarTests {
    private static var passed = 0
    private static var failed = 0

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
        expectEqual(
            MacMenuBarPlanner.hostDisplayName(link: "tailscale://mac-mini.kooka.ts.net:3789#token=abc", fallback: "Remote"),
            "mac-mini",
            "tailscale link extracts short host"
        )
        expectEqual(
            MacMenuBarPlanner.hostDisplayName(link: "http://192.168.1.42:3789", fallback: "Remote"),
            "192.168.1.42",
            "http link extracts IP host"
        )
        expectEqual(
            MacMenuBarPlanner.hostDisplayName(link: "tailcat://connect/node-1?port=3789", fallback: "Remote"),
            "Remote",
            "tailcat link uses fallback display name"
        )
        expectEqual(
            MacMenuBarPlanner.hostDisplayName(link: "mesh://peer-abc", fallback: "Remote"),
            "Remote",
            "mesh link uses fallback display name"
        )

        let bots: [BotStatus] = [
            BotStatus(id: "idle-old", name: "Docs", avatar: "pebble-2", color: "#e0a23a", busy: false),
            BotStatus(id: "pinned", name: "Pinned", avatar: "pebble-3", color: "#9a7bc0", busy: false),
            BotStatus(id: "unread", name: "Assistant", avatar: "pebble-1", color: "#7aaa98", busy: false),
            BotStatus(id: "working", name: "Researcher", avatar: "pebble-4", color: "#5b8bb5", busy: true),
            BotStatus(id: "clone-busy", name: "CloneParent", busy: false),
            BotStatus(id: "extra", name: "Extra", busy: false),
        ]
        let tasks: [String: [BotTask]] = [
            "clone-busy": [BotTask(id: "tsk1", botId: "clone-busy", kind: "subagent", prompt: "test", status: "running")],
        ]
        let approvals = [
            PendingApproval(id: "ap1", botId: "working", botName: nil, toolName: "bash"),
        ]
        let takeovers = [
            TakeoverRequest(id: "to1", target: "node-macmini", botId: "unread", botName: nil, reason: "Login"),
        ]
        let questions = [
            PendingQuestion(id: "q1", botId: "pinned", botName: "Pinned", fields: []),
        ]
        let secrets = [
            PendingSecretRequest(id: "s1", botId: "idle-old", botName: nil, label: "Token", delivery: "env"),
        ]
        let targets = [
            DesktopTarget(id: "self-mac", name: "My MacBook"),
            DesktopTarget(id: "node-predator", name: "Predator"),
            DesktopTarget(id: "node-macmini", name: "Mac mini"),
        ]

        let snap = MacMenuBarPlanner.build(
            bots: bots,
            unread: ["unread": 3],
            tools: ["working": "grep"],
            lastMessages: [:],
            tasks: tasks,
            pinnedIds: ["pinned"],
            approvals: approvals,
            questions: questions,
            secrets: secrets,
            takeovers: takeovers,
            desktopTargets: targets,
            resolveDesktopName: { $0.name ?? $0.id },
            isSelfControlDesktop: { $0 == "self-mac" },
            isConnected: true,
            connIsError: false,
            hostMode: "remote",
            hostLink: "tailscale://mac-mini.ts.net:3789",
            hostStatusState: "",
            hostDaemonError: "",
            failoverActive: false,
            canFailback: false,
            remoteFallbackName: "Remote"
        )

        expectEqual(snap.attentionCount, 4, "total attention count aggregates all 4 kinds")
        expectEqual(snap.attentions.map(\.kind), [.takeover, .approval, .question, .secret], "attentions ordered takeover -> approval -> question -> secret")
        expectEqual(snap.attentions[0].botName, "Assistant", "takeover resolves bot name from bots map")
        expectEqual(snap.attentions[0].botAvatar, "pebble-1", "takeover propagates bot avatar from bots map")
        expectEqual(snap.attentions[0].botColor, "#7aaa98", "takeover propagates bot color from bots map")
        expectEqual(snap.attentions[1].botName, "Researcher", "approval resolves bot name from bots map")
        expectEqual(snap.attentions[1].botColor, "#5b8bb5", "approval propagates bot color from bots map")
        expectEqual(snap.bots[0].avatar, "pebble-4", "bot item carries avatar")
        expectEqual(snap.bots[0].color, "#5b8bb5", "bot item carries color")
        expectEqual(snap.bots[0].botIndex, 3, "bot item preserves original bot list index for palette fallback")
        expectEqual(snap.hostBanner, .none, "healthy remote connection shows no host banner")
        expectEqual(snap.hasBusyBots, true, "detects busy bots")
        expectEqual(snap.bots.count, 5, "caps bot list to 5 entries")
        expectEqual(snap.bots.map(\.id), ["working", "clone-busy", "unread", "pinned", "idle-old"], "bots ordered busy -> unread -> pinned -> idle")
        expectEqual(snap.desktopTargets.map(\.id), ["node-macmini", "node-predator", "self-mac"], "desktops ordered takeover -> remote -> self")

        let offlineSnap = MacMenuBarPlanner.build(
            bots: [],
            unread: [:],
            tools: [:],
            lastMessages: [:],
            tasks: [:],
            pinnedIds: [],
            approvals: [],
            questions: [],
            secrets: [],
            takeovers: [],
            desktopTargets: [],
            resolveDesktopName: { $0.id },
            isSelfControlDesktop: { _ in false },
            isConnected: false,
            connIsError: true,
            hostMode: "remote",
            hostLink: "tailscale://mac-mini.ts.net:3789",
            hostStatusState: "error",
            hostDaemonError: "",
            failoverActive: false,
            canFailback: false,
            remoteFallbackName: "Remote"
        )
        expectEqual(offlineSnap.hostBanner, .remoteOffline(hostLabel: "mac-mini"), "remote error shows remoteOffline banner")

        let failoverSnap = MacMenuBarPlanner.build(
            bots: [],
            unread: [:],
            tools: [:],
            lastMessages: [:],
            tasks: [:],
            pinnedIds: [],
            approvals: [],
            questions: [],
            secrets: [],
            takeovers: [],
            desktopTargets: [],
            resolveDesktopName: { $0.id },
            isSelfControlDesktop: { _ in false },
            isConnected: true,
            connIsError: false,
            hostMode: "local",
            hostLink: "tailscale://mac-mini.ts.net:3789",
            hostStatusState: "",
            hostDaemonError: "",
            failoverActive: true,
            canFailback: true,
            remoteFallbackName: "Remote"
        )
        expectEqual(failoverSnap.hostBanner, .localFailover(hostLabel: "mac-mini"), "active failover shows localFailover banner")

        if failed > 0 {
            fputs("MacMenuBarTests: \(passed) passed, \(failed) failed\n", stderr)
            exit(1)
        }
        print("MacMenuBarTests: \(passed) passed, 0 failed")
    }
}
