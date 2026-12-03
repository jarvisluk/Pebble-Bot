package ai.pebble.android.ui.settings

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.SwitchDefaults
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.ExperimentalComposeUiApi
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.testTagsAsResourceId
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.GroupedModel
import ai.pebble.android.data.HarnessInfo
import ai.pebble.android.data.ModelVariant
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.errText
import ai.pebble.android.data.findGroupedModel
import ai.pebble.android.data.formatCompactModelSummary
import ai.pebble.android.data.groupModelVariants
import ai.pebble.android.data.pickModelVariant
import ai.pebble.android.data.resolveCatalogForModel
import ai.pebble.android.data.resolveGroupDisplayName
import ai.pebble.android.data.splitCompactModelDisplay
import ai.pebble.android.data.splitModelRoutePrefix
import ai.pebble.android.ui.theme.HarnessIcon
import ai.pebble.android.ui.theme.LoadingContent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.ScrollEdgeDivider
import ai.pebble.android.ui.theme.StatusTextBanner
import ai.pebble.android.ui.theme.pebbleFieldColors
import kotlinx.coroutines.launch

fun settingsHarnessList(store: PebbleStore): List<HarnessInfo> {
    val list = store.settings?.harnesses.orEmpty()
    return list.ifEmpty {
        listOf("opencode", "codebuddy", "qoder", "codex", "claude", "grok", "trae", "pi", "dsh", "agy")
            .map { HarnessInfo(id = it, label = it) }
    }
}

fun installedHarnessList(store: PebbleStore): List<HarnessInfo> =
    store.settings?.harnesses.orEmpty().filter { it.installed == true }

fun harnessLabelForSelection(id: String, store: PebbleStore): String {
    if (id.isEmpty()) return store.t("notInstalled")
    val h = store.settings?.harnesses?.firstOrNull { it.id == id }
    val title = h?.title ?: id
    return if (h?.installed == true) title else "$title (${store.t("notInstalled")})"
}

fun harnessDisplayLabel(h: HarnessInfo, store: PebbleStore): String = h.title

fun orderedGlobalHarnesses(
    harnesses: List<HarnessInfo>,
    defaultHarness: String,
    models: Map<String, List<String>>,
): List<HarnessInfo> = buildList {
    val seen = mutableSetOf<String>()
    val anyInstalled = harnesses.any { it.installed == true }
    fun addUnique(h: HarnessInfo) {
        if (seen.add(h.id)) add(h)
    }
    harnesses.firstOrNull { it.id == defaultHarness && (!anyInstalled || it.installed == true) }?.let(::addUnique)
    harnesses.filter { !anyInstalled || it.installed == true }.forEach(::addUnique)
    harnesses.filter { !anyInstalled || (it.installed == true && !models[it.id].isNullOrEmpty()) }.forEach(::addUnique)
}

val MEMORY_KINDS = listOf(
    "fact",
    "preference",
    "rule",
    "decision",
    "reference",
    "profile",
    "procedure",
    "episode",
)

