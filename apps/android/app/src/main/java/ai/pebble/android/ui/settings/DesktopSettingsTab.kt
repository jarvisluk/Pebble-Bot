package ai.pebble.android.ui.settings

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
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
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.DesktopPermissionItem
import ai.pebble.android.data.HostSettingsPatch
import ai.pebble.android.data.HubException
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.errText
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.PebbleSwitch
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.StatusIndicator
import ai.pebble.android.ui.theme.StatusTextBanner
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch

@Composable
internal fun HostDesktopSettingsSection(
    store: PebbleStore,
    hostId: String,
    readOnly: Boolean = false,
    initialAllowView: Boolean = true,
    initialAllowControl: Boolean = true,
    onSharingUpdated: (Boolean, Boolean) -> Unit = { _, _ -> },
    onOpenDesktop: (String) -> Unit,
    onError: (String) -> Unit,
    onSaved: (String) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val permTarget = remember(hostId, store.effectiveSelfDesktopTarget) {
        if (hostId.isNotBlank()) "host:$hostId" else store.effectiveSelfDesktopTarget
    }
    var deskPerms by remember(permTarget) { mutableStateOf<List<DesktopPermissionItem>>(emptyList()) }
    var deskPermsLoading by remember(permTarget) { mutableStateOf(false) }
    var permBusyId by remember(permTarget) { mutableStateOf("") }
    var attemptedPermIds by remember(permTarget) { mutableStateOf(setOf<String>()) }
    var permPollJob by remember(permTarget) { mutableStateOf<Job?>(null) }
    var allowPeerView by remember(hostId, initialAllowView) { mutableStateOf(initialAllowView) }
    var allowPeerControl by remember(hostId, initialAllowControl) { mutableStateOf(initialAllowControl) }
    var sharingBusy by remember(hostId) { mutableStateOf(false) }
    var permBannerMsg by remember(permTarget) { mutableStateOf("") }

    suspend fun loadTargetDetails() {
        if (!store.isConnected || readOnly) return
        deskPermsLoading = true
        permBannerMsg = ""
        try {
            val st = store.fetchDesktopState(permTarget)
            st.allowPeerView?.let { allowPeerView = it }
            st.allowPeerControl?.let { allowPeerControl = it }
        } catch (e: HubException) {
            if (e.code == "peer_view_disabled") {
                allowPeerView = false
                allowPeerControl = false
            }
        } catch (_: Throwable) {}
        try {
            deskPerms = store.fetchDesktopPermissions(permTarget).items.orEmpty()
        } catch (e: HubException) {
            deskPerms = emptyList()
            permBannerMsg = if (e.code == "peer_view_disabled") {
                store.t("desktopPeerViewDisabled")
            } else {
                e.message
            }
        } catch (e: Throwable) {
            deskPerms = emptyList()
            permBannerMsg = errText(e, store.t("opFailed"))
        } finally {
            deskPermsLoading = false
        }
    }

    fun startPermFollowUpPoll() {
        permPollJob?.cancel()
        permPollJob = scope.launch {
            repeat(30) {
                delay(1200)
                if (!isActive) return@launch
                val items = runCatching { store.fetchDesktopPermissions(permTarget).items.orEmpty() }.getOrNull() ?: return@repeat
                deskPerms = items
                val pending = items.any { it.id != "full_disk_access" && it.status != "unsupported" && it.status != "granted" }
                if (!pending) return@launch
            }
        }
    }

    fun triggerPermRequest(id: String, openSettings: Boolean, reset: Boolean = false) {
        if (readOnly) return
        permBusyId = id
        attemptedPermIds = attemptedPermIds + id
        onError("")
        onSaved("")
        scope.launch {
            try {
                val res = store.requestDesktopPermission(permTarget, id, openSettings = openSettings, reset = reset)
                res.items?.let { deskPerms = it }
                if (reset) onSaved(store.t("deskPermResetDone"))
                else if (res.openedSettings == true) onSaved(store.t("deskPermOpened"))
                else if (res.prompted == true) onSaved(store.t("deskPermPrompted"))
                startPermFollowUpPoll()
            } catch (e: Throwable) {
                onError(errText(e, store.t("opFailed")))
            } finally {
                permBusyId = ""
            }
        }
    }

    fun updateSharing(nextView: Boolean? = null, nextControl: Boolean? = null) {
        if (readOnly || sharingBusy || !store.isConnected) return
        val targetView = nextView ?: allowPeerView
        val targetControl = nextControl ?: allowPeerControl
        val prevView = allowPeerView
        val prevControl = allowPeerControl
        allowPeerView = targetView
        allowPeerControl = targetControl
        sharingBusy = true
        onError("")
        onSaved("")
        scope.launch {
            try {
                val res = store.patchHostSettings(
                    peerId = hostId.ifBlank { null },
                    patch = HostSettingsPatch(allowPeerView = targetView, allowPeerControl = targetControl),
                )
                allowPeerView = res.effectiveAllowPeerView
                allowPeerControl = res.effectiveAllowPeerControl
                onSharingUpdated(allowPeerView, allowPeerControl)
                onSaved(store.t("desktopSharingSaved"))
                runCatching { store.refreshDesktopTargets() }
            } catch (e: Throwable) {
                allowPeerView = prevView
                allowPeerControl = prevControl
                onError(errText(e, store.t("saveFailed")))
            } finally {
                sharingBusy = false
            }
        }
    }

    LaunchedEffect(permTarget, store.isConnected, readOnly) {
        if (store.isConnected && !readOnly) {
            runCatching { store.refreshDesktopTargets() }
            loadTargetDetails()
        }
    }
    DisposableEffect(permTarget) {
        onDispose {
            permPollJob?.cancel()
            permPollJob = null
        }
    }

    SectionHeader(
        title = store.t("deskPermsTitle"),
        trailing = {
            IconButton(onClick = { scope.launch { loadTargetDetails() } }, enabled = !deskPermsLoading && !readOnly) {
                Icon(painterResource(PebbleIcons.Refresh), contentDescription = store.t("refresh"), tint = p.accent, modifier = Modifier.size(18.dp))
            }
        },
    )
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            if (permBannerMsg.isNotEmpty()) {
                StatusTextBanner(text = permBannerMsg, error = true)
            }
            if (deskPerms.isEmpty()) {
                if (deskPermsLoading) {
                    CircularProgressIndicator(modifier = Modifier.size(20.dp), strokeWidth = 2.dp, color = p.accent)
                } else {
                    Text(store.t("deskPermsDesc"), color = p.text2, fontSize = PebbleFont.secondary)
                }
            } else {
                deskPerms.forEachIndexed { idx, item ->
                    if (idx > 0) CardDivider()
                    val isNotReq = item.status == "not_required" || item.status == "unsupported"
                    val stLabel = when (item.status) {
                        "granted" -> store.t("deskPermGranted")
                        "denied" -> store.t("deskPermDenied")
                        "not_required", "unsupported" -> store.t("deskPermNotRequired")
                        else -> store.t("deskPermNotDetermined")
                    }
                    val fg = when (item.status) {
                        "granted" -> p.sageInk
                        "denied" -> p.danger
                        else -> p.text2
                    }
                    val permName = store.t("deskPermName_${item.id}").let { if (it == "deskPermName_${item.id}") item.name else it }
                    val permDesc = store.t("deskPermDesc_${item.id}").let { if (it == "deskPermDesc_${item.id}") item.description else it }
                    val canReset = item.status != "granted" && !isNotReq && item.id != "full_disk_access" && attemptedPermIds.contains(item.id)
                    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                            Text(permName, color = p.text, fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold, modifier = Modifier.weight(1f))
                            StatusIndicator(text = stLabel, color = fg)
                        }
                        if (item.status != "granted" && !isNotReq && permDesc.isNotBlank()) {
                            Text(permDesc, color = p.text2, fontSize = PebbleFont.secondary)
                        }
                        if (canReset) {
                            Text(store.t("deskPermResetHint"), color = p.mute, fontSize = PebbleFont.caption)
                        }
                        if (!readOnly && !isNotReq && ((item.canPrompt == true && item.status != "granted") || item.canOpenSettings == true)) {
                            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                if (item.canPrompt == true && item.status != "granted") {
                                    Button(
                                        onClick = { triggerPermRequest(item.id, openSettings = false) },
                                        enabled = permBusyId != item.id,
                                        colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                                    ) {
                                        Text(store.t("deskPermRequest"), fontSize = PebbleFont.secondary)
                                    }
                                }
                                if (item.canOpenSettings == true) {
                                    OutlinedButton(
                                        onClick = { triggerPermRequest(item.id, openSettings = true) },
                                        enabled = permBusyId != item.id,
                                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                                    ) {
                                        Text(store.t("deskPermOpenSettings"), fontSize = PebbleFont.secondary, color = p.text)
                                    }
                                }
                                if (canReset) {
                                    OutlinedButton(
                                        onClick = { triggerPermRequest(item.id, openSettings = false, reset = true) },
                                        enabled = permBusyId != item.id,
                                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                                    ) {
                                        Text(store.t("deskPermResetRetry"), fontSize = PebbleFont.secondary, color = p.text)
                                    }
                                }
                            }
                        }
                    }
                }
            }
            CardDivider()
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .heightIn(min = 48.dp)
                    .clip(PebbleDimens.rowShape)
                    .clickable(enabled = !readOnly) { onOpenDesktop(permTarget) }
                    .padding(vertical = 6.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Icon(painterResource(PebbleIcons.DesktopWindows), contentDescription = null, tint = if (readOnly) p.mute else p.accent, modifier = Modifier.size(18.dp))
                Text(store.t("devicesOpenDesktop"), color = if (readOnly) p.mute else p.accent, fontSize = PebbleFont.body, fontWeight = FontWeight.Medium)
            }
        }
    }

    SectionHeader(store.t("desktopSharingTitle"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Row(
                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(text = store.t("desktopAllowPeerView"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                PebbleSwitch(
                    checked = allowPeerView,
                    enabled = !readOnly && store.isConnected && !sharingBusy,
                    onCheckedChange = { next ->
                        updateSharing(nextView = next, nextControl = if (next) null else false)
                    },
                )
            }
            CardDivider()
            Row(
                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(text = store.t("desktopAllowPeerControl"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                PebbleSwitch(
                    checked = allowPeerControl,
                    enabled = !readOnly && store.isConnected && !sharingBusy,
                    onCheckedChange = { next ->
                        updateSharing(nextView = if (next) true else null, nextControl = next)
                    },
                )
            }
        }
    }
}
