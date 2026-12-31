package ai.pebble.android.ui.theme

import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.ExperimentalMaterial3ExpressiveApi
import androidx.compose.material3.MaterialExpressiveTheme
import androidx.compose.material3.MotionScheme
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.remember
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import java.util.concurrent.ConcurrentHashMap
import kotlin.math.PI
import kotlin.math.atan2
import kotlin.math.cbrt
import kotlin.math.cos
import kotlin.math.hypot
import kotlin.math.max
import kotlin.math.min
import kotlin.math.pow
import kotlin.math.roundToInt
import kotlin.math.sin

const val PEBBLE_COLOR_HEX = "#7aaa98"
val BotColors = listOf("#d9774b", "#e0a23a", "#7fa14a", PEBBLE_COLOR_HEX, "#5b8bb5", "#9a7bc0", "#c4605e")

private val HEX_LOWER_DIGITS = charArrayOf('0', '1', '2', '3', '4', '5', '6', '7', '8', '9', 'a', 'b', 'c', 'd', 'e', 'f')
private val CONTRAST_DARK_COLOR = colorFromHex("#171717")
private val CONTRAST_LIGHT_COLOR = colorFromHex("#ffffff")
private const val RGB_DARK_SOFT_BASE = 0x141416
private const val RGB_DARK_COLLAB_BASE = 0x171717
private const val RGB_WHITE = 0xffffff
private const val BOT_ACCENT_CACHE_MAX = 128

private inline fun hexNibble(c: Char): Int = when (c) {
    in '0'..'9' -> c - '0'
    in 'a'..'f' -> c - 'a' + 10
    in 'A'..'F' -> c - 'A' + 10
    else -> -1
}

internal fun parseRgbPacked(hex: String): Int {
    val len = hex.length
    var s = 0
    while (s < len && hex[s] <= ' ') s++
    var e = len
    while (e > s && hex[e - 1] <= ' ') e--
    if (s < e && hex[s] == '#') s++
    val n = e - s
    if (n == 6) {
        val r1 = hexNibble(hex[s])
        val r2 = hexNibble(hex[s + 1])
        val g1 = hexNibble(hex[s + 2])
        val g2 = hexNibble(hex[s + 3])
        val b1 = hexNibble(hex[s + 4])
        val b2 = hexNibble(hex[s + 5])
        val all = r1 or r2 or g1 or g2 or b1 or b2
        if (all < 0) return 0
        return (r1 shl 20) or (r2 shl 16) or (g1 shl 12) or (g2 shl 8) or (b1 shl 4) or b2
    }
    if (n == 3) {
        val r = hexNibble(hex[s])
        val g = hexNibble(hex[s + 1])
        val b = hexNibble(hex[s + 2])
        if ((r or g or b) < 0) return 0
        return ((r * 17) shl 16) or ((g * 17) shl 8) or (b * 17)
    }
    if (n == 0) return 0
    var acc = 0L
    var neg = false
    var i = s
    if (hex[i] == '-') {
        neg = true
        i++
        if (i >= e) return 0
    } else if (hex[i] == '+') {
        i++
        if (i >= e) return 0
    }
    while (i < e) {
        val d = hexNibble(hex[i])
        if (d < 0) return 0
        acc = (acc shl 4) or d.toLong()
        i++
    }
    val v = if (neg) -acc else acc
    return (v and 0xFFFFFFL).toInt()
}

private fun colorFromPackedRgb(rgb: Int): Color {
    val r = (rgb ushr 16) and 0xff
    val g = (rgb ushr 8) and 0xff
    val b = rgb and 0xff
    return Color(red = (r / 255.0).toFloat(), green = (g / 255.0).toFloat(), blue = (b / 255.0).toFloat(), alpha = 1f)
}

