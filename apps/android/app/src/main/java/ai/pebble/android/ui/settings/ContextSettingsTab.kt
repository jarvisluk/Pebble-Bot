package ai.pebble.android.ui.settings
import androidx.compose.animation.AnimatedVisibility; import androidx.compose.foundation.layout.Arrangement; import androidx.compose.foundation.layout.Column; import androidx.compose.foundation.layout.PaddingValues; import androidx.compose.foundation.layout.Row; import androidx.compose.foundation.layout.fillMaxWidth; import androidx.compose.foundation.layout.padding; import androidx.compose.foundation.layout.size; import androidx.compose.foundation.text.KeyboardOptions; import androidx.compose.material3.ButtonDefaults; import androidx.compose.material3.ExperimentalMaterial3Api; import androidx.compose.material3.Icon; import androidx.compose.material3.OutlinedTextField; import androidx.compose.material3.SegmentedButton; import androidx.compose.material3.SegmentedButtonDefaults; import androidx.compose.material3.SingleChoiceSegmentedButtonRow; import androidx.compose.material3.Text; import androidx.compose.material3.TextButton; import androidx.compose.ui.res.painterResource; import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.runtime.Composable; import androidx.compose.runtime.DisposableEffect; import androidx.compose.runtime.LaunchedEffect; import androidx.compose.runtime.getValue; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.remember; import androidx.compose.runtime.rememberCoroutineScope; import androidx.compose.runtime.setValue; import androidx.compose.ui.Alignment; import androidx.compose.ui.Modifier; import androidx.compose.ui.text.TextStyle; import androidx.compose.ui.text.font.FontWeight; import androidx.compose.ui.text.input.KeyboardType; import androidx.compose.ui.unit.dp; import ai.pebble.android.data.DEFAULT_AUTO_COMPACT_THRESHOLD_PCT; import ai.pebble.android.data.DEFAULT_CONTEXT_WINDOW_TOKENS; import ai.pebble.android.data.MAX_AUTO_COMPACT_THRESHOLD_PCT; import ai.pebble.android.data.MAX_CONTEXT_WINDOW_TOKENS; import ai.pebble.android.data.MIN_AUTO_COMPACT_THRESHOLD_PCT; import ai.pebble.android.data.MIN_CONTEXT_WINDOW_TOKENS; import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.errText; import ai.pebble.android.data.formatCompactTokens; import ai.pebble.android.ui.nav.PebbleRouter; import ai.pebble.android.ui.theme.CardDivider; import ai.pebble.android.ui.theme.ConfirmItem; import ai.pebble.android.ui.theme.LocalPalette; import ai.pebble.android.ui.theme.MonoFont; import ai.pebble.android.ui.theme.PebbleDimens; import ai.pebble.android.ui.theme.PebbleFont; import ai.pebble.android.ui.theme.PebbleIcons; import ai.pebble.android.ui.theme.PebbleSwitch; import ai.pebble.android.ui.theme.SectionCard; import ai.pebble.android.ui.theme.SectionHeader; import ai.pebble.android.ui.theme.pebbleFieldColors; import ai.pebble.android.ui.theme.scaledIconDp; import kotlinx.coroutines.launch

