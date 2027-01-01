// GENERATED FROM pebble-kit/sdk/apple/PebbleDesktopKit/Sources/PebbleDesktopKit/PebbleConnectProgressView.swift
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-stage-chrome.sh to update.

import SwiftUI

/// Discrete connection phases for the unified 3-node Remote Desktop progress bar.
public enum PebbleConnectPhase: Int, Equatable, Sendable {
    /// Transport / QUIC / WebSocket handshake in progress.
    case handshake = 0
    /// Stream connected; initializing hardware decoder / waiting for first keyframe.
    case decoding = 1
    /// First video frame decoded and ready to reveal.
    case ready = 2

    public var progress: CGFloat {
        switch self {
        case .handshake: return 0.34
        case .decoding: return 0.78
        case .ready: return 1.0
        }
    }

    public var percentText: String {
        switch self {
        case .handshake: return "34%"
        case .decoding: return "78%"
        case .ready: return "100%"
        }
    }

    /// Canonical phase mapping for DesktopSessionState.
    /// `.reconnecting` ALWAYS maps to `.handshake` (34%), never `.decoding` (78%).
    public static func forSessionState(isStreaming: Bool, isWaitingFirstFrame: Bool, isReconnecting: Bool) -> PebbleConnectPhase {
        if isStreaming { return .ready }
        if isWaitingFirstFrame && !isReconnecting { return .decoding }
        return .handshake
    }
}

/// A single timestamped milestone step recorded during a Remote Desktop connection attempt.
public struct PebbleConnectStep: Identifiable, Equatable, Sendable {
    public let id: String
    public let elapsedMs: Int
    public let label: String
    public let detail: String
    public let isWarning: Bool

    public init(
        id: String = UUID().uuidString,
        elapsedMs: Int,
        label: String,
        detail: String = "",
        isWarning: Bool = false
    ) {
        self.id = id
        self.elapsedMs = elapsedMs
        self.label = label
        self.detail = detail
        self.isWarning = isWarning
    }

    public var formattedElapsed: String {
        if elapsedMs < 1_000 {
            return "+\(max(0, elapsedMs))ms"
        }
        return String(format: "+%.1fs", Double(elapsedMs) / 1000.0)
    }
}

/// Live connection telemetry and milestone history displayed on the Remote Desktop progress overlay.
public struct PebbleConnectDiagnostics: Equatable, Sendable {
    public let traceId: String
    public let target: String
    public let route: String
    public let tier: String
    public let substatus: String
    public let elapsedSec: Double
    public let wsOpen: Bool
    public let videoReady: Bool
    public let codecConfigReady: Bool
    public let binaryPackets: Int
    public let keyFrames: Int
    public let droppedNonKey: Int
    public let formatDescNilDrops: Int
    public let layerNilDrops: Int
    public let keyframeRequestsSent: Int
    public let lastServerStage: String
    public let stallHint: String
    public let steps: [PebbleConnectStep]

    public init(
        traceId: String = "",
        target: String = "",
        route: String = "",
        tier: String = "",
        substatus: String = "",
        elapsedSec: Double = 0,
        wsOpen: Bool = false,
        videoReady: Bool = false,
        codecConfigReady: Bool = false,
        binaryPackets: Int = 0,
        keyFrames: Int = 0,
        droppedNonKey: Int = 0,
        formatDescNilDrops: Int = 0,
        layerNilDrops: Int = 0,
        keyframeRequestsSent: Int = 0,
        lastServerStage: String = "",
        stallHint: String = "",
        steps: [PebbleConnectStep] = []
    ) {
        self.traceId = traceId
        self.target = target
        self.route = route
        self.tier = tier
        self.substatus = substatus
        self.elapsedSec = elapsedSec
        self.wsOpen = wsOpen
        self.videoReady = videoReady
        self.codecConfigReady = codecConfigReady
        self.binaryPackets = binaryPackets
        self.keyFrames = keyFrames
        self.droppedNonKey = droppedNonKey
        self.formatDescNilDrops = formatDescNilDrops
        self.layerNilDrops = layerNilDrops
        self.keyframeRequestsSent = keyframeRequestsSent
        self.lastServerStage = lastServerStage
        self.stallHint = stallHint
        self.steps = steps
    }

    public var isStalled: Bool { elapsedSec >= 2.5 }

    public var formattedElapsed: String {
        if elapsedSec < 10 {
            return String(format: "%.1fs", max(0, elapsedSec))
        }
        return "\(Int(elapsedSec.rounded()))s"
    }