private fun mixRgbToColor(rgbA: Int, rgbB: Int, wa: Double): Color {
    val w = wa.coerceIn(0.0, 1.0)
    val inv = 1.0 - w
    val r = (((rgbA ushr 16) and 0xff) * w + ((rgbB ushr 16) and 0xff) * inv).roundToInt()
    val g = (((rgbA ushr 8) and 0xff) * w + ((rgbB ushr 8) and 0xff) * inv).roundToInt()
    val b = ((rgbA and 0xff) * w + (rgbB and 0xff) * inv).roundToInt()
    return Color(red = (r / 255.0).toFloat(), green = (g / 255.0).toFloat(), blue = (b / 255.0).toFloat(), alpha = 1f)
}

fun normalizeBotHex(raw: String?): String? {
    if (raw.isNullOrEmpty()) return null
    val len = raw.length
    var s = 0
    while (s < len && raw[s] <= ' ') s++
    var e = len
    while (e > s && raw[e - 1] <= ' ') e--
    if (e - s != 7 || raw[s] != '#') return null
    var needsLower = false
    for (i in (s + 1) until e) {
        val c = raw[i]
        when {
            c in '0'..'9' || c in 'a'..'f' -> Unit
            c in 'A'..'F' -> needsLower = true
            else -> return null
        }
    }
    if (!needsLower && s == 0 && e == len) return raw
    val chars = CharArray(7)
    chars[0] = '#'
    for (i in 1..6) {
        val c = raw[s + i]
        chars[i] = if (c in 'A'..'F') (c.code + 32).toChar() else c
    }
    return String(chars)
}

fun botColorHex(id: String, index: Int = -1, custom: String? = null): String {
    normalizeBotHex(custom)?.let { return it }
    val h = pebbleHash(id.ifEmpty { "?" })
    val idx = if (index >= 0) index % BotColors.size else (h % BotColors.size.toUInt()).toInt()
    return BotColors[idx]
}

fun mixHex(a: String, b: String, wa: Double): String {
    val rgbA = parseRgbPacked(a)
    val rgbB = parseRgbPacked(b)
    val w = wa.coerceIn(0.0, 1.0)
    val inv = 1.0 - w
    val r = (((rgbA ushr 16) and 0xff) * w + ((rgbB ushr 16) and 0xff) * inv).roundToInt().coerceIn(0, 255)
    val g = (((rgbA ushr 8) and 0xff) * w + ((rgbB ushr 8) and 0xff) * inv).roundToInt().coerceIn(0, 255)
    val bl = ((rgbA and 0xff) * w + (rgbB and 0xff) * inv).roundToInt().coerceIn(0, 255)
    val digits = HEX_LOWER_DIGITS
    val chars = CharArray(7)
    chars[0] = '#'
    chars[1] = digits[r ushr 4]
    chars[2] = digits[r and 0x0f]
    chars[3] = digits[g ushr 4]
    chars[4] = digits[g and 0x0f]
    chars[5] = digits[bl ushr 4]
    chars[6] = digits[bl and 0x0f]
    return String(chars)
}

private fun srgbChannelToLinear(c: Int): Double {
    val v = c / 255.0
    return if (v <= 0.04045) v / 12.92 else ((v + 0.055) / 1.055).pow(2.4)
}

private fun linearChannelToSrgbByte(c: Double): Int {
    val v = c.coerceIn(0.0, 1.0)
    val s = if (v <= 0.0031308) 12.92 * v else 1.055 * v.pow(1.0 / 2.4) - 0.055
    return (s * 255.0).roundToInt().coerceIn(0, 255)
}

private fun wcagRelativeLuminancePacked(rgb: Int): Double {
    val r = (rgb ushr 16) and 0xff
    val g = (rgb ushr 8) and 0xff
    val b = rgb and 0xff
    return 0.2126 * srgbChannelToLinear(r) + 0.7152 * srgbChannelToLinear(g) + 0.0722 * srgbChannelToLinear(b)
}

private fun wcagContrastRatioPacked(rgbA: Int, rgbB: Int): Double {
    val l1 = wcagRelativeLuminancePacked(rgbA)
    val l2 = wcagRelativeLuminancePacked(rgbB)
    return (max(l1, l2) + 0.05) / (min(l1, l2) + 0.05)
}

