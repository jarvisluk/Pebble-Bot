import SwiftUI

struct DepartingInterimSnapshot: Equatable, Identifiable {
    var id: String
    var kind: String
    var text: String
    var plan: LiveTurnPlan?
    var shimmer: String
    var sessionId: String? = nil
    var turn: Int? = nil
    var startedAt: Int64? = nil
}

private struct DisplayedInterimState: Equatable {
    var seq: Int
    var kind: String
    var text: String
    var plan: LiveTurnPlan?
}

private struct DustParticleSpec {
    var nx: CGFloat
    var ny: CGFloat
    var vx: CGFloat
    var vy: CGFloat
    var curlFreq: CGFloat
    var curlAmp: CGFloat
    var curlPhase: CGFloat
    var size: CGFloat
    var delay: Double
    var life: Double
    var alpha0: Double
    var isTextMote: Bool
}

private struct SplitMix64 {
    var state: UInt64

    mutating func next() -> UInt64 {
        state &+= 0x9e3779b97f4a7c15
        var z = state
        z = (z ^ (z >> 30)) &* 0xbf58476d1ce4e5b9
        z = (z ^ (z >> 27)) &* 0x94d049bb133111eb
        return z ^ (z >> 31)
    }

    mutating func nextUnit() -> Double {
        Double(next() & 0x1FFFFFFFFFFFFF) / Double(0x1FFFFFFFFFFFFF)
    }
}

private func buildBubbleDustParticles(seed: UInt64, count: Int = 220) -> [DustParticleSpec] {
    var rng = SplitMix64(state: seed == 0 ? 0x517cc1b727220a95 : seed)
    var specs: [DustParticleSpec] = []
    specs.reserveCapacity(count)

    for idx in 0..<count {
        let lineSlot = CGFloat(idx % 3)
        let nx = CGFloat(0.03 + rng.nextUnit() * 0.92)
        let ny = CGFloat(0.18 + lineSlot * 0.25 + (rng.nextUnit() - 0.5) * 0.14)

        let delay = max(0.0, min(0.46, Double(nx) * 0.36 + (rng.nextUnit() - 0.5) * 0.11 + Double(ny) * 0.04))
        let speed = 16.0 + rng.nextUnit() * 26.0
        let angle = -0.30 - rng.nextUnit() * 0.70
        specs.append(
            DustParticleSpec(
                nx: nx,
                ny: ny,
                vx: CGFloat(cos(angle) * speed + (rng.nextUnit() - 0.3) * 6.0),
                vy: CGFloat(sin(angle) * speed - 3.0 - rng.nextUnit() * 9.0),
                curlFreq: CGFloat(2.2 + rng.nextUnit() * 4.0),
                curlAmp: CGFloat(1.4 + rng.nextUnit() * 3.2),
                curlPhase: CGFloat(rng.nextUnit() * .pi * 2.0),
                size: CGFloat(1.25 + rng.nextUnit() * 1.15),
                delay: delay,
                life: 0.45 + rng.nextUnit() * 0.24,
                alpha0: 0.68 + rng.nextUnit() * 0.26,
                isTextMote: true
            )
        )
    }
    return specs
}

private struct VaporizingInterimBubble<Content: View>: View {
    @Environment(\.palette) private var p
    @Environment(\.colorScheme) private var colorScheme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var vaporizeToken: Int
    var duration: Double = 0.60
    var swapAt: Double = 0.90
    var breathMs: Int = 90
    var collapseOnExit: Bool = false
    var onSwap: () -> Void
    var onFinish: () -> Void
    @ViewBuilder var content: () -> Content

    @State private var startedAt: Date? = nil
    @State private var particles: [DustParticleSpec] = []
    @State private var didSwap = false
    @State private var inBreath = false

