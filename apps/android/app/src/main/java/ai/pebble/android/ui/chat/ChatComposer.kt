package ai.pebble.android.ui.chat

import android.content.Context
import android.graphics.BitmapFactory
import android.net.Uri
import android.provider.OpenableColumns
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxScope
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import ai.pebble.android.data.ContextFillLevel
import ai.pebble.android.data.computeContextFillState
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.foundation.content.ReceiveContentListener
import androidx.compose.foundation.content.TransferableContent
import androidx.compose.foundation.content.contentReceiver
import androidx.compose.foundation.Canvas
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.FilledIconButton
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.IconButtonDefaults
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.MentionCandidate
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.PendingAttachment
import ai.pebble.android.data.SlashCommandItem
import ai.pebble.android.data.resolveEffectiveBotModel
import ai.pebble.android.data.splitCompactModelDisplay
import ai.pebble.android.ui.theme.BotAccent
import ai.pebble.android.ui.theme.HarnessIcon
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.TagPill
import ai.pebble.android.ui.theme.bottomFadeScrim

@OptIn(androidx.compose.foundation.ExperimentalFoundationApi::class)
@Composable
internal fun BoxScope.ChatComposer(
    store: PebbleStore,
    botId: String,
    bot: BotStatus?,
    botName: String,
    pal: BotAccent,
    compact: Boolean,
    inDesktopSidebar: Boolean,
    input: String,
    sending: Boolean,
    showStop: Boolean,
    slashQuery: String?,
    filteredCommands: List<SlashCommandItem>,
    activeMentionRange: Pair<IntRange, String>?,
    mentions: List<MentionCandidate>,
    pendingAttachments: List<PendingAttachment>,
    onInputChange: (String) -> Unit,
    onUpdateInput: (String) -> Unit,
    onDismissAutocomplete: () -> Unit,
    onRemoveAttachment: (String) -> Unit,
    onPickPhotos: () -> Unit,
    onPickFiles: () -> Unit,
    onInterrupt: () -> Unit,
    onSubmit: () -> Unit,
    @Suppress("UNUSED_PARAMETER") onError: (String) -> Unit,
    topDock: (@Composable () -> Unit)? = null,
    placeholderOverride: String? = null,
    openSettingsTrigger: Int = 0,
    onCustomUpdateRuntime: (suspend (Map<String, Any?>) -> Unit)? = null,
    onPasteUri: ((Uri) -> Unit)? = null,
) {
    val p = LocalPalette.current
    var attachMenuOpen by remember(botId) { mutableStateOf(false) }
    var chatSettingsOpen by remember(botId) { mutableStateOf(false) }

    LaunchedEffect(openSettingsTrigger) {
        if (openSettingsTrigger > 0) {
            chatSettingsOpen = true
        }
    }

    val showSlashAC = slashQuery != null && filteredCommands.isNotEmpty()
    val showMentionAC = activeMentionRange != null && mentions.isNotEmpty()
    val hasContent = input.trim().isNotEmpty() || pendingAttachments.isNotEmpty()
    val hasUploading = pendingAttachments.any { it.uploading }

    val effectiveHarness = bot?.harness.orEmpty().trim()
        .ifEmpty { store.settings?.defaultHarness.orEmpty().trim() }
    val activePermMode = store.clampPermissionMode(bot?.permissionMode, effectiveHarness)
    val rawEffectiveModel = resolveEffectiveBotModel(bot, store.settings)
    val fallbackModelLabel = store.harnessInfo(bot?.harness)?.title?.takeIf { it.isNotBlank() }
        ?: bot?.harness?.trim()?.takeIf { it.isNotEmpty() }
        ?: store.t("defaultModelLabel")
    val activeCatalog = store.models[effectiveHarness]
    val activeModelNames = store.modelNames[effectiveHarness]
    val compactDisplay = splitCompactModelDisplay(
        rawEffectiveModel,
        activeCatalog,
        fallbackModelLabel,
        activeModelNames,
    )

    LaunchedEffect(effectiveHarness, rawEffectiveModel, store.isConnected, store.modelsGeneration) {
        if (effectiveHarness.isNotEmpty() &&
            store.isConnected &&
            rawEffectiveModel.isNotEmpty() &&
            store.models[effectiveHarness].isNullOrEmpty()
        ) {
            runCatching { store.loadModels(effectiveHarness) }
        }
    }

    if (chatSettingsOpen) {
        ChatSettingsSheet(
            store = store,
            botId = bot?.id ?: botId,
            bot = bot,
            pal = pal,
            onDismiss = { chatSettingsOpen = false },
            onCustomSave = onCustomUpdateRuntime,
        )
    }

    Column(
        modifier = Modifier
            .align(Alignment.BottomCenter)
            .fillMaxWidth()
            .then(
                if (inDesktopSidebar) {
                    Modifier.background(p.card)
                } else {
                    Modifier.bottomFadeScrim(p.page, fadeHeight = 32.dp)
                },
            ),
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        if (inDesktopSidebar) {
            HorizontalDivider(thickness = 0.5.dp, color = p.s2)
        }
        Column(
            modifier = Modifier
                .widthIn(max = 840.dp)
                .fillMaxWidth()
                .padding(
                    start = if (inDesktopSidebar) 12.dp else if (compact) 10.dp else 14.dp,
                    end = if (inDesktopSidebar) 12.dp else if (compact) 10.dp else 14.dp,
                    top = if (inDesktopSidebar) 10.dp else 24.dp,
                    bottom = if (inDesktopSidebar) 10.dp else 8.dp,
                ),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            topDock?.invoke()

            if (showSlashAC || showMentionAC) {
                Surface(
                    color = p.card,
                    shape = RoundedCornerShape(16.dp),
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(max = 220.dp)
                        .shadow(10.dp, RoundedCornerShape(16.dp)),
                ) {
                    LazyColumn(contentPadding = PaddingValues(6.dp)) {
                        if (showSlashAC) {
                            itemsIndexed(filteredCommands.take(12), key = { _, c -> c.id }) { _, cmd ->
                                Row(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .clip(RoundedCornerShape(10.dp))
                                        .clickable {
                                            val immediate = setOf("status", "bots", "reset", "compact", "clear", "cost", "context")
                                            onDismissAutocomplete()
                                            onUpdateInput(
                                                if (cmd.name in immediate && cmd.argumentHint.isNullOrEmpty()) {
                                                    "/${cmd.name}"
                                                } else {
                                                    "/${cmd.name} "
                                                },
                                            )
                                        }
                                        .padding(horizontal = 12.dp, vertical = 8.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                                ) {
                                    Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                        val hint = cmd.argumentHint?.takeIf { it.isNotEmpty() }?.let { " $it" }.orEmpty()
                                        Text(
                                            text = "/${cmd.name}$hint",
                                            fontFamily = MonoFont,
                                            fontSize = PebbleFont.body,
                                            fontWeight = FontWeight.Medium,
                                            color = p.text,
                                        )
                                        if (!cmd.description.isNullOrEmpty()) {
                                            Text(cmd.description, color = p.mute, fontSize = PebbleFont.caption, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                        }
                                    }
                                    TagPill(
                                        text = when (cmd.source) {
                                            "hub" -> store.t("cmdSourceHub")
                                            "skill" -> store.t("cmdSourceSkill")
                                            "workflow" -> store.t("cmdSourceWorkflow")
                                            else -> store.t("cmdSourceHarness")
                                        },
                                        bg = p.s1,
                                        fg = p.text2,
                                    )
                                }
                            }
                        } else if (activeMentionRange != null) {
                            val range = activeMentionRange.first
                            itemsIndexed(mentions.take(12), key = { _, m -> m.id }) { _, item ->
                                Row(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .clip(RoundedCornerShape(10.dp))
                                        .clickable {
                                            onDismissAutocomplete()
                                            val before = input.substring(0, range.first)
                                            onUpdateInput("$before@${item.value} ")
                                        }
                                        .padding(horizontal = 12.dp, vertical = 8.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                                ) {
                                    Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                        Text(
                                            text = if (item.kind == "file") item.value else "@${item.value}",
                                            fontFamily = MonoFont,
                                            fontSize = PebbleFont.body,
                                            fontWeight = FontWeight.Medium,
                                            color = p.text,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                        if (!item.description.isNullOrEmpty() && item.description != item.value) {
                                            Text(item.description, color = p.mute, fontSize = PebbleFont.caption, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                        }
                                    }
                                    TagPill(
                                        text = when (item.kind) {
                                            "bot" -> store.t("mentionBot")
                                            "agent" -> store.t("mentionAgent")
                                            else -> store.t("mentionFile")
                                        },
                                        bg = p.s1,
                                        fg = p.text2,
                                    )
                                }
                            }
                        }
                    }
                }
            }

            if (pendingAttachments.isNotEmpty()) {
                val imageIds = pendingAttachments.filter { it.isImage }.map { it.id }
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .horizontalScroll(rememberScrollState()),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    pendingAttachments.forEach { att ->
                        val imgIdx = if (att.isImage) imageIds.indexOf(att.id) + 1 else 0
                        Box(modifier = Modifier.padding(top = 6.dp, end = 6.dp)) {
                            val borderColor = if (att.error != null) p.danger else p.s2
                            if (att.isImage && att.previewBytes != null) {
                                val bmp = remember(att.id) {
                                    BitmapFactory.decodeByteArray(att.previewBytes, 0, att.previewBytes.size)
                                }
                                if (bmp != null) {
                                    Box(
                                        modifier = Modifier
                                            .size(54.dp)
                                            .clip(RoundedCornerShape(10.dp))
                                            .border(1.dp, borderColor, RoundedCornerShape(10.dp)),
                                    ) {
                                        Image(
                                            bitmap = bmp.asImageBitmap(),
                                            contentDescription = att.name,
                                            contentScale = ContentScale.Crop,
                                            modifier = Modifier.size(54.dp),
                                        )
                                        if (imgIdx > 0) {
                                            Box(
                                                modifier = Modifier
                                                    .align(Alignment.BottomStart)
                                                    .padding(3.dp)
                                                    .clip(RoundedCornerShape(5.dp))
                                                    .background(Color.Black.copy(alpha = 0.64f))
                                                    .padding(horizontal = 4.dp, vertical = 1.dp),
                                            ) {
                                                Text(
                                                    text = "#$imgIdx",
                                                    color = Color.White,
                                                    fontSize = PebbleFont.caption,
                                                    fontWeight = FontWeight.SemiBold,
                                                )
                                            }
                                        }
                                    }
                                }
                            } else {
                                Row(
                                    modifier = Modifier
                                        .widthIn(max = 180.dp)
                                        .clip(RoundedCornerShape(12.dp))
                                        .background(p.card)
                                        .border(1.dp, borderColor, RoundedCornerShape(12.dp))
                                        .padding(horizontal = 10.dp, vertical = 8.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                                ) {
                                    Icon(painterResource(PebbleIcons.Description), contentDescription = null, tint = p.text2, modifier = Modifier.size(15.dp))
                                    Text(att.name, color = p.text, fontSize = PebbleFont.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f, fill = false))
                                    if (att.uploading) {
                                        CircularProgressIndicator(modifier = Modifier.size(12.dp), strokeWidth = 1.5.dp, color = p.accent)
                                    }
                                }
                            }
                            Box(
                                modifier = Modifier
                                    .align(Alignment.TopEnd)
                                    .size(18.dp)
                                    .clip(CircleShape)
                                    .background(p.text)
                                    .clickable { onRemoveAttachment(att.id) },
                                contentAlignment = Alignment.Center,
                            ) {
                                Icon(painterResource(PebbleIcons.Close), contentDescription = null, tint = p.card, modifier = Modifier.size(12.dp))
                            }
                        }
                    }
                }
            }

            // Unified 2-Row Floating Composer Card
            val floatBg = if (inDesktopSidebar) p.s1 else if (p.dark) p.card else Color.White
            Surface(
                color = floatBg,
                shape = PebbleDimens.composerShape,
                shadowElevation = if (inDesktopSidebar) 0.dp else 3.dp,
                modifier = Modifier
                    .fillMaxWidth()
                    .border(0.5.dp, p.s2, PebbleDimens.composerShape),
            ) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(start = 14.dp, end = 8.dp, top = 10.dp, bottom = 6.dp),
                    verticalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    // Row 1: Full-width multi-line input
                    val inputFocus = remember { FocusRequester() }
                    val pasteResolver = LocalContext.current.contentResolver
                    Box(
                        modifier = Modifier
                            .fillMaxWidth()
                            .heightIn(min = 48.dp)
                            .padding(end = 6.dp)
                            .contentReceiver(
                                rememberUpdatedState(
                                    ReceiveContentListener { transfer ->
                                        if (onPasteUri == null) return@ReceiveContentListener transfer
                                        val clip = transfer.clipEntry.clipData ?: return@ReceiveContentListener transfer
                                        var handledUri = false
                                        var plainText = false
                                        for (i in 0 until clip.itemCount) {
                                            val item = clip.getItemAt(i)
                                            val uri = item.uri
                                            if (uri != null) {
                                                val mime = runCatching { pasteResolver.getType(uri) }.getOrNull()
                                                val isImage = mime?.startsWith("image/") == true
                                                if (isImage || item.text == null) {
                                                    onPasteUri(uri)
                                                    handledUri = true
                                                }
                                            } else if (item.text != null) {
                                                plainText = true
                                            }
                                        }
                                        if (handledUri && !plainText) null else transfer
                                    },
                                ).value,
                            ),
                        contentAlignment = Alignment.CenterStart,
                    ) {
                        if (input.isEmpty()) {
                            Text(
                                text = placeholderOverride ?: store.t("msgBotPh", mapOf("name" to botName)),
                                color = p.mute,
                                fontSize = PebbleFont.body,
                                lineHeight = PebbleFont.body * 1.45f,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                        BasicTextField(
                            value = input,
                            onValueChange = { onInputChange(it) },
                            textStyle = TextStyle(
                                color = p.text,
                                fontSize = PebbleFont.body,
                                lineHeight = PebbleFont.body * 1.45f,
                            ),
                            cursorBrush = SolidColor(pal.accent),
                            maxLines = 6,
                            modifier = Modifier
                                .fillMaxWidth()
                                .focusRequester(inputFocus)
                                .testTag("chat.composer.input"),
                        )
                    }

                    // Row 2: Bottom toolbar (+ attach | compact model trigger | send/stop)
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(4.dp),
                    ) {
                        Box {
                            IconButton(
                                onClick = { attachMenuOpen = true },
                                modifier = Modifier.size(36.dp),
                            ) {
                                Icon(
                                    painter = painterResource(PebbleIcons.Add),
                                    contentDescription = store.t("attachFile"),
                                    tint = p.text2,
                                    modifier = Modifier.size(20.dp),
                                )
                            }
                            DropdownMenu(
                                expanded = attachMenuOpen,
                                onDismissRequest = { attachMenuOpen = false },
                                containerColor = p.card,
                            ) {
                                DropdownMenuItem(
                                    text = { Text(store.t("photoLibrary"), color = p.text, fontSize = PebbleFont.body) },
                                    leadingIcon = { Icon(painterResource(PebbleIcons.PhotoLibrary), contentDescription = null, tint = p.text2) },
                                    onClick = {
                                        attachMenuOpen = false
                                        onPickPhotos()
                                    },
                                )
                                DropdownMenuItem(
                                    text = { Text(store.t("chooseFile"), color = p.text, fontSize = PebbleFont.body) },
                                    leadingIcon = { Icon(painterResource(PebbleIcons.Description), contentDescription = null, tint = p.text2) },
                                    onClick = {
                                        attachMenuOpen = false
                                        onPickFiles()
                                    },
                                )
                            }
                        }

                        ComposerContextRing(
                            store = store,
                            botId = botId,
                            bot = bot,
                            inDesktopSidebar = inDesktopSidebar,
                        )

                        Box(
                            modifier = Modifier.weight(1f),
                            contentAlignment = Alignment.CenterEnd,
                        ) {
                            TextButton(
                                onClick = { chatSettingsOpen = true },
                                contentPadding = PaddingValues(horizontal = 8.dp, vertical = 4.dp),
                                colors = ButtonDefaults.textButtonColors(contentColor = p.text),
                                modifier = Modifier
                                    .heightIn(min = 34.dp)
                                    .testTag("chat.composer.modelTrigger"),
                            ) {
                                if (effectiveHarness.isNotEmpty()) {
                                    HarnessIcon(
                                        id = effectiveHarness,
                                        size = 16.dp,
                                        modifier = Modifier.padding(end = 6.dp),
                                    )
                                }
                                Text(
                                    text = compactDisplay.label,
                                    color = p.text,
                                    fontSize = PebbleFont.secondary,
                                    fontWeight = FontWeight.Medium,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                    modifier = Modifier.weight(1f, fill = false),
                                )
                                if (compactDisplay.thinkingLevel != null) {
                                    Text(
                                        text = store.t("thinkingLevel_${compactDisplay.thinkingLevel}"),
                                        color = p.mute,
                                        fontSize = PebbleFont.caption,
                                        fontWeight = FontWeight.Medium,
                                        maxLines = 1,
                                        modifier = Modifier.padding(start = 6.dp),
                                    )
                                }
                                if (activePermMode == "plan") {
                                    Surface(
                                        color = p.lilac,
                                        shape = CircleShape,
                                        modifier = Modifier.padding(start = 6.dp),
                                    ) {
                                        Text(
                                            text = store.t("permMode_plan"),
                                            color = p.lilacInk,
                                            fontSize = PebbleFont.caption,
                                            fontWeight = FontWeight.Medium,
                                            maxLines = 1,
                                            modifier = Modifier.padding(horizontal = 6.dp, vertical = 1.dp),
                                        )
                                    }
                                }
                                Icon(
                                    painter = painterResource(PebbleIcons.ExpandMore),
                                    contentDescription = store.t("chatSettings"),
                                    tint = p.mute,
                                    modifier = Modifier
                                        .padding(start = 2.dp)
                                        .size(16.dp),
                                )
                            }
                        }

                        val sendEnabled = showStop || (hasContent && !hasUploading && !sending)
                        val btnBg = when {
                            showStop -> p.danger
                            sendEnabled -> pal.accent
                            else -> p.s2
                        }
                        val btnFg = when {
                            showStop -> Color.White
                            sendEnabled -> pal.onAccent
                            else -> p.mute
                        }
                        FilledIconButton(
                            onClick = { if (showStop) onInterrupt() else onSubmit() },
                            enabled = sendEnabled,
                            shape = CircleShape,
                            colors = IconButtonDefaults.filledIconButtonColors(
                                containerColor = btnBg,
                                contentColor = btnFg,
                                disabledContainerColor = btnBg,
                                disabledContentColor = btnFg,
                            ),
                            modifier = Modifier
                                .size(36.dp)
                                .testTag("chat.composer.send"),
                        ) {
                            Icon(
                                painter = painterResource(if (showStop) PebbleIcons.Stop else PebbleIcons.ArrowUpward),
                                contentDescription = store.t(if (showStop) "stopOutput" else "sendMsg"),
                                modifier = Modifier.size(if (showStop) 16.dp else 20.dp),
                            )
                        }
                    }
                }
            }
        }
    }
}

@Composable
internal fun ComposerContextRing(
    store: PebbleStore,
    botId: String,
    bot: BotStatus?,
    inDesktopSidebar: Boolean,
) {
    if (inDesktopSidebar) return
    val p = LocalPalette.current
    val fill = remember(bot?.session, bot?.sessionContext, store.settings) {
        computeContextFillState(
            session = bot?.session,
            fallbackWindowTokens = store.effectiveContextWindowTokensFor(botId, bot?.sessionContext),
        )
    } ?: return
    var menuOpen by remember(botId) { mutableStateOf(false) }

    val ringColor = when (fill.level) {
        ContextFillLevel.HIGH -> p.danger
        ContextFillLevel.WARN -> p.busy
        ContextFillLevel.NORMAL -> p.text2
    }
    val ratio = if (fill.fillRatio > 0f) fill.fillRatio.coerceAtLeast(0.04f) else 0f

    Box {
        IconButton(
            onClick = { menuOpen = true },
            modifier = Modifier
                .size(34.dp)
                .testTag("chat.composer.contextRing"),
        ) {
            Canvas(modifier = Modifier.size(20.dp)) {
                val stroke = Stroke(width = 2.dp.toPx(), cap = StrokeCap.Round)
                val radius = (size.minDimension - stroke.width) / 2f
                val arcSize = radius * 2f
                drawArc(
                    color = p.s2,
                    startAngle = -90f,
                    sweepAngle = 360f,
                    useCenter = false,
                    topLeft = Offset((size.width - arcSize) / 2f, (size.height - arcSize) / 2f),
                    size = androidx.compose.ui.geometry.Size(arcSize, arcSize),
                    style = stroke,
                )
                if (ratio > 0f) {
                    drawArc(
                        color = ringColor,
                        startAngle = -90f,
                        sweepAngle = 360f * ratio,
                        useCenter = false,
                        topLeft = Offset((size.width - arcSize) / 2f, (size.height - arcSize) / 2f),
                        size = androidx.compose.ui.geometry.Size(arcSize, arcSize),
                        style = stroke,
                    )
                }
            }
        }
        DropdownMenu(
            expanded = menuOpen,
            onDismissRequest = { menuOpen = false },
            containerColor = p.card,
        ) {
            Column(
                modifier = Modifier.padding(horizontal = 14.dp, vertical = 10.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(
                    text = store.t("ctxUsageLabel"),
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                )
                Text(
                    text = formatContextFillText(fill),
                    color = p.text,
                    fontSize = PebbleFont.secondary,
                    fontWeight = FontWeight.Medium,
                )
                ContextFillBar(fill = fill)
                val thermal = if (store.showContextStatsInChatFor(botId, bot?.sessionContext)) {
                    rememberContextThermal(
                        session = bot?.session,
                        fallbackTtlSec = store.effectiveFallbackTtlSecFor(botId, bot?.sessionContext),
                    )
                } else {
                    null
                }
                if (thermal != null) {
                    Text(
                        text = formatThermalPillLabel(store, thermal),
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                    )
                }
            }
        }
    }
}

internal data class PickedPayload(val name: String, val mime: String, val isImage: Boolean, val bytes: ByteArray)

internal fun readUriPayload(context: Context, uri: Uri, forceImage: Boolean): PickedPayload? {
    val resolver = context.contentResolver
    val mime = resolver.getType(uri) ?: if (forceImage) "image/jpeg" else "application/octet-stream"
    var name = ""
    runCatching {
        resolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use { c ->
            if (c.moveToFirst()) {
                val idx = c.getColumnIndex(OpenableColumns.DISPLAY_NAME)
                if (idx >= 0) name = c.getString(idx).orEmpty()
            }
        }
    }
    if (name.isBlank()) {
        name = if (forceImage) "photo_${System.currentTimeMillis()}.jpg" else "file_${System.currentTimeMillis()}"
    }
    val bytes = resolver.openInputStream(uri)?.use { it.readBytes() } ?: return null
    val isImg = forceImage || mime.startsWith("image/")
    return PickedPayload(name = name, mime = mime, isImage = isImg, bytes = bytes)
}
