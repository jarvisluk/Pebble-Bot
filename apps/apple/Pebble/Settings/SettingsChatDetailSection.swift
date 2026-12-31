import SwiftUI

struct SettingsChatDetailSection: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    @State private var customExpanded = false
    @State private var showSyncAllConfirm = false
    @State private var sliderValue: Double = 1
    @State private var dragging = false
    @State private var lastSnappedIdx: Int = -1
    @State private var hapticSeq: Int = 0
    @State private var syncing = false

    private static let levels: [(key: String, titleKey: String, descKey: String)] = [
        ("minimal", "chatDetailMinimal", "chatDetailMinimalDesc"),
        ("compact", "chatDetailCompact", "chatDetailCompactDesc"),
        ("standard", "chatDetailStandard", "chatDetailStandardDesc"),
        ("detailed", "chatDetailDetailed", "chatDetailDetailedDesc"),
    ]

    private static let flagItems: [(key: String, titleKey: String, descKey: String)] = [
        ("tools", "chatDetailFlagTools", "chatDetailFlagToolsDesc"),
        ("thinking", "chatDetailFlagThinking", "chatDetailFlagThinkingDesc"),
        ("subagents", "chatDetailFlagSubagents", "chatDetailFlagSubagentsDesc"),
        ("usageMetrics", "chatDetailFlagUsageMetrics", "chatDetailFlagUsageMetricsDesc"),
        ("contextCache", "chatDetailFlagContextCache", "chatDetailFlagContextCacheDesc"),
        ("devChips", "chatDetailFlagDevChips", "chatDetailFlagDevChipsDesc"),
    ]

    private static func clampedIndex(_ raw: Double) -> Int {
        min(max(Int(raw.rounded()), 0), levels.count - 1)
    }

    var body: some View {
        let resolved = hub.resolvedUIMode
        let overrideCount = hub.settings?.uiMode?.nodeOverrides?.count ?? 0
        let activeIdx = Self.levels.firstIndex(where: { $0.key == resolved.chatDetail }) ?? 1
        let displayIdx = dragging ? Self.clampedIndex(sliderValue) : activeIdx
        let displayLevel = Self.levels[displayIdx]

        Section {
            VStack(alignment: .leading, spacing: 10) {
                HStack(alignment: .top, spacing: 8) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(hub.t("chatDetailSection"))
                            .font(AppFont.font(.body))
                            .foregroundStyle(p.text)
                        Text(hub.t("chatDetailSubtitle"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                    }
                    Spacer(minLength: 8)
                    HStack(spacing: 6) {
                        if resolved.isLocalOverride {
                            Tag(text: hub.t("chatDetailLocalOverriddenTag"), bg: p.s1, fg: p.text2)
                        }
                        if resolved.chatCustom {
                            Tag(text: hub.t("chatDetailCustomTag"), bg: p.sage, fg: p.sageInk)
                        }
                    }
                }

                Slider(
                    value: $sliderValue,
                    in: 0...Double(Self.levels.count - 1),
                    onEditingChanged: { editing in
                        if editing {
                            dragging = true
                            lastSnappedIdx = Self.clampedIndex(sliderValue)
                        } else {
                            dragging = false
                            let idx = Self.clampedIndex(sliderValue)
                            let target = Self.levels[idx].key
                            withAnimation(.snappy(duration: 0.16)) {
                                sliderValue = Double(idx)
                            }
                            if target != resolved.chatDetail || resolved.chatCustom || !resolved.isLocalOverride {
                                applyLocalLevel(target)
                            }
                        }
                    }
                )
                .tint(p.accent)
                .onChange(of: sliderValue) { _, newValue in
                    guard dragging else { return }
                    let snapped = Self.clampedIndex(newValue)
                    if snapped != lastSnappedIdx {
                        lastSnappedIdx = snapped
                        hapticSeq &+= 1
                    }
                }
                .sensoryFeedback(.selection, trigger: hapticSeq)
                .onAppear {
                    sliderValue = Double(activeIdx)
                    lastSnappedIdx = activeIdx
                }
                .onChange(of: activeIdx) { _, nextIdx in
                    if !dragging {
                        sliderValue = Double(nextIdx)
                        lastSnappedIdx = nextIdx
                    }
                }

                HStack {
                    ForEach(Array(Self.levels.enumerated()), id: \.element.key) { idx, item in
                        Button {
                            withAnimation(.snappy(duration: 0.16)) {
                                sliderValue = Double(idx)
                            }
                            if idx != lastSnappedIdx {
                                lastSnappedIdx = idx
                                hapticSeq &+= 1
                            }
                            applyLocalLevel(item.key)
                        } label: {
                            Text(hub.t(item.titleKey))
                                .font(AppFont.font(.caption, weight: idx == displayIdx ? .semibold : .regular))
                                .foregroundStyle(idx == displayIdx ? p.text : p.mute)
                        }
                        .buttonStyle(.borderless)
                        if idx < Self.levels.count - 1 {
                            Spacer(minLength: 4)
                        }
                    }
                }

                Text("\(hub.t(displayLevel.titleKey)): \(hub.t(displayLevel.descKey))")
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.text2)
                    .lineLimit(2, reservesSpace: true)
            }
            .padding(.vertical, 2)

            Button {
                withAnimation(.easeInOut(duration: 0.16)) {
                    customExpanded.toggle()
                }
            } label: {
                HStack(spacing: 8) {
                    Text(hub.t("chatDetailAdvancedToggle"))
                        .font(AppFont.font(.body))
                        .foregroundStyle(p.text)
                    Spacer(minLength: 8)
                    Text(hub.t(customExpanded ? "uiModeHideCustom" : "uiModeShowCustom"))
                        .font(AppFont.font(.caption, weight: .medium))
                        .foregroundStyle(p.accent)
                    Image(systemName: customExpanded ? "chevron.up" : "chevron.down")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(p.accent)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .contentShape(Rectangle())
            }
            .buttonStyle(.borderless)

            if customExpanded {
                ForEach(Self.flagItems, id: \.key) { item in
                    Toggle(
                        isOn: Binding(
                            get: { resolved.chatFlag(item.key) },
                            set: { next in applyLocalFlag(item.key, enabled: next) }
                        )
                    ) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text(hub.t(item.titleKey)).font(AppFont.font(.body)).foregroundStyle(p.text)
                            Text(hub.t(item.descKey)).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                        }
                    }
                    .tint(p.sageInk)
                }
            }

            if hub.isConnected {
                LabeledContent {
                    HStack(spacing: 8) {
                        if resolved.isLocalOverride {
                            Button(hub.t("chatDetailFollowGlobalBtn")) {
                                hub.clearLocalChatDetail()
                                hub.showToast(hub.t("chatDetailFollowGlobalToast"))
                            }
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                            .disabled(syncing)
                        }
                        Button(hub.t("uiModeSyncAllBtn")) {
                            if overrideCount > 0 {
                                showSyncAllConfirm = true
                            } else {
                                Task { await syncToAllDevices() }
                            }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .disabled(syncing)
                    }
                } label: {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(hub.t("chatDetailSyncAllBtn")).font(AppFont.font(.body)).foregroundStyle(p.text)
                        Text(hub.t("uiModeSyncAllDesc")).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                    }
                }
            }
        } header: {
            Text(hub.t("chatDetailSection"))
        } footer: {
            Text(hub.t("chatDetailLocalScopeHint"))
                .font(AppFont.font(.caption))
                .foregroundStyle(p.mute)
        }
        .alert(hub.t("uiModeSyncAllConfirmTitle"), isPresented: $showSyncAllConfirm) {
            Button(hub.t("cancel"), role: .cancel) {}
            Button(hub.t("uiModeSyncAllConfirmBtn"), role: .destructive) {
                Task { await syncToAllDevices() }
            }
        } message: {
            let ovIds = Array((hub.settings?.uiMode?.nodeOverrides ?? [:]).keys).sorted()
            let names = ovIds.map { id in
                let raw = hub.nodes.first(where: { $0.id == id })?.name ?? ""
                return raw.isEmpty ? id : raw
            }.joined(separator: ", ")
            Text(hub.t("uiModeSyncAllConfirmMsg", ["count": ovIds.count, "nodes": names]))
        }
    }

    private func applyLocalLevel(_ level: String) {
        hub.setLocalChatDetail(level: level, flags: nil)
        hub.showToast(hub.t("settingsSavedToast"))
    }

    private func applyLocalFlag(_ key: String, enabled: Bool) {
        let resolved = hub.resolvedUIMode
        var nextFlags = resolved.chatFlags
        nextFlags[key] = enabled
        hub.setLocalChatDetail(level: resolved.chatDetail, flags: nextFlags)
        hub.showToast(hub.t("settingsSavedToast"))
    }

    private func syncToAllDevices() async {
        syncing = true
        defer { syncing = false }
        let resolved = hub.resolvedUIMode
        var cfg = hub.settings?.uiMode ?? UIModeConfig()
        cfg.chatDetail = resolved.chatDetail
        cfg.chatFlags = resolved.chatCustom ? resolved.chatFlags : [:]
        cfg.nodeOverrides = nil
        cfg.explicitlyChosen = true
        cfg.legacyAutoDetected = false
        await hub.saveUIMode(cfg)
        hub.showToast(hub.t("chatDetailSyncAllDoneToast"))
    }
}
