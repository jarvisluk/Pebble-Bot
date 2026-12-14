import SwiftUI
import UniformTypeIdentifiers

private enum VaultFilterKind: String, CaseIterable, Hashable {
    case all
    case system_key
    case ssh_key
    case website_login
}

private enum VaultFormCategory: String, CaseIterable, Hashable {
    case website_login
    case ssh_key
    case api_env
    case os_password
}

private enum VaultSheetRoute: Identifiable {
    case create(VaultFormCategory)
    case edit(VaultItemSummary)
    case importItems
    case exportItems

    var id: String {
        switch self {
        case let .create(cat): return "create-\(cat.rawValue)"
        case let .edit(item): return "edit-\(item.id)"
        case .importItems: return "import"
        case .exportItems: return "export"
        }
    }
}

private struct VaultTextExportDocument: FileDocument {
    static var readableContentTypes: [UTType] { [.plainText, .json, .commaSeparatedText, .data] }

    var text: String

    init(text: String) {
        self.text = text
    }

    init(configuration: ReadConfiguration) throws {
        if let data = configuration.file.regularFileContents,
           let decoded = String(data: data, encoding: .utf8) {
            self.text = decoded
        } else {
            self.text = ""
        }
    }

    func fileWrapper(configuration: WriteConfiguration) throws -> FileWrapper {
        FileWrapper(regularFileWithContents: Data(text.utf8))
    }
}

private func parseVaultEnvLines(_ text: String) -> [String: String] {
    var out: [String: String] = [:]
    for rawLine in text.components(separatedBy: .newlines) {
        var line = rawLine.trimmingCharacters(in: .whitespacesAndNewlines)
        if line.isEmpty || line.hasPrefix("#") { continue }
        if line.hasPrefix("export ") {
            line = String(line.dropFirst(7)).trimmingCharacters(in: .whitespaces)
        }
        guard let eqIdx = line.firstIndex(of: "="), eqIdx > line.startIndex else { continue }
        let key = String(line[..<eqIdx]).trimmingCharacters(in: .whitespaces)
        var val = String(line[line.index(after: eqIdx)...]).trimmingCharacters(in: .whitespaces)
        if val.count >= 2,
           (val.hasPrefix("\"") && val.hasSuffix("\"")) || (val.hasPrefix("'") && val.hasSuffix("'")) {
            val = String(val.dropFirst().dropLast())
        }
        if !key.isEmpty {
            out[key] = val
        }
    }
    return out
}

private func formatVaultEnvLines(_ env: [String: String]?) -> String {
    guard let env, !env.isEmpty else { return "" }
    return env.keys.sorted().map { "\($0)=\(env[$0] ?? "")" }.joined(separator: "\n")
}

