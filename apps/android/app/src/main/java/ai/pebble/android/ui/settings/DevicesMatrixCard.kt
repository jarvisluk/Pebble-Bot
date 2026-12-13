package ai.pebble.android.ui.settings

import android.app.KeyguardManager
import android.content.Context
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AssistChip
import androidx.compose.material3.AssistChipDefaults
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.PathEffect
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.ClusterHostView
import ai.pebble.android.data.ClusterStatus
import ai.pebble.android.data.NodeInfo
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
import ai.pebble.android.ui.theme.TagPill
import ai.pebble.android.ui.theme.colorFromHex
import kotlinx.coroutines.launch

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
fun DevicesMatrixCard(
    store: PebbleStore,
    onOpenDesktop: (String) -> Unit,
    onError: (String) -> Unit,
    onSaved: (String) -> Unit,
    onConfirm: (ConfirmItem) -> Unit,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()

    var selectedHost by remember { mutableStateOf<ClusterHostView?>(null) }
    var selectedNode by remember { mutableStateOf<NodeInfo?>(null) }
    var showConflicts by remember { mutableStateOf(false) }
    var showJoinWizard by remember { mutableStateOf(false) }
    var busy by remember { mutableStateOf(false) }
    var pendingAuthAction by remember { mutableStateOf<(() -> Unit)?>(null) }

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
            km.createConfirmDeviceCredentialIntent(store.t("devicesCardTitle"), reason)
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
    val activeHostId = cluster?.activeHostId.orEmpty()
    val hosts: List<ClusterHostView> = remember(cluster, store.activeServer, store.online) {
        val raw = cluster?.hosts.orEmpty()
        if (raw.isNotEmpty()) {
            raw.sortedBy { it.priority }
        } else {
            listOf(
                ClusterHostView(
                    hostId = cluster?.selfHostId?.takeIf { it.isNotBlank() } ?: "local",
                    name = store.activeServer?.label ?: store.t("localDesktopName"),
                    priority = 1,
                    rank = 1,
                    isSelf = true,
                    roleState = "active",
                    online = store.online,
                )
            )
        }
    }
    val nodes = store.nodes
    val conflictCount = maxOf(cluster?.conflicts?.count { it.status == "unresolved" } ?: 0, store.syncConflicts.size)
    val incompatibleCount = hosts.count { it.compatStatus == "incompatible" } + nodes.count { it.compatStatus == "incompatible" }
    val offlineMode = cluster?.offline == true || cluster?.roleState == "offline_local"
    val selfHost = hosts.firstOrNull { it.isSelf }
    val selfVersion = cluster?.version?.takeIf { it.isNotBlank() } ?: selfHost?.version.orEmpty()
    val selfCanUpdate = selfHost?.selfBundleSupported ?: (store.updateStatus?.selfUpdateSupported == true)

    val activeTaskNodeIds = remember(store.tasks) {
        store.tasks.values.flatten()
            .filter { it.isActive && !it.deviceId.isNullOrBlank() && it.deviceId != "local" }
            .mapNotNull { it.deviceId }
            .toSet()
    }
    val activeBotAccentHex = remember(store.bots, store.tasks) {
        val activeBotId = store.tasks.values.flatten().firstOrNull { it.isActive }?.botId
        store.bots.firstOrNull { it.id == activeBotId }?.color
    }

    SectionHeader(
        title = store.t("devicesCardTitle"),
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

            BoxWithConstraints(modifier = Modifier.fillMaxWidth()) {
                val wide = maxWidth >= 520.dp
                if (wide) {
                    val rowCount = maxOf(hosts.size, maxOf(nodes.size, 1))
                    val rowHeightDp = 56.dp
                    val rowGapDp = 8.dp
                    val canvasHeight = rowHeightDp * rowCount + rowGapDp * maxOf(0, rowCount - 1)
                    val activeHostIndex = hosts.indexOfFirst { isHostActive(it, activeHostId) }.let { if (it >= 0) it else 0 }
                    val accentColor = activeBotAccentHex?.let { colorFromHex(it) } ?: p.text

                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.Top,
                    ) {
                        Column(
                            modifier = Modifier.weight(1f),
                            verticalArrangement = Arrangement.spacedBy(rowGapDp),
                        ) {
                            Text(
                                text = store.t("devicesBotHosts"),
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                                fontWeight = FontWeight.SemiBold,
                            )
                            hosts.forEachIndexed { idx, h ->
                                HostMatrixPill(
                                    store = store,
                                    host = h,
                                    rank = idx + 1,
                                    isActive = isHostActive(h, activeHostId),
                                    canMoveUp = idx > 0,
                                    canMoveDown = idx < hosts.lastIndex,
                                    onMove = { delta ->
                                        val ids = hosts.map { it.hostId }.toMutableList()
                                        val targetIdx = idx + delta
                                        if (targetIdx in ids.indices) {
                                            val moved = ids.removeAt(idx)
                                            ids.add(targetIdx, moved)
                                            scope.launch {
                                                runCatching {
                                                    store.reorderClusterHosts(ids)
                                                    store.refreshClusterStatus()
                                                }.onFailure { onError(errText(it, store.t("opFailed"))) }
                                            }
                                        }
                                    },
                                    onClick = { selectedHost = h },
                                )
                            }
                        }

                        Box(
                            modifier = Modifier
                                .width(52.dp)
                                .padding(top = 22.dp)
                                .height(canvasHeight),
                        ) {
                            val idleStroke = p.s3
                            val activeStroke = accentColor
                            Canvas(modifier = Modifier.fillMaxSize()) {
                                val stepPx = (rowHeightDp + rowGapDp).toPx()
                                val halfRowPx = rowHeightDp.toPx() / 2f
                                val startY = activeHostIndex * stepPx + halfRowPx
                                val x0 = 0f
                                val x1 = size.width
                                val k = (x1 - x0) * 0.48f
                                val dash = PathEffect.dashPathEffect(floatArrayOf(10f, 8f), 0f)

                                nodes.forEachIndexed { nIdx, node ->
                                    val endY = nIdx * stepPx + halfRowPx
                                    val isTaskLink = node.id in activeTaskNodeIds
                                    val path = Path().apply {
                                        moveTo(x0, startY)
                                        cubicTo(x0 + k, startY, x1 - k, endY, x1, endY)
                                    }
                                    drawPath(
                                        path = path,
                                        color = if (isTaskLink) activeStroke else idleStroke,
                                        style = Stroke(
                                            width = if (isTaskLink) 3.5f else 2f,
                                            cap = StrokeCap.Round,
                                            pathEffect = if (node.connected == true) null else dash,
                                        ),
                                    )
                                }
                            }
                        }

                        Column(
                            modifier = Modifier.weight(1f),
                            verticalArrangement = Arrangement.spacedBy(rowGapDp),
                        ) {
                            Text(
                                text = store.t("devicesOtherNodes"),
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                                fontWeight = FontWeight.SemiBold,
                            )
                            if (nodes.isEmpty()) {
                                Box(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .clip(PebbleDimens.rowShape)
                                        .background(p.s1)
                                        .padding(12.dp),
                                ) {
                                    Text(
                                        text = store.t("devicesNoOtherNodes"),
                                        color = p.mute,
                                        fontSize = PebbleFont.caption,
                                    )
                                }
                            } else {
                                nodes.forEach { n ->
                                    NodeMatrixPill(
                                        store = store,
                                        node = n,
                                        hasActiveTask = n.id in activeTaskNodeIds,
                                        onClick = { selectedNode = n },
                                    )
                                }
                            }
                        }
                    }
                } else {
                    Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                        Text(
                            text = store.t("devicesBotHosts"),
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                            fontWeight = FontWeight.SemiBold,
                        )
                        hosts.forEachIndexed { idx, h ->
                            HostMatrixPill(
                                store = store,
                                host = h,
                                rank = idx + 1,
                                isActive = isHostActive(h, activeHostId),
                                canMoveUp = idx > 0,
                                canMoveDown = idx < hosts.lastIndex,
                                onMove = { delta ->
                                    val ids = hosts.map { it.hostId }.toMutableList()
                                    val targetIdx = idx + delta
                                    if (targetIdx in ids.indices) {
                                        val moved = ids.removeAt(idx)
                                        ids.add(targetIdx, moved)
                                        scope.launch {
                                            runCatching {
                                                store.reorderClusterHosts(ids)
                                                store.refreshClusterStatus()
                                            }.onFailure { onError(errText(it, store.t("opFailed"))) }
                                        }
                                    }
                                },
                                onClick = { selectedHost = h },
                            )
                        }

                        if (nodes.isNotEmpty()) {
                            CardDivider()
                            Text(
                                text = store.t("devicesOtherNodes"),
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                                fontWeight = FontWeight.SemiBold,
                            )
                            nodes.forEach { n ->
                                NodeMatrixPill(
                                    store = store,
                                    node = n,
                                    hasActiveTask = n.id in activeTaskNodeIds,
                                    onClick = { selectedNode = n },
                                )
                            }
                        }
                    }
                }
            }

            CardDivider()
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Icon(painterResource(PebbleIcons.Devices), contentDescription = null, tint = p.mute, modifier = Modifier.size(16.dp))
                Text(
                    text = store.t("devicesMobileEntries"),
                    color = p.text2,
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.Medium,
                    modifier = Modifier.weight(1f),
                )
                val tsOn = store.hostTailscale?.state == "running"
                val tcOn = store.tailcat?.state == "ready"
                val routeText = when {
                    tsOn -> "Tailscale"
                    tcOn -> "Tailcat"
                    else -> store.t("httpLan")
                }
                TagPill(routeText, p.s1, p.text2)
            }

            CardDivider()
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.End,
                verticalAlignment = Alignment.CenterVertically,
            ) {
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

    selectedHost?.let { host ->
        val active = isHostActive(host, activeHostId)
        val hostTier = host.priorityTier?.takeIf { it.isNotBlank() }
            ?: if (host.isSelf) store.settings?.node?.priorityTier else null
        ModalBottomSheet(
            onDismissRequest = { selectedHost = null },
            sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
            containerColor = p.card,
        ) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 20.dp, vertical = 12.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(
                        text = host.name.ifBlank { host.hostId },
                        color = p.text,
                        fontSize = PebbleFont.title,
                        fontWeight = FontWeight.Bold,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f),
                    )
                    if (!hostTier.isNullOrBlank() || host.isSelf) {
                        NodePriorityBadge(store = store, tier = hostTier)
                    }
                    TagPill("#${host.rank}", p.s1, p.text2)
                    TagPill(
                        text = if (!host.online) store.t("devicesOfflineHost") else if (active) store.t("devicesActiveHost") else store.t("devicesStandbyHost"),
                        bg = if (active && host.online) p.sage else p.s1,
                        fg = if (active && host.online) p.sageInk else p.text2,
                    )
                }

                val meta = listOfNotNull(host.os?.takeIf { it.isNotBlank() }, host.arch?.takeIf { it.isNotBlank() }).joinToString("/")
                if (meta.isNotEmpty()) {
                    Text(meta, color = p.text2, fontSize = PebbleFont.secondary, fontFamily = MonoFont)
                }

                val verTag = host.version?.takeIf { it.isNotBlank() }?.let { "v$it" }.orEmpty()
                val hostExtra = when {
                    isActiveUpdateState(host.updateState) -> store.t("devicesUpdatingState")
                    host.compatStatus == "incompatible" -> {
                        val minVer = host.requiredVersion?.takeIf { it.isNotBlank() } ?: cluster?.minPeerVersion.orEmpty()
                        if (host.compatReason == "local_version_too_old") {
                            store.t("devicesCompatIncompatibleLocal", mapOf("min" to minVer))
                        } else {
                            store.t("devicesCompatIncompatiblePeer", mapOf("min" to minVer))
                        }
                    }
                    host.compatStatus == "outdated" -> store.t("devicesCompatOutdated")
                    else -> ""
                }
                val verLine = listOf(verTag, hostExtra).filter { it.isNotBlank() }.joinToString(" · ")
                if (verLine.isNotEmpty()) {
                    Text(
                        text = "${store.t("devicesVersion")}: $verLine",
                        color = if (host.compatStatus == "incompatible") p.danger else p.text2,
                        fontSize = PebbleFont.secondary,
                    )
                }

                if (host.isSelf) {
                    CardDivider()
                    NodePriorityPickerRow(
                        store = store,
                        currentTier = hostTier,
                        enabled = store.isConnected && !busy,
                        saving = busy,
                        onSelectTier = { tier ->
                            busy = true
                            scope.launch {
                                runCatching {
                                    store.updateLocalNodePriority(tier)
                                    val refreshed = store.clusterStatus?.hosts?.firstOrNull { it.hostId == host.hostId }
                                    selectedHost = refreshed ?: host.copy(priorityTier = tier)
                                    onSaved(store.t("settingsSaved"))
                                }.onFailure { onError(errText(it, store.t("saveFailed"))) }
                                busy = false
                            }
                        },
                    )
                }

                val peerVer = host.version?.trim().orEmpty()
                val canPullFromPeer = !host.isSelf &&
                    host.online &&
                    selfCanUpdate &&
                    peerVer.isNotEmpty() &&
                    selfVersion.isNotEmpty() &&
                    PebbleStore.isSemVerNewer(peerVer, selfVersion)

                val targetId = if (host.isSelf) "local" else "host:${host.hostId}"
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Button(
                        onClick = {
                            selectedHost = null
                            onOpenDesktop(targetId)
                        },
                        colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                    ) {
                        Text(store.t("devicesOpenDesktop"), fontSize = PebbleFont.secondary)
                    }
                    if (canPullFromPeer) {
                        OutlinedButton(
                            enabled = !busy,
                            onClick = {
                                busy = true
                                scope.launch {
                                    store.applyUpdate(fromPeer = host.hostId)
                                    val st = store.updateStatus
                                    if (st?.state == "error") {
                                        onError(st.error?.takeIf { it.isNotBlank() } ?: store.t("updateErrApply"))
                                    } else {
                                        onSaved(
                                            store.t(
                                                "devicesPullUpdateStarted",
                                                mapOf("version" to peerVer, "host" to host.name.ifBlank { host.hostId }),
                                            ),
                                        )
                                        runCatching { store.refreshClusterStatus() }
                                    }
                                    busy = false
                                }
                            },
                        ) {
                            Text(
                                text = store.t("devicesPullUpdateFromPeer", mapOf("version" to peerVer)),
                                color = p.text,
                                fontSize = PebbleFont.secondary,
                            )
                        }
                    }
                    if (!host.isSelf && hosts.size > 1) {
                        OutlinedButton(
                            onClick = {
                                val hid = host.hostId
                                val hostLabel = host.name.ifBlank { host.hostId }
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
                                                    selectedHost = null
                                                    onSaved(store.t("devicesRemoved"))
                                                }.onFailure { onError(errText(it, store.t("opFailed"))) }
                                            }
                                        }
                                    },
                                )
                            },
                        ) {
                            Text(store.t("devicesRemoveHost"), color = p.danger, fontSize = PebbleFont.secondary)
                        }
                    }
                }
                Spacer(Modifier.height(16.dp))
            }
        }
    }

    selectedNode?.let { node ->
        ModalBottomSheet(
            onDismissRequest = { selectedNode = null },
            sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
            containerColor = p.card,
        ) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 20.dp, vertical = 12.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(
                        text = node.name ?: node.id,
                        color = p.text,
                        fontSize = PebbleFont.title,
                        fontWeight = FontWeight.Bold,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f),
                    )
                    NodePriorityBadge(store = store, tier = node.priorityTier)
                    val on = node.connected == true
                    TagPill(
                        text = store.t(if (on) "online" else "offline"),
                        bg = if (on) p.sage else p.s2,
                        fg = if (on) p.sageInk else p.text2,
                    )
                }
                val rttSuffix = node.rttMs?.takeIf { it > 0 }?.let { " · ${it}ms" }.orEmpty()
                Text(
                    text = "${node.os.orEmpty()}/${node.arch.orEmpty()}$rttSuffix",
                    color = p.text2,
                    fontSize = PebbleFont.secondary,
                    fontFamily = MonoFont,
                )
                val nodeVerTag = node.version?.takeIf { it.isNotBlank() }?.let { "v$it" }.orEmpty()
                val nodeExtra = when {
                    isActiveUpdateState(node.updateState) -> store.t("devicesUpdatingState")
                    node.compatStatus == "incompatible" -> {
                        val minVer = node.requiredVersion?.takeIf { it.isNotBlank() } ?: cluster?.minNodeVersion.orEmpty()
                        store.t("devicesCompatIncompatiblePeer", mapOf("min" to minVer))
                    }
                    node.compatStatus == "outdated" -> store.t("devicesCompatOutdated")
                    else -> ""
                }
                val nodeVerLine = listOf(nodeVerTag, nodeExtra).filter { it.isNotBlank() }.joinToString(" · ")
                if (nodeVerLine.isNotEmpty()) {
                    Text(
                        text = "${store.t("devicesVersion")}: $nodeVerLine",
                        color = if (node.compatStatus == "incompatible") p.danger else p.text2,
                        fontSize = PebbleFont.secondary,
                    )
                }
                CardDivider()
                NodePriorityPickerRow(
                    store = store,
                    currentTier = node.priorityTier,
                    enabled = store.isConnected && !busy,
                    saving = busy,
                    onSelectTier = { tier ->
                        busy = true
                        scope.launch {
                            runCatching {
                                val updated = store.updateNodePriority(node.id, tier)
                                selectedNode = updated
                                    ?: store.nodes.firstOrNull { it.id == node.id }
                                    ?: node.copy(priorityTier = tier)
                                onSaved(store.t("settingsSaved"))
                            }.onFailure { onError(errText(it, store.t("saveFailed"))) }
                            busy = false
                        }
                    },
                )
                if (node.connected == true && node.compatStatus != "incompatible" && node.permissions.orEmpty().contains("desktop")) {
                    Button(
                        onClick = {
                            selectedNode = null
                            onOpenDesktop("node:${node.id}")
                        },
                        colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                    ) {
                        Text(store.t("devicesOpenDesktop"), fontSize = PebbleFont.secondary)
                    }
                }
                Spacer(Modifier.height(16.dp))
            }
        }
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

