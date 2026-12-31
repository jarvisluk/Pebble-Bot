import Foundation
struct ChatHistoryHit: Decodable, Hashable, Identifiable {
    var messageId: String; var sessionId: String?; var botId: String?; var turn: Int?; var role: String; var from: String?; var to: String?; var excerpt: String?; var createdAt: String?; var tools: [String]?; var blockId: String? = nil; var blockTopic: String? = nil
    var id: String {
        if let bid = botId, !bid.isEmpty { return "\(bid)::\(messageId)" }
        return messageId
    }
}
struct ChatHistorySearchResp: Decodable {
    var query: String?
    var total: Int?
    var returned: Int?
    var hasMore: Bool?
    var nextBefore: String? = nil
    var hits: [ChatHistoryHit]?
}
protocol ChatSearchMessage {
    var id: String { get }; var role: String { get }
}
protocol ChatReadableMessage: ChatSearchMessage {
    var createdAt: String? { get }
    var isSyntheticLocal: Bool { get }
}
enum ChatSearchLogic {
    static let limit = 50; static let maxChars = 160; static let debounceMilliseconds = 250; enum Direction { case older; case newer }; enum Sender: Equatable { case you; case bot; case peer(String) }; static func normalizedQuery(_ raw: String) -> String { raw.trimmingCharacters(in: .whitespacesAndNewlines) }; static func loadedIds<M: ChatSearchMessage>(_ messages: [M]) -> Set<String> { var ids = Set<String>(); ids.reserveCapacity(messages.count); for m in messages where !m.id.isEmpty && m.role != "context_rotation" { ids.insert(m.id) }; return ids }; static func isHitJumpable(_ hit: ChatHistoryHit, loaded: Set<String>, allowUnloadedJump: Bool = false) -> Bool { guard !hit.messageId.isEmpty else { return false }; if loaded.contains(hit.messageId) { return true }; return allowUnloadedJump && !hit.messageId.hasPrefix("block:") }; static func step(_ hits: [ChatHistoryHit], loaded: Set<String>, current: Int, direction: Direction, allowUnloadedJump: Bool = false) -> Int { let delta = direction == .older ? 1 : -1; var i = current < 0 ? (direction == .older ? -1 : hits.count) : current; while true { i += delta; if i < 0 || i >= hits.count { if current >= 0, current < hits.count, isHitJumpable(hits[current], loaded: loaded, allowUnloadedJump: allowUnloadedJump) { return current }; return -1 }; if isHitJumpable(hits[i], loaded: loaded, allowUnloadedJump: allowUnloadedJump) { return i } } }; static func position(_ hits: [ChatHistoryHit], loaded: Set<String>, current: Int, allowUnloadedJump: Bool = false) -> (index: Int, total: Int) { var total = 0; var index = 0; for (i, h) in hits.enumerated() where isHitJumpable(h, loaded: loaded, allowUnloadedJump: allowUnloadedJump) { total += 1; if i == current { index = total } }; return (index, total) }
    static func highlightSegments(_ text: String, query: String) -> [(text: String, hit: Bool)] {
        let q = normalizedQuery(query)
        guard !q.isEmpty, !text.isEmpty else { return [(text, false)] }
        var qLower: [UInt8] = []
        qLower.reserveCapacity(q.utf8.count)
        var qIsASCII = true
        for b in q.utf8 {
            if b >= 128 { qIsASCII = false; break }
            qLower.append((b >= 65 && b <= 90) ? (b &+ 32) : b)
        }
        if qIsASCII {
            let m = qLower.count
            let first = qLower[0]
            func findMatches(_ buf: UnsafeBufferPointer<UInt8>) -> [(Int, Int)] {
                let n = buf.count
                guard n >= m else { return [] }
                let limit = n - m
                var ranges: [(Int, Int)] = []
                var i = 0
                while i <= limit {
                    var b = buf[i]
                    if b >= 65 && b <= 90 { b &+= 32 }
                    if b == first {
                        var k = 1
                        while k < m {
                            var hb = buf[i + k]
                            if hb >= 65 && hb <= 90 { hb &+= 32 }
                            if hb != qLower[k] { break }
                            k += 1
                        }
                        if k == m {
                            ranges.append((i, i + m))
                            i += m
                            continue
                        }
                    }
                    i += 1
                }
                return ranges
            }
            let matchOffsets: [(Int, Int)]
            if let r = text.utf8.withContiguousStorageIfAvailable(findMatches) {
                matchOffsets = r
            } else {
                matchOffsets = Array(text.utf8).withUnsafeBufferPointer(findMatches)
            }
            guard !matchOffsets.isEmpty else { return [(text, false)] }
            let utf8 = text.utf8
            var out: [(text: String, hit: Bool)] = []
            out.reserveCapacity(matchOffsets.count * 2 + 1)
            var prevOff = 0
            var prevIdx = utf8.startIndex
            for (sOff, eOff) in matchOffsets {
                if sOff > prevOff {
                    let sIdx = utf8.index(prevIdx, offsetBy: sOff - prevOff)
                    out.append((String(text[prevIdx..<sIdx]), false))
                    prevIdx = sIdx
                }
                let eIdx = utf8.index(prevIdx, offsetBy: eOff - sOff)
                out.append((String(text[prevIdx..<eIdx]), true))
                prevIdx = eIdx
                prevOff = eOff
            }
            if prevIdx < utf8.endIndex {
                out.append((String(text[prevIdx...]), false))
            }
            return out
        }
        var out: [(text: String, hit: Bool)] = []
        var cursor = text.startIndex
        while cursor < text.endIndex, let r = text.range(of: q, options: [.caseInsensitive], range: cursor..<text.endIndex) {
            if r.lowerBound > cursor { out.append((String(text[cursor..<r.lowerBound]), false)) }
            out.append((String(text[r]), true))
            cursor = r.upperBound
        }
        if cursor < text.endIndex { out.append((String(text[cursor...]), false)) }
        return out.isEmpty ? [(text, false)] : out
    }
    static func sender(role: String, from: String?, to: String?) -> Sender { switch role { case "user": return .you; case "bot_in": let peer = stripBotPrefix(from ?? ""); return peer.isEmpty ? .bot : .peer(peer); case "bot_out": let peer = stripBotPrefix(to ?? ""); return peer.isEmpty ? .bot : .peer(peer); default: return .bot } }; static func stripBotPrefix(_ raw: String) -> String { raw.hasPrefix("bot:") ? String(raw.dropFirst(4)) : raw }; static func newMessageCount<M: ChatSearchMessage>(baseline: Set<String>?, messages: [M], liveIds: Set<String>? = nil) -> Int { guard let baseline else { return 0 }; var n = 0; for m in messages { if m.id.isEmpty || baseline.contains(m.id) { continue }; if let liveIds, !liveIds.contains(m.id) { continue }; if m.role == "context_rotation" || m.role == "internal" { continue }; n += 1 }; return n }; enum ScrollZone: Equatable { case nearBottom; case middle; case far }
    static let nearBottomThreshold: Double = 120; static func farThreshold(viewport: Double) -> Double { min(360, max(200, viewport * 0.45)) }; static func distanceToBottom(contentSizeHeight: Double, visibleRectMaxY: Double, bottomInset: Double) -> Double { max(0, contentSizeHeight - (visibleRectMaxY - bottomInset)) }; static func bottomOverscroll(contentSizeHeight: Double, usableViewportHeight: Double, normalizedY: Double) -> Double { guard usableViewportHeight > 0, normalizedY > 0 else { return 0 }; let maxValidY = max(0, contentSizeHeight - usableViewportHeight); return max(0, normalizedY - maxValidY) }; static func bottomScrollTargetY(contentSizeHeight: Double, containerHeight: Double) -> Double { max(0, contentSizeHeight - containerHeight) }; static func scrollZone(distance: Double, viewport: Double) -> ScrollZone { if distance < nearBottomThreshold { return .nearBottom }; if distance > farThreshold(viewport: viewport) { return .far }; return .middle }; static func isPureContentGrowth(prevHeightBucket: Int, nextHeightBucket: Int, prevOffsetBucket: Int, nextOffsetBucket: Int, userScrolling: Bool) -> Bool { let heightGrew = nextHeightBucket > prevHeightBucket; let offsetMovedUp = nextOffsetBucket < prevOffsetBucket; return heightGrew && !userScrolling && !offsetMovedUp }
    static func isPassiveViewportShrink(prevViewportBucket: Int, nextViewportBucket: Int, prevBottomInsetBucket: Int = 0, nextBottomInsetBucket: Int = 0, prevOffsetBucket: Int, nextOffsetBucket: Int, userScrolling: Bool) -> Bool {
        let viewportShrank = (prevViewportBucket > 0 && nextViewportBucket < prevViewportBucket) ||
            (prevBottomInsetBucket > 0 && nextBottomInsetBucket > prevBottomInsetBucket)
        let offsetMovedUp = nextOffsetBucket < prevOffsetBucket; return viewportShrank && !userScrolling && !offsetMovedUp
    }
    static func isPassiveViewportExpand(prevViewportBucket: Int, nextViewportBucket: Int, prevBottomInsetBucket: Int = 0, nextBottomInsetBucket: Int = 0, userScrolling: Bool) -> Bool {
        guard !userScrolling else { return false }
        let viewportGrew = prevViewportBucket > 0 && nextViewportBucket > prevViewportBucket
        let bottomInsetShrank = prevBottomInsetBucket > 0 && nextBottomInsetBucket < prevBottomInsetBucket
        return viewportGrew || bottomInsetShrank
    }
    static func isUserUpwardScroll(prevHeightBucket: Int, nextHeightBucket: Int, prevViewportBucket: Int, nextViewportBucket: Int, prevBottomInsetBucket: Int = 0, nextBottomInsetBucket: Int = 0, prevOffsetBucket: Int, nextOffsetBucket: Int, resized: Bool) -> Bool { guard !resized else { return false }; guard nextOffsetBucket < prevOffsetBucket else { return false }; guard nextHeightBucket >= prevHeightBucket else { return false }; guard nextViewportBucket == prevViewportBucket else { return false }; guard nextBottomInsetBucket == prevBottomInsetBucket else { return false }; return true }; static func shouldAutoFollow(isPinned: Bool, isJumpingToLatest: Bool, isUserScrolling: Bool, force: Bool) -> Bool { if force { return true }; return isPinned && !isJumpingToLatest && !isUserScrolling }
    static func shouldEmitBottomScroll(distanceToBottom: Double, bottomOverscroll: Double = 0, tolerance: Double = 2.0, force: Bool = false) -> Bool { force || distanceToBottom > tolerance || bottomOverscroll > tolerance }; static func shouldFollowHistorySync(hasUserScrolledAway: Bool, hasTopScrollRequest: Bool, isSearchingJump: Bool) -> Bool { !hasUserScrolledAway && !hasTopScrollRequest && !isSearchingJump }; static func firstSyncedNewMessageId<M: ChatSearchMessage>(baseline: Set<String>, messages: [M]) -> String? { guard !baseline.isEmpty, !messages.isEmpty else { return nil }; guard let lastKnownIdx = messages.lastIndex(where: { !$0.id.isEmpty && baseline.contains($0.id) }), lastKnownIdx + 1 < messages.count else { return nil }; for m in messages[(lastKnownIdx + 1)...] { if m.id.isEmpty || m.role == "context_rotation" || m.role == "internal" { continue }; return m.id }; return nil }; static func shouldIgnoreNonUserGeometryUnpin(userScrolling: Bool, withinSuppressionWindow: Bool, heightChanged: Bool, keyboardSettling: Bool = false) -> Bool { !userScrolling && (keyboardSettling || (withinSuppressionWindow && heightChanged)) }; static func nextAwayFromBottom(current: Bool, zone: ScrollZone) -> Bool { switch zone { case .far: return true; case .nearBottom: return false; case .middle: return current } }; static func isAwayFromBottom(distance: Double, viewport: Double) -> Bool { scrollZone(distance: distance, viewport: viewport) == .far }
}
enum ChatKeyboardScrollAction: Equatable {
    case none
    case clampBottom(animated: Bool, duration: Double)
    case followBottom(animated: Bool, duration: Double)
}
struct ChatKeyboardScrollSettleState: Equatable {
    var isHideTransitionActive = false
    var hideDeadline: Double = 0
    var hideDuration: Double = 0.25
    var expectedHideDelta: Double = 0
    var hasClampedForCurrentHide = false
    var isPerFrameHideTracking = false
    var lastClampedTargetY: Double? = nil
    var lastOverscrollBucket: Int = 0
    var isShowTransitionActive = false
    var showDeadline: Double = 0
    var showDuration: Double = 0.25
    var expectedShowDelta: Double = 0
    var hasFollowedForCurrentShow = false
    var isPerFrameShowTracking = false
    var lastShowTargetY: Double? = nil

