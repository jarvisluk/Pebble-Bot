package ai.pebble.android.ui.settings
import androidx.compose.foundation.layout.Arrangement; import androidx.compose.foundation.layout.Column; import androidx.compose.foundation.layout.ExperimentalLayoutApi; import androidx.compose.foundation.layout.FlowRow; import androidx.compose.foundation.layout.Spacer; import androidx.compose.foundation.layout.fillMaxWidth; import androidx.compose.foundation.layout.padding; import androidx.compose.foundation.layout.size; import androidx.compose.foundation.layout.width; import androidx.compose.material3.Button; import androidx.compose.material3.ButtonDefaults; import androidx.compose.material3.CircularProgressIndicator; import androidx.compose.material3.Icon; import androidx.compose.material3.IconButton
import androidx.compose.material3.OutlinedButton; import androidx.compose.material3.OutlinedTextField; import androidx.compose.material3.SegmentedButton; import androidx.compose.material3.SegmentedButtonDefaults; import androidx.compose.material3.SingleChoiceSegmentedButtonRow; import androidx.compose.material3.Text; import androidx.compose.runtime.Composable; import androidx.compose.runtime.getValue; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.remember; import androidx.compose.runtime.rememberCoroutineScope; import androidx.compose.runtime.setValue; import androidx.compose.ui.Modifier; import androidx.compose.ui.res.painterResource; import androidx.compose.ui.text.TextStyle; import androidx.compose.ui.text.input.PasswordVisualTransformation; import androidx.compose.ui.text.input.VisualTransformation; import androidx.compose.ui.text.style.TextAlign; import androidx.compose.ui.text.style.TextOverflow; import androidx.compose.ui.unit.dp; import ai.pebble.android.data.PebbleStore; import ai.pebble.android.data.errText; import ai.pebble.android.ui.theme.LocalPalette; import ai.pebble.android.ui.theme.MonoFont; import ai.pebble.android.ui.theme.PebbleDimens; import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons; import ai.pebble.android.ui.theme.SectionCard; import ai.pebble.android.ui.theme.SectionFooter; import ai.pebble.android.ui.theme.SectionHeader; import ai.pebble.android.ui.theme.pebbleFieldColors; import kotlinx.coroutines.launch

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
    dirty: Boolean = false,
    saving: Boolean = false,
    onChange: (BackgroundModelDraft) -> Unit,
    onSaveOpenAI: (() -> Unit)? = null,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    var showApiKey by remember { mutableStateOf(false) }
    var testing by remember { mutableStateOf(false) }
    var testOk by remember { mutableStateOf<Boolean?>(null) }
    var testMessage by remember { mutableStateOf("") }
    val savedCfg = store.settings?.backgroundModel
    val hasSavedKey = (savedCfg?.hasApiKey == true) && !draft.clearApiKey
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
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            if (!savedCfg?.legacyDreamModel.isNullOrBlank()) {
                Text(text = store.t("bgModelLegacyHint"), color = p.text2, fontSize = PebbleFont.caption)
            }
            val providers = listOf("harness" to store.t("bgModelProviderHarness"), "openai" to store.t("bgModelProviderOpenAI"))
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
                HarnessModelInputWithMenu(
                    harness = draft.harness,
                    model = draft.model,
                    placeholder = store.t("bgModelModelPh"),
                    store = store,
                    onSelect = { nextH, nextM ->
                        if (nextH != draft.harness || nextM != draft.model) {
                            update(draft.copy(harness = nextH, model = nextM))
                        }
                    },
                    label = store.t("bgModelModel"),
                    title = store.t("bgModelModel"),
                    allowFollowParent = true,
                    followParentLabel = store.t("bgModelHarnessAuto"),
                )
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
                        OutlinedButton(onClick = { update(draft.copy(apiKey = "", clearApiKey = true)) }) {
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
                if (draft.provider == "openai" && onSaveOpenAI != null) {
                    Button(
                        onClick = onSaveOpenAI,
                        enabled = dirty && !saving && !testing,
                        colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                    ) {
                        if (saving) {
                            CircularProgressIndicator(modifier = Modifier.size(14.dp), strokeWidth = 2.dp, color = p.onAccent)
                            Spacer(Modifier.width(6.dp))
                        }
                        Text(store.t("save"), fontSize = PebbleFont.secondary)
                    }
                }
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
                    enabled = !testing && !saving && hasAnyValue,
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
                        enabled = !testing && !saving,
                    ) {
                        Text(store.t("bgModelClearBtn"), color = p.text, fontSize = PebbleFont.secondary)
                    }
                }
            }
            if (testMessage.isNotEmpty()) {
                Text(text = testMessage, color = if (testOk == true) p.sageInk else p.danger, fontSize = PebbleFont.caption)
            }
        }
    }
    SectionFooter(store.t("bgModelDesc"))
}
