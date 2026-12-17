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
import ai.pebble.android.data.ModelOptionChoice
import ai.pebble.android.data.ModelOptionDescriptor
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.errText
import ai.pebble.android.data.getModelCatalogIndex
import ai.pebble.android.data.resolveHarnessDefaultModel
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

private fun isThinkingOptionId(id: String): Boolean = id.trim().lowercase() in THINKING_OPTION_IDS

private fun ensureThinkingOptionDescriptors(descriptors: List<ModelOptionDescriptor>): List<ModelOptionDescriptor> =
    if (descriptors.any { isThinkingOptionId(it.id) }) descriptors else listOf(DEFAULT_THINKING_OPTION_DESCRIPTOR) + descriptors

private fun preserveThinkingOptionsForHarness(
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

    val initialHarness = remember(botId) {
        bot?.harness.orEmpty().trim().ifEmpty { store.settings?.defaultHarness.orEmpty().trim() }
    }
    val initialExplicitModel = remember(botId) {
        if (bot?.modelInherited == true) "" else bot?.model.orEmpty().trim()
    }
    val initialModelOptions = remember(botId) { normalizeModelOptions(bot?.modelOptions) }
    val initialPermMode = remember(botId) { store.clampPermissionMode(bot?.permissionMode, initialHarness) }
    val initialWorkspaceSandbox = remember(botId) { bot?.workspaceSandbox == true }

    var draftHarness by remember(botId) { mutableStateOf(initialHarness) }
    var draftModel by remember(botId) { mutableStateOf(initialExplicitModel) }
    var draftModelOptions by remember(botId) { mutableStateOf(initialModelOptions) }
    var draftPermMode by remember(botId) { mutableStateOf(initialPermMode) }
    var draftWorkspaceSandbox by remember(botId) { mutableStateOf(initialWorkspaceSandbox) }
    var draftAutoRotate by remember(botId) { mutableStateOf(resolvedAutoRotateFor(initialHarness)) }
    var userTouchedAutoRotate by remember(botId) { mutableStateOf(false) }
    var saving by remember(botId) { mutableStateOf(false) }
    var err by remember(botId) { mutableStateOf("") }
    var permMenuOpen by remember(botId) { mutableStateOf(false) }
    var openOptionMenuId by remember(botId) { mutableStateOf<String?>(null) }

    LaunchedEffect(Unit) {
        if (store.settings == null) runCatching { store.loadSettings() }
    }
    LaunchedEffect(store.settings) {
        if (draftHarness.isEmpty()) {
            val resolved = bot?.harness.orEmpty().trim()
                .ifEmpty { store.settings?.defaultHarness.orEmpty().trim() }
                .ifEmpty { installedHarnessList(store).firstOrNull()?.id.orEmpty() }
            if (resolved.isNotEmpty()) {
                draftHarness = resolved
                draftPermMode = store.clampPermissionMode(draftPermMode, resolved)
                if (!userTouchedAutoRotate) {
                    draftAutoRotate = resolvedAutoRotateFor(resolved)
                }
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
    val draftCatalogIndex = remember(store.models[draftHarness], store.modelNames[draftHarness], store.modelsGeneration, draftHarness) {
        getModelCatalogIndex(store.models[draftHarness], store.modelNames[draftHarness])
    }
    val effectiveDraftModel = draftModel.ifEmpty { resolveHarnessDefaultModel(draftHarness, store.settings) }
    val activeThinkingMatch = remember(draftCatalogIndex, effectiveDraftModel) {
        draftCatalogIndex.match(effectiveDraftModel)?.takeIf { it.group.hasVariants }
    }
    val draftHarnessInfo = store.settings?.harnesses?.firstOrNull { it.id == draftHarness }
    val resolvedOptionDescriptors = remember(draftHarnessInfo) {
        ensureThinkingOptionDescriptors(draftHarnessInfo?.modelOptions.orEmpty())
    }
    val visibleOptionDescriptors = remember(resolvedOptionDescriptors, activeThinkingMatch) {
        resolvedOptionDescriptors.filter { !(activeThinkingMatch != null && isThinkingOptionId(it.id)) }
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

    fun save() {
        if (saving) return
        if (!hasChanges) { onDismiss(); return }
        err = ""
        saving = true
        scope.launch {
            try {
                if (pendingPatch.isNotEmpty()) {
                    if (onCustomSave != null) {
                        onCustomSave(pendingPatch)
                    } else {
                        store.updateBot(botId, pendingPatch)
                    }
                }
                if (autoRotateChanged) {
                    val nextMap = store.settings?.sessionContext?.harnessAutoRotate.orEmpty().toMutableMap()
                    nextMap[draftHarness.trim()] = draftAutoRotate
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
                                    onClick = { draftModelOptions = draftModelOptions - opt.id; openOptionMenuId = null },
                                )
                                opt.choices.orEmpty().forEach { choice ->
                                    val active = curVal == choice.value
                                    DropdownMenuItem(
                                        text = { Text(text = optionChoiceLabel(choice, thinkingOpt), color = p.text, fontSize = PebbleFont.body, fontWeight = if (active) FontWeight.SemiBold else FontWeight.Normal) },
                                        trailingIcon = if (active) {
                                            { Icon(painter = painterResource(PebbleIcons.Check), contentDescription = null, tint = pal.accent, modifier = Modifier.size(16.dp)) }
                                        } else { null },
                                        onClick = { draftModelOptions = draftModelOptions + (opt.id to choice.value); openOptionMenuId = null },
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
                                    onClick = { draftPermMode = mode; permMenuOpen = false },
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
                        onCheckedChange = { draftWorkspaceSandbox = it },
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
            if (nextH != draftHarness) {
                val nextDescs = store.settings?.harnesses?.firstOrNull { it.id == nextH }?.modelOptions.orEmpty()
                draftModelOptions = preserveThinkingOptionsForHarness(draftModelOptions, nextDescs)
                userTouchedAutoRotate = false
                draftAutoRotate = resolvedAutoRotateFor(nextH)
            }
            draftHarness = nextH
            draftModel = nextM
            draftPermMode = store.clampPermissionMode(draftPermMode, nextH)
            if (!store.supportsNativeSandbox(nextH)) {
                draftWorkspaceSandbox = false
            }
        },
        onSelectHarnessModel = { finalH, finalM ->
            if (finalH != draftHarness) {
                val nextDescs = store.settings?.harnesses?.firstOrNull { it.id == finalH }?.modelOptions.orEmpty()
                draftModelOptions = preserveThinkingOptionsForHarness(draftModelOptions, nextDescs)
                userTouchedAutoRotate = false
                draftAutoRotate = resolvedAutoRotateFor(finalH)
            }
            draftHarness = finalH
            draftModel = finalM
            save()
        },
        headerOptions = optionsSlot,
    )
}
