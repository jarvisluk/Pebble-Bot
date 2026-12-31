package ai.pebble.android.ui.settings
import android.Manifest; import android.content.Intent; import android.os.Build; import android.provider.Settings; import android.widget.Toast; import androidx.activity.compose.rememberLauncherForActivityResult; import androidx.activity.result.contract.ActivityResultContracts; import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement; import androidx.compose.foundation.layout.Box; import androidx.compose.foundation.layout.Column; import androidx.compose.foundation.layout.Row; import androidx.compose.foundation.layout.fillMaxWidth; import androidx.compose.foundation.layout.heightIn; import androidx.compose.foundation.layout.padding; import androidx.compose.foundation.layout.size; import androidx.compose.material3.AlertDialog; import androidx.compose.material3.Button; import androidx.compose.material3.ButtonDefaults; import androidx.compose.material3.DropdownMenu; import androidx.compose.material3.DropdownMenuItem; import androidx.compose.material3.Icon; import androidx.compose.material3.OutlinedButton; import androidx.compose.material3.SegmentedButton; import androidx.compose.material3.SegmentedButtonDefaults; import androidx.compose.material3.SingleChoiceSegmentedButtonRow; import androidx.compose.material3.Slider; import androidx.compose.material3.SliderDefaults; import androidx.compose.material3.Text; import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable; import androidx.compose.runtime.DisposableEffect; import androidx.compose.runtime.LaunchedEffect; import androidx.compose.runtime.getValue; import androidx.compose.runtime.mutableFloatStateOf; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.remember; import androidx.compose.runtime.rememberCoroutineScope; import androidx.compose.runtime.setValue; import androidx.compose.ui.Alignment; import androidx.compose.ui.Modifier; import androidx.compose.ui.draw.clip; import androidx.compose.ui.platform.LocalContext; import androidx.compose.ui.res.painterResource; import androidx.compose.ui.text.font.FontWeight; import androidx.compose.ui.text.style.TextOverflow; import androidx.compose.ui.unit.dp; import androidx.lifecycle.Lifecycle; import androidx.lifecycle.LifecycleEventObserver; import androidx.lifecycle.compose.LocalLifecycleOwner; import ai.pebble.android.data.COMMON_IANA_TIMEZONES; import ai.pebble.android.data.PebbleStore; import ai.pebble.android.data.UIModeConfig; import ai.pebble.android.data.UIModeNodeOverride; import ai.pebble.android.data.errText; import ai.pebble.android.notify.NotificationHelper; import ai.pebble.android.ui.theme.CardDivider; import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont; import ai.pebble.android.ui.theme.PebbleDimens; import ai.pebble.android.ui.theme.PebbleFont; import ai.pebble.android.ui.theme.PebbleIcons; import ai.pebble.android.ui.theme.PebbleSwitch; import ai.pebble.android.ui.theme.SectionCard; import ai.pebble.android.ui.theme.SectionHeader; import ai.pebble.android.ui.theme.TagPill; import kotlinx.coroutines.launch; import kotlinx.serialization.Serializable; import java.time.Instant; import kotlin.math.roundToInt

@Serializable
data class PushCategoriesDto(
    val bot: Boolean = true,
    val approvalsAndTakeover: Boolean = true,
    val projectSync: Boolean = true,
    val quota: Boolean = true,
    val systemAndMesh: Boolean = true,
)

private suspend fun PebbleStore.loadPushCategories(): PushCategoriesDto =
    api.call("/api/push/categories")

private suspend fun PebbleStore.savePushCategories(cats: PushCategoriesDto): PushCategoriesDto =
    api.call(
        "/api/push/categories",
        method = "PUT",
        body = mapOf(
            "bot" to cats.bot,
            "approvalsAndTakeover" to cats.approvalsAndTakeover,
            "projectSync" to cats.projectSync,
            "quota" to cats.quota,
            "systemAndMesh" to cats.systemAndMesh,
        ),
    )

