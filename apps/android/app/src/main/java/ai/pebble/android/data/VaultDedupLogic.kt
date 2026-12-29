package ai.pebble.android.data

import kotlinx.serialization.json.decodeFromJsonElement

data class VaultManualSelectCheck(
    val allowed: Boolean,
    val reason: String? = null,
)

fun effectiveVaultSubkind(item: VaultItemSummary): String {
    if (item.kind != "system_key") return ""
    return if (item.subkind == "os_password") "os_password" else "api_env"
}

fun isSameVaultMergeType(a: VaultItemSummary, b: VaultItemSummary): Boolean {
    return a.kind == b.kind && effectiveVaultSubkind(a) == effectiveVaultSubkind(b)
}

fun canSelectForManualMerge(
    item: VaultItemSummary,
    selectedItems: List<VaultItemSummary>,
    protectedItemIds: Map<String, String> = emptyMap(),
): VaultManualSelectCheck {
    if (selectedItems.isEmpty()) return VaultManualSelectCheck(allowed = true)
    if (selectedItems.any { it.id == item.id }) return VaultManualSelectCheck(allowed = true)

    if (!isSameVaultMergeType(selectedItems.first(), item)) {
        return VaultManualSelectCheck(allowed = false, reason = "cross_kind")
    }

    val candidateSlot = protectedItemIds[item.id]?.trim().orEmpty()
    if (candidateSlot.isNotEmpty()) {
        for (sel in selectedItems) {
            val selSlot = protectedItemIds[sel.id]?.trim().orEmpty()
            if (selSlot.isEmpty()) continue
            if (selSlot != candidateSlot || candidateSlot.startsWith("managed:")) {
                return VaultManualSelectCheck(allowed = false, reason = "protected_conflict")
            }
        }
    }
    return VaultManualSelectCheck(allowed = true)
}

fun pickDefaultWinnerId(
    items: List<VaultItemSummary>,
    recommendedWinnerId: String? = null,
    protectedItemIds: Map<String, String> = emptyMap(),
    boundRefCounts: Map<String, Int> = emptyMap(),
): String {
    if (items.isEmpty()) return ""
    val idSet = items.mapTo(HashSet()) { it.id }

    val protectedItems = items.filter { !protectedItemIds[it.id].isNullOrBlank() }
    if (protectedItems.size == 1) {
        return protectedItems.first().id
    }
    if (protectedItems.size > 1 && !recommendedWinnerId.isNullOrBlank() && protectedItems.any { it.id == recommendedWinnerId }) {
        return recommendedWinnerId
    }
    if (!recommendedWinnerId.isNullOrBlank() && recommendedWinnerId in idSet) {
        return recommendedWinnerId
    }
    var best = items.first()
    var bestRefs = boundRefCounts[best.id] ?: 0
    for (i in 1 until items.size) {
        val cur = items[i]
        val refs = boundRefCounts[cur.id] ?: 0
        if (refs > bestRefs) {
            best = cur
            bestRefs = refs
        }
    }
    return best.id
}

fun lockedProtectedWinnerId(
    items: List<VaultItemSummary>,
    protectedItemIds: Map<String, String> = emptyMap(),
): String {
    val protectedItems = items.filter { !protectedItemIds[it.id].isNullOrBlank() }
    return if (protectedItems.size == 1) protectedItems.first().id else ""
}

fun buildInitialFieldSelections(fieldDiffs: List<VaultFieldDiff>): Map<String, String> {
    val out = LinkedHashMap<String, String>()
    for (fd in fieldDiffs) {
        if (!fd.conflict) continue
        val src = fd.defaultSource?.trim().orEmpty()
        if (src.isNotEmpty()) {
            out[fd.field] = src
        }
    }
    return out
}

fun parseVaultDuplicateError(err: Throwable?): VaultDuplicateDetectedPayload? {
    val hubErr = err as? HubException ?: return null
    if (hubErr.status != 409 || hubErr.code != "vault_duplicate_detected") return null
    val raw = hubErr.rawBodyJson ?: return null
    val decoded = runCatching {
        HubJson.decodeFromJsonElement<VaultDuplicateDetectedPayload>(raw)
    }.getOrNull() ?: return null
    if (decoded.candidates.isEmpty()) return null
    return decoded.copy(
        code = "vault_duplicate_detected",
        error = decoded.error ?: hubErr.message,
        matchStatus = decoded.matchStatus.ifBlank { "conflict" },
        recommendedAction = decoded.recommendedAction.ifBlank { "update_overwrite" },
    )
}

fun formatVaultDedupError(
    err: Throwable,
    t: (String, Map<String, Any>) -> String,
): String {
    if (err is HubException) {
        when (err.code) {
            "vault_cross_kind_merge" -> return t("vaultErrCrossKind", emptyMap())
            "vault_system_managed_protected" -> return t("vaultErrSystemProtected", emptyMap())
            "vault_unresolved_conflict" -> return t("vaultErrUnresolvedConflict", emptyMap())
        }
    }
    return err.message?.takeIf { it.isNotBlank() } ?: err.toString()
}

