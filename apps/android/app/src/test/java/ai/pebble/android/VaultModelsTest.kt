package ai.pebble.android
import ai.pebble.android.data.HubJson; import ai.pebble.android.data.PendingSecretRequest; import ai.pebble.android.data.VaultExportRequest; import ai.pebble.android.data.VaultImportRequest; import ai.pebble.android.data.VaultImportResult; import ai.pebble.android.data.VaultItemSummary; import ai.pebble.android.data.VaultRevealedItem; import ai.pebble.android.data.VaultStatus; import ai.pebble.android.data.VaultUpsertInput; import ai.pebble.android.ui.settings.formatVaultEnvText; import ai.pebble.android.ui.settings.parseVaultEnvText; import ai.pebble.android.ui.settings.parseVaultRecoveryCodes; import kotlinx.serialization.decodeFromString; import org.junit.Assert.assertEquals; import org.junit.Assert.assertFalse; import org.junit.Assert.assertTrue; import org.junit.Test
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
    }

    @Test fun decodesPaymentCardBankAddressAndGrant() {
        val status = HubJson.decodeFromString<VaultStatus>(
            """
            {
              "unlocked": true,
              "suite": "pqc-v1",
              "totalItems": 6,
              "paymentCardCount": 1,
              "bankAccountCount": 1,
              "billingAddressCount": 1
            }
            """.trimIndent(),
        )
        assertEquals(1, status.paymentCardCount)
        assertEquals(1, status.bankAccountCount)
        assertEquals(1, status.billingAddressCount)

        val card = HubJson.decodeFromString<VaultItemSummary>(
            """
            {
              "id": "vlt_card_1",
              "kind": "payment_card",
              "subkind": "credit",
              "title": "Main Visa",
              "cardBrand": "visa",
              "cardLast4": "4242",
              "cardExpMonth": 12,
              "cardExpYear": 2030,
              "hasCvv": true
            }
            """.trimIndent(),
        )
        assertEquals("payment_card", card.kind)
        assertEquals("visa", card.cardBrand)
        assertEquals("4242", card.cardLast4)
        assertEquals(12, card.cardExpMonth)
        assertEquals(2030, card.cardExpYear)
        assertEquals(true, card.hasCvv)
        assertEquals("VISA ••••4242 12/30", ai.pebble.android.ui.settings.vaultPaymentMaskedSubtitle(card))

        val grant = HubJson.decodeFromString<ai.pebble.android.data.PaymentGrant>(
            """
            {
              "id": "pg_1",
              "cardItemId": "vlt_card_1",
              "originHostId": "host_1",
              "maxAmountMinor": 5000,
              "currency": "USD",
              "merchantAllowlist": ["stripe.com"],
              "maxUses": 2,
              "usedCount": 1,
              "status": "active",
              "expiresAt": "2026-12-21T00:00:00Z",
              "createdAt": "2026-12-20T00:00:00Z"
            }
            """.trimIndent(),
        )
        assertEquals("pg_1", grant.id)
        assertEquals(5000L, grant.maxAmountMinor)
        assertEquals("USD", grant.currency)
        assertEquals(listOf("stripe.com"), grant.merchantAllowlist)
        assertEquals("active", grant.status)
    }
}
