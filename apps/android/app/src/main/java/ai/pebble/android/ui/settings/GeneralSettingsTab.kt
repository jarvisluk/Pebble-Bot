package ai.pebble.android.ui.settings

import android.widget.Toast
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
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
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
import ai.pebble.android.data.COMMON_IANA_TIMEZONES
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.PushErrorInfo
import ai.pebble.android.data.PushStatusInfo
import ai.pebble.android.data.errText
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.PebbleSwitch
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionHeader
import kotlinx.coroutines.launch
import kotlinx.serialization.Serializable

@Serializable
data class PushCategoriesDto(
    val bot: Boolean = true,
    val approvalsAndTakeover: Boolean = true,
    val projectSync: Boolean = true,
    val quota: Boolean = true,
    val systemAndMesh: Boolean = true,
)

private suspend fun PebbleStore.loadPushCategories(): PushCategoriesDto =
    api.call("/api/push/categories")

private suspend fun PebbleStore.loadPushStatus(): PushStatusInfo =
    api.call("/api/push/status")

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

@Composable
fun GeneralSettingsTab(store: PebbleStore, router: ai.pebble.android.ui.nav.PebbleRouter? = null) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var pushCats by remember { mutableStateOf(PushCategoriesDto()) }
    var pushCatsLoaded by remember { mutableStateOf(false) }
    var pushCatsSaving by remember { mutableStateOf(false) }
    var pushStatus by remember { mutableStateOf<PushStatusInfo?>(null) }

    LaunchedEffect(store.isConnected) {
        if (!store.isConnected) {
            pushCatsLoaded = false
            pushStatus = null
            return@LaunchedEffect
        }
        runCatching { store.loadPushCategories() }
            .onSuccess {
                pushCats = it
                pushCatsLoaded = true
            }
            .onFailure {
                pushCatsLoaded = false
            }
        runCatching { store.loadPushStatus() }
            .onSuccess { pushStatus = it }
            .onFailure { pushStatus = null }
    }

    fun savePushCategories(next: PushCategoriesDto) {
        val prev = pushCats
        pushCats = next
        pushCatsSaving = true
        scope.launch {
            runCatching { store.savePushCategories(next) }
                .onSuccess { saved ->
                    pushCats = saved
                    Toast.makeText(context, store.t("pushCategoriesSaved"), Toast.LENGTH_SHORT).show()
                }
                .onFailure {
                    pushCats = prev
                    Toast.makeText(context, store.t("pushCategoriesSaveFailed"), Toast.LENGTH_SHORT).show()
                }
            pushCatsSaving = false
        }
    }

    SettingsScopeHint(store.t("scopeHintGlobal"))

    if (!store.isConnected) {
        SectionCard {
            Text(
                text = store.t("notConnectedHost"),
                color = p.mute,
                fontSize = PebbleFont.body,
                modifier = Modifier.padding(16.dp),
            )
        }
        return
    }

    SectionHeader(store.t("conversationSection"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            val runningMode = if (store.settings?.defaultRunningSendMode == "queue") "queue" else "steer"
            val sendModes = listOf("steer" to store.t("runningSendModeSteer"), "queue" to store.t("runningSendModeQueue"))
            Text(store.t("runningSendModeLabel"), color = p.text2, fontSize = PebbleFont.secondary)
            ai.pebble.android.ui.theme.PebbleSegmentedSelector(
                options = sendModes,
                selected = runningMode,
                onSelect = { key ->
                    if (runningMode != key) {
                        scope.launch { runCatching { store.setDefaultRunningSendMode(key) } }
                    }
                },
            )
            Text(
                text = store.t(if (runningMode == "queue") "runningSendModeQueueDesc" else "runningSendModeSteerDesc"),
                color = p.mute,
                fontSize = PebbleFont.caption,
            )
            CardDivider()
            val predictionsOn = store.settings?.composerPredictionsEnabled ?: true
            Row(
                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Text(store.t("composerPredictionsLabel"), color = p.text, fontSize = PebbleFont.body)
                    Text(store.t("composerPredictionsDesc"), color = p.mute, fontSize = PebbleFont.caption)
                }
                PebbleSwitch(
                    checked = predictionsOn,
                    onCheckedChange = { next ->
                        scope.launch { runCatching { store.setComposerPredictionsEnabled(next) } }
                    },
                )
            }
            if (predictionsOn && !ai.pebble.android.data.isBackgroundModelConfigured(store.settings?.backgroundModel)) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        text = store.t("composerPredictionBgModelMissing"),
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        modifier = Modifier.weight(1f),
                    )
                    if (router != null) {
                        OutlinedButton(onClick = {
                            router.modelsSubTab = ModelsSubTab.ROUTING
                            router.requestSelectSettingsTab(SettingsTab.MODELS)
                        }) {
                            Text(store.t("bgModelOpenModelsSettings"), fontSize = PebbleFont.secondary)
                        }
                    }
                }
            }
            if (store.bots.isNotEmpty()) {
                CardDivider()
                PrimaryBotInlineRows(store = store)
            }
            CardDivider()
            DefaultTimezoneInlineRows(store = store)
        }
    }

    if (pushCatsLoaded || pushStatus != null) {
        SectionHeader(store.t("pushCategoriesTitle"))
        SectionCard {
            Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                pushStatus?.let { st ->
                    PushStatusCallout(store = store, status = st)
                    if (pushCatsLoaded) CardDivider()
                }
                if (pushCatsLoaded) {
                    Text(
                        text = store.t("pushCategoriesHint"),
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                    )
                    val categoryRows = listOf(
                        Triple("pushCatBot", pushCats.bot) { v: Boolean -> pushCats.copy(bot = v) },
                        Triple("pushCatApprovals", pushCats.approvalsAndTakeover) { v: Boolean -> pushCats.copy(approvalsAndTakeover = v) },
                        Triple("pushCatProjectSync", pushCats.projectSync) { v: Boolean -> pushCats.copy(projectSync = v) },
                        Triple("pushCatQuota", pushCats.quota) { v: Boolean -> pushCats.copy(quota = v) },
                        Triple("pushCatSystem", pushCats.systemAndMesh) { v: Boolean -> pushCats.copy(systemAndMesh = v) },
                    )
                    categoryRows.forEachIndexed { idx, (labelKey, checked, updater) ->
                        if (idx > 0) CardDivider()
                        Row(
                            modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(12.dp),
                        ) {
                            Text(
                                text = store.t(labelKey),
                                color = p.text,
                                fontSize = PebbleFont.body,
                                modifier = Modifier.weight(1f),
                            )
                            PebbleSwitch(
                                checked = checked,
                                enabled = !pushCatsSaving,
                                onCheckedChange = { savePushCategories(updater(it)) },
                            )
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun PushStatusCallout(store: PebbleStore, status: PushStatusInfo) {
    val p = LocalPalette.current
    val err = status.lastPushError
    val hasErr = err != null && (!err.code.isNullOrBlank() || !err.message.isNullOrBlank())
    if (hasErr && err != null) {
        val code = err.code?.trim().orEmpty()
        val localizedTitle = if (code.isNotEmpty()) {
            val key = "pushErr_$code"
            val tr = store.t(key)
            if (tr.isNotEmpty() && tr != key) tr else err.message?.trim().orEmpty().ifEmpty { store.t("pushErr_push_delivery_failed") }
        } else {
            err.message?.trim().orEmpty().ifEmpty { store.t("pushErr_push_delivery_failed") }
        }
        val providerLabel = when (err.provider?.trim()?.lowercase()) {
            "apns" -> store.t("pushProviderApns")
            "relay" -> store.t("pushProviderRelay")
            else -> err.provider?.trim()?.uppercase().orEmpty()
        }
        val timeLabel = err.occurredAt?.trim().orEmpty().let { raw ->
            if (raw.length >= 16 && raw[10] == 'T') raw.substring(5, 16).replace('T', ' ') else raw
        }
        val metaLine = listOf(providerLabel, timeLabel).filter { it.isNotEmpty() }.joinToString(" · ")
        Surface(color = p.pink, shape = PebbleDimens.rowShape, modifier = Modifier.fillMaxWidth()) {
            Column(modifier = Modifier.padding(10.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    Icon(
                        painter = painterResource(PebbleIcons.Warning),
                        contentDescription = null,
                        tint = p.pinkInk,
                        modifier = Modifier.size(16.dp),
                    )
                    Text(
                        text = "${store.t("pushStatusErrorTitle")}: $localizedTitle",
                        color = p.pinkInk,
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.SemiBold,
                        modifier = Modifier.weight(1f),
                    )
                }
                if (metaLine.isNotEmpty()) {
                    Text(text = metaLine, color = p.pinkInk, fontSize = PebbleFont.caption)
                }
                val detail = err.message?.trim().orEmpty()
                if (detail.isNotEmpty() && detail != localizedTitle) {
                    Text(text = detail, color = p.pinkInk, fontSize = PebbleFont.caption)
                }
            }
        }
    } else {
        Text(
            text = if (status.configured) store.t("pushStatusHealthy") else store.t("pushStatusNotConfigured"),
            color = p.mute,
            fontSize = PebbleFont.caption,
        )
    }
}

@Composable
private fun DefaultTimezoneInlineRows(store: PebbleStore) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var menuOpen by remember { mutableStateOf(false) }
    val currentTz = store.settings?.defaultTimezone?.trim().orEmpty()
    val detectedTz = store.detectedTimezone.trim()
    val options = remember(currentTz, detectedTz) {
        val list = mutableListOf<String>()
        val seen = HashSet<String>()
        for (candidate in listOf(currentTz, detectedTz) + COMMON_IANA_TIMEZONES) {
            val s = candidate.trim()
            if (s.isNotEmpty() && seen.add(s)) list.add(s)
        }
        list
    }
    fun selectTimezone(nextTz: String) {
        if (nextTz == currentTz || store.timezoneSwitching) return
        scope.launch {
            runCatching { store.setDefaultTimezone(nextTz) }
                .onSuccess {
                    Toast.makeText(context, store.t("defaultTimezoneSaved"), Toast.LENGTH_SHORT).show()
                }
                .onFailure { err ->
                    Toast.makeText(context, errText(err, store.t("defaultTimezoneSaveFailed")), Toast.LENGTH_SHORT).show()
                }
        }
    }
    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Text(store.t("defaultTimezoneLabel"), color = p.text2, fontSize = PebbleFont.secondary)
        Box(modifier = Modifier.fillMaxWidth()) {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .heightIn(min = 48.dp)
                    .clip(PebbleDimens.rowShape)
                    .clickable(enabled = !store.timezoneSwitching) { menuOpen = true }
                    .padding(vertical = 8.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(
                    text = currentTz.ifEmpty { store.t("defaultTimezoneFollowNode") },
                    color = p.text,
                    fontSize = PebbleFont.body,
                    fontFamily = if (currentTz.isNotEmpty()) MonoFont else null,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f),
                )
                Icon(
                    painter = painterResource(PebbleIcons.ArrowDropDown),
                    contentDescription = store.t("defaultTimezoneLabel"),
                    tint = p.mute,
                    modifier = Modifier.size(20.dp),
                )
            }
            DropdownMenu(
                expanded = menuOpen,
                onDismissRequest = { menuOpen = false },
                containerColor = p.card,
            ) {
                DropdownMenuItem(
                    text = { Text(store.t("defaultTimezoneFollowNode"), color = p.text, fontSize = PebbleFont.body) },
                    onClick = { menuOpen = false; selectTimezone("") },
                )
                options.forEach { tz ->
                    DropdownMenuItem(
                        text = { Text(tz, color = p.text, fontSize = PebbleFont.body, fontFamily = MonoFont) },
                        onClick = { menuOpen = false; selectTimezone(tz) },
                    )
                }
            }
        }
        Text(
            text = store.t("defaultTimezoneDesc"),
            color = p.mute,
            fontSize = PebbleFont.caption,
        )
        if (detectedTz.isNotEmpty() && detectedTz != currentTz) {
            OutlinedButton(
                onClick = { selectTimezone(detectedTz) },
                enabled = !store.timezoneSwitching,
            ) {
                Text(
                    text = store.t("defaultTimezoneUseDevice", mapOf("tz" to detectedTz)),
                    color = p.text,
                    fontSize = PebbleFont.secondary,
                )
            }
        }
    }
}
