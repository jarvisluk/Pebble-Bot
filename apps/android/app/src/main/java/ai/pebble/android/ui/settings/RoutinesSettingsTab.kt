package ai.pebble.android.ui.settings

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
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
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
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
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
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.RoutineItem
import ai.pebble.android.data.errText
import ai.pebble.android.data.formatShortTime
import ai.pebble.android.ui.bots.RoutineEditorSheet
import ai.pebble.android.ui.bots.RoutineRunsHistorySheet
import ai.pebble.android.ui.bots.formatRoutineTrigger
import ai.pebble.android.ui.nav.PebbleRouter
import ai.pebble.android.ui.theme.BotAvatar
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.ConfirmItem
import ai.pebble.android.ui.theme.LoadingContent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.PebbleSwitch
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.StatusIndicator
import ai.pebble.android.ui.theme.copyToClipboard
import ai.pebble.android.ui.theme.pebbleFieldColors
import kotlinx.coroutines.launch

private enum class RoutineStatusFilter { ALL, ENABLED, ERROR, DISABLED }

private data class RoutineEditTarget(
    val botId: String,
    val routine: RoutineItem?,
    val allowBotSelection: Boolean,
)

private data class RoutineHistoryTarget(
    val botId: String,
    val routine: RoutineItem,
)

private data class BotRoutineEntry(
    val botId: String,
    val botName: String,
    val routine: RoutineItem,
)

private data class BotRoutineGroup(
    val botId: String,
    val botName: String,
    val botIndex: Int,
    val avatar: String?,
    val color: String?,
    val items: List<RoutineItem>,
)