private fun rgbPackedToOklch(rgb: Int): DoubleArray {
    val rl = srgbChannelToLinear((rgb ushr 16) and 0xff)
    val gl = srgbChannelToLinear((rgb ushr 8) and 0xff)
    val bl = srgbChannelToLinear(rgb and 0xff)
    val l = 0.4122214708 * rl + 0.5363325363 * gl + 0.0514459929 * bl
    val m = 0.2119034982 * rl + 0.6806995451 * gl + 0.1073969566 * bl
    val s = 0.0883024619 * rl + 0.2817188376 * gl + 0.6299787005 * bl
    val l_ = cbrt(l)
    val m_ = cbrt(m)
    val s_ = cbrt(s)
    val L = 0.2104542553 * l_ + 0.7936177850 * m_ - 0.0040720468 * s_
    val a = 1.9779984951 * l_ - 2.4285922050 * m_ + 0.4505937099 * s_
    val b = 0.0259040371 * l_ + 0.7827717662 * m_ - 0.8086757660 * s_
    val C = hypot(a, b)
    var H = atan2(b, a) * 180.0 / PI
    if (H < 0.0) H += 360.0
    return doubleArrayOf(L, C, H)
}

private fun oklchToLinearRgb(L: Double, C: Double, H: Double): DoubleArray {
    val rad = H * PI / 180.0
    val a = C * cos(rad)
    val b = C * sin(rad)
    val l_ = L + 0.3963377774 * a + 0.2158037573 * b
    val m_ = L - 0.1055613458 * a - 0.0638541728 * b
    val s_ = L - 0.0894841775 * a - 1.2914855480 * b
    val l = l_ * l_ * l_
    val m = m_ * m_ * m_
    val s = s_ * s_ * s_
    return doubleArrayOf(
        +4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s,
        -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s,
        -0.0041960863 * l - 0.7034186147 * m + 1.7076147010 * s,
    )
}

private fun inSrgbGamut(lin: DoubleArray): Boolean =
    lin[0] >= -0.0005 && lin[0] <= 1.0005 && lin[1] >= -0.0005 && lin[1] <= 1.0005 && lin[2] >= -0.0005 && lin[2] <= 1.0005

private fun oklchToPackedRgbGamut(L: Double, C: Double, H: Double): Int {
    var lin = oklchToLinearRgb(L, C, H)
    if (!inSrgbGamut(lin)) {
        var lo = 0.0
        var hi = C
        repeat(18) {
            val mid = (lo + hi) * 0.5
            val cand = oklchToLinearRgb(L, mid, H)
            if (inSrgbGamut(cand)) lo = mid else hi = mid
        }
        lin = oklchToLinearRgb(L, lo, H)
    }
    val r = linearChannelToSrgbByte(lin[0])
    val g = linearChannelToSrgbByte(lin[1])
    val b = linearChannelToSrgbByte(lin[2])
    return (r shl 16) or (g shl 8) or b
}

fun contrastText(hex: String): Color {
    val rgb = parseRgbPacked(hex)
    return if (wcagRelativeLuminancePacked(rgb) > 0.30) CONTRAST_DARK_COLOR else CONTRAST_LIGHT_COLOR
}

@Immutable
data class BotAccent(
    val accent: Color,
    val onAccent: Color,
    val bubbleBg: Color,
    val bubbleText: Color,
    val soft: Color,
    val collabBg: Color,
    val collabInk: Color,
)

