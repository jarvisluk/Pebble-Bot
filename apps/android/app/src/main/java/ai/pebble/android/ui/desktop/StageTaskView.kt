package ai.pebble.android.ui.desktop
import androidx.activity.compose.rememberLauncherForActivityResult; import androidx.activity.result.PickVisualMediaRequest; import androidx.activity.result.contract.ActivityResultContracts; import androidx.compose.animation.AnimatedVisibility; import androidx.compose.animation.fadeIn; import androidx.compose.animation.fadeOut; import androidx.compose.animation.scaleIn; import androidx.compose.animation.scaleOut; import androidx.compose.foundation.ExperimentalFoundationApi; import androidx.compose.foundation.background; import androidx.compose.foundation.border; import androidx.compose.foundation.horizontalScroll; import androidx.compose.foundation.layout.Arrangement; import androidx.compose.foundation.layout.Box; import androidx.compose.ui.draganddrop.mimeTypes; import androidx.compose.ui.draganddrop.toAndroidDragEvent; import androidx.compose.foundation.draganddrop.dragAndDropTarget; import androidx.compose.foundation.text.input.TextFieldState; import androidx.compose.foundation.text.input.setTextAndPlaceCursorAtEnd; import androidx.compose.foundation.layout.Column; import androidx.compose.foundation.layout.ExperimentalLayoutApi; import androidx.compose.foundation.layout.FlowRow; import androidx.compose.foundation.layout.IntrinsicSize; import androidx.compose.foundation.layout.PaddingValues; import androidx.compose.foundation.layout.Row; import androidx.compose.foundation.layout.Spacer; import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxHeight; import androidx.compose.foundation.layout.fillMaxSize; import androidx.compose.foundation.layout.fillMaxWidth; import androidx.compose.foundation.layout.height; import androidx.compose.foundation.layout.heightIn; import androidx.compose.foundation.layout.ime; import androidx.compose.foundation.layout.imePadding; import androidx.compose.foundation.layout.padding; import androidx.compose.foundation.layout.size; import androidx.compose.foundation.layout.width; import androidx.compose.foundation.layout.widthIn; import androidx.compose.foundation.lazy.LazyColumn; import androidx.compose.foundation.lazy.LazyListState; import androidx.compose.foundation.rememberScrollState; import androidx.compose.foundation.selection.toggleable; import androidx.compose.foundation.shape.CircleShape; import androidx.compose.foundation.shape.RoundedCornerShape; import androidx.compose.foundation.text.selection.SelectionContainer; import androidx.compose.foundation.verticalScroll; import androidx.compose.material3.AlertDialog; import androidx.compose.material3.Button; import androidx.compose.material3.ButtonDefaults; import androidx.compose.material3.Checkbox; import androidx.compose.material3.CircularProgressIndicator; import androidx.compose.material3.ExperimentalMaterial3Api; import androidx.compose.material3.FilledTonalIconButton; import androidx.compose.material3.HorizontalDivider; import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton; import androidx.compose.material3.IconButtonDefaults; import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton; import androidx.compose.material3.Text; import androidx.compose.material3.TextButton; import androidx.compose.material3.rememberModalBottomSheetState; import androidx.compose.runtime.Composable; import androidx.compose.runtime.CompositionLocalProvider; import androidx.compose.runtime.Immutable; import androidx.compose.runtime.LaunchedEffect; import androidx.compose.runtime.derivedStateOf; import androidx.compose.runtime.getValue; import androidx.compose.runtime.mutableIntStateOf; import androidx.compose.runtime.mutableStateListOf; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.remember; import androidx.compose.runtime.rememberCoroutineScope; import androidx.compose.runtime.rememberUpdatedState; import androidx.compose.runtime.setValue; import androidx.compose.ui.Alignment; import androidx.compose.ui.Modifier; import androidx.compose.ui.draw.clip; import androidx.compose.ui.graphics.Color; import androidx.compose.ui.graphics.graphicsLayer; import androidx.compose.ui.platform.LocalContext; import androidx.compose.ui.res.painterResource; import androidx.compose.ui.semantics.Role; import androidx.compose.ui.text.font.FontWeight; import androidx.compose.ui.text.style.TextOverflow; import androidx.compose.ui.unit.dp; import ai.pebble.android.data.BotStatus; import androidx.compose.runtime.snapshotFlow; import ai.pebble.android.data.BotTask; import ai.pebble.android.data.BotTaskEvent; import ai.pebble.android.data.chatDraftSyncToken; import ai.pebble.android.data.getChatDraft; import ai.pebble.android.data.getChatDraftAttachments
import ai.pebble.android.data.setChatDraft; import ai.pebble.android.data.setChatDraftAttachments; import ai.pebble.android.data.taskDraftKey; import ai.pebble.android.data.HubException; import ai.pebble.android.data.MentionCandidate; import ai.pebble.android.data.MessageMedia; import ai.pebble.android.data.PebbleStore; import ai.pebble.android.data.PendingAttachment; import ai.pebble.android.data.PermissionClampInfo; import ai.pebble.android.data.SessionRecord; import ai.pebble.android.data.SlashCommandItem; import ai.pebble.android.data.TaskDiffResult; import ai.pebble.android.data.TaskLandResult; import ai.pebble.android.data.asDisplayString; import ai.pebble.android.data.encodeURIComponent; import ai.pebble.android.data.errText; import ai.pebble.android.data.formatClockTime; import ai.pebble.android.data.formatPermissionClampBannerText; import ai.pebble.android.data.formatPermissionClampDetailText; import ai.pebble.android.data.formatShortTime; import ai.pebble.android.data.formatStamp; import ai.pebble.android.data.parseIsoInstant; import ai.pebble.android.data.parsePermissionClampPayload; import ai.pebble.android.data.resolveTaskPermissionClamp; import ai.pebble.android.ui.chat.ApprovalCardView; import ai.pebble.android.ui.chat.ChatComposer; import ai.pebble.android.ui.chat.QueuedTray; import ai.pebble.android.ui.chat.ChatDropOverlay; import ai.pebble.android.ui.chat.LiveTurnCard; import ai.pebble.android.ui.chat.MarkdownText; import ai.pebble.android.ui.chat.MediaGrid; import ai.pebble.android.ui.chat.ImageGalleryDialog; import ai.pebble.android.ui.chat.ImageGalleryItem; import ai.pebble.android.ui.chat.ImageGalleryPresentation; import ai.pebble.android.ui.chat.ImageGallerySourceKind; import ai.pebble.android.ui.chat.LocalMarkdownImagePreviewHandler; import ai.pebble.android.ui.chat.LocalMarkdownMediaStore; import ai.pebble.android.ui.chat.buildStagedImageGallery; import ai.pebble.android.ui.chat.buildTaskImageGallery; import ai.pebble.android.ui.chat.deriveImageFileName; import ai.pebble.android.ui.chat.findGalleryIndexByMedia; import ai.pebble.android.ui.chat.findGalleryIndexByUrl; import ai.pebble.android.ui.chat.galleryItemFromMedia; import ai.pebble.android.ui.chat.QuestionCardView; import ai.pebble.android.ui.chat.SecretRequestCardView; import ai.pebble.android.ui.chat.UserImageThumbStrip; import ai.pebble.android.ui.chat.UserMessageInlineText; import ai.pebble.android.ui.chat.cancelAndCleanupPendingAttachment
import ai.pebble.android.ui.chat.enqueueAttachmentUris; import ai.pebble.android.ui.chat.enqueuePastedTextAttachment; import ai.pebble.android.ui.chat.extractSlashQueryBounded; import ai.pebble.android.ui.chat.findActiveMentionRange; import ai.pebble.android.ui.chat.mergeRevertedTextIntoDraft; import ai.pebble.android.ui.chat.shouldConvertPastedText; import ai.pebble.android.ui.chat.TextAttachmentPreviewSheet; import ai.pebble.android.ui.chat.TextAttachmentPreviewSource; import ai.pebble.android.ui.chat.retryPendingAttachmentUpload; import ai.pebble.android.ui.chat.findActivity; import ai.pebble.android.ui.chat.insertTextAtCursor; import ai.pebble.android.ui.chat.isSubBotRunning; import ai.pebble.android.ui.chat.parentBotColorHex; import ai.pebble.android.ui.chat.rememberChatDropTarget; import ai.pebble.android.ui.chat.removeImageTokenFromDraft; import ai.pebble.android.data.LiveTurnStep; import ai.pebble.android.data.LiveTurn; import ai.pebble.android.ui.chat.CompactRoutingBadge; import ai.pebble.android.ui.chat.formatTaskCurrentAction; import ai.pebble.android.ui.chat.formatTaskProgressAgo; import ai.pebble.android.ui.chat.formatTaskRouting; import ai.pebble.android.ui.chat.subBotAvatarSeed; import ai.pebble.android.ui.chat.subBotComposerPlaceholder; import ai.pebble.android.ui.chat.subBotComposerTargetName; import ai.pebble.android.ui.chat.subBotLabel; import ai.pebble.android.ui.chat.taskDeviceLabel; import ai.pebble.android.ui.chat.taskKindText; import ai.pebble.android.ui.chat.taskStatusColors; import ai.pebble.android.ui.chat.taskStatusText; import ai.pebble.android.ui.theme.BotAvatar; import ai.pebble.android.ui.theme.LocalPalette; import ai.pebble.android.ui.theme.MonoFont; import ai.pebble.android.ui.theme.copyToClipboard; import ai.pebble.android.ui.theme.PebbleFont; import ai.pebble.android.ui.theme.PebbleIcons; import ai.pebble.android.ui.theme.StatusTextBanner; import ai.pebble.android.ui.theme.TagPill; import kotlinx.coroutines.CancellationException; import kotlinx.coroutines.delay
import kotlinx.coroutines.launch; import kotlinx.serialization.json.JsonArray; import kotlinx.serialization.json.JsonElement; import kotlinx.serialization.json.JsonObject; import kotlinx.serialization.json.jsonPrimitive; import kotlinx.serialization.json.longOrNull; import java.util.Locale
import ai.pebble.android.ui.chat.UserMessageDeliveryStatus
import ai.pebble.android.ui.chat.UserStatusVisibilityItem
import ai.pebble.android.ui.chat.computeVisibleUserStatusFlags
import ai.pebble.android.ui.chat.dashedBorder
import ai.pebble.android.ui.chat.copyPendingImageAttachmentToClipboard
import ai.pebble.android.ui.chat.cutPendingImageAttachmentToClipboard
import ai.pebble.android.ui.chat.shouldAcceptChatDrop
import ai.pebble.android.ui.chat.resolveUserMessageStatusGroupKey
@Immutable internal data class SubBotStepEntry(val seq: Long, val toolName: String?, val text: String, val createdAt: String?)
@Immutable internal sealed interface SubBotStreamItem {
    val id: String
    val createdAt: String?
    @Immutable data class UserMsg(override val id: String, val text: String, val media: List<MessageMedia>, override val createdAt: String?, val delegated: Boolean, val steered: Boolean = false, val botReadAt: String = "", val clientMsgId: String? = null, val sendStatus: ai.pebble.android.data.MessageSendStatus? = null, val sendError: String? = null, val appliedMode: String? = null) : SubBotStreamItem
    @Immutable data class AssistantMsg(override val id: String, val text: String, val media: List<MessageMedia>, override val createdAt: String?) : SubBotStreamItem
    @Immutable data class StepsGroup(override val id: String, val tools: List<String>, val entries: List<SubBotStepEntry>, override val createdAt: String?) : SubBotStreamItem
    @Immutable data class ErrorItem(override val id: String, val text: String, override val createdAt: String?) : SubBotStreamItem
}
@OptIn(ExperimentalLayoutApi::class, ExperimentalMaterial3Api::class, ExperimentalFoundationApi::class) @Composable
internal fun StageTaskView(store: PebbleStore, botId: String, taskId: String, inWideStage: Boolean, onOpenDesktop: (String) -> Unit, onOpenRipple: (String) -> Unit = {}, onOpenMediaInStage: ((MessageMedia) -> Unit)? = null, onOpenDeviceSettings: ((String) -> Unit)? = null, modifier: Modifier = Modifier) {
    val p = LocalPalette.current; val scope = rememberCoroutineScope(); val context = LocalContext.current; val botIndex = store.botIndexOf(botId); val bot = store.bots.getOrNull(botIndex); val parentPal = p.bot(botId, botIndex.coerceAtLeast(0), bot?.color); var fallbackTask by remember(botId, taskId) { mutableStateOf<BotTask?>(null) }; val draftKey = taskDraftKey(taskId); val textFieldState = remember(draftKey) { TextFieldState(initialText = store.getChatDraft(draftKey)) }; var sending by remember(botId, taskId) { mutableStateOf(false) }; var cancelling by remember(botId, taskId) { mutableStateOf(false) }; var recoveryBusy by remember(botId, taskId) { mutableStateOf(false) }; var resolvingTakeover by remember(botId, taskId) { mutableStateOf(false) }; var diff by remember(botId, taskId) { mutableStateOf<TaskDiffResult?>(null) }; var diffLoading by remember(botId, taskId) { mutableStateOf(false) }; var diffErr by remember(botId, taskId) { mutableStateOf("") }; var landConflicts by remember(botId, taskId) { mutableStateOf<List<String>>(emptyList()) }; var landConflictBranch by remember(botId, taskId) { mutableStateOf<String?>(null) }; var diffRefreshSeq by remember(botId, taskId) { mutableIntStateOf(0) }; var rollingBack by remember(botId, taskId) { mutableStateOf(false) }; var landing by remember(botId, taskId) { mutableStateOf(false) }; var landMsg by remember(botId, taskId) { mutableStateOf("") }; var patchOpen by remember(botId, taskId) { mutableStateOf(false) }
    var inspectorOpen by remember(botId, taskId) { mutableStateOf(false) }; var showLandConfirm by remember(botId, taskId) { mutableStateOf(false) }; var landRemoveWorktree by remember(botId, taskId) { mutableStateOf(true) }; var showRollbackConfirm by remember(botId, taskId) { mutableStateOf(false) }; var rollbackRemoveWorktree by remember(botId, taskId) { mutableStateOf(false) }; var expandedSteps by remember(botId, taskId) { mutableStateOf<Set<String>>(emptySet()) }; var commands by remember(botId) { mutableStateOf<List<SlashCommandItem>>(emptyList()) }; var mentions by remember(botId, taskId) { mutableStateOf<List<MentionCandidate>>(emptyList()) }; var dismissedForText by remember(botId, taskId) { mutableStateOf<String?>(null) }
    val pendingAttachments = remember(draftKey) { mutableStateListOf<PendingAttachment>().apply { addAll(store.getChatDraftAttachments(draftKey)) } }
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
        val storedAtts = store.getChatDraftAttachments(draftKey)
        if (pendingAttachments.toList() != storedAtts) {
            pendingAttachments.clear()
            pendingAttachments.addAll(storedAtts)
        }
    }
    LaunchedEffect(draftKey, pendingAttachments) {
        snapshotFlow { pendingAttachments.toList() }
            .collect { store.setChatDraftAttachments(draftKey, it) }
    }
    var previewMedia by remember(botId, taskId) { mutableStateOf<MessageMedia?>(null) }; var previewStagedAttachmentId by remember(botId, taskId) { mutableStateOf<String?>(null) }; var copiedId by remember(botId, taskId) { mutableStateOf<String?>(null) }; var openSettingsTrigger by remember(botId, taskId) { mutableIntStateOf(0) }; var err by remember(botId, taskId) { mutableStateOf("") }; val botTasksList = store.tasks[botId]; val task = remember(botTasksList, taskId, fallbackTask) { botTasksList?.firstOrNull { it.id == taskId } ?: fallbackTask }; val resolvedBotId = botId.ifEmpty { task?.botId.orEmpty() }; val avatarSeed = task?.let { subBotAvatarSeed(it) } ?: taskId; val parentIdx = store.botIndexOf(resolvedBotId); val parentCustomColor = store.bots.getOrNull(parentIdx)?.color; val parentColorHex = parentBotColorHex(resolvedBotId, store.bots); val subPal = p.bot(resolvedBotId.ifEmpty { avatarSeed }, parentIdx, parentCustomColor); val running = task?.let { isSubBotRunning(it.status) } ?: false; val displayName = task?.let { subBotLabel(it) } ?: taskId; val composerTargetName = subBotComposerTargetName(task, store.t("stageTaskTab")); val composerPlaceholder = subBotComposerPlaceholder(task) { k, vars -> store.t(k, vars) }
    val virtualBot = remember(task, bot, displayName, running) { val t = task ?: return@remember null; val explicitModel = t.model.orEmpty().trim(); val inheritedModel = explicitModel.ifEmpty { bot?.model.orEmpty() }; val harnessId = t.harness?.takeIf { it.isNotEmpty() } ?: bot?.harness; val permMode = t.permissionMode?.takeIf { it.isNotEmpty() } ?: bot?.permissionMode; val taskSession = SessionRecord(sessionId = t.runtimeSessionId ?: t.id, lastContextTokens = t.lastContextTokens, lastContextWindowTokens = t.lastContextWindowTokens, contextWindowTokens = t.contextWindowTokens ?: t.lastContextWindowTokens); (bot ?: BotStatus(id = resolvedBotId, name = displayName)).copy(id = t.id, name = displayName, harness = harnessId, model = inheritedModel, modelInherited = explicitModel.isEmpty(), permissionMode = permMode, busy = running, session = taskSession, sessionContext = bot?.sessionContext, liveTurn = null) }
    val matchingApproval = remember(store.approvals, taskId) { store.approvals.firstOrNull { it.taskId == taskId } }; val matchingQuestion = remember(store.questions, taskId) { store.questions.firstOrNull { it.taskId == taskId } }; val matchingSecret = remember(store.secrets, taskId) { store.secrets.firstOrNull { it.taskId == taskId } }; val matchingTakeover = remember(store.takeovers, taskId, task?.status, resolvedBotId) { store.takeovers.firstOrNull { it.taskId == taskId } ?: if (task?.status == "waiting_takeover") store.takeovers.firstOrNull { it.botId == resolvedBotId } else null }; val hasWorktreeInfo = remember(task?.isolation, task?.checkpointRef, task?.worktreePath) { taskHasWorktreeInfo(task) }; val canLand = remember(task?.status, task?.isolation, task?.worktreePath) { taskCanLand(task) }; val canRollback = remember(task?.status, task?.isolation, task?.worktreePath, task?.checkpointRef, diff?.checkpointRef) { taskCanRollback(task, diff) }; val liveTool = if (running) store.taskTools[taskId].orEmpty() else ""; val liveToolSeq = store.taskToolSeq[taskId] ?: 0; val liveStream = store.taskStreamText[taskId].orEmpty().ifEmpty { if (running) task.liveText.orEmpty() else "" }; val events = store.taskEvents[taskId].orEmpty(); val clampInfo = remember(task, events) { resolveTaskPermissionClamp(task, events) }; val outboxEntries = store.taskOutbox[taskId].orEmpty(); val liveStartedAt = remember(task?.startedAt, task?.status) { parseIsoInstant(task?.startedAt)?.toEpochMilli() ?: System.currentTimeMillis() }; val streamItems = remember(task, events, outboxEntries, running) { buildSubBotStream(store, task, events, outboxEntries = outboxEntries, omitTrailingSteps = running) }; var wasRunning by remember(botId, taskId) { mutableStateOf(running) }
    LaunchedEffect(running, streamItems) { if (wasRunning && !running) { val liveKey = "task_live_$taskId"; if (store.expandedReplyKeys.remove(liveKey) == true) { streamItems.lastOrNull { it is SubBotStreamItem.StepsGroup }?.let { grp -> expandedSteps = expandedSteps + grp.id } } }; wasRunning = running }
    val listState = remember(taskId) { LazyListState(firstVisibleItemIndex = (store.taskEvents[taskId]?.size ?: 0).coerceAtLeast(0)) }; val density = androidx.compose.ui.platform.LocalDensity.current; var composerHeightPx by remember(taskId) { androidx.compose.runtime.mutableIntStateOf(0) }
    val showScrollBottom by remember(listState) { derivedStateOf { if (!listState.canScrollForward) return@derivedStateOf false; val layout = listState.layoutInfo; val total = layout.totalItemsCount; if (total <= 0) return@derivedStateOf false; val lastVis = layout.visibleItemsInfo.lastOrNull() ?: return@derivedStateOf false; lastVis.index < total - 2 || (lastVis.offset + lastVis.size) - layout.viewportEndOffset > 220 } }
    val stampsByIndex = remember(streamItems, store.langRevision) { computeSubBotStamps(streamItems) }
    suspend fun scrollToBottom(animated: Boolean) { val lastIdx = listState.layoutInfo.totalItemsCount - 1; if (lastIdx >= 0) { if (animated) listState.animateScrollToItem(lastIdx) else listState.scrollToItem(lastIdx) } }
    suspend fun refreshEventsIncremental() { val lastSeq = store.taskFetchedSeq[taskId] ?: 0L; runCatching { store.fetchTaskEvents(taskId, afterSeq = lastSeq) } }
    suspend fun refreshCurrentTask(): BotTask? { if (taskId.isBlank()) return null; return try { store.api.call<BotTask>("/api/tasks/${encodeURIComponent(taskId)}").also { fallbackTask = it; store.upsertBotTask(it) } } catch (e: CancellationException) { throw e } catch (_: Throwable) { task } }
    suspend fun loadDiff() { val targetTaskId = taskId; if (targetTaskId.isBlank()) return; diffLoading = true; try { val fetched = store.fetchTaskDiff(targetTaskId); if (taskId != targetTaskId) return; diff = fetched; diffErr = ""; landConflicts = emptyList(); landConflictBranch = null } catch (e: CancellationException) { throw e } catch (e: Throwable) { if (taskId != targetTaskId) return; diffErr = errText(e, store.t("opFailed")) } finally { if (taskId == targetTaskId) diffLoading = false } }
    LaunchedEffect(botId, taskId) { if (taskId.isBlank()) return@LaunchedEffect; diff = null; diffErr = ""; landMsg = ""; landConflicts = emptyList(); landConflictBranch = null; patchOpen = false; err = ""; val loadedTask = task ?: refreshCurrentTask(); runCatching { store.fetchTaskEvents(taskId) }; val cmdBotId = resolvedBotId.ifEmpty { loadedTask?.botId.orEmpty() }; if (cmdBotId.isNotEmpty()) { commands = runCatching { store.fetchCommands(cmdBotId) }.getOrDefault(emptyList()) } }
    LaunchedEffect(taskId, task?.status) { if (taskId.isBlank()) return@LaunchedEffect; if (store.taskEvents[taskId] != null) { refreshEventsIncremental() } }
    LaunchedEffect(taskId, hasWorktreeInfo, running, task?.status, task?.baseRef, task?.checkpointRef, task?.worktreePath, diffRefreshSeq) { if (taskId.isBlank()) return@LaunchedEffect; if (!hasWorktreeInfo) { diff = null; patchOpen = false; return@LaunchedEffect }; if (!running) { loadDiff() } }
    LaunchedEffect(streamItems.size, liveStream.length, events.size, liveToolSeq, liveTool) { val layout = listState.layoutInfo; val total = layout.totalItemsCount; val lastVisIdx = layout.visibleItemsInfo.lastOrNull()?.index ?: 0; val nearBottom = total == 0 || !listState.canScrollForward || lastVisIdx >= total - 2; if (!listState.isScrollInProgress && nearBottom) { scrollToBottom(animated = total > 0 && lastVisIdx > 0) } }
    val taskImeBottomPx = WindowInsets.ime.getBottom(density)
    var prevTaskImeBottomPx by remember(taskId) { mutableIntStateOf(taskImeBottomPx) }
    LaunchedEffect(taskId, taskImeBottomPx) {
        val prev = prevTaskImeBottomPx
        prevTaskImeBottomPx = taskImeBottomPx
        if (prev != taskImeBottomPx && !listState.isScrollInProgress && !showScrollBottom) {
            scrollToBottom(animated = false)
        }
    }
    val photoPicker = rememberLauncherForActivityResult(ActivityResultContracts.PickMultipleVisualMedia(5)) { uris -> enqueueAttachmentUris(scope = scope, context = context, store = store, botId = resolvedBotId, uris = uris, forceImage = true, pendingAttachments = pendingAttachments, textFieldState = textFieldState) }; val filePicker = rememberLauncherForActivityResult(ActivityResultContracts.OpenMultipleDocuments()) { uris -> enqueueAttachmentUris(scope = scope, context = context, store = store, botId = resolvedBotId, uris = uris, forceImage = false, pendingAttachments = pendingAttachments, textFieldState = textFieldState) }
    val slashQuery by remember(textFieldState) {
        derivedStateOf { extractSlashQueryBounded(textFieldState.text, dismissedForText) }
    }
    val filteredCommands = remember(slashQuery, commands) { ai.pebble.android.ui.chat.filterSlashCommands(commands, slashQuery) }
    val activeMentionRange by remember(textFieldState) {
        derivedStateOf {
            val text = textFieldState.text
            if (slashQuery != null) null
            else if (dismissedForText != null && dismissedForText?.length == text.length && text.contentEquals(dismissedForText)) null
            else findActiveMentionRange(text)
        }
    }
    val mentionQuery = activeMentionRange?.second
    LaunchedEffect(resolvedBotId, taskId, mentionQuery) { if (mentionQuery == null || resolvedBotId.isEmpty()) { mentions = emptyList(); return@LaunchedEffect }; delay(120); mentions = runCatching { store.fetchMentions(resolvedBotId, mentionQuery) }.getOrDefault(emptyList()) }
    fun submitFollowUp(mode: String? = null) {
        if (ai.pebble.android.data.hasBlockingAttachmentLoad(pendingAttachments)) return
        val raw = textFieldState.text.toString(); val msg = raw.trim(); val toSend = ai.pebble.android.data.sendableAttachments(pendingAttachments); if ((msg.isEmpty() && toSend.isEmpty()) || taskId.isBlank()) return; val sentIds = toSend.map { it.id }.toSet(); textFieldState.setTextAndPlaceCursorAtEnd(""); dismissedForText = null
        pendingAttachments.removeAll { it.id in sentIds }
        err = ""
        store.submitTaskMessage(botId = resolvedBotId, taskId = taskId, text = msg, attachments = toSend, mode = mode)
        scope.launch { scrollToBottom(animated = true) }
    }
    fun cancelCurrentTask() { if (cancelling || taskId.isBlank()) return; cancelling = true; err = ""; scope.launch { try { val updated = store.cancelTask(taskId); fallbackTask = updated; refreshEventsIncremental() } catch (e: Throwable) { err = errText(e, store.t("taskCancelFailed")) } finally { cancelling = false } } }
    fun openLandConfirm() { landRemoveWorktree = true; showLandConfirm = true }
    fun openRollbackConfirm() { rollbackRemoveWorktree = false; showRollbackConfirm = true }
    fun performLand(removeWorktree: Boolean) { if (landing || taskId.isBlank()) return; landing = true; diffErr = ""; landMsg = ""; landConflicts = emptyList(); landConflictBranch = null; scope.launch { try { val res = store.landTask(taskId, removeWorktree = removeWorktree); landMsg = formatLandSuccessMessage(res, store::t); val refreshed = refreshCurrentTask(); if (res.removedWorktree == true || !taskHasWorktreeInfo(refreshed)) { diff = null; patchOpen = false } else { diffRefreshSeq += 1 } } catch (e: CancellationException) { throw e } catch (e: Throwable) { landMsg = ""; val hubEx = e as? HubException; landConflicts = hubEx?.conflicts.orEmpty(); landConflictBranch = hubEx?.branch; diffErr = errText(e, store.t("taskLandFailed")) } finally { landing = false } } }
    fun performRollback(removeWorktree: Boolean) { if (rollingBack || taskId.isBlank()) return; rollingBack = true; diffErr = ""; landMsg = ""; landConflicts = emptyList(); landConflictBranch = null; scope.launch { try { val res = store.rollbackTask(taskId, removeWorktree = removeWorktree); val refreshed = refreshCurrentTask(); if (res.removedWorktree == true || !taskHasWorktreeInfo(refreshed)) { diff = null; patchOpen = false } else { diffRefreshSeq += 1 } } catch (e: CancellationException) { throw e } catch (e: Throwable) { diffErr = errText(e, store.t("opFailed")) } finally { rollingBack = false } } }
    StageTaskWorktreeDialogs(
        store = store,
        task = task,
        displayName = displayName,
        accentColor = subPal.accent,
        showLandConfirm = showLandConfirm,
        landRemoveWorktree = landRemoveWorktree,
        onLandRemoveWorktreeChange = { landRemoveWorktree = it },
        onDismissLand = { showLandConfirm = false },
        onConfirmLand = { remove -> showLandConfirm = false; performLand(removeWorktree = remove) },
        showRollbackConfirm = showRollbackConfirm,
        rollbackRemoveWorktree = rollbackRemoveWorktree,
        onRollbackRemoveWorktreeChange = { rollbackRemoveWorktree = it },
        onDismissRollback = { showRollbackConfirm = false },
        onConfirmRollback = { remove -> showRollbackConfirm = false; performRollback(removeWorktree = remove) },
    )
    var imageGallery by remember(botId, taskId) { mutableStateOf<ImageGalleryPresentation?>(null) }
    fun buildCurrentTaskGalleryEntries(): List<Triple<String, String, List<MessageMedia>>> =
        streamItems.mapNotNull { entry ->
            when (entry) {
                is SubBotStreamItem.UserMsg -> Triple(entry.id, entry.text, entry.media)
                is SubBotStreamItem.AssistantMsg -> Triple(entry.id, entry.text, entry.media)
                else -> null
            }
        }
    fun openTaskImageGallery(media: MessageMedia) {
        val fallback = store.t("imageAltFallback")
        val gallery = buildTaskImageGallery(buildCurrentTaskGalleryEntries(), fallbackName = fallback)
        val idx = findGalleryIndexByMedia(gallery, media)
        if (idx >= 0) {
            imageGallery = ImageGalleryPresentation(items = gallery, initialIndex = idx, onForwardMessage = null)
        } else {
            imageGallery = ImageGalleryPresentation(
                items = listOf(galleryItemFromMedia(media, fallbackName = fallback)),
                initialIndex = 0,
                onForwardMessage = null,
            )
        }
    }
    fun openTaskMarkdownImage(rawUrl: String, alt: String) {
        val fallback = store.t("imageAltFallback")
        val gallery = buildTaskImageGallery(buildCurrentTaskGalleryEntries(), fallbackName = fallback)
        val idx = findGalleryIndexByUrl(gallery, rawUrl)
        if (idx >= 0) {
            imageGallery = ImageGalleryPresentation(items = gallery, initialIndex = idx, onForwardMessage = null)
        } else {
            val requiresAuth = rawUrl.startsWith("/")
            imageGallery = ImageGalleryPresentation(
                items = listOf(
                    ImageGalleryItem(
                        id = "md:task:$rawUrl",
                        sourceKind = ImageGallerySourceKind.MARKDOWN_INLINE,
                        url = rawUrl,
                        thumbUrl = if (requiresAuth) "$rawUrl${if (rawUrl.contains("?")) "&" else "?"}thumb=480" else null,
                        fileName = deriveImageFileName(rawUrl, null, alt.ifEmpty { fallback }),
                        alt = alt.ifEmpty { null },
                        requiresAuth = requiresAuth,
                        canForward = false,
                    ),
                ),
                initialIndex = 0,
                onForwardMessage = null,
            )
        }
    }
    imageGallery?.let { pres ->
        ImageGalleryDialog(store = store, presentation = pres, onDismiss = { imageGallery = null })
    }
    previewMedia?.let { media ->
        if (media.isImage) {
            LaunchedEffect(media) {
                openTaskImageGallery(media)
                previewMedia = null
            }
        } else {
            TextAttachmentPreviewSheet(
                store = store,
                source = TextAttachmentPreviewSource.Sent(media),
                onDismiss = { previewMedia = null },
            )
        }
    }
    previewStagedAttachmentId?.let { targetId ->
        val att = pendingAttachments.firstOrNull { it.id == targetId }
        if (att != null && (att.isImage || att.media?.isImage == true)) {
            LaunchedEffect(targetId) {
                val gallery = buildStagedImageGallery(pendingAttachments, fallbackName = store.t("imageAltFallback"))
                if (gallery.isNotEmpty()) {
                    val idx = gallery.indexOfFirst { it.id == "staged:$targetId" }.coerceAtLeast(0)
                    imageGallery = ImageGalleryPresentation(items = gallery, initialIndex = idx, onForwardMessage = null)
                }
                previewStagedAttachmentId = null
            }
        } else if (att != null) {
            TextAttachmentPreviewSheet(
                store = store,
                source = TextAttachmentPreviewSource.Staged(att),
                currentDraftLength = textFieldState.text.length,
                onRevertToText = { target, pastedText ->
                    val merged = mergeRevertedTextIntoDraft(textFieldState.text.toString(), pastedText)
                    cancelAndCleanupPendingAttachment(scope, store, resolvedBotId, target)
                    pendingAttachments.removeAll { it.id == target.id }
                    dismissedForText = merged
                    textFieldState.setTextAndPlaceCursorAtEnd(merged)
                },
                onRemoveStaged = { target ->
                    cancelAndCleanupPendingAttachment(scope, store, resolvedBotId, target)
                    pendingAttachments.removeAll { it.id == target.id }
                },
                onDismiss = { previewStagedAttachmentId = null },
            )
        } else {
            previewStagedAttachmentId = null
        }
    }
    val bgColor = p.page; val stampBg = p.card; val diffCount = diff?.files?.size ?: 0
    val isInputBlank by remember(textFieldState) { derivedStateOf { textFieldState.text.isBlank() } }
    val showStop = running && isInputBlank && pendingAttachments.isEmpty()
    val currentOpenTaskMarkdownImage by rememberUpdatedState(::openTaskMarkdownImage)
    val taskMdImageHandler: (String, String) -> Unit = remember(botId, taskId) { { rawUrl, alt -> currentOpenTaskMarkdownImage(rawUrl, alt) } }
    CompositionLocalProvider(LocalMarkdownImagePreviewHandler provides taskMdImageHandler, LocalMarkdownMediaStore provides store) {
    Column(modifier = modifier .fillMaxSize() .background(bgColor)) {
        StageTaskHeader(store = store, task = task, avatarSeed = avatarSeed, parentColorHex = parentColorHex, running = running, displayName = displayName, liveTool = liveTool, hasWorktreeInfo = hasWorktreeInfo, diffCount = diffCount, canLand = canLand, landing = landing, cancelling = cancelling, accentColor = subPal.accent, onAccentColor = subPal.onAccent, onOpenInspector = { inspectorOpen = true }, onOpenRipple = onOpenRipple, onOpenLandConfirm = ::openLandConfirm, onCancelTask = ::cancelCurrentTask); HorizontalDivider(thickness = 0.5.dp, color = p.s2); val showComposer = task != null && task.canAcceptMessages; val floatComposer = showComposer && !inWideStage; var dragTargeted by remember(botId, taskId) { mutableStateOf(false) }; val dropActivity = remember(context) { context.findActivity() }
        val dndTarget = rememberChatDropTarget(key = "$botId:$taskId", activity = dropActivity, onTargetedChange = { dragTargeted = it }, onDropUris = { uris, permissions -> enqueueAttachmentUris(scope = scope, context = context, store = store, botId = resolvedBotId, uris = uris, forceImage = false, pendingAttachments = pendingAttachments, textFieldState = textFieldState, dropPermissions = permissions) }, onDropText = { txt -> if (shouldConvertPastedText(txt, textFieldState.text.length)) { enqueuePastedTextAttachment(scope = scope, store = store, botId = resolvedBotId, text = txt, pendingAttachments = pendingAttachments, onError = { err = it }) } else { insertTextAtCursor(textFieldState, txt) } }, currentDraftKey = draftKey)
        Box(modifier = Modifier.weight(1f).fillMaxWidth().imePadding().dragAndDropTarget(shouldStartDragAndDrop = { event -> showComposer && shouldAcceptChatDrop(event = event, currentDraftKey = draftKey, allowComposerImageTransfer = false) }, target = dndTarget)) {
            Column(modifier = Modifier.fillMaxSize()) {
                Box(modifier = Modifier .weight(1f) .fillMaxWidth(), contentAlignment = Alignment.TopCenter) {
                    val subBotLiveIdx = remember(running, streamItems) { if (running) findSubBotLiveInsertIndex(streamItems) else streamItems.size }
                    val subBotUserStatuses = remember(streamItems, running) { computeSubBotUserMessageStatuses(streamItems, running) }
                    val showSubBotUserStatusFlags = remember(streamItems, subBotUserStatuses, running, subBotLiveIdx, stampsByIndex) {
                        computeVisibleUserStatusFlags(streamItems.size) { idx ->
                            val it = streamItems[idx]
                            val hasSepBefore = stampsByIndex.getOrNull(idx) != null || (running && idx == subBotLiveIdx)
                            if (it !is SubBotStreamItem.UserMsg || it.delegated) {
                                UserStatusVisibilityItem(isUser = false, hasSeparatorBefore = hasSepBefore)
                            } else if (it.sendStatus == ai.pebble.android.data.MessageSendStatus.FAILED) {
                                UserStatusVisibilityItem(isUser = true, alwaysShow = true, hasSeparatorBefore = hasSepBefore)
                            } else {
                                val durableStatus = if (it.sendStatus == null) (subBotUserStatuses[it.id] ?: UserMessageDeliveryStatus.DELIVERED) else null
                                UserStatusVisibilityItem(
                                    isUser = true,
                                    statusKey = resolveUserMessageStatusGroupKey(it.sendStatus, it.appliedMode, durableStatus),
                                    hasSeparatorBefore = hasSepBefore,
                                )
                            }
                        }
                    }
                    val renderSubBotLive: @Composable () -> Unit = { val liveSteps = remember(events, task?.tools, liveToolSeq) { buildLiveTaskSteps(events, task?.tools) }; val activeLastTool = liveTool.ifEmpty { liveSteps.lastOrNull()?.tool.orEmpty() }; LiveTurnCard(store = store, liveTurn = LiveTurn(turnId = "task_$taskId", startedAt = liveStartedAt, steps = liveSteps, toolCount = liveSteps.size, lastTool = activeLastTool.ifEmpty { null }, text = liveStream.ifEmpty { null }), inSidebar = false, expandKey = "task_live_$taskId", botId = avatarSeed, avatarColor = parentColorHex, subBot = true) }
                    val bottomPad = if (floatComposer) { with(density) { composerHeightPx.toDp() }.coerceAtLeast(112.dp) + 8.dp } else { 20.dp }
                    LazyColumn(state = listState, modifier = Modifier .widthIn(max = 760.dp) .fillMaxSize(), contentPadding = PaddingValues(start = 16.dp, end = 16.dp, top = 16.dp, bottom = bottomPad), verticalArrangement = Arrangement.spacedBy(16.dp)) {
                    if (landConflicts.isNotEmpty()) { item(key = "land_conflicts", contentType = "land_conflicts") { WorktreeLandConflictBanner(store = store, errorText = diffErr, conflicts = landConflicts, branch = landConflictBranch ?: diff?.branch ?: task?.effectiveWorktreeBranch) } } else if (diffErr.isNotEmpty()) { item(key = "diff_err", contentType = "status_banner") { StatusTextBanner(diffErr) } }
                    if (landMsg.isNotEmpty()) { item(key = "land_msg", contentType = "status_banner") { StatusTextBanner(text = landMsg, error = false) } }
                    if (clampInfo != null) {
                        item(key = "perm_clamp_banner", contentType = "perm_clamp_banner") {
                            Column(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .clip(RoundedCornerShape(14.dp))
                                    .background(p.busy.copy(alpha = if (p.dark) 0.14f else 0.10f))
                                    .border(0.75.dp, p.busy.copy(alpha = 0.45f), RoundedCornerShape(14.dp))
                                    .padding(12.dp),
                                verticalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                Row(
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    Icon(
                                        painter = painterResource(PebbleIcons.Warning),
                                        contentDescription = null,
                                        tint = p.busyInk,
                                        modifier = Modifier.size(16.dp),
                                    )
                                    Text(
                                        text = formatPermissionClampBannerText(clampInfo, store::t),
                                        color = p.busyInk,
                                        fontSize = PebbleFont.secondary,
                                        fontWeight = FontWeight.Medium,
                                        modifier = Modifier.weight(1f),
                                    )
                                }
                                if (clampInfo.reason != "parent_task_ceiling" && onOpenDeviceSettings != null) {
                                    OutlinedButton(
                                        onClick = { onOpenDeviceSettings(clampInfo.deviceId?.takeIf { it.isNotBlank() } ?: task?.deviceId.orEmpty()) },
                                        modifier = Modifier.heightIn(min = 48.dp),
                                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                                    ) {
                                        Text(
                                            text = store.t("taskPermClampedOpenDevice"),
                                            color = p.text,
                                            fontSize = PebbleFont.caption,
                                            fontWeight = FontWeight.SemiBold,
                                        )
                                    }
                                }
                            }
                        }
                    }
                    items(
                        count = streamItems.size,
                        key = { idx ->
                            val it = streamItems[idx]
                            if (it is SubBotStreamItem.UserMsg && !it.clientMsgId.isNullOrBlank()) it.clientMsgId else it.id
                        },
                        contentType = { idx ->
                            when (streamItems[idx]) {
                                is SubBotStreamItem.UserMsg -> "user"
                                is SubBotStreamItem.StepsGroup -> "steps"
                                is SubBotStreamItem.AssistantMsg -> "assistant"
                                is SubBotStreamItem.ErrorItem -> "error"
                            }
                        },
                    ) { idx -> val item = streamItems[idx]
                        Column(modifier = Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(16.dp)) {
                            if (running && idx == subBotLiveIdx) { renderSubBotLive() }; val stamp = stampsByIndex.getOrNull(idx)
                            if (stamp != null) { Box(modifier = Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) { TagPill(text = stamp, bg = stampBg, fg = p.mute) } }
                            SubBotStreamItemRow(
                                store = store,
                                item = item,
                                collabInk = subPal.collabInk,
                                userStatus = if (item is SubBotStreamItem.UserMsg) subBotUserStatuses[item.id] else null,
                                showUserStatus = if (item is SubBotStreamItem.UserMsg) showSubBotUserStatusFlags[idx] else true,
                                isStepExpanded = item.id in expandedSteps,
                                isCopied = copiedId == item.id,
                                onToggleSteps = { expandedSteps = if (item.id in expandedSteps) expandedSteps - item.id else expandedSteps + item.id },
                                onCopyAssistant = { text -> copyToClipboard(context, text); copiedId = item.id; scope.launch { delay(1200); if (copiedId == item.id) copiedId = null } },
                                onPreviewMedia = { previewMedia = it },
                                onOpenMediaInStage = onOpenMediaInStage,
                                onRetryFailed = { cid -> store.retryFailedTaskMessage(taskId, cid) },
                                onDeleteFailed = { cid -> store.deleteFailedTaskMessage(taskId, cid) },
                            )
                        }
                    }
                    if (running && subBotLiveIdx >= streamItems.size) { item(key = "subbot_live_tail") { renderSubBotLive() } }
                    if (matchingApproval != null) { item(key = "subbot_approval_${matchingApproval.id}") { ApprovalCardView(store = store, approval = matchingApproval, pal = parentPal) } }
                    if (matchingQuestion != null) { item(key = "subbot_question_${matchingQuestion.id}") { QuestionCardView(store = store, question = matchingQuestion, pal = parentPal) } }
                    if (matchingSecret != null) { item(key = "subbot_secret_${matchingSecret.id}") { SecretRequestCardView(store = store, request = matchingSecret, showTaskOrigin = false) } }
                    if (matchingTakeover != null) {
                        item(key = "subbot_takeover_${matchingTakeover.id}") {
                        val reasonText = matchingTakeover.reason.orEmpty().trim(); val targetText = StageStateOps.resolveTakeoverTarget(matchingTakeover, task)
                        val deviceName = StageStateOps.resolveTakeoverDeviceName(
                            takeover = matchingTakeover,
                            task = task,
                            desktopTargets = store.desktopTargets,
                            nodes = store.nodes,
                            selfDeviceName = store.effectiveSelfDeviceName,
                        )
                        val cardShape = RoundedCornerShape(16.dp)
                        Column(modifier = Modifier .fillMaxWidth() .clip(cardShape) .background(p.card) .border(0.5.dp, p.s2, cardShape) .padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                            Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) { Text(text = store.t("takeoverWaitingBadge"), color = p.busyInk, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold, modifier = Modifier .clip(CircleShape) .background(p.busy.copy(alpha = 0.16f)) .padding(horizontal = 8.dp, vertical = 3.dp)); if (deviceName.isNotEmpty()) { Text(text = deviceName, color = p.mute, fontSize = PebbleFont.caption, maxLines = 1, overflow = TextOverflow.Ellipsis) }; Spacer(modifier = Modifier.weight(1f)); Icon(painter = painterResource(PebbleIcons.PanTool), contentDescription = null, tint = p.busyInk, modifier = Modifier.size(16.dp)) }
                            Text(text = reasonText.ifEmpty { store.t("taskWaitingTakeoverTitle") }, color = p.text, fontSize = PebbleFont.body)
                            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                                Button(
                                    onClick = { onOpenDesktop(targetText) },
                                    colors = ButtonDefaults.buttonColors(containerColor = p.busy, contentColor = p.onBusy),
                                ) { Text(store.t("taskOpenTakeover"), fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold) }
                                OutlinedButton(
                                    onClick = { if (!resolvingTakeover) { resolvingTakeover = true; scope.launch { runCatching { store.resolveTakeover(matchingTakeover.id) }; resolvingTakeover = false } } },
                                    enabled = !resolvingTakeover,
                                ) { Text(store.t("resumeShort"), color = p.text, fontSize = PebbleFont.secondary) }
                                TextButton(
                                    onClick = { if (!resolvingTakeover) { resolvingTakeover = true; scope.launch { runCatching { store.cancelTakeover(matchingTakeover.id) }; resolvingTakeover = false } } },
                                    enabled = !resolvingTakeover,
                                    modifier = Modifier.heightIn(min = 48.dp),
                                ) { Text(store.t("cancel"), color = p.text2, fontSize = PebbleFont.secondary) }
                            }
                        }
                        }
                    }
                    if (task?.isStalled == true) {
                        item(key = "subbot_stalled_banner") {
                            val silentStr = remember(task.lastProgressAt, task.startedAt, task.createdAt) {
                                val inst = parseIsoInstant(task.lastProgressAt ?: task.startedAt ?: task.createdAt)
                                if (inst != null) {
                                    val mins = ((System.currentTimeMillis() - inst.toEpochMilli()) / 60000L).coerceAtLeast(1L)
                                    if (mins >= 60L) "${mins / 60L}h ${mins % 60L}m" else "${mins}m"
                                } else {
                                    "10m"
                                }
                            }
                            Column(
                                modifier = Modifier.fillMaxWidth().clip(RoundedCornerShape(14.dp)).background(p.busy.copy(alpha = if (p.dark) 0.14f else 0.10f)).border(0.75.dp, p.busy.copy(alpha = 0.45f), RoundedCornerShape(14.dp)).padding(12.dp),
                                verticalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                Text(text = store.t("taskStatus_stalled"), color = p.busyInk, fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                                Text(text = store.t("taskStalledBanner", mapOf("time" to silentStr)), color = p.text, fontSize = PebbleFont.secondary)
                                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                                    OutlinedButton(onClick = { if (!recoveryBusy) { recoveryBusy = true; err = ""; scope.launch { runCatching { store.keepWaitingTask(task.id) }.onSuccess { fallbackTask = it }.onFailure { err = errText(it, store.t("opFailed")) }; recoveryBusy = false } } }, enabled = !recoveryBusy) { Text(store.t("taskActionKeepWaiting"), color = p.text, fontSize = PebbleFont.caption) }
                                    OutlinedButton(onClick = { cancelCurrentTask() }, enabled = !recoveryBusy && !cancelling) { Text(store.t("taskActionStop"), color = p.danger, fontSize = PebbleFont.caption) }
                                    Button(onClick = { if (!recoveryBusy) { recoveryBusy = true; err = ""; scope.launch { runCatching { store.redispatchTask(task.id) }.onSuccess { fallbackTask = it }.onFailure { err = errText(it, store.t("opFailed")) }; recoveryBusy = false } } }, enabled = !recoveryBusy, colors = ButtonDefaults.buttonColors(containerColor = subPal.accent, contentColor = subPal.onAccent)) { Text(store.t("taskActionRedispatch"), fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold) }
                                }
                            }
                        }
                    }
                    val tVars: (String, Map<String, Any>) -> String = { k, vars -> if (vars.isEmpty()) store.t(k) else store.t(k, vars) }
                    if (task?.status == "waiting_confirm") {
                        item(key = "subbot_recovery_confirm") {
                            Column(
                                modifier = Modifier.fillMaxWidth().clip(RoundedCornerShape(14.dp)).background(p.busy.copy(alpha = if (p.dark) 0.14f else 0.10f)).border(0.75.dp, p.busy.copy(alpha = 0.45f), RoundedCornerShape(14.dp)).padding(12.dp),
                                verticalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                Text(text = store.t("cardTaskRecoveryConfirmTitle"), color = p.busyInk, fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                                Text(text = store.t("taskRecoveryConfirmBanner"), color = p.text, fontSize = PebbleFont.secondary)
                                ai.pebble.android.data.formatTaskStatusReason(task.statusReason, task.recoverySummary, tVars).takeIf { it.isNotBlank() }?.let { sum ->
                                    Text(text = "${store.t("taskRecoverySummaryLabel")}: $sum", color = p.text2, fontSize = PebbleFont.caption, modifier = Modifier.fillMaxWidth().clip(RoundedCornerShape(8.dp)).background(p.s1).padding(horizontal = 10.dp, vertical = 6.dp))
                                }
                                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                                    OutlinedButton(onClick = { cancelCurrentTask() }, enabled = !recoveryBusy && !cancelling) { Text(store.t("taskActionStop"), color = p.danger, fontSize = PebbleFont.caption) }
                                    Button(onClick = { if (!recoveryBusy) { recoveryBusy = true; err = ""; scope.launch { runCatching { store.resumeInterruptedTask(task.id) }.onSuccess { fallbackTask = it }.onFailure { err = errText(it, store.t("opFailed")) }; recoveryBusy = false } } }, enabled = !recoveryBusy, colors = ButtonDefaults.buttonColors(containerColor = subPal.accent, contentColor = subPal.onAccent)) { Text(store.t("taskActionResume"), fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold) }
                                }
                            }
                        }
                    }
                    if (task?.status == "paused_offline" || (task?.recoveryState == "device_offline" && task.status == "failed")) {
                        item(key = "subbot_recovery_offline") {
                            Column(
                                modifier = Modifier.fillMaxWidth().clip(RoundedCornerShape(14.dp)).background(p.busy.copy(alpha = if (p.dark) 0.14f else 0.10f)).border(0.75.dp, p.busy.copy(alpha = 0.45f), RoundedCornerShape(14.dp)).padding(12.dp),
                                verticalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                Text(text = store.t("cardTaskRecoveryOfflineTitle"), color = p.busyInk, fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                                Text(text = store.t("taskRecoveryOfflineBanner"), color = p.text, fontSize = PebbleFont.secondary)
                                ai.pebble.android.data.formatTaskStatusReason(task.statusReason, task.recoverySummary, tVars).takeIf { it.isNotBlank() }?.let { sum ->
                                    Text(text = "${store.t("taskRecoverySummaryLabel")}: $sum", color = p.text2, fontSize = PebbleFont.caption, modifier = Modifier.fillMaxWidth().clip(RoundedCornerShape(8.dp)).background(p.s1).padding(horizontal = 10.dp, vertical = 6.dp))
                                }
                                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                                    if (task.status == "paused_offline") {
                                        OutlinedButton(onClick = { if (!recoveryBusy) { recoveryBusy = true; err = ""; scope.launch { runCatching { store.resumeInterruptedTask(task.id) }.onSuccess { fallbackTask = it }.onFailure { err = errText(it, store.t("opFailed")) }; recoveryBusy = false } } }, enabled = !recoveryBusy) { Text(store.t("taskActionResume"), fontSize = PebbleFont.caption) }
                                    }
                                    Button(onClick = { if (!recoveryBusy) { recoveryBusy = true; err = ""; scope.launch { runCatching { store.redispatchTask(task.id) }.onSuccess { fallbackTask = it }.onFailure { err = errText(it, store.t("opFailed")) }; recoveryBusy = false } } }, enabled = !recoveryBusy, colors = ButtonDefaults.buttonColors(containerColor = subPal.accent, contentColor = subPal.onAccent)) { Text(store.t("taskActionRedispatch"), fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold) }
                                }
                            }
                        }
                    }
                    if (task?.status == "paused_quota") { item(key = "subbot_paused_quota") { val quotaMsg = ai.pebble.android.data.formatTaskStatusReason(task.statusReason, task.error, tVars); Column(modifier = Modifier .fillMaxWidth() .clip(RoundedCornerShape(14.dp)) .background(p.pink) .padding(12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) { Text(text = quotaMsg.ifEmpty { store.t("subBotQuotaPausedHint") }, color = p.pinkInk, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium); Button(onClick = { openSettingsTrigger += 1 }, colors = ButtonDefaults.buttonColors(containerColor = subPal.accent, contentColor = subPal.onAccent), contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp)) { Text(store.t("subBotSwitchModelBtn"), fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold) } } } } else if (task?.status != "paused_offline" && task?.recoveryState != "device_offline") { val errStr = ai.pebble.android.data.formatTaskStatusReason(task?.statusReason, task?.error, tVars); if (errStr.isNotEmpty() && streamItems.none { it is SubBotStreamItem.ErrorItem && (it.text == errStr || it.text == task?.error) }) { item(key = "subbot_task_error") { StatusTextBanner(errStr) } } }
                    if (task != null) {
                        val taskWakeups = store.pendingWakeupsFor("task", task.id)
                        item(key = "subbot_queued_tray") {
                        val rawTaskQueued = task.queuedItems.orEmpty()
                        val filteredTaskQueued = remember(rawTaskQueued, events) {
                            ai.pebble.android.data.filterUnpersistedTaskQueuedItems(rawTaskQueued, events)
                        }
                        val effectiveTaskQueuedCount = if (rawTaskQueued.isNotEmpty()) filteredTaskQueued.size else (task.queued ?: 0)
                        LaunchedEffect(task.id, store.isConnected) {
                            if (store.isConnected && task.id.isNotBlank()) {
                                runCatching { store.loadWakeups("task", task.id) }
                            }
                        }
                        QueuedTray(
                            store = store,
                            items = filteredTaskQueued,
                            queuedCount = effectiveTaskQueuedCount,
                            queueHeld = task.queueHeld == true,
                            running = running,
                            supportsSteer = task.supportsSteer == true,
                            pal = subPal,
                            inSidebar = inWideStage,
                            subBotStyle = true,
                            wakeups = taskWakeups,
                            onFireWakeupNow = { id -> store.fireWakeupNow(id, "task", task.id) },
                            onCancelWakeup = { id -> store.cancelWakeup(id, "task", task.id) },
                            onResume = { val updated = store.resumeTaskQueue(task.id); fallbackTask = updated; refreshEventsIncremental() },
                            onSteerItem = { itemId ->
                                val updated = store.steerTaskQueueItem(task.id, itemId)
                                fallbackTask = updated
                                refreshEventsIncremental()
                                val stayedQueuedFront = updated.appliedMode?.trim()?.lowercase() == "queued_front" ||
                                    updated.queuedItems.orEmpty().any { it.id == itemId && it.mode == "queued_front" }
                                if (stayedQueuedFront) "queued_front" else updated.appliedMode
                            },
                            onEditItem = { itemId, text -> val updated = store.updateTaskQueueItem(task.id, itemId, text); fallbackTask = updated },
                            onDeleteItem = { itemId -> val updated = store.deleteTaskQueueItem(task.id, itemId); fallbackTask = updated },
                            onError = { err = it },
                        )
                        }
                    }
                    }
                val floatJumpBottom = if (floatComposer) { with(density) { composerHeightPx.toDp() }.coerceAtLeast(112.dp) + 6.dp } else { 12.dp }
                androidx.compose.animation.AnimatedVisibility(visible = showScrollBottom, enter = fadeIn() + scaleIn(initialScale = 0.85f), exit = fadeOut() + scaleOut(targetScale = 0.85f), modifier = Modifier .align(Alignment.BottomEnd) .padding(end = 16.dp, bottom = floatJumpBottom)) { FilledTonalIconButton(onClick = { scope.launch { scrollToBottom(animated = true) } }, shape = CircleShape, colors = IconButtonDefaults.filledTonalIconButtonColors(containerColor = p.card, contentColor = p.text2)) { Icon(painter = painterResource(PebbleIcons.ArrowDownward), contentDescription = store.t("jumpToLatest"), modifier = Modifier.size(18.dp)) } }
            }
            if (showComposer && inWideStage && task != null) {
                Box(modifier = Modifier .fillMaxWidth() .background(bgColor), contentAlignment = Alignment.BottomCenter) {
                    ChatComposer(
                        store = store,
                        botId = task.id,
                        bot = virtualBot,
                        botName = composerTargetName,
                        pal = subPal,
                        compact = false,
                        inDesktopSidebar = true,
                        topDock = if (err.isNotEmpty()) { { StatusTextBanner(err) } } else { null },
                        textFieldState = textFieldState,
                        sending = sending,
                        showStop = showStop,
                        slashQuery = slashQuery,
                        filteredCommands = filteredCommands,
                        activeMentionRange = activeMentionRange,
                        mentions = mentions,
                        pendingAttachments = pendingAttachments,
                        onUpdateInput = { next -> dismissedForText = next; textFieldState.setTextAndPlaceCursorAtEnd(next) },
                        onDismissAutocomplete = { dismissedForText = textFieldState.text.toString() },
                        onRemoveAttachment = { id -> val target = pendingAttachments.firstOrNull { it.id == id }; cancelAndCleanupPendingAttachment(scope, store, resolvedBotId, target); if (target?.isImage == true) { val imgIdx = pendingAttachments.filter { it.isImage }.indexOfFirst { it.id == id } + 1; if (imgIdx > 0) { val updated = removeImageTokenFromDraft(textFieldState.text.toString(), imgIdx); textFieldState.setTextAndPlaceCursorAtEnd(updated) } }; pendingAttachments.removeAll { it.id == id } },
                        onRetryAttachment = { id -> retryPendingAttachmentUpload(scope, store, resolvedBotId, id, pendingAttachments) },
                        onCopyImageAttachment = { att ->
                            scope.launch {
                                val ok = copyPendingImageAttachmentToClipboard(context, store, att)
                                store.showToast(store.t(if (ok) "imgPreviewCopied" else "imgPreviewCopyFailed"))
                            }
                        },
                        onCutImageAttachment = { att ->
                            scope.launch {
                                val ok = cutPendingImageAttachmentToClipboard(
                                    context = context,
                                    store = store,
                                    att = att,
                                    onRemove = { id ->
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
                                )
                                store.showToast(store.t(if (ok) "composerImageCut" else "composerImageCutFailed"))
                            }
                        },
                        draftKey = draftKey,
                        uploadBotId = resolvedBotId,
                        onPickPhotos = { photoPicker.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageOnly)) },
                        onPickFiles = { filePicker.launch(arrayOf("*/*")) },
                        onAttachImages = { uris -> enqueueAttachmentUris(scope = scope, context = context, store = store, botId = resolvedBotId, uris = uris, forceImage = true, pendingAttachments = pendingAttachments, textFieldState = textFieldState) },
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
                        onResumeQueue = { val updated = store.resumeTaskQueue(taskId); fallbackTask = updated; refreshEventsIncremental() },
                        onSteerQueueItem = { itemId -> val updated = store.steerTaskQueueItem(taskId, itemId); fallbackTask = updated; refreshEventsIncremental() },
                        onEditQueueItem = { itemId, text -> val updated = store.updateTaskQueueItem(taskId, itemId, text); fallbackTask = updated },
                        onDeleteQueueItem = { itemId -> val updated = store.deleteTaskQueueItem(taskId, itemId); fallbackTask = updated },
                        onCustomUpdateRuntime = { patch -> val updated = store.updateTask(taskId, patch); fallbackTask = updated },
                        onPasteUris = { uris -> enqueueAttachmentUris(scope = scope, context = context, store = store, botId = resolvedBotId, uris = uris, forceImage = false, pendingAttachments = pendingAttachments, textFieldState = textFieldState) },
                        onPasteLongText = { pasted -> enqueuePastedTextAttachment(scope = scope, store = store, botId = resolvedBotId, text = pasted, pendingAttachments = pendingAttachments, onError = { err = it }) },
                        onPreviewAttachment = { att -> previewStagedAttachmentId = att.id },
                        showContextRing = true,
                        wakeupTargetKind = "task",
                        wakeupTargetId = task.id,
                        contextBotId = resolvedBotId,
                        onCompactNow = { val updated = store.sendToTask(taskId, "/compact", emptyList(), null); fallbackTask = updated; refreshEventsIncremental() },
                        allowRotate = false,
                    )
                }
            }
            if (!showComposer && err.isNotEmpty()) { Box(modifier = Modifier .fillMaxWidth() .background(bgColor) .padding(horizontal = 16.dp, vertical = 8.dp), contentAlignment = Alignment.Center) { Box(modifier = Modifier.widthIn(max = 760.dp).fillMaxWidth()) { StatusTextBanner(err) } } }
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
                    topDock = if (err.isNotEmpty()) { { StatusTextBanner(err) } } else { null },
                    textFieldState = textFieldState,
                    sending = sending,
                    showStop = showStop,
                    slashQuery = slashQuery,
                    filteredCommands = filteredCommands,
                    activeMentionRange = activeMentionRange,
                    mentions = mentions,
                    pendingAttachments = pendingAttachments,
                    onUpdateInput = { next -> dismissedForText = next; textFieldState.setTextAndPlaceCursorAtEnd(next) },
                    onDismissAutocomplete = { dismissedForText = textFieldState.text.toString() },
                    onRemoveAttachment = { id -> val target = pendingAttachments.firstOrNull { it.id == id }; cancelAndCleanupPendingAttachment(scope, store, resolvedBotId, target); if (target?.isImage == true) { val imgIdx = pendingAttachments.filter { it.isImage }.indexOfFirst { it.id == id } + 1; if (imgIdx > 0) { val updated = removeImageTokenFromDraft(textFieldState.text.toString(), imgIdx); textFieldState.setTextAndPlaceCursorAtEnd(updated) } }; pendingAttachments.removeAll { it.id == id } },
                    onRetryAttachment = { id -> retryPendingAttachmentUpload(scope, store, resolvedBotId, id, pendingAttachments) },
                    onCopyImageAttachment = { att ->
                        scope.launch {
                            val ok = copyPendingImageAttachmentToClipboard(context, store, att)
                            store.showToast(store.t(if (ok) "imgPreviewCopied" else "imgPreviewCopyFailed"))
                        }
                    },
                    onCutImageAttachment = { att ->
                        scope.launch {
                            val ok = cutPendingImageAttachmentToClipboard(
                                context = context,
                                store = store,
                                att = att,
                                onRemove = { id ->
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
                            )
                            store.showToast(store.t(if (ok) "composerImageCut" else "composerImageCutFailed"))
                        }
                    },
                    draftKey = draftKey,
                    uploadBotId = resolvedBotId,
                    onPickPhotos = { photoPicker.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageOnly)) },
                    onPickFiles = { filePicker.launch(arrayOf("*/*")) },
                    onAttachImages = { uris -> enqueueAttachmentUris(scope = scope, context = context, store = store, botId = resolvedBotId, uris = uris, forceImage = true, pendingAttachments = pendingAttachments, textFieldState = textFieldState) },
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
                    onResumeQueue = { val updated = store.resumeTaskQueue(taskId); fallbackTask = updated; refreshEventsIncremental() },
                    onSteerQueueItem = { itemId -> val updated = store.steerTaskQueueItem(taskId, itemId); fallbackTask = updated; refreshEventsIncremental() },
                    onEditQueueItem = { itemId, text -> val updated = store.updateTaskQueueItem(taskId, itemId, text); fallbackTask = updated },
                    onDeleteQueueItem = { itemId -> val updated = store.deleteTaskQueueItem(taskId, itemId); fallbackTask = updated },
                    onCustomUpdateRuntime = { patch -> val updated = store.updateTask(taskId, patch); fallbackTask = updated },
                    onPasteUris = { uris -> enqueueAttachmentUris(scope = scope, context = context, store = store, botId = resolvedBotId, uris = uris, forceImage = false, pendingAttachments = pendingAttachments, textFieldState = textFieldState) },
                    onPasteLongText = { pasted -> enqueuePastedTextAttachment(scope = scope, store = store, botId = resolvedBotId, text = pasted, pendingAttachments = pendingAttachments, onError = { err = it }) },
                    onPreviewAttachment = { att -> previewStagedAttachmentId = att.id },
                    showContextRing = true,
                    onHeightPxChanged = { h -> if (h > 0 && h != composerHeightPx) { composerHeightPx = h } },
                    wakeupTargetKind = "task",
                    wakeupTargetId = task.id,
                    contextBotId = resolvedBotId,
                    onCompactNow = { val updated = store.sendToTask(taskId, "/compact", emptyList(), null); fallbackTask = updated; refreshEventsIncremental() },
                    allowRotate = false,
                )
            }
            ChatDropOverlay(visible = dragTargeted, hint = store.t("dropFilesHint"), accent = parentPal.accent)
        }
    }
    }
    if (inspectorOpen && task != null) { StageTaskInspectorSheet(store = store, task = task, clampInfo = clampInfo, avatarSeed = avatarSeed, parentColorHex = parentColorHex, running = running, displayName = displayName, accentColor = subPal.accent, onAccentColor = subPal.onAccent, hasWorktreeInfo = hasWorktreeInfo, diff = diff, diffLoading = diffLoading, diffErr = diffErr, landConflicts = landConflicts, landConflictBranch = landConflictBranch, landMsg = landMsg, patchOpen = patchOpen, onTogglePatch = { patchOpen = !patchOpen }, canLand = canLand, landing = landing, canRollback = canRollback, rollingBack = rollingBack, onRefreshDiff = { scope.launch { loadDiff() } }, onOpenLandConfirm = ::openLandConfirm, onOpenRollbackConfirm = ::openRollbackConfirm, onDismiss = { inspectorOpen = false }) }
}
@OptIn(ExperimentalLayoutApi::class) @Composable
private fun StageTaskHeader(store: PebbleStore, task: BotTask?, avatarSeed: String, parentColorHex: String?, running: Boolean, displayName: String, liveTool: String, hasWorktreeInfo: Boolean, diffCount: Int, canLand: Boolean, landing: Boolean, cancelling: Boolean, accentColor: Color, onAccentColor: Color, onOpenInspector: () -> Unit, onOpenRipple: (String) -> Unit, onOpenLandConfirm: () -> Unit, onCancelTask: () -> Unit) {
    val p = LocalPalette.current
    Column(modifier = Modifier .fillMaxWidth() .padding(horizontal = 16.dp, vertical = 10.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            BotAvatar(id = avatarSeed, size = 28.dp, color = parentColorHex, busy = running && task?.isStalled != true, subBot = true)
            Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) { Text(text = displayName, color = p.text, fontSize = PebbleFont.cardTitle, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis); if (task != null) { val (fg, bg) = taskStatusColors(task.status, p, stalled = task.isStalled, pendingSummary = task.isPendingSummary); TagPill(text = taskStatusText(task.status, store, stalled = task.isStalled, pendingSummary = task.isPendingSummary, waitingDeps = task.isWaitingOnDeps), bg = bg, fg = fg); if (task.recoveryState == "auto_resumed") { TagPill(text = store.t("taskResumedAfterRestart"), bg = p.s1, fg = p.text2) } } }
                if (task != null) { val routing = formatTaskRouting(task.placement, task.deviceId, store.nodes, store::t); val dev = taskDeviceLabel(task.deviceId, store.nodes); val curAction = formatTaskCurrentAction(liveTool.ifEmpty { task.currentAction }, store); val progressAgo = if (task.status == "running") formatTaskProgressAgo(task.lastProgressAt ?: task.startedAt ?: task.createdAt, store) else ""; val subtitle = if (task.status == "running") { listOfNotNull(curAction.takeIf { it.isNotEmpty() }?.let { store.t("taskRunningTool", mapOf("tool" to it)) }, progressAgo.ifEmpty { null }, task.model?.takeIf { it.isNotEmpty() } ?: task.harness?.takeIf { it.isNotEmpty() }, routing?.summary?.takeIf { it != routing.badgeText } ?: if (routing == null) dev else null).joinToString(" · ") } else { listOfNotNull(task.role?.takeIf { it.isNotEmpty() } ?: taskKindText(task.kind, store), task.model?.takeIf { it.isNotEmpty() } ?: task.harness?.takeIf { it.isNotEmpty() }, routing?.summary?.takeIf { it != routing.badgeText } ?: if (routing == null) dev else null).joinToString(" · ") }; if (routing != null || subtitle.isNotEmpty()) { Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) { if (routing != null) { CompactRoutingBadge(routing) }; if (subtitle.isNotEmpty()) { Text(text = subtitle, color = if (liveTool.isNotEmpty()) p.busyInk else p.mute, fontSize = PebbleFont.caption, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f, fill = false)) } } } }
            }
            if (task != null) {
                IconButton(onClick = onOpenInspector) { Icon(painter = painterResource(PebbleIcons.Tune), contentDescription = store.t("subBotDetailsBtn"), tint = p.text2, modifier = Modifier.size(18.dp)) }
            }
        }
        if (task != null) {
            FlowRow(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                task.rippleId?.takeIf { it.isNotEmpty() }?.let { rid -> OutlinedButton(onClick = { onOpenRipple(rid) }, contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp)) { Text(store.t("subBotOpenRipple"), color = p.text, fontSize = PebbleFont.caption) } }
                if (hasWorktreeInfo) { OutlinedButton(onClick = onOpenInspector, contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp)) { Text(text = if (diffCount > 0) { store.t("subBotChangesCount", mapOf("n" to diffCount)) } else { store.t("subBotChangesBtn") }, color = p.text, fontSize = PebbleFont.caption) } }
                if (canLand) { Button(onClick = onOpenLandConfirm, enabled = !landing, colors = ButtonDefaults.buttonColors(containerColor = accentColor, contentColor = onAccentColor), contentPadding = PaddingValues(horizontal = 14.dp, vertical = 6.dp)) { Text(store.t("taskLandBtn"), fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold) } }
                if (task.isActive && task.status != "waiting") { OutlinedButton(onClick = onCancelTask, enabled = !cancelling, contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp)) { Text(store.t("taskCancelBtn"), color = p.danger, fontSize = PebbleFont.caption) } }
            }
        }
    }
}
@Composable private fun StageTaskWorktreeDialogs(store: PebbleStore, task: BotTask?, displayName: String, accentColor: Color, showLandConfirm: Boolean, landRemoveWorktree: Boolean, onLandRemoveWorktreeChange: (Boolean) -> Unit, onDismissLand: () -> Unit, onConfirmLand: (Boolean) -> Unit, showRollbackConfirm: Boolean, rollbackRemoveWorktree: Boolean, onRollbackRemoveWorktreeChange: (Boolean) -> Unit, onDismissRollback: () -> Unit, onConfirmRollback: (Boolean) -> Unit) {
    val p = LocalPalette.current
    if (showLandConfirm) {
        AlertDialog(
            onDismissRequest = onDismissLand,
            containerColor = p.card,
            titleContentColor = p.text,
            textContentColor = p.text2,
            title = { Text(text = store.t("taskLandConfirmTitle", mapOf("title" to displayName)), fontSize = PebbleFont.title, fontWeight = FontWeight.Bold) },
            text = { Column(verticalArrangement = Arrangement.spacedBy(10.dp)) { Text(store.t("taskLandConfirmDesc"), fontSize = PebbleFont.body); DialogCheckboxRow(checked = landRemoveWorktree, label = store.t("taskLandRemoveWorktree"), onCheckedChange = onLandRemoveWorktreeChange) } },
            confirmButton = { TextButton(onClick = { onConfirmLand(landRemoveWorktree) }, colors = ButtonDefaults.textButtonColors(contentColor = accentColor)) { Text(store.t("taskLandBtn"), fontWeight = FontWeight.SemiBold) } },
            dismissButton = { TextButton(onClick = onDismissLand) { Text(store.t("cancel"), color = p.text2) } },
        )
    }
    if (showRollbackConfirm) {
        val hasRemovableWorktree = task?.isolation == "worktree" && !task.worktreePath.isNullOrBlank()
        AlertDialog(
            onDismissRequest = onDismissRollback,
            containerColor = p.card,
            titleContentColor = p.text,
            textContentColor = p.text2,
            title = { Text(text = store.t("taskRollbackConfirmTitle", mapOf("title" to displayName)), fontSize = PebbleFont.title, fontWeight = FontWeight.Bold) },
            text = { Column(verticalArrangement = Arrangement.spacedBy(10.dp)) { Text(store.t("taskRollbackConfirmDesc"), fontSize = PebbleFont.body); if (hasRemovableWorktree) { DialogCheckboxRow(checked = rollbackRemoveWorktree, label = store.t("taskRollbackRemoveWorktree"), onCheckedChange = onRollbackRemoveWorktreeChange) } } },
            confirmButton = { TextButton(onClick = { onConfirmRollback(hasRemovableWorktree && rollbackRemoveWorktree) }, colors = ButtonDefaults.textButtonColors(contentColor = p.danger)) { Text(store.t("taskRollbackBtn"), fontWeight = FontWeight.SemiBold) } },
            dismissButton = { TextButton(onClick = onDismissRollback) { Text(store.t("cancel"), color = p.text2) } },
        )
    }
}
@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class) @Composable
private fun StageTaskInspectorSheet(store: PebbleStore, task: BotTask, clampInfo: PermissionClampInfo? = null, avatarSeed: String, parentColorHex: String?, running: Boolean, displayName: String, accentColor: Color, onAccentColor: Color, hasWorktreeInfo: Boolean, diff: TaskDiffResult?, diffLoading: Boolean, diffErr: String, landConflicts: List<String>, landConflictBranch: String?, landMsg: String, patchOpen: Boolean, onTogglePatch: () -> Unit, canLand: Boolean, landing: Boolean, canRollback: Boolean, rollingBack: Boolean, onRefreshDiff: () -> Unit, onOpenLandConfirm: () -> Unit, onOpenRollbackConfirm: () -> Unit, onDismiss: () -> Unit) {
    val p = LocalPalette.current; val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    ModalBottomSheet(onDismissRequest = onDismiss, sheetState = sheetState, containerColor = p.page) {
        val dev = taskDeviceLabel(task.deviceId, store.nodes) ?: store.effectiveSelfDeviceName; val files = diff?.files.orEmpty(); val patch = diff?.patch.orEmpty()
        Column(modifier = Modifier .fillMaxWidth() .verticalScroll(rememberScrollState()) .padding(horizontal = 20.dp, vertical = 8.dp), verticalArrangement = Arrangement.spacedBy(14.dp)) {
            Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) { BotAvatar(id = avatarSeed, size = 28.dp, color = parentColorHex, busy = running, subBot = true); Column(modifier = Modifier.weight(1f)) { Text(displayName, color = p.text, fontSize = PebbleFont.cardTitle, fontWeight = FontWeight.SemiBold); Text(store.t("subBotDetailsTitle"), color = p.mute, fontSize = PebbleFont.caption) }; TextButton(onClick = onDismiss) { Text(store.t("close"), color = p.text2) } }
            if (landConflicts.isNotEmpty()) { WorktreeLandConflictBanner(store = store, errorText = diffErr, conflicts = landConflicts, branch = landConflictBranch ?: diff?.branch ?: task.effectiveWorktreeBranch) } else if (diffErr.isNotEmpty()) { StatusTextBanner(diffErr) }; if (landMsg.isNotEmpty()) { StatusTextBanner(text = landMsg, error = false) }
            if (hasWorktreeInfo) {
                Column(modifier = Modifier .fillMaxWidth() .clip(RoundedCornerShape(16.dp)) .background(p.card) .padding(14.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(store.t("taskDiffTitle"), color = p.mute, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold)
                    if (diff?.truncated == true) { Row(modifier = Modifier .fillMaxWidth() .clip(RoundedCornerShape(10.dp)) .background(p.s1) .padding(horizontal = 10.dp, vertical = 8.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) { Icon(painter = painterResource(PebbleIcons.Warning), contentDescription = null, tint = p.busy, modifier = Modifier.size(16.dp)); Text(text = store.t("taskDiffTruncated"), color = p.text, fontSize = PebbleFont.caption, fontWeight = FontWeight.Medium) } }
                    if (diffLoading && diff == null) { CircularProgressIndicator(strokeWidth = 2.dp, modifier = Modifier.size(18.dp)) } else if (files.isEmpty() && patch.isEmpty()) { Text(store.t("taskDiffEmpty"), color = p.text2, fontSize = PebbleFont.secondary) } else {
                        files.forEach { f -> val statusCode = f.status?.ifEmpty { "M" } ?: "M"
                            val statusColor = when (statusCode.firstOrNull()?.uppercaseChar()) {
                                'A' -> p.sageInk; 'D' -> p.danger
                                'R' -> p.lilacInk
                                else -> p.text2
                            }
                            Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) { Text(text = statusCode, color = statusColor, fontFamily = MonoFont, fontSize = PebbleFont.caption, fontWeight = FontWeight.Bold); Text(text = f.path, color = p.text, fontFamily = MonoFont, fontSize = PebbleFont.caption, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f)); if (f.binary == true) { Text(text = "BIN", color = p.mute, fontFamily = MonoFont, fontSize = PebbleFont.caption) } else if ((f.additions ?: 0) > 0 || (f.deletions ?: 0) > 0) { Row(horizontalArrangement = Arrangement.spacedBy(4.dp)) { if ((f.additions ?: 0) > 0) { Text(text = "+${f.additions}", color = p.sageInk, fontFamily = MonoFont, fontSize = PebbleFont.caption) }; if ((f.deletions ?: 0) > 0) { Text(text = "-${f.deletions}", color = p.danger, fontFamily = MonoFont, fontSize = PebbleFont.caption) } } } }
                        }
                        if (patch.isNotEmpty()) { TextButton(onClick = onTogglePatch) { Text(store.t(if (patchOpen) "taskDiffHidePatch" else "taskDiffShowPatch"), color = accentColor, fontSize = PebbleFont.caption) }; if (patchOpen) { SelectionContainer { Box(modifier = Modifier .fillMaxWidth() .heightIn(max = 320.dp) .clip(RoundedCornerShape(10.dp)) .background(p.s1) .verticalScroll(rememberScrollState()) .horizontalScroll(rememberScrollState()) .padding(10.dp)) { Text(patch, color = p.text, fontFamily = MonoFont, fontSize = PebbleFont.caption) } } } }
                    }
                    FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) { OutlinedButton(onClick = onRefreshDiff, enabled = !diffLoading) { Text(store.t("taskDiffRefresh"), color = p.text, fontSize = PebbleFont.caption) }; if (canLand) { Button(onClick = onOpenLandConfirm, enabled = !landing, colors = ButtonDefaults.buttonColors(containerColor = accentColor, contentColor = onAccentColor)) { Text(store.t("taskLandBtn"), fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold) } }; if (canRollback) { OutlinedButton(onClick = onOpenRollbackConfirm, enabled = !rollingBack) { Text(store.t("taskRollbackBtn"), color = p.danger, fontSize = PebbleFont.caption) } } }
                }
            }
            Column(modifier = Modifier .fillMaxWidth() .clip(RoundedCornerShape(16.dp)) .background(p.card) .padding(14.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Text(store.t("subBotDetailsBtn"), color = p.mute, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold); val inspectorRouting = formatTaskRouting(task.placement, task.deviceId, store.nodes, store::t)
                if (inspectorRouting != null) { val routingValue = if (inspectorRouting.isSplit) { "${inspectorRouting.modeLabel} · ${inspectorRouting.summary}" } else { inspectorRouting.summary }; InspectorDetailRow(store.t("taskRoutingLabel"), routingValue); InspectorDetailRow(store.t("taskRoutingAgentHost"), inspectorRouting.agentHostLabel); InspectorDetailRow(store.t("taskRoutingTargetDevice"), inspectorRouting.targetDeviceLabel); if (inspectorRouting.reason.isNotEmpty()) { Text(text = inspectorRouting.reason, color = p.mute, fontSize = PebbleFont.caption) } } else { InspectorDetailRow(store.t("taskDeviceLabel"), dev) }
                task.harness?.takeIf { it.isNotEmpty() }?.let { InspectorDetailRow(store.t("taskHarnessLabel"), it) }
                task.model?.takeIf { it.isNotEmpty() }?.let { InspectorDetailRow(store.t("taskModelLabel"), it) }
                val permRaw = task.permissionMode?.takeIf { it.isNotEmpty() } ?: clampInfo?.effectiveMode?.takeIf { it.isNotEmpty() }
                if (permRaw != null || clampInfo != null) {
                    val permDisplay = if (clampInfo != null) {
                        formatPermissionClampDetailText(clampInfo, store::t)
                    } else {
                        val norm = store.clampPermissionMode(permRaw, task.harness.orEmpty())
                        store.t("permMode_$norm")
                    }
                    InspectorDetailRow(store.t("permMode"), permDisplay)
                }
                task.isolation?.takeIf { it.isNotBlank() }?.let { iso ->
                    val isoText = when (iso) {
                        "worktree" -> store.t("rippleIsolationWorktree")
                        "current" -> store.t("rippleIsolationShared")
                        else -> iso
                    }
                    InspectorDetailRow(store.t("rippleMemberIsolationLabel"), isoText)
                }
                (diff?.branch?.takeIf { it.isNotBlank() } ?: task.effectiveWorktreeBranch)?.let { InspectorDetailRow(store.t("taskWorktreeBranch"), it, mono = true) }
                (diff?.worktreePath?.takeIf { it.isNotBlank() } ?: task.worktreePath?.takeIf { it.isNotBlank() })?.let { InspectorDetailRow(store.t("taskWorktreePath"), it, mono = true) }
                task.workdir?.takeIf { it.isNotEmpty() }?.let { InspectorDetailRow(store.t("taskWorkdirLabel"), it, mono = true) }
                task.delivery?.takeIf { it.isNotEmpty() }?.let { InspectorDetailRow(store.t("taskDeliveryLabel"), it) }
                if ((task.costUsd ?: 0.0) > 0.0) { InspectorDetailRow(store.t("statCost"), ai.pebble.android.data.formatCostUsd(task.costUsd!!)) }
                if ((task.inputTokens ?: 0) > 0 || (task.outputTokens ?: 0) > 0) { InspectorDetailRow("Tokens", "${task.inputTokens ?: 0} / ${task.outputTokens ?: 0}") }
            }
            Spacer(Modifier.height(16.dp))
        }
    }
}
internal fun taskHasWorktreeInfo(task: BotTask?): Boolean {
    val t = task ?: return false; if (t.isolation == "temp_dir") return false
    return (t.isolation == "worktree" && !t.worktreePath.isNullOrBlank()) ||
        !t.checkpointRef.isNullOrBlank()
}
internal fun taskCanLand(task: BotTask?): Boolean { val t = task ?: return false; val ready = t.status == "waiting" || t.status == "completed" || t.status == "paused_quota" || t.status == "paused_offline"; return ready && t.isolation == "worktree" && !t.worktreePath.isNullOrBlank() }
internal fun taskCanRollback(task: BotTask?, diff: TaskDiffResult?): Boolean {
    val t = task ?: return false; if (t.isActive || t.isolation == "temp_dir") return false
    return !diff?.checkpointRef.isNullOrBlank() ||
        !t.checkpointRef.isNullOrBlank() ||
        (t.isolation == "worktree" && !t.worktreePath.isNullOrBlank())
}
internal fun formatLandSuccessMessage(res: TaskLandResult, t: (String, Map<String, Any>) -> String): String { if (res.clean == true) return t("taskLandClean", emptyMap()); val count = res.appliedFiles?.size ?: 0; val targetBranch = res.targetBranch?.trim().orEmpty(); return if (targetBranch.isNotEmpty()) { t("taskLandDoneBranch", mapOf("n" to count, "branch" to targetBranch)) } else { t("taskLandDone", mapOf("n" to count)) } }
internal fun isUnlandedWorktreeError(ex: Throwable): Boolean { if (ex is HubException && ex.code == "worktree_unlanded_changes") return true; return ex.message.orEmpty().lowercase().contains("unlanded") }
@Composable internal fun DialogCheckboxRow(checked: Boolean, label: String, onCheckedChange: (Boolean) -> Unit, modifier: Modifier = Modifier) { val p = LocalPalette.current; Row(modifier = modifier .fillMaxWidth() .toggleable(value = checked, role = Role.Checkbox, onValueChange = onCheckedChange) .padding(vertical = 2.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) { Checkbox(checked = checked, onCheckedChange = null); Text(text = label, color = p.text, fontSize = PebbleFont.secondary) } }
@Composable internal fun WorktreeLandConflictBanner(store: PebbleStore, errorText: String, conflicts: List<String>, branch: String?, modifier: Modifier = Modifier) {
    val p = LocalPalette.current
    Column(modifier = modifier .fillMaxWidth() .clip(RoundedCornerShape(12.dp)) .background(p.pink) .padding(12.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) { Icon(painter = painterResource(PebbleIcons.Warning), contentDescription = null, tint = p.pinkInk, modifier = Modifier.size(16.dp)); Text(text = store.t("taskLandConflictTitle", mapOf("n" to conflicts.size)), color = p.pinkInk, fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold) }
        branch?.trim()?.takeIf { it.isNotEmpty() }?.let { br -> Text(text = "${store.t("taskWorktreeBranch")}: $br", color = p.text2, fontFamily = MonoFont, fontSize = PebbleFont.caption, maxLines = 1, overflow = TextOverflow.Ellipsis) }
        SelectionContainer { Column(modifier = Modifier .fillMaxWidth() .heightIn(max = 160.dp) .verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(2.dp)) { conflicts.forEach { path -> Text(text = path, color = p.text, fontFamily = MonoFont, fontSize = PebbleFont.caption) } } }
        if (errorText.isNotBlank()) { Text(text = errorText, color = p.pinkInk, fontSize = PebbleFont.caption, maxLines = 3, overflow = TextOverflow.Ellipsis) }
    }
}
@Composable private fun InspectorDetailRow(label: String, value: String, mono: Boolean = false) { val p = LocalPalette.current; Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(12.dp), verticalAlignment = Alignment.Top) { Text(text = label, color = p.mute, fontSize = PebbleFont.caption, modifier = Modifier.widthIn(min = 76.dp)); if (mono) { SelectionContainer(modifier = Modifier.weight(1f)) { Text(text = value, color = p.text, fontFamily = MonoFont, fontSize = PebbleFont.caption) } } else { Text(text = value, color = p.text, fontSize = PebbleFont.caption, modifier = Modifier.weight(1f)) } } }
private fun eventField(payload: JsonElement?, key: String): String? = (payload as? JsonObject)?.get(key)?.asDisplayString()?.takeIf { it.isNotEmpty() }
internal fun findSubBotLiveInsertIndex(items: List<SubBotStreamItem>): Int { var idx = items.size; while (idx > 0 && items[idx - 1] is SubBotStreamItem.UserMsg) { var hasEarlierInRun = false; for (i in (idx - 2) downTo 0) { when (items[i]) { is SubBotStreamItem.UserMsg, is SubBotStreamItem.StepsGroup -> { hasEarlierInRun = true; break }; is SubBotStreamItem.AssistantMsg, is SubBotStreamItem.ErrorItem -> break } }; if (hasEarlierInRun) { idx -= 1 } else { break } }; return idx }
internal fun buildLiveTaskSteps(events: List<BotTaskEvent>, fallbackTools: List<String>? = null): List<LiveTurnStep> {
    var boundaryIdx = events.indexOfLast { it.eventType == "message" || it.eventType == "error" }; var endedOnQueuedUser = false
    if (boundaryIdx >= 0 && events[boundaryIdx].eventType == "message" && eventField(events[boundaryIdx].payload, "role") == "user") { for (i in (boundaryIdx - 1) downTo 0) { val ev = events[i]; if (ev.eventType == "tool_use" || (ev.eventType == "message" && eventField(ev.payload, "role") == "user")) { endedOnQueuedUser = true; break }; if (ev.eventType == "error" || (ev.eventType == "message" && eventField(ev.payload, "role") != "user")) { break } } }
    val tail = if (boundaryIdx >= 0) events.subList(boundaryIdx + 1, events.size) else events; val steps = mutableListOf<LiveTurnStep>()
    for (ev in tail) { if (ev.eventType != "tool_use") continue; val tool = eventField(ev.payload, "tool") ?: "tool"; steps.add(LiveTurnStep(seq = ev.seq, kind = "tool", tool = tool, createdAt = parseIsoInstant(ev.createdAt)?.toEpochMilli() ?: 0L)) }
    if (steps.isEmpty() && !endedOnQueuedUser && !fallbackTools.isNullOrEmpty()) { var idx = 1L; for (entry in fallbackTools) { val clean = entry.trim(); if (clean.isEmpty()) continue; val mulIdx = clean.lastIndexOf('\u00d7'); val count = if (mulIdx > 0) clean.substring(mulIdx + 1).toIntOrNull() else null; val name = if (count != null && count > 0) clean.substring(0, mulIdx) else clean; repeat((count ?: 1).coerceAtMost(50)) { steps.add(LiveTurnStep(seq = idx++, kind = "tool", tool = name, createdAt = 0L)) } } }
    return steps
}
private fun parseEventMedia(payload: JsonElement?): List<MessageMedia> { val arr = (payload as? JsonObject)?.get("media") as? JsonArray ?: return emptyList(); return arr.mapNotNull { elem -> val obj = elem as? JsonObject ?: return@mapNotNull null; val id = obj["id"]?.asDisplayString().orEmpty(); val url = obj["url"]?.asDisplayString().orEmpty(); if (id.isEmpty() && url.isEmpty()) return@mapNotNull null; MessageMedia(id = id.ifEmpty { url }, kind = obj["kind"]?.asDisplayString()?.takeIf { it.isNotEmpty() }, url = url.ifEmpty { "/api/media/$id" }, mimeType = obj["mimeType"]?.asDisplayString()?.takeIf { it.isNotEmpty() }, name = obj["name"]?.asDisplayString()?.takeIf { it.isNotEmpty() }, alt = obj["alt"]?.asDisplayString()?.takeIf { it.isNotEmpty() }, size = obj["size"]?.jsonPrimitive?.longOrNull) } }
internal fun computeSubBotUserMessageStatuses(
    items: List<SubBotStreamItem>,
    running: Boolean,
): Map<String, UserMessageDeliveryStatus> {
    if (items.isEmpty()) return emptyMap()
    val out = HashMap<String, UserMessageDeliveryStatus>()
    var seenAssistant = false
    for (i in items.lastIndex downTo 0) {
        when (val it = items[i]) {
            is SubBotStreamItem.AssistantMsg -> seenAssistant = true
            is SubBotStreamItem.UserMsg -> {
                if (it.delegated || it.sendStatus != null) continue
                val hasBotRead = it.botReadAt.isNotBlank()
                out[it.id] = when {
                    seenAssistant -> UserMessageDeliveryStatus.REPLIED
                    running && (!it.steered || hasBotRead) -> UserMessageDeliveryStatus.PROCESSING
                    else -> UserMessageDeliveryStatus.DELIVERED
                }
            }
            else -> Unit
        }
    }
    return out
}
@Composable private fun SubBotStreamItemRow(store: PebbleStore, item: SubBotStreamItem, collabInk: androidx.compose.ui.graphics.Color, userStatus: UserMessageDeliveryStatus? = null, showUserStatus: Boolean = true, isStepExpanded: Boolean, isCopied: Boolean, onToggleSteps: () -> Unit, onCopyAssistant: (String) -> Unit, onPreviewMedia: (MessageMedia) -> Unit, onOpenMediaInStage: ((MessageMedia) -> Unit)? = null, onRetryFailed: ((String) -> Unit)? = null, onDeleteFailed: ((String) -> Unit)? = null) {
    val p = LocalPalette.current
    when (item) {
        is SubBotStreamItem.UserMsg -> {
            val (userImages, userFiles) = remember(item.media) {
                if (item.media.isEmpty()) emptyList<MessageMedia>() to emptyList<MessageMedia>()
                else item.media.partition { it.isImage }
            }
            val hasText = item.text.trim().isNotEmpty(); val showBox = hasText || userFiles.isNotEmpty(); val who = store.t(if (item.delegated) "subBotRoleDelegated" else "subBotYou"); val ts = formatShortTime(item.createdAt)
            val isFailed = item.sendStatus == ai.pebble.android.data.MessageSendStatus.FAILED
            val isSending = item.sendStatus == ai.pebble.android.data.MessageSendStatus.SENDING
            val isQueuedOutbox = item.sendStatus == ai.pebble.android.data.MessageSendStatus.ACCEPTED_QUEUED
            val cid = item.clientMsgId?.takeIf { it.isNotBlank() }
            val renderStatusSlot: @Composable () -> Unit = {
                when (item.sendStatus) {
                    ai.pebble.android.data.MessageSendStatus.SENDING -> {
                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                            CircularProgressIndicator(modifier = Modifier.size(11.dp), strokeWidth = 1.5.dp, color = p.mute)
                            Text(text = store.t("msgSending"), color = p.mute, fontSize = PebbleFont.caption)
                        }
                    }
                    ai.pebble.android.data.MessageSendStatus.FAILED -> {
                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                            Icon(painter = painterResource(PebbleIcons.Warning), contentDescription = null, tint = p.danger, modifier = Modifier.size(14.dp))
                            Text(text = store.t("msgSendFailed"), color = p.danger, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold)
                        }
                    }
                    ai.pebble.android.data.MessageSendStatus.ACCEPTED_QUEUED -> {
                        val queuedKey = if (item.appliedMode == "queued_front") "msgStatusQueuedFront" else "queueItemQueued"
                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                            Box(modifier = Modifier.size(6.dp).background(p.busy, CircleShape))
                            Text(text = store.t(queuedKey), color = p.mute, fontSize = PebbleFont.caption)
                        }
                    }
                    ai.pebble.android.data.MessageSendStatus.ACCEPTED_DURABLE_PENDING -> {
                        Text(text = store.t("msgStatusDelivered"), color = p.mute, fontSize = PebbleFont.caption)
                    }
                    null -> {
                        val resolvedStatus = userStatus ?: UserMessageDeliveryStatus.DELIVERED
                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                            when (resolvedStatus) {
                                UserMessageDeliveryStatus.REPLIED -> {
                                    Icon(painter = painterResource(PebbleIcons.Check), contentDescription = null, tint = p.mute, modifier = Modifier.size(12.dp))
                                    Text(text = store.t("msgStatusReplied"), color = p.mute, fontSize = PebbleFont.caption)
                                }
                                UserMessageDeliveryStatus.PROCESSING -> {
                                    Text(text = store.t("msgStatusProcessing"), color = p.mute, fontSize = PebbleFont.caption)
                                }
                                UserMessageDeliveryStatus.DELIVERED -> {
                                    Text(text = store.t("msgStatusDelivered"), color = p.mute, fontSize = PebbleFont.caption)
                                }
                            }
                        }
                    }
                }
            }
            Column(modifier = Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                if (userImages.isNotEmpty()) { UserImageThumbStrip(store = store, images = userImages, alignEnd = false, onPreviewMedia = onPreviewMedia, modifier = Modifier.graphicsLayer { alpha = if (isSending) 0.78f else 1f }) }
                if (showBox) {
                    Column(
                        modifier = Modifier.fillMaxWidth()
                            .graphicsLayer { alpha = if (isSending) 0.78f else 1f }
                            .clip(RoundedCornerShape(12.dp))
                            .background(if (isQueuedOutbox) p.s1.copy(alpha = 0.65f) else p.s1)
                            .then(if (isQueuedOutbox) Modifier.dashedBorder(color = collabInk.copy(alpha = 0.60f), cornerRadius = 12.dp) else Modifier)
                            .padding(12.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.SpaceBetween) {
                            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                Text(text = who, color = p.text2, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold)
                                if (!item.delegated && (isFailed || showUserStatus)) {
                                    renderStatusSlot()
                                }
                            }
                            if (ts.isNotEmpty()) { Text(text = ts, color = p.mute, fontSize = PebbleFont.caption) }
                        }
                        if (hasText) { SelectionContainer { if (userImages.isNotEmpty()) { UserMessageInlineText(store = store, text = item.text, images = userImages, linkColor = collabInk, onPreviewMedia = onPreviewMedia) } else { Text(text = item.text, color = p.text, fontSize = PebbleFont.body) } } }
                        if (userFiles.isNotEmpty()) { MediaGrid(store = store, media = userFiles, hideImages = true, onPreviewMedia = onPreviewMedia, onOpenMediaInStage = onOpenMediaInStage) }
                    }
                } else {
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        Text(text = if (ts.isEmpty()) who else "$who · $ts", color = p.mute, fontSize = PebbleFont.caption)
                        if (!item.delegated && (isFailed || showUserStatus)) {
                            renderStatusSlot()
                        }
                    }
                }
                if (isFailed && cid != null) {
                    val errDetail = item.sendError?.trim().orEmpty().takeIf { it.isNotEmpty() && it != store.t("msgSendFailed") }
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        if (onRetryFailed != null) {
                            IconButton(onClick = { onRetryFailed(cid) }) {
                                Icon(painter = painterResource(PebbleIcons.Warning), contentDescription = store.t("msgRetrySend"), tint = p.danger, modifier = Modifier.size(18.dp))
                            }
                            TextButton(
                                onClick = { onRetryFailed(cid) },
                                contentPadding = PaddingValues(horizontal = 6.dp, vertical = 2.dp),
                                colors = ButtonDefaults.textButtonColors(contentColor = p.danger),
                            ) {
                                Text(
                                    text = if (errDetail != null) "${store.t("msgSendFailedTapRetry")} · $errDetail" else store.t("msgSendFailedTapRetry"),
                                    color = p.danger,
                                    fontSize = PebbleFont.caption,
                                    fontWeight = FontWeight.Medium,
                                    maxLines = 2,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                        }
                        Spacer(modifier = Modifier.weight(1f))
                        if (onDeleteFailed != null) {
                            TextButton(
                                onClick = { onDeleteFailed(cid) },
                                contentPadding = PaddingValues(horizontal = 8.dp, vertical = 2.dp),
                            ) {
                                Text(text = store.t("msgDeleteFailed"), color = p.text2, fontSize = PebbleFont.caption)
                            }
                        }
                    }
                }
            }
        }
        is SubBotStreamItem.StepsGroup -> {
            val uniqToolsPreview = remember(item.tools) {
                if (item.tools.isEmpty()) "" else item.tools.distinct().take(3).joinToString(", ")
            }
            val summary = if (uniqToolsPreview.isNotEmpty()) { store.t("subBotToolsSummary", mapOf("n" to item.tools.size, "preview" to uniqToolsPreview)) } else { store.t("subBotStepsSummary", mapOf("n" to item.entries.size)) }
            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                TextButton(onClick = onToggleSteps, contentPadding = PaddingValues(horizontal = 6.dp, vertical = 4.dp)) { Icon(painter = painterResource(if (isStepExpanded) PebbleIcons.ExpandMore else PebbleIcons.ChevronRight), contentDescription = null, tint = p.mute, modifier = Modifier.size(14.dp)); Spacer(Modifier.size(4.dp)); Text(text = summary, color = p.mute, fontSize = PebbleFont.caption, fontWeight = FontWeight.Medium, maxLines = 1, overflow = TextOverflow.Ellipsis) }
                if (isStepExpanded) { Row(modifier = Modifier .fillMaxWidth() .height(IntrinsicSize.Min) .padding(start = 6.dp), horizontalArrangement = Arrangement.spacedBy(10.dp)) { Box(modifier = Modifier .width(2.dp) .fillMaxHeight() .background(p.s2)); Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) { item.entries.forEach { entry -> Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) { Text(text = entry.text, color = p.text2, fontSize = PebbleFont.caption, modifier = Modifier.weight(1f)); val ts = formatClockTime(entry.createdAt); if (ts.isNotEmpty()) { Text(text = ts, color = p.mute, fontFamily = MonoFont, fontSize = PebbleFont.caption) } } } } } }
            }
        }
        is SubBotStreamItem.AssistantMsg -> {
            Column(modifier = Modifier.fillMaxWidth(), horizontalAlignment = Alignment.Start, verticalArrangement = Arrangement.spacedBy(8.dp)) {
                if (item.text.isNotEmpty()) { androidx.compose.runtime.CompositionLocalProvider(ai.pebble.android.ui.chat.LocalMarkdownMessageContext provides ai.pebble.android.ui.chat.MarkdownMessageContext(role = "assistant")) { MarkdownText(text = item.text) } }
                if (item.media.isNotEmpty()) { MediaGrid(store = store, media = item.media, onPreviewMedia = onPreviewMedia, onOpenMediaInStage = onOpenMediaInStage) }; val ts = formatShortTime(item.createdAt)
                if (ts.isNotEmpty() || item.text.isNotEmpty()) { Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) { if (ts.isNotEmpty()) { Text(text = ts, color = p.mute, fontSize = PebbleFont.caption) }; if (item.text.isNotEmpty()) { TextButton(onClick = { onCopyAssistant(item.text) }, contentPadding = PaddingValues(horizontal = 8.dp, vertical = 4.dp)) { Text(text = store.t(if (isCopied) "copied" else "copy"), color = p.mute, fontSize = PebbleFont.caption) } } } }
            }
        }
        is SubBotStreamItem.ErrorItem -> { StatusTextBanner(item.text) }
    }
}
private fun computeSubBotStamps(items: List<SubBotStreamItem>): List<String?> { if (items.isEmpty()) return emptyList(); val out = ArrayList<String?>(items.size); var prevInst: java.time.Instant? = null; for (idx in items.indices) { val curIso = items[idx].createdAt; val curInst = if (curIso != null) parseIsoInstant(curIso) else null; if (curIso == null || curInst == null) { out.add(null); continue }; val show = idx == 0 || prevInst == null || (curInst.epochSecond - prevInst.epochSecond) > 300L; prevInst = curInst; out.add(if (show) formatStamp(curIso).takeIf { it.isNotEmpty() } else null) }; return out }
private fun buildSubBotStream(store: PebbleStore, task: BotTask?, events: List<BotTaskEvent>, outboxEntries: List<ai.pebble.android.data.OutboxTaskEntry> = emptyList(), omitTrailingSteps: Boolean = false): List<SubBotStreamItem> {
    if (task == null) return emptyList(); val items = mutableListOf<SubBotStreamItem>(); val pending = mutableListOf<SubBotStepEntry>(); var hasAssistantMsg = false
    val remoteClientIds = HashSet<String>()
    task.queuedItems.orEmpty().forEach { q -> q.clientMsgId?.takeIf { it.isNotBlank() }?.let { remoteClientIds.add(it) } }
    fun flushSteps() { if (pending.isEmpty()) return; val tools = pending.mapNotNull { it.toolName }; items.add(SubBotStreamItem.StepsGroup(id = "steps_${pending.first().seq}", tools = tools, entries = pending.toList(), createdAt = pending.first().createdAt)); pending.clear() }
    val promptTrim = task.prompt.trim(); val firstMsg = events.firstOrNull { it.eventType == "message" }
    val firstIsDup = firstMsg != null &&
        eventField(firstMsg.payload, "role") == "user" &&
        eventField(firstMsg.payload, "text")?.trim() == promptTrim
    if (promptTrim.isNotEmpty() && !firstIsDup) { items.add(SubBotStreamItem.UserMsg(id = "prompt_${task.id}", text = promptTrim, media = emptyList(), createdAt = task.createdAt, delegated = true)) }
    for (ev in events) {
        if (ev.eventType == "chunk" || ev.eventType == "placement") continue
        if (ev.eventType == "message") { flushSteps(); val role = eventField(ev.payload, "role") ?: "assistant"; val txt = eventField(ev.payload, "text")?.trim().orEmpty(); val media = parseEventMedia(ev.payload); val cid = eventField(ev.payload, "clientMsgId"); if (!cid.isNullOrBlank()) remoteClientIds.add(cid); if (txt.isEmpty() && media.isEmpty()) continue; if (role == "user") { val isSteered = eventField(ev.payload, "intent") == "steer"; val botReadAt = eventField(ev.payload, "botReadAt")?.trim().orEmpty(); items.add(SubBotStreamItem.UserMsg(id = "msg_${ev.seq}", text = txt, media = media, createdAt = ev.createdAt, delegated = false, steered = isSteered, botReadAt = botReadAt, clientMsgId = cid)) } else { hasAssistantMsg = true; items.add(SubBotStreamItem.AssistantMsg("msg_${ev.seq}", txt, media, ev.createdAt)) }; continue }
        if (ev.eventType == "error") { flushSteps(); val tVars: (String, Map<String, Any>) -> String = { k, vars -> if (vars.isEmpty()) store.t(k) else store.t(k, vars) }; val errCode = eventField(ev.payload, "code").orEmpty(); val rawErr = eventField(ev.payload, "error").orEmpty(); val errMsg = (if (errCode.isNotEmpty()) ai.pebble.android.data.formatTaskReasonCode(errCode, null, tVars) else null) ?: ai.pebble.android.data.localizeTaskReasonText(rawErr, tVars).ifEmpty { store.t("opFailed") }; items.add(SubBotStreamItem.ErrorItem("err_${ev.seq}", errMsg, ev.createdAt)); continue }
        val tVarsStep: (String, Map<String, Any>) -> String = { k, vars -> if (vars.isEmpty()) store.t(k) else store.t(k, vars) }
        val (text, toolName) = when (ev.eventType) {
            "status" -> {
                val st = eventField(ev.payload, "status").orEmpty()
                val curAction = eventField(ev.payload, "currentAction").orEmpty()
                val lbl = taskStatusText(st, store, waitingDeps = st == "queued" && curAction == "waiting_deps")
                val base = "${store.t("taskEvent_status")}: $lbl"
                val reasonCode = eventField(ev.payload, "reasonCode").orEmpty()
                val reasonText = if (reasonCode.isNotEmpty()) ai.pebble.android.data.formatTaskReasonCode(reasonCode, ai.pebble.android.data.extractReasonParamsFromJson(ev.payload), tVarsStep) else eventField(ev.payload, "reason")?.let { ai.pebble.android.data.localizeTaskReasonText(it, tVarsStep) }
                (if (!reasonText.isNullOrBlank()) "$base · $reasonText" else base) to null
            }
            "tool_use" -> { val tool = eventField(ev.payload, "tool") ?: "tool"; "${store.t("taskEvent_tool_use")}: $tool" to tool }
            "approval" -> {
                val tool = eventField(ev.payload, "toolName") ?: eventField(ev.payload, "tool") ?: eventField(ev.payload, "title") ?: store.t("approvalTitle")
                val decision = ai.pebble.android.data.localizeTaskApprovalDecision(eventField(ev.payload, "decision"), tVarsStep)
                (if (decision.isNotEmpty()) "${store.t("taskEvent_approval")} ($decision): $tool" else "${store.t("taskEvent_approval")}: $tool") to null
            }
            "question" -> { val title = eventField(ev.payload, "title") ?: store.t("questionTitle"); "${store.t("taskEvent_question")}: $title" to null }
            "takeover" -> {
                val stVal = eventField(ev.payload, "state")
                val detail = if (!stVal.isNullOrEmpty()) ai.pebble.android.data.localizeTaskTakeoverState(stVal, tVarsStep) else (eventField(ev.payload, "target") ?: "local")
                "${store.t("taskEvent_takeover")}: $detail" to null
            }
            "notice" -> ai.pebble.android.data.formatTaskEventNoticePayload(ev.payload, tVarsStep) to null
            "permission_clamped" -> { val parsed = parsePermissionClampPayload(ev.payload); (if (parsed != null) formatPermissionClampBannerText(parsed, store::t) else ev.eventType) to null }
            else -> ev.eventType to null
        }
        pending.add(SubBotStepEntry(ev.seq, toolName, text, ev.createdAt))
    }
    if (!omitTrailingSteps) { flushSteps() }
    if (!hasAssistantMsg) { val out = task.output?.trim().orEmpty(); if (out.isNotEmpty()) { items.add(SubBotStreamItem.AssistantMsg("out_${task.id}", out, emptyList(), task.finishedAt ?: task.startedAt)) } }
    val visibleOutbox = ai.pebble.android.data.projectTaskOutboxEntries(
        events = events,
        queuedItems = task.queuedItems.orEmpty(),
        outboxEntries = outboxEntries,
        serverSupportsClientMsgIDEcho = store.serverSupportsClientMsgIDEcho,
    )
    for (entry in visibleOutbox) {
        items.add(
            SubBotStreamItem.UserMsg(
                id = entry.localMessageId,
                text = entry.text,
                media = entry.attachments.map { it.toMessageMedia() },
                createdAt = entry.createdAt,
                delegated = false,
                steered = if (entry.status == ai.pebble.android.data.MessageSendStatus.ACCEPTED_QUEUED) false else entry.mode == "steer",
                clientMsgId = entry.clientMsgId,
                sendStatus = entry.status,
                sendError = if (entry.status.isAccepted) null else entry.error,
                appliedMode = entry.appliedMode,
            ),
        )
    }
    return items
}
