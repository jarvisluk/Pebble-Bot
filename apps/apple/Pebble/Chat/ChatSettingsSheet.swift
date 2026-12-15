import SwiftUI; struct ChatRuntimeOverride: Equatable { var id: String; var harness: String?; var model: String?; var modelInherited: Bool; var permissionMode: String? }
struct ChatSettingsSheet: View {
    @Environment(HubStore.self) private var hub; @Environment(\.palette) private var p; @Environment(\.hubCompact) private var compact; @Environment(\.dismiss) private var dismiss; var botId: String; @Binding var sendErr: String; var runtimeOverride: ChatRuntimeOverride? = nil; var onCustomSave: (([String: Any]) async throws -> Void)? = nil; @State private var initializedForId = ""; @State private var origHarness = ""; @State private var origModel = ""; @State private var origModelOptions: [String: String] = [:]; @State private var origPermMode = "auto"; @State private var origWorkspaceSandbox = false; @State private var initialHarness = ""; @State private var draftHarness = ""; @State private var draftModel = ""; @State private var draftModelOptions: [String: String] = [:]; @State private var draftPermMode = "auto"; @State private var draftWorkspaceSandbox = false; @State private var draftAutoRotate = true; @State private var expandedHarnesses: Set<String> = []; @State private var loadingHarnesses: Set<String> = []; @State private var searchQuery = ""; @State private var saving = false; @State private var err = ""; @State private var selectionFeedback = 0; @State private var successFeedback = 0; @ScaledMetric(relativeTo: .caption) private var harnessDotSize: CGFloat = 6
    private static let thinkingOptionIds: Set<String> = ["effort", "thought_level", "reasoning_effort", "thinking_level", "thinking"]
    private static let knownThinkingLevels: Set<String> = ["off", "minimal", "low", "medium", "high", "xhigh", "max"]
    private var botIndex: Int { hub.bots.firstIndex { $0.id == botId } ?? -1 }; private var bot: BotStatus? { botIndex >= 0 ? hub.bots[botIndex] : nil }; private var pal: (accent: Color, text: Color, soft: Color) { p.bot(botId, botIndex, custom: bot?.color) }; private var trimmedQuery: String { searchQuery.trimmingCharacters(in: .whitespacesAndNewlines) }; private var lowerQuery: String { trimmedQuery.lowercased() }; private var separatorColor: Color { Color.primary.opacity(p.dark ? 0.11 : 0.08) }; private var orderedHarnesses: [HarnessInfo] { let installed = installedHarnessList(from: hub); var list: [HarnessInfo] = []; var seen: Set<String> = []; let primaryId = initialHarness.trimmingCharacters(in: .whitespacesAndNewlines); if !primaryId.isEmpty { if let match = hub.settings?.harnesses?.first(where: { $0.id == primaryId }) { list.append(match); seen.insert(match.id) } else { list.append(HarnessInfo(id: primaryId, label: primaryId, installed: true)); seen.insert(primaryId) } }; for h in installed where seen.insert(h.id).inserted { list.append(h) }; if list.isEmpty, let all = hub.settings?.harnesses, !all.isEmpty { return all }; return list }; private var supportedPermModes: [String] { hub.supportedPermissionModes(for: draftHarness) }; private var draftHarnessSupportsSandbox: Bool { guard let info = hub.harnessInfo(draftHarness) else { return origWorkspaceSandbox && draftHarness == origHarness }; return info.supportsNativeSandbox }
    private func isThinkingOption(_ id: String) -> Bool { Self.thinkingOptionIds.contains(id.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()) }
    private func normalizedOptions(_ opts: [String: String]?) -> [String: String] { var out: [String: String] = [:]; guard let opts else { return out }; for (k, v) in opts { let nk = k.trimmingCharacters(in: .whitespacesAndNewlines); let nv = v.trimmingCharacters(in: .whitespacesAndNewlines); if !nk.isEmpty && !nv.isEmpty { out[nk] = nv } }; return out }
    private func resolvedAutoRotate(for harnessId: String) -> Bool { let h = harnessId.trimmingCharacters(in: .whitespacesAndNewlines); if !h.isEmpty, let v = hub.settings?.sessionContext?.harnessAutoRotate?[h] { return v }; return hub.settings?.sessionContext?.autoRotate != false }
    private func optionLabel(_ opt: ModelOptionDescriptor) -> String { let key = "modelOption_\(opt.id)"; let tr = hub.t(key); if tr != key { return tr }; if isThinkingOption(opt.id) { return hub.t("thinkingLevel") }; return (opt.label ?? "").isEmpty ? opt.id : opt.label! }
    private func optionChoiceLabel(_ choice: ModelOptionChoice, isThinking: Bool) -> String { if isThinking { let low = choice.value.trimmingCharacters(in: .whitespacesAndNewlines).lowercased(); if Self.knownThinkingLevels.contains(low) { return hub.t("thinkingLevel_\(low)") } }; return (choice.label ?? "").isEmpty ? choice.value : choice.label! }
    private var activeThinkingMatch: (group: GroupedModel, variant: ModelVariant)? {
        guard !draftHarness.isEmpty else { return nil }
        let target = draftModel.isEmpty ? resolveHarnessDefaultModel(draftHarness, settings: hub.settings) : draftModel
        guard let match = hub.cachedModelCatalogIndex(for: draftHarness).match(target), match.group.hasVariants else { return nil }
        return match
    }
    private var visibleOptionDescriptors: [ModelOptionDescriptor] {
        let all = hub.harnessInfo(draftHarness)?.modelOptions ?? []
        let hasSuffixThinking = activeThinkingMatch != nil
        return all.filter { !(hasSuffixThinking && isThinkingOption($0.id)) }
    }
    private func thinkingLevelLabel(_ level: String) -> String { level.isEmpty ? hub.t("defaultModelLabel") : hub.t("thinkingLevel_\(level)") }
    var body: some View {
        HubSheetScaffold(title: hub.t("chatSettings"), onClose: { dismiss() }, actionTitle: hub.t("done"), actionDisabled: false, loading: saving, onAction: { Task { await saveAndClose() } }, actionIdentifier: "chatSettings.done", searchText: $searchQuery, searchPrompt: hub.t("findModelPh"), searchIdentifier: "chatSettings.search") { listBody }.hubClearInitialFocus().frame(minWidth: compact ? nil : 340, idealWidth: compact ? nil : 370, minHeight: compact ? nil : 420, idealHeight: compact ? nil : 500)
        .onAppear { seedDraftIfNeeded() }.task(id: runtimeOverride?.id ?? botId) { await initializeAsync() }.sensoryFeedback(.selection, trigger: selectionFeedback).sensoryFeedback(.success, trigger: successFeedback)
    }
    private var listBody: some View {
        let harnesses = orderedHarnesses
        let thinkingMatch = activeThinkingMatch
        let preferredLevel = thinkingMatch?.variant.level
        let optionDescriptors = visibleOptionDescriptors
        let showPermPicker = supportedPermModes.count > 1
        let showSandboxToggle = runtimeOverride == nil
        let showAutoRotateToggle = runtimeOverride == nil && !draftHarness.isEmpty
        let optStartIdx = thinkingMatch != nil ? 1 : 0
        let permIdx = optStartIdx + optionDescriptors.count
        let sandboxIdx = permIdx + (showPermPicker ? 1 : 0)
        let autoRotateIdx = sandboxIdx + (showSandboxToggle ? 1 : 0)
        let optionsCount = autoRotateIdx + (showAutoRotateToggle ? 1 : 0)
        return ScrollView {
            LazyVStack(alignment: .leading, spacing: 0) {
                if !err.isEmpty {
                    ModelCardRowChrome(corners: .single, showTopSeparator: false, separatorLeading: 16, cardFill: p.formCard, separatorColor: separatorColor) {
                        StatusText(text: err, error: true).padding(.horizontal, 16).padding(.vertical, platformIsTouch ? 8 : 11)
                    }.padding(.bottom, 16)
                }
                if optionsCount > 0 {
                    Text(hub.t("chatSettingsOptions")).font(AppFont.sectionHeader).foregroundStyle(p.mute).padding(.horizontal, 32).padding(.bottom, 7)
                    if let match = thinkingMatch {
                        ModelCardRowChrome(corners: ModelCardRowCorners.forIndex(0, count: optionsCount), showTopSeparator: false, separatorLeading: 16, cardFill: p.formCard, separatorColor: separatorColor) {
                            HubMenuPicker(title: hub.t("thinkingLevel"), selection: Binding(get: { match.variant.modelId }, set: { draftModel = $0 }), options: match.group.variants.map { ($0.modelId, thinkingLevelLabel($0.level)) })
                                .frame(maxWidth: .infinity, minHeight: platformIsTouch ? 40 : 0, alignment: .leading)
                                .padding(.horizontal, 16).padding(.vertical, platformIsTouch ? 4 : 11)
                        }
                    }
                    ForEach(Array(optionDescriptors.enumerated()), id: \.element.id) { idx, opt in
                        let rowIdx = optStartIdx + idx
                        ModelCardRowChrome(corners: ModelCardRowCorners.forIndex(rowIdx, count: optionsCount), showTopSeparator: rowIdx > 0, separatorLeading: 16, cardFill: p.formCard, separatorColor: separatorColor) {
                            if opt.kind == "boolean" {
                                Toggle(optionLabel(opt), isOn: Binding(get: { (draftModelOptions[opt.id] ?? "").lowercased() == "true" }, set: { if $0 { draftModelOptions[opt.id] = "true" } else { draftModelOptions.removeValue(forKey: opt.id) } })).tint(p.sageInk)
                                    .frame(maxWidth: .infinity, minHeight: platformIsTouch ? 40 : 0, alignment: .leading)
                                    .padding(.horizontal, 16).padding(.vertical, platformIsTouch ? 6 : 11)
                            } else {
                                let thinkingOpt = isThinkingOption(opt.id)
                                let menuOptions: [(String, String)] = [("", hub.t("defaultModelLabel"))] + (opt.choices ?? []).map { ($0.value, optionChoiceLabel($0, isThinking: thinkingOpt)) }
                                HubMenuPicker(title: optionLabel(opt), selection: Binding(get: { draftModelOptions[opt.id] ?? "" }, set: { if $0.isEmpty { draftModelOptions.removeValue(forKey: opt.id) } else { draftModelOptions[opt.id] = $0 } }), options: menuOptions)
                                    .frame(maxWidth: .infinity, minHeight: platformIsTouch ? 40 : 0, alignment: .leading)
                                    .padding(.horizontal, 16).padding(.vertical, platformIsTouch ? 4 : 11)
                            }
                        }
                    }
                    if showPermPicker {
                        let activePerm = hub.clampPermissionMode(draftPermMode, harnessId: draftHarness)
                        ModelCardRowChrome(corners: ModelCardRowCorners.forIndex(permIdx, count: optionsCount), showTopSeparator: permIdx > 0, separatorLeading: 16, cardFill: p.formCard, separatorColor: separatorColor) {
                            HubMenuPicker(title: hub.t("permMode"), selection: Binding(get: { activePerm }, set: { draftPermMode = $0 }), options: supportedPermModes.map { ($0, hub.t("permMode_\($0)")) })
                                .frame(maxWidth: .infinity, minHeight: platformIsTouch ? 40 : 0, alignment: .leading)
                                .padding(.horizontal, 16).padding(.vertical, platformIsTouch ? 4 : 11)
                        }
                    }
                    if showSandboxToggle {
                        let supportsSandbox = draftHarnessSupportsSandbox
                        ModelCardRowChrome(corners: ModelCardRowCorners.forIndex(sandboxIdx, count: optionsCount), showTopSeparator: sandboxIdx > 0, separatorLeading: 16, cardFill: p.formCard, separatorColor: separatorColor) {
                            VStack(alignment: .leading, spacing: 3) {
                                Toggle(hub.t("botWorkspaceSandbox"), isOn: Binding(get: { supportsSandbox && draftWorkspaceSandbox }, set: { draftWorkspaceSandbox = $0 })).tint(p.sageInk).disabled(!supportsSandbox)
                                Text(hub.t(supportsSandbox ? "botWorkspaceSandboxHint" : "botWorkspaceSandboxUnsupported")).font(AppFont.font(.caption)).foregroundStyle(p.mute).fixedSize(horizontal: false, vertical: true)
                            }
                            .frame(maxWidth: .infinity, minHeight: platformIsTouch ? 40 : 0, alignment: .leading)
                            .padding(.horizontal, 16).padding(.vertical, platformIsTouch ? 6 : 11)
                        }
                    }
                    if showAutoRotateToggle {
                        let hLabel = hub.harnessInfo(draftHarness)?.title ?? draftHarness
                        ModelCardRowChrome(corners: ModelCardRowCorners.forIndex(autoRotateIdx, count: optionsCount), showTopSeparator: autoRotateIdx > 0, separatorLeading: 16, cardFill: p.formCard, separatorColor: separatorColor) {
                            VStack(alignment: .leading, spacing: 3) {
                                Toggle(hub.t("harnessAutoRotate"), isOn: $draftAutoRotate).tint(p.sageInk)
                                Text(hub.t("harnessAutoRotateHint", ["harness": hLabel])).font(AppFont.font(.caption)).foregroundStyle(p.mute).fixedSize(horizontal: false, vertical: true)
                            }
                            .frame(maxWidth: .infinity, minHeight: platformIsTouch ? 40 : 0, alignment: .leading)
                            .padding(.horizontal, 16).padding(.vertical, platformIsTouch ? 6 : 11)
                        }
                    }
                    Color.clear.frame(height: 22)
                }
                if let primary = harnesses.first {
                    primaryHarnessRows(primary, preferredLevel: preferredLevel)
                }
                if harnesses.count > 1 {
                    Color.clear.frame(height: 22)
                    let secondaryList = Array(harnesses.dropFirst())
                    ForEach(Array(secondaryList.enumerated()), id: \.element.id) { secIdx, harness in
                        secondaryHarnessRows(harness, isFirstSecondary: secIdx == 0, isLastSecondary: secIdx == secondaryList.count - 1, preferredLevel: preferredLevel)
                    }
                }
            }
            .padding(.top, 8)
            .padding(.bottom, 24)
        }
        .scrollDismissesKeyboard(.interactively)
        .hubKeyboardDoneToolbar()
        .background(p.page.ignoresSafeArea())
        .font(AppFont.font(.body))
    }
    @ViewBuilder private func primaryHarnessRows(_ harness: HarnessInfo, preferredLevel: String?) -> some View {
        let index = hub.cachedModelCatalogIndex(for: harness.id)
        let isLoading = loadingHarnesses.contains(harness.id)
        HStack(spacing: 6) {
            HarnessIconView(id: harness.id, size: 16)
            Text(harness.title)
            if !index.rows.isEmpty { Text("\(index.rows.count)").font(AppFont.font(.caption)) }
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
        harnessModelRows(for: harness, index: index, isPrimary: true, insideDisclosure: false, hasNextOuterRow: false, preferredLevel: preferredLevel)
    }
    @ViewBuilder private func secondaryHarnessRows(_ harness: HarnessInfo, isFirstSecondary: Bool, isLastSecondary: Bool, preferredLevel: String?) -> some View {
        let index = hub.cachedModelCatalogIndex(for: harness.id)
        let filtered = filteredCatalogRows(from: index.rows)
        let isLoading = loadingHarnesses.contains(harness.id)
        let autoExpandForSearch = !trimmedQuery.isEmpty && !filtered.isEmpty
        let isExpanded = expandedHarnesses.contains(harness.id) || autoExpandForSearch
        let isSelectedHarness = draftHarness == harness.id
        let headerCorners: ModelCardRowCorners = {
            if isFirstSecondary && isLastSecondary && !isExpanded { return .single }
            if isFirstSecondary { return .top }
            if isLastSecondary && !isExpanded { return .bottom }
            return .middle
        }()
        ModelCardRowChrome(corners: headerCorners, showTopSeparator: !isFirstSecondary, separatorLeading: 16, cardFill: p.formCard, separatorColor: separatorColor) {
            Button {
                let next = !isExpanded
                if next {
                    expandedHarnesses.insert(harness.id)
                    if (hub.models[harness.id] ?? []).isEmpty { Task { await loadModels(for: harness.id, force: false) } }
                } else {
                    expandedHarnesses.remove(harness.id)
                }
            } label: {
                HStack(spacing: 8) {
                    Image(systemName: "chevron.right").font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.mute).rotationEffect(.degrees(isExpanded ? 90 : 0)).frame(width: 12).accessibilityHidden(true)
                    HarnessIconView(id: harness.id, size: 18)
                    Text(harness.title).font(AppFont.font(.body, weight: isSelectedHarness ? .semibold : .regular)).foregroundStyle(p.text).lineLimit(1)
                    if isSelectedHarness { let dot = min(harnessDotSize, 10); Circle().fill(pal.accent).frame(width: dot, height: dot).accessibilityHidden(true) }
                    if !index.rows.isEmpty { Text("\(index.rows.count)").font(AppFont.font(.caption)).foregroundStyle(p.mute) }
                    Spacer(minLength: 6)
                    if isLoading { ProgressView().controlSize(platformInlineProgressControlSize) }
                }.frame(maxWidth: .infinity, minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading).padding(.horizontal, 16).padding(.vertical, platformIsTouch ? 4 : 10).contentShape(Rectangle())
            }.buttonStyle(.plain).accessibilityAddTraits(.isButton)
        }
        if isExpanded {
            harnessModelRows(for: harness, index: index, isPrimary: false, insideDisclosure: true, hasNextOuterRow: !isLastSecondary, preferredLevel: preferredLevel)
        }
    }
    @ViewBuilder private func harnessModelRows(for harness: HarnessInfo, index: ModelCatalogIndex, isPrimary: Bool, insideDisclosure: Bool, hasNextOuterRow: Bool, preferredLevel: String?) -> some View {
        let rows = index.rows
        let names = hub.modelNames[harness.id]
        let filtered = filteredCatalogRows(from: rows)
        let isLoading = loadingHarnesses.contains(harness.id)
        let resolvedDefault = resolveHarnessDefaultModel(harness.id, settings: hub.settings)
        let resolvedDefaultDisplay = resolvedDefault.isEmpty ? "" : hub.cachedCompactModelSummary(rawModel: resolvedDefault, harnessId: harness.id)
        let showDefaultRow = matchesDefaultRow(resolvedDefault: resolvedDefault, displayName: resolvedDefaultDisplay)
        let savedCustomModel: String? = {
            guard draftHarness == harness.id, !draftModel.isEmpty, index.match(draftModel) == nil else { return nil }; let display = formatModelDisplayName(draftModel, displayNames: names)
            if trimmedQuery.isEmpty || draftModel.localizedCaseInsensitiveContains(trimmedQuery) || display.localizedCaseInsensitiveContains(trimmedQuery) { return draftModel }
            return nil
        }()
        let isTargetForCustom = (draftHarness == harness.id) || (draftHarness.isEmpty && isPrimary)
        let matchesExactCatalog = index.matchesExact(lowerQuery)
        let showCustomQueryRow = isTargetForCustom && !trimmedQuery.isEmpty && !matchesExactCatalog && savedCustomModel != trimmedQuery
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
        let selectedGroupId = (draftHarness == harness.id) ? index.selectedGroupId(for: draftModel) : nil
        if showDefaultRow {
            let isSelected = draftHarness == harness.id && draftModel.isEmpty
            ModelCardRowChrome(corners: rowCorners(0), showTopSeparator: insideDisclosure, separatorLeading: insideDisclosure ? 36 : 16, cardFill: p.formCard, separatorColor: separatorColor) {
                Button { selectModel(harnessId: harness.id, model: "") } label: {
                    HStack(spacing: 8) {
                        Text(hub.t("defaultModelLabel")).font(AppFont.font(.body, weight: isSelected ? .semibold : .regular)).foregroundStyle(p.text).lineLimit(1).layoutPriority(1)
                        if !resolvedDefaultDisplay.isEmpty { Text(resolvedDefaultDisplay).font(AppFont.font(.caption)).foregroundStyle(p.mute).lineLimit(1).truncationMode(.tail) }
                        Spacer(minLength: 8)
                        if isSelected { Image(systemName: "checkmark").font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(pal.accent) }
                    }.frame(maxWidth: .infinity, minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading).padding(.leading, insideDisclosure ? 36 : 16).padding(.trailing, 16).padding(.vertical, platformIsTouch ? 4 : 9).contentShape(Rectangle())
                }.buttonStyle(.plain).accessibilityAddTraits(isSelected ? .isSelected : [])
            }
        }
        if let customModel = savedCustomModel {
            let routePrefix = splitModelRoutePrefix(customModel).prefix
            ModelOptionRowView(title: formatModelDisplayName(customModel, displayNames: names), subtitle: routePrefix.isEmpty ? nil : routePrefix, isSelected: draftHarness == harness.id && draftModel == customModel, insideDisclosure: insideDisclosure, showTopSeparator: insideDisclosure || showDefaultRow, corners: rowCorners(savedOffset), accent: pal.accent, textColor: p.text, muteColor: p.mute, cardFill: p.formCard, separatorColor: separatorColor, accessibilitySize: false) { selectModel(harnessId: harness.id, model: customModel) }.equatable()
        }
        if hasLoadingRow {
            ModelCardRowChrome(corners: rowCorners(mainOffset), showTopSeparator: insideDisclosure || mainOffset > 0, separatorLeading: insideDisclosure ? 36 : 16, cardFill: p.formCard, separatorColor: separatorColor) {
                HStack(spacing: 8) {
                    ProgressView().controlSize(platformProgressControlSize)
                    Text(hub.t("loading")).font(AppFont.font(.secondary)).foregroundStyle(p.mute)
                }.frame(maxWidth: .infinity, minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading).padding(.leading, insideDisclosure ? 36 : 16).padding(.trailing, 16).padding(.vertical, platformIsTouch ? 4 : 9)
            }
        } else if hasNoMatchRow {
            ModelCardRowChrome(corners: rowCorners(mainOffset), showTopSeparator: insideDisclosure || mainOffset > 0, separatorLeading: insideDisclosure ? 36 : 16, cardFill: p.formCard, separatorColor: separatorColor) {
                Text(hub.t("noMatchingModels")).font(AppFont.font(.secondary)).foregroundStyle(p.mute).frame(maxWidth: .infinity, minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading).padding(.leading, insideDisclosure ? 36 : 16).padding(.trailing, 16).padding(.vertical, platformIsTouch ? 4 : 9)
            }
        } else if hasEmptyCatalogRow {
            ModelCardRowChrome(corners: rowCorners(mainOffset), showTopSeparator: insideDisclosure || mainOffset > 0, separatorLeading: insideDisclosure ? 36 : 16, cardFill: p.formCard, separatorColor: separatorColor) {
                HStack(spacing: 8) {
                    Text(hub.t("noModels")).font(AppFont.font(.secondary)).foregroundStyle(p.mute)
                    Spacer(minLength: 8)
                    Button {
                        Task { await loadModels(for: harness.id, force: true) }
                    } label: { Label(hub.t("refresh"), systemImage: "arrow.clockwise").font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.text2).hubCompactPillHitTarget() }
                    .buttonStyle(.plain)
                }.padding(.leading, insideDisclosure ? 36 : 16).padding(.trailing, 16).padding(.vertical, platformIsTouch ? 4 : 9)
            }
        } else {
            ForEach(filtered.indices, id: \.self) { idx in
                let row = filtered[idx]
                let isSelected = (selectedGroupId == row.id)
                ModelOptionRowView(
                    title: row.displayName,
                    subtitle: row.routePrefix.isEmpty ? nil : row.routePrefix,
                    isSelected: isSelected,
                    insideDisclosure: insideDisclosure,
                    showTopSeparator: insideDisclosure || mainOffset > 0 || idx > 0,
                    corners: rowCorners(mainOffset + idx),
                    accent: pal.accent,
                    textColor: p.text,
                    muteColor: p.mute,
                    cardFill: p.formCard,
                    separatorColor: separatorColor,
                    accessibilitySize: false
                ) {
                    let chosen = pickModelVariant(row.group, preferredLevel: preferredLevel, query: trimmedQuery)
                    selectModel(harnessId: harness.id, model: chosen)
                }.equatable()
            }
        }
        if showCustomQueryRow {
            let isSelected = draftHarness == harness.id && draftModel == trimmedQuery
            ModelCardRowChrome(corners: rowCorners(customOffset), showTopSeparator: insideDisclosure || customOffset > 0, separatorLeading: insideDisclosure ? 36 : 16, cardFill: p.formCard, separatorColor: separatorColor) {
                Button { selectModel(harnessId: harness.id, model: trimmedQuery) } label: {
                    HStack(spacing: 8) {
                        Image(systemName: "plus.circle").font(AppFont.font(.secondary)).foregroundStyle(pal.accent)
                        Text(hub.t("useCustomModel", ["model": trimmedQuery])).font(AppFont.font(.secondary, weight: .medium)).foregroundStyle(p.text).lineLimit(1).truncationMode(.middle)
                        Spacer(minLength: 8)
                        if isSelected { Image(systemName: "checkmark").font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(pal.accent) }
                    }.frame(maxWidth: .infinity, minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading).padding(.leading, insideDisclosure ? 36 : 16).padding(.trailing, 16).padding(.vertical, platformIsTouch ? 4 : 9).contentShape(Rectangle())
                }.buttonStyle(.plain).accessibilityAddTraits(isSelected ? .isSelected : [])
            }
        }
    }
    private func filteredCatalogRows(from rows: [ModelCatalogRow]) -> [ModelCatalogRow] {
        let q = lowerQuery; guard !q.isEmpty else { return rows }
        return rows.filter { $0.searchHaystack.contains(q) }
    }
    private func matchesDefaultRow(resolvedDefault: String, displayName: String) -> Bool { let q = trimmedQuery; if q.isEmpty { return true }; if hub.t("defaultModelLabel").localizedCaseInsensitiveContains(q) { return true }; if "default".localizedCaseInsensitiveContains(q) { return true }; if !resolvedDefault.isEmpty && resolvedDefault.localizedCaseInsensitiveContains(q) { return true }; if !displayName.isEmpty && displayName.localizedCaseInsensitiveContains(q) { return true }; return false }; private func selectModel(harnessId: String, model: String) { selectionFeedback += 1; if harnessId != draftHarness { draftModelOptions = [:]; draftAutoRotate = resolvedAutoRotate(for: harnessId) }; draftHarness = harnessId; draftModel = model; draftPermMode = hub.clampPermissionMode(draftPermMode, harnessId: harnessId); if hub.harnessInfo(harnessId) != nil && !hub.supportsNativeSandbox(for: harnessId) { draftWorkspaceSandbox = false } }; private func seedDraftIfNeeded() { let key = runtimeOverride?.id ?? botId; guard initializedForId != key else { return }; initializedForId = key; applyInitialSnapshot() }
    private func applyInitialSnapshot() { let current = bot; let rawHarness = (runtimeOverride?.harness ?? current?.harness ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let fallbackHarness = (hub.settings?.defaultHarness ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let resolvedHarness = rawHarness.isEmpty ? fallbackHarness : rawHarness; let explicitModel: String = { if let ov = runtimeOverride { return (ov.modelInherited ? "" : (ov.model ?? "")).trimmingCharacters(in: .whitespacesAndNewlines) }; return (current?.modelInherited == true ? "" : (current?.model ?? "")).trimmingCharacters(in: .whitespacesAndNewlines) }(); let resolvedPerm = hub.clampPermissionMode(runtimeOverride?.permissionMode ?? current?.permissionMode, harnessId: resolvedHarness); origHarness = resolvedHarness; origModel = explicitModel; origModelOptions = normalizedOptions(current?.modelOptions); origPermMode = resolvedPerm; origWorkspaceSandbox = current?.workspaceSandbox ?? false; initialHarness = resolvedHarness; draftHarness = resolvedHarness; draftModel = explicitModel; draftModelOptions = origModelOptions; draftPermMode = resolvedPerm; draftWorkspaceSandbox = origWorkspaceSandbox; draftAutoRotate = resolvedAutoRotate(for: resolvedHarness); expandedHarnesses = resolvedHarness.isEmpty ? [] : [resolvedHarness]; searchQuery = ""; err = "" }
    private func initializeAsync() async {
        let needsSettings = hub.settings == nil; seedDraftIfNeeded(); if needsSettings { _ = try? await hub.loadSettings(); applyInitialSnapshot() }; let targetHarness = draftHarness.isEmpty
            ? (installedHarnessList(from: hub).first?.id ?? "")
            : draftHarness
        if !targetHarness.isEmpty { expandedHarnesses.insert(targetHarness); if (hub.models[targetHarness] ?? []).isEmpty { await loadModels(for: targetHarness, force: false) } }
    }
    private func loadModels(for harnessId: String, force: Bool) async { guard !harnessId.isEmpty else { return }; if !force, !(hub.models[harnessId] ?? []).isEmpty { return }; loadingHarnesses.insert(harnessId); defer { loadingHarnesses.remove(harnessId) }; do { _ = try await hub.loadModels(harnessId, force: force) } catch { if force { err = errText(error, hub.t("loadModelsFailed")) } } }
    private func saveAndClose() async { guard !saving else { return }; let cleanHarness = draftHarness.trimmingCharacters(in: .whitespacesAndNewlines); let cleanModel = draftModel.trimmingCharacters(in: .whitespacesAndNewlines); let cleanPermMode = hub.clampPermissionMode(draftPermMode, harnessId: cleanHarness); let cleanOpts = normalizedOptions(draftModelOptions); let harnessChanged = cleanHarness != origHarness; let modelChanged = cleanModel != origModel; let permChanged = cleanPermMode != origPermMode; let optsChanged = (harnessChanged && !cleanOpts.isEmpty) || (!harnessChanged && cleanOpts != origModelOptions); var body: [String: Any] = [:]; if harnessChanged { body["harness"] = cleanHarness }; if modelChanged || (harnessChanged && cleanModel.isEmpty) { body["model"] = cleanModel }; if optsChanged { body["modelOptions"] = cleanOpts }; if permChanged { body["permissionMode"] = cleanPermMode }; if runtimeOverride == nil { let cleanSandbox = draftHarnessSupportsSandbox && draftWorkspaceSandbox; if cleanSandbox != origWorkspaceSandbox { body["workspaceSandbox"] = cleanSandbox } }; let origAutoRotate = resolvedAutoRotate(for: cleanHarness); let autoRotateChanged = runtimeOverride == nil && !cleanHarness.isEmpty && draftAutoRotate != origAutoRotate; if body.isEmpty && !autoRotateChanged { dismiss(); return }; err = ""; saving = true; do { if !body.isEmpty { if let onCustomSave { try await onCustomSave(body) } else { try await hub.updateBot(botId, body) } }; if autoRotateChanged { var nextMap = hub.settings?.sessionContext?.harnessAutoRotate ?? [:]; nextMap[cleanHarness] = draftAutoRotate; try await hub.saveSessionContext(["harnessAutoRotate": nextMap]) }; sendErr = ""; saving = false; successFeedback += 1; dismiss() } catch { err = errText(error, hub.t("updateFailed")); saving = false } }
}
