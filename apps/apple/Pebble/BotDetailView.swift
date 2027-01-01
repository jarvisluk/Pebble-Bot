import SwiftUI
enum WorkspacePanelMetrics {
    static let outerHorizontalPadding: CGFloat = 16
    static let cardHorizontalPadding: CGFloat = 16
    static let cardVerticalPadding: CGFloat = 12
    static let cardCornerRadius: CGFloat = 20
    static let sectionSpacing: CGFloat = 18
    static let sectionHeaderSpacing: CGFloat = 6
    static let rowHoverInset: CGFloat = 6
    static let rowInnerHorizontalPadding: CGFloat = cardHorizontalPadding - rowHoverInset
}
struct BotDetailView: View {
    @Environment(HubStore.self) private var hub; @Environment(Router.self) private var router; @Environment(\.palette) private var p; @Environment(\.hubCompact) private var compact; @Environment(\.hubWindowVisible) private var windowVisible; @Environment(\.hubAppActive) private var appActive; @Environment(\.hubDesktopKeepalive) private var desktopKeepalive; @Environment(\.hubDesktopBackgroundPaused) private var desktopBackgroundPaused; @ScaledMetric(relativeTo: .caption) private var expandIconSize: CGFloat = 28; var botId: String; @Binding var isPresented: Bool; @State private var previewImage: PlatformImage? = nil; @State private var previewState: String = "idle"; @State private var previewFetching = false; @State private var previewRefreshSeq = 0; @State private var selectedPreviewTarget: String? = nil; @State private var viewerClientId = "apple-side-\(UUID().uuidString.prefix(8))"; private var effectiveTarget: String { if let manual = selectedPreviewTarget, !manual.isEmpty { return manual }; if let to = hub.takeovers.first(where: { $0.botId == botId }), let t = to.target, !t.isEmpty { return t }; if let bound = hub.bot(for: botId)?.desktopTarget, !bound.isEmpty { return bound }; let active = hub.activeDesktopTarget.target; return active.isEmpty ? "local" : active }; private var isPreviewActive: Bool { isPresented && hub.isConnected && windowVisible && appActive && desktopKeepalive && !desktopBackgroundPaused }
    private var targetBadgeLabel: String { if let matched = hub.desktopTarget(for: effectiveTarget), let name = matched.name, !name.isEmpty { return name }; return effectiveTarget }; private var previewAspectRatio: CGFloat { 16.0 / 10.0 }; private var currentBot: BotStatus? { hub.bot(for: botId) }
    @ViewBuilder private var botContextSummaryCard: some View {
        if let session = currentBot?.session, let fillState = computeContextFillState(session: session, fallbackWindowTokens: hub.effectiveContextWindowTokens(for: botId)) {
            VStack(alignment: .leading, spacing: 8) {
                ViewThatFits(in: .horizontal) {
                    HStack(alignment: .center, spacing: 8) {
                        Text(hub.t("ctxCurrentContext")).font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(p.text)
                        Spacer(minLength: 8)
                        ContextFillBadgeView(session: session, botId: botId, compactMode: false, showThermalDot: false)
                    }
                    VStack(alignment: .leading, spacing: 6) {
                        Text(hub.t("ctxCurrentContext")).font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(p.text)
                        ContextFillBadgeView(session: session, botId: botId, compactMode: false, showThermalDot: false)
                    }
                }
                ContextFillBarView(state: fillState)
                if hub.showContextStatsInChat(for: botId) { ContextThermalStatusRow(session: session, botId: botId) }
            }.padding(.horizontal, WorkspacePanelMetrics.cardHorizontalPadding).padding(.vertical, WorkspacePanelMetrics.cardVerticalPadding).frame(maxWidth: .infinity, alignment: .leading).background(p.formCard, in: RoundedRectangle(cornerRadius: WorkspacePanelMetrics.cardCornerRadius, style: .continuous))
        }
    }
    @ViewBuilder private var botSummaryCard: some View {
        if let b = currentBot {
            let idx = hub.botIndex(for: botId) ?? 0
            let hId = (b.harness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            let hTitle = harnessDisplayLabel(hId, from: hub)
            let rawModel = (b.model ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            let mTitle = rawModel.isEmpty ? "" : formatCompactModelSummary(rawModel, catalogModels: hub.models[hId] ?? [], displayNames: hub.modelNames[hId])
            let sub = [hTitle, mTitle].filter { !$0.isEmpty }.joined(separator: " · ")
            Button {
                isPresented = false
                router.openBotInfo(botId)
            } label: {
                HStack(spacing: 12) {
                    BotAvatar(id: botId, size: 38, index: idx, avatar: b.avatar, color: b.color)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(b.displayName)
                            .font(AppFont.font(.body, weight: .semibold))
                            .foregroundStyle(p.text)
                            .lineLimit(1)
                        Text(sub.isEmpty ? "@\(botId)" : sub)
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                            .lineLimit(1)
                    }
                    Spacer(minLength: 6)
                    Text(hub.t("botOpenFullInfo"))
                        .font(AppFont.font(.caption, weight: .medium))
                        .foregroundStyle(p.text2)
                        .lineLimit(1)
                        .minimumScaleFactor(0.85)
                    Image(systemName: "chevron.right")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(p.mute)
                }
                .padding(.horizontal, WorkspacePanelMetrics.cardHorizontalPadding)
                .padding(.vertical, WorkspacePanelMetrics.cardVerticalPadding)
                .frame(maxWidth: .infinity, minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading)
                .background(p.formCard, in: RoundedRectangle(cornerRadius: WorkspacePanelMetrics.cardCornerRadius, style: .continuous))
            }
            .buttonStyle(.plain)
            .accessibilityLabel(hub.t("botOpenFullInfo"))
        }
    }
    private var panelScrollBody: some View { ScrollView { VStack(alignment: .leading, spacing: WorkspacePanelMetrics.sectionSpacing) { botSummaryCard; botContextSummaryCard; desktopPreviewCard; pinnedArtifactsSection; RoutinesSection(botId: botId, onSelectTask: { taskId, title, fromSheet in router.openTask(botId: botId, taskId: taskId, title: title, fromPresentedSheet: fromSheet) }); BotTasksSection(botId: botId, isActive: isPresented, onSelectTask: { task in router.openTask(botId: botId, task: task) }) }.padding(.horizontal, WorkspacePanelMetrics.outerHorizontalPadding).padding(.top, platformInspectorUsesWindowToolbarTitle ? 10 : 6).padding(.bottom, 24).frame(maxWidth: .infinity, alignment: .leading) }.scrollDismissesKeyboard(.interactively).hubChatTopScrollEdge(fadeColor: compact ? p.page : nil).hubSplitColumnSurface(inGlassColumn: !compact, fallback: p.page) }
    var body: some View {
        Group {
            if platformInspectorUsesWindowToolbarTitle { panelScrollBody.hubInspectorToolbarTitle(isPresented ? hub.t("rightPanelTitle") : nil) } else { HubSheetScaffold(title: hub.t("rightPanelTitle"), onClose: { isPresented = false }, enableCancelShortcut: false) { panelScrollBody } }
        }.onChange(of: botId) { _, _ in selectedPreviewTarget = nil }
        .onChange(of: effectiveTarget) { _, _ in
            previewImage = nil
            previewState = "idle"
        }
        .task(id: PanelLoadKey(botId: botId, isPresented: isPresented, isConnected: hub.isConnected)) {
            guard isPresented, hub.isConnected else { return }
            try? await Task.sleep(for: .milliseconds(280))
            guard !Task.isCancelled, isPresented, hub.isConnected else { return }; _ = try? await hub.refreshDesktopTargets(); _ = try? await hub.fetchPinnedArtifacts(botId); _ = try? await hub.fetchRoutines(botId)
        }
        .task(id: PanelViewerFocusKey(botId: botId, isActive: isPreviewActive, target: effectiveTarget)) {
            guard isPreviewActive else { let cid = viewerClientId; await hub.reportViewerFocus(clientId: cid, clear: true); return }
            try? await Task.sleep(for: .milliseconds(320))
            while !Task.isCancelled && isPreviewActive { await hub.reportViewerFocus(clientId: viewerClientId, botId: botId, mode: "single", target: effectiveTarget, name: targetBadgeLabel); try? await Task.sleep(nanoseconds: 45_000_000_000) }
        }
        .task(id: PanelStaticPreviewKey(botId: botId, isActive: isPreviewActive, target: effectiveTarget, baseURL: hub.baseURL, authToken: hub.authToken, refreshSeq: previewRefreshSeq)) {
            guard isPreviewActive else {
                if !isPresented {
                    previewImage = nil
                    previewState = "idle"
                }
                return
            }
            try? await Task.sleep(for: .milliseconds(120))
            guard !Task.isCancelled, isPreviewActive else { return }
            await fetchStaticThumbnail(for: effectiveTarget)
        }.onDisappear { previewImage = nil; previewState = "idle"; let cid = viewerClientId; Task { await hub.reportViewerFocus(clientId: cid, clear: true) } }
    }
    private func fetchStaticThumbnail(for target: String) async {
        previewFetching = true
        defer { previewFetching = false }
        let viewOnly = hub.isSelfControlDesktopTarget(target)
        do {
            let fr = try await hub.fetchDesktopPreviewFrame(target, viewOnly: viewOnly, maxDim: 640, quality: 62)
            guard !Task.isCancelled, isPreviewActive, effectiveTarget == target else { return }
            guard !fr.jpegBase64.isEmpty, let raw = Data(base64Encoded: fr.jpegBase64) else {
                if previewImage == nil { previewState = "offline" }
                return
            }
            let decoded = await decodePlatformImage(from: raw, maxPixelSize: 640)
            guard !Task.isCancelled, isPreviewActive, effectiveTarget == target else { return }
            if let decoded {
                previewImage = decoded
                previewState = "ready"
            } else if previewImage == nil {
                previewState = "offline"
            }
        } catch {
            guard !Task.isCancelled, effectiveTarget == target else { return }
            let code = (error as? HubError)?.code.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() ?? ""
            switch code {
            case "screen_locked":
                previewImage = nil
                previewState = "locked"
            case "display_asleep":
                previewImage = nil
                previewState = "asleep"
            case "screen_recording_denied":
                previewImage = nil
                previewState = "permission_denied"
            default:
                if previewImage == nil {
                    previewState = "offline"
                }
            }
        }
    }
    private struct PanelLoadKey: Equatable { let botId: String; let isPresented: Bool; let isConnected: Bool }
    private struct PanelViewerFocusKey: Equatable { let botId: String; let isActive: Bool; let target: String }
    private struct PanelStaticPreviewKey: Equatable { let botId: String; let isActive: Bool; let target: String; let baseURL: String; let authToken: String; let refreshSeq: Int }
    private var pinnedArtifactsSection: some View {
        let items = hub.pinnedArtifacts[botId] ?? []
        return VStack(alignment: .leading, spacing: WorkspacePanelMetrics.sectionHeaderSpacing) {
            HStack(spacing: 8) {
                Text(hub.t("pinnedArtifacts"))
                Spacer(minLength: 8)
                if !items.isEmpty {
                    Text("\(items.count)")
                        .font(AppFont.font(.caption, design: .monospaced))
                        .foregroundStyle(p.mute)
                        .monospacedDigit()
                }
            }
            .font(AppFont.sectionHeader)
            .foregroundStyle(p.mute)
            .padding(.horizontal, WorkspacePanelMetrics.cardHorizontalPadding)
            VStack(alignment: .leading, spacing: 0) {
                if items.isEmpty {
                    Text(hub.t("pinnedArtifactsEmpty"))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(.secondary)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(.horizontal, WorkspacePanelMetrics.cardHorizontalPadding)
                        .padding(.vertical, WorkspacePanelMetrics.cardVerticalPadding)
                } else {
                    ForEach(Array(items.enumerated()), id: \.element.id) { idx, art in
                        if idx > 0 {
                            Rectangle().fill(Color.primary.opacity(p.dark ? 0.10 : 0.08)).frame(height: 0.5).padding(.horizontal, WorkspacePanelMetrics.cardHorizontalPadding)
                        }
                        HStack(spacing: 4) {
                            Button {
                                guard art.missing != true else { return }
                                isPresented = false
                                router.openStage(
                                    botId: botId,
                                    tab: StageStateOps.fileTab(path: art.path, title: art.displayTitle),
                                    replaceNew: false
                                )
                            } label: {
                                HStack(spacing: 10) {
                                    Image(systemName: pinnedArtifactSymbol(art))
                                        .font(AppFont.font(.cardTitle, weight: .medium))
                                        .foregroundStyle(p.text2)
                                        .frame(width: 22, alignment: .leading)
                                        .accessibilityHidden(true)
                                    VStack(alignment: .leading, spacing: 2) {
                                        Text(art.displayTitle)
                                            .font(AppFont.font(.secondary, weight: .semibold))
                                            .foregroundStyle(art.missing == true ? p.mute : p.text)
                                            .lineLimit(1)
                                        if art.missing == true {
                                            Text(hub.t("artifactFileMissing"))
                                                .font(AppFont.font(.caption))
                                                .foregroundStyle(p.danger)
                                                .lineLimit(1)
                                        } else {
                                            let ts = (art.fileModTime ?? "").isEmpty ? art.updatedAt : (art.fileModTime ?? art.updatedAt)
                                            Text(formatShortTime(ts))
                                                .font(AppFont.font(.caption))
                                                .foregroundStyle(p.mute)
                                                .lineLimit(1)
                                        }
                                    }
                                    Spacer(minLength: 4)
                                }
                                .padding(.leading, WorkspacePanelMetrics.rowInnerHorizontalPadding)
                                .padding(.trailing, 4)
                                .padding(.vertical, 8)
                                .frame(minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading)
                                .contentShape(Rectangle())
                            }
                            .buttonStyle(HubListRowButtonStyle(cornerRadius: 12))
                            .disabled(art.missing == true)

                            Button {
                                Task {
                                    try? await hub.unpinArtifact(botId: botId, path: art.path)
                                    hub.showToast(hub.t("artifactUnpinned"))
                                }
                            } label: {
                                Image(systemName: "xmark")
                                    .font(AppFont.font(.caption, weight: .semibold))
                                    .foregroundStyle(p.mute)
                                    .hubTouchTarget(alignment: .trailing)
                            }
                            .buttonStyle(.plain)
                            .accessibilityLabel(hub.t("unpinArtifact"))
                            .help(hub.t("unpinArtifact"))
                            .padding(.trailing, WorkspacePanelMetrics.rowInnerHorizontalPadding)
                        }
                        .padding(.horizontal, WorkspacePanelMetrics.rowHoverInset)
                        .padding(.vertical, 4)
                    }
                }
            }
            .frame(minWidth: 0, maxWidth: .infinity, alignment: .leading)
            .background(p.formCard, in: RoundedRectangle(cornerRadius: WorkspacePanelMetrics.cardCornerRadius, style: .continuous))
        }
    }
    private func pinnedArtifactSymbol(_ art: PinnedArtifact) -> String {
        let ext = fastLowercasedPathExtension(art.path)
        switch ext {
        case "xlsx", "csv", "tsv": return "tablecells"
        case "html", "htm", "xhtml", "svg": return "chevron.left.forwardslash.chevron.right"
        case "md", "markdown", "mdx": return "doc.richtext"
        case "pdf": return "doc.richtext.fill"
        case "png", "jpg", "jpeg", "gif", "webp": return "photo"
        default: return "doc.text"
        }
    }
    private var desktopPreviewCard: some View {
        let img = previewImage; let st = previewState
        let statusIcon: String = switch st { case "locked": "lock.fill"; case "asleep", "frozen", "stopped": "moon.zzz.fill"; default: "display" }
        let statusMessage: String? = switch st { case "locked": hub.t("deskScreenLocked"); case "asleep": hub.t("deskDisplayAsleep"); case "permission_denied": hub.t("deskScreenRecordingDenied"); case "frozen", "stopped": hub.t("stageScreenFrozen"); case "offline": hub.t("deskTargetOffline"); default: nil }
        let cardSurface = p.dark ? p.formCard : p.s1; let shape = RoundedRectangle(cornerRadius: WorkspacePanelMetrics.cardCornerRadius, style: .continuous); let badgeSize = min(expandIconSize, 36)
        return Button { router.openDesktop(effectiveTarget) } label: { ZStack { cardSurface; if let img { Image(platform: img).resizable().aspectRatio(contentMode: .fit) }; if img == nil { VStack(spacing: 6) { if let statusMessage { HubEmptyIcon(statusIcon, size: .compact).foregroundStyle(.secondary); Text(statusMessage).font(AppFont.font(.caption)).foregroundStyle(.secondary).multilineTextAlignment(.center).lineLimit(2).padding(.horizontal, 12) } else { ProgressView().tint(p.dark ? .white : .primary) } } } }.frame(minWidth: 0, maxWidth: .infinity).aspectRatio(previewAspectRatio, contentMode: .fit).clipShape(shape).overlay(shape.stroke(Color.primary.opacity(p.dark ? 0.12 : 0.08), lineWidth: 0.5)).contentShape(shape) }.buttonStyle(PressStyle()).accessibilityLabel(hub.t("remoteDesktop"))
        .overlay(alignment: .topTrailing) {
            HStack(spacing: 6) {
                Button { previewRefreshSeq += 1 } label: {
                    Image(systemName: "arrow.clockwise")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .dynamicTypeSize(...DynamicTypeSize.xLarge)
                        .foregroundStyle(.white)
                        .frame(width: badgeSize, height: badgeSize)
                        .background(.black.opacity(0.55), in: Circle())
                        .overlay(Circle().stroke(.white.opacity(0.22), lineWidth: 0.75))
                }
                .buttonStyle(.plain) // nativecheck:allow
                .disabled(previewFetching)
                .accessibilityLabel(hub.t("refresh"))
                .help(hub.t("refresh"))
                Image(systemName: "arrow.up.left.and.arrow.down.right")
                    .font(AppFont.font(.caption, weight: .semibold))
                    .dynamicTypeSize(...DynamicTypeSize.xLarge)
                    .foregroundStyle(.white)
                    .frame(width: badgeSize, height: badgeSize)
                    .background(.black.opacity(0.55), in: Circle())
                    .overlay(Circle().stroke(.white.opacity(0.22), lineWidth: 0.75))
                    .accessibilityHidden(true)
            }.padding(8)
        }
        .overlay(alignment: .bottomLeading) {
            if hub.desktopTargets.count > 1 {
                Menu { ForEach(hub.desktopTargets, id: \.id) { tr in let lbl = (tr.name?.isEmpty == false ? tr.name! : tr.id); Button { selectedPreviewTarget = tr.id } label: { if effectiveTarget == tr.id { Label(lbl, systemImage: "checkmark") } else { Text(lbl) } } }; Divider(); Button { let tab = StageStateOps.desktopGridTab(title: hub.t("stageAllScreens")); router.openStage(botId: botId, tab: tab, replaceNew: false) } label: { Label(hub.t("stageAllScreens"), systemImage: "square.grid.2x2") } } label: { HStack(spacing: 4) { Text(targetBadgeLabel).lineLimit(1); Image(systemName: "chevron.up.chevron.down").font(AppFont.font(.caption, weight: .semibold)).imageScale(.small) }.font(AppFont.font(.caption, weight: .medium)).foregroundStyle(.white).padding(.horizontal, 9).padding(.vertical, 4).background(.black.opacity(0.60), in: Capsule()).padding(8).frame(minWidth: platformMinHitTarget, alignment: .bottomLeading).hubCompactPillHitTarget() }
                .buttonStyle(.plain) // nativecheck:allow
                .hubHoverEffect().accessibilityLabel(hub.t("botDesktopTarget")).accessibilityValue(targetBadgeLabel)
            } else if effectiveTarget != "local" { Text(targetBadgeLabel).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(.white).lineLimit(1).minimumScaleFactor(0.85).padding(.horizontal, 9).padding(.vertical, 4).background(.black.opacity(0.60), in: Capsule()).padding(8) }
        }
    }
}
