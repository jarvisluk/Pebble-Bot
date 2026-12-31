package ai.pebble.android.ui.settings

import android.graphics.BitmapFactory
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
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
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.FilterQuality
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.ClientDiagnosticsLogger
import ai.pebble.android.data.HostSettingsPatch
import ai.pebble.android.data.HostSettingsResponse
import ai.pebble.android.data.HostTailscaleStatus
import ai.pebble.android.data.HubException
import ai.pebble.android.data.IntranetForwardView
import ai.pebble.android.data.IntranetServiceItem
import ai.pebble.android.data.MeshInviteRecord
import ai.pebble.android.data.MeshPeerItem
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.TailcatStatus
import ai.pebble.android.data.buildPairingLink
import ai.pebble.android.data.deleteIntranetForward
import ai.pebble.android.data.ensureActiveMeshInvite
import ai.pebble.android.data.errText
import ai.pebble.android.data.fetchIntranetForwards
import ai.pebble.android.data.fetchIntranetServices
import ai.pebble.android.data.fetchMeshInviteQR
import ai.pebble.android.data.maskedPairingLink
import ai.pebble.android.data.setIntranetPortHidden
import ai.pebble.android.data.stripLinkFragment
import ai.pebble.android.data.upsertIntranetForward
import ai.pebble.android.ui.nav.PebbleRouter
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.ConfirmItem
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.PebbleSwitch
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionFooter
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.TagPill
import ai.pebble.android.ui.theme.copyToClipboard
import ai.pebble.android.ui.theme.pebbleFieldColors
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

