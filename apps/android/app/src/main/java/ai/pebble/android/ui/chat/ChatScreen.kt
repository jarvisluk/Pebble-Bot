package ai.pebble.android.ui.chat
import androidx.activity.compose.BackHandler; import androidx.compose.animation.AnimatedContent; import androidx.compose.animation.AnimatedVisibility; import androidx.compose.animation.core.Animatable; import androidx.compose.animation.core.LinearEasing; import androidx.compose.animation.core.animateDpAsState; import androidx.compose.animation.core.tween; import androidx.compose.animation.fadeIn; import androidx.compose.animation.fadeOut; import androidx.compose.animation.togetherWith; import androidx.compose.foundation.gestures.animateScrollBy; import androidx.compose.foundation.gestures.scrollBy; import androidx.compose.foundation.layout.padding; import androidx.compose.runtime.derivedStateOf; import androidx.compose.runtime.mutableIntStateOf; import androidx.compose.runtime.snapshotFlow; import androidx.compose.runtime.withFrameNanos; import androidx.compose.ui.Alignment; import androidx.compose.ui.hapticfeedback.HapticFeedbackType; import androidx.compose.ui.platform.LocalDensity; import androidx.compose.ui.platform.LocalFocusManager; import androidx.compose.ui.platform.LocalHapticFeedback; import ai.pebble.android.data.HistoryHit; import ai.pebble.android.data.MAX_MULTI_SELECT_MESSAGES; import ai.pebble.android.data.MessageWindowState; import ai.pebble.android.data.botDraftKey; import ai.pebble.android.data.buildMergedPendingForward; import ai.pebble.android.data.buildPendingForward; import ai.pebble.android.data.chatDraftSyncToken; import ai.pebble.android.data.formatSelectedMessagesForCopy; import ai.pebble.android.data.getChatDraft; import ai.pebble.android.data.getChatDraftAttachments; import ai.pebble.android.data.getChatDraftPendingForward; import ai.pebble.android.data.newestDurableMessageId; import ai.pebble.android.data.resolveFirstUnreadMessageId; import ai.pebble.android.data.setChatDraft; import ai.pebble.android.data.setChatDraftAttachments; import ai.pebble.android.data.setChatDraftPendingForward; import ai.pebble.android.data.shouldLoadNewerOnScroll; import ai.pebble.android.data.shouldLoadOlderOnScroll; import ai.pebble.android.data.shouldReportReadCursor; import ai.pebble.android.data.toggleMultiSelectItem; import kotlinx.coroutines.CancellationException; import kotlinx.coroutines.Job; import kotlinx.coroutines.flow.first; import kotlinx.coroutines.withTimeoutOrNull
import androidx.activity.compose.rememberLauncherForActivityResult; import androidx.activity.result.PickVisualMediaRequest; import androidx.activity.result.contract.ActivityResultContracts; import androidx.compose.foundation.ExperimentalFoundationApi; import androidx.compose.foundation.background; import androidx.compose.foundation.draganddrop.dragAndDropTarget; import androidx.compose.foundation.layout.Box; import androidx.compose.foundation.layout.Column; import androidx.compose.foundation.layout.WindowInsets; import androidx.compose.foundation.layout.fillMaxSize; import androidx.compose.foundation.layout.fillMaxWidth; import androidx.compose.foundation.layout.heightIn; import androidx.compose.foundation.layout.ime; import androidx.compose.foundation.layout.navigationBars; import androidx.compose.foundation.layout.union; import androidx.compose.foundation.layout.windowInsetsPadding; import androidx.compose.foundation.lazy.LazyListState; import androidx.compose.foundation.text.input.TextFieldState; import androidx.compose.foundation.text.input.setTextAndPlaceCursorAtEnd; import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.TopAppBarDefaults; import androidx.compose.material3.rememberModalBottomSheetState; import androidx.compose.runtime.Composable; import androidx.compose.runtime.CompositionLocalProvider; import androidx.compose.runtime.DisposableEffect; import androidx.compose.runtime.LaunchedEffect; import androidx.compose.runtime.getValue; import androidx.compose.runtime.mutableStateListOf; import androidx.compose.runtime.mutableStateMapOf; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.remember; import androidx.compose.runtime.rememberCoroutineScope; import androidx.compose.runtime.rememberUpdatedState; import androidx.compose.runtime.setValue; import androidx.compose.ui.Modifier; import androidx.compose.ui.draganddrop.mimeTypes; import androidx.compose.ui.draganddrop.toAndroidDragEvent; import androidx.compose.ui.input.nestedscroll.nestedScroll; import androidx.compose.ui.platform.LocalContext; import androidx.compose.ui.platform.LocalDensity; import androidx.compose.ui.unit.dp; import ai.pebble.android.data.ConnState; import ai.pebble.android.data.MentionCandidate; import ai.pebble.android.data.MessageMedia; import ai.pebble.android.data.PebbleStore; import ai.pebble.android.data.PendingAttachment; import ai.pebble.android.data.SlashCommandItem; import ai.pebble.android.data.StageRef; import ai.pebble.android.data.errText; import ai.pebble.android.data.resolveLoopbackBrowserTab; import ai.pebble.android.ui.nav.ChatScrollRequest; import ai.pebble.android.ui.theme.LocalIsLifecycleStarted
import ai.pebble.android.data.containsIgnoreCaseAsciiFast
import ai.pebble.android.ui.theme.LocalPalette; import ai.pebble.android.ui.theme.copyToClipboard; import kotlinx.coroutines.delay; import kotlinx.coroutines.launch