private fun isHostActive(host: ClusterHostView, activeHostId: String): Boolean {
    if (activeHostId.isNotBlank()) return host.hostId == activeHostId
    return host.roleState == "active" || host.roleState == "standalone" || host.roleState == "offline_local"
}

private fun isActiveUpdateState(state: String?): Boolean =
    state == "downloading" ||
        state == "verifying" ||
        state == "waiting_idle" ||
        state == "draining" ||
        state == "restarting"

@Composable
private fun HostMatrixPill(
    store: PebbleStore,
    host: ClusterHostView,
    rank: Int,
    isActive: Boolean,
    canMoveUp: Boolean,
    canMoveDown: Boolean,
    onMove: (Int) -> Unit,
    onClick: () -> Unit,
) {
    val p = LocalPalette.current
    val shape = RoundedCornerShape(12.dp)
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .clip(shape)
            .background(if (isActive) p.s1 else p.page)
            .border(0.5.dp, if (isActive) p.s3 else p.s2, shape)
            .clickable(onClick = onClick)
            .padding(horizontal = 10.dp, vertical = 8.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Box(
            modifier = Modifier
                .size(8.dp)
                .clip(CircleShape)
                .background(if (host.online) (if (isActive) p.sageInk else p.text2) else p.mute),
        )
        Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(1.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                Text(
                    text = "#$rank",
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                    fontFamily = MonoFont,
                )
                Text(
                    text = host.name.ifBlank { host.hostId },
                    color = p.text,
                    fontSize = PebbleFont.body,
                    fontWeight = if (isActive) FontWeight.SemiBold else FontWeight.Normal,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            val baseRole = if (!host.online) store.t("devicesOfflineHost") else if (isActive) store.t("devicesActiveHost") else store.t("devicesStandbyHost")
            val hostTierLabel = (host.priorityTier?.takeIf { it.isNotBlank() }
                ?: if (host.isSelf) store.settings?.node?.priorityTier else null)
                ?.let { nodePriorityTierText(it, store::t) }
                .orEmpty()
            val verTag = host.version?.takeIf { it.isNotBlank() }?.let { "v$it" }.orEmpty()
            val subLine = when {
                host.compatStatus == "incompatible" -> {
                    val minVer = host.requiredVersion.orEmpty()
                    val msg = if (host.compatReason == "local_version_too_old") {
                        store.t("devicesCompatIncompatibleLocal", mapOf("min" to minVer))
                    } else {
                        store.t("devicesCompatIncompatiblePeer", mapOf("min" to minVer))
                    }
                    listOf(verTag, msg).filter { it.isNotBlank() }.joinToString(" · ")
                }
                isActiveUpdateState(host.updateState) -> listOf(verTag, store.t("devicesUpdatingState")).filter { it.isNotBlank() }.joinToString(" · ")
                else -> listOf(
                    baseRole,
                    hostTierLabel,
                    verTag,
                    if (host.compatStatus == "outdated") store.t("devicesCompatOutdated") else "",
                ).filter { it.isNotBlank() }.joinToString(" · ")
            }
            Text(
                text = subLine,
                color = when {
                    host.compatStatus == "incompatible" -> p.danger
                    isActive && host.online -> p.sageInk
                    else -> p.mute
                },
                fontSize = PebbleFont.caption,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }
        if (canMoveUp || canMoveDown) {
            Row(horizontalArrangement = Arrangement.spacedBy(2.dp)) {
                if (canMoveUp) {
                    IconButton(onClick = { onMove(-1) }) {
                        Icon(painterResource(PebbleIcons.ArrowUpward), contentDescription = store.t("moveUp"), tint = p.text2, modifier = Modifier.size(16.dp))
                    }
                }
                if (canMoveDown) {
                    IconButton(onClick = { onMove(1) }) {
                        Icon(painterResource(PebbleIcons.ArrowDownward), contentDescription = store.t("moveDown"), tint = p.text2, modifier = Modifier.size(16.dp))
                    }
                }
            }
        }
    }
}

@Composable
private fun NodeMatrixPill(
    store: PebbleStore,
    node: NodeInfo,
    hasActiveTask: Boolean,
    onClick: () -> Unit,
) {
    val p = LocalPalette.current
    val shape = RoundedCornerShape(12.dp)
    val on = node.connected == true
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .clip(shape)
            .background(p.page)
            .border(0.5.dp, p.s2, shape)
            .clickable(onClick = onClick)
            .padding(horizontal = 10.dp, vertical = 8.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Box(
            modifier = Modifier
                .size(8.dp)
                .clip(CircleShape)
                .background(if (on) p.sageInk else p.mute),
        )
        Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(1.dp)) {
            Text(
                text = node.name ?: node.id,
                color = p.text,
                fontSize = PebbleFont.body,
                fontWeight = FontWeight.Medium,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            val verTag = node.version?.takeIf { it.isNotBlank() }?.let { "v$it" }.orEmpty()
            val nodeTierLabel = node.priorityTier?.takeIf { it.isNotBlank() }?.let { nodePriorityTierText(it, store::t) }.orEmpty()
            val nodeSub = when {
                !on -> listOf(store.t("offline"), nodeTierLabel).filter { it.isNotBlank() }.joinToString(" · ")
                node.compatStatus == "incompatible" -> listOf(
                    verTag,
                    store.t("devicesCompatIncompatiblePeer", mapOf("min" to node.requiredVersion.orEmpty())),
                ).filter { it.isNotBlank() }.joinToString(" · ")
                isActiveUpdateState(node.updateState) -> listOf(verTag, store.t("devicesUpdatingState")).filter { it.isNotBlank() }.joinToString(" · ")
                else -> listOf(
                    if (hasActiveTask) store.t("taskStatus_running") else store.t("online"),
                    nodeTierLabel,
                    verTag,
                    if (node.compatStatus == "outdated") store.t("devicesCompatOutdated") else "",
                ).filter { it.isNotBlank() }.joinToString(" · ")
            }
            Text(
                text = nodeSub,
                color = when {
                    node.compatStatus == "incompatible" -> p.danger
                    hasActiveTask -> p.sageInk
                    else -> p.mute
                },
                fontSize = PebbleFont.caption,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }
    }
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
