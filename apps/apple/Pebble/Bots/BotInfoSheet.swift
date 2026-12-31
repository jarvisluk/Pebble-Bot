import SwiftUI

struct BotInfoSheet: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    var botId: String
    var compactSection: BotInfoSection? = nil

    @State private var loading = false
    @State private var saving = false
    @State private var err = ""
    @State private var confirm: ConfirmItem?
    @State private var showUnsavedAlert = false
    @State private var alertPendingAction: BotInfoPendingAction? = nil
    @State private var saveFeedback = 0
    @State private var detailWidth: CGFloat = 0

    private var draft: BotInfoFormDraft { router.botInfoDraft(for: botId) }
    private var detail: BotStatus? {
        get { draft.detail }
        nonmutating set { draft.detail = newValue }
    }
    private var editName: String {
        get { draft.editName }
        nonmutating set { draft.editName = newValue }
    }
    private var editTag: String {
        get { draft.editTag }
        nonmutating set { draft.editTag = newValue }
    }
    private var editDesc: String {
        get { draft.editDesc }
        nonmutating set { draft.editDesc = newValue }
    }
    private var editAvatar: String {
        get { draft.editAvatar }
        nonmutating set { draft.editAvatar = newValue }
    }
    private var editColor: String {
        get { draft.editColor }
        nonmutating set { draft.editColor = newValue }
    }
    private var appearOpen: Bool {
        get { draft.appearOpen }
        nonmutating set { draft.appearOpen = newValue }
    }
    private var editHarness: String {
        get { draft.editHarness }
        nonmutating set { draft.editHarness = newValue }
    }
    private var editModel: String {
        get { draft.editModel }
        nonmutating set { draft.editModel = newValue }
    }
    private var editModelOptions: [String: String] {
        get { draft.editModelOptions }
        nonmutating set { draft.editModelOptions = newValue }
    }
    private var editSubagentHarness: String {
        get { draft.editSubagentHarness }
        nonmutating set { draft.editSubagentHarness = newValue }
    }
    private var editSubagentModel: String {
        get { draft.editSubagentModel }
        nonmutating set { draft.editSubagentModel = newValue }
    }
    private var editInst: String {
        get { draft.editInst }
        nonmutating set { draft.editInst = newValue }
    }
    private var editPrivate: Bool {
        get { draft.editPrivate }
        nonmutating set { draft.editPrivate = newValue }
    }
    private var editDesktopTarget: String {
        get { draft.editDesktopTarget }
        nonmutating set { draft.editDesktopTarget = newValue }
    }
    private var editProjectTarget: String {
        get { draft.editProjectTarget }
        nonmutating set { draft.editProjectTarget = newValue }
    }
    private var editBrowserMode: String {
        get { draft.editBrowserMode }
        nonmutating set { draft.editBrowserMode = newValue }
    }
    private var editPermMode: String {
        get { draft.editPermMode }
        nonmutating set { draft.editPermMode = newValue }
    }
    private var editWorkspaceSandbox: Bool {
        get { draft.editWorkspaceSandbox }
        nonmutating set { draft.editWorkspaceSandbox = newValue }
    }
    private var editCoordCanApprove: String {
        get { draft.editCoordCanApprove }
        nonmutating set { draft.editCoordCanApprove = newValue }
    }
    private var editRecentMessages: String {
        get { draft.editRecentMessages }
        nonmutating set { draft.editRecentMessages = newValue }
    }
    private var editRestrictProjects: Bool {
        get { draft.editRestrictProjects }
        nonmutating set { draft.editRestrictProjects = newValue }
    }
    private var editAllowedProjects: Set<String> {
        get { draft.editAllowedProjects }
        nonmutating set { draft.editAllowedProjects = newValue }
    }
    private var editEnvRefs: [String] {
        get { draft.editEnvRefs }
        nonmutating set { draft.editEnvRefs = newValue }
    }
    private var editRequiresBins: String {
        get { draft.editRequiresBins }
        nonmutating set { draft.editRequiresBins = newValue }
    }
    private var editSetupCommand: String {
        get { draft.editSetupCommand }
        nonmutating set { draft.editSetupCommand = newValue }
    }
    private var editNameBinding: Binding<String> { Binding(get: { draft.editName }, set: { draft.editName = $0 }) }
    private var editDescBinding: Binding<String> { Binding(get: { draft.editDesc }, set: { draft.editDesc = $0 }) }
    private var appearOpenBinding: Binding<Bool> { Binding(get: { draft.appearOpen }, set: { draft.appearOpen = $0 }) }
    private var editAvatarBinding: Binding<String> { Binding(get: { draft.editAvatar }, set: { draft.editAvatar = $0 }) }
    private var editColorBinding: Binding<String> { Binding(get: { draft.editColor }, set: { draft.editColor = $0 }) }
    private var editInstBinding: Binding<String> { Binding(get: { draft.editInst }, set: { draft.editInst = $0 }) }
    private var editHarnessBinding: Binding<String> { Binding(get: { draft.editHarness }, set: { draft.editHarness = $0 }) }
    private var editModelBinding: Binding<String> { Binding(get: { draft.editModel }, set: { draft.editModel = $0 }) }
    private var editSubagentModelBinding: Binding<String> { Binding(get: { draft.editSubagentModel }, set: { draft.editSubagentModel = $0 }) }
    private var editCoordCanApproveBinding: Binding<String> { Binding(get: { draft.editCoordCanApprove }, set: { draft.editCoordCanApprove = $0 }) }
    private var editProjectTargetBinding: Binding<String> { Binding(get: { draft.editProjectTarget }, set: { draft.editProjectTarget = $0 }) }
    private var editDesktopTargetBinding: Binding<String> { Binding(get: { draft.editDesktopTarget }, set: { draft.editDesktopTarget = $0 }) }
    private var editBrowserModeBinding: Binding<String> { Binding(get: { draft.editBrowserMode }, set: { draft.editBrowserMode = $0 }) }
    private var editRestrictProjectsBinding: Binding<Bool> { Binding(get: { draft.editRestrictProjects }, set: { draft.editRestrictProjects = $0 }) }
    private var editAllowedProjectsBinding: Binding<Set<String>> { Binding(get: { draft.editAllowedProjects }, set: { draft.editAllowedProjects = $0 }) }
    private var editEnvRefsBinding: Binding<[String]> { Binding(get: { draft.editEnvRefs }, set: { draft.editEnvRefs = $0 }) }
    private var editRequiresBinsBinding: Binding<String> { Binding(get: { draft.editRequiresBins }, set: { draft.editRequiresBins = $0 }) }
    private var editSetupCommandBinding: Binding<String> { Binding(get: { draft.editSetupCommand }, set: { draft.editSetupCommand = $0 }) }
    private var editPrivateBinding: Binding<Bool> { Binding(get: { draft.editPrivate }, set: { draft.editPrivate = $0 }) }
    private var editRecentMessagesBinding: Binding<String> { Binding(get: { draft.editRecentMessages }, set: { draft.editRecentMessages = $0 }) }

    private var index: Int { hub.botIndex(for: botId) ?? -1 }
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
    private var effectiveEditHarness: String {
        let clean = editHarness.trimmingCharacters(in: .whitespacesAndNewlines)
        if !clean.isEmpty { return clean }
        let globalDef = hub.effectiveHarnessOrGlobal("")
        return globalDef.isEmpty ? (active?.harness ?? "") : globalDef
    }
    private var origHarness: String { resolveExplicitBotHarness(active) }
    private var origCoordCanApprove: String {
        guard let v = active?.coordinatorCanApprove else { return "" }
        return v ? "true" : "false"
    }
    private var editHarnessSupportsSandbox: Bool {
        let effH = effectiveEditHarness
        guard let info = hub.harnessInfo(effH) else { return active?.workspaceSandbox == true && effH == resolveEffectiveBotHarness(active, settings: hub.settings) }
        return info.supportsNativeSandbox
    }
    private var effectiveWorkspaceSandbox: Bool { editHarnessSupportsSandbox && editWorkspaceSandbox }
    private func isThinkingOption(_ id: String) -> Bool {
        isThinkingOptionId(id)
    }
    private func normalizedModelOptions(_ opts: [String: String]?) -> [String: String] {
        var out: [String: String] = [:]
        guard let opts else { return out }
        for (k, v) in opts {
            let nk = k.trimmingCharacters(in: .whitespacesAndNewlines)
            let nv = v.trimmingCharacters(in: .whitespacesAndNewlines)
            if !nk.isEmpty && !nv.isEmpty { out[nk] = nv }
        }
        return out
    }
    private func preservedThinkingOptions(for nextHarness: String, from prevOptions: [String: String]) -> [String: String] {
        preserveThinkingOptionsForHarness(prevOptions, nextDescriptors: hub.harnessInfo(nextHarness)?.modelOptions)
    }
    private func modelOptionLabel(_ opt: ModelOptionDescriptor) -> String {
        let key = "modelOption_\(opt.id)"
        let tr = hub.t(key)
        if tr != key { return tr }
        if isThinkingOption(opt.id) { return hub.t("thinkingLevel") }
        return (opt.label ?? "").isEmpty ? opt.id : opt.label!
    }
    private func modelOptionChoiceLabel(_ choice: ModelOptionChoice, isThinking: Bool) -> String {
        if isThinking {
            return formatThinkingLevelLabel(choice.value, fallbackLabel: choice.label, translate: { hub.t($0) })
        }
        return (choice.label ?? "").isEmpty ? choice.value : choice.label!
    }
    private var visibleModelOptionDescriptors: [ModelOptionDescriptor] {
        let effH = effectiveEditHarness
        let all = hub.harnessInfo(effH)?.modelOptions ?? []
        let ensured = all.contains(where: { isThinkingOption($0.id) }) ? all : ([defaultThinkingOptionDescriptor] + all)
        let fallbackRaw = resolveEffectiveHarnessDefaultModel(
            harnessId: effH,
            settings: hub.settings,
            fallbackModel: effH == resolveEffectiveBotHarness(active, settings: hub.settings) ? (active?.model ?? "") : ""
        )
        let hasSuffixThinking = resolveActiveThinkingMatch(
            draftHarness: effH,
            draftModel: editModel,
            orderedHarnesses: hub.settings?.harnesses ?? [],
            allowDefault: true,
            unifiedHarnessMode: true,
            defaultModelRaw: fallbackRaw,
            settings: hub.settings,
            catalogIndexFor: { hub.cachedModelCatalogIndex(for: $0) }
        ) != nil
        return ensured.filter { !(hasSuffixThinking && isThinkingOption($0.id)) }
    }
    private var effectiveModelOptions: [String: String] { normalizedModelOptions(editModelOptions) }
    private var originalModelOptions: [String: String] { normalizedModelOptions(active?.modelOptions) }
    private var isHarnessAndModelInherited: Bool {
        editHarness.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && editModel.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }
    private var isModelInherited: Bool { editModel.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
    private var inheritedModelHintText: String {
        if isHarnessAndModelInherited {
            return hub.followGlobalCurrentLabel()
        }
        let base = hub.t("botInheritedFromGlobal")
        let hId = effectiveEditHarness
        let resolvedModel = resolveHarnessDefaultModel(hId, settings: hub.settings)
        let raw = !resolvedModel.isEmpty ? resolvedModel : ((active?.modelInherited == true ? active?.model : nil) ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !raw.isEmpty {
            let summary = formatCompactModelSummary(raw, catalogModels: hub.models[hId] ?? [], displayNames: hub.modelNames[hId])
            if !summary.isEmpty { return "\(base) · \(summary)" }
        }
        return base
    }
    private var dirty: Bool {
        guard let a = active else { return false }
        let activeEffH = resolveEffectiveBotHarness(a, settings: hub.settings)
        let activePerm = hub.clampBotPermissionModeSelection(hub.resolveExplicitBotPermissionMode(a), harnessId: activeEffH)
        let currentEditPerm = hub.clampBotPermissionModeSelection(editPermMode, harnessId: effectiveEditHarness)
        let baseModel = (a.modelInherited == true ? "" : (a.model ?? "")).trimmingCharacters(in: .whitespaces)
        let baseRecentMessages = a.sessionContext?.recentMessages.map(String.init) ?? ""
        return editName != (a.name ?? botId)
            || editTag != (a.tag ?? "")
            || editDesc != (a.description ?? "")
            || editAvatar != (a.avatar ?? "")
            || editColor != (a.color ?? "")
            || editHarness.trimmingCharacters(in: .whitespacesAndNewlines) != origHarness
            || editModel.trimmingCharacters(in: .whitespaces) != baseModel
            || effectiveModelOptions != originalModelOptions
            || editSubagentHarness.trimmingCharacters(in: .whitespaces) != (a.subagentHarness ?? "").trimmingCharacters(in: .whitespaces)
            || editSubagentModel.trimmingCharacters(in: .whitespaces) != (a.subagentModel ?? "").trimmingCharacters(in: .whitespaces)
            || editPrivate != (a.privateSessions ?? false)
            || (canBindDesktop && editDesktopTarget != (a.desktopTarget ?? ""))
            || editProjectTarget != (a.projectTarget ?? "")
            || (canIsolateBrowser && editBrowserMode != (a.browserMode ?? ""))
            || currentEditPerm != activePerm
            || effectiveWorkspaceSandbox != (a.workspaceSandbox ?? false)
            || editCoordCanApprove != origCoordCanApprove
            || editRecentMessages.trimmingCharacters(in: .whitespacesAndNewlines) != baseRecentMessages
            || effectiveAllowedProjects != originalAllowedProjects
            || effectiveEnvRefs != originalEnvRefs
            || effectiveRequiresBins != originalRequiresBins
            || effectiveSetupCommand != originalSetupCommand
            || editInst != (detail?.instructions ?? "")
    }
    private var desktopTargetOptions: [(String, String)] {
        var opts: [(String, String)] = [("", hub.t("deskBindDefault"))]
        var seen: Set<String> = [""]
        for tr in hub.desktopTargets {
            let nm = hub.desktopTargetDisplayName(tr)
            if seen.insert(tr.id).inserted {
                opts.append((tr.id, nm))
            }
            if tr.virtual != true, tr.virtualSupported == true, !botId.isEmpty {
                let vid = tr.id == "local" ? "virtual:\(botId)" : "\(tr.id):virtual:\(botId)"
                if seen.insert(vid).inserted {
                    opts.append((vid, hub.t("deskBindRemoteVirtual", ["name": nm])))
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
        let currentSection = compact ? (compactSection ?? router.botInfoSection) : router.botInfoSection
        let showInnerRail = AdaptiveWidthLayoutPolicy.shouldShowBotInfoInnerRail(compact: compact, detailWidth: detailWidth)
        let showTopSectionBar = !compact && !showInnerRail
        let sectionContent = Group {
            if currentSection == .instructions {
                BotInfoInstructionsEditorView(
                    err: err,
                    loading: loading && detail == nil,
                    text: editInstBinding
                )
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
                    case .routines:
                        routinesSections
                    case .memory:
                        BotMemorySectionView(botId: botId, accent: pal.accent, error: $err, confirm: $confirm)
                    case .model:
                        modelPolicySections(accent: pal.accent)
                    case .workspace:
                        workspaceEnvSections(accent: pal.accent)
                    case .advanced:
                        advancedDangerSections
                    }
                }
                .hubSettingsForm(topScrollFade: !compact && !showTopSectionBar)
            }
        }
        .animation(nil, value: currentSection)
        .frame(maxWidth: .infinity, maxHeight: .infinity)

        sectionContent
            .safeAreaInset(edge: .leading, spacing: 0) {
                if !compact && showInnerRail {
                    HStack(spacing: 0) {
                        BotInfoSidebarView(botId: botId)
                        Rectangle()
                            .fill(platformSeparatorColor)
                            .frame(width: 0.5)
                            .ignoresSafeArea()
                    }
                }
            }
            .hubSafeAreaBar(isPresented: showTopSectionBar, edge: .top, fadeColor: p.page) {
                if showTopSectionBar {
                    BotInfoCompactSectionBar(currentSection: currentSection)
                }
            }
            .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { nextWidth in
                guard nextWidth.isFinite, nextWidth > 0 else { return }
                if abs(nextWidth - detailWidth) >= 2 {
                    detailWidth = nextWidth
                }
            }
        .navigationTitle(compact ? hub.t(currentSection.titleKey) : (active?.displayName ?? botId))
        .inlineNavTitle()
        .navigationBarBackButtonHidden(compact && (dirty || saving))
        .toolbar {
            if !compact || dirty || saving {
                ToolbarItem(placement: .hubLeading) {
                    Button {
                        if compact {
                            router.requestLeaveBotInfoCompactSection()
                        } else {
                            router.requestCloseBotInfo()
                        }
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
        .onDisappear {
            if router.botInfoBotId != botId {
                router.clearBotInfoDirty()
            }
        }
        .task(id: botId) { await open() }
        .onChange(of: draft.hydrated) { _, isHydrated in
            guard !isHydrated else { return }
            Task { await open() }
        }
    }

    @ViewBuilder
    private func overviewSections(accent: Color) -> some View {
        Section(hub.t("botSecIdentity")) {
            HStack(spacing: 14) {
                BotAvatar(id: botId, size: 64, index: index, avatar: editAvatar, color: editColor, interactive: true)
                VStack(alignment: .leading, spacing: 4) {
                    TextField(hub.t("botName"), text: editNameBinding, prompt: Text(hub.t("botNamePh")))
                        .frame(minHeight: platformIsTouch ? platformMinHitTarget : 0)
                        .font(AppFont.font(.body, weight: .semibold))
                    Text("@\(botId)")
                        .font(AppFont.font(.caption, design: .monospaced))
                        .foregroundStyle(.secondary)
                }
            }
            HubFormField(label: hub.t("botTag")) {
                TextField(hub.t("botTag"), text: Binding(get: { editTag }, set: { editTag = clampBotTagInput($0) }), prompt: Text(hub.t("botTagPh")))
            }
            HubFormField(label: hub.t("descOptional")) {
                HubMultilineTextEditor(
                    text: editDescBinding,
                    placeholder: hub.t("descPh"),
                    accessibilityLabel: hub.t("descOptional"),
                    minHeight: 68,
                    maxHeight: 150
                )
            }
            DisclosureGroup(hub.t("appearance"), isExpanded: appearOpenBinding) {
                BotAppearancePicker(botId: botId, index: index, avatar: editAvatarBinding, color: editColorBinding, accent: accent)
            }
            LabeledContent(hub.t("statTurns"), value: "\(active?.session?.turnCount ?? 0)")
            LabeledContent(hub.t("statCost"), value: String(format: "$%.4f", active?.session?.totalCostUsd ?? 0))
            if let session = active?.session, let fillState = computeContextFillState(session: session, fallbackWindowTokens: hub.effectiveContextWindowTokens(for: botId, override: active?.sessionContext)) {
                VStack(alignment: .leading, spacing: 6) {
                    LabeledContent(hub.t("ctxCurrentContext")) {
                        ContextFillBadgeView(session: session, botId: botId, sessionContextOverride: active?.sessionContext, compactMode: false)
                    }
                    ContextFillBarView(state: fillState)
                    if hub.resolvedUIMode.chatFlag("contextCache") {
                        ContextThermalStatusRow(session: session, botId: botId)
                    }
                }
            }
        }

        BotPinnedArtifactsSection(botId: botId)

        Section {
            BotTasksSection(botId: botId, isActive: true, onSelectTask: { task in
                router.openTask(botId: botId, task: task)
            })
            .listRowBackground(Color.clear)
            .listRowInsets(EdgeInsets())
        }
    }

    @ViewBuilder
    private var routinesSections: some View {
        Section {
            RoutinesSection(botId: botId, onSelectTask: { taskId, title, fromSheet in
                router.openTask(botId: botId, taskId: taskId, title: title, fromPresentedSheet: fromSheet)
            })
            .listRowBackground(Color.clear)
            .listRowInsets(EdgeInsets())
        }
    }

    @ViewBuilder
    private func modelPolicySections(accent: Color) -> some View {
        Section(hub.t("botSecModelPolicy")) {
            let effH = effectiveEditHarness
            VStack(alignment: .leading, spacing: 6) {
                HubFormField(label: hub.t("statModel")) {
                    HarnessModelFieldRow(
                        title: hub.t("statModel"),
                        harness: editHarnessBinding,
                        model: editModelBinding,
                        placeholder: hub.t("inheritDefaultPh"),
                        allowFollowParent: true,
                        followParentLabel: hub.t("followGlobalDefault"),
                        followParentSub: hub.followGlobalSummaryText(),
                        followClosedLabel: hub.followGlobalCurrentLabel(),
                        accentColor: accent,
                        onChanged: { nextH, _ in
                            let resolvedH = hub.effectiveHarnessOrGlobal(nextH)
                            editPermMode = hub.clampBotPermissionModeSelection(editPermMode, harnessId: resolvedH)
                            if hub.harnessInfo(resolvedH) != nil && !hub.supportsNativeSandbox(for: resolvedH) {
                                editWorkspaceSandbox = false
                            }
                            editModelOptions = preservedThinkingOptions(for: resolvedH, from: editModelOptions)
                            if !resolvedH.isEmpty { Task { _ = try? await hub.loadModels(resolvedH) } }
                        },
                        onError: { err = $0 }
                    )
                }
                if isModelInherited {
                    Label(inheritedModelHintText, systemImage: "arrow.turn.down.right")
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .fixedSize(horizontal: false, vertical: true)
                    if isHarnessAndModelInherited {
                        Text(hub.t("followGlobalHarnessModelHint"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
            }
            ForEach(visibleModelOptionDescriptors, id: \.id) { opt in
                if opt.kind == "boolean" {
                    Toggle(
                        modelOptionLabel(opt),
                        isOn: Binding(
                            get: { (editModelOptions[opt.id] ?? "").lowercased() == "true" },
                            set: { if $0 { editModelOptions[opt.id] = "true" } else { editModelOptions.removeValue(forKey: opt.id) } }
                        )
                    )
                    .tint(p.sageInk)
                } else {
                    let thinkingOpt = isThinkingOption(opt.id)
                    let choices = opt.choices ?? []
                    let rawCurVal = editModelOptions[opt.id] ?? ""
                    let matchedCurVal = resolveMatchedOptionChoiceValue(rawCurVal, choices: choices, isThinking: thinkingOpt)
                    let menuOptions: [(String, String)] = [("", hub.t("defaultModelLabel"))] + choices.map { ($0.value, modelOptionChoiceLabel($0, isThinking: thinkingOpt)) }
                    let fallbackCurLabel: String? = matchedCurVal.isEmpty ? nil : (thinkingOpt ? formatThinkingLevelLabel(matchedCurVal, translate: { hub.t($0) }) : matchedCurVal)
                    HubMenuPicker(
                        title: modelOptionLabel(opt),
                        selection: Binding(
                            get: { matchedCurVal },
                            set: { if $0.isEmpty { editModelOptions.removeValue(forKey: opt.id) } else { editModelOptions[opt.id] = $0 } }
                        ),
                        options: menuOptions,
                        fallbackLabel: fallbackCurLabel
                    )
                }
            }
            VStack(alignment: .leading, spacing: 6) {
                let hasSubOverride = !editSubagentHarness.trimmingCharacters(in: .whitespaces).isEmpty || !editSubagentModel.trimmingCharacters(in: .whitespaces).isEmpty
                HubFormField(label: hub.t("subagentDefaultModel")) {
                    HarnessModelFieldRow(
                        title: hub.t("subagentDefaultModel"),
                        harness: Binding(
                            get: {
                                if !editSubagentHarness.isEmpty { return editSubagentHarness }
                                let globalH = (hub.settings?.subagentHarness ?? "").trimmingCharacters(in: .whitespaces)
                                if !globalH.isEmpty { return globalH }
                                return effH
                            },
                            set: { next in editSubagentHarness = next }
                        ),
                        model: editSubagentModelBinding,
                        placeholder: hub.t("botSubagentInheritGlobalPh"),
                        accentColor: accent,
                        onChanged: { nextH, _ in
                            if !nextH.isEmpty { Task { _ = try? await hub.loadModels(nextH) } }
                        },
                        onError: { err = $0 }
                    )
                }
                if hasSubOverride {
                    Button(role: .destructive) {
                        editSubagentHarness = ""
                        editSubagentModel = ""
                    } label: {
                        Text(hub.t("clear")).font(AppFont.font(.caption))
                    }
                    .buttonStyle(.plain)
                } else {
                    Label(hub.t("botInheritedFromGlobal"), systemImage: "arrow.turn.down.right")
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .fixedSize(horizontal: false, vertical: true)
                }
                Text(hub.t("botSubagentDesc"))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                    .fixedSize(horizontal: false, vertical: true)
            }
            globalJumpRow(title: hub.t("botOpenGlobalModels"), systemImage: "cpu", tab: .models)

            let permModes = hub.supportedPermissionModes(for: effH)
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
                let selectedEditPerm = hub.clampBotPermissionModeSelection(editPermMode, harnessId: effH)
                let globalEditPerm = hub.resolveGlobalPermissionMode(harnessId: effH, fallbackMode: active?.permissionMode)
                let effectiveEditPerm = selectedEditPerm.isEmpty ? globalEditPerm : selectedEditPerm
                VStack(alignment: .leading, spacing: 3) {
                    HubMenuPicker(
                        title: hub.t("permMode"),
                        selection: Binding(get: { selectedEditPerm }, set: { editPermMode = $0 }),
                        options: hub.botPermissionModeOptions(for: effH, fallbackMode: active?.permissionMode)
                    )
                    Text(hub.t("permDesc_\(effectiveEditPerm)"))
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
            let globalCoordState = (hub.settings?.coordinatorCanApprove == true) ? hub.t("coordCanApproveOn") : hub.t("coordCanApproveOff")
            VStack(alignment: .leading, spacing: 3) {
                HubMenuPicker(
                    title: hub.t("coordCanApproveLabel"),
                    selection: editCoordCanApproveBinding,
                    options: [
                        ("", hub.t("coordCanApproveFollowGlobal", ["state": globalCoordState])),
                        ("true", hub.t("coordCanApproveOn")),
                        ("false", hub.t("coordCanApproveOff")),
                    ]
                )
                Text(hub.t("coordCanApproveBotDesc"))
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
                HubMenuPicker(title: hub.t("botProjectTarget"), selection: editProjectTargetBinding, options: projectTargetOptions)
                Text(hub.t("botProjectTargetHint"))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                    .fixedSize(horizontal: false, vertical: true)
            }
            globalJumpRow(title: hub.t("botOpenGlobalProjects"), systemImage: "arrow.triangle.branch", tab: .projects)
            if canBindDesktop {
                HubMenuPicker(title: hub.t("botDesktopTarget"), selection: editDesktopTargetBinding, options: desktopTargetOptions)
                globalJumpRow(title: hub.t("botOpenGlobalDesktop"), systemImage: "display", tab: .devices) {
                    let selfId = (hub.serverInfo?.hostId ?? hub.clusterStatus?.selfHostId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                    router.devicesSelectedHostId = selfId.isEmpty ? "self" : selfId
                    router.devicesHostSubTab = .desktop
                }
            }
            if canIsolateBrowser {
                HubMenuPicker(title: hub.t("botBrowserMode"), selection: editBrowserModeBinding, options: browserModeOptions)
            }
        }

        if hub.projectsSupported || !(active?.allowedProjects ?? []).isEmpty {
            BotAllowedProjectsSection(restrictProjects: editRestrictProjectsBinding, selectedProjectIds: editAllowedProjectsBinding, accent: accent)
        }
        if hub.vaultSupported || !editEnvRefs.isEmpty {
            VaultEnvRefsSection(selectedRefs: editEnvRefsBinding)
            Section {
                globalJumpRow(title: hub.t("botOpenGlobalVault"), systemImage: "key.horizontal", tab: .vault)
            }
        }
        BotRuntimeEnvSection(botId: botId, requiresBinsText: editRequiresBinsBinding, setupCommand: editSetupCommandBinding)
    }

    @ViewBuilder
    private var advancedDangerSections: some View {
        Section(hub.t("botSecAdvanced")) {
            LabeledContent(hub.t("statArchived"), value: hub.t("archivedCount", ["n": active?.archivedSessions ?? 0]) + ((active?.privateSessions ?? false) ? hub.t("privateTag") : ""))
            Toggle(hub.t("privateSessions"), isOn: editPrivateBinding).tint(p.sageInk)
            VStack(alignment: .leading, spacing: 3) {
                HubFormField(label: hub.t("botRecentMessages")) {
                    TextField(hub.t("botRecentMessages"), text: editRecentMessagesBinding, prompt: Text(hub.t("botRecentMessagesPh", ["n": hub.settings?.sessionContext?.recentMessages ?? 16])))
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
    private func globalJumpRow(title: String, systemImage: String, tab: SettingsTab, beforeOpen: (() -> Void)? = nil) -> some View {
        Button {
            beforeOpen?()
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
        let alreadyHydrated = draft.hydrated
        if !alreadyHydrated {
            let src = detail ?? bot
            editName = src?.name ?? botId
            editTag = src?.tag ?? ""
            editDesc = src?.description ?? ""
            editAvatar = src?.avatar ?? ""
            editColor = src?.color ?? ""
            editHarness = resolveExplicitBotHarness(src)
            editModel = (src?.modelInherited == true ? "" : (src?.model ?? "")).trimmingCharacters(in: .whitespaces)
            editModelOptions = normalizedModelOptions(src?.modelOptions)
            editSubagentHarness = (src?.subagentHarness ?? "").trimmingCharacters(in: .whitespaces)
            editSubagentModel = (src?.subagentModel ?? "").trimmingCharacters(in: .whitespaces)
            editInst = detail?.instructions ?? ""
            editPrivate = src?.privateSessions ?? false
            editDesktopTarget = src?.desktopTarget ?? ""
            editProjectTarget = src?.projectTarget ?? ""
            editBrowserMode = src?.browserMode ?? ""
            editPermMode = hub.resolveExplicitBotPermissionMode(src)
            editWorkspaceSandbox = src?.workspaceSandbox ?? false
            editCoordCanApprove = src?.coordinatorCanApprove.map { $0 ? "true" : "false" } ?? ""
            editRecentMessages = src?.sessionContext?.recentMessages.map(String.init) ?? ""
            let initialProjects = Set(src?.allowedProjects ?? [])
            editAllowedProjects = initialProjects
            editRestrictProjects = !initialProjects.isEmpty
            editEnvRefs = normalizeVaultEnvRefs(src?.envRefs ?? [])
            editRequiresBins = formatRequiredBinsCSV(src?.requiresBins ?? [])
            editSetupCommand = src?.setupCommand ?? ""
            draft.hydrated = true
        }
        router.botInfoDirty = dirty
        loading = !alreadyHydrated
        Task { _ = try? await hub.refreshDesktopTargets() }
        Task { _ = try? await hub.fetchRoutines(botId) }
        Task { _ = try? await hub.fetchPinnedArtifacts(botId) }
        Task { if hub.projectsSupported { _ = try? await hub.refreshProjects(quiet: true) } }
        Task {
            if hub.settings == nil { _ = try? await hub.loadSettings() }
            let effH = effectiveEditHarness
            if !effH.isEmpty { _ = try? await hub.loadModels(effH) }
        }
        if let d = try? await hub.botDetail(botId) {
            if alreadyHydrated && dirty {
                detail = d
            } else {
                apply(d)
            }
        }
        loading = false
    }

    private func apply(_ d: BotStatus) {
        draft.hydrated = true
        detail = d
        editName = d.name ?? botId
        editTag = d.tag ?? ""
        editDesc = d.description ?? ""
        editAvatar = d.avatar ?? ""
        editColor = d.color ?? ""
        editHarness = resolveExplicitBotHarness(d)
        editModel = (d.modelInherited == true ? "" : (d.model ?? "")).trimmingCharacters(in: .whitespaces)
        editModelOptions = normalizedModelOptions(d.modelOptions)
        editSubagentHarness = (d.subagentHarness ?? "").trimmingCharacters(in: .whitespaces)
        editSubagentModel = (d.subagentModel ?? "").trimmingCharacters(in: .whitespaces)
        editInst = d.instructions ?? ""
        editPrivate = d.privateSessions ?? false
        editDesktopTarget = d.desktopTarget ?? ""
        editProjectTarget = d.projectTarget ?? ""
        editBrowserMode = d.browserMode ?? ""
        editPermMode = hub.resolveExplicitBotPermissionMode(d)
        editWorkspaceSandbox = d.workspaceSandbox ?? false
        editCoordCanApprove = d.coordinatorCanApprove.map { $0 ? "true" : "false" } ?? ""
        editRecentMessages = d.sessionContext?.recentMessages.map(String.init) ?? ""
        let nextProjects = Set(d.allowedProjects ?? [])
        editAllowedProjects = nextProjects
        editRestrictProjects = !nextProjects.isEmpty
        editEnvRefs = normalizeVaultEnvRefs(d.envRefs ?? [])
        editRequiresBins = formatRequiredBinsCSV(d.requiresBins ?? [])
        editSetupCommand = d.setupCommand ?? ""
        let effH = effectiveEditHarness
        if !effH.isEmpty { Task { _ = try? await hub.loadModels(effH) } }
        if !editSubagentHarness.isEmpty { Task { _ = try? await hub.loadModels(editSubagentHarness) } }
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
                let cleanHarness = editHarness.trimmingCharacters(in: .whitespacesAndNewlines)
                let cleanModel = editModel.trimmingCharacters(in: .whitespaces)
                let baseModel = (active?.modelInherited == true ? "" : (active?.model ?? "")).trimmingCharacters(in: .whitespaces)
                let harnessChanged = cleanHarness != origHarness
                let modelChanged = cleanModel != baseModel
                let effH = effectiveEditHarness
                var body: [String: Any] = [
                    "name": n,
                    "tag": editTag.trimmingCharacters(in: .whitespaces),
                    "description": editDesc.trimmingCharacters(in: .whitespaces),
                    "avatar": editAvatar,
                    "color": editColor,
                    "modelOptions": effectiveModelOptions,
                    "subagentHarness": editSubagentHarness.trimmingCharacters(in: .whitespaces),
                    "subagentModel": editSubagentModel.trimmingCharacters(in: .whitespaces),
                    "instructions": editInst,
                    "privateSessions": editPrivate,
                    "permissionMode": hub.clampBotPermissionModeSelection(editPermMode, harnessId: effH),
                    "workspaceSandbox": effectiveWorkspaceSandbox
                ]
                if harnessChanged { body["harness"] = cleanHarness }
                if modelChanged || (harnessChanged && cleanModel.isEmpty) { body["model"] = cleanModel }
                if editCoordCanApprove != origCoordCanApprove {
                    if editCoordCanApprove.isEmpty {
                        body["clearCoordinatorCanApprove"] = true
                    } else {
                        body["coordinatorCanApprove"] = (editCoordCanApprove == "true")
                    }
                }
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

private struct BotInfoCompactSectionBar: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    let currentSection: BotInfoSection

    var body: some View {
        ScrollViewReader { proxy in
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 6) {
                    ForEach(BotInfoSection.allCases) { section in
                        let selected = currentSection == section
                        if selected {
                            Button {
                                router.botInfoSection = section
                            } label: {
                                Label(hub.t(section.titleKey), systemImage: section.icon)
                                    .font(AppFont.font(.secondary, weight: .semibold))
                                    .lineLimit(1)
                            }
                            .buttonStyle(.borderedProminent)
                            .tint(p.accent)
                            .hubProminentForeground()
                            .controlSize(platformControlSize)
                            .id(section)
                            .accessibilityAddTraits(.isSelected)
                            .accessibilityIdentifier("botInfo.topNav.\(section.rawValue)")
                        } else {
                            Button {
                                router.botInfoSection = section
                            } label: {
                                Label(hub.t(section.titleKey), systemImage: section.icon)
                                    .font(AppFont.font(.secondary, weight: .regular))
                                    .lineLimit(1)
                            }
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                            .id(section)
                            .accessibilityIdentifier("botInfo.topNav.\(section.rawValue)")
                        }
                    }
                }
                .padding(.horizontal, 16)
                .padding(.vertical, 8)
            }
            .onChange(of: currentSection) { _, next in
                withAnimation(.easeOut(duration: 0.16)) {
                    proxy.scrollTo(next, anchor: .center)
                }
            }
        }
    }
}

private struct BotInfoInstructionsEditorView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    let err: String
    let loading: Bool
    @Binding var text: String

    var body: some View {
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
                if !loading {
                    let lines = text.isEmpty ? 0 : text.utf8.reduce(1) { $0 + ($1 == 0x0A ? 1 : 0) }
                    Text("\(lines) L · \(text.count)")
                        .font(AppFont.font(.caption, design: .monospaced))
                        .foregroundStyle(p.mute)
                }
            }
            .padding(.horizontal, 4)

            if loading {
                VStack {
                    Spacer()
                    ProgressView().controlSize(platformProgressControlSize)
                    Spacer()
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                ZStack(alignment: .topLeading) {
                    TextEditor(text: $text)
                        .font(AppFont.font(.secondary, design: .monospaced))
                        .foregroundStyle(p.text)
                        .scrollContentBackground(.hidden)
                        .scrollIndicators(.visible)
                        .padding(12)
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                    if text.isEmpty {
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
}
