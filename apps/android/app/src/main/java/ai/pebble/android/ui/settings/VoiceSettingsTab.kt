package ai.pebble.android.ui.settings

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.errText
import ai.pebble.android.ui.nav.PebbleRouter
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.PebbleSwitch
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.TagPill
import ai.pebble.android.ui.theme.pebbleFieldColors
import ai.pebble.android.voice.DeviceVoiceCapabilities
import ai.pebble.android.voice.VoiceEngineMode
import ai.pebble.android.voice.VoiceLanguage
import ai.pebble.android.voice.VoiceModelAvailability
import ai.pebble.android.voice.VoiceModelCatalog
import ai.pebble.android.voice.VoiceModelDownloadState
import ai.pebble.android.voice.VoiceModelManager
import ai.pebble.android.voice.VoiceSettingsStore
import ai.pebble.android.voice.customVocabularyTerms
import kotlinx.coroutines.launch

@Composable
internal fun VoiceInputSettingsSection(
    store: PebbleStore,
    voiceSettingsStoreOverride: VoiceSettingsStore? = null,
) {
    VoiceSettingsTab(
        store = store,
        router = null,
        voiceSettingsStoreOverride = voiceSettingsStoreOverride,
    )
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun VoiceSettingsTab(
    store: PebbleStore,
    router: PebbleRouter? = null,
    voiceSettingsStoreOverride: VoiceSettingsStore? = null,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val voiceSettingsStore = voiceSettingsStoreOverride ?: remember(context) { VoiceSettingsStore.fromContext(context) }
    val modelManager = remember(context) { VoiceModelManager.fromContext(context) }
    val capabilities = remember(context) { DeviceVoiceCapabilities.detect(context) }
    val settings by voiceSettingsStore.settings.collectAsState()
    val modelStates by modelManager.states.collectAsState()

    SectionHeader(store.t("voiceRecognitionSection"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Text(store.t("voiceEngineLabel"), color = p.text2, fontSize = PebbleFont.secondary)
            val engines = listOf(
                VoiceEngineMode.SYSTEM to store.t("voiceEngineSystem"),
                VoiceEngineMode.LOCAL to store.t("voiceEngineLocal"),
                VoiceEngineMode.CUSTOM_API to store.t("voiceEngineCustomApi"),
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
                    when (settings.engineMode) {
                        VoiceEngineMode.LOCAL -> "voiceEngineLocalDesc"
                        VoiceEngineMode.CUSTOM_API -> "voiceEngineCustomApiDesc"
                        VoiceEngineMode.SYSTEM -> "voiceEngineSystemDesc"
                    },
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
            Row(modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp), verticalAlignment = Alignment.CenterVertically) {
                Text(store.t("voiceAutoFallback"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                PebbleSwitch(
                    checked = settings.autoFallbackToSystem,
                    onCheckedChange = { checked -> voiceSettingsStore.update { it.copy(autoFallbackToSystem = checked) } },
                )
            }
            Row(modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp), verticalAlignment = Alignment.CenterVertically) {
                Text(store.t("voiceUnfocusedLongPressToggle"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                PebbleSwitch(
                    checked = settings.unfocusedLongPressEnabled,
                    onCheckedChange = { checked -> voiceSettingsStore.update { it.copy(unfocusedLongPressEnabled = checked) } },
                )
            }
            Row(modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp), verticalAlignment = Alignment.CenterVertically) {
                Text(store.t("voiceAutoSendAfterDictate"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                PebbleSwitch(
                    checked = settings.autoSendAfterDictate,
                    onCheckedChange = { checked -> voiceSettingsStore.update { it.copy(autoSendAfterDictate = checked) } },
                )
            }
            Text(store.t("voiceSectionDesc"), color = p.mute, fontSize = PebbleFont.caption)
        }
    }

    if (store.isConnected) {
        SectionHeader(store.t("voiceAsrSectionTitle"))
        SectionCard {
            Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                VoiceASRSettingsSubSection(store = store)
            }
        }
    }

    SectionHeader(store.t("voicePolishModeLabel"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            VoicePolishSettingsSubSection(
                store = store,
                router = router,
                polishEnabled = settings.polishEnabled,
                onTogglePolish = { checked -> voiceSettingsStore.update { it.copy(polishEnabled = checked) } },
            )
        }
    }

    SectionHeader(store.t("voiceDictionaryTitle"))
    SectionCard {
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
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(
                    text = store.t("voiceDictionaryCount", mapOf("n" to customTerms.size.toString())),
                    color = p.text2,
                    fontSize = PebbleFont.secondary,
                    modifier = Modifier.weight(1f),
                )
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
    }

    SectionHeader(store.t("voiceLocalModelsTitle"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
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
private fun VoiceASRSettingsSubSection(
    store: PebbleStore,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val savedAsr = store.settings?.voiceAsr

    var baseUrl by remember(savedAsr?.baseUrl) { mutableStateOf(savedAsr?.baseUrl.orEmpty()) }
    var model by remember(savedAsr?.model) { mutableStateOf(savedAsr?.model.orEmpty()) }
    var apiKey by remember(savedAsr?.hasApiKey) { mutableStateOf("") }
    var clearApiKey by remember(savedAsr?.hasApiKey) { mutableStateOf(false) }
    var showApiKey by remember { mutableStateOf(false) }
    var saving by remember { mutableStateOf(false) }
    var testing by remember { mutableStateOf(false) }
    var testOk by remember { mutableStateOf<Boolean?>(null) }
    var testMessage by remember { mutableStateOf("") }

    val hasSavedKey = (savedAsr?.hasApiKey == true) && !clearApiKey
    val hasAnyValue = baseUrl.isNotBlank() || model.isNotBlank() || apiKey.isNotBlank() || hasSavedKey
    val isDirty = baseUrl.trim() != savedAsr?.baseUrl.orEmpty().trim() ||
        model.trim() != savedAsr?.model.orEmpty().trim() ||
        apiKey.trim().isNotEmpty() ||
        clearApiKey

    fun buildPayload(clearAll: Boolean = false): Map<String, Any?> {
        if (clearAll) {
            return mapOf(
                "baseUrl" to "",
                "model" to "",
                "clearApiKey" to true,
            )
        }
        val body = linkedMapOf<String, Any?>(
            "baseUrl" to baseUrl.trim(),
            "model" to model.trim(),
        )
        if (clearApiKey) {
            body["clearApiKey"] = true
        } else if (apiKey.trim().isNotEmpty()) {
            body["apiKey"] = apiKey.trim()
        }
        return body
    }

    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Text(store.t("voiceAsrSectionDesc"), color = p.mute, fontSize = PebbleFont.caption)
        val readyLabel = savedAsr?.effectiveLabel?.trim().orEmpty()
        if (savedAsr?.configured == true && readyLabel.isNotEmpty()) {
            Text(
                text = store.t("voiceAsrReadySummary", mapOf("label" to readyLabel)),
                color = p.sageInk,
                fontSize = PebbleFont.caption,
            )
        }

        Text(store.t("voiceAsrBaseUrl"), color = p.text2, fontSize = PebbleFont.caption)
        OutlinedTextField(
            value = baseUrl,
            onValueChange = {
                testOk = null
                testMessage = ""
                baseUrl = it
            },
            placeholder = { Text(store.t("voiceAsrBaseUrlPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
            singleLine = true,
            textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
            shape = PebbleDimens.rowShape,
            colors = pebbleFieldColors(),
            modifier = Modifier.fillMaxWidth(),
        )

        Text(store.t("voiceAsrModel"), color = p.text2, fontSize = PebbleFont.caption)
        OutlinedTextField(
            value = model,
            onValueChange = {
                testOk = null
                testMessage = ""
                model = it
            },
            placeholder = { Text(store.t("voiceAsrModelPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
            singleLine = true,
            textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
            shape = PebbleDimens.rowShape,
            colors = pebbleFieldColors(),
            modifier = Modifier.fillMaxWidth(),
        )

        Text(store.t("voiceAsrApiKey"), color = p.text2, fontSize = PebbleFont.caption)
        OutlinedTextField(
            value = apiKey,
            onValueChange = {
                testOk = null
                testMessage = ""
                apiKey = it
                clearApiKey = false
            },
            placeholder = {
                Text(
                    store.t(if (hasSavedKey) "voiceAsrApiKeySetPh" else "voiceAsrApiKeyPh"),
                    fontSize = PebbleFont.secondary,
                )
            },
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
                apiKey = ""
                clearApiKey = true
            }) {
                Text(store.t("bgModelApiKeyClear"), color = p.text, fontSize = PebbleFont.secondary)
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
                    val payload = buildPayload()
                    scope.launch {
                        try {
                            store.saveSettings(mapOf("voiceAsr" to payload))
                            apiKey = ""
                            clearApiKey = false
                        } catch (e: Throwable) {
                            testOk = false
                            testMessage = store.t("voiceAsrTestFailed", mapOf("err" to errText(e, store.t("opFailed"))))
                        } finally {
                            saving = false
                        }
                    }
                },
                enabled = !saving && !testing && isDirty,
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
                    val payload = buildPayload()
                    scope.launch {
                        try {
                            val res = store.testVoiceASR(payload)
                            if (res.ok) {
                                testOk = true
                                testMessage = store.t("voiceAsrTestOk", mapOf("ms" to (res.latencyMs ?: 0L).toString()))
                            } else {
                                testOk = false
                                testMessage = store.t("voiceAsrTestFailed", mapOf("err" to (res.error ?: "unknown error")))
                            }
                        } catch (e: Throwable) {
                            testOk = false
                            testMessage = store.t("voiceAsrTestFailed", mapOf("err" to errText(e, store.t("opFailed"))))
                        } finally {
                            testing = false
                        }
                    }
                },
                enabled = !testing && !saving && baseUrl.isNotBlank(),
            ) {
                if (testing) {
                    CircularProgressIndicator(modifier = Modifier.size(14.dp), strokeWidth = 2.dp, color = p.accent)
                    Spacer(Modifier.width(6.dp))
                    Text(store.t("voiceAsrTesting"), color = p.text, fontSize = PebbleFont.secondary)
                } else {
                    Text(store.t("voiceAsrTestBtn"), color = p.text, fontSize = PebbleFont.secondary)
                }
            }

            OutlinedButton(
                onClick = {
                    saving = true
                    testOk = null
                    testMessage = ""
                    scope.launch {
                        try {
                            store.saveSettings(mapOf("voiceAsr" to buildPayload(clearAll = true)))
                            baseUrl = ""
                            model = ""
                            apiKey = ""
                            clearApiKey = false
                        } catch (e: Throwable) {
                            testOk = false
                            testMessage = store.t("voiceAsrTestFailed", mapOf("err" to errText(e, store.t("opFailed"))))
                        } finally {
                            saving = false
                        }
                    }
                },
                enabled = !testing && !saving && hasAnyValue,
            ) {
                Text(store.t("voiceAsrClearBtn"), color = p.text, fontSize = PebbleFont.secondary)
            }
        }

        if (testMessage.isNotEmpty()) {
            Text(text = testMessage, color = if (testOk == true) p.sageInk else p.danger, fontSize = PebbleFont.caption)
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun VoicePolishSettingsSubSection(
    store: PebbleStore,
    router: PebbleRouter?,
    polishEnabled: Boolean,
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
        Row(modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp), verticalAlignment = Alignment.CenterVertically) {
            Text(store.t("voicePolishToggle"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
            PebbleSwitch(
                checked = polishEnabled,
                onCheckedChange = onTogglePolish,
            )
        }
        Text(store.t("voicePolishDesc"), color = p.mute, fontSize = PebbleFont.caption)

        if (polishEnabled && store.isConnected) {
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
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        text = if (bgLabel.isNotEmpty()) {
                            store.t("voicePolishFollowSummary", mapOf("label" to bgLabel))
                        } else {
                            store.t("voicePolishFollowUnconfigured")
                        },
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        modifier = Modifier.weight(1f),
                    )
                    if (bgLabel.isEmpty() && router != null) {
                        OutlinedButton(onClick = {
                            router.modelsSubTab = ModelsSubTab.ROUTING
                            router.requestSelectSettingsTab(SettingsTab.MODELS)
                        }) {
                            Text(store.t("bgModelOpenModelsSettings"), fontSize = PebbleFont.secondary)
                        }
                    }
                }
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
