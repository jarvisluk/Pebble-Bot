import SwiftUI

@MainActor
private func cloneAttributionBadgeText(taskAlias: String?, taskTitle: String?, taskId: String?, hub: HubStore) -> String? {
    let alias = (taskAlias ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    if !alias.isEmpty {
        let clean = alias.hasPrefix("@") ? String(alias.dropFirst()) : alias
        if !clean.isEmpty { return hub.t("cloneFromBadge", ["name": clean]) }
    }
    let title = (taskTitle ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    if !title.isEmpty { return hub.t("cloneSourceBadge", ["name": title]) }
    let tid = (taskId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    if !tid.isEmpty { return hub.t("cloneSourceBadge", ["name": tid]) }
    return nil
}

struct QuestionCardView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    var question: PendingQuestion
    var pal: BotPalette
    var inSidebar: Bool = false
    @State private var singles: [String: String] = [:]
    @State private var multis: [String: [String]] = [:]
    @State private var bools: [String: Bool] = [:]
    @State private var customText: [String: String] = [:]
    @State private var customActive: [String: Bool] = [:]
    @State private var submitting = false
    @State private var replyErr = ""
    @State private var submitFeedbackSeq = 0

    var body: some View {
        let eyebrowParts = [
            hub.t("questionWaitingBadge"),
            taskDeviceLabel(question.deviceId, nodes: hub.nodes),
            cloneAttributionBadgeText(taskAlias: question.taskAlias, taskTitle: question.taskTitle, taskId: question.taskId, hub: hub)
        ]
        .compactMap { $0 }
        .filter { !$0.isEmpty }

        ChatL4CardContainer(inSidebar: inSidebar, warning: false) {
            ChatL4Eyebrow(
                text: eyebrowParts.joined(separator: " · "),
                dotColor: p.busy,
                textColor: p.busyInk
            )
            Text((question.title ?? "").isEmpty ? hub.t("questionTitle") : question.title!)
                .font(AppFont.font(.cardTitle, weight: .semibold))
                .foregroundStyle(p.text)
                .fixedSize(horizontal: false, vertical: true)
            ForEach(question.fields, id: \.key) { f in fieldView(f) }
            if !replyErr.isEmpty { StatusText(text: replyErr) }
            ViewThatFits(in: .horizontal) {
                HStack(spacing: 8) {
                    Spacer(minLength: 0)
                    questionActionButtons
                }
                FlowLayout(spacing: 8) { questionActionButtons }
            }
            .padding(.top, 2)
        }
        .onAppear { seedDefaults() }
        .onChange(of: question.id) { _, _ in seedDefaults() }
        .sensoryFeedback(.impact(weight: .medium), trigger: submitFeedbackSeq)
    }
    @ViewBuilder private func fieldView(_ f: QuestionField) -> some View {
        let isMulti = f.type == "multiselect"; let opts = f.options ?? []
        VStack(alignment: .leading, spacing: 8) {
            if !(f.title ?? "").isEmpty || isMulti {
                HStack {
                    if let title = f.title, !title.isEmpty { Text(title).font(AppFont.font(.body, weight: .semibold)).foregroundStyle(p.text) }
                    Spacer()
                    if isMulti { Text(hub.t("questionMultiHint")).font(AppFont.font(.caption)).foregroundStyle(p.mute) }
                }
            }
            if let desc = f.description, !desc.isEmpty { Text(desc).font(AppFont.font(.secondary)).foregroundStyle(p.text2) }
            if f.type == "boolean" {
                HStack(spacing: 8) {
                    boolButton(f.key, value: true, label: hub.t("questionYes"))
                    boolButton(f.key, value: false, label: hub.t("questionNo"))
                }
            } else if !opts.isEmpty {
                VStack(spacing: 8) {
                    ForEach(opts, id: \.value) { opt in
                        let active = isMulti
                            ? (multis[f.key] ?? []).contains(opt.value)
                            : (!(customActive[f.key] ?? false) && singles[f.key] == opt.value)
                        Button {
                            if isMulti {
                                var list = multis[f.key] ?? []
                                if let idx = list.firstIndex(of: opt.value) { list.remove(at: idx) }
                                else { list.append(opt.value) }
                                multis[f.key] = list
                            } else { customActive[f.key] = false; singles[f.key] = opt.value }
                        } label: {
                            HStack(spacing: 10) {
                                Image(systemName: active ? (isMulti ? "checkmark.square.fill" : "checkmark.circle.fill") : (isMulti ? "square" : "circle")).font(AppFont.font(.body, weight: .semibold)).foregroundStyle(active ? pal.ink : p.mute).accessibilityHidden(true)
                                VStack(alignment: .leading, spacing: 2) {
                                    Text((opt.label ?? "").isEmpty ? opt.value : opt.label!).font(AppFont.font(.body, weight: .semibold)).foregroundStyle(p.text)
                                    if let d = opt.description, !d.isEmpty { Text(d).font(AppFont.font(.caption)).foregroundStyle(p.text2) }
                                }
                            }.frame(maxWidth: .infinity, minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading).padding(.horizontal, 12).padding(.vertical, 10).background(active ? pal.soft : p.s1, in: RoundedRectangle(cornerRadius: 12, style: .continuous)).overlay(RoundedRectangle(cornerRadius: 12, style: .continuous) .stroke(active ? pal.ink : Color.clear, lineWidth: 1)).contentShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
                        }.buttonStyle(PressStyle()).accessibilityAddTraits(active ? .isSelected : []).disabled(submitting)
                    }
                    if f.custom == true {
                        TextField(hub.t("questionCustomPlaceholder"), text: Binding(
                            get: { customText[f.key] ?? "" },
                            set: { v in
                                customText[f.key] = v
                                if !isMulti { customActive[f.key] = !v.isEmpty }
                            }
                        )).textFieldStyle(.plain).font(AppFont.font(.body)).submitLabel(.done).frame(minHeight: platformIsTouch ? platformMinHitTarget : 0).padding(.horizontal, 12).padding(.vertical, 6).background(p.s1, in: RoundedRectangle(cornerRadius: 12, style: .continuous)).disabled(submitting)
                    }
                }
            } else { let rawField = TextField(f.placeholder ?? hub.t("questionInputPlaceholder"), text: Binding(get: { singles[f.key] ?? "" }, set: { singles[f.key] = $0 })).textFieldStyle(.plain).font(AppFont.font(.body)).submitLabel(.done).accessibilityLabel(f.title ?? f.placeholder ?? hub.t("questionInputPlaceholder")).frame(minHeight: platformIsTouch ? platformMinHitTarget : 0).padding(.horizontal, 12).padding(.vertical, 6).background(p.s1, in: RoundedRectangle(cornerRadius: 12, style: .continuous)).disabled(submitting); if f.type == "integer" { rawField.numberPadKeyboard() } else { rawField } }
        }
    }
    @ViewBuilder private var questionActionButtons: some View {
        Button(hub.t("questionCancel")) { submit(cancelled: true) }.buttonStyle(.bordered).disabled(submitting)
        Button(hub.t("questionSubmit")) { submit(cancelled: false) }.buttonStyle(.borderedProminent).tint(pal.accent).hubProminentForeground(disabled: submitting || !canSubmit, activeForeground: pal.text).disabled(submitting || !canSubmit)
    }
    private func boolButton(_ key: String, value: Bool, label: String) -> some View { let active = bools[key] == value; return Button { bools[key] = value } label: { HStack(spacing: 6) { Image(systemName: active ? "checkmark.circle.fill" : "circle").font(AppFont.font(.body, weight: .semibold)).foregroundStyle(active ? pal.ink : p.mute).accessibilityHidden(true); Text(label).font(AppFont.font(.body, weight: .semibold)).foregroundStyle(p.text) }.frame(maxWidth: .infinity, minHeight: platformIsTouch ? platformMinHitTarget : 0).padding(.vertical, 8).background(active ? pal.soft : p.s1, in: RoundedRectangle(cornerRadius: 12, style: .continuous)).overlay(RoundedRectangle(cornerRadius: 12, style: .continuous) .stroke(active ? pal.ink : Color.clear, lineWidth: 1)).contentShape(RoundedRectangle(cornerRadius: 12, style: .continuous)) }.buttonStyle(PressStyle()).accessibilityAddTraits(active ? .isSelected : []).disabled(submitting) }
    private var canSubmit: Bool { question.fields.allSatisfy { f in guard f.required == true else { return true }; if f.type == "multiselect" { let c = (customText[f.key] ?? "").trimmingCharacters(in: .whitespacesAndNewlines); return !(multis[f.key] ?? []).isEmpty || (f.custom == true && !c.isEmpty) }; if f.type == "boolean" { return bools[f.key] != nil }; if !(f.options ?? []).isEmpty, customActive[f.key] == true { return !(customText[f.key] ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }; return !(singles[f.key] ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty } }; private func seedDefaults() { var s: [String: String] = [:]; var m: [String: [String]] = [:]; var b: [String: Bool] = [:]; for f in question.fields { if f.type == "multiselect" { m[f.key] = f.default?.stringArrayValue ?? [] } else if f.type == "boolean" { if let bv = f.default?.boolValue { b[f.key] = bv } } else if let sv = f.default?.stringValue { s[f.key] = sv } }; singles = s; multis = m; bools = b; customText = [:]; customActive = [:]; submitting = false }
    private func submit(cancelled: Bool) { guard !submitting else { return }; submitFeedbackSeq += 1; replyErr = ""; submitting = true; var answers: [String: Any] = [:]; if !cancelled { for f in question.fields { if f.type == "multiselect" { var list = multis[f.key] ?? []; let c = (customText[f.key] ?? "").trimmingCharacters(in: .whitespacesAndNewlines); if f.custom == true, !c.isEmpty, !list.contains(c) { list.append(c) }; answers[f.key] = list } else if f.type == "boolean" { answers[f.key] = bools[f.key] ?? false } else if f.type == "integer" { let raw = (singles[f.key] ?? "").trimmingCharacters(in: .whitespacesAndNewlines); if let n = Int(raw) { answers[f.key] = n } } else if f.type == "number" { let raw = (singles[f.key] ?? "").trimmingCharacters(in: .whitespacesAndNewlines); if let n = Double(raw) { answers[f.key] = n } } else if !(f.options ?? []).isEmpty, customActive[f.key] == true { answers[f.key] = (customText[f.key] ?? "").trimmingCharacters(in: .whitespacesAndNewlines) } else { answers[f.key] = singles[f.key] ?? "" } } }; Task { do { try await hub.replyQuestion(id: question.id, answers: answers, cancelled: cancelled) } catch { replyErr = errText(error, hub.t("updateFailed")) }; submitting = false } }
}
private let approvalExpiryFormatter: ISO8601DateFormatter = {
    let f = ISO8601DateFormatter()
    f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
    return f
}()

private let approvalExpiryFallbackFormatter: ISO8601DateFormatter = {
    let f = ISO8601DateFormatter()
    f.formatOptions = [.withInternetDateTime]
    return f
}()

enum ApprovalExpiryLogic {
    static let refreshInterval: TimeInterval = 15

    static func parseDate(_ raw: String?) -> Date? {
        guard let s = raw?.trimmingCharacters(in: .whitespacesAndNewlines), !s.isEmpty else { return nil }
        return approvalExpiryFormatter.date(from: s) ?? approvalExpiryFallbackFormatter.date(from: s)
    }

    static func format(expiresDate: Date?, now: Date, translate: (String, [String: Any]) -> String) -> (text: String, expired: Bool)? {
        guard let date = expiresDate else { return nil }
        let remaining = date.timeIntervalSince(now)
        if remaining <= 0 {
            return (translate("approvalExpired", [:]), true)
        }
        let totalSec = Int(ceil(remaining))
        if totalSec < 60 {
            return (translate("approvalExpiresInSec", ["sec": max(1, totalSec)]), false)
        }
        let mins = Int(ceil(remaining / 60.0))
        return (translate("approvalExpiresInMin", ["min": mins]), false)
    }

    static func shouldRefresh(expiresDate: Date?, now: Date, energyTierIsSuspended: Bool) -> Bool {
        guard !energyTierIsSuspended, let date = expiresDate else { return false }
        return date > now
    }

    static func nextScheduleDate(after current: Date, expiresDate: Date, interval: TimeInterval = refreshInterval) -> Date? {
        guard current < expiresDate else { return nil }
        let upcoming = current.addingTimeInterval(max(1, interval))
        return upcoming < expiresDate ? upcoming : expiresDate
    }
}

private struct BoundedExpiryTimelineSchedule: TimelineSchedule {
    let expiresDate: Date
    let interval: TimeInterval

    func entries(from startDate: Date, mode: TimelineScheduleMode) -> Entries {
        Entries(nextDate: startDate, expiresDate: expiresDate, interval: interval)
    }

    struct Entries: Sequence, IteratorProtocol {
        var nextDate: Date
        let expiresDate: Date
        let interval: TimeInterval
        private var finished = false

        mutating func next() -> Date? {
            if finished { return nil }
            let current = nextDate
            if let upcoming = ApprovalExpiryLogic.nextScheduleDate(after: current, expiresDate: expiresDate, interval: interval) {
                nextDate = upcoming
            } else {
                finished = true
            }
            return current
        }
    }
}

struct ApprovalCardView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.pebbleEnergyTier) private var energyTier
    var approval: PendingApproval
    var pal: BotPalette
    var inSidebar: Bool = false
    @State private var reason = ""
    @State private var showNote = false
    @State private var showDetails = false
    @State private var submitting = false
    @State private var err = ""
    @State private var submitFeedbackSeq = 0
    @State private var expiresDate: Date?

    init(approval: PendingApproval, pal: BotPalette, inSidebar: Bool = false) {
        self.approval = approval
        self.pal = pal
        self.inSidebar = inSidebar
        _expiresDate = State(initialValue: ApprovalExpiryLogic.parseDate(approval.expiresAt))
    }

    private var isWorkspaceAuth: Bool { approval.isWorkspaceAuth }
    private var isUpdate: Bool { approval.isUpdateApproval }
    private var isHighRisk: Bool { approval.isHighRiskApproval }

    private var kindLabel: String {
        if isWorkspaceAuth { return hub.t("permKind_workspace_auth") }
        let k = (approval.kind ?? "").isEmpty ? "other" : approval.kind!
        let key = "permKind_\(k)"
        let t = hub.t(key)
        return t == key ? k : t
    }
    private var wsDetails: WorkspaceAuthDetails? { approval.workspaceAuthDetails }
    private var updateDetails: UpdateApprovalDetails? { approval.updateApprovalDetails }
    private var resolvedActions: ResolvedApprovalActions {
        approval.resolvedActions { hub.t($0) }
    }
    private var displayTitle: String {
        if isUpdate { return hub.t("approvalUpdateTitle") }
        if let raw = approval.title?.trimmingCharacters(in: .whitespacesAndNewlines),
           !raw.isEmpty,
           raw != approval.toolName {
            return raw
        }
        return kindLabel.isEmpty ? hub.t("approvalTitle") : kindLabel
    }
    private var resolvedSummary: String? {
        if isUpdate { return nil }
        guard let raw = approval.summary?.trimmingCharacters(in: .whitespacesAndNewlines), !raw.isEmpty else { return nil }
        if let ws = wsDetails, raw == ws.taskSummary || raw == ws.path { return nil }
        return raw
    }
    private var hasDetailsSection: Bool {
        if isWorkspaceAuth { return false }
        if isUpdate {
            return (updateDetails?.hasTechnicalDetails == true) || !(approval.rawInputPretty ?? "").isEmpty
        }
        let hasTool = !approval.toolName.isEmpty
        let hasRaw = !(approval.rawInputPretty ?? "").isEmpty
        return hasTool || hasRaw
    }

    var body: some View {
        let actions = resolvedActions
        let devLabel: String? = (!isWorkspaceAuth && !isUpdate) || (isWorkspaceAuth && (wsDetails?.deviceName.isEmpty ?? true))
            ? taskDeviceLabel(approval.deviceId, nodes: hub.nodes)
            : nil
        let cloneBadge = cloneAttributionBadgeText(taskAlias: approval.taskAlias, taskTitle: approval.taskTitle, taskId: approval.taskId, hub: hub)
        let eyebrowParts = [hub.t("approvalWaitingBadge"), kindLabel, devLabel, cloneBadge]
            .compactMap { $0 }
            .filter { !$0.isEmpty }

        ChatL4CardContainer(inSidebar: inSidebar, warning: isHighRisk) {
            if let date = expiresDate {
                let now = Date()
                if ApprovalExpiryLogic.shouldRefresh(
                    expiresDate: date,
                    now: now,
                    energyTierIsSuspended: energyTier == .suspended
                ) {
                    TimelineView(
                        BoundedExpiryTimelineSchedule(
                            expiresDate: date,
                            interval: ApprovalExpiryLogic.refreshInterval
                        )
                    ) { context in
                        let expiry = ApprovalExpiryLogic.format(expiresDate: date, now: context.date) { hub.t($0, $1) }
                        ChatL4Eyebrow(
                            text: eyebrowParts.joined(separator: " · "),
                            dotColor: isHighRisk ? p.danger : p.busy,
                            textColor: isHighRisk ? p.pinkInk : p.busyInk
                        ) {
                            if let expiry {
                                Text(expiry.text)
                                    .font(AppFont.font(.caption, weight: .medium))
                                    .foregroundStyle(expiry.expired ? p.pinkInk : p.mute)
                                    .lineLimit(1)
                            }
                        }
                    }
                } else {
                    let expiry = ApprovalExpiryLogic.format(expiresDate: date, now: now) { hub.t($0, $1) }
                    ChatL4Eyebrow(
                        text: eyebrowParts.joined(separator: " · "),
                        dotColor: isHighRisk ? p.danger : p.busy,
                        textColor: isHighRisk ? p.pinkInk : p.busyInk
                    ) {
                        if let expiry {
                            Text(expiry.text)
                                .font(AppFont.font(.caption, weight: .medium))
                                .foregroundStyle(expiry.expired ? p.pinkInk : p.mute)
                                .lineLimit(1)
                        }
                    }
                }
            } else {
                ChatL4Eyebrow(
                    text: eyebrowParts.joined(separator: " · "),
                    dotColor: isHighRisk ? p.danger : p.busy,
                    textColor: isHighRisk ? p.pinkInk : p.busyInk
                )
            }

            Text(displayTitle)
                .font(AppFont.font(.cardTitle, weight: .semibold))
                .foregroundStyle(p.text)
                .fixedSize(horizontal: false, vertical: true)

            if let upd = updateDetails {
                updateSummaryGrid(upd)
            } else if let ws = wsDetails, ws.hasDisplayContent {
                workspaceAuthDetailsBox(ws)
            }

            if let summary = resolvedSummary {
                Text(summary)
                    .font(AppFont.font(.secondary, design: .monospaced))
                    .foregroundStyle(p.text)
                    .textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(10)
                    .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
            }

            if hasDetailsSection {
                DisclosureGroup(isExpanded: $showDetails) {
                    detailsBody
                        .padding(.top, 6)
                } label: {
                    Text(hub.t("approvalViewDetails"))
                        .font(AppFont.font(.secondary, weight: .medium))
                        .foregroundStyle(p.text2)
                        .frame(minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading)
                        .contentShape(Rectangle())
                }
            }

            VStack(alignment: .leading, spacing: 6) {
                Button {
                    showNote.toggle()
                } label: {
                    HStack(spacing: 5) {
                        Image(systemName: showNote ? "minus.circle" : "plus.circle")
                            .font(AppFont.font(.secondary))
                            .accessibilityHidden(true)
                        Text(showNote ? hub.t("approvalHideNote") : hub.t("approvalAddNote"))
                            .font(AppFont.font(.secondary))
                    }
                    .foregroundStyle(p.text2)
                    .frame(minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .disabled(submitting)

                if showNote {
                    TextField(hub.t("approvalReasonPh"), text: $reason, prompt: Text(hub.t("approvalReasonPh")))
                        .textFieldStyle(.plain)
                        .font(AppFont.font(.body))
                        .submitLabel(.done)
                        .accessibilityLabel(hub.t("approvalReasonPh"))
                        .disabled(submitting)
                        .frame(minHeight: platformIsTouch ? platformMinHitTarget : 0)
                        .padding(.horizontal, 12)
                        .padding(.vertical, 8)
                        .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                }
            }

            if !err.isEmpty { StatusText(text: err) }

            ViewThatFits(in: .horizontal) {
                HStack(spacing: 8) {
                    Spacer(minLength: 0)
                    actionButtons(actions)
                }
                FlowLayout(spacing: 8) { actionButtons(actions) }
            }
            .padding(.top, 2)
        }
        .onChange(of: approval.id) { _, _ in
            reason = ""
            showNote = false
            showDetails = false
            submitting = false
            err = ""
            expiresDate = ApprovalExpiryLogic.parseDate(approval.expiresAt)
        }
        .onChange(of: approval.expiresAt) { _, newValue in
            expiresDate = ApprovalExpiryLogic.parseDate(newValue)
        }
        .sensoryFeedback(.impact(weight: .medium), trigger: submitFeedbackSeq)
    }

    @ViewBuilder
    private func updateSummaryGrid(_ upd: UpdateApprovalDetails) -> some View {
        let hostVal = [upd.hostLabel, upd.hostPlatform].filter { !$0.isEmpty }.joined(separator: " · ")
        VStack(alignment: .leading, spacing: 8) {
            kvRow(label: hub.t("approvalUpdateHostLabel"), value: hostVal.isEmpty ? "—" : hostVal, monospaced: false)
            kvRow(label: hub.t("approvalUpdateVersionLabel"), value: upd.versionChange.isEmpty ? "—" : upd.versionChange, monospaced: true)
            kvRow(label: hub.t("approvalUpdateTimingLabel"), value: hub.t("approvalUpdateTimingGraceful"), monospaced: false)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, 12)
        .padding(.vertical, 10)
        .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
    }

    @ViewBuilder
    private func kvRow(label: String, value: String, monospaced: Bool) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            Text(label)
                .font(AppFont.font(.caption, weight: .semibold))
                .foregroundStyle(p.mute)
                .frame(minWidth: 74, alignment: .leading)
            Text(value)
                .font(monospaced ? AppFont.font(.secondary, weight: .medium, design: .monospaced) : AppFont.font(.secondary, weight: .medium))
                .foregroundStyle(p.text)
                .textSelection(.enabled)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    private func localizedUpdateSource(_ raw: String) -> String {
        switch raw.lowercased() {
        case "local": return hub.t("approvalUpdateSourceLocal")
        case "peer": return hub.t("approvalUpdateSourcePeer")
        case "release": return hub.t("approvalUpdateSourceRelease")
        default: return raw
        }
    }

    @ViewBuilder
    private var detailsBody: some View {
        VStack(alignment: .leading, spacing: 8) {
            if let upd = updateDetails {
                let sourceText = [localizedUpdateSource(upd.source), upd.sourceDetail].filter { !$0.isEmpty }.joined(separator: " · ")
                if !sourceText.isEmpty {
                    detailBlock(label: hub.t("approvalUpdateSourceLabel"), value: sourceText, monospaced: false)
                }
                if !upd.localPath.isEmpty {
                    detailBlock(label: hub.t("approvalUpdatePathLabel"), value: upd.localPath, monospaced: true)
                }
                if !upd.installPath.isEmpty {
                    let installText = upd.installKind.isEmpty ? upd.installPath : "\(upd.installPath) (\(upd.installKind))"
                    detailBlock(label: hub.t("approvalUpdateTargetPathLabel"), value: installText, monospaced: true)
                }
                if !upd.sha256.isEmpty {
                    detailBlock(label: hub.t("approvalUpdateChecksumLabel"), value: upd.sha256, monospaced: true)
                }
                if !upd.requester.isEmpty {
                    detailBlock(label: hub.t("approvalUpdateRequesterLabel"), value: upd.requester, monospaced: true)
                }
            } else if !approval.toolName.isEmpty {
                detailBlock(label: hub.t("approvalToolLabel"), value: approval.toolName, monospaced: true)
            }
            if let rawPretty = approval.rawInputPretty, !rawPretty.isEmpty {
                VStack(alignment: .leading, spacing: 4) {
                    Text(hub.t("approvalUpdateRawParamsLabel"))
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(p.mute)
                    ScrollView(.vertical, showsIndicators: false) {
                        Text(rawPretty)
                            .font(AppFont.font(.caption, design: .monospaced))
                            .foregroundStyle(p.text2)
                            .textSelection(.enabled)
                            .fixedSize(horizontal: false, vertical: true)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .frame(maxHeight: 200)
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, 12)
        .padding(.vertical, 10)
        .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
    }

    @ViewBuilder
    private func detailBlock(label: String, value: String, monospaced: Bool) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(label)
                .font(AppFont.font(.caption, weight: .semibold))
                .foregroundStyle(p.mute)
            Text(value)
                .font(monospaced ? AppFont.font(.caption, design: .monospaced) : AppFont.font(.secondary))
                .foregroundStyle(p.text)
                .textSelection(.enabled)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    @ViewBuilder
    private func workspaceAuthDetailsBox(_ ws: WorkspaceAuthDetails) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            if !ws.deviceName.isEmpty {
                detailBlock(label: hub.t("approvalWorkspaceDeviceLabel"), value: ws.deviceName, monospaced: false)
            }
            if !ws.path.isEmpty {
                detailBlock(label: hub.t("approvalWorkspacePathLabel"), value: ws.path, monospaced: true)
            }
            if !ws.taskTitle.isEmpty || !ws.taskSummary.isEmpty {
                VStack(alignment: .leading, spacing: 2) {
                    Text(hub.t("approvalWorkspaceTaskLabel"))
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(p.mute)
                    if !ws.taskTitle.isEmpty {
                        Text(ws.taskTitle)
                            .font(AppFont.font(.secondary, weight: .semibold))
                            .foregroundStyle(p.text)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    if !ws.taskSummary.isEmpty {
                        Text(ws.taskSummary)
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.text2)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, 12)
        .padding(.vertical, 10)
        .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
    }

    @ViewBuilder
    private func actionButtons(_ actions: ResolvedApprovalActions) -> some View {
        Button(actions.rejectLabel) {
            let trimmed = reason.trimmingCharacters(in: .whitespacesAndNewlines)
            submit("reject", optionId: actions.rejectOpt?.id, denyReason: trimmed.isEmpty ? nil : trimmed)
        }
        .buttonStyle(.bordered)
        .disabled(submitting)

        if actions.isUpdate {
            Button(actions.immediateLabel) {
                let trimmed = reason.trimmingCharacters(in: .whitespacesAndNewlines)
                submit("allow_once", optionId: actions.immediateOpt?.id ?? "upgrade_immediate", denyReason: trimmed.isEmpty ? nil : trimmed)
            }
            .buttonStyle(.bordered)
            .tint(p.danger)
            .disabled(submitting)

            Button(actions.allowOnceLabel) {
                let trimmed = reason.trimmingCharacters(in: .whitespacesAndNewlines)
                submit("allow_once", optionId: actions.allowOnceOpt?.id ?? "upgrade_graceful", denyReason: trimmed.isEmpty ? nil : trimmed)
            }
            .buttonStyle(.borderedProminent)
            .tint(pal.accent)
            .hubProminentForeground(disabled: submitting, activeForeground: pal.text)
            .disabled(submitting)
        } else {
            if actions.showAllowAlways {
                Button(actions.allowAlwaysLabel) {
                    let trimmed = reason.trimmingCharacters(in: .whitespacesAndNewlines)
                    submit("allow_always", optionId: actions.allowAlwaysOpt?.id, denyReason: trimmed.isEmpty ? nil : trimmed)
                }
                .buttonStyle(.bordered)
                .disabled(submitting)
            }
            Button(actions.allowOnceLabel) {
                let trimmed = reason.trimmingCharacters(in: .whitespacesAndNewlines)
                submit("allow_once", optionId: actions.allowOnceOpt?.id, denyReason: trimmed.isEmpty ? nil : trimmed)
            }
            .buttonStyle(.borderedProminent)
            .tint(pal.accent)
            .hubProminentForeground(disabled: submitting, activeForeground: pal.text)
            .disabled(submitting)
        }
    }

    private func submit(_ decision: String, optionId: String?, denyReason: String?) {
        guard !submitting else { return }
        submitFeedbackSeq += 1
        submitting = true
        err = ""
        Task {
            do {
                try await hub.replyApproval(id: approval.id, decision: decision, optionId: optionId, reason: denyReason)
            } catch {
                err = errText(error, hub.t("updateFailed"))
            }
            submitting = false
        }
    }
}

struct UpgradeInlineStatusCardView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    var status: UpdateStatus
    var inSidebar: Bool = false
    @State private var busyAction: String? = nil

    private var canControl: Bool {
        status.state != "restarting"
    }

    private var titleText: String {
        let ver = (status.targetVersion ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let base = hub.t("updateBarTitle")
        return ver.isEmpty ? base : "\(base) · \(ver)"
    }

    private var phaseText: String {
        status.formattedPhaseText { hub.t($0, $1) }
    }

    var body: some View {
        let host = (status.hostName ?? status.hostId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let eyebrowParts = [titleText, host].filter { !$0.isEmpty }
        let isDraining = status.state == "draining" || status.state == "waiting_idle"

        ChatL4CardContainer(inSidebar: inSidebar, warning: false) {
            ChatL4Eyebrow(
                text: eyebrowParts.joined(separator: " · "),
                dotColor: p.busy,
                textColor: p.busyInk
            )

            Text(phaseText)
                .font(AppFont.font(.body, weight: .semibold))
                .foregroundStyle(p.text)
                .fixedSize(horizontal: false, vertical: true)

            if isDraining {
                Text(hub.t("updateBarDrainHint"))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.text2)
                    .fixedSize(horizontal: false, vertical: true)
            }

            if canControl {
                ViewThatFits(in: .horizontal) {
                    HStack(spacing: 8) {
                        Spacer(minLength: 0)
                        controlButtons
                    }
                    FlowLayout(spacing: 8) { controlButtons }
                }
                .padding(.top, 2)
            }
        }
    }

    @ViewBuilder
    private var controlButtons: some View {
        Button(hub.t("updateBarCancel")) {
            guard busyAction == nil else { return }
            busyAction = "cancel"
            Task {
                _ = await hub.cancelUpdate()
                busyAction = nil
            }
        }
        .buttonStyle(.bordered)
        .disabled(busyAction != nil)

        Button(hub.t("updateBarRestartNow")) {
            guard busyAction == nil else { return }
            busyAction = "restart"
            Task {
                _ = await hub.restartUpdateNow()
                busyAction = nil
            }
        }
        .buttonStyle(.borderedProminent)
        .tint(p.danger)
        .hubProminentForeground(disabled: busyAction != nil, activeForeground: Color.white)
        .disabled(busyAction != nil)
    }
}

struct GlobalUpgradeBannerView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    var status: UpdateStatus
    @State private var busyAction: String? = nil

    private var canControl: Bool {
        status.state != "restarting"
    }

    private var titleText: String {
        let ver = (status.targetVersion ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let base = hub.t("updateBarTitle")
        return ver.isEmpty ? base : "\(base) · \(ver)"
    }

    private var phaseText: String {
        status.formattedPhaseText { hub.t($0, $1) }
    }

    var body: some View {
        ViewThatFits(in: .horizontal) {
            HStack(spacing: 10) {
                bannerSummary
                Spacer(minLength: 8)
                if canControl { bannerButtons }
            }
            VStack(alignment: .leading, spacing: 8) {
                bannerSummary
                if canControl {
                    HStack(spacing: 8) {
                        Spacer(minLength: 0)
                        bannerButtons
                    }
                }
            }
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 8)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(p.busy.opacity(p.dark ? 0.16 : 0.10))
        .overlay(alignment: .bottom) {
            Rectangle().fill(p.busy.opacity(p.dark ? 0.34 : 0.28)).frame(height: 0.5)
        }
    }

    @ViewBuilder
    private var bannerSummary: some View {
        HStack(spacing: 8) {
            Circle()
                .fill(p.busy)
                .frame(width: 7, height: 7)
                .accessibilityHidden(true)
            Text(titleText)
                .font(AppFont.font(.secondary, weight: .semibold))
                .foregroundStyle(p.text)
                .lineLimit(1)
            Text("·")
                .font(AppFont.font(.secondary))
                .foregroundStyle(p.mute)
            Text(phaseText)
                .font(AppFont.font(.secondary))
                .foregroundStyle(p.text2)
                .lineLimit(2)
        }
    }

    @ViewBuilder
    private var bannerButtons: some View {
        Button(hub.t("updateBarCancel")) {
            guard busyAction == nil else { return }
            busyAction = "cancel"
            Task {
                _ = await hub.cancelUpdate()
                busyAction = nil
            }
        }
        .buttonStyle(.bordered)
        .controlSize(platformControlSize)
        .disabled(busyAction != nil)

        Button(hub.t("updateBarRestartNow")) {
            guard busyAction == nil else { return }
            busyAction = "restart"
            Task {
                _ = await hub.restartUpdateNow()
                busyAction = nil
            }
        }
        .buttonStyle(.borderedProminent)
        .controlSize(platformControlSize)
        .tint(p.danger)
        .hubProminentForeground(disabled: busyAction != nil, activeForeground: Color.white)
        .disabled(busyAction != nil)
    }
}
