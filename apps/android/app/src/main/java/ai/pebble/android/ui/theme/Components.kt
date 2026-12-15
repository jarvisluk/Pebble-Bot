package ai.pebble.android.ui.theme

import ai.pebble.android.ui.theme.PebbleFont
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.OutlinedTextFieldDefaults
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.SwitchDefaults
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBarColors
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import ai.pebble.android.i18n.L
import androidx.compose.ui.res.painterResource

data class ConfirmItem(
    val title: String,
    val message: String,
    val destructive: Boolean = true,
    val onConfirm: () -> Unit,
)

@Composable
fun LoadingContent(loading: Boolean, color: Color, content: @Composable () -> Unit) {
    Box(contentAlignment = Alignment.Center) {
        Box(Modifier.alpha(if (loading) 0f else 1f)) { content() }
        if (loading) {
            CircularProgressIndicator(modifier = Modifier.size(16.dp), strokeWidth = 2.dp, color = color)
        }
    }
}

fun copyToClipboard(context: Context, text: String) {
    val cm = context.getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager ?: return
    cm.setPrimaryClip(ClipData.newPlainText("pebble", text))
}

fun readClipboardText(context: Context): String {
    val cm = context.getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager ?: return ""
    val clip = cm.primaryClip ?: return ""
    if (clip.itemCount <= 0) return ""
    return clip.getItemAt(0).coerceToText(context)?.toString().orEmpty()
}

@Composable
fun ConfirmAlertDialog(
    item: ConfirmItem?,
    onDismiss: () -> Unit,
) {
    val p = LocalPalette.current
    if (item == null) return
    AlertDialog(
        onDismissRequest = onDismiss,
        containerColor = p.card,
        titleContentColor = p.text,
        textContentColor = p.text2,
        title = { Text(item.title, fontSize = PebbleFont.title, fontWeight = FontWeight.Bold) },
        text = { Text(item.message, fontSize = PebbleFont.body) },
        confirmButton = {
            TextButton(
                onClick = {
                    val act = item.onConfirm
                    onDismiss()
                    act()
                },
                colors = ButtonDefaults.textButtonColors(
                    contentColor = if (item.destructive) p.danger else p.accent,
                ),
            ) {
                Text(L.t("confirm"), fontWeight = FontWeight.SemiBold)
            }
        },
        dismissButton = {
            TextButton(onClick = onDismiss) {
                Text(L.t("cancel"), color = p.text2)
            }
        },
    )
}

@Composable
fun TagPill(
    text: String,
    bg: Color,
    fg: Color,
    modifier: Modifier = Modifier,
) {
    Surface(
        modifier = modifier,
        color = bg,
        shape = CircleShape,
    ) {
        Text(
            text = text,
            color = fg,
            fontSize = PebbleFont.caption,
            fontWeight = FontWeight.SemiBold,
            maxLines = 1,
            modifier = Modifier.padding(horizontal = 8.dp, vertical = 3.dp),
        )
    }
}

@Composable
fun StatusIndicator(
    text: String,
    color: Color,
    showDot: Boolean = true,
    modifier: Modifier = Modifier,
) {
    Row(
        modifier = modifier,
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(5.dp),
    ) {
        if (showDot) {
            Box(
                modifier = Modifier
                    .size(6.dp)
                    .clip(CircleShape)
                    .background(color),
            )
        }
        Text(
            text = text,
            color = color,
            fontSize = PebbleFont.caption,
            fontWeight = FontWeight.Medium,
            maxLines = 1,
        )
    }
}

@Composable
fun ContextThermalPill(
    text: String,
    hot: Boolean,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    Surface(
        modifier = modifier,
        color = if (hot) p.sage else p.s1,
        shape = CircleShape,
    ) {
        Text(
            text = text,
            color = if (hot) p.sageInk else p.mute,
            fontSize = PebbleFont.caption,
            fontWeight = FontWeight.Medium,
            fontFamily = MonoFont,
            maxLines = 1,
            modifier = Modifier.padding(horizontal = 7.dp, vertical = 2.dp),
        )
    }
}

@Composable
fun StatusTextBanner(
    text: String,
    error: Boolean = true,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val fg = if (error) p.danger else p.sageInk
    Row(
        modifier = modifier.fillMaxWidth(),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Icon(
            painter = painterResource(if (error) PebbleIcons.Warning else PebbleIcons.CheckCircle),
            contentDescription = null,
            tint = fg,
            modifier = Modifier.size(18.dp),
        )
        Text(
            text = text,
            color = fg,
            fontSize = PebbleFont.body,
        )
    }
}

