package ai.pebble.android.ui.settings

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.CANONICAL_PERMISSION_MODES
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.buildGlobalDefaultModelPatch
import ai.pebble.android.data.errText
import ai.pebble.android.data.isBotCustomHarness
import ai.pebble.android.data.isBotOverridingGlobalEngineOrModel
import ai.pebble.android.data.normalizePermissionMode
import ai.pebble.android.ui.nav.PebbleRouter
import ai.pebble.android.ui.theme.BotAvatar
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.PebbleSwitch
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionFooter
import ai.pebble.android.ui.theme.SectionHeader
import kotlinx.coroutines.launch

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ModelsSettingsTab(
    store: PebbleStore,
    router: PebbleRouter,
    onError: (String) -> Unit,
    onSaved: (String) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val installedHarnesses = installedHarnessList(store)
    val allHarnesses = settingsHarnessList(store)
    val showDev = store.resolvedUIMode.showDeveloperSettings

    fun currentBaseDefaultHarness(): String {
        val primary = installedHarnessList(store).firstOrNull()?.id.orEmpty()
        return store.settings?.defaultHarness?.takeIf { it.isNotEmpty() } ?: primary
    }

    fun currentBaseDefaultModel(): String {
        val baseH = currentBaseDefaultHarness()
        return store.settings?.defaultModels?.get(baseH)?.trim()?.takeIf { it.isNotEmpty() }
            ?: store.settings?.defaultModel.orEmpty().trim()
    }

    fun currentBaseDefaultPermMode(): String =
        normalizePermissionMode(store.settings?.defaultPermissionMode).takeIf { it in CANONICAL_PERMISSION_MODES } ?: "auto"

    fun currentBaseCoordCanApprove(): Boolean = store.settings?.coordinatorCanApprove == true

    fun currentBaseBgDraft(): BackgroundModelDraft {
        val bg = store.settings?.backgroundModel
        return BackgroundModelDraft(
            provider = if (bg?.provider == "openai") "openai" else "harness",
            harness = bg?.harness.orEmpty().trim(),
            model = bg?.model.orEmpty().trim(),
            baseUrl = bg?.baseUrl.orEmpty().trim(),
            apiKey = "",
            clearApiKey = false,
        )
    }

    fun currentBaseSubagentHarness(): String = store.settings?.subagentHarness.orEmpty().trim()
    fun currentBaseSubagentModel(): String = store.settings?.subagentModel.orEmpty().trim()

    var defaultHarness by remember { mutableStateOf(currentBaseDefaultHarness()) }
    var defaultPermMode by remember { mutableStateOf(currentBaseDefaultPermMode()) }
    var coordCanApprove by remember { mutableStateOf(currentBaseCoordCanApprove()) }
    var defaultModel by remember { mutableStateOf(currentBaseDefaultModel()) }
    var subagentHarness by remember { mutableStateOf(currentBaseSubagentHarness()) }
    var subagentModel by remember { mutableStateOf(currentBaseSubagentModel()) }
    var deskHarness by remember { mutableStateOf(store.settings?.desktopHarness.orEmpty()) }
    var deskModel by remember { mutableStateOf(store.settings?.desktopModel.orEmpty()) }
    var deskSaving by remember { mutableStateOf(false) }
    var bgDraft by remember { mutableStateOf(currentBaseBgDraft()) }
    var bgTouched by remember { mutableStateOf(false) }
    var bgSaving by remember { mutableStateOf(false) }
    var resettingBotId by remember { mutableStateOf("") }
    var loadingModelsFor by remember { mutableStateOf(setOf<String>()) }

    fun sync() {
        store.settings ?: return
        defaultHarness = currentBaseDefaultHarness()
        defaultPermMode = currentBaseDefaultPermMode()
        coordCanApprove = currentBaseCoordCanApprove()
        defaultModel = currentBaseDefaultModel()
        subagentHarness = currentBaseSubagentHarness()
        subagentModel = currentBaseSubagentModel()
        deskHarness = store.settings?.desktopHarness.orEmpty()
        deskModel = store.settings?.desktopModel.orEmpty()
        if (!bgTouched) {
            bgDraft = currentBaseBgDraft()
        }
    }

    val bgOpenAIDirty = run {
        if (store.settings == null || !bgTouched || bgDraft.provider != "openai") return@run false
        val base = currentBaseBgDraft()
        bgDraft.provider != base.provider ||
            bgDraft.model.trim() != base.model ||
            bgDraft.baseUrl.trim() != base.baseUrl ||
            bgDraft.apiKey.trim().isNotEmpty() ||
            bgDraft.clearApiKey
    }

    fun loadCands(harnessId: String, force: Boolean = false) {
        if (harnessId.isEmpty()) return
        if (!force && !store.models[harnessId].isNullOrEmpty()) return
        if (!force && harnessId in loadingModelsFor) return
        loadingModelsFor = loadingModelsFor + harnessId
        scope.launch {
            try {
                store.loadModels(harnessId, force = force)
            } catch (e: Throwable) {
                if (force) onError(errText(e, store.t("loadModelsFailed")))
            } finally {
                loadingModelsFor = loadingModelsFor - harnessId
            }
        }
    }

    fun preloadAllModels(force: Boolean = false) {
        installedHarnesses.forEach { h -> loadCands(h.id, force = force) }
    }

    suspend fun saveDefaultModelInstant(harness: String, model: String) {
        onError("")
        onSaved("")
        try {
            val patch = buildGlobalDefaultModelPatch(harness, model)
            store.saveModelsSettings(
                changed = true,
                defaultHarness = patch.defaultHarness,
                defaultModel = patch.defaultModel,
                defaultModelsPatch = patch.defaultModelsPatch.takeIf { it.isNotEmpty() },
                botUpdates = emptyList(),
            )
            sync()
        } catch (e: Throwable) {
            onError(errText(e, store.t("saveFailed")))
        }
    }

    suspend fun savePermModeInstant(mode: String) {
        onError("")
        onSaved("")
        try {
            store.saveModelsSettings(
                changed = true,
                defaultPermissionMode = mode,
                botUpdates = emptyList(),
            )
            sync()
        } catch (e: Throwable) {
            onError(errText(e, store.t("saveFailed")))
        }
    }

    suspend fun saveCoordCanApproveInstant(enabled: Boolean) {
        onError("")
        onSaved("")
        try {
            store.saveModelsSettings(
                changed = true,
                coordinatorCanApprove = enabled,
                botUpdates = emptyList(),
            )
            sync()
        } catch (e: Throwable) {
            sync()
            onError(errText(e, store.t("saveFailed")))
        }
    }

    suspend fun resetBotToGlobal(botId: String) {
        if (resettingBotId.isNotEmpty()) return
        resettingBotId = botId
        onError("")
        onSaved("")
        try {
            store.updateBot(botId, mapOf("harness" to "", "model" to ""))
            store.refreshBots()
            onSaved(store.t("settingsSaved"))
        } catch (e: Throwable) {
            onError(errText(e, store.t("saveFailed")))
        } finally {
            resettingBotId = ""
        }
    }

    suspend fun saveSubagentInstant(harness: String, model: String) {
        onError("")
        onSaved("")
        try {
            store.saveModelsSettings(
                changed = true,
                subagentHarness = harness.trim(),
                subagentModel = model.trim(),
                botUpdates = emptyList(),
            )
            sync()
        } catch (e: Throwable) {
            onError(errText(e, store.t("saveFailed")))
        }
    }

    suspend fun saveDesktopWorkerInstant(nextH: String, nextM: String) {
        if (deskSaving) return
        onError("")
        onSaved("")
        deskSaving = true
        try {
            store.setDesktopWorker(nextH, nextM)
            deskHarness = store.settings?.desktopHarness.orEmpty()
            deskModel = store.settings?.desktopModel.orEmpty()
        } catch (e: Throwable) {
            onError(errText(e, store.t("saveFailed")))
            sync()
        } finally {
            deskSaving = false
        }
    }

    suspend fun saveBackgroundModelPayload(draftToSave: BackgroundModelDraft, showSavedBanner: Boolean): Boolean {
        onError("")
        onSaved("")
        bgSaving = true
        return try {
            store.saveModelsSettings(
                changed = true,
                backgroundModel = draftToSave.toPayload(),
                botUpdates = emptyList(),
            )
            bgTouched = false
            sync()
            router.updateSettingsDirty(SettingsTab.MODELS, false)
            if (showSavedBanner) {
                onSaved(store.t("settingsSaved"))
            }
            true
        } catch (e: Throwable) {
            onError(errText(e, store.t("saveFailed")))
            false
        } finally {
            bgSaving = false
        }
    }

    LaunchedEffect(bgOpenAIDirty) {
        router.updateSettingsDirty(SettingsTab.MODELS, bgOpenAIDirty)
    }
    LaunchedEffect(store.settings, store.bots) {
        sync()
    }
    LaunchedEffect(store.isConnected, router.modelsSubTab) {
        if (store.isConnected) {
            runCatching { store.loadSettings() }
            runCatching { store.refreshBots() }
            sync()
            preloadAllModels()
        }
    }
    LaunchedEffect(store.modelsGeneration, installedHarnesses.map { it.id }) {
        if (store.isConnected) {
            preloadAllModels()
        }
    }
    DisposableEffect(Unit) {
        router.registerSettingsHandlers(
            tab = SettingsTab.MODELS,
            dirty = bgOpenAIDirty,
            save = { saveBackgroundModelPayload(bgDraft, showSavedBanner = true) },
            discard = {
                bgTouched = false
                sync()
            },
        )
        onDispose { router.clearSettingsHandlers(SettingsTab.MODELS) }
    }

    SettingsScopeHint(store.t("scopeHintGlobal"))

    val subTabs = listOf(
        ModelsSubTab.ROUTING to store.t("modelsSubRouting"),
        ModelsSubTab.MCP to store.t("modelsSubMcp"),
        ModelsSubTab.USAGE to store.t("modelsSubUsage"),
    )
    ai.pebble.android.ui.theme.PebbleSegmentedSelector(
        options = subTabs,
        selected = router.modelsSubTab,
        onSelect = { router.modelsSubTab = it },
    )

    if (router.modelsSubTab == ModelsSubTab.MCP) {
        if (store.isConnected) {
            MCPServersSection(store)
        } else {
            SectionCard {
                Text(store.t("notConnectedHost"), color = p.mute, fontSize = PebbleFont.body, modifier = Modifier.padding(16.dp))
            }
        }
        return
    }

    if (router.modelsSubTab == ModelsSubTab.USAGE) {
        QuotaBucketsSection(store = store, router = router, onError = onError)
        ContextStatsCard(store = store, onError = onError)
        if (showDev) {
            HarnessEvalCard(store = store, harnesses = allHarnesses, onError = onError)
        }
        return
    }

    // ROUTING sub-tab
    SectionHeader(store.t("globalDefaults"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            HarnessModelInputWithMenu(
                harness = defaultHarness,
                model = defaultModel,
                placeholder = store.t("globalDefaultPh"),
                store = store,
                onSelect = { nextH, nextM ->
                    val resolvedH = nextH.ifEmpty { defaultHarness }
                    defaultHarness = resolvedH
                    defaultModel = nextM
                    if (resolvedH.isNotEmpty()) loadCands(resolvedH)
                    scope.launch { saveDefaultModelInstant(resolvedH, nextM) }
                },
                label = store.t("defaultModel"),
                title = store.t("defaultModel"),
            )
            if (installedHarnesses.isEmpty()) {
                Text(store.t("engineNoInstalled"), color = p.mute, fontSize = PebbleFont.caption)
            }
            CardDivider()
            var defPermOpen by remember { mutableStateOf(false) }
            val permChoices = CANONICAL_PERMISSION_MODES
            Box {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(min = 48.dp)
                        .clip(PebbleDimens.rowShape)
                        .clickable { defPermOpen = true }
                        .padding(vertical = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    Text(store.t("permDefaultMode"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                    Text(store.t("permMode_$defaultPermMode"), color = p.text2, fontSize = PebbleFont.body, fontWeight = FontWeight.Medium)
                    Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute)
                }
                DropdownMenu(expanded = defPermOpen, onDismissRequest = { defPermOpen = false }, containerColor = p.card) {
                    permChoices.forEach { m ->
                        DropdownMenuItem(
                            text = { Text(store.t("permMode_$m"), color = p.text, fontSize = PebbleFont.body) },
                            onClick = {
                                defPermOpen = false
                                if (m != defaultPermMode) {
                                    defaultPermMode = m
                                    scope.launch { savePermModeInstant(m) }
                                }
                            },
                        )
                    }
                }
            }
            CardDivider()
            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Row(
                    modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    Text(
                        text = store.t("coordCanApproveLabel"),
                        color = p.text,
                        fontSize = PebbleFont.body,
                        modifier = Modifier.weight(1f),
                    )
                    PebbleSwitch(
                        checked = coordCanApprove,
                        onCheckedChange = { next ->
                            coordCanApprove = next
                            scope.launch { saveCoordCanApproveInstant(next) }
                        },
                    )
                }
                Text(
                    text = store.t("coordCanApproveDesc"),
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                )
            }
        }
    }
    SectionFooter(store.t("permGlobalModeDesc"))

    SectionHeader(store.t("subagentDefaultTitle"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            HarnessModelInputWithMenu(
                harness = subagentHarness.ifEmpty { defaultHarness },
                model = subagentModel,
                placeholder = store.t("subagentInheritPh"),
                store = store,
                onSelect = { nextH, nextM ->
                    val resolvedH = nextH.ifEmpty { subagentHarness }
                    subagentHarness = resolvedH
                    subagentModel = nextM
                    if (resolvedH.isNotEmpty()) loadCands(resolvedH)
                    scope.launch { saveSubagentInstant(resolvedH, nextM) }
                },
                label = store.t("subagentDefaultModel"),
                title = store.t("subagentDefaultModel"),
            )
            if (subagentHarness.isNotEmpty() || subagentModel.isNotEmpty()) {
                TextButton(
                    onClick = {
                        subagentHarness = ""
                        subagentModel = ""
                        scope.launch { saveSubagentInstant("", "") }
                    },
                ) {
                    Text(store.t("clear"), color = p.text2, fontSize = PebbleFont.secondary)
                }
            }
        }
    }
    SectionFooter(store.t("subagentDefaultDesc"))

    BackgroundModelCard(
        store = store,
        draft = bgDraft,
        dirty = bgOpenAIDirty,
        saving = bgSaving,
        onChange = { next ->
            bgDraft = next
            if (next.provider == "harness") {
                bgTouched = false
                if (next.harness.isNotEmpty()) loadCands(next.harness)
                scope.launch { saveBackgroundModelPayload(next, showSavedBanner = false) }
            } else {
                bgTouched = true
                onSaved("")
            }
        },
        onSaveOpenAI = {
            scope.launch { saveBackgroundModelPayload(bgDraft, showSavedBanner = true) }
        },
    )

    // Desktop Worker Model (moved from DesktopSettingsTab)
    SectionHeader(store.t("deskWorkerTitle"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            HarnessModelInputWithMenu(
                harness = deskHarness,
                model = deskModel,
                placeholder = store.t("deskWorkerModelPh"),
                store = store,
                onSelect = { nextH, nextM ->
                    if (nextH != deskHarness || nextM != deskModel) {
                        deskHarness = nextH
                        deskModel = nextM
                        scope.launch { saveDesktopWorkerInstant(nextH, nextM) }
                    }
                },
                label = store.t("deskWorkerModelLabel"),
                title = store.t("deskWorkerModelLabel"),
                allowFollowParent = true,
                followParentLabel = store.t("deskWorkerFollowBot"),
            )
        }
    }

    // Voice Polish Model & Custom ASR (moved from VoiceSettingsTab)
    if (store.isConnected) {
        VoicePolishModelCard(store = store)
        VoiceASRSettingsCard(store = store, router = router)
    }

    // Custom ACP Harnesses (moved from DeviceHarnessesCard)
    CustomAcpHarnessesSection(store = store, onError = onError, onSaved = onSaved)

    val harnessTitles = remember(store.settings?.harnesses) {
        store.settings?.harnesses.orEmpty().associate { h -> h.id to h.title }
    }
    val overriddenBots = remember(store.bots, store.settings) {
        store.bots.mapIndexedNotNull { idx, b ->
            if (isBotOverridingGlobalEngineOrModel(b, store.settings)) idx to b else null
        }
    }

    SectionHeader(store.t("botModelOverridesSection"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Text(
                        text = if (overriddenBots.isEmpty()) {
                            store.t("botModelOverridesNone")
                        } else {
                            store.t("botModelOverridesCount", mapOf("n" to overriddenBots.size))
                        },
                        color = if (overriddenBots.isEmpty()) p.text2 else p.text,
                        fontSize = PebbleFont.body,
                        fontWeight = if (overriddenBots.isEmpty()) FontWeight.Normal else FontWeight.Medium,
                    )
                    Text(
                        text = store.t("botOverridesSectionDesc"),
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                    )
                }
                OutlinedButton(
                    onClick = {
                        router.botsSubTab = BotsSubTab.ACTIVE
                        router.requestSelectSettingsTab(SettingsTab.BOTS)
                    },
                    modifier = Modifier.heightIn(min = 48.dp),
                ) {
                    Text(store.t("botModelOverridesManage"), color = p.text, fontSize = PebbleFont.secondary)
                }
            }

            overriddenBots.take(8).forEach { (origIdx, bot) ->
                val customH = isBotCustomHarness(bot, store.settings)
                val customM = bot.modelInherited != true && bot.model.orEmpty().trim().isNotEmpty()
                val hLabel = bot.harness.orEmpty().trim().let { id ->
                    if (id.isEmpty()) "" else (harnessTitles[id] ?: id)
                }
                val summary = listOf(
                    if (customH) hLabel.ifEmpty { store.t("botCustomHarnessOverride") } else "",
                    if (customM) bot.model.orEmpty().trim() else "",
                ).filter { it.isNotEmpty() }.joinToString(" · ")
                CardDivider()
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(min = 48.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Row(
                        modifier = Modifier
                            .weight(1f)
                            .heightIn(min = 48.dp)
                            .clip(PebbleDimens.rowShape)
                            .clickable { router.requestOpenBotInfo(bot.id) }
                            .padding(vertical = 6.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        BotAvatar(id = bot.id, size = 24.dp, index = origIdx, avatar = bot.avatar, color = bot.color)
                        Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(1.dp)) {
                            Text(
                                text = bot.displayName,
                                color = p.text,
                                fontSize = PebbleFont.body,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                            if (summary.isNotEmpty()) {
                                Text(
                                    text = summary,
                                    color = p.text2,
                                    fontSize = PebbleFont.caption,
                                    fontFamily = MonoFont,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                        }
                    }
                    TextButton(
                        enabled = resettingBotId.isEmpty(),
                        onClick = { scope.launch { resetBotToGlobal(bot.id) } },
                        modifier = Modifier.heightIn(min = 48.dp),
                    ) {
                        Text(
                            text = store.t("botResetToGlobal"),
                            color = if (resettingBotId == bot.id) p.mute else p.accent,
                            fontSize = PebbleFont.caption,
                            fontWeight = FontWeight.Medium,
                        )
                    }
                }
            }
        }
    }

    if (showDev) {
        val strictIso = store.settings?.strictHarnessIsolation ?: true
        SectionHeader(store.t("strictHarnessIsolationLabel"))
        SectionCard {
            Row(
                modifier = Modifier.fillMaxWidth().padding(14.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Text(text = store.t("strictHarnessIsolationLabel"), color = p.text, fontSize = PebbleFont.body)
                    Text(text = store.t("strictHarnessIsolationSub"), color = p.mute, fontSize = PebbleFont.caption)
                }
                PebbleSwitch(
                    checked = strictIso,
                    onCheckedChange = { next ->
                        scope.launch { runCatching { store.setStrictHarnessIsolation(next) } }
                    },
                )
            }
        }
    }
}
