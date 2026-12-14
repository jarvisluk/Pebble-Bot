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

        expectEqual(ChatSearchLogic.isAwayFromBottom(distance: 190, viewport: 200), false, "small viewport uses 200 floor")
        expectEqual(ChatSearchLogic.isAwayFromBottom(distance: 201, viewport: 200), true, "beyond floor is away")
        expectEqual(ChatSearchLogic.isAwayFromBottom(distance: 350, viewport: 1000), false, "within 360 cap")
        expectEqual(ChatSearchLogic.isAwayFromBottom(distance: 361, viewport: 1000), true, "beyond 360 cap")
        expectEqual(ChatSearchLogic.scrollZone(distance: 100, viewport: 1000), .nearBottom, "under 120 is nearBottom")
        expectEqual(ChatSearchLogic.scrollZone(distance: 200, viewport: 1000), .middle, "120..360 is middle")
        expectEqual(ChatSearchLogic.scrollZone(distance: 361, viewport: 1000), .far, "above 360 is far")
        expectEqual(ChatSearchLogic.nextAwayFromBottom(current: false, zone: .middle), false, "middle keeps false")
        expectEqual(ChatSearchLogic.nextAwayFromBottom(current: false, zone: .far), true, "far enters away")
        expectEqual(ChatSearchLogic.nextAwayFromBottom(current: true, zone: .middle), true, "middle keeps true")
        expectEqual(ChatSearchLogic.nextAwayFromBottom(current: true, zone: .nearBottom), false, "nearBottom exits away")
        expectEqual(
            ChatSearchLogic.isPureContentGrowth(prevHeightBucket: 100, nextHeightBucket: 130, prevOffsetBucket: 80, nextOffsetBucket: 80, userScrolling: false),
            true,
            "streaming growth without upward scroll stays pinned"
        )
        expectEqual(
            ChatSearchLogic.isPureContentGrowth(prevHeightBucket: 100, nextHeightBucket: 100, prevOffsetBucket: 80, nextOffsetBucket: 40, userScrolling: false),
            false,
            "upward wheel scroll without phase transition unpins immediately"
        )
        expectEqual(
            ChatSearchLogic.isPureContentGrowth(prevHeightBucket: 100, nextHeightBucket: 130, prevOffsetBucket: 80, nextOffsetBucket: 50, userScrolling: false),
            false,
            "upward scroll during growth unpins immediately"
        )
        expectEqual(
            ChatSearchLogic.distanceToBottom(contentSizeHeight: 1500, visibleRectMaxY: 1620, bottomInset: 120),
            0,
            "at bottom with safe-area insets reports zero distance"
        )
        expectEqual(
            ChatSearchLogic.distanceToBottom(contentSizeHeight: 1500, visibleRectMaxY: 520, bottomInset: 120),
            1100,
            "at top with safe-area insets reports exact remaining height"
        )
        expectEqual(
            ChatSearchLogic.distanceToBottom(contentSizeHeight: 200, visibleRectMaxY: 520, bottomInset: 120),
            0,
            "short content clamps distance to zero"
        )
        expectEqual(
            ChatSearchLogic.isPassiveViewportShrink(prevViewportBucket: 155, nextViewportBucket: 70, prevOffsetBucket: 200, nextOffsetBucket: 200, userScrolling: false),
            true,
            "keyboard opening shrinks viewport without unpinning"
        )
        expectEqual(
            ChatSearchLogic.isPassiveViewportShrink(prevViewportBucket: 155, nextViewportBucket: 70, prevOffsetBucket: 200, nextOffsetBucket: 160, userScrolling: false),
            false,
            "upward scroll during viewport shrink still unpins"
        )
        expectEqual(
            ChatSearchLogic.isPassiveViewportShrink(prevViewportBucket: 155, nextViewportBucket: 70, prevOffsetBucket: 200, nextOffsetBucket: 200, userScrolling: true),
            false,
            "user scrolling during viewport shrink is not passive"
        )
        expectEqual(
            ChatSearchLogic.isPassiveViewportShrink(prevViewportBucket: 0, nextViewportBucket: 155, prevOffsetBucket: 0, nextOffsetBucket: 0, userScrolling: false),
            false,
            "initial viewport layout is not a shrink"
        )
        expectEqual(
            ChatSearchLogic.isPassiveViewportShrink(prevViewportBucket: 86, nextViewportBucket: 86, prevBottomInsetBucket: 37, nextBottomInsetBucket: 112, prevOffsetBucket: 200, nextOffsetBucket: 200, userScrolling: false),
            true,
            "bottom inset growth during keyboard animation is a passive shrink"
        )
        expectEqual(
            ChatSearchLogic.bottomScrollTargetY(contentSizeHeight: 1588, containerHeight: 331),
            1257,
            "normalized bottom target Y equals content minus container height"
        )
        expectEqual(
            ChatSearchLogic.bottomScrollTargetY(contentSizeHeight: 200, containerHeight: 642),
            0,
            "short content clamps bottom target Y to zero"
        )
        expectEqual(
            ChatSearchLogic.isUserUpwardScroll(
                prevHeightBucket: 400,
                nextHeightBucket: 400,
                prevViewportBucket: 150,
                nextViewportBucket: 150,
                prevOffsetBucket: 250,
                nextOffsetBucket: 245,
                resized: false
            ),
            true,
            "upward offset change at constant height detects user upward scroll"
        )
        expectEqual(
            ChatSearchLogic.isUserUpwardScroll(
                prevHeightBucket: 400,
                nextHeightBucket: 412,
                prevViewportBucket: 150,
                nextViewportBucket: 150,
                prevOffsetBucket: 250,
                nextOffsetBucket: 245,
                resized: false
            ),
            true,
            "upward offset change during concurrent streaming growth still detects user upward scroll"
        )
        expectEqual(
            ChatSearchLogic.isUserUpwardScroll(
                prevHeightBucket: 412,
                nextHeightBucket: 400,
                prevViewportBucket: 150,
                nextViewportBucket: 150,
                prevOffsetBucket: 250,
                nextOffsetBucket: 238,
                resized: false
            ),
            false,
            "content height shrink clamping offset downward is not treated as user upward scroll"
        )
        expectEqual(
            ChatSearchLogic.isUserUpwardScroll(
                prevHeightBucket: 400,
                nextHeightBucket: 400,
                prevViewportBucket: 100,
                nextViewportBucket: 150,
                prevOffsetBucket: 250,
                nextOffsetBucket: 200,
                resized: false
            ),
            false,
            "keyboard closing viewport expansion clamping offset is not treated as user upward scroll"
        )
        expectEqual(
            ChatSearchLogic.isUserUpwardScroll(
                prevHeightBucket: 400,
                nextHeightBucket: 400,
                prevViewportBucket: 150,
                nextViewportBucket: 150,
                prevBottomInsetBucket: 100,
                nextBottomInsetBucket: 30,
                prevOffsetBucket: 250,
                nextOffsetBucket: 180,
                resized: false
            ),
            false,
            "bottom inset shrink clamping offset is not treated as user upward scroll"
        )
        expectEqual(
            ChatSearchLogic.isUserUpwardScroll(
                prevHeightBucket: 400,
                nextHeightBucket: 400,
                prevViewportBucket: 150,
                nextViewportBucket: 150,
                prevOffsetBucket: 250,
                nextOffsetBucket: 245,
                resized: true
            ),
            false,
            "width resize is never treated as user upward scroll"
        )
        expectEqual(
            ChatSearchLogic.shouldAutoFollow(isPinned: true, isJumpingToLatest: false, isUserScrolling: true, force: false),
            false,
            "active user scrolling suppresses non-forced auto-follow even when still pinned"
        )
        expectEqual(
            ChatSearchLogic.shouldAutoFollow(isPinned: true, isJumpingToLatest: false, isUserScrolling: true, force: true),
            true,
            "forced auto-follow (send or jump) overrides active scrolling"
        )
        expectEqual(
            ChatSearchLogic.shouldAutoFollow(isPinned: true, isJumpingToLatest: false, isUserScrolling: false, force: false),
            true,
            "pinned idle scroll view auto-follows"
        )
        expectEqual(
            ChatSearchLogic.shouldEmitBottomScroll(distanceToBottom: 1.5),
            false,
            "already at bottom skips redundant scrollTo"
        )
        expectEqual(
            ChatSearchLogic.shouldEmitBottomScroll(distanceToBottom: 12.0),
            true,
            "distance beyond tolerance emits scrollTo"
        )
        expectEqual(
            ChatSearchLogic.shouldEmitBottomScroll(distanceToBottom: 0, force: true),
            true,
            "forced scroll always emits"
        )

        expectEqual(
            ChatTimelineWindow.sliceStartIndex(totalCount: 168, visibleLimit: ChatTimelineWindow.initialLimit),
            148,
            "initial window slice keeps latest 20 rows for fast entry"
        )
        expectEqual(
            ChatTimelineWindow.sliceStartIndex(totalCount: 168, visibleLimit: 40),
            128,
            "window slice keeps latest 40 rows for long conversations"
        )
        expectEqual(
            ChatTimelineWindow.sliceStartIndex(totalCount: 25, visibleLimit: 40),
            0,
            "short conversations start at index zero"
        )
        expectEqual(
            ChatTimelineWindow.expandedLimit(currentLimit: 40, totalCount: 168),
            70,
            "expanding window grows by one page"
        )
        expectEqual(
            ChatTimelineWindow.expandedLimit(currentLimit: 150, totalCount: 168),
            168,
            "expanding window clamps to total count"
        )
        expectEqual(
            ChatTimelineWindow.limitCovering(index: 12, totalCount: 168, currentLimit: 40),
            166,
            "search jump expands window to cover earlier target index with buffer"
        )
        expectEqual(
            ChatTimelineWindow.limitCovering(index: 155, totalCount: 168, currentLimit: 40),
            40,
            "search jump inside current window keeps current limit"
        )
        expectEqual(
            ChatTimelineWindow.preservedPrependTargetY(prevContentHeight: 12000, newContentHeight: 15400, prevNormalizedY: 180),
            3580,
            "prepend preserves exact vertical reading offset"
        )
        expectEqual(
            ChatTimelineWindow.preservedPrependTargetY(prevContentHeight: 12000, newContentHeight: 11800, prevNormalizedY: 180),
            180,
            "non-growing prepend does not move offset backward"
        )
        expectEqual(
            ChatSearchLogic.shouldFollowHistorySync(hasUserScrolledAway: false, hasTopScrollRequest: false, isSearchingJump: false),
            true,
            "history sync snaps to bottom when user has not scrolled away"
        )
        expectEqual(
            ChatSearchLogic.shouldFollowHistorySync(hasUserScrolledAway: true, hasTopScrollRequest: false, isSearchingJump: false),
            false,
            "history sync respects user who scrolled up to read earlier messages"
        )
        expectEqual(
            ChatSearchLogic.shouldFollowHistorySync(hasUserScrolledAway: false, hasTopScrollRequest: true, isSearchingJump: false),
            false,
            "history sync does not override explicit top scroll request"
        )
        expectEqual(
            ChatSearchLogic.shouldFollowHistorySync(hasUserScrolledAway: false, hasTopScrollRequest: false, isSearchingJump: true),
            false,
            "history sync does not override active search jump"
        )
        expectEqual(
            ChatSearchLogic.shouldIgnoreNonUserGeometryUnpin(userScrolling: false, withinSuppressionWindow: true, heightChanged: true),
            true,
            "layout height replacement during suppression window does not unpin"
        )
        expectEqual(
            ChatSearchLogic.shouldIgnoreNonUserGeometryUnpin(userScrolling: false, withinSuppressionWindow: true, heightChanged: false),
            false,
            "wheel scroll at constant height still unpins during suppression window"
        )
        expectEqual(
            ChatSearchLogic.shouldIgnoreNonUserGeometryUnpin(userScrolling: true, withinSuppressionWindow: true, heightChanged: true),
            false,
            "active user scrolling always unpins"
        )
        expectEqual(
            ChatSearchLogic.shouldIgnoreNonUserGeometryUnpin(userScrolling: false, withinSuppressionWindow: false, heightChanged: true),
            false,
            "expired suppression window allows normal geometry checks"
        )

        print("ChatSearchTests: \(passed) passed, \(failed) failed")
        if failed > 0 {
            exit(1)
        }
    }
}
