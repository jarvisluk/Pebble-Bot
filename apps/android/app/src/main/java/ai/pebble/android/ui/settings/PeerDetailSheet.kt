package ai.pebble.android.ui.settings

import androidx.compose.foundation.background
import androidx.compose.foundation.border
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
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.FilterChip
import androidx.compose.material3.FilterChipDefaults
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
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
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.ALL_DEVICE_PERMISSIONS
import ai.pebble.android.data.DEVICE_MAX_PERM_OPTIONS
import ai.pebble.android.data.DEVICE_ROLE_TIERS
import ai.pebble.android.data.MeshPeerItem
import ai.pebble.android.data.NodeAuthorizedWorkspace
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.PeerGatesPatch
import ai.pebble.android.data.canEditPeerGates
import ai.pebble.android.data.canEditPeerWorkspaces
import ai.pebble.android.data.effectivePeerPermissions
import ai.pebble.android.data.errText
import ai.pebble.android.data.fallbackAuthorizedWorkspaces
import ai.pebble.android.data.formatDeviceGateError
import ai.pebble.android.data.isWorkspaceBoundToProjectError
import ai.pebble.android.data.normalizeDeviceMaxPermMode
import ai.pebble.android.data.resolvePeerRoleTier
import ai.pebble.android.data.toggleDevicePermission
import ai.pebble.android.data.wouldLeaveNoExecutableHost
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.PebbleSwitch
import ai.pebble.android.ui.theme.TagPill
import ai.pebble.android.ui.theme.pebbleFieldColors
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch

