package ai.pebble.android.ui.bots

import android.graphics.BitmapFactory
import android.util.Base64
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.consumeWindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.compose.ui.Alignment
import androidx.compose.ui.input.nestedscroll.nestedScroll
import ai.pebble.android.ui.theme.pebbleTopAppBarColors
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.applyBotSessionContextPatch
import ai.pebble.android.data.computeContextFillState
import ai.pebble.android.data.errText
import ai.pebble.android.data.resolveDefaultModel
import ai.pebble.android.ui.chat.ContextUsageDetailBlock
import ai.pebble.android.ui.chat.rememberContextThermal
import ai.pebble.android.ui.settings.settingsHarnessList
import ai.pebble.android.ui.desktop.H264SurfaceView
import ai.pebble.android.ui.theme.BotAppearancePicker
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.BotAvatar
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.clampBotTagInput
import ai.pebble.android.ui.theme.ConfirmAlertDialog
import ai.pebble.android.ui.theme.ConfirmItem
import ai.pebble.android.ui.theme.LoadingContent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.StatusTextBanner
import ai.pebble.android.ui.theme.copyToClipboard
import ai.pebble.android.ui.theme.pebbleFieldColors
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.util.Locale
import androidx.compose.ui.res.painterResource
import ai.pebble.android.ui.theme.PebbleIcons