fun localizedMemoryKind(raw: String?, store: PebbleStore): String {
    val k = raw.orEmpty().trim()
    return when (k) {
        "fact" -> store.t("kindFact")
        "preference" -> store.t("kindPreference")
        "rule" -> store.t("kindRule")
        "decision" -> store.t("kindDecision")
        "reference" -> store.t("kindReference")
        "profile" -> store.t("kindProfile")
        "procedure" -> store.t("kindProcedure")
        "episode" -> store.t("kindEpisode")
        else -> k.ifEmpty { "memory" }
    }
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalComposeUiApi::class)
@Composable
internal fun ModelPickerSheet(
    store: PebbleStore,
    title: String,
    harnesses: List<HarnessInfo>,
    initialHarness: String,
    currentModel: String,
    allowDefault: Boolean = true,
    defaultModelRaw: String = "",
    accentColor: Color? = null,
    onDismiss: () -> Unit,
    onSelect: (String) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    val accent = accentColor ?: p.accent
    val onAccent = if (accentColor != null) Color.White else p.onAccent

    val orderedHarnesses = remember(harnesses, initialHarness, store.settings?.harnesses) {
        buildList {
            val seen = mutableSetOf<String>()
            fun addUnique(h: HarnessInfo) {
                if (h.id.isNotEmpty() && seen.add(h.id)) add(h)
            }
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
    val initialResolved = remember(initialTrimmed, orderedHarnesses, store.modelsGeneration) {
        resolveCatalogForModel(
            rawModel = initialTrimmed,
            harness = if (orderedHarnesses.size == 1) orderedHarnesses.first().id else null,
            harnesses = orderedHarnesses,
            models = store.models,
            modelNames = store.modelNames,
        )
    }
    val startHarness = initialResolved.matchedHarnessId
        ?: initialHarness.trim().ifEmpty { orderedHarnesses.firstOrNull()?.id.orEmpty() }

    var draftHarness by remember { mutableStateOf(startHarness) }
    var draftModel by remember { mutableStateOf(initialTrimmed) }
    var expandedHarnesses by remember {
        mutableStateOf(if (startHarness.isNotEmpty()) setOf(startHarness) else emptySet())
    }
    var searchQuery by remember { mutableStateOf("") }
    var loadingHarnesses by remember { mutableStateOf(setOf<String>()) }
    var err by remember { mutableStateOf("") }
    var thinkingMenuOpen by remember { mutableStateOf(false) }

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

    LaunchedEffect(draftHarness, store.isConnected, store.modelsGeneration) {
        if (draftHarness.isNotEmpty() && store.isConnected && store.models[draftHarness].isNullOrEmpty()) {
            loadHarnessModels(draftHarness)
        }
    }

    val effectiveTargetForThinking = remember(draftModel, allowDefault, defaultModelRaw) {
        when {
            draftModel.isNotEmpty() -> draftModel
            allowDefault -> defaultModelRaw.trim()
            else -> ""
        }
    }
    val activeThinkingMatch = remember(
        orderedHarnesses,
        draftHarness,
        effectiveTargetForThinking,
        store.modelsGeneration,
    ) {
        if (effectiveTargetForThinking.isEmpty()) return@remember null
        val checkOrder = buildList {
            if (draftHarness.isNotEmpty()) add(draftHarness)
            orderedHarnesses.forEach { if (it.id != draftHarness) add(it.id) }
        }
        checkOrder.firstNotNullOfOrNull { hId ->
            val groups = groupModelVariants(store.models[hId])
            findGroupedModel(groups, effectiveTargetForThinking)?.takeIf { it.group.hasVariants }
        }
    }

    fun thinkingLabel(level: String): String =
        if (level.isEmpty()) store.t("defaultModelLabel") else store.t("thinkingLevel_$level")

    val hasChanges = draftModel.trim() != initialTrimmed

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        containerColor = p.page,
        sheetState = sheetState,
    ) {
        val scrollState = rememberScrollState()
        val scrolledTop by remember { derivedStateOf { scrollState.canScrollBackward } }
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .heightIn(max = 620.dp)
                .semantics { testTagsAsResourceId = true }
                .navigationBarsPadding()
                .imePadding(),
        ) {
            // Header Row
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(start = 8.dp, end = 12.dp, bottom = 6.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                IconButton(onClick = onDismiss) {
                    Icon(
                        painter = painterResource(PebbleIcons.Close),
                        contentDescription = store.t("close"),
                        tint = p.text,
                    )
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
                        onSelect(draftModel.trim())
                        onDismiss()
                    },
                    shape = CircleShape,
                    contentPadding = PaddingValues(horizontal = 14.dp, vertical = 6.dp),
                    modifier = Modifier.testTag("modelPicker.done"),
                    colors = ButtonDefaults.filledTonalButtonColors(
                        containerColor = if (hasChanges) accent else p.s1,
                        contentColor = if (hasChanges) onAccent else p.text,
                    ),
                ) {
                    Icon(
                        painter = painterResource(PebbleIcons.Check),
                        contentDescription = store.t("done"),
                        modifier = Modifier.size(18.dp),
                    )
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

            val trimmedQuery = searchQuery.trim()
            val inAnyCatalog = remember(orderedHarnesses, draftModel, store.modelsGeneration) {
                draftModel.isNotEmpty() && orderedHarnesses.any { h ->
                    findGroupedModel(groupModelVariants(store.models[h.id]), draftModel) != null
                }
            }
            val matchesAnyExactCatalog = remember(orderedHarnesses, trimmedQuery, store.modelsGeneration) {
                trimmedQuery.isNotEmpty() && orderedHarnesses.any { h ->
                    val gList = groupModelVariants(store.models[h.id])
                    val hNames = store.modelNames[h.id]
                    gList.any { g ->
                        g.id.equals(trimmedQuery, ignoreCase = true) ||
                            resolveGroupDisplayName(g, hNames).equals(trimmedQuery, ignoreCase = true) ||
                            g.variants.any { it.modelId.equals(trimmedQuery, ignoreCase = true) }
                    }
                }
            }

            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .weight(1f, fill = false)
                    .verticalScroll(scrollState)
                    .padding(horizontal = 16.dp, vertical = 8.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                if (activeThinkingMatch != null) {
                    Column(
                        modifier = Modifier.fillMaxWidth(),
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        Text(
                            text = store.t("chatSettingsOptions"),
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                            fontWeight = FontWeight.Medium,
                            modifier = Modifier.padding(horizontal = 4.dp),
                        )
                        Surface(
                            color = p.card,
                            shape = PebbleDimens.cardShape,
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .padding(start = 16.dp, end = 6.dp, top = 4.dp, bottom = 4.dp),
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                Text(
                                    text = store.t("thinkingLevel"),
                                    color = p.text,
                                    fontSize = PebbleFont.body,
                                    modifier = Modifier.weight(1f),
                                )
                                Box {
                                    TextButton(
                                        onClick = { thinkingMenuOpen = true },
                                        contentPadding = PaddingValues(horizontal = 8.dp, vertical = 4.dp),
                                    ) {
                                        Text(
                                            text = thinkingLabel(activeThinkingMatch.variant.level),
                                            color = p.text2,
                                            fontSize = PebbleFont.secondary,
                                            fontWeight = FontWeight.Medium,
                                        )
                                        Spacer(Modifier.width(2.dp))
                                        Icon(
                                            painter = painterResource(PebbleIcons.ExpandMore),
                                            contentDescription = store.t("thinkingLevel"),
                                            tint = p.mute,
                                            modifier = Modifier.size(16.dp),
                                        )
                                    }
                                    DropdownMenu(
                                        expanded = thinkingMenuOpen,
                                        onDismissRequest = { thinkingMenuOpen = false },
                                        containerColor = p.card,
                                    ) {
                                        activeThinkingMatch.group.variants.forEach { variant ->
                                            val active = activeThinkingMatch.variant.modelId == variant.modelId
                                            DropdownMenuItem(
                                                text = {
                                                    Text(
                                                        text = thinkingLabel(variant.level),
                                                        color = p.text,
                                                        fontSize = PebbleFont.body,
                                                        fontWeight = if (active) FontWeight.SemiBold else FontWeight.Normal,
                                                    )
                                                },
                                                trailingIcon = if (active) {
                                                    {
                                                        Icon(
                                                            painter = painterResource(PebbleIcons.Check),
                                                            contentDescription = null,
                                                            tint = accent,
                                                            modifier = Modifier.size(16.dp),
                                                        )
                                                    }
                                                } else {
                                                    null
                                                },
                                                onClick = {
                                                    draftModel = variant.modelId
                                                    thinkingMenuOpen = false
                                                },
                                            )
                                        }
                                    }
                                }
                            }
                        }
                    }
                }

                if (orderedHarnesses.isEmpty()) {
                    Surface(
                        color = p.card,
                        shape = PebbleDimens.cardShape,
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        Column(modifier = Modifier.fillMaxWidth()) {
                            var hasPrev = false
                            if (allowDefault) {
                                val defaultSelected = draftModel.isEmpty()
                                Row(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .clickable { draftModel = "" }
                                        .padding(horizontal = 16.dp, vertical = 12.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                                ) {
                                    Text(
                                        text = store.t("defaultModelLabel"),
                                        color = p.text,
                                        fontSize = PebbleFont.body,
                                        fontWeight = if (defaultSelected) FontWeight.SemiBold else FontWeight.Normal,
                                        modifier = Modifier.weight(1f),
                                    )
                                    if (defaultSelected) {
                                        Icon(
                                            painter = painterResource(PebbleIcons.Check),
                                            contentDescription = null,
                                            tint = accent,
                                            modifier = Modifier.size(18.dp),
                                        )
                                    }
                                }
                                hasPrev = true
                            }
                            if (trimmedQuery.isNotEmpty()) {
                                if (hasPrev) {
                                    HorizontalDivider(
                                        modifier = Modifier.padding(horizontal = 16.dp),
                                        thickness = 0.5.dp,
                                        color = p.s2,
                                    )
                                }
                                Row(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .clickable { draftModel = trimmedQuery }
                                        .padding(horizontal = 16.dp, vertical = 12.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                ) {
                                    Text(
                                        text = store.t("useCustomModel", mapOf("model" to trimmedQuery)),
                                        color = accent,
                                        fontSize = PebbleFont.body,
                                        fontWeight = FontWeight.Medium,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                            } else {
                                if (hasPrev) {
                                    HorizontalDivider(
                                        modifier = Modifier.padding(horizontal = 16.dp),
                                        thickness = 0.5.dp,
                                        color = p.s2,
                                    )
                                }
                                Text(
                                    text = store.t("noModels"),
                                    color = p.mute,
                                    fontSize = PebbleFont.secondary,
                                    modifier = Modifier.padding(horizontal = 16.dp, vertical = 12.dp),
                                )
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
                        val groupedCatalog = remember(allModels) { groupModelVariants(allModels) }
                        val baseGroups = remember(groupedCatalog, isPrimary, draftModel, inAnyCatalog) {
                            if (isPrimary && draftModel.isNotEmpty() && !inAnyCatalog) {
                                listOf(
                                    GroupedModel(
                                        id = draftModel,
                                        hasVariants = false,
                                        variants = listOf(ModelVariant(level = "", modelId = draftModel)),
                                        defaultModelId = draftModel,
                                    ),
                                ) + groupedCatalog
                            } else {
                                groupedCatalog
                            }
                        }
                        val filteredGroups = remember(baseGroups, harnessNames, trimmedQuery) {
                            if (trimmedQuery.isEmpty()) baseGroups
                            else baseGroups.filter { g ->
                                g.id.contains(trimmedQuery, ignoreCase = true) ||
                                    resolveGroupDisplayName(g, harnessNames).contains(trimmedQuery, ignoreCase = true) ||
                                    g.variants.any { it.modelId.contains(trimmedQuery, ignoreCase = true) }
                            }
                        }
                        val autoExpandForSearch = trimmedQuery.isNotEmpty() && filteredGroups.isNotEmpty()
                        val isExpanded = harnessInfo.id in expandedHarnesses || orderedHarnesses.size == 1 || autoExpandForSearch
                        val isLoading = harnessInfo.id in loadingHarnesses

                        val trimmedDef = defaultModelRaw.trim()
                        val defaultSubDisplay = if (trimmedDef.isNotEmpty()) {
                            formatCompactModelSummary(trimmedDef, allModels, harnessNames, t = { store.t(it) })
                        } else {
                            ""
                        }
                        val defaultLabel = store.t("defaultModelLabel")
                        val showDefaultRow = allowDefault && isPrimary && (
                            trimmedQuery.isEmpty() ||
                                defaultLabel.contains(trimmedQuery, ignoreCase = true) ||
                                "default".contains(trimmedQuery, ignoreCase = true) ||
                                trimmedDef.contains(trimmedQuery, ignoreCase = true) ||
                                defaultSubDisplay.contains(trimmedQuery, ignoreCase = true)
                            )
                        val showCustomRow = isPrimary &&
                            trimmedQuery.isNotEmpty() &&
                            !matchesAnyExactCatalog &&
                            draftModel != trimmedQuery

                        val countText = when {
                            isLoading && cachedModels == null -> store.t("loading")
                            cachedModels != null && trimmedQuery.isNotEmpty() -> "${filteredGroups.size}"
                            cachedModels != null -> "${groupedCatalog.size}"
                            else -> ""
                        }

                        Surface(
                            color = p.card,
                            shape = PebbleDimens.cardShape,
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Column(modifier = Modifier.fillMaxWidth()) {
                                Row(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .then(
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
                                            } else {
                                                Modifier
                                            },
                                        )
                                        .padding(
                                            start = 16.dp,
                                            end = if (isExpanded) 8.dp else 14.dp,
                                            top = 10.dp,
                                            bottom = 10.dp,
                                        ),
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
                                        Text(
                                            text = countText,
                                            color = p.mute,
                                            fontSize = PebbleFont.caption,
                                            maxLines = 1,
                                        )
                                    }
                                    if (isExpanded) {
                                        IconButton(
                                            onClick = { loadHarnessModels(harnessInfo.id, force = true) },
                                            enabled = !isLoading,
                                            modifier = Modifier.size(32.dp),
                                        ) {
                                            LoadingContent(loading = isLoading, color = p.mute) {
                                                Icon(
                                                    painter = painterResource(PebbleIcons.Refresh),
                                                    contentDescription = store.t("refresh"),
                                                    tint = p.mute,
                                                    modifier = Modifier.size(16.dp),
                                                )
                                            }
                                        }
                                    }
                                    if (orderedHarnesses.size > 1) {
                                        Icon(
                                            painter = painterResource(
                                                if (isExpanded) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore,
                                            ),
                                            contentDescription = null,
                                            tint = p.mute,
                                            modifier = Modifier.size(18.dp),
                                        )
                                    }
                                }

                                if (isExpanded) {
                                    HorizontalDivider(thickness = 0.5.dp, color = p.s2)
                                    var hasPrevRow = false

                                    if (showDefaultRow) {
                                        val defaultSelected = draftModel.isEmpty()
                                        Row(
                                            modifier = Modifier
                                                .fillMaxWidth()
                                                .clickable { draftModel = "" }
                                                .padding(horizontal = 16.dp, vertical = 12.dp),
                                            verticalAlignment = Alignment.CenterVertically,
                                            horizontalArrangement = Arrangement.spacedBy(10.dp),
                                        ) {
                                            Column(
                                                modifier = Modifier.weight(1f),
                                                verticalArrangement = Arrangement.spacedBy(2.dp),
                                            ) {
                                                Text(
                                                    text = defaultLabel,
                                                    color = p.text,
                                                    fontSize = PebbleFont.body,
                                                    fontWeight = if (defaultSelected) FontWeight.SemiBold else FontWeight.Normal,
                                                    maxLines = 1,
                                                    overflow = TextOverflow.Ellipsis,
                                                )
                                                if (defaultSubDisplay.isNotEmpty()) {
                                                    Text(
                                                        text = defaultSubDisplay,
                                                        color = p.mute,
                                                        fontSize = PebbleFont.caption,
                                                        maxLines = 1,
                                                        overflow = TextOverflow.Ellipsis,
                                                    )
                                                }
                                            }
                                            if (defaultSelected) {
                                                Icon(
                                                    painter = painterResource(PebbleIcons.Check),
                                                    contentDescription = null,
                                                    tint = accent,
                                                    modifier = Modifier.size(18.dp),
                                                )
                                            }
                                        }
                                        hasPrevRow = true
                                    }

                                    if (isLoading && filteredGroups.isEmpty()) {
                                        if (hasPrevRow) {
                                            HorizontalDivider(
                                                modifier = Modifier.padding(horizontal = 16.dp),
                                                thickness = 0.5.dp,
                                                color = p.s2,
                                            )
                                        }
                                        Row(
                                            modifier = Modifier
                                                .fillMaxWidth()
                                                .padding(horizontal = 16.dp, vertical = 12.dp),
                                            verticalAlignment = Alignment.CenterVertically,
                                            horizontalArrangement = Arrangement.spacedBy(10.dp),
                                        ) {
                                            CircularProgressIndicator(
                                                modifier = Modifier.size(14.dp),
                                                strokeWidth = 1.5.dp,
                                                color = p.mute,
                                            )
                                            Text(
                                                text = store.t("loading"),
                                                color = p.mute,
                                                fontSize = PebbleFont.secondary,
                                            )
                                        }
                                        hasPrevRow = true
                                    } else {
                                        val preferredLevel = activeThinkingMatch?.variant?.level
                                        filteredGroups.forEach { group ->
                                            if (hasPrevRow) {
                                                HorizontalDivider(
                                                    modifier = Modifier.padding(horizontal = 16.dp),
                                                    thickness = 0.5.dp,
                                                    color = p.s2,
                                                )
                                            }
                                            val matchesGroup = draftModel.isNotEmpty() &&
                                                (draftModel == group.id || group.variants.any { it.modelId == draftModel })
                                            val selected = matchesGroup && (orderedHarnesses.size == 1 || isActiveHarness)
                                            val displayName = resolveGroupDisplayName(group, harnessNames)
                                            val (routePrefix, _) = splitModelRoutePrefix(group.id)
                                            Row(
                                                modifier = Modifier
                                                    .fillMaxWidth()
                                                    .clickable {
                                                        draftHarness = harnessInfo.id
                                                        draftModel = pickModelVariant(group, preferredLevel, trimmedQuery)
                                                    }
                                                    .padding(horizontal = 16.dp, vertical = 12.dp),
                                                verticalAlignment = Alignment.CenterVertically,
                                                horizontalArrangement = Arrangement.spacedBy(10.dp),
                                            ) {
                                                Column(
                                                    modifier = Modifier.weight(1f),
                                                    verticalArrangement = Arrangement.spacedBy(2.dp),
                                                ) {
                                                    Text(
                                                        text = displayName,
                                                        color = p.text,
                                                        fontSize = PebbleFont.body,
                                                        fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Normal,
                                                        maxLines = 1,
                                                        overflow = TextOverflow.Ellipsis,
                                                    )
                                                    if (routePrefix.isNotEmpty()) {
                                                        Text(
                                                            text = routePrefix,
                                                            color = p.mute,
                                                            fontSize = PebbleFont.caption,
                                                            maxLines = 1,
                                                            overflow = TextOverflow.Ellipsis,
                                                        )
                                                    }
                                                }
                                                if (selected) {
                                                    Icon(
                                                        painter = painterResource(PebbleIcons.Check),
                                                        contentDescription = null,
                                                        tint = accent,
                                                        modifier = Modifier.size(18.dp),
                                                    )
                                                }
                                            }
                                            hasPrevRow = true
                                        }

                                        if (filteredGroups.isEmpty() && (!showDefaultRow || allModels.isEmpty())) {
                                            if (hasPrevRow) {
                                                HorizontalDivider(
                                                    modifier = Modifier.padding(horizontal = 16.dp),
                                                    thickness = 0.5.dp,
                                                    color = p.s2,
                                                )
                                            }
                                            Text(
                                                text = if (trimmedQuery.isNotEmpty()) {
                                                    store.t("noMatchingModels")
                                                } else {
                                                    store.t("noModels")
                                                },
                                                color = p.mute,
                                                fontSize = PebbleFont.secondary,
                                                modifier = Modifier.padding(horizontal = 16.dp, vertical = 12.dp),
                                            )
                                            hasPrevRow = true
                                        }
                                    }

                                    if (showCustomRow) {
                                        if (hasPrevRow) {
                                            HorizontalDivider(
                                                modifier = Modifier.padding(horizontal = 16.dp),
                                                thickness = 0.5.dp,
                                                color = p.s2,
                                            )
                                        }
                                        Row(
                                            modifier = Modifier
                                                .fillMaxWidth()
                                                .clickable {
                                                    draftHarness = harnessInfo.id
                                                    draftModel = trimmedQuery
                                                }
                                                .padding(horizontal = 16.dp, vertical = 12.dp),
                                            verticalAlignment = Alignment.CenterVertically,
                                            horizontalArrangement = Arrangement.spacedBy(10.dp),
                                        ) {
                                            Text(
                                                text = store.t("useCustomModel", mapOf("model" to trimmedQuery)),
                                                color = accent,
                                                fontSize = PebbleFont.body,
                                                fontWeight = FontWeight.Medium,
                                                maxLines = 1,
                                                overflow = TextOverflow.Ellipsis,
                                                modifier = Modifier.weight(1f),
                                            )
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }

            // Bottom Pinned Search Bar
            HorizontalDivider(thickness = 0.5.dp, color = p.s2)
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 16.dp, vertical = 10.dp),
            ) {
                OutlinedTextField(
                    value = searchQuery,
                    onValueChange = { searchQuery = it },
                    placeholder = {
                        Text(
                            text = store.t("findModelPh"),
                            color = p.mute,
                            fontSize = PebbleFont.secondary,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    },
                    leadingIcon = {
                        Icon(
                            painter = painterResource(PebbleIcons.Search),
                            contentDescription = store.t("search"),
                            tint = p.mute,
                            modifier = Modifier.size(18.dp),
                        )
                    },
                    trailingIcon = if (searchQuery.isNotEmpty()) {
                        {
                            IconButton(onClick = { searchQuery = "" }) {
                                Icon(
                                    painter = painterResource(PebbleIcons.Close),
                                    contentDescription = store.t("clear"),
                                    tint = p.mute,
                                    modifier = Modifier.size(16.dp),
                                )
                            }
                        }
                    } else {
                        null
                    },
                    singleLine = true,
                    textStyle = TextStyle(color = p.text, fontSize = PebbleFont.secondary),
                    shape = PebbleDimens.composerShape,
                    colors = pebbleFieldColors(),
                    modifier = Modifier
                        .fillMaxWidth()
                        .testTag("modelPicker.search"),
                )
            }
        }
    }
}

@Composable
private fun ModelSelectorTriggerRow(
    displayLabel: String,
    thinkingLevel: String?,
    placeholderText: String,
    hasValue: Boolean,
    label: String?,
    onOpenPicker: () -> Unit,
    onClear: () -> Unit,
    store: PebbleStore,
) {
    val p = LocalPalette.current
    Column(
        modifier = Modifier.fillMaxWidth(),
        verticalArrangement = Arrangement.spacedBy(4.dp),
    ) {
        if (!label.isNullOrEmpty()) {
            Text(
                text = label,
                color = p.text2,
                fontSize = PebbleFont.secondary,
                fontWeight = FontWeight.Medium,
            )
        }
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            OutlinedButton(
                onClick = onOpenPicker,
                shape = PebbleDimens.rowShape,
                border = BorderStroke(1.dp, p.s2),
                colors = ButtonDefaults.outlinedButtonColors(
                    containerColor = p.s1,
                    contentColor = p.text,
                ),
                contentPadding = PaddingValues(horizontal = 14.dp, vertical = 12.dp),
                modifier = Modifier
                    .weight(1f)
                    .heightIn(min = 48.dp),
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    if (hasValue) {
                        Text(
                            text = displayLabel,
                            color = p.text,
                            fontSize = PebbleFont.secondary,
                            fontWeight = FontWeight.Medium,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f, fill = false),
                        )
                        if (!thinkingLevel.isNullOrEmpty()) {
                            Text(
                                text = store.t("thinkingLevel_$thinkingLevel"),
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                                fontWeight = FontWeight.Medium,
                                maxLines = 1,
                            )
                        }
                        Spacer(Modifier.weight(1f))
                    } else {
                        Text(
                            text = placeholderText,
                            color = p.mute,
                            fontSize = PebbleFont.secondary,
                            fontWeight = FontWeight.Normal,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f),
                        )
                    }
                    Icon(
                        painter = painterResource(PebbleIcons.ExpandMore),
                        contentDescription = store.t("optionalModels"),
                        tint = p.mute,
                        modifier = Modifier.size(18.dp),
                    )
                }
            }
            if (hasValue) {
                IconButton(
                    onClick = onClear,
                    modifier = Modifier.size(36.dp),
                ) {
                    Icon(
                        painter = painterResource(PebbleIcons.Close),
                        contentDescription = store.t("clear"),
                        tint = p.mute,
                        modifier = Modifier.size(16.dp),
                    )
                }
            }
        }
    }
}

@Composable
fun ModelInputWithMenu(
    value: String,
    placeholder: String,
    harness: String = "",
    candidates: List<String> = emptyList(),
    loading: Boolean = false,
    onLoadCandidates: (() -> Unit)? = null,
    onRefreshCandidates: (() -> Unit)? = onLoadCandidates,
    onValueChange: (String) -> Unit,
    store: PebbleStore,
    label: String? = null,
    title: String? = null,
    resolvedDefaultModel: String = "",
    defaultRowModel: String? = null,
    allowDefault: Boolean = true,
    accentColor: Color? = null,
) {
    var pickerOpen by remember { mutableStateOf(false) }
    val trimmedHarness = harness.trim()
    val trimmedValue = value.trim()
    val effectiveCatalog = if (trimmedHarness.isNotEmpty()) {
        store.models[trimmedHarness] ?: candidates
    } else {
        candidates
    }
    val names = if (trimmedHarness.isNotEmpty()) store.modelNames[trimmedHarness] else null
    val display = splitCompactModelDisplay(trimmedValue, effectiveCatalog, trimmedValue, names)
    val trimmedDef = resolvedDefaultModel.trim()
    val defaultPlaceholder = if (trimmedDef.isNotEmpty()) {
        val summary = formatCompactModelSummary(trimmedDef, effectiveCatalog, names, t = { store.t(it) })
        if (summary.isNotEmpty()) "${store.t("defaultModelLabel")} · $summary" else placeholder
    } else {
        placeholder
    }
    val pickerTitle = title ?: label ?: store.t("statModel")
    val pickerHarnesses = remember(trimmedHarness, store.settings?.harnesses) {
        if (trimmedHarness.isEmpty()) {
            emptyList()
        } else {
            val info = store.settings?.harnesses?.firstOrNull { it.id == trimmedHarness }
                ?: HarnessInfo(id = trimmedHarness, label = trimmedHarness, installed = true)
            listOf(info)
        }
    }

    LaunchedEffect(trimmedHarness, store.isConnected, store.modelsGeneration) {
        if (trimmedHarness.isNotEmpty() && store.isConnected && store.models[trimmedHarness].isNullOrEmpty() && !loading) {
            if (onLoadCandidates != null) {
                onLoadCandidates()
            } else {
                runCatching { store.loadModels(trimmedHarness) }
            }
        }
    }

    ModelSelectorTriggerRow(
        displayLabel = display.label,
        thinkingLevel = display.thinkingLevel,
        placeholderText = defaultPlaceholder,
        hasValue = trimmedValue.isNotEmpty(),
        label = label,
        onOpenPicker = { pickerOpen = true },
        onClear = { onValueChange("") },
        store = store,
    )

    if (pickerOpen) {
        ModelPickerSheet(
            store = store,
            title = pickerTitle,
            harnesses = pickerHarnesses,
            initialHarness = trimmedHarness,
            currentModel = value,
            allowDefault = allowDefault,
            defaultModelRaw = (defaultRowModel ?: resolvedDefaultModel).trim(),
            accentColor = accentColor,
            onDismiss = { pickerOpen = false },
            onSelect = { onValueChange(it) },
        )
    }
}

@Composable
fun GlobalModelInputWithMenu(
    value: String,
    placeholder: String,
    harnesses: List<HarnessInfo>,
    defaultHarness: String,
    harnessLabel: (HarnessInfo) -> String = { it.title },
    modelsByHarness: Map<String, List<String>>,
    loadingHarnesses: Set<String> = emptySet(),
    onLoadHarness: ((String) -> Unit)? = null,
    onRefreshHarness: ((String) -> Unit)? = null,
    onRefreshAll: (() -> Unit)? = null,
    onValueChange: (String) -> Unit,
    store: PebbleStore,
    label: String? = null,
    title: String? = null,
    allowDefault: Boolean = true,
    accentColor: Color? = null,
) {
    var pickerOpen by remember { mutableStateOf(false) }
    val trimmedValue = value.trim()
    val ordered = remember(harnesses, defaultHarness, modelsByHarness, store.modelsGeneration) {
        orderedGlobalHarnesses(harnesses, defaultHarness, modelsByHarness)
    }
    val resolved = resolveCatalogForModel(
        rawModel = trimmedValue,
        harness = null,
        harnesses = ordered,
        models = modelsByHarness,
        modelNames = store.modelNames,
    )
    val display = splitCompactModelDisplay(trimmedValue, resolved.catalog, trimmedValue, resolved.displayNames)
    val pickerTitle = title ?: label ?: store.t("statModel")

    LaunchedEffect(defaultHarness, trimmedValue, store.isConnected, store.modelsGeneration) {
        if (!store.isConnected) return@LaunchedEffect
        suspend fun loadIfNeeded(id: String) {
            if (id.isEmpty() || !modelsByHarness[id].isNullOrEmpty() || id in loadingHarnesses) return
            if (onLoadHarness != null) {
                onLoadHarness(id)
            } else {
                runCatching { store.loadModels(id) }
            }
        }
        val primaryId = defaultHarness.ifEmpty { ordered.firstOrNull()?.id.orEmpty() }
        loadIfNeeded(primaryId)
        if (trimmedValue.isNotEmpty()) {
            ordered.forEach { h -> loadIfNeeded(h.id) }
        }
    }

    ModelSelectorTriggerRow(
        displayLabel = display.label,
        thinkingLevel = display.thinkingLevel,
        placeholderText = placeholder,
        hasValue = trimmedValue.isNotEmpty(),
        label = label,
        onOpenPicker = { pickerOpen = true },
        onClear = { onValueChange("") },
        store = store,
    )

    if (pickerOpen) {
        ModelPickerSheet(
            store = store,
            title = pickerTitle,
            harnesses = ordered,
            initialHarness = resolved.matchedHarnessId ?: defaultHarness,
            currentModel = value,
            allowDefault = allowDefault,
            defaultModelRaw = "",
            accentColor = accentColor,
            onDismiss = { pickerOpen = false },
            onSelect = { onValueChange(it) },
        )
    }
}

@Composable
internal fun PebbleSwitch(
    checked: Boolean,
    onCheckedChange: (Boolean) -> Unit,
    enabled: Boolean = true,
) {
    val p = LocalPalette.current
    Switch(
        checked = checked,
        onCheckedChange = onCheckedChange,
        enabled = enabled,
        colors = SwitchDefaults.colors(
            checkedThumbColor = Color.White,
            checkedTrackColor = p.sageInk,
            uncheckedThumbColor = Color.White,
            uncheckedTrackColor = p.s3,
            uncheckedBorderColor = Color.Transparent,
        ),
    )
}
