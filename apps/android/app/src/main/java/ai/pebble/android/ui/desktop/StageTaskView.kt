package ai.pebble.android.ui.desktop

import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.scaleIn
import androidx.compose.animation.scaleOut
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.ui.draganddrop.mimeTypes
import androidx.compose.ui.draganddrop.toAndroidDragEvent
import androidx.compose.foundation.draganddrop.dragAndDropTarget
import androidx.compose.foundation.text.input.TextFieldState
import androidx.compose.foundation.text.input.setTextAndPlaceCursorAtEnd
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Checkbox
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilledTonalIconButton
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.IconButtonDefaults
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.BotStatus
import androidx.compose.runtime.snapshotFlow
import ai.pebble.android.data.BotTask
import ai.pebble.android.data.BotTaskEvent
import ai.pebble.android.data.chatDraftSyncToken
import ai.pebble.android.data.getChatDraft
import ai.pebble.android.data.getChatDraftAttachments
import ai.pebble.android.data.setChatDraft
import ai.pebble.android.data.setChatDraftAttachments
import ai.pebble.android.data.taskDraftKey
import ai.pebble.android.data.HubException
import ai.pebble.android.data.MentionCandidate
import ai.pebble.android.data.MessageMedia
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.PendingAttachment
import ai.pebble.android.data.SlashCommandItem
import ai.pebble.android.data.TaskDiffResult
import ai.pebble.android.data.TaskLandResult
import ai.pebble.android.data.asDisplayString
import ai.pebble.android.data.encodeURIComponent
import ai.pebble.android.data.errText
import ai.pebble.android.data.formatClockTime
import ai.pebble.android.data.formatShortTime
import ai.pebble.android.data.formatStamp
import ai.pebble.android.data.parseIsoInstant
import ai.pebble.android.ui.chat.ApprovalCardView
import ai.pebble.android.ui.chat.ChatComposer
import ai.pebble.android.ui.chat.QueuedTray
import ai.pebble.android.ui.chat.ChatDropOverlay
import ai.pebble.android.ui.chat.LiveTurnCard
import ai.pebble.android.ui.chat.MarkdownText
import ai.pebble.android.ui.chat.MediaGrid
import ai.pebble.android.ui.chat.MediaPreviewDialog
import ai.pebble.android.ui.chat.QuestionCardView
import ai.pebble.android.ui.chat.SecretRequestCardView
import ai.pebble.android.ui.chat.UserImageThumbStrip
import ai.pebble.android.ui.chat.UserMessageInlineText
import ai.pebble.android.ui.chat.cancelAndCleanupPendingAttachment
import ai.pebble.android.ui.chat.enqueueAttachmentUris
import ai.pebble.android.ui.chat.retryPendingAttachmentUpload
import ai.pebble.android.ui.chat.findActivity
import ai.pebble.android.ui.chat.insertTextAtCursor
import ai.pebble.android.ui.chat.isSubBotRunning
import ai.pebble.android.ui.chat.parentBotColorHex
import ai.pebble.android.ui.chat.rememberChatDropTarget
import ai.pebble.android.ui.chat.removeImageTokenFromDraft
import ai.pebble.android.data.LiveTurnStep
import ai.pebble.android.data.LiveTurn
import ai.pebble.android.ui.chat.CompactRoutingBadge
import ai.pebble.android.ui.chat.formatTaskRouting
import ai.pebble.android.ui.chat.subBotAvatarSeed
import ai.pebble.android.ui.chat.subBotComposerPlaceholder
import ai.pebble.android.ui.chat.subBotComposerTargetName
import ai.pebble.android.ui.chat.subBotLabel
import ai.pebble.android.ui.chat.taskDeviceLabel
import ai.pebble.android.ui.chat.taskKindText
import ai.pebble.android.ui.chat.taskStatusColors
import ai.pebble.android.ui.chat.taskStatusText
import ai.pebble.android.ui.theme.BotAvatar
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.copyToClipboard
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.StatusTextBanner
import ai.pebble.android.ui.theme.TagPill
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.longOrNull
import java.util.Locale

@Immutable
internal data class SubBotStepEntry(
    val seq: Long,
    val toolName: String?,
    val text: String,
    val createdAt: String?,
)

@Immutable
internal sealed interface SubBotStreamItem {
    val id: String
    val createdAt: String?

    @Immutable
    data class UserMsg(
        override val id: String,
        val text: String,
        val media: List<MessageMedia>,
        override val createdAt: String?,
        val delegated: Boolean,
        val steered: Boolean = false,
        val botReadAt: String = "",
    ) : SubBotStreamItem

    @Immutable
    data class AssistantMsg(
        override val id: String,
        val text: String,
        val media: List<MessageMedia>,
        override val createdAt: String?,
    ) : SubBotStreamItem

    @Immutable
    data class StepsGroup(
        override val id: String,
        val tools: List<String>,
        val entries: List<SubBotStepEntry>,
        override val createdAt: String?,
    ) : SubBotStreamItem

    @Immutable
    data class ErrorItem(
        override val id: String,
        val text: String,
        override val createdAt: String?,
    ) : SubBotStreamItem
}

