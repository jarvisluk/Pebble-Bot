import SwiftUI

let commonIANATimezones: [String] = [
    "Asia/Shanghai",
    "Asia/Taipei",
    "Asia/Tokyo",
    "Asia/Seoul",
    "Asia/Singapore",
    "America/Los_Angeles",
    "America/New_York",
    "Europe/London",
    "Europe/Berlin",
    "UTC"
]

func travelTimezonePairKey(from: String, to: String) -> String {
    "\(from.trimmingCharacters(in: .whitespacesAndNewlines))->\(to.trimmingCharacters(in: .whitespacesAndNewlines))"
}

func travelTimezoneChange(
    defaultTimezone: String?,
    detectedTimezone: String?,
    dismissedPairs: Set<String> = []
) -> (from: String, to: String)? {
    let from = (defaultTimezone ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    let to = (detectedTimezone ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    guard !from.isEmpty, !to.isEmpty, from != to else { return nil }
    if dismissedPairs.contains(travelTimezonePairKey(from: from, to: to)) { return nil }
    return (from, to)
}

func computeRoutineTimezoneImpact(
    summary: RoutineTimezoneSummary?,
    from: String,
    to: String,
    deviceOffsetSec: Int
) -> (inheritCount: Int, pinnedFromCount: Int) {
    guard let summary else { return (0, 0) }
    let inheritCount = max(0, summary.inheritCount)
    let fromTrim = from.trimmingCharacters(in: .whitespacesAndNewlines)
    let toTrim = to.trimmingCharacters(in: .whitespacesAndNewlines)
    let fromOffset = summary.defaultTimezoneOffsetSec
    var pinnedFromCount = 0
    for entry in summary.pinned ?? [] {
        let tz = entry.timezone.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !tz.isEmpty, entry.count > 0 else { continue }
        if tz == fromTrim {
            pinnedFromCount += entry.count
            continue
        }
        if tz == toTrim { continue }
        if fromOffset != deviceOffsetSec && entry.utcOffsetSec == fromOffset {
            pinnedFromCount += entry.count
        }
    }
    return (inheritCount, pinnedFromCount)
}

struct TravelTimezoneBanner: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    var embeddedInCard: Bool = false
    @State private var syncPinned: Bool = false

    var body: some View {
        if let change = hub.activeTravelTimezoneChange {
            let impact = computeRoutineTimezoneImpact(
                summary: hub.settings?.routineTimezones,
                from: change.from,
                to: change.to,
                deviceOffsetSec: hub.detectedTimezoneOffsetSec
            )
            let impactLine: String = {
                if impact.inheritCount > 0 && impact.pinnedFromCount > 0 {
                    return hub.t("tzTravelImpactBoth", ["inherit": impact.inheritCount, "pinned": impact.pinnedFromCount, "from": change.from])
                }
                if impact.inheritCount > 0 {
                    return hub.t("tzTravelImpactInherit", ["n": impact.inheritCount])
                }
                if impact.pinnedFromCount > 0 {
                    return hub.t("tzTravelImpactPinned", ["n": impact.pinnedFromCount, "from": change.from])
                }
                return ""
            }()
            let willSync = syncPinned && impact.pinnedFromCount > 0
            let confirmLabel = willSync
                ? hub.t("tzTravelConfirmActionAndSync", ["n": impact.pinnedFromCount])
                : hub.t("tzTravelConfirmAction", ["to": change.to])
            let content = VStack(alignment: .leading, spacing: 8) {
                HStack(alignment: .center, spacing: 6) {
                    Image(systemName: "globe")
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.text2)
                        .accessibilityHidden(true)
                    Text(hub.t("tzTravelConfirmTitle"))
                        .font(AppFont.font(.secondary, weight: .semibold))
                        .foregroundStyle(p.text)
                }
                Text(hub.t("tzTravelConfirmBody", ["from": change.from, "to": change.to]))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.text2)
                if !impactLine.isEmpty {
                    Text(impactLine)
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                }
                if impact.pinnedFromCount > 0 {
                    Toggle(isOn: $syncPinned) {
                        Text(hub.t("tzTravelSyncPinnedToggle", ["n": impact.pinnedFromCount, "from": change.from]))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.text2)
                    }
                    .toggleStyle(.switch)
                    .controlSize(platformSwitchControlSize)
                    .tint(p.sageInk)
                    .disabled(hub.timezoneSwitching)
                }
                FlowLayout(spacing: 8) {
                    Button(hub.t("tzTravelKeepCurrent", ["from": change.from])) {
                        hub.dismissTravelTimezone(from: change.from, to: change.to)
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .disabled(hub.timezoneSwitching)
                    Button(confirmLabel) {
                        let syncMode = willSync ? "inherit" : "none"
                        let syncedCount = impact.pinnedFromCount
                        Task {
                            do {
                                try await hub.setDefaultTimezone(change.to, migrateFrom: change.from, syncPinnedRoutines: syncMode)
                                if willSync {
                                    hub.showToast(hub.t("tzTravelSwitchedWithSync", ["to": change.to, "n": syncedCount]))
                                } else {
                                    hub.showToast(hub.t("tzTravelSwitched", ["to": change.to]))
                                }
                            } catch {
                                hub.showToast(errText(error, hub.t("defaultTimezoneSaveFailed")))
                            }
                        }
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(p.accent)
                    .hubProminentForeground(disabled: hub.timezoneSwitching)
                    .controlSize(platformControlSize)
                    .disabled(hub.timezoneSwitching)
                }
            }
            .onChange(of: "\(change.from)->\(change.to)") { _, _ in
                syncPinned = false
            }

            if embeddedInCard {
                content
                    .frame(maxWidth: .infinity, alignment: .leading)
            } else {
                content
                    .padding(.horizontal, 14)
                    .padding(.vertical, 10)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(p.card)
            }
        }
    }
}

