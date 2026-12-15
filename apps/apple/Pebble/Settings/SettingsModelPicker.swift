import SwiftUI

@MainActor func harnessDisplayLabel(_ h: HarnessInfo, hub: HubStore) -> String { h.title }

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
    for h in harnesses where !anyInstalled || h.isAvailableInMesh { appendIfNeeded(h) }
    for h in harnesses where !anyInstalled || (h.isAvailableInMesh && !(models[h.id] ?? []).isEmpty) { appendIfNeeded(h) }
    return out
}

@MainActor func settingsHarnessList(from hub: HubStore) -> [HarnessInfo] {
    if let h = hub.settings?.harnesses, !h.isEmpty { return h }
    return ["opencode", "codebuddy", "qoder", "codex", "claude", "grok", "trae", "pi", "dsh", "agy"].map { HarnessInfo(id: $0, label: $0) }
}

@MainActor func installedHarnessList(from hub: HubStore) -> [HarnessInfo] {
    (hub.settings?.harnesses ?? []).filter { $0.isAvailableInMesh }
}

@MainActor func harnessDisplayLabel(_ rawId: String?, from hub: HubStore) -> String {
    let key = (rawId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    guard !key.isEmpty else { return "" }
    return hub.settings?.harnesses?.first(where: { $0.id == key })?.title ?? key
}

@MainActor func harnessLabelForSelection(_ id: String, from hub: HubStore) -> String {
    if id.isEmpty { return hub.t("notInstalled") }
    let h = hub.settings?.harnesses?.first(where: { $0.id == id })
    let title = h?.title ?? id
    return h?.isAvailableInMesh == true ? title : "\(title) (\(hub.t("notInstalled")))"
}

@MainActor func localizedMemoryKind(_ raw: String?, hub: HubStore) -> String {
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

struct ModelPickerSheet<HeaderOptions: View>: View {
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
    var unifiedHarnessMode: Bool = false
    var allowFollowParent: Bool = false
    var followParentLabel: String = ""
    var followParentSub: String = ""
    var accentColor: Color? = nil
    var loading: Bool = false
    var externalError: String = ""
    var autoDismiss: Bool = true
    var actionIdentifier: String = "modelPicker.done"
    var searchIdentifier: String = "modelPicker.search"
    var onError: ((String) -> Void)? = nil
    var onDraftChange: ((String, String) -> Void)? = nil
    var onSelect: ((String) -> Void)? = nil
    var onSelectHarnessModel: ((String, String) -> Void)? = nil
    @ViewBuilder var headerOptions: () -> HeaderOptions

    @State private var initialized = false
    @State private var draftHarness = ""
    @State private var draftModel = ""
    @State private var expandedHarnesses: Set<String> = []
    @State private var loadingHarnesses: Set<String> = []
    @State private var searchQuery = ""
    @State private var err = ""
    @State private var selectionFeedback = 0
    @ScaledMetric(relativeTo: .caption) private var harnessDotSize: CGFloat = 6

    private var accent: Color { accentColor ?? p.accent }
    private var trimmedQuery: String { searchQuery.trimmingCharacters(in: .whitespacesAndNewlines) }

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
        for h in harnesses where seen.insert(h.id).inserted { list.append(h) }
        return list
    }

    private var activeThinkingMatch: (group: GroupedModel, variant: ModelVariant)? {
        let target: String
        if !draftModel.isEmpty {
            target = draftModel
        } else if unifiedHarnessMode && !draftHarness.isEmpty && allowDefault {
            target = resolveHarnessDefaultModel(draftHarness, settings: hub.settings)
        } else if allowDefault {
            target = defaultModelRaw.trimmingCharacters(in: .whitespacesAndNewlines)
        } else {
            return nil
        }
        guard !target.isEmpty else { return nil }
        if !draftHarness.isEmpty {
            let groups = hub.cachedGroupedModels(for: draftHarness)
            if let match = findGroupedModel(groups, rawModel: target), match.group.hasVariants { return match }
        }
        for h in orderedHarnesses where h.id != draftHarness {
            let groups = hub.cachedGroupedModels(for: h.id)
            if let match = findGroupedModel(groups, rawModel: target), match.group.hasVariants { return match }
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
            loading: loading,
            onAction: { commitAndClose() },
            actionIdentifier: actionIdentifier,
            searchText: $searchQuery,
            searchPrompt: hub.t("findModelPh"),
            searchIdentifier: searchIdentifier
        ) {
            formBody
        }
        .hubClearInitialFocus()
        .frame(minWidth: compact ? nil : 340, idealWidth: compact ? nil : 370, minHeight: compact ? nil : 420, idealHeight: compact ? nil : 500)
        .onAppear { seedDraftIfNeeded() }
        .task(id: "\(initialHarness)|\(harnesses.map(\.id).joined(separator: ","))") { await initializeAsync() }
        .sensoryFeedback(.selection, trigger: selectionFeedback)
    }

    private var formBody: some View {
        let list = orderedHarnesses
        let thinkingMatch = activeThinkingMatch
        let combinedErr = externalError.isEmpty ? err : externalError
        let hasCustomHeader = HeaderOptions.self != EmptyView.self
        return Form {
            if !combinedErr.isEmpty {
                Section { StatusText(text: combinedErr, error: true) }
            }
            if thinkingMatch != nil || hasCustomHeader {
                Section(hub.t("chatSettingsOptions")) {
                    if let match = thinkingMatch {
                        HubMenuPicker(
                            title: hub.t("thinkingLevel"),
                            selection: Binding(
                                get: { match.variant.modelId },
                                set: { next in
                                    draftModel = next
                                    onDraftChange?(draftHarness, next)
                                }
                            ),
                            options: match.group.variants.map { ($0.modelId, thinkingLevelLabel($0.level)) }
                        )
                    }
                    headerOptions()
                }
            }
            if allowFollowParent && !followParentLabel.isEmpty && matchesFollowParentRow {
                Section {
                    let isSelected = draftHarness.isEmpty && draftModel.isEmpty
                    Button {
                        selectDraft(harnessId: "", model: "")
                    } label: {
                        HStack(spacing: 8) {
                            VStack(alignment: .leading, spacing: 2) {
                                Text(followParentLabel)
                                    .font(AppFont.font(.body, weight: isSelected ? .semibold : .regular))
                                    .foregroundStyle(p.text)
                                    .lineLimit(1)
                                if !followParentSub.isEmpty {
                                    Text(followParentSub)
                                        .font(AppFont.font(.caption))
                                        .foregroundStyle(p.mute)
                                        .lineLimit(1)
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
                        .frame(maxWidth: .infinity, minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityAddTraits(isSelected ? .isSelected : [])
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

    private var matchesFollowParentRow: Bool {
        let q = trimmedQuery
        if q.isEmpty { return true }
        return followParentLabel.localizedCaseInsensitiveContains(q) || followParentSub.localizedCaseInsensitiveContains(q)
    }

    @ViewBuilder private var emptyHarnessSection: some View {
        Section {
            if allowDefault && matchesDefaultRow(resolvedDefault: defaultModelRaw, displayName: "") {
                defaultOptionRow(harnessId: draftHarness, displaySubtitle: "", insideDisclosure: false)
            }
            if !draftModel.isEmpty && (trimmedQuery.isEmpty || draftModel.localizedCaseInsensitiveContains(trimmedQuery)) {
                let routePrefix = splitModelRoutePrefix(draftModel).prefix
                modelOptionRow(
                    title: formatModelDisplayName(draftModel),
                    subtitle: routePrefix.isEmpty ? nil : routePrefix,
                    isSelected: true,
                    insideDisclosure: false
                ) {
                    selectDraft(harnessId: draftHarness, model: draftModel)
                }
            }
            if !trimmedQuery.isEmpty && trimmedQuery != draftModel {
                customQueryRow(harnessId: draftHarness, insideDisclosure: false)
            } else if draftModel.isEmpty {
                Text(hub.t("noModels")).font(AppFont.font(.secondary)).foregroundStyle(p.mute)
            }
        }
    }

    @ViewBuilder private func primaryHarnessSection(_ harness: HarnessInfo) -> some View {
        let rows = hub.cachedModelCatalogRows(for: harness.id)
        let isLoading = loadingHarnesses.contains(harness.id)
        Section {
            LazyVStack(alignment: .leading, spacing: 0) {
                harnessModelRows(for: harness, rows: rows, isPrimary: true, insideDisclosure: false)
            }.hubFlushFormRow()
        } header: {
            HStack(spacing: 6) {
                HarnessIconView(id: harness.id, size: 16)
                Text(harness.title)
                if !rows.isEmpty { Text("\(rows.count)").font(AppFont.font(.caption)) }
                Spacer(minLength: 6)
                if isLoading {
                    ProgressView().controlSize(platformInlineProgressControlSize)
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

    @ViewBuilder private func secondaryHarnessDisclosure(_ harness: HarnessInfo) -> some View {
        let rows = hub.cachedModelCatalogRows(for: harness.id)
        let filtered = filteredCatalogRows(from: rows)
        let isLoading = loadingHarnesses.contains(harness.id)
        let autoExpandForSearch = !trimmedQuery.isEmpty && !filtered.isEmpty
        let isExpanded = expandedHarnesses.contains(harness.id) || autoExpandForSearch
        let isSelectedHarness = unifiedHarnessMode ? (draftHarness == harness.id) : (!draftModel.isEmpty && draftHarness == harness.id)

        VStack(alignment: .leading, spacing: 0) {
            Button {
                let next = !isExpanded
                if next {
                    expandedHarnesses.insert(harness.id)
                    if (hub.models[harness.id] ?? []).isEmpty {
                        Task { await loadModels(for: harness.id, force: false) }
                    }
                } else {
                    expandedHarnesses.remove(harness.id)
                }
            } label: {
                HStack(spacing: 8) {
                    Image(systemName: "chevron.right")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(p.mute)
                        .rotationEffect(.degrees(isExpanded ? 90 : 0))
                        .frame(width: 12)
                        .accessibilityHidden(true)
                    HarnessIconView(id: harness.id, size: 18)
                    Text(harness.title)
                        .font(AppFont.font(.body, weight: isSelectedHarness ? .semibold : .regular))
                        .foregroundStyle(p.text)
                        .lineLimit(1)
                    if isSelectedHarness {
                        let dot = min(harnessDotSize, 10)
                        Circle().fill(accent).frame(width: dot, height: dot).accessibilityHidden(true)
                    }
                    if !rows.isEmpty { Text("\(rows.count)").font(AppFont.font(.caption)).foregroundStyle(p.mute) }
                    Spacer(minLength: 6)
                    if isLoading { ProgressView().controlSize(platformInlineProgressControlSize) }
                }
                .frame(maxWidth: .infinity, minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading)
                .padding(.horizontal, 16)
                .padding(.vertical, platformIsTouch ? 4 : 10)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityAddTraits(.isButton)

            if isExpanded {
                LazyVStack(alignment: .leading, spacing: 0) {
                    harnessModelRows(for: harness, rows: rows, isPrimary: false, insideDisclosure: true)
                }
            }
        }
        .hubFlushFormRow()
    }

    private func rowSeparator(_ insideDisclosure: Bool) -> some View {
        Rectangle()
            .fill(Color.primary.opacity(p.dark ? 0.11 : 0.08))
            .frame(height: 0.5)
            .padding(.leading, insideDisclosure ? 36 : 16)
    }

    @ViewBuilder private func harnessModelRows(for harness: HarnessInfo, rows: [ModelCatalogRow], isPrimary: Bool, insideDisclosure: Bool = false) -> some View {
        let rawCatalog = hub.models[harness.id] ?? []
        let names = hub.modelNames[harness.id]
        let filtered = filteredCatalogRows(from: rows)
        let isLoading = loadingHarnesses.contains(harness.id)
        let perHarnessDef = unifiedHarnessMode
            ? resolveHarnessDefaultModel(harness.id, settings: hub.settings)
            : defaultModelRaw.trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedDefaultDisplay = perHarnessDef.isEmpty
            ? ""
            : formatCompactModelSummary(perHarnessDef, catalogModels: rawCatalog, displayNames: names)
        let showDefaultRow = allowDefault && (unifiedHarnessMode || isPrimary) && matchesDefaultRow(resolvedDefault: perHarnessDef, displayName: resolvedDefaultDisplay)

        let savedCustomModel: String? = {
            if unifiedHarnessMode {
                guard draftHarness == harness.id, !draftModel.isEmpty, findGroupedModel(hub.cachedGroupedModels(for: harness.id), rawModel: draftModel) == nil else { return nil }
                let display = formatModelDisplayName(draftModel, displayNames: names)
                if trimmedQuery.isEmpty || draftModel.localizedCaseInsensitiveContains(trimmedQuery) || display.localizedCaseInsensitiveContains(trimmedQuery) { return draftModel }
                return nil
            } else {
                let inAnyCatalog = isPrimary && !draftModel.isEmpty && orderedHarnesses.contains { h in findGroupedModel(hub.cachedGroupedModels(for: h.id), rawModel: draftModel) != nil }
                guard isPrimary, !draftModel.isEmpty, !inAnyCatalog else { return nil }
                let display = formatModelDisplayName(draftModel, displayNames: names)
                if trimmedQuery.isEmpty || draftModel.localizedCaseInsensitiveContains(trimmedQuery) || display.localizedCaseInsensitiveContains(trimmedQuery) { return draftModel }
                return nil
            }
        }()

        let isTargetForCustom = unifiedHarnessMode
            ? ((draftHarness == harness.id) || (draftHarness.isEmpty && isPrimary))
            : isPrimary
        let matchesExactCatalog: Bool = {
            guard !trimmedQuery.isEmpty else { return false }
            let scope = unifiedHarnessMode ? [harness] : orderedHarnesses
            return scope.contains { h in
                hub.cachedModelCatalogRows(for: h.id).contains { r in
                    r.group.id.caseInsensitiveCompare(trimmedQuery) == .orderedSame ||
                    r.displayName.caseInsensitiveCompare(trimmedQuery) == .orderedSame ||
                    r.group.variants.contains { $0.modelId.caseInsensitiveCompare(trimmedQuery) == .orderedSame }
                }
            }
        }()
        let showCustomQueryRow = isTargetForCustom && !trimmedQuery.isEmpty && !matchesExactCatalog && savedCustomModel != trimmedQuery
        let hasLoadingRow = isLoading && rows.isEmpty
        let hasNoMatchRow = !hasLoadingRow && filtered.isEmpty && !trimmedQuery.isEmpty && !showDefaultRow && savedCustomModel == nil
        let hasEmptyCatalogRow = !hasLoadingRow && rows.isEmpty && trimmedQuery.isEmpty

        if showDefaultRow {
            if insideDisclosure { rowSeparator(insideDisclosure) }
            defaultOptionRow(harnessId: harness.id, displaySubtitle: resolvedDefaultDisplay, insideDisclosure: insideDisclosure)
        }
        if let customModel = savedCustomModel {
            if insideDisclosure || showDefaultRow { rowSeparator(insideDisclosure) }
            let routePrefix = splitModelRoutePrefix(customModel).prefix
            let isSel = unifiedHarnessMode ? (draftHarness == harness.id && draftModel == customModel) : (draftModel == customModel)
            modelOptionRow(
                title: formatModelDisplayName(customModel, displayNames: names),
                subtitle: routePrefix.isEmpty ? nil : routePrefix,
                isSelected: isSel,
                insideDisclosure: insideDisclosure
            ) {
                selectDraft(harnessId: harness.id, model: customModel)
            }
        }
        if hasLoadingRow {
            if insideDisclosure || showDefaultRow || savedCustomModel != nil { rowSeparator(insideDisclosure) }
            HStack(spacing: 8) {
                ProgressView().controlSize(platformInlineProgressControlSize)
                Text(hub.t("loading")).font(AppFont.font(.secondary)).foregroundStyle(p.mute)
            }
            .frame(maxWidth: .infinity, minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading)
            .padding(.leading, insideDisclosure ? 36 : 16)
            .padding(.trailing, 16)
            .padding(.vertical, platformIsTouch ? 4 : 9)
        } else if hasNoMatchRow {
            if insideDisclosure || showDefaultRow || savedCustomModel != nil { rowSeparator(insideDisclosure) }
            Text(hub.t("noMatchingModels"))
                .font(AppFont.font(.secondary))
                .foregroundStyle(p.mute)
                .frame(maxWidth: .infinity, minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading)
                .padding(.leading, insideDisclosure ? 36 : 16)
                .padding(.trailing, 16)
                .padding(.vertical, platformIsTouch ? 4 : 9)
        } else if hasEmptyCatalogRow {
            if insideDisclosure || showDefaultRow || savedCustomModel != nil { rowSeparator(insideDisclosure) }
            HStack(spacing: 8) {
                Text(hub.t("noModels")).font(AppFont.font(.secondary)).foregroundStyle(p.mute)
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
            .padding(.leading, insideDisclosure ? 36 : 16)
            .padding(.trailing, 16)
            .padding(.vertical, platformIsTouch ? 4 : 9)
        } else {
            let preferredLevel = activeThinkingMatch?.variant.level
            ForEach(Array(filtered.enumerated()), id: \.element.id) { idx, row in
                let group = row.group
                let matchesGroup = !draftModel.isEmpty && (draftModel == group.id || group.variants.contains { $0.modelId == draftModel })
                let isSelected = matchesGroup && (unifiedHarnessMode ? (draftHarness == harness.id) : (orderedHarnesses.count == 1 || draftHarness == harness.id))
                if insideDisclosure || idx > 0 || showDefaultRow || savedCustomModel != nil { rowSeparator(insideDisclosure) }
                modelOptionRow(
                    title: row.displayName,
                    subtitle: row.routePrefix.isEmpty ? nil : row.routePrefix,
                    isSelected: isSelected,
                    insideDisclosure: insideDisclosure
                ) {
                    let chosen = pickModelVariant(group, preferredLevel: preferredLevel, query: trimmedQuery)
                    selectDraft(harnessId: harness.id, model: chosen)
                }
            }
        }
        if showCustomQueryRow {
            if insideDisclosure || showDefaultRow || savedCustomModel != nil || !filtered.isEmpty { rowSeparator(insideDisclosure) }
            customQueryRow(harnessId: harness.id, insideDisclosure: insideDisclosure)
        }
    }

    private func defaultOptionRow(harnessId: String, displaySubtitle: String, insideDisclosure: Bool) -> some View {
        let isSelected = unifiedHarnessMode ? (draftHarness == harnessId && draftModel.isEmpty) : draftModel.isEmpty
        return Button {
            selectDraft(harnessId: harnessId, model: "")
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
            .frame(maxWidth: .infinity, minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading)
            .padding(.leading, insideDisclosure ? 36 : 16)
            .padding(.trailing, 16)
            .padding(.vertical, platformIsTouch ? 4 : 9)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(isSelected ? .isSelected : [])
    }

    private func customQueryRow(harnessId: String, insideDisclosure: Bool) -> some View {
        let isSelected = unifiedHarnessMode ? (draftHarness == harnessId && draftModel == trimmedQuery) : (draftModel == trimmedQuery)
        return Button {
            selectDraft(harnessId: harnessId, model: trimmedQuery)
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
            .frame(maxWidth: .infinity, minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading)
            .padding(.leading, insideDisclosure ? 36 : 16)
            .padding(.trailing, 16)
            .padding(.vertical, platformIsTouch ? 4 : 9)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(isSelected ? .isSelected : [])
    }

    private func modelOptionRow(title: String, subtitle: String?, isSelected: Bool, insideDisclosure: Bool, action: @escaping () -> Void) -> some View {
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
            .frame(maxWidth: .infinity, minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading)
            .padding(.leading, insideDisclosure ? 36 : 16)
            .padding(.trailing, 16)
            .padding(.vertical, platformIsTouch ? 4 : 9)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(isSelected ? .isSelected : [])
    }

    private func selectDraft(harnessId: String, model: String) {
        selectionFeedback += 1
        draftHarness = harnessId
        draftModel = model
        onDraftChange?(harnessId, model)
    }

    private func filteredCatalogRows(from rows: [ModelCatalogRow]) -> [ModelCatalogRow] {
        let q = trimmedQuery.lowercased()
        guard !q.isEmpty else { return rows }
        return rows.filter { $0.searchHaystack.contains(q) }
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
        let cleanInit = initialHarness.trimmingCharacters(in: .whitespacesAndNewlines)
        let targetHarness: String
        if allowFollowParent && cleanInit.isEmpty && cleanModel.isEmpty {
            targetHarness = ""
        } else if !cleanInit.isEmpty {
            targetHarness = cleanInit
        } else {
            let resolved = resolveCatalogForModel(cleanModel, harness: list.count == 1 ? list.first?.id : nil, harnesses: list, models: hub.models, modelNames: hub.modelNames)
            targetHarness = resolved.matchedHarnessId ?? (list.first?.id ?? "")
        }
        draftModel = cleanModel
        draftHarness = targetHarness
        expandedHarnesses = targetHarness.isEmpty ? [] : [targetHarness]
        searchQuery = ""
        err = ""
        onDraftChange?(draftHarness, draftModel)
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
        let cleanHarness = draftHarness.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanModel = draftModel.trimmingCharacters(in: .whitespacesAndNewlines)
        if let onSelectHarnessModel {
            onSelectHarnessModel(cleanHarness, cleanModel)
        } else {
            onSelect?(cleanModel)
        }
        if autoDismiss { dismiss() }
    }
}

extension ModelPickerSheet where HeaderOptions == EmptyView {
    init(
        title: String,
        harnesses: [HarnessInfo],
        initialHarness: String = "",
        currentModel: String,
        allowDefault: Bool = true,
        defaultModelRaw: String = "",
        unifiedHarnessMode: Bool = false,
        allowFollowParent: Bool = false,
        followParentLabel: String = "",
        followParentSub: String = "",
        accentColor: Color? = nil,
        onError: ((String) -> Void)? = nil,
        onSelect: ((String) -> Void)? = nil,
        onSelectHarnessModel: ((String, String) -> Void)? = nil
    ) {
        self.title = title
        self.harnesses = harnesses
        self.initialHarness = initialHarness
        self.currentModel = currentModel
        self.allowDefault = allowDefault
        self.defaultModelRaw = defaultModelRaw
        self.unifiedHarnessMode = unifiedHarnessMode
        self.allowFollowParent = allowFollowParent
        self.followParentLabel = followParentLabel
        self.followParentSub = followParentSub
        self.accentColor = accentColor
        self.onError = onError
        self.onSelect = onSelect
        self.onSelectHarnessModel = onSelectHarnessModel
        self.headerOptions = { EmptyView() }
    }
}

struct HarnessModelFieldRow: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact

    var title: String
    @Binding var harness: String
    @Binding var model: String
    var placeholder: String
    var allowDefault: Bool = true
    var allowFollowParent: Bool = false
    var followParentLabel: String = ""
    var followParentSub: String = ""
    var accentColor: Color? = nil
    var onChanged: ((String, String) -> Void)? = nil
    var onError: ((String) -> Void)? = nil

    @State private var showPicker = false

    private var pickerHarnesses: [HarnessInfo] {
        let installed = installedHarnessList(from: hub)
        var list: [HarnessInfo] = []
        var seen: Set<String> = []
        let primaryId = harness.trimmingCharacters(in: .whitespacesAndNewlines)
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

    var body: some View {
        let cleanHarness = harness.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanModel = model.trimmingCharacters(in: .whitespacesAndNewlines)
        let isFollowing = allowFollowParent && cleanHarness.isEmpty && cleanModel.isEmpty
        let catalog = hub.models[cleanHarness] ?? []
        let names = hub.modelNames[cleanHarness]
        let display = splitCompactModelDisplay(cleanModel, catalogModels: catalog, displayNames: names, fallback: cleanModel)
        let harnessTitle = cleanHarness.isEmpty ? "" : harnessLabelForSelection(cleanHarness, from: hub)
        let resolvedDef = cleanHarness.isEmpty ? "" : resolveHarnessDefaultModel(cleanHarness, settings: hub.settings)
        let defaultSub: String = {
            if !resolvedDef.isEmpty {
                let s = formatCompactModelSummary(resolvedDef, catalogModels: catalog, displayNames: names)
                if !s.isEmpty { return "\(hub.t("defaultModelLabel")) · \(s)" }
            }
            return placeholder
        }()
        let canClear = allowFollowParent ? (!cleanHarness.isEmpty || !cleanModel.isEmpty) : !cleanModel.isEmpty

        HStack(spacing: 6) {
            Button { showPicker = true } label: {
                HStack(spacing: 6) {
                    if isFollowing {
                        Text(followParentLabel.isEmpty ? placeholder : followParentLabel)
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(p.mute)
                            .lineLimit(1)
                            .truncationMode(.tail)
                            .layoutPriority(1)
                    } else {
                        if !cleanHarness.isEmpty {
                            HarnessIconView(id: cleanHarness, size: 15)
                            Text(harnessTitle)
                                .font(AppFont.font(.caption, weight: .semibold))
                                .foregroundStyle(p.text2)
                                .lineLimit(1)
                                .fixedSize()
                            Text("·")
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.mute)
                                .fixedSize()
                        }
                        if !cleanModel.isEmpty {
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
                            Text(defaultSub)
                                .font(AppFont.font(.secondary))
                                .foregroundStyle(p.mute)
                                .lineLimit(1)
                                .truncationMode(.tail)
                                .layoutPriority(1)
                        }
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
            .accessibilityLabel(title)
            .accessibilityValue(isFollowing ? followParentLabel : "\(harnessTitle) \(cleanModel.isEmpty ? defaultSub : display.label)")

            if canClear {
                Button {
                    if allowFollowParent {
                        harness = ""
                        model = ""
                        onChanged?("", "")
                    } else {
                        model = ""
                        onChanged?(cleanHarness, "")
                    }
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
                initialHarness: cleanHarness,
                currentModel: cleanModel,
                allowDefault: allowDefault,
                defaultModelRaw: resolvedDef,
                unifiedHarnessMode: true,
                allowFollowParent: allowFollowParent,
                followParentLabel: followParentLabel,
                followParentSub: followParentSub,
                accentColor: accentColor,
                onError: onError,
                onSelectHarnessModel: { nextH, nextM in
                    harness = nextH
                    model = nextM
                    onChanged?(nextH, nextM)
                }
            )
            .environment(\.palette, p)
            .environment(\.colorScheme, p.dark ? .dark : .light)
            .environment(\.hubCompact, compact)
        }
        .task(id: "\(cleanHarness)|\(hub.isConnected)|\(hub.modelsGeneration)") {
            guard hub.isConnected, !cleanHarness.isEmpty, (hub.models[cleanHarness] ?? []).isEmpty else { return }
            _ = try? await hub.loadModels(cleanHarness, force: false)
        }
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
        if let info = hub.settings?.harnesses?.first(where: { $0.id == trimmedH }) { return [info] }
        return [HarnessInfo(id: trimmedH, label: trimmedH, installed: true)]
    }

    var body: some View {
        let trimmedCurrent = text.trimmingCharacters(in: .whitespacesAndNewlines)
        let catalog = hub.models[harness] ?? []
        let names = hub.modelNames[harness]
        let display = splitCompactModelDisplay(trimmedCurrent, catalogModels: catalog, displayNames: names, fallback: trimmedCurrent)
        let trimmedResolvedDefault = resolvedDefaultModel.trimmingCharacters(in: .whitespacesAndNewlines)
        let defaultPlaceholderText: String = {
            guard !trimmedResolvedDefault.isEmpty else { return placeholder }
            let summary = formatCompactModelSummary(trimmedResolvedDefault, catalogModels: catalog, displayNames: names)
            return summary.isEmpty ? placeholder : "\(hub.t("defaultModelLabel")) · \(summary)"
        }()
        let sheetDefaultRaw = (defaultRowModel ?? resolvedDefaultModel).trimmingCharacters(in: .whitespacesAndNewlines)
        HStack(spacing: 6) {
            Button { showPicker = true } label: {
                HStack(spacing: 6) {
                    if !trimmedCurrent.isEmpty {
                        Text(display.label).font(AppFont.font(.secondary, weight: .medium)).foregroundStyle(p.text).lineLimit(1).truncationMode(.tail).layoutPriority(1)
                        if let lvl = display.thinkingLevel, !lvl.isEmpty {
                            Text(hub.t("thinkingLevel_\(lvl)")).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.mute).fixedSize()
                        }
                    } else {
                        Text(defaultPlaceholderText).font(AppFont.font(.secondary)).foregroundStyle(p.mute).lineLimit(1).truncationMode(.tail).layoutPriority(1)
                    }
                    Spacer(minLength: 4)
                    Image(systemName: "chevron.up.chevron.down").font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.text2).accessibilityHidden(true)
                }.frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .leading).contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .help(trimmedCurrent.isEmpty ? defaultPlaceholderText : trimmedCurrent)
            .accessibilityLabel(title)
            .accessibilityValue(trimmedCurrent.isEmpty ? defaultPlaceholderText : display.label)
            if !trimmedCurrent.isEmpty {
                Button { text = "" } label: { Image(systemName: "xmark.circle.fill").font(AppFont.font(.secondary)).foregroundStyle(p.mute).hubTouchTarget() }
                    .buttonStyle(.plain)
                    .accessibilityLabel(hub.t("clear"))
                    .help(hub.t("clear"))
            }
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 4)
        .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
        .popover(isPresented: $showPicker) {
            ModelPickerSheet(title: title, harnesses: pickerHarnesses, initialHarness: harness, currentModel: text, allowDefault: allowDefault, defaultModelRaw: sheetDefaultRaw, accentColor: accentColor, onError: onError, onSelect: { text = $0 })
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
        let resolved = resolveCatalogForModel(trimmedCurrent, harness: nil, harnesses: targets, models: hub.models, modelNames: hub.modelNames)
        let display = splitCompactModelDisplay(trimmedCurrent, catalogModels: resolved.catalog, displayNames: resolved.displayNames, fallback: trimmedCurrent)
        HStack(spacing: 6) {
            Button { showPicker = true } label: {
                HStack(spacing: 6) {
                    if !trimmedCurrent.isEmpty {
                        Text(display.label).font(AppFont.font(.secondary, weight: .medium)).foregroundStyle(p.text).lineLimit(1).truncationMode(.tail).layoutPriority(1)
                        if let lvl = display.thinkingLevel, !lvl.isEmpty {
                            Text(hub.t("thinkingLevel_\(lvl)")).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.mute).fixedSize()
                        }
                    } else {
                        Text(placeholder).font(AppFont.font(.secondary)).foregroundStyle(p.mute).lineLimit(1).truncationMode(.tail).layoutPriority(1)
                    }
                    Spacer(minLength: 4)
                    Image(systemName: "chevron.up.chevron.down").font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.text2).accessibilityHidden(true)
                }.frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .leading).contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .help(trimmedCurrent.isEmpty ? placeholder : trimmedCurrent)
            .accessibilityLabel(title)
            .accessibilityValue(trimmedCurrent.isEmpty ? placeholder : display.label)
            if !trimmedCurrent.isEmpty {
                Button { text = "" } label: { Image(systemName: "xmark.circle.fill").font(AppFont.font(.secondary)).foregroundStyle(p.mute).hubTouchTarget() }
                    .buttonStyle(.plain)
                    .accessibilityLabel(hub.t("clear"))
                    .help(hub.t("clear"))
            }
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 4)
        .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
        .popover(isPresented: $showPicker) {
            ModelPickerSheet(title: title, harnesses: targets, initialHarness: resolved.matchedHarnessId ?? defaultHarness, currentModel: text, allowDefault: allowDefault, defaultModelRaw: "", accentColor: accentColor, onError: onError, onSelect: { text = $0 })
                .environment(\.palette, p)
                .environment(\.colorScheme, p.dark ? .dark : .light)
                .environment(\.hubCompact, compact)
        }
        .task(id: "\(defaultHarness)|\(trimmedCurrent)|\(hub.isConnected)|\(hub.modelsGeneration)") {
            guard hub.isConnected else { return }
            let primaryId = defaultHarness.isEmpty ? (targets.first?.id ?? "") : defaultHarness
            if !primaryId.isEmpty, (hub.models[primaryId] ?? []).isEmpty { _ = try? await hub.loadModels(primaryId, force: false) }
            if !trimmedCurrent.isEmpty {
                for h in targets where (hub.models[h.id] ?? []).isEmpty { _ = try? await hub.loadModels(h.id, force: false) }
            }
        }
    }
}
