package ai.pebble.android.data

import androidx.compose.runtime.Immutable
import kotlinx.serialization.Serializable

@Immutable
@Serializable
data class VaultSystemConfigRef(
    val slot: String = "",
    val labelKey: String = "",
    val itemId: String? = null,
    val fromId: String? = null,
    val toId: String? = null,
)

@Immutable
@Serializable
data class VaultBotRef(
    val botId: String = "",
    val botName: String = "",
    val itemId: String? = null,
    val fromId: String? = null,
    val toId: String? = null,
)

@Immutable
@Serializable
data class VaultRoutineRef(
    val botId: String = "",
    val botName: String = "",
    val routineId: String = "",
    val routineName: String = "",
    val itemId: String? = null,
    val fromId: String? = null,
    val toId: String? = null,
)

@Immutable
@Serializable
data class VaultCustomHarnessRef(
    val harnessId: String = "",
    val label: String = "",
    val itemId: String? = null,
    val fromId: String? = null,
    val toId: String? = null,
)

@Immutable
@Serializable
data class VaultRefMigrationSummary(
    val totalRefs: Int = 0,
    val systemConfigs: List<VaultSystemConfigRef> = emptyList(),
    val bots: List<VaultBotRef> = emptyList(),
    val routines: List<VaultRoutineRef> = emptyList(),
    val customHarnesses: List<VaultCustomHarnessRef> = emptyList(),
    val trashedBots: Int = 0,
    val pendingSecrets: Int = 0,
    val intraVaultRefs: Int = 0,
)

@Immutable
@Serializable
data class VaultFieldDiff(
    val field: String = "",
    val sensitive: Boolean = false,
    val conflict: Boolean = false,
    val valuesByItemId: Map<String, String> = emptyMap(),
    val mergedPreview: String? = null,
    val defaultSource: String? = null,
)

@Immutable
@Serializable
data class VaultDedupGroup(
    val groupId: String = "",
    val kind: String = "",
    val subkind: String? = null,
    val matchKeyDigest: String = "",
    val matchReason: String = "",
    val severity: String = "conflict",
    val subStatus: String = "conflict",
    val tier: String = "conflict",
    val recommendedWinnerId: String = "",
    val protectedItemIds: List<String> = emptyList(),
    val systemManagedSlot: String? = null,
    val items: List<VaultItemSummary> = emptyList(),
    val conflictFields: List<String> = emptyList(),
    val enrichableFields: List<String> = emptyList(),
    val fieldDiffs: List<VaultFieldDiff> = emptyList(),
    val refUsageByItemId: Map<String, Int> = emptyMap(),
    val refMigrations: VaultRefMigrationSummary? = null,
)

@Immutable
@Serializable
data class VaultDedupIgnorePayload(
    val schemaVersion: Int = 1,
    val itemIdMin: String = "",
    val itemIdMax: String = "",
    val kind: String = "",
    val matchKeyDigest: String = "",
    val createdAt: String = "",
)

@Immutable
@Serializable
data class VaultDedupScanSummary(
    val totalScanned: Int = 0,
    val totalGroups: Int = 0,
    val safeGroups: Int = 0,
    val conflictGroups: Int = 0,
    val ignoredCount: Int = 0,
    val reducibleItems: Int = 0,
)

@Immutable
@Serializable
data class VaultDedupScanResponse(
    val summary: VaultDedupScanSummary = VaultDedupScanSummary(),
    val safeGroups: List<VaultDedupGroup> = emptyList(),
    val conflictGroups: List<VaultDedupGroup> = emptyList(),
    val groups: List<VaultDedupGroup> = emptyList(),
    val ignoredPairs: List<VaultDedupIgnorePayload> = emptyList(),
)

data class VaultDedupScanRequest(
    val kind: String? = null,
    val includeIgnored: Boolean? = null,
) {
    fun toBodyMap(): Map<String, Any?> = buildMap {
        kind?.takeIf { it.isNotBlank() }?.let { put("kind", it) }
        includeIgnored?.let { put("includeIgnored", it) }
    }
}

