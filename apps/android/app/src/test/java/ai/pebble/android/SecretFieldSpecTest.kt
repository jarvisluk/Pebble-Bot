package ai.pebble.android

import ai.pebble.android.data.HubJson
import ai.pebble.android.data.PendingSecretRequest
import ai.pebble.android.data.SecretFieldSpec
import kotlinx.serialization.decodeFromString
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class SecretFieldSpecTest {
    @Test fun plaintextKindsRemainUnmaskedEvenWhenLegacySecretIsTrue() {
        val emailOmitted = HubJson.decodeFromString<SecretFieldSpec>("""{"name":"email","label":"Email","kind":"email"}""")
        val emailLegacy = HubJson.decodeFromString<SecretFieldSpec>("""{"name":"email","label":"Email","kind":"email","secret":true}""")
        val usernameLegacy = HubJson.decodeFromString<SecretFieldSpec>("""{"name":"user","label":"User","kind":"username","secret":true}""")
        val textLegacy = HubJson.decodeFromString<SecretFieldSpec>("""{"name":"note","label":"Note","kind":"text","secret":true}""")

        assertFalse(emailOmitted.isMasked)
        assertFalse(emailLegacy.isMasked)
        assertFalse(usernameLegacy.isMasked)
        assertFalse(textLegacy.isMasked)
    }

    @Test fun sensitiveAndUnknownKindsDefaultToMasked() {
        val passwordOmitted = HubJson.decodeFromString<SecretFieldSpec>("""{"name":"pw","label":"Password","kind":"password"}""")
        val otpOmitted = HubJson.decodeFromString<SecretFieldSpec>("""{"name":"otp","label":"OTP","kind":"otp"}""")
        val tokenOmitted = HubJson.decodeFromString<SecretFieldSpec>("""{"name":"tok","label":"Token","kind":"token"}""")
        val unknownOmitted = HubJson.decodeFromString<SecretFieldSpec>("""{"name":"custom","label":"Custom"}""")
        val passwordExplicitFalse = HubJson.decodeFromString<SecretFieldSpec>("""{"name":"pw","label":"Password","kind":"password","secret":false}""")

        assertTrue(passwordOmitted.isMasked)
        assertTrue(otpOmitted.isMasked)
        assertTrue(tokenOmitted.isMasked)
        assertTrue(unknownOmitted.isMasked)
        assertFalse(passwordExplicitFalse.isMasked)
    }

    @Test fun prefillAllowsNonSensitiveOnlyAndSupportsDirectSubmit() {
        val emailField = HubJson.decodeFromString<SecretFieldSpec>("""{"name":"email","label":"Email","kind":"email","value":"alice@acme.com"}""")
        val userField = HubJson.decodeFromString<SecretFieldSpec>("""{"name":"user","label":"User","kind":"username","defaultValue":"octocat"}""")
        val secretEmail = HubJson.decodeFromString<SecretFieldSpec>("""{"name":"email","label":"Email","kind":"email","secret":true,"value":"hidden@acme.com"}""")
        val plainPw = HubJson.decodeFromString<SecretFieldSpec>("""{"name":"pw","label":"Password","kind":"password","secret":false,"value":"leaked"}""")
        val apiKey = HubJson.decodeFromString<SecretFieldSpec>("""{"name":"api_key","label":"Key","kind":"text","secret":false,"value":"sk-123"}""")

        assertEquals("alice@acme.com", emailField.prefillValue)
        assertEquals("octocat", userField.prefillValue)
        assertNull(secretEmail.prefillValue)
        assertNull(plainPw.prefillValue)
        assertNull(apiKey.prefillValue)

        val vaultReq = HubJson.decodeFromString<PendingSecretRequest>(
            """{"id":"sec_1","botId":"ops","label":"GitHub","delivery":"file","fields":[{"name":"username","label":"Username","kind":"username","required":true},{"name":"password","label":"Password","kind":"password","value":"nope","required":true}],"providerMatches":[{"provider":"onepassword","itemId":"op1","title":"1P","username":"opuser"},{"provider":"vault","itemId":"vlt_1","title":"Vault","username":"vaultuser"}]}"""
        )
        val initVals = vaultReq.initialFieldValues()
        assertEquals(mapOf("username" to "vaultuser"), initVals)
        assertFalse(vaultReq.canSubmit("", initVals))
        assertTrue(vaultReq.canSubmit("", initVals + ("password" to "pw")))

        val singlePrefilled = HubJson.decodeFromString<PendingSecretRequest>(
            """{"id":"sec_2","botId":"ops","label":"Confirm Account","delivery":"file","fields":[{"name":"email","label":"Email","kind":"email","value":"alice@acme.com","required":true}]}"""
        )
        assertTrue(singlePrefilled.canSubmit("", singlePrefilled.initialFieldValues()))
    }
}
