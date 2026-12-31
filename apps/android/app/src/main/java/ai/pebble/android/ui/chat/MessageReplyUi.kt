package ai.pebble.android.ui.chat
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement; import androidx.compose.foundation.layout.Box; import androidx.compose.foundation.layout.Column; import androidx.compose.foundation.layout.IntrinsicSize; import androidx.compose.foundation.layout.Row; import androidx.compose.foundation.layout.Spacer; import androidx.compose.foundation.layout.WindowInsets; import androidx.compose.foundation.layout.fillMaxHeight; import androidx.compose.foundation.layout.fillMaxWidth; import androidx.compose.foundation.layout.height; import androidx.compose.foundation.layout.heightIn; import androidx.compose.foundation.layout.imePadding; import androidx.compose.foundation.layout.navigationBarsPadding; import androidx.compose.foundation.layout.padding; import androidx.compose.foundation.layout.size; import androidx.compose.foundation.layout.width; import androidx.compose.foundation.rememberScrollState; import androidx.compose.foundation.shape.RoundedCornerShape; import androidx.compose.foundation.text.BasicTextField; import androidx.compose.foundation.verticalScroll; import androidx.compose.material3.Button; import androidx.compose.material3.ButtonDefaults; import androidx.compose.material3.DropdownMenu; import androidx.compose.material3.DropdownMenuItem; import androidx.compose.material3.ExperimentalMaterial3Api; import androidx.compose.material3.HorizontalDivider; import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton; import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.Text; import androidx.compose.material3.TextButton; import androidx.compose.material3.rememberModalBottomSheetState; import androidx.compose.runtime.Composable; import androidx.compose.runtime.getValue; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.remember; import androidx.compose.runtime.setValue; import androidx.compose.ui.Alignment; import androidx.compose.ui.Modifier; import androidx.compose.ui.draw.clip; import androidx.compose.ui.graphics.Color; import androidx.compose.ui.graphics.SolidColor; import androidx.compose.ui.platform.testTag; import androidx.compose.ui.res.painterResource; import androidx.compose.ui.text.TextStyle; import androidx.compose.ui.text.font.FontWeight; import androidx.compose.ui.text.input.TextFieldValue; import androidx.compose.ui.text.style.TextOverflow; import androidx.compose.ui.unit.dp; import ai.pebble.android.data.ChatMessage; import ai.pebble.android.data.MessageReplyTo; import ai.pebble.android.data.PebbleStore; import ai.pebble.android.ui.theme.LocalPalette; import ai.pebble.android.ui.theme.PebbleFont; import ai.pebble.android.ui.theme.PebbleIcons
internal fun resolveReplySenderLabel(reply: MessageReplyTo, botName: String, store: PebbleStore): String {
    val explicit = reply.senderName?.trim().orEmpty(); if (explicit.isNotEmpty()) return explicit
    return when (reply.role?.lowercase().orEmpty()) {
        "user" -> store.t("msgSenderYou")
        else -> botName.ifEmpty { "Bot" }
    }
}
internal fun buildMessageReplyTarget(msg: ChatMessage, botName: String, store: PebbleStore, quote: String? = null): MessageReplyTo {
    val trimmedQuote = quote?.trim().orEmpty()
    val sender = when (msg.role) { "user" -> store.t("msgSenderYou"); "bot_in", "bot_out" -> { val raw = (if (msg.role == "bot_out") msg.to else msg.from).orEmpty().removePrefix("bot:"); store.botById(raw)?.displayName ?: raw.ifEmpty { botName } } else -> botName.ifEmpty { "Bot" } }
    val source = trimmedQuote.ifEmpty { msg.body }
    val singleLine = source
        .lineSequence().map { it.trim() }
        .filter { it.isNotEmpty() }
        .joinToString(" ")
    val excerpt = if (singleLine.length > 200) singleLine.take(200) + "…" else singleLine; return MessageReplyTo(messageId = msg.id, role = msg.role, senderName = sender, excerpt = excerpt, quote = trimmedQuote.ifEmpty { null })
}
@Composable internal fun MessageReplyReferenceCard(store: PebbleStore, reply: MessageReplyTo, botName: String, accentColor: Color, onUserBubble: Boolean = false, onJump: ((String) -> Unit)? = null) {
    val p = LocalPalette.current; val sender = resolveReplySenderLabel(reply, botName, store); val snippet = reply.displayExcerpt.ifEmpty { store.t("msgRepliedAttachment") }
    val onDarkUserBubble = onUserBubble && p.dark
    val bg = if (onDarkUserBubble) Color.Black.copy(alpha = 0.22f) else if (onUserBubble) Color.Black.copy(alpha = 0.06f) else p.s1
    val barColor = if (onDarkUserBubble) Color.White.copy(alpha = 0.85f) else accentColor
    val senderColor = if (onDarkUserBubble) Color.White else accentColor
    val snippetColor = if (onDarkUserBubble) Color.White.copy(alpha = 0.85f) else p.text2
    val clickMod = if (onJump != null) {
        Modifier.clickable(onClickLabel = store.t("msgJumpToReplied"), onClick = { onJump(reply.messageId) })
    } else { Modifier }
    Row(modifier = Modifier .fillMaxWidth() .clip(RoundedCornerShape(10.dp)) .background(bg) .then(clickMod) .padding(horizontal = 8.dp, vertical = 6.dp) .height(IntrinsicSize.Min), horizontalArrangement = Arrangement.spacedBy(8.dp)) { Box(modifier = Modifier .width(2.5.dp) .fillMaxHeight() .clip(RoundedCornerShape(2.dp)) .background(barColor)); Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) { Text(text = sender, color = senderColor, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis); Text(text = snippet, color = snippetColor, fontSize = PebbleFont.caption, lineHeight = PebbleFont.caption * 1.35f, maxLines = 2, overflow = TextOverflow.Ellipsis) } }
}
@Composable internal fun ComposerReplyPreviewBar(store: PebbleStore, reply: MessageReplyTo, botName: String, accentColor: Color, onCancel: () -> Unit) {
    val p = LocalPalette.current; val sender = resolveReplySenderLabel(reply, botName, store); val snippet = reply.displayExcerpt.ifEmpty { store.t("msgRepliedAttachment") }
    Row(modifier = Modifier .fillMaxWidth() .padding(start = 10.dp, end = 4.dp, top = 8.dp) .clip(RoundedCornerShape(12.dp)) .background(p.s1) .padding(start = 10.dp, end = 2.dp, top = 4.dp, bottom = 4.dp) .height(IntrinsicSize.Min) .testTag("chat.composer.replyPreview"), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Box(modifier = Modifier .width(2.5.dp) .fillMaxHeight() .padding(vertical = 4.dp) .clip(RoundedCornerShape(2.dp)) .background(accentColor))
        Column(modifier = Modifier .weight(1f) .padding(vertical = 2.dp), verticalArrangement = Arrangement.spacedBy(1.dp)) { Text(text = store.t("msgReplyingTo", mapOf("sender" to sender)), color = accentColor, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis); Text(text = snippet, color = p.text2, fontSize = PebbleFont.caption, maxLines = 1, overflow = TextOverflow.Ellipsis) }
        IconButton(onClick = onCancel) { Icon(painter = painterResource(PebbleIcons.Close), contentDescription = store.t("msgCancelReply"), tint = p.mute, modifier = Modifier.size(18.dp)) }
    }
}
@Composable internal fun MessageActionMenu(expanded: Boolean, onDismiss: () -> Unit, store: PebbleStore, hasText: Boolean, onReply: (() -> Unit)?, onForward: (() -> Unit)? = null, onStartMultiSelect: (() -> Unit)? = null, onCopy: (() -> Unit)?, onSelectText: (() -> Unit)?, onRetryFailed: (() -> Unit)? = null, onDeleteFailed: (() -> Unit)? = null, onSteerQueued: (() -> Unit)? = null, steerQueuedLabel: String? = null, onDeleteQueued: (() -> Unit)? = null, onViewSubsession: (() -> Unit)? = null, viewSubsessionSubtitle: String? = null) {
    val p = LocalPalette.current
    val isQueuedOnly = onSteerQueued != null || onDeleteQueued != null
    DropdownMenu(expanded = expanded, onDismissRequest = onDismiss, containerColor = p.card) {
        if (isQueuedOnly) {
            if (onSteerQueued != null) {
                DropdownMenuItem(
                    text = { Text(steerQueuedLabel ?: store.t("queueSteerNow"), color = p.text, fontSize = PebbleFont.body) },
                    leadingIcon = { Icon(painter = painterResource(PebbleIcons.ArrowUpward), contentDescription = null, tint = p.text2, modifier = Modifier.size(18.dp)) },
                    onClick = { onDismiss(); onSteerQueued() },
                )
            }
            if (onDeleteQueued != null) {
                DropdownMenuItem(
                    text = { Text(store.t("queueDelete"), color = p.danger, fontSize = PebbleFont.body) },
                    leadingIcon = { Icon(painter = painterResource(PebbleIcons.DeleteOutline), contentDescription = null, tint = p.danger, modifier = Modifier.size(18.dp)) },
                    onClick = { onDismiss(); onDeleteQueued() },
                )
            }
            return@DropdownMenu
        }
        if (onRetryFailed != null) {
            DropdownMenuItem(
                text = { Text(store.t("msgRetrySend"), color = p.text, fontSize = PebbleFont.body) },
                leadingIcon = { Icon(painter = painterResource(PebbleIcons.Refresh), contentDescription = null, tint = p.text2, modifier = Modifier.size(18.dp)) },
                onClick = { onDismiss(); onRetryFailed() },
            )
        }
        if (onReply != null && onRetryFailed == null) {
            DropdownMenuItem(
                text = { Text(store.t("msgReply"), color = p.text, fontSize = PebbleFont.body) },
                leadingIcon = { Icon(painter = painterResource(PebbleIcons.Reply), contentDescription = null, tint = p.text2, modifier = Modifier.size(18.dp)) },
                onClick = { onDismiss(); onReply() },
            )
        }
        if (onForward != null && onRetryFailed == null) {
            DropdownMenuItem(
                text = { Text(store.t("msgForward"), color = p.text, fontSize = PebbleFont.body) },
                leadingIcon = { Icon(painter = painterResource(PebbleIcons.ArrowForward), contentDescription = null, tint = p.text2, modifier = Modifier.size(18.dp)) },
                onClick = { onDismiss(); onForward() },
            )
        }
        if (onStartMultiSelect != null && onRetryFailed == null) {
            DropdownMenuItem(
                text = { Text(store.t("msgMultiSelect"), color = p.text, fontSize = PebbleFont.body) },
                leadingIcon = { Icon(painter = painterResource(PebbleIcons.CheckCircle), contentDescription = null, tint = p.text2, modifier = Modifier.size(18.dp)) },
                onClick = { onDismiss(); onStartMultiSelect() },
                modifier = Modifier.testTag("chat.ctx.multiSelect"),
            )
        }
        if (hasText && onCopy != null) {
            DropdownMenuItem(
                text = { Text(store.t("copy"), color = p.text, fontSize = PebbleFont.body) },
                leadingIcon = { Icon(painter = painterResource(PebbleIcons.ContentPaste), contentDescription = null, tint = p.text2, modifier = Modifier.size(18.dp)) },
                onClick = { onDismiss(); onCopy() },
            )
        }
        if (hasText && onSelectText != null && onRetryFailed == null) {
            DropdownMenuItem(
                text = { Text(store.t("msgSelectText"), color = p.text, fontSize = PebbleFont.body) },
                leadingIcon = { Icon(painter = painterResource(PebbleIcons.FormatQuote), contentDescription = null, tint = p.text2, modifier = Modifier.size(18.dp)) },
                onClick = { onDismiss(); onSelectText() },
            )
        }
        if (onDeleteFailed != null) {
            DropdownMenuItem(
                text = { Text(store.t("msgDeleteFailed"), color = p.danger, fontSize = PebbleFont.body) },
                leadingIcon = { Icon(painter = painterResource(PebbleIcons.DeleteOutline), contentDescription = null, tint = p.danger, modifier = Modifier.size(18.dp)) },
                onClick = { onDismiss(); onDeleteFailed() },
            )
        }
        if (onViewSubsession != null && onRetryFailed == null) {
            val hasPrimaryBefore = onReply != null || onForward != null || onStartMultiSelect != null || (hasText && onCopy != null) || (hasText && onSelectText != null)
            if (hasPrimaryBefore) {
                HorizontalDivider(
                    color = p.s2,
                    thickness = 0.5.dp,
                    modifier = Modifier.padding(vertical = 4.dp),
                )
            }
            DropdownMenuItem(
                text = {
                    Column(verticalArrangement = Arrangement.spacedBy(1.dp)) {
                        Text(
                            text = store.t("msgViewSubsession"),
                            color = p.text,
                            fontSize = PebbleFont.body,
                            fontWeight = FontWeight.Medium,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                        if (!viewSubsessionSubtitle.isNullOrBlank()) {
                            Text(
                                text = viewSubsessionSubtitle,
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                },
                leadingIcon = {
                    Icon(
                        painter = painterResource(PebbleIcons.GitBranch),
                        contentDescription = null,
                        tint = p.text2,
                        modifier = Modifier.size(18.dp),
                    )
                },
                onClick = { onDismiss(); onViewSubsession() },
                modifier = Modifier.testTag("chat.ctx.viewSubsession"),
            )
        }
    }
}
@OptIn(ExperimentalMaterial3Api::class) @Composable
internal fun MessageSelectTextSheet(store: PebbleStore, message: ChatMessage, onQuote: (String) -> Unit, onCopy: (String) -> Unit, onDismiss: () -> Unit) {
    val p = LocalPalette.current; val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true); var fieldValue by remember(message.id, message.body) { mutableStateOf(TextFieldValue(message.body)) }
    val selectedText = remember(fieldValue) { val sel = fieldValue.selection; if (sel.collapsed) { "" } else { val start = sel.min.coerceIn(0, fieldValue.text.length); val end = sel.max.coerceIn(start, fieldValue.text.length); fieldValue.text.substring(start, end).trim() } }
    ModalBottomSheet(onDismissRequest = onDismiss, sheetState = sheetState, containerColor = p.card, contentWindowInsets = { WindowInsets(0, 0, 0, 0) }) {
        Column(modifier = Modifier .fillMaxWidth() .navigationBarsPadding() .imePadding() .padding(horizontal = 16.dp) .padding(bottom = 24.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                Text(text = store.t("msgSelectText"), color = p.text, fontSize = PebbleFont.cardTitle, fontWeight = FontWeight.SemiBold); Spacer(modifier = Modifier.weight(1f))
                TextButton(onClick = onDismiss) { Text(store.t("close"), color = p.text2, fontSize = PebbleFont.secondary) }
                Button(
                    onClick = { if (selectedText.isNotEmpty()) { onQuote(selectedText); onDismiss() } else { onCopy(message.body); onDismiss() } },
                    colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                ) { Text(text = if (selectedText.isNotEmpty()) store.t("msgQuoteSelection") else store.t("copy"), fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold) }
            }
            Box(modifier = Modifier .fillMaxWidth() .heightIn(min = 160.dp, max = 420.dp) .clip(RoundedCornerShape(12.dp)) .background(p.s1) .verticalScroll(rememberScrollState()) .padding(14.dp)) {
                BasicTextField(
                    value = fieldValue,
                    onValueChange = { next -> if (next.text == message.body) { fieldValue = next } },
                    readOnly = true,
                    textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body, lineHeight = PebbleFont.body * 1.48f),
                    cursorBrush = SolidColor(p.accent),
                    modifier = Modifier.fillMaxWidth(),
                )
            }
        }
    }
}
