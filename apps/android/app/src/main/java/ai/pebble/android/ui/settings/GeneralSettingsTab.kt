package ai.pebble.android.ui.settings
import android.Manifest; import android.content.Intent; import android.net.Uri; import android.os.Build; import android.provider.Settings; import androidx.activity.compose.rememberLauncherForActivityResult; import androidx.activity.result.contract.ActivityResultContracts; import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement; import androidx.compose.foundation.layout.Box; import androidx.compose.foundation.layout.Column; import androidx.compose.foundation.layout.ExperimentalLayoutApi; import androidx.compose.foundation.layout.FlowRow; import androidx.compose.foundation.layout.PaddingValues; import androidx.compose.foundation.layout.Row; import androidx.compose.foundation.layout.fillMaxWidth; import androidx.compose.foundation.layout.padding; import androidx.compose.foundation.layout.size; import androidx.compose.material3.Button; import androidx.compose.material3.ButtonDefaults; import androidx.compose.material3.CircularProgressIndicator; import androidx.compose.material3.DropdownMenu; import androidx.compose.material3.DropdownMenuItem; import androidx.compose.material3.Icon; import androidx.compose.material3.OutlinedButton; import androidx.compose.material3.SegmentedButton; import androidx.compose.material3.SegmentedButtonDefaults; import androidx.compose.material3.SingleChoiceSegmentedButtonRow; import androidx.compose.material3.Text; import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable; import androidx.compose.runtime.LaunchedEffect; import androidx.compose.runtime.getValue; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.remember; import androidx.compose.runtime.rememberCoroutineScope; import androidx.compose.runtime.setValue; import androidx.compose.ui.Alignment; import androidx.compose.ui.Modifier; import androidx.compose.ui.draw.clip; import androidx.compose.ui.platform.LocalContext; import androidx.compose.ui.res.painterResource; import androidx.compose.ui.text.font.FontWeight; import androidx.compose.ui.text.style.TextOverflow; import androidx.compose.ui.unit.dp; import androidx.lifecycle.Lifecycle; import androidx.lifecycle.LifecycleEventObserver; import androidx.lifecycle.compose.LocalLifecycleOwner; import ai.pebble.android.BuildConfig; import ai.pebble.android.data.ClientDiagnosticsLogger; import ai.pebble.android.data.PebbleStore; import ai.pebble.android.data.UpdateStatus; import ai.pebble.android.notify.NotificationHelper; import ai.pebble.android.ui.theme.CardDivider; import ai.pebble.android.ui.theme.LocalPalette
import android.widget.Toast
import androidx.compose.foundation.layout.heightIn
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Slider
import androidx.compose.material3.SliderDefaults
import kotlin.math.roundToInt
import ai.pebble.android.data.UIModeConfig
import ai.pebble.android.data.UIModeNodeOverride
import ai.pebble.android.ui.theme.MonoFont; import ai.pebble.android.ui.theme.PebbleDimens; import ai.pebble.android.ui.theme.PebbleFont; import ai.pebble.android.ui.theme.PebbleIcons; import ai.pebble.android.ui.theme.PebbleSwitch; import ai.pebble.android.ui.theme.SectionCard; import ai.pebble.android.ui.theme.SectionFooter; import ai.pebble.android.ui.theme.SectionHeader; import ai.pebble.android.ui.theme.TagPill; import kotlinx.coroutines.launch; import java.time.Instant; import java.time.ZoneId; import java.time.format.DateTimeFormatter; import java.time.format.FormatStyle; import java.util.Locale
@Composable fun GeneralSettingsTab(store: PebbleStore) {
    val p = LocalPalette.current; val context = LocalContext.current; val scope = rememberCoroutineScope(); var notifGranted by remember { mutableStateOf(NotificationHelper.hasNotificationPermission(context)) }; val notifLauncher = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { granted -> notifGranted = granted || NotificationHelper.hasNotificationPermission(context) }; val lifecycleOwner = LocalLifecycleOwner.current; androidx.compose.runtime.DisposableEffect(lifecycleOwner) { val observer = LifecycleEventObserver { _, event -> if (event == Lifecycle.Event.ON_RESUME) { notifGranted = NotificationHelper.hasNotificationPermission(context) } }; lifecycleOwner.lifecycle.addObserver(observer); onDispose { lifecycleOwner.lifecycle.removeObserver(observer) } }; val showDevDiag = store.resolvedUIMode.categories["devDiag"] == true; val showDevicesNet = store.resolvedUIMode.categories["devicesNet"] == true; if (store.isConnected) { UIModeSettingsSection(store = store) }; SectionHeader(store.t("appearance"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) { Unit;
            val themes = listOf("system" to store.t("followSystem"), "light" to store.t("themeLight"), "dark" to store.t("themeDark"))
            SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) { themes.forEachIndexed { idx, (key, lbl) -> SegmentedButton(selected = store.themePref == key, onClick = { store.updateThemePref(key) }, shape = SegmentedButtonDefaults.itemShape(idx, themes.size), label = { Text(lbl, fontSize = PebbleFont.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis) }) } }
            CardDivider()
            val langs = listOf(
                "system" to store.t("followSystem"),
                "zh-CN" to "简体中文", // i18n:allow-cjk
                "en" to "English",
            )
            Text(store.t("language"), color = p.text2, fontSize = PebbleFont.secondary)
            SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) { langs.forEachIndexed { idx, (key, lbl) -> SegmentedButton(selected = store.langPref == key, onClick = { store.updateLangPref(key) }, shape = SegmentedButtonDefaults.itemShape(idx, langs.size), label = { Text(lbl, fontSize = PebbleFont.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis) }) } }
            if (store.isConnected) { CardDivider(); val runningMode = if (store.settings?.defaultRunningSendMode == "queue") "queue" else "steer"; val sendModes = listOf("steer" to store.t("runningSendModeSteer"), "queue" to store.t("runningSendModeQueue")); Text(store.t("runningSendModeLabel"), color = p.text2, fontSize = PebbleFont.secondary); SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) { sendModes.forEachIndexed { idx, (key, lbl) -> SegmentedButton(selected = runningMode == key, onClick = { if (runningMode != key) { scope.launch { runCatching { store.setDefaultRunningSendMode(key) } } } }, shape = SegmentedButtonDefaults.itemShape(idx, sendModes.size), label = { Text(lbl, fontSize = PebbleFont.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis) }) } }; Text(text = store.t(if (runningMode == "queue") "runningSendModeQueueDesc" else "runningSendModeSteerDesc"), color = p.mute, fontSize = PebbleFont.caption); if (showDevDiag) { CardDivider(); val strictIso = store.settings?.strictHarnessIsolation ?: true; Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) { Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) { Text(text = store.t("strictHarnessIsolationLabel"), color = p.text, fontSize = PebbleFont.body); Text(text = store.t("strictHarnessIsolationSub"), color = p.mute, fontSize = PebbleFont.caption) }; PebbleSwitch(checked = strictIso, onCheckedChange = { next -> scope.launch { runCatching { store.setStrictHarnessIsolation(next) } } }) } } }
        }
    }
    if (store.isConnected) { PrimaryBotAndTrashSections(store) }; SectionHeader(store.t("pushSection"))
    SectionCard { Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) { Unit; Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) { Text(store.t("pushSystemPerm"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f)); PebbleSwitch(checked = notifGranted, onCheckedChange = { next -> if (next && Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) { notifLauncher.launch(Manifest.permission.POST_NOTIFICATIONS) } else { runCatching { context.startActivity(Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS) .putExtra(Settings.EXTRA_APP_PACKAGE, context.packageName)) } } }) }; CardDivider(); Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) { Text(store.t("pushAndroidChannel"), color = p.text2, fontSize = PebbleFont.secondary, modifier = Modifier.weight(1f)); Text(text = if (notifGranted) store.t("pushEnabled") else store.t("pushDisabled"), color = if (notifGranted) p.sageInk else p.mute, fontSize = PebbleFont.secondary) } } }
    if (store.isConnected && store.supports("update.check")) {
        LaunchedEffect(Unit) { if (store.updateStatus == null) { store.refreshUpdateStatus() } }; val st = store.updateStatus; val isApplying = st?.isApplying == true; val checking = store.updateChecking || st?.state == "checking"; val hasUpdate = store.effectiveHasUpdate; val canSelfUpdate = store.supports("update.apply") && (st?.selfUpdateSupported == true); val latest = st?.latest; val checkedText = formatCheckedAt(st?.checkedAt); val autoCheck = st?.config?.autoCheck ?: true; val autoFollowPeers = st?.config?.autoFollowPeers ?: true; val interval = st?.config?.interval ?: "6h"; val channel = st?.config?.channel ?: "stable"; var notesExpanded by remember { mutableStateOf(false) }; var intervalMenuOpen by remember { mutableStateOf(false) }; SectionHeader(store.t("updateSection"))
        SectionCard {
            Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) { Unit;
                Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) { Unit;
                    Box(modifier = Modifier.weight(1f)) { Unit;
                        when {
                            isApplying -> { Column(verticalArrangement = Arrangement.spacedBy(4.dp)) { Text(text = updateApplyingText(store, st), color = p.text, fontSize = PebbleFont.secondary); val pending = st.drain?.pendingInputs ?: 0; if ((st.state == "draining" || st.state == "waiting_idle") && pending > 0) { Text(text = store.t("updateDrainingPendingInputs", mapOf("count" to pending)), color = p.text2, fontSize = PebbleFont.caption) } } }; hasUpdate && latest != null -> { val verLabel = latest.tag.ifBlank { "v${latest.version}" }; TagPill(text = store.t("updateAvailableTag", mapOf("version" to verLabel)), bg = p.sage, fg = p.sageInk) }
                            st?.state == "error" -> { Text(text = updateErrorText(store, st), color = p.danger, fontSize = PebbleFont.secondary) }
                            else -> { Text(text = if (checkedText.isEmpty()) store.t("updateNeverChecked") else store.t("updateUpToDate"), color = p.text2, fontSize = PebbleFont.secondary) }
                        }
                    }
                    when {
                        isApplying -> { Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) { CircularProgressIndicator(modifier = Modifier.size(18.dp), strokeWidth = 2.dp, color = p.accent); if (st.state != "restarting") { TextButton(onClick = { scope.launch { store.cancelUpdate() } }, contentPadding = PaddingValues(horizontal = 8.dp)) { Text(text = store.t("updateCancelBtn"), color = p.text2, fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold) } } } }
                        checking -> { CircularProgressIndicator(modifier = Modifier.size(18.dp), strokeWidth = 2.dp, color = p.accent) }
                        else -> { TextButton(onClick = { scope.launch { store.checkForUpdates() } }, contentPadding = PaddingValues(horizontal = 8.dp)) { Text(text = store.t("updateCheckBtn"), color = p.accent, fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold) } }
                    }
                }
                if (!isApplying && hasUpdate && canSelfUpdate) { Button(onClick = { scope.launch { store.applyUpdate() } }, colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent), shape = PebbleDimens.rowShape, modifier = Modifier.fillMaxWidth()) { Text(text = store.t("updateApplyBtn"), fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold) } }
                if (hasUpdate && latest != null && latest.url.isNotBlank()) {
                    CardDivider()
                    Row(
                        modifier = Modifier.fillMaxWidth().clip(PebbleDimens.rowShape)
                            .clickable { ai.pebble.android.data.openExternalHttpUrl(context, latest.url) }
                            .padding(vertical = 6.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) { Text(store.t("updateViewRelease"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f)); Icon(painterResource(PebbleIcons.ArrowOutward), contentDescription = null, tint = p.mute, modifier = Modifier.size(16.dp)) }
                }
                val notes = latest?.notes.orEmpty().trim()
                if (hasUpdate && notes.isNotEmpty()) {
                    CardDivider()
                    Row(
                        modifier = Modifier.fillMaxWidth().clip(PebbleDimens.rowShape)
                            .clickable { notesExpanded = !notesExpanded }
                            .padding(vertical = 4.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) { Text(text = store.t("updateReleaseNotes"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f)); Icon(painter = painterResource(if (notesExpanded) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore), contentDescription = null, tint = p.mute, modifier = Modifier.size(18.dp)) }
                    if (notesExpanded) { Text(text = notes, color = p.text2, fontSize = PebbleFont.caption, fontFamily = MonoFont, modifier = Modifier .fillMaxWidth() .clip(PebbleDimens.rowShape) .background(p.s1) .padding(10.dp)) }
                }
            }
        }
        if (checkedText.isNotEmpty()) { SectionFooter(store.t("updateLastChecked", mapOf("time" to checkedText))) }
        if (st != null) {
            SectionCard {
                Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) { Unit;
                    Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) { Text(store.t("updateAutoCheck"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f)); PebbleSwitch(checked = autoCheck, onCheckedChange = { next -> scope.launch { store.saveUpdateConfig(autoCheck = next) } }) }
                    if (showDevicesNet || showDevDiag) {
                        CardDivider()
                        Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) { Text(store.t("updateAutoFollowPeers"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f)); PebbleSwitch(checked = autoFollowPeers, onCheckedChange = { next -> scope.launch { store.saveUpdateConfig(autoFollowPeers = next) } }) }
                    }
                    if (autoCheck) {
                        CardDivider()
                        Box(modifier = Modifier.fillMaxWidth()) { Unit;
                            Row(
                                modifier = Modifier.fillMaxWidth().clip(PebbleDimens.rowShape)
                                    .clickable { intervalMenuOpen = true }
                                    .padding(vertical = 6.dp),
                                verticalAlignment = Alignment.CenterVertically,
                            ) { Text(store.t("updateInterval"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f)); Text(store.t("updateInterval_$interval"), color = p.text2, fontSize = PebbleFont.secondary); Icon(painterResource(PebbleIcons.ExpandMore), contentDescription = null, tint = p.mute, modifier = Modifier.size(18.dp)) }
                            DropdownMenu(expanded = intervalMenuOpen, onDismissRequest = { intervalMenuOpen = false }, containerColor = p.card) { listOf("30m", "1h", "6h", "24h").forEach { iv -> DropdownMenuItem(text = { Text(store.t("updateInterval_$iv"), color = p.text, fontSize = PebbleFont.body) }, onClick = { intervalMenuOpen = false; scope.launch { store.saveUpdateConfig(interval = iv) } }) } }
                        }
                    }
                    if (showDevDiag) {
                        CardDivider(); val channels = listOf("stable" to store.t("updateChannel_stable"), "prerelease" to store.t("updateChannel_prerelease")); Text(store.t("updateChannel"), color = p.text2, fontSize = PebbleFont.secondary)
                        SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) { channels.forEachIndexed { idx, (key, lbl) -> SegmentedButton(selected = channel == key, onClick = { scope.launch { store.saveUpdateConfig(channel = key) } }, shape = SegmentedButtonDefaults.itemShape(idx, channels.size), label = { Text(lbl, fontSize = PebbleFont.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis) }) } }
                    }
                }
            }
        }
    }
    if (!store.isConnected || (showDevDiag && store.supports("debug.logs"))) {
        val canSyncDebugLogs = store.isConnected && store.supports("debug.logs")
        var showDebugLogs by remember { mutableStateOf(false) }; var diagUploading by remember { mutableStateOf(false) }; var diagNotice by remember { mutableStateOf("") }; SectionHeader(store.t("debugLogsSection"))
        SectionCard {
            Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) { Unit;
                @OptIn(ExperimentalLayoutApi::class) FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Button(onClick = { showDebugLogs = true }, colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent)) { Text(store.t("debugLogsOpenBtn"), fontSize = PebbleFont.secondary) }
                    OutlinedButton(onClick = { scope.launch { diagUploading = true; diagNotice = ""; val n = ClientDiagnosticsLogger.flushNow(includeRecentIfEmpty = true); diagNotice = store.t("debugLogsUploaded", mapOf("n" to n)); diagUploading = false } }, enabled = canSyncDebugLogs && !diagUploading) { Text(store.t("debugLogsUploadBtn"), fontSize = PebbleFont.secondary) }
                }
                if (diagNotice.isNotEmpty()) { Text(diagNotice, color = p.text2, fontSize = PebbleFont.caption) }
            }
        }
        SectionFooter(store.t("debugLogsDesc")); if (showDebugLogs) { DiagnosticsLogsSheet(store = store, onDismiss = { showDebugLogs = false }) }
    }
    SectionHeader(store.t("aboutSection"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) { Unit;
            val gitCommitSha = remember(context) { runCatching { context.assets.open("pebble-git-commit.txt").bufferedReader().use { it.readText().trim() } }.getOrDefault("") }; val appMeta = buildList { add(BuildConfig.VERSION_CODE.toString()); val sha = gitCommitSha.take(8); if (sha.isNotEmpty() && sha != "unknown") add(sha) }.joinToString(" · "); val appVerDisplay = if (appMeta.isNotEmpty()) "${BuildConfig.VERSION_NAME} ($appMeta)" else BuildConfig.VERSION_NAME; val serverVer = store.serverInfo?.version?.trim().orEmpty(); val serverSha = store.serverInfo?.commit?.trim().orEmpty().takeIf { it.isNotEmpty() && it != "unknown" }?.take(8)
            val serverVerDisplay = when {
                serverVer.isEmpty() -> "—"
                !serverSha.isNullOrEmpty() -> "$serverVer ($serverSha)"
                else -> serverVer
            }
            Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) { Text(store.t("appVersionLbl"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f)); Text(appVerDisplay, color = p.text2, fontSize = PebbleFont.secondary, fontFamily = MonoFont) }
            CardDivider()
            Row(
                modifier = Modifier.fillMaxWidth().clip(PebbleDimens.rowShape)
                    .clickable {
                        ai.pebble.android.data.openExternalHttpUrl(context, "https://github.com/jarvisluk/Pebble-Bot/releases/latest")
                    }
                    .padding(vertical = 6.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) { Text(store.t("clientUpdateDownloadBtn"), color = p.accent, fontSize = PebbleFont.body, modifier = Modifier.weight(1f)); Icon(painterResource(PebbleIcons.ArrowOutward), contentDescription = null, tint = p.mute, modifier = Modifier.size(16.dp)) }
            CardDivider()
            Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) { Text(store.t("serverVersionLbl"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f)); Text(serverVerDisplay, color = p.text2, fontSize = PebbleFont.secondary, fontFamily = MonoFont) }
            CardDivider()
            Row(
                modifier = Modifier.fillMaxWidth().clip(PebbleDimens.rowShape)
                    .clickable {
                        ai.pebble.android.data.openExternalHttpUrl(context, "https://github.com/jarvisluk/Pebble-Bot")
                    }
                    .padding(vertical = 6.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) { Text(store.t("openSourceLinkBtn"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f)); Icon(painterResource(PebbleIcons.ArrowOutward), contentDescription = null, tint = p.mute, modifier = Modifier.size(16.dp)) }
        }
    }
    SectionFooter(store.t("openSourceDesc"))
}