struct PrimaryHostOfflineBanner: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    var embeddedInCard: Bool = false

    var body: some View {
        let alerts = hub.effectiveOfflinePrimaryHosts
        if !alerts.isEmpty {
            let names = alerts.map {
                let n = $0.hostName.trimmingCharacters(in: .whitespacesAndNewlines)
                return n.isEmpty ? $0.hostId : n
            }
            let message: String = alerts.count == 1
                ? hub.t("primaryHostOfflineBannerSingle", ["host": names[0]])
                : hub.t("primaryHostOfflineBannerMulti", ["hosts": names.prefix(2).joined(separator: ", "), "n": alerts.count])
            let content = HStack(alignment: .center, spacing: 10) {
                Image(systemName: "exclamationmark.triangle.fill")
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.busyInk)
                    .accessibilityHidden(true)
                Text(message)
                    .font(AppFont.font(.secondary, weight: .medium))
                    .foregroundStyle(p.text)
                    .lineLimit(2)
                    .frame(maxWidth: .infinity, alignment: .leading)
                Button(hub.t("primaryHostOfflineBannerAction")) {
                    router.openSettings(compact: compact)
                    router.selectSettingsTab(.devices)
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
            }
            if embeddedInCard {
                content
                    .frame(maxWidth: .infinity, alignment: .leading)
            } else {
                content
                    .padding(.horizontal, 14)
                    .padding(.vertical, 8)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(p.card)
            }
        }
    }
}

