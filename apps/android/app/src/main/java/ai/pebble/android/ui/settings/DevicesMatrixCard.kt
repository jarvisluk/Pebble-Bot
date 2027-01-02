package ai.pebble.android.ui.settings
import ai.pebble.android.R
import androidx.compose.foundation.background; import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectDragGestures; import androidx.compose.foundation.layout.Arrangement; import androidx.compose.foundation.layout.Box; import androidx.compose.foundation.layout.Column; import androidx.compose.foundation.layout.ExperimentalLayoutApi; import androidx.compose.foundation.layout.FlowRow; import androidx.compose.foundation.layout.PaddingValues; import androidx.compose.foundation.layout.Row; import androidx.compose.foundation.layout.Spacer; import androidx.compose.foundation.layout.fillMaxWidth; import androidx.compose.foundation.layout.height; import androidx.compose.foundation.layout.heightIn; import androidx.compose.foundation.layout.padding; import androidx.compose.foundation.layout.size; import androidx.compose.foundation.rememberScrollState; import androidx.compose.foundation.shape.CircleShape; import androidx.compose.foundation.shape.RoundedCornerShape; import androidx.compose.foundation.verticalScroll; import androidx.compose.material3.AssistChip; import androidx.compose.material3.AssistChipDefaults; import androidx.compose.material3.ExperimentalMaterial3Api; import androidx.compose.material3.FilledTonalButton; import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton; import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton; import androidx.compose.material3.Text; import androidx.compose.material3.rememberModalBottomSheetState; import androidx.compose.runtime.Composable; import androidx.compose.runtime.LaunchedEffect; import androidx.compose.runtime.getValue; import androidx.compose.runtime.key; import androidx.compose.runtime.mutableFloatStateOf; import androidx.compose.runtime.mutableStateMapOf; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.remember; import androidx.compose.runtime.rememberCoroutineScope; import androidx.compose.runtime.rememberUpdatedState; import androidx.compose.runtime.setValue; import androidx.compose.ui.Alignment; import androidx.compose.ui.Modifier; import androidx.compose.ui.draw.clip; import androidx.compose.ui.graphics.graphicsLayer; import androidx.compose.ui.input.pointer.pointerInput; import androidx.compose.ui.layout.onSizeChanged; import androidx.compose.ui.platform.LocalContext; import androidx.compose.ui.platform.LocalDensity; import androidx.compose.ui.res.painterResource; import androidx.compose.ui.text.font.FontWeight; import androidx.compose.ui.text.style.TextOverflow; import androidx.compose.ui.unit.dp; import androidx.compose.ui.zIndex; import ai.pebble.android.data.ClusterStatus; import ai.pebble.android.data.HubException; import ai.pebble.android.data.MeshPeerItem; import ai.pebble.android.data.OwnerAuthCredentials; import ai.pebble.android.data.OwnerAuthExecutionResult; import ai.pebble.android.data.OwnerAuthPromptHelper; import ai.pebble.android.data.OwnerAuthProtocol; import ai.pebble.android.data.OwnerAuthStrings; import ai.pebble.android.data.PairedMeshDevice; import ai.pebble.android.data.PebbleStore; import ai.pebble.android.data.SyncConflictDetail; import ai.pebble.android.data.countOnlineExecutableHosts; import ai.pebble.android.data.errText; import ai.pebble.android.data.executeWithPlanAOwnerAuth; import ai.pebble.android.data.leaveMeshNetwork; import ai.pebble.android.data.refreshPairedMeshDevices; import ai.pebble.android.data.revokePairedMeshDevice
import ai.pebble.android.ui.theme.CardDivider; import ai.pebble.android.ui.theme.ConfirmItem; import ai.pebble.android.ui.theme.LocalPalette; import ai.pebble.android.ui.theme.MonoFont; import ai.pebble.android.ui.theme.OwnerPinFallbackDialog; import ai.pebble.android.ui.theme.PebbleDimens; import ai.pebble.android.ui.theme.PebbleFont; import ai.pebble.android.ui.theme.PebbleIcons; import ai.pebble.android.ui.theme.SectionCard; import ai.pebble.android.ui.theme.SectionHeader; import ai.pebble.android.ui.theme.StatusIndicator; import kotlinx.coroutines.CancellationException; import kotlinx.coroutines.launch
@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class) @Composable
fun DevicesMatrixCard(store: PebbleStore, onOpenDesktop: (String) -> Unit, onError: (String) -> Unit, onSaved: (String) -> Unit, onConfirm: (ConfirmItem) -> Unit, focusPeerId: String? = null, onConsumeFocusPeer: (() -> Unit)? = null, onPeersUpdated: ((List<MeshPeerItem>) -> Unit)? = null, onManageHarnesses: ((String) -> Unit)? = null, onMeshLeft: (() -> Unit)? = null) {
    val p = LocalPalette.current; val context = LocalContext.current; val density = LocalDensity.current; val scope = rememberCoroutineScope(); var selectedPeerId by remember { mutableStateOf<String?>(null) }; var showConflicts by remember { mutableStateOf(false) }; var showJoinWizard by remember { mutableStateOf(false) }; var busy by remember { mutableStateOf(false) }; var autoOrderOverride by remember { mutableStateOf<List<MeshPeerItem>?>(null) }; var draggedPeerId by remember { mutableStateOf<String?>(null) }; var dragOffsetY by remember { mutableFloatStateOf(0f) }; val rowHeights = remember { mutableStateMapOf<String, Int>() }; val rowGapPx = with(density) { 8.dp.roundToPx() }
    var pendingPinFallbackAction by remember { mutableStateOf<(suspend (Map<String, String>) -> Unit)?>(null) }
    var pinFallbackError by remember { mutableStateOf("") }
    var pinFallbackBusy by remember { mutableStateOf(false) }
    val authenticator = remember(context) { OwnerAuthPromptHelper.defaultAuthenticator(context) }

    fun runSensitiveDeviceAction(
        action: String,
        subtitle: String,
        execute: suspend (Map<String, String>) -> Unit,
    ) {
        if (busy || pinFallbackBusy) return
        busy = true
        onError("")
        onSaved("")
        val promptTitle = OwnerAuthStrings.resolve(context, store.resolvedLang, R.string.owner_auth_prompt_title)
        val cancelLabel = store.t("cancel")
        scope.launch {
            try {
                when (
                    val res = executeWithPlanAOwnerAuth(
                        action = action,
                        title = promptTitle,
                        subtitle = subtitle,
                        cancelLabel = cancelLabel,
                        authenticator = authenticator,
                        localErrorMessage = { OwnerAuthStrings.errorMessageForLocalResult(context, store.resolvedLang, it) },
                        throwableErrorMessage = { OwnerAuthStrings.errorMessageForThrowable(context, store.resolvedLang, it, store.t("opFailed")) },
                        block = execute,
                    )
                ) {
                    is OwnerAuthExecutionResult.Success -> Unit
                    is OwnerAuthExecutionResult.NeedsPinFallback -> {
                        pendingPinFallbackAction = execute
                        pinFallbackError = res.message
                    }
                    is OwnerAuthExecutionResult.Failed -> {
                        onError(res.message)
                    }
                }
            } catch (ce: CancellationException) {
                throw ce
            } finally {
                busy = false
            }
        }
    }

    LaunchedEffect(store.isConnected) {
        if (store.isConnected) {
            runCatching { store.refreshClusterStatus() }
            runCatching { store.refreshSyncConflicts(diff = false) }
            runCatching { store.refreshPairedMeshDevices() }
        } else {
            store.clusterStatus = null
            autoOrderOverride = null
        }
    }
    val cluster: ClusterStatus? = store.clusterStatus; val peers = remember(cluster, store.activeServer, store.online, store.nodes, store.langRevision) { resolveMeshPeers(cluster, store) }; LaunchedEffect(peers) { onPeersUpdated?.invoke(peers) }
    LaunchedEffect(focusPeerId, peers) {
        val want = focusPeerId?.trim().orEmpty()
        if (want.isNotEmpty() && peers.isNotEmpty()) {
            val match = peers.firstOrNull { it.id == want || it.name == want || (want == "local" && it.isSelf) }
            if (match != null) {
                selectedPeerId = match.id
                onConsumeFocusPeer?.invoke()
            }
        }
    }
    val onlineExecutableHostCount = remember(peers) { countOnlineExecutableHosts(peers) }
    val baseAutoPeers = remember(peers) { peers.filter { it.scheduleMode == "auto" } }; val autoPeers = remember(baseAutoPeers, autoOrderOverride) { val override = autoOrderOverride ?: return@remember baseAutoPeers; val byId = baseAutoPeers.associateBy { it.id }; val ordered = override.mapNotNull { byId[it.id] }; val seen = ordered.map { it.id }.toSet(); ordered + baseAutoPeers.filter { it.id !in seen } }
    val onDemandPeers = remember(peers) { peers.filter { it.scheduleMode == "on_demand" } }; val clientOnlyPeers = remember(peers) { peers.filter { it.scheduleMode == "client_only" } }; val latestBaseAutoPeers by rememberUpdatedState(baseAutoPeers); val latestAutoPeers by rememberUpdatedState(autoPeers); val latestOnDemandPeers by rememberUpdatedState(onDemandPeers); val conflictCount = maxOf(cluster?.conflicts?.count { it.status != "resolved" } ?: 0, store.syncConflicts.count { it.status != "resolved" }); val incompatibleCount = peers.count { it.compatStatus == "incompatible" }; val offlineMode = cluster?.offline == true || cluster?.roleState == "offline_local"; val selfPeer = peers.firstOrNull { it.isSelf }; val selfVersion = cluster?.version?.takeIf { it.isNotBlank() } ?: selfPeer?.version.orEmpty(); val selfCanUpdate = selfPeer?.selfBundleSupported ?: (store.updateStatus?.selfUpdateSupported == true); fun submitAutoOrder(ids: List<String>, onDemandIds: List<String>) { if (busy) return; busy = true; onError(""); onSaved(""); scope.launch { try { store.reorderMeshDevices(ids, onDemandDevices = onDemandIds); autoOrderOverride = null; onSaved(store.t("meshOrderSaved")) } catch (e: Throwable) { autoOrderOverride = null; onError(errText(e, store.t("saveFailed"))) } finally { busy = false } } }
    fun moveAutoPeer(peerId: String, delta: Int) { val ids = autoPeers.map { it.id }.toMutableList(); val idx = ids.indexOf(peerId); val next = idx + delta; if (idx < 0 || next !in ids.indices) return; val moved = ids.removeAt(idx); ids.add(next, moved); submitAutoOrder(ids, onDemandPeers.map { it.id }) }; fun changeScheduleMode(peerId: String, mode: String) { if (busy) return; busy = true; onError(""); onSaved(""); scope.launch { try { store.setPeerScheduleMode(peerId, mode); autoOrderOverride = null; onSaved(store.t("settingsSaved")) } catch (e: Throwable) { onError(errText(e, store.t("saveFailed"))) } finally { busy = false } } }
    fun handleDragDelta(peerId: String, dy: Float) { dragOffsetY += dy; val list = (autoOrderOverride ?: latestAutoPeers).toMutableList(); while (true) { val curIdx = list.indexOfFirst { it.id == peerId }; if (curIdx < 0) break; if (dragOffsetY > 0f && curIdx < list.lastIndex) { val nextId = list[curIdx + 1].id; val step = ((rowHeights[nextId] ?: 160).coerceAtLeast(96) + rowGapPx).toFloat(); if (dragOffsetY > step * 0.55f) { val moved = list.removeAt(curIdx); list.add(curIdx + 1, moved); autoOrderOverride = list.toList(); dragOffsetY -= step; continue } }; if (dragOffsetY < 0f && curIdx > 0) { val prevId = list[curIdx - 1].id; val step = ((rowHeights[prevId] ?: 160).coerceAtLeast(96) + rowGapPx).toFloat(); if (dragOffsetY < -step * 0.55f) { val moved = list.removeAt(curIdx); list.add(curIdx - 1, moved); autoOrderOverride = list.toList(); dragOffsetY += step; continue } }; break } }
    SectionHeader(
        title = store.t("meshDevicesTitle"),
        trailing = {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                if (conflictCount > 0) {
                    AssistChip(onClick = { showConflicts = true; scope.launch { runCatching { store.refreshSyncConflicts(diff = true) } } }, label = { Text(text = store.t("devicesConflictBanner", mapOf("n" to conflictCount)), fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold) }, colors = AssistChipDefaults.assistChipColors(containerColor = p.pink, labelColor = p.pinkInk), border = null)
                }
                IconButton(
                    enabled = !busy,
                    onClick = { if (busy) return@IconButton; busy = true; scope.launch { runCatching { store.syncClusterNow(); store.refreshClusterStatus(); store.refreshSyncConflicts(diff = false); onSaved(store.t("devicesSyncDone")) }.onFailure { onError(errText(it, store.t("opFailed"))) }; busy = false } },
                ) { Icon(painter = painterResource(PebbleIcons.Refresh), contentDescription = store.t("devicesSyncNow"), tint = p.text2, modifier = Modifier.size(18.dp)) }
            }
        },
    )
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) { Unit;
            val meshInfo = cluster?.mesh ?: store.meshStatus ?: store.settings?.mesh; val onlineCount = peers.count { it.online }
            val meshStatusText = when {
                meshInfo?.enabled == true -> store.t("meshEncryptedLabel")
                offlineMode -> store.t("devicesRunningOffline")
                else -> store.t("online")
            }
            Row(modifier = Modifier .fillMaxWidth() .clip(RoundedCornerShape(10.dp)) .background(p.s1) .padding(horizontal = 12.dp, vertical = 8.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) { Unit;
                Box(
                    modifier = Modifier.size(8.dp).clip(CircleShape).background(
                            when {
                                meshInfo?.enabled == true -> p.sageInk
                                offlineMode -> p.danger
                                else -> p.mute
                            },
                        ),
                )
                Text(text = store.t("meshSummaryStrip", mapOf("online" to onlineCount, "total" to peers.size, "status" to meshStatusText)), color = p.text, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
                meshInfo?.peerId?.trim()?.takeIf { it.isNotEmpty() }?.let { pid -> Text(text = pid.take(8), color = p.mute, fontSize = PebbleFont.caption, fontFamily = MonoFont, maxLines = 1, overflow = TextOverflow.Ellipsis) }
            }
            if (offlineMode) { Row(modifier = Modifier .fillMaxWidth() .clip(RoundedCornerShape(10.dp)) .background(p.s1) .padding(horizontal = 12.dp, vertical = 8.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) { Unit; Icon(painterResource(PebbleIcons.Warning), contentDescription = null, tint = p.busyInk, modifier = Modifier.size(16.dp)); Text(text = store.t("devicesRunningOffline"), color = p.text2, fontSize = PebbleFont.caption, modifier = Modifier.weight(1f)) } }; if (incompatibleCount > 0) { Row(modifier = Modifier .fillMaxWidth() .clip(RoundedCornerShape(10.dp)) .background(p.s1) .padding(horizontal = 12.dp, vertical = 8.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) { Unit; Icon(painterResource(PebbleIcons.Warning), contentDescription = null, tint = p.danger, modifier = Modifier.size(16.dp)); Text(text = store.t("devicesCompatBanner", mapOf("n" to incompatibleCount)), color = p.danger, fontSize = PebbleFont.caption, modifier = Modifier.weight(1f)) } }
            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Text(text = store.t("meshAutoScheduleGroup"), color = p.mute, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold)
                if (autoPeers.isEmpty()) { Text(text = store.t("noRemoteNodes"), color = p.mute, fontSize = PebbleFont.secondary, modifier = Modifier .fillMaxWidth() .clip(PebbleDimens.rowShape) .background(p.s1) .padding(12.dp)) } else { Unit;
                    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        autoPeers.forEachIndexed { idx, peer ->
                            key(peer.id) {
                                val isDragging = draggedPeerId == peer.id; val shape = RoundedCornerShape(12.dp)
                                Row(modifier = Modifier.fillMaxWidth().onSizeChanged { rowHeights[peer.id] = it.height } .zIndex(if (isDragging) 1f else 0f) .graphicsLayer { translationY = if (isDragging) dragOffsetY else 0f; alpha = if (isDragging) 0.92f else 1f } .clip(shape).background(p.page).border(0.5.dp, if (isDragging) p.accent else p.s2, shape), verticalAlignment = Alignment.CenterVertically) { Unit;
                                    Box(
                                        modifier = Modifier.size(48.dp)
                                            .pointerInput(peer.id, autoPeers.size, busy) {
                                                if (autoPeers.size <= 1 || busy) return@pointerInput
                                                detectDragGestures(onDragStart = { draggedPeerId = peer.id; dragOffsetY = 0f; if (autoOrderOverride == null) { autoOrderOverride = latestAutoPeers } }, onDragEnd = { val finalIds = autoOrderOverride?.map { it.id }; val currentIds = latestBaseAutoPeers.map { it.id }; draggedPeerId = null; dragOffsetY = 0f; if (finalIds != null && finalIds != currentIds) { submitAutoOrder(finalIds, latestOnDemandPeers.map { it.id }) } else { autoOrderOverride = null } }, onDragCancel = { draggedPeerId = null; dragOffsetY = 0f; autoOrderOverride = null }, onDrag = { change, dragAmount -> change.consume(); handleDragDelta(peer.id, dragAmount.y) })
                                            },
                                        contentAlignment = Alignment.Center,
                                    ) { Icon(painter = painterResource(PebbleIcons.SwapVert), contentDescription = store.t("meshDevicesTitle"), tint = p.mute, modifier = Modifier.size(18.dp)) }
                                    Row(
                                        modifier = Modifier.weight(1f).heightIn(min = 48.dp)
                                            .clickable { selectedPeerId = peer.id }
                                            .padding(end = 10.dp, top = 8.dp, bottom = 8.dp),
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                                    ) { Unit; Text(text = "#${idx + 1}", color = if (peer.online) p.text2 else p.mute, fontSize = PebbleFont.caption, fontFamily = MonoFont, fontWeight = FontWeight.Medium); PeerRowBody(store = store, cluster = cluster, peer = peer, modifier = Modifier.weight(1f)) }
                                }
                            }
                        }
                    }
                }
            }
            if (onDemandPeers.isNotEmpty()) {
                CardDivider()
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Text(text = store.t("meshOnDemandGroup"), color = p.mute, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold)
                    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        onDemandPeers.forEach { peer -> val shape = RoundedCornerShape(12.dp)
                            Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) { Unit;
                                Row(
                                    modifier = Modifier.weight(1f).heightIn(min = 48.dp).clip(shape).background(p.page).border(0.5.dp, p.s2, shape)
                                        .clickable { selectedPeerId = peer.id }
                                        .padding(horizontal = 10.dp, vertical = 8.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                ) { PeerRowBody(store = store, cluster = cluster, peer = peer, modifier = Modifier.weight(1f)) }
                                OutlinedButton(enabled = !busy, onClick = { changeScheduleMode(peer.id, "auto") }, modifier = Modifier.heightIn(min = 48.dp), contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp)) { Text(text = store.t("meshMoveToAuto"), color = p.text, fontSize = PebbleFont.caption) }
                            }
                        }
                    }
                }
            }
            val pairedDevices = remember(store.pairedMeshDevices) { store.pairedMeshDevices.filterNot { it.revoked } }
            if (clientOnlyPeers.isNotEmpty() || cluster?.mobileClients.orEmpty().isNotEmpty() || pairedDevices.isNotEmpty()) {
                CardDivider()
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    if (clientOnlyPeers.isNotEmpty() || cluster?.mobileClients.orEmpty().isNotEmpty()) {
                        FlowRow(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                            Text(text = store.t("meshMobileCompanions"), color = p.mute, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold, modifier = Modifier.align(Alignment.CenterVertically))
                            clientOnlyPeers.forEach { peer ->
                                OutlinedButton(onClick = { selectedPeerId = peer.id }, modifier = Modifier.heightIn(min = 48.dp), contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp)) {
                                    Text(text = "${peer.name.ifBlank { peer.id }} · ${store.t("meshScheduleClientOnly")}", color = if (peer.online) p.sageInk else p.mute, fontSize = PebbleFont.caption)
                                }
                            }
                            cluster?.mobileClients.orEmpty().forEach { m -> Text(m.name, color = p.text2, fontSize = PebbleFont.caption) }
                        }
                    }
                    if (pairedDevices.isNotEmpty()) {
                        val pairedTitle = remember(store.resolvedLang) { OwnerAuthStrings.resolve(context, store.resolvedLang, R.string.mesh_paired_devices_title) }
                        val revokeBtnLabel = remember(store.resolvedLang) { OwnerAuthStrings.resolve(context, store.resolvedLang, R.string.mesh_device_revoke_btn) }
                        Text(text = pairedTitle, color = p.mute, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold)
                        Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                            pairedDevices.forEach { dev: PairedMeshDevice ->
                                val devLabel = dev.displayLabel
                                Row(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .clip(RoundedCornerShape(10.dp))
                                        .background(p.page)
                                        .border(0.5.dp, p.s2, RoundedCornerShape(10.dp))
                                        .padding(horizontal = 10.dp, vertical = 6.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    Box(
                                        modifier = Modifier
                                            .size(8.dp)
                                            .clip(CircleShape)
                                            .background(if (dev.connected) p.sageInk else p.s2),
                                    )
                                    Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                        Text(
                                            text = devLabel,
                                            color = p.text,
                                            fontSize = PebbleFont.secondary,
                                            fontWeight = FontWeight.Medium,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                        val platText = dev.platform.trim()
                                        if (platText.isNotEmpty()) {
                                            Text(text = platText, color = p.mute, fontSize = PebbleFont.caption, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                        }
                                    }
                                    OutlinedButton(
                                        enabled = !busy && !pinFallbackBusy,
                                        onClick = {
                                            val confirmTitle = OwnerAuthStrings.resolve(context, store.resolvedLang, R.string.mesh_device_revoke_confirm_title, devLabel)
                                            val confirmDesc = OwnerAuthStrings.resolve(context, store.resolvedLang, R.string.mesh_device_revoke_confirm_desc)
                                            val authSubtitle = OwnerAuthStrings.resolve(context, store.resolvedLang, R.string.owner_auth_reason_mesh_device_revoke, devLabel)
                                            val doneToast = OwnerAuthStrings.resolve(context, store.resolvedLang, R.string.mesh_device_revoked_toast, devLabel)
                                            onConfirm(
                                                ConfirmItem(
                                                    title = confirmTitle,
                                                    message = confirmDesc,
                                                    destructive = true,
                                                ) {
                                                    runSensitiveDeviceAction(
                                                        action = OwnerAuthProtocol.ACTION_MESH_DEVICE_REVOKE,
                                                        subtitle = authSubtitle,
                                                    ) { headers ->
                                                        store.revokePairedMeshDevice(dev.id, ownerAuthHeaders = headers)
                                                        onSaved(doneToast)
                                                    }
                                                },
                                            )
                                        },
                                        modifier = Modifier.heightIn(min = 48.dp),
                                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                                    ) {
                                        Text(text = revokeBtnLabel, color = p.danger, fontSize = PebbleFont.caption)
                                    }
                                }
                            }
                        }
                    }
                }
            }
            CardDivider()
            FlowRow(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End), verticalArrangement = Arrangement.spacedBy(8.dp)) { Unit;
                val tsOn = store.hostTailscale?.state == "running"; val tcOn = store.tailcat?.state == "ready"
                val routeText = when {
                    tsOn -> "Tailscale"
                    tcOn -> "Tailcat"
                    else -> store.t("httpLan")
                }
                Text(routeText, color = p.mute, fontSize = PebbleFont.caption, modifier = Modifier.align(Alignment.CenterVertically).padding(end = 4.dp))
                OutlinedButton(
                    enabled = !busy,
                    onClick = {
                        onConfirm(ConfirmItem(title = store.t("meshLeaveConfirmTitle"), message = store.t("meshLeaveConfirmDesc"), destructive = true) {
                            busy = true; onError(""); onSaved("")
                            scope.launch {
                                runCatching {
                                    store.leaveMeshNetwork()
                                    onMeshLeft?.invoke()
                                    onSaved(store.t("meshLeftToast"))
                                }.onFailure { onError(errText(it, store.t("opFailed"))) }
                                busy = false
                            }
                        })
                    },
                    contentPadding = PaddingValues(horizontal = 14.dp, vertical = 10.dp),
                    modifier = Modifier.heightIn(min = 48.dp),
                ) { Text(text = store.t("meshLeaveBtn"), color = p.danger, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium) }
                FilledTonalButton(onClick = { showJoinWizard = true }, contentPadding = PaddingValues(horizontal = 16.dp, vertical = 10.dp), modifier = Modifier.heightIn(min = 48.dp)) { Text(text = store.t("clusterJoinBtn"), color = p.text, fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold) }
            }
        }
    }
    val liveSelectedPeer = selectedPeerId?.let { targetId -> peers.firstOrNull { it.id == targetId } }
    if (liveSelectedPeer != null) {
        val autoIdx = autoPeers.indexOfFirst { it.id == liveSelectedPeer.id }
        PeerDetailSheet(
            store = store,
            peer = liveSelectedPeer,
            autoIndex = autoIdx,
            autoTotal = autoPeers.size,
            onlineExecutableHostCount = onlineExecutableHostCount,
            selfVersion = selfVersion,
            selfCanUpdate = selfCanUpdate,
            minPeerVersion = cluster?.minPeerVersion,
            minNodeVersion = cluster?.minNodeVersion,
            busy = busy,
            onDismiss = { selectedPeerId = null },
            onMoveAutoPeer = { id, delta -> moveAutoPeer(id, delta) },
            onChangeScheduleMode = { id, mode -> changeScheduleMode(id, mode) },
            onOpenDesktop = { target -> onOpenDesktop(target) },
            onManageHarnesses = onManageHarnesses,
            onPullUpdate = { targetPeer -> val peerVer = targetPeer.version?.trim().orEmpty(); busy = true; scope.launch { store.applyUpdate(fromPeer = targetPeer.id); val st = store.updateStatus; if (st?.state == "error") { onError(st.error?.takeIf { it.isNotBlank() } ?: store.t("updateErrApply")) } else { onSaved(store.t("devicesPullUpdateStarted", mapOf("version" to peerVer, "host" to targetPeer.name.ifBlank { targetPeer.id }))); runCatching { store.refreshClusterStatus() } }; busy = false } },
            onRemovePeer = { targetPeer ->
                val hid = targetPeer.id
                val hostLabel = targetPeer.name.ifBlank { targetPeer.id }
                val authSubtitle = OwnerAuthStrings.resolve(context, store.resolvedLang, R.string.owner_auth_reason_cluster_host_remove, hostLabel)
                onConfirm(
                    ConfirmItem(
                        title = store.t("devicesRemoveHostConfirmTitle", mapOf("name" to hostLabel)),
                        message = store.t("devicesRemoveHostConfirmDesc"),
                        destructive = true,
                    ) {
                        runSensitiveDeviceAction(
                            action = OwnerAuthProtocol.ACTION_CLUSTER_HOST_REMOVE,
                            subtitle = authSubtitle,
                        ) { headers ->
                            store.removeClusterHost(hid, confirmLocalAuth = true, ownerAuthHeaders = headers)
                            runCatching { store.refreshClusterStatus() }
                            selectedPeerId = null
                            onSaved(store.t("devicesRemoved"))
                        }
                    },
                )
            },
            onSaved = onSaved,
        )
    }
    if (showConflicts) {
        val visibleConflicts = store.syncConflicts.filter { it.status != "resolved" }.ifEmpty { cluster?.conflicts.orEmpty().filter { it.status != "resolved" } }
        ModalBottomSheet(onDismissRequest = { showConflicts = false }, sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true), containerColor = p.card) {
            Column(modifier = Modifier .fillMaxWidth() .verticalScroll(rememberScrollState()) .padding(horizontal = 20.dp, vertical = 12.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) { Unit;
                Text(text = store.t("devicesConflictTitle"), color = p.text, fontSize = PebbleFont.title, fontWeight = FontWeight.Bold)
                if (visibleConflicts.isEmpty()) { Text(store.t("devicesNoConflicts"), color = p.text2, fontSize = PebbleFont.body) } else {
                    visibleConflicts.forEach { item -> ConflictItemCard(store = store, item = item, busy = busy, onResolve = { action -> scope.launch { runCatching { store.resolveSyncConflict(item.conflictId, action); store.refreshSyncConflicts(diff = true); store.refreshClusterStatus(); onSaved(store.t("devicesConflictResolved")) }.onFailure { onError(errText(it, store.t("opFailed"))) } } })
                    }
                }
                Spacer(Modifier.height(16.dp))
            }
        }
    }
    if (showJoinWizard) {
        ModalBottomSheet(onDismissRequest = { showJoinWizard = false }, sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true), containerColor = p.page) {
            ClusterJoinWizardSheet(store = store, onDismiss = { showJoinWizard = false }, onJoined = { msg -> showJoinWizard = false; onSaved(msg) })
        }
    }
    val pinAction = pendingPinFallbackAction
    if (pinAction != null) {
        OwnerPinFallbackDialog(
            lang = store.resolvedLang,
            cancelText = store.t("cancel"),
            busy = pinFallbackBusy,
            errorMessage = pinFallbackError,
            onDismiss = {
                pendingPinFallbackAction = null
                pinFallbackError = ""
                pinFallbackBusy = false
            },
            onSubmit = { pin ->
                if (pinFallbackBusy) return@OwnerPinFallbackDialog
                pinFallbackBusy = true
                pinFallbackError = ""
                scope.launch {
                    try {
                        pinAction(OwnerAuthCredentials.HostPin(pin).toHeaders())
                        pendingPinFallbackAction = null
                        pinFallbackError = ""
                    } catch (ce: CancellationException) {
                        throw ce
                    } catch (err: Throwable) {
                        val code = (err as? HubException)?.code.orEmpty()
                        val msg = OwnerAuthStrings.errorMessageForThrowable(context, store.resolvedLang, err, store.t("opFailed"))
                        if (OwnerAuthProtocol.isPinFallbackCode(code)) {
                            pinFallbackError = msg
                        } else {
                            pendingPinFallbackAction = null
                            pinFallbackError = ""
                            onError(msg)
                        }
                    } finally {
                        pinFallbackBusy = false
                    }
                }
            },
        )
    }
}
internal fun isActiveUpdateState(state: String?): Boolean =
    state == "downloading" ||
        state == "verifying" ||
        state == "waiting_idle" ||
        state == "draining" ||
        state == "restarting"
