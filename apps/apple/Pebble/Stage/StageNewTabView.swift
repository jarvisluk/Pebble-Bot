import SwiftUI

struct StageNewTabView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @ScaledMetric(relativeTo: .body) private var iconBoxSize: CGFloat = 34

    var botId: String
    var canUseFiles: Bool
    var canUseTerminal: Bool = false
    var inWideStage: Bool = false
    var onOpenTerminal: (() -> Void)? = nil
    var onOpenFiles: () -> Void
    var onOpenAllScreens: () -> Void
    var onOpenDesktop: (String?, String?) -> Void
    var onOpenTask: (BotTask) -> Void
    var onOpenRipple: (Ripple) -> Void

    @State private var showingSubBots = false

    private struct LauncherEntry: Identifiable {
        var id: String
        var symbol: String
        var title: String
        var desc: String
        var action: () -> Void
    }

    private var orderedTasks: [BotTask] {
        let all = hub.tasks[botId] ?? []
        return all.filter(\.isActive) + all.filter(\.isTerminal)
    }

    private var orderedRipples: [Ripple] {
        let all = hub.ripples[botId] ?? []
        return all.filter(\.isActive) + all.filter { !$0.isActive }
    }

    private var totalSubBotItems: Int {
        orderedTasks.count + orderedRipples.count
    }

    private var activeSubBotItems: Int {
        orderedTasks.filter(\.isActive).count + orderedRipples.filter(\.isActive).count
    }

    private var subBotsEntryDesc: String {
        guard totalSubBotItems > 0 else { return hub.t("stageSubBotsTabDesc") }
        if activeSubBotItems > 0 {
            return hub.t("stageSubBotsActiveSummary", ["active": activeSubBotItems, "total": totalSubBotItems])
        }
        return hub.t("stageSubBotsSummary", ["total": totalSubBotItems])
    }

    private var entries: [LauncherEntry] {
        var list: [LauncherEntry] = []
        if canUseTerminal, let onOpenTerminal {
            list.append(
                LauncherEntry(
                    id: "terminal",
                    symbol: "terminal",
                    title: hub.t("stageTerminalTab"),
                    desc: hub.t("stageTerminalTabDesc"),
                    action: onOpenTerminal
                )
            )
        }
        list.append(
            LauncherEntry(
                id: "desktop_grid",
                symbol: "square.grid.2x2",
                title: hub.t("stageAllScreens"),
                desc: hub.t("stageAllScreensDesc"),
                action: onOpenAllScreens
            )
        )
        if canUseFiles {
            list.append(
                LauncherEntry(
                    id: "files",
                    symbol: "folder",
                    title: hub.t("workspaceFiles"),
                    desc: hub.t("stageFilesTabDesc"),
                    action: onOpenFiles
                )
            )
        }
        list.append(
            LauncherEntry(
                id: "desktop",
                symbol: "display",
                title: hub.t("remoteDesktop"),
                desc: hub.t("stageDesktopTabDesc"),
                action: { onOpenDesktop(nil, nil) }
            )
        )
        if totalSubBotItems > 0 {
            list.append(
                LauncherEntry(
                    id: "sub_bots",
                    symbol: "square.stack.3d.up",
                    title: hub.t("stageTasksSection"),
                    desc: subBotsEntryDesc,
                    action: {
                        withAnimation(reduceMotion ? nil : .easeOut(duration: 0.18)) {
                            showingSubBots = true
                        }
                    }
                )
            )
        }
        return list
    }

    private var onlineDesktopNodes: [NodeInfo] {
        hub.nodes.filter { ($0.connected ?? false) && ($0.permissions ?? []).contains("desktop") }
    }

    var body: some View {
        let iconBox = min(iconBoxSize, 46)
        ScrollView {
            VStack(alignment: .leading, spacing: 18) {
                if showingSubBots {
                    subBotsPage(iconBox: iconBox)
                } else {
                    launcherRootPage(iconBox: iconBox)
                }
            }
            .frame(maxWidth: 520, alignment: .leading)
            .padding(compact ? 16 : 24)
            .frame(maxWidth: .infinity, alignment: .center)
        }
        .scrollDismissesKeyboard(.interactively)
        .background(inWideStage ? p.card : p.page)
        .onChange(of: botId) { _, _ in
            showingSubBots = false
        }
    }

    @ViewBuilder
    private func launcherRootPage(iconBox: CGFloat) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(hub.t("stageNewTab"))
                .font(AppFont.font(.title, weight: .bold))
                .foregroundStyle(p.text)
            Text(hub.t("stageNewTabSubtitle"))
                .font(AppFont.font(.secondary))
                .foregroundStyle(p.mute)
        }

        VStack(spacing: 8) {
            ForEach(entries) { item in
                Button {
                    item.action()
                } label: {
                    HStack(spacing: 12) {
                        Image(systemName: item.symbol)
                            .font(AppFont.font(.cardTitle, weight: .medium))
                            .dynamicTypeSize(...DynamicTypeSize.xLarge)
                            .foregroundStyle(p.text)
                            .frame(width: iconBox, height: iconBox)
                            .background(inWideStage ? p.card : p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                            .accessibilityHidden(true)

                        VStack(alignment: .leading, spacing: 2) {
                            Text(item.title)
                                .font(AppFont.font(.body, weight: .semibold))
                                .foregroundStyle(p.text)
                            Text(item.desc)
                                .font(AppFont.font(.secondary))
                                .foregroundStyle(p.mute)
                                .lineLimit(2)
                        }

                        Spacer(minLength: 8)

                        Image(systemName: "chevron.right")
                            .font(AppFont.font(.caption, weight: .semibold))
                            .foregroundStyle(p.mute)
                            .accessibilityHidden(true)
                    }
                    .padding(.horizontal, 14)
                    .padding(.vertical, 12)
                    .background(inWideStage ? p.s1 : p.card, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
                    .contentShape(RoundedRectangle(cornerRadius: 14, style: .continuous))
                }
                .buttonStyle(PressStyle())
            }
        }

        if !onlineDesktopNodes.isEmpty {
            VStack(alignment: .leading, spacing: 8) {
                HStack {
                    Text(hub.t("stageOnlineScreens"))
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(p.mute)
                    Spacer()
                    Text("\(onlineDesktopNodes.count)")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(p.text2)
                        .padding(.horizontal, 7)
                        .padding(.vertical, 2)
                        .background(inWideStage ? p.s1 : p.card, in: Capsule())
                }
                .padding(.horizontal, 2)

                VStack(spacing: 8) {
                    ForEach(onlineDesktopNodes, id: \.id) { n in
                        let label = (n.name?.isEmpty == false ? n.name! : n.id)
                        Button {
                            onOpenDesktop(n.id, label)
                        } label: {
                            HStack(spacing: 12) {
                                Image(systemName: "display")
                                    .font(AppFont.font(.cardTitle, weight: .medium))
                                    .dynamicTypeSize(...DynamicTypeSize.xLarge)
                                    .foregroundStyle(p.text)
                                    .frame(width: iconBox, height: iconBox)
                                    .background(inWideStage ? p.card : p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                                    .accessibilityHidden(true)
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(label)
                                        .font(AppFont.font(.body, weight: .semibold))
                                        .foregroundStyle(p.text)
                                        .lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1)
                                    Text([n.os, n.arch].compactMap { $0 }.joined(separator: " · "))
                                        .font(AppFont.font(.caption))
                                        .foregroundStyle(p.mute)
                                        .lineLimit(1)
                                }
                                Spacer(minLength: 8)
                                Image(systemName: "chevron.right")
                                    .font(AppFont.font(.caption, weight: .semibold))
                                    .foregroundStyle(p.mute)
                                    .accessibilityHidden(true)
                            }
                            .padding(.horizontal, 14)
                            .padding(.vertical, 12)
                            .background(inWideStage ? p.s1 : p.card, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
                            .contentShape(RoundedRectangle(cornerRadius: 14, style: .continuous))
                        }
                        .buttonStyle(PressStyle())
                    }
                }
            }
        }
    }

    @ViewBuilder
    private func subBotsPage(iconBox: CGFloat) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            Button {
                withAnimation(reduceMotion ? nil : .easeOut(duration: 0.18)) {
                    showingSubBots = false
                }
            } label: {
                Label(hub.t("stageNewTab"), systemImage: "chevron.backward")
                    .font(AppFont.font(.secondary, weight: .semibold))
            }
            .buttonStyle(.bordered)
            .controlSize(platformControlSize)

            HStack(alignment: .firstTextBaseline) {
                Text(hub.t("stageTasksSection"))
                    .font(AppFont.font(.title, weight: .bold))
                    .foregroundStyle(p.text)
                Spacer()
                Text("\(totalSubBotItems)")
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(p.text2)
                    .padding(.horizontal, 8)
                    .padding(.vertical, 3)
                    .background(inWideStage ? p.s1 : p.card, in: Capsule())
            }
        }

        if orderedRipples.isEmpty && orderedTasks.isEmpty {
            ContentUnavailableView(hub.t("stageSubBotsEmpty"), systemImage: "square.stack.3d.up")
                .frame(maxWidth: .infinity)
                .padding(.vertical, 32)
        } else {
            if !orderedRipples.isEmpty {
                VStack(alignment: .leading, spacing: 8) {
                    HStack {
                        Text(hub.t("stageRipplesSection"))
                            .font(AppFont.font(.caption, weight: .semibold))
                            .foregroundStyle(p.mute)
                        Spacer()
                        Text("\(orderedRipples.count)")
                            .font(AppFont.font(.caption, weight: .semibold))
                            .foregroundStyle(p.text2)
                            .padding(.horizontal, 7)
                            .padding(.vertical, 2)
                            .background(inWideStage ? p.s1 : p.card, in: Capsule())
                    }
                    .padding(.horizontal, 2)

                    VStack(spacing: 8) {
                        ForEach(orderedRipples) { r in
                            let vis = rippleStatusVisual(r.status, palette: p)
                            let memberCount = r.members?.count ?? 0
                            let meta = [
                                memberCount > 0 ? hub.t("rippleMembersCount", ["n": memberCount]) : nil,
                                (r.postCount ?? 0) > 0 ? hub.t("ripplePostsCount", ["n": r.postCount ?? 0]) : nil,
                            ].compactMap { $0 }.joined(separator: " · ")

                            Button {
                                onOpenRipple(r)
                            } label: {
                                HStack(spacing: 12) {
                                    Image(systemName: StageStateOps.symbolName(for: .ripple))
                                        .font(AppFont.font(.cardTitle, weight: .medium))
                                        .dynamicTypeSize(...DynamicTypeSize.xLarge)
                                        .foregroundStyle(p.text)
                                        .frame(width: iconBox, height: iconBox)
                                        .background(inWideStage ? p.card : p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                                        .accessibilityHidden(true)

                                    VStack(alignment: .leading, spacing: 2) {
                                        Text(r.displayTitle)
                                            .font(AppFont.font(.body, weight: .semibold))
                                            .foregroundStyle(p.text)
                                            .lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1)
                                        if !meta.isEmpty {
                                            Text(meta)
                                                .font(AppFont.font(.caption))
                                                .foregroundStyle(p.mute)
                                                .lineLimit(1)
                                        }
                                    }

                                    Spacer(minLength: 8)

                                    Tag(text: rippleStatusText(r.status, hub: hub), bg: vis.bg, fg: vis.fg)
                                }
                                .padding(.horizontal, 14)
                                .padding(.vertical, 12)
                                .background(inWideStage ? p.s1 : p.card, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
                                .contentShape(RoundedRectangle(cornerRadius: 14, style: .continuous))
                            }
                            .buttonStyle(PressStyle())
                        }
                    }
                }
            }

            if !orderedTasks.isEmpty {
                VStack(alignment: .leading, spacing: 8) {
                    if !orderedRipples.isEmpty {
                        HStack {
                            Text(hub.t("stageTasksSection"))
                                .font(AppFont.font(.caption, weight: .semibold))
                                .foregroundStyle(p.mute)
                            Spacer()
                            Text("\(orderedTasks.count)")
                                .font(AppFont.font(.caption, weight: .semibold))
                                .foregroundStyle(p.text2)
                                .padding(.horizontal, 7)
                                .padding(.vertical, 2)
                                .background(inWideStage ? p.s1 : p.card, in: Capsule())
                        }
                        .padding(.horizontal, 2)
                    }

                    VStack(spacing: 8) {
                        ForEach(orderedTasks) { task in
                            let vis = taskStatusVisual(task.status, palette: p)
                            let routing = taskRoutingDisplay(for: task.placement, nodes: hub.nodes, hub: hub)
                            let dev = taskDeviceLabel(task.deviceId, nodes: hub.nodes) ?? hub.t("taskDeviceLocal")
                            let meta = [routing?.isSplit == true ? nil : dev, task.harness]
                                .compactMap { $0 }
                                .filter { !$0.isEmpty }
                                .joined(separator: " · ")

                            Button {
                                onOpenTask(task)
                            } label: {
                                HStack(spacing: 12) {
                                    Image(systemName: "terminal")
                                        .font(AppFont.font(.cardTitle, weight: .medium))
                                        .dynamicTypeSize(...DynamicTypeSize.xLarge)
                                        .foregroundStyle(p.text)
                                        .frame(width: iconBox, height: iconBox)
                                        .background(inWideStage ? p.card : p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                                        .accessibilityHidden(true)

                                    VStack(alignment: .leading, spacing: 3) {
                                        Text(task.displayTitle)
                                            .font(AppFont.font(.body, weight: .semibold))
                                            .foregroundStyle(p.text)
                                            .lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1)
                                        if let routing {
                                            TaskRoutingInlineView(
                                                routing: routing,
                                                neutralBg: inWideStage ? p.card : p.s1
                                            )
                                        }
                                        if !meta.isEmpty {
                                            Text(meta)
                                                .font(AppFont.font(.caption))
                                                .foregroundStyle(p.mute)
                                                .lineLimit(1)
                                        }
                                    }

                                    Spacer(minLength: 8)

                                    Tag(text: taskStatusText(task.status, hub: hub), bg: vis.bg, fg: vis.fg)
                                }
                                .padding(.horizontal, 14)
                                .padding(.vertical, 12)
                                .background(inWideStage ? p.s1 : p.card, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
                                .contentShape(RoundedRectangle(cornerRadius: 14, style: .continuous))
                            }
                            .buttonStyle(PressStyle())
                        }
                    }
                }
            }
        }
    }
}
