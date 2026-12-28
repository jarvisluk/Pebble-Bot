package ai.pebble.android.ui.theme

import androidx.compose.ui.graphics.Color
import kotlin.math.max
import kotlin.math.min
import kotlin.math.pow
import kotlin.math.roundToInt
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class BotPaletteContrastTest {
    private fun colorToHex(c: Color): String {
        val r = (c.red * 255f).roundToInt().coerceIn(0, 255)
        val g = (c.green * 255f).roundToInt().coerceIn(0, 255)
        val b = (c.blue * 255f).roundToInt().coerceIn(0, 255)
        return String.format("#%02x%02x%02x", r, g, b)
    }

    private fun srgbToLin(v: Double): Double =
        if (v <= 0.04045) v / 12.92 else ((v + 0.055) / 1.055).pow(2.4)

    private fun relLum(c: Color): Double =
        0.2126 * srgbToLin(c.red.toDouble()) +
            0.7152 * srgbToLin(c.green.toDouble()) +
            0.0722 * srgbToLin(c.blue.toDouble())

    private fun contrast(a: Color, b: Color): Double {
        val l1 = relLum(a)
        val l2 = relLum(b)
        return (max(l1, l2) + 0.05) / (min(l1, l2) + 0.05)
    }

    @Test
    fun allHuesAndExtremesPassContrastAndParityGates() {
        val darkPal = PebblePalette.of(dark = true)
        val lightPal = PebblePalette.of(dark = false)
        val samples = BotColors + listOf(
            "#c06088", "#6068c8", "#ec4899", "#ef4444", "#f97316", "#eab308",
            "#22c55e", "#06b6d4", "#3b82f6", "#8b5cf6", "#f9a8d4", "#1e3a8a",
            "#71717a", "#ffffff", "#000000", "#ffff00", "#00ffff", "#00ff00",
        )
        for (hex in samples) {
            val d = darkPal.bot("test", 0, custom = hex)
            val l = lightPal.bot("test", 0, custom = hex)
            assertEquals("dark bubbleText $hex", "#ffffff", colorToHex(d.bubbleText))
            assertEquals("dark onAccent $hex", "#ffffff", colorToHex(d.onAccent))
            assertEquals("dark accent==bubbleBg $hex", colorToHex(d.bubbleBg), colorToHex(d.accent))
            assertTrue("dark bubble contrast $hex=${contrast(d.bubbleBg, d.bubbleText)}", contrast(d.bubbleBg, d.bubbleText) >= 4.5)
            assertTrue("dark collab contrast $hex=${contrast(d.collabInk, d.collabBg)}", contrast(d.collabInk, d.collabBg) >= 5.5)
            assertTrue("dark soft contrast $hex=${contrast(darkPal.text, d.soft)}", contrast(darkPal.text, d.soft) >= 6.0)
            assertTrue("dark ink on card $hex=${contrast(d.collabInk, darkPal.card)}", contrast(d.collabInk, darkPal.card) >= 4.5)

            assertEquals("light bubbleText $hex", "#171717", colorToHex(l.bubbleText))
            assertTrue("light bubble contrast $hex=${contrast(l.bubbleBg, l.bubbleText)}", contrast(l.bubbleBg, l.bubbleText) >= 10.0)
            assertTrue("light accent contrast $hex=${contrast(l.accent, l.onAccent)}", contrast(l.accent, l.onAccent) >= 3.0)
            assertTrue("light collab contrast $hex=${contrast(l.collabInk, l.collabBg)}", contrast(l.collabInk, l.collabBg) >= 5.0)
            assertTrue("light ink on card $hex=${contrast(l.collabInk, lightPal.card)}", contrast(l.collabInk, lightPal.card) >= 4.5)
        }
        val prismDark = darkPal.bot("prism", 0, custom = "#c06088")
        assertEquals("#ab4e76", colorToHex(prismDark.bubbleBg))
        val sageDark = darkPal.bot("pebble", 0, custom = "#7aaa98")
        assertEquals("#507e6e", colorToHex(sageDark.bubbleBg))
    }
}
