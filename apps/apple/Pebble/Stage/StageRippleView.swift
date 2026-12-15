import SwiftUI

struct StageRippleView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    var botId: String
    var rippleId: String
    var inWideStage: Bool = false

    @State private var fallbackRipple: Ripple?
    @FocusState private var postFocused: Bool

    private var rippleDraftKey: String {
        HubStore.rippleDraftKey(rippleId)
    }

    private var postDraftText: String {
        hub.draftChannel(rippleDraftKey).rippleText
    }

    @State private var posting = false
    @State private var busyAction = false
    @State private var err = ""
    @State private var conflictFiles: [String] = []
    @State private var conflictBranch: String? = nil
    @State private var notice = ""
    @State private var timelineOpen = false

    @State private var showDetailsSheet = false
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

    private var live: Bool {
        ripple?.isActive ?? false
    }

    private var workers: [BotTask] {
        members.filter { !isReviewerRole($0.role) }
    }

    private var reviews: [BotTask] {
        members.filter { isReviewerRole($0.role) }
    }

    private var blockedMembers: [BotTask] {
        members.filter { isSubBotBlocked($0.status) }
    }

    private var landableMembers: [BotTask] {
        members.filter { canLandMember($0) }
    }

    private var completedWorkersCount: Int {
        workers.filter { $0.status == "completed" }.count
    }

    private var runningReviewsCount: Int {
        reviews.filter { isSubBotRunning($0.status) }.count
    }

    private var runningAnyCount: Int {
        members.filter { isSubBotRunning($0.status) }.count
    }

    var body: some View {
        let sectionFill = inWideStage ? p.s1 : p.card
        let pageBg = inWideStage ? p.card : p.page

        ScrollView {
            LazyVStack(alignment: .leading, spacing: 14) {
                headerSection

                statusBanners

                if !blockedMembers.isEmpty {
                    attentionSection(fill: sectionFill)
                }

                if members.isEmpty {
                    Text(hub.t("rippleMembersEmpty"))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.mute)
                        .frame(maxWidth: .infinity, alignment: .center)
                        .padding(.vertical, 24)
                        .padding(.horizontal, 16)
                        .background(sectionFill, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
                } else {
                    if !workers.isEmpty {
                        taskGroupSection(
                            title: hub.t("rippleSectionWorkers"),
                            items: workers,
                            fill: sectionFill
                        )
                    }
                    if !reviews.isEmpty {
                        taskGroupSection(
                            title: hub.t("rippleSectionReviews"),
                            items: reviews,
                            fill: sectionFill
                        )
                    }
                }

                timelineSection
            }
            .padding(.horizontal, 16)
            .padding(.top, 12)
            .padding(.bottom, 16)
            .frame(maxWidth: 760, alignment: .leading)
            .frame(maxWidth: .infinity)
        }
        .scrollDismissesKeyboard(.interactively)
        .hubDismissKeyboardOnTap()
        .hubFloatingComposerBar(fadeColor: pageBg) {
            if live {
                HStack(alignment: .bottom, spacing: 8) {
                    TextField(
                        hub.t("rippleSteerPlaceholder"),
                        text: hub.chatDraftBinding(for: rippleDraftKey),
                        axis: .vertical
                    )
                    .lineLimit(1...4)
                    .textFieldStyle(.plain)
                    .font(AppFont.font(.body))
                    .focused($postFocused)
                    .frame(
                        maxWidth: .infinity,
                        minHeight: platformIsTouch ? platformMinHitTarget : 28,
                        alignment: .center
                    )
                    .padding(.horizontal, 14)
                    .padding(.vertical, 8)
                    .background(sectionFill, in: RoundedRectangle(cornerRadius: 20, style: .continuous))
                    .contentShape(RoundedRectangle(cornerRadius: 20, style: .continuous))
                    .onTapGesture { postFocused = true }
                    .onSubmit { sendBoardPost() }

                    Button {
                        feedbackCount += 1
                        sendBoardPost()
                    } label: {
                        HubLoadingLabel(loading: posting) {
                            Image(systemName: "arrow.up")
                                .font(AppFont.font(.secondary, weight: .semibold))
                        }
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(pal.accent)
                    .hubProminentForeground(disabled: posting || postDraftText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty, activeForeground: pal.text)
                    .controlSize(platformControlSize)
                    .accessibilityLabel(hub.t("ripplePostSend"))
                    .help(hub.t("ripplePostSend"))
                    .disabled(posting || postDraftText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
                .padding(.horizontal, 16)
                .padding(.vertical, 8)
                .frame(maxWidth: 792)
                .frame(maxWidth: .infinity)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(pageBg)
        .sensoryFeedback(.selection, trigger: feedbackCount)
        .sheet(isPresented: $showDetailsSheet) {
            detailsSheet
        }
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
        .task(id: "\(botId)|\(rippleId)") {
            await loadAll()
        }
        .onChange(of: hub.rippleEventSeq[rippleId] ?? 0) { _, _ in
            Task { await refreshIncremental() }
        }
    }

    private var headerStatusInfo: (text: String, color: Color, showDot: Bool) {
        guard let r = ripple else { return ("", p.mute, false) }
        if !live {
            let color = r.status == "completed" ? p.sageInk : p.mute
            return (rippleStatusText(r.status, hub: hub), color, true)
        }
        if !blockedMembers.isEmpty {
            return (hub.t("rippleBlockedCount", ["n": blockedMembers.count]), p.busyInk, true)
        }
        var parts: [String] = []
        if !workers.isEmpty {
            parts.append(hub.t("rippleProgressSummary", ["done": completedWorkersCount, "total": workers.count]))
        }
        if runningReviewsCount > 0 {
            parts.append(hub.t("rippleReviewingCount", ["n": runningReviewsCount]))
        }
        if !parts.isEmpty {
            let color = runningAnyCount > 0 ? p.sageInk : p.mute
            return (parts.joined(separator: " · "), color, true)
        }
        let color = r.status == "paused" ? p.busyInk : p.sageInk
        return (rippleStatusText(r.status, hub: hub), color, true)
    }

    private var headerSection: some View {
        let r = ripple
        let statusInfo = headerStatusInfo

        return VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .top, spacing: 10) {
                Text(r?.displayTitle ?? rippleId)
                    .font(AppFont.font(.title, weight: .bold))
                    .foregroundStyle(p.text)
                    .lineLimit(2)

                Spacer(minLength: 4)

                HStack(spacing: 6) {
                    if live {
                        Button(hub.t("rippleCloseBtn"), role: .destructive) {
                            feedbackCount += 1
                            closeCleanupWorktrees = true
                            showCloseConfirm = true
                        }
                        .buttonStyle(.bordered)
                        .foregroundStyle(p.danger)
                        .controlSize(platformControlSize)
                        .disabled(busyAction)
                    }

                    Menu {
                        Button {
                            showDetailsSheet = true
                        } label: {
                            Label(hub.t("rippleDetailsTitle"), systemImage: "info.circle")
                        }
                        if live, let cur = r {
                            Button {
                                feedbackCount += 1
                                Task { await togglePause() }
                            } label: {
                                Label(
                                    cur.status == "paused" ? hub.t("rippleResumeBtn") : hub.t("ripplePauseBtn"),
                                    systemImage: cur.status == "paused" ? "play.circle" : "pause.circle"
                                )
                            }
                            .disabled(busyAction)

                            Button {
                                addErr = ""
                                showAddMember = true
                            } label: {
                                Label(hub.t("rippleAddMemberBtn"), systemImage: "plus.circle")
                            }
                            .disabled(busyAction)
                        }
                    } label: {
                        Image(systemName: "ellipsis.circle")
                            .font(AppFont.font(.cardTitle))
                            .foregroundStyle(p.text2)
                            .hubTouchTarget()
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel(hub.t("rippleMoreActions"))
                    .help(hub.t("rippleMoreActions"))
                }
            }

            if let goal = r?.goal?.trimmingCharacters(in: .whitespacesAndNewlines), !goal.isEmpty {
                Text(goal)
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.text2)
                    .lineLimit(3)
            }

            ViewThatFits(in: .horizontal) {
                HStack(spacing: 10) {
                    summaryMetaRow(statusInfo: statusInfo)
                    Spacer(minLength: 4)
                    if landableMembers.count > 1 {
                        Button(hub.t("rippleLandAllAction", ["n": landableMembers.count])) {
                            feedbackCount += 1
                            Task { await performLandAll() }
                        }
                        .buttonStyle(.borderedProminent)
                        .tint(p.accent)
                        .hubProminentForeground()
                        .controlSize(platformControlSize)
                        .disabled(busyAction)
                    }
                }

                VStack(alignment: .leading, spacing: 8) {
                    summaryMetaRow(statusInfo: statusInfo)
                    if landableMembers.count > 1 {
                        Button(hub.t("rippleLandAllAction", ["n": landableMembers.count])) {
                            feedbackCount += 1
                            Task { await performLandAll() }
                        }
                        .buttonStyle(.borderedProminent)
                        .tint(p.accent)
                        .hubProminentForeground()
                        .controlSize(platformControlSize)
                        .disabled(busyAction)
                    }
                }
            }
        }
    }

    private func summaryMetaRow(statusInfo: (text: String, color: Color, showDot: Bool)) -> some View {
        HStack(spacing: 10) {
            if !statusInfo.text.isEmpty {
                HStack(spacing: 5) {
                    if statusInfo.showDot {
                        Circle()
                            .fill(statusInfo.color)
                            .frame(width: 6, height: 6)
                    }
                    Text(statusInfo.text)
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(statusInfo.color)
                        .lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1)
                }
            }
            if !members.isEmpty {
                Text(hub.t("rippleSubTasksCount", ["n": members.count]))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                    .lineLimit(1)
            }
        }
    }

    @ViewBuilder
    private var statusBanners: some View {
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
        } else if !err.isEmpty {
            StatusText(text: err)
                .frame(maxWidth: .infinity, alignment: .leading)
        } else if !notice.isEmpty {
            StatusText(text: notice, error: false)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    private func attentionSection(fill: Color) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(hub.t("rippleAttentionTitle"))
                .font(AppFont.sectionHeader)
                .foregroundStyle(p.mute)
                .padding(.horizontal, 4)

            VStack(spacing: 8) {
                ForEach(blockedMembers) { member in
                    Button {
                        feedbackCount += 1
                        router.openTask(botId: botId, task: member)
                    } label: {
                        HStack(spacing: 10) {
                            Circle()
                                .fill(p.busy)
                                .frame(width: 7, height: 7)

                            VStack(alignment: .leading, spacing: 2) {
                                Text("\(memberDisplayName(member)) · \(taskStatusText(member.status, hub: hub))")
                                    .font(AppFont.font(.secondary, weight: .semibold))
                                    .foregroundStyle(p.text)
                                    .lineLimit(1)
                                Text(memberSummaryLine(member))
                                    .font(AppFont.font(.caption))
                                    .foregroundStyle(p.text2)
                                    .lineLimit(1)
                            }

                            Spacer(minLength: 4)

                            Text(hub.t("rippleAttentionAction"))
                                .font(AppFont.font(.caption, weight: .semibold))
                                .foregroundStyle(p.busyInk)
                        }
                        .padding(.horizontal, 14)
                        .padding(.vertical, 12)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(fill, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
                    }
                    .buttonStyle(.plain)
                }
            }
        }
    }

    private func taskGroupSection(title: String, items: [BotTask], fill: Color) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack {
                Text(title)
                    .font(AppFont.sectionHeader)
                    .foregroundStyle(p.mute)
                Spacer()
                Text("\(items.count)")
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
            }
            .padding(.horizontal, 4)

            VStack(spacing: 0) {
                ForEach(Array(items.enumerated()), id: \.element.id) { idx, member in
                    if idx > 0 {
                        Divider()
                            .padding(.leading, 52)
                            .padding(.trailing, 14)
                    }
                    memberRow(member)
                }
            }
            .background(fill, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
        }
    }

    private func memberRow(_ member: BotTask) -> some View {
        let running = isSubBotRunning(member.status)
        let blocked = isSubBotBlocked(member.status)
        let statusColor: Color = {
            if running { return p.sageInk }
            if blocked { return p.busyInk }
            if member.status == "failed" || member.status == "cancelled" { return p.danger }
            return p.mute
        }()
        let showLand = canLandMember(member)
        let isRev = isReviewerRole(member.role)

        return HStack(spacing: 8) {
            Button {
                feedbackCount += 1
                router.openTask(botId: botId, task: member)
            } label: {
                HStack(spacing: 12) {
                    BotAvatar(
                        id: subBotAvatarSeed(member),
                        size: 28,
                        color: parentBotColorHex(member.botId.isEmpty ? botId : member.botId, bots: hub.bots),
                        busy: running,
                        subBot: true
                    )

                    VStack(alignment: .leading, spacing: 2) {
                        HStack(spacing: 6) {
                            Text(memberDisplayName(member))
                                .font(AppFont.font(.body, weight: .semibold))
                                .foregroundStyle(p.text)
                                .lineLimit(1)

                            if isRev {
                                Text(member.role == "verifier" ? hub.t("rippleRoleVerifier") : hub.t("rippleRoleReviewer"))
                                    .font(AppFont.font(.caption, weight: .semibold))
                                    .foregroundStyle(pal.accent)
                                    .lineLimit(1)
                            }
                        }

                        Text(memberSummaryLine(member))
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(p.text2)
                            .lineLimit(1)
                    }

                    Spacer(minLength: 4)

                    HStack(spacing: 5) {
                        if running || blocked {
                            Circle()
                                .fill(blocked ? p.busy : p.sageInk)
                                .frame(width: 6, height: 6)
                        }
                        Text(taskStatusText(member.status, hub: hub))
                            .font(AppFont.font(.caption, weight: .semibold))
                            .foregroundStyle(statusColor)
                            .lineLimit(1)
                    }
                }
                .padding(.horizontal, 14)
                .padding(.vertical, 12)
                .frame(maxWidth: .infinity, alignment: .leading)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)

            if showLand {
                Button(hub.t("taskLandBtn")) {
                    feedbackCount += 1
                    landRemoveWorktree = true
                    landingMember = member
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
                .disabled(busyAction)
                .padding(.trailing, 12)
            }
        }
    }

    private var timelineSection: some View {
        VStack(alignment: .leading, spacing: 6) {
            Button {
                feedbackCount += 1
                withAnimation(.easeInOut(duration: 0.18)) {
                    timelineOpen.toggle()
                }
            } label: {
                HStack {
                    Text(hub.t("rippleTimelineTitle", ["n": posts.count]))
                        .font(AppFont.sectionHeader)
                        .foregroundStyle(p.mute)
                    Spacer()
                    Text(timelineOpen ? hub.t("rippleTimelineCollapse") : hub.t("rippleTimelineExpand"))
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(p.mute)
                }
                .padding(.horizontal, 4)
                .padding(.vertical, 6)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)

            if timelineOpen {
                if posts.isEmpty {
                    Text(hub.t("rippleBoardEmpty"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .padding(.horizontal, 4)
                } else {
                    VStack(alignment: .leading, spacing: 8) {
                        ForEach(posts) { post in
                            HStack(alignment: .firstTextBaseline, spacing: 8) {
                                Text(formatShortTime(post.createdAt))
                                    .font(AppFont.font(.caption, design: .monospaced))
                                    .foregroundStyle(p.mute)
                                Text(authorLabel(post))
                                    .font(AppFont.font(.secondary, weight: .semibold))
                                    .foregroundStyle(p.text)
                                Text(firstReadableLine(post.body, maxLen: 200))
                                    .font(AppFont.font(.secondary))
                                    .foregroundStyle(p.text2)
                                    .fixedSize(horizontal: false, vertical: true)
                            }
                        }
                    }
                    .padding(.horizontal, 4)
                    .padding(.top, 2)
                }
            }
        }
    }

    private var detailsSheet: some View {
        let r = ripple
        let projectDir = (r?.workdir ?? r?.repoRoot ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let targetBranch = (r?.targetBranch ?? "").trimmingCharacters(in: .whitespacesAndNewlines)

        return HubSheetScaffold(
            title: hub.t("rippleDetailsTitle"),
            closeTitle: hub.t("done"),
            onClose: { showDetailsSheet = false }
        ) {
            Form {
                Section {
                    if !projectDir.isEmpty {
                        LabeledContent(hub.t("rippleProjectDir")) {
                            Text(projectDir)
                                .font(AppFont.font(.caption, design: .monospaced))
                                .foregroundStyle(p.text2)
                                .textSelection(.enabled)
                        }
                    }
                    if !targetBranch.isEmpty {
                        LabeledContent(hub.t("rippleTargetBranch")) {
                            Text(targetBranch)
                                .font(AppFont.font(.caption, design: .monospaced))
                                .foregroundStyle(p.text2)
                                .textSelection(.enabled)
                        }
                    }
                    if let cur = r {
                        LabeledContent(hub.t("rippleTurnsLabel")) {
                            Text("\(cur.totalTurns ?? 0)/\(cur.maxTurns ?? 0)")
                                .font(AppFont.font(.caption, design: .monospaced))
                                .foregroundStyle(p.text2)
                        }
                        if let cost = cur.totalCostUsd, cost > 0 {
                            LabeledContent(hub.t("rippleCostLabel")) {
                                Text(String(format: "$%.4f", cost))
                                    .font(AppFont.font(.caption, design: .monospaced))
                                    .foregroundStyle(p.text2)
                            }
                        }
                    }
                }
            }
            .hubForm()
        }
        .hubSheetFrame(width: 440, height: 320)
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
                            ("reviewer", hub.t("rippleRoleReviewer")),
                            ("verifier", hub.t("rippleRoleVerifier")),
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

    private func isReviewerRole(_ role: String?) -> Bool {
        let r = (role ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return r == "reviewer" || r == "verifier"
    }

    private func canLandMember(_ m: BotTask) -> Bool {
        m.isolation == "worktree"
            && !(m.worktreePath ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            && (m.status == "completed" || m.status == "waiting" || m.status == "paused_quota")
    }

    private func memberDisplayName(_ m: BotTask) -> String {
        let alias = (m.alias ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let title = (m.title ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !title.isEmpty && title != "@\(alias)" && title != alias { return title }
        if !alias.isEmpty { return alias }
        return m.displayTitle
    }

    private func memberSummaryLine(_ m: BotTask) -> String {
        if m.status == "failed", let e = m.error, !e.isEmpty {
            return firstReadableLine(e, maxLen: 110)
        }
        let activeTool = hub.taskLiveChannel(m.id).activeTool.trimmingCharacters(in: .whitespacesAndNewlines)
        if isSubBotRunning(m.status) {
            if !activeTool.isEmpty {
                return hub.t("callingTool", ["tool": activeTool])
            }
            if let live = m.liveText, !live.isEmpty {
                return firstReadableLine(live, maxLen: 110)
            }
        }
        if let out = m.output, !out.isEmpty {
            return firstReadableLine(out, maxLen: 110)
        }
        let prompt = firstReadableLine(m.prompt, maxLen: 110)
        if !prompt.isEmpty && !prompt.hasPrefix("[Ripple Member Session]") {
            return prompt
        }
        return hub.t("rippleNoSummary")
    }

    private func firstReadableLine(_ raw: String?, maxLen: Int) -> String {
        guard let raw, !raw.isEmpty else { return "" }
        let cleaned = raw
            .replacingOccurrences(of: "\r", with: " ")
            .replacingOccurrences(of: "\n", with: " ")
            .replacingOccurrences(of: "#", with: " ")
            .replacingOccurrences(of: "`", with: " ")
            .replacingOccurrences(of: "*", with: " ")
            .split(whereSeparator: \.isWhitespace)
            .joined(separator: " ")
        if cleaned.count <= maxLen { return cleaned }
        return String(cleaned.prefix(maxLen - 1)) + "…"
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
            return a.isEmpty ? post.authorKind : a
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
                timelineOpen = true
                await refreshIncremental()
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

    private func performLandAll() async {
        guard !busyAction, !landableMembers.isEmpty else { return }
        busyAction = true
        defer { busyAction = false }
        err = ""
        conflictFiles = []
        conflictBranch = nil
        notice = ""
        var mergedCount = 0
        for member in landableMembers {
            let alias = (member.alias ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if alias.isEmpty { continue }
            do {
                _ = try await hub.landRippleMember(rippleId, alias: alias, removeWorktree: true)
                mergedCount += 1
            } catch {
                if let he = error as? HubError, let conflicts = he.conflicts, !conflicts.isEmpty {
                    conflictFiles = conflicts
                    conflictBranch = he.branch
                }
                err = errText(error, hub.t("taskLandFailed"))
                break
            }
        }
        if mergedCount > 0 {
            notice = hub.t("rippleMergeDoneAll", ["n": mergedCount])
        }
        await refreshIncremental()
    }
}
