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
            val listJob = async { api.listVaultItemsWithMeta() }
            val conflictsJob = async { runCatching { api.listVaultConflicts(reveal = false).conflicts }.getOrDefault(emptyList()) }
            val st = stJob.await()
            val listResp = listJob.await()
            val conflictsList = conflictsJob.await()
            if (startSeq == connSeq) {
                vaultStatus = st
                vaultItems = listResp.items
                vaultSyncConflicts = conflictsList
                vaultProtectedItemIds = listResp.protectedItemIds
                vaultBoundRefCounts = listResp.boundRefCounts
            }
        }
    } catch (e: HubException) {
        if (startSeq == connSeq && e.isUnsupportedCapability) {
            markUnsupported("vault")
            vaultStatus = null
            vaultItems = emptyList()
            vaultProtectedItemIds = emptyMap()
            vaultBoundRefCounts = emptyMap()
            return
        }
        if (!quiet) throw e
    } finally {
        if (!quiet && startSeq == connSeq) {
            vaultLoading = false
        }
    }
}

internal suspend fun PebbleStore.fetchVaultStatusImpl(peerId: String? = null): VaultStatus {
    val startSeq = connSeq
    val st = api.fetchVaultStatus(peerId)
    if (startSeq == connSeq && (peerId.isNullOrBlank() || peerId == effectiveSelfHostId)) {
        vaultStatus = st
    }
    return st
}

internal suspend fun PebbleStore.updateVaultConfigImpl(
    externalAgentEnabled: Boolean? = null,
    sshAgentSockEnabled: Boolean? = null,
    peerId: String? = null,
    ownerAuthHeaders: Map<String, String> = emptyMap(),
): VaultStatus {
    val startSeq = connSeq
    val st = api.updateVaultConfig(externalAgentEnabled, sshAgentSockEnabled, peerId, ownerAuthHeaders)
    if (startSeq == connSeq && (peerId.isNullOrBlank() || peerId == effectiveSelfHostId)) {
        vaultStatus = st
    }
    return st
}

internal suspend fun PebbleStore.installVaultExternalAgentImpl(peerId: String? = null): VaultInstallAgentResult {
    val res = api.installVaultExternalAgent(peerId)
    if (peerId.isNullOrBlank() || peerId == effectiveSelfHostId) {
        runCatching { refreshVault(quiet = true) }
    }
    return res
}

internal suspend fun PebbleStore.createVaultItemImpl(input: VaultUpsertInput): VaultItemSummary {
    val item = api.createVaultItem(input)
    runCatching { refreshVault(quiet = true) }
    return item
}

internal suspend fun PebbleStore.createVaultItemWithDedupImpl(input: VaultUpsertInput): VaultItemUpsertResp {
    val res = api.createVaultItemWithDedup(input)
    runCatching { refreshVault(quiet = true) }
    return res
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

internal suspend fun PebbleStore.revealVaultItemImpl(id: String): VaultRevealedItem = api.revealVaultItem(id)

internal suspend fun PebbleStore.fetchVaultOTPImpl(
    itemId: String,
    advanceCounter: Boolean = false,
): VaultOTPResult = api.fetchVaultOTP(
    VaultOTPRequest(
        itemId = itemId,
        advanceCounter = if (advanceCounter) true else null,
    ),
)

internal suspend fun PebbleStore.importVaultItemsImpl(req: VaultImportRequest): VaultImportResult {
    val res = api.importVaultItems(req)
    if (req.dryRun != true) {
        runCatching { refreshVault(quiet = true) }
    }
    return res
}

internal suspend fun PebbleStore.fetchVaultImportBrowsersImpl(peerId: String? = null): VaultLocalBrowsersStatus =
    api.fetchVaultImportBrowsers(peerId)

internal suspend fun PebbleStore.importVaultFromBrowserImpl(
    req: VaultBrowserImportRequest,
    peerId: String? = null,
    ownerAuthHeaders: Map<String, String> = emptyMap(),
): VaultBrowserImportResult {
    val res = api.importVaultFromBrowser(req, peerId = peerId, ownerAuthHeaders = ownerAuthHeaders)
    if (req.dryRun != true) {
        runCatching { refreshVault(quiet = true) }
    }
    return res
}

internal suspend fun PebbleStore.exportVaultItemsImpl(
    req: VaultExportRequest,
    ownerAuthHeaders: Map<String, String> = emptyMap(),
): VaultExportResult = api.exportVaultItems(req, ownerAuthHeaders = ownerAuthHeaders)

internal suspend fun PebbleStore.scanVaultDuplicatesImpl(
    req: VaultDedupScanRequest = VaultDedupScanRequest(),
): VaultDedupScanResponse = api.scanVaultDuplicates(req)

internal suspend fun PebbleStore.previewVaultMergeImpl(
    req: VaultDedupPreviewRequest,
): VaultDedupPreviewResponse = api.previewVaultMerge(req)

internal suspend fun PebbleStore.mergeVaultItemsImpl(
    req: VaultDedupMergeRequest,
): VaultDedupMergeResponse {
    val res = api.mergeVaultItems(req)
    runCatching { refreshVault(quiet = true) }
    return res
}

internal suspend fun PebbleStore.ignoreVaultDuplicateGroupImpl(
    itemIds: List<String>,
    matchKeyDigest: String? = null,
): VaultDedupIgnoreResp = api.ignoreVaultDuplicateGroup(itemIds, matchKeyDigest)

internal suspend fun PebbleStore.unignoreVaultDuplicatePairImpl(
    itemIdA: String,
    itemIdB: String,
): VaultDedupUnignoreResp = api.unignoreVaultDuplicatePair(itemIdA, itemIdB)

internal suspend fun PebbleStore.checkVaultDuplicateImpl(
    input: VaultUpsertInput,
    revealDiff: Boolean = false,
): VaultPreWriteCheckResult = api.checkVaultDuplicate(input, revealDiff)

internal suspend fun PebbleStore.listVaultConflictsImpl(
    reveal: Boolean = false,
): List<VaultSyncConflict> {
    val resp = api.listVaultConflicts(reveal)
    if (!reveal) {
        vaultSyncConflicts = resp.conflicts
    }
    return resp.conflicts
}

internal suspend fun PebbleStore.resolveVaultConflictImpl(
    id: String,
    req: VaultResolveConflictRequest,
): VaultResolveConflictResp {
    val resp = api.resolveVaultConflict(id, req)
    runCatching { refreshVault(quiet = true) }
    return resp
}
