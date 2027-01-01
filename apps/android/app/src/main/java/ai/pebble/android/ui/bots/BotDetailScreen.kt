package ai.pebble.android.ui.bots
import android.graphics.BitmapFactory; import android.util.Base64; import androidx.compose.animation.AnimatedVisibility; import androidx.compose.foundation.Image; import androidx.compose.foundation.background; import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement; import androidx.compose.foundation.layout.Box; import androidx.compose.foundation.layout.Column; import androidx.compose.foundation.layout.PaddingValues; import androidx.compose.foundation.layout.Row; import androidx.compose.foundation.layout.Spacer; import androidx.compose.foundation.layout.WindowInsets; import androidx.compose.foundation.layout.aspectRatio; import androidx.compose.foundation.layout.consumeWindowInsets; import androidx.compose.foundation.layout.fillMaxSize; import androidx.compose.foundation.layout.fillMaxWidth; import androidx.compose.foundation.layout.height; import androidx.compose.foundation.layout.imePadding; import androidx.compose.foundation.layout.navigationBarsPadding; import androidx.compose.foundation.layout.padding; import androidx.compose.foundation.layout.size; import androidx.compose.foundation.layout.widthIn; import androidx.compose.foundation.rememberScrollState; import androidx.compose.foundation.shape.CircleShape; import androidx.compose.foundation.shape.RoundedCornerShape; import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.selection.SelectionContainer; import androidx.compose.foundation.verticalScroll; import androidx.compose.material3.Button; import androidx.compose.material3.ButtonDefaults; import androidx.compose.material3.CircularProgressIndicator; import androidx.compose.material3.DropdownMenu; import androidx.compose.material3.DropdownMenuItem; import androidx.compose.material3.ExperimentalMaterial3Api; import androidx.compose.material3.HorizontalDivider; import androidx.compose.material3.Icon; import androidx.compose.material3.IconButton; import androidx.compose.material3.ModalBottomSheet; import androidx.compose.material3.OutlinedButton; import androidx.compose.material3.OutlinedTextField; import androidx.compose.material3.Scaffold
import androidx.compose.material3.SegmentedButton; import androidx.compose.material3.SegmentedButtonDefaults; import androidx.compose.material3.SingleChoiceSegmentedButtonRow; import androidx.compose.material3.Switch; import androidx.compose.material3.Text; import androidx.compose.material3.TextButton; import androidx.compose.material3.TopAppBar; import androidx.compose.material3.TopAppBarDefaults; import androidx.compose.material3.rememberModalBottomSheetState; import androidx.compose.runtime.Composable; import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect; import androidx.compose.runtime.getValue; import androidx.compose.runtime.key; import androidx.compose.runtime.mutableIntStateOf; import androidx.compose.runtime.mutableStateMapOf; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.remember; import androidx.compose.runtime.rememberCoroutineScope; import androidx.compose.runtime.setValue; import androidx.lifecycle.Lifecycle; import androidx.lifecycle.LifecycleEventObserver; import androidx.lifecycle.compose.LocalLifecycleOwner; import androidx.compose.ui.input.nestedscroll.nestedScroll; import ai.pebble.android.ui.theme.pebbleTopAppBarColors; import androidx.compose.ui.Alignment; import androidx.compose.ui.Modifier; import androidx.compose.ui.draw.clip; import androidx.compose.ui.graphics.Color; import androidx.compose.ui.graphics.ImageBitmap; import androidx.compose.ui.graphics.asImageBitmap; import androidx.compose.ui.layout.ContentScale; import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.TextStyle; import androidx.compose.ui.text.font.FontWeight; import androidx.compose.ui.text.input.KeyboardType; import androidx.compose.ui.text.input.PasswordVisualTransformation; import androidx.compose.ui.text.style.TextAlign; import androidx.compose.ui.text.style.TextOverflow; import androidx.compose.ui.unit.dp; import ai.pebble.android.data.BotStatus; import ai.pebble.android.data.BotTask; import ai.pebble.android.data.BotUpdate; import ai.pebble.android.data.HubException; import ai.pebble.android.data.MemoryItem; import ai.pebble.android.data.MemoryList; import ai.pebble.android.data.PebbleStore; import ai.pebble.android.data.PinnedArtifact; import ai.pebble.android.data.RoutineItem; import ai.pebble.android.data.computeContextFillState; import ai.pebble.android.data.errText; import ai.pebble.android.data.formatShortTime; import ai.pebble.android.data.resolveDefaultModel; import ai.pebble.android.ui.settings.localizedMemoryKind; import ai.pebble.android.ui.settings.settingsHarnessList; import ai.pebble.android.ui.chat.BotTasksBlock; import ai.pebble.android.ui.chat.ContextUsageDetailBlock; import ai.pebble.android.ui.chat.rememberContextThermal; import ai.pebble.android.ui.desktop.DesktopStreamHub
import ai.pebble.android.ui.theme.BotAppearancePicker; import ai.pebble.android.ui.theme.PebbleFont; import ai.pebble.android.ui.theme.BotAvatar; import ai.pebble.android.ui.theme.CardDivider; import ai.pebble.android.ui.theme.ConfirmAlertDialog; import ai.pebble.android.ui.theme.ConfirmItem; import ai.pebble.android.ui.theme.LocalIsLifecycleStarted; import ai.pebble.android.ui.theme.LocalPalette; import ai.pebble.android.ui.theme.MonoFont; import ai.pebble.android.ui.theme.PebbleDimens; import ai.pebble.android.ui.theme.SectionCard; import ai.pebble.android.ui.theme.SectionHeader; import ai.pebble.android.ui.theme.StatusTextBanner; import ai.pebble.android.ui.theme.WorkspacePanelMetrics; import ai.pebble.android.ui.theme.copyToClipboard; import ai.pebble.android.ui.theme.pebbleFieldColors; import kotlinx.coroutines.Dispatchers; import kotlinx.coroutines.delay; import kotlinx.coroutines.isActive; import kotlinx.coroutines.launch; import kotlinx.coroutines.withContext; import java.util.Locale; import androidx.compose.ui.res.painterResource; import androidx.compose.ui.semantics.Role; import androidx.compose.ui.semantics.contentDescription; import androidx.compose.ui.semantics.role; import androidx.compose.ui.semantics.semantics; import ai.pebble.android.ui.theme.PebbleIcons
@OptIn(ExperimentalMaterial3Api::class) @Composable
fun BotDetailScreen(store: PebbleStore, botId: String, desktopStream: DesktopStreamHub = remember { DesktopStreamHub() }, showClose: Boolean = true, inSheet: Boolean = false, onClose: () -> Unit, onOpenBotInfo: () -> Unit = {}, onOpenDesktop: (String) -> Unit, onOpenAllScreens: (() -> Unit)? = null, onOpenTask: (BotTask) -> Unit, onOpenFile: (String, String) -> Unit = { _, _ -> }) {
    val p = LocalPalette.current; var err by remember(botId) { mutableStateOf("") }; var previewBitmap by remember(botId) { mutableStateOf<ImageBitmap?>(null) }; var previewState by remember(botId) { mutableStateOf("idle") }; var previewFrameError by remember(botId) { mutableStateOf("") }; var previewRefreshSeq by remember(botId) { mutableIntStateOf(0) }; var previewFetching by remember(botId) { mutableStateOf(false) }; var selectedPreviewTarget by remember(botId) { mutableStateOf<String?>(null) }; var targetMenuOpen by remember(botId) { mutableStateOf(false) }; val viewerClientId = remember { "android-side-${java.util.UUID.randomUUID().toString().take(8)}" }; var editingRoutine by remember(botId) { mutableStateOf<RoutineItem?>(null) }; var creatingRoutine by remember(botId) { mutableStateOf(false) }
    LaunchedEffect(botId, store.isConnected) { if (!store.isConnected) return@LaunchedEffect; runCatching { store.refreshDesktopTargets() }; runCatching { store.fetchPinnedArtifacts(botId) }; runCatching { store.fetchBotTasks(botId) }; runCatching { store.fetchRoutines(botId) } }
    if (creatingRoutine || editingRoutine != null) {
        ModalBottomSheet(onDismissRequest = { creatingRoutine = false; editingRoutine = null }, sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true), containerColor = p.page) { RoutineEditorSheet(store = store, botId = botId, routine = editingRoutine, onDismiss = { creatingRoutine = false; editingRoutine = null }) }
    }
    val previewTarget = selectedPreviewTarget?.takeIf { it.isNotEmpty() } ?: store.takeovers.firstOrNull { it.botId == botId }?.target?.takeIf { it.isNotEmpty() } ?: store.bots.firstOrNull { it.id == botId }?.desktopTarget?.takeIf { it.isNotEmpty() } ?: store.activeDesktopTarget.target.takeIf { it.isNotEmpty() } ?: "local"; val previewBadgeLabel = store.desktopTargets.firstOrNull { it.id == previewTarget }?.name?.takeIf { it.isNotEmpty() } ?: previewTarget
    val lifecycleOwner = LocalLifecycleOwner.current
    var isLifecycleResumed by remember(lifecycleOwner) { mutableStateOf(lifecycleOwner.lifecycle.currentState.isAtLeast(Lifecycle.State.RESUMED)) }
    DisposableEffect(lifecycleOwner) {
        val obs = LifecycleEventObserver { _, _ -> isLifecycleResumed = lifecycleOwner.lifecycle.currentState.isAtLeast(Lifecycle.State.RESUMED) }
        lifecycleOwner.lifecycle.addObserver(obs)
        onDispose { lifecycleOwner.lifecycle.removeObserver(obs) }
    }
    val isPreviewActive = store.isConnected && LocalIsLifecycleStarted.current && isLifecycleResumed
    LaunchedEffect(botId, previewTarget, previewBadgeLabel, isPreviewActive) {
        if (!isPreviewActive) {
            store.reportViewerFocus(clientId = viewerClientId, clear = true)
            return@LaunchedEffect
        }
        while (isActive) {
            store.reportViewerFocus(clientId = viewerClientId, botId = botId, mode = "single", target = previewTarget, name = previewBadgeLabel)
            delay(45_000L)
        }
    }
    DisposableEffect(Unit) { onDispose { store.scope.launch { store.reportViewerFocus(clientId = viewerClientId, clear = true) } } }
    LaunchedEffect(previewTarget) {
        previewBitmap = desktopStream.cachedFallback(previewTarget)?.first
        previewState = if (previewBitmap != null) "ready" else "idle"
        previewFrameError = ""
    }
    LaunchedEffect(botId, previewTarget, isPreviewActive, previewRefreshSeq) {
        if (!isPreviewActive) return@LaunchedEffect
        previewFetching = true
        try {
            runCatching {
                val fr = store.fetchDesktopFrame(previewTarget, maxDim = 640, quality = 62)
                withContext(Dispatchers.IO) {
                    if (fr.jpegBase64.isEmpty()) return@withContext null
                    val raw = Base64.decode(fr.jpegBase64, Base64.DEFAULT)
                    BitmapFactory.decodeByteArray(raw, 0, raw.size)?.asImageBitmap()
                }
            }.onSuccess { bmp ->
                if (!isActive || !isPreviewActive) return@onSuccess
                if (bmp != null) {
                    previewBitmap = bmp
                    previewState = "ready"
                    previewFrameError = ""
                } else if (previewBitmap == null) {
                    previewState = "offline"
                    previewFrameError = store.t("deskTargetOffline")
                }
            }.onFailure { failure ->
                if (!isActive) return@onFailure
                val code = (failure as? HubException)?.code?.trim()?.lowercase().orEmpty()
                when (code) {
                    "screen_locked" -> {
                        previewBitmap = null
                        previewState = "locked"
                        previewFrameError = store.t("deskScreenLocked")
                    }
                    "display_asleep" -> {
                        previewBitmap = null
                        previewState = "asleep"
                        previewFrameError = store.t("deskDisplayAsleep")
                    }
                    "screen_recording_denied" -> {
                        previewBitmap = null
                        previewState = "permission_denied"
                        previewFrameError = store.t("deskScreenRecordingDenied")
                    }
                    "target_offline" -> {
                        previewBitmap = null
                        previewState = "offline"
                        previewFrameError = store.t("deskTargetOffline")
                    }
                    else -> {
                        if (previewBitmap == null) {
                            previewState = "offline"
                            previewFrameError = errText(failure, store.t("connFailed"))
                        }
                    }
                }
            }
        } finally {
            previewFetching = false
        }
    }
    val scrollBehavior = TopAppBarDefaults.pinnedScrollBehavior()
    Scaffold(
        modifier = Modifier.nestedScroll(scrollBehavior.nestedScrollConnection),
        containerColor = p.page,
        topBar = {
            TopAppBar(
                scrollBehavior = scrollBehavior,
                windowInsets = if (inSheet) WindowInsets(0) else TopAppBarDefaults.windowInsets,
                colors = pebbleTopAppBarColors(containerColor = p.page, scrolledContainerColor = p.card),
                navigationIcon = {
                    if (showClose) {
                        IconButton(onClick = onClose) { Icon(painterResource(PebbleIcons.Close), contentDescription = store.t("close"), tint = p.text) }
                    }
                },
                title = { Text(store.t("rightPanelTitle"), fontSize = PebbleFont.title, fontWeight = FontWeight.Bold) },
            )
        },
    ) { innerPadding -> Column(modifier = Modifier .fillMaxSize() .padding(innerPadding) .consumeWindowInsets(innerPadding) .imePadding() .verticalScroll(rememberScrollState()) .padding(horizontal = WorkspacePanelMetrics.outerHorizontalPadding, vertical = 8.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) { Unit;
            if (err.isNotEmpty()) { SectionCard { Box(modifier = Modifier.padding(horizontal = WorkspacePanelMetrics.cardHorizontalPadding, vertical = WorkspacePanelMetrics.cardVerticalPadding)) { StatusTextBanner(text = err, error = true) } } }
            val detailBotIndex = store.bots.indexOfFirst { it.id == botId }
            val detailBot = if (detailBotIndex >= 0) store.bots[detailBotIndex] else null
            if (detailBot != null) {
                SectionCard {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clickable { onOpenBotInfo() }
                            .padding(horizontal = WorkspacePanelMetrics.cardHorizontalPadding, vertical = WorkspacePanelMetrics.cardVerticalPadding),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        BotAvatar(id = detailBot.id, size = 40.dp, index = detailBotIndex, avatar = detailBot.avatar, color = detailBot.color)
                        Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Text(text = detailBot.displayName, color = p.text, fontSize = PebbleFont.cardTitle, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis)
                            Text(
                                text = listOfNotNull(detailBot.harness?.takeIf { it.isNotBlank() }, detailBot.model?.takeIf { it.isNotBlank() }).joinToString(" · ").ifEmpty { "@${detailBot.id}" },
                                color = p.text2,
                                fontSize = PebbleFont.caption,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                        Icon(painterResource(PebbleIcons.ChevronRight), contentDescription = store.t("botOpenFullInfo"), tint = p.mute, modifier = Modifier.size(18.dp))
                    }
                }
            }
            val detailFill = computeContextFillState(session = detailBot?.session, fallbackWindowTokens = store.effectiveContextWindowTokensFor(botId, detailBot?.sessionContext)); val detailThermal = if (store.showContextStatsInChatFor(botId, detailBot?.sessionContext)) { rememberContextThermal(session = detailBot?.session, fallbackTtlSec = store.effectiveFallbackTtlSecFor(botId, detailBot?.sessionContext)) } else { null }; if (detailFill != null) { SectionCard { ContextUsageDetailBlock(store = store, fill = detailFill, thermal = detailThermal, modifier = Modifier.padding(horizontal = WorkspacePanelMetrics.cardHorizontalPadding, vertical = WorkspacePanelMetrics.cardVerticalPadding)) } }
            if (store.isConnected) {
                val previewThumb = previewBitmap
                val displayPreviewErr = when (previewState) {
                    "locked" -> store.t("deskScreenLocked")
                    "asleep" -> store.t("deskDisplayAsleep")
                    "permission_denied" -> store.t("deskScreenRecordingDenied")
                    "frozen", "stopped" -> store.t("stageScreenFrozen")
                    "offline" -> previewFrameError.ifEmpty { store.t("deskTargetOffline") }
                    else -> previewFrameError
                }
                val previewPlaceholderIcon = when (previewState) {
                    "locked" -> PebbleIcons.VisibilityOff
                    "asleep", "frozen", "stopped" -> PebbleIcons.Pause
                    else -> PebbleIcons.DesktopWindows
                }
                val hasPreview = previewThumb != null &&
                    previewState != "locked" &&
                    previewState != "asleep" &&
                    previewState != "permission_denied" &&
                    previewState != "offline" &&
                    previewState != "frozen" &&
                    previewState != "stopped"
                val cardSurface = p.formCard; val cardBorder = if (p.dark) Color.White.copy(alpha = 0.12f) else Color.Black.copy(alpha = 0.08f); val previewRatio = 16f / 10f
                Box(
                    modifier = Modifier.fillMaxWidth().aspectRatio(previewRatio).clip(PebbleDimens.cardShape).background(if (hasPreview) Color.Black else cardSurface).border(0.5.dp, cardBorder, PebbleDimens.cardShape).semantics { contentDescription = store.t("remoteDesktop"); role = Role.Button }
                        .clickable { onOpenDesktop(previewTarget) },
                ) { Unit;
                    if (hasPreview) { Image(bitmap = previewThumb, contentDescription = null, contentScale = ContentScale.Fit, modifier = Modifier.fillMaxSize()) } else { Column(modifier = Modifier .align(Alignment.Center) .padding(16.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(6.dp)) { if (displayPreviewErr.isNotEmpty()) { Icon(painterResource(previewPlaceholderIcon), contentDescription = null, tint = p.mute, modifier = Modifier.size(40.dp)); Text(displayPreviewErr, color = p.mute, fontSize = PebbleFont.caption, textAlign = TextAlign.Center, maxLines = 2) } else { CircularProgressIndicator(modifier = Modifier.size(22.dp), strokeWidth = 2.dp, color = if (p.dark) Color.White else p.text) } } }
                    if (store.desktopTargets.size > 1) {
                        Box(modifier = Modifier .align(Alignment.BottomStart) .padding(8.dp)) { Unit;
                            Row(
                                modifier = Modifier.clip(CircleShape).background(Color.Black.copy(alpha = 0.60f))
                                    .clickable { targetMenuOpen = true }
                                    .padding(horizontal = 9.dp, vertical = 4.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(4.dp),
                            ) { Text(text = previewBadgeLabel, color = Color.White, fontSize = PebbleFont.caption, fontWeight = FontWeight.Medium, maxLines = 1, overflow = TextOverflow.Ellipsis); Icon(painter = painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = Color.White, modifier = Modifier.size(14.dp)) }
                            DropdownMenu(expanded = targetMenuOpen, onDismissRequest = { targetMenuOpen = false }, containerColor = p.card) { store.desktopTargets.forEach { tr -> DropdownMenuItem(text = { Text(tr.displayName, color = p.text, fontSize = PebbleFont.secondary) }, trailingIcon = { if (previewTarget == tr.id) { Icon(painterResource(PebbleIcons.Check), contentDescription = null, tint = p.text, modifier = Modifier.size(16.dp)) } }, onClick = { selectedPreviewTarget = tr.id; targetMenuOpen = false }) }; if (onOpenAllScreens != null) { HorizontalDivider(color = p.s2); DropdownMenuItem(text = { Text(store.t("stageAllScreens"), color = p.text, fontSize = PebbleFont.secondary) }, leadingIcon = { Icon(painterResource(PebbleIcons.Devices), contentDescription = null, tint = p.text2, modifier = Modifier.size(16.dp)) }, onClick = { targetMenuOpen = false; onOpenAllScreens() }) } }
                        }
                    } else if (previewTarget != "local") { Text(text = previewBadgeLabel, color = Color.White, fontSize = PebbleFont.caption, fontWeight = FontWeight.Medium, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier .align(Alignment.BottomStart) .padding(8.dp) .clip(CircleShape) .background(Color.Black.copy(alpha = 0.60f)) .padding(horizontal = 9.dp, vertical = 4.dp)) }
                    Row(modifier = Modifier .align(Alignment.TopEnd) .padding(4.dp), horizontalArrangement = Arrangement.spacedBy(2.dp), verticalAlignment = Alignment.CenterVertically) {
                        IconButton(onClick = { previewRefreshSeq += 1 }, enabled = !previewFetching) {
                            Box(modifier = Modifier .size(28.dp) .clip(CircleShape) .background(Color.Black.copy(alpha = 0.55f)) .border(0.75.dp, Color.White.copy(alpha = 0.22f), CircleShape), contentAlignment = Alignment.Center) { Icon(painterResource(PebbleIcons.Refresh), contentDescription = store.t("refresh"), tint = Color.White, modifier = Modifier.size(14.dp)) }
                        }
                        Box(modifier = Modifier .padding(end = 4.dp) .size(28.dp) .clip(CircleShape) .background(Color.Black.copy(alpha = 0.55f)) .border(0.75.dp, Color.White.copy(alpha = 0.22f), CircleShape), contentAlignment = Alignment.Center) { Icon(painterResource(PebbleIcons.OpenInFull), contentDescription = null, tint = Color.White, modifier = Modifier.size(14.dp)) }
                    }
                }
            }
            PinnedArtifactsBlock(store = store, botId = botId, onOpenFile = onOpenFile, onError = { err = it })
            RoutinesBlock(store = store, botId = botId, onCreate = { creatingRoutine = true }, onEdit = { editingRoutine = it }, onSelectTask = { taskId, title -> val existing = store.tasks[botId]?.firstOrNull { it.id == taskId }; onOpenTask(existing ?: BotTask(id = taskId, botId = botId, kind = "routine", title = title.orEmpty(), status = "completed")) }, onError = { err = it }); BotTasksBlock(store = store, botId = botId, onSelectTask = onOpenTask, onError = { err = it })
            Spacer(Modifier.height(16.dp))
        }
    }
}

private fun pinnedArtifactIconRes(art: PinnedArtifact): Int {
    val ext = art.path.substringAfterLast('.', "").lowercase(Locale.ROOT)
    val mt = art.mimeType?.lowercase(Locale.ROOT).orEmpty()
    return when {
        ext == "xlsx" || ext == "csv" || ext == "tsv" || "spreadsheetml" in mt -> PebbleIcons.FormatListBulleted
        ext == "html" || ext == "htm" || "text/html" in mt -> PebbleIcons.Code
        ext in setOf("png", "jpg", "jpeg", "gif", "webp", "svg") || mt.startsWith("image/") -> PebbleIcons.Image
        else -> PebbleIcons.Description
    }
}

@Composable
private fun PinnedArtifactsBlock(
    store: PebbleStore,
    botId: String,
    onOpenFile: (String, String) -> Unit,
    onError: (String) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val items = store.pinnedArtifacts[botId].orEmpty()
    SectionHeader(
        title = store.t("pinnedArtifacts"),
        trailing = if (items.isNotEmpty()) {
            {
                Text(
                    text = "${items.size}",
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                    fontFamily = MonoFont,
                )
            }
        } else {
            null
        },
    )
    SectionCard {
        if (items.isEmpty()) {
            Box(modifier = Modifier.fillMaxWidth().padding(horizontal = WorkspacePanelMetrics.cardHorizontalPadding, vertical = WorkspacePanelMetrics.cardVerticalPadding)) {
                Text(store.t("pinnedArtifactsEmpty"), color = p.mute, fontSize = PebbleFont.secondary)
            }
        } else {
            Column(modifier = Modifier.fillMaxWidth().padding(vertical = 4.dp)) {
                items.forEachIndexed { idx, art ->
                    if (idx > 0) CardDivider()
                    val stamp = formatShortTime(art.fileModTime ?: art.updatedAt)
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clickable(enabled = !art.missing) { onOpenFile(art.path, art.displayTitle) }
                            .padding(
                                start = WorkspacePanelMetrics.cardHorizontalPadding,
                                end = WorkspacePanelMetrics.trailingIconButtonEndPadding(16.dp),
                                top = 6.dp,
                                bottom = 6.dp,
                            ),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        Icon(
                            painter = painterResource(pinnedArtifactIconRes(art)),
                            contentDescription = null,
                            tint = if (art.missing) p.danger else p.accent,
                            modifier = Modifier.size(18.dp),
                        )
                        Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Text(
                                text = art.displayTitle,
                                color = if (art.missing) p.mute else p.text,
                                fontSize = PebbleFont.cardTitle,
                                fontWeight = FontWeight.Medium,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                            if (art.missing) {
                                Text(
                                    text = store.t("artifactFileMissing"),
                                    color = p.danger,
                                    fontSize = PebbleFont.caption,
                                    maxLines = 1,
                                )
                            } else if (stamp.isNotEmpty()) {
                                Text(
                                    text = stamp,
                                    color = p.text2,
                                    fontSize = PebbleFont.caption,
                                    maxLines = 1,
                                )
                            }
                        }
                        IconButton(
                            onClick = {
                                scope.launch {
                                    runCatching { store.unpinArtifact(botId, art.path) }
                                        .onFailure { onError(errText(it, store.t("opFailed"))) }
                                }
                            },
                        ) {
                            Icon(
                                painter = painterResource(PebbleIcons.Close),
                                contentDescription = store.t("unpinArtifact"),
                                tint = p.mute,
                                modifier = Modifier.size(16.dp),
                            )
                        }
                    }
                }
            }
        }
    }
}