private val CHAT_DETAIL_LEVEL_SPECS = listOf(
    Triple("minimal", "chatDetailMinimal", "chatDetailMinimalDesc"),
    Triple("compact", "chatDetailCompact", "chatDetailCompactDesc"),
    Triple("standard", "chatDetailStandard", "chatDetailStandardDesc"),
    Triple("detailed", "chatDetailDetailed", "chatDetailDetailedDesc"),
)

private val CHAT_DETAIL_FLAG_SPECS = listOf(
    Triple("tools", "chatDetailFlagTools", "chatDetailFlagToolsDesc"),
    Triple("thinking", "chatDetailFlagThinking", "chatDetailFlagThinkingDesc"),
    Triple("subagents", "chatDetailFlagSubagents", "chatDetailFlagSubagentsDesc"),
    Triple("usageMetrics", "chatDetailFlagUsageMetrics", "chatDetailFlagUsageMetricsDesc"),
    Triple("contextCache", "chatDetailFlagContextCache", "chatDetailFlagContextCacheDesc"),
    Triple("devChips", "chatDetailFlagDevChips", "chatDetailFlagDevChipsDesc"),
)

@Composable
private fun UIModeSettingsSection(store: PebbleStore) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val resolved = store.resolvedUIMode
    val cfg = store.settings?.uiMode
    val selfHostId = store.effectiveSelfHostId.trim()
    val isMultiNode = store.nodes.size > 1 ||
        (store.clusterStatus?.hosts?.size ?: 0) > 1 ||
        (store.settings?.mesh?.connectedPeers?.isNotEmpty() == true)
    val overridesMap = cfg?.nodeOverrides.orEmpty()
    val overrideCount = overridesMap.size
    val overrideNames = remember(overridesMap, store.nodes, store.clusterStatus) {
        overridesMap.keys.joinToString(", ") { hid ->
            store.nodes.firstOrNull { it.id == hid }?.name?.takeIf { it.isNotBlank() }
                ?: store.clusterStatus?.hosts.orEmpty().firstOrNull { it.hostId == hid }?.name?.takeIf { it.isNotBlank() }
                ?: hid
        }
    }
    var advancedExpanded by remember { mutableStateOf(false) }
    var showSyncConfirm by remember { mutableStateOf(false) }
    var saving by remember { mutableStateOf(false) }
    val activeIdx = CHAT_DETAIL_LEVEL_SPECS.indexOfFirst { it.first == resolved.chatDetail }.coerceAtLeast(0)
    val activeLevel = CHAT_DETAIL_LEVEL_SPECS[activeIdx]

    fun persist(next: UIModeConfig, toastKey: String? = null) {
        if (saving) return
        saving = true
        scope.launch {
            runCatching { store.saveUIMode(next) }
                .onSuccess {
                    if (!toastKey.isNullOrEmpty()) {
                        Toast.makeText(context, store.t(toastKey), Toast.LENGTH_SHORT).show()
                    }
                }
            saving = false
        }
    }

    fun applyChatDetail(level: String) {
        if (resolved.isOverridden && selfHostId.isNotEmpty()) {
            val nextOverrides = overridesMap.toMutableMap()
            val curOv = nextOverrides[selfHostId] ?: UIModeNodeOverride(mode = resolved.mode, categories = resolved.categories)
            nextOverrides[selfHostId] = curOv.copy(
                chatDetail = level,
                chatFlags = emptyMap(),
                updatedAt = Instant.now().toString(),
            )
            persist((cfg ?: UIModeConfig()).copy(nodeOverrides = nextOverrides, explicitlyChosen = true, legacyAutoDetected = false))
        } else {
            persist(
                (cfg ?: UIModeConfig()).copy(
                    mode = cfg?.mode ?: resolved.mode,
                    chatDetail = level,
                    chatFlags = emptyMap(),
                    explicitlyChosen = true,
                    legacyAutoDetected = false,
                ),
            )
        }
    }

    fun toggleChatFlag(flagKey: String, enabled: Boolean) {
        val nextFlags = CHAT_DETAIL_FLAG_SPECS.associate { (key, _, _) ->
            key to (if (key == flagKey) enabled else resolved.chatFlag(key))
        }
        if (resolved.isOverridden && selfHostId.isNotEmpty()) {
            val nextOverrides = overridesMap.toMutableMap()
            val curOv = nextOverrides[selfHostId] ?: UIModeNodeOverride(mode = resolved.mode, categories = resolved.categories)
            nextOverrides[selfHostId] = curOv.copy(
                chatDetail = resolved.chatDetail,
                chatFlags = nextFlags,
                updatedAt = Instant.now().toString(),
            )
            persist((cfg ?: UIModeConfig()).copy(nodeOverrides = nextOverrides, explicitlyChosen = true, legacyAutoDetected = false))
        } else {
            persist(
                (cfg ?: UIModeConfig()).copy(
                    mode = cfg?.mode ?: resolved.mode,
                    chatDetail = resolved.chatDetail,
                    chatFlags = nextFlags,
                    explicitlyChosen = true,
                    legacyAutoDetected = false,
                ),
            )
        }
    }

    fun toggleDeveloperSettings(enabled: Boolean) {
        val targetMode = if (enabled) "developer" else "focus"
        val toastKey = if (enabled) "uiModeSwitchedDevToast" else "uiModeSwitchedFocusToast"
        if (resolved.isOverridden && selfHostId.isNotEmpty()) {
            val nextOverrides = overridesMap.toMutableMap()
            val curOv = nextOverrides[selfHostId] ?: UIModeNodeOverride(chatDetail = resolved.chatDetail)
            nextOverrides[selfHostId] = curOv.copy(
                mode = targetMode,
                categories = emptyMap(),
                updatedAt = Instant.now().toString(),
            )
            persist((cfg ?: UIModeConfig()).copy(nodeOverrides = nextOverrides, explicitlyChosen = true, legacyAutoDetected = false), toastKey)
        } else {
            persist(
                (cfg ?: UIModeConfig()).copy(
                    mode = targetMode,
                    chatDetail = cfg?.chatDetail ?: resolved.chatDetail,
                    categories = emptyMap(),
                    explicitlyChosen = true,
                    legacyAutoDetected = false,
                ),
                toastKey,
            )
        }
    }

    fun toggleLocalOverride(enabled: Boolean) {
        if (selfHostId.isEmpty()) return
        val nextOverrides = overridesMap.toMutableMap()
        if (enabled) {
            nextOverrides[selfHostId] = UIModeNodeOverride(
                mode = resolved.mode,
                chatDetail = resolved.chatDetail,
                chatFlags = if (resolved.chatCustom) resolved.chatFlags else emptyMap(),
                categories = resolved.categories,
                updatedAt = Instant.now().toString(),
            )
        } else {
            nextOverrides.remove(selfHostId)
        }
        val nextCfg = (cfg ?: UIModeConfig()).copy(
            nodeOverrides = nextOverrides.ifEmpty { null },
            explicitlyChosen = true,
        )
        persist(nextCfg)
    }

    fun syncAllDevices() {
        val nextCfg = (cfg ?: UIModeConfig()).copy(
            mode = resolved.mode,
            chatDetail = resolved.chatDetail,
            chatFlags = if (resolved.chatCustom) resolved.chatFlags else emptyMap(),
            categories = resolved.categories,
            nodeOverrides = null,
            explicitlyChosen = true,
            legacyAutoDetected = false,
        )
        persist(nextCfg, "uiModeSyncAllDoneToast")
    }

    if (showSyncConfirm) {
        AlertDialog(
            onDismissRequest = { showSyncConfirm = false },
            containerColor = p.card,
            title = {
                Text(
                    text = store.t("uiModeSyncAllConfirmTitle"),
                    color = p.text,
                    fontSize = PebbleFont.title,
                    fontWeight = FontWeight.Bold,
                )
            },
            text = {
                Text(
                    text = store.t(
                        "uiModeSyncAllConfirmMsg",
                        mapOf("count" to overrideCount, "nodes" to overrideNames),
                    ),
                    color = p.text2,
                    fontSize = PebbleFont.body,
                )
            },
            confirmButton = {
                Button(
                    onClick = {
                        showSyncConfirm = false
                        syncAllDevices()
                    },
                    colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                ) {
                    Text(
                        text = store.t("uiModeSyncAllConfirmBtn"),
                        fontSize = PebbleFont.body,
                        fontWeight = FontWeight.SemiBold,
                    )
                }
            },
            dismissButton = {
                TextButton(onClick = { showSyncConfirm = false }) {
                    Text(
                        text = store.t("cancel"),
                        color = p.text2,
                        fontSize = PebbleFont.body,
                    )
                }
            },
        )
    }

    SectionHeader(store.t("chatDetailSection"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.Top,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Text(store.t("chatDetailSection"), color = p.text, fontSize = PebbleFont.body)
                    Text(store.t("chatDetailSubtitle"), color = p.mute, fontSize = PebbleFont.caption)
                }
                if (resolved.chatCustom) {
                    TagPill(text = store.t("chatDetailCustomTag"), bg = p.sage, fg = p.sageInk)
                }
            }
            Slider(
                value = activeIdx.toFloat(),
                onValueChange = { raw ->
                    val idx = raw.roundToInt().coerceIn(0, CHAT_DETAIL_LEVEL_SPECS.lastIndex)
                    val target = CHAT_DETAIL_LEVEL_SPECS[idx].first
                    if (target != resolved.chatDetail || resolved.chatCustom) {
                        applyChatDetail(target)
                    }
                },
                valueRange = 0f..CHAT_DETAIL_LEVEL_SPECS.lastIndex.toFloat(),
                steps = CHAT_DETAIL_LEVEL_SPECS.size - 2,
                enabled = !saving,
                colors = SliderDefaults.colors(
                    thumbColor = p.accent,
                    activeTrackColor = p.accent,
                ),
                modifier = Modifier.fillMaxWidth(),
            )
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.SpaceBetween,
            ) {
                CHAT_DETAIL_LEVEL_SPECS.forEachIndexed { idx, (key, titleKey, _) ->
                    Text(
                        text = store.t(titleKey),
                        color = if (idx == activeIdx) p.text else p.mute,
                        fontSize = PebbleFont.caption,
                        fontWeight = if (idx == activeIdx) FontWeight.SemiBold else FontWeight.Normal,
                        modifier = Modifier
                            .clip(PebbleDimens.rowShape)
                            .clickable(enabled = !saving) { applyChatDetail(key) }
                            .padding(horizontal = 4.dp, vertical = 2.dp),
                    )
                }
            }
            Text(
                text = "${store.t(activeLevel.second)}: ${store.t(activeLevel.third)}",
                color = p.text2,
                fontSize = PebbleFont.caption,
            )
            CardDivider()
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .heightIn(min = 48.dp)
                    .clip(PebbleDimens.rowShape)
                    .clickable { advancedExpanded = !advancedExpanded }
                    .padding(vertical = 4.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(
                    text = store.t("chatDetailAdvancedToggle"),
                    color = p.text,
                    fontSize = PebbleFont.body,
                    modifier = Modifier.weight(1f),
                )
                Text(
                    text = store.t(if (advancedExpanded) "uiModeHideCustom" else "uiModeShowCustom"),
                    color = p.accent,
                    fontSize = PebbleFont.secondary,
                    fontWeight = FontWeight.Medium,
                )
                Icon(
                    painter = painterResource(if (advancedExpanded) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore),
                    contentDescription = store.t(if (advancedExpanded) "uiModeHideCustom" else "uiModeShowCustom"),
                    tint = p.accent,
                    modifier = Modifier.size(18.dp),
                )
            }
            if (advancedExpanded) {
                Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    CHAT_DETAIL_FLAG_SPECS.forEachIndexed { idx, (flagKey, titleKey, descKey) ->
                        if (idx > 0) CardDivider()
                        val checked = resolved.chatFlag(flagKey)
                        Row(
                            modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(12.dp),
                        ) {
                            Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                Text(store.t(titleKey), color = p.text, fontSize = PebbleFont.body)
                                Text(store.t(descKey), color = p.mute, fontSize = PebbleFont.caption)
                            }
                            PebbleSwitch(
                                checked = checked,
                                enabled = !saving,
                                onCheckedChange = { toggleChatFlag(flagKey, it) },
                            )
                        }
                    }
                }
            }
        }
    }

    SectionHeader(store.t("settingsExposureSection"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Row(
                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Text(store.t("settingsShowDevLabel"), color = p.text, fontSize = PebbleFont.body)
                    Text(store.t("settingsShowDevDesc"), color = p.mute, fontSize = PebbleFont.caption)
                }
                PebbleSwitch(
                    checked = resolved.showDeveloperSettings,
                    enabled = !saving,
                    onCheckedChange = { toggleDeveloperSettings(it) },
                )
            }
            if (resolved.legacyAutoDetected) {
                Text(
                    text = store.t("uiModeLegacyHint"),
                    color = p.sageInk,
                    fontSize = PebbleFont.caption,
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(PebbleDimens.rowShape)
                        .background(p.sage)
                        .padding(horizontal = 10.dp, vertical = 8.dp),
                )
            }
            if (isMultiNode && selfHostId.isNotEmpty()) {
                CardDivider()
                Row(
                    modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Text(store.t("uiModeLocalOverrideLabel"), color = p.text, fontSize = PebbleFont.body)
                        Text(store.t("uiModeLocalOverrideDesc"), color = p.mute, fontSize = PebbleFont.caption)
                    }
                    PebbleSwitch(
                        checked = resolved.isOverridden,
                        enabled = !saving,
                        onCheckedChange = { toggleLocalOverride(it) },
                    )
                }
                CardDivider()
                Row(
                    modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Text(store.t("uiModeSyncAllLabel"), color = p.text, fontSize = PebbleFont.body)
                        Text(store.t("uiModeSyncAllDesc"), color = p.mute, fontSize = PebbleFont.caption)
                        if (overrideCount > 0) {
                            Text(
                                text = store.t("uiModeSyncAllOverridesCount", mapOf("count" to overrideCount)),
                                color = p.sageInk,
                                fontSize = PebbleFont.caption,
                            )
                        }
                    }
                    OutlinedButton(
                        enabled = !saving,
                        onClick = {
                            if (overrideCount > 0) {
                                showSyncConfirm = true
                            } else {
                                syncAllDevices()
                            }
                        },
                    ) {
                        Text(store.t("uiModeSyncAllBtn"), fontSize = PebbleFont.secondary)
                    }
                }
            }
        }
    }
}
private fun updateApplyingText(store: PebbleStore, st: UpdateStatus): String {
    val ver = when {
        !st.targetVersion.isNullOrBlank() -> "v${st.targetVersion}"
        st.latest != null -> st.latest.tag.ifBlank { "v${st.latest.version}" }
        else -> ""
    }
    return when (st.state) {
        "downloading" -> { val peer = st.sourcePeer?.trim().orEmpty(); if (peer.isNotEmpty()) { store.t("updateDownloadingFromPeer", mapOf("version" to ver, "peer" to peer, "progress" to st.progress)) } else { store.t("updateDownloading", mapOf("version" to ver, "progress" to st.progress)) } }; "verifying" -> store.t("updateVerifying", mapOf("version" to ver)); "waiting_idle" -> { val sec = maxOf(st.drain?.idleSeconds ?: 0, 1); val active = maxOf(st.drain?.total ?: 0, 0); if (active > 0) { store.t("updateWaitingIdleBusy", mapOf("count" to active, "seconds" to sec)) } else { store.t("updateWaitingIdle", mapOf("seconds" to sec)) } }; "draining" -> store.t("updateDraining", mapOf("count" to maxOf(st.drain?.total ?: 0, 0)))
        "restarting" -> store.t("updateRestarting")
        else -> ""
    }
}
private fun updateErrorText(store: PebbleStore, st: UpdateStatus?): String = when (st?.errorCode) {
    "rate_limited" -> store.t("updateErrRateLimited"); "network_error" -> store.t("updateErrNetwork"); "self_update_unsupported" -> store.t("updateErrUnsupported"); "not_writable" -> store.t("updateErrNotWritable"); "asset_not_found" -> store.t("updateErrAssetNotFound"); "bundle_incompatible" -> store.t("updateErrBundleIncompatible"); "peer_unavailable" -> store.t("updateErrPeerUnavailable"); "checksum_mismatch" -> store.t("updateErrChecksum"); "verify_failed" -> store.t("updateErrVerify"); "drain_timeout" -> store.t("updateErrDrainTimeout"); "apply_failed" -> store.t("updateErrApply"); "local_update_forbidden" -> store.t("updateErrLocalForbidden")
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
