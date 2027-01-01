package ai.pebble.android.ui.bots
import androidx.compose.runtime.Immutable
import androidx.compose.animation.core.Spring; import androidx.compose.animation.core.spring; import androidx.compose.foundation.ExperimentalFoundationApi; import androidx.compose.foundation.background; import androidx.compose.foundation.border; import androidx.compose.foundation.combinedClickable; import androidx.compose.foundation.draganddrop.dragAndDropTarget
import androidx.compose.foundation.clickable
import androidx.compose.ui.draganddrop.DragAndDropEvent; import androidx.compose.ui.draganddrop.DragAndDropTarget
import androidx.compose.foundation.layout.Arrangement; import androidx.compose.foundation.layout.Box; import androidx.compose.foundation.layout.Column; import androidx.compose.foundation.layout.ExperimentalLayoutApi; import androidx.compose.foundation.layout.FlowRow; import androidx.compose.foundation.layout.IntrinsicSize; import androidx.compose.foundation.layout.PaddingValues; import androidx.compose.foundation.layout.Row; import androidx.compose.foundation.layout.Spacer; import androidx.compose.foundation.layout.WindowInsets; import androidx.compose.foundation.layout.fillMaxHeight; import androidx.compose.foundation.layout.fillMaxSize; import androidx.compose.foundation.layout.fillMaxWidth; import androidx.compose.foundation.layout.height; import androidx.compose.foundation.layout.heightIn; import androidx.compose.foundation.layout.navigationBarsPadding; import androidx.compose.foundation.layout.padding; import androidx.compose.foundation.layout.size; import androidx.compose.foundation.layout.statusBarsPadding; import androidx.compose.foundation.layout.width; import androidx.compose.foundation.lazy.LazyColumn; import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.items; import androidx.compose.foundation.lazy.rememberLazyListState; import ai.pebble.android.ui.theme.ScrollEdgeDivider; import ai.pebble.android.ui.theme.pebbleFieldColors; import ai.pebble.android.ui.theme.pebbleTopAppBarColors; import ai.pebble.android.ui.theme.scaledIconDp; import androidx.compose.foundation.shape.CircleShape; import androidx.compose.foundation.shape.RoundedCornerShape; import androidx.compose.material3.Badge; import androidx.compose.material3.BadgedBox; import androidx.compose.material3.Button; import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator; import androidx.compose.material3.DropdownMenu; import androidx.compose.material3.DropdownMenuItem; import androidx.compose.material3.ExperimentalMaterial3Api; import androidx.compose.material3.HorizontalDivider; import androidx.compose.material3.Icon; import androidx.compose.material3.IconButton; import androidx.compose.material3.LinearProgressIndicator; import androidx.compose.material3.OutlinedButton; import androidx.compose.material3.OutlinedTextField; import androidx.compose.material3.Scaffold; import androidx.compose.material3.Surface; import androidx.compose.material3.Text
import androidx.compose.material3.TextButton; import androidx.compose.material3.TopAppBar; import androidx.compose.material3.TopAppBarDefaults; import androidx.compose.material3.pulltorefresh.PullToRefreshBox; import androidx.compose.runtime.Composable; import androidx.compose.runtime.LaunchedEffect; import androidx.compose.runtime.derivedStateOf; import androidx.compose.runtime.getValue; import androidx.compose.runtime.mutableFloatStateOf; import androidx.compose.runtime.mutableIntStateOf; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.remember; import androidx.compose.runtime.rememberCoroutineScope; import androidx.compose.runtime.setValue; import androidx.compose.ui.geometry.Offset; import androidx.compose.ui.hapticfeedback.HapticFeedbackType; import androidx.compose.ui.input.nestedscroll.NestedScrollConnection; import androidx.compose.ui.input.nestedscroll.NestedScrollSource; import androidx.compose.ui.input.nestedscroll.nestedScroll; import androidx.compose.ui.platform.LocalContext; import androidx.compose.ui.platform.LocalDensity; import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.platform.LocalSoftwareKeyboardController; import androidx.compose.ui.platform.testTag; import androidx.compose.ui.semantics.contentDescription; import androidx.compose.ui.semantics.semantics; import androidx.compose.ui.Alignment; import androidx.compose.ui.Modifier; import androidx.compose.ui.draw.clip; import androidx.compose.ui.graphics.Color; import androidx.compose.ui.graphics.graphicsLayer; import androidx.compose.ui.text.TextStyle; import androidx.compose.ui.text.font.FontWeight; import androidx.compose.ui.text.style.TextOverflow; import androidx.compose.ui.unit.IntOffset; import androidx.compose.ui.unit.dp; import androidx.compose.ui.unit.sp; import androidx.compose.ui.zIndex; import ai.pebble.android.data.ApkSelfUpdater; import ai.pebble.android.data.BotGroup; import ai.pebble.android.data.BotManualEntry; import ai.pebble.android.data.BotSortMode; import ai.pebble.android.data.BotStatus; import ai.pebble.android.data.ClientApkUpdateState; import ai.pebble.android.data.ConnState; import ai.pebble.android.data.GLOBAL_SEARCH_DEBOUNCE_MS; import ai.pebble.android.data.HistoryHit; import ai.pebble.android.data.PebbleStore; import ai.pebble.android.data.ResolvedBotItem; import ai.pebble.android.data.ResolvedManualItem; import ai.pebble.android.data.totalRoutineErrors
import ai.pebble.android.data.formatLastMessagePreview; import ai.pebble.android.data.formatShortTime; import ai.pebble.android.ui.chat.ChatSearchStatus; import ai.pebble.android.ui.chat.extractComposerImageDragPayload; import ai.pebble.android.ui.chat.highlightedExcerpt; import ai.pebble.android.ui.chat.isComposerImageDragEvent; import ai.pebble.android.ui.chat.moveComposerImageAttachment; import ai.pebble.android.ui.chat.subBotHeaderSummary; import ai.pebble.android.ui.desktop.StageStateOps; import ai.pebble.android.ui.nav.resolveQuickDesktopDestination; import ai.pebble.android.ui.theme.AdaptiveBannerRow; import ai.pebble.android.ui.theme.BotAvatar; import ai.pebble.android.ui.theme.BotTagBadge; import ai.pebble.android.ui.theme.PebbleFont; import ai.pebble.android.ui.theme.ConfirmAlertDialog; import ai.pebble.android.ui.theme.ConfirmItem; import ai.pebble.android.ui.theme.LocalPalette; import ai.pebble.android.ui.theme.PebbleDimens; import ai.pebble.android.ui.theme.pebbleMoodFor; import kotlinx.coroutines.CancellationException; import kotlinx.coroutines.delay; import kotlinx.coroutines.launch; import androidx.compose.ui.res.painterResource; import ai.pebble.android.ui.theme.PebbleIcons; private val BotListPlacementSpring = spring<IntOffset>(dampingRatio = 0.85f, stiffness = Spring.StiffnessMediumLow)
@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class) @Composable
fun BotListScreen(store: PebbleStore, selectedBotId: String?, compact: Boolean, onSelectBot: (String) -> Unit, onSelectGlobalMessage: (String, String) -> Unit = { bid, _ -> onSelectBot(bid) }, onDeletedBot: (String) -> Unit, onOpenSettings: () -> Unit, onOpenLocalNetwork: () -> Unit = onOpenSettings, onOpenRoutines: () -> Unit = onOpenSettings, onOpenSystemAlert: ((ai.pebble.android.data.SystemAlert) -> Unit)? = null, onOpenDesktop: (String, String?) -> Unit, onOpenStandaloneDesktop: (String) -> Unit = { onOpenDesktop(it, null) }, onOpenStandaloneDesktopGrid: () -> Unit = {}, onOpenConnect: () -> Unit = {}, onCreateBot: (() -> Unit)? = null) {
    val p = LocalPalette.current; val context = LocalContext.current; val scope = rememberCoroutineScope(); var query by remember { mutableStateOf("") }; var refreshing by remember { mutableStateOf(false) }; var sortMenuOpen by remember { mutableStateOf(false) }; var desktopMenuOpen by remember { mutableStateOf(false) }; var confirm by remember { mutableStateOf<ConfirmItem?>(null) }; var createGroupOpen by remember { mutableStateOf(false) }; var createGroupForBotId by remember { mutableStateOf<String?>(null) }; var renameGroupTarget by remember { mutableStateOf<BotGroup?>(null) }; var moveBotToGroupId by remember { mutableStateOf<String?>(null) }; var draggingKey by remember { mutableStateOf<String?>(null) }; var dragOffsetY by remember { mutableFloatStateOf(0f) }; var dropTargetGroupId by remember { mutableStateOf<String?>(null) }; var showDelayedConnecting by remember { mutableStateOf(false) }
    var globalSearchHits by remember { mutableStateOf<List<HistoryHit>>(emptyList()) }
    var globalSearchStatus by remember { mutableStateOf<ChatSearchStatus>(ChatSearchStatus.Idle) }
    var globalSearchHasMore by remember { mutableStateOf(false) }
    var globalSearchNextBefore by remember { mutableStateOf("") }
    var globalSearchTotal by remember { mutableIntStateOf(0) }
    var globalSearchLoadingMore by remember { mutableStateOf(false) }
    val supportsGlobalSearch = store.serverSupportsGlobalSearch
    LaunchedEffect(query, supportsGlobalSearch, store.isConnected) {
        val q = query.trim()
        globalSearchLoadingMore = false
        if (q.isEmpty() || !supportsGlobalSearch || !store.isConnected) {
            globalSearchHits = emptyList()
            globalSearchHasMore = false
            globalSearchNextBefore = ""
            globalSearchTotal = 0
            globalSearchStatus = ChatSearchStatus.Idle
            return@LaunchedEffect
        }
        globalSearchStatus = ChatSearchStatus.Loading
        delay(GLOBAL_SEARCH_DEBOUNCE_MS)
        try {
            val resp = store.searchGlobalMessages(query = q, limit = 20, maxChars = 140)
            val hits = resp.hits.orEmpty()
            globalSearchHits = hits
            globalSearchHasMore = resp.hasMore == true
            globalSearchNextBefore = resp.nextBefore.orEmpty()
            globalSearchTotal = resp.total ?: hits.size
            globalSearchStatus = ChatSearchStatus.Done
        } catch (ce: CancellationException) {
            throw ce
        } catch (_: Throwable) {
            globalSearchHits = emptyList()
            globalSearchHasMore = false
            globalSearchNextBefore = ""
            globalSearchTotal = 0
            globalSearchStatus = ChatSearchStatus.Failed
        }
    }
    fun loadMoreGlobalSearch() {
        val q = query.trim()
        val before = globalSearchNextBefore.trim()
        if (globalSearchLoadingMore || !globalSearchHasMore || q.isEmpty() || before.isEmpty() || !supportsGlobalSearch || !store.isConnected) return
        globalSearchLoadingMore = true
        scope.launch {
            try {
                val resp = store.searchGlobalMessages(query = q, before = before, limit = 20, maxChars = 140)
                if (query.trim() == q) {
                    val existingKeys = globalSearchHits.mapTo(HashSet()) { "${it.botId.orEmpty()}:${it.messageId}" }
                    val added = resp.hits.orEmpty().filter { existingKeys.add("${it.botId.orEmpty()}:${it.messageId}") }
                    globalSearchHits = globalSearchHits + added
                    globalSearchHasMore = resp.hasMore == true && added.isNotEmpty()
                    globalSearchNextBefore = resp.nextBefore.orEmpty()
                    resp.total?.let { if (it > globalSearchTotal) globalSearchTotal = it }
                }
            } catch (ce: CancellationException) {
                throw ce
            } catch (_: Throwable) {
                // Keep existing hits visible on pagination error.
            } finally {
                globalSearchLoadingMore = false
            }
        }
    }
    LaunchedEffect(store.connState == ConnState.CONNECTING, store.bots.isEmpty()) { if (store.connState != ConnState.CONNECTING) { showDelayedConnecting = false; return@LaunchedEffect }; delay(if (store.bots.isNotEmpty()) 2500L else 800L); if (store.connState == ConnState.CONNECTING) showDelayedConnecting = true }
    val resolved by remember(store) { derivedStateOf { store.resolveBotList(query = query) } }; ConfirmAlertDialog(item = confirm, onDismiss = { confirm = null }); if (createGroupOpen) { BotGroupNameDialog(title = store.t("botGroupNew"), placeholder = store.t("botGroupNamePh"), initialValue = "", confirmLabel = store.t("create"), cancelLabel = store.t("cancel"), onDismiss = { createGroupOpen = false; createGroupForBotId = null }, onConfirm = { name -> store.createBotGroup(name, createGroupForBotId); createGroupOpen = false; createGroupForBotId = null }) }
    renameGroupTarget?.let { group -> BotGroupNameDialog(title = store.t("botGroupRename"), placeholder = store.t("botGroupNamePh"), initialValue = group.name, confirmLabel = store.t("save"), cancelLabel = store.t("cancel"), onDismiss = { renameGroupTarget = null }, onConfirm = { name -> store.renameBotGroup(group.id, name); renameGroupTarget = null }) }
    moveBotToGroupId?.let { targetBotId -> val pinned = targetBotId in store.botListLayout.pinnedIds; val currentGroupId = if (pinned) null else store.botListLayout.groupIdFor(targetBotId); BotMoveToGroupDialog(store = store, groups = store.botListLayout.groups, currentGroupId = currentGroupId, onDismiss = { moveBotToGroupId = null }, onSelectGroup = { gid -> store.moveBotToGroup(targetBotId, gid); moveBotToGroupId = null }, onCreateNewGroup = { moveBotToGroupId = null; createGroupForBotId = targetBotId; createGroupOpen = true }) }
    val listState = rememberLazyListState(); val scrolledTop by remember { derivedStateOf { listState.canScrollBackward } }; val scrolledBottom by remember { derivedStateOf { listState.canScrollForward } }; val keyboardController = LocalSoftwareKeyboardController.current; val haptic = LocalHapticFeedback.current; val takeoverBotIds by remember { derivedStateOf { store.takeovers.mapNotNullTo(HashSet()) { it.botId?.takeIf(String::isNotEmpty) } } }; val secretBotIds by remember { derivedStateOf { store.secrets.mapNotNullTo(HashSet()) { it.botId?.takeIf(String::isNotEmpty) } } }; val approvalBotIds by remember { derivedStateOf { store.approvals.mapNotNullTo(HashSet()) { it.botId?.takeIf(String::isNotEmpty) } } }; val questionBotIds by remember { derivedStateOf { store.questions.mapNotNullTo(HashSet()) { it.botId?.takeIf(String::isNotEmpty) } } }; fun handleDragStart(key: String) { draggingKey = key; dragOffsetY = 0f; dropTargetGroupId = null; haptic.performHapticFeedback(HapticFeedbackType.LongPress) }
    fun handleDragDelta(key: String, deltaY: Float) {
        if (draggingKey != key) return; dragOffsetY += deltaY; val visible = listState.layoutInfo.visibleItemsInfo; val current = visible.firstOrNull { it.key == key } ?: return; val centerY = current.offset + current.size / 2f + dragOffsetY; val hovered = visible.firstOrNull { info -> info.key != key && centerY >= info.offset && centerY <= info.offset + info.size } ?: run { dropTargetGroupId = null; return }; val targetKey = hovered.key as? String ?: return; val offsetDiff = (hovered.offset - current.offset).toFloat()
        when {
            key.startsWith("pinned_") && targetKey.startsWith("pinned_") -> { dropTargetGroupId = null; val draggedId = key.removePrefix("pinned_"); val targetId = targetKey.removePrefix("pinned_"); store.reorderPinned(draggedId, targetId); dragOffsetY -= offsetDiff; haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove) }; key.startsWith("bot_") && targetKey.startsWith("bot_") -> { dropTargetGroupId = null; val draggedId = key.removePrefix("bot_"); val targetId = targetKey.removePrefix("bot_"); store.reorderManualBot(draggedId, targetId); dragOffsetY -= offsetDiff; haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove) }; key.startsWith("bot_") && (targetKey.startsWith("group_") || targetKey.startsWith("group_empty_")) -> { val gid = if (targetKey.startsWith("group_empty_")) { targetKey.removePrefix("group_empty_") } else { targetKey.removePrefix("group_") }; dropTargetGroupId = gid }
            key.startsWith("group_") && targetKey.startsWith("group_") && !targetKey.startsWith("group_empty_") -> { dropTargetGroupId = null; val draggedGid = key.removePrefix("group_"); val targetGid = targetKey.removePrefix("group_"); store.reorderManualGroup(draggedGid, BotManualEntry.group(targetGid)); dragOffsetY -= offsetDiff; haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove) }; key.startsWith("group_") && targetKey.startsWith("bot_") -> { dropTargetGroupId = null; val draggedGid = key.removePrefix("group_"); val targetBotId = targetKey.removePrefix("bot_"); val ownerGid = store.botListLayout.groupIdFor(targetBotId); val targetEntry = if (ownerGid != null) BotManualEntry.group(ownerGid) else BotManualEntry.bot(targetBotId); store.reorderManualGroup(draggedGid, targetEntry); dragOffsetY -= offsetDiff; haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove) } else -> { dropTargetGroupId = null }
        }
    }
    fun handleDragEnd() { val activeKey = draggingKey; val targetGid = dropTargetGroupId; if (activeKey != null && activeKey.startsWith("bot_") && targetGid != null) { store.moveBotToGroup(activeKey.removePrefix("bot_"), targetGid); haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove) }; draggingKey = null; dragOffsetY = 0f; dropTargetGroupId = null }; fun groupHasAttention(members: List<ResolvedBotItem>): Boolean { if (members.any { it.id in takeoverBotIds || it.id in secretBotIds || it.id in approvalBotIds || it.id in questionBotIds }) return true; if (members.any { subBotHeaderSummary(store.tasks[it.id].orEmpty()).totalLiveCount > 0 }) return true; return members.any { it.bot.isBusy || it.bot.compacting } }
    fun groupHasUnread(members: List<ResolvedBotItem>): Boolean = members.any { (store.unread[it.id] ?: 0) > 0 || store.botReadStates[it.id]?.hasUnread == true || it.bot.unreadCount > 0 || it.bot.manualUnread }
    val dismissKeyboardOnScroll = remember(keyboardController) {
        object : NestedScrollConnection {
            override fun onPreScroll(available: Offset, source: NestedScrollSource): Offset { if (source == NestedScrollSource.UserInput && available.y != 0f) { keyboardController?.hide() }; return Offset.Zero }
        }
    }
    val searchPlaceholder = if (supportsGlobalSearch) store.t("searchBotAndMessages") else store.t("searchBot")
    val searchSectionBotsLabel = store.t("searchSectionBots")
    val searchSectionMessagesLabel = store.t("searchSectionMessages")
    val searchLoadMoreLabel = store.t("searchLoadMore")
    val searchNoMatchesLabel = store.t("searchNoMatches")
    @Composable fun SearchBarField(modifier: Modifier = Modifier) { Unit;
        OutlinedTextField(
            value = query,
            onValueChange = { query = it },
            placeholder = { Text(text = searchPlaceholder, color = p.mute, fontSize = PebbleFont.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis) },
            leadingIcon = { Icon(painter = painterResource(PebbleIcons.Search), contentDescription = null, tint = p.mute, modifier = Modifier.size(scaledIconDp(18.dp))) },
            trailingIcon = if (query.isNotEmpty()) {
                {
                    IconButton(onClick = { query = "" }) { Icon(painter = painterResource(PebbleIcons.Close), contentDescription = store.t("clear"), tint = p.mute, modifier = Modifier.size(scaledIconDp(16.dp))) }
                }
            } else { null },
            singleLine = true,
            textStyle = TextStyle(color = p.text, fontSize = PebbleFont.secondary),
            shape = CircleShape,
            colors = pebbleFieldColors(),
            modifier = modifier.fillMaxWidth(),
        )
    }
    fun openQuickDesktop() { val dest = resolveQuickDesktopDestination(takeovers = store.takeovers, targets = store.physicalDesktopTargets, activeDesktopTarget = store.activeDesktopTarget.target); if (dest.gridMode) { onOpenStandaloneDesktopGrid() } else { onOpenStandaloneDesktop(dest.target) } }
    val takeoverTargetIds by remember(store) {
        derivedStateOf {
            val physical = store.physicalDesktopTargets
            val selfId = store.effectiveSelfHostId
            HashSet<String>().apply {
                store.takeovers.forEach { to ->
                    val raw = to.target?.trim().orEmpty().ifEmpty { "local" }
                    add(raw)
                    add(ai.pebble.android.data.DesktopTargetHelpers.resolveBasePhysicalTarget(raw, physical, selfId))
                }
            }
        }
    }
    val sortedDesktopTargets by remember(store) { derivedStateOf { store.physicalDesktopTargets.sortedByDescending { it.id in takeoverTargetIds } } }
    val pinnedIdSet by remember(store) { derivedStateOf { store.botListLayout.pinnedIds.toHashSet() } }
    @Composable fun DesktopTargetsDropdownMenu(expanded: Boolean, onDismiss: () -> Unit) {
        if (!expanded) return
        DropdownMenu(expanded = true, onDismissRequest = onDismiss, containerColor = p.card) { sortedDesktopTargets.forEach { tr -> val label = store.desktopTargetDisplayName(tr); DropdownMenuItem(text = { Text(text = label, color = p.text, maxLines = 1, overflow = TextOverflow.Ellipsis) }, leadingIcon = { BadgedBox(badge = { if (tr.id in takeoverTargetIds) { Badge(containerColor = p.busy) } }) { Icon(painter = painterResource(PebbleIcons.DesktopWindows), contentDescription = null, tint = p.text2, modifier = Modifier.size(scaledIconDp(18.dp))) } }, onClick = { onDismiss(); onOpenStandaloneDesktop(tr.id) }) }; HorizontalDivider(color = p.s2); DropdownMenuItem(text = { Text(store.t("stageAllScreens"), color = p.text) }, leadingIcon = { Icon(painter = painterResource(PebbleIcons.Devices), contentDescription = null, tint = p.text2, modifier = Modifier.size(scaledIconDp(18.dp))) }, onClick = { onDismiss(); onOpenStandaloneDesktopGrid() }) }
    }
    @Composable fun DesktopShortcutIconButton(tint: Color, tag: String) {
        Box {
            IconButton(onClick = { if (store.physicalDesktopTargets.size > 1) { desktopMenuOpen = true } else { openQuickDesktop() } }, enabled = store.isConnected, modifier = Modifier.testTag(tag)) { BadgedBox(badge = { if (store.takeovers.isNotEmpty()) { Badge(containerColor = p.busy) } }) { Icon(painter = painterResource(PebbleIcons.DesktopWindows), contentDescription = store.t("remoteDesktop"), tint = if (store.isConnected) tint else p.mute, modifier = Modifier.size(scaledIconDp(20.dp))) } }
            DesktopTargetsDropdownMenu(expanded = desktopMenuOpen, onDismiss = { desktopMenuOpen = false })
        }
    }
    @Composable fun SortMenuAction() {
        Box {
            IconButton(onClick = { sortMenuOpen = true }) { Icon(painter = painterResource(PebbleIcons.SwapVert), contentDescription = store.t("sortBots"), tint = p.text2, modifier = Modifier.size(scaledIconDp(20.dp))) }
            if (sortMenuOpen) {
                DropdownMenu(expanded = true, onDismissRequest = { sortMenuOpen = false }, containerColor = p.card) {
                    DropdownMenuItem(text = { Text(store.t("sortByRecent"), color = p.text) }, trailingIcon = { if (store.sortMode == BotSortMode.RECENT) { Icon(painterResource(PebbleIcons.Check), contentDescription = null, tint = p.accent, modifier = Modifier.size(scaledIconDp(16.dp))) } }, onClick = { store.updateSortMode(BotSortMode.RECENT); sortMenuOpen = false }); DropdownMenuItem(text = { Text(store.t("sortManual"), color = p.text) }, trailingIcon = { if (store.sortMode == BotSortMode.MANUAL) { Icon(painterResource(PebbleIcons.Check), contentDescription = null, tint = p.accent, modifier = Modifier.size(scaledIconDp(16.dp))) } }, onClick = { store.updateSortMode(BotSortMode.MANUAL); sortMenuOpen = false }); HorizontalDivider(color = p.s2); DropdownMenuItem(text = { Text(store.t("botGroupNew"), color = p.text) }, leadingIcon = { Icon(painterResource(PebbleIcons.Folder), contentDescription = null, tint = p.text2, modifier = Modifier.size(scaledIconDp(18.dp))) }, onClick = { sortMenuOpen = false; createGroupForBotId = null; createGroupOpen = true })
                }
            }
        }
    }
    fun LazyListScope.botListItems(includeSearchBar: Boolean) {
        if (includeSearchBar) { item(key = "search_bar", contentType = "search_bar") { Row(modifier = Modifier .fillMaxWidth() .padding(top = 2.dp, bottom = 6.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) { SearchBarField(modifier = Modifier.weight(1f)); SortMenuAction() } } }
        val showConnBanner = store.connState == ConnState.ERROR || (store.connState == ConnState.CONNECTING && showDelayedConnecting)
        if (showConnBanner) {
            item(key = "connection_notice", contentType = "banner") {
                val isErr = store.connState == ConnState.ERROR
                Surface(color = if (isErr) p.pink else p.s1, shape = PebbleDimens.rowShape, modifier = Modifier.fillMaxWidth().padding(bottom = 4.dp)) {
                    AdaptiveBannerRow(
                        modifier = Modifier.padding(horizontal = 12.dp, vertical = 10.dp),
                        content = {
                            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                if (!isErr) { CircularProgressIndicator(modifier = Modifier.size(16.dp), strokeWidth = 2.dp, color = p.text2) }
                                Text(text = if (isErr) { store.connError.ifEmpty { store.t("connFailed") } } else { store.t("connectingHost") }, color = if (isErr) p.pinkInk else p.text2, fontSize = PebbleFont.secondary, fontWeight = if (isErr) FontWeight.Medium else FontWeight.Normal, maxLines = 3, overflow = TextOverflow.Ellipsis)
                            }
                        },
                        actions = {
                            val showTsShortcut = !store.tsBound && store.mobileTailscale?.state != "running"
                            if (isErr) {
                                Button(onClick = { scope.launch { store.reconnect() } }, colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent), contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp)) {
                                    Text(text = store.t("retry"), fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                }
                                if (showTsShortcut) {
                                    OutlinedButton(onClick = onOpenLocalNetwork, contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp)) {
                                        Text(text = store.t("tsSlowShortcutBtn"), color = p.text, fontSize = PebbleFont.caption, fontWeight = FontWeight.Medium, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                    }
                                }
                                OutlinedButton(onClick = onOpenConnect, contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp)) {
                                    Text(text = store.t("switchHost"), color = p.text, fontSize = PebbleFont.caption, fontWeight = FontWeight.Medium, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                }
                            } else {
                                if (showTsShortcut) {
                                    TextButton(onClick = onOpenLocalNetwork, contentPadding = PaddingValues(horizontal = 8.dp)) {
                                        Text(text = store.t("tsSlowShortcutBtn"), color = p.accent, fontSize = PebbleFont.caption, fontWeight = FontWeight.Medium, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                    }
                                }
                                TextButton(onClick = onOpenConnect, contentPadding = PaddingValues(horizontal = 8.dp)) {
                                    Text(text = store.t("switchHost"), color = p.text2, fontSize = PebbleFont.caption, fontWeight = FontWeight.Medium, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                }
                            }
                        },
                    )
                }
            }
        }
        if (store.showCompatBanner) {
            item(key = "compat_notice", contentType = "banner") {
                val req = store.isClientUpgradeRequired
                val apkState = store.clientApkUpdateState
                val latestClientVer = store.latestClientUpdateVersion
                Surface(color = if (req) p.pink else p.s1, shape = PebbleDimens.rowShape, modifier = Modifier.fillMaxWidth().padding(bottom = 4.dp)) {
                    AdaptiveBannerRow(
                        modifier = Modifier.padding(horizontal = 12.dp, vertical = 10.dp),
                        content = {
                            Text(text = store.compatBannerText, color = if (req) p.pinkInk else p.text2, fontSize = PebbleFont.secondary, maxLines = 3, overflow = TextOverflow.Ellipsis)
                        },
                        actions = {
                            when (apkState) {
                                is ClientApkUpdateState.Downloading -> {
                                    CircularProgressIndicator(modifier = Modifier.size(16.dp), strokeWidth = 2.dp, color = p.accent)
                                }
                                is ClientApkUpdateState.ReadyToInstall -> {
                                    TextButton(onClick = { ApkSelfUpdater.launchInstall(context, apkState.apkFile) }, contentPadding = PaddingValues(horizontal = 8.dp)) {
                                        Text(store.t("clientUpdateInstallBtn", mapOf("version" to apkState.version)), color = p.accent, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                    }
                                }
                                is ClientApkUpdateState.PermissionRequired -> {
                                    TextButton(onClick = {
                                        store.refreshClientApkInstallPermission(context)
                                        if (store.clientApkUpdateState is ClientApkUpdateState.PermissionRequired) {
                                            runCatching { context.startActivity(apkState.settingsIntent) }
                                        } else {
                                            ApkSelfUpdater.launchInstall(context, apkState.apkFile)
                                        }
                                    }, contentPadding = PaddingValues(horizontal = 8.dp)) {
                                        Text(store.t("clientUpdateAllowInstallBtn"), color = p.accent, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                    }
                                }
                                else -> {
                                    TextButton(onClick = {
                                        if (latestClientVer.isNotEmpty()) {
                                            store.downloadClientApkUpdate(context, latestClientVer)
                                        } else {
                                            store.onOpenExternalUrl?.invoke("https://github.com/jarvisluk/Pebble-Bot/releases/latest")
                                        }
                                    }, contentPadding = PaddingValues(horizontal = 8.dp)) {
                                        Text(store.t("clientUpdateDownloadBtn"), color = p.accent, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                    }
                                }
                            }
                            if (!req) {
                                TextButton(onClick = { store.dismissCompatBanner() }, contentPadding = PaddingValues(horizontal = 8.dp)) {
                                    Text(store.t("dismiss"), color = p.text2, fontSize = PebbleFont.caption, fontWeight = FontWeight.Medium, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                }
                            }
                        },
                    )
                }
            }
        }
        if (store.showClientApkBanner) {
            item(key = "client_apk_notice", contentType = "banner") {
                val apkState = store.clientApkUpdateState
                val latestClientVer = store.latestClientUpdateVersion
                Surface(color = p.s1, shape = PebbleDimens.rowShape, modifier = Modifier.fillMaxWidth().padding(bottom = 4.dp)) {
                    AdaptiveBannerRow(
                        modifier = Modifier.padding(horizontal = 12.dp, vertical = 10.dp),
                        content = {
                            when (apkState) {
                                is ClientApkUpdateState.Downloading -> {
                                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                        CircularProgressIndicator(modifier = Modifier.size(16.dp), strokeWidth = 2.dp, color = p.accent)
                                        Text(text = store.t("clientUpdateDownloading", mapOf("version" to apkState.version, "progress" to apkState.progress)), color = p.text2, fontSize = PebbleFont.secondary, maxLines = 3, overflow = TextOverflow.Ellipsis)
                                    }
                                }
                                is ClientApkUpdateState.ReadyToInstall -> {
                                    Text(text = store.t("clientUpdateNewerAvailable", mapOf("version" to apkState.version)), color = p.text2, fontSize = PebbleFont.secondary, maxLines = 3, overflow = TextOverflow.Ellipsis)
                                }
                                is ClientApkUpdateState.PermissionRequired -> {
                                    Text(text = store.t("clientUpdatePermissionNeeded"), color = p.text2, fontSize = PebbleFont.secondary, maxLines = 3, overflow = TextOverflow.Ellipsis)
                                }
                                is ClientApkUpdateState.Error -> {
                                    Text(text = apkState.message, color = p.danger, fontSize = PebbleFont.secondary, maxLines = 3, overflow = TextOverflow.Ellipsis)
                                }
                                is ClientApkUpdateState.Idle -> {
                                    Text(text = store.t("clientUpdateNewerAvailable", mapOf("version" to latestClientVer)), color = p.text2, fontSize = PebbleFont.secondary, maxLines = 3, overflow = TextOverflow.Ellipsis)
                                }
                            }
                        },
                        actions = {
                            when (apkState) {
                                is ClientApkUpdateState.Downloading -> Unit
                                is ClientApkUpdateState.ReadyToInstall -> {
                                    TextButton(onClick = { ApkSelfUpdater.launchInstall(context, apkState.apkFile) }, contentPadding = PaddingValues(horizontal = 8.dp)) {
                                        Text(store.t("clientUpdateInstallBtn", mapOf("version" to apkState.version)), color = p.accent, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                    }
                                }
                                is ClientApkUpdateState.PermissionRequired -> {
                                    TextButton(onClick = {
                                        store.refreshClientApkInstallPermission(context)
                                        if (store.clientApkUpdateState is ClientApkUpdateState.PermissionRequired) {
                                            runCatching { context.startActivity(apkState.settingsIntent) }
                                        } else {
                                            ApkSelfUpdater.launchInstall(context, apkState.apkFile)
                                        }
                                    }, contentPadding = PaddingValues(horizontal = 8.dp)) {
                                        Text(store.t("clientUpdateAllowInstallBtn"), color = p.accent, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                    }
                                }
                                is ClientApkUpdateState.Error -> {
                                    TextButton(onClick = { store.downloadClientApkUpdate(context, apkState.version) }, contentPadding = PaddingValues(horizontal = 8.dp)) {
                                        Text(store.t("clientUpdateRetryBtn"), color = p.accent, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                    }
                                    TextButton(onClick = { store.dismissClientApkBanner() }, contentPadding = PaddingValues(horizontal = 8.dp)) {
                                        Text(store.t("dismiss"), color = p.text2, fontSize = PebbleFont.caption, fontWeight = FontWeight.Medium, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                    }
                                }
                                is ClientApkUpdateState.Idle -> {
                                    TextButton(onClick = { store.downloadClientApkUpdate(context, latestClientVer) }, contentPadding = PaddingValues(horizontal = 8.dp)) {
                                        Text(store.t("clientUpdateDownloadBtn"), color = p.accent, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                    }
                                    TextButton(onClick = { store.dismissClientApkBanner() }, contentPadding = PaddingValues(horizontal = 8.dp)) {
                                        Text(store.t("dismiss"), color = p.text2, fontSize = PebbleFont.caption, fontWeight = FontWeight.Medium, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                    }
                                }
                            }
                        },
                    )
                }
            }
        }
        if (store.showUpdateBanner) {
            val latest = store.updateStatus?.latest; val ver = latest?.tag?.takeIf { it.isNotBlank() } ?: "v${latest?.version.orEmpty()}"
            item(key = "update_notice", contentType = "banner") {
                Surface(color = p.s1, shape = PebbleDimens.rowShape, modifier = Modifier.fillMaxWidth().padding(bottom = 4.dp)) {
                    AdaptiveBannerRow(
                        modifier = Modifier.padding(horizontal = 12.dp, vertical = 10.dp),
                        content = { Text(text = store.t("updateBannerText", mapOf("version" to ver)), color = p.text2, fontSize = PebbleFont.secondary, maxLines = 3, overflow = TextOverflow.Ellipsis) },
                        actions = {
                            if (!latest?.url.isNullOrBlank()) {
                                val releaseUrl = latest.url
                                TextButton(onClick = { store.onOpenExternalUrl?.invoke(releaseUrl) }, contentPadding = PaddingValues(horizontal = 8.dp)) {
                                    Text(store.t("updateBannerView"), color = p.accent, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                }
                            }
                            TextButton(onClick = { store.dismissUpdateBanner() }, contentPadding = PaddingValues(horizontal = 8.dp)) {
                                Text(store.t("dismiss"), color = p.text2, fontSize = PebbleFont.caption, fontWeight = FontWeight.Medium, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                            }
                        },
                    )
                }
            }
        }
        if (compact && store.effectiveOfflinePrimaryHosts.isNotEmpty()) {
            item(key = "primary_host_offline_notice", contentType = "banner") {
                Surface(color = p.s1, shape = PebbleDimens.rowShape, modifier = Modifier.fillMaxWidth().padding(bottom = 4.dp)) {
                    Box(modifier = Modifier.padding(12.dp)) {
                        PrimaryHostOfflineBanner(store = store, embeddedInCard = true, onOpenDevices = onOpenSettings)
                    }
                }
            }
        }
        if (compact && store.systemAlerts.isNotEmpty()) {
            item(key = "system_alerts_notice", contentType = "banner") {
                Surface(color = p.s1, shape = PebbleDimens.rowShape, modifier = Modifier.fillMaxWidth().padding(bottom = 4.dp)) {
                    Box(modifier = Modifier.padding(12.dp)) {
                        SystemAlertsBanner(store = store, embeddedInCard = true, onOpenAlert = onOpenSystemAlert)
                    }
                }
            }
        }
        if (compact && store.activeTravelTimezoneChange != null) {
            item(key = "travel_timezone_notice", contentType = "banner") {
                Surface(color = p.s1, shape = PebbleDimens.rowShape, modifier = Modifier.fillMaxWidth().padding(bottom = 4.dp)) {
                    Box(modifier = Modifier.padding(12.dp)) {
                        TravelTimezoneBanner(store = store, embeddedInCard = true)
                    }
                }
            }
        }
        val totalRoutineErrs = store.totalRoutineErrors
        if (totalRoutineErrs > 0) {
            item(key = "routine_errors_notice", contentType = "banner") {
                Surface(color = p.pink, shape = PebbleDimens.rowShape, modifier = Modifier.fillMaxWidth().padding(bottom = 4.dp).testTag("botlist.routine_errors_banner")) {
                    AdaptiveBannerRow(
                        modifier = Modifier.padding(horizontal = 12.dp, vertical = 10.dp),
                        content = { Text(text = store.t("rtBannerErrors", mapOf("n" to totalRoutineErrs)), color = p.pinkInk, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium, maxLines = 3, overflow = TextOverflow.Ellipsis) },
                        actions = {
                            TextButton(onClick = onOpenRoutines, contentPadding = PaddingValues(horizontal = 8.dp)) {
                                Text(store.t("updateBannerView"), color = p.pinkInk, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                            }
                        },
                    )
                }
            }
        }
        val to = if (compact) store.takeovers.firstOrNull() else null
        if (to != null) {
            val matchedTask = to.taskId?.takeIf { it.isNotBlank() }?.let { tid ->
                to.botId?.let { bid -> store.tasks[bid]?.firstOrNull { it.id == tid } }
                    ?: store.tasks.values.firstNotNullOfOrNull { list -> list.firstOrNull { it.id == tid } }
            }
            val takeoverTarget = StageStateOps.resolveTakeoverTarget(to, matchedTask)
            val deviceName = StageStateOps.resolveTakeoverDeviceName(
                takeover = to,
                task = matchedTask,
                desktopTargets = store.desktopTargets,
                nodes = store.nodes,
                selfDeviceName = store.effectiveSelfDeviceName,
            )
            val botLabel = to.botName.orEmpty().trim()
            val titleText = listOfNotNull(
                store.t("takeoverTitle"),
                deviceName.takeIf { it.isNotEmpty() },
                botLabel.takeIf { it.isNotEmpty() },
            ).joinToString(" · ")
            val reasonText = to.reason.orEmpty().trim()
            item(key = "takeover_${to.id}", contentType = "banner") {
                Surface(color = p.s1, shape = PebbleDimens.rowShape, modifier = Modifier.fillMaxWidth().padding(bottom = 4.dp)) {
                    AdaptiveBannerRow(
                        modifier = Modifier.padding(horizontal = 12.dp, vertical = 8.dp),
                        horizontalSpacing = 6.dp,
                        verticalSpacing = 6.dp,
                        content = {
                            ai.pebble.android.ui.theme.TakeoverBannerContent(
                                takeoverId = to.id,
                                titleText = titleText,
                                reasonText = reasonText,
                                expandLabel = store.t("expand"),
                                collapseLabel = store.t("collapse"),
                                iconTint = p.busyInk,
                                titleColor = p.text,
                                reasonColor = p.text2,
                                toggleColor = p.mute,
                                modifier = Modifier.fillMaxWidth(),
                            )
                        },
                        actions = {
                            TextButton(onClick = { scope.launch { runCatching { store.cancelTakeover(to.id) } } }, contentPadding = PaddingValues(horizontal = 8.dp)) { Text(store.t("cancel"), color = p.text2, fontSize = PebbleFont.caption, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis) }
                            OutlinedButton(onClick = { scope.launch { runCatching { store.resolveTakeover(to.id) } } }, contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp)) { Text(store.t("resumeShort"), color = p.text, fontSize = PebbleFont.caption, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis) }
                            Button(onClick = { onOpenDesktop(takeoverTarget, to.botId) }, colors = ButtonDefaults.buttonColors(containerColor = p.busy, contentColor = p.onBusy), contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp)) { Text(store.t("subBotHandleAction"), fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis) }
                        },
                    )
                }
            }
        }
        fun LazyListScope.emitBotRow(itemKey: String, entry: ResolvedBotItem, pinned: Boolean, draggable: Boolean) {
            item(key = itemKey, contentType = "bot_row") {
                val bot = entry.bot; val isUnread = (store.unread[bot.id] ?: 0) > 0 || store.botReadStates[bot.id]?.hasUnread == true; val parentSelected = !compact && selectedBotId == bot.id; val isDragging = draggingKey == itemKey; BotListRow(store = store, bot = bot, index = entry.rawIndex, selected = parentSelected, pinned = pinned, isUnread = isUnread, hasTakeover = bot.id in takeoverBotIds, hasSecret = bot.id in secretBotIds, hasApproval = bot.id in approvalBotIds, hasQuestion = bot.id in questionBotIds, showDragHandle = draggable, onDragStart = { handleDragStart(itemKey) }, onDragDelta = { delta -> handleDragDelta(itemKey, delta) }, onDragEnd = { handleDragEnd() }, onClick = { onSelectBot(bot.id) }, onTogglePin = { haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove); store.togglePin(bot.id) }, onToggleUnread = { haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove); store.toggleUnread(bot.id) }, onMoveToGroup = { moveBotToGroupId = bot.id }, onDelete = if (store.bots.size > 1 && !bot.isPrimary) { { confirm = ConfirmItem(title = store.t("deleteBotTitle", mapOf("name" to bot.displayName)), message = store.t("deleteBotDesc")) { scope.launch { runCatching { store.deleteBot(bot.id); onDeletedBot(bot.id) } } } } } else null, modifier = Modifier.animateItem(placementSpec = BotListPlacementSpring).zIndex(if (isDragging) 2f else 0f) .graphicsLayer { if (isDragging) { translationY = dragOffsetY; scaleX = 1.02f; scaleY = 1.02f; shadowElevation = 10f } })
            }
        }
        val trimmedQuery = query.trim()
        val hasGlobalSearchSection = resolved.isSearching && supportsGlobalSearch && store.isConnected
        if (resolved.isSearching) {
            val matchedBots = resolved.searchResults
            if (matchedBots.isNotEmpty()) {
                if (hasGlobalSearchSection) {
                    item(key = "search_section_bots", contentType = "search_section") {
                        GlobalSearchSectionHeader(title = searchSectionBotsLabel, count = matchedBots.size)
                    }
                }
                matchedBots.forEach { entry -> emitBotRow(itemKey = "search_${entry.id}", entry = entry, pinned = entry.id in pinnedIdSet, draggable = false) }
            }
            if (hasGlobalSearchSection) {
                item(key = "search_section_messages", contentType = "search_section") {
                    GlobalSearchSectionHeader(
                        title = searchSectionMessagesLabel,
                        count = if (globalSearchStatus == ChatSearchStatus.Done && globalSearchTotal > 0) globalSearchTotal else null,
                        modifier = Modifier.padding(top = if (matchedBots.isNotEmpty()) 8.dp else 0.dp),
                    )
                }
                if (globalSearchStatus == ChatSearchStatus.Loading) {
                    item(key = "global_search_loading", contentType = "search_loading") {
                        LinearProgressIndicator(
                            modifier = Modifier.fillMaxWidth().padding(horizontal = 10.dp, vertical = 6.dp),
                            color = p.text2,
                            trackColor = p.s1,
                        )
                    }
                } else if (globalSearchStatus == ChatSearchStatus.Failed) {
                    item(key = "global_search_failed", contentType = "search_status") {
                        Text(
                            text = store.t("chatSearchFailed"),
                            color = p.mute,
                            fontSize = PebbleFont.secondary,
                            modifier = Modifier.padding(horizontal = 10.dp, vertical = 10.dp),
                        )
                    }
                } else if (globalSearchHits.isNotEmpty()) {
                    globalSearchHits.forEachIndexed { idx, hit ->
                        val hitBotId = hit.botId.orEmpty().trim()
                        if (hitBotId.isNotEmpty() && hit.messageId.isNotBlank()) {
                            item(key = "global_hit_${hitBotId}_${hit.messageId}_$idx", contentType = "global_search_hit") {
                                GlobalSearchHitRow(
                                    store = store,
                                    hit = hit,
                                    query = trimmedQuery,
                                    onClick = {
                                        keyboardController?.hide()
                                        onSelectGlobalMessage(hitBotId, hit.messageId)
                                    },
                                )
                            }
                        }
                    }
                    if (globalSearchHasMore && globalSearchNextBefore.isNotBlank()) {
                        item(key = "global_search_load_more", contentType = "search_load_more") {
                            Box(modifier = Modifier.fillMaxWidth().padding(vertical = 4.dp), contentAlignment = Alignment.Center) {
                                TextButton(
                                    onClick = ::loadMoreGlobalSearch,
                                    enabled = !globalSearchLoadingMore,
                                ) {
                                    if (globalSearchLoadingMore) {
                                        CircularProgressIndicator(modifier = Modifier.size(14.dp), strokeWidth = 1.8.dp, color = p.text2)
                                        Spacer(Modifier.width(8.dp))
                                    }
                                    Text(text = searchLoadMoreLabel, color = p.text2, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium)
                                }
                            }
                        }
                    }
                }
            }
            val showEmptySearch = matchedBots.isEmpty() && (!hasGlobalSearchSection || (globalSearchStatus == ChatSearchStatus.Done && globalSearchHits.isEmpty()))
            if (showEmptySearch) {
                item(key = "empty", contentType = "empty") {
                    Column(modifier = Modifier .fillMaxWidth() .padding(horizontal = 24.dp, vertical = 48.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(10.dp)) { Icon(painter = painterResource(PebbleIcons.Search), contentDescription = null, tint = p.mute, modifier = Modifier.size(scaledIconDp(44.dp))); Text(text = if (hasGlobalSearchSection) searchNoMatchesLabel else store.t("noMatchedBots"), color = p.mute, fontSize = PebbleFont.body) }
                }
            }
        } else if (resolved.isEmpty) {
            if (!showConnBanner && store.connState != ConnState.CONNECTING) {
                item(key = "empty", contentType = "empty") {
                    val emptyText = when {
                        store.connState == ConnState.CONNECTING -> store.t("connectingHost")
                        store.connState == ConnState.ERROR -> store.connError.ifEmpty { store.t("connFailed") }
                        else -> store.t("noBotsYet")
                    }
                    Column(modifier = Modifier .fillMaxWidth() .padding(horizontal = 24.dp, vertical = 48.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(10.dp)) { Icon(painter = painterResource(PebbleIcons.Chat), contentDescription = null, tint = p.mute, modifier = Modifier.size(scaledIconDp(44.dp))); Text(text = emptyText, color = p.mute, fontSize = PebbleFont.body) }
                }
            }
        } else {
            val canReorderPinned = resolved.pinned.size > 1
            resolved.pinned.forEach { entry -> emitBotRow(itemKey = "pinned_${entry.id}", entry = entry, pinned = true, draggable = canReorderPinned) }
            if (resolved.showPinnedDivider) { item(key = "pinned_divider", contentType = "pinned_divider") { BotListPinnedDivider(modifier = Modifier.animateItem(placementSpec = BotListPlacementSpring)) } }
            if (store.sortMode == BotSortMode.RECENT) { resolved.recentUnpinned.forEach { entry -> emitBotRow(itemKey = "recent_${entry.id}", entry = entry, pinned = false, draggable = false) } } else {
                resolved.manualItems.forEach { manualItem ->
                    when (manualItem) {
                        is ResolvedManualItem.BotEntry -> { emitBotRow(itemKey = "bot_${manualItem.item.id}", entry = manualItem.item, pinned = false, draggable = true) }
                        is ResolvedManualItem.GroupEntry -> {
                            val group = manualItem.group; val members = manualItem.members; val headerKey = "group_${group.id}"
                            item(key = headerKey, contentType = "group_header") { val isDragging = draggingKey == headerKey; BotGroupHeaderRow(store = store, group = group, memberCount = members.size, hasAttention = groupHasAttention(members), hasUnread = groupHasUnread(members), isDropTarget = dropTargetGroupId == group.id, showDragHandle = true, onToggle = { haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove); store.toggleBotGroupCollapsed(group.id) }, onRename = { renameGroupTarget = group }, onDissolve = { haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove); store.dissolveBotGroup(group.id) }, onDragStart = { handleDragStart(headerKey) }, onDragDelta = { delta -> handleDragDelta(headerKey, delta) }, onDragEnd = { handleDragEnd() }, modifier = Modifier.padding(top = 4.dp).animateItem(placementSpec = BotListPlacementSpring).zIndex(if (isDragging) 2f else 0f) .graphicsLayer { if (isDragging) { translationY = dragOffsetY; scaleX = 1.02f; scaleY = 1.02f; shadowElevation = 8f } }) }
                            if (!group.collapsed) { if (members.isEmpty()) { item(key = "group_empty_${group.id}", contentType = "group_empty") { BotGroupEmptyDropRow(hint = store.t("botGroupEmptyHint"), isDropTarget = dropTargetGroupId == group.id, modifier = Modifier.animateItem(placementSpec = BotListPlacementSpring)) } } else { members.forEach { member -> emitBotRow(itemKey = "bot_${member.id}", entry = member, pinned = false, draggable = true) } } }
                        }
                    }
                }
            }
        }
    }
    if (compact) {
        val topBarScrollBehavior = TopAppBarDefaults.pinnedScrollBehavior(); LaunchedEffect(scrolledTop) { if (!scrolledTop) { topBarScrollBehavior.state.contentOffset = 0f } }
        Scaffold(
            modifier = Modifier.fillMaxSize(),
            containerColor = p.page,
            topBar = {
                TopAppBar(
                    scrollBehavior = topBarScrollBehavior,
                    colors = pebbleTopAppBarColors(containerColor = p.page, scrolledContainerColor = p.card),
                    title = { Text(text = "Pebble", color = p.text, fontSize = PebbleFont.title, fontWeight = FontWeight.Bold, maxLines = 1) },
                    actions = {
                        DesktopShortcutIconButton(tint = p.text, tag = "botlist.toolbar.desktop")
                        if (onCreateBot != null) {
                            IconButton(onClick = onCreateBot, modifier = Modifier.testTag("botlist.toolbar.newbot")) { Icon(painter = painterResource(PebbleIcons.Add), contentDescription = store.t("newBot"), tint = p.text, modifier = Modifier.size(scaledIconDp(20.dp))) }
                        }
                        IconButton(onClick = onOpenSettings, modifier = Modifier.testTag("botlist.toolbar.settings")) { Icon(painter = painterResource(PebbleIcons.Settings), contentDescription = store.t("settings"), tint = p.text, modifier = Modifier.size(scaledIconDp(20.dp))) }
                    },
                )
            },
        ) { innerPadding -> PullToRefreshBox(isRefreshing = refreshing, onRefresh = { refreshing = true; scope.launch { runCatching { if (store.isConnected) store.refreshBots() else store.reconnect() }; refreshing = false } }, modifier = Modifier.fillMaxSize().padding(innerPadding)) { LazyColumn(state = listState, modifier = Modifier .fillMaxSize() .nestedScroll(topBarScrollBehavior.nestedScrollConnection) .nestedScroll(dismissKeyboardOnScroll), contentPadding = PaddingValues(start = 12.dp, end = 12.dp, top = 4.dp, bottom = 16.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) { botListItems(includeSearchBar = true) } } }
    } else {
        Column(modifier = Modifier .fillMaxSize() .background(p.card)) { Unit;
            Row(modifier = Modifier .fillMaxWidth() .statusBarsPadding() .padding(start = 16.dp, end = 6.dp, top = 6.dp, bottom = 2.dp), verticalAlignment = Alignment.CenterVertically) { Unit;
                Text(text = "Pebble", color = p.text, fontSize = PebbleFont.title, fontWeight = FontWeight.Bold, maxLines = 1, modifier = Modifier.weight(1f))
                if (onCreateBot != null) {
                    IconButton(onClick = onCreateBot, modifier = Modifier.testTag("sidebar.toolbar.newbot")) { Icon(painter = painterResource(PebbleIcons.Add), contentDescription = store.t("newBot"), tint = p.text, modifier = Modifier.size(scaledIconDp(20.dp))) }
                }
            }
            Row(modifier = Modifier .fillMaxWidth() .padding(horizontal = 12.dp, vertical = 6.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) { SearchBarField(modifier = Modifier.weight(1f)); SortMenuAction() }
            ScrollEdgeDivider(visible = scrolledTop)
            PullToRefreshBox(isRefreshing = refreshing, onRefresh = { refreshing = true; scope.launch { runCatching { if (store.isConnected) store.refreshBots() else store.reconnect() }; refreshing = false } }, modifier = Modifier.weight(1f).fillMaxWidth()) { LazyColumn(state = listState, modifier = Modifier .fillMaxSize() .nestedScroll(dismissKeyboardOnScroll), contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) { botListItems(includeSearchBar = false); item(key = "bottom_spacer", contentType = "spacer") { Spacer(Modifier.height(8.dp)) } } }
            ScrollEdgeDivider(visible = scrolledBottom)
            Row(modifier = Modifier .fillMaxWidth() .navigationBarsPadding() .padding(horizontal = 10.dp, vertical = 6.dp), verticalAlignment = Alignment.CenterVertically) { Unit;
                Box(modifier = Modifier.weight(1f)) { TextButton(onClick = { if (store.desktopTargets.size > 1) { desktopMenuOpen = true } else { openQuickDesktop() } }, enabled = store.isConnected, colors = ButtonDefaults.textButtonColors(contentColor = p.text, disabledContentColor = p.mute), contentPadding = PaddingValues(horizontal = 8.dp, vertical = 6.dp), modifier = Modifier.testTag("sidebar.footer.desktop")) { BadgedBox(badge = { if (store.takeovers.isNotEmpty()) { Badge(containerColor = p.busy) } }) { Icon(painter = painterResource(PebbleIcons.DesktopWindows), contentDescription = null, modifier = Modifier.size(scaledIconDp(17.dp))) }; Spacer(Modifier.width(6.dp)); Text(text = store.t("remoteDesktop"), fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis) }; DesktopTargetsDropdownMenu(expanded = desktopMenuOpen, onDismiss = { desktopMenuOpen = false }) }
                Spacer(Modifier.width(4.dp))
                TextButton(onClick = onOpenSettings, colors = ButtonDefaults.textButtonColors(contentColor = p.text2), contentPadding = PaddingValues(horizontal = 8.dp, vertical = 6.dp), modifier = Modifier.testTag("sidebar.footer.settings")) { Icon(painterResource(PebbleIcons.Settings), contentDescription = null, modifier = Modifier.size(scaledIconDp(17.dp))); Spacer(Modifier.width(5.dp)); Text(text = store.t("settings"), fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis) }
            }
        }
    }
}
@Immutable internal data class BotRowLiveSummary(val lastTool: String, val interimKind: String?)
internal fun deriveBotRowLiveSummary(liveTurn: ai.pebble.android.data.LiveTurn?): BotRowLiveSummary =
    BotRowLiveSummary(lastTool = liveTurn?.lastTool.orEmpty(), interimKind = liveTurn?.interimKind)
@OptIn(ExperimentalFoundationApi::class) @Composable
private fun BotListRow(store: PebbleStore, bot: BotStatus, index: Int, selected: Boolean, pinned: Boolean, isUnread: Boolean, hasTakeover: Boolean, hasSecret: Boolean, hasApproval: Boolean, hasQuestion: Boolean, showDragHandle: Boolean, onDragStart: () -> Unit, onDragDelta: (Float) -> Unit, onDragEnd: () -> Unit, onClick: () -> Unit, onTogglePin: () -> Unit, onToggleUnread: () -> Unit, onMoveToGroup: () -> Unit, onDelete: (() -> Unit)?, modifier: Modifier = Modifier) { Unit;
    val p = LocalPalette.current; var menuOpen by remember { mutableStateOf(false) }; val lastMsg = store.last[bot.id]; val readState = store.botReadStates[bot.id]; val unreadCount = if (store.serverSupportsReadSync) (readState?.unreadCount ?: bot.unreadCount) else (store.unread[bot.id] ?: 0); val manualUnreadOnly = store.serverSupportsReadSync && unreadCount == 0 && (readState?.manualUnread == true || bot.manualUnread); val tool = store.tools[bot.id].orEmpty(); val liveRowSummary by remember(store, bot.id) { derivedStateOf { deriveBotRowLiveSummary(store.liveTurns[bot.id]) } }; val liveLastTool = liveRowSummary.lastTool; val activeTool = liveLastTool.ifEmpty { tool }; val waitingHuman = hasTakeover || hasSecret || hasApproval || hasQuestion; val botTasks = store.tasks[bot.id]; val subSummary = remember(botTasks) { subBotHeaderSummary(botTasks.orEmpty()) }; val hasLiveSub = subSummary.totalLiveCount > 0; val mainWorking = bot.isBusy || bot.compacting; val avatarMood = when { waitingHuman -> "wait"; mainWorking -> pebbleMoodFor(activeTool, liveRowSummary.interimKind, false); else -> "" }
    val pendingWakeupCount = store.pendingWakeupCountFor("bot", bot.id, fallback = bot.pendingWakeups)
    val previewColor = when {
        waitingHuman || mainWorking || hasLiveSub -> p.busyInk; bot.routineErrorCount > 0 -> p.danger
        pendingWakeupCount > 0 -> p.mute
        lastMsg != null -> p.text2
        else -> p.mute
    }
    val lastMsgPreview = remember(lastMsg, store.langRevision) { lastMsg?.let { formatLastMessagePreview(it) { key -> store.t(key) } }.orEmpty() }; val shortTime = remember(lastMsg?.createdAt, store.langRevision) { formatShortTime(lastMsg?.createdAt) }
    val preview = when {
        hasTakeover -> store.t("takeoverWaitingBadge")
        hasSecret -> store.t("secretWaitingBadge")
        hasApproval -> store.t("approvalWaitingBadge")
        hasQuestion -> store.t("questionWaitingBadge")
        subSummary.blockedCount > 0 -> store.t("subBotBlockedCount", mapOf("n" to subSummary.blockedCount))
        mainWorking -> {
            val mainWorkPreview = when {
                bot.compacting -> store.t("ctxCompactingStatus")
                activeTool.isNotEmpty() -> store.t("callingTool", mapOf("tool" to activeTool))
                else -> store.t("processing")
            }
            if (subSummary.runningCount > 0) "$mainWorkPreview · ${store.t("subBotRunningCount", mapOf("n" to subSummary.runningCount))}" else mainWorkPreview
        }
        subSummary.runningCount > 0 -> store.t("subBotRunningCount", mapOf("n" to subSummary.runningCount))
        bot.routineErrorCount > 0 -> store.t("rtBannerErrors", mapOf("n" to bot.routineErrorCount))
        pendingWakeupCount > 0 -> store.t("wakeupSidebarPending", mapOf("n" to pendingWakeupCount))
        lastMsg != null -> lastMsgPreview
        else -> bot.description.orEmpty()
    }
    var composerImageDropTargeted by remember(bot.id) { mutableStateOf(false) }
    val botImageDropTarget = remember(store, bot.id) {
        object : DragAndDropTarget {
            override fun onEntered(event: DragAndDropEvent) {
                val payload = extractComposerImageDragPayload(event)
                if (payload == null || payload.canDropOnBot(bot.id)) {
                    composerImageDropTargeted = true
                }
            }
            override fun onExited(event: DragAndDropEvent) {
                composerImageDropTargeted = false
            }
            override fun onEnded(event: DragAndDropEvent) {
                composerImageDropTargeted = false
            }
            override fun onDrop(event: DragAndDropEvent): Boolean {
                composerImageDropTargeted = false
                val payload = extractComposerImageDragPayload(event) ?: return false
                return store.moveComposerImageAttachment(payload, bot.id)
            }
        }
    }
    Box(modifier = modifier) {
        val largeFont = LocalDensity.current.fontScale >= 1.3f
        val rowBg = when {
            composerImageDropTargeted -> p.accent.copy(alpha = if (p.dark) 0.22f else 0.14f)
            selected -> p.sel
            else -> Color.Transparent
        }
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .heightIn(min = 56.dp)
                .testTag("bot.row.${bot.id}")
                .clip(PebbleDimens.rowShape)
                .background(rowBg)
                .then(
                    if (composerImageDropTargeted) {
                        Modifier.border(1.5.dp, p.accent, PebbleDimens.rowShape)
                    } else {
                        Modifier
                    },
                )
                .dragAndDropTarget(
                    shouldStartDragAndDrop = { event ->
                        if (!isComposerImageDragEvent(event)) return@dragAndDropTarget false
                        val payload = extractComposerImageDragPayload(event)
                        payload == null || payload.canDropOnBot(bot.id)
                    },
                    target = botImageDropTarget,
                )
                .combinedClickable(onClick = onClick, onLongClick = { menuOpen = true })
                .padding(start = 10.dp, end = if (showDragHandle) 0.dp else 10.dp, top = 10.dp, bottom = 10.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(12.dp),
        ) { Unit;
            BotAvatar(id = bot.id, size = 40.dp, index = index, avatar = bot.avatar, color = bot.color, busy = mainWorking, mood = avatarMood, subBotBusyCount = subSummary.totalLiveCount, subBotWaiting = subSummary.blockedCount > 0)
            Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) { Unit;
                Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) { Row(modifier = Modifier.weight(1f), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) { Text(text = bot.displayName, color = p.text, fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f, fill = false)); if (bot.trimmedTag.isNotEmpty()) { BotTagBadge(tag = bot.trimmedTag, onSelected = selected) } }; Text(text = shortTime, color = p.mute, fontSize = PebbleFont.caption, style = TextStyle(fontFeatureSettings = "tnum"), maxLines = 1) }
                Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) { Text(text = preview, color = previewColor, fontSize = PebbleFont.secondary, maxLines = if (largeFont) 2 else 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f)); if (unreadCount > 0) { val badgeText = if (unreadCount > 99) "99+" else unreadCount.toString(); val unreadDesc = "${store.t("unreadMessages")}, $unreadCount"; Badge(containerColor = p.danger, contentColor = Color.White, modifier = Modifier.semantics { contentDescription = unreadDesc }) { Text(text = badgeText, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold, style = TextStyle(fontFeatureSettings = "tnum"), maxLines = 1) } } else if (manualUnreadOnly) { val unreadDesc = store.t("unreadMessages"); Box(modifier = Modifier.size(8.dp).clip(CircleShape).background(p.danger).semantics { contentDescription = unreadDesc }) } }
            }
            if (showDragHandle) { BotDragHandle(contentDescription = store.t("sortManual"), onDragStart = onDragStart, onDragDelta = onDragDelta, onDragEnd = onDragEnd) }
        }
        if (menuOpen) {
            DropdownMenu(expanded = true, onDismissRequest = { menuOpen = false }, containerColor = p.card) {
                DropdownMenuItem(text = { Text(store.t(if (pinned) "unpinBot" else "pinBot"), color = p.text) }, leadingIcon = { Icon(painterResource(PebbleIcons.PushPin), contentDescription = null, tint = p.text2, modifier = Modifier.size(18.dp)) }, onClick = { menuOpen = false; onTogglePin() }); DropdownMenuItem(text = { Text(store.t(if (isUnread) "markRead" else "markUnread"), color = p.text) }, leadingIcon = { Icon(painterResource(if (isUnread) PebbleIcons.MarkEmailRead else PebbleIcons.MarkEmailUnread), contentDescription = null, tint = p.text2, modifier = Modifier.size(18.dp)) }, onClick = { menuOpen = false; onToggleUnread() }); DropdownMenuItem(text = { Text(store.t("botGroupMoveTo"), color = p.text) }, leadingIcon = { Icon(painterResource(PebbleIcons.Folder), contentDescription = null, tint = p.text2, modifier = Modifier.size(18.dp)) }, onClick = { menuOpen = false; onMoveToGroup() }); if (onDelete != null) { HorizontalDivider(color = p.s2); DropdownMenuItem(text = { Text(store.t("delete"), color = p.danger) }, leadingIcon = { Icon(painterResource(PebbleIcons.DeleteOutline), contentDescription = null, tint = p.danger, modifier = Modifier.size(18.dp)) }, onClick = { menuOpen = false; onDelete() }) }
            }
        }
    }
}
@Composable
private fun GlobalSearchSectionHeader(title: String, count: Int? = null, modifier: Modifier = Modifier) {
    val p = LocalPalette.current
    Row(
        modifier = modifier
            .fillMaxWidth()
            .padding(horizontal = 10.dp, vertical = 4.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        Text(
            text = title,
            color = p.mute,
            fontSize = PebbleFont.caption,
            fontWeight = FontWeight.SemiBold,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
        if (count != null && count > 0) {
            Text(
                text = count.toString(),
                color = p.mute,
                fontSize = PebbleFont.caption,
                style = TextStyle(fontFeatureSettings = "tnum"),
                maxLines = 1,
            )
        }
    }
}
@Composable
private fun GlobalSearchHitRow(
    store: PebbleStore,
    hit: HistoryHit,
    query: String,
    onClick: () -> Unit,
) {
    val p = LocalPalette.current
    val hitBotId = hit.botId.orEmpty().trim()
    val botIdx = store.botIndexOf(hitBotId)
    val bot = store.bots.getOrNull(botIdx)
    val botName = bot?.displayName ?: hitBotId
    val time = remember(hit.createdAt, store.langRevision) { formatShortTime(hit.createdAt) }
    val excerpt = remember(hit.excerpt, query, p) { highlightedExcerpt(hit.excerpt.orEmpty(), query, p) }
    val senderSuffix = if (hit.role == "user") " · ${store.t("chatSearchYou")}" else ""
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .heightIn(min = 56.dp)
            .testTag("global.search.hit.${hitBotId}.${hit.messageId}")
            .clip(PebbleDimens.rowShape)
            .clickable(onClick = onClick)
            .padding(horizontal = 10.dp, vertical = 9.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        BotAvatar(
            id = hitBotId,
            size = 32.dp,
            index = botIdx.coerceAtLeast(0),
            avatar = bot?.avatar,
            color = bot?.color,
        )
        Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                Text(
                    text = "$botName$senderSuffix",
                    color = p.text,
                    fontSize = PebbleFont.secondary,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f),
                )
                if (time.isNotEmpty()) {
                    Text(
                        text = time,
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        style = TextStyle(fontFeatureSettings = "tnum"),
                        maxLines = 1,
                    )
                }
            }
            Text(
                text = excerpt,
                color = p.text2,
                fontSize = PebbleFont.secondary,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
            )
        }
    }
}
