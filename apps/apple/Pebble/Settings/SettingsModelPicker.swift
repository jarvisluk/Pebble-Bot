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
    return ["opencode", "codebuddy", "qoder", "codex", "claude", "grok", "trae", "pi", "dsh", "agy", "copilot", "kimi", "qwen", "minimax"].map { HarnessInfo(id: $0, label: $0) }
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
    case "lesson": return hub.t("kindLesson")
    case "decision": return hub.t("kindDecision")
    case "reference": return hub.t("kindReference")
    case "profile": return hub.t("kindProfile")
    case "procedure": return hub.t("kindProcedure")
    case "episode": return hub.t("kindEpisode")
    default: return k.isEmpty ? "memory" : k
    }
}

enum ModelCardRowCorners: Equatable {
    case single, top, middle, bottom
    var radii: RectangleCornerRadii {
        switch self {
        case .single: RectangleCornerRadii(topLeading: 20, bottomLeading: 20, bottomTrailing: 20, topTrailing: 20)
        case .top: RectangleCornerRadii(topLeading: 20, bottomLeading: 0, bottomTrailing: 0, topTrailing: 20)
        case .middle: RectangleCornerRadii(topLeading: 0, bottomLeading: 0, bottomTrailing: 0, topTrailing: 0)
        case .bottom: RectangleCornerRadii(topLeading: 0, bottomLeading: 20, bottomTrailing: 20, topTrailing: 0)
        }
    }
    static func forIndex(_ idx: Int, count: Int) -> ModelCardRowCorners {
        if count <= 1 { return .single }
        if idx <= 0 { return .top }
        if idx >= count - 1 { return .bottom }
        return .middle
    }
}

struct ModelCardRowChrome<Content: View>: View {
    let corners: ModelCardRowCorners
    let showTopSeparator: Bool
    let separatorLeading: CGFloat
    let cardFill: Color
    let separatorColor: Color
    @ViewBuilder let content: Content
    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            if showTopSeparator {
                Rectangle().fill(separatorColor).frame(height: 0.5).padding(.leading, separatorLeading)
            }
            content
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(cardFill, in: UnevenRoundedRectangle(cornerRadii: corners.radii, style: .continuous))
        .padding(.horizontal, 16)
    }
}

