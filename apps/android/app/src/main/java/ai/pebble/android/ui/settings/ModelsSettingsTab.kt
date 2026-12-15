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
import androidx.compose.material3.Icon
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateMapOf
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
import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.CANONICAL_PERMISSION_MODES
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.errText
import ai.pebble.android.data.normalizePermissionMode
import ai.pebble.android.data.resolveDefaultModel
import ai.pebble.android.ui.nav.PebbleRouter
import ai.pebble.android.ui.theme.BotAvatar
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionFooter
import ai.pebble.android.ui.theme.SectionHeader
import kotlinx.coroutines.launch

private data class BotModelDraft(val harness: String, val model: String)

@Composable
fun ModelsSettingsTab(
    store: PebbleStore,
    router: PebbleRouter,
    onOpenCreateBot: () -> Unit,
    onError: (String) -> Unit,
    onSaved: (String) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()

    val installedHarnesses = installedHarnessList(store)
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
        normalizePermissionMode(store.settings?.defaultPermissionMode)
            .takeIf { it in CANONICAL_PERMISSION_MODES } ?: "auto"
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

    var defaultHarness by remember { mutableStateOf(currentBaseDefaultHarness()) }
    var defaultHarnessTouched by remember { mutableStateOf(false) }
    var defaultPermMode by remember { mutableStateOf(currentBaseDefaultPermMode()) }
    var defaultPermModeTouched by remember { mutableStateOf(false) }
    var defaultModel by remember { mutableStateOf(currentBaseDefaultModel()) }
    var defaultTouched by remember { mutableStateOf(false) }
    var bgDraft by remember { mutableStateOf(currentBaseBgDraft()) }
    var bgTouched by remember { mutableStateOf(false) }
    val drafts = remember { mutableStateMapOf<String, BotModelDraft>() }
    var touchedBots by remember { mutableStateOf(setOf<String>()) }
    var loadingModelsFor by remember { mutableStateOf(setOf<String>()) }

    fun origModel(b: BotStatus): String =
        (if (b.modelInherited == true) "" else b.model.orEmpty()).trim()

    fun syncDrafts() {
        val validIds = store.bots.map { it.id }.toSet()
        drafts.keys.toList().filterNot { it in validIds }.forEach { drafts.remove(it) }
        for (b in store.bots) {
            if (b.id !in touchedBots) {
                drafts[b.id] = BotModelDraft(b.harness.orEmpty(), origModel(b))
            }
        }
    }

    fun sync() {
        store.settings ?: return
        if (!defaultHarnessTouched) defaultHarness = currentBaseDefaultHarness()
        if (!defaultPermModeTouched) defaultPermMode = currentBaseDefaultPermMode()
        if (!defaultTouched) defaultModel = currentBaseDefaultModel()
        if (!bgTouched) bgDraft = currentBaseBgDraft()
        syncDrafts()
    }

    fun currentBotUpdates(): List<Triple<String, String, String>> = store.bots.mapNotNull { b ->
        if (b.id !in touchedBots) return@mapNotNull null
        val d = drafts[b.id] ?: return@mapNotNull null
        val m = d.model.trim()
        if (d.harness != b.harness.orEmpty() || m != origModel(b)) Triple(b.id, d.harness, m) else null
    }

    fun currentHarnessChanged(): Boolean =
        store.settings != null && defaultHarnessTouched && defaultHarness != currentBaseDefaultHarness()

    fun currentPermModeChanged(): Boolean =
        store.settings != null && defaultPermModeTouched && defaultPermMode != currentBaseDefaultPermMode()

    fun currentModelChanged(): Boolean =
        store.settings != null && defaultTouched && defaultModel.trim() != currentBaseDefaultModel()

    fun currentBgChanged(): Boolean {
        if (store.settings == null || !bgTouched) return false
        val base = currentBaseBgDraft()
        return bgDraft.provider != base.provider ||
            bgDraft.harness.trim() != base.harness ||
            bgDraft.model.trim() != base.model ||
            bgDraft.baseUrl.trim() != base.baseUrl ||
            bgDraft.apiKey.trim().isNotEmpty() ||
            bgDraft.clearApiKey
    }

    fun currentSettingsChanged(): Boolean =
        currentHarnessChanged() || currentPermModeChanged() || currentModelChanged() || currentBgChanged()

    val dirty = currentSettingsChanged() || currentBotUpdates().isNotEmpty()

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

    suspend fun saveAll(): Boolean {
        onError("")
        onSaved("")
        return try {
            val harnessChanged = currentHarnessChanged()
            val permModeChanged = currentPermModeChanged()
            val modelChanged = currentModelChanged()
            val bgChangedNow = currentBgChanged()
            val settingsChangedNow = harnessChanged || permModeChanged || modelChanged || bgChangedNow
            val botUpdatesNow = currentBotUpdates()
            val trimmedModel = defaultModel.trim()
            val hasLegacyOverride = !store.settings?.defaultModels?.get(defaultHarness)?.trim().isNullOrEmpty()
            val patch = if ((modelChanged || harnessChanged) && hasLegacyOverride) {
                mapOf(defaultHarness to "")
            } else {
                null
            }
            store.saveModelsSettings(
                changed = settingsChangedNow,
                defaultHarness = if (harnessChanged) defaultHarness else null,
                defaultPermissionMode = if (permModeChanged) defaultPermMode else null,
                defaultModel = if (modelChanged || patch != null) trimmedModel else null,
                defaultModelsPatch = patch,
                backgroundModel = if (bgChangedNow) bgDraft.toPayload() else null,
                botUpdates = botUpdatesNow,
            )
            defaultHarnessTouched = false
            defaultPermModeTouched = false
            defaultTouched = false
            bgTouched = false
            touchedBots = emptySet()
            drafts.clear()
            sync()
            router.updateSettingsDirty(SettingsTab.MODELS, false)
            onSaved(store.t("settingsSaved"))
            true
        } catch (e: Throwable) {
            onError(errText(e, store.t("saveFailed")))
            false
        }
    }

    LaunchedEffect(dirty) {
        router.updateSettingsDirty(SettingsTab.MODELS, dirty)
    }

    LaunchedEffect(store.settings, store.bots) {
        sync()
    }

    LaunchedEffect(store.isConnected) {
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
            dirty = dirty,
            save = { saveAll() },
            discard = {
                defaultHarnessTouched = false
                defaultPermModeTouched = false
                defaultTouched = false
                bgTouched = false
                touchedBots = emptySet()
                drafts.clear()
                sync()
            },
        )
        onDispose {
            router.clearSettingsHandlers(SettingsTab.MODELS)
        }
    }

    SectionHeader(store.t("globalDefaults"))
    SectionCard {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            var defHarnessOpen by remember { mutableStateOf(false) }
            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Box {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(PebbleDimens.rowShape)
                            .clickable(enabled = installedHarnesses.isNotEmpty()) { defHarnessOpen = true }
                            .padding(vertical = 8.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        Text(store.t("defaultHarness"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                        Text(
                            text = harnessLabelForSelection(defaultHarness, store),
                            color = if (installedHarnesses.isEmpty()) p.mute else p.text2,
                            fontSize = PebbleFont.body,
                            fontWeight = FontWeight.Medium,
                        )
                        if (installedHarnesses.isNotEmpty()) {
                            Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute)
                        }
                    }
                    DropdownMenu(expanded = defHarnessOpen, onDismissRequest = { defHarnessOpen = false }, containerColor = p.card) {
                        installedHarnesses.forEach { h ->
                            DropdownMenuItem(
                                text = { Text(h.title, color = p.text, fontSize = PebbleFont.body) },
                                onClick = {
                                    if (h.id != defaultHarness) {
                                        defaultHarness = h.id
                                        defaultHarnessTouched = true
                                        if (defaultModel.isNotBlank()) {
                                            defaultModel = ""
                                            defaultTouched = true
                                        }
                                        onSaved("")
                                        if (store.models[h.id].isNullOrEmpty() && store.isConnected) loadCands(h.id)
                                    }
                                    defHarnessOpen = false
                                },
                            )
                        }
                    }
                }
                if (installedHarnesses.isEmpty()) {
                    Text(store.t("engineNoInstalled"), color = p.mute, fontSize = PebbleFont.caption)
                }
            }

            CardDivider()

            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Text(store.t("defaultModel"), color = p.text2, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium)
                ModelInputWithMenu(
                    value = defaultModel,
                    placeholder = store.t("globalDefaultPh"),
                    harness = defaultHarness,
                    candidates = store.models[defaultHarness].orEmpty(),
                    loading = defaultHarness in loadingModelsFor,
                    onLoadCandidates = { loadCands(defaultHarness) },
                    onRefreshCandidates = { loadCands(defaultHarness, force = true) },
                    onValueChange = { next ->
                        if (next != defaultModel) {
                            defaultModel = next
                            defaultTouched = true
                            onSaved("")
                        }
                    },
                    store = store,
                    title = store.t("defaultModel"),
                    defaultRowModel = "",
                )
            }

            CardDivider()

            var defPermOpen by remember { mutableStateOf(false) }
            val permChoices = CANONICAL_PERMISSION_MODES
            Box {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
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
                                if (m != defaultPermMode) {
                                    defaultPermMode = m
                                    defaultPermModeTouched = true
                                    onSaved("")
                                }
                                defPermOpen = false
                            },
                        )
                    }
                }
            }
        }
    }
    SectionFooter(store.t("permDefaultModeDesc"))

    BackgroundModelCard(
        store = store,
        draft = bgDraft,
        installedHarnesses = installedHarnesses,
        defaultHarness = defaultHarness,
        loadingModelsFor = loadingModelsFor,
        onLoadModels = { h, force -> loadCands(h, force = force) },
        onChange = { next ->
            bgDraft = next
            bgTouched = true
            onSaved("")
        },
    )

    SectionHeader(store.t("botModelsSection"))
    SectionCard {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            if (store.bots.isEmpty()) {
                Text(store.t("noBotsInSettings"), color = p.mute, fontSize = PebbleFont.body)
            } else {
                store.bots.forEachIndexed { idx, b ->
                    if (idx > 0) CardDivider()
                    val d = drafts[b.id] ?: BotModelDraft(b.harness.orEmpty(), origModel(b))
                    val per = store.settings?.defaultModels?.get(d.harness).orEmpty().trim()
                    val ph = per.ifEmpty { resolveDefaultModel(defaultModel.trim(), d.harness, defaultHarness) }
                    var botHarnessMenu by remember { mutableStateOf(false) }

                    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            BotAvatar(id = b.id, size = 28.dp, index = idx, avatar = b.avatar, color = b.color)
                            Column(modifier = Modifier.weight(1f)) {
                                Text(b.displayName, color = p.text, fontSize = PebbleFont.cardTitle, fontWeight = FontWeight.SemiBold)
                                Text("@${b.id}", color = p.text2, fontSize = PebbleFont.caption, fontFamily = MonoFont)
                            }
                            Box {
                                TextButton(
                                    onClick = { botHarnessMenu = true },
                                    enabled = installedHarnesses.isNotEmpty(),
                                ) {
                                    Text(
                                        text = harnessLabelForSelection(d.harness, store),
                                        color = if (installedHarnesses.isEmpty()) p.mute else p.accent,
                                        fontSize = PebbleFont.secondary,
                                    )
                                    if (installedHarnesses.isNotEmpty()) {
                                        Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.accent, modifier = Modifier.size(18.dp))
                                    }
                                }
                                DropdownMenu(expanded = botHarnessMenu, onDismissRequest = { botHarnessMenu = false }, containerColor = p.card) {
                                    installedHarnesses.forEach { h ->
                                        DropdownMenuItem(
                                            text = { Text(h.title, color = p.text, fontSize = PebbleFont.body) },
                                            onClick = {
                                                if (h.id != d.harness) {
                                                    drafts[b.id] = BotModelDraft(harness = h.id, model = "")
                                                    touchedBots = touchedBots + b.id
                                                    onSaved("")
                                                    if (store.models[h.id].isNullOrEmpty() && store.isConnected) loadCands(h.id)
                                                }
                                                botHarnessMenu = false
                                            },
                                        )
                                    }
                                }
                            }
                        }
                        ModelInputWithMenu(
                            value = d.model,
                            placeholder = store.t("inheritDefaultPh"),
                            harness = d.harness,
                            candidates = store.models[d.harness].orEmpty(),
                            loading = d.harness in loadingModelsFor,
                            onLoadCandidates = { loadCands(d.harness) },
                            onRefreshCandidates = { loadCands(d.harness, force = true) },
                            onValueChange = { next ->
                                if (next != d.model) {
                                    drafts[b.id] = d.copy(model = next)
                                    touchedBots = touchedBots + b.id
                                    onSaved("")
                                }
                            },
                            store = store,
                            title = store.t("statModel"),
                            resolvedDefaultModel = ph,
                        )
                    }
                }
            }

            CardDivider()
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .clip(PebbleDimens.rowShape)
                    .clickable(onClick = onOpenCreateBot)
                    .padding(vertical = 6.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Icon(painterResource(PebbleIcons.Add), contentDescription = null, tint = p.accent, modifier = Modifier.size(18.dp))
                Text(store.t("newBot"), color = p.accent, fontSize = PebbleFont.body, fontWeight = FontWeight.Medium)
            }
        }
    }

    SectionHeader(store.t("enginesTitle"))
    SectionCard {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Text(
                text = if (installedHarnesses.isEmpty()) {
                    store.t("engineNoInstalled")
                } else {
                    installedHarnesses.joinToString(" · ") { it.title }
                },
                color = if (installedHarnesses.isEmpty()) p.mute else p.text,
                fontSize = PebbleFont.body,
                fontWeight = FontWeight.SemiBold,
            )
            Text(
                text = store.t("engineMeshOverviewIntro"),
                color = p.text2,
                fontSize = PebbleFont.caption,
            )
            OutlinedButton(
                onClick = { router.requestSelectSettingsTab(SettingsTab.REMOTE) },
                modifier = Modifier.heightIn(min = 48.dp),
            ) {
                Text(
                    text = store.t("engineManageInDevices"),
                    color = p.text,
                    fontSize = PebbleFont.secondary,
                )
            }
        }
    }
}
