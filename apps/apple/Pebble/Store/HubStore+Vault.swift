import Foundation

extension HubStore {
    var vaultSupported: Bool {
        supports("vault")
    }

    func refreshVault(quiet: Bool = false) async {
        guard !baseURL.isEmpty else { return }
        if !quiet { vaultLoading = true }
        defer { if !quiet { vaultLoading = false } }
        let seq = connSeq
        do {
            async let stTask = performAPI { try await $0.fetchVaultStatus() }
            async let listTask = performAPI { try await $0.listVaultItems() }
            let (st, list) = try await (stTask, listTask)
            guard seq == connSeq else { return }
            vaultStatus = st
            vaultItems = list
        } catch let err as HubError where err.isUnsupportedCapability {
            markUnsupported("vault")
        } catch {
            // Keep existing cached snapshot on transient failures.
        }
    }

    @discardableResult
    func updateVaultConfig(externalAgentEnabled: Bool? = nil, sshAgentSockEnabled: Bool? = nil) async throws -> VaultStatus {
        let seq = connSeq
        let patch = VaultConfigPatch(externalAgentEnabled: externalAgentEnabled, sshAgentSockEnabled: sshAgentSockEnabled)
        let st = try await performAPI { try await $0.updateVaultConfig(patch) }
        if seq == connSeq {
            vaultStatus = st
        }
        return st
    }

    func installVaultExternalAgent() async throws -> VaultInstallAgentResult {
        try await performAPI { try await $0.installVaultExternalAgent() }
    }

    @discardableResult
    func createVaultItem(_ input: VaultUpsertInput) async throws -> VaultItemSummary {
        let item = try await performAPI { try await $0.createVaultItem(input) }
        await refreshVault(quiet: true)
        return item
    }

    @discardableResult
    func updateVaultItem(id: String, _ input: VaultUpsertInput) async throws -> VaultItemSummary {
        let item = try await performAPI { try await $0.updateVaultItem(id: id, input) }
        await refreshVault(quiet: true)
        return item
    }

    func deleteVaultItem(id: String) async throws {
        try await performAPI { try await $0.deleteVaultItem(id: id) }
        vaultItems.removeAll { $0.id == id }
        await refreshVault(quiet: true)
    }

    func revealVaultItem(id: String) async throws -> VaultRevealedItem {
        try await performAPI { try await $0.revealVaultItem(id: id) }
    }

    func importVaultItems(_ request: VaultImportRequest) async throws -> VaultImportResult {
        let res = try await performAPI { try await $0.importVaultItems(request) }
        if request.dryRun != true {
            await refreshVault(quiet: true)
        }
        return res
    }

    func exportVaultItems(_ request: VaultExportRequest) async throws -> VaultExportResult {
        try await performAPI { try await $0.exportVaultItems(request) }
    }
}
