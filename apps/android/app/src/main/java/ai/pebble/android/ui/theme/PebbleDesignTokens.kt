// GENERATED FROM pebble-kit/design/tokens.json
// DO NOT EDIT DIRECTLY — run python3 design/generate.py (or ./scripts/sync-design.sh) to update.

package ai.pebble.android.ui.theme

import androidx.compose.ui.graphics.Color
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp

object PebbleDesignTokens {
    object LightColors {
        val page: Color = Color(0xFFFFFFFF)
        val card: Color = Color(0xFFF6F6F7)
        val formCard: Color = Color(0xFFFFFFFF)
        val float: Color = Color(0xFFFFFFFF)
        val s1: Color = Color(0xFFEDEDEF)
        val s2: Color = Color(0xFFE2E2E7)
        val s3: Color = Color(0xFFD1D1D8)
        val text: Color = Color(0xFF171717)
        val text2: Color = Color(0xFF4A4A52)
        val mute: Color = Color(0xFF63636E)
        val accent: Color = Color(0xFF171717)
        val accentText: Color = Color(0xFFFFFFFF)
        val accentSoft: Color = Color(0xFFE6E6EB)
        val sel: Color = Color(0xFFE6E6EB)
        val danger: Color = Color(0xFFB91C1C)
        val pink: Color = Color(0xFFFDE8E8)
        val pinkInk: Color = Color(0xFFB91C1C)
        val lilac: Color = Color(0xFFEDE9FE)
        val lilacInk: Color = Color(0xFF6D28D9)
        val sage: Color = Color(0xFFDCFCE7)
        val sageInk: Color = Color(0xFF15803D)
        val busy: Color = Color(0xFFD97706)
        val busyInk: Color = Color(0xFFB45309)
        val swThumb: Color = Color(0xFFFFFFFF)
        val qrBg: Color = Color(0xFFFFFFFF)
        val eye: Color = Color(0xFF1C1917)
        val stage: Color = Color(0xFF111110)
        val stagePill: Color = Color(0xFF1F1D1B)
        val stageText: Color = Color(0xFFF3F1EE)
        val stageMute: Color = Color(0xFFA39D97)
        val stageOk: Color = Color(0xFF22C55E)
        val stageConnect: Color = Color(0xFF5A8EC8)
        val stageDangerBg: Color = Color(0xFF3B1212)
        val stageDangerInk: Color = Color(0xFFFECACA)
    }

    object DarkColors {
        val page: Color = Color(0xFF000000)
        val card: Color = Color(0xFF171717)
        val formCard: Color = Color(0xFF1C1C1E)
        val float: Color = Color(0xFF1C1C1E)
        val s1: Color = Color(0xFF232323)
        val s2: Color = Color(0xFF303030)
        val s3: Color = Color(0xFF404040)
        val text: Color = Color(0xFFF3F1EE)
        val text2: Color = Color(0xFFCCC7C1)
        val mute: Color = Color(0xFFA39D97)
        val accent: Color = Color(0xFFF3F1EE)
        val accentText: Color = Color(0xFF171717)
        val accentSoft: Color = Color(0xFF2A2A2A)
        val sel: Color = Color(0xFF262626)
        val danger: Color = Color(0xFFFF6961)
        val pink: Color = Color(0xFF2C1616)
        val pinkInk: Color = Color(0xFFFF6961)
        val lilac: Color = Color(0xFF24203A)
        val lilacInk: Color = Color(0xFFB7AAF5)
        val sage: Color = Color(0xFF14261C)
        val sageInk: Color = Color(0xFF30D158)
        val busy: Color = Color(0xFFFF9F0A)
        val busyInk: Color = Color(0xFFFF9F0A)
        val swThumb: Color = Color(0xFFF3F1EE)
        val qrBg: Color = Color(0xFFFFFFFF)
        val eye: Color = Color(0xFF1C1917)
        val stage: Color = Color(0xFF050505)
        val stagePill: Color = Color(0xFF232323)
        val stageText: Color = Color(0xFFF3F1EE)
        val stageMute: Color = Color(0xFF9B958F)
        val stageOk: Color = Color(0xFF30D158)
        val stageConnect: Color = Color(0xFF7CB0E4)
        val stageDangerBg: Color = Color(0xFF2C1616)
        val stageDangerInk: Color = Color(0xFFFF6961)
    }

    object Typography {
        val xsSize = 12.sp
        const val xsLineHeightScale: Float = 1.35f
        val smSize = 13.sp
        const val smLineHeightScale: Float = 1.4f
        val baseSize = 14.sp
        const val baseLineHeightScale: Float = 1.43f
        val mdSize = 15.sp
        const val mdLineHeightScale: Float = 1.45f
        val bodySize = 16.sp
        const val bodyLineHeightScale: Float = 1.5f
        val lgSize = 17.sp
        const val lgLineHeightScale: Float = 1.4f
        val xlSize = 20.sp
        const val xlLineHeightScale: Float = 1.3f
        val heroSize = 22.sp
        const val heroLineHeightScale: Float = 1.27f
    }

    object Spacing {
        val xs = 4.dp
        val sm = 8.dp
        val md = 12.dp
        val lg = 16.dp
        val xl = 24.dp
        val xxl = 32.dp
        val barHeight = 48.dp
    }

    object Radii {
        val sm = 8.dp
        val row = 12.dp
        val md = 16.dp
        val bubble = 20.dp
        val card = 24.dp
        val pill = 9999.dp
    }

    object Elevation {
        val hairlineBorderWidth = 1.dp
        const val borderLightAlpha: Float = 0.08f
        const val borderDarkAlpha: Float = 0.12f
        val glassBlurRadius = 20.dp
        const val glassLightFillAlpha: Float = 0.72f
        const val glassDarkFillAlpha: Float = 0.64f
        const val glassHighlightStrokeAlpha: Float = 0.18f
        val shadowSubtleY = 2.dp
        val shadowSubtleBlur = 8.dp
        val shadowFloatingY = 8.dp
        val shadowFloatingBlur = 24.dp
    }

    object ZIndex {
        const val base: Float = 0f
        const val sticky: Float = 20f
        const val overlay: Float = 40f
        const val toast: Float = 60f
    }
}
