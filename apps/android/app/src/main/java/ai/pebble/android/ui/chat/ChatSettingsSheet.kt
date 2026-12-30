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
import androidx.compose.foundation.layout.widthIn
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
import ai.pebble.android.data.formatFollowGlobalSummary
import ai.pebble.android.data.formatThinkingLevelLabel
import ai.pebble.android.data.getModelCatalogIndex
import ai.pebble.android.data.isThinkingOptionIdCanonical
import ai.pebble.android.data.resolveActiveThinkingMatch
import ai.pebble.android.data.resolveActiveThinkingOption
import ai.pebble.android.data.resolveEffectiveBotHarness
import ai.pebble.android.data.resolveEffectiveHarnessDefaultModel
import ai.pebble.android.data.resolveExplicitBotHarness
import ai.pebble.android.data.resolveMatchedOptionChoice
import ai.pebble.android.ui.settings.ModelPickerSheet
import ai.pebble.android.ui.settings.installedHarnessList
import ai.pebble.android.ui.theme.BotAccent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.PebbleSwitch
import kotlinx.coroutines.launch

private val DEFAULT_THINKING_LEVEL_ORDER = listOf("off", "minimal", "low", "medium", "high", "xhigh", "max")
private val DEFAULT_THINKING_OPTION_DESCRIPTOR = ModelOptionDescriptor(
    id = "effort",
    label = "Thinking level",
    kind = "select",
    choices = DEFAULT_THINKING_LEVEL_ORDER.map { ModelOptionChoice(value = it) },
)

internal fun isThinkingOptionId(id: String): Boolean = isThinkingOptionIdCanonical(id)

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

