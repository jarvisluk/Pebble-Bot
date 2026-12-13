package ai.pebble.android.ui.chat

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
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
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
import ai.pebble.android.ui.theme.ScrollEdgeDivider
import androidx.compose.ui.Alignment
import androidx.compose.ui.ExperimentalComposeUiApi
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.testTagsAsResourceId
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.GroupedModel
import ai.pebble.android.data.HarnessInfo
import ai.pebble.android.data.ModelVariant
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.errText
import ai.pebble.android.data.findGroupedModel
import ai.pebble.android.data.formatCompactModelSummary
import ai.pebble.android.data.formatModelDisplayName
import ai.pebble.android.data.groupModelVariants
import ai.pebble.android.data.pickModelVariant
import ai.pebble.android.data.resolveGroupDisplayName
import ai.pebble.android.data.resolveHarnessDefaultModel
import ai.pebble.android.data.splitModelRoutePrefix
import ai.pebble.android.ui.settings.installedHarnessList
import ai.pebble.android.ui.theme.BotAccent
import ai.pebble.android.ui.theme.HarnessIcon
import ai.pebble.android.ui.theme.LoadingContent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.PebbleSwitch
import ai.pebble.android.ui.theme.StatusTextBanner
import ai.pebble.android.ui.theme.pebbleFieldColors
import kotlinx.coroutines.launch