    var body: some View {
        Group {
            if let startedAt, !reduceMotion {
                if inBreath {
                    content().opacity(0)
                } else {
                    TimelineView(.animation(minimumInterval: 1.0 / 60.0)) { timeline in
                        let elapsed = timeline.date.timeIntervalSince(startedAt)
                        let progress = max(0.0, min(1.0, elapsed / duration))
                        vaporFrame(progress: progress)
                    }
                }
            } else if startedAt != nil {
                content()
                    .opacity(didSwap ? 0 : 1)
                    .animation(.easeOut(duration: 0.16), value: didSwap)
            } else {
                content()
            }
        }
        .task(id: vaporizeToken) {
            guard vaporizeToken > 0 else { return }
            let seed = UInt64(bitPattern: Int64(vaporizeToken)) &* 0x9e3779b97f4a7c15
            await runVaporize(seed: seed)
        }
        .onDisappear {
            if startedAt != nil {
                let needSwap = !didSwap
                startedAt = nil
                didSwap = false
                inBreath = false
                if needSwap { onSwap() }
                onFinish()
            }
        }
    }

    @ViewBuilder
    private func vaporFrame(progress: Double) -> some View {
        let front = min(1.18, (progress / 0.44) * 1.18)
        let stopClear = max(0.0, min(1.0, front - 0.20))
        let stopSolid = max(stopClear, min(1.0, front))

        content()
            .opacity(progress < 0.48 ? 1.0 : 0.0)
            .mask {
                LinearGradient(
                    stops: [
                        .init(color: .clear, location: stopClear),
                        .init(color: .black, location: stopSolid),
                    ],
                    startPoint: .leading,
                    endPoint: .trailing
                )
            }
            .overlay(alignment: .topLeading) {
                Canvas { context, size in
                    let w = size.width
                    let h = size.height
                    guard w > 4, h > 4 else { return }
                    let textColor = p.text2

                    for pt in particles {
                        let local = (progress - pt.delay) / pt.life
                        guard local > 0, local < 1 else { continue }
                        let ease = 1.0 - pow(1.0 - local, 2.0)
                        let swirl = sin(CGFloat(local) * pt.curlFreq + pt.curlPhase) * pt.curlAmp * CGFloat(local)
                        let x = pt.nx * w + pt.vx * CGFloat(ease) + swirl * 0.5
                        let y = pt.ny * h + pt.vy * CGFloat(ease) + swirl * 0.35
                        guard x >= 0, x <= w else { continue }
                        let alpha = pt.alpha0 * (1.0 - local * local)
                        let sz = pt.size * CGFloat(1.0 - local * 0.4)
                        let rect = CGRect(x: x, y: y, width: sz, height: sz)
                        context.fill(Path(rect), with: .color(textColor.opacity(alpha)))
                    }
                }
                .padding(.vertical, -16)
                .allowsHitTesting(false)
            }
    }

    @MainActor
    private func runVaporize(seed: UInt64) async {
        didSwap = false
        inBreath = false
        if reduceMotion {
            startedAt = Date()
            await Task.yield()
            guard !Task.isCancelled else { return }
            didSwap = true
            try? await Task.sleep(for: .milliseconds(165))
            guard !Task.isCancelled, startedAt != nil else { return }
            startedAt = nil
            didSwap = false
            onSwap()
            onFinish()
            return
        }

        particles = buildBubbleDustParticles(seed: seed)
        startedAt = Date()
        let swapMs = Int((duration * swapAt * 1000.0).rounded())
        try? await Task.sleep(for: .milliseconds(swapMs))
        guard !Task.isCancelled, startedAt != nil else { return }
        if breathMs > 0 {
            inBreath = true
            try? await Task.sleep(for: .milliseconds(breathMs))
            guard !Task.isCancelled, startedAt != nil else { return }
        }
        didSwap = true
        inBreath = false
        startedAt = nil
        onSwap()
        onFinish()
    }
}

private struct SettleRevealModifier: ViewModifier {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    var trigger: Int
    var delay: Double = 0
    @State private var revealed = false

    func body(content: Content) -> some View {
        content
            .opacity(reduceMotion || revealed ? 1 : 0)
            .offset(y: reduceMotion || revealed ? 0 : 6)
            .task(id: trigger) {
                if reduceMotion {
                    revealed = true
                    return
                }
                revealed = false
                await Task.yield()
                guard !Task.isCancelled else { return }
                withAnimation(.timingCurve(0.22, 1.0, 0.36, 1.0, duration: 0.44).delay(delay)) {
                    revealed = true
                }
            }
    }
}

