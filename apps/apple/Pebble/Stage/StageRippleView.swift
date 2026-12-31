import SwiftUI
struct StageRippleView: View {
    @Environment(HubStore.self) private var hub; @Environment(Router.self) private var router; @Environment(\.palette) private var p; @Environment(\.dynamicTypeSize) private var dynamicTypeSize; var botId: String; var rippleId: String; var inWideStage: Bool = false
    private struct FailedRipplePost: Identifiable, Equatable {
        let id: UUID
        let body: String
        var status: MessageSendStatus
        var error: String
    }
    @State private var fallbackRipple: Ripple?
    @State private var failedPosts: [FailedRipplePost] = []
    @FocusState private var postFocused: Bool; private var rippleDraftKey: String { HubStore.rippleDraftKey(rippleId) }; private var postDraftText: String { hub.draftChannel(rippleDraftKey).rippleText }; @State private var posting = false; @State private var busyAction = false; @State private var err = ""; @State private var conflictFiles: [String] = []; @State private var conflictBranch: String? = nil; @State private var notice = ""; @State private var timelineOpen = false
    private enum ActiveSheet: Identifiable {
        case details
        case closeConfirm
        case landMember(BotTask)
        case addMember
        var id: String {
            switch self {
            case .details: return "details"
            case .closeConfirm: return "closeConfirm"
            case let .landMember(member): return "land:\(member.id)"
            case .addMember: return "addMember"
            }
        }
    }
    @State private var activeSheet: ActiveSheet?
    @State private var closeCleanupWorktrees = true
    @State private var landRemoveWorktree = true; @State private var addAlias = ""; @State private var addRole = "worker"; @State private var addIsolation = "worktree"; @State private var addHarness = ""; @State private var addModel = ""; @State private var addForkFrom = ""; @State private var addBrief = ""; @State private var addingMember = false; @State private var addErr = ""; @State private var feedbackCount = 0; private var botIndex: Int { hub.botIndex(for: botId) ?? -1 }; private var bot: BotStatus? { hub.bot(for: botId) }; private var pal: BotPalette { p.bot(botId, max(0, botIndex), custom: bot?.color) }; private var ripple: Ripple? { hub.ripple(for: rippleId, botId: botId) ?? fallbackRipple }
    private var posts: [RipplePost] { hub.ripplePosts[rippleId] ?? [] }; private var live: Bool { ripple?.isActive ?? false }
    private func makeMembersSnapshot() -> RippleMembersSnapshot {
        RippleMembersSnapshot.build(tasks: hub.tasks[botId] ?? [], fallbackMembers: ripple?.members ?? [], rippleId: rippleId)
    }
    var body: some View {
        let sectionFill = p.card; let pageBg = p.page; let snap = makeMembersSnapshot()
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 14) {
                headerSection(snap: snap)
                statusBanners
                if !snap.blockedMembers.isEmpty { attentionSection(blockedMembers: snap.blockedMembers, fill: sectionFill) }
                if snap.members.isEmpty { Text(hub.t("rippleMembersEmpty")).font(AppFont.font(.secondary)).foregroundStyle(p.mute).frame(maxWidth: .infinity, alignment: .center).padding(.vertical, 24).padding(.horizontal, 16).background(sectionFill, in: RoundedRectangle(cornerRadius: 16, style: .continuous)) } else { if !snap.workers.isEmpty { taskGroupSection(title: hub.t("rippleSectionWorkers"), items: snap.workers, fill: sectionFill) }; if !snap.reviews.isEmpty { taskGroupSection(title: hub.t("rippleSectionReviews"), items: snap.reviews, fill: sectionFill) } }
                timelineSection
            }.padding(.horizontal, 16).padding(.top, 12).padding(.bottom, 16).frame(maxWidth: 760, alignment: .leading).frame(maxWidth: .infinity)
        }.scrollDismissesKeyboard(.interactively).hubDismissKeyboardOnTap()
        .hubFloatingComposerBar(isPresented: live || !failedPosts.isEmpty, fadeColor: pageBg) {
            VStack(spacing: 8) {
                if !failedPosts.isEmpty {
                    VStack(spacing: 6) {
                        ForEach(failedPosts) { failed in
                            let retrying = failed.status == .sending
                            let errSummary = fastTrimWhitespace(failed.error)
                            HStack(alignment: .center, spacing: 8) {
                                Image(systemName: "exclamationmark.circle.fill")
                                    .font(AppFont.font(.secondary))
                                    .foregroundStyle(p.danger)
                                    .accessibilityHidden(true)
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(retrying ? hub.t("msgSending") : (errSummary.isEmpty ? hub.t("msgSendFailed") : "\(hub.t("msgSendFailed")) · \(errSummary)"))
                                        .font(AppFont.font(.caption, weight: .medium))
                                        .foregroundStyle(retrying ? p.mute : p.danger)
                                        .lineLimit(1)
                                    Text(firstReadableLine(failed.body, maxLen: 100))
                                        .font(AppFont.font(.caption))
                                        .foregroundStyle(p.text2)
                                        .lineLimit(1)
                                        .truncationMode(.tail)
                                }
                                .frame(maxWidth: .infinity, alignment: .leading)
                                Button(hub.t("msgRetrySend")) {
                                    feedbackCount += 1
                                    retryFailedPost(failed.id)
                                }
                                .buttonStyle(.bordered)
                                .controlSize(platformControlSize)
                                .disabled(retrying)
                                Button(hub.t("msgDeleteFailed"), role: .destructive) {
                                    feedbackCount += 1
                                    discardFailedPost(failed.id)
                                }
                                .buttonStyle(.bordered)
                                .controlSize(platformControlSize)
                                .disabled(retrying)
                            }
                            .padding(.horizontal, 12)
                            .padding(.vertical, 8)
                            .background(sectionFill, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
                        }
                    }
                }
                if live {
                    HStack(alignment: .bottom, spacing: 8) {
                        TextField(hub.t("rippleSteerPlaceholder"), text: hub.chatDraftBinding(for: rippleDraftKey), axis: .vertical).lineLimit(1...4).textFieldStyle(.plain).font(AppFont.font(.body)).focused($postFocused).frame(maxWidth: .infinity, minHeight: platformIsTouch ? platformMinHitTarget : 28, alignment: .center).padding(.horizontal, 14).padding(.vertical, 8).background(sectionFill, in: RoundedRectangle(cornerRadius: 20, style: .continuous)).contentShape(RoundedRectangle(cornerRadius: 20, style: .continuous)).onTapGesture { postFocused = true }.onSubmit { sendBoardPost() }
                        Button {
                            feedbackCount += 1
                            sendBoardPost()
                        } label: {
                            HubLoadingLabel(loading: posting) { Image(systemName: "arrow.up").font(AppFont.font(.secondary, weight: .semibold)) }
                        }.buttonStyle(.borderedProminent).tint(pal.accent).hubProminentForeground(disabled: posting || postDraftText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty, activeForeground: pal.text)
                        .controlSize(platformControlSize)
                        .accessibilityLabel(hub.t("ripplePostSend")).help(hub.t("ripplePostSend")).disabled(posting || postDraftText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                    }
                }
            }.padding(.horizontal, 16).padding(.vertical, 8).frame(maxWidth: 792).frame(maxWidth: .infinity)
        }.frame(maxWidth: .infinity, maxHeight: .infinity).background(pageBg).sensoryFeedback(.selection, trigger: feedbackCount)
        .sheet(item: $activeSheet) { sheet in
            switch sheet {
            case .details:
                detailsSheet
                    .hubSheetFrame(width: 440, height: 320)
            case .closeConfirm:
                closeRippleSheet
                    .hubSheetFrame(width: 440, height: 280)
            case let .landMember(member):
                landMemberSheet(member)
                    .hubSheetFrame(width: 440, height: 280)
            case .addMember:
                addMemberSheet
                    .hubSheetFrame(width: 480, height: 520)
            }
        }.task(id: "\(botId)|\(rippleId)") { await loadAll() }.onChange(of: hub.rippleEventSeq[rippleId] ?? 0) { _, _ in
            Task { await refreshIncremental() }
        }
    }
    private func headerStatusInfo(snap: RippleMembersSnapshot) -> (text: String, color: Color, showDot: Bool) { guard let r = ripple else { return ("", p.mute, false) }; if !live { let color = r.status == "completed" ? p.sageInk : p.mute; return (rippleStatusText(r.status, hub: hub), color, true) }; if !snap.blockedMembers.isEmpty { return (hub.t("rippleBlockedCount", ["n": snap.blockedMembers.count]), p.busyInk, true) }; var parts: [String] = []; if !snap.workers.isEmpty { parts.append(hub.t("rippleProgressSummary", ["done": snap.completedWorkersCount, "total": snap.workers.count])) }; if snap.runningReviewsCount > 0 { parts.append(hub.t("rippleReviewingCount", ["n": snap.runningReviewsCount])) }; if !parts.isEmpty { let color = snap.runningAnyCount > 0 ? p.sageInk : p.mute; return (parts.joined(separator: " · "), color, true) }; let color = r.status == "paused" ? p.busyInk : p.sageInk; return (rippleStatusText(r.status, hub: hub), color, true) }
    private func headerSection(snap: RippleMembersSnapshot) -> some View {
        let r = ripple; let statusInfo = headerStatusInfo(snap: snap)
        return VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .top, spacing: 10) {
                Text(r?.displayTitle ?? rippleId).font(AppFont.font(.title, weight: .bold)).foregroundStyle(p.text).lineLimit(2); Spacer(minLength: 4)
                HStack(spacing: 6) {
                    if live {
                        Button(hub.t("rippleCloseBtn"), role: .destructive) { feedbackCount += 1; closeCleanupWorktrees = true; activeSheet = .closeConfirm }.buttonStyle(.bordered).foregroundStyle(p.danger)
                        .controlSize(platformControlSize)
                        .disabled(busyAction)
                    }
                    Menu { Button { activeSheet = .details } label: { Label(hub.t("rippleDetailsTitle"), systemImage: "info.circle") }; if live, let cur = r { Button { feedbackCount += 1; Task { await togglePause() } } label: { Label(cur.status == "paused" ? hub.t("rippleResumeBtn") : hub.t("ripplePauseBtn"), systemImage: cur.status == "paused" ? "play.circle" : "pause.circle") }.disabled(busyAction); Button { addErr = ""; activeSheet = .addMember } label: { Label(hub.t("rippleAddMemberBtn"), systemImage: "plus.circle") }.disabled(busyAction) } } label: { Image(systemName: "ellipsis.circle").font(AppFont.font(.cardTitle)).foregroundStyle(p.text2).hubTouchTarget() }
                    .buttonStyle(.plain)
                    .accessibilityLabel(hub.t("rippleMoreActions")).help(hub.t("rippleMoreActions"))
                }
            }
            if let goal = r?.goal?.trimmingCharacters(in: .whitespacesAndNewlines), !goal.isEmpty { Text(goal).font(AppFont.font(.secondary)).foregroundStyle(p.text2).lineLimit(3) }
            ViewThatFits(in: .horizontal) {
                HStack(spacing: 10) {
                    summaryMetaRow(statusInfo: statusInfo, memberCount: snap.members.count); Spacer(minLength: 4)
                    if snap.landableMembers.count > 1 {
                        Button(hub.t("rippleLandAllAction", ["n": snap.landableMembers.count])) { feedbackCount += 1; Task { await performLandAll(snap.landableMembers) } }.buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground()
                        .controlSize(platformControlSize)
                        .disabled(busyAction)
                    }
                }
                VStack(alignment: .leading, spacing: 8) {
                    summaryMetaRow(statusInfo: statusInfo, memberCount: snap.members.count)
                    if snap.landableMembers.count > 1 {
                        Button(hub.t("rippleLandAllAction", ["n": snap.landableMembers.count])) { feedbackCount += 1; Task { await performLandAll(snap.landableMembers) } }.buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground()
                        .controlSize(platformControlSize)
                        .disabled(busyAction)
                    }
                }
            }
        }
    }
    private func summaryMetaRow(statusInfo: (text: String, color: Color, showDot: Bool), memberCount: Int) -> some View { HStack(spacing: 10) { if !statusInfo.text.isEmpty { HStack(spacing: 5) { if statusInfo.showDot { Circle().fill(statusInfo.color).frame(width: 6, height: 6) }; Text(statusInfo.text).font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(statusInfo.color).lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1) } }; if memberCount > 0 { Text(hub.t("rippleSubTasksCount", ["n": memberCount])).font(AppFont.font(.caption)).foregroundStyle(p.mute).lineLimit(1) } } }
    @ViewBuilder private var statusBanners: some View {
        if !conflictFiles.isEmpty {
            VStack(alignment: .leading, spacing: 6) {
                Label(hub.t("taskLandConflictTitle", ["n": conflictFiles.count]), systemImage: "exclamationmark.triangle.fill").font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(p.pinkInk)
                if let br = conflictBranch, !br.isEmpty { Text("\(hub.t("taskWorktreeBranch")): \(br)").font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.text2).lineLimit(1).truncationMode(.middle) }
                if !err.isEmpty { Text(err).font(AppFont.font(.caption)).foregroundStyle(p.text2).fixedSize(horizontal: false, vertical: true) }
                VStack(alignment: .leading, spacing: 3) {
                    ForEach(conflictFiles, id: \.self) { file in Text(file).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.text).textSelection(.enabled).frame(maxWidth: .infinity, alignment: .leading) }
                }
            }.padding(12).frame(maxWidth: .infinity, alignment: .leading).background(p.pink, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
        } else if !err.isEmpty { StatusText(text: err).frame(maxWidth: .infinity, alignment: .leading) } else if !notice.isEmpty { StatusText(text: notice, error: false).frame(maxWidth: .infinity, alignment: .leading) }
    }
    private func attentionSection(blockedMembers: [BotTask], fill: Color) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(hub.t("rippleAttentionTitle")).font(AppFont.sectionHeader).foregroundStyle(p.mute).padding(.horizontal, 4)
            VStack(spacing: 8) {
                ForEach(blockedMembers) { member in
                    Button { feedbackCount += 1; router.openTask(botId: botId, task: member) } label: { HStack(spacing: 10) { Circle().fill(p.busy).frame(width: 7, height: 7); VStack(alignment: .leading, spacing: 2) { Text("\(memberDisplayName(member)) · \(taskStatusText(member.status, hub: hub))").font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(p.text).lineLimit(1); Text(memberSummaryLine(member)).font(AppFont.font(.caption)).foregroundStyle(p.text2).lineLimit(1) }; Spacer(minLength: 4); Text(hub.t("rippleAttentionAction")).font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.busyInk) }.padding(.horizontal, 14).padding(.vertical, 12).frame(maxWidth: .infinity, alignment: .leading).background(fill, in: RoundedRectangle(cornerRadius: 16, style: .continuous)) }
                    .buttonStyle(.plain)
                }
            }
        }
    }
    private func taskGroupSection(title: String, items: [BotTask], fill: Color) -> some View { VStack(alignment: .leading, spacing: 6) { HStack { Text(title).font(AppFont.sectionHeader).foregroundStyle(p.mute); Spacer(); Text("\(items.count)").font(AppFont.font(.caption)).foregroundStyle(p.mute) }.padding(.horizontal, 4); VStack(spacing: 0) { ForEach(Array(items.enumerated()), id: \.element.id) { idx, member in if idx > 0 { Divider().padding(.leading, 52).padding(.trailing, 14) }; memberRow(member) } }.background(fill, in: RoundedRectangle(cornerRadius: 16, style: .continuous)) } }
    private func memberRow(_ member: BotTask) -> some View {
        let waitingDeps = RippleMembersSnapshot.isWaitingOnDeps(member); let blocked = isSubBotBlocked(member.status, stalledAt: member.stalledAt); let running = !waitingDeps && !blocked && isSubBotRunning(member.status); let statusColor: Color = { if waitingDeps { return p.mute }; if running { return p.sageInk }; if blocked { return p.busyInk }; if member.status == "failed" || member.status == "cancelled" { return p.danger }; return p.mute }(); let statusLabel = waitingDeps ? hub.t("taskActionWaitingDeps") : taskStatusText(member.status, hub: hub); let showLand = canLandMember(member); let isRev = isReviewerRole(member.role); let repoBadge = RippleMembersSnapshot.repoBadge(member: member, ripple: ripple)
        return HStack(spacing: 8) {
            Button { feedbackCount += 1; router.openTask(botId: botId, task: member) } label: { HStack(spacing: 12) { BotAvatar(id: subBotAvatarSeed(member), size: 28, color: parentBotColorHex(member.botId.isEmpty ? botId : member.botId, hub: hub), busy: running, subBot: true); VStack(alignment: .leading, spacing: 2) { HStack(spacing: 6) { Text(memberDisplayName(member)).font(AppFont.font(.body, weight: .semibold)).foregroundStyle(p.text).lineLimit(1); if isRev { Text(member.role == "verifier" ? hub.t("rippleRoleVerifier") : hub.t("rippleRoleReviewer")).font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(pal.ink).lineLimit(1) }; if !repoBadge.isEmpty { Text(repoBadge).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.mute).lineLimit(1).truncationMode(.middle) } }; Text(memberSummaryLine(member)).font(AppFont.font(.secondary)).foregroundStyle(p.text2).lineLimit(1) }; Spacer(minLength: 4); HStack(spacing: 5) { if running || blocked { Circle().fill(blocked ? p.busy : p.sageInk).frame(width: 6, height: 6) }; Text(statusLabel).font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(statusColor).lineLimit(1) } }.padding(.horizontal, 14).padding(.vertical, 12).frame(maxWidth: .infinity, alignment: .leading).contentShape(Rectangle()) }
            .buttonStyle(.plain)
            if showLand {
                Button(hub.t("taskLandBtn")) { feedbackCount += 1; landRemoveWorktree = true; activeSheet = .landMember(member) }.buttonStyle(.bordered)
                .controlSize(platformControlSize)
                .disabled(busyAction).padding(.trailing, 12)
            }
        }
    }
    private var timelineSection: some View {
        VStack(alignment: .leading, spacing: 6) {
            Button { feedbackCount += 1; withAnimation(.easeInOut(duration: 0.18)) { timelineOpen.toggle() } } label: { HStack { Text(hub.t("rippleTimelineTitle", ["n": posts.count])).font(AppFont.sectionHeader).foregroundStyle(p.mute); Spacer(); Text(timelineOpen ? hub.t("rippleTimelineCollapse") : hub.t("rippleTimelineExpand")).font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.mute) }.padding(.horizontal, 4).padding(.vertical, 6).contentShape(Rectangle()) }
            .buttonStyle(.plain)
            if timelineOpen { if posts.isEmpty { Text(hub.t("rippleBoardEmpty")).font(AppFont.font(.caption)).foregroundStyle(p.mute).padding(.horizontal, 4) } else { VStack(alignment: .leading, spacing: 8) { ForEach(posts) { post in HStack(alignment: .firstTextBaseline, spacing: 8) { Text(fastFormatShortTime(post.createdAt)).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.mute); Text(authorLabel(post)).font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(p.text); Text(firstReadableLine(post.body, maxLen: 200)).font(AppFont.font(.secondary)).foregroundStyle(p.text2).fixedSize(horizontal: false, vertical: true) } } }.padding(.horizontal, 4).padding(.top, 2) } }
        }
    }
    private var detailsSheet: some View {
        let r = ripple; let projectDir = (r?.workdir ?? r?.repoRoot ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let targetBranch = (r?.targetBranch ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return HubSheetScaffold(title: hub.t("rippleDetailsTitle"), closeTitle: hub.t("done"), onClose: { activeSheet = nil }) { Form { Section { if !projectDir.isEmpty { LabeledContent(hub.t("rippleProjectDir")) { Text(projectDir).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.text2).textSelection(.enabled) } }; if !targetBranch.isEmpty { LabeledContent(hub.t("rippleTargetBranch")) { Text(targetBranch).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.text2).textSelection(.enabled) } }; if let cur = r { LabeledContent(hub.t("rippleTurnsLabel")) { Text("\(cur.totalTurns ?? 0)/\(cur.maxTurns ?? 0)").font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.text2) }; if let cost = cur.totalCostUsd, cost > 0 { LabeledContent(hub.t("rippleCostLabel")) { Text(String(format: "$%.4f", cost)).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.text2) } } } } }.hubForm() }
    }
    private var addMemberSheet: some View {
        let members = makeMembersSnapshot().members
        let forkChoices: [(String, String)] = [("", hub.t("rippleMemberForkNone"))] + members.compactMap { m in let a = (m.alias ?? "").trimmingCharacters(in: .whitespacesAndNewlines); return a.isEmpty ? nil : (a, "@\(a)") }
        return HubSheetScaffold(title: hub.t("rippleAddMemberTitle"), onClose: { activeSheet = nil }, actionTitle: hub.t("rippleMemberAddSubmit"), actionDisabled: addAlias.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || addBrief.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty, loading: addingMember, onAction: { Task { await submitAddMember() } }) {
            Form {
                if !addErr.isEmpty { Section { StatusText(text: addErr) } }; Section { HubFormField(label: hub.t("rippleMemberAliasLabel")) { TextField(hub.t("rippleMemberAliasPh"), text: $addAlias).monoInput() }; HubMenuPicker(title: hub.t("rippleMemberRoleLabel"), selection: $addRole, options: [("worker", hub.t("rippleRoleWorker")), ("reviewer", hub.t("rippleRoleReviewer")), ("verifier", hub.t("rippleRoleVerifier"))]); HubMenuPicker(title: hub.t("rippleMemberIsolationLabel"), selection: $addIsolation, options: [("worktree", hub.t("rippleIsolationWorktree")), ("current", hub.t("rippleIsolationShared"))]); if forkChoices.count > 1 { HubMenuPicker(title: hub.t("rippleMemberForkLabel"), selection: $addForkFrom, options: forkChoices) } }
                Section {
                    let rippleHarnesses = installedHarnessList(from: hub); let effectiveAddHarness = addHarness.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                        ? (bot?.harness ?? hub.settings?.defaultHarness ?? "")
                        : addHarness.trimmingCharacters(in: .whitespacesAndNewlines)
                    HubMenuPicker(title: hub.t("taskHarnessLabel"), selection: Binding(get: { addHarness }, set: { next in guard next != addHarness else { return }; addHarness = next; addModel = ""; if !next.isEmpty { Task { _ = try? await hub.loadModels(next) } } }), options: [("", hub.t("taskFollowBot"))] + rippleHarnesses.map { ($0.id, $0.title) }, fallbackLabel: addHarness.isEmpty ? hub.t("taskFollowBot") : harnessLabelForSelection(addHarness, from: hub)); HubFormField(label: hub.t("taskModelLabel")) { if effectiveAddHarness.isEmpty { GlobalModelFieldRow(title: hub.t("taskModelLabel"), defaultHarness: hub.settings?.defaultHarness ?? rippleHarnesses.first?.id ?? "", harnesses: rippleHarnesses, text: $addModel, placeholder: hub.t("taskModelPh"), accentColor: pal.accent, onError: { addErr = $0 }) } else { ModelFieldRow(title: hub.t("taskModelLabel"), harness: effectiveAddHarness, text: $addModel, placeholder: hub.t("taskModelPh"), accentColor: pal.accent, onError: { addErr = $0 }) } }
                }
                Section { HubFormField(label: hub.t("rippleMemberBriefLabel")) { HubMultilineTextEditor(text: $addBrief, placeholder: hub.t("rippleMemberBriefPh"), accessibilityLabel: hub.t("rippleMemberBriefLabel"), minHeight: 96, maxHeight: 180) } }
            }.hubForm()
        }
    }
    private var closeRippleSheet: some View {
        let titleText = ripple?.displayTitle ?? rippleId
        return HubSheetScaffold(title: hub.t("rippleCloseConfirmTitle", ["title": titleText]), closeTitle: hub.t("cancel"), onClose: { if !busyAction { activeSheet = nil } }, actionTitle: hub.t("rippleCloseBtn"), actionRole: .destructive, actionDisabled: busyAction, loading: busyAction, onAction: { feedbackCount += 1; Task { await closeRipple(cleanupWorktrees: closeCleanupWorktrees); activeSheet = nil } }) { Form { Section { Text(hub.t("rippleCloseConfirmDesc")).font(AppFont.font(.secondary)).foregroundStyle(p.text2).fixedSize(horizontal: false, vertical: true); Toggle(hub.t("rippleCloseCleanupWorktrees"), isOn: $closeCleanupWorktrees).tint(p.sageInk) } }.hubForm() }
    }
    private func landMemberSheet(_ member: BotTask) -> some View {
        let rawAlias = member.alias ?? ""; let displayAlias = rawAlias.isEmpty ? member.displayTitle : "@\(rawAlias)"
        return HubSheetScaffold(title: hub.t("taskLandConfirmTitle", ["title": displayAlias]), closeTitle: hub.t("cancel"), onClose: { if !busyAction { activeSheet = nil } }, actionTitle: hub.t("taskLandBtn"), actionDisabled: busyAction || rawAlias.isEmpty, loading: busyAction, onAction: { Task { await performLandMember(alias: rawAlias, removeWorktree: landRemoveWorktree); activeSheet = nil } }) { Form { Section { Text(hub.t("taskLandConfirmDesc")).font(AppFont.font(.secondary)).foregroundStyle(p.text2).fixedSize(horizontal: false, vertical: true); Toggle(hub.t("taskLandRemoveWorktree"), isOn: $landRemoveWorktree).tint(p.sageInk) } }.hubForm() }
    }
    private func isReviewerRole(_ role: String?) -> Bool { RippleMembersSnapshot.isReviewerRole(role) }; private func canLandMember(_ m: BotTask) -> Bool { RippleMembersSnapshot.canLandMember(m) }; private func memberDisplayName(_ m: BotTask) -> String { let alias = (m.alias ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let title = (m.title ?? "").trimmingCharacters(in: .whitespacesAndNewlines); if !title.isEmpty && title != "@\(alias)" && title != alias { return title }; if !alias.isEmpty { return alias }; return m.displayTitle }
    private func memberSummaryLine(_ m: BotTask) -> String { if m.status == "failed", let e = m.error, !e.isEmpty { return firstReadableLine(e, maxLen: 110) }; if RippleMembersSnapshot.isWaitingOnDeps(m) { return RippleMembersSnapshot.waitingDepsSummary(m, baseLabel: hub.t("taskActionWaitingDeps")) }; let activeTool = hub.taskLiveChannel(m.id).activeTool.trimmingCharacters(in: .whitespacesAndNewlines); if isSubBotRunning(m.status) { if !activeTool.isEmpty { return hub.t("callingTool", ["tool": activeTool]) }; if let live = m.liveText, !live.isEmpty { return firstReadableLine(live, maxLen: 110) } }; if let out = m.output, !out.isEmpty { return firstReadableLine(out, maxLen: 110) }; let prompt = firstReadableLine(m.prompt, maxLen: 110); if !prompt.isEmpty && !prompt.hasPrefix("[Ripple Member Session]") { return prompt }; return hub.t("rippleNoSummary") }
    private func firstReadableLine(_ raw: String?, maxLen: Int) -> String { rippleFirstReadableLine(raw, maxLen: maxLen) }
    private func authorLabel(_ post: RipplePost) -> String { switch post.authorKind { case "coordinator": return hub.t("rippleAuthorCoordinator"); case "user": return hub.t("rippleAuthorUser"); case "system": return hub.t("rippleAuthorSystem"); default: let a = (post.authorAlias ?? "").trimmingCharacters(in: .whitespacesAndNewlines); return a.isEmpty ? post.authorKind : a } }; private func loadAll() async { err = ""; conflictFiles = []; conflictBranch = nil; notice = ""; failedPosts = []; do { let fetched = try await hub.fetchRipple(rippleId); guard !Task.isCancelled else { return }; fallbackRipple = fetched; if let list = fetched.members { for m in list { hub.upsertBotTask(m) } }; _ = try await hub.fetchRipplePosts(rippleId, afterSeq: 0, limit: 300) } catch is CancellationError { return } catch { err = errText(error, hub.t("opFailed")) } }
    private func refreshIncremental() async { let lastSeq = hub.rippleFetchedMaxSeq[rippleId] ?? 0; _ = try? await hub.fetchRipplePosts(rippleId, afterSeq: lastSeq, limit: 200); if let updated = try? await hub.fetchRipple(rippleId) { fallbackRipple = updated; if let list = updated.members { for m in list { hub.upsertBotTask(m) } } } }; private func togglePause() async { guard !busyAction, let r = ripple else { return }; busyAction = true; defer { busyAction = false }; err = ""; conflictFiles = []; conflictBranch = nil; notice = ""; let nextStatus = r.status == "paused" ? "active" : "paused"; do { fallbackRipple = try await hub.updateRipple(rippleId, status: nextStatus) } catch { err = errText(error, hub.t("opFailed")) } }; private func closeRipple(cleanupWorktrees: Bool) async { guard !busyAction else { return }; busyAction = true; defer { busyAction = false }; err = ""; conflictFiles = []; conflictBranch = nil; notice = ""; do { fallbackRipple = try await hub.updateRipple(rippleId, status: "completed", cleanupWorktrees: cleanupWorktrees); await refreshIncremental() } catch { err = errText(error, hub.t("opFailed")) } }
    private func sendBoardPost() {
        let text = postDraftText.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty, !posting else { return }
        hub.setChatDraft("", for: rippleDraftKey)
        posting = true; err = ""; conflictFiles = []; conflictBranch = nil; notice = ""
        let targetRippleId = rippleId
        Task {
            defer { posting = false }
            do {
                _ = try await hub.postRippleBoard(targetRippleId, body: text)
                guard rippleId == targetRippleId else { return }
                timelineOpen = true
                await refreshIncremental()
            } catch {
                guard rippleId == targetRippleId else { return }
                // Never overwrite any new draft text the user typed while this post was in flight.
                failedPosts.append(FailedRipplePost(id: UUID(), body: text, status: .failed, error: errText(error, hub.t("msgSendFailed"))))
            }
        }
    }
    private func retryFailedPost(_ id: UUID) {
        guard let idx = failedPosts.firstIndex(where: { $0.id == id }), failedPosts[idx].status != .sending else { return }
        let body = failedPosts[idx].body
        failedPosts[idx].status = .sending
        failedPosts[idx].error = ""
        let targetRippleId = rippleId
        Task {
            do {
                _ = try await hub.postRippleBoard(targetRippleId, body: body)
                guard rippleId == targetRippleId else { return }
                failedPosts.removeAll { $0.id == id }
                timelineOpen = true
                await refreshIncremental()
            } catch {
                guard rippleId == targetRippleId else { return }
                if let curIdx = failedPosts.firstIndex(where: { $0.id == id }) {
                    failedPosts[curIdx].status = .failed
                    failedPosts[curIdx].error = errText(error, hub.t("msgSendFailed"))
                }
            }
        }
    }
    private func discardFailedPost(_ id: UUID) {
        failedPosts.removeAll { $0.id == id }
    }; private func submitAddMember() async { let alias = addAlias.trimmingCharacters(in: .whitespacesAndNewlines); let brief = addBrief.trimmingCharacters(in: .whitespacesAndNewlines); guard !alias.isEmpty, !brief.isEmpty, !addingMember else { return }; addingMember = true; defer { addingMember = false }; addErr = ""; var body: [String: Any] = ["alias": alias, "role": addRole, "isolation": addIsolation, "brief": brief]; let h = addHarness.trimmingCharacters(in: .whitespacesAndNewlines); let m = addModel.trimmingCharacters(in: .whitespacesAndNewlines); if !h.isEmpty { body["harness"] = h }; if !m.isEmpty { body["model"] = m }; if !addForkFrom.isEmpty { body["forkFrom"] = addForkFrom }; do { _ = try await hub.addRippleMembers(rippleId, body); addAlias = ""; addBrief = ""; addForkFrom = ""; activeSheet = nil; await refreshIncremental() } catch { addErr = errText(error, hub.t("opFailed")) } }
    private func performLandMember(alias: String, removeWorktree: Bool) async { guard !busyAction else { return }; busyAction = true; defer { busyAction = false }; err = ""; conflictFiles = []; conflictBranch = nil; notice = ""; do { let res = try await hub.landRippleMember(rippleId, alias: alias, removeWorktree: removeWorktree); if res.clean == true { notice = hub.t("taskLandClean") } else { let count = res.appliedFiles?.count ?? 0; let tb = (res.targetBranch ?? "").trimmingCharacters(in: .whitespacesAndNewlines); if !tb.isEmpty { notice = hub.t("taskLandDoneBranch", ["n": count, "branch": tb]) } else { notice = hub.t("taskLandDone", ["n": count]) } }; await refreshIncremental() } catch { if let he = error as? HubError, let conflicts = he.conflicts, !conflicts.isEmpty { conflictFiles = conflicts; conflictBranch = he.branch }; err = errText(error, hub.t("taskLandFailed")) } }
    private func performLandAll(_ landableMembers: [BotTask]) async { guard !busyAction, !landableMembers.isEmpty else { return }; busyAction = true; defer { busyAction = false }; err = ""; conflictFiles = []; conflictBranch = nil; notice = ""; var mergedCount = 0; for member in landableMembers { let alias = (member.alias ?? "").trimmingCharacters(in: .whitespacesAndNewlines); if alias.isEmpty { continue }; do { _ = try await hub.landRippleMember(rippleId, alias: alias, removeWorktree: true); mergedCount += 1 } catch { if let he = error as? HubError, let conflicts = he.conflicts, !conflicts.isEmpty { conflictFiles = conflicts; conflictBranch = he.branch }; err = errText(error, hub.t("taskLandFailed")); break } }; if mergedCount > 0 { notice = hub.t("rippleMergeDoneAll", ["n": mergedCount]) }; await refreshIncremental() }
}
