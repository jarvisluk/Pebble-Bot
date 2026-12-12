import SwiftUI

struct DepartingInterimSnapshot: Equatable, Identifiable {
    var id: String
    var kind: String
    var text: String
    var plan: LiveTurnPlan?
    var shimmer: String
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

private func buildBubbleDustParticles(seed: UInt64, count: Int = 280) -> [DustParticleSpec] {
    var rng = SplitMix64(state: seed == 0 ? 0x517cc1b727220a95 : seed)
    var specs: [DustParticleSpec] = []
    specs.reserveCapacity(count)

    let textCount = Int(Double(count) * 0.65)
    for idx in 0..<count {
        let isText = idx < textCount
        let nx: CGFloat
        let ny: CGFloat
        if isText {
            let lineSlot = CGFloat(idx % 3)
            nx = CGFloat(0.05 + rng.nextUnit() * 0.88)
            ny = CGFloat(0.20 + lineSlot * 0.24 + (rng.nextUnit() - 0.5) * 0.14)
        } else {
            nx = CGFloat(0.02 + rng.nextUnit() * 0.96)
            ny = CGFloat(0.05 + rng.nextUnit() * 0.90)
        }

        let delay = max(0.0, min(0.46, Double(nx) * 0.36 + (rng.nextUnit() - 0.5) * 0.11 + Double(ny) * 0.04))
        let speed = (isText ? 16.0 : 12.0) + rng.nextUnit() * (isText ? 26.0 : 20.0)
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
                size: CGFloat((isText ? 1.3 : 1.5) + rng.nextUnit() * 1.2),
                delay: delay,
                life: 0.45 + rng.nextUnit() * 0.24,
                alpha0: isText ? (0.68 + rng.nextUnit() * 0.26) : (0.38 + rng.nextUnit() * 0.22),
                isTextMote: isText
            )
        )
    }
    return specs
}

/// Renders a 600ms Telegram-style whole-bubble dust vaporization pass over a bubble.
/// Zero idle timer cost: only runs a TimelineView during the active 600ms window.
private struct VaporizingInterimBubble<Content: View>: View {
    @Environment(\.palette) private var p
    @Environment(\.colorScheme) private var colorScheme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var vaporizeToken: Int
    var duration: Double = 0.60
    var collapseOnExit: Bool = false
    var onSwap: () -> Void
    var onFinish: () -> Void
    @ViewBuilder var content: () -> Content

    @State private var startedAt: Date? = nil
    @State private var particles: [DustParticleSpec] = []
    @State private var didSwap = false
    @State private var measuredHeight: CGFloat = 0