    public var routeDisplay: String {
        let clean = route.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        switch clean {
        case "lan-direct", "lan": return "LAN"
        case "wan-direct", "wan": return "WAN"
        case "cellular": return "Cellular"
        case "tailscale": return "Tailscale"
        case "tailcat": return "Mesh"
        case "relay": return "Relay"
        case "local": return "Local"
        case "ws": return "WS"
        default: return clean.isEmpty ? "WS" : clean.uppercased()
        }
    }

    public var tierDisplay: String {
        let clean = tier.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        switch clean {
        case "v2-hevc": return "HEVC V2"
        case "v2-h264": return "H.264 V2"
        case "v2-jpeg": return "JPEG V2"
        case "v1-hevc": return "HEVC V1"
        case "v1-h264": return "H.264 V1"
        case "degraded-polling": return "Compat"
        default: return clean.isEmpty ? "Stream" : clean.uppercased()
        }
    }

    public var isStillJPEGTier: Bool {
        let clean = tier.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return clean == "v2-jpeg" || clean == "degraded-polling"
    }

    public var streamSummaryText: String {
        if isStillJPEGTier {
            return "JPEG · Pkts \(binaryPackets)"
        }
        return "Cfg \(codecConfigReady ? "OK" : "–") · Pkts \(binaryPackets) · KF \(keyFrames)"
    }

    public var compactMetadataLine: String {
        let elapsedShort = "\(max(0, Int(elapsedSec.rounded(.down))))s"
        let parts = [routeDisplay, tierDisplay, elapsedShort].filter { !$0.isEmpty }
        if !substatus.isEmpty && elapsedSec >= 0.8 {
            return "\(parts.joined(separator: " · ")) · \(substatus)"
        }
        return parts.joined(separator: " · ")
    }

    public var diagnosticSummaryText: String {
        var lines: [String] = []
        lines.append("Pebble Remote Desktop Connect Diagnostics")
        if !traceId.isEmpty { lines.append("traceId: \(traceId)") }
        if !target.isEmpty { lines.append("target: \(target)") }
        lines.append("route: \(routeDisplay) | tier: \(tierDisplay) | elapsed: \(formattedElapsed)")
        if !substatus.isEmpty { lines.append("substatus: \(substatus)") }
        if !lastServerStage.isEmpty { lines.append("lastServerStage: \(lastServerStage)") }
        lines.append("wsOpen=\(wsOpen) videoReady=\(videoReady) codecConfig=\(codecConfigReady) pkts=\(binaryPackets) kf=\(keyFrames) kfReq=\(keyframeRequestsSent)")
        lines.append("drops: nonKey=\(droppedNonKey) fmtNil=\(formatDescNilDrops) layerNil=\(layerNilDrops)")
        if !stallHint.isEmpty { lines.append("hint: \(stallHint)") }
        if !steps.isEmpty {
            lines.append("steps:")
            for step in steps.suffix(12) {
                let suffix = step.detail.isEmpty ? "" : " (\(step.detail))"
                lines.append("  \(step.formattedElapsed) \(step.label)\(suffix)")
            }
        }
        return lines.joined(separator: "\n")
    }
}

/// Localizable labels for `PebbleConnectProgressView` diagnostic card and action buttons.
public struct PebbleConnectProgressLabels: Equatable, Sendable {
    public var details: String
    public var showDetailsAccessibility: String
    public var hideDetailsAccessibility: String
    public var route: String
    public var tier: String
    public var stream: String
    public var elapsed: String
    public var retry: String
    public var compat: String
    public var copyLog: String
    public var copied: String

    public init(
        details: String = "Details",
        showDetailsAccessibility: String = "Show connection details",
        hideDetailsAccessibility: String = "Hide connection details",
        route: String = "Route",
        tier: String = "Tier",
        stream: String = "Stream",
        elapsed: String = "Elapsed",
        retry: String = "Retry",
        compat: String = "Compat",
        copyLog: String = "Copy Log",
        copied: String = "Copied"
    ) {
        self.details = details
        self.showDetailsAccessibility = showDetailsAccessibility
        self.hideDetailsAccessibility = hideDetailsAccessibility
        self.route = route
        self.tier = tier
        self.stream = stream
        self.elapsed = elapsed
        self.retry = retry
        self.compat = compat
        self.copyLog = copyLog
        self.copied = copied
    }
}

