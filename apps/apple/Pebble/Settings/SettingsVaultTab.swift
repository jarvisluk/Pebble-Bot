import SwiftUI; import UniformTypeIdentifiers; private enum VaultFilterKind: String, CaseIterable, Hashable { case all; case personal_info; case system_key; case ssh_key; case website_login; case passkey }; private enum VaultFormCategory: String, CaseIterable, Hashable { case website_login; case personal_info; case passkey; case ssh_key; case api_env; case os_password }; private struct VaultCustomFieldRow: Identifiable, Hashable { let id = UUID(); var key: String; var value: String }
private enum VaultSheetRoute: Identifiable {
    case create(VaultFormCategory)
    case edit(VaultItemSummary)
    case importItems
    case exportItems
    case dedupWizard
    case manualMerge([VaultItemSummary])
    var id: String {
        switch self {
        case let .create(cat): return "create-\(cat.rawValue)"
        case let .edit(item): return "edit-\(item.id)"
        case .importItems: return "import"
        case .exportItems: return "export"
        case .dedupWizard: return "dedup-wizard"
        case let .manualMerge(items): return "manual-merge-\(items.map(\.id).joined(separator: ","))"
        }
    }
}
private struct VaultTextExportDocument: FileDocument {
    static var readableContentTypes: [UTType] { [.plainText, .json, .commaSeparatedText, .data] }; var text: String; init(text: String) { self.text = text }; init(configuration: ReadConfiguration) throws { if let data = configuration.file.regularFileContents, let decoded = String(data: data, encoding: .utf8) { self.text = decoded } else { self.text = "" } }; func fileWrapper(configuration: WriteConfiguration) throws -> FileWrapper { FileWrapper(regularFileWithContents: Data(text.utf8)) }
}
private func parseVaultEnvLines(_ text: String) -> [String: String] { var out: [String: String] = [:]; for rawLine in fastSplitLines(text) { var line = fastTrimWhitespace(String(rawLine)); if line.isEmpty || line.hasPrefix("#") { continue }; if line.hasPrefix("export ") { line = fastTrimWhitespace(String(line.dropFirst(7))) }; guard let eqIdx = line.firstIndex(of: "="), eqIdx > line.startIndex else { continue }; let key = fastTrimWhitespace(String(line[..<eqIdx])); var val = fastTrimWhitespace(String(line[line.index(after: eqIdx)...])); if val.count >= 2, (val.hasPrefix("\"") && val.hasSuffix("\"")) || (val.hasPrefix("'") && val.hasSuffix("'")) { val = String(val.dropFirst().dropLast()) }; if !key.isEmpty { out[key] = val } }; return out }; private func formatVaultEnvLines(_ env: [String: String]?) -> String { guard let env, !env.isEmpty else { return "" }; return env.keys.sorted().map { "\($0)=\(env[$0] ?? "")" }.joined(separator: "\n") }; private func parseRecoveryCodes(_ text: String) -> [String] { var out: [String] = []; for rawLine in fastSplitLines(text) { let t = fastTrimWhitespace(String(rawLine)); if !t.isEmpty { out.append(t) } }; return out }
struct SettingsVaultTab: View {
    @Environment(HubStore.self) private var hub; @Environment(Router.self) private var router; @Environment(\.palette) private var p; @Environment(\.hubCompact) private var compact; @Environment(\.accessibilityReduceMotion) private var reduceMotion; @Environment(\.scenePhase) private var scenePhase; @Binding var error: String; @Binding var saved: String
    @Binding var confirm: ConfirmItem?
    @Binding var query: String
    @State private var filter: VaultFilterKind = .all; @State private var activeSheet: VaultSheetRoute? = nil; @State private var revealedMap: [String: VaultRevealedItem] = [:]; @State private var revealingId: String? = nil; @State private var otpAnchors: [String: VaultOTPCountdownAnchor] = [:]; @State private var otpNowSeconds: TimeInterval = Date().timeIntervalSinceReferenceDate; @State private var refreshingOtpIds: Set<String> = []; @State private var advancingOtpId: String? = nil; @State private var exportDoc: VaultTextExportDocument? = nil; @State private var exportFilename: String = "backup.pebble-vault"; @State private var exportContentType: UTType = .plainText; @State private var showExporter = false
    @State private var vaultGate = PebbleVaultAccessGate()
    @State private var biometricAuthError: String = ""
    @State private var isAppActive: Bool = true
    @State private var selectMode: Bool = false
    @State private var selectedIds: [String] = []

    private var selectedItems: [VaultItemSummary] {
        guard !selectedIds.isEmpty else { return [] }
        let byId = Dictionary(uniqueKeysWithValues: hub.vaultItems.map { ($0.id, $0) })
        return selectedIds.compactMap { byId[$0] }
    }

    private var isVaultAccessLocked: Bool {
        hub.vaultBiometricLockEnabled && !vaultGate.isUnlocked
    }
    private static func matchesVaultQuery(_ it: VaultItemSummary, lowerQuery q: String) -> Bool {
        if fastCaseInsensitiveContains(it.title, lowerNeedle: q) { return true }
        if let v = it.subtitle, fastCaseInsensitiveContains(v, lowerNeedle: q) { return true }
        if let v = it.username, fastCaseInsensitiveContains(v, lowerNeedle: q) { return true }
        if let v = it.url, fastCaseInsensitiveContains(v, lowerNeedle: q) { return true }
        if let v = it.sshHost, fastCaseInsensitiveContains(v, lowerNeedle: q) { return true }
        if let v = it.targetNodeId, fastCaseInsensitiveContains(v, lowerNeedle: q) { return true }
        if let v = it.sshFingerprint, fastCaseInsensitiveContains(v, lowerNeedle: q) { return true }
        if let v = it.passkeyRpId, fastCaseInsensitiveContains(v, lowerNeedle: q) { return true }
        if let v = it.passkeyRpName, fastCaseInsensitiveContains(v, lowerNeedle: q) { return true }
        if let v = it.passkeyUserDisplayName, fastCaseInsensitiveContains(v, lowerNeedle: q) { return true }
        if let v = it.externalSource, fastCaseInsensitiveContains(v, lowerNeedle: q) { return true }
        if let hosts = it.hosts { for h in hosts where fastCaseInsensitiveContains(h, lowerNeedle: q) { return true } }
        if let envKeys = it.envKeys { for k in envKeys where fastCaseInsensitiveContains(k, lowerNeedle: q) { return true } }
        if let cfKeys = it.customFieldKeys { for k in cfKeys where fastCaseInsensitiveContains(k, lowerNeedle: q) { return true } }
        return false
    }
    private var filteredItems: [VaultItemSummary] {
        let q = query.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return hub.vaultItems.filter { it in
            if filter != .all && it.kind != filter.rawValue { return false }
            guard !q.isEmpty else { return true }
            return Self.matchesVaultQuery(it, lowerQuery: q)
        }
    }
    private var hasRevealedTimeBasedOtp: Bool { revealedMap.values.contains { $0.isTimeBasedOtp } }
    var body: some View {
        Group {
            if !hub.isConnected {
                Section { Text(hub.t("notConnectedHost")).foregroundStyle(p.mute) }
            } else if !hub.vaultSupported {
                Section { Label(hub.t("vaultNotSupported"), systemImage: "info.circle").foregroundStyle(p.mute) }
            } else if isVaultAccessLocked {
                vaultLockedSection
            } else {
                overviewSection
                itemsSection
                movedHintsSection
            }
        }
        .onAppear {
            syncVaultLockState()
            if AppleCredentialExchangeCoordinator.shared.shouldAutoOpenImportSheet {
                activeSheet = .importItems
            }
        }
        .onChange(of: AppleCredentialExchangeCoordinator.shared.shouldAutoOpenImportSheet) { _, shouldOpen in
            if shouldOpen && hub.isConnected && hub.vaultSupported && !isVaultAccessLocked {
                activeSheet = .importItems
            }
        }
        .onChange(of: hub.activeServerId) { _, _ in
            clearAllRevealedItems()
            selectMode = false
            selectedIds = []
        }
        .onChange(of: hub.vaultItems) { _, nextItems in
            guard !selectedIds.isEmpty else { return }
            let valid = Set(nextItems.map(\.id))
            let pruned = selectedIds.filter { valid.contains($0) }
            if pruned.count != selectedIds.count {
                selectedIds = pruned
            }
        }
        .onChange(of: hub.vaultBiometricLockEnabled) { _, _ in
            syncVaultLockState()
        }
        .onReceive(NotificationCenter.default.publisher(for: VaultBiometricGuard.willResignActiveNotification)) { _ in
            guard hub.vaultBiometricLockEnabled,
                  !vaultGate.isAuthenticating,
                  !VaultBiometricGuard.isAuthenticating else { return }
            isAppActive = false
            VaultBiometricGuard.invalidateSession()
            vaultGate.handleWillResignActive()
            clearAllRevealedItems()
        }
        .onReceive(NotificationCenter.default.publisher(for: VaultBiometricGuard.didBecomeActiveNotification)) { _ in
            isAppActive = true
            syncVaultLockState()
        }
        .task(id: "\(hub.isConnected)|\(hub.vaultSupported)|\(isVaultAccessLocked)|\(scenePhase == .active)|\(isAppActive)") {
            guard hub.isConnected, hub.vaultSupported, isVaultAccessLocked, scenePhase == .active, isAppActive else { return }
            await autoUnlockVaultAccessIfNeeded()
        }
        .task(id: "\(hub.isConnected)|\(hub.activeServerId ?? "")|\(hub.authToken)|\(hub.vaultRefreshSeq)") {
            guard hub.isConnected, hub.vaultSupported else { return }
            syncVaultLockState()
            guard !isVaultAccessLocked else { return }
            await hub.refreshVault(quiet: !hub.vaultItems.isEmpty)
        }
        .task(id: "\(hasRevealedTimeBasedOtp)|\(hub.isConnected)|\(isVaultAccessLocked)|\(scenePhase == .active)|\(isAppActive)") {
            guard hasRevealedTimeBasedOtp, hub.isConnected, !isVaultAccessLocked, scenePhase == .active, isAppActive else { return }
            while !Task.isCancelled && hasRevealedTimeBasedOtp {
                let now = Date().timeIntervalSinceReferenceDate
                otpNowSeconds = now
                refreshExpiredOTPs(at: now)
                try? await Task.sleep(for: .seconds(1))
            }
        }
        .sheet(item: $activeSheet) { route in sheetView(for: route) }
        .fileExporter(isPresented: $showExporter, document: exportDoc, contentType: exportContentType, defaultFilename: exportFilename) { result in
            if case .success = result { error = ""; saved = hub.t("vaultExportedToast") } else if case let .failure(err) = result { error = err.localizedDescription }
        }
    }
    private func syncVaultLockState() {
        vaultGate.syncLockState(
            lockEnabled: hub.vaultBiometricLockEnabled,
            isSessionUnlocked: VaultBiometricGuard.isSessionUnlocked
        )
    }

