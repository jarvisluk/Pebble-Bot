import SwiftUI

struct CreateBotView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p

    @State private var name = ""
    @State private var botId = ""
    @State private var idTouched = false
    @State private var tag = ""
    @State private var desc = ""
    @State private var avatar = ""
    @State private var color = ""
    @State private var harness = ""
    @State private var harnessTouched = false
    @State private var permMode = "auto"
    @State private var permModeTouched = false
    @State private var workspaceSandbox = false
    @State private var model = ""
    @State private var instructions = ""
    @State private var restrictProjects = false
    @State private var allowedProjectIds: Set<String> = []
    @State private var submitting = false
    @State private var err = ""
    @State private var successFeedback = 0
    @State private var errorFeedback = 0

    private var harnesses: [HarnessInfo] { installedHarnessList(from: hub) }

    private func slug(_ s: String) -> String {
        s.lowercased()
            .replacingOccurrences(of: "[^a-z0-9_-]+", with: "-", options: .regularExpression)
            .replacingOccurrences(of: "^-+|-+$", with: "", options: .regularExpression)
    }

    var body: some View {
        let per = (hub.settings?.defaultModels?[harness] ?? "").trimmingCharacters(in: .whitespaces)
        let ph = per.isEmpty ? resolveDefaultModel(hub.settings?.defaultModel ?? "", harness, defaultHarness: hub.settings?.defaultHarness ?? "") : per
        let form = Form {
            if !err.isEmpty { Section { StatusText(text: err) } }
            Section {
                HubFormField(label: hub.t("botName")) {
                    TextField(hub.t("botName"), text: Binding(get: { name }, set: {
                        name = $0
                        if !idTouched { botId = slug($0) }
                    }), prompt: Text(hub.t("botNameExamplePh")))
                }
                HubFormField(label: hub.t("botIdLabel")) {
                    TextField(hub.t("botIdLabel"), text: Binding(get: { botId }, set: { idTouched = true; botId = $0 }), prompt: Text(hub.t("botIdPh")))
                        .monoInput()
                }
                HubFormField(label: hub.t("botTag")) {
                    TextField(
                        hub.t("botTag"),
                        text: Binding(get: { tag }, set: { tag = clampBotTagInput($0) }),
                        prompt: Text(hub.t("botTagPh"))
                    )
                }
                HubFormField(label: hub.t("descOptional")) {
                    TextField(hub.t("descOptional"), text: $desc, prompt: Text(hub.t("botDescCreatePh")))
                }
            } header: {
                HStack {
                    Spacer()
                    BotAvatar(id: botId.isEmpty ? (name.isEmpty ? "new" : name) : botId, size: 64, avatar: avatar, color: color, interactive: true)
                    Spacer()
                }
                .padding(.top, 2)
                .padding(.bottom, 8)
            }
            Section(hub.t("appearance")) {
                BotAppearancePicker(
                    botId: botId.isEmpty ? (name.isEmpty ? "new" : name) : botId,
                    avatar: $avatar,
                    color: $color
                )
            }
            Section {
                VStack(alignment: .leading, spacing: 3) {
                    HubMenuPicker(
                        title: hub.t("harnessBackend"),
                        selection: Binding(
                            get: { harness },
                            set: { next in
                                guard next != harness else { return }
                                harness = next
                                harnessTouched = true
                                model = ""
                                if hub.harnessInfo(next) != nil && !hub.supportsNativeSandbox(for: next) {
                                    workspaceSandbox = false
                                }
                            }
                        ),
                        options: harnesses.map { ($0.id, $0.title) },
                        fallbackLabel: harnessLabelForSelection(harness, from: hub),
                        disabled: harnesses.isEmpty
                    )
                    if harnesses.isEmpty {
                        Text(hub.t("engineNoInstalled"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                    }
                }
                let supportedModes = hub.supportedPermissionModes(for: harness)
                let activePerm = hub.clampPermissionMode(permMode, harnessId: harness)
                if supportedModes.count <= 1 {
                    let onlyMode = supportedModes.first ?? "auto"
                    VStack(alignment: .leading, spacing: 3) {
                        LabeledContent(hub.t("permMode")) {
                            Text(hub.t("permMode_\(onlyMode)")).foregroundStyle(p.text2)
                        }
                        Text(hub.t("permModeUnsupported", ["mode": hub.t("permMode_\(onlyMode)")]))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                    }
                } else {
                    VStack(alignment: .leading, spacing: 3) {
                        HubMenuPicker(
                            title: hub.t("permMode"),
                            selection: Binding(
                                get: { activePerm },
                                set: { permMode = $0; permModeTouched = true }
                            ),
                            options: supportedModes.map { ($0, hub.t("permMode_\($0)")) }
                        )
                        Text(hub.t("permDesc_\(activePerm)"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                    }
                }
                let supportsSandbox = hub.supportsNativeSandbox(for: harness)
                VStack(alignment: .leading, spacing: 3) {
                    Toggle(hub.t("botWorkspaceSandbox"), isOn: Binding(
                        get: { supportsSandbox && workspaceSandbox },
                        set: { workspaceSandbox = $0 }
                    ))
                    .tint(p.accent)
                    .disabled(!supportsSandbox)
                    Text(hub.t(supportsSandbox ? "botWorkspaceSandboxHint" : "botWorkspaceSandboxUnsupported"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .fixedSize(horizontal: false, vertical: true)
                }
                HubFormField(label: hub.t("modelOptional")) {
                    ModelFieldRow(
                        title: hub.t("modelOptional"),
                        harness: harness,
                        text: $model,
                        placeholder: hub.t("inheritDefaultPh"),
                        resolvedDefaultModel: ph,
                        onError: { err = $0 }
                    )
                }
            }
            Section(hub.t("agentsCreateLbl")) {
                TextField(hub.t("agentsCreateLbl"), text: $instructions, prompt: Text(hub.t("agentsCreatePh")), axis: .vertical)
                    .lineLimit(4...16)
                    .labelsHidden()
            }
            if hub.projectsSupported {
                BotAllowedProjectsSection(
                    restrictProjects: $restrictProjects,
                    selectedProjectIds: $allowedProjectIds,
                    accent: p.accent
                )
            }
        }
        .hubForm()

        HubSheetScaffold(
            title: hub.t("newBot"),
            onClose: { router.sheet = nil },
            actionTitle: hub.t("create"),
            actionDisabled: name.trimmingCharacters(in: .whitespaces).isEmpty || botId.trimmingCharacters(in: .whitespaces).isEmpty,
            loading: submitting,
            onAction: { create() }
        ) {
            form
        }
        .sensoryFeedback(.success, trigger: successFeedback)
        .sensoryFeedback(.error, trigger: errorFeedback)
        .task {
                if hub.settings == nil { _ = try? await hub.loadSettings() }
                if !harnessTouched {
                    let preferred = hub.settings?.defaultHarness ?? ""
                    if !preferred.isEmpty && harnesses.contains(where: { $0.id == preferred }) {
                        harness = preferred
                    } else {
                        harness = harnesses.first?.id ?? ""
                    }
                }
                if !permModeTouched {
                    permMode = hub.clampPermissionMode(hub.settings?.defaultPermissionMode, harnessId: harness)
                }
            }
            .task(id: harness) {
                permMode = hub.clampPermissionMode(permMode, harnessId: harness)
                if hub.harnessInfo(harness) != nil && !hub.supportsNativeSandbox(for: harness) {
                    workspaceSandbox = false
                }
            }
    }

    private func create() {
        hubDismissKeyboard()
        err = ""
        let n = name.trimmingCharacters(in: .whitespaces)
        let id = botId.trimmingCharacters(in: .whitespaces)
        if n.isEmpty { err = hub.t("fillBotName"); errorFeedback += 1; return }
        if id.range(of: "^[a-zA-Z0-9][a-zA-Z0-9_-]*$", options: .regularExpression) == nil { err = hub.t("idInvalid"); errorFeedback += 1; return }
        guard !harness.isEmpty && harnesses.contains(where: { $0.id == harness }) else {
            err = hub.t("engineNoInstalled")
            errorFeedback += 1
            return
        }
        var body: [String: Any] = ["id": id, "name": n, "harness": harness]
        body["permissionMode"] = hub.clampPermissionMode(permMode, harnessId: harness)
        body["workspaceSandbox"] = hub.supportsNativeSandbox(for: harness) && workspaceSandbox
        let t = tag.trimmingCharacters(in: .whitespaces)
        let d = desc.trimmingCharacters(in: .whitespaces), m = model.trimmingCharacters(in: .whitespaces)
        let ins = instructions.trimmingCharacters(in: .whitespacesAndNewlines)
        if !t.isEmpty { body["tag"] = t }
        if !d.isEmpty { body["description"] = d }
        if !avatar.isEmpty { body["avatar"] = avatar }
        if !color.isEmpty { body["color"] = color }
        if !m.isEmpty { body["model"] = m }
        if !ins.isEmpty { body["instructions"] = ins }
        if restrictProjects && !allowedProjectIds.isEmpty {
            body["allowedProjects"] = allowedProjectIds.sorted()
        }
        submitting = true
        Task {
            do {
                let st = try await hub.createBot(body)
                successFeedback += 1
                router.sheet = nil
                router.openBot(st.id)
            } catch {
                err = errText(error, hub.t("createFailed"))
                errorFeedback += 1
                submitting = false
            }
        }
    }
}