struct SystemAlertsBanner: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    var embeddedInCard: Bool = false
    @State private var expanded = false

    private func formatAlertMessage(_ alert: SystemAlert) -> String {
        let meta = alert.meta
        switch alert.code {
        case "project_diverged":
            let proj = (meta?.projectName?.trimmingCharacters(in: .whitespacesAndNewlines)).flatMap { $0.isEmpty ? nil : $0 }
                ?? (meta?.projectId?.trimmingCharacters(in: .whitespacesAndNewlines)).flatMap { $0.isEmpty ? nil : $0 }
                ?? alert.title ?? ""
            let branches = (meta?.branches ?? []).map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty }
            return hub.t("systemAlertProjectDiverged", [
                "project": proj,
                "branches": branches.isEmpty ? "main" : branches.prefix(3).joined(separator: ", "),
            ])
        case "project_sync_failed":
            let proj = (meta?.projectName?.trimmingCharacters(in: .whitespacesAndNewlines)).flatMap { $0.isEmpty ? nil : $0 }
                ?? (meta?.projectId?.trimmingCharacters(in: .whitespacesAndNewlines)).flatMap { $0.isEmpty ? nil : $0 }
                ?? alert.title ?? ""
            let n = meta?.failures ?? alert.count ?? 3
            return hub.t("systemAlertProjectSyncFailed", ["project": proj, "n": n])
        case "model_quota_warning":
            if let paused = meta?.pausedTasks, paused > 0 {
                return hub.t("systemAlertModelQuotaPaused", ["n": paused])
            }
            let parts = [meta?.harnessId, meta?.bucketId]
                .compactMap { $0?.trimmingCharacters(in: .whitespacesAndNewlines) }
                .filter { !$0.isEmpty }
            let label = parts.isEmpty
                ? ((meta?.accountKey?.trimmingCharacters(in: .whitespacesAndNewlines)).flatMap { $0.isEmpty ? nil : $0 } ?? "Model")
                : parts.joined(separator: " · ")
            let pct = meta?.remainingPercent ?? alert.count ?? 0
            return hub.t("systemAlertModelQuotaWarn", ["label": label, "pct": pct])
        case "file_conflict":
            let n = meta?.count ?? alert.count ?? 1
            return hub.t("systemAlertFileConflict", ["n": n])
        case "vault_conflict":
            let n = meta?.count ?? alert.count ?? 1
            return hub.t("systemAlertVaultConflict", ["n": n])
        case "update_rollback":
            let fromVer = (meta?.fromVersion?.trimmingCharacters(in: .whitespacesAndNewlines)).flatMap { $0.isEmpty ? nil : $0 } ?? "?"
            let toVer = (meta?.toVersion?.trimmingCharacters(in: .whitespacesAndNewlines)).flatMap { $0.isEmpty ? nil : $0 } ?? "?"
            return hub.t("systemAlertUpdateRollback", ["from": fromVer, "to": toVer])
        default:
            return alert.title ?? alert.message ?? alert.code
        }
    }

    private func formatActionLabel(_ alert: SystemAlert) -> String {
        switch alert.code {
        case "project_diverged", "project_sync_failed":
            return hub.t("systemAlertActionProjects")
        case "model_quota_warning":
            return hub.t("systemAlertActionQuota")
        case "file_conflict":
            return hub.t("systemAlertActionConflicts")
        case "vault_conflict":
            return hub.t("systemAlertActionVault")
        case "update_rollback":
            return hub.t("systemAlertActionUpdates")
        default:
            return hub.t("systemAlertActionResolve")
        }
    }

    private func dismissAlert(_ alert: SystemAlert) {
        hub.systemAlerts.removeAll { $0.id == alert.id }
        Task {
            let encoded = alert.id.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? alert.id
            if let resp: SystemAlertsResp = try? await hub.callAPI("/api/system/alerts/\(encoded)/dismiss", method: "POST", body: [:]) {
                if let list = resp.alerts {
                    hub.systemAlerts = list
                }
            }
        }
    }

    var body: some View {
        let alerts = hub.systemAlerts
        if !alerts.isEmpty, let primary = alerts.first {
            let hasCritical = alerts.contains { $0.severity == "critical" }
            let iconColor = hasCritical ? p.danger : p.busyInk
            let content = VStack(alignment: .leading, spacing: 8) {
                HStack(alignment: .center, spacing: 8) {
                    Image(systemName: "exclamationmark.triangle.fill")
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(iconColor)
                        .accessibilityHidden(true)
                    Text(expanded && alerts.count > 1 ? hub.t("systemAlertBannerTitleMulti", ["n": alerts.count]) : formatAlertMessage(primary))
                        .font(AppFont.font(.secondary, weight: .medium))
                        .foregroundStyle(p.text)
                        .lineLimit(2)
                        .frame(maxWidth: .infinity, alignment: .leading)
                    if alerts.count > 1 {
                        Button(expanded ? hub.t("systemAlertBannerCollapse") : "+\(alerts.count - 1)") {
                            expanded.toggle()
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .accessibilityLabel(hub.t(expanded ? "systemAlertBannerCollapse" : "systemAlertBannerExpand"))
                    }
                    if !expanded || alerts.count == 1 {
                        Button(formatActionLabel(primary)) {
                            router.openSystemAlert(primary, compact: compact)
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                    }
                    if alerts.count == 1 && primary.dismissible == true {
                        Button(hub.t("systemAlertDismiss")) {
                            dismissAlert(primary)
                        }
                        .buttonStyle(.borderless)
                        .controlSize(platformControlSize)
                    }
                }
                if expanded && alerts.count > 1 {
                    Divider()
                    ForEach(alerts) { alert in
                        HStack(alignment: .center, spacing: 8) {
                            Image(systemName: "exclamationmark.triangle.fill")
                                .font(AppFont.font(.caption))
                                .foregroundStyle(alert.severity == "critical" ? p.danger : p.busyInk)
                                .accessibilityHidden(true)
                            Text(formatAlertMessage(alert))
                                .font(AppFont.font(.secondary))
                                .foregroundStyle(p.text)
                                .lineLimit(2)
                                .frame(maxWidth: .infinity, alignment: .leading)
                            Button(formatActionLabel(alert)) {
                                router.openSystemAlert(alert, compact: compact)
                            }
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                            if alert.dismissible == true {
                                Button(hub.t("systemAlertDismiss")) {
                                    dismissAlert(alert)
                                }
                                .buttonStyle(.borderless)
                                .controlSize(platformControlSize)
                            }
                        }
                    }
                }
            }
            if embeddedInCard {
                content
                    .frame(maxWidth: .infinity, alignment: .leading)
            } else {
                content
                    .padding(.horizontal, 14)
                    .padding(.vertical, 8)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(p.card)
            }
        }
    }
}

private struct RoutineTemplateCardButtonStyle: ButtonStyle {
    @Environment(\.palette) private var p
    var selected: Bool
    @State private var hovering = false

    func makeBody(configuration: Configuration) -> some View {
        let shape = RoundedRectangle(cornerRadius: 14, style: .continuous)
        let fill: Color = {
            if configuration.isPressed { return p.sel }
            if selected { return p.sel }
            if hovering { return p.s1 }
            return p.formCard
        }()
        let borderColor: Color = selected ? p.accent : (hovering ? p.s3 : p.s2)
        let borderWidth: CGFloat = selected ? 1.5 : 0.75
        configuration.label
            .background(fill, in: shape)
            .overlay(shape.strokeBorder(borderColor, lineWidth: borderWidth))
            .contentShape(shape)
            .animation(.easeOut(duration: 0.12), value: hovering)
            .animation(.easeOut(duration: 0.10), value: configuration.isPressed)
            .animation(.easeOut(duration: 0.14), value: selected)
            .onHover { hovering = $0 }
    }
}

private struct RoutineTemplateStrip: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    var selectedTemplateId: String?
    var onSelect: (RoutineTemplate) -> Void

    var body: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(alignment: .top, spacing: 8) {
                ForEach(RoutineTemplate.builtIn) { tpl in
                    let isSelected = selectedTemplateId == tpl.id
                    let name = hub.t(tpl.nameKey)
                    let desc = hub.t(tpl.descKey)
                    Button {
                        onSelect(tpl)
                    } label: {
                        VStack(alignment: .leading, spacing: 4) {
                            HStack(alignment: .center, spacing: 6) {
                                Image(systemName: tpl.symbol)
                                    .font(AppFont.font(.caption, weight: .semibold))
                                    .foregroundStyle(isSelected ? p.accent : p.text2)
                                    .accessibilityHidden(true)
                                Text(name)
                                    .font(AppFont.font(.secondary, weight: .semibold))
                                    .foregroundStyle(p.text)
                                    .lineLimit(1)
                                    .truncationMode(.tail)
                                Spacer(minLength: 2)
                                if isSelected {
                                    Image(systemName: "checkmark.circle.fill")
                                        .font(AppFont.font(.caption, weight: .semibold))
                                        .foregroundStyle(p.accent)
                                        .accessibilityHidden(true)
                                }
                            }
                            Text(desc)
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.text2)
                                .lineLimit(2)
                                .multilineTextAlignment(.leading)
                                .fixedSize(horizontal: false, vertical: true)
                            Spacer(minLength: 2)
                            Text(tpl.cron)
                                .font(AppFont.font(.caption, design: .monospaced))
                                .foregroundStyle(p.mute)
                                .lineLimit(1)
                        }
                        .padding(.horizontal, 12)
                        .padding(.vertical, 10)
                        .frame(minWidth: 212, maxWidth: 212, minHeight: platformMinHitTarget, maxHeight: .infinity, alignment: .topLeading)
                    }
                    .buttonStyle(RoutineTemplateCardButtonStyle(selected: isSelected))
                    .accessibilityLabel("\(name), \(desc), Cron \(tpl.cron)")
                    .accessibilityAddTraits(isSelected ? .isSelected : [])
                    .help(desc)
                }
            }
            .fixedSize(horizontal: false, vertical: true)
            .padding(.horizontal, 1)
            .padding(.vertical, 2)
        }
    }
}

