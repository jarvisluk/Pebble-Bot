package ai.pebble.android.ui.bots
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement; import androidx.compose.foundation.layout.Box; import androidx.compose.foundation.layout.Column; import androidx.compose.foundation.layout.ExperimentalLayoutApi; import androidx.compose.foundation.layout.FlowRow; import androidx.compose.foundation.layout.Row; import androidx.compose.foundation.layout.Spacer; import androidx.compose.foundation.layout.fillMaxWidth; import androidx.compose.foundation.layout.height; import androidx.compose.foundation.layout.imePadding; import androidx.compose.foundation.layout.navigationBarsPadding; import androidx.compose.foundation.layout.padding; import androidx.compose.foundation.layout.size; import androidx.compose.foundation.rememberScrollState; import androidx.compose.foundation.text.KeyboardOptions; import androidx.compose.foundation.verticalScroll; import androidx.compose.material3.DropdownMenu; import androidx.compose.material3.DropdownMenuItem; import androidx.compose.material3.ExperimentalMaterial3Api; import androidx.compose.material3.FilterChip; import androidx.compose.material3.FilterChipDefaults; import androidx.compose.material3.Icon; import androidx.compose.material3.OutlinedTextField; import androidx.compose.material3.SegmentedButton; import androidx.compose.material3.SegmentedButtonDefaults; import androidx.compose.material3.SingleChoiceSegmentedButtonRow; import androidx.compose.material3.Text; import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable; import androidx.compose.runtime.LaunchedEffect; import androidx.compose.runtime.derivedStateOf; import androidx.compose.runtime.getValue; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.remember; import androidx.compose.runtime.rememberCoroutineScope; import androidx.compose.runtime.setValue; import androidx.compose.ui.Alignment; import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip; import androidx.compose.ui.res.painterResource; import androidx.compose.ui.text.TextStyle; import androidx.compose.ui.text.font.FontWeight; import androidx.compose.ui.text.input.KeyboardType; import androidx.compose.ui.text.input.PasswordVisualTransformation; import androidx.compose.ui.text.style.TextAlign; import androidx.compose.ui.text.style.TextOverflow; import androidx.compose.ui.unit.dp; import ai.pebble.android.data.PebbleStore; import ai.pebble.android.data.RoutineItem; import ai.pebble.android.data.errText; import ai.pebble.android.data.resolveHarnessDefaultModel; import ai.pebble.android.ui.settings.ModelInputWithMenu; import ai.pebble.android.ui.settings.harnessDisplayLabel; import ai.pebble.android.ui.settings.harnessLabelForSelection; import ai.pebble.android.ui.settings.installedHarnessList; import ai.pebble.android.ui.theme.CardDivider; import ai.pebble.android.ui.theme.LoadingContent; import ai.pebble.android.ui.theme.LocalPalette; import ai.pebble.android.ui.theme.MonoFont; import ai.pebble.android.ui.theme.PebbleDimens; import ai.pebble.android.ui.theme.PebbleFont; import ai.pebble.android.ui.theme.PebbleIcons; import ai.pebble.android.ui.theme.PebbleSwitch; import ai.pebble.android.ui.theme.ScrollEdgeDivider; import ai.pebble.android.ui.theme.SectionCard; import ai.pebble.android.ui.theme.StatusTextBanner; import ai.pebble.android.ui.theme.pebbleFieldColors; import kotlinx.coroutines.launch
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
internal fun validateAndBuildRoutineBody(input: RoutineEditorInput): RoutineSaveValidation {
    val n = input.name.trim(); val pr = input.prompt.trim(); if (n.isEmpty()) return RoutineSaveValidation.Invalid("rtNameRequired"); if (pr.isEmpty()) return RoutineSaveValidation.Invalid("rtPromptRequired"); val everyMinutes = if (input.mode == RoutineMode.INTERVAL) (input.every.trim().toIntOrNull() ?: 0) else 0; val dailyAt = if (input.mode == RoutineMode.DAILY) input.daily.trim() else ""; val cronExpr = if (input.mode == RoutineMode.CRON) input.cron.trim() else ""; val runAtValue = if (input.mode == RoutineMode.ONCE) input.runAt.trim() else ""; val supportsTimezone = input.mode == RoutineMode.DAILY || input.mode == RoutineMode.CRON || input.mode == RoutineMode.ONCE; val timezoneValue = if (supportsTimezone) input.timezone.trim() else ""; val supportsWatch = input.mode != RoutineMode.WEBHOOK; val watchCommandValue = if (supportsWatch) input.watchCommand.trim() else ""; if (input.mode == RoutineMode.INTERVAL && everyMinutes <= 0) { return RoutineSaveValidation.Invalid("rtEveryPositive") }; if (input.mode == RoutineMode.DAILY && !Regex("^\\d{2}:\\d{2}$").matches(dailyAt)) { return RoutineSaveValidation.Invalid("rtTimeFormatErr") }; if (input.mode == RoutineMode.CRON && cronExpr.isEmpty()) { return RoutineSaveValidation.Invalid("rtCronRequired") }; if (input.mode == RoutineMode.ONCE && runAtValue.isEmpty()) { return RoutineSaveValidation.Invalid("rtRunAtRequired") }; var watchTimeoutValue = 0
    if (watchCommandValue.isNotEmpty()) { val rawTimeout = input.watchTimeoutSec.trim(); if (rawTimeout.isNotEmpty()) { val parsed = if (Regex("^\\d+$").matches(rawTimeout)) rawTimeout.toIntOrNull() else null; if (parsed == null || parsed < 1 || parsed > 300) { return RoutineSaveValidation.Invalid("rtWatchTimeoutRange") }; watchTimeoutValue = parsed } }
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
internal fun RoutineEditorSheet(store: PebbleStore, botId: String, routine: RoutineItem?, onDismiss: () -> Unit, allowBotSelection: Boolean = false) { val p = LocalPalette.current; val scope = rememberCoroutineScope(); val scrollState = rememberScrollState(); val scrolledTop by remember { derivedStateOf { scrollState.canScrollBackward } }
    val routineId = routine?.id
    val secretSet = routine?.webhookSecretSet == true
    val initial = remember(routineId) { initialRoutineEditorInput(routine) }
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
    var harnessMenuOpen by remember(routineId) { mutableStateOf(false) }
    var loadingModels by remember(routineId) { mutableStateOf(false) }
    var prompt by remember(routineId) { mutableStateOf(initial.prompt) }
    var enabled by remember(routineId) { mutableStateOf(initial.enabled) }
    var saving by remember(routineId) { mutableStateOf(false) }
    var err by remember(routineId) { mutableStateOf("") }
    val activeBotId = (if (routine == null && allowBotSelection) selectedBotId else botId).trim(); val selectedBot = store.bots.firstOrNull { it.id == activeBotId }; val botHarness = selectedBot?.harness?.trim().orEmpty(); val botModel = selectedBot?.model?.trim().orEmpty(); val installedHarnesses = remember(store.settings?.harnesses) { installedHarnessList(store) }; val trimmedHarness = harness.trim(); val isFollowingBotHarness = trimmedHarness.isEmpty()
    val effectiveHarness = trimmedHarness
        .ifEmpty { botHarness }
        .ifEmpty { store.settings?.defaultHarness?.trim().orEmpty() }
        .ifEmpty { installedHarnesses.firstOrNull()?.id.orEmpty() }
    val effectiveDefaultRawModel = remember(effectiveHarness, isFollowingBotHarness, botModel, store.settings) { val harnessDefault = resolveHarnessDefaultModel(effectiveHarness, store.settings); if (isFollowingBotHarness && botModel.isNotEmpty()) botModel else harnessDefault }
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
                                    onClick = { val prevH = botHarness; val nextH = b.harness?.trim().orEmpty(); selectedBotId = b.id; botMenuOpen = false; if (isFollowingBotHarness && nextH.isNotEmpty() && nextH != prevH) { model = ""; scope.launch { runCatching { store.loadModels(nextH) } } } },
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
            if (mode == RoutineMode.DAILY || mode == RoutineMode.CRON || mode == RoutineMode.ONCE) { OutlinedTextField(value = timezone, onValueChange = { timezone = it }, label = { Text(store.t("rtTimezone"), fontSize = PebbleFont.caption) }, placeholder = { Text(store.t("rtTimezonePh"), fontSize = PebbleFont.secondary) }, singleLine = true, textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.body), shape = PebbleDimens.rowShape, colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth()) }
            if (mode != RoutineMode.WEBHOOK) { OutlinedTextField(value = watchCommand, onValueChange = { watchCommand = it }, label = { Text(store.t("rtWatchCommand"), fontSize = PebbleFont.caption) }, placeholder = { Text(store.t("rtWatchCommandPh"), fontSize = PebbleFont.secondary) }, singleLine = true, textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary), shape = PebbleDimens.rowShape, colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth()); if (watchCommand.trim().isNotEmpty()) { OutlinedTextField(value = watchTimeoutSec, onValueChange = { watchTimeoutSec = it }, label = { Text(store.t("rtWatchTimeoutSec"), fontSize = PebbleFont.caption) }, placeholder = { Text("30", fontFamily = MonoFont, fontSize = PebbleFont.secondary) }, keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number), singleLine = true, textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.body), shape = PebbleDimens.rowShape, colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth()) } }
            if (mode != RoutineMode.WEBHOOK) { Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) { Unit; Text(store.t("rtAllowWebhook"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f)); PebbleSwitch(checked = webhookTrigger, onCheckedChange = { webhookTrigger = it }) } }
            if (mode == RoutineMode.WEBHOOK || webhookTrigger) { OutlinedTextField(value = secret, onValueChange = { secret = it }, enabled = !clearSecret, placeholder = { Text(if (secretSet && !clearSecret) store.t("rtWebhookSecretSetPh") else store.t("rtWebhookSecretPh")) }, visualTransformation = PasswordVisualTransformation(), singleLine = true, shape = PebbleDimens.rowShape, colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth()); if (secretSet) { Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) { Unit; Text(store.t("rtWebhookClearSecret"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f)); PebbleSwitch(checked = clearSecret, onCheckedChange = { clearSecret = it; if (it) secret = "" }) } } }
            OutlinedTextField(value = webhookUrl, onValueChange = { webhookUrl = it }, placeholder = { Text(store.t("rtWebhookUrlPh"), fontFamily = MonoFont) }, singleLine = true, textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary), shape = PebbleDimens.rowShape, colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth()); val delivs = listOf("receipt" to store.t("rtDeliveryReceipt"), "notify" to store.t("rtDeliveryNotify"), "none" to store.t("rtDeliveryNone"))
            SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) { Unit;
                delivs.forEachIndexed { idx, (key, lbl) -> SegmentedButton(selected = delivery == key, onClick = { delivery = key }, shape = SegmentedButtonDefaults.itemShape(idx, delivs.size), label = { Text(lbl, fontSize = PebbleFont.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis) })
                }
            }
            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Text(store.t("rtPermMode"), color = p.text2, fontSize = PebbleFont.secondary); val rtPerms = listOf("" to store.t("rtPermFollow"), "auto" to store.t("permMode_auto"), "plan" to store.t("permMode_plan"))
                SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) { Unit;
                    rtPerms.forEachIndexed { idx, (key, lbl) -> SegmentedButton(selected = permMode == key, onClick = { permMode = key }, shape = SegmentedButtonDefaults.itemShape(idx, rtPerms.size), label = { Text(lbl, fontSize = PebbleFont.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis) })
                    }
                }
            }
            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Text(store.t("rtOnErrorLabel"), color = p.text2, fontSize = PebbleFont.secondary); val rtOnErrors = listOf("notify" to store.t("rtOnErrorNotify"), "triage" to store.t("rtOnErrorTriage"), "auto_heal" to store.t("rtOnErrorAutoHeal"))
                SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) { Unit;
                    rtOnErrors.forEachIndexed { idx, (key, lbl) -> SegmentedButton(selected = onError == key, onClick = { onError = key }, shape = SegmentedButtonDefaults.itemShape(idx, rtOnErrors.size), label = { Text(lbl, fontSize = PebbleFont.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis) })
                    }
                }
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
                                    onClick = { targetDevice = id; targetDeviceMenuOpen = false },
                                )
                            }
                        }
                    }
                    if (targetDevice.trim().isNotEmpty() || failoverPolicy != "auto") {
                        CardDivider()
                        Text(store.t("rtFailoverPolicy"), color = p.text2, fontSize = PebbleFont.secondary)
                        val failoverOptions = listOf("auto" to store.t("rtFailoverAuto"), "primary_only" to store.t("rtFailoverPrimaryOnly"))
                        SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                            failoverOptions.forEachIndexed { idx, (key, lbl) ->
                                SegmentedButton(selected = failoverPolicy == key, onClick = { failoverPolicy = key }, shape = SegmentedButtonDefaults.itemShape(idx, failoverOptions.size), label = { Text(lbl, fontSize = PebbleFont.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis) })
                            }
                        }
                    }
                }
            }
            SectionCard {
                Column(modifier = Modifier.padding(horizontal = 14.dp, vertical = 10.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) { Unit;
                    Box(modifier = Modifier.fillMaxWidth()) { Unit;
                        val curHarnessLbl = if (isFollowingBotHarness) { followBotLabel } else { harnessLabelForSelection(trimmedHarness, store) }
                        Row(
                            modifier = Modifier.fillMaxWidth().clip(PebbleDimens.rowShape)
                                .clickable { harnessMenuOpen = true }
                                .padding(vertical = 6.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) { Unit;
                            Text(store.t("statHarness"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f)); Text(curHarnessLbl, color = p.text2, fontSize = PebbleFont.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis); Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute)
                        }
                        DropdownMenu(expanded = harnessMenuOpen, onDismissRequest = { harnessMenuOpen = false }, containerColor = p.card) { Unit;
                            DropdownMenuItem(
                                text = { Text(followBotLabel, color = p.text, fontSize = PebbleFont.body) },
                                trailingIcon = if (isFollowingBotHarness) {
                                    { Icon(painterResource(PebbleIcons.Check), contentDescription = null, tint = p.accent, modifier = Modifier.size(16.dp)) }
                                } else { null },
                                onClick = { harnessMenuOpen = false; if (!isFollowingBotHarness) { harness = ""; model = ""; val loadH = botHarness.ifEmpty { store.settings?.defaultHarness?.trim().orEmpty() }; if (loadH.isNotEmpty()) { scope.launch { runCatching { store.loadModels(loadH) } } } } },
                            )
                            installedHarnesses.forEach { h -> DropdownMenuItem(
                                    text = { Text(h.title, color = p.text, fontSize = PebbleFont.body) },
                                    trailingIcon = if (trimmedHarness == h.id) {
                                        { Icon(painterResource(PebbleIcons.Check), contentDescription = null, tint = p.accent, modifier = Modifier.size(16.dp)) }
                                    } else { null },
                                    onClick = { harnessMenuOpen = false; if (trimmedHarness != h.id) { harness = h.id; model = ""; scope.launch { runCatching { store.loadModels(h.id) } } } },
                                )
                            }
                        }
                    }
                    CardDivider(); Text(store.t("statModel"), color = p.text2, fontSize = PebbleFont.secondary)
                    ModelInputWithMenu(
                        value = model,
                        placeholder = if (isFollowingBotHarness) store.t("rtModelPh") else store.t("rtModelHarnessPh"),
                        harness = effectiveHarness,
                        candidates = store.models[effectiveHarness].orEmpty(),
                        loading = loadingModels,
                        onLoadCandidates = { if (effectiveHarness.isNotEmpty() && !loadingModels) { loadingModels = true; scope.launch { try { store.loadModels(effectiveHarness) } finally { loadingModels = false } } } },
                        onRefreshCandidates = { if (effectiveHarness.isNotEmpty() && !loadingModels) { loadingModels = true; scope.launch { try { store.loadModels(effectiveHarness, force = true) } finally { loadingModels = false } } } },
                        onValueChange = { model = it },
                        store = store,
                        title = store.t("statModel"),
                        resolvedDefaultModel = effectiveDefaultRawModel,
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
            OutlinedTextField(value = prompt, onValueChange = { prompt = it }, placeholder = { Text(store.t("rtPromptPh")) }, minLines = 3, maxLines = 10, shape = PebbleDimens.rowShape, colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth())
            Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) { Unit; Text(store.t("rtEnabled"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f)); PebbleSwitch(checked = enabled, onCheckedChange = { enabled = it }) }
            Spacer(Modifier.height(16.dp))
        }
    }
}
