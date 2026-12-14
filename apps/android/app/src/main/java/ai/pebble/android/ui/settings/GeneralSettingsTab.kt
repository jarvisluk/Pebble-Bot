package ai.pebble.android.ui.settings

import android.Manifest
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.provider.Settings
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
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
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import ai.pebble.android.BuildConfig
import ai.pebble.android.data.ClientDiagnosticsLogger
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.UpdateStatus
import ai.pebble.android.notify.NotificationHelper
import ai.pebble.android.ui.theme.CardDivider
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
import kotlinx.coroutines.launch
import java.text.DateFormat
import java.time.Instant
import java.util.Date

@Composable
fun GeneralSettingsTab(store: PebbleStore) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()

    var notifGranted by remember { mutableStateOf(NotificationHelper.hasNotificationPermission(context)) }
    val notifLauncher = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
        notifGranted = granted || NotificationHelper.hasNotificationPermission(context)
    }
    val lifecycleOwner = LocalLifecycleOwner.current
    androidx.compose.runtime.DisposableEffect(lifecycleOwner) {
        val observer = LifecycleEventObserver { _, event ->
            if (event == Lifecycle.Event.ON_RESUME) {
                notifGranted = NotificationHelper.hasNotificationPermission(context)
            }
        }
        lifecycleOwner.lifecycle.addObserver(observer)
        onDispose { lifecycleOwner.lifecycle.removeObserver(observer) }
    }

    SectionHeader(store.t("appearance"))
    SectionCard {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            val themes = listOf(
                "system" to store.t("followSystem"),
                "light" to store.t("themeLight"),
                "dark" to store.t("themeDark"),
            )
            SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                themes.forEachIndexed { idx, (key, lbl) ->
                    SegmentedButton(
                        selected = store.themePref == key,
                        onClick = { store.updateThemePref(key) },
                        shape = SegmentedButtonDefaults.itemShape(idx, themes.size),
                        label = { Text(lbl, fontSize = PebbleFont.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis) },
                    )
                }
            }

            CardDivider()

            val langs = listOf(
                "system" to store.t("followSystem"),
                "zh-CN" to "简体中文", // i18n:allow-cjk
                "en" to "English",
            )
            Text(store.t("language"), color = p.text2, fontSize = PebbleFont.secondary)
            SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                langs.forEachIndexed { idx, (key, lbl) ->
                    SegmentedButton(
                        selected = store.langPref == key,
                        onClick = { store.updateLangPref(key) },
                        shape = SegmentedButtonDefaults.itemShape(idx, langs.size),
                        label = { Text(lbl, fontSize = PebbleFont.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis) },
                    )
                }
            }

            if (store.isConnected) {
                CardDivider()

                val runningMode = if (store.settings?.defaultRunningSendMode == "queue") "queue" else "steer"
                val sendModes = listOf(
                    "steer" to store.t("runningSendModeSteer"),
                    "queue" to store.t("runningSendModeQueue"),
                )
                Text(store.t("runningSendModeLabel"), color = p.text2, fontSize = PebbleFont.secondary)
                SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                    sendModes.forEachIndexed { idx, (key, lbl) ->
                        SegmentedButton(
                            selected = runningMode == key,
                            onClick = {
                                if (runningMode != key) {
                                    scope.launch {
                                        runCatching { store.setDefaultRunningSendMode(key) }
                                    }
                                }
                            },
                            shape = SegmentedButtonDefaults.itemShape(idx, sendModes.size),
                            label = { Text(lbl, fontSize = PebbleFont.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis) },
                        )
                    }
                }
                Text(
                    text = store.t(if (runningMode == "queue") "runningSendModeQueueDesc" else "runningSendModeSteerDesc"),
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                )
            }
        }
    }

    if (store.isConnected) {
        PrimaryBotAndTrashSections(store)
    }

    SectionHeader(store.t("pushSection"))
    SectionCard {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                Text(store.t("pushSystemPerm"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                PebbleSwitch(
                    checked = notifGranted,
                    onCheckedChange = { next ->
                        if (next && Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
                            notifLauncher.launch(Manifest.permission.POST_NOTIFICATIONS)
                        } else {
                            runCatching {
                                context.startActivity(
                                    Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS)
                                        .putExtra(Settings.EXTRA_APP_PACKAGE, context.packageName),
                                )
                            }
                        }
                    },
                )
            }
            CardDivider()
            Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                Text(store.t("pushAndroidChannel"), color = p.text2, fontSize = PebbleFont.secondary, modifier = Modifier.weight(1f))
                Text(
                    text = if (notifGranted) store.t("pushEnabled") else store.t("pushDisabled"),
                    color = if (notifGranted) p.sageInk else p.mute,
                    fontSize = PebbleFont.secondary,
                )
            }
        }
    }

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
        val autoFollowPeers = st?.config?.autoFollowPeers ?: true
        val interval = st?.config?.interval ?: "6h"
        val channel = st?.config?.channel ?: "stable"
        var notesExpanded by remember { mutableStateOf(false) }
        var intervalMenuOpen by remember { mutableStateOf(false) }

        SectionHeader(store.t("updateSection"))
        SectionCard {
            Column(
                modifier = Modifier.padding(14.dp),
                verticalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Box(modifier = Modifier.weight(1f)) {
                        when {
                            isApplying -> {
                                Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                    Text(
                                        text = updateApplyingText(store, st),
                                        color = p.text,
                                        fontSize = PebbleFont.secondary,
                                    )
                                    val pending = st.drain?.pendingInputs ?: 0
                                    if ((st.state == "draining" || st.state == "waiting_idle") && pending > 0) {
                                        Text(
                                            text = store.t("updateDrainingPendingInputs", mapOf("count" to pending)),
                                            color = p.text2,
                                            fontSize = PebbleFont.caption,
                                        )
                                    }
                                }
                            }
                            hasUpdate && latest != null -> {
                                val verLabel = latest.tag.ifBlank { "v${latest.version}" }
                                TagPill(
                                    text = store.t("updateAvailableTag", mapOf("version" to verLabel)),
                                    bg = p.sage,
                                    fg = p.sageInk,
                                )
                            }
                            st?.state == "error" -> {
                                Text(
                                    text = updateErrorText(store, st),
                                    color = p.danger,
                                    fontSize = PebbleFont.secondary,
                                )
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
                            Row(
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                            ) {
                                CircularProgressIndicator(modifier = Modifier.size(18.dp), strokeWidth = 2.dp, color = p.accent)
                                if (st.state != "restarting") {
                                    TextButton(
                                        onClick = { scope.launch { store.cancelUpdate() } },
                                        contentPadding = PaddingValues(horizontal = 8.dp),
                                    ) {
                                        Text(
                                            text = store.t("updateCancelBtn"),
                                            color = p.text2,
                                            fontSize = PebbleFont.secondary,
                                            fontWeight = FontWeight.SemiBold,
                                        )
                                    }
                                }
                            }
                        }
                        checking -> {
                            CircularProgressIndicator(modifier = Modifier.size(18.dp), strokeWidth = 2.dp, color = p.accent)
                        }
                        else -> {
                            TextButton(
                                onClick = { scope.launch { store.checkForUpdates() } },
                                contentPadding = PaddingValues(horizontal = 8.dp),
                            ) {
                                Text(
                                    text = store.t("updateCheckBtn"),
                                    color = p.accent,
                                    fontSize = PebbleFont.secondary,
                                    fontWeight = FontWeight.SemiBold,
                                )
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
                        Text(
                            text = store.t("updateApplyBtn"),
                            fontSize = PebbleFont.secondary,
                            fontWeight = FontWeight.SemiBold,
                        )
                    }
                }

                if (hasUpdate && latest != null && latest.url.isNotBlank()) {
                    CardDivider()
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(PebbleDimens.rowShape)
                            .clickable {
                                ai.pebble.android.data.openExternalHttpUrl(context, latest.url)
                            }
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
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(PebbleDimens.rowShape)
                            .clickable { notesExpanded = !notesExpanded }
                            .padding(vertical = 4.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Text(
                            text = store.t("updateReleaseNotes"),
                            color = p.text,
                            fontSize = PebbleFont.body,
                            modifier = Modifier.weight(1f),
                        )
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
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(PebbleDimens.rowShape)
                                .background(p.s1)
                                .padding(10.dp),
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
                Column(
                    modifier = Modifier.padding(14.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                        Text(store.t("updateAutoCheck"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                        PebbleSwitch(
                            checked = autoCheck,
                            onCheckedChange = { next ->
                                scope.launch { store.saveUpdateConfig(autoCheck = next) }
                            },
                        )
                    }

                    CardDivider()
                    Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                        Text(store.t("updateAutoFollowPeers"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                        PebbleSwitch(
                            checked = autoFollowPeers,
                            onCheckedChange = { next ->
                                scope.launch { store.saveUpdateConfig(autoFollowPeers = next) }
                            },
                        )
                    }

                    if (autoCheck) {
                        CardDivider()
                        Box(modifier = Modifier.fillMaxWidth()) {
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .clip(PebbleDimens.rowShape)
                                    .clickable { intervalMenuOpen = true }
                                    .padding(vertical = 6.dp),
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                Text(store.t("updateInterval"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                                Text(store.t("updateInterval_$interval"), color = p.text2, fontSize = PebbleFont.secondary)
                                Icon(painterResource(PebbleIcons.ExpandMore), contentDescription = null, tint = p.mute, modifier = Modifier.size(18.dp))
                            }
                            DropdownMenu(
                                expanded = intervalMenuOpen,
                                onDismissRequest = { intervalMenuOpen = false },
                                containerColor = p.card,
                            ) {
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

                    CardDivider()
                    val channels = listOf(
                        "stable" to store.t("updateChannel_stable"),
                        "prerelease" to store.t("updateChannel_prerelease"),
                    )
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
    }

    if (store.isConnected && store.supports("debug.logs")) {
        var showDebugLogs by remember { mutableStateOf(false) }
        var diagUploading by remember { mutableStateOf(false) }
        var diagNotice by remember { mutableStateOf("") }

        SectionHeader(store.t("debugLogsSection"))
        SectionCard {
            Column(
                modifier = Modifier.padding(14.dp),
                verticalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                @OptIn(ExperimentalLayoutApi::class)
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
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
                        enabled = !diagUploading,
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
            DiagnosticsLogsSheet(
                store = store,
                onDismiss = { showDebugLogs = false },
            )
        }
    }

    SectionHeader(store.t("aboutSection"))
    SectionCard {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            val gitCommitSha = remember(context) {
                runCatching {
                    context.assets.open("pebble-git-commit.txt").bufferedReader().use { it.readText().trim() }
                }.getOrDefault("")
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
            Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                Text(store.t("serverVersionLbl"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                Text(serverVerDisplay, color = p.text2, fontSize = PebbleFont.secondary, fontFamily = MonoFont)
            }
            CardDivider()
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .clip(PebbleDimens.rowShape)
                    .clickable {
                        ai.pebble.android.data.openExternalHttpUrl(context, "https://github.com/jarvisluk/pebble")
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
    "verify_failed" -> store.t("updateErrVerify")
    "drain_timeout" -> store.t("updateErrDrainTimeout")
    "apply_failed" -> store.t("updateErrApply")
    "local_update_forbidden" -> store.t("updateErrLocalForbidden")
    "invalid_local_artifact" -> store.t("updateErrInvalidLocal")
    else -> st?.error?.takeIf { it.isNotBlank() } ?: store.t("updateErrGeneric")
}

private fun formatCheckedAt(iso: String?): String {
    if (iso.isNullOrBlank()) return ""
    return runCatching {
        val date = Date.from(Instant.parse(iso))
        DateFormat.getDateTimeInstance(DateFormat.SHORT, DateFormat.SHORT).format(date)
    }.getOrDefault(iso)
}