@Composable private fun PeerRowBody(store: PebbleStore, cluster: ClusterStatus?, peer: MeshPeerItem, modifier: Modifier = Modifier) { Unit;
    val p = LocalPalette.current
    Row(modifier = modifier, verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Box(modifier = Modifier .size(8.dp) .clip(CircleShape) .background(if (peer.online) p.sageInk else p.s2))
        Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) { Unit; Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) { Text(text = peer.name.ifBlank { peer.id }, color = p.text, fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f, fill = false)) }; Text(text = peerSubtitleText(store, cluster, peer), color = if (peer.compatStatus == "incompatible") p.danger else p.mute, fontSize = PebbleFont.caption, maxLines = 1, overflow = TextOverflow.Ellipsis) }
        val bots = peer.activeBots.orEmpty(); if (bots.isNotEmpty()) { StatusIndicator(text = bots[0].name?.takeIf { it.isNotBlank() } ?: bots[0].id, color = p.sageInk) } else if (!peer.online) { Text(store.t("offline"), color = p.mute, fontSize = PebbleFont.caption) }; Icon(painter = painterResource(PebbleIcons.ChevronRight), contentDescription = null, tint = p.mute, modifier = Modifier.size(16.dp))
    }
}
private fun peerSubtitleText(store: PebbleStore, cluster: ClusterStatus?, peer: MeshPeerItem): String { if (peer.compatStatus == "incompatible") { val min = peer.requiredVersion?.takeIf { it.isNotBlank() } ?: if (peer.sourceKind == "node") cluster?.minNodeVersion.orEmpty() else cluster?.minPeerVersion.orEmpty(); return if (peer.compatReason == "local_version_too_old") { store.t("devicesCompatIncompatibleLocal", mapOf("min" to min)) } else { store.t("devicesCompatIncompatiblePeer", mapOf("min" to min)) } }; if (peer.compatStatus == "outdated") { return store.t("devicesCompatOutdated") }; val osArch = listOfNotNull(peer.os?.takeIf { it.isNotBlank() }, peer.arch?.takeIf { it.isNotBlank() }).joinToString("/"); val ver = peer.version?.trim()?.takeIf { it.isNotEmpty() }?.let { "v$it" }.orEmpty(); val parts = listOf(osArch, ver).filter { it.isNotBlank() }; return if (parts.isNotEmpty()) parts.joinToString(" · ") else store.t(if (peer.online) "online" else "offline") }
internal fun resolveMeshPeers(cluster: ClusterStatus?, store: PebbleStore): List<MeshPeerItem> {
    val direct = cluster?.peers.orEmpty(); if (direct.isNotEmpty()) { return direct }; val out = mutableListOf<MeshPeerItem>(); val seen = mutableSetOf<String>(); var rank = 1; val rawHosts = cluster?.hosts.orEmpty(); val fallbackHostId = cluster?.selfHostId?.takeIf { it.isNotBlank() } ?: store.effectiveSelfHostId; val hosts = if (rawHosts.isNotEmpty()) { rawHosts } else if (fallbackHostId.isNotBlank()) { listOf(ai.pebble.android.data.ClusterHostView(hostId = fallbackHostId, name = store.effectiveSelfDeviceName.ifBlank { fallbackHostId }, priority = 1, rank = 1, isSelf = true, roleState = "active", online = store.online)) } else { emptyList() }
    for (h in hosts) {
        val cleanId = h.hostId.trim(); if (cleanId.isEmpty() || !seen.add(cleanId.lowercase())) continue; val tier = h.priorityTier?.trim()?.lowercase().orEmpty()
        val mode = when (tier) {
            "on_demand" -> "on_demand"
            "client_only" -> "client_only"
            else -> "auto"
        }
        out += MeshPeerItem(id = cleanId, name = h.name.ifBlank { cleanId }, isSelf = h.isSelf, online = h.online, os = h.os, arch = h.arch, version = h.version, commit = h.commit, installKind = h.installKind, minPeerVersion = h.minPeerVersion, updateState = h.updateState, selfBundleSupported = h.selfBundleSupported, compatStatus = h.compatStatus, compatReason = h.compatReason, requiredVersion = h.requiredVersion, scheduleMode = mode, scheduleRank = if (mode == "auto") rank else 0, priorityTier = h.priorityTier, priorityWeight = h.priorityWeight, allowPeerView = h.allowPeerView, allowPeerControl = h.allowPeerControl, allowPeerIntranet = h.allowPeerIntranet, desktopTarget = "host:$cleanId", sourceKind = "host", canRemove = !h.isSelf, restrictWorkspaces = h.restrictWorkspaces, permissions = h.permissions, maxPermissionMode = h.maxPermissionMode, activeBots = h.activeBots, lastSyncAt = h.lastSyncAt); if (mode == "auto") rank += 1
    }
    for (n in cluster?.nodes.orEmpty()) {
        val cleanId = n.id.trim(); if (cleanId.isEmpty() || !seen.add(cleanId.lowercase())) continue; val tier = n.priorityTier?.trim()?.lowercase().orEmpty()
        val mode = when (tier) {
            "on_demand" -> "on_demand"
            "client_only" -> "client_only"
            else -> "auto"
        }
        val hasDesk = n.permissions.orEmpty().contains("desktop"); out += MeshPeerItem(id = cleanId, name = n.displayName, isSelf = false, online = n.online, os = n.os, arch = n.arch, version = n.version, installKind = n.installKind, updateState = n.updateState, compatStatus = n.compatStatus, compatReason = n.compatReason, requiredVersion = n.requiredVersion, scheduleMode = mode, scheduleRank = if (mode == "auto") rank else 0, priorityTier = n.priorityTier, priorityWeight = n.priorityWeight, onBattery = n.onBattery, activeTaskCount = n.activeTaskCount, rttMs = n.rttMs, allowPeerView = hasDesk, allowPeerControl = hasDesk, desktopTarget = cleanId, sourceKind = "node", canRemove = false, workspaces = n.workspaces, restrictWorkspaces = n.restrictWorkspaces, permissions = n.permissions, maxPermissionMode = n.maxPermissionMode, activeBots = n.activeBots); if (mode == "auto") rank += 1
    }
    return out
}
@OptIn(ExperimentalLayoutApi::class) @Composable
private fun ConflictItemCard(store: PebbleStore, item: SyncConflictDetail, busy: Boolean, onResolve: (String) -> Unit) {
    val p = LocalPalette.current; val shape = RoundedCornerShape(12.dp)
    val winnerHost = item.winnerHost?.trim().orEmpty()
    val winnerLabel = if (winnerHost.isNotEmpty()) store.t("devicesConflictWinner", mapOf("host" to winnerHost)) else store.t("devicesConflictLocal")
    val copyHost = item.conflictHost?.trim()?.takeIf { it.isNotEmpty() } ?: item.remoteHost?.trim()?.takeIf { it.isNotEmpty() } ?: "peer"
    val copyMissing = item.conflictMissing == true
    Column(modifier = Modifier .fillMaxWidth() .clip(shape) .background(p.s1) .padding(12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Text(text = item.path, color = p.text, fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold, fontFamily = MonoFont)
        Column(modifier = Modifier.fillMaxWidth().clip(RoundedCornerShape(8.dp)).background(p.page).padding(10.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
            Text(text = winnerLabel, color = p.text2, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold)
            Text(text = item.localPreview?.takeIf { it.isNotBlank() }?.take(240) ?: "—", color = p.text, fontSize = PebbleFont.caption, fontFamily = MonoFont, maxLines = 4, overflow = TextOverflow.Ellipsis)
        }
        Column(modifier = Modifier.fillMaxWidth().clip(RoundedCornerShape(8.dp)).background(p.page).padding(10.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
            Text(text = store.t("devicesConflictRemote", mapOf("host" to copyHost)), color = p.text2, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold)
            if (copyMissing) {
                Text(text = store.t("devicesConflictCopyMissing"), color = p.danger, fontSize = PebbleFont.caption)
            } else {
                Text(text = item.conflictPreview?.takeIf { it.isNotBlank() }?.take(240) ?: "—", color = p.text, fontSize = PebbleFont.caption, fontFamily = MonoFont, maxLines = 4, overflow = TextOverflow.Ellipsis)
            }
        }
        FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
            OutlinedButton(enabled = !busy, onClick = { onResolve("keep_local") }, modifier = Modifier.heightIn(min = 48.dp), contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp)) { Text(store.t("devicesKeepLocal"), fontSize = PebbleFont.caption, color = p.text) }
            OutlinedButton(enabled = !busy && !copyMissing, onClick = { onResolve("keep_conflict") }, modifier = Modifier.heightIn(min = 48.dp), contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp)) { Text(store.t("devicesKeepConflict"), fontSize = PebbleFont.caption, color = if (copyMissing) p.mute else p.text) }
            OutlinedButton(enabled = !busy, onClick = { onResolve("keep_both") }, modifier = Modifier.heightIn(min = 48.dp), contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp)) { Text(store.t("devicesKeepBoth"), fontSize = PebbleFont.caption, color = p.text) }
        }
    }
}
