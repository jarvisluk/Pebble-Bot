package ai.pebble.android.ui.bots

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilterChip
import androidx.compose.material3.FilterChipDefaults
import androidx.compose.material3.Icon
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.RoutineItem
import ai.pebble.android.data.errText
import ai.pebble.android.data.resolveHarnessDefaultModel
import ai.pebble.android.ui.settings.ModelInputWithMenu
import ai.pebble.android.ui.settings.harnessDisplayLabel
import ai.pebble.android.ui.settings.harnessLabelForSelection
import ai.pebble.android.ui.settings.installedHarnessList
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.LoadingContent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.PebbleSwitch
import ai.pebble.android.ui.theme.ScrollEdgeDivider
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.StatusTextBanner
import ai.pebble.android.ui.theme.pebbleFieldColors
import kotlinx.coroutines.launch

internal enum class RoutineMode { INTERVAL, DAILY, CRON, ONCE, WEBHOOK }

internal data class RoutineEditorInput(
    val name: String,
    val mode: RoutineMode,
    val every: String,
    val daily: String,
    val cron: String,
    val runAt: String,
    val timezone: String,
    val watchCommand: String,
    val watchTimeoutSec: String,
    val webhookTrigger: Boolean,
    val secret: String,
    val clearSecret: Boolean,
    val webhookUrl: String,
    val delivery: String,
    val permMode: String,
    val onError: String = "notify",
    val harness: String = "",
    val model: String = "",
    val prompt: String,
    val enabled: Boolean,
)

internal sealed class RoutineSaveValidation {
    data class Valid(val body: Map<String, Any?>) : RoutineSaveValidation()
    data class Invalid(val errorKey: String) : RoutineSaveValidation()
}

internal fun detectRoutineMode(routine: RoutineItem?): RoutineMode {
    val hasEvery = (routine?.everyMinutes ?: 0) > 0
    val hasDaily = !routine?.dailyAt.isNullOrBlank()
    val hasCron = !routine?.cron.isNullOrBlank()
    val hasRunAt = !routine?.runAt.isNullOrBlank()
    return when {
        hasCron -> RoutineMode.CRON
        hasDaily && !hasEvery -> RoutineMode.DAILY
        hasRunAt && !hasEvery -> RoutineMode.ONCE
        !hasEvery && !hasDaily && !hasRunAt && routine?.webhookTrigger == true -> RoutineMode.WEBHOOK
        else -> RoutineMode.INTERVAL
    }
}

