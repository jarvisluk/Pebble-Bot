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
import kotlin.math.roundToInt

const val PEBBLE_COLOR_HEX = "#7aaa98"
val BotColors = listOf("#d9774b", "#e0a23a", "#7fa14a", PEBBLE_COLOR_HEX, "#5b8bb5", "#9a7bc0", "#c4605e")

fun normalizeBotHex(raw: String?): String? {
    val clean = raw.orEmpty().trim().lowercase()
    if (clean.length != 7 || !clean.startsWith("#")) return null
    val hexPart = clean.substring(1)
    if (!hexPart.all { it in '0'..'9' || it in 'a'..'f' }) return null
    return clean
}

fun botColorHex(id: String, index: Int = -1, custom: String? = null): String {
    normalizeBotHex(custom)?.let { return it }
    val h = pebbleHash(id.ifEmpty { "?" })
    val idx = if (index >= 0) index % BotColors.size else (h % BotColors.size.toUInt()).toInt()
    return BotColors[idx]
}

fun mixHex(a: String, b: String, wa: Double): String {
    val (ar, ag, ab) = parseRgb(a)
    val (br, bg, bb) = parseRgb(b)
    val w = wa.coerceIn(0.0, 1.0)
    fun ch(p: Double, q: Double): String = "%02x".format((p * w + q * (1.0 - w)).roundToInt())
    return "#${ch(ar, br)}${ch(ag, bg)}${ch(ab, bb)}"
}

fun contrastText(hex: String): Color {
    val (r, g, b) = parseRgb(hex)
    val lum = (0.2126 * r + 0.7152 * g + 0.0722 * b) / 255.0
    return colorFromHex(if (lum > 0.62) "#171717" else "#ffffff")
}

@Immutable
data class BotAccent(
    val accent: Color,
    val onAccent: Color,
    val soft: Color,
    val collabBg: Color,
    val collabInk: Color,
)

@Immutable
data class PebblePalette(
    val dark: Boolean,
    val page: Color,
    val card: Color,
    val formCard: Color,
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
    val pink: Color,
    val pinkInk: Color,
    val lilac: Color,
    val lilacInk: Color,
    val sage: Color,
    val sageInk: Color,
    val busy: Color,
    val busyInk: Color,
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
) {
    fun bot(id: String, index: Int, custom: String? = null): BotAccent {
        val hex = botColorHex(id, index, custom)
        return BotAccent(
            accent = colorFromHex(hex),
            onAccent = contrastText(hex),
            soft = colorFromHex(if (dark) mixHex(hex, "#141416", 0.34) else mixHex(hex, "#ffffff", 0.24)),
            collabBg = colorFromHex(if (dark) mixHex(hex, "#171717", 0.28) else mixHex(hex, "#ffffff", 0.16)),
            collabInk = colorFromHex(if (dark) mixHex(hex, "#ffffff", 0.72) else mixHex(hex, "#171717", 0.62)),
        )
    }

    companion object {
        fun of(dark: Boolean): PebblePalette = if (dark) {
            PebblePalette(
                dark = true,
                page = PebbleDarkColors.page,
                card = PebbleDarkColors.card,
                formCard = PebbleDarkColors.formCard,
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
                pink = PebbleDarkColors.pink,
                pinkInk = PebbleDarkColors.pinkInk,
                lilac = PebbleDarkColors.lilac,
                lilacInk = PebbleDarkColors.lilacInk,
                sage = PebbleDarkColors.sage,
                sageInk = PebbleDarkColors.sageInk,
                busy = PebbleDarkColors.busy,
                busyInk = PebbleDarkColors.busyInk,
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
            )
        } else {
            PebblePalette(
                dark = false,
                page = colorFromHex("#ffffff"),
                card = colorFromHex("#f6f6f7"),
                formCard = colorFromHex("#f6f6f7"),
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
                pink = colorFromHex("#feecec"),
                pinkInk = colorFromHex("#dc2626"),
                lilac = colorFromHex("#ebe7fe"),
                lilacInk = colorFromHex("#6a55c9"),
                sage = colorFromHex("#e6f6ec"),
                sageInk = colorFromHex("#16a34a"),
                busy = colorFromHex("#f59e0b"),
                busyInk = colorFromHex("#92400e"),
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
            )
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