/// Unified 3-node continuous Remote Desktop connection progress indicator for dark `--stage` canvases.
///
/// Replaces plain text loading states with a quiet 4pt progress track, 3 milestone nodes
/// (handshake -> decode -> first frame), a subtle sheen while advancing, a crisp green
/// lock state as the first frame reveals, and an optional expandable diagnostic card when
/// stalled or toggled by the user.
///
/// - Important: Because `PebbleConnectProgressView` expands vertically when its diagnostic card
///   opens (with `.move(edge: .top)` transition), never wrap it in a `Capsule` container such as
///   `pebbleStageGlassCapsule()` — `Capsule` is strictly for single-line compact pills. Always
///   host it in a continuous rounded panel such as `pebbleStageGlassPanel(cornerRadius:)`.
public struct PebbleConnectProgressView: View {
    public let phase: PebbleConnectPhase
    public let label: String
    public let accentColor: Color
    public let inkColor: Color
    public let muteColor: Color
    public let readyColor: Color
    public let diagnostics: PebbleConnectDiagnostics?
    public let onRetry: (() -> Void)?
    public let onCompatMode: (() -> Void)?
    public let onCopyDiagnostics: (() -> Void)?
    public let labels: PebbleConnectProgressLabels

    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.pebbleEnergyBudget) private var energyBudget
    @State private var sheenOffset: CGFloat = -1.0
    @State private var userToggledDetails: Bool? = nil
    @State private var copiedFeedback: Bool = false

    public init(
        phase: PebbleConnectPhase,
        label: String,
        accentColor: Color = Color(red: 0.353, green: 0.557, blue: 0.784), // #5A8EC8
        inkColor: Color = Color(red: 0.953, green: 0.945, blue: 0.933),    // #f3f1ee
        muteColor: Color = Color(red: 0.651, green: 0.627, blue: 0.604),   // #a6a09a
        readyColor: Color = Color(red: 0.188, green: 0.820, blue: 0.345),  // #30d158
        diagnostics: PebbleConnectDiagnostics? = nil,
        onRetry: (() -> Void)? = nil,
        onCompatMode: (() -> Void)? = nil,
        onCopyDiagnostics: (() -> Void)? = nil,
        labels: PebbleConnectProgressLabels = PebbleConnectProgressLabels()
    ) {
        self.phase = phase
        self.label = label
        self.accentColor = accentColor
        self.inkColor = inkColor
        self.muteColor = muteColor
        self.readyColor = readyColor
        self.diagnostics = diagnostics
        self.onRetry = onRetry
        self.onCompatMode = onCompatMode
        self.onCopyDiagnostics = onCopyDiagnostics
        self.labels = labels
    }

    private var fillColor: Color {
        phase == .ready ? readyColor : accentColor
    }

    private var isDetailsExpanded: Bool {
        guard let diagnostics else { return false }
        if let userToggledDetails {
            return userToggledDetails
        }
        return diagnostics.isStalled
    }

    private var connectControlSize: ControlSize {
        #if os(macOS)
        return .small
        #else
        return .regular
        #endif
    }

    private var connectMinHitTarget: CGFloat {
        #if os(macOS)
        return 28
        #else
        return 44
        #endif
    }

    private var trackMaxWidth: CGFloat {
        guard diagnostics != nil else { return 240 }
        return isDetailsExpanded ? 360 : 260
    }

    public var body: some View {
        VStack(spacing: 10) {
            VStack(spacing: 10) {
                GeometryReader { geo in
                    let width = max(geo.size.width, 1)
                    let fillWidth = max(12, width * phase.progress)

                    ZStack(alignment: .leading) {
                        // Track
                        Capsule()
                            .fill(inkColor.opacity(0.14))
                            .frame(height: 4)

                        // Animated progress fill + subtle moving sheen
                        Capsule()
                            .fill(fillColor)
                            .frame(width: fillWidth, height: 4)
                            .overlay {
                                if !reduceMotion && phase != .ready && energyBudget.allowsPrimaryAnimation {
                                    LinearGradient(
                                        colors: [.clear, Color.white.opacity(0.45), .clear],
                                        startPoint: .leading,
                                        endPoint: .trailing
                                    )
                                    .frame(width: max(28, fillWidth * 0.45))
                                    .offset(x: sheenOffset * fillWidth)
                                    .animation(.easeInOut(duration: 1.15).repeatForever(autoreverses: false), value: sheenOffset)
                                    .allowsHitTesting(false)
                                }
                            }
                            .clipShape(Capsule())
                            .animation(PebbleMotion.resolved(PebbleMotion.sheet, reduceMotion: reduceMotion), value: phase)

                        // 3 milestone nodes
                        HStack {
                            ForEach(0..<3, id: \.self) { idx in
                                nodeCircle(index: idx)
                                if idx < 2 {
                                    Spacer(minLength: 0)
                                }
                            }
                        }
                    }
                    .frame(maxHeight: .infinity)
                }
                .frame(height: 16)

                HStack(spacing: 8) {
                    Text(label)
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(inkColor)
                        .lineLimit(1)
                        .truncationMode(.tail)
                    Spacer(minLength: 8)
                    Text(phase.percentText)
                        .font(.caption.monospacedDigit())
                        .foregroundStyle(muteColor)
                        .pebbleNumericTransition()
                }

                if let diagnostics {
                    HStack(spacing: 6) {
                        Text(diagnostics.compactMetadataLine)
                            .font(.caption2.monospaced())
                            .foregroundStyle(muteColor)
                            .lineLimit(1)
                            .truncationMode(.tail)
                        Spacer(minLength: 4)
                        Button {
                            PebbleMotion.withMotion(PebbleMotion.panel, reduceMotion: reduceMotion) {
                                userToggledDetails = !isDetailsExpanded
                            }
                        } label: {
                            HStack(spacing: 3) {
                                Text(labels.details)
                                    .font(.caption2.weight(.medium))
                                Image(systemName: isDetailsExpanded ? "chevron.up" : "chevron.down")
                                    .font(.caption2.weight(.semibold))
                                    .accessibilityHidden(true)
                            }
                            .foregroundStyle(muteColor)
                            .frame(minHeight: connectMinHitTarget)
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.borderless)
                        .accessibilityLabel(isDetailsExpanded ? labels.hideDetailsAccessibility : labels.showDetailsAccessibility)
                        .help(isDetailsExpanded ? labels.hideDetailsAccessibility : labels.showDetailsAccessibility)
                    }
                }
            }
            .frame(maxWidth: trackMaxWidth)

            if let diagnostics, isDetailsExpanded {
                diagnosticCard(diagnostics)
                    .transition(.opacity.combined(with: .move(edge: .top)))
            }
        }
        .animation(PebbleMotion.resolved(PebbleMotion.panel, reduceMotion: reduceMotion), value: isDetailsExpanded)
        .onAppear {
            guard !reduceMotion else { return }
            sheenOffset = 1.4
        }
        .onChange(of: diagnostics?.traceId) { _, _ in
            userToggledDetails = nil
            copiedFeedback = false
        }
    }

    @ViewBuilder
    private func diagnosticCard(_ diag: PebbleConnectDiagnostics) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(diag.substatus.isEmpty ? label : diag.substatus)
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(inkColor)
                    .lineLimit(2)
                Spacer(minLength: 6)
                if !diag.traceId.isEmpty {
                    Text(diag.traceId)
                        .font(.caption2.monospaced())
                        .foregroundStyle(muteColor)
                        .lineLimit(1)
                }
            }

            // Telemetry chips
            PebbleConnectFlowLayout(spacing: 6) {
                telemetryChip(title: labels.route, value: diag.routeDisplay)
                telemetryChip(title: labels.tier, value: diag.tierDisplay)
                telemetryChip(
                    title: labels.stream,
                    value: diag.streamSummaryText
                )
                telemetryChip(title: labels.elapsed, value: diag.formattedElapsed)
            }

            // Last 5 timestamped milestone steps
            let recentSteps = Array(diag.steps.suffix(5))
            if !recentSteps.isEmpty {
                VStack(alignment: .leading, spacing: 4) {
                    ForEach(recentSteps) { step in
                        HStack(alignment: .firstTextBaseline, spacing: 6) {
                            Text(step.formattedElapsed)
                                .font(.caption2.monospacedDigit())
                                .foregroundStyle(muteColor)
                                .frame(width: 48, alignment: .trailing)
                            Text(step.label)
                                .font(.caption2.weight(.medium))
                                .foregroundStyle(step.isWarning ? accentColor : inkColor)
                                .lineLimit(1)
                            if !step.detail.isEmpty {
                                Text(step.detail)
                                    .font(.caption2.monospaced())
                                    .foregroundStyle(muteColor)
                                    .lineLimit(1)
                                    .truncationMode(.tail)
                            }
                            Spacer(minLength: 0)
                        }
                    }
                }
                .padding(.top, 2)
            }

            if !diag.stallHint.isEmpty {
                Text(diag.stallHint)
                    .font(.caption2)
                    .foregroundStyle(muteColor)
                    .fixedSize(horizontal: false, vertical: true)
            }

            if onRetry != nil || onCompatMode != nil || onCopyDiagnostics != nil {
                PebbleConnectFlowLayout(spacing: 8) {
                    if let onRetry {
                        Button(labels.retry) {
                            onRetry()
                        }
                        .buttonStyle(.borderedProminent)
                        .controlSize(connectControlSize)
                        .tint(inkColor)
                        .foregroundStyle(Color.black)
                    }
                    if let onCompatMode {
                        Button(labels.compat) {
                            onCompatMode()
                        }
                        .buttonStyle(.bordered)
                        .controlSize(connectControlSize)
                        .tint(inkColor)
                    }
                    if let onCopyDiagnostics {
                        Button(copiedFeedback ? labels.copied : labels.copyLog) {
                            onCopyDiagnostics()
                            copiedFeedback = true
                            Task {
                                try? await Task.sleep(nanoseconds: 1_500_000_000)
                                copiedFeedback = false
                            }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(connectControlSize)
                        .tint(inkColor)
                    }
                }
                .padding(.top, 2)
            }
        }
        .padding(12)
        .frame(maxWidth: 360, alignment: .leading)
        .background(
            RoundedRectangle(cornerRadius: 14, style: .continuous)
                .fill(Color.black.opacity(0.55))
        )
        .overlay(
            RoundedRectangle(cornerRadius: 14, style: .continuous)
                .strokeBorder(inkColor.opacity(0.14), lineWidth: 0.75)
                .allowsHitTesting(false)
        )
    }

    private func telemetryChip(title: String, value: String) -> some View {
        HStack(spacing: 4) {
            Text(title)
                .font(.caption2)
                .foregroundStyle(muteColor)
            Text(value)
                .font(.caption2.weight(.semibold).monospacedDigit())
                .foregroundStyle(inkColor)
        }
        .padding(.horizontal, 7)
        .padding(.vertical, 3)
        .background(
            RoundedRectangle(cornerRadius: 6, style: .continuous)
                .fill(inkColor.opacity(0.08))
        )
    }

    @ViewBuilder
    private func nodeCircle(index: Int) -> some View {
        let isDone = index < phase.rawValue || phase == .ready
        let isActive = index == phase.rawValue && phase != .ready
        let fill: Color = isDone ? readyColor : (isActive ? accentColor : Color(red: 0.169, green: 0.161, blue: 0.153))
        let stroke: Color = isDone ? readyColor : (isActive ? inkColor : inkColor.opacity(0.26))

        Circle()
            .fill(fill)
            .overlay(Circle().stroke(stroke, lineWidth: 1.75).allowsHitTesting(false))
            .frame(width: 8, height: 8)
            .scaleEffect(isActive ? 1.25 : 1.0)
            .animation(PebbleMotion.resolved(PebbleMotion.view, reduceMotion: reduceMotion), value: phase)
    }
}

