package ai.pebble.android.ui.settings
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement; import androidx.compose.foundation.layout.Box; import androidx.compose.foundation.layout.Column; import androidx.compose.foundation.layout.PaddingValues; import androidx.compose.foundation.layout.Row; import androidx.compose.foundation.layout.Spacer; import androidx.compose.foundation.layout.fillMaxWidth; import androidx.compose.foundation.layout.height; import androidx.compose.foundation.layout.heightIn; import androidx.compose.foundation.layout.imePadding; import androidx.compose.foundation.layout.navigationBarsPadding; import androidx.compose.foundation.layout.padding; import androidx.compose.foundation.layout.size; import androidx.compose.foundation.layout.width; import androidx.compose.foundation.lazy.LazyColumn; import androidx.compose.foundation.lazy.itemsIndexed; import androidx.compose.foundation.lazy.rememberLazyListState; import androidx.compose.foundation.shape.CircleShape; import androidx.compose.foundation.shape.RoundedCornerShape; import androidx.compose.material3.ButtonDefaults; import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu; import androidx.compose.material3.DropdownMenuItem; import androidx.compose.material3.ExperimentalMaterial3Api; import androidx.compose.material3.FilledTonalButton; import androidx.compose.material3.HorizontalDivider; import androidx.compose.material3.Icon; import androidx.compose.material3.IconButton; import androidx.compose.material3.ModalBottomSheet; import androidx.compose.material3.OutlinedButton; import androidx.compose.material3.OutlinedTextField; import androidx.compose.material3.Surface; import androidx.compose.material3.Text; import androidx.compose.material3.TextButton; import androidx.compose.material3.rememberModalBottomSheetState; import androidx.compose.runtime.Composable; import androidx.compose.runtime.Immutable; import androidx.compose.runtime.LaunchedEffect; import androidx.compose.runtime.derivedStateOf; import androidx.compose.runtime.getValue; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.remember; import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue; import androidx.compose.ui.Alignment; import androidx.compose.ui.ExperimentalComposeUiApi; import androidx.compose.ui.Modifier; import androidx.compose.ui.graphics.Color; import androidx.compose.ui.graphics.Shape; import androidx.compose.ui.platform.testTag; import androidx.compose.ui.res.painterResource; import androidx.compose.ui.semantics.semantics; import androidx.compose.ui.semantics.testTagsAsResourceId; import androidx.compose.ui.text.TextStyle; import androidx.compose.ui.text.font.FontWeight; import androidx.compose.ui.text.style.TextAlign; import androidx.compose.ui.text.style.TextOverflow; import androidx.compose.ui.unit.dp; import ai.pebble.android.data.GroupedModel; import ai.pebble.android.data.HarnessInfo; import ai.pebble.android.data.ModelCatalogRow; import ai.pebble.android.data.ModelVariant; import ai.pebble.android.data.PebbleStore; import ai.pebble.android.data.errText; import ai.pebble.android.data.formatCompactModelSummary; import ai.pebble.android.data.formatModelDisplayName; import ai.pebble.android.data.getModelCatalogIndex; import ai.pebble.android.data.pickModelVariant; import ai.pebble.android.data.resolveCatalogForModel
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.semantics.stateDescription
import ai.pebble.android.data.ModelCatalogIndex
import ai.pebble.android.data.asciiLowercase
import ai.pebble.android.data.formatCompactModelLabelWithLogo
import ai.pebble.android.data.resolveActiveThinkingMatch
import ai.pebble.android.data.resolveHarnessDefaultModel; import ai.pebble.android.data.splitCompactModelDisplay; import ai.pebble.android.data.splitModelRoutePrefix; import ai.pebble.android.ui.theme.HarnessIcon; import ai.pebble.android.ui.theme.LoadingContent; import ai.pebble.android.ui.theme.LocalPalette; import ai.pebble.android.ui.theme.PebbleDimens; import ai.pebble.android.ui.theme.PebbleFont; import ai.pebble.android.ui.theme.PebbleIcons; import ai.pebble.android.ui.theme.ScrollEdgeDivider; import ai.pebble.android.ui.theme.StatusTextBanner; import ai.pebble.android.ui.theme.pebbleFieldColors; import java.util.Locale; import kotlinx.coroutines.launch; fun settingsHarnessList(store: PebbleStore): List<HarnessInfo> { val list = store.settings?.harnesses.orEmpty(); return list.ifEmpty { listOf("opencode", "codebuddy", "qoder", "codex", "claude", "grok", "trae", "pi", "dsh", "agy", "copilot", "kimi", "qwen", "minimax").map { HarnessInfo(id = it, label = it) } } }
fun installedHarnessList(store: PebbleStore): List<HarnessInfo> = store.settings?.harnesses.orEmpty().filter { it.isAvailableInMesh }; fun harnessLabelForSelection(id: String, store: PebbleStore): String { if (id.isEmpty()) return store.t("notInstalled"); val h = store.settings?.harnesses?.firstOrNull { it.id == id }; val title = h?.title ?: id; return if (h?.isAvailableInMesh == true) title else "$title (${store.t("notInstalled")})" }; fun harnessDisplayLabel(h: HarnessInfo, store: PebbleStore): String = h.title; fun harnessDisplayLabel(rawId: String?, store: PebbleStore): String { val key = rawId?.trim().orEmpty(); if (key.isEmpty()) return ""; return store.settings?.harnesses?.firstOrNull { it.id == key }?.title ?: key }; fun orderedGlobalHarnesses(harnesses: List<HarnessInfo>, defaultHarness: String, models: Map<String, List<String>>): List<HarnessInfo> = buildList { val seen = mutableSetOf<String>(); val anyInstalled = harnesses.any { it.isAvailableInMesh }; fun addUnique(h: HarnessInfo) { if (seen.add(h.id)) add(h) }; harnesses.firstOrNull { it.id == defaultHarness && (!anyInstalled || it.isAvailableInMesh) }?.let(::addUnique); harnesses.filter { !anyInstalled || it.isAvailableInMesh }.forEach(::addUnique); harnesses.filter { !anyInstalled || (it.isAvailableInMesh && !models[it.id].isNullOrEmpty()) }.forEach(::addUnique) }; val MEMORY_KINDS = listOf("fact", "preference", "rule", "lesson", "decision", "reference", "profile", "procedure", "episode")
fun localizedMemoryKind(raw: String?, store: PebbleStore): String {
    val k = raw.orEmpty().trim()
    return when (k) {
        "fact" -> store.t("kindFact"); "preference" -> store.t("kindPreference"); "rule" -> store.t("kindRule"); "lesson" -> store.t("kindLesson"); "decision" -> store.t("kindDecision"); "reference" -> store.t("kindReference"); "profile" -> store.t("kindProfile"); "procedure" -> store.t("kindProcedure")
        "episode" -> store.t("kindEpisode")
        else -> k.ifEmpty { "memory" }
    }
}
@Immutable
internal data class HarnessCatalogSnapshot(
    val harnessInfo: HarnessInfo,
    val cachedModels: List<String>?,
    val harnessNames: Map<String, String>?,
    val index: ModelCatalogIndex,
)

