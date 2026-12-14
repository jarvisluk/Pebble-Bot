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
enum BotListLayoutTests {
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

    private static func expect(_ condition: Bool, _ label: String, file: StaticString = #file, line: UInt = #line) {
        expectEqual(condition, true, label, file: file, line: line)
    }

    private static func makeBot(_ id: String, name: String? = nil, tag: String? = nil) -> BotStatus {
        let json = """
        {"id":"\(id)","name":"\(name ?? id)","tag":"\(tag ?? "")","running":false,"busy":false}
        """
        return try! JSONDecoder().decode(BotStatus.self, from: Data(json.utf8))
    }

    static func main() {
        let bots = [makeBot("a"), makeBot("b"), makeBot("c"), makeBot("d")]
        let ids = bots.map(\.id)
        let ts = [
            "a": "2026-01-01T00:00:01Z",
            "b": "2026-01-01T00:00:02Z",
            "c": "2026-01-01T00:00:03Z",
            "d": "2026-01-01T00:00:04Z",
        ]

        var layout = BotListLayoutState()
        expect(!layout.resolve(bots: bots, lastTimestamps: ts, sortMode: .recent, query: "").showPinnedDivider, "no divider when nothing pinned")

        layout.togglePin("a")
        let onePinned = layout.resolve(bots: bots, lastTimestamps: ts, sortMode: .recent, query: "")
        expect(onePinned.showPinnedDivider, "divider shown when pinned and unpinned both exist")
        expectEqual(onePinned.pinned.map(\.id), ["a"], "pinned list contains a")
        expectEqual(onePinned.recentUnpinned.map(\.id), ["d", "c", "b"], "recent unpinned sorted newest first")

        layout.togglePin("b")
        layout.togglePin("c")
        expectEqual(layout.pinnedIds, ["c", "b", "a"], "new pins prepend")
        expect(layout.reorderPinned(draggedId: "a", targetId: "c", validBotIds: ids), "pinned reorder succeeds")
        expectEqual(layout.pinnedIds, ["a", "c", "b"], "pinned order updated")
        expectEqual(layout.resolve(bots: bots, lastTimestamps: ts, sortMode: .recent, query: "").pinned.map(\.id), ["a", "c", "b"], "recent respects pinned manual order")

        layout.togglePin("d")
        expect(!layout.resolve(bots: bots, lastTimestamps: ts, sortMode: .recent, query: "").showPinnedDivider, "no divider when all bots pinned")

        var grouped = BotListLayoutState(pinnedIds: ["a"])
        let gid = grouped.createGroup(name: "Engineering", initialBotId: "b", allBotIds: ids)
        expect(gid != nil, "group created")
        expect(grouped.moveBotToGroup(botId: "c", groupId: gid, allBotIds: ids), "move c into group")

        let manualRes = grouped.resolve(bots: bots, lastTimestamps: [:], sortMode: .manual, query: "")
        expect(manualRes.showPinnedDivider, "manual mode shows divider")
        expectEqual(manualRes.manualItems.count, 2, "1 group + 1 ungrouped bot")
        if case .group(let g, let members) = manualRes.manualItems[0] {
            expectEqual(g.name, "Engineering", "group name")
            expectEqual(members.map(\.id), ["b", "c"], "group members")
        } else {
            expect(false, "first manual item is group")
        }

        expect(grouped.reorderManualBot(draggedId: "c", targetBotId: "b", allBotIds: ids), "reorder inside group")
        expect(grouped.reorderManualBot(draggedId: "d", targetBotId: "b", allBotIds: ids), "drag ungrouped bot into group")
        let afterDrag = grouped.resolve(bots: bots, lastTimestamps: [:], sortMode: .manual, query: "")
        if case .group(_, let members) = afterDrag.manualItems[0] {
            expectEqual(members.map(\.id), ["c", "d", "b"], "group members after drag")
        } else {
            expect(false, "group remains first after drag")
        }

        expect(grouped.renameGroup(id: gid!, name: "Core"), "rename group")
        expect(grouped.toggleGroupCollapsed(id: gid!), "collapse group")
        expect(grouped.groups.first?.collapsed == true, "collapsed persisted")

        let search = grouped.resolve(bots: bots, lastTimestamps: [:], sortMode: .manual, query: "d")
        expect(search.isSearching, "search active")
        expectEqual(search.searchResults.map(\.id), ["d"], "search finds collapsed member")

        expect(grouped.dissolveGroup(id: gid!), "dissolve group")
        expect(grouped.groups.isEmpty, "groups cleared")
        let dissolved = grouped.resolve(bots: bots, lastTimestamps: [:], sortMode: .manual, query: "")
        expectEqual(
            dissolved.manualItems.compactMap { if case .bot(let it) = $0 { return it.id }; return nil },
            ["c", "d", "b"],
            "dissolved bots remain in place"
        )

        var multi = BotListLayoutState()
        let g1 = multi.createGroup(name: "G1", initialBotId: "a", allBotIds: ids)!
        let g2 = multi.createGroup(name: "G2", initialBotId: "b", allBotIds: ids)!
        expect(multi.reorderManualGroup(draggedGroupId: g2, targetEntry: .group(g1), allBotIds: ids), "reorder groups")
        let reordered = multi.resolve(bots: bots, lastTimestamps: [:], sortMode: .manual, query: "")
        expectEqual(reordered.manualItems.map(\.id), ["group:\(g2)", "group:\(g1)", "bot:c", "bot:d"], "group order applied")

        print("BotListLayoutTests: \(passed) passed, \(failed) failed")
        if failed > 0 { exit(1) }
    }
}
