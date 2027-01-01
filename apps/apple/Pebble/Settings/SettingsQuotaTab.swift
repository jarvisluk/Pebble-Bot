import SwiftUI

private struct QuotaBucketAnalytics {
    let rem: Double
    let used: Double
    let elapsedFrac: Double
    let cycleStart: Date
    let windowSec: Double
    let willExhaustEarly: Bool
    let depleteFrac: Double
    let depleteEtaText: String
    let apiProjectedUsd: Double
    let points: [QuotaChartPoint]
}

private struct QuotaChartSample {
    let frac: Double
    let valuePct: Double
    let uniformPct: Double
    let isProjected: Bool
    let date: Date
}

private func sampleQuotaAnalytics(_ a: QuotaBucketAnalytics, at rawFrac: Double) -> QuotaChartSample {
    let f = max(0, min(1, rawFrac))
    let uniformPct = max(0, min(100, (1 - f) * 100))
    let date = a.cycleStart.addingTimeInterval(f * a.windowSec)
    if f <= a.elapsedFrac + 0.0001 {
        let pts = a.points
        var value = a.rem
        if let first = pts.first, let last = pts.last {
            if f <= first.x {
                value = first.y
            } else if f >= last.x {
                value = last.y
            } else {
                for i in 1..<pts.count {
                    let prev = pts[i - 1]
                    let cur = pts[i]
                    if f <= cur.x {
                        let span = cur.x - prev.x
                        let t = span > 0.00001 ? (f - prev.x) / span : 0
                        value = prev.y + (cur.y - prev.y) * t
                        break
                    }
                }
            }
        }
        return QuotaChartSample(frac: f, valuePct: max(0, min(100, value)), uniformPct: uniformPct, isProjected: false, date: date)
    }
    let last = a.points.last ?? QuotaChartPoint(x: a.elapsedFrac, y: a.rem)
    let projEndX = a.depleteFrac
    let projEndY = a.willExhaustEarly ? 0 : max(0, 100.0 - (a.used / max(0.02, a.elapsedFrac)))
    let value: Double
    if a.willExhaustEarly && f >= projEndX {
        value = 0
    } else if projEndX > last.x + 0.0001 {
        let t = max(0, min(1, (f - last.x) / (projEndX - last.x)))
        value = last.y + (projEndY - last.y) * t
    } else {
        value = last.y
    }
    return QuotaChartSample(frac: f, valuePct: max(0, min(100, value)), uniformPct: uniformPct, isProjected: true, date: date)
}

