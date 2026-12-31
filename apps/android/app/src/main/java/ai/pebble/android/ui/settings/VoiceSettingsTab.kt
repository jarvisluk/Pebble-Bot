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
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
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
import ai.pebble.android.ui.theme.SectionFooter
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.TagPill
import ai.pebble.android.ui.theme.pebbleFieldColors
import ai.pebble.android.voice.VoiceEngineMode
import ai.pebble.android.voice.VoiceLanguage
import ai.pebble.android.voice.VoiceSettingsStore
import ai.pebble.android.voice.customVocabularyTerms
import ai.pebble.android.voice.parseCustomVocabularyTerms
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
    val scope = rememberCoroutineScope()
    val voiceSettingsStore = voiceSettingsStoreOverride ?: remember(context) { VoiceSettingsStore.fromContext(context) }
    val settings by voiceSettingsStore.settings.collectAsState()

    LaunchedEffect(settings.engineMode) {
        if (settings.engineMode == VoiceEngineMode.LOCAL) {
            voiceSettingsStore.update { it.copy(engineMode = VoiceEngineMode.SYSTEM) }
        }
    }
    LaunchedEffect(store.settings?.voicePrefs) {
        store.settings?.voicePrefs?.let { voiceSettingsStore.applySyncedPrefs(it) }
    }

    fun pushVoicePrefs(language: String? = null, polishEnabled: Boolean? = null, vocabulary: List<String>? = null) {
        if (!store.isConnected) return
        val patch = linkedMapOf<String, Any?>()
        if (language != null) patch["language"] = language
        if (polishEnabled != null) patch["polishEnabled"] = polishEnabled
        if (vocabulary != null) patch["customVocabulary"] = vocabulary
        if (patch.isEmpty()) return
        scope.launch {
            runCatching { store.saveSettings(mapOf("voicePrefs" to patch)) }
        }
    }

    SettingsScopeHint(store.t("scopeHintGlobal"))

    // 1. Synced across devices (Language & AI Polish)
    SectionHeader(store.t("voiceSyncedPrefsSection"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Text(store.t("voiceLanguageLabel"), color = p.text2, fontSize = PebbleFont.secondary)
            val langs = listOf(
                VoiceLanguage.AUTO to store.t("voiceLangAuto"),
                VoiceLanguage.ZH to store.t("voiceLangZh"),
                VoiceLanguage.EN to store.t("voiceLangEn"),
            )
            ai.pebble.android.ui.theme.PebbleSegmentedSelector(
                options = langs,
                selected = settings.language,
                onSelect = { lang ->
                    voiceSettingsStore.update { it.copy(language = lang) }
                    pushVoicePrefs(language = lang.storageKey)
                },
            )
            CardDivider()
            Row(modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp), verticalAlignment = Alignment.CenterVertically) {
                Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Text(store.t("voicePolishToggle"), color = p.text, fontSize = PebbleFont.body)
                    Text(store.t("voicePolishDesc"), color = p.mute, fontSize = PebbleFont.caption)
                }
                PebbleSwitch(
                    checked = settings.polishEnabled,
                    onCheckedChange = { checked ->
                        voiceSettingsStore.update { it.copy(polishEnabled = checked) }
                        pushVoicePrefs(polishEnabled = checked)
                    },
                )
            }
        }
    }
    SectionFooter(store.t("voiceSyncedPrefsHint"))

    // 2. Local dictation interaction (This device only)
    SectionHeader(store.t("voiceLocalDictationSection"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Text(store.t("voiceEngineLabel"), color = p.text2, fontSize = PebbleFont.secondary)
            val engines = listOf(
                VoiceEngineMode.SYSTEM to store.t("voiceEngineSystem"),
                VoiceEngineMode.CUSTOM_API to store.t("voiceEngineCustomApi"),
            )
            val effectiveEngine = if (settings.engineMode == VoiceEngineMode.CUSTOM_API) {
                VoiceEngineMode.CUSTOM_API
            } else {
                VoiceEngineMode.SYSTEM
            }
            ai.pebble.android.ui.theme.PebbleSegmentedSelector(
                options = engines,
                selected = effectiveEngine,
                onSelect = { mode -> voiceSettingsStore.update { it.copy(engineMode = mode) } },
            )
            Text(
                text = store.t(
                    when (effectiveEngine) {
                        VoiceEngineMode.CUSTOM_API -> "voiceEngineCustomApiDesc"
                        else -> "voiceEngineSystemDesc"
                    },
                ),
                color = p.mute,
                fontSize = PebbleFont.caption,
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
            Text(store.t("voiceSectionDesc"), color = p.mute, fontSize = PebbleFont.caption)
        }
    }
    SectionFooter(store.t("voiceLocalDictationHint"))

    val asr = store.settings?.voiceAsr
    val routePeerName = asr?.routePeerName?.trim().orEmpty()
    val asrConfigured = asr?.configured == true
    val asrAvailable = asr?.available ?: asrConfigured

    SectionHeader(store.t("voiceBackendMovedTitle"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            if (asrConfigured) {
                if (asrAvailable && routePeerName.isNotEmpty()) {
                    TagPill(
                        text = store.t("voiceAsrRouteActive", mapOf("peer" to routePeerName)),
                        bg = p.sage,
                        fg = p.sageInk,
                    )
                } else if (!asrAvailable) {
                    TagPill(
                        text = store.t("voiceAsrHostOfflineFallback"),
                        bg = p.busy.copy(alpha = 0.16f),
                        fg = p.busyInk,
                    )
                }
            }
            Text(store.t("voiceBackendMovedDesc"), color = p.text2, fontSize = PebbleFont.secondary)
            if (router != null) {
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    OutlinedButton(
                        onClick = {
                            router.modelsSubTab = ModelsSubTab.ROUTING
                            router.requestSelectSettingsTab(SettingsTab.MODELS)
                        },
                        modifier = Modifier.heightIn(min = 48.dp),
                    ) {
                        Text(store.t("voiceOpenModelsBtn"), color = p.text, fontSize = PebbleFont.secondary)
                    }
                    OutlinedButton(
                        onClick = {
                            val target = asr?.preferredHost?.takeIf { it.isNotBlank() }
                                ?: asr?.recommendedHostId?.takeIf { it.isNotBlank() }
                                ?: store.clusterStatus?.recommendedModelHostId?.takeIf { it.isNotBlank() }
                                ?: "__self__"
                            router.openDeviceHost(target, DevicesHostSubTab.MAINTENANCE)
                        },
                        modifier = Modifier.heightIn(min = 48.dp),
                    ) {
                        Text(store.t("memOpenDevicesBtn"), color = p.text, fontSize = PebbleFont.secondary)
                    }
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
            pushVoicePrefs(vocabulary = parseCustomVocabularyTerms(updatedRaw))
            newVocabTerm = ""
        }
        fun removeVocabTerm(termToRemove: String) {
            val remaining = customTerms.filterNot { it.equals(termToRemove, ignoreCase = true) }
            voiceSettingsStore.update { it.copy(customVocabularyRaw = remaining.joinToString("\n")) }
            pushVoicePrefs(vocabulary = remaining)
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
                        onClick = {
                            voiceSettingsStore.update { it.copy(customVocabularyRaw = "") }
                            pushVoicePrefs(vocabulary = emptyList())
                        },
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
                text = "${store.t("voiceDictionaryDesc")} · ${store.t("scopeHintGlobal")}",
                color = p.mute,
                fontSize = PebbleFont.caption,
            )
        }
    }
}
