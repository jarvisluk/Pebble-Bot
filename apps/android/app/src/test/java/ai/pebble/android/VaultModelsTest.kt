package ai.pebble.android
import ai.pebble.android.data.HubJson; import ai.pebble.android.data.PendingSecretRequest; import ai.pebble.android.data.VaultExportRequest; import ai.pebble.android.data.VaultImportRequest; import ai.pebble.android.data.VaultImportResult; import ai.pebble.android.data.VaultItemSummary; import ai.pebble.android.data.VaultOTPCountdownAnchor; import ai.pebble.android.data.VaultOTPRequest; import ai.pebble.android.data.VaultOTPResult; import ai.pebble.android.data.VaultRevealedItem; import ai.pebble.android.data.VaultStatus; import ai.pebble.android.data.VaultUpsertInput; import ai.pebble.android.ui.settings.formatVaultEnvText; import ai.pebble.android.ui.settings.parseVaultEnvText; import ai.pebble.android.ui.settings.parseVaultRecoveryCodes; import kotlinx.serialization.decodeFromString; import org.junit.Assert.assertEquals; import org.junit.Assert.assertFalse; import org.junit.Assert.assertNull; import org.junit.Assert.assertTrue; import org.junit.Test
class VaultModelsTest {
    @Test fun parsesAndFormatsDotEnvLines() {
        val parsed = parseVaultEnvText(
            """
            # comment
            export OPENAI_API_KEY="sk-test-123"
            GITHUB_TOKEN='ghp_abc'
            EMPTY_VAL=
            """.trimIndent(),
        )
        assertEquals(mapOf("OPENAI_API_KEY" to "sk-test-123", "GITHUB_TOKEN" to "ghp_abc", "EMPTY_VAL" to ""), parsed); assertEquals("EMPTY_VAL=\nGITHUB_TOKEN=ghp_abc\nOPENAI_API_KEY=sk-test-123", formatVaultEnvText(parsed))
    }
    @Test fun decodesVaultStatusAndRevealedPayload() {
        val status = HubJson.decodeFromString<VaultStatus>(
            """
            {
              "unlocked": true,
              "suite": "pqc-v1",
              "activeKeyId": "vk_01",
              "keyCount": 1,
              "kemPublicFingerprint": "SHA256:pqc",
              "totalItems": 3,
              "systemKeyCount": 1,
              "sshKeyCount": 1,
              "websiteLoginCount": 1,
              "externalAgentEnabled": true,
              "sshAgentSockEnabled": false
            }
            """.trimIndent(),
        )
        assertTrue(status.unlocked); assertEquals("pqc-v1", status.suite); assertEquals(3, status.totalItems)
        val revealed = HubJson.decodeFromString<VaultRevealedItem>(
            """
            {
              "item": {
                "id": "vlt_1",
                "kind": "website_login",
                "title": "GitHub",
                "url": "https://github.com",
                "hosts": ["github.com"],
                "username": "jarvis",
                "autoApprove": true,
                "hasTotp": true,
                "hasNote": false,
                "pqProtected": true
              },
              "secret": { "password": "s3cr3t" },
              "totpCode": "123456",
              "totpRemainingSec": 24
            }
            """.trimIndent(),
        )
        assertEquals("GitHub", revealed.item.title); assertEquals("s3cr3t", revealed.secret.password); assertEquals("123456", revealed.totpCode); assertEquals(24, revealed.totpRemainingSec)
        val secReq = HubJson.decodeFromString<PendingSecretRequest>(
            """
            {
              "id": "sec_1",
              "botId": "coder",
              "label": "GitHub Login",
              "delivery": "file",
              "vaultSave": "default_off",
              "defaultSaveToVault": false,
              "providerMatches": [
                {"provider": "vault", "itemId": "vlt_1", "title": "GitHub", "username": "jarvis"}
              ]
            }
            """.trimIndent(),
        )
        assertEquals("default_off", secReq.vaultSave); assertEquals(false, secReq.defaultSaveToVault); assertEquals("vault", secReq.providerMatches?.firstOrNull()?.provider)
    }