struct ModelOptionRowView: View, Equatable {
    let identityKey: String
    let title: String
    let subtitle: String?
    let isSelected: Bool
    let insideDisclosure: Bool
    let showTopSeparator: Bool
    let corners: ModelCardRowCorners
    let accent: Color
    let textColor: Color
    let muteColor: Color
    let cardFill: Color
    let separatorColor: Color
    let isDark: Bool
    let accessibilitySize: Bool
    let actionSignature: String
    let onTap: () -> Void
    static func == (lhs: ModelOptionRowView, rhs: ModelOptionRowView) -> Bool {
        lhs.identityKey == rhs.identityKey &&
        lhs.title == rhs.title &&
        lhs.subtitle == rhs.subtitle &&
        lhs.isSelected == rhs.isSelected &&
        lhs.insideDisclosure == rhs.insideDisclosure &&
        lhs.showTopSeparator == rhs.showTopSeparator &&
        lhs.corners == rhs.corners &&
        lhs.accent == rhs.accent &&
        lhs.isDark == rhs.isDark &&
        lhs.accessibilitySize == rhs.accessibilitySize &&
        lhs.actionSignature == rhs.actionSignature
    }
    var body: some View {
        ModelCardRowChrome(corners: corners, showTopSeparator: showTopSeparator, separatorLeading: insideDisclosure ? 36 : 16, cardFill: cardFill, separatorColor: separatorColor) {
            Button(action: onTap) {
                HStack(spacing: 8) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(title).font(AppFont.font(.body, weight: isSelected ? .semibold : .regular)).foregroundStyle(textColor).lineLimit(accessibilitySize ? 2 : 1).truncationMode(.tail)
                        if let subtitle, !subtitle.isEmpty {
                            Text(subtitle).font(AppFont.font(.caption)).foregroundStyle(muteColor).lineLimit(1).truncationMode(.middle)
                        }
                    }
                    Spacer(minLength: 8)
                    if isSelected {
                        Image(systemName: "checkmark").font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(accent).accessibilityHidden(true)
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
    var followClosedLabel: String = ""
    var accentColor: Color? = nil
    var loading: Bool = false
    var externalError: String = ""
    var autoDismiss: Bool = true
    var preferredThinkingLevel: String = ""
    var actionIdentifier: String = "modelPicker.done"
    var searchIdentifier: String = "modelPicker.search"
    var onError: ((String) -> Void)? = nil
    var onDraftChange: ((String, String) -> Void)? = nil
    var onSelect: ((String) -> Void)? = nil
    var onSelectHarnessModel: ((String, String) -> Void)? = nil
    @ViewBuilder var headerOptions: () -> HeaderOptions

    @State private var seededSignature = ""
    @State private var userTouchedDraft = false
    @State private var didAutoScroll = false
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
    private var lowerQuery: String { trimmedQuery.lowercased() }
    private var separatorColor: Color { Color.primary.opacity(p.dark ? 0.11 : 0.08) }
    private var seedSignature: String {
        let cleanInit = initialHarness.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanModel = currentModel.trimmingCharacters(in: .whitespacesAndNewlines)
        let firstHarness = harnesses.first?.id ?? ""
        return "\(cleanInit)|\(cleanModel)|\(firstHarness)"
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
        for h in harnesses where seen.insert(h.id).inserted { list.append(h) }
        return list
    }

    private var activeThinkingMatch: (group: GroupedModel, variant: ModelVariant)? {
        resolveActiveThinkingMatch(
            draftHarness: draftHarness,
            draftModel: draftModel,
            orderedHarnesses: orderedHarnesses,
            allowDefault: allowDefault,
            unifiedHarnessMode: unifiedHarnessMode,
            defaultModelRaw: defaultModelRaw,
            settings: hub.settings,
            catalogIndexFor: { hub.cachedModelCatalogIndex(for: $0) }
        )
    }

    private func thinkingLevelLabel(_ level: String) -> String {
        level.isEmpty ? hub.t("defaultModelLabel") : formatThinkingLevelLabel(level, translate: { hub.t($0) })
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
            listBody
        }
        .hubClearInitialFocus()
        .frame(minWidth: compact ? nil : 340, idealWidth: compact ? nil : 370, minHeight: compact ? nil : 420, idealHeight: compact ? nil : 500)
        .onAppear { seedDraftIfNeeded() }
        .onChange(of: seedSignature) { _, _ in
            if !userTouchedDraft { seedDraftIfNeeded() }
        }
        .task(id: "\(initialHarness)|\(harnesses.map(\.id).joined(separator: ","))") { await initializeAsync() }
        .sensoryFeedback(.selection, trigger: selectionFeedback)
    }

    private enum FlatItem: Identifiable {
        case errorBanner(String)
        case optionsSection
        case followParent(isSelected: Bool)
        case primaryHeader(harness: HarnessInfo, count: Int, isLoading: Bool)
        case secondarySpacer
        case secondaryHeader(harness: HarnessInfo, count: Int, isLoading: Bool, isExpanded: Bool, isSelectedHarness: Bool, isFirst: Bool, corners: ModelCardRowCorners)
        case defaultOption(harnessId: String, displaySubtitle: String, insideDisclosure: Bool, showTopSeparator: Bool, corners: ModelCardRowCorners)
        case savedCustomModel(harnessId: String, model: String, title: String, subtitle: String?, isSelected: Bool, insideDisclosure: Bool, showTopSeparator: Bool, corners: ModelCardRowCorners)
        case loadingRow(harnessId: String, insideDisclosure: Bool, showTopSeparator: Bool, corners: ModelCardRowCorners)
        case noMatchRow(harnessId: String, insideDisclosure: Bool, showTopSeparator: Bool, corners: ModelCardRowCorners)
        case emptyCatalogRow(harnessId: String, insideDisclosure: Bool, showTopSeparator: Bool, corners: ModelCardRowCorners)
        case emptyNoModels(showTopSeparator: Bool, corners: ModelCardRowCorners)
        case modelOption(harnessId: String, row: ModelCatalogRow, isSelected: Bool, insideDisclosure: Bool, showTopSeparator: Bool, corners: ModelCardRowCorners)
        case customQueryRow(harnessId: String, insideDisclosure: Bool, showTopSeparator: Bool, corners: ModelCardRowCorners)

        var id: String {
            switch self {
            case .errorBanner: return "err"
            case .optionsSection: return "options"
            case .followParent: return "follow_parent"
            case .primaryHeader(let h, _, _): return "pri_hdr:\(h.id)"
            case .secondarySpacer: return "sec_spacer"
            case .secondaryHeader(let h, _, _, _, _, _, _): return "sec_hdr:\(h.id)"
            case .defaultOption(let hId, _, _, _, _): return "def:\(hId)"
            case .savedCustomModel(let hId, let model, _, _, _, _, _, _): return "saved:\(hId):\(model)"
            case .loadingRow(let hId, _, _, _): return "loading:\(hId)"
            case .noMatchRow(let hId, _, _, _): return "nomatch:\(hId)"
            case .emptyCatalogRow(let hId, _, _, _): return "empty:\(hId)"
            case .emptyNoModels: return "empty_none"
            case .modelOption(let hId, let row, _, _, _, _): return "row:\(hId):\(row.id)"
            case .customQueryRow(let hId, _, _, _): return "custom:\(hId)"
            }
        }
    }

    private var listBody: some View {
        let list = orderedHarnesses
        let thinkingMatch = activeThinkingMatch
        let preferredLevel = thinkingMatch?.variant.level ?? (preferredThinkingLevel.isEmpty ? nil : preferredThinkingLevel)
        let combinedErr = externalError.isEmpty ? err : externalError
        let hasCustomHeader = HeaderOptions.self != EmptyView.self
        let inAnyCatalog = !unifiedHarnessMode && !draftModel.isEmpty && list.contains { hub.cachedModelCatalogIndex(for: $0.id).match(draftModel) != nil }
        let matchesAnyExactCatalog = !unifiedHarnessMode && !lowerQuery.isEmpty && list.contains { hub.cachedModelCatalogIndex(for: $0.id).matchesExact(lowerQuery) }
        let items = buildFlatItems(
            list: list,
            hasOptionsSection: thinkingMatch != nil || hasCustomHeader,
            combinedErr: combinedErr,
            inAnyCatalog: inAnyCatalog,
            matchesAnyExactCatalog: matchesAnyExactCatalog
        )
        let selectedScrollTargetId: String? = {
            guard !draftModel.isEmpty, !draftHarness.isEmpty else { return nil }
            let isHarnessVisible = list.count == 1 || expandedHarnesses.contains(draftHarness)
            guard isHarnessVisible else { return nil }
            let idx = hub.cachedModelCatalogIndex(for: draftHarness)
            if let gid = idx.selectedGroupId(for: draftModel) {
                return "row:\(draftHarness):\(gid)"
            }
            return "saved:\(draftHarness):\(draftModel)"
        }()
        return ScrollViewReader { proxy in
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 0) {
                    ForEach(items) { item in
                        flatItemView(item, thinkingMatch: thinkingMatch, hasCustomHeader: hasCustomHeader, preferredLevel: preferredLevel)
                            .id(item.id)
                    }
                }
                .padding(.top, 8)
                .padding(.bottom, 24)
            }
            .onChange(of: selectedScrollTargetId) { _, targetId in
                guard !didAutoScroll, let targetId else { return }
                didAutoScroll = true
                proxy.scrollTo(targetId, anchor: .center)
            }
            .onAppear {
                guard !didAutoScroll, let targetId = selectedScrollTargetId else { return }
                didAutoScroll = true
                proxy.scrollTo(targetId, anchor: .center)
            }
        }
        .scrollDismissesKeyboard(.interactively)
        .hubKeyboardDoneToolbar()
        .background(p.page.ignoresSafeArea())
        .font(AppFont.font(.body))
    }