private fun computeBotAccent(hex: String, dark: Boolean): BotAccent {
    val rgb = parseRgbPacked(hex)
    val oklch = rgbPackedToOklch(rgb)
    val L = oklch[0]
    val C = oklch[1]
    val H = oklch[2]
    val chromatic = C > 0.02
    if (dark) {
        val bC = if (chromatic) min(C, 0.16) else C
        val bL = min(max(L * 0.90, 0.46), 0.58)
        var bubbleRgb = oklchToPackedRgbGamut(bL, bC, H)
        if (wcagContrastRatioPacked(bubbleRgb, RGB_WHITE) < 4.6) {
            var lo = 0.26
            var hi = bL
            repeat(18) {
                val mid = (lo + hi) * 0.5
                val cand = oklchToPackedRgbGamut(mid, bC, H)
                if (wcagContrastRatioPacked(cand, RGB_WHITE) >= 4.6) lo = mid else hi = mid
            }
            bubbleRgb = oklchToPackedRgbGamut(lo, bC, H)
        }
        val dsC = if (chromatic) min(max(C * 0.40, 0.026), 0.056) else C * 0.3
        val softRgb = oklchToPackedRgbGamut(0.285, dsC, H)
        val dcBgC = if (chromatic) min(max(C * 0.36, 0.024), 0.052) else C * 0.3
        val collabBgRgb = oklchToPackedRgbGamut(0.265, dcBgC, H)
        val dcInkC = if (chromatic) min(max(C * 0.90, 0.055), 0.140) else C * 0.4
        var collabInkRgb = oklchToPackedRgbGamut(0.79, dcInkC, H)
        if (wcagContrastRatioPacked(collabInkRgb, collabBgRgb) < 5.8) {
            var lo = 0.79
            var hi = 0.96
            repeat(16) {
                val mid = (lo + hi) * 0.5
                val cand = oklchToPackedRgbGamut(mid, dcInkC, H)
                if (wcagContrastRatioPacked(cand, collabBgRgb) >= 5.8) hi = mid else lo = mid
            }
            collabInkRgb = oklchToPackedRgbGamut(hi, dcInkC, H)
        }
        val bubbleColor = colorFromPackedRgb(bubbleRgb)
        return BotAccent(
            accent = bubbleColor,
            onAccent = CONTRAST_LIGHT_COLOR,
            bubbleBg = bubbleColor,
            bubbleText = CONTRAST_LIGHT_COLOR,
            soft = colorFromPackedRgb(softRgb),
            collabBg = colorFromPackedRgb(collabBgRgb),
            collabInk = colorFromPackedRgb(collabInkRgb),
        )
    } else {
        val accentRgb = if (L > 0.88) oklchToPackedRgbGamut(0.82, min(C, 0.16), H) else rgb
        val onAccent = if (wcagRelativeLuminancePacked(accentRgb) > 0.30) CONTRAST_DARK_COLOR else CONTRAST_LIGHT_COLOR
        val lbC = if (chromatic) min(max(C * 0.34, 0.022), 0.052) else C * 0.25
        val bubbleRgb = oklchToPackedRgbGamut(0.918, lbC, H)
        val lcBgC = if (chromatic) min(max(C * 0.26, 0.018), 0.038) else C * 0.25
        val collabBgRgb = oklchToPackedRgbGamut(0.945, lcBgC, H)
        val lcInkC = if (chromatic) min(max(C * 0.85, 0.055), 0.135) else C * 0.4
        var collabInkRgb = oklchToPackedRgbGamut(0.46, lcInkC, H)
        if (wcagContrastRatioPacked(collabInkRgb, collabBgRgb) < 5.5) {
            var lo = 0.22
            var hi = 0.46
            repeat(16) {
                val mid = (lo + hi) * 0.5
                val cand = oklchToPackedRgbGamut(mid, lcInkC, H)
                if (wcagContrastRatioPacked(cand, collabBgRgb) >= 5.5) lo = mid else hi = mid
            }
            collabInkRgb = oklchToPackedRgbGamut(lo, lcInkC, H)
        }
        val bubbleColor = colorFromPackedRgb(bubbleRgb)
        return BotAccent(
            accent = colorFromPackedRgb(accentRgb),
            onAccent = onAccent,
            bubbleBg = bubbleColor,
            bubbleText = CONTRAST_DARK_COLOR,
            soft = bubbleColor,
            collabBg = colorFromPackedRgb(collabBgRgb),
            collabInk = colorFromPackedRgb(collabInkRgb),
        )
    }
}

private val defaultDarkBotAccents: Array<BotAccent> = Array(BotColors.size) { i -> computeBotAccent(BotColors[i], dark = true) }
private val defaultLightBotAccents: Array<BotAccent> = Array(BotColors.size) { i -> computeBotAccent(BotColors[i], dark = false) }
private val customDarkBotAccentCache = ConcurrentHashMap<String, BotAccent>()
private val customLightBotAccentCache = ConcurrentHashMap<String, BotAccent>()

