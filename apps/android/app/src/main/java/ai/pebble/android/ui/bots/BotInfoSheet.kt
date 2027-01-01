package ai.pebble.android.ui.bots

import androidx.activity.compose.BackHandler
import androidx.annotation.DrawableRes
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.consumeWindowInsets
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.FilterChip
import androidx.compose.material3.FilterChipDefaults
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.NavigationRail
import androidx.compose.material3.NavigationRailItem
import androidx.compose.material3.NavigationRailItemDefaults
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.material3.rememberModalBottomSheetState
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
import androidx.compose.ui.input.nestedscroll.nestedScroll
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.BotTask
import ai.pebble.android.data.ModelOptionChoice
import ai.pebble.android.data.ModelOptionDescriptor
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.RoutineItem
import ai.pebble.android.data.applyBotSessionContextPatch
import ai.pebble.android.data.computeContextFillState
import ai.pebble.android.data.errText
import ai.pebble.android.data.formatFollowGlobalSummary
import ai.pebble.android.data.formatThinkingLevelLabel
import ai.pebble.android.data.getModelCatalogIndex
import ai.pebble.android.data.resolveActiveThinkingMatch
import ai.pebble.android.data.resolveEffectiveBotHarness
import ai.pebble.android.data.resolveEffectiveHarnessDefaultModel
import ai.pebble.android.data.resolveExplicitBotHarness
import ai.pebble.android.data.resolveMatchedOptionChoice
import ai.pebble.android.ui.chat.BotTasksBlock
import ai.pebble.android.ui.chat.ContextUsageDetailBlock
import ai.pebble.android.ui.chat.isThinkingOptionId
import ai.pebble.android.ui.chat.preserveThinkingOptionsForHarness
import ai.pebble.android.ui.chat.rememberContextThermal
import ai.pebble.android.ui.chat.resolveVisibleOptionDescriptors
import ai.pebble.android.ui.settings.HarnessModelInputWithMenu
import ai.pebble.android.ui.settings.SettingsTab
import ai.pebble.android.ui.theme.BotAppearancePicker
import ai.pebble.android.ui.theme.BotAvatar
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.ConfirmAlertDialog
import ai.pebble.android.ui.theme.ConfirmItem
import ai.pebble.android.ui.theme.LoadingContent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.PebbleSwitch
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.StatusTextBanner
import ai.pebble.android.ui.theme.clampBotTagInput
import ai.pebble.android.ui.theme.pebbleFieldColors
import ai.pebble.android.ui.theme.pebbleTopAppBarColors
import kotlinx.coroutines.launch
import java.util.Locale

enum class BotInfoSection(val titleKey: String, @DrawableRes val icon: Int) {
    OVERVIEW("botNavOverview", PebbleIcons.Forum),
    INSTRUCTIONS("botNavInstructions", PebbleIcons.Description),
    ROUTINES("tabRoutines", PebbleIcons.Schedule),
    MEMORY("tabMemory", PebbleIcons.Psychology),
    MODEL("botNavModel", PebbleIcons.Memory),
    WORKSPACE("botNavWorkspace", PebbleIcons.FolderShared),
    ADVANCED("botNavAdvanced", PebbleIcons.Tune),
}

