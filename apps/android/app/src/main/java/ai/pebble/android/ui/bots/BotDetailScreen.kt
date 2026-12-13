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
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.consumeWindowInsets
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
import ai.pebble.android.ui.settings.localizedMemoryKind
import ai.pebble.android.ui.settings.settingsHarnessList
import ai.pebble.android.ui.chat.BotTasksBlock
import ai.pebble.android.ui.chat.ContextUsageDetailBlock
import ai.pebble.android.ui.chat.rememberContextThermal
import ai.pebble.android.ui.desktop.DesktopGridClient
import ai.pebble.android.ui.desktop.DesktopStreamHub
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
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
import ai.pebble.android.ui.theme.PebbleIcons


@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun BotDetailScreen(
    store: PebbleStore,
    botId: String,
    desktopStream: DesktopStreamHub = remember { DesktopStreamHub() },
    showClose: Boolean = true,
    inSheet: Boolean = false,
    onClose: () -> Unit,
    onOpenDesktop: (String) -> Unit,
    onOpenAllScreens: (() -> Unit)? = null,
    onOpenTask: (BotTask) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()

    var err by remember(botId) { mutableStateOf("") }
    val previewGridClient = remember(botId) { DesktopGridClient() }
    var previewFallbackBitmap by remember(botId) { mutableStateOf<ImageBitmap?>(null) }
    var previewFrameError by remember(botId) { mutableStateOf("") }
    var selectedPreviewTarget by remember(botId) { mutableStateOf<String?>(null) }
    var targetMenuOpen by remember(botId) { mutableStateOf(false) }
    val viewerClientId = remember { "android-side-${java.util.UUID.randomUUID().toString().take(8)}" }
    var editingRoutine by remember(botId) { mutableStateOf<RoutineItem?>(null) }
    var creatingRoutine by remember(botId) { mutableStateOf(false) }
    var savingAllowedProjects by remember(botId) { mutableStateOf(false) }

    val detailBotForProjects = store.bots.firstOrNull { it.id == botId }
    val serverAllowedProjects = remember(detailBotForProjects?.allowedProjects) {
        detailBotForProjects?.allowedProjects.orEmpty()
            .map { it.trim() }
            .filter { it.isNotEmpty() }
            .toSet()
    }
    var restrictProjects by remember(botId) { mutableStateOf(serverAllowedProjects.isNotEmpty()) }
    LaunchedEffect(serverAllowedProjects) {
        if (serverAllowedProjects.isNotEmpty()) {
            restrictProjects = true
        }
    }

    LaunchedEffect(botId, store.isConnected) {
        if (!store.isConnected) return@LaunchedEffect
        runCatching { store.refreshDesktopTargets() }
        runCatching { store.fetchBotTasks(botId) }
        runCatching { store.fetchRoutines(botId) }
        if (store.supports("projects")) {
            runCatching { store.refreshProjects() }
        }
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
    val previewGridWsUrl = store.makeDesktopGridWsUrl()
    val useGridPreview = !previewGridWsUrl.isNullOrBlank()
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
            previewGridClient.dispose()
            store.scope.launch { store.reportViewerFocus(clientId = viewerClientId, clear = true) }
        }
    }

    LaunchedEffect(store.isConnected, isStarted, previewGridWsUrl, store.authToken, previewTarget, store.serverInfo) {
        previewGridClient.sync(
            url = previewGridWsUrl,
            token = store.authToken,
            targets = listOf(previewTarget),
            active = store.isConnected && isStarted && useGridPreview,
            fps = 2,
            maxDim = 640,
            expectAppPong = store.supports("desktop.v2"),
        )
    }

    LaunchedEffect(previewTarget) {
        previewFallbackBitmap = desktopStream.cachedFallback(previewTarget)?.first
        previewFrameError = ""
    }

    LaunchedEffect(botId, previewTarget, store.isConnected, isStarted, useGridPreview) {
        if (!store.isConnected || !isStarted || useGridPreview) return@LaunchedEffect
        while (isActive && store.isConnected && isStarted && !useGridPreview) {
            runCatching {
                val fr = store.fetchDesktopFrame(previewTarget)
                val bmp = withContext(Dispatchers.IO) {
                    if (fr.jpegBase64.isEmpty()) return@withContext null
                    val raw = Base64.decode(fr.jpegBase64, Base64.DEFAULT)
                    BitmapFactory.decodeByteArray(raw, 0, raw.size)?.asImageBitmap()
                }
                bmp
            }.onSuccess { bmp ->
                if (!isActive || !isStarted) return@onSuccess
                if (bmp != null) {
                    previewFallbackBitmap = bmp
                    if (previewFrameError.isNotEmpty()) previewFrameError = ""
                }
            }.onFailure { err ->
                if (!isActive) return@onFailure
                if (err is HubException && err.code == "screen_recording_denied") {
                    previewFrameError = store.t("deskScreenRecordingDenied")
                    return@LaunchedEffect
                }
                if (previewFallbackBitmap == null) {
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
                windowInsets = if (inSheet) WindowInsets(0) else TopAppBarDefaults.windowInsets,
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
                .consumeWindowInsets(innerPadding)
                .imePadding()
                .verticalScroll(rememberScrollState())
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

            if (store.isConnected) {
                val previewThumb = if (useGridPreview) {
                    previewGridClient.thumbs[previewTarget] ?: previewFallbackBitmap
                } else {
                    previewFallbackBitmap
                }
                val liveGridState = previewGridClient.targetStates[previewTarget]
                val displayPreviewErr = when {
                    liveGridState == "permission_denied" -> store.t("deskScreenRecordingDenied")
                    liveGridState == "frozen" || liveGridState == "stopped" -> store.t("screenStatusAsleep")
                    liveGridState == "offline" -> store.t("deskTargetOffline")
                    else -> previewFrameError
                }
                val hasPreview = previewThumb != null &&
                    liveGridState != "permission_denied" &&
                    liveGridState != "offline" &&
                    liveGridState != "frozen" &&
                    liveGridState != "stopped"
                val cardSurface = p.formCard
                val cardBorder = if (p.dark) Color.White.copy(alpha = 0.12f) else Color.Black.copy(alpha = 0.08f)
                val previewRatio = 16f / 10f
                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .aspectRatio(previewRatio)
                        .clip(PebbleDimens.cardShape)
                        .background(if (hasPreview) Color.Black else cardSurface)
                        .border(0.5.dp, cardBorder, PebbleDimens.cardShape)
                        .semantics {
                            contentDescription = store.t("remoteDesktop")
                            role = Role.Button
                        }
                        .clickable { onOpenDesktop(previewTarget) },
                ) {
                    if (hasPreview) {
                        Image(
                            bitmap = previewThumb,
                            contentDescription = null,
                            contentScale = ContentScale.Fit,
                            modifier = Modifier.fillMaxSize(),
                        )
                    } else {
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

            RoutinesBlock(
                store = store,
                botId = botId,
                onCreate = { creatingRoutine = true },
                onEdit = { editingRoutine = it },
                onSelectTask = { taskId, title ->
                    val existing = store.tasks[botId]?.firstOrNull { it.id == taskId }
                    onOpenTask(
                        existing ?: BotTask(
                            id = taskId,
                            botId = botId,
                            kind = "routine",
                            title = title.orEmpty(),
                            status = "completed",
                        ),
                    )
                },
                onError = { err = it },
            )

            BotTasksBlock(
                store = store,
                botId = botId,
                onSelectTask = onOpenTask,
                onError = { err = it },
            )

            if (store.isConnected && store.supports("projects")) {
                fun persistAllowedProjects(nextList: List<String>) {
                    if (savingAllowedProjects) return
                    err = ""
                    savingAllowedProjects = true
                    scope.launch {
                        try {
                            store.updateBotAllowedProjects(botId, nextList)
                        } catch (e: Throwable) {
                            err = errText(e, store.t("saveFailed"))
                        } finally {
                            savingAllowedProjects = false
                        }
                    }
                }

                BotAllowedProjectsSection(
                    store = store,
                    restricted = restrictProjects,
                    selectedProjectIds = serverAllowedProjects,
                    saving = savingAllowedProjects,
                    onToggleUnrestricted = { unrestricted ->
                        if (unrestricted) {
                            restrictProjects = false
                            if (serverAllowedProjects.isNotEmpty()) {
                                persistAllowedProjects(emptyList())
                            }
                        } else {
                            restrictProjects = true
                        }
                    },
                    onToggleProject = { projectId, checked ->
                        val nextSet = if (checked) {
                            serverAllowedProjects + projectId
                        } else {
                            serverAllowedProjects - projectId
                        }
                        val ordered = store.projects.map { it.config.id }.filter { it in nextSet } +
                            nextSet.filter { id -> store.projects.none { it.config.id == id } }.sorted()
                        persistAllowedProjects(ordered)
                    },
                )
            }

            Spacer(Modifier.height(16.dp))
        }
    }
}