/// Subtle sweeping shimmer footer for the interim bubble, paused when window is hidden or reduce-motion is enabled.
private struct InterimShimmerFooter: View {
    @Environment(\.palette) private var p
    @Environment(\.hubWindowVisible) private var windowVisible
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    var text: String

    @State private var pulse = false

    var body: some View {
        let active = windowVisible && !reduceMotion
        Text(text)
            .font(AppFont.font(.caption))
            .foregroundStyle(p.mute)
            .lineLimit(1)
            .truncationMode(.tail)
            .opacity(active ? (pulse ? 0.42 : 0.96) : 0.82)
            .animation(active ? .easeInOut(duration: 1.1).repeatForever(autoreverses: true) : nil, value: pulse)
            .task(id: active) {
                pulse = active
            }
    }
}

private struct InterimBubbleContentView: View {
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    var hub: HubStore
    var kind: String
    var text: String
    var plan: LiveTurnPlan?
    var shimmer: String
    var inSidebar: Bool
    var revealToken: Int = 0

    private var thoughtLines: [String] {
        text.trimmingCharacters(in: .whitespacesAndNewlines)
            .split(separator: "\n", omittingEmptySubsequences: true)
            .map { String($0).trimmingCharacters(in: .whitespaces) }
            .filter { !$0.isEmpty }
    }

    var body: some View {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        let isProse = kind == "prose" && !trimmed.isEmpty

        if isProse {
            let radius: CGFloat = inSidebar ? 16 : 20
            let fill = inSidebar ? p.s1 : p.card
            VStack(alignment: .leading, spacing: 6) {
                if let plan, plan.total > 0 {
                    planHeader(plan)
                }
                MarkdownText(text: trimmed, isStreaming: true)
                    .frame(maxWidth: .infinity, alignment: .leading)
                InterimShimmerFooter(text: shimmer)
            }
            .padding(.horizontal, inSidebar ? 12 : (compact ? 14 : 16))
            .padding(.vertical, inSidebar ? 9 : 10)
            .background(fill, in: RoundedRectangle(cornerRadius: radius, style: .continuous))
            .modifier(SettleRevealModifier(trigger: revealToken, delay: 0))
        } else {
            let lines = thoughtLines
            let baseOffset = (plan?.total ?? 0) > 0 ? 1 : 0
            VStack(alignment: .leading, spacing: 5) {
                if let plan, plan.total > 0 {
                    planHeader(plan)
                        .modifier(SettleRevealModifier(trigger: revealToken, delay: 0))
                }
                ForEach(Array(lines.prefix(3).enumerated()), id: \.offset) { idx, line in
                    Text(line)
                        .font(AppFont.font(.body))
                        .foregroundStyle(p.text2)
                        .lineSpacing(3)
                        .lineLimit(3)
                        .truncationMode(.tail)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .modifier(SettleRevealModifier(trigger: revealToken, delay: Double(idx + baseOffset) * 0.085))
                }
                InterimShimmerFooter(text: shimmer)
                    .modifier(SettleRevealModifier(trigger: revealToken, delay: Double(min(lines.count, 3) + baseOffset) * 0.085))
            }
            .padding(.vertical, 2)
        }
    }

