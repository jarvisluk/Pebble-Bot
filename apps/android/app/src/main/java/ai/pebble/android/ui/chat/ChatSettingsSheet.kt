package ai.pebble.android.ui.chat

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.HarnessInfo
import ai.pebble.android.data.MatchedModelVariant
import ai.pebble.android.data.ModelOptionChoice
import ai.pebble.android.data.ModelOptionDescriptor
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.SettingsData
import ai.pebble.android.data.errText
import ai.pebble.android.data.getModelCatalogIndex
import ai.pebble.android.data.resolveActiveThinkingMatch
import ai.pebble.android.data.resolveEffectiveHarnessDefaultModel
import ai.pebble.android.ui.settings.ModelPickerSheet
import ai.pebble.android.ui.settings.installedHarnessList
import ai.pebble.android.ui.theme.BotAccent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.PebbleSwitch
import kotlinx.coroutines.launch

private val THINKING_OPTION_IDS = setOf("effort", "thought_level", "reasoning_effort", "thinking_level", "thinking")
private val KNOWN_THINKING_LEVELS = setOf("off", "minimal", "low", "medium", "high", "xhigh", "max")
private val DEFAULT_THINKING_LEVEL_ORDER = listOf("off", "minimal", "low", "medium", "high", "xhigh", "max")
private val DEFAULT_THINKING_OPTION_DESCRIPTOR = ModelOptionDescriptor(
    id = "effort",
    label = "Thinking level",
    kind = "select",
    choices = DEFAULT_THINKING_LEVEL_ORDER.map { ModelOptionChoice(value = it) },
)

internal fun isThinkingOptionId(id: String): Boolean = id.trim().lowercase() in THINKING_OPTION_IDS

internal fun ensureThinkingOptionDescriptors(descriptors: List<ModelOptionDescriptor>): List<ModelOptionDescriptor> {
    var seenThinking = false
    val out = ArrayList<ModelOptionDescriptor>(descriptors.size + 1)
    for (i in 0 until descriptors.size) {
        val desc = descriptors[i]
        if (isThinkingOptionId(desc.id)) {
            if (!seenThinking) {
                seenThinking = true
                out.add(desc)
            }
        } else {
            out.add(desc)
        }
    }
    if (!seenThinking) {
        out.add(0, DEFAULT_THINKING_OPTION_DESCRIPTOR)
    }
    return out
}

internal fun resolveVisibleOptionDescriptors(
    descriptors: List<ModelOptionDescriptor>,
    activeThinkingMatch: MatchedModelVariant?,
): List<ModelOptionDescriptor> {
    val ensured = ensureThinkingOptionDescriptors(descriptors)
    return if (activeThinkingMatch != null) {
        ensured.filter { !isThinkingOptionId(it.id) }
    } else {
        ensured
    }
}

internal data class ChatSettingsInitialSeed(
    val harness: String,
    val explicitModel: String,
    val fallbackModel: String,
    val modelOptions: Map<String, String>,
    val workspaceSandbox: Boolean,
)

internal fun resolveInitialChatSettingsSeed(bot: BotStatus?, settings: SettingsData?): ChatSettingsInitialSeed {
    val harness = bot?.harness.orEmpty().trim()
        .ifEmpty { settings?.defaultHarness.orEmpty().trim() }
        .ifEmpty { settings?.harnesses.orEmpty().firstOrNull { it.isAvailableInMesh }?.id.orEmpty() }
    val explicitModel = if (bot?.modelInherited == true) "" else bot?.model.orEmpty().trim()
    val fallbackModel = bot?.model.orEmpty().trim()
    return ChatSettingsInitialSeed(
        harness = harness,
        explicitModel = explicitModel,
        fallbackModel = fallbackModel,
        modelOptions = normalizeModelOptions(bot?.modelOptions),
        workspaceSandbox = bot?.workspaceSandbox == true,
    )
}