private struct QuotaBurnChartView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    let analytics: QuotaBucketAnalytics
    let lineColor: Color
    let inkColor: Color
    let formatDate: (Date) -> String
    @State private var hoverFrac: Double? = nil

    private let plotPadL: CGFloat = 36
    private let plotPadR: CGFloat = 8
    private let plotPadT: CGFloat = 8
    private let plotPadB: CGFloat = 8
    private let chartHeight: CGFloat = 136

    private func fracFromLocation(x: CGFloat, width: CGFloat) -> Double {
        let plotW = max(1, width - plotPadL - plotPadR)
        return max(0, min(1, Double((x - plotPadL) / plotW)))
    }

    var body: some View {
        let a = analytics
        let sample = hoverFrac.map { sampleQuotaAnalytics(a, at: $0) }
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 10) {
                HStack(spacing: 5) {
                    Capsule().fill(lineColor).frame(width: 12, height: 2)
                    Text(hub.t("quotaChartActual"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .lineLimit(1)
                }
                HStack(spacing: 5) {
                    Canvas { ctx, size in
                        var path = Path()
                        path.move(to: CGPoint(x: 0, y: size.height / 2))
                        path.addLine(to: CGPoint(x: size.width, y: size.height / 2))
                        ctx.stroke(path, with: .color(p.mute), style: StrokeStyle(lineWidth: 1.4, dash: [3, 2]))
                    }
                    .frame(width: 12, height: 4)
                    Text(hub.t("quotaChartUniform"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .lineLimit(1)
                }
                Spacer(minLength: 4)
                if let s = sample {
                    let pctInt = Int(s.valuePct.rounded())
                    let paceInt = Int(s.uniformPct.rounded())
                    let valText = s.isProjected
                        ? hub.t("quotaChartEstPct", ["pct": pctInt])
                        : "\(pctInt)%"
                    Text("\(formatDate(s.date)) · \(valText) · \(hub.t("quotaChartPacePct", ["pct": paceInt]))")
                        .font(AppFont.font(.caption, weight: .semibold, design: .monospaced))
                        .foregroundStyle(s.isProjected && a.willExhaustEarly ? p.quotaWarnInk : inkColor)
                        .lineLimit(1)
                        .truncationMode(.head)
                } else {
                    Text(hub.t("quotaChartHoverHint"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .lineLimit(1)
                }
            }

            GeometryReader { geo in
                let size = geo.size
                let plotW = max(1, size.width - plotPadL - plotPadR)
                let plotH = max(1, size.height - plotPadT - plotPadB)
                ZStack(alignment: .topLeading) {
                    Canvas { ctx, canvasSize in
                        let w = max(1, canvasSize.width - plotPadL - plotPadR)
                        let h = max(1, canvasSize.height - plotPadT - plotPadB)
                        func ptX(_ f: Double) -> CGFloat { plotPadL + CGFloat(max(0, min(1, f))) * w }
                        func ptY(_ pct: Double) -> CGFloat { plotPadT + CGFloat(1.0 - max(0, min(100, pct)) / 100.0) * h }

                        for level in [100.0, 50.0] {
                            var grid = Path()
                            grid.move(to: CGPoint(x: plotPadL, y: ptY(level)))
                            grid.addLine(to: CGPoint(x: canvasSize.width - plotPadR, y: ptY(level)))
                            ctx.stroke(grid, with: .color(p.s2), style: StrokeStyle(lineWidth: 1, dash: [2, 3]))
                        }
                        var axis = Path()
                        axis.move(to: CGPoint(x: plotPadL, y: ptY(0)))
                        axis.addLine(to: CGPoint(x: canvasSize.width - plotPadR, y: ptY(0)))
                        ctx.stroke(axis, with: .color(p.s2), lineWidth: 1)

                        var nowLine = Path()
                        nowLine.move(to: CGPoint(x: ptX(a.elapsedFrac), y: ptY(100)))
                        nowLine.addLine(to: CGPoint(x: ptX(a.elapsedFrac), y: ptY(0)))
                        ctx.stroke(nowLine, with: .color(p.s3.opacity(0.65)), style: StrokeStyle(lineWidth: 1, dash: [2, 3]))

                        var uniformPath = Path()
                        uniformPath.move(to: CGPoint(x: ptX(0), y: ptY(100)))
                        uniformPath.addLine(to: CGPoint(x: ptX(1), y: ptY(0)))
                        ctx.stroke(uniformPath, with: .color(p.mute.opacity(0.75)), style: StrokeStyle(lineWidth: 1.3, dash: [4, 3]))

                        if let first = a.points.first, let last = a.points.last {
                            var line = Path()
                            line.move(to: CGPoint(x: ptX(first.x), y: ptY(first.y)))
                            for pt in a.points.dropFirst() {
                                line.addLine(to: CGPoint(x: ptX(pt.x), y: ptY(pt.y)))
                            }
                            var area = line
                            area.addLine(to: CGPoint(x: ptX(last.x), y: ptY(0)))
                            area.addLine(to: CGPoint(x: ptX(0), y: ptY(0)))
                            area.closeSubpath()
                            ctx.fill(area, with: .color(lineColor.opacity(0.14)))
                            ctx.stroke(line, with: .color(lineColor), style: StrokeStyle(lineWidth: 2, lineCap: .round, lineJoin: .round))

                            if a.rem > 0.5 && a.elapsedFrac < 0.99 {
                                let projEndX = ptX(a.depleteFrac)
                                let projEndY = a.willExhaustEarly
                                    ? ptY(0)
                                    : ptY(max(0, 100.0 - (a.used / max(0.02, a.elapsedFrac))))
                                var proj = Path()
                                proj.move(to: CGPoint(x: ptX(last.x), y: ptY(last.y)))
                                proj.addLine(to: CGPoint(x: projEndX, y: projEndY))
                                let projColor = a.willExhaustEarly ? p.quotaWarn : lineColor
                                ctx.stroke(proj, with: .color(projColor.opacity(0.85)), style: StrokeStyle(lineWidth: 1.5, dash: [3, 3]))
                                if a.willExhaustEarly {
                                    let dotRect = CGRect(x: projEndX - 3, y: projEndY - 3, width: 6, height: 6)
                                    ctx.fill(Path(ellipseIn: dotRect), with: .color(p.quotaWarn))
                                }
                            }

                            let curRect = CGRect(x: ptX(last.x) - 3.5, y: ptY(last.y) - 3.5, width: 7, height: 7)
                            ctx.fill(Path(ellipseIn: curRect), with: .color(lineColor))
                        }

                        if let s = sample {
                            let sx = ptX(s.frac)
                            let sy = ptY(s.valuePct)
                            let uy = ptY(s.uniformPct)
                            var crosshair = Path()
                            crosshair.move(to: CGPoint(x: sx, y: plotPadT))
                            crosshair.addLine(to: CGPoint(x: sx, y: canvasSize.height - plotPadB))
                            ctx.stroke(crosshair, with: .color(p.text2.opacity(0.5)), style: StrokeStyle(lineWidth: 1, dash: [3, 2]))

                            let paceDot = CGRect(x: sx - 2.6, y: uy - 2.6, width: 5.2, height: 5.2)
                            ctx.fill(Path(ellipseIn: paceDot), with: .color(p.mute))

                            let ringColor = (s.isProjected && a.willExhaustEarly) ? p.quotaWarn : lineColor
                            let halo = CGRect(x: sx - 6, y: sy - 6, width: 12, height: 12)
                            ctx.fill(Path(ellipseIn: halo), with: .color(ringColor.opacity(0.24)))
                            let dot = CGRect(x: sx - 3.6, y: sy - 3.6, width: 7.2, height: 7.2)
                            ctx.fill(Path(ellipseIn: dot), with: .color(ringColor))
                        }
                    }

                    VStack(alignment: .trailing, spacing: 0) {
                        Text("100%")
                            .font(AppFont.font(.caption, design: .monospaced))
                            .foregroundStyle(p.mute)
                            .offset(y: -4)
                        Spacer(minLength: 0)
                        Text("50%")
                            .font(AppFont.font(.caption, design: .monospaced))
                            .foregroundStyle(p.mute)
                        Spacer(minLength: 0)
                        Text("0%")
                            .font(AppFont.font(.caption, design: .monospaced))
                            .foregroundStyle(p.mute)
                            .offset(y: 4)
                    }
                    .frame(width: plotPadL - 6, height: plotH, alignment: .trailing)
                    .padding(.top, plotPadT)
                    .allowsHitTesting(false)
                }
                .contentShape(Rectangle())
                .onContinuousHover(coordinateSpace: .local) { phase in
                    switch phase {
                    case .active(let loc):
                        hoverFrac = fracFromLocation(x: loc.x, width: size.width)
                    case .ended:
                        hoverFrac = nil
                    }
                }
                .simultaneousGesture(
                    DragGesture(minimumDistance: 0, coordinateSpace: .local)
                        .onChanged { value in
                            if abs(value.translation.width) >= abs(value.translation.height) * 0.8 || hoverFrac != nil {
                                hoverFrac = fracFromLocation(x: value.location.x, width: size.width)
                            }
                        }
                        .onEnded { _ in
                            hoverFrac = nil
                        }
                )
            }
            .frame(height: chartHeight)

            GeometryReader { tickGeo in
                let labelFrac = max(0.12, min(0.88, a.elapsedFrac))
                ZStack(alignment: .leading) {
                    HStack {
                        Text(hub.t("quotaChartStart"))
                            .font(AppFont.font(.caption, design: .monospaced))
                            .foregroundStyle(p.mute)
                        Spacer()
                        Text(hub.t("quotaChartReset"))
                            .font(AppFont.font(.caption, design: .monospaced))
                            .foregroundStyle(p.mute)
                    }
                    Text(hub.t("quotaChartNow"))
                        .font(AppFont.font(.caption, design: .monospaced))
                        .foregroundStyle(p.mute)
                        .position(x: tickGeo.size.width * CGFloat(labelFrac), y: tickGeo.size.height / 2)
                }
            }
            .frame(height: 16)
            .padding(.leading, plotPadL)
            .padding(.trailing, plotPadR)
        }
        .padding(.top, 8)
    }
}

private let quotaMaskAlphabet: [Character] = Array("abcdefghjkmnpqrstuvwxyz23456789")

private func scrambleQuotaAccount(_ raw: String, salt: UInt64) -> String {
    var state = salt ^ 0x9e3779b97f4a7c15
    for byte in raw.utf8 {
        state = (state ^ UInt64(byte)) &* 0x100000001b3
    }
    var out = ""
    out.reserveCapacity(raw.count)
    for ch in raw {
        if ch == "@" || ch == "." || ch.isWhitespace {
            out.append(ch)
            continue
        }
        state = state &* 6364136223846793005 &+ 1442695040888963407
        let lower = Character(ch.lowercased())
        var idx = Int((state >> 33) % UInt64(quotaMaskAlphabet.count))
        if quotaMaskAlphabet[idx] == lower {
            idx = (idx + 1) % quotaMaskAlphabet.count
        }
        out.append(quotaMaskAlphabet[idx])
    }
    return out
}

private struct QuotaAccountLabelView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    let raw: String
    let hideAccounts: Bool
    let maskSalt: UInt64
    var middleTruncate: Bool = false

    var body: some View {
        let display = hideAccounts ? scrambleQuotaAccount(raw, salt: maskSalt) : raw
        let base = Text(display)
            .font(AppFont.font(.caption, design: .monospaced))
            .foregroundStyle(p.mute)
            .lineLimit(1)
            .truncationMode(middleTruncate ? .middle : .tail)
        if hideAccounts {
            base
                .blur(radius: 4.5)
                .opacity(0.78)
                .allowsHitTesting(false)
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(hub.t("quotaAccountHidden"))
        } else {
            base
        }
    }
}

private struct QuotaSemanticStatusView: View {
    let text: String
    let color: Color

    var body: some View {
        HStack(spacing: 5) {
            Circle()
                .fill(color)
                .frame(width: 6, height: 6)
            Text(text)
                .font(AppFont.font(.caption, weight: .semibold))
                .foregroundStyle(color)
                .lineLimit(1)
        }
        .fixedSize(horizontal: true, vertical: false)
    }
}

private struct QuotaAccountCardView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    let card: QuotaAccountCard
    let hideAccounts: Bool
    let maskSalt: UInt64
    @Binding var pinnedBuckets: Set<String>

    private static let resetTimeFormatter: DateFormatter = {
        let df = DateFormatter()
        df.dateFormat = "MMM d HH:mm"
        return df
    }()

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            headerView

            ForEach(Array(card.groups.enumerated()), id: \.element.stableId) { gIdx, group in
                if gIdx > 0 {
                    Divider()
                }
                VStack(alignment: .leading, spacing: 10) {
                    if card.groups.count > 1 || !(group.description ?? "").isEmpty {
                        VStack(alignment: .leading, spacing: 2) {
                            Text(group.name)
                                .font(AppFont.font(.secondary, weight: .semibold))
                                .foregroundStyle(p.text)
                            if let desc = group.description, !desc.isEmpty {
                                Text(desc)
                                    .font(AppFont.font(.caption))
                                    .foregroundStyle(p.mute)
                            }
                        }
                    }
                    ForEach(group.buckets) { bucket in
                        let key = "\(card.id):\(group.stableId):\(bucket.id)"
                        quotaBucketView(
                            bucket,
                            key: key,
                            harnessId: card.harnessId,
                            plan: card.plan,
                            groupName: group.name
                        )
                    }
                }
                .padding(.vertical, 2)
            }

            if let credits = card.credits {
                Divider()
                LabeledContent(hub.t("quotaCreditsLabel")) {
                    Text(formatCredits(credits))
                        .font(AppFont.font(.secondary, weight: .semibold, design: .monospaced))
                        .foregroundStyle(p.text)
                        .pebbleNumericTransition()
                }
            }

            if !card.partialIssues.isEmpty {
                Divider()
                VStack(alignment: .leading, spacing: 4) {
                    ForEach(card.partialIssues) { issue in
                        partialIssueRow(issue)
                    }
                }
            }
        }
        .padding(.vertical, 4)
        .opacity(card.allOffline ? 0.62 : 1.0)
    }

    private var headerView: some View {
        VStack(alignment: .leading, spacing: 3) {
            HStack(alignment: .firstTextBaseline, spacing: 6) {
                Text(card.label.isEmpty ? card.harnessId : card.label)
                    .font(AppFont.font(.cardTitle, weight: .semibold))
                    .foregroundStyle(p.text)
                    .lineLimit(1)
                if let plan = card.plan?.trimmingCharacters(in: .whitespacesAndNewlines), !plan.isEmpty {
                    Text(plan.uppercased())
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(p.mute)
                        .lineLimit(1)
                        .fixedSize(horizontal: true, vertical: false)
                }
                Spacer(minLength: 4)
                if card.allOffline {
                    QuotaSemanticStatusView(
                        text: hub.t("quotaHostOffline", ["host": card.offlineHostNames.joined(separator: ", ")]),
                        color: p.mute
                    )
                    .layoutPriority(1)
                } else if card.partialIssues.isEmpty {
                    QuotaSemanticStatusView(text: hub.t("quotaStatusReady"), color: p.sageInk)
                        .layoutPriority(1)
                } else {
                    QuotaSemanticStatusView(text: hub.t("quotaIssueCount", ["count": card.partialIssues.count]), color: p.busyInk)
                        .layoutPriority(1)
                }
            }

            let hasDisplayAcct = !(card.displayAccount ?? "").isEmpty
            let hasUnaliasedHost = !(card.unaliasedHostName ?? "").isEmpty
            let hasMultiHosts = card.sourceHosts.count > 1
            if hasDisplayAcct || hasUnaliasedHost || hasMultiHosts {
                HStack(alignment: .firstTextBaseline, spacing: 6) {
                    if let acct = card.displayAccount, !acct.isEmpty {
                        QuotaAccountLabelView(
                            raw: acct,
                            hideAccounts: hideAccounts,
                            maskSalt: maskSalt,
                            middleTruncate: true
                        )
                    } else if let hostName = card.unaliasedHostName, !hostName.isEmpty {
                        Text(hostName)
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                            .lineLimit(1)
                    }
                    if hasMultiHosts {
                        if hasDisplayAcct || hasUnaliasedHost {
                            Text("·")
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.mute)
                        }
                        Text(hub.t("quotaSharedDevices", ["count": card.sourceHosts.count]))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                            .lineLimit(1)
                            .fixedSize(horizontal: true, vertical: false)
                            .help(card.sourceHosts.map(\.peerName).joined(separator: ", "))
                    }
                    Spacer(minLength: 0)
                }
            }
        }
    }

    @ViewBuilder
    private func partialIssueRow(_ issue: QuotaAccountPartialIssue) -> some View {
        let isLogin = issue.status == "needs_login"
        let dotColor = isLogin ? p.busyInk : p.danger
        let statusText = isLogin ? hub.t("quotaStatusNeedsLogin") : hub.t("quotaStatusError")
        let detail: String = {
            if !isLogin, let err = issue.error, !err.isEmpty {
                return "\(statusText) · \(err)"
            }
            return statusText
        }()
        HStack(alignment: .firstTextBaseline, spacing: 6) {
            Circle()
                .fill(dotColor)
                .frame(width: 5, height: 5)
            Text("\(issue.peerName) · \(detail)")
                .font(AppFont.font(.caption))
                .foregroundStyle(isLogin ? p.text2 : p.danger)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    @ViewBuilder
    private func quotaBucketView(
        _ b: QuotaBucket,
        key: String,
        harnessId: String,
        plan: String?,
        groupName: String
    ) -> some View {
        let disabled = b.disabled == true
        let rem = max(0, min(100, Int((b.remainingPercent ?? 0).rounded())))
        let tintColor: Color = disabled ? p.mute : (rem <= 10 ? p.quotaLowInk : (rem <= 30 ? p.quotaWarnInk : p.quotaOkInk))
        let barTint: Color = disabled ? p.s3 : (rem <= 10 ? p.quotaLow : (rem <= 30 ? p.quotaWarn : p.quotaOk))
        let analytics = computeAnalytics(b, harnessId: harnessId, plan: plan, groupName: groupName)
        let isChartOpen = analytics != nil && pinnedBuckets.contains(key)

        VStack(alignment: .leading, spacing: 5) {
            VStack(alignment: .leading, spacing: 5) {
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    Text(b.label)
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.text2)
                        .fixedSize(horizontal: false, vertical: true)
                    Spacer(minLength: 4)
                    Text(disabled ? hub.t("quotaDisabled") : hub.t("quotaRemaining", ["pct": rem]))
                        .font(AppFont.font(.secondary, weight: .semibold, design: .monospaced))
                        .foregroundStyle(tintColor)
                        .lineLimit(1)
                        .fixedSize(horizontal: true, vertical: false)
                        .layoutPriority(1)
                        .pebbleNumericTransition()
                    if analytics != nil {
                        Image(systemName: "chevron.right")
                            .font(AppFont.font(.caption, weight: .semibold))
                            .foregroundStyle(p.mute)
                            .rotationEffect(.degrees(isChartOpen ? 90 : 0))
                    }
                }
                GeometryReader { geo in
                    ZStack(alignment: .leading) {
                        Capsule()
                            .fill(p.s2)
                            .frame(height: 6)
                        Capsule()
                            .fill(barTint)
                            .frame(width: max(0, geo.size.width * (disabled ? 0 : CGFloat(rem) / 100.0)), height: 6)
                            .animation(PebbleMotion.resolved(PebbleMotion.view, reduceMotion: reduceMotion), value: rem)
                    }
                }
                .frame(height: 6)

                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    if let resetText = formatResetTime(b.resetAt), !resetText.isEmpty {
                        Text(hub.t("quotaResetAt", ["time": resetText]))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                    }
                    Spacer(minLength: 4)
                    if let a = analytics {
                        Text("\(a.depleteEtaText) · \(hub.t("quotaApiEstimate", ["amount": formatUsd(a.apiProjectedUsd)]))")
                            .font(AppFont.font(.caption, design: .monospaced))
                            .foregroundStyle(p.text2)
                            .lineLimit(1)
                    }
                }
            }
            .contentShape(Rectangle())
            .onTapGesture {
                guard analytics != nil else { return }
                PebbleMotion.withMotion(PebbleMotion.panel, reduceMotion: reduceMotion) {
                    if pinnedBuckets.contains(key) {
                        pinnedBuckets.remove(key)
                    } else {
                        pinnedBuckets.insert(key)
                    }
                }
            }

            if let a = analytics, isChartOpen {
                QuotaBurnChartView(
                    analytics: a,
                    lineColor: barTint,
                    inkColor: tintColor,
                    formatDate: { Self.resetTimeFormatter.string(from: $0) }
                )
                .clipped()
                .transition(.opacity)
            }
        }
        .clipped()
    }

    private func computeAnalytics(
        _ b: QuotaBucket,
        harnessId: String,
        plan: String?,
        groupName: String
    ) -> QuotaBucketAnalytics? {
        guard b.disabled != true, let rawRem = b.remainingPercent else { return nil }
        let rem = max(0, min(100, rawRem))
        let used = max(0, min(100, 100 - rem))
        let winMins = inferWindowMinutes(b)
        let windowSec = Double(winMins) * 60.0
        let now = Date()
        let curve = computeQuotaCycleCurve(
            history: b.history,
            rem: rem,
            resetAt: b.resetAt.flatMap(parseISO),
            windowSec: windowSec,
            now: now
        )
        let cycleStart = curve.cycleStart
        let elapsedSec = curve.elapsedSec
        let elapsedFrac = curve.elapsedFrac
        let remainingCycleSec = curve.remainingCycleSec
        let pts = curve.points

        var willExhaustEarly = false
        var depleteFrac = 1.0
        var depleteEtaText = hub.t("quotaChartAmple")

        if rem <= 0.5 {
            willExhaustEarly = true
            depleteFrac = elapsedFrac
            depleteEtaText = hub.t("quotaChartDepleted")
        } else if used >= 1.0 {
            let projDepleteSec = (rem / used) * elapsedSec
            let totalBurnFrac = elapsedFrac + projDepleteSec / windowSec
            if projDepleteSec < remainingCycleSec {
                willExhaustEarly = true
                depleteFrac = max(elapsedFrac, min(1.0, totalBurnFrac))
                depleteEtaText = hub.t("quotaChartDepleteIn", ["time": formatDurationMinutes(projDepleteSec / 60.0)])
            } else {
                depleteFrac = 1.0
                depleteEtaText = hub.t("quotaChartLastsCycle")
            }
        }

        let refUsd = estimateWindowApiRefUsd(harnessId: harnessId, plan: plan, groupName: groupName, windowMinutes: winMins)
        let apiUsedUsd = refUsd * (used / 100.0)
        let apiProjectedUsd = (used >= 1.0 && elapsedFrac >= 0.02)
            ? min(refUsd * 4.0, apiUsedUsd / elapsedFrac)
            : apiUsedUsd

        return QuotaBucketAnalytics(
            rem: rem,
            used: used,
            elapsedFrac: elapsedFrac,
            cycleStart: cycleStart,
            windowSec: windowSec,
            willExhaustEarly: willExhaustEarly,
            depleteFrac: depleteFrac,
            depleteEtaText: depleteEtaText,
            apiProjectedUsd: apiProjectedUsd,
            points: pts
        )
    }

    private func inferWindowMinutes(_ b: QuotaBucket) -> Int {
        if let m = b.windowMinutes, m > 0 { return m }
        let w = (b.window ?? "").lowercased().trimmingCharacters(in: .whitespacesAndNewlines)
        let l = b.label.lowercased()
        if w == "5h" || w == "5_hour" || l.contains("5-hour") || l.contains("five hour") { return 300 }
        if w == "weekly" || w == "7d" || l.contains("weekly") || l.contains("7-day") { return 10080 }
        if w == "monthly" || w == "30d" || l.contains("monthly") { return 43200 }
        if w == "daily" || w == "24h" || l.contains("daily") { return 1440 }
        return 10080
    }

    private func estimateWindowApiRefUsd(harnessId: String, plan: String?, groupName: String, windowMinutes: Int) -> Double {
        let hid = harnessId.lowercased()
        let pl = (plan ?? "").lowercased()
        let gn = groupName.lowercased()
        if hid == "codex" {
            let monthly: Double = pl.contains("pro") ? 300 : (pl.contains("free") ? 15 : 60)
            if windowMinutes >= 40000 { return monthly }
            if windowMinutes >= 9000 { return monthly * 0.25 }
            return max(3, monthly * 0.06)
        }
        if hid == "agy" {
            let isClaudeOrGpt = gn.contains("claude") || gn.contains("gpt")
            if windowMinutes >= 9000 { return isClaudeOrGpt ? 80 : 60 }
            return isClaudeOrGpt ? 20 : 15
        }
        if hid == "claude" {
            return windowMinutes >= 9000 ? 75 : 18
        }
        if windowMinutes >= 40000 { return 100 }
        if windowMinutes >= 9000 { return 50 }
        return 12
    }

    private func formatUsd(_ v: Double) -> String {
        if v >= 10 { return String(format: "$%.0f", v) }
        return String(format: "$%.1f", v)
    }

    private func formatDurationMinutes(_ rawMins: Double) -> String {
        let mins = max(1, Int(rawMins.rounded()))
        if mins < 60 { return hub.t("quotaRelMin", ["m": mins]) }
        if mins < 1440 {
            let h = mins / 60
            let m = mins % 60
            return m > 0 ? hub.t("quotaRelHourMin", ["h": h, "m": m]) : hub.t("quotaRelHour", ["h": h])
        }
        let d = mins / 1440
        let h = (mins % 1440) / 60
        return h > 0 ? hub.t("quotaRelDayHour", ["d": d, "h": h]) : hub.t("quotaRelDay", ["d": d])
    }

    private func formatCredits(_ c: QuotaCreditBalance) -> String {
        if c.unlimited == true { return hub.t("quotaUnlimited") }
        let cur = (c.currency?.isEmpty == false) ? "\(c.currency!) " : ""
        if let used = c.used, let limit = c.limit {
            return String(format: "%@%.2f / %.2f", cur, used, limit)
        }
        if let bal = c.balance {
            return String(format: "%@%.2f", cur, bal)
        }
        return c.displayValue ?? "—"
    }

    private func formatResetTime(_ iso: String?) -> String? {
        guard let iso, let dt = parseISO(iso) else { return nil }
        let diffSec = dt.timeIntervalSinceNow
        let rel = diffSec > 0 ? formatDurationMinutes(diffSec / 60.0) : ""
        let formatted = Self.resetTimeFormatter.string(from: dt)
        return rel.isEmpty ? formatted : "\(rel) · \(formatted)"
    }
}

