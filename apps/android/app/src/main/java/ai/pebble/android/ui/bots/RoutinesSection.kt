package ai.pebble.android.ui.bots

import android.graphics.BitmapFactory
import android.util.Base64
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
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
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.RoutineItem
import ai.pebble.android.data.RoutineRun
import ai.pebble.android.data.errText
import ai.pebble.android.data.formatDurationMs
import ai.pebble.android.data.formatShortTime
import ai.pebble.android.data.formatStamp
import ai.pebble.android.ui.desktop.H264SurfaceView
import ai.pebble.android.ui.settings.harnessDisplayLabel
import ai.pebble.android.ui.theme.BotAppearancePicker
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.BotAvatar
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.ConfirmAlertDialog
import ai.pebble.android.ui.theme.ConfirmItem
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleSwitch
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.StatusIndicator
import ai.pebble.android.ui.theme.StatusTextBanner
import ai.pebble.android.ui.theme.TagPill
import ai.pebble.android.ui.theme.copyToClipboard
import ai.pebble.android.ui.theme.pebbleFieldColors
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.util.Locale
import androidx.compose.ui.res.painterResource
import ai.pebble.android.ui.theme.PebbleIcons


@Composable
internal fun DetailRow(label: String, value: String) {
    val p = LocalPalette.current
    Row(
        modifier = Modifier.fillMaxWidth(),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(label, color = p.text2, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
        Text(value, color = p.text, fontSize = PebbleFont.body, fontWeight = FontWeight.Medium)
    }
}

internal fun formatRoutineTrigger(
    rt: RoutineItem,
    t: (String, Map<String, Any>) -> String,
): String = listOfNotNull(
    (rt.everyMinutes ?: 0).takeIf { it > 0 }?.let { t("rtEveryShort", mapOf("n" to it)) },
    rt.dailyAt?.trim()?.takeIf { it.isNotEmpty() }?.let { t("rtDailyShort", mapOf("time" to it)) },
    rt.cron?.trim()?.takeIf { it.isNotEmpty() }?.let { "Cron $it" },
    rt.runAt?.trim()?.takeIf { it.isNotEmpty() }?.let { t("rtRunAtShort", mapOf("time" to it)) },
    if (rt.webhookTrigger == true) t("rtWebhookTag", emptyMap()) else null,
).joinToString(" · ")

internal fun formatRoutineMeta(
    rt: RoutineItem,
    t: (String, Map<String, Any>) -> String,
    harnessLabel: String? = null,
): String {
    val trig = formatRoutineTrigger(rt, t)
    val deliv = when (rt.mainDelivery) {
        "notify" -> t("rtDeliveryNotify", emptyMap())
        "none" -> t("rtDeliveryNone", emptyMap())
        else -> t("rtDeliveryReceipt", emptyMap())
    }
    val rtPermLabel = when (rt.permissionMode) {
        "auto" -> t("permMode_auto", emptyMap())
        "plan" -> t("permMode_plan", emptyMap())
        else -> null
    }
    val resolvedHarness = harnessLabel?.trim()?.takeIf { it.isNotEmpty() }
        ?: rt.harness?.trim()?.takeIf { it.isNotEmpty() }
    return listOfNotNull(
        trig.ifEmpty { null },
        rt.timezone?.trim()?.takeIf { it.isNotEmpty() },
        if (!rt.watchCommand?.trim().isNullOrEmpty()) t("rtWatchTag", emptyMap()) else null,
        deliv,
        rtPermLabel,
        if (!rt.webhookUrl.isNullOrEmpty()) t("rtWebhookPushTag", emptyMap()) else null,
        resolvedHarness,
        rt.model?.takeIf { it.isNotEmpty() },
    ).joinToString(" · ")
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
internal fun RoutinesBlock(
    store: PebbleStore,
    botId: String,
    onCreate: () -> Unit,
    onEdit: (RoutineItem) -> Unit,
    onSelectTask: ((String, String?) -> Unit)? = null,
    onError: (String) -> Unit,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val list = store.routines[botId].orEmpty()
    var confirm by remember(botId) { mutableStateOf<ConfirmItem?>(null) }
    var historyRoutine by remember(botId) { mutableStateOf<RoutineItem?>(null) }

    ConfirmAlertDialog(item = confirm, onDismiss = { confirm = null })

    historyRoutine?.let { target ->
        ModalBottomSheet(
            onDismissRequest = { historyRoutine = null },
            sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
            containerColor = p.page,
        ) {
            RoutineRunsHistorySheet(
                store = store,
                botId = botId,
                routine = target,
                onSelectTask = onSelectTask,
                onDismiss = { historyRoutine = null },
            )
        }
    }

    val activeErrorCount = list.count { it.isErrorActive }
    SectionHeader(
        title = store.t("routines"),
        trailing = {
            Row(verticalAlignment = Alignment.CenterVertically) {
                if (activeErrorCount > 0) {
                    TextButton(
                        onClick = {
                            scope.launch {
                                runCatching { store.ackAllRoutineErrors(botId) }
                                    .onFailure { onError(errText(it, store.t("opFailed"))) }
                            }
                        },
                        contentPadding = PaddingValues(horizontal = 8.dp, vertical = 2.dp),
                    ) {
                        Text(store.t("rtAckAllErrors"), fontSize = PebbleFont.caption, color = p.accent)
                    }
                }
                IconButton(onClick = onCreate) {
                    Icon(painterResource(PebbleIcons.Add), contentDescription = store.t("addShort"), tint = p.accent, modifier = Modifier.size(20.dp))
                }
            }
        },
    )

    SectionCard {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            if (list.isEmpty()) {
                Text(store.t("rtEmpty"), color = p.mute, fontSize = PebbleFont.secondary)
            } else {
                list.forEachIndexed { idx, rt ->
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
                    var menuOpen by remember { mutableStateOf(false) }

                    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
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
                                        runCatching { store.updateRoutine(botId, rt.id, mapOf("enabled" to enabled)) }
                                            .onFailure { onError(errText(it, store.t("rtStatusUpdateFailed"))) }
                                    }
                                },
                            )
                        }
                        if (errLine.isNotEmpty()) {
                            val errMod = if (onSelectTask != null && latestTaskId != null) {
                                Modifier
                                    .clip(RoundedCornerShape(6.dp))
                                    .clickable { onSelectTask(latestTaskId, rt.name ?: rt.id) }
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
                                    scope.launch {
                                        runCatching { store.runRoutine(botId, rt.id) }
                                            .onFailure { onError(errText(it, store.t("rtRunFailed"))) }
                                    }
                                },
                                enabled = !running,
                                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                            ) {
                                Text(if (running) store.t("rtRunningBtn") else store.t("rtRunNow"), fontSize = PebbleFont.secondary, color = p.text)
                            }
                            if (onSelectTask != null && latestTaskId != null) {
                                OutlinedButton(
                                    onClick = { onSelectTask(latestTaskId, rt.name ?: rt.id) },
                                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                                ) {
                                    Text(store.t("rtViewLatestRun"), fontSize = PebbleFont.secondary, color = p.accent)
                                }
                            }
                            if (isActiveErr) {
                                OutlinedButton(
                                    onClick = {
                                        scope.launch {
                                            runCatching { store.ackRoutineError(botId, rt.id, clear = false) }
                                                .onFailure { onError(errText(it, store.t("opFailed"))) }
                                        }
                                    },
                                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                                ) {
                                    Text(store.t("rtAckError"), fontSize = PebbleFont.secondary, color = p.text)
                                }
                            }
                            OutlinedButton(
                                onClick = { historyRoutine = rt },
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
                                                    runCatching { store.ackRoutineError(botId, rt.id, clear = true) }
                                                        .onFailure { onError(errText(it, store.t("opFailed"))) }
                                                }
                                            },
                                        )
                                    }
                                    DropdownMenuItem(
                                        text = { Text(store.t("edit"), color = p.text) },
                                        onClick = {
                                            menuOpen = false
                                            onEdit(rt)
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
                                            },
                                        )
                                    }
                                    HorizontalDivider(color = p.s2)
                                    DropdownMenuItem(
                                        text = { Text(store.t("delete"), color = p.danger) },
                                        onClick = {
                                            menuOpen = false
                                            confirm = ConfirmItem(
                                                title = store.t("rtDeleteTitle", mapOf("name" to (rt.name ?: rt.id))),
                                                message = store.t("rtDeleteDesc"),
                                            ) {
                                                scope.launch { runCatching { store.deleteRoutine(botId, rt.id) } }
                                            }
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

@Composable
internal fun RoutineRunsHistorySheet(
    store: PebbleStore,
    botId: String,
    routine: RoutineItem,
    onSelectTask: ((String, String?) -> Unit)?,
    onDismiss: () -> Unit,
) {
    val p = LocalPalette.current
    val latestRoutine = store.routines[botId]?.firstOrNull { it.id == routine.id } ?: routine
    var runs by remember(botId, routine.id) { mutableStateOf<List<RoutineRun>>(emptyList()) }
    var loading by remember(botId, routine.id) { mutableStateOf(true) }
    var err by remember(botId, routine.id) { mutableStateOf("") }

    LaunchedEffect(botId, routine.id) {
        loading = true
        runCatching { store.fetchRoutineRuns(botId, routine.id, limit = 20) }
            .onSuccess {
                runs = it
                err = ""
            }
            .onFailure {
                err = errText(it, store.t("connFailed"))
            }
        loading = false
    }

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .navigationBarsPadding()
            .padding(horizontal = 16.dp)
            .padding(bottom = 20.dp)
            .verticalScroll(rememberScrollState()),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Text(
            text = "${latestRoutine.name ?: latestRoutine.id} · ${store.t("rtRunsTitle")}",
            color = p.text,
            fontSize = PebbleFont.title,
            fontWeight = FontWeight.Bold,
        )

        val ws = latestRoutine.watchState
        if (ws != null && !ws.lastCheckedAt.isNullOrBlank()) {
            val checked = formatStamp(ws.lastCheckedAt)
            val exitCode = ws.lastExitCode ?: 0
            SectionCard {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = 14.dp, vertical = 10.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        text = store.t("rtLastChecked", mapOf("time" to checked)),
                        color = p.text2,
                        fontSize = PebbleFont.secondary,
                        modifier = Modifier.weight(1f),
                    )
                    TagPill(
                        text = if (exitCode == 0) store.t("rtWatchNoChange") else store.t("rtWatchFailed", mapOf("code" to exitCode)),
                        bg = if (exitCode == 0) p.sage else p.pink,
                        fg = if (exitCode == 0) p.sageInk else p.pinkInk,
                    )
                }
            }
        }

        if (err.isNotEmpty()) {
            StatusTextBanner(text = err, error = true)
        }

        if (loading && runs.isEmpty()) {
            Box(modifier = Modifier.fillMaxWidth().padding(vertical = 24.dp), contentAlignment = Alignment.Center) {
                CircularProgressIndicator(modifier = Modifier.size(22.dp), strokeWidth = 2.dp, color = p.accent)
            }
        } else if (runs.isEmpty()) {
            SectionCard {
                Text(
                    text = store.t("rtRunsEmpty"),
                    color = p.mute,
                    fontSize = PebbleFont.secondary,
                    modifier = Modifier.padding(14.dp),
                )
            }
        } else {
            runs.forEach { run ->
                val (statusText, statusBg, statusFg) = when (run.status) {
                    "ok" -> Triple(store.t("rtStatusOk"), p.sage, p.sageInk)
                    "silent" -> Triple(store.t("rtStatusSilent"), p.s1, p.text2)
                    "error" -> Triple(store.t("rtStatusError"), p.pink, p.pinkInk)
                    else -> Triple(run.status.orEmpty(), p.s1, p.text2)
                }
                val trigText = when (run.trigger?.lowercase(Locale.US)) {
                    "manual" -> store.t("rtTriggerManual")
                    "webhook" -> store.t("rtTriggerWebhook")
                    else -> store.t("rtTriggerSchedule")
                }
                val stamp = formatStamp(run.startedAt ?: run.finishedAt)
                val dur = formatDurationMs(run.durationMs)
                val cost = run.costUsd?.takeIf { it > 0 }?.let { String.format(Locale.US, "$%.4f", it) }
                val meta = listOfNotNull(
                    trigText,
                    harnessDisplayLabel(run.harness, store).takeIf { it.isNotEmpty() },
                    run.model?.takeIf { it.isNotEmpty() },
                    dur.ifEmpty { null },
                    cost,
                    stamp.ifEmpty { null },
                ).joinToString(" · ")
                val outText = run.output?.trim().orEmpty()
                val errTextStr = run.error?.trim().orEmpty()
                val canOpenTask = onSelectTask != null && run.id.startsWith("tsk_")

                SectionCard {
                    Column(
                        modifier = Modifier.padding(14.dp),
                        verticalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            if (statusText.isNotEmpty()) {
                                TagPill(statusText, statusBg, statusFg)
                            }
                            Spacer(Modifier.weight(1f))
                            if (canOpenTask) {
                                TextButton(
                                    onClick = {
                                        onDismiss()
                                        onSelectTask(run.id, latestRoutine.name ?: latestRoutine.id)
                                    },
                                    contentPadding = PaddingValues(horizontal = 8.dp, vertical = 2.dp),
                                ) {
                                    Text(store.t("rtOpenTask"), fontSize = PebbleFont.caption, color = p.accent)
                                }
                            }
                        }
                        if (meta.isNotEmpty()) {
                            Text(
                                text = meta,
                                color = p.text2,
                                fontSize = PebbleFont.caption,
                                maxLines = 2,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                        if (errTextStr.isNotEmpty()) {
                            SelectionContainer {
                                Text(errTextStr, color = p.danger, fontSize = PebbleFont.secondary)
                            }
                        }
                        if (outText.isNotEmpty()) {
                            SelectionContainer {
                                Text(outText, color = p.text, fontSize = PebbleFont.secondary)
                            }
                        }
                    }
                }
            }
        }
    }
}