    func isSettling(at now: Double) -> Bool {
        (isHideTransitionActive && now < hideDeadline) || (isShowTransitionActive && now < showDeadline)
    }

    private mutating func expireIfNeeded(at now: Double) {
        if isHideTransitionActive && now >= hideDeadline {
            isHideTransitionActive = false
            expectedHideDelta = 0
            hasClampedForCurrentHide = false
            isPerFrameHideTracking = false
            lastClampedTargetY = nil
        }
        if isShowTransitionActive && now >= showDeadline {
            isShowTransitionActive = false
            expectedShowDelta = 0
            hasFollowedForCurrentShow = false
            isPerFrameShowTracking = false
            lastShowTargetY = nil
        }
    }

    mutating func onKeyboardWillHide(
        now: Double,
        duration: Double,
        keyboardDelta: Double,
        currentOverscroll: Double,
        targetY: Double,
        isUserScrolling: Bool
    ) -> ChatKeyboardScrollAction {
        expireIfNeeded(at: now)
        let resolvedDuration = duration > 0.01 ? min(max(duration, 0.12), 0.5) : 0
        let resolvedDelta = max(0, keyboardDelta)
        // Ignore tiny intermediate downward frame adjustments (e.g. QuickType/accessory bar resize)
        // fired while a keyboard show transition is still settling, so we never wipe
        // `hasFollowedForCurrentShow` and trigger a duplicate conflicting scrollToBottom animation.
        if isShowTransitionActive && now < showDeadline && resolvedDelta > 0 && resolvedDelta < 40 && currentOverscroll <= 2.0 {
            return .none
        }
        let alreadyClampedActive = isHideTransitionActive && hasClampedForCurrentHide
        isHideTransitionActive = true
        if resolvedDuration > 0 { hideDuration = resolvedDuration }
        if resolvedDelta > expectedHideDelta { expectedHideDelta = resolvedDelta }
        hideDeadline = max(hideDeadline, now + max(0.28, (resolvedDuration > 0 ? resolvedDuration : 0.25) + 0.12))
        isShowTransitionActive = false
        hasFollowedForCurrentShow = false
        isPerFrameShowTracking = false
        lastShowTargetY = nil
        guard !alreadyClampedActive, !isUserScrolling, currentOverscroll > 2.0 else { return .none }
        hasClampedForCurrentHide = true
        lastClampedTargetY = targetY
        let isIncrementalStep = expectedHideDelta > 20 && currentOverscroll < min(60.0, expectedHideDelta * 0.5)
        isPerFrameHideTracking = isIncrementalStep
        if isIncrementalStep || resolvedDuration <= 0.01 {
            return .clampBottom(animated: false, duration: 0)
        }
        return .clampBottom(animated: true, duration: hideDuration)
    }

