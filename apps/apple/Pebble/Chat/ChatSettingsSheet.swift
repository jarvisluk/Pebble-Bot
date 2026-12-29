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
    @State private var origPermMode = ""
    @State private var origWorkspaceSandbox = false
    @State private var draftHarness = ""
    @State private var draftModel = ""
    @State private var draftModelOptions: [String: String] = [:]
    @State private var draftPermMode = ""
    @State private var draftWorkspaceSandbox = false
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
    private var pal: BotPalette { p.bot(botId, botIndex, custom: bot?.color) }
    private var separatorColor: Color { Color.primary.opacity(p.dark ? 0.11 : 0.08) }

    private var snapshotKey: String { runtimeOverride?.id ?? botId }
    private var allowFollowGlobalPermMode: Bool { runtimeOverride == nil }
    private var allowFollowGlobalHarness: Bool { runtimeOverride == nil }

    private var currentSnapshot: (
        harness: String,
        effectiveHarness: String,
        explicitModel: String,
        fallbackModel: String,
        modelOptions: [String: String],
        permMode: String,
        workspaceSandbox: Bool
    ) {
        let current = bot
        let fallbackHarness = (hub.settings?.defaultHarness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let explicitHarness: String = {
            if let ov = runtimeOverride {
                let h = (ov.harness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                return h.isEmpty ? fallbackHarness : h
            }
            return resolveExplicitBotHarness(current)
        }()
        let resolvedEffectiveHarness: String = {
            if let ov = runtimeOverride {
                let h = (ov.harness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                return h.isEmpty ? fallbackHarness : h
            }
            let eff = resolveEffectiveBotHarness(current, settings: hub.settings)
            return eff.isEmpty ? fallbackHarness : eff
        }()
        let explicitModel: String = {
            if let ov = runtimeOverride {
                return (ov.modelInherited ? "" : (ov.model ?? "")).trimmingCharacters(in: .whitespacesAndNewlines)
            }
            return (current?.modelInherited == true ? "" : (current?.model ?? "")).trimmingCharacters(in: .whitespacesAndNewlines)
        }()
        let fallbackModel = (runtimeOverride?.model ?? current?.model ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedPerm: String = {
            if let ov = runtimeOverride {
                return hub.clampPermissionMode(ov.permissionMode, harnessId: resolvedEffectiveHarness)
            }
            return hub.clampBotPermissionModeSelection(hub.resolveExplicitBotPermissionMode(current), harnessId: resolvedEffectiveHarness)
        }()
        let normOpts = normalizedOptions(current?.modelOptions)
        let sandbox = current?.workspaceSandbox ?? false
        return (explicitHarness, resolvedEffectiveHarness, explicitModel, fallbackModel, normOpts, resolvedPerm, sandbox)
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
    private var resolvedDraftHarness: String {
        let h = effectiveDraftHarness.trimmingCharacters(in: .whitespacesAndNewlines)
        if !h.isEmpty { return h }
        return currentSnapshot.effectiveHarness
    }
    private var effectiveDraftModel: String {
        initializedForId == snapshotKey ? draftModel : currentSnapshot.explicitModel
    }
    private var effectiveDraftModelOptions: [String: String] {
        initializedForId == snapshotKey ? draftModelOptions : currentSnapshot.modelOptions
    }
    private var effectiveFallbackDefaultModel: String {
        let h = resolvedDraftHarness
        let snap = currentSnapshot
        let fallback = (h == snap.effectiveHarness) ? snap.fallbackModel : ""
        return resolveEffectiveHarnessDefaultModel(harnessId: h, settings: hub.settings, fallbackModel: fallback)
    }

    private var orderedHarnesses: [HarnessInfo] {
        let installed = installedHarnessList(from: hub)
        var list: [HarnessInfo] = []
        var seen: Set<String> = []
        let primaryId = (effectiveOrigHarness.isEmpty ? currentSnapshot.effectiveHarness : effectiveOrigHarness).trimmingCharacters(in: .whitespacesAndNewlines)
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

    private var supportedPermModes: [String] { hub.supportedPermissionModes(for: resolvedDraftHarness) }

    private var draftHarnessSupportsSandbox: Bool {
        let h = resolvedDraftHarness
        guard let info = hub.harnessInfo(h) else { return origWorkspaceSandbox && h == currentSnapshot.effectiveHarness }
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
            draftHarness: resolvedDraftHarness,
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
        let all = hub.harnessInfo(resolvedDraftHarness)?.modelOptions ?? []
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
        ModelPickerSheet(
            title: hub.t("chatSettings"),
            harnesses: orderedHarnesses,
            initialHarness: effectiveOrigHarness,
            currentModel: effectiveOrigModel,
            allowDefault: true,
            defaultModelRaw: effectiveFallbackDefaultModel,
            unifiedHarnessMode: true,
            allowFollowParent: allowFollowGlobalHarness,
            followParentLabel: hub.t("followGlobalDefault"),
            followParentSub: hub.followGlobalSummaryText(),
            accentColor: pal.accent,
            loading: saving,
            externalError: err,
            autoDismiss: false,
            preferredThinkingLevel: activeDraftThinkingLevel,
            actionIdentifier: "chatSettings.done",
            searchIdentifier: "chatSettings.search",
            onDraftChange: { nextH, nextM in
                seedDraftIfNeeded()
                let resolvedNextH = nextH.isEmpty ? currentSnapshot.effectiveHarness : nextH
                let prevResolvedH = draftHarness.isEmpty ? currentSnapshot.effectiveHarness : draftHarness
                let harnessChanged = resolvedNextH != prevResolvedH
                draftHarness = nextH
                draftModel = nextM
                if harnessChanged {
                    draftModelOptions = preservedThinkingOptions(for: resolvedNextH, from: draftModelOptions)
                }
                draftPermMode = allowFollowGlobalPermMode
                    ? hub.clampBotPermissionModeSelection(draftPermMode, harnessId: resolvedNextH)
                    : hub.clampPermissionMode(draftPermMode, harnessId: resolvedNextH)
                if hub.harnessInfo(resolvedNextH) != nil && !hub.supportsNativeSandbox(for: resolvedNextH) {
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
                    let activePerm = allowFollowGlobalPermMode
                        ? hub.clampBotPermissionModeSelection(draftPermMode, harnessId: resolvedDraftHarness)
                        : hub.clampPermissionMode(draftPermMode, harnessId: resolvedDraftHarness)
                    HubMenuPicker(
                        title: hub.t("permMode"),
                        selection: Binding(get: { activePerm }, set: { draftPermMode = $0 }),
                        options: hub.botPermissionModeOptions(
                            for: resolvedDraftHarness,
                            fallbackMode: runtimeOverride?.permissionMode ?? bot?.permissionMode,
                            allowFollowGlobal: allowFollowGlobalPermMode
                        )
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
        err = ""
    }

    private func saveAndClose() async {
        guard !saving else { return }
        let cleanHarness = draftHarness.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanModel = draftModel.trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedSaveH = cleanHarness.isEmpty ? currentSnapshot.effectiveHarness : cleanHarness
        let cleanPermMode = allowFollowGlobalPermMode
            ? hub.clampBotPermissionModeSelection(draftPermMode, harnessId: resolvedSaveH)
            : hub.clampPermissionMode(draftPermMode, harnessId: resolvedSaveH)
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
