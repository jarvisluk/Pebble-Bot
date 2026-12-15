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
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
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
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.HarnessInfo
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.errText
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionFooter
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.pebbleFieldColors
import kotlinx.coroutines.launch

internal data class BackgroundModelDraft(
    val provider: String = "harness",
    val harness: String = "",
    val model: String = "",
    val baseUrl: String = "",
    val apiKey: String = "",
    val clearApiKey: Boolean = false,
) {
    fun toPayload(): Map<String, Any?> {
        val body = mutableMapOf<String, Any?>(
            "provider" to provider,
            "harness" to if (provider == "harness") harness.trim() else "",
            "model" to model.trim(),
            "baseUrl" to if (provider == "openai") baseUrl.trim() else "",
        )
        if (clearApiKey) {
            body["clearApiKey"] = true
        } else if (provider == "openai" && apiKey.trim().isNotEmpty()) {
            body["apiKey"] = apiKey.trim()
        }
        return body
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun BackgroundModelCard(
    store: PebbleStore,
    draft: BackgroundModelDraft,
    installedHarnesses: List<HarnessInfo>,
    defaultHarness: String,
    loadingModelsFor: Set<String>,
    onLoadModels: (String, Boolean) -> Unit,
    onChange: (BackgroundModelDraft) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()

    var harnessOpen by remember { mutableStateOf(false) }
    var showApiKey by remember { mutableStateOf(false) }
    var testing by remember { mutableStateOf(false) }
    var testOk by remember { mutableStateOf<Boolean?>(null) }
    var testMessage by remember { mutableStateOf("") }

    val savedCfg = store.settings?.backgroundModel
    val hasSavedKey = (savedCfg?.hasApiKey == true) && !draft.clearApiKey
    val effectiveHarness = draft.harness.ifBlank { defaultHarness }
    val hasAnyValue = if (draft.provider == "openai") {
        draft.baseUrl.isNotBlank() || draft.model.isNotBlank() || draft.apiKey.isNotBlank() || hasSavedKey
    } else {
        draft.harness.isNotBlank() || draft.model.isNotBlank()
    }

    fun update(next: BackgroundModelDraft) {
        testOk = null
        testMessage = ""
        onChange(next)
    }

    SectionHeader(store.t("bgModelSection"))
    SectionCard {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            if (!savedCfg?.legacyDreamModel.isNullOrBlank()) {
                Text(
                    text = store.t("bgModelLegacyHint"),
                    color = p.text2,
                    fontSize = PebbleFont.caption,
                )
            }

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
                                update(draft.copy(provider = key))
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
                Box {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(PebbleDimens.rowShape)
                            .clickable(enabled = installedHarnesses.isNotEmpty()) { harnessOpen = true }
                            .padding(vertical = 8.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Text(
                            text = store.t("bgModelHarness"),
                            color = p.text,
                            fontSize = PebbleFont.body,
                            modifier = Modifier.weight(1f),
                        )
                        Text(
                            text = if (draft.harness.isBlank()) {
                                store.t("bgModelHarnessAuto")
                            } else {
                                harnessLabelForSelection(draft.harness, store)
                            },
                            color = if (installedHarnesses.isEmpty()) p.mute else p.text2,
                            fontSize = PebbleFont.body,
                            fontWeight = FontWeight.Medium,
                        )
                        if (installedHarnesses.isNotEmpty()) {
                            Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute)
                        }
                    }
                    DropdownMenu(
                        expanded = harnessOpen,
                        onDismissRequest = { harnessOpen = false },
                        containerColor = p.card,
                    ) {
                        DropdownMenuItem(
                            text = { Text(store.t("bgModelHarnessAuto"), color = p.text, fontSize = PebbleFont.body) },
                            onClick = {
                                if (draft.harness.isNotEmpty()) {
                                    update(draft.copy(harness = "", model = ""))
                                }
                                harnessOpen = false
                            },
                        )
                        installedHarnesses.forEach { h ->
                            DropdownMenuItem(
                                text = { Text(h.title, color = p.text, fontSize = PebbleFont.body) },
                                onClick = {
                                    if (h.id != draft.harness) {
                                        update(draft.copy(harness = h.id, model = ""))
                                        if (store.models[h.id].isNullOrEmpty() && store.isConnected) {
                                            onLoadModels(h.id, false)
                                        }
                                    }
                                    harnessOpen = false
                                },
                            )
                        }
                    }
                }

                CardDivider()

                Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Text(
                        text = store.t("bgModelModel"),
                        color = p.text2,
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.Medium,
                    )
                    ModelInputWithMenu(
                        value = draft.model,
                        placeholder = store.t("bgModelModelPh"),
                        harness = effectiveHarness,
                        candidates = store.models[effectiveHarness].orEmpty(),
                        loading = effectiveHarness in loadingModelsFor,
                        onLoadCandidates = { onLoadModels(effectiveHarness, false) },
                        onRefreshCandidates = { onLoadModels(effectiveHarness, true) },
                        onValueChange = { next ->
                            if (next != draft.model) {
                                update(draft.copy(model = next))
                            }
                        },
                        store = store,
                        title = store.t("bgModelModel"),
                        defaultRowModel = "",
                    )
                }
            } else {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(store.t("bgModelBaseUrl"), color = p.text2, fontSize = PebbleFont.caption)
                    OutlinedTextField(
                        value = draft.baseUrl,
                        onValueChange = { update(draft.copy(baseUrl = it)) },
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
                        onValueChange = { update(draft.copy(model = it)) },
                        placeholder = { Text(store.t("bgModelOpenAIModelPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                        singleLine = true,
                        textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                        shape = PebbleDimens.rowShape,
                        colors = pebbleFieldColors(),
                        modifier = Modifier.fillMaxWidth(),
                    )

                    Text(store.t("bgModelApiKey"), color = p.text2, fontSize = PebbleFont.caption)
                    OutlinedTextField(
                        value = draft.apiKey,
                        onValueChange = { update(draft.copy(apiKey = it, clearApiKey = false)) },
                        placeholder = {
                            Text(
                                store.t(if (hasSavedKey) "bgModelApiKeySetPh" else "bgModelApiKeyPh"),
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
                        OutlinedButton(
                            onClick = { update(draft.copy(apiKey = "", clearApiKey = true)) },
                        ) {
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
                OutlinedButton(
                    onClick = {
                        testing = true
                        testOk = null
                        testMessage = ""
                        val payload = draft.toPayload()
                        scope.launch {
                            try {
                                val res = store.testBackgroundModel(payload)
                                if (res.ok) {
                                    testOk = true
                                    testMessage = store.t("bgModelTestOk", mapOf("ms" to (res.latencyMs ?: 0L).toString()))
                                } else {
                                    testOk = false
                                    testMessage = store.t("bgModelTestFailed", mapOf("err" to (res.error ?: "unknown error")))
                                }
                            } catch (e: Throwable) {
                                testOk = false
                                testMessage = store.t("bgModelTestFailed", mapOf("err" to errText(e, store.t("opFailed"))))
                            } finally {
                                testing = false
                            }
                        }
                    },
                    enabled = !testing && hasAnyValue,
                ) {
                    if (testing) {
                        CircularProgressIndicator(modifier = Modifier.size(14.dp), strokeWidth = 2.dp, color = p.accent)
                        Spacer(Modifier.width(6.dp))
                        Text(store.t("bgModelTesting"), color = p.text, fontSize = PebbleFont.secondary)
                    } else {
                        Text(store.t("bgModelTestBtn"), color = p.text, fontSize = PebbleFont.secondary)
                    }
                }

                if (hasAnyValue) {
                    OutlinedButton(
                        onClick = {
                            update(
                                BackgroundModelDraft(
                                    provider = "harness",
                                    harness = "",
                                    model = "",
                                    baseUrl = "",
                                    apiKey = "",
                                    clearApiKey = true,
                                ),
                            )
                        },
                        enabled = !testing,
                    ) {
                        Text(store.t("bgModelClearBtn"), color = p.text, fontSize = PebbleFont.secondary)
                    }
                }
            }

            if (testMessage.isNotEmpty()) {
                Text(
                    text = testMessage,
                    color = if (testOk == true) p.sageInk else p.danger,
                    fontSize = PebbleFont.caption,
                )
            }
        }
    }
    SectionFooter(store.t("bgModelDesc"))
}