internal fun filterSlashCommands(commands: List<SlashCommandItem>, slashQuery: String?): List<SlashCommandItem> {
    if (slashQuery == null) return emptyList()
    if (slashQuery.isEmpty() || commands.isEmpty()) return commands
    val q = slashQuery.lowercase()
    val out = ArrayList<SlashCommandItem>(minOf(commands.size, 16))
    for (i in 0 until commands.size) {
        val cmd = commands[i]
        if (containsIgnoreCaseAsciiFast(cmd.name, q) || containsIgnoreCaseAsciiFast(cmd.description, q)) {
            out.add(cmd)
        }
    }
    return out
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalFoundationApi::class) @Composable
fun ChatScreen(store: PebbleStore, botId: String, compact: Boolean, inDesktopSidebar: Boolean = false, showSidebarHeader: Boolean = true, onBack: (() -> Unit)? = null, onOpenDesktop: (String, String?) -> Unit = { _, _ -> }, onOpenStage: (String) -> Unit = {}, onOpenStageRef: (String, StageRef) -> Unit = { _, _ -> }, hasUnreadLatestStage: Boolean = false, onToggleDetail: (() -> Unit)? = null, onOpenBotInfo: (() -> Unit)? = null, onSelectBot: ((String) -> Unit)? = null, onCloseSidebar: (() -> Unit)? = null, onOpenModelsSettings: (() -> Unit)? = null, onOpenSystemAlert: ((ai.pebble.android.data.SystemAlert) -> Unit)? = null, scrollRequest: ChatScrollRequest? = null) {
    val p = LocalPalette.current; val context = LocalContext.current; val density = LocalDensity.current; val scope = rememberCoroutineScope()
    val listState = remember(botId) { val startIdx = if (scrollRequest?.botId == botId && scrollRequest.position == "top") { 0 } else { (store.msgs[botId]?.size ?: 0).coerceAtLeast(0) }; LazyListState(firstVisibleItemIndex = startIdx) }
    var didInitialScroll by remember(botId) { mutableStateOf(false) }; var replyingTo by remember(botId) { mutableStateOf<ai.pebble.android.data.MessageReplyTo?>(null) }; var selectTextMessage by remember(botId) { mutableStateOf<ai.pebble.android.data.ChatMessage?>(null) }; var forwardRequest by remember(botId) { mutableStateOf<Pair<List<ai.pebble.android.data.ChatMessage>, Boolean>?>(null) }; var mergedDetailMessage by remember(botId) { mutableStateOf<ai.pebble.android.data.ChatMessage?>(null) }; var multiSelectMode by remember(botId) { mutableStateOf(false) }; var selectedMessageIds by remember(botId) { mutableStateOf<Set<String>>(emptySet()) }; var isPinnedToBottom by remember(botId) { mutableStateOf(true) }; var hasUserScrolledAway by remember(botId) { mutableStateOf(false) }; var isProgrammaticScroll by remember(botId) { mutableStateOf(false) }; var userSendSeq by remember(botId) { mutableStateOf(0) }; var lastHandledSendSeq by remember(botId) { mutableStateOf(0) }; var lastHandledMsgId by remember(botId) { mutableStateOf<String?>(null) }; var lastHandledSyncSeq by remember(botId) { mutableIntStateOf(store.messageSyncSeq[botId] ?: 0) }; var syncBaselineIds by remember(botId) { mutableStateOf(store.msgs[botId].orEmpty().mapNotNullTo(HashSet()) { it.id.takeIf(String::isNotEmpty) }) }; var layoutSettledSeq by remember(botId) { mutableStateOf(0) }; var composerHeightPx by remember(botId) { mutableStateOf(0) }; var showSyncIndicator by remember(botId) { mutableStateOf(false) }; val draftKey = botDraftKey(botId); val textFieldState = remember(draftKey) { TextFieldState(initialText = store.getChatDraft(draftKey)) }; var sending by remember(botId) { mutableStateOf(false) }; var sendErr by remember(botId) { mutableStateOf("") }; var collabPeerId by remember(botId) { mutableStateOf<String?>(null) }; var previewMedia by remember(botId) { mutableStateOf<MessageMedia?>(null) }; var previewStagedAttachmentId by remember(botId) { mutableStateOf<String?>(null) }; var commands by remember(botId) { mutableStateOf<List<SlashCommandItem>>(store.cachedCommands(botId)) }
    val activeChatOwner = remember { Any() }; var mentions by remember(botId) { mutableStateOf<List<MentionCandidate>>(emptyList()) }; var dismissedForText by remember(botId) { mutableStateOf<String?>(null) }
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
    val index = store.botIndexOf(botId); val bot = store.bots.getOrNull(index); val botName = bot?.displayName ?: botId; val pal = p.bot(botId, index, bot?.color); val durableMessages by remember(store, botId) { derivedStateOf { store.msgs[botId].orEmpty() } }; val botOutboxEntries by remember(store, botId) { derivedStateOf { store.botOutbox[botId].orEmpty() } }; val messages = remember(durableMessages, bot?.queuedItems, botOutboxEntries, store.serverSupportsClientMsgIDEcho) { ai.pebble.android.data.projectBotMessages(durable = durableMessages, queuedItems = bot?.queuedItems.orEmpty(), outboxEntries = botOutboxEntries, serverSupportsClientMsgIDEcho = store.serverSupportsClientMsgIDEcho) }; val botApprovals by remember(store, botId) { derivedStateOf { store.approvals.filter { it.botId == botId } } }; val botQuestions by remember(store, botId) { derivedStateOf { store.questions.filter { it.botId == botId } } }; val botSecrets by remember(store, botId) { derivedStateOf { store.secrets.filter { it.botId == botId } } }
    val pendingForward = store.getChatDraftPendingForward(draftKey)
    val isInputBlank by remember(textFieldState) { derivedStateOf { textFieldState.text.isBlank() } }
    val showStop = (bot?.isBusy == true) && isInputBlank && pendingAttachments.isEmpty() && pendingForward == null; val showContextStats = ai.pebble.android.data.ChatDetailVisibility.showContextCache(store.resolvedUIMode); val botTasksForTimeline = store.tasks[botId].orEmpty(); val hiddenStageTaskIds = remember(botTasksForTimeline) { var set: HashSet<String>? = null; for (tk in botTasksForTimeline) { if (tk.isCrossBotCollab) { (set ?: HashSet<String>(4).also { set = it }).add(tk.id) } }; set ?: emptySet() }; val timelineEntries = remember(messages, showContextStats, hiddenStageTaskIds, store.langRevision) { buildTimelineEntries(messages, showContextStats, hiddenStageTaskIds = hiddenStageTaskIds) }; val haptic = LocalHapticFeedback.current; val focusManager = LocalFocusManager.current; var searchActive by remember(botId) { mutableStateOf(false) }; var searchQuery by remember(botId) { mutableStateOf("") }; var searchStatus by remember(botId) { mutableStateOf<ChatSearchStatus>(ChatSearchStatus.Idle) }; var searchRawHits by remember(botId) { mutableStateOf<List<HistoryHit>>(emptyList()) }; var searchCurrent by remember(botId) { mutableIntStateOf(-1) }; var searchListVisible by remember(botId) { mutableStateOf(true) }; var flashEntryId by remember(botId) { mutableStateOf<String?>(null) }; val flashAlpha = remember(botId) { Animatable(0f) }; var searchJumpJob by remember(botId) { mutableStateOf<Job?>(null) }; var jumpToLatestJob by remember(botId) { mutableStateOf<Job?>(null) }; var isJumpingToLatest by remember(botId) { mutableStateOf(false) }; var lastHandledMessageScrollSeq by remember(botId) { mutableIntStateOf(0) }; var pendingOlderAnchor by remember(botId) { mutableStateOf<Pair<String, Int>?>(null) }; val messageWindow by remember(store, botId) { derivedStateOf { store.messageWindows[botId] ?: MessageWindowState() } }; val detachedNewCount by remember(store, botId) { derivedStateOf { store.detachedNewCount[botId] ?: 0 } }; val topHeaderOffset = if (timelineEntries.isNotEmpty() && messageWindow.loadingOlder) 1 else 0; val allowRemoteSearchJump = store.serverSupportsMessagePagination; val entryIndices = remember(timelineEntries) { buildTimelineEntryIndices(timelineEntries) }; val entryIndexById = entryIndices.byMessageId; val searchHits = remember(searchRawHits, entryIndexById) { annotateHits(searchRawHits, entryIndexById) }; val searchPosition = remember(searchHits, searchCurrent, allowRemoteSearchJump) { hitPosition(searchHits, searchCurrent, allowRemoteJump = allowRemoteSearchJump) }
    var entryUnreadState by remember(botId) { mutableStateOf(store.botReadStates[botId]) }
    var entryUnreadClearedBySend by remember(botId) { mutableStateOf(false) }
    LaunchedEffect(botId, store.botReadStates[botId]) {
        if (!didInitialScroll && !entryUnreadClearedBySend && (entryUnreadState == null || entryUnreadState?.unreadCount == 0)) {
            store.botReadStates[botId]?.takeIf { it.unreadCount > 0 }?.let { entryUnreadState = it }
        }
    }
    val unreadDividerMsgId = remember(entryUnreadState, entryUnreadClearedBySend, messages) {
        if (entryUnreadClearedBySend) null else resolveFirstUnreadMessageId(entryUnreadState, messages)
    }
    val unreadDividerEntryId = remember(unreadDividerMsgId, entryIndexById, timelineEntries) {
        unreadDividerMsgId?.let { mid -> entryIndexById[mid]?.let { timelineEntries.getOrNull(it)?.id } }
    }
    LaunchedEffect(botId, searchActive, searchQuery) { val q = searchQuery.trim(); searchCurrent = -1; if (!searchActive || q.isEmpty()) { searchRawHits = emptyList(); searchStatus = ChatSearchStatus.Idle; return@LaunchedEffect }; searchStatus = ChatSearchStatus.Loading; delay(CHAT_SEARCH_DEBOUNCE_MS); try { val hits = store.searchHistory(botId, q); searchRawHits = hits; searchStatus = ChatSearchStatus.Done } catch (e: CancellationException) { throw e } catch (_: Throwable) { searchRawHits = emptyList(); searchStatus = ChatSearchStatus.Failed } }
    val expandedCollabIds = remember(botId) { mutableStateMapOf<String, Boolean>() }
    val expandedBgActivityIds = remember(botId) { mutableStateMapOf<String, Boolean>() }
    val streamPlan = rememberChatStreamPlan(
        store = store,
        botId = botId,
        bot = bot,
        timelineEntries = timelineEntries,
        botApprovals = botApprovals,
        botQuestions = botQuestions,
        botSecrets = botSecrets,
        isEmptyMessages = timelineEntries.isEmpty(),
        isLoadingOlder = messageWindow.loadingOlder,
        unreadDividerEntryId = unreadDividerEntryId,
    )
    val segmentIndex = streamPlan.segmentIndex
    val displayIndexByKey = segmentIndex.displayIndexByKey
    val lastDisplayIndex = segmentIndex.lastDisplayIndex; val jumpPxThreshold = with(density) { 200.dp.toPx() }.toInt()
    val entriesBelow by remember(listState, displayIndexByKey, lastDisplayIndex, composerHeightPx, jumpPxThreshold) { derivedStateOf { val layout = listState.layoutInfo; val visible = layout.visibleItemsInfo; val base = entriesBelowViewportIndexed(visibleCount = visible.size, keyAt = { visible[it].key }, entryIndexByKey = displayIndexByKey, lastEntryIndex = lastDisplayIndex); if (base >= 2) { base } else { val lastVis = visible.lastOrNull(); val visibleEnd = layout.viewportEndOffset - composerHeightPx; if (lastVis != null && listState.canScrollForward && (lastVis.offset + lastVis.size) - visibleEnd > jumpPxThreshold) { maxOf(base, 2) } else { base } } } }
    var newBaseline by remember(botId) { mutableStateOf<Set<String>?>(null) }; val awayFromLatest = entriesBelow > 0
    LaunchedEffect(botId, awayFromLatest, isJumpingToLatest) { if (isJumpingToLatest) return@LaunchedEffect; newBaseline = if (awayFromLatest) { newBaseline ?: store.msgs[botId].orEmpty().mapNotNullTo(HashSet()) { it.id.takeIf(String::isNotEmpty) } } else { null } }
    val newCount = if (messageWindow.hasMoreAfter) detachedNewCount else if (awayFromLatest) countNewSince(newBaseline, messages, store.liveMessageIds[botId].orEmpty()) else 0; val isSyncingMessages = botId in store.loadingMessageBots || (!store.isConnected && store.connState == ConnState.CONNECTING); val messageSyncSeq = store.messageSyncSeq[botId] ?: 0
    val hasMessages = timelineEntries.isNotEmpty()
    LaunchedEffect(botId, isSyncingMessages, store.isConnected, hasMessages) { if (!isSyncingMessages || hasMessages) { showSyncIndicator = false; return@LaunchedEffect }; delay(400L); if (isSyncingMessages && !hasMessages) { showSyncIndicator = true } }
    LaunchedEffect(botId, store.isConnected, store.online) { store.setActiveChat(botId, activeChatOwner); runCatching { store.loadMessagesWithRetry(botId) }; if (!store.online) return@LaunchedEffect; launch { runCatching { store.fetchBotTasks(botId) } }; launch { runCatching { store.fetchPinnedArtifacts(botId) } }; launch { runCatching { store.fetchBotRipples(botId) } }; launch { val fetched = runCatching { store.fetchCommands(botId) }.getOrDefault(emptyList()); if (fetched != commands) { commands = fetched } } }
    LaunchedEffect(botId, store.pendingChatInsert?.seq) { val insert = store.pendingChatInsert ?: return@LaunchedEffect; if (insert.text.isEmpty()) return@LaunchedEffect; if (!insert.botId.isNullOrEmpty() && insert.botId != botId) return@LaunchedEffect; insertTextAtCursor(textFieldState, insert.text); store.consumePendingChatInsert(insert.seq) }
    DisposableEffect(botId) { onDispose { store.clearActiveChatIf(botId, activeChatOwner) } }
    fun isNearBottom(): Boolean { val itemCount = listState.layoutInfo.totalItemsCount; if (itemCount == 0) return true; if (!listState.canScrollForward) return true; val lastVisible = listState.layoutInfo.visibleItemsInfo.lastOrNull()?.index ?: 0; return lastVisible >= itemCount - 2 }
    val isNearBottomState by remember(listState) { derivedStateOf { isNearBottom() } }
    val isLayerActive = LocalIsLifecycleStarted.current
    val latestDurableId = remember(messages) { newestDurableMessageId(messages) }
    val currentEntryIndexById by rememberUpdatedState(entryIndexById)
    val currentSegmentIndex by rememberUpdatedState(segmentIndex)
    val currentTimelineEntries by rememberUpdatedState(timelineEntries)
    val currentTopHeaderOffset by rememberUpdatedState(topHeaderOffset)
    val currentMessageWindow by rememberUpdatedState(messageWindow)
    LaunchedEffect(botId, listState) {
        var wasUserScrolling = false
        snapshotFlow { Triple(listState.isScrollInProgress, isNearBottom(), awayFromLatest) }
            .collect { (scrolling, nearBottom, away) -> if (isProgrammaticScroll || isJumpingToLatest) { wasUserScrolling = false; return@collect }; if (scrolling) { wasUserScrolling = true; if (!nearBottom || away) { isPinnedToBottom = false; hasUserScrolledAway = true } else { isPinnedToBottom = true; hasUserScrolledAway = false } } else if (wasUserScrolling) { wasUserScrolling = false; if (!nearBottom || away) { isPinnedToBottom = false; hasUserScrolledAway = true } else { isPinnedToBottom = true; hasUserScrolledAway = false } } }
    }
    LaunchedEffect(botId, listState, store.serverSupportsMessagePagination, store.isConnected) {
        if (!store.serverSupportsMessagePagination || !store.isConnected) return@LaunchedEffect
        snapshotFlow {
            val layout = listState.layoutInfo
            Triple(
                listState.firstVisibleItemIndex,
                layout.visibleItemsInfo.lastOrNull()?.index ?: -1,
                layout.totalItemsCount,
            )
        }.collect { (firstVisIdx, lastVisIdx, totalCount) ->
            if (isProgrammaticScroll || isJumpingToLatest || searchJumpJob?.isActive == true) return@collect
            val win = currentMessageWindow
            if (shouldLoadOlderOnScroll(firstVisIdx, totalCount, win, store.serverSupportsMessagePagination, didInitialScroll)) {
                val anchor = listState.layoutInfo.visibleItemsInfo.firstOrNull { info ->
                    val k = info.key as? String
                    k != null && currentSegmentIndex.lazyIndexByKey.containsKey(k)
                }?.let { (it.key as String) to it.offset }
                val added = store.loadOlderMessages(botId)
                if (added > 0 && anchor != null) {
                    pendingOlderAnchor = anchor
                }
            } else if (shouldLoadNewerOnScroll(lastVisIdx, totalCount, win, store.serverSupportsMessagePagination, didInitialScroll)) {
                store.loadNewerMessages(botId)
            }
        }
    }
    LaunchedEffect(botId, pendingOlderAnchor, segmentIndex) {
        val (anchorKey, anchorOffset) = pendingOlderAnchor ?: return@LaunchedEffect
        val newLazyIdx = segmentIndex.lazyIndexByKey[anchorKey] ?: run {
            pendingOlderAnchor = null
            return@LaunchedEffect
        }
        isProgrammaticScroll = true
        try {
            val posOffset = (-anchorOffset).coerceAtLeast(0)
            runCatching { listState.scrollToItem(newLazyIdx, posOffset) }
            if (anchorOffset > 0) {
                runCatching { listState.scrollBy(-anchorOffset.toFloat()) }
            }
        } finally {
            isProgrammaticScroll = false
            pendingOlderAnchor = null
        }
    }
    LaunchedEffect(botId, didInitialScroll, isLayerActive, isNearBottomState, awayFromLatest, messageWindow.hasMoreAfter, latestDurableId, store.botReadStates[botId], store.isConnected) {
        if (!didInitialScroll || !store.isConnected) return@LaunchedEffect
        if (shouldReportReadCursor(
                botId = botId,
                candidateMsgId = latestDurableId,
                lastReportedMsgId = null,
                unreadState = store.botReadStates[botId],
                window = messageWindow,
                isNearBottom = isNearBottomState,
                awayFromLatest = awayFromLatest,
                inForeground = isLayerActive && store.inForeground,
            )
        ) {
            store.scheduleMarkBotRead(botId = botId, lastReadMsgId = latestDurableId)
        }
    }
    val lastEntryId = timelineEntries.lastOrNull()?.id
    LaunchedEffect(botId, timelineEntries.size, lastEntryId, messageSyncSeq, botApprovals.size, botQuestions.size, botSecrets.size, bot?.isBusy, bot?.queued, scrollRequest?.seq, userSendSeq) {
        val req = scrollRequest?.takeIf { it.botId == botId }; val hasContent = timelineEntries.isNotEmpty() || botApprovals.isNotEmpty() || botQuestions.isNotEmpty() || botSecrets.isNotEmpty() || store.liveTurns[botId] != null; val syncUpdated = messageSyncSeq != lastHandledSyncSeq; if (syncUpdated) { lastHandledSyncSeq = messageSyncSeq }; if (!syncUpdated && syncBaselineIds.isEmpty() && messages.isNotEmpty()) { syncBaselineIds = messages.mapNotNullTo(HashSet()) { it.id.takeIf(String::isNotEmpty) } }; val firstNewId = if (syncUpdated) firstSyncedNewMessageId(syncBaselineIds, messages) else null; if (syncUpdated && messages.isNotEmpty()) { syncBaselineIds = messages.mapNotNullTo(HashSet()) { it.id.takeIf(String::isNotEmpty) } }; if (!hasContent) return@LaunchedEffect
        if (req?.position == "message" && !req.targetMessageId.isNullOrBlank()) return@LaunchedEffect
        if (req?.position == "top") { didInitialScroll = true; isPinnedToBottom = false; hasUserScrolledAway = true; isProgrammaticScroll = true; try { runCatching { listState.scrollToItem(0) } } finally { isProgrammaticScroll = false }; return@LaunchedEffect }
        if (messageWindow.hasMoreAfter || pendingOlderAnchor != null) return@LaunchedEffect
        val lastIdx = (listState.layoutInfo.totalItemsCount - 1).coerceAtLeast((timelineEntries.size + botApprovals.size + botQuestions.size + botSecrets.size).coerceAtLeast(0)); val lastEntry = timelineEntries.lastOrNull() as? TimelineEntry.Message; val newUserMsg = lastEntry?.msg?.role == "user" && lastEntry.msg.id != lastHandledMsgId; if (lastEntry != null) { lastHandledMsgId = lastEntry.msg.id }; val justSent = userSendSeq != lastHandledSendSeq; lastHandledSendSeq = userSendSeq; val shouldSnapAfterSync = syncUpdated && shouldFollowHistorySync(hasUserScrolledAway = hasUserScrolledAway, hasTopScrollRequest = false, isSearchJumping = searchJumpJob?.isActive == true)
        val initialUnreadTarget = if (!didInitialScroll && unreadDividerMsgId != null) segmentIndex.targetByMessageId[unreadDividerMsgId] else null
        val firstNewTarget = if (shouldSnapAfterSync && firstNewId != null) segmentIndex.targetByMessageId[firstNewId] else null
        if (initialUnreadTarget != null) {
            val lazyIdx = initialUnreadTarget.lazyIndex
            didInitialScroll = true; newBaseline = null; isProgrammaticScroll = true
            try {
                withFrameNanos { }
                runCatching { listState.scrollToItem(lazyIdx, 0) }
                withFrameNanos { }
                val atBottom = !listState.canScrollForward || isNearBottom()
                isPinnedToBottom = atBottom
                hasUserScrolledAway = !atBottom
            } finally { isProgrammaticScroll = false }
        } else if (firstNewTarget != null) { val lazyIdx = firstNewTarget.lazyIndex; didInitialScroll = true; isPinnedToBottom = false; hasUserScrolledAway = false; newBaseline = null; isProgrammaticScroll = true; try { withFrameNanos { }; runCatching { listState.scrollToItem(lazyIdx, 0) }; withFrameNanos { }; if (!listState.canScrollForward || isNearBottom()) { isPinnedToBottom = true } } finally { isProgrammaticScroll = false } } else if (!didInitialScroll || shouldSnapAfterSync) { didInitialScroll = true; isPinnedToBottom = true; hasUserScrolledAway = false; newBaseline = null; isProgrammaticScroll = true; try { withFrameNanos { }; val targetIdx = (listState.layoutInfo.totalItemsCount - 1).coerceAtLeast(lastIdx); runCatching { listState.scrollToItem(targetIdx) }; withFrameNanos { }; val settledIdx = listState.layoutInfo.totalItemsCount - 1; if (settledIdx >= 0 && listState.canScrollForward) { runCatching { listState.scrollToItem(settledIdx) } } } finally { isProgrammaticScroll = false } } else if (!listState.isScrollInProgress && !isJumpingToLatest) { if (req != null || newUserMsg || justSent) { isPinnedToBottom = true; hasUserScrolledAway = false; newBaseline = null }; if (isPinnedToBottom || req != null || newUserMsg || justSent) { isProgrammaticScroll = true; try { runCatching { listState.animateScrollToItem(lastIdx) } } finally { isProgrammaticScroll = false } } }
    }
    LaunchedEffect(botId, listState) { snapshotFlow { val lt = store.liveTurns[botId]; Triple(lt?.toolCount ?: 0, (lt?.text?.length ?: 0) + (lt?.interimText?.length ?: 0), (lt?.segmentSeq ?: 0L) * 31L + (lt?.steps?.size ?: 0) + layoutSettledSeq * 1009L + composerHeightPx * 9176L) }.collect { if (!didInitialScroll || listState.isScrollInProgress || isJumpingToLatest) return@collect; val itemCount = listState.layoutInfo.totalItemsCount; if (itemCount <= 0) return@collect; if (isPinnedToBottom || isNearBottom()) { isProgrammaticScroll = true; try { runCatching { listState.scrollToItem(itemCount - 1) } } finally { isProgrammaticScroll = false } } } }
    ChatImeScrollFollower(
        botId = botId,
        listState = listState,
        didInitialScroll = didInitialScroll,
        isPinnedToBottom = isPinnedToBottom,
        isJumpingToLatest = isJumpingToLatest,
        onProgrammaticScroll = { isProgrammaticScroll = it },
    )
    val photoPicker = rememberLauncherForActivityResult(ActivityResultContracts.PickMultipleVisualMedia(5)) { uris -> enqueueAttachmentUris(scope = scope, context = context, store = store, botId = botId, uris = uris, forceImage = true, pendingAttachments = pendingAttachments, textFieldState = textFieldState) }; val filePicker = rememberLauncherForActivityResult(ActivityResultContracts.OpenMultipleDocuments()) { uris -> enqueueAttachmentUris(scope = scope, context = context, store = store, botId = botId, uris = uris, forceImage = false, pendingAttachments = pendingAttachments, textFieldState = textFieldState) }
    val slashQuery by remember(textFieldState) {
        derivedStateOf { extractSlashQueryBounded(textFieldState.text, dismissedForText) }
    }
    val filteredCommands = remember(slashQuery, commands) { filterSlashCommands(commands, slashQuery) }
    val activeMentionRange by remember(textFieldState) {
        derivedStateOf {
            val text = textFieldState.text
            if (slashQuery != null) null
            else if (dismissedForText != null && dismissedForText?.length == text.length && text.contentEquals(dismissedForText)) null
            else findActiveMentionRange(text)
        }
    }
    val mentionQuery = activeMentionRange?.second
    LaunchedEffect(botId, mentionQuery) { if (mentionQuery == null) { mentions = emptyList(); return@LaunchedEffect }; delay(120); mentions = runCatching { store.fetchMentions(botId, mentionQuery) }.getOrDefault(emptyList()) }
    fun submit(mode: String? = null) {
        if (ai.pebble.android.data.hasBlockingAttachmentLoad(pendingAttachments)) return; val text = textFieldState.text.toString(); val toSend = ai.pebble.android.data.sendableAttachments(pendingAttachments); val trimmed = text.trim(); val sentForward = store.getChatDraftPendingForward(draftKey); if (trimmed.isEmpty() && toSend.isEmpty() && sentForward == null) return; val sentIds = toSend.map { it.id }.toSet(); val sentReply = if (sentForward != null) null else replyingTo; textFieldState.setTextAndPlaceCursorAtEnd(""); dismissedForText = null; replyingTo = null; if (sentForward != null) store.setChatDraftPendingForward(draftKey, null)
        pendingAttachments.removeAll { it.id in sentIds }
        sendErr = ""; entryUnreadClearedBySend = true; userSendSeq += 1
        store.scheduleMarkBotRead(botId = botId, lastReadMsgId = latestDurableId, immediate = true)
        if (messageWindow.hasMoreAfter) {
            scope.launch { runCatching { store.jumpBackToLatestWindow(botId) } }
        }
        store.submitChatMessage(botId = botId, text = trimmed, attachments = toSend, mode = mode, replyTo = sentReply, pendingForward = sentForward)
    }
    fun interrupt() { scope.launch { runCatching { store.interruptBot(botId) }.onFailure { sendErr = errText(it, store.t("stopFailed")) } } }
    fun closeSearch() { searchJumpJob?.cancel(); searchJumpJob = null; searchActive = false; searchQuery = ""; searchRawHits = emptyList(); searchStatus = ChatSearchStatus.Idle; searchCurrent = -1; searchListVisible = true; flashEntryId = null; scope.launch { flashAlpha.snapTo(0f) }; focusManager.clearFocus() }
    fun jumpToMessageById(targetId: String) {
        val cleanId = targetId.trim()
        if (cleanId.isEmpty()) return
        val localIdx = currentEntryIndexById[cleanId]
        if (localIdx == null && !store.serverSupportsMessagePagination) return
        haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
        jumpToLatestJob?.cancel(); jumpToLatestJob = null; isJumpingToLatest = false; isPinnedToBottom = false; hasUserScrolledAway = true; searchJumpJob?.cancel()
        searchJumpJob = scope.launch {
            var resolvedIdx = currentEntryIndexById[cleanId]
            if (resolvedIdx == null) {
                val loaded = store.loadMessagesAround(botId = botId, messageId = cleanId)
                if (!loaded) {
                    store.showToast(store.t("chatMessageNotFound"))
                    return@launch
                }
                resolvedIdx = withTimeoutOrNull(1500L) {
                    snapshotFlow { currentEntryIndexById[cleanId] }.first { it != null }
                }
            }
            val entryIdx = resolvedIdx ?: return@launch
            val entriesSnap = currentTimelineEntries
            val entry = entriesSnap.getOrNull(entryIdx) ?: return@launch
            val segTarget = currentSegmentIndex.targetByMessageId[cleanId]
                ?: currentSegmentIndex.targetByEntryId[entry.id]
            val lazyIdx = segTarget?.lazyIndex ?: run {
                val live = if (bot?.compacting == true) null else store.liveTurns[botId]
                val liveIdx = when {
                    live != null -> findLiveTurnInsertIndex(entries = entriesSnap, sessionId = live.sessionId, turn = live.turn, queuedCount = 0, liveStartedAtMs = live.startedAt, afterMessageId = live.afterMessageId, deterministicAnchor = store.serverSupportsLiveTurnAnchor)
                    else -> null
                }
                lazyIndexForEntry(entryIdx, liveIdx, entriesSnap.size, topOffset = currentTopHeaderOffset)
            }
            didInitialScroll = true
            isProgrammaticScroll = true
            try {
                var expanded = false
                if (segTarget?.bundleId != null && expandedBgActivityIds[segTarget.bundleId] != true) {
                    expandedBgActivityIds[segTarget.bundleId] = true
                    expanded = true
                }
                if (segTarget?.collabId != null && expandedCollabIds[segTarget.collabId] != true) {
                    expandedCollabIds[segTarget.collabId] = true
                    expanded = true
                }
                if (entry is TimelineEntry.Message && entry.msg.role == "agent_reply" && store.expandedReplyKeys[entry.msg.id] != true) {
                    store.expandedReplyKeys[entry.msg.id] = true
                    expanded = true
                }
                flashEntryId = entry.id
                flashAlpha.snapTo(0f)
                if (localIdx == null) {
                    runCatching { listState.scrollToItem(lazyIdx) }
                } else {
                    runCatching { listState.animateScrollToItem(lazyIdx) }
                }
                if (expanded) delay(240) else withFrameNanos { }
                val info = listState.layoutInfo
                info.visibleItemsInfo.firstOrNull { it.index == lazyIdx }?.let { item ->
                    val visibleEnd = info.viewportEndOffset - composerHeightPx
                    val visibleHeight = (visibleEnd - info.viewportStartOffset).coerceAtLeast(1)
                    val targetTop = if (item.size >= visibleHeight) {
                        info.viewportStartOffset + 12
                    } else {
                        info.viewportStartOffset + (visibleHeight - item.size) / 2
                    }
                    val delta = item.offset - targetTop
                    if (kotlin.math.abs(delta) > 8) {
                        runCatching { listState.animateScrollBy(delta.toFloat()) }
                    }
                }
            } finally {
                isProgrammaticScroll = false
            }
            flashAlpha.snapTo(1f)
            flashAlpha.animateTo(0f, tween(durationMillis = 1600, easing = LinearEasing))
        }
    }
    fun jumpToHit(i: Int) {
        val target = searchHits.getOrNull(i) ?: return
        if (!target.loaded && !allowRemoteSearchJump) return
        searchCurrent = i
        searchListVisible = false
        focusManager.clearFocus()
        jumpToMessageById(target.hit.messageId)
    }
    fun stepSearch(older: Boolean) { val next = stepHit(searchHits, searchCurrent, older, allowRemoteJump = allowRemoteSearchJump); if (next >= 0) jumpToHit(next) }
    fun jumpToLatest() {
        haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
        searchJumpJob?.cancel(); searchJumpJob = null; jumpToLatestJob?.cancel()
        isJumpingToLatest = true; isPinnedToBottom = true; hasUserScrolledAway = false; newBaseline = null
        val detached = messageWindow.hasMoreAfter
        jumpToLatestJob = scope.launch {
            try {
                if (detached) {
                    store.jumpBackToLatestWindow(botId)
                    withFrameNanos { }
                    val last = listState.layoutInfo.totalItemsCount - 1
                    if (last >= 0) runCatching { listState.scrollToItem(last) }
                    withFrameNanos { }
                    val settled = listState.layoutInfo.totalItemsCount - 1
                    if (settled >= 0 && listState.canScrollForward) runCatching { listState.scrollToItem(settled) }
                } else {
                    val last = listState.layoutInfo.totalItemsCount - 1
                    if (last >= 0) runCatching { listState.animateScrollToItem(last) }
                }
            } finally {
                isJumpingToLatest = false
            }
        }
    }
    LaunchedEffect(botId, scrollRequest?.seq, store.isConnected) {
        val req = scrollRequest?.takeIf { it.botId == botId && it.position == "message" && !it.targetMessageId.isNullOrBlank() } ?: return@LaunchedEffect
        if (req.seq == lastHandledMessageScrollSeq) return@LaunchedEffect
        if (!store.isConnected && currentEntryIndexById[req.targetMessageId] == null) return@LaunchedEffect
        lastHandledMessageScrollSeq = req.seq
        didInitialScroll = true
        jumpToMessageById(req.targetMessageId!!)
    }
    BackHandler(enabled = searchActive && isLayerActive) { closeSearch() }
    var imageGallery by remember(botId) { mutableStateOf<ImageGalleryPresentation?>(null) }
    fun openChatImageGallery(media: MessageMedia) {
        val fallback = store.t("imageAltFallback")
        val allowForward = store.bots.size > 1
        val orderedMessages = orderMessagesForDisplay(messages)
        val gallery = buildChatImageGallery(orderedMessages, allowForward = allowForward, fallbackName = fallback)
        val forwardCb: ((String) -> Unit)? = if (allowForward) {
            { msgId -> orderedMessages.firstOrNull { it.id == msgId }?.takeIf { it.isForwardable }?.let { forwardRequest = listOf(it) to false } }
        } else {
            null
        }
        val idx = findGalleryIndexByMedia(gallery, media)
        if (idx >= 0) {
            imageGallery = ImageGalleryPresentation(items = gallery, initialIndex = idx, onForwardMessage = forwardCb)
        } else {
            imageGallery = ImageGalleryPresentation(
                items = listOf(galleryItemFromMedia(media, fallbackName = fallback)),
                initialIndex = 0,
                onForwardMessage = null,
            )
        }
    }
    fun openChatMarkdownImage(rawUrl: String, alt: String) {
        val fallback = store.t("imageAltFallback")
        val allowForward = store.bots.size > 1
        val orderedMessages = orderMessagesForDisplay(messages)
        val gallery = buildChatImageGallery(orderedMessages, allowForward = allowForward, fallbackName = fallback)
        val forwardCb: ((String) -> Unit)? = if (allowForward) {
            { msgId -> orderedMessages.firstOrNull { it.id == msgId }?.takeIf { it.isForwardable }?.let { forwardRequest = listOf(it) to false } }
        } else {
            null
        }
        val idx = findGalleryIndexByUrl(gallery, rawUrl)
        if (idx >= 0) {
            imageGallery = ImageGalleryPresentation(items = gallery, initialIndex = idx, onForwardMessage = forwardCb)
        } else {
            val requiresAuth = rawUrl.startsWith("/")
            imageGallery = ImageGalleryPresentation(
                items = listOf(
                    ImageGalleryItem(
                        id = "md:chat:$rawUrl",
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
                openChatImageGallery(media)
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
                    cancelAndCleanupPendingAttachment(scope, store, botId, target)
                    pendingAttachments.removeAll { it.id == target.id }
                    dismissedForText = merged
                    textFieldState.setTextAndPlaceCursorAtEnd(merged)
                },
                onRemoveStaged = { target ->
                    cancelAndCleanupPendingAttachment(scope, store, botId, target)
                    pendingAttachments.removeAll { it.id == target.id }
                },
                onDismiss = { previewStagedAttachmentId = null },
            )
        } else {
            previewStagedAttachmentId = null
        }
    }
    val markdownFileLinkHandler: (String) -> Unit = remember(botId, bot?.workspace, onOpenStageRef, context) { { rawHref -> when (val resolved = WorkspaceLinkResolver.resolve(rawHref, botId, bot?.workspace)) { is ResolvedWorkspaceLink.File -> onOpenStageRef(botId, StageRef(id = "file:${resolved.relPath}", kind = "file", title = resolved.relPath.substringAfterLast('/').ifEmpty { resolved.relPath }, subtitle = resolved.relPath, path = resolved.relPath)); is ResolvedWorkspaceLink.Files -> onOpenStageRef(botId, StageRef(id = "files", kind = "files", title = resolved.relPath.substringAfterLast('/').ifEmpty { store.t("stageFilesTab") }, subtitle = resolved.relPath.ifEmpty { null }, path = resolved.relPath.ifEmpty { null })); is ResolvedWorkspaceLink.UnmappedFile -> { copyToClipboard(context, resolved.path); android.widget.Toast.makeText(context, store.t("filePathCopied"), android.widget.Toast.LENGTH_SHORT).show() }; null -> Unit } } }
    val markdownLoopbackLinkHandler: (String, MarkdownMessageContext) -> Unit = remember(store, botId, onOpenStageRef, scope) { { rawHref, msgCtx -> scope.launch { val tab = store.resolveLoopbackBrowserTab(rawHref = rawHref, botId = botId, messageRole = msgCtx.role, messageOriginHost = msgCtx.originHost); if (tab != null) { onOpenStageRef(botId, StageRef(id = tab.id, kind = "browser", title = tab.title, subtitle = tab.subtitle, path = tab.path, url = tab.url, target = tab.target)) } } } }
    val currentOpenChatMarkdownImage by rememberUpdatedState(::openChatMarkdownImage)
    val markdownImageHandler: (String, String) -> Unit = remember(botId) { { rawUrl, alt -> currentOpenChatMarkdownImage(rawUrl, alt) } }
    CompositionLocalProvider(LocalMarkdownFileLinkHandler provides markdownFileLinkHandler, LocalMarkdownLoopbackLinkHandler provides markdownLoopbackLinkHandler, LocalMarkdownImagePreviewHandler provides markdownImageHandler, LocalMarkdownMediaStore provides store) {
    collabPeerId?.let { peerId -> val collabSheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
        ModalBottomSheet(onDismissRequest = { collabPeerId = null }, sheetState = collabSheetState, containerColor = if (p.dark) p.card else p.page) {
            CollabSheetView(
                store = store,
                botId = botId,
                peerId = peerId,
                onClose = { scope.launch { runCatching { collabSheetState.hide() }; collabPeerId = null } },
                onOpenMediaInStage = { media ->
                    scope.launch { runCatching { collabSheetState.hide() }; collabPeerId = null }
                    val displayName = media.name?.trim()?.takeIf { it.isNotEmpty() } ?: media.id
                    onOpenStageRef(botId, StageRef(id = "media:${media.id}", kind = "file", title = displayName, subtitle = media.size?.takeIf { it > 0L }?.let { ai.pebble.android.data.formatByteSize(it, includeGb = false) }, path = displayName, url = media.url))
                },
            )
        }
    }
    val topBarScrollBehavior = TopAppBarDefaults.pinnedScrollBehavior(); val canScrollBackward by remember(listState) { derivedStateOf { listState.canScrollBackward } }
    LaunchedEffect(botId, canScrollBackward) { if (!canScrollBackward) { topBarScrollBehavior.state.contentOffset = 0f } }
    Column(modifier = Modifier .fillMaxSize() .background(p.page) .then(if (!inDesktopSidebar) Modifier.nestedScroll(topBarScrollBehavior.nestedScrollConnection) else Modifier)) {
        if (!inDesktopSidebar || showSidebarHeader) {
            AnimatedContent(targetState = searchActive && !inDesktopSidebar, transitionSpec = { fadeIn(tween(160)) togetherWith fadeOut(tween(120)) }, label = "chatTopBar") { searching ->
                if (searching) {
                    ChatSearchTopBar(
                        store = store,
                        query = searchQuery,
                        onQueryChange = { searchQuery = it; searchListVisible = true },
                        position = if (searchStatus == ChatSearchStatus.Done && searchHits.isNotEmpty()) searchPosition else null,
                        canStep = searchPosition.total > 0,
                        onOlder = { stepSearch(older = true) },
                        onNewer = { stepSearch(older = false) },
                        onSubmit = { stepSearch(older = true) },
                        onFieldFocused = { if (searchQuery.isNotBlank()) searchListVisible = true },
                        onClose = ::closeSearch,
                        scrollBehavior = topBarScrollBehavior,
                    )
                } else { ChatTopBar(store = store, botId = botId, bot = bot, index = index, botName = botName, compact = compact, inDesktopSidebar = inDesktopSidebar, onBack = onBack, onOpenDesktop = onOpenDesktop, onOpenStage = onOpenStage, hasUnreadLatestStage = hasUnreadLatestStage, onToggleDetail = onToggleDetail, onOpenBotInfo = onOpenBotInfo, onSelectBot = onSelectBot, onCloseSidebar = onCloseSidebar, scrollBehavior = if (inDesktopSidebar) null else topBarScrollBehavior, onOpenSearch = if (inDesktopSidebar) null else ({ searchActive = true; searchListVisible = true })) }
            }
        }
        ChatStatusBanners(store = store, pal = pal, botId = botId, compact = compact, inDesktopSidebar = inDesktopSidebar, onOpenDesktop = onOpenDesktop, onOpenSystemAlert = onOpenSystemAlert); var dragTargeted by remember(botId) { mutableStateOf(false) }; val dropActivity = remember(context) { context.findActivity() }
        val dndTarget = rememberChatDropTarget(
            key = botId,
            activity = dropActivity,
            onTargetedChange = { dragTargeted = it },
            onDropUris = { uris, permissions -> enqueueAttachmentUris(scope = scope, context = context, store = store, botId = botId, uris = uris, forceImage = false, pendingAttachments = pendingAttachments, textFieldState = textFieldState, dropPermissions = permissions) },
            onDropText = { txt -> if (shouldConvertPastedText(txt, textFieldState.text.length)) { enqueuePastedTextAttachment(scope = scope, store = store, botId = botId, text = txt, pendingAttachments = pendingAttachments, onError = { sendErr = it }) } else { insertTextAtCursor(textFieldState, txt) } },
            currentDraftKey = draftKey,
            currentBotId = botId,
            onDropComposerImage = { payload -> store.moveComposerImageAttachment(payload, botId) },
        )
        Box(modifier = Modifier.weight(1f).fillMaxWidth().windowInsetsPadding(WindowInsets.ime.union(WindowInsets.navigationBars)).dragAndDropTarget(shouldStartDragAndDrop = { event -> shouldAcceptChatDrop(event = event, currentDraftKey = draftKey, currentBotId = botId, allowComposerImageTransfer = true) }, target = dndTarget)) {
            val bottomPad = if (composerHeightPx > 0) { with(density) { composerHeightPx.toDp() }.coerceAtLeast(128.dp) + 16.dp } else { 128.dp }
            val canUseTerminal = store.supports("stage.terminal")
            LaunchedEffect(canUseTerminal) { if (canUseTerminal) runCatching { store.refreshTerminalTargets() } }
            val runCodeBlockHandler: RunCodeBlockHandler? = remember(store, botId, canUseTerminal, onOpenStageRef, scope, store.terminalTargets) { if (canUseTerminal) { RunCodeBlockHandler(targets = store.terminalTargets) { code, target -> scope.launch { try { val term = store.api.runTerminalCommand(botId, code, target = target); store.terminalsById[term.id] = term; onOpenStageRef(botId, StageRef(id = "terminal:${term.id}", kind = "terminal", title = term.title.ifBlank { store.t("stageTerminalTab") }, target = term.target, terminalId = term.id)) } catch (e: Exception) { store.showToast(ai.pebble.android.data.errText(e, store.t("terminalCreateFailed"))) } } } } else { null } }
            val onCollabClickMemo = remember(botId) { { peerId: String -> if (peerId.isNotEmpty()) collabPeerId = peerId } }
            val onPreviewMediaMemo = remember(botId) { { media: MessageMedia -> previewMedia = media } }
            val onOpenStageRefMemo = remember(botId, onOpenStageRef) { { ref: StageRef -> onOpenStageRef(botId, ref) } }
            val onReplyMessageMemo = remember(botId, botName, store, draftKey) { { target: ai.pebble.android.data.ChatMessage, quote: String? -> store.setChatDraftPendingForward(draftKey, null); replyingTo = buildMessageReplyTarget(target, botName, store, quote) } }
            BackHandler(enabled = multiSelectMode) {
                multiSelectMode = false
                selectedMessageIds = emptySet()
            }
            val selectedMessagesChronological = remember(multiSelectMode, selectedMessageIds, messages) {
                if (!multiSelectMode || selectedMessageIds.isEmpty()) emptyList()
                else orderMessagesForDisplay(messages).filter { it.id in selectedMessageIds && it.isForwardable }
            }
            val onForwardMessageMemo: ((ai.pebble.android.data.ChatMessage) -> Unit)? = remember(botId, store.bots.size) { if (store.bots.size > 1) { { target: ai.pebble.android.data.ChatMessage -> if (target.isForwardable) { forwardRequest = listOf(target) to false } } } else { null } }
            val onStartMultiSelectMemo: (ai.pebble.android.data.ChatMessage) -> Unit = remember(botId) {
                { target: ai.pebble.android.data.ChatMessage ->
                    if (target.isForwardable) {
                        multiSelectMode = true
                        selectedMessageIds = setOf(target.id)
                    }
                }
            }
            val onOpenMergedForwardMemo: (ai.pebble.android.data.ChatMessage) -> Unit = remember(botId) {
                { target: ai.pebble.android.data.ChatMessage -> mergedDetailMessage = target }
            }
            val onToggleSelectMessageMemo: (ai.pebble.android.data.ChatMessage) -> Unit = remember(botId, store) {
                { target: ai.pebble.android.data.ChatMessage ->
                    if (target.isForwardable) {
                        val (next, hitLimit) = toggleMultiSelectItem(selectedMessageIds, target.id, MAX_MULTI_SELECT_MESSAGES)
                        selectedMessageIds = next
                        if (hitLimit) {
                            store.showToast(store.t("msgMultiSelectLimit", mapOf("max" to MAX_MULTI_SELECT_MESSAGES)))
                        }
                    }
                }
            }
            val onSelectTextMessageMemo = remember(botId) { { target: ai.pebble.android.data.ChatMessage -> selectTextMessage = target } }
            val onRetryFailedMessageMemo = remember(store, botId) { { target: ai.pebble.android.data.ChatMessage -> val cid = target.clientMsgId?.takeIf { it.isNotBlank() } ?: target.id.removePrefix("local_"); if (cid.isNotBlank()) store.retryFailedMessage(botId, cid) } }
            val onDeleteFailedMessageMemo = remember(store, botId) { { target: ai.pebble.android.data.ChatMessage -> val cid = target.clientMsgId?.takeIf { it.isNotBlank() } ?: target.id.removePrefix("local_"); if (cid.isNotBlank()) store.deleteFailedMessage(botId, cid) } }
            val highlightAlphaMemo = remember(flashAlpha) { { flashAlpha.value } }
            val onLayoutSettledMemo = remember(botId) { { layoutSettledSeq += 1 } }
            val onQueueErrorMemo = remember(botId) { { err: String -> sendErr = err } }
            val onDismissKeyboardMemo = remember(focusManager) { { focusManager.clearFocus() } }
            val currentJumpToMessage by rememberUpdatedState<(String) -> Unit>(::jumpToMessageById)
            val onJumpToMessageMemo = remember(botId) { { targetId: String -> currentJumpToMessage(targetId) } }
            androidx.compose.runtime.CompositionLocalProvider(LocalRunCodeBlock provides runCodeBlockHandler) {
                ChatMessageList(store = store, botId = botId, bot = bot, index = index, botName = botName, pal = pal, inDesktopSidebar = inDesktopSidebar, compact = compact, listState = listState, timelineEntries = timelineEntries, botApprovals = botApprovals, botQuestions = botQuestions, botSecrets = botSecrets, sendErr = sendErr, isEmptyMessages = timelineEntries.isEmpty(), isSyncingMessages = isSyncingMessages, showSyncIndicator = showSyncIndicator, isLoadingOlder = messageWindow.loadingOlder, isLoadingNewer = messageWindow.loadingNewer, unreadDividerEntryId = unreadDividerEntryId, onCollabClick = onCollabClickMemo, onPreviewMedia = onPreviewMediaMemo, onOpenStageRef = onOpenStageRefMemo, onOpenDesktop = onOpenDesktop, onReplyMessage = onReplyMessageMemo, onForwardMessage = onForwardMessageMemo, onStartMultiSelect = onStartMultiSelectMemo, onOpenMergedForward = onOpenMergedForwardMemo, multiSelectMode = multiSelectMode, selectedMessageIds = selectedMessageIds, onToggleSelectMessage = onToggleSelectMessageMemo, onSelectTextMessage = onSelectTextMessageMemo, onJumpToMessage = onJumpToMessageMemo, onRetryFailedMessage = onRetryFailedMessageMemo, onDeleteFailedMessage = onDeleteFailedMessageMemo, onDismissKeyboard = onDismissKeyboardMemo, highlightEntryId = flashEntryId, highlightAlpha = highlightAlphaMemo, bottomContentPadding = bottomPad, onLayoutSettled = onLayoutSettledMemo, onQueueError = onQueueErrorMemo, streamPlan = streamPlan, expandedCollabIds = expandedCollabIds, expandedBgActivityIds = expandedBgActivityIds)
            }
            if (multiSelectMode) {
                ChatMultiSelectActionBar(
                    store = store,
                    selectedCount = selectedMessagesChronological.size,
                    canForward = store.bots.size > 1,
                    accentColor = pal.accent,
                    accentTextColor = pal.onAccent,
                    compact = compact,
                    inDesktopSidebar = inDesktopSidebar,
                    onCancel = {
                        multiSelectMode = false
                        selectedMessageIds = emptySet()
                    },
                    onCopy = {
                        if (selectedMessagesChronological.isNotEmpty()) {
                            val copiedText = formatSelectedMessagesForCopy(
                                messages = selectedMessagesChronological,
                                botName = botName,
                                youLabel = store.t("msgSenderYou"),
                                attachmentFallback = store.t("msgForwardAttachmentOnly"),
                            )
                            if (copiedText.isNotEmpty()) {
                                copyToClipboard(context, copiedText)
                                store.showToast(store.t("msgMultiCopied", mapOf("count" to selectedMessagesChronological.size)))
                            }
                            multiSelectMode = false
                            selectedMessageIds = emptySet()
                        }
                    },
                    onForward = {
                        if (selectedMessagesChronological.isNotEmpty() && store.bots.size > 1) {
                            forwardRequest = selectedMessagesChronological to true
                        }
                    },
                    onHeightPxChanged = { h -> if (h > 0 && h != composerHeightPx) { composerHeightPx = h } },
                    modifier = Modifier.align(Alignment.BottomCenter),
                )
            } else {
            ChatComposer(
                store = store,
                botId = botId,
                bot = bot,
                botName = botName,
                pal = pal,
                compact = compact,
                inDesktopSidebar = inDesktopSidebar,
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
                onRemoveAttachment = { id -> val target = pendingAttachments.firstOrNull { it.id == id }; cancelAndCleanupPendingAttachment(scope, store, botId, target); if (target?.isImage == true) { val imgIdx = pendingAttachments.filter { it.isImage }.indexOfFirst { it.id == id } + 1; if (imgIdx > 0) { val updated = removeImageTokenFromDraft(textFieldState.text.toString(), imgIdx); textFieldState.setTextAndPlaceCursorAtEnd(updated) } }; pendingAttachments.removeAll { it.id == id } },
                onRetryAttachment = { id -> retryPendingAttachmentUpload(scope, store, botId, id, pendingAttachments) },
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
                                cancelAndCleanupPendingAttachment(scope, store, botId, target)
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
                uploadBotId = botId,
                onPickPhotos = { photoPicker.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageOnly)) },
                onPickFiles = { filePicker.launch(arrayOf("*/*")) },
                onAttachImages = { uris -> enqueueAttachmentUris(scope = scope, context = context, store = store, botId = botId, uris = uris, forceImage = true, pendingAttachments = pendingAttachments, textFieldState = textFieldState) },
                onInterrupt = ::interrupt,
                onSubmit = { mode -> submit(mode) },
                onError = { sendErr = it },
                topDock = if (!inDesktopSidebar) {
                    {
                        BotChatTaskStrip(
                            store = store,
                            botId = botId,
                            pal = pal,
                            onSelectTask = { task -> onOpenStageRef(botId, StageRef(id = "task:${task.id}", kind = "task", taskId = task.id, title = task.displayTitle)) },
                            onSelectRipple = { ripple -> onOpenStageRef(botId, StageRef(id = "ripple:${ripple.id}", kind = "ripple", rippleId = ripple.id, title = ripple.displayTitle)) },
                            onOpenDesktop = onOpenDesktop,
                        )
                    }
                } else null,
                onPasteUris = { uris -> enqueueAttachmentUris(scope = scope, context = context, store = store, botId = botId, uris = uris, forceImage = false, pendingAttachments = pendingAttachments, textFieldState = textFieldState) },
                onPasteLongText = { pasted -> enqueuePastedTextAttachment(scope = scope, store = store, botId = botId, text = pasted, pendingAttachments = pendingAttachments, onError = { sendErr = it }) },
                onPreviewAttachment = { att -> previewStagedAttachmentId = att.id },
                showContextRing = true,
                onHeightPxChanged = { h -> if (h > 0 && h != composerHeightPx) { composerHeightPx = h } },
                replyTo = if (pendingForward != null) null else replyingTo,
                onCancelReply = { replyingTo = null },
                pendingForward = pendingForward,
                onCancelForward = { store.setChatDraftPendingForward(draftKey, null) },
                allowComposerPrediction = true,
                onOpenModelsSettings = onOpenModelsSettings,
            )
            }
            val searchOverlayVisible = searchActive && searchListVisible && searchQuery.isNotBlank(); val jumpBottomOffset by animateDpAsState(targetValue = with(density) { composerHeightPx.toDp() } + 4.dp, animationSpec = tween(durationMillis = 160), label = "jumpBtnOffset"); JumpToLatestButton(store = store, visible = didInitialScroll && !searchOverlayVisible && !isJumpingToLatest && (messageWindow.hasMoreAfter || shouldShowJumpToLatest(entriesBelow, newCount)), count = newCount, onClick = ::jumpToLatest, modifier = Modifier .align(Alignment.BottomEnd) .padding(end = chatHorizontalPadding(compact = compact, inDesktopSidebar = inDesktopSidebar), bottom = jumpBottomOffset))
            androidx.compose.animation.AnimatedVisibility(visible = searchOverlayVisible, enter = fadeIn(tween(150)), exit = fadeOut(tween(120))) { ChatSearchResults(store = store, botName = botName, query = searchQuery.trim(), status = searchStatus, hits = searchHits, current = searchCurrent, allowRemoteJump = allowRemoteSearchJump, onSelect = ::jumpToHit) }
            ChatDropOverlay(visible = dragTargeted, hint = store.t("dropFilesHint"), accent = pal.accent)
        }
    }
    selectTextMessage?.let { targetMsg -> MessageSelectTextSheet(
            store = store,
            message = targetMsg,
            onQuote = { selected -> store.setChatDraftPendingForward(draftKey, null); replyingTo = buildMessageReplyTarget(targetMsg, botName, store, selected) },
            onCopy = { raw -> copyToClipboard(context, raw); store.showToast(store.t("copied")) },
            onDismiss = { selectTextMessage = null },
        )
    }
    forwardRequest?.let { (targetMsgs, isMerged) ->
        MessageForwardSheet(
            store = store,
            sourceBotId = botId,
            sourceBotName = botName,
            messages = targetMsgs,
            merged = isMerged,
            onDismiss = { forwardRequest = null },
            onSelectTarget = { targetBot ->
                val pending = if (isMerged) {
                    buildMergedPendingForward(
                        sourceBotId = botId,
                        sourceBotName = botName,
                        messages = targetMsgs,
                        youLabel = store.t("msgSenderYou"),
                        attachmentFallback = store.t("msgForwardAttachmentOnly"),
                    )
                } else {
                    buildPendingForward(botId, botName, targetMsgs.first())
                }
                store.setChatDraftPendingForward(botDraftKey(targetBot.id), pending)
                forwardRequest = null
                multiSelectMode = false
                selectedMessageIds = emptySet()
                onSelectBot?.invoke(targetBot.id)
            },
        )
    }
    mergedDetailMessage?.let { detailMsg ->
        MergedForwardDetailSheet(
            store = store,
            message = detailMsg,
            onPreviewMedia = { media -> previewMedia = media },
            onOpenStageRef = { ref -> onOpenStageRef(botId, ref) },
            onDismiss = { mergedDetailMessage = null },
        )
    }
    }
}

