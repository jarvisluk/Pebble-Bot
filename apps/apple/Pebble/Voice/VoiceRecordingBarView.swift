import SwiftUI

struct VoiceRecordingBarView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    let controller: VoiceInputController
    let accent: Color
    var accentText: Color? = nil
    let onCancel: () -> Void
    let onDone: () -> Void

    var body: some View {
        let isBackgroundPolishOnly = !controller.isBusy && controller.isPolishingInBackground
        VStack(alignment: .leading, spacing: 6) {
            if controller.fallbackNoticeVisible {
                HStack(spacing: 6) {
                    Image(systemName: "info.circle.fill")
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.text2)
                        .accessibilityHidden(true)
                    Text(hub.t(controller.fallbackNoticeKey))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.text2)
                        .lineLimit(2)
                }
            }
            if let peer = controller.backupHostNoticePeer, !peer.isEmpty {
                HStack(spacing: 6) {
                    Image(systemName: "info.circle.fill")
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.text2)
                        .accessibilityHidden(true)
                    Text(hub.t("voiceAsrBackupHostFallback", ["peer": peer]))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.text2)
                        .lineLimit(2)
                }
            }
            if controller.polishFallbackNoticeVisible {
                HStack(spacing: 6) {
                    Image(systemName: "info.circle.fill")
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.text2)
                        .accessibilityHidden(true)
                    Text(hub.t("voicePolishFallbackNotice"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.text2)
                        .lineLimit(2)
                }
            }

            if isBackgroundPolishOnly {
                HStack(spacing: 8) {
                    ProgressView()
                        .controlSize(platformInlineProgressControlSize)
                    Text(hub.t("voicePolishingInline"))
                        .font(AppFont.font(.caption, weight: .medium))
                        .foregroundStyle(p.text2)
                        .lineLimit(1)
                    Spacer(minLength: 4)
                }
            } else if controller.isBusy {
                HStack(spacing: 10) {
                    VoiceLevelBars(controller: controller, accent: accent)
                        .frame(width: 24, height: 18)
                        .accessibilityHidden(true)

                    VStack(alignment: .leading, spacing: 2) {
                        HStack(spacing: 6) {
                            Text(statusText)
                                .font(AppFont.font(.secondary, weight: .semibold))
                                .foregroundStyle(controller.isCancelPending ? p.danger : p.text)
                            Text(controller.activeEngineBadge)
                                .font(AppFont.font(.caption, weight: .semibold))
                                .foregroundStyle(p.text2)
                                .padding(.horizontal, 6)
                                .padding(.vertical, 2)
                                .background(p.s1, in: Capsule())
                        }
                        if !controller.partialText.isEmpty {
                            Text(controller.partialText)
                                .font(AppFont.font(.secondary))
                                .foregroundStyle(p.text)
                                .lineLimit(2)
                        } else if controller.isRecording {
                            Text(recordingHintText)
                                .font(AppFont.font(.caption))
                                .foregroundStyle(controller.isCancelPending ? p.danger : p.mute)
                                .lineLimit(1)
                        }
                    }

                    Spacer(minLength: 6)

                    // Show explicit × / ✓ modal actions ONLY in hands-free locked tap mode.
                    // In hold-to-talk mode, hiding ×/✓ eliminates mental-model conflict:
                    // releasing immediately commits, sliding up cancels.
                    if controller.isRecording && controller.recordingMode == .lockedTap {
                        Button(action: onCancel) {
                            Image(systemName: "xmark")
                                .font(AppFont.font(.secondary, weight: .semibold))
                                .foregroundStyle(p.text2)
                                .frame(width: 28, height: 28)
                                .background(p.s1, in: Circle())
                                .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                                .contentShape(Circle())
                                .accessibilityHidden(true)
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel(hub.t("cancel"))
                        .accessibilityIdentifier("voice.recording.cancelZone")
                        .help(hub.t("cancel"))

                        Button(action: onDone) {
                            Image(systemName: "checkmark")
                                .font(AppFont.font(.secondary, weight: .bold))
                                .foregroundStyle(accentText ?? contrastText(colorToHex(accent) ?? "#171717"))
                                .frame(width: 28, height: 28)
                                .background(accent, in: Circle())
                                .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                                .contentShape(Circle())
                                .accessibilityHidden(true)
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel(hub.t("done"))
                        .accessibilityIdentifier("voice.recording.stopButton")
                        .help(hub.t("done"))
                    } else if controller.state == .transcribing || controller.state == .polishing {
                        ProgressView()
                            .controlSize(platformInlineProgressControlSize)
                    }
                }
            }
        }
        .padding(.horizontal, 12)
        .padding(.vertical, isBackgroundPolishOnly ? 6 : 9)
        .background(
            RoundedRectangle(cornerRadius: 16, style: .continuous)
                .fill(controller.isCancelPending ? p.danger.opacity(0.08) : p.card)
        )
        .overlay(
            RoundedRectangle(cornerRadius: 16, style: .continuous)
                .stroke(controller.isCancelPending ? p.danger.opacity(0.55) : p.s2, lineWidth: 1)
        )
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("voice.recording.bar")
    }

    private var recordingHintText: String {
        if controller.recordingMode == .lockedTap {
            return hub.t("voiceTapDoneHint")
        }
        return controller.isCancelPending
            ? hub.t("voiceReleaseToCancel")
            : hub.t("voiceReleaseToFinishSlideCancel")
    }

    private var statusText: String {
        if controller.isCancelPending {
            return hub.t("voiceReleaseToCancel")
        }
        switch controller.state {
        case .listening:
            return hub.t("voiceListening")
        case .transcribing:
            return hub.t("voiceTranscribing")
        case .polishing:
            return hub.t("voicePolishPolishing")
        case .error(let msg):
            return msg
        case .idle:
            return ""
        }
    }
}

private struct VoiceLevelBars: View {
    @Environment(\.palette) private var p
    let controller: VoiceInputController
    let accent: Color

    var body: some View {
        let level = controller.audioLevel
        let tint = controller.isCancelPending ? p.danger : accent
        HStack(spacing: 2.5) {
            ForEach(0..<4, id: \.self) { idx in
                let scale = factor(for: idx)
                let scaleY = CGFloat(min(1.0, max(0.22, level * scale)))
                Capsule()
                    .fill(tint)
                    .frame(width: 3, height: 18)
                    .scaleEffect(y: scaleY, anchor: .center)
            }
        }
        .animation(.easeOut(duration: 0.08), value: level)
    }

    private func factor(for index: Int) -> Double {
        switch index {
        case 0: return 0.72
        case 1: return 1.15
        case 2: return 0.92
        default: return 0.65
        }
    }
}