internal fun resolveInitialChatSettingsSeed(
    bot: BotStatus?,
    settings: SettingsData?,
    allowFollowGlobalHarness: Boolean = false,
): ChatSettingsInitialSeed {
    val harness = if (allowFollowGlobalHarness) {
        resolveExplicitBotHarness(bot)
    } else {
        bot?.harness.orEmpty().trim()
            .ifEmpty { settings?.defaultHarness.orEmpty().trim() }
            .ifEmpty { settings?.harnesses.orEmpty().firstOrNull { it.isAvailableInMesh }?.id.orEmpty() }
    }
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
    val activeLevel = resolveActiveThinkingOption(prevOptions).orEmpty()
    if (activeLevel.isEmpty()) return emptyMap()
    val targetDesc = ensureThinkingOptionDescriptors(nextDescriptors).firstOrNull { isThinkingOptionId(it.id) } ?: DEFAULT_THINKING_OPTION_DESCRIPTOR
    val choices = targetDesc.effectiveChoices
    if (choices.isNotEmpty()) {
        val matched = resolveMatchedOptionChoice(activeLevel, choices, isThinking = true) ?: return emptyMap()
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
    allowEmptyPermMode: Boolean = true,
    allowEmptyHarness: Boolean = false,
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
    val harnessChanged = hNext != hCur && (allowEmptyHarness || hNext.isNotEmpty())
    if (harnessChanged) { payload["harness"] = hNext }
    if (mNext != mCur) { payload["model"] = mNext }
    if ((harnessChanged && oNext.isNotEmpty()) || (!harnessChanged && oNext != oCur)) { payload["modelOptions"] = oNext }
    if (pNext != pCur && (allowEmptyPermMode || pNext.isNotEmpty())) { payload["permissionMode"] = pNext }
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
    allowFollowGlobalPermMode: Boolean = onCustomSave == null,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()

    val allowFollowGlobalHarness = allowFollowGlobalPermMode
    val initialSeed = remember(
        botId,
        bot?.harness,
        bot?.harnessInherited,
        bot?.model,
        bot?.modelInherited,
        bot?.modelOptions,
        bot?.workspaceSandbox,
        store.settings,
        allowFollowGlobalHarness,
    ) {
        resolveInitialChatSettingsSeed(bot, store.settings, allowFollowGlobalHarness = allowFollowGlobalHarness)
    }
    val initialHarness = initialSeed.harness
    val initialEffectiveHarness = remember(bot, store.settings) {
        resolveEffectiveBotHarness(bot, store.settings)
            .ifEmpty { store.settings?.harnesses.orEmpty().firstOrNull { it.isAvailableInMesh }?.id.orEmpty() }
    }
    val initialExplicitModel = initialSeed.explicitModel
    val initialFallbackModel = initialSeed.fallbackModel
    val initialModelOptions = initialSeed.modelOptions
    val initialPermMode = remember(
        botId,
        bot?.permissionMode,
        bot?.permissionModeInherited,
        initialEffectiveHarness,
        store.settings,
        allowFollowGlobalPermMode,
    ) {
        if (allowFollowGlobalPermMode) {
            store.clampBotPermissionModeSelection(store.resolveExplicitBotPermissionMode(bot), initialEffectiveHarness)
        } else {
            store.clampPermissionMode(bot?.permissionMode, initialEffectiveHarness)
        }
    }
    val initialWorkspaceSandbox = initialSeed.workspaceSandbox

    var draftHarness by remember(botId) { mutableStateOf(initialHarness) }
    var draftModel by remember(botId) { mutableStateOf(initialExplicitModel) }
    var draftModelOptions by remember(botId) { mutableStateOf(initialModelOptions) }
    var draftPermMode by remember(botId) { mutableStateOf(initialPermMode) }
    var draftWorkspaceSandbox by remember(botId) { mutableStateOf(initialWorkspaceSandbox) }
    var userTouchedDraft by remember(botId) { mutableStateOf(false) }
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
        }
    }

    val installed = remember(store.settings?.harnesses) { installedHarnessList(store) }
    val harnesses = remember(installed, store.settings?.harnesses, initialHarness, initialEffectiveHarness, draftHarness) {
        buildList {
            val seen = mutableSetOf<String>()
            fun addUnique(h: HarnessInfo) { if (h.id.isNotEmpty() && seen.add(h.id)) add(h) }
            val topId = initialHarness.ifEmpty { initialEffectiveHarness }.ifEmpty { draftHarness }
            if (topId.isNotEmpty()) {
                val topInfo = installed.firstOrNull { it.id == topId }
                    ?: store.settings?.harnesses?.firstOrNull { it.id == topId }
                    ?: HarnessInfo(id = topId, label = topId)
                addUnique(topInfo)
            }
            installed.forEach(::addUnique)
        }
    }
    val effectiveDraftHarness = draftHarness.trim()
        .ifEmpty { store.settings?.defaultHarness.orEmpty().trim() }
        .ifEmpty { initialEffectiveHarness }
    val globalFollowSummary = remember(store.settings, store.modelsGeneration, store.langRevision) {
        formatFollowGlobalSummary(store.settings, store.models, store.modelNames, store::t)
    }

    val supportedModes = store.supportedPermissionModes(effectiveDraftHarness)
    val effectiveDraftPerm = if (allowFollowGlobalPermMode) {
        store.clampBotPermissionModeSelection(draftPermMode, effectiveDraftHarness)
    } else {
        store.clampPermissionMode(draftPermMode, effectiveDraftHarness)
    }
    val draftGlobalPermMode = store.resolveGlobalPermissionMode(effectiveDraftHarness, bot?.permissionMode)
    val effectiveDisplayPerm = effectiveDraftPerm.ifEmpty { draftGlobalPermMode }
    val effectiveFallbackDefaultModel = remember(effectiveDraftHarness, initialEffectiveHarness, initialFallbackModel, store.settings) {
        val fallback = if (effectiveDraftHarness == initialEffectiveHarness) initialFallbackModel else ""
        resolveEffectiveHarnessDefaultModel(effectiveDraftHarness, store.settings, fallback)
    }
    val activeThinkingMatch = remember(harnesses, effectiveDraftHarness, draftModel, effectiveFallbackDefaultModel, store.settings, store.modelsGeneration) {
        resolveActiveThinkingMatch(
            draftHarness = effectiveDraftHarness,
            draftModel = draftModel,
            orderedHarnesses = harnesses,
            allowDefault = true,
            unifiedHarnessMode = true,
            defaultModelRaw = effectiveFallbackDefaultModel,
            settings = store.settings,
            catalogIndexFor = { hId -> getModelCatalogIndex(store.models[hId], store.modelNames[hId]) },
        )
    }
    val draftHarnessInfo = store.settings?.harnesses?.firstOrNull { it.id == effectiveDraftHarness }
    val resolvedOptionDescriptors = remember(draftHarnessInfo) {
        ensureThinkingOptionDescriptors(draftHarnessInfo?.modelOptions.orEmpty())
    }
    val visibleOptionDescriptors = remember(draftHarnessInfo, activeThinkingMatch) {
        resolveVisibleOptionDescriptors(draftHarnessInfo?.modelOptions.orEmpty(), activeThinkingMatch)
    }
    val activeDraftThinkingLevel = remember(draftModelOptions, resolvedOptionDescriptors) {
        resolveActiveThinkingOption(draftModelOptions, resolvedOptionDescriptors).orEmpty()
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
            return formatThinkingLevelLabel(choice.value, choice.label, store::t)
        }
        return choice.label?.takeIf { it.isNotBlank() } ?: choice.value
    }

    val showSandboxOption = onCustomSave == null
    val sandboxSupported = store.supportsNativeSandbox(effectiveDraftHarness)
    val effectiveDraftSandbox = if (sandboxSupported) draftWorkspaceSandbox else false

    val currentBotHarness = if (allowFollowGlobalHarness) resolveExplicitBotHarness(bot) else bot?.harness.orEmpty().trim()
    val currentBotExplicitModel = if (bot?.modelInherited == true) "" else bot?.model.orEmpty().trim()
    val currentBotPermMode = if (allowFollowGlobalPermMode) {
        store.clampBotPermissionModeSelection(
            store.resolveExplicitBotPermissionMode(bot),
            initialEffectiveHarness.ifEmpty { effectiveDraftHarness },
        )
    } else {
        store.clampPermissionMode(bot?.permissionMode, initialEffectiveHarness.ifEmpty { effectiveDraftHarness })
    }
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
        allowEmptyPermMode = allowFollowGlobalPermMode,
        allowEmptyHarness = allowFollowGlobalHarness,
    )
    val hasChanges = pendingPatch.isNotEmpty()

    fun save(
        finalHarness: String = draftHarness,
        finalModel: String = draftModel,
        finalOptions: Map<String, String> = draftModelOptions,
        finalPerm: String = effectiveDraftPerm,
        finalSandbox: Boolean = effectiveDraftSandbox,
    ) {
        if (saving) return
        val cleanH = finalHarness.trim()
        val resolvedNextH = cleanH.ifEmpty { store.settings?.defaultHarness.orEmpty().trim() }.ifEmpty { initialEffectiveHarness }
        val cleanM = finalModel.trim()
        val clampedPerm = if (allowFollowGlobalPermMode) {
            store.clampBotPermissionModeSelection(finalPerm, resolvedNextH)
        } else {
            store.clampPermissionMode(finalPerm, resolvedNextH)
        }
        val effectiveSandbox = if (store.supportsNativeSandbox(resolvedNextH)) finalSandbox else false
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
            allowEmptyPermMode = allowFollowGlobalPermMode,
            allowEmptyHarness = allowFollowGlobalHarness,
        )
        if (patch.isEmpty()) { onDismiss(); return }
        err = ""
        saving = true
        scope.launch {
            try {
                if (onCustomSave != null) {
                    onCustomSave(patch)
                } else {
                    store.updateBot(botId, patch)
                }
                onDismiss()
            } catch (e: Throwable) {
                err = errText(e, store.t("updateFailed"))
            } finally {
                saving = false
            }
        }
    }

    val optionsSlot: (@Composable () -> Unit)? = if (visibleOptionDescriptors.isNotEmpty() || supportedModes.size > 1 || showSandboxOption) {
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
                    val choices = opt.effectiveChoices
                    val curVal = draftModelOptions[opt.id].orEmpty()
                    val curChoice = resolveMatchedOptionChoice(curVal, choices, thinkingOpt)
                    val curLabel = if (curVal.isEmpty()) {
                        store.t("defaultModelLabel")
                    } else if (curChoice != null) {
                        optionChoiceLabel(curChoice, thinkingOpt)
                    } else if (thinkingOpt) {
                        formatThinkingLevelLabel(curVal, translate = store::t)
                    } else {
                        curVal
                    }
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
                                choices.forEach { choice ->
                                    val active = curChoice?.value == choice.value || curVal.equals(choice.value, ignoreCase = true)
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
                val followGlobalLabel = store.t(
                    "permModeFollowGlobal",
                    mapOf("mode" to store.t("permMode_$draftGlobalPermMode")),
                )
                val triggerPermLabel = if (allowFollowGlobalPermMode && effectiveDraftPerm.isEmpty()) {
                    followGlobalLabel
                } else {
                    store.t("permMode_$effectiveDisplayPerm")
                }
                Row(
                    modifier = Modifier.fillMaxWidth().padding(start = 16.dp, end = 6.dp, top = 4.dp, bottom = 4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(text = store.t("permMode"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                    Box {
                        TextButton(onClick = { permMenuOpen = true }, contentPadding = PaddingValues(horizontal = 8.dp, vertical = 4.dp)) {
                            Text(
                                text = triggerPermLabel,
                                color = if (effectiveDisplayPerm == "plan") p.lilacInk else p.text2,
                                fontSize = PebbleFont.secondary,
                                fontWeight = FontWeight.Medium,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.widthIn(max = 200.dp),
                            )
                            Spacer(Modifier.width(2.dp))
                            Icon(painter = painterResource(PebbleIcons.ExpandMore), contentDescription = store.t("permMode"), tint = p.mute, modifier = Modifier.size(16.dp))
                        }
                        DropdownMenu(expanded = permMenuOpen, onDismissRequest = { permMenuOpen = false }, containerColor = p.card) {
                            if (allowFollowGlobalPermMode) {
                                val followActive = effectiveDraftPerm.isEmpty()
                                DropdownMenuItem(
                                    text = {
                                        Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                            Text(text = followGlobalLabel, color = p.text, fontSize = PebbleFont.body, fontWeight = if (followActive) FontWeight.SemiBold else FontWeight.Normal)
                                            Text(text = store.t("permDesc_$draftGlobalPermMode"), color = p.mute, fontSize = PebbleFont.caption, maxLines = 2, overflow = TextOverflow.Ellipsis)
                                        }
                                    },
                                    trailingIcon = if (followActive) {
                                        { Icon(painter = painterResource(PebbleIcons.Check), contentDescription = null, tint = pal.accent, modifier = Modifier.size(16.dp)) }
                                    } else { null },
                                    onClick = { userTouchedDraft = true; draftPermMode = ""; permMenuOpen = false },
                                )
                            }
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
        allowFollowParent = allowFollowGlobalHarness,
        followParentLabel = store.t("followGlobalDefault"),
        followParentSub = globalFollowSummary,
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
            val resolvedNextH = cleanH.ifEmpty { store.settings?.defaultHarness.orEmpty().trim() }.ifEmpty { initialEffectiveHarness }
            if (cleanH != draftHarness) {
                openOptionMenuId = null
                permMenuOpen = false
                val nextDescs = store.settings?.harnesses?.firstOrNull { it.id == resolvedNextH }?.modelOptions.orEmpty()
                draftModelOptions = preserveThinkingOptionsForHarness(draftModelOptions, nextDescs)
            }
            draftHarness = cleanH
            draftModel = cleanM
            draftPermMode = if (allowFollowGlobalPermMode) {
                store.clampBotPermissionModeSelection(draftPermMode, resolvedNextH)
            } else {
                store.clampPermissionMode(draftPermMode, resolvedNextH)
            }
            if (!store.supportsNativeSandbox(resolvedNextH)) {
                draftWorkspaceSandbox = false
            }
        },
        onSelectHarnessModel = { finalH, finalM ->
            userTouchedDraft = true
            val cleanH = finalH.trim()
            val cleanM = finalM.trim()
            val resolvedNextH = cleanH.ifEmpty { store.settings?.defaultHarness.orEmpty().trim() }.ifEmpty { initialEffectiveHarness }
            var nextOptions = draftModelOptions
            if (cleanH != draftHarness) {
                openOptionMenuId = null
                permMenuOpen = false
                val nextDescs = store.settings?.harnesses?.firstOrNull { it.id == resolvedNextH }?.modelOptions.orEmpty()
                nextOptions = preserveThinkingOptionsForHarness(draftModelOptions, nextDescs)
                draftModelOptions = nextOptions
            }
            val nextPerm = if (allowFollowGlobalPermMode) {
                store.clampBotPermissionModeSelection(draftPermMode, resolvedNextH)
            } else {
                store.clampPermissionMode(draftPermMode, resolvedNextH)
            }
            val nextSandbox = if (store.supportsNativeSandbox(resolvedNextH)) draftWorkspaceSandbox else false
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
            )
        },
        headerOptions = optionsSlot,
    )
}