    mutating func onKeyboardWillShow(
        now: Double,
        duration: Double,
        keyboardDelta: Double,
        distanceToBottom: Double,
        targetY: Double,
        isPinnedToBottom: Bool,
        isUserScrolling: Bool,
        isJumpingToLatest: Bool
    ) -> ChatKeyboardScrollAction {
        expireIfNeeded(at: now)
        let resolvedDuration = duration > 0.01 ? min(max(duration, 0.12), 0.5) : 0
        let resolvedDelta = max(0, keyboardDelta)
        let alreadyFollowedActive = isShowTransitionActive && hasFollowedForCurrentShow
        isShowTransitionActive = true
        if resolvedDuration > 0 { showDuration = resolvedDuration }
        if resolvedDelta > expectedShowDelta { expectedShowDelta = resolvedDelta }
        showDeadline = max(showDeadline, now + max(0.28, (resolvedDuration > 0 ? resolvedDuration : 0.25) + 0.12))
        isHideTransitionActive = false
        hasClampedForCurrentHide = false
        isPerFrameHideTracking = false
        lastClampedTargetY = nil
        guard !alreadyFollowedActive, isPinnedToBottom, !isUserScrolling, !isJumpingToLatest, distanceToBottom > 4.0 else { return .none }
        hasFollowedForCurrentShow = true
        lastShowTargetY = targetY
        let isIncrementalStep = expectedShowDelta > 20 && distanceToBottom < min(60.0, expectedShowDelta * 0.5)
        isPerFrameShowTracking = isIncrementalStep
        if isIncrementalStep || resolvedDuration <= 0.01 {
            return .followBottom(animated: false, duration: 0)
        }
        return .followBottom(animated: true, duration: showDuration)
    }

