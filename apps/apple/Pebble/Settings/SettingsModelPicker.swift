import SwiftUI

@MainActor
func harnessDisplayLabel(_ h: HarnessInfo, hub: HubStore) -> String {
    h.title
}

func orderedGlobalHarnesses(harnesses: [HarnessInfo], defaultHarness: String, models: [String: [String]]) -> [HarnessInfo] {
    var seen: Set<String> = []
    var out: [HarnessInfo] = []
    let anyInstalled = harnesses.contains { $0.isAvailableInMesh }
    func appendIfNeeded(_ h: HarnessInfo) {
        guard seen.insert(h.id).inserted else { return }
        out.append(h)
    }
    if let def = harnesses.first(where: { $0.id == defaultHarness }), !anyInstalled || def.isAvailableInMesh {
        appendIfNeeded(def)
    }
    for h in harnesses where !anyInstalled || h.isAvailableInMesh {
        appendIfNeeded(h)
    }
    for h in harnesses where !anyInstalled || (h.isAvailableInMesh && !(models[h.id] ?? []).isEmpty) {
        appendIfNeeded(h)
    }
    return out
}

@MainActor
func settingsHarnessList(from hub: HubStore) -> [HarnessInfo] {
    if let h = hub.settings?.harnesses, !h.isEmpty { return h }
    return ["opencode", "codebuddy", "qoder", "codex", "claude", "grok", "trae", "pi", "dsh", "agy"].map { HarnessInfo(id: $0, label: $0) }
}

@MainActor
func installedHarnessList(from hub: HubStore) -> [HarnessInfo] {
    (hub.settings?.harnesses ?? []).filter { $0.isAvailableInMesh }
}

