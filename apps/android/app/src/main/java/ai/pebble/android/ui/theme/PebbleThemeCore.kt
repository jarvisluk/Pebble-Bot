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

fun parseRgb(hex: String): Triple<Double, Double, Double> {
    var s = hex.trim().removePrefix("#")
    if (s.length == 3) s = s.map { "$it$it" }.joinToString("")
    val v = s.toLongOrNull(16) ?: 0L
    return Triple(
        ((v shr 16) and 0xff).toDouble(),
        ((v shr 8) and 0xff).toDouble(),
        (v and 0xff).toDouble(),
    )
}

fun colorFromHex(hex: String): Color {
    val (r, g, b) = parseRgb(hex)
    return Color(red = (r / 255.0).toFloat(), green = (g / 255.0).toFloat(), blue = (b / 255.0).toFloat(), alpha = 1f)
}

object PebbleDarkColors {
    val page: Color = colorFromHex("#000000")
    val card: Color = colorFromHex("#171717")
    val formCard: Color = colorFromHex("#1c1c1e")
    val s1: Color = colorFromHex("#232323")
    val s2: Color = colorFromHex("#303030")
    val s3: Color = colorFromHex("#404040")
    val text: Color = colorFromHex("#f3f1ee")
    val text2: Color = colorFromHex("#ccc7c1")
    val mute: Color = colorFromHex("#948e88")
    val accent: Color = colorFromHex("#f3f1ee")
    val onAccent: Color = colorFromHex("#171717")
    val accentSoft: Color = colorFromHex("#2a2a2a")
    val sel: Color = colorFromHex("#262626")
    val pink: Color = colorFromHex("#2c1616")
    val pinkInk: Color = colorFromHex("#ff6961")
    val lilac: Color = colorFromHex("#24203a")
    val lilacInk: Color = colorFromHex("#b7aaf5")
    val sage: Color = colorFromHex("#14261c")
    val sageInk: Color = colorFromHex("#30d158")
    val busy: Color = colorFromHex("#ff9f0a")
    val busyInk: Color = colorFromHex("#ff9f0a")
    val danger: Color = colorFromHex("#ff453a")
    val eye: Color = colorFromHex("#1c1917")
    val stage: Color = colorFromHex("#050505")
    val stagePill: Color = colorFromHex("#232323")
    val stageText: Color = colorFromHex("#f3f1ee")
    val stageMute: Color = colorFromHex("#9b958f")
    val stageDangerBg: Color = colorFromHex("#2c1616")
    val stageDangerInk: Color = colorFromHex("#ff6961")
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
