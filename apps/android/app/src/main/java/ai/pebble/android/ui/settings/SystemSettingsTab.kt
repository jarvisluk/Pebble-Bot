package ai.pebble.android.ui.settings
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement; import androidx.compose.foundation.layout.Box; import androidx.compose.foundation.layout.Column; import androidx.compose.foundation.layout.ExperimentalLayoutApi; import androidx.compose.foundation.layout.FlowRow; import androidx.compose.foundation.layout.PaddingValues; import androidx.compose.foundation.layout.Row; import androidx.compose.foundation.layout.fillMaxWidth; import androidx.compose.foundation.layout.heightIn; import androidx.compose.foundation.layout.padding; import androidx.compose.foundation.layout.size; import androidx.compose.material3.Button; import androidx.compose.material3.ButtonDefaults; import androidx.compose.material3.CircularProgressIndicator; import androidx.compose.material3.DropdownMenu; import androidx.compose.material3.DropdownMenuItem; import androidx.compose.material3.Icon; import androidx.compose.material3.OutlinedButton; import androidx.compose.material3.SegmentedButton; import androidx.compose.material3.SegmentedButtonDefaults; import androidx.compose.material3.SingleChoiceSegmentedButtonRow; import androidx.compose.material3.Text; import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable; import androidx.compose.runtime.LaunchedEffect; import androidx.compose.runtime.getValue; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.remember; import androidx.compose.runtime.rememberCoroutineScope; import androidx.compose.runtime.setValue; import androidx.compose.ui.Alignment; import androidx.compose.ui.Modifier; import androidx.compose.ui.draw.clip; import androidx.compose.ui.platform.LocalContext; import androidx.compose.ui.res.painterResource; import androidx.compose.ui.text.font.FontWeight; import androidx.compose.ui.text.style.TextOverflow; import androidx.compose.ui.unit.dp; import ai.pebble.android.BuildConfig; import ai.pebble.android.data.ApkSelfUpdater; import ai.pebble.android.data.ClientApkUpdateState; import ai.pebble.android.data.ClientDiagnosticsLogger; import ai.pebble.android.data.PebbleStore; import ai.pebble.android.data.UpdateStatus; import ai.pebble.android.ui.theme.CardDivider; import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont; import ai.pebble.android.ui.theme.PebbleDimens; import ai.pebble.android.ui.theme.PebbleFont; import ai.pebble.android.ui.theme.PebbleIcons; import ai.pebble.android.ui.theme.PebbleSwitch; import ai.pebble.android.ui.theme.SectionCard; import ai.pebble.android.ui.theme.SectionFooter; import ai.pebble.android.ui.theme.SectionHeader; import ai.pebble.android.ui.theme.TagPill; import kotlinx.coroutines.launch; import java.time.ZoneId; import java.time.format.DateTimeFormatter; import java.time.format.FormatStyle; import java.util.Locale

