package ai.pebble.android.ui.chat

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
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
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.ChatCard
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.errText
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleFont
import kotlinx.coroutines.launch

private val CardShape = RoundedCornerShape(16.dp)
private val OptionShape = RoundedCornerShape(10.dp)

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
    val settingsItems = card.settings.orEmpty()
    val actions = card.actions.orEmpty()
    val isSettingsCard = card.kind == "settings" || settingsItems.isNotEmpty()
    val initialOption = card.selectedOption?.takeIf { it.isNotBlank() } ?: options.firstOrNull()?.id.orEmpty()

    var selectedOpt by remember(card.id, card.selectedOption, card.status) {
        mutableStateOf(initialOption)
    }
    var draftValues by remember(card.id, card.status) {
        mutableStateOf(buildInitialCardSettingValues(settingsItems))
    }
    var submittingActionId by remember(card.id) { mutableStateOf<String?>(null) }
    var localError by remember(card.id, card.errorText, card.status) { mutableStateOf("") }

    val botIdx = store.bots.indexOfFirst { it.id == botId }.coerceAtLeast(0)
    val botObj = store.bots.getOrNull(botIdx)
    val pal = p.bot(botId, botIdx, botObj?.color)

    val cardBg = if (inSidebar) p.s1 else p.card
    val isTerminal = card.status == "confirmed" || card.status == "dismissed"
    val effectiveError = localError.ifEmpty { if (card.status == "failed") card.errorText.orEmpty() else "" }
    val explicitBadge = card.badge?.trim().takeIf { !it.isNullOrEmpty() }

    if (card.kind == "secret_receipt") {
        val saved = card.resolvedActionId == "saved"
        val receiptKey = when (card.resolvedActionId) {
            "saved" -> "secretReceiptSaved"
            "declined" -> "secretReceiptDeclined"
            "takeover_requested" -> "secretReceiptTakeover"
            "timed_out" -> "secretReceiptTimedOut"
            else -> "secretReceiptCancelled"
        }
        Surface(
            color = cardBg,
            shape = CardShape,
            modifier = modifier.then(
                if (inSidebar) Modifier.fillMaxWidth() else Modifier.widthIn(max = 400.dp),
            ),
        ) {
            Row(
                modifier = Modifier.padding(horizontal = 14.dp, vertical = 10.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Box(
                    modifier = Modifier
                        .size(6.dp)
                        .clip(CircleShape)
                        .background(if (saved) p.sageInk else p.mute),
                )
                Text(
                    text = card.title,
                    color = p.text,
                    fontSize = PebbleFont.secondary,
                    fontWeight = FontWeight.Medium,
                    lineHeight = PebbleFont.secondary * 1.4f,
                    modifier = Modifier.weight(1f, fill = false),
                )
                if (explicitBadge != null) {
                    Surface(
                        color = p.s1,
                        shape = CircleShape,
                    ) {
                        Text(
                            text = explicitBadge,
                            color = p.text2,
                            fontSize = PebbleFont.caption,
                            fontWeight = FontWeight.Medium,
                            modifier = Modifier.padding(horizontal = 7.dp, vertical = 1.dp),
                        )
                    }
                }
                Text(
                    text = store.t(receiptKey),
                    color = if (saved) p.sageInk else p.mute,
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.Medium,
                    modifier = Modifier.padding(start = 4.dp),
                )
            }
        }
        return
    }

    if (isTerminal) {
        val confirmed = card.status == "confirmed"
        val detail = if (confirmed) {
            val settingsDetail = if (settingsItems.isNotEmpty()) {
                formatAppliedCardSettingsSummary(settingsItems, store)
            } else {
                ""
            }
            (settingsDetail.takeIf { it.isNotBlank() }
                ?: card.resultSummary?.takeIf { it.isNotBlank() }
                ?: card.resolvedLabel.orEmpty()).trim()
        } else {
            ""
        }
        Surface(
            color = cardBg,
            shape = CardShape,
            modifier = modifier.then(
                if (inSidebar) Modifier.fillMaxWidth() else Modifier.widthIn(max = 400.dp),
            ),
        ) {
            Column(
                modifier = Modifier.padding(horizontal = 14.dp, vertical = 10.dp),
                verticalArrangement = Arrangement.spacedBy(3.dp),
            ) {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Box(
                        modifier = Modifier
                            .size(6.dp)
                            .clip(CircleShape)
                            .background(if (confirmed) p.sageInk else p.mute),
                    )
                    Text(
                        text = card.title,
                        color = p.text,
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.Medium,
                        lineHeight = PebbleFont.secondary * 1.4f,
                        modifier = Modifier.weight(1f, fill = false),
                    )
                    Text(
                        text = store.t(
                            if (confirmed) {
                                if (isSettingsCard) "cardStatusApplied" else "cardStatusConfirmed"
                            } else {
                                "cardStatusDismissed"
                            },
                        ),
                        color = if (confirmed) p.sageInk else p.mute,
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.Medium,
                        modifier = Modifier.padding(start = 4.dp),
                    )
                }
                if (detail.isNotEmpty()) {
                    Text(
                        text = detail,
                        color = p.text2,
                        fontSize = PebbleFont.caption,
                        lineHeight = PebbleFont.caption * 1.4f,
                        modifier = Modifier.padding(start = 14.dp),
                    )
                }
            }
        }
        return
    }

    Surface(
        color = cardBg,
        shape = CardShape,
        modifier = modifier.then(
            if (inSidebar) Modifier.fillMaxWidth() else Modifier.widthIn(max = 420.dp).fillMaxWidth(),
        ),
    ) {
        Column(
            modifier = Modifier.padding(horizontal = 14.dp, vertical = 12.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            explicitBadge?.let { badge ->
                Text(
                    text = badge,
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.Medium,
                )
            }

            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(
                    text = card.title,
                    color = p.text,
                    fontSize = PebbleFont.body,
                    fontWeight = FontWeight.SemiBold,
                    lineHeight = PebbleFont.body * 1.35f,
                    modifier = Modifier.weight(1f),
                )
                if (card.status == "failed") {
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(5.dp),
                    ) {
                        Box(
                            modifier = Modifier
                                .size(6.dp)
                                .clip(CircleShape)
                                .background(p.danger),
                        )
                        Text(
                            text = store.t("cardStatusFailed"),
                            color = p.pinkInk,
                            fontSize = PebbleFont.caption,
                            fontWeight = FontWeight.Medium,
                        )
                    }
                }
            }

            card.description?.takeIf { it.isNotBlank() }?.let { desc ->
                Text(
                    text = desc,
                    color = p.text2,
                    fontSize = PebbleFont.secondary,
                    lineHeight = PebbleFont.secondary * 1.45f,
                )
            }

            if (fields.isNotEmpty()) {
                Column(modifier = Modifier.fillMaxWidth().padding(top = 2.dp)) {
                    HorizontalDivider(thickness = 0.5.dp, color = p.s2)
                    Column(
                        modifier = Modifier.fillMaxWidth().padding(vertical = 6.dp),
                        verticalArrangement = Arrangement.spacedBy(4.dp),
                    ) {
                        fields.forEach { field ->
                            Row(
                                modifier = Modifier.fillMaxWidth(),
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
                                    color = if (field.mono == true) p.text else p.text2,
                                    fontSize = PebbleFont.caption,
                                    fontFamily = if (field.mono == true) MonoFont else null,
                                    textAlign = TextAlign.End,
                                    modifier = Modifier.weight(1f),
                                )
                            }
                        }
                    }
                    HorizontalDivider(thickness = 0.5.dp, color = p.s2)
                }
            }

            if (settingsItems.isNotEmpty()) {
                ActionCardSettingsSection(
                    store = store,
                    items = settingsItems,
                    values = draftValues,
                    disabled = submittingActionId != null,
                    inSidebar = inSidebar,
                    accentColor = pal.accent,
                    onAccentColor = pal.onAccent,
                    onChange = { slot, nextVal ->
                        draftValues = draftValues + (slot to nextVal)
                        if (localError.isNotEmpty()) localError = ""
                    },
                )
            }

            if (options.isNotEmpty()) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .selectableGroup(),
                    verticalArrangement = Arrangement.spacedBy(2.dp),
                ) {
                    options.forEach { opt ->
                        val selected = selectedOpt == opt.id
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .defaultMinSize(minHeight = 48.dp)
                                .clip(OptionShape)
                                .background(if (selected) pal.soft else Color.Transparent)
                                .selectable(
                                    selected = selected,
                                    enabled = submittingActionId == null,
                                    role = Role.RadioButton,
                                    onClick = {
                                        selectedOpt = opt.id
                                        if (localError.isNotEmpty()) localError = ""
                                    },
                                )
                                .padding(horizontal = 10.dp, vertical = 7.dp),
                            horizontalArrangement = Arrangement.spacedBy(9.dp),
                            verticalAlignment = Alignment.Top,
                        ) {
                            Box(
                                contentAlignment = Alignment.Center,
                                modifier = Modifier
                                    .padding(top = 3.dp)
                                    .size(14.dp)
                                    .border(1.5.dp, if (selected) pal.accent else p.mute, CircleShape),
                            ) {
                                if (selected) {
                                    Box(
                                        modifier = Modifier
                                            .size(7.dp)
                                            .clip(CircleShape)
                                            .background(pal.accent),
                                    )
                                }
                            }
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
                                        fontSize = PebbleFont.secondary,
                                        fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Medium,
                                    )
                                    opt.badge?.takeIf { it.isNotBlank() }?.let { badge ->
                                        Text(
                                            text = badge,
                                            color = p.sageInk,
                                            fontSize = PebbleFont.caption,
                                            fontWeight = FontWeight.Medium,
                                        )
                                    }
                                }
                                opt.description?.takeIf { it.isNotBlank() }?.let { desc ->
                                    Text(
                                        text = desc,
                                        color = p.mute,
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
                    shape = OptionShape,
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Column(
                        modifier = Modifier.padding(horizontal = 10.dp, vertical = 8.dp),
                        verticalArrangement = Arrangement.spacedBy(2.dp),
                    ) {
                        Text(
                            text = store.t("cardFailedPrefix") + effectiveError,
                            color = p.pinkInk,
                            fontSize = PebbleFont.caption,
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
                    modifier = Modifier.fillMaxWidth().padding(top = 2.dp),
                    horizontalArrangement = Arrangement.spacedBy(6.dp, Alignment.End),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    actions.forEach { act ->
                        val isThisBusy = submittingActionId == act.id
                        val resolvedLabel = when {
                            act.kind == "apply_settings" && act.label.trim() == "Apply" -> store.t("cardApplyAction")
                            act.kind == "dismiss" && act.label.trim() == "Dismiss" -> store.t("cardDismissAction")
                            else -> act.label
                        }
                        val btnLabel = if (isThisBusy) store.t("cardSubmitting") else resolvedLabel
                        val onTrigger: () -> Unit = {
                            if (!busy) {
                                localError = ""
                                submittingActionId = act.id
                                if (act.kind != "dismiss") {
                                    haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                                }
                                val chosen = if (options.isEmpty()) null else selectedOpt.ifBlank { null }
                                val sendValues = if (act.kind == "apply_settings" && settingsItems.isNotEmpty()) draftValues else null
                                scope.launch {
                                    try {
                                        store.respondCard(card.id, act.id, chosen, sendValues)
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
                                        fontSize = PebbleFont.secondary,
                                        fontWeight = FontWeight.SemiBold,
                                    )
                                }
                            }
                            "danger" -> {
                                TextButton(
                                    onClick = onTrigger,
                                    enabled = !busy,
                                    colors = ButtonDefaults.textButtonColors(contentColor = p.danger),
                                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 8.dp),
                                    modifier = Modifier.defaultMinSize(minHeight = 48.dp),
                                ) {
                                    Text(
                                        text = btnLabel,
                                        fontSize = PebbleFont.secondary,
                                        fontWeight = FontWeight.Medium,
                                    )
                                }
                            }
                            else -> {
                                TextButton(
                                    onClick = onTrigger,
                                    enabled = !busy,
                                    colors = ButtonDefaults.textButtonColors(contentColor = p.text2),
                                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 8.dp),
                                    modifier = Modifier.defaultMinSize(minHeight = 48.dp),
                                ) {
                                    Text(
                                        text = btnLabel,
                                        fontSize = PebbleFont.secondary,
                                        fontWeight = FontWeight.Medium,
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
