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
    var onOpenBrowser: ((String, Int, String?, String?, String) -> Void)? = nil
    var onOpenTask: (BotTask) -> Void
    var onOpenRipple: (Ripple) -> Void

    @State private var showingSubBots = false
    @State private var services: [IntranetServiceItem] = []
    @State private var selfHostId = ""
    @State private var selfDeviceName = ""
    @State private var loadingServices = false
    @State private var selectedTarget = ""
    @State private var manualPort = ""
    @State private var manualPath = "/"

    private struct LauncherEntry: Identifiable {
        var id: String
        var symbol: String
        var title: String
        var desc: String
        var action: () -> Void
    }

    private struct IntranetDeviceOption: Identifiable, Hashable {
        var target: String
        var name: String
        var id: String { target }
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

    private var deviceOptions: [IntranetDeviceOption] {
        var out: [IntranetDeviceOption] = []
        var seen: Set<String> = []
        func add(_ target: String, _ name: String) {
            let t = target.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !t.isEmpty, seen.insert(t).inserted else { return }
            let n = name.trimmingCharacters(in: .whitespacesAndNewlines)
            out.append(IntranetDeviceOption(target: t, name: n.isEmpty ? t : n))
        }
        let sh = selfHostId.isEmpty ? (hub.serverInfo?.hostId ?? "") : selfHostId
        let selfTarget = sh.isEmpty ? "local" : "host:\(sh)"
        add(selfTarget, selfDeviceName.isEmpty ? hub.t("localDesktopName") : selfDeviceName)
        for svc in services {
            add(svc.target, svc.deviceName)
        }
        for dt in hub.desktopTargets where dt.virtual != true {
            let norm = hub.normalizeDeviceTargetForIntranet(dt.id)
            if !norm.isEmpty {
                add(norm, hub.desktopTargetDisplayName(dt))
            }
        }
        return out
    }

    private var effectiveTarget: String {
        if !selectedTarget.isEmpty, deviceOptions.contains(where: { $0.target == selectedTarget }) {
            return selectedTarget
        }
        let bot = hub.bots.first(where: { $0.id == botId })
        let botBound = hub.normalizeDeviceTargetForIntranet(bot?.projectTarget ?? bot?.desktopTarget)
        if !botBound.isEmpty, deviceOptions.contains(where: { $0.target == botBound }) {
            return botBound
        }
        return deviceOptions.first?.target ?? "local"
    }

    private var parsedManualPort: Int? {
        guard let p = Int(manualPort.trimmingCharacters(in: .whitespacesAndNewlines)),
              (1...65535).contains(p) else {
            return nil
        }
        return p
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
        .task(id: "\(hub.isConnected)|\(botId)") {
            await loadServices(force: false)
        }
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

        if onOpenBrowser != nil {
            intranetQuickOpenCard(iconBox: iconBox)
            intranetServicesSection(iconBox: iconBox)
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
    private func intranetQuickOpenCard(iconBox: CGFloat) -> some View {
        let curTarget = effectiveTarget
        let curDeviceName = deviceOptions.first(where: { $0.target == curTarget })?.name ?? curTarget

        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 12) {
                Image(systemName: "globe")
                    .font(AppFont.font(.cardTitle, weight: .medium))
                    .dynamicTypeSize(...DynamicTypeSize.xLarge)
                    .foregroundStyle(p.text)
                    .frame(width: iconBox, height: iconBox)
                    .background(inWideStage ? p.card : p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                    .accessibilityHidden(true)

                VStack(alignment: .leading, spacing: 2) {
                    Text(hub.t("stageBrowserTab"))
                        .font(AppFont.font(.body, weight: .semibold))
                        .foregroundStyle(p.text)
                    Text(hub.t("stageBrowserTabDesc"))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.mute)
                        .lineLimit(2)
                }
            }

            ViewThatFits(in: .horizontal) {
                HStack(spacing: 8) {
                    devicePickerMenu(curTarget: curTarget, curDeviceName: curDeviceName)
                    manualPortAndPathFields(curTarget: curTarget, curDeviceName: curDeviceName)
                }
                VStack(alignment: .leading, spacing: 8) {
                    devicePickerMenu(curTarget: curTarget, curDeviceName: curDeviceName)
                    HStack(spacing: 8) {
                        manualPortAndPathFields(curTarget: curTarget, curDeviceName: curDeviceName)
                    }
                }
            }
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 12)
        .background(inWideStage ? p.s1 : p.card, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
    }

    private func devicePickerMenu(curTarget: String, curDeviceName: String) -> some View {
        Menu {
            ForEach(deviceOptions) { opt in
                Button {
                    selectedTarget = opt.target
                } label: {
                    Label(opt.name, systemImage: opt.target == curTarget ? "checkmark" : "desktopcomputer")
                }
            }
        } label: {
            Text(curDeviceName)
                .lineLimit(1)
        }
        .buttonStyle(.bordered)
        .controlSize(platformControlSize)
    }

    @ViewBuilder
    private func manualPortAndPathFields(curTarget: String, curDeviceName: String) -> some View {
        TextField(hub.t("stagePortInputPh"), text: $manualPort)
            .monoInput()
            .textFieldStyle(.plain)
            .frame(width: 84)
            .padding(.horizontal, 8)
            .padding(.vertical, 6)
            .background(inWideStage ? p.card : p.s1, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
            .onSubmit {
                submitManualBrowser(curTarget: curTarget, curDeviceName: curDeviceName)
            }

        TextField(hub.t("stagePathInputPh"), text: $manualPath)
            .monoInput()
            .textFieldStyle(.plain)
            .padding(.horizontal, 8)
            .padding(.vertical, 6)
            .background(inWideStage ? p.card : p.s1, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
            .onSubmit {
                submitManualBrowser(curTarget: curTarget, curDeviceName: curDeviceName)
            }

        Button(hub.t("stageOpenPortLabel")) {
            submitManualBrowser(curTarget: curTarget, curDeviceName: curDeviceName)
        }
        .buttonStyle(.borderedProminent)
        .tint(p.accent)
        .hubProminentForeground(disabled: parsedManualPort == nil)
        .controlSize(platformControlSize)
        .disabled(parsedManualPort == nil)
    }

    @ViewBuilder
    private func intranetServicesSection(iconBox: CGFloat) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text(hub.t("stageOnlineWebServices"))
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(p.mute)
                Spacer()
                if loadingServices {
                    ProgressView().controlSize(platformInlineProgressControlSize)
                }
                Button {
                    Task { await loadServices(force: true) }
                } label: {
                    Image(systemName: "arrow.clockwise")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .foregroundStyle(p.mute)
                .accessibilityLabel(hub.t("refresh"))
                .help(hub.t("refresh"))
            }
            .padding(.horizontal, 2)

            if services.isEmpty {
                Text(hub.t("intranetNoServices"))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.mute)
                    .padding(.horizontal, 14)
                    .padding(.vertical, 12)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(inWideStage ? p.s1 : p.card, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
            } else {
                VStack(spacing: 8) {
                    ForEach(services) { svc in
                        let titleText = (svc.title?.isEmpty == false)
                            ? svc.title!
                            : ((svc.process?.isEmpty == false) ? svc.process! : "localhost:\(svc.port)")
                        HStack(spacing: 6) {
                            Button {
                                onOpenBrowser?(svc.target, svc.port, svc.deviceName, svc.title, "/")
                            } label: {
                                HStack(spacing: 12) {
                                    Image(systemName: "globe")
                                        .font(AppFont.font(.cardTitle, weight: .medium))
                                        .dynamicTypeSize(...DynamicTypeSize.xLarge)
                                        .foregroundStyle(p.text)
                                        .frame(width: iconBox, height: iconBox)
                                        .background(inWideStage ? p.card : p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                                        .accessibilityHidden(true)

                                    VStack(alignment: .leading, spacing: 2) {
                                        Text(titleText)
                                            .font(AppFont.font(.body, weight: .semibold))
                                            .foregroundStyle(p.text)
                                            .lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1)
                                        Text("\(svc.deviceName) · :\(svc.port)")
                                            .font(AppFont.font(.caption, design: .monospaced))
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

                            if svc.isSelf == true {
                                Button {
                                    Task {
                                        _ = try? await hub.setIntranetPortHidden(port: svc.port, hidden: true)
                                        await loadServices(force: true)
                                    }
                                } label: {
                                    Image(systemName: "eye.slash")
                                        .font(AppFont.font(.caption))
                                        .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                                        .contentShape(Rectangle())
                                }
                                .buttonStyle(.plain)
                                .foregroundStyle(p.mute)
                                .accessibilityLabel(hub.t("intranetHidePort"))
                                .help(hub.t("intranetHidePort"))
                            }
                        }
                    }
                }
            }
        }
    }

    private func submitManualBrowser(curTarget: String, curDeviceName: String) {
        guard let port = parsedManualPort else { return }
        let normPath = StageStateOps.normalizeBrowserPath(manualPath)
        onOpenBrowser?(curTarget, port, curDeviceName, nil, normPath)
    }

    private func loadServices(force: Bool) async {
        guard hub.isConnected, onOpenBrowser != nil else { return }
        loadingServices = true
        defer { loadingServices = false }
        if let res = try? await hub.fetchIntranetServices(force: force) {
            services = res.services ?? []
            selfHostId = res.selfHostId ?? ""
            selfDeviceName = res.selfDeviceName ?? ""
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