internal fun preserveThinkingOptionsForHarness(
    prevOptions: Map<String, String>,
    nextDescriptors: List<ModelOptionDescriptor>,
): Map<String, String> {
    val activeLevel = prevOptions.entries.firstOrNull { (k, v) -> isThinkingOptionId(k) && v.trim().isNotEmpty() }?.value?.trim().orEmpty()
    if (activeLevel.isEmpty()) return emptyMap()
    val targetDesc = ensureThinkingOptionDescriptors(nextDescriptors).firstOrNull { isThinkingOptionId(it.id) } ?: DEFAULT_THINKING_OPTION_DESCRIPTOR
    val choices = targetDesc.choices.orEmpty()
    if (choices.isNotEmpty()) {
        val matched = choices.firstOrNull { it.value.equals(activeLevel, ignoreCase = true) } ?: return emptyMap()
        return mapOf(targetDesc.id to matched.value)
    }
    return mapOf(targetDesc.id to activeLevel)
}

private fun normalizeModelOptions(opts: Map<String, String>?): Map<String, String> =
    opts.orEmpty().entries.mapNotNull { (k, v) ->
        val nk = k.trim()
        val nv = v.trim()
        if (nk.isNotEmpty() && nv.isNotEmpty()) nk to nv else null
    }.toMap()

internal fun buildChatSettingsPatch(
    currentHarness: String,
    currentExplicitModel: String,
    currentPermMode: String,
    nextHarness: String,
    nextModel: String,
    nextPermMode: String,
    currentWorkspaceSandbox: Boolean = false,
    nextWorkspaceSandbox: Boolean = currentWorkspaceSandbox,
    currentModelOptions: Map<String, String> = emptyMap(),
    nextModelOptions: Map<String, String> = currentModelOptions,
): Map<String, Any?> {
    val payload = mutableMapOf<String, Any?>()
    val hCur = currentHarness.trim()
    val hNext = nextHarness.trim()
    val mCur = currentExplicitModel.trim()
    val mNext = nextModel.trim()
    val pCur = currentPermMode.trim()
    val pNext = nextPermMode.trim()
    val oCur = normalizeModelOptions(currentModelOptions)
    val oNext = normalizeModelOptions(nextModelOptions)
    val harnessChanged = hNext.isNotEmpty() && hNext != hCur
    if (harnessChanged) { payload["harness"] = hNext }
    if (mNext != mCur) { payload["model"] = mNext }
    if ((harnessChanged && oNext.isNotEmpty()) || (!harnessChanged && oNext != oCur)) { payload["modelOptions"] = oNext }
    if (pNext.isNotEmpty() && pNext != pCur) { payload["permissionMode"] = pNext }
    if (nextWorkspaceSandbox != currentWorkspaceSandbox) { payload["workspaceSandbox"] = nextWorkspaceSandbox }
    return payload
}