private val VAULT_MATCH_REASON_KEYS: Map<String, String> = mapOf(
    "same_domain_and_username" to "vaultDedupReasonDomainUser",
    "same_domain_and_title" to "vaultDedupReasonDomainTitle",
    "same_os_account_and_node" to "vaultDedupReasonOsNode",
    "same_env_key_and_node" to "vaultDedupReasonEnvNode",
    "same_ssh_fingerprint" to "vaultDedupReasonSshFp",
    "same_ssh_host_and_user" to "vaultDedupReasonSshHostUser",
    "same_passkey_credential" to "vaultDedupReasonPasskeyCred",
    "same_passkey_rp_and_user" to "vaultDedupReasonPasskeyRpUser",
    "same_personal_info_title" to "vaultDedupReasonPersonalTitle",
)

fun formatVaultMatchReason(
    reason: String?,
    t: (String, Map<String, Any>) -> String,
): String {
    if (reason.isNullOrBlank()) return t("vaultDedupReasonGeneric", emptyMap())
    val key = VAULT_MATCH_REASON_KEYS[reason]
    return if (key != null) t(key, emptyMap()) else t("vaultDedupReasonGeneric", emptyMap())
}

private val VAULT_FIELD_LABEL_KEYS: Map<String, String> = mapOf(
    "username" to "vaultFieldUsername",
    "password" to "vaultFieldPassword",
    "totpSecret" to "vaultFieldTotp",
    "url" to "vaultFieldUrl",
    "hosts" to "vaultDiffFieldHosts",
    "note" to "vaultFieldNote",
    "tags" to "vaultDiffFieldTags",
    "recoveryCodes" to "vaultFieldRecoveryCodes",
    "targetNodeId" to "vaultFieldTargetNode",
    "allowedBots" to "vaultDiffFieldAllowedBots",
    "autoApprove" to "vaultAutoApprove",
    "privateKey" to "vaultFieldPrivateKey",
    "passphrase" to "vaultFieldPassphrase",
    "sshPublicKey" to "vaultPublicKey",
    "sshHost" to "vaultFieldSshHost",
    "sshPort" to "vaultFieldSshPort",
    "passkeyPrivateKey" to "vaultPrivateKey",
    "passkeyCredentialId" to "vaultPasskeyCredId",
    "passkeyRpId" to "vaultFieldPasskeyRpId",
    "passkeyAlgorithm" to "vaultFieldPasskeyAlg",
)

fun formatVaultFieldLabel(
    field: String,
    t: (String, Map<String, Any>) -> String,
): String {
    if (field.startsWith("env:")) {
        return t("vaultDiffFieldEnvKey", mapOf("key" to field.removePrefix("env:")))
    }
    if (field.startsWith("customFields:")) {
        return t("vaultDiffFieldCustomKey", mapOf("key" to field.removePrefix("customFields:")))
    }
    val key = VAULT_FIELD_LABEL_KEYS[field]
    return if (key != null) t(key, emptyMap()) else field
}

fun formatRefMigrationParts(
    refs: VaultRefMigrationSummary?,
    t: (String, Map<String, Any>) -> String,
): List<String> {
    if (refs == null || refs.totalRefs <= 0) return emptyList()
    val parts = ArrayList<String>()
    if (refs.systemConfigs.isNotEmpty()) {
        val slotLabels = LinkedHashSet<String>()
        for (sc in refs.systemConfigs) {
            val lbl = if (sc.labelKey.isNotBlank()) t(sc.labelKey, emptyMap()) else t("vaultRefMigrateSystemConfig", emptyMap())
            slotLabels.add(lbl)
        }
        parts.add("${t("vaultRefMigrateSystemConfig", emptyMap())}: ${slotLabels.joinToString(", ")}")
    }
    if (refs.bots.isNotEmpty()) {
        val names = LinkedHashSet<String>()
        for (b in refs.bots) {
            val name = b.botName.ifBlank { b.botId }
            if (name.isNotBlank()) names.add(name)
            if (names.size >= 4) break
        }
        parts.add(t("vaultRefMigrateBots", mapOf("n" to refs.bots.size, "names" to names.joinToString(", "))))
    }
    if (refs.routines.isNotEmpty()) {
        parts.add(t("vaultRefMigrateRoutines", mapOf("n" to refs.routines.size)))
    }
    if (refs.customHarnesses.isNotEmpty()) {
        parts.add(t("vaultRefMigrateHarnesses", mapOf("n" to refs.customHarnesses.size)))
    }
    if (refs.trashedBots > 0) {
        parts.add(t("vaultRefMigrateTrashedBots", mapOf("n" to refs.trashedBots)))
    }
    if (refs.pendingSecrets > 0) {
        parts.add(t("vaultRefMigratePendingSecrets", mapOf("n" to refs.pendingSecrets)))
    }
    if (refs.intraVaultRefs > 0) {
        parts.add(t("vaultRefMigrateIntraVault", mapOf("n" to refs.intraVaultRefs)))
    }
    return parts
}
