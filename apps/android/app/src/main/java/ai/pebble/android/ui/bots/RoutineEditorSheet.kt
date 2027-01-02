package ai.pebble.android.ui.bots
import androidx.compose.animation.AnimatedVisibility
import android.widget.Toast
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement; import androidx.compose.foundation.layout.Box; import androidx.compose.foundation.layout.Column; import androidx.compose.foundation.layout.ExperimentalLayoutApi; import androidx.compose.foundation.layout.FlowRow; import androidx.compose.foundation.layout.PaddingValues; import androidx.compose.foundation.layout.Row; import androidx.compose.foundation.layout.Spacer; import androidx.compose.foundation.layout.fillMaxWidth; import androidx.compose.foundation.layout.height; import androidx.compose.foundation.layout.heightIn; import androidx.compose.foundation.layout.imePadding; import androidx.compose.foundation.layout.navigationBarsPadding; import androidx.compose.foundation.layout.padding; import androidx.compose.foundation.layout.size; import androidx.compose.foundation.rememberScrollState; import androidx.compose.foundation.text.KeyboardOptions; import androidx.compose.foundation.verticalScroll; import androidx.compose.material3.Button; import androidx.compose.material3.ButtonDefaults; import androidx.compose.material3.DropdownMenu; import androidx.compose.material3.DropdownMenuItem; import androidx.compose.material3.ExperimentalMaterial3Api; import androidx.compose.material3.FilterChip; import androidx.compose.material3.FilterChipDefaults; import androidx.compose.material3.Icon; import androidx.compose.material3.OutlinedTextField; import androidx.compose.material3.SegmentedButton; import androidx.compose.material3.SegmentedButtonDefaults; import androidx.compose.material3.SingleChoiceSegmentedButtonRow; import androidx.compose.material3.Text; import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable; import androidx.compose.runtime.LaunchedEffect; import androidx.compose.runtime.derivedStateOf; import androidx.compose.runtime.getValue; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.remember; import androidx.compose.runtime.rememberCoroutineScope; import androidx.compose.runtime.setValue; import androidx.compose.ui.Alignment; import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip; import androidx.compose.ui.platform.LocalContext; import androidx.compose.ui.res.painterResource; import androidx.compose.ui.text.TextStyle; import androidx.compose.ui.text.font.FontWeight; import androidx.compose.ui.text.input.KeyboardType; import androidx.compose.ui.text.input.PasswordVisualTransformation; import androidx.compose.ui.text.style.TextAlign; import androidx.compose.ui.text.style.TextOverflow; import androidx.compose.ui.unit.dp; import ai.pebble.android.data.COMMON_IANA_TIMEZONES; import ai.pebble.android.data.PebbleStore; import ai.pebble.android.data.RoutineItem; import ai.pebble.android.data.SystemAlert; import ai.pebble.android.data.computeRoutineTimezoneImpact; import ai.pebble.android.data.errText; import ai.pebble.android.ui.settings.HarnessModelInputWithMenu; import ai.pebble.android.ui.settings.harnessDisplayLabel; import ai.pebble.android.ui.theme.CardDivider; import ai.pebble.android.ui.theme.LoadingContent; import ai.pebble.android.ui.theme.LocalPalette; import ai.pebble.android.ui.theme.MonoFont; import ai.pebble.android.ui.theme.PebbleDimens; import ai.pebble.android.ui.theme.PebbleFont; import ai.pebble.android.ui.theme.PebbleIcons; import ai.pebble.android.ui.theme.PebbleSwitch; import ai.pebble.android.ui.theme.ScrollEdgeDivider; import ai.pebble.android.ui.theme.SectionCard; import ai.pebble.android.ui.theme.StatusTextBanner; import ai.pebble.android.ui.theme.pebbleFieldColors; import kotlinx.coroutines.launch

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun TravelTimezoneBanner(
    store: PebbleStore,
    embeddedInCard: Boolean = false,
) {
    val change = store.activeTravelTimezoneChange ?: return
    val p = LocalPalette.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val pairKey = "${change.first}->${change.second}"
    var syncPinned by remember(pairKey) { mutableStateOf(false) }
    val impact = remember(store.settings?.routineTimezones, change, store.detectedTimezoneOffsetSec) {
        computeRoutineTimezoneImpact(
            summary = store.settings?.routineTimezones,
            from = change.first,
            to = change.second,
            deviceOffsetSec = store.detectedTimezoneOffsetSec,
        )
    }
    val impactLine = when {
        impact.inheritCount > 0 && impact.pinnedFromCount > 0 ->
            store.t("tzTravelImpactBoth", mapOf("inherit" to impact.inheritCount, "pinned" to impact.pinnedFromCount, "from" to change.first))
        impact.inheritCount > 0 ->
            store.t("tzTravelImpactInherit", mapOf("n" to impact.inheritCount))
        impact.pinnedFromCount > 0 ->
            store.t("tzTravelImpactPinned", mapOf("n" to impact.pinnedFromCount, "from" to change.first))
        else -> ""
    }
    val willSync = syncPinned && impact.pinnedFromCount > 0
    val confirmLabel = if (willSync) {
        store.t("tzTravelConfirmActionAndSync", mapOf("n" to impact.pinnedFromCount))
    } else {
        store.t("tzTravelConfirmAction", mapOf("to" to change.second))
    }

    val bannerBody: @Composable () -> Unit = {
        Column(
            modifier = Modifier.fillMaxWidth().then(if (embeddedInCard) Modifier else Modifier.padding(14.dp)),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                Icon(
                    painter = painterResource(PebbleIcons.Public),
                    contentDescription = null,
                    tint = p.text2,
                    modifier = Modifier.size(16.dp),
                )
                Text(
                    text = store.t("tzTravelConfirmTitle"),
                    color = p.text,
                    fontSize = PebbleFont.secondary,
                    fontWeight = FontWeight.SemiBold,
                )
            }
            Text(
                text = store.t("tzTravelConfirmBody", mapOf("from" to change.first, "to" to change.second)),
                color = p.text2,
                fontSize = PebbleFont.secondary,
            )
            if (impactLine.isNotEmpty()) {
                Text(
                    text = impactLine,
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                )
            }
            if (impact.pinnedFromCount > 0) {
                Row(
                    modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    Text(
                        text = store.t("tzTravelSyncPinnedToggle", mapOf("n" to impact.pinnedFromCount, "from" to change.first)),
                        color = p.text2,
                        fontSize = PebbleFont.caption,
                        modifier = Modifier.weight(1f),
                    )
                    PebbleSwitch(
                        checked = syncPinned,
                        enabled = !store.timezoneSwitching,
                        onCheckedChange = { syncPinned = it },
                    )
                }
            }
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                TextButton(
                    onClick = { store.dismissTravelTimezone(change.first, change.second) },
                    enabled = !store.timezoneSwitching,
                    contentPadding = PaddingValues(horizontal = 10.dp),
                ) {
                    Text(
                        text = store.t("tzTravelKeepCurrent", mapOf("from" to change.first)),
                        color = p.text2,
                        fontSize = PebbleFont.secondary,
                    )
                }
                Button(
                    onClick = {
                        val syncMode = if (willSync) "inherit" else "none"
                        val syncedCount = impact.pinnedFromCount
                        scope.launch {
                            runCatching {
                                store.setDefaultTimezone(
                                    tz = change.second,
                                    migrateFrom = change.first,
                                    syncPinnedRoutines = syncMode,
                                )
                            }.onSuccess {
                                val msg = if (willSync) {
                                    store.t("tzTravelSwitchedWithSync", mapOf("to" to change.second, "n" to syncedCount))
                                } else {
                                    store.t("tzTravelSwitched", mapOf("to" to change.second))
                                }
                                Toast.makeText(context, msg, Toast.LENGTH_SHORT).show()
                            }.onFailure { err ->
                                Toast.makeText(context, errText(err, store.t("defaultTimezoneSaveFailed")), Toast.LENGTH_SHORT).show()
                            }
                        }
                    },
                    enabled = !store.timezoneSwitching,
                    colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                    contentPadding = PaddingValues(horizontal = 14.dp, vertical = 6.dp),
                ) {
                    Text(
                        text = confirmLabel,
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.SemiBold,
                    )
                }
            }
        }
    }

    if (embeddedInCard) {
        bannerBody()
    } else {
        SectionCard { bannerBody() }
    }
}