@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun BotInfoSheet(
    store: PebbleStore,
    botId: String,
    inSheet: Boolean = false,
    onClose: () -> Unit,
    onDeletedBot: () -> Unit,
    onOpenFiles: (String) -> Unit = {},
) {
    val p = LocalPalette.current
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
    var editPrivate by remember(botId) { mutableStateOf(false) }
    var editRecentMessages by remember(botId) { mutableStateOf("") }
    var editDesktopTarget by remember(botId) { mutableStateOf("") }
    var editProjectTarget by remember(botId) { mutableStateOf("") }
    var editBrowserMode by remember(botId) { mutableStateOf("") }
    var editPermMode by remember(botId) { mutableStateOf("auto") }
    var editWorkspaceSandbox by remember(botId) { mutableStateOf(false) }
    var editRestrictProjects by remember(botId) { mutableStateOf(false) }
    var editAllowedProjects by remember(botId) { mutableStateOf<Set<String>>(emptySet()) }
    var saving by remember(botId) { mutableStateOf(false) }
    var err by remember(botId) { mutableStateOf("") }
    var confirm by remember(botId) { mutableStateOf<ConfirmItem?>(null) }

    val index = store.bots.indexOfFirst { it.id == botId }
    val bot = if (index >= 0) store.bots[index] else null
    val active = detail ?: bot
    val pal = p.bot(botId, index, editColor.ifEmpty { active?.color })

    val canBindDesktop = store.supports("bot.desktop_binding")
    val canIsolateBrowser = store.supports("bot.browser_isolation")

    val harnesses = remember(store.settings?.harnesses) {
        ai.pebble.android.ui.settings.installedHarnessList(store)
    }

    val effectiveDefaultRawModel = remember(editHarness, store.settings) {
        val per = store.settings?.defaultModels?.get(editHarness).orEmpty().trim()
        per.ifEmpty { resolveDefaultModel(store.settings?.defaultModel.orEmpty().trim(), editHarness, store.settings?.defaultHarness.orEmpty()) }
    }

    val recentMessagesPlaceholder = remember(store.settings, store.langRevision) {
        val globalN = (store.settings?.sessionContext?.recentMessages ?: 16).coerceIn(0, 100)
        store.t("botRecentMessagesPh", mapOf("n" to globalN))
    }

    val dirty = remember(active, detail, store.settings, editName, editTag, editDesc, editAvatar, editColor, editHarness, editModel, editPrivate, editRecentMessages, editDesktopTarget, editProjectTarget, editBrowserMode, editPermMode, editWorkspaceSandbox, editInst, editRestrictProjects, editAllowedProjects, canBindDesktop, canIsolateBrowser) {
        val activePerm = store.clampPermissionMode(active?.permissionMode, active?.harness)
        val effectiveEditPerm = store.clampPermissionMode(editPermMode, editHarness)
        val effectiveEditSandbox = if (store.supportsNativeSandbox(editHarness)) editWorkspaceSandbox else false
        val baseModel = (if (active?.modelInherited == true) "" else active?.model.orEmpty()).trim()
        val baseRecent = active?.sessionContext?.recentMessages?.toString().orEmpty()
        val baseAllowed = active?.allowedProjects.orEmpty().map { it.trim() }.filter { it.isNotEmpty() }.toSet()
        val effectiveAllowed = if (editRestrictProjects) editAllowedProjects else emptySet()
        active != null && (
            editName != (active.name ?: botId) ||
                editTag != active.tag.orEmpty() ||
                editDesc != active.description.orEmpty() ||
                editAvatar != active.avatar.orEmpty() ||
                editColor != active.color.orEmpty() ||
                editHarness != active.harness.orEmpty() ||
                editModel.trim() != baseModel ||
                editPrivate != (active.privateSessions == true) ||
                editRecentMessages.trim() != baseRecent ||
                (canBindDesktop && editDesktopTarget != active.desktopTarget.orEmpty()) ||
                editProjectTarget != active.projectTarget.orEmpty() ||
                (canIsolateBrowser && editBrowserMode != active.browserMode.orEmpty()) ||
                effectiveEditPerm != activePerm ||
                effectiveEditSandbox != active.workspaceSandbox ||
                effectiveAllowed != baseAllowed ||
                editInst != detail?.instructions.orEmpty()
            )
    }

    val desktopTargetOptions = remember(store.desktopTargets, botId, editDesktopTarget) {
        val localEntry = store.desktopTargets.firstOrNull { it.id == "local" }
        val localLabel = localEntry?.let { store.desktopTargetDisplayName(it) } ?: store.t("localDesktopName")
        val opts = mutableListOf(
            "" to store.t("deskBindDefault"),
            "local" to localLabel,
        )
        val seen = linkedSetOf("", "local")
        if (localEntry?.virtualSupported == true) {
            val vid = "virtual:$botId"
            seen.add(vid)
            opts.add(vid to store.t("deskBindLocalVirtual"))
        }
        store.desktopTargets.filter { it.id != "local" }.forEach { tr ->
            if (seen.add(tr.id)) {
                opts.add(tr.id to (tr.name ?: tr.id))
            }
            if (tr.virtual != true && tr.virtualSupported == true) {
                val rvid = "${tr.id}:virtual:$botId"
                if (seen.add(rvid)) {
                    opts.add(rvid to store.t("deskBindRemoteVirtual", mapOf("name" to (tr.name ?: tr.id))))
                }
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
            if (seen.add(pid)) {
                opts.add(pid to pname)
            }
            proj.mounts.forEach { m ->
                val value = "$pid@${m.nodeId}"
                if (seen.add(value)) {
                    opts.add(value to "$pname @ ${m.displayNodeName}")
                }
            }
        }
        if (editProjectTarget.isNotEmpty() && seen.add(editProjectTarget)) {
            opts.add(editProjectTarget to store.t("botProjectTargetMissing", mapOf("target" to editProjectTarget)))
        }
        opts
    }

    val browserModeOptions = remember(store.langPref) {
        listOf(
            "" to store.t("browserModeAuto"),
            "isolated" to store.t("browserModeIsolated"),
            "attach" to store.t("browserModeAttach"),
        )
    }

    fun apply(d: BotStatus) {
        detail = d
        editName = d.name ?: botId
        editTag = d.tag.orEmpty()
        editDesc = d.description.orEmpty()
        editAvatar = d.avatar.orEmpty()
        editColor = d.color.orEmpty()
        editHarness = d.harness.orEmpty()
        editModel = (if (d.modelInherited == true) "" else d.model.orEmpty()).trim()
        editInst = d.instructions.orEmpty()
        editPrivate = d.privateSessions == true
        editRecentMessages = d.sessionContext?.recentMessages?.toString().orEmpty()
        editDesktopTarget = d.desktopTarget.orEmpty()
        editProjectTarget = d.projectTarget.orEmpty()
        editBrowserMode = d.browserMode.orEmpty()
        editPermMode = store.clampPermissionMode(d.permissionMode, d.harness)
        editWorkspaceSandbox = d.workspaceSandbox
        val allowed = d.allowedProjects.orEmpty().map { it.trim() }.filter { it.isNotEmpty() }.toSet()
        editAllowedProjects = allowed
        editRestrictProjects = allowed.isNotEmpty()
        if (editHarness.isNotEmpty()) {
            scope.launch { runCatching { store.loadModels(editHarness) } }
        }
    }

    LaunchedEffect(botId) {
        val src = detail ?: bot
        editName = src?.name ?: botId
        editTag = src?.tag.orEmpty()
        editDesc = src?.description.orEmpty()
        editAvatar = src?.avatar.orEmpty()
        editColor = src?.color.orEmpty()
        editHarness = src?.harness.orEmpty()
        editModel = (if (src?.modelInherited == true) "" else src?.model.orEmpty()).trim()
        editInst = detail?.instructions.orEmpty()
        editPrivate = src?.privateSessions == true
        editRecentMessages = src?.sessionContext?.recentMessages?.toString().orEmpty()
        editDesktopTarget = src?.desktopTarget.orEmpty()
        editProjectTarget = src?.projectTarget.orEmpty()
        editBrowserMode = src?.browserMode.orEmpty()
        editPermMode = store.clampPermissionMode(src?.permissionMode, src?.harness)
        editWorkspaceSandbox = src?.workspaceSandbox == true
        val initialAllowed = src?.allowedProjects.orEmpty().map { it.trim() }.filter { it.isNotEmpty() }.toSet()
        editAllowedProjects = initialAllowed
        editRestrictProjects = initialAllowed.isNotEmpty()
        loading = true
        scope.launch { runCatching { store.refreshDesktopTargets() } }
        scope.launch {
            if (store.supports("projects")) runCatching { store.refreshProjects() }
        }
        scope.launch {
            if (store.settings == null) runCatching { store.loadSettings() }
            if (editHarness.isNotEmpty()) runCatching { store.loadModels(editHarness) }
        }
        runCatching { store.botDetail(botId) }.getOrNull()?.let { apply(it) }
        loading = false
    }

    fun save() {
        val n = editName.trim()
        if (n.isEmpty()) {
            err = store.t("nameRequired")
            return
        }
        err = ""
        saving = true
        scope.launch {
            try {
                val payload = mutableMapOf<String, Any?>(
                    "name" to n,
                    "tag" to editTag.trim(),
                    "description" to editDesc.trim(),
                    "avatar" to editAvatar,
                    "color" to editColor,
                    "harness" to editHarness,
                    "model" to editModel.trim(),
                    "instructions" to editInst,
                    "privateSessions" to editPrivate,
                    "permissionMode" to store.clampPermissionMode(editPermMode, editHarness),
                )
                if (canBindDesktop) payload["desktopTarget"] = editDesktopTarget
                payload["projectTarget"] = editProjectTarget
                if (canIsolateBrowser) payload["browserMode"] = editBrowserMode
                val effectiveSandbox = if (store.supportsNativeSandbox(editHarness)) editWorkspaceSandbox else false
                if (effectiveSandbox != (active?.workspaceSandbox == true)) {
                    payload["workspaceSandbox"] = effectiveSandbox
                }
                val baseAllowed = active?.allowedProjects.orEmpty().map { it.trim() }.filter { it.isNotEmpty() }.toSet()
                val effectiveAllowed = if (editRestrictProjects) editAllowedProjects else emptySet()
                if (effectiveAllowed != baseAllowed) {
                    val ordered = store.projects.map { it.config.id }.filter { it in effectiveAllowed } +
                        effectiveAllowed.filter { id -> store.projects.none { it.config.id == id } }.sorted()
                    payload["allowedProjects"] = ordered
                }
                applyBotSessionContextPatch(payload, active?.sessionContext, editRecentMessages)
                store.updateBot(botId, payload)
                apply(store.botDetail(botId))
            } catch (e: Throwable) {
                err = errText(e, store.t("saveFailed"))
            } finally {
                saving = false
            }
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
                    IconButton(onClick = onClose) {
                        Icon(painterResource(PebbleIcons.Close), contentDescription = store.t("close"), tint = p.text)
                    }
                },
                title = {
                    Text(store.t("botDetails"), fontSize = PebbleFont.title, fontWeight = FontWeight.Bold)
                },
                actions = {
                    TextButton(
                        onClick = { save() },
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
                },
            )
        },
    ) { innerPadding ->
        Column(
            modifier = Modifier
                .fillMaxSize()
                .padding(innerPadding)
                .consumeWindowInsets(innerPadding)
                .imePadding()
                .verticalScroll(rememberScrollState())
                .padding(horizontal = 12.dp, vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            if (err.isNotEmpty()) {
                SectionCard {
                    Box(modifier = Modifier.padding(14.dp)) {
                        StatusTextBanner(text = err, error = true)
                    }
                }
            }

            SectionCard {
                Column(
                    modifier = Modifier.padding(14.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(14.dp),
                    ) {
                        BotAvatar(
                            id = botId,
                            size = 56.dp,
                            index = index,
                            avatar = editAvatar,
                            color = editColor,
                            interactive = true,
                        )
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
                        Icon(painterResource(if (appearOpen) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore),
                            contentDescription = null,
                            tint = p.mute,
                        )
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
                    DetailRow(store.t("statCost"), String.format(Locale.US, "$%.4f", active?.session?.totalCostUsd ?: 0.0))
                    val infoFill = computeContextFillState(
                        session = active?.session,
                        fallbackWindowTokens = store.effectiveContextWindowTokensFor(botId, active?.sessionContext),
                    )
                    val infoThermal = if (store.showContextStatsInChatFor(botId, active?.sessionContext)) {
                        rememberContextThermal(
                            session = active?.session,
                            fallbackTtlSec = store.effectiveFallbackTtlSecFor(botId, active?.sessionContext),
                        )
                    } else {
                        null
                    }
                    if (infoFill != null) {
                        CardDivider()
                        ContextUsageDetailBlock(
                            store = store,
                            fill = infoFill,
                            thermal = infoThermal,
                        )
                    }
                }
            }

            BotMemorySection(
                store = store,
                botId = botId,
                pal = pal,
                onError = { err = it },
                onConfirm = { confirm = it },
            )

            if (store.supports("projects")) {
                BotAllowedProjectsSection(
                    store = store,
                    restricted = editRestrictProjects,
                    selectedProjectIds = editAllowedProjects,
                    saving = saving,
                    onToggleUnrestricted = { unrestricted ->
                        editRestrictProjects = !unrestricted
                        if (unrestricted) {
                            editAllowedProjects = emptySet()
                        }
                    },
                    onToggleProject = { projectId, checked ->
                        editAllowedProjects = if (checked) {
                            editAllowedProjects + projectId
                        } else {
                            editAllowedProjects - projectId
                        }
                    },
                )
            }

            BotTechDetailsCard(
                store = store,
                botId = botId,
                pal = pal,
                active = active,
                detail = detail,
                loading = loading,
                harnesses = harnesses,
                effectiveDefaultModelRaw = effectiveDefaultRawModel,
                canBindDesktop = canBindDesktop,
                canIsolateBrowser = canIsolateBrowser,
                desktopTargetOptions = desktopTargetOptions,
                projectTargetOptions = projectTargetOptions,
                browserModeOptions = browserModeOptions,
                editHarness = editHarness,
                onEditHarnessChange = { editHarness = it },
                editModel = editModel,
                onEditModelChange = { editModel = it },
                editPermMode = editPermMode,
                onEditPermModeChange = { editPermMode = it },
                editWorkspaceSandbox = editWorkspaceSandbox,
                onEditWorkspaceSandboxChange = { editWorkspaceSandbox = it },
                editDesktopTarget = editDesktopTarget,
                onEditDesktopTargetChange = { editDesktopTarget = it },
                editProjectTarget = editProjectTarget,
                onEditProjectTargetChange = { editProjectTarget = it },
                editBrowserMode = editBrowserMode,
                onEditBrowserModeChange = { editBrowserMode = it },
                editPrivate = editPrivate,
                onEditPrivateChange = { editPrivate = it },
                editRecentMessages = editRecentMessages,
                onEditRecentMessagesChange = { editRecentMessages = it },
                recentMessagesPlaceholder = recentMessagesPlaceholder,
                editInst = editInst,
                onEditInstChange = { editInst = it },
                onClose = onClose,
                onOpenFiles = onOpenFiles,
            )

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

            Spacer(Modifier.height(16.dp))
        }
    }
}