@Composable
private fun BotRoutineStatusSummaryRow(
    store: PebbleStore,
    botId: String,
    onClick: () -> Unit,
) {
    val p = LocalPalette.current
    val list = store.routines[botId].orEmpty()
    val featured = list.firstOrNull { it.running == true }
        ?: list.firstOrNull { it.enabled != false && it.isErrorActive }
        ?: list.mapNotNull { rt ->
            val stamp = rt.lastRun?.finishedAt ?: rt.lastRun?.startedAt
            if (stamp.isNullOrBlank()) null else rt to stamp
        }.maxByOrNull { it.second }?.first
        ?: list.firstOrNull { it.enabled != false }
        ?: list.firstOrNull()

    Row(
        modifier = Modifier
            .fillMaxWidth()
            .clip(PebbleDimens.rowShape)
            .clickable(onClick = onClick)
            .padding(vertical = 4.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        if (featured != null) {
            val (statusText, statusColor, showDot) = when {
                featured.running == true -> Triple(store.t("rtStatusRunning"), p.sageInk, true)
                featured.isErrorActive -> Triple(store.t("rtStatusError"), p.danger, true)
                featured.isErrorAcked -> Triple(store.t("rtErrorAcked"), p.mute, false)
                featured.enabled != true -> Triple(store.t("rtDisabled"), p.mute, false)
                featured.lastRun?.status == "ok" -> Triple(store.t("rtStatusOk"), p.sageInk, true)
                featured.lastRun?.status == "silent" -> Triple(store.t("rtStatusSilent"), p.mute, false)
                else -> Triple(store.t("rtFilterEnabled"), p.sageInk, true)
            }
            val lastStamp = ai.pebble.android.data.formatShortTime(featured.lastRun?.finishedAt ?: featured.lastRun?.startedAt)
            val nextStamp = if (featured.enabled == true) ai.pebble.android.data.formatShortTime(featured.nextRunAt) else ""
            val timing = when {
                lastStamp.isNotEmpty() -> store.t("rtLastRun", mapOf("time" to lastStamp))
                nextStamp.isNotEmpty() -> store.t("rtNextAt", mapOf("time" to nextStamp))
                else -> ""
            }
            Icon(
                painter = painterResource(PebbleIcons.Schedule),
                contentDescription = null,
                tint = statusColor,
                modifier = Modifier.size(16.dp),
            )
            Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    Text(
                        text = featured.name ?: featured.id,
                        color = p.text,
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.Medium,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f, fill = false),
                    )
                    ai.pebble.android.ui.theme.StatusIndicator(text = statusText, color = statusColor, showDot = showDot)
                }
                if (timing.isNotEmpty()) {
                    Text(
                        text = timing,
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
            if (list.size > 1) {
                Text("${list.size}", color = p.mute, fontSize = PebbleFont.caption, fontFamily = MonoFont)
            }
        } else {
            Icon(
                painter = painterResource(PebbleIcons.Schedule),
                contentDescription = null,
                tint = p.mute,
                modifier = Modifier.size(16.dp),
            )
            Text(
                text = "${store.t("tabRoutines")} · ${store.t("rtEmpty")}",
                color = p.mute,
                fontSize = PebbleFont.secondary,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
        }
        Icon(
            painter = painterResource(PebbleIcons.ChevronRight),
            contentDescription = null,
            tint = p.mute,
            modifier = Modifier.size(16.dp),
        )
    }
}

@Composable
private fun GlobalSettingsJumpButton(
    label: String,
    @DrawableRes icon: Int,
    onClick: () -> Unit,
) {
    val p = LocalPalette.current
    FilledTonalButton(
        onClick = onClick,
        shape = PebbleDimens.rowShape,
        colors = ButtonDefaults.filledTonalButtonColors(
            containerColor = p.s1,
            contentColor = p.text,
        ),
        modifier = Modifier.fillMaxWidth(),
    ) {
        Icon(
            painter = painterResource(icon),
            contentDescription = null,
            tint = p.text2,
            modifier = Modifier.size(18.dp),
        )
        Spacer(Modifier.width(8.dp))
        Text(
            text = label,
            fontSize = PebbleFont.body,
            fontWeight = FontWeight.Medium,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
            modifier = Modifier.weight(1f),
        )
        Icon(
            painter = painterResource(PebbleIcons.ArrowOutward),
            contentDescription = null,
            tint = p.mute,
            modifier = Modifier.size(16.dp),
        )
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun BotInfoSheet(
    store: PebbleStore,
    botId: String,
    inSheet: Boolean = false,
    onClose: () -> Unit,
    onDeletedBot: () -> Unit,
    onOpenFiles: (String) -> Unit = {},
    onOpenFile: (String, String) -> Unit = { _, _ -> },
    onOpenTask: (BotTask) -> Unit = {},
    onOpenGlobalSettings: (SettingsTab) -> Unit = {},
) {
    val p = LocalPalette.current
    val compact = LocalConfiguration.current.screenWidthDp < 600
    val scope = rememberCoroutineScope()
    var detail by remember(botId) { mutableStateOf<BotStatus?>(null) }
    var loading by remember(botId) { mutableStateOf(false) }
    var appearOpen by remember(botId) { mutableStateOf(false) }
    var editName by remember(botId) { mutableStateOf("") }
    var editTag by remember(botId) { mutableStateOf("") }
    var editDesc by remember(botId) { mutableStateOf("") }
    var editAvatar by remember(botId) { mutableStateOf("") }
    var editColor by remember(botId) { mutableStateOf("") }
    var editInst by remember(botId) { mutableStateOf("") }
    var editHarness by remember(botId) { mutableStateOf("") }
    var editModel by remember(botId) { mutableStateOf("") }
    var editModelOptions by remember(botId) { mutableStateOf<Map<String, String>>(emptyMap()) }
    var openModelOptionMenuId by remember(botId) { mutableStateOf<String?>(null) }
    var editSubagentHarness by remember(botId) { mutableStateOf("") }
    var editSubagentModel by remember(botId) { mutableStateOf("") }
    var editPrivate by remember(botId) { mutableStateOf(false) }
    var editRecentMessages by remember(botId) { mutableStateOf("") }
    var editDesktopTarget by remember(botId) { mutableStateOf("") }
    var editProjectTarget by remember(botId) { mutableStateOf("") }
    var editBrowserMode by remember(botId) { mutableStateOf("") }
    var editPermMode by remember(botId) { mutableStateOf("") }
    var editWorkspaceSandbox by remember(botId) { mutableStateOf(false) }
    var editCoordCanApprove by remember(botId) { mutableStateOf("") }
    var editRestrictProjects by remember(botId) { mutableStateOf(false) }
    var editAllowedProjects by remember(botId) { mutableStateOf<Set<String>>(emptySet()) }
    var editEnvRefs by remember(botId) { mutableStateOf<List<String>>(emptyList()) }
    var saving by remember(botId) { mutableStateOf(false) }
    var err by remember(botId) { mutableStateOf("") }
    var confirm by remember(botId) { mutableStateOf<ConfirmItem?>(null) }
    var unsavedAlertOpen by remember(botId) { mutableStateOf(false) }
    var pendingGlobalTab by remember(botId) { mutableStateOf<SettingsTab?>(null) }
    var pendingOpenFile by remember(botId) { mutableStateOf<Pair<String, String>?>(null) }
    var pendingBackToCompactList by remember(botId) { mutableStateOf(false) }
    var selectedSection by remember(botId) { mutableStateOf(BotInfoSection.OVERVIEW) }
    var compactSection by remember(botId) { mutableStateOf<BotInfoSection?>(null) }
    var editingRoutine by remember(botId) { mutableStateOf<RoutineItem?>(null) }
    var creatingRoutine by remember(botId) { mutableStateOf(false) }
    var permMenuOpen by remember(botId) { mutableStateOf(false) }
    var coordApproveMenuOpen by remember(botId) { mutableStateOf(false) }
    var projectMenuOpen by remember(botId) { mutableStateOf(false) }
    var screenMenuOpen by remember(botId) { mutableStateOf(false) }
    var browserMenuOpen by remember(botId) { mutableStateOf(false) }

    val index = store.bots.indexOfFirst { it.id == botId }
    val bot = if (index >= 0) store.bots[index] else null
    val active = detail ?: bot
    val pal = p.bot(botId, index, editColor.ifEmpty { active?.color })
    val canBindDesktop = store.supports("bot.desktop_binding")
    val canIsolateBrowser = store.supports("bot.browser_isolation")
    val recentMessagesPlaceholder = remember(store.settings, store.langRevision) {
        val globalN = (store.settings?.sessionContext?.recentMessages ?: 16).coerceIn(0, 100)
        store.t("botRecentMessagesPh", mapOf("n" to globalN))
    }

    fun normalizeBotModelOptions(opts: Map<String, String>?): Map<String, String> =
        opts.orEmpty().entries.mapNotNull { (k, v) ->
            val nk = k.trim()
            val nv = v.trim()
            if (nk.isNotEmpty() && nv.isNotEmpty()) nk to nv else null
        }.toMap()

    fun coordApproveDraftOf(b: BotStatus?): String = when (b?.coordinatorCanApprove) {
        true -> "true"
        false -> "false"
        null -> ""
    }

    val origHarness = resolveExplicitBotHarness(active)
    val origEffectiveHarness = resolveEffectiveBotHarness(active, store.settings)
    val effectiveEditHarness = editHarness.trim()
        .ifEmpty { store.settings?.defaultHarness.orEmpty().trim() }
        .ifEmpty { origEffectiveHarness }
    val globalFollowSummary = remember(store.settings, store.modelsGeneration, store.langRevision) {
        formatFollowGlobalSummary(store.settings, store.models, store.modelNames, store::t)
    }

    val dirty = remember(
        active, detail, store.settings, editName, editTag, editDesc, editAvatar, editColor,
        editHarness, origHarness, effectiveEditHarness, origEffectiveHarness,
        editModel, editModelOptions, editSubagentHarness, editSubagentModel, editPrivate, editRecentMessages, editDesktopTarget,
        editProjectTarget, editBrowserMode, editPermMode, editWorkspaceSandbox, editCoordCanApprove, editInst,
        editRestrictProjects, editAllowedProjects, editEnvRefs, canBindDesktop, canIsolateBrowser,
    ) {
        val activePerm = store.clampBotPermissionModeSelection(store.resolveExplicitBotPermissionMode(active), origEffectiveHarness)
        val effectiveEditPerm = store.clampBotPermissionModeSelection(editPermMode, effectiveEditHarness)
        val effectiveEditSandbox = if (store.supportsNativeSandbox(effectiveEditHarness)) editWorkspaceSandbox else false
        val baseModel = (if (active?.modelInherited == true) "" else active?.model.orEmpty()).trim()
        val baseModelOptions = normalizeBotModelOptions(active?.modelOptions)
        val effectiveModelOptions = normalizeBotModelOptions(editModelOptions)
        val baseRecent = active?.sessionContext?.recentMessages?.toString().orEmpty()
        val baseAllowed = active?.allowedProjects.orEmpty().map { it.trim() }.filter { it.isNotEmpty() }.toSet()
        val effectiveAllowed = if (editRestrictProjects) editAllowedProjects else emptySet()
        val baseEnvRefs = normalizeVaultEnvRefs(active?.envRefs)
        val effectiveEnvRefs = normalizeVaultEnvRefs(editEnvRefs)
        val origCoordCanApprove = coordApproveDraftOf(active)
        active != null && (
            editName != (active.name ?: botId) ||
                editTag != active.tag.orEmpty() ||
                editDesc != active.description.orEmpty() ||
                editAvatar != active.avatar.orEmpty() ||
                editColor != active.color.orEmpty() ||
                editHarness.trim() != origHarness ||
                editModel.trim() != baseModel ||
                effectiveModelOptions != baseModelOptions ||
                editSubagentHarness.trim() != active.subagentHarness.orEmpty().trim() ||
                editSubagentModel.trim() != active.subagentModel.orEmpty().trim() ||
                editPrivate != (active.privateSessions == true) ||
                editRecentMessages.trim() != baseRecent ||
                (canBindDesktop && editDesktopTarget != active.desktopTarget.orEmpty()) ||
                editProjectTarget != active.projectTarget.orEmpty() ||
                (canIsolateBrowser && editBrowserMode != active.browserMode.orEmpty()) ||
                effectiveEditPerm != activePerm ||
                effectiveEditSandbox != active.workspaceSandbox ||
                editCoordCanApprove != origCoordCanApprove ||
                effectiveAllowed != baseAllowed ||
                effectiveEnvRefs != baseEnvRefs ||
                editInst != detail?.instructions.orEmpty()
            )
    }

    val desktopTargetOptions = remember(store.desktopTargets, botId, editDesktopTarget) {
        val opts = mutableListOf("" to store.t("deskBindDefault"))
        val seen = linkedSetOf("")
        store.desktopTargets.forEach { tr ->
            val label = store.desktopTargetDisplayName(tr)
            if (seen.add(tr.id)) { opts.add(tr.id to label) }
            if (tr.virtual != true && tr.virtualSupported == true) {
                val rvid = if (tr.id == "local") "virtual:$botId" else "${tr.id}:virtual:$botId"
                if (seen.add(rvid)) { opts.add(rvid to store.t("deskBindRemoteVirtual", mapOf("name" to label))) }
            }
        }
        if (editDesktopTarget.isNotEmpty() && seen.add(editDesktopTarget)) {
            opts.add(editDesktopTarget to store.t("deskBindOfflineTag", mapOf("id" to editDesktopTarget)))
        }
        opts
    }
    val projectTargetOptions = remember(store.projects, editProjectTarget, store.langRevision) {
        val opts = mutableListOf("" to store.t("botProjectTargetNone"))
        val seen = linkedSetOf("")
        store.projects.forEach { proj ->
            val pid = proj.config.id
            val pname = proj.config.displayName
            if (seen.add(pid)) { opts.add(pid to pname) }
            proj.mounts.forEach { m ->
                val value = "$pid@${m.nodeId}"
                if (seen.add(value)) { opts.add(value to "$pname @ ${m.displayNodeName}") }
            }
        }
        if (editProjectTarget.isNotEmpty() && seen.add(editProjectTarget)) {
            opts.add(editProjectTarget to store.t("botProjectTargetMissing", mapOf("target" to editProjectTarget)))
        }
        opts
    }
    val browserModeOptions = remember(store.langPref) {
        listOf("" to store.t("browserModeAuto"), "isolated" to store.t("browserModeIsolated"), "attach" to store.t("browserModeAttach"))
    }

    fun apply(d: BotStatus) {
        detail = d
        editName = d.name ?: botId
        editTag = d.tag.orEmpty()
        editDesc = d.description.orEmpty()
        editAvatar = d.avatar.orEmpty()
        editColor = d.color.orEmpty()
        editHarness = resolveExplicitBotHarness(d)
        editModel = (if (d.modelInherited == true) "" else d.model.orEmpty()).trim()
        editModelOptions = normalizeBotModelOptions(d.modelOptions)
        editSubagentHarness = d.subagentHarness.orEmpty().trim()
        editSubagentModel = d.subagentModel.orEmpty().trim()
        editInst = d.instructions.orEmpty()
        editPrivate = d.privateSessions == true
        editRecentMessages = d.sessionContext?.recentMessages?.toString().orEmpty()
        editDesktopTarget = d.desktopTarget.orEmpty()
        editProjectTarget = d.projectTarget.orEmpty()
        editBrowserMode = d.browserMode.orEmpty()
        val effH = resolveEffectiveBotHarness(d, store.settings)
        editPermMode = store.clampBotPermissionModeSelection(store.resolveExplicitBotPermissionMode(d), effH)
        editWorkspaceSandbox = d.workspaceSandbox
        editCoordCanApprove = coordApproveDraftOf(d)
        val allowed = d.allowedProjects.orEmpty().map { it.trim() }.filter { it.isNotEmpty() }.toSet()
        editAllowedProjects = allowed
        editRestrictProjects = allowed.isNotEmpty()
        editEnvRefs = normalizeVaultEnvRefs(d.envRefs)
        if (effH.isNotEmpty()) {
            scope.launch { runCatching { store.loadModels(effH) } }
        }
        if (editSubagentHarness.isNotEmpty()) {
            scope.launch { runCatching { store.loadModels(editSubagentHarness) } }
        }
    }

    LaunchedEffect(botId) {
        val src = detail ?: bot
        editName = src?.name ?: botId
        editTag = src?.tag.orEmpty()
        editDesc = src?.description.orEmpty()
        editAvatar = src?.avatar.orEmpty()
        editColor = src?.color.orEmpty()
        editHarness = resolveExplicitBotHarness(src)
        editModel = (if (src?.modelInherited == true) "" else src?.model.orEmpty()).trim()
        editModelOptions = normalizeBotModelOptions(src?.modelOptions)
        editSubagentHarness = src?.subagentHarness.orEmpty().trim()
        editSubagentModel = src?.subagentModel.orEmpty().trim()
        editInst = detail?.instructions.orEmpty()
        editPrivate = src?.privateSessions == true
        editRecentMessages = src?.sessionContext?.recentMessages?.toString().orEmpty()
        editDesktopTarget = src?.desktopTarget.orEmpty()
        editProjectTarget = src?.projectTarget.orEmpty()
        editBrowserMode = src?.browserMode.orEmpty()
        val effH = resolveEffectiveBotHarness(src, store.settings)
        editPermMode = store.clampBotPermissionModeSelection(store.resolveExplicitBotPermissionMode(src), effH)
        editWorkspaceSandbox = src?.workspaceSandbox == true
        editCoordCanApprove = coordApproveDraftOf(src)
        val initialAllowed = src?.allowedProjects.orEmpty().map { it.trim() }.filter { it.isNotEmpty() }.toSet()
        editAllowedProjects = initialAllowed
        editRestrictProjects = initialAllowed.isNotEmpty()
        editEnvRefs = normalizeVaultEnvRefs(src?.envRefs)
        loading = true
        scope.launch { runCatching { store.refreshDesktopTargets() } }
        scope.launch { if (store.supports("projects")) runCatching { store.refreshProjects() } }
        scope.launch { if (store.settings == null) runCatching { store.loadSettings() }; val loadH = resolveEffectiveBotHarness(src, store.settings); if (loadH.isNotEmpty()) runCatching { store.loadModels(loadH) } }
        scope.launch { if (store.isConnected) runCatching { store.fetchRoutines(botId) } }
        scope.launch { if (store.isConnected) runCatching { store.fetchBotTasks(botId) } }
        scope.launch { if (store.isConnected) runCatching { store.fetchPinnedArtifacts(botId) } }
        runCatching { store.botDetail(botId) }.getOrNull()?.let { apply(it) }
        loading = false
    }

    suspend fun saveNow(): Boolean {
        val n = editName.trim()
        if (n.isEmpty()) { err = store.t("nameRequired"); return false }
        err = ""
        saving = true
        return try {
            val cleanEditHarness = editHarness.trim()
            val harnessChanged = cleanEditHarness != origHarness
            val baseModel = (if (active?.modelInherited == true) "" else active?.model.orEmpty()).trim()
            val cleanEditModel = editModel.trim()
            val baseModelOptions = normalizeBotModelOptions(active?.modelOptions)
            val effectiveModelOptions = normalizeBotModelOptions(editModelOptions)
            val origPermMode = store.clampBotPermissionModeSelection(store.resolveExplicitBotPermissionMode(active), origEffectiveHarness)
            val nextPermMode = store.clampBotPermissionModeSelection(editPermMode, effectiveEditHarness)
            val origCoordCanApprove = coordApproveDraftOf(active)
            val payload = mutableMapOf<String, Any?>(
                "name" to n,
                "tag" to editTag.trim(),
                "description" to editDesc.trim(),
                "avatar" to editAvatar,
                "color" to editColor,
                "subagentHarness" to editSubagentHarness.trim(),
                "subagentModel" to editSubagentModel.trim(),
                "instructions" to editInst,
                "privateSessions" to editPrivate,
            )
            if (harnessChanged) {
                payload["harness"] = cleanEditHarness
            }
            if (cleanEditModel != baseModel || (harnessChanged && cleanEditModel.isEmpty())) {
                payload["model"] = cleanEditModel
            }
            if (effectiveModelOptions != baseModelOptions || harnessChanged) {
                payload["modelOptions"] = effectiveModelOptions
            }
            if (nextPermMode != origPermMode || harnessChanged) {
                payload["permissionMode"] = nextPermMode
            }
            if (canBindDesktop) payload["desktopTarget"] = editDesktopTarget
            payload["projectTarget"] = editProjectTarget
            if (canIsolateBrowser) payload["browserMode"] = editBrowserMode
            val effectiveSandbox = if (store.supportsNativeSandbox(effectiveEditHarness)) editWorkspaceSandbox else false
            if (effectiveSandbox != (active?.workspaceSandbox == true) || harnessChanged) { payload["workspaceSandbox"] = effectiveSandbox }
            if (editCoordCanApprove != origCoordCanApprove) {
                if (editCoordCanApprove.isEmpty()) {
                    payload["clearCoordinatorCanApprove"] = true
                } else {
                    payload["coordinatorCanApprove"] = editCoordCanApprove == "true"
                }
            }
            val baseAllowed = active?.allowedProjects.orEmpty().map { it.trim() }.filter { it.isNotEmpty() }.toSet()
            val effectiveAllowed = if (editRestrictProjects) editAllowedProjects else emptySet()
            if (effectiveAllowed != baseAllowed) {
                val ordered = store.projects.map { it.config.id }.filter { it in effectiveAllowed } +
                    effectiveAllowed.filter { id -> store.projects.none { it.config.id == id } }.sorted()
                payload["allowedProjects"] = ordered
            }
            val baseEnvRefs = normalizeVaultEnvRefs(active?.envRefs)
            val effectiveEnvRefs = normalizeVaultEnvRefs(editEnvRefs)
            if (effectiveEnvRefs != baseEnvRefs) { payload["envRefs"] = effectiveEnvRefs }
            applyBotSessionContextPatch(payload, active?.sessionContext, editRecentMessages)
            store.updateBot(botId, payload)
            apply(store.botDetail(botId))
            true
        } catch (e: Throwable) {
            err = errText(e, store.t("saveFailed"))
            false
        } finally {
            saving = false
        }
    }

    fun requestClose() {
        if (compact && compactSection != null) {
            if (dirty && !saving) {
                pendingGlobalTab = null
                pendingOpenFile = null
                pendingBackToCompactList = true
                unsavedAlertOpen = true
            } else {
                compactSection = null
            }
            return
        }
        if (dirty && !saving) {
            pendingGlobalTab = null
            pendingOpenFile = null
            pendingBackToCompactList = false
            unsavedAlertOpen = true
        } else {
            onClose()
        }
    }

    fun requestOpenGlobal(tab: SettingsTab) {
        if (dirty && !saving) {
            pendingGlobalTab = tab
            pendingOpenFile = null
            pendingBackToCompactList = false
            unsavedAlertOpen = true
        } else {
            onOpenGlobalSettings(tab)
        }
    }

    fun requestOpenFile(path: String, title: String) {
        if (dirty && !saving) {
            pendingGlobalTab = null
            pendingOpenFile = path to title
            pendingBackToCompactList = false
            unsavedAlertOpen = true
        } else {
            onOpenFile(path, title)
        }
    }

    BackHandler(enabled = !inSheet && ((compact && compactSection != null) || (dirty && !saving))) {
        requestClose()
    }

    if (unsavedAlertOpen) {
        val targetGlobal = pendingGlobalTab
        val targetFile = pendingOpenFile
        val backToList = pendingBackToCompactList
        AlertDialog(
            onDismissRequest = { unsavedAlertOpen = false; pendingGlobalTab = null; pendingOpenFile = null; pendingBackToCompactList = false },
            containerColor = p.card,
            title = { Text(store.t("unsavedTitle"), color = p.text, fontSize = PebbleFont.title, fontWeight = FontWeight.Bold) },
            text = { Text(store.t("unsavedDesc"), color = p.text2, fontSize = PebbleFont.body) },
            confirmButton = {
                TextButton(
                    enabled = !saving,
                    onClick = {
                        unsavedAlertOpen = false
                        pendingGlobalTab = null
                        pendingOpenFile = null
                        pendingBackToCompactList = false
                        scope.launch {
                            if (saveNow()) {
                                when {
                                    targetGlobal != null -> onOpenGlobalSettings(targetGlobal)
                                    targetFile != null -> onOpenFile(targetFile.first, targetFile.second)
                                    backToList -> compactSection = null
                                    else -> onClose()
                                }
                            }
                        }
                    },
                ) {
                    Text(store.t(if (targetGlobal != null) "saveAndSwitch" else "saveAndLeave"), color = pal.accent, fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold)
                }
            },
            dismissButton = {
                Row {
                    TextButton(onClick = {
                        unsavedAlertOpen = false
                        pendingGlobalTab = null
                        pendingOpenFile = null
                        pendingBackToCompactList = false
                        when {
                            targetGlobal != null -> onOpenGlobalSettings(targetGlobal)
                            targetFile != null -> onOpenFile(targetFile.first, targetFile.second)
                            backToList -> compactSection = null
                            else -> onClose()
                        }
                    }) {
                        Text(store.t("discardChanges"), color = p.danger, fontSize = PebbleFont.body)
                    }
                    TextButton(onClick = { unsavedAlertOpen = false; pendingGlobalTab = null; pendingOpenFile = null; pendingBackToCompactList = false }) {
                        Text(store.t("cancel"), color = p.text2, fontSize = PebbleFont.body)
                    }
                }
            },
        )
    }

    if (creatingRoutine || editingRoutine != null) {
        ModalBottomSheet(
            onDismissRequest = { creatingRoutine = false; editingRoutine = null },
            sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
            containerColor = p.page,
        ) {
            RoutineEditorSheet(
                store = store,
                botId = botId,
                routine = editingRoutine,
                onDismiss = { creatingRoutine = false; editingRoutine = null },
            )
        }
    }

    ConfirmAlertDialog(item = confirm, onDismiss = { confirm = null })
    val scrollBehavior = TopAppBarDefaults.pinnedScrollBehavior()

    Scaffold(
        modifier = Modifier.nestedScroll(scrollBehavior.nestedScrollConnection),
        containerColor = p.page,
        topBar = {
            TopAppBar(
                scrollBehavior = scrollBehavior,
                windowInsets = if (inSheet) WindowInsets(0) else TopAppBarDefaults.windowInsets,
                colors = pebbleTopAppBarColors(containerColor = p.page, scrolledContainerColor = p.card),
                navigationIcon = {
                    IconButton(onClick = { requestClose() }) {
                        Icon(
                            painterResource(if (inSheet) PebbleIcons.Close else PebbleIcons.ArrowBack),
                            contentDescription = store.t(if (inSheet) "close" else "back"),
                            tint = p.text,
                        )
                    }
                },
                title = {
                    Text(
                        text = if (compact && compactSection != null) store.t(compactSection!!.titleKey) else (active?.displayName ?: store.t("botFullInfo")),
                        fontSize = PebbleFont.title,
                        fontWeight = FontWeight.Bold,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                },
                actions = {
                    if (!compact || compactSection != null) {
                        TextButton(
                            onClick = { scope.launch { saveNow() } },
                            enabled = dirty && editName.trim().isNotEmpty() && !saving,
                        ) {
                            LoadingContent(loading = saving, color = pal.accent) {
                                Text(
                                    text = store.t("save"),
                                    color = if (dirty && editName.trim().isNotEmpty()) pal.accent else p.mute,
                                    fontSize = PebbleFont.body,
                                    fontWeight = FontWeight.SemiBold,
                                )
                            }
                        }
                    }
                },
            )
        },
    ) { innerPadding ->
        val scrollState = rememberScrollState()
        LaunchedEffect(selectedSection, compactSection) { scrollState.scrollTo(0) }

        val sectionBody: @Composable () -> Unit = {
            Column(
                modifier = Modifier
                    .widthIn(max = 680.dp)
                    .fillMaxWidth()
                    .verticalScroll(scrollState)
                    .padding(horizontal = 12.dp, vertical = 8.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                if (err.isNotEmpty()) {
                    SectionCard { Box(modifier = Modifier.padding(14.dp)) { StatusTextBanner(text = err, error = true) } }
                }

                when (selectedSection) {
                BotInfoSection.OVERVIEW -> {
                // 1. Identity & Appearance + Session Stats
                SectionHeader(store.t("botSecIdentity"))
                SectionCard {
                    Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(14.dp)) {
                            BotAvatar(id = botId, size = 56.dp, index = index, avatar = editAvatar, color = editColor, interactive = true)
                            Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                OutlinedTextField(
                                    value = editName,
                                    onValueChange = { editName = it },
                                    placeholder = { Text(store.t("botNamePh")) },
                                    singleLine = true,
                                    textStyle = TextStyle(fontSize = PebbleFont.cardTitle, fontWeight = FontWeight.SemiBold),
                                    shape = PebbleDimens.rowShape,
                                    colors = pebbleFieldColors(),
                                    modifier = Modifier.fillMaxWidth(),
                                )
                                Text("@$botId", color = p.mute, fontSize = PebbleFont.secondary, fontFamily = MonoFont)
                            }
                        }
                        OutlinedTextField(
                            value = editTag,
                            onValueChange = { editTag = clampBotTagInput(it) },
                            label = { Text(store.t("botTag"), fontSize = PebbleFont.secondary) },
                            placeholder = { Text(store.t("botTagPh")) },
                            singleLine = true,
                            shape = PebbleDimens.rowShape,
                            colors = pebbleFieldColors(),
                            modifier = Modifier.fillMaxWidth(),
                        )
                        OutlinedTextField(
                            value = editDesc,
                            onValueChange = { editDesc = it },
                            placeholder = { Text(store.t("descPh")) },
                            minLines = 1,
                            maxLines = 4,
                            shape = PebbleDimens.rowShape,
                            colors = pebbleFieldColors(),
                            modifier = Modifier.fillMaxWidth(),
                        )
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(PebbleDimens.rowShape)
                                .clickable { appearOpen = !appearOpen }
                                .padding(horizontal = 4.dp, vertical = 8.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Text(store.t("appearance"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                            Icon(painterResource(if (appearOpen) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore), contentDescription = null, tint = p.mute)
                        }
                        AnimatedVisibility(visible = appearOpen) {
                            BotAppearancePicker(
                                botId = botId,
                                index = index,
                                avatar = editAvatar,
                                color = editColor,
                                accent = pal.accent,
                                onAvatarChange = { editAvatar = it },
                                onColorChange = { editColor = it },
                            )
                        }
                        CardDivider()
                        DetailRow(store.t("statTurns"), "${active?.session?.turnCount ?: 0}")
                        CardDivider()
                        DetailRow(store.t("statCost"), ai.pebble.android.data.formatCostUsd(active?.session?.totalCostUsd ?: 0.0))
                        val infoFill = computeContextFillState(
                            session = active?.session,
                            fallbackWindowTokens = store.effectiveContextWindowTokensFor(botId, active?.sessionContext),
                        )
                        val infoThermal = if (ai.pebble.android.data.ChatDetailVisibility.showContextCache(store.resolvedUIMode)) {
                            rememberContextThermal(
                                session = active?.session,
                                fallbackTtlSec = store.effectiveFallbackTtlSecFor(botId, active?.sessionContext),
                            )
                        } else {
                            null
                        }
                        if (infoFill != null) {
                            CardDivider()
                            ContextUsageDetailBlock(store = store, fill = infoFill, thermal = infoThermal)
                        }
                    }
                }

                // Pinned Artifacts (hidden when empty)
                PinnedArtifactsBlock(
                    store = store,
                    botId = botId,
                    onOpenFile = { path, title -> requestOpenFile(path, title) },
                    onError = { err = it },
                    hideWhenEmpty = true,
                    showCount = true,
                    sectionTestTag = "botInfoPinnedArtifactsOverview",
                )

                // Tasks History
                BotTasksBlock(store = store, botId = botId, onSelectTask = onOpenTask, onError = { err = it })
                }

                BotInfoSection.ROUTINES -> {
                // Routines Management
                RoutinesBlock(
                    store = store,
                    botId = botId,
                    onCreate = { creatingRoutine = true },
                    onEdit = { editingRoutine = it },
                    onSelectTask = { taskId, title ->
                        val existing = store.tasks[botId]?.firstOrNull { it.id == taskId }
                        onOpenTask(existing ?: BotTask(id = taskId, botId = botId, kind = "routine", title = title.orEmpty(), status = "completed"))
                    },
                    onError = { err = it },
                )
                }

                BotInfoSection.MEMORY -> {
                // Memory Management
                BotMemorySection(store = store, botId = botId, pal = pal, onError = { err = it }, onConfirm = { confirm = it })
                }

                BotInfoSection.INSTRUCTIONS -> {
                // 2. Promoted AGENTS.md Instructions
                SectionHeader(store.t("botSecInstructions"))
                SectionCard {
                    Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        if (loading && detail == null) {
                            CircularProgressIndicator(modifier = Modifier.size(20.dp), strokeWidth = 2.dp, color = pal.accent)
                        } else {
                            OutlinedTextField(
                                value = editInst,
                                onValueChange = { editInst = it },
                                placeholder = { Text(store.t("agentsPh"), fontFamily = MonoFont) },
                                textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                                minLines = 10,
                                maxLines = 24,
                                shape = PebbleDimens.rowShape,
                                colors = pebbleFieldColors(),
                                modifier = Modifier.fillMaxWidth(),
                            )
                        }
                    }
                }
                }

                BotInfoSection.MODEL -> {
                // 3. Model & Execution Policy (unified Harness + Model picker)
                SectionHeader(store.t("botSecModelPolicy"))
                SectionCard {
                    Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                        HarnessModelInputWithMenu(
                            harness = editHarness,
                            model = editModel,
                            placeholder = store.t("inheritDefaultPh"),
                            store = store,
                            allowFollowParent = true,
                            followParentLabel = store.t("followGlobalDefault"),
                            followParentSub = globalFollowSummary,
                            onSelect = { nextH, nextM ->
                                val cleanH = nextH.trim()
                                val cleanM = nextM.trim()
                                if (cleanH != editHarness.trim()) {
                                    editHarness = cleanH
                                    val resolvedNextH = cleanH.ifEmpty { store.settings?.defaultHarness.orEmpty().trim() }.ifEmpty { origEffectiveHarness }
                                    editPermMode = store.clampBotPermissionModeSelection(editPermMode, resolvedNextH)
                                    if (!store.supportsNativeSandbox(resolvedNextH)) {
                                        editWorkspaceSandbox = false
                                    }
                                    val nextDescs = store.settings?.harnesses?.firstOrNull { it.id == resolvedNextH }?.modelOptions.orEmpty()
                                    editModelOptions = preserveThinkingOptionsForHarness(editModelOptions, nextDescs)
                                    openModelOptionMenuId = null
                                    if (resolvedNextH.isNotEmpty()) {
                                        scope.launch { runCatching { store.loadModels(resolvedNextH) } }
                                    }
                                }
                                editModel = cleanM
                            },
                            label = store.t("statModel"),
                            title = store.t("statModel"),
                            accentColor = pal.accent,
                        )
                        if (editHarness.isBlank() && editModel.isBlank()) {
                            Text(
                                text = store.t("followGlobalHarnessModelHint"),
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                            )
                        } else if (editModel.isBlank()) {
                            Text(
                                text = store.t("botInheritedFromGlobal"),
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                            )
                        }
                        val editHarnessInfo = store.settings?.harnesses?.firstOrNull { it.id == effectiveEditHarness }
                        val fallbackDefModel = resolveEffectiveHarnessDefaultModel(
                            effectiveEditHarness,
                            store.settings,
                            if (effectiveEditHarness == origEffectiveHarness) active?.model.orEmpty().trim() else "",
                        )
                        val activeThinkingMatch = remember(store.settings, effectiveEditHarness, editModel, fallbackDefModel, store.modelsGeneration) {
                            resolveActiveThinkingMatch(
                                draftHarness = effectiveEditHarness,
                                draftModel = editModel,
                                orderedHarnesses = store.settings?.harnesses.orEmpty(),
                                allowDefault = true,
                                unifiedHarnessMode = true,
                                defaultModelRaw = fallbackDefModel,
                                settings = store.settings,
                                catalogIndexFor = { hId -> getModelCatalogIndex(store.models[hId], store.modelNames[hId]) },
                            )
                        }
                        val visibleModelOptions = remember(editHarnessInfo, activeThinkingMatch) {
                            resolveVisibleOptionDescriptors(editHarnessInfo?.modelOptions.orEmpty(), activeThinkingMatch)
                        }
                        visibleModelOptions.forEach { opt: ModelOptionDescriptor ->
                            val keyName = "modelOption_${opt.id}"
                            val translated = store.t(keyName)
                            val optLabel = if (translated != keyName) translated else if (isThinkingOptionId(opt.id)) store.t("thinkingLevel") else opt.label?.takeIf { it.isNotBlank() } ?: opt.id
                            if (opt.kind == "boolean") {
                                val checked = editModelOptions[opt.id]?.lowercase() == "true"
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                                ) {
                                    Text(text = optLabel, color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                                    PebbleSwitch(
                                        checked = checked,
                                        enabled = !saving,
                                        onCheckedChange = { on ->
                                            editModelOptions = if (on) editModelOptions + (opt.id to "true") else editModelOptions - opt.id
                                        },
                                    )
                                }
                            } else {
                                val thinkingOpt = isThinkingOptionId(opt.id)
                                val choices = opt.effectiveChoices
                                fun choiceLbl(c: ModelOptionChoice): String {
                                    if (thinkingOpt) {
                                        return formatThinkingLevelLabel(c.value, c.label, store::t)
                                    }
                                    return c.label?.takeIf { it.isNotBlank() } ?: c.value
                                }
                                val curVal = editModelOptions[opt.id].orEmpty()
                                val curChoice = resolveMatchedOptionChoice(curVal, choices, thinkingOpt)
                                val curLabel = if (curVal.isEmpty()) {
                                    store.t("defaultModelLabel")
                                } else if (curChoice != null) {
                                    choiceLbl(curChoice)
                                } else if (thinkingOpt) {
                                    formatThinkingLevelLabel(curVal, translate = store::t)
                                } else {
                                    curVal
                                }
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    Text(text = optLabel, color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                                    Box {
                                        TextButton(onClick = { openModelOptionMenuId = opt.id }) {
                                            Text(text = curLabel, color = p.text2, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium)
                                            Spacer(Modifier.width(2.dp))
                                            Icon(painter = painterResource(PebbleIcons.ExpandMore), contentDescription = optLabel, tint = p.mute, modifier = Modifier.size(16.dp))
                                        }
                                        DropdownMenu(expanded = openModelOptionMenuId == opt.id, onDismissRequest = { openModelOptionMenuId = null }, containerColor = p.card) {
                                            DropdownMenuItem(
                                                text = { Text(text = store.t("defaultModelLabel"), color = p.text, fontSize = PebbleFont.body, fontWeight = if (curVal.isEmpty()) FontWeight.SemiBold else FontWeight.Normal) },
                                                trailingIcon = if (curVal.isEmpty()) {
                                                    { Icon(painter = painterResource(PebbleIcons.Check), contentDescription = null, tint = pal.accent, modifier = Modifier.size(16.dp)) }
                                                } else { null },
                                                onClick = { editModelOptions = editModelOptions - opt.id; openModelOptionMenuId = null },
                                            )
                                            choices.forEach { choice ->
                                                val isSel = curChoice?.value == choice.value || curVal.equals(choice.value, ignoreCase = true)
                                                DropdownMenuItem(
                                                    text = { Text(text = choiceLbl(choice), color = p.text, fontSize = PebbleFont.body, fontWeight = if (isSel) FontWeight.SemiBold else FontWeight.Normal) },
                                                    trailingIcon = if (isSel) {
                                                        { Icon(painter = painterResource(PebbleIcons.Check), contentDescription = null, tint = pal.accent, modifier = Modifier.size(16.dp)) }
                                                    } else { null },
                                                    onClick = { editModelOptions = editModelOptions + (opt.id to choice.value); openModelOptionMenuId = null },
                                                )
                                            }
                                        }
                                    }
                                }
                            }
                        }
                        CardDivider()
                        val hasSubOverride = editSubagentHarness.trim().isNotEmpty() || editSubagentModel.trim().isNotEmpty()
                        HarnessModelInputWithMenu(
                            harness = editSubagentHarness.ifEmpty { store.settings?.subagentHarness.orEmpty().trim().ifEmpty { effectiveEditHarness } },
                            model = editSubagentModel,
                            placeholder = store.t("botSubagentInheritGlobalPh"),
                            store = store,
                            onSelect = { nextH, nextM ->
                                editSubagentHarness = nextH.ifEmpty { editSubagentHarness }
                                editSubagentModel = nextM
                            },
                            label = store.t("subagentDefaultModel"),
                            title = store.t("subagentDefaultModel"),
                            accentColor = pal.accent,
                        )
                        if (hasSubOverride) {
                            TextButton(onClick = {
                                editSubagentHarness = ""
                                editSubagentModel = ""
                            }) { Text(store.t("clear"), color = p.text2) }
                        } else {
                            Text(
                                text = store.t("botInheritedFromGlobal"),
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                            )
                        }
                        Text(
                            text = store.t("botSubagentDesc"),
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                        )
                        CardDivider()
                        val permModes = store.supportedPermissionModes(effectiveEditHarness)
                        val selectedPermMode = store.clampBotPermissionModeSelection(editPermMode, effectiveEditHarness)
                        val globalPermMode = store.resolveGlobalPermissionMode(effectiveEditHarness, active?.permissionMode)
                        val effectivePermMode = selectedPermMode.ifEmpty { globalPermMode }
                        val followGlobalLabel = store.t("permModeFollowGlobal", mapOf("mode" to store.t("permMode_$globalPermMode")))
                        if (permModes.size <= 1) {
                            val onlyMode = permModes.firstOrNull() ?: "auto"
                            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                DetailRow(store.t("permMode"), store.t("permMode_$onlyMode"))
                                Text(store.t("permModeUnsupported", mapOf("mode" to store.t("permMode_$onlyMode"))), color = p.mute, fontSize = PebbleFont.caption)
                            }
                        } else {
                            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                Box(modifier = Modifier.fillMaxWidth()) {
                                    Row(
                                        modifier = Modifier
                                            .fillMaxWidth()
                                            .clip(PebbleDimens.rowShape)
                                            .clickable { permMenuOpen = true }
                                            .padding(vertical = 8.dp),
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                                    ) {
                                        Text(store.t("permMode"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                                        Text(
                                            text = if (selectedPermMode.isEmpty()) followGlobalLabel else store.t("permMode_$selectedPermMode"),
                                            color = p.text2,
                                            fontSize = PebbleFont.secondary,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                            modifier = Modifier.widthIn(max = 200.dp),
                                        )
                                        Icon(painterResource(PebbleIcons.ExpandMore), contentDescription = null, tint = p.mute, modifier = Modifier.size(18.dp))
                                    }
                                    DropdownMenu(expanded = permMenuOpen, onDismissRequest = { permMenuOpen = false }, containerColor = p.card) {
                                        DropdownMenuItem(
                                            text = { Text(followGlobalLabel, color = p.text, fontSize = PebbleFont.body) },
                                            trailingIcon = {
                                                if (selectedPermMode.isEmpty()) {
                                                    Icon(painterResource(PebbleIcons.Check), contentDescription = null, tint = pal.accent, modifier = Modifier.size(16.dp))
                                                }
                                            },
                                            onClick = { editPermMode = ""; permMenuOpen = false },
                                        )
                                        permModes.forEach { m ->
                                            DropdownMenuItem(
                                                text = { Text(store.t("permMode_$m"), color = p.text, fontSize = PebbleFont.body) },
                                                trailingIcon = {
                                                    if (selectedPermMode == m) {
                                                        Icon(painterResource(PebbleIcons.Check), contentDescription = null, tint = pal.accent, modifier = Modifier.size(16.dp))
                                                    }
                                                },
                                                onClick = { editPermMode = m; permMenuOpen = false },
                                            )
                                        }
                                    }
                                }
                                Text(store.t("permDesc_$effectivePermMode"), color = p.mute, fontSize = PebbleFont.caption)
                            }
                        }
                        CardDivider()
                        val sandboxSupported = store.supportsNativeSandbox(effectiveEditHarness)
                        Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(12.dp),
                            ) {
                                Text(text = store.t("botWorkspaceSandbox"), color = if (sandboxSupported) p.text else p.mute, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                                PebbleSwitch(
                                    checked = sandboxSupported && editWorkspaceSandbox,
                                    enabled = sandboxSupported,
                                    onCheckedChange = { editWorkspaceSandbox = it },
                                )
                            }
                            Text(
                                text = store.t(if (sandboxSupported) "botWorkspaceSandboxHint" else "botWorkspaceSandboxUnsupported"),
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                            )
                        }
                        CardDivider()
                        val globalCoordApproveState = store.t(
                            if (store.settings?.coordinatorCanApprove == true) "coordCanApproveOn" else "coordCanApproveOff",
                        )
                        val coordFollowLabel = store.t("coordCanApproveFollowGlobal", mapOf("state" to globalCoordApproveState))
                        val coordSelectedLabel = when (editCoordCanApprove) {
                            "true" -> store.t("coordCanApproveOn")
                            "false" -> store.t("coordCanApproveOff")
                            else -> coordFollowLabel
                        }
                        Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Box(modifier = Modifier.fillMaxWidth()) {
                                Row(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .clip(PebbleDimens.rowShape)
                                        .clickable { coordApproveMenuOpen = true }
                                        .padding(vertical = 8.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    Text(
                                        text = store.t("coordCanApproveLabel"),
                                        color = p.text,
                                        fontSize = PebbleFont.body,
                                        modifier = Modifier.weight(1f),
                                    )
                                    Text(
                                        text = coordSelectedLabel,
                                        color = p.text2,
                                        fontSize = PebbleFont.secondary,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                        modifier = Modifier.widthIn(max = 200.dp),
                                    )
                                    Icon(
                                        painterResource(PebbleIcons.ExpandMore),
                                        contentDescription = null,
                                        tint = p.mute,
                                        modifier = Modifier.size(18.dp),
                                    )
                                }
                                DropdownMenu(
                                    expanded = coordApproveMenuOpen,
                                    onDismissRequest = { coordApproveMenuOpen = false },
                                    containerColor = p.card,
                                ) {
                                    listOf(
                                        "" to coordFollowLabel,
                                        "true" to store.t("coordCanApproveOn"),
                                        "false" to store.t("coordCanApproveOff"),
                                    ).forEach { (value, label) ->
                                        DropdownMenuItem(
                                            text = { Text(label, color = p.text, fontSize = PebbleFont.body) },
                                            trailingIcon = {
                                                if (editCoordCanApprove == value) {
                                                    Icon(
                                                        painterResource(PebbleIcons.Check),
                                                        contentDescription = null,
                                                        tint = pal.accent,
                                                        modifier = Modifier.size(16.dp),
                                                    )
                                                }
                                            },
                                            onClick = {
                                                editCoordCanApprove = value
                                                coordApproveMenuOpen = false
                                            },
                                        )
                                    }
                                }
                            }
                            Text(
                                text = store.t("coordCanApproveBotDesc"),
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                            )
                        }
                    }
                }
                GlobalSettingsJumpButton(
                    label = store.t("botOpenGlobalModels"),
                    icon = PebbleIcons.Memory,
                    onClick = { requestOpenGlobal(SettingsTab.MODELS) },
                )
                }

                BotInfoSection.WORKSPACE -> {
                // 4. Workspace & Environment Bindings
                SectionHeader(store.t("botSecWorkspaceEnv"))
                SectionCard {
                    Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                        Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Text(store.t("workspaceDir"), color = p.text2, fontSize = PebbleFont.secondary)
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .clip(PebbleDimens.rowShape)
                                    .clickable { onOpenFiles(botId) }
                                    .padding(vertical = 4.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                            ) {
                                Text(
                                    text = active?.workspace ?: "-",
                                    color = pal.accent,
                                    fontSize = PebbleFont.secondary,
                                    fontFamily = MonoFont,
                                    maxLines = 1,
                                    overflow = TextOverflow.MiddleEllipsis,
                                    modifier = Modifier.weight(1f),
                                )
                                Icon(painter = painterResource(PebbleIcons.Folder), contentDescription = store.t("workspaceFiles"), tint = pal.accent, modifier = Modifier.size(16.dp))
                            }
                        }
                        CardDivider()
                        Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Box(modifier = Modifier.fillMaxWidth()) {
                                val currentProjectLabel = projectTargetOptions.firstOrNull { it.first == editProjectTarget }?.second ?: editProjectTarget
                                Row(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .clip(PebbleDimens.rowShape)
                                        .clickable { projectMenuOpen = true }
                                        .padding(vertical = 8.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    Text(store.t("botProjectTarget"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                                    Text(text = currentProjectLabel, color = p.text2, fontSize = PebbleFont.secondary, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis, modifier = Modifier.widthIn(max = 170.dp))
                                    Icon(painterResource(PebbleIcons.ExpandMore), contentDescription = null, tint = p.mute, modifier = Modifier.size(18.dp))
                                }
                                DropdownMenu(expanded = projectMenuOpen, onDismissRequest = { projectMenuOpen = false }, containerColor = p.card) {
                                    projectTargetOptions.forEach { (id, label) ->
                                        DropdownMenuItem(
                                            text = { Text(label, color = p.text, fontSize = PebbleFont.body) },
                                            trailingIcon = {
                                                if (editProjectTarget == id) {
                                                    Icon(painterResource(PebbleIcons.Check), contentDescription = null, tint = pal.accent, modifier = Modifier.size(16.dp))
                                                }
                                            },
                                            onClick = { editProjectTarget = id; projectMenuOpen = false },
                                        )
                                    }
                                }
                            }
                            Text(store.t("botProjectTargetHint"), color = p.mute, fontSize = PebbleFont.caption)
                        }
                        if (canBindDesktop) {
                            CardDivider()
                            Box(modifier = Modifier.fillMaxWidth()) {
                                val currentScreenLabel = desktopTargetOptions.firstOrNull { it.first == editDesktopTarget }?.second ?: editDesktopTarget
                                Row(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .clip(PebbleDimens.rowShape)
                                        .clickable { screenMenuOpen = true }
                                        .padding(vertical = 8.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    Text(store.t("botDesktopTarget"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                                    Text(text = currentScreenLabel, color = p.text2, fontSize = PebbleFont.secondary, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis, modifier = Modifier.widthIn(max = 170.dp))
                                    Icon(painterResource(PebbleIcons.ExpandMore), contentDescription = null, tint = p.mute, modifier = Modifier.size(18.dp))
                                }
                                DropdownMenu(expanded = screenMenuOpen, onDismissRequest = { screenMenuOpen = false }, containerColor = p.card) {
                                    desktopTargetOptions.forEach { (id, label) ->
                                        DropdownMenuItem(
                                            text = { Text(label, color = p.text, fontSize = PebbleFont.body) },
                                            trailingIcon = {
                                                if (editDesktopTarget == id) {
                                                    Icon(painterResource(PebbleIcons.Check), contentDescription = null, tint = pal.accent, modifier = Modifier.size(16.dp))
                                                }
                                            },
                                            onClick = { editDesktopTarget = id; screenMenuOpen = false },
                                        )
                                    }
                                }
                            }
                        }
                        if (canIsolateBrowser) {
                            CardDivider()
                            Box(modifier = Modifier.fillMaxWidth()) {
                                val currentBrowserLabel = browserModeOptions.firstOrNull { it.first == editBrowserMode }?.second ?: editBrowserMode
                                Row(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .clip(PebbleDimens.rowShape)
                                        .clickable { browserMenuOpen = true }
                                        .padding(vertical = 8.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    Text(store.t("botBrowserMode"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                                    Text(text = currentBrowserLabel, color = p.text2, fontSize = PebbleFont.secondary, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis, modifier = Modifier.widthIn(max = 170.dp))
                                    Icon(painterResource(PebbleIcons.ExpandMore), contentDescription = null, tint = p.mute, modifier = Modifier.size(18.dp))
                                }
                                DropdownMenu(expanded = browserMenuOpen, onDismissRequest = { browserMenuOpen = false }, containerColor = p.card) {
                                    browserModeOptions.forEach { (id, label) ->
                                        DropdownMenuItem(
                                            text = { Text(label, color = p.text, fontSize = PebbleFont.body) },
                                            trailingIcon = {
                                                if (editBrowserMode == id) {
                                                    Icon(painterResource(PebbleIcons.Check), contentDescription = null, tint = pal.accent, modifier = Modifier.size(16.dp))
                                                }
                                            },
                                            onClick = { editBrowserMode = id; browserMenuOpen = false },
                                        )
                                    }
                                }
                            }
                        }
                    }
                }

                if (store.supports("projects")) {
                    GlobalSettingsJumpButton(
                        label = store.t("botOpenGlobalProjects"),
                        icon = PebbleIcons.FolderShared,
                        onClick = { requestOpenGlobal(SettingsTab.PROJECTS) },
                    )
                    BotAllowedProjectsSection(
                        store = store,
                        restricted = editRestrictProjects,
                        selectedProjectIds = editAllowedProjects,
                        saving = saving,
                        onToggleUnrestricted = { unrestricted ->
                            editRestrictProjects = !unrestricted
                            if (unrestricted) { editAllowedProjects = emptySet() }
                        },
                        onToggleProject = { projectId, checked ->
                            editAllowedProjects = if (checked) editAllowedProjects + projectId else editAllowedProjects - projectId
                        },
                    )
                }

                if (canBindDesktop) {
                    GlobalSettingsJumpButton(
                        label = store.t("botOpenGlobalDesktop"),
                        icon = PebbleIcons.DesktopWindows,
                        onClick = { requestOpenGlobal(SettingsTab.DEVICES) },
                    )
                }

                if (store.supports("vault") || editEnvRefs.isNotEmpty()) {
                    VaultEnvRefsSection(
                        store = store,
                        selectedRefs = editEnvRefs,
                        saving = saving,
                        onToggleRef = { refId, checked ->
                            editEnvRefs = if (checked) normalizeVaultEnvRefs(editEnvRefs + refId) else editEnvRefs.filterNot { it == refId }
                        },
                    )
                    GlobalSettingsJumpButton(
                        label = store.t("botOpenGlobalVault"),
                        icon = PebbleIcons.VpnKey,
                        onClick = { requestOpenGlobal(SettingsTab.VAULT) },
                    )
                }

                if (store.isConnected) {
                    BotRuntimeEnvSection(
                        store = store,
                        botId = botId,
                        serverBins = active?.requiresBins.orEmpty(),
                        serverSetupCommand = active?.setupCommand.orEmpty(),
                        onError = { err = it },
                    )
                }
                }

                BotInfoSection.ADVANCED -> {
                // 5. Advanced Session Options
                BotTechDetailsCard(
                    store = store,
                    botId = botId,
                    active = active,
                    editPrivate = editPrivate,
                    onEditPrivateChange = { editPrivate = it },
                    editRecentMessages = editRecentMessages,
                    onEditRecentMessagesChange = { editRecentMessages = it },
                    recentMessagesPlaceholder = recentMessagesPlaceholder,
                    initiallyExpanded = true,
                )

                // 9. Danger Zone
                SectionHeader(store.t("botSecDanger"))
                SectionCard {
                    Column(modifier = Modifier.fillMaxWidth()) {
                        Text(
                            text = store.t("resetSessionBtn"),
                            color = p.text,
                            fontSize = PebbleFont.cardTitle,
                            fontWeight = FontWeight.Medium,
                            modifier = Modifier
                                .fillMaxWidth()
                                .clickable {
                                    confirm = ConfirmItem(
                                        title = store.t("resetSessionTitle"),
                                        message = store.t("resetSessionDesc", mapOf("name" to (bot?.displayName ?: botId))),
                                    ) {
                                        scope.launch {
                                            try {
                                                store.resetBot(botId)
                                                onClose()
                                                runCatching { store.loadMessages(botId) }
                                            } catch (e: Throwable) {
                                                err = errText(e, store.t("resetFailed"))
                                            }
                                        }
                                    }
                                }
                                .padding(horizontal = 16.dp, vertical = 14.dp),
                        )
                        if (store.bots.size > 1 && bot?.isPrimary != true) {
                            CardDivider()
                            Text(
                                text = store.t("deleteBotBtn"),
                                color = p.danger,
                                fontSize = PebbleFont.cardTitle,
                                fontWeight = FontWeight.Medium,
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .clickable {
                                        confirm = ConfirmItem(
                                            title = store.t("deleteBotTitle", mapOf("name" to (bot?.displayName ?: botId))),
                                            message = store.t("deleteBotDesc"),
                                        ) {
                                            scope.launch {
                                                try {
                                                    store.deleteBot(botId)
                                                    onClose()
                                                    onDeletedBot()
                                                } catch (e: Throwable) {
                                                    err = errText(e, store.t("delFailed"))
                                                }
                                            }
                                        }
                                    }
                                    .padding(horizontal = 16.dp, vertical = 14.dp),
                            )
                        } else if (bot?.isPrimary == true) {
                            CardDivider()
                            Text(
                                text = store.t("primaryBotCannotDelete"),
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .padding(horizontal = 16.dp, vertical = 12.dp),
                            )
                        }
                    }
                }
                }
                }
                Spacer(Modifier.height(16.dp))
            }
        }

        if (compact) {
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .padding(innerPadding)
                    .consumeWindowInsets(innerPadding)
                    .imePadding(),
                contentAlignment = Alignment.TopCenter,
            ) {
                if (compactSection == null) {
                    Column(
                        modifier = Modifier
                            .widthIn(max = 680.dp)
                            .fillMaxWidth()
                            .verticalScroll(rememberScrollState())
                            .padding(horizontal = 12.dp, vertical = 8.dp),
                        verticalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        SectionCard {
                            Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                                    BotAvatar(id = botId, size = 48.dp, index = index, avatar = editAvatar, color = editColor)
                                    Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                        Text(
                                            text = active?.displayName ?: botId,
                                            color = p.text,
                                            fontSize = PebbleFont.cardTitle,
                                            fontWeight = FontWeight.SemiBold,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                        Text("@$botId", color = p.mute, fontSize = PebbleFont.caption, fontFamily = MonoFont)
                                    }
                                }
                                CardDivider()
                                BotRoutineStatusSummaryRow(
                                    store = store,
                                    botId = botId,
                                    onClick = {
                                        selectedSection = BotInfoSection.ROUTINES
                                        compactSection = BotInfoSection.ROUTINES
                                    },
                                )
                                val listFill = computeContextFillState(
                                    session = active?.session,
                                    fallbackWindowTokens = store.effectiveContextWindowTokensFor(botId, active?.sessionContext),
                                )
                                if (listFill != null) {
                                    CardDivider()
                                    ContextUsageDetailBlock(store = store, fill = listFill, thermal = null)
                                }
                            }
                        }
                        PinnedArtifactsBlock(
                            store = store,
                            botId = botId,
                            onOpenFile = { path, title -> requestOpenFile(path, title) },
                            onError = { err = it },
                            hideWhenEmpty = true,
                            showCount = true,
                            sectionTestTag = "botInfoPinnedArtifactsCompact",
                        )
                        SectionCard {
                            Column {
                                BotInfoSection.entries.forEachIndexed { idx, sec ->
                                    if (idx > 0) CardDivider()
                                    Row(
                                        modifier = Modifier
                                            .fillMaxWidth()
                                            .clickable {
                                                selectedSection = sec
                                                compactSection = sec
                                            }
                                            .padding(horizontal = 16.dp, vertical = 14.dp),
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(12.dp),
                                    ) {
                                        Icon(
                                            painter = painterResource(sec.icon),
                                            contentDescription = null,
                                            tint = p.text2,
                                            modifier = Modifier.size(20.dp),
                                        )
                                        Text(
                                            text = store.t(sec.titleKey),
                                            color = p.text,
                                            fontSize = PebbleFont.body,
                                            modifier = Modifier.weight(1f),
                                        )
                                        Icon(
                                            painter = painterResource(PebbleIcons.ChevronRight),
                                            contentDescription = null,
                                            tint = p.mute,
                                            modifier = Modifier.size(18.dp),
                                        )
                                    }
                                }
                            }
                        }
                    }
                } else {
                    sectionBody()
                }
            }
        } else {
            Row(
                modifier = Modifier
                    .fillMaxSize()
                    .padding(innerPadding)
                    .consumeWindowInsets(innerPadding)
                    .imePadding(),
            ) {
                NavigationRail(
                    containerColor = p.page,
                    windowInsets = WindowInsets(0),
                ) {
                    Spacer(Modifier.height(8.dp))
                    BotInfoSection.entries.forEach { sec ->
                        val activeSec = selectedSection == sec
                        NavigationRailItem(
                            selected = activeSec,
                            onClick = { selectedSection = sec },
                            icon = {
                                Icon(
                                    painter = painterResource(sec.icon),
                                    contentDescription = null,
                                )
                            },
                            label = {
                                Text(
                                    text = store.t(sec.titleKey),
                                    fontSize = PebbleFont.caption,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            },
                            colors = NavigationRailItemDefaults.colors(
                                selectedIconColor = pal.accent,
                                selectedTextColor = p.text,
                                indicatorColor = p.sel,
                                unselectedIconColor = p.text2,
                                unselectedTextColor = p.text2,
                            ),
                        )
                    }
                }
                Box(
                    modifier = Modifier
                        .width(0.5.dp)
                        .fillMaxHeight()
                        .background(p.s2),
                )
                Box(
                    modifier = Modifier
                        .weight(1f)
                        .fillMaxHeight(),
                    contentAlignment = Alignment.TopCenter,
                ) {
                    sectionBody()
                }
            }
        }
    }
}
