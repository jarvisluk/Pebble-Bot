import SwiftUI; import UniformTypeIdentifiers
struct SecretRequestCardView: View {
    @Environment(HubStore.self) private var hub; @Environment(Router.self) private var router; @Environment(\.palette) private var p; var request: PendingSecretRequest; var showTaskOrigin: Bool = false; var inSidebar: Bool = false; @State private var singleValue = ""; @State private var fieldValues: [String: String]; @State private var dirtyFields: Set<String> = []; @State private var revealed: [String: Bool] = [:]; @State private var saveToVault: Bool; @State private var manualMode = false; @State private var selectedCandidateId = ""; @State private var submitting = false; @State private var copiedHost = false; @State private var showFileImporter = false; @State private var localError = ""; @State private var dupConflict: VaultDuplicateDetectedPayload? = nil; @State private var submitFeedbackSeq = 0
    private static func resolveVaultSave(for request: PendingSecretRequest) -> String { if let v = request.vaultSave, !v.isEmpty { return v }; return (request.preset == "otp" || request.defaultSaveToVault == false) ? "off" : "default_on" }
    init(request: PendingSecretRequest, showTaskOrigin: Bool = false, inSidebar: Bool = false) {
        self.request = request; self.showTaskOrigin = showTaskOrigin; self.inSidebar = inSidebar
        _fieldValues = State(initialValue: request.initialFieldValues())
        _saveToVault = State(initialValue: Self.resolveVaultSave(for: request) == "default_on")
        let initialCandidates = Self.resolveVaultCandidates(for: request)
        _selectedCandidateId = State(initialValue: initialCandidates.first?.itemId ?? "")
    }
    static func resolveVaultCandidates(for request: PendingSecretRequest) -> [VaultApprovalCandidate] {
        if let explicit = request.vaultCandidates, !explicit.isEmpty {
            return explicit
        }
        return (request.providerMatches ?? [])
            .filter { $0.provider.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() == "vault" }
            .map {
                VaultApprovalCandidate(
                    itemId: $0.itemId,
                    title: $0.title,
                    kind: nil,
                    subkind: nil,
                    host: request.host,
                    url: request.url,
                    username: $0.username,
                    hasOtp: nil
                )
            }
    }
    private var vaultCandidates: [VaultApprovalCandidate] { Self.resolveVaultCandidates(for: request) }
    private var isVaultApproveAvailable: Bool { request.mode == "vault_approve" && !vaultCandidates.isEmpty }
    private var isVaultApproveView: Bool { isVaultApproveAvailable && !manualMode }
    private var selectedVaultCandidate: VaultApprovalCandidate? {
        if let exact = vaultCandidates.first(where: { $0.itemId == selectedCandidateId }) { return exact }
        return vaultCandidates.first
    }
    private var fields: [SecretFieldSpec] { request.fields ?? [] }; private var isMultiField: Bool { !fields.isEmpty }; private var allowAutofill: Bool { request.preset == "website_login" || request.preset == "otp" }; private var resolvedVaultSave: String { Self.resolveVaultSave(for: request) }; private var showSaveToVaultToggle: Bool { resolvedVaultSave != "off" }; private var defaultSaveChecked: Bool { resolvedVaultSave == "default_on" }
    private var canSubmit: Bool { request.canSubmit(singleValue: singleValue, fieldValues: fieldValues) }; private var nodeLabel: String? { if let name = request.nodeName?.trimmingCharacters(in: .whitespacesAndNewlines), !name.isEmpty { return name }; if let nid = request.nodeId?.trimmingCharacters(in: .whitespacesAndNewlines), !nid.isEmpty, nid != "local" { return nid }; return nil }; private var taskOriginLabel: String { if let alias = request.taskAlias?.trimmingCharacters(in: .whitespacesAndNewlines), !alias.isEmpty { return alias.hasPrefix("@") ? alias : "@\(alias)" }; if let title = request.taskTitle?.trimmingCharacters(in: .whitespacesAndNewlines), !title.isEmpty { return title }; return request.taskId ?? "" }
    var body: some View {
        let cardSurface = p.card
        VStack(alignment: .leading, spacing: 10) {
            if showTaskOrigin, let tid = request.taskId, !tid.isEmpty { taskOriginHeader(taskId: tid) }
            if isVaultApproveView {
                vaultApproveContent
            } else {
                manualInputContent
            }
        }.padding(.horizontal, 14).padding(.vertical, 12).frame(maxWidth: inSidebar ? .infinity : 400, alignment: .leading).background(cardSurface, in: RoundedRectangle(cornerRadius: 16, style: .continuous)).onAppear {
            saveToVault = defaultSaveChecked
            if selectedCandidateId.isEmpty { selectedCandidateId = vaultCandidates.first?.itemId ?? "" }
            mergeIncomingPrefills()
        }.onChange(of: request.id) { _, _ in resetDraft() }.onChange(of: request.fields) { _, _ in mergeIncomingPrefills() }.onChange(of: request.providerMatches) { _, _ in
            if !vaultCandidates.contains(where: { $0.itemId == selectedCandidateId }) {
                selectedCandidateId = vaultCandidates.first?.itemId ?? ""
            }
            mergeIncomingPrefills()
        }.onChange(of: request.vaultCandidates) { _, _ in
            if !vaultCandidates.contains(where: { $0.itemId == selectedCandidateId }) {
                selectedCandidateId = vaultCandidates.first?.itemId ?? ""
            }
        }.onChange(of: resolvedVaultSave) { _, _ in saveToVault = defaultSaveChecked }.sensoryFeedback(.impact(weight: .medium), trigger: submitFeedbackSeq).fileImporter(isPresented: $showFileImporter, allowedContentTypes: [.data, .plainText, .item]) { result in
            guard case let .success(url) = result else { return }; let scoped = url.startAccessingSecurityScopedResource(); defer { if scoped { url.stopAccessingSecurityScopedResource() } }
            if let text = try? String(contentsOf: url, encoding: .utf8) { singleValue = text; localError = ""; dupConflict = nil }
        }
    }
    @ViewBuilder private var vaultApproveContent: some View {
        HStack(spacing: 7) {
            Image(systemName: "lock.fill").font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(p.busyInk).accessibilityHidden(true)
            Text(request.label).font(AppFont.font(.body, weight: .semibold)).foregroundStyle(p.text).fixedSize(horizontal: false, vertical: true)
            Tag(text: hub.t("vaultProviderBadge"), bg: p.sage, fg: p.sageInk)
            Spacer(minLength: 4)
            if let nodeLabel { Tag(text: nodeLabel, bg: p.lilac, fg: p.lilacInk) }
        }
        VStack(alignment: .leading, spacing: 4) {
            if let reason = request.reason, !reason.isEmpty {
                Text(reason).font(AppFont.font(.secondary)).foregroundStyle(p.text2).fixedSize(horizontal: false, vertical: true)
            }
            Text(hub.t("vaultApproveReadHint")).font(AppFont.font(.caption)).foregroundStyle(p.mute).lineLimit(1).truncationMode(.tail)
        }
        vaultCandidatesSummaryCard
        if !localError.isEmpty { StatusText(text: localError) }
        ViewThatFits(in: .horizontal) {
            HStack(spacing: 8) {
                vaultApproveSecondaryButtons
                Spacer(minLength: 8)
                vaultApprovePrimaryButton
            }
            VStack(alignment: .leading, spacing: 8) {
                HStack(spacing: 8) { vaultApproveSecondaryButtons }
                HStack {
                    Spacer(minLength: 0)
                    vaultApprovePrimaryButton
                }
            }
        }.padding(.top, 2)
    }
    private func candidateSiteText(_ cand: VaultApprovalCandidate) -> String {
        if let h = cand.host?.trimmingCharacters(in: .whitespacesAndNewlines), !h.isEmpty { return h }
        if let u = cand.url?.trimmingCharacters(in: .whitespacesAndNewlines), !u.isEmpty { return u }
        return cand.title
    }
    @ViewBuilder private var vaultCandidatesSummaryCard: some View {
        let candidates = vaultCandidates
        if candidates.count == 1, let cand = candidates.first {
            let siteText = candidateSiteText(cand)
            let userText = (cand.username ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            VStack(alignment: .leading, spacing: 6) {
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    Text(hub.t("vaultSiteLabel")).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.mute)
                    Text(siteText).font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(p.text).lineLimit(1).truncationMode(.middle)
                    Spacer(minLength: 4)
                    if cand.hasOtp == true {
                        HStack(spacing: 3) {
                            Image(systemName: "key.fill").font(AppFont.font(.caption)).accessibilityHidden(true)
                            Text("OTP").font(AppFont.font(.caption, weight: .semibold))
                        }.foregroundStyle(p.sageInk)
                    }
                }
                if !userText.isEmpty {
                    HStack(alignment: .firstTextBaseline, spacing: 8) {
                        Text(hub.t("vaultAccountLabel")).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.mute)
                        Text(userText).font(AppFont.font(.secondary)).foregroundStyle(p.text2).lineLimit(1).truncationMode(.middle)
                    }
                }
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 10)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(p.s1, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
        } else {
            let activeId = selectedVaultCandidate?.itemId ?? ""
            VStack(alignment: .leading, spacing: 0) {
                ForEach(Array(candidates.enumerated()), id: \.element.id) { idx, cand in
                    if idx > 0 {
                        Rectangle().fill(p.s2).frame(height: 0.5).padding(.leading, 12)
                    }
                    let selected = cand.itemId == activeId
                    let siteText = candidateSiteText(cand)
                    let userText = (cand.username ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                    Button {
                        selectedCandidateId = cand.itemId
                        localError = ""
                    } label: {
                        HStack(spacing: 8) {
                            Image(systemName: selected ? "checkmark.circle.fill" : "circle")
                                .font(AppFont.font(.secondary))
                                .foregroundStyle(selected ? p.accent : p.mute)
                                .accessibilityHidden(true)
                            VStack(alignment: .leading, spacing: 2) {
                                HStack(spacing: 6) {
                                    Text(siteText).font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(p.text).lineLimit(1).truncationMode(.middle)
                                    if cand.hasOtp == true {
                                        Text("OTP").font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.sageInk)
                                    }
                                }
                                if !userText.isEmpty {
                                    Text(userText).font(AppFont.font(.caption)).foregroundStyle(p.text2).lineLimit(1).truncationMode(.middle)
                                }
                            }.frame(maxWidth: .infinity, alignment: .leading)
                        }
                        .padding(.horizontal, 10)
                        .padding(.vertical, 8)
                        .frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .leading)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(HubListRowButtonStyle(cornerRadius: 10))
                    .disabled(submitting)
                }
            }
            .padding(4)
            .background(p.s1, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
        }
    }
    @ViewBuilder private var vaultApproveSecondaryButtons: some View {
        Button(hub.t("secretDecline")) {
            Task { await respondSimple("decline") }
        }.buttonStyle(.borderless).foregroundStyle(p.text2)
        .controlSize(platformControlSize)
        .disabled(submitting)
        Button(hub.t("vaultEnterManually")) {
            manualMode = true
            localError = ""
        }.buttonStyle(.borderless).foregroundStyle(p.text2)
        .controlSize(platformControlSize)
        .disabled(submitting)
        if request.canTakeover == true {
            Button(hub.t("secretUseRemoteDesktop")) {
                Task { await respondSimple("takeover") }
            }.buttonStyle(.borderless).foregroundStyle(p.text2)
            .controlSize(platformControlSize)
            .disabled(submitting)
        }
    }
    private var vaultApprovePrimaryButton: some View {
        let disabled = submitting || selectedVaultCandidate == nil
        return Button(submitting ? hub.t("vaultApproving") : hub.t("vaultApproveRead")) {
            if let sel = selectedVaultCandidate {
                Task { await respondVaultApprove(sel) }
            }
        }
        .buttonStyle(.borderedProminent)
        .tint(p.accent)
        .hubProminentForeground(disabled: disabled)
        .controlSize(platformControlSize)
        .disabled(disabled)
    }
    @ViewBuilder private var manualInputContent: some View {
        HStack(spacing: 7) {
            Image(systemName: "lock.fill").font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(p.busyInk).accessibilityHidden(true)
            Text(request.label).font(AppFont.font(.body, weight: .semibold)).foregroundStyle(p.text).fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 4)
            if let nodeLabel { Tag(text: nodeLabel, bg: p.lilac, fg: p.lilacInk) }
        }
        if !(request.reason ?? "").isEmpty || !(request.url ?? "").isEmpty {
            VStack(alignment: .leading, spacing: 6) {
                if let reason = request.reason, !reason.isEmpty { Text(reason).font(AppFont.font(.secondary)).foregroundStyle(p.text2).fixedSize(horizontal: false, vertical: true) }
                if let rawURL = request.url, !rawURL.isEmpty { urlChipRow(rawURL: rawURL) }
            }
        }
        if !isVaultApproveAvailable, let matches = request.providerMatches, !matches.isEmpty {
            VStack(alignment: .leading, spacing: 6) {
                ForEach(matches) { match in
                    Button {
                        Task { await respondProvider(match) }
                    } label: {
                        HStack(spacing: 6) {
                            Tag(text: match.provider == "vault" ? hub.t("vaultProviderBadge") : "1Password", bg: match.provider == "vault" ? p.sage : p.lilac, fg: match.provider == "vault" ? p.sageInk : p.lilacInk)
                            Text(match.title).font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.text).lineLimit(1)
                            Spacer(minLength: 4)
                            if let user = match.username, !user.isEmpty { Text(user).font(AppFont.font(.caption)).foregroundStyle(p.mute).lineLimit(1) }
                        }.frame(maxWidth: .infinity, alignment: .leading)
                    }.buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .disabled(submitting)
                }
            }
        }
        VStack(alignment: .leading, spacing: 8) {
            if isMultiField { ForEach(fields) { f in multiFieldRow(f) } } else if request.multiline == true { multilineFieldRow } else { singleFieldRow }
        }
        if showSaveToVaultToggle {
            Toggle(hub.t("vaultSaveToVault"), isOn: $saveToVault).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.text2).tint(p.sageInk)
                .controlSize(platformSwitchControlSize)
                .disabled(submitting)
                .onChange(of: saveToVault) { _, _ in
                    if dupConflict != nil { dupConflict = nil }
                }
        }
        if let dup = dupConflict, let topCandidate = dup.candidates.first {
            duplicateConflictBox(dup: dup, candidate: topCandidate)
        }
        if !localError.isEmpty { StatusText(text: localError) }
        ViewThatFits(in: .horizontal) {
            HStack(spacing: 8) {
                secondaryButtons
                Spacer(minLength: 8)
                submitButton
            }
            VStack(alignment: .leading, spacing: 8) {
                HStack(spacing: 8) { secondaryButtons }
                HStack {
                    Spacer(minLength: 0)
                    submitButton
                }
            }
        }.padding(.top, 2)
    }
    private func taskOriginHeader(taskId: String) -> some View {
        let liveTask = hub.task(for: taskId, botId: request.botId)
        return HStack(spacing: 6) {
            BotAvatar(id: liveTask.map(subBotAvatarSeed) ?? "\(request.botId):\(taskId)", size: 18, color: parentBotColorHex(request.botId, hub: hub), busy: false, subBot: true); Text(taskOriginLabel).font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.text2).lineLimit(1); Spacer(minLength: 4)
            Button { if let liveTask { router.openTask(botId: request.botId, task: liveTask) } else { router.openStage(botId: request.botId, ref: StageRef(kind: "task", title: taskOriginLabel, taskId: taskId)) } } label: { HStack(spacing: 3) { Text(hub.t("secretViewTask")); Image(systemName: "arrow.up.right") }.font(AppFont.font(.caption, weight: .medium)) }.buttonStyle(.borderless).foregroundStyle(p.mute)
            .controlSize(platformControlSize)
        }.padding(.bottom, 6).overlay(alignment: .bottom) { Rectangle().fill(p.s2).frame(height: 1) }
    }
    private func urlChipRow(rawURL: String) -> some View {
        let hostText = (request.host?.isEmpty == false ? request.host! : rawURL)
        return HStack(spacing: 6) {
            if let parsed = URL(string: rawURL) {
                Button { openExternalURL(parsed) } label: { HStack(spacing: 4) { Text(hostText).lineLimit(1); Image(systemName: "arrow.up.right") }.font(AppFont.font(.caption, weight: .medium)) }.buttonStyle(.bordered)
                .controlSize(platformControlSize)
            }
            Button { copyToClipboard(hostText); copiedHost = true; Task { try? await Task.sleep(for: .milliseconds(1600)); copiedHost = false } } label: { Text(copiedHost ? hub.t("secretCopied") : hub.t("copy")).font(AppFont.font(.caption, weight: .medium)) }.buttonStyle(.bordered)
            .controlSize(platformControlSize)
            .accessibilityLabel(hub.t("secretCopyHost")).help(hub.t("secretCopyHost"))
        }
    }
    private var inputSurface: Color { p.s1 }; private func multiFieldRow(_ f: SecretFieldSpec) -> some View { let binding = Binding<String>(get: { fieldValues[f.name] ?? "" }, set: { dirtyFields.insert(f.name); fieldValues[f.name] = $0; if !localError.isEmpty { localError = "" }; if dupConflict != nil { dupConflict = nil } }); let isShown = revealed[f.name] ?? false; let fieldMasked = f.isMasked; let isMono = f.kind == "token" || f.kind == "otp"; return VStack(alignment: .leading, spacing: 4) { Text(f.label).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.text2); HStack(spacing: 4) { Group { if fieldMasked && !isShown { SecureField(f.placeholder ?? "", text: binding) } else { TextField(f.placeholder ?? "", text: binding) } }.textFieldStyle(.plain).font(AppFont.font(isMono ? .secondary : .body, design: isMono ? .monospaced : .default)).foregroundStyle(p.text).hubSecretInputSemantics(kind: f.kind, allowAutofill: allowAutofill).disabled(submitting); if fieldMasked { eyeToggleButton(shown: isShown, action: { revealed[f.name] = !isShown }) } }.padding(.horizontal, 10).padding(.vertical, 6).frame(minHeight: platformMinHitTarget).background(inputSurface, in: RoundedRectangle(cornerRadius: 12, style: .continuous)) } }
    private var singleFieldRow: some View { let isShown = revealed["_single"] ?? false; let kind: String? = request.preset == "otp" ? "otp" : (allowAutofill ? "password" : nil); return HStack(spacing: 4) { Group { if isShown { TextField(request.placeholder ?? hub.t("secretPlaceholder"), text: $singleValue) } else { SecureField(request.placeholder ?? hub.t("secretPlaceholder"), text: $singleValue) } }.textFieldStyle(.plain).font(AppFont.font(.secondary, design: .monospaced)).foregroundStyle(p.text).hubSecretInputSemantics(kind: kind, allowAutofill: allowAutofill).disabled(submitting).onChange(of: singleValue) { _, _ in if !localError.isEmpty { localError = "" }; if dupConflict != nil { dupConflict = nil } }; eyeToggleButton(shown: isShown, action: { revealed["_single"] = !isShown }) }.padding(.horizontal, 10).padding(.vertical, 6).frame(minHeight: platformMinHitTarget).background(inputSurface, in: RoundedRectangle(cornerRadius: 12, style: .continuous)) }
    private var multilineFieldRow: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack {
                Text(hub.t("secretValueLabel")).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.text2); Spacer(minLength: 4)
                Button(hub.t("secretImportFile")) { showFileImporter = true }.buttonStyle(.borderless).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.text2)
                .controlSize(platformControlSize)
                .disabled(submitting)
            }
            HubMultilineTextEditor(
                text: $singleValue,
                placeholder: request.placeholder ?? hub.t("secretPlaceholder"),
                accessibilityLabel: hub.t("secretValueLabel"),
                monospaced: true,
                fontRole: .caption,
                minHeight: 88,
                maxHeight: 160,
                cornerRadius: 12,
                surface: inputSurface,
                secretSemantics: true,
                disabled: submitting
            )
            .onChange(of: singleValue) { _, _ in
                if !localError.isEmpty { localError = "" }
                if dupConflict != nil { dupConflict = nil }
            }
        }
    }
    private func eyeToggleButton(shown: Bool, action: @escaping () -> Void) -> some View { Button(action: action) { Image(systemName: shown ? "eye.slash" : "eye").font(AppFont.font(.secondary)).foregroundStyle(p.mute).hubTouchTarget() }.buttonStyle(.borderless).accessibilityLabel(hub.t(shown ? "secretHide" : "secretShow")).help(hub.t(shown ? "secretHide" : "secretShow")) }
    @ViewBuilder private var secondaryButtons: some View {
        Button(hub.t("secretDecline")) {
            Task { await respondSimple("decline") }
        }.buttonStyle(.borderless).foregroundStyle(p.text2)
        .controlSize(platformControlSize)
        .disabled(submitting)
        if isVaultApproveAvailable && manualMode {
            Button(hub.t("vaultBackToSaved")) {
                manualMode = false
                localError = ""
            }.buttonStyle(.borderless).foregroundStyle(p.text2)
            .controlSize(platformControlSize)
            .disabled(submitting)
        }
        if request.canTakeover == true {
            Button(hub.t("secretUseRemoteDesktop")) {
                Task { await respondSimple("takeover") }
            }.buttonStyle(.borderless).foregroundStyle(p.text2)
            .controlSize(platformControlSize)
            .disabled(submitting)
        }
    }
    private var submitButton: some View {
        Button(submitting ? hub.t("secretSubmitting") : hub.t("secretSubmit")) { Task { await respondSubmit() } }.buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground()
        .controlSize(platformControlSize)
        .disabled(submitting || !canSubmit)
    }
    private func duplicateConflictBox(dup: VaultDuplicateDetectedPayload, candidate: VaultPreWriteCandidate) -> some View {
        let t: VaultDedupHelpers.TranslateFn = { hub.t($0, $1) }
        let metaParts = [
            VaultDedupHelpers.formatMatchReason(candidate.matchReason, translate: t),
            candidate.existing.subtitle ?? "",
            (candidate.conflictFields ?? []).isEmpty
                ? ""
                : (candidate.conflictFields ?? []).map { VaultDedupHelpers.formatFieldLabel($0, translate: t) }.joined(separator: ", "),
        ].filter { !$0.isEmpty }
        let preferMergeEnrich = dup.recommendedAction == "merge_enrich"

        return VStack(alignment: .leading, spacing: 6) {
            Label(hub.t("vaultPreWriteDupTitle"), systemImage: "exclamationmark.triangle.fill")
                .font(AppFont.font(.caption, weight: .semibold))
                .foregroundStyle(p.busyInk)
            Text(hub.t("vaultPreWriteDupDesc", ["title": candidate.existing.title]))
                .font(AppFont.font(.caption))
                .foregroundStyle(p.text)
                .fixedSize(horizontal: false, vertical: true)
            if !metaParts.isEmpty {
                Text(metaParts.joined(separator: " · "))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                    .fixedSize(horizontal: false, vertical: true)
            }
            FlowLayout(spacing: 6) {
                if !preferMergeEnrich {
                    Button {
                        Task { await respondSubmit(vaultConflictAction: "overwrite", vaultConflictTargetId: candidate.existing.id) }
                    } label: {
                        Text(hub.t("vaultPreWriteActionOverwrite"))
                            .hubProminentForeground(disabled: submitting)
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(p.accent)
                    .controlSize(platformControlSize)
                    .disabled(submitting)

                    Button(hub.t("vaultPreWriteActionMergeEnrich")) {
                        Task { await respondSubmit(vaultConflictAction: "merge_enrich", vaultConflictTargetId: candidate.existing.id) }
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .disabled(submitting)
                } else {
                    Button(hub.t("vaultPreWriteActionOverwrite")) {
                        Task { await respondSubmit(vaultConflictAction: "overwrite", vaultConflictTargetId: candidate.existing.id) }
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .disabled(submitting)

                    Button {
                        Task { await respondSubmit(vaultConflictAction: "merge_enrich", vaultConflictTargetId: candidate.existing.id) }
                    } label: {
                        Text(hub.t("vaultPreWriteActionMergeEnrich"))
                            .hubProminentForeground(disabled: submitting)
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(p.accent)
                    .controlSize(platformControlSize)
                    .disabled(submitting)
                }

                Button(hub.t("vaultPreWriteActionCreateNew")) {
                    Task { await respondSubmit(vaultConflictAction: "create_new", vaultConflictTargetId: nil) }
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
                .disabled(submitting)
            }
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(p.s1, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
    }
    private func mergeIncomingPrefills() { for (k, v) in request.initialFieldValues() where !dirtyFields.contains(k) && (fieldValues[k] ?? "").isEmpty { fieldValues[k] = v } }
    private func resetDraft() { singleValue = ""; dirtyFields = []; fieldValues = request.initialFieldValues(); revealed = [:]; saveToVault = defaultSaveChecked; manualMode = false; selectedCandidateId = vaultCandidates.first?.itemId ?? ""; submitting = false; copiedHost = false; localError = ""; dupConflict = nil }
    private func respondSubmit(vaultConflictAction: String? = nil, vaultConflictTargetId: String? = nil) async {
        guard !submitting, canSubmit else { return }
        localError = ""
        submitting = true
        submitFeedbackSeq += 1
        let prevSingle = singleValue
        let prevFields = fieldValues
        singleValue = ""
        fieldValues = [:]
        let saveOpt: Bool? = showSaveToVaultToggle ? saveToVault : nil
        do {
            if isMultiField {
                try await hub.respondSecret(id: request.id, action: "submit", values: prevFields, saveToVault: saveOpt, vaultConflictAction: vaultConflictAction, vaultConflictTargetId: vaultConflictTargetId)
            } else {
                try await hub.respondSecret(id: request.id, action: "submit", value: prevSingle, saveToVault: saveOpt, vaultConflictAction: vaultConflictAction, vaultConflictTargetId: vaultConflictTargetId)
            }
            dupConflict = nil
        } catch {
            singleValue = prevSingle
            fieldValues = prevFields
            if let dup = VaultDedupHelpers.parseDuplicateError(error) {
                dupConflict = dup
                localError = ""
            } else {
                dupConflict = nil
                localError = error.localizedDescription
            }
        }
        submitting = false
    }
    private func respondSimple(_ action: String) async { guard !submitting else { return }; localError = ""; dupConflict = nil; submitting = true; submitFeedbackSeq += 1; do { try await hub.respondSecret(id: request.id, action: action) } catch { localError = error.localizedDescription }; submitting = false }
    private func respondProvider(_ match: SecretProviderMatch) async { guard !submitting else { return }; localError = ""; dupConflict = nil; submitting = true; submitFeedbackSeq += 1; do { try await hub.respondSecret(id: request.id, action: "provider", provider: match.provider, itemId: match.itemId) } catch { localError = error.localizedDescription }; submitting = false }
    private func respondVaultApprove(_ candidate: VaultApprovalCandidate) async { guard !submitting else { return }; localError = ""; dupConflict = nil; submitting = true; submitFeedbackSeq += 1; do { try await hub.respondSecret(id: request.id, action: "provider", provider: "vault", itemId: candidate.itemId) } catch { localError = error.localizedDescription }; submitting = false }
}
