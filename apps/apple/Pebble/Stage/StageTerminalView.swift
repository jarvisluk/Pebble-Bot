import SwiftUI

struct StageTerminalView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    var terminalId: String
    var isActive: Bool
    var switchingTarget: Bool = false
    var onSelectTarget: ((String) -> Void)? = nil
    @State private var controller = TerminalSurfaceController()
    @StateObject private var softKeyboard = PebbleSoftKeyboardObserver()
    @State private var handingBack = false
    @State private var keyTapSeq = 0

    private var shouldShowTouchKeyBar: Bool {
        PebbleSoftKeyboardGeometry.shouldShowAccessoryBar(
            isTouchPlatform: platformIsTouch,
            isTabActive: isActive,
            isReadOnly: false,
            isSceneActive: scenePhase == .active,
            isSoftKeyboardVisible: softKeyboard.isVisible,
            isInputFocused: controller.isInputFocused
        )
    }

    private var session: TerminalSession? { hub.terminalsById[terminalId] }
    private var currentTargetId: String {
        let raw = (session?.target ?? "local").trimmingCharacters(in: .whitespacesAndNewlines)
        return raw.isEmpty ? "local" : raw
    }
    private var targetOptions: [TerminalTarget] {
        let fallbackName = (session?.targetName?.isEmpty == false ? session!.targetName! : hub.selfDeviceDisplayName)
        let base: [TerminalTarget] = hub.terminalTargets.isEmpty
            ? [TerminalTarget(id: currentTargetId, name: fallbackName.isEmpty ? currentTargetId : fallbackName, local: currentTargetId == "local", hostId: hub.serverInfo?.hostId, os: nil, arch: nil, online: true, kind: nil)]
            : hub.terminalTargets
        if base.contains(where: { $0.id == currentTargetId }) { return base }
        return base + [TerminalTarget(id: currentTargetId, name: fallbackName.isEmpty ? currentTargetId : fallbackName, local: currentTargetId == "local", hostId: nil, os: nil, arch: nil, online: true, kind: nil)]
    }
    private var currentTargetLabel: String {
        if let matched = targetOptions.first(where: { $0.id == currentTargetId }) {
            return matched.name
        }
        if let name = session?.targetName, !name.isEmpty { return name }
        if currentTargetId == "local", !hub.selfDeviceDisplayName.isEmpty { return hub.selfDeviceDisplayName }
        return currentTargetId.hasPrefix("host:") ? String(currentTargetId.dropFirst(5)) : currentTargetId
    }
    private var cwdText: String { (session?.cwd ?? "").trimmingCharacters(in: .whitespacesAndNewlines) }
    private var isDisconnected: Bool {
        session?.status == "disconnected" || !(controller.disconnectReason ?? "").isEmpty
    }
    private var disconnectedLabel: String {
        let reason = controller.disconnectReason ?? session?.disconnectReason ?? ""
        return reason == "host_offline" ? hub.t("terminalHostOffline") : hub.t("terminalDisconnected")
    }
    private var isLive: Bool { controller.connected && controller.exitCode == nil && !isDisconnected }

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 8) {
                HStack(spacing: 6) {
                    Circle().fill(isLive ? p.sageInk : p.mute).frame(width: 6, height: 6).accessibilityHidden(true)
                    Menu {
                        ForEach(targetOptions) { item in
                            Button {
                                if item.id != currentTargetId { onSelectTarget?(item.id) }
                            } label: {
                                let label = item.name
                                if item.id == currentTargetId { Label(label, systemImage: "checkmark") } else { Text(label) }
                            }
                        }
                    } label: {
                        HStack(spacing: 4) {
                            Text(switchingTarget ? hub.t("terminalSwitchingTarget") : currentTargetLabel)
                                .font(AppFont.font(.caption, weight: .semibold))
                                .lineLimit(1)
                            Image(systemName: "chevron.up.chevron.down")
                                .font(AppFont.font(.caption, weight: .semibold))
                                .accessibilityHidden(true)
                        }
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .disabled(switchingTarget || onSelectTarget == nil || targetOptions.count <= 1)
                    .accessibilityLabel(hub.t("terminalTargetLabel"))
                    .help(hub.t("terminalTargetLabel"))

                    if !cwdText.isEmpty {
                        Text(cwdText)
                            .font(AppFont.font(.caption, design: .monospaced))
                            .foregroundStyle(p.mute)
                            .lineLimit(1)
                            .truncationMode(.middle)
                    }
                    if isDisconnected {
                        Text(disconnectedLabel)
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.danger)
                            .lineLimit(1)
                    } else if let code = controller.exitCode {
                        Text(hub.t("terminalExited", ["code": "\(code)"]))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                            .lineLimit(1)
                    } else if !controller.connected {
                        Text(hub.t("terminalDisconnected"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                            .lineLimit(1)
                    }
                }
                .frame(minWidth: 0, maxWidth: .infinity, alignment: .leading)

                HStack(spacing: 6) {
                    if (!controller.connected || isDisconnected) && controller.exitCode == nil {
                        Button(hub.t("terminalReconnect")) {
                            if isDisconnected, let onSelectTarget {
                                onSelectTarget(currentTargetId)
                            } else {
                                controller.reconnect()
                            }
                        }
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                    }
                    if !platformIsTouch {
                        Button {
                            controller.copySelectionToClipboard(fallbackToVisible: true)
                        } label: {
                            Image(systemName: "doc.on.doc")
                                .font(AppFont.font(.caption, weight: .semibold))
                                .foregroundStyle(controller.hasSelection ? p.accent : p.mute)
                                .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel(hub.t("terminalCopy"))
                        .help("\(hub.t("terminalCopy")) (⌘C)")

                        Button {
                            controller.pasteFromClipboard()
                        } label: {
                            Image(systemName: "doc.on.clipboard")
                                .font(AppFont.font(.caption, weight: .semibold))
                                .foregroundStyle(p.mute)
                                .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel(hub.t("terminalPaste"))
                        .help("\(hub.t("terminalPaste")) (⌘V)")
                    }
                    Button(hub.t("terminalHandback")) {
                        Task { await performHandback() }
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .disabled(handingBack)
                    .accessibilityLabel(hub.t("terminalHandbackHint"))
                    .help(hub.t("terminalHandbackHint"))

                    Button { controller.clear() } label: {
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

            if shouldShowTouchKeyBar {
                HStack(spacing: 4) {
                    ScrollView(.horizontal, showsIndicators: false) {
                        HStack(spacing: 6) {
                            touchActionButton(hub.t("terminalPaste"), systemImage: "doc.on.clipboard") {
                                controller.pasteFromClipboard()
                            }
                            touchActionButton(hub.t("terminalCopy"), systemImage: "doc.on.doc", highlighted: controller.hasSelection) {
                                controller.copySelectionToClipboard(fallbackToVisible: true)
                            }
                            touchKeyButton("Ctrl+C", seq: "\u{03}")
                            touchKeyButton("Tab", seq: "\t")
                            touchKeyButton("Esc", seq: "\u{1B}")
                            touchKeyButton("↑", seq: "\u{1B}[A")
                            touchKeyButton("↓", seq: "\u{1B}[B")
                            touchKeyButton("←", seq: "\u{1B}[D")
                            touchKeyButton("→", seq: "\u{1B}[C")
                            touchKeyButton("Ctrl+D", seq: "\u{04}")
                            touchKeyButton("Ctrl+L", seq: "\u{0C}")
                            touchKeyButton("Ctrl+Z", seq: "\u{1A}")
                        }
                        .padding(.leading, 10)
                        .padding(.trailing, 4)
                        .padding(.vertical, 6)
                    }
                    Button {
                        keyTapSeq += 1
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
                .sensoryFeedback(.impact(flexibility: .soft, intensity: 0.5), trigger: keyTapSeq)
                .transition(.move(edge: .bottom).combined(with: .opacity))
            }
        }
        .animation(reduceMotion ? nil : .easeOut(duration: softKeyboard.animationDuration), value: shouldShowTouchKeyBar)
        .background(p.stage.ignoresSafeArea(edges: .bottom))
        .hubIgnoreUndockedKeyboard()
        .onAppear {
            wireFeedback()
            if let req = try? hub.terminalWSRequest(termId: terminalId) { controller.connect(request: req) }
            controller.setActive(isActive)
            if isActive {
                controller.fit()
                if !platformIsTouch { controller.focus() }
            }
            Task { await hub.refreshTerminalTargets() }
        }
        .onChange(of: isActive) { _, nowActive in
            controller.setActive(nowActive)
            if nowActive {
                controller.fit()
                if !platformIsTouch { controller.focus() }
            } else {
                controller.blur()
                hubDismissKeyboard()
            }
        }
        .onChange(of: scenePhase) { _, next in
            if next != .active {
                controller.blur()
                hubDismissKeyboard()
            }
        }
        .onChange(of: softKeyboard.isVisible) { wasVisible, nowVisible in
            if wasVisible && !nowVisible && isActive {
                controller.blur()
            }
        }
        .onDisappear {
            controller.onCopyFeedback = nil
            controller.onPasteFeedback = nil
            controller.setActive(false)
            controller.blur()
            controller.disconnect()
        }
    }

    private func wireFeedback() {
        controller.onCopyFeedback = { [hub] outcome in
            switch outcome {
            case .copiedSelection:
                hub.showToast(hub.t("copied"))
            case .copiedVisible:
                hub.showToast(hub.t("terminalCopiedVisible"))
            case .nothingToCopy:
                hub.showToast(hub.t("terminalNothingToCopy"))
            }
        }
        controller.onPasteFeedback = { [hub] outcome in
            switch outcome {
            case .pasted:
                break
            case .emptyClipboard:
                hub.showToast(hub.t("terminalClipboardEmpty"))
            }
        }
    }

    @ViewBuilder private func touchKeyButton(_ label: String, seq: String) -> some View {
        Button {
            keyTapSeq += 1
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

    @ViewBuilder private func touchActionButton(_ label: String, systemImage: String, highlighted: Bool = false, action: @escaping () -> Void) -> some View {
        Button {
            keyTapSeq += 1
            action()
        } label: {
            HStack(spacing: 4) {
                Image(systemName: systemImage)
                    .font(AppFont.font(.caption, weight: .semibold))
                Text(label)
                    .font(AppFont.font(.caption, weight: .semibold))
            }
            .foregroundStyle(highlighted ? p.accent : p.stageText)
            .padding(.horizontal, 10)
            .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
            .background(
                (highlighted ? p.accent.opacity(0.22) : p.stageText.opacity(0.14)),
                in: RoundedRectangle(cornerRadius: 8, style: .continuous)
            )
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(label)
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