@MainActor
func harnessDisplayLabel(_ rawId: String?, from hub: HubStore) -> String {
    let key = (rawId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    guard !key.isEmpty else { return "" }
    return hub.settings?.harnesses?.first(where: { $0.id == key })?.title ?? key
}

@MainActor
func harnessLabelForSelection(_ id: String, from hub: HubStore) -> String {
    if id.isEmpty { return hub.t("notInstalled") }
    let h = hub.settings?.harnesses?.first(where: { $0.id == id })
    let title = h?.title ?? id
    return h?.isAvailableInMesh == true ? title : "\(title) (\(hub.t("notInstalled")))"
}

@MainActor
func localizedMemoryKind(_ raw: String?, hub: HubStore) -> String {
    let k = (raw ?? "fact").trimmingCharacters(in: .whitespacesAndNewlines)
    switch k {
    case "fact": return hub.t("kindFact")
    case "preference": return hub.t("kindPreference")
    case "rule": return hub.t("kindRule")
    case "decision": return hub.t("kindDecision")
    case "reference": return hub.t("kindReference")
    case "profile": return hub.t("kindProfile")
    case "procedure": return hub.t("kindProcedure")
    case "episode": return hub.t("kindEpisode")
    default: return k.isEmpty ? "memory" : k
    }
}

struct ModelPickerSheet: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    @Environment(\.dismiss) private var dismiss
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    var title: String
    var harnesses: [HarnessInfo]
    var initialHarness: String = ""
    var currentModel: String
    var allowDefault: Bool = true
    var defaultModelRaw: String = ""
    var accentColor: Color? = nil
    var onError: ((String) -> Void)? = nil
    var onSelect: (String) -> Void

    @State private var initialized = false
    @State private var draftHarness = ""
    @State private var draftModel = ""
    @State private var expandedHarnesses: Set<String> = []
    @State private var loadingHarnesses: Set<String> = []
    @State private var searchQuery = ""
    @State private var err = ""
    @ScaledMetric(relativeTo: .caption) private var harnessDotSize: CGFloat = 6

    private var accent: Color { accentColor ?? p.accent }

    private var trimmedQuery: String {
        searchQuery.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private var orderedHarnesses: [HarnessInfo] {
        var list: [HarnessInfo] = []
        var seen: Set<String> = []
        let primaryId = initialHarness.trimmingCharacters(in: .whitespacesAndNewlines)
        if !primaryId.isEmpty {
            if let match = harnesses.first(where: { $0.id == primaryId }) ?? hub.settings?.harnesses?.first(where: { $0.id == primaryId }) {
                list.append(match)
                seen.insert(match.id)
            } else {
                list.append(HarnessInfo(id: primaryId, label: primaryId, installed: true))
                seen.insert(primaryId)
            }
        }
        for h in harnesses where seen.insert(h.id).inserted {
            list.append(h)
        }
        return list
    }

    private var activeThinkingMatch: (group: GroupedModel, variant: ModelVariant)? {
        let target: String
        if !draftModel.isEmpty {
            target = draftModel
        } else if allowDefault {
            target = defaultModelRaw.trimmingCharacters(in: .whitespacesAndNewlines)
        } else {
            return nil
        }
        guard !target.isEmpty else { return nil }
        if !draftHarness.isEmpty {
            let groups = groupedCatalogModels(for: draftHarness)
            if let match = findGroupedModel(groups, rawModel: target), match.group.hasVariants {
                return match
            }
        }
        for h in orderedHarnesses where h.id != draftHarness {
            let groups = groupedCatalogModels(for: h.id)
            if let match = findGroupedModel(groups, rawModel: target), match.group.hasVariants {
                return match
            }
        }
        return nil
    }

    private func thinkingLevelLabel(_ level: String) -> String {
        level.isEmpty ? hub.t("defaultModelLabel") : hub.t("thinkingLevel_\(level)")
    }

    var body: some View {
        HubSheetScaffold(
            title: title,
            onClose: { dismiss() },
            actionTitle: hub.t("done"),
            actionDisabled: false,
            loading: false,
            onAction: { commitAndClose() },
            actionIdentifier: "modelPicker.done",
            searchText: $searchQuery,
            searchPrompt: hub.t("findModelPh"),
            searchIdentifier: "modelPicker.search"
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
        .task(id: "\(initialHarness)|\(harnesses.map(\.id).joined(separator: ","))") {
            await initializeAsync()
        }
    }

    private var formBody: some View {
        let list = orderedHarnesses
        let thinkingMatch = activeThinkingMatch
        return Form {
            if !err.isEmpty {
                Section {
                    StatusText(text: err, error: true)
                }
            }

            if let match = thinkingMatch {
                Section(hub.t("chatSettingsOptions")) {
                    HubMenuPicker(
                        title: hub.t("thinkingLevel"),
                        selection: Binding(
                            get: { match.variant.modelId },
                            set: { draftModel = $0 }
                        ),
                        options: match.group.variants.map { ($0.modelId, thinkingLevelLabel($0.level)) }
                    )
                }
            }

            if let primary = list.first {
                primaryHarnessSection(primary)
            } else {
                emptyHarnessSection
            }

            if list.count > 1 {
                Section {
                    ForEach(Array(list.dropFirst())) { harness in
                        secondaryHarnessDisclosure(harness)
                    }
                }
            }
        }
        .hubForm()
    }

    @ViewBuilder
    private var emptyHarnessSection: some View {
        Section {
            if allowDefault && matchesDefaultRow(resolvedDefault: defaultModelRaw, displayName: "") {
                defaultOptionRow(displaySubtitle: "", insideDisclosure: false)
            }
            if !draftModel.isEmpty && (trimmedQuery.isEmpty || draftModel.localizedCaseInsensitiveContains(trimmedQuery)) {
                let routePrefix = splitModelRoutePrefix(draftModel).prefix
                modelOptionRow(
                    title: formatModelDisplayName(draftModel),
                    subtitle: routePrefix.isEmpty ? nil : routePrefix,
                    isSelected: true,
                    insideDisclosure: false
                ) {
                    draftModel = draftModel
                }
            }
            if !trimmedQuery.isEmpty && trimmedQuery != draftModel {
                customQueryRow(insideDisclosure: false)
            } else if draftModel.isEmpty {
                Text(hub.t("noModels"))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.mute)
            }
        }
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
        let isSelectedHarness = !draftModel.isEmpty && draftHarness == harness.id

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
                    Circle()
                        .fill(accent)
                        .frame(width: harnessDotSize, height: harnessDotSize)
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
        }
    }

    @ViewBuilder
    private func harnessModelRows(
        for harness: HarnessInfo,
        isPrimary: Bool,
        insideDisclosure: Bool = false
    ) -> some View {
        let rawCatalog = hub.models[harness.id] ?? []
        let catalog = groupedCatalogModels(for: harness.id)
        let names = hub.modelNames[harness.id]
        let filtered = filteredGroupedModels(from: catalog, displayNames: names)
        let isLoading = loadingHarnesses.contains(harness.id)
        let trimmedDef = defaultModelRaw.trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedDefaultDisplay = trimmedDef.isEmpty
            ? ""
            : formatCompactModelSummary(trimmedDef, catalogModels: rawCatalog, displayNames: names)
        let showDefaultRow = allowDefault && isPrimary && matchesDefaultRow(resolvedDefault: trimmedDef, displayName: resolvedDefaultDisplay)
        let inAnyCatalog = orderedHarnesses.contains { h in
            findGroupedModel(groupedCatalogModels(for: h.id), rawModel: draftModel) != nil
        }
        let savedCustomModel: String? = {
            guard isPrimary, !draftModel.isEmpty, !inAnyCatalog else {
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
        let matchesAnyExactCatalog = orderedHarnesses.contains { h in
            let gList = groupedCatalogModels(for: h.id)
            let hNames = hub.modelNames[h.id]
            return gList.contains { g in
                g.id.caseInsensitiveCompare(trimmedQuery) == .orderedSame ||
                resolveGroupDisplayName(g, displayNames: hNames).caseInsensitiveCompare(trimmedQuery) == .orderedSame ||
                g.variants.contains { $0.modelId.caseInsensitiveCompare(trimmedQuery) == .orderedSame }
            }
        }
        let showCustomQueryRow = isPrimary
            && !trimmedQuery.isEmpty
            && !matchesAnyExactCatalog
            && savedCustomModel != trimmedQuery

        let hasLoadingRow = isLoading && catalog.isEmpty
        let hasNoMatchRow = !hasLoadingRow && filtered.isEmpty && !trimmedQuery.isEmpty && !showDefaultRow && savedCustomModel == nil
        let hasEmptyCatalogRow = !hasLoadingRow && catalog.isEmpty && trimmedQuery.isEmpty

        if showDefaultRow {
            defaultOptionRow(displaySubtitle: resolvedDefaultDisplay, insideDisclosure: insideDisclosure)
        }

        if let customModel = savedCustomModel {
            let routePrefix = splitModelRoutePrefix(customModel).prefix
            modelOptionRow(
                title: formatModelDisplayName(customModel, displayNames: names),
                subtitle: routePrefix.isEmpty ? nil : routePrefix,
                isSelected: draftModel == customModel,
                insideDisclosure: insideDisclosure
            ) {
                draftHarness = harness.id
                draftModel = customModel
            }
        }

        if hasLoadingRow {
            HStack(spacing: 8) {
                ProgressView().controlSize(platformInlineProgressControlSize)
                Text(hub.t("loading"))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.mute)
            }
            .padding(.vertical, insideDisclosure ? 6 : 0)
        } else if hasNoMatchRow {
            Text(hub.t("noMatchingModels"))
                .font(AppFont.font(.secondary))
                .foregroundStyle(p.mute)
                .padding(.vertical, insideDisclosure ? 6 : 0)
        } else if hasEmptyCatalogRow {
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
                        .frame(minHeight: platformMinHitTarget)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
            }
            .padding(.vertical, insideDisclosure ? 6 : 0)
        } else {
            let preferredLevel = activeThinkingMatch?.variant.level
            ForEach(Array(filtered.enumerated()), id: \.element.id) { idx, group in
                let matchesGroup = !draftModel.isEmpty
                    && (draftModel == group.id || group.variants.contains { $0.modelId == draftModel })
                let isSelected = matchesGroup && (orderedHarnesses.count == 1 || draftHarness == harness.id)
                let routePrefix = splitModelRoutePrefix(group.id).prefix
                if insideDisclosure && (idx > 0 || showDefaultRow || savedCustomModel != nil) {
                    Rectangle().fill(p.s2).frame(height: 0.5)
                }
                modelOptionRow(
                    title: resolveGroupDisplayName(group, displayNames: names),
                    subtitle: routePrefix.isEmpty ? nil : routePrefix,
                    isSelected: isSelected,
                    insideDisclosure: insideDisclosure
                ) {
                    let chosen = pickModelVariant(group, preferredLevel: preferredLevel, query: trimmedQuery)
                    draftHarness = harness.id
                    draftModel = chosen
                }
            }
        }

        if showCustomQueryRow {
            if insideDisclosure {
                Rectangle().fill(p.s2).frame(height: 0.5)
            }
            customQueryRow(insideDisclosure: insideDisclosure)
        }
    }

    private func defaultOptionRow(displaySubtitle: String, insideDisclosure: Bool) -> some View {
        let isSelected = draftModel.isEmpty
        return Button {
            draftModel = ""
        } label: {
            HStack(spacing: 8) {
                Text(hub.t("defaultModelLabel"))
                    .font(AppFont.font(.body, weight: isSelected ? .semibold : .regular))
                    .foregroundStyle(p.text)
                    .lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1)
                if !displaySubtitle.isEmpty {
                    Text(displaySubtitle)
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .lineLimit(1)
                        .truncationMode(.tail)
                }
                Spacer(minLength: 8)
                if isSelected {
                    Image(systemName: "checkmark")
                        .font(AppFont.font(.secondary, weight: .semibold))
                        .foregroundStyle(accent)
                        .accessibilityHidden(true)
                }
            }
            .frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .leading)
            .padding(.vertical, insideDisclosure ? 6 : 0)
            .contentShape(Rectangle())
        }
        .accessibilityAddTraits(isSelected ? .isSelected : [])
    }

    private func customQueryRow(insideDisclosure: Bool) -> some View {
        let isSelected = draftModel == trimmedQuery
        return Button {
            draftModel = trimmedQuery
        } label: {
            HStack(spacing: 8) {
                Image(systemName: "plus.circle")
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(accent)
                    .accessibilityHidden(true)
                Text(hub.t("useCustomModel", ["model": trimmedQuery]))
                    .font(AppFont.font(.secondary, weight: .medium))
                    .foregroundStyle(p.text)
                    .lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1)
                    .truncationMode(.middle)
                Spacer(minLength: 8)
                if isSelected {
                    Image(systemName: "checkmark")
                        .font(AppFont.font(.secondary, weight: .semibold))
                        .foregroundStyle(accent)
                        .accessibilityHidden(true)
                }
            }
            .frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .leading)
            .padding(.vertical, insideDisclosure ? 6 : 0)
            .contentShape(Rectangle())
        }
        .accessibilityAddTraits(isSelected ? .isSelected : [])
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
                        .lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1)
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
                        .foregroundStyle(accent)
                        .accessibilityHidden(true)
                }
            }
            .frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .leading)
            .padding(.vertical, insideDisclosure ? 6 : 0)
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

    private func seedDraftIfNeeded() {
        guard !initialized else { return }
        initialized = true
        let cleanModel = currentModel.trimmingCharacters(in: .whitespacesAndNewlines)
        let list = orderedHarnesses
        let resolved = resolveCatalogForModel(
            cleanModel,
            harness: list.count == 1 ? list.first?.id : nil,
            harnesses: list,
            models: hub.models,
            modelNames: hub.modelNames
        )
        let targetHarness = resolved.matchedHarnessId
            ?? (initialHarness.isEmpty ? (list.first?.id ?? "") : initialHarness)
        draftModel = cleanModel
        draftHarness = targetHarness
        expandedHarnesses = targetHarness.isEmpty ? [] : [targetHarness]
        searchQuery = ""
        err = ""
    }

    private func initializeAsync() async {
        seedDraftIfNeeded()
        let targetHarness = draftHarness.isEmpty ? (orderedHarnesses.first?.id ?? "") : draftHarness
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
                let msg = errText(error, hub.t("loadModelsFailed"))
                err = msg
                onError?(msg)
            }
        }
    }

    private func commitAndClose() {
        onSelect(draftModel.trimmingCharacters(in: .whitespacesAndNewlines))
        dismiss()
    }
}