@OptIn(ExperimentalMaterial3Api::class)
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
    val showDev = store.resolvedUIMode.showDeveloperSettings

    fun currentBaseAutoRotate(): Boolean = store.settings?.sessionContext?.autoRotate ?: false
    fun currentBasePreExpiryWarmCompact(): Boolean = store.settings?.sessionContext?.preExpiryWarmCompact == true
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
    var preExpiryWarmCompact by remember { mutableStateOf(currentBasePreExpiryWarmCompact()) }
    var showContextStats by remember { mutableStateOf(currentBaseShowContextStats()) }
    var recentMessagesText by remember { mutableStateOf(currentBaseRecentMessages().toString()) }
    var minRotateTokensText by remember { mutableStateOf(currentBaseMinRotateTokens().toString()) }
    var seedMaxCharsText by remember { mutableStateOf(currentBaseSeedMaxChars().toString()) }
    var fallbackTtlSecText by remember { mutableStateOf(currentBaseFallbackTtlSec().toString()) }
    var contextWindowTokensText by remember { mutableStateOf(currentBaseContextWindowTokensText()) }
    var autoCompactThresholdPctText by remember { mutableStateOf(currentBaseAutoCompactThresholdPct().toString()) }
    var numericTouched by remember { mutableStateOf(false) }
    var toggleSaving by remember { mutableStateOf(false) }
    var clearingOverrides by remember { mutableStateOf(false) }
    var loadingModelsFor by remember { mutableStateOf(setOf<String>()) }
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

    fun saveToggleInstant(field: String, value: Boolean, revert: () -> Unit) {
        if (saving || toggleSaving) return
        toggleSaving = true
        onError("")
        onSaved("")
        scope.launch {
            try {
                store.saveSessionContextPatch(mapOf(field to value))
            } catch (e: Throwable) {
                revert()
                onError(errText(e, store.t("saveFailed")))
            } finally {
                toggleSaving = false
            }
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
        autoRotate = currentBaseAutoRotate()
        preExpiryWarmCompact = currentBasePreExpiryWarmCompact()
        showContextStats = currentBaseShowContextStats()
        if (!numericTouched) {
            recentMessagesText = currentBaseRecentMessages().toString()
            minRotateTokensText = currentBaseMinRotateTokens().toString()
            seedMaxCharsText = currentBaseSeedMaxChars().toString()
            fallbackTtlSecText = currentBaseFallbackTtlSec().toString()
            contextWindowTokensText = currentBaseContextWindowTokensText()
            autoCompactThresholdPctText = currentBaseAutoCompactThresholdPct().toString()
        }
    }

    val dirty = run {
        if (store.settings == null || !numericTouched) return@run false
        recentMessagesText.trim() != currentBaseRecentMessages().toString() ||
            minRotateTokensText.trim() != currentBaseMinRotateTokens().toString() ||
            seedMaxCharsText.trim() != currentBaseSeedMaxChars().toString() ||
            fallbackTtlSecText.trim() != currentBaseFallbackTtlSec().toString() ||
            contextWindowTokensText.trim() != currentBaseContextWindowTokensText() ||
            autoCompactThresholdPctText.trim() != currentBaseAutoCompactThresholdPct().toString()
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
        val baseRecent = currentBaseRecentMessages()
        val baseMinTok = currentBaseMinRotateTokens()
        val baseSeedMax = currentBaseSeedMaxChars()
        val baseFallbackTtl = currentBaseFallbackTtlSec()
        val baseWindow = currentBaseContextWindowTokens()
        val baseWindowText = currentBaseContextWindowTokensText()
        val baseThreshold = currentBaseAutoCompactThresholdPct()
        val patch = mutableMapOf<String, Any?>()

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
            numericTouched = false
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

    LaunchedEffect(dirty) { router.updateSettingsDirty(SettingsTab.CONTEXT, dirty) }
    LaunchedEffect(store.settings) { sync() }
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
                numericTouched = false
                sync()
            },
        )
        onDispose { router.clearSettingsHandlers(SettingsTab.CONTEXT) }
    }

    val showSubBar = showDev || router.contextSubTab == ContextSubTab.DIAGNOSTICS
    if (showSubBar) {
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
    }

    if (router.contextSubTab == ContextSubTab.DIAGNOSTICS) {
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
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Text(text = store.t("ctxWindowLabel"), color = p.text2, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium)
                OutlinedTextField(
                    value = contextWindowTokensText,
                    onValueChange = { next ->
                        val filtered = next.filter { it.isDigit() }.take(7)
                        if (filtered != contextWindowTokensText) {
                            contextWindowTokensText = filtered
                            numericTouched = true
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
                            numericTouched = true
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
                        enabled = !saving && !toggleSaving,
                        onCheckedChange = { next ->
                            val prev = autoRotate
                            autoRotate = next
                            saveToggleInstant("autoRotate", next) { autoRotate = prev }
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
                    Text(text = store.t("sessionContextPreExpiryWarmCompact"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                    PebbleSwitch(
                        checked = preExpiryWarmCompact,
                        enabled = !saving && !toggleSaving,
                        onCheckedChange = { next ->
                            val prev = preExpiryWarmCompact
                            preExpiryWarmCompact = next
                            saveToggleInstant("preExpiryWarmCompact", next) { preExpiryWarmCompact = prev }
                        },
                    )
                }
                Text(text = store.t("sessionContextPreExpiryWarmCompactDesc"), color = p.mute, fontSize = PebbleFont.caption)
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
                        enabled = !saving && !toggleSaving,
                        onCheckedChange = { next ->
                            val prev = showContextStats
                            showContextStats = next
                            saveToggleInstant("showContextStats", next) { showContextStats = prev }
                        },
                    )
                }
                Text(text = store.t("sessionCtxShowStatsDesc"), color = p.mute, fontSize = PebbleFont.caption)
            }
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
                                    numericTouched = true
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
                                    numericTouched = true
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
                                    numericTouched = true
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
                                    numericTouched = true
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