struct SettingsVaultTab: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p

    @Binding var error: String
    @Binding var saved: String
    @Binding var confirm: ConfirmItem?

    @State private var filter: VaultFilterKind = .all
    @State private var query: String = ""
    @State private var activeSheet: VaultSheetRoute? = nil
    @State private var revealedMap: [String: VaultRevealedItem] = [:]
    @State private var revealingId: String? = nil
    @State private var installingAgent = false
    @State private var agentInstallInfo: VaultInstallAgentResult? = nil
    @State private var exportDoc: VaultTextExportDocument? = nil
    @State private var exportFilename: String = "backup.pebble-vault"
    @State private var showExporter = false

    private var filteredItems: [VaultItemSummary] {
        let q = query.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return hub.vaultItems.filter { it in
            if filter != .all && it.kind != filter.rawValue {
                return false
            }
            guard !q.isEmpty else { return true }
            let hay = [
                it.title,
                it.subtitle ?? "",
                it.username ?? "",
                it.url ?? "",
                it.sshHost ?? "",
                it.targetNodeId ?? "",
                it.sshFingerprint ?? "",
                (it.hosts ?? []).joined(separator: " "),
                (it.envKeys ?? []).joined(separator: " "),
            ]
            .joined(separator: " ")
            .lowercased()
            return hay.contains(q)
        }
    }

    private var hasRevealedTotp: Bool {
        revealedMap.values.contains { $0.item.hasTotp }
    }

    var body: some View {
        Group {
            if !hub.isConnected {
                Section {
                    Text(hub.t("notConnectedHost"))
                        .foregroundStyle(p.mute)
                }
            } else if !hub.vaultSupported {
                Section {
                    Label(hub.t("vaultNotSupported"), systemImage: "info.circle")
                        .foregroundStyle(p.mute)
                }
            } else if router.vaultSubTab == .bridge {
                externalBridgeSection
            } else {
                overviewSection
                itemsSection
            }
        }
        .task(id: "\(hub.isConnected)|\(hub.activeServerId ?? "")|\(hub.authToken)|\(hub.vaultRefreshSeq)") {
            guard hub.isConnected, hub.vaultSupported else { return }
            await hub.refreshVault(quiet: !hub.vaultItems.isEmpty)
        }
        .task(id: hasRevealedTotp) {
            guard hasRevealedTotp else { return }
            while !Task.isCancelled && hasRevealedTotp {
                try? await Task.sleep(for: .seconds(5))
                if Task.isCancelled { break }
                let totpIds = revealedMap.values.filter(\.item.hasTotp).map(\.item.id)
                for id in totpIds {
                    if let fresh = try? await hub.revealVaultItem(id: id), revealedMap[id] != nil {
                        revealedMap[id] = fresh
                    }
                }
            }
        }
        .sheet(item: $activeSheet) { route in
            sheetView(for: route)
        }
        .fileExporter(
            isPresented: $showExporter,
            document: exportDoc,
            contentType: .plainText,
            defaultFilename: exportFilename
        ) { result in
            if case .success = result {
                error = ""
                saved = hub.t("vaultExportedToast")
            } else if case let .failure(err) = result {
                error = err.localizedDescription
            }
        }
    }

    private var overviewSection: some View {
        Section {
            VStack(alignment: .leading, spacing: 12) {
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    Text(hub.t("vaultTitle"))
                        .font(AppFont.font(.cardTitle, weight: .semibold))
                        .foregroundStyle(p.text)
                    Spacer()
                    Text(hub.t("vaultCount", ["n": hub.vaultItems.count]))
                        .font(AppFont.font(.caption, weight: .medium))
                        .foregroundStyle(p.mute)
                }

                FlowLayout(spacing: 8) {
                    Button {
                        let defaultCat: VaultFormCategory = switch filter {
                        case .ssh_key: .ssh_key
                        case .system_key: .api_env
                        case .all, .website_login: .website_login
                        }
                        activeSheet = .create(defaultCat)
                    } label: {
                        Label(hub.t("vaultAdd"), systemImage: "plus")
                            .hubProminentForeground()
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(p.accent)
                    .controlSize(platformControlSize)

                    Button {
                        activeSheet = .importItems
                    } label: {
                        Label(hub.t("vaultImport"), systemImage: "square.and.arrow.down")
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)

                    Button {
                        activeSheet = .exportItems
                    } label: {
                        Label(hub.t("vaultExport"), systemImage: "square.and.arrow.up")
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .disabled(hub.vaultItems.isEmpty)

                    Button {
                        Task { await hub.refreshVault(quiet: false) }
                    } label: {
                        HubLoadingLabel(loading: hub.vaultLoading) {
                            Label(hub.t("refresh"), systemImage: "arrow.clockwise")
                        }
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .disabled(hub.vaultLoading)
                }

                HubSegmentedPicker(
                    selection: $filter,
                    options: [
                        (.all, hub.t("vaultFilterAll")),
                        (.system_key, hub.t("vaultFilterSystem")),
                        (.ssh_key, hub.t("vaultFilterSsh")),
                        (.website_login, hub.t("vaultFilterLogin")),
                    ]
                )

                HubSearchBar(text: $query, placeholder: hub.t("vaultSearchPh"))
            }
            .padding(.vertical, 2)
        } footer: {
            Text(hub.t("vaultDesc"))
        }
    }

    @ViewBuilder
    private var itemsSection: some View {
        if hub.vaultLoading && hub.vaultItems.isEmpty {
            Section {
                HStack(spacing: 10) {
                    ProgressView().controlSize(platformInlineProgressControlSize)
                    Text(hub.t("loading"))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.mute)
                }
            }
        } else if hub.vaultItems.isEmpty {
            Section {
                VStack(alignment: .leading, spacing: 6) {
                    Label(hub.t("vaultEmptyTitle"), systemImage: "key.horizontal")
                        .font(AppFont.font(.body, weight: .semibold))
                        .foregroundStyle(p.text)
                    Text(hub.t("vaultEmptyDesc"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .padding(.vertical, 4)
            }
        } else if filteredItems.isEmpty {
            Section {
                Text(hub.t("vaultEmptyFiltered"))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.mute)
            }
        } else {
            Section {
                ForEach(filteredItems) { item in
                    vaultItemRow(item)
                }
            }
        }
    }

    private var externalBridgeSection: some View {
        Section {
            Toggle(
                isOn: Binding(
                    get: { hub.vaultStatus?.externalAgentEnabled ?? true },
                    set: { enabled in
                        Task { await toggleVaultConfig(external: enabled, sshSock: nil) }
                    }
                )
            ) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(hub.t("vaultExternalToggle"))
                        .font(AppFont.font(.body))
                        .foregroundStyle(p.text)
                    Text(hub.t("vaultExternalToggleDesc"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                }
            }
            .tint(p.sageInk)
            .controlSize(platformSwitchControlSize)

            Toggle(
                isOn: Binding(
                    get: { hub.vaultStatus?.sshAgentSockEnabled ?? false },
                    set: { enabled in
                        Task { await toggleVaultConfig(external: nil, sshSock: enabled) }
                    }
                )
            ) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(hub.t("vaultSshAgentToggle"))
                        .font(AppFont.font(.body))
                        .foregroundStyle(p.text)
                    if let sock = hub.vaultStatus?.sshAgentSockPath, !sock.isEmpty, hub.vaultStatus?.sshAgentSockEnabled == true {
                        Text("SSH_AUTH_SOCK=\(sock)")
                            .font(AppFont.font(.caption, design: .monospaced))
                            .foregroundStyle(p.mute)
                    } else {
                        Text(hub.t("vaultSshAgentDesc"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                    }
                }
            }
            .tint(p.sageInk)
            .controlSize(platformSwitchControlSize)

            Button {
                Task { await runInstallAgent() }
            } label: {
                HStack(spacing: 8) {
                    HubLoadingLabel(loading: installingAgent) {
                        Label(hub.t("vaultInstallAgentBtn"), systemImage: "terminal")
                    }
                    Spacer(minLength: 8)
                    Image(systemName: "chevron.right")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(p.mute)
                        .accessibilityHidden(true)
                }
            }
            .disabled(installingAgent)

            if let info = agentInstallInfo {
                VStack(alignment: .leading, spacing: 6) {
                    HStack {
                        Text(hub.t("vaultMcpSnippetLabel"))
                            .font(AppFont.font(.caption, weight: .semibold))
                            .foregroundStyle(p.text2)
                        Spacer()
                        Button(hub.t("copy")) {
                            copyValue(info.mcpConfigJson)
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                    }
                    Text(info.mcpConfigJson)
                        .font(AppFont.font(.caption, design: .monospaced))
                        .foregroundStyle(p.text)
                        .textSelection(.enabled)
                        .padding(10)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                }
                .padding(.vertical, 4)
            }
        } header: {
            Text(hub.t("vaultExternalTitle"))
                .font(AppFont.sectionHeader)
        } footer: {
            Text(hub.t("vaultExternalDesc"))
        }
    }

    private func categoryLabel(for item: VaultItemSummary) -> String {
        switch item.kind {
        case "ssh_key": return hub.t("vaultKindSshKey")
        case "website_login": return hub.t("vaultKindWebsiteLogin")
        default:
            return item.subkind == "os_password" ? hub.t("vaultKindOsPassword") : hub.t("vaultKindApiEnv")
        }
    }

    private func categoryIcon(for item: VaultItemSummary) -> String {
        switch item.kind {
        case "ssh_key": return "terminal"
        case "website_login": return "globe"
        default:
            return item.subkind == "os_password" ? "desktopcomputer" : "slider.horizontal.3"
        }
    }

    private func vaultItemRow(_ item: VaultItemSummary) -> some View {
        let revealed = revealedMap[item.id]
        var metaParts: [String] = [categoryLabel(for: item)]
        if item.hasTotp {
            metaParts.append(hub.t("vaultBadgeTotp"))
        }
        if let sub = item.subtitle, !sub.isEmpty { metaParts.append(sub) }
        if let node = item.targetNodeId, !node.isEmpty { metaParts.append(node) }
        if let actor = item.lastUsedBy, !actor.isEmpty {
            metaParts.append(hub.t("vaultLastUsed", ["actor": actor]))
        }

        return VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .top, spacing: 8) {
                Image(systemName: categoryIcon(for: item))
                    .font(AppFont.font(.secondary, weight: .semibold))
                    .foregroundStyle(p.text2)
                    .padding(.top, 2)
                    .accessibilityHidden(true)

                VStack(alignment: .leading, spacing: 3) {
                    HStack(alignment: .firstTextBaseline, spacing: 8) {
                        Text(item.title)
                            .font(AppFont.font(.body, weight: .semibold))
                            .foregroundStyle(p.text)
                            .lineLimit(1)

                        Spacer(minLength: 4)

                        StatusIndicator(
                            text: item.autoApprove ? hub.t("vaultBadgeAuto") : hub.t("vaultBadgeConfirm"),
                            color: item.autoApprove ? p.sageInk : p.mute,
                            showDot: item.autoApprove
                        )
                    }

                    Text(metaParts.joined(separator: " · "))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .lineLimit(2)
                }
            }

            FlowLayout(spacing: 6) {
                if item.kind == "ssh_key", let pub = item.sshPublicKey, !pub.isEmpty {
                    Button(hub.t("vaultCopyPub")) {
                        copyValue(pub)
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                }

                Button {
                    Task { await toggleReveal(item) }
                } label: {
                    HubLoadingLabel(loading: revealingId == item.id) {
                        Text(revealed != nil ? hub.t("vaultHide") : hub.t("vaultReveal"))
                    }
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
                .disabled(revealingId == item.id)

                Button(hub.t("vaultActionEdit")) {
                    activeSheet = .edit(item)
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)

                Button(role: .destructive) {
                    confirm = ConfirmItem(
                        title: hub.t("vaultDeleteConfirmTitle"),
                        message: hub.t("vaultDeleteConfirmBody", ["title": item.title]),
                        destructive: true
                    ) {
                        await performDelete(item)
                    }
                } label: {
                    Text(hub.t("vaultActionDelete"))
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
            }

            if let rev = revealed {
                revealedDetailBox(rev)
            }
        }
        .padding(.vertical, 4)
    }

    private func revealedDetailBox(_ rev: VaultRevealedItem) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            if let code = rev.totpCode, !code.isEmpty {
                secretLine(
                    label: hub.t("vaultTotpLive", ["seconds": rev.totpRemainingSec ?? 0]),
                    value: code,
                    copyTitle: hub.t("vaultCopyTotp"),
                    emphasize: true
                )
            }
            if let pw = rev.secret.password, !pw.isEmpty {
                secretLine(
                    label: hub.t("vaultFieldPassword"),
                    value: pw,
                    copyTitle: hub.t("copy")
                )
            }
            if let env = rev.secret.env, !env.isEmpty {
                ForEach(env.keys.sorted(), id: \.self) { k in
                    secretLine(
                        label: k,
                        value: env[k] ?? "",
                        copyTitle: hub.t("copy")
                    )
                }
            }
            if let pub = rev.item.sshPublicKey, !pub.isEmpty {
                secretLine(
                    label: hub.t("vaultPublicKey"),
                    value: pub,
                    copyTitle: hub.t("copy")
                )
            }
            if let priv = rev.secret.privateKey, !priv.isEmpty {
                let preview = priv.components(separatedBy: .newlines).prefix(2).joined(separator: " ") + "…"
                HStack(alignment: .center, spacing: 8) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(hub.t("vaultPrivateKey"))
                            .font(AppFont.font(.caption, weight: .medium))
                            .foregroundStyle(p.mute)
                        Text(preview)
                            .font(AppFont.font(.caption, design: .monospaced))
                            .foregroundStyle(p.text)
                            .lineLimit(1)
                    }
                    Spacer(minLength: 4)
                    Button(hub.t("copy")) {
                        copyValue(priv)
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                }
            }
            if let note = rev.secret.note, !note.isEmpty {
                Text(note)
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.text2)
            }
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(p.s1, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
    }

    private func secretLine(label: String, value: String, copyTitle: String, emphasize: Bool = false) -> some View {
        HStack(alignment: .center, spacing: 8) {
            VStack(alignment: .leading, spacing: 2) {
                Text(label)
                    .font(AppFont.font(.caption, weight: .medium))
                    .foregroundStyle(p.mute)
                Text(value)
                    .font(AppFont.font(emphasize ? .body : .caption, weight: emphasize ? .semibold : .regular, design: .monospaced))
                    .foregroundStyle(p.text)
                    .lineLimit(2)
                    .textSelection(.enabled)
            }
            Spacer(minLength: 4)
            Button(copyTitle) {
                copyValue(value)
            }
            .buttonStyle(.bordered)
            .controlSize(platformControlSize)
        }
    }

    @ViewBuilder
    private func sheetView(for route: VaultSheetRoute) -> some View {
        switch route {
        case let .create(cat):
            VaultEditorSheet(
                initialCategory: cat,
                editingItem: nil,
                onSaved: { created in
                    activeSheet = nil
                    error = ""
                    saved = hub.t("vaultSavedToast")
                    if created.kind == "ssh_key", !(created.sshPublicKey ?? "").isEmpty {
                        Task {
                            if let rev = try? await hub.revealVaultItem(id: created.id) {
                                revealedMap[created.id] = rev
                            }
                        }
                    }
                },
                onClose: { activeSheet = nil }
            )
            .hubSheetFrame(width: 540, height: 640)
        case let .edit(item):
            VaultEditorSheet(
                initialCategory: .website_login,
                editingItem: item,
                onSaved: { updated in
                    activeSheet = nil
                    revealedMap.removeValue(forKey: updated.id)
                    error = ""
                    saved = hub.t("vaultSavedToast")
                },
                onClose: { activeSheet = nil }
            )
            .hubSheetFrame(width: 540, height: 640)
        case .importItems:
            VaultImportSheet(
                onImported: { res in
                    activeSheet = nil
                    error = ""
                    saved = hub.t("vaultImportSuccess", [
                        "added": res.added,
                        "updated": res.updated,
                        "skipped": res.skipped,
                    ])
                },
                onClose: { activeSheet = nil }
            )
            .hubSheetFrame(width: 560, height: 640)
        case .exportItems:
            VaultExportSheet(
                onExported: { res in
                    activeSheet = nil
                    exportFilename = res.filename.isEmpty ? "backup.pebble-vault" : res.filename
                    exportDoc = VaultTextExportDocument(text: res.content)
                    showExporter = true
                },
                onClose: { activeSheet = nil }
            )
            .hubSheetFrame(width: 480, height: 420)
        }
    }

    private func copyValue(_ val: String) {
        guard !val.isEmpty else { return }
        copyToClipboard(val)
        error = ""
        saved = hub.t("copied")
    }

    private func toggleReveal(_ item: VaultItemSummary) async {
        if revealedMap[item.id] != nil {
            revealedMap.removeValue(forKey: item.id)
            return
        }
        revealingId = item.id
        defer { revealingId = nil }
        do {
            let rev = try await hub.revealVaultItem(id: item.id)
            revealedMap[item.id] = rev
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func performDelete(_ item: VaultItemSummary) async {
        do {
            try await hub.deleteVaultItem(id: item.id)
            revealedMap.removeValue(forKey: item.id)
            error = ""
            saved = hub.t("vaultDeletedToast")
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func toggleVaultConfig(external: Bool?, sshSock: Bool?) async {
        do {
            _ = try await hub.updateVaultConfig(externalAgentEnabled: external, sshAgentSockEnabled: sshSock)
            error = ""
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func runInstallAgent() async {
        guard !installingAgent else { return }
        installingAgent = true
        defer { installingAgent = false }
        do {
            let res = try await hub.installVaultExternalAgent()
            agentInstallInfo = res
            error = ""
            saved = hub.t("vaultInstallAgentDone")
            await hub.refreshVault(quiet: true)
        } catch {
            self.error = error.localizedDescription
        }
    }
}

private struct VaultEditorSheet: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var initialCategory: VaultFormCategory
    var editingItem: VaultItemSummary?
    var onSaved: (VaultItemSummary) -> Void
    var onClose: () -> Void

    @State private var category: VaultFormCategory = .website_login
    @State private var title = ""
    @State private var url = ""
    @State private var username = ""
    @State private var password = ""
    @State private var totpSecret = ""
    @State private var envText = ""
    @State private var sshGenerate = true
    @State private var privateKey = ""
    @State private var passphrase = ""
    @State private var sshHost = ""
    @State private var sshPort = "22"
    @State private var targetNodeId = ""
    @State private var note = ""
    @State private var autoApprove = true
    @State private var saving = false
    @State private var formError = ""

    private var nodeOptions: [(String, String)] {
        var opts: [(String, String)] = [("", hub.t("vaultAllNodes"))]
        var seen = Set<String>()
        if let selfHost = hub.serverInfo?.hostId, !selfHost.isEmpty {
            seen.insert(selfHost)
            opts.append((selfHost, selfHost))
        }
        for node in hub.nodes where !seen.contains(node.id) {
            seen.insert(node.id)
            let label = (node.name ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            opts.append((node.id, label.isEmpty ? node.id : label))
        }
        return opts
    }

    var body: some View {
        HubSheetScaffold(
            title: editingItem != nil ? hub.t("vaultEdit") : hub.t("vaultAdd"),
            closeTitle: hub.t("cancel"),
            onClose: onClose,
            actionTitle: saving ? hub.t("saving") : hub.t("save"),
            actionDisabled: saving,
            loading: saving,
            onAction: { Task { await save() } }
        ) {
            Form {
                if !formError.isEmpty {
                    Section { StatusText(text: formError) }
                }

                if editingItem == nil {
                    Section {
                        HubMenuPicker(
                            title: hub.t("vaultKindLabel"),
                            selection: $category,
                            options: [
                                (.website_login, hub.t("vaultKindWebsiteLogin")),
                                (.ssh_key, hub.t("vaultKindSshKey")),
                                (.api_env, hub.t("vaultKindApiEnv")),
                                (.os_password, hub.t("vaultKindOsPassword")),
                            ]
                        )
                    }
                }

                Section {
                    HubFormField(label: hub.t("vaultFieldTitle")) {
                        TextField(hub.t("vaultFieldTitlePh"), text: $title)
                    }

                    if category == .website_login {
                        HubFormField(label: hub.t("vaultFieldUrl")) {
                            TextField("https://github.com", text: $url)
                                .noAutocap()
                                .autocorrectionDisabled()
                        }
                        HubFormField(label: hub.t("vaultFieldUsername")) {
                            TextField("", text: $username)
                                .noAutocap()
                                .autocorrectionDisabled()
                        }
                        HubFormField(label: hub.t("vaultFieldPassword")) {
                            SecureField(editingItem != nil ? hub.t("vaultFieldPasswordKeepPh") : "", text: $password)
                        }
                        HubFormField(label: hub.t("vaultFieldTotp")) {
                            TextField(hub.t("vaultFieldTotpPh"), text: $totpSecret)
                                .monoInput()
                        }
                    }

                    if category == .os_password {
                        HubMenuPicker(
                            title: hub.t("vaultFieldTargetNode"),
                            selection: $targetNodeId,
                            options: nodeOptions
                        )
                        HubFormField(label: hub.t("vaultFieldUsername")) {
                            TextField("", text: $username)
                                .noAutocap()
                                .autocorrectionDisabled()
                        }
                        HubFormField(label: hub.t("vaultFieldPassword")) {
                            SecureField(editingItem != nil ? hub.t("vaultFieldPasswordKeepPh") : "", text: $password)
                        }
                    }

                    if category == .api_env {
                        HubMenuPicker(
                            title: hub.t("vaultFieldTargetNode"),
                            selection: $targetNodeId,
                            options: nodeOptions
                        )
                        HubFormField(label: hub.t("vaultFieldEnvText")) {
                            TextEditor(text: $envText)
                                .monoInput()
                                .frame(minHeight: 96)
                        }
                    }

                    if category == .ssh_key {
                        if editingItem == nil {
                            HubSegmentedPicker(
                                selection: $sshGenerate,
                                options: [
                                    (true, hub.t("vaultFieldSshModeGen")),
                                    (false, hub.t("vaultFieldSshModeImport")),
                                ]
                            )
                        }
                        if editingItem != nil || !sshGenerate {
                            HubFormField(label: hub.t("vaultFieldPrivateKey")) {
                                TextEditor(text: $privateKey)
                                    .monoInput()
                                    .frame(minHeight: 96)
                            }
                            HubFormField(label: hub.t("vaultFieldPassphrase")) {
                                SecureField("", text: $passphrase)
                            }
                        }
                        HubFormField(label: hub.t("vaultFieldUsername")) {
                            TextField("ubuntu", text: $username)
                                .noAutocap()
                                .autocorrectionDisabled()
                        }
                        HubFormField(label: hub.t("vaultFieldSshHost")) {
                            TextField("10.0.0.2", text: $sshHost)
                                .noAutocap()
                                .autocorrectionDisabled()
                        }
                        HubInlineField(label: hub.t("vaultFieldSshPort")) {
                            TextField("22", text: $sshPort)
                                .monoInput()
                        }
                    }

                    HubFormField(label: hub.t("vaultFieldNote")) {
                        TextField("", text: $note)
                    }
                }

                Section {
                    Toggle(hub.t("vaultAutoApprove"), isOn: $autoApprove)
                        .tint(p.sageInk)
                        .controlSize(platformSwitchControlSize)
                } footer: {
                    Text(hub.t("vaultAutoApproveDesc"))
                }
            }
            .hubForm()
        }
        .task {
            await populateInitial()
        }
    }

    private func populateInitial() async {
        guard let item = editingItem else {
            category = initialCategory
            return
        }
        switch item.kind {
        case "ssh_key": category = .ssh_key
        case "website_login": category = .website_login
        default: category = item.subkind == "os_password" ? .os_password : .api_env
        }
        title = item.title
        url = item.url ?? ""
        username = item.username ?? ""
        sshGenerate = false
        sshHost = item.sshHost ?? ""
        sshPort = String(item.sshPort ?? 22)
        targetNodeId = item.targetNodeId ?? ""
        autoApprove = item.autoApprove

        if let rev = try? await hub.revealVaultItem(id: item.id) {
            password = rev.secret.password ?? ""
            totpSecret = rev.secret.totpSecret ?? ""
            envText = formatVaultEnvLines(rev.secret.env)
            privateKey = rev.secret.privateKey ?? ""
            passphrase = rev.secret.passphrase ?? ""
            note = rev.secret.note ?? ""
        }
    }

    private func save() async {
        guard !saving else { return }
        formError = ""
        saving = true
        defer { saving = false }

        let kind: String = switch category {
        case .website_login: "website_login"
        case .ssh_key: "ssh_key"
        case .api_env, .os_password: "system_key"
        }
        let subkind: String? = switch category {
        case .api_env, .os_password: category.rawValue
        default: nil
        }

        var input = VaultUpsertInput(
            kind: kind,
            subkind: subkind,
            title: title.trimmingCharacters(in: .whitespacesAndNewlines),
            note: note,
            targetNodeId: targetNodeId.trimmingCharacters(in: .whitespacesAndNewlines),
            autoApprove: autoApprove
        )

        switch category {
        case .website_login:
            input.url = url.trimmingCharacters(in: .whitespacesAndNewlines)
            input.username = username.trimmingCharacters(in: .whitespacesAndNewlines)
            if editingItem == nil || !password.isEmpty {
                input.password = password
            }
            input.totpSecret = totpSecret.trimmingCharacters(in: .whitespacesAndNewlines)
        case .os_password:
            input.username = username.trimmingCharacters(in: .whitespacesAndNewlines)
            if editingItem == nil || !password.isEmpty {
                input.password = password
            }
        case .api_env:
            input.env = parseVaultEnvLines(envText)
        case .ssh_key:
            input.username = username.trimmingCharacters(in: .whitespacesAndNewlines)
            input.sshHost = sshHost.trimmingCharacters(in: .whitespacesAndNewlines)
            input.sshPort = Int(sshPort) ?? 22
            if editingItem == nil && sshGenerate {
                input.generateSsh = true
            } else {
                let trimmedKey = privateKey.trimmingCharacters(in: .whitespacesAndNewlines)
                if !trimmedKey.isEmpty {
                    input.privateKey = privateKey
                }
                input.passphrase = passphrase
            }
        }

        do {
            let savedItem: VaultItemSummary
            if let existing = editingItem {
                savedItem = try await hub.updateVaultItem(id: existing.id, input)
            } else {
                savedItem = try await hub.createVaultItem(input)
            }
            onSaved(savedItem)
        } catch {
            formError = error.localizedDescription
        }
    }
}

private struct VaultImportSheet: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var onImported: (VaultImportResult) -> Void
    var onClose: () -> Void

    @State private var content = ""
    @State private var filename = ""
    @State private var passphrase = ""
    @State private var dotEnvMode = "split"
    @State private var groupTitle = ""
    @State private var onConflict = "skip"
    @State private var preview: VaultImportResult? = nil
    @State private var busy = false
    @State private var formError = ""
    @State private var showFileImporter = false

    private var actionTitle: String {
        if let preview {
            return hub.t("vaultApplyImportBtn", ["count": preview.total])
        }
        return hub.t("vaultPreviewBtn")
    }

    var body: some View {
        HubSheetScaffold(
            title: hub.t("vaultImportTitle"),
            closeTitle: hub.t("cancel"),
            onClose: onClose,
            actionTitle: actionTitle,
            actionDisabled: busy || content.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
            loading: busy,
            onAction: {
                Task { await runImport(dryRun: preview == nil) }
            }
        ) {
            Form {
                if !formError.isEmpty {
                    Section { StatusText(text: formError) }
                }

                Section {
                    Button {
                        showFileImporter = true
                    } label: {
                        Label(filename.isEmpty ? hub.t("vaultImportFileBtn") : filename, systemImage: "doc")
                    }

                    HubFormField(label: hub.t("vaultImportContentPh")) {
                        TextEditor(text: $content)
                            .monoInput()
                            .frame(minHeight: 110)
                            .onChange(of: content) { _, _ in preview = nil }
                    }

                    HubFormField(label: hub.t("vaultImportPassphrase")) {
                        SecureField("", text: $passphrase)
                            .onChange(of: passphrase) { _, _ in preview = nil }
                    }
                }

                Section {
                    HubMenuPicker(
                        title: hub.t("vaultDotEnvModeLabel"),
                        selection: $dotEnvMode,
                        options: [
                            ("split", hub.t("vaultDotEnvSplit")),
                            ("group", hub.t("vaultDotEnvGroup")),
                        ]
                    )
                    .onChange(of: dotEnvMode) { _, _ in preview = nil }

                    if dotEnvMode == "group" {
                        HubFormField(label: hub.t("vaultFieldTitle")) {
                            TextField("Project .env", text: $groupTitle)
                        }
                    }

                    HubMenuPicker(
                        title: hub.t("vaultConflictLabel"),
                        selection: $onConflict,
                        options: [
                            ("skip", hub.t("vaultConflictSkip")),
                            ("overwrite", hub.t("vaultConflictOverwrite")),
                        ]
                    )
                }

                if let preview {
                    Section {
                        Text(hub.t("vaultImportSummary", [
                            "format": preview.detectedFormat,
                            "total": preview.total,
                            "conflicts": preview.conflicts,
                        ]))
                        .font(AppFont.font(.secondary, weight: .medium))
                        .foregroundStyle(p.text)
                    }
                }
            }
            .hubForm()
        }
        .fileImporter(
            isPresented: $showFileImporter,
            allowedContentTypes: [.data, .plainText, .commaSeparatedText, .item]
        ) { result in
            guard case let .success(url) = result else { return }
            let scoped = url.startAccessingSecurityScopedResource()
            defer { if scoped { url.stopAccessingSecurityScopedResource() } }
            if let text = try? String(contentsOf: url, encoding: .utf8) {
                filename = url.lastPathComponent
                content = text
                preview = nil
                formError = ""
            }
        }
    }

    private func runImport(dryRun: Bool) async {
        guard !busy, !content.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return }
        busy = true
        formError = ""
        defer { busy = false }
        let req = VaultImportRequest(
            content: content,
            filename: filename.isEmpty ? nil : filename,
            passphrase: passphrase.isEmpty ? nil : passphrase,
            keyPassphrase: passphrase.isEmpty ? nil : passphrase,
            title: groupTitle.isEmpty ? nil : groupTitle,
            dotEnvMode: dotEnvMode,
            onConflict: onConflict,
            dryRun: dryRun
        )
        do {
            let res = try await hub.importVaultItems(req)
            if dryRun {
                preview = res
            } else {
                onImported(res)
            }
        } catch {
            formError = error.localizedDescription
        }
    }
}

private struct VaultExportSheet: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var onExported: (VaultExportResult) -> Void
    var onClose: () -> Void

    @State private var format = "pebble_vault"
    @State private var mode = "cluster_kem"
    @State private var passphrase = ""
    @State private var busy = false
    @State private var formError = ""

    private var actionDisabled: Bool {
        busy || (format == "pebble_vault" && mode == "passphrase" && passphrase.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
    }

    var body: some View {
        HubSheetScaffold(
            title: hub.t("vaultExportTitle"),
            closeTitle: hub.t("cancel"),
            onClose: onClose,
            actionTitle: hub.t("vaultExportDownloadBtn"),
            actionDisabled: actionDisabled,
            loading: busy,
            onAction: { Task { await runExport() } }
        ) {
            Form {
                if !formError.isEmpty {
                    Section { StatusText(text: formError) }
                }

                Section {
                    HubMenuPicker(
                        title: hub.t("vaultExportFormatLabel"),
                        selection: $format,
                        options: [
                            ("pebble_vault", hub.t("vaultExportFormatVault")),
                            ("csv", hub.t("vaultExportFormatCsv")),
                            ("dotenv", hub.t("vaultExportFormatDotEnv")),
                        ]
                    )

                    if format == "pebble_vault" {
                        HubMenuPicker(
                            title: hub.t("vaultExportModeLabel"),
                            selection: $mode,
                            options: [
                                ("cluster_kem", hub.t("vaultExportModeCluster")),
                                ("passphrase", hub.t("vaultExportModePassphrase")),
                                ("plain", hub.t("vaultExportModePlain")),
                            ]
                        )

                        if mode == "passphrase" {
                            HubFormField(label: hub.t("vaultExportPassphrasePh")) {
                                SecureField(hub.t("vaultExportPassphrasePh"), text: $passphrase)
                            }
                        }
                    }
                } footer: {
                    if format == "pebble_vault" && mode == "plain" {
                        Text(hub.t("vaultExportPlainWarn"))
                            .foregroundStyle(p.busyInk)
                    }
                }
            }
            .hubForm()
        }
    }

    private func runExport() async {
        guard !actionDisabled else { return }
        busy = true
        formError = ""
        defer { busy = false }
        let req = VaultExportRequest(
            format: format,
            mode: format == "pebble_vault" ? mode : nil,
            passphrase: (format == "pebble_vault" && mode == "passphrase") ? passphrase : nil
        )
        do {
            let res = try await hub.exportVaultItems(req)
            onExported(res)
        } catch {
            formError = error.localizedDescription
        }
    }
}