private fun isRoutineFailing(rt: RoutineItem): Boolean {
    return rt.enabled != false && rt.isErrorActive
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

    val allEntries = buildList {
        val seenBots = HashSet<String>()
        for (bot in store.bots) {
            seenBots.add(bot.id)
            for (rt in store.routines[bot.id].orEmpty()) {
                add(BotRoutineEntry(botId = bot.id, botName = bot.displayName, routine = rt))
            }
        }
        for ((bid, list) in store.routines.entries.sortedBy { it.key }) {
            if (bid in seenBots) continue
            for (rt in list) {
                val bn = rt.botName?.trim().orEmpty().ifEmpty { bid }
                add(BotRoutineEntry(botId = bid, botName = bn, routine = rt))
            }
        }
    }

    val totalCount = allEntries.size
    val errorCount = allEntries.count { isRoutineFailing(it.routine) }

    val q = query.trim().lowercase()
    val filteredEntries = allEntries.filter { entry ->
        val rt = entry.routine
        if (botFilter.isNotEmpty() && entry.botId != botFilter) return@filter false
        when (statusFilter) {
            RoutineStatusFilter.ALL -> Unit
            RoutineStatusFilter.ENABLED -> if (rt.enabled != true) return@filter false
            RoutineStatusFilter.DISABLED -> if (rt.enabled == true) return@filter false
            RoutineStatusFilter.ERROR -> if (!isRoutineFailing(rt)) return@filter false
        }
        if (q.isNotEmpty()) {
            val hay = listOf(
                rt.name.orEmpty(),
                rt.id,
                entry.botId,
                entry.botName,
                rt.prompt.orEmpty(),
                rt.cron.orEmpty(),
                rt.dailyAt.orEmpty(),
                rt.watchCommand.orEmpty(),
                rt.harness.orEmpty(),
                harnessDisplayLabel(rt.harness, store),
                rt.model.orEmpty(),
                rt.lastRun?.error.orEmpty(),
            ).joinToString(" ").lowercase()
            if (!hay.contains(q)) return@filter false
        }
        true
    }

    val grouped = buildList {
        val byBot = LinkedHashMap<String, MutableList<RoutineItem>>()
        val fallbackNames = HashMap<String, String>()
        for (entry in filteredEntries) {
            byBot.getOrPut(entry.botId) { mutableListOf() }.add(entry.routine)
            fallbackNames[entry.botId] = entry.botName
        }
        store.bots.forEachIndexed { idx, bot ->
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

    val errorTabLabel = if (errorCount > 0) "${store.t("rtFilterError")} ($errorCount)" else store.t("rtFilterError")
    val filterTabs = listOf(
        RoutineStatusFilter.ALL to store.t("rtFilterAll"),
        RoutineStatusFilter.ENABLED to store.t("rtFilterEnabled"),
        RoutineStatusFilter.ERROR to errorTabLabel,
        RoutineStatusFilter.DISABLED to store.t("rtFilterDisabled"),
    )

    SectionCard {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(
                    text = store.t("tabRoutines"),
                    color = p.text,
                    fontSize = PebbleFont.cardTitle,
                    fontWeight = FontWeight.SemiBold,
                    modifier = Modifier.weight(1f),
                )
                if (totalCount > 0) {
                    Text(
                        text = store.t("rtCount", mapOf("n" to totalCount)),
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.Medium,
                    )
                }
            }

            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp),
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

                OutlinedButton(
                    onClick = { scope.launch { reloadAll(silent = false) } },
                    enabled = !loading,
                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                ) {
                    LoadingContent(loading = loading, color = p.accent) {
                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                            Icon(painterResource(PebbleIcons.Refresh), contentDescription = null, tint = p.text, modifier = Modifier.size(16.dp))
                            Text(store.t("refresh"), fontSize = PebbleFont.secondary, color = p.text)
                        }
                    }
                }
            }

            SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                filterTabs.forEachIndexed { idx, (key, label) ->
                    SegmentedButton(
                        selected = statusFilter == key,
                        onClick = { statusFilter = key },
                        shape = SegmentedButtonDefaults.itemShape(idx, filterTabs.size),
                        label = {
                            Text(
                                text = label,
                                fontSize = PebbleFont.caption,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        },
                    )
                }
            }

            if (store.bots.isNotEmpty()) {
                val activeBotLabel = if (botFilter.isEmpty()) {
                    store.t("rtFilterBotAll")
                } else {
                    store.bots.firstOrNull { it.id == botFilter }?.displayName ?: botFilter
                }
                Box {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(PebbleDimens.rowShape)
                            .clickable { botFilterMenuOpen = true }
                            .padding(vertical = 6.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Text(store.t("rtBotField"), color = p.text2, fontSize = PebbleFont.secondary, modifier = Modifier.weight(1f))
                        Text(activeBotLabel, color = p.text, fontSize = PebbleFont.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute)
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

            OutlinedTextField(
                value = query,
                onValueChange = { query = it },
                placeholder = { Text(store.t("rtSearchPh"), fontSize = PebbleFont.secondary) },
                leadingIcon = {
                    Icon(painterResource(PebbleIcons.Search), contentDescription = null, tint = p.mute, modifier = Modifier.size(18.dp))
                },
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
                modifier = Modifier.fillMaxWidth(),
            )
        }
    }

    if (loading && totalCount == 0) {
        SectionCard {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(16.dp),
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
                Text(
                    text = group.botName,
                    color = p.text,
                    fontSize = PebbleFont.secondary,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                Text(
                    text = store.t("rtCount", mapOf("n" to group.items.size)),
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                    modifier = Modifier.weight(1f),
                )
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
                    onClick = {
                        editTarget = RoutineEditTarget(botId = group.botId, routine = null, allowBotSelection = false)
                    },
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
                Column(
                    modifier = Modifier.padding(14.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    group.items.forEachIndexed { idx, rt ->
                        if (idx > 0) CardDivider()
                        val running = rt.running == true
                        val trig = formatRoutineTrigger(rt, store::t)
                        val hasWatch = !rt.watchCommand?.trim().isNullOrEmpty()
                        val watchExit = rt.watchState?.lastExitCode ?: 0
                        val nextStamp = if (rt.enabled == true) formatShortTime(rt.nextRunAt) else ""
                        val lastRunStamp = formatShortTime(rt.lastRun?.finishedAt ?: rt.lastRun?.startedAt)
                        val timeSummary = when {
                            nextStamp.isNotEmpty() -> store.t("rtNextAt", mapOf("time" to nextStamp))
                            lastRunStamp.isNotEmpty() -> store.t("rtLastRun", mapOf("time" to lastRunStamp))
                            else -> ""
                        }
                        val meta = listOfNotNull(
                            trig.ifEmpty { null },
                            timeSummary.ifEmpty { null },
                        ).joinToString(" · ")
                        val lastErr = rt.lastRun?.error?.trim().orEmpty()
                        val watchErr = if (hasWatch && watchExit != 0) store.t("rtWatchFailed", mapOf("code" to watchExit)) else ""
                        val errLine = lastErr.ifEmpty { watchErr }
                        val isActiveErr = !running && rt.isErrorActive
                        val isAckedErr = !running && rt.isErrorAcked
                        val latestTaskId = rt.latestTaskId
                        val statusDisplay = when {
                            running -> Triple(store.t("rtStatusRunning"), p.sageInk, true)
                            isActiveErr -> Triple(store.t("rtStatusError"), p.danger, true)
                            isAckedErr -> Triple(store.t("rtErrorAcked"), p.mute, false)
                            rt.enabled != true -> Triple(store.t("rtDisabled"), p.mute, false)
                            rt.lastRun?.status == "ok" -> Triple(store.t("rtStatusOk"), p.sageInk, true)
                            rt.lastRun?.status == "silent" -> Triple(store.t("rtStatusSilent"), p.mute, false)
                            else -> null
                        }
                        var menuOpen by remember(group.botId, rt.id) { mutableStateOf(false) }

                        Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                    Text(
                                        text = rt.name ?: rt.id,
                                        color = p.text,
                                        fontSize = PebbleFont.cardTitle,
                                        fontWeight = FontWeight.SemiBold,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                    if (statusDisplay != null || meta.isNotEmpty()) {
                                        Row(
                                            verticalAlignment = Alignment.CenterVertically,
                                            horizontalArrangement = Arrangement.spacedBy(5.dp),
                                        ) {
                                            if (statusDisplay != null) {
                                                StatusIndicator(
                                                    text = statusDisplay.first,
                                                    color = statusDisplay.second,
                                                    showDot = statusDisplay.third,
                                                )
                                            }
                                            if (statusDisplay != null && meta.isNotEmpty()) {
                                                Text("·", color = p.mute, fontSize = PebbleFont.caption)
                                            }
                                            if (meta.isNotEmpty()) {
                                                Text(
                                                    text = meta,
                                                    color = p.text2,
                                                    fontSize = PebbleFont.caption,
                                                    maxLines = 1,
                                                    overflow = TextOverflow.Ellipsis,
                                                )
                                            }
                                        }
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

                            if (errLine.isNotEmpty()) {
                                val errMod = if (latestTaskId != null) {
                                    Modifier
                                        .clip(PebbleDimens.rowShape)
                                        .clickable {
                                            router.leaveSettings()
                                            router.selectedBotId = group.botId
                                            router.openTaskById(group.botId, latestTaskId, rt.name ?: rt.id)
                                        }
                                        .padding(vertical = 2.dp)
                                } else {
                                    Modifier
                                }
                                Text(
                                    text = errLine,
                                    color = if (isAckedErr) p.mute else p.danger,
                                    fontSize = PebbleFont.caption,
                                    maxLines = 2,
                                    overflow = TextOverflow.Ellipsis,
                                    modifier = errMod,
                                )
                            }

                            FlowRow(
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                                verticalArrangement = Arrangement.spacedBy(4.dp),
                                itemVerticalAlignment = Alignment.CenterVertically,
                            ) {
                                OutlinedButton(
                                    onClick = {
                                        onError("")
                                        onSaved("")
                                        scope.launch {
                                            runCatching { store.runRoutine(group.botId, rt.id) }
                                                .onFailure { onError(errText(it, store.t("rtRunFailed"))) }
                                        }
                                    },
                                    enabled = !running,
                                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                                ) {
                                    Text(
                                        text = if (running) store.t("rtRunningBtn") else store.t("rtRunNow"),
                                        fontSize = PebbleFont.secondary,
                                        color = p.text,
                                    )
                                }
                                if (latestTaskId != null) {
                                    OutlinedButton(
                                        onClick = {
                                            router.leaveSettings()
                                            router.selectedBotId = group.botId
                                            router.openTaskById(group.botId, latestTaskId, rt.name ?: rt.id)
                                        },
                                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                                    ) {
                                        Text(store.t("rtViewLatestRun"), fontSize = PebbleFont.secondary, color = p.accent)
                                    }
                                }
                                if (isActiveErr) {
                                    OutlinedButton(
                                        onClick = {
                                            scope.launch {
                                                runCatching { store.ackRoutineError(group.botId, rt.id, clear = false) }
                                                    .onSuccess { onError("") }
                                                    .onFailure { onError(errText(it, store.t("opFailed"))) }
                                            }
                                        },
                                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                                    ) {
                                        Text(store.t("rtAckError"), fontSize = PebbleFont.secondary, color = p.text)
                                    }
                                }
                                OutlinedButton(
                                    onClick = { historyTarget = RoutineHistoryTarget(botId = group.botId, routine = rt) },
                                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                                ) {
                                    Text(store.t("rtRunsBtn"), fontSize = PebbleFont.secondary, color = p.text)
                                }
                                Box {
                                    IconButton(onClick = { menuOpen = true }) {
                                        Icon(painterResource(PebbleIcons.MoreVert), contentDescription = store.t("moreActions"), tint = p.text2)
                                    }
                                    DropdownMenu(
                                        expanded = menuOpen,
                                        onDismissRequest = { menuOpen = false },
                                        containerColor = p.card,
                                    ) {
                                        if (isAckedErr) {
                                            DropdownMenuItem(
                                                text = { Text(store.t("rtUnackError"), color = p.text) },
                                                onClick = {
                                                    menuOpen = false
                                                    scope.launch {
                                                        runCatching { store.ackRoutineError(group.botId, rt.id, clear = true) }
                                                            .onSuccess { onError("") }
                                                            .onFailure { onError(errText(it, store.t("opFailed"))) }
                                                    }
                                                },
                                            )
                                        }
                                        DropdownMenuItem(
                                            text = { Text(store.t("edit"), color = p.text) },
                                            onClick = {
                                                menuOpen = false
                                                editTarget = RoutineEditTarget(botId = group.botId, routine = rt, allowBotSelection = false)
                                            },
                                        )
                                        val path = rt.webhookPath
                                        if (rt.webhookTrigger == true && !path.isNullOrEmpty()) {
                                            DropdownMenuItem(
                                                text = { Text(store.t("rtCopyWebhook"), color = p.text) },
                                                onClick = {
                                                    menuOpen = false
                                                    val base = store.baseURL.trimEnd('/')
                                                    copyToClipboard(context, "$base$path")
                                                    onError("")
                                                    onSaved(store.t("rtWebhookCopied"))
                                                },
                                            )
                                        }
                                        HorizontalDivider(color = p.s2)
                                        DropdownMenuItem(
                                            text = { Text(store.t("delete"), color = p.danger) },
                                            onClick = {
                                                menuOpen = false
                                                onConfirm(
                                                    ConfirmItem(
                                                        title = store.t("rtDeleteTitle", mapOf("name" to (rt.name ?: rt.id))),
                                                        message = store.t("rtDeleteDesc"),
                                                    ) {
                                                        scope.launch {
                                                            runCatching { store.deleteRoutine(group.botId, rt.id) }
                                                                .onFailure { onError(errText(it, store.t("opFailed"))) }
                                                        }
                                                    },
                                                )
                                            },
                                        )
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
