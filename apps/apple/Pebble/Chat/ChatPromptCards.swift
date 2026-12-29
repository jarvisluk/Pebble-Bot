import SwiftUI; @MainActor private func cloneAttributionBadgeText(taskAlias: String?, taskTitle: String?, taskId: String?, hub: HubStore) -> String? { let alias = (taskAlias ?? "").trimmingCharacters(in: .whitespacesAndNewlines); if !alias.isEmpty { let clean = alias.hasPrefix("@") ? String(alias.dropFirst()) : alias; if !clean.isEmpty { return hub.t("cloneFromBadge", ["name": clean]) } }; let title = (taskTitle ?? "").trimmingCharacters(in: .whitespacesAndNewlines); if !title.isEmpty { return hub.t("cloneSourceBadge", ["name": title]) }; let tid = (taskId ?? "").trimmingCharacters(in: .whitespacesAndNewlines); if !tid.isEmpty { return hub.t("cloneSourceBadge", ["name": tid]) }; return nil }
private struct CloneAttributionTag: View {
    @Environment(\.palette) private var p; var text: String; var body: some View { Text(text).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.text2).lineLimit(1).truncationMode(.tail).padding(.horizontal, 8).padding(.vertical, 3).background(p.s1, in: Capsule()) }
}
struct QuestionCardView: View {
    @Environment(HubStore.self) private var hub; @Environment(\.palette) private var p; var question: PendingQuestion; var pal: BotPalette; @State private var singles: [String: String] = [:]; @State private var multis: [String: [String]] = [:]; @State private var bools: [String: Bool] = [:]; @State private var customText: [String: String] = [:]; @State private var customActive: [String: Bool] = [:]; @State private var submitting = false; @State private var replyErr = ""; @State private var submitFeedbackSeq = 0
    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack {
                Text((question.title ?? "").isEmpty ? hub.t("questionTitle") : question.title!).font(AppFont.font(.cardTitle, weight: .bold)).foregroundStyle(p.text)
                Spacer()
                if let devLabel = taskDeviceLabel(question.deviceId, nodes: hub.nodes) { Tag(text: devLabel, bg: p.lilac, fg: p.lilacInk) }
                Text(hub.t("questionWaitingBadge")).font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.busyInk).fixedSize().padding(.horizontal, 8).padding(.vertical, 3).background(p.s1, in: Capsule())
            }
            if let cloneBadge = cloneAttributionBadgeText(taskAlias: question.taskAlias, taskTitle: question.taskTitle, taskId: question.taskId, hub: hub) { CloneAttributionTag(text: cloneBadge) }
            ForEach(question.fields, id: \.key) { f in fieldView(f) }
            if !replyErr.isEmpty { StatusText(text: replyErr) }
            ViewThatFits(in: .horizontal) {
                HStack(spacing: 8) {
                    Spacer(minLength: 0)
                    questionActionButtons
                }
                FlowLayout(spacing: 8) { questionActionButtons }
            }
        }.padding(16).background(p.card, in: RoundedRectangle(cornerRadius: 20, style: .continuous))
        .onAppear { seedDefaults() }.onChange(of: question.id) { _, _ in seedDefaults() }.sensoryFeedback(.impact(weight: .medium), trigger: submitFeedbackSeq)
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
struct ApprovalCardView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    var approval: PendingApproval
    var pal: BotPalette
    @State private var reason = ""
    @State private var showRaw = false
    @State private var submitting = false
    @State private var err = ""
    @State private var submitFeedbackSeq = 0

    private var isWorkspaceAuth: Bool { approval.isWorkspaceAuth }
    private var kindColors: (bg: Color, fg: Color) {
        switch approval.kind ?? "other" {
        case "shell", "update": return (p.pink, p.pinkInk)
        case "write": return (p.lilac, p.lilacInk)
        case "read": return (p.sage, p.sageInk)
        case "workspace_auth": return (p.busy.opacity(0.16), p.busyInk)
        default: return (p.s1, p.text2)
        }
    }
    private var kindLabel: String {
        if isWorkspaceAuth { return hub.t("permKind_workspace_auth") }
        let k = (approval.kind ?? "").isEmpty ? "other" : approval.kind!
        let key = "permKind_\(k)"
        let t = hub.t(key)
        return t == key ? k : t
    }
    private var wsDetails: WorkspaceAuthDetails? { approval.workspaceAuthDetails }
    private var resolvedActions: ResolvedApprovalActions {
        approval.resolvedActions { hub.t($0) }
    }
    private var showToolName: Bool {
        !approval.toolName.isEmpty && (!isWorkspaceAuth || approval.toolName != "workspace_auth")
    }
    private var resolvedTitle: String? {
        guard let raw = approval.title?.trimmingCharacters(in: .whitespacesAndNewlines),
              !raw.isEmpty,
              raw != approval.toolName,
              raw != kindLabel else { return nil }
        return raw
    }
    private var resolvedSummary: String? {
        guard let raw = approval.summary?.trimmingCharacters(in: .whitespacesAndNewlines), !raw.isEmpty else { return nil }
        if let ws = wsDetails, raw == ws.taskSummary || raw == ws.path { return nil }
        return raw
    }

    var body: some View {
        let kc = kindColors
        let actions = resolvedActions
        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .center, spacing: 8) {
                Text(kindLabel)
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(kc.fg)
                    .fixedSize()
                    .padding(.horizontal, 8)
                    .padding(.vertical, 3)
                    .background(kc.bg, in: Capsule())
                if showToolName {
                    Text(approval.toolName)
                        .font(AppFont.font(.cardTitle, weight: .semibold, design: .monospaced))
                        .foregroundStyle(p.text)
                        .lineLimit(2)
                }
                Spacer(minLength: 8)
                if (!isWorkspaceAuth || (wsDetails?.deviceName.isEmpty ?? true)),
                   let devLabel = taskDeviceLabel(approval.deviceId, nodes: hub.nodes) {
                    Tag(text: devLabel, bg: p.lilac, fg: p.lilacInk)
                }
                Text(hub.t("approvalWaitingBadge"))
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(p.busyInk)
                    .fixedSize()
                    .padding(.horizontal, 8)
                    .padding(.vertical, 3)
                    .background(p.busy.opacity(0.16), in: Capsule())
            }
            if let cloneBadge = cloneAttributionBadgeText(taskAlias: approval.taskAlias, taskTitle: approval.taskTitle, taskId: approval.taskId, hub: hub) {
                CloneAttributionTag(text: cloneBadge)
            }
            if let title = resolvedTitle {
                Text(title).font(AppFont.font(.body, weight: .medium)).foregroundStyle(p.text)
            }
            if let ws = wsDetails, ws.hasDisplayContent {
                workspaceAuthDetailsBox(ws)
            }
            if let summary = resolvedSummary {
                ScrollView(.horizontal, showsIndicators: false) {
                    Text(summary)
                        .font(AppFont.font(.secondary, design: .monospaced))
                        .foregroundStyle(p.text)
                        .textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                .padding(10)
                .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                .overlay(RoundedRectangle(cornerRadius: 10, style: .continuous).stroke(p.s2, lineWidth: 0.5))
            }
            if !isWorkspaceAuth, let rawPretty = approval.rawInputPretty, !rawPretty.isEmpty {
                DisclosureGroup(isExpanded: $showRaw) {
                    ScrollView([.horizontal, .vertical], showsIndicators: false) {
                        Text(rawPretty)
                            .font(AppFont.font(.caption, design: .monospaced))
                            .foregroundStyle(p.text2)
                            .textSelection(.enabled)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .frame(maxHeight: 240)
                    .padding(10)
                    .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                    .overlay(RoundedRectangle(cornerRadius: 10, style: .continuous).stroke(p.s2, lineWidth: 0.5))
                    .padding(.top, 4)
                } label: {
                    Text(hub.t("approvalParams"))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.text2)
                        .frame(minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading)
                        .contentShape(Rectangle())
                }
            }
            TextField(hub.t("approvalReasonPh"), text: $reason, prompt: Text(hub.t("approvalReasonPh")))
                .font(AppFont.font(.body))
                .submitLabel(.done)
                .accessibilityLabel(hub.t("approvalReasonPh"))
                .disabled(submitting)
                .frame(minHeight: platformIsTouch ? platformMinHitTarget : 0)
                .padding(.horizontal, 10)
                .padding(.vertical, 6)
                .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                .overlay(RoundedRectangle(cornerRadius: 10, style: .continuous).stroke(p.s2, lineWidth: 0.5))
            if !err.isEmpty { StatusText(text: err) }
            ViewThatFits(in: .horizontal) {
                HStack(spacing: 8) {
                    Spacer(minLength: 0)
                    actionButtons(actions)
                }
                FlowLayout(spacing: 8) { actionButtons(actions) }
            }
        }
        .padding(16)
        .background(p.card, in: RoundedRectangle(cornerRadius: 20, style: .continuous))
        .onChange(of: approval.id) { _, _ in
            reason = ""
            showRaw = false
            submitting = false
            err = ""
        }
        .sensoryFeedback(.impact(weight: .medium), trigger: submitFeedbackSeq)
    }

    @ViewBuilder
    private func workspaceAuthDetailsBox(_ ws: WorkspaceAuthDetails) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            if !ws.deviceName.isEmpty {
                VStack(alignment: .leading, spacing: 2) {
                    Text(hub.t("approvalWorkspaceDeviceLabel"))
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(p.mute)
                    Text(ws.deviceName)
                        .font(AppFont.font(.secondary, weight: .semibold))
                        .foregroundStyle(p.text)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            if !ws.path.isEmpty {
                VStack(alignment: .leading, spacing: 2) {
                    Text(hub.t("approvalWorkspacePathLabel"))
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(p.mute)
                    Text(ws.path)
                        .font(AppFont.font(.secondary, design: .monospaced))
                        .foregroundStyle(p.text)
                        .textSelection(.enabled)
                        .fixedSize(horizontal: false, vertical: true)
                }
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
        .padding(10)
        .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: 10, style: .continuous).stroke(p.s2, lineWidth: 0.5))
    }

    @ViewBuilder
    private func actionButtons(_ actions: ResolvedApprovalActions) -> some View {
        Button(actions.rejectLabel) {
            let trimmed = reason.trimmingCharacters(in: .whitespacesAndNewlines)
            submit("reject", optionId: actions.rejectOpt?.id, denyReason: trimmed.isEmpty ? nil : trimmed)
        }.buttonStyle(.bordered).disabled(submitting)
        if actions.showAllowAlways {
            Button(actions.allowAlwaysLabel) {
                submit("allow_always", optionId: actions.allowAlwaysOpt?.id, denyReason: nil)
            }.buttonStyle(.bordered).disabled(submitting)
        }
        Button(actions.allowOnceLabel) {
            submit("allow_once", optionId: actions.allowOnceOpt?.id, denyReason: nil)
        }
        .buttonStyle(.borderedProminent)
        .tint(pal.accent)
        .hubProminentForeground(disabled: submitting, activeForeground: pal.text)
        .disabled(submitting)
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
