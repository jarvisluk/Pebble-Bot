package ai.pebble.android

import ai.pebble.android.data.OwnerAuthProtocol
import ai.pebble.android.data.VaultBrowserImportRequest
import ai.pebble.android.data.VaultBrowserImportResult
import ai.pebble.android.data.VaultImportPreviewItem
import ai.pebble.android.data.VaultImportResult
import ai.pebble.android.ui.settings.mapVaultBrowserErrorCodeToKey
import ai.pebble.android.ui.settings.summarizeVaultImportPreviewCounts
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class VaultImportLogicTest {
    @Test
    fun browserErrorCodesMapToCanonicalI18nKeys() {
        assertEquals("vaultBrowserErrKeychainDenied", mapVaultBrowserErrorCodeToKey("browser_keychain_denied"))
        assertEquals("vaultBrowserErrKeychainLocked", mapVaultBrowserErrorCodeToKey("browser_keychain_locked"))
        assertEquals("vaultBrowserErrKeychainNotFound", mapVaultBrowserErrorCodeToKey("browser_keychain_not_found"))
        assertEquals("vaultBrowserErrAppBound", mapVaultBrowserErrorCodeToKey("browser_app_bound_encryption"))
        assertEquals("vaultBrowserErrNotFound", mapVaultBrowserErrorCodeToKey("browser_not_found"))
        assertEquals("vaultBrowserErrProfileNotFound", mapVaultBrowserErrorCodeToKey("browser_profile_not_found"))
        assertEquals("vaultBrowserErrUnsupportedOS", mapVaultBrowserErrorCodeToKey("browser_unsupported_os"))
        assertEquals("vaultBrowserErrDecryptFailed", mapVaultBrowserErrorCodeToKey("browser_decrypt_failed"))
        assertNull(mapVaultBrowserErrorCodeToKey("unknown_code"))
        assertEquals("vault_browser_import", OwnerAuthProtocol.ACTION_VAULT_BROWSER_IMPORT)
    }

    @Test
    fun previewCountsSummarizeAllFourMatchStatuses() {
        val res = VaultImportResult(
            detectedFormat = "browser",
            dryRun = true,
            total = 4,
            preview = listOf(
                VaultImportPreviewItem(title = "GitHub", kind = "website_login", matchStatus = "new"),
                VaultImportPreviewItem(title = "Linear", kind = "website_login", matchStatus = "enrichable"),
                VaultImportPreviewItem(title = "Stripe", kind = "website_login", matchStatus = "identical"),
                VaultImportPreviewItem(title = "AWS", kind = "website_login", conflict = true, matchStatus = "conflict"),
            ),
        )
        val counts = summarizeVaultImportPreviewCounts(res)
        assertEquals(1, counts.newCount)
        assertEquals(1, counts.enrichedCount)
        assertEquals(1, counts.identicalCount)
        assertEquals(1, counts.conflictCount)
    }

    @Test
    fun browserImportRequestAndResultWireMapping() {
        val req = VaultBrowserImportRequest(
            browser = "edge",
            profileId = "Default",
            onConflict = "merge",
            autoApprove = false,
            dryRun = true,
        )
        val body = req.toBodyMap()
        assertEquals("edge", body["browser"])
        assertEquals("Default", body["profileId"])
        assertEquals("merge", body["onConflict"])
        assertEquals(false, body["autoApprove"])
        assertEquals(true, body["dryRun"])

        val bRes = VaultBrowserImportResult(
            detectedFormat = "browser",
            dryRun = true,
            total = 2,
            added = 1,
            enriched = 1,
            browser = "edge",
            profileId = "Default",
            profileName = "Work",
            scannedRows = 3,
            decryptedRows = 2,
            skippedEmpty = 1,
        )
        val imp = bRes.toImportResult()
        assertEquals("browser", imp.detectedFormat)
        assertEquals(2, imp.total)
        assertEquals(1, imp.added)
        assertEquals(1, imp.enriched)
    }
}
