package ai.pebble.android.ui.settings

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilterChip
import androidx.compose.material3.FilterChipDefaults
import androidx.compose.material3.Icon
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Text
import androidx.compose.ui.text.style.TextOverflow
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
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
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
import ai.pebble.android.ui.theme.pebbleFieldColors
import kotlinx.coroutines.launch
import java.util.Locale

@OptIn(ExperimentalLayoutApi::class, ExperimentalMaterial3Api::class)
@Composable
fun ContextSettingsTab(
    store: PebbleStore,
    router: PebbleRouter,
    saving: Boolean,
    onSavingChange: (Boolean) -> Unit,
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

    fun currentBaseAutoRotate(): Boolean = store.settings?.sessionContext?.autoRotate ?: false
    fun currentBaseWarmBloatRotate(): Boolean = store.settings?.sessionContext?.warmBloatRotate == true
    fun currentBaseShowContextStats(): Boolean = store.settings?.sessionContext?.showContextStats == true
    fun currentBaseRecentMessages(): Int = (store.settings?.sessionContext?.recentMessages ?: 16).coerceIn(0, 100)
    fun currentBaseMinRotateTokens(): Int = (store.settings?.sessionContext?.minRotateTokens ?: 24000).coerceAtLeast(0)
    fun currentBaseSeedMaxChars(): Int = (store.settings?.sessionContext?.seedMaxChars ?: 28000).coerceAtLeast(0)
    fun currentBaseFallbackTtlSec(): Int = (store.settings?.sessionContext?.fallbackTtlSec ?: 300).coerceAtLeast(0)
    fun currentBaseContextWindowTokens(): Int =
        store.settings?.sessionContext?.contextWindowTokens?.takeIf { it > 0 } ?: 0
    fun currentBaseContextWindowTokensText(): String =
        currentBaseContextWindowTokens().takeIf { it > 0 }?.toString() ?: ""
    fun currentBaseAutoCompact(): Boolean = store.settings?.sessionContext?.autoCompact == true
    fun currentBaseAutoCompactThresholdPct(): Int =
        store.settings?.sessionContext?.autoCompactThresholdPct
            ?.takeIf { it > 0 }
            ?.coerceIn(MIN_AUTO_COMPACT_THRESHOLD_PCT, MAX_AUTO_COMPACT_THRESHOLD_PCT)
            ?: DEFAULT_AUTO_COMPACT_THRESHOLD_PCT
    fun currentBaseAutoCompactHarnesses(): List<String> {
        val raw = store.settings?.sessionContext?.autoCompactHarnesses ?: return listOf("agy")
        return raw.map { it.trim().lowercase(Locale.US) }.filter { it.isNotEmpty() }.distinct()
    }

    var autoRotate by remember { mutableStateOf(currentBaseAutoRotate()) }
    var warmBloatRotate by remember { mutableStateOf(currentBaseWarmBloatRotate()) }
    var showContextStats by remember { mutableStateOf(currentBaseShowContextStats()) }
    var recentMessagesText by remember { mutableStateOf(currentBaseRecentMessages().toString()) }
    var minRotateTokensText by remember { mutableStateOf(currentBaseMinRotateTokens().toString()) }
    var seedMaxCharsText by remember { mutableStateOf(currentBaseSeedMaxChars().toString()) }
    var fallbackTtlSecText by remember { mutableStateOf(currentBaseFallbackTtlSec().toString()) }
    var contextWindowTokensText by remember { mutableStateOf(currentBaseContextWindowTokensText()) }
    var autoCompact by remember { mutableStateOf(currentBaseAutoCompact()) }
    var autoCompactThresholdPctText by remember { mutableStateOf(currentBaseAutoCompactThresholdPct().toString()) }
    var autoCompactHarnesses by remember { mutableStateOf(currentBaseAutoCompactHarnesses()) }
    var sessionCtxTouched by remember { mutableStateOf(false) }
    var loadingModelsFor by remember { mutableStateOf(setOf<String>()) }

    val baseAutoCompactHarnesses = currentBaseAutoCompactHarnesses()
    val compactHarnessOptions = remember(harnesses, baseAutoCompactHarnesses, autoCompactHarnesses) {
        val hasCompactFlag = harnesses.any { it.supportsCompact != null }
        val labelsById = linkedMapOf<String, String>()
        val byId = linkedMapOf<String, String>()
        harnesses.forEach { h ->
            val id = h.id.trim().lowercase(Locale.US)
            if (id.isNotEmpty()) {
                labelsById[id] = h.title
                if (!hasCompactFlag || h.supportsCompact == true) {
                    byId[id] = h.title
                }
            }
        }
        (baseAutoCompactHarnesses + autoCompactHarnesses).forEach { raw ->
            val id = raw.trim().lowercase(Locale.US)
            if (id.isNotEmpty() && !byId.containsKey(id)) {
                byId[id] = labelsById[id] ?: id
            }
        }
        byId.entries.map { it.key to it.value }
    }

    fun sync() {
        if (store.settings == null) return
        if (!sessionCtxTouched) {
            autoRotate = currentBaseAutoRotate()
            warmBloatRotate = currentBaseWarmBloatRotate()
            showContextStats = currentBaseShowContextStats()
            recentMessagesText = currentBaseRecentMessages().toString()
            minRotateTokensText = currentBaseMinRotateTokens().toString()
            seedMaxCharsText = currentBaseSeedMaxChars().toString()
            fallbackTtlSecText = currentBaseFallbackTtlSec().toString()
            contextWindowTokensText = currentBaseContextWindowTokensText()
            autoCompact = currentBaseAutoCompact()
            autoCompactThresholdPctText = currentBaseAutoCompactThresholdPct().toString()
            autoCompactHarnesses = currentBaseAutoCompactHarnesses()
        }
    }

    val dirty = run {
        if (store.settings == null || !sessionCtxTouched) return@run false
        autoRotate != currentBaseAutoRotate() ||
            warmBloatRotate != currentBaseWarmBloatRotate() ||
            showContextStats != currentBaseShowContextStats() ||
            recentMessagesText.trim() != currentBaseRecentMessages().toString() ||
            minRotateTokensText.trim() != currentBaseMinRotateTokens().toString() ||
            seedMaxCharsText.trim() != currentBaseSeedMaxChars().toString() ||
            fallbackTtlSecText.trim() != currentBaseFallbackTtlSec().toString() ||
            contextWindowTokensText.trim() != currentBaseContextWindowTokensText() ||
            autoCompact != currentBaseAutoCompact() ||
            autoCompactThresholdPctText.trim() != currentBaseAutoCompactThresholdPct().toString() ||
            autoCompactHarnesses.toSet() != currentBaseAutoCompactHarnesses().toSet()
    }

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

    fun preloadAllModels(force: Boolean = false) {
        installedHarnesses.forEach { h -> loadCands(h.id, force = force) }
    }

    suspend fun saveAll(): Boolean {
        onError("")
        onSaved("")
        val parsedRecent = recentMessagesText.trim().ifEmpty { currentBaseRecentMessages().toString() }.toIntOrNull()
        val parsedMinTok = minRotateTokensText.trim().ifEmpty { currentBaseMinRotateTokens().toString() }.toIntOrNull()
        val parsedSeedMax = seedMaxCharsText.trim().ifEmpty { currentBaseSeedMaxChars().toString() }.toIntOrNull()
        val parsedFallbackTtl = fallbackTtlSecText.trim().ifEmpty { currentBaseFallbackTtlSec().toString() }.toIntOrNull()
        if (parsedRecent == null || parsedMinTok == null || parsedSeedMax == null || parsedFallbackTtl == null ||
            parsedRecent < 0 || parsedMinTok < 0 || parsedSeedMax < 0 || parsedFallbackTtl < 0
        ) {
            onError(store.t("sessionCtxInvalidNumber"))
            return false
        }
        val cwRaw = contextWindowTokensText.trim()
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
        val rawThreshold = autoCompactThresholdPctText.trim().ifEmpty { DEFAULT_AUTO_COMPACT_THRESHOLD_PCT.toString() }.toIntOrNull()
        val parsedThreshold = if (autoCompact) {
            if (rawThreshold == null || rawThreshold !in MIN_AUTO_COMPACT_THRESHOLD_PCT..MAX_AUTO_COMPACT_THRESHOLD_PCT) {
                onError(store.t("ctxAutoCompactThresholdInvalid"))
                return false
            }
            rawThreshold
        } else {
            rawThreshold?.takeIf { it in MIN_AUTO_COMPACT_THRESHOLD_PCT..MAX_AUTO_COMPACT_THRESHOLD_PCT }
                ?: currentBaseAutoCompactThresholdPct()
        }
        val normalizedHarnesses = autoCompactHarnesses
            .map { it.trim().lowercase(Locale.US) }
            .filter { it.isNotEmpty() }
            .distinct()
        onSavingChange(true)
        return try {
            store.saveSessionContext(
                autoRotate = autoRotate,
                warmBloatRotate = warmBloatRotate,
                recentMessages = parsedRecent.coerceIn(0, 100),
                minRotateTokens = parsedMinTok,
                seedMaxChars = parsedSeedMax,
                fallbackTtlSec = parsedFallbackTtl,
                showContextStats = showContextStats,
                contextWindowTokens = parsedWindow,
                autoCompact = autoCompact,
                autoCompactThresholdPct = parsedThreshold,
                autoCompactHarnesses = normalizedHarnesses,
            )
            sessionCtxTouched = false
            sync()
            router.updateSettingsDirty(SettingsTab.CONTEXT, false)
            onSaved(store.t("settingsSaved"))
            true
        } catch (e: Throwable) {
            onError(errText(e, store.t("saveFailed")))
            false
        } finally {
            onSavingChange(false)
        }
    }

    LaunchedEffect(dirty) {
        router.updateSettingsDirty(SettingsTab.CONTEXT, dirty)
    }

    LaunchedEffect(store.settings) {
        sync()
    }

    LaunchedEffect(store.isConnected) {
        if (store.isConnected) {
            runCatching { store.loadSettings() }
            sync()
            preloadAllModels()
        }
    }

    LaunchedEffect(store.modelsGeneration, installedHarnesses.map { it.id }) {
        if (store.isConnected) {
            preloadAllModels()
        }
    }

    DisposableEffect(Unit) {
        router.registerSettingsHandlers(
            tab = SettingsTab.CONTEXT,
            dirty = dirty,
            save = { saveAll() },
            discard = {
                sessionCtxTouched = false
                sync()
            },
        )
        onDispose {
            router.clearSettingsHandlers(SettingsTab.CONTEXT)
        }
    }

    val subTabs = listOf(
        ContextSubTab.POLICY to store.t("ctxSubPolicy"),
        ContextSubTab.DIAGNOSTICS to store.t("ctxSubDiagnostics"),
    )
    SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
        subTabs.forEachIndexed { idx, (sub, label) ->
            SegmentedButton(
                selected = router.contextSubTab == sub,
                onClick = { router.contextSubTab = sub },
                shape = SegmentedButtonDefaults.itemShape(idx, subTabs.size),
                label = { Text(label, fontSize = PebbleFont.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis) },
            )
        }
    }

    if (router.contextSubTab == ContextSubTab.DIAGNOSTICS) {
        HarnessEvalCard(
            store = store,
            harnesses = harnesses,
            onError = onError,
        )

        ContextStatsCard(
            store = store,
            onError = onError,
        )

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
        return
    }

    SectionHeader(store.t("ctxAutoCompactSectionTitle"))
    SectionCard {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Text(
                    text = store.t("ctxWindowLabel"),
                    color = p.text2,
                    fontSize = PebbleFont.secondary,
                    fontWeight = FontWeight.Medium,
                )
                OutlinedTextField(
                    value = contextWindowTokensText,
                    onValueChange = { next ->
                        val filtered = next.filter { it.isDigit() }.take(7)
                        if (filtered != contextWindowTokensText) {
                            contextWindowTokensText = filtered
                            sessionCtxTouched = true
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
                Text(
                    text = store.t("ctxWindowHint"),
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                )
            }

            CardDivider()

            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        text = store.t("ctxAutoCompactLabel"),
                        color = p.text,
                        fontSize = PebbleFont.body,
                        modifier = Modifier.weight(1f),
                    )
                    PebbleSwitch(
                        checked = autoCompact,
                        enabled = !saving,
                        onCheckedChange = { next ->
                            autoCompact = next
                            sessionCtxTouched = true
                            onSaved("")
                        },
                    )
                }
                Text(
                    text = store.t("ctxAutoCompactHint"),
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                )
            }

            AnimatedVisibility(visible = autoCompact) {
                Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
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
                        Text(
                            text = store.t("ctxAutoCompactThresholdLabel"),
                            color = p.text2,
                            fontSize = PebbleFont.secondary,
                            fontWeight = FontWeight.Medium,
                        )
                        OutlinedTextField(
                            value = autoCompactThresholdPctText,
                            onValueChange = { next ->
                                val filtered = next.filter { it.isDigit() }.take(2)
                                if (filtered != autoCompactThresholdPctText) {
                                    autoCompactThresholdPctText = filtered
                                    sessionCtxTouched = true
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
                        Text(
                            text = store.t("ctxAutoCompactThresholdHint", mapOf("tokens" to formatCompactTokens(previewTokens))),
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                        )
                    }

                    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        Text(
                            text = store.t("ctxAutoCompactHarnessesLabel"),
                            color = p.text2,
                            fontSize = PebbleFont.secondary,
                            fontWeight = FontWeight.Medium,
                        )
                        FlowRow(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                            verticalArrangement = Arrangement.spacedBy(4.dp),
                        ) {
                            compactHarnessOptions.forEach { (harnessId, harnessLabel) ->
                                val selected = harnessId in autoCompactHarnesses
                                FilterChip(
                                    selected = selected,
                                    enabled = !saving,
                                    onClick = {
                                        autoCompactHarnesses = if (selected) {
                                            autoCompactHarnesses.filterNot { it == harnessId }
                                        } else {
                                            autoCompactHarnesses + harnessId
                                        }
                                        sessionCtxTouched = true
                                        onSaved("")
                                    },
                                    label = {
                                        Text(
                                            text = harnessLabel,
                                            fontSize = PebbleFont.secondary,
                                        )
                                    },
                                    leadingIcon = if (selected) {
                                        {
                                            Icon(
                                                painter = painterResource(PebbleIcons.Check),
                                                contentDescription = null,
                                                modifier = Modifier.size(FilterChipDefaults.IconSize),
                                            )
                                        }
                                    } else {
                                        null
                                    },
                                    colors = FilterChipDefaults.filterChipColors(
                                        containerColor = p.s1,
                                        labelColor = p.text2,
                                        selectedContainerColor = p.accentSoft,
                                        selectedLabelColor = p.text,
                                        selectedLeadingIconColor = p.text,
                                    ),
                                )
                            }
                        }
                        Text(
                            text = store.t("ctxAutoCompactHarnessesHint"),
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                        )
                    }
                }
            }
        }
    }

    SectionHeader(store.t("sessionCtxTitle"))
    SectionCard {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        text = store.t("sessionCtxAutoRotate"),
                        color = p.text,
                        fontSize = PebbleFont.body,
                        modifier = Modifier.weight(1f),
                    )
                    PebbleSwitch(
                        checked = autoRotate,
                        enabled = !saving,
                        onCheckedChange = { next ->
                            autoRotate = next
                            sessionCtxTouched = true
                            onSaved("")
                        },
                    )
                }
                Text(
                    text = store.t("sessionCtxAutoRotateDesc"),
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                )
            }

            CardDivider()

            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        text = store.t("ctxWarmBloatRotateLabel"),
                        color = p.text,
                        fontSize = PebbleFont.body,
                        modifier = Modifier.weight(1f),
                    )
                    PebbleSwitch(
                        checked = warmBloatRotate,
                        enabled = !saving,
                        onCheckedChange = { next ->
                            warmBloatRotate = next
                            sessionCtxTouched = true
                            onSaved("")
                        },
                    )
                }
                Text(
                    text = store.t("ctxWarmBloatRotateHint"),
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                )
            }

            CardDivider()

            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        text = store.t("sessionCtxShowStats"),
                        color = p.text,
                        fontSize = PebbleFont.body,
                        modifier = Modifier.weight(1f),
                    )
                    PebbleSwitch(
                        checked = showContextStats,
                        enabled = !saving,
                        onCheckedChange = { next ->
                            showContextStats = next
                            sessionCtxTouched = true
                            onSaved("")
                        },
                    )
                }
                Text(
                    text = store.t("sessionCtxShowStatsDesc"),
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                )
            }

            CardDivider()

            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Text(
                    text = store.t("sessionCtxRecentMessages"),
                    color = p.text2,
                    fontSize = PebbleFont.secondary,
                    fontWeight = FontWeight.Medium,
                )
                OutlinedTextField(
                    value = recentMessagesText,
                    onValueChange = { next ->
                        val filtered = next.filter { it.isDigit() }.take(3)
                        if (filtered != recentMessagesText) {
                            recentMessagesText = filtered
                            sessionCtxTouched = true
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
                Text(
                    text = store.t("sessionCtxRecentMessagesHint"),
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                )
            }

            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Text(
                    text = store.t("sessionCtxMinRotateTokens"),
                    color = p.text2,
                    fontSize = PebbleFont.secondary,
                    fontWeight = FontWeight.Medium,
                )
                OutlinedTextField(
                    value = minRotateTokensText,
                    onValueChange = { next ->
                        val filtered = next.filter { it.isDigit() }.take(7)
                        if (filtered != minRotateTokensText) {
                            minRotateTokensText = filtered
                            sessionCtxTouched = true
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
                Text(
                    text = store.t("sessionCtxMinRotateTokensHint"),
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                )
            }

            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Text(
                    text = store.t("sessionSeedMaxChars"),
                    color = p.text2,
                    fontSize = PebbleFont.secondary,
                    fontWeight = FontWeight.Medium,
                )
                OutlinedTextField(
                    value = seedMaxCharsText,
                    onValueChange = { next ->
                        val filtered = next.filter { it.isDigit() }.take(7)
                        if (filtered != seedMaxCharsText) {
                            seedMaxCharsText = filtered
                            sessionCtxTouched = true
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
                Text(
                    text = store.t("sessionCtxFallbackTtl"),
                    color = p.text2,
                    fontSize = PebbleFont.secondary,
                    fontWeight = FontWeight.Medium,
                )
                OutlinedTextField(
                    value = fallbackTtlSecText,
                    onValueChange = { next ->
                        val filtered = next.filter { it.isDigit() }.take(6)
                        if (filtered != fallbackTtlSecText) {
                            fallbackTtlSecText = filtered
                            sessionCtxTouched = true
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
                Text(
                    text = store.t("sessionCtxFallbackTtlHint"),
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                )
            }
        }
    }
}
