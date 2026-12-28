import SwiftUI

struct DesktopSignalBarsIcon: View {
    let filledBars: Int
    let activeColor: Color
    let inactiveColor: Color

    var body: some View {
        HStack(alignment: .bottom, spacing: 2.5) {
            ForEach(0..<3, id: \.self) { index in
                RoundedRectangle(cornerRadius: 1.5, style: .continuous)
                    .fill(index < filledBars ? activeColor : inactiveColor)
                    .frame(width: 3.5, height: 7.0 + CGFloat(index) * 4.5)
            }
        }
        .frame(height: 16, alignment: .bottom)
        .accessibilityHidden(true)
    }
}

struct DesktopInfoPanel: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    let sessionState: DesktopSessionState
    let streamMode: StageDesktopCanvas.StreamMode
    let hasFallbackImage: Bool
    let isSelfControl: Bool
    let fps: Int
    let bitrateKbps: Int
    var bitrateExactKbps: Double? = nil
    var rttMs: Int? = nil
    var frameLatencyMs: Double? = nil
    var decodedFrames: UInt64 = 0
    var droppedFrames: UInt64 = 0
    var videoReadyMeta: DesktopVideoReadyMeta? = nil

    @State private var expanded = false

    private var isLive: Bool {
        sessionState == .streaming || (sessionState == .degradedPolling && hasFallbackImage)
    }

    private var lossPercent: Double? {
        DesktopTelemetryDetailFormat.lossPercentValue(decoded: decodedFrames, dropped: droppedFrames)
    }

    private var healthLevel: DesktopStreamHealthLevel {
        DesktopTelemetryDetailFormat.healthLevel(
            live: isLive,
            fps: fps,
            rttMs: rttMs,
            lossPercent: lossPercent
        )
    }

    private var healthColor: Color {
        switch healthLevel {
        case .healthy: return p.sageInk
        case .warning: return p.busy
        case .degraded: return p.danger
        case .offline: return p.stageMute
        }
    }

    private var statusShortText: String {
        switch sessionState {
        case .streaming: return hub.t("deskStatusConnected")
        case .degradedPolling: return hasFallbackImage ? hub.t("deskStatusCompat") : hub.t("deskStatusConnecting")
        case .connecting: return hub.t("deskStatusConnecting")
        case .waitingFirstFrame: return hub.t("deskStatusWaiting")
        case .reconnecting: return hub.t("deskStatusReconnecting")
        case .paused: return hub.t("deskStatusPaused")
        case .blockedPermission: return hub.t("deskStatusBlocked")
        case .error: return hub.t("deskStatusError")
        case .disconnected: return hub.t("deskStatusDisconnected")
        }
    }

    private var rawCodec: String {
        if let c = videoReadyMeta?.codec, !c.isEmpty { return c }
        switch streamMode {
        case .wsHEVC: return "hevc"
        case .wsH264: return "h264"
        case .wsJPEG, .framePolling: return "jpeg"
        }
    }

    private var codecModeLabel: String {
        DesktopTelemetryDetailFormat.codecModeText(
            rawCodec: rawCodec,
            codecMode: videoReadyMeta?.codecMode ?? ""
        )
    }

    private var captureLabel: String {
        DesktopTelemetryDetailFormat.captureBackendText(
            rawBackend: videoReadyMeta?.backend ?? "",
            captureBackend: videoReadyMeta?.captureBackend ?? ""
        )
    }

    private var codecPipelineLabel: String {
        let hwDecode = DesktopTelemetryDetailFormat.hardwareDecodeSupported(for: codecModeLabel)
        return DesktopTelemetryDetailFormat.codecPipelineText(
            hwEncode: videoReadyMeta?.hwEncode,
            hwDecode: hwDecode,
            hwEncodeLabel: hub.t("deskInfoHWEnc"),
            swEncodeLabel: hub.t("deskInfoSWEnc"),
            hwDecodeLabel: hub.t("deskInfoHWDec"),
            swDecodeLabel: hub.t("deskInfoSWDec")
        )
    }

    private var channelLabel: String {
        let kind = DesktopTelemetryDetailFormat.classifyChannel(
            transportClass: videoReadyMeta?.transportClass ?? "",
            backend: videoReadyMeta?.backend ?? ""
        )
        return hub.t("deskInfoChannel_\(kind.rawValue)")
    }

    private var fpsLabel: String {
        DesktopTelemetryDetailFormat.fpsText(fps, live: isLive)
    }

    private var bitrateLabel: String {
        if let exact = bitrateExactKbps, exact > 0 {
            return DesktopTelemetryDetailFormat.bitrateText(exactKbps: exact, live: isLive)
        }
        return DesktopTelemetryDetailFormat.bitrateText(kbps: bitrateKbps, live: isLive)
    }

    private var rttLabel: String {
        DesktopTelemetryDetailFormat.rttText(rttMs, live: isLive)
    }

    private var frameLatencyLabel: String {
        DesktopTelemetryDetailFormat.frameLatencyText(frameLatencyMs, live: isLive)
    }

    private var lossLabel: String {
        DesktopTelemetryDetailFormat.lossPercentText(decoded: decodedFrames, dropped: droppedFrames, live: isLive)
    }

    private var hostIP: String {
        (videoReadyMeta?.hostIP ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private var clientIP: String {
        (videoReadyMeta?.clientIP ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    }

    var body: some View {
        Button {
            platformTriggerDesktopHaptic(.selection)
            PebbleMotion.withMotion(PebbleMotion.fast, reduceMotion: reduceMotion) {
                expanded.toggle()
            }
        } label: {
            HStack(spacing: 6) {
                Circle()
                    .fill(healthColor)
                    .frame(width: 7, height: 7)
                    .accessibilityHidden(true)
                Text(statusShortText)
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(p.stageText)
                    .lineLimit(1)
                if isLive {
                    Text("·")
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.stageMute)
                        .accessibilityHidden(true)
                    Text("\(fpsLabel) fps")
                        .font(AppFont.font(.caption, weight: .medium))
                        .monospacedDigit()
                        .pebbleNumericTransition()
                        .foregroundStyle(p.stageText)
                        .lineLimit(1)
                    Text("·")
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.stageMute)
                        .accessibilityHidden(true)
                    Text(bitrateLabel)
                        .font(AppFont.font(.caption, weight: .medium))
                        .monospacedDigit()
                        .pebbleNumericTransition()
                        .foregroundStyle(p.stageText)
                        .lineLimit(1)
                    if let frameMs = frameLatencyMs, frameMs.isFinite, frameMs >= 0 {
                        Text("·")
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.stageMute)
                            .accessibilityHidden(true)
                        Text("\(Int(frameMs.rounded()))ms")
                            .font(AppFont.font(.caption, weight: .medium))
                            .monospacedDigit()
                            .pebbleNumericTransition()
                            .foregroundStyle(p.stageText)
                            .lineLimit(1)
                    }
                }
                Image(systemName: expanded ? "chevron.up" : "chevron.down")
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(p.stageMute)
                    .accessibilityHidden(true)
            }
            .padding(.horizontal, 10)
            .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget, alignment: .leading)
            .contentShape(Rectangle())
        }
        .buttonStyle(.borderless)
        .accessibilityLabel(hub.t("deskInfoTitle"))
        .help(hub.t("deskInfoTitle"))
        .background(
            RoundedRectangle(cornerRadius: 22, style: .continuous)
                .fill(p.stagePill.opacity(0.90))
                .shadow(color: Color.black.opacity(0.32), radius: 10, x: 0, y: 3)
        )
        .overlay(
            RoundedRectangle(cornerRadius: 22, style: .continuous)
                .strokeBorder(p.stageText.opacity(0.10), lineWidth: 0.5)
                .allowsHitTesting(false)
        )
        .popover(isPresented: $expanded, arrowEdge: .bottom) {
            detailPopoverContent
                .presentationCompactAdaptation(.popover)
        }
    }

    private var detailPopoverContent: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack(spacing: 10) {
                DesktopSignalBarsIcon(
                    filledBars: DesktopTelemetryDetailFormat.signalBarsFilled(for: healthLevel, rttMs: rttMs),
                    activeColor: healthColor,
                    inactiveColor: Color.secondary.opacity(0.28)
                )
                Text("\(hub.t("deskInfoNetLatency")): \(rttLabel)")
                    .font(AppFont.font(.body, weight: .semibold))
                    .monospacedDigit()
                    .foregroundStyle(.primary)
            }

            Divider()

            VStack(alignment: .leading, spacing: 7) {
                detailRow(label: hub.t("deskInfoFrameLatency"), value: frameLatencyLabel, monospaced: true)
                detailRow(label: hub.t("deskInfoFps"), value: fpsLabel, monospaced: true)
                detailRow(label: hub.t("deskInfoBandwidth"), value: bitrateLabel, monospaced: true)
                detailRow(label: hub.t("deskInfoPacketLoss"), value: lossLabel, monospaced: true)
            }

            Divider()

            VStack(alignment: .leading, spacing: 7) {
                detailRow(label: hub.t("deskInfoChannel"), value: channelLabel)
                if !hostIP.isEmpty {
                    detailRow(label: hub.t("deskInfoHostIP"), value: hostIP, monospaced: true, multiline: true)
                }
                if !clientIP.isEmpty {
                    detailRow(label: hub.t("deskInfoClientIP"), value: clientIP, monospaced: true, multiline: true)
                }
                detailRow(label: hub.t("deskInfoClientVersion"), value: DesktopTelemetryDetailFormat.clientVersionText())
                detailRow(label: hub.t("deskInfoClientOS"), value: DesktopTelemetryDetailFormat.clientOSText())
            }

            Divider()

            VStack(alignment: .leading, spacing: 7) {
                detailRow(label: hub.t("deskInfoCodecPipeline"), value: codecPipelineLabel)
                detailRow(label: hub.t("deskInfoCodecMode"), value: codecModeLabel)
                detailRow(label: hub.t("deskInfoCapture"), value: captureLabel)
            }
        }
        .padding(16)
        .frame(minWidth: 280, maxWidth: 348, alignment: .leading)
    }

    private func detailRow(
        label: String,
        value: String,
        monospaced: Bool = false,
        multiline: Bool = false
    ) -> some View {
        HStack(alignment: .top, spacing: 12) {
            Text("\(label):")
                .font(AppFont.font(.secondary))
                .foregroundStyle(.secondary)
                .frame(minWidth: 82, maxWidth: 132, alignment: .leading)
                .lineLimit(2)
                .minimumScaleFactor(0.85)
            Text(value)
                .font(monospaced ? AppFont.font(.secondary, weight: .medium).monospacedDigit() : AppFont.font(.secondary, weight: .medium))
                .foregroundStyle(.primary)
                .lineLimit(multiline ? nil : 1)
                .fixedSize(horizontal: false, vertical: multiline)
                .frame(maxWidth: .infinity, alignment: .leading)
                .textSelection(.enabled)
        }
    }
}