    @Test fun decodesPasskeyOtpVariantsRecoveryCodesAndCxfImportPreview() {
        val status = HubJson.decodeFromString<VaultStatus>(
            """
            {
              "unlocked": true,
              "suite": "pqc-v1",
              "totalItems": 4,
              "passkeyCount": 2
            }
            """.trimIndent(),
        )
        assertEquals(2, status.passkeyCount)

        val passkeyRevealed = HubJson.decodeFromString<VaultRevealedItem>(
            """
            {
              "item": {
                "id": "vlt_pk1",
                "kind": "passkey",
                "title": "GitHub Passkey",
                "username": "jarvis",
                "passkeyRpId": "github.com",
                "passkeyRpName": "GitHub",
                "passkeyCredentialId": "cred_abc123",
                "passkeyUserHandle": "dXNlcl8x",
                "passkeyUserDisplayName": "Jarvis",
                "passkeyAlgorithm": -7,
                "passkeySignCount": 5,
                "passkeyTransports": ["internal", "hybrid"],
                "externalSource": "icloud"
              },
              "secret": {
                "passkeyPrivateKey": "-----BEGIN PRIVATE KEY-----\nMIGH\n-----END PRIVATE KEY-----"
              }
            }
            """.trimIndent(),
        )
        assertEquals("passkey", passkeyRevealed.item.kind)
        assertEquals("github.com", passkeyRevealed.item.passkeyRpId)
        assertEquals("GitHub", passkeyRevealed.item.passkeyRpName)
        assertEquals("cred_abc123", passkeyRevealed.item.passkeyCredentialId)
        assertEquals(-7, passkeyRevealed.item.passkeyAlgorithm)
        assertEquals(5L, passkeyRevealed.item.passkeySignCount)
        assertEquals(listOf("internal", "hybrid"), passkeyRevealed.item.passkeyTransports)
        assertEquals("icloud", passkeyRevealed.item.externalSource)
        assertTrue(passkeyRevealed.secret.passkeyPrivateKey!!.contains("BEGIN PRIVATE KEY"))

        val loginRevealed = HubJson.decodeFromString<VaultRevealedItem>(
            """
            {
              "item": {
                "id": "vlt_login2",
                "kind": "website_login",
                "title": "Steam",
                "username": "gamer",
                "hasTotp": true,
                "otpType": "steam",
                "otpCounter": 12,
                "hasRecoveryCodes": true,
                "externalSource": "chrome"
              },
              "secret": {
                "password": "pw",
                "otpType": "steam",
                "otpCounter": 12,
                "recoveryCodes": ["ABCD-1234", "EFGH-5678"]
              },
              "totpCode": "R5K9M",
              "totpNextCode": "T2X8Q",
              "totpRemainingSec": 18,
              "otpType": "steam"
            }
            """.trimIndent(),
        )
        assertEquals("steam", loginRevealed.item.otpType)
        assertEquals(12L, loginRevealed.item.otpCounter)
        assertTrue(loginRevealed.item.hasRecoveryCodes)
        assertEquals(listOf("ABCD-1234", "EFGH-5678"), loginRevealed.secret.recoveryCodes)
        assertEquals("T2X8Q", loginRevealed.totpNextCode)
        assertEquals(listOf("CODE-1", "CODE-2"), parseVaultRecoveryCodes("  CODE-1 \n\n CODE-2\n"))

        val importPreview = HubJson.decodeFromString<VaultImportResult>(
            """
            {
              "detectedFormat": "cxf",
              "dryRun": true,
              "total": 3,
              "conflicts": 1,
              "identical": 1,
              "enriched": 1,
              "preview": [
                {"title": "GitHub", "kind": "website_login", "matchStatus": "identical"},
                {"title": "Linear", "kind": "website_login", "matchStatus": "enrichable", "mergedFields": ["totpSecret", "recoveryCodes"]},
                {"title": "AWS", "kind": "website_login", "conflict": true, "matchStatus": "conflict", "conflictReason": "password differs"}
              ]
            }
            """.trimIndent(),
        )
        assertEquals("cxf", importPreview.detectedFormat)
        assertEquals(1, importPreview.identical)
        assertEquals(1, importPreview.enriched)
        assertEquals(1, importPreview.conflicts)
        assertEquals(listOf("totpSecret", "recoveryCodes"), importPreview.preview[1].mergedFields)
        assertEquals("password differs", importPreview.preview[2].conflictReason)

        val importReqMap = VaultImportRequest(format = "cxf", source = "icloud", content = "{}", onConflict = "merge", autoApprove = false, dryRun = true).toBodyMap()
        assertEquals("cxf", importReqMap["format"])
        assertEquals("icloud", importReqMap["source"])
        assertEquals("merge", importReqMap["onConflict"])
        assertFalse(importReqMap["autoApprove"] as Boolean)

        val exportReqMap = VaultExportRequest(format = "cxf").toBodyMap()
        assertEquals("cxf", exportReqMap["format"])

        val passkeyInputMap = VaultUpsertInput(kind = "passkey", title = "GitHub", username = "jarvis", generatePasskey = true, passkeyRpId = "github.com", passkeyAlgorithm = -8).toBodyMap()
        assertEquals("passkey", passkeyInputMap["kind"])
        assertEquals(true, passkeyInputMap["generatePasskey"])
        assertEquals("github.com", passkeyInputMap["passkeyRpId"])
        assertEquals(-8, passkeyInputMap["passkeyAlgorithm"])

        val personalStatus = HubJson.decodeFromString<VaultStatus>("""{"unlocked":true,"totalItems":5,"personalInfoCount":2}""")
        assertEquals(2, personalStatus.personalInfoCount)
        val personalRevealed = HubJson.decodeFromString<VaultRevealedItem>(
            """
            {
              "item": {
                "id": "vlt_pi1",
                "kind": "personal_info",
                "title": "Passport",
                "subtitle": "Birth Date, Full Name, Passport No",
                "customFieldKeys": ["Birth Date", "Full Name", "Passport No"]
              },
              "secret": {
                "customFields": {
                  "Full Name": "ZHANG SAN",
                  "Passport No": "E12345678",
                  "Birth Date": "1995-06-15"
                }
              }
            }
            """.trimIndent(),
        )
        assertEquals("personal_info", personalRevealed.item.kind)
        assertEquals(listOf("Birth Date", "Full Name", "Passport No"), personalRevealed.item.customFieldKeys)
        assertEquals("E12345678", personalRevealed.secret.customFields?.get("Passport No"))
        val personalInputMap = VaultUpsertInput(
            kind = "personal_info",
            title = "Passport",
            customFields = mapOf("Passport No" to "E12345678"),
        ).toBodyMap()
        assertEquals("personal_info", personalInputMap["kind"])
        assertEquals(mapOf("Passport No" to "E12345678"), personalInputMap["customFields"])
    }

