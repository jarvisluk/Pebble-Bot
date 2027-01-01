import SwiftUI

private struct InterimShimmerFooter: View {
    @Environment(\.palette) private var p
    @Environment(\.hubWindowVisible) private var windowVisible
    @Environment(\.hubAppActive) private var appActive
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.pebbleEnergyBudget) private var energyBudget
    var text: String
    @State private var pulse = false

    var body: some View {
        let active = windowVisible && appActive && !reduceMotion && energyBudget.allowsPrimaryAnimation
        Text(text)
            .font(AppFont.font(.caption))
            .lineLimit(1)
            .truncationMode(.tail)
            .fixedSize(horizontal: false, vertical: true)
            .hidden()
            .overlay(alignment: .leading) {
                Text(text)
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                    .lineLimit(1)
                    .truncationMode(.tail)
                    .fixedSize(horizontal: false, vertical: true)
                    .opacity(active ? (pulse ? 0.42 : 0.96) : 0.82)
                    .animation(
                        active && pulse
                            ? .easeInOut(duration: 1.1).repeatForever(autoreverses: true)
                            : nil,
                        value: pulse
                    )
            }
            .transaction { $0.animation = nil }
            .task(id: active) {
                guard active else {
                    pulse = false
                    return
                }
                pulse = false
                await Task.yield()
                guard !Task.isCancelled else { return }
                pulse = true
            }
    }
}

private struct LiveProseTailDot: View {
    @Environment(\.palette) private var p
    @Environment(\.hubWindowVisible) private var windowVisible
    @Environment(\.hubAppActive) private var appActive
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.pebbleEnergyBudget) private var energyBudget
    @State private var pulse = false

    var body: some View {
        let active = windowVisible && appActive && !reduceMotion && energyBudget.allowsPrimaryAnimation
        Color.clear
            .frame(width: 6, height: 6)
            .overlay {
                Circle()
                    .fill(p.mute)
                    .scaleEffect(active ? (pulse ? 1.08 : 0.84) : 1.0)
                    .opacity(active ? (pulse ? 0.92 : 0.32) : 0.72)
                    .animation(
                        active && pulse
                            ? .easeInOut(duration: 1.2).repeatForever(autoreverses: true)
                            : nil,
                        value: pulse
                    )
            }
            .transaction { $0.animation = nil }
            .task(id: active) {
                guard active else {
                    pulse = false
                    return
                }
                pulse = false
                await Task.yield()
                guard !Task.isCancelled else { return }
                pulse = true
            }
            .accessibilityHidden(true)
    }
}

@MainActor
private final class LiveProseTargetBox {
    private var waiter: CheckedContinuation<Void, Never>?
    var text: String {
        didSet {
            if text.utf8.count != oldValue.utf8.count || text != oldValue {
                resumeWaiter()
            }
        }
    }
    init(_ text: String) { self.text = text }

    private func resumeWaiter() {
        if let w = waiter {
            waiter = nil
            w.resume()
        }
    }

    func waitForChange(after seen: String) async {
        if text.utf8.count != seen.utf8.count || text != seen || Task.isCancelled { return }
        await withTaskCancellationHandler {
            await withCheckedContinuation { (cont: CheckedContinuation<Void, Never>) in
                if text.utf8.count != seen.utf8.count || text != seen || Task.isCancelled {
                    cont.resume()
                } else {
                    waiter?.resume()
                    waiter = cont
                }
            }
        } onCancel: {
            Task { @MainActor in
                self.resumeWaiter()
            }
        }
    }
}

@MainActor
private final class LiveProseFoldMemo {
    private var lastText: String = ""
    private var lastUtf8Count: Int = -1
    private var lastResult: Bool = false

    func shouldCollapse(text: String, isLive: Bool) -> Bool {
        let n = text.utf8.count
        if n == lastUtf8Count && text == lastText {
            return lastResult
        }
        if lastResult && n > lastUtf8Count && !lastText.isEmpty && text.hasPrefix(lastText) {
            lastText = text
            lastUtf8Count = n
            return true
        }
        let result = ChatBubbleFold.shouldCollapse(role: "assistant", text: text, isLive: isLive)
        lastText = text
        lastUtf8Count = n
        lastResult = result
        return result
    }
}

