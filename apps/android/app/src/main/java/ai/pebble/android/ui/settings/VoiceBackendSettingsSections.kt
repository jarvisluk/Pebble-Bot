package ai.pebble.android.ui.settings

import androidx.compose.foundation.clickable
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
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.errText
import ai.pebble.android.ui.nav.PebbleRouter
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.TagPill
import ai.pebble.android.ui.theme.pebbleFieldColors
import kotlinx.coroutines.launch

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun VoiceASRSettingsCard(store: PebbleStore, router: PebbleRouter? = null) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val savedAsr = store.settings?.voiceAsr

    val savedProv = if (savedAsr?.provider?.lowercase() == "local") "local" else "custom"
    val savedLocalModel = savedAsr?.localModel?.trim().orEmpty().ifBlank { "whisper-large-v3-turbo-q5" }
    val savedPreferredHost = savedAsr?.preferredHost?.trim().orEmpty()

    var provider by remember(savedProv) { mutableStateOf(savedProv) }
    var localModel by remember(savedLocalModel) { mutableStateOf(savedLocalModel) }
    var preferredHost by remember(savedPreferredHost) { mutableStateOf(savedPreferredHost) }
    var baseUrl by remember(savedAsr?.baseUrl) { mutableStateOf(savedAsr?.baseUrl.orEmpty()) }
    var model by remember(savedAsr?.model) { mutableStateOf(savedAsr?.model.orEmpty()) }
    var apiKey by remember(savedAsr?.hasApiKey) { mutableStateOf("") }
    var clearApiKey by remember(savedAsr?.hasApiKey) { mutableStateOf(false) }
    var showApiKey by remember { mutableStateOf(false) }
    var localModelMenuOpen by remember { mutableStateOf(false) }
    var hostMenuOpen by remember { mutableStateOf(false) }
    var saving by remember { mutableStateOf(false) }
    var testing by remember { mutableStateOf(false) }
    var testOk by remember { mutableStateOf<Boolean?>(null) }
    var testMessage by remember { mutableStateOf("") }

    val ownerHostName = savedAsr?.ownerHostName?.trim().orEmpty()
    val routePeerName = savedAsr?.routePeerName?.trim().orEmpty()
    val isAvailable = savedAsr?.available ?: (savedAsr?.configured == true)
    val hasSavedKey = (savedAsr?.hasApiKey == true) && !clearApiKey
    val hasAnyValue = provider == "local" || baseUrl.isNotBlank() || model.isNotBlank() || apiKey.isNotBlank() || hasSavedKey || ownerHostName.isNotEmpty()
    val isDirty = provider != savedProv ||
        (provider == "local" && (localModel.trim() != savedLocalModel || preferredHost.trim() != savedPreferredHost)) ||
        (provider != "local" && (
            baseUrl.trim() != savedAsr?.baseUrl.orEmpty().trim() ||
                model.trim() != savedAsr?.model.orEmpty().trim() ||
                apiKey.trim().isNotEmpty() ||
                clearApiKey
            ))

    val recId = savedAsr?.recommendedHostId?.trim().orEmpty().ifBlank {
        store.clusterStatus?.recommendedModelHostId?.trim().orEmpty()
    }
    val meshPeers = savedAsr?.meshPeers.orEmpty()
    val recPeerName = meshPeers.firstOrNull { it.peerId == recId }?.name
        ?: store.clusterStatus?.peers?.firstOrNull { it.id == recId }?.name
        ?: ""
    val autoLabel = if (recPeerName.isNotBlank()) {
        store.t("modelHostAutoWithRec", mapOf("name" to recPeerName))
    } else {
        store.t("modelHostAutoHighCompute")
    }
    val hostOptions = remember(meshPeers, store.clusterStatus?.peers, recId, autoLabel) {
        val opts = mutableListOf("" to autoLabel)
        val seen = HashSet<String>()
        for (peer in meshPeers) {
            if (seen.add(peer.peerId)) {
                var lbl = peer.name.ifBlank { peer.peerId }
                if (peer.peerId == recId) lbl += " · ${store.t("modelHostRecommendedBadge")}"
                opts.add(peer.peerId to lbl)
            }
        }
        for (peer in store.clusterStatus?.peers.orEmpty()) {
            if (peer.scheduleMode != "client_only" && seen.add(peer.id)) {
                var lbl = peer.name.ifBlank { peer.id }
                if (peer.id == recId) lbl += " · ${store.t("modelHostRecommendedBadge")}"
                opts.add(peer.id to lbl)
            }
        }
        opts
    }
    val localModelOptions = remember(savedAsr?.local?.models) {
        val fromServer = savedAsr?.local?.models.orEmpty()
        if (fromServer.isNotEmpty()) {
            fromServer.map { it.id to it.name.ifBlank { it.id } }
        } else {
            listOf(
                "whisper-large-v3-turbo-q5" to "Whisper Large V3 Turbo (Q5)",
                "whisper-medium-q5" to "Whisper Medium (Q5)",
                "whisper-small-q5" to "Whisper Small (Q5)",
            )
        }
    }

    fun buildPayload(clearAll: Boolean = false): Map<String, Any?> {
        if (clearAll) {
            return mapOf(
                "provider" to "custom",
                "localModel" to "",
                "preferredHost" to "",
                "baseUrl" to "",
                "model" to "",
                "clearApiKey" to true,
            )
        }
        val body = linkedMapOf<String, Any?>(
            "provider" to provider,
            "localModel" to if (provider == "local") localModel.trim().ifBlank { "whisper-large-v3-turbo-q5" } else "",
            "preferredHost" to if (provider == "local") preferredHost.trim() else "",
            "baseUrl" to if (provider == "local") "" else baseUrl.trim(),
            "model" to if (provider == "local") "" else model.trim(),
        )
        if (clearApiKey) {
            body["clearApiKey"] = true
        } else if (provider != "local" && apiKey.trim().isNotEmpty()) {
            body["apiKey"] = apiKey.trim()
        }
        return body
    }

    SectionHeader(store.t("voiceAsrSectionTitle"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Text(store.t("voiceAsrSectionDesc"), color = p.mute, fontSize = PebbleFont.caption)
            val readyLabel = savedAsr?.effectiveLabel?.trim().orEmpty()
            if (savedAsr?.configured == true) {
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    if (readyLabel.isNotEmpty()) {
                        TagPill(
                            text = store.t("voiceAsrReadySummary", mapOf("label" to readyLabel)),
                            bg = p.sage,
                            fg = p.sageInk,
                        )
                    }
                    if (isAvailable && routePeerName.isNotEmpty()) {
                        TagPill(
                            text = store.t("voiceAsrRouteActive", mapOf("peer" to routePeerName)),
                            bg = p.sage,
                            fg = p.sageInk,
                        )
                    } else if (!isAvailable) {
                        TagPill(
                            text = store.t("voiceAsrHostOfflineFallback"),
                            bg = p.busy.copy(alpha = 0.16f),
                            fg = p.busyInk,
                        )
                    }
                }
            }

            ai.pebble.android.ui.theme.PebbleSegmentedSelector(
                options = listOf(
                    "local" to store.t("voiceAsrProviderLocal"),
                    "custom" to store.t("voiceAsrProviderCustom"),
                ),
                selected = provider,
                onSelect = { next ->
                    if (next != provider) {
                        provider = next
                        testOk = null
                        testMessage = ""
                    }
                },
            )

            if (provider == "local") {
                val curModelLabel = localModelOptions.firstOrNull { it.first == localModel }?.second ?: localModel
                Box(modifier = Modifier.fillMaxWidth()) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .heightIn(min = 48.dp)
                            .clip(PebbleDimens.rowShape)
                            .clickable { localModelMenuOpen = true }
                            .padding(vertical = 6.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Text(store.t("voiceLocalAsrModelLabel"), color = p.text2, fontSize = PebbleFont.secondary, modifier = Modifier.weight(1f))
                        Text(curModelLabel, color = p.text, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium)
                        Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute)
                    }
                    DropdownMenu(expanded = localModelMenuOpen, onDismissRequest = { localModelMenuOpen = false }, containerColor = p.card) {
                        localModelOptions.forEach { (id, lbl) ->
                            DropdownMenuItem(
                                text = { Text(lbl, color = if (id == localModel) p.accent else p.text, fontSize = PebbleFont.body) },
                                onClick = {
                                    localModel = id
                                    localModelMenuOpen = false
                                    testOk = null
                                    testMessage = ""
                                },
                            )
                        }
                    }
                }

                val curHostLabel = hostOptions.firstOrNull { it.first == preferredHost }?.second ?: autoLabel
                Box(modifier = Modifier.fillMaxWidth()) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .heightIn(min = 48.dp)
                            .clip(PebbleDimens.rowShape)
                            .clickable { hostMenuOpen = true }
                            .padding(vertical = 6.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Text(store.t("modelHostRunLocationLabel"), color = p.text2, fontSize = PebbleFont.secondary, modifier = Modifier.weight(1f))
                        Text(curHostLabel, color = p.text, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium)
                        Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute)
                    }
                    DropdownMenu(expanded = hostMenuOpen, onDismissRequest = { hostMenuOpen = false }, containerColor = p.card) {
                        hostOptions.forEach { (id, lbl) ->
                            DropdownMenuItem(
                                text = { Text(lbl, color = if (id == preferredHost) p.accent else p.text, fontSize = PebbleFont.body) },
                                onClick = {
                                    preferredHost = id
                                    hostMenuOpen = false
                                    testOk = null
                                    testMessage = ""
                                },
                            )
                        }
                    }
                }

                Text(store.t("voiceLocalAsrManageInDevicesHint"), color = p.mute, fontSize = PebbleFont.caption)
                if (router != null) {
                    OutlinedButton(
                        onClick = {
                            val target = preferredHost.ifBlank { recId.ifBlank { "__self__" } }
                            router.openDeviceHost(target, DevicesHostSubTab.MAINTENANCE)
                        },
                        modifier = Modifier.heightIn(min = 48.dp),
                    ) {
                        Text(store.t("memOpenDevicesBtn"), color = p.text, fontSize = PebbleFont.secondary)
                    }
                }
            } else {
                Text(
                    text = store.t("voiceAsrGlobalCustomHint"),
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                )
                if (ownerHostName.isNotEmpty()) {
                    Text(
                        text = store.t("loopbackMeshOwnerHint", mapOf("host" to ownerHostName)),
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
                if (savedAsr?.apiKeySynced == true) {
                    Text(store.t("apiKeyVaultSyncedHint"), color = p.sageInk, fontSize = PebbleFont.caption)
                }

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
                    enabled = !testing && !saving && (provider == "local" || baseUrl.isNotBlank() || ownerHostName.isNotEmpty()),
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
                                provider = "custom"
                                localModel = "whisper-large-v3-turbo-q5"
                                preferredHost = ""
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
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun VoicePolishModelCard(store: PebbleStore) {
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

    SectionHeader(store.t("voicePolishModeLabel"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            val modes = listOf(
                false to store.t("voicePolishModeFollowBg"),
                true to store.t("voicePolishModeDedicated"),
            )
            ai.pebble.android.ui.theme.PebbleSegmentedSelector(
                options = modes,
                selected = dedicatedMode,
                onSelect = { isDed ->
                    if (dedicatedMode != isDed) {
                        dedicatedMode = isDed
                        testOk = null
                        testMessage = ""
                        if (!isDed && isServerDedicated) {
                            clearDedicatedOnHub()
                        }
                    }
                },
                testTagFor = { isDed ->
                    if (isDed) "voice_settings_polish_mode_dedicated"
                    else "voice_settings_polish_mode_follow"
                },
            )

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
                }
            } else {
                Text(store.t("voicePolishDedicatedDesc"), color = p.mute, fontSize = PebbleFont.caption)
                val providers = listOf(
                    "harness" to store.t("bgModelProviderHarness"),
                    "openai" to store.t("bgModelProviderOpenAI"),
                )
                ai.pebble.android.ui.theme.PebbleSegmentedSelector(
                    options = providers,
                    selected = draft.provider,
                    onSelect = { key ->
                        if (draft.provider != key) {
                            testOk = null
                            testMessage = ""
                            draft = draft.copy(provider = key)
                        }
                    },
                )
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
                        if (savedPolish?.apiKeySynced == true) {
                            Text(store.t("apiKeyVaultSyncedHint"), color = p.sageInk, fontSize = PebbleFont.caption)
                        }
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
