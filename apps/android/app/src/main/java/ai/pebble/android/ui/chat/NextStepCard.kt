package ai.pebble.android.ui.chat

import ai.pebble.android.data.NextStepCard
import ai.pebble.android.data.NextStepOption
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.ui.theme.BotAccent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.scaledIconDp
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.launch

private val NextStepItemShape = RoundedCornerShape(10.dp)

@Composable
fun NextStepCardView(
    store: PebbleStore,
    botId: String,
    messageId: String,
    card: NextStepCard,
    pal: BotAccent,
    hasLaterTurn: Boolean,
    isBotBusy: Boolean,
    inSidebar: Boolean = false,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current

    if (resolveNextStepCardTier(card) == ChatCardTier.L1_LIGHT_ROW) {
        val resolvedLabel = card.selectedLabel.ifBlank {
            card.options.firstOrNull { it.id == card.selectedOptionId }?.label ?: card.selectedOptionId
        }
        L1LightRow(
            testTag = "chat.nextSteps.l1",
            modifier = modifier,
        ) {
            Icon(
                painter = painterResource(PebbleIcons.Check),
                contentDescription = null,
                tint = p.sageInk,
                modifier = Modifier.size(scaledIconDp(14.dp)),
            )
            Text(
                text = store.t("nextStepSelected", mapOf("label" to resolvedLabel)),
                color = p.text2,
                fontSize = PebbleFont.caption,
                fontWeight = FontWeight.Medium,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
        }
        return
    }

    if (hasLaterTurn || isBotBusy || card.options.isEmpty()) {
        return
    }

    val scope = rememberCoroutineScope()
    val haptic = LocalHapticFeedback.current
    var submittingId by remember(messageId, card.selectedOptionId) { mutableStateOf<String?>(null) }
    val hasExplicitPrimary = remember(card.options) { card.options.any { it.style == "primary" } }

    val onSelect: (NextStepOption) -> Unit = { opt ->
        if (submittingId == null && opt.id.isNotBlank()) {
            submittingId = opt.id
            haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
            scope.launch {
                try {
                    store.selectNextStep(botId = botId, messageId = messageId, optionId = opt.id)
                } catch (_: Throwable) {
                    // Selection failure clears submitting state so the user can retry.
                } finally {
                    submittingId = null
                }
            }
        }
    }

    Box(modifier = modifier) {
        L3ActiveCardShell(
            modifier = Modifier.testTag("chat.nextSteps.l3"),
        ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 10.dp, vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            if (card.title.isNotBlank()) {
                Text(
                    text = card.title,
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.Medium,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.padding(horizontal = 4.dp, vertical = 1.dp),
                )
            }
            card.options.forEachIndexed { idx, opt ->
                val isPrimary = opt.style == "primary" || (!hasExplicitPrimary && idx == 0)
                NextStepSuggestionRow(
                    store = store,
                    option = opt,
                    isPrimary = isPrimary,
                    pal = pal,
                    isSubmitting = submittingId == opt.id,
                    enabled = submittingId == null,
                    onClick = { onSelect(opt) },
                )
            }
        }
        }
    }
}

@Composable
private fun NextStepSuggestionRow(
    store: PebbleStore,
    option: NextStepOption,
    isPrimary: Boolean,
    pal: BotAccent,
    isSubmitting: Boolean,
    enabled: Boolean,
    onClick: () -> Unit,
) {
    val p = LocalPalette.current
    val rowBg = if (isPrimary) {
        pal.soft.copy(alpha = if (p.dark) 0.42f else 0.48f)
    } else {
        Color.Transparent
    }
    val badgeBg = if (isPrimary) {
        pal.collabInk.copy(alpha = if (p.dark) 0.18f else 0.14f)
    } else {
        p.s1
    }
    val badgeFg = if (isPrimary) pal.collabInk else p.text2

    Row(
        modifier = Modifier
            .fillMaxWidth()
            .defaultMinSize(minHeight = 48.dp)
            .clip(NextStepItemShape)
            .background(rowBg)
            .clickable(enabled = enabled, role = Role.Button, onClick = onClick)
            .padding(horizontal = 8.dp, vertical = 7.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(9.dp),
    ) {
        Box(
            modifier = Modifier
                .size(scaledIconDp(24.dp, maxScale = 1.3f))
                .clip(RoundedCornerShape(7.dp))
                .background(badgeBg),
            contentAlignment = Alignment.Center,
        ) {
            if (isSubmitting) {
                CircularProgressIndicator(
                    modifier = Modifier.size(13.dp),
                    strokeWidth = 1.6.dp,
                    color = badgeFg,
                )
            } else {
                Icon(
                    painter = painterResource(if (isPrimary) PebbleIcons.Star else PebbleIcons.ArrowForward),
                    contentDescription = null,
                    tint = badgeFg,
                    modifier = Modifier.size(scaledIconDp(13.dp)),
                )
            }
        }
        Column(
            modifier = Modifier.weight(1f),
            verticalArrangement = Arrangement.spacedBy(1.dp),
        ) {
            Text(
                text = if (isSubmitting) store.t("nextStepSending") else option.label,
                color = p.text,
                fontSize = PebbleFont.secondary,
                fontWeight = if (isPrimary) FontWeight.SemiBold else FontWeight.Medium,
                lineHeight = PebbleFont.secondary * 1.35f,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
            )
            if (option.description.isNotBlank()) {
                Text(
                    text = option.description,
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                    lineHeight = PebbleFont.caption * 1.35f,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
        Icon(
            painter = painterResource(PebbleIcons.ChevronRight),
            contentDescription = null,
            tint = if (isPrimary) pal.collabInk else p.mute,
            modifier = Modifier.size(scaledIconDp(14.dp)),
        )
    }
}