struct LiveProseBubbleView: View {
    @Environment(\.palette) private var p
    @Environment(\.hubWindowVisible) private var windowVisible
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var text: String
    var isStreaming: Bool
    var inSidebar: Bool
    var compact: Bool
    var isExpanded: Bool = false
    var onToggleExpand: (() -> Void)? = nil

    @State private var displayedText: String
    @State private var carry: Double = 0
    @State private var riseOffset: CGFloat = 0
    @State private var riseOpacity: Double = 1
    @State private var targetBox: LiveProseTargetBox
    @State private var foldMemo = LiveProseFoldMemo()

    init(
        text: String,
        isStreaming: Bool,
        inSidebar: Bool,
        compact: Bool,
        isExpanded: Bool = false,
        onToggleExpand: (() -> Void)? = nil
    ) {
        self.text = text
        self.isStreaming = isStreaming
        self.inSidebar = inSidebar
        self.compact = compact
        self.isExpanded = isExpanded
        self.onToggleExpand = onToggleExpand
        _displayedText = State(initialValue: isStreaming ? "" : text)
        _targetBox = State(initialValue: LiveProseTargetBox(text))
    }

    private struct ProseTaskKey: Equatable {
        let isStreaming: Bool
        let reduceMotion: Bool
        let windowVisible: Bool
    }
    var body: some View {
        let renderText = (isStreaming && !reduceMotion && windowVisible) ? displayedText : text
        let hasVisibleText = !fastTrimWhitespace(renderText).isEmpty
        Group {
            if hasVisibleText {
                let canFold = foldMemo.shouldCollapse(text: renderText, isLive: isStreaming)
                let bodyView = MarkdownText(text: renderText, isStreaming: isStreaming)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .opacity(riseOpacity)
                    .offset(y: riseOffset)
                VStack(alignment: .leading, spacing: 6) {
                    if canFold {
                        CollapsibleBubbleBody(isExpanded: isExpanded, onToggle: onToggleExpand) {
                            bodyView
                        }
                    } else {
                        bodyView
                    }
                    if isStreaming {
                        LiveProseTailDot()
                            .frame(height: 10, alignment: .leading)
                            .accessibilityIdentifier("chat.liveTurn.prose.streamingDot")
                    }
                }
                .padding(.horizontal, inSidebar ? 12 : (compact ? 14 : 16))
                .padding(.vertical, inSidebar ? 9 : 10)
                .background(p.card, in: RoundedRectangle(cornerRadius: 20, style: .continuous))
            } else {
                Color.clear.frame(width: 0, height: 0)
            }
        }
        .onAppear {
            targetBox.text = text
        }
        .onChange(of: text) { _, newValue in
            targetBox.text = newValue
        }
        .task(id: ProseTaskKey(isStreaming: isStreaming, reduceMotion: reduceMotion, windowVisible: windowVisible)) {
            if !isStreaming || reduceMotion || !windowVisible {
                carry = 0
                displayedText = targetBox.text
                riseOffset = 0
                riseOpacity = 1
                return
            }
            var cursor = StreamDripPacer.CursorState(target: displayedText)
            cursor.index = cursor.target.endIndex
            cursor.charOffset = cursor.targetCharCount
            cursor.displayedUtf8Count = cursor.targetUtf8Count
            var lastTick = Date()
            while !Task.isCancelled {
                let latest = targetBox.text
                if latest.utf8.count == displayedText.utf8.count && latest == displayedText {
                    await targetBox.waitForChange(after: latest)
                    lastTick = Date()
                    continue
                }
                try? await Task.sleep(for: .milliseconds(16))
                if Task.isCancelled { break }
                let now = Date()
                let dtMs = now.timeIntervalSince(lastTick) * 1000.0
                lastTick = now
                let currentTarget = targetBox.text
                let prevUtf8 = displayedText.utf8.count
                let telemetryEnabled = StreamTelemetryProbe.shared.isEnabled
                let prevChars = telemetryEnabled ? displayedText.count : 0
                let res = StreamDripPacer.advanceCursor(
                    state: &cursor,
                    target: currentTarget,
                    dtMs: dtMs,
                    carry: carry,
                    isActive: isStreaming,
                    reduceMotion: reduceMotion
                )
                carry = res.nextCarry
                let nextUtf8 = res.displayed.utf8.count
                if nextUtf8 != prevUtf8 || (cursor.didReset && res.displayed != displayedText) {
                    if prevUtf8 == 0 {
                        riseOffset = 2.5
                        riseOpacity = 0.72
                        displayedText = res.displayed
                        withAnimation(.easeOut(duration: 0.17)) {
                            riseOffset = 0
                            riseOpacity = 1
                        }
                    } else {
                        displayedText = res.displayed
                    }
                    if telemetryEnabled {
                        let nextChars = res.displayed.count
                        StreamTelemetryProbe.shared.recordFrame(
                            deltaMs: dtMs,
                            liveChars: nextChars,
                            liveCharGain: max(0, nextChars - prevChars)
                        )
                    }
                }
            }
        }
        .onDisappear {
            if StreamTelemetryProbe.shared.isEnabled {
                let targetText = targetBox.text
                let isSilentSuppression = isNoReplyMarkerOrPrefix(targetText)
                StreamTelemetryProbe.shared.recordHandoff(
                    liveChars: displayedText.count,
                    blankAfterLive: displayedText.isEmpty && !targetText.isEmpty && !isSilentSuppression,
                    duplicate: false
                )
                StreamTelemetryProbe.shared.flush()
            }
        }
    }
}

