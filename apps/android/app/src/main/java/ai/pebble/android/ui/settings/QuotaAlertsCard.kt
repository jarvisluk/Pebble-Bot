package ai.pebble.android.ui.settings

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilterChip
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.SectionCard
import kotlinx.coroutines.launch
import kotlinx.serialization.Serializable

@Serializable
data class QuotaAlertsConfigDto(
    val enabled: Boolean = false,
    val warnPercent: Int = 20,
    val criticalPercent: Int = 5,
    val hysteresisPercent: Int = 5,
    val burnFastPercentPerHour: Int = 30,
    val dailyCap: Int = 10,
    val resetNotify: Boolean = true,
    val resetSoonMinutes: Int = 0,
    val resetSoonOnlyWhenLow: Boolean = true,
    val criticalBypassDnd: Boolean = true,
    val quietHoursEnabled: Boolean = false,
    val quietHoursStart: String = "23:00",
    val quietHoursEnd: String = "08:00",
    val accountAliases: Map<String, String> = emptyMap(),
)

@Serializable
data class PushCategoriesDto(
    val bot: Boolean = true,
    val approvalsAndTakeover: Boolean = true,
    val projectSync: Boolean = true,
    val quota: Boolean = true,
    val systemAndMesh: Boolean = true,
)

data class QuotaAlertAliasTarget(
    val key: String,
    val label: String,
)

private suspend fun PebbleStore.loadQuotaAlertsConfig(): QuotaAlertsConfigDto =
    api.call("/api/harnesses/quota/alerts/config")

private suspend fun PebbleStore.saveQuotaAlertsConfig(cfg: QuotaAlertsConfigDto): QuotaAlertsConfigDto =
    api.call(
        "/api/harnesses/quota/alerts/config",
        method = "PUT",
        body = mapOf(
            "enabled" to cfg.enabled,
            "warnPercent" to cfg.warnPercent,
            "criticalPercent" to cfg.criticalPercent,
            "hysteresisPercent" to cfg.hysteresisPercent,
            "burnFastPercentPerHour" to cfg.burnFastPercentPerHour,
            "dailyCap" to cfg.dailyCap,
            "resetNotify" to cfg.resetNotify,
            "resetSoonMinutes" to cfg.resetSoonMinutes,
            "resetSoonOnlyWhenLow" to cfg.resetSoonOnlyWhenLow,
            "criticalBypassDnd" to cfg.criticalBypassDnd,
            "quietHoursEnabled" to cfg.quietHoursEnabled,
            "quietHoursStart" to cfg.quietHoursStart,
            "quietHoursEnd" to cfg.quietHoursEnd,
            "accountAliases" to cfg.accountAliases,
        ),
    )

private suspend fun PebbleStore.sendTestQuotaAlert() {
    api.call<Map<String, Boolean>>("/api/harnesses/quota/alerts/test", method = "POST")
}

private suspend fun PebbleStore.loadPushCategories(): PushCategoriesDto =
    api.call("/api/push/categories")

