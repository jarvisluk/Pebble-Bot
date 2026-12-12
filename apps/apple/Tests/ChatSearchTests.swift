import Foundation

@main
enum ChatSearchTests {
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

    private struct Msg: ChatSearchMessage {
        var id: String
        var role: String
    }

    private static func hit(_ id: String, role: String = "assistant", from: String? = nil, to: String? = nil) -> ChatHistoryHit {
        ChatHistoryHit(messageId: id, sessionId: "s1", botId: "alpha", turn: 1, role: role, from: from, to: to, excerpt: "x", createdAt: nil, tools: nil)
    }

    static func main() {
        // Decoding the backend payload.
        let json = """
        {"query":"foo","total":2,"returned":2,"hasMore":false,
         "hits":[{"messageId":"m9","sessionId":"s","botId":"alpha","turn":3,"role":"user","excerpt":"…foo…","createdAt":"2026-12-01T00:00:00Z","tools":[]},
                 {"messageId":"m2","sessionId":"s","turn":1,"role":"bot_in","from":"bot:beta","excerpt":"Foo bar"}]}
        """
        let resp = try? JSONDecoder().decode(ChatHistorySearchResp.self, from: Data(json.utf8))
        expectEqual(resp?.hits?.map(\.messageId), ["m9", "m2"], "decodes hits in order")
        expectEqual(resp?.hits?.last?.from, "bot:beta", "decodes from")
        expectEqual(resp?.total, 2, "decodes total")

        // Loaded detection.
        let messages = [Msg(id: "m1", role: "user"), Msg(id: "m2", role: "assistant"), Msg(id: "r1", role: "context_rotation"), Msg(id: "", role: "user")]
        let loaded = ChatSearchLogic.loadedIds(messages)
        expectEqual(loaded, Set(["m1", "m2"]), "loaded ids skip rotation and empty ids")

        // Hits newest-first: h0 (not loaded), h1, h2 (not loaded), h3.
        let hits = [hit("m9"), hit("m5"), hit("m4"), hit("m1")]
        let win: Set<String> = ["m5", "m1"]
        expectEqual(ChatSearchLogic.step(hits, loaded: win, current: -1, direction: .older), 1, "older from none picks newest loaded")
        expectEqual(ChatSearchLogic.step(hits, loaded: win, current: 1, direction: .older), 3, "older skips unloaded")
        expectEqual(ChatSearchLogic.step(hits, loaded: win, current: 3, direction: .older), 3, "older stays at oldest loaded")
        expectEqual(ChatSearchLogic.step(hits, loaded: win, current: 3, direction: .newer), 1, "newer skips unloaded")
        expectEqual(ChatSearchLogic.step(hits, loaded: win, current: 1, direction: .newer), 1, "newer stays at newest loaded")
        expectEqual(ChatSearchLogic.step(hits, loaded: win, current: -1, direction: .newer), 3, "newer from none picks oldest loaded")
        expectEqual(ChatSearchLogic.step(hits, loaded: [], current: -1, direction: .older), -1, "nothing jumpable")
        expectEqual(ChatSearchLogic.step([], loaded: win, current: -1, direction: .newer), -1, "no hits")

        let pos = ChatSearchLogic.position(hits, loaded: win, current: 3)
        expectEqual(pos.index, 2, "n counts loaded hits from newest")
        expectEqual(pos.total, 2, "m counts loaded hits only")
        expectEqual(ChatSearchLogic.position(hits, loaded: win, current: -1).index, 0, "n is 0 before a jump")
        expectEqual(ChatSearchLogic.position(hits, loaded: win, current: 0).index, 0, "unloaded current has no position")

        // Highlight segments.
        let segs = ChatSearchLogic.highlightSegments("Foo and foo, FOO!", query: " foo ")
        expectEqual(segs.map(\.text), ["Foo", " and ", "foo", ", ", "FOO", "!"], "case-insensitive segments")
        expectEqual(segs.map(\.hit), [true, false, true, false, true, false], "segment hit flags")
        expectEqual(ChatSearchLogic.highlightSegments("abc", query: "").map(\.hit), [false], "empty query is plain")
        expectEqual(ChatSearchLogic.highlightSegments("abc", query: "zz").map(\.text), ["abc"], "no match is plain")
        expectEqual(ChatSearchLogic.highlightSegments("搜索对话内容", query: "对话").map(\.text), ["搜索", "对话", "内容"], "CJK substring")

        // Sender resolution.
        expectEqual(ChatSearchLogic.sender(role: "user", from: nil, to: nil), .you, "user is you")
        expectEqual(ChatSearchLogic.sender(role: "assistant", from: nil, to: nil), .bot, "assistant is bot")
        expectEqual(ChatSearchLogic.sender(role: "agent_reply", from: nil, to: nil), .bot, "agent_reply is bot")
        expectEqual(ChatSearchLogic.sender(role: "bot_in", from: "bot:beta", to: nil), .peer("beta"), "bot_in uses from peer")
        expectEqual(ChatSearchLogic.sender(role: "bot_out", from: nil, to: "gamma"), .peer("gamma"), "bot_out uses to peer")
        expectEqual(ChatSearchLogic.sender(role: "bot_in", from: nil, to: nil), .bot, "missing peer falls back to bot")

        // Jump-to-latest badge counting.
        let base: Set<String> = ["m1", "m2"]
        let later = [Msg(id: "m1", role: "user"), Msg(id: "m2", role: "assistant"), Msg(id: "m3", role: "assistant"),
                     Msg(id: "r2", role: "context_rotation"), Msg(id: "i1", role: "internal"), Msg(id: "c1", role: "bot_in"), Msg(id: "a1", role: "agent_reply")]
        expectEqual(ChatSearchLogic.newMessageCount(baseline: base, messages: later), 3, "counts visible new messages")
        expectEqual(ChatSearchLogic.newMessageCount(baseline: nil, messages: later), 0, "no baseline means at bottom")
        expectEqual(ChatSearchLogic.newMessageCount(baseline: Set(later.map(\.id)), messages: later), 0, "nothing new")

        // Away-from-bottom threshold and auto-follow.
        expectEqual(ChatSearchLogic.isAwayFromBottom(distance: 200, viewport: 200), false, "small viewport uses 240 floor")
        expectEqual(ChatSearchLogic.isAwayFromBottom(distance: 241, viewport: 200), true, "beyond floor is away")
        expectEqual(ChatSearchLogic.isAwayFromBottom(distance: 700, viewport: 1000), false, "within 0.8 screen")
        expectEqual(ChatSearchLogic.isAwayFromBottom(distance: 801, viewport: 1000), true, "beyond 0.8 screen")
        expectEqual(ChatSearchLogic.scrollZone(distance: 100, viewport: 1000), .nearBottom, "under 160 is nearBottom")
        expectEqual(ChatSearchLogic.scrollZone(distance: 200, viewport: 1000), .middle, "160..800 is middle")
        expectEqual(ChatSearchLogic.scrollZone(distance: 801, viewport: 1000), .far, "above 800 is far")
        expectEqual(ChatSearchLogic.nextAwayFromBottom(current: false, zone: .middle), false, "middle keeps false")
        expectEqual(ChatSearchLogic.nextAwayFromBottom(current: false, zone: .far), true, "far enters away")
        expectEqual(ChatSearchLogic.nextAwayFromBottom(current: true, zone: .middle), true, "middle keeps true")
        expectEqual(ChatSearchLogic.nextAwayFromBottom(current: true, zone: .nearBottom), false, "nearBottom exits away")
        expectEqual(ChatSearchLogic.shouldAutoFollow(awayFromBottom: false, forced: false), true, "near bottom follows")
        expectEqual(ChatSearchLogic.shouldAutoFollow(awayFromBottom: true, forced: false), false, "away does not follow")
        expectEqual(ChatSearchLogic.shouldAutoFollow(awayFromBottom: true, forced: true), true, "own send follows")

        print("ChatSearchTests: \(passed) passed, \(failed) failed")
        if failed > 0 {
            exit(1)
        }
    }
}