private struct ElapsedTimerLabel: View {
    @Environment(\.palette) private var p
    @Environment(\.hubWindowVisible) private var windowVisible
    var startedDate: Date?
    var turnId: String
    var startedAt: Int64?
    @State private var tick = Date()

    private var text: String {
        guard let started = startedDate else { return "" }
        let elapsed = max(0, tick.timeIntervalSince(started) * 1000)
        return elapsed >= 1000 ? formatDurationMs(elapsed) : ""
    }

    private struct ElapsedTaskKey: Equatable {
        let turnId: String
        let startedAt: Int64
        let windowVisible: Bool
    }
    var body: some View {
        Group {
            let t = text
            if !t.isEmpty {
                Text("·").font(AppFont.font(.caption)).foregroundStyle(p.mute).fixedSize()
                Text(t).font(AppFont.font(.caption)).monospacedDigit().foregroundStyle(p.mute).fixedSize()
            }
        }
        .task(id: ElapsedTaskKey(turnId: turnId, startedAt: startedAt ?? 0, windowVisible: windowVisible)) {
            guard windowVisible, startedDate != nil else { return }
            tick = Date()
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(1))
                if Task.isCancelled { break }
                tick = Date()
            }
        }
    }
}

struct LiveToolChipView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    var chip: String
    var maxWidth: CGFloat? = nil
    @State private var showFull = false

    var body: some View {
        let display = formatToolChipLabel(chip)
        let shape = RoundedRectangle(cornerRadius: 6, style: .continuous)
        Text(display)
            .font(AppFont.font(.caption, design: .monospaced))
            .foregroundStyle(p.text2)
            .lineLimit(1)
            .truncationMode(.tail)
            .padding(.horizontal, 8)
            .padding(.vertical, 3)
            .frame(maxWidth: maxWidth, alignment: .leading)
            .background(p.s1, in: shape)
            .contentShape(shape)
            .help(chip)
            .onTapGesture { showFull = true }
            .contextMenu {
                Button(hub.t("copy"), systemImage: "doc.on.doc") {
                    copyToClipboard(chip)
                    hub.showToast(hub.t("copied"))
                }
            }
            .popover(isPresented: $showFull) {
                VStack(alignment: .leading, spacing: 10) {
                    ScrollView {
                        Text(chip)
                            .font(AppFont.font(.caption, design: .monospaced))
                            .foregroundStyle(p.text)
                            .textSelection(.enabled)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .frame(maxHeight: 220)
                    HStack {
                        Spacer()
                        Button(hub.t("copy"), systemImage: "doc.on.doc") {
                            copyToClipboard(chip)
                            hub.showToast(hub.t("copied"))
                            showFull = false
                        }
                        .buttonStyle(.bordered)
                    }
                }
                .padding(14)
                .frame(minWidth: compact ? nil : 260, idealWidth: compact ? nil : 360, maxWidth: 480)
                .presentationCompactAdaptation(.popover)
            }
    }
}