private fun pathBasename(rawPath: String): String {
    val clean = rawPath.trimEnd('/', '\\')
    val idx = maxOf(clean.lastIndexOf('/'), clean.lastIndexOf('\\'))
    return if (idx >= 0) clean.substring(idx + 1) else clean
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
internal fun PeerDetailSheet(
    store: PebbleStore,
    peer: MeshPeerItem,
    autoIndex: Int,
    autoTotal: Int,
    onlineExecutableHostCount: Int = 1,
    selfVersion: String,
    selfCanUpdate: Boolean,
    minPeerVersion: String?,
    minNodeVersion: String?,
    busy: Boolean,
    onDismiss: () -> Unit,
    onMoveAutoPeer: (String, Int) -> Unit,
    onChangeScheduleMode: (String, String) -> Unit,
    onOpenDesktop: (String) -> Unit,
    onManageHarnesses: ((String) -> Unit)? = null,
    onPullUpdate: (MeshPeerItem) -> Unit,
    onRemovePeer: (MeshPeerItem) -> Unit,
    onSaved: (String) -> Unit = {},
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val isHostDevice = peer.scheduleMode != "client_only"
    val canEditWorkspaces = canEditPeerWorkspaces(peer)
    val canEditGates = canEditPeerGates(peer)
    val targetPeerId = if (peer.isSelf) null else peer.id
    val isThinNode = peer.sourceKind == "node"
    val currentRoleTier = resolvePeerRoleTier(peer)
    val currentMaxPermMode = normalizeDeviceMaxPermMode(peer.maxPermissionMode)
    val currentPerms = effectivePeerPermissions(peer)

    var fetchedWorkspaces by remember(peer.id) { mutableStateOf<List<NodeAuthorizedWorkspace>?>(null) }
    var fetchedRestrictWorkspaces by remember(peer.id) { mutableStateOf<Boolean?>(null) }
    var wsLoading by remember(peer.id) { mutableStateOf(false) }
    var wsBusy by remember(peer.id) { mutableStateOf(false) }
    var policyBusy by remember(peer.id) { mutableStateOf(false) }
    var gateBusy by remember(peer.id) { mutableStateOf(false) }
    var gateError by remember(peer.id) { mutableStateOf("") }
    var wsError by remember(peer.id) { mutableStateOf("") }
    var policyError by remember(peer.id) { mutableStateOf("") }
    var newPath by remember(peer.id) { mutableStateOf("") }
    var pendingRemoveWorkspace by remember(peer.id) { mutableStateOf<NodeAuthorizedWorkspace?>(null) }
    var pendingGateConfirm by remember(peer.id) { mutableStateOf<PeerGatesPatch?>(null) }
    var roleMenuOpen by remember(peer.id) { mutableStateOf(false) }
    var maxPermMenuOpen by remember(peer.id) { mutableStateOf(false) }

    LaunchedEffect(peer.id, peer.isSelf, peer.online, canEditWorkspaces) {
        fetchedWorkspaces = null
        fetchedRestrictWorkspaces = null
        wsError = ""
        policyError = ""
        gateError = ""
        newPath = ""
        wsBusy = false
        policyBusy = false
        gateBusy = false
        pendingRemoveWorkspace = null
        pendingGateConfirm = null
        if (!canEditWorkspaces) {
            wsLoading = false
            return@LaunchedEffect
        }
        wsLoading = true
        try {
            val res = store.fetchNodeWorkspaces(peerId = targetPeerId)
            fetchedWorkspaces = res.workspaces
            fetchedRestrictWorkspaces = res.restrictWorkspaces
            wsError = ""
            policyError = ""
        } catch (e: CancellationException) {
            throw e
        } catch (e: Throwable) {
            wsError = errText(e, store.t("opFailed"))
        } finally {
            wsLoading = false
        }
    }

    fun roleTierLabel(tier: String): String = when (tier) {
        "primary" -> store.t("nodePriorityPrimary")
        "standard" -> store.t("nodePriorityStandard")
        "on_demand" -> store.t("nodePriorityOnDemand")
        "client_only" -> store.t("nodePriorityClientOnly")
        else -> tier
    }

    fun permLabelKey(perm: String): String = when (perm) {
        "agent" -> "devicePermAgent"
        "exec" -> "devicePermExec"
        "files" -> "devicePermFiles"
        "desktop" -> "devicePermDesktop"
        else -> perm
    }

    fun executeGatePatch(patch: PeerGatesPatch) {
        if (busy || gateBusy || !canEditGates) return
        gateBusy = true
        gateError = ""
        scope.launch {
            try {
                store.updatePeerGates(peer, patch)
                onSaved(store.t("settingsSaved"))
            } catch (e: CancellationException) {
                throw e
            } catch (e: Throwable) {
                gateError = formatDeviceGateError(e, store::t)
            } finally {
                gateBusy = false
            }
        }
    }

    fun applyGatePatchWithSafeguard(patch: PeerGatesPatch) {
        if (busy || gateBusy || !canEditGates) return
        if (wouldLeaveNoExecutableHost(peer, patch, onlineExecutableHostCount)) {
            pendingGateConfirm = patch
            return
        }
        executeGatePatch(patch)
    }

    val fallbackList = remember(peer.workspaces) { fallbackAuthorizedWorkspaces(peer.workspaces) }
    val workspaces = if (canEditWorkspaces && fetchedWorkspaces != null) {
        fetchedWorkspaces!!
    } else {
        fallbackList
    }
    val restrictWorkspaces = if (canEditWorkspaces && fetchedRestrictWorkspaces != null) {
        fetchedRestrictWorkspaces!!
    } else {
        peer.restrictWorkspaces
    }

    fun toggleRestrictWorkspaces(next: Boolean) {
        if (busy || wsBusy || policyBusy || !canEditWorkspaces) return
        val prev = fetchedRestrictWorkspaces
        policyBusy = true
        policyError = ""
        wsError = ""
        fetchedRestrictWorkspaces = next
        scope.launch {
            try {
                val res = store.updateNodeWorkspacePolicy(restrictWorkspaces = next, peerId = targetPeerId)
                fetchedRestrictWorkspaces = res.restrictWorkspaces
                fetchedWorkspaces = res.workspaces
                onSaved(store.t("settingsSaved"))
            } catch (e: CancellationException) {
                fetchedRestrictWorkspaces = prev
                throw e
            } catch (e: Throwable) {
                fetchedRestrictWorkspaces = prev
                policyError = errText(e, store.t("saveFailed"))
            } finally {
                policyBusy = false
            }
        }
    }

    fun submitAddWorkspace() {
        val trimmed = newPath.trim()
        if (trimmed.isEmpty() || busy || wsBusy || policyBusy || !canEditWorkspaces) return
        wsBusy = true
        wsError = ""
        policyError = ""
        scope.launch {
            try {
                val res = store.addNodeWorkspace(path = trimmed, peerId = targetPeerId)
                fetchedWorkspaces = if (res.workspaces.isNotEmpty() || res.workspace == null) {
                    res.workspaces
                } else {
                    workspaces + res.workspace
                }
                res.restrictWorkspaces?.let { fetchedRestrictWorkspaces = it }
                newPath = ""
                onSaved(store.t("settingsSaved"))
            } catch (e: CancellationException) {
                throw e
            } catch (e: Throwable) {
                wsError = errText(e, store.t("saveFailed"))
            } finally {
                wsBusy = false
            }
        }
    }

    fun executeRemoveWorkspace(ws: NodeAuthorizedWorkspace) {
        if (ws.isSyncedProject || busy || wsBusy || policyBusy || !canEditWorkspaces) return
        wsBusy = true
        wsError = ""
        policyError = ""
        scope.launch {
            try {
                val res = store.removeNodeWorkspace(id = ws.id, peerId = targetPeerId)
                fetchedWorkspaces = res.workspaces
                res.restrictWorkspaces?.let { fetchedRestrictWorkspaces = it }
                onSaved(store.t("settingsSaved"))
            } catch (e: CancellationException) {
                throw e
            } catch (e: Throwable) {
                wsError = if (isWorkspaceBoundToProjectError(e)) {
                    store.t("peerAuthorizedFolderBoundHint")
                } else {
                    errText(e, store.t("opFailed"))
                }
            } finally {
                wsBusy = false
            }
        }
    }

    val compatText = when (peer.compatStatus) {
        "incompatible" -> {
            val min = peer.requiredVersion?.takeIf { it.isNotBlank() }
                ?: if (peer.sourceKind == "node") minNodeVersion.orEmpty() else minPeerVersion.orEmpty()
            if (peer.compatReason == "local_version_too_old") {
                store.t("devicesCompatIncompatibleLocal", mapOf("min" to min))
            } else {
                store.t("devicesCompatIncompatiblePeer", mapOf("min" to min))
            }
        }
        "outdated" -> store.t("devicesCompatOutdated")
        else -> ""
    }
    val activeUpdate = isActiveUpdateState(peer.updateState)
    val osArch = listOfNotNull(
        peer.os?.takeIf { it.isNotBlank() },
        peer.arch?.takeIf { it.isNotBlank() },
    ).joinToString("/")
    val ver = peer.version?.trim()?.takeIf { it.isNotEmpty() }?.let { "v$it" }.orEmpty()
    val statePart = if (activeUpdate) store.t("devicesUpdatingState") else compatText
    val rttPart = peer.rttMs?.takeIf { it > 0 }?.let { "$it ms" }.orEmpty()
    val summaryLine = listOf(osArch, ver, statePart, rttPart).filter { it.isNotBlank() }.joinToString(" · ")
    val canOpenDesktop = !peer.desktopTarget.isNullOrBlank() && (peer.isSelf || peer.online)
    val peerVer = peer.version?.trim().orEmpty()
    val canPullUpdate = !peer.isSelf &&
        peer.online &&
        selfCanUpdate &&
        selfVersion.isNotBlank() &&
        peerVer.isNotEmpty() &&
        PebbleStore.isSemVerNewer(peerVer, selfVersion)

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
        containerColor = p.card,
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .imePadding()
                .verticalScroll(rememberScrollState())
                .padding(horizontal = 20.dp, vertical = 12.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(
                    text = peer.name.ifBlank { peer.id },
                    color = p.text,
                    fontSize = PebbleFont.title,
                    fontWeight = FontWeight.Bold,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f),
                )
                TagPill(
                    text = store.t(if (peer.online) "online" else "offline"),
                    bg = if (peer.online) p.sage else p.s1,
                    fg = if (peer.online) p.sageInk else p.mute,
                )
                if (peer.onBattery == true) {
                    TagPill(store.t("meshBatteryBadge"), p.s1, p.mute)
                }
            }
            if (summaryLine.isNotEmpty()) {
                Text(
                    text = summaryLine,
                    color = if (peer.compatStatus == "incompatible") p.danger else p.text2,
                    fontSize = PebbleFont.secondary,
                    fontFamily = MonoFont,
                )
            }
            CardDivider()
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Text(
                    text = store.t("meshScheduleSection"),
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.SemiBold,
                )
                Box(modifier = Modifier.fillMaxWidth()) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .heightIn(min = 48.dp)
                            .clip(PebbleDimens.rowShape)
                            .clickable(enabled = canEditGates && !busy && !gateBusy) { roleMenuOpen = true }
                            .padding(vertical = 8.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Text(
                            text = store.t("deviceRoleLabel"),
                            color = p.text,
                            fontSize = PebbleFont.body,
                            modifier = Modifier.weight(1f),
                        )
                        Text(
                            text = roleTierLabel(currentRoleTier),
                            color = if (canEditGates) p.text2 else p.mute,
                            fontSize = PebbleFont.secondary,
                            fontWeight = FontWeight.Medium,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.widthIn(max = 180.dp),
                        )
                        Icon(
                            painter = painterResource(PebbleIcons.ArrowDropDown),
                            contentDescription = null,
                            tint = p.mute,
                        )
                    }
                    DropdownMenu(
                        expanded = roleMenuOpen,
                        onDismissRequest = { roleMenuOpen = false },
                        containerColor = p.card,
                    ) {
                        DEVICE_ROLE_TIERS.forEach { tier ->
                            DropdownMenuItem(
                                text = { Text(roleTierLabel(tier), color = p.text, fontSize = PebbleFont.body) },
                                trailingIcon = if (tier == currentRoleTier) {
                                    {
                                        Icon(
                                            painter = painterResource(PebbleIcons.Check),
                                            contentDescription = null,
                                            tint = p.accent,
                                            modifier = Modifier.size(16.dp),
                                        )
                                    }
                                } else {
                                    null
                                },
                                onClick = {
                                    roleMenuOpen = false
                                    if (tier != currentRoleTier) {
                                        applyGatePatchWithSafeguard(PeerGatesPatch(priorityTier = tier))
                                    }
                                },
                            )
                        }
                    }
                }
                if (peer.scheduleMode == "client_only") {
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        TagPill(store.t("meshScheduleClientOnly"), p.s1, p.mute)
                        if (canEditGates) {
                            FilledTonalButton(
                                enabled = !busy && !gateBusy,
                                onClick = { executeGatePatch(PeerGatesPatch(priorityTier = "standard")) },
                                modifier = Modifier.heightIn(min = 48.dp),
                                contentPadding = PaddingValues(horizontal = 14.dp, vertical = 8.dp),
                            ) {
                                Text(
                                    text = store.t("deviceRoleRestoreHost"),
                                    fontSize = PebbleFont.secondary,
                                    fontWeight = FontWeight.SemiBold,
                                )
                            }
                        }
                    }
                    Text(text = store.t("nodePriorityClientOnlyDesc"), color = p.mute, fontSize = PebbleFont.caption)
                } else {
                    val chipColors = FilterChipDefaults.filterChipColors(
                        selectedContainerColor = p.accent,
                        selectedLabelColor = p.onAccent,
                        containerColor = p.s1,
                        labelColor = p.text,
                    )
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        val autoLabel = if (peer.scheduleMode == "auto" && peer.scheduleRank > 0) {
                            "${store.t("meshScheduleAuto")} · #${peer.scheduleRank}"
                        } else {
                            store.t("meshScheduleAuto")
                        }
                        FilterChip(
                            selected = peer.scheduleMode == "auto",
                            enabled = !busy && !gateBusy,
                            onClick = { if (peer.scheduleMode != "auto") onChangeScheduleMode(peer.id, "auto") },
                            modifier = Modifier.heightIn(min = 48.dp),
                            label = { Text(autoLabel, fontSize = PebbleFont.secondary) },
                            colors = chipColors,
                            border = null,
                        )
                        FilterChip(
                            selected = peer.scheduleMode == "on_demand",
                            enabled = !busy && !gateBusy,
                            onClick = { if (peer.scheduleMode != "on_demand") onChangeScheduleMode(peer.id, "on_demand") },
                            modifier = Modifier.heightIn(min = 48.dp),
                            label = { Text(store.t("meshScheduleOnDemand"), fontSize = PebbleFont.secondary) },
                            colors = chipColors,
                            border = null,
                        )
                    }
                    if (peer.scheduleMode == "auto" && autoTotal > 1) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            OutlinedButton(
                                onClick = { onMoveAutoPeer(peer.id, -1) },
                                enabled = !busy && !gateBusy && autoIndex > 0,
                                modifier = Modifier
                                    .weight(1f)
                                    .heightIn(min = 48.dp),
                                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 8.dp),
                            ) {
                                Icon(
                                    painter = painterResource(PebbleIcons.ArrowUpward),
                                    contentDescription = null,
                                    tint = if (!busy && !gateBusy && autoIndex > 0) p.text else p.mute,
                                    modifier = Modifier.size(16.dp),
                                )
                                Text(
                                    text = store.t("meshMoveUp"),
                                    color = if (!busy && !gateBusy && autoIndex > 0) p.text else p.mute,
                                    fontSize = PebbleFont.secondary,
                                    modifier = Modifier.padding(start = 6.dp),
                                )
                            }
                            OutlinedButton(
                                onClick = { onMoveAutoPeer(peer.id, 1) },
                                enabled = !busy && !gateBusy && autoIndex in 0 until autoTotal - 1,
                                modifier = Modifier
                                    .weight(1f)
                                    .heightIn(min = 48.dp),
                                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 8.dp),
                            ) {
                                Icon(
                                    painter = painterResource(PebbleIcons.ArrowDownward),
                                    contentDescription = null,
                                    tint = if (!busy && !gateBusy && autoIndex in 0 until autoTotal - 1) p.text else p.mute,
                                    modifier = Modifier.size(16.dp),
                                )
                                Text(
                                    text = store.t("meshMoveDown"),
                                    color = if (!busy && !gateBusy && autoIndex in 0 until autoTotal - 1) p.text else p.mute,
                                    fontSize = PebbleFont.secondary,
                                    modifier = Modifier.padding(start = 6.dp),
                                )
                            }
                        }
                    } else if (peer.scheduleMode == "on_demand") {
                        Text(text = store.t("meshOnDemandHint"), color = p.mute, fontSize = PebbleFont.caption)
                    }
                }
            }
            CardDivider()
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Text(
                    text = store.t("deviceGatesSection"),
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.SemiBold,
                )
                Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Box(modifier = Modifier.fillMaxWidth()) {
                        val maxPermLabel = if (currentMaxPermMode.isEmpty()) {
                            store.t("deviceMaxPermModeUnlimited")
                        } else {
                            store.t("permMode_$currentMaxPermMode")
                        }
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .heightIn(min = 48.dp)
                                .clip(PebbleDimens.rowShape)
                                .clickable(enabled = canEditGates && !busy && !gateBusy) { maxPermMenuOpen = true }
                                .padding(vertical = 8.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Text(
                                text = store.t("deviceMaxPermModeLabel"),
                                color = p.text,
                                fontSize = PebbleFont.body,
                                modifier = Modifier.weight(1f),
                            )
                            Text(
                                text = maxPermLabel,
                                color = if (canEditGates) p.text2 else p.mute,
                                fontSize = PebbleFont.secondary,
                                fontWeight = FontWeight.Medium,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.widthIn(max = 180.dp),
                            )
                            Icon(
                                painter = painterResource(PebbleIcons.ArrowDropDown),
                                contentDescription = null,
                                tint = p.mute,
                            )
                        }
                        DropdownMenu(
                            expanded = maxPermMenuOpen,
                            onDismissRequest = { maxPermMenuOpen = false },
                            containerColor = p.card,
                        ) {
                            DEVICE_MAX_PERM_OPTIONS.forEach { opt ->
                                val optLabel = if (opt.isEmpty()) {
                                    store.t("deviceMaxPermModeUnlimited")
                                } else {
                                    store.t("permMode_$opt")
                                }
                                DropdownMenuItem(
                                    text = { Text(optLabel, color = p.text, fontSize = PebbleFont.body) },
                                    trailingIcon = if (opt == currentMaxPermMode) {
                                        {
                                            Icon(
                                                painter = painterResource(PebbleIcons.Check),
                                                contentDescription = null,
                                                tint = p.accent,
                                                modifier = Modifier.size(16.dp),
                                            )
                                        }
                                    } else {
                                        null
                                    },
                                    onClick = {
                                        maxPermMenuOpen = false
                                        if (opt != currentMaxPermMode) {
                                            applyGatePatchWithSafeguard(PeerGatesPatch(maxPermissionMode = opt))
                                        }
                                    },
                                )
                            }
                        }
                    }
                    Text(
                        text = store.t("deviceMaxPermModeHint"),
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                    )
                }
                Text(
                    text = store.t("deviceCapabilitiesLabel"),
                    color = p.text2,
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.SemiBold,
                )
                ALL_DEVICE_PERMISSIONS.forEach { perm ->
                    val enabled = perm in currentPerms
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .heightIn(min = 48.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        Text(
                            text = store.t(permLabelKey(perm)),
                            color = p.text,
                            fontSize = PebbleFont.body,
                            modifier = Modifier.weight(1f),
                        )
                        PebbleSwitch(
                            checked = enabled,
                            enabled = canEditGates && !busy && !gateBusy,
                            onCheckedChange = { next ->
                                val nextPerms = toggleDevicePermission(currentPerms, perm, next)
                                applyGatePatchWithSafeguard(PeerGatesPatch(permissions = nextPerms))
                            },
                        )
                    }
                }
                if (!isThinNode) {
                    CardDivider()
                    Text(
                        text = store.t("desktopSharingTitle"),
                        color = p.text2,
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.SemiBold,
                    )
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .heightIn(min = 48.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        Text(
                            text = store.t("desktopAllowPeerView"),
                            color = p.text,
                            fontSize = PebbleFont.body,
                            modifier = Modifier.weight(1f),
                        )
                        PebbleSwitch(
                            checked = peer.allowPeerView,
                            enabled = canEditGates && !busy && !gateBusy,
                            onCheckedChange = { next ->
                                executeGatePatch(PeerGatesPatch(allowPeerView = next))
                            },
                        )
                    }
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .heightIn(min = 48.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        Text(
                            text = store.t("desktopAllowPeerControl"),
                            color = p.text,
                            fontSize = PebbleFont.body,
                            modifier = Modifier.weight(1f),
                        )
                        PebbleSwitch(
                            checked = peer.allowPeerControl,
                            enabled = canEditGates && !busy && !gateBusy,
                            onCheckedChange = { next ->
                                executeGatePatch(PeerGatesPatch(allowPeerControl = next))
                            },
                        )
                    }
                    if (peer.scheduleMode != "client_only") {
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .heightIn(min = 48.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(12.dp),
                        ) {
                            Text(
                                text = store.t("intranetAllowPeerAccessShort"),
                                color = p.text,
                                fontSize = PebbleFont.body,
                                modifier = Modifier.weight(1f),
                            )
                            PebbleSwitch(
                                checked = peer.allowPeerIntranet,
                                enabled = canEditGates && !busy && !gateBusy,
                                onCheckedChange = { next ->
                                    executeGatePatch(PeerGatesPatch(allowPeerIntranet = next))
                                },
                            )
                        }
                    }
                }
                if (gateError.isNotEmpty()) {
                    Text(
                        text = gateError,
                        color = p.danger,
                        fontSize = PebbleFont.caption,
                    )
                }
            }
            val harnesses = peer.harnesses.orEmpty()
            val embedModels = peer.embeddingModels.orEmpty()
            val bots = peer.activeBots.orEmpty()
            if (harnesses.isNotEmpty() || embedModels.isNotEmpty() || bots.isNotEmpty()) {
                CardDivider()
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(
                        text = store.t("meshCapabilitiesSection"),
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.SemiBold,
                    )
                    if (harnesses.isNotEmpty()) {
                        Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                            Text(store.t("nodeHarnesses"), color = p.text2, fontSize = PebbleFont.caption)
                            FlowRow(
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                                verticalArrangement = Arrangement.spacedBy(6.dp),
                            ) {
                                harnesses.forEach { h -> TagPill(h, p.s1, p.text2) }
                            }
                        }
                    }
                    if (embedModels.isNotEmpty()) {
                        Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                            Text(store.t("meshEmbeddingLabel"), color = p.text2, fontSize = PebbleFont.caption)
                            FlowRow(
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                                verticalArrangement = Arrangement.spacedBy(6.dp),
                            ) {
                                val warm = peer.embeddingWarm == true
                                embedModels.forEach { m ->
                                    val lbl = if (warm) "$m · ${store.t("meshEmbeddingWarm")}" else m
                                    TagPill(lbl, if (warm) p.sage else p.s1, if (warm) p.sageInk else p.text2)
                                }
                            }
                        }
                    }
                    if (bots.isNotEmpty()) {
                        Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                            Text(store.t("meshActiveBots"), color = p.text2, fontSize = PebbleFont.caption)
                            FlowRow(
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                                verticalArrangement = Arrangement.spacedBy(6.dp),
                            ) {
                                bots.forEach { b -> TagPill(b.name?.takeIf { it.isNotBlank() } ?: b.id, p.sage, p.sageInk) }
                            }
                        }
                    }
                }
            }
            if (isHostDevice) {
                CardDivider()
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .heightIn(min = 48.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(12.dp),
                        ) {
                            Column(
                                modifier = Modifier.weight(1f),
                                verticalArrangement = Arrangement.spacedBy(2.dp),
                            ) {
                                Text(
                                    text = store.t("peerWorkspaceRestrictTitle"),
                                    color = p.text,
                                    fontSize = PebbleFont.body,
                                    fontWeight = FontWeight.Medium,
                                )
                                Text(
                                    text = store.t(
                                        if (restrictWorkspaces) {
                                            "peerWorkspaceRestrictOnSummary"
                                        } else {
                                            "peerWorkspaceRestrictOffSummary"
                                        },
                                    ),
                                    color = if (restrictWorkspaces) p.sageInk else p.text2,
                                    fontSize = PebbleFont.caption,
                                    fontWeight = if (restrictWorkspaces) FontWeight.Medium else FontWeight.Normal,
                                )
                            }
                            PebbleSwitch(
                                checked = restrictWorkspaces,
                                enabled = canEditWorkspaces && !busy && !wsBusy && !policyBusy,
                                onCheckedChange = { next -> toggleRestrictWorkspaces(next) },
                            )
                        }
                        Text(
                            text = store.t("peerWorkspaceRestrictHint"),
                            color = p.text2,
                            fontSize = PebbleFont.caption,
                        )
                        if (policyError.isNotEmpty()) {
                            Text(
                                text = policyError,
                                color = p.danger,
                                fontSize = PebbleFont.caption,
                            )
                        }
                    }
                    CardDivider()
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Text(
                            text = store.t("peerAuthorizedFoldersTitle"),
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                            fontWeight = FontWeight.SemiBold,
                            modifier = Modifier.weight(1f),
                        )
                        if (wsLoading) {
                            CircularProgressIndicator(
                                modifier = Modifier.size(14.dp),
                                strokeWidth = 2.dp,
                                color = p.text2,
                            )
                        }
                    }
                    Text(
                        text = store.t(
                            if (canEditWorkspaces) "peerAuthorizedFoldersHint" else "peerAuthorizedFolderOfflineHint",
                        ),
                        color = p.text2,
                        fontSize = PebbleFont.caption,
                    )
                    if (workspaces.isEmpty()) {
                        Box(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(PebbleDimens.rowShape)
                                .background(p.s1)
                                .padding(12.dp),
                        ) {
                            Text(
                                text = store.t(if (wsLoading) "loading" else "peerAuthorizedFoldersEmpty"),
                                color = p.mute,
                                fontSize = PebbleFont.secondary,
                            )
                        }
                    } else {
                        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                            workspaces.forEach { ws ->
                                val displayPath = ws.displayLabel
                                val base = pathBasename(ws.path)
                                val showName = ws.name.isNotBlank() && ws.name != base && ws.name != displayPath
                                val isSyncedProject = ws.isSyncedProject
                                val isMissing = ws.isMissing
                                val rowShape = RoundedCornerShape(12.dp)
                                Row(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .clip(rowShape)
                                        .background(p.s1)
                                        .border(0.5.dp, p.s2, rowShape)
                                        .padding(start = 12.dp, end = 4.dp, top = 8.dp, bottom = 8.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                                ) {
                                    Column(
                                        modifier = Modifier
                                            .weight(1f)
                                            .padding(end = if (canEditWorkspaces) 0.dp else 8.dp),
                                        verticalArrangement = Arrangement.spacedBy(4.dp),
                                    ) {
                                        Text(
                                            text = displayPath,
                                            color = p.text,
                                            fontSize = PebbleFont.secondary,
                                            fontFamily = MonoFont,
                                            fontWeight = FontWeight.Medium,
                                        )
                                        if (isSyncedProject || isMissing) {
                                            FlowRow(
                                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                                                verticalArrangement = Arrangement.spacedBy(4.dp),
                                            ) {
                                                if (isSyncedProject) {
                                                    TagPill(
                                                        text = store.t("peerAuthorizedFolderSyncedBadge"),
                                                        bg = p.sage,
                                                        fg = p.sageInk,
                                                    )
                                                }
                                                if (isMissing) {
                                                    TagPill(
                                                        text = store.t("peerAuthorizedFolderMissingBadge"),
                                                        bg = p.busy.copy(alpha = 0.16f),
                                                        fg = p.busyInk,
                                                    )
                                                }
                                            }
                                        }
                                        if (showName) {
                                            Text(
                                                text = ws.name,
                                                color = p.text2,
                                                fontSize = PebbleFont.caption,
                                            )
                                        }
                                        if (isSyncedProject) {
                                            Text(
                                                text = store.t("peerAuthorizedFolderBoundHint"),
                                                color = p.mute,
                                                fontSize = PebbleFont.caption,
                                            )
                                        }
                                    }
                                    if (canEditWorkspaces) {
                                        IconButton(
                                            enabled = !busy && !wsBusy && !policyBusy && !isSyncedProject,
                                            onClick = { pendingRemoveWorkspace = ws },
                                        ) {
                                            Icon(
                                                painter = painterResource(PebbleIcons.DeleteOutline),
                                                contentDescription = store.t(
                                                    if (isSyncedProject) {
                                                        "peerAuthorizedFolderBoundHint"
                                                    } else {
                                                        "peerAuthorizedFolderRemoveBtn"
                                                    },
                                                ),
                                                tint = if (!busy && !wsBusy && !policyBusy && !isSyncedProject) p.danger else p.mute,
                                                modifier = Modifier.size(20.dp),
                                            )
                                        }
                                    }
                                }
                            }
                        }
                    }
                    if (wsError.isNotEmpty()) {
                        Text(
                            text = wsError,
                            color = p.danger,
                            fontSize = PebbleFont.caption,
                        )
                    }
                    if (canEditWorkspaces) {
                        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                            OutlinedTextField(
                                value = newPath,
                                onValueChange = { next ->
                                    newPath = next
                                    if (wsError.isNotEmpty()) wsError = ""
                                },
                                enabled = !busy && !wsBusy && !policyBusy,
                                placeholder = {
                                    Text(
                                        text = store.t("peerAuthorizedFolderPathPlaceholder"),
                                        fontSize = PebbleFont.secondary,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                },
                                singleLine = true,
                                textStyle = TextStyle(
                                    color = p.text,
                                    fontSize = PebbleFont.body,
                                    fontFamily = MonoFont,
                                ),
                                shape = PebbleDimens.rowShape,
                                colors = pebbleFieldColors(),
                                keyboardOptions = KeyboardOptions(imeAction = ImeAction.Done),
                                keyboardActions = KeyboardActions(onDone = { submitAddWorkspace() }),
                                modifier = Modifier.fillMaxWidth(),
                            )
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.End,
                            ) {
                                FilledTonalButton(
                                    onClick = { submitAddWorkspace() },
                                    enabled = !busy && !wsBusy && !policyBusy && newPath.trim().isNotEmpty(),
                                    modifier = Modifier.heightIn(min = 48.dp),
                                    contentPadding = PaddingValues(horizontal = 16.dp, vertical = 10.dp),
                                ) {
                                    Icon(
                                        painter = painterResource(PebbleIcons.Add),
                                        contentDescription = null,
                                        modifier = Modifier.size(16.dp),
                                    )
                                    Text(
                                        text = store.t("peerAuthorizedFolderAddBtn"),
                                        fontSize = PebbleFont.secondary,
                                        fontWeight = FontWeight.SemiBold,
                                        modifier = Modifier.padding(start = 6.dp),
                                    )
                                }
                            }
                        }
                    }
                }
            }
            val canManageHarnesses = peer.scheduleMode != "client_only" && onManageHarnesses != null
            if (canManageHarnesses || canOpenDesktop || canPullUpdate || peer.canRemove) {
                CardDivider()
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    if (canManageHarnesses && onManageHarnesses != null) {
                        OutlinedButton(
                            onClick = {
                                onDismiss()
                                onManageHarnesses(peer.id)
                            },
                            modifier = Modifier.heightIn(min = 48.dp),
                        ) {
                            Text(
                                text = store.t("engineManageThisDevice"),
                                color = p.text,
                                fontSize = PebbleFont.secondary,
                            )
                        }
                    }
                    if (canOpenDesktop && !peer.desktopTarget.isNullOrBlank()) {
                        Button(
                            onClick = {
                                onDismiss()
                                onOpenDesktop(peer.desktopTarget)
                            },
                            modifier = Modifier.heightIn(min = 48.dp),
                            colors = ButtonDefaults.buttonColors(
                                containerColor = p.accent,
                                contentColor = p.onAccent,
                            ),
                        ) {
                            Icon(
                                painter = painterResource(PebbleIcons.DesktopWindows),
                                contentDescription = null,
                                modifier = Modifier.size(16.dp),
                            )
                            Text(
                                text = store.t("meshOpenDesktopControl"),
                                fontSize = PebbleFont.secondary,
                                modifier = Modifier.padding(start = 6.dp),
                            )
                        }
                    }
                    if (canPullUpdate) {
                        OutlinedButton(
                            enabled = !busy,
                            onClick = { onPullUpdate(peer) },
                            modifier = Modifier.heightIn(min = 48.dp),
                        ) {
                            Text(
                                text = store.t("devicesPullUpdateFromPeer", mapOf("version" to peerVer)),
                                color = p.text,
                                fontSize = PebbleFont.secondary,
                            )
                        }
                    }
                    if (peer.canRemove) {
                        OutlinedButton(
                            enabled = !busy,
                            onClick = { onRemovePeer(peer) },
                            modifier = Modifier.heightIn(min = 48.dp),
                        ) {
                            Text(
                                text = store.t("devicesRemoveHost"),
                                color = p.danger,
                                fontSize = PebbleFont.secondary,
                            )
                        }
                    }
                }
            }
            Spacer(Modifier.height(16.dp))
        }
    }

    val confirmGate = pendingGateConfirm
    if (confirmGate != null) {
        AlertDialog(
            onDismissRequest = { pendingGateConfirm = null },
            containerColor = p.card,
            titleContentColor = p.text,
            textContentColor = p.text2,
            title = {
                Text(
                    text = store.t("deviceRoleLastHostWarnTitle"),
                    fontSize = PebbleFont.title,
                    fontWeight = FontWeight.Bold,
                )
            },
            text = {
                Text(
                    text = store.t("deviceRoleLastHostWarnDesc"),
                    fontSize = PebbleFont.body,
                )
            },
            confirmButton = {
                TextButton(
                    onClick = {
                        pendingGateConfirm = null
                        executeGatePatch(confirmGate)
                    },
                    colors = ButtonDefaults.textButtonColors(contentColor = p.danger),
                ) {
                    Text(
                        text = store.t("confirm"),
                        fontWeight = FontWeight.SemiBold,
                    )
                }
            },
            dismissButton = {
                TextButton(onClick = { pendingGateConfirm = null }) {
                    Text(text = store.t("cancel"), color = p.text2)
                }
            },
        )
    }

    val confirmWs = pendingRemoveWorkspace
    if (confirmWs != null) {
        AlertDialog(
            onDismissRequest = { pendingRemoveWorkspace = null },
            containerColor = p.card,
            titleContentColor = p.text,
            textContentColor = p.text2,
            title = {
                Text(
                    text = store.t("peerAuthorizedFoldersTitle"),
                    fontSize = PebbleFont.title,
                    fontWeight = FontWeight.Bold,
                )
            },
            text = {
                Text(
                    text = store.t("peerAuthorizedFolderRemoveConfirm", mapOf("path" to confirmWs.displayLabel)),
                    fontSize = PebbleFont.body,
                )
            },
            confirmButton = {
                TextButton(
                    onClick = {
                        pendingRemoveWorkspace = null
                        executeRemoveWorkspace(confirmWs)
                    },
                    colors = ButtonDefaults.textButtonColors(contentColor = p.danger),
                ) {
                    Text(
                        text = store.t("peerAuthorizedFolderRemoveBtn"),
                        fontWeight = FontWeight.SemiBold,
                    )
                }
            },
            dismissButton = {
                TextButton(onClick = { pendingRemoveWorkspace = null }) {
                    Text(text = store.t("cancel"), color = p.text2)
                }
            },
        )
    }
}
