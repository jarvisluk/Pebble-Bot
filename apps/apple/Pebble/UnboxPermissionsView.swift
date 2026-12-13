import SwiftUI

struct UnboxPermissionsView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.hubWindowVisible) private var windowVisible

    var onBack: (() -> Void)? = nil
    var onDone: () -> Void

    private let perms = PermissionsManager.shared
    @ScaledMetric(relativeTo: .caption) private var dotSize: CGFloat = 7
    @State private var remoteDetailsOpen = false
    @State private var advancedOpen = false
    @State private var selectionFeedback = 0
    @State private var successFeedback = 0

    private func locText(_ key: String, fallback: String) -> String {
        let v = hub.t(key)
        return v == key ? fallback : v
    }

    private func statusBadge(_ status: UnboxPermStatus) -> (text: String, bg: Color, fg: Color) {
        switch status {
        case .granted:
            return (hub.t("ubPermEnabled"), p.sage, p.sageInk)
        case .requested:
            return (hub.t("ubPermRequested"), p.sage, p.sageInk)
        case .unsupported:
            return (hub.t("deskPermUnsupported"), p.s1, p.mute)
        case .denied, .notDetermined:
            return (hub.t("ubPermNotEnabled"), p.s1, p.text2)
        }
    }

    var body: some View {
        let maxW: CGFloat = compact ? 420 : 620
        VStack(spacing: 0) {
            let mainScroll = ScrollView {
                VStack(spacing: 20) {
                    VStack(spacing: 10) {
                        BotAvatar(
                            id: "assistant",
                            size: compact ? 72 : 64,
                            color: pebbleColor,
                            busy: perms.requesting,
                            interactive: true
                        )
                        Text(hub.t("ubPermTitle"))
                            .font(AppFont.font(.hero, weight: .bold))
                            .foregroundStyle(p.text)
                            .multilineTextAlignment(.center)
                        Text(hub.t(perms.subtitleKey))
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(p.text2)
                            .multilineTextAlignment(.center)
                    }
                    .padding(.top, onBack == nil ? 24 : 8)

                    if perms.items.isEmpty && perms.loading {
                        ProgressView()
                            .padding(.vertical, 32)
                    } else {
                        if !perms.essentialItems.isEmpty {
                            VStack(alignment: .leading, spacing: 8) {
                                HStack(spacing: 8) {
                                    Text(hub.t("ubPermGroupEssentials"))
                                        .font(AppFont.font(.secondary, weight: .semibold))
                                        .foregroundStyle(p.text2)
                                    Spacer()
                                    Button {
                                        selectionFeedback += 1
                                        Task { await perms.refresh() }
                                    } label: {
                                        Image(systemName: "arrow.clockwise")
                                            .font(AppFont.font(.secondary, weight: .medium))
                                            .foregroundStyle(p.text2)
                                            .hubTouchTarget()
                                    }
                                    .buttonStyle(.plain)
                                    .disabled(perms.loading || perms.requesting)
                                    .accessibilityLabel(hub.t("refresh"))
                                .help(hub.t("refresh"))
                                }
                                .padding(.horizontal, 4)

                                itemCard(perms.essentialItems, multiButton: false)
                            }
                        }

                        if !perms.qrItems.isEmpty {
                            VStack(alignment: .leading, spacing: 8) {
                                Text(hub.t("ubPermGroupQR"))
                                    .font(AppFont.font(.secondary, weight: .semibold))
                                    .foregroundStyle(p.text2)
                                    .padding(.horizontal, 4)

                                itemCard(perms.qrItems, multiButton: false)

                                Text(hub.t("ubPermQRHint"))
                                    .font(AppFont.font(.caption))
                                    .foregroundStyle(p.mute)
                                    .padding(.horizontal, 4)
                            }
                        }

                        if !perms.remoteDesktopItems.isEmpty {
                            remoteDesktopScenarioCard
                        }

                        if !perms.advancedItems.isEmpty {
                            advancedDisclosureCard
                        }
                    }

                    if !perms.feedback.isEmpty {
                        Text(perms.feedback)
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(p.text2)
                            .multilineTextAlignment(.center)
                            .padding(.horizontal, 8)
                    }
                }
                .frame(maxWidth: maxW)
                .padding(.horizontal, 20)
                .padding(.vertical, 12)
                .frame(maxWidth: .infinity)
            }

            if let onBack {
                mainScroll.hubSafeAreaBar(edge: .top, fadeColor: p.page) {
                    HStack {
                        Button(action: onBack) {
                            Label(hub.t("backBtn"), systemImage: "chevron.left")
                                .font(AppFont.font(.body, weight: .medium))
                                .foregroundStyle(p.text2)
                                .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget, alignment: .leading)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        Spacer()
                    }
                    .padding(.horizontal, 20)
                    .padding(.top, 10)
                    .padding(.bottom, 4)
                }
            } else {
                mainScroll
            }

            Rectangle()
                .fill(p.s2)
                .frame(height: 0.5)

            footerBar(maxW: maxW)
                .padding(.horizontal, 20)
                .padding(.vertical, 14)
                .frame(maxWidth: .infinity)
                .background(p.page)
        }
        .background(p.page.ignoresSafeArea())
        .sensoryFeedback(.selection, trigger: selectionFeedback)
        .sensoryFeedback(.success, trigger: successFeedback)
        .task {
            await perms.refresh()
        }
        .onChange(of: scenePhase) { _, phase in
            if phase == .active {
                Task { await perms.refresh() }
            }
        }
        .onChange(of: windowVisible) { _, vis in
            if vis {
                Task { await perms.refresh() }
            }
        }
    }

    private func itemCard(_ list: [UnboxPermissionItem], multiButton: Bool) -> some View {
        VStack(spacing: 0) {
            ForEach(Array(list.enumerated()), id: \.element.id) { idx, item in
                if idx > 0 {
                    Rectangle()
                        .fill(p.s2)
                        .frame(height: 0.5)
                        .padding(.horizontal, 16)
                }
                permissionRow(item, multiButton: multiButton)
            }
        }
        .background(p.formCard, in: RoundedRectangle(cornerRadius: 20, style: .continuous))
    }

    private var remoteDesktopScenarioCard: some View {
        let ready = perms.allRemoteDesktopGranted
        let cols = [GridItem(.adaptive(minimum: 165), spacing: 8)]
        return VStack(alignment: .leading, spacing: 12) {
            HStack(spacing: 8) {
                Text(hub.t("ubPermRemoteTitle"))
                    .font(AppFont.font(.cardTitle, weight: .semibold))
                    .foregroundStyle(p.text)
                Spacer(minLength: 8)
                Tag(
                    text: ready
                        ? hub.t("ubPermRemoteAllReady")
                        : hub.t("ubPermRemoteProgress", [
                            "granted": perms.remoteDesktopGrantedCount,
                            "total": perms.remoteDesktopItems.count,
                        ]),
                    bg: ready ? p.sage : p.s1,
                    fg: ready ? p.sageInk : p.text2
                )
            }

            Text(hub.t("ubPermRemoteDesc"))
                .font(AppFont.font(.secondary))
                .foregroundStyle(p.text2)
                .fixedSize(horizontal: false, vertical: true)

            LazyVGrid(columns: cols, alignment: .leading, spacing: 8) {
                ForEach(perms.remoteDesktopItems) { item in
                    let granted = item.status == .granted || item.status == .requested
                    let purpose = item.shortPurposeKey.map { locText($0, fallback: "") } ?? ""
                    HStack(spacing: 6) {
                        Circle()
                            .fill(granted ? p.sageInk : p.mute)
                            .frame(width: min(dotSize, 12), height: min(dotSize, 12))
                            .accessibilityHidden(true)
                        Text(locText(item.titleKey, fallback: item.fallbackTitle))
                            .font(AppFont.font(.caption, weight: .semibold))
                            .foregroundStyle(granted ? p.sageInk : p.text)
                            .lineLimit(1)
                        if !purpose.isEmpty {
                            Text("· \(purpose)")
                                .font(AppFont.font(.caption))
                                .foregroundStyle(granted ? p.sageInk : p.text2)
                                .lineLimit(1)
                        }
                    }
                    .padding(.horizontal, 10)
                    .padding(.vertical, 6)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(granted ? p.sage : p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                }
            }

            FlowLayout(spacing: 8) {
                if perms.hasPromptableRemoteDesktop {
                    Button(hub.t("ubPermRemoteEnableBtn")) {
                        selectionFeedback += 1
                        remoteDetailsOpen = true
                        Task { await perms.requestRemoteDesktopBundle() }
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(p.accent)
                    .hubProminentForeground(disabled: perms.requesting)
                    .controlSize(platformControlSize)
                    .disabled(perms.requesting)
                }
                Button(remoteDetailsOpen ? hub.t("ubPermHideDetails") : hub.t("ubPermShowDetails")) {
                    selectionFeedback += 1
                    withAnimation(.easeOut(duration: 0.18)) {
                        remoteDetailsOpen.toggle()
                    }
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
            }

            if remoteDetailsOpen {
                VStack(spacing: 0) {
                    ForEach(perms.remoteDesktopItems) { item in
                        Rectangle()
                            .fill(p.s2)
                            .frame(height: 0.5)
                        permissionRow(item, multiButton: true, horizontalPad: 0)
                    }
                }
                .padding(.top, 2)
            }
        }
        .padding(16)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(p.formCard, in: RoundedRectangle(cornerRadius: 20, style: .continuous))
    }

    private var advancedDisclosureCard: some View {
        VStack(alignment: .leading, spacing: 10) {
            Button {
                selectionFeedback += 1
                withAnimation(.easeOut(duration: 0.18)) {
                    advancedOpen.toggle()
                }
            } label: {
                HStack(spacing: 8) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(hub.t("ubPermAdvTitle"))
                            .font(AppFont.font(.body, weight: .semibold))
                            .foregroundStyle(p.text)
                        Text(hub.t("ubPermAdvHint"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.text2)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    Spacer(minLength: 8)
                    Image(systemName: advancedOpen ? "chevron.up" : "chevron.down")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(p.mute)
                        .accessibilityHidden(true)
                }
                .frame(minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityHint(advancedOpen ? hub.t("agentReplyCollapseHint") : hub.t("agentReplyExpandHint"))

            if advancedOpen {
                ForEach(perms.advancedItems) { item in
                    Rectangle()
                        .fill(p.s2)
                        .frame(height: 0.5)
                    permissionRow(item, multiButton: false, horizontalPad: 0)
                }
            }
        }
        .padding(16)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(p.formCard, in: RoundedRectangle(cornerRadius: 20, style: .continuous))
    }

    @ViewBuilder
    private func permissionRow(_ item: UnboxPermissionItem, multiButton: Bool, horizontalPad: CGFloat = 16) -> some View {
        let badge = statusBadge(item.status)
        let rowBusy = perms.requesting || perms.busyItemId == item.id
        let resolved = item.status == .granted || item.status == .requested
        let showPromptSingle = item.canPrompt && item.status == .notDetermined
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                Text(locText(item.titleKey, fallback: item.fallbackTitle))
                    .font(AppFont.font(.body, weight: .semibold))
                    .foregroundStyle(p.text)
                Spacer(minLength: 8)
                Tag(text: badge.text, bg: badge.bg, fg: badge.fg)
            }
            Text(locText(item.descKey, fallback: item.fallbackDesc))
                .font(AppFont.font(.secondary))
                .foregroundStyle(p.text2)
                .fixedSize(horizontal: false, vertical: true)
            if !resolved && (item.canPrompt || item.canOpenSettings) {
                FlowLayout(spacing: 8) {
                    if multiButton {
                        if item.canPrompt {
                            Button(hub.t("deskPermRequest")) {
                                selectionFeedback += 1
                                Task { await perms.requestItem(item, openSettings: false) }
                            }
                            .buttonStyle(.borderedProminent)
                            .tint(p.accent)
                            .hubProminentForeground(disabled: rowBusy)
                            .controlSize(platformControlSize)
                            .disabled(rowBusy)
                        }
                        if item.canOpenSettings {
                            Button(hub.t("deskPermOpenSettings")) {
                                selectionFeedback += 1
                                Task { await perms.requestItem(item, openSettings: true) }
                            }
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                            .disabled(rowBusy)
                        }
                    } else if showPromptSingle {
                        Button(hub.t("ubPermEnableBtn")) {
                            selectionFeedback += 1
                            Task { await perms.requestItem(item, openSettings: false) }
                        }
                        .buttonStyle(.borderedProminent)
                        .tint(p.accent)
                        .hubProminentForeground(disabled: rowBusy)
                        .controlSize(platformControlSize)
                        .disabled(rowBusy)
                    } else if item.canOpenSettings {
                        Button(hub.t("deskPermOpenSettings")) {
                            selectionFeedback += 1
                            Task { await perms.requestItem(item, openSettings: true) }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .disabled(rowBusy)
                    }
                }
                .padding(.top, 2)
            }
        }
        .padding(.horizontal, horizontalPad)
        .padding(.vertical, 14)
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    @ViewBuilder
    private func footerBar(maxW: CGFloat) -> some View {
        if perms.autoAdvanceOnGrantAll {
            VStack(spacing: 10) {
                Button {
                    successFeedback += 1
                    Task {
                        if perms.hasPromptableUngranted {
                            await perms.requestAll()
                        }
                        perms.markUnboxDone()
                        onDone()
                    }
                } label: {
                    HubLoadingLabel(loading: perms.requesting) {
                        Text(perms.hasPromptableUngranted ? hub.t("ubPermGrantAllContinue") : hub.t("ubContinue"))
                            .font(AppFont.font(.body, weight: .semibold))
                            .frame(maxWidth: .infinity)
                    }
                }
                .buttonStyle(.borderedProminent)
                .tint(p.accent)
                .hubProminentForeground(disabled: perms.requesting)
                .controlSize(platformIsTouch ? .large : .regular)
                .disabled(perms.requesting)

                Button {
                    selectionFeedback += 1
                    perms.markUnboxDone()
                    onDone()
                } label: {
                    Text(hub.t("ubPermSkipLater"))
                        .font(AppFont.font(.body, weight: .medium))
                        .frame(maxWidth: .infinity)
                }
                .buttonStyle(.bordered)
                .controlSize(platformIsTouch ? .large : .regular)
                .disabled(perms.requesting)
            }
            .frame(maxWidth: 420)
        } else {
            HStack(spacing: 12) {
                Text(hub.t("ubPermLaterInSettings"))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.text2)
                Spacer()
                Button {
                    successFeedback += 1
                    perms.markUnboxDone()
                    onDone()
                } label: {
                    Text(hub.t("ubContinue"))
                        .font(AppFont.font(.body, weight: .semibold))
                }
                .buttonStyle(.borderedProminent)
                .tint(p.accent)
                .hubProminentForeground(disabled: perms.requesting)
                .controlSize(platformIsTouch ? .large : .regular)
                .disabled(perms.requesting)
            }
            .frame(maxWidth: maxW)
        }
    }
}