@MainActor
private final class LiveTurnDerivedMemo {
    private struct StepsKey: Equatable {
        let lang: String
        let turnId: String
        let stepsCount: Int
        let firstStepSeq: Int
        let lastStepSeq: Int
        let lastStepKind: String
        let lastStepTool: String
        let stepsFingerprint: Int
        let toolsCount: Int
        let lastTool: String
        let activeTool: String
        let retryAttempt: Int
        let retryReason: String
    }

    private struct StaticTimelineKey: Equatable {
        let stepsKey: StepsKey
        let segsCount: Int
        let lastSegSeq: Int
        let lastSegKind: String
        let lastSegUtf8Count: Int
        let segsFingerprint: Int
        let segmentSeq: Int
        let interimKind: String
        let interimOrder: Int64
    }

    private struct TimelineKey: Equatable {
        let stepsKey: StepsKey
        let segsCount: Int
        let lastSegSeq: Int
        let lastSegKind: String
        let lastSegUtf8Count: Int
        let segsFingerprint: Int
        let segmentSeq: Int
        let interimKind: String
        let interimUtf8Count: Int
        let textUtf8Count: Int
        let interimFingerprint: Int
    }

    private static func hashString(_ s: String, into h: inout Int) {
        for b in s.utf8 {
            h = (h &* 31) &+ Int(b)
        }
    }

    private static func computeStepsFingerprint(_ steps: [LiveTurnStep]) -> Int {
        var h = 17
        for step in steps {
            h = (h &* 31) &+ step.seq
            if let kind = step.kind { hashString(kind, into: &h) }
            if let tool = step.tool { hashString(tool, into: &h) }
        }
        return h
    }

    private static func computeSegmentsFingerprint(_ segs: [LiveTurnSegment]) -> Int {
        var h = 23
        for seg in segs {
            h = (h &* 31) &+ seg.seq
            hashString(seg.kind, into: &h)
            h = (h &* 31) &+ seg.text.utf8.count
            let u = seg.text.utf8
            if let first = u.first { h = (h &* 31) &+ Int(first) }
            if let last = u.last { h = (h &* 31) &+ Int(last) }
        }
        return h
    }

    private static func computeTailFingerprint(_ s: String) -> Int {
        var h = 29 &+ s.utf8.count
        let u = s.utf8
        for b in u.prefix(16) { h = (h &* 31) &+ Int(b) }
        if u.count > 32 {
            let mid = u.index(u.startIndex, offsetBy: u.count / 2)
            h = (h &* 31) &+ Int(u[mid])
        }
        for b in u.suffix(16) { h = (h &* 31) &+ Int(b) }
        return h
    }

    private var stepsKey: StepsKey?
    private var sortedSteps: [LiveTurnStep] = []
    private var statusLabel: String = ""
    private var staticTimelineKey: StaticTimelineKey?
    private var timelineKey: TimelineKey?
    private var timelineItems: [LiveTimelineItem] = []
    private var lastHasActiveTail: Bool = false
    private var lastActiveTailUtf8Count: Int = 0