@OptIn(ExperimentalLayoutApi::class, ExperimentalMaterial3Api::class, ExperimentalFoundationApi::class)
@Composable
internal fun StageTaskView(
    store: PebbleStore,
    botId: String,
    taskId: String,
    inWideStage: Boolean,
    onOpenDesktop: (String) -> Unit,
    onOpenRipple: (String) -> Unit = {},
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val context = LocalContext.current

    val botIndex = store.bots.indexOfFirst { it.id == botId }
    val bot = if (botIndex >= 0) store.bots[botIndex] else null
    val parentPal = p.bot(botId, botIndex.coerceAtLeast(0), bot?.color)

    var fallbackTask by remember(botId, taskId) { mutableStateOf<BotTask?>(null) }
    val draftKey = taskDraftKey(taskId)
    val textFieldState = remember(draftKey) { TextFieldState(initialText = store.getChatDraft(draftKey)) }
    var sending by remember(botId, taskId) { mutableStateOf(false) }
    var cancelling by remember(botId, taskId) { mutableStateOf(false) }
    var resolvingTakeover by remember(botId, taskId) { mutableStateOf(false) }
    var diff by remember(botId, taskId) { mutableStateOf<TaskDiffResult?>(null) }
    var diffLoading by remember(botId, taskId) { mutableStateOf(false) }
    var diffErr by remember(botId, taskId) { mutableStateOf("") }
    var landConflicts by remember(botId, taskId) { mutableStateOf<List<String>>(emptyList()) }
    var landConflictBranch by remember(botId, taskId) { mutableStateOf<String?>(null) }
    var diffRefreshSeq by remember(botId, taskId) { mutableIntStateOf(0) }
    var rollingBack by remember(botId, taskId) { mutableStateOf(false) }
    var landing by remember(botId, taskId) { mutableStateOf(false) }
    var landMsg by remember(botId, taskId) { mutableStateOf("") }
    var patchOpen by remember(botId, taskId) { mutableStateOf(false) }
    var inspectorOpen by remember(botId, taskId) { mutableStateOf(false) }
    var showLandConfirm by remember(botId, taskId) { mutableStateOf(false) }
    var landRemoveWorktree by remember(botId, taskId) { mutableStateOf(true) }
    var showRollbackConfirm by remember(botId, taskId) { mutableStateOf(false) }
    var rollbackRemoveWorktree by remember(botId, taskId) { mutableStateOf(false) }
    var expandedSteps by remember(botId, taskId) { mutableStateOf<Set<String>>(emptySet()) }
    var commands by remember(botId) { mutableStateOf<List<SlashCommandItem>>(emptyList()) }
    var mentions by remember(botId, taskId) { mutableStateOf<List<MentionCandidate>>(emptyList()) }
    var dismissedForText by remember(botId, taskId) { mutableStateOf<String?>(null) }
    val pendingAttachments = remember(draftKey) {
        mutableStateListOf<PendingAttachment>().apply {
            addAll(store.getChatDraftAttachments(draftKey))
        }
    }

    LaunchedEffect(draftKey, textFieldState) {
        snapshotFlow { textFieldState.text.toString() }
            .collect { store.setChatDraft(draftKey, it) }
    }
    val draftSyncToken = store.chatDraftSyncToken(draftKey)
    LaunchedEffect(draftKey, textFieldState, draftSyncToken) {
        val storedDraft = store.getChatDraft(draftKey)
        if (textFieldState.text.toString() != storedDraft) {
            textFieldState.setTextAndPlaceCursorAtEnd(storedDraft)
        }
    }
    LaunchedEffect(draftKey, pendingAttachments) {
        snapshotFlow { pendingAttachments.toList() }
            .collect { store.setChatDraftAttachments(draftKey, it) }
    }
    var previewMedia by remember(botId, taskId) { mutableStateOf<MessageMedia?>(null) }
    var copiedId by remember(botId, taskId) { mutableStateOf<String?>(null) }
    var openSettingsTrigger by remember(botId, taskId) { mutableIntStateOf(0) }
    var err by remember(botId, taskId) { mutableStateOf("") }

    val task = store.tasks[botId]?.firstOrNull { it.id == taskId } ?: fallbackTask
    val resolvedBotId = botId.ifEmpty { task?.botId.orEmpty() }
    val avatarSeed = task?.let { subBotAvatarSeed(it) } ?: taskId
    val parentIdx = store.bots.indexOfFirst { it.id == resolvedBotId }
    val parentCustomColor = if (parentIdx >= 0) store.bots[parentIdx].color else null
    val parentColorHex = parentBotColorHex(resolvedBotId, store.bots)
    val subPal = p.bot(resolvedBotId.ifEmpty { avatarSeed }, parentIdx, parentCustomColor)
    val running = task?.let { isSubBotRunning(it.status) } ?: false
    val displayName = task?.let { subBotLabel(it) } ?: taskId
    val composerTargetName = subBotComposerTargetName(task, store.t("stageTaskTab"))
    val composerPlaceholder = subBotComposerPlaceholder(task) { k, vars -> store.t(k, vars) }

    val virtualBot = remember(task, bot, displayName, running) {
        val t = task ?: return@remember null
        val explicitModel = t.model.orEmpty().trim()
        val inheritedModel = explicitModel.ifEmpty { bot?.model.orEmpty() }
        val harnessId = t.harness?.takeIf { it.isNotEmpty() } ?: bot?.harness
        val permMode = t.permissionMode?.takeIf { it.isNotEmpty() } ?: bot?.permissionMode
        (bot ?: BotStatus(id = resolvedBotId, name = displayName)).copy(
            id = t.id,
            name = displayName,
            harness = harnessId,
            model = inheritedModel,
            modelInherited = explicitModel.isEmpty(),
            permissionMode = permMode,
            busy = running,
            session = null,
            sessionContext = null,
            liveTurn = null,
        )
    }

    val matchingApproval = store.approvals.firstOrNull { it.taskId == taskId }
    val matchingQuestion = store.questions.firstOrNull { it.taskId == taskId }
    val matchingSecret = store.secrets.firstOrNull { it.taskId == taskId }
    val matchingTakeover = store.takeovers.firstOrNull { it.taskId == taskId }
        ?: if (task?.status == "waiting_takeover") store.takeovers.firstOrNull { it.botId == resolvedBotId } else null

    val hasWorktreeInfo = remember(task?.isolation, task?.checkpointRef, task?.worktreePath) {
        taskHasWorktreeInfo(task)
    }
    val canLand = remember(task?.status, task?.isolation, task?.worktreePath) {
        taskCanLand(task)
    }
    val canRollback = remember(task?.status, task?.isolation, task?.worktreePath, task?.checkpointRef, diff?.checkpointRef) {
        taskCanRollback(task, diff)
    }

    val liveTool = if (running) store.taskTools[taskId].orEmpty() else ""
    val liveToolSeq = store.taskToolSeq[taskId] ?: 0
    val liveStream = store.taskStreamText[taskId].orEmpty().ifEmpty {
        if (running) task.liveText.orEmpty() else ""
    }
    val events = store.taskEvents[taskId].orEmpty()
    val liveStartedAt = remember(task?.startedAt, task?.status) {
        parseIsoInstant(task?.startedAt)?.toEpochMilli() ?: System.currentTimeMillis()
    }
    val streamItems = remember(task, events, running) {
        buildSubBotStream(store, task, events, omitTrailingSteps = running)
    }

    var wasRunning by remember(botId, taskId) { mutableStateOf(running) }
    LaunchedEffect(running, streamItems) {
        if (wasRunning && !running) {
            val liveKey = "task_live_$taskId"
            if (store.expandedReplyKeys.remove(liveKey) == true) {
                streamItems.lastOrNull { it is SubBotStreamItem.StepsGroup }?.let { grp ->
                    expandedSteps = expandedSteps + grp.id
                }
            }
        }
        wasRunning = running
    }

    val listState = remember(taskId) {
        LazyListState(firstVisibleItemIndex = (store.taskEvents[taskId]?.size ?: 0).coerceAtLeast(0))
    }
    val density = androidx.compose.ui.platform.LocalDensity.current
    var composerHeightPx by remember(taskId) { androidx.compose.runtime.mutableIntStateOf(0) }
    val showScrollBottom by remember(listState) {
        derivedStateOf {
            if (!listState.canScrollForward) return@derivedStateOf false
            val layout = listState.layoutInfo
            val total = layout.totalItemsCount
            if (total <= 0) return@derivedStateOf false
            val lastVis = layout.visibleItemsInfo.lastOrNull() ?: return@derivedStateOf false
            lastVis.index < total - 2 || (lastVis.offset + lastVis.size) - layout.viewportEndOffset > 220
        }
    }
    val stampsByIndex = remember(streamItems, store.langRevision) {
        computeSubBotStamps(streamItems)
    }
    suspend fun scrollToBottom(animated: Boolean) {
        val lastIdx = listState.layoutInfo.totalItemsCount - 1
        if (lastIdx >= 0) {
            if (animated) listState.animateScrollToItem(lastIdx) else listState.scrollToItem(lastIdx)
        }
    }

    suspend fun refreshEventsIncremental() {
        val lastSeq = store.taskFetchedSeq[taskId] ?: 0L
        runCatching { store.fetchTaskEvents(taskId, afterSeq = lastSeq) }
    }

    suspend fun refreshCurrentTask(): BotTask? {
        if (taskId.isBlank()) return null
        return try {
            store.api.call<BotTask>("/api/tasks/${encodeURIComponent(taskId)}").also {
                fallbackTask = it
                store.upsertBotTask(it)
            }
        } catch (e: CancellationException) {
            throw e
        } catch (_: Throwable) {
            task
        }
    }

    suspend fun loadDiff() {
        val targetTaskId = taskId
        if (targetTaskId.isBlank()) return
        diffLoading = true
        try {
            val fetched = store.fetchTaskDiff(targetTaskId)
            if (taskId != targetTaskId) return
            diff = fetched
            diffErr = ""
            landConflicts = emptyList()
            landConflictBranch = null
        } catch (e: CancellationException) {
            throw e
        } catch (e: Throwable) {
            if (taskId != targetTaskId) return
            diffErr = errText(e, store.t("opFailed"))
        } finally {
            if (taskId == targetTaskId) diffLoading = false
        }
    }

    LaunchedEffect(botId, taskId) {
        if (taskId.isBlank()) return@LaunchedEffect
        diff = null
        diffErr = ""
        landMsg = ""
        landConflicts = emptyList()
        landConflictBranch = null
        patchOpen = false
        err = ""
        val loadedTask = task ?: refreshCurrentTask()
        runCatching { store.fetchTaskEvents(taskId) }
        val cmdBotId = resolvedBotId.ifEmpty { loadedTask?.botId.orEmpty() }
        if (cmdBotId.isNotEmpty()) {
            commands = runCatching { store.fetchCommands(cmdBotId) }.getOrDefault(emptyList())
        }
    }

    LaunchedEffect(taskId, task?.status) {
        if (taskId.isBlank()) return@LaunchedEffect
        if (store.taskEvents[taskId] != null) {
            refreshEventsIncremental()
        }
    }

    LaunchedEffect(
        taskId,
        hasWorktreeInfo,
        running,
        task?.status,
        task?.baseRef,
        task?.checkpointRef,
        task?.worktreePath,
        diffRefreshSeq,
    ) {
        if (taskId.isBlank()) return@LaunchedEffect
        if (!hasWorktreeInfo) {
            diff = null
            patchOpen = false
            return@LaunchedEffect
        }
        if (!running) {
            loadDiff()
        }
    }

    LaunchedEffect(streamItems.size, liveStream.length, events.size, liveToolSeq, liveTool) {
        val layout = listState.layoutInfo
        val total = layout.totalItemsCount
        val lastVisIdx = layout.visibleItemsInfo.lastOrNull()?.index ?: 0
        val nearBottom = total == 0 || !listState.canScrollForward || lastVisIdx >= total - 2
        if (!listState.isScrollInProgress && nearBottom) {
            scrollToBottom(animated = total > 0 && lastVisIdx > 0)
        }
    }

    val photoPicker = rememberLauncherForActivityResult(ActivityResultContracts.PickMultipleVisualMedia(5)) { uris ->
        enqueueAttachmentUris(
            scope = scope,
            context = context,
            store = store,
            botId = resolvedBotId,
            uris = uris,
            forceImage = true,
            pendingAttachments = pendingAttachments,
            textFieldState = textFieldState,
        )
    }
    val filePicker = rememberLauncherForActivityResult(ActivityResultContracts.OpenMultipleDocuments()) { uris ->
        enqueueAttachmentUris(
            scope = scope,
            context = context,
            store = store,
            botId = resolvedBotId,
            uris = uris,
            forceImage = false,
            pendingAttachments = pendingAttachments,
            textFieldState = textFieldState,
        )
    }

    val slashQuery by remember(textFieldState) {
        derivedStateOf {
            val txt = textFieldState.text.toString()
            if (dismissedForText == txt || !txt.startsWith("/")) null
            else {
                val rest = txt.drop(1)
                if (rest.any { it.isWhitespace() }) null else rest
            }
        }
    }
    val filteredCommands = remember(slashQuery, commands) {
        val q = slashQuery?.lowercase() ?: return@remember emptyList()
        if (q.isEmpty()) commands else commands.filter {
            it.name.lowercase().contains(q) || it.description.orEmpty().lowercase().contains(q)
        }
    }
    val activeMentionRange by remember(textFieldState) {
        derivedStateOf {
            val txt = textFieldState.text.toString()
            if (dismissedForText == txt || slashQuery != null) null
            else {
                val atIdx = txt.lastIndexOf('@')
                if (atIdx < 0) null
                else if (atIdx > 0 && !txt[atIdx - 1].isWhitespace()) null
                else {
                    val after = txt.substring(atIdx + 1)
                    if (after.any { it.isWhitespace() }) null else (atIdx..txt.length to after)
                }
            }
        }
    }

    val mentionQuery = activeMentionRange?.second
    LaunchedEffect(resolvedBotId, taskId, mentionQuery) {
        if (mentionQuery == null || resolvedBotId.isEmpty()) {
            mentions = emptyList()
            return@LaunchedEffect
        }
        delay(120)
        mentions = runCatching { store.fetchMentions(resolvedBotId, mentionQuery) }.getOrDefault(emptyList())
    }

    fun submitFollowUp(mode: String? = null) {
        val raw = textFieldState.text.toString()
        val msg = raw.trim()
        val readyAttachments = pendingAttachments.filter { !it.uploading && it.error == null && it.media != null }
        val readyMediaIds = readyAttachments.mapNotNull { it.media?.id }
        if ((msg.isEmpty() && readyMediaIds.isEmpty()) || sending || taskId.isBlank()) return
        val sentIds = readyAttachments.map { it.id }.toSet()
        textFieldState.setTextAndPlaceCursorAtEnd("")
        dismissedForText = null
        pendingAttachments.removeAll { it.id in sentIds }
        err = ""
        sending = true
        scope.launch {
            try {
                val updated = store.sendToTask(taskId, msg, readyMediaIds, mode)
                fallbackTask = updated
                refreshEventsIncremental()
                scrollToBottom(animated = true)
            } catch (e: Throwable) {
                if (textFieldState.text.isEmpty()) {
                    textFieldState.setTextAndPlaceCursorAtEnd(raw)
                }
                val existingIds = pendingAttachments.map { it.id }.toSet()
                pendingAttachments.addAll(0, readyAttachments.filter { it.id !in existingIds })
                err = errText(e, store.t("taskSendFailed"))
            } finally {
                sending = false
            }
        }
    }

    fun cancelCurrentTask() {
        if (cancelling || taskId.isBlank()) return
        cancelling = true
        err = ""
        scope.launch {
            try {
                val updated = store.cancelTask(taskId)
                fallbackTask = updated
                refreshEventsIncremental()
            } catch (e: Throwable) {
                err = errText(e, store.t("taskCancelFailed"))
            } finally {
                cancelling = false
            }
        }
    }

    fun openLandConfirm() {
        landRemoveWorktree = true
        showLandConfirm = true
    }

    fun openRollbackConfirm() {
        rollbackRemoveWorktree = false
        showRollbackConfirm = true
    }

    fun performLand(removeWorktree: Boolean) {
        if (landing || taskId.isBlank()) return
        landing = true
        diffErr = ""
        landMsg = ""
        landConflicts = emptyList()
        landConflictBranch = null
        scope.launch {
            try {
                val res = store.landTask(taskId, removeWorktree = removeWorktree)
                landMsg = formatLandSuccessMessage(res, store::t)
                val refreshed = refreshCurrentTask()
                if (res.removedWorktree == true || !taskHasWorktreeInfo(refreshed)) {
                    diff = null
                    patchOpen = false
                } else {
                    diffRefreshSeq += 1
                }
            } catch (e: CancellationException) {
                throw e
            } catch (e: Throwable) {
                landMsg = ""
                val hubEx = e as? HubException
                landConflicts = hubEx?.conflicts.orEmpty()
                landConflictBranch = hubEx?.branch
                diffErr = errText(e, store.t("taskLandFailed"))
            } finally {
                landing = false
            }
        }
    }

    fun performRollback(removeWorktree: Boolean) {
        if (rollingBack || taskId.isBlank()) return
        rollingBack = true
        diffErr = ""
        landMsg = ""
        landConflicts = emptyList()
        landConflictBranch = null
        scope.launch {
            try {
                val res = store.rollbackTask(taskId, removeWorktree = removeWorktree)
                val refreshed = refreshCurrentTask()
                if (res.removedWorktree == true || !taskHasWorktreeInfo(refreshed)) {
                    diff = null
                    patchOpen = false
                } else {
                    diffRefreshSeq += 1
                }
            } catch (e: CancellationException) {
                throw e
            } catch (e: Throwable) {
                diffErr = errText(e, store.t("opFailed"))
            } finally {
                rollingBack = false
            }
        }
    }

    StageTaskWorktreeDialogs(
        store = store,
        task = task,
        displayName = displayName,
        accentColor = subPal.accent,
        showLandConfirm = showLandConfirm,
        landRemoveWorktree = landRemoveWorktree,
        onLandRemoveWorktreeChange = { landRemoveWorktree = it },
        onDismissLand = { showLandConfirm = false },
        onConfirmLand = { remove ->
            showLandConfirm = false
            performLand(removeWorktree = remove)
        },
        showRollbackConfirm = showRollbackConfirm,
        rollbackRemoveWorktree = rollbackRemoveWorktree,
        onRollbackRemoveWorktreeChange = { rollbackRemoveWorktree = it },
        onDismissRollback = { showRollbackConfirm = false },
        onConfirmRollback = { remove ->
            showRollbackConfirm = false
            performRollback(removeWorktree = remove)
        },
    )

    previewMedia?.let { media ->
        MediaPreviewDialog(store = store, media = media, onDismiss = { previewMedia = null })
    }

    val bgColor = if (inWideStage) p.card else p.page
    val stampBg = if (inWideStage) p.s1 else p.card
    val diffCount = diff?.files?.size ?: 0
    val isInputBlank by remember(textFieldState) {
        derivedStateOf { textFieldState.text.isBlank() }
    }
    val showStop = running && isInputBlank && pendingAttachments.isEmpty()

    Column(
        modifier = modifier
            .fillMaxSize()
            .background(bgColor),
    ) {
        StageTaskHeader(
            store = store,
            task = task,
            avatarSeed = avatarSeed,
            parentColorHex = parentColorHex,
            running = running,
            displayName = displayName,
            liveTool = liveTool,
            hasWorktreeInfo = hasWorktreeInfo,
            diffCount = diffCount,
            canLand = canLand,
            landing = landing,
            cancelling = cancelling,
            accentColor = subPal.accent,
            onAccentColor = subPal.onAccent,
            onOpenInspector = { inspectorOpen = true },
            onOpenRipple = onOpenRipple,
            onOpenLandConfirm = ::openLandConfirm,
            onCancelTask = ::cancelCurrentTask,
        )

        HorizontalDivider(thickness = 0.5.dp, color = p.s2)

        val showComposer = task != null && task.canAcceptMessages
        val floatComposer = showComposer && !inWideStage
        var dragTargeted by remember(botId, taskId) { mutableStateOf(false) }
        val dropActivity = remember(context) { context.findActivity() }
        val dndTarget = rememberChatDropTarget(
            key = "$botId:$taskId",
            activity = dropActivity,
            onTargetedChange = { dragTargeted = it },
            onDropUris = { uris, permissions ->
                enqueueAttachmentUris(
                    scope = scope,
                    context = context,
                    store = store,
                    botId = resolvedBotId,
                    uris = uris,
                    forceImage = false,
                    pendingAttachments = pendingAttachments,
                    textFieldState = textFieldState,
                    dropPermissions = permissions,
                )
            },
            onDropText = { txt -> insertTextAtCursor(textFieldState, txt) },
        )
        Box(
            modifier = Modifier
                .weight(1f)
                .fillMaxWidth()
                .imePadding()
                .dragAndDropTarget(
                    shouldStartDragAndDrop = { event ->
                        showComposer && (event.mimeTypes().isNotEmpty() || event.toAndroidDragEvent().clipDescription != null)
                    },
                    target = dndTarget,
                ),
        ) {
            Column(modifier = Modifier.fillMaxSize()) {
                Box(
                    modifier = Modifier
                        .weight(1f)
                        .fillMaxWidth(),
                    contentAlignment = Alignment.TopCenter,
                ) {
                    val subBotLiveIdx = if (running) findSubBotLiveInsertIndex(streamItems) else streamItems.size
                    val renderSubBotLive: @Composable () -> Unit = {
                        val liveSteps = remember(events, task?.tools, liveToolSeq) {
                            buildLiveTaskSteps(events, task?.tools)
                        }
                        val activeLastTool = liveTool.ifEmpty { liveSteps.lastOrNull()?.tool.orEmpty() }
                        LiveTurnCard(
                            store = store,
                            liveTurn = LiveTurn(
                                turnId = "task_$taskId",
                                startedAt = liveStartedAt,
                                steps = liveSteps,
                                toolCount = liveSteps.size,
                                lastTool = activeLastTool.ifEmpty { null },
                                text = liveStream.ifEmpty { null },
                            ),
                            inSidebar = false,
                            expandKey = "task_live_$taskId",
                            botId = avatarSeed,
                            avatarColor = parentColorHex,
                            subBot = true,
                        )
                    }
                    val bottomPad = if (floatComposer) {
                        with(density) { composerHeightPx.toDp() }.coerceAtLeast(112.dp) + 8.dp
                    } else {
                        20.dp
                    }
                    LazyColumn(
                        state = listState,
                        modifier = Modifier
                            .widthIn(max = 760.dp)
                            .fillMaxSize(),
                        contentPadding = PaddingValues(
                            start = 16.dp,
                            end = 16.dp,
                            top = 16.dp,
                            bottom = bottomPad,
                        ),
                        verticalArrangement = Arrangement.spacedBy(16.dp),
                    ) {
                    if (landConflicts.isNotEmpty()) {
                        item(key = "land_conflicts") {
                            WorktreeLandConflictBanner(
                                store = store,
                                errorText = diffErr,
                                conflicts = landConflicts,
                                branch = landConflictBranch ?: diff?.branch ?: task?.effectiveWorktreeBranch,
                            )
                        }
                    } else if (diffErr.isNotEmpty()) {
                        item(key = "diff_err") {
                            StatusTextBanner(diffErr)
                        }
                    }
                    if (landMsg.isNotEmpty()) {
                        item(key = "land_msg") {
                            StatusTextBanner(text = landMsg, error = false)
                        }
                    }

                    items(
                        count = streamItems.size,
                        key = { idx -> streamItems[idx].id },
                        contentType = { idx -> streamItems[idx]::class.simpleName },
                    ) { idx ->
                        val item = streamItems[idx]
                        Column(
                            modifier = Modifier.fillMaxWidth(),
                            verticalArrangement = Arrangement.spacedBy(16.dp),
                        ) {
                            if (running && idx == subBotLiveIdx) {
                                renderSubBotLive()
                            }
                            val stamp = stampsByIndex.getOrNull(idx)
                            if (stamp != null) {
                                Box(modifier = Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) {
                                    TagPill(text = stamp, bg = stampBg, fg = p.mute)
                                }
                            }
                            SubBotStreamItemRow(
                                store = store,
                                item = item,
                                collabInk = subPal.collabInk,
                                isStepExpanded = item.id in expandedSteps,
                                isCopied = copiedId == item.id,
                                onToggleSteps = {
                                    expandedSteps = if (item.id in expandedSteps) expandedSteps - item.id else expandedSteps + item.id
                                },
                                onCopyAssistant = { text ->
                                    copyToClipboard(context, text)
                                    copiedId = item.id
                                    scope.launch {
                                        delay(1200)
                                        if (copiedId == item.id) copiedId = null
                                    }
                                },
                                onPreviewMedia = { previewMedia = it },
                            )
                        }
                    }

                    if (running && subBotLiveIdx >= streamItems.size) {
                        item(key = "subbot_live_tail") {
                            renderSubBotLive()
                        }
                    }

                    if (matchingApproval != null) {
                        item(key = "subbot_approval_${matchingApproval.id}") {
                            ApprovalCardView(store = store, approval = matchingApproval, pal = parentPal)
                        }
                    }

                    if (matchingQuestion != null) {
                        item(key = "subbot_question_${matchingQuestion.id}") {
                            QuestionCardView(store = store, question = matchingQuestion, pal = parentPal)
                        }
                    }

                    if (matchingSecret != null) {
                        item(key = "subbot_secret_${matchingSecret.id}") {
                            SecretRequestCardView(
                                store = store,
                                request = matchingSecret,
                                showTaskOrigin = false,
                            )
                        }
                    }

                    if (matchingTakeover != null) {
                        item(key = "subbot_takeover_${matchingTakeover.id}") {
                        val reasonText = matchingTakeover.reason.orEmpty().trim()
                        val targetText = StageStateOps.resolveTakeoverTarget(matchingTakeover, task)
                        val cardShape = RoundedCornerShape(16.dp)
                        Column(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(cardShape)
                                .background(p.card)
                                .border(0.5.dp, p.s2, cardShape)
                                .padding(14.dp),
                            verticalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                Text(
                                    text = store.t("takeoverWaitingBadge"),
                                    color = p.busyInk,
                                    fontSize = PebbleFont.caption,
                                    fontWeight = FontWeight.SemiBold,
                                    modifier = Modifier
                                        .clip(CircleShape)
                                        .background(p.busy.copy(alpha = 0.16f))
                                        .padding(horizontal = 8.dp, vertical = 3.dp),
                                )
                                if (targetText.isNotEmpty() && targetText != "local") {
                                    Text(
                                        text = targetText,
                                        color = p.mute,
                                        fontSize = PebbleFont.caption,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                                Spacer(modifier = Modifier.weight(1f))
                                Icon(
                                    painter = painterResource(PebbleIcons.PanTool),
                                    contentDescription = null,
                                    tint = p.busyInk,
                                    modifier = Modifier.size(16.dp),
                                )
                            }
                            Text(
                                text = reasonText.ifEmpty { store.t("taskWaitingTakeoverTitle") },
                                color = p.text,
                                fontSize = PebbleFont.body,
                            )
                            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                OutlinedButton(
                                    onClick = { onOpenDesktop(StageStateOps.resolveTakeoverTarget(matchingTakeover, task)) },
                                ) {
                                    Text(store.t("taskOpenTakeover"), color = p.text, fontSize = PebbleFont.secondary)
                                }
                                Button(
                                    onClick = {
                                        if (!resolvingTakeover) {
                                            resolvingTakeover = true
                                            scope.launch {
                                                runCatching { store.resolveTakeover(matchingTakeover.id) }
                                                resolvingTakeover = false
                                            }
                                        }
                                    },
                                    enabled = !resolvingTakeover,
                                    colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                                ) {
                                    Text(store.t("resumeAI"), fontSize = PebbleFont.secondary)
                                }
                            }
                        }
                        }
                    }

                    if (task?.status == "paused_quota") {
                        item(key = "subbot_paused_quota") {
                        Column(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(RoundedCornerShape(14.dp))
                                .background(p.pink)
                                .padding(12.dp),
                            verticalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Text(
                                text = task.error?.takeIf { it.isNotEmpty() } ?: store.t("subBotQuotaPausedHint"),
                                color = p.pinkInk,
                                fontSize = PebbleFont.secondary,
                                fontWeight = FontWeight.Medium,
                            )
                            Button(
                                onClick = { openSettingsTrigger += 1 },
                                colors = ButtonDefaults.buttonColors(containerColor = subPal.accent, contentColor = subPal.onAccent),
                                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                            ) {
                                Text(store.t("subBotSwitchModelBtn"), fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold)
                            }
                        }
                        }
                    } else {
                        val errStr = task?.error.orEmpty()
                        if (errStr.isNotEmpty() && streamItems.none { it is SubBotStreamItem.ErrorItem && it.text == errStr }) {
                            item(key = "subbot_task_error") {
                                StatusTextBanner(errStr)
                            }
                        }
                    }

                    if (task != null) {
                        item(key = "subbot_queued_tray") {
                        QueuedTray(
                            store = store,
                            items = task.queuedItems.orEmpty(),
                            queuedCount = task.queued ?: 0,
                            queueHeld = task.queueHeld == true,
                            running = running,
                            supportsSteer = task.supportsSteer == true,
                            pal = subPal,
                            inSidebar = inWideStage,
                            subBotStyle = true,
                            onResume = {
                                val updated = store.resumeTaskQueue(task.id)
                                fallbackTask = updated
                                refreshEventsIncremental()
                            },
                            onSteerItem = { itemId ->
                                val updated = store.steerTaskQueueItem(task.id, itemId)
                                fallbackTask = updated
                                refreshEventsIncremental()
                            },
                            onEditItem = { itemId, text ->
                                val updated = store.updateTaskQueueItem(task.id, itemId, text)
                                fallbackTask = updated
                            },
                            onDeleteItem = { itemId ->
                                val updated = store.deleteTaskQueueItem(task.id, itemId)
                                fallbackTask = updated
                            },
                            onError = { err = it },
                        )
                        }
                    }
                    }
                val floatJumpBottom = if (floatComposer) {
                    with(density) { composerHeightPx.toDp() }.coerceAtLeast(112.dp) + 6.dp
                } else {
                    12.dp
                }
                androidx.compose.animation.AnimatedVisibility(
                    visible = showScrollBottom,
                    enter = fadeIn() + scaleIn(initialScale = 0.85f),
                    exit = fadeOut() + scaleOut(targetScale = 0.85f),
                    modifier = Modifier
                        .align(Alignment.BottomEnd)
                        .padding(end = 16.dp, bottom = floatJumpBottom),
                ) {
                    FilledTonalIconButton(
                        onClick = { scope.launch { scrollToBottom(animated = true) } },
                        shape = CircleShape,
                        colors = IconButtonDefaults.filledTonalIconButtonColors(
                            containerColor = p.card,
                            contentColor = p.text2,
                        ),
                    ) {
                        Icon(
                            painter = painterResource(PebbleIcons.ArrowDownward),
                            contentDescription = store.t("jumpToLatest"),
                            modifier = Modifier.size(18.dp),
                        )
                    }
                }
            }

            if (showComposer && inWideStage && task != null) {
                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .background(bgColor),
                    contentAlignment = Alignment.BottomCenter,
                ) {
                    ChatComposer(
                        store = store,
                        botId = task.id,
                        bot = virtualBot,
                        botName = composerTargetName,
                        pal = subPal,
                        compact = false,
                        inDesktopSidebar = true,
                        topDock = if (err.isNotEmpty()) {
                            { StatusTextBanner(err) }
                        } else {
                            null
                        },
                        textFieldState = textFieldState,
                        sending = sending,
                        showStop = showStop,
                        slashQuery = slashQuery,
                        filteredCommands = filteredCommands,
                        activeMentionRange = activeMentionRange,
                        mentions = mentions,
                        pendingAttachments = pendingAttachments,
                        onUpdateInput = { next ->
                            dismissedForText = next
                            textFieldState.setTextAndPlaceCursorAtEnd(next)
                        },
                        onDismissAutocomplete = { dismissedForText = textFieldState.text.toString() },
                        onRemoveAttachment = { id ->
                            val target = pendingAttachments.firstOrNull { it.id == id }
                            cancelAndCleanupPendingAttachment(scope, store, resolvedBotId, target)
                            if (target?.isImage == true) {
                                val imgIdx = pendingAttachments.filter { it.isImage }.indexOfFirst { it.id == id } + 1
                                if (imgIdx > 0) {
                                    val updated = removeImageTokenFromDraft(textFieldState.text.toString(), imgIdx)
                                    textFieldState.setTextAndPlaceCursorAtEnd(updated)
                                }
                            }
                            pendingAttachments.removeAll { it.id == id }
                        },
                        onRetryAttachment = { id ->
                            retryPendingAttachmentUpload(scope, store, resolvedBotId, id, pendingAttachments)
                        },
                        onPickPhotos = { photoPicker.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageOnly)) },
                        onPickFiles = { filePicker.launch(arrayOf("*/*")) },
                        onInterrupt = ::cancelCurrentTask,
                        onSubmit = { mode -> submitFollowUp(mode) },
                        onError = { err = it },
                        placeholderOverride = composerPlaceholder,
                        openSettingsTrigger = openSettingsTrigger,
                        running = running,
                        supportsSteer = task.supportsSteer,
                        queueHeld = task.queueHeld,
                        queuedCount = (task.queued ?: 0).coerceAtLeast(0),
                        queuedItems = task.queuedItems.orEmpty(),
                        onResumeQueue = {
                            val updated = store.resumeTaskQueue(taskId)
                            fallbackTask = updated
                            refreshEventsIncremental()
                        },
                        onSteerQueueItem = { itemId ->
                            val updated = store.steerTaskQueueItem(taskId, itemId)
                            fallbackTask = updated
                            refreshEventsIncremental()
                        },
                        onEditQueueItem = { itemId, text ->
                            val updated = store.updateTaskQueueItem(taskId, itemId, text)
                            fallbackTask = updated
                        },
                        onDeleteQueueItem = { itemId ->
                            val updated = store.deleteTaskQueueItem(taskId, itemId)
                            fallbackTask = updated
                        },
                        onCustomUpdateRuntime = { patch ->
                            val updated = store.updateTask(taskId, patch)
                            fallbackTask = updated
                        },
                        onPasteUris = { uris ->
                            enqueueAttachmentUris(
                                scope = scope,
                                context = context,
                                store = store,
                                botId = resolvedBotId,
                                uris = uris,
                                forceImage = false,
                                pendingAttachments = pendingAttachments,
                                textFieldState = textFieldState,
                            )
                        },
                        showContextRing = false,
                    )
                }
            }
            if (!showComposer && err.isNotEmpty()) {
                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .background(bgColor)
                        .padding(horizontal = 16.dp, vertical = 8.dp),
                    contentAlignment = Alignment.Center,
                ) {
                    Box(modifier = Modifier.widthIn(max = 760.dp).fillMaxWidth()) {
                        StatusTextBanner(err)
                    }
                }
            }
            }

            if (floatComposer && task != null) {
                ChatComposer(
                    store = store,
                    botId = task.id,
                    bot = virtualBot,
                    botName = composerTargetName,
                    pal = subPal,
                    compact = true,
                    inDesktopSidebar = false,
                    topDock = if (err.isNotEmpty()) {
                        { StatusTextBanner(err) }
                    } else {
                        null
                    },
                    textFieldState = textFieldState,
                    sending = sending,
                    showStop = showStop,
                    slashQuery = slashQuery,
                    filteredCommands = filteredCommands,
                    activeMentionRange = activeMentionRange,
                    mentions = mentions,
                    pendingAttachments = pendingAttachments,
                    onUpdateInput = { next ->
                        dismissedForText = next
                        textFieldState.setTextAndPlaceCursorAtEnd(next)
                    },
                    onDismissAutocomplete = { dismissedForText = textFieldState.text.toString() },
                    onRemoveAttachment = { id ->
                        val target = pendingAttachments.firstOrNull { it.id == id }
                        cancelAndCleanupPendingAttachment(scope, store, resolvedBotId, target)
                        if (target?.isImage == true) {
                            val imgIdx = pendingAttachments.filter { it.isImage }.indexOfFirst { it.id == id } + 1
                            if (imgIdx > 0) {
                                val updated = removeImageTokenFromDraft(textFieldState.text.toString(), imgIdx)
                                textFieldState.setTextAndPlaceCursorAtEnd(updated)
                            }
                        }
                        pendingAttachments.removeAll { it.id == id }
                    },
                    onRetryAttachment = { id ->
                        retryPendingAttachmentUpload(scope, store, resolvedBotId, id, pendingAttachments)
                    },
                    onPickPhotos = { photoPicker.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageOnly)) },
                    onPickFiles = { filePicker.launch(arrayOf("*/*")) },
                    onInterrupt = ::cancelCurrentTask,
                    onSubmit = { mode -> submitFollowUp(mode) },
                    onError = { err = it },
                    placeholderOverride = composerPlaceholder,
                    openSettingsTrigger = openSettingsTrigger,
                    running = running,
                    supportsSteer = task.supportsSteer,
                    queueHeld = task.queueHeld,
                    queuedCount = (task.queued ?: 0).coerceAtLeast(0),
                    queuedItems = task.queuedItems.orEmpty(),
                    onResumeQueue = {
                        val updated = store.resumeTaskQueue(taskId)
                        fallbackTask = updated
                        refreshEventsIncremental()
                    },
                    onSteerQueueItem = { itemId ->
                        val updated = store.steerTaskQueueItem(taskId, itemId)
                        fallbackTask = updated
                        refreshEventsIncremental()
                    },
                    onEditQueueItem = { itemId, text ->
                        val updated = store.updateTaskQueueItem(taskId, itemId, text)
                        fallbackTask = updated
                    },
                    onDeleteQueueItem = { itemId ->
                        val updated = store.deleteTaskQueueItem(taskId, itemId)
                        fallbackTask = updated
                    },
                    onCustomUpdateRuntime = { patch ->
                        val updated = store.updateTask(taskId, patch)
                        fallbackTask = updated
                    },
                    onPasteUris = { uris ->
                        enqueueAttachmentUris(
                            scope = scope,
                            context = context,
                            store = store,
                            botId = resolvedBotId,
                            uris = uris,
                            forceImage = false,
                            pendingAttachments = pendingAttachments,
                            textFieldState = textFieldState,
                        )
                    },
                    showContextRing = false,
                    onHeightPxChanged = { h ->
                        if (h > 0 && h != composerHeightPx) {
                            composerHeightPx = h
                        }
                    },
                )
            }

            ChatDropOverlay(
                visible = dragTargeted,
                hint = store.t("dropFilesHint"),
                accent = parentPal.accent,
            )
        }
    }

    if (inspectorOpen && task != null) {
        StageTaskInspectorSheet(
            store = store,
            task = task,
            avatarSeed = avatarSeed,
            parentColorHex = parentColorHex,
            running = running,
            displayName = displayName,
            accentColor = subPal.accent,
            onAccentColor = subPal.onAccent,
            hasWorktreeInfo = hasWorktreeInfo,
            diff = diff,
            diffLoading = diffLoading,
            diffErr = diffErr,
            landConflicts = landConflicts,
            landConflictBranch = landConflictBranch,
            landMsg = landMsg,
            patchOpen = patchOpen,
            onTogglePatch = { patchOpen = !patchOpen },
            canLand = canLand,
            landing = landing,
            canRollback = canRollback,
            rollingBack = rollingBack,
            onRefreshDiff = { scope.launch { loadDiff() } },
            onOpenLandConfirm = ::openLandConfirm,
            onOpenRollbackConfirm = ::openRollbackConfirm,
            onDismiss = { inspectorOpen = false },
        )
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun StageTaskHeader(
    store: PebbleStore,
    task: BotTask?,
    avatarSeed: String,
    parentColorHex: String?,
    running: Boolean,
    displayName: String,
    liveTool: String,
    hasWorktreeInfo: Boolean,
    diffCount: Int,
    canLand: Boolean,
    landing: Boolean,
    cancelling: Boolean,
    accentColor: Color,
    onAccentColor: Color,
    onOpenInspector: () -> Unit,
    onOpenRipple: (String) -> Unit,
    onOpenLandConfirm: () -> Unit,
    onCancelTask: () -> Unit,
) {
    val p = LocalPalette.current
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .padding(horizontal = 16.dp, vertical = 10.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            BotAvatar(id = avatarSeed, size = 28.dp, color = parentColorHex, busy = running, subBot = true)

            Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    Text(
                        text = displayName,
                        color = p.text,
                        fontSize = PebbleFont.cardTitle,
                        fontWeight = FontWeight.SemiBold,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f, fill = false),
                    )
                    if (task != null) {
                        val (fg, bg) = taskStatusColors(task.status, p)
                        TagPill(text = taskStatusText(task.status, store), bg = bg, fg = fg)
                    }
                }

                if (task != null) {
                    val routing = formatTaskRouting(task.placement, task.deviceId, store.nodes, store::t)
                    val dev = taskDeviceLabel(task.deviceId, store.nodes)
                    val subtitle = if (liveTool.isNotEmpty()) {
                        store.t("taskRunningTool", mapOf("tool" to liveTool))
                    } else {
                        listOfNotNull(
                            task.role?.takeIf { it.isNotEmpty() } ?: taskKindText(task.kind, store),
                            task.model?.takeIf { it.isNotEmpty() } ?: task.harness?.takeIf { it.isNotEmpty() },
                            routing?.summary?.takeIf { it != routing.badgeText } ?: if (routing == null) dev else null,
                        ).joinToString(" · ")
                    }
                    if (routing != null || subtitle.isNotEmpty()) {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            if (routing != null) {
                                CompactRoutingBadge(routing)
                            }
                            if (subtitle.isNotEmpty()) {
                                Text(
                                    text = subtitle,
                                    color = if (liveTool.isNotEmpty()) p.busyInk else p.mute,
                                    fontSize = PebbleFont.caption,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                    modifier = Modifier.weight(1f, fill = false),
                                )
                            }
                        }
                    }
                }
            }

            if (task != null) {
                IconButton(onClick = onOpenInspector) {
                    Icon(
                        painter = painterResource(PebbleIcons.Tune),
                        contentDescription = store.t("subBotDetailsBtn"),
                        tint = p.text2,
                        modifier = Modifier.size(18.dp),
                    )
                }
            }
        }

        if (task != null) {
            FlowRow(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                task.rippleId?.takeIf { it.isNotEmpty() }?.let { rid ->
                    OutlinedButton(
                        onClick = { onOpenRipple(rid) },
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                    ) {
                        Text(store.t("subBotOpenRipple"), color = p.text, fontSize = PebbleFont.caption)
                    }
                }

                if (hasWorktreeInfo) {
                    OutlinedButton(
                        onClick = onOpenInspector,
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                    ) {
                        Text(
                            text = if (diffCount > 0) {
                                store.t("subBotChangesCount", mapOf("n" to diffCount))
                            } else {
                                store.t("subBotChangesBtn")
                            },
                            color = p.text,
                            fontSize = PebbleFont.caption,
                        )
                    }
                }

                if (canLand) {
                    Button(
                        onClick = onOpenLandConfirm,
                        enabled = !landing,
                        colors = ButtonDefaults.buttonColors(containerColor = accentColor, contentColor = onAccentColor),
                        contentPadding = PaddingValues(horizontal = 14.dp, vertical = 6.dp),
                    ) {
                        Text(store.t("taskLandBtn"), fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold)
                    }
                }

                if (task.isActive && task.status != "waiting") {
                    OutlinedButton(
                        onClick = onCancelTask,
                        enabled = !cancelling,
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                    ) {
                        Text(store.t("taskCancelBtn"), color = p.danger, fontSize = PebbleFont.caption)
                    }
                }
            }
        }
    }
}

