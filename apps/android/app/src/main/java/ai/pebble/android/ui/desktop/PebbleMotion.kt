// GENERATED FROM pebble-kit/sdk/android/pebble-desktop-ui/src/main/java/ai/pebble/desktop/ui/PebbleMotion.kt
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-stage-chrome.sh to update.

package ai.pebble.android.ui.desktop

import android.provider.Settings
import androidx.compose.animation.core.CubicBezierEasing
import androidx.compose.animation.core.Spring
import androidx.compose.animation.core.SpringSpec
import androidx.compose.animation.core.TweenSpec
import androidx.compose.animation.core.spring
import androidx.compose.animation.core.tween
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.platform.LocalContext

/**
 * Canonical Pebble Motion System tokens for Jetpack Compose aligned with DESIGN.md.
 */
object PebbleMotion {
    const val FAST_MS: Int = 150
    const val VIEW_MS: Int = 220
    const val PANEL_MS: Int = 250
    const val SHEET_MS: Int = 340
    const val AMBIENT_MS: Int = 1800

    val EaseOut = CubicBezierEasing(0.22f, 1f, 0.36f, 1f)
    val EaseSheetIn = CubicBezierEasing(0.16f, 1f, 0.3f, 1f)
    val EaseSheetOut = CubicBezierEasing(0.32f, 0.72f, 0f, 1f)

    fun <T> fastTween(reduced: Boolean = false): TweenSpec<T> =
        tween(durationMillis = if (reduced) 40 else FAST_MS, easing = EaseOut)

    fun <T> viewTween(reduced: Boolean = false): TweenSpec<T> =
        tween(durationMillis = if (reduced) 40 else VIEW_MS, easing = EaseOut)

    fun <T> panelTween(reduced: Boolean = false): TweenSpec<T> =
        tween(durationMillis = if (reduced) 40 else PANEL_MS, easing = EaseOut)

    fun <T> sheetTween(reduced: Boolean = false): TweenSpec<T> =
        tween(durationMillis = if (reduced) 40 else SHEET_MS, easing = EaseSheetIn)

    fun <T> panelSpring(): SpringSpec<T> =
        spring(dampingRatio = 0.88f, stiffness = Spring.StiffnessMedium)

    fun <T> viewSpring(): SpringSpec<T> =
        spring(dampingRatio = 0.90f, stiffness = Spring.StiffnessMediumLow)
}

@Composable
fun rememberPebbleReducedMotion(): Boolean {
    val context = LocalContext.current
    return remember(context) {
        try {
            val scale = Settings.Global.getFloat(
                context.contentResolver,
                Settings.Global.ANIMATOR_DURATION_SCALE,
                1f,
            )
            scale <= 0f
        } catch (_: Throwable) {
            false
        }
    }
}