    private func buildFlatItems(
        list: [HarnessInfo],
        hasOptionsSection: Bool,
        combinedErr: String,
        inAnyCatalog: Bool,
        matchesAnyExactCatalog: Bool
    ) -> [FlatItem] {
        var items: [FlatItem] = []
        items.reserveCapacity(32)
        if !combinedErr.isEmpty {
            items.append(.errorBanner(combinedErr))
        }
        if hasOptionsSection {
            items.append(.optionsSection)
        }
        if allowFollowParent && !followParentLabel.isEmpty && matchesFollowParentRow {
            items.append(.followParent(isSelected: draftHarness.isEmpty && draftModel.isEmpty))
        }
        if list.isEmpty {
            appendEmptyHarnessItems(into: &items)
        } else if list.count == 1, let primary = list.first {
            let index = hub.cachedModelCatalogIndex(for: primary.id)
            items.append(.primaryHeader(harness: primary, count: index.rows.count, isLoading: loadingHarnesses.contains(primary.id)))
            appendHarnessModelItems(
                into: &items,
                for: primary,
                index: index,
                preFilteredRows: nil,
                isPrimary: true,
                insideDisclosure: false,
                hasNextOuterRow: false,
                singleHarness: true,
                inAnyCatalog: inAnyCatalog,
                matchesAnyExactCatalog: matchesAnyExactCatalog
            )
        } else {
            let hasQuery = !lowerQuery.isEmpty
            for (idx, harness) in list.enumerated() {
                let isFirst = idx == 0
                let isLast = idx == list.count - 1
                let index = hub.cachedModelCatalogIndex(for: harness.id)
                let isLoading = loadingHarnesses.contains(harness.id)
                let manuallyExpanded = expandedHarnesses.contains(harness.id)
                let filtered: [ModelCatalogRow]?
                let isExpanded: Bool
                if hasQuery {
                    if manuallyExpanded {
                        filtered = index.filterRows(lowerQuery: lowerQuery)
                        isExpanded = true
                    } else if index.hasAnyMatch(lowerQuery: lowerQuery) {
                        filtered = index.filterRows(lowerQuery: lowerQuery)
                        isExpanded = true
                    } else {
                        filtered = nil
                        isExpanded = false
                    }
                } else {
                    filtered = manuallyExpanded ? index.rows : nil
                    isExpanded = manuallyExpanded
                }
                let isSelectedHarness = unifiedHarnessMode ? (draftHarness == harness.id) : (!draftModel.isEmpty && draftHarness == harness.id)
                let headerCorners: ModelCardRowCorners = {
                    if isFirst && isLast && !isExpanded { return .single }
                    if isFirst { return .top }
                    if isLast && !isExpanded { return .bottom }
                    return .middle
                }()
                items.append(.secondaryHeader(
                    harness: harness,
                    count: index.rows.count,
                    isLoading: isLoading,
                    isExpanded: isExpanded,
                    isSelectedHarness: isSelectedHarness,
                    isFirst: isFirst,
                    corners: headerCorners
                ))
                if isExpanded {
                    appendHarnessModelItems(
                        into: &items,
                        for: harness,
                        index: index,
                        preFilteredRows: filtered,
                        isPrimary: isFirst,
                        insideDisclosure: true,
                        hasNextOuterRow: !isLast,
                        singleHarness: false,
                        inAnyCatalog: inAnyCatalog,
                        matchesAnyExactCatalog: matchesAnyExactCatalog
                    )
                }
            }
        }
        return items
    }

    private func appendEmptyHarnessItems(into items: inout [FlatItem]) {
        let showDefault = allowDefault && matchesDefaultRow(resolvedDefault: defaultModelRaw, displayName: "")
        let showSaved = !draftModel.isEmpty && (trimmedQuery.isEmpty || draftModel.localizedCaseInsensitiveContains(trimmedQuery))
        let showCustom = !trimmedQuery.isEmpty && trimmedQuery != draftModel
        let showEmpty = !showCustom && draftModel.isEmpty
        let total = (showDefault ? 1 : 0) + (showSaved ? 1 : 0) + (showCustom ? 1 : 0) + (showEmpty ? 1 : 0)
        let savedIdx = showDefault ? 1 : 0
        let tailIdx = savedIdx + (showSaved ? 1 : 0)
        if showDefault {
            items.append(.defaultOption(harnessId: draftHarness, displaySubtitle: "", insideDisclosure: false, showTopSeparator: false, corners: ModelCardRowCorners.forIndex(0, count: total)))
        }
        if showSaved {
            let routePrefix = splitModelRoutePrefix(draftModel).prefix
            items.append(.savedCustomModel(
                harnessId: draftHarness,
                model: draftModel,
                title: formatModelDisplayName(draftModel),
                subtitle: routePrefix.isEmpty ? nil : routePrefix,
                isSelected: true,
                insideDisclosure: false,
                showTopSeparator: showDefault,
                corners: ModelCardRowCorners.forIndex(savedIdx, count: total)
            ))
        }
        if showCustom {
            items.append(.customQueryRow(harnessId: draftHarness, insideDisclosure: false, showTopSeparator: tailIdx > 0, corners: ModelCardRowCorners.forIndex(tailIdx, count: total)))
        } else if showEmpty {
            items.append(.emptyNoModels(showTopSeparator: tailIdx > 0, corners: ModelCardRowCorners.forIndex(tailIdx, count: total)))
        }
    }