@Composable
private fun StageTaskWorktreeDialogs(
    store: PebbleStore,
    task: BotTask?,
    displayName: String,
    accentColor: Color,
    showLandConfirm: Boolean,
    landRemoveWorktree: Boolean,
    onLandRemoveWorktreeChange: (Boolean) -> Unit,
    onDismissLand: () -> Unit,
    onConfirmLand: (Boolean) -> Unit,
    showRollbackConfirm: Boolean,
    rollbackRemoveWorktree: Boolean,
    onRollbackRemoveWorktreeChange: (Boolean) -> Unit,
    onDismissRollback: () -> Unit,
    onConfirmRollback: (Boolean) -> Unit,
) {
    val p = LocalPalette.current
    if (showLandConfirm) {
        AlertDialog(
            onDismissRequest = onDismissLand,
            containerColor = p.card,
            titleContentColor = p.text,
            textContentColor = p.text2,
            title = {
                Text(
                    text = store.t("taskLandConfirmTitle", mapOf("title" to displayName)),
                    fontSize = PebbleFont.title,
                    fontWeight = FontWeight.Bold,
                )
            },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Text(store.t("taskLandConfirmDesc"), fontSize = PebbleFont.body)
                    DialogCheckboxRow(
                        checked = landRemoveWorktree,
                        label = store.t("taskLandRemoveWorktree"),
                        onCheckedChange = onLandRemoveWorktreeChange,
                    )
                }
            },
            confirmButton = {
                TextButton(
                    onClick = { onConfirmLand(landRemoveWorktree) },
                    colors = ButtonDefaults.textButtonColors(contentColor = accentColor),
                ) {
                    Text(store.t("taskLandBtn"), fontWeight = FontWeight.SemiBold)
                }
            },
            dismissButton = {
                TextButton(onClick = onDismissLand) {
                    Text(store.t("cancel"), color = p.text2)
                }
            },
        )
    }

    if (showRollbackConfirm) {
        val hasRemovableWorktree = task?.isolation == "worktree" && !task.worktreePath.isNullOrBlank()
        AlertDialog(
            onDismissRequest = onDismissRollback,
            containerColor = p.card,
            titleContentColor = p.text,
            textContentColor = p.text2,
            title = {
                Text(
                    text = store.t("taskRollbackConfirmTitle", mapOf("title" to displayName)),
                    fontSize = PebbleFont.title,
                    fontWeight = FontWeight.Bold,
                )
            },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Text(store.t("taskRollbackConfirmDesc"), fontSize = PebbleFont.body)
                    if (hasRemovableWorktree) {
                        DialogCheckboxRow(
                            checked = rollbackRemoveWorktree,
                            label = store.t("taskRollbackRemoveWorktree"),
                            onCheckedChange = onRollbackRemoveWorktreeChange,
                        )
                    }
                }
            },
            confirmButton = {
                TextButton(
                    onClick = { onConfirmRollback(hasRemovableWorktree && rollbackRemoveWorktree) },
                    colors = ButtonDefaults.textButtonColors(contentColor = p.danger),
                ) {
                    Text(store.t("taskRollbackBtn"), fontWeight = FontWeight.SemiBold)
                }
            },
            dismissButton = {
                TextButton(onClick = onDismissRollback) {
                    Text(store.t("cancel"), color = p.text2)
                }
            },
        )
    }
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
private fun StageTaskInspectorSheet(
    store: PebbleStore,
    task: BotTask,
    avatarSeed: String,
    parentColorHex: String?,
    running: Boolean,
    displayName: String,
    accentColor: Color,
    onAccentColor: Color,
    hasWorktreeInfo: Boolean,
    diff: TaskDiffResult?,
    diffLoading: Boolean,
    diffErr: String,
    landConflicts: List<String>,
    landConflictBranch: String?,
    landMsg: String,
    patchOpen: Boolean,
    onTogglePatch: () -> Unit,
    canLand: Boolean,
    landing: Boolean,
    canRollback: Boolean,
    rollingBack: Boolean,
    onRefreshDiff: () -> Unit,
    onOpenLandConfirm: () -> Unit,
    onOpenRollbackConfirm: () -> Unit,
    onDismiss: () -> Unit,
) {
    val p = LocalPalette.current
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    ModalBottomSheet(
        onDismissRequest = onDismiss,
        sheetState = sheetState,
        containerColor = p.page,
    ) {
        val dev = taskDeviceLabel(task.deviceId, store.nodes) ?: store.t("taskDeviceLocal")
        val files = diff?.files.orEmpty()
        val patch = diff?.patch.orEmpty()

        Column(
            modifier = Modifier
                .fillMaxWidth()
                .verticalScroll(rememberScrollState())
                .padding(horizontal = 20.dp, vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(14.dp),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                BotAvatar(id = avatarSeed, size = 28.dp, color = parentColorHex, busy = running, subBot = true)
                Column(modifier = Modifier.weight(1f)) {
                    Text(displayName, color = p.text, fontSize = PebbleFont.cardTitle, fontWeight = FontWeight.SemiBold)
                    Text(store.t("subBotDetailsTitle"), color = p.mute, fontSize = PebbleFont.caption)
                }
                TextButton(onClick = onDismiss) {
                    Text(store.t("close"), color = p.text2)
                }
            }

            if (landConflicts.isNotEmpty()) {
                WorktreeLandConflictBanner(
                    store = store,
                    errorText = diffErr,
                    conflicts = landConflicts,
                    branch = landConflictBranch ?: diff?.branch ?: task.effectiveWorktreeBranch,
                )
            } else if (diffErr.isNotEmpty()) {
                StatusTextBanner(diffErr)
            }
            if (landMsg.isNotEmpty()) {
                StatusTextBanner(text = landMsg, error = false)
            }

            if (hasWorktreeInfo) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(RoundedCornerShape(16.dp))
                        .background(p.card)
                        .padding(14.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(store.t("taskDiffTitle"), color = p.mute, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold)
                    if (diff?.truncated == true) {
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(RoundedCornerShape(10.dp))
                                .background(p.s1)
                                .padding(horizontal = 10.dp, vertical = 8.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Icon(
                                painter = painterResource(PebbleIcons.Warning),
                                contentDescription = null,
                                tint = p.busy,
                                modifier = Modifier.size(16.dp),
                            )
                            Text(
                                text = store.t("taskDiffTruncated"),
                                color = p.text,
                                fontSize = PebbleFont.caption,
                                fontWeight = FontWeight.Medium,
                            )
                        }
                    }
                    if (diffLoading && diff == null) {
                        CircularProgressIndicator(strokeWidth = 2.dp, modifier = Modifier.size(18.dp))
                    } else if (files.isEmpty() && patch.isEmpty()) {
                        Text(store.t("taskDiffEmpty"), color = p.text2, fontSize = PebbleFont.secondary)
                    } else {
                        files.forEach { f ->
                            val statusCode = f.status?.ifEmpty { "M" } ?: "M"
                            val statusColor = when (statusCode.firstOrNull()?.uppercaseChar()) {
                                'A' -> p.sageInk
                                'D' -> p.danger
                                'R' -> p.lilacInk
                                else -> p.text2
                            }
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                Text(
                                    text = statusCode,
                                    color = statusColor,
                                    fontFamily = MonoFont,
                                    fontSize = PebbleFont.caption,
                                    fontWeight = FontWeight.Bold,
                                )
                                Text(
                                    text = f.path,
                                    color = p.text,
                                    fontFamily = MonoFont,
                                    fontSize = PebbleFont.caption,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                    modifier = Modifier.weight(1f),
                                )
                                if (f.binary == true) {
                                    Text(
                                        text = "BIN",
                                        color = p.mute,
                                        fontFamily = MonoFont,
                                        fontSize = PebbleFont.caption,
                                    )
                                } else if ((f.additions ?: 0) > 0 || (f.deletions ?: 0) > 0) {
                                    Row(horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                                        if ((f.additions ?: 0) > 0) {
                                            Text(
                                                text = "+${f.additions}",
                                                color = p.sageInk,
                                                fontFamily = MonoFont,
                                                fontSize = PebbleFont.caption,
                                            )
                                        }
                                        if ((f.deletions ?: 0) > 0) {
                                            Text(
                                                text = "-${f.deletions}",
                                                color = p.danger,
                                                fontFamily = MonoFont,
                                                fontSize = PebbleFont.caption,
                                            )
                                        }
                                    }
                                }
                            }
                        }
                        if (patch.isNotEmpty()) {
                            TextButton(onClick = onTogglePatch) {
                                Text(
                                    store.t(if (patchOpen) "taskDiffHidePatch" else "taskDiffShowPatch"),
                                    color = accentColor,
                                    fontSize = PebbleFont.caption,
                                )
                            }
                            if (patchOpen) {
                                SelectionContainer {
                                    Box(
                                        modifier = Modifier
                                            .fillMaxWidth()
                                            .heightIn(max = 320.dp)
                                            .clip(RoundedCornerShape(10.dp))
                                            .background(p.s1)
                                            .verticalScroll(rememberScrollState())
                                            .horizontalScroll(rememberScrollState())
                                            .padding(10.dp),
                                    ) {
                                        Text(patch, color = p.text, fontFamily = MonoFont, fontSize = PebbleFont.caption)
                                    }
                                }
                            }
                        }
                    }

                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        OutlinedButton(
                            onClick = onRefreshDiff,
                            enabled = !diffLoading,
                        ) {
                            Text(store.t("taskDiffRefresh"), color = p.text, fontSize = PebbleFont.caption)
                        }
                        if (canLand) {
                            Button(
                                onClick = onOpenLandConfirm,
                                enabled = !landing,
                                colors = ButtonDefaults.buttonColors(containerColor = accentColor, contentColor = onAccentColor),
                            ) {
                                Text(store.t("taskLandBtn"), fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold)
                            }
                        }
                        if (canRollback) {
                            OutlinedButton(
                                onClick = onOpenRollbackConfirm,
                                enabled = !rollingBack,
                            ) {
                                Text(store.t("taskRollbackBtn"), color = p.danger, fontSize = PebbleFont.caption)
                            }
                        }
                    }
                }
            }

            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .clip(RoundedCornerShape(16.dp))
                    .background(p.card)
                    .padding(14.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                Text(store.t("subBotDetailsBtn"), color = p.mute, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold)
                val inspectorRouting = formatTaskRouting(task.placement, task.deviceId, store.nodes, store::t)
                if (inspectorRouting != null) {
                    val routingValue = if (inspectorRouting.isSplit) {
                        "${inspectorRouting.modeLabel} · ${inspectorRouting.summary}"
                    } else {
                        inspectorRouting.summary
                    }
                    InspectorDetailRow(store.t("taskRoutingLabel"), routingValue)
                    InspectorDetailRow(store.t("taskRoutingAgentHost"), inspectorRouting.agentHostLabel)
                    InspectorDetailRow(store.t("taskRoutingTargetDevice"), inspectorRouting.targetDeviceLabel)
                    if (inspectorRouting.reason.isNotEmpty()) {
                        Text(
                            text = inspectorRouting.reason,
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                        )
                    }
                } else {
                    InspectorDetailRow(store.t("taskDeviceLabel"), dev)
                }
                task.harness?.takeIf { it.isNotEmpty() }?.let { InspectorDetailRow(store.t("taskHarnessLabel"), it) }
                task.model?.takeIf { it.isNotEmpty() }?.let { InspectorDetailRow(store.t("taskModelLabel"), it) }
                task.permissionMode?.takeIf { it.isNotEmpty() }?.let { pm ->
                    val norm = store.clampPermissionMode(pm, task.harness.orEmpty())
                    InspectorDetailRow(store.t("permMode"), store.t("permMode_$norm"))
                }
                task.isolation?.takeIf { it.isNotBlank() }?.let { iso ->
                    val isoText = when (iso) {
                        "worktree" -> store.t("rippleIsolationWorktree")
                        "current" -> store.t("rippleIsolationShared")
                        else -> iso
                    }
                    InspectorDetailRow(store.t("rippleMemberIsolationLabel"), isoText)
                }
                (diff?.branch?.takeIf { it.isNotBlank() } ?: task.effectiveWorktreeBranch)?.let {
                    InspectorDetailRow(store.t("taskWorktreeBranch"), it, mono = true)
                }
                (diff?.worktreePath?.takeIf { it.isNotBlank() } ?: task.worktreePath?.takeIf { it.isNotBlank() })?.let {
                    InspectorDetailRow(store.t("taskWorktreePath"), it, mono = true)
                }
                task.workdir?.takeIf { it.isNotEmpty() }?.let { InspectorDetailRow(store.t("taskWorkdirLabel"), it, mono = true) }
                task.delivery?.takeIf { it.isNotEmpty() }?.let { InspectorDetailRow(store.t("taskDeliveryLabel"), it) }
                if ((task.costUsd ?: 0.0) > 0.0) {
                    InspectorDetailRow(store.t("statCost"), String.format(Locale.US, "$%.4f", task.costUsd))
                }
                if ((task.inputTokens ?: 0) > 0 || (task.outputTokens ?: 0) > 0) {
                    InspectorDetailRow("Tokens", "${task.inputTokens ?: 0} / ${task.outputTokens ?: 0}")
                }
            }

            Spacer(Modifier.height(16.dp))
        }
    }
}

