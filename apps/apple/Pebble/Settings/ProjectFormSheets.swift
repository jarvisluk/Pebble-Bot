import SwiftUI

private enum ProjectAddMode: String, Hashable {
    case local
    case remote
    case empty
}

struct ProjectAddSheet: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var onCreated: (ProjectItem) -> Void
    var onClose: () -> Void

    @State private var mode: ProjectAddMode = .local
    @State private var projectId = ""
    @State private var idEditedManually = false
    @State private var name = ""
    @State private var desc = ""
    @State private var defaultBranch = ""

    @State private var targetNodeId = "local"
    @State private var selectedWorkspaceId = ""
    @State private var localPath = ""

    @State private var upstreamUrl = ""
    @State private var upstreamCredEnv = ""
    @State private var upstreamMirrorFetch = true
    @State private var upstreamIntervalMin = "5"

    @State private var relayMode = "hub_mirror"
    @State private var relayUrl = ""
    @State private var relayCredEnv = ""
    @State private var refNamespace = ""

    @State private var autoPush = true
    @State private var autoFetch = true
    @State private var syncIntervalSec = "60"
    @State private var autoFastForward = "clean_current"
    @State private var shadowWip = false

    @State private var submitting = false
    @State private var formError = ""

    private var modeHintKey: String {
        switch mode {
        case .local: return "projectModeLocalHint"
        case .remote: return "projectModeRemoteHint"
        case .empty: return "projectModeEmptyHint"
        }
    }

    private var submitTitleKey: String {
        mode == .local ? "projectAttachSubmit" : "projectCreateSubmit"
    }

    private var selectedNodeWorkspaces: [NodeWorkspace] {
        guard targetNodeId != "local",
              let node = hub.nodes.first(where: { $0.id == targetNodeId }) else {
            return []
        }
        return node.workspaces ?? []
    }

    private var workspacePickerOptions: [(String, String)] {
        var opts: [(String, String)] = [("", hub.t("projectWorkspaceCustom"))]
        for ws in selectedNodeWorkspaces {
            let label = ws.name.isEmpty ? ws.path : "\(ws.name) (\(ws.path))"
            opts.append((ws.id, label))
        }
        return opts
    }

    var body: some View {
        HubSheetScaffold(
            title: hub.t("projectAdd"),
            closeTitle: hub.t("cancel"),
            onClose: onClose,
            actionTitle: hub.t(submitTitleKey),
            actionDisabled: submitting,
            loading: submitting,
            onAction: { Task { await submit() } }
        ) {
            Form {
                if !formError.isEmpty {
                    Section {
                        StatusText(text: formError)
                    }
                }

                Section {
                    HubSegmentedPicker(
                        selection: $mode,
                        options: [
                            (.local, hub.t("projectModeLocal")),
                            (.remote, hub.t("projectModeRemote")),
                            (.empty, hub.t("projectModeEmpty")),
                        ]
                    )
                    .hubChromelessFormRow()
                } footer: {
                    Text(hub.t(modeHintKey))
                }

                if mode == .local {
                    Section {
                        HubMenuPicker(
                            title: hub.t("projectTargetNodeLabel"),
                            selection: $targetNodeId,
                            options: ProjectUI.nodePickerOptions(hub: hub)
                        )
                        if !selectedNodeWorkspaces.isEmpty {
                            HubMenuPicker(
                                title: hub.t("projectWorkspaceLabel"),
                                selection: $selectedWorkspaceId,
                                options: workspacePickerOptions
                            )
                        }
                        HubFormField(label: hub.t("projectLocalPathLabel")) {
                            TextField(hub.t("projectLocalPathPh"), text: $localPath)
                                .monoInput()
                        }
                    }
                }

                Section {
                    HubFormField(label: hub.t("projectIdLabel")) {
                        TextField(hub.t("projectIdPh"), text: Binding(
                            get: { projectId },
                            set: {
                                projectId = $0
                                idEditedManually = !$0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                            }
                        ))
                        .monoInput()
                    }
                    HubFormField(label: hub.t("projectNameLabel")) {
                        TextField(hub.t("projectNamePh"), text: $name)
                    }
                    HubFormField(label: hub.t("projectDescLabel")) {
                        TextField(hub.t("projectDescPh"), text: $desc)
                    }
                    HubFormField(label: hub.t("projectDefaultBranchLabel")) {
                        TextField(hub.t("projectDefaultBranchPh"), text: $defaultBranch)
                            .monoInput()
                    }
                } footer: {
                    Text(hub.t("projectIdHint"))
                }

                Section {
                    HubFormField(label: hub.t("projectUpstreamUrlLabel")) {
                        TextField(hub.t("projectUpstreamUrlPh"), text: $upstreamUrl)
                            .monoInput()
                            .urlKeyboard()
                    }
                    HubFormField(label: hub.t("projectUpstreamCredEnvLabel")) {
                        TextField(hub.t("projectUpstreamCredEnvPh"), text: $upstreamCredEnv)
                            .monoInput()
                    }
                    Toggle(hub.t("projectUpstreamMirrorToggle"), isOn: $upstreamMirrorFetch)
                        .tint(p.sageInk)
                    HubInlineField(label: hub.t("projectUpstreamIntervalLabel")) {
                        TextField(hub.t("projectUpstreamIntervalPh"), text: $upstreamIntervalMin)
                            .monoInput()
                            .numberPadKeyboard()
                    }
                } header: {
                    Text(hub.t("projectUpstreamSection"))
                } footer: {
                    Text("\(hub.t("projectUpstreamUrlHint")) \(hub.t("projectCredEnvHint"))")
                }

                Section {
                    HubSegmentedPicker(
                        selection: $relayMode,
                        options: [
                            ("hub_mirror", hub.t("projectRelay_hub_mirror")),
                            ("external", hub.t("projectRelay_external")),
                        ]
                    )
                    if relayMode == "external" {
                        HubFormField(label: hub.t("projectRelayUrlLabel")) {
                            TextField(hub.t("projectRelayUrlPh"), text: $relayUrl)
                                .monoInput()
                                .urlKeyboard()
                        }
                        HubFormField(label: hub.t("projectRelayCredEnvLabel")) {
                            TextField(hub.t("projectRelayCredEnvPh"), text: $relayCredEnv)
                                .monoInput()
                        }
                    }
                    HubFormField(label: hub.t("projectRefNamespaceLabel")) {
                        TextField(hub.t("projectRefNamespacePh"), text: $refNamespace)
                            .monoInput()
                    }
                } header: {
                    Text(hub.t("projectRelaySection"))
                } footer: {
                    Text("\(hub.t(relayMode == "external" ? "projectRelayExternalHint" : "projectRelayHubHint")) \(hub.t("projectRefNamespaceHint"))")
                }

                Section {
                    Toggle(hub.t("projectAutoPushToggle"), isOn: $autoPush)
                        .tint(p.sageInk)
                    Toggle(hub.t("projectAutoFetchToggle"), isOn: $autoFetch)
                        .tint(p.sageInk)
                    HubInlineField(label: hub.t("projectSyncIntervalLabel")) {
                        TextField(hub.t("projectSyncIntervalPh"), text: $syncIntervalSec)
                            .monoInput()
                            .numberPadKeyboard()
                    }
                    HubMenuPicker(
                        title: hub.t("projectAutoFFLabel"),
                        selection: $autoFastForward,
                        options: [
                            ("off", hub.t("projectAutoFF_off")),
                            ("non_current", hub.t("projectAutoFF_non_current")),
                            ("clean_current", hub.t("projectAutoFF_clean_current")),
                        ]
                    )
                    Toggle(hub.t("projectShadowWipToggle"), isOn: $shadowWip)
                        .tint(p.sageInk)
                } header: {
                    Text(hub.t("projectSyncSection"))
                } footer: {
                    Text("\(hub.t("projectAutoFFHint")) \(hub.t("projectShadowWipHint"))")
                }
            }
            .hubForm()
        }
        .onChange(of: targetNodeId) { _, _ in
            selectedWorkspaceId = ""
        }
        .onChange(of: selectedWorkspaceId) { _, wsId in
            guard let ws = selectedNodeWorkspaces.first(where: { $0.id == wsId }) else { return }
            localPath = ws.path
            if name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty, !ws.name.isEmpty {
                name = ws.name
            }
            if defaultBranch.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty, let br = ws.defaultBranch, !br.isEmpty {
                defaultBranch = br
            }
            if !idEditedManually {
                projectId = slugifyProjectID(ws.name.isEmpty ? ws.path : ws.name)
            }
        }
        .onChange(of: name) { _, newName in
            guard !idEditedManually else { return }
            let slug = slugifyProjectID(newName)
            if !slug.isEmpty { projectId = slug }
        }
        .onChange(of: localPath) { _, newPath in
            guard mode == .local, !idEditedManually, name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return }
            let slug = slugifyProjectID(newPath)
            if !slug.isEmpty { projectId = slug }
        }
        .onChange(of: upstreamUrl) { _, newURL in
            guard mode == .remote, !idEditedManually, name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return }
            let slug = slugifyProjectID(newURL)
            if !slug.isEmpty { projectId = slug }
        }
    }

    private func submit() async {
        formError = ""
        let trimmedId = projectId.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedId.isEmpty else {
            formError = hub.t("projectIdRequired")
            return
        }

        let trimmedPath = localPath.trimmingCharacters(in: .whitespacesAndNewlines)
        if mode == .local && trimmedPath.isEmpty {
            formError = hub.t("projectPathRequired")
            return
        }

        let trimmedUpstream = upstreamUrl.trimmingCharacters(in: .whitespacesAndNewlines)
        if mode == .remote && trimmedUpstream.isEmpty {
            formError = hub.t("projectUpstreamRequired")
            return
        }

        let trimmedRelayUrl = relayUrl.trimmingCharacters(in: .whitespacesAndNewlines)
        if relayMode == "external" && trimmedRelayUrl.isEmpty {
            formError = hub.t("projectRelayUrlRequired")
            return
        }

        let syncSecStr = syncIntervalSec.trimmingCharacters(in: .whitespacesAndNewlines)
        let parsedSyncSec: Int
        if syncSecStr.isEmpty {
            parsedSyncSec = 60
        } else if let v = Int(syncSecStr), v > 0 {
            parsedSyncSec = v
        } else {
            formError = hub.t("projectIntervalInvalid")
            return
        }

        var upstreamObj: ProjectUpstream? = nil
        if !trimmedUpstream.isEmpty {
            let upMinStr = upstreamIntervalMin.trimmingCharacters(in: .whitespacesAndNewlines)
            let parsedUpMin: Int
            if upMinStr.isEmpty {
                parsedUpMin = 5
            } else if let v = Int(upMinStr), v > 0 {
                parsedUpMin = v
            } else {
                formError = hub.t("projectIntervalInvalid")
                return
            }
            let upCred = upstreamCredEnv.trimmingCharacters(in: .whitespacesAndNewlines)
            upstreamObj = ProjectUpstream(
                url: trimmedUpstream,
                mirrorFetch: upstreamMirrorFetch,
                intervalSec: parsedUpMin * 60,
                credEnvVar: upCred.isEmpty ? nil : upCred
            )
        }

        let trimmedNs = refNamespace.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedRelayCred = relayCredEnv.trimmingCharacters(in: .whitespacesAndNewlines)
        let relayObj = ProjectRelay(
            mode: relayMode,
            url: relayMode == "external" ? trimmedRelayUrl : nil,
            refNamespace: trimmedNs.isEmpty ? "refs/nodes" : trimmedNs,
            credEnvVar: (relayMode == "external" && !trimmedRelayCred.isEmpty) ? trimmedRelayCred : nil
        )

        let syncObj = ProjectSyncPolicy(
            autoPush: autoPush,
            autoFetch: autoFetch,
            intervalSec: parsedSyncSec,
            shadowWip: shadowWip,
            autoFastForward: autoFastForward
        )

        let mountObj: ProjectInitialMount? = mode == .local
            ? ProjectInitialMount(
                nodeId: targetNodeId,
                workspaceId: selectedWorkspaceId.isEmpty ? nil : selectedWorkspaceId,
                path: trimmedPath
            )
            : nil

        let trimmedName = name.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedDesc = desc.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedBranch = defaultBranch.trimmingCharacters(in: .whitespacesAndNewlines)

        let req = ProjectCreateRequest(
            id: trimmedId,
            name: trimmedName.isEmpty ? nil : trimmedName,
            description: trimmedDesc.isEmpty ? nil : trimmedDesc,
            defaultBranch: trimmedBranch.isEmpty ? nil : trimmedBranch,
            relay: relayObj,
            upstream: upstreamObj,
            sync: syncObj,
            initialMount: mountObj
        )

        submitting = true
        defer { submitting = false }
        do {
            let created = try await hub.createProject(req)
            onCreated(created)
        } catch {
            formError = hub.projectErrorMessage(error)
        }
    }
}

