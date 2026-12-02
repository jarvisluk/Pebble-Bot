package ai.pebble.android.ui.bots

import android.graphics.BitmapFactory
import android.util.Base64
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.compose.ui.input.nestedscroll.nestedScroll
import ai.pebble.android.ui.theme.pebbleTopAppBarColors
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.BotTask
import ai.pebble.android.data.HubException
import ai.pebble.android.data.MemoryItem
import ai.pebble.android.data.MemoryList
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.RoutineItem
import ai.pebble.android.data.computeContextFillState
import ai.pebble.android.data.errText
import ai.pebble.android.data.resolveDefaultModel
import ai.pebble.android.ui.settings.ModelInputWithMenu
import ai.pebble.android.ui.settings.localizedMemoryKind
import ai.pebble.android.ui.settings.settingsHarnessList
import ai.pebble.android.ui.chat.BotTasksBlock
import ai.pebble.android.ui.chat.ContextUsageDetailBlock
import ai.pebble.android.ui.chat.rememberContextThermal
import ai.pebble.android.ui.desktop.DesktopStreamHub
import ai.pebble.android.ui.desktop.DesktopStreamMeta
import ai.pebble.android.ui.desktop.DesktopStreamOwner
import ai.pebble.android.ui.desktop.H264SurfaceView
import ai.pebble.android.ui.theme.BotAppearancePicker
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.BotAvatar
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.ConfirmAlertDialog
import ai.pebble.android.ui.theme.ConfirmItem
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.StatusTextBanner
import ai.pebble.android.ui.theme.copyToClipboard
import ai.pebble.android.ui.theme.pebbleFieldColors
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.util.Locale
import androidx.compose.ui.res.painterResource
import ai.pebble.android.ui.theme.PebbleIcons