/// Isolated telemetry observer so 1Hz fps/bitrate/rtt ticks only re-render the HUD
/// when `showStatsHUD` is enabled, keeping StageDesktopCanvas and all toolbar buttons idle.
struct DesktopLiveInfoPanel: View {
    let sessionState: DesktopSessionState
    let streamMode: StageDesktopCanvas.StreamMode
    let isPolling: Bool
    let isSelfControl: Bool
    let coordinator: DesktopStageCoordinator
    let streamCtrl: H264StreamController
    let controlClient: DesktopControlClient

    var body: some View {
        let effectiveFps = isPolling ? coordinator.frameFps : streamCtrl.fps
        let effectiveBitrateKbps = isPolling ? coordinator.frameBitrateKbps : streamCtrl.liveBitrateKbps
        let effectiveExactKbps: Double? = isPolling ? nil : streamCtrl.liveBitrateExactKbps
        let effectiveRttMs = controlClient.rttMs ?? streamCtrl.rttMs
        DesktopInfoPanel(
            sessionState: sessionState,
            streamMode: streamMode,
            hasFallbackImage: coordinator.fallbackImage != nil,
            isSelfControl: isSelfControl,
            fps: effectiveFps,
            bitrateKbps: effectiveBitrateKbps,
            bitrateExactKbps: effectiveExactKbps,
            rttMs: effectiveRttMs,
            frameLatencyMs: nil,
            decodedFrames: isPolling ? 0 : streamCtrl.totalDecodedFramesCount,
            droppedFrames: isPolling ? 0 : streamCtrl.totalDroppedFramesCount,
            videoReadyMeta: isPolling ? nil : streamCtrl.videoReadyMeta
        )
    }
}