    @Test fun vaultOtpRequestEncodingResultDecodingCountdownAndHotpAdvance() {
        val totpReq = VaultOTPRequest(itemId = "vlt_totp").toBodyMap()
        assertEquals(mapOf("itemId" to "vlt_totp"), totpReq)

        val hotpReq = VaultOTPRequest(itemId = "vlt_hotp", advanceCounter = true).toBodyMap()
        assertEquals(mapOf("itemId" to "vlt_hotp", "advanceCounter" to true), hotpReq)

        val totpRes = HubJson.decodeFromString<VaultOTPResult>(
            """
            {
              "itemId": "vlt_totp",
              "title": "GitHub",
              "otpType": "totp",
              "code": "654321",
              "nextCode": "112233",
              "remainingSec": 29,
              "period": 30,
              "recoveryCodesCount": 3
            }
            """.trimIndent(),
        )
        assertEquals("totp", totpRes.otpType)
        assertEquals("654321", totpRes.code)
        assertEquals("112233", totpRes.nextCode)
        assertEquals(29, totpRes.remainingSec)
        assertEquals(30, totpRes.period)
        assertEquals(3, totpRes.recoveryCodesCount)

        val initialTotp = VaultRevealedItem(
            item = VaultItemSummary(id = "vlt_totp", kind = "website_login", title = "GitHub", hasTotp = true, otpType = "totp"),
            totpCode = "123456",
            totpRemainingSec = 1,
            otpType = "totp",
        )
        assertTrue(initialTotp.isTimeBasedOtp())
        assertFalse(initialTotp.isHotp())
        val refreshedTotp = initialTotp.applyingOTPResult(totpRes, advancedCounter = false)
        assertEquals("654321", refreshedTotp.totpCode)
        assertEquals("112233", refreshedTotp.totpNextCode)
        assertEquals(29, refreshedTotp.totpRemainingSec)
        assertEquals(30, refreshedTotp.resolvedOtpPeriod())

        val anchor = VaultOTPCountdownAnchor(initialRemainingSec = 10, period = 30, fetchedAtMs = 1_000L)
        assertEquals(10, anchor.remainingSeconds(1_000L))
        assertFalse(anchor.needsRefresh(10_999L))
        assertEquals(1, anchor.remainingSeconds(10_999L))
        assertEquals(0, anchor.remainingSeconds(11_000L))
        assertTrue(anchor.needsRefresh(11_000L))
        assertEquals(0, anchor.remainingSeconds(500L))
        assertTrue(anchor.needsRefresh(500L))

        val backedOff = VaultOTPCountdownAnchor(initialRemainingSec = 0, period = 30, fetchedAtMs = 11_000L, retryAfterMs = 13_000L)
        assertFalse(backedOff.needsRefresh(12_000L))
        assertTrue(backedOff.needsRefresh(13_000L))

        val initialHotp = VaultRevealedItem(
            item = VaultItemSummary(id = "vlt_hotp", kind = "website_login", title = "Corp VPN", hasTotp = true, otpType = "hotp", otpCounter = 0L),
            totpCode = "755224",
            otpType = "hotp",
        )
        assertTrue(initialHotp.isHotp())
        assertFalse(initialHotp.isTimeBasedOtp())
        assertEquals(0L, initialHotp.resolvedOtpCounter())

        val hotpAdvanceRes = HubJson.decodeFromString<VaultOTPResult>(
            """
            {
              "itemId": "vlt_hotp",
              "title": "Corp VPN",
              "otpType": "hotp",
              "code": "755224",
              "nextCode": "287082",
              "counter": 0,
              "recoveryCodesCount": 0
            }
            """.trimIndent(),
        )
        val advancedHotp = initialHotp.applyingOTPResult(hotpAdvanceRes, advancedCounter = true)
        assertEquals("287082", advancedHotp.totpCode)
        assertNull(advancedHotp.totpNextCode)
        assertNull(advancedHotp.totpRemainingSec)
        assertEquals(1L, advancedHotp.resolvedOtpCounter())
        assertEquals(1L, advancedHotp.item.otpCounter)
        assertEquals(1L, advancedHotp.secret.otpCounter)

        val fallbackHotpRes = VaultOTPResult(itemId = "vlt_hotp", otpType = "hotp", code = "359152", nextCode = null, counter = 2L)
        val advancedFallback = advancedHotp.applyingOTPResult(fallbackHotpRes, advancedCounter = true)
        assertEquals("359152", advancedFallback.totpCode)
        assertEquals(2L, advancedFallback.resolvedOtpCounter())
    }
}
