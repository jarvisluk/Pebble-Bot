package ai.pebble.android.ui.settings
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement; import androidx.compose.foundation.layout.Box; import androidx.compose.foundation.layout.Column; import androidx.compose.foundation.layout.Row; import androidx.compose.foundation.layout.fillMaxWidth; import androidx.compose.foundation.layout.heightIn; import androidx.compose.foundation.layout.padding; import androidx.compose.foundation.layout.size; import androidx.compose.material3.DropdownMenu; import androidx.compose.material3.DropdownMenuItem; import androidx.compose.material3.Icon; import androidx.compose.material3.OutlinedButton; import androidx.compose.material3.Text; import androidx.compose.material3.TextButton; import androidx.compose.runtime.Composable; import androidx.compose.runtime.DisposableEffect; import androidx.compose.runtime.LaunchedEffect; import androidx.compose.runtime.getValue; import androidx.compose.runtime.mutableStateMapOf; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.remember; import androidx.compose.runtime.rememberCoroutineScope; import androidx.compose.runtime.setValue; import androidx.compose.ui.Alignment; import androidx.compose.ui.Modifier; import androidx.compose.ui.draw.clip; import androidx.compose.ui.res.painterResource; import androidx.compose.ui.text.font.FontWeight; import androidx.compose.ui.text.style.TextOverflow; import androidx.compose.ui.unit.dp; import ai.pebble.android.data.BotStatus; import ai.pebble.android.data.CANONICAL_PERMISSION_MODES
import ai.pebble.android.data.BotModelUpdatePatch
import ai.pebble.android.data.PebbleStore; import ai.pebble.android.data.errText; import ai.pebble.android.data.normalizePermissionMode; import ai.pebble.android.data.resolveDefaultModel; import ai.pebble.android.ui.nav.PebbleRouter; import ai.pebble.android.ui.theme.BotAvatar; import ai.pebble.android.ui.theme.CardDivider; import ai.pebble.android.ui.theme.LocalPalette; import ai.pebble.android.ui.theme.MonoFont; import ai.pebble.android.ui.theme.PebbleDimens; import ai.pebble.android.ui.theme.PebbleFont; import ai.pebble.android.ui.theme.PebbleIcons; import ai.pebble.android.ui.theme.SectionCard; import ai.pebble.android.ui.theme.SectionFooter; import ai.pebble.android.ui.theme.SectionHeader; import kotlinx.coroutines.launch
private data class BotModelDraft(val harness: String, val model: String, val subagentHarness: String, val subagentModel: String)
@Composable fun ModelsSettingsTab(store: PebbleStore, router: PebbleRouter, onOpenCreateBot: () -> Unit, onError: (String) -> Unit, onSaved: (String) -> Unit) {
    val p = LocalPalette.current; val scope = rememberCoroutineScope(); val installedHarnesses = installedHarnessList(store); fun currentBaseDefaultHarness(): String { val primary = installedHarnessList(store).firstOrNull()?.id.orEmpty(); return store.settings?.defaultHarness?.takeIf { it.isNotEmpty() } ?: primary }; fun currentBaseDefaultModel(): String { val baseH = currentBaseDefaultHarness(); return store.settings?.defaultModels?.get(baseH)?.trim()?.takeIf { it.isNotEmpty() } ?: store.settings?.defaultModel.orEmpty().trim() }
    fun currentBaseDefaultPermMode(): String = normalizePermissionMode(store.settings?.defaultPermissionMode).takeIf { it in CANONICAL_PERMISSION_MODES } ?: "auto"
    fun currentBaseBgDraft(): BackgroundModelDraft { val bg = store.settings?.backgroundModel; return BackgroundModelDraft(provider = if (bg?.provider == "openai") "openai" else "harness", harness = bg?.harness.orEmpty().trim(), model = bg?.model.orEmpty().trim(), baseUrl = bg?.baseUrl.orEmpty().trim(), apiKey = "", clearApiKey = false) }
    fun currentBaseSubagentHarness(): String = store.settings?.subagentHarness.orEmpty().trim()
    fun currentBaseSubagentModel(): String = store.settings?.subagentModel.orEmpty().trim()
    var defaultHarness by remember { mutableStateOf(currentBaseDefaultHarness()) }; var defaultHarnessTouched by remember { mutableStateOf(false) }; var defaultPermMode by remember { mutableStateOf(currentBaseDefaultPermMode()) }; var defaultPermModeTouched by remember { mutableStateOf(false) }; var defaultModel by remember { mutableStateOf(currentBaseDefaultModel()) }; var defaultTouched by remember { mutableStateOf(false) }; var subagentHarness by remember { mutableStateOf(currentBaseSubagentHarness()) }; var subagentModel by remember { mutableStateOf(currentBaseSubagentModel()) }; var subagentTouched by remember { mutableStateOf(false) }; var bgDraft by remember { mutableStateOf(currentBaseBgDraft()) }; var bgTouched by remember { mutableStateOf(false) }; val drafts = remember { mutableStateMapOf<String, BotModelDraft>() }; var touchedBots by remember { mutableStateOf(setOf<String>()) }; var loadingModelsFor by remember { mutableStateOf(setOf<String>()) }
    fun origModel(b: BotStatus): String = (if (b.modelInherited == true) "" else b.model.orEmpty()).trim()
    fun origSubagentHarness(b: BotStatus): String = b.subagentHarness.orEmpty().trim()
    fun origSubagentModel(b: BotStatus): String = b.subagentModel.orEmpty().trim()
    fun syncDrafts() { val validIds = store.bots.map { it.id }.toSet(); drafts.keys.toList().filterNot { it in validIds }.forEach { drafts.remove(it) }; for (b in store.bots) { if (b.id !in touchedBots) { drafts[b.id] = BotModelDraft(b.harness.orEmpty(), origModel(b), origSubagentHarness(b), origSubagentModel(b)) } } }; fun sync() { store.settings ?: return; if (!defaultHarnessTouched) defaultHarness = currentBaseDefaultHarness(); if (!defaultPermModeTouched) defaultPermMode = currentBaseDefaultPermMode(); if (!defaultTouched) defaultModel = currentBaseDefaultModel(); if (!subagentTouched) { subagentHarness = currentBaseSubagentHarness(); subagentModel = currentBaseSubagentModel() }; if (!bgTouched) bgDraft = currentBaseBgDraft(); syncDrafts() }
    fun currentBotUpdates(): List<BotModelUpdatePatch> = store.bots.mapNotNull { b -> if (b.id !in touchedBots) return@mapNotNull null; val d = drafts[b.id] ?: return@mapNotNull null; val m = d.model.trim(); val sh = d.subagentHarness.trim(); val sm = d.subagentModel.trim(); if (d.harness != b.harness.orEmpty() || m != origModel(b) || sh != origSubagentHarness(b) || sm != origSubagentModel(b)) BotModelUpdatePatch(b.id, d.harness, m, sh, sm) else null }
    fun currentHarnessChanged(): Boolean = store.settings != null && defaultHarnessTouched && defaultHarness != currentBaseDefaultHarness()
    fun currentPermModeChanged(): Boolean = store.settings != null && defaultPermModeTouched && defaultPermMode != currentBaseDefaultPermMode()
    fun currentModelChanged(): Boolean = store.settings != null && defaultTouched && defaultModel.trim() != currentBaseDefaultModel()
    fun currentSubagentChanged(): Boolean = store.settings != null && subagentTouched && (subagentHarness.trim() != currentBaseSubagentHarness() || subagentModel.trim() != currentBaseSubagentModel())
    fun currentBgChanged(): Boolean {
        if (store.settings == null || !bgTouched) return false; val base = currentBaseBgDraft(); return bgDraft.provider != base.provider ||
            bgDraft.harness.trim() != base.harness || bgDraft.model.trim() != base.model || bgDraft.baseUrl.trim() != base.baseUrl || bgDraft.apiKey.trim().isNotEmpty() ||
            bgDraft.clearApiKey
    }
    fun currentSettingsChanged(): Boolean = currentHarnessChanged() || currentPermModeChanged() || currentModelChanged() || currentSubagentChanged() || currentBgChanged()
    val dirty = currentSettingsChanged() || currentBotUpdates().isNotEmpty(); fun loadCands(harnessId: String, force: Boolean = false) { if (harnessId.isEmpty()) return; if (!force && !store.models[harnessId].isNullOrEmpty()) return; if (!force && harnessId in loadingModelsFor) return; loadingModelsFor = loadingModelsFor + harnessId; scope.launch { try { store.loadModels(harnessId, force = force) } catch (e: Throwable) { if (force) onError(errText(e, store.t("loadModelsFailed"))) } finally { loadingModelsFor = loadingModelsFor - harnessId } } }; fun preloadAllModels(force: Boolean = false) { installedHarnesses.forEach { h -> loadCands(h.id, force = force) } }
    suspend fun saveAll(): Boolean {
        onError(""); onSaved("")
        return try {
            val harnessChanged = currentHarnessChanged(); val permModeChanged = currentPermModeChanged(); val modelChanged = currentModelChanged(); val subagentChangedNow = currentSubagentChanged(); val bgChangedNow = currentBgChanged(); val settingsChangedNow = harnessChanged || permModeChanged || modelChanged || subagentChangedNow || bgChangedNow; val botUpdatesNow = currentBotUpdates(); val trimmedModel = defaultModel.trim(); val hasLegacyOverride = !store.settings?.defaultModels?.get(defaultHarness)?.trim().isNullOrEmpty(); val patch = if ((modelChanged || harnessChanged) && hasLegacyOverride) { mapOf(defaultHarness to "") } else { null }; store.saveModelsSettings(changed = settingsChangedNow, defaultHarness = if (harnessChanged) defaultHarness else null, defaultPermissionMode = if (permModeChanged) defaultPermMode else null, defaultModel = if (modelChanged || patch != null) trimmedModel else null, defaultModelsPatch = patch, subagentHarness = if (subagentChangedNow) subagentHarness.trim() else null, subagentModel = if (subagentChangedNow) subagentModel.trim() else null, backgroundModel = if (bgChangedNow) bgDraft.toPayload() else null, botUpdates = botUpdatesNow); defaultHarnessTouched = false; defaultPermModeTouched = false; defaultTouched = false; subagentTouched = false; bgTouched = false; touchedBots = emptySet(); drafts.clear(); sync(); router.updateSettingsDirty(SettingsTab.MODELS, false); onSaved(store.t("settingsSaved"))
            true
        } catch (e: Throwable) { onError(errText(e, store.t("saveFailed"))); false }
    }
    LaunchedEffect(dirty) { router.updateSettingsDirty(SettingsTab.MODELS, dirty) }; LaunchedEffect(store.settings, store.bots) { sync() }
    LaunchedEffect(store.isConnected) { if (store.isConnected) { runCatching { store.loadSettings() }; runCatching { store.refreshBots() }; sync(); preloadAllModels() } }
    LaunchedEffect(store.modelsGeneration, installedHarnesses.map { it.id }) { if (store.isConnected) { preloadAllModels() } }
    DisposableEffect(Unit) {
        router.registerSettingsHandlers(tab = SettingsTab.MODELS, dirty = dirty, save = { saveAll() }, discard = { defaultHarnessTouched = false; defaultPermModeTouched = false; defaultTouched = false; subagentTouched = false; bgTouched = false; touchedBots = emptySet(); drafts.clear(); sync() })
        onDispose { router.clearSettingsHandlers(SettingsTab.MODELS) }
    }
    SectionHeader(store.t("globalDefaults"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) { Unit;
            HarnessModelInputWithMenu(
                harness = defaultHarness,
                model = defaultModel,
                placeholder = store.t("globalDefaultPh"),
                store = store,
                onSelect = { nextH, nextM ->
                    if (nextH.isNotEmpty() && nextH != defaultHarness) { defaultHarness = nextH; defaultHarnessTouched = true }
                    if (nextM != defaultModel) { defaultModel = nextM; defaultTouched = true }
                    onSaved("")
                },
                label = store.t("defaultModel"),
                title = store.t("defaultModel"),
            )
            if (installedHarnesses.isEmpty()) { Text(store.t("engineNoInstalled"), color = p.mute, fontSize = PebbleFont.caption) }
            CardDivider(); var defPermOpen by remember { mutableStateOf(false) }; val permChoices = CANONICAL_PERMISSION_MODES
            Box {
                Row(
                    modifier = Modifier.fillMaxWidth().clip(PebbleDimens.rowShape)
                        .clickable { defPermOpen = true }
                        .padding(vertical = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                ) { Unit; Text(store.t("permDefaultMode"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f)); Text(store.t("permMode_$defaultPermMode"), color = p.text2, fontSize = PebbleFont.body, fontWeight = FontWeight.Medium); Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute) }
                DropdownMenu(expanded = defPermOpen, onDismissRequest = { defPermOpen = false }, containerColor = p.card) {
                    permChoices.forEach { m -> DropdownMenuItem(text = { Text(store.t("permMode_$m"), color = p.text, fontSize = PebbleFont.body) }, onClick = { if (m != defaultPermMode) { defaultPermMode = m; defaultPermModeTouched = true; onSaved("") }; defPermOpen = false })
                    }
                }
            }
        }
    }
    SectionFooter(store.t("permDefaultModeDesc"))
    SectionHeader(store.t("subagentDefaultTitle"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            HarnessModelInputWithMenu(
                harness = subagentHarness.ifEmpty { defaultHarness },
                model = subagentModel,
                placeholder = store.t("subagentInheritPh"),
                store = store,
                onSelect = { nextH, nextM ->
                    subagentHarness = nextH.ifEmpty { subagentHarness }
                    subagentModel = nextM
                    subagentTouched = true
                    onSaved("")
                },
                label = store.t("subagentDefaultModel"),
                title = store.t("subagentDefaultModel"),
            )
            if (subagentHarness.isNotEmpty() || subagentModel.isNotEmpty()) {
                TextButton(onClick = { subagentHarness = ""; subagentModel = ""; subagentTouched = true; onSaved("") }) { Text(store.t("clear"), color = p.text2) }
            }
        }
    }
    SectionFooter(store.t("subagentDefaultDesc"))
    BackgroundModelCard(store = store, draft = bgDraft, installedHarnesses = installedHarnesses, defaultHarness = defaultHarness, loadingModelsFor = loadingModelsFor, onLoadModels = { h, force -> loadCands(h, force = force) }, onChange = { next -> bgDraft = next; bgTouched = true; onSaved("") }); SectionHeader(store.t("botModelsSection"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) { Unit;
            if (store.bots.isEmpty()) { Text(store.t("noBotsInSettings"), color = p.mute, fontSize = PebbleFont.body) } else {
                store.bots.forEachIndexed { idx, b -> if (idx > 0) CardDivider()
                    val d = drafts[b.id] ?: BotModelDraft(b.harness.orEmpty(), origModel(b), origSubagentHarness(b), origSubagentModel(b))
                    val hasSubOverride = d.subagentHarness.trim().isNotEmpty() || d.subagentModel.trim().isNotEmpty()
                    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) { Unit;
                            BotAvatar(id = b.id, size = 28.dp, index = idx, avatar = b.avatar, color = b.color)
                            Column(modifier = Modifier.weight(1f)) { Unit; Text(b.displayName, color = p.text, fontSize = PebbleFont.cardTitle, fontWeight = FontWeight.SemiBold); Text("@${b.id}", color = p.text2, fontSize = PebbleFont.caption, fontFamily = MonoFont) }
                        }
                        HarnessModelInputWithMenu(
                            harness = d.harness,
                            model = d.model,
                            placeholder = store.t("inheritDefaultPh"),
                            store = store,
                            onSelect = { nextH, nextM ->
                                val resolvedH = nextH.ifEmpty { d.harness }
                                if (resolvedH != d.harness || nextM != d.model) {
                                    drafts[b.id] = d.copy(harness = resolvedH, model = nextM)
                                    touchedBots = touchedBots + b.id
                                    onSaved("")
                                }
                            },
                            label = store.t("statModel"),
                            title = store.t("statModel"),
                        )
                        HarnessModelInputWithMenu(
                            harness = d.subagentHarness.ifEmpty { subagentHarness.ifEmpty { d.harness.ifEmpty { defaultHarness } } },
                            model = d.subagentModel,
                            placeholder = store.t("botSubagentInheritGlobalPh"),
                            store = store,
                            onSelect = { nextH, nextM ->
                                val resolvedH = nextH.ifEmpty { d.subagentHarness }
                                if (resolvedH != d.subagentHarness || nextM != d.subagentModel) {
                                    drafts[b.id] = d.copy(subagentHarness = resolvedH, subagentModel = nextM)
                                    touchedBots = touchedBots + b.id
                                    onSaved("")
                                }
                            },
                            label = store.t("subagentDefaultModel"),
                            title = store.t("subagentDefaultModel"),
                        )
                        if (hasSubOverride) {
                            TextButton(onClick = {
                                drafts[b.id] = d.copy(subagentHarness = "", subagentModel = "")
                                touchedBots = touchedBots + b.id
                                onSaved("")
                            }) { Text(store.t("clear"), color = p.text2) }
                        }
                    }
                }
            }
            CardDivider()
            Row(
                modifier = Modifier.fillMaxWidth().clip(PebbleDimens.rowShape)
                    .clickable(onClick = onOpenCreateBot)
                    .padding(vertical = 6.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) { Unit; Icon(painterResource(PebbleIcons.Add), contentDescription = null, tint = p.accent, modifier = Modifier.size(18.dp)); Text(store.t("newBot"), color = p.accent, fontSize = PebbleFont.body, fontWeight = FontWeight.Medium) }
        }
    }
    SectionHeader(store.t("enginesTitle"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) { Unit;
            Text(text = if (installedHarnesses.isEmpty()) { store.t("engineNoInstalled") } else { installedHarnesses.joinToString(" · ") { it.title } }, color = if (installedHarnesses.isEmpty()) p.mute else p.text, fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold); Text(text = store.t("engineMeshOverviewIntro"), color = p.text2, fontSize = PebbleFont.caption)
            OutlinedButton(onClick = { router.requestSelectSettingsTab(SettingsTab.REMOTE) }, modifier = Modifier.heightIn(min = 48.dp)) { Text(text = store.t("engineManageInDevices"), color = p.text, fontSize = PebbleFont.secondary) }
        }
    }
}
