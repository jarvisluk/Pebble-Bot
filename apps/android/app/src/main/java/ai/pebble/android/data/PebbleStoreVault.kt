package ai.pebble.android.data

import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope

internal suspend fun PebbleStore.refreshVaultImpl(quiet: Boolean = false) {
    if (baseURL.isBlank()) return
    val startSeq = connSeq
    if (!quiet) vaultLoading = true
    try {
        coroutineScope {
            val stJob = async { api.fetchVaultStatus() }
            val listJob = async { api.listVaultItems() }
            val st = stJob.await()
            val list = listJob.await()
            if (startSeq == connSeq) {
                vaultStatus = st
                vaultItems = list
            }
        }
    } catch (e: HubException) {
        if (startSeq == connSeq && e.isUnsupportedCapability) {
            markUnsupported("vault")
            vaultStatus = null
            vaultItems = emptyList()
            return
        }
        if (!quiet) throw e
    } finally {
        if (!quiet && startSeq == connSeq) {
            vaultLoading = false
        }
    }
}

internal suspend fun PebbleStore.updateVaultConfigImpl(
    externalAgentEnabled: Boolean? = null,
    sshAgentSockEnabled: Boolean? = null,
): VaultStatus {
    val startSeq = connSeq
    val st = api.updateVaultConfig(externalAgentEnabled, sshAgentSockEnabled)
    if (startSeq == connSeq) {
        vaultStatus = st
    }
    return st
}

internal suspend fun PebbleStore.installVaultExternalAgentImpl(): VaultInstallAgentResult {
    val res = api.installVaultExternalAgent()
    runCatching { refreshVault(quiet = true) }
    return res
}

internal suspend fun PebbleStore.createVaultItemImpl(input: VaultUpsertInput): VaultItemSummary {
    val item = api.createVaultItem(input)
    runCatching { refreshVault(quiet = true) }
    return item
}

internal suspend fun PebbleStore.updateVaultItemImpl(id: String, input: VaultUpsertInput): VaultItemSummary {
    val item = api.updateVaultItem(id, input)
    runCatching { refreshVault(quiet = true) }
    return item
}

internal suspend fun PebbleStore.deleteVaultItemImpl(id: String) {
    api.deleteVaultItem(id)
    vaultItems = vaultItems.filterNot { it.id == id }
    runCatching { refreshVault(quiet = true) }
}

internal suspend fun PebbleStore.revealVaultItemImpl(id: String): VaultRevealedItem =
    api.revealVaultItem(id)

internal suspend fun PebbleStore.importVaultItemsImpl(req: VaultImportRequest): VaultImportResult {
    val res = api.importVaultItems(req)
    if (req.dryRun != true) {
        runCatching { refreshVault(quiet = true) }
    }
    return res
}

internal suspend fun PebbleStore.exportVaultItemsImpl(req: VaultExportRequest): VaultExportResult =
    api.exportVaultItems(req)