struct ProjectEditSheet: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var item: ProjectItem
    var onSaved: (ProjectItem) -> Void
    var onClose: () -> Void

    @State private var name: String
    @State private var desc: String
    @State private var defaultBranch: String

    @State private var upstreamUrl: String
    @State private var upstreamCredEnv: String
    @State private var upstreamMirrorFetch: Bool
    @State private var upstreamIntervalMin: String

    @State private var relayMode: String
    @State private var relayUrl: String
    @State private var relayCredEnv: String
    @State private var refNamespace: String

    @State private var autoPush: Bool
    @State private var autoFetch: Bool
    @State private var syncIntervalSec: String
    @State private var autoFastForward: String
    @State private var shadowWip: Bool

    @State private var submitting = false
    @State private var formError = ""

    init(item: ProjectItem, onSaved: @escaping (ProjectItem) -> Void, onClose: @escaping () -> Void) {
        self.item = item
        self.onSaved = onSaved
        self.onClose = onClose
        let cfg = item.config
        let relay = cfg.effectiveRelay
        let sync = cfg.effectiveSync
        _name = State(initialValue: cfg.name ?? "")
        _desc = State(initialValue: cfg.description ?? "")
        _defaultBranch = State(initialValue: cfg.defaultBranch ?? "")
        _upstreamUrl = State(initialValue: cfg.upstream?.url ?? "")
        _upstreamCredEnv = State(initialValue: cfg.upstream?.credEnvVar ?? "")
        _upstreamMirrorFetch = State(initialValue: cfg.upstream?.mirrorFetch ?? true)
        let upMin = max(1, (cfg.upstream?.effectiveIntervalSec ?? 300) / 60)
        _upstreamIntervalMin = State(initialValue: "\(upMin)")
        _relayMode = State(initialValue: relay.effectiveMode)
        _relayUrl = State(initialValue: relay.url ?? "")
        _relayCredEnv = State(initialValue: relay.credEnvVar ?? "")
        _refNamespace = State(initialValue: relay.effectiveRefNamespace)
        _autoPush = State(initialValue: sync.isAutoPush)
        _autoFetch = State(initialValue: sync.isAutoFetch)
        _syncIntervalSec = State(initialValue: "\(sync.effectiveIntervalSec)")
        _autoFastForward = State(initialValue: sync.effectiveAutoFastForward)
        _shadowWip = State(initialValue: sync.isShadowWip)
    }

    var body: some View {
        HubSheetScaffold(
            title: hub.t("projectEditTitle"),
            closeTitle: hub.t("cancel"),
            onClose: onClose,
            actionTitle: hub.t("projectSaveSubmit"),
            actionDisabled: submitting,
            loading: submitting,
            onAction: { Task { await submit() } }
        ) {
            Form {
                if !formError.isEmpty {
                    Section { StatusText(text: formError) }
                }

                Section {
                    LabeledContent(hub.t("projectIdLabel")) {
                        Text(item.config.id)
                            .font(AppFont.font(.secondary, design: .monospaced))
                            .foregroundStyle(p.mute)
                    }
                    HubFormField(label: hub.t("projectNameLabel")) {
                        TextField(hub.t("projectNamePh"), text: $name)
                    }
                    HubFormField(label: hub.t("projectDescLabel")) {
                        TextField(hub.t("projectDescPh"), text: $desc)
                    }
                    HubFormField(label: hub.t("projectDefaultBranchLabel")) {
                        TextField(hub.t("projectDefaultBranchPh"), text: $defaultBranch)
                            .monoInput()
                    }
                }

                Section {
                    HubFormField(label: hub.t("projectUpstreamUrlLabel")) {
                        TextField(hub.t("projectUpstreamUrlPh"), text: $upstreamUrl)
                            .monoInput()
                            .urlKeyboard()
                    }
                    HubFormField(label: hub.t("projectUpstreamCredEnvLabel")) {
                        TextField(hub.t("projectUpstreamCredEnvPh"), text: $upstreamCredEnv)
                            .monoInput()
                    }
                    Toggle(hub.t("projectUpstreamMirrorToggle"), isOn: $upstreamMirrorFetch)
                        .tint(p.sageInk)
                    HubInlineField(label: hub.t("projectUpstreamIntervalLabel")) {
                        TextField(hub.t("projectUpstreamIntervalPh"), text: $upstreamIntervalMin)
                            .monoInput()
                            .numberPadKeyboard()
                    }
                } header: {
                    Text(hub.t("projectUpstreamSection"))
                } footer: {
                    Text("\(hub.t("projectUpstreamUrlHint")) \(hub.t("projectCredEnvHint"))")
                }

                Section {
                    HubSegmentedPicker(
                        selection: $relayMode,
                        options: [
                            ("hub_mirror", hub.t("projectRelay_hub_mirror")),
                            ("external", hub.t("projectRelay_external")),
                        ]
                    )
                    if relayMode == "external" {
                        HubFormField(label: hub.t("projectRelayUrlLabel")) {
                            TextField(hub.t("projectRelayUrlPh"), text: $relayUrl)
                                .monoInput()
                                .urlKeyboard()
                        }
                        HubFormField(label: hub.t("projectRelayCredEnvLabel")) {
                            TextField(hub.t("projectRelayCredEnvPh"), text: $relayCredEnv)
                                .monoInput()
                        }
                    }
                    HubFormField(label: hub.t("projectRefNamespaceLabel")) {
                        TextField(hub.t("projectRefNamespacePh"), text: $refNamespace)
                            .monoInput()
                    }
                } header: {
                    Text(hub.t("projectRelaySection"))
                } footer: {
                    Text("\(hub.t(relayMode == "external" ? "projectRelayExternalHint" : "projectRelayHubHint")) \(hub.t("projectRefNamespaceHint"))")
                }

                Section {
                    Toggle(hub.t("projectAutoPushToggle"), isOn: $autoPush)
                        .tint(p.sageInk)
                    Toggle(hub.t("projectAutoFetchToggle"), isOn: $autoFetch)
                        .tint(p.sageInk)
                    HubInlineField(label: hub.t("projectSyncIntervalLabel")) {
                        TextField(hub.t("projectSyncIntervalPh"), text: $syncIntervalSec)
                            .monoInput()
                            .numberPadKeyboard()
                    }
                    HubMenuPicker(
                        title: hub.t("projectAutoFFLabel"),
                        selection: $autoFastForward,
                        options: [
                            ("off", hub.t("projectAutoFF_off")),
                            ("non_current", hub.t("projectAutoFF_non_current")),
                            ("clean_current", hub.t("projectAutoFF_clean_current")),
                        ]
                    )
                    Toggle(hub.t("projectShadowWipToggle"), isOn: $shadowWip)
                        .tint(p.sageInk)
                } header: {
                    Text(hub.t("projectSyncSection"))
                } footer: {
                    Text("\(hub.t("projectAutoFFHint")) \(hub.t("projectShadowWipHint"))")
                }
            }
            .hubForm()
        }
    }

    private func submit() async {
        formError = ""
        let trimmedRelayUrl = relayUrl.trimmingCharacters(in: .whitespacesAndNewlines)
        if relayMode == "external" && trimmedRelayUrl.isEmpty {
            formError = hub.t("projectRelayUrlRequired")
            return
        }

        let syncSecStr = syncIntervalSec.trimmingCharacters(in: .whitespacesAndNewlines)
        let parsedSyncSec: Int
        if syncSecStr.isEmpty {
            parsedSyncSec = 60
        } else if let v = Int(syncSecStr), v > 0 {
            parsedSyncSec = v
        } else {
            formError = hub.t("projectIntervalInvalid")
            return
        }

        let trimmedUpstream = upstreamUrl.trimmingCharacters(in: .whitespacesAndNewlines)
        let upstreamObj: ProjectUpstream
        if trimmedUpstream.isEmpty {
            upstreamObj = ProjectUpstream(url: "", mirrorFetch: false, intervalSec: nil, credEnvVar: nil)
        } else {
            let upMinStr = upstreamIntervalMin.trimmingCharacters(in: .whitespacesAndNewlines)
            let parsedUpMin: Int
            if upMinStr.isEmpty {
                parsedUpMin = 5
            } else if let v = Int(upMinStr), v > 0 {
                parsedUpMin = v
            } else {
                formError = hub.t("projectIntervalInvalid")
                return
            }
            let upCred = upstreamCredEnv.trimmingCharacters(in: .whitespacesAndNewlines)
            upstreamObj = ProjectUpstream(
                url: trimmedUpstream,
                mirrorFetch: upstreamMirrorFetch,
                intervalSec: parsedUpMin * 60,
                credEnvVar: upCred.isEmpty ? nil : upCred
            )
        }

        let trimmedNs = refNamespace.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedRelayCred = relayCredEnv.trimmingCharacters(in: .whitespacesAndNewlines)
        let relayObj = ProjectRelay(
            mode: relayMode,
            url: relayMode == "external" ? trimmedRelayUrl : "",
            refNamespace: trimmedNs.isEmpty ? "refs/nodes" : trimmedNs,
            credEnvVar: relayMode == "external" ? trimmedRelayCred : ""
        )

        let syncObj = ProjectSyncPolicy(
            autoPush: autoPush,
            autoFetch: autoFetch,
            intervalSec: parsedSyncSec,
            shadowWip: shadowWip,
            autoFastForward: autoFastForward
        )

        let req = ProjectUpdateRequest(
            name: name.trimmingCharacters(in: .whitespacesAndNewlines),
            description: desc.trimmingCharacters(in: .whitespacesAndNewlines),
            defaultBranch: defaultBranch.trimmingCharacters(in: .whitespacesAndNewlines),
            relay: relayObj,
            upstream: upstreamObj,
            sync: syncObj
        )

        submitting = true
        defer { submitting = false }
        do {
            let updated = try await hub.updateProject(id: item.id, req)
            onSaved(updated)
        } catch {
            formError = hub.projectErrorMessage(error)
        }
    }
}