    private func appendHarnessModelItems(
        into items: inout [FlatItem],
        for harness: HarnessInfo,
        index: ModelCatalogIndex,
        preFilteredRows: [ModelCatalogRow]?,
        isPrimary: Bool,
        insideDisclosure: Bool,
        hasNextOuterRow: Bool,
        singleHarness: Bool,
        inAnyCatalog: Bool,
        matchesAnyExactCatalog: Bool
    ) {
        let rows = index.rows
        let names = hub.modelNames[harness.id]
        let filtered = preFilteredRows ?? index.filterRows(lowerQuery: lowerQuery)
        let isLoading = loadingHarnesses.contains(harness.id)
        let perHarnessDef = unifiedHarnessMode
            ? resolveHarnessDefaultModel(harness.id, settings: hub.settings)
            : defaultModelRaw.trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedDefaultDisplay = perHarnessDef.isEmpty ? "" : hub.cachedCompactModelSummary(rawModel: perHarnessDef, harnessId: harness.id)
        let showDefaultRow = allowDefault && (unifiedHarnessMode || isPrimary) && matchesDefaultRow(resolvedDefault: perHarnessDef, displayName: resolvedDefaultDisplay)
        let savedCustomModel: String? = {
            if unifiedHarnessMode {
                guard draftHarness == harness.id, !draftModel.isEmpty, index.match(draftModel) == nil else { return nil }
                let display = formatModelDisplayName(draftModel, displayNames: names)
                if trimmedQuery.isEmpty || draftModel.localizedCaseInsensitiveContains(trimmedQuery) || display.localizedCaseInsensitiveContains(trimmedQuery) { return draftModel }
                return nil
            } else {
                guard isPrimary, !draftModel.isEmpty, !inAnyCatalog else { return nil }
                let display = formatModelDisplayName(draftModel, displayNames: names)
                if trimmedQuery.isEmpty || draftModel.localizedCaseInsensitiveContains(trimmedQuery) || display.localizedCaseInsensitiveContains(trimmedQuery) { return draftModel }
                return nil
            }
        }()
        let isTargetForCustom = unifiedHarnessMode
            ? ((draftHarness == harness.id) || (draftHarness.isEmpty && isPrimary))
            : isPrimary
        let matchesExact = unifiedHarnessMode ? index.matchesExact(lowerQuery) : matchesAnyExactCatalog
        let showCustomQueryRow = isTargetForCustom && !trimmedQuery.isEmpty && !matchesExact && savedCustomModel != trimmedQuery
        let hasLoadingRow = isLoading && rows.isEmpty
        let hasNoMatchRow = !hasLoadingRow && filtered.isEmpty && !trimmedQuery.isEmpty && !showDefaultRow && savedCustomModel == nil
        let hasEmptyCatalogRow = !hasLoadingRow && rows.isEmpty && trimmedQuery.isEmpty
        let mainRowCount = (hasLoadingRow || hasNoMatchRow || hasEmptyCatalogRow) ? 1 : filtered.count
        let totalInnerRows = (showDefaultRow ? 1 : 0) + (savedCustomModel != nil ? 1 : 0) + mainRowCount + (showCustomQueryRow ? 1 : 0)
        let savedOffset = showDefaultRow ? 1 : 0
        let mainOffset = savedOffset + (savedCustomModel != nil ? 1 : 0)
        let customOffset = mainOffset + mainRowCount
        let rowCorners: (Int) -> ModelCardRowCorners = { idx in
            let isFirst = !insideDisclosure && idx == 0
            let isLast = !hasNextOuterRow && idx == totalInnerRows - 1
            if isFirst && isLast { return .single }
            if isFirst { return .top }
            if isLast { return .bottom }
            return .middle
        }
        let selectedGroupId = (singleHarness || draftHarness == harness.id) ? index.selectedGroupId(for: draftModel) : nil
        if showDefaultRow {
            items.append(.defaultOption(harnessId: harness.id, displaySubtitle: resolvedDefaultDisplay, insideDisclosure: insideDisclosure, showTopSeparator: insideDisclosure, corners: rowCorners(0)))
        }
        if let customModel = savedCustomModel {
            let routePrefix = splitModelRoutePrefix(customModel).prefix
            let isSel = unifiedHarnessMode ? (draftHarness == harness.id && draftModel == customModel) : (draftModel == customModel)
            items.append(.savedCustomModel(
                harnessId: harness.id,
                model: customModel,
                title: formatModelDisplayName(customModel, displayNames: names),
                subtitle: routePrefix.isEmpty ? nil : routePrefix,
                isSelected: isSel,
                insideDisclosure: insideDisclosure,
                showTopSeparator: insideDisclosure || showDefaultRow,
                corners: rowCorners(savedOffset)
            ))
        }
        if hasLoadingRow {
            items.append(.loadingRow(harnessId: harness.id, insideDisclosure: insideDisclosure, showTopSeparator: insideDisclosure || mainOffset > 0, corners: rowCorners(mainOffset)))
        } else if hasNoMatchRow {
            items.append(.noMatchRow(harnessId: harness.id, insideDisclosure: insideDisclosure, showTopSeparator: insideDisclosure || mainOffset > 0, corners: rowCorners(mainOffset)))
        } else if hasEmptyCatalogRow {
            items.append(.emptyCatalogRow(harnessId: harness.id, insideDisclosure: insideDisclosure, showTopSeparator: insideDisclosure || mainOffset > 0, corners: rowCorners(mainOffset)))
        } else {
            items.reserveCapacity(items.count + filtered.count)
            for (idx, row) in filtered.enumerated() {
                items.append(.modelOption(
                    harnessId: harness.id,
                    row: row,
                    isSelected: selectedGroupId == row.id,
                    insideDisclosure: insideDisclosure,
                    showTopSeparator: insideDisclosure || mainOffset > 0 || idx > 0,
                    corners: rowCorners(mainOffset + idx)
                ))
            }
        }
        if showCustomQueryRow {
            items.append(.customQueryRow(harnessId: harness.id, insideDisclosure: insideDisclosure, showTopSeparator: insideDisclosure || customOffset > 0, corners: rowCorners(customOffset)))
        }
    }