@OptIn(ExperimentalLayoutApi::class, ExperimentalMaterial3Api::class)
@Composable
fun NetworkSettingsTab(
    store: PebbleStore,
    router: PebbleRouter,
    onOpenConnect: () -> Unit,
    onOpenDesktop: (String, String?) -> Unit,
    onOpenBrowser: ((IntranetServiceItem) -> Unit)? = null,
    onError: (String) -> Unit,
    onSaved: (String) -> Unit,
    onConfirm: (ConfirmItem) -> Unit,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()

    var meshInvite by remember { mutableStateOf<MeshInviteRecord?>(null) }
    var meshInviteQR by remember { mutableStateOf<ByteArray?>(null) }
    var meshInviteBusy by remember { mutableStateOf(false) }
    var meshInviteNowMs by remember { mutableLongStateOf(System.currentTimeMillis()) }
    var meshInvitePairedName by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf("") }
    var targetMenuOpen by remember { mutableStateOf(false) }

    val peers = remember(store.clusterStatus, store.activeServer, store.online, store.nodes, store.langRevision) {
        resolveMeshPeers(store.clusterStatus, store)
    }
    val hostPeers = remember(peers) {
        peers.filter { it.scheduleMode != "client_only" }
    }
    val connectedSelfId = store.effectiveSelfHostId.ifBlank {
        hostPeers.firstOrNull { it.isSelf }?.id ?: hostPeers.firstOrNull()?.id.orEmpty()
    }

    LaunchedEffect(router.devicesTargetHostId, connectedSelfId, hostPeers) {
        if (router.devicesTargetHostId == "__self__") {
            router.devicesTargetHostId = connectedSelfId.ifBlank { "overview" }
        } else if (router.devicesTargetHostId != "overview" && hostPeers.isNotEmpty() && hostPeers.none { it.id == router.devicesTargetHostId }) {
            router.devicesTargetHostId = "overview"
        }
    }

    val effectiveTargetId = when (router.devicesTargetHostId) {
        "__self__" -> connectedSelfId.ifBlank { "overview" }
        else -> router.devicesTargetHostId.ifBlank { "overview" }
    }
    val selectedPeer = remember(effectiveTargetId, hostPeers) {
        if (effectiveTargetId == "overview") null else hostPeers.firstOrNull { it.id == effectiveTargetId }
    }

    suspend fun ensureMeshInvite(forceNew: Boolean) {
        if (!store.isConnected || meshInviteBusy) return
        meshInviteBusy = true
        onError("")
        try {
            val created = store.ensureActiveMeshInvite(requireTailcat = store.tailcat?.state == "ready", forceNew = forceNew)
            meshInvite = created
            meshInviteNowMs = System.currentTimeMillis()
            meshInviteQR = store.fetchMeshInviteQR(created)
        } catch (e: Throwable) {
            onError(errText(e, store.t("opFailed")))
        } finally {
            meshInviteBusy = false
        }
    }

    suspend fun loadOverviewData() {
        if (!store.isConnected) return
        coroutineScope {
            val st = async { runCatching { store.loadSettings() } }
            val ms = async { runCatching { store.refreshMeshStatus() } }
            val n = async { runCatching { store.refreshNodes() } }
            val tc = async { runCatching { store.refreshTailcat() } }
            val ht = async { runCatching { store.refreshHostTailscale() } }
            val cl = async { runCatching { store.refreshClusterStatus() } }
            val cf = async { runCatching { store.refreshSyncConflicts(diff = false) } }
            st.await()
            ms.await()
            n.await()
            tc.await()
            ht.await()
            cl.await()
            cf.await()
        }
        if (meshInvite == null && !meshInviteBusy) {
            ensureMeshInvite(forceNew = false)
        }
    }

    LaunchedEffect(store.activeServerId, store.authToken, store.isConnected) {
        loadOverviewData()
    }
    LaunchedEffect(store.tailcat?.state, store.tailcat?.link, store.isConnected) {
        val inv = meshInvite
        if (store.isConnected && store.tailcat?.state == "ready" && inv != null && !inv.effectiveChannels.contains("tailcat") && !meshInviteBusy) {
            ensureMeshInvite(forceNew = true)
        }
    }
    LaunchedEffect(meshInvite?.id) {
        if (meshInvite == null) return@LaunchedEffect
        while (true) {
            meshInviteNowMs = System.currentTimeMillis()
            delay(1000)
        }
    }
    LaunchedEffect(store.lastMeshInviteUsed?.joinedAt) {
        val ev = store.lastMeshInviteUsed ?: return@LaunchedEffect
        meshInvitePairedName = ev.deviceName.trim().ifEmpty { "Device" }
        val inv = meshInvite
        if (inv != null && inv.id == ev.inviteId) {
            if (ev.exhausted || ev.remainingUses <= 0) {
                ensureMeshInvite(forceNew = true)

            } else {
                meshInvite = inv.copy(usedCount = ev.usedCount, maxUses = if (ev.maxUses > 0) ev.maxUses else inv.maxUses)
            }
        }
    }

    SettingsScopeHint(store.t("scopeHintNode"))

    if (!store.isConnected) {
        SectionCard {
            Column(modifier = Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                Text(store.t("notConnectedHost"), color = p.mute, fontSize = PebbleFont.body)
                OutlinedButton(onClick = onOpenConnect, modifier = Modifier.heightIn(min = 48.dp)) {
                    Text(store.t("manageConn"), color = p.accent, fontSize = PebbleFont.secondary)
                }
            }
        }
        return
    }

    // Unified Top Target Device Switcher
    val currentTargetLabel = if (selectedPeer == null) {
        store.t("devicesTargetOverview")
    } else {
        selectedPeer.name.ifBlank { selectedPeer.id }
    }
    SectionCard {
        Box(modifier = Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 4.dp)) {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .heightIn(min = 48.dp)
                    .clip(PebbleDimens.rowShape)
                    .clickable { targetMenuOpen = true }
                    .padding(vertical = 8.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(store.t("devicesTargetLabel"), color = p.text2, fontSize = PebbleFont.secondary)
                Spacer(Modifier.weight(1f))
                Text(
                    text = currentTargetLabel,
                    color = p.text,
                    fontSize = PebbleFont.body,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                if (selectedPeer?.isSelf == true) {
                    TagPill(text = store.t("devicesCurrentConnectedBadge"), bg = p.sage, fg = p.sageInk)
                } else if (selectedPeer?.online == false) {
                    TagPill(text = store.t("devicesOfflineHost"), bg = p.s2, fg = p.mute)
                }
                Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute)
            }
            DropdownMenu(
                expanded = targetMenuOpen,
                onDismissRequest = { targetMenuOpen = false },
                containerColor = p.card,
            ) {
                DropdownMenuItem(
                    text = {
                        Text(
                            text = store.t("devicesTargetOverview"),
                            color = if (effectiveTargetId == "overview") p.accent else p.text,
                            fontSize = PebbleFont.body,
                            fontWeight = if (effectiveTargetId == "overview") FontWeight.SemiBold else FontWeight.Normal,
                        )
                    },
                    onClick = {
                        targetMenuOpen = false
                        router.devicesTargetHostId = "overview"
                    },
                )
                hostPeers.forEach { peer ->
                    val isSelected = effectiveTargetId == peer.id
                    DropdownMenuItem(
                        text = {
                            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                Box(
                                    modifier = Modifier
                                        .size(7.dp)
                                        .clip(CircleShape)
                                        .background(if (peer.online) p.sageInk else p.mute),
                                )
                                Text(
                                    text = peer.name.ifBlank { peer.id },
                                    color = if (isSelected) p.accent else p.text,
                                    fontSize = PebbleFont.body,
                                    fontWeight = if (isSelected) FontWeight.SemiBold else FontWeight.Normal,
                                )
                                if (peer.isSelf) {
                                    TagPill(text = store.t("devicesCurrentConnectedBadge"), bg = p.sage, fg = p.sageInk)
                                } else if (!peer.online) {
                                    TagPill(text = store.t("devicesOfflineHost"), bg = p.s2, fg = p.mute)
                                }
                            }
                        },
                        onClick = {
                            targetMenuOpen = false
                            router.devicesTargetHostId = peer.id
                        },
                    )
                }
            }
        }
    }

    if (selectedPeer == null) {
        // Overview Mode
        DevicesMatrixCard(
            store = store,
            onOpenDesktop = { onOpenDesktop(it, null) },
            onError = onError,
            onSaved = onSaved,
            onConfirm = onConfirm,
            focusPeerId = router.pendingFocusPeerId,
            onConsumeFocusPeer = { router.pendingFocusPeerId = null },
            onManageHarnesses = { peerId ->
                router.devicesTargetHostId = peerId
                router.devicesHostSubTab = DevicesHostSubTab.NODE
            },
            onMeshLeft = {
                meshInvite = null
                meshInviteQR = null
                meshInvitePairedName = ""
            },
        )
        IPv6DirectWarningsSection(warnings = store.meshStatus?.ipv6DirectWarnings.orEmpty(), store = store, onCopied = onSaved)

        if (store.isClientOutdated) {
            SectionCard {
                Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(
                        text = store.t(if (store.isClientUpgradeRequired) "clientUpgradeRequired" else "clientUpdateHint"),
                        color = if (store.isClientUpgradeRequired) p.pinkInk else p.text2,
                        fontSize = PebbleFont.secondary,
                    )
                    TextButton(
                        onClick = {
                            val ver = store.latestClientUpdateVersion
                            if (ver.isNotEmpty()) {
                                store.downloadClientApkUpdate(context, ver)
                            } else {
                                store.onOpenExternalUrl?.invoke("https://github.com/jarvisluk/Pebble-Bot/releases/latest")
                            }
                        },
                        contentPadding = PaddingValues(horizontal = 0.dp),
                    ) {
                        Text(store.t("clientUpdateDownloadBtn"), color = p.accent, fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                    }
                }
            }
        }

        // Mesh Invite QR Card
        val inv = meshInvite
        val expMs = inv?.expiresAtEpochMs
        val remainingSec = if (expMs != null) maxOf(0L, (expMs - meshInviteNowMs) / 1000L).toInt() else 0
        val isExpired = inv != null && expMs != null && remainingSec <= 0
        val tcCurState = store.tailcat?.state ?: "disabled"
        SectionHeader(store.t("meshInviteTitle"))
        SectionCard {
            Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                if (inv != null) {
                    QrImageCard(meshInviteQR)
                    FlowRow(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        for (ch in inv.effectiveChannels) {
                            val (label, bg, fg) = when (ch) {
                                "tailcat" -> Triple(store.t("meshInviteChannelTailcat"), p.sage, p.sageInk)
                                "relay" -> Triple(store.t("meshInviteChannelRelay"), p.s2, p.text2)
                                else -> Triple(store.t("meshInviteChannelLan"), p.s2, p.text2)
                            }
                            TagPill(text = label, bg = bg, fg = fg)
                        }
                        if (isExpired) {
                            TagPill(text = store.t("meshInviteExpired"), bg = p.s2, fg = p.danger)
                        } else if (expMs != null) {
                            val timeStr = formatMinutesSeconds(remainingSec)
                            TagPill(text = store.t("meshInviteCountdown", mapOf("time" to timeStr, "left" to inv.remainingUses)), bg = p.s2, fg = p.text2)
                        }
                    }
                    if (meshInvitePairedName.isNotEmpty()) {
                        Surface(color = p.sage, shape = PebbleDimens.rowShape, modifier = Modifier.fillMaxWidth()) {
                            Text(
                                text = store.t("meshInviteJoinedBanner", mapOf("name" to meshInvitePairedName)),
                                color = p.sageInk,
                                fontSize = PebbleFont.secondary,
                                fontWeight = FontWeight.Medium,
                                modifier = Modifier.padding(horizontal = 10.dp, vertical = 6.dp),
                            )
                        }
                    }
                    if (!inv.effectiveChannels.contains("tailcat") && tcCurState != "ready" && tcCurState != "connecting") {
                        Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                            Text(text = store.t("meshInviteLanOnlyHint"), color = p.text2, fontSize = PebbleFont.caption)
                            OutlinedButton(
                                onClick = {
                                    busy = "tc:enable"
                                    scope.launch {
                                        runCatching { store.setTailcat(mapOf("enabled" to true)) }
                                            .onFailure { onError(errText(it, store.t("opFailed"))) }
                                        busy = ""
                                    }
                                },
                                enabled = busy != "tc:enable",
                                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                            ) {
                                Text(store.t("meshInviteEnableRemote"), color = p.text, fontSize = PebbleFont.secondary)
                            }
                        }
                    }
                    SelectionContainer {
                        Text(text = inv.uri, color = p.text2, fontSize = PebbleFont.caption, fontFamily = MonoFont, maxLines = 2, overflow = TextOverflow.MiddleEllipsis)
                    }
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        OutlinedButton(onClick = { scope.launch { ensureMeshInvite(forceNew = true) } }, enabled = !meshInviteBusy) {
                            Text(store.t("meshInviteRefresh"), color = p.text, fontSize = PebbleFont.secondary)
                        }
                        Button(
                            onClick = { copyToClipboard(context, inv.uri); onSaved(store.t("meshInviteCopied")) },
                            colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                        ) {
                            Text(store.t("meshInviteCopy"), fontSize = PebbleFont.secondary)
                        }
                    }
                } else {
                    Button(
                        onClick = { scope.launch { ensureMeshInvite(forceNew = false) } },
                        enabled = !meshInviteBusy,
                        colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                    ) {
                        if (meshInviteBusy) {
                            CircularProgressIndicator(modifier = Modifier.size(16.dp), strokeWidth = 2.dp, color = p.onAccent)
                            Spacer(Modifier.size(8.dp))
                        }
                        Text(store.t("meshInviteGenerate"), fontSize = PebbleFont.secondary)
                    }
                }
            }
        }
        SectionFooter(store.t("meshInviteSub"))
        return
    }

    // Selected Host Management Mode
    val hostId = selectedPeer.id
    val hostName = selectedPeer.name.ifBlank { hostId }
    val isOffline = !selectedPeer.online
    var hostSettings by remember(hostId) { mutableStateOf<HostSettingsResponse?>(null) }

    LaunchedEffect(hostId, store.isConnected, isOffline) {
        if (!store.isConnected || isOffline) {
            hostSettings = null
            return@LaunchedEffect
        }
        runCatching { store.loadHostSettings(hostId) }
            .onSuccess { hostSettings = it }
            .onFailure { hostSettings = null }
    }

    Surface(
        color = if (isOffline) p.pink else p.s1,
        shape = PebbleDimens.rowShape,
        modifier = Modifier.fillMaxWidth(),
    ) {
        Column(modifier = Modifier.padding(horizontal = 12.dp, vertical = 8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
            Text(
                text = store.t(
                    if (isOffline) "devicesOfflineReadOnlyHint" else "devicesRemoteManagedHint",
                    mapOf("name" to hostName),
                ),
                color = if (isOffline) p.pinkInk else p.text2,
                fontSize = PebbleFont.caption,
                fontWeight = FontWeight.Medium,
            )
            val isRecHost = selectedPeer.recommendedModelHost == true ||
                (hostId.isNotBlank() && hostId == store.clusterStatus?.recommendedModelHostId)
            val gpuText = selectedPeer.gpuName?.trim().orEmpty()
            val hasComputeInfo = isRecHost || selectedPeer.hasDiscreteGpu == true ||
                (selectedPeer.cpuCores ?: 0) > 0 || (selectedPeer.memoryGb ?: 0) > 0 || selectedPeer.onBattery != null
            if (hasComputeInfo) {
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    if (isRecHost) {
                        TagPill(text = store.t("modelHostRecommendedBadge"), bg = p.sage, fg = p.sageInk)
                    }
                    if (selectedPeer.hasDiscreteGpu == true) {
                        TagPill(
                            text = gpuText.ifEmpty { store.t("modelHostDiscreteGpu") },
                            bg = p.s2,
                            fg = p.text2,
                        )
                    }
                    if ((selectedPeer.cpuCores ?: 0) > 0 || (selectedPeer.memoryGb ?: 0) > 0) {
                        val parts = buildList {
                            selectedPeer.cpuCores?.takeIf { it > 0 }?.let { add("${it}C") }
                            selectedPeer.memoryGb?.takeIf { it > 0 }?.let { add("${it}GB") }
                        }
                        if (parts.isNotEmpty()) {
                            TagPill(text = parts.joinToString(" / "), bg = p.card, fg = p.text2)
                        }
                    }
                    selectedPeer.onBattery?.let { onBat ->
                        TagPill(
                            text = store.t(if (onBat) "modelHostPowerBattery" else "modelHostPowerAC"),
                            bg = if (onBat) p.busy.copy(alpha = 0.16f) else p.card,
                            fg = if (onBat) p.busyInk else p.text2,
                        )
                    }
                }
            }
        }
    }

    val hostSubTabs = listOf(
        DevicesHostSubTab.NODE to store.t("devicesSubNode"),
        DevicesHostSubTab.DESKTOP to store.t("devicesSubDesktop"),
        DevicesHostSubTab.NETWORK to store.t("devicesSubNetwork"),
        DevicesHostSubTab.MAINTENANCE to store.t("devicesSubMaintenance"),
    )
    ai.pebble.android.ui.theme.PebbleSegmentedSelector(
        options = hostSubTabs,
        selected = router.devicesHostSubTab,
        onSelect = { router.devicesHostSubTab = it },
    )

    when (router.devicesHostSubTab) {
        DevicesHostSubTab.NODE -> {
            HostNodeSettingsSection(
                store = store,
                peer = selectedPeer,
                peers = peers,
                hostSettings = hostSettings,
                readOnly = isOffline,
                onHostSettingsUpdated = { hostSettings = it },
                onOpenDesktop = { onOpenDesktop(it, null) },
                onError = onError,
                onSaved = onSaved,
            )
        }
        DevicesHostSubTab.DESKTOP -> {
            HostDesktopSettingsSection(
                store = store,
                hostId = hostId,
                readOnly = isOffline,
                initialAllowView = hostSettings?.effectiveAllowPeerView ?: selectedPeer.allowPeerView,
                initialAllowControl = hostSettings?.effectiveAllowPeerControl ?: selectedPeer.allowPeerControl,
                onSharingUpdated = { v, c ->
                    hostSettings = (hostSettings ?: HostSettingsResponse(peerId = hostId)).copy(
                        desktop = ai.pebble.android.data.DesktopSharingSettings(allowPeerView = v, allowPeerControl = c),
                    )
                },
                onOpenDesktop = { onOpenDesktop(it, null) },
                onError = onError,
                onSaved = onSaved,
            )
        }
        DevicesHostSubTab.NETWORK -> {
            HostNetworkSubTabSection(
                store = store,
                peer = selectedPeer,
                hostPeers = hostPeers,
                hostSettings = hostSettings,
                readOnly = isOffline,
                onHostSettingsUpdated = { hostSettings = it },
                onOpenBrowser = onOpenBrowser,
                onError = onError,
                onSaved = onSaved,
                onConfirm = onConfirm,
            )
        }
        DevicesHostSubTab.MAINTENANCE -> {
            HostMaintenanceSubTabSection(
                store = store,
                hostId = hostId,
                hostSettings = hostSettings,
                readOnly = isOffline,
                onError = onError,
                onSaved = onSaved,
            )
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun HostNodeSettingsSection(
    store: PebbleStore,
    peer: MeshPeerItem,
    peers: List<MeshPeerItem>,
    hostSettings: HostSettingsResponse?,
    readOnly: Boolean,
    onHostSettingsUpdated: (HostSettingsResponse) -> Unit,
    onOpenDesktop: (String) -> Unit,
    onError: (String) -> Unit,
    onSaved: (String) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val hostId = peer.id
    val baseName = hostSettings?.effectiveName?.takeIf { it.isNotBlank() } ?: peer.name.ifBlank { hostId }
    val baseTier = normalizeNodePriorityTier(hostSettings?.effectivePriorityTier ?: peer.priorityTier)
    val baseWeight = (hostSettings?.effectivePriorityWeight ?: peer.priorityWeight ?: 50).coerceIn(1, 1000)

    var nameInput by remember(hostId, baseName) { mutableStateOf(baseName) }
    var tierInput by remember(hostId, baseTier) { mutableStateOf(baseTier) }
    var weightInput by remember(hostId, baseWeight) { mutableStateOf(baseWeight.toString()) }
    var savingName by remember(hostId) { mutableStateOf(false) }
    var savingPriority by remember(hostId) { mutableStateOf(false) }
    var savingSchedule by remember(hostId) { mutableStateOf(false) }

    SectionHeader(store.t("nodeRenameLabel"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            OutlinedTextField(
                value = nameInput,
                onValueChange = { nameInput = it },
                enabled = !readOnly && !savingName,
                placeholder = { Text(store.t("nodeRenamePlaceholder"), fontSize = PebbleFont.secondary) },
                singleLine = true,
                shape = PebbleDimens.rowShape,
                colors = pebbleFieldColors(),
                modifier = Modifier.fillMaxWidth(),
            )
            Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
                Button(
                    enabled = !readOnly && !savingName && nameInput.trim().isNotEmpty() && nameInput.trim() != baseName,
                    onClick = {
                        savingName = true
                        onError("")
                        onSaved("")
                        scope.launch {
                            try {
                                val updated = store.patchHostSettings(hostId, HostSettingsPatch(name = nameInput.trim()))
                                onHostSettingsUpdated(updated)
                                onSaved(store.t("nodeRenameSaved"))
                            } catch (e: Throwable) {
                                onError(errText(e, store.t("saveFailed")))
                            } finally {
                                savingName = false
                            }
                        }
                    },
                    colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                ) {
                    if (savingName) {
                        CircularProgressIndicator(modifier = Modifier.size(16.dp), strokeWidth = 2.dp, color = p.onAccent)
                    } else {
                        Text(store.t("save"), fontSize = PebbleFont.secondary)
                    }
                }
            }
        }
    }

    SectionHeader(store.t("devicesRoleAndPriority"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            if (peer.scheduleMode != "client_only") {
                Text(store.t("meshScheduleSection"), color = p.text2, fontSize = PebbleFont.secondary)
                ai.pebble.android.ui.theme.PebbleSegmentedSelector(
                    options = listOf(
                        "auto" to store.t("meshScheduleAuto"),
                        "on_demand" to store.t("meshScheduleOnDemand"),
                    ),
                    selected = peer.scheduleMode,
                    enabled = { !readOnly && !savingSchedule },
                    onSelect = { nextMode ->
                        if (nextMode != peer.scheduleMode) {
                            savingSchedule = true
                            onError("")
                            onSaved("")
                            scope.launch {
                                try {
                                    store.setPeerScheduleMode(hostId, nextMode)
                                    onSaved(store.t("nodeSettingsSaved"))
                                } catch (e: Throwable) {
                                    onError(errText(e, store.t("saveFailed")))
                                } finally {
                                    savingSchedule = false
                                }
                            }
                        }
                    },
                )
                CardDivider()
            }
            val tierOptions = NODE_PRIORITY_TIERS.map { it to store.t(nodePriorityLabelKey(it)) }
            ai.pebble.android.ui.theme.PebbleSegmentedSelector(
                options = tierOptions,
                selected = tierInput,
                enabled = { !readOnly && !savingPriority },
                onSelect = { tierInput = it },
            )
            Text(text = store.t(nodePriorityDescKey(tierInput)), color = p.mute, fontSize = PebbleFont.caption)
            CardDivider()
            Text(store.t("nodePriorityWeightLabel"), color = p.text2, fontSize = PebbleFont.secondary)
            OutlinedTextField(
                value = weightInput,
                onValueChange = { next -> if (next.all { it.isDigit() } && next.length <= 4) weightInput = next },
                enabled = !readOnly && !savingPriority,
                placeholder = { Text("50", fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                singleLine = true,
                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                shape = PebbleDimens.rowShape,
                colors = pebbleFieldColors(),
                modifier = Modifier.fillMaxWidth(),
            )
            Text(store.t("nodePriorityWeightHint"), color = p.mute, fontSize = PebbleFont.caption)
            val parsedWeight = weightInput.trim().toIntOrNull()
            val priorityDirty = tierInput != baseTier || (parsedWeight != null && parsedWeight != baseWeight)
            Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
                Button(
                    enabled = !readOnly && !savingPriority && priorityDirty && parsedWeight != null && parsedWeight in 1..1000,
                    onClick = {
                        val w = parsedWeight ?: return@Button
                        savingPriority = true
                        onError("")
                        onSaved("")
                        scope.launch {
                            try {
                                val updated = store.patchHostSettings(
                                    hostId,
                                    HostSettingsPatch(priorityTier = tierInput, priorityWeight = w),
                                )
                                onHostSettingsUpdated(updated)
                                onSaved(store.t("nodeSettingsSaved"))
                            } catch (e: Throwable) {
                                onError(errText(e, store.t("saveFailed")))
                            } finally {
                                savingPriority = false
                            }
                        }
                    },
                    colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                ) {
                    if (savingPriority) {
                        CircularProgressIndicator(modifier = Modifier.size(16.dp), strokeWidth = 2.dp, color = p.onAccent)
                    } else {
                        Text(store.t("save"), fontSize = PebbleFont.secondary)
                    }
                }
            }
        }
    }

    DeviceHarnessesCard(
        store = store,
        peers = peers,
        selectedScope = hostId,
        onScopeChange = {},
        onOpenDesktop = onOpenDesktop,
        onError = onError,
        onSaved = onSaved,
        hideScopeSelector = true,
        showCustomAcp = false,
    )
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun HostNetworkSubTabSection(
    store: PebbleStore,
    peer: MeshPeerItem,
    hostPeers: List<MeshPeerItem>,
    hostSettings: HostSettingsResponse?,
    readOnly: Boolean,
    onHostSettingsUpdated: (HostSettingsResponse) -> Unit,
    onOpenBrowser: ((IntranetServiceItem) -> Unit)?,
    onError: (String) -> Unit,
    onSaved: (String) -> Unit,
    onConfirm: (ConfirmItem) -> Unit,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val peerId = peer.id

    var tailcatStatus by remember(peerId) { mutableStateOf<TailcatStatus?>(if (peer.isSelf) store.tailcat else null) }
    var hostTsStatus by remember(peerId) { mutableStateOf<HostTailscaleStatus?>(if (peer.isSelf) store.hostTailscale else null) }
    var tcTokenIn by remember(peerId) { mutableStateOf("") }
    var tcTokenVal by remember(peerId) { mutableStateOf("") }
    var tcTokenShow by remember(peerId) { mutableStateOf(false) }
    var tsAdvOpen by remember(peerId) { mutableStateOf(false) }
    var tsHostnameIn by remember(peerId) { mutableStateOf("") }
    var tsAuthKeyIn by remember(peerId) { mutableStateOf("") }
    var tsControlUrlIn by remember(peerId) { mutableStateOf("") }
    var busy by remember(peerId) { mutableStateOf("") }

    LaunchedEffect(peerId, store.isConnected, readOnly) {
        if (!store.isConnected || readOnly) return@LaunchedEffect
        runCatching { store.fetchTailcat(peerId) }.onSuccess { tailcatStatus = it }
        runCatching { store.fetchHostTailscale(peerId) }.onSuccess { ts ->
            hostTsStatus = ts
            if (tsHostnameIn.isEmpty()) ts.hostname?.takeIf { it.isNotEmpty() }?.let { tsHostnameIn = it }
            if (tsControlUrlIn.isEmpty()) ts.controlUrl?.takeIf { it.isNotEmpty() }?.let { tsControlUrlIn = it }
        }
    }

    LaunchedEffect(tailcatStatus?.state, hostTsStatus?.state, peerId, readOnly) {
        val tcBusy = tailcatStatus?.state == "connecting"
        val tsBusy = hostTsStatus?.state == "starting" || hostTsStatus?.state == "needs_login"
        if (!store.isConnected || readOnly || (!tcBusy && !tsBusy)) return@LaunchedEffect
        while (true) {
            delay(1500)
            if (tcBusy) runCatching { store.fetchTailcat(peerId) }.onSuccess { tailcatStatus = it }
            if (tsBusy) runCatching { store.fetchHostTailscale(peerId) }.onSuccess { hostTsStatus = it }
        }
    }

    fun runOp(key: String, failKey: String, op: suspend () -> String?) {
        onError("")
        onSaved("")
        busy = key
        scope.launch {
            try {
                op()?.let(onSaved)
            } catch (e: Throwable) {
                onError(errText(e, store.t(failKey)))
            } finally {
                busy = ""
            }
        }
    }

    fun toggleTokenReveal() {
        if (tcTokenShow) {
            tcTokenShow = false
        } else if (tcTokenVal.isNotEmpty()) {
            tcTokenShow = true
        } else {
            runOp("tc:reveal", "opFailed") {
                val tok = store.revealTailcatToken(peerId)
                tcTokenVal = tok
                tcTokenShow = tok.isNotEmpty()
                null
            }
        }
    }

    fun copyFullPairingLink(baseLink: String, busyKey: String) {
        runOp(busyKey, "opFailed") {
            val tok = tcTokenVal.ifEmpty { store.revealTailcatToken(peerId) }
            if (tok.isNotEmpty()) tcTokenVal = tok
            val full = buildPairingLink(baseLink, tok) ?: throw HubException("copyPairLinkNoToken", isKey = true)
            copyToClipboard(context, full)
            store.t("pairLinkCopied")
        }
    }

    val tcState = tailcatStatus?.state ?: "disabled"
    val tcIsOn = tcState == "ready" || tcState == "connecting"
    val hasTok = tailcatStatus?.hasToken == true
    val envRef = tailcatStatus?.tokenEnvRef.orEmpty()
    val tcStatusPair = when (tcState) {
        "ready" -> store.t("tailcatReady") to p.sageInk
        "connecting" -> store.t("tailcatConnecting") to p.busyInk
        "disabled" -> store.t("tailcatDisabled") to p.text2
        "error" -> (tailcatStatus?.error?.takeIf { it.isNotEmpty() } ?: store.t("tailcatErr")) to p.danger
        else -> store.t("tailcatUnknown") to p.text2
    }
    val tcFooter = when (tcState) {
        "ready" -> store.t(if (envRef.isNotEmpty()) "remoteHelpEnvReady" else "remoteHelpReady")
        "connecting" -> store.t("remoteHelpConnecting")
        "error" -> tailcatStatus?.error?.takeIf { it.isNotEmpty() } ?: store.t("tailcatErr")
        else -> store.t("remoteHelpOff")
    }

    SectionHeader(store.t("hostRemoteAccess"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(store.t("tunnelState"), color = p.text, fontSize = PebbleFont.body)
                Text("·", color = p.mute, fontSize = PebbleFont.body)
                Text(tcStatusPair.first, color = tcStatusPair.second, fontSize = PebbleFont.body, modifier = Modifier.weight(1f), maxLines = 1, overflow = TextOverflow.Ellipsis)
                if (busy == "tc:toggle") {
                    CircularProgressIndicator(modifier = Modifier.size(18.dp), strokeWidth = 2.dp, color = p.accent)
                }
                PebbleSwitch(
                    checked = tcIsOn,
                    enabled = !readOnly && store.isConnected && busy.isEmpty(),
                    onCheckedChange = { next ->
                        if (next) {
                            runOp("tc:toggle", "opFailed") {
                                val body = mutableMapOf<String, Any?>("enabled" to true)
                                val tok = tcTokenIn.trim()
                                if (tok.isNotEmpty()) body["apiToken"] = tok
                                val res = store.setTailcat(body, peerId)
                                tailcatStatus = res
                                tcTokenIn = ""
                                res.apiToken?.takeIf { it.isNotEmpty() }?.let { issued -> tcTokenVal = issued; tcTokenShow = true }
                                null
                            }
                        } else {
                            onConfirm(
                                ConfirmItem(title = store.t("remoteDisableTitle"), message = store.t("remoteDisableDesc")) {
                                    runOp("tc:toggle", "opFailed") {
                                        tailcatStatus = store.setTailcat(mapOf("enabled" to false), peerId)
                                        null
                                    }
                                },
                            )
                        }
                    },
                )
            }
            if (tcState == "ready") {
                tailcatStatus?.link?.takeIf { it.isNotEmpty() }?.let { link ->
                    CardDivider()
                    PairingLinkBlock(
                        store = store,
                        baseLink = link,
                        hasToken = hasTok,
                        envRef = envRef,
                        tokenVal = tcTokenVal,
                        tokenShow = tcTokenShow,
                        busy = busy,
                        busyKey = "tc:copyLink",
                        onToggleReveal = { toggleTokenReveal() },
                        onCopyLink = { copyFullPairingLink(link, "tc:copyLink") },
                    )
                }
            }
            if (!tcIsOn && !hasTok) {
                OutlinedTextField(
                    value = tcTokenIn,
                    onValueChange = { tcTokenIn = it },
                    enabled = !readOnly,
                    label = { Text(store.t("accessTokenOptional"), fontSize = PebbleFont.caption) },
                    placeholder = { Text(store.t("accessTokenPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                    singleLine = true,
                    textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                    shape = PebbleDimens.rowShape,
                    colors = pebbleFieldColors(),
                    modifier = Modifier.fillMaxWidth(),
                )
            }
            if (hasTok) {
                CardDivider()
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    FlowRow(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        Text(
                            text = store.t(if (envRef.isEmpty()) "accessTokenReusable" else "accessTokenEnv"),
                            color = p.text,
                            fontSize = PebbleFont.body,
                            modifier = Modifier.fillMaxWidth(),
                        )
                        if (envRef.isEmpty()) {
                            OutlinedButton(onClick = { toggleTokenReveal() }, enabled = !readOnly && busy != "tc:reveal", contentPadding = PaddingValues(horizontal = 10.dp, vertical = 2.dp)) {
                                Text(store.t(if (tcTokenShow) "hide" else "show"), fontSize = PebbleFont.caption, color = p.text)
                            }
                            OutlinedButton(
                                onClick = {
                                    runOp("tc:copy", "opFailed") {
                                        val tok = tcTokenVal.ifEmpty { store.revealTailcatToken(peerId) }
                                        tcTokenVal = tok
                                        if (tok.isNotEmpty()) {
                                            copyToClipboard(context, tok)
                                            store.t("tokenCopied")
                                        } else {
                                            null
                                        }
                                    }
                                },
                                enabled = !readOnly && busy != "tc:copy",
                                contentPadding = PaddingValues(horizontal = 10.dp, vertical = 2.dp),
                            ) {
                                Text(store.t("copy"), fontSize = PebbleFont.caption, color = p.text)
                            }
                            OutlinedButton(
                                onClick = {
                                    onConfirm(
                                        ConfirmItem(title = store.t("resetTokenTitle"), message = store.t("resetTokenDesc")) {
                                            runOp("tc:reset", "opFailed") {
                                                val res = store.setTailcat(mapOf("resetToken" to true), peerId)
                                                tailcatStatus = res
                                                val issued = res.apiToken.orEmpty()
                                                if (issued.isNotEmpty()) {
                                                    tcTokenVal = issued
                                                    tcTokenShow = true
                                                } else {
                                                    tcTokenVal = ""
                                                    tcTokenShow = false
                                                }
                                                store.t("tokenResetToast")
                                            }
                                        },
                                    )
                                },
                                enabled = !readOnly && busy != "tc:reset",
                                contentPadding = PaddingValues(horizontal = 10.dp, vertical = 2.dp),
                            ) {
                                Text(store.t("resetToken"), fontSize = PebbleFont.caption, color = p.danger)
                            }
                        }
                    }
                    if (envRef.isNotEmpty()) {
                        Text(store.t("accessTokenEnvHint", mapOf("ref" to envRef)), color = p.text2, fontSize = PebbleFont.caption)
                    } else {
                        SelectionContainer {
                            Text(text = if (tcTokenShow && tcTokenVal.isNotEmpty()) tcTokenVal else "•".repeat(24), color = p.text2, fontSize = PebbleFont.caption, fontFamily = MonoFont)
                        }
                        Text(store.t("accessTokenStandaloneHint"), color = p.text2, fontSize = PebbleFont.caption)
                    }
                }
            }
        }
    }
    SectionFooter(tcFooter)

    // Host Tailscale
    val tsState = hostTsStatus?.state ?: "disabled"
    val tsIsOn = tsState == "running" || tsState == "starting" || tsState == "needs_login"
    val authEnv = hostTsStatus?.authKeyEnvRef.orEmpty()
    val tsStatusPair = when (tsState) {
        "running" -> (hostTsStatus?.tailnet ?: store.t("tailcatReady")) to p.sageInk
        "starting" -> store.t("tsBinding") to p.busyInk
        "needs_login" -> store.t("tsNeedsLogin") to p.busyInk
        "disabled" -> store.t("tailcatDisabled") to p.text2
        "error" -> (hostTsStatus?.error?.takeIf { it.isNotEmpty() } ?: store.t("tailcatErr")) to p.danger
        else -> store.t("tailcatUnknown") to p.text2
    }
    val tsFooter = when (tsState) {
        "running" -> store.t("tsHelpReady", mapOf("tailnet" to (hostTsStatus?.tailnet ?: "Tailscale")))
        "needs_login" -> store.t("tsHelpLogin")
        "starting" -> store.t("tsHelpStarting")
        "error" -> hostTsStatus?.error?.takeIf { it.isNotEmpty() } ?: store.t("tailcatErr")
        else -> store.t("tsHelpOff")
    }
    SectionHeader(store.t("tsHostStatus"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(store.t("tsNetwork"), color = p.text, fontSize = PebbleFont.body)
                Text("·", color = p.mute, fontSize = PebbleFont.body)
                Text(tsStatusPair.first, color = tsStatusPair.second, fontSize = PebbleFont.body, modifier = Modifier.weight(1f), maxLines = 1, overflow = TextOverflow.Ellipsis)
                if (busy == "ts:toggle") {
                    CircularProgressIndicator(modifier = Modifier.size(18.dp), strokeWidth = 2.dp, color = p.accent)
                }
                PebbleSwitch(
                    checked = tsIsOn,
                    enabled = !readOnly && store.isConnected && busy.isEmpty(),
                    onCheckedChange = { next ->
                        if (next) {
                            runOp("ts:toggle", "opFailed") {
                                val body = mutableMapOf<String, Any?>("enabled" to true)
                                val hn = tsHostnameIn.trim()
                                val cu = tsControlUrlIn.trim()
                                val ak = tsAuthKeyIn.trim()
                                val tok = tcTokenIn.trim()
                                if (hn.isNotEmpty()) body["hostname"] = hn
                                if (cu.isNotEmpty()) body["controlUrl"] = cu
                                if (ak.isNotEmpty()) body["authKey"] = ak
                                if (tok.isNotEmpty()) body["apiToken"] = tok
                                val res = store.setHostTailscale(body, peerId)
                                hostTsStatus = res
                                tsAuthKeyIn = ""
                                res.apiToken?.takeIf { it.isNotEmpty() }?.let { issued -> tcTokenVal = issued; tcTokenShow = true }
                                null
                            }
                        } else {
                            runOp("ts:toggle", "opFailed") {
                                hostTsStatus = store.setHostTailscale(mapOf("enabled" to false), peerId)
                                null
                            }
                        }
                    },
                )
            }
            if (tsState == "needs_login") {
                val auth = hostTsStatus?.authUrl.orEmpty()
                if (auth.isNotEmpty()) {
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        Button(
                            onClick = { ai.pebble.android.data.openExternalHttpUrl(context, auth) },
                            colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                            contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                        ) {
                            Text(store.t("tsOpenLogin"), fontSize = PebbleFont.secondary)
                        }
                        OutlinedButton(
                            onClick = { copyToClipboard(context, auth); onSaved(store.t("tsLoginUrlCopied")) },
                            contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                        ) {
                            Text(store.t("tsCopyLoginUrl"), fontSize = PebbleFont.secondary, color = p.text)
                        }
                    }
                }
            }
            if (tsState == "running") {
                val dns = hostTsStatus?.dnsName.orEmpty()
                val ip = hostTsStatus?.ip.orEmpty()
                val hostDesc = dns.ifEmpty { ip }
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    if (hostDesc.isNotEmpty()) {
                        val suffix = if (dns.isNotEmpty() && ip.isNotEmpty()) " ($ip)" else ""
                        SelectionContainer(modifier = Modifier.weight(1f)) {
                            Text(hostDesc + suffix, color = p.text2, fontSize = PebbleFont.caption, fontFamily = MonoFont)
                        }
                    } else {
                        Spacer(Modifier.weight(1f))
                    }
                    OutlinedButton(
                        onClick = {
                            onConfirm(
                                ConfirmItem(title = store.t("tsLogoutTitle"), message = store.t("tsLogoutDesc")) {
                                    runOp("ts:logout", "opFailed") {
                                        hostTsStatus = store.setHostTailscale(mapOf("logout" to true), peerId)
                                        null
                                    }
                                },
                            )
                        },
                        enabled = !readOnly && busy != "ts:logout",
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                    ) {
                        Text(store.t("tsLogout"), color = p.danger, fontSize = PebbleFont.secondary)
                    }
                }
                hostTsStatus?.link?.takeIf { it.isNotEmpty() }?.let { link ->
                    val tsHasTok = hostTsStatus?.hasToken ?: (tailcatStatus?.hasToken == true)
                    val tsEnvRef = hostTsStatus?.tokenEnvRef ?: tailcatStatus?.tokenEnvRef.orEmpty()
                    CardDivider()
                    PairingLinkBlock(
                        store = store,
                        baseLink = link,
                        hasToken = tsHasTok,
                        envRef = tsEnvRef,
                        tokenVal = tcTokenVal,
                        tokenShow = tcTokenShow,
                        busy = busy,
                        busyKey = "ts:copyLink",
                        onToggleReveal = { toggleTokenReveal() },
                        onCopyLink = { copyFullPairingLink(link, "ts:copyLink") },
                    )
                }
            }
            CardDivider()
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .heightIn(min = 48.dp)
                    .clip(PebbleDimens.rowShape)
                    .clickable { tsAdvOpen = !tsAdvOpen }
                    .padding(vertical = 6.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(store.t("tsAdvanced"), color = p.text2, fontSize = PebbleFont.secondary, modifier = Modifier.weight(1f))
                Icon(painterResource(if (tsAdvOpen) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore), contentDescription = null, tint = p.mute)
            }
            AnimatedVisibility(visible = tsAdvOpen) {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    OutlinedTextField(
                        value = tsHostnameIn,
                        onValueChange = { tsHostnameIn = it },
                        enabled = !readOnly,
                        label = { Text(store.t("tsHostname"), fontSize = PebbleFont.caption) },
                        placeholder = { Text(store.t("tsHostnamePh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                        singleLine = true,
                        textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                        shape = PebbleDimens.rowShape,
                        colors = pebbleFieldColors(),
                        modifier = Modifier.fillMaxWidth(),
                    )
                    OutlinedTextField(
                        value = tsAuthKeyIn,
                        onValueChange = { tsAuthKeyIn = it },
                        enabled = !readOnly && authEnv.isEmpty(),
                        visualTransformation = PasswordVisualTransformation(),
                        label = { Text("Auth Key", fontSize = PebbleFont.caption) },
                        placeholder = { Text(store.t("tsAuthKeyPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                        singleLine = true,
                        textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                        shape = PebbleDimens.rowShape,
                        colors = pebbleFieldColors(),
                        modifier = Modifier.fillMaxWidth(),
                    )
                    OutlinedTextField(
                        value = tsControlUrlIn,
                        onValueChange = { tsControlUrlIn = it },
                        enabled = !readOnly,
                        label = { Text("Control URL", fontSize = PebbleFont.caption) },
                        placeholder = { Text(store.t("tsControlUrlPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                        singleLine = true,
                        textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                        shape = PebbleDimens.rowShape,
                        colors = pebbleFieldColors(),
                        modifier = Modifier.fillMaxWidth(),
                    )
                }
            }
        }
    }
    SectionFooter(tsFooter)

    // LAN Sharing + Intranet Web Services + Port Forwarding
    HostIntranetSettingsSection(
        store = store,
        peer = peer,
        hostPeers = hostPeers,
        initialAllowPeerAccess = hostSettings?.effectiveAllowPeerAccess ?: peer.allowPeerIntranet,
        readOnly = readOnly,
        onAllowPeerAccessUpdated = { next ->
            onHostSettingsUpdated(
                (hostSettings ?: HostSettingsResponse(peerId = peerId)).copy(
                    intranet = ai.pebble.android.data.IntranetSharingSettings(allowPeerAccess = next),
                ),
            )
        },
        onOpenBrowser = onOpenBrowser,
        onError = onError,
        onSaved = onSaved,
    )
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun HostMaintenanceSubTabSection(
    store: PebbleStore,
    hostId: String,
    hostSettings: HostSettingsResponse?,
    readOnly: Boolean,
    onError: (String) -> Unit,
    onSaved: (String) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    var showDebugLogs by remember(hostId) { mutableStateOf(false) }
    var diagUploading by remember(hostId) { mutableStateOf(false) }
    var diagNotice by remember(hostId) { mutableStateOf("") }
    val canSyncDebugLogs = store.isConnected && store.supports("debug.logs")

    HostSoftwareUpdateSection(store = store, peerId = hostId, readOnly = readOnly)

    HostLocalEmbeddingSection(
        store = store,
        peerId = hostId,
        initialIdleTimeoutSec = hostSettings?.effectiveIdleTimeoutSec ?: 300,
        initialMirrorUrl = hostSettings?.effectiveMirrorUrl.orEmpty(),
        readOnly = readOnly,
        onError = onError,
        onSaved = onSaved,
    )

    HostLocalASRSection(
        store = store,
        peerId = hostId,
        initialIdleTimeoutSec = hostSettings?.effectiveAsrIdleTimeoutSec ?: 300,
        initialMirrorUrl = hostSettings?.effectiveAsrMirrorUrl.orEmpty(),
        readOnly = readOnly,
        onError = onError,
        onSaved = onSaved,
    )

    HostVaultBridgeSection(
        store = store,
        peerId = hostId,
        readOnly = readOnly,
        onError = onError,
        onSaved = onSaved,
    )

    ConfigSnapshotsSection(store = store, peerId = hostId, readOnly = readOnly)

    if (!store.isConnected || store.supports("debug.logs")) {
        SectionHeader(store.t("debugLogsSection"))
        SectionCard {
            Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Button(
                        onClick = { showDebugLogs = true },
                        colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                    ) {
                        Text(store.t("debugLogsOpenBtn"), fontSize = PebbleFont.secondary)
                    }
                    OutlinedButton(
                        onClick = {
                            scope.launch {
                                diagUploading = true
                                diagNotice = ""
                                val n = ClientDiagnosticsLogger.flushNow(includeRecentIfEmpty = true)
                                diagNotice = store.t("debugLogsUploaded", mapOf("n" to n))
                                diagUploading = false
                            }
                        },
                        enabled = canSyncDebugLogs && !diagUploading,
                    ) {
                        Text(store.t("debugLogsUploadBtn"), fontSize = PebbleFont.secondary)
                    }
                }
                if (diagNotice.isNotEmpty()) {
                    Text(diagNotice, color = p.text2, fontSize = PebbleFont.caption)
                }
            }
        }
        SectionFooter(store.t("debugLogsDesc"))
        if (showDebugLogs) {
            DiagnosticsLogsSheet(store = store, initialSourceId = hostId, onDismiss = { showDebugLogs = false })
        }
    }
}

@Composable
private fun QrImageCard(bytes: ByteArray?) {
    val p = LocalPalette.current
    val bmp = remember(bytes) { bytes?.let { BitmapFactory.decodeByteArray(it, 0, it.size)?.asImageBitmap() } }
    Row(modifier = Modifier.fillMaxWidth().padding(vertical = 4.dp), horizontalArrangement = Arrangement.Center) {
        Surface(color = Color.White, shape = RoundedCornerShape(14.dp), border = BorderStroke(1.dp, p.s2)) {
            Box(modifier = Modifier.size(164.dp).padding(10.dp), contentAlignment = Alignment.Center) {
                if (bmp != null) {
                    Image(bitmap = bmp, contentDescription = null, filterQuality = FilterQuality.None, modifier = Modifier.size(144.dp))
                } else {
                    CircularProgressIndicator(modifier = Modifier.size(24.dp), strokeWidth = 2.dp, color = p.accent)
                }
            }
        }
    }
}

@Composable
private fun PairingLinkBlock(
    store: PebbleStore,
    baseLink: String,
    hasToken: Boolean,
    envRef: String,
    tokenVal: String,
    tokenShow: Boolean,
    busy: String,
    busyKey: String,
    onToggleReveal: () -> Unit,
    onCopyLink: () -> Unit,
) {
    val p = LocalPalette.current
    val canIncludeToken = hasToken && envRef.isEmpty()
    val revealed = if (canIncludeToken && tokenShow) buildPairingLink(baseLink, tokenVal) else null
    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Text(text = store.t(if (canIncludeToken) "pairingLinkTitle" else "tunnelAddressTitle"), color = p.text, fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold)
            TagPill(text = store.t(if (canIncludeToken) "pairingLinkWithToken" else "pairingLinkNoToken"), bg = if (canIncludeToken) p.sage else p.s2, fg = if (canIncludeToken) p.sageInk else p.text2)
        }
        if (canIncludeToken) {
            if (revealed != null) {
                SelectionContainer { Text(revealed, color = p.text2, fontSize = PebbleFont.caption, fontFamily = MonoFont) }
            } else {
                Text(maskedPairingLink(baseLink), color = p.text2, fontSize = PebbleFont.caption, fontFamily = MonoFont)
            }
        } else {
            SelectionContainer { Text(stripLinkFragment(baseLink), color = p.text2, fontSize = PebbleFont.caption, fontFamily = MonoFont) }
        }
        if (canIncludeToken) {
            Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End), verticalAlignment = Alignment.CenterVertically) {
                OutlinedButton(onClick = onToggleReveal, enabled = busy != "tc:reveal", contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp)) {
                    Text(store.t(if (tokenShow) "hide" else "show"), fontSize = PebbleFont.secondary, color = p.text)
                }
                Button(onClick = onCopyLink, enabled = busy != busyKey, colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent), contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp)) {
                    Text(store.t("copyPairLink"), fontSize = PebbleFont.secondary)
                }
            }
        } else {
            Text(
                text = if (envRef.isNotEmpty()) {
                    store.t("pairingLinkEnvNote", mapOf("ref" to envRef))
                } else {
                    store.t("pairingLinkNoTokenNote")
                },
                color = p.text2,
                fontSize = PebbleFont.caption,
            )
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun HostIntranetSettingsSection(
    store: PebbleStore,
    peer: MeshPeerItem,
    hostPeers: List<MeshPeerItem>,
    initialAllowPeerAccess: Boolean,
    readOnly: Boolean,
    onAllowPeerAccessUpdated: (Boolean) -> Unit,
    onOpenBrowser: ((IntranetServiceItem) -> Unit)?,
    onError: (String) -> Unit,
    onSaved: (String) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val peerId = peer.id
    var services by remember(peerId) { mutableStateOf<List<IntranetServiceItem>>(emptyList()) }
    var forwards by remember(peerId) { mutableStateOf<List<IntranetForwardView>>(emptyList()) }
    var hiddenPorts by remember(peerId) { mutableStateOf<List<Int>>(emptyList()) }
    var allowPeerAccess by remember(peerId, initialAllowPeerAccess) { mutableStateOf(initialAllowPeerAccess) }
    var loading by remember(peerId) { mutableStateOf(false) }
    var savingPolicy by remember(peerId) { mutableStateOf(false) }
    var servicesExpanded by remember(peerId) { mutableStateOf(false) }
    var serviceQuery by remember(peerId) { mutableStateOf("") }
    var addForwardExpanded by remember(peerId) { mutableStateOf(false) }
    var fwdTarget by remember(peerId, hostPeers) {
        mutableStateOf(hostPeers.firstOrNull { it.id != peerId }?.let { "host:${it.id}" } ?: "host:$peerId")
    }
    var fwdTargetMenuOpen by remember(peerId) { mutableStateOf(false) }
    var fwdRemotePort by remember(peerId) { mutableStateOf("") }
    var fwdLocalPort by remember(peerId) { mutableStateOf("") }
    var fwdName by remember(peerId) { mutableStateOf("") }
    var fwdBusy by remember(peerId) { mutableStateOf(false) }

    suspend fun reload(force: Boolean) {
        if (!store.isConnected || readOnly) return
        loading = true
        runCatching { store.fetchIntranetServices(force = force, peerId = peerId) }.getOrNull()?.let { res ->
            res.allowPeerAccess?.let { allowPeerAccess = it }
            services = res.services.orEmpty()
            hiddenPorts = res.hiddenPorts.orEmpty()
            res.forwards?.let { forwards = it }
        }
        runCatching { store.fetchIntranetForwards(peerId = peerId) }.onSuccess { forwards = it }
        loading = false
    }

    LaunchedEffect(store.isConnected, store.baseURL, store.authToken, peerId, readOnly) {
        reload(force = false)
    }

    SectionHeader(
        title = store.t("stageOnlineWebServices"),
        trailing = {
            IconButton(enabled = !loading && !readOnly, onClick = { scope.launch { reload(force = true) } }) {
                Icon(painter = painterResource(PebbleIcons.Refresh), contentDescription = store.t("refresh"), tint = p.text2, modifier = Modifier.size(18.dp))
            }
        },
    )
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Row(
                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(text = store.t("intranetAllowPeerAccess"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                PebbleSwitch(
                    checked = allowPeerAccess,
                    enabled = !readOnly && !savingPolicy,
                    onCheckedChange = { next ->
                        val prev = allowPeerAccess
                        allowPeerAccess = next
                        savingPolicy = true
                        onError("")
                        scope.launch {
                            runCatching {
                                val res = store.patchHostSettings(peerId, HostSettingsPatch(allowPeerAccess = next))
                                allowPeerAccess = res.effectiveAllowPeerAccess
                                onAllowPeerAccessUpdated(allowPeerAccess)
                                onSaved(store.t("nodeSettingsSaved"))
                                reload(force = false)
                            }.onFailure { err ->
                                allowPeerAccess = prev
                                onError(errText(err, store.t("saveFailed")))
                            }
                            savingPolicy = false
                        }
                    },
                )
            }
            CardDivider()
            if (services.isEmpty()) {
                Text(text = store.t("intranetNoServices"), color = p.mute, fontSize = PebbleFont.secondary)
            } else {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(min = 48.dp)
                        .clip(PebbleDimens.rowShape)
                        .clickable { servicesExpanded = !servicesExpanded }
                        .padding(vertical = 4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(text = store.t("stageOnlineWebServices"), color = p.text, fontSize = PebbleFont.body, fontWeight = FontWeight.Medium, modifier = Modifier.weight(1f))
                    Text(text = store.t("intranetServicesCount", mapOf("n" to services.size)), color = p.text2, fontSize = PebbleFont.secondary)
                    Icon(painter = painterResource(if (servicesExpanded) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore), contentDescription = null, tint = p.mute, modifier = Modifier.size(18.dp))
                }
                AnimatedVisibility(visible = servicesExpanded) {
                    val trimmedQ = serviceQuery.trim().lowercase()
                    val filtered = if (trimmedQ.isEmpty()) services else services.filter { svc ->
                        val title = svc.title.orEmpty().lowercase()
                        val proc = svc.process.orEmpty().lowercase()
                        val dev = svc.deviceName.lowercase()
                        val portStr = svc.port.toString()
                        title.contains(trimmedQ) || proc.contains(trimmedQ) || dev.contains(trimmedQ) || portStr.contains(trimmedQ) || ":$portStr".contains(trimmedQ)
                    }
                    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        OutlinedTextField(
                            value = serviceQuery,
                            onValueChange = { serviceQuery = it },
                            placeholder = { Text(store.t("intranetServicesSearchPh"), fontSize = PebbleFont.secondary) },
                            singleLine = true,
                            trailingIcon = if (serviceQuery.isNotEmpty()) {
                                {
                                    IconButton(onClick = { serviceQuery = "" }) {
                                        Icon(painter = painterResource(PebbleIcons.Close), contentDescription = store.t("clear"), tint = p.mute, modifier = Modifier.size(16.dp))
                                    }
                                }
                            } else {
                                null
                            },
                            shape = PebbleDimens.rowShape,
                            colors = pebbleFieldColors(),
                            textStyle = TextStyle(fontSize = PebbleFont.secondary, color = p.text),
                            modifier = Modifier.fillMaxWidth(),
                        )
                        if (filtered.isEmpty()) {
                            Text(text = store.t("intranetServicesNoMatch"), color = p.mute, fontSize = PebbleFont.secondary)
                        } else {
                            Column(
                                modifier = Modifier.fillMaxWidth().heightIn(max = 280.dp).verticalScroll(rememberScrollState()),
                                verticalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                filtered.forEachIndexed { idx, svc ->
                                    if (idx > 0) CardDivider()
                                    val titleText = svc.title?.takeIf { it.isNotBlank() } ?: svc.process?.takeIf { it.isNotBlank() } ?: "localhost:${svc.port}"
                                    Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                        Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                            Text(text = titleText, color = p.text, fontSize = PebbleFont.body, fontWeight = FontWeight.Medium, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                            Text(text = "${svc.deviceName} · :${svc.port}", color = p.mute, fontSize = PebbleFont.caption, fontFamily = MonoFont, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                        }
                                        if (onOpenBrowser != null) {
                                            OutlinedButton(onClick = { onOpenBrowser(svc) }, contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp)) {
                                                Text(text = store.t("stageOpenAction"), color = p.text, fontSize = PebbleFont.secondary)
                                            }
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }
            if (hiddenPorts.isNotEmpty()) {
                CardDivider()
                FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    hiddenPorts.forEach { port ->
                        OutlinedButton(
                            enabled = !readOnly,
                            onClick = {
                                scope.launch {
                                    runCatching { store.setIntranetPortHidden(port, false, peerId = peerId) }
                                    reload(force = true)
                                }
                            },
                            contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                        ) {
                            Text(text = ":$port ×", color = p.text2, fontSize = PebbleFont.caption, fontFamily = MonoFont)
                        }
                    }
                }
            }
        }
    }

    // Local Port Forwards on Target Host
    SectionHeader(
        title = store.t("intranetForwardsTitle"),
        trailing = {
            TextButton(
                enabled = !readOnly,
                onClick = { addForwardExpanded = !addForwardExpanded },
                contentPadding = PaddingValues(horizontal = 8.dp),
            ) {
                Text(
                    text = store.t(if (addForwardExpanded) "cancel" else "intranetForwardAdd"),
                    color = p.accent,
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.SemiBold,
                )
            }
        },
    )
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            if (addForwardExpanded) {
                val targetLabel = hostPeers.firstOrNull { "host:${it.id}" == fwdTarget }?.name?.ifBlank { fwdTarget } ?: fwdTarget
                Box(modifier = Modifier.fillMaxWidth()) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .heightIn(min = 48.dp)
                            .clip(PebbleDimens.rowShape)
                            .clickable { fwdTargetMenuOpen = true }
                            .padding(vertical = 6.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Text(store.t("intranetForwardRemoteDevice"), color = p.text2, fontSize = PebbleFont.secondary, modifier = Modifier.weight(1f))
                        Text(targetLabel, color = p.text, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium)
                        Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute)
                    }
                    DropdownMenu(expanded = fwdTargetMenuOpen, onDismissRequest = { fwdTargetMenuOpen = false }, containerColor = p.card) {
                        hostPeers.forEach { hp ->
                            DropdownMenuItem(
                                text = { Text(hp.name.ifBlank { hp.id }, color = p.text, fontSize = PebbleFont.body) },
                                onClick = {
                                    fwdTarget = "host:${hp.id}"
                                    fwdTargetMenuOpen = false
                                },
                            )
                        }
                    }
                }
                Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    OutlinedTextField(
                        value = fwdRemotePort,
                        onValueChange = { if (it.all { ch -> ch.isDigit() } && it.length <= 5) fwdRemotePort = it },
                        label = { Text(store.t("intranetForwardRemotePort"), fontSize = PebbleFont.caption) },
                        singleLine = true,
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                        shape = PebbleDimens.rowShape,
                        colors = pebbleFieldColors(),
                        modifier = Modifier.weight(1f),
                    )
                    OutlinedTextField(
                        value = fwdLocalPort,
                        onValueChange = { if (it.all { ch -> ch.isDigit() } && it.length <= 5) fwdLocalPort = it },
                        label = { Text(store.t("intranetForwardLocalPort"), fontSize = PebbleFont.caption) },
                        singleLine = true,
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                        shape = PebbleDimens.rowShape,
                        colors = pebbleFieldColors(),
                        modifier = Modifier.weight(1f),
                    )
                }
                OutlinedTextField(
                    value = fwdName,
                    onValueChange = { fwdName = it },
                    placeholder = { Text(store.t("intranetForwardNamePh"), fontSize = PebbleFont.secondary) },
                    singleLine = true,
                    shape = PebbleDimens.rowShape,
                    colors = pebbleFieldColors(),
                    modifier = Modifier.fillMaxWidth(),
                )
                val rp = fwdRemotePort.toIntOrNull()
                val lp = fwdLocalPort.toIntOrNull()
                Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
                    Button(
                        enabled = !fwdBusy && rp != null && rp in 1..65535 && lp != null && lp in 1..65535 && fwdTarget.isNotBlank(),
                        onClick = {
                            if (rp == null || lp == null) return@Button
                            fwdBusy = true
                            onError("")
                            scope.launch {
                                try {
                                    val res = store.upsertIntranetForward(
                                        name = fwdName.trim().ifEmpty { null },
                                        target = fwdTarget,
                                        remotePort = rp,
                                        localPort = lp,
                                        enabled = true,
                                        peerId = peerId,
                                    )
                                    forwards = res.forwards.orEmpty()
                                    fwdRemotePort = ""
                                    fwdLocalPort = ""
                                    fwdName = ""
                                    addForwardExpanded = false
                                    onSaved(store.t("intranetForwardSaved"))
                                } catch (e: Throwable) {
                                    onError(errText(e, store.t("saveFailed")))
                                } finally {
                                    fwdBusy = false
                                }
                            }
                        },
                        colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                    ) {
                        Text(store.t("save"), fontSize = PebbleFont.secondary)
                    }
                }
                if (forwards.isNotEmpty()) CardDivider()
            }
            if (forwards.isEmpty() && !addForwardExpanded) {
                Text(store.t("intranetForwardsDesc"), color = p.mute, fontSize = PebbleFont.caption)
            } else {
                forwards.forEachIndexed { idx, fwd ->
                    if (idx > 0) CardDivider()
                    val statusPair = when (fwd.status) {
                        "listening" -> store.t("intranetForwardStatusListening") to p.sageInk
                        "port_in_use" -> store.t("intranetForwardStatusPortInUse", mapOf("port" to fwd.localPort)) to p.danger
                        "disabled" -> store.t("intranetForwardStatusDisabled") to p.mute
                        else -> (fwd.error?.takeIf { it.isNotBlank() } ?: store.t("intranetForwardStatusError")) to p.danger
                    }
                    Row(
                        modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            val title = fwd.name?.takeIf { it.isNotBlank() } ?: "${fwd.deviceName?.ifBlank { fwd.target } ?: fwd.target} :${fwd.remotePort}"
                            Text(title, color = p.text, fontSize = PebbleFont.body, fontWeight = FontWeight.Medium, maxLines = 1, overflow = TextOverflow.Ellipsis)
                            Text(
                                text = ":${fwd.remotePort} → localhost:${fwd.localPort}",
                                color = p.text2,
                                fontSize = PebbleFont.caption,
                                fontFamily = MonoFont,
                            )
                            Text(statusPair.first, color = statusPair.second, fontSize = PebbleFont.caption)
                        }
                        PebbleSwitch(
                            checked = fwd.enabled,
                            enabled = !readOnly && !fwdBusy,
                            onCheckedChange = { nextEnabled ->
                                fwdBusy = true
                                scope.launch {
                                    runCatching {
                                        val res = store.upsertIntranetForward(
                                            id = fwd.id,
                                            name = fwd.name,
                                            target = fwd.target,
                                            remotePort = fwd.remotePort,
                                            localPort = fwd.localPort,
                                            enabled = nextEnabled,
                                            peerId = peerId,
                                        )
                                        forwards = res.forwards.orEmpty()
                                        onSaved(store.t("intranetForwardSaved"))
                                    }.onFailure { onError(errText(it, store.t("saveFailed"))) }
                                    fwdBusy = false
                                }
                            },
                        )
                        IconButton(
                            enabled = !readOnly && !fwdBusy,
                            onClick = {
                                fwdBusy = true
                                scope.launch {
                                    runCatching {
                                        forwards = store.deleteIntranetForward(fwd.id, peerId = peerId)
                                        onSaved(store.t("intranetForwardDeleted"))
                                    }.onFailure { onError(errText(it, store.t("opFailed"))) }
                                    fwdBusy = false
                                }
                            },
                        ) {
                            Icon(
                                painter = painterResource(PebbleIcons.DeleteOutline),
                                contentDescription = store.t("delete"),
                                tint = p.danger,
                                modifier = Modifier.size(18.dp),
                            )
                        }
                    }
                }
            }
        }
    }
    SectionFooter(store.t("intranetForwardsDesc"))
}

internal fun formatMinutesSeconds(totalSeconds: Int): String {
    val safe = if (totalSeconds < 0) 0 else totalSeconds
    val mins = safe / 60
    val secs = safe % 60
    val sb = StringBuilder(8)
    sb.append(mins)
    sb.append(':')
    if (secs < 10) sb.append('0')
    sb.append(secs)
    return sb.toString()
}