@Composable
fun SectionHeader(
    title: String,
    modifier: Modifier = Modifier,
    trailing: (@Composable () -> Unit)? = null,
) {
    val p = LocalPalette.current
    Row(
        modifier = modifier
            .fillMaxWidth()
            .padding(start = 16.dp, end = 16.dp, top = 12.dp, bottom = 2.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(
            text = title,
            color = p.mute,
            fontSize = PebbleFont.secondary,
            fontWeight = FontWeight.SemiBold,
            modifier = Modifier.weight(1f),
        )
        trailing?.invoke()
    }
}

@Composable
fun SectionFooter(
    text: String,
    color: Color? = null,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    Text(
        text = text,
        color = color ?: p.mute,
        fontSize = PebbleFont.caption,
        modifier = modifier
            .fillMaxWidth()
            .padding(start = 16.dp, end = 16.dp, top = 2.dp, bottom = 4.dp),
    )
}

@Composable
fun SectionCard(
    modifier: Modifier = Modifier,
    content: @Composable ColumnScope.() -> Unit,
) {
    val p = LocalPalette.current
    Surface(
        modifier = modifier.fillMaxWidth(),
        color = p.card,
        shape = PebbleDimens.cardShape,
    ) {
        Column(
            modifier = Modifier.fillMaxWidth(),
            content = content,
        )
    }
}

@Composable
fun CardDivider() {
    val p = LocalPalette.current
    HorizontalDivider(
        modifier = Modifier.padding(horizontal = 16.dp),
        thickness = 0.5.dp,
        color = p.s2,
    )
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun pebbleTopAppBarColors(
    containerColor: Color? = null,
    scrolledContainerColor: Color? = null,
): TopAppBarColors {
    val p = LocalPalette.current
    val base = containerColor ?: p.page
    val scrolled = scrolledContainerColor ?: if (base == p.card) p.s1 else p.card
    return TopAppBarDefaults.topAppBarColors(
        containerColor = base,
        scrolledContainerColor = scrolled,
        titleContentColor = p.text,
    )
}

@Composable
fun BotTagBadge(
    tag: String,
    modifier: Modifier = Modifier,
    onSelected: Boolean = false,
) {
    val clean = tag.trim()
    if (clean.isEmpty()) return
    val p = LocalPalette.current
    Box(
        modifier = modifier
            .clip(CircleShape)
            .background(if (onSelected) p.card else p.s1)
            .padding(horizontal = 6.dp, vertical = 2.dp)
            .widthIn(max = 112.dp),
    ) {
        Text(
            text = clean,
            color = p.text2,
            fontSize = PebbleFont.caption,
            fontWeight = FontWeight.Medium,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
    }
}

fun clampBotTagInput(raw: String): String {
    val single = raw.replace(Regex("[\\r\\n\\t]+"), " ")
    return if (single.length <= 16) single else single.take(16)
}

@Composable
fun ScrollEdgeDivider(
    visible: Boolean,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val alphaState = animateFloatAsState(
        targetValue = if (visible) 1f else 0f,
        label = "scroll_edge_divider",
    )
    HorizontalDivider(
        modifier = modifier.graphicsLayer { alpha = alphaState.value },
        thickness = 0.5.dp,
        color = p.s2,
    )
}

fun Modifier.bottomFadeScrim(
    color: Color,
    fadeHeight: Dp = 32.dp,
): Modifier = drawBehind {
    val h = size.height
    if (h <= 0f) return@drawBehind
    val fadeEnd = (fadeHeight.toPx() / h).coerceIn(0.05f, 1f)
    drawRect(
        brush = Brush.verticalGradient(
            colorStops = arrayOf(
                0f to Color.Transparent,
                fadeEnd to color,
                1f to color,
            ),
        ),
    )
}

@Composable
fun pebbleFieldColors() = LocalPalette.current.let { p ->
    OutlinedTextFieldDefaults.colors(
        focusedContainerColor = p.s1,
        unfocusedContainerColor = p.s1,
        disabledContainerColor = p.s1,
        focusedBorderColor = p.accent,
        unfocusedBorderColor = Color.Transparent,
        focusedTextColor = p.text,
        unfocusedTextColor = p.text,
        focusedPlaceholderColor = p.mute,
        unfocusedPlaceholderColor = p.mute,
        cursorColor = p.accent,
    )
}

private const val PEBBLE_CANDIDATE_COUNT = 7

private fun freshPebbleCandidates(keep: String): List<String> {
    val list = if (keep.isNotEmpty()) mutableListOf(keep) else mutableListOf()
    while (list.size < PEBBLE_CANDIDATE_COUNT) list.add(randomPebbleAvatar())
    return list
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun BotAppearancePicker(
    botId: String,
    avatar: String,
    color: String,
    onAvatarChange: (String) -> Unit,
    onColorChange: (String) -> Unit,
    modifier: Modifier = Modifier,
    index: Int = -1,
    accent: Color? = null,
) {
    val p = LocalPalette.current
    val ring = accent ?: p.accent
    val effectiveAvatar = normalizePebbleAvatar(avatar)
    val effectiveHex = botColorHex(botId, index, color)
    val hasCustom = effectiveAvatar.isNotEmpty() || normalizeBotHex(color) != null
    var candidates by remember(botId) { mutableStateOf(freshPebbleCandidates(effectiveAvatar)) }
    val shown = if (effectiveAvatar.isNotEmpty() && effectiveAvatar !in candidates) {
        listOf(effectiveAvatar) + candidates.take(PEBBLE_CANDIDATE_COUNT - 1)
    } else {
        candidates
    }
    val options = listOf("") + shown
    val shapeLabel = L.t("avatarShape")

    Column(
        modifier = modifier.fillMaxWidth(),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(
                text = shapeLabel,
                color = p.text2,
                fontSize = PebbleFont.secondary,
                modifier = Modifier.weight(1f),
            )
            TextButton(onClick = { candidates = freshPebbleCandidates(effectiveAvatar) }) {
                Text(L.t("avShuffle"), color = ring, fontSize = PebbleFont.secondary)
            }
            if (hasCustom) {
                TextButton(
                    onClick = {
                        onAvatarChange("")
                        onColorChange("")
                    },
                ) {
                    Text(L.t("resetDefault"), color = ring, fontSize = PebbleFont.secondary)
                }
            }
        }

        Column(
            modifier = Modifier.selectableGroup().semantics { contentDescription = shapeLabel },
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            options.chunked(4).forEach { rowItems ->
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    rowItems.forEach { value ->
                        val active = effectiveAvatar == value
                        val avatarLabel = L.t(if (value.isEmpty()) "avBlob" else "avGenerated")
                        Box(
                            modifier = Modifier
                                .weight(1f)
                                .heightIn(min = 48.dp)
                                .clip(RoundedCornerShape(10.dp))
                                .background(p.s1)
                                .then(
                                    if (active) Modifier.border(2.dp, ring, RoundedCornerShape(10.dp))
                                    else Modifier
                                )
                                .semantics { contentDescription = avatarLabel }
                                .selectable(
                                    selected = active,
                                    role = Role.RadioButton,
                                    onClick = { onAvatarChange(value) },
                                )
                                .padding(vertical = 8.dp),
                            contentAlignment = Alignment.Center,
                        ) {
                            BotAvatar(
                                id = botId,
                                size = 32.dp,
                                index = index,
                                avatar = value,
                                color = effectiveHex,
                            )
                        }
                    }
                }
            }
        }

        Text(
            text = L.t("botColorLabel"),
            color = p.text2,
            fontSize = PebbleFont.secondary,
        )

        FlowRow(
            horizontalArrangement = Arrangement.spacedBy(2.dp),
            verticalArrangement = Arrangement.spacedBy(2.dp),
        ) {
            BotColors.forEach { hex ->
                val active = normalizeBotHex(color) == hex
                Box(
                    modifier = Modifier
                        .size(48.dp)
                        .clip(CircleShape)
                        .semantics { contentDescription = hex }
                        .selectable(
                            selected = active,
                            role = Role.RadioButton,
                            onClick = { onColorChange(hex) },
                        ),
                    contentAlignment = Alignment.Center,
                ) {
                    Box(
                        modifier = Modifier
                            .size(28.dp)
                            .clip(CircleShape)
                            .background(colorFromHex(hex)),
                        contentAlignment = Alignment.Center,
                    ) {
                        if (active) {
                            Icon(
                                painter = painterResource(PebbleIcons.Check),
                                contentDescription = null,
                                tint = contrastText(hex),
                                modifier = Modifier.size(16.dp),
                            )
                        }
                    }
                }
            }
        }

        OutlinedTextField(
            value = color,
            onValueChange = { next ->
                val clean = next.trim()
                if (clean.length <= 7) onColorChange(clean)
            },
            label = { Text(L.t("customColorHex"), fontSize = PebbleFont.secondary) },
            placeholder = { Text(effectiveHex, fontFamily = MonoFont) },
            singleLine = true,
            textStyle = androidx.compose.ui.text.TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.body),
            shape = PebbleDimens.rowShape,
            colors = pebbleFieldColors(),
            modifier = Modifier.fillMaxWidth(),
        )
    }
}

@Composable
fun PebbleSwitch(
    checked: Boolean,
    onCheckedChange: (Boolean) -> Unit,
    modifier: Modifier = Modifier,
    enabled: Boolean = true,
) {
    val p = LocalPalette.current
    Switch(
        checked = checked,
        onCheckedChange = onCheckedChange,
        modifier = modifier,
        enabled = enabled,
        colors = SwitchDefaults.colors(
            checkedThumbColor = Color.White,
            checkedTrackColor = p.sageInk,
            uncheckedThumbColor = Color.White,
            uncheckedTrackColor = p.s3,
            uncheckedBorderColor = Color.Transparent,
        ),
    )
}
