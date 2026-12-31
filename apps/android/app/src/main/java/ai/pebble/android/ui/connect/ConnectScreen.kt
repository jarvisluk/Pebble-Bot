package ai.pebble.android.ui.connect
import android.Manifest; import android.content.Intent; import android.content.pm.PackageManager; import android.os.Build; import androidx.activity.compose.rememberLauncherForActivityResult; import androidx.activity.result.contract.ActivityResultContracts; import androidx.compose.animation.AnimatedVisibility; import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement; import androidx.compose.foundation.layout.Box; import androidx.compose.foundation.layout.BoxWithConstraints; import androidx.compose.foundation.layout.Column; import androidx.compose.foundation.layout.Row; import androidx.compose.foundation.layout.Spacer; import androidx.compose.foundation.layout.WindowInsets; import androidx.compose.foundation.layout.consumeWindowInsets; import androidx.compose.foundation.layout.fillMaxSize; import androidx.compose.foundation.layout.fillMaxWidth; import androidx.compose.foundation.layout.height; import androidx.compose.foundation.layout.heightIn; import androidx.compose.foundation.layout.imePadding; import androidx.compose.foundation.layout.navigationBarsPadding; import androidx.compose.foundation.layout.padding; import androidx.compose.foundation.layout.size; import androidx.compose.foundation.layout.statusBars; import androidx.compose.foundation.layout.widthIn; import androidx.compose.foundation.layout.windowInsetsPadding; import androidx.compose.foundation.rememberScrollState; import androidx.compose.foundation.shape.RoundedCornerShape; import androidx.compose.foundation.verticalScroll; import androidx.compose.material3.AlertDialog; import androidx.compose.material3.Button; import androidx.compose.material3.ButtonDefaults; import androidx.compose.material3.CircularProgressIndicator; import androidx.compose.material3.ExperimentalMaterial3Api; import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon; import androidx.compose.material3.IconButton; import androidx.compose.material3.ModalBottomSheet; import androidx.compose.material3.OutlinedButton; import androidx.compose.material3.OutlinedTextField; import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text; import androidx.compose.material3.TextButton; import androidx.compose.material3.TopAppBar; import androidx.compose.material3.TopAppBarDefaults; import androidx.compose.material3.rememberModalBottomSheetState; import androidx.compose.runtime.Composable; import androidx.compose.runtime.DisposableEffect; import androidx.compose.runtime.LaunchedEffect; import androidx.compose.runtime.getValue; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.remember; import androidx.compose.runtime.rememberCoroutineScope; import androidx.compose.runtime.setValue; import androidx.compose.ui.Alignment; import androidx.compose.ui.Modifier; import androidx.compose.ui.draw.clip; import androidx.compose.ui.graphics.RectangleShape; import androidx.compose.ui.input.nestedscroll.nestedScroll; import androidx.compose.ui.platform.LocalContext; import androidx.compose.ui.res.painterResource; import androidx.compose.ui.text.TextStyle; import androidx.compose.ui.text.font.FontWeight; import androidx.compose.ui.text.input.PasswordVisualTransformation; import androidx.compose.ui.text.style.TextAlign; import androidx.compose.ui.text.style.TextOverflow; import androidx.compose.ui.unit.dp; import androidx.compose.ui.unit.sp; import androidx.core.content.ContextCompat; import ai.pebble.android.data.ConnState; import ai.pebble.android.data.LANDiscoveredPeer; import ai.pebble.android.data.LANJoinPending; import ai.pebble.android.data.LANMeshGroup; import ai.pebble.android.data.LanDiscoveryBrowser
import ai.pebble.android.data.MobileLANJoinSession; import ai.pebble.android.data.PairingDirection; import ai.pebble.android.data.PairingPhase; import ai.pebble.android.data.ParsedMeshInvite; import ai.pebble.android.data.PebbleStore; import ai.pebble.android.data.ServerProfile; import ai.pebble.android.data.currentMeshPairingContext; import ai.pebble.android.data.currentMeshPairingNodeContext; import ai.pebble.android.data.errText; import ai.pebble.android.data.formatSasCode; import ai.pebble.android.data.joinMeshViaInvite; import ai.pebble.android.data.normalizeAddress; import ai.pebble.android.data.openExternalHttpUrl; import ai.pebble.android.data.pairingPhaseSubtitleKey; import ai.pebble.android.data.parseMeshInviteUri; import ai.pebble.android.data.pollMobileLANJoin; import ai.pebble.android.data.pullHostIntoCurrentMesh; import ai.pebble.android.data.requestMobileLANJoin; import ai.pebble.android.data.resolvePairingDirection; import ai.pebble.android.notify.NotificationHelper; import ai.pebble.android.ui.theme.BotAvatar; import ai.pebble.android.ui.theme.CardDivider; import ai.pebble.android.ui.theme.ConfirmAlertDialog; import ai.pebble.android.ui.theme.ConfirmItem; import ai.pebble.android.ui.theme.LoadingContent; import ai.pebble.android.ui.theme.LocalPalette; import ai.pebble.android.ui.theme.MonoFont; import ai.pebble.android.ui.theme.PEBBLE_COLOR_HEX; import ai.pebble.android.ui.theme.PebbleDimens; import ai.pebble.android.ui.theme.PebbleFont; import ai.pebble.android.ui.theme.PebbleIcons; import ai.pebble.android.ui.theme.SectionCard; import ai.pebble.android.ui.theme.SectionFooter; import ai.pebble.android.ui.theme.SectionHeader; import ai.pebble.android.ui.theme.StatusTextBanner; import ai.pebble.android.ui.theme.pebbleFieldColors; import ai.pebble.android.ui.theme.pebbleTopAppBarColors; import ai.pebble.android.ui.theme.readClipboardText; import kotlinx.coroutines.CancellationException; import kotlinx.coroutines.Job; import kotlinx.coroutines.delay; import kotlinx.coroutines.isActive; import kotlinx.coroutines.launch
private const val DESKTOP_DOWNLOAD_URL = "https://github.com/jarvisluk/Pebble-Bot/releases/latest"
internal data class PairingScreenState(
    val scanning: Boolean = false,
    val submitting: Boolean = false,
    val phase: PairingPhase = PairingPhase.IDLE,
    val address: String = "",
    val token: String = "",
    val error: String = "",
)
internal fun transitionOnScannedQr(current: PairingScreenState, raw: String, invalidQrMessage: String): PairingScreenState {
    val s = raw.trim()
    if (!isValidPairingQr(s)) {
        return current.copy(error = invalidQrMessage)
    }
    val norm = normalizeAddress(s)
    return current.copy(
        scanning = false,
        submitting = true,
        phase = PairingPhase.SCAN_CAPTURED,
        address = norm.cleanAddress,
        token = norm.token.ifEmpty { current.token },
        error = "",
    )
}
internal fun transitionOnCancelPairing(current: PairingScreenState): PairingScreenState =
    current.copy(submitting = false, phase = PairingPhase.IDLE, error = "")