internal fun taskHasWorktreeInfo(task: BotTask?): Boolean {
    val t = task ?: return false
    if (t.isolation == "temp_dir") return false
    return (t.isolation == "worktree" && !t.worktreePath.isNullOrBlank()) ||
        !t.checkpointRef.isNullOrBlank()
}

internal fun taskCanLand(task: BotTask?): Boolean {
    val t = task ?: return false
    val ready = t.status == "waiting" || t.status == "completed" || t.status == "paused_quota"
    return ready && t.isolation == "worktree" && !t.worktreePath.isNullOrBlank()
}

internal fun taskCanRollback(task: BotTask?, diff: TaskDiffResult?): Boolean {
    val t = task ?: return false
    if (t.isActive || t.isolation == "temp_dir") return false
    return !diff?.checkpointRef.isNullOrBlank() ||
        !t.checkpointRef.isNullOrBlank() ||
        (t.isolation == "worktree" && !t.worktreePath.isNullOrBlank())
}

internal fun formatLandSuccessMessage(
    res: TaskLandResult,
    t: (String, Map<String, Any>) -> String,
): String {
    if (res.clean == true) return t("taskLandClean", emptyMap())
    val count = res.appliedFiles?.size ?: 0
    val targetBranch = res.targetBranch?.trim().orEmpty()
    return if (targetBranch.isNotEmpty()) {
        t("taskLandDoneBranch", mapOf("n" to count, "branch" to targetBranch))
    } else {
        t("taskLandDone", mapOf("n" to count))
    }
}

