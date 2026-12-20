// GENERATED FROM pebble-kit/sdk/android/pebble-desktop-ui/src/main/java/ai/pebble/desktop/ui/PebblePrimitives.kt
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-primitives.sh to update.

package ai.pebble.android.ui.theme

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp

/**
 * Canonical cross-app Jetpack Compose + Material 3 primitives shared by
 * Pebble (`bot-hub`) and Pebble Remote Desktop (`pebble-remote-desktop`).
 * Enforces >= 48dp touch targets and canonical Pebble quiet-monochrome tokens.
 */
enum class PebbleStatusTone {
    Neutral,
    Ok,
    Busy,
    Danger,
    Lilac,
}

@Composable
fun PebbleSurfaceCard(
    modifier: Modifier = Modifier,
    isDark: Boolean,
    cornerRadius: Dp = 24.dp,
    contentPadding: PaddingValues = PaddingValues(16.dp),
    content: @Composable ColumnScope.() -> Unit,
) {
    val bg = if (isDark) PebbleDesignTokens.DarkColors.card else PebbleDesignTokens.LightColors.card
    val stroke = if (isDark) Color.White.copy(alpha = 0.12f) else Color.Black.copy(alpha = 0.08f)
    Surface(
        modifier = modifier,
        shape = RoundedCornerShape(cornerRadius),
        color = bg,
        border = BorderStroke(1.dp, stroke),
    ) {
        Column(modifier = Modifier.padding(contentPadding), content = content)
    }
}

@Composable
fun PebbleUnboxedStatus(
    text: String,
    tone: PebbleStatusTone = PebbleStatusTone.Neutral,
    isDark: Boolean,
    modifier: Modifier = Modifier,
) {
    val (dotColor, textColor) = when (tone) {
        PebbleStatusTone.Neutral -> if (isDark) {
            PebbleDesignTokens.DarkColors.mute to PebbleDesignTokens.DarkColors.text2
        } else {
            PebbleDesignTokens.LightColors.mute to PebbleDesignTokens.LightColors.text2
        }
        PebbleStatusTone.Ok -> if (isDark) {
            PebbleDesignTokens.DarkColors.sageInk to PebbleDesignTokens.DarkColors.sageInk
        } else {
            PebbleDesignTokens.LightColors.sageInk to PebbleDesignTokens.LightColors.sageInk
        }
        PebbleStatusTone.Busy -> if (isDark) {
            PebbleDesignTokens.DarkColors.busy to PebbleDesignTokens.DarkColors.busyInk
        } else {
            PebbleDesignTokens.LightColors.busy to PebbleDesignTokens.LightColors.busyInk
        }
        PebbleStatusTone.Danger -> if (isDark) {
            PebbleDesignTokens.DarkColors.danger to PebbleDesignTokens.DarkColors.pinkInk
        } else {
            PebbleDesignTokens.LightColors.danger to PebbleDesignTokens.LightColors.pinkInk
        }
        PebbleStatusTone.Lilac -> if (isDark) {
            PebbleDesignTokens.DarkColors.lilacInk to PebbleDesignTokens.DarkColors.lilacInk
        } else {
            PebbleDesignTokens.LightColors.lilacInk to PebbleDesignTokens.LightColors.lilacInk
        }
    }
    Row(
        modifier = modifier,
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        Box(
            modifier = Modifier
                .size(6.dp)
                .clip(CircleShape)
                .background(dotColor),
        )
        Text(
            text = text,
            style = MaterialTheme.typography.labelMedium,
            fontWeight = FontWeight.SemiBold,
            color = textColor,
        )
    }
}

