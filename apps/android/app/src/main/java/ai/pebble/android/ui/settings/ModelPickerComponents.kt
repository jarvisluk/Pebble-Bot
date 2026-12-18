package ai.pebble.android.ui.settings
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement; import androidx.compose.foundation.layout.Box; import androidx.compose.foundation.layout.Column; import androidx.compose.foundation.layout.PaddingValues; import androidx.compose.foundation.layout.Row; import androidx.compose.foundation.layout.Spacer; import androidx.compose.foundation.layout.fillMaxWidth; import androidx.compose.foundation.layout.height; import androidx.compose.foundation.layout.heightIn; import androidx.compose.foundation.layout.imePadding; import androidx.compose.foundation.layout.navigationBarsPadding; import androidx.compose.foundation.layout.padding; import androidx.compose.foundation.layout.size; import androidx.compose.foundation.layout.width; import androidx.compose.foundation.lazy.LazyColumn; import androidx.compose.foundation.lazy.itemsIndexed; import androidx.compose.foundation.lazy.rememberLazyListState; import androidx.compose.foundation.shape.CircleShape; import androidx.compose.foundation.shape.RoundedCornerShape; import androidx.compose.material3.ButtonDefaults; import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu; import androidx.compose.material3.DropdownMenuItem; import androidx.compose.material3.ExperimentalMaterial3Api; import androidx.compose.material3.FilledTonalButton; import androidx.compose.material3.HorizontalDivider; import androidx.compose.material3.Icon; import androidx.compose.material3.IconButton; import androidx.compose.material3.ModalBottomSheet; import androidx.compose.material3.OutlinedButton; import androidx.compose.material3.OutlinedTextField; import androidx.compose.material3.Surface; import androidx.compose.material3.Text; import androidx.compose.material3.TextButton; import androidx.compose.material3.rememberModalBottomSheetState; import androidx.compose.runtime.Composable; import androidx.compose.runtime.LaunchedEffect; import androidx.compose.runtime.derivedStateOf; import androidx.compose.runtime.getValue; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.remember; import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue; import androidx.compose.ui.Alignment; import androidx.compose.ui.ExperimentalComposeUiApi; import androidx.compose.ui.Modifier; import androidx.compose.ui.graphics.Color; import androidx.compose.ui.graphics.Shape; import androidx.compose.ui.platform.testTag; import androidx.compose.ui.res.painterResource; import androidx.compose.ui.semantics.semantics; import androidx.compose.ui.semantics.testTagsAsResourceId; import androidx.compose.ui.text.TextStyle; import androidx.compose.ui.text.font.FontWeight; import androidx.compose.ui.text.style.TextAlign; import androidx.compose.ui.text.style.TextOverflow; import androidx.compose.ui.unit.dp; import ai.pebble.android.data.GroupedModel; import ai.pebble.android.data.HarnessInfo; import ai.pebble.android.data.ModelCatalogRow; import ai.pebble.android.data.ModelVariant; import ai.pebble.android.data.PebbleStore; import ai.pebble.android.data.errText; import ai.pebble.android.data.formatCompactModelSummary; import ai.pebble.android.data.formatModelDisplayName; import ai.pebble.android.data.getModelCatalogIndex; import ai.pebble.android.data.pickModelVariant; import ai.pebble.android.data.resolveCatalogForModel
import ai.pebble.android.data.resolveHarnessDefaultModel; import ai.pebble.android.data.splitCompactModelDisplay; import ai.pebble.android.data.splitModelRoutePrefix; import ai.pebble.android.ui.theme.HarnessIcon; import ai.pebble.android.ui.theme.LoadingContent; import ai.pebble.android.ui.theme.LocalPalette; import ai.pebble.android.ui.theme.PebbleDimens; import ai.pebble.android.ui.theme.PebbleFont; import ai.pebble.android.ui.theme.PebbleIcons; import ai.pebble.android.ui.theme.ScrollEdgeDivider; import ai.pebble.android.ui.theme.StatusTextBanner; import ai.pebble.android.ui.theme.pebbleFieldColors; import java.util.Locale; import kotlinx.coroutines.launch; fun settingsHarnessList(store: PebbleStore): List<HarnessInfo> { val list = store.settings?.harnesses.orEmpty(); return list.ifEmpty { listOf("opencode", "codebuddy", "qoder", "codex", "claude", "grok", "trae", "pi", "dsh", "agy", "copilot", "kimi", "qwen", "minimax").map { HarnessInfo(id = it, label = it) } } }
fun installedHarnessList(store: PebbleStore): List<HarnessInfo> = store.settings?.harnesses.orEmpty().filter { it.isAvailableInMesh }; fun harnessLabelForSelection(id: String, store: PebbleStore): String { if (id.isEmpty()) return store.t("notInstalled"); val h = store.settings?.harnesses?.firstOrNull { it.id == id }; val title = h?.title ?: id; return if (h?.isAvailableInMesh == true) title else "$title (${store.t("notInstalled")})" }; fun harnessDisplayLabel(h: HarnessInfo, store: PebbleStore): String = h.title; fun harnessDisplayLabel(rawId: String?, store: PebbleStore): String { val key = rawId?.trim().orEmpty(); if (key.isEmpty()) return ""; return store.settings?.harnesses?.firstOrNull { it.id == key }?.title ?: key }; fun orderedGlobalHarnesses(harnesses: List<HarnessInfo>, defaultHarness: String, models: Map<String, List<String>>): List<HarnessInfo> = buildList { val seen = mutableSetOf<String>(); val anyInstalled = harnesses.any { it.isAvailableInMesh }; fun addUnique(h: HarnessInfo) { if (seen.add(h.id)) add(h) }; harnesses.firstOrNull { it.id == defaultHarness && (!anyInstalled || it.isAvailableInMesh) }?.let(::addUnique); harnesses.filter { !anyInstalled || it.isAvailableInMesh }.forEach(::addUnique); harnesses.filter { !anyInstalled || (it.isAvailableInMesh && !models[it.id].isNullOrEmpty()) }.forEach(::addUnique) }; val MEMORY_KINDS = listOf("fact", "preference", "rule", "decision", "reference", "profile", "procedure", "episode")
fun localizedMemoryKind(raw: String?, store: PebbleStore): String {
    val k = raw.orEmpty().trim()
    return when (k) {
        "fact" -> store.t("kindFact"); "preference" -> store.t("kindPreference"); "rule" -> store.t("kindRule"); "decision" -> store.t("kindDecision"); "reference" -> store.t("kindReference"); "profile" -> store.t("kindProfile"); "procedure" -> store.t("kindProcedure")
        "episode" -> store.t("kindEpisode")
        else -> k.ifEmpty { "memory" }
    }
}
@OptIn(ExperimentalMaterial3Api::class, ExperimentalComposeUiApi::class)
@Composable
fun ModelPickerSheet(
    store: PebbleStore,
    title: String,
    harnesses: List<HarnessInfo>,
    initialHarness: String,
    currentModel: String,
    allowDefault: Boolean = true,
    defaultModelRaw: String = "",
    unifiedHarnessMode: Boolean = false,
    allowFollowParent: Boolean = false,
    followParentLabel: String = "",
    followParentSub: String = "",
    accentColor: Color? = null,
    loading: Boolean = false,
    externalError: String = "",
    autoDismiss: Boolean = true,
    hasExternalChanges: Boolean = false,
    preferredThinkingLevel: String = "",
    doneTestTag: String = "modelPicker.done",
    searchTestTag: String = "modelPicker.search",
    onDismiss: () -> Unit,
    onDraftChange: ((String, String) -> Unit)? = null,
    onSelect: ((String) -> Unit)? = null,
    onSelectHarnessModel: ((String, String) -> Unit)? = null,
    headerOptions: (@Composable () -> Unit)? = null,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    val accent = accentColor ?: p.accent
    val onAccent = if (accentColor != null) {
        val luminance = 0.2126f * accentColor.red + 0.7152f * accentColor.green + 0.0722f * accentColor.blue
        if (luminance > 0.62f) p.eye else Color.White
    } else {
        p.onAccent
    }
    val orderedHarnesses = remember(harnesses, initialHarness, store.settings?.harnesses) {
        buildList {
            val seen = mutableSetOf<String>()
            fun addUnique(h: HarnessInfo) { if (h.id.isNotEmpty() && seen.add(h.id)) add(h) }
            val topId = initialHarness.trim()
            if (topId.isNotEmpty()) {
                val topInfo = harnesses.firstOrNull { it.id == topId }
                    ?: store.settings?.harnesses?.firstOrNull { it.id == topId }
                    ?: HarnessInfo(id = topId, label = topId, installed = true)
                addUnique(topInfo)
            }
            harnesses.forEach(::addUnique)
        }
    }
    val initialTrimmed = remember(currentModel) { currentModel.trim() }
    val initialHarnessTrimmed = remember(initialHarness) { initialHarness.trim() }
    val initialResolved = remember(initialTrimmed, orderedHarnesses, store.modelsGeneration) {
        resolveCatalogForModel(
            rawModel = initialTrimmed,
            harness = if (orderedHarnesses.size == 1) orderedHarnesses.first().id else null,
            harnesses = orderedHarnesses,
            models = store.models,
            modelNames = store.modelNames,
        )
    }
    val startHarness = if (allowFollowParent && initialHarnessTrimmed.isEmpty() && initialTrimmed.isEmpty()) {
        ""
    } else if (initialHarnessTrimmed.isNotEmpty()) {
        initialHarnessTrimmed
    } else {
        initialResolved.matchedHarnessId ?: orderedHarnesses.firstOrNull()?.id.orEmpty()
    }
    var draftHarness by remember { mutableStateOf(startHarness) }
    var draftModel by remember { mutableStateOf(initialTrimmed) }
    var expandedHarnesses by remember { mutableStateOf(if (startHarness.isNotEmpty()) setOf(startHarness) else emptySet()) }
    var searchQuery by remember { mutableStateOf("") }
    var loadingHarnesses by remember { mutableStateOf(setOf<String>()) }
    var err by remember { mutableStateOf("") }
    var thinkingMenuOpen by remember { mutableStateOf(false) }

    fun selectDraft(nextHarness: String, nextModel: String) {
        draftHarness = nextHarness
        draftModel = nextModel
        onDraftChange?.invoke(nextHarness, nextModel)
    }

    fun loadHarnessModels(harnessId: String, force: Boolean = false) {
        if (harnessId.isEmpty()) return
        if (!force && harnessId in loadingHarnesses) return
        loadingHarnesses = loadingHarnesses + harnessId
        scope.launch {
            try {
                store.loadModels(harnessId, force = force)
                err = ""
            } catch (e: Throwable) {
                if (force) err = errText(e, store.t("loadModelsFailed"))
            } finally {
                loadingHarnesses = loadingHarnesses - harnessId
            }
        }
    }

    LaunchedEffect(draftHarness, orderedHarnesses, store.isConnected, store.modelsGeneration) {
        val target = draftHarness.ifEmpty { orderedHarnesses.firstOrNull()?.id.orEmpty() }
        if (target.isNotEmpty() && store.isConnected && store.models[target].isNullOrEmpty()) {
            loadHarnessModels(target)
        }
    }

    val effectiveTargetForThinking = remember(draftHarness, draftModel, allowDefault, defaultModelRaw, unifiedHarnessMode, store.settings) {
        when {
            draftModel.isNotEmpty() -> draftModel
            unifiedHarnessMode && draftHarness.isNotEmpty() && allowDefault -> resolveHarnessDefaultModel(draftHarness, store.settings)
            allowDefault -> defaultModelRaw.trim()
            else -> ""
        }
    }
    val activeThinkingMatch = remember(orderedHarnesses, draftHarness, effectiveTargetForThinking, store.modelsGeneration) {
        if (effectiveTargetForThinking.isEmpty()) return@remember null
        val checkOrder = buildList {
            if (draftHarness.isNotEmpty()) add(draftHarness)
            orderedHarnesses.forEach { if (it.id != draftHarness) add(it.id) }
        }
        checkOrder.firstNotNullOfOrNull { hId ->
            getModelCatalogIndex(store.models[hId], store.modelNames[hId])
                .match(effectiveTargetForThinking)
                ?.takeIf { it.group.hasVariants }
        }
    }
    fun thinkingLabel(level: String): String = if (level.isEmpty()) store.t("defaultModelLabel") else store.t("thinkingLevel_$level")

    val hasChanges = hasExternalChanges ||
        draftModel.trim() != initialTrimmed ||
        (unifiedHarnessMode && draftHarness.trim() != startHarness)
    val combinedErr = externalError.ifEmpty { err }

    ModalBottomSheet(onDismissRequest = { if (!loading) onDismiss() }, containerColor = p.page, sheetState = sheetState) {
        val listState = rememberLazyListState()
        val scrolledTop by remember { derivedStateOf { listState.canScrollBackward } }
        val cardTopShape: Shape = remember { RoundedCornerShape(topStart = PebbleDimens.cardRadius, topEnd = PebbleDimens.cardRadius) }
        val cardMiddleShape: Shape = remember { RoundedCornerShape(0.dp) }
        val cardBottomShape: Shape = remember { RoundedCornerShape(bottomStart = PebbleDimens.cardRadius, bottomEnd = PebbleDimens.cardRadius) }
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .heightIn(max = 620.dp)
                .semantics { testTagsAsResourceId = true }
                .navigationBarsPadding()
                .imePadding(),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth().padding(start = 8.dp, end = 12.dp, bottom = 6.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                IconButton(onClick = onDismiss, enabled = !loading) {
                    Icon(painter = painterResource(PebbleIcons.Close), contentDescription = store.t("close"), tint = p.text)
                }
                Text(
                    text = title,
                    fontSize = PebbleFont.cardTitle,
                    fontWeight = FontWeight.SemiBold,
                    color = p.text,
                    modifier = Modifier.weight(1f),
                    textAlign = TextAlign.Center,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                FilledTonalButton(
                    onClick = {
                        val h = draftHarness.trim()
                        val m = draftModel.trim()
                        if (onSelectHarnessModel != null) {
                            onSelectHarnessModel(h, m)
                        } else {
                            onSelect?.invoke(m)
                        }
                        if (autoDismiss) onDismiss()
                    },
                    enabled = !loading,
                    shape = CircleShape,
                    contentPadding = PaddingValues(horizontal = 14.dp, vertical = 6.dp),
                    modifier = Modifier.testTag(doneTestTag),
                    colors = ButtonDefaults.filledTonalButtonColors(
                        containerColor = if (hasChanges) accent else p.s1,
                        contentColor = if (hasChanges) onAccent else p.text,
                        disabledContainerColor = p.s2,
                        disabledContentColor = p.mute,
                    ),
                ) {
                    LoadingContent(loading = loading, color = if (hasChanges) onAccent else p.text) {
                        Icon(painter = painterResource(PebbleIcons.Check), contentDescription = store.t("done"), modifier = Modifier.size(18.dp))
                    }
                }
            }
            ScrollEdgeDivider(visible = scrolledTop)
            if (combinedErr.isNotEmpty()) {
                StatusTextBanner(text = combinedErr, error = true, modifier = Modifier.padding(horizontal = 16.dp, vertical = 6.dp))
            }
            val trimmedQuery = searchQuery.trim()
            val lowerQuery = trimmedQuery.lowercase(Locale.ROOT)
            val inAnyCatalog = remember(orderedHarnesses, draftModel, store.modelsGeneration) {
                draftModel.isNotEmpty() && orderedHarnesses.any { h ->
                    getModelCatalogIndex(store.models[h.id], store.modelNames[h.id]).match(draftModel) != null
                }
            }
            val matchesAnyExactCatalog = remember(orderedHarnesses, lowerQuery, store.modelsGeneration) {
                lowerQuery.isNotEmpty() && orderedHarnesses.any { h ->
                    getModelCatalogIndex(store.models[h.id], store.modelNames[h.id]).matchesExact(lowerQuery)
                }
            }
            val preferredLevel = activeThinkingMatch?.variant?.level ?: preferredThinkingLevel.ifEmpty { null }

            LazyColumn(
                state = listState,
                modifier = Modifier
                    .fillMaxWidth()
                    .weight(1f, fill = false),
                contentPadding = PaddingValues(horizontal = 16.dp, vertical = 8.dp),
            ) {
                if (activeThinkingMatch != null || headerOptions != null) {
                    item(key = "header_options") {
                        Column(modifier = Modifier.fillMaxWidth().padding(bottom = 12.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                            Text(
                                text = store.t("chatSettingsOptions"),
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                                fontWeight = FontWeight.Medium,
                                modifier = Modifier.padding(horizontal = 4.dp),
                            )
                            Surface(color = p.card, shape = PebbleDimens.cardShape, modifier = Modifier.fillMaxWidth()) {
                                Column(modifier = Modifier.fillMaxWidth()) {
                                    if (activeThinkingMatch != null) {
                                        Row(
                                            modifier = Modifier.fillMaxWidth().padding(start = 16.dp, end = 6.dp, top = 4.dp, bottom = 4.dp),
                                            verticalAlignment = Alignment.CenterVertically,
                                        ) {
                                            Text(text = store.t("thinkingLevel"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                                            Box {
                                                TextButton(onClick = { thinkingMenuOpen = true }, contentPadding = PaddingValues(horizontal = 8.dp, vertical = 4.dp)) {
                                                    Text(text = thinkingLabel(activeThinkingMatch.variant.level), color = p.text2, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium)
                                                    Spacer(Modifier.width(2.dp))
                                                    Icon(painter = painterResource(PebbleIcons.ExpandMore), contentDescription = store.t("thinkingLevel"), tint = p.mute, modifier = Modifier.size(16.dp))
                                                }
                                                DropdownMenu(expanded = thinkingMenuOpen, onDismissRequest = { thinkingMenuOpen = false }, containerColor = p.card) {
                                                    activeThinkingMatch.group.variants.forEach { variant ->
                                                        val active = activeThinkingMatch.variant.modelId == variant.modelId
                                                        DropdownMenuItem(
                                                            text = { Text(text = thinkingLabel(variant.level), color = p.text, fontSize = PebbleFont.body, fontWeight = if (active) FontWeight.SemiBold else FontWeight.Normal) },
                                                            trailingIcon = if (active) {
                                                                { Icon(painter = painterResource(PebbleIcons.Check), contentDescription = null, tint = accent, modifier = Modifier.size(16.dp)) }
                                                            } else { null },
                                                            onClick = { selectDraft(draftHarness, variant.modelId); thinkingMenuOpen = false },
                                                        )
                                                    }
                                                }
                                            }
                                        }
                                    }
                                    if (activeThinkingMatch != null && headerOptions != null) {
                                        HorizontalDivider(modifier = Modifier.padding(horizontal = 16.dp), thickness = 0.5.dp, color = p.s2)
                                    }
                                    headerOptions?.invoke()
                                }
                            }
                        }
                    }
                }

                if (allowFollowParent && followParentLabel.isNotEmpty() &&
                    (trimmedQuery.isEmpty() || followParentLabel.contains(trimmedQuery, ignoreCase = true) || followParentSub.contains(trimmedQuery, ignoreCase = true))
                ) {
                    item(key = "follow_parent") {
                        val isFollowingSelected = draftHarness.isEmpty() && draftModel.isEmpty()
                        Surface(color = p.card, shape = PebbleDimens.cardShape, modifier = Modifier.fillMaxWidth().padding(bottom = 12.dp)) {
                            Row(
                                modifier = Modifier.fillMaxWidth()
                                    .clickable { selectDraft("", "") }
                                    .padding(horizontal = 16.dp, vertical = 12.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(10.dp),
                            ) {
                                Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                    Text(
                                        text = followParentLabel,
                                        color = p.text,
                                        fontSize = PebbleFont.body,
                                        fontWeight = if (isFollowingSelected) FontWeight.SemiBold else FontWeight.Normal,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                    if (followParentSub.isNotEmpty()) {
                                        Text(text = followParentSub, color = p.mute, fontSize = PebbleFont.caption, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                    }
                                }
                                if (isFollowingSelected) {
                                    Icon(painter = painterResource(PebbleIcons.Check), contentDescription = null, tint = accent, modifier = Modifier.size(18.dp))
                                }
                            }
                        }
                    }
                }

                if (orderedHarnesses.isEmpty()) {
                    item(key = "empty_harnesses") {
                        Surface(color = p.card, shape = PebbleDimens.cardShape, modifier = Modifier.fillMaxWidth()) {
                            Column(modifier = Modifier.fillMaxWidth()) {
                                var hasPrev = false
                                if (allowDefault) {
                                    val defaultSelected = draftModel.isEmpty()
                                    Row(
                                        modifier = Modifier.fillMaxWidth()
                                            .clickable { selectDraft(draftHarness, "") }
                                            .padding(horizontal = 16.dp, vertical = 12.dp),
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                                    ) {
                                        Text(text = store.t("defaultModelLabel"), color = p.text, fontSize = PebbleFont.body, fontWeight = if (defaultSelected) FontWeight.SemiBold else FontWeight.Normal, modifier = Modifier.weight(1f))
                                        if (defaultSelected) { Icon(painter = painterResource(PebbleIcons.Check), contentDescription = null, tint = accent, modifier = Modifier.size(18.dp)) }
                                    }
                                    hasPrev = true
                                }
                                if (trimmedQuery.isNotEmpty()) {
                                    if (hasPrev) { HorizontalDivider(modifier = Modifier.padding(horizontal = 16.dp), thickness = 0.5.dp, color = p.s2) }
                                    Row(
                                        modifier = Modifier.fillMaxWidth()
                                            .clickable { selectDraft(draftHarness, trimmedQuery) }
                                            .padding(horizontal = 16.dp, vertical = 12.dp),
                                        verticalAlignment = Alignment.CenterVertically,
                                    ) {
                                        Text(text = store.t("useCustomModel", mapOf("model" to trimmedQuery)), color = accent, fontSize = PebbleFont.body, fontWeight = FontWeight.Medium, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                    }
                                } else {
                                    if (hasPrev) { HorizontalDivider(modifier = Modifier.padding(horizontal = 16.dp), thickness = 0.5.dp, color = p.s2) }
                                    Text(text = store.t("noModels"), color = p.mute, fontSize = PebbleFont.secondary, modifier = Modifier.padding(horizontal = 16.dp, vertical = 12.dp))
                                }
                            }
                        }
                    }
                } else {
                    orderedHarnesses.forEachIndexed { hIndex, harnessInfo ->
                        val isPrimary = hIndex == 0
                        val isActiveHarness = harnessInfo.id == draftHarness
                        val cachedModels = store.models[harnessInfo.id]
                        val harnessNames = store.modelNames[harnessInfo.id]
                        val allModels = cachedModels.orEmpty()
                        val index = getModelCatalogIndex(allModels, harnessNames)
                        val showCustomSaved = if (unifiedHarnessMode) {
                            isActiveHarness && draftModel.isNotEmpty() && index.match(draftModel) == null
                        } else {
                            isPrimary && draftModel.isNotEmpty() && !inAnyCatalog
                        }
                        val baseRows: List<ModelCatalogRow> = if (showCustomSaved) {
                            val displayName = formatModelDisplayName(draftModel, harnessNames)
                            val routePrefix = splitModelRoutePrefix(draftModel).first
                            val customRow = ModelCatalogRow(
                                group = GroupedModel(id = draftModel, hasVariants = false, variants = listOf(ModelVariant(level = "", modelId = draftModel)), defaultModelId = draftModel),
                                displayName = displayName,
                                routePrefix = routePrefix,
                                searchHaystack = "$draftModel\n$displayName".lowercase(Locale.ROOT),
                            )
                            listOf(customRow) + index.rows
                        } else {
                            index.rows
                        }
                        val filteredRows = if (lowerQuery.isEmpty()) baseRows else baseRows.filter { lowerQuery in it.searchHaystack }
                        val autoExpandForSearch = lowerQuery.isNotEmpty() && filteredRows.isNotEmpty()
                        val isExpanded = harnessInfo.id in expandedHarnesses || orderedHarnesses.size == 1 || autoExpandForSearch
                        val isLoading = harnessInfo.id in loadingHarnesses
                        val trimmedDef = if (unifiedHarnessMode) resolveHarnessDefaultModel(harnessInfo.id, store.settings) else defaultModelRaw.trim()
                        val defaultSubDisplay = if (trimmedDef.isNotEmpty()) {
                            formatCompactModelSummary(trimmedDef, allModels, harnessNames, t = { store.t(it) })
                        } else { "" }
                        val defaultLabel = store.t("defaultModelLabel")
                        val showDefaultRow = allowDefault && (unifiedHarnessMode || isPrimary) && (
                            trimmedQuery.isEmpty() ||
                                defaultLabel.contains(trimmedQuery, ignoreCase = true) ||
                                "default".contains(trimmedQuery, ignoreCase = true) ||
                                trimmedDef.contains(trimmedQuery, ignoreCase = true) ||
                                defaultSubDisplay.contains(trimmedQuery, ignoreCase = true)
                            )
                        val isTargetForCustom = if (unifiedHarnessMode) {
                            isActiveHarness || (draftHarness.isEmpty() && isPrimary)
                        } else {
                            isPrimary
                        }
                        val showCustomRow = isTargetForCustom &&
                            trimmedQuery.isNotEmpty() &&
                            !matchesAnyExactCatalog &&
                            draftModel != trimmedQuery
                        val showLoadingRow = isLoading && filteredRows.isEmpty()
                        val showEmptyRow = !showLoadingRow && filteredRows.isEmpty() && (!showDefaultRow || allModels.isEmpty())
                        val bodyRowCount = (if (showDefaultRow) 1 else 0) +
                            (if (showLoadingRow || showEmptyRow) 1 else filteredRows.size) +
                            (if (showCustomRow) 1 else 0)
                        val hasBody = isExpanded && bodyRowCount > 0
                        val countText = when {
                            isLoading && cachedModels == null -> store.t("loading")
                            cachedModels != null && trimmedQuery.isNotEmpty() -> "${filteredRows.size}"
                            cachedModels != null -> "${index.rows.size}"
                            else -> ""
                        }
                        val selectedGroupId = if (unifiedHarnessMode) {
                            if (isActiveHarness) index.selectedGroupId(draftModel) else null
                        } else {
                            if (orderedHarnesses.size == 1 || isActiveHarness) index.selectedGroupId(draftModel) else null
                        }

                        if (hIndex > 0) {
                            item(key = "spacer_${harnessInfo.id}") { Spacer(Modifier.height(12.dp)) }
                        }

                        item(key = "hdr_${harnessInfo.id}") {
                            Surface(
                                color = p.card,
                                shape = if (hasBody) cardTopShape else PebbleDimens.cardShape,
                                modifier = Modifier.fillMaxWidth(),
                            ) {
                                Row(
                                    modifier = Modifier.fillMaxWidth().then(
                                        if (orderedHarnesses.size > 1) {
                                            Modifier.clickable {
                                                if (harnessInfo.id in expandedHarnesses) {
                                                    expandedHarnesses = expandedHarnesses - harnessInfo.id
                                                } else {
                                                    expandedHarnesses = expandedHarnesses + harnessInfo.id
                                                    if (store.models[harnessInfo.id].isNullOrEmpty()) {
                                                        loadHarnessModels(harnessInfo.id)
                                                    }
                                                }
                                            }
                                        } else { Modifier },
                                    ).padding(start = 16.dp, end = if (isExpanded) 8.dp else 14.dp, top = 10.dp, bottom = 10.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    HarnessIcon(id = harnessInfo.id, size = 18.dp)
                                    Text(
                                        text = harnessInfo.title,
                                        color = if (isActiveHarness) p.text else p.text2,
                                        fontSize = PebbleFont.secondary,
                                        fontWeight = FontWeight.SemiBold,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                        modifier = Modifier.weight(1f),
                                    )
                                    if (countText.isNotEmpty()) {
                                        Text(text = countText, color = p.mute, fontSize = PebbleFont.caption, maxLines = 1)
                                    }
                                    if (isExpanded) {
                                        IconButton(onClick = { loadHarnessModels(harnessInfo.id, force = true) }, enabled = !isLoading) {
                                            LoadingContent(loading = isLoading, color = p.mute) {
                                                Icon(painter = painterResource(PebbleIcons.Refresh), contentDescription = store.t("refresh"), tint = p.mute, modifier = Modifier.size(16.dp))
                                            }
                                        }
                                    }
                                    if (orderedHarnesses.size > 1) {
                                        Icon(painter = painterResource(if (isExpanded) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore), contentDescription = null, tint = p.mute, modifier = Modifier.size(18.dp))
                                    }
                                }
                            }
                        }

                        if (isExpanded) {
                            val defaultIdx = 0
                            val mainOffset = if (showDefaultRow) 1 else 0
                            val mainCount = if (showLoadingRow || showEmptyRow) 1 else filteredRows.size
                            val customIdx = mainOffset + mainCount
                            fun shapeForBodyRow(rowIdx: Int): Shape =
                                if (rowIdx == bodyRowCount - 1) cardBottomShape else cardMiddleShape

                            if (showDefaultRow) {
                                item(key = "def_${harnessInfo.id}") {
                                    val defaultSelected = if (unifiedHarnessMode) (isActiveHarness && draftModel.isEmpty()) else draftModel.isEmpty()
                                    Surface(color = p.card, shape = shapeForBodyRow(defaultIdx), modifier = Modifier.fillMaxWidth()) {
                                        Column(modifier = Modifier.fillMaxWidth()) {
                                            HorizontalDivider(thickness = 0.5.dp, color = p.s2)
                                            Row(
                                                modifier = Modifier.fillMaxWidth()
                                                    .clickable { selectDraft(harnessInfo.id, "") }
                                                    .padding(horizontal = 16.dp, vertical = 12.dp),
                                                verticalAlignment = Alignment.CenterVertically,
                                                horizontalArrangement = Arrangement.spacedBy(10.dp),
                                            ) {
                                                Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                                    Text(text = defaultLabel, color = p.text, fontSize = PebbleFont.body, fontWeight = if (defaultSelected) FontWeight.SemiBold else FontWeight.Normal, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                                    if (defaultSubDisplay.isNotEmpty()) {
                                                        Text(text = defaultSubDisplay, color = p.mute, fontSize = PebbleFont.caption, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                                    }
                                                }
                                                if (defaultSelected) {
                                                    Icon(painter = painterResource(PebbleIcons.Check), contentDescription = null, tint = accent, modifier = Modifier.size(18.dp))
                                                }
                                            }
                                        }
                                    }
                                }
                            }

                            if (showLoadingRow) {
                                item(key = "loading_${harnessInfo.id}") {
                                    Surface(color = p.card, shape = shapeForBodyRow(mainOffset), modifier = Modifier.fillMaxWidth()) {
                                        Column(modifier = Modifier.fillMaxWidth()) {
                                            HorizontalDivider(
                                                modifier = if (mainOffset > 0) Modifier.padding(horizontal = 16.dp) else Modifier,
                                                thickness = 0.5.dp,
                                                color = p.s2,
                                            )
                                            Row(
                                                modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 12.dp),
                                                verticalAlignment = Alignment.CenterVertically,
                                                horizontalArrangement = Arrangement.spacedBy(10.dp),
                                            ) {
                                                CircularProgressIndicator(modifier = Modifier.size(14.dp), strokeWidth = 1.5.dp, color = p.mute)
                                                Text(text = store.t("loading"), color = p.mute, fontSize = PebbleFont.secondary)
                                            }
                                        }
                                    }
                                }
                            } else if (showEmptyRow) {
                                item(key = "empty_${harnessInfo.id}") {
                                    Surface(color = p.card, shape = shapeForBodyRow(mainOffset), modifier = Modifier.fillMaxWidth()) {
                                        Column(modifier = Modifier.fillMaxWidth()) {
                                            HorizontalDivider(
                                                modifier = if (mainOffset > 0) Modifier.padding(horizontal = 16.dp) else Modifier,
                                                thickness = 0.5.dp,
                                                color = p.s2,
                                            )
                                            Text(
                                                text = if (trimmedQuery.isNotEmpty()) store.t("noMatchingModels") else store.t("noModels"),
                                                color = p.mute,
                                                fontSize = PebbleFont.secondary,
                                                modifier = Modifier.padding(horizontal = 16.dp, vertical = 12.dp),
                                            )
                                        }
                                    }
                                }
                            } else {
                                itemsIndexed(
                                    items = filteredRows,
                                    key = { _, row -> "m_${harnessInfo.id}_${row.group.id}" },
                                ) { rowIndex, row ->
                                    val bodyIdx = mainOffset + rowIndex
                                    val selected = selectedGroupId != null && selectedGroupId == row.group.id
                                    Surface(color = p.card, shape = shapeForBodyRow(bodyIdx), modifier = Modifier.fillMaxWidth()) {
                                        Column(modifier = Modifier.fillMaxWidth()) {
                                            HorizontalDivider(
                                                modifier = if (bodyIdx > 0) Modifier.padding(horizontal = 16.dp) else Modifier,
                                                thickness = 0.5.dp,
                                                color = p.s2,
                                            )
                                            Row(
                                                modifier = Modifier.fillMaxWidth()
                                                    .clickable { selectDraft(harnessInfo.id, pickModelVariant(row.group, preferredLevel, trimmedQuery)) }
                                                    .padding(horizontal = 16.dp, vertical = 12.dp),
                                                verticalAlignment = Alignment.CenterVertically,
                                                horizontalArrangement = Arrangement.spacedBy(10.dp),
                                            ) {
                                                Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                                    Text(text = row.displayName, color = p.text, fontSize = PebbleFont.body, fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Normal, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                                    if (row.routePrefix.isNotEmpty()) {
                                                        Text(text = row.routePrefix, color = p.mute, fontSize = PebbleFont.caption, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                                    }
                                                }
                                                if (selected) {
                                                    Icon(painter = painterResource(PebbleIcons.Check), contentDescription = null, tint = accent, modifier = Modifier.size(18.dp))
                                                }
                                            }
                                        }
                                    }
                                }
                            }

                            if (showCustomRow) {
                                item(key = "custom_${harnessInfo.id}") {
                                    Surface(color = p.card, shape = shapeForBodyRow(customIdx), modifier = Modifier.fillMaxWidth()) {
                                        Column(modifier = Modifier.fillMaxWidth()) {
                                            HorizontalDivider(
                                                modifier = if (customIdx > 0) Modifier.padding(horizontal = 16.dp) else Modifier,
                                                thickness = 0.5.dp,
                                                color = p.s2,
                                            )
                                            Row(
                                                modifier = Modifier.fillMaxWidth()
                                                    .clickable { selectDraft(harnessInfo.id, trimmedQuery) }
                                                    .padding(horizontal = 16.dp, vertical = 12.dp),
                                                verticalAlignment = Alignment.CenterVertically,
                                                horizontalArrangement = Arrangement.spacedBy(10.dp),
                                            ) {
                                                Text(text = store.t("useCustomModel", mapOf("model" to trimmedQuery)), color = accent, fontSize = PebbleFont.body, fontWeight = FontWeight.Medium, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
                                            }
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }
            HorizontalDivider(thickness = 0.5.dp, color = p.s2)
            Column(modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 10.dp)) {
                OutlinedTextField(
                    value = searchQuery,
                    onValueChange = { searchQuery = it },
                    placeholder = { Text(text = store.t("findModelPh"), color = p.mute, fontSize = PebbleFont.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis) },
                    leadingIcon = { Icon(painter = painterResource(PebbleIcons.Search), contentDescription = store.t("search"), tint = p.mute, modifier = Modifier.size(18.dp)) },
                    trailingIcon = if (searchQuery.isNotEmpty()) {
                        {
                            IconButton(onClick = { searchQuery = "" }) {
                                Icon(painter = painterResource(PebbleIcons.Close), contentDescription = store.t("clear"), tint = p.mute, modifier = Modifier.size(16.dp))
                            }
                        }
                    } else { null },
                    singleLine = true,
                    textStyle = TextStyle(color = p.text, fontSize = PebbleFont.secondary),
                    shape = PebbleDimens.composerShape,
                    colors = pebbleFieldColors(),
                    modifier = Modifier.fillMaxWidth().testTag(searchTestTag),
                )
            }
        }
    }
}

@Composable
fun HarnessModelInputWithMenu(
    harness: String,
    model: String,
    placeholder: String,
    store: PebbleStore,
    onSelect: (harness: String, model: String) -> Unit,
    label: String? = null,
    title: String? = null,
    allowDefault: Boolean = true,
    allowFollowParent: Boolean = false,
    followParentLabel: String = "",
    followParentSub: String = "",
    accentColor: Color? = null,
) {
    val p = LocalPalette.current
    var pickerOpen by remember { mutableStateOf(false) }
    val cleanHarness = harness.trim()
    val cleanModel = model.trim()
    val isFollowing = allowFollowParent && cleanHarness.isEmpty() && cleanModel.isEmpty()
    val installed = remember(store.settings?.harnesses) { installedHarnessList(store) }
    val pickerHarnesses = remember(cleanHarness, installed, store.settings?.harnesses) {
        buildList {
            val seen = mutableSetOf<String>()
            if (cleanHarness.isNotEmpty()) {
                val matched = store.settings?.harnesses?.firstOrNull { it.id == cleanHarness }
                    ?: HarnessInfo(id = cleanHarness, label = cleanHarness, installed = true)
                if (seen.add(matched.id)) add(matched)
            }
            installed.forEach { if (seen.add(it.id)) add(it) }
            if (isEmpty()) {
                store.settings?.harnesses.orEmpty().forEach { if (seen.add(it.id)) add(it) }
            }
        }
    }
    val effectiveCatalog = if (cleanHarness.isNotEmpty()) store.models[cleanHarness].orEmpty() else emptyList()
    val names = if (cleanHarness.isNotEmpty()) store.modelNames[cleanHarness] else null
    val display = splitCompactModelDisplay(cleanModel, effectiveCatalog, cleanModel, names)
    val harnessTitle = if (cleanHarness.isEmpty()) "" else harnessLabelForSelection(cleanHarness, store)
    val resolvedDef = if (cleanHarness.isEmpty()) "" else resolveHarnessDefaultModel(cleanHarness, store.settings)
    val defaultSub = remember(resolvedDef, effectiveCatalog, names, placeholder, store.langRevision) {
        if (resolvedDef.isNotEmpty()) {
            val summary = formatCompactModelSummary(resolvedDef, effectiveCatalog, names, t = { store.t(it) })
            if (summary.isNotEmpty()) "${store.t("defaultModelLabel")} · $summary" else placeholder
        } else {
            placeholder
        }
    }
    val canClear = if (allowFollowParent) (cleanHarness.isNotEmpty() || cleanModel.isNotEmpty()) else cleanModel.isNotEmpty()
    val pickerTitle = title ?: label ?: store.t("statModel")

    LaunchedEffect(cleanHarness, store.isConnected, store.modelsGeneration) {
        if (cleanHarness.isNotEmpty() && store.isConnected && store.models[cleanHarness].isNullOrEmpty()) {
            runCatching { store.loadModels(cleanHarness) }
        }
    }

    Column(modifier = Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(4.dp)) {
        if (!label.isNullOrEmpty()) {
            Text(text = label, color = p.text2, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium)
        }
        Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
            OutlinedButton(
                onClick = { pickerOpen = true },
                shape = PebbleDimens.rowShape,
                border = BorderStroke(1.dp, p.s2),
                colors = ButtonDefaults.outlinedButtonColors(containerColor = p.s1, contentColor = p.text),
                contentPadding = PaddingValues(horizontal = 14.dp, vertical = 12.dp),
                modifier = Modifier.weight(1f).heightIn(min = 48.dp),
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    if (isFollowing) {
                        Text(
                            text = followParentLabel.ifEmpty { placeholder },
                            color = p.mute,
                            fontSize = PebbleFont.secondary,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f),
                        )
                    } else {
                        if (cleanHarness.isNotEmpty()) {
                            HarnessIcon(id = cleanHarness, size = 16.dp)
                            Text(
                                text = harnessTitle,
                                color = p.text2,
                                fontSize = PebbleFont.caption,
                                fontWeight = FontWeight.SemiBold,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                            Text(text = "·", color = p.mute, fontSize = PebbleFont.caption)
                        }
                        if (cleanModel.isNotEmpty()) {
                            Text(
                                text = display.label,
                                color = p.text,
                                fontSize = PebbleFont.secondary,
                                fontWeight = FontWeight.Medium,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f, fill = false),
                            )
                            if (!display.thinkingLevel.isNullOrEmpty()) {
                                Text(
                                    text = store.t("thinkingLevel_${display.thinkingLevel}"),
                                    color = p.mute,
                                    fontSize = PebbleFont.caption,
                                    fontWeight = FontWeight.Medium,
                                    maxLines = 1,
                                )
                            }
                            Spacer(Modifier.weight(1f))
                        } else {
                            Text(
                                text = defaultSub,
                                color = p.mute,
                                fontSize = PebbleFont.secondary,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f),
                            )
                        }
                    }
                    Icon(painter = painterResource(PebbleIcons.ExpandMore), contentDescription = store.t("optionalModels"), tint = p.mute, modifier = Modifier.size(18.dp))
                }
            }
            if (canClear) {
                IconButton(onClick = { if (allowFollowParent) onSelect("", "") else onSelect(cleanHarness, "") }) {
                    Icon(painter = painterResource(PebbleIcons.Close), contentDescription = store.t("clear"), tint = p.mute, modifier = Modifier.size(16.dp))
                }
            }
        }
    }

    if (pickerOpen) {
        ModelPickerSheet(
            store = store,
            title = pickerTitle,
            harnesses = pickerHarnesses,
            initialHarness = cleanHarness,
            currentModel = cleanModel,
            allowDefault = allowDefault,
            unifiedHarnessMode = true,
            allowFollowParent = allowFollowParent,
            followParentLabel = followParentLabel,
            followParentSub = followParentSub,
            accentColor = accentColor,
            onDismiss = { pickerOpen = false },
            onSelectHarnessModel = { nextH, nextM -> onSelect(nextH, nextM) },
        )
    }
}

@Composable private fun ModelSelectorTriggerRow(displayLabel: String, thinkingLevel: String?, placeholderText: String, hasValue: Boolean, label: String?, onOpenPicker: () -> Unit, onClear: () -> Unit, store: PebbleStore) {
    val p = LocalPalette.current
    Column(modifier = Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(4.dp)) {
        if (!label.isNullOrEmpty()) { Text(text = label, color = p.text2, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium) }
        Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
            OutlinedButton(onClick = onOpenPicker, shape = PebbleDimens.rowShape, border = BorderStroke(1.dp, p.s2), colors = ButtonDefaults.outlinedButtonColors(containerColor = p.s1, contentColor = p.text), contentPadding = PaddingValues(horizontal = 14.dp, vertical = 12.dp), modifier = Modifier.weight(1f).heightIn(min = 48.dp)) {
                Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) { if (hasValue) { Text(text = displayLabel, color = p.text, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f, fill = false)); if (!thinkingLevel.isNullOrEmpty()) { Text(text = store.t("thinkingLevel_$thinkingLevel"), color = p.mute, fontSize = PebbleFont.caption, fontWeight = FontWeight.Medium, maxLines = 1) }; Spacer(Modifier.weight(1f)) } else { Text(text = placeholderText, color = p.mute, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Normal, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f)) }; Icon(painter = painterResource(PebbleIcons.ExpandMore), contentDescription = store.t("optionalModels"), tint = p.mute, modifier = Modifier.size(18.dp)) }
            }
            if (hasValue) {
                IconButton(onClick = onClear) { Icon(painter = painterResource(PebbleIcons.Close), contentDescription = store.t("clear"), tint = p.mute, modifier = Modifier.size(16.dp)) }
            }
        }
    }
}
@Composable fun ModelInputWithMenu(value: String, placeholder: String, harness: String = "", candidates: List<String> = emptyList(), loading: Boolean = false, onLoadCandidates: (() -> Unit)? = null, onRefreshCandidates: (() -> Unit)? = onLoadCandidates, onValueChange: (String) -> Unit, store: PebbleStore, label: String? = null, title: String? = null, resolvedDefaultModel: String = "", defaultRowModel: String? = null, allowDefault: Boolean = true, accentColor: Color? = null) {
    var pickerOpen by remember { mutableStateOf(false) }; val trimmedHarness = harness.trim(); val trimmedValue = value.trim(); val effectiveCatalog = if (trimmedHarness.isNotEmpty()) { store.models[trimmedHarness] ?: candidates } else { candidates }; val names = if (trimmedHarness.isNotEmpty()) store.modelNames[trimmedHarness] else null; val display = splitCompactModelDisplay(trimmedValue, effectiveCatalog, trimmedValue, names); val trimmedDef = resolvedDefaultModel.trim(); val defaultPlaceholder = if (trimmedDef.isNotEmpty()) { val summary = formatCompactModelSummary(trimmedDef, effectiveCatalog, names, t = { store.t(it) }); if (summary.isNotEmpty()) "${store.t("defaultModelLabel")} · $summary" else placeholder } else { placeholder }; val pickerTitle = title ?: label ?: store.t("statModel"); val pickerHarnesses = remember(trimmedHarness, store.settings?.harnesses) { if (trimmedHarness.isEmpty()) { emptyList() } else { val info = store.settings?.harnesses?.firstOrNull { it.id == trimmedHarness } ?: HarnessInfo(id = trimmedHarness, label = trimmedHarness, installed = true); listOf(info) } }
    LaunchedEffect(trimmedHarness, store.isConnected, store.modelsGeneration) { if (trimmedHarness.isNotEmpty() && store.isConnected && store.models[trimmedHarness].isNullOrEmpty() && !loading) { if (onLoadCandidates != null) { onLoadCandidates() } else { runCatching { store.loadModels(trimmedHarness) } } } }; ModelSelectorTriggerRow(displayLabel = display.label, thinkingLevel = display.thinkingLevel, placeholderText = defaultPlaceholder, hasValue = trimmedValue.isNotEmpty(), label = label, onOpenPicker = { pickerOpen = true }, onClear = { onValueChange("") }, store = store); if (pickerOpen) { ModelPickerSheet(store = store, title = pickerTitle, harnesses = pickerHarnesses, initialHarness = trimmedHarness, currentModel = value, allowDefault = allowDefault, defaultModelRaw = (defaultRowModel ?: resolvedDefaultModel).trim(), accentColor = accentColor, onDismiss = { pickerOpen = false }, onSelect = { onValueChange(it) }) }
}
@Composable fun GlobalModelInputWithMenu(value: String, placeholder: String, harnesses: List<HarnessInfo>, defaultHarness: String, harnessLabel: (HarnessInfo) -> String = { it.title }, modelsByHarness: Map<String, List<String>>, loadingHarnesses: Set<String> = emptySet(), onLoadHarness: ((String) -> Unit)? = null, onRefreshHarness: ((String) -> Unit)? = null, onRefreshAll: (() -> Unit)? = null, onValueChange: (String) -> Unit, store: PebbleStore, label: String? = null, title: String? = null, allowDefault: Boolean = true, accentColor: Color? = null) {
    var pickerOpen by remember { mutableStateOf(false) }; val trimmedValue = value.trim(); val ordered = remember(harnesses, defaultHarness, modelsByHarness, store.modelsGeneration) { orderedGlobalHarnesses(harnesses, defaultHarness, modelsByHarness) }; val resolved = resolveCatalogForModel(rawModel = trimmedValue, harness = null, harnesses = ordered, models = modelsByHarness, modelNames = store.modelNames); val display = splitCompactModelDisplay(trimmedValue, resolved.catalog, trimmedValue, resolved.displayNames); val pickerTitle = title ?: label ?: store.t("statModel"); LaunchedEffect(defaultHarness, trimmedValue, store.isConnected, store.modelsGeneration) { if (!store.isConnected) return@LaunchedEffect; suspend fun loadIfNeeded(id: String) { if (id.isEmpty() || !modelsByHarness[id].isNullOrEmpty() || id in loadingHarnesses) return; if (onLoadHarness != null) { onLoadHarness(id) } else { runCatching { store.loadModels(id) } } }; val primaryId = defaultHarness.ifEmpty { ordered.firstOrNull()?.id.orEmpty() }; loadIfNeeded(primaryId); if (trimmedValue.isNotEmpty()) { ordered.forEach { h -> loadIfNeeded(h.id) } } }
    ModelSelectorTriggerRow(displayLabel = display.label, thinkingLevel = display.thinkingLevel, placeholderText = placeholder, hasValue = trimmedValue.isNotEmpty(), label = label, onOpenPicker = { pickerOpen = true }, onClear = { onValueChange("") }, store = store); if (pickerOpen) { ModelPickerSheet(store = store, title = pickerTitle, harnesses = ordered, initialHarness = resolved.matchedHarnessId ?: defaultHarness, currentModel = value, allowDefault = allowDefault, defaultModelRaw = "", accentColor = accentColor, onDismiss = { pickerOpen = false }, onSelect = { onValueChange(it) }) }
}