data class VaultDedupMergePlanInput(
    val itemIds: List<String>? = null,
    val winnerId: String? = null,
    val keepId: String? = null,
    val mergeIds: List<String>? = null,
    val fieldSelections: Map<String, String>? = null,
    val fieldChoices: Map<String, String>? = null,
    val titleOverride: String? = null,
    val noteOverride: String? = null,
) {
    fun toBodyMap(): Map<String, Any?> = buildMap {
        itemIds?.let { put("itemIds", it) }
        winnerId?.takeIf { it.isNotBlank() }?.let { put("winnerId", it) }
        keepId?.takeIf { it.isNotBlank() }?.let { put("keepId", it) }
        mergeIds?.let { put("mergeIds", it) }
        fieldSelections?.takeIf { it.isNotEmpty() }?.let { put("fieldSelections", it) }
        fieldChoices?.takeIf { it.isNotEmpty() }?.let { put("fieldChoices", it) }
        titleOverride?.let { put("titleOverride", it) }
        noteOverride?.let { put("noteOverride", it) }
    }
}

data class VaultDedupPreviewRequest(
    val mode: String? = null,
    val groupIds: List<String>? = null,
    val plans: List<VaultDedupMergePlanInput>? = null,
    val itemIds: List<String>? = null,
    val winnerId: String? = null,
    val keepId: String? = null,
    val mergeIds: List<String>? = null,
    val fieldSelections: Map<String, String>? = null,
    val fieldChoices: Map<String, String>? = null,
    val titleOverride: String? = null,
    val noteOverride: String? = null,
    val revealSecrets: Boolean? = null,
    val confirmSystemManagedSameSlot: Boolean? = null,
) {
    fun toBodyMap(): Map<String, Any?> = buildMap {
        mode?.takeIf { it.isNotBlank() }?.let { put("mode", it) }
        groupIds?.let { put("groupIds", it) }
        plans?.let { list -> put("plans", list.map { it.toBodyMap() }) }
        itemIds?.let { put("itemIds", it) }
        winnerId?.takeIf { it.isNotBlank() }?.let { put("winnerId", it) }
        keepId?.takeIf { it.isNotBlank() }?.let { put("keepId", it) }
        mergeIds?.let { put("mergeIds", it) }
        fieldSelections?.takeIf { it.isNotEmpty() }?.let { put("fieldSelections", it) }
        fieldChoices?.takeIf { it.isNotEmpty() }?.let { put("fieldChoices", it) }
        titleOverride?.let { put("titleOverride", it) }
        noteOverride?.let { put("noteOverride", it) }
        revealSecrets?.let { put("revealSecrets", it) }
        confirmSystemManagedSameSlot?.let { put("confirmSystemManagedSameSlot", it) }
    }
}

@Immutable
@Serializable
data class VaultMergeWarning(
    val code: String = "",
    val message: String = "",
    val itemIds: List<String> = emptyList(),
)

@Immutable
@Serializable
data class VaultMergePlanPreview(
    val groupId: String? = null,
    val kind: String = "",
    val subkind: String? = null,
    val winnerId: String = "",
    val loserIds: List<String> = emptyList(),
    val hasUnresolvedConflict: Boolean = false,
    val unresolvedFields: List<String> = emptyList(),
    val fieldDiffs: List<VaultFieldDiff> = emptyList(),
    val resultSummary: VaultItemSummary? = null,
    val refMigrations: VaultRefMigrationSummary = VaultRefMigrationSummary(),
    val systemManagedSlot: String? = null,
)

@Immutable
@Serializable
data class VaultDedupPreviewResponse(
    val groups: List<VaultMergePlanPreview> = emptyList(),
    val totalMergedGroups: Int = 0,
    val totalRemovedItems: Int = 0,
    val refMigrations: VaultRefMigrationSummary = VaultRefMigrationSummary(),
    val warnings: List<VaultMergeWarning> = emptyList(),
)