    var body: some View {
        Group {
            if let startedAt, !reduceMotion {
                TimelineView(.animation(minimumInterval: 1.0 / 60.0)) { timeline in
                    let elapsed = timeline.date.timeIntervalSince(startedAt)
                    let progress = max(0.0, min(1.0, elapsed / duration))
                    vaporFrame(progress: progress)
                }
            } else if startedAt != nil {
                content()
                    .opacity(didSwap ? 0 : 1)
                    .animation(.easeOut(duration: 0.16), value: didSwap)
            } else {
                content()
                    .background(
                        GeometryReader { geo in
                            Color.clear
                                .onAppear {
                                    if geo.size.height > 0 { measuredHeight = geo.size.height }
                                }
                                .onChange(of: geo.size.height) { _, h in
                                    if h > 0 { measuredHeight = h }
                                }
                        }
                    )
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
        let collapseT = collapseOnExit ? max(0.0, min(1.0, (progress - 0.50) / 0.50)) : 0.0
        let collapseEase = collapseT * collapseT * (3.0 - 2.0 * collapseT)
        let targetHeight: CGFloat? = (collapseOnExit && measuredHeight > 0 && collapseT > 0)
            ? max(0, measuredHeight * CGFloat(1.0 - collapseEase))
            : nil

        let maskedBubble = content()
            .background(
                GeometryReader { geo in
                    Color.clear
                        .onAppear {
                            if measuredHeight == 0, geo.size.height > 0 {
                                measuredHeight = geo.size.height
                            }
                        }
                }
            )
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

        Group {
            if let targetHeight {
                maskedBubble
                    .frame(height: targetHeight, alignment: .top)
                    .clipped()
            } else {
                maskedBubble
            }
        }
        .overlay(alignment: .topLeading) {
            Canvas { context, size in
                let w = size.width
                let h = size.height
                guard w > 4, h > 4 else { return }
                let textColor = p.text2
                let surfaceColor = p.s3

                for pt in particles {
                    let local = (progress - pt.delay) / pt.life
                    guard local > 0, local < 1 else { continue }
                    let ease = 1.0 - pow(1.0 - local, 2.0)
                    let swirl = sin(CGFloat(local) * pt.curlFreq + pt.curlPhase) * pt.curlAmp * CGFloat(local)
                    let x = pt.nx * w + pt.vx * CGFloat(ease) + swirl * 0.5
                    let y = pt.ny * h + pt.vy * CGFloat(ease) + swirl * 0.35
                    let alpha = pt.alpha0 * (1.0 - local * local)
                    let sz = pt.size * CGFloat(1.0 - local * 0.4)
                    let rect = CGRect(x: x, y: y, width: sz, height: sz)
                    let base = pt.isTextMote ? textColor : surfaceColor
                    context.fill(Path(rect), with: .color(base.opacity(alpha)))
                }
            }
            .frame(height: measuredHeight > 0 ? measuredHeight : nil)
            .padding(.top, -20)
            .padding(.bottom, -20)
            .padding(.leading, -12)
            .padding(.trailing, -48)
            .allowsHitTesting(false)
        }
    }

    @MainActor
    private func runVaporize(seed: UInt64) async {
        didSwap = false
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
        let swapMs = Int((duration * 0.78 * 1000.0).rounded())
        let finishMs = Int((duration * 1000.0).rounded())
        try? await Task.sleep(for: .milliseconds(swapMs))
        guard !Task.isCancelled, startedAt != nil else { return }
        didSwap = true
        onSwap()
        let rem = max(0, finishMs - swapMs)
        try? await Task.sleep(for: .milliseconds(rem))
        guard !Task.isCancelled else { return }
        startedAt = nil
        didSwap = false
        onFinish()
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
        Text(text)
            .font(AppFont.font(.caption))
            .foregroundStyle(p.mute)
            .opacity(reduceMotion || !windowVisible ? 0.82 : (pulse ? 0.42 : 0.96))
            .lineLimit(1)
            .truncationMode(.tail)
            .task(id: "\(windowVisible)|\(reduceMotion)") {
                guard windowVisible, !reduceMotion else {
                    pulse = false
                    return
                }
                withAnimation(.easeInOut(duration: 1.1).repeatForever(autoreverses: true)) {
                    pulse = true
                }
            }
    }
}

private struct LivePulseDot: View {
    @Environment(\.palette) private var p
    @Environment(\.hubWindowVisible) private var windowVisible
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @ScaledMetric(relativeTo: .caption) private var dotSize: CGFloat = 7
    @State private var dim = false

    var body: some View {
        let d = min(dotSize, 12)
        Circle()
            .fill(p.busy)
            .frame(width: d, height: d)
            .accessibilityHidden(true)
            .opacity(reduceMotion || !windowVisible ? 1 : (dim ? 0.35 : 1))
            .scaleEffect(reduceMotion || !windowVisible ? 1 : (dim ? 0.85 : 1))
            .task(id: "\(windowVisible)|\(reduceMotion)") {
                guard windowVisible, !reduceMotion else {
                    dim = false
                    return
                }
                withAnimation(.easeInOut(duration: 0.75).repeatForever(autoreverses: true)) {
                    dim = true
                }
            }
    }
}

private struct InterimBubbleContentView: View {
    @Environment(\.palette) private var p
    var hub: HubStore
    var kind: String
    var text: String
    var plan: LiveTurnPlan?
    var shimmer: String
    var inSidebar: Bool

    var body: some View {
        let radius: CGFloat = inSidebar ? 16 : 20
        let fill = inSidebar ? p.s1 : p.card

        VStack(alignment: .leading, spacing: 6) {
            if let plan, plan.total > 0 {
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
            if !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                Text(text)
                    .font(AppFont.font(.body))
                    .foregroundStyle(kind == "prose" ? p.text : p.text2)
                    .lineSpacing(3)
                    .lineLimit(3)
                    .truncationMode(.tail)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            InterimShimmerFooter(text: shimmer)
        }
        .padding(.horizontal, inSidebar ? 12 : 16)
        .padding(.vertical, inSidebar ? 9 : 10)
        .background(fill, in: RoundedRectangle(cornerRadius: radius, style: .continuous))
    }
}

/// Unified live-turn pill + expandable drawer + stay-readable interim bubble with 600ms dust vaporize.
struct LiveTurnCardView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubWindowVisible) private var windowVisible

    var botId: String
    var avatarIndex: Int = -1
    var avatar: String? = nil
    var avatarColor: String? = nil
    var inSidebar: Bool = false

    @State private var tick = Date()
    @State private var displayed = DisplayedInterimState(seq: 0, kind: "", text: "", plan: nil)
    @State private var vaporizeToken = 0
    @State private var isVaporizing = false

    private var live: LiveTurn? { hub.liveTurns[botId] }

    private var activeTool: String {
        let fromLive = (live?.lastTool ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !fromLive.isEmpty { return fromLive }
        return (hub.tools[botId] ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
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

    private func elapsedText(for live: LiveTurn) -> String {
        guard let started = live.startedDate else { return "" }
        let elapsed = max(0, tick.timeIntervalSince(started) * 1000)
        return elapsed >= 1000 ? formatDurationMs(elapsed) : ""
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
        let surface = inSidebar ? p.s2 : p.s1
        let radius: CGFloat = inSidebar ? 16 : 20

        if let live {
            let expanded = isExpanded(for: live)
            let chips = toolChips(for: live)
            let label = pillLabel(for: live)
            let elapsed = elapsedText(for: live)
            let liveText = (live.text ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            let drawerSegments = buildDrawerSegments(for: live)
            let showInterim = !displayed.text.isEmpty || (displayed.plan?.total ?? 0) > 0

            ChatBubbleRowLayout(
                alignment: .leading,
                maxWidthFraction: ChatThreadMetrics.bubbleMaxWidthFraction(inSidebar: inSidebar),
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
                            LivePulseDot()
                                .fixedSize()
                            Text(label)
                                .font(AppFont.font(.caption, weight: .medium))
                                .foregroundStyle(p.text2)
                                .lineLimit(1)
                                .truncationMode(.tail)
                            if !elapsed.isEmpty {
                                Text("·")
                                    .font(AppFont.font(.caption))
                                    .foregroundStyle(p.mute)
                                    .fixedSize()
                                Text(elapsed)
                                    .font(AppFont.font(.caption))
                                    .monospacedDigit()
                                    .foregroundStyle(p.mute)
                                    .fixedSize()
                            }
                        }
                        .padding(.horizontal, 10)
                        .padding(.vertical, 6)
                        .frame(minHeight: 34)
                        .background(surface, in: Capsule())
                        .hubCompactPillHitTarget()
                    }
                    .buttonStyle(PressStyle())
                    .sensoryFeedback(.selection, trigger: expanded)
                    .accessibilityLabel("\(label)\(elapsed.isEmpty ? "" : ", \(elapsed)")")
                    .accessibilityValue(expanded ? hub.t("agentReplyCollapseHint") : hub.t("agentReplyExpandHint"))
                    .accessibilityHint(hub.t(expanded ? "agentReplyCollapseHint" : "agentReplyExpandHint"))
                    .accessibilityIdentifier("chat.liveTurn.card")

                    if expanded {
                        VStack(alignment: .leading, spacing: 8) {
                            if !chips.isEmpty {
                                FlowLayout(spacing: 6) {
                                    ForEach(Array(chips.enumerated()), id: \.offset) { _, chip in
                                        Text(chip)
                                            .font(AppFont.font(.caption, design: .monospaced))
                                            .foregroundStyle(p.text2)
                                            .lineLimit(1)
                                            .truncationMode(.middle)
                                            .padding(.horizontal, 8)
                                            .padding(.vertical, 3)
                                            .background(inSidebar ? p.s1 : p.card, in: Capsule())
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
                                MarkdownText(text: liveText)
                            } else if chips.isEmpty {
                                Text(hub.t("thinking"))
                                    .font(AppFont.font(.caption))
                                    .foregroundStyle(p.mute)
                            }
                        }
                        .padding(.horizontal, 13)
                        .padding(.vertical, 9)
                        .background(surface, in: RoundedRectangle(cornerRadius: radius, style: .continuous))
                        .clipShape(RoundedRectangle(cornerRadius: radius, style: .continuous))
                        .transition(.opacity)
                    }

                    if showInterim {
                        VaporizingInterimBubble(
                            vaporizeToken: vaporizeToken,
                            onSwap: {
                                if let latest = hub.liveTurns[botId] {
                                    displayed = latestInterimState(from: latest)
                                }
                            },
                            onFinish: {
                                isVaporizing = false
                                if let latest = hub.liveTurns[botId] {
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
                                inSidebar: inSidebar
                            )
                        }
                        .transition(.opacity)
                    }
                }
            }
            .onAppear {
                displayed = latestInterimState(from: live)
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
            .task(id: "\(live.turnId)|\(live.startedAt ?? 0)|\(windowVisible)") {
                guard windowVisible, live.startedAt != nil else { return }
                tick = Date()
                while !Task.isCancelled {
                    try? await Task.sleep(for: .seconds(1))
                    if Task.isCancelled || hub.liveTurns[botId] == nil { break }
                    tick = Date()
                }
            }
        } else {
            ChatBubbleRowLayout(
                alignment: .leading,
                maxWidthFraction: ChatThreadMetrics.bubbleMaxWidthFraction(inSidebar: inSidebar),
                maxBubbleWidth: ChatThreadMetrics.bubbleMaxWidthCap(inSidebar: inSidebar)
            ) {
                HStack(spacing: 6) {
                    LivePulseDot()
                        .fixedSize()
                    Text(activeTool.isEmpty ? hub.t("processing") : hub.t("callingTool", ["tool": activeTool]))
                        .font(AppFont.font(.caption, weight: .medium))
                        .foregroundStyle(p.text2)
                        .lineLimit(1)
                        .truncationMode(.tail)
                }
                .padding(.horizontal, 10)
                .padding(.vertical, 5)
                .frame(minHeight: 34)
                .background(surface, in: Capsule())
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
    var snapshot: DepartingInterimSnapshot
    var inSidebar: Bool = false
    var onSwap: () -> Void
    var onDone: () -> Void

    @State private var token = 0

    var body: some View {
        ChatBubbleRowLayout(
            alignment: .leading,
            maxWidthFraction: ChatThreadMetrics.bubbleMaxWidthFraction(inSidebar: inSidebar),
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
