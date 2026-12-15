package ai.pebble.android.ui.chat

import androidx.activity.compose.BackHandler
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.LinearEasing
import androidx.compose.animation.core.animateDpAsState
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.gestures.animateScrollBy
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.snapshotFlow
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Alignment
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalHapticFeedback
import ai.pebble.android.data.HistoryHit
import ai.pebble.android.data.botDraftKey
import ai.pebble.android.data.chatDraftSyncToken
import ai.pebble.android.data.getChatDraft
import ai.pebble.android.data.getChatDraftAttachments
import ai.pebble.android.data.setChatDraft
import ai.pebble.android.data.setChatDraftAttachments
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Job
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.draganddrop.dragAndDropTarget
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.ime
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.union
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.text.input.TextFieldState
import androidx.compose.foundation.text.input.setTextAndPlaceCursorAtEnd
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.draganddrop.mimeTypes
import androidx.compose.ui.draganddrop.toAndroidDragEvent
import androidx.compose.ui.input.nestedscroll.nestedScroll
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.ConnState
import ai.pebble.android.data.MentionCandidate
import ai.pebble.android.data.MessageMedia
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.PendingAttachment
import ai.pebble.android.data.SlashCommandItem
import ai.pebble.android.data.StageRef
import ai.pebble.android.data.errText
import ai.pebble.android.data.resolveLoopbackBrowserTab
import ai.pebble.android.ui.nav.ChatScrollRequest
import ai.pebble.android.ui.theme.LocalIsLifecycleStarted
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.copyToClipboard
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

