import Foundation

/// One hit from `GET /api/bots/{id}/history`. `messageId` matches `ChatMessage.id`.
struct ChatHistoryHit: Decodable, Hashable, Identifiable {
    var messageId: String
    var sessionId: String?
    var botId: String?
    var turn: Int?
    var role: String
    var from: String?
    var to: String?
    var excerpt: String?
    var createdAt: String?
    var tools: [String]?

    var id: String { messageId }
}

struct ChatHistorySearchResp: Decodable {
    var query: String?
    var total: Int?
    var returned: Int?
    var hasMore: Bool?
    var hits: [ChatHistoryHit]?
}

/// Minimal message shape the search / jump-to-latest logic needs.
protocol ChatSearchMessage {
    var id: String { get }
    var role: String { get }
}

/// Pure, UI-free rules for in-chat search and the jump-to-latest badge.
/// Hits arrive newest-first; "older" moves toward higher indexes.
enum ChatSearchLogic {
    static let limit = 50
    static let maxChars = 160
    static let debounceMilliseconds = 250

    enum Direction {
        case older
        case newer
    }

    enum Sender: Equatable {
        case you
        case bot
        case peer(String)
    }

    static func normalizedQuery(_ raw: String) -> String {
        raw.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    /// IDs of messages a hit can jump to (`context_rotation` rows are not searchable targets).
    static func loadedIds<M: ChatSearchMessage>(_ messages: [M]) -> Set<String> {
        var ids = Set<String>()
        ids.reserveCapacity(messages.count)
        for m in messages where !m.id.isEmpty && m.role != "context_rotation" {
            ids.insert(m.id)
        }
        return ids
    }

    /// Next jumpable hit index from `current` (-1 = nothing selected yet), or -1 when none is jumpable.
    static func step(_ hits: [ChatHistoryHit], loaded: Set<String>, current: Int, direction: Direction) -> Int {
        let delta = direction == .older ? 1 : -1
        var i = current < 0 ? (direction == .older ? -1 : hits.count) : current
        while true {
            i += delta
            if i < 0 || i >= hits.count {
                if current >= 0, current < hits.count, loaded.contains(hits[current].messageId) {
                    return current
                }
                return -1
            }
            if loaded.contains(hits[i].messageId) { return i }
        }
    }

    /// 1-based position of `current` among jumpable hits (1 = newest) and their count, for "n/m".
    static func position(_ hits: [ChatHistoryHit], loaded: Set<String>, current: Int) -> (index: Int, total: Int) {
        var total = 0
        var index = 0
        for (i, h) in hits.enumerated() where loaded.contains(h.messageId) {
            total += 1
            if i == current { index = total }
        }
        return (index, total)
    }

    /// Splits `text` into plain / matched segments (case-insensitive substring match).
    static func highlightSegments(_ text: String, query: String) -> [(text: String, hit: Bool)] {
        let q = normalizedQuery(query)
        guard !q.isEmpty, !text.isEmpty else { return [(text, false)] }
        var out: [(text: String, hit: Bool)] = []
        var cursor = text.startIndex
        while cursor < text.endIndex,
              let r = text.range(of: q, options: [.caseInsensitive], range: cursor..<text.endIndex) {
            if r.lowerBound > cursor { out.append((String(text[cursor..<r.lowerBound]), false)) }
            out.append((String(text[r]), true))
            cursor = r.upperBound
        }
        if cursor < text.endIndex { out.append((String(text[cursor...]), false)) }
        return out.isEmpty ? [(text, false)] : out
    }

    /// Who sent a hit: the user, the current Bot, or a peer Bot for collaboration rows.
    static func sender(role: String, from: String?, to: String?) -> Sender {
        switch role {
        case "user":
            return .you
        case "bot_in":
            let peer = stripBotPrefix(from ?? "")
            return peer.isEmpty ? .bot : .peer(peer)
        case "bot_out":
            let peer = stripBotPrefix(to ?? "")
            return peer.isEmpty ? .bot : .peer(peer)
        default:
            return .bot
        }
    }

    static func stripBotPrefix(_ raw: String) -> String {
        raw.hasPrefix("bot:") ? String(raw.dropFirst(4)) : raw
    }

    /// Visible messages that arrived after the user left the bottom (`baseline` = IDs present then).
    static func newMessageCount<M: ChatSearchMessage>(baseline: Set<String>?, messages: [M]) -> Int {
        guard let baseline else { return 0 }
        var n = 0
        for m in messages {
            if m.id.isEmpty || baseline.contains(m.id) { continue }
            if m.role == "context_rotation" || m.role == "internal" { continue }
            n += 1
        }
        return n
    }

    enum ScrollZone: Equatable {
        case nearBottom
        case middle
        case far
    }

    static let nearBottomThreshold: Double = 120

    static func farThreshold(viewport: Double) -> Double {
        min(360, max(200, viewport * 0.45))
    }

    static func distanceToBottom(
        contentSizeHeight: Double,
        visibleRectMaxY: Double,
        bottomInset: Double
    ) -> Double {
        max(0, contentSizeHeight - (visibleRectMaxY - bottomInset))
    }

    static func bottomScrollTargetY(
        contentSizeHeight: Double,
        containerHeight: Double
    ) -> Double {
        max(0, contentSizeHeight - containerHeight)
    }

    static func scrollZone(distance: Double, viewport: Double) -> ScrollZone {
        if distance < nearBottomThreshold { return .nearBottom }
        if distance > farThreshold(viewport: viewport) { return .far }
        return .middle
    }

    static func isPureContentGrowth(
        prevHeightBucket: Int,
        nextHeightBucket: Int,
        prevOffsetBucket: Int,
        nextOffsetBucket: Int,
        userScrolling: Bool
    ) -> Bool {
        let heightGrew = nextHeightBucket > prevHeightBucket
        let offsetMovedUp = nextOffsetBucket < prevOffsetBucket
        return heightGrew && !userScrolling && !offsetMovedUp
    }

    static func isPassiveViewportShrink(
        prevViewportBucket: Int,
        nextViewportBucket: Int,
        prevBottomInsetBucket: Int = 0,
        nextBottomInsetBucket: Int = 0,
        prevOffsetBucket: Int,
        nextOffsetBucket: Int,
        userScrolling: Bool
    ) -> Bool {
        let viewportShrank = (prevViewportBucket > 0 && nextViewportBucket < prevViewportBucket) ||
            (prevBottomInsetBucket > 0 && nextBottomInsetBucket > prevBottomInsetBucket)
        let offsetMovedUp = nextOffsetBucket < prevOffsetBucket
        return viewportShrank && !userScrolling && !offsetMovedUp
    }

    static func isUserUpwardScroll(
        prevHeightBucket: Int,
        nextHeightBucket: Int,
        prevViewportBucket: Int,
        nextViewportBucket: Int,
        prevBottomInsetBucket: Int = 0,
        nextBottomInsetBucket: Int = 0,
        prevOffsetBucket: Int,
        nextOffsetBucket: Int,
        resized: Bool
    ) -> Bool {
        guard !resized else { return false }
        guard nextOffsetBucket < prevOffsetBucket else { return false }
        guard nextHeightBucket >= prevHeightBucket else { return false }
        guard nextViewportBucket == prevViewportBucket else { return false }
        guard nextBottomInsetBucket == prevBottomInsetBucket else { return false }
        return true
    }

    static func shouldAutoFollow(
        isPinned: Bool,
        isJumpingToLatest: Bool,
        isUserScrolling: Bool,
        force: Bool
    ) -> Bool {
        if force { return true }
        return isPinned && !isJumpingToLatest && !isUserScrolling
    }

    static func shouldEmitBottomScroll(
        distanceToBottom: Double,
        tolerance: Double = 2.0,
        force: Bool = false
    ) -> Bool {
        force || distanceToBottom > tolerance
    }

    static func shouldFollowHistorySync(
        hasUserScrolledAway: Bool,
        hasTopScrollRequest: Bool,
        isSearchingJump: Bool
    ) -> Bool {
        !hasUserScrolledAway && !hasTopScrollRequest && !isSearchingJump
    }

    static func shouldIgnoreNonUserGeometryUnpin(
        userScrolling: Bool,
        withinSuppressionWindow: Bool,
        heightChanged: Bool
    ) -> Bool {
        !userScrolling && withinSuppressionWindow && heightChanged
    }

    static func nextAwayFromBottom(current: Bool, zone: ScrollZone) -> Bool {
        switch zone {
        case .far: return true
        case .nearBottom: return false
        case .middle: return current
        }
    }

    static func isAwayFromBottom(distance: Double, viewport: Double) -> Bool {
        scrollZone(distance: distance, viewport: viewport) == .far
    }
}

enum ChatTimelineWindow {
    static let initialLimit = 20
    static let pageSize = 30
    static let nearTopThreshold: Double = 240

    static func sliceStartIndex(totalCount: Int, visibleLimit: Int) -> Int {
        guard totalCount > 0, visibleLimit > 0 else { return 0 }
        return max(0, totalCount - visibleLimit)
    }

    static func expandedLimit(currentLimit: Int, totalCount: Int, step: Int = pageSize) -> Int {
        guard totalCount > 0 else { return initialLimit }
        return min(totalCount, max(currentLimit, initialLimit) + max(1, step))
    }

    static func limitCovering(index: Int, totalCount: Int, currentLimit: Int, buffer: Int = 10) -> Int {
        guard totalCount > 0, index >= 0, index < totalCount else { return currentLimit }
        let needed = totalCount - max(0, index - max(0, buffer))
        return min(totalCount, max(currentLimit, needed))
    }

    static func preservedPrependTargetY(
        prevContentHeight: Double,
        newContentHeight: Double,
        prevNormalizedY: Double
    ) -> Double {
        let delta = max(0, newContentHeight - prevContentHeight)
        return max(0, prevNormalizedY + delta)
    }
}