@Composable
fun GeneralSettingsTab(store: PebbleStore, router: ai.pebble.android.ui.nav.PebbleRouter? = null) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var notifGranted by remember { mutableStateOf(NotificationHelper.hasNotificationPermission(context)) }
    var pushCats by remember { mutableStateOf(PushCategoriesDto()) }
    var pushCatsLoaded by remember { mutableStateOf(false) }
    var pushCatsSaving by remember { mutableStateOf(false) }
    val notifLauncher = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
        notifGranted = granted || NotificationHelper.hasNotificationPermission(context)
    }
    LaunchedEffect(store.isConnected) {
        if (!store.isConnected) {
            pushCatsLoaded = false
            return@LaunchedEffect
        }
        runCatching { store.loadPushCategories() }
            .onSuccess {
                pushCats = it
                pushCatsLoaded = true
            }
            .onFailure {
                pushCatsLoaded = false
            }
    }
    fun savePushCategories(next: PushCategoriesDto) {
        val prev = pushCats
        pushCats = next
        pushCatsSaving = true
        scope.launch {
            runCatching { store.savePushCategories(next) }
                .onSuccess { saved ->
                    pushCats = saved
                    Toast.makeText(context, store.t("pushCategoriesSaved"), Toast.LENGTH_SHORT).show()
                }
                .onFailure {
                    pushCats = prev
                    Toast.makeText(context, store.t("pushCategoriesSaveFailed"), Toast.LENGTH_SHORT).show()
                }
            pushCatsSaving = false
        }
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

    SectionHeader(store.t("pushSection"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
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
            if (store.isConnected && pushCatsLoaded) {
                CardDivider()
                Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Text(
                        text = store.t("pushCategoriesTitle"),
                        color = p.text2,
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.SemiBold,
                    )
                    Text(
                        text = store.t("pushCategoriesHint"),
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                    )
                }
                val categoryRows = listOf(
                    Triple("pushCatBot", pushCats.bot) { v: Boolean -> pushCats.copy(bot = v) },
                    Triple("pushCatApprovals", pushCats.approvalsAndTakeover) { v: Boolean -> pushCats.copy(approvalsAndTakeover = v) },
                    Triple("pushCatProjectSync", pushCats.projectSync) { v: Boolean -> pushCats.copy(projectSync = v) },
                    Triple("pushCatQuota", pushCats.quota) { v: Boolean -> pushCats.copy(quota = v) },
                    Triple("pushCatSystem", pushCats.systemAndMesh) { v: Boolean -> pushCats.copy(systemAndMesh = v) },
                )
                categoryRows.forEach { (labelKey, checked, updater) ->
                    Row(
                        modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        Text(
                            text = store.t(labelKey),
                            color = p.text,
                            fontSize = PebbleFont.body,
                            modifier = Modifier.weight(1f),
                        )
                        PebbleSwitch(
                            checked = checked,
                            enabled = !pushCatsSaving,
                            onCheckedChange = { savePushCategories(updater(it)) },
                        )
                    }
                }
            }
        }
    }

    if (store.isConnected) {
        SectionHeader(store.t("conversationSection"))
        SectionCard {
            Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                val runningMode = if (store.settings?.defaultRunningSendMode == "queue") "queue" else "steer"
                val sendModes = listOf("steer" to store.t("runningSendModeSteer"), "queue" to store.t("runningSendModeQueue"))
                Text(store.t("runningSendModeLabel"), color = p.text2, fontSize = PebbleFont.secondary)
                ai.pebble.android.ui.theme.PebbleSegmentedSelector(
                    options = sendModes,
                    selected = runningMode,
                    onSelect = { key ->
                        if (runningMode != key) {
                            scope.launch { runCatching { store.setDefaultRunningSendMode(key) } }
                        }
                    },
                )
                Text(
                    text = store.t(if (runningMode == "queue") "runningSendModeQueueDesc" else "runningSendModeSteerDesc"),
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                )
                CardDivider()
                val predictionsOn = store.settings?.composerPredictionsEnabled ?: true
                Row(
                    modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Text(store.t("composerPredictionsLabel"), color = p.text, fontSize = PebbleFont.body)
                        Text(store.t("composerPredictionsDesc"), color = p.mute, fontSize = PebbleFont.caption)
                    }
                    PebbleSwitch(
                        checked = predictionsOn,
                        onCheckedChange = { next ->
                            scope.launch { runCatching { store.setComposerPredictionsEnabled(next) } }
                        },
                    )
                }
                if (predictionsOn && !ai.pebble.android.data.isBackgroundModelConfigured(store.settings?.backgroundModel)) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Text(
                            text = store.t("composerPredictionBgModelMissing"),
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                            modifier = Modifier.weight(1f),
                        )
                        if (router != null) {
                            OutlinedButton(onClick = {
                                router.modelsSubTab = ModelsSubTab.ROUTING
                                router.requestSelectSettingsTab(SettingsTab.MODELS)
                            }) {
                                Text(store.t("bgModelOpenModelsSettings"), fontSize = PebbleFont.secondary)
                            }
                        }
                    }
                }
                if (store.bots.isNotEmpty()) {
                    CardDivider()
                    PrimaryBotInlineRows(store = store)
                }
                CardDivider()
                DefaultTimezoneInlineRows(store = store)
            }
        }

        UIModeSettingsSection(store = store)
    }
}