private suspend fun PebbleStore.savePushCategories(cats: PushCategoriesDto): PushCategoriesDto =
    api.call(
        "/api/push/categories",
        method = "PUT",
        body = mapOf(
            "bot" to cats.bot,
            "approvalsAndTakeover" to cats.approvalsAndTakeover,
            "projectSync" to cats.projectSync,
            "quota" to cats.quota,
            "systemAndMesh" to cats.systemAndMesh,
        ),
    )

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun QuotaAlertsCard(
    store: PebbleStore,
    aliasTargets: List<QuotaAlertAliasTarget>,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    var cfg by remember { mutableStateOf(QuotaAlertsConfigDto()) }
    var pushCats by remember { mutableStateOf(PushCategoriesDto()) }
    var loaded by remember { mutableStateOf(false) }
    var saving by remember { mutableStateOf(false) }
    var showAdvanced by remember { mutableStateOf(false) }
    var statusMessage by remember { mutableStateOf("") }

    LaunchedEffect(store.isConnected) {
        if (!store.isConnected) return@LaunchedEffect
        runCatching { store.loadQuotaAlertsConfig() }
            .onSuccess { cfg = it }
        runCatching { store.loadPushCategories() }
            .onSuccess { pushCats = it }
        loaded = true
    }

    fun save(next: QuotaAlertsConfigDto) {
        if (next.criticalPercent >= next.warnPercent) {
            statusMessage = store.t("quotaAlertInvalidThresholds")
            return
        }
        cfg = next
        saving = true
        scope.launch {
            runCatching { store.saveQuotaAlertsConfig(next) }
                .onSuccess {
                    cfg = it
                    statusMessage = store.t("quotaAlertSaved")
                }
                .onFailure {
                    statusMessage = it.message ?: store.t("quotaAlertInvalidThresholds")
                }
            saving = false
        }
    }

    if (!loaded) return

    SectionCard {
        Column(modifier = Modifier.fillMaxWidth().padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Text(text = store.t("quotaAlertTitle"), color = p.text, fontSize = PebbleFont.body)

            // Core 1: Master toggle
            Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.SpaceBetween) {
                Column(modifier = Modifier.weight(1f)) {
                    Text(text = store.t("quotaAlertEnabled"), color = p.text, fontSize = PebbleFont.body)
                    Text(text = store.t("quotaAlertEnabledHint"), color = p.mute, fontSize = PebbleFont.caption)
                }
                Spacer(Modifier.width(8.dp))
                Switch(
                    checked = cfg.enabled,
                    enabled = !saving,
                    onCheckedChange = { save(cfg.copy(enabled = it)) },
                )
            }

            CardDivider()

            // Core 2: Low quota warning / critical thresholds
            Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                OutlinedTextField(
                    modifier = Modifier.weight(1f),
                    value = cfg.warnPercent.toString(),
                    onValueChange = { raw ->
                        raw.toIntOrNull()?.coerceIn(1, 99)?.let { cfg = cfg.copy(warnPercent = it) }
                    },
                    label = { Text(store.t("quotaAlertWarnPct"), fontSize = PebbleFont.caption) },
                    singleLine = true,
                )
                OutlinedTextField(
                    modifier = Modifier.weight(1f),
                    value = cfg.criticalPercent.toString(),
                    onValueChange = { raw ->
                        raw.toIntOrNull()?.coerceIn(0, 98)?.let { cfg = cfg.copy(criticalPercent = it) }
                    },
                    label = { Text(store.t("quotaAlertCriticalPct"), fontSize = PebbleFont.caption) },
                    singleLine = true,
                )
            }

            CardDivider()

            // Core 3: Reset notification toggle
            Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.SpaceBetween) {
                Text(text = store.t("quotaAlertResetNotify"), color = p.text, fontSize = PebbleFont.body)
                Switch(
                    checked = cfg.resetNotify,
                    enabled = !saving,
                    onCheckedChange = { save(cfg.copy(resetNotify = it)) },
                )
            }

            Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                TextButton(onClick = { showAdvanced = true }) {
                    Text(store.t("quotaAlertAdvanced"))
                }
                OutlinedButton(enabled = !saving, onClick = { save(cfg) }) {
                    Text(store.t("save"))
                }
            }

            if (statusMessage.isNotEmpty()) {
                Text(text = statusMessage, color = p.mute, fontSize = PebbleFont.caption)
            }
        }
    }

    if (showAdvanced) {
        ModalBottomSheet(onDismissRequest = { showAdvanced = false }) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .imePadding()
                    .verticalScroll(rememberScrollState())
                    .padding(horizontal = 20.dp, vertical = 12.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                Text(text = store.t("quotaAlertAdvanced"), color = p.text, fontSize = PebbleFont.title)

                Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                    OutlinedTextField(
                        modifier = Modifier.weight(1f),
                        value = cfg.burnFastPercentPerHour.toString(),
                        onValueChange = { raw ->
                            raw.toIntOrNull()?.coerceIn(0, 100)?.let { cfg = cfg.copy(burnFastPercentPerHour = it) }
                        },
                        label = { Text(store.t("quotaAlertBurnFastRate"), fontSize = PebbleFont.caption) },
                        singleLine = true,
                    )
                    OutlinedTextField(
                        modifier = Modifier.weight(1f),
                        value = cfg.dailyCap.toString(),
                        onValueChange = { raw ->
                            raw.toIntOrNull()?.coerceIn(0, 100)?.let { cfg = cfg.copy(dailyCap = it) }
                        },
                        label = { Text(store.t("quotaAlertDailyCap"), fontSize = PebbleFont.caption) },
                        singleLine = true,
                    )
                }

                CardDivider()

                Text(text = store.t("pushCategoriesTitle"), color = p.text, fontSize = PebbleFont.body)
                Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.SpaceBetween) {
                    Text(store.t("pushCatBot"), color = p.text, fontSize = PebbleFont.body)
                    Switch(checked = pushCats.bot, onCheckedChange = { pushCats = pushCats.copy(bot = it) })
                }
                Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.SpaceBetween) {
                    Text(store.t("pushCatApprovals"), color = p.text, fontSize = PebbleFont.body)
                    Switch(checked = pushCats.approvalsAndTakeover, onCheckedChange = { pushCats = pushCats.copy(approvalsAndTakeover = it) })
                }
                Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.SpaceBetween) {
                    Text(store.t("pushCatProjectSync"), color = p.text, fontSize = PebbleFont.body)
                    Switch(checked = pushCats.projectSync, onCheckedChange = { pushCats = pushCats.copy(projectSync = it) })
                }
                Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.SpaceBetween) {
                    Text(store.t("pushCatQuota"), color = p.text, fontSize = PebbleFont.body)
                    Switch(checked = pushCats.quota, onCheckedChange = { pushCats = pushCats.copy(quota = it) })
                }
                Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.SpaceBetween) {
                    Text(store.t("pushCatSystem"), color = p.text, fontSize = PebbleFont.body)
                    Switch(checked = pushCats.systemAndMesh, onCheckedChange = { pushCats = pushCats.copy(systemAndMesh = it) })
                }

                CardDivider()

                Text(text = store.t("quotaAlertResetSoon"), color = p.text2, fontSize = PebbleFont.caption)
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    listOf(0 to store.t("quotaAlertResetSoonMinutesOff"), 15 to "15m", 30 to "30m", 60 to "60m").forEach { (mins, label) ->
                        FilterChip(
                            selected = cfg.resetSoonMinutes == mins,
                            onClick = { cfg = cfg.copy(resetSoonMinutes = mins) },
                            label = { Text(label) },
                        )
                    }
                }
                if (cfg.resetSoonMinutes > 0) {
                    Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.SpaceBetween) {
                        Text(store.t("quotaAlertResetSoonOnlyLow"), color = p.text, fontSize = PebbleFont.body)
                        Switch(
                            checked = cfg.resetSoonOnlyWhenLow,
                            onCheckedChange = { cfg = cfg.copy(resetSoonOnlyWhenLow = it) },
                        )
                    }
                }

                CardDivider()

                Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.SpaceBetween) {
                    Text(store.t("quotaAlertQuietHours"), color = p.text, fontSize = PebbleFont.body)
                    Switch(
                        checked = cfg.quietHoursEnabled,
                        onCheckedChange = { cfg = cfg.copy(quietHoursEnabled = it) },
                    )
                }
                if (cfg.quietHoursEnabled) {
                    Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                        OutlinedTextField(
                            modifier = Modifier.weight(1f),
                            value = cfg.quietHoursStart,
                            onValueChange = { cfg = cfg.copy(quietHoursStart = it) },
                            label = { Text(store.t("quotaAlertQuietStart"), fontSize = PebbleFont.caption) },
                            singleLine = true,
                        )
                        OutlinedTextField(
                            modifier = Modifier.weight(1f),
                            value = cfg.quietHoursEnd,
                            onValueChange = { cfg = cfg.copy(quietHoursEnd = it) },
                            label = { Text(store.t("quotaAlertQuietEnd"), fontSize = PebbleFont.caption) },
                            singleLine = true,
                        )
                    }
                    Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.SpaceBetween) {
                        Text(store.t("quotaAlertCriticalBypassDnd"), color = p.text, fontSize = PebbleFont.body)
                        Switch(
                            checked = cfg.criticalBypassDnd,
                            onCheckedChange = { cfg = cfg.copy(criticalBypassDnd = it) },
                        )
                    }
                }

                if (aliasTargets.isNotEmpty()) {
                    CardDivider()
                    Text(store.t("quotaAlertAccountAliases"), color = p.text, fontSize = PebbleFont.body)
                    Text(store.t("quotaAlertAccountAliasesHint"), color = p.mute, fontSize = PebbleFont.caption)
                    aliasTargets.forEach { target ->
                        OutlinedTextField(
                            modifier = Modifier.fillMaxWidth(),
                            value = cfg.accountAliases[target.key].orEmpty(),
                            onValueChange = { raw ->
                                val next = cfg.accountAliases.toMutableMap()
                                if (raw.isBlank()) next.remove(target.key) else next[target.key] = raw
                                cfg = cfg.copy(accountAliases = next)
                            },
                            label = { Text(target.label, fontSize = PebbleFont.caption) },
                            placeholder = { Text(store.t("quotaAlertAccountAliasesPlaceholder"), fontSize = PebbleFont.caption) },
                            singleLine = true,
                        )
                    }
                }

                CardDivider()

                Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                    OutlinedButton(onClick = {
                        scope.launch {
                            runCatching { store.sendTestQuotaAlert() }
                                .onSuccess { statusMessage = store.t("quotaAlertTestSent") }
                                .onFailure { statusMessage = store.t("quotaAlertTestFailed") }
                        }
                    }) {
                        Text(store.t("quotaAlertTestPush"))
                    }
                    Button(onClick = {
                        save(cfg)
                        scope.launch {
                            runCatching { store.savePushCategories(pushCats) }
                                .onSuccess { pushCats = it }
                        }
                        showAdvanced = false
                    }) {
                        Text(store.t("save"))
                    }
                }
                Spacer(Modifier.height(16.dp))
            }
        }
    }
}
