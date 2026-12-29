import SwiftUI
struct CreateBotView: View {
    @Environment(HubStore.self) private var hub; @Environment(Router.self) private var router; @Environment(\.palette) private var p; @State private var name = ""; @State private var botId = ""; @State private var idTouched = false; @State private var tag = ""; @State private var desc = ""; @State private var avatar = ""; @State private var color = ""; @State private var harness = ""; @State private var harnessTouched = false; @State private var permMode = ""; @State private var workspaceSandbox = false; @State private var model = ""; @State private var instructions = ""; @State private var restrictProjects = false; @State private var allowedProjectIds: Set<String> = []; @State private var submitting = false; @State private var err = ""; @State private var successFeedback = 0; @State private var errorFeedback = 0; private var harnesses: [HarnessInfo] { installedHarnessList(from: hub) }; private func slug(_ s: String) -> String { fastBotSlug(s) }
    var body: some View {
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
                    TextField(hub.t("botIdLabel"), text: Binding(get: { botId }, set: { idTouched = true; botId = $0 }), prompt: Text(hub.t("botIdPh"))).monoInput()
                }
                HubFormField(label: hub.t("botTag")) {
                    TextField(hub.t("botTag"), text: Binding(get: { tag }, set: { tag = clampBotTagInput($0) }), prompt: Text(hub.t("botTagPh")))
                }
                HubFormField(label: hub.t("descOptional")) { TextField(hub.t("descOptional"), text: $desc, prompt: Text(hub.t("botDescCreatePh"))) }
            } header: {
                HStack {
                    Spacer()
                    BotAvatar(id: botId.isEmpty ? (name.isEmpty ? "new" : name) : botId, size: 64, avatar: avatar, color: color, interactive: true)
                    Spacer()
                }.padding(.top, 2).padding(.bottom, 8)
            }
            Section(hub.t("appearance")) { BotAppearancePicker(botId: botId.isEmpty ? (name.isEmpty ? "new" : name) : botId, avatar: $avatar, color: $color) }
            Section {
                VStack(alignment: .leading, spacing: 3) {
                    HubFormField(label: hub.t("statModel")) {
                        HarnessModelFieldRow(
                            title: hub.t("statModel"),
                            harness: $harness,
                            model: $model,
                            placeholder: hub.t("inheritDefaultPh"),
                            onChanged: { nextH, _ in
                                harnessTouched = true
                                if hub.harnessInfo(nextH) != nil && !hub.supportsNativeSandbox(for: nextH) { workspaceSandbox = false }
                            },
                            onError: { err = $0 }
                        )
                    }
                    if harnesses.isEmpty { Text(hub.t("engineNoInstalled")).font(AppFont.font(.caption)).foregroundStyle(p.mute) }
                }
                let supportedModes = hub.supportedPermissionModes(for: harness)
                let selectedPerm = hub.clampBotPermissionModeSelection(permMode, harnessId: harness)
                let globalPerm = hub.resolveGlobalPermissionMode(harnessId: harness)
                let effectivePerm = selectedPerm.isEmpty ? globalPerm : selectedPerm
                if supportedModes.count <= 1 {
                    let onlyMode = supportedModes.first ?? "auto"
                    VStack(alignment: .leading, spacing: 3) {
                        LabeledContent(hub.t("permMode")) { Text(hub.t("permMode_\(onlyMode)")).foregroundStyle(p.text2) }
                        Text(hub.t("permModeUnsupported", ["mode": hub.t("permMode_\(onlyMode)")])).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                    }
                } else {
                    VStack(alignment: .leading, spacing: 3) {
                        HubMenuPicker(
                            title: hub.t("permMode"),
                            selection: Binding(get: { selectedPerm }, set: { permMode = $0 }),
                            options: hub.botPermissionModeOptions(for: harness)
                        )
                        Text(hub.t("permDesc_\(effectivePerm)")).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                    }
                }
                let supportsSandbox = hub.supportsNativeSandbox(for: harness)
                VStack(alignment: .leading, spacing: 3) {
                    Toggle(hub.t("botWorkspaceSandbox"), isOn: Binding(get: { supportsSandbox && workspaceSandbox }, set: { workspaceSandbox = $0 })).tint(p.sageInk).disabled(!supportsSandbox)
                    Text(hub.t(supportsSandbox ? "botWorkspaceSandboxHint" : "botWorkspaceSandboxUnsupported")).font(AppFont.font(.caption)).foregroundStyle(p.mute).fixedSize(horizontal: false, vertical: true)
                }
            }
            Section(hub.t("agentsCreateLbl")) {
                HubMultilineTextEditor(
                    text: $instructions,
                    placeholder: hub.t("agentsCreatePh"),
                    accessibilityLabel: hub.t("agentsCreateLbl"),
                    minHeight: 140,
                    maxHeight: 260
                )
            }
            if hub.projectsSupported { BotAllowedProjectsSection(restrictProjects: $restrictProjects, selectedProjectIds: $allowedProjectIds, accent: p.accent) }
        }.hubForm()
        HubSheetScaffold(
            title: hub.t("newBot"), onClose: { router.sheet = nil }, actionTitle: hub.t("create"),
            actionDisabled: name.trimmingCharacters(in: .whitespaces).isEmpty || botId.trimmingCharacters(in: .whitespaces).isEmpty, loading: submitting,
            onAction: { create() }
        ) { form }.sensoryFeedback(.success, trigger: successFeedback).sensoryFeedback(.error, trigger: errorFeedback)
        .task {
                if hub.settings == nil { _ = try? await hub.loadSettings() }
                if !harnessTouched { let preferred = hub.settings?.defaultHarness ?? ""; if !preferred.isEmpty && harnesses.contains(where: { $0.id == preferred }) { harness = preferred } else { harness = harnesses.first?.id ?? "" } }
            }
            .task(id: harness) {
                permMode = hub.clampBotPermissionModeSelection(permMode, harnessId: harness)
                if hub.harnessInfo(harness) != nil && !hub.supportsNativeSandbox(for: harness) { workspaceSandbox = false }
            }
    }
    private func create() {
        hubDismissKeyboard(); err = ""; let n = name.trimmingCharacters(in: .whitespaces); let id = botId.trimmingCharacters(in: .whitespaces); if n.isEmpty { err = hub.t("fillBotName"); errorFeedback += 1; return }; if !isValidBotId(id) { err = hub.t("idInvalid"); errorFeedback += 1; return }; guard !harness.isEmpty && harnesses.contains(where: { $0.id == harness }) else { err = hub.t("engineNoInstalled"); errorFeedback += 1; return }; let supportedModes = hub.supportedPermissionModes(for: harness); var body: [String: Any] = ["id": id, "name": n, "harness": harness]; body["permissionMode"] = supportedModes.count <= 1 ? "" : hub.clampBotPermissionModeSelection(permMode, harnessId: harness); body["workspaceSandbox"] = hub.supportsNativeSandbox(for: harness) && workspaceSandbox; let t = tag.trimmingCharacters(in: .whitespaces); let d = desc.trimmingCharacters(in: .whitespaces), m = model.trimmingCharacters(in: .whitespaces); let ins = instructions.trimmingCharacters(in: .whitespacesAndNewlines); if !t.isEmpty { body["tag"] = t }; if !d.isEmpty { body["description"] = d }; if !avatar.isEmpty { body["avatar"] = avatar }; if !color.isEmpty { body["color"] = color }; if !m.isEmpty { body["model"] = m }; if !ins.isEmpty { body["instructions"] = ins }; if restrictProjects && !allowedProjectIds.isEmpty { body["allowedProjects"] = allowedProjectIds.sorted() }; submitting = true
        Task {
            do {
                let st = try await hub.createBot(body); successFeedback += 1
                router.sheet = nil
                router.openBot(st.id)
            } catch { err = errText(error, hub.t("createFailed")); errorFeedback += 1; submitting = false }
        }
    }
}
