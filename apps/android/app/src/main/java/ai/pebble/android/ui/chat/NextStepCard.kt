package ai.pebble.android.ui.chat

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.Icon
import androidx.compose.material3.OutlinedButton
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
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.NextStepCard
import ai.pebble.android.data.NextStepOption
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.ui.theme.BotAccent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import kotlinx.coroutines.launch

private val DecisionCardShape = RoundedCornerShape(16.dp)
private val DecisionCardPadding = PaddingValues(horizontal = 14.dp, vertical = 12.dp)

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

    if (card.selectedOptionId.isNotBlank()) {
        val resolvedLabel = card.selectedLabel.ifBlank {
            card.options.firstOrNull { it.id == card.selectedOptionId }?.label ?: card.selectedOptionId
        }
        Row(
            modifier = modifier.padding(horizontal = 4.dp, vertical = 2.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Box(
                modifier = Modifier
                    .size(6.dp)
                    .clip(CircleShape)
                    .background(p.sageInk),
            )
            Text(
                text = store.t("nextStepSelected", mapOf("label" to resolvedLabel)),
                color = p.text2,
                fontSize = PebbleFont.caption,
                fontWeight = FontWeight.Medium,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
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

    BoxWithConstraints(modifier = modifier.fillMaxWidth()) {
        val useTwoColumns = maxWidth >= 420.dp && !inSidebar && card.options.size >= 2
        Column(
            modifier = Modifier.fillMaxWidth(),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            if (card.title.isNotBlank()) {
                Text(
                    text = card.title,
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.Medium,
                    modifier = Modifier.padding(horizontal = 4.dp),
                )
            }
            if (useTwoColumns) {
                val indexedOptions = card.options.mapIndexed { idx, opt -> idx to opt }
                indexedOptions.chunked(2).forEach { pair ->
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .height(IntrinsicSize.Max),
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        pair.forEach { (idx, opt) ->
                            val isPrimary = opt.style == "primary" || (!hasExplicitPrimary && idx == 0)
                            NextStepDecisionButton(
                                store = store,
                                option = opt,
                                isPrimary = isPrimary,
                                pal = pal,
                                isSubmitting = submittingId == opt.id,
                                enabled = submittingId == null,
                                onClick = { onSelect(opt) },
                                modifier = Modifier
                                    .weight(1f)
                                    .fillMaxHeight()
                                    .defaultMinSize(minHeight = 48.dp),
                            )
                        }
                        if (pair.size == 1) {
                            Spacer(modifier = Modifier.weight(1f))
                        }
                    }
                }
            } else {
                card.options.forEachIndexed { idx, opt ->
                    val isPrimary = opt.style == "primary" || (!hasExplicitPrimary && idx == 0)
                    NextStepDecisionButton(
                        store = store,
                        option = opt,
                        isPrimary = isPrimary,
                        pal = pal,
                        isSubmitting = submittingId == opt.id,
                        enabled = submittingId == null,
                        onClick = { onSelect(opt) },
                        modifier = Modifier
                            .fillMaxWidth()
                            .defaultMinSize(minHeight = 48.dp),
                    )
                }
            }
        }
    }
}

@Composable
private fun NextStepDecisionButton(
    store: PebbleStore,
    option: NextStepOption,
    isPrimary: Boolean,
    pal: BotAccent,
    isSubmitting: Boolean,
    enabled: Boolean,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val content: @Composable () -> Unit = {
        Column(
            modifier = Modifier.fillMaxWidth(),
            horizontalAlignment = Alignment.Start,
            verticalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween,
            ) {
                Text(
                    text = store.t(if (isPrimary) "nextStepRecommended" else "nextStepAlternative"),
                    color = if (isPrimary) pal.collabInk else p.mute,
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f),
                )
                if (isSubmitting) {
                    CircularProgressIndicator(
                        modifier = Modifier.size(14.dp),
                        strokeWidth = 1.8.dp,
                        color = if (isPrimary) pal.collabInk else p.text2,
                    )
                } else {
                    Icon(
                        painter = painterResource(PebbleIcons.ArrowForward),
                        contentDescription = null,
                        tint = if (isPrimary) pal.collabInk else p.text2,
                        modifier = Modifier.size(16.dp),
                    )
                }
            }
            Text(
                text = if (isSubmitting) store.t("nextStepSending") else option.label,
                color = p.text,
                fontSize = PebbleFont.secondary,
                fontWeight = FontWeight.SemiBold,
                lineHeight = PebbleFont.secondary * 1.35f,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
            )
            if (option.description.isNotBlank()) {
                Text(
                    text = option.description,
                    color = p.text2,
                    fontSize = PebbleFont.caption,
                    lineHeight = PebbleFont.caption * 1.4f,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
    }

    if (isPrimary) {
        FilledTonalButton(
            onClick = onClick,
            enabled = enabled,
            shape = DecisionCardShape,
            border = BorderStroke(1.dp, pal.collabInk.copy(alpha = if (p.dark) 0.34f else 0.26f)),
            colors = ButtonDefaults.filledTonalButtonColors(
                containerColor = pal.soft,
                contentColor = pal.collabInk,
                disabledContainerColor = pal.soft.copy(alpha = 0.55f),
                disabledContentColor = pal.collabInk.copy(alpha = 0.55f),
            ),
            contentPadding = DecisionCardPadding,
            modifier = modifier,
        ) {
            content()
        }
    } else {
        OutlinedButton(
            onClick = onClick,
            enabled = enabled,
            shape = DecisionCardShape,
            border = BorderStroke(1.dp, p.s2),
            colors = ButtonDefaults.outlinedButtonColors(
                containerColor = p.card,
                contentColor = p.text,
                disabledContainerColor = p.card.copy(alpha = 0.6f),
                disabledContentColor = p.text2.copy(alpha = 0.6f),
            ),
            contentPadding = DecisionCardPadding,
            modifier = modifier,
        ) {
            content()
        }
    }
}