@OptIn(ExperimentalMaterial3Api::class, ExperimentalFoundationApi::class)
@Composable
fun ChatScreen(
    store: PebbleStore,
    botId: String,
    compact: Boolean,
    inDesktopSidebar: Boolean = false,
    showSidebarHeader: Boolean = true,
    onBack: (() -> Unit)? = null,
    onOpenDesktop: (String, String?) -> Unit = { _, _ -> },
    onOpenStage: (String) -> Unit = {},
    onOpenStageRef: (String, StageRef) -> Unit = { _, _ -> },
    hasUnreadLatestStage: Boolean = false,
    onToggleDetail: (() -> Unit)? = null,
    onOpenBotInfo: (() -> Unit)? = null,
    onSelectBot: ((String) -> Unit)? = null,
    onCloseSidebar: (() -> Unit)? = null,
    scrollRequest: ChatScrollRequest? = null,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val density = LocalDensity.current
    val scope = rememberCoroutineScope()
    val listState = remember(botId) {
        val startIdx = if (scrollRequest?.botId == botId && scrollRequest.position == "top") {
            0
        } else {
            (store.msgs[botId]?.size ?: 0).coerceAtLeast(0)
        }
        LazyListState(firstVisibleItemIndex = startIdx)
    }
    var didInitialScroll by remember(botId) { mutableStateOf(false) }
    var replyingTo by remember(botId) { mutableStateOf<ai.pebble.android.data.MessageReplyTo?>(null) }
    var selectTextMessage by remember(botId) { mutableStateOf<ai.pebble.android.data.ChatMessage?>(null) }
    var isPinnedToBottom by remember(botId) { mutableStateOf(true) }
    var hasUserScrolledAway by remember(botId) { mutableStateOf(false) }
    var isProgrammaticScroll by remember(botId) { mutableStateOf(false) }
    var userSendSeq by remember(botId) { mutableStateOf(0) }
    var lastHandledSendSeq by remember(botId) { mutableStateOf(0) }
    var lastHandledMsgId by remember(botId) { mutableStateOf<String?>(null) }
    var lastHandledSyncSeq by remember(botId) { mutableIntStateOf(store.messageSyncSeq[botId] ?: 0) }
    var layoutSettledSeq by remember(botId) { mutableStateOf(0) }
    var composerHeightPx by remember(botId) { mutableStateOf(0) }
    var showSyncIndicator by remember(botId) { mutableStateOf(false) }

    val draftKey = botDraftKey(botId)
    val textFieldState = remember(draftKey) { TextFieldState(initialText = store.getChatDraft(draftKey)) }
    var sending by remember(botId) { mutableStateOf(false) }
    var sendErr by remember(botId) { mutableStateOf("") }
    var collabPeerId by remember(botId) { mutableStateOf<String?>(null) }
    var previewMedia by remember(botId) { mutableStateOf<MessageMedia?>(null) }
    var commands by remember(botId) { mutableStateOf<List<SlashCommandItem>>(store.cachedCommands(botId)) }
    val activeChatOwner = remember { Any() }
    var mentions by remember(botId) { mutableStateOf<List<MentionCandidate>>(emptyList()) }
    var dismissedForText by remember(botId) { mutableStateOf<String?>(null) }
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

    val index = store.bots.indexOfFirst { it.id == botId }
    val bot = if (index >= 0) store.bots[index] else null
    val botName = bot?.displayName ?: botId
    val pal = p.bot(botId, index, bot?.color)
    val messages = store.msgs[botId].orEmpty()
    val botApprovals = remember(store.approvals, botId) { store.approvals.filter { it.botId == botId } }
    val botQuestions = remember(store.questions, botId) { store.questions.filter { it.botId == botId } }
    val botSecrets = remember(store.secrets, botId) { store.secrets.filter { it.botId == botId } }
    val isInputBlank by remember(textFieldState) {
        derivedStateOf { textFieldState.text.isBlank() }
    }
    val showStop = (bot?.isBusy == true) && isInputBlank && pendingAttachments.isEmpty()

    val showContextStats = store.showContextStatsInChatFor(botId, bot?.sessionContext)
    val timelineEntries = remember(messages, showContextStats, store.langRevision) {
        buildTimelineEntries(messages, showContextStats)
    }

    val haptic = LocalHapticFeedback.current
    val focusManager = LocalFocusManager.current

    // In-chat search.
    var searchActive by remember(botId) { mutableStateOf(false) }
    var searchQuery by remember(botId) { mutableStateOf("") }
    var searchStatus by remember(botId) { mutableStateOf<ChatSearchStatus>(ChatSearchStatus.Idle) }
    var searchRawHits by remember(botId) { mutableStateOf<List<HistoryHit>>(emptyList()) }
    var searchCurrent by remember(botId) { mutableIntStateOf(-1) }
    var searchListVisible by remember(botId) { mutableStateOf(true) }
    var flashEntryId by remember(botId) { mutableStateOf<String?>(null) }
    val flashAlpha = remember(botId) { Animatable(0f) }
    var searchJumpJob by remember(botId) { mutableStateOf<Job?>(null) }
    var jumpToLatestJob by remember(botId) { mutableStateOf<Job?>(null) }
    var isJumpingToLatest by remember(botId) { mutableStateOf(false) }
    val entryIndexById = remember(timelineEntries) { timelineIndexByMessageId(timelineEntries) }
    val searchHits = remember(searchRawHits, entryIndexById) { annotateHits(searchRawHits, entryIndexById) }
    val searchPosition = remember(searchHits, searchCurrent) { hitPosition(searchHits, searchCurrent) }

    LaunchedEffect(botId, searchActive, searchQuery) {
        val q = searchQuery.trim()
        searchCurrent = -1
        if (!searchActive || q.isEmpty()) {
            searchRawHits = emptyList()
            searchStatus = ChatSearchStatus.Idle
            return@LaunchedEffect
        }
        searchStatus = ChatSearchStatus.Loading
        delay(CHAT_SEARCH_DEBOUNCE_MS)
        try {
            val hits = store.searchHistory(botId, q)
            searchRawHits = hits
            searchStatus = ChatSearchStatus.Done
        } catch (e: CancellationException) {
            throw e
        } catch (_: Throwable) {
            searchRawHits = emptyList()
            searchStatus = ChatSearchStatus.Failed
        }
    }

    // Jump to latest.
    val entryIndexByKey = remember(timelineEntries) {
        HashMap<String, Int>(timelineEntries.size * 2).apply { timelineEntries.forEachIndexed { i, e -> put(e.id, i) } }
    }
    val lastEntryIndex = timelineEntries.lastIndex
    val jumpPxThreshold = with(density) { 200.dp.toPx() }.toInt()
    val entriesBelow by remember(listState, entryIndexByKey, lastEntryIndex, composerHeightPx, jumpPxThreshold) {
        derivedStateOf {
            val layout = listState.layoutInfo
            val base = entriesBelowViewport(
                visibleKeys = layout.visibleItemsInfo.map { it.key },
                entryIndexByKey = entryIndexByKey,
                lastEntryIndex = lastEntryIndex,
            )
            if (base >= 2) {
                base
            } else {
                val lastVis = layout.visibleItemsInfo.lastOrNull()
                val visibleEnd = layout.viewportEndOffset - composerHeightPx
                if (lastVis != null && listState.canScrollForward && (lastVis.offset + lastVis.size) - visibleEnd > jumpPxThreshold) {
                    maxOf(base, 2)
                } else {
                    base
                }
            }
        }
    }
    var newBaseline by remember(botId) { mutableStateOf<Set<String>?>(null) }
    val awayFromLatest = entriesBelow > 0
    LaunchedEffect(botId, awayFromLatest, isJumpingToLatest) {
        if (isJumpingToLatest) return@LaunchedEffect
        newBaseline = if (awayFromLatest) {
            newBaseline ?: store.msgs[botId].orEmpty().mapNotNullTo(HashSet()) { it.id.takeIf(String::isNotEmpty) }
        } else {
            null
        }
    }
    val newCount = if (awayFromLatest) countNewSince(newBaseline, messages) else 0

    val isSyncingMessages = botId in store.loadingMessageBots || (!store.isConnected && store.connState == ConnState.CONNECTING)
    val messageSyncSeq = store.messageSyncSeq[botId] ?: 0

    LaunchedEffect(botId, isSyncingMessages, store.isConnected) {
        if (!isSyncingMessages) {
            showSyncIndicator = false
            return@LaunchedEffect
        }
        if (!store.isConnected) {
            showSyncIndicator = true
            return@LaunchedEffect
        }
        delay(120)
        if (isSyncingMessages) {
            showSyncIndicator = true
        }
    }

    LaunchedEffect(botId, store.isConnected) {
        store.setActiveChat(botId, activeChatOwner)
        runCatching { store.loadMessages(botId) }
        if (!store.isConnected) return@LaunchedEffect
        launch { runCatching { store.fetchBotTasks(botId) } }
        launch { runCatching { store.fetchBotRipples(botId) } }
        launch {
            val fetched = runCatching { store.fetchCommands(botId) }.getOrDefault(emptyList())
            if (fetched != commands) {
                commands = fetched
            }
        }
    }

    LaunchedEffect(botId, store.pendingChatInsert?.seq) {
        val insert = store.pendingChatInsert ?: return@LaunchedEffect
        if (insert.text.isEmpty()) return@LaunchedEffect
        if (!insert.botId.isNullOrEmpty() && insert.botId != botId) return@LaunchedEffect
        insertTextAtCursor(textFieldState, insert.text)
        store.consumePendingChatInsert(insert.seq)
    }

    DisposableEffect(botId) {
        onDispose {
            store.clearActiveChatIf(botId, activeChatOwner)
        }
    }

    fun isNearBottom(): Boolean {
        val itemCount = listState.layoutInfo.totalItemsCount
        if (itemCount == 0) return true
        if (!listState.canScrollForward) return true
        val lastVisible = listState.layoutInfo.visibleItemsInfo.lastOrNull()?.index ?: 0
        return lastVisible >= itemCount - 2
    }

    LaunchedEffect(botId, listState) {
        var wasUserScrolling = false
        snapshotFlow { Triple(listState.isScrollInProgress, isNearBottom(), awayFromLatest) }
            .collect { (scrolling, nearBottom, away) ->
                if (isProgrammaticScroll || isJumpingToLatest) {
                    wasUserScrolling = false
                    return@collect
                }
                if (scrolling) {
                    wasUserScrolling = true
                    if (!nearBottom || away) {
                        isPinnedToBottom = false
                        hasUserScrolledAway = true
                    } else {
                        isPinnedToBottom = true
                        hasUserScrolledAway = false
                    }
                } else if (wasUserScrolling) {
                    wasUserScrolling = false
                    if (!nearBottom || away) {
                        isPinnedToBottom = false
                        hasUserScrolledAway = true
                    } else {
                        isPinnedToBottom = true
                        hasUserScrolledAway = false
                    }
                }
            }
    }

    val lastEntryId = timelineEntries.lastOrNull()?.id
    LaunchedEffect(
        botId,
        timelineEntries.size,
        lastEntryId,
        messageSyncSeq,
        botApprovals.size,
        botQuestions.size,
        botSecrets.size,
        bot?.isBusy,
        bot?.queued,
        scrollRequest?.seq,
        userSendSeq,
    ) {
        val req = scrollRequest?.takeIf { it.botId == botId }
        val hasContent = timelineEntries.isNotEmpty() || botApprovals.isNotEmpty() || botQuestions.isNotEmpty() || botSecrets.isNotEmpty() || store.liveTurns[botId] != null
        val syncUpdated = messageSyncSeq != lastHandledSyncSeq
        if (syncUpdated) {
            lastHandledSyncSeq = messageSyncSeq
        }
        if (!hasContent) return@LaunchedEffect
        if (req?.position == "top") {
            didInitialScroll = true
            isPinnedToBottom = false
            hasUserScrolledAway = true
            isProgrammaticScroll = true
            try {
                runCatching { listState.scrollToItem(0) }
            } finally {
                isProgrammaticScroll = false
            }
            return@LaunchedEffect
        }
        val lastIdx = (listState.layoutInfo.totalItemsCount - 1)
            .coerceAtLeast((timelineEntries.size + botApprovals.size + botQuestions.size + botSecrets.size).coerceAtLeast(0))
        val lastEntry = timelineEntries.lastOrNull() as? TimelineEntry.Message
        val newUserMsg = lastEntry?.msg?.role == "user" && lastEntry.msg.id != lastHandledMsgId
        if (lastEntry != null) {
            lastHandledMsgId = lastEntry.msg.id
        }
        val justSent = userSendSeq != lastHandledSendSeq
        lastHandledSendSeq = userSendSeq
        val shouldSnapAfterSync = syncUpdated && shouldFollowHistorySync(
            hasUserScrolledAway = hasUserScrolledAway,
            hasTopScrollRequest = false,
            isSearchJumping = searchJumpJob?.isActive == true,
        )
        if (!didInitialScroll || shouldSnapAfterSync) {
            didInitialScroll = true
            isPinnedToBottom = true
            hasUserScrolledAway = false
            newBaseline = null
            isProgrammaticScroll = true
            try {
                withFrameNanos { }
                val targetIdx = (listState.layoutInfo.totalItemsCount - 1).coerceAtLeast(lastIdx)
                runCatching { listState.scrollToItem(targetIdx) }
                withFrameNanos { }
                val settledIdx = listState.layoutInfo.totalItemsCount - 1
                if (settledIdx >= 0 && listState.canScrollForward) {
                    runCatching { listState.scrollToItem(settledIdx) }
                }
            } finally {
                isProgrammaticScroll = false
            }
        } else if (!listState.isScrollInProgress && !isJumpingToLatest) {
            if (req != null || newUserMsg || justSent) {
                isPinnedToBottom = true
                hasUserScrolledAway = false
                newBaseline = null
            }
            if (isPinnedToBottom || req != null || newUserMsg || justSent) {
                isProgrammaticScroll = true
                try {
                    runCatching { listState.animateScrollToItem(lastIdx) }
                } finally {
                    isProgrammaticScroll = false
                }
            }
        }
    }

    LaunchedEffect(botId, listState) {
        snapshotFlow {
            val lt = store.liveTurns[botId]
            Triple(
                lt?.toolCount ?: 0,
                (lt?.text?.length ?: 0) + (lt?.interimText?.length ?: 0),
                (lt?.segmentSeq ?: 0L) * 31L + (lt?.steps?.size ?: 0) + layoutSettledSeq * 1009L + composerHeightPx * 9176L,
            )
        }.collect {
            if (!didInitialScroll || listState.isScrollInProgress || isJumpingToLatest) return@collect
            val itemCount = listState.layoutInfo.totalItemsCount
            if (itemCount <= 0) return@collect
            if (isPinnedToBottom || isNearBottom()) {
                isProgrammaticScroll = true
                try {
                    runCatching { listState.scrollToItem(itemCount - 1) }
                } finally {
                    isProgrammaticScroll = false
                }
            }
        }
    }

    val photoPicker = rememberLauncherForActivityResult(ActivityResultContracts.PickMultipleVisualMedia(5)) { uris ->
        enqueueAttachmentUris(
            scope = scope,
            context = context,
            store = store,
            botId = botId,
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
            botId = botId,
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
    LaunchedEffect(botId, mentionQuery) {
        if (mentionQuery == null) {
            mentions = emptyList()
            return@LaunchedEffect
        }
        delay(120)
        mentions = runCatching { store.fetchMentions(botId, mentionQuery) }.getOrDefault(emptyList())
    }

    fun submit(mode: String? = null) {
        if (sending || pendingAttachments.any { it.uploading }) return
        val text = textFieldState.text.toString()
        val readyAttachments = pendingAttachments.filter { !it.uploading && it.error == null && it.media != null }
        val readyMediaIds = readyAttachments.mapNotNull { it.media?.id }
        val trimmed = text.trim()
        if (trimmed.isEmpty() && readyMediaIds.isEmpty()) return
        val sentIds = readyAttachments.map { it.id }.toSet()
        val sentReply = replyingTo
        textFieldState.setTextAndPlaceCursorAtEnd("")
        dismissedForText = null
        replyingTo = null
        pendingAttachments.removeAll { it.id in sentIds }
        sendErr = ""
        sending = true
        userSendSeq += 1
        scope.launch {
            try {
                store.sendMessage(botId, trimmed, readyMediaIds, mode, sentReply)
            } catch (e: Throwable) {
                val msg = errText(e, store.t("sendFailed"))
                if (!msg.endsWith("interrupted")) {
                    if (textFieldState.text.isEmpty()) {
                        textFieldState.setTextAndPlaceCursorAtEnd(text)
                    }
                    if (replyingTo == null && sentReply != null) {
                        replyingTo = sentReply
                    }
                    val existingIds = pendingAttachments.map { it.id }.toSet()
                    pendingAttachments.addAll(0, readyAttachments.filter { it.id !in existingIds })
                    sendErr = msg
                }
            } finally {
                sending = false
            }
        }
    }

    fun interrupt() {
        scope.launch {
            runCatching { store.interruptBot(botId) }.onFailure {
                sendErr = errText(it, store.t("stopFailed"))
            }
        }
    }

    fun closeSearch() {
        searchJumpJob?.cancel()
        searchJumpJob = null
        searchActive = false
        searchQuery = ""
        searchRawHits = emptyList()
        searchStatus = ChatSearchStatus.Idle
        searchCurrent = -1
        searchListVisible = true
        flashEntryId = null
        scope.launch { flashAlpha.snapTo(0f) }
        focusManager.clearFocus()
    }

    fun jumpToMessageById(targetId: String) {
        val entryIdx = timelineEntries.indexOfFirst { entry ->
            when (entry) {
                is TimelineEntry.Message -> entry.msg.id == targetId
                is TimelineEntry.Collab -> entry.items.any { it.id == targetId }
            }
        }
        if (entryIdx < 0) return
        val entry = timelineEntries[entryIdx]
        haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
        val live = if (bot?.compacting == true) null else store.liveTurns[botId]
        val liveIdx = when {
            live != null -> findLiveTurnInsertIndex(
                entries = timelineEntries,
                sessionId = live.sessionId,
                turn = live.turn,
                queuedCount = 0,
                liveStartedAtMs = live.startedAt,
            )
            else -> null
        }
        val lazyIdx = lazyIndexForEntry(entryIdx, liveIdx, timelineEntries.size)
        jumpToLatestJob?.cancel()
        jumpToLatestJob = null
        isJumpingToLatest = false
        isPinnedToBottom = false
        hasUserScrolledAway = true
        searchJumpJob?.cancel()
        searchJumpJob = scope.launch {
            var expanded = false
            if (entry is TimelineEntry.Message && entry.msg.role == "agent_reply" && store.expandedReplyKeys[entry.msg.id] != true) {
                store.expandedReplyKeys[entry.msg.id] = true
                expanded = true
            }
            flashEntryId = entry.id
            flashAlpha.snapTo(0f)
            runCatching { listState.animateScrollToItem(lazyIdx) }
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
            flashAlpha.snapTo(1f)
            flashAlpha.animateTo(0f, tween(durationMillis = 1600, easing = LinearEasing))
        }
    }

    fun jumpToHit(i: Int) {
        val target = searchHits.getOrNull(i) ?: return
        val entryIdx = target.entryIndex ?: return
        val entry = timelineEntries.getOrNull(entryIdx) ?: return
        searchCurrent = i
        searchListVisible = false
        focusManager.clearFocus()
        haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
        val live = if (bot?.compacting == true) null else store.liveTurns[botId]
        val queuedCount = (bot?.queued ?: 0).coerceAtLeast(0)
        val liveIdx = when {
            live != null -> findLiveTurnInsertIndex(
                entries = timelineEntries,
                sessionId = live.sessionId,
                turn = live.turn,
                queuedCount = 0,
                liveStartedAtMs = live.startedAt,
            )
            else -> null
        }
        val lazyIdx = lazyIndexForEntry(entryIdx, liveIdx, timelineEntries.size)
        jumpToLatestJob?.cancel()
        jumpToLatestJob = null
        isJumpingToLatest = false
        isPinnedToBottom = false
        hasUserScrolledAway = true
        searchJumpJob?.cancel()
        searchJumpJob = scope.launch {
            var expanded = false
            if (entry is TimelineEntry.Message && entry.msg.role == "agent_reply" && store.expandedReplyKeys[entry.msg.id] != true) {
                store.expandedReplyKeys[entry.msg.id] = true
                expanded = true
            }
            flashEntryId = entry.id
            flashAlpha.snapTo(0f)
            runCatching { listState.animateScrollToItem(lazyIdx) }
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
            flashAlpha.snapTo(1f)
            flashAlpha.animateTo(0f, tween(durationMillis = 1600, easing = LinearEasing))
        }
    }

    fun stepSearch(older: Boolean) {
        val next = stepHit(searchHits, searchCurrent, older)
        if (next >= 0) jumpToHit(next)
    }

    fun jumpToLatest() {
        haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
        searchJumpJob?.cancel()
        searchJumpJob = null
        jumpToLatestJob?.cancel()
        isJumpingToLatest = true
        isPinnedToBottom = true
        hasUserScrolledAway = false
        newBaseline = null
        jumpToLatestJob = scope.launch {
            try {
                val last = listState.layoutInfo.totalItemsCount - 1
                if (last >= 0) runCatching { listState.animateScrollToItem(last) }
            } finally {
                isJumpingToLatest = false
            }
        }
    }

    val isLayerActive = LocalIsLifecycleStarted.current
    BackHandler(enabled = searchActive && isLayerActive) { closeSearch() }

    previewMedia?.let { media ->
        MediaPreviewDialog(store = store, media = media, onDismiss = { previewMedia = null })
    }

    val markdownFileLinkHandler: (String) -> Unit = remember(botId, bot?.workspace, onOpenStageRef, context) {
        { rawHref ->
            when (val resolved = WorkspaceLinkResolver.resolve(rawHref, botId, bot?.workspace)) {
                is ResolvedWorkspaceLink.File -> onOpenStageRef(
                    botId,
                    StageRef(
                        id = "file:${resolved.relPath}",
                        kind = "file",
                        title = resolved.relPath.substringAfterLast('/').ifEmpty { resolved.relPath },
                        subtitle = resolved.relPath,
                        path = resolved.relPath,
                    ),
                )
                is ResolvedWorkspaceLink.Files -> onOpenStageRef(
                    botId,
                    StageRef(
                        id = "files",
                        kind = "files",
                        title = resolved.relPath.substringAfterLast('/').ifEmpty { store.t("stageFilesTab") },
                        subtitle = resolved.relPath.ifEmpty { null },
                        path = resolved.relPath.ifEmpty { null },
                    ),
                )
                is ResolvedWorkspaceLink.UnmappedFile -> {
                    copyToClipboard(context, resolved.path)
                    android.widget.Toast.makeText(context, store.t("filePathCopied"), android.widget.Toast.LENGTH_SHORT).show()
                }
                null -> Unit
            }
        }
    }

    val markdownLoopbackLinkHandler: (String, MarkdownMessageContext) -> Unit = remember(store, botId, onOpenStageRef, scope) {
        { rawHref, msgCtx ->
            scope.launch {
                val tab = store.resolveLoopbackBrowserTab(
                    rawHref = rawHref,
                    botId = botId,
                    messageRole = msgCtx.role,
                    messageOriginHost = msgCtx.originHost,
                )
                if (tab != null) {
                    onOpenStageRef(
                        botId,
                        StageRef(
                            id = tab.id,
                            kind = "browser",
                            title = tab.title,
                            subtitle = tab.subtitle,
                            path = tab.path,
                            url = tab.url,
                            target = tab.target,
                        ),
                    )
                }
            }
        }
    }

    CompositionLocalProvider(
        LocalMarkdownFileLinkHandler provides markdownFileLinkHandler,
        LocalMarkdownLoopbackLinkHandler provides markdownLoopbackLinkHandler,
    ) {
    collabPeerId?.let { peerId ->
        val collabSheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
        ModalBottomSheet(
            onDismissRequest = { collabPeerId = null },
            sheetState = collabSheetState,
            containerColor = if (p.dark) p.card else p.page,
        ) {
            CollabSheetView(
                store = store,
                botId = botId,
                peerId = peerId,
                onClose = {
                    scope.launch {
                        runCatching { collabSheetState.hide() }
                        collabPeerId = null
                    }
                },
            )
        }
    }

    val topBarScrollBehavior = TopAppBarDefaults.pinnedScrollBehavior()
    val canScrollBackward by remember(listState) { derivedStateOf { listState.canScrollBackward } }
    LaunchedEffect(botId, canScrollBackward) {
        if (!canScrollBackward) {
            topBarScrollBehavior.state.contentOffset = 0f
        }
    }

    Column(
        modifier = Modifier
            .fillMaxSize()
            .background(if (inDesktopSidebar) p.card else p.page)
            .then(if (!inDesktopSidebar) Modifier.nestedScroll(topBarScrollBehavior.nestedScrollConnection) else Modifier),
    ) {
        if (!inDesktopSidebar || showSidebarHeader) {
            AnimatedContent(
                targetState = searchActive && !inDesktopSidebar,
                transitionSpec = { fadeIn(tween(160)) togetherWith fadeOut(tween(120)) },
                label = "chatTopBar",
            ) { searching ->
                if (searching) {
                    ChatSearchTopBar(
                        store = store,
                        query = searchQuery,
                        onQueryChange = {
                            searchQuery = it
                            searchListVisible = true
                        },
                        position = if (searchStatus == ChatSearchStatus.Done && searchHits.isNotEmpty()) searchPosition else null,
                        canStep = searchPosition.total > 0,
                        onOlder = { stepSearch(older = true) },
                        onNewer = { stepSearch(older = false) },
                        onSubmit = { stepSearch(older = true) },
                        onFieldFocused = { if (searchQuery.isNotBlank()) searchListVisible = true },
                        onClose = ::closeSearch,
                        scrollBehavior = topBarScrollBehavior,
                    )
                } else {
                    ChatTopBar(
                        store = store,
                        botId = botId,
                        bot = bot,
                        index = index,
                        botName = botName,
                        compact = compact,
                        inDesktopSidebar = inDesktopSidebar,
                        onBack = onBack,
                        onOpenDesktop = onOpenDesktop,
                        onOpenStage = onOpenStage,
                        hasUnreadLatestStage = hasUnreadLatestStage,
                        onToggleDetail = onToggleDetail,
                        onOpenBotInfo = onOpenBotInfo,
                        onSelectBot = onSelectBot,
                        onCloseSidebar = onCloseSidebar,
                        scrollBehavior = if (inDesktopSidebar) null else topBarScrollBehavior,
                        onOpenSearch = if (inDesktopSidebar) null else ({ searchActive = true; searchListVisible = true }),
                    )
                }
            }
        }

        ChatStatusBanners(
            store = store,
            pal = pal,
            botId = botId,
            compact = compact,
            inDesktopSidebar = inDesktopSidebar,
            onOpenDesktop = onOpenDesktop,
        )

        var dragTargeted by remember(botId) { mutableStateOf(false) }
        val dropActivity = remember(context) { context.findActivity() }
        val dndTarget = rememberChatDropTarget(
            key = botId,
            activity = dropActivity,
            onTargetedChange = { dragTargeted = it },
            onDropUris = { uris, permissions ->
                enqueueAttachmentUris(
                    scope = scope,
                    context = context,
                    store = store,
                    botId = botId,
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
                .windowInsetsPadding(WindowInsets.ime.union(WindowInsets.navigationBars))
                .dragAndDropTarget(
                    shouldStartDragAndDrop = { event ->
                        event.mimeTypes().isNotEmpty() || event.toAndroidDragEvent().clipDescription != null
                    },
                    target = dndTarget,
                ),
        ) {
            val bottomPad = if (composerHeightPx > 0) {
                with(density) { composerHeightPx.toDp() }.coerceAtLeast(112.dp) + 8.dp
            } else {
                112.dp
            }
            val canUseTerminal = store.supports("stage.terminal")
            val runCodeBlockHandler: ((String) -> Unit)? = remember(store, botId, canUseTerminal, onOpenStageRef, scope) {
                if (canUseTerminal) {
                    { code ->
                        scope.launch {
                            try {
                                val term = store.api.runTerminalCommand(botId, code)
                                store.terminalsById[term.id] = term
                                onOpenStageRef(
                                    botId,
                                    StageRef(
                                        id = "terminal:${term.id}",
                                        kind = "terminal",
                                        title = term.title.ifBlank { store.t("stageTerminalTab") },
                                        target = term.target,
                                        terminalId = term.id,
                                    ),
                                )
                            } catch (e: Exception) {
                                store.showToast(ai.pebble.android.data.errText(e, store.t("terminalCreateFailed")))
                            }
                        }
                    }
                } else {
                    null
                }
            }
            androidx.compose.runtime.CompositionLocalProvider(
                LocalRunCodeBlock provides runCodeBlockHandler
            ) {
                ChatMessageList(
                    store = store,
                    botId = botId,
                    bot = bot,
                    index = index,
                    botName = botName,
                    pal = pal,
                    inDesktopSidebar = inDesktopSidebar,
                    compact = compact,
                    listState = listState,
                    timelineEntries = timelineEntries,
                    botApprovals = botApprovals,
                    botQuestions = botQuestions,
                    botSecrets = botSecrets,
                    sendErr = sendErr,
                    isEmptyMessages = timelineEntries.isEmpty(),
                    isSyncingMessages = isSyncingMessages,
                    showSyncIndicator = showSyncIndicator,
                    onCollabClick = { if (it.isNotEmpty()) collabPeerId = it },
                    onPreviewMedia = { previewMedia = it },
                    onOpenStageRef = { ref -> onOpenStageRef(botId, ref) },
                    onReplyMessage = { target, quote ->
                        replyingTo = buildMessageReplyTarget(target, botName, store, quote)
                    },
                    onSelectTextMessage = { target ->
                        selectTextMessage = target
                    },
                    onJumpToMessage = ::jumpToMessageById,
                    highlightEntryId = flashEntryId,
                    highlightAlpha = { flashAlpha.value },
                    bottomContentPadding = bottomPad,
                    onLayoutSettled = { layoutSettledSeq += 1 },
                    onQueueError = { sendErr = it },
                )
            }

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
                onUpdateInput = { next ->
                    dismissedForText = next
                    textFieldState.setTextAndPlaceCursorAtEnd(next)
                },
                onDismissAutocomplete = { dismissedForText = textFieldState.text.toString() },
                onRemoveAttachment = { id ->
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
                onRetryAttachment = { id ->
                    retryPendingAttachmentUpload(scope, store, botId, id, pendingAttachments)
                },
                onPickPhotos = { photoPicker.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageOnly)) },
                onPickFiles = { filePicker.launch(arrayOf("*/*")) },
                onInterrupt = ::interrupt,
                onSubmit = { mode -> submit(mode) },
                onError = { sendErr = it },
                topDock = if (!inDesktopSidebar) {
                    {
                        BotChatTaskStrip(
                            store = store,
                            botId = botId,
                            pal = pal,
                            onSelectTask = { task ->
                                onOpenStageRef(
                                    botId,
                                    StageRef(
                                        id = "task:${task.id}",
                                        kind = "task",
                                        taskId = task.id,
                                        title = task.displayTitle,
                                    ),
                                )
                            },
                            onSelectRipple = { ripple ->
                                onOpenStageRef(
                                    botId,
                                    StageRef(
                                        id = "ripple:${ripple.id}",
                                        kind = "ripple",
                                        rippleId = ripple.id,
                                        title = ripple.displayTitle,
                                    ),
                                )
                            },
                        )
                    }
                } else null,
                onPasteUris = { uris ->
                    enqueueAttachmentUris(
                        scope = scope,
                        context = context,
                        store = store,
                        botId = botId,
                        uris = uris,
                        forceImage = false,
                        pendingAttachments = pendingAttachments,
                        textFieldState = textFieldState,
                    )
                },
                showContextRing = true,
                onHeightPxChanged = { h ->
                    if (h > 0 && h != composerHeightPx) {
                        composerHeightPx = h
                    }
                },
                replyTo = replyingTo,
                onCancelReply = { replyingTo = null },
            )

            val searchOverlayVisible = searchActive && searchListVisible && searchQuery.isNotBlank()
            val jumpBottomOffset by animateDpAsState(
                targetValue = with(density) { composerHeightPx.toDp() } + 4.dp,
                animationSpec = tween(durationMillis = 160),
                label = "jumpBtnOffset",
            )
            JumpToLatestButton(
                store = store,
                visible = didInitialScroll && !searchOverlayVisible && !isJumpingToLatest && shouldShowJumpToLatest(entriesBelow, newCount),
                count = newCount,
                onClick = ::jumpToLatest,
                modifier = Modifier
                    .align(Alignment.BottomEnd)
                    .padding(
                        end = chatHorizontalPadding(compact = compact, inDesktopSidebar = inDesktopSidebar),
                        bottom = jumpBottomOffset,
                    ),
            )

            androidx.compose.animation.AnimatedVisibility(
                visible = searchOverlayVisible,
                enter = fadeIn(tween(150)),
                exit = fadeOut(tween(120)),
            ) {
                ChatSearchResults(
                    store = store,
                    botName = botName,
                    query = searchQuery.trim(),
                    status = searchStatus,
                    hits = searchHits,
                    current = searchCurrent,
                    onSelect = ::jumpToHit,
                )
            }

            ChatDropOverlay(
                visible = dragTargeted,
                hint = store.t("dropFilesHint"),
                accent = pal.accent,
            )
        }
    }
    selectTextMessage?.let { targetMsg ->
        MessageSelectTextSheet(
            store = store,
            message = targetMsg,
            onQuote = { selected ->
                replyingTo = buildMessageReplyTarget(targetMsg, botName, store, selected)
            },
            onCopy = { raw ->
                copyToClipboard(context, raw)
                store.showToast(store.t("copied"))
            },
            onDismiss = { selectTextMessage = null },
        )
    }
    }
}
