package ai.pebble.android.ui.settings

import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.HarnessInfo
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.RoutineItem
import ai.pebble.android.data.containsIgnoreCaseAsciiFast
import ai.pebble.android.data.errText
import ai.pebble.android.data.formatShortTime
import ai.pebble.android.data.resolveHarnessDefaultModel
import ai.pebble.android.data.splitCompactModelDisplay
import ai.pebble.android.ui.bots.RoutineEditorSheet
import ai.pebble.android.ui.bots.RoutineRunsHistorySheet
import ai.pebble.android.ui.bots.TravelTimezoneBanner
import ai.pebble.android.ui.bots.formatRoutineTargetDeviceLabel
import ai.pebble.android.ui.bots.formatRoutineTrigger
import ai.pebble.android.ui.nav.PebbleRouter
import ai.pebble.android.ui.theme.BotAvatar
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.ConfirmItem
import ai.pebble.android.ui.theme.HarnessIcon
import ai.pebble.android.ui.theme.LoadingContent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.PebbleSegmentedSelector
import ai.pebble.android.ui.theme.PebbleSwitch
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.StatusIndicator
import ai.pebble.android.ui.theme.copyToClipboard
import ai.pebble.android.ui.theme.pebbleFieldColors
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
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
import kotlinx.coroutines.launch

internal enum class RoutineStatusFilter { ALL, ENABLED, ERROR, DISABLED }

private data class RoutineEditTarget(
    val botId: String,
    val routine: RoutineItem?,
    val allowBotSelection: Boolean,
)

private data class RoutineHistoryTarget(
    val botId: String,
    val routine: RoutineItem,
)

private data class RoutineDetailTarget(
    val botId: String,
    val routine: RoutineItem,
)

private data class RoutineModelPickerTarget(
    val botId: String,
    val routine: RoutineItem,
)

@Immutable
internal data class BotRoutineEntry(
    val botId: String,
    val botName: String,
    val routine: RoutineItem,
)

@Immutable
internal data class BotRoutineGroup(
    val botId: String,
    val botName: String,
    val botIndex: Int,
    val avatar: String?,
    val color: String?,
    val items: List<RoutineItem>,
)

@Immutable
internal data class ResolvedRoutineModel(
    val harnessId: String,
    val harnessLabel: String,
    val modelRaw: String,
    val shortModel: String,
    val isOverride: Boolean,
) {
    val summaryText: String
        get() = listOfNotNull(
            harnessLabel.takeIf { it.isNotEmpty() },
            shortModel.takeIf { it.isNotEmpty() },
        ).joinToString(" · ")
}

internal fun resolveEffectiveRoutineModel(
    routineHarness: String?,
    routineModel: String?,
    botHarness: String?,
    botModel: String?,
    defaultHarness: String?,
    harnessDefaultModel: (String) -> String,
    harnessLabel: (String) -> String,
    shortModelLabel: (harnessId: String, rawModel: String) -> String,
): ResolvedRoutineModel {
    val rtH = routineHarness?.trim().orEmpty()
    val rtM = routineModel?.trim().orEmpty()
    val bH = botHarness?.trim().orEmpty().ifEmpty { defaultHarness?.trim().orEmpty() }
    val bM = botModel?.trim().orEmpty().ifEmpty { if (bH.isNotEmpty()) harnessDefaultModel(bH) else "" }
    val isOverride = rtH.isNotEmpty() || rtM.isNotEmpty()
    val effectiveH = rtH.ifEmpty { bH }
    val effectiveM = when {
        rtM.isNotEmpty() -> rtM
        rtH.isNotEmpty() && rtH != bH -> harnessDefaultModel(rtH)
        else -> bM
    }
    val hLabel = if (effectiveH.isNotEmpty()) harnessLabel(effectiveH) else ""
    val mShort = if (effectiveM.isNotEmpty()) shortModelLabel(effectiveH, effectiveM) else ""
    return ResolvedRoutineModel(
        harnessId = effectiveH,
        harnessLabel = hLabel,
        modelRaw = effectiveM,
        shortModel = mShort,
        isOverride = isOverride,
    )
}

internal fun isRoutineFailing(rt: RoutineItem): Boolean = rt.enabled != false && rt.isErrorActive

internal fun collectRoutineEntries(
    bots: List<BotStatus>,
    routines: Map<String, List<RoutineItem>>,
): List<BotRoutineEntry> = buildList {
    val seenBots = HashSet<String>(bots.size * 2)
    for (bot in bots) {
        seenBots.add(bot.id)
        for (rt in routines[bot.id].orEmpty()) {
            add(BotRoutineEntry(botId = bot.id, botName = bot.displayName, routine = rt))
        }
    }
    var hasExtra = false
    for (bid in routines.keys) {
        if (bid !in seenBots) {
            hasExtra = true
            break
        }
    }
    if (hasExtra) {
        for ((bid, list) in routines.entries.sortedBy { it.key }) {
            if (bid in seenBots) continue
            for (rt in list) {
                val bn = rt.botName?.trim().orEmpty().ifEmpty { bid }
                add(BotRoutineEntry(botId = bid, botName = bn, routine = rt))
            }
        }
    }
}