@Composable
private fun ChatImeScrollFollower(
    botId: String,
    listState: LazyListState,
    didInitialScroll: Boolean,
    isPinnedToBottom: Boolean,
    isJumpingToLatest: Boolean,
    onProgrammaticScroll: (Boolean) -> Unit,
) {
    val density = LocalDensity.current
    val imeBottomPx = WindowInsets.ime.getBottom(density)
    val latestImeBottomPx by rememberUpdatedState(imeBottomPx)
    val latestDidInitial by rememberUpdatedState(didInitialScroll)
    val latestPinned by rememberUpdatedState(isPinnedToBottom)
    val latestJumping by rememberUpdatedState(isJumpingToLatest)
    val latestOnProg by rememberUpdatedState(onProgrammaticScroll)
    LaunchedEffect(botId, listState) {
        var prev = latestImeBottomPx
        snapshotFlow { latestImeBottomPx }.collect { next ->
            val old = prev
            prev = next
            if (!latestDidInitial) return@collect
            if (shouldFollowImeInsetChange(
                    prevImeBottomPx = old,
                    nextImeBottomPx = next,
                    isPinnedToBottom = latestPinned,
                    isUserScrolling = listState.isScrollInProgress,
                    isJumpingToLatest = latestJumping,
                )
            ) {
                val itemCount = listState.layoutInfo.totalItemsCount
                if (itemCount > 0) {
                    latestOnProg(true)
                    try {
                        runCatching { listState.scrollToItem(itemCount - 1) }
                    } finally {
                        latestOnProg(false)
                    }
                }
            }
        }
    }
}
