import SwiftUI

struct RoutineEditor: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.dismiss) private var dismiss
    @Environment(\.palette) private var p
    var botId: String
    var routine: RoutineItem?
    var allowBotSelection: Bool = false

    @State private var selectedBotId: String
    @State private var draft: RoutineFormDraft
    @State private var saving = false
    @State private var err = ""
    @State private var saveFeedback = 0

    init(botId: String, routine: RoutineItem?, allowBotSelection: Bool = false) {
        self.botId = botId
        self.routine = routine
        self.allowBotSelection = allowBotSelection
        _selectedBotId = State(initialValue: botId)
        _draft = State(initialValue: RoutineFormDraft.from(routine))
    }

    private func modeLabel(_ m: RoutineTriggerMode) -> String {
        switch m {
        case .interval: return hub.t("rtModeInterval")
        case .daily: return hub.t("rtModeDaily")
        case .cron: return hub.t("rtModeCron")
        case .once: return hub.t("rtModeOnce")
        case .webhook: return hub.t("rtModeWebhook")
        }
    }

    private var activeBotId: String {
        (routine == nil && allowBotSelection ? selectedBotId : botId)
            .trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private var selectedBot: BotStatus? {
        hub.bots.first(where: { $0.id == activeBotId })
    }

    private var botHarness: String {
        (selectedBot?.harness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private var botModel: String {
        (selectedBot?.model ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private var isFollowingBotHarness: Bool {
        draft.harness.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    private var installedHarnesses: [HarnessInfo] {
        installedHarnessList(from: hub)
    }

    private var effectiveHarness: String {
        let explicit = draft.harness.trimmingCharacters(in: .whitespacesAndNewlines)
        if !explicit.isEmpty { return explicit }
        if !botHarness.isEmpty { return botHarness }
        let def = (hub.settings?.defaultHarness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !def.isEmpty { return def }
        return installedHarnesses.first?.id ?? ""
    }

    private var effectiveDefaultRawModel: String {
        let harnessDefault = resolveHarnessDefaultModel(effectiveHarness, settings: hub.settings)
        if isFollowingBotHarness && !botModel.isEmpty {
            return botModel
        }
        return harnessDefault
    }

    private var followBotHarnessLabel: String {
        let label = harnessDisplayLabel(botHarness, from: hub)
        return label.isEmpty ? hub.t("rtHarnessFollowBotPlain") : hub.t("rtHarnessFollowBot", ["harness": label])
    }

    private var botAccentColor: Color {
        if let idx = hub.bots.firstIndex(where: { $0.id == activeBotId }) {
            return p.bot(activeBotId, idx, custom: selectedBot?.color).accent
        }
        return p.accent
    }

    var body: some View {
        HubSheetScaffold(
            title: routine == nil ? hub.t("routines") : (routine?.name ?? hub.t("routines")),
            closeTitle: hub.t("cancel"),
            onClose: { dismiss() },
            actionTitle: hub.t("rtSaveBtn"),
            loading: saving,
            onAction: { save() }
        ) {
            Form {
                if !err.isEmpty { Section { StatusText(text: err) } }
                Section {
                    if allowBotSelection && routine == nil {
                        HubMenuPicker(
                            title: hub.t("rtBotField"),
                            selection: Binding(
                                get: { selectedBotId },
                                set: { nextBotId in
                                    let prevH = (hub.bots.first(where: { $0.id == selectedBotId })?.harness ?? "")
                                        .trimmingCharacters(in: .whitespacesAndNewlines)
                                    let nextH = (hub.bots.first(where: { $0.id == nextBotId })?.harness ?? "")
                                        .trimmingCharacters(in: .whitespacesAndNewlines)
                                    selectedBotId = nextBotId
                                    if isFollowingBotHarness && !nextH.isEmpty && nextH != prevH {
                                        draft.model = ""
                                        Task { _ = try? await hub.loadModels(nextH) }
                                    }
                                }
                            ),
                            options: hub.bots.map { ($0.id, $0.displayName) }
                        )
                    }
                    HubFormField(label: hub.t("rtNamePh")) {
                        TextField(hub.t("rtNamePh"), text: $draft.name)
                    }
                    HubMenuPicker(
                        title: hub.t("memType"),
                        selection: Binding(
                            get: { draft.mode },
                            set: {
                                draft.mode = $0
                                if $0 == .webhook { draft.webhookTrigger = true }
                            }
                        ),
                        options: RoutineTriggerMode.allCases.map { ($0, modeLabel($0)) }
                    )
                    switch draft.mode {
                    case .interval:
                        HubFormField(label: hub.t("rtEveryPh")) {
                            TextField(hub.t("rtEveryPh"), text: $draft.every)
                                .monoInput()
                                .numberPadKeyboard()
                        }
                    case .daily:
                        HubFormField(label: hub.t("rtDailyPh")) {
                            TextField(hub.t("rtDailyPh"), text: $draft.daily)
                                .monoInput()
                        }
                    case .cron:
                        HubFormField(label: hub.t("rtCronPh")) {
                            TextField(hub.t("rtCronPh"), text: $draft.cron)
                                .monoInput()
                        }
                    case .once:
                        HubFormField(label: hub.t("rtRunAt")) {
                            TextField(hub.t("rtRunAt"), text: $draft.runAt, prompt: Text(hub.t("rtRunAtPh")))
                                .monoInput()
                        }
                    case .webhook:
                        EmptyView()
                    }
                    if draft.mode.supportsTimezone {
                        HubFormField(label: hub.t("rtTimezone")) {
                            TextField(hub.t("rtTimezone"), text: $draft.timezone, prompt: Text(hub.t("rtTimezonePh")))
                                .monoInput()
                        }
                    }
                    if draft.mode != .webhook {
                        Toggle(hub.t("rtAllowWebhook"), isOn: $draft.webhookTrigger)
                            .tint(p.sageInk)
                    }
                }
                if draft.mode.supportsWatch {
                    Section {
                        HubFormField(label: hub.t("rtWatchCommand")) {
                            TextField(hub.t("rtWatchCommand"), text: $draft.watchCommand, prompt: Text(hub.t("rtWatchCommandPh")))
                                .monoInput()
                        }
                        if !draft.watchCommand.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                            HubInlineField(label: hub.t("rtWatchTimeoutSec")) {
                                TextField(hub.t("rtWatchTimeoutSec"), text: $draft.watchTimeoutSec, prompt: Text("30"))
                                    .monoInput()
                                    .numberPadKeyboard()
                            }
                        }
                    }
                }
                if draft.mode == .webhook || draft.webhookTrigger {
                    Section(hub.t("rtWebhookTag")) {
                        HubFormField(label: hub.t("rtWebhookSecretPh")) {
                            SecureField(draft.secretSet && !draft.clearSecret ? hub.t("rtWebhookSecretSetPh") : hub.t("rtWebhookSecretPh"), text: $draft.secret)
                                .disabled(draft.clearSecret)
                        }
                        if draft.secretSet {
                            Toggle(hub.t("rtWebhookClearSecret"), isOn: Binding(get: { draft.clearSecret }, set: { draft.clearSecret = $0; if $0 { draft.secret = "" } }))
                                .tint(p.sageInk)
                        }
                    }
                }
                Section {
                    HubFormField(label: hub.t("rtWebhookUrlPh")) {
                        TextField(hub.t("rtWebhookUrlPh"), text: $draft.webhookUrl)
                            .monoInput()
                            .urlKeyboard()
                    }
                    HubSegmentedPicker(
                        selection: $draft.delivery,
                        options: [
                            ("receipt", hub.t("rtDeliveryReceipt")),
                            ("notify", hub.t("rtDeliveryNotify")),
                            ("none", hub.t("rtDeliveryNone")),
                        ]
                    )
                    VStack(alignment: .leading, spacing: 6) {
                        Text(hub.t("rtPermMode"))
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(p.text2)
                        HubSegmentedPicker(
                            selection: $draft.permMode,
                            options: [
                                ("", hub.t("rtPermFollow")),
                                ("auto", hub.t("permMode_auto")),
                                ("plan", hub.t("permMode_plan")),
                            ]
                        )
                    }
                    HubMenuPicker(
                        title: hub.t("rtOnErrorLabel"),
                        selection: $draft.onError,
                        options: [
                            ("notify", hub.t("rtOnErrorNotify")),
                            ("triage", hub.t("rtOnErrorTriage")),
                            ("auto_heal", hub.t("rtOnErrorAutoHeal")),
                        ]
                    )
                    HubMenuPicker(
                        title: hub.t("statHarness"),
                        selection: Binding(
                            get: { draft.harness.trimmingCharacters(in: .whitespacesAndNewlines) },
                            set: { next in
                                let cur = draft.harness.trimmingCharacters(in: .whitespacesAndNewlines)
                                guard next != cur else { return }
                                draft.harness = next
                                draft.model = ""
                                let loadTarget = next.isEmpty
                                    ? (botHarness.isEmpty ? ((hub.settings?.defaultHarness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)) : botHarness)
                                    : next
                                if !loadTarget.isEmpty {
                                    Task { _ = try? await hub.loadModels(loadTarget) }
                                }
                            }
                        ),
                        options: [("", followBotHarnessLabel)] + installedHarnesses.map { ($0.id, $0.title) },
                        fallbackLabel: isFollowingBotHarness ? followBotHarnessLabel : harnessLabelForSelection(draft.harness, from: hub)
                    )
                    HubFormField(label: hub.t("statModel")) {
                        ModelFieldRow(
                            title: hub.t("statModel"),
                            harness: effectiveHarness,
                            text: $draft.model,
                            placeholder: isFollowingBotHarness ? hub.t("rtModelPh") : hub.t("rtModelHarnessPh"),
                            resolvedDefaultModel: effectiveDefaultRawModel,
                            accentColor: botAccentColor,
                            onError: { err = $0 }
                        )
                    }
                    HubFormField(label: hub.t("rtPromptPh")) {
                        TextField(hub.t("rtPromptPh"), text: $draft.prompt, axis: .vertical).lineLimit(3...12)
                    }
                    Toggle(hub.t("rtEnabled"), isOn: $draft.enabled)
                        .tint(p.sageInk)
                }
            }
            .hubForm()
        }
        .interactiveDismissDisabled(saving)
        .hubClearInitialFocus()
        .sensoryFeedback(.success, trigger: saveFeedback)
        .onAppear {
            if selectedBotId.isEmpty, let first = hub.bots.first?.id {
                selectedBotId = first
            }
        }
        .task {
            if hub.settings == nil {
                _ = try? await hub.loadSettings()
            }
            if !effectiveHarness.isEmpty && (hub.models[effectiveHarness] ?? []).isEmpty {
                _ = try? await hub.loadModels(effectiveHarness)
            }
        }
        .onChange(of: routine?.id) { _, _ in
            selectedBotId = botId
            draft = RoutineFormDraft.from(routine)
            err = ""
        }
    }

    private func save() {
        let targetBotId = (routine == nil && allowBotSelection ? selectedBotId : botId)
            .trimmingCharacters(in: .whitespacesAndNewlines)
        if targetBotId.isEmpty {
            err = hub.t("rtBotRequired")
            return
        }
        let result = draft.buildPayload()
        if let errKey = result.errorKey {
            err = hub.t(errKey)
            return
        }
        guard let body = result.body else { return }
        err = ""
        saving = true
        Task {
            do {
                if let id = routine?.id {
                    try await hub.updateRoutine(targetBotId, id, body)
                } else {
                    try await hub.createRoutine(targetBotId, body)
                }
                saveFeedback += 1
                dismiss()
            } catch {
                err = errText(error, hub.t("rtSaveFailed"))
            }
            saving = false
        }
    }
}
