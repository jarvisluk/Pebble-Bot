import Foundation
extension HubStore {
    var vaultSupported: Bool { supports("vault") }
    var vaultBrowserImportSupported: Bool { supports("vault.browser_import") }
    func fetchVaultStatus(peerId: String? = nil) async throws -> VaultStatus {
        let st = try await performAPI { try await $0.fetchVaultStatus(peerId: peerId) }
        if (peerId ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { vaultStatus = st }
        return st
    }
    @discardableResult
    func refreshVault(quiet: Bool = false) async -> String? {
        guard !baseURL.isEmpty else { return nil }
        if !quiet { vaultLoading = true }
        defer { if !quiet { vaultLoading = false } }
        let seq = connSeq
        do {
            async let stTask = performAPI { try await $0.fetchVaultStatus() }
            async let listTask = performAPI { try await $0.listVaultItemsWithMeta() }
            async let conflictsTask: [VaultSyncConflict] = {
                (try? await self.performAPI { try await $0.listVaultConflicts(reveal: false) }.conflicts) ?? []
            }()
            let (st, listResp, conflictsList) = try await (stTask, listTask, conflictsTask)
            guard seq == connSeq else { return nil }
            vaultStatus = st
            vaultItems = listResp.items ?? []
            vaultSyncConflicts = conflictsList
            vaultProtectedItemIds = listResp.protectedItemIds ?? [:]
            vaultBoundRefCounts = listResp.boundRefCounts ?? [:]
            return nil
        } catch let err as HubError where err.isUnsupportedCapability {
            markUnsupported("vault")
            return nil
        } catch {
            return error.localizedDescription
        }
    }
    @discardableResult func updateVaultConfig(externalAgentEnabled: Bool? = nil, sshAgentSockEnabled: Bool? = nil, peerId: String? = nil, pinScope: OwnerPINPromptScope = .settings) async throws -> VaultStatus {
        let seq = connSeq
        let patch = VaultConfigPatch(externalAgentEnabled: externalAgentEnabled, sshAgentSockEnabled: sshAgentSockEnabled)
        let st = try await performOwnerAuthorized(action: .vaultConfig, reason: t("ownerAuthReasonVaultConfig"), pinScope: pinScope, peerId: peerId) { headers in
            try await self.performAPI(idempotent: false) { client in
                try await client.updateVaultConfig(patch, peerId: peerId, headers: headers, timeout: OwnerAuthHeader.requestTimeout)
            }
        }
        if seq == connSeq && (peerId ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { vaultStatus = st }
        return st
    }
    func installVaultExternalAgent(peerId: String? = nil) async throws -> VaultInstallAgentResult { try await performAPI { try await $0.installVaultExternalAgent(peerId: peerId) } }
    @discardableResult func createVaultItemWithDedup(_ input: VaultUpsertInput) async throws -> VaultItemUpsertResponse { let resp = try await performAPI { try await $0.createVaultItemWithDedup(input) }; await refreshVault(quiet: true); return resp }
    @discardableResult func createVaultItem(_ input: VaultUpsertInput) async throws -> VaultItemSummary { try await createVaultItemWithDedup(input).item }
    @discardableResult func updateVaultItem(id: String, _ input: VaultUpsertInput) async throws -> VaultItemSummary { let item = try await performAPI { try await $0.updateVaultItem(id: id, input) }; await refreshVault(quiet: true); return item }
    func deleteVaultItem(id: String) async throws { try await performAPI { try await $0.deleteVaultItem(id: id) }; vaultItems.removeAll { $0.id == id }; await refreshVault(quiet: true) }
    func revealVaultItem(id: String) async throws -> VaultRevealedItem { try await performAPI { try await $0.revealVaultItem(id: id) } }
    func fetchVaultOTP(itemId: String, advanceCounter: Bool = false) async throws -> VaultOTPResult { let req = VaultOTPRequest(itemId: itemId, advanceCounter: advanceCounter ? true : nil); return try await performAPI { try await $0.fetchVaultOTP(req) } }
    func importVaultItems(_ request: VaultImportRequest) async throws -> VaultImportResult { let res = try await performAPI { try await $0.importVaultItems(request) }; if request.dryRun != true { await refreshVault(quiet: true) }; return res }
    func fetchVaultImportBrowsers(peerId: String? = nil) async throws -> VaultLocalBrowsersStatus { try await performAPI { try await $0.fetchVaultImportBrowsers(peerId: peerId) } }
    func importVaultFromBrowser(_ request: VaultBrowserImportRequest, peerId: String? = nil, pinScope: OwnerPINPromptScope = .vaultImport) async throws -> VaultBrowserImportResult {
        let res = try await performOwnerAuthorized(action: .vaultBrowserImport, reason: t("ownerAuthReasonVaultBrowserImport"), pinScope: pinScope, peerId: peerId) { headers in
            try await self.performAPI(idempotent: false) { client in
                try await client.importVaultFromBrowser(request, peerId: peerId, headers: headers, timeout: 75)
            }
        }
        if request.dryRun != true { await refreshVault(quiet: true) }
        return res
    }
    func exportVaultItems(_ request: VaultExportRequest, pinScope: OwnerPINPromptScope = .vaultExport) async throws -> VaultExportResult {
        try await performOwnerAuthorized(action: .vaultExport, reason: t("ownerAuthReasonVaultExport"), pinScope: pinScope) { headers in
            try await self.performAPI(idempotent: false) { client in
                try await client.exportVaultItems(request, headers: headers, timeout: OwnerAuthHeader.requestTimeout)
            }
        }
    }
    func scanVaultDuplicates(_ request: VaultDedupScanRequest = VaultDedupScanRequest()) async throws -> VaultDedupScanResponse { try await performAPI { try await $0.scanVaultDuplicates(request) } }
    func previewVaultMerge(_ request: VaultDedupPreviewRequest) async throws -> VaultDedupPreviewResponse { try await performAPI { try await $0.previewVaultMerge(request) } }
    @discardableResult func mergeVaultItems(_ request: VaultDedupMergeRequest) async throws -> VaultDedupMergeResponse { let res = try await performAPI { try await $0.mergeVaultItems(request) }; await refreshVault(quiet: true); return res }
    @discardableResult func ignoreVaultDuplicateGroup(itemIds: [String], matchKeyDigest: String? = nil) async throws -> VaultDedupIgnoreResponse { try await performAPI { try await $0.ignoreVaultDuplicateGroup(VaultDedupIgnoreRequest(itemIds: itemIds, matchKeyDigest: matchKeyDigest)) } }
    @discardableResult func unignoreVaultDuplicatePair(itemIdA: String, itemIdB: String) async throws -> VaultDedupUnignoreResponse { try await performAPI { try await $0.unignoreVaultDuplicatePair(VaultDedupUnignoreRequest(itemIdA: itemIdA, itemIdB: itemIdB)) } }
    func listVaultConflicts(reveal: Bool = false) async throws -> [VaultSyncConflict] {
        let resp = try await performAPI { try await $0.listVaultConflicts(reveal: reveal) }
        let list = resp.conflicts ?? []
        if !reveal { vaultSyncConflicts = list }
        return list
    }
    @discardableResult func resolveVaultConflict(id: String, _ req: VaultResolveConflictRequest) async throws -> VaultResolveConflictResponse {
        let resp = try await performAPI { try await $0.resolveVaultConflict(id: id, req) }
        await refreshVault(quiet: true)
        return resp
    }
}

extension VaultDedupHelpers {
    static func parseDuplicateError(_ error: Error) -> VaultDuplicateDetectedPayload? {
        guard let hubErr = error as? HubError,
              hubErr.status == 409,
              hubErr.code == HubError.codeVaultDuplicateDetected,
              let dup = hubErr.vaultDuplicate,
              !dup.candidates.isEmpty else {
            return nil
        }
        return dup
    }

    static func formatError(_ error: Error, translate t: TranslateFn) -> String {
        if let hubErr = error as? HubError {
            return formatErrorCode(hubErr.code, fallbackMessage: hubErr.localizedDescription, translate: t)
        }
        return error.localizedDescription
    }
}