internal fun isUnlandedWorktreeError(ex: Throwable): Boolean {
    if (ex is HubException && ex.code == "worktree_unlanded_changes") return true
    return ex.message.orEmpty().lowercase().contains("unlanded")
}

@Composable
internal fun DialogCheckboxRow(
    checked: Boolean,
    label: String,
    onCheckedChange: (Boolean) -> Unit,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    Row(
        modifier = modifier
            .fillMaxWidth()
            .toggleable(
                value = checked,
                role = Role.Checkbox,
                onValueChange = onCheckedChange,
            )
            .padding(vertical = 2.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Checkbox(
            checked = checked,
            onCheckedChange = null,
        )
        Text(
            text = label,
            color = p.text,
            fontSize = PebbleFont.secondary,
        )
    }
}

@Composable
internal fun WorktreeLandConflictBanner(
    store: PebbleStore,
    errorText: String,
    conflicts: List<String>,
    branch: String?,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    Column(
        modifier = modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(12.dp))
            .background(p.pink)
            .padding(12.dp),
        verticalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        Row(
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Icon(
                painter = painterResource(PebbleIcons.Warning),
                contentDescription = null,
                tint = p.pinkInk,
                modifier = Modifier.size(16.dp),
            )
            Text(
                text = store.t("taskLandConflictTitle", mapOf("n" to conflicts.size)),
                color = p.pinkInk,
                fontSize = PebbleFont.secondary,
                fontWeight = FontWeight.SemiBold,
            )
        }
        branch?.trim()?.takeIf { it.isNotEmpty() }?.let { br ->
            Text(
                text = "${store.t("taskWorktreeBranch")}: $br",
                color = p.text2,
                fontFamily = MonoFont,
                fontSize = PebbleFont.caption,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }
        SelectionContainer {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .heightIn(max = 160.dp)
                    .verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(2.dp),
            ) {
                conflicts.forEach { path ->
                    Text(
                        text = path,
                        color = p.text,
                        fontFamily = MonoFont,
                        fontSize = PebbleFont.caption,
                    )
                }
            }
        }
        if (errorText.isNotBlank()) {
            Text(
                text = errorText,
                color = p.pinkInk,
                fontSize = PebbleFont.caption,
                maxLines = 3,
                overflow = TextOverflow.Ellipsis,
            )
        }
    }
}