@Composable
internal fun ChatSettingsSheet(
    store: PebbleStore,
    botId: String,
    bot: BotStatus?,
    pal: BotAccent,
    onDismiss: () -> Unit,
    onCustomSave: (suspend (Map<String, Any?>) -> Unit)? = null,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    fun resolvedAutoRotateFor(h: String): Boolean {
        val k = h.trim()
        if (k.isNotEmpty()) {
            store.settings?.sessionContext?.harnessAutoRotate?.get(k)?.let { return it }
        }
        return store.settings?.sessionContext?.autoRotate == true
    }

    val initialSeed = remember(
        botId,
        bot?.harness,
        bot?.model,
        bot?.modelInherited,
        bot?.modelOptions,
        bot?.workspaceSandbox,
        store.settings,
    ) {
        resolveInitialChatSettingsSeed(bot, store.settings)
    }
    val initialHarness = initialSeed.harness
    val initialExplicitModel = initialSeed.explicitModel
    val initialFallbackModel = initialSeed.fallbackModel
    val initialModelOptions = initialSeed.modelOptions
    val initialPermMode = remember(botId, bot?.permissionMode, initialHarness, store.settings) {
        store.clampPermissionMode(bot?.permissionMode, initialHarness)
    }
    val initialWorkspaceSandbox = initialSeed.workspaceSandbox

    var draftHarness by remember(botId) { mutableStateOf(initialHarness) }
    var draftModel by remember(botId) { mutableStateOf(initialExplicitModel) }
    var draftModelOptions by remember(botId) { mutableStateOf(initialModelOptions) }
    var draftPermMode by remember(botId) { mutableStateOf(initialPermMode) }
    var draftWorkspaceSandbox by remember(botId) { mutableStateOf(initialWorkspaceSandbox) }
    var draftAutoRotate by remember(botId) { mutableStateOf(resolvedAutoRotateFor(initialHarness)) }
    var userTouchedDraft by remember(botId) { mutableStateOf(false) }
    var userTouchedAutoRotate by remember(botId) { mutableStateOf(false) }
    var saving by remember(botId) { mutableStateOf(false) }
    var err by remember(botId) { mutableStateOf("") }
    var permMenuOpen by remember(botId) { mutableStateOf(false) }
    var openOptionMenuId by remember(botId) { mutableStateOf<String?>(null) }

    LaunchedEffect(Unit) {
        if (store.settings == null) runCatching { store.loadSettings() }
    }
    LaunchedEffect(initialSeed, initialPermMode, store.settings) {
        if (!userTouchedDraft) {
            if (draftHarness != initialSeed.harness) draftHarness = initialSeed.harness
            if (draftModel != initialSeed.explicitModel) draftModel = initialSeed.explicitModel
            if (draftModelOptions != initialSeed.modelOptions) draftModelOptions = initialSeed.modelOptions
            if (draftPermMode != initialPermMode) draftPermMode = initialPermMode
            if (draftWorkspaceSandbox != initialSeed.workspaceSandbox) draftWorkspaceSandbox = initialSeed.workspaceSandbox
            if (!userTouchedAutoRotate && store.settings != null) {
                draftAutoRotate = resolvedAutoRotateFor(initialSeed.harness)
            }
        }
    }
    LaunchedEffect(store.settings, draftHarness) {
        if (!userTouchedAutoRotate && store.settings != null) {
            draftAutoRotate = resolvedAutoRotateFor(draftHarness)
        }
    }

    val installed = remember(store.settings?.harnesses) { installedHarnessList(store) }
    val harnesses = remember(installed, store.settings?.harnesses, initialHarness, draftHarness) {
        buildList {
            val seen = mutableSetOf<String>()
            fun addUnique(h: HarnessInfo) { if (h.id.isNotEmpty() && seen.add(h.id)) add(h) }
            val topId = initialHarness.ifEmpty { draftHarness }
            if (topId.isNotEmpty()) {
                val topInfo = installed.firstOrNull { it.id == topId }
                    ?: store.settings?.harnesses?.firstOrNull { it.id == topId }
                    ?: HarnessInfo(id = topId, label = topId)
                addUnique(topInfo)
            }
            installed.forEach(::addUnique)
        }
    }

    val supportedModes = store.supportedPermissionModes(draftHarness)
    val effectiveDraftPerm = store.clampPermissionMode(draftPermMode, draftHarness)
    val effectiveFallbackDefaultModel = remember(draftHarness, initialHarness, initialFallbackModel, store.settings) {
        val fallback = if (draftHarness == initialHarness) initialFallbackModel else ""
        resolveEffectiveHarnessDefaultModel(draftHarness, store.settings, fallback)
    }
    val activeThinkingMatch = remember(harnesses, draftHarness, draftModel, effectiveFallbackDefaultModel, store.settings, store.modelsGeneration) {
        resolveActiveThinkingMatch(
            draftHarness = draftHarness,
            draftModel = draftModel,
            orderedHarnesses = harnesses,
            allowDefault = true,
            unifiedHarnessMode = true,
            defaultModelRaw = effectiveFallbackDefaultModel,
            settings = store.settings,
            catalogIndexFor = { hId -> getModelCatalogIndex(store.models[hId], store.modelNames[hId]) },
        )
    }
    val draftHarnessInfo = store.settings?.harnesses?.firstOrNull { it.id == draftHarness }
    val resolvedOptionDescriptors = remember(draftHarnessInfo) {
        ensureThinkingOptionDescriptors(draftHarnessInfo?.modelOptions.orEmpty())
    }
    val visibleOptionDescriptors = remember(draftHarnessInfo, activeThinkingMatch) {
        resolveVisibleOptionDescriptors(draftHarnessInfo?.modelOptions.orEmpty(), activeThinkingMatch)
    }
    val activeDraftThinkingLevel = remember(draftModelOptions, resolvedOptionDescriptors) {
        resolvedOptionDescriptors.firstOrNull { isThinkingOptionId(it.id) }?.let { draftModelOptions[it.id]?.trim()?.takeIf { v -> v.isNotEmpty() } }
            ?: draftModelOptions.entries.firstOrNull { (k, v) -> isThinkingOptionId(k) && v.trim().isNotEmpty() }?.value?.trim().orEmpty()
    }
    fun optionLabel(opt: ModelOptionDescriptor): String {
        val key = "modelOption_${opt.id}"
        val tr = store.t(key)
        if (tr != key) return tr
        if (isThinkingOptionId(opt.id)) return store.t("thinkingLevel")
        return opt.label?.takeIf { it.isNotBlank() } ?: opt.id
    }
    fun optionChoiceLabel(choice: ModelOptionChoice, thinking: Boolean): String {
        if (thinking) {
            val low = choice.value.trim().lowercase()
            if (low in KNOWN_THINKING_LEVELS) return store.t("thinkingLevel_$low")
        }
        return choice.label?.takeIf { it.isNotBlank() } ?: choice.value
    }

    val showSandboxOption = onCustomSave == null
    val showAutoRotateOption = onCustomSave == null && draftHarness.isNotEmpty()
    val sandboxSupported = store.supportsNativeSandbox(draftHarness)
    val effectiveDraftSandbox = if (sandboxSupported) draftWorkspaceSandbox else false

    val currentBotHarness = bot?.harness.orEmpty().trim()
    val currentBotExplicitModel = if (bot?.modelInherited == true) "" else bot?.model.orEmpty().trim()
    val currentBotPermMode = store.clampPermissionMode(bot?.permissionMode, currentBotHarness.ifEmpty { draftHarness })
    val currentBotWorkspaceSandbox = bot?.workspaceSandbox == true
    val currentBotModelOptions = normalizeModelOptions(bot?.modelOptions)

    val pendingPatch = buildChatSettingsPatch(
        currentHarness = currentBotHarness,
        currentExplicitModel = currentBotExplicitModel,
        currentPermMode = currentBotPermMode,
        nextHarness = draftHarness,
        nextModel = draftModel,
        nextPermMode = effectiveDraftPerm,
        currentWorkspaceSandbox = currentBotWorkspaceSandbox,
        nextWorkspaceSandbox = if (showSandboxOption) effectiveDraftSandbox else currentBotWorkspaceSandbox,
        currentModelOptions = currentBotModelOptions,
        nextModelOptions = draftModelOptions,
    )
    val origAutoRotate = resolvedAutoRotateFor(draftHarness)
    val autoRotateChanged = showAutoRotateOption && userTouchedAutoRotate && draftAutoRotate != origAutoRotate
    val hasChanges = pendingPatch.isNotEmpty() || autoRotateChanged

    fun save(
        finalHarness: String = draftHarness,
        finalModel: String = draftModel,
        finalOptions: Map<String, String> = draftModelOptions,
        finalPerm: String = effectiveDraftPerm,
        finalSandbox: Boolean = effectiveDraftSandbox,
        finalAutoRotate: Boolean = draftAutoRotate,
        finalAutoRotateTouched: Boolean = userTouchedAutoRotate,
    ) {
        if (saving) return
        val cleanH = finalHarness.trim()
        val cleanM = finalModel.trim()
        val clampedPerm = store.clampPermissionMode(finalPerm, cleanH)
        val effectiveSandbox = if (store.supportsNativeSandbox(cleanH)) finalSandbox else false
        val patch = buildChatSettingsPatch(
            currentHarness = currentBotHarness,
            currentExplicitModel = currentBotExplicitModel,
            currentPermMode = currentBotPermMode,
            nextHarness = cleanH,
            nextModel = cleanM,
            nextPermMode = clampedPerm,
            currentWorkspaceSandbox = currentBotWorkspaceSandbox,
            nextWorkspaceSandbox = if (showSandboxOption) effectiveSandbox else currentBotWorkspaceSandbox,
            currentModelOptions = currentBotModelOptions,
            nextModelOptions = finalOptions,
        )
        val autoRotateDirty = onCustomSave == null &&
            cleanH.isNotEmpty() &&
            finalAutoRotateTouched &&
            finalAutoRotate != resolvedAutoRotateFor(cleanH)
        if (patch.isEmpty() && !autoRotateDirty) { onDismiss(); return }
        err = ""
        saving = true
        scope.launch {
            try {
                if (patch.isNotEmpty()) {
                    if (onCustomSave != null) {
                        onCustomSave(patch)
                    } else {
                        store.updateBot(botId, patch)
                    }
                }
                if (autoRotateDirty) {
                    val nextMap = store.settings?.sessionContext?.harnessAutoRotate.orEmpty().toMutableMap()
                    nextMap[cleanH] = finalAutoRotate
                    store.saveSessionContextPatch(mapOf("harnessAutoRotate" to nextMap))
                }
                onDismiss()
            } catch (e: Throwable) {
                err = errText(e, store.t("updateFailed"))
            } finally {
                saving = false
            }
        }
    }

    val optionsSlot: (@Composable () -> Unit)? = if (visibleOptionDescriptors.isNotEmpty() || supportedModes.size > 1 || showSandboxOption || showAutoRotateOption) {
        {
            var hasPrevOpt = false
            visibleOptionDescriptors.forEach { opt ->
                if (hasPrevOpt) {
                    HorizontalDivider(modifier = Modifier.padding(horizontal = 16.dp), thickness = 0.5.dp, color = p.s2)
                }
                val lbl = optionLabel(opt)
                if (opt.kind == "boolean") {
                    val checked = draftModelOptions[opt.id]?.lowercase() == "true"
                    Row(
                        modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 10.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        Text(text = lbl, color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                        PebbleSwitch(
                            checked = checked,
                            enabled = !saving,
                            onCheckedChange = { on ->
                                userTouchedDraft = true
                                draftModelOptions = if (on) draftModelOptions + (opt.id to "true") else draftModelOptions - opt.id
                            },
                        )
                    }
                } else {
                    val thinkingOpt = isThinkingOptionId(opt.id)
                    val curVal = draftModelOptions[opt.id].orEmpty()
                    val curChoice = opt.choices.orEmpty().firstOrNull { it.value == curVal }
                    val curLabel = if (curVal.isEmpty()) store.t("defaultModelLabel") else if (curChoice != null) optionChoiceLabel(curChoice, thinkingOpt) else curVal
                    Row(
                        modifier = Modifier.fillMaxWidth().padding(start = 16.dp, end = 6.dp, top = 4.dp, bottom = 4.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Text(text = lbl, color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                        Box {
                            TextButton(onClick = { openOptionMenuId = opt.id }, contentPadding = PaddingValues(horizontal = 8.dp, vertical = 4.dp)) {
                                Text(text = curLabel, color = p.text2, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium)
                                Spacer(Modifier.width(2.dp))
                                Icon(painter = painterResource(PebbleIcons.ExpandMore), contentDescription = lbl, tint = p.mute, modifier = Modifier.size(16.dp))
                            }
                            DropdownMenu(expanded = openOptionMenuId == opt.id, onDismissRequest = { openOptionMenuId = null }, containerColor = p.card) {
                                DropdownMenuItem(
                                    text = { Text(text = store.t("defaultModelLabel"), color = p.text, fontSize = PebbleFont.body, fontWeight = if (curVal.isEmpty()) FontWeight.SemiBold else FontWeight.Normal) },
                                    trailingIcon = if (curVal.isEmpty()) {
                                        { Icon(painter = painterResource(PebbleIcons.Check), contentDescription = null, tint = pal.accent, modifier = Modifier.size(16.dp)) }
                                    } else { null },
                                    onClick = { userTouchedDraft = true; draftModelOptions = draftModelOptions - opt.id; openOptionMenuId = null },
                                )
                                opt.choices.orEmpty().forEach { choice ->
                                    val active = curVal == choice.value
                                    DropdownMenuItem(
                                        text = { Text(text = optionChoiceLabel(choice, thinkingOpt), color = p.text, fontSize = PebbleFont.body, fontWeight = if (active) FontWeight.SemiBold else FontWeight.Normal) },
                                        trailingIcon = if (active) {
                                            { Icon(painter = painterResource(PebbleIcons.Check), contentDescription = null, tint = pal.accent, modifier = Modifier.size(16.dp)) }
                                        } else { null },
                                        onClick = { userTouchedDraft = true; draftModelOptions = draftModelOptions + (opt.id to choice.value); openOptionMenuId = null },
                                    )
                                }
                            }
                        }
                    }
                }
                hasPrevOpt = true
            }
            if (supportedModes.size > 1) {
                if (hasPrevOpt) {
                    HorizontalDivider(modifier = Modifier.padding(horizontal = 16.dp), thickness = 0.5.dp, color = p.s2)
                }
                Row(
                    modifier = Modifier.fillMaxWidth().padding(start = 16.dp, end = 6.dp, top = 4.dp, bottom = 4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(text = store.t("permMode"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                    Box {
                        TextButton(onClick = { permMenuOpen = true }, contentPadding = PaddingValues(horizontal = 8.dp, vertical = 4.dp)) {
                            Text(
                                text = store.t("permMode_$effectiveDraftPerm"),
                                color = if (effectiveDraftPerm == "plan") p.lilacInk else p.text2,
                                fontSize = PebbleFont.secondary,
                                fontWeight = FontWeight.Medium,
                            )
                            Spacer(Modifier.width(2.dp))
                            Icon(painter = painterResource(PebbleIcons.ExpandMore), contentDescription = store.t("permMode"), tint = p.mute, modifier = Modifier.size(16.dp))
                        }
                        DropdownMenu(expanded = permMenuOpen, onDismissRequest = { permMenuOpen = false }, containerColor = p.card) {
                            supportedModes.forEach { mode ->
                                val active = effectiveDraftPerm == mode
                                DropdownMenuItem(
                                    text = {
                                        Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                            Text(text = store.t("permMode_$mode"), color = p.text, fontSize = PebbleFont.body, fontWeight = if (active) FontWeight.SemiBold else FontWeight.Normal)
                                            Text(text = store.t("permDesc_$mode"), color = p.mute, fontSize = PebbleFont.caption, maxLines = 2, overflow = TextOverflow.Ellipsis)
                                        }
                                    },
                                    trailingIcon = if (active) {
                                        { Icon(painter = painterResource(PebbleIcons.Check), contentDescription = null, tint = pal.accent, modifier = Modifier.size(16.dp)) }
                                    } else { null },
                                    onClick = { userTouchedDraft = true; draftPermMode = mode; permMenuOpen = false },
                                )
                            }
                        }
                    }
                }
                hasPrevOpt = true
            }
            if (showSandboxOption) {
                if (hasPrevOpt) {
                    HorizontalDivider(modifier = Modifier.padding(horizontal = 16.dp), thickness = 0.5.dp, color = p.s2)
                }
                Row(
                    modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 10.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Text(text = store.t("botWorkspaceSandbox"), color = if (sandboxSupported) p.text else p.mute, fontSize = PebbleFont.body)
                        Text(
                            text = store.t(if (sandboxSupported) "botWorkspaceSandboxHint" else "botWorkspaceSandboxUnsupported"),
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                        )
                    }
                    PebbleSwitch(
                        checked = effectiveDraftSandbox,
                        enabled = sandboxSupported,
                        onCheckedChange = { userTouchedDraft = true; draftWorkspaceSandbox = it },
                    )
                }
                hasPrevOpt = true
            }
            if (showAutoRotateOption) {
                if (hasPrevOpt) {
                    HorizontalDivider(modifier = Modifier.padding(horizontal = 16.dp), thickness = 0.5.dp, color = p.s2)
                }
                val hLabel = draftHarnessInfo?.title ?: draftHarness
                Row(
                    modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 10.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Text(text = store.t("harnessAutoRotate"), color = p.text, fontSize = PebbleFont.body)
                        Text(
                            text = store.t("harnessAutoRotateHint", mapOf("harness" to hLabel)),
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                        )
                    }
                    PebbleSwitch(
                        checked = draftAutoRotate,
                        enabled = !saving,
                        onCheckedChange = {
                            userTouchedAutoRotate = true
                            draftAutoRotate = it
                        },
                    )
                }
            }
        }
    } else null

    ModelPickerSheet(
        store = store,
        title = store.t("chatSettings"),
        harnesses = harnesses,
        initialHarness = initialHarness,
        currentModel = initialExplicitModel,
        allowDefault = true,
        defaultModelRaw = effectiveFallbackDefaultModel,
        unifiedHarnessMode = true,
        accentColor = pal.accent,
        loading = saving,
        externalError = err,
        autoDismiss = false,
        hasExternalChanges = hasChanges,
        preferredThinkingLevel = activeDraftThinkingLevel,
        doneTestTag = "chatSettings.done",
        searchTestTag = "chatSettings.search",
        onDismiss = onDismiss,
        onDraftChange = { nextH, nextM ->
            userTouchedDraft = true
            val cleanH = nextH.trim()
            val cleanM = nextM.trim()
            if (cleanH != draftHarness) {
                openOptionMenuId = null
                permMenuOpen = false
                val nextDescs = store.settings?.harnesses?.firstOrNull { it.id == cleanH }?.modelOptions.orEmpty()
                draftModelOptions = preserveThinkingOptionsForHarness(draftModelOptions, nextDescs)
                userTouchedAutoRotate = false
                draftAutoRotate = resolvedAutoRotateFor(cleanH)
            }
            draftHarness = cleanH
            draftModel = cleanM
            draftPermMode = store.clampPermissionMode(draftPermMode, cleanH)
            if (!store.supportsNativeSandbox(cleanH)) {
                draftWorkspaceSandbox = false
            }
        },
        onSelectHarnessModel = { finalH, finalM ->
            userTouchedDraft = true
            val cleanH = finalH.trim()
            val cleanM = finalM.trim()
            var nextOptions = draftModelOptions
            var nextAutoRotate = draftAutoRotate
            var nextAutoRotateTouched = userTouchedAutoRotate
            if (cleanH != draftHarness) {
                openOptionMenuId = null
                permMenuOpen = false
                val nextDescs = store.settings?.harnesses?.firstOrNull { it.id == cleanH }?.modelOptions.orEmpty()
                nextOptions = preserveThinkingOptionsForHarness(draftModelOptions, nextDescs)
                nextAutoRotateTouched = false
                nextAutoRotate = resolvedAutoRotateFor(cleanH)
                draftModelOptions = nextOptions
                userTouchedAutoRotate = false
                draftAutoRotate = nextAutoRotate
            }
            val nextPerm = store.clampPermissionMode(draftPermMode, cleanH)
            val nextSandbox = if (store.supportsNativeSandbox(cleanH)) draftWorkspaceSandbox else false
            draftHarness = cleanH
            draftModel = cleanM
            draftPermMode = nextPerm
            draftWorkspaceSandbox = nextSandbox
            save(
                finalHarness = cleanH,
                finalModel = cleanM,
                finalOptions = nextOptions,
                finalPerm = nextPerm,
                finalSandbox = nextSandbox,
                finalAutoRotate = nextAutoRotate,
                finalAutoRotateTouched = nextAutoRotateTouched,
            )
        },
        headerOptions = optionsSlot,
    )
}
