import Foundation

enum BackgroundActivityItemKind: String, Equatable, Hashable, Sendable {
    case collab
    case task
    case ripple
}

enum BackgroundActivityState: String, Equatable, Hashable, Sendable {
    case running
    case completed
    case cancelled
    case failed
}

struct BackgroundActivityDescriptor: Equatable, Hashable, Sendable {
    let stableKey: String
    let kind: BackgroundActivityItemKind
    let state: BackgroundActivityState
}

struct BackgroundActivitySummary: Equatable, Hashable, Sendable {
    let totalCount: Int
    let runningCount: Int
    let crossBotCount: Int
    let completedCount: Int
    let cancelledCount: Int
    let failedCount: Int

    var hasRunning: Bool { runningCount > 0 }
    var hasFailure: Bool { failedCount > 0 }
}

struct BackgroundActivitySummaryDisplay: Equatable, Hashable, Sendable {
    let title: String
    let neutralParts: [String]
    let failedPart: String?
    let hasRunning: Bool
    let hasFailure: Bool

    var neutralLine: String {
        neutralParts.joined(separator: " · ")
    }

    var accessibilityText: String {
        var parts = [title]
        parts.append(contentsOf: neutralParts)
        if let failedPart, !failedPart.isEmpty {
            parts.append(failedPart)
        }
        return parts.joined(separator: ", ")
    }
}

enum BackgroundActivityStreamToken<Item> {
    case hidden(Item)
    case boundary(Item)
    case activity(Item, BackgroundActivityDescriptor, startsNewSection: Bool = false)
}

struct BackgroundActivityBundle<Item> {
    let id: String
    let anchorKey: String
    let items: [Item]
    let descriptors: [BackgroundActivityDescriptor]
    let summary: BackgroundActivitySummary
}

extension BackgroundActivityBundle: Equatable where Item: Equatable {}

enum BackgroundActivitySegment<Item> {
    case single(Item)
    case bundle(BackgroundActivityBundle<Item>)
}

extension BackgroundActivitySegment: Equatable where Item: Equatable {}

extension BackgroundActivitySegment: Identifiable where Item: Identifiable, Item.ID == String {
    var id: String {
        switch self {
        case let .single(item):
            return item.id
        case let .bundle(bundle):
            return bundle.id
        }
    }
}

enum ChatTimelineStreamElement: Identifiable {
    case row(CachedTimelineRow)
    case overlay(TimelineAnchoredOverlay)

    var id: String {
        switch self {
        case let .row(row):
            return row.id
        case let .overlay(overlay):
            return overlay.id
        }
    }

    var blockClass: ChatTimelineBlockClass {
        switch self {
        case let .row(row):
            return ChatTimelineSpacingLogic.classify(row.entry)
        case let .overlay(overlay):
            return ChatTimelineSpacingLogic.classify(overlay: overlay)
        }
    }

    var turnKey: String? {
        switch self {
        case let .row(row):
            return ChatTimelineSpacingLogic.turnKey(for: row.entry)
        case .overlay:
            return nil
        }
    }
}

enum BackgroundActivityClassifier {
    static let activeTaskStatuses: Set<String> = [
        "queued",
        "running",
        "waiting",
        "paused_quota",
        "paused_offline",
        "waiting_approval",
        "waiting_question",
        "waiting_secret",
        "waiting_takeover",
        "waiting_confirm"
    ]

