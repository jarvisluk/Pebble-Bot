// GENERATED FROM pebble-kit/sdk/android/PebbleThemeCore.kt
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-theme.sh to update.

package ai.pebble.android.ui.theme

import android.provider.Settings
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Typography
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.compositionLocalOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner

private fun hexNibble(ch: Char): Int = when (ch) {
    in '0'..'9' -> ch - '0'
    in 'a'..'f' -> ch - 'a' + 10
    in 'A'..'F' -> ch - 'A' + 10
    else -> -1
}

private fun parseHexRgb24(hex: String): Int {
    var start = 0
    var end = hex.length
    while (start < end && hex[start] <= ' ') start++
    while (end > start && hex[end - 1] <= ' ') end--
    if (start < end && hex[start] == '#') start++
    val len = end - start
    if (len == 3) {
        val r = hexNibble(hex[start])
        val g = hexNibble(hex[start + 1])
        val b = hexNibble(hex[start + 2])
        if (r < 0 || g < 0 || b < 0) return 0
        return ((r * 17) shl 16) or ((g * 17) shl 8) or (b * 17)
    }
    var acc = 0
    for (i in start until end) {
        val d = hexNibble(hex[i])
        if (d < 0) return 0
        acc = (acc shl 4) or d
    }
    return acc and 0xFFFFFF
}

fun parseRgb(hex: String): Triple<Double, Double, Double> {
    val v = parseHexRgb24(hex)
    return Triple(
        ((v ushr 16) and 0xFF).toDouble(),
        ((v ushr 8) and 0xFF).toDouble(),
        (v and 0xFF).toDouble(),
    )
}

fun colorFromHex(hex: String): Color = Color(0xFF000000L or parseHexRgb24(hex).toLong())

object PebbleDarkColors {
    val page: Color = colorFromHex("#000000")
    val card: Color = colorFromHex("#171717")
    val formCard: Color = colorFromHex("#1C1C1E")
    val s1: Color = colorFromHex("#232323")
    val s2: Color = colorFromHex("#303030")
    val s3: Color = colorFromHex("#404040")
    val text: Color = colorFromHex("#F3F1EE")
    val text2: Color = colorFromHex("#CCC7C1")
    val mute: Color = colorFromHex("#948E88")
    val accent: Color = colorFromHex("#F3F1EE")
    val onAccent: Color = colorFromHex("#171717")
    val accentSoft: Color = colorFromHex("#2A2A2A")
    val sel: Color = colorFromHex("#262626")
    val pink: Color = colorFromHex("#2C1616")
    val pinkInk: Color = colorFromHex("#FF6961")
    val lilac: Color = colorFromHex("#24203A")
    val lilacInk: Color = colorFromHex("#B7AAF5")
    val sage: Color = colorFromHex("#14261C")
    val sageInk: Color = colorFromHex("#30D158")
    val quotaOk: Color = colorFromHex("#7AAA98")
    val quotaOkInk: Color = colorFromHex("#8EBAA9")
    val quotaWarn: Color = colorFromHex("#E0A23A")
    val quotaWarnInk: Color = colorFromHex("#E0A23A")
    val quotaLow: Color = colorFromHex("#C4605E")
    val quotaLowInk: Color = colorFromHex("#D47775")
    val busy: Color = colorFromHex("#FF9F0A")
    val busyInk: Color = colorFromHex("#FF9F0A")
    val danger: Color = colorFromHex("#FF453A")
    val eye: Color = colorFromHex("#1C1917")
    val stage: Color = colorFromHex("#050505")
    val stagePill: Color = colorFromHex("#232323")
    val stageText: Color = colorFromHex("#F3F1EE")
    val stageMute: Color = colorFromHex("#9B958F")
    val stageDangerBg: Color = colorFromHex("#2C1616")
    val stageDangerInk: Color = colorFromHex("#FF6961")
}

object PebbleFont {
    val caption = 12.sp
    val secondary = 14.sp
    val body = 16.sp
    val cardTitle = 16.sp
    val title = 20.sp
    val hero = 22.sp
}

val MonoFont = FontFamily.Monospace

fun pebbleTypography(titleMediumLineHeightScale: Float = 1.5f): Typography = Typography(
    titleLarge = TextStyle(fontSize = PebbleFont.hero, fontWeight = FontWeight.Bold, lineHeight = PebbleFont.hero * 1.27f),
    titleMedium = TextStyle(fontSize = PebbleFont.cardTitle, fontWeight = FontWeight.SemiBold, lineHeight = PebbleFont.cardTitle * titleMediumLineHeightScale),
    titleSmall = TextStyle(fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium, lineHeight = PebbleFont.secondary * 1.43f),
    bodyLarge = TextStyle(fontSize = PebbleFont.body, fontWeight = FontWeight.Normal, lineHeight = PebbleFont.body * 1.5f),
    bodyMedium = TextStyle(fontSize = PebbleFont.secondary, fontWeight = FontWeight.Normal, lineHeight = PebbleFont.secondary * 1.43f),
    bodySmall = TextStyle(fontSize = PebbleFont.caption, fontWeight = FontWeight.Normal, lineHeight = PebbleFont.caption * 1.35f),
    labelLarge = TextStyle(fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold, lineHeight = PebbleFont.secondary * 1.43f),
    labelMedium = TextStyle(fontSize = PebbleFont.caption, fontWeight = FontWeight.Medium, lineHeight = PebbleFont.caption * 1.35f),
    labelSmall = TextStyle(fontSize = 11.sp, fontWeight = FontWeight.Medium, lineHeight = 16.sp),
)

object PebbleDimensCore {
    val gap = 8.dp
    val pad = 12.dp
    val barHeight = 48.dp
    val cardRadius = 24.dp
    val rowRadius = 12.dp
    val bubbleRadius = 20.dp
    val cardShape = RoundedCornerShape(cardRadius)
    val rowShape = RoundedCornerShape(rowRadius)
    val bubbleShape = RoundedCornerShape(bubbleRadius)
}

val LocalReduceMotion = staticCompositionLocalOf { false }
val LocalIsLifecycleStarted = compositionLocalOf { true }

@Composable
fun rememberReduceMotion(): Boolean {
    val context = LocalContext.current
    return remember(context) {
        runCatching {
            Settings.Global.getFloat(context.contentResolver, Settings.Global.ANIMATOR_DURATION_SCALE, 1f) <= 0f
        }.getOrDefault(false)
    }
}

@Composable
fun rememberIsLifecycleStarted(): Boolean {
    val lifecycleOwner = LocalLifecycleOwner.current
    var isLifecycleStarted by remember(lifecycleOwner) {
        mutableStateOf(lifecycleOwner.lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED))
    }
    DisposableEffect(lifecycleOwner) {
        val obs = LifecycleEventObserver { _, _ ->
            isLifecycleStarted = lifecycleOwner.lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED)
        }
        lifecycleOwner.lifecycle.addObserver(obs)
        onDispose { lifecycleOwner.lifecycle.removeObserver(obs) }
    }
    return isLifecycleStarted
}