@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun BotDetailScreen(
    store: PebbleStore,
    botId: String,
    desktopStream: DesktopStreamHub = remember { DesktopStreamHub() },
    showClose: Boolean = true,
    onClose: () -> Unit,
    onOpenDesktop: (String) -> Unit,
    onOpenAllScreens: (() -> Unit)? = null,
    onOpenTask: (BotTask) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()

    var err by remember(botId) { mutableStateOf("") }
    var previewConnected by remember(botId) { mutableStateOf(false) }
    var previewMeta by remember(botId) { mutableStateOf<DesktopStreamMeta?>(null) }
    var previewError by remember(botId) { mutableStateOf("") }
    var previewUseFrame by remember(botId) { mutableStateOf(false) }
    var previewBitmap by remember(botId) { mutableStateOf<ImageBitmap?>(null) }
    var previewFrameError by remember(botId) { mutableStateOf("") }
    var selectedPreviewTarget by remember(botId) { mutableStateOf<String?>(null) }
    var targetMenuOpen by remember(botId) { mutableStateOf(false) }
    val viewerClientId = remember { "android-side-${java.util.UUID.randomUUID().toString().take(8)}" }
    var editingRoutine by remember(botId) { mutableStateOf<RoutineItem?>(null) }
    var creatingRoutine by remember(botId) { mutableStateOf(false) }

    LaunchedEffect(botId) {
        runCatching { store.refreshDesktopTargets() }
        runCatching { store.fetchBotTasks(botId) }
        runCatching { store.fetchRoutines(botId) }
    }

    if (creatingRoutine || editingRoutine != null) {
        ModalBottomSheet(
            onDismissRequest = {
                creatingRoutine = false
                editingRoutine = null
            },
            sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
            containerColor = p.page,
        ) {
            RoutineEditorSheet(
                store = store,
                botId = botId,
                routine = editingRoutine,
                onDismiss = {
                    creatingRoutine = false
                    editingRoutine = null
                },
            )
        }
    }

    val previewTarget = selectedPreviewTarget?.takeIf { it.isNotEmpty() }
        ?: store.takeovers.firstOrNull { it.botId == botId }?.target?.takeIf { it.isNotEmpty() }
        ?: store.bots.firstOrNull { it.id == botId }?.desktopTarget?.takeIf { it.isNotEmpty() }
        ?: store.activeDesktopTarget.target.takeIf { it.isNotEmpty() }
        ?: "local"
    val previewBadgeLabel = store.desktopTargets.firstOrNull { it.id == previewTarget }?.name?.takeIf { it.isNotEmpty() }
        ?: previewTarget
    val shouldUsePreviewFrame = !PebbleStore.isLocalDesktopTarget(previewTarget) || !store.supports("desktop.ws_h264") || previewUseFrame
    val previewCodec = if (store.supports("desktop.ws_hevc")) "hevc" else "h264"
    val previewStreamKey = "${store.baseURL}|$previewTarget|$previewCodec"
    val previewWsUrl = store.makeDesktopWsUrl(previewTarget, preset = "preview", codec = previewCodec).orEmpty()
    val lifecycleOwner = LocalLifecycleOwner.current
    var isStarted by remember(lifecycleOwner) {
        mutableStateOf(lifecycleOwner.lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED))
    }
    DisposableEffect(lifecycleOwner) {
        val obs = LifecycleEventObserver { _, _ ->
            isStarted = lifecycleOwner.lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED)
        }
        lifecycleOwner.lifecycle.addObserver(obs)
        onDispose { lifecycleOwner.lifecycle.removeObserver(obs) }
    }

    LaunchedEffect(botId, previewTarget, previewBadgeLabel, store.isConnected, isStarted) {
        if (!store.isConnected || !isStarted) return@LaunchedEffect
        while (isActive) {
            store.reportViewerFocus(
                clientId = viewerClientId,
                botId = botId,
                mode = "single",
                target = previewTarget,
                name = previewBadgeLabel,
            )
            delay(45_000L)
        }
    }

    DisposableEffect(Unit) {
        onDispose {
            store.scope.launch { store.reportViewerFocus(clientId = viewerClientId, clear = true) }
        }
    }

    LaunchedEffect(previewTarget, previewStreamKey) {
        previewUseFrame = false
        previewConnected = desktopStream.isConnectedFor(previewStreamKey)
        previewMeta = desktopStream.currentMetaFor(previewStreamKey)
        previewError = ""
        previewBitmap = desktopStream.cachedFallback(previewTarget)?.first
        previewFrameError = ""
    }

    LaunchedEffect(botId, previewTarget, store.isConnected, isStarted, shouldUsePreviewFrame) {
        if (!store.isConnected || !isStarted || !shouldUsePreviewFrame) return@LaunchedEffect
        while (isActive && store.isConnected && isStarted && shouldUsePreviewFrame) {
            runCatching {
                val fr = store.fetchDesktopFrame(previewTarget)
                val bmp = withContext(Dispatchers.IO) {
                    if (fr.jpegBase64.isEmpty()) return@withContext null
                    val raw = Base64.decode(fr.jpegBase64, Base64.DEFAULT)
                    BitmapFactory.decodeByteArray(raw, 0, raw.size)?.asImageBitmap()
                }
                fr to bmp
            }.onSuccess { (fr, bmp) ->
                if (!isActive || !isStarted) return@onSuccess
                if (bmp != null) {
                    previewBitmap = bmp
                    val iw = (fr.imageWidth ?: 0.0).let { if (it > 0) it else bmp.width.toDouble() }
                    val ih = (fr.imageHeight ?: 0.0).let { if (it > 0) it else bmp.height.toDouble() }
                    val meta = DesktopStreamMeta(
                        imageWidth = iw,
                        imageHeight = ih,
                        logicalX = fr.logicalX ?: 0.0,
                        logicalY = fr.logicalY ?: 0.0,
                        logicalWidth = (fr.logicalWidth ?: 0.0).let { if (it > 0) it else 1440.0 },
                        logicalHeight = (fr.logicalHeight ?: 0.0).let { if (it > 0) it else 900.0 },
                        preset = "frame",
                        bitrateKbps = 0,
                    )
                    previewMeta = meta
                    desktopStream.cacheFallbackFrame(previewTarget, bmp, meta)
                    if (previewFrameError.isNotEmpty()) previewFrameError = ""
                }
            }.onFailure { err ->
                if (!isActive) return@onFailure
                if (err is HubException && err.code == "screen_recording_denied") {
                    previewFrameError = store.t("deskScreenRecordingDenied")
                    return@LaunchedEffect
                }
                if (previewBitmap == null) {
                    previewFrameError = errText(err, store.t("connFailed"))
                }
            }
            delay(2500L)
        }
    }

    val scrollBehavior = TopAppBarDefaults.pinnedScrollBehavior()

    Scaffold(
        modifier = Modifier.nestedScroll(scrollBehavior.nestedScrollConnection),
        containerColor = p.page,
        topBar = {
            TopAppBar(
                scrollBehavior = scrollBehavior,
                colors = pebbleTopAppBarColors(containerColor = p.page, scrolledContainerColor = p.card),
                navigationIcon = {
                    if (showClose) {
                        IconButton(onClick = onClose) {
                            Icon(painterResource(PebbleIcons.Close), contentDescription = store.t("close"), tint = p.text)
                        }
                    }
                },
                title = {
                    Text(store.t("rightPanelTitle"), fontSize = PebbleFont.title, fontWeight = FontWeight.Bold)
                },
            )
        },
    ) { innerPadding ->
        Column(
            modifier = Modifier
                .fillMaxSize()
                .padding(innerPadding)
                .imePadding()
                .verticalScroll(rememberScrollState())
                .navigationBarsPadding()
                .padding(horizontal = 12.dp, vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            if (err.isNotEmpty()) {
                SectionCard {
                    Box(modifier = Modifier.padding(14.dp)) {
                        StatusTextBanner(text = err, error = true)
                    }
                }
            }

            val detailBot = store.bots.firstOrNull { it.id == botId }
            val detailFill = computeContextFillState(
                session = detailBot?.session,
                fallbackWindowTokens = store.effectiveContextWindowTokensFor(botId, detailBot?.sessionContext),
            )
            val detailThermal = if (store.showContextStatsInChatFor(botId, detailBot?.sessionContext)) {
                rememberContextThermal(
                    session = detailBot?.session,
                    fallbackTtlSec = store.effectiveFallbackTtlSecFor(botId, detailBot?.sessionContext),
                )
            } else {
                null
            }
            if (detailFill != null) {
                SectionCard {
                    ContextUsageDetailBlock(
                        store = store,
                        fill = detailFill,
                        thermal = detailThermal,
                        modifier = Modifier.padding(horizontal = 14.dp, vertical = 12.dp),
                    )
                }
            }

            // Borderless Live Remote Desktop Thumbnail Preview
            if (store.isConnected && (shouldUsePreviewFrame || previewWsUrl.isNotEmpty())) {
                val hasPreview = previewConnected || (shouldUsePreviewFrame && previewBitmap != null)
                val displayPreviewErr = if (shouldUsePreviewFrame) previewFrameError else previewError
                val cardSurface = if (p.dark) Color(0xFF1C1C1E) else p.s1
                val cardBorder = if (p.dark) Color.White.copy(alpha = 0.12f) else Color.Black.copy(alpha = 0.08f)
                val previewRatio = run {
                    val raw = when {
                        shouldUsePreviewFrame && previewBitmap != null && previewBitmap!!.width > 0 && previewBitmap!!.height > 0 ->
                            previewBitmap!!.width.toFloat() / previewBitmap!!.height.toFloat()
                        previewMeta != null && previewMeta!!.imageWidth > 0 && previewMeta!!.imageHeight > 0 ->
                            (previewMeta!!.imageWidth / previewMeta!!.imageHeight).toFloat()
                        else -> 16f / 10f
                    }
                    raw.coerceIn(1.25f, 2.2f)
                }
                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .aspectRatio(previewRatio)
                        .clip(PebbleDimens.cardShape)
                        .background(if (hasPreview) Color.Black else cardSurface)
                        .border(0.5.dp, cardBorder, PebbleDimens.cardShape)
                        .clickable { onOpenDesktop(previewTarget) },
                ) {
                    if (shouldUsePreviewFrame) {
                        previewBitmap?.let { bmp ->
                            Image(
                                bitmap = bmp,
                                contentDescription = null,
                                contentScale = ContentScale.Fit,
                                modifier = Modifier.fillMaxSize(),
                            )
                        }
                    } else {
                        key(previewTarget, previewCodec) {
                            H264SurfaceView(
                                url = previewWsUrl,
                                token = store.authToken,
                                streamKey = previewStreamKey,
                                preset = "preview",
                                active = isStarted,
                                trackFps = false,
                                owner = DesktopStreamOwner.SIDEBAR,
                                streamHub = desktopStream,
                                onMeta = { previewMeta = it },
                                onStatus = { connected, _ -> previewConnected = connected },
                                onStreamError = { code, msg ->
                                    if (!previewConnected && code != "screen_recording_denied") {
                                        previewUseFrame = true
                                    } else {
                                        previewError = msg
                                    }
                                },
                                modifier = Modifier.fillMaxSize(),
                            )
                        }
                    }
                    if (!hasPreview) {
                        Column(
                            modifier = Modifier
                                .align(Alignment.Center)
                                .padding(16.dp),
                            horizontalAlignment = Alignment.CenterHorizontally,
                            verticalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            if (displayPreviewErr.isNotEmpty()) {
                                Icon(painterResource(PebbleIcons.DesktopWindows), contentDescription = null, tint = p.mute)
                                Text(displayPreviewErr, color = p.mute, fontSize = PebbleFont.caption, textAlign = TextAlign.Center, maxLines = 2)
                            } else {
                                CircularProgressIndicator(modifier = Modifier.size(22.dp), strokeWidth = 2.dp, color = if (p.dark) Color.White else p.text)
                            }
                        }
                    }
                    if (store.desktopTargets.size > 1) {
                        Box(
                            modifier = Modifier
                                .align(Alignment.BottomStart)
                                .padding(8.dp),
                        ) {
                            Row(
                                modifier = Modifier
                                    .clip(CircleShape)
                                    .background(Color.Black.copy(alpha = 0.60f))
                                    .clickable { targetMenuOpen = true }
                                    .padding(horizontal = 9.dp, vertical = 4.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(4.dp),
                            ) {
                                Text(
                                    text = previewBadgeLabel,
                                    color = Color.White,
                                    fontSize = PebbleFont.caption,
                                    fontWeight = FontWeight.Medium,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                Icon(
                                    painter = painterResource(PebbleIcons.ArrowDropDown),
                                    contentDescription = null,
                                    tint = Color.White,
                                    modifier = Modifier.size(14.dp),
                                )
                            }
                            DropdownMenu(
                                expanded = targetMenuOpen,
                                onDismissRequest = { targetMenuOpen = false },
                                containerColor = p.card,
                            ) {
                                store.desktopTargets.forEach { tr ->
                                    DropdownMenuItem(
                                        text = { Text(tr.displayName, color = p.text, fontSize = PebbleFont.secondary) },
                                        trailingIcon = {
                                            if (previewTarget == tr.id) {
                                                Icon(painterResource(PebbleIcons.Check), contentDescription = null, tint = p.text, modifier = Modifier.size(16.dp))
                                            }
                                        },
                                        onClick = {
                                            selectedPreviewTarget = tr.id
                                            targetMenuOpen = false
                                        },
                                    )
                                }
                                if (onOpenAllScreens != null) {
                                    HorizontalDivider(color = p.s2)
                                    DropdownMenuItem(
                                        text = { Text(store.t("stageAllScreens"), color = p.text, fontSize = PebbleFont.secondary) },
                                        leadingIcon = {
                                            Icon(painterResource(PebbleIcons.Devices), contentDescription = null, tint = p.text2, modifier = Modifier.size(16.dp))
                                        },
                                        onClick = {
                                            targetMenuOpen = false
                                            onOpenAllScreens()
                                        },
                                    )
                                }
                            }
                        }
                    } else if (previewTarget != "local") {
                        Text(
                            text = previewBadgeLabel,
                            color = Color.White,
                            fontSize = PebbleFont.caption,
                            fontWeight = FontWeight.Medium,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier
                                .align(Alignment.BottomStart)
                                .padding(8.dp)
                                .clip(CircleShape)
                                .background(Color.Black.copy(alpha = 0.60f))
                                .padding(horizontal = 9.dp, vertical = 4.dp),
                        )
                    }
                    Box(
                        modifier = Modifier
                            .align(Alignment.TopEnd)
                            .padding(8.dp)
                            .size(28.dp)
                            .clip(CircleShape)
                            .background(Color.Black.copy(alpha = 0.55f))
                            .border(0.75.dp, Color.White.copy(alpha = 0.22f), CircleShape),
                        contentAlignment = Alignment.Center,
                    ) {
                        Icon(painterResource(PebbleIcons.OpenInFull), contentDescription = null, tint = Color.White, modifier = Modifier.size(14.dp))
                    }
                }
            }

            // Routines
            RoutinesBlock(
                store = store,
                botId = botId,
                onCreate = { creatingRoutine = true },
                onEdit = { editingRoutine = it },
                onError = { err = it },
            )

            // Tasks & Activity
            BotTasksBlock(
                store = store,
                botId = botId,
                onSelectTask = onOpenTask,
                onError = { err = it },
            )

            Spacer(Modifier.height(16.dp))
        }
    }
}