    mutating func onGeometryChange(
        now: Double,
        viewportExpanded: Bool,
        viewportShrank: Bool,
        overscroll: Double,
        overscrollBucket: Int,
        targetY: Double,
        distanceToBottom: Double,
        isPinnedToBottom: Bool,
        isUserScrolling: Bool,
        isJumpingToLatest: Bool
    ) -> ChatKeyboardScrollAction {
        expireIfNeeded(at: now)
        let prevOverscrollBucket = lastOverscrollBucket
        lastOverscrollBucket = overscrollBucket
        guard !isUserScrolling else { return .none }

        if overscroll > 2.0 {
            if !hasClampedForCurrentHide {
                guard isHideTransitionActive || viewportExpanded || overscrollBucket > prevOverscrollBucket else { return .none }
                let duration = isHideTransitionActive ? hideDuration : 0.25
                isHideTransitionActive = true
                hideDeadline = max(hideDeadline, now + max(0.28, duration + 0.12))
                hasClampedForCurrentHide = true
                lastClampedTargetY = targetY
                let isIncrementalStep = expectedHideDelta > 20 && overscroll < min(60.0, expectedHideDelta * 0.5)
                isPerFrameHideTracking = isIncrementalStep
                if isIncrementalStep || duration <= 0.01 {
                    return .clampBottom(animated: false, duration: 0)
                }
                return .clampBottom(animated: true, duration: duration)
            }
            // Already clamped for this hide transition. Never retrigger on shrinking overscroll
            // while targetY is unchanged; only track if the viewport expanded further (per-frame).
            if let prevTarget = lastClampedTargetY, targetY < prevTarget - 2.0 {
                lastClampedTargetY = targetY
                isPerFrameHideTracking = true
                hideDeadline = max(hideDeadline, now + 0.18)
                return .clampBottom(animated: false, duration: 0)
            }
            return .none
        }

        if viewportShrank && isPinnedToBottom && !isJumpingToLatest && distanceToBottom > 4.0 {
            if !hasFollowedForCurrentShow {
                let duration = isShowTransitionActive ? showDuration : 0.25
                isShowTransitionActive = true
                showDeadline = max(showDeadline, now + max(0.28, duration + 0.12))
                hasFollowedForCurrentShow = true
                lastShowTargetY = targetY
                let isIncrementalStep = expectedShowDelta > 20 && distanceToBottom < min(60.0, expectedShowDelta * 0.5)
                isPerFrameShowTracking = isIncrementalStep
                if isIncrementalStep || duration <= 0.01 {
                    return .followBottom(animated: false, duration: 0)
                }
                return .followBottom(animated: true, duration: duration)
            }
            if let prevTarget = lastShowTargetY, targetY > prevTarget + 2.0 {
                lastShowTargetY = targetY
                isPerFrameShowTracking = true
                showDeadline = max(showDeadline, now + 0.18)
                return .followBottom(animated: false, duration: 0)
            }
        }
        return .none
    }

