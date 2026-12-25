package ai.pebble.android.ui.settings
import android.Manifest; import android.content.Intent; import android.os.Build; import android.provider.Settings; import android.widget.Toast; import androidx.activity.compose.rememberLauncherForActivityResult; import androidx.activity.result.contract.ActivityResultContracts; import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement; import androidx.compose.foundation.layout.Box; import androidx.compose.foundation.layout.Column; import androidx.compose.foundation.layout.ExperimentalLayoutApi; import androidx.compose.foundation.layout.FlowRow; import androidx.compose.foundation.layout.Row; import androidx.compose.foundation.layout.Spacer; import androidx.compose.foundation.layout.fillMaxWidth; import androidx.compose.foundation.layout.heightIn; import androidx.compose.foundation.layout.padding; import androidx.compose.foundation.layout.size; import androidx.compose.foundation.layout.width; import androidx.compose.foundation.shape.CircleShape; import androidx.compose.material3.AlertDialog; import androidx.compose.material3.Button; import androidx.compose.material3.ButtonDefaults; import androidx.compose.material3.CircularProgressIndicator; import androidx.compose.material3.Icon; import androidx.compose.material3.IconButton; import androidx.compose.material3.LinearProgressIndicator; import androidx.compose.material3.OutlinedButton; import androidx.compose.material3.OutlinedTextField; import androidx.compose.material3.SegmentedButton; import androidx.compose.material3.SegmentedButtonDefaults; import androidx.compose.material3.SingleChoiceSegmentedButtonRow; import androidx.compose.material3.Slider; import androidx.compose.material3.SliderDefaults; import androidx.compose.material3.Surface; import androidx.compose.material3.Text; import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable; import androidx.compose.runtime.DisposableEffect; import androidx.compose.runtime.LaunchedEffect; import androidx.compose.runtime.collectAsState; import androidx.compose.runtime.getValue; import androidx.compose.runtime.mutableFloatStateOf; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.remember; import androidx.compose.runtime.rememberCoroutineScope; import androidx.compose.runtime.setValue; import androidx.compose.ui.Alignment; import androidx.compose.ui.Modifier; import androidx.compose.ui.draw.clip; import androidx.compose.ui.platform.LocalContext; import androidx.compose.ui.platform.testTag; import androidx.compose.ui.res.painterResource; import androidx.compose.ui.text.TextStyle; import androidx.compose.ui.text.font.FontWeight; import androidx.compose.ui.text.input.PasswordVisualTransformation; import androidx.compose.ui.text.input.VisualTransformation; import androidx.compose.ui.text.style.TextAlign; import androidx.compose.ui.text.style.TextOverflow; import androidx.compose.ui.unit.dp; import androidx.lifecycle.Lifecycle; import androidx.lifecycle.LifecycleEventObserver; import androidx.lifecycle.compose.LocalLifecycleOwner; import ai.pebble.android.data.PebbleStore; import ai.pebble.android.data.UIModeConfig; import ai.pebble.android.data.UIModeNodeOverride; import ai.pebble.android.data.errText; import ai.pebble.android.notify.NotificationHelper; import ai.pebble.android.ui.theme.CardDivider; import ai.pebble.android.ui.theme.LocalPalette; import ai.pebble.android.ui.theme.MonoFont; import ai.pebble.android.ui.theme.pebbleFieldColors
import ai.pebble.android.voice.DeviceVoiceCapabilities; import ai.pebble.android.voice.VoiceEngineMode; import ai.pebble.android.voice.VoiceLanguage; import ai.pebble.android.voice.VoiceModelAvailability; import ai.pebble.android.voice.VoiceModelCatalog; import ai.pebble.android.voice.VoiceModelDownloadState; import ai.pebble.android.voice.VoiceModelManager; import ai.pebble.android.voice.VoiceSettingsStore; import ai.pebble.android.voice.customVocabularyTerms
import ai.pebble.android.ui.theme.PebbleDimens; import ai.pebble.android.ui.theme.PebbleFont; import ai.pebble.android.ui.theme.PebbleIcons; import ai.pebble.android.ui.theme.PebbleSwitch; import ai.pebble.android.ui.theme.SectionCard; import ai.pebble.android.ui.theme.SectionHeader; import ai.pebble.android.ui.theme.TagPill; import kotlinx.coroutines.launch; import kotlinx.serialization.Serializable; import java.time.Instant; import kotlin.math.roundToInt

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
fun GeneralSettingsTab(store: PebbleStore) {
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
                SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                    sendModes.forEachIndexed { idx, (key, lbl) ->
                        SegmentedButton(
                            selected = runningMode == key,
                            onClick = {
                                if (runningMode != key) {
                                    scope.launch { runCatching { store.setDefaultRunningSendMode(key) } }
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
                if (store.bots.isNotEmpty()) {
                    CardDivider()
                    PrimaryBotInlineRows(store = store)
                }
            }
        }

        UIModeSettingsSection(store = store)
    }

    VoiceInputSettingsSection(store = store)
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun VoiceInputSettingsSection(
    store: PebbleStore,
    voiceSettingsStoreOverride: VoiceSettingsStore? = null,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val voiceSettingsStore = voiceSettingsStoreOverride ?: remember(context) { VoiceSettingsStore.fromContext(context) }
    val modelManager = remember(context) { VoiceModelManager.fromContext(context) }
    val capabilities = remember(context) { DeviceVoiceCapabilities.detect(context) }
    val settings by voiceSettingsStore.settings.collectAsState()
    val modelStates by modelManager.states.collectAsState()

    SectionHeader(store.t("voiceSectionTitle"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Text(store.t("voiceSectionDesc"), color = p.mute, fontSize = PebbleFont.caption)

            Text(store.t("voiceEngineLabel"), color = p.text2, fontSize = PebbleFont.secondary)
            val engines = listOf(
                VoiceEngineMode.SYSTEM to store.t("voiceEngineSystem"),
                VoiceEngineMode.LOCAL to store.t("voiceEngineLocal"),
            )
            SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                engines.forEachIndexed { idx, (mode, label) ->
                    SegmentedButton(
                        selected = settings.engineMode == mode,
                        onClick = { voiceSettingsStore.update { it.copy(engineMode = mode) } },
                        shape = SegmentedButtonDefaults.itemShape(idx, engines.size),
                        label = { Text(label, fontSize = PebbleFont.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis) },
                    )
                }
            }
            Text(
                text = store.t(
                    if (settings.engineMode == VoiceEngineMode.LOCAL) "voiceEngineLocalDesc"
                    else "voiceEngineSystemDesc",
                ),
                color = p.mute,
                fontSize = PebbleFont.caption,
            )

            CardDivider()
            Text(store.t("voiceLanguageLabel"), color = p.text2, fontSize = PebbleFont.secondary)
            val langs = listOf(
                VoiceLanguage.AUTO to store.t("voiceLangAuto"),
                VoiceLanguage.ZH to store.t("voiceLangZh"),
                VoiceLanguage.EN to store.t("voiceLangEn"),
            )
            SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                langs.forEachIndexed { idx, (lang, label) ->
                    SegmentedButton(
                        selected = settings.language == lang,
                        onClick = { voiceSettingsStore.update { it.copy(language = lang) } },
                        shape = SegmentedButtonDefaults.itemShape(idx, langs.size),
                        label = { Text(label, fontSize = PebbleFont.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis) },
                    )
                }
            }

            CardDivider()
            Row(modifier = Modifier.fillMaxWidth().heightIn(min = 44.dp), verticalAlignment = Alignment.CenterVertically) {
                Text(store.t("voiceAutoFallback"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                PebbleSwitch(
                    checked = settings.autoFallbackToSystem,
                    onCheckedChange = { checked -> voiceSettingsStore.update { it.copy(autoFallbackToSystem = checked) } },
                )
            }
            Row(modifier = Modifier.fillMaxWidth().heightIn(min = 44.dp), verticalAlignment = Alignment.CenterVertically) {
                Text(store.t("voiceUnfocusedLongPressToggle"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                PebbleSwitch(
                    checked = settings.unfocusedLongPressEnabled,
                    onCheckedChange = { checked -> voiceSettingsStore.update { it.copy(unfocusedLongPressEnabled = checked) } },
                )
            }
            Row(modifier = Modifier.fillMaxWidth().heightIn(min = 44.dp), verticalAlignment = Alignment.CenterVertically) {
                Text(store.t("voiceAutoSendAfterDictate"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                PebbleSwitch(
                    checked = settings.autoSendAfterDictate,
                    onCheckedChange = { checked -> voiceSettingsStore.update { it.copy(autoSendAfterDictate = checked) } },
                )
            }

            CardDivider()
            VoicePolishSettingsSubSection(store = store, settings = settings.polishEnabled) { checked ->
                voiceSettingsStore.update { it.copy(polishEnabled = checked) }
            }

            CardDivider()
            val customTerms = remember(settings.customVocabularyRaw) { settings.customVocabularyTerms() }
            var newVocabTerm by remember { mutableStateOf("") }
            fun addVocabTerm() {
                val trimmed = newVocabTerm.trim()
                if (trimmed.isEmpty()) return
                val updatedRaw = if (settings.customVocabularyRaw.isBlank()) trimmed else "${settings.customVocabularyRaw}\n$trimmed"
                voiceSettingsStore.update { it.copy(customVocabularyRaw = updatedRaw) }
                newVocabTerm = ""
            }
            fun removeVocabTerm(termToRemove: String) {
                val remaining = customTerms.filterNot { it.equals(termToRemove, ignoreCase = true) }
                voiceSettingsStore.update { it.copy(customVocabularyRaw = remaining.joinToString("\n")) }
            }
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Text(
                            text = store.t("voiceDictionaryTitle"),
                            color = p.text2,
                            fontSize = PebbleFont.secondary,
                            fontWeight = FontWeight.SemiBold,
                        )
                        Text(
                            text = store.t("voiceDictionaryCount", mapOf("n" to customTerms.size.toString())),
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                        )
                    }
                    if (settings.customVocabularyRaw.isNotBlank()) {
                        OutlinedButton(
                            onClick = { voiceSettingsStore.update { it.copy(customVocabularyRaw = "") } },
                        ) {
                            Text(store.t("voiceDictionaryClearBtn"), fontSize = PebbleFont.secondary)
                        }
                    }
                }
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    OutlinedTextField(
                        value = newVocabTerm,
                        onValueChange = { newVocabTerm = it },
                        placeholder = { Text(store.t("voiceDictionaryPh"), fontSize = PebbleFont.secondary) },
                        singleLine = true,
                        shape = PebbleDimens.rowShape,
                        colors = pebbleFieldColors(),
                        modifier = Modifier
                            .weight(1f)
                            .testTag("voice_settings_vocab_input"),
                    )
                    OutlinedButton(
                        onClick = { addVocabTerm() },
                        enabled = newVocabTerm.isNotBlank(),
                        modifier = Modifier.testTag("voice_settings_vocab_add"),
                    ) {
                        Text(store.t("addShort"), fontSize = PebbleFont.secondary)
                    }
                }
                if (customTerms.isNotEmpty()) {
                    FlowRow(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        customTerms.forEach { term ->
                            Surface(
                                color = p.s1,
                                shape = CircleShape,
                                modifier = Modifier.testTag("voice_settings_vocab_chip_$term"),
                            ) {
                                Row(
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(2.dp),
                                    modifier = Modifier.padding(start = 12.dp),
                                ) {
                                    Text(
                                        text = term,
                                        color = p.text,
                                        fontSize = PebbleFont.caption,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                    IconButton(
                                        onClick = { removeVocabTerm(term) },
                                        modifier = Modifier.size(48.dp),
                                    ) {
                                        Icon(
                                            painter = painterResource(PebbleIcons.Close),
                                            contentDescription = store.t("removeBtn"),
                                            tint = p.mute,
                                            modifier = Modifier.size(16.dp),
                                        )
                                    }
                                }
                            }
                        }
                    }
                }
                Text(
                    text = store.t("voiceDictionaryDesc"),
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                )
            }

            CardDivider()
            Text(
                text = store.t("voiceLocalModelsTitle"),
                color = p.text2,
                fontSize = PebbleFont.secondary,
                fontWeight = FontWeight.SemiBold,
            )

            VoiceModelCatalog.ALL.forEachIndexed { idx, spec ->
                if (idx > 0) CardDivider()
                val dlState = modelStates[spec.id] ?: VoiceModelDownloadState.Idle
                val availability = VoiceModelCatalog.evaluateAvailability(spec, capabilities)
                val isSelected = settings.selectedLocalModelId == spec.id
                val isInstalled = dlState is VoiceModelDownloadState.Installed

                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Row(
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                            ) {
                                Text(
                                    text = store.t(spec.nameKey),
                                    color = p.text,
                                    fontSize = PebbleFont.body,
                                    fontWeight = FontWeight.Medium,
                                )
                                if (spec.recommended) {
                                    TagPill(text = store.t("voiceModelRecommended"), bg = p.sage, fg = p.sageInk)
                                }
                                if (isInstalled && isSelected) {
                                    TagPill(text = store.t("voiceModelActive"), bg = p.s1, fg = p.accent)
                                } else if (isInstalled) {
                                    TagPill(text = store.t("voiceModelInstalled"), bg = p.s1, fg = p.text2)
                                }
                            }
                            Text(
                                text = store.t(spec.descKey),
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                            )
                        }
                    }

                    when (availability) {
                        is VoiceModelAvailability.UnsupportedRam -> {
                            Text(
                                text = store.t("voiceModelUnsupported"),
                                color = p.danger,
                                fontSize = PebbleFont.caption,
                            )
                        }
                        is VoiceModelAvailability.LowDisk -> {
                            if (!isInstalled) {
                                Text(
                                    text = store.t(
                                        "voiceModelLowDisk",
                                        mapOf("gb" to VoiceModelCatalog.formatRequiredStorageGb(availability.minFreeStorageGb)),
                                    ),
                                    color = p.danger,
                                    fontSize = PebbleFont.caption,
                                )
                            }
                        }
                        VoiceModelAvailability.Available -> Unit
                    }

                    when (dlState) {
                        is VoiceModelDownloadState.Downloading -> {
                            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                LinearProgressIndicator(
                                    progress = { dlState.progressPct / 100f },
                                    modifier = Modifier.fillMaxWidth(),
                                    color = p.accent,
                                    trackColor = p.s2,
                                )
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.SpaceBetween,
                                ) {
                                    Text(
                                        text = store.t("voiceModelDownloading", mapOf("pct" to dlState.progressPct)),
                                        color = p.text2,
                                        fontSize = PebbleFont.caption,
                                    )
                                    TextButton(onClick = { modelManager.cancelDownload(spec.id) }) {
                                        Text(store.t("voiceModelCancel"), color = p.danger, fontSize = PebbleFont.caption)
                                    }
                                }
                            }
                        }
                        is VoiceModelDownloadState.Installed -> {
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                if (!isSelected) {
                                    OutlinedButton(
                                        onClick = {
                                            voiceSettingsStore.update {
                                                it.copy(
                                                    selectedLocalModelId = spec.id,
                                                    engineMode = VoiceEngineMode.LOCAL,
                                                )
                                            }
                                        },
                                    ) {
                                        Text(store.t("voiceModelUse"), fontSize = PebbleFont.secondary)
                                    }
                                }
                                TextButton(
                                    onClick = {
                                        modelManager.deleteModel(spec.id)
                                        if (settings.selectedLocalModelId == spec.id && settings.engineMode == VoiceEngineMode.LOCAL) {
                                            voiceSettingsStore.update { it.copy(engineMode = VoiceEngineMode.SYSTEM) }
                                        }
                                    },
                                ) {
                                    Text(store.t("voiceModelDelete"), color = p.danger, fontSize = PebbleFont.secondary)
                                }
                            }
                        }
                        is VoiceModelDownloadState.Error -> {
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.SpaceBetween,
                            ) {
                                Text(
                                    text = dlState.message,
                                    color = p.danger,
                                    fontSize = PebbleFont.caption,
                                    modifier = Modifier.weight(1f),
                                )
                                OutlinedButton(
                                    enabled = availability is VoiceModelAvailability.Available,
                                    onClick = { modelManager.startDownload(spec.id) },
                                ) {
                                    Text(store.t("voiceModelDownload"), fontSize = PebbleFont.secondary)
                                }
                            }
                        }
                        VoiceModelDownloadState.Idle -> {
                            OutlinedButton(
                                enabled = availability is VoiceModelAvailability.Available,
                                onClick = { modelManager.startDownload(spec.id) },
                            ) {
                                Text(store.t("voiceModelDownload"), fontSize = PebbleFont.secondary)
                            }
                        }
                    }
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun VoicePolishSettingsSubSection(
    store: PebbleStore,
    settings: Boolean,
    onTogglePolish: (Boolean) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val savedPolish = store.settings?.voicePolishModel
    val savedBg = store.settings?.backgroundModel
    val isServerDedicated = savedPolish != null && !savedPolish.inheritsBackground && savedPolish.configured

    var dedicatedMode by remember(isServerDedicated) { mutableStateOf(isServerDedicated) }
    var draft by remember(savedPolish?.provider, savedPolish?.harness, savedPolish?.model, savedPolish?.baseUrl, savedPolish?.hasApiKey) {
        mutableStateOf(
            BackgroundModelDraft(
                provider = savedPolish?.provider?.takeIf { it.isNotBlank() } ?: "harness",
                harness = savedPolish?.harness.orEmpty(),
                model = savedPolish?.model.orEmpty(),
                baseUrl = savedPolish?.baseUrl.orEmpty(),
                apiKey = "",
                clearApiKey = false,
            ),
        )
    }
    var showApiKey by remember { mutableStateOf(false) }
    var saving by remember { mutableStateOf(false) }
    var testing by remember { mutableStateOf(false) }
    var testOk by remember { mutableStateOf<Boolean?>(null) }
    var testMessage by remember { mutableStateOf("") }

    val hasSavedKey = (savedPolish?.hasApiKey == true) && !draft.clearApiKey
    val hasAnyValue = if (draft.provider == "openai") {
        draft.baseUrl.isNotBlank() || draft.model.isNotBlank() || draft.apiKey.isNotBlank() || hasSavedKey
    } else {
        draft.harness.isNotBlank() || draft.model.isNotBlank()
    }

    fun clearDedicatedOnHub() {
        saving = true
        testOk = null
        testMessage = ""
        val clearPayload = BackgroundModelDraft(
            provider = "harness",
            harness = "",
            model = "",
            baseUrl = "",
            apiKey = "",
            clearApiKey = true,
        ).toPayload()
        scope.launch {
            try {
                store.saveSettings(mapOf("voicePolishModel" to clearPayload))
                draft = BackgroundModelDraft()
            } catch (e: Throwable) {
                testOk = false
                testMessage = store.t("voicePolishTestFailed", mapOf("err" to errText(e, store.t("opFailed"))))
            } finally {
                saving = false
            }
        }
    }

    Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
        Row(modifier = Modifier.fillMaxWidth().heightIn(min = 44.dp), verticalAlignment = Alignment.CenterVertically) {
            Text(store.t("voicePolishToggle"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
            PebbleSwitch(
                checked = settings,
                onCheckedChange = onTogglePolish,
            )
        }
        Text(store.t("voicePolishDesc"), color = p.mute, fontSize = PebbleFont.caption)

        if (settings) {
            Text(store.t("voicePolishModeLabel"), color = p.text2, fontSize = PebbleFont.secondary)
            val modes = listOf(
                false to store.t("voicePolishModeFollowBg"),
                true to store.t("voicePolishModeDedicated"),
            )
            SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                modes.forEachIndexed { idx, (isDed, label) ->
                    SegmentedButton(
                        selected = dedicatedMode == isDed,
                        onClick = {
                            if (dedicatedMode != isDed) {
                                dedicatedMode = isDed
                                testOk = null
                                testMessage = ""
                                if (!isDed && isServerDedicated) {
                                    clearDedicatedOnHub()
                                }
                            }
                        },
                        shape = SegmentedButtonDefaults.itemShape(idx, modes.size),
                        modifier = Modifier.testTag(
                            if (isDed) "voice_settings_polish_mode_dedicated"
                            else "voice_settings_polish_mode_follow",
                        ),
                        label = {
                            Text(
                                text = label,
                                fontSize = PebbleFont.secondary,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        },
                    )
                }
            }

            if (!dedicatedMode) {
                val bgLabel = savedBg?.effectiveLabel?.trim().orEmpty()
                Text(
                    text = if (bgLabel.isNotEmpty()) {
                        store.t("voicePolishFollowSummary", mapOf("label" to bgLabel))
                    } else {
                        store.t("voicePolishFollowUnconfigured")
                    },
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                )
            } else {
                Text(store.t("voicePolishDedicatedDesc"), color = p.mute, fontSize = PebbleFont.caption)
                val providers = listOf(
                    "harness" to store.t("bgModelProviderHarness"),
                    "openai" to store.t("bgModelProviderOpenAI"),
                )
                SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                    providers.forEachIndexed { idx, (key, label) ->
                        SegmentedButton(
                            selected = draft.provider == key,
                            onClick = {
                                if (draft.provider != key) {
                                    testOk = null
                                    testMessage = ""
                                    draft = draft.copy(provider = key)
                                }
                            },
                            shape = SegmentedButtonDefaults.itemShape(idx, providers.size),
                            label = {
                                Text(
                                    text = label,
                                    fontSize = PebbleFont.secondary,
                                    lineHeight = PebbleFont.secondary * 1.15f,
                                    textAlign = TextAlign.Center,
                                    maxLines = 2,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            },
                        )
                    }
                }
                if (draft.provider == "harness") {
                    Box(modifier = Modifier.fillMaxWidth().testTag("voice_settings_polish_model_input")) {
                        HarnessModelInputWithMenu(
                            harness = draft.harness,
                            model = draft.model,
                            placeholder = store.t("bgModelModelPh"),
                            store = store,
                            onSelect = { nextH, nextM ->
                                if (nextH != draft.harness || nextM != draft.model) {
                                    testOk = null
                                    testMessage = ""
                                    draft = draft.copy(harness = nextH, model = nextM)
                                }
                            },
                            label = store.t("bgModelModel"),
                            title = store.t("bgModelModel"),
                            allowFollowParent = true,
                            followParentLabel = store.t("bgModelHarnessAuto"),
                        )
                    }
                } else {
                    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        Text(store.t("bgModelBaseUrl"), color = p.text2, fontSize = PebbleFont.caption)
                        OutlinedTextField(
                            value = draft.baseUrl,
                            onValueChange = {
                                testOk = null
                                testMessage = ""
                                draft = draft.copy(baseUrl = it)
                            },
                            placeholder = { Text(store.t("bgModelBaseUrlPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                            singleLine = true,
                            textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                            shape = PebbleDimens.rowShape,
                            colors = pebbleFieldColors(),
                            modifier = Modifier.fillMaxWidth(),
                        )
                        Text(store.t("bgModelModel"), color = p.text2, fontSize = PebbleFont.caption)
                        OutlinedTextField(
                            value = draft.model,
                            onValueChange = {
                                testOk = null
                                testMessage = ""
                                draft = draft.copy(model = it)
                            },
                            placeholder = { Text(store.t("bgModelOpenAIModelPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                            singleLine = true,
                            textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                            shape = PebbleDimens.rowShape,
                            colors = pebbleFieldColors(),
                            modifier = Modifier
                                .fillMaxWidth()
                                .testTag("voice_settings_polish_model_input"),
                        )
                        Text(store.t("bgModelApiKey"), color = p.text2, fontSize = PebbleFont.caption)
                        OutlinedTextField(
                            value = draft.apiKey,
                            onValueChange = {
                                testOk = null
                                testMessage = ""
                                draft = draft.copy(apiKey = it, clearApiKey = false)
                            },
                            placeholder = { Text(store.t(if (hasSavedKey) "bgModelApiKeySetPh" else "bgModelApiKeyPh"), fontSize = PebbleFont.secondary) },
                            singleLine = true,
                            visualTransformation = if (showApiKey) VisualTransformation.None else PasswordVisualTransformation(),
                            trailingIcon = {
                                IconButton(onClick = { showApiKey = !showApiKey }) {
                                    Icon(
                                        painter = painterResource(if (showApiKey) PebbleIcons.VisibilityOff else PebbleIcons.Visibility),
                                        contentDescription = store.t(if (showApiKey) "hide" else "show"),
                                        tint = p.mute,
                                    )
                                }
                            },
                            shape = PebbleDimens.rowShape,
                            colors = pebbleFieldColors(),
                            modifier = Modifier.fillMaxWidth(),
                        )
                        if (hasSavedKey) {
                            OutlinedButton(onClick = {
                                testOk = null
                                testMessage = ""
                                draft = draft.copy(apiKey = "", clearApiKey = true)
                            }) {
                                Text(store.t("bgModelApiKeyClear"), color = p.text, fontSize = PebbleFont.secondary)
                            }
                        }
                    }
                }
                FlowRow(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Button(
                        onClick = {
                            saving = true
                            testOk = null
                            testMessage = ""
                            val payload = draft.toPayload()
                            scope.launch {
                                try {
                                    store.saveSettings(mapOf("voicePolishModel" to payload))
                                } catch (e: Throwable) {
                                    testOk = false
                                    testMessage = store.t("voicePolishTestFailed", mapOf("err" to errText(e, store.t("opFailed"))))
                                } finally {
                                    saving = false
                                }
                            }
                        },
                        enabled = !saving && !testing && hasAnyValue,
                        colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                    ) {
                        if (saving) {
                            CircularProgressIndicator(modifier = Modifier.size(14.dp), strokeWidth = 2.dp, color = p.onAccent)
                            Spacer(Modifier.width(6.dp))
                        }
                        Text(store.t("save"), fontSize = PebbleFont.secondary)
                    }
                    OutlinedButton(
                        onClick = {
                            testing = true
                            testOk = null
                            testMessage = ""
                            val payload = draft.toPayload()
                            scope.launch {
                                try {
                                    val res = store.testVoicePolishModel(payload)
                                    if (res.ok) {
                                        testOk = true
                                        testMessage = store.t("voicePolishTestOk", mapOf("ms" to (res.latencyMs ?: 0L).toString()))
                                    } else {
                                        testOk = false
                                        testMessage = store.t("voicePolishTestFailed", mapOf("err" to (res.error ?: "unknown error")))
                                    }
                                } catch (e: Throwable) {
                                    testOk = false
                                    testMessage = store.t("voicePolishTestFailed", mapOf("err" to errText(e, store.t("opFailed"))))
                                } finally {
                                    testing = false
                                }
                            }
                        },
                        enabled = !testing && !saving && hasAnyValue,
                    ) {
                        if (testing) {
                            CircularProgressIndicator(modifier = Modifier.size(14.dp), strokeWidth = 2.dp, color = p.accent)
                            Spacer(Modifier.width(6.dp))
                            Text(store.t("voicePolishTesting"), color = p.text, fontSize = PebbleFont.secondary)
                        } else {
                            Text(store.t("voicePolishTestBtn"), color = p.text, fontSize = PebbleFont.secondary)
                        }
                    }
                    OutlinedButton(
                        onClick = {
                            dedicatedMode = false
                            clearDedicatedOnHub()
                        },
                        enabled = !testing && !saving,
                    ) {
                        Text(store.t("voicePolishClearBtn"), color = p.text, fontSize = PebbleFont.secondary)
                    }
                }
            }
            if (testMessage.isNotEmpty()) {
                Text(text = testMessage, color = if (testOk == true) p.sageInk else p.danger, fontSize = PebbleFont.caption)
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
