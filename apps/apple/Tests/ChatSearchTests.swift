import Foundation; @main
enum ChatSearchTests {
    private static var passed = 0; private static var failed = 0; private static func expectEqual<T: Equatable>(_ actual: T, _ expected: T, _ label: String, file: StaticString = #file, line: UInt = #line) { if actual == expected { passed += 1 } else { failed += 1; fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected)\n  actual:   \(actual)\n", stderr) } }; private struct Msg: ChatSearchMessage { var id: String; var role: String }; private static func hit(_ id: String, role: String = "assistant", from: String? = nil, to: String? = nil) -> ChatHistoryHit { ChatHistoryHit(messageId: id, sessionId: "s1", botId: "alpha", turn: 1, role: role, from: from, to: to, excerpt: "x", createdAt: nil, tools: nil) }
    static func main() {
        let json = """
        {"query":"foo","total":2,"returned":2,"hasMore":false,
         "hits":[{"messageId":"m9","sessionId":"s","botId":"alpha","turn":3,"role":"user","excerpt":"…foo…","createdAt":"2026-12-01T00:00:00Z","tools":[]},
                 {"messageId":"m2","sessionId":"s","turn":1,"role":"bot_in","from":"bot:beta","excerpt":"Foo bar"}]}
        """
        let resp = try? JSONDecoder().decode(ChatHistorySearchResp.self, from: Data(json.utf8)); expectEqual(resp?.hits?.map(\.messageId), ["m9", "m2"], "decodes hits in order"); expectEqual(resp?.hits?.last?.from, "bot:beta", "decodes from"); expectEqual(resp?.total, 2, "decodes total"); let messages = [Msg(id: "m1", role: "user"), Msg(id: "m2", role: "assistant"), Msg(id: "r1", role: "context_rotation"), Msg(id: "", role: "user")]; let loaded = ChatSearchLogic.loadedIds(messages); expectEqual(loaded, Set(["m1", "m2"]), "loaded ids skip rotation and empty ids"); let hits = [hit("m9"), hit("m5"), hit("m4"), hit("m1")]; let win: Set<String> = ["m5", "m1"]; expectEqual(ChatSearchLogic.step(hits, loaded: win, current: -1, direction: .older), 1, "older from none picks newest loaded"); expectEqual(ChatSearchLogic.step(hits, loaded: win, current: 1, direction: .older), 3, "older skips unloaded")
        expectEqual(ChatSearchLogic.step(hits, loaded: win, current: 3, direction: .older), 3, "older stays at oldest loaded"); expectEqual(ChatSearchLogic.step(hits, loaded: win, current: 3, direction: .newer), 1, "newer skips unloaded"); expectEqual(ChatSearchLogic.step(hits, loaded: win, current: 1, direction: .newer), 1, "newer stays at newest loaded"); expectEqual(ChatSearchLogic.step(hits, loaded: win, current: -1, direction: .newer), 3, "newer from none picks oldest loaded"); expectEqual(ChatSearchLogic.step(hits, loaded: [], current: -1, direction: .older), -1, "nothing jumpable"); expectEqual(ChatSearchLogic.step([], loaded: win, current: -1, direction: .newer), -1, "no hits"); let pos = ChatSearchLogic.position(hits, loaded: win, current: 3); expectEqual(pos.index, 2, "n counts loaded hits from newest"); expectEqual(pos.total, 2, "m counts loaded hits only"); expectEqual(ChatSearchLogic.position(hits, loaded: win, current: -1).index, 0, "n is 0 before a jump"); expectEqual(ChatSearchLogic.position(hits, loaded: win, current: 0).index, 0, "unloaded current has no position")
        let segs = ChatSearchLogic.highlightSegments("Foo and foo, FOO!", query: " foo "); expectEqual(segs.map(\.text), ["Foo", " and ", "foo", ", ", "FOO", "!"], "case-insensitive segments"); expectEqual(segs.map(\.hit), [true, false, true, false, true, false], "segment hit flags"); expectEqual(ChatSearchLogic.highlightSegments("abc", query: "").map(\.hit), [false], "empty query is plain"); expectEqual(ChatSearchLogic.highlightSegments("abc", query: "zz").map(\.text), ["abc"], "no match is plain"); expectEqual(ChatSearchLogic.highlightSegments("搜索对话内容", query: "对话").map(\.text), ["搜索", "对话", "内容"], "CJK substring"); expectEqual(ChatSearchLogic.sender(role: "user", from: nil, to: nil), .you, "user is you"); expectEqual(ChatSearchLogic.sender(role: "assistant", from: nil, to: nil), .bot, "assistant is bot"); expectEqual(ChatSearchLogic.sender(role: "agent_reply", from: nil, to: nil), .bot, "agent_reply is bot"); expectEqual(ChatSearchLogic.sender(role: "bot_in", from: "bot:beta", to: nil), .peer("beta"), "bot_in uses from peer"); expectEqual(ChatSearchLogic.sender(role: "bot_out", from: nil, to: "gamma"), .peer("gamma"), "bot_out uses to peer"); expectEqual(ChatSearchLogic.sender(role: "bot_in", from: nil, to: nil), .bot, "missing peer falls back to bot"); let base: Set<String> = ["m1", "m2"]
        let later = [Msg(id: "m1", role: "user"), Msg(id: "m2", role: "assistant"), Msg(id: "m3", role: "assistant"), Msg(id: "r2", role: "context_rotation"), Msg(id: "i1", role: "internal"), Msg(id: "c1", role: "bot_in"), Msg(id: "a1", role: "agent_reply")]; expectEqual(ChatSearchLogic.newMessageCount(baseline: base, messages: later), 3, "counts visible new messages"); expectEqual(ChatSearchLogic.newMessageCount(baseline: base, messages: later, liveIds: []), 0, "history-synced messages without live arrival are not counted as new"); expectEqual(ChatSearchLogic.newMessageCount(baseline: base, messages: later, liveIds: ["m3", "a1"]), 2, "only live incoming messages beyond synced history are counted"); expectEqual(ChatSearchLogic.newMessageCount(baseline: nil, messages: later), 0, "no baseline means at bottom"); expectEqual(ChatSearchLogic.newMessageCount(baseline: Set(later.map(\.id)), messages: later), 0, "nothing new"); expectEqual(ChatSearchLogic.isAwayFromBottom(distance: 190, viewport: 200), false, "small viewport uses 200 floor"); expectEqual(ChatSearchLogic.isAwayFromBottom(distance: 201, viewport: 200), true, "beyond floor is away"); expectEqual(ChatSearchLogic.isAwayFromBottom(distance: 350, viewport: 1000), false, "within 360 cap")
        expectEqual(ChatSearchLogic.isAwayFromBottom(distance: 361, viewport: 1000), true, "beyond 360 cap"); expectEqual(ChatSearchLogic.scrollZone(distance: 100, viewport: 1000), .nearBottom, "under 120 is nearBottom"); expectEqual(ChatSearchLogic.scrollZone(distance: 200, viewport: 1000), .middle, "120..360 is middle"); expectEqual(ChatSearchLogic.scrollZone(distance: 361, viewport: 1000), .far, "above 360 is far"); expectEqual(ChatSearchLogic.nextAwayFromBottom(current: false, zone: .middle), false, "middle keeps false"); expectEqual(ChatSearchLogic.nextAwayFromBottom(current: false, zone: .far), true, "far enters away"); expectEqual(ChatSearchLogic.nextAwayFromBottom(current: true, zone: .middle), true, "middle keeps true"); expectEqual(ChatSearchLogic.nextAwayFromBottom(current: true, zone: .nearBottom), false, "nearBottom exits away")
        expectEqual(ChatSearchLogic.isPureContentGrowth(prevHeightBucket: 100, nextHeightBucket: 130, prevOffsetBucket: 80, nextOffsetBucket: 80, userScrolling: false), true, "streaming growth without upward scroll stays pinned"); expectEqual(ChatSearchLogic.isPureContentGrowth(prevHeightBucket: 100, nextHeightBucket: 100, prevOffsetBucket: 80, nextOffsetBucket: 40, userScrolling: false), false, "upward wheel scroll without phase transition unpins immediately"); expectEqual(ChatSearchLogic.isPureContentGrowth(prevHeightBucket: 100, nextHeightBucket: 130, prevOffsetBucket: 80, nextOffsetBucket: 50, userScrolling: false), false, "upward scroll during growth unpins immediately"); expectEqual(ChatSearchLogic.distanceToBottom(contentSizeHeight: 1500, visibleRectMaxY: 1620, bottomInset: 120), 0, "at bottom with safe-area insets reports zero distance"); expectEqual(ChatSearchLogic.distanceToBottom(contentSizeHeight: 1500, visibleRectMaxY: 520, bottomInset: 120), 1100, "at top with safe-area insets reports exact remaining height")
        expectEqual(ChatSearchLogic.distanceToBottom(contentSizeHeight: 200, visibleRectMaxY: 520, bottomInset: 120), 0, "short content clamps distance to zero"); expectEqual(ChatSearchLogic.isPassiveViewportShrink(prevViewportBucket: 155, nextViewportBucket: 70, prevOffsetBucket: 200, nextOffsetBucket: 200, userScrolling: false), true, "keyboard opening shrinks viewport without unpinning"); expectEqual(ChatSearchLogic.isPassiveViewportShrink(prevViewportBucket: 155, nextViewportBucket: 70, prevOffsetBucket: 200, nextOffsetBucket: 160, userScrolling: false), false, "upward scroll during viewport shrink still unpins"); expectEqual(ChatSearchLogic.isPassiveViewportShrink(prevViewportBucket: 155, nextViewportBucket: 70, prevOffsetBucket: 200, nextOffsetBucket: 200, userScrolling: true), false, "user scrolling during viewport shrink is not passive")
        expectEqual(ChatSearchLogic.isPassiveViewportShrink(prevViewportBucket: 0, nextViewportBucket: 155, prevOffsetBucket: 0, nextOffsetBucket: 0, userScrolling: false), false, "initial viewport layout is not a shrink"); expectEqual(ChatSearchLogic.isPassiveViewportShrink(prevViewportBucket: 86, nextViewportBucket: 86, prevBottomInsetBucket: 37, nextBottomInsetBucket: 112, prevOffsetBucket: 200, nextOffsetBucket: 200, userScrolling: false), true, "bottom inset growth during keyboard animation is a passive shrink"); expectEqual(ChatSearchLogic.bottomScrollTargetY(contentSizeHeight: 1588, containerHeight: 331), 1257, "normalized bottom target Y equals content minus container height"); expectEqual(ChatSearchLogic.bottomScrollTargetY(contentSizeHeight: 200, containerHeight: 642), 0, "short content clamps bottom target Y to zero"); expectEqual(ChatSearchLogic.isUserUpwardScroll( prevHeightBucket: 400, nextHeightBucket: 400, prevViewportBucket: 150, nextViewportBucket: 150, prevOffsetBucket: 250, nextOffsetBucket: 245, resized: false ), true, "upward offset change at constant height detects user upward scroll")
        expectEqual(ChatSearchLogic.isUserUpwardScroll( prevHeightBucket: 400, nextHeightBucket: 412, prevViewportBucket: 150, nextViewportBucket: 150, prevOffsetBucket: 250, nextOffsetBucket: 245, resized: false ), true, "upward offset change during concurrent streaming growth still detects user upward scroll"); expectEqual(ChatSearchLogic.isUserUpwardScroll( prevHeightBucket: 412, nextHeightBucket: 400, prevViewportBucket: 150, nextViewportBucket: 150, prevOffsetBucket: 250, nextOffsetBucket: 238, resized: false ), false, "content height shrink clamping offset downward is not treated as user upward scroll"); expectEqual(ChatSearchLogic.isUserUpwardScroll( prevHeightBucket: 400, nextHeightBucket: 400, prevViewportBucket: 100, nextViewportBucket: 150, prevOffsetBucket: 250, nextOffsetBucket: 200, resized: false ), false, "keyboard closing viewport expansion clamping offset is not treated as user upward scroll")
        expectEqual(ChatSearchLogic.isUserUpwardScroll( prevHeightBucket: 400, nextHeightBucket: 400, prevViewportBucket: 150, nextViewportBucket: 150, prevBottomInsetBucket: 100, nextBottomInsetBucket: 30, prevOffsetBucket: 250, nextOffsetBucket: 180, resized: false ), false, "bottom inset shrink clamping offset is not treated as user upward scroll"); expectEqual(ChatSearchLogic.isUserUpwardScroll( prevHeightBucket: 400, nextHeightBucket: 400, prevViewportBucket: 150, nextViewportBucket: 150, prevOffsetBucket: 250, nextOffsetBucket: 245, resized: true ), false, "width resize is never treated as user upward scroll"); expectEqual(ChatSearchLogic.shouldAutoFollow(isPinned: true, isJumpingToLatest: false, isUserScrolling: true, force: false), false, "active user scrolling suppresses non-forced auto-follow even when still pinned")
        expectEqual(ChatSearchLogic.shouldAutoFollow(isPinned: true, isJumpingToLatest: false, isUserScrolling: true, force: true), true, "forced auto-follow (send or jump) overrides active scrolling"); expectEqual(ChatSearchLogic.shouldAutoFollow(isPinned: true, isJumpingToLatest: false, isUserScrolling: false, force: false), true, "pinned idle scroll view auto-follows"); expectEqual(ChatSearchLogic.shouldEmitBottomScroll(distanceToBottom: 1.5), false, "already at bottom skips redundant scrollTo"); expectEqual(ChatSearchLogic.shouldEmitBottomScroll(distanceToBottom: 12.0), true, "distance beyond tolerance emits scrollTo"); expectEqual(ChatSearchLogic.shouldEmitBottomScroll(distanceToBottom: 0, force: true), true, "forced scroll always emits"); expectEqual(ChatTimelineWindow.sliceStartIndex(totalCount: 168, visibleLimit: ChatTimelineWindow.initialLimit), 148, "initial window slice keeps latest 20 rows for fast entry")
        expectEqual(ChatTimelineWindow.sliceStartIndex(totalCount: 168, visibleLimit: 40), 128, "window slice keeps latest 40 rows for long conversations"); expectEqual(ChatTimelineWindow.sliceStartIndex(totalCount: 25, visibleLimit: 40), 0, "short conversations start at index zero"); expectEqual(ChatTimelineWindow.expandedLimit(currentLimit: 40, totalCount: 168), 70, "expanding window grows by one page"); expectEqual(ChatTimelineWindow.expandedLimit(currentLimit: 150, totalCount: 168), 168, "expanding window clamps to total count"); expectEqual(ChatTimelineWindow.limitCovering(index: 12, totalCount: 168, currentLimit: 40), 166, "search jump expands window to cover earlier target index with buffer"); expectEqual(ChatTimelineWindow.limitCovering(index: 155, totalCount: 168, currentLimit: 40), 40, "search jump inside current window keeps current limit"); expectEqual(ChatTimelineWindow.preservedPrependTargetY(prevContentHeight: 12000, newContentHeight: 15400, prevNormalizedY: 180), 3580, "prepend preserves exact vertical reading offset")
        expectEqual(ChatTimelineWindow.preservedPrependTargetY(prevContentHeight: 12000, newContentHeight: 11800, prevNormalizedY: 180), 180, "non-growing prepend does not move offset backward"); expectEqual(ChatSearchLogic.shouldFollowHistorySync(hasUserScrolledAway: false, hasTopScrollRequest: false, isSearchingJump: false), true, "history sync snaps to bottom when user has not scrolled away"); expectEqual(ChatSearchLogic.shouldFollowHistorySync(hasUserScrolledAway: true, hasTopScrollRequest: false, isSearchingJump: false), false, "history sync respects user who scrolled up to read earlier messages"); expectEqual(ChatSearchLogic.shouldFollowHistorySync(hasUserScrolledAway: false, hasTopScrollRequest: true, isSearchingJump: false), false, "history sync does not override explicit top scroll request"); expectEqual(ChatSearchLogic.shouldFollowHistorySync(hasUserScrolledAway: false, hasTopScrollRequest: false, isSearchingJump: true), false, "history sync does not override active search jump"); expectEqual(ChatSearchLogic.shouldIgnoreNonUserGeometryUnpin(userScrolling: false, withinSuppressionWindow: true, heightChanged: true), true, "layout height replacement during suppression window does not unpin")
        expectEqual(ChatSearchLogic.shouldIgnoreNonUserGeometryUnpin(userScrolling: false, withinSuppressionWindow: true, heightChanged: false), false, "wheel scroll at constant height still unpins during suppression window"); expectEqual(ChatSearchLogic.shouldIgnoreNonUserGeometryUnpin(userScrolling: true, withinSuppressionWindow: true, heightChanged: true), false, "active user scrolling always unpins"); expectEqual(ChatSearchLogic.shouldIgnoreNonUserGeometryUnpin(userScrolling: false, withinSuppressionWindow: false, heightChanged: true), false, "expired suppression window allows normal geometry checks"); expectEqual(ChatSearchLogic.firstSyncedNewMessageId(baseline: [], messages: later), nil, "empty baseline falls back to bottom"); expectEqual(ChatSearchLogic.firstSyncedNewMessageId(baseline: ["m1", "m2"], messages: [Msg(id: "m1", role: "user"), Msg(id: "m2", role: "assistant")]), nil, "unchanged history has no first new message"); expectEqual(ChatSearchLogic.firstSyncedNewMessageId(baseline: ["m1", "m2"], messages: [Msg(id: "m1", role: "user"), Msg(id: "m2", role: "assistant"), Msg(id: "r1", role: "context_rotation"), Msg(id: "m3", role: "assistant"), Msg(id: "m4", role: "assistant")]), "m3", "returns first visible message appended after cached tail"); expectEqual(ChatSearchLogic.firstSyncedNewMessageId(baseline: ["m10", "m11"], messages: [Msg(id: "m8", role: "user"), Msg(id: "m9", role: "assistant"), Msg(id: "m10", role: "user"), Msg(id: "m11", role: "assistant")]), nil, "prepended older history does not jump upward"); expectEqual(ChatSearchLogic.firstSyncedNewMessageId(baseline: ["old1"], messages: [Msg(id: "m500", role: "assistant")]), nil, "disjoint history window falls back to bottom")
        expectEqual(ChatBubbleFold.shouldCollapseText(""), false, "empty text does not collapse")
        expectEqual(ChatBubbleFold.shouldCollapseText("short reply"), false, "short text does not collapse")
        expectEqual(ChatBubbleFold.shouldCollapseText(String(repeating: "a", count: 450)), false, "450 chars does not collapse")
        expectEqual(ChatBubbleFold.shouldCollapseText(String(repeating: "a", count: 451)), true, "451 chars collapses")
        expectEqual(ChatBubbleFold.shouldCollapseText(String(repeating: "x\n", count: 11) + "x"), false, "11 newlines does not collapse")
        expectEqual(ChatBubbleFold.shouldCollapseText(String(repeating: "x\n", count: 12) + "x"), true, "12 newlines collapses")
        expectEqual(ChatBubbleFold.shouldCollapse(role: "assistant", text: String(repeating: "a", count: 451), isLive: false), true, "settled long assistant collapses")
        let richMarkdown = "## Report\n\n- item 1\n- item 2\n- item 3\n\n```swift\nlet x = 1\nlet y = 2\n```\n\n| A | B |\n| --- | --- |\n| 1 | 2 |\n| 3 | 4 |\n"
        expectEqual(ChatBubbleFold.shouldCollapse(role: "assistant", text: richMarkdown, isLive: false), true, "long assistant markdown with list + code + table collapses")
        expectEqual(ChatBubbleFold.shouldCollapse(role: "assistant", text: String(repeating: "a", count: 451), isLive: true), true, "live streaming long assistant collapses immediately")
        expectEqual(ChatBubbleFold.shouldCollapse(role: "assistant", text: String(repeating: "x\n", count: 12) + "x", isLive: true), true, "live streaming 12-newline assistant collapses immediately")
        expectEqual(ChatBubbleFold.shouldCollapse(role: "assistant", text: "short live reply", isLive: true), false, "short live streaming assistant does not collapse")
        expectEqual(ChatBubbleFold.shouldCollapse(role: "user", text: String(repeating: "a", count: 451), isLive: false), true, "long user message collapses")
        expectEqual(ChatBubbleFold.shouldCollapse(role: "user", text: String(repeating: "x\n", count: 12) + "x", isLive: false), true, "12-newline user message collapses")
        expectEqual(ChatBubbleFold.shouldCollapse(role: "user", text: "short user message", isLive: false), false, "short user message does not collapse")
        expectEqual(ChatBubbleFold.shouldCollapse(role: "user", text: String(repeating: "a", count: 451), isLive: true), true, "live long user message collapses")
        expectEqual(ChatBubbleFold.shouldCollapse(role: "card", text: String(repeating: "a", count: 451), isLive: false), false, "card message never collapses")
        expectEqual(ChatBubbleFold.shouldCollapse(role: "card", text: String(repeating: "a", count: 451), isLive: true), false, "live card message never collapses")
        expectEqual(ChatBubbleFold.shouldCollapse(role: "system", text: String(repeating: "a", count: 451), isLive: false), false, "system message never collapses")
        expectEqual(ChatBubbleFold.shouldToggleOnPlainClick(clickCount: 1, hasModifier: false, hadSelectionBefore: false, hasSelectionAfter: false, clickedLink: false, dragDistance: 0), true, "clean single click toggles bubble")
        expectEqual(ChatBubbleFold.shouldToggleOnPlainClick(clickCount: 1, hasModifier: false, hadSelectionBefore: false, hasSelectionAfter: false, clickedLink: false, dragDistance: 3.5), true, "tiny pointer jitter within 4pt still toggles")
        expectEqual(ChatBubbleFold.shouldToggleOnPlainClick(clickCount: 1, hasModifier: false, hadSelectionBefore: false, hasSelectionAfter: false, clickedLink: false, dragDistance: 5.0), false, "drag beyond 4pt does not toggle")
        expectEqual(ChatBubbleFold.shouldToggleOnPlainClick(clickCount: 2, hasModifier: false, hadSelectionBefore: false, hasSelectionAfter: false, clickedLink: false, dragDistance: 0), false, "double click does not toggle")
        expectEqual(ChatBubbleFold.shouldToggleOnPlainClick(clickCount: 1, hasModifier: true, hadSelectionBefore: false, hasSelectionAfter: false, clickedLink: false, dragDistance: 0), false, "modifier click does not toggle")
        expectEqual(ChatBubbleFold.shouldToggleOnPlainClick(clickCount: 1, hasModifier: false, hadSelectionBefore: true, hasSelectionAfter: false, clickedLink: false, dragDistance: 0), false, "click clearing prior selection does not toggle")
        expectEqual(ChatBubbleFold.shouldToggleOnPlainClick(clickCount: 1, hasModifier: false, hadSelectionBefore: false, hasSelectionAfter: true, clickedLink: false, dragDistance: 0), false, "click resulting in active selection does not toggle")
        expectEqual(ChatBubbleFold.shouldToggleOnPlainClick(clickCount: 1, hasModifier: false, hadSelectionBefore: false, hasSelectionAfter: false, clickedLink: true, dragDistance: 0), false, "link click does not toggle")
        expectEqual(ChatSearchLogic.bottomOverscroll(contentSizeHeight: 2000, usableViewportHeight: 612, normalizedY: 1388), 0, "at bottom with zero overscroll")
        expectEqual(ChatSearchLogic.bottomOverscroll(contentSizeHeight: 2000, usableViewportHeight: 612, normalizedY: 1682), 294, "keyboard dismiss leaving contentOffset past bottom detects exact 294pt overscroll")
        expectEqual(ChatSearchLogic.bottomOverscroll(contentSizeHeight: 2000, usableViewportHeight: 612, normalizedY: 500), 0, "scrolled up in history reports zero bottom overscroll")
        expectEqual(ChatSearchLogic.bottomOverscroll(contentSizeHeight: 400, usableViewportHeight: 612, normalizedY: 0), 0, "short chat at natural top reports zero overscroll")
        expectEqual(ChatSearchLogic.bottomOverscroll(contentSizeHeight: 400, usableViewportHeight: 612, normalizedY: 82), 82, "short chat stuck scrolled down after keyboard dismiss reports exact overscroll")
        expectEqual(ChatSearchLogic.isPassiveViewportExpand(prevViewportBucket: 150, nextViewportBucket: 150, prevBottomInsetBucket: 110, nextBottomInsetBucket: 36, userScrolling: false), true, "bottom inset shrink during keyboard dismiss is passive expand")
        expectEqual(ChatSearchLogic.isPassiveViewportExpand(prevViewportBucket: 100, nextViewportBucket: 150, prevBottomInsetBucket: 36, nextBottomInsetBucket: 36, userScrolling: false), true, "viewport height growth is passive expand")
        expectEqual(ChatSearchLogic.isPassiveViewportExpand(prevViewportBucket: 100, nextViewportBucket: 150, prevBottomInsetBucket: 110, nextBottomInsetBucket: 36, userScrolling: true), false, "active user scrolling is not passive expand")
        expectEqual(ChatSearchLogic.shouldEmitBottomScroll(distanceToBottom: 0, bottomOverscroll: 294, force: false), true, "positive bottom overscroll forces bottom clamp even when distanceToBottom is zero")
        expectEqual(ChatSearchLogic.shouldEmitBottomScroll(distanceToBottom: 0, bottomOverscroll: 1.0, force: false), false, "sub-tolerance bottom overscroll does not trigger redundant scroll")
        expectEqual(ChatSearchLogic.shouldIgnoreNonUserGeometryUnpin(userScrolling: false, withinSuppressionWindow: false, heightChanged: false, keyboardSettling: true), true, "keyboard settling suppresses non-user upward unpin during bottom overscroll clamp")
        expectEqual(ChatSearchLogic.shouldIgnoreNonUserGeometryUnpin(userScrolling: true, withinSuppressionWindow: false, heightChanged: false, keyboardSettling: true), false, "active user scrolling still unpins even during keyboard settling window")

        // ChatKeyboardScrollSettleState: single-shot hide settle without per-frame self-retriggering animation loop
        var ks = ChatKeyboardScrollSettleState()
        expectEqual(ks.onKeyboardWillHide(now: 10.0, duration: 0.25, keyboardDelta: 336, currentOverscroll: 0, targetY: 1682, isUserScrolling: false), .none, "willChangeFrame before geometry updates arms hide transition without premature scroll")
        expectEqual(ks.onKeyboardWillHide(now: 10.001, duration: 0.25, keyboardDelta: 336, currentOverscroll: 0, targetY: 1682, isUserScrolling: false), .none, "back-to-back willHide coalesces cleanly")
        expectEqual(ks.onGeometryChange(now: 10.016, viewportExpanded: true, viewportShrank: false, overscroll: 294, overscrollBucket: 74, targetY: 1388, distanceToBottom: 0, isPinnedToBottom: true, isUserScrolling: false, isJumpingToLatest: false), .clampBottom(animated: true, duration: 0.25), "full viewport expansion emits exactly one keyboard-matched clamp animation")
        // Subsequent frames of the clamp animation shrink overscroll from 294 -> 0 while targetY stays 1388: MUST NOT retrigger!
        for (i, ov) in [260.0, 210.0, 150.0, 88.0, 32.0, 8.0].enumerated() {
            let act = ks.onGeometryChange(now: 10.032 + Double(i) * 0.016, viewportExpanded: false, viewportShrank: false, overscroll: ov, overscrollBucket: Int((ov / 4.0).rounded()), targetY: 1388, distanceToBottom: 0, isPinnedToBottom: true, isUserScrolling: false, isJumpingToLatest: false)
            expectEqual(act, .none, "shrinking overscroll frame \(i) (\(ov)pt) does not retrigger clamp animation")
        }
        expectEqual(ks.isSettling(at: 10.20), true, "keyboard hide state reports settling while animation is in flight")
        expectEqual(ks.onKeyboardDidHide(now: 10.28, currentOverscroll: 0, isUserScrolling: false), .none, "didHide with zero residual overscroll is a no-op")
        expectEqual(ks.onKeyboardDidHide(now: 10.28, currentOverscroll: 18, isUserScrolling: false), .clampBottom(animated: false, duration: 0), "didHide with residual overscroll applies non-animated safety clamp")

        // Per-frame incremental safe-area expansion uses frame-locked non-animated tracking (zero fighting animations)
        var ksInc = ChatKeyboardScrollSettleState()
        _ = ksInc.onKeyboardWillHide(now: 20.0, duration: 0.25, keyboardDelta: 336, currentOverscroll: 0, targetY: 1682, isUserScrolling: false)
        expectEqual(ksInc.onGeometryChange(now: 20.016, viewportExpanded: true, viewportShrank: false, overscroll: 18, overscrollBucket: 5, targetY: 1664, distanceToBottom: 0, isPinnedToBottom: true, isUserScrolling: false, isJumpingToLatest: false), .clampBottom(animated: false, duration: 0), "small per-frame viewport expansion tracks frame-locked without fighting SwiftUI animation")
        expectEqual(ksInc.onGeometryChange(now: 20.032, viewportExpanded: true, viewportShrank: false, overscroll: 22, overscrollBucket: 6, targetY: 1642, distanceToBottom: 0, isPinnedToBottom: true, isUserScrolling: false, isJumpingToLatest: false), .clampBottom(animated: false, duration: 0), "next per-frame targetY drop continues frame-locked tracking")
        expectEqual(ksInc.onGeometryChange(now: 20.048, viewportExpanded: false, viewportShrank: false, overscroll: 12, overscrollBucket: 3, targetY: 1642, distanceToBottom: 0, isPinnedToBottom: true, isUserScrolling: false, isJumpingToLatest: false), .none, "unchanged targetY during per-frame tracking does not retrigger")

        // Interactive scroll drag suppresses mid-drag clamp and settles once on drag end
        var ksDrag = ChatKeyboardScrollSettleState()
        expectEqual(ksDrag.onGeometryChange(now: 30.0, viewportExpanded: true, viewportShrank: false, overscroll: 140, overscrollBucket: 35, targetY: 1388, distanceToBottom: 0, isPinnedToBottom: true, isUserScrolling: true, isJumpingToLatest: false), .none, "interactive scroll drag does not fight user finger")
        expectEqual(ksDrag.onUserScrollEnded(now: 30.2, currentOverscroll: 120, targetY: 1388), .clampBottom(animated: true, duration: 0.22), "interactive scroll drag end clamps remaining overscroll once")

        // Keyboard show coalesces cleanly and respects unpinned state
        var ksShow = ChatKeyboardScrollSettleState()
        expectEqual(ksShow.onKeyboardWillShow(now: 40.0, duration: 0.25, keyboardDelta: 336, distanceToBottom: 0, targetY: 1388, isPinnedToBottom: true, isUserScrolling: false, isJumpingToLatest: false), .none, "willShow before geometry shrink arms transition")
        expectEqual(ksShow.onGeometryChange(now: 40.016, viewportExpanded: false, viewportShrank: true, overscroll: 0, overscrollBucket: 0, targetY: 1682, distanceToBottom: 294, isPinnedToBottom: true, isUserScrolling: false, isJumpingToLatest: false), .followBottom(animated: true, duration: 0.25), "viewport shrink emits single keyboard-matched follow animation")
        expectEqual(ksShow.onGeometryChange(now: 40.032, viewportExpanded: false, viewportShrank: true, overscroll: 0, overscrollBucket: 0, targetY: 1682, distanceToBottom: 210, isPinnedToBottom: true, isUserScrolling: false, isJumpingToLatest: false), .none, "shrinking distanceToBottom at same targetY does not retrigger show follow")

        // Telegram P0: allowUnloadedJump search stepping, cursor pagination, unread divider, presence lifecycle, global search merge
        struct ReadableMsg: ChatReadableMessage, Equatable {
            var id: String
            var role: String
            var createdAt: String?
            var isSyntheticLocal: Bool = false
        }
        let remoteHits = [
            ChatHistoryHit(messageId: "m900", sessionId: "s", botId: "alpha", turn: 9, role: "assistant", from: nil, to: nil, excerpt: "old", createdAt: "2026-12-20T08:00:00Z", tools: nil),
            ChatHistoryHit(messageId: "block:b1", sessionId: "s", botId: "alpha", turn: 0, role: "compaction_block", from: nil, to: nil, excerpt: "summary", createdAt: "2026-12-20T07:00:00Z", tools: nil),
            ChatHistoryHit(messageId: "m100", sessionId: "s", botId: "alpha", turn: 1, role: "user", from: nil, to: nil, excerpt: "ancient", createdAt: "2026-12-19T08:00:00Z", tools: nil),
        ]
        expectEqual(ChatSearchLogic.isHitJumpable(remoteHits[0], loaded: [], allowUnloadedJump: false), false, "legacy server disables unloaded hit")
        expectEqual(ChatSearchLogic.isHitJumpable(remoteHits[0], loaded: [], allowUnloadedJump: true), true, "pagination server allows jumping to unloaded hit")
        expectEqual(ChatSearchLogic.isHitJumpable(remoteHits[1], loaded: [], allowUnloadedJump: true), false, "compaction block pseudo-hit stays non-jumpable")
        expectEqual(ChatSearchLogic.step(remoteHits, loaded: [], current: -1, direction: .older, allowUnloadedJump: true), 0, "remote search step picks newest jumpable hit")
        expectEqual(ChatSearchLogic.step(remoteHits, loaded: [], current: 0, direction: .older, allowUnloadedJump: true), 2, "remote search step skips compaction block hit")
        expectEqual(ChatSearchLogic.position(remoteHits, loaded: [], current: 2, allowUnloadedJump: true).index, 2, "remote search position counts jumpable hits")
        expectEqual(ChatSearchLogic.position(remoteHits, loaded: [], current: 2, allowUnloadedJump: true).total, 2, "remote search total excludes compaction block")

        let existingPage = [
            ReadableMsg(id: "m3", role: "user", createdAt: "2026-12-20T08:00:03Z"),
            ReadableMsg(id: "m4", role: "assistant", createdAt: "2026-12-20T08:00:04Z"),
        ]
        let olderPage = [
            ReadableMsg(id: "m1", role: "user", createdAt: "2026-12-20T08:00:01Z"),
            ReadableMsg(id: "m2", role: "assistant", createdAt: "2026-12-20T08:00:02Z"),
            ReadableMsg(id: "m3", role: "user", createdAt: "2026-12-20T08:00:03Z"),
        ]
        let mergedOlder = ChatPaginationLogic.mergeOlderMessages(older: olderPage, existing: existingPage)
        expectEqual(mergedOlder.addedCount, 2, "mergeOlderMessages deduplicates overlap")
        expectEqual(mergedOlder.merged.map(\.id), ["m1", "m2", "m3", "m4"], "mergeOlderMessages prepends in chronological order")
        let newerPage = [
            ReadableMsg(id: "m4", role: "assistant", createdAt: "2026-12-20T08:00:04Z"),
            ReadableMsg(id: "m5", role: "assistant", createdAt: "2026-12-20T08:00:05Z"),
        ]
        let mergedNewer = ChatPaginationLogic.mergeNewerMessages(existing: mergedOlder.merged, newer: newerPage)
        expectEqual(mergedNewer.addedCount, 1, "mergeNewerMessages deduplicates overlap")
        expectEqual(mergedNewer.merged.map(\.id), ["m1", "m2", "m3", "m4", "m5"], "mergeNewerMessages appends chronologically")

        let withSynthetic = [
            ReadableMsg(id: "local_0", role: "user", createdAt: "2026-12-20T08:00:00Z", isSyntheticLocal: true),
            ReadableMsg(id: "m1", role: "user", createdAt: "2026-12-20T08:00:01Z"),
            ReadableMsg(id: "m2", role: "assistant", createdAt: "2026-12-20T08:00:02Z"),
            ReadableMsg(id: "local_9", role: "user", createdAt: "2026-12-20T08:00:09Z", isSyntheticLocal: true),
        ]
        expectEqual(ChatPaginationLogic.firstDurableServerMessageId(in: withSynthetic), "m1", "first durable skips synthetic local")
        expectEqual(ChatPaginationLogic.lastDurableServerMessage(in: withSynthetic)?.id, "m2", "last durable skips synthetic local")

        var pageWin = ChatMessageWindowState(hasMoreBefore: true, hasMoreAfter: false)
        expectEqual(ChatPaginationLogic.shouldTriggerServerLoadOlder(supportsPagination: true, hasHiddenEarlierLocally: true, window: pageWin), false, "local slice expands before server fetch")
        expectEqual(ChatPaginationLogic.shouldTriggerServerLoadOlder(supportsPagination: true, hasHiddenEarlierLocally: false, window: pageWin), true, "server load older triggers once local slice reaches start")
        expectEqual(ChatPaginationLogic.shouldTriggerServerLoadOlder(supportsPagination: false, hasHiddenEarlierLocally: false, window: pageWin), false, "legacy server without pagination cap never triggers server load older")
        pageWin.hasMoreAfter = true
        expectEqual(ChatPaginationLogic.shouldTriggerServerLoadNewer(supportsPagination: true, window: pageWin), true, "detached window triggers load newer at bottom")

        // Unread divider resolution & mark-read guards
        let conv = [
            ReadableMsg(id: "m1", role: "user", createdAt: "2026-12-20T08:00:01Z"),
            ReadableMsg(id: "m2", role: "assistant", createdAt: "2026-12-20T08:00:02Z"),
            ReadableMsg(id: "m3", role: "user", createdAt: "2026-12-20T08:00:03Z"),
            ReadableMsg(id: "m4", role: "assistant", createdAt: "2026-12-20T08:00:04Z"),
            ReadableMsg(id: "m5", role: "assistant", createdAt: "2026-12-20T08:00:05Z"),
        ]
        let rsDirect = BotReadStateSnapshot(unreadCount: 2, lastReadAt: "2026-12-20T08:00:02Z", lastReadMsgId: "m2", firstUnreadMsgId: "m4", manualUnread: false)
        expectEqual(ChatUnreadLogic.resolveEntryUnreadDividerId(readState: rsDirect, messages: conv), "m4", "direct firstUnreadMsgId places divider at m4")
        let rsFallbackId = BotReadStateSnapshot(unreadCount: 2, lastReadAt: nil, lastReadMsgId: "m2", firstUnreadMsgId: nil, manualUnread: false)
        expectEqual(ChatUnreadLogic.resolveEntryUnreadDividerId(readState: rsFallbackId, messages: conv), "m4", "fallback via lastReadMsgId skips user msg m3 to assistant m4")
        let rsFallbackTs = BotReadStateSnapshot(unreadCount: 1, lastReadAt: "2026-12-20T08:00:04Z", lastReadMsgId: nil, firstUnreadMsgId: nil, manualUnread: false)
        expectEqual(ChatUnreadLogic.resolveEntryUnreadDividerId(readState: rsFallbackTs, messages: conv), "m5", "fallback via lastReadAt picks strictly newer countable msg")
        let rsManualOnly = BotReadStateSnapshot(unreadCount: 0, lastReadAt: "2026-12-20T08:00:05Z", lastReadMsgId: "m5", firstUnreadMsgId: nil, manualUnread: true)
        expectEqual(rsManualOnly.effectiveUnreadBadgeCount, 1, "manualUnread with 0 unread messages yields badge count 1")
        expectEqual(ChatUnreadLogic.resolveEntryUnreadDividerId(readState: rsManualOnly, messages: conv), nil, "manualUnread with 0 unread messages shows no divider")
        expectEqual(ChatUnreadLogic.shouldSendMarkRead(supportsReadSync: true, isConnected: true, isDetachedHistoryWindow: true, readState: rsDirect, latestServerMsgId: "m5", lastReportedMsgId: nil), false, "detached history window never marks latest read")
        expectEqual(ChatUnreadLogic.shouldSendMarkRead(supportsReadSync: true, isConnected: true, isDetachedHistoryWindow: false, readState: rsDirect, latestServerMsgId: "m5", lastReportedMsgId: nil), true, "at live tail with unread triggers markRead")
        expectEqual(ChatUnreadLogic.shouldSendMarkRead(supportsReadSync: true, isConnected: true, isDetachedHistoryWindow: false, readState: rsManualOnly, latestServerMsgId: "m5", lastReportedMsgId: "m5"), true, "manualUnread triggers markRead to clear flag")
        let rsClean = BotReadStateSnapshot(unreadCount: 0, lastReadAt: "2026-12-20T08:00:05Z", lastReadMsgId: "m5", firstUnreadMsgId: nil, manualUnread: false)
        expectEqual(ChatUnreadLogic.shouldSendMarkRead(supportsReadSync: true, isConnected: true, isDetachedHistoryWindow: false, readState: rsClean, latestServerMsgId: "m5", lastReportedMsgId: "m5"), false, "already read at latest suppresses duplicate PUT")

        // Presence lifecycle policy
        let focusedAlpha = PresenceLifecyclePolicy.desiredState(isConnected: true, supportsReadSync: true, isAppActive: true, isMainWindowOpen: true, activeChatId: "alpha")
        expectEqual(focusedAlpha, PresenceStateSnapshot(focused: true, activeBotId: "alpha"), "active foreground chat reports focused presence")
        let bgState = PresenceLifecyclePolicy.desiredState(isConnected: true, supportsReadSync: true, isAppActive: false, isMainWindowOpen: true, activeChatId: "alpha")
        expectEqual(bgState, PresenceStateSnapshot.idle, "background app reports idle presence")
        let legacyPresence = PresenceLifecyclePolicy.desiredState(isConnected: true, supportsReadSync: false, isAppActive: true, isMainWindowOpen: true, activeChatId: "alpha")
        expectEqual(legacyPresence, PresenceStateSnapshot.idle, "legacy server without read_sync keeps presence idle")
        expectEqual(PresenceLifecyclePolicy.shouldSendUpdate(previousSent: nil, desired: .idle, lastSentAt: nil, now: 100), false, "initial idle skips redundant presence PUT")
        expectEqual(PresenceLifecyclePolicy.shouldSendUpdate(previousSent: nil, desired: focusedAlpha, lastSentAt: nil, now: 100), true, "initial focused sends immediately")
        expectEqual(PresenceLifecyclePolicy.shouldSendUpdate(previousSent: focusedAlpha, desired: focusedAlpha, lastSentAt: 100, now: 110), false, "same focused state within heartbeat interval is suppressed")
        expectEqual(PresenceLifecyclePolicy.shouldSendUpdate(previousSent: focusedAlpha, desired: focusedAlpha, lastSentAt: 100, now: 121), true, "same focused state after 20s triggers heartbeat")
        expectEqual(PresenceLifecyclePolicy.shouldSendUpdate(previousSent: focusedAlpha, desired: .idle, lastSentAt: 100, now: 101), true, "transition from focused to idle sends immediately")
        expectEqual(PresenceLifecyclePolicy.shouldRunHeartbeat(for: focusedAlpha, isConnected: true, supportsReadSync: true), true, "heartbeat runs while focused")
        expectEqual(PresenceLifecyclePolicy.shouldRunHeartbeat(for: .idle, isConnected: true, supportsReadSync: true), false, "heartbeat stops when idle")

        // Global search response parsing & cross-bot dedup merge
        let globalJSON = """
        {"query":"deploy","total":12,"returned":2,"hasMore":true,"nextBefore":"2026-12-20T08:00:10Z",
         "hits":[
           {"messageId":"m1","sessionId":"s1","botId":"alpha","turn":1,"role":"assistant","excerpt":"alpha deploy","createdAt":"2026-12-20T08:00:20Z"},
           {"messageId":"m1","sessionId":"s2","botId":"beta","turn":1,"role":"user","excerpt":"beta deploy","createdAt":"2026-12-20T08:00:10Z"}
         ]}
        """
        let globalResp = try? JSONDecoder().decode(ChatHistorySearchResp.self, from: Data(globalJSON.utf8))
        expectEqual(globalResp?.nextBefore, "2026-12-20T08:00:10Z", "decodes nextBefore pagination cursor")
        expectEqual(globalResp?.hasMore, true, "decodes global hasMore")
        expectEqual(globalResp?.hits?.count, 2, "decodes cross-bot global hits")
        expectEqual(globalResp?.hits?[0].id != globalResp?.hits?[1].id, true, "same messageId in different bots has distinct Identifiable id")
        let extraHits = [
            ChatHistoryHit(messageId: "m1", sessionId: "s2", botId: "beta", turn: 1, role: "user", from: nil, to: nil, excerpt: "beta deploy", createdAt: "2026-12-20T08:00:10Z", tools: nil),
            ChatHistoryHit(messageId: "m0", sessionId: "s1", botId: "alpha", turn: 0, role: "assistant", from: nil, to: nil, excerpt: "older deploy", createdAt: "2026-12-19T08:00:00Z", tools: nil),
        ]
        let mergedGlobal = GlobalSearchResultMerger.mergeHits(existing: globalResp?.hits ?? [], incoming: extraHits)
        expectEqual(mergedGlobal.count, 3, "GlobalSearchResultMerger deduplicates page boundary hit")
        expectEqual(mergedGlobal.last?.messageId, "m0", "GlobalSearchResultMerger appends newer page in order")

        // ChatUnreadLogic.normalizeComparableUTC & isMessageCoveredByReadCursor
        expectEqual(ChatUnreadLogic.normalizeComparableUTC(nil), "", "nil timestamp normalizes to empty")
        expectEqual(ChatUnreadLogic.normalizeComparableUTC("  \n"), "", "blank timestamp normalizes to empty")
        expectEqual(ChatUnreadLogic.normalizeComparableUTC("2026-12-31T08:00:00Z"), "2026-12-31T08:00:00.000000000Z", "plain Z pads nanoseconds")
        expectEqual(ChatUnreadLogic.normalizeComparableUTC("2026-12-31T08:00:00.123z"), "2026-12-31T08:00:00.123000000Z", "lowercase z and frac pad nanoseconds")
        expectEqual(ChatUnreadLogic.normalizeComparableUTC("2026-12-31T08:00:00.1234567899Z"), "2026-12-31T08:00:00.123456789Z", "sub-nanosecond digits truncate to 9")
        expectEqual(ChatUnreadLogic.normalizeComparableUTC("2026-12-31T16:00:00+08:00"), "2026-12-31T08:00:00.000000000Z", "positive timezone offset converts to UTC")
        expectEqual(ChatUnreadLogic.normalizeComparableUTC("2026-12-31T03:00:00.500-05:00"), "2026-12-31T08:00:00.500000000Z", "negative timezone offset with frac converts to UTC")
        expectEqual(ChatUnreadLogic.normalizeComparableUTC("not-a-timestamp"), "not-a-timestamp", "unparseable timestamp passes through unchanged")
        let cursor = BotReadStateSnapshot(unreadCount: 0, lastReadAt: "2026-12-31T16:00:00+08:00", lastReadMsgId: "m10")
        expectEqual(ChatUnreadLogic.isMessageCoveredByReadCursor(id: "m10", createdAt: "2026-12-31T09:00:00Z", readState: cursor), true, "exact lastReadMsgId is covered")
        expectEqual(ChatUnreadLogic.isMessageCoveredByReadCursor(id: "m99", createdAt: "2026-12-31T07:59:59.999Z", readState: cursor), true, "earlier UTC msg than offset cursor is covered")
        expectEqual(ChatUnreadLogic.isMessageCoveredByReadCursor(id: "m09", createdAt: "2026-12-31T08:00:00Z", readState: cursor), true, "equal timestamp with lower id is covered")
        expectEqual(ChatUnreadLogic.isMessageCoveredByReadCursor(id: "m11", createdAt: "2026-12-31T08:00:00Z", readState: cursor), false, "equal timestamp with higher id is not covered")
        expectEqual(ChatUnreadLogic.isMessageCoveredByReadCursor(id: "m01", createdAt: "2026-12-31T08:00:01Z", readState: cursor), false, "later timestamp is not covered")

        print("ChatSearchTests: \(passed) passed, \(failed) failed"); if failed > 0 { exit(1) }
    }
}