    mutating func onUserScrollEnded(now: Double, currentOverscroll: Double, targetY: Double) -> ChatKeyboardScrollAction {
        expireIfNeeded(at: now)
        guard currentOverscroll > 2.0 else { return .none }
        isHideTransitionActive = true
        hideDuration = 0.22
        hideDeadline = now + 0.30
        hasClampedForCurrentHide = true
        isPerFrameHideTracking = false
        lastClampedTargetY = targetY
        return .clampBottom(animated: true, duration: 0.22)
    }

    mutating func onKeyboardDidHide(now: Double, currentOverscroll: Double, isUserScrolling: Bool) -> ChatKeyboardScrollAction {
        isHideTransitionActive = false
        expectedHideDelta = 0
        hasClampedForCurrentHide = false
        isPerFrameHideTracking = false
        lastClampedTargetY = nil
        guard !isUserScrolling, currentOverscroll > 2.0 else { return .none }
        return .clampBottom(animated: false, duration: 0)
    }
}
enum ChatTimelineWindow {
    static let initialLimit = 20; static let pageSize = 30; static let nearTopThreshold: Double = 240; static func sliceStartIndex(totalCount: Int, visibleLimit: Int) -> Int { guard totalCount > 0, visibleLimit > 0 else { return 0 }; return max(0, totalCount - visibleLimit) }; static func expandedLimit(currentLimit: Int, totalCount: Int, step: Int = pageSize) -> Int { guard totalCount > 0 else { return initialLimit }; return min(totalCount, max(currentLimit, initialLimit) + max(1, step)) }; static func limitCovering(index: Int, totalCount: Int, currentLimit: Int, buffer: Int = 10) -> Int { guard totalCount > 0, index >= 0, index < totalCount else { return currentLimit }; let needed = totalCount - max(0, index - max(0, buffer)); return min(totalCount, max(currentLimit, needed)) }; static func preservedPrependTargetY(prevContentHeight: Double, newContentHeight: Double, prevNormalizedY: Double) -> Double { let delta = max(0, newContentHeight - prevContentHeight); return max(0, prevNormalizedY + delta) }
}
enum ChatBubbleFold {
    static let charThreshold = 450
    static let newlineThreshold = 12
    static let collapsedMaxHeight: Double = 240

