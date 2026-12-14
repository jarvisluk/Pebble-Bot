import SwiftUI

struct DesktopInfoPanel: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    let sessionState: DesktopSessionState
    let streamMode: StageDesktopCanvas.StreamMode
    let hasFallbackImage: Bool
    let isSelfControl: Bool
    let fps: Int
    let bitrateKbps: Int

    @State private var expanded = false

    private var isLive: Bool {
        sessionState == .streaming || (sessionState == .degradedPolling && hasFallbackImage)
    }

    private var dotColor: Color {
        if isLive {
            return p.sageInk
        }
        switch sessionState {
        case .connecting, .waitingFirstFrame, .reconnecting, .degradedPolling:
            return p.busy
        case .blockedPermission, .error:
            return p.danger
        case .paused, .disconnected, .streaming:
            return p.stageMute
        }
    }

    private var statusShortText: String {
        switch sessionState {
        case .streaming:
            return hub.t("deskStatusConnected")
        case .degradedPolling:
            return hasFallbackImage ? hub.t("deskStatusCompat") : hub.t("deskStatusConnecting")
        case .connecting:
            return hub.t("deskStatusConnecting")
        case .waitingFirstFrame:
            return hub.t("deskStatusWaiting")
        case .reconnecting:
            return hub.t("deskStatusReconnecting")
        case .paused:
            return hub.t("deskStatusPaused")
        case .blockedPermission:
            return hub.t("deskStatusBlocked")
        case .error:
            return hub.t("deskStatusError")
        case .disconnected:
            return hub.t("deskStatusDisconnected")
        }
    }

    private var codecTag: String {
        switch streamMode {
        case .wsHEVC: return "HEVC"
        case .wsH264: return "H.264"
        case .wsJPEG, .framePolling: return "JPEG"
        }
    }

    private var detailedStatusText: String {
        let base = isLive ? "\(statusShortText) · \(codecTag)" : statusShortText
        if isSelfControl {
            return "\(hub.t("deskSelfControlViewOnlyBadge")) · \(base)"
        }
        return base
    }

    private var fpsLabel: String {
        DesktopTelemetryFormat.fpsText(fps, live: isLive)
    }

    private var bitrateLabel: String {
        DesktopTelemetryFormat.bitrateText(kbps: bitrateKbps, live: isLive)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            Button {
                platformTriggerDesktopHaptic(.selection)
                withAnimation(.easeOut(duration: 0.16)) {
                    expanded.toggle()
                }
            } label: {
                HStack(spacing: 6) {
                    Circle()
                        .fill(dotColor)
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
                        Text(fpsLabel)
                            .font(AppFont.font(.caption, weight: .medium))
                            .monospacedDigit()
                            .foregroundStyle(p.stageText)
                            .lineLimit(1)
                        Text("·")
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.stageMute)
                            .accessibilityHidden(true)
                        Text(bitrateLabel)
                            .font(AppFont.font(.caption, weight: .medium))
                            .monospacedDigit()
                            .foregroundStyle(p.stageText)
                            .lineLimit(1)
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

            if expanded {
                Rectangle()
                    .fill(p.stageText.opacity(0.12))
                    .frame(height: 1)
                    .padding(.horizontal, 10)

                VStack(alignment: .leading, spacing: 6) {
                    infoRow(label: hub.t("deskInfoStatus"), value: detailedStatusText)
                    infoRow(label: hub.t("deskInfoFps"), value: fpsLabel)
                    infoRow(label: hub.t("deskInfoBitrate"), value: bitrateLabel)
                }
                .padding(.horizontal, 10)
                .padding(.vertical, 8)
            }
        }
        .background(
            p.stagePill.opacity(0.90),
            in: RoundedRectangle(cornerRadius: expanded ? 14 : 22, style: .continuous)
        )
        .overlay(
            RoundedRectangle(cornerRadius: expanded ? 14 : 22, style: .continuous)
                .strokeBorder(p.stageText.opacity(0.10), lineWidth: 0.5)
        )
        .shadow(color: Color.black.opacity(0.32), radius: 10, x: 0, y: 3)
        .frame(maxWidth: 260, alignment: .leading)
        .environment(\.colorScheme, .dark)
        .environment(\.palette, Palette(dark: true))
    }

    private func infoRow(label: String, value: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 12) {
            Text(label)
                .font(AppFont.font(.caption))
                .foregroundStyle(p.stageMute)
                .lineLimit(1)
            Spacer(minLength: 8)
            Text(value)
                .font(AppFont.font(.caption, weight: .semibold))
                .monospacedDigit()
                .foregroundStyle(p.stageText)
                .lineLimit(1)
        }
    }
}