    func resolveStepsAndLabel(
        for live: LiveTurn,
        activeTool: String,
        t: (String, [String: String]) -> String
    ) -> (sortedSteps: [LiveTurnStep], label: String) {
        let steps = live.steps ?? []
        let tools = live.tools ?? []
        let firstStep = steps.first
        let lastStep = steps.last
        let key = StepsKey(
            lang: L.lang,
            turnId: live.turnId,
            stepsCount: steps.count,
            firstStepSeq: firstStep?.seq ?? 0,
            lastStepSeq: lastStep?.seq ?? 0,
            lastStepKind: lastStep?.kind ?? "",
            lastStepTool: lastStep?.tool ?? "",
            stepsFingerprint: Self.computeStepsFingerprint(steps),
            toolsCount: tools.count,
            lastTool: tools.last ?? "",
            activeTool: activeTool,
            retryAttempt: live.retry?.attempt ?? 0,
            retryReason: live.retry?.reason ?? ""
        )
        if key == stepsKey {
            return (sortedSteps, statusLabel)
        }
        let sorted = live.sortedSteps
        let semantic = formatToolSummary(steps: sorted, fallbackTools: live.tools, t: t)
        let label: String
        if let retry = live.retry, retry.attempt > 0 {
            let reason = (retry.reason ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if !reason.isEmpty {
                label = t("retryingWithReason", ["attempt": "\(retry.attempt)", "reason": reason])
            } else {
                label = t("retrying", ["attempt": "\(retry.attempt)"])
            }
        } else if !semantic.isEmpty {
            label = semantic
        } else if !activeTool.isEmpty {
            label = t("callingTool", ["tool": activeTool])
        } else {
            label = t("processing", [:])
        }
        stepsKey = key
        sortedSteps = sorted
        statusLabel = label
        return (sorted, label)
    }

    func resolveTimeline(for live: LiveTurn, preSortedSteps: [LiveTurnStep]) -> [LiveTimelineItem] {
        guard let currentStepsKey = stepsKey else {
            return buildLiveTimeline(for: live, preSortedSteps: preSortedSteps)
        }
        let segs = live.segments ?? []
        let lastSeg = segs.last
        let interim = live.interimText ?? ""
        let text = live.text ?? ""
        let tailSource = interim.isEmpty ? text : interim
        let tailFingerprint = Self.computeTailFingerprint(tailSource)
        let segsFingerprint = Self.computeSegmentsFingerprint(segs)
        let segSeq = live.segmentSeq ?? 0
        let interimKind = live.interimKind ?? ""
        let lastSegKind = lastSeg?.kind ?? ""
        let lastSegUtf8Count = lastSeg?.text.utf8.count ?? 0
        let key = TimelineKey(
            stepsKey: currentStepsKey,
            segsCount: segs.count,
            lastSegSeq: lastSeg?.seq ?? 0,
            lastSegKind: lastSegKind,
            lastSegUtf8Count: lastSegUtf8Count,
            segsFingerprint: segsFingerprint,
            segmentSeq: segSeq,
            interimKind: interimKind,
            interimUtf8Count: interim.utf8.count,
            textUtf8Count: text.utf8.count,
            interimFingerprint: tailFingerprint
        )
        if key == timelineKey {
            return timelineItems
        }
        let interimOrder = (live.interimOrder ?? 0) > 0 ? (live.interimOrder ?? 0) : 0
        let sKey = StaticTimelineKey(
            stepsKey: currentStepsKey,
            segsCount: segs.count,
            lastSegSeq: lastSeg?.seq ?? 0,
            lastSegKind: lastSegKind,
            lastSegUtf8Count: lastSegUtf8Count,
            segsFingerprint: segsFingerprint,
            segmentSeq: segSeq,
            interimKind: interimKind,
            interimOrder: interimOrder
        )
        if sKey == staticTimelineKey && lastHasActiveTail && interimOrder == 0 && !timelineItems.isEmpty {
            let trimmedInterim = fastTrimWhitespace(interim)
            let activeText = trimmedInterim.isEmpty ? (segs.isEmpty ? fastTrimWhitespace(text) : "") : trimmedInterim
            let activeUtf8Count = activeText.utf8.count
            let isLikelyNoReply = activeUtf8Count <= 16 && isNoReplyMarker(activeText)
            let mayDupLast = lastSeg != nil && activeUtf8Count == lastSegUtf8Count
            if activeUtf8Count > 0 && activeUtf8Count >= lastActiveTailUtf8Count && !isLikelyNoReply && !mayDupLast {
                let lastIdx = timelineItems.count - 1
                switch timelineItems[lastIdx] {
                case let .prose(id, seq, _, true, createdAt):
                    timelineItems[lastIdx] = .prose(id: id, seq: seq, text: activeText, isStreaming: true, createdAt: createdAt)
                    lastActiveTailUtf8Count = activeUtf8Count
                    timelineKey = key
                    return timelineItems
                case let .thought(id, seq, _, true, createdAt):
                    timelineItems[lastIdx] = .thought(id: id, seq: seq, text: activeText, isStreaming: true, createdAt: createdAt)
                    lastActiveTailUtf8Count = activeUtf8Count
                    timelineKey = key
                    return timelineItems
                default:
                    break
                }
            }
        }
        let items = buildLiveTimeline(for: live, preSortedSteps: preSortedSteps)
        staticTimelineKey = sKey
        timelineKey = key
        timelineItems = items
        if let tail = items.last {
            switch tail {
            case let .prose(_, _, tailText, true, _), let .thought(_, _, tailText, true, _):
                lastHasActiveTail = true
                lastActiveTailUtf8Count = tailText.utf8.count
            default:
                lastHasActiveTail = false
                lastActiveTailUtf8Count = 0
            }
        } else {
            lastHasActiveTail = false
            lastActiveTailUtf8Count = 0
        }
        return items
    }
}

struct LiveTurnCardView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    var botId: String
    var avatarIndex: Int = -1
    var avatar: String? = nil
    var avatarColor: String? = nil
    var inSidebar: Bool = false
    @State private var derivedMemo = LiveTurnDerivedMemo()

