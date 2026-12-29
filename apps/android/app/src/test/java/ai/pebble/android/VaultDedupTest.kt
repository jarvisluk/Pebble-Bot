package ai.pebble.android

import ai.pebble.android.data.HubException
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.VaultBotRef
import ai.pebble.android.data.VaultCustomHarnessRef
import ai.pebble.android.data.VaultDedupMergeRequest
import ai.pebble.android.data.VaultDedupMergeResponse
import ai.pebble.android.data.VaultDedupPreviewRequest
import ai.pebble.android.data.VaultDedupPreviewResponse
import ai.pebble.android.data.VaultDedupScanResponse
import ai.pebble.android.data.VaultFieldDiff
import ai.pebble.android.data.VaultItemSummary
import ai.pebble.android.data.VaultItemUpsertResp
import ai.pebble.android.data.VaultItemsResp
import ai.pebble.android.data.VaultRefMigrationSummary
import ai.pebble.android.data.VaultRoutineRef
import ai.pebble.android.data.VaultSystemConfigRef
import ai.pebble.android.data.VaultUpsertInput
import ai.pebble.android.data.buildHubExceptionFromResponse
import ai.pebble.android.data.buildInitialFieldSelections
import ai.pebble.android.data.canSelectForManualMerge
import ai.pebble.android.data.formatRefMigrationParts
import ai.pebble.android.data.formatVaultDedupError
import ai.pebble.android.data.formatVaultFieldLabel
import ai.pebble.android.data.formatVaultMatchReason
import ai.pebble.android.data.isSameVaultMergeType
import ai.pebble.android.data.lockedProtectedWinnerId
import ai.pebble.android.data.parseVaultDuplicateError
import ai.pebble.android.data.pickDefaultWinnerId
import kotlinx.serialization.decodeFromString
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class VaultDedupTest {
    private val stubT: (String, Map<String, Any>) -> String = { key, vars ->
        if (vars.isEmpty()) key else "$key:${vars.entries.sortedBy { it.key }.joinToString(",") { "${it.key}=${it.value}" }}"
    }

    @Test
    fun checksSameVaultMergeTypeAndManualSelectionGuards() {
        val loginA = VaultItemSummary(id = "a", kind = "website_login", title = "GitHub A")
        val loginB = VaultItemSummary(id = "b", kind = "website_login", title = "GitHub B")
        val apiEnv = VaultItemSummary(id = "c", kind = "system_key", subkind = "api_env", title = "OpenAI")
        val osPw = VaultItemSummary(id = "d", kind = "system_key", subkind = "os_password", title = "Mac Sudo")
        val apiEnv2 = VaultItemSummary(id = "e", kind = "system_key", subkind = null, title = "OpenAI 2")

        assertTrue(isSameVaultMergeType(loginA, loginB))
        assertFalse(isSameVaultMergeType(loginA, apiEnv))
        assertFalse(isSameVaultMergeType(apiEnv, osPw))
        assertTrue(isSameVaultMergeType(apiEnv, apiEnv2))

        val crossKind = canSelectForManualMerge(apiEnv, listOf(loginA))
        assertFalse(crossKind.allowed)
        assertEquals("cross_kind", crossKind.reason)

        val protectedMap = mapOf(
            "a" to "config:voice_asr",
            "b" to "config:voice_polish",
            "c" to "managed:system",
            "e" to "managed:system",
        )
        val diffSlot = canSelectForManualMerge(loginB, listOf(loginA), protectedMap)
        assertFalse(diffSlot.allowed)
        assertEquals("protected_conflict", diffSlot.reason)

        val managedBoth = canSelectForManualMerge(apiEnv2, listOf(apiEnv), protectedMap)
        assertFalse(managedBoth.allowed)
        assertEquals("protected_conflict", managedBoth.reason)

        val oneProtected = canSelectForManualMerge(loginB, listOf(loginA), mapOf("a" to "config:voice_asr"))
        assertTrue(oneProtected.allowed)
    }

    @Test
    fun picksWinnerAndLocksSingleProtectedEntry() {
        val a = VaultItemSummary(id = "v1", kind = "website_login", title = "GH 1")
        val b = VaultItemSummary(id = "v2", kind = "website_login", title = "GH 2")
        val c = VaultItemSummary(id = "v3", kind = "website_login", title = "GH 3")

        assertEquals(
            "v2",
            pickDefaultWinnerId(listOf(a, b, c), recommendedWinnerId = "v3", protectedItemIds = mapOf("v2" to "config:bg")),
        )
        assertEquals("v2", lockedProtectedWinnerId(listOf(a, b, c), mapOf("v2" to "config:bg")))
        assertEquals("", lockedProtectedWinnerId(listOf(a, b, c), mapOf("v1" to "config:bg", "v2" to "config:bg")))

        assertEquals(
            "v3",
            pickDefaultWinnerId(listOf(a, b, c), recommendedWinnerId = "v3"),
        )
        assertEquals(
            "v2",
            pickDefaultWinnerId(listOf(a, b, c), boundRefCounts = mapOf("v1" to 1, "v2" to 4, "v3" to 2)),
        )
    }

    @Test
    fun buildsInitialFieldSelectionsOnlyForConflictingFieldsWithDefaultSource() {
        val diffs = listOf(
            VaultFieldDiff(field = "password", sensitive = true, conflict = true, defaultSource = "v2"),
            VaultFieldDiff(field = "note", sensitive = false, conflict = false, defaultSource = "v1"),
            VaultFieldDiff(field = "url", sensitive = false, conflict = true, defaultSource = ""),
        )
        assertEquals(mapOf("password" to "v2"), buildInitialFieldSelections(diffs))
    }

    @Test
    fun parses409VaultDuplicateDetectedPayloadFromHubException() {
        val body = """
            {
              "code": "vault_duplicate_detected",
              "error": "duplicate credential detected",
              "matchStatus": "enrichable",
              "recommendedAction": "merge_enrich",
              "candidates": [
                {
                  "existing": { "id": "vlt_existing", "kind": "website_login", "title": "GitHub", "subtitle": "jarvis" },
                  "matchStatus": "enrichable",
                  "matchReason": "same_domain_and_username",
                  "conflictFields": ["password"],
                  "enrichableFields": ["totpSecret"]
                }
              ]
            }
        """.trimIndent().toByteArray(Charsets.UTF_8)

        val ex = buildHubExceptionFromResponse(status = 409, bytes = body)
        val dup = parseVaultDuplicateError(ex)
        assertNotNull(dup)
        assertEquals("vault_duplicate_detected", dup!!.code)
        assertEquals("enrichable", dup.matchStatus)
        assertEquals("merge_enrich", dup.recommendedAction)
        assertEquals(1, dup.candidates.size)
        assertEquals("vlt_existing", dup.candidates.first().existing.id)
        assertEquals(listOf("password"), dup.candidates.first().conflictFields)

        assertNull(parseVaultDuplicateError(HubException(message = "other", status = 400, code = "bad_request")))
    }

    @Test
    fun formatsDedupErrorsMatchReasonsFieldLabelsAndRefMigrationParts() {
        assertEquals(
            "vaultErrCrossKind",
            formatVaultDedupError(HubException("x", status = 400, code = "vault_cross_kind_merge"), stubT),
        )
        assertEquals(
            "vaultErrSystemProtected",
            formatVaultDedupError(HubException("x", status = 409, code = "vault_system_managed_protected"), stubT),
        )
        assertEquals(
            "vaultErrUnresolvedConflict",
            formatVaultDedupError(HubException("x", status = 400, code = "vault_unresolved_conflict"), stubT),
        )
        assertEquals("vaultDedupReasonDomainUser", formatVaultMatchReason("same_domain_and_username", stubT))
        assertEquals("vaultDedupReasonGeneric", formatVaultMatchReason("unknown_reason", stubT))
        assertEquals("vaultDiffFieldEnvKey:key=OPENAI_API_KEY", formatVaultFieldLabel("env:OPENAI_API_KEY", stubT))
        assertEquals("vaultDiffFieldCustomKey:key=Passport No", formatVaultFieldLabel("customFields:Passport No", stubT))
        assertEquals("vaultFieldPassword", formatVaultFieldLabel("password", stubT))

        val refs = VaultRefMigrationSummary(
            totalRefs = 7,
            systemConfigs = listOf(VaultSystemConfigRef(slot = "voice_asr", labelKey = "vaultRefSlotVoiceASR")),
            bots = listOf(VaultBotRef(botId = "b1", botName = "Coder"), VaultBotRef(botId = "b2", botName = "Ops")),
            routines = listOf(VaultRoutineRef(botId = "b1", routineId = "r1")),
            customHarnesses = listOf(VaultCustomHarnessRef(harnessId = "h1", label = "Custom")),
            trashedBots = 1,
            pendingSecrets = 2,
            intraVaultRefs = 1,
        )
        val parts = formatRefMigrationParts(refs, stubT)
        assertEquals(7, parts.size)
        assertEquals("vaultRefMigrateSystemConfig: vaultRefSlotVoiceASR", parts[0])
        assertEquals("vaultRefMigrateBots:n=2,names=Coder, Ops", parts[1])
    }

    @Test
    fun decodesDedupApiResponsesAndEncodesRequests() {
        val listResp = HubJson.decodeFromString<VaultItemsResp>(
            """
            {
              "items": [{ "id": "v1", "kind": "system_key", "subkind": "api_env", "title": "OpenAI" }],
              "protectedItemIds": { "v1": "config:background_model" },
              "boundRefCounts": { "v1": 3 }
            }
            """.trimIndent(),
        )
        assertEquals(1, listResp.items.size)
        assertEquals("config:background_model", listResp.protectedItemIds["v1"])
        assertEquals(3, listResp.boundRefCounts["v1"])

        val scanResp = HubJson.decodeFromString<VaultDedupScanResponse>(
            """
            {
              "summary": { "totalScanned": 5, "totalGroups": 2, "safeGroups": 1, "conflictGroups": 1, "ignoredCount": 0, "reducibleItems": 2 },
              "safeGroups": [
                {
                  "groupId": "g1",
                  "kind": "website_login",
                  "matchKeyDigest": "abc",
                  "matchReason": "same_domain_and_username",
                  "severity": "safe",
                  "subStatus": "identical",
                  "tier": "safe_identical",
                  "recommendedWinnerId": "v1",
                  "items": [
                    { "id": "v1", "kind": "website_login", "title": "GitHub" },
                    { "id": "v2", "kind": "website_login", "title": "GitHub copy" }
                  ],
                  "refUsageByItemId": { "v1": 1, "v2": 2 },
                  "refMigrations": { "totalRefs": 2 }
                }
              ],
              "conflictGroups": [],
              "groups": [],
              "ignoredPairs": []
            }
            """.trimIndent(),
        )
        assertEquals(5, scanResp.summary.totalScanned)
        assertEquals(1, scanResp.safeGroups.size)
        assertEquals("safe_identical", scanResp.safeGroups.first().tier)
        assertEquals(2, scanResp.safeGroups.first().refMigrations?.totalRefs)

        val previewResp = HubJson.decodeFromString<VaultDedupPreviewResponse>(
            """
            {
              "groups": [
                {
                  "groupId": "g1",
                  "kind": "website_login",
                  "winnerId": "v1",
                  "loserIds": ["v2"],
                  "hasUnresolvedConflict": false,
                  "unresolvedFields": [],
                  "fieldDiffs": [
                    { "field": "note", "sensitive": false, "conflict": false, "valuesByItemId": { "v1": "", "v2": "work" }, "mergedPreview": "work" }
                  ],
                  "refMigrations": { "totalRefs": 1 }
                }
              ],
              "totalMergedGroups": 1,
              "totalRemovedItems": 1,
              "refMigrations": { "totalRefs": 1 },
              "warnings": [{ "code": "system_managed_same_slot", "message": "Same slot" }]
            }
            """.trimIndent(),
        )
        assertEquals(1, previewResp.totalMergedGroups)
        assertEquals("system_managed_same_slot", previewResp.warnings.first().code)

        val mergeResp = HubJson.decodeFromString<VaultDedupMergeResponse>(
            """
            {
              "ok": true,
              "mergedGroups": 1,
              "eliminatedItems": 1,
              "removedItemIds": ["v2"],
              "replacedMap": { "v2": "v1" },
              "refMigrations": { "totalRefs": 2 },
              "sshConfigSynced": true,
              "sshConfigSyncAvailable": true
            }
            """.trimIndent(),
        )
        assertTrue(mergeResp.sshConfigSynced)
        assertEquals("v1", mergeResp.replacedMap["v2"])

        val upsertResp = HubJson.decodeFromString<VaultItemUpsertResp>(
            """
            {
              "ok": true,
              "reused": true,
              "dedupMode": "reuse",
              "item": { "id": "v1", "kind": "website_login", "title": "GitHub" }
            }
            """.trimIndent(),
        )
        assertTrue(upsertResp.reused)
        assertEquals("reuse", upsertResp.dedupMode)

        val upsertMap = VaultUpsertInput(
            kind = "website_login",
            title = "GitHub",
            checkDuplicate = true,
            dedupMode = "merge_enrich",
            dedupTargetId = "v1",
        ).toBodyMap()
        assertEquals(true, upsertMap["checkDuplicate"])
        assertEquals("merge_enrich", upsertMap["dedupMode"])
        assertEquals("v1", upsertMap["dedupTargetId"])

        val previewMap = VaultDedupPreviewRequest(
            mode = "manual",
            itemIds = listOf("v1", "v2"),
            winnerId = "v1",
            fieldSelections = mapOf("password" to "v2"),
            revealSecrets = true,
            confirmSystemManagedSameSlot = true,
        ).toBodyMap()
        assertEquals("manual", previewMap["mode"])
        assertEquals(true, previewMap["revealSecrets"])
        assertEquals(true, previewMap["confirmSystemManagedSameSlot"])

        val mergeMap = VaultDedupMergeRequest(
            mode = "safe_all",
        ).toBodyMap()
        assertEquals("safe_all", mergeMap["mode"])
    }
}
