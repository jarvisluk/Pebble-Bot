import SwiftUI

struct ChatRuntimeOverride: Equatable {
    var id: String
    var harness: String?
    var model: String?
    var modelInherited: Bool
    var permissionMode: String?
}

struct ChatSettingsSheet: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.dismiss) private var dismiss

    var botId: String
    @Binding var sendErr: String
    var runtimeOverride: ChatRuntimeOverride? = nil
    var onCustomSave: (([String: Any]) async throws -> Void)? = nil

    @State private var initializedForId = ""
    @State private var origHarness = ""
    @State private var origModel = ""
    @State private var origPermMode = "auto"
    @State private var origWorkspaceSandbox = false
    @State private var draftHarness = ""
    @State private var draftModel = ""
    @State private var draftPermMode = "auto"
    @State private var draftWorkspaceSandbox = false
    @State private var saving = false
    @State private var err = ""
    @State private var successFeedback = 0

    private var botIndex: Int { hub.bots.firstIndex { $0.id == botId } ?? -1 }
    private var bot: BotStatus? { botIndex >= 0 ? hub.bots[botIndex] : nil }
    private var pal: (accent: Color, text: Color, soft: Color) { p.bot(botId, botIndex, custom: bot?.color) }

    private var orderedHarnesses: [HarnessInfo] {
        let installed = installedHarnessList(from: hub)
        var list: [HarnessInfo] = []
        var seen: Set<String> = []
        let primaryId = origHarness.trimmingCharacters(in: .whitespacesAndNewlines)
        if !primaryId.isEmpty {
            if let match = hub.settings?.harnesses?.first(where: { $0.id == primaryId }) {
                list.append(match)
                seen.insert(match.id)
            } else {
                list.append(HarnessInfo(id: primaryId, label: primaryId, installed: true))
                seen.insert(primaryId)
            }
        }
        for h in installed where seen.insert(h.id).inserted { list.append(h) }
        if list.isEmpty, let all = hub.settings?.harnesses, !all.isEmpty { return all }
        return list
    }

    private var supportedPermModes: [String] { hub.supportedPermissionModes(for: draftHarness) }

    private var draftHarnessSupportsSandbox: Bool {
        guard let info = hub.harnessInfo(draftHarness) else { return origWorkspaceSandbox && draftHarness == origHarness }
        return info.supportsNativeSandbox
    }

    var body: some View {
        let showPermPicker = supportedPermModes.count > 1
        let showSandboxToggle = runtimeOverride == nil
        ModelPickerSheet(
            title: hub.t("chatSettings"),
            harnesses: orderedHarnesses,
            initialHarness: origHarness,
            currentModel: origModel,
            allowDefault: true,
            defaultModelRaw: resolveHarnessDefaultModel(origHarness, settings: hub.settings),
            unifiedHarnessMode: true,
            accentColor: pal.accent,
            loading: saving,
            externalError: err,
            autoDismiss: false,
            actionIdentifier: "chatSettings.done",
            searchIdentifier: "chatSettings.search",
            onDraftChange: { nextH, nextM in
                draftHarness = nextH
                draftModel = nextM
                draftPermMode = hub.clampPermissionMode(draftPermMode, harnessId: nextH)
                if hub.harnessInfo(nextH) != nil && !hub.supportsNativeSandbox(for: nextH) {
                    draftWorkspaceSandbox = false
                }
            },
            onSelectHarnessModel: { finalH, finalM in
                draftHarness = finalH
                draftModel = finalM
                Task { await saveAndClose() }
            }
        ) {
            if showPermPicker {
                let activePerm = hub.clampPermissionMode(draftPermMode, harnessId: draftHarness)
                HubMenuPicker(
                    title: hub.t("permMode"),
                    selection: Binding(get: { activePerm }, set: { draftPermMode = $0 }),
                    options: supportedPermModes.map { ($0, hub.t("permMode_\($0)")) }
                )
            }
            if showSandboxToggle {
                let supportsSandbox = draftHarnessSupportsSandbox
                VStack(alignment: .leading, spacing: 3) {
                    Toggle(
                        hub.t("botWorkspaceSandbox"),
                        isOn: Binding(get: { supportsSandbox && draftWorkspaceSandbox }, set: { draftWorkspaceSandbox = $0 })
                    )
                    .tint(p.sageInk)
                    .disabled(!supportsSandbox)
                    Text(hub.t(supportsSandbox ? "botWorkspaceSandboxHint" : "botWorkspaceSandboxUnsupported"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
        }
        .onAppear { seedDraftIfNeeded() }
        .task(id: runtimeOverride?.id ?? botId) {
            if hub.settings == nil {
                _ = try? await hub.loadSettings()
                applyInitialSnapshot()
            }
        }
        .sensoryFeedback(.success, trigger: successFeedback)
    }

    private func seedDraftIfNeeded() {
        let key = runtimeOverride?.id ?? botId
        guard initializedForId != key else { return }
        initializedForId = key
        applyInitialSnapshot()
    }

    private func applyInitialSnapshot() {
        let current = bot
        let rawHarness = (runtimeOverride?.harness ?? current?.harness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let fallbackHarness = (hub.settings?.defaultHarness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedHarness = rawHarness.isEmpty ? fallbackHarness : rawHarness
        let explicitModel: String = {
            if let ov = runtimeOverride {
                return (ov.modelInherited ? "" : (ov.model ?? "")).trimmingCharacters(in: .whitespacesAndNewlines)
            }
            return (current?.modelInherited == true ? "" : (current?.model ?? "")).trimmingCharacters(in: .whitespacesAndNewlines)
        }()
        let resolvedPerm = hub.clampPermissionMode(runtimeOverride?.permissionMode ?? current?.permissionMode, harnessId: resolvedHarness)
        origHarness = resolvedHarness
        origModel = explicitModel
        origPermMode = resolvedPerm
        origWorkspaceSandbox = current?.workspaceSandbox ?? false
        draftHarness = resolvedHarness
        draftModel = explicitModel
        draftPermMode = resolvedPerm
        draftWorkspaceSandbox = origWorkspaceSandbox
        err = ""
    }

    private func saveAndClose() async {
        guard !saving else { return }
        let cleanHarness = draftHarness.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanModel = draftModel.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanPermMode = hub.clampPermissionMode(draftPermMode, harnessId: cleanHarness)
        let harnessChanged = cleanHarness != origHarness
        let modelChanged = cleanModel != origModel
        let permChanged = cleanPermMode != origPermMode
        var body: [String: Any] = [:]
        if harnessChanged { body["harness"] = cleanHarness }
        if modelChanged || (harnessChanged && cleanModel.isEmpty) { body["model"] = cleanModel }
        if permChanged { body["permissionMode"] = cleanPermMode }
        if runtimeOverride == nil {
            let cleanSandbox = draftHarnessSupportsSandbox && draftWorkspaceSandbox
            if cleanSandbox != origWorkspaceSandbox { body["workspaceSandbox"] = cleanSandbox }
        }
        if body.isEmpty { dismiss(); return }
        err = ""
        saving = true
        do {
            if let onCustomSave {
                try await onCustomSave(body)
            } else {
                try await hub.updateBot(botId, body)
            }
            sendErr = ""
            saving = false
            successFeedback += 1
            dismiss()
        } catch {
            err = errText(error, hub.t("updateFailed"))
            saving = false
        }
    }
}
