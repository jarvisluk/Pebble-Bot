import CoreGraphics
import CoreText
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
        testPebbleDotsThreeStateTrailFonts()
        testSubBotSnapshotsSortingColorAndOverflow()
        testPlannerSingleAndMultiBotSubBotElevation()
        testContentStateSubBotCodableRoundTrip()
        print("LiveActivityV2Tests: \(passed) passed, \(failed) failed")
        if failed > 0 { exit(1) }
    }

    private static func testPebbleDotsThreeStateTrailFonts() {
        let fontDir = URL(fileURLWithPath: "apps/apple/PebbleLiveActivity")
        let layers: [(String, [CGFloat])] = [
            // Expected xMin at 10pt compact size (dot0=0.75, dot1=9.75, dot2=18.75) for steps 0, 1, 2
            ("PebbleDotsBright", [0.75, 9.75, 18.75]),
            ("PebbleDotsMid", [18.75, 0.75, 9.75]),
            ("PebbleDotsDim", [9.75, 18.75, 0.75])
        ]

        for (name, expectedMinX) in layers {
            let url = fontDir.appendingPathComponent("\(name).ttf")
            expectTrue(FileManager.default.fileExists(atPath: url.path), "\(name).ttf exists")
            var err: Unmanaged<CFError>?
            _ = CTFontManagerRegisterFontsForURL(url as CFURL, .process, &err)
            let ct = CTFontCreateWithName(name as CFString, 10.0, nil)
            expectEqual(CTFontCopyPostScriptName(ct) as String, name, "\(name) PostScript name")
            expectTrue(abs(CTFontGetAscent(ct) - 5.0) < 0.05, "\(name) compact ascent == 5.0pt")
            expectTrue(abs(CTFontGetDescent(ct) - 5.0) < 0.05, "\(name) compact descent == 5.0pt")

            var chars: [UniChar] = Array("0123456789:∶. ".utf16)
            var glyphs = [CGGlyph](repeating: 0, count: chars.count)
            let mapped = CTFontGetGlyphsForCharacters(ct, &chars, &glyphs, chars.count)
            expectTrue(mapped, "\(name) maps all ASCII/localized timer chars without fallback")

            for d in 0..<10 {
                let g = glyphs[d]
                var adv = CGSize.zero
                _ = CTFontGetAdvancesForGlyphs(ct, .horizontal, [g], &adv, 1)
                expectTrue(abs(adv.width - 25.0) < 0.05, "\(name) digit \(d) compact advance == 25.0pt")
                if let path = CTFontCreatePathForGlyph(ct, g, nil) {
                    let bb = path.boundingBoxOfPath
                    expectTrue(abs(bb.width - 5.5) < 0.05 && abs(bb.height - 5.5) < 0.05, "\(name) digit \(d) compact dot == 5.5pt")
                    expectTrue(abs(bb.minX - expectedMinX[d % 3]) < 0.05, "\(name) digit \(d) step \(d % 3) xMin")
                } else {
                    expectTrue(false, "\(name) digit \(d) glyph path non-nil")
                }
            }

            // Expanded / Lock Screen 11.8pt scale -> ~6.5pt dot
            let ctExpanded = CTFontCreateWithName(name as CFString, 11.8, nil)
            if let pathExp = CTFontCreatePathForGlyph(ctExpanded, glyphs[0], nil) {
                let bbExp = pathExp.boundingBoxOfPath
                expectTrue(abs(bbExp.width - 6.49) < 0.06, "\(name) expanded dot ~= 6.5pt")
            }
        }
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
        expectEqual(res.totalActive, 4, "4 active sub-bots")
        expectEqual(res.blockedCount, 1, "1 blocked sub-bot")
        expectEqual(res.displayed.count, 3, "capped to 3 displayed sub-bots")
        expectEqual(res.displayed.map(\.taskId), ["t3", "t1", "t4"], "blocked first, then running before queued")
        expectEqual(res.displayed[0].label, "@deploy", "preserves @ prefix without doubling")
        expectEqual(res.displayed[0].phase, "approval", "blocked sub-bot phase=approval")
        expectEqual(res.displayed[0].statusText, "bash: systemctl restart", "approval summary surfaced")
        expectEqual(res.displayed[1].label, "@swift-ui", "adds @ prefix to bare alias")
        expectEqual(res.displayed[1].statusText, "edit_file LiveActivityView", "live tool surfaced")
        expectEqual(res.displayed[2].statusText, "read_file push/types.go", "fallback last tool surfaced")
        for sub in res.displayed {
            expectTrue(sub.color != "#7aaa98", "sub-bot color contrasts with parent bot color")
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
}
