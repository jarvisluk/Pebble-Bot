import SwiftUI

struct BotDetailView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    @Environment(\.hubWindowVisible) private var windowVisible
    @ScaledMetric(relativeTo: .caption) private var expandIconSize: CGFloat = 28
    var botId: String
    @Binding var isPresented: Bool

    @State private var previewGrid = DesktopGridClient()
    @State private var selectedPreviewTarget: String? = nil
    @State private var viewerClientId = "apple-side-\(UUID().uuidString.prefix(8))"

    private var effectiveTarget: String {
        if let manual = selectedPreviewTarget, !manual.isEmpty {
            return manual
        }
        if let to = hub.takeovers.first(where: { $0.botId == botId }), let t = to.target, !t.isEmpty {
            return t
        }
        if let bound = hub.bots.first(where: { $0.id == botId })?.desktopTarget, !bound.isEmpty {
            return bound
        }
        let active = hub.activeDesktopTarget.target
        return active.isEmpty ? "local" : active
    }

    private var previewImage: PlatformImage? {
        previewGrid.images[effectiveTarget] ?? previewGrid.images.values.first
    }

    private var previewState: String {
        previewGrid.states[effectiveTarget] ?? previewGrid.states.values.first ?? "connecting"
    }

    private var targetBadgeLabel: String {
        if let matched = hub.desktopTargets.first(where: { $0.id == effectiveTarget }), let name = matched.name, !name.isEmpty {
            return name
        }
        return effectiveTarget
    }

    private var previewAspectRatio: CGFloat {
        16.0 / 10.0
    }

    private var currentBot: BotStatus? {
        hub.bots.first { $0.id == botId }
    }

    @ViewBuilder
    private var botContextSummaryCard: some View {
        if let session = currentBot?.session,
           let fillState = computeContextFillState(
               session: session,
               fallbackWindowTokens: hub.effectiveContextWindowTokens(for: botId)
           ) {
            VStack(alignment: .leading, spacing: 8) {
                ViewThatFits(in: .horizontal) {
                    HStack(alignment: .center, spacing: 8) {
                        Text(hub.t("ctxCurrentContext"))
                            .font(AppFont.font(.secondary, weight: .semibold))
                            .foregroundStyle(p.text)
                        Spacer(minLength: 8)
                        ContextFillBadgeView(
                            session: session,
                            botId: botId,
                            compactMode: false,
                            showThermalDot: false
                        )
                    }
                    VStack(alignment: .leading, spacing: 6) {
                        Text(hub.t("ctxCurrentContext"))
                            .font(AppFont.font(.secondary, weight: .semibold))
                            .foregroundStyle(p.text)
                        ContextFillBadgeView(
                            session: session,
                            botId: botId,
                            compactMode: false,
                            showThermalDot: false
                        )
                    }
                }
                ContextFillBarView(state: fillState)
                if hub.showContextStatsInChat(for: botId) {
                    ContextThermalStatusRow(session: session, botId: botId)
                }
            }
            .padding(.horizontal, 14)
            .padding(.vertical, 10)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(p.card, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
        }
    }

    private var panelScrollBody: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 18) {
                botContextSummaryCard
                desktopPreviewCard
                RoutinesSection(
                    botId: botId,
                    onSelectTask: { taskId, title in
                        router.openTask(botId: botId, taskId: taskId, title: title)
                    }
                )
                BotTasksSection(
                    botId: botId,
                    isActive: isPresented,
                    onSelectTask: { task in
                        router.openTask(botId: botId, task: task)
                    }
                )
            }
            .padding(.horizontal, 16)
            .padding(.top, platformInspectorUsesWindowToolbarTitle ? 10 : 6)
            .padding(.bottom, 24)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .scrollDismissesKeyboard(.interactively)
        .hubChatTopScrollEdge(fadeColor: p.page)
        .background(p.page.ignoresSafeArea())
    }

    var body: some View {
        Group {
            if platformInspectorUsesWindowToolbarTitle {
                panelScrollBody
                    .hubInspectorToolbarTitle(isPresented ? hub.t("rightPanelTitle") : nil)
            } else {
                HubSheetScaffold(
                    title: hub.t("rightPanelTitle"),
                    onClose: { isPresented = false },
                    enableCancelShortcut: false
                ) {
                    panelScrollBody
                }
            }
        }
        .onChange(of: botId) { _, _ in
            selectedPreviewTarget = nil
        }
        .task(id: "\(botId)-\(isPresented)-\(hub.isConnected)") {
            guard isPresented, hub.isConnected else { return }
            // 让原生 inspector 滑入动画先平滑落定，避免首帧并发网络与重绘抢占主线程。
            try? await Task.sleep(for: .milliseconds(280))
            guard !Task.isCancelled, isPresented, hub.isConnected else { return }
            _ = try? await hub.refreshDesktopTargets()
            _ = try? await hub.fetchRoutines(botId)
        }
        .task(id: "\(botId)-\(isPresented)-\(hub.isConnected)-\(windowVisible)-\(effectiveTarget)-viewer") {
            guard isPresented, windowVisible, hub.isConnected else {
                let cid = viewerClientId
                await hub.reportViewerFocus(clientId: cid, clear: true)
                return
            }
            try? await Task.sleep(for: .milliseconds(320))
            while !Task.isCancelled && isPresented {
                await hub.reportViewerFocus(
                    clientId: viewerClientId,
                    botId: botId,
                    mode: "single",
                    target: effectiveTarget,
                    name: targetBadgeLabel
                )
                try? await Task.sleep(nanoseconds: 45_000_000_000)
            }
        }
        .task(id: "\(botId)-\(isPresented)-\(hub.isConnected)-\(windowVisible)-\(effectiveTarget)-\(hub.baseURL)-\(hub.authToken)") {
            guard isPresented, windowVisible, hub.isConnected, let req = hub.makeDesktopGridWSRequest() else {
                previewGrid.disconnect()
                return
            }
            try? await Task.sleep(for: .milliseconds(300))
            guard !Task.isCancelled, isPresented else { return }
            previewGrid.connect(request: req, targets: [effectiveTarget], maxDim: 640, maxFps: 2.0)
        }
        .onDisappear {
            previewGrid.disconnect()
            let cid = viewerClientId
            Task { await hub.reportViewerFocus(clientId: cid, clear: true) }
        }
    }

    private var desktopPreviewCard: some View {
        let img = previewImage
        let st = previewState
        let statusMessage: String? = switch st {
        case "permission_denied":
            hub.t("deskScreenRecordingDenied")
        case "frozen", "stopped":
            hub.t("stageScreenFrozen")
        case "offline":
            hub.t("deskTargetOffline")
        default:
            nil
        }
        let cardSurface = p.dark ? p.formCard : p.s1
        let shape = RoundedRectangle(cornerRadius: 16, style: .continuous)
        let badgeSize = min(expandIconSize, 36)

        return Button {
            router.openDesktop(effectiveTarget)
        } label: {
            ZStack {
                cardSurface
                if let img {
                    Image(platform: img)
                        .resizable()
                        .aspectRatio(contentMode: .fit)
                }
                if img == nil {
                    VStack(spacing: 6) {
                        if let statusMessage {
                            Image(systemName: "display")
                                .font(AppFont.font(.hero))
                                .foregroundStyle(.secondary)
                            Text(statusMessage)
                                .font(AppFont.font(.caption))
                                .foregroundStyle(.secondary)
                                .multilineTextAlignment(.center)
                                .lineLimit(2)
                                .padding(.horizontal, 12)
                        } else {
                            ProgressView()
                                .tint(p.dark ? .white : .primary)
                        }
                    }
                }
            }
            .frame(minWidth: 0, maxWidth: .infinity)
            .aspectRatio(previewAspectRatio, contentMode: .fit)
            .clipShape(shape)
            .overlay(alignment: .topTrailing) {
                Image(systemName: "arrow.up.left.and.arrow.down.right")
                    .font(AppFont.font(.caption, weight: .semibold))
                    .dynamicTypeSize(...DynamicTypeSize.xLarge)
                    .foregroundStyle(.white)
                    .frame(width: badgeSize, height: badgeSize)
                    .background(.black.opacity(0.55), in: Circle())
                    .overlay(Circle().stroke(.white.opacity(0.22), lineWidth: 0.75))
                    .padding(8)
                    .accessibilityHidden(true)
            }
            .overlay(
                shape.stroke(Color.primary.opacity(p.dark ? 0.12 : 0.08), lineWidth: 0.5)
            )
            .contentShape(shape)
        }
        .buttonStyle(PressStyle())
        .accessibilityLabel(hub.t("remoteDesktop"))
        .overlay(alignment: .bottomLeading) {
            if hub.desktopTargets.count > 1 {
                Menu {
                    ForEach(hub.desktopTargets, id: \.id) { tr in
                        let lbl = (tr.name?.isEmpty == false ? tr.name! : tr.id)
                        Button {
                            selectedPreviewTarget = tr.id
                        } label: {
                            if effectiveTarget == tr.id {
                                Label(lbl, systemImage: "checkmark")
                            } else {
                                Text(lbl)
                            }
                        }
                    }
                    Divider()
                    Button {
                        let tab = StageStateOps.desktopGridTab(title: hub.t("stageAllScreens"))
                        router.openStage(botId: botId, tab: tab, replaceNew: false)
                    } label: {
                        Label(hub.t("stageAllScreens"), systemImage: "square.grid.2x2")
                    }
                } label: {
                    HStack(spacing: 4) {
                        Text(targetBadgeLabel)
                            .lineLimit(1)
                        Image(systemName: "chevron.up.chevron.down")
                            .font(AppFont.font(.caption, weight: .semibold))
                            .imageScale(.small)
                    }
                    .font(AppFont.font(.caption, weight: .medium))
                    .foregroundStyle(.white)
                    .padding(.horizontal, 9)
                    .padding(.vertical, 4)
                    .background(.black.opacity(0.60), in: Capsule())
                    .padding(8)
                    .frame(minWidth: platformMinHitTarget, alignment: .bottomLeading)
                    .hubCompactPillHitTarget()
                }
                .buttonStyle(.plain) // nativecheck:allow
                .hubHoverEffect()
                .accessibilityLabel(hub.t("botDesktopTarget"))
                .accessibilityValue(targetBadgeLabel)
            } else if effectiveTarget != "local" {
                Text(targetBadgeLabel)
                    .font(AppFont.font(.caption, weight: .medium))
                    .foregroundStyle(.white)
                    .lineLimit(1)
                    .padding(.horizontal, 9)
                    .padding(.vertical, 4)
                    .background(.black.opacity(0.60), in: Capsule())
                    .padding(8)
            }
        }
    }
}