@Composable
internal fun PrimaryHostOfflineBanner(
    store: PebbleStore,
    embeddedInCard: Boolean = false,
    onOpenDevices: (() -> Unit)? = null,
) {
    val alerts = store.effectiveOfflinePrimaryHosts
    if (alerts.isEmpty()) return
    val p = LocalPalette.current
    val names = alerts.map { it.hostName.trim().ifEmpty { it.hostId } }
    val message = if (alerts.size == 1) {
        store.t("primaryHostOfflineBannerSingle", mapOf("host" to names[0]))
    } else {
        store.t("primaryHostOfflineBannerMulti", mapOf("hosts" to names.take(2).joinToString(", "), "n" to alerts.size))
    }
    val content: @Composable () -> Unit = {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .then(if (embeddedInCard) Modifier else Modifier.padding(horizontal = 14.dp, vertical = 10.dp)),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Icon(
                painter = painterResource(PebbleIcons.Warning),
                contentDescription = null,
                tint = p.busyInk,
                modifier = Modifier.size(16.dp),
            )
            Text(
                text = message,
                color = p.text,
                fontSize = PebbleFont.secondary,
                fontWeight = FontWeight.Medium,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            if (onOpenDevices != null) {
                TextButton(
                    onClick = onOpenDevices,
                    contentPadding = PaddingValues(horizontal = 8.dp),
                ) {
                    Text(
                        text = store.t("primaryHostOfflineBannerAction"),
                        color = p.accent,
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.SemiBold,
                        maxLines = 1,
                        softWrap = false,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
        }
    }
    if (embeddedInCard) {
        content()
    } else {
        SectionCard { content() }
    }
}

private fun formatAndroidSystemAlertMessage(store: PebbleStore, alert: SystemAlert): String {
    val meta = alert.meta
    return when (alert.code) {
        "project_diverged" -> {
            val proj = meta?.projectName?.trim()?.ifEmpty { null }
                ?: meta?.projectId?.trim()?.ifEmpty { null }
                ?: alert.title.orEmpty()
            val branches = meta?.branches.orEmpty().map { it.trim() }.filter { it.isNotEmpty() }
            store.t(
                "systemAlertProjectDiverged",
                mapOf("project" to proj, "branches" to (branches.take(3).joinToString(", ").ifEmpty { "main" })),
            )
        }
        "project_sync_failed" -> {
            val proj = meta?.projectName?.trim()?.ifEmpty { null }
                ?: meta?.projectId?.trim()?.ifEmpty { null }
                ?: alert.title.orEmpty()
            val n = meta?.failures ?: alert.count ?: 3
            store.t("systemAlertProjectSyncFailed", mapOf("project" to proj, "n" to n))
        }
        "model_quota_warning" -> {
            val paused = meta?.pausedTasks ?: 0
            if (paused > 0) {
                store.t("systemAlertModelQuotaPaused", mapOf("n" to paused))
            } else {
                val parts = listOfNotNull(
                    meta?.harnessId?.trim()?.ifEmpty { null },
                    meta?.bucketId?.trim()?.ifEmpty { null },
                )
                val label = parts.joinToString(" · ").ifEmpty {
                    meta?.accountKey?.trim()?.ifEmpty { null } ?: "Model"
                }
                val pct = meta?.remainingPercent ?: alert.count ?: 0
                store.t("systemAlertModelQuotaWarn", mapOf("label" to label, "pct" to pct))
            }
        }
        "file_conflict" -> {
            val n = meta?.count ?: alert.count ?: 1
            store.t("systemAlertFileConflict", mapOf("n" to n))
        }
        "vault_conflict" -> {
            val n = meta?.count ?: alert.count ?: 1
            store.t("systemAlertVaultConflict", mapOf("n" to n))
        }
        "update_rollback" -> {
            val fromVer = meta?.fromVersion?.trim()?.ifEmpty { null } ?: "?"
            val toVer = meta?.toVersion?.trim()?.ifEmpty { null } ?: "?"
            store.t("systemAlertUpdateRollback", mapOf("from" to fromVer, "to" to toVer))
        }
        else -> alert.title?.ifBlank { null } ?: alert.message?.ifBlank { null } ?: alert.code
    }
}

private fun formatAndroidSystemAlertActionLabel(store: PebbleStore, alert: SystemAlert): String = when (alert.code) {
    "project_diverged", "project_sync_failed" -> store.t("systemAlertActionProjects")
    "model_quota_warning" -> store.t("systemAlertActionQuota")
    "file_conflict" -> store.t("systemAlertActionConflicts")
    "vault_conflict" -> store.t("systemAlertActionVault")
    "update_rollback" -> store.t("systemAlertActionUpdates")
    else -> store.t("systemAlertActionResolve")
}

@Composable
internal fun SystemAlertsBanner(
    store: PebbleStore,
    embeddedInCard: Boolean = false,
    onOpenAlert: ((SystemAlert) -> Unit)? = null,
) {
    val alerts = store.systemAlerts
    if (alerts.isEmpty()) return
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    var expanded by remember { mutableStateOf(false) }
    val primary = alerts.first()
    val hasCritical = alerts.any { it.severity == "critical" }
    val primaryTint = if (hasCritical) p.danger else p.busyInk

    val content: @Composable () -> Unit = {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .then(if (embeddedInCard) Modifier else Modifier.padding(horizontal = 14.dp, vertical = 10.dp)),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Icon(
                    painter = painterResource(PebbleIcons.Warning),
                    contentDescription = null,
                    tint = primaryTint,
                    modifier = Modifier.size(16.dp),
                )
                Text(
                    text = if (expanded && alerts.size > 1) {
                        store.t("systemAlertBannerTitleMulti", mapOf("n" to alerts.size))
                    } else {
                        formatAndroidSystemAlertMessage(store, primary)
                    },
                    color = p.text,
                    fontSize = PebbleFont.secondary,
                    fontWeight = FontWeight.Medium,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f),
                )
                if (alerts.size > 1) {
                    TextButton(
                        onClick = { expanded = !expanded },
                        contentPadding = PaddingValues(horizontal = 8.dp),
                    ) {
                        Text(
                            text = if (expanded) store.t("systemAlertBannerCollapse") else "+${alerts.size - 1}",
                            color = primaryTint,
                            fontSize = PebbleFont.secondary,
                            fontWeight = FontWeight.SemiBold,
                            maxLines = 1,
                            softWrap = false,
                        )
                    }
                }
                if (onOpenAlert != null && (!expanded || alerts.size == 1)) {
                    TextButton(
                        onClick = { onOpenAlert(primary) },
                        contentPadding = PaddingValues(horizontal = 8.dp),
                    ) {
                        Text(
                            text = formatAndroidSystemAlertActionLabel(store, primary),
                            color = p.accent,
                            fontSize = PebbleFont.secondary,
                            fontWeight = FontWeight.SemiBold,
                            maxLines = 1,
                            softWrap = false,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
                if (alerts.size == 1 && primary.dismissible) {
                    TextButton(
                        onClick = { scope.launch { store.dismissSystemAlert(primary.id) } },
                        contentPadding = PaddingValues(horizontal = 8.dp),
                    ) {
                        Text(
                            text = store.t("systemAlertDismiss"),
                            color = p.text2,
                            fontSize = PebbleFont.secondary,
                            maxLines = 1,
                            softWrap = false,
                        )
                    }
                }
            }
            if (expanded && alerts.size > 1) {
                CardDivider()
                alerts.forEach { alert ->
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Icon(
                            painter = painterResource(PebbleIcons.Warning),
                            contentDescription = null,
                            tint = if (alert.severity == "critical") p.danger else p.busyInk,
                            modifier = Modifier.size(14.dp),
                        )
                        Text(
                            text = formatAndroidSystemAlertMessage(store, alert),
                            color = p.text,
                            fontSize = PebbleFont.secondary,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f),
                        )
                        if (onOpenAlert != null) {
                            TextButton(
                                onClick = { onOpenAlert(alert) },
                                contentPadding = PaddingValues(horizontal = 8.dp),
                            ) {
                                Text(
                                    text = formatAndroidSystemAlertActionLabel(store, alert),
                                    color = p.accent,
                                    fontSize = PebbleFont.secondary,
                                    fontWeight = FontWeight.SemiBold,
                                    maxLines = 1,
                                    softWrap = false,
                                )
                            }
                        }
                        if (alert.dismissible) {
                            TextButton(
                                onClick = { scope.launch { store.dismissSystemAlert(alert.id) } },
                                contentPadding = PaddingValues(horizontal = 6.dp),
                            ) {
                                Text(
                                    text = store.t("systemAlertDismiss"),
                                    color = p.text2,
                                    fontSize = PebbleFont.caption,
                                    maxLines = 1,
                                    softWrap = false,
                                )
                            }
                        }
                    }
                }
            }
        }
    }
    if (embeddedInCard) {
        content()
    } else {
        SectionCard { content() }
    }
}
internal enum class RoutineMode { INTERVAL, DAILY, CRON, ONCE, WEBHOOK }
internal data class RoutineEditorInput(val name: String, val mode: RoutineMode, val every: String, val daily: String, val cron: String, val runAt: String, val timezone: String, val watchCommand: String, val watchTimeoutSec: String, val webhookTrigger: Boolean, val secret: String, val clearSecret: Boolean, val webhookUrl: String, val delivery: String, val permMode: String, val onError: String = "notify", val targetDevice: String = "", val failoverPolicy: String = "auto", val envRefs: List<String> = emptyList(), val requiresBinsText: String = "", val setupCommand: String = "", val workloadKey: String = "", val harness: String = "", val model: String = "", val prompt: String, val enabled: Boolean)
internal sealed class RoutineSaveValidation {
    data class Valid(val body: Map<String, Any?>) : RoutineSaveValidation()
    data class Invalid(val errorKey: String) : RoutineSaveValidation()
}
internal fun detectRoutineMode(routine: RoutineItem?): RoutineMode {
    val hasEvery = (routine?.everyMinutes ?: 0) > 0; val hasDaily = !routine?.dailyAt.isNullOrBlank(); val hasCron = !routine?.cron.isNullOrBlank(); val hasRunAt = !routine?.runAt.isNullOrBlank()
    return when {
        hasCron -> RoutineMode.CRON; hasDaily && !hasEvery -> RoutineMode.DAILY; hasRunAt && !hasEvery -> RoutineMode.ONCE
        !hasEvery && !hasDaily && !hasRunAt && routine?.webhookTrigger == true -> RoutineMode.WEBHOOK
        else -> RoutineMode.INTERVAL
    }
}
internal fun isValidRoutineDailyAt(s: String): Boolean =
    s.length == 5 &&
        s[0] in '0'..'9' &&
        s[1] in '0'..'9' &&
        s[2] == ':' &&
        s[3] in '0'..'9' &&
        s[4] in '0'..'9'
internal fun parseRoutineAsciiDigits(s: String): Int? {
    if (s.isEmpty() || s.length > 9) return null
    var acc = 0
    for (i in 0 until s.length) {
        val c = s[i]
        if (c !in '0'..'9') return null
        acc = acc * 10 + (c.code - '0'.code)
    }
    return acc
}
internal fun validateAndBuildRoutineBody(input: RoutineEditorInput): RoutineSaveValidation {
    val n = input.name.trim(); val pr = input.prompt.trim(); if (n.isEmpty()) return RoutineSaveValidation.Invalid("rtNameRequired"); if (pr.isEmpty()) return RoutineSaveValidation.Invalid("rtPromptRequired"); val everyMinutes = if (input.mode == RoutineMode.INTERVAL) (input.every.trim().toIntOrNull() ?: 0) else 0; val dailyAt = if (input.mode == RoutineMode.DAILY) input.daily.trim() else ""; val cronExpr = if (input.mode == RoutineMode.CRON) input.cron.trim() else ""; val runAtValue = if (input.mode == RoutineMode.ONCE) input.runAt.trim() else ""; val supportsTimezone = input.mode == RoutineMode.DAILY || input.mode == RoutineMode.CRON || input.mode == RoutineMode.ONCE; val timezoneValue = if (supportsTimezone) input.timezone.trim() else ""; val supportsWatch = input.mode != RoutineMode.WEBHOOK; val watchCommandValue = if (supportsWatch) input.watchCommand.trim() else ""; if (input.mode == RoutineMode.INTERVAL && everyMinutes <= 0) { return RoutineSaveValidation.Invalid("rtEveryPositive") }; if (input.mode == RoutineMode.DAILY && !isValidRoutineDailyAt(dailyAt)) { return RoutineSaveValidation.Invalid("rtTimeFormatErr") }; if (input.mode == RoutineMode.CRON && cronExpr.isEmpty()) { return RoutineSaveValidation.Invalid("rtCronRequired") }; if (input.mode == RoutineMode.ONCE && runAtValue.isEmpty()) { return RoutineSaveValidation.Invalid("rtRunAtRequired") }; var watchTimeoutValue = 0
    if (watchCommandValue.isNotEmpty()) { val rawTimeout = input.watchTimeoutSec.trim(); if (rawTimeout.isNotEmpty()) { val parsed = parseRoutineAsciiDigits(rawTimeout); if (parsed == null || parsed < 1 || parsed > 300) { return RoutineSaveValidation.Invalid("rtWatchTimeoutRange") }; watchTimeoutValue = parsed } }
    val normalizedFailover = if (input.failoverPolicy.trim().lowercase() == "primary_only") "primary_only" else "auto"
    val body = mutableMapOf<String, Any?>("name" to n, "everyMinutes" to everyMinutes, "dailyAt" to dailyAt, "cron" to cronExpr, "runAt" to runAtValue, "timezone" to timezoneValue, "webhookTrigger" to (input.mode == RoutineMode.WEBHOOK || input.webhookTrigger), "webhookUrl" to input.webhookUrl.trim(), "watchCommand" to watchCommandValue, "watchTimeoutSec" to watchTimeoutValue, "prompt" to pr, "harness" to input.harness.trim(), "model" to input.model.trim(), "mainDelivery" to input.delivery, "permissionMode" to input.permMode, "onError" to input.onError, "targetDevice" to input.targetDevice.trim(), "failoverPolicy" to normalizedFailover, "envRefs" to normalizeVaultEnvRefs(input.envRefs), "requiresBins" to parseRequiredBinsCSV(input.requiresBinsText), "setupCommand" to input.setupCommand.trim(), "workloadKey" to input.workloadKey.trim(), "enabled" to input.enabled); val sec = input.secret.trim(); if (input.clearSecret) { body["clearWebhookSecret"] = true } else if (sec.isNotEmpty()) { body["webhookSecret"] = sec }; return RoutineSaveValidation.Valid(body)
}
internal fun routineTargetDeviceOptions(store: PebbleStore, currentTarget: String): List<Pair<String, String>> {
    val out = mutableListOf("" to store.t("rtTargetDeviceAuto"))
    val seen = HashSet<String>()
    val peers = store.clusterStatus?.peers.orEmpty().filter { it.isClientDevice != true }
    if (peers.isNotEmpty()) {
        for (peer in peers) {
            val id = peer.id.trim()
            if (id.isEmpty() || !seen.add(id)) continue
            val name = peer.name.trim().ifEmpty { id }
            out.add(id to name)
        }
    } else {
        for (host in store.clusterStatus?.hosts.orEmpty()) {
            val id = host.hostId.trim()
            if (id.isEmpty() || !seen.add(id)) continue
            val name = host.name.trim().ifEmpty { id }
            out.add(id to name)
        }
    }
    val cur = currentTarget.trim()
    if (cur.isNotEmpty() && cur !in seen) {
        out.add(cur to cur)
    }
    return out
}
internal fun formatRoutineTargetDeviceLabel(targetDevice: String?, store: PebbleStore): String? {
    val id = targetDevice?.trim().orEmpty()
    if (id.isEmpty()) return null
    store.clusterStatus?.peers.orEmpty().firstOrNull { it.id == id }?.name?.trim()?.takeIf { it.isNotEmpty() }?.let { return it }
    store.clusterStatus?.hosts.orEmpty().firstOrNull { it.hostId == id }?.name?.trim()?.takeIf { it.isNotEmpty() }?.let { return it }
    return id
}
private val ROUTINE_LOCAL_HOME_PATH_RE = Regex("(?:^|[\\s\"'=:(,`])(?:~/|\\\$HOME/|\\\$\\{HOME\\}/|/Users/[A-Za-z0-9._-]+/|/home/[A-Za-z0-9._-]+/|/root/|[A-Za-z]:[\\\\/]+Users[\\\\/]|%USERPROFILE%[\\\\/])", RegexOption.IGNORE_CASE)
private val ROUTINE_SHELL_SSH_RE = Regex("(?:^|[;&|(\\s\"'`])(?:exec\\s+|/usr/bin/)?ssh\\s+(?:-[A-Za-z0-9]|[^\\s\"'`;|&]+)")
private val ROUTINE_PROMPT_SSH_RE = Regex("(?:^|[`\"'(&;|]|\\bexec\\s+)\\s*ssh\\s+(?:-[A-Za-z0-9]|[^\\s`\"']+@|[a-zA-Z0-9._-]+\\s+[^\\s`\"']+)")
internal fun isRoutineHardPinned(targetDevice: String, failoverPolicy: String): Boolean {
    var td = targetDevice.trim()
    val lower = td.lowercase()
    if (lower.startsWith("host:")) td = td.substring(5).trim()
    else if (lower.startsWith("node:")) td = td.substring(5).trim()
    if (td.isEmpty() || td.equals("auto", ignoreCase = true)) return false
    return !failoverPolicy.trim().equals("auto", ignoreCase = true)
}
internal fun nextFailoverPolicyForTargetDevice(prevTarget: String, nextTarget: String, currentFailover: String): String {
    val prev = prevTarget.trim()
    val next = nextTarget.trim()
    if (next.isEmpty()) return "auto"
    if (prev.isEmpty()) return "primary_only"
    return if (currentFailover.trim().equals("primary_only", ignoreCase = true)) "primary_only" else "auto"
}
internal fun hasRoutinePortabilityRisk(watchCommand: String, setupCommand: String, prompt: String, targetDevice: String, failoverPolicy: String): Boolean {
    if (isRoutineHardPinned(targetDevice, failoverPolicy)) return false
    val w = watchCommand.trim()
    val s = setupCommand.trim()
    val pr = prompt.trim()
    if (w.isNotEmpty() && (ROUTINE_LOCAL_HOME_PATH_RE.containsMatchIn(w) || ROUTINE_SHELL_SSH_RE.containsMatchIn(w))) return true
    if (s.isNotEmpty() && (ROUTINE_LOCAL_HOME_PATH_RE.containsMatchIn(s) || ROUTINE_SHELL_SSH_RE.containsMatchIn(s))) return true
    if (pr.isNotEmpty() && (ROUTINE_LOCAL_HOME_PATH_RE.containsMatchIn(pr) || ROUTINE_PROMPT_SSH_RE.containsMatchIn(pr))) return true
    return false
}
internal fun initialRoutineEditorInput(routine: RoutineItem?): RoutineEditorInput {
    val initialMode = detectRoutineMode(routine)
    val hasEvery = (routine?.everyMinutes ?: 0) > 0
    val hasDaily = !routine?.dailyAt.isNullOrBlank()
    val hasCron = !routine?.cron.isNullOrBlank()
    val perm = when (routine?.permissionMode) {
        "auto", "plan" -> routine.permissionMode
        else -> ""
    }
    val onErr = when (routine?.onError?.trim()?.lowercase()) {
        "triage", "auto_heal" -> routine.onError.trim().lowercase()
        else -> "notify"
    }
    val failover = if (routine?.failoverPolicy?.trim()?.lowercase() == "primary_only") "primary_only" else "auto"
    return RoutineEditorInput(
        name = routine?.name.orEmpty(),
        mode = initialMode,
        every = if (hasEvery) "${routine?.everyMinutes}" else "60",
        daily = if (hasDaily) routine?.dailyAt.orEmpty() else "09:00",
        cron = if (hasCron) routine?.cron.orEmpty() else "0 9 * * 1-5",
        runAt = routine?.runAt.orEmpty(),
        timezone = routine?.timezone.orEmpty(),
        watchCommand = routine?.watchCommand.orEmpty(),
        watchTimeoutSec = routine?.watchTimeoutSec?.takeIf { it > 0 }?.toString() ?: "30",
        webhookTrigger = routine?.webhookTrigger == true || initialMode == RoutineMode.WEBHOOK,
        secret = "",
        clearSecret = false,
        webhookUrl = routine?.webhookUrl.orEmpty(),
        delivery = routine?.mainDelivery ?: "receipt",
        permMode = perm,
        onError = onErr,
        targetDevice = routine?.targetDevice.orEmpty().trim(),
        failoverPolicy = failover,
        envRefs = normalizeVaultEnvRefs(routine?.envRefs),
        requiresBinsText = formatRequiredBinsCSV(routine?.requiresBins),
        setupCommand = routine?.setupCommand.orEmpty().trim(),
        workloadKey = routine?.workloadKey.orEmpty().trim(),
        harness = routine?.harness.orEmpty().trim(),
        model = routine?.model.orEmpty().trim(),
        prompt = routine?.prompt.orEmpty(),
        enabled = routine?.enabled ?: true,
    )
}
@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class) @Composable
internal fun RoutineEditorSheet(store: PebbleStore, botId: String, routine: RoutineItem?, onDismiss: () -> Unit, allowBotSelection: Boolean = false) { val p = LocalPalette.current; val context = LocalContext.current; val scope = rememberCoroutineScope(); val scrollState = rememberScrollState(); val scrolledTop by remember { derivedStateOf { scrollState.canScrollBackward } }
    val routineId = routine?.id
    val secretSet = routine?.webhookSecretSet == true
    val initial = remember(routineId) { initialRoutineEditorInput(routine) }
    var selectedPresetId by remember(routineId) { mutableStateOf<String?>(null) }
    var selectedBotId by remember(routineId, botId) { mutableStateOf(botId.ifBlank { store.bots.firstOrNull()?.id.orEmpty() }) }
    var botMenuOpen by remember(routineId, botId) { mutableStateOf(false) }
    var name by remember(routineId) { mutableStateOf(initial.name) }
    var mode by remember(routineId) { mutableStateOf(initial.mode) }
    var every by remember(routineId) { mutableStateOf(initial.every) }
    var daily by remember(routineId) { mutableStateOf(initial.daily) }
    var cron by remember(routineId) { mutableStateOf(initial.cron) }
    var runAt by remember(routineId) { mutableStateOf(initial.runAt) }
    var timezone by remember(routineId) { mutableStateOf(initial.timezone) }
    var watchCommand by remember(routineId) { mutableStateOf(initial.watchCommand) }
    var watchTimeoutSec by remember(routineId) { mutableStateOf(initial.watchTimeoutSec) }
    var webhookTrigger by remember(routineId) { mutableStateOf(initial.webhookTrigger) }
    var secret by remember(routineId) { mutableStateOf("") }
    var clearSecret by remember(routineId) { mutableStateOf(false) }
    var webhookUrl by remember(routineId) { mutableStateOf(initial.webhookUrl) }
    var delivery by remember(routineId) { mutableStateOf(initial.delivery) }
    var permMode by remember(routineId) { mutableStateOf(initial.permMode) }
    var onError by remember(routineId) { mutableStateOf(initial.onError) }
    var targetDevice by remember(routineId) { mutableStateOf(initial.targetDevice) }
    var failoverPolicy by remember(routineId) { mutableStateOf(initial.failoverPolicy) }
    var envRefs by remember(routineId) { mutableStateOf(initial.envRefs) }
    var requiresBinsText by remember(routineId) { mutableStateOf(initial.requiresBinsText) }
    var setupCommand by remember(routineId) { mutableStateOf(initial.setupCommand) }
    var workloadKey by remember(routineId) { mutableStateOf(initial.workloadKey) }
    var targetDeviceMenuOpen by remember(routineId) { mutableStateOf(false) }
    var harness by remember(routineId) { mutableStateOf(initial.harness) }
    var model by remember(routineId) { mutableStateOf(initial.model) }
    var prompt by remember(routineId) { mutableStateOf(initial.prompt) }
    var enabled by remember(routineId) { mutableStateOf(initial.enabled) }
    var advancedExpanded by remember(routineId) { mutableStateOf(false) }
    var saving by remember(routineId) { mutableStateOf(false) }
    var err by remember(routineId) { mutableStateOf("") }
    val activeBotId = (if (routine == null && allowBotSelection) selectedBotId else botId).trim(); val selectedBot = store.bots.firstOrNull { it.id == activeBotId }; val botHarness = selectedBot?.harness?.trim().orEmpty(); val botModel = selectedBot?.model?.trim().orEmpty()
    val botHarnessTitle = harnessDisplayLabel(botHarness, store); val followBotLabel = if (botHarnessTitle.isNotEmpty()) { store.t("rtHarnessFollowBot", mapOf("harness" to botHarnessTitle)) } else { store.t("rtHarnessFollowBotPlain") }
    LaunchedEffect(Unit) { if (store.settings == null) { runCatching { store.loadSettings() } }; if (store.clusterStatus == null) { runCatching { store.refreshClusterStatus() } } }
    fun save() {
        val targetBotId = (if (routine == null && allowBotSelection) selectedBotId else botId).trim()
        if (targetBotId.isEmpty()) { err = store.t("rtBotRequired"); return }
        val result = validateAndBuildRoutineBody(RoutineEditorInput(name = name, mode = mode, every = every, daily = daily, cron = cron, runAt = runAt, timezone = timezone, watchCommand = watchCommand, watchTimeoutSec = watchTimeoutSec, webhookTrigger = webhookTrigger, secret = secret, clearSecret = clearSecret, webhookUrl = webhookUrl, delivery = delivery, permMode = permMode, onError = onError, targetDevice = targetDevice, failoverPolicy = failoverPolicy, envRefs = envRefs, requiresBinsText = requiresBinsText, setupCommand = setupCommand, workloadKey = workloadKey, harness = harness, model = model, prompt = prompt, enabled = enabled))
        when (result) {
            is RoutineSaveValidation.Invalid -> { err = store.t(result.errorKey); return }
            is RoutineSaveValidation.Valid -> {
                err = ""; saving = true
                scope.launch {
                    try {
                        if (routine != null) store.updateRoutine(targetBotId, routine.id, result.body)
                        else store.createRoutine(targetBotId, result.body)
                        onDismiss()
                    } catch (e: Throwable) { err = errText(e, store.t("rtSaveFailed")) } finally { saving = false }
                }
            }
        }
    }
    Column(modifier = Modifier .fillMaxWidth() .navigationBarsPadding() .imePadding()) { Unit;
        Row(modifier = Modifier .fillMaxWidth() .padding(horizontal = 8.dp, vertical = 4.dp), verticalAlignment = Alignment.CenterVertically) { Unit;
            TextButton(onClick = onDismiss) { Text(store.t("cancel"), color = p.text2) }
            Text(text = routine?.name ?: store.t("routines"), color = p.text, fontSize = PebbleFont.title, fontWeight = FontWeight.Bold, textAlign = TextAlign.Center, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
            TextButton(onClick = { save() }, enabled = !saving) {
                LoadingContent(loading = saving, color = p.accent) { Text(store.t("rtSaveBtn"), color = p.accent, fontWeight = FontWeight.SemiBold) }
            }
        }
        ScrollEdgeDivider(visible = scrolledTop); if (err.isNotEmpty()) { StatusTextBanner(text = err, error = true, modifier = Modifier.padding(horizontal = 16.dp, vertical = 6.dp)) }
        Column(modifier = Modifier .fillMaxWidth() .weight(1f, fill = false) .verticalScroll(scrollState) .padding(horizontal = 16.dp, vertical = 12.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) { Unit;
            if (routine == null) {
                val presetStripTitle = remember(context, store.resolvedLang, store.langRevision) {
                    resolveRoutinePresetStripTitle(context, store.resolvedLang)
                }
                val presets = remember(context, store.resolvedLang, store.langRevision) {
                    resolveRoutinePresets(context, store.resolvedLang)
                }
                RoutinePresetStrip(
                    title = presetStripTitle,
                    presets = presets,
                    selectedPresetId = selectedPresetId,
                    onSelect = { preset ->
                        selectedPresetId = preset.id
                        val prevMode = mode
                        name = preset.name
                        mode = RoutineMode.CRON
                        cron = preset.cron
                        if (prevMode == RoutineMode.WEBHOOK) webhookTrigger = false
                        prompt = preset.prompt
                        err = ""
                    },
                )
            }
            if (routine == null && allowBotSelection) {
                val activeBotName = store.bots.firstOrNull { it.id == selectedBotId }?.displayName ?: selectedBotId.ifBlank { store.t("rtNoBots") }
                SectionCard {
                    Box(modifier = Modifier.fillMaxWidth()) { Unit;
                        Row(
                            modifier = Modifier.fillMaxWidth().clip(PebbleDimens.rowShape)
                                .clickable(enabled = store.bots.isNotEmpty()) { botMenuOpen = true }
                                .padding(horizontal = 14.dp, vertical = 12.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) { Unit;
                            Text(text = store.t("rtBotField"), color = p.text2, fontSize = PebbleFont.secondary, modifier = Modifier.weight(1f)); Text(text = activeBotName, color = p.text, fontSize = PebbleFont.body, fontWeight = FontWeight.Medium, maxLines = 1, overflow = TextOverflow.Ellipsis); Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute)
                        }
                        DropdownMenu(expanded = botMenuOpen, onDismissRequest = { botMenuOpen = false }, containerColor = p.card) { Unit;
                            store.bots.forEach { b -> DropdownMenuItem(
                                    text = { Text(b.displayName, color = p.text, fontSize = PebbleFont.body) },
                                    onClick = { val prevH = botHarness; val nextH = b.harness?.trim().orEmpty(); selectedBotId = b.id; botMenuOpen = false; if (harness.trim().isEmpty() && nextH.isNotEmpty() && nextH != prevH) { model = ""; scope.launch { runCatching { store.loadModels(nextH) } } } },
                                )
                            }
                        }
                    }
                }
            }
            OutlinedTextField(value = name, onValueChange = { name = it }, placeholder = { Text(store.t("rtNamePh")) }, singleLine = true, shape = PebbleDimens.rowShape, colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth())
            FlowRow(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) { Unit;
                RoutineMode.entries.forEach { m ->
                    val lbl = when (m) {
                        RoutineMode.INTERVAL -> store.t("rtModeInterval"); RoutineMode.DAILY -> store.t("rtModeDaily"); RoutineMode.CRON -> store.t("rtModeCron"); RoutineMode.ONCE -> store.t("rtModeOnce"); RoutineMode.WEBHOOK -> store.t("rtModeWebhook")
                    }
                    FilterChip(
                        selected = mode == m,
                        onClick = { mode = m; if (m == RoutineMode.WEBHOOK) webhookTrigger = true },
                        label = { Text(lbl, fontSize = PebbleFont.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis) },
                        colors = FilterChipDefaults.filterChipColors(containerColor = p.s1, labelColor = p.text2, selectedContainerColor = p.accent, selectedLabelColor = p.onAccent),
                    )
                }
            }
            when (mode) {
                RoutineMode.INTERVAL -> OutlinedTextField(value = every, onValueChange = { every = it }, placeholder = { Text(store.t("rtEveryPh")) }, keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number), singleLine = true, textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.body), shape = PebbleDimens.rowShape, colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth()); RoutineMode.DAILY -> OutlinedTextField(value = daily, onValueChange = { daily = it }, placeholder = { Text(store.t("rtDailyPh")) }, singleLine = true, textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.body), shape = PebbleDimens.rowShape, colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth()); RoutineMode.CRON -> OutlinedTextField(value = cron, onValueChange = { cron = it }, placeholder = { Text(store.t("rtCronPh")) }, singleLine = true, textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.body), shape = PebbleDimens.rowShape, colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth()); RoutineMode.ONCE -> OutlinedTextField(value = runAt, onValueChange = { runAt = it }, label = { Text(store.t("rtRunAt"), fontSize = PebbleFont.caption) }, placeholder = { Text(store.t("rtRunAtPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) }, singleLine = true, textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.body), shape = PebbleDimens.rowShape, colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth())
                RoutineMode.WEBHOOK -> Unit
            }
            if (mode == RoutineMode.WEBHOOK) {
                OutlinedTextField(value = secret, onValueChange = { secret = it }, enabled = !clearSecret, placeholder = { Text(if (secretSet && !clearSecret) store.t("rtWebhookSecretSetPh") else store.t("rtWebhookSecretPh")) }, visualTransformation = PasswordVisualTransformation(), singleLine = true, shape = PebbleDimens.rowShape, colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth())
                if (secretSet) { Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) { Unit; Text(store.t("rtWebhookClearSecret"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f)); PebbleSwitch(checked = clearSecret, onCheckedChange = { clearSecret = it; if (it) secret = "" }) } }
            }
            OutlinedTextField(value = prompt, onValueChange = { prompt = it }, placeholder = { Text(store.t("rtPromptPh")) }, minLines = 3, maxLines = 10, shape = PebbleDimens.rowShape, colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth())
            Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) { Unit; Text(store.t("rtEnabled"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f)); PebbleSwitch(checked = enabled, onCheckedChange = { enabled = it }) }
            val advancedConfiguredCount = listOf(
                (mode == RoutineMode.DAILY || mode == RoutineMode.CRON || mode == RoutineMode.ONCE) && timezone.trim().isNotEmpty(),
                mode != RoutineMode.WEBHOOK && watchCommand.trim().isNotEmpty(),
                mode != RoutineMode.WEBHOOK && webhookTrigger,
                webhookUrl.trim().isNotEmpty(),
                delivery != "receipt",
                permMode.isNotEmpty(),
                targetDevice.trim().isNotEmpty(),
                failoverPolicy != "auto",
                onError != "notify",
                envRefs.isNotEmpty(),
                requiresBinsText.trim().isNotEmpty(),
                setupCommand.trim().isNotEmpty(),
                workloadKey.trim().isNotEmpty(),
                harness.trim().isNotEmpty() || model.trim().isNotEmpty(),
            ).count { it }
            SectionCard {
                Row(
                    modifier = Modifier.fillMaxWidth().clip(PebbleDimens.rowShape)
                        .clickable { advancedExpanded = !advancedExpanded }
                        .padding(horizontal = 14.dp, vertical = 12.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(text = store.t("rtAdvancedSettings"), color = p.text, fontSize = PebbleFont.body, fontWeight = FontWeight.Medium, modifier = Modifier.weight(1f))
                    if (advancedConfiguredCount > 0) {
                        ai.pebble.android.ui.theme.TagPill(text = store.t("rtAdvancedConfigured", mapOf("n" to advancedConfiguredCount)), bg = p.s1, fg = p.text2)
                    }
                    Icon(
                        painter = painterResource(if (advancedExpanded) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore),
                        contentDescription = store.t("rtAdvancedSettings"),
                        tint = p.mute,
                        modifier = Modifier.size(18.dp),
                    )
                }
            }
            AnimatedVisibility(visible = advancedExpanded) {
                Column(modifier = Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                    if (mode == RoutineMode.DAILY || mode == RoutineMode.CRON || mode == RoutineMode.ONCE) {
                        Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                            OutlinedTextField(value = timezone, onValueChange = { timezone = it }, label = { Text(store.t("rtTimezone"), fontSize = PebbleFont.caption) }, placeholder = { Text(store.t("rtTimezonePh"), fontSize = PebbleFont.secondary) }, singleLine = true, textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.body), shape = PebbleDimens.rowShape, colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth())
                            FlowRow(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                val trimmedTz = timezone.trim()
                                FilterChip(
                                    selected = trimmedTz.isEmpty(),
                                    onClick = { timezone = "" },
                                    label = { Text(store.t("rtTimezoneInheritOption"), fontSize = PebbleFont.caption, maxLines = 1, overflow = TextOverflow.Ellipsis) },
                                    colors = FilterChipDefaults.filterChipColors(containerColor = p.s1, labelColor = p.text2, selectedContainerColor = p.accent, selectedLabelColor = p.onAccent),
                                )
                                COMMON_IANA_TIMEZONES.forEach { tz ->
                                    val selected = trimmedTz == tz
                                    FilterChip(
                                        selected = selected,
                                        onClick = { timezone = if (selected) "" else tz },
                                        label = { Text(tz, fontFamily = MonoFont, fontSize = PebbleFont.caption, maxLines = 1, overflow = TextOverflow.Ellipsis) },
                                        colors = FilterChipDefaults.filterChipColors(containerColor = p.s1, labelColor = p.text2, selectedContainerColor = p.accent, selectedLabelColor = p.onAccent),
                                    )
                                }
                            }
                        }
                    }
                    if (mode != RoutineMode.WEBHOOK) { OutlinedTextField(value = watchCommand, onValueChange = { watchCommand = it }, label = { Text(store.t("rtWatchCommand"), fontSize = PebbleFont.caption) }, placeholder = { Text(store.t("rtWatchCommandPh"), fontSize = PebbleFont.secondary) }, singleLine = true, textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary), shape = PebbleDimens.rowShape, colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth()); if (watchCommand.trim().isNotEmpty()) { OutlinedTextField(value = watchTimeoutSec, onValueChange = { watchTimeoutSec = it }, label = { Text(store.t("rtWatchTimeoutSec"), fontSize = PebbleFont.caption) }, placeholder = { Text("30", fontFamily = MonoFont, fontSize = PebbleFont.secondary) }, keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number), singleLine = true, textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.body), shape = PebbleDimens.rowShape, colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth()) } }
                    if (mode != RoutineMode.WEBHOOK) { Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) { Unit; Text(store.t("rtAllowWebhook"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f)); PebbleSwitch(checked = webhookTrigger, onCheckedChange = { webhookTrigger = it }) } }
                    if (mode != RoutineMode.WEBHOOK && webhookTrigger) { OutlinedTextField(value = secret, onValueChange = { secret = it }, enabled = !clearSecret, placeholder = { Text(if (secretSet && !clearSecret) store.t("rtWebhookSecretSetPh") else store.t("rtWebhookSecretPh")) }, visualTransformation = PasswordVisualTransformation(), singleLine = true, shape = PebbleDimens.rowShape, colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth()); if (secretSet) { Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) { Unit; Text(store.t("rtWebhookClearSecret"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f)); PebbleSwitch(checked = clearSecret, onCheckedChange = { clearSecret = it; if (it) secret = "" }) } } }
                    OutlinedTextField(value = webhookUrl, onValueChange = { webhookUrl = it }, placeholder = { Text(store.t("rtWebhookUrlPh"), fontFamily = MonoFont) }, singleLine = true, textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary), shape = PebbleDimens.rowShape, colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth()); val delivs = listOf("receipt" to store.t("rtDeliveryReceipt"), "notify" to store.t("rtDeliveryNotify"), "none" to store.t("rtDeliveryNone"))
                    ai.pebble.android.ui.theme.PebbleSegmentedSelector(options = delivs, selected = delivery, onSelect = { delivery = it })
                    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        Text(store.t("rtPermMode"), color = p.text2, fontSize = PebbleFont.secondary); val rtPerms = listOf("" to store.t("rtPermFollow"), "auto" to store.t("permMode_auto"), "plan" to store.t("permMode_plan"))
                        ai.pebble.android.ui.theme.PebbleSegmentedSelector(options = rtPerms, selected = permMode, onSelect = { permMode = it })
                    }
                    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        Text(store.t("rtOnErrorLabel"), color = p.text2, fontSize = PebbleFont.secondary); val rtOnErrors = listOf("notify" to store.t("rtOnErrorNotify"), "triage" to store.t("rtOnErrorTriage"), "auto_heal" to store.t("rtOnErrorAutoHeal"))
                        ai.pebble.android.ui.theme.PebbleSegmentedSelector(options = rtOnErrors, selected = onError, onSelect = { onError = it })
                    }
                    val targetDeviceOptions = remember(store.clusterStatus, targetDevice, store.langRevision) { routineTargetDeviceOptions(store, targetDevice) }
                    val currentTargetDeviceLabel = targetDeviceOptions.firstOrNull { it.first == targetDevice.trim() }?.second ?: targetDevice.trim().ifEmpty { store.t("rtTargetDeviceAuto") }
                    SectionCard {
                        Column(modifier = Modifier.padding(horizontal = 14.dp, vertical = 10.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                            Box(modifier = Modifier.fillMaxWidth()) {
                                Row(
                                    modifier = Modifier.fillMaxWidth().clip(PebbleDimens.rowShape)
                                        .clickable { targetDeviceMenuOpen = true }
                                        .padding(vertical = 6.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    Text(store.t("rtTargetDevice"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                                    Text(currentTargetDeviceLabel, color = p.text2, fontSize = PebbleFont.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                    Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute)
                                }
                                DropdownMenu(expanded = targetDeviceMenuOpen, onDismissRequest = { targetDeviceMenuOpen = false }, containerColor = p.card) {
                                    targetDeviceOptions.forEach { (id, lbl) ->
                                        DropdownMenuItem(
                                            text = { Text(lbl, color = p.text, fontSize = PebbleFont.body) },
                                            trailingIcon = if (targetDevice.trim() == id) {
                                                { Icon(painterResource(PebbleIcons.Check), contentDescription = null, tint = p.accent, modifier = Modifier.size(16.dp)) }
                                            } else { null },
                                            onClick = { failoverPolicy = nextFailoverPolicyForTargetDevice(targetDevice, id, failoverPolicy); targetDevice = id; targetDeviceMenuOpen = false },
                                        )
                                    }
                                }
                            }
                            Text(store.t("rtPortabilityHint"), color = p.mute, fontSize = PebbleFont.caption)
                            if (hasRoutinePortabilityRisk(if (mode != RoutineMode.WEBHOOK) watchCommand else "", setupCommand, prompt, targetDevice, failoverPolicy)) {
                                StatusTextBanner(text = store.t("rtPortabilityWarn"), error = true)
                            }
                            if (targetDevice.trim().isNotEmpty() || failoverPolicy != "auto") {
                                CardDivider()
                                Text(store.t("rtFailoverPolicy"), color = p.text2, fontSize = PebbleFont.secondary)
                                val failoverOptions = listOf("auto" to store.t("rtFailoverAuto"), "primary_only" to store.t("rtFailoverPrimaryOnly"))
                                ai.pebble.android.ui.theme.PebbleSegmentedSelector(options = failoverOptions, selected = failoverPolicy, onSelect = { failoverPolicy = it })
                            }
                        }
                    }
                    SectionCard {
                        Column(modifier = Modifier.padding(horizontal = 14.dp, vertical = 10.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                            HarnessModelInputWithMenu(
                                harness = harness,
                                model = model,
                                placeholder = store.t("rtModelPh"),
                                store = store,
                                onSelect = { nextH, nextM -> harness = nextH; model = nextM },
                                label = store.t("statModel"),
                                title = store.t("statModel"),
                                allowFollowParent = true,
                                followParentLabel = followBotLabel,
                                followParentSub = botModel,
                            )
                        }
                    }
                    SectionCard {
                        Column(modifier = Modifier.padding(horizontal = 14.dp, vertical = 10.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                            OutlinedTextField(value = requiresBinsText, onValueChange = { requiresBinsText = it }, label = { Text(store.t("rtRequiresBins"), fontSize = PebbleFont.secondary) }, placeholder = { Text(store.t("rtRequiresBinsPh"), fontSize = PebbleFont.secondary) }, textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary, color = p.text), singleLine = true, shape = PebbleDimens.rowShape, colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth())
                            OutlinedTextField(value = setupCommand, onValueChange = { setupCommand = it }, label = { Text(store.t("rtSetupCommand"), fontSize = PebbleFont.secondary) }, placeholder = { Text(store.t("rtSetupCommandPh"), fontSize = PebbleFont.secondary) }, textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary, color = p.text), singleLine = true, shape = PebbleDimens.rowShape, colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth())
                            OutlinedTextField(value = workloadKey, onValueChange = { workloadKey = it }, label = { Text(store.t("rtWorkloadKey"), fontSize = PebbleFont.secondary) }, placeholder = { Text(store.t("rtWorkloadKeyPh"), fontSize = PebbleFont.secondary) }, textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary, color = p.text), singleLine = true, shape = PebbleDimens.rowShape, colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth())
                        }
                    }
                    if (store.supports("vault") || envRefs.isNotEmpty()) {
                        VaultEnvRefsSection(
                            store = store,
                            selectedRefs = envRefs,
                            saving = saving,
                            onToggleRef = { refId, checked ->
                                envRefs = if (checked) normalizeVaultEnvRefs(envRefs + refId) else envRefs.filterNot { it == refId }
                            },
                        )
                    }
                }
            }
            Spacer(Modifier.height(16.dp))
        }
    }
}