@Immutable
data class PebblePalette(
    val dark: Boolean,
    val page: Color,
    val card: Color,
    val formCard: Color,
    val sheet: Color,
    val s1: Color,
    val s2: Color,
    val s3: Color,
    val text: Color,
    val text2: Color,
    val mute: Color,
    val accent: Color,
    val onAccent: Color,
    val accentSoft: Color,
    val sel: Color,
    val photoSelect: Color,
    val onPhotoSelect: Color = colorFromHex("#ffffff"),
    val pink: Color,
    val pinkInk: Color,
    val lilac: Color,
    val lilacInk: Color,
    val sage: Color,
    val sageInk: Color,
    val quotaOk: Color,
    val quotaOkInk: Color,
    val quotaWarn: Color,
    val quotaWarnInk: Color,
    val quotaLow: Color,
    val quotaLowInk: Color,
    val busy: Color,
    val busyInk: Color,
    val onBusy: Color = colorFromHex("#171717"),
    val danger: Color,
    val eye: Color,
    val stage: Color,
    val stagePill: Color,
    val stageText: Color,
    val stageMute: Color,
    val stageDangerBg: Color,
    val stageDangerInk: Color,
    val dustMoteText: Color,
    val dustMoteSurface: Color,
    val synKeyword: Color,
    val synString: Color,
    val synNumber: Color,
    val synComment: Color,
    val synFunc: Color,
    val synType: Color,
    val synAttr: Color,
    val diffAddBg: Color,
    val diffDelBg: Color,
    val diffHunkBg: Color,
) {
    fun bot(id: String, index: Int, custom: String? = null): BotAccent {
        val customHex = normalizeBotHex(custom)
        if (customHex == null) {
            val idx = if (index >= 0) {
                index % BotColors.size
            } else {
                (pebbleHash(id.ifEmpty { "?" }) % BotColors.size.toUInt()).toInt()
            }
            return if (dark) defaultDarkBotAccents[idx] else defaultLightBotAccents[idx]
        }
        val cache = if (dark) customDarkBotAccentCache else customLightBotAccentCache
        cache[customHex]?.let { return it }
        val built = computeBotAccent(customHex, dark)
        if (cache.size >= BOT_ACCENT_CACHE_MAX) {
            cache.clear()
        }
        cache[customHex] = built
        return built
    }

    companion object {
        @Volatile
        private var cachedDark: PebblePalette? = null

        @Volatile
        private var cachedLight: PebblePalette? = null

        fun of(dark: Boolean): PebblePalette = if (dark) {
            cachedDark ?: PebblePalette(
                dark = true,
                page = PebbleDarkColors.page,
                card = PebbleDarkColors.card,
                formCard = PebbleDarkColors.formCard,
                sheet = colorFromHex("#16161A"),
                s1 = PebbleDarkColors.s1,
                s2 = PebbleDarkColors.s2,
                s3 = PebbleDarkColors.s3,
                text = PebbleDarkColors.text,
                text2 = PebbleDarkColors.text2,
                mute = PebbleDarkColors.mute,
                accent = PebbleDarkColors.accent,
                onAccent = PebbleDarkColors.onAccent,
                accentSoft = PebbleDarkColors.accentSoft,
                sel = PebbleDarkColors.sel,
                photoSelect = colorFromHex("#3B82F6"),
                onPhotoSelect = colorFromHex("#ffffff"),
                pink = PebbleDarkColors.pink,
                pinkInk = PebbleDarkColors.pinkInk,
                lilac = PebbleDarkColors.lilac,
                lilacInk = PebbleDarkColors.lilacInk,
                sage = PebbleDarkColors.sage,
                sageInk = PebbleDarkColors.sageInk,
                quotaOk = colorFromHex("#7AAA98"),
                quotaOkInk = colorFromHex("#8EBAA9"),
                quotaWarn = colorFromHex("#E0A23A"),
                quotaWarnInk = colorFromHex("#E0A23A"),
                quotaLow = colorFromHex("#C4605E"),
                quotaLowInk = colorFromHex("#D47775"),
                busy = PebbleDarkColors.busy,
                busyInk = PebbleDarkColors.busyInk,
                onBusy = colorFromHex("#171717"),
                danger = PebbleDarkColors.danger,
                eye = PebbleDarkColors.eye,
                stage = PebbleDarkColors.stage,
                stagePill = PebbleDarkColors.stagePill,
                stageText = PebbleDarkColors.stageText,
                stageMute = PebbleDarkColors.stageMute,
                stageDangerBg = PebbleDarkColors.stageDangerBg,
                stageDangerInk = PebbleDarkColors.stageDangerInk,
                dustMoteText = colorFromHex("#e2ddd6"),
                dustMoteSurface = colorFromHex("#6b6966"),
                synKeyword = colorFromHex("#c792ea"),
                synString = colorFromHex("#a5d6a7"),
                synNumber = colorFromHex("#f78c6c"),
                synComment = colorFromHex("#7c8594"),
                synFunc = colorFromHex("#82aaff"),
                synType = colorFromHex("#ffcb6b"),
                synAttr = colorFromHex("#89ddff"),
                diffAddBg = colorFromHex("#22c55e").copy(alpha = 0.16f),
                diffDelBg = colorFromHex("#ef4444").copy(alpha = 0.16f),
                diffHunkBg = colorFromHex("#3b82f6").copy(alpha = 0.16f),
            ).also { cachedDark = it }
        } else {
            cachedLight ?: PebblePalette(
                dark = false,
                page = colorFromHex("#ffffff"),
                card = colorFromHex("#f6f6f7"),
                formCard = colorFromHex("#f6f6f7"),
                sheet = colorFromHex("#f6f6f7"),
                s1 = colorFromHex("#ededef"),
                s2 = colorFromHex("#e2e2e7"),
                s3 = colorFromHex("#d1d1d8"),
                text = colorFromHex("#171717"),
                text2 = colorFromHex("#52525b"),
                mute = colorFromHex("#8e8e98"),
                accent = colorFromHex("#171717"),
                onAccent = colorFromHex("#ffffff"),
                accentSoft = colorFromHex("#e6e6eb"),
                sel = colorFromHex("#e6e6eb"),
                photoSelect = colorFromHex("#2563EB"),
                onPhotoSelect = colorFromHex("#ffffff"),
                pink = colorFromHex("#feecec"),
                pinkInk = colorFromHex("#dc2626"),
                lilac = colorFromHex("#ebe7fe"),
                lilacInk = colorFromHex("#6a55c9"),
                sage = colorFromHex("#e6f6ec"),
                sageInk = colorFromHex("#16a34a"),
                quotaOk = colorFromHex("#5f917e"),
                quotaOkInk = colorFromHex("#467363"),
                quotaWarn = colorFromHex("#cf922e"),
                quotaWarnInk = colorFromHex("#8c5d14"),
                quotaLow = colorFromHex("#b85553"),
                quotaLowInk = colorFromHex("#9e4240"),
                busy = colorFromHex("#f59e0b"),
                busyInk = colorFromHex("#92400e"),
                onBusy = colorFromHex("#171717"),
                danger = colorFromHex("#dc2626"),
                eye = colorFromHex("#1c1917"),
                stage = colorFromHex("#111110"),
                stagePill = colorFromHex("#1f1d1b"),
                stageText = colorFromHex("#f3f1ee"),
                stageMute = colorFromHex("#a6a09a"),
                stageDangerBg = colorFromHex("#2c1616"),
                stageDangerInk = colorFromHex("#ff6961"),
                dustMoteText = colorFromHex("#242429"),
                dustMoteSurface = colorFromHex("#b8b8c2"),
                synKeyword = colorFromHex("#7c3aed"),
                synString = colorFromHex("#15803d"),
                synNumber = colorFromHex("#c2410c"),
                synComment = colorFromHex("#6b7280"),
                synFunc = colorFromHex("#1d4ed8"),
                synType = colorFromHex("#b45309"),
                synAttr = colorFromHex("#0e7490"),
                diffAddBg = colorFromHex("#16a34a").copy(alpha = 0.14f),
                diffDelBg = colorFromHex("#dc2626").copy(alpha = 0.14f),
                diffHunkBg = colorFromHex("#2563eb").copy(alpha = 0.12f),
            ).also { cachedLight = it }
        }
    }
}