@Composable
fun PebbleStatusBadge(
    text: String,
    tone: PebbleStatusTone = PebbleStatusTone.Neutral,
    isDark: Boolean,
    modifier: Modifier = Modifier,
) {
    val (bg, fg) = when (tone) {
        PebbleStatusTone.Neutral -> if (isDark) {
            PebbleDesignTokens.DarkColors.s1 to PebbleDesignTokens.DarkColors.text2
        } else {
            PebbleDesignTokens.LightColors.s1 to PebbleDesignTokens.LightColors.text2
        }
        PebbleStatusTone.Ok -> if (isDark) {
            PebbleDesignTokens.DarkColors.sage to PebbleDesignTokens.DarkColors.sageInk
        } else {
            PebbleDesignTokens.LightColors.sage to PebbleDesignTokens.LightColors.sageInk
        }
        PebbleStatusTone.Busy -> if (isDark) {
            PebbleDesignTokens.DarkColors.s1 to PebbleDesignTokens.DarkColors.busyInk
        } else {
            PebbleDesignTokens.LightColors.s1 to PebbleDesignTokens.LightColors.busyInk
        }
        PebbleStatusTone.Danger -> if (isDark) {
            PebbleDesignTokens.DarkColors.pink to PebbleDesignTokens.DarkColors.pinkInk
        } else {
            PebbleDesignTokens.LightColors.pink to PebbleDesignTokens.LightColors.pinkInk
        }
        PebbleStatusTone.Lilac -> if (isDark) {
            PebbleDesignTokens.DarkColors.lilac to PebbleDesignTokens.DarkColors.lilacInk
        } else {
            PebbleDesignTokens.LightColors.lilac to PebbleDesignTokens.LightColors.lilacInk
        }
    }
    Surface(
        modifier = modifier,
        shape = CircleShape,
        color = bg,
    ) {
        Text(
            text = text,
            modifier = Modifier.padding(horizontal = 9.dp, vertical = 3.dp),
            style = MaterialTheme.typography.labelSmall,
            fontWeight = FontWeight.SemiBold,
            color = fg,
        )
    }
}

@Composable
fun PebblePrimaryButton(
    text: String,
    onClick: () -> Unit,
    isDark: Boolean,
    modifier: Modifier = Modifier,
    enabled: Boolean = true,
) {
    val container = if (isDark) PebbleDesignTokens.DarkColors.accent else PebbleDesignTokens.LightColors.accent
    val content = if (isDark) PebbleDesignTokens.DarkColors.accentText else PebbleDesignTokens.LightColors.accentText
    Button(
        onClick = onClick,
        enabled = enabled,
        modifier = modifier.defaultMinSize(minHeight = 48.dp),
        shape = CircleShape,
        colors = ButtonDefaults.buttonColors(
            containerColor = container,
            contentColor = content,
        ),
        contentPadding = PaddingValues(horizontal = 18.dp, vertical = 10.dp),
    ) {
        Text(
            text = text,
            style = MaterialTheme.typography.labelLarge,
            fontWeight = FontWeight.SemiBold,
        )
    }
}

@Composable
fun PebbleSecondaryButton(
    text: String,
    onClick: () -> Unit,
    isDark: Boolean,
    modifier: Modifier = Modifier,
    enabled: Boolean = true,
) {
    val container = if (isDark) PebbleDesignTokens.DarkColors.s1 else PebbleDesignTokens.LightColors.s1
    val content = if (isDark) PebbleDesignTokens.DarkColors.text else PebbleDesignTokens.LightColors.text
    Button(
        onClick = onClick,
        enabled = enabled,
        modifier = modifier.defaultMinSize(minHeight = 48.dp),
        shape = CircleShape,
        colors = ButtonDefaults.buttonColors(
            containerColor = container,
            contentColor = content,
        ),
        contentPadding = PaddingValues(horizontal = 18.dp, vertical = 10.dp),
    ) {
        Text(
            text = text,
            style = MaterialTheme.typography.labelLarge,
            fontWeight = FontWeight.SemiBold,
        )
    }
}

@Composable
fun PebbleDangerButton(
    text: String,
    onClick: () -> Unit,
    isDark: Boolean,
    modifier: Modifier = Modifier,
    enabled: Boolean = true,
) {
    val container = if (isDark) PebbleDesignTokens.DarkColors.danger else PebbleDesignTokens.LightColors.danger
    val content = if (isDark) PebbleDesignTokens.DarkColors.accentText else PebbleDesignTokens.LightColors.accentText
    Button(
        onClick = onClick,
        enabled = enabled,
        modifier = modifier.defaultMinSize(minHeight = 48.dp),
        shape = CircleShape,
        colors = ButtonDefaults.buttonColors(
            containerColor = container,
            contentColor = content,
        ),
        contentPadding = PaddingValues(horizontal = 18.dp, vertical = 10.dp),
    ) {
        Text(
            text = text,
            style = MaterialTheme.typography.labelLarge,
            fontWeight = FontWeight.SemiBold,
        )
    }
}