@Composable
private fun DefaultTimezoneInlineRows(store: PebbleStore) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var menuOpen by remember { mutableStateOf(false) }
    val currentTz = store.settings?.defaultTimezone?.trim().orEmpty()
    val detectedTz = store.detectedTimezone.trim()
    val options = remember(currentTz, detectedTz) {
        val list = mutableListOf<String>()
        val seen = HashSet<String>()
        for (candidate in listOf(currentTz, detectedTz) + COMMON_IANA_TIMEZONES) {
            val s = candidate.trim()
            if (s.isNotEmpty() && seen.add(s)) list.add(s)
        }
        list
    }
    fun selectTimezone(nextTz: String) {
        if (nextTz == currentTz || store.timezoneSwitching) return
        scope.launch {
            runCatching { store.setDefaultTimezone(nextTz) }
                .onSuccess {
                    Toast.makeText(context, store.t("defaultTimezoneSaved"), Toast.LENGTH_SHORT).show()
                }
                .onFailure { err ->
                    Toast.makeText(context, errText(err, store.t("defaultTimezoneSaveFailed")), Toast.LENGTH_SHORT).show()
                }
        }
    }
    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Text(store.t("defaultTimezoneLabel"), color = p.text2, fontSize = PebbleFont.secondary)
        Box(modifier = Modifier.fillMaxWidth()) {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .heightIn(min = 48.dp)
                    .clip(PebbleDimens.rowShape)
                    .clickable(enabled = !store.timezoneSwitching) { menuOpen = true }
                    .padding(vertical = 8.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(
                    text = currentTz.ifEmpty { store.t("defaultTimezoneFollowNode") },
                    color = p.text,
                    fontSize = PebbleFont.body,
                    fontFamily = if (currentTz.isNotEmpty()) MonoFont else null,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f),
                )
                Icon(
                    painter = painterResource(PebbleIcons.ArrowDropDown),
                    contentDescription = store.t("defaultTimezoneLabel"),
                    tint = p.mute,
                    modifier = Modifier.size(20.dp),
                )
            }
            DropdownMenu(
                expanded = menuOpen,
                onDismissRequest = { menuOpen = false },
                containerColor = p.card,
            ) {
                DropdownMenuItem(
                    text = { Text(store.t("defaultTimezoneFollowNode"), color = p.text, fontSize = PebbleFont.body) },
                    onClick = { menuOpen = false; selectTimezone("") },
                )
                options.forEach { tz ->
                    DropdownMenuItem(
                        text = { Text(tz, color = p.text, fontSize = PebbleFont.body, fontFamily = MonoFont) },
                        onClick = { menuOpen = false; selectTimezone(tz) },
                    )
                }
            }
        }
        Text(
            text = store.t("defaultTimezoneDesc"),
            color = p.mute,
            fontSize = PebbleFont.caption,
        )
        if (detectedTz.isNotEmpty() && detectedTz != currentTz) {
            OutlinedButton(
                onClick = { selectTimezone(detectedTz) },
                enabled = !store.timezoneSwitching,
            ) {
                Text(
                    text = store.t("defaultTimezoneUseDevice", mapOf("tz" to detectedTz)),
                    color = p.text,
                    fontSize = PebbleFont.secondary,
                )
            }
        }
    }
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
    var sliderPosition by remember { mutableFloatStateOf(activeIdx.toFloat()) }
    var isDraggingSlider by remember { mutableStateOf(false) }
    var pendingDetailKey by remember { mutableStateOf<String?>(null) }
    LaunchedEffect(activeIdx, saving) {
        if (!saving) {
            pendingDetailKey = null
        }
        if (!isDraggingSlider && pendingDetailKey == null) {
            sliderPosition = activeIdx.toFloat()
        }
    }
    val pendingIdx = pendingDetailKey?.let { key ->
        CHAT_DETAIL_LEVEL_SPECS.indexOfFirst { it.first == key }.takeIf { it >= 0 }
    }
    val displayIdx = if (isDraggingSlider) {
        sliderPosition.roundToInt().coerceIn(0, CHAT_DETAIL_LEVEL_SPECS.lastIndex)
    } else {
        pendingIdx ?: activeIdx
    }
    val displayLevel = CHAT_DETAIL_LEVEL_SPECS[displayIdx]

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
                value = if (isDraggingSlider) sliderPosition else displayIdx.toFloat(),
                onValueChange = { raw ->
                    isDraggingSlider = true
                    sliderPosition = raw
                },
                onValueChangeFinished = {
                    val idx = sliderPosition.roundToInt().coerceIn(0, CHAT_DETAIL_LEVEL_SPECS.lastIndex)
                    sliderPosition = idx.toFloat()
                    isDraggingSlider = false
                    val target = CHAT_DETAIL_LEVEL_SPECS[idx].first
                    if (target != resolved.chatDetail || resolved.chatCustom) {
                        pendingDetailKey = target
                        applyChatDetail(target)
                    }
                },
                valueRange = 0f..CHAT_DETAIL_LEVEL_SPECS.lastIndex.toFloat(),
                steps = CHAT_DETAIL_LEVEL_SPECS.size - 2,
                enabled = !saving || isDraggingSlider,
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
                        color = if (idx == displayIdx) p.text else p.mute,
                        fontSize = PebbleFont.caption,
                        fontWeight = if (idx == displayIdx) FontWeight.SemiBold else FontWeight.Normal,
                        modifier = Modifier
                            .clip(PebbleDimens.rowShape)
                            .clickable(enabled = !saving) {
                                sliderPosition = idx.toFloat()
                                pendingDetailKey = key
                                applyChatDetail(key)
                            }
                            .padding(horizontal = 4.dp, vertical = 2.dp),
                    )
                }
            }
            Text(
                text = "${store.t(displayLevel.second)}: ${store.t(displayLevel.third)}",
                color = p.text2,
                fontSize = PebbleFont.caption,
                minLines = 2,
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