struct ModelFieldRow: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    var title: String
    var harness: String
    @Binding var text: String
    var placeholder: String
    var resolvedDefaultModel: String = ""
    var defaultRowModel: String? = nil
    var allowDefault: Bool = true
    var accentColor: Color? = nil
    var onError: ((String) -> Void)? = nil

    @State private var showPicker = false

    private var pickerHarnesses: [HarnessInfo] {
        let trimmedH = harness.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedH.isEmpty else { return [] }
        if let info = hub.settings?.harnesses?.first(where: { $0.id == trimmedH }) {
            return [info]
        }
        return [HarnessInfo(id: trimmedH, label: trimmedH, installed: true)]
    }

    var body: some View {
        let trimmedCurrent = text.trimmingCharacters(in: .whitespacesAndNewlines)
        let catalog = hub.models[harness] ?? []
        let names = hub.modelNames[harness]
        let display = splitCompactModelDisplay(
            trimmedCurrent,
            catalogModels: catalog,
            displayNames: names,
            fallback: trimmedCurrent
        )
        let trimmedResolvedDefault = resolvedDefaultModel.trimmingCharacters(in: .whitespacesAndNewlines)
        let defaultPlaceholderText: String = {
            guard !trimmedResolvedDefault.isEmpty else { return placeholder }
            let summary = formatCompactModelSummary(
                trimmedResolvedDefault,
                catalogModels: catalog,
                displayNames: names
            )
            return summary.isEmpty ? placeholder : "\(hub.t("defaultModelLabel")) · \(summary)"
        }()
        let sheetDefaultRaw = (defaultRowModel ?? resolvedDefaultModel).trimmingCharacters(in: .whitespacesAndNewlines)

        HStack(spacing: 6) {
            Button {
                showPicker = true
            } label: {
                HStack(spacing: 6) {
                    if !trimmedCurrent.isEmpty {
                        Text(display.label)
                            .font(AppFont.font(.secondary, weight: .medium))
                            .foregroundStyle(p.text)
                            .lineLimit(1)
                            .truncationMode(.tail)
                            .layoutPriority(1)
                        if let lvl = display.thinkingLevel, !lvl.isEmpty {
                            Text(hub.t("thinkingLevel_\(lvl)"))
                                .font(AppFont.font(.caption, weight: .medium))
                                .foregroundStyle(p.mute)
                                .fixedSize()
                        }
                    } else {
                        Text(defaultPlaceholderText)
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(p.mute)
                            .lineLimit(1)
                            .truncationMode(.tail)
                            .layoutPriority(1)
                    }
                    Spacer(minLength: 4)
                    Image(systemName: "chevron.up.chevron.down")
                        .font(AppFont.font(.caption, weight: .medium))
                        .foregroundStyle(p.text2)
                        .accessibilityHidden(true)
                }
                .frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .leading)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .help(trimmedCurrent.isEmpty ? defaultPlaceholderText : trimmedCurrent)
            .accessibilityLabel(title)
            .accessibilityValue(trimmedCurrent.isEmpty ? defaultPlaceholderText : display.label)

            if !trimmedCurrent.isEmpty {
                Button {
                    text = ""
                } label: {
                    Image(systemName: "xmark.circle.fill")
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.mute)
                        .hubTouchTarget()
                }
                .buttonStyle(.plain)
                .accessibilityLabel(hub.t("clear"))
                .help(hub.t("clear"))
            }
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 4)
        .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
        .popover(isPresented: $showPicker) {
            ModelPickerSheet(
                title: title,
                harnesses: pickerHarnesses,
                initialHarness: harness,
                currentModel: text,
                allowDefault: allowDefault,
                defaultModelRaw: sheetDefaultRaw,
                accentColor: accentColor,
                onError: onError,
                onSelect: { text = $0 }
            )
            .environment(\.palette, p)
            .environment(\.colorScheme, p.dark ? .dark : .light)
            .environment(\.hubCompact, compact)
        }
        .task(id: "\(harness)|\(hub.isConnected)|\(hub.modelsGeneration)") {
            guard hub.isConnected, !harness.isEmpty, (hub.models[harness] ?? []).isEmpty else { return }
            _ = try? await hub.loadModels(harness, force: false)
        }
    }
}