private data class PendingPairingChoice(val raw: String, val parsed: ParsedMeshInvite, val localSize: Int)
@OptIn(ExperimentalMaterial3Api::class) @Composable
fun ConnectScreen(store: PebbleStore, isGate: Boolean, startScan: Boolean = false, inSheet: Boolean = false, onClose: (() -> Unit)? = null, onOpenLocalNetwork: (() -> Unit)? = null) {
    val p = LocalPalette.current; val context = LocalContext.current; val scope = rememberCoroutineScope(); var scanning by remember { mutableStateOf(startScan) }; var label by remember { mutableStateOf("") }; var address by remember { mutableStateOf("") }; var token by remember { mutableStateOf("") }; var err by remember { mutableStateOf("") }; var infoHint by remember { mutableStateOf("") }; var submitting by remember { mutableStateOf(false) }; var pairingPhase by remember { mutableStateOf(PairingPhase.IDLE) }; var connectJob by remember { mutableStateOf<Job?>(null) }; var invitePending by remember { mutableStateOf<LANJoinPending?>(null) }; var pendingChoice by remember { mutableStateOf<PendingPairingChoice?>(null) }; var showFormWhileConnecting by remember { mutableStateOf(false) }; var showTailscaleShortcutSheet by remember { mutableStateOf(false) }; var showSlowConnectShortcut by remember { mutableStateOf(false) }; var confirm by remember { mutableStateOf<ConfirmItem?>(null) }; var manualOpen by remember { mutableStateOf(false) }; var manualAdvOpen by remember { mutableStateOf(false) }; val lanBrowser = remember(context) { LanDiscoveryBrowser(context) }; var lanSession by remember { mutableStateOf<MobileLANJoinSession?>(null) }; var lanPollJob by remember { mutableStateOf<Job?>(null) }; val cameraPermLauncher = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { granted -> if (granted) { scanning = true } }
    val notifPermLauncher = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { store.markUnboxPermsDone() }; val isFreshOnboarding = isGate && store.servers.isEmpty() && store.activeServer == null; val showFreshHero = isFreshOnboarding && !manualOpen; val isConnectingGate = isGate && store.activeServer != null &&
        store.connState == ConnState.CONNECTING && store.bots.isEmpty() &&
        !showFormWhileConnecting && !submitting
    val showMobileTailscaleReconnectShortcut = !isFreshOnboarding && store.activeServer != null && !store.tsBound && store.mobileTailscale?.state != "running"
    fun openTailscaleShortcut() {
        if (!isGate && onOpenLocalNetwork != null) {
            onClose?.invoke()
            onOpenLocalNetwork()
        } else {
            showTailscaleShortcutSheet = true
        }
    }
    LaunchedEffect(isConnectingGate) {
        showSlowConnectShortcut = false
        if (!isConnectingGate) return@LaunchedEffect
        delay(2500L)
        if (isConnectingGate) showSlowConnectShortcut = true
    }
    fun cancelLANJoin() { lanPollJob?.cancel(); lanPollJob = null; lanSession = null }
    fun cancelPairing() {
        connectJob?.cancel(); connectJob = null; invitePending = null
        val next = transitionOnCancelPairing(PairingScreenState(scanning = scanning, submitting = submitting, phase = pairingPhase, address = address, token = token, error = err))
        submitting = next.submitting; pairingPhase = next.phase; err = next.error
        scope.launch { store.cancelPendingConnect() }
    }
    fun toggleScan() { err = ""; if (scanning) { scanning = false; return }; val hasCamera = ContextCompat.checkSelfPermission(context, Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED; if (hasCamera) { scanning = true } else { cameraPermLauncher.launch(Manifest.permission.CAMERA) } }
    fun startLANJoin(group: LANMeshGroup) {
        val peer = group.primaryPeer
        err = ""; infoHint = ""; submitting = true; pairingPhase = PairingPhase.CONNECTING; lanPollJob?.cancel()
        scope.launch { try { val session = store.requestMobileLANJoin(group); submitting = false; pairingPhase = PairingPhase.IDLE; lanSession = session; lanPollJob = scope.launch { while (isActive) { delay(350); val status = runCatching { store.pollMobileLANJoin(session, label = label) }.getOrNull() ?: continue; if (status == "approved") { lanSession = null; return@launch }; if (status == "rejected" || status == "expired") { lanSession = null; err = store.t("lanRejectDone", mapOf("name" to peer.displayName.ifEmpty { "Pebble" })); return@launch } } } } catch (e: Throwable) { submitting = false; pairingPhase = PairingPhase.IDLE; err = errText(e, store.t("connFailed")) } }
    }
    DisposableEffect(lanBrowser) { lanBrowser.start(); onDispose { lanBrowser.stop(); lanPollJob?.cancel(); lanPollJob = null; connectJob?.cancel(); connectJob = null } }
    LaunchedEffect(Unit) { QrCameraPrewarmer.warmUp(context); val active = store.activeServer; if (active != null && (store.connState == ConnState.UNAUTHORIZED || store.connState == ConnState.ERROR)) { if (label.isEmpty()) label = active.label; if (address.isEmpty()) address = active.address }; if (store.connState == ConnState.CONNECTED) { if (store.clusterStatus == null) runCatching { store.refreshClusterStatus() }; if (store.settings == null) runCatching { store.loadSettings() } } }
    LaunchedEffect(store.connState) { when (store.connState) { ConnState.CONNECTED -> { submitting = false; pairingPhase = PairingPhase.IDLE; connectJob = null; invitePending = null; showFormWhileConnecting = false; cancelLANJoin(); if (!store.unboxPermsDone) { if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU && !NotificationHelper.hasNotificationPermission(context)) { notifPermLauncher.launch(Manifest.permission.POST_NOTIFICATIONS) } else { store.markUnboxPermsDone() } }; if (!isGate) onClose?.invoke() }; ConnState.ERROR, ConnState.UNAUTHORIZED -> { if (submitting) { submitting = false; pairingPhase = PairingPhase.IDLE; connectJob = null; invitePending = null; err = store.connError.ifEmpty { store.t("connFailed") } } } else -> Unit } }
    fun connect(addr: String, tok: String, initialPhase: PairingPhase = PairingPhase.CONNECTING) {
        connectJob?.cancel(); invitePending = null
        submitting = true; pairingPhase = initialPhase; err = ""; infoHint = ""
        val norm = normalizeAddress(addr)
        connectJob = scope.launch {
            try {
                if (norm.isInvite) {
                    store.joinMeshViaInvite(rawInvite = addr, label = label, onPhase = { pairingPhase = it }, onPending = { invitePending = it })
                } else {
                    store.addAndConnectServer(label = label, address = addr, token = tok, standbyAddress = null, standbyToken = null, onPhase = { pairingPhase = it })
                }
            } catch (_: CancellationException) {
                // User cancelled or screen disposed
            } catch (e: Throwable) {
                submitting = false; pairingPhase = PairingPhase.IDLE; invitePending = null; err = errText(e, store.t("connFailed"))
            }
        }
    }
    fun startPullHost(parsed: ParsedMeshInvite, initialPhase: PairingPhase = PairingPhase.CONNECTING, allowReplaceNonEmptyMesh: Boolean = false) {
        connectJob?.cancel(); invitePending = null
        submitting = true; pairingPhase = initialPhase; err = ""; infoHint = ""
        connectJob = scope.launch {
            try {
                store.pullHostIntoCurrentMesh(parsed = parsed, allowReplaceNonEmptyMesh = allowReplaceNonEmptyMesh, onPhase = { pairingPhase = it }, onPending = { invitePending = it })
                submitting = false; pairingPhase = PairingPhase.IDLE; connectJob = null; invitePending = null
                if (!isGate) onClose?.invoke()
            } catch (_: CancellationException) {
                // User cancelled or screen disposed
            } catch (e: Throwable) {
                submitting = false; pairingPhase = PairingPhase.IDLE; invitePending = null; err = errText(e, store.t("connFailed"))
            }
        }
    }
    fun onScanned(raw: String) {
        val next = transitionOnScannedQr(
            current = PairingScreenState(scanning = scanning, submitting = submitting, phase = pairingPhase, address = address, token = token, error = err),
            raw = raw,
            invalidQrMessage = store.t("invalidQr"),
        )
        scanning = next.scanning; submitting = next.submitting; pairingPhase = next.phase; address = next.address; token = next.token; err = next.error
        if (!next.submitting) return
        val s = raw.trim()
        val parsed = parseMeshInviteUri(s)
        if (parsed != null) {
            val localCtx = store.currentMeshPairingNodeContext()
            val targetCtx = parsed.toPairingNodeContext()
            when (resolvePairingDirection(localCtx, targetCtx)) {
                PairingDirection.SAME_MESH -> {
                    submitting = false; pairingPhase = PairingPhase.IDLE; infoHint = store.t("meshPairSameMesh")
                    return
                }
                PairingDirection.JOIN_TARGET -> {
                    connect(s, next.token, initialPhase = PairingPhase.SCAN_CAPTURED)
                    return
                }
                PairingDirection.PULL_TARGET -> {
                    startPullHost(parsed, initialPhase = PairingPhase.SCAN_CAPTURED)
                    return
                }
                PairingDirection.CHOOSE -> {
                    submitting = false; pairingPhase = PairingPhase.IDLE
                    pendingChoice = PendingPairingChoice(raw = s, parsed = parsed, localSize = localCtx.effectiveMeshSize)
                    return
                }
            }
        }
        connect(s, next.token, initialPhase = PairingPhase.SCAN_CAPTURED)
    }
    fun submit() { err = ""; if (address.trim().isEmpty()) { err = store.t("enterAddrOrScan"); return }; connect(address, token) }; fun pastePairingLink() { err = ""; val raw = ai.pebble.android.data.stripLineBreaksFast(readClipboardText(context)); if (raw.isEmpty()) { infoHint = store.t("clipboardEmpty"); return }; infoHint = ""; address = raw }; ConfirmAlertDialog(item = confirm, onDismiss = { confirm = null })
    pendingChoice?.let { choice ->
        val targetName = choice.parsed.name.ifEmpty { "Pebble" }
        AlertDialog(
            onDismissRequest = { pendingChoice = null },
            containerColor = p.card,
            titleContentColor = p.text,
            textContentColor = p.text2,
            title = { Text(text = store.t("meshPairChooseTitle"), fontSize = PebbleFont.title, fontWeight = FontWeight.Bold) },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Text(text = store.t("meshPairChooseDesc"), fontSize = PebbleFont.body)
                    Button(
                        onClick = {
                            pendingChoice = null
                            connect(choice.raw, token, initialPhase = PairingPhase.SCAN_CAPTURED)
                        },
                        modifier = Modifier.fillMaxWidth(),
                        shape = RoundedCornerShape(12.dp),
                        colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                    ) {
                        Text(text = store.t("meshPairJoinTarget", mapOf("target" to targetName, "n" to choice.parsed.meshSize)), fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                    }
                    if (choice.parsed.pebbleLinked != false) {
                        OutlinedButton(
                            onClick = {
                                pendingChoice = null
                                startPullHost(choice.parsed, initialPhase = PairingPhase.SCAN_CAPTURED, allowReplaceNonEmptyMesh = true)
                            },
                            modifier = Modifier.fillMaxWidth(),
                            shape = RoundedCornerShape(12.dp),
                        ) {
                            Text(text = store.t("meshPairPullTarget", mapOf("target" to targetName, "m" to choice.localSize)), color = p.text, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium)
                        }
                    }
                }
            },
            confirmButton = {
                TextButton(onClick = { pendingChoice = null }) {
                    Text(text = store.t("cancel"), color = p.text2)
                }
            },
        )
    }
    if (showTailscaleShortcutSheet) {
        val tsSheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
        ModalBottomSheet(
            onDismissRequest = { showTailscaleShortcutSheet = false },
            sheetState = tsSheetState,
            containerColor = p.page,
        ) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .navigationBarsPadding()
                    .padding(horizontal = 16.dp, vertical = 8.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                ai.pebble.android.ui.settings.MobileLocalNetworkTailscaleSection(
                    store = store,
                    onConfirm = { confirm = it },
                )
                Spacer(Modifier.height(12.dp))
            }
        }
    }
    if (isConnectingGate) {
        BoxWithConstraints(modifier = Modifier .fillMaxSize() .background(p.page) .windowInsetsPadding(WindowInsets.statusBars) .navigationBarsPadding()) { Unit;
            val minH = maxHeight
            Column(modifier = Modifier .fillMaxSize() .verticalScroll(rememberScrollState()), horizontalAlignment = Alignment.CenterHorizontally) { Unit;
                Column(modifier = Modifier .widthIn(max = 408.dp) .fillMaxWidth() .heightIn(min = minH) .padding(horizontal = 24.dp), horizontalAlignment = Alignment.CenterHorizontally) { Unit;
                    Spacer(Modifier.height(24.dp)); Spacer(Modifier.weight(1f))
                    Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(24.dp)) { Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(14.dp)) { BotAvatar(id = "assistant", size = 104.dp, color = PEBBLE_COLOR_HEX, busy = true, showBusyDot = false, interactive = true); Text(text = "Pebble", color = p.text, fontSize = PebbleFont.hero, fontWeight = FontWeight.Bold); Text(text = store.t("onboardHeroSub"), color = p.text2, fontSize = PebbleFont.body, textAlign = TextAlign.Center) }; Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(10.dp), modifier = Modifier.padding(vertical = 12.dp)) { Unit; CircularProgressIndicator(modifier = Modifier.size(24.dp), strokeWidth = 2.5.dp, color = p.accent); Text(text = store.t("connectingHost"), color = p.text2, fontSize = PebbleFont.secondary, textAlign = TextAlign.Center) } }
                    Spacer(Modifier.weight(1f)); Spacer(Modifier.height(24.dp))
                    Row(
                        modifier = Modifier.padding(bottom = 24.dp),
                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        OutlinedButton(onClick = { showFormWhileConnecting = true }) { Text(store.t("switchHost"), color = p.text) }
                        if (showSlowConnectShortcut && showMobileTailscaleReconnectShortcut) {
                            OutlinedButton(onClick = { openTailscaleShortcut() }) { Text(store.t("tsSlowShortcutBtn"), color = p.accent) }
                        }
                    }
                }
            }
        }
        return
    }
    if (showFreshHero) {
        BoxWithConstraints(modifier = Modifier .fillMaxSize() .background(p.page) .windowInsetsPadding(WindowInsets.statusBars) .navigationBarsPadding()) { Unit;
            val minH = maxHeight
            Column(modifier = Modifier .fillMaxSize() .verticalScroll(rememberScrollState()), horizontalAlignment = Alignment.CenterHorizontally) { Unit;
                Column(modifier = Modifier .widthIn(max = 408.dp) .fillMaxWidth() .heightIn(min = minH) .padding(horizontal = 24.dp, vertical = 20.dp), horizontalAlignment = Alignment.CenterHorizontally) { Unit;
                    val activeLan = lanSession
                    val activeInvitePending = invitePending
                    if (activeLan != null) {
                        Spacer(Modifier.weight(1f))
                        Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(14.dp)) { BotAvatar(id = "assistant", size = 104.dp, color = PEBBLE_COLOR_HEX, busy = true, interactive = true); Text(text = "Pebble", color = p.text, fontSize = PebbleFont.hero, fontWeight = FontWeight.Bold); Text(text = store.t("onboardHeroSub"), color = p.text2, fontSize = PebbleFont.body, textAlign = TextAlign.Center) }
                        Spacer(Modifier.weight(1f))
                        LanPendingCard(store = store, pending = activeLan.pending, onCancel = { cancelLANJoin() }); Spacer(Modifier.height(14.dp))
                    } else if (activeInvitePending != null) {
                        Spacer(Modifier.weight(1f))
                        Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(14.dp)) { BotAvatar(id = "assistant", size = 104.dp, color = PEBBLE_COLOR_HEX, busy = true, interactive = true); Text(text = "Pebble", color = p.text, fontSize = PebbleFont.hero, fontWeight = FontWeight.Bold); Text(text = store.t("onboardHeroSub"), color = p.text2, fontSize = PebbleFont.body, textAlign = TextAlign.Center) }
                        Spacer(Modifier.weight(1f))
                        LanPendingCard(store = store, pending = activeInvitePending, onCancel = { cancelPairing() }); Spacer(Modifier.height(14.dp))
                    } else if (submitting) {
                        Spacer(Modifier.weight(1f))
                        Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(14.dp)) { BotAvatar(id = "assistant", size = 104.dp, color = PEBBLE_COLOR_HEX, busy = true, interactive = true); Text(text = "Pebble", color = p.text, fontSize = PebbleFont.hero, fontWeight = FontWeight.Bold); Text(text = store.t("onboardHeroSub"), color = p.text2, fontSize = PebbleFont.body, textAlign = TextAlign.Center) }
                        Spacer(Modifier.weight(1f))
                        PairingProgressCard(store = store, phase = pairingPhase, onCancel = { cancelPairing() }); Spacer(Modifier.height(14.dp))
                    } else {
                        Box(modifier = Modifier.fillMaxWidth().weight(1f).heightIn(min = 280.dp).padding(bottom = 14.dp)) {
                            if (scanning) {
                                QrScannerBox(onCode = { onScanned(it) }, onMessage = { err = it }, modifier = Modifier.fillMaxSize())
                            } else {
                                Column(modifier = Modifier.fillMaxSize(), horizontalAlignment = Alignment.CenterHorizontally) {
                                    Spacer(Modifier.weight(1f))
                                    Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(14.dp)) { BotAvatar(id = "assistant", size = 104.dp, color = PEBBLE_COLOR_HEX, busy = false, interactive = true); Text(text = "Pebble", color = p.text, fontSize = PebbleFont.hero, fontWeight = FontWeight.Bold); Text(text = store.t("onboardHeroSub"), color = p.text2, fontSize = PebbleFont.body, textAlign = TextAlign.Center) }
                                    Spacer(Modifier.weight(1f))
                                    if (lanBrowser.groups.isNotEmpty()) {
                                        LanNearbyHeroCard(store = store, groups = lanBrowser.groups, disabled = submitting, onJoin = { startLANJoin(it) })
                                    }
                                }
                            }
                        }
                        Column(modifier = Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(10.dp)) { Unit;
                            Button(onClick = { toggleScan() }, modifier = Modifier .fillMaxWidth() .height(48.dp), shape = RoundedCornerShape(14.dp), colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent)) { Unit; Icon(painterResource(PebbleIcons.QrCodeScanner), contentDescription = null, modifier = Modifier.size(18.dp)); Spacer(Modifier.size(8.dp)); Text(text = if (scanning) store.t("collapse") else store.t("scanConnect"), fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold) }
                            Button(onClick = { scanning = false; manualOpen = true }, modifier = Modifier.fillMaxWidth().height(48.dp), shape = RoundedCornerShape(14.dp), colors = ButtonDefaults.buttonColors(containerColor = p.card, contentColor = p.text)) { Text(text = store.t("manualPairingBtn"), fontSize = PebbleFont.body, fontWeight = FontWeight.Medium) }
                        }
                    }
                    if (err.isNotEmpty()) { Spacer(Modifier.height(12.dp)); Text(text = err, color = p.danger, fontSize = PebbleFont.secondary, textAlign = TextAlign.Center) } else if (infoHint.isNotEmpty()) { Spacer(Modifier.height(12.dp)); Text(text = infoHint, color = p.sageInk, fontSize = PebbleFont.secondary, textAlign = TextAlign.Center) }; Spacer(Modifier.height(20.dp))
                    Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        Text(store.t("noDesktopYet"), color = p.mute, fontSize = PebbleFont.caption)
                        Row(horizontalArrangement = Arrangement.spacedBy(10.dp), verticalAlignment = Alignment.CenterVertically) {
                            Text(
                                text = store.t("downloadDesktop"),
                                color = p.text2,
                                fontSize = PebbleFont.caption,
                                fontWeight = FontWeight.Medium,
                                modifier = Modifier.clickable { openExternalHttpUrl(context, DESKTOP_DOWNLOAD_URL) },
                            )
                            Text("·", color = p.mute, fontSize = PebbleFont.caption)
                            Text(
                                text = store.t("sendToComputer"),
                                color = p.text2,
                                fontSize = PebbleFont.caption,
                                fontWeight = FontWeight.Medium,
                                modifier = Modifier.clickable { Unit; val share = Intent(Intent.ACTION_SEND).apply { type = "text/plain"; putExtra(Intent.EXTRA_TEXT, DESKTOP_DOWNLOAD_URL) }; context.startActivity(Intent.createChooser(share, store.t("sendToComputer"))) },
                            )
                        }
                    }
                }
            }
        }
        return
    }
    val norm = remember(address) { normalizeAddress(address) }; val scrollBehavior = TopAppBarDefaults.pinnedScrollBehavior()
    Scaffold(
        modifier = Modifier.nestedScroll(scrollBehavior.nestedScrollConnection),
        containerColor = p.page,
        topBar = {
            TopAppBar(
                scrollBehavior = scrollBehavior,
                windowInsets = if (inSheet) WindowInsets(0) else TopAppBarDefaults.windowInsets,
                colors = pebbleTopAppBarColors(containerColor = p.page, scrolledContainerColor = p.card),
                title = { Text(text = if (isGate) "Pebble" else store.t("connectHost"), fontSize = PebbleFont.title, fontWeight = FontWeight.Bold) },
                navigationIcon = {
                    if (isGate && isFreshOnboarding && manualOpen) {
                        IconButton(onClick = { manualOpen = false }) { Icon(painterResource(PebbleIcons.ArrowBack), contentDescription = store.t("backBtn"), tint = p.text) }
                    } else if (!isGate && onClose != null) {
                        IconButton(onClick = onClose) { Icon(painterResource(PebbleIcons.Close), contentDescription = store.t("close"), tint = p.text) }
                    }
                },
                actions = { TextButton(onClick = { submit() }, enabled = !submitting) { LoadingContent(loading = submitting, color = p.accent) { Text(text = store.t("connect"), color = p.accent, fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold) } } },
            )
        },
    ) { innerPadding -> Box(modifier = Modifier .fillMaxSize() .padding(innerPadding) .consumeWindowInsets(innerPadding) .imePadding(), contentAlignment = Alignment.TopCenter) { Unit;
            Column(modifier = Modifier .widthIn(max = 580.dp) .fillMaxWidth() .verticalScroll(rememberScrollState()) .padding(horizontal = 12.dp, vertical = 8.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) { Unit;
                if (isGate && store.activeServer != null && (store.connState == ConnState.UNAUTHORIZED || store.connState == ConnState.ERROR)) {
                    SectionHeader(if (store.connState == ConnState.UNAUTHORIZED) store.t("tokenRequired") else store.t("cantConnectHost"))
                    SectionCard {
                        Column(modifier = Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) { Unit;
                            Text(text = if (store.connState == ConnState.ERROR && store.connError.isNotEmpty()) { store.connError } else { store.t("onboardDesc") }, color = p.text2, fontSize = PebbleFont.body)
                            Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                                OutlinedButton(onClick = { err = ""; showFormWhileConnecting = false; scope.launch { store.reconnect() } }) { Text(store.t("retry"), color = p.text) }
                                if (store.connState == ConnState.ERROR && showMobileTailscaleReconnectShortcut) {
                                    OutlinedButton(onClick = { openTailscaleShortcut() }) { Text(store.t("tsSlowShortcutBtn"), color = p.accent) }
                                }
                            }
                        }
                    }
                }
                val activeInvitePending = invitePending
                if (activeInvitePending != null) {
                    SectionHeader(store.t("lanJoinWaitTitle"))
                    LanPendingCard(store = store, pending = activeInvitePending, onCancel = { cancelPairing() })
                } else if (submitting && lanSession == null) {
                    PairingProgressCard(store = store, phase = pairingPhase, onCancel = { cancelPairing() })
                }
                val activeLan = lanSession
                if (activeLan != null) { SectionHeader(store.t("lanJoinWaitTitle")); LanPendingCard(store = store, pending = activeLan.pending, onCancel = { cancelLANJoin() }) } else if (lanBrowser.groups.isNotEmpty()) {
                    SectionHeader(store.t("lanDiscoverTitle"))
                    SectionCard { Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) { Unit; lanBrowser.groups.forEachIndexed { idx, group -> if (idx > 0) CardDivider(); val peer = group.primaryPeer; Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) { Unit; Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) { Unit; Text(text = peer.displayName, color = p.text, fontSize = PebbleFont.body, fontWeight = FontWeight.Medium, maxLines = 1, overflow = TextOverflow.Ellipsis); if (group.peers.size > 1) { Text(text = store.t("lanPeerCount", mapOf("n" to group.peers.size)), color = p.text2, fontSize = PebbleFont.caption) } }; Button(onClick = { startLANJoin(group) }, enabled = !submitting, colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent)) { Text(store.t("lanJoinBtn"), fontSize = PebbleFont.secondary) } } } } }
                }
                SectionHeader(store.t("scanPairTitle"))
                SectionCard {
                    Row(
                        modifier = Modifier.fillMaxWidth()
                            .clickable { toggleScan() }
                            .padding(horizontal = 16.dp, vertical = 14.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                    ) { Unit; Icon(painterResource(PebbleIcons.QrCodeScanner), contentDescription = null, tint = p.accent); Text(text = if (scanning) store.t("collapse") else store.t("scanConnect"), color = p.text, fontSize = PebbleFont.cardTitle, fontWeight = FontWeight.Medium) }
                    AnimatedVisibility(visible = scanning) { Column(modifier = Modifier.fillMaxWidth()) { Unit; HorizontalDivider(thickness = 0.5.dp, color = p.s2); QrScannerBox(onCode = { onScanned(it) }, onMessage = { err = it }, shape = RectangleShape, modifier = Modifier .fillMaxWidth() .height(420.dp)) } }
                }
                SectionFooter(store.t("scanPairDesc")); SectionHeader(store.t("manualPairingBtn"))
                SectionCard {
                    Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) { Unit;
                        OutlinedTextField(value = address, onValueChange = { address = it }, placeholder = { Text(store.t("meshJoinInvitePh"), fontFamily = MonoFont) }, textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.body), minLines = 2, maxLines = 5, shape = PebbleDimens.rowShape, colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth())
                        Row(
                            modifier = Modifier.fillMaxWidth().clip(PebbleDimens.rowShape)
                                .clickable { pastePairingLink() }
                                .padding(horizontal = 4.dp, vertical = 8.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) { Unit; Icon(painterResource(PebbleIcons.ContentPaste), contentDescription = null, tint = p.accent, modifier = Modifier.size(18.dp)); Text(store.t("pasteLinkBtn"), color = p.accent, fontSize = PebbleFont.body, fontWeight = FontWeight.Medium) }
                        CardDivider()
                        Row(
                            modifier = Modifier.fillMaxWidth().clip(PebbleDimens.rowShape)
                                .clickable { manualAdvOpen = !manualAdvOpen }
                                .padding(horizontal = 4.dp, vertical = 8.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) { Unit; Text(text = store.t("moreOptions"), color = p.text2, fontSize = PebbleFont.secondary, modifier = Modifier.weight(1f)); Icon(painter = painterResource(if (manualAdvOpen) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore), contentDescription = null, tint = p.mute) }
                        AnimatedVisibility(visible = manualAdvOpen) { Column(verticalArrangement = Arrangement.spacedBy(8.dp)) { OutlinedTextField(value = label, onValueChange = { label = it }, label = { Text(store.t("labelOptional"), fontSize = PebbleFont.secondary) }, placeholder = { Text(store.t("labelExamplePh")) }, singleLine = true, shape = PebbleDimens.rowShape, colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth()); OutlinedTextField(value = token, onValueChange = { token = it }, label = { Text(store.t("tokenOptionalLbl"), fontSize = PebbleFont.secondary) }, placeholder = { Text(store.t("tokenFillHint")) }, singleLine = true, visualTransformation = PasswordVisualTransformation(), shape = PebbleDimens.rowShape, colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth()) } }
                    }
                }
                SectionFooter(
                    text = when {
                        infoHint.isNotEmpty() -> infoHint
                        norm.token.isNotEmpty() -> store.t("tokenRecognized")
                        else -> store.t("meshJoinInviteHint")
                    },
                    color = if (infoHint.isNotEmpty() || norm.token.isNotEmpty()) p.sageInk else p.mute,
                )
                if (err.isNotEmpty()) { SectionCard { Box(modifier = Modifier.padding(14.dp)) { StatusTextBanner(text = err, error = true) } } }
                if (store.servers.isNotEmpty()) {
                    SectionHeader(store.t("savedHosts"))
                    SectionCard {
                        store.servers.forEachIndexed { idx, s -> if (idx > 0) CardDivider()
                            val viaTsLabel = if (s.id == store.activeServerId && store.connState == ConnState.CONNECTED && store.isTailscale) store.t("tailscaleVia") else null
                            SavedHostRow(server = s, isActive = s.id == store.activeServerId, viaTailscaleLabel = viaTsLabel, deleteLabel = store.t("removeBtn"), onSelect = { err = ""; submitting = true; scope.launch { store.selectServer(s.id) } }, onDelete = { confirm = ConfirmItem(title = store.t("removeBtn"), message = s.label) { scope.launch { store.removeServer(s.id) } } })
                        }
                    }
                }
                Spacer(Modifier.height(16.dp))
            }
        }
    }
}
@Composable private fun PairingProgressCard(store: PebbleStore, phase: PairingPhase, onCancel: () -> Unit) {
    val p = LocalPalette.current
    val subtitleKey = pairingPhaseSubtitleKey(phase).ifEmpty { "pairingPhaseConnecting" }
    SectionCard {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 20.dp, vertical = 20.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            CircularProgressIndicator(modifier = Modifier.size(28.dp), strokeWidth = 2.75.dp, color = p.accent)
            Text(text = store.t("pairingInProgress"), color = p.text, fontSize = PebbleFont.cardTitle, fontWeight = FontWeight.Bold, textAlign = TextAlign.Center)
            Text(text = store.t(subtitleKey), color = p.text2, fontSize = PebbleFont.secondary, textAlign = TextAlign.Center)
            OutlinedButton(onClick = onCancel) {
                Text(text = store.t("cancel"), color = p.text, fontSize = PebbleFont.body)
            }
        }
    }
}
@Composable private fun LanNearbyHeroCard(store: PebbleStore, groups: List<LANMeshGroup>, disabled: Boolean, onJoin: (LANMeshGroup) -> Unit) {
    val p = LocalPalette.current; var showAll by remember { mutableStateOf(false) }; val visibleGroups = if (showAll) groups else groups.take(3)
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) { Unit;
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) { Icon(painterResource(PebbleIcons.Hub), contentDescription = null, tint = p.sageInk, modifier = Modifier.size(16.dp)); Text(text = store.t("lanDiscoverTitle"), color = p.text2, fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold) }
            visibleGroups.forEachIndexed { idx, group -> if (idx > 0) CardDivider(); val peer = group.primaryPeer; Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) { Unit; Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) { Unit; Text(text = peer.displayName, color = p.text, fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis); if (group.peers.size > 1) { Text(text = store.t("lanPeerCount", mapOf("n" to group.peers.size)), color = p.text2, fontSize = PebbleFont.caption) } }; Button(onClick = { onJoin(group) }, enabled = !disabled, colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent)) { Text(store.t("lanJoinBtn"), fontSize = PebbleFont.secondary) } } }
            if (groups.size > 3) { TextButton(onClick = { showAll = !showAll }, modifier = Modifier.fillMaxWidth()) { Unit; Text(text = if (showAll) { store.t("lanDiscoverShowLess") } else { store.t("lanDiscoverShowAll", mapOf("n" to groups.size)) }, color = p.text2, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold) } }
        }
    }
}
@Composable private fun LanPendingCard(store: PebbleStore, pending: LANJoinPending, onCancel: () -> Unit) {
    val p = LocalPalette.current
    SectionCard {
        Column(modifier = Modifier .fillMaxWidth() .padding(16.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(12.dp)) { Unit;
            Text(text = store.t("lanJoinWaitTitle"), color = p.text, fontSize = PebbleFont.cardTitle, fontWeight = FontWeight.Bold); Text(text = store.t("lanJoinWaitDesc", mapOf("host" to (pending.inviterName?.takeIf { it.isNotBlank() } ?: "Pebble"))), color = p.text2, fontSize = PebbleFont.secondary, textAlign = TextAlign.Center)
            Column(modifier = Modifier .fillMaxWidth() .clip(RoundedCornerShape(14.dp)) .background(p.s1) .padding(vertical = 12.dp, horizontal = 20.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(4.dp)) { Unit; Text(text = store.t("lanJoinCodeLabel"), color = p.text2, fontSize = PebbleFont.caption); Text(text = formatSasCode(pending.sasCode), color = p.text, fontSize = PebbleFont.hero, fontWeight = FontWeight.Bold, fontFamily = MonoFont, letterSpacing = 4.sp) }
            CircularProgressIndicator(modifier = Modifier.size(20.dp), strokeWidth = 2.dp, color = p.accent)
            OutlinedButton(onClick = onCancel) { Text(store.t("lanJoinCancelBtn"), color = p.text) }
        }
    }
}
@Composable private fun SavedHostRow(server: ServerProfile, isActive: Boolean, viaTailscaleLabel: String? = null, deleteLabel: String, onSelect: () -> Unit, onDelete: () -> Unit) {
    val p = LocalPalette.current
    Row(
        modifier = Modifier.fillMaxWidth()
            .clickable(onClick = onSelect)
            .padding(horizontal = 16.dp, vertical = 12.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) { Unit;
        Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                Text(server.label, color = p.text, fontSize = PebbleFont.cardTitle, fontWeight = FontWeight.Medium)
                if (!viaTailscaleLabel.isNullOrEmpty()) {
                    Text("·", color = p.mute, fontSize = PebbleFont.caption)
                    Text(viaTailscaleLabel, color = p.sageInk, fontSize = PebbleFont.caption)
                }
            }
            Text(text = server.address, color = p.text2, fontSize = PebbleFont.secondary, fontFamily = MonoFont, maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
        }
        if (isActive) { Icon(painterResource(PebbleIcons.Check), contentDescription = null, tint = p.accent, modifier = Modifier.size(18.dp)) }
        IconButton(onClick = onDelete) { Icon(painterResource(PebbleIcons.DeleteOutline), contentDescription = deleteLabel, tint = p.mute, modifier = Modifier.size(19.dp)) }
    }
}
