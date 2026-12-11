package ai.pebble.android.ui.chat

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
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.MentionCandidate
import ai.pebble.android.data.MessageMedia
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.PendingAttachment
import ai.pebble.android.data.SlashCommandItem
import ai.pebble.android.data.StageRef
import ai.pebble.android.data.errText
import ai.pebble.android.ui.nav.ChatScrollRequest
import ai.pebble.android.ui.theme.LocalPalette
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

@OptIn(ExperimentalMaterial3Api::class, ExperimentalFoundationApi::class)
@Composable
fun ChatScreen(
    store: PebbleStore,
    botId: String,
    compact: Boolean,
    inDesktopSidebar: Boolean = false,
    onBack: (() -> Unit)? = null,
    onOpenDesktop: (String) -> Unit = {},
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
    val scope = rememberCoroutineScope()
    val listState = remember(botId) { LazyListState() }
    var didInitialScroll by remember(botId) { mutableStateOf(false) }

    val textFieldState = remember(botId) { TextFieldState() }
    val input = textFieldState.text.toString()
    var sending by remember(botId) { mutableStateOf(false) }
    var sendErr by remember(botId) { mutableStateOf("") }
    var collabPeerId by remember(botId) { mutableStateOf<String?>(null) }
    var previewMedia by remember(botId) { mutableStateOf<MessageMedia?>(null) }
    var commands by remember(botId) { mutableStateOf<List<SlashCommandItem>>(emptyList()) }
    var mentions by remember(botId) { mutableStateOf<List<MentionCandidate>>(emptyList()) }
    var dismissedForText by remember(botId) { mutableStateOf<String?>(null) }
    val acDismissed = dismissedForText == input
    val pendingAttachments = remember(botId) { mutableStateListOf<PendingAttachment>() }

    val index = store.bots.indexOfFirst { it.id == botId }
    val bot = if (index >= 0) store.bots[index] else null
    val botName = bot?.displayName ?: botId
    val pal = p.bot(botId, index, bot?.color)
    val messages = store.msgs[botId].orEmpty()
    val botApprovals = store.approvals.filter { it.botId == botId }
    val botQuestions = store.questions.filter { it.botId == botId }
    val showStop = (bot?.isBusy == true) && input.trim().isEmpty()

    val showContextStats = store.showContextStatsInChatFor(botId, bot?.sessionContext)
    val timelineEntries = remember(messages, showContextStats) {
        val entries = mutableListOf<TimelineEntry>()
        for (m in messages) {
            if (m.role == "context_rotation" && !showContextStats && m.rotation?.reason != "auto_compact") continue
            if (m.role == "bot_out" || m.role == "bot_in") {
                val rawPeer = if (m.role == "bot_out") m.to.orEmpty() else m.from.orEmpty()
                val peerId = rawPeer.removePrefix("bot:")
                val lastEntry = entries.lastOrNull()
                if (lastEntry is TimelineEntry.Collab && lastEntry.peerId == peerId) {
                    entries[entries.lastIndex] = lastEntry.copy(items = lastEntry.items + m)
                } else {
                    entries.add(TimelineEntry.Collab("collab_${m.id}", peerId, listOf(m), m.createdAt))
                }
            } else {
                entries.add(TimelineEntry.Message(m))
            }
        }
        entries
    }

    LaunchedEffect(botId) {
        store.setActiveChat(botId)
        runCatching { store.loadMessages(botId) }
        runCatching { store.fetchBotTasks(botId) }
        runCatching { store.fetchBotRipples(botId) }
        commands = runCatching { store.fetchCommands(botId) }.getOrDefault(emptyList())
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
            store.clearActiveChatIf(botId)
        }
    }

    val liveTurn = store.liveTurns[botId]
    LaunchedEffect(
        botId,
        timelineEntries.size,
        botApprovals.size,
        botQuestions.size,
        bot?.isBusy,
        scrollRequest?.seq,
        liveTurn?.toolCount,
        liveTurn?.text?.length,
        liveTurn?.steps?.size,
    ) {
        val req = scrollRequest?.takeIf { it.botId == botId }
        if (timelineEntries.isNotEmpty() || botApprovals.isNotEmpty() || botQuestions.isNotEmpty() || liveTurn != null) {
            if (req?.position == "top") {
                didInitialScroll = true
                runCatching { listState.scrollToItem(0) }
            } else {
                val total = timelineEntries.size + botApprovals.size + botQuestions.size + 1
                if (!didInitialScroll) {
                    didInitialScroll = true
                    runCatching { listState.scrollToItem(total) }
                } else {
                    val lastVisible = listState.layoutInfo.visibleItemsInfo.lastOrNull()?.index ?: 0
                    val itemCount = listState.layoutInfo.totalItemsCount
                    val nearBottom = itemCount == 0 || lastVisible >= itemCount - 3
                    if (nearBottom || req != null) {
                        runCatching { listState.animateScrollToItem(total) }
                    }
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

    val slashQuery = remember(input, acDismissed) {
        if (acDismissed || !input.startsWith("/")) null
        else {
            val rest = input.drop(1)
            if (rest.any { it.isWhitespace() }) null else rest
        }
    }

    val filteredCommands = remember(slashQuery, commands) {
        val q = slashQuery?.lowercase() ?: return@remember emptyList()
        if (q.isEmpty()) commands else commands.filter {
            it.name.lowercase().contains(q) || it.description.orEmpty().lowercase().contains(q)
        }
    }

    val activeMentionRange = remember(input, acDismissed, slashQuery) {
        if (acDismissed || slashQuery != null) null
        else {
            val atIdx = input.lastIndexOf('@')
            if (atIdx < 0) null
            else if (atIdx > 0 && !input[atIdx - 1].isWhitespace()) null
            else {
                val after = input.substring(atIdx + 1)
                if (after.any { it.isWhitespace() }) null else (atIdx..input.length to after)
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

    fun submit() {
        if (sending || pendingAttachments.any { it.uploading }) return
        val text = textFieldState.text.toString()
        val readyAttachments = pendingAttachments.filter { !it.uploading && it.error == null && it.media != null }
        val readyMediaIds = readyAttachments.mapNotNull { it.media?.id }
        val trimmed = text.trim()
        if (trimmed.isEmpty() && readyMediaIds.isEmpty()) return
        val sentIds = readyAttachments.map { it.id }.toSet()
        textFieldState.setTextAndPlaceCursorAtEnd("")
        dismissedForText = null
        pendingAttachments.removeAll { it.id in sentIds }
        sendErr = ""
        sending = true
        scope.launch {
            try {
                store.sendMessage(botId, trimmed, readyMediaIds)
            } catch (e: Throwable) {
                val msg = errText(e, store.t("sendFailed"))
                if (!msg.endsWith("interrupted")) {
                    if (textFieldState.text.isEmpty()) {
                        textFieldState.setTextAndPlaceCursorAtEnd(text)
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

    previewMedia?.let { media ->
        MediaPreviewDialog(store = store, media = media, onDismiss = { previewMedia = null })
    }

    collabPeerId?.let { peerId ->
        ModalBottomSheet(
            onDismissRequest = { collabPeerId = null },
            sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
            containerColor = p.page,
        ) {
            Box(modifier = Modifier.heightIn(min = 360.dp, max = 640.dp)) {
                CollabSheetView(
                    store = store,
                    botId = botId,
                    peerId = peerId,
                    onClose = { collabPeerId = null },
                )
            }
        }
    }

    val topBarScrollBehavior = TopAppBarDefaults.pinnedScrollBehavior()

    Column(
        modifier = Modifier
            .fillMaxSize()
            .background(if (inDesktopSidebar) p.card else p.page)
            .then(if (!inDesktopSidebar) Modifier.nestedScroll(topBarScrollBehavior.nestedScrollConnection) else Modifier),
    ) {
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
        )

        ChatStatusBanners(
            store = store,
            pal = pal,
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

        // Message List + Floating Composer overlaid cleanly without black bottom cutoff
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
                sendErr = sendErr,
                isEmptyMessages = timelineEntries.isEmpty(),
                onCollabClick = { if (it.isNotEmpty()) collabPeerId = it },
                onPreviewMedia = { previewMedia = it },
                onOpenStageRef = { ref -> onOpenStageRef(botId, ref) },
            )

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
                    if (target?.isImage == true) {
                        val imgIdx = pendingAttachments.filter { it.isImage }.indexOfFirst { it.id == id } + 1
                        if (imgIdx > 0) {
                            val updated = removeImageTokenFromDraft(textFieldState.text.toString(), imgIdx)
                            textFieldState.setTextAndPlaceCursorAtEnd(updated)
                        }
                    }
                    pendingAttachments.removeAll { it.id == id }
                },
                onPickPhotos = { photoPicker.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageOnly)) },
                onPickFiles = { filePicker.launch(arrayOf("*/*")) },
                onInterrupt = ::interrupt,
                onSubmit = ::submit,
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
            )

            ChatDropOverlay(
                visible = dragTargeted,
                hint = store.t("dropFilesHint"),
                accent = pal.accent,
            )
        }
    }
}
