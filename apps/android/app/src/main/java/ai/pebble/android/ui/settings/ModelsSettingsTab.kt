package ai.pebble.android.ui.settings

import android.content.Intent
import android.net.Uri
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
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
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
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
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.CANONICAL_PERMISSION_MODES
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.SetupTaskStatus
import ai.pebble.android.data.errText
import ai.pebble.android.data.normalizePermissionMode
import ai.pebble.android.data.resolveDefaultModel
import ai.pebble.android.ui.nav.PebbleRouter
import ai.pebble.android.ui.theme.BotAvatar
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.LoadingContent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionFooter
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.TagPill
import ai.pebble.android.ui.theme.copyToClipboard
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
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
    val context = LocalContext.current
    val scope = rememberCoroutineScope()

    val harnesses = settingsHarnessList(store)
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

    var moreEnginesOpen by remember { mutableStateOf(false) }
    var expandedInstall by remember { mutableStateOf(setOf<String>()) }
    val installTasks = remember { mutableStateMapOf<String, SetupTaskStatus>() }
    val loginTasks = remember { mutableStateMapOf<String, SetupTaskStatus>() }
    val pollJobs = remember { mutableMapOf<String, Job>() }
    var copiedKey by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf("") }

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

    fun runOp(key: String, failKey: String, op: suspend () -> String?) {
        onError("")
        onSaved("")
        busy = key
        scope.launch {
            try {
                op()?.let(onSaved)
            } catch (e: Throwable) {
                onError(errText(e, store.t(failKey)))
            } finally {
                busy = ""
            }
        }
    }

    fun startHarnessLogin(id: String) {
        onError("")
        onSaved("")
        pollJobs["login:$id"]?.cancel()
        pollJobs["login:$id"] = scope.launch {
            try {
                var st = store.startHarnessLogin(id)
                loginTasks[id] = st
                st.loginUrl?.takeIf { it.isNotEmpty() }?.let { url ->
                    ai.pebble.android.data.openExternalHttpUrl(context, url)
                }
                while (st.state == "running" && st.authStatus != "ready") {
                    delay(1400)
                    st = store.getHarnessLoginStatus(id)
                    loginTasks[id] = st
                }
                if (st.state == "done" || st.authStatus == "ready") {
                    store.resetModelsCache()
                    runCatching { store.loadSettings(fresh = true) }
                    preloadAllModels(force = true)
                    onSaved(store.t("engineLoginConfirmed"))
                } else if (st.state == "error" && !st.error.isNullOrEmpty()) {
                    onError(st.error)
                }
            } catch (e: Throwable) {
                if (e !is CancellationException) {
                    onError(errText(e, store.t("opFailed")))
                }
            }
        }
    }

    fun startHarnessInstall(id: String) {
        onError("")
        onSaved("")
        pollJobs["install:$id"]?.cancel()
        pollJobs["install:$id"] = scope.launch {
            try {
                var st = store.startHarnessInstall(id)
                installTasks[id] = st
                while (st.state == "running") {
                    delay(1200)
                    st = store.getHarnessInstallStatus(id)
                    installTasks[id] = st
                }
                if (st.state == "done") {
                    store.resetModelsCache()
                    val fresh = store.loadSettings(fresh = true)
                    preloadAllModels(force = true)
                    val h = fresh.harnesses?.firstOrNull { it.id == id }
                    onSaved(store.t("engineInstallDone", mapOf("label" to (h?.title ?: id))))
                    if (h?.requiresLogin == true && h.authStatus == "needs_login") {
                        startHarnessLogin(id)
                    }
                } else if (st.state == "error") {
                    expandedInstall = expandedInstall + id
                }
            } catch (e: Throwable) {
                if (e !is CancellationException) {
                    expandedInstall = expandedInstall + id
                    onError(errText(e, store.t("opFailed")))
                }
            }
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
            pollJobs.values.forEach { it.cancel() }
            pollJobs.clear()
            router.clearSettingsHandlers(SettingsTab.MODELS)
        }
    }

    val uninstalledHarnesses = harnesses.filter { it.installed != true }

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
                    val ph = per.ifEmpty { resolveDefaultModel(defaultModel.trim(), d.harness) }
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

    SectionHeader(
        title = store.t("enginesTitle"),
        trailing = {
            TextButton(
                onClick = {
                    runOp("recheck", "opFailed") {
                        store.loadSettings(fresh = true)
                        store.resetModelsCache()
                        preloadAllModels(force = true)
                        store.t("ubRecheckDone")
                    }
                },
                enabled = busy != "recheck",
                contentPadding = PaddingValues(horizontal = 8.dp, vertical = 2.dp),
            ) {
                LoadingContent(loading = busy == "recheck", color = p.accent) {
                    Text(store.t("enginesRecheck"), color = p.accent, fontSize = PebbleFont.secondary)
                }
            }
        },
    )
    SectionCard {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            if (installedHarnesses.isEmpty()) {
                Text(store.t("engineNoInstalled"), color = p.mute, fontSize = PebbleFont.secondary)
            } else {
                Text(
                    text = "${store.t("enginesInstalled")} (${installedHarnesses.size})",
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.SemiBold,
                )
                installedHarnesses.forEachIndexed { idx, h ->
                    if (idx > 0) CardDivider()
                    val loginTask = loginTasks[h.id]
                    val loggingIn = loginTask?.state == "running"
                    val needsLogin = h.requiresLogin == true && h.authStatus != "ready"
                    val authReady = h.authStatus == "ready"

                    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Box(
                                modifier = Modifier
                                    .size(7.dp)
                                    .clip(CircleShape)
                                    .background(if (authReady) p.sageInk else if (needsLogin) p.danger else p.mute.copy(alpha = 0.45f)),
                            )
                            Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                    Text(h.title, color = p.text, fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                    if (needsLogin) {
                                        TagPill(store.t("engineNeedsLogin"), p.pink, p.pinkInk)
                                    }
                                }
                                val subText = when {
                                    !h.summary.isNullOrEmpty() -> h.summary.orEmpty()
                                    else -> if (authReady) store.t("engineReady") else h.id
                                }
                                Text(
                                    text = subText,
                                    color = p.text2,
                                    fontSize = PebbleFont.caption,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                                if (needsLogin) {
                                    Button(
                                        onClick = { startHarnessLogin(h.id) },
                                        enabled = !loggingIn,
                                        colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                                    ) {
                                        if (loggingIn) {
                                            CircularProgressIndicator(modifier = Modifier.size(14.dp), strokeWidth = 2.dp, color = p.onAccent)
                                        } else {
                                            Text(store.t("engineLoginBtn"), fontSize = PebbleFont.secondary)
                                        }
                                    }
                                }
                            }

                            if (loggingIn) {
                                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                    if (!loginTask?.loginUrl.isNullOrEmpty()) {
                                        OutlinedButton(
                                            onClick = {
                                                ai.pebble.android.data.openExternalHttpUrl(context, loginTask?.loginUrl)
                                            },
                                            contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                                        ) {
                                            Text(store.t("engineOpenLogin"), fontSize = PebbleFont.secondary, color = p.text)
                                        }
                                    }
                                    OutlinedButton(
                                        onClick = {
                                            scope.launch {
                                                runCatching { store.getHarnessLoginStatus(h.id) }.getOrNull()?.let { st ->
                                                    loginTasks[h.id] = st
                                                    if (st.state == "done" || st.authStatus == "ready") {
                                                        store.resetModelsCache()
                                                        runCatching { store.loadSettings(fresh = true) }
                                                        preloadAllModels(force = true)
                                                        onSaved(store.t("engineLoginConfirmed"))
                                                    }
                                                }
                                            }
                                        },
                                        contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                                    ) {
                                        Text(store.t("engineCheckLogin"), fontSize = PebbleFont.secondary, color = p.text)
                                    }
                                }
                            }

                            val detailText = loginTask?.authDetail ?: h.authDetail
                            if (!detailText.isNullOrEmpty() && (needsLogin || loginTask?.state == "error")) {
                                Text(detailText, color = if (loginTask?.state == "error") p.danger else p.text2, fontSize = PebbleFont.caption)
                            }
                            if (loginTask?.state == "error" && !loginTask.error.isNullOrEmpty()) {
                                Text(loginTask.error, color = p.danger, fontSize = PebbleFont.caption)
                            }
                        }
                }
            }

            if (uninstalledHarnesses.isNotEmpty()) {
                if (installedHarnesses.isNotEmpty()) {
                    CardDivider()
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(PebbleDimens.rowShape)
                            .clickable { moreEnginesOpen = !moreEnginesOpen }
                            .padding(vertical = 6.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Text(
                            text = if (moreEnginesOpen) store.t("collapse") else store.t("enginesMoreAvailable", mapOf("n" to uninstalledHarnesses.size)),
                            color = p.accent,
                            fontSize = PebbleFont.secondary,
                            fontWeight = FontWeight.Medium,
                            modifier = Modifier.weight(1f),
                        )
                        Icon(painterResource(if (moreEnginesOpen) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore), contentDescription = null, tint = p.mute)
                    }
                }
                AnimatedVisibility(visible = installedHarnesses.isEmpty() || moreEnginesOpen) {
                    Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                        uninstalledHarnesses.forEachIndexed { idx, h ->
                            if (idx > 0) CardDivider()
                            val task = installTasks[h.id]
                            val installing = task?.state == "running"
                            val cmd = h.install?.command.orEmpty().trim()
                            val urlStr = h.install?.url.orEmpty().trim()
                            val isExpanded = h.id in expandedInstall || task?.state == "error"

                            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    Column(modifier = Modifier.weight(1f)) {
                                        Text(h.title, color = p.text, fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold)
                                        h.summary?.takeIf { it.isNotEmpty() }?.let {
                                            Text(it, color = p.text2, fontSize = PebbleFont.caption)
                                        }
                                    }
                                    if (h.canAutoInstall == true) {
                                        Button(
                                            onClick = { startHarnessInstall(h.id) },
                                            enabled = !installing,
                                            colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                                            contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                                        ) {
                                            if (installing) {
                                                CircularProgressIndicator(modifier = Modifier.size(14.dp), strokeWidth = 2.dp, color = p.onAccent)
                                                Spacer(Modifier.width(6.dp))
                                                Text(store.t("engineInstalling"), fontSize = PebbleFont.secondary)
                                            } else {
                                                Text(store.t("engineInstallBtn"), fontSize = PebbleFont.secondary)
                                            }
                                        }
                                    } else {
                                        OutlinedButton(
                                            onClick = {
                                                expandedInstall = if (h.id in expandedInstall) expandedInstall - h.id else expandedInstall + h.id
                                            },
                                            contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                                        ) {
                                            Text(store.t(if (isExpanded) "collapse" else "engineManualInstall"), fontSize = PebbleFont.secondary, color = p.text)
                                        }
                                    }
                                }

                                if (isExpanded) {
                                    if (task?.state == "error" && !task.error.isNullOrEmpty()) {
                                        Text(task.error, color = p.danger, fontSize = PebbleFont.caption)
                                    }
                                    val shownCmd = cmd.ifEmpty { store.t("engineManualHint", mapOf("name" to h.title)) }
                                    Row(
                                        modifier = Modifier.fillMaxWidth(),
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                                    ) {
                                        Text(shownCmd, color = p.text2, fontSize = PebbleFont.caption, fontFamily = MonoFont, modifier = Modifier.weight(1f))
                                        if (cmd.isNotEmpty()) {
                                            OutlinedButton(
                                                onClick = {
                                                    copyToClipboard(context, cmd)
                                                    copiedKey = "eng-inst-${h.id}"
                                                    scope.launch {
                                                        delay(1200)
                                                        if (copiedKey == "eng-inst-${h.id}") copiedKey = ""
                                                    }
                                                },
                                                contentPadding = PaddingValues(horizontal = 10.dp, vertical = 2.dp),
                                            ) {
                                                Text(
                                                    text = store.t(if (copiedKey == "eng-inst-${h.id}") "copied" else "copy"),
                                                    fontSize = PebbleFont.caption,
                                                    color = p.text,
                                                )
                                            }
                                        }
                                    }
                                    if (urlStr.isNotEmpty()) {
                                        TextButton(
                                            onClick = {
                                                ai.pebble.android.data.openExternalHttpUrl(context, urlStr)
                                            },
                                            contentPadding = PaddingValues(0.dp),
                                        ) {
                                            Text(store.t("engineViewDocs"), color = p.accent, fontSize = PebbleFont.secondary)
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    }
    SectionFooter(store.t("enginesIntro"))
}
