import SwiftUI

struct WakeupSheetView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.dismiss) private var dismiss

    var targetKind: String
    var targetId: String
    var currentBotId: String
    var initialPrompt: String = ""
    var onScheduled: (() -> Void)? = nil

    private enum WakeupMode: String, Hashable {
        case dep
        case timer
    }

    private struct TargetCandidate: Identifiable, Hashable {
        var kind: String
        var id: String
        var title: String
        var subtitle: String
        var botId: String?
        var targetKey: String { "\(kind):\(id)" }
    }

    @State private var mode: WakeupMode = .dep
    @State private var selectedKeys: Set<String> = []
    @State private var waitMode: String = "all"
    @State private var timeoutMinutes: Int = 30
    @State private var delayMinutes: Int = 15
    @State private var prompt: String = ""
    @State private var saving = false
    @State private var err = ""
    @State private var successFeedback = 0

    private static let delayPresets: [(minutes: Int, label: String)] = [
        (5, "5m"),
        (15, "15m"),
        (30, "30m"),
        (60, "1h"),
        (120, "2h")
    ]

    private var timeoutOptions: [(Int, String)] {
        [
            (0, hub.t("wakeupTimeoutNone")),
            (15, "15m"),
            (30, "30m"),
            (60, "1h"),
            (120, "2h"),
            (360, "6h")
        ]
    }

    private var candidates: [TargetCandidate] {
        var list: [TargetCandidate] = []
        for bot in hub.bots {
            if targetKind == "bot" && bot.id == targetId { continue }
            let sub = bot.isBusy ? hub.t("processing") : bot.trimmedTag
            list.append(TargetCandidate(kind: "bot", id: bot.id, title: bot.displayName, subtitle: sub, botId: bot.id))
        }
        for bot in hub.bots {
            let botTasks = hub.tasks[bot.id] ?? []
            for task in botTasks where !task.isTerminal {
                if targetKind == "task" && task.id == targetId { continue }
                let alias = (task.alias ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                let label = alias.isEmpty ? task.displayTitle : (alias.hasPrefix("@") ? alias : "@\(alias)")
                list.append(TargetCandidate(kind: "task", id: task.id, title: label, subtitle: bot.displayName, botId: bot.id))
            }
        }
        return list
    }

    private var canSubmit: Bool {
        let hasPrompt = !prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        guard hasPrompt else { return false }
        if mode == .dep {
            return !selectedKeys.isEmpty
        }
        return delayMinutes > 0
    }

    var body: some View {
        HubSheetScaffold(
            title: hub.t("wakeupTitle"),
            closeTitle: hub.t("cancel"),
            onClose: { dismiss() },
            actionTitle: hub.t("wakeupConfirm"),
            actionDisabled: !canSubmit,
            loading: saving,
            onAction: { submit() },
            actionIdentifier: "wakeup.sheet.confirm"
        ) {
            Form {
                if !err.isEmpty {
                    Section { StatusText(text: err) }
                }

                Section {
                    HubSegmentedPicker(
                        selection: $mode,
                        options: [
                            (.dep, hub.t("wakeupModeDep")),
                            (.timer, hub.t("wakeupModeTimer"))
                        ]
                    ).hubChromelessFormRow()
                }

                if mode == .dep {
                    Section(hub.t("wakeupSelectTargets")) {
                        let list = candidates
                        if list.isEmpty {
                            Text(hub.t("wakeupNoTargets"))
                                .font(AppFont.font(.secondary))
                                .foregroundStyle(p.mute)
                        } else {
                            ForEach(list) { cand in
                                let key = cand.targetKey
                                Toggle(isOn: Binding(
                                    get: { selectedKeys.contains(key) },
                                    set: { isOn in
                                        if isOn { selectedKeys.insert(key) } else { selectedKeys.remove(key) }
                                    }
                                )) {
                                    VStack(alignment: .leading, spacing: 2) {
                                        Text(cand.title)
                                            .font(AppFont.font(.body, weight: .medium))
                                            .foregroundStyle(p.text)
                                            .lineLimit(1)
                                        if !cand.subtitle.isEmpty {
                                            Text(cand.subtitle)
                                                .font(AppFont.font(.caption))
                                                .foregroundStyle(p.mute)
                                                .lineLimit(1)
                                        }
                                    }
                                }
                                .tint(p.accent)
                            }
                        }
                    }

                    if selectedKeys.count > 1 {
                        Section(hub.t("wakeupWaitRule")) {
                            HubSegmentedPicker(
                                selection: $waitMode,
                                options: [
                                    ("all", hub.t("wakeupWaitAll")),
                                    ("any", hub.t("wakeupWaitAny"))
                                ]
                            ).hubChromelessFormRow()
                        }
                    }

                    Section {
                        HubMenuPicker(
                            title: hub.t("wakeupTimeout"),
                            selection: $timeoutMinutes,
                            options: timeoutOptions
                        )
                    }
                } else {
                    Section(hub.t("wakeupDelayLabel")) {
                        FlowLayout(spacing: 8) {
                            ForEach(Self.delayPresets, id: \.minutes) { preset in
                                let selected = delayMinutes == preset.minutes
                                if selected {
                                    Button(preset.label) { delayMinutes = preset.minutes }
                                        .buttonStyle(.borderedProminent)
                                        .tint(p.accent)
                                        .hubProminentForeground()
                                        .controlSize(platformControlSize)
                                } else {
                                    Button(preset.label) { delayMinutes = preset.minutes }
                                        .buttonStyle(.bordered)
                                        .controlSize(platformControlSize)
                                }
                            }
                        }
                    }
                }

                Section(hub.t("wakeupPromptLabel")) {
                    ZStack(alignment: .topLeading) {
                        if prompt.isEmpty {
                            Text(hub.t("wakeupPromptPlaceholder"))
                                .font(AppFont.font(.body))
                                .foregroundStyle(p.mute)
                                .padding(.top, 8)
                                .padding(.leading, 4)
                                .allowsHitTesting(false)
                        }
                        TextEditor(text: $prompt)
                            .font(AppFont.font(.body))
                            .foregroundStyle(p.text)
                            .scrollContentBackground(.hidden)
                            .frame(minHeight: 96)
                            .accessibilityLabel(hub.t("wakeupPromptLabel"))
                    }
                }
            }.hubForm()
        }
        .interactiveDismissDisabled(saving)
        .hubClearInitialFocus()
        .sensoryFeedback(.success, trigger: successFeedback)
        .onAppear {
            if prompt.isEmpty && !initialPrompt.isEmpty {
                prompt = initialPrompt
            }
            if candidates.isEmpty {
                mode = .timer
            }
        }
    }

    private func submit() {
        let trimmed = prompt.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, !saving else { return }
        err = ""
        saving = true
        let activeMode = mode
        let chosenTargets: [WakeupWaitTarget]? = {
            guard activeMode == .dep else { return nil }
            let byKey = Dictionary(uniqueKeysWithValues: candidates.map { ($0.targetKey, $0) })
            let items = selectedKeys.compactMap { key -> WakeupWaitTarget? in
                guard let c = byKey[key] else { return nil }
                return WakeupWaitTarget(kind: c.kind, id: c.id, label: c.title, botId: c.botId, done: false)
            }
            return items.isEmpty ? nil : items
        }()
        let resolvedWaitMode: String? = (activeMode == .dep) ? ((chosenTargets?.count ?? 0) > 1 ? waitMode : "all") : nil
        let fireAt: String? = (activeMode == .timer) ? formatISO(Date().addingTimeInterval(TimeInterval(delayMinutes * 60))) : nil
        let timeoutAt: String? = (activeMode == .dep && timeoutMinutes > 0) ? formatISO(Date().addingTimeInterval(TimeInterval(timeoutMinutes * 60))) : nil
        let passSummary: Bool? = (activeMode == .dep) ? true : nil

        Task {
            do {
                _ = try await hub.createWakeup(
                    targetKind: targetKind,
                    targetId: targetId,
                    waitTargets: chosenTargets,
                    waitMode: resolvedWaitMode,
                    fireAt: fireAt,
                    timeoutAt: timeoutAt,
                    prompt: trimmed,
                    passSummary: passSummary
                )
                successFeedback += 1
                onScheduled?()
                dismiss()
            } catch {
                err = errText(error, hub.t("opFailed"))
            }
            saving = false
        }
    }
}
