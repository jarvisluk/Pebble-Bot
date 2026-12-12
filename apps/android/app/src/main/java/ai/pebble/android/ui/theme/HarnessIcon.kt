package ai.pebble.android.ui.theme

import androidx.annotation.DrawableRes
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.ColorFilter
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import ai.pebble.android.R

@Composable
fun HarnessIcon(
    id: String,
    size: Dp = 16.dp,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val key = id.trim().lowercase()
    @DrawableRes val resId: Int? = when (key) {
        "agy" -> R.drawable.ic_harness_agy
        "claude" -> R.drawable.ic_harness_claude
        "codebuddy" -> R.drawable.ic_harness_codebuddy
        "codex" -> R.drawable.ic_harness_codex
        "dsh" -> R.drawable.ic_harness_dsh
        "grok" -> R.drawable.ic_harness_grok
        "opencode" -> R.drawable.ic_harness_opencode
        "pi" -> R.drawable.ic_harness_pi
        "qoder" -> if (p.dark) R.drawable.ic_harness_qoder_dark else R.drawable.ic_harness_qoder_light
        "trae" -> R.drawable.ic_harness_trae
        else -> null
    }
    val isTemplate = key == "grok" || key == "opencode" || key == "pi"
    val scaled = scaledIconDp(size)
    val corner = RoundedCornerShape(scaled * 0.22f)

    if (resId != null) {
        Image(
            painter = painterResource(resId),
            contentDescription = null,
            contentScale = ContentScale.Fit,
            colorFilter = if (isTemplate) ColorFilter.tint(p.text) else null,
            modifier = modifier
                .size(scaled)
                .then(if (isTemplate) Modifier else Modifier.clip(corner)),
        )
    } else if (key.isNotEmpty()) {
        Box(
            modifier = modifier
                .size(scaled)
                .clip(corner)
                .background(p.s1),
            contentAlignment = Alignment.Center,
        ) {
            Text(
                text = key.take(1).uppercase(),
                color = p.text2,
                fontSize = PebbleFont.caption,
                fontWeight = FontWeight.SemiBold,
                maxLines = 1,
            )
        }
    }
}
