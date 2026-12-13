package ai.pebble.android.ui.chat

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.RadioButton
import androidx.compose.material3.RadioButtonDefaults
import androidx.compose.material3.Surface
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
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.ChatCard
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.errText
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.TagPill
import kotlinx.coroutines.launch

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun ActionCardView(
    store: PebbleStore,
    card: ChatCard,
    botId: String,
    inSidebar: Boolean = false,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val haptic = LocalHapticFeedback.current

    val options = card.options.orEmpty()
    val fields = card.fields.orEmpty()
    val actions = card.actions.orEmpty()
    val initialOption = card.selectedOption?.takeIf { it.isNotBlank() } ?: options.firstOrNull()?.id.orEmpty()

    var selectedOpt by remember(card.id, card.selectedOption, card.status) {
        mutableStateOf(initialOption)
    }
    var submittingActionId by remember(card.id) { mutableStateOf<String?>(null) }
    var localError by remember(card.id, card.errorText, card.status) { mutableStateOf("") }

    val botIdx = store.bots.indexOfFirst { it.id == botId }.coerceAtLeast(0)
    val botObj = store.bots.getOrNull(botIdx)
    val pal = p.bot(botId, botIdx, botObj?.color)

    val cardBg = if (inSidebar) p.s1 else p.card
    val subSurface = if (inSidebar) p.card else p.s1
    val isTerminal = card.status == "confirmed" || card.status == "dismissed"
    val effectiveError = localError.ifEmpty { if (card.status == "failed") card.errorText.orEmpty() else "" }

    val statusText = when (card.status) {
        "confirmed" -> store.t("cardStatusConfirmed")
        "dismissed" -> store.t("cardStatusDismissed")
        "failed" -> store.t("cardStatusFailed")
        else -> store.t("cardStatusPending")
    }
    val statusBg = when (card.status) {
        "confirmed" -> p.sage
        "failed" -> p.pink
        else -> subSurface
    }
    val statusFg = when (card.status) {
        "confirmed" -> p.sageInk
        "dismissed" -> p.text2
        "failed" -> p.pinkInk
        else -> p.busyInk
    }

    val categoryBadge = card.badge?.trim().takeIf { !it.isNullOrEmpty() } ?: when (card.kind) {
        "choice" -> store.t("cardKindChoice")
        "config" -> store.t("cardKindConfig")
        "info" -> store.t("cardKindInfo")
        else -> store.t("cardKindConfirm")
    }

    val summaryText = if (card.status == "confirmed") {
        val detail = card.resultSummary?.takeIf { it.isNotBlank() } ?: card.resolvedLabel.orEmpty()
        store.t("cardConfirmedPrefix") + detail
    } else {
        store.t("cardDismissedSummary")
    }

    Surface(
        color = cardBg,
        shape = PebbleDimens.bubbleShape,
        modifier = modifier
            .then(if (inSidebar) Modifier.fillMaxWidth() else Modifier.widthIn(max = 520.dp).fillMaxWidth()),
    ) {
        Column(
            modifier = Modifier.padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(if (isTerminal) 10.dp else 12.dp),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(10.dp),
                verticalAlignment = Alignment.Top,
            ) {
                Column(
                    modifier = Modifier.weight(1f),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    if (categoryBadge.isNotEmpty()) {
                        TagPill(text = categoryBadge, bg = subSurface, fg = p.text2)
                    }
                    Text(
                        text = card.title,
                        color = p.text,
                        fontSize = PebbleFont.cardTitle,
                        fontWeight = FontWeight.Bold,
                        lineHeight = PebbleFont.cardTitle * 1.35f,
                    )
                }
                TagPill(text = statusText, bg = statusBg, fg = statusFg)
            }

            if (isTerminal) {
                Surface(
                    color = subSurface,
                    shape = PebbleDimens.rowShape,
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Row(
                        modifier = Modifier.padding(horizontal = 12.dp, vertical = 9.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Box(
                            modifier = Modifier
                                .size(7.dp)
                                .clip(CircleShape)
                                .background(if (card.status == "confirmed") p.sageInk else p.mute),
                        )
                        Text(
                            text = summaryText,
                            color = p.text2,
                            fontSize = PebbleFont.secondary,
                            lineHeight = PebbleFont.secondary * 1.4f,
                        )
                    }
                }
            } else {
                card.description?.takeIf { it.isNotBlank() }?.let { desc ->
                    Text(
                        text = desc,
                        color = p.text2,
                        fontSize = PebbleFont.secondary,
                        lineHeight = PebbleFont.secondary * 1.45f,
                    )
                }

                if (fields.isNotEmpty()) {
                    Surface(
                        color = subSurface,
                        shape = PebbleDimens.rowShape,
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        Column(modifier = Modifier.fillMaxWidth()) {
                            fields.forEachIndexed { idx, field ->
                                Row(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .padding(horizontal = 12.dp, vertical = 8.dp),
                                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                ) {
                                    Text(
                                        text = field.label,
                                        color = p.mute,
                                        fontSize = PebbleFont.caption,
                                    )
                                    Text(
                                        text = field.value,
                                        color = p.text,
                                        fontSize = if (field.mono == true) PebbleFont.caption else PebbleFont.secondary,
                                        fontFamily = if (field.mono == true) MonoFont else null,
                                        textAlign = TextAlign.End,
                                        modifier = Modifier.weight(1f),
                                    )
                                }
                                if (idx < fields.lastIndex) {
                                    HorizontalDivider(
                                        modifier = Modifier.padding(horizontal = 12.dp),
                                        thickness = 0.5.dp,
                                        color = p.s2,
                                    )
                                }
                            }
                        }
                    }
                }

                if (options.isNotEmpty()) {
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .selectableGroup(),
                        verticalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        options.forEach { opt ->
                            val selected = selectedOpt == opt.id
                            val optBg = if (selected) pal.soft else subSurface
                            val optBorder = if (selected) BorderStroke(1.dp, pal.accent) else null
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .defaultMinSize(minHeight = 48.dp)
                                    .clip(PebbleDimens.rowShape)
                                    .background(optBg)
                                    .then(
                                        if (optBorder != null) Modifier.border(optBorder, PebbleDimens.rowShape)
                                        else Modifier,
                                    )
                                    .selectable(
                                        selected = selected,
                                        enabled = submittingActionId == null,
                                        role = Role.RadioButton,
                                        onClick = {
                                            selectedOpt = opt.id
                                            if (localError.isNotEmpty()) localError = ""
                                        },
                                    )
                                    .padding(horizontal = 12.dp, vertical = 10.dp),
                                horizontalArrangement = Arrangement.spacedBy(10.dp),
                                verticalAlignment = Alignment.Top,
                            ) {
                                RadioButton(
                                    selected = selected,
                                    onClick = null,
                                    colors = RadioButtonDefaults.colors(
                                        selectedColor = pal.accent,
                                        unselectedColor = p.mute,
                                    ),
                                    modifier = Modifier.padding(top = 2.dp),
                                )
                                Column(
                                    modifier = Modifier.weight(1f),
                                    verticalArrangement = Arrangement.spacedBy(2.dp),
                                ) {
                                    Row(
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                                    ) {
                                        Text(
                                            text = opt.label,
                                            color = p.text,
                                            fontSize = PebbleFont.body,
                                            fontWeight = FontWeight.SemiBold,
                                        )
                                        opt.badge?.takeIf { it.isNotBlank() }?.let { badge ->
                                            TagPill(text = badge, bg = p.sage, fg = p.sageInk)
                                        }
                                    }
                                    opt.description?.takeIf { it.isNotBlank() }?.let { desc ->
                                        Text(
                                            text = desc,
                                            color = p.text2,
                                            fontSize = PebbleFont.caption,
                                            lineHeight = PebbleFont.caption * 1.4f,
                                        )
                                    }
                                }
                            }
                        }
                    }
                }

                if (effectiveError.isNotEmpty()) {
                    Surface(
                        color = p.pink,
                        shape = PebbleDimens.rowShape,
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        Column(
                            modifier = Modifier.padding(horizontal = 12.dp, vertical = 10.dp),
                            verticalArrangement = Arrangement.spacedBy(2.dp),
                        ) {
                            Text(
                                text = store.t("cardFailedPrefix") + effectiveError,
                                color = p.pinkInk,
                                fontSize = PebbleFont.secondary,
                                fontWeight = FontWeight.SemiBold,
                            )
                            Text(
                                text = store.t("cardRetryHint"),
                                color = p.pinkInk,
                                fontSize = PebbleFont.caption,
                            )
                        }
                    }
                }

                if (actions.isNotEmpty()) {
                    val busy = submittingActionId != null
                    FlowRow(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End),
                        verticalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        actions.forEach { act ->
                            val isThisBusy = submittingActionId == act.id
                            val btnLabel = if (isThisBusy) store.t("cardSubmitting") else act.label
                            val onTrigger: () -> Unit = {
                                if (!busy) {
                                    localError = ""
                                    submittingActionId = act.id
                                    if (act.kind != "dismiss") {
                                        haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                                    }
                                    val chosen = if (options.isEmpty()) null else selectedOpt.ifBlank { null }
                                    scope.launch {
                                        try {
                                            store.respondCard(card.id, act.id, chosen)
                                        } catch (t: Throwable) {
                                            localError = errText(t, store.t("cardStatusFailed"))
                                        } finally {
                                            submittingActionId = null
                                        }
                                    }
                                }
                            }
                            when (act.style) {
                                "primary" -> {
                                    Button(
                                        onClick = onTrigger,
                                        enabled = !busy,
                                        colors = ButtonDefaults.buttonColors(
                                            containerColor = pal.accent,
                                            contentColor = pal.onAccent,
                                        ),
                                        contentPadding = PaddingValues(horizontal = 16.dp, vertical = 8.dp),
                                        modifier = Modifier.defaultMinSize(minHeight = 48.dp),
                                    ) {
                                        Text(
                                            text = btnLabel,
                                            fontSize = PebbleFont.body,
                                            fontWeight = FontWeight.SemiBold,
                                        )
                                    }
                                }
                                "danger" -> {
                                    Button(
                                        onClick = onTrigger,
                                        enabled = !busy,
                                        colors = ButtonDefaults.buttonColors(
                                            containerColor = p.pink,
                                            contentColor = p.pinkInk,
                                        ),
                                        contentPadding = PaddingValues(horizontal = 14.dp, vertical = 8.dp),
                                        modifier = Modifier.defaultMinSize(minHeight = 48.dp),
                                    ) {
                                        Text(
                                            text = btnLabel,
                                            fontSize = PebbleFont.body,
                                            fontWeight = FontWeight.SemiBold,
                                        )
                                    }
                                }
                                else -> {
                                    OutlinedButton(
                                        onClick = onTrigger,
                                        enabled = !busy,
                                        contentPadding = PaddingValues(horizontal = 14.dp, vertical = 8.dp),
                                        modifier = Modifier.defaultMinSize(minHeight = 48.dp),
                                    ) {
                                        Text(
                                            text = btnLabel,
                                            color = p.text,
                                            fontSize = PebbleFont.body,
                                        )
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}
