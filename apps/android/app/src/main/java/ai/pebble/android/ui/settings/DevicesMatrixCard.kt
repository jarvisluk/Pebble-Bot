package ai.pebble.android.ui.settings

import android.app.KeyguardManager
import android.content.Context
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectDragGestures
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AssistChip
import androidx.compose.material3.AssistChipDefaults
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.zIndex
import ai.pebble.android.data.ClusterStatus
import ai.pebble.android.data.MeshPeerItem
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.SyncConflictDetail
import ai.pebble.android.data.errText
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.ConfirmItem
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.StatusIndicator
import kotlinx.coroutines.launch

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
fun DevicesMatrixCard(
    store: PebbleStore,
    onOpenDesktop: (String) -> Unit,
    onError: (String) -> Unit,
    onSaved: (String) -> Unit,
    onConfirm: (ConfirmItem) -> Unit,
    onPeersUpdated: ((List<MeshPeerItem>) -> Unit)? = null,
    onManageHarnesses: ((String) -> Unit)? = null,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val density = LocalDensity.current
    val scope = rememberCoroutineScope()

    var selectedPeerId by remember { mutableStateOf<String?>(null) }
    var showConflicts by remember { mutableStateOf(false) }
    var showJoinWizard by remember { mutableStateOf(false) }
    var busy by remember { mutableStateOf(false) }
    var autoOrderOverride by remember { mutableStateOf<List<MeshPeerItem>?>(null) }
    var draggedPeerId by remember { mutableStateOf<String?>(null) }
    var dragOffsetY by remember { mutableFloatStateOf(0f) }
    val rowHeights = remember { mutableStateMapOf<String, Int>() }
    var pendingAuthAction by remember { mutableStateOf<(() -> Unit)?>(null) }
    val rowGapPx = with(density) { 8.dp.roundToPx() }

    val keyguardLauncher = rememberLauncherForActivityResult(
        contract = ActivityResultContracts.StartActivityForResult(),
    ) { res ->
        val action = pendingAuthAction
        pendingAuthAction = null
        if (res.resultCode == android.app.Activity.RESULT_OK) {
            action?.invoke()
        }
    }

    fun requireLocalAuthThen(reason: String, onVerified: () -> Unit) {
        val km = context.getSystemService(Context.KEYGUARD_SERVICE) as? KeyguardManager
        @Suppress("DEPRECATION")
        val intent = if (km != null && km.isDeviceSecure) {
            km.createConfirmDeviceCredentialIntent(store.t("meshDevicesTitle"), reason)
        } else {
            null
        }
        if (intent != null) {
            pendingAuthAction = onVerified
            keyguardLauncher.launch(intent)
        } else {
            onVerified()
        }
    }

    LaunchedEffect(store.isConnected) {
        if (store.isConnected) {
            runCatching { store.refreshClusterStatus() }
            runCatching { store.refreshSyncConflicts(diff = false) }
        }
    }

    val cluster: ClusterStatus? = store.clusterStatus
    val peers = remember(cluster, store.activeServer, store.online, store.nodes, store.langRevision) {
        resolveMeshPeers(cluster, store)
    }
    LaunchedEffect(peers) {
        onPeersUpdated?.invoke(peers)
    }
    val baseAutoPeers = remember(peers) { peers.filter { it.scheduleMode == "auto" } }
    val autoPeers = remember(baseAutoPeers, autoOrderOverride) {
        val override = autoOrderOverride ?: return@remember baseAutoPeers
        val byId = baseAutoPeers.associateBy { it.id }
        val ordered = override.mapNotNull { byId[it.id] }
        val seen = ordered.map { it.id }.toSet()
        ordered + baseAutoPeers.filter { it.id !in seen }
    }
    val onDemandPeers = remember(peers) { peers.filter { it.scheduleMode == "on_demand" } }
    val clientOnlyPeers = remember(peers) { peers.filter { it.scheduleMode == "client_only" } }
    val latestBaseAutoPeers by rememberUpdatedState(baseAutoPeers)
    val latestAutoPeers by rememberUpdatedState(autoPeers)
    val latestOnDemandPeers by rememberUpdatedState(onDemandPeers)

    val conflictCount = maxOf(cluster?.conflicts?.count { it.status == "unresolved" } ?: 0, store.syncConflicts.size)
    val incompatibleCount = peers.count { it.compatStatus == "incompatible" }
    val offlineMode = cluster?.offline == true || cluster?.roleState == "offline_local"
    val selfPeer = peers.firstOrNull { it.isSelf }
    val selfVersion = cluster?.version?.takeIf { it.isNotBlank() } ?: selfPeer?.version.orEmpty()
    val selfCanUpdate = selfPeer?.selfBundleSupported ?: (store.updateStatus?.selfUpdateSupported == true)

    fun submitAutoOrder(ids: List<String>, onDemandIds: List<String>) {
        if (busy) return
        busy = true
        onError("")
        onSaved("")
        scope.launch {
            try {
                store.reorderMeshDevices(ids, onDemandDevices = onDemandIds)
                autoOrderOverride = null
                onSaved(store.t("meshOrderSaved"))
            } catch (e: Throwable) {
                autoOrderOverride = null
                onError(errText(e, store.t("saveFailed")))
            } finally {
                busy = false
            }
        }
    }

    fun moveAutoPeer(peerId: String, delta: Int) {
        val ids = autoPeers.map { it.id }.toMutableList()
        val idx = ids.indexOf(peerId)
        val next = idx + delta
        if (idx < 0 || next !in ids.indices) return
        val moved = ids.removeAt(idx)
        ids.add(next, moved)
        submitAutoOrder(ids, onDemandPeers.map { it.id })
    }

    fun changeScheduleMode(peerId: String, mode: String) {
        if (busy) return
        busy = true
        onError("")
        onSaved("")
        scope.launch {
            try {
                store.setPeerScheduleMode(peerId, mode)
                autoOrderOverride = null
                onSaved(store.t("settingsSaved"))
            } catch (e: Throwable) {
                onError(errText(e, store.t("saveFailed")))
            } finally {
                busy = false
            }
        }
    }

    fun handleDragDelta(peerId: String, dy: Float) {
        dragOffsetY += dy
        val list = (autoOrderOverride ?: latestAutoPeers).toMutableList()
        while (true) {
            val curIdx = list.indexOfFirst { it.id == peerId }
            if (curIdx < 0) break
            if (dragOffsetY > 0f && curIdx < list.lastIndex) {
                val nextId = list[curIdx + 1].id
                val step = ((rowHeights[nextId] ?: 160).coerceAtLeast(96) + rowGapPx).toFloat()
                if (dragOffsetY > step * 0.55f) {
                    val moved = list.removeAt(curIdx)
                    list.add(curIdx + 1, moved)
                    autoOrderOverride = list.toList()
                    dragOffsetY -= step
                    continue
                }
            }
            if (dragOffsetY < 0f && curIdx > 0) {
                val prevId = list[curIdx - 1].id
                val step = ((rowHeights[prevId] ?: 160).coerceAtLeast(96) + rowGapPx).toFloat()
                if (dragOffsetY < -step * 0.55f) {
                    val moved = list.removeAt(curIdx)
                    list.add(curIdx - 1, moved)
                    autoOrderOverride = list.toList()
                    dragOffsetY += step
                    continue
                }
            }
            break
        }
    }

    SectionHeader(
        title = store.t("meshDevicesTitle"),
        trailing = {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                if (conflictCount > 0) {
                    AssistChip(
                        onClick = {
                            showConflicts = true
                            scope.launch { runCatching { store.refreshSyncConflicts(diff = true) } }
                        },
                        label = {
                            Text(
                                text = store.t("devicesConflictBanner", mapOf("n" to conflictCount)),
                                fontSize = PebbleFont.caption,
                                fontWeight = FontWeight.SemiBold,
                            )
                        },
                        colors = AssistChipDefaults.assistChipColors(
                            containerColor = p.pink,
                            labelColor = p.pinkInk,
                        ),
                        border = null,
                    )
                }
                IconButton(
                    enabled = !busy,
                    onClick = {
                        if (busy) return@IconButton
                        busy = true
                        scope.launch {
                            runCatching {
                                store.syncClusterNow()
                                store.refreshClusterStatus()
                                store.refreshSyncConflicts(diff = false)
                                onSaved(store.t("devicesSyncDone"))
                            }.onFailure { onError(errText(it, store.t("opFailed"))) }
                            busy = false
                        }
                    },
                ) {
                    Icon(
                        painter = painterResource(PebbleIcons.Refresh),
                        contentDescription = store.t("devicesSyncNow"),
                        tint = p.text2,
                        modifier = Modifier.size(18.dp),
                    )
                }
            }
        },
    )

    SectionCard {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            val meshInfo = cluster?.mesh ?: store.meshStatus ?: store.settings?.mesh
            val onlineCount = peers.count { it.online }
            val meshStatusText = when {
                meshInfo?.enabled == true -> store.t("meshEncryptedLabel")
                offlineMode -> store.t("devicesRunningOffline")
                else -> store.t("online")
            }
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .clip(RoundedCornerShape(10.dp))
                    .background(p.s1)
                    .padding(horizontal = 12.dp, vertical = 8.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Box(
                    modifier = Modifier
                        .size(8.dp)
                        .clip(CircleShape)
                        .background(
                            when {
                                meshInfo?.enabled == true -> p.sageInk
                                offlineMode -> p.danger
                                else -> p.mute
                            },
                        ),
                )
                Text(
                    text = store.t(
                        "meshSummaryStrip",
                        mapOf(
                            "online" to onlineCount,
                            "total" to peers.size,
                            "status" to meshStatusText,
                        ),
                    ),
                    color = p.text,
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f),
                )
                meshInfo?.peerId?.trim()?.takeIf { it.isNotEmpty() }?.let { pid ->
                    Text(
                        text = pid.take(8),
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        fontFamily = MonoFont,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }

            if (offlineMode) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(RoundedCornerShape(10.dp))
                        .background(p.s1)
                        .padding(horizontal = 12.dp, vertical = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Icon(painterResource(PebbleIcons.Warning), contentDescription = null, tint = p.busyInk, modifier = Modifier.size(16.dp))
                    Text(
                        text = store.t("devicesRunningOffline"),
                        color = p.text2,
                        fontSize = PebbleFont.caption,
                        modifier = Modifier.weight(1f),
                    )
                }
            }
            if (incompatibleCount > 0) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(RoundedCornerShape(10.dp))
                        .background(p.s1)
                        .padding(horizontal = 12.dp, vertical = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Icon(painterResource(PebbleIcons.Warning), contentDescription = null, tint = p.danger, modifier = Modifier.size(16.dp))
                    Text(
                        text = store.t("devicesCompatBanner", mapOf("n" to incompatibleCount)),
                        color = p.danger,
                        fontSize = PebbleFont.caption,
                        modifier = Modifier.weight(1f),
                    )
                }
            }

            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Text(
                    text = store.t("meshAutoScheduleGroup"),
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.SemiBold,
                )
                if (autoPeers.isEmpty()) {
                    Text(
                        text = store.t("noRemoteNodes"),
                        color = p.mute,
                        fontSize = PebbleFont.secondary,
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(PebbleDimens.rowShape)
                            .background(p.s1)
                            .padding(12.dp),
                    )
                } else {
                    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        autoPeers.forEachIndexed { idx, peer ->
                            key(peer.id) {
                                val isDragging = draggedPeerId == peer.id
                                val shape = RoundedCornerShape(12.dp)
                                Row(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .onSizeChanged { rowHeights[peer.id] = it.height }
                                        .zIndex(if (isDragging) 1f else 0f)
                                        .graphicsLayer {
                                            translationY = if (isDragging) dragOffsetY else 0f
                                            alpha = if (isDragging) 0.92f else 1f
                                        }
                                        .clip(shape)
                                        .background(if (peer.isSelf) p.s1 else p.page)
                                        .border(0.5.dp, if (isDragging) p.accent else if (peer.isSelf) p.s3 else p.s2, shape),
                                    verticalAlignment = Alignment.CenterVertically,
                                ) {
                                    Box(
                                        modifier = Modifier
                                            .size(48.dp)
                                            .pointerInput(peer.id, autoPeers.size, busy) {
                                                if (autoPeers.size <= 1 || busy) return@pointerInput
                                                detectDragGestures(
                                                    onDragStart = {
                                                        draggedPeerId = peer.id
                                                        dragOffsetY = 0f
                                                        if (autoOrderOverride == null) {
                                                            autoOrderOverride = latestAutoPeers
                                                        }
                                                    },
                                                    onDragEnd = {
                                                        val finalIds = autoOrderOverride?.map { it.id }
                                                        val currentIds = latestBaseAutoPeers.map { it.id }
                                                        draggedPeerId = null
                                                        dragOffsetY = 0f
                                                        if (finalIds != null && finalIds != currentIds) {
                                                            submitAutoOrder(finalIds, latestOnDemandPeers.map { it.id })
                                                        } else {
                                                            autoOrderOverride = null
                                                        }
                                                    },
                                                    onDragCancel = {
                                                        draggedPeerId = null
                                                        dragOffsetY = 0f
                                                        autoOrderOverride = null
                                                    },
                                                    onDrag = { change, dragAmount ->
                                                        change.consume()
                                                        handleDragDelta(peer.id, dragAmount.y)
                                                    },
                                                )
                                            },
                                        contentAlignment = Alignment.Center,
                                    ) {
                                        Icon(
                                            painter = painterResource(PebbleIcons.SwapVert),
                                            contentDescription = store.t("meshDevicesTitle"),
                                            tint = p.mute,
                                            modifier = Modifier.size(18.dp),
                                        )
                                    }

                                    Row(
                                        modifier = Modifier
                                            .weight(1f)
                                            .heightIn(min = 48.dp)
                                            .clickable { selectedPeerId = peer.id }
                                            .padding(end = 10.dp, top = 8.dp, bottom = 8.dp),
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                                    ) {
                                        Text(
                                            text = "#${idx + 1}",
                                            color = if (peer.online) p.text2 else p.mute,
                                            fontSize = PebbleFont.caption,
                                            fontFamily = MonoFont,
                                            fontWeight = FontWeight.Medium,
                                        )
                                        PeerRowBody(store = store, cluster = cluster, peer = peer, modifier = Modifier.weight(1f))
                                    }
                                }
                            }
                        }
                    }
                }
            }

            if (onDemandPeers.isNotEmpty()) {
                CardDivider()
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Text(
                        text = store.t("meshOnDemandGroup"),
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.SemiBold,
                    )
                    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        onDemandPeers.forEach { peer ->
                            val shape = RoundedCornerShape(12.dp)
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                Row(
                                    modifier = Modifier
                                        .weight(1f)
                                        .heightIn(min = 48.dp)
                                        .clip(shape)
                                        .background(p.page)
                                        .border(0.5.dp, p.s2, shape)
                                        .clickable { selectedPeerId = peer.id }
                                        .padding(horizontal = 10.dp, vertical = 8.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                ) {
                                    PeerRowBody(store = store, cluster = cluster, peer = peer, modifier = Modifier.weight(1f))
                                }
                                OutlinedButton(
                                    enabled = !busy,
                                    onClick = { changeScheduleMode(peer.id, "auto") },
                                    modifier = Modifier.heightIn(min = 48.dp),
                                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                                ) {
                                    Text(
                                        text = store.t("meshMoveToAuto"),
                                        color = p.text,
                                        fontSize = PebbleFont.caption,
                                    )
                                }
                            }
                        }
                    }
                }
            }

            if (clientOnlyPeers.isNotEmpty() || cluster?.mobileClients.orEmpty().isNotEmpty()) {
                CardDivider()
                FlowRow(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    Text(
                        text = store.t("meshMobileCompanions"),
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.SemiBold,
                        modifier = Modifier.align(Alignment.CenterVertically),
                    )
                    clientOnlyPeers.forEach { peer ->
                        OutlinedButton(
                            onClick = { selectedPeerId = peer.id },
                            modifier = Modifier.heightIn(min = 48.dp),
                            contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                        ) {
                            Text(
                                text = "${peer.name.ifBlank { peer.id }} · ${store.t("meshScheduleClientOnly")}",
                                color = if (peer.online) p.sageInk else p.mute,
                                fontSize = PebbleFont.caption,
                            )
                        }
                    }
                    cluster?.mobileClients.orEmpty().forEach { m ->
                        Text(m.name, color = p.text2, fontSize = PebbleFont.caption)
                    }
                }
            }

            CardDivider()
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                val tsOn = store.hostTailscale?.state == "running"
                val tcOn = store.tailcat?.state == "ready"
                val routeText = when {
                    tsOn -> "Tailscale"
                    tcOn -> "Tailcat"
                    else -> store.t("httpLan")
                }
                Text(routeText, color = p.mute, fontSize = PebbleFont.caption)
                Spacer(Modifier.weight(1f))
                FilledTonalButton(
                    onClick = { showJoinWizard = true },
                    contentPadding = PaddingValues(horizontal = 16.dp, vertical = 10.dp),
                    modifier = Modifier.heightIn(min = 48.dp),
                ) {
                    Text(
                        text = store.t("clusterJoinBtn"),
                        color = p.text,
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.SemiBold,
                    )
                }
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
            onPullUpdate = { targetPeer ->
                val peerVer = targetPeer.version?.trim().orEmpty()
                busy = true
                scope.launch {
                    store.applyUpdate(fromPeer = targetPeer.id)
                    val st = store.updateStatus
                    if (st?.state == "error") {
                        onError(st.error?.takeIf { it.isNotBlank() } ?: store.t("updateErrApply"))
                    } else {
                        onSaved(
                            store.t(
                                "devicesPullUpdateStarted",
                                mapOf("version" to peerVer, "host" to targetPeer.name.ifBlank { targetPeer.id }),
                            ),
                        )
                        runCatching { store.refreshClusterStatus() }
                    }
                    busy = false
                }
            },
            onRemovePeer = { targetPeer ->
                val hid = targetPeer.id
                val hostLabel = targetPeer.name.ifBlank { targetPeer.id }
                onConfirm(
                    ConfirmItem(
                        title = store.t("devicesRemoveHostConfirmTitle", mapOf("name" to hostLabel)),
                        message = store.t("devicesRemoveHostConfirmDesc"),
                    ) {
                        requireLocalAuthThen(store.t("devicesRemoveAuthReason")) {
                            scope.launch {
                                runCatching {
                                    store.removeClusterHost(hid, confirmLocalAuth = true)
                                    store.refreshClusterStatus()
                                    selectedPeerId = null
                                    onSaved(store.t("devicesRemoved"))
                                }.onFailure { onError(errText(it, store.t("opFailed"))) }
                            }
                        }
                    },
                )
            },
        )
    }

    if (showConflicts) {
        ModalBottomSheet(
            onDismissRequest = { showConflicts = false },
            sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
            containerColor = p.card,
        ) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .verticalScroll(rememberScrollState())
                    .padding(horizontal = 20.dp, vertical = 12.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                Text(
                    text = store.t("devicesConflictTitle"),
                    color = p.text,
                    fontSize = PebbleFont.title,
                    fontWeight = FontWeight.Bold,
                )
                if (store.syncConflicts.isEmpty()) {
                    Text(store.t("devicesNoConflicts"), color = p.text2, fontSize = PebbleFont.body)
                } else {
                    store.syncConflicts.forEach { item ->
                        ConflictItemCard(
                            store = store,
                            item = item,
                            onResolve = { action ->
                                scope.launch {
                                    runCatching {
                                        store.resolveSyncConflict(item.conflictId, action)
                                        store.refreshSyncConflicts(diff = true)
                                        store.refreshClusterStatus()
                                        onSaved(store.t("devicesConflictResolved"))
                                    }.onFailure { onError(errText(it, store.t("opFailed"))) }
                                }
                            },
                        )
                    }
                }
                Spacer(Modifier.height(16.dp))
            }
        }
    }

    if (showJoinWizard) {
        ModalBottomSheet(
            onDismissRequest = { showJoinWizard = false },
            sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
            containerColor = p.page,
        ) {
            ClusterJoinWizardSheet(
                store = store,
                onDismiss = { showJoinWizard = false },
                onJoined = { msg ->
                    showJoinWizard = false
                    onSaved(msg)
                },
            )
        }
    }
}

