package ai.pebble.android.ui.settings

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Text
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.MemoryConfig
import ai.pebble.android.data.MemoryIndexDoc
import ai.pebble.android.data.MemoryList
import ai.pebble.android.data.MemoryStatusResp
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.errText
import ai.pebble.android.ui.nav.PebbleRouter
import ai.pebble.android.ui.theme.ConfirmItem
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.pebbleFieldColors
import kotlinx.coroutines.launch

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun MemorySettingsTab(
    store: PebbleStore,
    router: PebbleRouter,
    onError: (String) -> Unit,
    onSaved: (String) -> Unit,
    onConfirm: (ConfirmItem) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()

    var userMd by remember { mutableStateOf("") }
    var userMdTouched by remember { mutableStateOf(false) }
    var userMdSaving by remember { mutableStateOf(false) }

    var indexDoc by remember { mutableStateOf<MemoryIndexDoc?>(null) }
    var indexText by remember { mutableStateOf("") }
    var indexTouched by remember { mutableStateOf(false) }
    var indexSaving by remember { mutableStateOf(false) }

    var memStatus by remember { mutableStateOf<MemoryStatusResp?>(null) }
    var cfgCoexistence by remember { mutableStateOf("auto") }
    var cfgDisableClaudeAuto by remember { mutableStateOf(true) }
    var cfgDreamEnabled by remember { mutableStateOf(false) }
    var cfgDreamDailyAt by remember { mutableStateOf("03:00") }
    var cfgDreamModel by remember { mutableStateOf("") }
    var cfgEmbMode by remember { mutableStateOf("off") }
    var cfgEmbLocalModel by remember { mutableStateOf("embeddinggemma-300m") }
    var cfgEmbIdleTimeoutSec by remember { mutableStateOf("300") }
    var cfgEmbMirrorUrl by remember { mutableStateOf("") }
    var cfgEmbBaseUrl by remember { mutableStateOf("") }
    var cfgEmbModel by remember { mutableStateOf("") }
    var cfgEmbApiKey by remember { mutableStateOf("") }
    var cfgTouched by remember { mutableStateOf(false) }
    var prevLocalInstallActive by remember { mutableStateOf(false) }

    var mem by remember { mutableStateOf<MemoryList?>(null) }
    var memScope by remember { mutableStateOf("global") }
    var memStatusFilter by remember { mutableStateOf("active") }
    var memFilterKind by remember { mutableStateOf("") }
    var memQuery by remember { mutableStateOf("") }
    var memAdd by remember { mutableStateOf(false) }
    var addSeq by remember { mutableIntStateOf(0) }
    var editingId by remember { mutableStateOf<String?>(null) }
    var busy by remember { mutableStateOf("") }

    fun rtrim(x: String) = x.replace(Regex("\\s+$"), "")

    fun effectiveLocalModel(cfg: MemoryConfig?): String =
        cfg?.embedding?.localModel.orEmpty().trim().ifBlank { "embeddinggemma-300m" }

    fun effectiveIdleTimeout(cfg: MemoryConfig?): Int =
        cfg?.embedding?.idleTimeoutSec?.takeIf { it > 0 } ?: 300

    fun syncUserMd() {
        if (!userMdTouched) {
            userMd = store.settings?.sharedUserMd.orEmpty()
        }
    }

    fun syncConfig(cfg: MemoryConfig?) {
        if (!cfgTouched && cfg != null) {
            cfgCoexistence = cfg.coexistence?.takeIf { it == "auto" || it == "isolated" } ?: "auto"
            cfgDisableClaudeAuto = cfg.disableClaudeAutoMemory ?: true
            cfgDreamEnabled = cfg.dream?.enabled ?: false
            cfgDreamDailyAt = cfg.dream?.dailyAt.orEmpty().ifBlank { "03:00" }
            cfgDreamModel = cfg.dream?.model.orEmpty()
            cfgEmbMode = resolveEmbeddingMode(cfg.embedding)
            cfgEmbLocalModel = effectiveLocalModel(cfg)
            cfgEmbIdleTimeoutSec = effectiveIdleTimeout(cfg).toString()
            cfgEmbMirrorUrl = cfg.embedding?.mirrorUrl.orEmpty()
            cfgEmbBaseUrl = cfg.embedding?.baseUrl.orEmpty()
            cfgEmbModel = cfg.embedding?.model.orEmpty()
            cfgEmbApiKey = ""
        }
    }

    fun currentBaseCfg(): MemoryConfig? = store.settings?.memory ?: memStatus?.config

    fun isUserMdDirty(): Boolean {
        val s = store.settings ?: return false
        return userMdTouched && rtrim(userMd) != rtrim(s.sharedUserMd.orEmpty())
    }

    fun isIndexDirty(): Boolean =
        indexTouched && rtrim(indexText) != rtrim(indexDoc?.content.orEmpty())

    fun isConfigDirty(): Boolean {
        val cfg = currentBaseCfg()
        val baseIdle = effectiveIdleTimeout(cfg)
        val idleTrim = cfgEmbIdleTimeoutSec.trim()
        val idleDirty = if (idleTrim.isEmpty()) baseIdle != 300 else idleTrim.toIntOrNull() != baseIdle
        return cfgTouched && (
            cfgCoexistence != (cfg?.coexistence?.takeIf { it == "auto" || it == "isolated" } ?: "auto") ||
                cfgDisableClaudeAuto != (cfg?.disableClaudeAutoMemory ?: true) ||
                cfgDreamEnabled != (cfg?.dream?.enabled ?: false) ||
                cfgDreamDailyAt.trim() != (cfg?.dream?.dailyAt.orEmpty().ifBlank { "03:00" }) ||
                cfgDreamModel.trim() != cfg?.dream?.model.orEmpty().trim() ||
                cfgEmbMode != resolveEmbeddingMode(cfg?.embedding) ||
                cfgEmbLocalModel.trim().ifEmpty { "embeddinggemma-300m" } != effectiveLocalModel(cfg) ||
                idleDirty ||
                cfgEmbMirrorUrl.trim() != cfg?.embedding?.mirrorUrl.orEmpty().trim() ||
                cfgEmbBaseUrl.trim() != cfg?.embedding?.baseUrl.orEmpty().trim() ||
                cfgEmbModel.trim() != cfg?.embedding?.model.orEmpty().trim() ||
                cfgEmbApiKey.trim().isNotEmpty()
            )
    }

    val userMdDirty = isUserMdDirty()
    val indexDirty = isIndexDirty()
    val configDirty = isConfigDirty()

    suspend fun loadIndex() {
        runCatching { store.fetchMemoryIndex(scope = "global") }.getOrNull()?.let { doc ->
            indexDoc = doc
            if (!indexTouched) indexText = doc.content
        }
    }

    suspend fun loadStatus() {
        runCatching { store.fetchMemoryStatus() }.getOrNull()?.let { st ->
            memStatus = st
            syncConfig(store.settings?.memory ?: st.config)
            if (st.localEmbed == null && st.semantic?.local == null && store.localEmbedStatus == null) {
                runCatching { store.fetchLocalEmbedStatus() }
            }
        }
    }

    suspend fun loadMem(
        q: String = memQuery,
        scopeVal: String = memScope,
        kindVal: String = memFilterKind,
        statusVal: String = memStatusFilter,
    ) {
        try {
            mem = store.fetchMemories(scope = scopeVal, query = q, kind = kindVal, status = statusVal, limit = 50)
        } catch (e: Throwable) {
            onError(errText(e, store.t("opFailed")))
        }
    }

    suspend fun saveUserMd(): Boolean {
        onError("")
        onSaved("")
        userMdSaving = true
        return try {
            store.saveSharedUserMd(userMd)
            userMdTouched = false
            userMd = store.settings?.sharedUserMd.orEmpty()
            onSaved(store.t("settingsSaved"))
            true
        } catch (e: Throwable) {
            onError(errText(e, store.t("saveFailed")))
            false
        } finally {
            userMdSaving = false
        }
    }

    suspend fun saveIndex(): Boolean {
        onError("")
        onSaved("")
        indexSaving = true
        return try {
            val savedDoc = store.saveMemoryIndex(content = indexText, scope = "global")
            indexDoc = savedDoc.copy(content = indexText)
            indexTouched = false
            onSaved(store.t("memIndexSaved"))
            true
        } catch (e: Throwable) {
            onError(errText(e, store.t("saveFailed")))
            false
        } finally {
            indexSaving = false
        }
    }

    suspend fun saveConfig(): Boolean {
        onError("")
        onSaved("")
        val idleTrim = cfgEmbIdleTimeoutSec.trim()
        val idleVal = if (idleTrim.isEmpty()) 300 else idleTrim.toIntOrNull()
        if (idleVal == null || idleVal < 0 || idleVal > 3600) {
            onError(store.t("memLocalIdleInvalid"))
            return false
        }
        busy = "mem:config"
        return try {
            val baseCfg = currentBaseCfg()
            val dreamMap = mutableMapOf<String, Any?>(
                "enabled" to cfgDreamEnabled,
                "dailyAt" to cfgDreamDailyAt.trim().ifEmpty { "03:00" },
                "model" to cfgDreamModel.trim(),
            )
            baseCfg?.dream?.minNewMessages?.let { dreamMap["minNewMessages"] = it }
            val enabled = cfgEmbMode != "off"
            val provider = when (cfgEmbMode) {
                "local" -> "local"
                "custom" -> "custom"
                else -> baseCfg?.embedding?.provider?.takeIf { it == "local" || it == "custom" } ?: "custom"
            }
            val embMap = mutableMapOf<String, Any?>(
                "enabled" to enabled,
                "provider" to provider,
                "localModel" to cfgEmbLocalModel.trim().ifEmpty { "embeddinggemma-300m" },
                "idleTimeoutSec" to idleVal,
                "mirrorUrl" to cfgEmbMirrorUrl.trim(),
                "baseUrl" to cfgEmbBaseUrl.trim(),
                "model" to cfgEmbModel.trim(),
            )
            if (cfgEmbApiKey.trim().isNotEmpty()) embMap["apiKey"] = cfgEmbApiKey.trim()
            val payload = mutableMapOf<String, Any?>(
                "coexistence" to cfgCoexistence,
                "disableClaudeAutoMemory" to cfgDisableClaudeAuto,
                "dream" to dreamMap,
                "embedding" to embMap,
            )
            baseCfg?.enabled?.let { payload["enabled"] = it }
            baseCfg?.snapshotMaxChars?.let { payload["snapshotMaxChars"] = it }
            store.saveMemoryConfig(payload)
            cfgTouched = false
            cfgEmbApiKey = ""
            syncConfig(store.settings?.memory)
            loadStatus()
            onSaved(store.t("memConfigSaved"))
            true
        } catch (e: Throwable) {
            onError(errText(e, store.t("saveFailed")))
            false
        } finally {
            busy = ""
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

    LaunchedEffect(userMdDirty, indexDirty, configDirty) {
        router.updateSettingsDirty(SettingsTab.MEMORY, userMdDirty || indexDirty || configDirty)
    }

    LaunchedEffect(store.settings?.sharedUserMd, store.settings?.memory) {
        syncUserMd()
        syncConfig(store.settings?.memory)
    }

    LaunchedEffect(store.localEmbedStatus) {
        val inst = store.localEmbedStatus?.install
        val active = inst?.active == true
        val hadActive = prevLocalInstallActive
        prevLocalInstallActive = active
        if (active && !cfgTouched && cfgEmbMode == "off") {
            cfgEmbMode = "local"
        }
        if (hadActive && !active && inst?.error.isNullOrBlank()) {
            runCatching { store.loadSettings(fresh = true) }
            val freshCfg = store.settings?.memory
            if (freshCfg != null) {
                if (!cfgTouched) {
                    syncConfig(freshCfg)
                } else {
                    val freshMode = resolveEmbeddingMode(freshCfg.embedding)
                    if (freshMode == "local") {
                        cfgEmbMode = freshMode
                        cfgEmbLocalModel = effectiveLocalModel(freshCfg)
                        cfgEmbMirrorUrl = freshCfg.embedding?.mirrorUrl.orEmpty()
                        if (!isConfigDirty()) cfgTouched = false
                    }
                }
            }
            loadStatus()
        }
    }

    LaunchedEffect(store.isConnected) {
        if (store.isConnected) {
            runCatching { store.loadSettings() }
            syncUserMd()
            syncConfig(store.settings?.memory)
            launch { loadIndex() }
            launch { loadStatus() }
            launch { loadMem() }
        }
    }

    DisposableEffect(Unit) {
        router.registerSettingsHandlers(
            tab = SettingsTab.MEMORY,
            dirty = userMdDirty || indexDirty || configDirty,
            save = {
                var ok = true
                if (ok && isUserMdDirty()) ok = saveUserMd()
                if (ok && isIndexDirty()) ok = saveIndex()
                if (ok && isConfigDirty()) ok = saveConfig()
                ok
            },
            discard = {
                userMdTouched = false
                userMd = store.settings?.sharedUserMd.orEmpty()
                indexTouched = false
                indexText = indexDoc?.content.orEmpty()
                cfgTouched = false
                syncConfig(currentBaseCfg())
            },
        )
        onDispose {
            router.clearSettingsHandlers(SettingsTab.MEMORY)
        }
    }

    val candidateCount = mem?.counts?.candidate ?: memStatus?.counts?.candidate ?: 0
    val subTabs = listOf(
        MemorySubTab.CONTENT to if (candidateCount > 0) "${store.t("memSubContent")} ($candidateCount)" else store.t("memSubContent"),
        MemorySubTab.ENGINE to store.t("memSubEngine"),
    )
    SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
        subTabs.forEachIndexed { idx, (sub, label) ->
            SegmentedButton(
                selected = router.memorySubTab == sub,
                onClick = { router.memorySubTab = sub },
                shape = SegmentedButtonDefaults.itemShape(idx, subTabs.size),
                label = { Text(label, fontSize = PebbleFont.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis) },
            )
        }
    }

    if (router.memorySubTab == MemorySubTab.ENGINE) {
        val liveBaseCfg = currentBaseCfg()
        val hasSavedEmbeddingApiKey = (liveBaseCfg?.embedding?.hasApiKey == true) || !liveBaseCfg?.embedding?.apiKey.isNullOrBlank()
        val liveLocalEmbedStatus = store.localEmbedStatus ?: memStatus?.localEmbed ?: memStatus?.semantic?.local ?: mem?.semantic?.local
        MemoryMaintenanceCard(
            store = store,
            status = memStatus,
            magpie = memStatus?.magpie,
            semantic = memStatus?.semantic ?: mem?.semantic,
            localStatus = liveLocalEmbedStatus,
            coexistence = cfgCoexistence,
            disableClaudeAutoMemory = cfgDisableClaudeAuto,
            dreamEnabled = cfgDreamEnabled,
            dreamDailyAt = cfgDreamDailyAt,
            dreamModel = cfgDreamModel,
            embeddingMode = cfgEmbMode,
            embeddingIdleTimeoutSec = cfgEmbIdleTimeoutSec,
            embeddingMirrorUrl = cfgEmbMirrorUrl,
            embeddingBaseUrl = cfgEmbBaseUrl,
            embeddingModel = cfgEmbModel,
            embeddingApiKey = cfgEmbApiKey,
            hasSavedEmbeddingApiKey = hasSavedEmbeddingApiKey,
            configDirty = configDirty,
            busy = busy,
            onCoexistenceChange = { cfgCoexistence = it; cfgTouched = true; onSaved("") },
            onDisableClaudeAutoChange = { cfgDisableClaudeAuto = it; cfgTouched = true; onSaved("") },
            onDreamEnabledChange = { cfgDreamEnabled = it; cfgTouched = true; onSaved("") },
            onDreamDailyAtChange = { cfgDreamDailyAt = it; cfgTouched = true; onSaved("") },
            onDreamModelChange = { cfgDreamModel = it; cfgTouched = true; onSaved("") },
            onEmbeddingModeChange = { nextMode ->
                cfgEmbMode = nextMode
                cfgTouched = true
                onSaved("")
                if (nextMode == "local") {
                    if (liveLocalEmbedStatus == null) {
                        scope.launch { runCatching { store.fetchLocalEmbedStatus() } }
                    } else if (liveLocalEmbedStatus.models.none { it.id == cfgEmbLocalModel && it.installed }) {
                        liveLocalEmbedStatus.models.firstOrNull { it.installed }?.id?.let { cfgEmbLocalModel = it }
                    }
                }
            },
            onEmbeddingIdleTimeoutChange = { cfgEmbIdleTimeoutSec = it; cfgTouched = true; onSaved("") },
            onEmbeddingMirrorUrlChange = { cfgEmbMirrorUrl = it; cfgTouched = true; onSaved("") },
            onEmbeddingBaseUrlChange = { cfgEmbBaseUrl = it; cfgTouched = true; onSaved("") },
            onEmbeddingModelChange = { cfgEmbModel = it; cfgTouched = true; onSaved("") },
            onEmbeddingApiKeyChange = { cfgEmbApiKey = it; cfgTouched = true; onSaved("") },
            onInstallLocalModel = { modelId ->
                runOp("mem:local:install:$modelId", "opFailed") {
                    store.installLocalEmbed(
                        modelId = modelId,
                        mirrorUrl = cfgEmbMirrorUrl.trim(),
                        activate = true,
                    )
                    store.t("memLocalInstallStarted")
                }
            },
            onUseLocalModel = { modelId, viaMesh, modelName ->
                runOp("mem:local:use:$modelId", "saveFailed") {
                    val embMap = mutableMapOf<String, Any?>(
                        "enabled" to true,
                        "provider" to "local",
                        "localModel" to modelId,
                    )
                    val idleVal = cfgEmbIdleTimeoutSec.trim().toIntOrNull()
                    if (idleVal != null && idleVal in 0..3600) {
                        embMap["idleTimeoutSec"] = idleVal
                    }
                    store.saveMemoryConfig(mapOf("embedding" to embMap))
                    cfgEmbMode = "local"
                    cfgEmbLocalModel = modelId
                    if (!isConfigDirty()) cfgTouched = false
                    loadStatus()
                    if (viaMesh) {
                        store.t("memMeshActivated", mapOf("name" to modelName.ifBlank { modelId }))
                    } else {
                        store.t("memLocalActivated")
                    }
                }
            },
            onCancelLocalInstall = {
                runOp("mem:local:cancel", "opFailed") {
                    store.cancelLocalEmbedInstall()
                    loadStatus()
                    store.t("memLocalCancelled")
                }
            },
            onUninstallLocalModel = { modelId ->
                runOp("mem:local:uninstall:$modelId", "delFailed") {
                    store.uninstallLocalEmbed(modelId = modelId, removeRuntime = false)
                    runCatching { store.loadSettings(fresh = true) }
                    if (!cfgTouched) {
                        syncConfig(store.settings?.memory)
                    }
                    loadStatus()
                    store.t("memLocalUninstalled")
                }
            },
            onStopLocalServer = {
                runOp("mem:local:stop", "opFailed") {
                    store.stopLocalEmbedServer()
                    loadStatus()
                    store.t("memLocalUnloaded")
                }
            },
            onSaveConfig = { scope.launch { saveConfig() } },
            onRunDream = {
                runOp("mem:dream", "opFailed") {
                    store.runMemoryDream()
                    loadStatus()
                    loadIndex()
                    loadMem()
                    store.t("memDreamDone")
                }
            },
            onReindex = {
                runOp("mem:reindex", "opFailed") {
                    val r = store.reindexMemory()
                    loadStatus()
                    loadMem()
                    store.t("memReindexDone", mapOf("docs" to r.docsIndexed, "chunks" to r.chunksIndexed))
                }
            },
            onImportMagpie = { mode ->
                runOp("mem:import:$mode", "opFailed") {
                    val r = store.importMagpieMemory(mode = mode)
                    loadStatus()
                    loadMem()
                    store.t("memImportDone", mapOf("imported" to r.imported, "skipped" to r.skipped))
                }
            },
        )
        return
    }

    SectionHeader(store.t("globalSharedMem"))
    SectionCard {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            OutlinedTextField(
                value = userMd,
                onValueChange = { next ->
                    if (next != userMd) {
                        userMd = next
                        userMdTouched = true
                        onSaved("")
                    }
                },
                placeholder = { Text(store.t("userMdPh")) },
                minLines = 4,
                maxLines = 16,
                shape = PebbleDimens.rowShape,
                colors = pebbleFieldColors(),
                modifier = Modifier.fillMaxWidth(),
            )
            Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                Text("_shared/USER.md", color = p.mute, fontSize = PebbleFont.secondary, fontFamily = MonoFont, modifier = Modifier.weight(1f))
                Button(
                    onClick = { scope.launch { saveUserMd() } },
                    enabled = userMdDirty && !userMdSaving && busy.isEmpty(),
                    colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                ) {
                    if (userMdSaving) {
                        CircularProgressIndicator(modifier = Modifier.size(16.dp), strokeWidth = 2.dp, color = p.onAccent)
                    } else {
                        Text(store.t("save"), fontSize = PebbleFont.secondary)
                    }
                }
            }
        }
    }

    SectionHeader(store.t("memIndexTitle"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp)) {
            MemoryIndexCollapsible(
                store = store,
                title = store.t("memIndexTitle"),
                pathFallback = "_shared/memory/MEMORY.md",
                doc = indexDoc,
                content = indexText,
                dirty = indexDirty,
                saving = indexSaving,
                accent = p.accent,
                onAccent = p.onAccent,
                onContentChange = { indexText = it; indexTouched = true; onSaved("") },
                onSave = { scope.launch { saveIndex() } },
            )
        }
    }

    MemoryBrowserCard(
        store = store,
        mem = mem,
        candidateCount = mem?.counts?.candidate ?: memStatus?.counts?.candidate ?: 0,
        memScope = memScope,
        memStatusFilter = memStatusFilter,
        memFilterKind = memFilterKind,
        memQuery = memQuery,
        memAdd = memAdd,
        addSeq = addSeq,
        editingId = editingId,
        busy = busy,
        onScopeChange = { sc -> memScope = sc; editingId = null; scope.launch { loadMem(scopeVal = sc) } },
        onStatusChange = { st -> memStatusFilter = st; editingId = null; scope.launch { loadMem(statusVal = st) } },
        onKindChange = { k -> memFilterKind = k; scope.launch { loadMem(kindVal = k) } },
        onQueryChange = { memQuery = it },
        onSearch = { q -> scope.launch { loadMem(q = q) } },
        onToggleAdd = { memAdd = !memAdd },
        onStartEdit = { editingId = it },
        onAddSubmit = { form ->
            if (form.text.isEmpty()) {
                onError(store.t("memContentReq"))
                return@MemoryBrowserCard
            }
            val payload = mutableMapOf<String, Any?>(
                "scope" to "global",
                "kind" to form.kind,
                "text" to form.text,
                "tags" to form.tags,
                "pin" to form.pin,
            )
            if (form.title.isNotEmpty()) payload["title"] = form.title
            if (form.why.isNotEmpty()) payload["why"] = form.why
            runOp("mem:save", "saveMemFailed") {
                store.saveMemory(payload)
                addSeq += 1
                memAdd = false
                loadMem()
                loadStatus()
                store.t("globalMemSaved")
            }
        },
        onEditSubmit = { item, form ->
            if (form.text.isEmpty()) {
                onError(store.t("memContentReq"))
                return@MemoryBrowserCard
            }
            runOp("mem:edit:${item.id}", "saveMemFailed") {
                store.patchMemory(
                    item.id,
                    mapOf(
                        "title" to form.title,
                        "kind" to form.kind,
                        "text" to form.text,
                        "tags" to form.tags,
                        "why" to form.why,
                        "pin" to form.pin,
                    ),
                )
                editingId = null
                loadMem()
                store.t("memUpdated")
            }
        },
        onTogglePin = { item ->
            runOp("mem:pin:${item.id}", "updateFailed") {
                store.patchMemory(item.id, mapOf("pin" to (item.pin != true)))
                loadMem()
                store.t("memUpdated")
            }
        },
        onApprove = { item ->
            runOp("mem:approve:${item.id}", "updateFailed") {
                store.patchMemory(item.id, mapOf("status" to "active"))
                loadMem()
                loadStatus()
                store.t("memApproved")
            }
        },
        onDismiss = { item ->
            runOp("mem:dismiss:${item.id}", "delFailed") {
                store.deleteMemory(item.id, dismiss = true)
                loadMem()
                loadStatus()
                store.t("memDismissed")
            }
        },
        onArchive = { item ->
            runOp("mem:archive:${item.id}", "updateFailed") {
                store.deleteMemory(item.id)
                loadMem()
                loadStatus()
                store.t("memArchived")
            }
        },
        onRestore = { item ->
            runOp("mem:restore:${item.id}", "updateFailed") {
                store.patchMemory(item.id, mapOf("status" to "active"))
                loadMem()
                loadStatus()
                store.t("memUpdated")
            }
        },
        onDeleteConfirm = { item ->
            onConfirm(
                ConfirmItem(
                    title = store.t("deleteMemTitle"),
                    message = store.t("deleteMemConfirm"),
                ) {
                    runOp("mem:del:${item.id}", "delFailed") {
                        store.deleteMemory(item.id, hard = true)
                        loadMem()
                        loadStatus()
                        store.t("memDeleted")
                    }
                },
            )
        },
    )
}