/// Dedicated `@Observable` reader for the remote desktop control drawer's diagnostics section so
/// 1Hz updates to `fps`, `liveBitrateKbps`, `totalDroppedFramesCount`, and `rttMs` refresh live
/// while the drawer sheet is open without re-rendering unrelated drawer controls.
struct DesktopDrawerDiagnosticsSection: View {
    @Environment(HubStore.self) private var hub
    let streamMode: StageDesktopCanvas.StreamMode
    let isPolling: Bool
    let coordinator: DesktopStageCoordinator
    let streamCtrl: H264StreamController
    let controlClient: DesktopControlClient
    @Binding var isExpanded: Bool

    var body: some View {
        let fpsVal = isPolling ? coordinator.frameFps : streamCtrl.fps
        let rttVal = controlClient.rttMs ?? streamCtrl.rttMs
        let bitrateKbps = isPolling ? coordinator.frameBitrateKbps : streamCtrl.liveBitrateKbps
        let droppedCount = isPolling ? 0 : Int(streamCtrl.totalDroppedFramesCount)
        let codecText: String = {
            switch streamMode {
            case .wsHEVC: return "HEVC"
            case .wsH264: return "H.264"
            case .wsJPEG: return "JPEG"
            case .framePolling: return "HTTP"
            }
        }()
        let bitrateText = bitrateKbps >= 1000
            ? String(format: "%.1f Mbps", Double(bitrateKbps) / 1000.0)
            : "\(bitrateKbps) kbps"
        let summaryText = rttVal.map { "\(fpsVal) FPS · \($0) ms" } ?? "\(fpsVal) FPS"

        Section {
            DisclosureGroup(isExpanded: $isExpanded) {
                LabeledContent("Codec", value: codecText)
                LabeledContent("FPS", value: "\(fpsVal)")
                LabeledContent("RTT", value: rttVal.map { "\($0) ms" } ?? "--")
                LabeledContent("Bitrate", value: bitrateText)
                if droppedCount > 0 {
                    LabeledContent("Drops", value: "\(droppedCount)")
                }
            } label: {
                LabeledContent {
                    Text(summaryText)
                        .font(.caption.monospaced())
                        .foregroundStyle(.secondary)
                } label: {
                    Label(hub.t("deskStatsHud"), systemImage: "waveform.path.ecg")
                }
            }
        }
    }
}
