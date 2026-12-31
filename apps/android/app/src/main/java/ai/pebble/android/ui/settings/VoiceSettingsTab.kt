package ai.pebble.android.ui.settings

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.ui.nav.PebbleRouter
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.LocalPalette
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

    SettingsScopeHint(store.t("scopeHintLocal"))

    SectionHeader(store.t("voiceRecognitionSection"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Text(store.t("voiceEngineLabel"), color = p.text2, fontSize = PebbleFont.secondary)
            val engines = listOf(
                VoiceEngineMode.SYSTEM to store.t("voiceEngineSystem"),
                VoiceEngineMode.LOCAL to store.t("voiceEngineLocal"),
                VoiceEngineMode.CUSTOM_API to store.t("voiceEngineCustomApi"),
            )
            ai.pebble.android.ui.theme.PebbleSegmentedSelector(
                options = engines,
                selected = settings.engineMode,
                onSelect = { mode -> voiceSettingsStore.update { it.copy(engineMode = mode) } },
            )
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
            ai.pebble.android.ui.theme.PebbleSegmentedSelector(
                options = langs,
                selected = settings.language,
                onSelect = { lang -> voiceSettingsStore.update { it.copy(language = lang) } },
            )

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
            CardDivider()
            Row(modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp), verticalAlignment = Alignment.CenterVertically) {
                Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Text(store.t("voicePolishToggle"), color = p.text, fontSize = PebbleFont.body)
                    Text(store.t("voicePolishDesc"), color = p.mute, fontSize = PebbleFont.caption)
                }
                PebbleSwitch(
                    checked = settings.polishEnabled,
                    onCheckedChange = { checked -> voiceSettingsStore.update { it.copy(polishEnabled = checked) } },
                )
            }
            Text(store.t("voiceSectionDesc"), color = p.mute, fontSize = PebbleFont.caption)
        }
    }

    SectionHeader(store.t("voiceBackendMovedTitle"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Text(store.t("voiceBackendMovedDesc"), color = p.text2, fontSize = PebbleFont.secondary)
            if (router != null) {
                OutlinedButton(
                    onClick = {
                        router.modelsSubTab = ModelsSubTab.ROUTING
                        router.requestSelectSettingsTab(SettingsTab.MODELS)
                    },
                    modifier = Modifier.heightIn(min = 48.dp),
                ) {
                    Text(store.t("voiceOpenModelsBtn"), color = p.text, fontSize = PebbleFont.secondary)
                }
            }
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