    private func autoUnlockVaultAccessIfNeeded() async {
        let result = await vaultGate.autoUnlockIfNeeded(
            reason: hub.t("vaultBiometricRevealReason"),
            lockEnabled: hub.vaultBiometricLockEnabled,
            isSessionUnlocked: VaultBiometricGuard.isSessionUnlocked,
            cancelledMessage: hub.t("vaultBiometricRevealReason") + " (" + hub.t("cancel") + ")",
            authenticate: { reason in
                await VaultBiometricGuard.authenticate(reason: reason)
            }
        )
        await handleVaultUnlockResult(result)
    }

    private func unlockVaultAccess() async {
        let result = await vaultGate.unlock(
            reason: hub.t("vaultBiometricRevealReason"),
            lockEnabled: hub.vaultBiometricLockEnabled,
            isSessionUnlocked: VaultBiometricGuard.isSessionUnlocked,
            cancelledMessage: hub.t("vaultBiometricRevealReason") + " (" + hub.t("cancel") + ")",
            authenticate: { reason in
                await VaultBiometricGuard.authenticate(reason: reason)
            }
        )
        await handleVaultUnlockResult(result)
    }

    private func handleVaultUnlockResult(_ result: PebbleVaultAccessGate.Result) async {
        if result == .unlocked {
            biometricAuthError = ""
            if let loadErr = await hub.refreshVault(quiet: !hub.vaultItems.isEmpty) {
                error = loadErr
            }
        } else if result == .cancelled,
                  let authMsg = VaultBiometricGuard.lastAuthErrorMessage,
                  !authMsg.isEmpty {
            vaultGate.authError = authMsg
        }
    }

