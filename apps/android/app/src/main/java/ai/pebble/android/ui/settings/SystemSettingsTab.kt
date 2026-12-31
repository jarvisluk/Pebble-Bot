package ai.pebble.android.ui.settings

import android.Manifest
import android.content.Intent
import android.os.Build
import android.provider.Settings
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import ai.pebble.android.BuildConfig
import ai.pebble.android.R
import ai.pebble.android.data.ApkSelfUpdater
import ai.pebble.android.data.ClientApkUpdateState
import ai.pebble.android.data.ConnState
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.UpdateStatus
import ai.pebble.android.data.VaultBiometricAuthHelper
import ai.pebble.android.data.VaultBiometricToggleGuard
import ai.pebble.android.notify.NotificationHelper
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.ConfirmAlertDialog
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
import ai.pebble.android.ui.theme.StatusIndicator
import ai.pebble.android.ui.theme.TagPill
import kotlinx.coroutines.launch
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle
import java.util.Locale

@Composable
fun SystemSettingsTab(
    store: PebbleStore,
    onOpenConnect: () -> Unit = {},
    onOpenDesktop: (String, String?) -> Unit = { _, _ -> },
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val showDev = store.resolvedUIMode.showDeveloperSettings
    val biometricToggleGuard = remember { VaultBiometricToggleGuard() }
    var biometricAuthError by remember { mutableStateOf("") }
    var confirm by remember { mutableStateOf<ConfirmItem?>(null) }
    var notifGranted by remember { mutableStateOf(NotificationHelper.hasNotificationPermission(context)) }
    val notifLauncher = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
        notifGranted = granted || NotificationHelper.hasNotificationPermission(context)
    }
    val lifecycleOwner = LocalLifecycleOwner.current
    DisposableEffect(lifecycleOwner) {
        val observer = LifecycleEventObserver { _, event ->
            if (event == Lifecycle.Event.ON_RESUME) {
                notifGranted = NotificationHelper.hasNotificationPermission(context)
            }
        }
        lifecycleOwner.lifecycle.addObserver(observer)
        onDispose { lifecycleOwner.lifecycle.removeObserver(observer) }
    }
    LaunchedEffect(Unit) {
        runCatching { store.refreshMobileTailscale(includePeers = false) }
        if (store.isConnected && store.supports("update.check") && store.updateStatus == null) {
            runCatching { store.refreshUpdateStatus() }
        }
    }

    SettingsScopeHint(store.t("scopeHintLocal"))

    // 1. Appearance & Language
    SectionHeader(store.t("appearance"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            val themes = listOf("system" to store.t("followSystem"), "light" to store.t("themeLight"), "dark" to store.t("themeDark"))
            ai.pebble.android.ui.theme.PebbleSegmentedSelector(
                options = themes,
                selected = store.themePref,
                onSelect = { store.updateThemePref(it) },
            )
            CardDivider()
            var langMenuOpen by remember { mutableStateOf(false) }
            val langs = listOf(
                "system" to store.t("followSystem"),
                "en" to "English",
                "zh-CN" to "简体中文", // i18n:allow-cjk
                "zh-TW" to "繁體中文", // i18n:allow-cjk
                "ja" to "日本語", // i18n:allow-cjk
                "ko" to "한국어", // i18n:allow-cjk
                "ru" to "Русский",
                "es" to "Español",
                "fr" to "Français",
                "de" to "Deutsch",
            )
            val currentLangLabel = langs.firstOrNull { it.first == store.langPref }?.second ?: store.t("followSystem")
            Box {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(min = 48.dp)
                        .clip(PebbleDimens.rowShape)
                        .clickable { langMenuOpen = true }
                        .padding(vertical = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    Text(store.t("language"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                    Text(
                        text = currentLangLabel,
                        color = p.text2,
                        fontSize = PebbleFont.body,
                        fontWeight = FontWeight.Medium,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute)
                }
                DropdownMenu(
                    expanded = langMenuOpen,
                    onDismissRequest = { langMenuOpen = false },
                    containerColor = p.card,
                ) {
                    langs.forEach { (key, lbl) ->
                        DropdownMenuItem(
                            text = {
                                Text(
                                    text = lbl,
                                    color = if (store.langPref == key) p.accent else p.text,
                                    fontSize = PebbleFont.body,
                                    fontWeight = if (store.langPref == key) FontWeight.SemiBold else FontWeight.Normal,
                                )
                            },
                            onClick = {
                                langMenuOpen = false
                                if (store.langPref != key) {
                                    store.updateLangPref(key)
                                }
                            },
                        )
                    }
                }
            }
        }
    }

    ConfirmAlertDialog(item = confirm, onDismiss = { confirm = null })

    // 1.5. Local Network (Mobile built-in Tailscale WAN acceleration)
    MobileLocalNetworkTailscaleSection(
        store = store,
        onConfirm = { confirm = it },
    )

    // 2. Local Android Notifications
    SectionHeader(store.t("pushSection"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Row(modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp), verticalAlignment = Alignment.CenterVertically) {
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

    // 3. Biometric Unlock (moved out of Vault)
    SectionHeader(store.t("vaultSecurityTitle"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Row(
                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Text(store.t("vaultBiometricLock"), color = p.text, fontSize = PebbleFont.body)
                    Text(store.t("vaultBiometricLockDesc"), color = p.mute, fontSize = PebbleFont.caption)
                }
                PebbleSwitch(
                    checked = store.vaultBiometricLockEnabled,
                    onCheckedChange = { desired ->
                        val current = store.vaultBiometricLockEnabled
                        val reason = store.t(if (desired) "vaultBiometricEnableReason" else "vaultBiometricDisableReason")
                        biometricToggleGuard.requestToggle(
                            currentValue = current,
                            targetValue = desired,
                            authenticate = { onSuccess, onErr ->
                                VaultBiometricAuthHelper.authenticate(
                                    context = context,
                                    title = store.t("vaultBiometricLock"),
                                    subtitle = reason,
                                    onSuccess = onSuccess,
                                    onError = onErr,
                                )
                            },
                            onCommit = { confirmed ->
                                store.setVaultBiometricLockEnabled(confirmed)
                                biometricAuthError = ""
                            },
                            onCancelled = { errMsg ->
                                biometricAuthError = errMsg.ifBlank { store.t("vaultBiometricCancelled") }
                            },
                        )
                    },
                )
            }
            if (biometricAuthError.isNotBlank()) {
                Text(text = biometricAuthError, color = p.danger, fontSize = PebbleFont.caption)
            }
        }
    }

    // 4. Remote Desktop Interaction Preferences (shared pebble_prefs keys)
    var qualityPreset by remember {
        val raw = store.prefs.getString("desktop_quality_preset", "auto") ?: "auto"
        mutableStateOf(if (raw in setOf("auto", "low", "medium", "high", "ultra")) raw else "auto")
    }
    var targetFps by remember {
        val raw = store.prefs.getInt("desktop_target_fps", 0)
        mutableIntStateOf(if (raw in setOf(15, 30, 60, 120)) raw else 0)
    }
    var pointerMode by remember {
        val raw = store.prefs.getString("desktop_pointer_mode", "direct") ?: "direct"
        mutableStateOf(if (raw == "trackpad") "trackpad" else "direct")
    }
    var autoSyncClipboard by remember {
        mutableStateOf(store.prefs.getBoolean("desktop_auto_sync_clipboard", true))
    }
    var gestureMode by remember {
        val raw = store.prefs.getString("desktop_gesture_mode", "local_zoom") ?: "local_zoom"
        mutableStateOf(if (raw == "remote_gestures") "remote_gestures" else "local_zoom")
    }
    var keyRemap by remember {
        val raw = store.prefs.getString("desktop_key_remap", "auto") ?: "auto"
        mutableStateOf(if (raw in setOf("auto", "swap_cmd_ctrl", "raw")) raw else "auto")
    }
    var captureShortcuts by remember {
        mutableStateOf(store.prefs.getBoolean("desktop_capture_shortcuts", true))
    }
    var qualityMenuOpen by remember { mutableStateOf(false) }
    var fpsMenuOpen by remember { mutableStateOf(false) }

    SectionHeader(store.t("localDesktopPrefsTitle"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            val qualityOptions = listOf(
                "auto" to store.t("deskPresetAuto"),
                "low" to store.t("deskPresetLow"),
                "medium" to store.t("deskPresetMedium"),
                "high" to store.t("deskPresetHigh"),
                "ultra" to store.t("deskPresetUltra"),
            )
            Box(modifier = Modifier.fillMaxWidth()) {
                val curQualityLabel = qualityOptions.firstOrNull { it.first == qualityPreset }?.second ?: qualityPreset
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(min = 48.dp)
                        .clip(PebbleDimens.rowShape)
                        .clickable { qualityMenuOpen = true }
                        .padding(vertical = 6.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(store.t("localDesktopQuality"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                    Text(curQualityLabel, color = p.text2, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium)
                    Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute)
                }
                DropdownMenu(expanded = qualityMenuOpen, onDismissRequest = { qualityMenuOpen = false }, containerColor = p.card) {
                    qualityOptions.forEach { (id, lbl) ->
                        DropdownMenuItem(
                            text = { Text(lbl, color = if (id == qualityPreset) p.accent else p.text, fontSize = PebbleFont.body) },
                            onClick = {
                                qualityMenuOpen = false
                                qualityPreset = id
                                store.prefs.edit().putString("desktop_quality_preset", id).apply()
                            },
                        )
                    }
                }
            }
            CardDivider()
            val fpsOptions = listOf(
                0 to store.t("deskPresetAuto"),
                15 to "15 fps",
                30 to "30 fps",
                60 to "60 fps",
                120 to "120 fps",
            )
            Box(modifier = Modifier.fillMaxWidth()) {
                val curFpsLabel = fpsOptions.firstOrNull { it.first == targetFps }?.second ?: store.t("deskPresetAuto")
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(min = 48.dp)
                        .clip(PebbleDimens.rowShape)
                        .clickable { fpsMenuOpen = true }
                        .padding(vertical = 6.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(store.t("localDesktopFps"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                    Text(curFpsLabel, color = p.text2, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium)
                    Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute)
                }
                DropdownMenu(expanded = fpsMenuOpen, onDismissRequest = { fpsMenuOpen = false }, containerColor = p.card) {
                    fpsOptions.forEach { (fpsVal, lbl) ->
                        DropdownMenuItem(
                            text = { Text(lbl, color = if (fpsVal == targetFps) p.accent else p.text, fontSize = PebbleFont.body) },
                            onClick = {
                                fpsMenuOpen = false
                                targetFps = fpsVal
                                store.prefs.edit().putInt("desktop_target_fps", fpsVal).apply()
                            },
                        )
                    }
                }
            }
            CardDivider()
            Text(store.t("localDesktopPointerMode"), color = p.text2, fontSize = PebbleFont.secondary)
            ai.pebble.android.ui.theme.PebbleSegmentedSelector(
                options = listOf(
                    "direct" to store.t("deskInputDirectTouch"),
                    "trackpad" to store.t("deskInputTrackpad"),
                ),
                selected = pointerMode,
                onSelect = { next ->
                    pointerMode = next
                    store.prefs.edit().putString("desktop_pointer_mode", next).apply()
                },
            )
            CardDivider()
            Text(store.t("localDesktopGesture"), color = p.text2, fontSize = PebbleFont.secondary)
            ai.pebble.android.ui.theme.PebbleSegmentedSelector(
                options = listOf(
                    "local_zoom" to stringResource(R.string.desk_gesture_mode_local),
                    "remote_gestures" to stringResource(R.string.desk_gesture_mode_remote),
                ),
                selected = gestureMode,
                onSelect = { next ->
                    gestureMode = next
                    store.prefs.edit().putString("desktop_gesture_mode", next).apply()
                },
            )
            CardDivider()
            Text(store.t("localDesktopKeymap"), color = p.text2, fontSize = PebbleFont.secondary)
            ai.pebble.android.ui.theme.PebbleSegmentedSelector(
                options = listOf(
                    "auto" to stringResource(R.string.desk_key_remap_auto),
                    "swap_cmd_ctrl" to stringResource(R.string.desk_key_remap_swap),
                    "raw" to stringResource(R.string.desk_key_remap_raw),
                ),
                selected = keyRemap,
                onSelect = { next ->
                    keyRemap = next
                    store.prefs.edit().putString("desktop_key_remap", next).apply()
                },
            )
            CardDivider()
            Row(modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp), verticalAlignment = Alignment.CenterVertically) {
                Text(store.t("localDesktopClipboard"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                PebbleSwitch(
                    checked = autoSyncClipboard,
                    onCheckedChange = { next ->
                        autoSyncClipboard = next
                        store.prefs.edit().putBoolean("desktop_auto_sync_clipboard", next).apply()
                    },
                )
            }
            CardDivider()
            Row(modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp), verticalAlignment = Alignment.CenterVertically) {
                Text(store.t("localDesktopCaptureShortcuts"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                PebbleSwitch(
                    checked = captureShortcuts,
                    onCheckedChange = { next ->
                        captureShortcuts = next
                        store.prefs.edit().putBoolean("desktop_capture_shortcuts", next).apply()
                    },
                )
            }
        }
    }
    SectionFooter(store.t("localDesktopPrefsDesc"))

    // 5. Connected Host & Android APK Self-Update
    val hostColor = when (store.connState) {
        ConnState.CONNECTED -> if (store.online) p.sageInk else p.busyInk
        ConnState.CONNECTING -> p.busyInk
        ConnState.UNAUTHORIZED, ConnState.ERROR -> p.danger
        ConnState.IDLE -> p.mute
    }
    val hostText = when (val s = store.activeServer) {
        null -> store.t("disconnected")
        else -> when (store.connState) {
            ConnState.CONNECTING -> "${s.label} · ${store.t("connectingShort")}"
            ConnState.UNAUTHORIZED -> "${s.label} · ${store.t("needsToken")}"
            ConnState.ERROR -> "${s.label} · ${store.t("connLost")}"
            ConnState.CONNECTED -> if (store.online) s.label else "${s.label} · ${store.t("reconnecting")}"
            ConnState.IDLE -> store.t("disconnected")
        }
    }

    SectionHeader(store.t("localClientAppSection"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            val active = store.activeServer
            if (active != null) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(min = 48.dp)
                        .clip(PebbleDimens.rowShape)
                        .clickable(onClick = onOpenConnect)
                        .padding(vertical = 4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Box(modifier = Modifier.size(8.dp).clip(CircleShape).background(hostColor))
                    Text(hostText, color = p.text, fontSize = PebbleFont.body, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
                    Text(store.t("switchHost"), color = p.accent, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium)
                }
                Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(store.t("connAddr"), color = p.text2, fontSize = PebbleFont.secondary)
                    Text(
                        text = active.address,
                        color = p.text2,
                        fontSize = PebbleFont.secondary,
                        fontFamily = MonoFont,
                        maxLines = 1,
                        overflow = TextOverflow.MiddleEllipsis,
                        textAlign = TextAlign.End,
                        modifier = Modifier.weight(1f),
                    )
                }
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    StatusIndicator(
                        text = if (store.online) store.t("streamConnected") else store.t("reconnecting"),
                        color = if (store.online) p.sageInk else p.mute,
                    )
                    Text("·", color = p.mute, fontSize = PebbleFont.caption)
                    Text(
                        text = when {
                            store.isTailscale -> store.t("tailscaleVia")
                            store.isTailcat -> store.t("tailcatE2E")
                            else -> store.t("httpLan")
                        },
                        color = if (store.isTailscale) p.sageInk else p.text2,
                        fontSize = PebbleFont.caption,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            } else {
                Text(store.t("notConnectedHost"), color = p.mute, fontSize = PebbleFont.body)
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(min = 48.dp)
                        .clip(PebbleDimens.rowShape)
                        .clickable(onClick = onOpenConnect)
                        .padding(vertical = 6.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(store.t("manageConn"), color = p.accent, fontSize = PebbleFont.body, fontWeight = FontWeight.Medium)
                }
            }
            if (active != null) {
                CardDivider()
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(min = 48.dp)
                        .clip(PebbleDimens.rowShape)
                        .clickable {
                            val firstTo = store.takeovers.firstOrNull()
                            onOpenDesktop(firstTo?.target ?: "local", firstTo?.botId)
                        }
                        .padding(vertical = 6.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Icon(painterResource(PebbleIcons.DesktopWindows), contentDescription = null, tint = p.accent, modifier = Modifier.size(18.dp))
                    val lbl = if (store.takeovers.isEmpty()) store.t("openHostDesktop") else "${store.t("openHostDesktop")} (${store.takeovers.size})"
                    Text(lbl, color = p.accent, fontSize = PebbleFont.body, fontWeight = FontWeight.Medium)
                }
            }
            CardDivider()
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
                        modifier = Modifier
                            .fillMaxWidth()
                            .heightIn(min = 48.dp)
                            .clip(PebbleDimens.rowShape)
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
                modifier = Modifier
                    .fillMaxWidth()
                    .heightIn(min = 48.dp)
                    .clip(PebbleDimens.rowShape)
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

@Composable
internal fun HostSoftwareUpdateSection(
    store: PebbleStore,
    peerId: String?,
    readOnly: Boolean = false,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val showDev = store.resolvedUIMode.showDeveloperSettings
    val showDevicesNet = store.resolvedUIMode.categories["devicesNet"] == true
    val isSelf = peerId.isNullOrBlank() || peerId == store.effectiveSelfHostId

    var hostStatus by remember(peerId) { mutableStateOf(if (isSelf) store.updateStatus else null) }
    var checking by remember(peerId) { mutableStateOf(false) }
    var notesExpanded by remember(peerId) { mutableStateOf(false) }
    var intervalMenuOpen by remember { mutableStateOf(false) }

    LaunchedEffect(peerId, store.isConnected) {
        if (!store.isConnected || !store.supports("update.check")) return@LaunchedEffect
        runCatching { store.fetchUpdateStatus(peerId) }
            .onSuccess { hostStatus = it }
    }

    val st = if (isSelf) (store.updateStatus ?: hostStatus) else hostStatus
    val isApplying = st?.isApplying == true
    val isChecking = checking || (isSelf && store.updateChecking) || st?.state == "checking"
    val latest = st?.latest
    val hasUpdate = st != null && (st.hasUpdate || (latest?.version.orEmpty().isNotBlank() && st.currentVersion.isNotBlank() && PebbleStore.isSemVerNewer(latest?.version.orEmpty(), st.currentVersion)))
    val canSelfUpdate = !readOnly && store.supports("update.apply") && (st?.selfUpdateSupported == true)
    val checkedText = formatCheckedAt(st?.checkedAt)
    val autoCheck = st?.config?.autoCheck ?: true
    val autoApply = st?.config?.autoApply ?: false
    val autoFollowPeers = st?.config?.autoFollowPeers ?: true
    val interval = st?.config?.interval ?: "6h"
    val channel = st?.config?.channel ?: "stable"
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
                                Text(text = updateApplyingText(store, st!!), color = p.text, fontSize = PebbleFont.secondary)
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
                            if (st?.state != "restarting" && !readOnly) {
                                TextButton(
                                    onClick = {
                                        scope.launch {
                                            store.cancelUpdate(peerId)?.let { hostStatus = it }
                                        }
                                    },
                                    contentPadding = PaddingValues(horizontal = 8.dp),
                                ) {
                                    Text(text = store.t("updateCancelBtn"), color = p.text2, fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                                }
                            }
                        }
                    }
                    isChecking -> {
                        CircularProgressIndicator(modifier = Modifier.size(18.dp), strokeWidth = 2.dp, color = p.accent)
                    }
                    else -> {
                        TextButton(
                            enabled = !readOnly,
                            onClick = {
                                checking = true
                                scope.launch {
                                    try {
                                        store.checkForUpdates(peerId)?.let { hostStatus = it }
                                    } finally {
                                        checking = false
                                    }
                                }
                            },
                            contentPadding = PaddingValues(horizontal = 8.dp),
                        ) {
                            Text(text = store.t("updateCheckBtn"), color = p.accent, fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                        }
                    }
                }
            }
            if (!isApplying && hasUpdate && canSelfUpdate) {
                Button(
                    onClick = {
                        scope.launch {
                            store.applyUpdate(peerId = peerId)?.let { hostStatus = it }
                        }
                    },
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
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(min = 48.dp)
                        .clip(PebbleDimens.rowShape)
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
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(min = 48.dp)
                        .clip(PebbleDimens.rowShape)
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
                    PebbleSwitch(
                        checked = autoCheck,
                        enabled = !readOnly,
                        onCheckedChange = { next ->
                            scope.launch { store.saveUpdateConfig(autoCheck = next, peerId = peerId)?.let { hostStatus = it } }
                        },
                    )
                }
                CardDivider()
                Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                        Text(store.t("updateAutoApply"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                        PebbleSwitch(
                            checked = autoApply,
                            enabled = !readOnly,
                            onCheckedChange = { next ->
                                scope.launch { store.saveUpdateConfig(autoApply = next, peerId = peerId)?.let { hostStatus = it } }
                            },
                        )
                    }
                    Text(store.t("updateAutoApplyDesc"), color = p.text2, fontSize = PebbleFont.caption)
                }
                if (showPeerFollow) {
                    CardDivider()
                    Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                        Text(store.t("updateAutoFollowPeers"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                        PebbleSwitch(
                            checked = autoFollowPeers,
                            enabled = !readOnly,
                            onCheckedChange = { next ->
                                scope.launch { store.saveUpdateConfig(autoFollowPeers = next, peerId = peerId)?.let { hostStatus = it } }
                            },
                        )
                    }
                }
                if (autoCheck && showDev) {
                    CardDivider()
                    Box(modifier = Modifier.fillMaxWidth()) {
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .heightIn(min = 48.dp)
                                .clip(PebbleDimens.rowShape)
                                .clickable(enabled = !readOnly) { intervalMenuOpen = true }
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
                                        scope.launch { store.saveUpdateConfig(interval = iv, peerId = peerId)?.let { hostStatus = it } }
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
                    ai.pebble.android.ui.theme.PebbleSegmentedSelector(
                        options = channels,
                        selected = channel,
                        enabled = { !readOnly },
                        onSelect = { key ->
                            scope.launch { store.saveUpdateConfig(channel = key, peerId = peerId)?.let { hostStatus = it } }
                        },
                    )
                }
            }
        }
        SectionFooter(store.t("updateScopeNote"))
    }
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

@Composable
internal fun MobileLocalNetworkTailscaleSection(
    store: PebbleStore,
    onConfirm: (ConfirmItem) -> Unit,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val ts = store.mobileTailscale
    val state = ts?.state ?: if (store.tsBinding) "starting" else "disabled"
    val isRunning = state == "running"
    val isSigningIn = store.tsBinding || state == "starting" || state == "needs_login"
    val accountDisplay = ts?.account?.trim().orEmpty().ifEmpty { ts?.tailnet?.trim().orEmpty() }

    LaunchedEffect(Unit) {
        runCatching { store.refreshMobileTailscale(includePeers = false) }
    }

    SectionHeader(store.t("localNetworkSection"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            when {
                isRunning -> {
                    Row(
                        modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Text("Tailscale", color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                            StatusIndicator(text = store.t("tsMobileLoggedIn"), color = p.sageInk)
                            if (store.isTailscale) {
                                Text("·", color = p.mute, fontSize = PebbleFont.caption)
                                Text(store.t("tailscaleVia"), color = p.sageInk, fontSize = PebbleFont.caption, maxLines = 1, overflow = TextOverflow.Ellipsis)
                            }
                        }
                    }
                    if (accountDisplay.isNotEmpty()) {
                        CardDivider()
                        Row(
                            modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Text(store.t("tsAccountLabel"), color = p.text2, fontSize = PebbleFont.body)
                            Text(
                                text = accountDisplay,
                                color = p.text2,
                                fontSize = PebbleFont.secondary,
                                maxLines = 1,
                                overflow = TextOverflow.MiddleEllipsis,
                                textAlign = TextAlign.End,
                                modifier = Modifier.weight(1f),
                            )
                        }
                    }
                    CardDivider()
                    OutlinedButton(
                        onClick = {
                            onConfirm(
                                ConfirmItem(
                                    title = store.t("tsLogoutTitle"),
                                    message = store.t("tsLogoutDesc"),
                                ) {
                                    scope.launch { store.logoutTailscale() }
                                },
                            )
                        },
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        Text(store.t("tsLogout"), color = p.danger, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium)
                    }
                }
                isSigningIn -> {
                    Row(
                        modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Text("Tailscale", color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                        CircularProgressIndicator(modifier = Modifier.size(16.dp), strokeWidth = 2.dp, color = p.accent)
                        Text(
                            text = if (state == "needs_login") store.t("tsNeedsLogin") else store.t("tsBinding"),
                            color = p.busyInk,
                            fontSize = PebbleFont.secondary,
                        )
                    }
                    val authUrl = ts?.authUrl.orEmpty()
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                        if (authUrl.isNotEmpty()) {
                            Button(
                                onClick = { ai.pebble.android.data.openExternalHttpUrl(context, authUrl) },
                                colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                            ) {
                                Text(store.t("tsOpenLogin"), fontSize = PebbleFont.secondary)
                            }
                        }
                        OutlinedButton(onClick = { scope.launch { store.logoutTailscale() } }) {
                            Text(store.t("cancel"), color = p.danger, fontSize = PebbleFont.secondary)
                        }
                    }
                }
                else -> {
                    Row(
                        modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Text("Tailscale", color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                        if (state == "error" && !ts?.error.isNullOrBlank()) {
                            Text(
                                text = ts?.error.orEmpty(),
                                color = p.danger,
                                fontSize = PebbleFont.caption,
                                maxLines = 2,
                                overflow = TextOverflow.Ellipsis,
                            )
                        } else {
                            Text(store.t("tsNotLoggedIn"), color = p.text2, fontSize = PebbleFont.secondary)
                        }
                    }
                    Button(
                        onClick = { scope.launch { store.bindTailscale() } },
                        colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        Text(store.t("tsSignInBtn"), fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                    }
                }
            }
        }
    }
    SectionFooter(store.t("tsMobileLocalNetFooter"))
}