internal fun isActiveUpdateState(state: String?): Boolean =
    state == "downloading" ||
        state == "verifying" ||
        state == "waiting_idle" ||
        state == "draining" ||
        state == "restarting"

@Composable
private fun PeerRowBody(
    store: PebbleStore,
    cluster: ClusterStatus?,
    peer: MeshPeerItem,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    Row(
        modifier = modifier,
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Box(
            modifier = Modifier
                .size(8.dp)
                .clip(CircleShape)
                .background(if (peer.online) p.sageInk else p.s2),
        )
        Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                Text(
                    text = peer.name.ifBlank { peer.id },
                    color = p.text,
                    fontSize = PebbleFont.body,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f, fill = false),
                )
                if (peer.isClientDevice == true) {
                    Text(
                        text = "· ${store.t("meshThisDeviceBadge")}",
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        maxLines = 1,
                    )
                }
            }
            Text(
                text = peerSubtitleText(store, cluster, peer),
                color = if (peer.compatStatus == "incompatible") p.danger else p.mute,
                fontSize = PebbleFont.caption,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }
        val bots = peer.activeBots.orEmpty()
        if (bots.isNotEmpty()) {
            StatusIndicator(
                text = bots[0].name?.takeIf { it.isNotBlank() } ?: bots[0].id,
                color = p.sageInk,
            )
        } else if (!peer.online) {
            Text(store.t("offline"), color = p.mute, fontSize = PebbleFont.caption)
        }
        Icon(
            painter = painterResource(PebbleIcons.ChevronRight),
            contentDescription = null,
            tint = p.mute,
            modifier = Modifier.size(16.dp),
        )
    }
}