@Composable
fun SystemSettingsTab(store: PebbleStore) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val showDev = store.resolvedUIMode.showDeveloperSettings
    val showDevicesNet = store.resolvedUIMode.categories["devicesNet"] == true

    if (store.isConnected && store.supports("update.check")) {
        LaunchedEffect(Unit) {
            if (store.updateStatus == null) {
                store.refreshUpdateStatus()
            }
        }
        val st = store.updateStatus
        val isApplying = st?.isApplying == true
        val checking = store.updateChecking || st?.state == "checking"
        val hasUpdate = store.effectiveHasUpdate
        val canSelfUpdate = store.supports("update.apply") && (st?.selfUpdateSupported == true)
        val latest = st?.latest
        val checkedText = formatCheckedAt(st?.checkedAt)
        val autoCheck = st?.config?.autoCheck ?: true
        val autoApply = st?.config?.autoApply ?: false
        val autoFollowPeers = st?.config?.autoFollowPeers ?: true
        val interval = st?.config?.interval ?: "6h"
        val channel = st?.config?.channel ?: "stable"
        var notesExpanded by remember { mutableStateOf(false) }
        var intervalMenuOpen by remember { mutableStateOf(false) }
        val showPeerFollow = store.nodes.size > 1 || showDevicesNet || showDev

        SectionHeader(store.t("updateSection"))
        SectionCard {
            Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Box(modifier = Modifier.weight(1f)) {
                        when {
                            isApplying -> {
                                Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                    Text(text = updateApplyingText(store, st), color = p.text, fontSize = PebbleFont.secondary)
                                    val pending = st.drain?.pendingInputs ?: 0
                                    if ((st.state == "draining" || st.state == "waiting_idle") && pending > 0) {
                                        Text(text = store.t("updateDrainingPendingInputs", mapOf("count" to pending)), color = p.text2, fontSize = PebbleFont.caption)
                                    }
                                }
                            }
                            hasUpdate && latest != null -> {
                                val verLabel = latest.tag.ifBlank { "v${latest.version}" }
                                TagPill(text = store.t("updateAvailableTag", mapOf("version" to verLabel)), bg = p.sage, fg = p.sageInk)
                            }
                            st?.state == "error" -> {
                                Text(text = updateErrorText(store, st), color = p.danger, fontSize = PebbleFont.secondary)
                            }
                            else -> {
                                Text(
                                    text = if (checkedText.isEmpty()) store.t("updateNeverChecked") else store.t("updateUpToDate"),
                                    color = p.text2,
                                    fontSize = PebbleFont.secondary,
                                )
                            }
                        }
                    }
                    when {
                        isApplying -> {
                            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                CircularProgressIndicator(modifier = Modifier.size(18.dp), strokeWidth = 2.dp, color = p.accent)
                                if (st.state != "restarting") {
                                    TextButton(onClick = { scope.launch { store.cancelUpdate() } }, contentPadding = PaddingValues(horizontal = 8.dp)) {
                                        Text(text = store.t("updateCancelBtn"), color = p.text2, fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                                    }
                                }
                            }
                        }
                        checking -> {
                            CircularProgressIndicator(modifier = Modifier.size(18.dp), strokeWidth = 2.dp, color = p.accent)
                        }
                        else -> {
                            TextButton(onClick = { scope.launch { store.checkForUpdates() } }, contentPadding = PaddingValues(horizontal = 8.dp)) {
                                Text(text = store.t("updateCheckBtn"), color = p.accent, fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                            }
                        }
                    }
                }
                if (!isApplying && hasUpdate && canSelfUpdate) {
                    Button(
                        onClick = { scope.launch { store.applyUpdate() } },
                        colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                        shape = PebbleDimens.rowShape,
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        Text(text = store.t("updateApplyBtn"), fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                    }
                }
                if (hasUpdate && latest != null) {
                    val minClient = (latest.compat?.minClientVersion ?: latest.minClientVersion).orEmpty().trim()
                    if (minClient.isNotEmpty()) {
                        val isHard = latest.compat?.hardGate == true
                        CardDivider()
                        Text(
                            text = store.t(if (isHard) "updateCompatHard" else "updateCompatSoft", mapOf("version" to minClient)),
                            color = if (isHard) p.danger else p.text2,
                            fontSize = PebbleFont.caption,
                        )
                    }
                }
                val rolledBackFrom = st?.rolledBackFrom.orEmpty().trim()
                if (rolledBackFrom.isNotEmpty()) {
                    CardDivider()
                    Text(
                        text = store.t("updateRolledBack", mapOf("version" to rolledBackFrom)),
                        color = p.danger,
                        fontSize = PebbleFont.caption,
                    )
                }
                if (hasUpdate && latest != null && latest.url.isNotBlank()) {
                    CardDivider()
                    Row(
                        modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp).clip(PebbleDimens.rowShape)
                            .clickable { ai.pebble.android.data.openExternalHttpUrl(context, latest.url) }
                            .padding(vertical = 6.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Text(store.t("updateViewRelease"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                        Icon(painterResource(PebbleIcons.ArrowOutward), contentDescription = null, tint = p.mute, modifier = Modifier.size(16.dp))
                    }
                }
                val notes = latest?.notes.orEmpty().trim()
                if (hasUpdate && notes.isNotEmpty()) {
                    CardDivider()
                    Row(
                        modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp).clip(PebbleDimens.rowShape)
                            .clickable { notesExpanded = !notesExpanded }
                            .padding(vertical = 4.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Text(text = store.t("updateReleaseNotes"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                        Icon(
                            painter = painterResource(if (notesExpanded) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore),
                            contentDescription = null,
                            tint = p.mute,
                            modifier = Modifier.size(18.dp),
                        )
                    }
                    if (notesExpanded) {
                        Text(
                            text = notes,
                            color = p.text2,
                            fontSize = PebbleFont.caption,
                            fontFamily = MonoFont,
                            modifier = Modifier.fillMaxWidth().clip(PebbleDimens.rowShape).background(p.s1).padding(10.dp),
                        )
                    }
                }
            }
        }
        if (checkedText.isNotEmpty()) {
            SectionFooter(store.t("updateLastChecked", mapOf("time" to checkedText)))
        }
        if (st != null) {
            SectionCard {
                Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                        Text(store.t("updateAutoCheck"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                        PebbleSwitch(checked = autoCheck, onCheckedChange = { next -> scope.launch { store.saveUpdateConfig(autoCheck = next) } })
                    }
                    CardDivider()
                    Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                            Text(store.t("updateAutoApply"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                            PebbleSwitch(checked = autoApply, onCheckedChange = { next -> scope.launch { store.saveUpdateConfig(autoApply = next) } })
                        }
                        Text(store.t("updateAutoApplyDesc"), color = p.text2, fontSize = PebbleFont.caption)
                    }
                    if (showPeerFollow) {
                        CardDivider()
                        Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                            Text(store.t("updateAutoFollowPeers"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                            PebbleSwitch(checked = autoFollowPeers, onCheckedChange = { next -> scope.launch { store.saveUpdateConfig(autoFollowPeers = next) } })
                        }
                    }
                    if (autoCheck && showDev) {
                        CardDivider()
                        Box(modifier = Modifier.fillMaxWidth()) {
                            Row(
                                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp).clip(PebbleDimens.rowShape)
                                    .clickable { intervalMenuOpen = true }
                                    .padding(vertical = 6.dp),
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                Text(store.t("updateInterval"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                                Text(store.t("updateInterval_$interval"), color = p.text2, fontSize = PebbleFont.secondary)
                                Icon(painterResource(PebbleIcons.ExpandMore), contentDescription = null, tint = p.mute, modifier = Modifier.size(18.dp))
                            }
                            DropdownMenu(expanded = intervalMenuOpen, onDismissRequest = { intervalMenuOpen = false }, containerColor = p.card) {
                                listOf("30m", "1h", "6h", "24h").forEach { iv ->
                                    DropdownMenuItem(
                                        text = { Text(store.t("updateInterval_$iv"), color = p.text, fontSize = PebbleFont.body) },
                                        onClick = {
                                            intervalMenuOpen = false
                                            scope.launch { store.saveUpdateConfig(interval = iv) }
                                        },
                                    )
                                }
                            }
                        }
                    }
                    if (showDev) {
                        CardDivider()
                        val channels = listOf("stable" to store.t("updateChannel_stable"), "prerelease" to store.t("updateChannel_prerelease"))
                        Text(store.t("updateChannel"), color = p.text2, fontSize = PebbleFont.secondary)
                        SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                            channels.forEachIndexed { idx, (key, lbl) ->
                                SegmentedButton(
                                    selected = channel == key,
                                    onClick = { scope.launch { store.saveUpdateConfig(channel = key) } },
                                    shape = SegmentedButtonDefaults.itemShape(idx, channels.size),
                                    label = { Text(lbl, fontSize = PebbleFont.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis) },
                                )
                            }
                        }
                    }
                }
            }
            SectionFooter(store.t("updateScopeNote"))
        }
    }

    if (!store.isConnected || store.supports("debug.logs")) {
        val canSyncDebugLogs = store.isConnected && store.supports("debug.logs")
        var showDebugLogs by remember { mutableStateOf(false) }
        var diagUploading by remember { mutableStateOf(false) }
        var diagNotice by remember { mutableStateOf("") }

        SectionHeader(store.t("debugLogsSection"))
        SectionCard {
            Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                @OptIn(ExperimentalLayoutApi::class)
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
            DiagnosticsLogsSheet(store = store, onDismiss = { showDebugLogs = false })
        }
    }

    if (store.isConnected) {
        MCPServersSection(store)
        ConfigSnapshotsSection(store)
    }

    SectionHeader(store.t("aboutSection"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            val gitCommitSha = remember(context) {
                runCatching { context.assets.open("pebble-git-commit.txt").bufferedReader().use { it.readText().trim() } }.getOrDefault("")
            }
            val appMeta = buildList {
                add(BuildConfig.VERSION_CODE.toString())
                val sha = gitCommitSha.take(8)
                if (sha.isNotEmpty() && sha != "unknown") add(sha)
            }.joinToString(" · ")
            val appVerDisplay = if (appMeta.isNotEmpty()) "${BuildConfig.VERSION_NAME} ($appMeta)" else BuildConfig.VERSION_NAME
            val serverVer = store.serverInfo?.version?.trim().orEmpty()
            val serverSha = store.serverInfo?.commit?.trim().orEmpty().takeIf { it.isNotEmpty() && it != "unknown" }?.take(8)
            val serverVerDisplay = when {
                serverVer.isEmpty() -> "—"
                !serverSha.isNullOrEmpty() -> "$serverVer ($serverSha)"
                else -> serverVer
            }
            Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                Text(store.t("appVersionLbl"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                Text(appVerDisplay, color = p.text2, fontSize = PebbleFont.secondary, fontFamily = MonoFont)
            }
            CardDivider()
            val apkState = store.clientApkUpdateState
            val latestClientVer = store.latestClientUpdateVersion
            LaunchedEffect(latestClientVer, store.updateStatus?.config?.autoFollowPeers) {
                store.maybeAutoDownloadClientApkUpdate(context)
            }
            when (apkState) {
                is ClientApkUpdateState.Downloading -> {
                    Row(
                        modifier = Modifier.fillMaxWidth().padding(vertical = 6.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        CircularProgressIndicator(modifier = Modifier.size(16.dp), strokeWidth = 2.dp, color = p.accent)
                        Text(
                            text = store.t("clientUpdateDownloading", mapOf("version" to apkState.version, "progress" to apkState.progress)),
                            color = p.text,
                            fontSize = PebbleFont.body,
                            modifier = Modifier.weight(1f),
                        )
                    }
                }
                is ClientApkUpdateState.ReadyToInstall -> {
                    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        Button(
                            onClick = { ApkSelfUpdater.launchInstall(context, apkState.apkFile) },
                            colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                            shape = PebbleDimens.rowShape,
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Text(store.t("clientUpdateInstallBtn", mapOf("version" to apkState.version)), fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                        }
                        if (apkState.source.contains("mesh", ignoreCase = true) || apkState.source.contains("peer", ignoreCase = true) || apkState.source.contains("local", ignoreCase = true)) {
                            Text(store.t("clientUpdateViaMesh"), color = p.text2, fontSize = PebbleFont.caption)
                        }
                    }
                }
                is ClientApkUpdateState.PermissionRequired -> {
                    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        Text(store.t("clientUpdatePermissionNeeded"), color = p.text2, fontSize = PebbleFont.caption)
                        Button(
                            onClick = {
                                store.refreshClientApkInstallPermission(context)
                                if (store.clientApkUpdateState is ClientApkUpdateState.PermissionRequired) {
                                    runCatching { context.startActivity(apkState.settingsIntent) }
                                } else {
                                    ApkSelfUpdater.launchInstall(context, apkState.apkFile)
                                }
                            },
                            colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                            shape = PebbleDimens.rowShape,
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Text(store.t("clientUpdateAllowInstallBtn"), fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                        }
                    }
                }
                is ClientApkUpdateState.Error -> {
                    Row(
                        modifier = Modifier.fillMaxWidth().padding(vertical = 4.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Text(apkState.message, color = p.danger, fontSize = PebbleFont.caption, modifier = Modifier.weight(1f))
                        TextButton(
                            onClick = { store.downloadClientApkUpdate(context, apkState.version) },
                            contentPadding = PaddingValues(horizontal = 8.dp),
                        ) {
                            Text(store.t("clientUpdateRetryBtn"), color = p.accent, fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                        }
                    }
                }
                is ClientApkUpdateState.Idle -> {
                    Row(
                        modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp).clip(PebbleDimens.rowShape)
                            .clickable {
                                if (latestClientVer.isNotEmpty()) {
                                    store.downloadClientApkUpdate(context, latestClientVer)
                                } else {
                                    ai.pebble.android.data.openExternalHttpUrl(context, "https://github.com/jarvisluk/Pebble-Bot/releases/latest")
                                }
                            }
                            .padding(vertical = 6.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Column(modifier = Modifier.weight(1f)) {
                            Text(store.t("clientUpdateDownloadBtn"), color = p.accent, fontSize = PebbleFont.body)
                            if (latestClientVer.isNotEmpty()) {
                                Text(store.t("clientUpdateNewerAvailable", mapOf("version" to latestClientVer)), color = p.text2, fontSize = PebbleFont.caption)
                            }
                        }
                        Icon(painterResource(PebbleIcons.ArrowOutward), contentDescription = null, tint = p.mute, modifier = Modifier.size(16.dp))
                    }
                }
            }
            if (showDev) {
                CardDivider()
                Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                    Text(store.t("serverVersionLbl"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                    Text(serverVerDisplay, color = p.text2, fontSize = PebbleFont.secondary, fontFamily = MonoFont)
                }
            }
            CardDivider()
            Row(
                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp).clip(PebbleDimens.rowShape)
                    .clickable {
                        ai.pebble.android.data.openExternalHttpUrl(context, "https://github.com/jarvisluk/Pebble-Bot")
                    }
                    .padding(vertical = 6.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(store.t("openSourceLinkBtn"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                Icon(painterResource(PebbleIcons.ArrowOutward), contentDescription = null, tint = p.mute, modifier = Modifier.size(16.dp))
            }
        }
    }
    SectionFooter(store.t("openSourceDesc"))
}

private fun updateApplyingText(store: PebbleStore, st: UpdateStatus): String {
    val ver = when {
        !st.targetVersion.isNullOrBlank() -> "v${st.targetVersion}"
        st.latest != null -> st.latest.tag.ifBlank { "v${st.latest.version}" }
        else -> ""
    }
    return when (st.state) {
        "downloading" -> {
            val peer = st.sourcePeer?.trim().orEmpty()
            if (peer.isNotEmpty()) {
                store.t("updateDownloadingFromPeer", mapOf("version" to ver, "peer" to peer, "progress" to st.progress))
            } else {
                store.t("updateDownloading", mapOf("version" to ver, "progress" to st.progress))
            }
        }
        "verifying" -> store.t("updateVerifying", mapOf("version" to ver))
        "waiting_idle" -> {
            val sec = maxOf(st.drain?.idleSeconds ?: 0, 1)
            val active = maxOf(st.drain?.total ?: 0, 0)
            if (active > 0) {
                store.t("updateWaitingIdleBusy", mapOf("count" to active, "seconds" to sec))
            } else {
                store.t("updateWaitingIdle", mapOf("seconds" to sec))
            }
        }
        "draining" -> store.t("updateDraining", mapOf("count" to maxOf(st.drain?.total ?: 0, 0)))
        "restarting" -> store.t("updateRestarting")
        else -> ""
    }
}

private fun updateErrorText(store: PebbleStore, st: UpdateStatus?): String = when (st?.errorCode) {
    "rate_limited" -> store.t("updateErrRateLimited")
    "network_error" -> store.t("updateErrNetwork")
    "self_update_unsupported" -> store.t("updateErrUnsupported")
    "not_writable" -> store.t("updateErrNotWritable")
    "asset_not_found" -> store.t("updateErrAssetNotFound")
    "bundle_incompatible" -> store.t("updateErrBundleIncompatible")
    "peer_unavailable" -> store.t("updateErrPeerUnavailable")
    "checksum_mismatch" -> store.t("updateErrChecksum")
    "signature_invalid" -> store.t("updateErrSignature")
    "downgrade_blocked" -> store.t("updateErrDowngrade")
    "release_yanked" -> store.t("updateErrYanked")
    "verify_failed" -> store.t("updateErrVerify")
    "drain_timeout" -> store.t("updateErrDrainTimeout")
    "apply_failed" -> store.t("updateErrApply")
    "local_update_forbidden" -> store.t("updateErrLocalForbidden")
    "invalid_local_artifact" -> store.t("updateErrInvalidLocal")
    else -> st?.error?.takeIf { it.isNotBlank() } ?: store.t("updateErrGeneric")
}

@Volatile private var checkedAtFmtLocale: Locale? = null
@Volatile private var checkedAtFmtCache: DateTimeFormatter? = null

private fun checkedAtFormatter(): DateTimeFormatter {
    val locale = Locale.getDefault()
    val cached = checkedAtFmtCache
    if (cached != null && locale == checkedAtFmtLocale) return cached
    val created = DateTimeFormatter.ofLocalizedDateTime(FormatStyle.SHORT, FormatStyle.SHORT).withLocale(locale)
    checkedAtFmtLocale = locale
    checkedAtFmtCache = created
    return created
}

internal fun formatCheckedAt(iso: String?): String {
    if (iso.isNullOrBlank()) return ""
    val inst = ai.pebble.android.data.parseIsoInstant(iso) ?: return iso
    return runCatching { checkedAtFormatter().format(inst.atZone(ZoneId.systemDefault())) }.getOrDefault(iso)
}
