package ai.pebble.android

import ai.pebble.android.data.HubJson
import ai.pebble.android.data.PendingSecretRequest
import ai.pebble.android.data.VaultItemSummary
import ai.pebble.android.data.VaultRevealedItem
import ai.pebble.android.data.VaultStatus
import ai.pebble.android.ui.settings.formatVaultEnvText
import ai.pebble.android.ui.settings.parseVaultEnvText
import kotlinx.serialization.decodeFromString
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class VaultModelsTest {
    @Test
    fun parsesAndFormatsDotEnvLines() {
        val parsed = parseVaultEnvText(
            """
            # comment
            export OPENAI_API_KEY="sk-test-123"
            GITHUB_TOKEN='ghp_abc'
            EMPTY_VAL=
            """.trimIndent(),
        )
        assertEquals(
            mapOf(
                "OPENAI_API_KEY" to "sk-test-123",
                "GITHUB_TOKEN" to "ghp_abc",
                "EMPTY_VAL" to "",
            ),
            parsed,
        )
        assertEquals(
            "EMPTY_VAL=\nGITHUB_TOKEN=ghp_abc\nOPENAI_API_KEY=sk-test-123",
            formatVaultEnvText(parsed),
        )
    }

    @Test
    fun decodesVaultStatusAndRevealedPayload() {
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
        assertTrue(status.unlocked)
        assertEquals("pqc-v1", status.suite)
        assertEquals(3, status.totalItems)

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
              "secret": {
                "password": "s3cr3t"
              },
              "totpCode": "123456",
              "totpRemainingSec": 24
            }
            """.trimIndent(),
        )
        assertEquals("GitHub", revealed.item.title)
        assertEquals("s3cr3t", revealed.secret.password)
        assertEquals("123456", revealed.totpCode)
        assertEquals(24, revealed.totpRemainingSec)

        val secReq = HubJson.decodeFromString<PendingSecretRequest>(
            """
            {
              "id": "sec_1",
              "botId": "coder",
              "label": "GitHub Login",
              "delivery": "file",
              "defaultSaveToVault": true,
              "providerMatches": [
                {"provider": "vault", "itemId": "vlt_1", "title": "GitHub", "username": "jarvis"}
              ]
            }
            """.trimIndent(),
        )
        assertEquals(true, secReq.defaultSaveToVault)
        assertEquals("vault", secReq.providerMatches?.firstOrNull()?.provider)
    }
}