@Composable
private fun InspectorDetailRow(label: String, value: String, mono: Boolean = false) {
    val p = LocalPalette.current
    Row(
        modifier = Modifier.fillMaxWidth(),
        horizontalArrangement = Arrangement.spacedBy(12.dp),
        verticalAlignment = Alignment.Top,
    ) {
        Text(
            text = label,
            color = p.mute,
            fontSize = PebbleFont.caption,
            modifier = Modifier.widthIn(min = 76.dp),
        )
        if (mono) {
            SelectionContainer(modifier = Modifier.weight(1f)) {
                Text(
                    text = value,
                    color = p.text,
                    fontFamily = MonoFont,
                    fontSize = PebbleFont.caption,
                )
            }
        } else {
            Text(
                text = value,
                color = p.text,
                fontSize = PebbleFont.caption,
                modifier = Modifier.weight(1f),
            )
        }
    }
}

private fun eventField(payload: JsonElement?, key: String): String? =
    (payload as? JsonObject)?.get(key)?.asDisplayString()?.takeIf { it.isNotEmpty() }

internal fun findSubBotLiveInsertIndex(items: List<SubBotStreamItem>): Int {
    var idx = items.size
    while (idx > 0 && items[idx - 1] is SubBotStreamItem.UserMsg) {
        var hasEarlierInRun = false
        for (i in (idx - 2) downTo 0) {
            when (items[i]) {
                is SubBotStreamItem.UserMsg, is SubBotStreamItem.StepsGroup -> {
                    hasEarlierInRun = true
                    break
                }
                is SubBotStreamItem.AssistantMsg, is SubBotStreamItem.ErrorItem -> break
            }
        }
        if (hasEarlierInRun) {
            idx -= 1
        } else {
            break
        }
    }
    return idx
}

