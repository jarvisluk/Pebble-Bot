package ai.pebble.android

import ai.pebble.android.data.HubJson
import ai.pebble.android.data.SecretFieldSpec
import kotlinx.serialization.decodeFromString
import org.junit.Assert.assertFalse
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
}