internal fun validateAndBuildRoutineBody(input: RoutineEditorInput): RoutineSaveValidation {
    val n = input.name.trim()
    val pr = input.prompt.trim()
    if (n.isEmpty()) return RoutineSaveValidation.Invalid("rtNameRequired")
    if (pr.isEmpty()) return RoutineSaveValidation.Invalid("rtPromptRequired")

    val everyMinutes = if (input.mode == RoutineMode.INTERVAL) (input.every.trim().toIntOrNull() ?: 0) else 0
    val dailyAt = if (input.mode == RoutineMode.DAILY) input.daily.trim() else ""
    val cronExpr = if (input.mode == RoutineMode.CRON) input.cron.trim() else ""
    val runAtValue = if (input.mode == RoutineMode.ONCE) input.runAt.trim() else ""
    val supportsTimezone = input.mode == RoutineMode.DAILY || input.mode == RoutineMode.CRON || input.mode == RoutineMode.ONCE
    val timezoneValue = if (supportsTimezone) input.timezone.trim() else ""
    val supportsWatch = input.mode != RoutineMode.WEBHOOK
    val watchCommandValue = if (supportsWatch) input.watchCommand.trim() else ""

    if (input.mode == RoutineMode.INTERVAL && everyMinutes <= 0) {
        return RoutineSaveValidation.Invalid("rtEveryPositive")
    }
    if (input.mode == RoutineMode.DAILY && !Regex("^\\d{2}:\\d{2}$").matches(dailyAt)) {
        return RoutineSaveValidation.Invalid("rtTimeFormatErr")
    }
    if (input.mode == RoutineMode.CRON && cronExpr.isEmpty()) {
        return RoutineSaveValidation.Invalid("rtCronRequired")
    }
    if (input.mode == RoutineMode.ONCE && runAtValue.isEmpty()) {
        return RoutineSaveValidation.Invalid("rtRunAtRequired")
    }

    var watchTimeoutValue = 0
    if (watchCommandValue.isNotEmpty()) {
        val rawTimeout = input.watchTimeoutSec.trim()
        if (rawTimeout.isNotEmpty()) {
            val parsed = if (Regex("^\\d+$").matches(rawTimeout)) rawTimeout.toIntOrNull() else null
            if (parsed == null || parsed < 1 || parsed > 300) {
                return RoutineSaveValidation.Invalid("rtWatchTimeoutRange")
            }
            watchTimeoutValue = parsed
        }
    }

    val body = mutableMapOf<String, Any?>(
        "name" to n,
        "everyMinutes" to everyMinutes,
        "dailyAt" to dailyAt,
        "cron" to cronExpr,
        "runAt" to runAtValue,
        "timezone" to timezoneValue,
        "webhookTrigger" to (input.mode == RoutineMode.WEBHOOK || input.webhookTrigger),
        "webhookUrl" to input.webhookUrl.trim(),
        "watchCommand" to watchCommandValue,
        "watchTimeoutSec" to watchTimeoutValue,
        "prompt" to pr,
        "harness" to input.harness.trim(),
        "model" to input.model.trim(),
        "mainDelivery" to input.delivery,
        "permissionMode" to input.permMode,
        "onError" to input.onError,
        "enabled" to input.enabled,
    )
    val sec = input.secret.trim()
    if (input.clearSecret) {
        body["clearWebhookSecret"] = true
    } else if (sec.isNotEmpty()) {
        body["webhookSecret"] = sec
    }
    return RoutineSaveValidation.Valid(body)
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
internal fun RoutineEditorSheet(
    store: PebbleStore,
    botId: String,
    routine: RoutineItem?,
    onDismiss: () -> Unit,
    allowBotSelection: Boolean = false,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val scrollState = rememberScrollState()
    val scrolledTop by remember { derivedStateOf { scrollState.canScrollBackward } }

    val hasEvery = (routine?.everyMinutes ?: 0) > 0
    val hasDaily = !routine?.dailyAt.isNullOrBlank()
    val hasCron = !routine?.cron.isNullOrBlank()
    val initialMode = detectRoutineMode(routine)

    var selectedBotId by remember(routine?.id, botId) {
        mutableStateOf(botId.ifBlank { store.bots.firstOrNull()?.id.orEmpty() })
    }
    var botMenuOpen by remember(routine?.id, botId) { mutableStateOf(false) }
    var name by remember(routine?.id) { mutableStateOf(routine?.name.orEmpty()) }
    var mode by remember(routine?.id) { mutableStateOf(initialMode) }
    var every by remember(routine?.id) { mutableStateOf(if (hasEvery) "${routine?.everyMinutes}" else "60") }
    var daily by remember(routine?.id) { mutableStateOf(if (hasDaily) routine.dailyAt.orEmpty() else "09:00") }
    var cron by remember(routine?.id) { mutableStateOf(if (hasCron) routine.cron.orEmpty() else "0 9 * * 1-5") }
    var runAt by remember(routine?.id) { mutableStateOf(routine?.runAt.orEmpty()) }
    var timezone by remember(routine?.id) { mutableStateOf(routine?.timezone.orEmpty()) }
    var watchCommand by remember(routine?.id) { mutableStateOf(routine?.watchCommand.orEmpty()) }
    var watchTimeoutSec by remember(routine?.id) {
        mutableStateOf(routine?.watchTimeoutSec?.takeIf { it > 0 }?.toString() ?: "30")
    }
    var webhookTrigger by remember(routine?.id) {
        mutableStateOf(routine?.webhookTrigger == true || initialMode == RoutineMode.WEBHOOK)
    }
    var secret by remember(routine?.id) { mutableStateOf("") }
    val secretSet = routine?.webhookSecretSet == true
    var clearSecret by remember(routine?.id) { mutableStateOf(false) }
    var webhookUrl by remember(routine?.id) { mutableStateOf(routine?.webhookUrl.orEmpty()) }
    var delivery by remember(routine?.id) { mutableStateOf(routine?.mainDelivery ?: "receipt") }
    var permMode by remember(routine?.id) {
        mutableStateOf(
            when (routine?.permissionMode) {
                "auto", "plan" -> routine.permissionMode
                else -> ""
            },
        )
    }
    var onError by remember(routine?.id) {
        mutableStateOf(
            when (routine?.onError?.trim()?.lowercase()) {
                "triage", "auto_heal" -> routine.onError.trim().lowercase()
                else -> "notify"
            },
        )
    }
    var harness by remember(routine?.id) { mutableStateOf(routine?.harness.orEmpty().trim()) }
    var model by remember(routine?.id) { mutableStateOf(routine?.model.orEmpty().trim()) }
    var harnessMenuOpen by remember(routine?.id) { mutableStateOf(false) }
    var loadingModels by remember(routine?.id) { mutableStateOf(false) }
    var prompt by remember(routine?.id) { mutableStateOf(routine?.prompt.orEmpty()) }
    var enabled by remember(routine?.id) { mutableStateOf(routine?.enabled ?: true) }
    var saving by remember(routine?.id) { mutableStateOf(false) }
    var err by remember(routine?.id) { mutableStateOf("") }

    val activeBotId = (if (routine == null && allowBotSelection) selectedBotId else botId).trim()
    val selectedBot = store.bots.firstOrNull { it.id == activeBotId }
    val botHarness = selectedBot?.harness?.trim().orEmpty()
    val botModel = selectedBot?.model?.trim().orEmpty()
    val installedHarnesses = remember(store.settings?.harnesses) { installedHarnessList(store) }
    val trimmedHarness = harness.trim()
    val isFollowingBotHarness = trimmedHarness.isEmpty()
    val effectiveHarness = trimmedHarness
        .ifEmpty { botHarness }
        .ifEmpty { store.settings?.defaultHarness?.trim().orEmpty() }
        .ifEmpty { installedHarnesses.firstOrNull()?.id.orEmpty() }
    val effectiveDefaultRawModel = remember(effectiveHarness, isFollowingBotHarness, botModel, store.settings) {
        val harnessDefault = resolveHarnessDefaultModel(effectiveHarness, store.settings)
        if (isFollowingBotHarness && botModel.isNotEmpty()) botModel else harnessDefault
    }
    val botHarnessTitle = harnessDisplayLabel(botHarness, store)
    val followBotLabel = if (botHarnessTitle.isNotEmpty()) {
        store.t("rtHarnessFollowBot", mapOf("harness" to botHarnessTitle))
    } else {
        store.t("rtHarnessFollowBotPlain")
    }

    LaunchedEffect(Unit) {
        if (store.settings == null) {
            runCatching { store.loadSettings() }
        }
    }

    fun save() {
        val targetBotId = (if (routine == null && allowBotSelection) selectedBotId else botId).trim()
        if (targetBotId.isEmpty()) {
            err = store.t("rtBotRequired")
            return
        }
        val result = validateAndBuildRoutineBody(
            RoutineEditorInput(
                name = name,
                mode = mode,
                every = every,
                daily = daily,
                cron = cron,
                runAt = runAt,
                timezone = timezone,
                watchCommand = watchCommand,
                watchTimeoutSec = watchTimeoutSec,
                webhookTrigger = webhookTrigger,
                secret = secret,
                clearSecret = clearSecret,
                webhookUrl = webhookUrl,
                delivery = delivery,
                permMode = permMode,
                onError = onError,
                harness = harness,
                model = model,
                prompt = prompt,
                enabled = enabled,
            ),
        )
        when (result) {
            is RoutineSaveValidation.Invalid -> {
                err = store.t(result.errorKey)
                return
            }
            is RoutineSaveValidation.Valid -> {
                err = ""
                saving = true
                scope.launch {
                    try {
                        if (routine != null) store.updateRoutine(targetBotId, routine.id, result.body)
                        else store.createRoutine(targetBotId, result.body)
                        onDismiss()
                    } catch (e: Throwable) {
                        err = errText(e, store.t("rtSaveFailed"))
                    } finally {
                        saving = false
                    }
                }
            }
        }
    }

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .navigationBarsPadding()
            .imePadding(),
    ) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 8.dp, vertical = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            TextButton(onClick = onDismiss) { Text(store.t("cancel"), color = p.text2) }
            Text(
                text = routine?.name ?: store.t("routines"),
                color = p.text,
                fontSize = PebbleFont.title,
                fontWeight = FontWeight.Bold,
                textAlign = TextAlign.Center,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            TextButton(onClick = { save() }, enabled = !saving) {
                LoadingContent(loading = saving, color = p.accent) {
                    Text(store.t("rtSaveBtn"), color = p.accent, fontWeight = FontWeight.SemiBold)
                }
            }
        }

        ScrollEdgeDivider(visible = scrolledTop)

        if (err.isNotEmpty()) {
            StatusTextBanner(
                text = err,
                error = true,
                modifier = Modifier.padding(horizontal = 16.dp, vertical = 6.dp),
            )
        }

        Column(
            modifier = Modifier
                .fillMaxWidth()
                .weight(1f, fill = false)
                .verticalScroll(scrollState)
                .padding(horizontal = 16.dp, vertical = 12.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            if (routine == null && allowBotSelection) {
                val activeBotName = store.bots.firstOrNull { it.id == selectedBotId }?.displayName
                    ?: selectedBotId.ifBlank { store.t("rtNoBots") }
                SectionCard {
                    Box(modifier = Modifier.fillMaxWidth()) {
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(PebbleDimens.rowShape)
                                .clickable(enabled = store.bots.isNotEmpty()) { botMenuOpen = true }
                                .padding(horizontal = 14.dp, vertical = 12.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Text(
                                text = store.t("rtBotField"),
                                color = p.text2,
                                fontSize = PebbleFont.secondary,
                                modifier = Modifier.weight(1f),
                            )
                            Text(
                                text = activeBotName,
                                color = p.text,
                                fontSize = PebbleFont.body,
                                fontWeight = FontWeight.Medium,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                            Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute)
                        }
                        DropdownMenu(
                            expanded = botMenuOpen,
                            onDismissRequest = { botMenuOpen = false },
                            containerColor = p.card,
                        ) {
                            store.bots.forEach { b ->
                                DropdownMenuItem(
                                    text = { Text(b.displayName, color = p.text, fontSize = PebbleFont.body) },
                                    onClick = {
                                        val prevH = botHarness
                                        val nextH = b.harness?.trim().orEmpty()
                                        selectedBotId = b.id
                                        botMenuOpen = false
                                        if (isFollowingBotHarness && nextH.isNotEmpty() && nextH != prevH) {
                                            model = ""
                                            scope.launch { runCatching { store.loadModels(nextH) } }
                                        }
                                    },
                                )
                            }
                        }
                    }
                }
            }

            OutlinedTextField(
                value = name,
                onValueChange = { name = it },
                placeholder = { Text(store.t("rtNamePh")) },
                singleLine = true,
                shape = PebbleDimens.rowShape,
                colors = pebbleFieldColors(),
                modifier = Modifier.fillMaxWidth(),
            )

            FlowRow(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                RoutineMode.entries.forEach { m ->
                    val lbl = when (m) {
                        RoutineMode.INTERVAL -> store.t("rtModeInterval")
                        RoutineMode.DAILY -> store.t("rtModeDaily")
                        RoutineMode.CRON -> store.t("rtModeCron")
                        RoutineMode.ONCE -> store.t("rtModeOnce")
                        RoutineMode.WEBHOOK -> store.t("rtModeWebhook")
                    }
                    FilterChip(
                        selected = mode == m,
                        onClick = {
                            mode = m
                            if (m == RoutineMode.WEBHOOK) webhookTrigger = true
                        },
                        label = { Text(lbl, fontSize = PebbleFont.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis) },
                        colors = FilterChipDefaults.filterChipColors(
                            containerColor = p.s1,
                            labelColor = p.text2,
                            selectedContainerColor = p.accent,
                            selectedLabelColor = p.onAccent,
                        ),
                    )
                }
            }

            when (mode) {
                RoutineMode.INTERVAL -> OutlinedTextField(
                    value = every,
                    onValueChange = { every = it },
                    placeholder = { Text(store.t("rtEveryPh")) },
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                    singleLine = true,
                    textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.body),
                    shape = PebbleDimens.rowShape,
                    colors = pebbleFieldColors(),
                    modifier = Modifier.fillMaxWidth(),
                )
                RoutineMode.DAILY -> OutlinedTextField(
                    value = daily,
                    onValueChange = { daily = it },
                    placeholder = { Text(store.t("rtDailyPh")) },
                    singleLine = true,
                    textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.body),
                    shape = PebbleDimens.rowShape,
                    colors = pebbleFieldColors(),
                    modifier = Modifier.fillMaxWidth(),
                )
                RoutineMode.CRON -> OutlinedTextField(
                    value = cron,
                    onValueChange = { cron = it },
                    placeholder = { Text(store.t("rtCronPh")) },
                    singleLine = true,
                    textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.body),
                    shape = PebbleDimens.rowShape,
                    colors = pebbleFieldColors(),
                    modifier = Modifier.fillMaxWidth(),
                )
                RoutineMode.ONCE -> OutlinedTextField(
                    value = runAt,
                    onValueChange = { runAt = it },
                    label = { Text(store.t("rtRunAt"), fontSize = PebbleFont.caption) },
                    placeholder = { Text(store.t("rtRunAtPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                    singleLine = true,
                    textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.body),
                    shape = PebbleDimens.rowShape,
                    colors = pebbleFieldColors(),
                    modifier = Modifier.fillMaxWidth(),
                )
                RoutineMode.WEBHOOK -> Unit
            }

            if (mode == RoutineMode.DAILY || mode == RoutineMode.CRON || mode == RoutineMode.ONCE) {
                OutlinedTextField(
                    value = timezone,
                    onValueChange = { timezone = it },
                    label = { Text(store.t("rtTimezone"), fontSize = PebbleFont.caption) },
                    placeholder = { Text(store.t("rtTimezonePh"), fontSize = PebbleFont.secondary) },
                    singleLine = true,
                    textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.body),
                    shape = PebbleDimens.rowShape,
                    colors = pebbleFieldColors(),
                    modifier = Modifier.fillMaxWidth(),
                )
            }

            if (mode != RoutineMode.WEBHOOK) {
                OutlinedTextField(
                    value = watchCommand,
                    onValueChange = { watchCommand = it },
                    label = { Text(store.t("rtWatchCommand"), fontSize = PebbleFont.caption) },
                    placeholder = { Text(store.t("rtWatchCommandPh"), fontSize = PebbleFont.secondary) },
                    singleLine = true,
                    textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                    shape = PebbleDimens.rowShape,
                    colors = pebbleFieldColors(),
                    modifier = Modifier.fillMaxWidth(),
                )
                if (watchCommand.trim().isNotEmpty()) {
                    OutlinedTextField(
                        value = watchTimeoutSec,
                        onValueChange = { watchTimeoutSec = it },
                        label = { Text(store.t("rtWatchTimeoutSec"), fontSize = PebbleFont.caption) },
                        placeholder = { Text("30", fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                        singleLine = true,
                        textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.body),
                        shape = PebbleDimens.rowShape,
                        colors = pebbleFieldColors(),
                        modifier = Modifier.fillMaxWidth(),
                    )
                }
            }

            if (mode != RoutineMode.WEBHOOK) {
                Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                    Text(store.t("rtAllowWebhook"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                    PebbleSwitch(checked = webhookTrigger, onCheckedChange = { webhookTrigger = it })
                }
            }

            if (mode == RoutineMode.WEBHOOK || webhookTrigger) {
                OutlinedTextField(
                    value = secret,
                    onValueChange = { secret = it },
                    enabled = !clearSecret,
                    placeholder = {
                        Text(if (secretSet && !clearSecret) store.t("rtWebhookSecretSetPh") else store.t("rtWebhookSecretPh"))
                    },
                    visualTransformation = PasswordVisualTransformation(),
                    singleLine = true,
                    shape = PebbleDimens.rowShape,
                    colors = pebbleFieldColors(),
                    modifier = Modifier.fillMaxWidth(),
                )
                if (secretSet) {
                    Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                        Text(store.t("rtWebhookClearSecret"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                        PebbleSwitch(checked = clearSecret, onCheckedChange = { clearSecret = it; if (it) secret = "" })
                    }
                }
            }

            OutlinedTextField(
                value = webhookUrl,
                onValueChange = { webhookUrl = it },
                placeholder = { Text(store.t("rtWebhookUrlPh"), fontFamily = MonoFont) },
                singleLine = true,
                textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                shape = PebbleDimens.rowShape,
                colors = pebbleFieldColors(),
                modifier = Modifier.fillMaxWidth(),
            )

            val delivs = listOf(
                "receipt" to store.t("rtDeliveryReceipt"),
                "notify" to store.t("rtDeliveryNotify"),
                "none" to store.t("rtDeliveryNone"),
            )
            SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                delivs.forEachIndexed { idx, (key, lbl) ->
                    SegmentedButton(
                        selected = delivery == key,
                        onClick = { delivery = key },
                        shape = SegmentedButtonDefaults.itemShape(idx, delivs.size),
                        label = { Text(lbl, fontSize = PebbleFont.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis) },
                    )
                }
            }

            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Text(store.t("rtPermMode"), color = p.text2, fontSize = PebbleFont.secondary)
                val rtPerms = listOf(
                    "" to store.t("rtPermFollow"),
                    "auto" to store.t("permMode_auto"),
                    "plan" to store.t("permMode_plan"),
                )
                SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                    rtPerms.forEachIndexed { idx, (key, lbl) ->
                        SegmentedButton(
                            selected = permMode == key,
                            onClick = { permMode = key },
                            shape = SegmentedButtonDefaults.itemShape(idx, rtPerms.size),
                            label = { Text(lbl, fontSize = PebbleFont.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis) },
                        )
                    }
                }
            }

            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Text(store.t("rtOnErrorLabel"), color = p.text2, fontSize = PebbleFont.secondary)
                val rtOnErrors = listOf(
                    "notify" to store.t("rtOnErrorNotify"),
                    "triage" to store.t("rtOnErrorTriage"),
                    "auto_heal" to store.t("rtOnErrorAutoHeal"),
                )
                SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                    rtOnErrors.forEachIndexed { idx, (key, lbl) ->
                        SegmentedButton(
                            selected = onError == key,
                            onClick = { onError = key },
                            shape = SegmentedButtonDefaults.itemShape(idx, rtOnErrors.size),
                            label = { Text(lbl, fontSize = PebbleFont.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis) },
                        )
                    }
                }
            }

            SectionCard {
                Column(
                    modifier = Modifier.padding(horizontal = 14.dp, vertical = 10.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Box(modifier = Modifier.fillMaxWidth()) {
                        val curHarnessLbl = if (isFollowingBotHarness) {
                            followBotLabel
                        } else {
                            harnessLabelForSelection(trimmedHarness, store)
                        }
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(PebbleDimens.rowShape)
                                .clickable { harnessMenuOpen = true }
                                .padding(vertical = 6.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Text(store.t("statHarness"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                            Text(curHarnessLbl, color = p.text2, fontSize = PebbleFont.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis)
                            Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute)
                        }
                        DropdownMenu(
                            expanded = harnessMenuOpen,
                            onDismissRequest = { harnessMenuOpen = false },
                            containerColor = p.card,
                        ) {
                            DropdownMenuItem(
                                text = { Text(followBotLabel, color = p.text, fontSize = PebbleFont.body) },
                                trailingIcon = if (isFollowingBotHarness) {
                                    { Icon(painterResource(PebbleIcons.Check), contentDescription = null, tint = p.accent, modifier = Modifier.size(16.dp)) }
                                } else {
                                    null
                                },
                                onClick = {
                                    harnessMenuOpen = false
                                    if (!isFollowingBotHarness) {
                                        harness = ""
                                        model = ""
                                        val loadH = botHarness.ifEmpty { store.settings?.defaultHarness?.trim().orEmpty() }
                                        if (loadH.isNotEmpty()) {
                                            scope.launch { runCatching { store.loadModels(loadH) } }
                                        }
                                    }
                                },
                            )
                            installedHarnesses.forEach { h ->
                                DropdownMenuItem(
                                    text = { Text(h.title, color = p.text, fontSize = PebbleFont.body) },
                                    trailingIcon = if (trimmedHarness == h.id) {
                                        { Icon(painterResource(PebbleIcons.Check), contentDescription = null, tint = p.accent, modifier = Modifier.size(16.dp)) }
                                    } else {
                                        null
                                    },
                                    onClick = {
                                        harnessMenuOpen = false
                                        if (trimmedHarness != h.id) {
                                            harness = h.id
                                            model = ""
                                            scope.launch { runCatching { store.loadModels(h.id) } }
                                        }
                                    },
                                )
                            }
                        }
                    }
                    CardDivider()
                    Text(store.t("statModel"), color = p.text2, fontSize = PebbleFont.secondary)
                    ModelInputWithMenu(
                        value = model,
                        placeholder = if (isFollowingBotHarness) store.t("rtModelPh") else store.t("rtModelHarnessPh"),
                        harness = effectiveHarness,
                        candidates = store.models[effectiveHarness].orEmpty(),
                        loading = loadingModels,
                        onLoadCandidates = {
                            if (effectiveHarness.isNotEmpty() && !loadingModels) {
                                loadingModels = true
                                scope.launch {
                                    try {
                                        store.loadModels(effectiveHarness)
                                    } finally {
                                        loadingModels = false
                                    }
                                }
                            }
                        },
                        onRefreshCandidates = {
                            if (effectiveHarness.isNotEmpty() && !loadingModels) {
                                loadingModels = true
                                scope.launch {
                                    try {
                                        store.loadModels(effectiveHarness, force = true)
                                    } finally {
                                        loadingModels = false
                                    }
                                }
                            }
                        },
                        onValueChange = { model = it },
                        store = store,
                        title = store.t("statModel"),
                        resolvedDefaultModel = effectiveDefaultRawModel,
                    )
                }
            }

            OutlinedTextField(
                value = prompt,
                onValueChange = { prompt = it },
                placeholder = { Text(store.t("rtPromptPh")) },
                minLines = 3,
                maxLines = 10,
                shape = PebbleDimens.rowShape,
                colors = pebbleFieldColors(),
                modifier = Modifier.fillMaxWidth(),
            )

            Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                Text(store.t("rtEnabled"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                PebbleSwitch(checked = enabled, onCheckedChange = { enabled = it })
            }

            Spacer(Modifier.height(16.dp))
        }
    }
}
