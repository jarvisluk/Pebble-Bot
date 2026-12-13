import SwiftUI

struct StageRippleView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    var botId: String
    var rippleId: String
    var inWideStage: Bool = false

    private enum SubTab: String, Hashable {
        case board
        case members
        case graph
    }

    @State private var tab: SubTab = .board
    @State private var fallbackRipple: Ripple?
    @State private var memberFilter: String = ""
    @FocusState private var postFocused: Bool

    private var rippleDraftKey: String {
        HubStore.rippleDraftKey(rippleId)
    }

    private var postDraftText: String {
        hub.chatDraft(for: rippleDraftKey)
    }
    @State private var posting = false
    @State private var busyAction = false
    @State private var err = ""
    @State private var conflictFiles: [String] = []
    @State private var conflictBranch: String? = nil
    @State private var notice = ""
    @State private var confirm: ConfirmItem?
    @State private var showCloseConfirm = false
    @State private var closeCleanupWorktrees = true
    @State private var landingMember: BotTask?
    @State private var landRemoveWorktree = true

    @State private var showAddMember = false
    @State private var addAlias = ""
    @State private var addRole = "worker"
    @State private var addIsolation = "worktree"
    @State private var addHarness = ""
    @State private var addModel = ""
    @State private var addForkFrom = ""
    @State private var addBrief = ""
    @State private var addingMember = false
    @State private var addErr = ""

    @State private var switchingMember: BotTask?
    @State private var switchHarness = ""
    @State private var switchModel = ""
    @State private var switchReason = ""
    @State private var switchingBusy = false
    @State private var switchErr = ""

    @State private var graphStep: Int = 0
    @State private var graphPlaying = false
    @State private var feedbackCount = 0

    private var botIndex: Int { hub.bots.firstIndex { $0.id == botId } ?? -1 }
    private var bot: BotStatus? { botIndex >= 0 ? hub.bots[botIndex] : nil }
    private var pal: (accent: Color, text: Color, soft: Color) {
        p.bot(botId, max(0, botIndex), custom: bot?.color)
    }

    private var ripple: Ripple? {
        hub.ripples[botId]?.first(where: { $0.id == rippleId }) ?? fallbackRipple
    }

    private var members: [BotTask] {
        let fromTasks = (hub.tasks[botId] ?? []).filter { $0.rippleId == rippleId }
        if !fromTasks.isEmpty {
            return fromTasks.sorted { ($0.createdAt ?? "") < ($1.createdAt ?? "") }
        }
        return (ripple?.members ?? []).sorted { ($0.createdAt ?? "") < ($1.createdAt ?? "") }
    }

    private var posts: [RipplePost] {
        hub.ripplePosts[rippleId] ?? []
    }

    private var filteredPosts: [RipplePost] {
        let f = memberFilter.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard !f.isEmpty else { return posts }
        return posts.filter { post in
            let author = (post.authorAlias ?? post.authorKind).lowercased()
            if author == f { return true }
            return (post.mentions ?? []).contains { $0.lowercased() == f || $0.lowercased() == "all" }
        }
    }

    private var live: Bool {
        ripple?.isActive ?? false
    }

    private var activeMembers: [BotTask] {
        members.filter { !$0.isTerminal && $0.status != "waiting" }
    }

    private var standingByMembers: [BotTask] {
        members.filter { $0.status == "waiting" }
    }

    private var retiredMembers: [BotTask] {
        members.filter(\.isTerminal)
    }

    var body: some View {
        let sectionFill = inWideStage ? p.s1 : p.card
        let pageBg = inWideStage ? p.card : p.page
        Group {
            switch tab {
            case .board:
                boardSection(fill: sectionFill, pageBg: pageBg)
            case .members:
                membersSection(fill: sectionFill)
            case .graph:
                graphSection(fill: sectionFill)
            }
        }
        .hubSafeAreaBar(edge: .top, fadeColor: pageBg) {
            HubSegmentedPicker(
                selection: $tab,
                options: [
                    (.board, hub.t("rippleTabBoard")),
                    (.members, hub.t("rippleTabMembers")),
                    (.graph, hub.t("rippleTabGraph")),
                ]
            )
            .padding(.horizontal, 16)
            .padding(.vertical, 8)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(pageBg)
        .sensoryFeedback(.selection, trigger: tab)
        .sensoryFeedback(.selection, trigger: feedbackCount)
        .confirmAlert($confirm)
        .sheet(isPresented: $showCloseConfirm) {
            closeRippleSheet
        }
        .sheet(item: $landingMember) { member in
            landMemberSheet(member)
        }
        .sheet(isPresented: $showAddMember) {
            addMemberSheet
                .hubSheetFrame(width: 480, height: 520)
        }
        .sheet(item: $switchingMember) { member in
            switchModelSheet(member)
                .hubSheetFrame(width: 480, height: 480)
        }
        .task(id: "\(botId)|\(rippleId)") {
            await loadAll()
        }
        .onChange(of: hub.rippleEventSeq[rippleId] ?? 0) { _, _ in
            Task { await refreshIncremental() }
        }
        .onChange(of: posts.count) { _, count in
            if graphStep == 0 || graphStep > count {
                graphStep = count
            }
        }
        .task(id: graphPlaying) {
            guard graphPlaying else { return }
            while !Task.isCancelled && graphPlaying {
                try? await Task.sleep(nanoseconds: 1_100_000_000)
                if !graphPlaying { break }
                let total = posts.count
                if total == 0 {
                    graphPlaying = false
                    break
                }
                if graphStep >= total {
                    graphStep = 1
                } else {
                    graphStep += 1
                }
            }
        }
    }

    @ViewBuilder
    private func topBannersAndHeader(fill: Color) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            headerSection(fill: fill)

            if !conflictFiles.isEmpty {
                VStack(alignment: .leading, spacing: 6) {
                    Label(
                        hub.t("taskLandConflictTitle", ["n": conflictFiles.count]),
                        systemImage: "exclamationmark.triangle.fill"
                    )
                    .font(AppFont.font(.secondary, weight: .semibold))
                    .foregroundStyle(p.pinkInk)

                    if let br = conflictBranch, !br.isEmpty {
                        Text("\(hub.t("taskWorktreeBranch")): \(br)")
                            .font(AppFont.font(.caption, design: .monospaced))
                            .foregroundStyle(p.text2)
                            .lineLimit(1)
                            .truncationMode(.middle)
                    }

                    if !err.isEmpty {
                        Text(err)
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.text2)
                            .fixedSize(horizontal: false, vertical: true)
                    }

                    VStack(alignment: .leading, spacing: 3) {
                        ForEach(conflictFiles, id: \.self) { file in
                            Text(file)
                                .font(AppFont.font(.caption, design: .monospaced))
                                .foregroundStyle(p.text)
                                .textSelection(.enabled)
                                .frame(maxWidth: .infinity, alignment: .leading)
                        }
                    }
                }
                .padding(12)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(p.pink, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                .padding(.bottom, 10)
            } else if !err.isEmpty {
                StatusText(text: err)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.bottom, 10)
            } else if !notice.isEmpty {
                StatusText(text: notice, error: false)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.bottom, 10)
            }
        }
    }

    private func headerSection(fill: Color) -> some View {
        let r = ripple
        let status = r?.status ?? "active"
        let vis = rippleStatusVisual(status, palette: p)
        let meta = [
            hub.t("rippleMembersCount", ["n": members.count]),
            hub.t("ripplePostsCount", ["n": max(posts.count, r?.postCount ?? 0)]),
            (r?.totalCostUsd ?? 0) > 0 ? String(format: "$%.4f", r!.totalCostUsd!) : nil,
        ].compactMap { $0 }.joined(separator: " · ")

        let projectDir: String? = {
            if let wd = r?.workdir?.trimmingCharacters(in: .whitespacesAndNewlines), !wd.isEmpty {
                return wd
            }
            if let rr = r?.repoRoot?.trimmingCharacters(in: .whitespacesAndNewlines), !rr.isEmpty {
                return rr
            }
            return nil
        }()
        let targetBranch: String? = {
            if let tb = r?.targetBranch?.trimmingCharacters(in: .whitespacesAndNewlines), !tb.isEmpty {
                return tb
            }
            return nil
        }()

        return VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .center, spacing: 8) {
                Image(systemName: StageStateOps.symbolName(for: .ripple))
                    .font(AppFont.font(.cardTitle, weight: .semibold))
                    .foregroundStyle(pal.accent)

                Text(r?.displayTitle ?? rippleId)
                    .font(AppFont.font(.cardTitle, weight: .bold))
                    .foregroundStyle(p.text)
                    .lineLimit(2)

                Spacer(minLength: 4)

                Tag(text: rippleStatusText(status, hub: hub), bg: vis.bg, fg: vis.fg)
            }

            if let goal = r?.goal?.trimmingCharacters(in: .whitespacesAndNewlines), !goal.isEmpty {
                Text(goal)
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.text2)
                    .lineLimit(3)
            }

            if projectDir != nil || targetBranch != nil {
                VStack(alignment: .leading, spacing: 3) {
                    if let dir = projectDir {
                        HStack(spacing: 5) {
                            Image(systemName: "folder")
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.mute)
                            Text("\(hub.t("rippleProjectDir")): \(dir)")
                                .font(AppFont.font(.caption, design: .monospaced))
                                .foregroundStyle(p.text2)
                                .lineLimit(1)
                                .truncationMode(.middle)
                                .textSelection(.enabled)
                        }
                    }
                    if let tb = targetBranch {
                        HStack(spacing: 5) {
                            Image(systemName: "arrow.triangle.branch")
                                .font(AppFont.font(.caption))
                                .foregroundStyle(pal.accent)
                            Text("\(hub.t("rippleTargetBranch")): \(tb)")
                                .font(AppFont.font(.caption, design: .monospaced))
                                .foregroundStyle(p.text2)
                                .lineLimit(1)
                                .truncationMode(.middle)
                                .textSelection(.enabled)
                        }
                    }
                }
            }

            let metaText = Text(meta)
                .font(AppFont.font(.caption, design: .monospaced))
                .foregroundStyle(p.mute)
                .lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1)

            ViewThatFits(in: .horizontal) {
                HStack(spacing: 8) {
                    metaText
                    Spacer(minLength: 4)
                    if live {
                        Button(status == "paused" ? hub.t("rippleResumeBtn") : hub.t("ripplePauseBtn")) {
                            feedbackCount += 1
                            Task { await togglePause() }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .disabled(busyAction)

                        Button(hub.t("rippleCloseBtn"), role: .destructive) {
                            feedbackCount += 1
                            closeCleanupWorktrees = true
                            showCloseConfirm = true
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .disabled(busyAction)
                    }
                }

                VStack(alignment: .leading, spacing: 8) {
                    metaText
                    if live {
                        FlowLayout(spacing: 8) {
                            Button(status == "paused" ? hub.t("rippleResumeBtn") : hub.t("ripplePauseBtn")) {
                                feedbackCount += 1
                                Task { await togglePause() }
                            }
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                            .disabled(busyAction)

                            Button(hub.t("rippleCloseBtn"), role: .destructive) {
                                feedbackCount += 1
                                closeCleanupWorktrees = true
                                showCloseConfirm = true
                            }
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                            .disabled(busyAction)
                        }
                    }
                }
            }
        }
        .padding(.top, 8)
        .padding(.bottom, 10)
    }

    private func boardSection(fill: Color, pageBg: Color) -> some View {
        let filterAliases: [String] = ["coordinator"] + members.compactMap { m in
            let a = (m.alias ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            return a.isEmpty ? nil : a
        }

        return ScrollView {
            LazyVStack(alignment: .leading, spacing: 10) {
                topBannersAndHeader(fill: fill)

                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 6) {
                        filterButton(label: hub.t("rippleFilterAll"), value: "")
                        ForEach(filterAliases, id: \.self) { alias in
                            filterButton(label: "@\(alias)", value: alias)
                        }
                    }
                }
                .padding(.bottom, 2)

                if filteredPosts.isEmpty {
                    Text(hub.t("rippleBoardEmpty"))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(.secondary)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(14)
                        .background(fill, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
                } else {
                    ForEach(filteredPosts) { post in
                        postCard(post, fill: fill)
                    }
                }
            }
            .padding(.horizontal, 16)
            .padding(.bottom, 14)
            .frame(maxWidth: 840, alignment: .leading)
            .frame(maxWidth: .infinity)
        }
        .scrollDismissesKeyboard(.interactively)
        .hubDismissKeyboardOnTap()
        .hubFloatingComposerBar(fadeColor: pageBg) {
            if live {
                HStack(alignment: .bottom, spacing: 8) {
                    TextField(hub.t("ripplePostPlaceholder"), text: hub.chatDraftBinding(for: rippleDraftKey), axis: .vertical)
                        .lineLimit(1...4)
                        .textFieldStyle(.plain)
                        .font(AppFont.font(.body))
                        .focused($postFocused)
                        .frame(maxWidth: .infinity, minHeight: platformIsTouch ? platformMinHitTarget : 28, alignment: .center)
                        .padding(.horizontal, 12)
                        .padding(.vertical, 8)
                        .background(fill, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
                        .contentShape(RoundedRectangle(cornerRadius: 14, style: .continuous))
                        .onTapGesture { postFocused = true }
                        .onSubmit { sendBoardPost() }

                    Button {
                        feedbackCount += 1
                        sendBoardPost()
                    } label: {
                        HubLoadingLabel(loading: posting) {
                            Text(hub.t("ripplePostSend"))
                        }
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(pal.accent)
                    .foregroundStyle(pal.text)
                    .controlSize(platformControlSize)
                    .disabled(posting || postDraftText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
                .padding(.horizontal, 16)
                .padding(.vertical, 10)
            }
        }
    }

    private func filterButton(label: String, value: String) -> some View {
        let active = memberFilter == value
        return Group {
            if active {
                Button(label) {
                    feedbackCount += 1
                    memberFilter = value
                }
                .buttonStyle(.borderedProminent)
                .tint(pal.accent)
                .foregroundStyle(pal.text)
                .controlSize(platformControlSize)
                .accessibilityAddTraits(.isSelected)
            } else {
                Button(label) {
                    feedbackCount += 1
                    memberFilter = value
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
            }
        }
    }

    private func postCard(_ post: RipplePost, fill: Color) -> some View {
        let author = authorLabel(post)
        let isSystem = post.authorKind == "system"
        let isCoord = post.authorKind == "coordinator"
        let isUser = post.authorKind == "user"
        let timeStr = formatShortTime(post.createdAt)

        return VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 6) {
                if post.authorKind == "coordinator" || post.authorKind == "member" {
                    let isMember = post.authorKind == "member"
                    let avId = isMember
                        ? "\(botId):\(post.authorAlias ?? post.authorId ?? "\(post.seq)")"
                        : botId
                    let isRunning = isMember && members.contains { m in
                        (m.id == post.authorId || (post.authorAlias != nil && m.alias == post.authorAlias)) && isSubBotRunning(m.status)
                    }
                    BotAvatar(
                        id: avId,
                        size: 16,
                        color: parentBotColorHex(botId, bots: hub.bots),
                        busy: isRunning,
                        subBot: isMember
                    )
                }
                Text(author)
                    .font(AppFont.font(.secondary, weight: .semibold))
                    .foregroundStyle(isCoord || isUser ? pal.accent : (isSystem ? p.mute : p.text))
                    .lineLimit(1)

                Spacer(minLength: 4)

                Text(timeStr.isEmpty ? "#\(post.seq)" : "#\(post.seq) · \(timeStr)")
                    .font(AppFont.font(.caption, design: .monospaced))
                    .foregroundStyle(p.mute)
                    .lineLimit(1)
            }

            if let mentions = post.mentions, !mentions.isEmpty {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 4) {
                        ForEach(mentions, id: \.self) { m in
                            Text("@\(m)")
                                .font(AppFont.font(.caption, weight: .medium, design: .monospaced))
                                .foregroundStyle(pal.accent)
                                .lineLimit(1)
                                .fixedSize(horizontal: true, vertical: false)
                                .padding(.horizontal, 6)
                                .padding(.vertical, 2)
                                .background(pal.soft, in: Capsule())
                        }
                    }
                }
            }

            MarkdownText(text: post.body)
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(fill, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 16, style: .continuous)
                .strokeBorder(isSystem ? p.s2 : Color.clear, lineWidth: 0.5)
        )
    }

    private func membersSection(fill: Color) -> some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                topBannersAndHeader(fill: fill)

                if live {
                    HStack {
                        Spacer()
                        Button {
                            feedbackCount += 1
                            addErr = ""
                            showAddMember = true
                        } label: {
                            Label(hub.t("rippleAddMemberBtn"), systemImage: "plus")
                        }
                        .buttonStyle(.borderedProminent)
                        .tint(pal.accent)
                        .foregroundStyle(pal.text)
                        .controlSize(platformControlSize)
                    }
                }

                if members.isEmpty {
                    Text(hub.t("rippleMembersEmpty"))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(.secondary)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(14)
                        .background(fill, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
                } else {
                    if !activeMembers.isEmpty {
                        memberGroup(title: hub.t("rippleMembersActive"), list: activeMembers, fill: fill)
                    }
                    if !standingByMembers.isEmpty {
                        memberGroup(title: hub.t("rippleMembersStandingBy"), list: standingByMembers, fill: fill)
                    }
                    if !retiredMembers.isEmpty {
                        memberGroup(title: hub.t("rippleMembersRetired"), list: retiredMembers, fill: fill)
                    }
                }
            }
            .padding(.horizontal, 16)
            .padding(.bottom, 16)
            .frame(maxWidth: 840, alignment: .leading)
            .frame(maxWidth: .infinity)
        }
        .scrollDismissesKeyboard(.interactively)
    }

    private func memberGroup(title: String, list: [BotTask], fill: Color) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text(title)
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(p.mute)
                Spacer()
                Text("\(list.count)")
                    .font(AppFont.font(.caption, design: .monospaced))
                    .foregroundStyle(p.mute)
            }
            .padding(.horizontal, 4)

            ForEach(list) { member in
                memberRow(member, fill: fill)
            }
        }
    }

    private func memberRow(_ member: BotTask, fill: Color) -> some View {
        let vis = taskStatusVisual(member.status, palette: p)
        let alias = (member.alias ?? "").isEmpty ? member.displayTitle : "@\(member.alias!)"
        let routing = taskRoutingDisplay(for: member.placement, nodes: hub.nodes, hub: hub)
        let activeTool = member.status == "running" ? (hub.taskTools[member.id] ?? "") : ""
        let meta = [
            member.role,
            member.harness,
            member.model,
            member.isolation,
            member.effectiveWorktreeBranch,
        ].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · ")
        let canLand = member.isolation == "worktree"
            && !(member.worktreePath ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            && (member.status == "waiting" || member.status == "completed" || member.status == "paused_quota")

        return VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                BotAvatar(
                    id: subBotAvatarSeed(member),
                    size: 28,
                    color: parentBotColorHex(member.botId.isEmpty ? botId : member.botId, bots: hub.bots),
                    busy: isSubBotRunning(member.status),
                    subBot: true
                )
                Text(alias)
                    .font(AppFont.font(.body, weight: .semibold))
                    .foregroundStyle(p.text)
                    .lineLimit(1)

                Spacer(minLength: 4)

                Tag(text: taskStatusText(member.status, hub: hub), bg: vis.bg, fg: vis.fg)
            }

            if let routing {
                TaskRoutingInlineView(
                    routing: routing,
                    neutralBg: inWideStage ? p.card : p.s1
                )
            }

            if !meta.isEmpty {
                Text(meta)
                    .font(AppFont.font(.caption, design: .monospaced))
                    .foregroundStyle(p.mute)
                    .lineLimit(2)
            }

            if !activeTool.isEmpty {
                Text(hub.t("callingTool", ["tool": activeTool]))
                    .font(AppFont.font(.caption, design: .monospaced))
                    .foregroundStyle(pal.accent)
                    .lineLimit(1)
            } else if let e = member.error, !e.isEmpty {
                Text(e)
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.danger)
                    .lineLimit(2)
            }

            FlowLayout(spacing: 8) {
                Button(hub.t("rippleInspectBtn")) {
                    feedbackCount += 1
                    router.openTask(botId: botId, task: member)
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)

                if let memberAlias = member.alias, !memberAlias.isEmpty {
                    if canLand {
                        Button(hub.t("taskLandBtn")) {
                            feedbackCount += 1
                            landRemoveWorktree = true
                            landingMember = member
                        }
                        .buttonStyle(.borderedProminent)
                        .tint(pal.accent)
                        .foregroundStyle(pal.text)
                        .controlSize(platformControlSize)
                        .disabled(busyAction)
                    }

                    if live {
                        if member.status == "waiting" || member.status == "paused_quota" {
                            Button(hub.t("rippleSwitchModelBtn")) {
                                feedbackCount += 1
                                switchHarness = member.harness ?? ""
                                switchModel = member.model ?? ""
                                switchReason = ""
                                switchErr = ""
                                switchingMember = member
                            }
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                            .disabled(busyAction)
                        }

                        if !member.isTerminal {
                            Button(hub.t("rippleRetireBtn"), role: .destructive) {
                                feedbackCount += 1
                                confirm = ConfirmItem(
                                    title: hub.t("rippleRetireConfirmTitle", ["alias": alias]),
                                    message: hub.t("rippleRetireConfirmDesc")
                                ) {
                                    await performRetireMember(alias: memberAlias, force: false)
                                }
                            }
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                            .disabled(busyAction)
                        }
                    }
                }
            }
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(fill, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
    }

    private struct GraphNode: Identifiable {
        let id: String
        let label: String
        let kind: String
        let task: BotTask?
        let angle: Double
    }

    private func graphNodes() -> [GraphNode] {
        var nodes: [(id: String, label: String, kind: String, task: BotTask?)] = [
            ("coordinator", hub.t("rippleAuthorCoordinator"), "coordinator", nil),
        ]
        if posts.contains(where: { $0.authorKind == "user" }) {
            nodes.append(("user", hub.t("rippleAuthorUser"), "user", nil))
        }
        for m in members {
            let alias = (m.alias ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            guard !alias.isEmpty else { continue }
            nodes.append((alias.lowercased(), "@\(alias)", m.status, m))
        }
        let count = max(1, nodes.count)
        return nodes.enumerated().map { idx, n in
            let angle = -Double.pi / 2 + (2 * Double.pi * Double(idx)) / Double(count)
            return GraphNode(id: n.id, label: n.label, kind: n.kind, task: n.task, angle: angle)
        }
    }

    private func graphSection(fill: Color) -> some View {
        let allPosts = posts
        let clampedStep = min(max(graphStep, 0), allPosts.count)
        let visiblePosts = clampedStep > 0 ? Array(allPosts.prefix(clampedStep)) : allPosts
        let activePost = clampedStep > 0 && clampedStep <= allPosts.count ? allPosts[clampedStep - 1] : allPosts.last
        let nodes = graphNodes()

        return ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                topBannersAndHeader(fill: fill)

                if allPosts.isEmpty && members.isEmpty {
                    Text(hub.t("rippleGraphEmpty"))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(.secondary)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(14)
                        .background(fill, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
                } else {
                    if !allPosts.isEmpty {
                        VStack(alignment: .leading, spacing: 8) {
                            HStack(spacing: 8) {
                                Button {
                                    feedbackCount += 1
                                    graphPlaying = false
                                    graphStep = max(1, (clampedStep > 0 ? clampedStep : allPosts.count) - 1)
                                } label: {
                                    Image(systemName: "backward.frame.fill")
                                }
                                .buttonStyle(.bordered)
                                .controlSize(platformControlSize)
                                .accessibilityLabel(hub.t("rippleGraphBack"))
                                .help(hub.t("rippleGraphBack"))

                                Button {
                                    feedbackCount += 1
                                    if !graphPlaying && graphStep >= allPosts.count {
                                        graphStep = 1
                                    }
                                    graphPlaying.toggle()
                                } label: {
                                    Image(systemName: graphPlaying ? "pause.fill" : "play.fill")
                                }
                                .buttonStyle(.borderedProminent)
                                .tint(pal.accent)
                                .foregroundStyle(pal.text)
                                .controlSize(platformControlSize)
                                .accessibilityLabel(hub.t(graphPlaying ? "rippleGraphPause" : "rippleGraphPlay"))
                                .help(hub.t(graphPlaying ? "rippleGraphPause" : "rippleGraphPlay"))

                                Button {
                                    feedbackCount += 1
                                    graphPlaying = false
                                    graphStep = min(allPosts.count, clampedStep + 1)
                                } label: {
                                    Image(systemName: "forward.frame.fill")
                                }
                                .buttonStyle(.bordered)
                                .controlSize(platformControlSize)
                                .accessibilityLabel(hub.t("rippleGraphForward"))
                                .help(hub.t("rippleGraphForward"))

                                Spacer()

                                Text(hub.t("rippleGraphStep", ["step": clampedStep, "total": allPosts.count]))
                                    .font(AppFont.font(.caption, design: .monospaced))
                                    .foregroundStyle(p.mute)
                            }

                            if allPosts.count > 1 {
                                Slider(
                                    value: Binding(
                                        get: { Double(max(1, clampedStep)) },
                                        set: { v in
                                            graphPlaying = false
                                            graphStep = Int(v.rounded())
                                        }
                                    ),
                                    in: 1...Double(allPosts.count),
                                    step: 1
                                )
                                .tint(pal.accent)
                                .accessibilityLabel(hub.t("rippleTabGraph"))
                                .accessibilityValue(hub.t("rippleGraphStep", ["step": clampedStep, "total": allPosts.count]))
                            }
                        }
                        .padding(12)
                        .background(fill, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
                    }

                    GeometryReader { geo in
                        let w = max(geo.size.width, 260)
                        let h = max(geo.size.height, 260)
                        let cx = w / 2
                        let cy = h / 2
                        let rx = max(44, min(w * 0.34, w / 2 - 58))
                        let ry = max(44, h * 0.34)
                        let posById: [String: CGPoint] = Dictionary(uniqueKeysWithValues: nodes.map { n in
                            (n.id, CGPoint(x: cx + rx * cos(n.angle), y: cy + ry * sin(n.angle)))
                        })

                        ZStack {
                            Canvas { ctx, _ in
                                for (idx, post) in visiblePosts.enumerated() {
                                    let fromId = (post.authorAlias ?? post.authorKind).lowercased()
                                    guard let fromPt = posById[fromId] else { continue }
                                    let targets: [String] = (post.mentions ?? []).flatMap { m -> [String] in
                                        let lm = m.lowercased()
                                        if lm == "all" {
                                            return nodes.map(\.id).filter { $0 != fromId }
                                        }
                                        return [lm]
                                    }
                                    let isActiveEdge = activePost?.seq == post.seq
                                    let strokeColor = isActiveEdge ? pal.accent : p.mute.opacity(0.35)
                                    let lineWidth: CGFloat = isActiveEdge ? 2.2 : 1.0
                                    let offset = CGFloat((idx % 3) - 1) * 10
                                    for tid in targets {
                                        guard tid != fromId, let toPt = posById[tid] else { continue }
                                        let mid = CGPoint(
                                            x: (fromPt.x + toPt.x) / 2 + offset,
                                            y: (fromPt.y + toPt.y) / 2 - 14 + offset
                                        )
                                        var path = Path()
                                        path.move(to: fromPt)
                                        path.addQuadCurve(to: toPt, control: mid)
                                        ctx.stroke(path, with: .color(strokeColor), lineWidth: lineWidth)
                                    }
                                }
                            }

                            ForEach(nodes) { node in
                                if let pt = posById[node.id] {
                                    let isSender = (activePost?.authorAlias ?? activePost?.authorKind)?.lowercased() == node.id
                                    let isTarget = (activePost?.mentions ?? []).contains {
                                        let lm = $0.lowercased()
                                        return lm == node.id || (lm == "all" && !isSender)
                                    }
                                    Button {
                                        feedbackCount += 1
                                        if let task = node.task {
                                            router.openTask(botId: botId, task: task)
                                        } else {
                                            memberFilter = node.id == "coordinator" ? "coordinator" : ""
                                            tab = .board
                                        }
                                    } label: {
                                        Text(node.label)
                                            .font(AppFont.font(.caption, weight: .semibold))
                                            .foregroundStyle(isSender ? pal.text : p.text)
                                            .lineLimit(1)
                                            .frame(maxWidth: 100)
                                            .padding(.horizontal, 10)
                                            .padding(.vertical, 6)
                                            .background(
                                                isSender ? pal.accent : (inWideStage ? p.card : p.page),
                                                in: Capsule()
                                            )
                                            .overlay(
                                                Capsule().stroke(
                                                    isSender || isTarget ? pal.accent : p.s2,
                                                    lineWidth: isSender || isTarget ? 1.5 : 0.75
                                                )
                                            )
                                            .hubCompactPillHitTarget()
                                    }
                                    .buttonStyle(PressStyle())
                                    .position(pt)
                                }
                            }
                        }
                    }
                    .frame(height: 300)
                    .background(fill, in: RoundedRectangle(cornerRadius: 16, style: .continuous))

                    if let activePost {
                        postCard(activePost, fill: fill)
                    }
                }
            }
            .padding(.horizontal, 16)
            .padding(.bottom, 16)
            .frame(maxWidth: 840, alignment: .leading)
            .frame(maxWidth: .infinity)
        }
        .scrollDismissesKeyboard(.interactively)
    }

    private var addMemberSheet: some View {
        let forkChoices: [(String, String)] = [("", hub.t("rippleMemberForkNone"))] + members.compactMap { m in
            let a = (m.alias ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            return a.isEmpty ? nil : (a, "@\(a)")
        }

        return HubSheetScaffold(
            title: hub.t("rippleAddMemberTitle"),
            onClose: { showAddMember = false },
            actionTitle: hub.t("rippleMemberAddSubmit"),
            actionDisabled: addAlias.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                || addBrief.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
            loading: addingMember,
            onAction: { Task { await submitAddMember() } }
        ) {
            Form {
                if !addErr.isEmpty {
                    Section {
                        StatusText(text: addErr)
                    }
                }
                Section {
                    HubFormField(label: hub.t("rippleMemberAliasLabel")) {
                        TextField(hub.t("rippleMemberAliasPh"), text: $addAlias)
                            .monoInput()
                    }
                    HubMenuPicker(
                        title: hub.t("rippleMemberRoleLabel"),
                        selection: $addRole,
                        options: [
                            ("worker", hub.t("rippleRoleWorker")),
                            ("verifier", hub.t("rippleRoleVerifier")),
                            ("reviewer", hub.t("rippleRoleReviewer")),
                        ]
                    )
                    HubMenuPicker(
                        title: hub.t("rippleMemberIsolationLabel"),
                        selection: $addIsolation,
                        options: [
                            ("worktree", hub.t("rippleIsolationWorktree")),
                            ("current", hub.t("rippleIsolationShared")),
                        ]
                    )
                    if forkChoices.count > 1 {
                        HubMenuPicker(
                            title: hub.t("rippleMemberForkLabel"),
                            selection: $addForkFrom,
                            options: forkChoices
                        )
                    }
                }
                Section {
                    let rippleHarnesses = installedHarnessList(from: hub)
                    let effectiveAddHarness = addHarness.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                        ? (bot?.harness ?? hub.settings?.defaultHarness ?? "")
                        : addHarness.trimmingCharacters(in: .whitespacesAndNewlines)
                    HubMenuPicker(
                        title: hub.t("taskHarnessLabel"),
                        selection: Binding(
                            get: { addHarness },
                            set: { next in
                                guard next != addHarness else { return }
                                addHarness = next
                                addModel = ""
                                if !next.isEmpty { Task { _ = try? await hub.loadModels(next) } }
                            }
                        ),
                        options: [("", hub.t("taskFollowBot"))] + rippleHarnesses.map { ($0.id, $0.title) },
                        fallbackLabel: addHarness.isEmpty ? hub.t("taskFollowBot") : harnessLabelForSelection(addHarness, from: hub)
                    )
                    HubFormField(label: hub.t("taskModelLabel")) {
                        if effectiveAddHarness.isEmpty {
                            GlobalModelFieldRow(
                                title: hub.t("taskModelLabel"),
                                defaultHarness: hub.settings?.defaultHarness ?? rippleHarnesses.first?.id ?? "",
                                harnesses: rippleHarnesses,
                                text: $addModel,
                                placeholder: hub.t("taskModelPh"),
                                accentColor: pal.accent,
                                onError: { addErr = $0 }
                            )
                        } else {
                            ModelFieldRow(
                                title: hub.t("taskModelLabel"),
                                harness: effectiveAddHarness,
                                text: $addModel,
                                placeholder: hub.t("taskModelPh"),
                                accentColor: pal.accent,
                                onError: { addErr = $0 }
                            )
                        }
                    }
                }
                Section {
                    HubFormField(label: hub.t("rippleMemberBriefLabel")) {
                        TextField(hub.t("rippleMemberBriefPh"), text: $addBrief, axis: .vertical)
                            .lineLimit(3...8)
                    }
                }
            }
            .hubForm()
        }
    }

    private func switchModelSheet(_ member: BotTask) -> some View {
        let alias = member.alias ?? member.displayTitle
        return HubSheetScaffold(
            title: hub.t("rippleSwitchModelTitle", ["alias": "@\(alias)"]),
            onClose: { switchingMember = nil },
            actionTitle: hub.t("confirm"),
            actionDisabled: switchModel.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                && switchHarness.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
            loading: switchingBusy,
            onAction: { Task { await submitSwitchModel(member) } }
        ) {
            Form {
                if !switchErr.isEmpty {
                    Section {
                        StatusText(text: switchErr)
                    }
                }
                Section {
                    let rippleHarnesses = installedHarnessList(from: hub)
                    let effectiveSwitchHarness = switchHarness.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                        ? (member.harness ?? bot?.harness ?? hub.settings?.defaultHarness ?? "")
                        : switchHarness.trimmingCharacters(in: .whitespacesAndNewlines)
                    HubMenuPicker(
                        title: hub.t("taskHarnessLabel"),
                        selection: Binding(
                            get: { switchHarness },
                            set: { next in
                                guard next != switchHarness else { return }
                                switchHarness = next
                                switchModel = ""
                                if !next.isEmpty { Task { _ = try? await hub.loadModels(next) } }
                            }
                        ),
                        options: [("", hub.t("taskFollowBot"))] + rippleHarnesses.map { ($0.id, $0.title) },
                        fallbackLabel: switchHarness.isEmpty ? hub.t("taskFollowBot") : harnessLabelForSelection(switchHarness, from: hub)
                    )
                    HubFormField(label: hub.t("taskModelLabel")) {
                        if effectiveSwitchHarness.isEmpty {
                            GlobalModelFieldRow(
                                title: hub.t("taskModelLabel"),
                                defaultHarness: hub.settings?.defaultHarness ?? rippleHarnesses.first?.id ?? "",
                                harnesses: rippleHarnesses,
                                text: $switchModel,
                                placeholder: hub.t("taskModelPh"),
                                allowDefault: false,
                                accentColor: pal.accent,
                                onError: { switchErr = $0 }
                            )
                        } else {
                            ModelFieldRow(
                                title: hub.t("taskModelLabel"),
                                harness: effectiveSwitchHarness,
                                text: $switchModel,
                                placeholder: hub.t("taskModelPh"),
                                allowDefault: false,
                                accentColor: pal.accent,
                                onError: { switchErr = $0 }
                            )
                        }
                    }
                    HubFormField(label: hub.t("rippleSwitchReasonLabel")) {
                        TextField(hub.t("rippleSwitchReasonPh"), text: $switchReason)
                    }
                }
            }
            .hubForm()
        }
    }

    private var closeRippleSheet: some View {
        let titleText = ripple?.displayTitle ?? rippleId
        return HubSheetScaffold(
            title: hub.t("rippleCloseConfirmTitle", ["title": titleText]),
            closeTitle: hub.t("cancel"),
            onClose: {
                if !busyAction { showCloseConfirm = false }
            },
            actionTitle: hub.t("rippleCloseBtn"),
            actionRole: .destructive,
            actionDisabled: busyAction,
            loading: busyAction,
            onAction: {
                feedbackCount += 1
                Task {
                    await closeRipple(cleanupWorktrees: closeCleanupWorktrees)
                    showCloseConfirm = false
                }
            }
        ) {
            Form {
                Section {
                    Text(hub.t("rippleCloseConfirmDesc"))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.text2)
                        .fixedSize(horizontal: false, vertical: true)
                    Toggle(hub.t("rippleCloseCleanupWorktrees"), isOn: $closeCleanupWorktrees)
                        .tint(p.sageInk)
                }
            }
            .hubForm()
        }
        .hubSheetFrame(width: 440, height: 280)
    }

    private func landMemberSheet(_ member: BotTask) -> some View {
        let rawAlias = member.alias ?? ""
        let displayAlias = rawAlias.isEmpty ? member.displayTitle : "@\(rawAlias)"
        return HubSheetScaffold(
            title: hub.t("taskLandConfirmTitle", ["title": displayAlias]),
            closeTitle: hub.t("cancel"),
            onClose: {
                if !busyAction { landingMember = nil }
            },
            actionTitle: hub.t("taskLandBtn"),
            actionDisabled: busyAction || rawAlias.isEmpty,
            loading: busyAction,
            onAction: {
                Task {
                    await performLandMember(alias: rawAlias, removeWorktree: landRemoveWorktree)
                    landingMember = nil
                }
            }
        ) {
            Form {
                Section {
                    Text(hub.t("taskLandConfirmDesc"))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.text2)
                        .fixedSize(horizontal: false, vertical: true)
                    Toggle(hub.t("taskLandRemoveWorktree"), isOn: $landRemoveWorktree)
                        .tint(p.sageInk)
                }
            }
            .hubForm()
        }
        .hubSheetFrame(width: 440, height: 280)
    }

    private func authorLabel(_ post: RipplePost) -> String {
        switch post.authorKind {
        case "coordinator":
            return hub.t("rippleAuthorCoordinator")
        case "user":
            return hub.t("rippleAuthorUser")
        case "system":
            return hub.t("rippleAuthorSystem")
        default:
            let a = (post.authorAlias ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            return a.isEmpty ? post.authorKind : "@\(a)"
        }
    }

    private func loadAll() async {
        err = ""
        conflictFiles = []
        conflictBranch = nil
        notice = ""
        do {
            let fetched = try await hub.fetchRipple(rippleId)
            guard !Task.isCancelled else { return }
            fallbackRipple = fetched
            if let list = fetched.members {
                for m in list { hub.upsertBotTask(m) }
            }
            _ = try await hub.fetchRipplePosts(rippleId, afterSeq: 0, limit: 300)
            graphStep = posts.count
        } catch is CancellationError {
            return
        } catch {
            err = errText(error, hub.t("opFailed"))
        }
    }

    private func refreshIncremental() async {
        let lastSeq = hub.rippleFetchedMaxSeq[rippleId] ?? 0
        _ = try? await hub.fetchRipplePosts(rippleId, afterSeq: lastSeq, limit: 200)
        if let updated = try? await hub.fetchRipple(rippleId) {
            fallbackRipple = updated
            if let list = updated.members {
                for m in list { hub.upsertBotTask(m) }
            }
        }
    }

    private func togglePause() async {
        guard !busyAction, let r = ripple else { return }
        busyAction = true
        defer { busyAction = false }
        err = ""
        conflictFiles = []
        conflictBranch = nil
        notice = ""
        let nextStatus = r.status == "paused" ? "active" : "paused"
        do {
            fallbackRipple = try await hub.updateRipple(rippleId, status: nextStatus)
        } catch {
            err = errText(error, hub.t("opFailed"))
        }
    }

    private func closeRipple(cleanupWorktrees: Bool) async {
        guard !busyAction else { return }
        busyAction = true
        defer { busyAction = false }
        err = ""
        conflictFiles = []
        conflictBranch = nil
        notice = ""
        do {
            fallbackRipple = try await hub.updateRipple(
                rippleId,
                status: "completed",
                cleanupWorktrees: cleanupWorktrees
            )
            await refreshIncremental()
        } catch {
            err = errText(error, hub.t("opFailed"))
        }
    }

    private func sendBoardPost() {
        let text = postDraftText.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty, !posting else { return }
        hub.setChatDraft("", for: rippleDraftKey)
        posting = true
        err = ""
        conflictFiles = []
        conflictBranch = nil
        notice = ""
        Task {
            defer { posting = false }
            do {
                _ = try await hub.postRippleBoard(rippleId, body: text)
                graphStep = posts.count
            } catch {
                hub.setChatDraft(text, for: rippleDraftKey)
                err = errText(error, hub.t("opFailed"))
            }
        }
    }

    private func submitAddMember() async {
        let alias = addAlias.trimmingCharacters(in: .whitespacesAndNewlines)
        let brief = addBrief.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !alias.isEmpty, !brief.isEmpty, !addingMember else { return }
        addingMember = true
        defer { addingMember = false }
        addErr = ""
        var body: [String: Any] = [
            "alias": alias,
            "role": addRole,
            "isolation": addIsolation,
            "brief": brief,
        ]
        let h = addHarness.trimmingCharacters(in: .whitespacesAndNewlines)
        let m = addModel.trimmingCharacters(in: .whitespacesAndNewlines)
        if !h.isEmpty { body["harness"] = h }
        if !m.isEmpty { body["model"] = m }
        if !addForkFrom.isEmpty { body["forkFrom"] = addForkFrom }
        do {
            _ = try await hub.addRippleMembers(rippleId, body)
            addAlias = ""
            addBrief = ""
            addForkFrom = ""
            showAddMember = false
            await refreshIncremental()
        } catch {
            addErr = errText(error, hub.t("opFailed"))
        }
    }

    private func submitSwitchModel(_ member: BotTask) async {
        guard let alias = member.alias, !alias.isEmpty, !switchingBusy else { return }
        switchingBusy = true
        defer { switchingBusy = false }
        switchErr = ""
        do {
            _ = try await hub.switchRippleMemberModel(
                rippleId,
                alias: alias,
                harness: switchHarness,
                model: switchModel,
                reason: switchReason
            )
            switchingMember = nil
            await refreshIncremental()
        } catch {
            switchErr = errText(error, hub.t("opFailed"))
        }
    }

    private func performLandMember(alias: String, removeWorktree: Bool) async {
        guard !busyAction else { return }
        busyAction = true
        defer { busyAction = false }
        err = ""
        conflictFiles = []
        conflictBranch = nil
        notice = ""
        do {
            let res = try await hub.landRippleMember(rippleId, alias: alias, removeWorktree: removeWorktree)
            if res.clean == true {
                notice = hub.t("taskLandClean")
            } else {
                let count = res.appliedFiles?.count ?? 0
                let tb = (res.targetBranch ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                if !tb.isEmpty {
                    notice = hub.t("taskLandDoneBranch", ["n": count, "branch": tb])
                } else {
                    notice = hub.t("taskLandDone", ["n": count])
                }
            }
            await refreshIncremental()
        } catch {
            if let he = error as? HubError, let conflicts = he.conflicts, !conflicts.isEmpty {
                conflictFiles = conflicts
                conflictBranch = he.branch
            }
            err = errText(error, hub.t("taskLandFailed"))
        }
    }

    private func performRetireMember(alias: String, force: Bool) async {
        guard !busyAction else { return }
        busyAction = true
        defer { busyAction = false }
        err = ""
        conflictFiles = []
        conflictBranch = nil
        notice = ""
        do {
            _ = try await hub.retireRippleMember(rippleId, alias: alias, force: force)
            await refreshIncremental()
        } catch {
            if !force {
                let he = error as? HubError
                let msg = errText(error, hub.t("opFailed"))
                let isUnlanded = (he?.code == "worktree_unlanded_changes")
                    || msg.lowercased().contains("unlanded")
                if isUnlanded {
                    let fileHint: String = {
                        guard let files = he?.files, !files.isEmpty else { return "" }
                        let preview = files.prefix(8).joined(separator: "\n")
                        let extra = files.count > 8 ? "\n…" : ""
                        return "\n\n\(preview)\(extra)"
                    }()
                    confirm = ConfirmItem(
                        title: hub.t("rippleRetireForceTitle", ["alias": "@\(alias)"]),
                        message: hub.t("rippleRetireForceDesc") + fileHint
                    ) {
                        await performRetireMember(alias: alias, force: true)
                    }
                    return
                }
            }
            err = errText(error, hub.t("opFailed"))
        }
    }
}