struct ProjectAttachSheet: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var item: ProjectItem
    var onAttached: (ProjectItem) -> Void
    var onClose: () -> Void

    @State private var targetNodeId = "local"
    @State private var selectedWorkspaceId = ""
    @State private var localPath = ""
    @State private var syncEnabled = true
    @State private var submitting = false
    @State private var formError = ""

    private var selectedNodeWorkspaces: [NodeWorkspace] {
        guard targetNodeId != "local",
              let node = hub.nodes.first(where: { $0.id == targetNodeId }) else {
            return []
        }
        return node.workspaces ?? []
    }

    private var workspacePickerOptions: [(String, String)] {
        var opts: [(String, String)] = [("", hub.t("projectWorkspaceCustom"))]
        for ws in selectedNodeWorkspaces {
            let label = ws.name.isEmpty ? ws.path : "\(ws.name) (\(ws.path))"
            opts.append((ws.id, label))
        }
        return opts
    }

    var body: some View {
        HubSheetScaffold(
            title: hub.t("projectAttachNode"),
            closeTitle: hub.t("cancel"),
            onClose: onClose,
            actionTitle: hub.t("projectAttachBtn"),
            actionDisabled: submitting,
            loading: submitting,
            onAction: { Task { await submit() } }
        ) {
            Form {
                if !formError.isEmpty {
                    Section { StatusText(text: formError) }
                }

                Section {
                    Text(hub.t("projectAttachDesc", ["name": item.config.displayName]))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.text2)
                        .fixedSize(horizontal: false, vertical: true)
                }

                Section {
                    HubMenuPicker(
                        title: hub.t("projectTargetNodeLabel"),
                        selection: $targetNodeId,
                        options: ProjectUI.nodePickerOptions(hub: hub)
                    )
                    if !selectedNodeWorkspaces.isEmpty {
                        HubMenuPicker(
                            title: hub.t("projectWorkspaceLabel"),
                            selection: $selectedWorkspaceId,
                            options: workspacePickerOptions
                        )
                    }
                    HubFormField(label: hub.t("projectLocalPathLabel")) {
                        TextField(hub.t("projectLocalPathPh"), text: $localPath)
                            .monoInput()
                    }
                    Toggle(hub.t("projectAttachSyncEnabled"), isOn: $syncEnabled)
                        .tint(p.sageInk)
                }
            }
            .hubForm()
        }
        .onChange(of: targetNodeId) { _, _ in
            selectedWorkspaceId = ""
        }
        .onChange(of: selectedWorkspaceId) { _, wsId in
            if let ws = selectedNodeWorkspaces.first(where: { $0.id == wsId }) {
                localPath = ws.path
            }
        }
    }

    private func submit() async {
        formError = ""
        let trimmedPath = localPath.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedPath.isEmpty else {
            formError = hub.t("projectPathRequired")
            return
        }
        submitting = true
        defer { submitting = false }
        do {
            let req = ProjectAttachRequest(
                nodeId: targetNodeId,
                workspaceId: selectedWorkspaceId.isEmpty ? nil : selectedWorkspaceId,
                path: trimmedPath,
                syncEnabled: syncEnabled,
                autoFastForward: nil,
                shadowWip: nil
            )
            let updated = try await hub.attachProject(id: item.id, req)
            onAttached(updated)
        } catch {
            formError = hub.projectErrorMessage(error)
        }
    }
}

