import SwiftUI

struct StageTerminalView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    var terminalId: String
    var isActive: Bool

    @State private var controller = TerminalSurfaceController()
    @State private var handingBack = false

    private var session: TerminalSession? {
        hub.terminalsById[terminalId]
    }

    private var subtitleText: String {
        let parts = [session?.target ?? "local", session?.cwd ?? ""].filter { !$0.isEmpty }
        return parts.isEmpty ? hub.t("stageTerminalTab") : parts.joined(separator: " · ")
    }

    private var isLive: Bool {
        controller.connected && controller.exitCode == nil
    }

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 8) {
                HStack(spacing: 6) {
                    Circle()
                        .fill(isLive ? p.sageInk : p.mute)
                        .frame(width: 6, height: 6)
                        .accessibilityHidden(true)
                    Text(subtitleText)
                        .font(AppFont.font(.caption, design: .monospaced))
                        .foregroundStyle(p.mute)
                        .lineLimit(1)
                        .truncationMode(.middle)
                    if let code = controller.exitCode {
                        Text(hub.t("terminalExited", ["code": "\(code)"]))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                            .lineLimit(1)
                    }
                }
                .frame(minWidth: 0, maxWidth: .infinity, alignment: .leading)

                HStack(spacing: 6) {
                    if !controller.connected && controller.exitCode == nil {
                        Button(hub.t("terminalReconnect")) {
                            controller.reconnect()
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                    }

                    Button(hub.t("terminalHandback")) {
                        Task { await performHandback() }
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .disabled(handingBack)
                    .accessibilityLabel(hub.t("terminalHandbackHint"))
                    .help(hub.t("terminalHandbackHint"))

                    Button {
                        controller.clear()
                    } label: {
                        Image(systemName: "trash")
                            .font(AppFont.font(.caption, weight: .semibold))
                            .foregroundStyle(p.mute)
                            .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel(hub.t("terminalClear"))
                    .help(hub.t("terminalClear"))
                }
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 4)
            .background(p.card)

            Rectangle().fill(p.s2).frame(height: 0.5)

            TerminalSurfaceView(controller: controller, isActive: isActive)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .background(p.stage)

            if platformIsTouch {
                HStack(spacing: 4) {
                    ScrollView(.horizontal, showsIndicators: false) {
                        HStack(spacing: 6) {
                            touchKeyButton("Ctrl+C", seq: "\u{03}")
                            touchKeyButton("Tab", seq: "\t")
                            touchKeyButton("Esc", seq: "\u{1B}")
                            touchKeyButton("↑", seq: "\u{1B}[A")
                            touchKeyButton("↓", seq: "\u{1B}[B")
                        }
                        .padding(.leading, 10)
                        .padding(.trailing, 4)
                        .padding(.vertical, 6)
                    }

                    Button {
                        controller.blur()
                        hubDismissKeyboard()
                    } label: {
                        Image(systemName: "keyboard.chevron.compact.down")
                            .font(AppFont.font(.secondary, weight: .semibold))
                            .foregroundStyle(p.stageText)
                            .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                            .background(p.stageText.opacity(0.14), in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .padding(.trailing, 10)
                    .accessibilityLabel(hub.t("terminalHideKeyboard"))
                    .help(hub.t("terminalHideKeyboard"))
                }
                .background(p.stagePill.ignoresSafeArea(edges: .bottom))
            }
        }
        .background(p.stage.ignoresSafeArea(edges: .bottom))
        .hubIgnoreUndockedKeyboard()
        .onAppear {
            if let req = try? hub.terminalWSRequest(termId: terminalId) {
                controller.connect(request: req)
            }
            controller.setActive(isActive)
        }
        .onChange(of: isActive) { _, nowActive in
            controller.setActive(nowActive)
            if nowActive {
                controller.fit()
                if !platformIsTouch {
                    controller.focus()
                }
            } else {
                controller.blur()
                hubDismissKeyboard()
            }
        }
        .onDisappear {
            controller.setActive(false)
            controller.blur()
            controller.disconnect()
        }
    }

    @ViewBuilder
    private func touchKeyButton(_ label: String, seq: String) -> some View {
        Button {
            controller.sendInput(seq)
        } label: {
            Text(label)
                .font(AppFont.font(.caption, weight: .semibold, design: .monospaced))
                .foregroundStyle(p.stageText)
                .padding(.horizontal, 10)
                .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                .background(p.stageText.opacity(0.14), in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
    }

    private func performHandback() async {
        guard !handingBack else { return }
        handingBack = true
        defer { handingBack = false }
        let selection = await controller.getSelection()
        do {
            _ = try await hub.handbackTerminalSession(termId: terminalId, selection: selection)
            hub.showToast(hub.t("terminalHandbackDone"))
        } catch {
            hub.showToast(errText(error, hub.t("terminalCreateFailed")))
        }
    }
}