internal fun filterAndGroupRoutines(
    allEntries: List<BotRoutineEntry>,
    bots: List<BotStatus>,
    botFilter: String,
    statusFilter: RoutineStatusFilter,
    query: String,
    targetDeviceLabel: (String?) -> String? = { it },
    harnessLabel: (String?) -> String = { it.orEmpty() },
): List<BotRoutineGroup> {
    val q = query.trim().lowercase()
    val hasQ = q.isNotEmpty()
    val byBot = LinkedHashMap<String, MutableList<RoutineItem>>()
    val fallbackNames = HashMap<String, String>()
    for (entry in allEntries) {
        if (botFilter.isNotEmpty() && entry.botId != botFilter) continue
        val rt = entry.routine
        val statusOk = when (statusFilter) {
            RoutineStatusFilter.ALL -> true
            RoutineStatusFilter.ENABLED -> rt.enabled == true
            RoutineStatusFilter.DISABLED -> rt.enabled != true
            RoutineStatusFilter.ERROR -> isRoutineFailing(rt)
        }
        if (!statusOk) continue
        if (hasQ) {
            val matched = containsIgnoreCaseAsciiFast(rt.name, q) ||
                containsIgnoreCaseAsciiFast(rt.id, q) ||
                containsIgnoreCaseAsciiFast(entry.botId, q) ||
                containsIgnoreCaseAsciiFast(entry.botName, q) ||
                containsIgnoreCaseAsciiFast(rt.prompt, q) ||
                containsIgnoreCaseAsciiFast(rt.cron, q) ||
                containsIgnoreCaseAsciiFast(rt.dailyAt, q) ||
                containsIgnoreCaseAsciiFast(rt.watchCommand, q) ||
                containsIgnoreCaseAsciiFast(rt.targetDevice, q) ||
                containsIgnoreCaseAsciiFast(rt.harness, q) ||
                containsIgnoreCaseAsciiFast(rt.model, q) ||
                containsIgnoreCaseAsciiFast(rt.lastRun?.error, q) ||
                containsIgnoreCaseAsciiFast(targetDeviceLabel(rt.targetDevice), q) ||
                containsIgnoreCaseAsciiFast(harnessLabel(rt.harness), q)
            if (!matched) continue
        }
        byBot.getOrPut(entry.botId) { mutableListOf() }.add(rt)
        fallbackNames[entry.botId] = entry.botName
    }
    if (byBot.isEmpty()) return emptyList()
    return buildList(byBot.size) {
        bots.forEachIndexed { idx, bot ->
            val items = byBot.remove(bot.id)
            if (!items.isNullOrEmpty()) {
                add(
                    BotRoutineGroup(
                        botId = bot.id,
                        botName = bot.displayName,
                        botIndex = idx,
                        avatar = bot.avatar,
                        color = bot.color,
                        items = items,
                    ),
                )
            }
        }
        if (byBot.isNotEmpty()) {
            for ((bid, items) in byBot.entries.sortedBy { it.key }) {
                if (items.isEmpty()) continue
                add(
                    BotRoutineGroup(
                        botId = bid,
                        botName = fallbackNames[bid] ?: bid,
                        botIndex = size,
                        avatar = null,
                        color = null,
                        items = items,
                    ),
                )
            }
        }
    }
}

private fun resolveShortModelLabel(store: PebbleStore, harnessId: String, rawModel: String): String {
    val cleanM = rawModel.trim()
    if (cleanM.isEmpty()) return ""
    val cleanH = harnessId.trim()
    val catalog = if (cleanH.isNotEmpty()) store.models[cleanH] else null
    val names = if (cleanH.isNotEmpty()) store.modelNames[cleanH] else null
    return splitCompactModelDisplay(cleanM, catalog, cleanM, names).label
}