    static func shouldCollapseText(_ text: String) -> Bool {
        guard !text.isEmpty else { return false }
        var chars = 0
        var newlines = 0
        for ch in text {
            chars += 1
            if chars > charThreshold { return true }
            if ch == "\n" {
                newlines += 1
                if newlines >= newlineThreshold { return true }
            }
        }
        return false
    }

    static func shouldCollapse(role: String, text: String, isLive: Bool = false) -> Bool {
        guard role == "assistant" || role == "user" else { return false }
        return shouldCollapseText(text)
    }

    static func shouldToggleOnPlainClick(
        clickCount: Int,
        hasModifier: Bool,
        hadSelectionBefore: Bool,
        hasSelectionAfter: Bool,
        clickedLink: Bool,
        dragDistance: Double,
        maxDragDistance: Double = 4.0
    ) -> Bool {
        guard clickCount == 1,
              !hasModifier,
              !hadSelectionBefore,
              !hasSelectionAfter,
              !clickedLink,
              dragDistance.isFinite,
              dragDistance <= maxDragDistance else {
            return false
        }
        return true
    }
}

struct ChatMessageWindowState: Equatable {
    var hasMoreBefore: Bool = false
    var hasMoreAfter: Bool = false
    var isLoadingBefore: Bool = false
    var isLoadingAfter: Bool = false
    var isJumpingAround: Bool = false
    var oldestId: String? = nil
    var newestId: String? = nil
    var detachedNewMessageCount: Int = 0

    var isDetachedHistoryWindow: Bool { hasMoreAfter }
}

enum ChatPaginationLogic {
    static let pageSize = 50
    static let aroundBefore = 30
    static let aroundAfter = 30

    static func mergeOlderMessages<M: ChatSearchMessage>(older: [M], existing: [M]) -> (merged: [M], addedCount: Int) {
        guard !older.isEmpty else { return (existing, 0) }
        var seen = Set<String>()
        seen.reserveCapacity(existing.count + older.count)
        for m in existing where !m.id.isEmpty { seen.insert(m.id) }
        var prefix: [M] = []
        prefix.reserveCapacity(older.count)
        for m in older {
            if !m.id.isEmpty {
                guard seen.insert(m.id).inserted else { continue }
            }
            prefix.append(m)
        }
        guard !prefix.isEmpty else { return (existing, 0) }
        return (prefix + existing, prefix.count)
    }

    static func mergeNewerMessages<M: ChatSearchMessage>(existing: [M], newer: [M]) -> (merged: [M], addedCount: Int) {
        guard !newer.isEmpty else { return (existing, 0) }
        var seen = Set<String>()
        seen.reserveCapacity(existing.count + newer.count)
        for m in existing where !m.id.isEmpty { seen.insert(m.id) }
        var suffix: [M] = []
        suffix.reserveCapacity(newer.count)
        for m in newer {
            if !m.id.isEmpty {
                guard seen.insert(m.id).inserted else { continue }
            }
            suffix.append(m)
        }
        guard !suffix.isEmpty else { return (existing, 0) }
        return (existing + suffix, suffix.count)
    }

    static func firstDurableServerMessageId<M: ChatReadableMessage>(in messages: [M]) -> String? {
        for m in messages {
            guard !m.id.isEmpty, !m.isSyntheticLocal, m.role != "internal" else { continue }
            return m.id
        }
        return nil
    }

    static func lastDurableServerMessage<M: ChatReadableMessage>(in messages: [M]) -> (id: String, createdAt: String?)? {
        for m in messages.reversed() {
            guard !m.id.isEmpty, !m.isSyntheticLocal, m.role != "internal" else { continue }
            return (m.id, m.createdAt)
        }
        return nil
    }

    static func shouldTriggerServerLoadOlder(
        supportsPagination: Bool,
        hasHiddenEarlierLocally: Bool,
        window: ChatMessageWindowState
    ) -> Bool {
        supportsPagination && !hasHiddenEarlierLocally && window.hasMoreBefore && !window.isLoadingBefore && !window.isJumpingAround
    }

