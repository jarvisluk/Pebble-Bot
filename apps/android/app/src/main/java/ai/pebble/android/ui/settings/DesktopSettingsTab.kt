package ai.pebble.android.ui.settings

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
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
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.DesktopPermissionItem
import ai.pebble.android.data.DesktopTarget
import ai.pebble.android.data.HubException
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.errText
import ai.pebble.android.ui.nav.PebbleRouter
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.PebbleSwitch
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionFooter
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.StatusIndicator
import ai.pebble.android.ui.theme.StatusTextBanner
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch

@Composable
fun DesktopSettingsTab(
    store: PebbleStore,
    router: PebbleRouter,
    onOpenDesktop: (String) -> Unit,
    onError: (String) -> Unit,
    onSaved: (String) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val harnesses = installedHarnessList(store)

    var permTarget by remember { mutableStateOf("local") }
    var targetMenuOpen by remember { mutableStateOf(false) }
    var deskPerms by remember { mutableStateOf<List<DesktopPermissionItem>>(emptyList()) }
    var deskPermsLoading by remember { mutableStateOf(false) }
    var permBusyId by remember { mutableStateOf("") }
    var attemptedPermIds by remember { mutableStateOf(setOf<String>()) }
    var permPollJob by remember { mutableStateOf<Job?>(null) }
    var selectedIsSelf by remember { mutableStateOf(true) }
    var allowPeerView by remember { mutableStateOf(true) }
    var allowPeerControl by remember { mutableStateOf(true) }
    var sharingBusy by remember { mutableStateOf(false) }
    var permBannerMsg by remember { mutableStateOf("") }

    var deskHarness by remember { mutableStateOf("") }
    var deskModel by remember { mutableStateOf("") }
    var deskTouched by remember { mutableStateOf(false) }
    var deskSaving by remember { mutableStateOf(false) }
    var loadingModelsFor by remember { mutableStateOf(setOf<String>()) }

    fun targetDisplayLabel(tr: DesktopTarget): String {
        val base = store.desktopTargetDisplayName(tr)
        if (tr.selfControl == true) {
            return if (base == store.t("localDesktopName")) {
                base
            } else {
                store.t("desktopDeviceThisDevice", mapOf("name" to base))
            }
        }
        return base
    }

    val nonVirtualTargets = remember(store.desktopTargets) {
        store.desktopTargets.filter { it.virtual != true }
    }
    val selectedTargetObj = remember(nonVirtualTargets, permTarget) {
        nonVirtualTargets.firstOrNull { it.id == permTarget }
    }
    val targetOptions = remember(nonVirtualTargets, store.langRevision) {
        if (nonVirtualTargets.isEmpty()) {
            listOf("local" to store.t("localDesktopName"))
        } else {
            nonVirtualTargets.map { tr ->
                tr.id to targetDisplayLabel(tr)
            }
        }
    }

    val localEngineText = remember(store.desktopTargets, store.isConnected, store.langRevision) {
        val local = store.desktopTargets.firstOrNull { it.id == "local" }
        when {
            !local?.backend.isNullOrEmpty() -> local?.backend.orEmpty()
            local?.supported == false -> store.t("unavailable")
            store.isConnected -> "QUIC / H.265·H.264"
            else -> store.t("checking")
        }
    }

    fun syncWorker() {
        if (!deskTouched) {
            deskHarness = store.settings?.desktopHarness.orEmpty()
            deskModel = store.settings?.desktopModel.orEmpty()
        }
    }

    val deskDirty = run {
        val s = store.settings ?: return@run false
        deskTouched && (deskHarness != s.desktopHarness.orEmpty() || deskModel.trim() != s.desktopModel.orEmpty().trim())
    }

    suspend fun loadTargetDetails(target: String = permTarget) {
        deskPermsLoading = true
        permBannerMsg = ""
        try {
            val st = store.fetchDesktopState(target)
            selectedIsSelf = st.isSelf ?: (target == "local")
            allowPeerView = st.allowPeerView ?: true
            allowPeerControl = st.allowPeerControl ?: allowPeerView
        } catch (e: HubException) {
            if (e.code == "peer_view_disabled") {
                selectedIsSelf = false
                allowPeerView = false
                allowPeerControl = false
            }
        } catch (_: Throwable) {}

        try {
            deskPerms = store.fetchDesktopPermissions(target).items.orEmpty()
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

    fun startPermFollowUpPoll(target: String) {
        permPollJob?.cancel()
        permPollJob = scope.launch {
            repeat(30) {
                delay(1200)
                if (!isActive) return@launch
                val items = runCatching { store.fetchDesktopPermissions(target).items.orEmpty() }.getOrNull() ?: return@repeat
                deskPerms = items
                val pending = items.any { it.id != "full_disk_access" && it.status != "unsupported" && it.status != "granted" }
                if (!pending) return@launch
            }
        }
    }

    fun triggerPermRequest(id: String, openSettings: Boolean, reset: Boolean = false) {
        val activeTarget = permTarget
        permBusyId = id
        attemptedPermIds = attemptedPermIds + id
        onError("")
        onSaved("")
        scope.launch {
            try {
                val res = store.requestDesktopPermission(activeTarget, id, openSettings = openSettings, reset = reset)
                res.items?.let { deskPerms = it }
                if (reset) onSaved(store.t("deskPermResetDone"))
                else if (res.openedSettings == true) onSaved(store.t("deskPermOpened"))
                else if (res.prompted == true) onSaved(store.t("deskPermPrompted"))
                startPermFollowUpPoll(activeTarget)
            } catch (e: Throwable) {
                onError(errText(e, store.t("opFailed")))
            } finally {
                permBusyId = ""
            }
        }
    }

    fun updateSharing(nextView: Boolean? = null, nextControl: Boolean? = null) {
        if (sharingBusy || !store.isConnected) return
        sharingBusy = true
        onError("")
        onSaved("")
        scope.launch {
            try {
                val updated = store.updateDesktopSharing(allowPeerView = nextView, allowPeerControl = nextControl)
                updated.desktop?.let { d ->
                    allowPeerView = d.allowPeerView
                    allowPeerControl = d.allowPeerControl
                }
                onSaved(store.t("desktopSharingSaved"))
            } catch (e: Throwable) {
                onError(errText(e, store.t("saveFailed")))
            } finally {
                sharingBusy = false
            }
        }
    }

    fun loadCands(harnessId: String, force: Boolean = false) {
        if (harnessId.isEmpty()) return
        if (!force && !store.models[harnessId].isNullOrEmpty()) return
        loadingModelsFor = loadingModelsFor + harnessId
        scope.launch {
            try {
                store.loadModels(harnessId, force = force)
            } catch (e: Throwable) {
                if (force) onError(errText(e, store.t("loadModelsFailed")))
            } finally {
                loadingModelsFor = loadingModelsFor - harnessId
            }
        }
    }

    suspend fun saveWorker(): Boolean {
        onError("")
        onSaved("")
        deskSaving = true
        return try {
            store.setDesktopWorker(deskHarness, deskModel)
            deskTouched = false
            deskHarness = store.settings?.desktopHarness.orEmpty()
            deskModel = store.settings?.desktopModel.orEmpty()
            router.updateSettingsDirty(SettingsTab.DESKTOP, false)
            onSaved(store.t("deskWorkerSaved"))
            true
        } catch (e: Throwable) {
            onError(errText(e, store.t("saveFailed")))
            false
        } finally {
            deskSaving = false
        }
    }

    LaunchedEffect(deskDirty) {
        router.updateSettingsDirty(SettingsTab.DESKTOP, deskDirty)
    }

    LaunchedEffect(store.settings?.desktopHarness, store.settings?.desktopModel) {
        syncWorker()
    }

    LaunchedEffect(store.isConnected) {
        if (store.isConnected) {
            runCatching { store.loadSettings() }
            runCatching { store.refreshDesktopTargets() }
            if (targetOptions.none { it.first == permTarget }) {
                permTarget = targetOptions.firstOrNull()?.first ?: "local"
            }
            syncWorker()
            loadTargetDetails(permTarget)
        }
    }

    DisposableEffect(Unit) {
        router.registerSettingsHandlers(
            tab = SettingsTab.DESKTOP,
            dirty = deskDirty,
            save = { saveWorker() },
            discard = {
                deskTouched = false
                deskHarness = store.settings?.desktopHarness.orEmpty()
                deskModel = store.settings?.desktopModel.orEmpty()
            },
        )
        onDispose {
            permPollJob?.cancel()
            permPollJob = null
            router.clearSettingsHandlers(SettingsTab.DESKTOP)
        }
    }

    SectionHeader(
        title = store.t("deskPermsTitle"),
        trailing = {
            IconButton(
                onClick = { scope.launch { loadTargetDetails(permTarget) } },
                enabled = !deskPermsLoading,
            ) {
                Icon(painterResource(PebbleIcons.Refresh), contentDescription = store.t("refresh"), tint = p.accent, modifier = Modifier.size(18.dp))
            }
        },
    )
    SectionCard {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            if (targetOptions.size > 1) {
                Box {
                    val curLabel = targetOptions.firstOrNull { it.first == permTarget }?.second ?: permTarget
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(PebbleDimens.rowShape)
                            .clickable { targetMenuOpen = true }
                            .padding(vertical = 6.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Text(
                            text = store.t("deskPermTarget"),
                            color = p.text2,
                            fontSize = PebbleFont.secondary,
                            maxLines = 1,
                            softWrap = false,
                        )
                        Text(
                            text = curLabel,
                            color = p.text,
                            fontSize = PebbleFont.secondary,
                            fontWeight = FontWeight.Medium,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            textAlign = TextAlign.End,
                            modifier = Modifier.weight(1f),
                        )
                        Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute)
                    }
                    DropdownMenu(expanded = targetMenuOpen, onDismissRequest = { targetMenuOpen = false }, containerColor = p.card) {
                        targetOptions.forEach { (id, lbl) ->
                            DropdownMenuItem(
                                text = { Text(lbl, color = p.text, fontSize = PebbleFont.body) },
                                trailingIcon = if (id == permTarget) {
                                    { Icon(painterResource(PebbleIcons.Check), contentDescription = null, tint = p.accent, modifier = Modifier.size(16.dp)) }
                                } else {
                                    null
                                },
                                onClick = {
                                    targetMenuOpen = false
                                    if (id != permTarget) {
                                        permTarget = id
                                        scope.launch { loadTargetDetails(id) }
                                    }
                                },
                            )
                        }
                    }
                }
                CardDivider()
            } else if (targetOptions.size == 1) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        text = store.t("deskPermTarget"),
                        color = p.text2,
                        fontSize = PebbleFont.secondary,
                        maxLines = 1,
                        softWrap = false,
                    )
                    Text(
                        text = targetOptions[0].second,
                        color = p.text,
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.Medium,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        textAlign = TextAlign.End,
                        modifier = Modifier.weight(1f),
                    )
                }
                CardDivider()
            }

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
                    val stLabel = when (item.status) {
                        "granted" -> store.t("deskPermGranted")
                        "denied" -> store.t("deskPermDenied")
                        "unsupported" -> store.t("deskPermUnsupported")
                        else -> store.t("deskPermNotDetermined")
                    }
                    val fg = when (item.status) {
                        "granted" -> p.sageInk
                        "denied" -> p.danger
                        else -> p.text2
                    }
                    val permName = store.t("deskPermName_${item.id}").let { if (it == "deskPermName_${item.id}") item.name else it }
                    val permDesc = store.t("deskPermDesc_${item.id}").let { if (it == "deskPermDesc_${item.id}") item.description else it }
                    val canReset = item.status != "granted" && item.status != "unsupported" && item.id != "full_disk_access" && attemptedPermIds.contains(item.id)
                    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                            Text(permName, color = p.text, fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold, modifier = Modifier.weight(1f))
                            StatusIndicator(text = stLabel, color = fg)
                        }
                        if (item.status != "granted" && permDesc.isNotBlank()) {
                            Text(permDesc, color = p.text2, fontSize = PebbleFont.secondary)
                        }
                        if (canReset) {
                            Text(store.t("deskPermResetHint"), color = p.mute, fontSize = PebbleFont.caption)
                        }
                        if ((item.canPrompt == true && item.status != "granted") || item.canOpenSettings == true) {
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
                    .clip(PebbleDimens.rowShape)
                    .clickable { onOpenDesktop(permTarget) }
                    .padding(vertical = 6.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Icon(painterResource(PebbleIcons.DesktopWindows), contentDescription = null, tint = p.accent, modifier = Modifier.size(18.dp))
                Text(store.t("openDesktop"), color = p.accent, fontSize = PebbleFont.body, fontWeight = FontWeight.Medium)
            }
        }
    }

    val isSelfTarget = selectedTargetObj?.isSelf ?: (permTarget == "local" && selectedIsSelf)
    val curAllowView = if (isSelfTarget) {
        store.settings?.desktop?.allowPeerView ?: allowPeerView
    } else {
        selectedTargetObj?.allowPeerView ?: allowPeerView
    }
    val curAllowControl = if (isSelfTarget) {
        store.settings?.desktop?.allowPeerControl ?: allowPeerControl
    } else {
        selectedTargetObj?.allowPeerControl ?: allowPeerControl
    }

    SectionHeader(store.t("desktopSharingTitle"))
    SectionCard {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            if (isSelfTarget) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        text = store.t("desktopAllowPeerView"),
                        color = p.text,
                        fontSize = PebbleFont.body,
                        modifier = Modifier.weight(1f),
                    )
                    PebbleSwitch(
                        checked = curAllowView,
                        enabled = store.isConnected && !sharingBusy,
                        onCheckedChange = { next ->
                            updateSharing(nextView = next, nextControl = if (next) null else false)
                        },
                    )
                }
                CardDivider()
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        text = store.t("desktopAllowPeerControl"),
                        color = p.text,
                        fontSize = PebbleFont.body,
                        modifier = Modifier.weight(1f),
                    )
                    PebbleSwitch(
                        checked = curAllowControl,
                        enabled = store.isConnected && !sharingBusy,
                        onCheckedChange = { next ->
                            updateSharing(nextView = if (next) true else null, nextControl = next)
                        },
                    )
                }
            } else {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        text = store.t("desktopAllowPeerView"),
                        color = p.text,
                        fontSize = PebbleFont.body,
                        modifier = Modifier.weight(1f),
                    )
                    StatusIndicator(
                        text = store.t(if (curAllowView) "desktopSharingAllowed" else "desktopSharingBlocked"),
                        color = if (curAllowView) p.sageInk else p.mute,
                    )
                }
                CardDivider()
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        text = store.t("desktopAllowPeerControl"),
                        color = p.text,
                        fontSize = PebbleFont.body,
                        modifier = Modifier.weight(1f),
                    )
                    StatusIndicator(
                        text = store.t(if (curAllowControl) "desktopSharingAllowed" else "desktopSharingBlocked"),
                        color = if (curAllowControl) p.sageInk else p.mute,
                    )
                }
            }
        }
    }
    if (!isSelfTarget) {
        SectionFooter(store.t("desktopSharingReadOnlyHint"))
    }

    val defHarness = store.settings?.defaultHarness?.takeIf { it.isNotEmpty() } ?: (harnesses.firstOrNull()?.id.orEmpty())
    val orderedGlobal = orderedGlobalHarnesses(harnesses, defHarness, store.models)

    SectionHeader(store.t("deskWorkerTitle"))
    SectionCard {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                Text(store.t("localDesktopEngine"), color = p.text2, fontSize = PebbleFont.secondary, modifier = Modifier.weight(1f))
                Text(localEngineText, color = p.text, fontSize = PebbleFont.secondary)
            }
            CardDivider()

            var dwHarnessMenu by remember { mutableStateOf(false) }
            Box {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(PebbleDimens.rowShape)
                        .clickable { dwHarnessMenu = true }
                        .padding(vertical = 6.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(store.t("deskWorkerHarnessLabel"), color = p.text2, fontSize = PebbleFont.secondary, modifier = Modifier.weight(1f))
                    Text(
                        text = if (deskHarness.isEmpty()) store.t("deskWorkerFollowBot") else harnessLabelForSelection(deskHarness, store),
                        color = p.text,
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.Medium,
                    )
                    Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute)
                }
                DropdownMenu(expanded = dwHarnessMenu, onDismissRequest = { dwHarnessMenu = false }, containerColor = p.card) {
                    DropdownMenuItem(
                        text = { Text(store.t("deskWorkerFollowBot"), color = p.text, fontSize = PebbleFont.body) },
                        onClick = { deskHarness = ""; deskTouched = true; dwHarnessMenu = false },
                    )
                    harnesses.forEach { h ->
                        DropdownMenuItem(
                            text = { Text(h.title, color = p.text, fontSize = PebbleFont.body) },
                            onClick = {
                                deskHarness = h.id
                                deskTouched = true
                                dwHarnessMenu = false
                                loadCands(h.id)
                            },
                        )
                    }
                }
            }

            if (deskHarness.isEmpty()) {
                GlobalModelInputWithMenu(
                    value = deskModel,
                    placeholder = store.t("deskWorkerModelPh"),
                    harnesses = orderedGlobal,
                    defaultHarness = defHarness,
                    harnessLabel = { harnessDisplayLabel(it, store) },
                    modelsByHarness = store.models,
                    loadingHarnesses = loadingModelsFor,
                    onLoadHarness = { loadCands(it) },
                    onRefreshHarness = { loadCands(it, force = true) },
                    onRefreshAll = { harnesses.forEach { loadCands(it.id, force = true) } },
                    onValueChange = { deskModel = it; deskTouched = true; onSaved("") },
                    store = store,
                    title = store.t("deskWorkerModelLabel"),
                )
            } else {
                ModelInputWithMenu(
                    value = deskModel,
                    placeholder = store.t("deskWorkerModelPh"),
                    harness = deskHarness,
                    candidates = store.models[deskHarness].orEmpty(),
                    loading = deskHarness in loadingModelsFor,
                    onLoadCandidates = { loadCands(deskHarness) },
                    onRefreshCandidates = { loadCands(deskHarness, force = true) },
                    onValueChange = { deskModel = it; deskTouched = true; onSaved("") },
                    store = store,
                    title = store.t("deskWorkerModelLabel"),
                )
            }

            Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
                Button(
                    onClick = { scope.launch { saveWorker() } },
                    enabled = deskDirty && !deskSaving,
                    colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                ) {
                    if (deskSaving) {
                        CircularProgressIndicator(modifier = Modifier.size(16.dp), strokeWidth = 2.dp, color = p.onAccent)
                    } else {
                        Text(store.t("save"), fontSize = PebbleFont.secondary)
                    }
                }
            }
        }
    }
}
