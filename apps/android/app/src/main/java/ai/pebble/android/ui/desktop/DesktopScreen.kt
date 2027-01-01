package ai.pebble.android.ui.desktop
import android.app.Activity; import android.content.ClipboardManager; import android.content.Context; import android.content.ContextWrapper; import android.graphics.BitmapFactory; import android.os.SystemClock; import android.util.Base64; import androidx.activity.compose.BackHandler; import androidx.compose.animation.AnimatedVisibility; import androidx.compose.animation.animateContentSize; import androidx.compose.animation.expandHorizontally; import androidx.compose.animation.fadeIn; import androidx.compose.animation.fadeOut; import androidx.compose.animation.shrinkHorizontally; import androidx.compose.foundation.background; import androidx.compose.foundation.layout.Arrangement; import androidx.compose.foundation.layout.Box; import androidx.compose.foundation.layout.BoxWithConstraints; import androidx.compose.foundation.layout.Column; import androidx.compose.foundation.layout.Row; import androidx.compose.foundation.layout.RowScope; import androidx.compose.foundation.layout.Spacer; import androidx.compose.foundation.layout.WindowInsets; import androidx.compose.foundation.layout.consumeWindowInsets; import androidx.compose.foundation.layout.fillMaxHeight; import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth; import androidx.compose.foundation.layout.height; import androidx.compose.foundation.layout.heightIn; import androidx.compose.foundation.layout.imePadding; import androidx.compose.foundation.layout.navigationBarsPadding; import androidx.compose.foundation.layout.padding; import androidx.compose.foundation.layout.size; import androidx.compose.foundation.layout.width; import androidx.compose.foundation.shape.CircleShape; import androidx.compose.foundation.shape.RoundedCornerShape; import androidx.compose.material3.DropdownMenu; import androidx.compose.material3.DropdownMenuItem; import androidx.compose.material3.ExperimentalMaterial3Api; import androidx.compose.material3.HorizontalDivider; import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.Scaffold
import androidx.compose.material3.ScaffoldDefaults; import androidx.compose.material3.Surface; import androidx.compose.material3.Text; import androidx.compose.material3.TopAppBar; import androidx.compose.material3.TopAppBarDefaults; import androidx.compose.material3.rememberModalBottomSheetState; import androidx.compose.runtime.Composable; import androidx.compose.runtime.DisposableEffect; import androidx.compose.runtime.LaunchedEffect; import androidx.compose.runtime.getValue; import androidx.compose.runtime.mutableIntStateOf; import androidx.compose.runtime.mutableLongStateOf; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.remember; import androidx.compose.runtime.rememberCoroutineScope; import androidx.compose.runtime.setValue; import androidx.compose.ui.Alignment; import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip; import androidx.compose.ui.graphics.Color; import androidx.compose.ui.graphics.ImageBitmap; import androidx.compose.ui.graphics.asImageBitmap; import androidx.compose.ui.platform.LocalSoftwareKeyboardController; import androidx.compose.ui.platform.LocalView; import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import ai.pebble.android.R; import androidx.core.view.WindowInsetsCompat; import androidx.core.view.WindowInsetsControllerCompat; import androidx.lifecycle.Lifecycle; import androidx.lifecycle.LifecycleEventObserver; import androidx.lifecycle.compose.LocalLifecycleOwner; import ai.pebble.android.data.DesktopTarget; import ai.pebble.android.data.HubException; import ai.pebble.android.data.PebbleStore; import ai.pebble.android.data.StageKind; import ai.pebble.android.data.errText; import ai.pebble.android.data.resolveLoopbackBrowserTab; import ai.pebble.android.ui.chat.ChatScreen; import ai.pebble.android.ui.chat.LocalMarkdownFileLinkHandler; import ai.pebble.android.ui.chat.ResolvedWorkspaceLink; import ai.pebble.android.ui.chat.WorkspaceLinkResolver; import ai.pebble.android.ui.nav.PebbleRouter; import ai.pebble.android.ui.nav.isCompactLandscapeViewport; import ai.pebble.android.ui.nav.isWideStageViewport; import ai.pebble.android.ui.theme.LocalPalette; import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons; import ai.pebble.android.ui.theme.copyToClipboard; import kotlinx.coroutines.CancellationException; import kotlinx.coroutines.Dispatchers; import kotlinx.coroutines.delay; import kotlinx.coroutines.isActive; import kotlinx.coroutines.launch; import kotlinx.coroutines.withContext
private tailrec fun Context.findActivity(): Activity? = when (this) {
    is Activity -> this
    is ContextWrapper -> baseContext.findActivity()
    else -> null
}
private fun buildDesktopLadder(store: PebbleStore, target: String): List<DesktopTransportTier> = DesktopV2Protocol.buildFallbackLadder(supportsV2 = store.supports("desktop.v2"), supportsV2Hevc = store.supports("desktop.v2_hevc"), supportsV1H264 = store.supports("desktop.ws_h264"), supportsV1Hevc = store.supports("desktop.ws_hevc"), isLocalTarget = store.isLocalDesktopTarget(target), clientHwHevc = deviceSupportsHevcDecoder(), supportsV2RemoteVideo = store.supports("desktop.v2_remote_video"))
@OptIn(ExperimentalMaterial3Api::class) @Composable
fun DesktopScreen(store: PebbleStore, router: PebbleRouter, initialTarget: String, initialBotId: String?, standalone: Boolean = false, initialGridMode: Boolean = false, onClose: () -> Unit) { val p = LocalPalette.current; val reducedMotion = rememberPebbleReducedMotion(); val scope = rememberCoroutineScope(); val canUseFiles = store.supports("stage.files")
    var standaloneGridMode by remember(initialGridMode) { mutableStateOf(initialGridMode) }; var chatBotId by remember(initialBotId) { mutableStateOf(initialBotId.orEmpty()) }
    val resolvedBotId = remember(standalone, chatBotId, store.bots) {
        if (standalone) null else when {
            chatBotId.isNotEmpty() && store.botIndexOf(chatBotId) >= 0 -> chatBotId
            else -> store.bots.firstOrNull()?.id
        }
    }
    val stageBotKey = resolvedBotId.orEmpty().ifEmpty { "__global__" }
    val currentBot = resolvedBotId?.let { store.botById(it) }
    val stageState = remember(router.botStages, stageBotKey, store.langRevision, canUseFiles) { val raw = router.botStages[stageBotKey] ?: BotStageState(); val filtered = if (canUseFiles) raw else raw.copy(tabs = raw.tabs.filter { it.kind != StageKind.FILES && (it.kind != StageKind.FILE || it.isMediaFile) }); StageStateOps.ensureNonEmpty(filtered, newTabTitle = store.t("stageNewTab")) }
    val activeTab = stageState.activeTab; val activeKind = if (standalone) { if (standaloneGridMode) StageKind.DESKTOP_GRID else StageKind.DESKTOP } else { activeTab?.kind ?: StageKind.NEW }; var target by remember(initialTarget) { mutableStateOf(initialTarget.ifEmpty { "local" }) }; var streaming by remember { mutableStateOf(true) }; var preset by remember { val savedPreset = store.prefs.getString("desktop_quality_preset", "auto") ?: "auto"; mutableStateOf(if (savedPreset in setOf("auto", "low", "medium", "high", "ultra")) savedPreset else "auto") }; var targetFps by remember { mutableIntStateOf(store.prefs.getInt("desktop_target_fps", 0).let { if (it in setOf(15, 30, 60, 120)) it else 0 }) }; var showText by remember { mutableStateOf(false) }; var draft by remember { mutableStateOf("") }
    var inputMode by remember { val raw = store.prefs.getString("desktop_pointer_mode", "direct"); mutableStateOf(if (raw == "trackpad") DesktopInputMode.TRACKPAD else DesktopInputMode.DIRECT_TOUCH) }
    var audioEnabled by remember { mutableStateOf(false) }
    var autoSyncClipboard by remember { mutableStateOf(store.prefs.getBoolean("desktop_auto_sync_clipboard", true)) }
    var gestureMode by remember { mutableStateOf(if (store.prefs.getString("desktop_gesture_mode", "local_zoom") == "remote_gestures") DesktopGestureMode.REMOTE_GESTURES else DesktopGestureMode.LOCAL_ZOOM) }
    var relativeMouseMode by remember { mutableStateOf(store.prefs.getBoolean("desktop_relative_mouse", false)) }
    var keyRemapMode by remember { mutableStateOf(DesktopKeyRemapMode.fromWireName(store.prefs.getString("desktop_key_remap", "auto"))) }
    var captureShortcuts by remember { mutableStateOf(store.prefs.getBoolean("desktop_capture_shortcuts", true)) }
    var viewOnly by remember { mutableStateOf(false) }
    var showStatsHud by remember { mutableStateOf(false) }
    var showFileTransferSheet by remember { mutableStateOf(false) }
    var lastClipboardFingerprint by remember { mutableStateOf("") }
    var pendingManualClipboardPull by remember { mutableStateOf(false) }
    val audioClient = remember { DesktopAudioClient() }
    var lastKeyboardClosedMs by remember { mutableLongStateOf(0L) }; var localHintText by remember { mutableStateOf("") }; var showChatSidebarWide by remember { mutableStateOf(true) }; var showChatSidebarCompact by remember { mutableStateOf(false) }; var showHiddenFiles by remember { mutableStateOf(false) }; var filesRefreshSeq by remember { mutableIntStateOf(0) }; var retrySeq by remember { mutableIntStateOf(0) }; var switchingTerminalTabId by remember { mutableStateOf<String?>(null) }; var fsState by remember { mutableStateOf(DesktopLandscapeFullscreenState()) }; var fileFullscreen by remember { mutableStateOf(false) }; val initialLadder = remember { buildDesktopLadder(store, target) }; var currentLadder by remember { mutableStateOf(initialLadder) }; val fsm = remember { DesktopSessionFsm(initialLadder) }; var fsmSnap by remember { mutableStateOf(fsm.snapshot()) }; var readyReconnectAttemptId by remember { mutableLongStateOf(0L) }; fun syncFsm(next: DesktopSessionSnapshot) { fsmSnap = next }; val controlClient = remember { DesktopControlClient() }; val streamCtrl = remember { H264StreamController() }
    var fallbackBitmap by remember { mutableStateOf<ImageBitmap?>(router.desktopStream.cachedFallback(target)?.first) }; var frameFps by remember { mutableIntStateOf(0) }; var frameBitrateKbps by remember { mutableIntStateOf(0) }; var streamMeta by remember { mutableStateOf<DesktopStreamMeta?>(router.desktopStream.cachedFallback(target)?.second) }; var streamConnected by remember { mutableStateOf(false) }; var streamFps by remember { mutableIntStateOf(0) }; var streamBitrateKbps by remember { mutableIntStateOf(0) }; var activeCodecLabel by remember { mutableStateOf("") }; var legacyInputError by remember { mutableStateOf("") }; var legacyInputErrorCode by remember { mutableStateOf("") }; var legacyControlHolderName by remember { mutableStateOf("") }; var desktopOwnerClientName by remember { mutableStateOf("") }; val keyboardController = LocalSoftwareKeyboardController.current; val viewerClientId = remember { "android-stage-${java.util.UUID.randomUUID().toString().take(8)}" }; var isClosing by remember { mutableStateOf(false) }; val triggerClose: () -> Unit = { if (!isClosing) { isClosing = true; keyboardController?.hide(); onClose() } }
    fun toggleInputMode() { val next = if (inputMode == DesktopInputMode.TRACKPAD) { DesktopInputMode.DIRECT_TOUCH } else { DesktopInputMode.TRACKPAD }; inputMode = next; store.prefs.edit().putString("desktop_pointer_mode", if (next == DesktopInputMode.TRACKPAD) "trackpad" else "direct").apply() }
    LaunchedEffect(controlClient.lastAckEditableSeq, viewOnly) { if (!viewOnly && controlClient.lastAckEditableSeq > 0 && controlClient.lastAckEditable && activeKind == StageKind.DESKTOP && !controlClient.selfControl && controlClient.inputEnabled && !showText && SystemClock.elapsedRealtime() - lastKeyboardClosedMs >= 1200L) { Unit; showText = true } }
    val takenOverHintText = stringResource(R.string.desk_view_only_taken_over)
    LaunchedEffect(controlClient.serverViewOnly, controlClient.controlTakenOver) {
        viewOnly = controlClient.serverViewOnly
        if (controlClient.serverViewOnly && controlClient.controlTakenOver) {
            localHintText = takenOverHintText
        }
    }
    LaunchedEffect(localHintText) { if (localHintText.isNotEmpty()) { delay(1800L); localHintText = "" } }
    LaunchedEffect(resolvedBotId) { val bid = resolvedBotId ?: return@LaunchedEffect; router.clearUnreadLatestStage(bid); try { store.fetchBotTasks(bid); store.fetchBotRipples(bid) } catch (e: CancellationException) { throw e } catch (_: Throwable) {} }
    LaunchedEffect(standalone, activeTab?.id, activeTab?.target) { keyboardController?.hide(); if (standalone) return@LaunchedEffect; if (fileFullscreen) { fileFullscreen = false }; if (activeKind != StageKind.DESKTOP) { if (showText) { lastKeyboardClosedMs = SystemClock.elapsedRealtime(); showText = false }; if (fsState.isFullscreen || fsState.dismissedLandscapeAuto) { fsState = fsState.reset() } }; if (activeKind == StageKind.DESKTOP) { val tabTarget = activeTab?.target?.trim().orEmpty().ifEmpty { initialTarget.ifEmpty { "local" } }; if (target != tabTarget) { target = tabTarget } } }
    val desktopOpenSeq = router.desktop?.openSeq ?: 0
    LaunchedEffect(desktopOpenSeq) {
        val pres = router.desktop ?: return@LaunchedEffect
        val resolvedTarget = pres.target.trim().ifEmpty { "local" }
        val shouldLock = pres.standalone || activeKind == StageKind.DESKTOP
        if (shouldLock && target != resolvedTarget) {
            target = resolvedTarget
            retrySeq += 1
        }
    }
    val targets = remember(store.desktopTargets, target, store.serverInfo, store.clusterStatus) {
        val fallbackId = store.effectiveSelfDesktopTarget
        val physical = store.physicalDesktopTargets
        val base = physical.ifEmpty { listOf(DesktopTarget(id = fallbackId, name = store.effectiveSelfDeviceName.ifEmpty { fallbackId }, local = true, supported = true)) }
        val basePhys = ai.pebble.android.data.DesktopTargetHelpers.resolveBasePhysicalTarget(target, base, store.effectiveSelfHostId)
        if (basePhys.isNotEmpty() && !ai.pebble.android.data.DesktopTargetHelpers.isVirtualTarget(basePhys) && base.none { it.id == basePhys }) {
            base + DesktopTarget(id = basePhys, name = basePhys, local = store.isLocalDesktopTarget(basePhys), supported = true)
        } else {
            base
        }
    }
    val isVirtualTarget = ai.pebble.android.data.DesktopTargetHelpers.isVirtualTarget(target)
    val activeVirtualSlot = ai.pebble.android.data.DesktopTargetHelpers.extractVirtualSlot(target)
    val basePhysicalTarget = remember(target, targets, store.effectiveSelfHostId) {
        ai.pebble.android.data.DesktopTargetHelpers.resolveBasePhysicalTarget(target, targets, store.effectiveSelfHostId)
    }
    var liveVirtualScreensByBase by remember { mutableStateOf<Map<String, List<ai.pebble.android.data.DesktopMachineVirtualScreen>>>(emptyMap()) }
    var physicalDisplaysByBase by remember { mutableStateOf<Map<String, List<DesktopDisplayInfo>>>(emptyMap()) }
    var pendingPhysicalDisplayId by remember { mutableStateOf("") }
    var virtualFallbackHandledTarget by remember { mutableStateOf("") }
    fun switchDesktopTarget(next: String) {
        if (target == next) return
        target = next
        if (!standalone) {
            val curTab = activeTab
            if (curTab != null && curTab.kind == StageKind.DESKTOP) {
                router.replaceStageTab(stageBotKey, curTab.id, StageStateOps.desktopTab(target = next, title = store.t("stageDesktopTab")))
            }
        }
    }
    fun handleVirtualScreenReleasedIfNeeded(releasedTarget: String) {
        if (!ai.pebble.android.data.DesktopTargetHelpers.isVirtualTarget(releasedTarget)) return
        if (virtualFallbackHandledTarget == releasedTarget) return
        virtualFallbackHandledTarget = releasedTarget
        pendingPhysicalDisplayId = ""
        val fallbackBase = ai.pebble.android.data.DesktopTargetHelpers.resolveBasePhysicalTarget(releasedTarget, targets, store.effectiveSelfHostId)
        switchDesktopTarget(fallbackBase)
        localHintText = store.t("deskVirtualScreenReleasedFallback")
    }
    LaunchedEffect(target) {
        virtualFallbackHandledTarget = ""
    }
    LaunchedEffect(isVirtualTarget, basePhysicalTarget, controlClient.displays, controlClient.connected, controlClient.activeDisplayId) {
        if (!isVirtualTarget && controlClient.displays.isNotEmpty()) {
            physicalDisplaysByBase = physicalDisplaysByBase + (basePhysicalTarget to controlClient.displays)
            val want = pendingPhysicalDisplayId
            if (want.isNotEmpty() && controlClient.connected) {
                pendingPhysicalDisplayId = ""
                if (controlClient.displays.any { it.id == want } && controlClient.activeDisplayId != want) {
                    controlClient.sendSwitchDisplay(want)
                }
            }
        }
    }
    val activeVirtualScreens = remember(basePhysicalTarget, liveVirtualScreensByBase, store.desktopMachines, store.effectiveSelfHostId) {
        val live = liveVirtualScreensByBase[basePhysicalTarget]
        if (live != null) {
            ai.pebble.android.data.DesktopTargetHelpers.filterActiveVirtualScreens(live)
        } else {
            val machine = ai.pebble.android.data.DesktopTargetHelpers.findMachineForTarget(basePhysicalTarget, store.desktopMachines, store.effectiveSelfHostId)
            ai.pebble.android.data.DesktopTargetHelpers.filterActiveVirtualScreens(machine?.virtualScreens)
        }
    }
    val effectivePhysicalDisplays = remember(isVirtualTarget, controlClient.displays, physicalDisplaysByBase, basePhysicalTarget, store.langRevision) {
        when {
            !isVirtualTarget && controlClient.displays.isNotEmpty() -> controlClient.displays
            !physicalDisplaysByBase[basePhysicalTarget].isNullOrEmpty() -> physicalDisplaysByBase[basePhysicalTarget].orEmpty()
            isVirtualTarget -> listOf(DesktopDisplayInfo(id = "__physical__", name = store.t("deskPhysicalDisplay"), primary = true))
            else -> emptyList()
        }
    }
    val activeTakeover = remember(store.takeovers, target, store.desktopTargets, store.effectiveSelfHostId, store.tasks.size) {
        store.takeovers.firstOrNull { to ->
            val matchedTask = to.taskId?.takeIf { it.isNotBlank() }?.let { tid ->
                to.botId?.let { bid -> store.tasks[bid]?.firstOrNull { it.id == tid } }
                    ?: store.tasks.values.firstNotNullOfOrNull { list -> list.firstOrNull { it.id == tid } }
            }
            StageStateOps.matchesTakeoverTarget(
                takeover = to,
                activeTarget = target,
                task = matchedTask,
                desktopTargets = store.desktopTargets,
                selfHostId = store.effectiveSelfHostId,
            )
        }
    }
    val hasBoundTarget = !currentBot?.desktopTarget.isNullOrEmpty()
    LaunchedEffect(Unit) { runCatching { store.refreshDesktopTargets() } }
    var lastObservedActiveDesktopTarget by remember { mutableStateOf(store.activeDesktopTarget.target) }
    LaunchedEffect(standalone, store.activeDesktopTarget.target, hasBoundTarget, activeTakeover?.id, target) {
        val observed = store.activeDesktopTarget.target
        if (observed == lastObservedActiveDesktopTarget) return@LaunchedEffect
        lastObservedActiveDesktopTarget = observed
        val explicitRemoteTarget = target.trim().let { it.isNotEmpty() && !it.equals("local", ignoreCase = true) }
        val explicitRemoteTab = activeKind == StageKind.DESKTOP &&
            activeTab?.target?.trim().orEmpty().let { it.isNotEmpty() && !it.equals("local", ignoreCase = true) }
        if (standalone || hasBoundTarget || activeTakeover != null || explicitRemoteTarget || explicitRemoteTab) return@LaunchedEffect
        val next = observed.ifEmpty { "local" }
        if (target != next) target = next
    }
    val lifecycleOwner = LocalLifecycleOwner.current; var isStarted by remember(lifecycleOwner) { mutableStateOf(lifecycleOwner.lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED)) }; var lifecyclePauseSeq by remember { mutableIntStateOf(0) }; var lifecycleResumeSeq by remember { mutableIntStateOf(0) }
    DisposableEffect(lifecycleOwner) {
        val obs = LifecycleEventObserver { _, event ->
            isStarted = lifecycleOwner.lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED)
            if (event == Lifecycle.Event.ON_PAUSE || event == Lifecycle.Event.ON_STOP) {
                lifecyclePauseSeq += 1
                if (showText) {
                    lastKeyboardClosedMs = SystemClock.elapsedRealtime()
                    showText = false
                }
                keyboardController?.hide()
                controlClient.sendBlur()
            } else if (event == Lifecycle.Event.ON_RESUME) {
                lifecycleResumeSeq += 1
            }
        }
        lifecycleOwner.lifecycle.addObserver(obs)
        onDispose { lifecycleOwner.lifecycle.removeObserver(obs) }
    }
    LaunchedEffect(target, store.baseURL) { if (showText) { lastKeyboardClosedMs = SystemClock.elapsedRealtime(); showText = false }; keyboardController?.hide(); val next = target.ifEmpty { "local" }; val ladder = buildDesktopLadder(store, next); currentLadder = ladder; val cached = router.desktopStream.cachedFallback(next); fallbackBitmap = cached?.first; frameFps = 0; frameBitrateKbps = 0; streamConnected = false; streamFps = 0; streamBitrateKbps = 0; activeCodecLabel = ""; legacyInputError = ""; legacyInputErrorCode = ""; legacyControlHolderName = ""; desktopOwnerClientName = ""; streamMeta = cached?.second; readyReconnectAttemptId = 0L; if (activeKind == StageKind.DESKTOP && isStarted) { val opened = fsm.resetLadder(ladder, SystemClock.elapsedRealtime()); syncFsm(if (streaming) opened else fsm.pause()) } else { fsm.resetLadder(ladder, SystemClock.elapsedRealtime()); syncFsm(fsm.disconnect()) } }
    LaunchedEffect(store.serverInfo, store.unsupportedCaps, store.desktopTargets, store.clusterStatus, target) {
        val nextLadder = buildDesktopLadder(store, target)
        if (nextLadder != currentLadder) {
            currentLadder = nextLadder; val cur = fsm.snapshot(); val shouldUpgradeOrAdjust = cur.state != DesktopSessionState.Streaming ||
                cur.tier !in nextLadder ||
                (!cur.tier.isV2 && nextLadder.firstOrNull()?.isV2 == true)
            if (shouldUpgradeOrAdjust && activeKind == StageKind.DESKTOP) { val opened = fsm.resetLadder(nextLadder, SystemClock.elapsedRealtime()); syncFsm(if (streaming && isStarted) opened else fsm.pause()) }
        }
    }
    LaunchedEffect(activeKind, isStarted, streaming) {
        when {
            activeKind != StageKind.DESKTOP -> { controlClient.sendBlur(); if (fsm.currentState != DesktopSessionState.Disconnected) { syncFsm(fsm.disconnect()) } }
            !isStarted || !streaming -> { controlClient.sendBlur(); if (fsm.currentState == DesktopSessionState.Streaming || fsm.currentState == DesktopSessionState.Connecting || fsm.currentState == DesktopSessionState.WaitingFirstFrame || fsm.currentState == DesktopSessionState.Reconnecting || fsm.currentState == DesktopSessionState.DegradedPolling) { Unit; router.desktopStream.sendPause(); syncFsm(fsm.pause()) } }
            else -> {
                when (fsm.currentState) {
                    DesktopSessionState.Disconnected -> { val ladder = buildDesktopLadder(store, target); currentLadder = ladder; syncFsm(fsm.resetLadder(ladder, SystemClock.elapsedRealtime())) }
                    DesktopSessionState.Paused -> { syncFsm(fsm.resume(SystemClock.elapsedRealtime())) }
                    else -> Unit
                }
            }
        }
    }
    LaunchedEffect(fsmSnap.state, fsmSnap.attemptId) {
        when (fsmSnap.state) {
            DesktopSessionState.Reconnecting -> { val waitMs = fsmSnap.reconnectDelayMs.coerceAtLeast(100L); delay(waitMs); readyReconnectAttemptId = fsmSnap.attemptId }
            DesktopSessionState.Streaming -> { delay(DesktopV2Protocol.STREAMING_RESET_BACKOFF_MS); syncFsm(fsm.onTickStreamingStable(SystemClock.elapsedRealtime())) }
            else -> Unit
        }
    }
    val useV2Control = store.supports("desktop.v2") && activeKind == StageKind.DESKTOP && isStarted; LaunchedEffect(useV2Control, target, store.baseURL, store.authToken, viewerClientId) { controlClient.sync(url = store.makeDesktopV2ControlWsUrl(target, clientId = viewerClientId), token = store.authToken, active = useV2Control) }
    val audioActive = audioEnabled && activeKind == StageKind.DESKTOP && isStarted && streaming && store.supports("desktop.v2")
    LaunchedEffect(audioActive, target, store.baseURL, store.authToken) { audioClient.sync(url = DesktopAudioProtocol.makeAudioWsUrl(store.baseURL, target), token = store.authToken, active = audioActive) }
    LaunchedEffect(controlClient.screenRecordingDenied) { if (controlClient.screenRecordingDenied && fsm.currentState != DesktopSessionState.BlockedPermission) { syncFsm(fsm.onPermissionDenied(eventAttemptId = -1L, code = DesktopV2Protocol.ERR_SCREEN_RECORDING_DENIED)) } }
    LaunchedEffect(controlClient.targetState) {
        val st = controlClient.targetState.trim().lowercase()
        when {
            st == "stopped" && isVirtualTarget -> {
                handleVirtualScreenReleasedIfNeeded(target)
            }
            st == "locked" && fsm.currentState != DesktopSessionState.Disconnected -> {
                syncFsm(fsm.onTargetState(st, DesktopV2Protocol.ERR_SCREEN_LOCKED))
            }
            st == "asleep" && fsm.currentState != DesktopSessionState.Disconnected -> {
                syncFsm(fsm.onTargetState(st, DesktopV2Protocol.ERR_DISPLAY_ASLEEP))
            }
            st == "live" && fsm.currentState == DesktopSessionState.Error && (
                fsmSnap.errorCode == DesktopV2Protocol.ERR_TARGET_OFFLINE ||
                    fsmSnap.errorCode == DesktopV2Protocol.ERR_SCREEN_LOCKED ||
                    fsmSnap.errorCode == DesktopV2Protocol.ERR_DISPLAY_ASLEEP
                ) -> {
                ai.pebble.android.data.ClientDiagnosticsLogger.log("info", "desktop", "auto retrying after control target recovered live", mapOf("target" to target))
                val nextLadder = buildDesktopLadder(store, target)
                currentLadder = nextLadder
                syncFsm(fsm.resetLadder(nextLadder, SystemClock.elapsedRealtime()))
            }
        }
    }
    LaunchedEffect(controlClient.displayMetrics) { val metrics = controlClient.displayMetrics ?: return@LaunchedEffect; if (streamMeta == null) { metrics.toStreamMeta()?.let { streamMeta = it } } }
    LaunchedEffect(store.isConnected, isStarted, activeKind, target, resolvedBotId, targets) {
        if (!store.isConnected || !isStarted) return@LaunchedEffect
        if (activeKind != StageKind.DESKTOP && activeKind != StageKind.DESKTOP_GRID) { store.reportViewerFocus(clientId = viewerClientId, clear = true); return@LaunchedEffect }
        while (isActive) { if (activeKind == StageKind.DESKTOP_GRID) { store.reportViewerFocus(clientId = viewerClientId, botId = resolvedBotId, mode = "grid", targets = targets.map { it.id }) } else { val label = targets.firstOrNull { it.id == target }?.displayName ?: target; store.reportViewerFocus(clientId = viewerClientId, botId = resolvedBotId, mode = "single", target = target, name = label) }; delay(45_000L) }
    }
    DisposableEffect(Unit) { onDispose { audioClient.dispose(); router.desktopStream.releaseLease(DesktopStreamOwner.STAGE, immediate = false); store.scope.launch { kotlinx.coroutines.yield(); controlClient.dispose(); store.reportViewerFocus(clientId = viewerClientId, clear = true) } } }
    LaunchedEffect(activeKind, isStarted, target) {
        if (activeKind != StageKind.DESKTOP || !isStarted) return@LaunchedEffect
        val watchedTarget = target
        val watchedBase = basePhysicalTarget
        while (isActive) {
            runCatching { store.fetchDesktopState(watchedTarget) }.getOrNull()?.let { st ->
                st.virtualScreens?.let { vsList ->
                    liveVirtualScreensByBase = liveVirtualScreensByBase + (watchedBase to ai.pebble.android.data.DesktopTargetHelpers.filterActiveVirtualScreens(vsList))
                }
                if (ai.pebble.android.data.DesktopTargetHelpers.isVirtualTarget(watchedTarget) &&
                    st.status?.virtual == true &&
                    st.status.powerState.orEmpty().trim().lowercase() == "stopped"
                ) {
                    handleVirtualScreenReleasedIfNeeded(watchedTarget)
                    return@LaunchedEffect
                }
            }
            delay(5_000L)
        }
    }
    LaunchedEffect(target, streaming, activeKind, isStarted, retrySeq, useV2Control, controlClient.connected) {
        if (activeKind != StageKind.DESKTOP || !isStarted) return@LaunchedEffect; if (useV2Control && controlClient.connected) return@LaunchedEffect; delay(80L)
        while (isActive && streaming && activeKind == StageKind.DESKTOP && isStarted) {
            if (useV2Control && controlClient.connected) return@LaunchedEffect
            runCatching { store.fetchDesktopState(target) }.getOrNull()?.let { st -> desktopOwnerClientName = st.screen?.ownerClientName.orEmpty()
                if (st.status?.screenRecording == "denied") { syncFsm(fsm.onPermissionDenied(eventAttemptId = -1L, code = DesktopV2Protocol.ERR_SCREEN_RECORDING_DENIED)) }
            }
            val ready = fsmSnap.state == DesktopSessionState.Streaming ||
                (fsmSnap.state == DesktopSessionState.DegradedPolling && fallbackBitmap != null)
            delay(if (ready) 10_000L else 2_500L)
        }
    }
    LaunchedEffect(target, activeKind, isStarted, streaming, fsmSnap.state, fsmSnap.attemptId, retrySeq) {
        if (activeKind != StageKind.DESKTOP || !streaming || !isStarted || fsmSnap.state != DesktopSessionState.DegradedPolling) { return@LaunchedEffect }; val pollAttemptId = fsmSnap.attemptId; var windowFrames = 0; var windowBytes = 0L; var fpsWindowStartMs = SystemClock.elapsedRealtime()
        while (isActive && streaming && activeKind == StageKind.DESKTOP && isStarted && fsm.currentState == DesktopSessionState.DegradedPolling) {
            val t0 = SystemClock.elapsedRealtime(); var sleepMs = 350L
            runCatching { val fr = store.fetchDesktopFrame(target); val decoded = withContext(Dispatchers.IO) { if (fr.jpegBase64.isEmpty()) return@withContext null; val raw = Base64.decode(fr.jpegBase64, Base64.DEFAULT); val img = BitmapFactory.decodeByteArray(raw, 0, raw.size)?.asImageBitmap() ?: return@withContext null; img to raw.size }; fr to decoded }.onSuccess { (fr, decoded) -> if (!isActive || !streaming || activeKind != StageKind.DESKTOP || !isStarted || fsm.currentState != DesktopSessionState.DegradedPolling) { return@onSuccess }
                if (decoded != null) { val (bmp, byteLen) = decoded; val iw = (fr.imageWidth ?: 0.0).let { if (it > 0) it else bmp.width.toDouble() }; val ih = (fr.imageHeight ?: 0.0).let { if (it > 0) it else bmp.height.toDouble() }; val nextMeta = DesktopStreamMeta(imageWidth = iw, imageHeight = ih, logicalX = fr.logicalX ?: 0.0, logicalY = fr.logicalY ?: 0.0, logicalWidth = (fr.logicalWidth ?: 0.0).let { if (it > 0) it else 1440.0 }, logicalHeight = (fr.logicalHeight ?: 0.0).let { if (it > 0) it else 900.0 }, preset = "frame", bitrateKbps = frameBitrateKbps); streamMeta = nextMeta; fallbackBitmap = bmp; router.desktopStream.cacheFallbackFrame(target, bmp, nextMeta); syncFsm(fsm.onFrameRendered(pollAttemptId, SystemClock.elapsedRealtime())); windowFrames += 1; windowBytes += byteLen.toLong(); val now = SystemClock.elapsedRealtime(); val elapsedWin = now - fpsWindowStartMs; if (elapsedWin >= 1000L) { frameFps = maxOf(1, (windowFrames * 1000L / elapsedWin).toInt()); frameBitrateKbps = ((windowBytes * 8L) / elapsedWin).toInt(); windowFrames = 0; windowBytes = 0L; fpsWindowStartMs = now } }
                val elapsed = SystemClock.elapsedRealtime() - t0; sleepMs = maxOf(120L, 350L - elapsed)
            }.onFailure { err -> if (!isActive) return@onFailure; val code = (err as? HubException)?.code.orEmpty(); val msg = errText(err, store.t("connFailed")); syncFsm(fsm.onPollingError(code, msg)); sleepMs = 1200L
            }
            delay(sleepMs)
        }
    }
    fun sendLegacyInput(body: Map<String, Any?>) {
        if (!DesktopInputPolicy.allowsOutgoingInput(viewOnly)) return
        if (streamConnected && !fsmSnap.tier.isV2) { streamCtrl.sendInput(body); return }
        val payload = body.toMutableMap()
        payload["target"] = target
        payload["clientId"] = viewerClientId
        scope.launch {
            runCatching { store.sendDesktopInput(payload) }
                .onSuccess { if (legacyInputErrorCode == DesktopV2Protocol.ERR_CONTROL_HELD) { legacyInputErrorCode = ""; legacyControlHolderName = ""; legacyInputError = "" } }
                .onFailure { err -> val hubErr = err as? HubException; val code = hubErr?.code.orEmpty().trim().lowercase(); legacyInputErrorCode = code
                    legacyControlHolderName = if (code == DesktopV2Protocol.ERR_CONTROL_HELD) { hubErr?.ownerClientName.orEmpty().ifBlank { desktopOwnerClientName } } else { "" }
                    legacyInputError = errText(err, store.t("opFailed"))
                }
        }
    }
    val clipboardView = LocalView.current
    val clipboardImageSyncedText = stringResource(R.string.desk_clipboard_image_synced)
    val typeClipboardSentText = stringResource(R.string.desk_type_clipboard_sent)
    val keysReleasedText = stringResource(R.string.desk_keys_released)
    val streamRefreshedText = stringResource(R.string.desk_stream_refreshed)
    val screenshotSavedText = stringResource(R.string.desk_screenshot_saved)
    val screenshotFailedText = stringResource(R.string.desk_screenshot_failed)
    fun sendKeyEvent(keyName: String, codeName: String, modifiers: DesktopStickyModifiers) { Unit;
        if (!DesktopInputPolicy.allowsOutgoingInput(viewOnly)) return
        val remoteIsMac = ai.pebble.android.data.containsIgnoreCaseAsciiFast(controlClient.remotePlatform, "darwin"); val primaryMod = if (remoteIsMac) { modifiers.meta && !modifiers.ctrl && !modifiers.alt } else { modifiers.ctrl && !modifiers.meta && !modifiers.alt }; val lowerKey = keyName.lowercase(); val isPaste = primaryMod && !modifiers.shift && (codeName == "KeyV" || lowerKey == "v"); val isCopyOrCut = primaryMod && !modifiers.shift &&
            (codeName == "KeyC" || codeName == "KeyX" || lowerKey == "c" || lowerKey == "x")
        if (isPaste && controlClient.connected) {
            val ctx = clipboardView.context
            scope.launch {
                val payload = withContext(Dispatchers.IO) { readLocalClipboardPayload(ctx) }
                if (payload != null) {
                    lastClipboardFingerprint = payload.fingerprint
                    controlClient.sendClipboardSet(text = payload.text, mime = payload.mime, imageBase64 = payload.imageBase64)
                }
                if (controlClient.connected) {
                    controlClient.sendDiscreteInput(DesktopControlInputEvent(kind = "key", key = keyName, code = codeName, shift = modifiers.shift, ctrl = modifiers.ctrl, alt = modifiers.alt, meta = modifiers.meta))
                }
            }
            return
        }
        if (controlClient.connected) { controlClient.sendDiscreteInput(DesktopControlInputEvent(kind = "key", key = keyName, code = codeName, shift = modifiers.shift, ctrl = modifiers.ctrl, alt = modifiers.alt, meta = modifiers.meta)); if (isCopyOrCut) { scope.launch { delay(180L); if (controlClient.connected) { controlClient.sendClipboardGet() } } } } else { val payload = LinkedHashMap<String, Any?>(); payload["kind"] = "key"; payload["key"] = keyName; if (codeName.isNotEmpty()) payload["code"] = codeName; if (modifiers.shift) payload["shift"] = true; if (modifiers.ctrl) payload["ctrl"] = true; if (modifiers.alt) payload["alt"] = true; if (modifiers.meta) payload["meta"] = true; sendLegacyInput(payload) }
    }
    fun sendText() { if (!DesktopInputPolicy.allowsOutgoingInput(viewOnly) || draft.isEmpty()) return; val txt = draft; draft = ""; if (controlClient.connected) { controlClient.sendDiscreteInput(DesktopControlInputEvent(kind = "text", text = txt)) } else { sendLegacyInput(mapOf("kind" to "type", "text" to txt)) } }
    fun pasteLocalClipboard(context: Context) {
        if (!DesktopInputPolicy.allowsOutgoingInput(viewOnly)) return
        scope.launch {
            val payload = withContext(Dispatchers.IO) { readLocalClipboardPayload(context) }
            if (payload == null) { localHintText = store.t("clipboardEmpty"); return@launch }
            lastClipboardFingerprint = payload.fingerprint
            if (controlClient.connected) {
                controlClient.sendClipboardSet(text = payload.text, mime = payload.mime, imageBase64 = payload.imageBase64)
                if (payload.mime != "image/png" && payload.text.isNotEmpty()) {
                    controlClient.sendDiscreteInput(DesktopControlInputEvent(kind = "text", text = payload.text))
                }
                localHintText = if (payload.mime == "image/png") clipboardImageSyncedText else store.t("deskClipboardSynced")
            } else if (payload.text.isNotEmpty()) {
                sendLegacyInput(mapOf("kind" to "type", "text" to payload.text))
            }
        }
    }
    fun typeLocalClipboard(context: Context) {
        if (!DesktopInputPolicy.allowsOutgoingInput(viewOnly)) return
        val cm = context.getSystemService(ClipboardManager::class.java)
        val txt = cm?.primaryClip?.takeIf { it.itemCount > 0 }?.getItemAt(0)?.coerceToText(context)?.toString().orEmpty()
        if (txt.isEmpty()) { localHintText = store.t("clipboardEmpty"); return }
        if (controlClient.connected) {
            controlClient.sendTypeText(txt)
        } else {
            sendLegacyInput(mapOf("kind" to "type", "text" to txt))
        }
        localHintText = typeClipboardSentText
    }
    fun pullRemoteClipboard() {
        if (controlClient.connected) {
            pendingManualClipboardPull = true
            controlClient.sendClipboardGet()
        }
    }
    fun retryDesktopConnect() { legacyInputError = ""; legacyInputErrorCode = ""; legacyControlHolderName = ""; fallbackBitmap = null; activeCodecLabel = ""; readyReconnectAttemptId = 0L; streaming = true; val ladder = buildDesktopLadder(store, target); currentLadder = ladder; syncFsm(fsm.resetLadder(ladder, SystemClock.elapsedRealtime())); retrySeq += 1; if (useV2Control && !controlClient.connected) { controlClient.reconnectNow() } }
    LaunchedEffect(activeKind, isStarted, streaming, target, fsmSnap.state, fsmSnap.errorCode) {
        if (activeKind != StageKind.DESKTOP || !isStarted || !streaming) return@LaunchedEffect
        if (fsmSnap.state != DesktopSessionState.Error || fsmSnap.errorCode != DesktopV2Protocol.ERR_TARGET_OFFLINE) return@LaunchedEffect
        while (isActive && activeKind == StageKind.DESKTOP && isStarted && streaming &&
            fsm.currentState == DesktopSessionState.Error &&
            fsmSnap.errorCode == DesktopV2Protocol.ERR_TARGET_OFFLINE
        ) {
            delay(3_500L)
            if (!isActive || !store.isConnected) continue
            if (runCatching { store.fetchDesktopState(target) }.isSuccess) {
                runCatching { store.refreshDesktopTargets() }
                retryDesktopConnect()
                break
            }
        }
    }
    LaunchedEffect(store.clusterStatus, store.nodes) {
        if (activeKind != StageKind.DESKTOP || !isStarted || !streaming) return@LaunchedEffect
        if (fsm.currentState != DesktopSessionState.Error || fsmSnap.errorCode != DesktopV2Protocol.ERR_TARGET_OFFLINE) return@LaunchedEffect
        if (!store.isConnected) return@LaunchedEffect
        if (runCatching { store.fetchDesktopState(target) }.isSuccess) {
            retryDesktopConnect()
        }
    }
    LaunchedEffect(lifecycleResumeSeq, autoSyncClipboard, controlClient.connected, activeKind, viewOnly) {
        if (lifecycleResumeSeq > 0 && DesktopInputPolicy.allowsAutoClipboardPush(viewOnly, autoSyncClipboard) && controlClient.connected && activeKind == StageKind.DESKTOP) {
            val payload = withContext(Dispatchers.IO) { readLocalClipboardPayload(clipboardView.context) }
            if (payload != null && payload.fingerprint != lastClipboardFingerprint) {
                lastClipboardFingerprint = payload.fingerprint
                controlClient.sendClipboardSet(text = payload.text, mime = payload.mime, imageBase64 = payload.imageBase64)
            }
        }
    }
    LaunchedEffect(controlClient.lastClipboardSeq) {
        if (controlClient.lastClipboardSeq > 0L && (autoSyncClipboard || pendingManualClipboardPull)) {
            pendingManualClipboardPull = false
            val mime = controlClient.lastClipboardMime
            val txt = controlClient.lastClipboardText
            val img = controlClient.lastClipboardImageBase64
            val applied = withContext(Dispatchers.IO) { writeRemoteClipboardToLocal(clipboardView.context, mime, txt, img) }
            if (applied) {
                lastClipboardFingerprint = if (mime.equals("image/png", ignoreCase = true) && img.isNotBlank()) {
                    "img:${img.length}:${img.hashCode()}"
                } else {
                    "txt:${txt.length}:${txt.hashCode()}"
                }
                localHintText = if (mime.equals("image/png", ignoreCase = true) && img.isNotBlank()) {
                    clipboardImageSyncedText
                } else {
                    store.t("deskClipboardSynced")
                }
            }
        }
    }
    val effectiveMeta = streamMeta ?: controlClient.displayMetrics?.toStreamMeta(); val videoActive = activeKind == StageKind.DESKTOP &&
        isStarted &&
        streaming &&
        fsmSnap.tier != DesktopTransportTier.DEGRADED_POLLING &&
        when (fsmSnap.state) {
            DesktopSessionState.Connecting,
            DesktopSessionState.WaitingFirstFrame,
            DesktopSessionState.Streaming,
            -> true
            DesktopSessionState.Reconnecting -> readyReconnectAttemptId == fsmSnap.attemptId
            else -> false
        }
    val displayMetrics = LocalView.current.resources.displayMetrics; val isCellularNet = store.isCellularNetwork()
    val viewportCap = remember(displayMetrics.widthPixels, displayMetrics.heightPixels, preset, isCellularNet) { resolveDesktopViewportCap(displayMetrics.widthPixels, displayMetrics.heightPixels, preset, isCellularNet) }
    val wsUrl = when {
        fsmSnap.tier == DesktopTransportTier.DEGRADED_POLLING -> ""
        fsmSnap.tier.isV2 -> store.makeDesktopV2VideoWsUrl(target = target, codec = fsmSnap.tier.codecParam, preset = preset, maxWidth = viewportCap.first, maxHeight = viewportCap.second, cellular = isCellularNet, fps = targetFps).orEmpty()
        else -> store.makeDesktopWsUrl(target, preset = preset, codec = fsmSnap.tier.codecParam).orEmpty()
    }
    val wsStreamKey = "${store.baseURL}|$target|${fsmSnap.tier.wireName}|$targetFps"
    val effectiveWarnCode = controlClient.inputWarningCode.ifEmpty { legacyInputErrorCode.ifEmpty { if (legacyInputError.isNotEmpty()) "legacy_input_error" else "" } }
    val effectiveWarnMsg = controlClient.inputWarningMessage.ifEmpty { legacyInputError }
    val effectiveControlHolderName = controlClient.controlHolderName
        .ifEmpty { legacyControlHolderName }
        .ifEmpty { desktopOwnerClientName }
    val deskFullscreen = activeKind == StageKind.DESKTOP && (standalone || fsState.isFullscreen); val isFileFullscreen = !standalone && activeKind == StageKind.FILE && fileFullscreen; val stageChromeHidden = deskFullscreen || isFileFullscreen; val hostView = LocalView.current
    DisposableEffect(hostView, deskFullscreen) {
        val window = hostView.context.findActivity()?.window
        if (window != null) { val controller = WindowInsetsControllerCompat(window, hostView); if (deskFullscreen) { controller.systemBarsBehavior = WindowInsetsControllerCompat.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE; controller.hide(WindowInsetsCompat.Type.systemBars()) } else { controller.show(WindowInsetsCompat.Type.systemBars()) } }
        onDispose {
            if (deskFullscreen) {
                hostView.context.findActivity()?.window?.let { w -> WindowInsetsControllerCompat(w, hostView).show(WindowInsetsCompat.Type.systemBars()) }
            }
        }
    }
    BoxWithConstraints(modifier = Modifier .fillMaxSize() .background(if (deskFullscreen) Color.Black else p.page)) { Unit;
        val isWide = isWideStageViewport(maxWidth.value, maxHeight.value); val isCompactLandscape = isCompactLandscapeViewport(maxWidth.value, maxHeight.value); val showChatSidebar = if (isWide) showChatSidebarWide else showChatSidebarCompact
        LaunchedEffect(standalone, isCompactLandscape, activeKind) { if (standalone) return@LaunchedEffect; fsState = if (activeKind != StageKind.DESKTOP) { fsState.reset() } else { fsState.onLandscapeChanged(isCompactLandscape) } }
        LaunchedEffect(stageChromeHidden) { if (stageChromeHidden && showChatSidebarCompact) { showChatSidebarCompact = false } }
        BackHandler(enabled = deskFullscreen || isFileFullscreen || standalone) {
            when {
                isFileFullscreen -> fileFullscreen = false
                showText -> {
                    lastKeyboardClosedMs = SystemClock.elapsedRealtime()
                    showText = false
                    keyboardController?.hide()
                }
                standalone -> triggerClose()
                else -> fsState = fsState.onUserSetFullscreen(false, inCompactLandscape = isCompactLandscape)
            }
        }
        if (showFileTransferSheet) {
            DesktopFileTransferSheet(
                store = store,
                target = target,
                onHint = { localHintText = it },
                onDismiss = { showFileTransferSheet = false },
            )
        }
        if (!standalone && !stageChromeHidden && !isWide && showChatSidebarCompact) {
            ModalBottomSheet(onDismissRequest = { showChatSidebarCompact = false }, sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true), containerColor = p.page) { Unit;
                Box(modifier = Modifier.heightIn(min = 380.dp, max = 660.dp)) { Unit;
                    if (resolvedBotId != null) {
                        ChatScreen(
                            store = store,
                            botId = resolvedBotId,
                            compact = true,
                            inDesktopSidebar = true,
                            onOpenDesktop = { dest, targetBotId -> val nextBot = targetBotId?.trim().orEmpty().ifEmpty { resolvedBotId }; target = dest
                                if (nextBot != resolvedBotId) { chatBotId = nextBot }; router.openDesktop(dest, botId = nextBot); showChatSidebarCompact = false
                            },
                            onSelectBot = { nextId -> if (nextId != resolvedBotId) { chatBotId = nextId; router.desktop = router.desktop?.copy(botId = nextId); router.openBot(nextId) } },
                            onOpenStageRef = { bid, ref -> router.openStageRef(bid, ref); showChatSidebarCompact = false
                            },
                            onCloseSidebar = { showChatSidebarCompact = false },
                        )
                    }
                }
            }
        }
        val selectBot: (String) -> Unit = { nextId -> if (nextId != resolvedBotId) { chatBotId = nextId; router.desktop = router.desktop?.copy(botId = nextId); router.openBot(nextId) } }
        val stageActionButtons: @Composable RowScope.() -> Unit = {
            when (activeKind) {
                StageKind.FILES -> {
                    IconButton(onClick = { showHiddenFiles = !showHiddenFiles }) { Icon(painter = painterResource(if (showHiddenFiles) PebbleIcons.Visibility else PebbleIcons.VisibilityOff), contentDescription = store.t("showHiddenFiles"), tint = p.text, modifier = Modifier.size(20.dp)) }
                    IconButton(onClick = { filesRefreshSeq += 1 }) { Icon(painterResource(PebbleIcons.Refresh), contentDescription = store.t("refreshFiles"), tint = p.text, modifier = Modifier.size(20.dp)) }
                }
                StageKind.FILE -> {
                    IconButton(onClick = { filesRefreshSeq += 1 }) { Icon(painterResource(PebbleIcons.Refresh), contentDescription = store.t("refreshFiles"), tint = p.text, modifier = Modifier.size(20.dp)) }
                }
                else -> Unit
            }
        }
        Scaffold(
            modifier = Modifier.fillMaxSize(),
            containerColor = if (deskFullscreen) Color.Black else p.page,
            contentWindowInsets = if (deskFullscreen) WindowInsets(0, 0, 0, 0) else ScaffoldDefaults.contentWindowInsets,
            topBar = {
                if (!stageChromeHidden && (!isWide || standalone)) {
                TopAppBar(
                    colors = TopAppBarDefaults.topAppBarColors(containerColor = p.page, titleContentColor = p.text),
                    navigationIcon = {
                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) { Unit;
                            IconButton(onClick = triggerClose) { Icon(painterResource(PebbleIcons.ArrowBackIosNew), contentDescription = store.t("close"), tint = p.text, modifier = Modifier.size(20.dp)) }
                            if (!standalone) {
                                IconButton(onClick = { showChatSidebarCompact = !showChatSidebarCompact }) { Unit;
                                    Box(modifier = Modifier .size(36.dp) .clip(CircleShape) .background(if (showChatSidebar) p.s1 else Color.Transparent), contentAlignment = Alignment.Center) { Unit;
                                        Icon(painterResource(PebbleIcons.Chat), contentDescription = store.t("deskChatSidebar"), tint = p.text, modifier = Modifier.size(20.dp))
                                    }
                                }
                            }
                        }
                    },
                    title = { if (standalone) { Text(text = store.t("stageAllScreens"), color = p.text, fontSize = PebbleFont.cardTitle, maxLines = 1) } else { StageBotSwitcher(store = store, selectedBotId = resolvedBotId, onSelectBot = selectBot) } },
                    actions = { if (!standalone) { stageActionButtons() } },
                )
                }
            },
        ) { innerPadding -> Row(modifier = Modifier .fillMaxSize() .padding(innerPadding) .consumeWindowInsets(innerPadding) .imePadding()) { Unit;
                AnimatedVisibility(
                    visible = !stageChromeHidden && isWide && showChatSidebarWide && resolvedBotId != null,
                    enter = expandHorizontally(PebbleMotion.panelTween(reducedMotion), expandFrom = Alignment.Start) + fadeIn(PebbleMotion.panelTween(reducedMotion)),
                    exit = shrinkHorizontally(PebbleMotion.panelTween(reducedMotion), shrinkTowards = Alignment.Start) + fadeOut(PebbleMotion.fastTween(reducedMotion)),
                ) { Unit;
                    if (resolvedBotId != null) {
                        Row(modifier = Modifier .width(340.dp) .fillMaxHeight()) { Unit;
                            Column(modifier = Modifier .weight(1f) .fillMaxHeight() .background(p.page)) { Unit;
                                Row(modifier = Modifier .fillMaxWidth() .heightIn(min = 56.dp) .padding(horizontal = 4.dp), verticalAlignment = Alignment.CenterVertically) { Unit;
                                    IconButton(onClick = triggerClose) { Icon(painterResource(PebbleIcons.ArrowBackIosNew), contentDescription = store.t("backToChat"), tint = p.text, modifier = Modifier.size(20.dp)) }
                                    IconButton(onClick = { showChatSidebarWide = false }) {
                                        Box(modifier = Modifier .size(36.dp) .clip(CircleShape) .background(p.s1), contentAlignment = Alignment.Center) { Unit;
                                            Icon(painterResource(PebbleIcons.Chat), contentDescription = store.t("deskChatSidebar"), tint = p.text, modifier = Modifier.size(20.dp))
                                        }
                                    }
                                    Spacer(modifier = Modifier.weight(1f)); StageBotSwitcher(store = store, selectedBotId = resolvedBotId, onSelectBot = selectBot, avatarOnly = true)
                                }
                                HorizontalDivider(thickness = 1.dp, color = p.s2)
                                Box(modifier = Modifier.weight(1f).fillMaxWidth()) { Unit;
                                    ChatScreen(
                                        store = store,
                                        botId = resolvedBotId,
                                        compact = false,
                                        inDesktopSidebar = true,
                                        showSidebarHeader = false,
                                        onOpenDesktop = { dest, targetBotId -> val nextBot = targetBotId?.trim().orEmpty().ifEmpty { resolvedBotId }; target = dest
                                            if (nextBot != resolvedBotId) { chatBotId = nextBot }; router.openDesktop(dest, botId = nextBot)
                                        },
                                        onSelectBot = selectBot,
                                        onOpenStageRef = { bid, ref -> router.openStageRef(bid, ref) },
                                        onCloseSidebar = null,
                                    )
                                }
                            }
                            Box(modifier = Modifier .fillMaxHeight() .width(0.5.dp) .background(p.s2))
                        }
                    }
                }
                val closeStageTab: (String) -> Unit = { tabId -> val closing = stageState.tabs.firstOrNull { it.id == tabId }
                    if (closing?.kind == StageKind.TERMINAL) { val tid = closing.terminalId?.takeIf { it.isNotBlank() } ?: closing.id.removePrefix("terminal:").takeIf { it.isNotBlank() }; if (tid != null) { store.terminalsById.remove(tid); scope.launch { runCatching { store.api.deleteTerminal(tid) } } } }
                    router.closeStageTab(stageBotKey, tabId)
                }
                val rightPaneContent: @Composable () -> Unit = {
                    Column(modifier = Modifier .fillMaxSize() .background(if (deskFullscreen) Color.Black else p.page)) { Unit;
                        if (!standalone && !stageChromeHidden) {
                            if (isWide) {
                                Row(modifier = Modifier .fillMaxWidth() .heightIn(min = 56.dp) .background(p.page) .padding(horizontal = 4.dp), verticalAlignment = Alignment.CenterVertically) { Unit;
                                    AnimatedVisibility(
                                        visible = !showChatSidebarWide || resolvedBotId == null,
                                        enter = expandHorizontally(PebbleMotion.panelTween(reducedMotion), expandFrom = Alignment.Start) + fadeIn(PebbleMotion.panelTween(reducedMotion)),
                                        exit = shrinkHorizontally(PebbleMotion.panelTween(reducedMotion), shrinkTowards = Alignment.Start) + fadeOut(PebbleMotion.fastTween(reducedMotion)),
                                    ) {
                                        Row(verticalAlignment = Alignment.CenterVertically) {
                                            IconButton(onClick = triggerClose) { Icon(painterResource(PebbleIcons.ArrowBackIosNew), contentDescription = store.t("backToChat"), tint = p.text, modifier = Modifier.size(20.dp)) }
                                            IconButton(onClick = { showChatSidebarWide = true }) { Icon(painterResource(PebbleIcons.Chat), contentDescription = store.t("deskChatSidebar"), tint = p.text, modifier = Modifier.size(20.dp)) }
                                            StageBotSwitcher(store = store, selectedBotId = resolvedBotId, onSelectBot = selectBot, avatarOnly = true); Box(modifier = Modifier .padding(horizontal = 4.dp) .width(0.5.dp) .height(20.dp) .background(p.s2))
                                        }
                                    }
                                    StageTabBar(store = store, tabs = stageState.tabs, activeTabId = activeTab?.id.orEmpty(), inCard = false, inHeader = true, modifier = Modifier.weight(1f), onSelect = { tabId -> router.selectStageTab(stageBotKey, tabId) }, onClose = closeStageTab, onNewTab = { router.openNewStageTab(stageBotKey) })
                                    Row(verticalAlignment = Alignment.CenterVertically) { stageActionButtons() }
                                }
                                HorizontalDivider(thickness = 1.dp, color = p.s2)
                            } else {
                                StageTabBar(store = store, tabs = stageState.tabs, activeTabId = activeTab?.id.orEmpty(), inCard = false, onSelect = { tabId -> router.selectStageTab(stageBotKey, tabId) }, onClose = closeStageTab, onNewTab = { router.openNewStageTab(stageBotKey) })
                            }
                        }
                        Box(modifier = Modifier .weight(1f) .fillMaxSize()) { Unit;
                            when (activeKind) {
                                StageKind.NEW -> StageNewTabView(
                                    store = store,
                                    botId = resolvedBotId.orEmpty(),
                                    canUseFiles = canUseFiles,
                                    canUseTerminal = store.supports("stage.terminal"),
                                    inWideStage = false,
                                    onOpenTerminal = { val bid = resolvedBotId.orEmpty(); if (bid.isNotBlank()) { scope.launch { try { val term = store.api.createTerminal(bid); store.terminalsById[term.id] = term; router.replaceNewOrOpenStageTab(stageBotKey, StageStateOps.terminalTab(term, store.t("stageTerminalTab"))) } catch (e: Exception) { store.showToast(errText(e, store.t("terminalCreateFailed"))) } } } },
                                    onOpenFiles = { router.replaceNewOrOpenStageTab(stageBotKey, StageStateOps.filesTab(title = store.t("stageFilesTab"))) },
                                    onOpenAllScreens = { router.replaceNewOrOpenStageTab(stageBotKey, StageStateOps.desktopGridTab(title = store.t("stageAllScreens"))) },
                                    onOpenDesktop = { customTarget, customLabel -> val preferredTarget = customTarget?.takeIf { it.isNotBlank() } ?: currentBot?.desktopTarget?.takeIf { it.isNotBlank() } ?: target
                                        router.replaceNewOrOpenStageTab(stageBotKey, StageStateOps.desktopTab(target = preferredTarget, title = customLabel?.takeIf { it.isNotBlank() } ?: store.t("stageDesktopTab")))
                                    },
                                    onOpenTask = { task -> router.replaceNewOrOpenStageTab(stageBotKey, StageStateOps.taskTab(task)) },
                                    onOpenRipple = { ripple -> router.replaceNewOrOpenStageTab(stageBotKey, StageStateOps.rippleTab(ripple)) },
                                    onOpenBrowser = { bTarget, bPort, bDevName, bTitle, bPath -> router.replaceNewOrOpenStageTab(stageBotKey, StageStateOps.browserTab(target = bTarget, port = bPort, deviceName = bDevName, title = bTitle, path = bPath, botId = resolvedBotId, defaultTitle = store.t("stageBrowserTab"))) },
                                )
                                StageKind.DESKTOP_GRID -> StageDesktopGridView(
                                    store = store,
                                    isActive = activeKind == StageKind.DESKTOP_GRID,
                                    isStarted = isStarted,
                                    onFocusTarget = { dest, label, takeoverBotId -> target = dest
                                        if (standalone) { standaloneGridMode = false } else { val nextBot = takeoverBotId?.trim().orEmpty().ifEmpty { stageBotKey }; if (nextBot != stageBotKey && nextBot != "__global__") { chatBotId = nextBot }; router.openStage(botId = nextBot, tab = StageStateOps.desktopTab(target = dest, title = label), replaceNew = false) }
                                    },
                                )
                                StageKind.FILES -> WorkspaceFilesView(store = store, botId = resolvedBotId.orEmpty(), showHidden = showHiddenFiles, refreshTrigger = filesRefreshSeq, inWideStage = false, initialDir = activeTab?.path.orEmpty(), onOpenFile = { relPath -> router.openStage(botId = stageBotKey, tab = StageStateOps.fileTab(path = relPath), replaceNew = false) })
                                StageKind.FILE -> StageFilePreviewView(
                                    store = store,
                                    botId = resolvedBotId.orEmpty(),
                                    path = activeTab?.path.orEmpty(),
                                    refreshTrigger = filesRefreshSeq,
                                    inWideStage = false,
                                    isFullscreen = isFileFullscreen,
                                    onToggleFullscreen = { fileFullscreen = !fileFullscreen },
                                    onQuotePath = { relPath -> store.insertIntoChat("@$relPath ", botId = resolvedBotId); if (isWide) showChatSidebarWide = true else showChatSidebarCompact = true
                                    },
                                    onCloseTab = { activeTab?.id?.let { router.closeStageTab(stageBotKey, it) } },
                                    onOpenFile = { relPath -> router.openStage(botId = stageBotKey, tab = StageStateOps.fileTab(path = relPath), replaceNew = false) },
                                    onOpenDir = { dirPath -> val closingId = activeTab?.id
                                        router.openStage(botId = stageBotKey, tab = StageStateOps.filesTab(title = store.t("stageFilesTab"), path = dirPath), replaceNew = false); if (closingId != null && closingId != "files") { router.closeStageTab(stageBotKey, closingId) }
                                    },
                                    mediaUrl = if (activeTab?.isMediaFile == true) activeTab.url else null,
                                    mediaTitle = if (activeTab?.isMediaFile == true) activeTab.title else null,
                                )
                                StageKind.DESKTOP -> StageDesktopCanvas(
                                    store = store,
                                    target = target,
                                    preset = preset,
                                    targetFps = targetFps,
                                    sessionState = fsmSnap.state,
                                    activeTier = fsmSnap.tier,
                                    attemptId = fsmSnap.attemptId,
                                    videoActive = videoActive,
                                    reconnectGen = retrySeq,
                                    wsUrl = wsUrl,
                                    wsStreamKey = wsStreamKey,
                                    desktopStream = router.desktopStream,
                                    fallbackBitmap = fallbackBitmap,
                                    streamMeta = effectiveMeta,
                                    streamConnected = streamConnected,
                                    streamFpsProvider = { if (fsmSnap.tier == DesktopTransportTier.DEGRADED_POLLING) frameFps else streamFps },
                                    streamBitrateKbpsProvider = { if (fsmSnap.tier == DesktopTransportTier.DEGRADED_POLLING) frameBitrateKbps else streamBitrateKbps },
                                    controlRttMsProvider = { controlClient.rttMs },
                                    activeCodecLabel = activeCodecLabel,
                                    controlConnected = controlClient.connected,
                                    controlWarningCode = effectiveWarnCode,
                                    controlWarningMessage = effectiveWarnMsg,
                                    controlHolderName = effectiveControlHolderName,
                                    accessibilityDenied = controlClient.accessibilityDenied,
                                    streamCtrl = streamCtrl,
                                    errorCode = fsmSnap.errorCode,
                                    errorMessage = fsmSnap.errorMessage,
                                    activeTakeover = activeTakeover,
                                    inputMode = inputMode,
                                    remotePlatform = controlClient.remotePlatform,
                                    localHintText = localHintText,
                                    showText = showText,
                                    draft = draft,
                                    isFullscreen = deskFullscreen,
                                    isCompact = !isWide,
                                    streaming = streaming,
                                    lifecyclePauseSeq = lifecyclePauseSeq,
                                    onToggleStreaming = { streaming = !streaming },
                                    onToggleText = {
                                        if (viewOnly) {
                                            viewOnly = false
                                        }
                                        if (showText) { lastKeyboardClosedMs = SystemClock.elapsedRealtime(); showText = false } else { showText = true }
                                    },
                                    onToggleInputMode = ::toggleInputMode,
                                    onEnterFullscreen = { fsState = fsState.onUserSetFullscreen(true, inCompactLandscape = isCompactLandscape) },
                                    onExitFullscreen = {
                                        if (standalone) triggerClose()
                                        else fsState = fsState.onUserSetFullscreen(false, inCompactLandscape = isCompactLandscape)
                                    },
                                    standalone = standalone,
                                    allTargets = targets,
                                    onSelectTarget = { nextTarget ->
                                        val cleanNext = nextTarget.trim().ifEmpty { "local" }
                                        target = cleanNext
                                        if (!standalone) {
                                            val curTab = activeTab
                                            val label = targets.firstOrNull { it.id == cleanNext }?.let { store.desktopTargetDisplayName(it) }
                                                ?.takeIf { it.isNotBlank() } ?: store.t("stageDesktopTab")
                                            val nextTab = StageStateOps.desktopTab(target = cleanNext, title = label)
                                            if (curTab != null && curTab.kind == StageKind.DESKTOP) {
                                                router.replaceStageTab(stageBotKey, curTab.id, nextTab)
                                            } else {
                                                router.openStage(botId = stageBotKey, tab = nextTab, replaceNew = false)
                                            }
                                        }
                                    },
                                    onSelectPreset = { nextPreset ->
                                        val clean = if (nextPreset in setOf("auto", "low", "medium", "high", "ultra")) nextPreset else "auto"
                                        preset = clean
                                        store.prefs.edit().putString("desktop_quality_preset", clean).apply()
                                    },
                                    onSelectFps = { nextFps ->
                                        val clean = if (nextFps in setOf(15, 30, 60, 120)) nextFps else 0
                                        targetFps = clean
                                        store.prefs.edit().putInt("desktop_target_fps", clean).apply()
                                    },
                                    onOpenAllScreens = { standaloneGridMode = true },
                                    onDraftChange = { draft = it },
                                    onCloseText = { lastKeyboardClosedMs = SystemClock.elapsedRealtime(); showText = false },
                                    onSendText = ::sendText,
                                    onSendKeyEvent = ::sendKeyEvent,
                                    onPasteClipboard = { pasteLocalClipboard(hostView.context) },
                                    onTypeClipboard = { typeLocalClipboard(hostView.context) },
                                    onPullClipboard = ::pullRemoteClipboard,
                                    onReleaseAllKeys = {
                                        if (controlClient.connected) {
                                            controlClient.sendReleaseAll()
                                        }
                                        localHintText = keysReleasedText
                                    },
                                    onRefreshStream = {
                                        if (controlClient.connected) {
                                            controlClient.sendRefreshStream()
                                        }
                                        streamCtrl.requestKeyframe()
                                        if (!streamConnected || streamFps <= 0 || fsmSnap.state != DesktopSessionState.Streaming) {
                                            retryDesktopConnect()
                                        }
                                        localHintText = streamRefreshedText
                                    },
                                    onReleaseAndBlur = { releaseEvents -> controlClient.releaseAndBlur(releaseEvents) },
                                    onSendControlMove = { ev -> controlClient.sendMove(ev) },
                                    onSendControlEvent = { ev -> controlClient.sendDiscreteInput(ev) },
                                    onSendLegacyInput = ::sendLegacyInput,
                                    onSwitchBackLocal = {
                                        target = "local"
                                        if (!standalone) {
                                            val curTab = activeTab
                                            if (curTab != null && curTab.kind == StageKind.DESKTOP) {
                                                router.replaceStageTab(stageBotKey, curTab.id, StageStateOps.desktopTab(target = "local", title = store.t("stageDesktopTab")))
                                            }
                                        }
                                        scope.launch { runCatching { store.setActiveDesktopTarget("local") } }
                                    },
                                    onResolveTakeover = { id -> scope.launch { runCatching { store.resolveTakeover(id) } }
                                    },
                                    onWsOpen = { openAttemptId -> syncFsm(fsm.onWsOpen(openAttemptId)) },
                                    onFrameRendered = { frameAttemptId, _, codecLabel -> if (codecLabel.isNotEmpty()) activeCodecLabel = codecLabel; syncFsm(fsm.onFrameRendered(frameAttemptId, SystemClock.elapsedRealtime()))
                                    },
                                    onMeta = { streamMeta = it },
                                    onStreamStatus = { conn, fps, kbps -> streamConnected = conn; streamFps = fps; streamBitrateKbps = kbps
                                    },
                                    onStreamError = { errAttemptId, code, msg, preFirstFrame -> val now = SystemClock.elapsedRealtime()
                                        if (preFirstFrame) { syncFsm(fsm.onPreFirstFrameFailure(errAttemptId, code, msg, now)) } else { syncFsm(fsm.onStreamingDrop(errAttemptId, code, msg, now)) }
                                    },
                                    onDecodeError = { errAttemptId, msg -> syncFsm(fsm.onDecodeError(errAttemptId, msg, SystemClock.elapsedRealtime())) },
                                    onRetryConnect = ::retryDesktopConnect,
                                    onResumeStream = { streaming = true; syncFsm(fsm.resume(SystemClock.elapsedRealtime())) },
                                    onSwitchCompatMode = { streaming = true; syncFsm(fsm.switchToCompatMode(SystemClock.elapsedRealtime())) },
                                    onWakeTarget = { scope.launch { runCatching { store.wakeDesktopTarget(target) }; retryDesktopConnect() } },
                                    onOpenPermissionSettings = { permission -> scope.launch { runCatching { store.requestDesktopPermission(target, permission, openSettings = true) } } },
                                    onDismissControlWarning = { legacyInputError = ""; legacyInputErrorCode = ""; legacyControlHolderName = ""; controlClient.dismissInputWarning() },
                                    onRetryControlPermission = { legacyInputError = ""; legacyInputErrorCode = ""; legacyControlHolderName = ""; controlClient.dismissInputWarning(); if (useV2Control) { controlClient.reconnectNow() }; scope.launch { runCatching { store.fetchDesktopPermissions(target) } } },
                                    displays = effectivePhysicalDisplays,
                                    activeDisplayId = controlClient.activeDisplayId,
                                    virtualScreens = activeVirtualScreens,
                                    isVirtualTarget = isVirtualTarget,
                                    activeVirtualSlot = activeVirtualSlot,
                                    basePhysicalTarget = basePhysicalTarget,
                                    cursorShape = controlClient.cursorShape,
                                    audioEnabled = audioEnabled,
                                    autoSyncClipboard = autoSyncClipboard,
                                    gestureMode = gestureMode,
                                    relativeMouseMode = relativeMouseMode,
                                    keyRemapMode = keyRemapMode,
                                    captureShortcuts = captureShortcuts,
                                    viewOnly = viewOnly,
                                    controlTakenOver = controlClient.controlTakenOver,
                                    showStatsHud = showStatsHud,
                                    curtainEnabled = controlClient.curtainEnabled,
                                    lockOnDisconnect = controlClient.lockOnDisconnect,
                                    onSwitchDisplay = { displayId ->
                                        if (!isVirtualTarget) {
                                            if (displayId.isNotEmpty() && displayId != "__physical__") {
                                                controlClient.sendSwitchDisplay(displayId)
                                            }
                                        } else {
                                            pendingPhysicalDisplayId = if (displayId == "__physical__") "" else displayId
                                            switchDesktopTarget(basePhysicalTarget)
                                        }
                                    },
                                    onSelectVirtualScreen = { vs ->
                                        pendingPhysicalDisplayId = ""
                                        switchDesktopTarget(vs.id)
                                    },
                                    onTakeOverControl = {
                                        viewOnly = false
                                        controlClient.sendTakeOverControl()
                                    },
                                    onToggleViewOnly = {
                                        val next = !viewOnly
                                        viewOnly = next
                                        controlClient.sendViewOnly(next)
                                        if (next) {
                                            if (showText) {
                                                lastKeyboardClosedMs = SystemClock.elapsedRealtime()
                                                showText = false
                                            }
                                            keyboardController?.hide()
                                            controlClient.sendBlur()
                                        }
                                    },
                                    onToggleStatsHud = { showStatsHud = !showStatsHud },
                                    onToggleAudio = { audioEnabled = !audioEnabled },
                                    onToggleAutoSyncClipboard = {
                                        val next = !autoSyncClipboard
                                        autoSyncClipboard = next
                                        store.prefs.edit().putBoolean("desktop_auto_sync_clipboard", next).apply()
                                    },
                                    onToggleGestureMode = {
                                        val next = if (gestureMode == DesktopGestureMode.LOCAL_ZOOM) DesktopGestureMode.REMOTE_GESTURES else DesktopGestureMode.LOCAL_ZOOM
                                        gestureMode = next
                                        store.prefs.edit().putString("desktop_gesture_mode", next.wireName).apply()
                                    },
                                    onToggleRelativeMouse = {
                                        val next = !relativeMouseMode
                                        relativeMouseMode = next
                                        store.prefs.edit().putBoolean("desktop_relative_mouse", next).apply()
                                    },
                                    onCycleKeyRemapMode = {
                                        val next = keyRemapMode.next()
                                        keyRemapMode = next
                                        store.prefs.edit().putString("desktop_key_remap", next.wireName).apply()
                                    },
                                    onToggleCaptureShortcuts = {
                                        val next = !captureShortcuts
                                        captureShortcuts = next
                                        store.prefs.edit().putBoolean("desktop_capture_shortcuts", next).apply()
                                    },
                                    onMatchScreenSize = { w, h, sc -> controlClient.sendResizeDisplay(w, h, sc) },
                                    onToggleCurtain = { controlClient.sendCurtain(!controlClient.curtainEnabled) },
                                    onToggleLockOnDisconnect = { controlClient.sendSessionOptions(!controlClient.lockOnDisconnect) },
                                    onWakeUnlock = {
                                        if (!controlClient.sendWakeUnlock()) {
                                            scope.launch { runCatching { store.wakeDesktopTarget(target) } }
                                        }
                                    },
                                    onOpenFileTransfer = { showFileTransferSheet = true },
                                    onOpenLocalDesktopPrefs = { router.openSettingsTab(ai.pebble.android.ui.settings.SettingsTab.LOCAL) },
                                    onTakeScreenshot = {
                                        captureDesktopBitmap(hostView, streamCtrl, fallbackBitmap) { bmp ->
                                            if (bmp == null) {
                                                localHintText = screenshotFailedText
                                                return@captureDesktopBitmap
                                            }
                                            scope.launch {
                                                val ok = withContext(Dispatchers.IO) { saveBitmapToPicturesPebble(hostView.context, bmp) }
                                                localHintText = if (ok) screenshotSavedText else screenshotFailedText
                                            }
                                        }
                                    },
                                )
                                StageKind.TASK -> {
                                    val taskWorkspace = currentBot?.workspace; val activeTaskId = activeTab?.taskId.orEmpty().ifEmpty { activeTab?.id?.removePrefix("task:").orEmpty() }; val canUseTerminal = store.supports("stage.terminal")
                                    val taskFileLinkHandler: (String) -> Unit = remember(store, router, stageBotKey, resolvedBotId, taskWorkspace, hostView) {
                                        { rawHref -> val bid = resolvedBotId.orEmpty()
                                            when (val resolved = WorkspaceLinkResolver.resolve(rawHref, bid, taskWorkspace)) {
                                                is ResolvedWorkspaceLink.File -> router.openStage(botId = stageBotKey, tab = StageStateOps.fileTab(path = resolved.relPath), replaceNew = false); is ResolvedWorkspaceLink.Files -> router.openStage(botId = stageBotKey, tab = StageStateOps.filesTab(title = store.t("stageFilesTab"), path = resolved.relPath), replaceNew = false)
                                                is ResolvedWorkspaceLink.UnmappedFile -> { copyToClipboard(hostView.context, resolved.path); store.showToast(store.t("filePathCopied")) }
                                                null -> Unit
                                            }
                                        }
                                    }
                                    val taskRunCodeBlockHandler: ai.pebble.android.ui.chat.RunCodeBlockHandler? = remember(store, router, stageBotKey, resolvedBotId, activeTaskId, canUseTerminal, scope, store.terminalTargets) {
                                        if (canUseTerminal) {
                                            ai.pebble.android.ui.chat.RunCodeBlockHandler(targets = store.terminalTargets) { code, target -> val bid = resolvedBotId.orEmpty()
                                                if (bid.isNotBlank()) { scope.launch { try { val term = store.api.runTerminalCommand(bid, code, taskId = activeTaskId.ifBlank { null }, target = target); store.terminalsById[term.id] = term; router.openStage(botId = stageBotKey, tab = StageStateOps.terminalTab(term, store.t("stageTerminalTab")), replaceNew = false) } catch (e: Exception) { store.showToast(errText(e, store.t("terminalCreateFailed"))) } } }
                                            }
                                        } else { null }
                                    }
                                    val activeTaskObj = store.tasks[resolvedBotId.orEmpty()].orEmpty().firstOrNull { it.id == activeTaskId }; val taskExecTarget = activeTaskObj?.placement?.targetDeviceId?.takeIf { it.isNotBlank() } ?: activeTaskObj?.deviceId
                                    val taskLoopbackHandler: (String, ai.pebble.android.ui.chat.MarkdownMessageContext) -> Unit =
                                        remember(store, router, stageBotKey, resolvedBotId, taskExecTarget, scope) {
                                            { rawHref, msgCtx -> scope.launch { val tab = store.resolveLoopbackBrowserTab(rawHref = rawHref, botId = resolvedBotId, messageRole = msgCtx.role ?: "assistant", messageOriginHost = msgCtx.originHost, taskTarget = taskExecTarget); if (tab != null) { router.openStage(botId = stageBotKey, tab = tab, replaceNew = false) } } }
                                        }
                                    androidx.compose.runtime.CompositionLocalProvider(LocalMarkdownFileLinkHandler provides taskFileLinkHandler, ai.pebble.android.ui.chat.LocalMarkdownLoopbackLinkHandler provides taskLoopbackHandler, ai.pebble.android.ui.chat.LocalRunCodeBlock provides taskRunCodeBlockHandler) { Unit;
                                        StageTaskView(
                                            store = store,
                                            botId = resolvedBotId.orEmpty(),
                                            taskId = activeTaskId,
                                            inWideStage = false,
                                            onOpenDesktop = { dest -> target = dest; router.openDesktop(dest, botId = resolvedBotId)
                                            },
                                            onOpenRipple = { rid -> router.openRippleById(resolvedBotId.orEmpty(), rid) },
                                            onOpenMediaInStage = { media -> router.openStage(botId = stageBotKey, tab = StageStateOps.mediaFileTab(media = media, botId = resolvedBotId), replaceNew = false) },
                                            onOpenDeviceSettings = { peerId -> router.openDeviceSettings(peerId) },
                                        )
                                    }
                                }
                                StageKind.RIPPLE -> {
                                    val rippleWorkspace = currentBot?.workspace
                                    val rippleFileLinkHandler: (String) -> Unit = remember(store, router, stageBotKey, resolvedBotId, rippleWorkspace, hostView) {
                                        { rawHref -> val bid = resolvedBotId.orEmpty()
                                            when (val resolved = WorkspaceLinkResolver.resolve(rawHref, bid, rippleWorkspace)) {
                                                is ResolvedWorkspaceLink.File -> router.openStage(botId = stageBotKey, tab = StageStateOps.fileTab(path = resolved.relPath), replaceNew = false); is ResolvedWorkspaceLink.Files -> router.openStage(botId = stageBotKey, tab = StageStateOps.filesTab(title = store.t("stageFilesTab"), path = resolved.relPath), replaceNew = false)
                                                is ResolvedWorkspaceLink.UnmappedFile -> { copyToClipboard(hostView.context, resolved.path); store.showToast(store.t("filePathCopied")) }
                                                null -> Unit
                                            }
                                        }
                                    }
                                    val rippleLoopbackHandler: (String, ai.pebble.android.ui.chat.MarkdownMessageContext) -> Unit =
                                        remember(store, router, stageBotKey, resolvedBotId, scope) {
                                            { rawHref, msgCtx -> scope.launch { val tab = store.resolveLoopbackBrowserTab(rawHref = rawHref, botId = resolvedBotId, messageRole = msgCtx.role, messageOriginHost = msgCtx.originHost); if (tab != null) { router.openStage(botId = stageBotKey, tab = tab, replaceNew = false) } } }
                                        }
                                    androidx.compose.runtime.CompositionLocalProvider(LocalMarkdownFileLinkHandler provides rippleFileLinkHandler, ai.pebble.android.ui.chat.LocalMarkdownLoopbackLinkHandler provides rippleLoopbackHandler) { Unit;
                                        StageRippleView(store = store, botId = resolvedBotId.orEmpty(), rippleId = activeTab?.rippleId.orEmpty().ifEmpty { activeTab?.id?.removePrefix("ripple:").orEmpty() }, inWideStage = false, onOpenTask = { task -> router.openTask(botId = resolvedBotId.orEmpty(), task = task, replaceNew = false) })
                                    }
                                }
                                StageKind.TERMINAL -> {
                                    val termTabId = activeTab?.id.orEmpty(); val termId = activeTab?.terminalId.orEmpty().ifEmpty { termTabId.removePrefix("terminal:") }
                                    if (termId.isNotBlank()) {
                                        androidx.compose.runtime.key(termId) {
                                            StageTerminalView(
                                                store = store,
                                                terminalId = termId,
                                                isActive = activeKind == StageKind.TERMINAL && isStarted,
                                                switchingTarget = switchingTerminalTabId == termTabId,
                                                onSelectTarget = { nextTarget -> val bid = resolvedBotId.orEmpty()
                                                    if (bid.isNotBlank() && switchingTerminalTabId == null) { switchingTerminalTabId = termTabId; val taskId = store.terminalsById[termId]?.taskId; scope.launch { try { val nextTerm = store.api.createTerminal(botId = bid, taskId = taskId, target = nextTarget); store.terminalsById[nextTerm.id] = nextTerm; router.replaceStageTab(stageBotKey, termTabId, StageStateOps.terminalTab(nextTerm, store.t("stageTerminalTab"))); store.terminalsById.remove(termId); runCatching { store.api.deleteTerminal(termId) } } catch (e: Exception) { store.showToast(errText(e, store.t("terminalCreateFailed"))) } finally { if (switchingTerminalTabId == termTabId) { switchingTerminalTabId = null } } } }
                                                },
                                            )
                                        }
                                    }
                                }
                                StageKind.BROWSER -> {
                                    if (activeTab != null) {
                                        StageBrowserView(
                                            store = store,
                                            tab = activeTab,
                                            isActive = activeKind == StageKind.BROWSER && isStarted,
                                            onSwitchService = { nextTarget, nextPort, nextDevName, nextTitle, nextPath -> val closingId = activeTab.id
                                                val nextTab = StageStateOps.browserTab(target = nextTarget, port = nextPort, deviceName = nextDevName, title = nextTitle, path = nextPath, botId = resolvedBotId, defaultTitle = store.t("stageBrowserTab")); router.openStage(botId = stageBotKey, tab = nextTab, replaceNew = false); if (closingId != nextTab.id) { router.closeStageTab(stageBotKey, closingId) }
                                            },
                                        )
                                    }
                                }
                                StageKind.ARTIFACT, StageKind.MCP_APP -> { if (activeTab != null) { StageExtensionPane(store = store, tab = activeTab, inWideStage = false) } }
                            }
                        }
                    }
                }
                Box(modifier = Modifier .weight(1f) .fillMaxHeight() .animateContentSize(animationSpec = PebbleMotion.panelTween(reducedMotion))) { Unit; rightPaneContent() }
            }
        }
    }
}