struct RoutineEditor: View {
    @Environment(HubStore.self) private var hub; @Environment(\.dismiss) private var dismiss; @Environment(\.palette) private var p; var botId: String
    var routine: RoutineItem?
    var allowBotSelection: Bool = false; @State private var selectedBotId: String; @State private var draft: RoutineFormDraft; @State private var selectedTemplateId: String? = nil; @State private var showAdvanced = false; @State private var saving = false; @State private var err = ""; @State private var saveFeedback = 0; @State private var templateFeedback = 0; init(botId: String, routine: RoutineItem?, allowBotSelection: Bool = false) { self.botId = botId; self.routine = routine; self.allowBotSelection = allowBotSelection; _selectedBotId = State(initialValue: botId); _draft = State(initialValue: RoutineFormDraft.from(routine)) }; private func modeLabel(_ m: RoutineTriggerMode) -> String { switch m { case .interval: return hub.t("rtModeInterval"); case .daily: return hub.t("rtModeDaily"); case .cron: return hub.t("rtModeCron"); case .once: return hub.t("rtModeOnce"); case .webhook: return hub.t("rtModeWebhook") } }; private var activeBotId: String { (routine == nil && allowBotSelection ? selectedBotId : botId).trimmingCharacters(in: .whitespacesAndNewlines) }
    private var advancedConfiguredCount: Int {
        var n = 0
        if draft.mode.supportsTimezone && !draft.timezone.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { n += 1 }
        if draft.mode.supportsWatch && !draft.watchCommand.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { n += 1 }
        if draft.mode != .webhook && draft.webhookTrigger { n += 1 }
        if !draft.webhookUrl.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { n += 1 }
        if draft.delivery != "receipt" { n += 1 }
        if !draft.permMode.isEmpty { n += 1 }
        if !draft.targetDevice.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { n += 1 }
        if draft.failoverPolicy != "auto" { n += 1 }
        if draft.onError != "notify" { n += 1 }
        if !draft.envRefs.isEmpty { n += 1 }
        if !draft.requiresBinsText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { n += 1 }
        if !draft.setupCommand.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { n += 1 }
        if !draft.workloadKey.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { n += 1 }
        if !draft.harness.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || !draft.model.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { n += 1 }
        return n
    }
    private var selectedBot: BotStatus? { hub.bot(for: activeBotId) }; private var botHarness: String { (selectedBot?.harness ?? "").trimmingCharacters(in: .whitespacesAndNewlines) }; private var botModel: String { (selectedBot?.model ?? "").trimmingCharacters(in: .whitespacesAndNewlines) }; private var isFollowingBotHarness: Bool { draft.harness.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }; private var installedHarnesses: [HarnessInfo] { installedHarnessList(from: hub) }; private var effectiveHarness: String { let explicit = draft.harness.trimmingCharacters(in: .whitespacesAndNewlines); if !explicit.isEmpty { return explicit }; if !botHarness.isEmpty { return botHarness }; let def = (hub.settings?.defaultHarness ?? "").trimmingCharacters(in: .whitespacesAndNewlines); if !def.isEmpty { return def }; return installedHarnesses.first?.id ?? "" }
    private var effectiveDefaultRawModel: String { let harnessDefault = resolveHarnessDefaultModel(effectiveHarness, settings: hub.settings); if isFollowingBotHarness && !botModel.isEmpty { return botModel }; return harnessDefault }; private var followBotHarnessLabel: String { let label = harnessDisplayLabel(botHarness, from: hub); return label.isEmpty ? hub.t("rtHarnessFollowBotPlain") : hub.t("rtHarnessFollowBot", ["harness": label]) }; private var botAccentColor: Color { if let idx = hub.botIndex(for: activeBotId) { return p.bot(activeBotId, idx, custom: selectedBot?.color).accent }; return p.accent }
    private var deviceOptions: [(String, String)] {
        var out: [(String, String)] = [("", hub.t("rtTargetDeviceAuto"))]
        var seen = Set<String>()
        for peer in hub.clusterStatus?.peers ?? [] where peer.scheduleMode != "client_only" && !peer.id.isEmpty {
            let key = peer.id.lowercased()
            if seen.insert(key).inserted { out.append((peer.id, peer.name.isEmpty ? peer.id : peer.name)) }
        }
        if out.count == 1 {
            for host in hub.clusterStatus?.hosts ?? [] where host.priorityTier != "client_only" && !host.hostId.isEmpty {
                let key = host.hostId.lowercased()
                if seen.insert(key).inserted { out.append((host.hostId, host.name.isEmpty ? host.hostId : host.name)) }
            }
        }
        let cur = draft.targetDevice.trimmingCharacters(in: .whitespacesAndNewlines)
        if !cur.isEmpty && !seen.contains(cur.lowercased()) { out.append((cur, cur)) }
        return out
    }
    var body: some View {
        HubSheetScaffold(title: routine == nil ? hub.t("routines") : (routine?.name ?? hub.t("routines")), closeTitle: hub.t("cancel"), onClose: { dismiss() }, actionTitle: hub.t("rtSaveBtn"), loading: saving, onAction: { save() }) {
            Form {
                if !err.isEmpty { Section { StatusText(text: err) } }
                if routine == nil {
                    Section {
                        RoutineTemplateStrip(selectedTemplateId: selectedTemplateId, onSelect: selectTemplate)
                            .hubChromelessFormRow()
                    } header: {
                        Text(hub.t("rtTplSectionTitle"))
                    }
                }
                Section {
                    if allowBotSelection && routine == nil {
                        HubMenuPicker(
                            title: hub.t("rtBotField"),
                            selection: Binding(
                                get: { selectedBotId },
                                set: { nextBotId in
                                    let prevH = (hub.bot(for: selectedBotId)?.harness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                                    let nextH = (hub.bot(for: nextBotId)?.harness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                                    selectedBotId = nextBotId
                                    if isFollowingBotHarness && !nextH.isEmpty && nextH != prevH { draft.model = ""; Task { _ = try? await hub.loadModels(nextH) } }
                                }
                            ),
                            options: hub.bots.map { ($0.id, $0.displayName) }
                        )
                    }
                    HubFormField(label: hub.t("rtNamePh")) { TextField(hub.t("rtNamePh"), text: $draft.name) }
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
                    switch draft.mode { case .interval: HubFormField(label: hub.t("rtEveryPh")) { TextField(hub.t("rtEveryPh"), text: $draft.every).monoInput().numberPadKeyboard() }; case .daily: HubFormField(label: hub.t("rtDailyPh")) { TextField(hub.t("rtDailyPh"), text: $draft.daily).monoInput() }; case .cron: HubFormField(label: hub.t("rtCronPh")) { TextField(hub.t("rtCronPh"), text: $draft.cron).monoInput() }; case .once: HubFormField(label: hub.t("rtRunAt")) { TextField(hub.t("rtRunAt"), text: $draft.runAt, prompt: Text(hub.t("rtRunAtPh"))).monoInput() }; case .webhook: EmptyView() }
                    if draft.mode == .webhook {
                        HubFormField(label: hub.t("rtWebhookSecretPh")) { SecureField(draft.secretSet && !draft.clearSecret ? hub.t("rtWebhookSecretSetPh") : hub.t("rtWebhookSecretPh"), text: $draft.secret).disabled(draft.clearSecret) }
                        if draft.secretSet { Toggle(hub.t("rtWebhookClearSecret"), isOn: Binding(get: { draft.clearSecret }, set: { draft.clearSecret = $0; if $0 { draft.secret = "" } })).tint(p.sageInk) }
                    }
                    HubFormField(label: hub.t("rtPromptPh")) {
                        HubMultilineTextEditor(
                            text: $draft.prompt,
                            placeholder: hub.t("rtPromptPh"),
                            accessibilityLabel: hub.t("rtPromptPh"),
                            minHeight: 112,
                            maxHeight: 220
                        )
                    }
                    Toggle(hub.t("rtEnabled"), isOn: $draft.enabled).tint(p.sageInk)
                }
                Section {
                    DisclosureGroup(isExpanded: $showAdvanced) {
                        if draft.mode.supportsTimezone {
                            HubFormField(label: hub.t("rtTimezone")) {
                                HStack(spacing: 8) {
                                    TextField(hub.t("rtTimezone"), text: $draft.timezone, prompt: Text(hub.t("rtTimezonePh"))).monoInput()
                                    Menu {
                                        Button(hub.t("rtTimezoneInheritOption")) { draft.timezone = "" }
                                        Divider()
                                        ForEach(commonIANATimezones, id: \.self) { tz in
                                            Button {
                                                draft.timezone = tz
                                            } label: {
                                                if draft.timezone.trimmingCharacters(in: .whitespacesAndNewlines) == tz {
                                                    Label(tz, systemImage: "checkmark")
                                                } else {
                                                    Text(tz)
                                                }
                                            }
                                        }
                                    } label: {
                                        Image(systemName: "globe")
                                            .foregroundStyle(p.accent)
                                            .hubTouchTarget()
                                    }
                                    .menuIndicator(.hidden)
                                    .accessibilityLabel(hub.t("rtTimezone"))
                                    .help(hub.t("rtTimezone"))
                                }
                            }
                        }
                        if draft.mode.supportsWatch {
                            HubFormField(label: hub.t("rtWatchCommand")) { TextField(hub.t("rtWatchCommand"), text: $draft.watchCommand, prompt: Text(hub.t("rtWatchCommandPh"))).monoInput() }
                            if !draft.watchCommand.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { HubInlineField(label: hub.t("rtWatchTimeoutSec")) { TextField(hub.t("rtWatchTimeoutSec"), text: $draft.watchTimeoutSec, prompt: Text("30")).monoInput().numberPadKeyboard() } }
                        }
                        if draft.mode != .webhook {
                            Toggle(hub.t("rtAllowWebhook"), isOn: $draft.webhookTrigger).tint(p.sageInk)
                            if draft.webhookTrigger {
                                HubFormField(label: hub.t("rtWebhookSecretPh")) { SecureField(draft.secretSet && !draft.clearSecret ? hub.t("rtWebhookSecretSetPh") : hub.t("rtWebhookSecretPh"), text: $draft.secret).disabled(draft.clearSecret) }
                                if draft.secretSet { Toggle(hub.t("rtWebhookClearSecret"), isOn: Binding(get: { draft.clearSecret }, set: { draft.clearSecret = $0; if $0 { draft.secret = "" } })).tint(p.sageInk) }
                            }
                        }
                        HubFormField(label: hub.t("rtWebhookUrlPh")) { TextField(hub.t("rtWebhookUrlPh"), text: $draft.webhookUrl).monoInput().urlKeyboard() }
                        HubSegmentedPicker(selection: $draft.delivery, options: [("receipt", hub.t("rtDeliveryReceipt")), ("notify", hub.t("rtDeliveryNotify")), ("none", hub.t("rtDeliveryNone"))])
                        VStack(alignment: .leading, spacing: 6) {
                            Text(hub.t("rtPermMode")).font(AppFont.font(.secondary)).foregroundStyle(p.text2)
                            HubSegmentedPicker(selection: $draft.permMode, options: [("", hub.t("rtPermFollow")), ("auto", hub.t("permMode_auto")), ("plan", hub.t("permMode_plan"))])
                        }
                        HubMenuPicker(
                            title: hub.t("rtTargetDevice"),
                            selection: Binding(get: { draft.targetDevice }, set: { draft.setTargetDevice($0) }),
                            options: deviceOptions
                        )
                        Text(hub.t("rtPortabilityHint"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                            .fixedSize(horizontal: false, vertical: true)
                        if draft.hasPortabilityRisk {
                            StatusText(text: hub.t("rtPortabilityWarn"))
                        }
                        if !draft.targetDevice.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || draft.failoverPolicy != "auto" {
                            HubMenuPicker(title: hub.t("rtFailoverPolicy"), selection: $draft.failoverPolicy, options: [("auto", hub.t("rtFailoverAuto")), ("primary_only", hub.t("rtFailoverPrimaryOnly"))])
                        }
                        HubMenuPicker(title: hub.t("rtOnErrorLabel"), selection: $draft.onError, options: [("notify", hub.t("rtOnErrorNotify")), ("triage", hub.t("rtOnErrorTriage")), ("auto_heal", hub.t("rtOnErrorAutoHeal"))])
                        HubFormField(label: hub.t("rtRequiresBins")) { TextField(hub.t("rtRequiresBins"), text: $draft.requiresBinsText, prompt: Text(hub.t("rtRequiresBinsPh"))).monoInput() }
                        HubFormField(label: hub.t("rtSetupCommand")) { TextField(hub.t("rtSetupCommand"), text: $draft.setupCommand, prompt: Text(hub.t("rtSetupCommandPh"))).monoInput() }
                        HubFormField(label: hub.t("rtWorkloadKey")) { TextField(hub.t("rtWorkloadKey"), text: $draft.workloadKey, prompt: Text(hub.t("rtWorkloadKeyPh"))).monoInput() }
                        HubFormField(label: hub.t("statModel")) {
                            HarnessModelFieldRow(
                                title: hub.t("statModel"),
                                harness: $draft.harness,
                                model: $draft.model,
                                placeholder: isFollowingBotHarness ? hub.t("rtModelPh") : hub.t("rtModelHarnessPh"),
                                allowFollowParent: true,
                                followParentLabel: followBotHarnessLabel,
                                followParentSub: effectiveDefaultRawModel.isEmpty ? "" : formatCompactModelSummary(effectiveDefaultRawModel, catalogModels: hub.models[effectiveHarness] ?? [], displayNames: hub.modelNames[effectiveHarness]),
                                accentColor: botAccentColor,
                                onError: { err = $0 }
                            )
                        }
                    } label: {
                        HStack(spacing: 8) {
                            Text(hub.t("rtAdvancedSettings")).font(AppFont.font(.body, weight: .medium)).foregroundStyle(p.text)
                            Spacer(minLength: 4)
                            if advancedConfiguredCount > 0 {
                                Text(hub.t("rtAdvancedConfigured", ["n": advancedConfiguredCount]))
                                    .font(AppFont.font(.caption, weight: .medium))
                                    .foregroundStyle(p.text2)
                                    .padding(.horizontal, 8)
                                    .padding(.vertical, 2)
                                    .background(p.s1, in: Capsule())
                            }
                        }
                    }
                }
                if showAdvanced && (hub.vaultSupported || !draft.envRefs.isEmpty) {
                    VaultEnvRefsSection(selectedRefs: $draft.envRefs)
                }
            }.hubForm()
        }.interactiveDismissDisabled(saving).hubClearInitialFocus().sensoryFeedback(.success, trigger: saveFeedback).sensoryFeedback(.selection, trigger: templateFeedback)
        .onAppear {
            if selectedBotId.isEmpty, let first = hub.bots.first?.id { selectedBotId = first }
        }
        .task {
            if hub.settings == nil { _ = try? await hub.loadSettings() }
            if hub.clusterStatus == nil { _ = try? await hub.fetchClusterStatus() }
            if !effectiveHarness.isEmpty && (hub.models[effectiveHarness] ?? []).isEmpty { _ = try? await hub.loadModels(effectiveHarness) }
        }.onChange(of: routine?.id) { _, _ in selectedBotId = botId; draft = RoutineFormDraft.from(routine); selectedTemplateId = nil; showAdvanced = false; err = "" }
    }
    private func selectTemplate(_ tpl: RoutineTemplate) {
        let name = hub.t(tpl.nameKey)
        let prompt = hub.t(tpl.promptKey)
        if selectedTemplateId == tpl.id && draft.matchesTemplate(tpl, name: name, prompt: prompt) {
            selectedTemplateId = nil
            draft.resetTemplateFields()
        } else {
            selectedTemplateId = tpl.id
            draft.applyTemplate(tpl, name: name, prompt: prompt)
        }
        err = ""
        templateFeedback += 1
    }
    private func save() { let targetBotId = (routine == nil && allowBotSelection ? selectedBotId : botId).trimmingCharacters(in: .whitespacesAndNewlines); if targetBotId.isEmpty { err = hub.t("rtBotRequired"); return }; let result = draft.buildPayload(); if let errKey = result.errorKey { err = hub.t(errKey); return }; guard let body = result.body else { return }; err = ""; saving = true; Task { do { if let id = routine?.id { try await hub.updateRoutine(targetBotId, id, body) } else { try await hub.createRoutine(targetBotId, body) }; saveFeedback += 1; dismiss() } catch { err = errText(error, hub.t("rtSaveFailed")) }; saving = false } }
}