internal fun buildLiveTaskSteps(
    events: List<BotTaskEvent>,
    fallbackTools: List<String>? = null,
): List<LiveTurnStep> {
    var boundaryIdx = events.indexOfLast { it.eventType == "message" || it.eventType == "error" }
    var endedOnQueuedUser = false
    if (boundaryIdx >= 0 && events[boundaryIdx].eventType == "message" &&
        eventField(events[boundaryIdx].payload, "role") == "user"
    ) {
        for (i in (boundaryIdx - 1) downTo 0) {
            val ev = events[i]
            if (ev.eventType == "tool_use" ||
                (ev.eventType == "message" && eventField(ev.payload, "role") == "user")
            ) {
                endedOnQueuedUser = true
                break
            }
            if (ev.eventType == "error" ||
                (ev.eventType == "message" && eventField(ev.payload, "role") != "user")
            ) {
                break
            }
        }
    }
    val tail = if (boundaryIdx >= 0) events.subList(boundaryIdx + 1, events.size) else events
    val steps = mutableListOf<LiveTurnStep>()
    for (ev in tail) {
        if (ev.eventType != "tool_use") continue
        val tool = eventField(ev.payload, "tool") ?: "tool"
        steps.add(
            LiveTurnStep(
                seq = ev.seq,
                kind = "tool",
                tool = tool,
                createdAt = parseIsoInstant(ev.createdAt)?.toEpochMilli() ?: 0L,
            ),
        )
    }
    if (steps.isEmpty() && !endedOnQueuedUser && !fallbackTools.isNullOrEmpty()) {
        var idx = 1L
        for (entry in fallbackTools) {
            val clean = entry.trim()
            if (clean.isEmpty()) continue
            val mulIdx = clean.lastIndexOf('\u00d7')
            val count = if (mulIdx > 0) clean.substring(mulIdx + 1).toIntOrNull() else null
            val name = if (count != null && count > 0) clean.substring(0, mulIdx) else clean
            repeat((count ?: 1).coerceAtMost(50)) {
                steps.add(LiveTurnStep(seq = idx++, kind = "tool", tool = name, createdAt = 0L))
            }
        }
    }
    return steps
}

private fun parseEventMedia(payload: JsonElement?): List<MessageMedia> {
    val arr = (payload as? JsonObject)?.get("media") as? JsonArray ?: return emptyList()
    return arr.mapNotNull { elem ->
        val obj = elem as? JsonObject ?: return@mapNotNull null
        val id = obj["id"]?.asDisplayString().orEmpty()
        val url = obj["url"]?.asDisplayString().orEmpty()
        if (id.isEmpty() && url.isEmpty()) return@mapNotNull null
        MessageMedia(
            id = id.ifEmpty { url },
            kind = obj["kind"]?.asDisplayString()?.takeIf { it.isNotEmpty() },
            url = url.ifEmpty { "/api/media/$id" },
            mimeType = obj["mimeType"]?.asDisplayString()?.takeIf { it.isNotEmpty() },
            name = obj["name"]?.asDisplayString()?.takeIf { it.isNotEmpty() },
            alt = obj["alt"]?.asDisplayString()?.takeIf { it.isNotEmpty() },
            size = obj["size"]?.jsonPrimitive?.longOrNull,
        )
    }
}