private fun peerSubtitleText(
    store: PebbleStore,
    cluster: ClusterStatus?,
    peer: MeshPeerItem,
): String {
    if (peer.compatStatus == "incompatible") {
        val min = peer.requiredVersion?.takeIf { it.isNotBlank() }
            ?: if (peer.sourceKind == "node") cluster?.minNodeVersion.orEmpty() else cluster?.minPeerVersion.orEmpty()
        return if (peer.compatReason == "local_version_too_old") {
            store.t("devicesCompatIncompatibleLocal", mapOf("min" to min))
        } else {
            store.t("devicesCompatIncompatiblePeer", mapOf("min" to min))
        }
    }
    if (peer.compatStatus == "outdated") {
        return store.t("devicesCompatOutdated")
    }
    val osArch = listOfNotNull(peer.os?.takeIf { it.isNotBlank() }, peer.arch?.takeIf { it.isNotBlank() }).joinToString("/")
    val ver = peer.version?.trim()?.takeIf { it.isNotEmpty() }?.let { "v$it" }.orEmpty()
    val parts = listOf(osArch, ver).filter { it.isNotBlank() }
    return if (parts.isNotEmpty()) parts.joinToString(" · ") else store.t(if (peer.online) "online" else "offline")
}

private fun resolveMeshPeers(cluster: ClusterStatus?, store: PebbleStore): List<MeshPeerItem> {
    val direct = cluster?.peers.orEmpty()
    if (direct.isNotEmpty()) {
        return direct
    }
    val out = mutableListOf<MeshPeerItem>()
    val seen = mutableSetOf<String>()
    var rank = 1

    val rawHosts = cluster?.hosts.orEmpty()
    val hosts = if (rawHosts.isNotEmpty()) {
        rawHosts
    } else {
        listOf(
            ai.pebble.android.data.ClusterHostView(
                hostId = cluster?.selfHostId?.takeIf { it.isNotBlank() } ?: "local",
                name = store.activeServer?.label?.takeIf { it.isNotBlank() } ?: store.t("localDesktopName"),
                priority = 1,
                rank = 1,
                isSelf = true,
                roleState = "active",
                online = store.online,
            ),
        )
    }
    for (h in hosts) {
        val cleanId = h.hostId.trim()
        if (cleanId.isEmpty() || !seen.add(cleanId.lowercase())) continue
        val tier = h.priorityTier?.trim()?.lowercase().orEmpty()
        val mode = when (tier) {
            "on_demand" -> "on_demand"
            "client_only" -> "client_only"
            else -> "auto"
        }
        out += MeshPeerItem(
            id = cleanId,
            name = h.name.ifBlank { cleanId },
            isSelf = h.isSelf,
            online = h.online,
            os = h.os,
            arch = h.arch,
            version = h.version,
            commit = h.commit,
            installKind = h.installKind,
            minPeerVersion = h.minPeerVersion,
            updateState = h.updateState,
            selfBundleSupported = h.selfBundleSupported,
            compatStatus = h.compatStatus,
            compatReason = h.compatReason,
            requiredVersion = h.requiredVersion,
            scheduleMode = mode,
            scheduleRank = if (mode == "auto") rank else 0,
            priorityTier = h.priorityTier,
            priorityWeight = h.priorityWeight,
            allowPeerView = h.allowPeerView,
            allowPeerControl = h.allowPeerControl,
            allowPeerIntranet = h.allowPeerIntranet,
            desktopTarget = if (h.isSelf) "local" else "host:$cleanId",
            sourceKind = "host",
            canRemove = !h.isSelf,
            activeBots = h.activeBots,
            lastSyncAt = h.lastSyncAt,
        )
        if (mode == "auto") rank += 1
    }
    for (n in cluster?.nodes.orEmpty()) {
        val cleanId = n.id.trim()
        if (cleanId.isEmpty() || !seen.add(cleanId.lowercase())) continue
        val tier = n.priorityTier?.trim()?.lowercase().orEmpty()
        val mode = when (tier) {
            "on_demand" -> "on_demand"
            "client_only" -> "client_only"
            else -> "auto"
        }
        val hasDesk = n.permissions.orEmpty().contains("desktop")
        out += MeshPeerItem(
            id = cleanId,
            name = n.displayName,
            isSelf = false,
            online = n.online,
            os = n.os,
            arch = n.arch,
            version = n.version,
            installKind = n.installKind,
            updateState = n.updateState,
            compatStatus = n.compatStatus,
            compatReason = n.compatReason,
            requiredVersion = n.requiredVersion,
            scheduleMode = mode,
            scheduleRank = if (mode == "auto") rank else 0,
            priorityTier = n.priorityTier,
            priorityWeight = n.priorityWeight,
            onBattery = n.onBattery,
            activeTaskCount = n.activeTaskCount,
            rttMs = n.rttMs,
            allowPeerView = hasDesk,
            allowPeerControl = hasDesk,
            desktopTarget = cleanId,
            sourceKind = "node",
            canRemove = false,
            workspaces = n.workspaces,
            permissions = n.permissions,
            maxPermissionMode = n.maxPermissionMode,
            activeBots = n.activeBots,
        )
        if (mode == "auto") rank += 1
    }
    return out
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun ConflictItemCard(
    store: PebbleStore,
    item: SyncConflictDetail,
    onResolve: (String) -> Unit,
) {
    val p = LocalPalette.current
    val shape = RoundedCornerShape(12.dp)
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .clip(shape)
            .background(p.s1)
            .padding(12.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Text(
            text = item.path,
            color = p.text,
            fontSize = PebbleFont.body,
            fontWeight = FontWeight.SemiBold,
            fontFamily = MonoFont,
        )
        if (!item.localPreview.isNullOrBlank()) {
            Text(
                text = item.localPreview.take(240),
                color = p.text2,
                fontSize = PebbleFont.caption,
                fontFamily = MonoFont,
                maxLines = 4,
                overflow = TextOverflow.Ellipsis,
            )
        }
        FlowRow(
            horizontalArrangement = Arrangement.spacedBy(6.dp),
            verticalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            OutlinedButton(
                onClick = { onResolve("keep_local") },
                contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
            ) {
                Text(store.t("devicesKeepLocal"), fontSize = PebbleFont.caption, color = p.text)
            }
            OutlinedButton(
                onClick = { onResolve("keep_conflict") },
                contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
            ) {
                Text(store.t("devicesKeepConflict"), fontSize = PebbleFont.caption, color = p.text)
            }
            OutlinedButton(
                onClick = { onResolve("keep_both") },
                contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
            ) {
                Text(store.t("devicesKeepBoth"), fontSize = PebbleFont.caption, color = p.text)
            }
        }
    }
}
