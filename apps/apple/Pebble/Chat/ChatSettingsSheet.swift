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
    @State private var origModelOptions: [String: String] = [:]
    @State private var origPermMode = "auto"
    @State private var origWorkspaceSandbox = false
    @State private var draftHarness = ""
    @State private var draftModel = ""
    @State private var draftModelOptions: [String: String] = [:]
    @State private var draftPermMode = "auto"
    @State private var draftWorkspaceSandbox = false
    @State private var draftAutoRotate = false
    @State private var saving = false
    @State private var err = ""
    @State private var successFeedback = 0

    private static let thinkingOptionIds: Set<String> = ["effort", "thought_level", "reasoning_effort", "thinking_level", "thinking"]
    private static let knownThinkingLevels: Set<String> = ["off", "minimal", "low", "medium", "high", "xhigh", "max"]
    private static let defaultThinkingLevelOrder: [String] = ["off", "minimal", "low", "medium", "high", "xhigh", "max"]
    private static let defaultThinkingOptionDescriptor = ModelOptionDescriptor(
        id: "effort",
        label: "Thinking level",
        kind: "select",
        choices: defaultThinkingLevelOrder.map { ModelOptionChoice(value: $0, label: nil) },
        defaultValue: nil
    )

    private var botIndex: Int { hub.bots.firstIndex { $0.id == botId } ?? -1 }
    private var bot: BotStatus? { botIndex >= 0 ? hub.bots[botIndex] : nil }
    private var pal: (accent: Color, text: Color, soft: Color) { p.bot(botId, botIndex, custom: bot?.color) }
    private var separatorColor: Color { Color.primary.opacity(p.dark ? 0.11 : 0.08) }

    private var snapshotKey: String { runtimeOverride?.id ?? botId }

    private var currentSnapshot: (
        harness: String,
        explicitModel: String,
        fallbackModel: String,
        modelOptions: [String: String],
        permMode: String,
        workspaceSandbox: Bool,
        autoRotate: Bool
    ) {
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
        let fallbackModel = (runtimeOverride?.model ?? current?.model ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedPerm = hub.clampPermissionMode(runtimeOverride?.permissionMode ?? current?.permissionMode, harnessId: resolvedHarness)
        let normOpts = normalizedOptions(current?.modelOptions)
        let sandbox = current?.workspaceSandbox ?? false
        let autoRotate = resolvedAutoRotate(for: resolvedHarness)
        return (resolvedHarness, explicitModel, fallbackModel, normOpts, resolvedPerm, sandbox, autoRotate)
    }

    private var effectiveOrigHarness: String {
        initializedForId == snapshotKey ? origHarness : currentSnapshot.harness
    }
    private var effectiveOrigModel: String {
        initializedForId == snapshotKey ? origModel : currentSnapshot.explicitModel
    }
    private var effectiveDraftHarness: String {
        initializedForId == snapshotKey ? draftHarness : currentSnapshot.harness
    }
    private var effectiveDraftModel: String {
        initializedForId == snapshotKey ? draftModel : currentSnapshot.explicitModel
    }
    private var effectiveDraftModelOptions: [String: String] {
        initializedForId == snapshotKey ? draftModelOptions : currentSnapshot.modelOptions
    }
    private var effectiveFallbackDefaultModel: String {
        let h = effectiveDraftHarness
        let snap = currentSnapshot
        let fallback = (h == snap.harness) ? snap.fallbackModel : ""
        return resolveEffectiveHarnessDefaultModel(harnessId: h, settings: hub.settings, fallbackModel: fallback)
    }

    private var orderedHarnesses: [HarnessInfo] {
        let installed = installedHarnessList(from: hub)
        var list: [HarnessInfo] = []
        var seen: Set<String> = []
        let primaryId = effectiveOrigHarness.trimmingCharacters(in: .whitespacesAndNewlines)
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

    private var supportedPermModes: [String] { hub.supportedPermissionModes(for: effectiveDraftHarness) }

    private var draftHarnessSupportsSandbox: Bool {
        let h = effectiveDraftHarness
        guard let info = hub.harnessInfo(h) else { return origWorkspaceSandbox && h == effectiveOrigHarness }
        return info.supportsNativeSandbox
    }

    private func isThinkingOption(_ id: String) -> Bool {
        Self.thinkingOptionIds.contains(id.trimmingCharacters(in: .whitespacesAndNewlines).lowercased())
    }

    private func normalizedOptions(_ opts: [String: String]?) -> [String: String] {
        var out: [String: String] = [:]
        guard let opts else { return out }
        for (k, v) in opts {
            let nk = k.trimmingCharacters(in: .whitespacesAndNewlines)
            let nv = v.trimmingCharacters(in: .whitespacesAndNewlines)
            if !nk.isEmpty && !nv.isEmpty { out[nk] = nv }
        }
        return out
    }

    private func resolvedAutoRotate(for harnessId: String) -> Bool {
        let h = harnessId.trimmingCharacters(in: .whitespacesAndNewlines)
        if !h.isEmpty, let v = hub.settings?.sessionContext?.harnessAutoRotate?[h] { return v }
        return hub.settings?.sessionContext?.autoRotate == true
    }

    private func optionLabel(_ opt: ModelOptionDescriptor) -> String {
        let key = "modelOption_\(opt.id)"
        let tr = hub.t(key)
        if tr != key { return tr }
        if isThinkingOption(opt.id) { return hub.t("thinkingLevel") }
        return (opt.label ?? "").isEmpty ? opt.id : opt.label!
    }

    private func optionChoiceLabel(_ choice: ModelOptionChoice, isThinking: Bool) -> String {
        if isThinking {
            let low = choice.value.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            if Self.knownThinkingLevels.contains(low) { return hub.t("thinkingLevel_\(low)") }
        }
        return (choice.label ?? "").isEmpty ? choice.value : choice.label!
    }

    private var activeThinkingMatch: (group: GroupedModel, variant: ModelVariant)? {
        resolveActiveThinkingMatch(
            draftHarness: effectiveDraftHarness,
            draftModel: effectiveDraftModel,
            orderedHarnesses: orderedHarnesses,
            allowDefault: true,
            unifiedHarnessMode: true,
            defaultModelRaw: effectiveFallbackDefaultModel,
            settings: hub.settings,
            catalogIndexFor: { hub.cachedModelCatalogIndex(for: $0) }
        )
    }

    private var resolvedOptionDescriptors: [ModelOptionDescriptor] {
        let all = hub.harnessInfo(effectiveDraftHarness)?.modelOptions ?? []
        if all.contains(where: { isThinkingOption($0.id) }) { return all }
        return [Self.defaultThinkingOptionDescriptor] + all
    }

    private var visibleOptionDescriptors: [ModelOptionDescriptor] {
        let hasSuffixThinking = activeThinkingMatch != nil
        return resolvedOptionDescriptors.filter { !(hasSuffixThinking && isThinkingOption($0.id)) }
    }

    private var activeDraftThinkingLevel: String {
        let opts = effectiveDraftModelOptions
        for desc in resolvedOptionDescriptors where isThinkingOption(desc.id) {
            if let v = opts[desc.id]?.trimmingCharacters(in: .whitespacesAndNewlines), !v.isEmpty { return v }
        }
        for (k, v) in opts where isThinkingOption(k) {
            let trimmed = v.trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmed.isEmpty { return trimmed }
        }
        return ""
    }

    private func preservedThinkingOptions(for nextHarness: String, from prevOptions: [String: String]) -> [String: String] {
        var activeLevel = ""
        for (k, v) in prevOptions where isThinkingOption(k) {
            let trimmed = v.trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmed.isEmpty { activeLevel = trimmed; break }
        }
        guard !activeLevel.isEmpty else { return [:] }
        let nextAll = hub.harnessInfo(nextHarness)?.modelOptions ?? []
        let targetDesc = nextAll.first(where: { isThinkingOption($0.id) }) ?? Self.defaultThinkingOptionDescriptor
        let choices = targetDesc.choices ?? []
        if !choices.isEmpty {
            guard let matched = choices.first(where: { $0.value.caseInsensitiveCompare(activeLevel) == .orderedSame }) else { return [:] }
            return [targetDesc.id: matched.value]
        }
        return [targetDesc.id: activeLevel]
    }

    var body: some View {
        let optionDescriptors = visibleOptionDescriptors
        let showPermPicker = supportedPermModes.count > 1
        let showSandboxToggle = runtimeOverride == nil
        let curDraftHarness = effectiveDraftHarness
        let showAutoRotateToggle = runtimeOverride == nil && !curDraftHarness.isEmpty
        ModelPickerSheet(
            title: hub.t("chatSettings"),
            harnesses: orderedHarnesses,
            initialHarness: effectiveOrigHarness,
            currentModel: effectiveOrigModel,
            allowDefault: true,
            defaultModelRaw: effectiveFallbackDefaultModel,
            unifiedHarnessMode: true,
            accentColor: pal.accent,
            loading: saving,
            externalError: err,
            autoDismiss: false,
            preferredThinkingLevel: activeDraftThinkingLevel,
            actionIdentifier: "chatSettings.done",
            searchIdentifier: "chatSettings.search",
            onDraftChange: { nextH, nextM in
                seedDraftIfNeeded()
                let harnessChanged = nextH != draftHarness
                draftHarness = nextH
                draftModel = nextM
                if harnessChanged {
                    draftModelOptions = preservedThinkingOptions(for: nextH, from: draftModelOptions)
                    draftAutoRotate = resolvedAutoRotate(for: nextH)
                }
                draftPermMode = hub.clampPermissionMode(draftPermMode, harnessId: nextH)
                if hub.harnessInfo(nextH) != nil && !hub.supportsNativeSandbox(for: nextH) {
                    draftWorkspaceSandbox = false
                }
            },
            onSelectHarnessModel: { finalH, finalM in
                seedDraftIfNeeded()
                draftHarness = finalH
                draftModel = finalM
                Task { await saveAndClose() }
            }
        ) {
            VStack(alignment: .leading, spacing: 0) {
                ForEach(Array(optionDescriptors.enumerated()), id: \.element.id) { idx, opt in
                    if idx > 0 {
                        Rectangle().fill(separatorColor).frame(height: 0.5).padding(.leading, 16)
                    }
                    if opt.kind == "boolean" {
                        Toggle(
                            optionLabel(opt),
                            isOn: Binding(
                                get: { (draftModelOptions[opt.id] ?? "").lowercased() == "true" },
                                set: { if $0 { draftModelOptions[opt.id] = "true" } else { draftModelOptions.removeValue(forKey: opt.id) } }
                            )
                        )
                        .tint(p.sageInk)
                        .frame(maxWidth: .infinity, minHeight: platformIsTouch ? 40 : 0, alignment: .leading)
                        .padding(.horizontal, 16).padding(.vertical, platformIsTouch ? 6 : 11)
                    } else {
                        let thinkingOpt = isThinkingOption(opt.id)
                        let menuOptions: [(String, String)] = [("", hub.t("defaultModelLabel"))] + (opt.choices ?? []).map { ($0.value, optionChoiceLabel($0, isThinking: thinkingOpt)) }
                        HubMenuPicker(
                            title: optionLabel(opt),
                            selection: Binding(
                                get: { draftModelOptions[opt.id] ?? "" },
                                set: { if $0.isEmpty { draftModelOptions.removeValue(forKey: opt.id) } else { draftModelOptions[opt.id] = $0 } }
                            ),
                            options: menuOptions
                        )
                        .frame(maxWidth: .infinity, minHeight: platformIsTouch ? 40 : 0, alignment: .leading)
                        .padding(.horizontal, 16).padding(.vertical, platformIsTouch ? 4 : 11)
                    }
                }
                if showPermPicker {
                    if !optionDescriptors.isEmpty {
                        Rectangle().fill(separatorColor).frame(height: 0.5).padding(.leading, 16)
                    }
                    let activePerm = hub.clampPermissionMode(draftPermMode, harnessId: draftHarness)
                    HubMenuPicker(
                        title: hub.t("permMode"),
                        selection: Binding(get: { activePerm }, set: { draftPermMode = $0 }),
                        options: supportedPermModes.map { ($0, hub.t("permMode_\($0)")) }
                    )
                    .frame(maxWidth: .infinity, minHeight: platformIsTouch ? 40 : 0, alignment: .leading)
                    .padding(.horizontal, 16).padding(.vertical, platformIsTouch ? 4 : 11)
                }
                if showSandboxToggle {
                    if !optionDescriptors.isEmpty || showPermPicker {
                        Rectangle().fill(separatorColor).frame(height: 0.5).padding(.leading, 16)
                    }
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
                    .frame(maxWidth: .infinity, minHeight: platformIsTouch ? 40 : 0, alignment: .leading)
                    .padding(.horizontal, 16).padding(.vertical, platformIsTouch ? 6 : 11)
                }
                if showAutoRotateToggle {
                    if !optionDescriptors.isEmpty || showPermPicker || showSandboxToggle {
                        Rectangle().fill(separatorColor).frame(height: 0.5).padding(.leading, 16)
                    }
                    let hLabel = hub.harnessInfo(draftHarness)?.title ?? draftHarness
                    VStack(alignment: .leading, spacing: 3) {
                        Toggle(hub.t("harnessAutoRotate"), isOn: $draftAutoRotate).tint(p.sageInk)
                        Text(hub.t("harnessAutoRotateHint", ["harness": hLabel]))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    .frame(maxWidth: .infinity, minHeight: platformIsTouch ? 40 : 0, alignment: .leading)
                    .padding(.horizontal, 16).padding(.vertical, platformIsTouch ? 6 : 11)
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
        let key = snapshotKey
        guard initializedForId != key else { return }
        initializedForId = key
        applyInitialSnapshot()
    }

    private func applyInitialSnapshot() {
        let snap = currentSnapshot
        origHarness = snap.harness
        origModel = snap.explicitModel
        origModelOptions = snap.modelOptions
        origPermMode = snap.permMode
        origWorkspaceSandbox = snap.workspaceSandbox
        draftHarness = snap.harness
        draftModel = snap.explicitModel
        draftModelOptions = snap.modelOptions
        draftPermMode = snap.permMode
        draftWorkspaceSandbox = snap.workspaceSandbox
        draftAutoRotate = snap.autoRotate
        err = ""
    }

    private func saveAndClose() async {
        guard !saving else { return }
        let cleanHarness = draftHarness.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanModel = draftModel.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanPermMode = hub.clampPermissionMode(draftPermMode, harnessId: cleanHarness)
        let cleanOpts = normalizedOptions(draftModelOptions)
        let harnessChanged = cleanHarness != origHarness
        let modelChanged = cleanModel != origModel
        let permChanged = cleanPermMode != origPermMode
        let optsChanged = (harnessChanged && !cleanOpts.isEmpty) || (!harnessChanged && cleanOpts != origModelOptions)
        var body: [String: Any] = [:]
        if harnessChanged { body["harness"] = cleanHarness }
        if modelChanged || (harnessChanged && cleanModel.isEmpty) { body["model"] = cleanModel }
        if optsChanged { body["modelOptions"] = cleanOpts }
        if permChanged { body["permissionMode"] = cleanPermMode }
        if runtimeOverride == nil {
            let cleanSandbox = draftHarnessSupportsSandbox && draftWorkspaceSandbox
            if cleanSandbox != origWorkspaceSandbox { body["workspaceSandbox"] = cleanSandbox }
        }
        let origAutoRotate = resolvedAutoRotate(for: cleanHarness)
        let autoRotateChanged = runtimeOverride == nil && !cleanHarness.isEmpty && draftAutoRotate != origAutoRotate
        if body.isEmpty && !autoRotateChanged { dismiss(); return }
        err = ""
        saving = true
        do {
            if !body.isEmpty {
                if let onCustomSave {
                    try await onCustomSave(body)
                } else {
                    try await hub.updateBot(botId, body)
                }
            }
            if autoRotateChanged {
                var nextMap = hub.settings?.sessionContext?.harnessAutoRotate ?? [:]
                nextMap[cleanHarness] = draftAutoRotate
                try await hub.saveSessionContext(["harnessAutoRotate": nextMap])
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