@Composable
private fun SubBotStreamItemRow(
    store: PebbleStore,
    item: SubBotStreamItem,
    collabInk: androidx.compose.ui.graphics.Color,
    isStepExpanded: Boolean,
    isCopied: Boolean,
    onToggleSteps: () -> Unit,
    onCopyAssistant: (String) -> Unit,
    onPreviewMedia: (MessageMedia) -> Unit,
) {
    val p = LocalPalette.current
    when (item) {
        is SubBotStreamItem.UserMsg -> {
            val userImages = item.media.filter { it.isImage }
            val userFiles = item.media.filterNot { it.isImage }
            val hasText = item.text.trim().isNotEmpty()
            val showBox = hasText || userFiles.isNotEmpty()
            val who = store.t(if (item.delegated) "subBotRoleDelegated" else "subBotYou")
            val ts = formatShortTime(item.createdAt)
            Column(
                modifier = Modifier.fillMaxWidth(),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                if (userImages.isNotEmpty()) {
                    UserImageThumbStrip(
                        store = store,
                        images = userImages,
                        alignEnd = false,
                        onPreviewMedia = onPreviewMedia,
                    )
                }
                if (showBox) {
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(RoundedCornerShape(12.dp))
                            .background(p.s1)
                            .padding(12.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.SpaceBetween,
                        ) {
                            Row(
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                            ) {
                                Text(
                                    text = who,
                                    color = p.text2,
                                    fontSize = PebbleFont.caption,
                                    fontWeight = FontWeight.SemiBold,
                                )
                                if (!item.delegated) {
                                    val isRead = item.botReadAt.isNotBlank()
                                    val readLabelKey = when {
                                        isRead -> "queueSteerRead"
                                        item.steered -> "queueSteerUnread"
                                        else -> "msgBotUnread"
                                    }
                                    Row(
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(3.dp),
                                    ) {
                                        if (isRead) {
                                            Icon(
                                                painter = painterResource(PebbleIcons.Check),
                                                contentDescription = null,
                                                tint = p.mute,
                                                modifier = Modifier.size(12.dp),
                                            )
                                        }
                                        Text(
                                            text = store.t(readLabelKey),
                                            color = p.mute,
                                            fontSize = PebbleFont.caption,
                                        )
                                    }
                                }
                            }
                            if (ts.isNotEmpty()) {
                                Text(text = ts, color = p.mute, fontSize = PebbleFont.caption)
                            }
                        }
                        if (hasText) {
                            SelectionContainer {
                                if (userImages.isNotEmpty()) {
                                    UserMessageInlineText(
                                        store = store,
                                        text = item.text,
                                        images = userImages,
                                        linkColor = collabInk,
                                        onPreviewMedia = onPreviewMedia,
                                    )
                                } else {
                                    Text(
                                        text = item.text,
                                        color = p.text,
                                        fontSize = PebbleFont.body,
                                    )
                                }
                            }
                        }
                        if (userFiles.isNotEmpty()) {
                            MediaGrid(
                                store = store,
                                media = userFiles,
                                hideImages = true,
                                onPreviewMedia = onPreviewMedia,
                            )
                        }
                    }
                } else {
                    Text(
                        text = if (ts.isEmpty()) who else "$who · $ts",
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                    )
                }
            }
        }

        is SubBotStreamItem.StepsGroup -> {
            val uniqTools = item.tools.distinct()
            val summary = if (uniqTools.isNotEmpty()) {
                store.t(
                    "subBotToolsSummary",
                    mapOf("n" to item.tools.size, "preview" to uniqTools.take(3).joinToString(", ")),
                )
            } else {
                store.t("subBotStepsSummary", mapOf("n" to item.entries.size))
            }
            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                TextButton(
                    onClick = onToggleSteps,
                    contentPadding = PaddingValues(horizontal = 6.dp, vertical = 4.dp),
                ) {
                    Icon(
                        painter = painterResource(if (isStepExpanded) PebbleIcons.ExpandMore else PebbleIcons.ChevronRight),
                        contentDescription = null,
                        tint = p.mute,
                        modifier = Modifier.size(14.dp),
                    )
                    Spacer(Modifier.size(4.dp))
                    Text(
                        text = summary,
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.Medium,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                if (isStepExpanded) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .height(IntrinsicSize.Min)
                            .padding(start = 6.dp),
                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        Box(
                            modifier = Modifier
                                .width(2.dp)
                                .fillMaxHeight()
                                .background(p.s2),
                        )
                        Column(
                            modifier = Modifier.weight(1f),
                            verticalArrangement = Arrangement.spacedBy(4.dp),
                        ) {
                            item.entries.forEach { entry ->
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    Text(
                                        text = entry.text,
                                        color = p.text2,
                                        fontSize = PebbleFont.caption,
                                        modifier = Modifier.weight(1f),
                                    )
                                    val ts = formatClockTime(entry.createdAt)
                                    if (ts.isNotEmpty()) {
                                        Text(
                                            text = ts,
                                            color = p.mute,
                                            fontFamily = MonoFont,
                                            fontSize = PebbleFont.caption,
                                        )
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }

        is SubBotStreamItem.AssistantMsg -> {
            Column(
                modifier = Modifier.fillMaxWidth(),
                horizontalAlignment = Alignment.Start,
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                if (item.text.isNotEmpty()) {
                    androidx.compose.runtime.CompositionLocalProvider(
                        ai.pebble.android.ui.chat.LocalMarkdownMessageContext provides ai.pebble.android.ui.chat.MarkdownMessageContext(
                            role = "assistant",
                        ),
                    ) {
                        MarkdownText(text = item.text)
                    }
                }
                if (item.media.isNotEmpty()) {
                    MediaGrid(
                        store = store,
                        media = item.media,
                        onPreviewMedia = onPreviewMedia,
                    )
                }
                val ts = formatShortTime(item.createdAt)
                if (ts.isNotEmpty() || item.text.isNotEmpty()) {
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        if (ts.isNotEmpty()) {
                            Text(text = ts, color = p.mute, fontSize = PebbleFont.caption)
                        }
                        if (item.text.isNotEmpty()) {
                            TextButton(
                                onClick = { onCopyAssistant(item.text) },
                                contentPadding = PaddingValues(horizontal = 8.dp, vertical = 4.dp),
                            ) {
                                Text(
                                    text = store.t(if (isCopied) "copied" else "copy"),
                                    color = p.mute,
                                    fontSize = PebbleFont.caption,
                                )
                            }
                        }
                    }
                }
            }
        }

        is SubBotStreamItem.ErrorItem -> {
            StatusTextBanner(item.text)
        }
    }
}

private fun computeSubBotStamps(items: List<SubBotStreamItem>): List<String?> {
    if (items.isEmpty()) return emptyList()
    val out = ArrayList<String?>(items.size)
    var prevInst: java.time.Instant? = null
    for (idx in items.indices) {
        val curIso = items[idx].createdAt
        val curInst = if (curIso != null) parseIsoInstant(curIso) else null
        if (curIso == null || curInst == null) {
            out.add(null)
            continue
        }
        val show = idx == 0 || prevInst == null || (curInst.epochSecond - prevInst.epochSecond) > 300L
        prevInst = curInst
        out.add(if (show) formatStamp(curIso).takeIf { it.isNotEmpty() } else null)
    }
    return out
}

private fun buildSubBotStream(
    store: PebbleStore,
    task: BotTask?,
    events: List<BotTaskEvent>,
    omitTrailingSteps: Boolean = false,
): List<SubBotStreamItem> {
    if (task == null) return emptyList()
    val items = mutableListOf<SubBotStreamItem>()
    val pending = mutableListOf<SubBotStepEntry>()
    var hasAssistantMsg = false

    fun flushSteps() {
        if (pending.isEmpty()) return
        val tools = pending.mapNotNull { it.toolName }
        items.add(
            SubBotStreamItem.StepsGroup(
                id = "steps_${pending.first().seq}",
                tools = tools,
                entries = pending.toList(),
                createdAt = pending.first().createdAt,
            ),
        )
        pending.clear()
    }

    val promptTrim = task.prompt.trim()
    val firstMsg = events.firstOrNull { it.eventType == "message" }
    val firstIsDup = firstMsg != null &&
        eventField(firstMsg.payload, "role") == "user" &&
        eventField(firstMsg.payload, "text")?.trim() == promptTrim

    if (promptTrim.isNotEmpty() && !firstIsDup) {
        items.add(
            SubBotStreamItem.UserMsg(
                id = "prompt_${task.id}",
                text = promptTrim,
                media = emptyList(),
                createdAt = task.createdAt,
                delegated = true,
            ),
        )
    }

    for (ev in events) {
        if (ev.eventType == "chunk" || ev.eventType == "placement") continue
        if (ev.eventType == "message") {
            flushSteps()
            val role = eventField(ev.payload, "role") ?: "assistant"
            val txt = eventField(ev.payload, "text")?.trim().orEmpty()
            val media = parseEventMedia(ev.payload)
            if (txt.isEmpty() && media.isEmpty()) continue
            if (role == "user") {
                val isSteered = eventField(ev.payload, "intent") == "steer"
                val botReadAt = eventField(ev.payload, "botReadAt")?.trim().orEmpty()
                items.add(
                    SubBotStreamItem.UserMsg(
                        id = "msg_${ev.seq}",
                        text = txt,
                        media = media,
                        createdAt = ev.createdAt,
                        delegated = false,
                        steered = isSteered,
                        botReadAt = botReadAt,
                    ),
                )
            } else {
                hasAssistantMsg = true
                items.add(SubBotStreamItem.AssistantMsg("msg_${ev.seq}", txt, media, ev.createdAt))
            }
            continue
        }
        if (ev.eventType == "error") {
            flushSteps()
            val errMsg = eventField(ev.payload, "error") ?: store.t("opFailed")
            items.add(SubBotStreamItem.ErrorItem("err_${ev.seq}", errMsg, ev.createdAt))
            continue
        }
        val (text, toolName) = when (ev.eventType) {
            "status" -> {
                val st = eventField(ev.payload, "status").orEmpty()
                "${store.t("taskEvent_status")}: ${taskStatusText(st, store)}" to null
            }
            "tool_use" -> {
                val tool = eventField(ev.payload, "tool") ?: "tool"
                "${store.t("taskEvent_tool_use")}: $tool" to tool
            }
            "approval" -> {
                val tool = eventField(ev.payload, "toolName") ?: eventField(ev.payload, "title") ?: store.t("approvalTitle")
                "${store.t("taskEvent_approval")}: $tool" to null
            }
            "question" -> {
                val title = eventField(ev.payload, "title") ?: store.t("questionTitle")
                "${store.t("taskEvent_question")}: $title" to null
            }
            "takeover" -> {
                val target = eventField(ev.payload, "target") ?: "local"
                "${store.t("taskEvent_takeover")}: $target" to null
            }
            else -> ev.eventType to null
        }
        pending.add(SubBotStepEntry(ev.seq, toolName, text, ev.createdAt))
    }

    if (!omitTrailingSteps) {
        flushSteps()
    }

    if (!hasAssistantMsg) {
        val out = task.output?.trim().orEmpty()
        if (out.isNotEmpty()) {
            items.add(SubBotStreamItem.AssistantMsg("out_${task.id}", out, emptyList(), task.finishedAt ?: task.startedAt))
        }
    }

    return items
}