struct ProjectCheckoutSheet: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var item: ProjectItem
    var status: ProjectStatus?
    var onCheckedOut: (String) -> Void
    var onClose: () -> Void

    @State private var targetNodeId = "local"
    @State private var targetDir = ""
    @State private var fromRef = ""
    @State private var branch = ""
    @State private var allowUpstream = true
    @State private var registerWorkspace = true
    @State private var submitting = false
    @State private var formError = ""

    private var availableRefs: [(String, String)] {
        let refs = status?.inspectableRefs ?? []
        return [("", hub.t("projectCheckoutRefPh"))] + refs.map { ($0.ref, $0.label) }
    }

    var body: some View {
        HubSheetScaffold(
            title: hub.t("projectCheckoutNode"),
            closeTitle: hub.t("cancel"),
            onClose: onClose,
            actionTitle: hub.t("projectCheckoutBtn"),
            actionDisabled: submitting,
            loading: submitting,
            onAction: { Task { await submit() } }
        ) {
            Form {
                if !formError.isEmpty {
                    Section { StatusText(text: formError) }
                }

                Section {
                    Text(hub.t("projectCheckoutDesc", ["name": item.config.displayName]))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.text2)
                        .fixedSize(horizontal: false, vertical: true)
                }

                Section {
                    HubMenuPicker(
                        title: hub.t("projectTargetNodeLabel"),
                        selection: $targetNodeId,
                        options: ProjectUI.nodePickerOptions(hub: hub)
                    )
                    HubFormField(label: hub.t("projectCheckoutTargetPathLabel")) {
                        TextField(hub.t("projectCheckoutTargetPathPh"), text: $targetDir)
                            .monoInput()
                    }
                    if availableRefs.count > 1 {
                        HubMenuPicker(
                            title: hub.t("projectCheckoutRefLabel"),
                            selection: $fromRef,
                            options: availableRefs
                        )
                    }
                    HubFormField(label: availableRefs.count > 1 ? hub.t("projectCheckoutRefPh") : hub.t("projectCheckoutRefLabel")) {
                        TextField(hub.t("projectCheckoutRefPh"), text: $fromRef)
                            .monoInput()
                    }
                    HubFormField(label: hub.t("projectCheckoutBranchLabel")) {
                        TextField(hub.t("projectCheckoutBranchPh"), text: $branch)
                            .monoInput()
                    }
                    Toggle(hub.t("projectCheckoutAllowUpstream"), isOn: $allowUpstream)
                        .tint(p.sageInk)
                    Toggle(hub.t("projectCheckoutRegisterWorkspace"), isOn: $registerWorkspace)
                        .tint(p.sageInk)
                }
            }
            .hubForm()
        }
    }

    private func submit() async {
        formError = ""
        let trimmedDir = targetDir.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedDir.isEmpty else {
            formError = hub.t("projectPathRequired")
            return
        }
        let trimmedRef = fromRef.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedBranch = branch.trimmingCharacters(in: .whitespacesAndNewlines)

        submitting = true
        defer { submitting = false }
        do {
            let req = ProjectCheckoutRequest(
                nodeId: targetNodeId,
                targetDir: trimmedDir,
                workspaceName: item.config.displayName,
                fromRef: trimmedRef.isEmpty ? nil : trimmedRef,
                branch: trimmedBranch.isEmpty ? nil : trimmedBranch,
                allowUpstream: allowUpstream,
                registerWorkspace: registerWorkspace
            )
            _ = try await hub.checkoutProject(id: item.id, req)
            onCheckedOut(ProjectUI.nodeDisplayName(targetNodeId, hub: hub))
        } catch {
            formError = hub.projectErrorMessage(error)
        }
    }
}

