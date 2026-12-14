import SwiftUI

struct BotInfoSheet: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    var botId: String

    @State private var detail: BotStatus?
    @State private var loading = false
    @State private var techOpen = false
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
    @State private var saving = false
    @State private var err = ""
    @State private var confirm: ConfirmItem?
    @State private var showUnsavedAlert = false
    @State private var saveFeedback = 0

    private var index: Int { hub.bots.firstIndex { $0.id == botId } ?? -1 }
    private var bot: BotStatus? { index >= 0 ? hub.bots[index] : nil }
    private var active: BotStatus? { detail ?? bot }

    private var canBindDesktop: Bool { hub.supports("bot.desktop_binding") }
    private var canIsolateBrowser: Bool { hub.supports("bot.browser_isolation") }

    private var harnessOptions: [(String, String)] {
        installedHarnessList(from: hub).map { ($0.id, $0.title) }
    }

    private var effectiveDefaultRawModel: String {
        let per = (hub.settings?.defaultModels?[editHarness] ?? "").trimmingCharacters(in: .whitespaces)
        return per.isEmpty
            ? resolveDefaultModel((hub.settings?.defaultModel ?? "").trimmingCharacters(in: .whitespaces), editHarness, defaultHarness: hub.settings?.defaultHarness ?? "")
            : per
    }

    private var effectiveAllowedProjects: [String] {
        editRestrictProjects ? editAllowedProjects.sorted() : []
    }

    private var originalAllowedProjects: [String] {
        Set(active?.allowedProjects ?? []).sorted()
    }

    private var editHarnessSupportsSandbox: Bool {
        guard let info = hub.harnessInfo(editHarness) else {
            return active?.workspaceSandbox == true && editHarness == (active?.harness ?? "")
        }
        return info.supportsNativeSandbox
    }

    private var effectiveWorkspaceSandbox: Bool {
        editHarnessSupportsSandbox && editWorkspaceSandbox
    }

    private var dirty: Bool {
        guard let a = active else { return false }
        let activePerm = hub.clampPermissionMode(a.permissionMode, harnessId: a.harness)
        let currentEditPerm = hub.clampPermissionMode(editPermMode, harnessId: editHarness)
        let baseModel = (a.modelInherited == true ? "" : (a.model ?? "")).trimmingCharacters(in: .whitespaces)
        let baseRecentMessages = a.sessionContext?.recentMessages.map(String.init) ?? ""
        return editName != (a.name ?? botId) || editTag != (a.tag ?? "") || editDesc != (a.description ?? "")
            || editAvatar != (a.avatar ?? "") || editColor != (a.color ?? "")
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
            || editInst != (detail?.instructions ?? "")
    }

    private var desktopTargetOptions: [(String, String)] {
        let localLabel = hub.desktopTargets
            .first(where: { $0.id == "local" })
            .map { hub.desktopTargetDisplayName($0) }
            ?? hub.t("localDesktopName")
        var opts: [(String, String)] = [
            ("", hub.t("deskBindDefault")),
            ("local", localLabel),
        ]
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
        var opts: [(String, String)] = [
            ("", hub.t("botProjectTargetNone")),
        ]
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
        [
            ("", hub.t("browserModeAuto")),
            ("isolated", hub.t("browserModeIsolated")),
            ("attach", hub.t("browserModeAttach")),
        ]
    }

    var body: some View {
        let pal = p.bot(botId, index, custom: editColor.isEmpty ? active?.color : editColor)
        let formContent = Form {
            Group {
                if !err.isEmpty { Section { StatusText(text: err) } }
                Section {
                    HStack(spacing: 14) {
                        BotAvatar(id: botId, size: 64, index: index, avatar: editAvatar, color: editColor, interactive: true)
                        VStack(alignment: .leading, spacing: 4) {
                            TextField(hub.t("botName"), text: $editName, prompt: Text(hub.t("botNamePh")))
                                .frame(minHeight: platformIsTouch ? platformMinHitTarget : 0)
                                .font(AppFont.font(.body, weight: .semibold))
                            Text("@\(botId)").font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(.secondary)
                        }
                    }
                    HubFormField(label: hub.t("botTag")) {
                        TextField(
                            hub.t("botTag"),
                            text: Binding(get: { editTag }, set: { editTag = clampBotTagInput($0) }),
                            prompt: Text(hub.t("botTagPh"))
                        )
                    }
                    TextField(hub.t("descOptional"), text: $editDesc, prompt: Text(hub.t("descPh")), axis: .vertical)
                        .lineLimit(1...6)
                        .frame(minHeight: platformIsTouch ? platformMinHitTarget : 0)
                    DisclosureGroup(hub.t("appearance"), isExpanded: $appearOpen) {
                        BotAppearancePicker(botId: botId, index: index, avatar: $editAvatar, color: $editColor, accent: pal.accent)
                    }
                    LabeledContent(hub.t("statTurns"), value: "\(active?.session?.turnCount ?? 0)")
                    LabeledContent(hub.t("statCost"), value: String(format: "$%.4f", active?.session?.totalCostUsd ?? 0))
                    if let session = active?.session,
                       let fillState = computeContextFillState(
                           session: session,
                           fallbackWindowTokens: hub.effectiveContextWindowTokens(for: botId, override: active?.sessionContext)
                       ) {
                        VStack(alignment: .leading, spacing: 6) {
                            LabeledContent(hub.t("ctxCurrentContext")) {
                                ContextFillBadgeView(
                                    session: session,
                                    botId: botId,
                                    sessionContextOverride: active?.sessionContext,
                                    compactMode: false
                                )
                            }
                            ContextFillBarView(state: fillState)
                        }
                    }
                }

                BotMemorySectionView(botId: botId, accent: pal.accent, error: $err, confirm: $confirm)

                if hub.projectsSupported || !(active?.allowedProjects ?? []).isEmpty {
                    BotAllowedProjectsSection(
                        restrictProjects: $editRestrictProjects,
                        selectedProjectIds: $editAllowedProjects,
                        accent: pal.accent
                    )
                }

                Section {
                    DisclosureGroup(hub.t("techDetails"), isExpanded: $techOpen) {
                        VStack(alignment: .leading, spacing: 10) {
                            HubMenuPicker(
                                title: hub.t("statHarness"),
                                selection: Binding(
                                    get: { editHarness },
                                    set: { next in
                                        guard next != editHarness else { return }
                                        editHarness = next
                                        editModel = ""
                                        editPermMode = hub.clampPermissionMode(editPermMode, harnessId: next)
                                        if hub.harnessInfo(next) != nil && !hub.supportsNativeSandbox(for: next) {
                                            editWorkspaceSandbox = false
                                        }
                                        Task { _ = try? await hub.loadModels(next) }
                                    }
                                ),
                                options: harnessOptions,
                                fallbackLabel: harnessLabelForSelection(editHarness, from: hub),
                                disabled: harnessOptions.isEmpty
                            )
                            Rectangle().fill(p.s2).frame(height: 0.5)
                            HubFormField(label: hub.t("statModel")) {
                                ModelFieldRow(
                                    title: hub.t("statModel"),
                                    harness: editHarness,
                                    text: $editModel,
                                    placeholder: hub.t("inheritDefaultPh"),
                                    resolvedDefaultModel: effectiveDefaultRawModel,
                                    accentColor: pal.accent,
                                    onError: { err = $0 }
                                )
                            }
                            Rectangle().fill(p.s2).frame(height: 0.5)
                            LabeledContent(hub.t("statArchived"), value: hub.t("archivedCount", ["n": active?.archivedSessions ?? 0])
                                + ((active?.privateSessions ?? false) ? hub.t("privateTag") : ""))
                            Rectangle().fill(p.s2).frame(height: 0.5)
                            LabeledContent(hub.t("workspaceDir")) {
                                Button {
                                    router.sheet = nil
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
                            Rectangle().fill(p.s2).frame(height: 0.5)
                            VStack(alignment: .leading, spacing: 3) {
                                HubMenuPicker(title: hub.t("botProjectTarget"), selection: $editProjectTarget, options: projectTargetOptions)
                                Text(hub.t("botProjectTargetHint"))
                                    .font(AppFont.font(.caption))
                                    .foregroundStyle(p.mute)
                                    .fixedSize(horizontal: false, vertical: true)
                            }
                            if canBindDesktop {
                                Rectangle().fill(p.s2).frame(height: 0.5)
                                HubMenuPicker(title: hub.t("botDesktopTarget"), selection: $editDesktopTarget, options: desktopTargetOptions)
                            }
                            if canIsolateBrowser {
                                Rectangle().fill(p.s2).frame(height: 0.5)
                                HubMenuPicker(title: hub.t("botBrowserMode"), selection: $editBrowserMode, options: browserModeOptions)
                            }
                            Rectangle().fill(p.s2).frame(height: 0.5)
                            let permModes = hub.supportedPermissionModes(for: editHarness)
                            if permModes.count <= 1 {
                                let onlyMode = permModes.first ?? "auto"
                                VStack(alignment: .leading, spacing: 3) {
                                    LabeledContent(hub.t("permMode")) {
                                        Text(hub.t("permMode_\(onlyMode)")).foregroundStyle(p.text2)
                                    }
                                    Text(hub.t("permModeUnsupported", ["mode": hub.t("permMode_\(onlyMode)")]))
                                        .font(AppFont.font(.caption))
                                        .foregroundStyle(p.mute)
                                        .fixedSize(horizontal: false, vertical: true)
                                }
                            } else {
                                let activeEditPerm = hub.clampPermissionMode(editPermMode, harnessId: editHarness)
                                VStack(alignment: .leading, spacing: 3) {
                                    HubMenuPicker(
                                        title: hub.t("permMode"),
                                        selection: Binding(
                                            get: { activeEditPerm },
                                            set: { editPermMode = $0 }
                                        ),
                                        options: permModes.map { ($0, hub.t("permMode_\($0)")) }
                                    )
                                    Text(hub.t("permDesc_\(activeEditPerm)"))
                                        .font(AppFont.font(.caption))
                                        .foregroundStyle(p.mute)
                                        .fixedSize(horizontal: false, vertical: true)
                                }
                            }
                            Rectangle().fill(p.s2).frame(height: 0.5)
                            let supportsSandbox = editHarnessSupportsSandbox
                            VStack(alignment: .leading, spacing: 3) {
                                Toggle(hub.t("botWorkspaceSandbox"), isOn: Binding(
                                    get: { supportsSandbox && editWorkspaceSandbox },
                                    set: { editWorkspaceSandbox = $0 }
                                ))
                                .tint(p.sageInk)
                                .disabled(!supportsSandbox)
                                Text(hub.t(supportsSandbox ? "botWorkspaceSandboxHint" : "botWorkspaceSandboxUnsupported"))
                                    .font(AppFont.font(.caption))
                                    .foregroundStyle(p.mute)
                                    .fixedSize(horizontal: false, vertical: true)
                            }
                            Rectangle().fill(p.s2).frame(height: 0.5)
                            Toggle(hub.t("privateSessions"), isOn: $editPrivate).tint(p.sageInk)
                            Rectangle().fill(p.s2).frame(height: 0.5)
                            VStack(alignment: .leading, spacing: 3) {
                                HubFormField(label: hub.t("botRecentMessages")) {
                                    TextField(
                                        hub.t("botRecentMessages"),
                                        text: $editRecentMessages,
                                        prompt: Text(hub.t("botRecentMessagesPh", ["n": hub.settings?.sessionContext?.recentMessages ?? 16]))
                                    )
                                    .monoInput()
                                    .numberPadKeyboard()
                                }
                                Text(hub.t("botRecentMessagesHint"))
                                    .font(AppFont.font(.caption))
                                    .foregroundStyle(p.mute)
                                    .fixedSize(horizontal: false, vertical: true)
                            }
                            Rectangle().fill(p.s2).frame(height: 0.5)
                            VStack(alignment: .leading, spacing: 6) {
                                Text("AGENTS.md").font(AppFont.font(.secondary)).foregroundStyle(.secondary)
                                if loading && detail == nil {
                                    ProgressView().controlSize(platformProgressControlSize)
                                } else {
                                    TextField(hub.t("agentsPh"), text: $editInst, axis: .vertical)
                                        .lineLimit(6...24)
                                        .frame(minHeight: platformIsTouch ? platformMinHitTarget : 0)
                                        .font(AppFont.font(.secondary, design: .monospaced))
                                }
                            }
                        }
                        .padding(.top, 6)
                    }
                }

                Section {
                    Button(hub.t("resetSessionBtn")) {
                        confirm = ConfirmItem(title: hub.t("resetSessionTitle"), message: hub.t("resetSessionDesc", ["name": bot?.displayName ?? botId])) {
                            do {
                                try await hub.resetBot(botId)
                                router.sheet = nil
                                try? await hub.loadMessages(botId)
                            } catch { err = errText(error, hub.t("resetFailed")) }
                        }
                    }
                    if hub.bots.count > 1 && !(bot?.isPrimaryBot ?? false) {
                        Button(hub.t("deleteBotBtn"), role: .destructive) {
                            confirm = ConfirmItem(title: hub.t("deleteBotTitle", ["name": bot?.displayName ?? botId]), message: hub.t("deleteBotDesc")) {
                                do {
                                    try await hub.deleteBot(botId)
                                    router.sheet = nil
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
        }
        .hubForm()

        HubSheetScaffold(
            title: hub.t("botDetails"),
            onClose: {
                if dirty && !saving {
                    showUnsavedAlert = true
                } else {
                    router.sheet = nil
                }
            },
            actionTitle: hub.t("save"),
            actionDisabled: !dirty || editName.trimmingCharacters(in: .whitespaces).isEmpty,
            loading: saving,
            onAction: { save(closeAfter: false) }
        ) {
            formContent
        }
        .interactiveDismissDisabled(dirty || saving)
        .hubClearInitialFocus()
        .sensoryFeedback(.success, trigger: saveFeedback)
        .confirmAlert($confirm)
        .alert(hub.t("unsavedTitle"), isPresented: $showUnsavedAlert) {
            Button(hub.t("saveAndLeave")) {
                save(closeAfter: true)
            }
            Button(hub.t("discardChanges"), role: .destructive) {
                router.sheet = nil
            }
            Button(hub.t("cancel"), role: .cancel) {}
        } message: {
            Text(hub.t("unsavedDesc"))
        }
        .task(id: botId) {
            await open()
        }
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
        loading = true
        Task { _ = try? await hub.refreshDesktopTargets() }
        Task {
            if hub.projectsSupported { _ = try? await hub.refreshProjects(quiet: true) }
        }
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
        if !editHarness.isEmpty {
            Task { _ = try? await hub.loadModels(editHarness) }
        }
    }

    private func save(closeAfter: Bool = false) {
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
                    if existing.hasAnyField {
                        scOverride = existing
                    } else {
                        clearSC = true
                    }
                }
            } else {
                guard let rmVal = Int(trimmedRM), rmVal >= 0, rmVal <= 100 else {
                    err = hub.t("sessionContextInvalidNumber")
                    return
                }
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
                    "workspaceSandbox": effectiveWorkspaceSandbox,
                ]
                if canBindDesktop { body["desktopTarget"] = editDesktopTarget }
                body["projectTarget"] = editProjectTarget
                if canIsolateBrowser { body["browserMode"] = editBrowserMode }
                let allowedPatch: [String]? = (effectiveAllowedProjects != originalAllowedProjects)
                    ? effectiveAllowedProjects
                    : nil
                try await hub.updateBot(
                    botId,
                    body,
                    sessionContext: scOverride,
                    clearSessionContext: clearSC,
                    allowedProjects: allowedPatch
                )
                apply(try await hub.botDetail(botId))
                saveFeedback += 1
                if closeAfter {
                    router.sheet = nil
                }
            } catch { err = errText(error, hub.t("saveFailed")) }
            saving = false
        }
    }
}