private struct PebbleConnectFlowLayout: Layout {
    var spacing: CGFloat = 8

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let maxW = proposal.width ?? .infinity
        let boundedW = maxW.isFinite && maxW > 0
        let itemProposal = ProposedViewSize(width: boundedW ? maxW : nil, height: nil)
        var x: CGFloat = 0
        var y: CGFloat = 0
        var rowH: CGFloat = 0
        var width: CGFloat = 0
        for v in subviews {
            let raw = v.sizeThatFits(itemProposal)
            let w = boundedW ? min(raw.width, maxW) : raw.width
            if x > 0, x + w > maxW {
                x = 0
                y += rowH + spacing
                rowH = 0
            }
            x += w + spacing
            rowH = max(rowH, raw.height)
            width = max(width, x - spacing)
        }
        return CGSize(width: proposal.width ?? width, height: y + rowH)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let maxW = bounds.width
        let boundedW = maxW.isFinite && maxW > 0
        let itemProposal = ProposedViewSize(width: boundedW ? maxW : nil, height: nil)
        var x = bounds.minX
        var y = bounds.minY
        var rowH: CGFloat = 0
        for v in subviews {
            let raw = v.sizeThatFits(itemProposal)
            let w = boundedW ? min(raw.width, maxW) : raw.width
            if x > bounds.minX, x + w > bounds.maxX {
                x = bounds.minX
                y += rowH + spacing
                rowH = 0
            }
            v.place(at: CGPoint(x: x, y: y), proposal: ProposedViewSize(width: w, height: raw.height))
            x += w + spacing
            rowH = max(rowH, raw.height)
        }
    }
}
