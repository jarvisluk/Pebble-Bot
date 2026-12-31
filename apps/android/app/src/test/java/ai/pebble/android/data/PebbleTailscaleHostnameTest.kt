package ai.pebble.android.data

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class PebbleTailscaleHostnameTest {
    private fun assertValidDNSLabel(label: String) {
        assertTrue("empty label", label.isNotEmpty())
        assertTrue("label too long: ${label.length} ($label)", label.length <= 63)
        assertFalse("leading dash: $label", label.startsWith("-"))
        assertFalse("trailing dash: $label", label.endsWith("-"))
        assertFalse("double dash: $label", label.contains("--"))
        assertFalse("must never be localhost: $label", label == "localhost" || label.endsWith("-localhost"))
        assertTrue(
            "non-DNS characters in $label",
            label.all { (it in 'a'..'z') || (it in '0'..'9') || it == '-' },
        )
    }

    @Test
    fun prefersDeviceNameAndFallsBackToModel() {
        assertEquals(
            "pebble-pixel-9-pro",
            PebbleTailscaleHostname.build(deviceName = "Pixel 9 Pro", manufacturer = "Google", model = "Pixel 9 Pro"),
        )
        assertEquals(
            "pebble-pixel-9-pro",
            PebbleTailscaleHostname.build(deviceName = "", manufacturer = "Google", model = "Pixel 9 Pro"),
        )
        assertEquals(
            "pebble-samsung-sm-s928b",
            PebbleTailscaleHostname.build(deviceName = null, manufacturer = "Samsung", model = "SM-S928B"),
        )
        assertEquals(
            "pebble-junrong-pixel",
            PebbleTailscaleHostname.build(deviceName = "Junrong's Pixel", manufacturer = "Google", model = "Pixel 9 Pro"),
        )
        assertEquals(
            "pebble-oneplus-13",
            PebbleTailscaleHostname.build(deviceName = "Android", manufacturer = "OnePlus", model = "OnePlus 13"),
        )
        assertEquals(
            "pebble-cafe-phone",
            PebbleTailscaleHostname.build(deviceName = "Café Phone", manufacturer = "Google", model = "Pixel 9 Pro"),
        )
    }

    @Test
    fun handlesChineseAndNonAsciiDeterministically() {
        val zhOnly = PebbleTailscaleHostname.build(deviceName = "骏荣的手机", manufacturer = "Google", model = "Pixel 9 Pro") // i18n:allow-cjk
        val zhOther = PebbleTailscaleHostname.build(deviceName = "备用手机", manufacturer = "Google", model = "Pixel 9 Pro") // i18n:allow-cjk
        assertValidDNSLabel(zhOnly)
        assertTrue("expected readable model prefix + hash, got $zhOnly", zhOnly.startsWith("pebble-pixel-9-pro-"))
        assertEquals(
            "must be deterministic across restarts",
            zhOnly,
            PebbleTailscaleHostname.build(deviceName = "骏荣的手机", manufacturer = "Google", model = "Pixel 9 Pro"), // i18n:allow-cjk
        )
        assertNotEquals("distinct Chinese names should not collide", zhOnly, zhOther)

        val zhMixed = PebbleTailscaleHostname.build(deviceName = "骏荣的 Pixel 9", manufacturer = "Google", model = "Pixel 9 Pro") // i18n:allow-cjk
        assertValidDNSLabel(zhMixed)
        assertTrue("expected mixed ASCII + hash, got $zhMixed", zhMixed.startsWith("pebble-pixel-9-"))
    }

    @Test
    fun blocksLocalhostAndCapsLength() {
        for (bad in listOf("localhost", "LOCALHOST", "localhost.localdomain", "pebble-mobile-localhost", "  ", "!!!")) {
            val got = PebbleTailscaleHostname.build(deviceName = bad, manufacturer = "Google", model = "Pixel 9 Pro")
            assertEquals("placeholder '$bad' should fall back to model", "pebble-pixel-9-pro", got)
            assertFalse(got.contains("localhost"))
        }

        val allEmpty = PebbleTailscaleHostname.build(deviceName = "localhost", manufacturer = "", model = "localhost")
        assertEquals("pebble-android", allEmpty)

        val special = PebbleTailscaleHostname.build(
            deviceName = "  My___Work!!Phone---01.local  ",
            manufacturer = "Google",
            model = "Pixel 9 Pro",
        )
        assertEquals("pebble-my-work-phone-01", special)

        val overlong = PebbleTailscaleHostname.build(
            deviceName = "very-long-android-device-name-".repeat(5),
            manufacturer = "Google",
            model = "Pixel 9 Pro",
        )
        assertValidDNSLabel(overlong)
        assertTrue(overlong.length <= 63)

        val overlongZh = PebbleTailscaleHostname.build(
            deviceName = "骏荣的" + "very-long-pixel-device-".repeat(4), // i18n:allow-cjk
            manufacturer = "Google",
            model = "Pixel 9 Pro",
        )
        assertValidDNSLabel(overlongZh)
        assertTrue(overlongZh.length <= 63)

        assertEquals(
            "pebble-pixel-9-pro",
            PebbleTailscaleHostname.normalizeExplicit("pebble-mobile-localhost", fallback = "pebble-pixel-9-pro"),
        )
    }
}