struct GlobalModelFieldRow: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    var title: String
    var defaultHarness: String
    var harnesses: [HarnessInfo]
    @Binding var text: String
    var placeholder: String
    var allowDefault: Bool = true
    var accentColor: Color? = nil
    var onError: ((String) -> Void)? = nil

    @State private var showPicker = false

    var body: some View {
        let targets = orderedGlobalHarnesses(harnesses: harnesses, defaultHarness: defaultHarness, models: hub.models)
        let trimmedCurrent = text.trimmingCharacters(in: .whitespacesAndNewlines)
        let resolved = resolveCatalogForModel(
            trimmedCurrent,
            harness: nil,
            harnesses: targets,
            models: hub.models,
            modelNames: hub.modelNames
        )
        let display = splitCompactModelDisplay(
            trimmedCurrent,
            catalogModels: resolved.catalog,
            displayNames: resolved.displayNames,
            fallback: trimmedCurrent
        )

        HStack(spacing: 6) {
            Button {
                showPicker = true
            } label: {
                HStack(spacing: 6) {
                    if !trimmedCurrent.isEmpty {
                        Text(display.label)
                            .font(AppFont.font(.secondary, weight: .medium))
                            .foregroundStyle(p.text)
                            .lineLimit(1)
                            .truncationMode(.tail)
                            .layoutPriority(1)
                        if let lvl = display.thinkingLevel, !lvl.isEmpty {
                            Text(hub.t("thinkingLevel_\(lvl)"))
                                .font(AppFont.font(.caption, weight: .medium))
                                .foregroundStyle(p.mute)
                                .fixedSize()
                        }
                    } else {
                        Text(placeholder)
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(p.mute)
                            .lineLimit(1)
                            .truncationMode(.tail)
                            .layoutPriority(1)
                    }
                    Spacer(minLength: 4)
                    Image(systemName: "chevron.up.chevron.down")
                        .font(AppFont.font(.caption, weight: .medium))
                        .foregroundStyle(p.text2)
                        .accessibilityHidden(true)
                }
                .frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .leading)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .help(trimmedCurrent.isEmpty ? placeholder : trimmedCurrent)
            .accessibilityLabel(title)
            .accessibilityValue(trimmedCurrent.isEmpty ? placeholder : display.label)

            if !trimmedCurrent.isEmpty {
                Button {
                    text = ""
                } label: {
                    Image(systemName: "xmark.circle.fill")
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.mute)
                        .hubTouchTarget()
                }
                .buttonStyle(.plain)
                .accessibilityLabel(hub.t("clear"))
                .help(hub.t("clear"))
            }
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 4)
        .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
        .popover(isPresented: $showPicker) {
            ModelPickerSheet(
                title: title,
                harnesses: targets,
                initialHarness: resolved.matchedHarnessId ?? defaultHarness,
                currentModel: text,
                allowDefault: allowDefault,
                defaultModelRaw: "",
                accentColor: accentColor,
                onError: onError,
                onSelect: { text = $0 }
            )
            .environment(\.palette, p)
            .environment(\.colorScheme, p.dark ? .dark : .light)
            .environment(\.hubCompact, compact)
        }
        .task(id: "\(defaultHarness)|\(trimmedCurrent)|\(hub.isConnected)|\(hub.modelsGeneration)") {
            guard hub.isConnected else { return }
            let primaryId = defaultHarness.isEmpty ? (targets.first?.id ?? "") : defaultHarness
            if !primaryId.isEmpty, (hub.models[primaryId] ?? []).isEmpty {
                _ = try? await hub.loadModels(primaryId, force: false)
            }
            if !trimmedCurrent.isEmpty {
                for h in targets where (hub.models[h.id] ?? []).isEmpty {
                    _ = try? await hub.loadModels(h.id, force: false)
                }
            }
        }
    }
}