struct ProjectRemoveSheet: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var item: ProjectItem
    var onRemoved: () -> Void
    var onClose: () -> Void

    @State private var deleteMirror = false
    @State private var removing = false
    @State private var formError = ""

    var body: some View {
        HubSheetScaffold(
            title: hub.t("projectRemoveTitle", ["name": item.config.displayName]),
            closeTitle: hub.t("cancel"),
            onClose: { if !removing { onClose() } },
            actionTitle: hub.t("projectRemove"),
            actionRole: .destructive,
            actionDisabled: removing,
            loading: removing,
            onAction: { Task { await confirmRemove() } }
        ) {
            Form {
                if !formError.isEmpty {
                    Section { StatusText(text: formError) }
                }

                Section {
                    Text(hub.t("projectRemoveDesc"))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.text2)
                        .fixedSize(horizontal: false, vertical: true)
                    Toggle(hub.t("projectRemoveDeleteMirror"), isOn: $deleteMirror)
                        .tint(p.sageInk)
                }
            }
            .hubForm()
        }
    }

    private func confirmRemove() async {
        formError = ""
        removing = true
        defer { removing = false }
        do {
            try await hub.deleteProject(id: item.id, deleteMirror: deleteMirror)
            onRemoved()
        } catch {
            formError = hub.projectErrorMessage(error)
        }
    }
}