private struct QuotaCollapsedIssuesView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    let issues: [QuotaCollapsedIssue]
    let hideAccounts: Bool
    let maskSalt: UInt64
    @Binding var isExpanded: Bool

    var body: some View {
        let hasHardError = issues.contains { $0.kind != .needsLogin }
        DisclosureGroup(isExpanded: Binding(
            get: { isExpanded },
            set: { next in
                PebbleMotion.withMotion(PebbleMotion.panel, reduceMotion: reduceMotion) {
                    isExpanded = next
                }
            }
        )) {
            ForEach(Array(issues.enumerated()), id: \.element.id) { idx, issue in
                if idx > 0 {
                    Divider()
                }
                collapsedIssueRow(issue)
            }
        } label: {
            HStack(spacing: 8) {
                Image(systemName: "exclamationmark.triangle")
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(hasHardError ? p.danger : p.busyInk)
                Text(collapsedIssuesTitle)
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.text2)
                    .lineLimit(1)
                Spacer(minLength: 4)
            }
            .padding(.vertical, 2)
        }
    }

    @ViewBuilder
    private func collapsedIssueRow(_ issue: QuotaCollapsedIssue) -> some View {
        let tone = collapsedIssueTone(issue)
        VStack(alignment: .leading, spacing: 3) {
            HStack(alignment: .firstTextBaseline, spacing: 6) {
                Text(issue.peerName)
                    .font(AppFont.font(.secondary, weight: .medium))
                    .foregroundStyle(p.text)
                    .lineLimit(1)
                if let hLabel = issue.harnessLabel, !hLabel.isEmpty {
                    Text("· \(hLabel)")
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.text2)
                        .lineLimit(1)
                }
                if let acct = issue.account, !acct.isEmpty {
                    QuotaAccountLabelView(
                        raw: acct,
                        hideAccounts: hideAccounts,
                        maskSalt: maskSalt,
                        middleTruncate: true
                    )
                }
                Spacer(minLength: 4)
                QuotaSemanticStatusView(text: tone.label, color: tone.color)
                    .layoutPriority(1)
            }
            if let err = issue.error, !err.isEmpty {
                Text(err)
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.danger)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(.vertical, 2)
    }

    private var collapsedIssuesTitle: String {
        if issues.allSatisfy({ $0.kind == .needsLogin }) {
            let uniqueHosts = Set(issues.map { $0.peerId.lowercased() }).count
            return hub.t("quotaCollapsedNeedsLogin", ["count": max(1, uniqueHosts)])
        }
        return hub.t("quotaCollapsedIssues", ["count": issues.count])
    }

    private func collapsedIssueTone(_ issue: QuotaCollapsedIssue) -> (label: String, color: Color) {
        switch issue.kind {
        case .needsLogin:
            return (hub.t("quotaStatusNeedsLogin"), p.busyInk)
        case .nodeError, .engineError:
            return (hub.t("quotaStatusError"), p.danger)
        }
    }
}