val LocalPalette = staticCompositionLocalOf { PebblePalette.of(false) }

object PebbleDimens {
    val gap = PebbleDimensCore.gap
    val pad = PebbleDimensCore.pad
    val barHeight = PebbleDimensCore.barHeight
    val cardRadius = PebbleDimensCore.cardRadius
    val rowRadius = PebbleDimensCore.rowRadius
    val bubbleRadius = PebbleDimensCore.bubbleRadius
    val composerRadius = 24.dp
    val cardShape = PebbleDimensCore.cardShape
    val rowShape = PebbleDimensCore.rowShape
    val bubbleShape = PebbleDimensCore.bubbleShape
    val composerShape = RoundedCornerShape(composerRadius)
}

@Composable
fun scaledIconDp(base: Dp, maxScale: Float = 1.45f): Dp {
    val scale = LocalDensity.current.fontScale.coerceIn(1f, maxScale)
    return base * scale
}

private val PebbleTypography = pebbleTypography()

@OptIn(ExperimentalMaterial3ExpressiveApi::class)
@Composable
fun PebbleTheme(
    dark: Boolean,
    content: @Composable () -> Unit,
) {
    val reduceMotion = rememberReduceMotion()
    val isLifecycleStarted = rememberIsLifecycleStarted()

    val pal = remember(dark) { PebblePalette.of(dark) }
    val colorScheme = remember(dark, pal) {
        if (dark) {
            darkColorScheme(
                primary = pal.accent,
                onPrimary = pal.onAccent,
                primaryContainer = pal.accentSoft,
                onPrimaryContainer = pal.text,
                secondary = pal.text2,
                onSecondary = pal.card,
                secondaryContainer = pal.s1,
                onSecondaryContainer = pal.text,
                background = pal.page,
                onBackground = pal.text,
                surface = pal.card,
                onSurface = pal.text,
                surfaceVariant = pal.s1,
                onSurfaceVariant = pal.text2,
                surfaceContainerLowest = pal.page,
                surfaceContainerLow = pal.card,
                surfaceContainer = pal.card,
                surfaceContainerHigh = pal.s1,
                surfaceContainerHighest = pal.s2,
                outline = pal.s2,
                outlineVariant = pal.s2,
                error = pal.danger,
                onError = Color.White,
                errorContainer = pal.pink,
                onErrorContainer = pal.pinkInk,
            )
        } else {
            lightColorScheme(
                primary = pal.accent,
                onPrimary = pal.onAccent,
                primaryContainer = pal.accentSoft,
                onPrimaryContainer = pal.text,
                secondary = pal.text2,
                onSecondary = pal.card,
                secondaryContainer = pal.s1,
                onSecondaryContainer = pal.text,
                background = pal.page,
                onBackground = pal.text,
                surface = pal.card,
                onSurface = pal.text,
                surfaceVariant = pal.s1,
                onSurfaceVariant = pal.text2,
                surfaceContainerLowest = pal.page,
                surfaceContainerLow = pal.card,
                surfaceContainer = pal.card,
                surfaceContainerHigh = pal.s1,
                surfaceContainerHighest = pal.s2,
                outline = pal.s2,
                outlineVariant = pal.s2,
                error = pal.danger,
                onError = Color.White,
                errorContainer = pal.pink,
                onErrorContainer = pal.pinkInk,
            )
        }
    }

    CompositionLocalProvider(
        LocalPalette provides pal,
        LocalReduceMotion provides reduceMotion,
        LocalIsLifecycleStarted provides isLifecycleStarted,
    ) {
        MaterialExpressiveTheme(
            colorScheme = colorScheme,
            motionScheme = MotionScheme.expressive(),
            typography = PebbleTypography,
            content = content,
        )
    }
}