    private var channel: BotLiveChannel { hub.botLiveChannel(botId) }
    private var live: LiveTurn? { channel.liveTurn }
    private var activeTool: String { channel.activeTool }

    private var waitingHuman: Bool {
        let snap = hub.cachedAttentionSnapshot()
        return snap.approvalBotIds.contains(botId)
            || snap.questionBotIds.contains(botId)
            || snap.secretBotIds.contains(botId)
    }

    private func isExpanded(for live: LiveTurn) -> Bool {
        hub.expandedLiveTurnIds.contains(hub.liveTurnExpandKey(botId: botId, turnId: live.turnId))
    }

    private func toggleExpanded(for live: LiveTurn) {
        let key = hub.liveTurnExpandKey(botId: botId, turnId: live.turnId)
        if hub.expandedLiveTurnIds.contains(key) {
            hub.expandedLiveTurnIds.remove(key)
        } else {
            hub.expandedLiveTurnIds.insert(key)
        }
    }

    var body: some View {
        if let live {
            let showThinking = ChatDetailVisibility.showThinking(uiMode: hub.resolvedUIMode)
            let (sortedSteps, label) = derivedMemo.resolveStepsAndLabel(for: live, activeTool: activeTool) { k, vars in hub.t(k, vars) }
            let rawTimelineItems = derivedMemo.resolveTimeline(for: live, preSortedSteps: sortedSteps)
            let timelineItems = filterLiveTimelineItems(rawTimelineItems, showThinking: showThinking)
            let expanded = isExpanded(for: live)
            let visibleItems = visibleLiveTimelineItems(from: timelineItems, expanded: expanded)
            let canToggle = !timelineItems.isEmpty
            let mood = pebbleMoodFor(
                tool: (live.lastTool ?? "").isEmpty ? activeTool : live.lastTool,
                interimKind: live.interimKind,
                waiting: waitingHuman
            )
            ChatBubbleRowLayout(
                alignment: .leading,
                maxWidthFraction: ChatThreadMetrics.bubbleMaxWidthFraction(inSidebar: inSidebar, compact: compact, isUser: false),
                maxBubbleWidth: ChatThreadMetrics.bubbleMaxWidthCap(inSidebar: inSidebar)
            ) {
                VStack(alignment: .leading, spacing: 8) {
                    if canToggle {
                        Button {
                            withAnimation(.easeOut(duration: 0.18)) { toggleExpanded(for: live) }
                        } label: {
                            HStack(spacing: 6) {
                                Image(systemName: "chevron.right")
                                    .font(AppFont.font(.caption, weight: .semibold))
                                    .foregroundStyle(p.mute)
                                    .rotationEffect(.degrees(expanded ? 90 : 0))
                                    .fixedSize()
                                    .accessibilityHidden(true)
                                BotAvatar(id: botId, size: 20, index: avatarIndex, avatar: avatar, color: avatarColor, showBusyDot: false, mood: mood)
                                    .fixedSize()
                                Text(label)
                                    .font(AppFont.font(.caption, weight: .medium))
                                    .foregroundStyle(p.text2)
                                    .lineLimit(1)
                                    .truncationMode(.tail)
                                ElapsedTimerLabel(startedDate: live.startedDate, turnId: live.turnId, startedAt: live.startedAt)
                            }
                            .padding(.vertical, 2)
                            .hubCompactPillHitTarget()
                            .accessibilityElement(children: .ignore)
                        }
                        .buttonStyle(PressStyle())
                        .hubMacScrollSafeClick({ withAnimation(.easeOut(duration: 0.18)) { toggleExpanded(for: live) } })
                        .sensoryFeedback(.selection, trigger: expanded)
                        .accessibilityLabel(label)
                        .accessibilityHint(hub.t(expanded ? "agentReplyCollapseHint" : "agentReplyExpandHint"))
                        .accessibilityIdentifier("chat.liveTurn.card")
                    } else {
                        HStack(spacing: 6) {
                            BotAvatar(id: botId, size: 20, index: avatarIndex, avatar: avatar, color: avatarColor, showBusyDot: false, mood: mood)
                                .fixedSize()
                            Text(label)
                                .font(AppFont.font(.caption, weight: .medium))
                                .foregroundStyle(p.text2)
                                .lineLimit(1)
                                .truncationMode(.tail)
                            ElapsedTimerLabel(startedDate: live.startedDate, turnId: live.turnId, startedAt: live.startedAt)
                        }
                        .padding(.vertical, 2)
                        .accessibilityElement(children: .ignore)
                        .accessibilityLabel(label)
                        .accessibilityAddTraits(.isStaticText)
                        .accessibilityIdentifier("chat.liveTurn.card")
                    }

                    if let plan = live.plan, plan.total > 0 {
                        planHeader(plan)
                    }

                    if !visibleItems.isEmpty {
                        VStack(alignment: .leading, spacing: 8) {
                            ForEach(visibleItems) { item in
                                timelineItemView(item, expanded: expanded, turnId: live.turnId)
                                    .id("\(live.turnId)|\(item.id)")
                            }
                        }
                    }
                }
            }
        } else {
            let mood = pebbleMoodFor(tool: activeTool, interimKind: nil, waiting: waitingHuman)
            ChatBubbleRowLayout(
                alignment: .leading,
                maxWidthFraction: ChatThreadMetrics.bubbleMaxWidthFraction(inSidebar: inSidebar, compact: compact, isUser: false),
                maxBubbleWidth: ChatThreadMetrics.bubbleMaxWidthCap(inSidebar: inSidebar)
            ) {
                HStack(spacing: 6) {
                    BotAvatar(id: botId, size: 20, index: avatarIndex, avatar: avatar, color: avatarColor, showBusyDot: false, mood: mood)
                        .fixedSize()
                    Text(activeTool.isEmpty ? hub.t("processing") : hub.t("callingTool", ["tool": activeTool]))
                        .font(AppFont.font(.caption, weight: .medium))
                        .foregroundStyle(p.text2)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .padding(.vertical, 4)
                .accessibilityIdentifier("chat.liveTurn.card")
            }
        }
    }

    @ViewBuilder
    private func timelineItemView(_ item: LiveTimelineItem, expanded: Bool, turnId: String) -> some View {
        switch item {
        case let .thought(_, _, text, isStreaming, _):
            VStack(alignment: .leading, spacing: 4) {
                Text(text)
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.text2)
                    .lineSpacing(3)
                    .lineLimit(expanded ? nil : 3)
                    .truncationMode(.tail)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: .infinity, alignment: .leading)
                if isStreaming {
                    InterimShimmerFooter(text: hub.t("thinking"))
                }
            }
            .padding(.leading, 10)
            .padding(.vertical, 2)
            .overlay(alignment: .leading) {
                RoundedRectangle(cornerRadius: 1, style: .continuous)
                    .fill(p.s2)
                    .frame(width: 2)
            }

        case let .toolBurst(_, chips, _, _, isActive):
            let chipCap = compact ? 2 : 3
            let overflow = (!expanded && chips.count > chipCap) ? (chips.count - chipCap) : 0
            let shownCount = overflow > 0 ? chipCap : chips.count
            if expanded {
                FlowLayout(spacing: 6) {
                    ForEach(0..<shownCount, id: \.self) { idx in
                        LiveToolChipView(chip: chips[idx], maxWidth: 260)
                    }
                    if isActive {
                        ProgressView()
                            .controlSize(platformInlineProgressControlSize)
                            .padding(.leading, 2)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            } else {
                HStack(spacing: 6) {
                    ForEach(0..<shownCount, id: \.self) { idx in
                        LiveToolChipView(chip: chips[idx], maxWidth: compact ? 150 : 180)
                    }
                    if overflow > 0 {
                        Text("+\(overflow)")
                            .font(AppFont.font(.caption, design: .monospaced))
                            .foregroundStyle(p.mute)
                            .fixedSize()
                            .padding(.horizontal, 6)
                            .padding(.vertical, 3)
                            .background(p.s1, in: RoundedRectangle(cornerRadius: 6, style: .continuous))
                    }
                    if isActive {
                        ProgressView()
                            .controlSize(platformInlineProgressControlSize)
                            .padding(.leading, 2)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }

        case let .prose(_, seq, text, isStreaming, _):
            let foldKey = hub.liveProseExpandKey(botId: botId, turnId: turnId, seq: seq)
            LiveProseBubbleView(
                text: text,
                isStreaming: isStreaming,
                inSidebar: inSidebar,
                compact: compact,
                isExpanded: hub.expandedBubbleIds.contains(foldKey),
                onToggleExpand: {
                    withAnimation(reduceMotion ? nil : .easeOut(duration: 0.18)) {
                        if hub.expandedBubbleIds.contains(foldKey) {
                            hub.expandedBubbleIds.remove(foldKey)
                        } else {
                            hub.expandedBubbleIds.insert(foldKey)
                        }
                    }
                }
            )
        }
    }

    @ViewBuilder
    private func planHeader(_ plan: LiveTurnPlan) -> some View {
        HStack(spacing: 5) {
            Image(systemName: "checklist")
                .font(AppFont.font(.caption, weight: .medium))
                .foregroundStyle(p.mute)
                .fixedSize()
                .accessibilityHidden(true)
            Text(hub.t("planProgress", ["done": "\(plan.done)", "total": "\(plan.total)"]))
                .font(AppFont.font(.caption, weight: .semibold))
                .monospacedDigit()
                .foregroundStyle(p.text2)
                .fixedSize()
            if let rawCur = plan.current {
                let cur = fastTrimWhitespace(rawCur)
                if !cur.isEmpty {
                    Text("·").font(AppFont.font(.caption)).foregroundStyle(p.mute).fixedSize()
                    Text(cur)
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .lineLimit(1)
                        .truncationMode(.tail)
                }
            }
        }
    }
}
