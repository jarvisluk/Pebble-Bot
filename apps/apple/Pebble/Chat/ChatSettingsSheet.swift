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
    @Environment(\.hubCompact) private var compact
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

    @State private var initialHarness = ""
    @State private var draftHarness = ""
    @State private var draftModel = ""
    @State private var draftPermMode = "auto"
    @State private var draftWorkspaceSandbox = false
    @State private var expandedHarnesses: Set<String> = []
    @State private var loadingHarnesses: Set<String> = []
    @State private var searchQuery = ""
    @State private var saving = false
    @State private var err = ""
    @State private var selectionFeedback = 0
    @State private var successFeedback = 0
    @ScaledMetric(relativeTo: .caption) private var harnessDotSize: CGFloat = 6

    private var botIndex: Int {
        hub.bots.firstIndex { $0.id == botId } ?? -1
    }

    private var bot: BotStatus? {
        botIndex >= 0 ? hub.bots[botIndex] : nil
    }

    private var pal: (accent: Color, text: Color, soft: Color) {
        p.bot(botId, botIndex, custom: bot?.color)
    }

    private var trimmedQuery: String {
        searchQuery.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private var orderedHarnesses: [HarnessInfo] {
        let installed = installedHarnessList(from: hub)
        var list: [HarnessInfo] = []
        var seen: Set<String> = []
        let primaryId = initialHarness.trimmingCharacters(in: .whitespacesAndNewlines)
        if !primaryId.isEmpty {
            if let match = hub.settings?.harnesses?.first(where: { $0.id == primaryId }) {
                list.append(match)
                seen.insert(match.id)
            } else {
                list.append(HarnessInfo(id: primaryId, label: primaryId, installed: true))
                seen.insert(primaryId)
            }
        }
        for h in installed where seen.insert(h.id).inserted {
            list.append(h)
        }
        if list.isEmpty, let all = hub.settings?.harnesses, !all.isEmpty {
            return all
        }
        return list
    }

    private var supportedPermModes: [String] {
        hub.supportedPermissionModes(for: draftHarness)
    }

    private var draftHarnessSupportsSandbox: Bool {
        guard let info = hub.harnessInfo(draftHarness) else {
            return origWorkspaceSandbox && draftHarness == origHarness
        }
        return info.supportsNativeSandbox
    }

    private var activeThinkingMatch: (group: GroupedModel, variant: ModelVariant)? {
        guard !draftHarness.isEmpty else { return nil }
        let groups = groupedCatalogModels(for: draftHarness)
        let target = draftModel.isEmpty
            ? resolveHarnessDefaultModel(draftHarness, settings: hub.settings)
            : draftModel
        guard let match = findGroupedModel(groups, rawModel: target), match.group.hasVariants else {
            return nil
        }
        return match
    }

    private func thinkingLevelLabel(_ level: String) -> String {
        level.isEmpty ? hub.t("defaultModelLabel") : hub.t("thinkingLevel_\(level)")
    }

    var body: some View {
        HubSheetScaffold(
            title: hub.t("chatSettings"),
            onClose: { dismiss() },
            actionTitle: hub.t("done"),
            actionDisabled: false,
            loading: saving,
            onAction: { Task { await saveAndClose() } },
            actionIdentifier: "chatSettings.done",
            searchText: $searchQuery,
            searchPrompt: hub.t("findModelPh"),
            searchIdentifier: "chatSettings.search"
        ) {
            formBody
        }
        .hubClearInitialFocus()
        .frame(
            minWidth: compact ? nil : 340,
            idealWidth: compact ? nil : 370,
            minHeight: compact ? nil : 420,
            idealHeight: compact ? nil : 500
        )
        .onAppear {
            seedDraftIfNeeded()
        }
        .task(id: runtimeOverride?.id ?? botId) {
            await initializeAsync()
        }
        .sensoryFeedback(.selection, trigger: selectionFeedback)
        .sensoryFeedback(.success, trigger: successFeedback)
    }

    private var formBody: some View {
        let harnesses = orderedHarnesses
        let thinkingMatch = activeThinkingMatch
        let showPermPicker = supportedPermModes.count > 1
        let showSandboxToggle = runtimeOverride == nil
        return Form {
            if !err.isEmpty {
                Section {
                    StatusText(text: err, error: true)
                }
            }

            if thinkingMatch != nil || showPermPicker || showSandboxToggle {
                Section(hub.t("chatSettingsOptions")) {
                    if let match = thinkingMatch {
                        HubMenuPicker(
                            title: hub.t("thinkingLevel"),
                            selection: Binding(
                                get: { match.variant.modelId },
                                set: { draftModel = $0 }
                            ),
                            options: match.group.variants.map { ($0.modelId, thinkingLevelLabel($0.level)) }
                        )
                    }
                    if showPermPicker {
                        let activePerm = hub.clampPermissionMode(draftPermMode, harnessId: draftHarness)
                        HubMenuPicker(
                            title: hub.t("permMode"),
                            selection: Binding(
                                get: { activePerm },
                                set: { draftPermMode = $0 }
                            ),
                            options: supportedPermModes.map { ($0, hub.t("permMode_\($0)")) }
                        )
                    }
                    if showSandboxToggle {
                        let supportsSandbox = draftHarnessSupportsSandbox
                        VStack(alignment: .leading, spacing: 3) {
                            Toggle(hub.t("botWorkspaceSandbox"), isOn: Binding(
                                get: { supportsSandbox && draftWorkspaceSandbox },
                                set: { draftWorkspaceSandbox = $0 }
                            ))
                            .tint(pal.accent)
                            .disabled(!supportsSandbox)
                            Text(hub.t(supportsSandbox ? "botWorkspaceSandboxHint" : "botWorkspaceSandboxUnsupported"))
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.mute)
                                .fixedSize(horizontal: false, vertical: true)
                        }
                    }
                }
            }

            if let primary = harnesses.first {
                primaryHarnessSection(primary)
            }

            if harnesses.count > 1 {
                Section {
                    ForEach(Array(harnesses.dropFirst())) { harness in
                        secondaryHarnessDisclosure(harness)
                    }
                }
            }
        }
        .hubForm()
    }

    @ViewBuilder
    private func primaryHarnessSection(_ harness: HarnessInfo) -> some View {
        let catalog = groupedCatalogModels(for: harness.id)
        let isLoading = loadingHarnesses.contains(harness.id)

        Section {
            harnessModelRows(for: harness, isPrimary: true)
        } header: {
            HStack(spacing: 6) {
                HarnessIconView(id: harness.id, size: 16)
                Text(harness.title)
                if !catalog.isEmpty {
                    Text("\(catalog.count)")
                        .font(AppFont.font(.caption))
                }
                Spacer(minLength: 6)
                if isLoading {
                    ProgressView()
                        .controlSize(platformInlineProgressControlSize)
                } else {
                    Button {
                        Task { await loadModels(for: harness.id, force: true) }
                    } label: {
                        Image(systemName: "arrow.clockwise")
                            .font(AppFont.font(.caption, weight: .medium))
                            .foregroundStyle(p.mute)
                            .hubTouchTarget()
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel(hub.t("refresh"))
                    .help(hub.t("refresh"))
                }
            }
        }
    }

    @ViewBuilder
    private func secondaryHarnessDisclosure(_ harness: HarnessInfo) -> some View {
        let catalog = groupedCatalogModels(for: harness.id)
        let names = hub.modelNames[harness.id]
        let filtered = filteredGroupedModels(from: catalog, displayNames: names)
        let isLoading = loadingHarnesses.contains(harness.id)
        let autoExpandForSearch = !trimmedQuery.isEmpty && !filtered.isEmpty
        let isSelectedHarness = draftHarness == harness.id

        let expandedBinding = Binding<Bool>(
            get: { expandedHarnesses.contains(harness.id) || autoExpandForSearch },
            set: { next in
                if next {
                    expandedHarnesses.insert(harness.id)
                    if (hub.models[harness.id] ?? []).isEmpty {
                        Task { await loadModels(for: harness.id, force: false) }
                    }
                } else {
                    expandedHarnesses.remove(harness.id)
                }
            }
        )

        DisclosureGroup(isExpanded: expandedBinding) {
            VStack(alignment: .leading, spacing: 0) {
                harnessModelRows(for: harness, isPrimary: false, insideDisclosure: true)
            }
            .padding(.top, 6)
        } label: {
            HStack(spacing: 8) {
                HarnessIconView(id: harness.id, size: 18)
                Text(harness.title)
                    .font(AppFont.font(.body, weight: isSelectedHarness ? .semibold : .regular))
                    .foregroundStyle(p.text)
                    .lineLimit(1)
                if isSelectedHarness {
                    let dot = min(harnessDotSize, 10)
                    Circle()
                        .fill(pal.accent)
                        .frame(width: dot, height: dot)
                        .accessibilityHidden(true)
                }
                if !catalog.isEmpty {
                    Text("\(catalog.count)")
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                }
                Spacer(minLength: 6)
                if isLoading {
                    ProgressView()
                        .controlSize(platformInlineProgressControlSize)
                }
            }
            .frame(minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading)
        }
    }

    private func rowSeparator(_ insideDisclosure: Bool) -> some View {
        Rectangle()
            .fill(Color.primary.opacity(p.dark ? 0.11 : 0.08))
            .frame(height: 0.5)
    }

    @ViewBuilder
    private func harnessModelRows(
        for harness: HarnessInfo,
        isPrimary: Bool,
        insideDisclosure: Bool = false
    ) -> some View {
        let catalog = groupedCatalogModels(for: harness.id)
        let names = hub.modelNames[harness.id]
        let filtered = filteredGroupedModels(from: catalog, displayNames: names)
        let isLoading = loadingHarnesses.contains(harness.id)
        let resolvedDefault = resolveHarnessDefaultModel(harness.id, settings: hub.settings)
        let resolvedDefaultDisplay = resolvedDefault.isEmpty
            ? ""
            : formatCompactModelSummary(resolvedDefault, catalogModels: hub.models[harness.id], displayNames: names)
        let showDefaultRow = matchesDefaultRow(resolvedDefault: resolvedDefault, displayName: resolvedDefaultDisplay)
        let savedCustomModel: String? = {
            guard draftHarness == harness.id, !draftModel.isEmpty, findGroupedModel(catalog, rawModel: draftModel) == nil else {
                return nil
            }
            let display = formatModelDisplayName(draftModel, displayNames: names)
            if trimmedQuery.isEmpty
                || draftModel.localizedCaseInsensitiveContains(trimmedQuery)
                || display.localizedCaseInsensitiveContains(trimmedQuery) {
                return draftModel
            }
            return nil
        }()
        let isTargetForCustom = (draftHarness == harness.id) || (draftHarness.isEmpty && isPrimary)
        let matchesExactCatalog = catalog.contains { g in
            g.id.caseInsensitiveCompare(trimmedQuery) == .orderedSame ||
            resolveGroupDisplayName(g, displayNames: names).caseInsensitiveCompare(trimmedQuery) == .orderedSame ||
            g.variants.contains { $0.modelId.caseInsensitiveCompare(trimmedQuery) == .orderedSame }
        }
        let showCustomQueryRow = isTargetForCustom
            && !trimmedQuery.isEmpty
            && !matchesExactCatalog
            && savedCustomModel != trimmedQuery

        let hasLoadingRow = isLoading && catalog.isEmpty
        let hasNoMatchRow = !hasLoadingRow && filtered.isEmpty && !trimmedQuery.isEmpty && !showDefaultRow && savedCustomModel == nil
        let hasEmptyCatalogRow = !hasLoadingRow && catalog.isEmpty && trimmedQuery.isEmpty

        if showDefaultRow {
            let isSelected = draftHarness == harness.id && draftModel.isEmpty
            Button {
                selectModel(harnessId: harness.id, model: "")
            } label: {
                HStack(spacing: 8) {
                    Text(hub.t("defaultModelLabel"))
                        .font(AppFont.font(.body, weight: isSelected ? .semibold : .regular))
                        .foregroundStyle(p.text)
                        .lineLimit(1)
                        .layoutPriority(1)
                    if !resolvedDefaultDisplay.isEmpty {
                        Text(resolvedDefaultDisplay)
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                            .lineLimit(1)
                            .truncationMode(.tail)
                    }
                    Spacer(minLength: 8)
                    if isSelected {
                        Image(systemName: "checkmark")
                            .font(AppFont.font(.secondary, weight: .semibold))
                            .foregroundStyle(pal.accent)
                    }
                }
                .frame(maxWidth: .infinity, minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading)
                .padding(.vertical, insideDisclosure ? 4 : 0)
                .contentShape(Rectangle())
            }
            .accessibilityAddTraits(isSelected ? .isSelected : [])
        }

        if let customModel = savedCustomModel {
            if insideDisclosure { rowSeparator(insideDisclosure) }
            let routePrefix = splitModelRoutePrefix(customModel).prefix
            modelOptionRow(
                title: formatModelDisplayName(customModel, displayNames: names),
                subtitle: routePrefix.isEmpty ? nil : routePrefix,
                isSelected: draftHarness == harness.id && draftModel == customModel,
                insideDisclosure: insideDisclosure
            ) {
                selectModel(harnessId: harness.id, model: customModel)
            }
        }

        if hasLoadingRow {
            if insideDisclosure { rowSeparator(insideDisclosure) }
            HStack(spacing: 8) {
                ProgressView().controlSize(platformProgressControlSize)
                Text(hub.t("loading"))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.mute)
            }
            .frame(minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading)
            .padding(.vertical, insideDisclosure ? 4 : 0)
        } else if hasNoMatchRow {
            if insideDisclosure { rowSeparator(insideDisclosure) }
            Text(hub.t("noMatchingModels"))
                .font(AppFont.font(.secondary))
                .foregroundStyle(p.mute)
                .frame(minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading)
                .padding(.vertical, insideDisclosure ? 4 : 0)
        } else if hasEmptyCatalogRow {
            if insideDisclosure { rowSeparator(insideDisclosure) }
            HStack(spacing: 8) {
                Text(hub.t("noModels"))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.mute)
                Spacer(minLength: 8)
                Button {
                    Task { await loadModels(for: harness.id, force: true) }
                } label: {
                    Label(hub.t("refresh"), systemImage: "arrow.clockwise")
                        .font(AppFont.font(.caption, weight: .medium))
                        .foregroundStyle(p.text2)
                        .hubCompactPillHitTarget()
                }
                .buttonStyle(.plain)
            }
            .padding(.vertical, insideDisclosure ? 4 : 0)
        } else {
            let preferredLevel = activeThinkingMatch?.variant.level
            ForEach(filtered) { group in
                if insideDisclosure { rowSeparator(insideDisclosure) }
                let isSelected = draftHarness == harness.id
                    && !draftModel.isEmpty
                    && (draftModel == group.id || group.variants.contains { $0.modelId == draftModel })
                let routePrefix = splitModelRoutePrefix(group.id).prefix
                modelOptionRow(
                    title: resolveGroupDisplayName(group, displayNames: names),
                    subtitle: routePrefix.isEmpty ? nil : routePrefix,
                    isSelected: isSelected,
                    insideDisclosure: insideDisclosure
                ) {
                    let chosen = pickModelVariant(group, preferredLevel: preferredLevel, query: trimmedQuery)
                    selectModel(harnessId: harness.id, model: chosen)
                }
            }
        }

        if showCustomQueryRow {
            if insideDisclosure { rowSeparator(insideDisclosure) }
            let isSelected = draftHarness == harness.id && draftModel == trimmedQuery
            Button {
                selectModel(harnessId: harness.id, model: trimmedQuery)
            } label: {
                HStack(spacing: 8) {
                    Image(systemName: "plus.circle")
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(pal.accent)
                    Text(hub.t("useCustomModel", ["model": trimmedQuery]))
                        .font(AppFont.font(.secondary, weight: .medium))
                        .foregroundStyle(p.text)
                        .lineLimit(1)
                        .truncationMode(.middle)
                    Spacer(minLength: 8)
                    if isSelected {
                        Image(systemName: "checkmark")
                            .font(AppFont.font(.secondary, weight: .semibold))
                            .foregroundStyle(pal.accent)
                    }
                }
                .frame(maxWidth: .infinity, minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading)
                .padding(.vertical, insideDisclosure ? 4 : 0)
                .contentShape(Rectangle())
            }
            .accessibilityAddTraits(isSelected ? .isSelected : [])
        }
    }

    private func modelOptionRow(
        title: String,
        subtitle: String?,
        isSelected: Bool,
        insideDisclosure: Bool,
        action: @escaping () -> Void
    ) -> some View {
        Button(action: action) {
            HStack(spacing: 8) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(title)
                        .font(AppFont.font(.body, weight: isSelected ? .semibold : .regular))
                        .foregroundStyle(p.text)
                        .lineLimit(1)
                        .truncationMode(.tail)
                    if let subtitle, !subtitle.isEmpty {
                        Text(subtitle)
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                            .lineLimit(1)
                            .truncationMode(.middle)
                    }
                }
                Spacer(minLength: 8)
                if isSelected {
                    Image(systemName: "checkmark")
                        .font(AppFont.font(.secondary, weight: .semibold))
                        .foregroundStyle(pal.accent)
                }
            }
            .frame(maxWidth: .infinity, minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading)
            .padding(.vertical, insideDisclosure ? 4 : 0)
            .contentShape(Rectangle())
        }
        .accessibilityAddTraits(isSelected ? .isSelected : [])
    }

    private func groupedCatalogModels(for harnessId: String) -> [GroupedModel] {
        groupModelVariants(hub.models[harnessId] ?? [])
    }

    private func filteredGroupedModels(from catalog: [GroupedModel], displayNames: [String: String]?) -> [GroupedModel] {
        let q = trimmedQuery
        guard !q.isEmpty else { return catalog }
        return catalog.filter { g in
            g.id.localizedCaseInsensitiveContains(q) ||
            resolveGroupDisplayName(g, displayNames: displayNames).localizedCaseInsensitiveContains(q) ||
            g.variants.contains { $0.modelId.localizedCaseInsensitiveContains(q) }
        }
    }

    private func matchesDefaultRow(resolvedDefault: String, displayName: String) -> Bool {
        let q = trimmedQuery
        if q.isEmpty { return true }
        if hub.t("defaultModelLabel").localizedCaseInsensitiveContains(q) { return true }
        if "default".localizedCaseInsensitiveContains(q) { return true }
        if !resolvedDefault.isEmpty && resolvedDefault.localizedCaseInsensitiveContains(q) { return true }
        if !displayName.isEmpty && displayName.localizedCaseInsensitiveContains(q) { return true }
        return false
    }

    private func selectModel(harnessId: String, model: String) {
        selectionFeedback += 1
        draftHarness = harnessId
        draftModel = model
        draftPermMode = hub.clampPermissionMode(draftPermMode, harnessId: harnessId)
        if hub.harnessInfo(harnessId) != nil && !hub.supportsNativeSandbox(for: harnessId) {
            draftWorkspaceSandbox = false
        }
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
            return (current?.modelInherited == true ? "" : (current?.model ?? ""))
                .trimmingCharacters(in: .whitespacesAndNewlines)
        }()
        let resolvedPerm = hub.clampPermissionMode(runtimeOverride?.permissionMode ?? current?.permissionMode, harnessId: resolvedHarness)

        origHarness = resolvedHarness
        origModel = explicitModel
        origPermMode = resolvedPerm
        origWorkspaceSandbox = current?.workspaceSandbox ?? false

        initialHarness = resolvedHarness
        draftHarness = resolvedHarness
        draftModel = explicitModel
        draftPermMode = resolvedPerm
        draftWorkspaceSandbox = origWorkspaceSandbox
        expandedHarnesses = resolvedHarness.isEmpty ? [] : [resolvedHarness]
        searchQuery = ""
        err = ""
    }

    private func initializeAsync() async {
        let needsSettings = hub.settings == nil
        seedDraftIfNeeded()
        if needsSettings {
            _ = try? await hub.loadSettings()
            applyInitialSnapshot()
        }
        let targetHarness = draftHarness.isEmpty
            ? (installedHarnessList(from: hub).first?.id ?? "")
            : draftHarness
        if !targetHarness.isEmpty {
            expandedHarnesses.insert(targetHarness)
            if (hub.models[targetHarness] ?? []).isEmpty {
                await loadModels(for: targetHarness, force: false)
            }
        }
    }

    private func loadModels(for harnessId: String, force: Bool) async {
        guard !harnessId.isEmpty else { return }
        if !force, !(hub.models[harnessId] ?? []).isEmpty { return }
        loadingHarnesses.insert(harnessId)
        defer { loadingHarnesses.remove(harnessId) }
        do {
            _ = try await hub.loadModels(harnessId, force: force)
        } catch {
            if force {
                err = errText(error, hub.t("loadModelsFailed"))
            }
        }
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
        if harnessChanged {
            body["harness"] = cleanHarness
        }
        if modelChanged || (harnessChanged && cleanModel.isEmpty) {
            body["model"] = cleanModel
        }
        if permChanged {
            body["permissionMode"] = cleanPermMode
        }
        if runtimeOverride == nil {
            let cleanSandbox = draftHarnessSupportsSandbox && draftWorkspaceSandbox
            if cleanSandbox != origWorkspaceSandbox {
                body["workspaceSandbox"] = cleanSandbox
            }
        }

        if body.isEmpty {
            dismiss()
            return
        }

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