struct SettingsQuotaTab: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    @Binding var error: String

    @State private var byNode: [String: HarnessQuotasResp] = [:]
    @State private var nodeErrors: [String: String] = [:]
    @State private var alertAccountAliases: [String: String] = [:]
    @State private var alertsAliasesLoaded = false
    @State private var issuesExpanded = false
    @State private var pinnedBuckets: Set<String> = []
    @AppStorage("pebble.quota.hideAccounts") private var hideAccounts = false
    @State private var maskSalt: UInt64 = UInt64.random(in: 1...UInt64.max)
    @State private var hydratedCache = false
    @State private var loading = false
    @State private var refreshing = false

    private static let updatedAtFormatter: DateFormatter = {
        let df = DateFormatter()
        df.timeStyle = .medium
        df.dateStyle = .none
        return df
    }()

    private var machines: [QuotaMachineTarget] {
        var list: [QuotaMachineTarget] = []
        var seen: Set<String> = []
        func appendTarget(id rawId: String, name rawName: String?, offline: Bool) {
            let trimmedId = rawId.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmedId.isEmpty else { return }
            let key = trimmedId.lowercased()
            if seen.contains(key) {
                if !offline, let idx = list.firstIndex(where: { $0.peerId.lowercased() == key && $0.offline }) {
                    list[idx] = QuotaMachineTarget(peerId: list[idx].peerId, name: list[idx].name, offline: false)
                }
                return
            }
            seen.insert(key)
            let cleanName = (rawName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            let fallbackName = (byNode[trimmedId]?.peerName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            let title = !cleanName.isEmpty ? cleanName : (!fallbackName.isEmpty ? fallbackName : trimmedId)
            list.append(QuotaMachineTarget(peerId: trimmedId, name: title, offline: offline))
        }
        // Pass 1: online machines first.
        for peer in hub.clusterStatus?.peers ?? [] where peer.online && peer.isClientDevice != true && peer.scheduleMode != "client_only" {
            appendTarget(id: peer.id, name: peer.name, offline: false)
        }
        for host in hub.clusterStatus?.hosts ?? [] where host.online && host.priorityTier != "client_only" {
            appendTarget(id: host.hostId, name: host.name, offline: false)
        }
        for node in hub.nodes where node.connected == true {
            appendTarget(id: node.id, name: node.name, offline: false)
        }
        let selfId = (hub.serverInfo?.hostId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !selfId.isEmpty && !seen.contains(selfId.lowercased()) {
            let selfName: String = {
                if let h = hub.clusterStatus?.hosts.first(where: { $0.hostId.caseInsensitiveCompare(selfId) == .orderedSame })?.name.trimmingCharacters(in: .whitespacesAndNewlines), !h.isEmpty { return h }
                if let p = hub.clusterStatus?.peers?.first(where: { $0.id.caseInsensitiveCompare(selfId) == .orderedSame })?.name.trimmingCharacters(in: .whitespacesAndNewlines), !p.isEmpty { return p }
                if let n = hub.nodes.first(where: { $0.id.caseInsensitiveCompare(selfId) == .orderedSame })?.name?.trimmingCharacters(in: .whitespacesAndNewlines), !n.isEmpty { return n }
                if let pn = byNode[selfId]?.peerName?.trimmingCharacters(in: .whitespacesAndNewlines), !pn.isEmpty { return pn }
                let resolved = hub.selfDeviceDisplayName
                return resolved.isEmpty ? selfId : resolved
            }()
            appendTarget(id: selfId, name: selfName, offline: false)
        }
        // Pass 2: offline hosts/peers so accounts bound to offline hosts remain visible (greyed out).
        for peer in hub.clusterStatus?.peers ?? [] where !peer.online && peer.isClientDevice != true && peer.scheduleMode != "client_only" {
            appendTarget(id: peer.id, name: peer.name, offline: true)
        }
        for host in hub.clusterStatus?.hosts ?? [] where !host.online && host.priorityTier != "client_only" {
            appendTarget(id: host.hostId, name: host.name, offline: true)
        }
        for node in hub.nodes where node.connected != true {
            appendTarget(id: node.id, name: node.name, offline: true)
        }
        return list.sorted { $0.name.localizedCaseInsensitiveCompare($1.name) == .orderedAscending }
    }

    var body: some View {
        let currentMachines = machines
        let aggregation = aggregateQuotaAccounts(
            machines: currentMachines,
            byNode: byNode,
            nodeErrors: nodeErrors,
            accountAliases: alertsAliasesLoaded ? alertAccountAliases : nil
        )
        let currentSignature = currentMachines.map { "\($0.peerId):\($0.offline ? "0" : "1")" }.joined(separator: ",")
        let updatedText = aggregation.latestFetchedAt.map { Self.updatedAtFormatter.string(from: $0) }

        Section {
            VStack(alignment: .leading, spacing: 8) {
                Text(hub.t("quotaIntro"))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.text2)
                    .fixedSize(horizontal: false, vertical: true)
                if dynamicTypeSize.isAccessibilitySize {
                    VStack(alignment: .leading, spacing: 8) {
                        quotaOverviewMeta(updatedText: updatedText)
                        quotaOverviewActions
                    }
                } else {
                    HStack(alignment: .center, spacing: 10) {
                        quotaOverviewMeta(updatedText: updatedText)
                        quotaOverviewActions
                    }
                }
            }
        }
        .onAppear {
            if !hydratedCache {
                byNode = hub.cachedHarnessQuotas()
                hydratedCache = true
            }
        }
        .task(id: currentSignature) {
            if !hydratedCache {
                byNode = hub.cachedHarnessQuotas()
                hydratedCache = true
            }
            if hub.isConnected && hub.clusterStatus == nil {
                _ = try? await hub.fetchClusterStatus()
            }
            await loadAll(fresh: false)
        }

        SettingsQuotaAlertsSection(
            aliasTargets: aggregation.aliasTargets,
            onAliasesChanged: { aliases in
                alertAccountAliases = aliases
                alertsAliasesLoaded = true
            }
        )

        if loading && !aggregation.hasAnyResponse && aggregation.collapsedIssues.isEmpty {
            Section {
                HStack(spacing: 10) {
                    ProgressView().controlSize(platformInlineProgressControlSize)
                    Text(hub.t("quotaLoading"))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.mute)
                }
                .frame(maxWidth: .infinity, alignment: .center)
                .padding(.vertical, 8)
            }
        } else if !loading && aggregation.allLoadedEmpty {
            Section {
                VStack(spacing: 10) {
                    Text(hub.t("quotaEmpty"))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.mute)
                        .multilineTextAlignment(.center)
                    Button {
                        let selfId = (hub.serverInfo?.hostId ?? hub.clusterStatus?.selfHostId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                        router.openDeviceHost(selfId.isEmpty ? "self" : selfId, subTab: .node)
                    } label: {
                        Text(hub.t("quotaOpenModels"))
                            .lineLimit(1)
                            .fixedSize(horizontal: true, vertical: false)
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                }
                .frame(maxWidth: .infinity)
                .padding(.vertical, 8)
            }
        } else {
            ForEach(aggregation.cards) { card in
                Section {
                    QuotaAccountCardView(
                        card: card,
                        hideAccounts: hideAccounts,
                        maskSalt: maskSalt,
                        pinnedBuckets: $pinnedBuckets
                    )
                }
            }

            if !aggregation.collapsedIssues.isEmpty {
                Section {
                    QuotaCollapsedIssuesView(
                        issues: aggregation.collapsedIssues,
                        hideAccounts: hideAccounts,
                        maskSalt: maskSalt,
                        isExpanded: $issuesExpanded
                    )
                }
            }
        }
    }

    @ViewBuilder
    private func quotaOverviewMeta(updatedText: String?) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            if let updated = updatedText {
                Text(hub.t("quotaUpdatedAt", ["time": updated]))
                    .font(AppFont.font(.caption, design: .monospaced))
                    .foregroundStyle(p.mute)
                    .lineLimit(1)
            }
            Text(hub.t("quotaChartToggleHint"))
                .font(AppFont.font(.caption))
                .foregroundStyle(p.mute)
                .fixedSize(horizontal: false, vertical: true)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private var quotaOverviewActions: some View {
        HStack(alignment: .center, spacing: 6) {
            Button {
                let next = !hideAccounts
                if next {
                    maskSalt = UInt64.random(in: 1...UInt64.max)
                }
                hideAccounts = next
            } label: {
                ZStack {
                    Text(" ")
                        .hidden()
                        .accessibilityHidden(true)
                    Image(systemName: hideAccounts ? "eye" : "eye.slash")
                }
            }
            .buttonStyle(.bordered)
            .controlSize(platformControlSize)
            .fixedSize(horizontal: true, vertical: false)
            .accessibilityLabel(hub.t(hideAccounts ? "quotaShowAccounts" : "quotaHideAccounts"))
            .help(hub.t(hideAccounts ? "quotaShowAccounts" : "quotaHideAccounts"))

            Button {
                Task { await loadAll(fresh: true) }
            } label: {
                HubLoadingLabel(loading: refreshing) {
                    Label(hub.t("quotaRefresh"), systemImage: "arrow.clockwise")
                        .lineLimit(1)
                        .fixedSize(horizontal: true, vertical: false)
                }
            }
            .buttonStyle(.bordered)
            .controlSize(platformControlSize)
            .fixedSize(horizontal: true, vertical: false)
            .accessibilityLabel(hub.t(refreshing ? "quotaRefreshing" : "quotaRefresh"))
            .disabled(loading || refreshing)
        }
        .fixedSize(horizontal: true, vertical: false)
        .layoutPriority(1)
    }

    private func loadAll(fresh: Bool) async {
        guard hub.isConnected else { return }
        if fresh || hub.clusterStatus == nil {
            _ = try? await hub.fetchClusterStatus()
        }
        let allTargets = machines
        let targets = allTargets.filter { !$0.offline }
        let hasAnyCached = allTargets.contains { byNode[$0.peerId] != nil }
        if fresh {
            refreshing = true
        } else if !hasAnyCached {
            loading = true
        }
        error = ""
        defer {
            loading = false
            refreshing = false
        }

        var nextMap = byNode
        var nextErrors: [String: String] = [:]
        await withTaskGroup(of: (String, Result<HarnessQuotasResp, Error>).self) { group in
            for m in targets {
                group.addTask {
                    do {
                        let r = try await hub.loadHarnessQuotas(fresh: fresh, peerId: m.peerId)
                        return (m.peerId, .success(r))
                    } catch {
                        return (m.peerId, .failure(error))
                    }
                }
            }
            for await (key, result) in group {
                switch result {
                case .success(let r):
                    nextMap[key] = r
                case .failure(let err):
                    nextErrors[key] = err.localizedDescription
                }
            }
        }
        byNode = nextMap
        nodeErrors = nextErrors
        hub.saveCachedHarnessQuotas(nextMap)
    }
}