    private var vaultLockedSection: some View {
        let biometry = VaultBiometricGuard.availableBiometry
        return Section {
            VStack(spacing: 12) {
                Image(systemName: biometry.systemImage)
                    .font(AppFont.font(.hero, weight: .medium))
                    .foregroundStyle(p.accent)
                    .accessibilityHidden(true)

                Text(hub.t("vaultBiometricLock"))
                    .font(AppFont.font(.cardTitle, weight: .semibold))
                    .foregroundStyle(p.text)

                Text(hub.t("vaultBiometricRevealReason"))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                    .multilineTextAlignment(.center)
                    .frame(maxWidth: 340)

                if let error = vaultGate.authError, !error.isEmpty {
                    Text(error)
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.danger)
                        .multilineTextAlignment(.center)
                        .frame(maxWidth: 340)
                }

                Button {
                    Task { await unlockVaultAccess() }
                } label: {
                    Label(
                        vaultGate.hasAttemptedVerification
                            ? hub.t("retry")
                            : hub.t("vaultUnlockAction"),
                        systemImage: biometry.systemImage
                    )
                }
                .buttonStyle(.borderedProminent)
                .tint(p.accent)
                .hubProminentForeground(disabled: vaultGate.isAuthenticating)
                .controlSize(platformControlSize)
                .disabled(vaultGate.isAuthenticating)
            }
            .frame(maxWidth: .infinity)
            .padding(.vertical, 20)
        }
    }

    private var movedHintsSection: some View {
        Section {
            Button {
                router.selectSettingsTab(.local)
            } label: {
                HStack(spacing: 8) {
                    Text(hub.t("vaultBiometricMovedHint"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.text2)
                        .multilineTextAlignment(.leading)
                    Spacer(minLength: 8)
                    Image(systemName: "chevron.right")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(p.mute)
                        .accessibilityHidden(true)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .contentShape(Rectangle())
            }
            .buttonStyle(.borderless)
            Button {
                let selfId = (hub.serverInfo?.hostId ?? hub.clusterStatus?.selfHostId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                router.openDeviceHost(selfId.isEmpty ? "self" : selfId, subTab: .maintenance)
            } label: {
                HStack(spacing: 8) {
                    Text(hub.t("vaultBridgeMovedHint"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.text2)
                        .multilineTextAlignment(.leading)
                    Spacer(minLength: 8)
                    Image(systemName: "chevron.right")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(p.mute)
                        .accessibilityHidden(true)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .contentShape(Rectangle())
            }
            .buttonStyle(.borderless)
        } footer: {
            if !biometricAuthError.isEmpty {
                Text(biometricAuthError).foregroundStyle(p.danger)
            }
        }
    }

    private var overviewSection: some View {
        Section {
            VStack(alignment: .leading, spacing: 12) {
                HStack(alignment: .firstTextBaseline, spacing: 8) { Text(hub.t("vaultTitle")).font(AppFont.font(.cardTitle, weight: .semibold)).foregroundStyle(p.text); Spacer(); Text(hub.t("vaultCount", ["n": hub.vaultItems.count])).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.mute) }
                FlowLayout(spacing: 8) {
                    Button { let defaultCat: VaultFormCategory = switch filter { case .ssh_key: .ssh_key; case .system_key: .api_env; case .passkey: .passkey; case .personal_info: .personal_info; case .all, .website_login: .website_login }; activeSheet = .create(defaultCat) } label: { Label(hub.t("vaultAdd"), systemImage: "plus").hubProminentForeground() }.buttonStyle(.borderedProminent).tint(p.accent)
                    .controlSize(platformControlSize)
                    Button { activeSheet = .dedupWizard } label: { Label(hub.t("vaultDedupFindBtn"), systemImage: "wand.and.stars") }.buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .disabled(hub.vaultItems.count < 2)
                    Button {
                        if selectMode {
                            selectMode = false
                            selectedIds = []
                        } else {
                            selectMode = true
                        }
                    } label: {
                        Label(selectMode ? hub.t("vaultDedupSelectDoneBtn") : hub.t("vaultDedupSelectBtn"), systemImage: selectMode ? "checkmark.circle.fill" : "checklist")
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .disabled(hub.vaultItems.count < 2 && !selectMode)
                    Button { activeSheet = .importItems } label: { Label(hub.t("vaultImport"), systemImage: "square.and.arrow.down") }.buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    Button { Task { await openExportWithAuth() } } label: { Label(hub.t("vaultExport"), systemImage: "square.and.arrow.up") }.buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .disabled(hub.vaultItems.isEmpty)
                    Button { Task { await hub.refreshVault(quiet: false) } } label: { HubLoadingLabel(loading: hub.vaultLoading) { Label(hub.t("refresh"), systemImage: "arrow.clockwise") } }.buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .disabled(hub.vaultLoading)
                }
                if selectMode {
                    HubAdaptiveBannerRow {
                        VStack(alignment: .leading, spacing: 2) {
                            Text(hub.t("vaultDedupSelectedCount", ["n": selectedIds.count]))
                                .font(AppFont.font(.secondary, weight: .semibold))
                                .foregroundStyle(p.text)
                            Text(hub.t("vaultDedupSelectHint"))
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.mute)
                        }
                    } actions: {
                        Button {
                            guard selectedItems.count >= 2 else { return }
                            activeSheet = .manualMerge(selectedItems)
                        } label: {
                            Text(hub.t("vaultDedupMergeSelectedBtn", ["n": selectedItems.count]))
                                .hubProminentForeground(disabled: selectedItems.count < 2)
                        }
                        .buttonStyle(.borderedProminent)
                        .tint(p.accent)
                        .controlSize(platformControlSize)
                        .disabled(selectedItems.count < 2)

                        Button(hub.t("cancel")) {
                            selectMode = false
                            selectedIds = []
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                    }
                    .padding(10)
                    .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                }
                HubOptionGrid(
                    selection: $filter,
                    options: [
                        (.all, hub.t("vaultFilterAll")),
                        (.personal_info, hub.t("vaultFilterPersonal")),
                        (.system_key, hub.t("vaultFilterSystem")),
                        (.ssh_key, hub.t("vaultFilterSsh")),
                        (.website_login, hub.t("vaultFilterLogin")),
                        (.passkey, hub.t("vaultFilterPasskey")),
                    ],
                    columns: 3
                )
                if !compact {
                    HubSearchBar(text: $query, placeholder: hub.t("vaultSearchPh"))
                }
            }.padding(.vertical, 2)
        } footer: { Text(hub.t("vaultDesc")) }
    }
    @ViewBuilder private var itemsSection: some View {
        if hub.vaultLoading && hub.vaultItems.isEmpty {
            Section {
                HStack(spacing: 10) {
                    ProgressView().controlSize(platformInlineProgressControlSize)
                    Text(hub.t("loading")).font(AppFont.font(.secondary)).foregroundStyle(p.mute)
                }
            }
        } else if hub.vaultItems.isEmpty {
            Section {
                VStack(alignment: .leading, spacing: 6) {
                    Label(hub.t("vaultEmptyTitle"), systemImage: "key.horizontal").font(AppFont.font(.body, weight: .semibold)).foregroundStyle(p.text)
                    Text(hub.t("vaultEmptyDesc")).font(AppFont.font(.caption)).foregroundStyle(p.mute).fixedSize(horizontal: false, vertical: true)
                }.padding(.vertical, 4)
            }
        } else {
            let items = filteredItems
            if items.isEmpty { Section { Text(hub.t("vaultEmptyFiltered")).font(AppFont.font(.secondary)).foregroundStyle(p.mute) } } else {
                Section {
                    ForEach(items) { item in vaultItemRow(item) }
                }
            }
        }
    }
    private func categoryLabel(for item: VaultItemSummary) -> String { switch item.kind { case "ssh_key": return hub.t("vaultKindSshKey"); case "website_login": return hub.t("vaultKindWebsiteLogin"); case "passkey": return hub.t("vaultKindPasskey"); case "personal_info": return hub.t("vaultKindPersonalInfo"); default: return item.subkind == "os_password" ? hub.t("vaultKindOsPassword") : hub.t("vaultKindApiEnv") } }; private func categoryIcon(for item: VaultItemSummary) -> String { switch item.kind { case "ssh_key": return "terminal"; case "website_login": return "globe"; case "passkey": return "person.badge.key"; case "personal_info": return "person.text.rectangle"; default: return item.subkind == "os_password" ? "desktopcomputer" : "slider.horizontal.3" } }
    private func externalSourceLabel(_ raw: String?) -> String? {
        guard let src = raw?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased(), !src.isEmpty else { return nil }
        switch src {
        case "icloud": return hub.t("vaultImportSourceIcloud")
        case "chrome": return hub.t("vaultImportSourceChrome")
        case "edge": return hub.t("vaultImportSourceEdge")
        case "1password": return hub.t("vaultImportSource1Password")
        case "bitwarden": return hub.t("vaultImportSourceBitwarden")
        default: return src
        }
    }
    private func otpBadgeLabel(for item: VaultItemSummary) -> String? {
        guard item.hasTotp else { return nil }
        switch (item.otpType ?? "").lowercased() {
        case "hotp": return hub.t("vaultBadgeOtpHotp")
        case "steam": return hub.t("vaultBadgeOtpSteam")
        default: return hub.t("vaultBadgeTotp")
        }
    }
    private func toggleSelectItem(_ item: VaultItemSummary) {
        if let idx = selectedIds.firstIndex(of: item.id) {
            selectedIds.remove(at: idx)
            return
        }
        let check = VaultDedupHelpers.canSelectForManualMerge(
            item: item,
            selectedItems: selectedItems,
            protectedItemIds: hub.vaultProtectedItemIds
        )
        guard check.allowed else { return }
        selectedIds.append(item.id)
    }

    private func vaultItemRow(_ item: VaultItemSummary) -> some View {
        let revealed = revealedMap[item.id]
        let isProtected = !(hub.vaultProtectedItemIds[item.id] ?? "").isEmpty
        let refCount = hub.vaultBoundRefCounts[item.id] ?? 0
        let isSelected = selectedIds.contains(item.id)
        let selCheck = selectMode
            ? VaultDedupHelpers.canSelectForManualMerge(
                item: item,
                selectedItems: selectedItems,
                protectedItemIds: hub.vaultProtectedItemIds
            )
            : VaultManualMergeCheckResult(allowed: true)
        var metaParts: [String] = [categoryLabel(for: item)]
        if item.kind == "passkey" {
            if let rp = item.passkeyRpId, !rp.isEmpty { metaParts.append(rp) }
            if let user = item.username, !user.isEmpty { metaParts.append(user) }
            if let sc = item.passkeySignCount { metaParts.append(hub.t("vaultPasskeySignCount", ["count": Int(sc)])) }
        } else {
            if let otpBadge = otpBadgeLabel(for: item) { metaParts.append(otpBadge) }
            if item.hasRecoveryCodes == true { metaParts.append(hub.t("vaultBadgeRecovery")) }
            if let sub = item.subtitle, !sub.isEmpty { metaParts.append(sub) }
        }
        if let srcLabel = externalSourceLabel(item.externalSource) { metaParts.append(srcLabel) }
        if let node = item.targetNodeId, !node.isEmpty { metaParts.append(node) }
        if refCount > 0 { metaParts.append(hub.t("vaultBoundRefsCount", ["n": refCount])) }
        if let actor = item.lastUsedBy, !actor.isEmpty { metaParts.append(hub.t("vaultLastUsed", ["actor": actor])) }
        return VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .top, spacing: 8) {
                if selectMode {
                    Button {
                        toggleSelectItem(item)
                    } label: {
                        Image(systemName: isSelected ? "checkmark.circle.fill" : "circle")
                            .font(AppFont.font(.body, weight: .semibold))
                            .foregroundStyle(isSelected ? p.accent : (selCheck.allowed ? p.mute : p.s2))
                            .hubTouchTarget()
                    }
                    .buttonStyle(.borderless)
                    .disabled(!selCheck.allowed)
                    .accessibilityLabel(hub.t("vaultDedupSelectItemAria", ["title": item.title]))
                    .help(hub.t("vaultDedupSelectItemAria", ["title": item.title]))
                }
                Image(systemName: categoryIcon(for: item)).font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(p.text2).padding(.top, 2).accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 3) {
                    HStack(alignment: .firstTextBaseline, spacing: 6) {
                        Text(item.title).font(AppFont.font(.body, weight: .semibold)).foregroundStyle(p.text).lineLimit(1)
                        if isProtected {
                            Tag(text: hub.t("vaultSystemManagedBadge"), bg: p.s1, fg: p.busyInk)
                        }
                        Spacer(minLength: 4)
                        StatusIndicator(text: item.autoApprove ? hub.t("vaultBadgeAuto") : hub.t("vaultBadgeConfirm"), color: item.autoApprove ? p.sageInk : p.mute, showDot: item.autoApprove)
                    }
                    Text(metaParts.joined(separator: " · ")).font(AppFont.font(.caption)).foregroundStyle(p.mute).lineLimit(2)
                    if selectMode && !selCheck.allowed, let reason = selCheck.reason {
                        Text(reason == .protectedConflict ? hub.t("vaultDedupProtectedConflictDisabled") : hub.t("vaultDedupCrossKindDisabled"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.busyInk)
                    }
                }
            }
            if !selectMode {
                FlowLayout(spacing: 8) {
                    if item.kind == "ssh_key", let pub = item.sshPublicKey, !pub.isEmpty {
                        Button(hub.t("vaultCopyPub")) { copyValue(pub) }.buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                    }
                    Button { Task { await toggleReveal(item) } } label: { HubLoadingLabel(loading: revealingId == item.id) { Text(revealed != nil ? hub.t("vaultHide") : hub.t("vaultReveal")) } }.buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .disabled(revealingId == item.id)
                    Button(hub.t("vaultActionEdit")) { activeSheet = .edit(item) }.buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    Button(role: .destructive) { confirm = ConfirmItem(title: hub.t("vaultDeleteConfirmTitle"), message: hub.t("vaultDeleteConfirmBody", ["title": item.title]), destructive: true) { await performDelete(item) } } label: { Text(hub.t("vaultActionDelete")) }.buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                }
                if let rev = revealed { revealedDetailBox(rev) }
            }
        }.padding(.vertical, 4)
    }
    private func revealedDetailBox(_ rev: VaultRevealedItem) -> some View {
        let activeOtpType = rev.normalizedOtpType
        return VStack(alignment: .leading, spacing: 8) {
            if let code = rev.totpCode, !code.isEmpty {
                otpDetailLine(rev, activeOtpType: activeOtpType, code: code)
            }
            if let pw = rev.secret.password, !pw.isEmpty { secretLine(label: hub.t("vaultFieldPassword"), value: pw, copyTitle: hub.t("copy")) }
            if let codes = rev.secret.recoveryCodes, !codes.isEmpty { secretLine(label: hub.t("vaultFieldRecoveryCodes"), value: codes.joined(separator: "\n"), copyTitle: hub.t("copy")) }
            if rev.item.kind == "passkey" {
                if let rpId = rev.item.passkeyRpId, !rpId.isEmpty { secretLine(label: hub.t("vaultFieldPasskeyRpId"), value: rpId, copyTitle: hub.t("copy")) }
                if let credId = rev.item.passkeyCredentialId, !credId.isEmpty { secretLine(label: hub.t("vaultPasskeyCredId"), value: credId, copyTitle: hub.t("copy")) }
                if let pkPriv = rev.secret.passkeyPrivateKey, !pkPriv.isEmpty {
                    let preview = firstTwoLinesPreview(pkPriv)
                    HStack(alignment: .center, spacing: 8) {
                        VStack(alignment: .leading, spacing: 2) { Text(hub.t("vaultFieldPasskeyPrivateKey")).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.mute); Text(preview).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.text).lineLimit(1) }; Spacer(minLength: 4)
                        Button(hub.t("copy")) { copyValue(pkPriv) }.buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                    }
                }
            }
            if let env = rev.secret.env, !env.isEmpty { ForEach(env.keys.sorted(), id: \.self) { k in secretLine(label: k, value: env[k] ?? "", copyTitle: hub.t("copy")) } }
            if let cf = rev.secret.customFields, !cf.isEmpty { ForEach(cf.keys.sorted(), id: \.self) { k in secretLine(label: k, value: cf[k] ?? "", copyTitle: hub.t("copy")) } }
            if let pub = rev.item.sshPublicKey, !pub.isEmpty { secretLine(label: hub.t("vaultPublicKey"), value: pub, copyTitle: hub.t("copy")) }
            if let priv = rev.secret.privateKey, !priv.isEmpty {
                let preview = firstTwoLinesPreview(priv)
                HStack(alignment: .center, spacing: 8) {
                    VStack(alignment: .leading, spacing: 2) { Text(hub.t("vaultPrivateKey")).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.mute); Text(preview).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.text).lineLimit(1) }; Spacer(minLength: 4)
                    Button(hub.t("copy")) { copyValue(priv) }.buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                }
            }
            if let note = rev.secret.note, !note.isEmpty { Text(note).font(AppFont.font(.caption)).foregroundStyle(p.text2) }
        }.padding(.top, 6).frame(maxWidth: .infinity, alignment: .leading)
    }
    @ViewBuilder
    private func otpDetailLine(_ rev: VaultRevealedItem, activeOtpType: String, code: String) -> some View {
        if activeOtpType == "hotp" {
            let label = hub.t("vaultOtpHotpLabel", ["counter": Int(clamping: rev.resolvedOtpCounter)])
            let advancing = advancingOtpId == rev.item.id
            VStack(alignment: .leading, spacing: 6) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(label)
                        .font(AppFont.font(.caption, weight: .medium))
                        .monospacedDigit()
                        .pebbleNumericTransition()
                        .foregroundStyle(p.mute)
                        .animation(PebbleMotion.resolved(PebbleMotion.view, reduceMotion: reduceMotion), value: label)
                    Text(code)
                        .font(AppFont.font(.body, weight: .semibold, design: .monospaced))
                        .monospacedDigit()
                        .pebbleNumericTransition()
                        .foregroundStyle(p.text)
                        .lineLimit(2)
                        .textSelection(.enabled)
                        .animation(PebbleMotion.resolved(PebbleMotion.view, reduceMotion: reduceMotion), value: code)
                }
                FlowLayout(spacing: 8) {
                    Button {
                        Task { await advanceHotp(rev.item) }
                    } label: {
                        HubLoadingLabel(loading: advancing) {
                            Text(hub.t("vaultOtpNextBtn"))
                        }
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .disabled(advancing)
                    Button(hub.t("vaultCopyTotp")) { copyValue(code) }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                }
            }
        } else {
            let anchor = otpAnchors[rev.item.id]
            let remainingSec = anchor?.remainingSeconds(at: otpNowSeconds) ?? (rev.totpRemainingSec ?? 0)
            let progress = anchor?.progress(at: otpNowSeconds) ?? min(1.0, max(0.0, Double(remainingSec) / Double(rev.resolvedOtpPeriod)))
            let isLow = remainingSec <= 5
            let isRefreshing = refreshingOtpIds.contains(rev.item.id)
            let label = activeOtpType == "steam"
                ? hub.t("vaultOtpSteamLive", ["seconds": remainingSec])
                : hub.t("vaultTotpLive", ["seconds": remainingSec])
            HStack(alignment: .center, spacing: 8) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(label)
                        .font(AppFont.font(.caption, weight: .medium))
                        .monospacedDigit()
                        .pebbleNumericTransition()
                        .foregroundStyle(isLow ? p.danger : p.mute)
                        .animation(PebbleMotion.resolved(PebbleMotion.fast, reduceMotion: reduceMotion), value: isLow)
                        .animation(PebbleMotion.resolved(PebbleMotion.view, reduceMotion: reduceMotion), value: label)
                    HStack(alignment: .center, spacing: 6) {
                        ZStack {
                            Circle()
                                .stroke(p.s2, lineWidth: 2)
                            Circle()
                                .trim(from: 0, to: CGFloat(progress))
                                .stroke(isLow ? p.danger : p.accent, style: StrokeStyle(lineWidth: 2, lineCap: .round))
                                .rotationEffect(.degrees(-90))
                                .animation(PebbleMotion.resolved(PebbleMotion.view, reduceMotion: reduceMotion), value: progress)
                        }
                        .frame(width: 14, height: 14)
                        .accessibilityHidden(true)
                        Text(code)
                            .font(AppFont.font(.body, weight: .semibold, design: .monospaced))
                            .monospacedDigit()
                            .pebbleNumericTransition()
                            .foregroundStyle(p.text)
                            .lineLimit(2)
                            .textSelection(.enabled)
                            .animation(PebbleMotion.resolved(PebbleMotion.view, reduceMotion: reduceMotion), value: code)
                        if isRefreshing {
                            ProgressView()
                                .controlSize(platformInlineProgressControlSize)
                        }
                    }
                }
                Spacer(minLength: 4)
                Button(hub.t("vaultCopyTotp")) { copyValue(code) }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
            }
        }
    }
    private func secretLine(label: String, value: String, copyTitle: String, emphasize: Bool = false) -> some View {
        HStack(alignment: .center, spacing: 8) {
            VStack(alignment: .leading, spacing: 2) {
                Text(label)
                    .font(AppFont.font(.caption, weight: .medium))
                    .monospacedDigit()
                    .pebbleNumericTransition()
                    .foregroundStyle(p.mute)
                    .animation(emphasize ? PebbleMotion.resolved(PebbleMotion.view, reduceMotion: reduceMotion) : nil, value: label)
                Text(value)
                    .font(AppFont.font(emphasize ? .body : .caption, weight: emphasize ? .semibold : .regular, design: .monospaced))
                    .monospacedDigit()
                    .pebbleNumericTransition()
                    .foregroundStyle(p.text)
                    .lineLimit(2)
                    .textSelection(.enabled)
                    .animation(emphasize ? PebbleMotion.resolved(PebbleMotion.view, reduceMotion: reduceMotion) : nil, value: value)
            }
            Spacer(minLength: 4)
            Button(copyTitle) { copyValue(value) }.buttonStyle(.bordered)
            .controlSize(platformControlSize)
        }
    }
    @ViewBuilder private func sheetView(for route: VaultSheetRoute) -> some View {
        switch route {
        case let .create(cat):
            VaultEditorSheet(
                initialCategory: cat,
                editingItem: nil,
                onSaved: { created, toastMessage in
                    activeSheet = nil
                    error = ""
                    saved = toastMessage
                    if created.kind == "ssh_key", !(created.sshPublicKey ?? "").isEmpty { Task { if let rev = try? await hub.revealVaultItem(id: created.id) { storeRevealedItem(rev) } } }
                },
                onClose: { activeSheet = nil }
            )
            .hubSheetFrame(width: 540, height: 640)
        case let .edit(item):
            VaultEditorSheet(
                initialCategory: .website_login,
                editingItem: item,
                onSaved: { updated, toastMessage in
                    activeSheet = nil
                    clearRevealedItem(id: updated.id)
                    error = ""
                    saved = toastMessage
                },
                onClose: { activeSheet = nil }
            )
            .hubSheetFrame(width: 540, height: 640)
        case .importItems:
            VaultImportSheet(
                onImported: { res in
                    activeSheet = nil
                    error = ""
                    saved = hub.t("vaultImportSuccess", ["added": res.added, "updated": res.updated, "skipped": res.skipped])
                },
                onClose: { activeSheet = nil }
            )
            .hubSheetFrame(width: 560, height: 640)
        case .exportItems:
            VaultExportSheet(
                onExported: { res in
                    activeSheet = nil
                    exportFilename = res.filename.isEmpty ? "backup.pebble-vault" : res.filename
                    exportContentType = res.format == "cxf" ? .json : .plainText
                    exportDoc = VaultTextExportDocument(text: res.content)
                    showExporter = true
                },
                onClose: { activeSheet = nil }
            )
            .hubSheetFrame(width: 480, height: 420)
        case .dedupWizard:
            VaultDedupWizardSheet(
                onClose: { activeSheet = nil },
                onToast: { msg in
                    error = ""
                    saved = msg
                }
            )
            .hubSheetFrame(width: 600, height: 660)
        case let .manualMerge(items):
            VaultMergeCompareSheet(
                items: items,
                canIgnore: false,
                protectedItemIds: hub.vaultProtectedItemIds,
                boundRefCounts: hub.vaultBoundRefCounts,
                onClose: { activeSheet = nil },
                onMerged: { res in
                    activeSheet = nil
                    selectMode = false
                    selectedIds = []
                    error = ""
                    saved = VaultDedupHelpers.mergeSuccessToast(res, translate: { hub.t($0, $1) })
                }
            )
            .hubSheetFrame(width: 600, height: 660)
        }
    }
    private func openExportWithAuth() async {
        if hub.vaultBiometricLockEnabled {
            let ok = await VaultBiometricGuard.authenticate(reason: hub.t("vaultBiometricRevealReason"))
            guard ok else {
                biometricAuthError = hub.t("vaultBiometricCancelled")
                return
            }
            biometricAuthError = ""
        }
        activeSheet = .exportItems
    }

    private func storeRevealedItem(_ rev: VaultRevealedItem, at now: TimeInterval = Date().timeIntervalSinceReferenceDate) {
        revealedMap[rev.item.id] = rev
        if rev.isTimeBasedOtp {
            let rem = rev.totpRemainingSec ?? rev.resolvedOtpPeriod
            otpAnchors[rev.item.id] = VaultOTPCountdownAnchor(
                initialRemainingSec: rem,
                period: rev.resolvedOtpPeriod,
                fetchedAtSeconds: now
            )
        } else {
            otpAnchors.removeValue(forKey: rev.item.id)
        }
        otpNowSeconds = now
    }

    private func clearRevealedItem(id: String) {
        revealedMap.removeValue(forKey: id)
        otpAnchors.removeValue(forKey: id)
        refreshingOtpIds.remove(id)
        if advancingOtpId == id {
            advancingOtpId = nil
        }
    }

    private func clearAllRevealedItems() {
        revealedMap.removeAll()
        otpAnchors.removeAll()
        refreshingOtpIds.removeAll()
        advancingOtpId = nil
    }

    private func refreshExpiredOTPs(at now: TimeInterval) {
        let dueIds = revealedMap.compactMap { id, rev -> String? in
            guard rev.isTimeBasedOtp, !refreshingOtpIds.contains(id) else { return nil }
            let needs = otpAnchors[id]?.needsRefresh(at: now) ?? true
            return needs ? id : nil
        }
        for id in dueIds {
            refreshingOtpIds.insert(id)
            Task { @MainActor in
                defer { refreshingOtpIds.remove(id) }
                do {
                    let res = try await hub.fetchVaultOTP(itemId: id, advanceCounter: false)
                    guard let current = revealedMap[id] else { return }
                    let doneAt = Date().timeIntervalSinceReferenceDate
                    let updated = current.applyingOTPResult(res, advancedCounter: false)
                    PebbleMotion.withMotion(PebbleMotion.view, reduceMotion: reduceMotion) {
                        revealedMap[id] = updated
                    }
                    let rem = res.remainingSec ?? updated.resolvedOtpPeriod
                    otpAnchors[id] = VaultOTPCountdownAnchor(
                        initialRemainingSec: rem,
                        period: res.period ?? updated.resolvedOtpPeriod,
                        fetchedAtSeconds: doneAt,
                        retryAfterSeconds: rem <= 0 ? doneAt + 1.0 : nil
                    )
                    otpNowSeconds = doneAt
                } catch {
                    guard revealedMap[id] != nil else { return }
                    let failAt = Date().timeIntervalSinceReferenceDate
                    let period = otpAnchors[id]?.period ?? revealedMap[id]?.resolvedOtpPeriod ?? 30
                    otpAnchors[id] = VaultOTPCountdownAnchor(
                        initialRemainingSec: 0,
                        period: period,
                        fetchedAtSeconds: failAt,
                        retryAfterSeconds: failAt + 2.0
                    )
                }
            }
        }
    }

    private func advanceHotp(_ item: VaultItemSummary) async {
        guard advancingOtpId != item.id else { return }
        advancingOtpId = item.id
        defer {
            if advancingOtpId == item.id {
                advancingOtpId = nil
            }
        }
        do {
            let res = try await hub.fetchVaultOTP(itemId: item.id, advanceCounter: true)
            if let current = revealedMap[item.id] {
                let updated = current.applyingOTPResult(res, advancedCounter: true)
                PebbleMotion.withMotion(PebbleMotion.view, reduceMotion: reduceMotion) {
                    revealedMap[item.id] = updated
                }
            }
            error = ""
            await hub.refreshVault(quiet: true)
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func copyValue(_ val: String) { guard !val.isEmpty else { return }; copyToClipboard(val); error = ""; saved = hub.t("copied") }; private func toggleReveal(_ item: VaultItemSummary) async { if revealedMap[item.id] != nil { clearRevealedItem(id: item.id); return }; if hub.vaultBiometricLockEnabled { let ok = await VaultBiometricGuard.authenticate(reason: hub.t("vaultBiometricRevealReason")); guard ok else { biometricAuthError = hub.t("vaultBiometricCancelled"); return }; biometricAuthError = "" }; revealingId = item.id; defer { revealingId = nil }; do { let rev = try await hub.revealVaultItem(id: item.id); storeRevealedItem(rev) } catch { self.error = error.localizedDescription } }; private func performDelete(_ item: VaultItemSummary) async { do { try await hub.deleteVaultItem(id: item.id); clearRevealedItem(id: item.id); error = ""; saved = hub.t("vaultDeletedToast") } catch { self.error = error.localizedDescription } }
}

struct SettingsVaultBridgeSection: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var peerId: String? = nil
    var disabled: Bool = false
    @Binding var saved: String
    @Binding var error: String

    @State private var status: VaultStatus? = nil
    @State private var updatingConfig = false
    @State private var installingAgent = false
    @State private var agentInstallInfo: VaultInstallAgentResult? = nil

    private var isSelfHost: Bool {
        (peerId ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    private var effectiveStatus: VaultStatus? {
        status ?? (isSelfHost ? hub.vaultStatus : nil)
    }

    var body: some View {
        if hub.vaultSupported {
            Section {
                Toggle(isOn: Binding(
                    get: { effectiveStatus?.externalAgentEnabled ?? true },
                    set: { enabled in Task { await toggleConfig(external: enabled, sshSock: nil) } }
                )) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(hub.t("vaultExternalToggle")).font(AppFont.font(.body)).foregroundStyle(p.text)
                        Text(hub.t("vaultExternalToggleDesc")).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                    }
                }
                .tint(p.sageInk)
                .controlSize(platformSwitchControlSize)
                .disabled(disabled || updatingConfig)

                Toggle(isOn: Binding(
                    get: { effectiveStatus?.sshAgentSockEnabled ?? false },
                    set: { enabled in Task { await toggleConfig(external: nil, sshSock: enabled) } }
                )) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(hub.t("vaultSshAgentToggle")).font(AppFont.font(.body)).foregroundStyle(p.text)
                        if let sock = effectiveStatus?.sshAgentSockPath, !sock.isEmpty, effectiveStatus?.sshAgentSockEnabled == true {
                            Text("SSH_AUTH_SOCK=\(sock)").font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.mute)
                        } else {
                            Text(hub.t("vaultSshAgentDesc")).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                        }
                    }
                }
                .tint(p.sageInk)
                .controlSize(platformSwitchControlSize)
                .disabled(disabled || updatingConfig)

                Button { Task { await runInstallAgent() } } label: {
                    HStack(spacing: 8) {
                        HubLoadingLabel(loading: installingAgent) { Label(hub.t("vaultInstallAgentBtn"), systemImage: "terminal") }
                        Spacer(minLength: 8)
                        Image(systemName: "chevron.right").font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.mute).accessibilityHidden(true)
                    }
                }
                .disabled(disabled || installingAgent)

                if let info = agentInstallInfo {
                    VStack(alignment: .leading, spacing: 6) {
                        HStack {
                            Text(hub.t("vaultMcpSnippetLabel")).font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.text2)
                            Spacer()
                            Button(hub.t("copy")) {
                                copyToClipboard(info.mcpConfigJson)
                                saved = hub.t("copied")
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
                Text(hub.t("vaultExternalTitle")).font(AppFont.sectionHeader)
            } footer: {
                Text(hub.t("vaultExternalDesc"))
            }
            .task(id: "\(hub.isConnected)|\(peerId ?? "self")|\(disabled)") {
                guard hub.isConnected, !disabled else { return }
                agentInstallInfo = nil
                if let st = try? await hub.fetchVaultStatus(peerId: peerId) {
                    status = st
                }
            }
        }
    }

    private func toggleConfig(external: Bool?, sshSock: Bool?) async {
        guard !updatingConfig else { return }
        updatingConfig = true
        defer { updatingConfig = false }
        do {
            status = try await hub.updateVaultConfig(externalAgentEnabled: external, sshAgentSockEnabled: sshSock, peerId: peerId, pinScope: .settings)
            error = ""
        } catch {
            self.error = hub.ownerAuthErrorText(error, fallback: hub.t("saveFailed"))
        }
    }

    private func runInstallAgent() async {
        guard !installingAgent else { return }
        installingAgent = true
        defer { installingAgent = false }
        do {
            agentInstallInfo = try await hub.installVaultExternalAgent(peerId: peerId)
            error = ""
            saved = hub.t("vaultInstallAgentDone")
            if let st = try? await hub.fetchVaultStatus(peerId: peerId) { status = st }
        } catch {
            self.error = error.localizedDescription
        }
    }
}
private struct VaultEditorSheet: View {
    @Environment(HubStore.self) private var hub; @Environment(\.palette) private var p; var initialCategory: VaultFormCategory
    var editingItem: VaultItemSummary?
    var onSaved: (VaultItemSummary, String) -> Void; var onClose: () -> Void
    @State private var category: VaultFormCategory = .website_login; @State private var title = ""; @State private var url = ""; @State private var username = ""; @State private var password = ""; @State private var totpSecret = ""; @State private var otpType = "totp"; @State private var recoveryCodesText = ""
    @State private var passkeyRpId = ""; @State private var passkeyRpName = ""; @State private var passkeyAlgorithm = -7; @State private var generatePasskey = true; @State private var passkeyPrivateKey = ""
    @State private var envText = ""; @State private var customFieldRows: [VaultCustomFieldRow] = [VaultCustomFieldRow(key: "", value: "")]; @State private var sshGenerate = true; @State private var privateKey = ""; @State private var passphrase = ""; @State private var sshHost = ""; @State private var sshPort = "22"; @State private var targetNodeId = ""; @State private var note = ""; @State private var autoApprove = true; @State private var saving = false; @State private var formError = ""
    @State private var dupConflict: VaultDuplicateDetectedPayload? = nil
    @State private var pendingCreateInput: VaultUpsertInput? = nil
    private static let customFieldPresetKeys = [
        "vaultCustomFieldPresetFullName",
        "vaultCustomFieldPresetPhone",
        "vaultCustomFieldPresetEmail",
        "vaultCustomFieldPresetIdNumber",
        "vaultCustomFieldPresetBirthDate",
        "vaultCustomFieldPresetAddress",
    ]
    private var nodeOptions: [(String, String)] { var opts: [(String, String)] = [("", hub.t("vaultAllNodes"))]; var seen = Set<String>(); if let selfHost = hub.serverInfo?.hostId, !selfHost.isEmpty { seen.insert(selfHost); opts.append((selfHost, selfHost)) }; for node in hub.nodes where !seen.contains(node.id) { seen.insert(node.id); let label = (node.name ?? "").trimmingCharacters(in: .whitespacesAndNewlines); opts.append((node.id, label.isEmpty ? node.id : label)) }; return opts }
    var body: some View {
        HubSheetScaffold(title: editingItem != nil ? hub.t("vaultEdit") : hub.t("vaultAdd"), closeTitle: hub.t("cancel"), onClose: onClose, actionTitle: saving ? hub.t("saving") : hub.t("save"), actionDisabled: saving, loading: saving, onAction: { Task { await save() } }) {
            Form {
                if !formError.isEmpty { Section { StatusText(text: formError) } }
                if editingItem == nil { Section { HubMenuPicker(title: hub.t("vaultKindLabel"), selection: $category, options: [(.website_login, hub.t("vaultKindWebsiteLogin")), (.personal_info, hub.t("vaultKindPersonalInfo")), (.passkey, hub.t("vaultKindPasskey")), (.ssh_key, hub.t("vaultKindSshKey")), (.api_env, hub.t("vaultKindApiEnv")), (.os_password, hub.t("vaultKindOsPassword"))]) } }
                Section {
                    HubFormField(label: hub.t("vaultFieldTitle")) { TextField(hub.t("vaultFieldTitlePh"), text: $title) }
                    if category == .website_login {
                        HubFormField(label: hub.t("vaultFieldUrl")) {
                            TextField("https://github.com", text: $url).noAutocap().autocorrectionDisabled()
                        }
                        HubFormField(label: hub.t("vaultFieldUsername")) { TextField("", text: $username).noAutocap().autocorrectionDisabled() }
                        HubFormField(label: hub.t("vaultFieldPassword")) { SecureField(editingItem != nil ? hub.t("vaultFieldPasswordKeepPh") : "", text: $password) }
                        HubFormField(label: hub.t("vaultFieldTotp")) { TextField(hub.t("vaultFieldTotpPh"), text: $totpSecret).monoInput() }
                        HubMenuPicker(title: hub.t("vaultFieldOtpType"), selection: $otpType, options: [("totp", hub.t("vaultOtpTypeTotp")), ("hotp", hub.t("vaultOtpTypeHotp")), ("steam", hub.t("vaultOtpTypeSteam"))])
                        HubFormField(label: hub.t("vaultFieldRecoveryCodes")) { HubMultilineTextEditor(text: $recoveryCodesText, accessibilityLabel: hub.t("vaultFieldRecoveryCodes"), monospaced: true, minHeight: 88, maxHeight: 160) }
                    }
                    if category == .passkey {
                        HubFormField(label: hub.t("vaultFieldPasskeyRpId")) { TextField("github.com", text: $passkeyRpId).noAutocap().autocorrectionDisabled() }
                        HubFormField(label: hub.t("vaultFieldPasskeyRpName")) { TextField("GitHub", text: $passkeyRpName) }
                        HubFormField(label: hub.t("vaultFieldUsername")) { TextField("", text: $username).noAutocap().autocorrectionDisabled() }
                        HubMenuPicker(title: hub.t("vaultFieldPasskeyAlgorithm"), selection: $passkeyAlgorithm, options: [(-7, "ES256 (P-256)"), (-8, "EdDSA (Ed25519)")])
                        if editingItem == nil {
                            Toggle(hub.t("vaultFieldPasskeyGenerate"), isOn: $generatePasskey).tint(p.sageInk)
                                .controlSize(platformSwitchControlSize)
                        }
                        if editingItem != nil || !generatePasskey {
                            HubFormField(label: hub.t("vaultFieldPasskeyPrivateKey")) { HubMultilineTextEditor(text: $passkeyPrivateKey, accessibilityLabel: hub.t("vaultFieldPasskeyPrivateKey"), monospaced: true, minHeight: 96, maxHeight: 180) }
                        }
                    }
                    if category == .os_password { HubMenuPicker(title: hub.t("vaultFieldTargetNode"), selection: $targetNodeId, options: nodeOptions); HubFormField(label: hub.t("vaultFieldUsername")) { TextField("", text: $username).noAutocap().autocorrectionDisabled() }; HubFormField(label: hub.t("vaultFieldPassword")) { SecureField(editingItem != nil ? hub.t("vaultFieldPasswordKeepPh") : "", text: $password) } }
                    if category == .api_env { HubMenuPicker(title: hub.t("vaultFieldTargetNode"), selection: $targetNodeId, options: nodeOptions); HubFormField(label: hub.t("vaultFieldEnvText")) { HubMultilineTextEditor(text: $envText, placeholder: hub.t("vaultFieldEnvPh"), accessibilityLabel: hub.t("vaultFieldEnvText"), monospaced: true, minHeight: 96, maxHeight: 180) } }
                    if category == .ssh_key { if editingItem == nil { HubSegmentedPicker(selection: $sshGenerate, options: [(true, hub.t("vaultFieldSshModeGen")), (false, hub.t("vaultFieldSshModeImport"))]) }; if editingItem != nil || !sshGenerate { HubFormField(label: hub.t("vaultFieldPrivateKey")) { HubMultilineTextEditor(text: $privateKey, accessibilityLabel: hub.t("vaultFieldPrivateKey"), monospaced: true, minHeight: 96, maxHeight: 180) }; HubFormField(label: hub.t("vaultFieldPassphrase")) { SecureField("", text: $passphrase) } }; HubFormField(label: hub.t("vaultFieldUsername")) { TextField("ubuntu", text: $username).noAutocap().autocorrectionDisabled() }; HubFormField(label: hub.t("vaultFieldSshHost")) { TextField("10.0.0.2", text: $sshHost).noAutocap().autocorrectionDisabled() }; HubInlineField(label: hub.t("vaultFieldSshPort")) { TextField("22", text: $sshPort).monoInput() } }
                    HubFormField(label: hub.t("vaultFieldNote")) { TextField("", text: $note) }
                }
                if category == .personal_info {
                    Section {
                        FlowLayout(spacing: 6) {
                            ForEach(Self.customFieldPresetKeys, id: \.self) { presetKey in
                                let label = hub.t(presetKey)
                                Button {
                                    addPresetField(label)
                                } label: {
                                    Text("+ \(label)")
                                }
                                .buttonStyle(.bordered)
                                .controlSize(platformControlSize)
                            }
                        }
                        if customFieldRows.isEmpty {
                            Text(hub.t("vaultCustomFieldEmptyHint"))
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.mute)
                        } else {
                            ForEach($customFieldRows) { $row in
                                HStack(alignment: .center, spacing: 8) {
                                    TextField(hub.t("vaultCustomFieldNamePh"), text: $row.key)
                                        .frame(maxWidth: 150)
                                    TextField(hub.t("vaultCustomFieldValuePh"), text: $row.value)
                                    Button(role: .destructive) {
                                        customFieldRows.removeAll { $0.id == row.id }
                                    } label: {
                                        Image(systemName: "minus.circle.fill")
                                            .foregroundStyle(p.danger)
                                    }
                                    .buttonStyle(.plain)
                                    .help(hub.t("vaultCustomFieldRemove"))
                                    .accessibilityLabel(hub.t("vaultCustomFieldRemove"))
                                }
                            }
                        }
                        Button {
                            customFieldRows.append(VaultCustomFieldRow(key: "", value: ""))
                        } label: {
                            Label(hub.t("vaultCustomFieldAdd"), systemImage: "plus.circle")
                        }
                    } header: {
                        Text(hub.t("vaultCustomFieldsLabel")).font(AppFont.sectionHeader)
                    } footer: {
                        Text(hub.t("vaultCustomFieldsHint"))
                    }
                }
                Section {
                    Toggle(hub.t("vaultAutoApprove"), isOn: $autoApprove).tint(p.sageInk)
                        .controlSize(platformSwitchControlSize)
                } footer: { Text(hub.t("vaultAutoApproveDesc")) }
                if let dup = dupConflict, let topCandidate = dup.candidates.first {
                    preWriteDuplicateSection(dup: dup, candidate: topCandidate)
                }
            }.hubForm()
        }.task { await populateInitial() }
    }
    private func preWriteDuplicateSection(dup: VaultDuplicateDetectedPayload, candidate: VaultPreWriteCandidate) -> some View {
        let t: VaultDedupHelpers.TranslateFn = { hub.t($0, $1) }
        let metaParts = [
            VaultDedupHelpers.formatMatchReason(candidate.matchReason, translate: t),
            candidate.existing.subtitle ?? "",
            (candidate.conflictFields ?? []).isEmpty
                ? ""
                : (candidate.conflictFields ?? []).map { VaultDedupHelpers.formatFieldLabel($0, translate: t) }.joined(separator: ", "),
        ].filter { !$0.isEmpty }
        let preferMergeEnrich = dup.recommendedAction == "merge_enrich"

        return Section {
            VStack(alignment: .leading, spacing: 8) {
                Label(hub.t("vaultPreWriteDupTitle"), systemImage: "exclamationmark.triangle.fill")
                    .font(AppFont.font(.secondary, weight: .semibold))
                    .foregroundStyle(p.busyInk)
                Text(hub.t("vaultPreWriteDupDesc", ["title": candidate.existing.title]))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.text)
                if !metaParts.isEmpty {
                    Text(metaParts.joined(separator: " · "))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                }
                FlowLayout(spacing: 8) {
                    if !preferMergeEnrich {
                        Button {
                            Task { await resolveCreateDuplicate(mode: "overwrite", targetId: candidate.existing.id) }
                        } label: {
                            Text(hub.t("vaultPreWriteActionOverwrite"))
                                .hubProminentForeground(disabled: saving)
                        }
                        .buttonStyle(.borderedProminent)
                        .tint(p.accent)
                        .controlSize(platformControlSize)
                        .disabled(saving)

                        Button(hub.t("vaultPreWriteActionMergeEnrich")) {
                            Task { await resolveCreateDuplicate(mode: "merge_enrich", targetId: candidate.existing.id) }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .disabled(saving)
                    } else {
                        Button(hub.t("vaultPreWriteActionOverwrite")) {
                            Task { await resolveCreateDuplicate(mode: "overwrite", targetId: candidate.existing.id) }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .disabled(saving)

                        Button {
                            Task { await resolveCreateDuplicate(mode: "merge_enrich", targetId: candidate.existing.id) }
                        } label: {
                            Text(hub.t("vaultPreWriteActionMergeEnrich"))
                                .hubProminentForeground(disabled: saving)
                        }
                        .buttonStyle(.borderedProminent)
                        .tint(p.accent)
                        .controlSize(platformControlSize)
                        .disabled(saving)
                    }

                    Button(hub.t("vaultPreWriteActionCreateNew")) {
                        Task { await resolveCreateDuplicate(mode: "create_new", targetId: nil) }
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .disabled(saving)
                }
            }
            .padding(.vertical, 4)
        }
    }
    private func addPresetField(_ label: String) {
        if customFieldRows.contains(where: { $0.key.trimmingCharacters(in: .whitespacesAndNewlines).caseInsensitiveCompare(label) == .orderedSame }) {
            return
        }
        if let idx = customFieldRows.firstIndex(where: { $0.key.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && $0.value.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }) {
            customFieldRows[idx].key = label
        } else {
            customFieldRows.append(VaultCustomFieldRow(key: label, value: ""))
        }
    }
    private func populateInitial() async {
        guard let item = editingItem else { category = initialCategory; return }
        switch item.kind {
        case "ssh_key": category = .ssh_key
        case "website_login": category = .website_login
        case "passkey": category = .passkey
        case "personal_info": category = .personal_info
        default: category = item.subkind == "os_password" ? .os_password : .api_env
        }
        title = item.title; url = item.url ?? ""; username = item.username ?? ""; sshGenerate = false; sshHost = item.sshHost ?? ""; sshPort = String(item.sshPort ?? 22); targetNodeId = item.targetNodeId ?? ""; autoApprove = item.autoApprove
        passkeyRpId = item.passkeyRpId ?? ""; passkeyRpName = item.passkeyRpName ?? ""; passkeyAlgorithm = item.passkeyAlgorithm ?? -7; generatePasskey = false
        if let ot = item.otpType, !ot.isEmpty { otpType = ot }
        if let rev = try? await hub.revealVaultItem(id: item.id) {
            password = rev.secret.password ?? ""; totpSecret = rev.secret.totpSecret ?? ""; envText = formatVaultEnvLines(rev.secret.env); privateKey = rev.secret.privateKey ?? ""; passphrase = rev.secret.passphrase ?? ""; note = rev.secret.note ?? ""
            passkeyPrivateKey = rev.secret.passkeyPrivateKey ?? ""
            recoveryCodesText = (rev.secret.recoveryCodes ?? []).joined(separator: "\n")
            if let ot = rev.secret.otpType, !ot.isEmpty { otpType = ot }
            if let cf = rev.secret.customFields, !cf.isEmpty {
                customFieldRows = cf.keys.sorted().map { VaultCustomFieldRow(key: $0, value: cf[$0] ?? "") }
            } else {
                customFieldRows = [VaultCustomFieldRow(key: "", value: "")]
            }
        }
    }
    private func save() async {
        guard !saving else { return }; formError = ""; saving = true; defer { saving = false }
        let kind: String = switch category { case .website_login: "website_login"; case .personal_info: "personal_info"; case .passkey: "passkey"; case .ssh_key: "ssh_key"; case .api_env, .os_password: "system_key" }
        let subkind: String? = switch category { case .api_env, .os_password: category.rawValue; default: nil }
        var input = VaultUpsertInput(kind: kind, subkind: subkind, title: title.trimmingCharacters(in: .whitespacesAndNewlines), note: note, targetNodeId: targetNodeId.trimmingCharacters(in: .whitespacesAndNewlines), autoApprove: autoApprove)
        switch category {
        case .website_login:
            input.url = url.trimmingCharacters(in: .whitespacesAndNewlines)
            input.username = username.trimmingCharacters(in: .whitespacesAndNewlines)
            if editingItem == nil || !password.isEmpty { input.password = password }
            input.totpSecret = totpSecret.trimmingCharacters(in: .whitespacesAndNewlines)
            input.otpType = otpType
            let codes = parseRecoveryCodes(recoveryCodesText)
            if !codes.isEmpty || editingItem != nil { input.recoveryCodes = codes }
        case .personal_info:
            var cf: [String: String] = [:]
            for row in customFieldRows {
                let k = row.key.trimmingCharacters(in: .whitespacesAndNewlines)
                guard !k.isEmpty else { continue }
                cf[k] = row.value.trimmingCharacters(in: .whitespacesAndNewlines)
            }
            input.customFields = cf
        case .passkey:
            input.passkeyRpId = passkeyRpId.trimmingCharacters(in: .whitespacesAndNewlines)
            input.passkeyRpName = passkeyRpName.trimmingCharacters(in: .whitespacesAndNewlines)
            input.username = username.trimmingCharacters(in: .whitespacesAndNewlines)
            input.passkeyAlgorithm = passkeyAlgorithm
            if editingItem == nil && generatePasskey {
                input.generatePasskey = true
            } else {
                let trimmedPk = passkeyPrivateKey.trimmingCharacters(in: .whitespacesAndNewlines)
                if !trimmedPk.isEmpty { input.passkeyPrivateKey = passkeyPrivateKey }
            }
        case .os_password:
            input.username = username.trimmingCharacters(in: .whitespacesAndNewlines)
            if editingItem == nil || !password.isEmpty { input.password = password }
        case .api_env:
            input.env = parseVaultEnvLines(envText)
        case .ssh_key:
            input.username = username.trimmingCharacters(in: .whitespacesAndNewlines)
            input.sshHost = sshHost.trimmingCharacters(in: .whitespacesAndNewlines)
            input.sshPort = Int(sshPort) ?? 22
            if editingItem == nil && sshGenerate { input.generateSsh = true } else { let trimmedKey = privateKey.trimmingCharacters(in: .whitespacesAndNewlines); if !trimmedKey.isEmpty { input.privateKey = privateKey }; input.passphrase = passphrase }
        }
        do {
            if let existing = editingItem {
                let savedItem = try await hub.updateVaultItem(id: existing.id, input)
                onSaved(savedItem, hub.t("vaultSavedToast"))
            } else {
                dupConflict = nil
                pendingCreateInput = input
                var checkInput = input
                checkInput.checkDuplicate = true
                let resp = try await hub.createVaultItemWithDedup(checkInput)
                let toastMsg = resp.reused == true
                    ? hub.t("vaultPreWriteReusedToast", ["title": resp.item.title])
                    : hub.t("vaultSavedToast")
                dupConflict = nil
                pendingCreateInput = nil
                onSaved(resp.item, toastMsg)
            }
        } catch {
            if editingItem == nil, let dup = VaultDedupHelpers.parseDuplicateError(error) {
                dupConflict = dup
                formError = ""
            } else {
                formError = error.localizedDescription
            }
        }
    }
    private func resolveCreateDuplicate(mode: String, targetId: String?) async {
        guard !saving, var input = pendingCreateInput else { return }
        formError = ""
        saving = true
        defer { saving = false }
        input.checkDuplicate = nil
        input.dedupMode = mode
        input.dedupTargetId = targetId
        do {
            let resp = try await hub.createVaultItemWithDedup(input)
            let toastMsg: String = switch mode {
            case "overwrite":
                hub.t("vaultPreWriteUpdatedToast", ["title": resp.item.title])
            case "merge_enrich":
                hub.t("vaultPreWriteEnrichedToast", ["title": resp.item.title])
            default:
                hub.t("vaultSavedToast")
            }
            dupConflict = nil
            pendingCreateInput = nil
            onSaved(resp.item, toastMsg)
        } catch {
            formError = error.localizedDescription
        }
    }
}
private enum VaultImportSourceTab: String, CaseIterable, Hashable {
    case apple
    case browser
    case file
    case developer
}

private struct VaultImportSheet: View {
    @Environment(HubStore.self) private var hub; @Environment(\.palette) private var p; var onImported: (VaultImportResult) -> Void; var onClose: () -> Void
    @State private var tab: VaultImportSourceTab = .apple
    @State private var content = ""; @State private var filename = ""; @State private var passphrase = ""
    @State private var fileSource = "auto"; @State private var devFormat = "pebble_vault"
    @State private var dotEnvMode = "split"; @State private var groupTitle = ""; @State private var onConflict = "merge"; @State private var requireBotConfirm = true
    @State private var showPaste = false; @State private var showAppleManualFallback = false; @State private var browserFallbackCsv = false
    @State private var browserStatus: VaultLocalBrowsersStatus? = nil; @State private var browserLoading = false
    @State private var selectedBrowser = "chrome"; @State private var selectedProfileId = ""
    @State private var browserScanMeta: (scanned: Int, decrypted: Int, skipped: Int)? = nil
    @State private var preview: VaultImportResult? = nil; @State private var previewMode: String? = nil
    @State private var busy = false; @State private var busyLabel = ""; @State private var formError = ""; @State private var showFileImporter = false

    private var cxp: AppleCredentialExchangeCoordinator { AppleCredentialExchangeCoordinator.shared }

    private var installedBrowsers: [VaultBrowserAvailability] {
        (browserStatus?.browsers ?? []).filter { $0.installed && !$0.profiles.isEmpty }
    }

    private var activeBrowser: VaultBrowserAvailability? {
        installedBrowsers.first { $0.browser == selectedBrowser } ?? installedBrowsers.first
    }

    private var hasAppleDirectPayload: Bool {
        !(cxp.pendingCXFJSON ?? "").isEmpty
    }

    private var useBrowserDirect: Bool {
        tab == .browser && !browserFallbackCsv
    }

    private var actionTitle: String {
        if let preview { return hub.t("vaultApplyImportBtn", ["count": preview.total]) }
        if useBrowserDirect { return hub.t("vaultImportBrowserScanBtn") }
        return hub.t("vaultPreviewBtn")
    }

    private var actionDisabled: Bool {
        if busy || cxp.isReceiving { return true }
        if let preview { return preview.total == 0 }
        if useBrowserDirect { return !(browserStatus?.supported == true && activeBrowser != nil) }
        if tab == .apple && hasAppleDirectPayload { return false }
        return content.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    var body: some View {
        HubSheetScaffold(
            title: hub.t("vaultImportTitle"),
            closeTitle: preview != nil ? hub.t("vaultImportBackToEdit") : hub.t("cancel"),
            onClose: {
                if preview != nil {
                    resetPreview()
                } else {
                    cxp.clearPendingExchange()
                    onClose()
                }
            },
            actionTitle: actionTitle,
            actionDisabled: actionDisabled,
            loading: busy || cxp.isReceiving,
            onAction: {
                Task {
                    if let mode = previewMode, preview != nil {
                        if mode == "browser" {
                            await runBrowserImport(dryRun: false)
                        } else {
                            await runFileOrDirectImport(dryRun: false)
                        }
                    } else if useBrowserDirect {
                        await runBrowserImport(dryRun: true)
                    } else {
                        await runFileOrDirectImport(dryRun: true)
                    }
                }
            }
        ) {
            Form {
                if !formError.isEmpty { Section { StatusText(text: formError) } }
                if let cxpErr = cxp.lastError, !cxpErr.isEmpty { Section { StatusText(text: cxpErr) } }
                if busy && !busyLabel.isEmpty {
                    Section {
                        HStack(spacing: 8) {
                            ProgressView().controlSize(platformInlineProgressControlSize)
                            Text(busyLabel).font(AppFont.font(.secondary)).foregroundStyle(p.mute)
                        }
                    }
                }

                Section {
                    HubOptionGrid(
                        selection: $tab,
                        options: [
                            (.apple, hub.t("vaultImportTabApple")),
                            (.browser, hub.t("vaultImportTabBrowser")),
                            (.file, hub.t("vaultImportTabFile")),
                            (.developer, hub.t("vaultImportTabDev")),
                        ],
                        columns: 2
                    )
                    .onChange(of: tab) { _, next in
                        browserFallbackCsv = false
                        resetPreview()
                        if next == .browser && browserStatus == nil && !browserLoading {
                            Task { await loadBrowsers() }
                        }
                    }
                }

                if let preview {
                    previewSection(preview)
                } else {
                    sourceInputSection
                    importOptionsSection
                }
            }.hubForm()
        }
        .ownerPINPromptAlert(scope: .vaultImport)
        .task {
            if cxp.shouldAutoOpenImportSheet || hasAppleDirectPayload {
                tab = .apple
                cxp.shouldAutoOpenImportSheet = false
            }
        }
        .fileImporter(isPresented: $showFileImporter, allowedContentTypes: [.json, .data, .plainText, .commaSeparatedText, .item]) { result in
            guard case let .success(url) = result else { return }
            let scoped = url.startAccessingSecurityScopedResource()
            defer { if scoped { url.stopAccessingSecurityScopedResource() } }
            if let text = try? String(contentsOf: url, encoding: .utf8) {
                filename = url.lastPathComponent
                content = text
                resetPreview()
            }
        }
    }

    @ViewBuilder private var sourceInputSection: some View {
        switch tab {
        case .apple:
            Section {
                VStack(alignment: .leading, spacing: 8) {
                    Label(hub.t("vaultImportAppleDirectTitle"), systemImage: "lock.shield")
                        .font(AppFont.font(.body, weight: .semibold))
                        .foregroundStyle(p.text)
                    if hasAppleDirectPayload {
                        Text(hub.t("vaultImportAppleDirectReceived", ["count": cxp.pendingItemCount]))
                            .font(AppFont.font(.secondary, weight: .semibold))
                            .foregroundStyle(p.sageInk)
                        Text(hub.t("vaultImportAppleDirectReceivedSub"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                        Button(hub.t("vaultImportAppleDirectClearBtn")) {
                            cxp.clearPendingExchange()
                            resetPreview()
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                    } else if AppleCredentialExchangeCoordinator.supportsNativeDirectTransfer {
                        Text(hub.t("vaultImportAppleDirectDesc"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.text2)
                        Text(hub.t("vaultImportAppleDirectSteps"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                        Button {
                            AppleCredentialExchangeCoordinator.openApplePasswords()
                        } label: {
                            Label(hub.t("vaultImportAppleOpenPasswordsBtn"), systemImage: "key.fill")
                                .hubProminentForeground()
                        }
                        .buttonStyle(.borderedProminent)
                        .tint(p.accent)
                        .controlSize(platformControlSize)
                    } else {
                        Text(hub.t("vaultImportAppleDirectOlderOSHint"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                    }
                }
                .padding(.vertical, 2)
                if !hasAppleDirectPayload {
                    DisclosureGroup(hub.t("vaultImportAppleFallbackToggle"), isExpanded: $showAppleManualFallback) {
                        fileAndPasteControls
                    }
                }
            }

        case .browser:
            Section {
                VStack(alignment: .leading, spacing: 8) {
                    HStack {
                        Label(hub.t("vaultImportBrowserTitle"), systemImage: "globe")
                            .font(AppFont.font(.body, weight: .semibold))
                            .foregroundStyle(p.text)
                        Spacer()
                        Button(hub.t("vaultImportBrowserRefreshBtn")) {
                            Task { await loadBrowsers() }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .disabled(busy || browserLoading)
                    }
                    Text(hub.t("vaultImportBrowserDesc"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.text2)
                }
                .padding(.vertical, 2)

                if browserLoading {
                    HStack(spacing: 8) {
                        ProgressView().controlSize(platformInlineProgressControlSize)
                        Text(hub.t("loading")).font(AppFont.font(.secondary)).foregroundStyle(p.mute)
                    }
                } else if browserStatus?.supported != true {
                    Text(hub.t("vaultImportBrowserUnsupportedHost"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                    fileAndPasteControls
                } else if installedBrowsers.isEmpty {
                    Text(hub.t("vaultImportBrowserNotInstalled"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                    fileAndPasteControls
                } else if !browserFallbackCsv {
                    HubMenuPicker(
                        title: hub.t("vaultImportBrowserSelectLabel"),
                        selection: $selectedBrowser,
                        options: installedBrowsers.map { ($0.browser, $0.displayName) }
                    )
                    .onChange(of: selectedBrowser) { _, _ in
                        selectedProfileId = activeBrowser?.profiles.first?.profileId ?? ""
                        resetPreview()
                    }
                    if let profiles = activeBrowser?.profiles, !profiles.isEmpty {
                        HubMenuPicker(
                            title: hub.t("vaultImportBrowserProfileLabel"),
                            selection: $selectedProfileId,
                            options: profiles.map { ($0.profileId, $0.displayName) }
                        )
                        .onChange(of: selectedProfileId) { _, _ in resetPreview() }
                    }
                    Text(hub.t("vaultImportBrowserKeychainNote"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                    Button(hub.t("vaultImportBrowserFallbackCsv")) {
                        browserFallbackCsv = true
                        resetPreview()
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                } else {
                    Button(hub.t("vaultImportBrowserTitle")) {
                        browserFallbackCsv = false
                        resetPreview()
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    fileAndPasteControls
                }
            }

        case .file:
            Section {
                HubMenuPicker(title: hub.t("vaultImportSourceLabel"), selection: $fileSource, options: [
                    ("auto", hub.t("vaultImportSourceAuto")),
                    ("1password", hub.t("vaultImportSource1Password")),
                    ("bitwarden", hub.t("vaultImportSourceBitwarden")),
                    ("chrome", hub.t("vaultImportSourceChrome")),
                    ("edge", hub.t("vaultImportSourceEdge")),
                    ("icloud", hub.t("vaultImportSourceIcloud"))
                ]).onChange(of: fileSource) { _, _ in resetPreview() }
                fileAndPasteControls
            }

        case .developer:
            Section {
                HubMenuPicker(title: hub.t("vaultImportDevKindLabel"), selection: $devFormat, options: [
                    ("pebble_vault", hub.t("vaultImportFormatVault")),
                    ("dotenv", hub.t("vaultImportFormatDotEnv")),
                    ("ssh_key", hub.t("vaultImportFormatSshKey"))
                ]).onChange(of: devFormat) { _, _ in resetPreview() }
                if devFormat == "dotenv" {
                    HubMenuPicker(title: hub.t("vaultDotEnvModeLabel"), selection: $dotEnvMode, options: [
                        ("split", hub.t("vaultDotEnvSplit")),
                        ("group", hub.t("vaultDotEnvGroup"))
                    ]).onChange(of: dotEnvMode) { _, _ in resetPreview() }
                    if dotEnvMode == "group" {
                        HubFormField(label: hub.t("vaultFieldTitle")) { TextField("Project .env", text: $groupTitle) }
                    }
                } else {
                    HubFormField(label: hub.t("vaultImportPassphrase")) {
                        SecureField("", text: $passphrase).onChange(of: passphrase) { _, _ in resetPreview() }
                    }
                }
                fileAndPasteControls
            }
        }
    }

    @ViewBuilder private var fileAndPasteControls: some View {
        Button { showFileImporter = true } label: {
            Label(filename.isEmpty ? hub.t("vaultImportFileBtn") : filename, systemImage: "doc")
        }
        Toggle(hub.t("vaultImportPasteToggle"), isOn: $showPaste)
            .tint(p.accent)
            .controlSize(platformSwitchControlSize)
        if showPaste || tab == .developer {
            HubFormField(label: hub.t("vaultImportContentPh")) {
                HubMultilineTextEditor(
                    text: $content,
                    placeholder: hub.t("vaultImportContentPh"),
                    accessibilityLabel: hub.t("vaultImportContentPh"),
                    monospaced: true,
                    minHeight: 96,
                    maxHeight: 180
                )
                .onChange(of: content) { _, _ in resetPreview() }
            }
        }
    }

    private var importOptionsSection: some View {
        Section {
            HubMenuPicker(title: hub.t("vaultConflictLabel"), selection: $onConflict, options: [
                ("merge", hub.t("vaultConflictMerge")),
                ("skip", hub.t("vaultConflictSkip")),
                ("overwrite", hub.t("vaultConflictOverwrite")),
                ("duplicate", hub.t("vaultConflictDuplicate"))
            ]).onChange(of: onConflict) { _, _ in resetPreview() }
            Toggle(hub.t("vaultImportRequireConfirm"), isOn: $requireBotConfirm).tint(p.sageInk)
                .controlSize(platformSwitchControlSize)
        } header: {
            Text(hub.t("vaultImportOptionsTitle")).font(AppFont.sectionHeader)
        } footer: {
            Text(hub.t("vaultImportRequireConfirmDesc"))
        }
    }

    private func previewSection(_ preview: VaultImportResult) -> some View {
        let items = preview.preview ?? []
        let newCount = items.isEmpty ? preview.added : items.filter { ($0.matchStatus ?? ($0.conflict ? "conflict" : "new")).lowercased() == "new" }.count
        let enrichedCount = items.isEmpty ? (preview.enriched ?? 0) : items.filter { let s = ($0.matchStatus ?? "").lowercased(); return s == "enrichable" || s == "enriched" }.count
        let identicalCount = items.isEmpty ? (preview.identical ?? 0) : items.filter { ($0.matchStatus ?? "").lowercased() == "identical" }.count
        let conflictCount = items.isEmpty ? preview.conflicts : items.filter { ($0.matchStatus ?? ($0.conflict ? "conflict" : "")).lowercased() == "conflict" }.count

        return Section {
            FlowLayout(spacing: 6) {
                Tag(text: hub.t("vaultImportPreviewNewCount", ["n": newCount]), bg: p.s1, fg: p.accent)
                Tag(text: hub.t("vaultImportPreviewEnrichedCount", ["n": enrichedCount]), bg: p.s1, fg: p.sageInk)
                Tag(text: hub.t("vaultImportPreviewIdenticalCount", ["n": identicalCount]), bg: p.s1, fg: p.mute)
                Tag(text: hub.t("vaultImportPreviewConflictCount", ["n": conflictCount]), bg: p.s1, fg: p.busyInk)
            }
            if let meta = browserScanMeta {
                Text(hub.t("vaultImportBrowserScanSummary", [
                    "scanned": meta.scanned,
                    "decrypted": meta.decrypted,
                    "skipped": meta.skipped
                ]))
                .font(AppFont.font(.caption))
                .foregroundStyle(p.mute)
            }
            if items.isEmpty {
                Text(previewMode == "browser" ? hub.t("vaultImportBrowserEmptyResult") : hub.t("vaultImportPreviewEmpty"))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.mute)
            } else {
                ForEach(Array(items.prefix(60).enumerated()), id: \.offset) { _, row in
                    previewRow(row)
                }
            }
        }
    }

    private func previewRow(_ row: VaultImportPreviewItem) -> some View {
        let status = (row.matchStatus ?? (row.conflict ? "conflict" : "new")).lowercased()
        let badgeText: String
        let badgeColor: Color
        switch status {
        case "identical":
            badgeText = hub.t("vaultMatchIdentical"); badgeColor = p.mute
        case "enrichable", "enriched":
            badgeText = hub.t("vaultMatchEnriched"); badgeColor = p.sageInk
        case "conflict":
            badgeText = hub.t("vaultMatchConflict"); badgeColor = p.busyInk
        default:
            badgeText = hub.t("vaultMatchNew"); badgeColor = p.accent
        }
        return VStack(alignment: .leading, spacing: 3) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(row.title).font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(p.text).lineLimit(1)
                Spacer(minLength: 4)
                StatusIndicator(text: badgeText, color: badgeColor, showDot: status != "identical")
            }
            if let sub = row.subtitle, !sub.isEmpty {
                Text(sub).font(AppFont.font(.caption)).foregroundStyle(p.mute).lineLimit(1)
            }
            if let merged = row.mergedFields, !merged.isEmpty {
                Text(hub.t("vaultMergedFields", ["fields": merged.joined(separator: ", ")])).font(AppFont.font(.caption)).foregroundStyle(p.sageInk).lineLimit(2)
            }
            if let reason = row.conflictReason, !reason.isEmpty {
                Text(reason).font(AppFont.font(.caption)).foregroundStyle(p.busyInk).lineLimit(2)
            }
        }.padding(.vertical, 2)
    }

    private func resetPreview() {
        preview = nil
        previewMode = nil
        browserScanMeta = nil
        formError = ""
    }

    private func loadBrowsers() async {
        guard !browserLoading else { return }
        browserLoading = true
        defer { browserLoading = false }
        do {
            let status = try await hub.fetchVaultImportBrowsers()
            browserStatus = status
            let installed = status.browsers.filter { $0.installed && !$0.profiles.isEmpty }
            if let first = installed.first(where: { $0.browser == selectedBrowser }) ?? installed.first {
                selectedBrowser = first.browser
                selectedProfileId = first.profiles.first?.profileId ?? ""
            }
        } catch {
            browserStatus = VaultLocalBrowsersStatus(supported: false, os: "", browsers: [])
        }
    }

    private func runBrowserImport(dryRun: Bool) async {
        guard !busy, let browser = activeBrowser else { return }
        busy = true
        busyLabel = dryRun ? hub.t("vaultImportBrowserScanning") : hub.t("vaultImportBrowserApplying")
        formError = ""
        defer {
            busy = false
            busyLabel = ""
        }
        let req = VaultBrowserImportRequest(
            browser: browser.browser,
            profileId: selectedProfileId.isEmpty ? browser.profiles.first?.profileId : selectedProfileId,
            onConflict: onConflict,
            autoApprove: !requireBotConfirm,
            dryRun: dryRun
        )
        do {
            let res = try await hub.importVaultFromBrowser(req, pinScope: .vaultImport)
            browserScanMeta = (res.scannedRows, res.decryptedRows, res.skippedEmpty + res.decryptFailed + res.appBoundSkipped)
            if dryRun {
                preview = res.asImportResult
                previewMode = "browser"
            } else {
                onImported(res.asImportResult)
            }
        } catch {
            formError = AppleCredentialExchangeCoordinator.localizedBrowserError(
                error,
                translate: { hub.t($0) },
                ownerAuthFallback: { hub.ownerAuthErrorText($0, fallback: hub.t("opFailed")) }
            )
        }
    }

    private func runFileOrDirectImport(dryRun: Bool) async {
        let isAppleDirect = (tab == .apple && hasAppleDirectPayload)
        let payloadContent = isAppleDirect ? (cxp.pendingCXFJSON ?? "") : content
        guard !busy, !payloadContent.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return }
        busy = true
        busyLabel = dryRun ? hub.t("vaultPreviewBtn") : hub.t("vaultImportBrowserApplying")
        formError = ""
        defer {
            busy = false
            busyLabel = ""
        }
        let resolvedFormat: String?
        let resolvedSource: String?
        if isAppleDirect {
            resolvedFormat = "cxf"
            resolvedSource = "icloud"
        } else {
            switch tab {
            case .apple:
                resolvedFormat = nil; resolvedSource = "icloud"
            case .browser:
                resolvedFormat = "csv"; resolvedSource = selectedBrowser == "edge" ? "edge" : "chrome"
            case .developer:
                resolvedFormat = devFormat; resolvedSource = nil
            case .file:
                resolvedFormat = nil; resolvedSource = fileSource == "auto" ? nil : fileSource
            }
        }
        let req = VaultImportRequest(
            format: resolvedFormat,
            source: resolvedSource,
            content: payloadContent,
            filename: (!isAppleDirect && !filename.isEmpty) ? filename : nil,
            passphrase: (tab == .developer && !passphrase.isEmpty) ? passphrase : nil,
            keyPassphrase: (tab == .developer && !passphrase.isEmpty) ? passphrase : nil,
            title: (tab == .developer && !groupTitle.isEmpty) ? groupTitle : nil,
            dotEnvMode: (tab == .developer && devFormat == "dotenv") ? dotEnvMode : nil,
            onConflict: onConflict,
            autoApprove: !requireBotConfirm,
            dryRun: dryRun
        )
        do {
            let res = try await hub.importVaultItems(req)
            if dryRun {
                preview = res
                previewMode = isAppleDirect ? "apple_direct" : "file"
            } else {
                if isAppleDirect {
                    cxp.clearPendingExchange()
                }
                onImported(res)
            }
        } catch {
            formError = error.localizedDescription
        }
    }
}
private struct VaultExportSheet: View {
    @Environment(HubStore.self) private var hub; @Environment(\.palette) private var p; var onExported: (VaultExportResult) -> Void; var onClose: () -> Void; @State private var format = "pebble_vault"; @State private var mode = "cluster_kem"; @State private var passphrase = ""; @State private var busy = false; @State private var formError = ""; private var actionDisabled: Bool { busy || (format == "pebble_vault" && mode == "passphrase" && passphrase.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty) }
    var body: some View {
        HubSheetScaffold(title: hub.t("vaultExportTitle"), closeTitle: hub.t("cancel"), onClose: onClose, actionTitle: hub.t("vaultExportDownloadBtn"), actionDisabled: actionDisabled, loading: busy, onAction: { Task { await runExport() } }) {
            Form {
                if !formError.isEmpty { Section { StatusText(text: formError) } }
                Section {
                    HubMenuPicker(title: hub.t("vaultExportFormatLabel"), selection: $format, options: [("pebble_vault", hub.t("vaultExportFormatVault")), ("cxf", hub.t("vaultExportFormatCxf")), ("csv", hub.t("vaultExportFormatCsv")), ("dotenv", hub.t("vaultExportFormatDotEnv"))])
                    if format == "pebble_vault" { HubMenuPicker(title: hub.t("vaultExportModeLabel"), selection: $mode, options: [("cluster_kem", hub.t("vaultExportModeCluster")), ("passphrase", hub.t("vaultExportModePassphrase")), ("plain", hub.t("vaultExportModePlain"))]); if mode == "passphrase" { HubFormField(label: hub.t("vaultExportPassphrasePh")) { SecureField(hub.t("vaultExportPassphrasePh"), text: $passphrase) } } }
                } footer: {
                    if format == "pebble_vault" && mode == "plain" { Text(hub.t("vaultExportPlainWarn")).foregroundStyle(p.busyInk) }
                }
            }.hubForm()
        }
        .ownerPINPromptAlert(scope: .vaultExport)
    }
    private func runExport() async {
        guard !actionDisabled else { return }
        busy = true
        formError = ""
        defer { busy = false }
        let req = VaultExportRequest(format: format, mode: format == "pebble_vault" ? mode : nil, passphrase: (format == "pebble_vault" && mode == "passphrase") ? passphrase : nil)
        do {
            let res = try await hub.exportVaultItems(req, pinScope: .vaultExport)
            onExported(res)
        } catch {
            formError = hub.ownerAuthErrorText(error, fallback: hub.t("opFailed"))
        }
    }
}
