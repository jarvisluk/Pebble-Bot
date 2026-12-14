import SwiftUI
import UniformTypeIdentifiers

struct SecretRequestCardView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p

    var request: PendingSecretRequest
    var showTaskOrigin: Bool = false
    var inSidebar: Bool = false

    @State private var singleValue = ""
    @State private var fieldValues: [String: String] = [:]
    @State private var revealed: [String: Bool] = [:]
    @State private var saveToVault = true
    @State private var submitting = false
    @State private var copiedHost = false
    @State private var showFileImporter = false
    @State private var localError = ""
    @State private var submitFeedbackSeq = 0

    private var fields: [SecretFieldSpec] { request.fields ?? [] }
    private var isMultiField: Bool { !fields.isEmpty }
    private var allowAutofill: Bool {
        request.preset == "website_login" || request.preset == "otp"
    }
    private var showSaveToVaultToggle: Bool {
        request.preset != "otp" && request.defaultSaveToVault != false
    }

    private var canSubmit: Bool {
        if isMultiField {
            return fields.allSatisfy { f in
                !f.required || !(fieldValues[f.name] ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            }
        }
        return !singleValue.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    private var nodeLabel: String? {
        if let name = request.nodeName?.trimmingCharacters(in: .whitespacesAndNewlines), !name.isEmpty {
            return name
        }
        if let nid = request.nodeId?.trimmingCharacters(in: .whitespacesAndNewlines), !nid.isEmpty, nid != "local" {
            return nid
        }
        return nil
    }

    private var taskOriginLabel: String {
        if let alias = request.taskAlias?.trimmingCharacters(in: .whitespacesAndNewlines), !alias.isEmpty {
            return alias.hasPrefix("@") ? alias : "@\(alias)"
        }
        if let title = request.taskTitle?.trimmingCharacters(in: .whitespacesAndNewlines), !title.isEmpty {
            return title
        }
        return request.taskId ?? ""
    }

    var body: some View {
        let cardSurface = inSidebar ? p.s1 : p.card
        VStack(alignment: .leading, spacing: 10) {
            if showTaskOrigin, let tid = request.taskId, !tid.isEmpty {
                taskOriginHeader(taskId: tid)
            }

            HStack(spacing: 7) {
                Image(systemName: "lock.fill")
                    .font(AppFont.font(.secondary, weight: .semibold))
                    .foregroundStyle(p.busyInk)
                    .accessibilityHidden(true)
                Text(request.label)
                    .font(AppFont.font(.body, weight: .semibold))
                    .foregroundStyle(p.text)
                    .fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: 4)
                if let nodeLabel {
                    Tag(text: nodeLabel, bg: p.lilac, fg: p.lilacInk)
                }
            }

            if !(request.reason ?? "").isEmpty || !(request.url ?? "").isEmpty {
                VStack(alignment: .leading, spacing: 6) {
                    if let reason = request.reason, !reason.isEmpty {
                        Text(reason)
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(p.text2)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    if let rawURL = request.url, !rawURL.isEmpty {
                        urlChipRow(rawURL: rawURL)
                    }
                }
            }

            if let matches = request.providerMatches, !matches.isEmpty {
                VStack(alignment: .leading, spacing: 6) {
                    ForEach(matches) { match in
                        Button {
                            Task { await respondProvider(match) }
                        } label: {
                            HStack(spacing: 6) {
                                Tag(
                                    text: match.provider == "vault" ? hub.t("vaultProviderBadge") : "1Password",
                                    bg: match.provider == "vault" ? p.sage : p.lilac,
                                    fg: match.provider == "vault" ? p.sageInk : p.lilacInk
                                )
                                Text(match.title)
                                    .font(AppFont.font(.caption, weight: .semibold))
                                    .foregroundStyle(p.text)
                                    .lineLimit(1)
                                Spacer(minLength: 4)
                                if let user = match.username, !user.isEmpty {
                                    Text(user)
                                        .font(AppFont.font(.caption))
                                        .foregroundStyle(p.mute)
                                        .lineLimit(1)
                                }
                            }
                            .frame(maxWidth: .infinity, alignment: .leading)
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .disabled(submitting)
                    }
                }
            }

            VStack(alignment: .leading, spacing: 8) {
                if isMultiField {
                    ForEach(fields) { f in
                        multiFieldRow(f)
                    }
                } else if request.multiline == true {
                    multilineFieldRow
                } else {
                    singleFieldRow
                }
            }

            if showSaveToVaultToggle {
                Toggle(hub.t("vaultSaveToVault"), isOn: $saveToVault)
                    .font(AppFont.font(.caption, weight: .medium))
                    .foregroundStyle(p.text2)
                    .tint(p.sageInk)
                    .controlSize(platformSwitchControlSize)
                    .disabled(submitting)
            }

            if !localError.isEmpty {
                StatusText(text: localError)
            }

            ViewThatFits(in: .horizontal) {
                HStack(spacing: 8) {
                    secondaryButtons
                    Spacer(minLength: 8)
                    submitButton
                }
                VStack(alignment: .leading, spacing: 8) {
                    HStack(spacing: 8) {
                        secondaryButtons
                    }
                    HStack {
                        Spacer(minLength: 0)
                        submitButton
                    }
                }
            }
            .padding(.top, 2)
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 12)
        .frame(maxWidth: inSidebar ? .infinity : 400, alignment: .leading)
        .background(cardSurface, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
        .onAppear { saveToVault = request.defaultSaveToVault ?? true }
        .onChange(of: request.id) { _, _ in resetDraft() }
        .sensoryFeedback(.impact(weight: .medium), trigger: submitFeedbackSeq)
        .fileImporter(
            isPresented: $showFileImporter,
            allowedContentTypes: [.data, .plainText, .item]
        ) { result in
            guard case let .success(url) = result else { return }
            let scoped = url.startAccessingSecurityScopedResource()
            defer { if scoped { url.stopAccessingSecurityScopedResource() } }
            if let text = try? String(contentsOf: url, encoding: .utf8) {
                singleValue = text
                localError = ""
            }
        }
    }

    private func taskOriginHeader(taskId: String) -> some View {
        let liveTask = (hub.tasks[request.botId] ?? []).first(where: { $0.id == taskId })
        return HStack(spacing: 6) {
            BotAvatar(
                id: liveTask.map(subBotAvatarSeed) ?? "\(request.botId):\(taskId)",
                size: 18,
                color: parentBotColorHex(request.botId, bots: hub.bots),
                busy: false,
                subBot: true
            )
            Text(taskOriginLabel)
                .font(AppFont.font(.caption, weight: .semibold))
                .foregroundStyle(p.text2)
                .lineLimit(1)
            Spacer(minLength: 4)
            Button {
                if let liveTask {
                    router.openTask(botId: request.botId, task: liveTask)
                } else {
                    router.openStage(
                        botId: request.botId,
                        ref: StageRef(kind: "task", title: taskOriginLabel, taskId: taskId)
                    )
                }
            } label: {
                HStack(spacing: 3) {
                    Text(hub.t("secretViewTask"))
                    Image(systemName: "arrow.up.right")
                }
                .font(AppFont.font(.caption, weight: .medium))
            }
            .buttonStyle(.borderless)
            .foregroundStyle(p.mute)
            .controlSize(platformControlSize)
        }
        .padding(.bottom, 6)
        .overlay(alignment: .bottom) {
            Rectangle().fill(p.s2).frame(height: 1)
        }
    }

    private func urlChipRow(rawURL: String) -> some View {
        let hostText = (request.host?.isEmpty == false ? request.host! : rawURL)
        return HStack(spacing: 6) {
            if let parsed = URL(string: rawURL) {
                Button {
                    openExternalURL(parsed)
                } label: {
                    HStack(spacing: 4) {
                        Text(hostText)
                            .lineLimit(1)
                        Image(systemName: "arrow.up.right")
                    }
                    .font(AppFont.font(.caption, weight: .medium))
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
            }
            Button {
                copyToClipboard(hostText)
                copiedHost = true
                Task {
                    try? await Task.sleep(for: .milliseconds(1600))
                    copiedHost = false
                }
            } label: {
                Text(copiedHost ? hub.t("secretCopied") : hub.t("copy"))
                    .font(AppFont.font(.caption, weight: .medium))
            }
            .buttonStyle(.bordered)
            .controlSize(platformControlSize)
            .accessibilityLabel(hub.t("secretCopyHost"))
            .help(hub.t("secretCopyHost"))
        }
    }

    private var inputSurface: Color {
        inSidebar ? p.card : p.s1
    }

    private func multiFieldRow(_ f: SecretFieldSpec) -> some View {
        let binding = Binding<String>(
            get: { fieldValues[f.name] ?? "" },
            set: {
                fieldValues[f.name] = $0
                if !localError.isEmpty { localError = "" }
            }
        )
        let isShown = revealed[f.name] ?? false
        let isMono = f.kind == "token" || f.kind == "otp"
        return VStack(alignment: .leading, spacing: 4) {
            Text(f.label)
                .font(AppFont.font(.caption, weight: .medium))
                .foregroundStyle(p.text2)
            HStack(spacing: 4) {
                Group {
                    if f.secret && !isShown {
                        SecureField(f.placeholder ?? "", text: binding)
                    } else {
                        TextField(f.placeholder ?? "", text: binding)
                    }
                }
                .textFieldStyle(.plain)
                .font(AppFont.font(isMono ? .secondary : .body, design: isMono ? .monospaced : .default))
                .foregroundStyle(p.text)
                .hubSecretInputSemantics(kind: f.kind, allowAutofill: allowAutofill)
                .disabled(submitting)

                if f.secret {
                    eyeToggleButton(
                        shown: isShown,
                        action: { revealed[f.name] = !isShown }
                    )
                }
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 6)
            .frame(minHeight: platformMinHitTarget)
            .background(inputSurface, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
        }
    }

    private var singleFieldRow: some View {
        let isShown = revealed["_single"] ?? false
        let kind: String? = request.preset == "otp" ? "otp" : (allowAutofill ? "password" : nil)
        return HStack(spacing: 4) {
            Group {
                if isShown {
                    TextField(request.placeholder ?? hub.t("secretPlaceholder"), text: $singleValue)
                } else {
                    SecureField(request.placeholder ?? hub.t("secretPlaceholder"), text: $singleValue)
                }
            }
            .textFieldStyle(.plain)
            .font(AppFont.font(.secondary, design: .monospaced))
            .foregroundStyle(p.text)
            .hubSecretInputSemantics(kind: kind, allowAutofill: allowAutofill)
            .disabled(submitting)
            .onChange(of: singleValue) { _, _ in
                if !localError.isEmpty { localError = "" }
            }

            eyeToggleButton(
                shown: isShown,
                action: { revealed["_single"] = !isShown }
            )
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 6)
        .frame(minHeight: platformMinHitTarget)
        .background(inputSurface, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
    }

    private var multilineFieldRow: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack {
                Text(hub.t("secretValueLabel"))
                    .font(AppFont.font(.caption, weight: .medium))
                    .foregroundStyle(p.text2)
                Spacer(minLength: 4)
                Button(hub.t("secretImportFile")) {
                    showFileImporter = true
                }
                .buttonStyle(.borderless)
                .font(AppFont.font(.caption, weight: .medium))
                .foregroundStyle(p.text2)
                .controlSize(platformControlSize)
                .disabled(submitting)
            }
            TextEditor(text: $singleValue)
                .font(AppFont.font(.caption, design: .monospaced))
                .foregroundStyle(p.text)
                .scrollContentBackground(.hidden)
                .hubSecretInputSemantics(kind: nil, allowAutofill: false)
                .frame(minHeight: 72, maxHeight: 140)
                .padding(8)
                .background(inputSurface, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                .disabled(submitting)
        }
    }

    private func eyeToggleButton(shown: Bool, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Image(systemName: shown ? "eye.slash" : "eye")
                .font(AppFont.font(.secondary))
                .foregroundStyle(p.mute)
                .hubTouchTarget()
        }
        .buttonStyle(.borderless)
        .accessibilityLabel(hub.t(shown ? "secretHide" : "secretShow"))
        .help(hub.t(shown ? "secretHide" : "secretShow"))
    }

    @ViewBuilder
    private var secondaryButtons: some View {
        Button(hub.t("secretDecline")) {
            Task { await respondSimple("decline") }
        }
        .buttonStyle(.borderless)
        .foregroundStyle(p.text2)
        .controlSize(platformControlSize)
        .disabled(submitting)

        if request.canTakeover == true {
            Button(hub.t("secretUseRemoteDesktop")) {
                Task { await respondSimple("takeover") }
            }
            .buttonStyle(.borderless)
            .foregroundStyle(p.text2)
            .controlSize(platformControlSize)
            .disabled(submitting)
        }
    }

    private var submitButton: some View {
        Button(submitting ? hub.t("secretSubmitting") : hub.t("secretSubmit")) {
            Task { await respondSubmit() }
        }
        .buttonStyle(.borderedProminent)
        .tint(p.accent)
        .hubProminentForeground()
        .controlSize(platformControlSize)
        .disabled(submitting || !canSubmit)
    }

    private func resetDraft() {
        singleValue = ""
        fieldValues = [:]
        revealed = [:]
        saveToVault = request.defaultSaveToVault ?? true
        submitting = false
        copiedHost = false
        localError = ""
    }

    private func respondSubmit() async {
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
                try await hub.respondSecret(id: request.id, action: "submit", values: prevFields, saveToVault: saveOpt)
            } else {
                try await hub.respondSecret(id: request.id, action: "submit", value: prevSingle, saveToVault: saveOpt)
            }
        } catch {
            singleValue = prevSingle
            fieldValues = prevFields
            localError = error.localizedDescription
        }
        submitting = false
    }

    private func respondSimple(_ action: String) async {
        guard !submitting else { return }
        localError = ""
        submitting = true
        submitFeedbackSeq += 1
        do {
            try await hub.respondSecret(id: request.id, action: action)
        } catch {
            localError = error.localizedDescription
        }
        submitting = false
    }

    private func respondProvider(_ match: SecretProviderMatch) async {
        guard !submitting else { return }
        localError = ""
        submitting = true
        submitFeedbackSeq += 1
        do {
            try await hub.respondSecret(
                id: request.id,
                action: "provider",
                provider: match.provider,
                itemId: match.itemId
            )
        } catch {
            localError = error.localizedDescription
        }
        submitting = false
    }
}