    static func shouldTriggerServerLoadNewer(
        supportsPagination: Bool,
        window: ChatMessageWindowState
    ) -> Bool {
        supportsPagination && window.hasMoreAfter && !window.isLoadingAfter && !window.isJumpingAround
    }
}

struct BotReadStateSnapshot: Equatable, Hashable {
    var unreadCount: Int = 0
    var lastReadAt: String? = nil
    var lastReadMsgId: String? = nil
    var firstUnreadMsgId: String? = nil
    var manualUnread: Bool = false

    var effectiveUnreadBadgeCount: Int {
        if unreadCount > 0 { return unreadCount }
        return manualUnread ? 1 : 0
    }
}

enum ChatUnreadLogic {
    static let markReadDebounceMs: UInt64 = 380

    static func isCountableUnreadRole(_ role: String) -> Bool {
        switch role {
        case "user", "internal", "context_rotation", "system":
            return false
        default:
            return true
        }
    }

    private static let utcIsoLock = NSLock()
    private static let utcIsoFracFormatter: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return f
    }()
    private static let utcIsoPlainFormatter: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime]
        return f
    }()
    private static let utcIsoOutFormatter: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        f.timeZone = TimeZone(secondsFromGMT: 0)
        return f
    }()

    private static func normalizeUTCZFastPath<C: Collection>(_ bytes: C) -> String? where C.Element == UInt8, C.Index == Int {
        guard bytes.count >= 20,
              (bytes[bytes.count - 1] == 90 || bytes[bytes.count - 1] == 122),
              bytes[4] == 45, bytes[7] == 45, bytes[10] == 84, bytes[13] == 58, bytes[16] == 58 else {
            return nil
        }
        let prefix = String(decoding: bytes[0..<19], as: UTF8.self)
        if bytes.count == 20 {
            return prefix + ".000000000Z"
        }
        if bytes[19] == 46 {
            let fracBytes = bytes[20..<(bytes.count - 1)]
            if !fracBytes.isEmpty && fracBytes.allSatisfy({ $0 >= 48 && $0 <= 57 }) {
                var frac = String(decoding: fracBytes.prefix(9), as: UTF8.self)
                if frac.count < 9 {
                    frac.append(String(repeating: "0", count: 9 - frac.count))
                }
                return prefix + "." + frac + "Z"
            }
        }
        return nil
    }

    private static func normalizeUTCZFastPath(_ s: String) -> String? {
        if let fast = s.utf8.withContiguousStorageIfAvailable({ buf in normalizeUTCZFastPath(buf) }) {
            return fast
        }
        return normalizeUTCZFastPath(Array(s.utf8))
    }

    static func normalizeComparableUTC(_ raw: String?) -> String {
        guard let raw else { return "" }
        let s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !s.isEmpty else { return "" }
        if let fast = normalizeUTCZFastPath(s) {
            return fast
        }
        let iso: String? = {
            utcIsoLock.lock()
            defer { utcIsoLock.unlock() }
            guard let d = utcIsoFracFormatter.date(from: s) ?? utcIsoPlainFormatter.date(from: s) else {
                return nil
            }
            return utcIsoOutFormatter.string(from: d)
        }()
        if let iso {
            return normalizeUTCZFastPath(iso) ?? iso
        }
        return s
    }

    static func isMessageCoveredByReadCursor(
        id: String,
        createdAt: String?,
        readState: BotReadStateSnapshot?
    ) -> Bool {
        guard let readState else { return false }
        let msgId = id.trimmingCharacters(in: .whitespacesAndNewlines)
        let lastReadMsgId = (readState.lastReadMsgId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !msgId.isEmpty && !lastReadMsgId.isEmpty && msgId == lastReadMsgId {
            return true
        }
        let lastReadAt = normalizeComparableUTC(readState.lastReadAt)
        let msgAt = normalizeComparableUTC(createdAt)
        guard !lastReadAt.isEmpty, !msgAt.isEmpty else { return false }
        if msgAt < lastReadAt { return true }
        if msgAt == lastReadAt {
            return lastReadMsgId.isEmpty || msgId <= lastReadMsgId
        }
        return false
    }

    static func isMessageCoveredByReadCursor<M: ChatReadableMessage>(
        _ msg: M,
        readState: BotReadStateSnapshot?
    ) -> Bool {
        isMessageCoveredByReadCursor(id: msg.id, createdAt: msg.createdAt, readState: readState)
    }

    static func resolveEntryUnreadDividerId<M: ChatReadableMessage>(
        readState: BotReadStateSnapshot?,
        messages: [M]
    ) -> String? {
        guard let state = readState, state.unreadCount > 0, !messages.isEmpty else { return nil }
        if let rawFirst = state.firstUnreadMsgId?.trimmingCharacters(in: .whitespacesAndNewlines),
           !rawFirst.isEmpty,
           messages.contains(where: { $0.id == rawFirst && isCountableUnreadRole($0.role) }) {
            return rawFirst
        }
        if let lastReadId = state.lastReadMsgId?.trimmingCharacters(in: .whitespacesAndNewlines),
           !lastReadId.isEmpty,
           let idx = messages.lastIndex(where: { $0.id == lastReadId }) {
            if idx + 1 < messages.count {
                for m in messages[(idx + 1)...] where !m.id.isEmpty && !m.isSyntheticLocal && isCountableUnreadRole(m.role) {
                    return m.id
                }
            }
            return nil
        }
        if let lastReadAt = state.lastReadAt?.trimmingCharacters(in: .whitespacesAndNewlines),
           !lastReadAt.isEmpty {
            for m in messages where !m.id.isEmpty && !m.isSyntheticLocal && isCountableUnreadRole(m.role) {
                if let ts = m.createdAt?.trimmingCharacters(in: .whitespacesAndNewlines), !ts.isEmpty, ts > lastReadAt {
                    return m.id
                }
            }
        }
        return nil
    }

    static func shouldSendMarkRead(
        supportsReadSync: Bool,
        isConnected: Bool,
        isDetachedHistoryWindow: Bool,
        readState: BotReadStateSnapshot?,
        latestServerMsgId: String?,
        lastReportedMsgId: String?
    ) -> Bool {
        guard supportsReadSync, isConnected, !isDetachedHistoryWindow else { return false }
        let hasUnread = (readState?.unreadCount ?? 0) > 0 || (readState?.manualUnread == true)
        if hasUnread { return true }
        if let latest = latestServerMsgId, !latest.isEmpty,
           let curLastRead = readState?.lastReadMsgId, !curLastRead.isEmpty,
           latest != curLastRead, latest != lastReportedMsgId {
            return true
        }
        return false
    }
}