data class VaultDedupMergeRequest(
    val mode: String? = null,
    val groupIds: List<String>? = null,
    val plans: List<VaultDedupMergePlanInput>? = null,
    val itemIds: List<String>? = null,
    val winnerId: String? = null,
    val keepId: String? = null,
    val mergeIds: List<String>? = null,
    val fieldSelections: Map<String, String>? = null,
    val fieldChoices: Map<String, String>? = null,
    val titleOverride: String? = null,
    val noteOverride: String? = null,
    val confirmSystemManagedSameSlot: Boolean? = null,
) {
    fun toBodyMap(): Map<String, Any?> = buildMap {
        mode?.takeIf { it.isNotBlank() }?.let { put("mode", it) }
        groupIds?.let { put("groupIds", it) }
        plans?.let { list -> put("plans", list.map { it.toBodyMap() }) }
        itemIds?.let { put("itemIds", it) }
        winnerId?.takeIf { it.isNotBlank() }?.let { put("winnerId", it) }
        keepId?.takeIf { it.isNotBlank() }?.let { put("keepId", it) }
        mergeIds?.let { put("mergeIds", it) }
        fieldSelections?.takeIf { it.isNotEmpty() }?.let { put("fieldSelections", it) }
        fieldChoices?.takeIf { it.isNotEmpty() }?.let { put("fieldChoices", it) }
        titleOverride?.let { put("titleOverride", it) }
        noteOverride?.let { put("noteOverride", it) }
        confirmSystemManagedSameSlot?.let { put("confirmSystemManagedSameSlot", it) }
    }
}

@Immutable
@Serializable
data class VaultDedupMergeResponse(
    val ok: Boolean = true,
    val mergedGroups: Int = 0,
    val eliminatedItems: Int = 0,
    val removedItemIds: List<String> = emptyList(),
    val replacedMap: Map<String, String> = emptyMap(),
    val winners: List<VaultItemSummary> = emptyList(),
    val skippedGroups: List<String> = emptyList(),
    val internalRefsUpdated: List<String> = emptyList(),
    val refMigrations: VaultRefMigrationSummary = VaultRefMigrationSummary(),
    val sshConfigSynced: Boolean = false,
    val sshConfigSyncAvailable: Boolean = false,
)

@Immutable
@Serializable
data class VaultDedupIgnoresListResp(
    val ignores: List<VaultDedupIgnorePayload> = emptyList(),
)

@Immutable
@Serializable
data class VaultDedupIgnoreResp(
    val ok: Boolean = true,
    val ignoredPairs: Int = 0,
    val ignores: List<VaultDedupIgnorePayload> = emptyList(),
)

@Immutable
@Serializable
data class VaultDedupUnignoreResp(
    val ok: Boolean = true,
    val removed: Int = 0,
)

@Immutable
@Serializable
data class VaultPreWriteCandidate(
    val existing: VaultItemSummary,
    val matchStatus: String = "conflict",
    val matchReason: String = "",
    val matchKeyDigest: String? = null,
    val conflictFields: List<String> = emptyList(),
    val enrichableFields: List<String> = emptyList(),
    val fieldDiffs: List<VaultFieldDiff> = emptyList(),
)

@Immutable
@Serializable
data class VaultPreWriteCheckResult(
    val hasDuplicate: Boolean = false,
    val matchStatus: String = "",
    val recommendedAction: String = "update_overwrite",
    val candidates: List<VaultPreWriteCandidate> = emptyList(),
)

@Immutable
@Serializable
data class VaultDuplicateDetectedPayload(
    val code: String = "vault_duplicate_detected",
    val error: String? = null,
    val matchStatus: String = "conflict",
    val recommendedAction: String = "update_overwrite",
    val candidates: List<VaultPreWriteCandidate> = emptyList(),
)
