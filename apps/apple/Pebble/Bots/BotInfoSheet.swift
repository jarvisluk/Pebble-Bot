import SwiftUI

struct BotInfoSheet: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    var botId: String

    @State private var detail: BotStatus?
    @State private var loading = false
    @State private var editName = ""
    @State private var editTag = ""
    @State private var editDesc = ""
    @State private var editAvatar = ""
    @State private var editColor = ""
    @State private var appearOpen = false
    @State private var editHarness = ""
    @State private var editModel = ""
    @State private var editInst = ""
    @State private var editPrivate = false
    @State private var editDesktopTarget = ""
    @State private var editProjectTarget = ""
    @State private var editBrowserMode = ""
    @State private var editPermMode = "auto"
    @State private var editWorkspaceSandbox = false
    @State private var editRecentMessages = ""
    @State private var editRestrictProjects = false
    @State private var editAllowedProjects: Set<String> = []
    @State private var editEnvRefs: [String] = []
    @State private var editRequiresBins = ""
    @State private var editSetupCommand = ""
    @State private var saving = false
    @State private var err = ""
    @State private var confirm: ConfirmItem?
    @State private var showUnsavedAlert = false
    @State private var alertPendingAction: BotInfoPendingAction? = nil
    @State private var saveFeedback = 0

    private var index: Int { hub.bots.firstIndex { $0.id == botId } ?? -1 }
    private var bot: BotStatus? { index >= 0 ? hub.bots[index] : nil }
    private var active: BotStatus? { detail ?? bot }
    private var canBindDesktop: Bool { hub.supports("bot.desktop_binding") }
    private var canIsolateBrowser: Bool { hub.supports("bot.browser_isolation") }
    private var effectiveAllowedProjects: [String] { editRestrictProjects ? editAllowedProjects.sorted() : [] }
    private var originalAllowedProjects: [String] { Set(active?.allowedProjects ?? []).sorted() }
    private var effectiveEnvRefs: [String] { normalizeVaultEnvRefs(editEnvRefs) }
    private var originalEnvRefs: [String] { normalizeVaultEnvRefs(active?.envRefs ?? []) }
    private var effectiveRequiresBins: [String] { parseRequiredBinsCSV(editRequiresBins) }
    private var originalRequiresBins: [String] { normalizeRequiredBins(active?.requiresBins ?? []) }
    private var effectiveSetupCommand: String { editSetupCommand.trimmingCharacters(in: .whitespacesAndNewlines) }
    private var originalSetupCommand: String { (active?.setupCommand ?? "").trimmingCharacters(in: .whitespacesAndNewlines) }
    private var editHarnessSupportsSandbox: Bool {
        guard let info = hub.harnessInfo(editHarness) else { return active?.workspaceSandbox == true && editHarness == (active?.harness ?? "") }
        return info.supportsNativeSandbox
    }
    private var effectiveWorkspaceSandbox: Bool { editHarnessSupportsSandbox && editWorkspaceSandbox }
    private var isModelInherited: Bool { editModel.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
    private var inheritedModelHintText: String {
        let base = hub.t("botInheritedFromGlobal")
        if let a = active, a.modelInherited == true, let raw = a.model?.trimmingCharacters(in: .whitespacesAndNewlines), !raw.isEmpty {
            let hId = editHarness.trimmingCharacters(in: .whitespacesAndNewlines)
            let summary = formatCompactModelSummary(raw, catalogModels: hub.models[hId] ?? [], displayNames: hub.modelNames[hId])
            if !summary.isEmpty { return "\(base) · \(summary)" }
        }
        return base
    }
    private var dirty: Bool {
        guard let a = active else { return false }
        let activePerm = hub.clampPermissionMode(a.permissionMode, harnessId: a.harness)
        let currentEditPerm = hub.clampPermissionMode(editPermMode, harnessId: editHarness)
        let baseModel = (a.modelInherited == true ? "" : (a.model ?? "")).trimmingCharacters(in: .whitespaces)
        let baseRecentMessages = a.sessionContext?.recentMessages.map(String.init) ?? ""
        return editName != (a.name ?? botId)
            || editTag != (a.tag ?? "")
            || editDesc != (a.description ?? "")
            || editAvatar != (a.avatar ?? "")
            || editColor != (a.color ?? "")
            || editHarness != (a.harness ?? "")
            || editModel.trimmingCharacters(in: .whitespaces) != baseModel
            || editPrivate != (a.privateSessions ?? false)
            || (canBindDesktop && editDesktopTarget != (a.desktopTarget ?? ""))
            || editProjectTarget != (a.projectTarget ?? "")
            || (canIsolateBrowser && editBrowserMode != (a.browserMode ?? ""))
            || currentEditPerm != activePerm
            || effectiveWorkspaceSandbox != (a.workspaceSandbox ?? false)
            || editRecentMessages.trimmingCharacters(in: .whitespacesAndNewlines) != baseRecentMessages
            || effectiveAllowedProjects != originalAllowedProjects
            || effectiveEnvRefs != originalEnvRefs
            || effectiveRequiresBins != originalRequiresBins
            || effectiveSetupCommand != originalSetupCommand
            || editInst != (detail?.instructions ?? "")
    }
    private var desktopTargetOptions: [(String, String)] {
        let localLabel = hub.desktopTargets
            .first(where: { $0.id == "local" })
            .map { hub.desktopTargetDisplayName($0) } ?? hub.t("localDesktopName")
        var opts: [(String, String)] = [("", hub.t("deskBindDefault")), ("local", localLabel)]
        var seen: Set<String> = ["", "local"]
        if hub.desktopTargets.first(where: { $0.id == "local" })?.virtualSupported == true {
            let vid = "virtual:\(botId)"
            seen.insert(vid)
            opts.append((vid, hub.t("deskBindLocalVirtual")))
        }
        for tr in hub.desktopTargets where tr.id != "local" {
            if !seen.contains(tr.id) {
                seen.insert(tr.id)
                opts.append((tr.id, tr.name ?? tr.id))
            }
            if tr.virtual != true, tr.virtualSupported == true {
                let rvid = "\(tr.id):virtual:\(botId)"
                if !seen.contains(rvid) {
                    seen.insert(rvid)
                    opts.append((rvid, hub.t("deskBindRemoteVirtual", ["name": tr.name ?? tr.id])))
                }
            }
        }
        if !editDesktopTarget.isEmpty, !seen.contains(editDesktopTarget) {
            opts.append((editDesktopTarget, hub.t("deskBindOfflineTag", ["id": editDesktopTarget])))
        }
        return opts
    }
    private var projectTargetOptions: [(String, String)] {
        var opts: [(String, String)] = [("", hub.t("botProjectTargetNone"))]
        var seen: Set<String> = [""]
        for proj in hub.projects {
            let pid = proj.config.id
            let pname = proj.config.displayName
            if !seen.contains(pid) {
                seen.insert(pid)
                opts.append((pid, pname))
            }
            for m in proj.mountList {
                let val = "\(pid)@\(m.nodeId)"
                if !seen.contains(val) {
                    seen.insert(val)
                    opts.append((val, "\(pname) @ \(m.displayNodeName)"))
                }
            }
        }
        if !editProjectTarget.isEmpty, !seen.contains(editProjectTarget) {
            opts.append((editProjectTarget, hub.t("botProjectTargetMissing", ["target": editProjectTarget])))
        }
        return opts
    }
    private var browserModeOptions: [(String, String)] {
        [("", hub.t("browserModeAuto")), ("isolated", hub.t("browserModeIsolated")), ("attach", hub.t("browserModeAttach"))]
    }

    var body: some View {
        let pal = p.bot(botId, index, custom: editColor.isEmpty ? active?.color : editColor)
        let currentSection = router.botInfoSection
        let sectionContent = Group {
            if currentSection == .instructions {
                instructionsEditorView
            } else {
                Form {
                    if !err.isEmpty {
                        Section { StatusText(text: err) }
                    }
                    switch currentSection {
                    case .overview:
                        overviewSections(accent: pal.accent)
                    case .instructions:
                        EmptyView()
                    case .model:
                        modelPolicySections(accent: pal.accent)
                    case .workspace:
                        workspaceEnvSections(accent: pal.accent)
                    case .advanced:
                        advancedDangerSections
                    }
                }
                .hubSettingsForm(topScrollFade: !compact)
            }
        }
        .animation(nil, value: currentSection)
        .frame(maxWidth: .infinity, maxHeight: .infinity)

        Group {
            if compact {
                compactOverviewForm(accent: pal.accent)
            } else {
                sectionContent
                    .safeAreaInset(edge: .leading, spacing: 0) {
                        HStack(spacing: 0) {
                            BotInfoSidebarView(botId: botId)
                            Rectangle()
                                .fill(platformSeparatorColor)
                                .frame(width: 0.5)
                                .ignoresSafeArea()
                        }
                    }
            }
        }
        .navigationTitle(active?.displayName ?? botId)
        .inlineNavTitle()
        .navigationBarBackButtonHidden(compact && (dirty || saving))
        .toolbar {
            if !compact || dirty || saving {
                ToolbarItem(placement: .hubLeading) {
                    Button {
                        router.requestCloseBotInfo()
                    } label: {
                        Label(hub.t("back"), systemImage: "chevron.left")
                    }
                    .disabled(saving)
                    .accessibilityIdentifier("botInfo.back")
                }
            }
            ToolbarItem(placement: .confirmationAction) {
                Button {
                    save(afterSuccess: nil)
                } label: {
                    HubLoadingLabel(loading: saving) { Text(hub.t("save")) }
                }
                .disabled(!dirty || saving || editName.trimmingCharacters(in: .whitespaces).isEmpty)
                .accessibilityIdentifier("botInfo.save")
            }
        }
        .hubClearInitialFocus()
        .sensoryFeedback(.success, trigger: saveFeedback)
        .confirmAlert($confirm)
        .alert(hub.t("unsavedTitle"), isPresented: $showUnsavedAlert) {
            let isSwitch: Bool = {
                if case .openGlobalSettings = alertPendingAction { return true }
                return false
            }()
            Button(hub.t(isSwitch ? "saveAndSwitch" : "saveAndLeave")) {
                let action = alertPendingAction ?? .close
                alertPendingAction = nil
                save(afterSuccess: action)
            }
            Button(hub.t("discardChanges"), role: .destructive) {
                let action = alertPendingAction ?? .close
                alertPendingAction = nil
                router.clearBotInfoDirty()
                router.executeBotInfoAction(action, compact: compact)
            }
            Button(hub.t("cancel"), role: .cancel) {
                alertPendingAction = nil
            }
        } message: { Text(hub.t("unsavedDesc")) }
        .onChange(of: dirty) { _, isDirty in
            if router.botInfoDirty != isDirty { router.botInfoDirty = isDirty }
        }
        .onChange(of: saving) { _, isSaving in
            if router.botInfoSaving != isSaving { router.botInfoSaving = isSaving }
        }
        .onChange(of: router.pendingBotInfoAction) { _, pending in
            guard let pending else { return }
            router.pendingBotInfoAction = nil
            guard !saving else { return }
            if dirty {
                alertPendingAction = pending
                showUnsavedAlert = true
            } else {
                router.executeBotInfoAction(pending, compact: compact)
            }
        }
        .onDisappear { router.clearBotInfoDirty() }
        .task(id: botId) { await open() }
    }

    private var compactModelSummary: String {
        let raw = editModel.trimmingCharacters(in: .whitespacesAndNewlines)
        let hId = editHarness.trimmingCharacters(in: .whitespacesAndNewlines)
        if !raw.isEmpty {
            let s = formatCompactModelSummary(raw, catalogModels: hub.models[hId] ?? [], displayNames: hub.modelNames[hId])
            if !s.isEmpty { return s }
            return raw
        }
        if let a = active, let m = a.model?.trimmingCharacters(in: .whitespacesAndNewlines), !m.isEmpty {
            let s = formatCompactModelSummary(m, catalogModels: hub.models[hId] ?? [], displayNames: hub.modelNames[hId])
            if !s.isEmpty { return s }
        }
        return ""
    }

    @ViewBuilder
    private func compactOverviewForm(accent: Color) -> some View {
        Form {
            if !err.isEmpty {
                Section { StatusText(text: err) }
            }

            Section {
                VStack(spacing: 8) {
                    BotAvatar(id: botId, size: 76, index: index, avatar: editAvatar, color: editColor, interactive: true)
                    Text(editName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? (active?.displayName ?? botId) : editName)
                        .font(AppFont.font(.hero, weight: .bold))
                        .foregroundStyle(p.text)
                        .multilineTextAlignment(.center)
                    HStack(spacing: 6) {
                        Text("@\(botId)")
                            .font(AppFont.font(.caption, design: .monospaced))
                            .foregroundStyle(.secondary)
                        let trimmedTag = editTag.trimmingCharacters(in: .whitespacesAndNewlines)
                        if !trimmedTag.isEmpty {
                            BotTagBadge(tag: trimmedTag)
                        }
                    }
                }
                .frame(maxWidth: .infinity)
                .padding(.vertical, 6)
                .listRowBackground(Color.clear)
                .listRowInsets(EdgeInsets(top: 4, leading: 16, bottom: 4, trailing: 16))
            }

            Section {
                NavigationLink {
                    instructionsEditorView
                        .navigationTitle(hub.t(BotInfoSection.instructions.titleKey))
                        .inlineNavTitle()
                        .toolbar { compactSubpageSaveToolbar }
                } label: {
                    Label(hub.t(BotInfoSection.instructions.titleKey), systemImage: BotInfoSection.instructions.icon)
                }
                .accessibilityIdentifier("botInfo.nav.instructions")

                NavigationLink {
                    Form {
                        if !err.isEmpty { Section { StatusText(text: err) } }
                        modelPolicySections(accent: accent)
                    }
                    .hubSettingsForm(topScrollFade: false)
                    .navigationTitle(hub.t(BotInfoSection.model.titleKey))
                    .inlineNavTitle()
                    .toolbar { compactSubpageSaveToolbar }
                } label: {
                    LabeledContent {
                        if !compactModelSummary.isEmpty {
                            Text(compactModelSummary)
                                .font(AppFont.font(.secondary))
                                .foregroundStyle(.secondary)
                                .lineLimit(1)
                        }
                    } label: {
                        Label(hub.t(BotInfoSection.model.titleKey), systemImage: BotInfoSection.model.icon)
                    }
                }
                .accessibilityIdentifier("botInfo.nav.model")

                NavigationLink {
                    Form {
                        if !err.isEmpty { Section { StatusText(text: err) } }
                        workspaceEnvSections(accent: accent)
                    }
                    .hubSettingsForm(topScrollFade: false)
                    .navigationTitle(hub.t(BotInfoSection.workspace.titleKey))
                    .inlineNavTitle()
                    .toolbar { compactSubpageSaveToolbar }
                } label: {
                    Label(hub.t(BotInfoSection.workspace.titleKey), systemImage: BotInfoSection.workspace.icon)
                }
                .accessibilityIdentifier("botInfo.nav.workspace")

                NavigationLink {
                    Form {
                        if !err.isEmpty { Section { StatusText(text: err) } }
                        advancedDangerSections
                    }
                    .hubSettingsForm(topScrollFade: false)
                    .navigationTitle(hub.t(BotInfoSection.advanced.titleKey))
                    .inlineNavTitle()
                    .toolbar { compactSubpageSaveToolbar }
                } label: {
                    Label(hub.t(BotInfoSection.advanced.titleKey), systemImage: BotInfoSection.advanced.icon)
                }
                .accessibilityIdentifier("botInfo.nav.advanced")
            }

            overviewSections(accent: accent, includeIdentityHeader: false)
        }
        .hubSettingsForm(topScrollFade: false)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    @ToolbarContentBuilder
    private var compactSubpageSaveToolbar: some ToolbarContent {
        ToolbarItem(placement: .confirmationAction) {
            Button {
                save(afterSuccess: nil)
            } label: {
                HubLoadingLabel(loading: saving) { Text(hub.t("save")) }
            }
            .disabled(!dirty || saving || editName.trimmingCharacters(in: .whitespaces).isEmpty)
        }
    }

    @ViewBuilder
    private func overviewSections(accent: Color, includeIdentityHeader: Bool = true) -> some View {
        Section(hub.t("botSecIdentity")) {
            if includeIdentityHeader {
                HStack(spacing: 14) {
                    BotAvatar(id: botId, size: 64, index: index, avatar: editAvatar, color: editColor, interactive: true)
                    VStack(alignment: .leading, spacing: 4) {
                        TextField(hub.t("botName"), text: $editName, prompt: Text(hub.t("botNamePh")))
                            .frame(minHeight: platformIsTouch ? platformMinHitTarget : 0)
                            .font(AppFont.font(.body, weight: .semibold))
                        Text("@\(botId)")
                            .font(AppFont.font(.caption, design: .monospaced))
                            .foregroundStyle(.secondary)
                    }
                }
            } else {
                HubFormField(label: hub.t("botName")) {
                    TextField(hub.t("botName"), text: $editName, prompt: Text(hub.t("botNamePh")))
                }
            }
            HubFormField(label: hub.t("botTag")) {
                TextField(hub.t("botTag"), text: Binding(get: { editTag }, set: { editTag = clampBotTagInput($0) }), prompt: Text(hub.t("botTagPh")))
            }
            TextField(hub.t("descOptional"), text: $editDesc, prompt: Text(hub.t("descPh")), axis: .vertical)
                .lineLimit(1...6)
                .frame(minHeight: platformIsTouch ? platformMinHitTarget : 0)
            DisclosureGroup(hub.t("appearance"), isExpanded: $appearOpen) {
                BotAppearancePicker(botId: botId, index: index, avatar: $editAvatar, color: $editColor, accent: accent)
            }
            LabeledContent(hub.t("statTurns"), value: "\(active?.session?.turnCount ?? 0)")
            LabeledContent(hub.t("statCost"), value: String(format: "$%.4f", active?.session?.totalCostUsd ?? 0))
            if let session = active?.session, let fillState = computeContextFillState(session: session, fallbackWindowTokens: hub.effectiveContextWindowTokens(for: botId, override: active?.sessionContext)) {
                VStack(alignment: .leading, spacing: 6) {
                    LabeledContent(hub.t("ctxCurrentContext")) {
                        ContextFillBadgeView(session: session, botId: botId, sessionContextOverride: active?.sessionContext, compactMode: false)
                    }
                    ContextFillBarView(state: fillState)
                    if hub.showContextStatsInChat(for: botId) {
                        ContextThermalStatusRow(session: session, botId: botId)
                    }
                }
            }
        }

        Section {
            RoutinesSection(botId: botId, onSelectTask: { taskId, title, fromSheet in
                router.openTask(botId: botId, taskId: taskId, title: title, fromPresentedSheet: fromSheet)
            })
            .listRowBackground(Color.clear)
            .listRowInsets(EdgeInsets())
        }

        Section {
            BotTasksSection(botId: botId, isActive: true, onSelectTask: { task in
                router.openTask(botId: botId, task: task)
            })
            .listRowBackground(Color.clear)
            .listRowInsets(EdgeInsets())
        }

        BotMemorySectionView(botId: botId, accent: accent, error: $err, confirm: $confirm)
    }

    @ViewBuilder
    private var instructionsEditorView: some View {
        VStack(alignment: .leading, spacing: 10) {
            if !err.isEmpty {
                StatusText(text: err)
                    .padding(.horizontal, 16)
                    .padding(.vertical, 10)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(p.formCard, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
            }
            HStack(spacing: 8) {
                Text(hub.t("botSecInstructions"))
                    .font(AppFont.sectionHeader)
                    .foregroundStyle(p.mute)
                Spacer(minLength: 8)
                if !(loading && detail == nil) {
                    let lines = editInst.isEmpty ? 0 : editInst.utf8.reduce(1) { $0 + ($1 == 0x0A ? 1 : 0) }
                    Text("\(lines) L · \(editInst.count)")
                        .font(AppFont.font(.caption, design: .monospaced))
                        .foregroundStyle(p.mute)
                }
            }
            .padding(.horizontal, 4)

            if loading && detail == nil {
                VStack {
                    Spacer()
                    ProgressView().controlSize(platformProgressControlSize)
                    Spacer()
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                ZStack(alignment: .topLeading) {
                    TextEditor(text: $editInst)
                        .font(AppFont.font(.secondary, design: .monospaced))
                        .foregroundStyle(p.text)
                        .scrollContentBackground(.hidden)
                        .padding(12)
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                    if editInst.isEmpty {
                        Text(hub.t("agentsPh"))
                            .font(AppFont.font(.secondary, design: .monospaced))
                            .foregroundStyle(p.mute)
                            .padding(.horizontal, 17)
                            .padding(.vertical, 20)
                            .allowsHitTesting(false)
                    }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .background(p.formCard, in: RoundedRectangle(cornerRadius: 20, style: .continuous))
            }
        }
        .padding(.horizontal, 16)
        .padding(.top, 8)
        .padding(.bottom, 16)
        .frame(maxWidth: 840, maxHeight: .infinity, alignment: .topLeading)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
        .background(p.page.ignoresSafeArea())
        .hubKeyboardDoneToolbar()
    }

    @ViewBuilder
    private func modelPolicySections(accent: Color) -> some View {
        Section(hub.t("botSecModelPolicy")) {
            VStack(alignment: .leading, spacing: 6) {
                HubFormField(label: hub.t("statModel")) {
                    HarnessModelFieldRow(
                        title: hub.t("statModel"),
                        harness: $editHarness,
                        model: $editModel,
                        placeholder: hub.t("inheritDefaultPh"),
                        accentColor: accent,
                        onChanged: { nextH, _ in
                            editPermMode = hub.clampPermissionMode(editPermMode, harnessId: nextH)
                            if hub.harnessInfo(nextH) != nil && !hub.supportsNativeSandbox(for: nextH) {
                                editWorkspaceSandbox = false
                            }
                            if !nextH.isEmpty { Task { _ = try? await hub.loadModels(nextH) } }
                        },
                        onError: { err = $0 }
                    )
                }
                if isModelInherited {
                    Label(inheritedModelHintText, systemImage: "arrow.turn.down.right")
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            globalJumpRow(title: hub.t("botOpenGlobalModels"), systemImage: "cpu", tab: .models)

            let permModes = hub.supportedPermissionModes(for: editHarness)
            if permModes.count <= 1 {
                let onlyMode = permModes.first ?? "auto"
                VStack(alignment: .leading, spacing: 3) {
                    LabeledContent(hub.t("permMode")) { Text(hub.t("permMode_\(onlyMode)")).foregroundStyle(p.text2) }
                    Text(hub.t("permModeUnsupported", ["mode": hub.t("permMode_\(onlyMode)")]))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .fixedSize(horizontal: false, vertical: true)
                }
            } else {
                let activeEditPerm = hub.clampPermissionMode(editPermMode, harnessId: editHarness)
                VStack(alignment: .leading, spacing: 3) {
                    HubMenuPicker(title: hub.t("permMode"), selection: Binding(get: { activeEditPerm }, set: { editPermMode = $0 }), options: permModes.map { ($0, hub.t("permMode_\($0)")) })
                    Text(hub.t("permDesc_\(activeEditPerm)"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            let supportsSandbox = editHarnessSupportsSandbox
            VStack(alignment: .leading, spacing: 3) {
                Toggle(hub.t("botWorkspaceSandbox"), isOn: Binding(get: { supportsSandbox && editWorkspaceSandbox }, set: { editWorkspaceSandbox = $0 }))
                    .tint(p.sageInk)
                    .disabled(!supportsSandbox)
                Text(hub.t(supportsSandbox ? "botWorkspaceSandboxHint" : "botWorkspaceSandboxUnsupported"))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    @ViewBuilder
    private func workspaceEnvSections(accent: Color) -> some View {
        Section(hub.t("botSecWorkspaceEnv")) {
            LabeledContent(hub.t("workspaceDir")) {
                Button {
                    router.openFiles(botId: botId)
                } label: {
                    HStack(spacing: 4) {
                        Text(active?.workspace ?? "-")
                            .font(AppFont.font(.secondary, design: .monospaced))
                            .foregroundStyle(p.text2)
                            .lineLimit(1)
                            .truncationMode(.middle)
                        Image(systemName: "folder")
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.text2)
                    }
                    .frame(minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .trailing)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityHint(hub.t("workspaceFiles"))
            }
            VStack(alignment: .leading, spacing: 3) {
                HubMenuPicker(title: hub.t("botProjectTarget"), selection: $editProjectTarget, options: projectTargetOptions)
                Text(hub.t("botProjectTargetHint"))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                    .fixedSize(horizontal: false, vertical: true)
            }
            globalJumpRow(title: hub.t("botOpenGlobalProjects"), systemImage: "arrow.triangle.branch", tab: .projects)
            if canBindDesktop {
                HubMenuPicker(title: hub.t("botDesktopTarget"), selection: $editDesktopTarget, options: desktopTargetOptions)
                globalJumpRow(title: hub.t("botOpenGlobalDesktop"), systemImage: "display", tab: .desktop)
            }
            if canIsolateBrowser {
                HubMenuPicker(title: hub.t("botBrowserMode"), selection: $editBrowserMode, options: browserModeOptions)
            }
        }

        if hub.projectsSupported || !(active?.allowedProjects ?? []).isEmpty {
            BotAllowedProjectsSection(restrictProjects: $editRestrictProjects, selectedProjectIds: $editAllowedProjects, accent: accent)
        }
        if hub.vaultSupported || !editEnvRefs.isEmpty {
            VaultEnvRefsSection(selectedRefs: $editEnvRefs)
            Section {
                globalJumpRow(title: hub.t("botOpenGlobalVault"), systemImage: "key.horizontal", tab: .vault)
            }
        }
        BotRuntimeEnvSection(botId: botId, requiresBinsText: $editRequiresBins, setupCommand: $editSetupCommand)
    }

    @ViewBuilder
    private var advancedDangerSections: some View {
        Section(hub.t("botSecAdvanced")) {
            LabeledContent(hub.t("statArchived"), value: hub.t("archivedCount", ["n": active?.archivedSessions ?? 0]) + ((active?.privateSessions ?? false) ? hub.t("privateTag") : ""))
            Toggle(hub.t("privateSessions"), isOn: $editPrivate).tint(p.sageInk)
            VStack(alignment: .leading, spacing: 3) {
                HubFormField(label: hub.t("botRecentMessages")) {
                    TextField(hub.t("botRecentMessages"), text: $editRecentMessages, prompt: Text(hub.t("botRecentMessagesPh", ["n": hub.settings?.sessionContext?.recentMessages ?? 16])))
                        .monoInput()
                        .numberPadKeyboard()
                }
                Text(hub.t("botRecentMessagesHint"))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }

        Section(hub.t("botSecDanger")) {
            Button(hub.t("resetSessionBtn")) {
                confirm = ConfirmItem(title: hub.t("resetSessionTitle"), message: hub.t("resetSessionDesc", ["name": bot?.displayName ?? botId])) {
                    do {
                        try await hub.resetBot(botId)
                        router.botInfoReturnTarget = .chat
                        router.closeBotInfo()
                        try? await hub.loadMessages(botId)
                    } catch { err = errText(error, hub.t("resetFailed")) }
                }
            }
            if hub.bots.count > 1 && !(bot?.isPrimaryBot ?? false) {
                Button(hub.t("deleteBotBtn"), role: .destructive) {
                    confirm = ConfirmItem(title: hub.t("deleteBotTitle", ["name": bot?.displayName ?? botId]), message: hub.t("deleteBotDesc")) {
                        do {
                            try await hub.deleteBot(botId)
                            router.closeBot()
                        } catch { err = errText(error, hub.t("delFailed")) }
                    }
                }
            } else if bot?.isPrimaryBot == true {
                Text(hub.t("primaryBotCannotDelete"))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
            }
        }
    }

    @ViewBuilder
    private func globalJumpRow(title: String, systemImage: String, tab: SettingsTab) -> some View {
        Button {
            router.requestOpenGlobalSettingsFromBot(tab: tab, compact: compact)
        } label: {
            HStack(spacing: 8) {
                Label(title, systemImage: systemImage)
                    .font(AppFont.font(.secondary, weight: .medium))
                    .foregroundStyle(p.accent)
                Spacer(minLength: 8)
                Image(systemName: "arrow.up.right")
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(p.mute)
                    .accessibilityHidden(true)
            }
        }
        .accessibilityLabel(title)
        .help(title)
        .accessibilityIdentifier("botInfo.jump.\(tab.rawValue)")
    }

    private func open() async {
        let src = detail ?? bot
        editName = src?.name ?? botId
        editTag = src?.tag ?? ""
        editDesc = src?.description ?? ""
        editAvatar = src?.avatar ?? ""
        editColor = src?.color ?? ""
        editHarness = src?.harness ?? ""
        editModel = (src?.modelInherited == true ? "" : (src?.model ?? "")).trimmingCharacters(in: .whitespaces)
        editInst = detail?.instructions ?? ""
        editPrivate = src?.privateSessions ?? false
        editDesktopTarget = src?.desktopTarget ?? ""
        editProjectTarget = src?.projectTarget ?? ""
        editBrowserMode = src?.browserMode ?? ""
        editPermMode = hub.clampPermissionMode(src?.permissionMode, harnessId: src?.harness)
        editWorkspaceSandbox = src?.workspaceSandbox ?? false
        editRecentMessages = src?.sessionContext?.recentMessages.map(String.init) ?? ""
        let initialProjects = Set(src?.allowedProjects ?? [])
        editAllowedProjects = initialProjects
        editRestrictProjects = !initialProjects.isEmpty
        editEnvRefs = normalizeVaultEnvRefs(src?.envRefs ?? [])
        editRequiresBins = formatRequiredBinsCSV(src?.requiresBins ?? [])
        editSetupCommand = src?.setupCommand ?? ""
        loading = true
        Task { _ = try? await hub.refreshDesktopTargets() }
        Task { _ = try? await hub.fetchRoutines(botId) }
        Task { if hub.projectsSupported { _ = try? await hub.refreshProjects(quiet: true) } }
        Task {
            if hub.settings == nil { _ = try? await hub.loadSettings() }
            if !editHarness.isEmpty { _ = try? await hub.loadModels(editHarness) }
        }
        if let d = try? await hub.botDetail(botId) { apply(d) }
        loading = false
    }

    private func apply(_ d: BotStatus) {
        detail = d
        editName = d.name ?? botId
        editTag = d.tag ?? ""
        editDesc = d.description ?? ""
        editAvatar = d.avatar ?? ""
        editColor = d.color ?? ""
        editHarness = d.harness ?? ""
        editModel = (d.modelInherited == true ? "" : (d.model ?? "")).trimmingCharacters(in: .whitespaces)
        editInst = d.instructions ?? ""
        editPrivate = d.privateSessions ?? false
        editDesktopTarget = d.desktopTarget ?? ""
        editProjectTarget = d.projectTarget ?? ""
        editBrowserMode = d.browserMode ?? ""
        editPermMode = hub.clampPermissionMode(d.permissionMode, harnessId: d.harness)
        editWorkspaceSandbox = d.workspaceSandbox ?? false
        editRecentMessages = d.sessionContext?.recentMessages.map(String.init) ?? ""
        let nextProjects = Set(d.allowedProjects ?? [])
        editAllowedProjects = nextProjects
        editRestrictProjects = !nextProjects.isEmpty
        editEnvRefs = normalizeVaultEnvRefs(d.envRefs ?? [])
        editRequiresBins = formatRequiredBinsCSV(d.requiresBins ?? [])
        editSetupCommand = d.setupCommand ?? ""
        if !editHarness.isEmpty { Task { _ = try? await hub.loadModels(editHarness) } }
    }

    private func save(afterSuccess: BotInfoPendingAction? = nil) {
        let n = editName.trimmingCharacters(in: .whitespaces)
        guard !n.isEmpty else { err = hub.t("nameRequired"); return }
        let trimmedRM = editRecentMessages.trimmingCharacters(in: .whitespacesAndNewlines)
        let origRM = active?.sessionContext?.recentMessages.map(String.init) ?? ""
        let rmChanged = trimmedRM != origRM
        var scOverride: SessionContextConfig? = nil
        var clearSC = false
        if rmChanged {
            if trimmedRM.isEmpty {
                if var existing = active?.sessionContext {
                    existing.recentMessages = nil
                    if existing.hasAnyField { scOverride = existing } else { clearSC = true }
                }
            } else {
                guard let rmVal = Int(trimmedRM), rmVal >= 0, rmVal <= 100 else { err = hub.t("sessionContextInvalidNumber"); return }
                var cfg = active?.sessionContext ?? SessionContextConfig()
                cfg.recentMessages = rmVal
                scOverride = cfg
            }
        }
        err = ""
        saving = true
        Task {
            do {
                var body: [String: Any] = [
                    "name": n,
                    "tag": editTag.trimmingCharacters(in: .whitespaces),
                    "description": editDesc.trimmingCharacters(in: .whitespaces),
                    "avatar": editAvatar,
                    "color": editColor,
                    "harness": editHarness,
                    "model": editModel.trimmingCharacters(in: .whitespaces),
                    "instructions": editInst,
                    "privateSessions": editPrivate,
                    "permissionMode": hub.clampPermissionMode(editPermMode, harnessId: editHarness),
                    "workspaceSandbox": effectiveWorkspaceSandbox
                ]
                if canBindDesktop { body["desktopTarget"] = editDesktopTarget }
                body["projectTarget"] = editProjectTarget
                if canIsolateBrowser { body["browserMode"] = editBrowserMode }
                if effectiveEnvRefs != originalEnvRefs { body["envRefs"] = effectiveEnvRefs }
                if effectiveRequiresBins != originalRequiresBins { body["requiresBins"] = effectiveRequiresBins }
                if effectiveSetupCommand != originalSetupCommand { body["setupCommand"] = effectiveSetupCommand }
                let allowedPatch: [String]? = (effectiveAllowedProjects != originalAllowedProjects) ? effectiveAllowedProjects : nil
                try await hub.updateBot(botId, body, sessionContext: scOverride, clearSessionContext: clearSC, allowedProjects: allowedPatch)
                apply(try await hub.botDetail(botId))
                saveFeedback += 1
                if let afterSuccess {
                    router.clearBotInfoDirty()
                    router.executeBotInfoAction(afterSuccess, compact: compact)
                }
            } catch {
                err = errText(error, hub.t("saveFailed"))
            }
            saving = false
        }
    }
}