struct PresenceStateSnapshot: Equatable, Hashable {
    var focused: Bool = false
    var activeBotId: String = ""

    static let idle = PresenceStateSnapshot(focused: false, activeBotId: "")
}

enum PresenceLifecyclePolicy {
    static let heartbeatIntervalSeconds: Double = 20.0
    static let minDuplicateIntervalSeconds: Double = 1.0

    static func desiredState(
        isConnected: Bool,
        supportsReadSync: Bool,
        isAppActive: Bool,
        isMainWindowOpen: Bool,
        activeChatId: String?
    ) -> PresenceStateSnapshot {
        guard isConnected, supportsReadSync, isAppActive, isMainWindowOpen else {
            return .idle
        }
        let cleanBot = (activeChatId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cleanBot.isEmpty else { return .idle }
        return PresenceStateSnapshot(focused: true, activeBotId: cleanBot)
    }

    static func shouldSendUpdate(
        previousSent: PresenceStateSnapshot?,
        desired: PresenceStateSnapshot,
        lastSentAt: Double?,
        now: Double,
        force: Bool = false
    ) -> Bool {
        if force { return true }
        guard let prev = previousSent else {
            return desired.focused
        }
        if prev != desired { return true }
        guard desired.focused else { return false }
        guard let last = lastSentAt else { return true }
        return (now - last) >= heartbeatIntervalSeconds
    }

    static func shouldRunHeartbeat(for state: PresenceStateSnapshot, isConnected: Bool, supportsReadSync: Bool) -> Bool {
        isConnected && supportsReadSync && state.focused && !state.activeBotId.isEmpty
    }
}

enum GlobalSearchResultMerger {
    static func mergeHits(existing: [ChatHistoryHit], incoming: [ChatHistoryHit]) -> [ChatHistoryHit] {
        guard !incoming.isEmpty else { return existing }
        if existing.isEmpty { return incoming }
        var seen = Set<String>()
        seen.reserveCapacity(existing.count + incoming.count)
        for h in existing { seen.insert(h.id) }
        var out = existing
        out.reserveCapacity(existing.count + incoming.count)
        for h in incoming where seen.insert(h.id).inserted {
            out.append(h)
        }
        return out
    }
}
