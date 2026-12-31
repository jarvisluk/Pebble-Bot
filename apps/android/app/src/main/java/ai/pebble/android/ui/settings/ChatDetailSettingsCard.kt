package ai.pebble.android.ui.settings

import android.widget.Toast
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Icon
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Slider
import androidx.compose.material3.SliderDefaults
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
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
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.UIModeConfig
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.PebbleSwitch
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionFooter
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.TagPill
import kotlinx.coroutines.launch
import kotlin.math.roundToInt

private val LOCAL_CHAT_DETAIL_LEVELS = listOf(
    Triple("minimal", "chatDetailMinimal", "chatDetailMinimalDesc"),
    Triple("compact", "chatDetailCompact", "chatDetailCompactDesc"),
    Triple("standard", "chatDetailStandard", "chatDetailStandardDesc"),
    Triple("detailed", "chatDetailDetailed", "chatDetailDetailedDesc"),
)

private val LOCAL_CHAT_DETAIL_FLAGS = listOf(
    Triple("tools", "chatDetailFlagTools", "chatDetailFlagToolsDesc"),
    Triple("thinking", "chatDetailFlagThinking", "chatDetailFlagThinkingDesc"),
    Triple("subagents", "chatDetailFlagSubagents", "chatDetailFlagSubagentsDesc"),
    Triple("usageMetrics", "chatDetailFlagUsageMetrics", "chatDetailFlagUsageMetricsDesc"),
    Triple("contextCache", "chatDetailFlagContextCache", "chatDetailFlagContextCacheDesc"),
    Triple("devChips", "chatDetailFlagDevChips", "chatDetailFlagDevChipsDesc"),
)

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun ChatDetailSettingsCard(store: PebbleStore) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val resolved = store.resolvedUIMode
    val cfg = store.settings?.uiMode
    val overridesMap = cfg?.nodeOverrides.orEmpty()
    val overrideCount = overridesMap.size
    val overrideNames = remember(overridesMap, store.nodes, store.clusterStatus) {
        overridesMap.keys.joinToString(", ") { hid ->
            store.nodes.firstOrNull { it.id == hid }?.name?.takeIf { it.isNotBlank() }
                ?: store.clusterStatus?.hosts.orEmpty().firstOrNull { it.hostId == hid }?.name?.takeIf { it.isNotBlank() }
                ?: hid
        }
    }
    var advancedExpanded by remember { mutableStateOf(false) }
    var showSyncConfirm by remember { mutableStateOf(false) }
    var syncing by remember { mutableStateOf(false) }
    val activeIdx = LOCAL_CHAT_DETAIL_LEVELS.indexOfFirst { it.first == resolved.chatDetail }.coerceAtLeast(0)
    var sliderPosition by remember { mutableFloatStateOf(activeIdx.toFloat()) }
    var isDraggingSlider by remember { mutableStateOf(false) }

    LaunchedEffect(activeIdx) {
        if (!isDraggingSlider) {
            sliderPosition = activeIdx.toFloat()
        }
    }
    val displayIdx = if (isDraggingSlider) {
        sliderPosition.roundToInt().coerceIn(0, LOCAL_CHAT_DETAIL_LEVELS.lastIndex)
    } else {
        activeIdx
    }
    val displayLevel = LOCAL_CHAT_DETAIL_LEVELS[displayIdx]

    fun applyLocalLevel(level: String) {
        store.setLocalChatDetail(level = level, flags = null)
        Toast.makeText(context, store.t("settingsSavedToast"), Toast.LENGTH_SHORT).show()
    }

    fun applyLocalFlag(flagKey: String, enabled: Boolean) {
        val nextFlags = resolved.chatFlags.toMutableMap().apply { put(flagKey, enabled) }
        store.setLocalChatDetail(level = resolved.chatDetail, flags = nextFlags)
        Toast.makeText(context, store.t("settingsSavedToast"), Toast.LENGTH_SHORT).show()
    }

    fun syncToAllDevices() {
        if (syncing) return
        syncing = true
        scope.launch {
            runCatching {
                store.saveUIMode(
                    UIModeConfig(
                        mode = cfg?.mode,
                        chatDetail = resolved.chatDetail,
                        chatFlags = if (resolved.chatCustom) resolved.chatFlags else emptyMap(),
                        nodeOverrides = emptyMap(),
                        explicitlyChosen = true,
                        legacyAutoDetected = false,
                    ),
                )
            }.onSuccess {
                Toast.makeText(context, store.t("chatDetailSyncAllDoneToast"), Toast.LENGTH_SHORT).show()
            }
            syncing = false
        }
    }

    if (showSyncConfirm) {
        AlertDialog(
            onDismissRequest = { showSyncConfirm = false },
            containerColor = p.card,
            title = { Text(store.t("uiModeSyncAllConfirmTitle"), color = p.text, fontSize = PebbleFont.title, fontWeight = FontWeight.Bold) },
            text = {
                Text(
                    store.t("uiModeSyncAllConfirmMsg", mapOf("count" to overrideCount, "nodes" to overrideNames)),
                    color = p.text2,
                    fontSize = PebbleFont.body,
                )
            },
            confirmButton = {
                TextButton(
                    onClick = {
                        showSyncConfirm = false
                        syncToAllDevices()
                    },
                ) {
                    Text(store.t("uiModeSyncAllConfirmBtn"), color = p.accent, fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold)
                }
            },
            dismissButton = {
                TextButton(onClick = { showSyncConfirm = false }) {
                    Text(store.t("cancel"), color = p.text2, fontSize = PebbleFont.body)
                }
            },
        )
    }

    SectionHeader(store.t("chatDetailSection"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.Top,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Text(store.t("chatDetailSection"), color = p.text, fontSize = PebbleFont.body)
                    Text(store.t("chatDetailSubtitle"), color = p.mute, fontSize = PebbleFont.caption)
                }
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    if (resolved.isLocalOverride) {
                        TagPill(text = store.t("chatDetailLocalOverriddenTag"), bg = p.s1, fg = p.text2)
                    }
                    if (resolved.chatCustom) {
                        TagPill(text = store.t("chatDetailCustomTag"), bg = p.sage, fg = p.sageInk)
                    }
                }
            }
            Slider(
                value = sliderPosition,
                onValueChange = { raw ->
                    isDraggingSlider = true
                    sliderPosition = raw
                },
                onValueChangeFinished = {
                    isDraggingSlider = false
                    val idx = sliderPosition.roundToInt().coerceIn(0, LOCAL_CHAT_DETAIL_LEVELS.lastIndex)
                    sliderPosition = idx.toFloat()
                    val key = LOCAL_CHAT_DETAIL_LEVELS[idx].first
                    if (key != resolved.chatDetail || resolved.chatCustom || !resolved.isLocalOverride) {
                        applyLocalLevel(key)
                    }
                },
                valueRange = 0f..LOCAL_CHAT_DETAIL_LEVELS.lastIndex.toFloat(),
                steps = LOCAL_CHAT_DETAIL_LEVELS.size - 2,
                enabled = !syncing,
                colors = SliderDefaults.colors(
                    thumbColor = p.accent,
                    activeTrackColor = p.accent,
                    inactiveTrackColor = p.s2,
                    activeTickColor = p.onAccent,
                    inactiveTickColor = p.mute,
                ),
            )
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.SpaceBetween,
            ) {
                LOCAL_CHAT_DETAIL_LEVELS.forEachIndexed { idx, (key, labelKey, _) ->
                    val active = idx == displayIdx
                    Text(
                        text = store.t(labelKey),
                        color = if (active) p.text else p.mute,
                        fontSize = PebbleFont.caption,
                        fontWeight = if (active) FontWeight.SemiBold else FontWeight.Normal,
                        modifier = Modifier
                            .clip(PebbleDimens.rowShape)
                            .clickable(enabled = !syncing) {
                                sliderPosition = idx.toFloat()
                                applyLocalLevel(key)
                            }
                            .padding(horizontal = 4.dp, vertical = 2.dp),
                    )
                }
            }
            Text(
                text = "${store.t(displayLevel.second)}: ${store.t(displayLevel.third)}",
                color = p.text2,
                fontSize = PebbleFont.caption,
                minLines = 2,
            )
            CardDivider()
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .heightIn(min = 48.dp)
                    .clip(PebbleDimens.rowShape)
                    .clickable { advancedExpanded = !advancedExpanded }
                    .padding(vertical = 4.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(
                    text = store.t("chatDetailAdvancedToggle"),
                    color = p.text,
                    fontSize = PebbleFont.body,
                    modifier = Modifier.weight(1f),
                )
                Text(
                    text = store.t(if (advancedExpanded) "uiModeHideCustom" else "uiModeShowCustom"),
                    color = p.accent,
                    fontSize = PebbleFont.secondary,
                    fontWeight = FontWeight.Medium,
                )
                Icon(
                    painter = painterResource(if (advancedExpanded) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore),
                    contentDescription = store.t(if (advancedExpanded) "uiModeHideCustom" else "uiModeShowCustom"),
                    tint = p.accent,
                    modifier = Modifier.size(18.dp),
                )
            }
            if (advancedExpanded) {
                Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    LOCAL_CHAT_DETAIL_FLAGS.forEachIndexed { idx, (flagKey, titleKey, descKey) ->
                        if (idx > 0) CardDivider()
                        val checked = resolved.chatFlag(flagKey)
                        Row(
                            modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(12.dp),
                        ) {
                            Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                Text(store.t(titleKey), color = p.text, fontSize = PebbleFont.body)
                                Text(store.t(descKey), color = p.mute, fontSize = PebbleFont.caption)
                            }
                            PebbleSwitch(
                                checked = checked,
                                enabled = !syncing,
                                onCheckedChange = { applyLocalFlag(flagKey, it) },
                            )
                        }
                    }
                }
            }
            if (store.isConnected) {
                CardDivider()
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Text(store.t("chatDetailSyncAllBtn"), color = p.text, fontSize = PebbleFont.body)
                        Text(store.t("uiModeSyncAllDesc"), color = p.mute, fontSize = PebbleFont.caption)
                    }
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        if (resolved.isLocalOverride) {
                            OutlinedButton(
                                enabled = !syncing,
                                onClick = {
                                    store.clearLocalChatDetail()
                                    Toast.makeText(context, store.t("chatDetailFollowGlobalToast"), Toast.LENGTH_SHORT).show()
                                },
                            ) {
                                Text(store.t("chatDetailFollowGlobalBtn"), fontSize = PebbleFont.secondary)
                            }
                        }
                        OutlinedButton(
                            enabled = !syncing,
                            onClick = {
                                if (overrideCount > 0) {
                                    showSyncConfirm = true
                                } else {
                                    syncToAllDevices()
                                }
                            },
                        ) {
                            Text(store.t("uiModeSyncAllBtn"), fontSize = PebbleFont.secondary)
                        }
                    }
                }
            }
        }
    }
    SectionFooter(store.t("chatDetailLocalScopeHint"))
}