@Immutable
internal data class HarnessDefaultSummary(
    val trimmedDef: String,
    val defaultSubDisplay: String,
)

@Immutable
internal data class HarnessPickerSection(
    val harnessInfo: HarnessInfo,
    val isPrimary: Boolean,
    val isActiveHarness: Boolean,
    val isExpanded: Boolean,
    val isLoading: Boolean,
    val hasBody: Boolean,
    val countText: String,
    val defaultSubDisplay: String,
    val showDefaultRow: Boolean,
    val showLoadingRow: Boolean,
    val showEmptyRow: Boolean,
    val showCustomRow: Boolean,
    val filteredRows: List<ModelCatalogRow>,
    val selectedGroupId: String?,
    val bodyRowCount: Int,
    val mainOffset: Int,
    val customIdx: Int,
    val defaultItemIndex: Int?,
    val firstModelItemIndex: Int?,
)

internal fun buildHarnessPickerSections(
    catalogs: List<HarnessCatalogSnapshot>,
    defaults: List<HarnessDefaultSummary>,
    trimmedQuery: String,
    lowerQuery: String,
    expandedHarnesses: Set<String>,
    loadingHarnesses: Set<String>,
    draftHarness: String,
    draftModel: String,
    allowDefault: Boolean,
    unifiedHarnessMode: Boolean,
    inAnyCatalog: Boolean,
    matchesAnyExactCatalog: Boolean,
    defaultLabel: String,
    loadingLabel: String,
    startItemIndex: Int,
): List<HarnessPickerSection> {
    if (catalogs.isEmpty()) return emptyList()
    val out = ArrayList<HarnessPickerSection>(catalogs.size)
    val singleHarness = catalogs.size == 1
    var cursor = startItemIndex
    for (hIndex in 0 until catalogs.size) {
        val snap = catalogs[hIndex]
        val harnessInfo = snap.harnessInfo
        val isPrimary = hIndex == 0
        val isActiveHarness = harnessInfo.id == draftHarness
        val index = snap.index
        val isLoading = harnessInfo.id in loadingHarnesses
        val defSummary = if (hIndex < defaults.size) defaults[hIndex] else HarnessDefaultSummary("", "")
        val trimmedDef = defSummary.trimmedDef
        val defaultSubDisplay = defSummary.defaultSubDisplay

        // Fast path: when there is no search query and the harness is collapsed,
        // skip allocating custom rows and skip filtering completely.
        val expandedByUserOrSingle = singleHarness || harnessInfo.id in expandedHarnesses
        val skipCollapsedWork = lowerQuery.isEmpty() && !expandedByUserOrSingle

        val filteredRows: List<ModelCatalogRow> = if (skipCollapsedWork) {
            emptyList()
        } else {
            val showCustomSaved = if (unifiedHarnessMode) {
                isActiveHarness && draftModel.isNotEmpty() && index.match(draftModel) == null
            } else {
                isPrimary && draftModel.isNotEmpty() && !inAnyCatalog
            }
            if (lowerQuery.isEmpty()) {
                if (showCustomSaved) {
                    val displayName = formatModelDisplayName(draftModel, snap.harnessNames)
                    val routePrefix = splitModelRoutePrefix(draftModel).first
                    val customRow = ModelCatalogRow(
                        group = GroupedModel(
                            id = draftModel,
                            hasVariants = false,
                            variants = listOf(ModelVariant(level = "", modelId = draftModel)),
                            defaultModelId = draftModel,
                        ),
                        displayName = displayName,
                        routePrefix = routePrefix,
                        searchHaystack = asciiLowercase("$draftModel\n$displayName"),
                    )
                    ArrayList<ModelCatalogRow>(index.rows.size + 1).apply {
                        add(customRow)
                        addAll(index.rows)
                    }
                } else {
                    index.rows
                }
            } else {
                val matchedCatalogRows = index.filterRows(lowerQuery)
                if (showCustomSaved) {
                    val displayName = formatModelDisplayName(draftModel, snap.harnessNames)
                    val haystack = asciiLowercase("$draftModel\n$displayName")
                    if (haystack.contains(lowerQuery)) {
                        val routePrefix = splitModelRoutePrefix(draftModel).first
                        val customRow = ModelCatalogRow(
                            group = GroupedModel(
                                id = draftModel,
                                hasVariants = false,
                                variants = listOf(ModelVariant(level = "", modelId = draftModel)),
                                defaultModelId = draftModel,
                            ),
                            displayName = displayName,
                            routePrefix = routePrefix,
                            searchHaystack = haystack,
                        )
                        ArrayList<ModelCatalogRow>(matchedCatalogRows.size + 1).apply {
                            add(customRow)
                            addAll(matchedCatalogRows)
                        }
                    } else {
                        matchedCatalogRows
                    }
                } else {
                    matchedCatalogRows
                }
            }
        }

        val autoExpandForSearch = lowerQuery.isNotEmpty() && filteredRows.isNotEmpty()
        val isExpanded = expandedByUserOrSingle || autoExpandForSearch
        val showDefaultRow = isExpanded && allowDefault && (unifiedHarnessMode || isPrimary) && (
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
        val showCustomRow = isExpanded && isTargetForCustom &&
            trimmedQuery.isNotEmpty() &&
            !matchesAnyExactCatalog &&
            draftModel != trimmedQuery
        val showLoadingRow = isExpanded && isLoading && filteredRows.isEmpty()
        val showEmptyRow = isExpanded && !showLoadingRow && filteredRows.isEmpty() &&
            (!showDefaultRow || snap.cachedModels.isNullOrEmpty())
        val mainOffset = if (showDefaultRow) 1 else 0
        val mainCount = if (showLoadingRow || showEmptyRow) 1 else filteredRows.size
        val customIdx = mainOffset + mainCount
        val bodyRowCount = (if (showDefaultRow) 1 else 0) +
            (if (showLoadingRow || showEmptyRow) 1 else filteredRows.size) +
            (if (showCustomRow) 1 else 0)
        val hasBody = isExpanded && bodyRowCount > 0
        val countText = when {
            isLoading && snap.cachedModels == null -> loadingLabel
            snap.cachedModels != null && trimmedQuery.isNotEmpty() -> "${filteredRows.size}"
            snap.cachedModels != null -> "${index.rows.size}"
            else -> ""
        }
        val selectedGroupId = if (!isExpanded) {
            null
        } else if (unifiedHarnessMode) {
            if (isActiveHarness) index.selectedGroupId(draftModel) else null
        } else {
            if (singleHarness || isActiveHarness) index.selectedGroupId(draftModel) else null
        }

        if (hIndex > 0) cursor += 1 // spacer
        cursor += 1 // header
        var defaultItemIndex: Int? = null
        var firstModelItemIndex: Int? = null
        if (isExpanded) {
            if (showDefaultRow) {
                defaultItemIndex = cursor
                cursor += 1
            }
            if (showLoadingRow || showEmptyRow) {
                cursor += 1
            } else {
                if (filteredRows.isNotEmpty()) {
                    firstModelItemIndex = cursor
                    cursor += filteredRows.size
                }
            }
            if (showCustomRow) {
                cursor += 1
            }
        }

        out.add(
            HarnessPickerSection(
                harnessInfo = harnessInfo,
                isPrimary = isPrimary,
                isActiveHarness = isActiveHarness,
                isExpanded = isExpanded,
                isLoading = isLoading,
                hasBody = hasBody,
                countText = countText,
                defaultSubDisplay = defaultSubDisplay,
                showDefaultRow = showDefaultRow,
                showLoadingRow = showLoadingRow,
                showEmptyRow = showEmptyRow,
                showCustomRow = showCustomRow,
                filteredRows = filteredRows,
                selectedGroupId = selectedGroupId,
                bodyRowCount = bodyRowCount,
                mainOffset = mainOffset,
                customIdx = customIdx,
                defaultItemIndex = defaultItemIndex,
                firstModelItemIndex = firstModelItemIndex,
            ),
        )
    }
    return out
}

internal fun computeSelectedModelScrollIndex(
    sections: List<HarnessPickerSection>,
    allowFollowParent: Boolean,
    followParentItemIndex: Int?,
    unifiedHarnessMode: Boolean,
    draftHarness: String,
    draftModel: String,
): Int? {
    val cleanHarness = draftHarness.trim()
    val cleanModel = draftModel.trim()
    if (allowFollowParent && cleanHarness.isEmpty() && cleanModel.isEmpty()) {
        return followParentItemIndex
    }
    for (i in 0 until sections.size) {
        val sec = sections[i]
        if (!sec.isExpanded) continue
        if (cleanModel.isEmpty()) {
            val defaultSelected = if (unifiedHarnessMode) sec.isActiveHarness else true
            if (defaultSelected && sec.defaultItemIndex != null) {
                return sec.defaultItemIndex
            }
        } else {
            val selGroup = sec.selectedGroupId ?: continue
            val firstIdx = sec.firstModelItemIndex ?: continue
            val rows = sec.filteredRows
            for (r in 0 until rows.size) {
                if (rows[r].group.id == selGroup) {
                    return firstIdx + r
                }
            }
        }
    }
    return null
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
    var userTouchedDraft by remember { mutableStateOf(false) }
    var expandedHarnesses by remember { mutableStateOf(if (startHarness.isNotEmpty()) setOf(startHarness) else emptySet()) }
    var searchQuery by remember { mutableStateOf("") }
    var loadingHarnesses by remember { mutableStateOf(setOf<String>()) }
    var err by remember { mutableStateOf("") }
    var thinkingMenuOpen by remember { mutableStateOf(false) }

    LaunchedEffect(startHarness, initialTrimmed) {
        if (!userTouchedDraft) {
            if (draftHarness != startHarness || draftModel != initialTrimmed) {
                draftHarness = startHarness
                draftModel = initialTrimmed
                if (startHarness.isNotEmpty()) {
                    expandedHarnesses = setOf(startHarness)
                }
            }
        }
    }

    fun selectDraft(nextHarness: String, nextModel: String) {
        userTouchedDraft = true
        thinkingMenuOpen = false
        val cleanH = nextHarness.trim()
        val cleanM = nextModel.trim()
        draftHarness = cleanH
        draftModel = cleanM
        onDraftChange?.invoke(cleanH, cleanM)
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

    val activeThinkingMatch = remember(orderedHarnesses, draftHarness, draftModel, allowDefault, unifiedHarnessMode, defaultModelRaw, store.settings, store.modelsGeneration) {
        resolveActiveThinkingMatch(
            draftHarness = draftHarness,
            draftModel = draftModel,
            orderedHarnesses = orderedHarnesses,
            allowDefault = allowDefault,
            unifiedHarnessMode = unifiedHarnessMode,
            defaultModelRaw = defaultModelRaw,
            settings = store.settings,
            catalogIndexFor = { hId -> getModelCatalogIndex(store.models[hId], store.modelNames[hId]) },
        )
    }
    LaunchedEffect(activeThinkingMatch) {
        if (activeThinkingMatch == null && thinkingMenuOpen) {
            thinkingMenuOpen = false
        }
    }
    fun thinkingLabel(level: String): String = if (level.isEmpty()) store.t("defaultModelLabel") else ai.pebble.android.data.formatThinkingLevelLabel(level, translate = store::t)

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
            val lowerQuery = remember(trimmedQuery) { asciiLowercase(trimmedQuery) }
            val cleanDraftModel = draftModel.trim()
            val cleanDraftHarness = draftHarness.trim()
            val harnessCatalogs = remember(orderedHarnesses, store.modelsGeneration) {
                orderedHarnesses.map { harnessInfo ->
                    val cachedModels = store.models[harnessInfo.id]
                    val harnessNames = store.modelNames[harnessInfo.id]
                    HarnessCatalogSnapshot(
                        harnessInfo = harnessInfo,
                        cachedModels = cachedModels,
                        harnessNames = harnessNames,
                        index = getModelCatalogIndex(cachedModels, harnessNames),
                    )
                }
            }
            val harnessDefaults = remember(harnessCatalogs, unifiedHarnessMode, defaultModelRaw, store.settings, store.langRevision) {
                harnessCatalogs.map { snap ->
                    val trimmedDef = if (unifiedHarnessMode) {
                        resolveHarnessDefaultModel(snap.harnessInfo.id, store.settings)
                    } else {
                        defaultModelRaw.trim()
                    }
                    val defaultSubDisplay = if (trimmedDef.isNotEmpty()) {
                        formatCompactModelSummary(trimmedDef, snap.cachedModels, snap.harnessNames, t = { store.t(it) })
                    } else {
                        ""
                    }
                    HarnessDefaultSummary(trimmedDef = trimmedDef, defaultSubDisplay = defaultSubDisplay)
                }
            }
            val inAnyCatalog = remember(harnessCatalogs, cleanDraftModel) {
                cleanDraftModel.isNotEmpty() && harnessCatalogs.any { it.index.match(cleanDraftModel) != null }
            }
            val matchesAnyExactCatalog = remember(harnessCatalogs, lowerQuery) {
                lowerQuery.isNotEmpty() && harnessCatalogs.any { it.index.matchesExact(lowerQuery) }
            }
            val hasHeaderOptions = activeThinkingMatch != null || headerOptions != null
            val showFollowParentRow = allowFollowParent && followParentLabel.isNotEmpty() && (
                trimmedQuery.isEmpty() ||
                    followParentLabel.contains(trimmedQuery, ignoreCase = true) ||
                    followParentSub.contains(trimmedQuery, ignoreCase = true)
                )
            val followParentItemIndex = if (showFollowParentRow) (if (hasHeaderOptions) 1 else 0) else null
            val sectionsStartItemIndex = (if (hasHeaderOptions) 1 else 0) + (if (showFollowParentRow) 1 else 0)
            val defaultLabel = store.t("defaultModelLabel")
            val loadingLabel = store.t("loading")
            val sections = remember(
                harnessCatalogs,
                harnessDefaults,
                trimmedQuery,
                lowerQuery,
                expandedHarnesses,
                loadingHarnesses,
                cleanDraftHarness,
                cleanDraftModel,
                allowDefault,
                unifiedHarnessMode,
                inAnyCatalog,
                matchesAnyExactCatalog,
                defaultLabel,
                loadingLabel,
                sectionsStartItemIndex,
            ) {
                buildHarnessPickerSections(
                    catalogs = harnessCatalogs,
                    defaults = harnessDefaults,
                    trimmedQuery = trimmedQuery,
                    lowerQuery = lowerQuery,
                    expandedHarnesses = expandedHarnesses,
                    loadingHarnesses = loadingHarnesses,
                    draftHarness = cleanDraftHarness,
                    draftModel = cleanDraftModel,
                    allowDefault = allowDefault,
                    unifiedHarnessMode = unifiedHarnessMode,
                    inAnyCatalog = inAnyCatalog,
                    matchesAnyExactCatalog = matchesAnyExactCatalog,
                    defaultLabel = defaultLabel,
                    loadingLabel = loadingLabel,
                    startItemIndex = sectionsStartItemIndex,
                )
            }
            val selectedScrollIndex = remember(
                sections,
                allowFollowParent,
                followParentItemIndex,
                unifiedHarnessMode,
                cleanDraftHarness,
                cleanDraftModel,
            ) {
                computeSelectedModelScrollIndex(
                    sections = sections,
                    allowFollowParent = allowFollowParent,
                    followParentItemIndex = followParentItemIndex,
                    unifiedHarnessMode = unifiedHarnessMode,
                    draftHarness = cleanDraftHarness,
                    draftModel = cleanDraftModel,
                )
            }
            var didInitialAutoScroll by remember { mutableStateOf(false) }
            LaunchedEffect(didInitialAutoScroll, selectedScrollIndex, userTouchedDraft, trimmedQuery) {
                if (!didInitialAutoScroll && !userTouchedDraft && trimmedQuery.isEmpty() && selectedScrollIndex != null) {
                    didInitialAutoScroll = true
                    if (selectedScrollIndex > 0) {
                        listState.scrollToItem(index = selectedScrollIndex, scrollOffset = -96)
                    }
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
                if (hasHeaderOptions) {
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
                                                            onClick = { selectDraft(draftHarness, variant.modelId) },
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

                if (showFollowParentRow) {
                    item(key = "follow_parent") {
                        val isFollowingSelected = cleanDraftHarness.isEmpty() && cleanDraftModel.isEmpty()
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

                if (sections.isEmpty()) {
                    item(key = "empty_harnesses") {
                        Surface(color = p.card, shape = PebbleDimens.cardShape, modifier = Modifier.fillMaxWidth()) {
                            Column(modifier = Modifier.fillMaxWidth()) {
                                var hasPrev = false
                                if (allowDefault) {
                                    val defaultSelected = cleanDraftModel.isEmpty()
                                    Row(
                                        modifier = Modifier.fillMaxWidth()
                                            .clickable { selectDraft(draftHarness, "") }
                                            .padding(horizontal = 16.dp, vertical = 12.dp),
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                                    ) {
                                        Text(text = defaultLabel, color = p.text, fontSize = PebbleFont.body, fontWeight = if (defaultSelected) FontWeight.SemiBold else FontWeight.Normal, modifier = Modifier.weight(1f))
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
                    sections.forEachIndexed { hIndex, section ->
                        val harnessInfo = section.harnessInfo
                        val isActiveHarness = section.isActiveHarness
                        val isExpanded = section.isExpanded
                        val isLoading = section.isLoading
                        val hasBody = section.hasBody
                        val countText = section.countText
                        val defaultSubDisplay = section.defaultSubDisplay
                        val showDefaultRow = section.showDefaultRow
                        val showLoadingRow = section.showLoadingRow
                        val showEmptyRow = section.showEmptyRow
                        val showCustomRow = section.showCustomRow
                        val filteredRows = section.filteredRows
                        val selectedGroupId = section.selectedGroupId
                        val bodyRowCount = section.bodyRowCount
                        val mainOffset = section.mainOffset
                        val customIdx = section.customIdx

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
                                        if (sections.size > 1) {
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
                                    if (sections.size > 1) {
                                        Icon(painter = painterResource(if (isExpanded) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore), contentDescription = null, tint = p.mute, modifier = Modifier.size(18.dp))
                                    }
                                }
                            }
                        }

                        if (isExpanded) {
                            val defaultIdx = 0
                            fun shapeForBodyRow(rowIdx: Int): Shape =
                                if (rowIdx == bodyRowCount - 1) cardBottomShape else cardMiddleShape

                            if (showDefaultRow) {
                                item(key = "def_${harnessInfo.id}") {
                                    val defaultSelected = if (unifiedHarnessMode) (isActiveHarness && cleanDraftModel.isEmpty()) else cleanDraftModel.isEmpty()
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
                                                Text(text = loadingLabel, color = p.mute, fontSize = PebbleFont.secondary)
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
    val compact = LocalConfiguration.current.screenWidthDp < 600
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
    val display = remember(cleanModel, effectiveCatalog, names, store.modelsGeneration) {
        splitCompactModelDisplay(cleanModel, effectiveCatalog, cleanModel, names)
    }
    val harnessTitle = remember(cleanHarness, store.settings?.harnesses, store.langRevision) {
        if (cleanHarness.isEmpty()) "" else harnessLabelForSelection(cleanHarness, store)
    }
    val resolvedDef = remember(cleanHarness, store.settings) {
        if (cleanHarness.isEmpty()) "" else resolveHarnessDefaultModel(cleanHarness, store.settings)
    }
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
            val shownModelLabel = remember(display.label, cleanHarness, compact) {
                if (compact) formatCompactModelLabelWithLogo(display.label, harnessId = cleanHarness) else display.label
            }
            OutlinedButton(
                onClick = { pickerOpen = true },
                shape = PebbleDimens.rowShape,
                border = BorderStroke(1.dp, p.s2),
                colors = ButtonDefaults.outlinedButtonColors(containerColor = p.s1, contentColor = p.text),
                contentPadding = PaddingValues(horizontal = 14.dp, vertical = 12.dp),
                modifier = Modifier
                    .weight(1f)
                    .heightIn(min = 48.dp)
                    .semantics {
                        if (!isFollowing && cleanModel.isNotEmpty()) {
                            stateDescription = if (harnessTitle.isNotEmpty()) "$harnessTitle · ${display.label}" else display.label
                        }
                    },
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    if (isFollowing) {
                        val followingText = when {
                            followParentLabel == store.t("followGlobalDefault") && followParentSub.isNotEmpty() ->
                                store.t("followGlobalCurrent", mapOf("current" to followParentSub))
                            followParentLabel.isNotEmpty() && followParentSub.isNotEmpty() ->
                                "$followParentLabel · $followParentSub"
                            followParentLabel.isNotEmpty() -> followParentLabel
                            else -> placeholder
                        }
                        Text(
                            text = followingText,
                            color = p.text2,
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
                                text = shownModelLabel,
                                color = p.text,
                                fontSize = PebbleFont.secondary,
                                fontWeight = FontWeight.Medium,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f, fill = false),
                            )
                            if (!display.thinkingLevel.isNullOrEmpty()) {
                                Text(
                                    text = ai.pebble.android.data.formatThinkingLevelLabel(display.thinkingLevel, translate = store::t),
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
                Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) { if (hasValue) { Text(text = displayLabel, color = p.text, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f, fill = false)); if (!thinkingLevel.isNullOrEmpty()) { Text(text = ai.pebble.android.data.formatThinkingLevelLabel(thinkingLevel, translate = store::t), color = p.mute, fontSize = PebbleFont.caption, fontWeight = FontWeight.Medium, maxLines = 1) }; Spacer(Modifier.weight(1f)) } else { Text(text = placeholderText, color = p.mute, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Normal, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f)) }; Icon(painter = painterResource(PebbleIcons.ExpandMore), contentDescription = store.t("optionalModels"), tint = p.mute, modifier = Modifier.size(18.dp)) }
            }
            if (hasValue) {
                IconButton(onClick = onClear) { Icon(painter = painterResource(PebbleIcons.Close), contentDescription = store.t("clear"), tint = p.mute, modifier = Modifier.size(16.dp)) }
            }
        }
    }
}
@Composable fun ModelInputWithMenu(value: String, placeholder: String, harness: String = "", candidates: List<String> = emptyList(), loading: Boolean = false, onLoadCandidates: (() -> Unit)? = null, onRefreshCandidates: (() -> Unit)? = onLoadCandidates, onValueChange: (String) -> Unit, store: PebbleStore, label: String? = null, title: String? = null, resolvedDefaultModel: String = "", defaultRowModel: String? = null, allowDefault: Boolean = true, accentColor: Color? = null) {
    var pickerOpen by remember { mutableStateOf(false) }
    val trimmedHarness = harness.trim()
    val trimmedValue = value.trim()
    val effectiveCatalog = if (trimmedHarness.isNotEmpty()) { store.models[trimmedHarness]?.takeIf { it.isNotEmpty() } ?: candidates } else { candidates }
    val names = if (trimmedHarness.isNotEmpty()) store.modelNames[trimmedHarness] else null
    val display = remember(trimmedValue, effectiveCatalog, names, store.modelsGeneration) { splitCompactModelDisplay(trimmedValue, effectiveCatalog, trimmedValue, names) }
    val trimmedDef = resolvedDefaultModel.trim()
    val defaultPlaceholder = remember(trimmedDef, effectiveCatalog, names, placeholder, store.langRevision, store.modelsGeneration) {
        if (trimmedDef.isNotEmpty()) {
            val summary = formatCompactModelSummary(trimmedDef, effectiveCatalog, names, t = { store.t(it) })
            if (summary.isNotEmpty()) "${store.t("defaultModelLabel")} · $summary" else placeholder
        } else {
            placeholder
        }
    }
    val pickerTitle = title ?: label ?: store.t("statModel")
    val pickerHarnesses = remember(trimmedHarness, store.settings?.harnesses) { if (trimmedHarness.isEmpty()) { emptyList() } else { val info = store.settings?.harnesses?.firstOrNull { it.id == trimmedHarness } ?: HarnessInfo(id = trimmedHarness, label = trimmedHarness, installed = true); listOf(info) } }
    LaunchedEffect(trimmedHarness, store.isConnected, store.modelsGeneration) { if (trimmedHarness.isNotEmpty() && store.isConnected && store.models[trimmedHarness].isNullOrEmpty() && !loading) { if (onLoadCandidates != null) { onLoadCandidates() } else { runCatching { store.loadModels(trimmedHarness) } } } }
    ModelSelectorTriggerRow(displayLabel = display.label, thinkingLevel = display.thinkingLevel, placeholderText = defaultPlaceholder, hasValue = trimmedValue.isNotEmpty(), label = label, onOpenPicker = { pickerOpen = true }, onClear = { onValueChange("") }, store = store)
    if (pickerOpen) { ModelPickerSheet(store = store, title = pickerTitle, harnesses = pickerHarnesses, initialHarness = trimmedHarness, currentModel = trimmedValue, allowDefault = allowDefault, defaultModelRaw = (defaultRowModel ?: resolvedDefaultModel).trim(), accentColor = accentColor, onDismiss = { pickerOpen = false }, onSelect = { onValueChange(it) }) }
}
@Composable fun GlobalModelInputWithMenu(value: String, placeholder: String, harnesses: List<HarnessInfo>, defaultHarness: String, harnessLabel: (HarnessInfo) -> String = { it.title }, modelsByHarness: Map<String, List<String>>, loadingHarnesses: Set<String> = emptySet(), onLoadHarness: ((String) -> Unit)? = null, onRefreshHarness: ((String) -> Unit)? = null, onRefreshAll: (() -> Unit)? = null, onValueChange: (String) -> Unit, store: PebbleStore, label: String? = null, title: String? = null, allowDefault: Boolean = true, accentColor: Color? = null) {
    var pickerOpen by remember { mutableStateOf(false) }
    val trimmedValue = value.trim()
    val trimmedDefaultHarness = defaultHarness.trim()
    val ordered = remember(harnesses, trimmedDefaultHarness, modelsByHarness, store.modelsGeneration) { orderedGlobalHarnesses(harnesses, trimmedDefaultHarness, modelsByHarness) }
    val resolved = remember(trimmedValue, ordered, modelsByHarness, store.modelsGeneration) { resolveCatalogForModel(rawModel = trimmedValue, harness = null, harnesses = ordered, models = modelsByHarness, modelNames = store.modelNames) }
    val display = remember(trimmedValue, resolved, store.modelsGeneration) { splitCompactModelDisplay(trimmedValue, resolved.catalog, trimmedValue, resolved.displayNames) }
    val pickerTitle = title ?: label ?: store.t("statModel")
    LaunchedEffect(trimmedDefaultHarness, trimmedValue, store.isConnected, store.modelsGeneration) { if (!store.isConnected) return@LaunchedEffect; suspend fun loadIfNeeded(id: String) { if (id.isEmpty() || !modelsByHarness[id].isNullOrEmpty() || id in loadingHarnesses) return; if (onLoadHarness != null) { onLoadHarness(id) } else { runCatching { store.loadModels(id) } } }; val primaryId = trimmedDefaultHarness.ifEmpty { ordered.firstOrNull()?.id.orEmpty() }; loadIfNeeded(primaryId); if (trimmedValue.isNotEmpty()) { ordered.forEach { h -> loadIfNeeded(h.id) } } }
    ModelSelectorTriggerRow(displayLabel = display.label, thinkingLevel = display.thinkingLevel, placeholderText = placeholder, hasValue = trimmedValue.isNotEmpty(), label = label, onOpenPicker = { pickerOpen = true }, onClear = { onValueChange("") }, store = store)
    if (pickerOpen) { ModelPickerSheet(store = store, title = pickerTitle, harnesses = ordered, initialHarness = resolved.matchedHarnessId ?: trimmedDefaultHarness, currentModel = trimmedValue, allowDefault = allowDefault, defaultModelRaw = "", accentColor = accentColor, onDismiss = { pickerOpen = false }, onSelect = { onValueChange(it) }) }
}