    @ViewBuilder
    private func planHeader(_ plan: LiveTurnPlan) -> some View {
        HStack(spacing: 5) {
            Image(systemName: "checklist")
                .font(AppFont.font(.caption, weight: .medium))
                .foregroundStyle(p.mute)
                .fixedSize()
            Text(hub.t("planProgress", ["done": "\(plan.done)", "total": "\(plan.total)"]))
                .font(AppFont.font(.caption, weight: .semibold))
                .monospacedDigit()
                .foregroundStyle(p.text2)
                .fixedSize()
            if let cur = plan.current?.trimmingCharacters(in: .whitespacesAndNewlines), !cur.isEmpty {
                Text("·")
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                    .fixedSize()
                Text(cur)
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                    .lineLimit(1)
                    .truncationMode(.tail)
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

    var body: some View {
        Group {
            let t = text
            if !t.isEmpty {
                Text("·")
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                    .fixedSize()
                Text(t)
                    .font(AppFont.font(.caption))
                    .monospacedDigit()
                    .foregroundStyle(p.mute)
                    .fixedSize()
            }
        }
        .task(id: "\(turnId)|\(startedAt ?? 0)|\(windowVisible)") {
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

struct LiveTurnCardView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact

    var botId: String
    var avatarIndex: Int = -1
    var avatar: String? = nil
    var avatarColor: String? = nil
    var inSidebar: Bool = false

    @State private var displayed = DisplayedInterimState(seq: 0, kind: "", text: "", plan: nil)
    @State private var vaporizeToken = 0
    @State private var revealToken = 0
    @State private var isVaporizing = false

    private var channel: BotLiveChannel { hub.botLiveChannel(botId) }
    private var live: LiveTurn? { channel.liveTurn }
    private var activeTool: String { channel.activeTool }
    private var waitingHuman: Bool {
        hub.approvals.contains { $0.botId == botId }
            || hub.questions.contains { $0.botId == botId }
            || hub.secrets.contains { $0.botId == botId }
    }

    private func toolChips(for live: LiveTurn) -> [String] {
        aggregateToolChips(steps: live.sortedSteps, fallbackTools: live.tools)
    }

    private func pillLabel(for live: LiveTurn) -> String {
        let chips = toolChips(for: live)
        let semantic = formatToolSummary(chips) { k, vars in hub.t(k, vars) }
        if !semantic.isEmpty { return semantic }
        if !activeTool.isEmpty {
            return hub.t("callingTool", ["tool": activeTool])
        }
        return hub.t("processing")
    }

    private var shimmerLabel: String {
        if !activeTool.isEmpty {
            return hub.t("callingTool", ["tool": activeTool])
        }
        return hub.t("thinking")
    }

    private func isExpanded(for live: LiveTurn) -> Bool {
        let key = live.turnId.isEmpty ? "bot:\(botId)" : live.turnId
        return hub.expandedLiveTurnIds.contains(key)
    }

    private func toggleExpanded(for live: LiveTurn) {
        let key = live.turnId.isEmpty ? "bot:\(botId)" : live.turnId
        if hub.expandedLiveTurnIds.contains(key) {
            hub.expandedLiveTurnIds.remove(key)
        } else {
            hub.expandedLiveTurnIds.insert(key)
        }
    }

    private func latestInterimState(from live: LiveTurn) -> DisplayedInterimState {
        DisplayedInterimState(
            seq: live.segmentSeq ?? 0,
            kind: live.interimKind ?? "",
            text: (live.interimText ?? "").trimmingCharacters(in: .whitespacesAndNewlines),
            plan: live.plan
        )
    }

    private func syncDisplayedInterim(for live: LiveTurn) {
        let incoming = latestInterimState(from: live)
        guard !isVaporizing else { return }
        if incoming.seq > displayed.seq && !displayed.text.isEmpty {
            isVaporizing = true
            vaporizeToken += 1
            return
        }
        if incoming != displayed {
            displayed = incoming
        }
    }

    var body: some View {
        if let live {
            let expanded = isExpanded(for: live)
            let chips = toolChips(for: live)
            let label = pillLabel(for: live)
            let liveText = (live.text ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            let drawerSegments = buildDrawerSegments(for: live)
            let showInterim = !displayed.text.isEmpty || (displayed.plan?.total ?? 0) > 0
            let mood = pebbleMoodFor(
                tool: (live.lastTool ?? "").isEmpty ? activeTool : live.lastTool,
                interimKind: displayed.kind.isEmpty ? live.interimKind : displayed.kind,
                waiting: waitingHuman
            )

            ChatBubbleRowLayout(
                alignment: .leading,
                maxWidthFraction: ChatThreadMetrics.bubbleMaxWidthFraction(inSidebar: inSidebar, compact: compact, isUser: false),
                maxBubbleWidth: ChatThreadMetrics.bubbleMaxWidthCap(inSidebar: inSidebar)
            ) {
                VStack(alignment: .leading, spacing: 6) {
                    Button {
                        withAnimation(.easeOut(duration: 0.18)) {
                            toggleExpanded(for: live)
                        }
                    } label: {
                        HStack(spacing: 6) {
                            Image(systemName: "chevron.right")
                                .font(AppFont.font(.caption, weight: .semibold))
                                .foregroundStyle(p.mute)
                                .rotationEffect(.degrees(expanded ? 90 : 0))
                                .fixedSize()
                            BotAvatar(
                                id: botId,
                                size: 20,
                                index: avatarIndex,
                                avatar: avatar,
                                color: avatarColor,
                                showBusyDot: false,
                                mood: mood
                            )
                            .fixedSize()
                            Text(label)
                                .font(AppFont.font(.caption, weight: .medium))
                                .foregroundStyle(p.text2)
                                .lineLimit(1)
                                .truncationMode(.tail)
                            ElapsedTimerLabel(
                                startedDate: live.startedDate,
                                turnId: live.turnId,
                                startedAt: live.startedAt
                            )
                        }
                        .padding(.vertical, 4)
                        .hubCompactPillHitTarget()
                    }
                    .buttonStyle(PressStyle())
                    .sensoryFeedback(.selection, trigger: expanded)
                    .accessibilityLabel(label)
                    .accessibilityValue(expanded ? hub.t("agentReplyCollapseHint") : hub.t("agentReplyExpandHint"))
                    .accessibilityHint(hub.t(expanded ? "agentReplyCollapseHint" : "agentReplyExpandHint"))
                    .accessibilityIdentifier("chat.liveTurn.card")

                    if expanded {
                        VStack(alignment: .leading, spacing: 6) {
                            if !chips.isEmpty {
                                VStack(alignment: .leading, spacing: 3) {
                                    ForEach(Array(chips.enumerated()), id: \.offset) { _, chip in
                                        Text(chip)
                                            .font(AppFont.font(.caption, design: .monospaced))
                                            .foregroundStyle(p.text2)
                                            .lineLimit(1)
                                            .truncationMode(.tail)
                                            .frame(maxWidth: .infinity, alignment: .leading)
                                    }
                                }
                            }
                            if !drawerSegments.isEmpty {
                                VStack(alignment: .leading, spacing: 5) {
                                    ForEach(drawerSegments) { seg in
                                        HStack(alignment: .firstTextBaseline, spacing: 8) {
                                            if let ts = seg.createdDate {
                                                Text(formatShortTime(ts))
                                                    .font(AppFont.font(.caption, design: .monospaced))
                                                    .monospacedDigit()
                                                    .foregroundStyle(p.mute)
                                                    .fixedSize()
                                            }
                                            let tag = seg.kind == "thought" ? hub.t("worklogThoughtTag") : hub.t("worklogProseTag")
                                            Text("\(tag) · \(seg.text)")
                                                .font(AppFont.font(.caption))
                                                .foregroundStyle(p.text2)
                                                .fixedSize(horizontal: false, vertical: true)
                                                .frame(maxWidth: .infinity, alignment: .leading)
                                        }
                                    }
                                }
                            } else if !liveText.isEmpty {
                                MarkdownText(text: liveText, isStreaming: true)
                            } else if chips.isEmpty {
                                Text(hub.t("thinking"))
                                    .font(AppFont.font(.caption))
                                    .foregroundStyle(p.mute)
                            }
                        }
                        .padding(.leading, 12)
                        .padding(.vertical, 4)
                        .overlay(alignment: .leading) {
                            Rectangle()
                                .fill(p.s2)
                                .frame(width: 2)
                        }
                        .padding(.leading, 6)
                        .transition(.opacity)
                    }

                    if showInterim {
                        VaporizingInterimBubble(
                            vaporizeToken: vaporizeToken,
                            onSwap: {
                                if let latest = hub.botLiveChannel(botId).liveTurn {
                                    displayed = latestInterimState(from: latest)
                                    revealToken += 1
                                }
                            },
                            onFinish: {
                                isVaporizing = false
                                if let latest = hub.botLiveChannel(botId).liveTurn {
                                    let target = latestInterimState(from: latest)
                                    if target != displayed {
                                        displayed = target
                                    }
                                }
                            }
                        ) {
                            InterimBubbleContentView(
                                hub: hub,
                                kind: displayed.kind,
                                text: displayed.text,
                                plan: displayed.plan,
                                shimmer: shimmerLabel,
                                inSidebar: inSidebar,
                                revealToken: revealToken
                            )
                        }
                        .transition(.opacity)
                    }
                }
            }
            .onAppear {
                displayed = latestInterimState(from: live)
            }
            .onChange(of: botId) { _, _ in
                isVaporizing = false
                if let latest = hub.botLiveChannel(botId).liveTurn {
                    displayed = latestInterimState(from: latest)
                } else {
                    displayed = DisplayedInterimState(seq: 0, kind: "", text: "", plan: nil)
                }
            }
            .onChange(of: live.turnId) { _, _ in
                isVaporizing = false
                displayed = latestInterimState(from: live)
            }
            .onChange(of: live.segmentSeq) { _, _ in
                syncDisplayedInterim(for: live)
            }
            .onChange(of: live.interimText) { _, _ in
                syncDisplayedInterim(for: live)
            }
            .onChange(of: live.plan) { _, _ in
                syncDisplayedInterim(for: live)
            }
        } else {
            let mood = pebbleMoodFor(tool: activeTool, interimKind: nil, waiting: waitingHuman)
            ChatBubbleRowLayout(
                alignment: .leading,
                maxWidthFraction: ChatThreadMetrics.bubbleMaxWidthFraction(inSidebar: inSidebar, compact: compact, isUser: false),
                maxBubbleWidth: ChatThreadMetrics.bubbleMaxWidthCap(inSidebar: inSidebar)
            ) {
                HStack(spacing: 6) {
                    BotAvatar(
                        id: botId,
                        size: 20,
                        index: avatarIndex,
                        avatar: avatar,
                        color: avatarColor,
                        showBusyDot: false,
                        mood: mood
                    )
                    .fixedSize()
                    Text(activeTool.isEmpty ? hub.t("processing") : hub.t("callingTool", ["tool": activeTool]))
                        .font(AppFont.font(.caption, weight: .medium))
                        .foregroundStyle(p.text2)
                        .lineLimit(1)
                        .truncationMode(.tail)
                }
                .padding(.vertical, 4)
                .accessibilityIdentifier("chat.liveTurn.card")
            }
        }
    }

    private func buildDrawerSegments(for live: LiveTurn) -> [LiveTurnSegment] {
        var items = live.sortedSegments
        let active = (live.interimText ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let kind = (live.interimKind ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !active.isEmpty && !kind.isEmpty && items.last?.text != active {
            items.append(
                LiveTurnSegment(
                    seq: max(live.segmentSeq ?? 1, (items.last?.seq ?? 0) + 1),
                    kind: kind,
                    text: active,
                    createdAt: live.startedAt
                )
            )
        }
        return items
    }
}

/// One-shot 600ms dust vaporize view played when a live turn settles into its final reply.
struct DepartingInterimVaporView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.hubCompact) private var compact
    var snapshot: DepartingInterimSnapshot
    var inSidebar: Bool = false
    var onSwap: () -> Void
    var onDone: () -> Void

    @State private var token = 0

    var body: some View {
        ChatBubbleRowLayout(
            alignment: .leading,
            maxWidthFraction: ChatThreadMetrics.bubbleMaxWidthFraction(inSidebar: inSidebar, compact: compact, isUser: false),
            maxBubbleWidth: ChatThreadMetrics.bubbleMaxWidthCap(inSidebar: inSidebar)
        ) {
            VaporizingInterimBubble(
                vaporizeToken: token,
                collapseOnExit: true,
                onSwap: onSwap,
                onFinish: onDone
            ) {
                InterimBubbleContentView(
                    hub: hub,
                    kind: snapshot.kind,
                    text: snapshot.text,
                    plan: snapshot.plan,
                    shimmer: snapshot.shimmer,
                    inSidebar: inSidebar
                )
            }
        }
        .onAppear {
            if token == 0 { token = 1 }
        }
    }
}
