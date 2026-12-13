import SwiftUI

struct StageNewTabView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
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

    private struct LauncherEntry: Identifiable {
        var id: String
        var symbol: String
        var title: String
        var desc: String
        var action: () -> Void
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
        return list
    }

    private var onlineDesktopNodes: [NodeInfo] {
        hub.nodes.filter { ($0.connected ?? false) && ($0.permissions ?? []).contains("desktop") }
    }

    private var launcherTasks: [BotTask] {
        let all = hub.tasks[botId] ?? []
        let active = all.filter(\.isActive)
        let done = all.filter(\.isTerminal)
        return Array((active + done).prefix(8))
    }

    private var launcherRipples: [Ripple] {
        let all = hub.ripples[botId] ?? []
        let active = all.filter(\.isActive)
        let closed = all.filter { !$0.isActive }
        return Array((active + closed).prefix(6))
    }

    var body: some View {
        let iconBox = min(iconBoxSize, 46)
        ScrollView {
            VStack(alignment: .leading, spacing: 18) {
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

                if !launcherRipples.isEmpty {
                    VStack(alignment: .leading, spacing: 8) {
                        HStack {
                            Text(hub.t("stageRipplesSection"))
                                .font(AppFont.font(.caption, weight: .semibold))
                                .foregroundStyle(p.mute)
                            Spacer()
                            Text("\(launcherRipples.count)")
                                .font(AppFont.font(.caption, weight: .semibold))
                                .foregroundStyle(p.text2)
                                .padding(.horizontal, 7)
                                .padding(.vertical, 2)
                                .background(inWideStage ? p.s1 : p.card, in: Capsule())
                        }
                        .padding(.horizontal, 2)

                        VStack(spacing: 8) {
                            ForEach(launcherRipples) { r in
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

                if !launcherTasks.isEmpty {
                    VStack(alignment: .leading, spacing: 8) {
                        HStack {
                            Text(hub.t("stageTasksSection"))
                                .font(AppFont.font(.caption, weight: .semibold))
                                .foregroundStyle(p.mute)
                            Spacer()
                            Text("\(launcherTasks.count)")
                                .font(AppFont.font(.caption, weight: .semibold))
                                .foregroundStyle(p.text2)
                                .padding(.horizontal, 7)
                                .padding(.vertical, 2)
                                .background(inWideStage ? p.s1 : p.card, in: Capsule())
                        }
                        .padding(.horizontal, 2)

                        VStack(spacing: 8) {
                            ForEach(launcherTasks) { task in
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
            .frame(maxWidth: 520, alignment: .leading)
            .padding(compact ? 16 : 24)
            .frame(maxWidth: .infinity, alignment: .center)
        }
        .scrollDismissesKeyboard(.interactively)
        .background(inWideStage ? p.card : p.page)
    }
}
