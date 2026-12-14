import SwiftUI

struct UnboxPermissionsView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.hubWindowVisible) private var windowVisible

    var onBack: (() -> Void)? = nil
    var onSkip: (() -> Void)? = nil
    var backTitleKey: String = "backBtn"
    var continueTitleKey: String? = nil
    var footerInWizard: Bool = false
    var onDone: () -> Void

    private let perms = PermissionsManager.shared
    @State private var advancedOpen = false
    @State private var selectionFeedback = 0
    @State private var successFeedback = 0

    private func locText(_ key: String, fallback: String) -> String {
        let v = hub.t(key)
        return v == key ? fallback : v
    }

    private func statusVisual(_ status: UnboxPermStatus) -> (text: String, color: Color) {
        switch status {
        case .granted:
            return (hub.t("ubPermEnabled"), p.sageInk)
        case .requested:
            return (hub.t("ubPermRequested"), p.sageInk)
        case .unsupported:
            return (hub.t("deskPermUnsupported"), p.mute)
        case .denied, .notDetermined:
            return (hub.t("ubPermNotEnabled"), p.text2)
        }
    }

    var body: some View {
        let maxW: CGFloat = footerInWizard ? 560 : (compact ? 420 : 620)
        VStack(spacing: 0) {
            let mainScroll = ScrollView {
                VStack(spacing: 18) {
                    VStack(spacing: 8) {
                        BotAvatar(
                            id: "assistant",
                            size: compact ? 72 : 64,
                            color: pebbleColor,
                            busy: perms.requesting || perms.guidedAutoChain,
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
                    .padding(.top, (onBack == nil || footerInWizard) ? 20 : 8)

                    if perms.isTranslocatedOrDMG {
                        translocatedBanner
                    }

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
                                    if perms.remoteDesktopItems.isEmpty {
                                        refreshIconButton
                                    }
                                }
                                .padding(.horizontal, 4)

                                itemCard(perms.essentialItems)
                            }
                        }

                        if !perms.qrItems.isEmpty {
                            VStack(alignment: .leading, spacing: 8) {
                                Text(hub.t("ubPermGroupQR"))
                                    .font(AppFont.font(.secondary, weight: .semibold))
                                    .foregroundStyle(p.text2)
                                    .padding(.horizontal, 4)

                                itemCard(perms.qrItems)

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
                .padding(.horizontal, footerInWizard ? 24 : 20)
                .padding(.vertical, 12)
                .frame(maxWidth: .infinity)
            }

            if let onBack, !footerInWizard {
                mainScroll.hubSafeAreaBar(edge: .top, fadeColor: p.page) {
                    HStack {
                        Button(action: onBack) {
                            Label(hub.t(backTitleKey), systemImage: "chevron.left")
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
                .padding(.horizontal, footerInWizard ? 24 : 20)
                .padding(.vertical, 14)
                .frame(maxWidth: .infinity)
                .background(p.page)
        }
        .background(p.page.ignoresSafeArea())
        .sensoryFeedback(.selection, trigger: selectionFeedback)
        .sensoryFeedback(.success, trigger: successFeedback)
        .task {
            perms.fallbackHub = hub
            await perms.refresh()
            perms.startLiveMonitor()
        }
        .onDisappear {
            perms.stopGuidedRemoteAuth()
            perms.stopLiveMonitor()
        }
        .onChange(of: perms.grantSuccessSeq) { _, _ in
            successFeedback += 1
        }
        .onChange(of: scenePhase) { _, phase in
            if phase == .active {
                Task { await perms.refresh(silent: true) }
            }
        }
        .onChange(of: windowVisible) { _, vis in
            if vis {
                Task { await perms.refresh(silent: true) }
            }
        }
        .onReceive(NotificationCenter.default.publisher(for: platformAppDidBecomeActiveNotification)) { _ in
            Task { await perms.refresh(silent: true) }
        }
    }

    private var refreshIconButton: some View {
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

    private var translocatedBanner: some View {
        HStack(alignment: .top, spacing: 10) {
            Image(systemName: "exclamationmark.triangle.fill")
                .font(AppFont.font(.body, weight: .semibold))
                .foregroundStyle(p.busyInk)
                .padding(.top, 2)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 6) {
                Text(hub.t("ubPermTranslocatedTitle"))
                    .font(AppFont.font(.body, weight: .semibold))
                    .foregroundStyle(p.text)
                Text(hub.t("ubPermTranslocatedDesc"))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.text2)
                    .fixedSize(horizontal: false, vertical: true)
                Button(hub.t("ubPermRevealApp")) {
                    selectionFeedback += 1
                    platformRevealRunningAppInFinder()
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
            }
            Spacer(minLength: 0)
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(p.formCard, in: RoundedRectangle(cornerRadius: 18, style: .continuous))
    }

    private func itemCard(_ list: [UnboxPermissionItem]) -> some View {
        VStack(spacing: 0) {
            ForEach(Array(list.enumerated()), id: \.element.id) { idx, item in
                if idx > 0 {
                    Rectangle()
                        .fill(p.s2)
                        .frame(height: 0.5)
                        .padding(.horizontal, 16)
                }
                permissionRow(item, horizontalPad: 16)
            }
        }
        .background(p.formCard, in: RoundedRectangle(cornerRadius: 20, style: .continuous))
    }

    private var remoteDesktopScenarioCard: some View {
        let ready = perms.allRemoteDesktopGranted
        let activeGuidedItem = perms.remoteDesktopItems.first(where: { $0.id == perms.guidedActiveItemId })
        return VStack(alignment: .leading, spacing: 12) {
            HStack(spacing: 8) {
                Text(hub.t("ubPermRemoteTitle"))
                    .font(AppFont.font(.cardTitle, weight: .semibold))
                    .foregroundStyle(p.text)
                Spacer(minLength: 8)
                StatusIndicator(
                    text: ready
                        ? hub.t("ubPermRemoteAllReady")
                        : hub.t("ubPermRemoteProgress", [
                            "granted": perms.remoteDesktopGrantedCount,
                            "total": perms.remoteDesktopItems.count,
                        ]),
                    color: ready ? p.sageInk : p.text2
                )
                refreshIconButton
            }

            Text(hub.t("ubPermRemoteDesc"))
                .font(AppFont.font(.secondary))
                .foregroundStyle(p.text2)
                .fixedSize(horizontal: false, vertical: true)

            if perms.guidedAutoChain, let activeGuidedItem {
                let activeName = locText(activeGuidedItem.titleKey, fallback: activeGuidedItem.fallbackTitle)
                HStack(spacing: 10) {
                    ProgressView()
                        .controlSize(platformInlineProgressControlSize)
                    Text(hub.t("ubPermGuidedActive", ["name": activeName]))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.text)
                        .fixedSize(horizontal: false, vertical: true)
                    Spacer(minLength: 6)
                    Button(hub.t("ubPermGuidedStop")) {
                        selectionFeedback += 1
                        perms.stopGuidedRemoteAuth()
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                }
                .padding(12)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(p.s1, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
            } else if !ready && perms.hasPromptableRemoteDesktop {
                FlowLayout(spacing: 8) {
                    Button(hub.t("ubPermRemoteEnableBtn")) {
                        selectionFeedback += 1
                        Task { await perms.startGuidedRemoteAuth() }
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(p.accent)
                    .hubProminentForeground(disabled: perms.requesting)
                    .controlSize(platformControlSize)
                    .disabled(perms.requesting)

                    if perms.hasAnyNeedsRestart {
                        Button(hub.t("deskPermApplyNow")) {
                            selectionFeedback += 1
                            Task { await perms.reloadServiceNow() }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .disabled(perms.busyItemId == "reload")
                    }
                }
            } else if perms.hasAnyNeedsRestart {
                Button(hub.t("deskPermApplyNow")) {
                    selectionFeedback += 1
                    Task { await perms.reloadServiceNow() }
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
                .disabled(perms.busyItemId == "reload")
            }

            VStack(spacing: 0) {
                ForEach(perms.remoteDesktopItems) { item in
                    Rectangle()
                        .fill(p.s2)
                        .frame(height: 0.5)
                    permissionRow(item, horizontalPad: 0)
                }
            }
            .padding(.top, 2)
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
                    permissionRow(item, horizontalPad: 0)
                }
            }
        }
        .padding(16)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(p.formCard, in: RoundedRectangle(cornerRadius: 20, style: .continuous))
    }

    @ViewBuilder
    private func permissionRow(_ item: UnboxPermissionItem, horizontalPad: CGFloat = 16) -> some View {
        let st = statusVisual(item.status)
        let rowBusy = perms.requesting || perms.busyItemId == item.id
        let resolved = item.status == .granted || item.status == .requested
        let purpose = item.shortPurposeKey.map { locText($0, fallback: "") } ?? ""
        let attempted = perms.hasAttempted(item)
        let canReset = perms.canResetTCC(for: item)
        let isGuidedTarget = perms.guidedAutoChain && perms.guidedActiveItemId == item.id

        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 8) {
                HStack(spacing: 6) {
                    Text(locText(item.titleKey, fallback: item.fallbackTitle))
                        .font(AppFont.font(.body, weight: .semibold))
                        .foregroundStyle(p.text)
                    if !purpose.isEmpty {
                        Text("· \(purpose)")
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(p.text2)
                            .lineLimit(1)
                    }
                }
                Spacer(minLength: 8)
                StatusIndicator(
                    text: isGuidedTarget && !resolved ? hub.t("ubPermAutoDetecting") : st.text,
                    color: isGuidedTarget && !resolved ? p.busyInk : st.color
                )
            }

            if !resolved {
                Text(locText(item.descKey, fallback: item.fallbackDesc))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.text2)
                    .fixedSize(horizontal: false, vertical: true)

                if canReset {
                    Text(hub.t("deskPermResetHint"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .fixedSize(horizontal: false, vertical: true)
                }

                if item.canPrompt || item.canOpenSettings {
                    FlowLayout(spacing: 8) {
                        if item.canPrompt && !attempted && item.status != .denied {
                            Button(hub.t("ubPermEnableBtn")) {
                                selectionFeedback += 1
                                Task { await perms.requestItem(item, openSettings: false) }
                            }
                            .buttonStyle(.borderedProminent)
                            .tint(p.accent)
                            .hubProminentForeground(disabled: rowBusy)
                            .controlSize(platformControlSize)
                            .disabled(rowBusy)

                            if item.canOpenSettings && item.group == .remoteDesktop {
                                Button(hub.t("deskPermOpenSettings")) {
                                    selectionFeedback += 1
                                    Task { await perms.requestItem(item, openSettings: true) }
                                }
                                .buttonStyle(.bordered)
                                .controlSize(platformControlSize)
                                .disabled(rowBusy)
                            }
                        } else if item.canOpenSettings {
                            Button(hub.t("deskPermOpenSettings")) {
                                selectionFeedback += 1
                                Task { await perms.requestItem(item, openSettings: true) }
                            }
                            .buttonStyle(.borderedProminent)
                            .tint(p.accent)
                            .hubProminentForeground(disabled: rowBusy)
                            .controlSize(platformControlSize)
                            .disabled(rowBusy)

                            if item.canPrompt && item.group == .remoteDesktop {
                                Button(hub.t("deskPermRequest")) {
                                    selectionFeedback += 1
                                    Task { await perms.requestItem(item, openSettings: false) }
                                }
                                .buttonStyle(.bordered)
                                .controlSize(platformControlSize)
                                .disabled(rowBusy)
                            }
                        }

                        if canReset {
                            Button(hub.t("deskPermResetRetry")) {
                                selectionFeedback += 1
                                Task { await perms.requestItem(item, openSettings: false, reset: true) }
                            }
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                            .disabled(rowBusy)
                        }
                    }
                    .padding(.top, 2)
                }
            }
        }
        .padding(.horizontal, horizontalPad)
        .padding(.vertical, resolved ? 11 : 14)
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    @ViewBuilder
    private func footerBar(maxW: CGFloat) -> some View {
        let continueTitle = continueTitleKey.map { hub.t($0) } ?? hub.t("ubContinue")
        if perms.autoAdvanceOnGrantAll && !footerInWizard {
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
                        Text(perms.hasPromptableUngranted ? hub.t("ubPermGrantAllContinue") : continueTitle)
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
        } else if footerInWizard {
            HStack(spacing: 12) {
                if let onBack {
                    Button(hub.t("ubPrev"), action: onBack)
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .disabled(perms.requesting)
                } else if let onSkip {
                    Button(hub.t("ubSkip"), action: onSkip)
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .disabled(perms.requesting)
                }
                Text(hub.t("ubPermLaterInSettings"))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                    .lineLimit(1)
                Spacer()
                if onBack != nil, let onSkip {
                    Button(hub.t("ubSkip"), action: onSkip)
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .disabled(perms.requesting)
                }
                Button {
                    successFeedback += 1
                    perms.markUnboxDone()
                    onDone()
                } label: {
                    Text(continueTitle)
                        .font(AppFont.font(.body, weight: .semibold))
                }
                .buttonStyle(.borderedProminent)
                .tint(p.accent)
                .hubProminentForeground(disabled: perms.requesting)
                .controlSize(platformControlSize)
                .disabled(perms.requesting)
            }
            .frame(maxWidth: maxW)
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
                    Text(continueTitle)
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