    static func classifyTaskState(status: String?, pendingSummary: Bool = false) -> BackgroundActivityState {
        let normalized = (status ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if pendingSummary && normalized == "completed" {
            return .running
        }
        if normalized == "failed" {
            return .failed
        }
        if normalized == "cancelled" || normalized == "canceled" {
            return .cancelled
        }
        if activeTaskStatuses.contains(normalized) {
            return .running
        }
        return .completed
    }

    static func classifyRippleState(status: String?) -> BackgroundActivityState {
        let normalized = (status ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if normalized == "failed" {
            return .failed
        }
        if normalized == "active" || normalized == "paused" || normalized.isEmpty {
            return .running
        }
        if normalized == "cancelled" || normalized == "canceled" || normalized == "closed" {
            return .cancelled
        }
        return .completed
    }

    static func classifyCollabState(_ status: CollabGroupStatus) -> BackgroundActivityState {
        switch status {
        case .running:
            return .running
        case .completed:
            return .completed
        case .failed:
            return .failed
        }
    }

    static func normalizedStageTaskStatus(liveStatus: String?, stageSubtitle: String?) -> String {
        if let live = liveStatus?.trimmingCharacters(in: .whitespacesAndNewlines), !live.isEmpty {
            return live
        }
        let sub = (stageSubtitle ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if activeTaskStatuses.contains(sub)
            || sub == "completed"
            || sub == "failed"
            || sub == "cancelled"
            || sub == "canceled" {
            return sub
        }
        return "completed"
    }

    static func normalizedStageRippleStatus(liveStatus: String?, stageSubtitle: String?) -> String {
        if let live = liveStatus?.trimmingCharacters(in: .whitespacesAndNewlines), !live.isEmpty {
            return live
        }
        let sub = (stageSubtitle ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if sub == "active"
            || sub == "paused"
            || sub == "completed"
            || sub == "failed"
            || sub == "cancelled"
            || sub == "canceled"
            || sub == "closed" {
            return sub
        }
        return "active"
    }

    static func stableKey(forTaskId taskId: String) -> String {
        "task:\(taskId)"
    }

    static func stableKey(forRippleId rippleId: String) -> String {
        "ripple:\(rippleId)"
    }

    static func stableKey(forCollabEntryId entryId: String) -> String {
        entryId
    }

    static func classifyOverlay(
        _ overlay: TimelineAnchoredOverlay,
        startsNewSection: Bool = false
    ) -> BackgroundActivityStreamToken<ChatTimelineStreamElement> {
        switch overlay {
        case let .task(task):
            let desc = BackgroundActivityDescriptor(
                stableKey: stableKey(forTaskId: task.id),
                kind: .task,
                state: classifyTaskState(status: task.status, pendingSummary: task.isPendingSummary)
            )
            return .activity(.overlay(overlay), desc, startsNewSection: startsNewSection)
        case .approval, .question, .secret:
            return .boundary(.overlay(overlay))
        }
    }

    static func classifyRow(
        _ row: CachedTimelineRow,
        botId: String,
        showTools: Bool,
        showSubagents: Bool,
        startsNewSection: Bool = false,
        collabStatus: (_ entryId: String, _ peerId: String, _ items: [ChatMessage]) -> CollabGroupStatus,
        taskLookup: (_ taskId: String, _ targetBotId: String) -> BotTask?,
        rippleLookup: (_ rippleId: String, _ targetBotId: String) -> Ripple?
    ) -> BackgroundActivityStreamToken<ChatTimelineStreamElement> {
        let element = ChatTimelineStreamElement.row(row)
        switch row.entry {
        case let .collab(entryId, peerId, items, _):
            let status = collabStatus(entryId, peerId, items)
            let desc = BackgroundActivityDescriptor(
                stableKey: stableKey(forCollabEntryId: entryId),
                kind: .collab,
                state: classifyCollabState(status)
            )
            return .activity(element, desc, startsNewSection: startsNewSection)

        case let .message(msg):
            switch msg.role {
            case "agent_reply":
                if !showTools {
                    let hasTools = (msg.tools ?? []).contains { !fastTrimWhitespace($0).isEmpty }
                    let hasText = !fastTrimWhitespace(msg.body).isEmpty
                    if (hasTools || !hasText) && !startsNewSection {
                        return .hidden(element)
                    }
                }
                return .boundary(element)

            case "stage":
                guard let ref = msg.stage else {
                    return startsNewSection ? .boundary(element) : .hidden(element)
                }
                let targetBotId = (msg.botId ?? "").isEmpty ? botId : msg.botId!
                if ref.resolvedKind == .task,
                   let rawTaskId = ref.taskId?.trimmingCharacters(in: .whitespacesAndNewlines),
                   !rawTaskId.isEmpty {
                    let liveTask = taskLookup(rawTaskId, targetBotId)
                    if liveTask?.isCrossBotCollab == true || !showSubagents {
                        return startsNewSection ? .boundary(element) : .hidden(element)
                    }
                    let status = normalizedStageTaskStatus(liveStatus: liveTask?.status, stageSubtitle: ref.subtitle)
                    let state = classifyTaskState(status: status, pendingSummary: liveTask?.isPendingSummary == true)
                    let desc = BackgroundActivityDescriptor(
                        stableKey: stableKey(forTaskId: rawTaskId),
                        kind: .task,
                        state: state
                    )
                    return .activity(element, desc, startsNewSection: startsNewSection)
                }
                if ref.resolvedKind == .ripple,
                   let rawRippleId = ref.rippleId?.trimmingCharacters(in: .whitespacesAndNewlines),
                   !rawRippleId.isEmpty {
                    if !showSubagents {
                        return startsNewSection ? .boundary(element) : .hidden(element)
                    }
                    let liveRipple = rippleLookup(rawRippleId, targetBotId)
                    let status = normalizedStageRippleStatus(liveStatus: liveRipple?.status, stageSubtitle: ref.subtitle)
                    let state = classifyRippleState(status: status)
                    let desc = BackgroundActivityDescriptor(
                        stableKey: stableKey(forRippleId: rawRippleId),
                        kind: .ripple,
                        state: state
                    )
                    return .activity(element, desc, startsNewSection: startsNewSection)
                }
                return .boundary(element)

            default:
                return .boundary(element)
            }
        }
    }
}

enum BackgroundActivityGrouper {
    static let defaultMinimumBundleSize = 2

    static func summarize(_ descriptors: [BackgroundActivityDescriptor]) -> BackgroundActivitySummary {
        var running = 0
        var crossBot = 0
        var completed = 0
        var cancelled = 0
        var failed = 0
        for desc in descriptors {
            switch desc.kind {
            case .collab:
                crossBot += 1
                if desc.state == .running {
                    running += 1
                } else if desc.state == .failed {
                    failed += 1
                }
            case .task, .ripple:
                switch desc.state {
                case .running:
                    running += 1
                case .completed:
                    completed += 1
                case .cancelled:
                    cancelled += 1
                case .failed:
                    failed += 1
                }
            }
        }
        return BackgroundActivitySummary(
            totalCount: descriptors.count,
            runningCount: running,
            crossBotCount: crossBot,
            completedCount: completed,
            cancelledCount: cancelled,
            failedCount: failed
        )
    }

    static func group<Item>(
        _ tokens: [BackgroundActivityStreamToken<Item>],
        minimumBundleSize: Int = defaultMinimumBundleSize
    ) -> [BackgroundActivitySegment<Item>] {
        let threshold = max(2, minimumBundleSize)
        var segments: [BackgroundActivitySegment<Item>] = []
        segments.reserveCapacity(tokens.count)
        var pending: [(Item, BackgroundActivityDescriptor)] = []

        func flushPending() {
            guard !pending.isEmpty else { return }
            if pending.count >= threshold {
                let anchorKey = pending[0].1.stableKey
                let items = pending.map(\.0)
                let descriptors = pending.map(\.1)
                let summary = summarize(descriptors)
                segments.append(.bundle(BackgroundActivityBundle(
                    id: "bg_activity_\(anchorKey)",
                    anchorKey: anchorKey,
                    items: items,
                    descriptors: descriptors,
                    summary: summary
                )))
            } else {
                for pair in pending {
                    segments.append(.single(pair.0))
                }
            }
            pending.removeAll(keepingCapacity: true)
        }

        for token in tokens {
            switch token {
            case .hidden:
                continue
            case let .boundary(item):
                flushPending()
                segments.append(.single(item))
            case let .activity(item, descriptor, startsNewSection):
                if startsNewSection {
                    flushPending()
                }
                pending.append((item, descriptor))
            }
        }
        flushPending()
        return segments
    }

    static func formatSummary(
        _ summary: BackgroundActivitySummary,
        translate: (_ key: String, _ vars: [String: Any]) -> String
    ) -> BackgroundActivitySummaryDisplay {
        var neutralParts: [String] = []
        if summary.runningCount > 0 {
            neutralParts.append(translate("chatBgActivityRunning", ["count": "\(summary.runningCount)"]))
        }
        if summary.crossBotCount > 0 {
            neutralParts.append(translate("chatBgActivityCrossBot", ["count": "\(summary.crossBotCount)"]))
        }
        if summary.completedCount > 0 {
            neutralParts.append(translate("chatBgActivityCompleted", ["count": "\(summary.completedCount)"]))
        }
        if summary.cancelledCount > 0 {
            neutralParts.append(translate("chatBgActivityCancelled", ["count": "\(summary.cancelledCount)"]))
        }
        let failedPart: String? = summary.failedCount > 0
            ? translate("chatBgActivityFailed", ["count": "\(summary.failedCount)"])
            : nil
        return BackgroundActivitySummaryDisplay(
            title: translate("chatBgActivityTitle", [:]),
            neutralParts: neutralParts,
            failedPart: failedPart,
            hasRunning: summary.hasRunning,
            hasFailure: summary.hasFailure
        )
    }

    static func buildStreamSegments<Rows: Sequence>(
        rows: Rows,
        overlayByRowId: [String: [TimelineAnchoredOverlay]],
        trailingOverlays: [TimelineAnchoredOverlay],
        botId: String,
        showTools: Bool,
        showSubagents: Bool,
        unreadDividerEntryId: String?,
        collabStatus: (_ entryId: String, _ peerId: String, _ items: [ChatMessage]) -> CollabGroupStatus,
        taskLookup: (_ taskId: String, _ targetBotId: String) -> BotTask?,
        rippleLookup: (_ rippleId: String, _ targetBotId: String) -> Ripple?
    ) -> (segments: [BackgroundActivitySegment<ChatTimelineStreamElement>], unreadDividerElementId: String?) where Rows.Element == CachedTimelineRow {
        var tokens: [BackgroundActivityStreamToken<ChatTimelineStreamElement>] = []
        var unreadTargetElementId: String? = nil

        for row in rows {
            let isUnreadRow = (unreadDividerEntryId != nil && row.id == unreadDividerEntryId)
            let anchored = overlayByRowId[row.id] ?? []
            if !anchored.isEmpty {
                for (oIdx, overlay) in anchored.enumerated() {
                    let startsHere = isUnreadRow && oIdx == 0
                    if startsHere {
                        unreadTargetElementId = overlay.id
                    }
                    tokens.append(BackgroundActivityClassifier.classifyOverlay(overlay, startsNewSection: startsHere))
                }
            } else if isUnreadRow {
                unreadTargetElementId = row.id
            }

            let rowStartsNew = isUnreadRow && anchored.isEmpty
            tokens.append(BackgroundActivityClassifier.classifyRow(
                row,
                botId: botId,
                showTools: showTools,
                showSubagents: showSubagents,
                startsNewSection: rowStartsNew,
                collabStatus: collabStatus,
                taskLookup: taskLookup,
                rippleLookup: rippleLookup
            ))
        }

        for overlay in trailingOverlays {
            tokens.append(BackgroundActivityClassifier.classifyOverlay(overlay, startsNewSection: false))
        }

        let segments = group(tokens)
        return (segments, unreadTargetElementId)
    }

    static func bundleId<Item: Identifiable>(
        containingItemId itemId: String,
        in segments: [BackgroundActivitySegment<Item>]
    ) -> String? where Item.ID == String {
        for segment in segments {
            if case let .bundle(bundle) = segment,
               bundle.items.contains(where: { $0.id == itemId }) {
                return bundle.id
            }
        }
        return nil
    }

    static func firstElementId<Item: Identifiable>(
        of segment: BackgroundActivitySegment<Item>
    ) -> String? where Item.ID == String {
        switch segment {
        case let .single(item):
            return item.id
        case let .bundle(bundle):
            return bundle.items.first?.id
        }
    }

    static func leadingBlockClass(of segment: BackgroundActivitySegment<ChatTimelineStreamElement>) -> ChatTimelineBlockClass {
        switch segment {
        case let .single(element):
            return element.blockClass
        case let .bundle(bundle):
            return bundle.items.first?.blockClass ?? .botAuxiliary
        }
    }

    static func trailingBlockClass(of segment: BackgroundActivitySegment<ChatTimelineStreamElement>) -> ChatTimelineBlockClass {
        switch segment {
        case let .single(element):
            return element.blockClass
        case .bundle:
            return .botAuxiliary
        }
    }

    static func leadingTurnKey(of segment: BackgroundActivitySegment<ChatTimelineStreamElement>) -> String? {
        switch segment {
        case let .single(element):
            return element.turnKey
        case let .bundle(bundle):
            return bundle.items.first?.turnKey
        }
    }

    static func trailingTurnKey(of segment: BackgroundActivitySegment<ChatTimelineStreamElement>) -> String? {
        switch segment {
        case let .single(element):
            return element.turnKey
        case let .bundle(bundle):
            return bundle.items.last?.turnKey
        }
    }
}