private fun resolveRoutineHarnessesForPicker(store: PebbleStore, currentHarness: String): List<HarnessInfo> {
    val installed = installedHarnessList(store)
    val cleanH = currentHarness.trim()
    return buildList {
        val seen = mutableSetOf<String>()
        if (cleanH.isNotEmpty()) {
            val matched = store.settings?.harnesses?.firstOrNull { it.id == cleanH }
                ?: HarnessInfo(id = cleanH, label = cleanH, installed = true)
            if (seen.add(matched.id)) add(matched)
        }
        installed.forEach { if (seen.add(it.id)) add(it) }
        if (isEmpty()) {
            store.settings?.harnesses.orEmpty().forEach { if (seen.add(it.id)) add(it) }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
fun RoutinesSettingsTab(
    store: PebbleStore,
    router: PebbleRouter,
    onError: (String) -> Unit,
    onSaved: (String) -> Unit,
    onConfirm: (ConfirmItem) -> Unit,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()

    var loading by remember { mutableStateOf(false) }
    var statusFilter by remember { mutableStateOf(RoutineStatusFilter.ALL) }
    var botFilter by remember { mutableStateOf("") }
    var botFilterMenuOpen by remember { mutableStateOf(false) }
    var query by remember { mutableStateOf("") }
    var editTarget by remember { mutableStateOf<RoutineEditTarget?>(null) }
    var historyTarget by remember { mutableStateOf<RoutineHistoryTarget?>(null) }
    var detailTarget by remember { mutableStateOf<RoutineDetailTarget?>(null) }
    var modelPickerTarget by remember { mutableStateOf<RoutineModelPickerTarget?>(null) }
    var modelSaving by remember { mutableStateOf(false) }
    var modelSaveErr by remember { mutableStateOf("") }

    val allEntries = remember(store.bots, store.routines) { collectRoutineEntries(store.bots, store.routines) }
    val totalCount = allEntries.size
    val errorCount = remember(allEntries) { allEntries.count { isRoutineFailing(it.routine) } }
    val grouped = remember(allEntries, store.bots, botFilter, statusFilter, query, store.langRevision) {
        filterAndGroupRoutines(
            allEntries = allEntries,
            bots = store.bots,
            botFilter = botFilter,
            statusFilter = statusFilter,
            query = query,
            targetDeviceLabel = { formatRoutineTargetDeviceLabel(it, store) },
            harnessLabel = { harnessDisplayLabel(it, store) },
        )
    }

    val usedHarnesses = remember(grouped, store.bots, store.settings) {
        buildSet {
            val defH = store.settings?.defaultHarness?.trim().orEmpty()
            if (defH.isNotEmpty()) add(defH)
            for (g in grouped) {
                val botH = store.botById(g.botId)?.harness?.trim().orEmpty()
                if (botH.isNotEmpty()) add(botH)
                for (rt in g.items) {
                    val rtH = rt.harness?.trim().orEmpty()
                    if (rtH.isNotEmpty()) add(rtH)
                }
            }
        }
    }

    LaunchedEffect(store.isConnected, usedHarnesses) {
        if (!store.isConnected) return@LaunchedEffect
        for (h in usedHarnesses) {
            if (store.models[h].isNullOrEmpty()) {
                runCatching { store.loadModels(h) }
            }
        }
    }

    suspend fun reloadAll(silent: Boolean) {
        if (!store.isConnected) return
        if (!silent) loading = true
        try {
            store.fetchAllRoutines()
            onError("")
        } catch (e: Throwable) {
            onError(errText(e, store.t("connFailed")))
        } finally {
            if (!silent) loading = false
        }
    }

    LaunchedEffect(store.isConnected, store.activeServerId, store.authToken, store.bots.size) {
        if (!store.isConnected) return@LaunchedEffect
        if (store.settings == null) {
            runCatching { store.loadSettings() }
        }
        if (store.clusterStatus == null) {
            runCatching { store.refreshClusterStatus() }
        }
        reloadAll(silent = totalCount > 0)
    }

    editTarget?.let { target ->
        ModalBottomSheet(
            onDismissRequest = { editTarget = null },
            sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
            containerColor = p.page,
        ) {
            RoutineEditorSheet(
                store = store,
                botId = target.botId,
                routine = target.routine,
                allowBotSelection = target.allowBotSelection,
                onDismiss = { editTarget = null },
            )
        }
    }

    historyTarget?.let { target ->
        ModalBottomSheet(
            onDismissRequest = { historyTarget = null },
            sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
            containerColor = p.page,
        ) {
            RoutineRunsHistorySheet(
                store = store,
                botId = target.botId,
                routine = target.routine,
                onSelectTask = { taskId, title ->
                    historyTarget = null
                    router.leaveSettings()
                    router.selectedBotId = target.botId
                    router.openTaskById(target.botId, taskId, title)
                },
                onDismiss = { historyTarget = null },
            )
        }
    }

    detailTarget?.let { target ->
        val latestRt = store.routines[target.botId]?.firstOrNull { it.id == target.routine.id } ?: target.routine
        val bot = store.botById(target.botId)
        val botIndex = store.bots.indexOfFirst { it.id == target.botId }.coerceAtLeast(0)
        val botPal = p.bot(target.botId, botIndex, bot?.color)
        val effectiveModel = remember(latestRt, bot, store.settings, store.modelsGeneration, store.langRevision) {
            resolveEffectiveRoutineModel(
                routineHarness = latestRt.harness,
                routineModel = latestRt.model,
                botHarness = bot?.harness,
                botModel = bot?.model,
                defaultHarness = store.settings?.defaultHarness,
                harnessDefaultModel = { h -> resolveHarnessDefaultModel(h, store.settings) },
                harnessLabel = { h -> harnessDisplayLabel(h, store) },
                shortModelLabel = { h, m -> resolveShortModelLabel(store, h, m) },
            )
        }
        ModalBottomSheet(
            onDismissRequest = { detailTarget = null },
            sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
            containerColor = p.page,
        ) {
            RoutineDetailSheet(
                store = store,
                botId = target.botId,
                botName = bot?.displayName ?: target.botId,
                botIndex = botIndex,
                botAvatar = bot?.avatar,
                botColor = bot?.color,
                botAccent = botPal.accent,
                routine = latestRt,
                effectiveModel = effectiveModel,
                onToggleEnabled = { enabled ->
                    scope.launch {
                        runCatching { store.updateRoutine(target.botId, latestRt.id, mapOf("enabled" to enabled)) }
                            .onSuccess { onError("") }
                            .onFailure { onError(errText(it, store.t("rtStatusUpdateFailed"))) }
                    }
                },
                onRunNow = {
                    onError("")
                    onSaved("")
                    scope.launch {
                        runCatching { store.runRoutine(target.botId, latestRt.id) }
                            .onFailure { onError(errText(it, store.t("rtRunFailed"))) }
                    }
                },
                onOpenLatestRun = { taskId ->
                    detailTarget = null
                    router.leaveSettings()
                    router.selectedBotId = target.botId
                    router.openTaskById(target.botId, taskId, latestRt.name ?: latestRt.id)
                },
                onOpenRuns = {
                    detailTarget = null
                    historyTarget = RoutineHistoryTarget(botId = target.botId, routine = latestRt)
                },
                onOpenEdit = {
                    detailTarget = null
                    editTarget = RoutineEditTarget(botId = target.botId, routine = latestRt, allowBotSelection = false)
                },
                onOpenModelPicker = {
                    modelSaveErr = ""
                    modelPickerTarget = RoutineModelPickerTarget(botId = target.botId, routine = latestRt)
                },
                onCopyWebhook = { path ->
                    val base = store.baseURL.trimEnd('/')
                    copyToClipboard(context, "$base$path")
                    onError("")
                    onSaved(store.t("rtWebhookCopied"))
                },
                onAckError = { clear ->
                    scope.launch {
                        runCatching { store.ackRoutineError(target.botId, latestRt.id, clear = clear) }
                            .onSuccess { onError("") }
                            .onFailure { onError(errText(it, store.t("opFailed"))) }
                    }
                },
                onDelete = {
                    detailTarget = null
                    onConfirm(
                        ConfirmItem(
                            title = store.t("rtDeleteTitle", mapOf("name" to (latestRt.name ?: latestRt.id))),
                            message = store.t("rtDeleteDesc"),
                        ) {
                            scope.launch {
                                runCatching { store.deleteRoutine(target.botId, latestRt.id) }
                                    .onFailure { onError(errText(it, store.t("opFailed"))) }
                            }
                        },
                    )
                },
                onDismiss = { detailTarget = null },
            )
        }
    }

    modelPickerTarget?.let { target ->
        val latestRt = store.routines[target.botId]?.firstOrNull { it.id == target.routine.id } ?: target.routine
        val bot = store.botById(target.botId)
        val botIndex = store.bots.indexOfFirst { it.id == target.botId }.coerceAtLeast(0)
        val botPal = p.bot(target.botId, botIndex, bot?.color)
        val botDefault = remember(bot, store.settings, store.modelsGeneration, store.langRevision) {
            resolveEffectiveRoutineModel(
                routineHarness = null,
                routineModel = null,
                botHarness = bot?.harness,
                botModel = bot?.model,
                defaultHarness = store.settings?.defaultHarness,
                harnessDefaultModel = { h -> resolveHarnessDefaultModel(h, store.settings) },
                harnessLabel = { h -> harnessDisplayLabel(h, store) },
                shortModelLabel = { h, m -> resolveShortModelLabel(store, h, m) },
            )
        }
        val followBotLabel = if (botDefault.harnessLabel.isNotEmpty()) {
            store.t("rtHarnessFollowBot", mapOf("harness" to botDefault.harnessLabel))
        } else {
            store.t("rtHarnessFollowBotPlain")
        }
        val pickerHarnesses = remember(latestRt.harness, store.settings?.harnesses) {
            resolveRoutineHarnessesForPicker(store, latestRt.harness.orEmpty())
        }
        ModelPickerSheet(
            store = store,
            title = latestRt.name ?: latestRt.id,
            harnesses = pickerHarnesses,
            initialHarness = latestRt.harness?.trim().orEmpty(),
            currentModel = latestRt.model?.trim().orEmpty(),
            allowDefault = true,
            unifiedHarnessMode = true,
            allowFollowParent = true,
            followParentLabel = followBotLabel,
            followParentSub = botDefault.shortModel,
            accentColor = botPal.accent,
            loading = modelSaving,
            externalError = modelSaveErr,
            autoDismiss = false,
            onDismiss = {
                if (!modelSaving) {
                    modelSaveErr = ""
                    modelPickerTarget = null
                }
            },
            onSelectHarnessModel = { nextH, nextM ->
                scope.launch {
                    modelSaving = true
                    modelSaveErr = ""
                    runCatching {
                        store.updateRoutine(
                            target.botId,
                            latestRt.id,
                            mapOf("harness" to nextH.trim(), "model" to nextM.trim()),
                        )
                    }.onSuccess {
                        modelPickerTarget = null
                        onError("")
                        onSaved(store.t("settingsSaved"))
                    }.onFailure {
                        modelSaveErr = errText(it, store.t("rtSaveFailed"))
                    }
                    modelSaving = false
                }
            },
        )
    }

    if (!store.isConnected) {
        SectionCard {
            Text(
                text = store.t("notConnectedHost"),
                color = p.mute,
                fontSize = PebbleFont.secondary,
                modifier = Modifier.padding(14.dp),
            )
        }
        return
    }

    if (store.activeTravelTimezoneChange != null) {
        TravelTimezoneBanner(store = store, embeddedInCard = false)
    }

    val filterTabs = remember(errorCount, store.langRevision) {
        val errorTabLabel = if (errorCount > 0) "${store.t("rtFilterError")} ($errorCount)" else store.t("rtFilterError")
        listOf(
            RoutineStatusFilter.ALL to store.t("rtFilterAll"),
            RoutineStatusFilter.ENABLED to store.t("rtFilterEnabled"),
            RoutineStatusFilter.ERROR to errorTabLabel,
            RoutineStatusFilter.DISABLED to store.t("rtFilterDisabled"),
        )
    }

    SectionCard {
        Column(
            modifier = Modifier.padding(horizontal = 12.dp, vertical = 10.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Button(
                    onClick = {
                        val initialBot = botFilter.ifEmpty { store.bots.firstOrNull()?.id.orEmpty() }
                        editTarget = RoutineEditTarget(botId = initialBot, routine = null, allowBotSelection = true)
                    },
                    enabled = store.bots.isNotEmpty(),
                    colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                    contentPadding = PaddingValues(horizontal = 14.dp, vertical = 6.dp),
                ) {
                    Icon(painterResource(PebbleIcons.Add), contentDescription = null, modifier = Modifier.size(16.dp))
                    Spacer(Modifier.width(4.dp))
                    Text(store.t("rtAddForBot"), fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                }
                Spacer(Modifier.weight(1f))
                if (totalCount > 0) {
                    Text(
                        text = store.t("rtCount", mapOf("n" to totalCount)),
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        maxLines = 1,
                    )
                }
                IconButton(
                    onClick = { scope.launch { reloadAll(silent = false) } },
                    enabled = !loading,
                ) {
                    LoadingContent(loading = loading, color = p.accent) {
                        Icon(
                            painterResource(PebbleIcons.Refresh),
                            contentDescription = store.t("refresh"),
                            tint = p.text2,
                            modifier = Modifier.size(18.dp),
                        )
                    }
                }
            }

            PebbleSegmentedSelector(
                options = filterTabs,
                selected = statusFilter,
                fontSize = PebbleFont.caption,
                onSelect = { statusFilter = it },
            )

            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                OutlinedTextField(
                    value = query,
                    onValueChange = { query = it },
                    placeholder = { Text(store.t("rtSearchPh"), fontSize = PebbleFont.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis) },
                    leadingIcon = { Icon(painterResource(PebbleIcons.Search), contentDescription = null, tint = p.mute, modifier = Modifier.size(18.dp)) },
                    trailingIcon = if (query.isNotEmpty()) {
                        {
                            IconButton(onClick = { query = "" }) {
                                Icon(painterResource(PebbleIcons.Close), contentDescription = store.t("clear"), tint = p.mute, modifier = Modifier.size(18.dp))
                            }
                        }
                    } else {
                        null
                    },
                    singleLine = true,
                    shape = PebbleDimens.rowShape,
                    colors = pebbleFieldColors(),
                    modifier = Modifier.weight(1f),
                )
                if (store.bots.isNotEmpty()) {
                    val activeBotLabel = if (botFilter.isEmpty()) {
                        store.t("rtFilterBotAll")
                    } else {
                        store.botById(botFilter)?.displayName ?: botFilter
                    }
                    Box {
                        OutlinedButton(
                            onClick = { botFilterMenuOpen = true },
                            shape = PebbleDimens.rowShape,
                            contentPadding = PaddingValues(horizontal = 10.dp, vertical = 10.dp),
                            modifier = Modifier.widthIn(max = 136.dp),
                        ) {
                            Text(
                                text = activeBotLabel,
                                color = p.text,
                                fontSize = PebbleFont.caption,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                            Spacer(Modifier.width(2.dp))
                            Icon(
                                painterResource(PebbleIcons.ArrowDropDown),
                                contentDescription = store.t("rtBotField"),
                                tint = p.mute,
                                modifier = Modifier.size(16.dp),
                            )
                        }
                        DropdownMenu(
                            expanded = botFilterMenuOpen,
                            onDismissRequest = { botFilterMenuOpen = false },
                            containerColor = p.card,
                        ) {
                            DropdownMenuItem(
                                text = { Text(store.t("rtFilterBotAll"), color = p.text, fontSize = PebbleFont.body) },
                                onClick = {
                                    botFilter = ""
                                    botFilterMenuOpen = false
                                },
                            )
                            store.bots.forEach { b ->
                                DropdownMenuItem(
                                    text = { Text(b.displayName, color = p.text, fontSize = PebbleFont.body) },
                                    onClick = {
                                        botFilter = b.id
                                        botFilterMenuOpen = false
                                    },
                                )
                            }
                        }
                    }
                }
            }
        }
    }

    if (loading && totalCount == 0) {
        SectionCard {
            Row(
                modifier = Modifier.fillMaxWidth().padding(16.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                CircularProgressIndicator(modifier = Modifier.size(18.dp), strokeWidth = 2.dp, color = p.accent)
                Text(store.t("loading"), color = p.mute, fontSize = PebbleFont.secondary)
            }
        }
    } else if (store.bots.isEmpty()) {
        SectionCard {
            Text(
                text = store.t("rtNoBots"),
                color = p.mute,
                fontSize = PebbleFont.secondary,
                modifier = Modifier.padding(14.dp),
            )
        }
    } else if (grouped.isEmpty()) {
        SectionCard {
            Text(
                text = store.t(if (totalCount == 0) "rtEmpty" else "rtEmptyFiltered"),
                color = p.mute,
                fontSize = PebbleFont.secondary,
                modifier = Modifier.padding(14.dp),
            )
        }
    } else {
        grouped.forEach { group ->
            val bot = store.botById(group.botId)
            val botPal = p.bot(group.botId, group.botIndex, group.color)
            val botDefaultModel = remember(bot, store.settings, store.modelsGeneration, store.langRevision) {
                resolveEffectiveRoutineModel(
                    routineHarness = null,
                    routineModel = null,
                    botHarness = bot?.harness,
                    botModel = bot?.model,
                    defaultHarness = store.settings?.defaultHarness,
                    harnessDefaultModel = { h -> resolveHarnessDefaultModel(h, store.settings) },
                    harnessLabel = { h -> harnessDisplayLabel(h, store) },
                    shortModelLabel = { h, m -> resolveShortModelLabel(store, h, m) },
                )
            }

            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(start = 4.dp, end = 4.dp, top = 8.dp, bottom = 2.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                BotAvatar(
                    id = group.botId,
                    size = 28.dp,
                    index = group.botIndex,
                    avatar = group.avatar,
                    color = group.color,
                    showBusyDot = false,
                )
                Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(1.dp)) {
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        Text(
                            text = group.botName,
                            color = p.text,
                            fontSize = PebbleFont.secondary,
                            fontWeight = FontWeight.SemiBold,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                        Text(
                            text = "· ${store.t("rtCount", mapOf("n" to group.items.size))}",
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                            maxLines = 1,
                        )
                    }
                    if (botDefaultModel.summaryText.isNotEmpty()) {
                        Text(
                            text = botDefaultModel.summaryText,
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
                if (group.items.any { it.isErrorActive }) {
                    TextButton(
                        onClick = {
                            scope.launch {
                                runCatching { store.ackAllRoutineErrors(group.botId) }
                                    .onSuccess { onError("") }
                                    .onFailure { onError(errText(it, store.t("opFailed"))) }
                            }
                        },
                        contentPadding = PaddingValues(horizontal = 8.dp, vertical = 2.dp),
                    ) {
                        Text(store.t("rtAckAllErrors"), fontSize = PebbleFont.caption, color = p.accent)
                    }
                }
                IconButton(
                    onClick = { editTarget = RoutineEditTarget(botId = group.botId, routine = null, allowBotSelection = false) },
                ) {
                    Icon(
                        painterResource(PebbleIcons.Add),
                        contentDescription = store.t("addShort"),
                        tint = p.accent,
                        modifier = Modifier.size(18.dp),
                    )
                }
            }

            SectionCard {
                Column(modifier = Modifier.fillMaxWidth()) {
                    group.items.forEachIndexed { idx, rt ->
                        if (idx > 0) CardDivider()
                        val running = rt.running == true
                        val hasWatch = !rt.watchCommand?.trim().isNullOrEmpty()
                        val watchExit = rt.watchState?.lastExitCode ?: 0
                        val lastErr = rt.lastRun?.error?.trim().orEmpty()
                        val watchErr = if (hasWatch && watchExit != 0) store.t("rtWatchFailed", mapOf("code" to watchExit)) else ""
                        val errLine = lastErr.ifEmpty { watchErr }
                        val isActiveErr = !running && rt.isErrorActive
                        val isAckedErr = !running && rt.isErrorAcked

                        val statusDisplay = when {
                            running -> Triple(store.t("rtStatusRunning"), p.sageInk, true)
                            isActiveErr -> Triple(store.t("rtStatusError"), p.danger, true)
                            isAckedErr -> Triple(store.t("rtErrorAcked"), p.mute, false)
                            rt.enabled != true -> Triple(store.t("rtDisabled"), p.mute, false)
                            rt.isTargetOffline -> Triple(store.t("rtTargetOffline"), p.mute, false)
                            rt.lastRun?.status == "ok" -> Triple(store.t("rtStatusOk"), p.sageInk, true)
                            rt.lastRun?.status == "silent" -> Triple(store.t("rtStatusSilent"), p.mute, false)
                            rt.lastRun?.status == "skipped" -> Triple(store.t("rtStatusSkipped"), p.mute, false)
                            else -> null
                        }

                        val effectiveModel = remember(rt, bot, store.settings, store.modelsGeneration, store.langRevision) {
                            resolveEffectiveRoutineModel(
                                routineHarness = rt.harness,
                                routineModel = rt.model,
                                botHarness = bot?.harness,
                                botModel = bot?.model,
                                defaultHarness = store.settings?.defaultHarness,
                                harnessDefaultModel = { h -> resolveHarnessDefaultModel(h, store.settings) },
                                harnessLabel = { h -> harnessDisplayLabel(h, store) },
                                shortModelLabel = { h, m -> resolveShortModelLabel(store, h, m) },
                            )
                        }

                        val scheduleMeta = remember(rt, store.langRevision) {
                            val trig = formatRoutineTrigger(rt, store::t)
                            val nextStamp = if (rt.enabled == true) formatShortTime(rt.nextRunAt) else ""
                            val lastRunStamp = formatShortTime(rt.lastRun?.finishedAt ?: rt.lastRun?.startedAt)
                            val timeSummary = when {
                                nextStamp.isNotEmpty() -> store.t("rtNextAt", mapOf("time" to nextStamp))
                                lastRunStamp.isNotEmpty() -> store.t("rtLastRun", mapOf("time" to lastRunStamp))
                                else -> ""
                            }
                            listOfNotNull(trig.ifEmpty { null }, timeSummary.ifEmpty { null }).joinToString(" · ")
                        }

                        Column(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clickable { detailTarget = RoutineDetailTarget(botId = group.botId, routine = rt) }
                                .padding(start = 14.dp, end = 6.dp, top = 4.dp, bottom = 2.dp),
                        ) {
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(2.dp),
                            ) {
                                Text(
                                    text = rt.name ?: rt.id,
                                    color = p.text,
                                    fontSize = PebbleFont.cardTitle,
                                    fontWeight = FontWeight.SemiBold,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                    modifier = Modifier.weight(1f),
                                )
                                IconButton(
                                    onClick = {
                                        onError("")
                                        onSaved("")
                                        scope.launch {
                                            runCatching { store.runRoutine(group.botId, rt.id) }
                                                .onFailure { onError(errText(it, store.t("rtRunFailed"))) }
                                        }
                                    },
                                    enabled = !running,
                                ) {
                                    if (running) {
                                        CircularProgressIndicator(
                                            modifier = Modifier.size(16.dp),
                                            strokeWidth = 2.dp,
                                            color = p.accent,
                                        )
                                    } else {
                                        Icon(
                                            painterResource(PebbleIcons.PlayArrow),
                                            contentDescription = store.t("rtRunNow"),
                                            tint = p.text2,
                                            modifier = Modifier.size(18.dp),
                                        )
                                    }
                                }
                                PebbleSwitch(
                                    checked = rt.enabled == true,
                                    onCheckedChange = { enabled ->
                                        scope.launch {
                                            runCatching { store.updateRoutine(group.botId, rt.id, mapOf("enabled" to enabled)) }
                                                .onSuccess { onError("") }
                                                .onFailure { onError(errText(it, store.t("rtStatusUpdateFailed"))) }
                                        }
                                    },
                                )
                            }

                            Row(
                                modifier = Modifier.fillMaxWidth().padding(end = 8.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(5.dp),
                            ) {
                                if (statusDisplay != null) {
                                    StatusIndicator(
                                        text = statusDisplay.first,
                                        color = statusDisplay.second,
                                        showDot = statusDisplay.third,
                                    )
                                    Text("·", color = p.mute, fontSize = PebbleFont.caption)
                                }
                                Box(
                                    modifier = Modifier
                                        .heightIn(min = 48.dp)
                                        .clickable {
                                            modelSaveErr = ""
                                            modelPickerTarget = RoutineModelPickerTarget(botId = group.botId, routine = rt)
                                        },
                                    contentAlignment = Alignment.Center,
                                ) {
                                    Surface(
                                        color = p.s1,
                                        shape = CircleShape,
                                        modifier = Modifier.widthIn(max = 176.dp),
                                    ) {
                                        Row(
                                            modifier = Modifier.padding(horizontal = 8.dp, vertical = 3.dp),
                                            verticalAlignment = Alignment.CenterVertically,
                                            horizontalArrangement = Arrangement.spacedBy(4.dp),
                                        ) {
                                            if (effectiveModel.isOverride) {
                                                Box(
                                                    modifier = Modifier
                                                        .size(6.dp)
                                                        .clip(CircleShape)
                                                        .background(botPal.accent),
                                                )
                                            }
                                            if (effectiveModel.harnessId.isNotEmpty()) {
                                                HarnessIcon(id = effectiveModel.harnessId, size = 13.dp)
                                            }
                                            val capsuleLabel = effectiveModel.summaryText.ifEmpty { store.t("statModel") }
                                            Text(
                                                text = capsuleLabel,
                                                color = if (effectiveModel.isOverride) p.text else p.text2,
                                                fontSize = PebbleFont.caption,
                                                fontWeight = if (effectiveModel.isOverride) FontWeight.Medium else FontWeight.Normal,
                                                maxLines = 1,
                                                overflow = TextOverflow.Ellipsis,
                                            )
                                        }
                                    }
                                }
                                if (scheduleMeta.isNotEmpty()) {
                                    Text("·", color = p.mute, fontSize = PebbleFont.caption)
                                    Text(
                                        text = scheduleMeta,
                                        color = p.text2,
                                        fontSize = PebbleFont.caption,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                        modifier = Modifier.weight(1f),
                                    )
                                }
                            }

                            if (isActiveErr && errLine.isNotEmpty()) {
                                Text(
                                    text = errLine,
                                    color = p.danger,
                                    fontSize = PebbleFont.caption,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                    modifier = Modifier.padding(end = 8.dp, bottom = 6.dp),
                                )
                            }
                        }
                    }
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun RoutineDetailSheet(
    store: PebbleStore,
    botId: String,
    botName: String,
    botIndex: Int,
    botAvatar: String?,
    botColor: String?,
    botAccent: androidx.compose.ui.graphics.Color,
    routine: RoutineItem,
    effectiveModel: ResolvedRoutineModel,
    onToggleEnabled: (Boolean) -> Unit,
    onRunNow: () -> Unit,
    onOpenLatestRun: (String) -> Unit,
    onOpenRuns: () -> Unit,
    onOpenEdit: () -> Unit,
    onOpenModelPicker: () -> Unit,
    onCopyWebhook: (String) -> Unit,
    onAckError: (clear: Boolean) -> Unit,
    onDelete: () -> Unit,
    onDismiss: () -> Unit,
) {
    val p = LocalPalette.current
    val running = routine.running == true
    val hasWatch = !routine.watchCommand?.trim().isNullOrEmpty()
    val watchExit = routine.watchState?.lastExitCode ?: 0
    val lastErr = routine.lastRun?.error?.trim().orEmpty()
    val watchErr = if (hasWatch && watchExit != 0) store.t("rtWatchFailed", mapOf("code" to watchExit)) else ""
    val errLine = lastErr.ifEmpty { watchErr }
    val isActiveErr = !running && routine.isErrorActive
    val isAckedErr = !running && routine.isErrorAcked
    val latestTaskId = routine.latestTaskId

    val statusDisplay = when {
        running -> Triple(store.t("rtStatusRunning"), p.sageInk, true)
        isActiveErr -> Triple(store.t("rtStatusError"), p.danger, true)
        isAckedErr -> Triple(store.t("rtErrorAcked"), p.mute, false)
        routine.enabled != true -> Triple(store.t("rtDisabled"), p.mute, false)
        routine.isTargetOffline -> Triple(store.t("rtTargetOffline"), p.mute, false)
        routine.lastRun?.status == "ok" -> Triple(store.t("rtStatusOk"), p.sageInk, true)
        routine.lastRun?.status == "silent" -> Triple(store.t("rtStatusSilent"), p.mute, false)
        routine.lastRun?.status == "skipped" -> Triple(store.t("rtStatusSkipped"), p.mute, false)
        else -> null
    }

    val trig = formatRoutineTrigger(routine, store::t)
    val nextStamp = if (routine.enabled == true) formatShortTime(routine.nextRunAt) else ""
    val lastRunStamp = formatShortTime(routine.lastRun?.finishedAt ?: routine.lastRun?.startedAt)
    val targetDeviceLabel = formatRoutineTargetDeviceLabel(routine.targetDevice, store)
    val workloadLabel = when {
        routine.activeWorkload?.state == "active" -> store.t("rtWorkloadActiveOn", mapOf("host" to routine.activeWorkload.displayHost))
        !routine.workloadKey.isNullOrBlank() -> "#${routine.workloadKey.trim()}"
        else -> null
    }
    val envLabel = routine.envRefs?.takeIf { it.isNotEmpty() }?.let { store.t("envRefsCount", mapOf("n" to it.size)) }
    val tzLabel = routine.timezone?.trim()?.takeIf { it.isNotEmpty() }

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .navigationBarsPadding()
            .padding(horizontal = 16.dp)
            .padding(bottom = 20.dp)
            .verticalScroll(rememberScrollState()),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            BotAvatar(
                id = botId,
                size = 32.dp,
                index = botIndex,
                avatar = botAvatar,
                color = botColor,
                showBusyDot = false,
            )
            Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(
                    text = routine.name ?: routine.id,
                    color = p.text,
                    fontSize = PebbleFont.title,
                    fontWeight = FontWeight.Bold,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
                Text(
                    text = botName,
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            IconButton(onClick = onDismiss) {
                Icon(
                    painterResource(PebbleIcons.Close),
                    contentDescription = store.t("close"),
                    tint = p.text2,
                )
            }
        }

        SectionCard {
            Column(modifier = Modifier.fillMaxWidth()) {
                Row(
                    modifier = Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        text = store.t("rtEnabled"),
                        color = p.text,
                        fontSize = PebbleFont.body,
                        modifier = Modifier.weight(1f),
                    )
                    if (statusDisplay != null) {
                        StatusIndicator(
                            text = statusDisplay.first,
                            color = statusDisplay.second,
                            showDot = statusDisplay.third,
                        )
                    }
                    PebbleSwitch(
                        checked = routine.enabled == true,
                        onCheckedChange = onToggleEnabled,
                    )
                }

                CardDivider()

                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(min = 48.dp)
                        .clickable { onOpenModelPicker() }
                        .padding(horizontal = 14.dp, vertical = 10.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        text = store.t("statModel"),
                        color = p.text2,
                        fontSize = PebbleFont.body,
                        modifier = Modifier.weight(1f),
                    )
                    if (effectiveModel.isOverride) {
                        Box(
                            modifier = Modifier
                                .size(6.dp)
                                .clip(CircleShape)
                                .background(botAccent),
                        )
                    }
                    if (effectiveModel.harnessId.isNotEmpty()) {
                        HarnessIcon(id = effectiveModel.harnessId, size = 15.dp)
                    }
                    Text(
                        text = effectiveModel.summaryText.ifEmpty { store.t("rtHarnessFollowBotPlain") },
                        color = p.text,
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.Medium,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    Icon(
                        painterResource(PebbleIcons.ChevronRight),
                        contentDescription = null,
                        tint = p.mute,
                        modifier = Modifier.size(16.dp),
                    )
                }

                if (trig.isNotEmpty()) {
                    CardDivider()
                    RoutineDetailInfoRow(label = store.t("rtTriggerSchedule"), value = trig)
                }
                if (tzLabel != null) {
                    CardDivider()
                    RoutineDetailInfoRow(label = store.t("rtTimezone"), value = tzLabel)
                }
                if (targetDeviceLabel != null) {
                    CardDivider()
                    RoutineDetailInfoRow(label = store.t("rtTargetDevice"), value = targetDeviceLabel)
                }
                if (workloadLabel != null) {
                    CardDivider()
                    RoutineDetailInfoRow(label = store.t("rtWorkloadKey"), value = workloadLabel)
                }
                if (envLabel != null) {
                    CardDivider()
                    RoutineDetailInfoRow(label = store.t("envRefsCount", mapOf("n" to (routine.envRefs?.size ?: 0))), value = routine.envRefs.orEmpty().joinToString(", "))
                }
                if (nextStamp.isNotEmpty()) {
                    CardDivider()
                    RoutineDetailInfoRow(label = store.t("rtNextAt", mapOf("time" to "")).trim(), value = nextStamp)
                }
                if (lastRunStamp.isNotEmpty()) {
                    CardDivider()
                    RoutineDetailInfoRow(label = store.t("rtLastRun", mapOf("time" to "")).trim(), value = lastRunStamp)
                }
            }
        }

        if (errLine.isNotEmpty()) {
            SectionCard {
                SelectionContainer {
                    Text(
                        text = errLine,
                        color = if (isAckedErr) p.mute else p.danger,
                        fontSize = PebbleFont.secondary,
                        modifier = Modifier.padding(14.dp),
                    )
                }
            }
        }

        Button(
            onClick = onRunNow,
            enabled = !running,
            colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
            modifier = Modifier.fillMaxWidth(),
        ) {
            if (running) {
                CircularProgressIndicator(modifier = Modifier.size(16.dp), strokeWidth = 2.dp, color = p.onAccent)
                Spacer(Modifier.width(6.dp))
                Text(store.t("rtRunningBtn"), fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
            } else {
                Icon(painterResource(PebbleIcons.PlayArrow), contentDescription = null, modifier = Modifier.size(18.dp))
                Spacer(Modifier.width(4.dp))
                Text(store.t("rtRunNow"), fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
            }
        }

        FlowRow(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(8.dp),
            verticalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            if (latestTaskId != null) {
                OutlinedButton(
                    onClick = { onOpenLatestRun(latestTaskId) },
                    contentPadding = PaddingValues(horizontal = 14.dp, vertical = 6.dp),
                ) {
                    Text(store.t("rtViewLatestRun"), fontSize = PebbleFont.secondary, color = p.accent)
                }
            }
            OutlinedButton(
                onClick = onOpenRuns,
                contentPadding = PaddingValues(horizontal = 14.dp, vertical = 6.dp),
            ) {
                Text(store.t("rtRunsBtn"), fontSize = PebbleFont.secondary, color = p.text)
            }
            OutlinedButton(
                onClick = onOpenEdit,
                contentPadding = PaddingValues(horizontal = 14.dp, vertical = 6.dp),
            ) {
                Text(store.t("edit"), fontSize = PebbleFont.secondary, color = p.text)
            }
            val path = routine.webhookPath
            if (routine.webhookTrigger == true && !path.isNullOrEmpty()) {
                OutlinedButton(
                    onClick = { onCopyWebhook(path) },
                    contentPadding = PaddingValues(horizontal = 14.dp, vertical = 6.dp),
                ) {
                    Text(store.t("rtCopyWebhook"), fontSize = PebbleFont.secondary, color = p.text)
                }
            }
            if (isActiveErr) {
                OutlinedButton(
                    onClick = { onAckError(false) },
                    contentPadding = PaddingValues(horizontal = 14.dp, vertical = 6.dp),
                ) {
                    Text(store.t("rtAckError"), fontSize = PebbleFont.secondary, color = p.text)
                }
            } else if (isAckedErr) {
                OutlinedButton(
                    onClick = { onAckError(true) },
                    contentPadding = PaddingValues(horizontal = 14.dp, vertical = 6.dp),
                ) {
                    Text(store.t("rtUnackError"), fontSize = PebbleFont.secondary, color = p.text)
                }
            }
        }

        HorizontalDivider(color = p.s2, thickness = 0.5.dp)

        Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.Center) {
            TextButton(onClick = onDelete) {
                Icon(
                    painterResource(PebbleIcons.DeleteOutline),
                    contentDescription = null,
                    tint = p.danger,
                    modifier = Modifier.size(18.dp),
                )
                Spacer(Modifier.width(4.dp))
                Text(store.t("delete"), color = p.danger, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium)
            }
        }
    }
}

@Composable
private fun RoutineDetailInfoRow(label: String, value: String) {
    val p = LocalPalette.current
    Row(
        modifier = Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Text(
            text = label,
            color = p.text2,
            fontSize = PebbleFont.body,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
        Text(
            text = value,
            color = p.text,
            fontSize = PebbleFont.secondary,
            fontWeight = FontWeight.Medium,
            maxLines = 2,
            overflow = TextOverflow.Ellipsis,
            modifier = Modifier.weight(1f),
        )
    }
}
