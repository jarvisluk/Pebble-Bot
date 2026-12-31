package ai.pebble.android.ui.settings

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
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
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.ContextReceipt
import ai.pebble.android.data.DEFAULT_AUTO_COMPACT_THRESHOLD_PCT
import ai.pebble.android.data.DEFAULT_CONTEXT_WINDOW_TOKENS
import ai.pebble.android.data.MAX_AUTO_COMPACT_THRESHOLD_PCT
import ai.pebble.android.data.MAX_CONTEXT_WINDOW_TOKENS
import ai.pebble.android.data.MIN_AUTO_COMPACT_THRESHOLD_PCT
import ai.pebble.android.data.MIN_CONTEXT_WINDOW_TOKENS
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.errText
import ai.pebble.android.data.formatCompactTokens
import ai.pebble.android.ui.nav.PebbleRouter
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.ConfirmItem
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.PebbleSwitch
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.TagPill
import ai.pebble.android.ui.theme.pebbleFieldColors
import ai.pebble.android.ui.theme.scaledIconDp
import kotlinx.coroutines.launch

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun ContextPolicySection(
    store: PebbleStore,
    router: PebbleRouter,
    saving: Boolean,
    onSavingChange: (Boolean) -> Unit,
    onError: (String) -> Unit,
    onSaved: (String) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val harnesses = settingsHarnessList(store)
    val showDev = store.resolvedUIMode.showDeveloperSettings

    fun currentBaseAutoRotate(): Boolean = store.settings?.sessionContext?.autoRotate ?: false
    fun currentBaseShowContextStats(): Boolean = store.settings?.sessionContext?.showContextStats == true
    fun currentBaseRecentMessages(): Int = (store.settings?.sessionContext?.recentMessages ?: 16).coerceIn(0, 100)
    fun currentBaseMinRotateTokens(): Int = (store.settings?.sessionContext?.minRotateTokens ?: 24000).coerceAtLeast(0)
    fun currentBaseSeedMaxChars(): Int = (store.settings?.sessionContext?.seedMaxChars ?: 28000).coerceAtLeast(0)
    fun currentBaseFallbackTtlSec(): Int = (store.settings?.sessionContext?.fallbackTtlSec ?: 300).coerceAtLeast(0)
    fun currentBaseContextWindowTokens(): Int = store.settings?.sessionContext?.contextWindowTokens?.takeIf { it > 0 } ?: 0
    fun currentBaseContextWindowTokensText(): String = currentBaseContextWindowTokens().takeIf { it > 0 }?.toString() ?: ""
    fun currentBaseAutoCompactThresholdPct(): Int = store.settings?.sessionContext?.autoCompactThresholdPct
        ?.takeIf { it > 0 }
        ?.coerceIn(MIN_AUTO_COMPACT_THRESHOLD_PCT, MAX_AUTO_COMPACT_THRESHOLD_PCT) ?: DEFAULT_AUTO_COMPACT_THRESHOLD_PCT

    var autoRotate by remember { mutableStateOf(currentBaseAutoRotate()) }
    var showContextStats by remember { mutableStateOf(currentBaseShowContextStats()) }
    var recentMessagesText by remember { mutableStateOf(currentBaseRecentMessages().toString()) }
    var minRotateTokensText by remember { mutableStateOf(currentBaseMinRotateTokens().toString()) }
    var seedMaxCharsText by remember { mutableStateOf(currentBaseSeedMaxChars().toString()) }
    var fallbackTtlSecText by remember { mutableStateOf(currentBaseFallbackTtlSec().toString()) }
    var contextWindowTokensText by remember { mutableStateOf(currentBaseContextWindowTokensText()) }
    var autoCompactThresholdPctText by remember { mutableStateOf(currentBaseAutoCompactThresholdPct().toString()) }
    var formTouched by remember { mutableStateOf(false) }
    var clearingOverrides by remember { mutableStateOf(false) }
    var advancedExpanded by remember { mutableStateOf(false) }

    val harnessAutoRotateOverrides = remember(store.settings?.sessionContext?.harnessAutoRotate, harnesses) {
        val map = store.settings?.sessionContext?.harnessAutoRotate.orEmpty()
        if (map.isEmpty()) {
            emptyList()
        } else {
            val labels = harnesses.associate { it.id to it.title }
            map.entries
                .filter { it.key.trim().isNotEmpty() }
                .sortedBy { it.key }
                .map { (id, enabled) -> Triple(id.trim(), labels[id.trim()] ?: id.trim(), enabled) }
        }
    }

    fun clearHarnessAutoRotateOverride(harnessId: String?) {
        if (clearingOverrides || saving) return
        clearingOverrides = true
        onError("")
        onSaved("")
        val remaining = if (harnessId == null) {
            emptyMap()
        } else {
            harnessAutoRotateOverrides.filter { it.first != harnessId }.associate { it.first to it.third }
        }
        scope.launch {
            try {
                store.saveSessionContextPatch(mapOf("harnessAutoRotate" to emptyMap<String, Boolean>()))
                if (remaining.isNotEmpty()) {
                    store.saveSessionContextPatch(mapOf("harnessAutoRotate" to remaining))
                }
                onSaved(store.t("settingsSaved"))
            } catch (e: Throwable) {
                onError(errText(e, store.t("saveFailed")))
            } finally {
                clearingOverrides = false
            }
        }
    }

    fun sync() {
        if (store.settings == null) return
        if (!formTouched) {
            autoRotate = currentBaseAutoRotate()
            showContextStats = currentBaseShowContextStats()
            recentMessagesText = currentBaseRecentMessages().toString()
            minRotateTokensText = currentBaseMinRotateTokens().toString()
            seedMaxCharsText = currentBaseSeedMaxChars().toString()
            fallbackTtlSecText = currentBaseFallbackTtlSec().toString()
            contextWindowTokensText = currentBaseContextWindowTokensText()
            autoCompactThresholdPctText = currentBaseAutoCompactThresholdPct().toString()
        }
    }

    val dirty = run {
        if (store.settings == null || !formTouched) return@run false
        autoRotate != currentBaseAutoRotate() ||
            showContextStats != currentBaseShowContextStats() ||
            recentMessagesText.trim() != currentBaseRecentMessages().toString() ||
            minRotateTokensText.trim() != currentBaseMinRotateTokens().toString() ||
            seedMaxCharsText.trim() != currentBaseSeedMaxChars().toString() ||
            fallbackTtlSecText.trim() != currentBaseFallbackTtlSec().toString() ||
            contextWindowTokensText.trim() != currentBaseContextWindowTokensText() ||
            autoCompactThresholdPctText.trim() != currentBaseAutoCompactThresholdPct().toString()
    }

    suspend fun saveAll(): Boolean {
        onError("")
        onSaved("")
        val baseRecent = currentBaseRecentMessages()
        val baseMinTok = currentBaseMinRotateTokens()
        val baseSeedMax = currentBaseSeedMaxChars()
        val baseFallbackTtl = currentBaseFallbackTtlSec()
        val baseWindow = currentBaseContextWindowTokens()
        val baseWindowText = currentBaseContextWindowTokensText()
        val baseThreshold = currentBaseAutoCompactThresholdPct()
        val patch = mutableMapOf<String, Any?>()

        if (autoRotate != currentBaseAutoRotate()) patch["autoRotate"] = autoRotate
        if (showContextStats != currentBaseShowContextStats()) patch["showContextStats"] = showContextStats

        val rmRaw = recentMessagesText.trim()
        if (rmRaw != baseRecent.toString()) {
            val parsedRecent = rmRaw.ifEmpty { baseRecent.toString() }.toIntOrNull()
            if (parsedRecent == null || parsedRecent < 0) {
                onError(store.t("sessionCtxInvalidNumber"))
                return false
            }
            val clamped = parsedRecent.coerceIn(0, 100)
            if (clamped != baseRecent) patch["recentMessages"] = clamped
        }
        val mtRaw = minRotateTokensText.trim()
        if (mtRaw != baseMinTok.toString()) {
            val parsedMinTok = mtRaw.ifEmpty { baseMinTok.toString() }.toIntOrNull()
            if (parsedMinTok == null || parsedMinTok < 0) {
                onError(store.t("sessionCtxInvalidNumber"))
                return false
            }
            if (parsedMinTok != baseMinTok) patch["minRotateTokens"] = parsedMinTok
        }
        val smRaw = seedMaxCharsText.trim()
        if (smRaw != baseSeedMax.toString()) {
            val parsedSeedMax = smRaw.ifEmpty { baseSeedMax.toString() }.toIntOrNull()
            if (parsedSeedMax == null || parsedSeedMax < 0) {
                onError(store.t("sessionCtxInvalidNumber"))
                return false
            }
            if (parsedSeedMax != baseSeedMax) patch["seedMaxChars"] = parsedSeedMax
        }
        val ttlRaw = fallbackTtlSecText.trim()
        if (ttlRaw != baseFallbackTtl.toString()) {
            val parsedFallbackTtl = ttlRaw.ifEmpty { baseFallbackTtl.toString() }.toIntOrNull()
            if (parsedFallbackTtl == null || parsedFallbackTtl < 0) {
                onError(store.t("sessionCtxInvalidNumber"))
                return false
            }
            if (parsedFallbackTtl != baseFallbackTtl) patch["fallbackTtlSec"] = parsedFallbackTtl
        }
        val cwRaw = contextWindowTokensText.trim()
        if (cwRaw != baseWindowText) {
            val parsedWindow = if (cwRaw.isEmpty()) {
                0
            } else {
                val v = cwRaw.toIntOrNull()
                if (v == null || v !in MIN_CONTEXT_WINDOW_TOKENS..MAX_CONTEXT_WINDOW_TOKENS) {
                    onError(store.t("ctxWindowInvalid"))
                    return false
                }
                v
            }
            if (parsedWindow != baseWindow) patch["contextWindowTokens"] = parsedWindow
        }
        val pctRaw = autoCompactThresholdPctText.trim()
        if (pctRaw != baseThreshold.toString()) {
            val parsedThreshold = pctRaw.ifEmpty { DEFAULT_AUTO_COMPACT_THRESHOLD_PCT.toString() }.toIntOrNull()
            if (parsedThreshold == null || parsedThreshold !in MIN_AUTO_COMPACT_THRESHOLD_PCT..MAX_AUTO_COMPACT_THRESHOLD_PCT) {
                onError(store.t("ctxAutoCompactThresholdInvalid"))
                return false
            }
            if (parsedThreshold != baseThreshold) patch["autoCompactThresholdPct"] = parsedThreshold
        }

        onSavingChange(true)
        return try {
            if (patch.isNotEmpty()) {
                store.saveSessionContextPatch(patch)
            }
            formTouched = false
            sync()
            router.updateSettingsDirty(SettingsTab.MEMORY, false)
            onSaved(store.t("settingsSaved"))
            true
        } catch (e: Throwable) {
            onError(errText(e, store.t("saveFailed")))
            false
        } finally {
            onSavingChange(false)
        }
    }

    LaunchedEffect(dirty) { router.updateSettingsDirty(SettingsTab.MEMORY, dirty) }
    LaunchedEffect(store.settings) { sync() }
    LaunchedEffect(store.isConnected) {
        if (store.isConnected) {
            runCatching { store.loadSettings() }
            sync()
        }
    }
    DisposableEffect(Unit) {
        router.registerSettingsHandlers(
            tab = SettingsTab.MEMORY,
            dirty = dirty,
            save = { saveAll() },
            discard = {
                formTouched = false
                sync()
            },
        )
        onDispose { router.clearSettingsHandlers(SettingsTab.MEMORY) }
    }

    SectionHeader(store.t("ctxAutoCompactSectionTitle"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Text(text = store.t("ctxWindowLabel"), color = p.text2, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium)
                OutlinedTextField(
                    value = contextWindowTokensText,
                    onValueChange = { next ->
                        val filtered = next.filter { it.isDigit() }.take(7)
                        if (filtered != contextWindowTokensText) {
                            contextWindowTokensText = filtered
                            formTouched = true
                            onSaved("")
                        }
                    },
                    enabled = !saving,
                    placeholder = { Text(DEFAULT_CONTEXT_WINDOW_TOKENS.toString(), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                    singleLine = true,
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                    textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                    shape = PebbleDimens.rowShape,
                    colors = pebbleFieldColors(),
                    modifier = Modifier.fillMaxWidth(),
                )
                Text(text = store.t("ctxWindowHint"), color = p.mute, fontSize = PebbleFont.caption)
            }
            CardDivider()
            val cwPreviewRaw = contextWindowTokensText.trim()
            val previewWindow = if (cwPreviewRaw.isEmpty()) {
                DEFAULT_CONTEXT_WINDOW_TOKENS
            } else {
                cwPreviewRaw.toIntOrNull()
                    ?.takeIf { it in MIN_CONTEXT_WINDOW_TOKENS..MAX_CONTEXT_WINDOW_TOKENS }
                    ?: currentBaseContextWindowTokens().takeIf { it > 0 }
                    ?: DEFAULT_CONTEXT_WINDOW_TOKENS
            }
            val previewPct = autoCompactThresholdPctText.trim().toIntOrNull()
                ?.takeIf { it in MIN_AUTO_COMPACT_THRESHOLD_PCT..MAX_AUTO_COMPACT_THRESHOLD_PCT }
                ?: currentBaseAutoCompactThresholdPct()
            val previewTokens = (previewWindow.toLong() * previewPct.toLong() / 100L).toInt()
            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Text(text = store.t("ctxAutoCompactThresholdLabel"), color = p.text2, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium)
                OutlinedTextField(
                    value = autoCompactThresholdPctText,
                    onValueChange = { next ->
                        val filtered = next.filter { it.isDigit() }.take(2)
                        if (filtered != autoCompactThresholdPctText) {
                            autoCompactThresholdPctText = filtered
                            formTouched = true
                            onSaved("")
                        }
                    },
                    enabled = !saving,
                    placeholder = { Text(DEFAULT_AUTO_COMPACT_THRESHOLD_PCT.toString(), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                    singleLine = true,
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                    textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                    shape = PebbleDimens.rowShape,
                    colors = pebbleFieldColors(),
                    modifier = Modifier.fillMaxWidth(),
                )
                Text(text = store.t("ctxAutoCompactThresholdHint", mapOf("tokens" to formatCompactTokens(previewTokens))), color = p.mute, fontSize = PebbleFont.caption)
                Text(text = store.t("ctxAutoCompactHint"), color = p.mute, fontSize = PebbleFont.caption)
            }
        }
    }

    SectionHeader(store.t("sessionCtxTitle"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(text = store.t("sessionCtxAutoRotate"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                    PebbleSwitch(
                        checked = autoRotate,
                        enabled = !saving,
                        onCheckedChange = { next ->
                            if (next != autoRotate) {
                                autoRotate = next
                                formTouched = true
                                onSaved("")
                            }
                        },
                    )
                }
                Text(text = store.t("sessionCtxAutoRotateDesc"), color = p.mute, fontSize = PebbleFont.caption)
            }
            if (harnessAutoRotateOverrides.isNotEmpty()) {
                Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                        Text(text = store.t("harnessAutoRotateOverridesLabel"), color = p.mute, fontSize = PebbleFont.caption, modifier = Modifier.weight(1f))
                        if (harnessAutoRotateOverrides.size > 1) {
                            TextButton(
                                onClick = { clearHarnessAutoRotateOverride(null) },
                                enabled = !saving && !clearingOverrides,
                                contentPadding = PaddingValues(horizontal = 6.dp, vertical = 2.dp),
                            ) {
                                Text(text = store.t("harnessAutoRotateClearAll"), fontSize = PebbleFont.caption)
                            }
                        }
                    }
                    harnessAutoRotateOverrides.forEach { (id, label, enabled) ->
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Text(
                                text = "$label: ${store.t(if (enabled) "harnessAutoRotateOverrideOn" else "harnessAutoRotateOverrideOff")}",
                                color = p.text2,
                                fontSize = PebbleFont.caption,
                                modifier = Modifier.weight(1f),
                            )
                            TextButton(
                                onClick = { clearHarnessAutoRotateOverride(id) },
                                enabled = !saving && !clearingOverrides,
                                contentPadding = PaddingValues(horizontal = 6.dp, vertical = 2.dp),
                            ) {
                                Text(text = store.t("harnessAutoRotateClearOverride"), fontSize = PebbleFont.caption)
                            }
                        }
                    }
                }
            }
            CardDivider()
            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(text = store.t("sessionCtxShowStats"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                    PebbleSwitch(
                        checked = showContextStats,
                        enabled = !saving,
                        onCheckedChange = { next ->
                            if (next != showContextStats) {
                                showContextStats = next
                                formTouched = true
                                onSaved("")
                            }
                        },
                    )
                }
                Text(text = store.t("sessionCtxShowStatsDesc"), color = p.mute, fontSize = PebbleFont.caption)
            }
            if (showDev) {
                CardDivider()
                TextButton(
                    onClick = { advancedExpanded = !advancedExpanded },
                    colors = ButtonDefaults.textButtonColors(contentColor = p.text2),
                    contentPadding = PaddingValues(horizontal = 4.dp, vertical = 6.dp),
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Text(
                        text = store.t("ctxAdvancedSettings"),
                        color = p.text2,
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.Medium,
                        modifier = Modifier.weight(1f),
                    )
                    Icon(
                        painter = painterResource(if (advancedExpanded) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore),
                        contentDescription = null,
                        tint = p.mute,
                        modifier = Modifier.size(scaledIconDp(18.dp)),
                    )
                }
                AnimatedVisibility(visible = advancedExpanded) {
                    Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                        Text(text = store.t("ctxAdvancedSettingsDesc"), color = p.mute, fontSize = PebbleFont.caption)
                        Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                            Text(text = store.t("sessionCtxRecentMessages"), color = p.text2, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium)
                            OutlinedTextField(
                                value = recentMessagesText,
                                onValueChange = { next ->
                                    val filtered = next.filter { it.isDigit() }.take(3)
                                    if (filtered != recentMessagesText) {
                                        recentMessagesText = filtered
                                        formTouched = true
                                        onSaved("")
                                    }
                                },
                                enabled = !saving,
                                placeholder = { Text("16", fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                                singleLine = true,
                                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                                textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                                shape = PebbleDimens.rowShape,
                                colors = pebbleFieldColors(),
                                modifier = Modifier.fillMaxWidth(),
                            )
                            Text(text = store.t("sessionCtxRecentMessagesHint"), color = p.mute, fontSize = PebbleFont.caption)
                        }
                        Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                            Text(text = store.t("sessionCtxMinRotateTokens"), color = p.text2, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium)
                            OutlinedTextField(
                                value = minRotateTokensText,
                                onValueChange = { next ->
                                    val filtered = next.filter { it.isDigit() }.take(7)
                                    if (filtered != minRotateTokensText) {
                                        minRotateTokensText = filtered
                                        formTouched = true
                                        onSaved("")
                                    }
                                },
                                enabled = !saving,
                                placeholder = { Text("24000", fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                                singleLine = true,
                                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                                textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                                shape = PebbleDimens.rowShape,
                                colors = pebbleFieldColors(),
                                modifier = Modifier.fillMaxWidth(),
                            )
                            Text(text = store.t("sessionCtxMinRotateTokensHint"), color = p.mute, fontSize = PebbleFont.caption)
                        }
                        Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                            Text(text = store.t("sessionSeedMaxChars"), color = p.text2, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium)
                            OutlinedTextField(
                                value = seedMaxCharsText,
                                onValueChange = { next ->
                                    val filtered = next.filter { it.isDigit() }.take(7)
                                    if (filtered != seedMaxCharsText) {
                                        seedMaxCharsText = filtered
                                        formTouched = true
                                        onSaved("")
                                    }
                                },
                                enabled = !saving,
                                placeholder = { Text("28000", fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                                singleLine = true,
                                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                                textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                                shape = PebbleDimens.rowShape,
                                colors = pebbleFieldColors(),
                                modifier = Modifier.fillMaxWidth(),
                            )
                        }
                        Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                            Text(text = store.t("sessionCtxFallbackTtl"), color = p.text2, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium)
                            OutlinedTextField(
                                value = fallbackTtlSecText,
                                onValueChange = { next ->
                                    val filtered = next.filter { it.isDigit() }.take(6)
                                    if (filtered != fallbackTtlSecText) {
                                        fallbackTtlSecText = filtered
                                        formTouched = true
                                        onSaved("")
                                    }
                                },
                                enabled = !saving,
                                placeholder = { Text("300", fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                                singleLine = true,
                                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                                textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                                shape = PebbleDimens.rowShape,
                                colors = pebbleFieldColors(),
                                modifier = Modifier.fillMaxWidth(),
                            )
                            Text(text = store.t("sessionCtxFallbackTtlHint"), color = p.mute, fontSize = PebbleFont.caption)
                        }
                    }
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun ContextDiagnosticsSection(
    store: PebbleStore,
    onError: (String) -> Unit,
    onSaved: (String) -> Unit,
    onConfirm: (ConfirmItem) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val harnesses = settingsHarnessList(store)
    val installedHarnesses = installedHarnessList(store)
    val primaryHarness = installedHarnesses.firstOrNull()?.id.orEmpty()
    val defaultHarness = store.settings?.defaultHarness?.takeIf { it.isNotEmpty() } ?: primaryHarness
    var loadingModelsFor by remember { mutableStateOf(setOf<String>()) }

    fun loadCands(harnessId: String, force: Boolean = false) {
        if (harnessId.isEmpty()) return
        if (!force && !store.models[harnessId].isNullOrEmpty()) return
        if (!force && harnessId in loadingModelsFor) return
        loadingModelsFor = loadingModelsFor + harnessId
        scope.launch {
            try {
                store.loadModels(harnessId, force = force)
            } catch (e: Throwable) {
                if (force) onError(errText(e, store.t("loadModelsFailed")))
            } finally {
                loadingModelsFor = loadingModelsFor - harnessId
            }
        }
    }

    LaunchedEffect(store.isConnected, installedHarnesses.map { it.id }) {
        if (store.isConnected) {
            installedHarnesses.forEach { loadCands(it.id) }
        }
    }

    CacheWindowsCard(
        store = store,
        harnesses = harnesses,
        installedHarnesses = installedHarnesses,
        defaultHarness = defaultHarness,
        loadingModelsFor = loadingModelsFor,
        onLoadCandidates = { h, force -> loadCands(h, force = force) },
        onError = onError,
        onSaved = onSaved,
        onConfirm = onConfirm,
    )

    // Context Receipt Inspector
    var selectedBotId by remember(store.bots) { mutableStateOf(store.bots.firstOrNull()?.id.orEmpty()) }
    var botMenuOpen by remember { mutableStateOf(false) }
    var receipts by remember { mutableStateOf<List<ContextReceipt>>(emptyList()) }
    var receiptsLoading by remember { mutableStateOf(false) }
    var expandedReceiptId by remember { mutableStateOf<Long?>(null) }

    suspend fun loadReceipts(botId: String) {
        if (!store.isConnected || botId.isBlank()) {
            receipts = emptyList()
            return
        }
        receiptsLoading = true
        try {
            receipts = store.loadContextReceipts(botId, limit = 20).receipts
        } catch (_: Throwable) {
            receipts = emptyList()
        } finally {
            receiptsLoading = false
        }
    }

    LaunchedEffect(store.isConnected, selectedBotId) {
        if (selectedBotId.isNotBlank()) {
            loadReceipts(selectedBotId)
        }
    }

    SectionHeader(
        title = store.t("ctxReceiptsTitle"),
        trailing = {
            IconButton(
                onClick = { scope.launch { loadReceipts(selectedBotId) } },
                enabled = !receiptsLoading && selectedBotId.isNotBlank(),
            ) {
                Icon(
                    painter = painterResource(PebbleIcons.Refresh),
                    contentDescription = store.t("refresh"),
                    tint = p.accent,
                    modifier = Modifier.size(18.dp),
                )
            }
        },
    )
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            if (store.bots.isEmpty()) {
                Text(store.t("ctxReceiptsEmpty"), color = p.mute, fontSize = PebbleFont.secondary)
            } else {
                val activeBotName = store.bots.firstOrNull { it.id == selectedBotId }?.displayName ?: selectedBotId
                Box(modifier = Modifier.fillMaxWidth()) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .heightIn(min = 48.dp)
                            .clip(PebbleDimens.rowShape)
                            .clickable { botMenuOpen = true }
                            .padding(vertical = 6.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Text(store.t("ctxReceiptsSelectBot"), color = p.text2, fontSize = PebbleFont.secondary, modifier = Modifier.weight(1f))
                        Text(activeBotName, color = p.text, fontSize = PebbleFont.body, fontWeight = FontWeight.Medium, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute)
                    }
                    DropdownMenu(expanded = botMenuOpen, onDismissRequest = { botMenuOpen = false }, containerColor = p.card) {
                        store.bots.forEach { b ->
                            DropdownMenuItem(
                                text = { Text(b.displayName, color = if (b.id == selectedBotId) p.accent else p.text, fontSize = PebbleFont.body) },
                                onClick = {
                                    botMenuOpen = false
                                    selectedBotId = b.id
                                },
                            )
                        }
                    }
                }
                CardDivider()
                when {
                    receiptsLoading && receipts.isEmpty() -> {
                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            CircularProgressIndicator(modifier = Modifier.size(16.dp), strokeWidth = 2.dp, color = p.accent)
                            Text(store.t("loading"), color = p.mute, fontSize = PebbleFont.secondary)
                        }
                    }
                    receipts.isEmpty() -> {
                        Text(store.t("ctxReceiptsEmpty"), color = p.mute, fontSize = PebbleFont.secondary)
                    }
                    else -> {
                        receipts.forEachIndexed { idx, rec ->
                            if (idx > 0) CardDivider()
                            val expanded = expandedReceiptId == rec.id
                            Column(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .clip(PebbleDimens.rowShape)
                                    .clickable { expandedReceiptId = if (expanded) null else rec.id }
                                    .padding(vertical = 6.dp),
                                verticalArrangement = Arrangement.spacedBy(4.dp),
                            ) {
                                FlowRow(
                                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                                    verticalArrangement = Arrangement.spacedBy(4.dp),
                                ) {
                                    TagPill(text = "#${rec.turn}", bg = p.s2, fg = p.text)
                                    if (rec.harness.isNotBlank()) {
                                        TagPill(text = rec.harness, bg = p.s1, fg = p.text2)
                                    }
                                    val isWarm = rec.warmCacheHit > 0
                                    TagPill(
                                        text = if (isWarm) store.t("ctxRotWarmHit") else (rec.coldReason?.takeIf { it.isNotBlank() } ?: store.t("ctxRotWarmLate")),
                                        bg = if (isWarm) p.sage else p.s1,
                                        fg = if (isWarm) p.sageInk else p.text2,
                                    )
                                }
                                val meta = listOfNotNull(
                                    rec.prefixHash?.takeIf { it.isNotBlank() }?.take(12),
                                    formatCheckedAt(rec.createdAt).takeIf { it.isNotBlank() },
                                ).joinToString(" · ")
                                if (meta.isNotEmpty()) {
                                    Text(meta, color = p.mute, fontSize = PebbleFont.caption, fontFamily = MonoFont)
                                }
                                if (expanded && rec.receiptJson.isNotBlank()) {
                                    Text(
                                        text = rec.receiptJson.take(1600),
                                        color = p.text2,
                                        fontSize = PebbleFont.caption,
                                        fontFamily = MonoFont,
                                        modifier = Modifier
                                            .fillMaxWidth()
                                            .clip(PebbleDimens.rowShape)
                                            .background(p.s1)
                                            .padding(8.dp),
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