internal fun buildChatSettingsPatch(
    currentHarness: String,
    currentExplicitModel: String,
    currentPermMode: String,
    nextHarness: String,
    nextModel: String,
    nextPermMode: String,
    currentWorkspaceSandbox: Boolean = false,
    nextWorkspaceSandbox: Boolean = currentWorkspaceSandbox,
): Map<String, Any?> {
    val payload = mutableMapOf<String, Any?>()
    val hCur = currentHarness.trim()
    val hNext = nextHarness.trim()
    val mCur = currentExplicitModel.trim()
    val mNext = nextModel.trim()
    val pCur = currentPermMode.trim()
    val pNext = nextPermMode.trim()
    if (hNext.isNotEmpty() && hNext != hCur) {
        payload["harness"] = hNext
    }
    if (mNext != mCur) {
        payload["model"] = mNext
    }
    if (pNext.isNotEmpty() && pNext != pCur) {
        payload["permissionMode"] = pNext
    }
    if (nextWorkspaceSandbox != currentWorkspaceSandbox) {
        payload["workspaceSandbox"] = nextWorkspaceSandbox
    }
    return payload
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalComposeUiApi::class)
@Composable
internal fun ChatSettingsSheet(
    store: PebbleStore,
    botId: String,
    bot: BotStatus?,
    pal: BotAccent,
    onDismiss: () -> Unit,
    onCustomSave: (suspend (Map<String, Any?>) -> Unit)? = null,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)

    val initialHarness = remember(botId) {
        bot?.harness.orEmpty().trim().ifEmpty {
            store.settings?.defaultHarness.orEmpty().trim()
        }
    }
    val initialExplicitModel = remember(botId) {
        if (bot?.modelInherited == true) "" else bot?.model.orEmpty().trim()
    }
    val initialPermMode = remember(botId) {
        store.clampPermissionMode(bot?.permissionMode, initialHarness)
    }
    val initialWorkspaceSandbox = remember(botId) {
        bot?.workspaceSandbox == true
    }

    var primaryHarnessId by remember(botId) { mutableStateOf(initialHarness) }
    var draftHarness by remember(botId) { mutableStateOf(initialHarness) }
    var draftModel by remember(botId) { mutableStateOf(initialExplicitModel) }
    var draftPermMode by remember(botId) { mutableStateOf(initialPermMode) }
    var draftWorkspaceSandbox by remember(botId) { mutableStateOf(initialWorkspaceSandbox) }
    var expandedHarnesses by remember(botId) {
        mutableStateOf(if (initialHarness.isNotEmpty()) setOf(initialHarness) else emptySet())
    }
    var searchQuery by remember(botId) { mutableStateOf("") }
    var loadingHarnesses by remember(botId) { mutableStateOf(setOf<String>()) }
    var saving by remember(botId) { mutableStateOf(false) }
    var err by remember(botId) { mutableStateOf("") }
    var permMenuOpen by remember(botId) { mutableStateOf(false) }
    var thinkingMenuOpen by remember(botId) { mutableStateOf(false) }

    fun loadHarnessModels(harnessId: String, force: Boolean = false) {
        if (harnessId.isEmpty()) return
        if (!force && harnessId in loadingHarnesses) return
        loadingHarnesses = loadingHarnesses + harnessId
        scope.launch {
            runCatching { store.loadModels(harnessId, force = force) }
            loadingHarnesses = loadingHarnesses - harnessId
        }
    }

    LaunchedEffect(Unit) {
        if (store.settings == null) {
            runCatching { store.loadSettings() }
        }
    }

    LaunchedEffect(store.settings) {
        if (draftHarness.isEmpty()) {
            val resolved = bot?.harness.orEmpty().trim()
                .ifEmpty { store.settings?.defaultHarness.orEmpty().trim() }
                .ifEmpty { installedHarnessList(store).firstOrNull()?.id.orEmpty() }
            if (resolved.isNotEmpty()) {
                draftHarness = resolved
                if (primaryHarnessId.isEmpty()) primaryHarnessId = resolved
                draftPermMode = store.clampPermissionMode(draftPermMode, resolved)
                expandedHarnesses = expandedHarnesses + resolved
            }
        }
    }

    LaunchedEffect(draftHarness, store.isConnected, store.modelsGeneration) {
        if (draftHarness.isNotEmpty() && store.isConnected && store.models[draftHarness].isNullOrEmpty()) {
            loadHarnessModels(draftHarness)
        }
    }

    val installed = remember(store.settings?.harnesses) {
        installedHarnessList(store)
    }
    val orderedHarnesses = remember(installed, store.settings?.harnesses, primaryHarnessId, draftHarness) {
        buildList {
            val seen = mutableSetOf<String>()
            fun addUnique(h: HarnessInfo) {
                if (h.id.isNotEmpty() && seen.add(h.id)) add(h)
            }
            val topId = primaryHarnessId.ifEmpty { draftHarness }
            if (topId.isNotEmpty()) {
                val topInfo = installed.firstOrNull { it.id == topId }
                    ?: store.settings?.harnesses?.firstOrNull { it.id == topId }
                    ?: HarnessInfo(id = topId, label = topId)
                addUnique(topInfo)
            }
            if (draftHarness.isNotEmpty() && draftHarness != topId) {
                val activeInfo = installed.firstOrNull { it.id == draftHarness }
                    ?: store.settings?.harnesses?.firstOrNull { it.id == draftHarness }
                    ?: HarnessInfo(id = draftHarness, label = draftHarness)
                addUnique(activeInfo)
            }
            installed.forEach(::addUnique)
        }
    }

    val supportedModes = store.supportedPermissionModes(draftHarness)
    val effectiveDraftPerm = store.clampPermissionMode(draftPermMode, draftHarness)
    val draftGroupedModels = remember(store.models[draftHarness], store.modelsGeneration, draftHarness) {
        groupModelVariants(store.models[draftHarness])
    }
    val effectiveDraftModel = draftModel.ifEmpty {
        resolveHarnessDefaultModel(draftHarness, store.settings)
    }
    val activeThinkingMatch = remember(draftGroupedModels, effectiveDraftModel) {
        findGroupedModel(draftGroupedModels, effectiveDraftModel)?.takeIf { it.group.hasVariants }
    }
    fun thinkingLabel(level: String): String =
        if (level.isEmpty()) store.t("defaultModelLabel") else store.t("thinkingLevel_$level")

    val showSandboxOption = onCustomSave == null
    val sandboxSupported = store.supportsNativeSandbox(draftHarness)
    val effectiveDraftSandbox = if (sandboxSupported) draftWorkspaceSandbox else false

    val currentBotHarness = bot?.harness.orEmpty().trim()
    val currentBotExplicitModel = if (bot?.modelInherited == true) "" else bot?.model.orEmpty().trim()
    val currentBotPermMode = store.clampPermissionMode(bot?.permissionMode, currentBotHarness.ifEmpty { draftHarness })
    val currentBotWorkspaceSandbox = bot?.workspaceSandbox == true

    val pendingPatch = buildChatSettingsPatch(
        currentHarness = currentBotHarness,
        currentExplicitModel = currentBotExplicitModel,
        currentPermMode = currentBotPermMode,
        nextHarness = draftHarness,
        nextModel = draftModel,
        nextPermMode = effectiveDraftPerm,
        currentWorkspaceSandbox = currentBotWorkspaceSandbox,
        nextWorkspaceSandbox = if (showSandboxOption) effectiveDraftSandbox else currentBotWorkspaceSandbox,
    )
    val hasChanges = pendingPatch.isNotEmpty()

    fun save() {
        if (saving) return
        if (pendingPatch.isEmpty()) {
            onDismiss()
            return
        }
        err = ""
        saving = true
        scope.launch {
            try {
                if (onCustomSave != null) {
                    onCustomSave(pendingPatch)
                } else {
                    store.updateBot(botId, pendingPatch)
                }
                onDismiss()
            } catch (e: Throwable) {
                err = errText(e, store.t("updateFailed"))
            } finally {
                saving = false
            }
        }
    }

    ModalBottomSheet(
        onDismissRequest = { if (!saving) onDismiss() },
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
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(start = 8.dp, end = 12.dp, bottom = 6.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                IconButton(onClick = onDismiss, enabled = !saving) {
                    Icon(
                        painter = painterResource(PebbleIcons.Close),
                        contentDescription = store.t("close"),
                        tint = p.text,
                    )
                }
                Text(
                    text = store.t("chatSettings"),
                    fontSize = PebbleFont.cardTitle,
                    fontWeight = FontWeight.SemiBold,
                    color = p.text,
                    modifier = Modifier.weight(1f),
                    textAlign = TextAlign.Center,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                FilledTonalButton(
                    onClick = { save() },
                    enabled = !saving,
                    shape = CircleShape,
                    contentPadding = PaddingValues(horizontal = 14.dp, vertical = 6.dp),
                    modifier = Modifier.testTag("chatSettings.done"),
                    colors = ButtonDefaults.filledTonalButtonColors(
                        containerColor = if (hasChanges) pal.accent else p.s1,
                        contentColor = if (hasChanges) pal.onAccent else p.text,
                        disabledContainerColor = p.s2,
                        disabledContentColor = p.mute,
                    ),
                ) {
                    LoadingContent(
                        loading = saving,
                        color = if (hasChanges) pal.onAccent else p.text,
                    ) {
                        Icon(
                            painter = painterResource(PebbleIcons.Check),
                            contentDescription = store.t("save"),
                            modifier = Modifier.size(18.dp),
                        )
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

            val trimmedQuery = searchQuery.trim()
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .weight(1f, fill = false)
                    .verticalScroll(scrollState)
                    .padding(horizontal = 16.dp, vertical = 8.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                if (activeThinkingMatch != null || supportedModes.size > 1 || showSandboxOption) {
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
                            Column(modifier = Modifier.fillMaxWidth()) {
                                if (activeThinkingMatch != null) {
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
                                                                    tint = pal.accent,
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
                                if (activeThinkingMatch != null && supportedModes.size > 1) {
                                    HorizontalDivider(
                                        modifier = Modifier.padding(horizontal = 16.dp),
                                        thickness = 0.5.dp,
                                        color = p.s2,
                                    )
                                }
                                if (supportedModes.size > 1) {
                                    Row(
                                        modifier = Modifier
                                            .fillMaxWidth()
                                            .padding(start = 16.dp, end = 6.dp, top = 4.dp, bottom = 4.dp),
                                        verticalAlignment = Alignment.CenterVertically,
                                    ) {
                                        Text(
                                            text = store.t("permMode"),
                                            color = p.text,
                                            fontSize = PebbleFont.body,
                                            modifier = Modifier.weight(1f),
                                        )
                                        Box {
                                            TextButton(
                                                onClick = { permMenuOpen = true },
                                                contentPadding = PaddingValues(horizontal = 8.dp, vertical = 4.dp),
                                            ) {
                                                Text(
                                                    text = store.t("permMode_$effectiveDraftPerm"),
                                                    color = if (effectiveDraftPerm == "plan") p.lilacInk else p.text2,
                                                    fontSize = PebbleFont.secondary,
                                                    fontWeight = FontWeight.Medium,
                                                )
                                                Spacer(Modifier.width(2.dp))
                                                Icon(
                                                    painter = painterResource(PebbleIcons.ExpandMore),
                                                    contentDescription = store.t("permMode"),
                                                    tint = p.mute,
                                                    modifier = Modifier.size(16.dp),
                                                )
                                            }
                                            DropdownMenu(
                                                expanded = permMenuOpen,
                                                onDismissRequest = { permMenuOpen = false },
                                                containerColor = p.card,
                                            ) {
                                                supportedModes.forEach { mode ->
                                                    val active = effectiveDraftPerm == mode
                                                    DropdownMenuItem(
                                                        text = {
                                                            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                                                Text(
                                                                    text = store.t("permMode_$mode"),
                                                                    color = p.text,
                                                                    fontSize = PebbleFont.body,
                                                                    fontWeight = if (active) FontWeight.SemiBold else FontWeight.Normal,
                                                                )
                                                                Text(
                                                                    text = store.t("permDesc_$mode"),
                                                                    color = p.mute,
                                                                    fontSize = PebbleFont.caption,
                                                                    maxLines = 2,
                                                                    overflow = TextOverflow.Ellipsis,
                                                                )
                                                            }
                                                        },
                                                        trailingIcon = if (active) {
                                                            {
                                                                Icon(
                                                                    painter = painterResource(PebbleIcons.Check),
                                                                    contentDescription = null,
                                                                    tint = pal.accent,
                                                                    modifier = Modifier.size(16.dp),
                                                                )
                                                            }
                                                        } else {
                                                            null
                                                        },
                                                        onClick = {
                                                            draftPermMode = mode
                                                            permMenuOpen = false
                                                        },
                                                    )
                                                }
                                            }
                                        }
                                    }
                                }
                                if (showSandboxOption) {
                                    if (activeThinkingMatch != null || supportedModes.size > 1) {
                                        HorizontalDivider(
                                            modifier = Modifier.padding(horizontal = 16.dp),
                                            thickness = 0.5.dp,
                                            color = p.s2,
                                        )
                                    }
                                    Row(
                                        modifier = Modifier
                                            .fillMaxWidth()
                                            .padding(horizontal = 16.dp, vertical = 10.dp),
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(12.dp),
                                    ) {
                                        Column(
                                            modifier = Modifier.weight(1f),
                                            verticalArrangement = Arrangement.spacedBy(2.dp),
                                        ) {
                                            Text(
                                                text = store.t("botWorkspaceSandbox"),
                                                color = if (sandboxSupported) p.text else p.mute,
                                                fontSize = PebbleFont.body,
                                            )
                                            Text(
                                                text = store.t(
                                                    if (sandboxSupported) "botWorkspaceSandboxHint" else "botWorkspaceSandboxUnsupported",
                                                ),
                                                color = p.mute,
                                                fontSize = PebbleFont.caption,
                                            )
                                        }
                                        PebbleSwitch(
                                            checked = effectiveDraftSandbox,
                                            enabled = sandboxSupported,
                                            onCheckedChange = { draftWorkspaceSandbox = it },
                                        )
                                    }
                                }
                            }
                        }
                    }
                }

                orderedHarnesses.forEach { harnessInfo ->
                    val isActiveHarness = harnessInfo.id == draftHarness
                    val isExpanded = harnessInfo.id in expandedHarnesses || orderedHarnesses.size == 1
                    val isLoading = harnessInfo.id in loadingHarnesses
                    val cachedModels = store.models[harnessInfo.id]
                    val harnessNames = store.modelNames[harnessInfo.id]
                    val allModels = cachedModels.orEmpty()
                    val harnessDefault = resolveHarnessDefaultModel(harnessInfo.id, store.settings)
                    val harnessDefaultDisplay = if (harnessDefault.isNotEmpty()) {
                        formatCompactModelSummary(harnessDefault, allModels, harnessNames, t = { store.t(it) })
                    } else {
                        ""
                    }
                    val defaultLabel = store.t("defaultModelLabel")

                    val groupedCatalog = remember(allModels) { groupModelVariants(allModels) }
                    val baseGroups = remember(groupedCatalog, isActiveHarness, draftModel) {
                        if (isActiveHarness && draftModel.isNotEmpty() && findGroupedModel(groupedCatalog, draftModel) == null) {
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
                    val showDefaultRow = trimmedQuery.isEmpty() ||
                        defaultLabel.contains(trimmedQuery, ignoreCase = true) ||
                        harnessDefault.contains(trimmedQuery, ignoreCase = true) ||
                        harnessDefaultDisplay.contains(trimmedQuery, ignoreCase = true)
                    val showCustomRow = isActiveHarness &&
                        trimmedQuery.isNotEmpty() &&
                        baseGroups.none { g ->
                            g.id.equals(trimmedQuery, ignoreCase = true) ||
                                resolveGroupDisplayName(g, harnessNames).equals(trimmedQuery, ignoreCase = true) ||
                                g.variants.any { it.modelId.equals(trimmedQuery, ignoreCase = true) }
                        }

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
                                                if (isExpanded) {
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
                                    val defaultSelected = isActiveHarness && draftModel.isEmpty()
                                    Row(
                                        modifier = Modifier
                                            .fillMaxWidth()
                                            .clickable {
                                                draftHarness = harnessInfo.id
                                                draftModel = ""
                                                draftPermMode = store.clampPermissionMode(draftPermMode, harnessInfo.id)
                                                if (!store.supportsNativeSandbox(harnessInfo.id)) {
                                                    draftWorkspaceSandbox = false
                                                }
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
                                                text = defaultLabel,
                                                color = p.text,
                                                fontSize = PebbleFont.body,
                                                fontWeight = if (defaultSelected) FontWeight.SemiBold else FontWeight.Normal,
                                                maxLines = 1,
                                                overflow = TextOverflow.Ellipsis,
                                            )
                                            if (harnessDefaultDisplay.isNotEmpty()) {
                                                Text(
                                                    text = harnessDefaultDisplay,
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
                                                tint = pal.accent,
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
                                        val selected = isActiveHarness &&
                                            draftModel.isNotEmpty() &&
                                            (draftModel == group.id || group.variants.any { it.modelId == draftModel })
                                        val displayName = resolveGroupDisplayName(group, harnessNames)
                                        val (routePrefix, _) = splitModelRoutePrefix(group.id)
                                        Row(
                                            modifier = Modifier
                                                .fillMaxWidth()
                                                .clickable {
                                                    draftHarness = harnessInfo.id
                                                    draftModel = pickModelVariant(group, preferredLevel, trimmedQuery)
                                                    draftPermMode = store.clampPermissionMode(draftPermMode, harnessInfo.id)
                                                    if (!store.supportsNativeSandbox(harnessInfo.id)) {
                                                        draftWorkspaceSandbox = false
                                                    }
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
                                                    tint = pal.accent,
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
                                                draftPermMode = store.clampPermissionMode(draftPermMode, harnessInfo.id)
                                                if (!store.supportsNativeSandbox(harnessInfo.id)) {
                                                    draftWorkspaceSandbox = false
                                                }
                                            }
                                            .padding(horizontal = 16.dp, vertical = 12.dp),
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                                    ) {
                                        Text(
                                            text = store.t("useCustomModel", mapOf("model" to trimmedQuery)),
                                            color = pal.accent,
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
                        .testTag("chatSettings.search"),
                )
            }
        }
    }
}