    @ViewBuilder
    private func flatItemView(
        _ item: FlatItem,
        thinkingMatch: (group: GroupedModel, variant: ModelVariant)?,
        hasCustomHeader: Bool,
        preferredLevel: String?
    ) -> some View {
        switch item {
        case .errorBanner(let combinedErr):
            ModelCardRowChrome(corners: .single, showTopSeparator: false, separatorLeading: 16, cardFill: p.formCard, separatorColor: separatorColor) {
                StatusText(text: combinedErr, error: true).padding(.horizontal, 16).padding(.vertical, platformIsTouch ? 8 : 11)
            }.padding(.bottom, 16)
        case .optionsSection:
            VStack(alignment: .leading, spacing: 0) {
                Text(hub.t("chatSettingsOptions")).font(AppFont.sectionHeader).foregroundStyle(p.mute).padding(.horizontal, 32).padding(.bottom, 7)
                ModelCardRowChrome(corners: .single, showTopSeparator: false, separatorLeading: 16, cardFill: p.formCard, separatorColor: separatorColor) {
                    VStack(alignment: .leading, spacing: 0) {
                        if let match = thinkingMatch {
                            HubMenuPicker(
                                title: hub.t("thinkingLevel"),
                                selection: Binding(
                                    get: { match.variant.modelId },
                                    set: { next in
                                        userTouchedDraft = true
                                        draftModel = next
                                        onDraftChange?(draftHarness, next)
                                    }
                                ),
                                options: match.group.variants.map { ($0.modelId, thinkingLevelLabel($0.level)) }
                            )
                            .frame(maxWidth: .infinity, minHeight: platformIsTouch ? 40 : 0, alignment: .leading)
                            .padding(.horizontal, 16).padding(.vertical, platformIsTouch ? 4 : 11)
                        }
                        if hasCustomHeader {
                            if thinkingMatch != nil {
                                Rectangle().fill(separatorColor).frame(height: 0.5).padding(.leading, 16)
                            }
                            headerOptions()
                        }
                    }
                }.padding(.bottom, 22)
            }
        case .followParent(let isSelected):
            ModelCardRowChrome(corners: .single, showTopSeparator: false, separatorLeading: 16, cardFill: p.formCard, separatorColor: separatorColor) {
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
                    .padding(.horizontal, 16)
                    .padding(.vertical, platformIsTouch ? 4 : 9)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(isSelected ? .isSelected : [])
            }.padding(.bottom, 16)
        case .primaryHeader(let harness, let count, let isLoading):
            HStack(spacing: 6) {
                HarnessIconView(id: harness.id, size: 16)
                Text(harness.title)
                if count > 0 { Text("\(count)").font(AppFont.font(.caption)) }
                Spacer(minLength: 6)
                if isLoading { ProgressView().controlSize(platformInlineProgressControlSize) } else {
                    Button {
                        Task { await loadModels(for: harness.id, force: true) }
                    } label: { Image(systemName: "arrow.clockwise").font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.mute).hubTouchTarget() }
                    .buttonStyle(.plain)
                    .accessibilityLabel(hub.t("refresh")).help(hub.t("refresh"))
                }
            }
            .font(AppFont.sectionHeader).foregroundStyle(p.mute)
            .padding(.horizontal, 32).padding(.bottom, 7)
        case .secondarySpacer:
            Color.clear.frame(height: 22)
        case .secondaryHeader(let harness, let count, let isLoading, let isExpanded, let isSelectedHarness, let isFirst, let corners):
            ModelCardRowChrome(corners: corners, showTopSeparator: !isFirst, separatorLeading: 16, cardFill: p.formCard, separatorColor: separatorColor) {
                HStack(spacing: 4) {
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
                            if count > 0 { Text("\(count)").font(AppFont.font(.caption)).foregroundStyle(p.mute) }
                            Spacer(minLength: 6)
                        }
                        .frame(maxWidth: .infinity, minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading)
                        .padding(.leading, 16)
                        .padding(.trailing, (isLoading || isExpanded) ? 4 : 16)
                        .padding(.vertical, platformIsTouch ? 4 : 10)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityAddTraits(.isButton)
                    if isLoading {
                        ProgressView()
                            .controlSize(platformInlineProgressControlSize)
                            .padding(.trailing, 16)
                    } else if isExpanded {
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
                        .padding(.trailing, 8)
                    }
                }
            }
        case .defaultOption(let harnessId, let displaySubtitle, let insideDisclosure, let showTopSeparator, let corners):
            defaultOptionRow(harnessId: harnessId, displaySubtitle: displaySubtitle, insideDisclosure: insideDisclosure, showTopSeparator: showTopSeparator, corners: corners)
        case .savedCustomModel(let harnessId, let model, let title, let subtitle, let isSelected, let insideDisclosure, let showTopSeparator, let corners):
            ModelOptionRowView(
                identityKey: "saved:\(harnessId):\(model)",
                title: title,
                subtitle: subtitle,
                isSelected: isSelected,
                insideDisclosure: insideDisclosure,
                showTopSeparator: showTopSeparator,
                corners: corners,
                accent: accent,
                textColor: p.text,
                muteColor: p.mute,
                cardFill: p.formCard,
                separatorColor: separatorColor,
                isDark: p.dark,
                accessibilitySize: dynamicTypeSize.isAccessibilitySize,
                actionSignature: "\(harnessId)|\(model)"
            ) {
                selectDraft(harnessId: harnessId, model: model)
            }.equatable()
        case .loadingRow(_, let insideDisclosure, let showTopSeparator, let corners):
            ModelCardRowChrome(corners: corners, showTopSeparator: showTopSeparator, separatorLeading: insideDisclosure ? 36 : 16, cardFill: p.formCard, separatorColor: separatorColor) {
                HStack(spacing: 8) {
                    ProgressView().controlSize(platformInlineProgressControlSize)
                    Text(hub.t("loading")).font(AppFont.font(.secondary)).foregroundStyle(p.mute)
                }.frame(maxWidth: .infinity, minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading).padding(.leading, insideDisclosure ? 36 : 16).padding(.trailing, 16).padding(.vertical, platformIsTouch ? 4 : 9)
            }
        case .noMatchRow(_, let insideDisclosure, let showTopSeparator, let corners):
            ModelCardRowChrome(corners: corners, showTopSeparator: showTopSeparator, separatorLeading: insideDisclosure ? 36 : 16, cardFill: p.formCard, separatorColor: separatorColor) {
                Text(hub.t("noMatchingModels")).font(AppFont.font(.secondary)).foregroundStyle(p.mute).frame(maxWidth: .infinity, minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading).padding(.leading, insideDisclosure ? 36 : 16).padding(.trailing, 16).padding(.vertical, platformIsTouch ? 4 : 9)
            }
        case .emptyCatalogRow(let harnessId, let insideDisclosure, let showTopSeparator, let corners):
            ModelCardRowChrome(corners: corners, showTopSeparator: showTopSeparator, separatorLeading: insideDisclosure ? 36 : 16, cardFill: p.formCard, separatorColor: separatorColor) {
                HStack(spacing: 8) {
                    Text(hub.t("noModels")).font(AppFont.font(.secondary)).foregroundStyle(p.mute)
                    Spacer(minLength: 8)
                    Button {
                        Task { await loadModels(for: harnessId, force: true) }
                    } label: { Label(hub.t("refresh"), systemImage: "arrow.clockwise").font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.text2).frame(minHeight: platformMinHitTarget).contentShape(Rectangle()) }
                    .buttonStyle(.plain)
                }.padding(.leading, insideDisclosure ? 36 : 16).padding(.trailing, 16).padding(.vertical, platformIsTouch ? 4 : 9)
            }
        case .emptyNoModels(let showTopSeparator, let corners):
            ModelCardRowChrome(corners: corners, showTopSeparator: showTopSeparator, separatorLeading: 16, cardFill: p.formCard, separatorColor: separatorColor) {
                Text(hub.t("noModels")).font(AppFont.font(.secondary)).foregroundStyle(p.mute).padding(.horizontal, 16).padding(.vertical, platformIsTouch ? 8 : 11)
            }
        case .modelOption(let harnessId, let row, let isSelected, let insideDisclosure, let showTopSeparator, let corners):
            ModelOptionRowView(
                identityKey: "row:\(harnessId):\(row.id)",
                title: row.displayName,
                subtitle: row.routePrefix.isEmpty ? nil : row.routePrefix,
                isSelected: isSelected,
                insideDisclosure: insideDisclosure,
                showTopSeparator: showTopSeparator,
                corners: corners,
                accent: accent,
                textColor: p.text,
                muteColor: p.mute,
                cardFill: p.formCard,
                separatorColor: separatorColor,
                isDark: p.dark,
                accessibilitySize: dynamicTypeSize.isAccessibilitySize,
                actionSignature: "\(harnessId)|\(row.id)|\(preferredLevel ?? "")|\(trimmedQuery)"
            ) {
                let chosen = pickModelVariant(row.group, preferredLevel: preferredLevel, query: trimmedQuery)
                selectDraft(harnessId: harnessId, model: chosen)
            }.equatable()
        case .customQueryRow(let harnessId, let insideDisclosure, let showTopSeparator, let corners):
            customQueryRow(harnessId: harnessId, insideDisclosure: insideDisclosure, showTopSeparator: showTopSeparator, corners: corners)
        }
    }

    private var matchesFollowParentRow: Bool {
        let q = trimmedQuery
        if q.isEmpty { return true }
        return followParentLabel.localizedCaseInsensitiveContains(q) || followParentSub.localizedCaseInsensitiveContains(q)
    }

    private func defaultOptionRow(harnessId: String, displaySubtitle: String, insideDisclosure: Bool, showTopSeparator: Bool, corners: ModelCardRowCorners) -> some View {
        let isSelected = unifiedHarnessMode ? (draftHarness == harnessId && draftModel.isEmpty) : draftModel.isEmpty
        return ModelCardRowChrome(corners: corners, showTopSeparator: showTopSeparator, separatorLeading: insideDisclosure ? 36 : 16, cardFill: p.formCard, separatorColor: separatorColor) {
            Button { selectDraft(harnessId: unifiedHarnessMode ? harnessId : draftHarness, model: "") } label: {
                HStack(spacing: 8) {
                    Text(hub.t("defaultModelLabel")).font(AppFont.font(.body, weight: isSelected ? .semibold : .regular)).foregroundStyle(p.text).lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1)
                    if !displaySubtitle.isEmpty { Text(displaySubtitle).font(AppFont.font(.caption)).foregroundStyle(p.mute).lineLimit(1).truncationMode(.tail) }
                    Spacer(minLength: 8)
                    if isSelected { Image(systemName: "checkmark").font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(accent).accessibilityHidden(true) }
                }.frame(maxWidth: .infinity, minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading).padding(.leading, insideDisclosure ? 36 : 16).padding(.trailing, 16).padding(.vertical, platformIsTouch ? 4 : 9).contentShape(Rectangle())
            }.buttonStyle(.plain).accessibilityAddTraits(isSelected ? .isSelected : [])
        }
    }

    private func customQueryRow(harnessId: String, insideDisclosure: Bool, showTopSeparator: Bool, corners: ModelCardRowCorners) -> some View {
        let isSelected = unifiedHarnessMode ? (draftHarness == harnessId && draftModel == trimmedQuery) : (draftModel == trimmedQuery)
        return ModelCardRowChrome(corners: corners, showTopSeparator: showTopSeparator, separatorLeading: insideDisclosure ? 36 : 16, cardFill: p.formCard, separatorColor: separatorColor) {
            Button { selectDraft(harnessId: harnessId, model: trimmedQuery) } label: {
                HStack(spacing: 8) {
                    Image(systemName: "plus.circle").font(AppFont.font(.secondary)).foregroundStyle(accent).accessibilityHidden(true)
                    Text(hub.t("useCustomModel", ["model": trimmedQuery])).font(AppFont.font(.secondary, weight: .medium)).foregroundStyle(p.text).lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1).truncationMode(.middle)
                    Spacer(minLength: 8)
                    if isSelected { Image(systemName: "checkmark").font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(accent).accessibilityHidden(true) }
                }.frame(maxWidth: .infinity, minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading).padding(.leading, insideDisclosure ? 36 : 16).padding(.trailing, 16).padding(.vertical, platformIsTouch ? 4 : 9).contentShape(Rectangle())
            }.buttonStyle(.plain).accessibilityAddTraits(isSelected ? .isSelected : [])
        }
    }

    private func selectDraft(harnessId: String, model: String) {
        userTouchedDraft = true
        selectionFeedback += 1
        draftHarness = harnessId
        draftModel = model
        onDraftChange?(harnessId, model)
    }

    private func filteredCatalogRows(from rows: [ModelCatalogRow]) -> [ModelCatalogRow] {
        let q = lowerQuery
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
        guard !userTouchedDraft else { return }
        let sig = seedSignature
        guard seededSignature != sig else { return }
        seededSignature = sig
        let list = orderedHarnesses
        let seeded = resolveModelPickerSeed(
            initialHarness: initialHarness,
            currentModel: currentModel,
            orderedHarnesses: list,
            allowFollowParent: allowFollowParent,
            resolveCatalog: { rawModel, h, harnesses in
                hub.cachedResolveCatalogForModel(rawModel, harness: h, harnesses: harnesses).matchedHarnessId
            }
        )
        let prevHarness = draftHarness
        let prevModel = draftModel
        draftModel = seeded.model
        draftHarness = seeded.harness
        expandedHarnesses = seeded.harness.isEmpty ? [] : [seeded.harness]
        didAutoScroll = false
        searchQuery = ""
        err = ""
        if prevHarness != seeded.harness || prevModel != seeded.model {
            onDraftChange?(seeded.harness, seeded.model)
        }
    }

    private func initializeAsync() async {
        seedDraftIfNeeded()
        let targetHarness = draftHarness.isEmpty ? (orderedHarnesses.first?.id ?? "") : draftHarness
        if !targetHarness.isEmpty {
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
    var followClosedLabel: String = ""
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
        let display = hub.cachedCompactModelDisplay(rawModel: cleanModel, harnessId: cleanHarness, fallback: cleanModel)
        let harnessTitle = cleanHarness.isEmpty ? "" : harnessLabelForSelection(cleanHarness, from: hub)
        let resolvedDef = cleanHarness.isEmpty ? "" : resolveHarnessDefaultModel(cleanHarness, settings: hub.settings)
        let defaultSub: String = {
            if !resolvedDef.isEmpty {
                let s = hub.cachedCompactModelSummary(rawModel: resolvedDef, harnessId: cleanHarness)
                if !s.isEmpty { return "\(hub.t("defaultModelLabel")) · \(s)" }
            }
            return placeholder
        }()
        let canClear = allowFollowParent ? (!cleanHarness.isEmpty || !cleanModel.isEmpty) : !cleanModel.isEmpty

        HStack(spacing: 6) {
            Button { showPicker = true } label: {
                HStack(spacing: 6) {
                    if isFollowing {
                        let closedText = !followClosedLabel.isEmpty ? followClosedLabel : (followParentLabel.isEmpty ? placeholder : followParentLabel)
                        Text(closedText)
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
                            let shownModelLabel = compact
                                ? formatCompactModelLabelWithLogo(display.label, harnessId: cleanHarness)
                                : display.label
                            Text(shownModelLabel)
                                .font(AppFont.font(.secondary, weight: .medium))
                                .foregroundStyle(p.text)
                                .lineLimit(1)
                                .truncationMode(.tail)
                                .layoutPriority(1)
                            if let lvl = display.thinkingLevel, !lvl.isEmpty {
                                Text(formatThinkingLevelLabel(lvl, translate: { hub.t($0) }))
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
                .frame(maxWidth: .infinity, minHeight: platformIsTouch ? 24 : platformMinHitTarget, alignment: .leading)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel(title)
            .accessibilityValue(isFollowing ? (!followClosedLabel.isEmpty ? followClosedLabel : followParentLabel) : "\(harnessTitle) \(cleanModel.isEmpty ? defaultSub : display.label)")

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
                .padding(.vertical, platformIsTouch ? -8 : 0)
                .accessibilityLabel(hub.t("clear"))
                .help(hub.t("clear"))
            }
        }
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
        let display = hub.cachedCompactModelDisplay(rawModel: trimmedCurrent, harnessId: harness, fallback: trimmedCurrent)
        let trimmedResolvedDefault = resolvedDefaultModel.trimmingCharacters(in: .whitespacesAndNewlines)
        let defaultPlaceholderText: String = {
            guard !trimmedResolvedDefault.isEmpty else { return placeholder }
            let summary = hub.cachedCompactModelSummary(rawModel: trimmedResolvedDefault, harnessId: harness)
            return summary.isEmpty ? placeholder : "\(hub.t("defaultModelLabel")) · \(summary)"
        }()
        let sheetDefaultRaw = (defaultRowModel ?? resolvedDefaultModel).trimmingCharacters(in: .whitespacesAndNewlines)
        HStack(spacing: 6) {
            Button { showPicker = true } label: {
                HStack(spacing: 6) {
                    if !trimmedCurrent.isEmpty {
                        Text(display.label).font(AppFont.font(.secondary, weight: .medium)).foregroundStyle(p.text).lineLimit(1).truncationMode(.tail).layoutPriority(1)
                        if let lvl = display.thinkingLevel, !lvl.isEmpty {
                            Text(formatThinkingLevelLabel(lvl, translate: { hub.t($0) })).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.mute).fixedSize()
                        }
                    } else {
                        Text(defaultPlaceholderText).font(AppFont.font(.secondary)).foregroundStyle(p.mute).lineLimit(1).truncationMode(.tail).layoutPriority(1)
                    }
                    Spacer(minLength: 4)
                    Image(systemName: "chevron.up.chevron.down").font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.text2).accessibilityHidden(true)
                }.frame(maxWidth: .infinity, minHeight: platformIsTouch ? 24 : platformMinHitTarget, alignment: .leading).contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .help(trimmedCurrent.isEmpty ? defaultPlaceholderText : trimmedCurrent)
            .accessibilityLabel(title)
            .accessibilityValue(trimmedCurrent.isEmpty ? defaultPlaceholderText : display.label)
            if !trimmedCurrent.isEmpty {
                Button { text = "" } label: { Image(systemName: "xmark.circle.fill").font(AppFont.font(.secondary)).foregroundStyle(p.mute).hubTouchTarget() }
                    .buttonStyle(.plain)
                    .padding(.vertical, platformIsTouch ? -8 : 0)
                    .accessibilityLabel(hub.t("clear"))
                    .help(hub.t("clear"))
            }
        }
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
        let resolved = hub.cachedResolveCatalogForModel(trimmedCurrent, harness: nil, harnesses: targets)
        let display = hub.cachedCompactModelDisplay(rawModel: trimmedCurrent, harnessId: resolved.matchedHarnessId ?? defaultHarness, fallback: trimmedCurrent)
        HStack(spacing: 6) {
            Button { showPicker = true } label: {
                HStack(spacing: 6) {
                    if !trimmedCurrent.isEmpty {
                        Text(display.label).font(AppFont.font(.secondary, weight: .medium)).foregroundStyle(p.text).lineLimit(1).truncationMode(.tail).layoutPriority(1)
                        if let lvl = display.thinkingLevel, !lvl.isEmpty {
                            Text(formatThinkingLevelLabel(lvl, translate: { hub.t($0) })).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.mute).fixedSize()
                        }
                    } else {
                        Text(placeholder).font(AppFont.font(.secondary)).foregroundStyle(p.mute).lineLimit(1).truncationMode(.tail).layoutPriority(1)
                    }
                    Spacer(minLength: 4)
                    Image(systemName: "chevron.up.chevron.down").font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.text2).accessibilityHidden(true)
                }.frame(maxWidth: .infinity, minHeight: platformIsTouch ? 24 : platformMinHitTarget, alignment: .leading).contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .help(trimmedCurrent.isEmpty ? placeholder : trimmedCurrent)
            .accessibilityLabel(title)
            .accessibilityValue(trimmedCurrent.isEmpty ? placeholder : display.label)
            if !trimmedCurrent.isEmpty {
                Button { text = "" } label: { Image(systemName: "xmark.circle.fill").font(AppFont.font(.secondary)).foregroundStyle(p.mute).hubTouchTarget() }
                    .buttonStyle(.plain)
                    .padding(.vertical, platformIsTouch ? -8 : 0)
                    .accessibilityLabel(hub.t("clear"))
                    .help(hub.t("clear"))
            }
        }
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
