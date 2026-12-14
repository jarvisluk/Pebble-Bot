package ai.pebble.android.ui.bots

import androidx.compose.animation.core.Spring
import androidx.compose.animation.core.spring
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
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
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import ai.pebble.android.ui.theme.ScrollEdgeDivider
import ai.pebble.android.ui.theme.pebbleFieldColors
import ai.pebble.android.ui.theme.pebbleTopAppBarColors
import ai.pebble.android.ui.theme.scaledIconDp
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Badge
import androidx.compose.material3.BadgedBox
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.input.nestedscroll.NestedScrollConnection
import androidx.compose.ui.input.nestedscroll.NestedScrollSource
import androidx.compose.ui.input.nestedscroll.nestedScroll
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.zIndex
import ai.pebble.android.data.BotGroup
import ai.pebble.android.data.BotManualEntry
import ai.pebble.android.data.BotSortMode
import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.ConnState
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.ResolvedBotItem
import ai.pebble.android.data.ResolvedManualItem
import ai.pebble.android.data.totalRoutineErrors
import ai.pebble.android.data.formatLastMessagePreview
import ai.pebble.android.data.formatShortTime
import ai.pebble.android.ui.desktop.StageStateOps
import ai.pebble.android.ui.nav.resolveQuickDesktopDestination
import ai.pebble.android.ui.theme.BotAvatar
import ai.pebble.android.ui.theme.BotTagBadge
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.ConfirmAlertDialog
import ai.pebble.android.ui.theme.ConfirmItem
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleDimens
import kotlinx.coroutines.launch
import androidx.compose.ui.res.painterResource
import ai.pebble.android.ui.theme.PebbleIcons

private val BotListPlacementSpring = spring<IntOffset>(
    dampingRatio = 0.85f,
    stiffness = Spring.StiffnessMediumLow,
)

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
fun BotListScreen(
    store: PebbleStore,
    selectedBotId: String?,
    compact: Boolean,
    onSelectBot: (String) -> Unit,
    onDeletedBot: (String) -> Unit,
    onOpenSettings: () -> Unit,
    onOpenRoutines: () -> Unit = onOpenSettings,
    onOpenDesktop: (String, String?) -> Unit,
    onOpenStandaloneDesktop: (String) -> Unit = { onOpenDesktop(it, null) },
    onOpenStandaloneDesktopGrid: () -> Unit = {},
    onOpenConnect: () -> Unit = {},
    onCreateBot: (() -> Unit)? = null,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()

    var query by remember { mutableStateOf("") }
    var refreshing by remember { mutableStateOf(false) }
    var sortMenuOpen by remember { mutableStateOf(false) }
    var desktopMenuOpen by remember { mutableStateOf(false) }
    var confirm by remember { mutableStateOf<ConfirmItem?>(null) }
    var createGroupOpen by remember { mutableStateOf(false) }
    var createGroupForBotId by remember { mutableStateOf<String?>(null) }
    var renameGroupTarget by remember { mutableStateOf<BotGroup?>(null) }
    var moveBotToGroupId by remember { mutableStateOf<String?>(null) }
    var draggingKey by remember { mutableStateOf<String?>(null) }
    var dragOffsetY by remember { mutableFloatStateOf(0f) }
    var dropTargetGroupId by remember { mutableStateOf<String?>(null) }

    val resolved by remember(store) {
        derivedStateOf {
            val timestamps = store.last.mapValues { it.value.createdAt.orEmpty() }
            store.botListLayout.resolve(
                bots = store.bots,
                lastTimestamps = timestamps,
                sortMode = store.sortMode,
                query = query,
            )
        }
    }

    ConfirmAlertDialog(item = confirm, onDismiss = { confirm = null })

    if (createGroupOpen) {
        BotGroupNameDialog(
            title = store.t("botGroupNew"),
            placeholder = store.t("botGroupNamePh"),
            initialValue = "",
            confirmLabel = store.t("create"),
            cancelLabel = store.t("cancel"),
            onDismiss = {
                createGroupOpen = false
                createGroupForBotId = null
            },
            onConfirm = { name ->
                store.createBotGroup(name, createGroupForBotId)
                createGroupOpen = false
                createGroupForBotId = null
            },
        )
    }

    renameGroupTarget?.let { group ->
        BotGroupNameDialog(
            title = store.t("botGroupRename"),
            placeholder = store.t("botGroupNamePh"),
            initialValue = group.name,
            confirmLabel = store.t("save"),
            cancelLabel = store.t("cancel"),
            onDismiss = { renameGroupTarget = null },
            onConfirm = { name ->
                store.renameBotGroup(group.id, name)
                renameGroupTarget = null
            },
        )
    }

    moveBotToGroupId?.let { targetBotId ->
        val pinned = targetBotId in store.botListLayout.pinnedIds
        val currentGroupId = if (pinned) null else store.botListLayout.groupIdFor(targetBotId)
        BotMoveToGroupDialog(
            store = store,
            groups = store.botListLayout.groups,
            currentGroupId = currentGroupId,
            onDismiss = { moveBotToGroupId = null },
            onSelectGroup = { gid ->
                store.moveBotToGroup(targetBotId, gid)
                moveBotToGroupId = null
            },
            onCreateNewGroup = {
                moveBotToGroupId = null
                createGroupForBotId = targetBotId
                createGroupOpen = true
            },
        )
    }

    val listState = rememberLazyListState()
    val scrolledTop by remember { derivedStateOf { listState.canScrollBackward } }
    val scrolledBottom by remember { derivedStateOf { listState.canScrollForward } }
    val keyboardController = LocalSoftwareKeyboardController.current
    val haptic = LocalHapticFeedback.current
    val takeoverBotIds by remember {
        derivedStateOf { store.takeovers.mapNotNullTo(HashSet()) { it.botId?.takeIf(String::isNotEmpty) } }
    }
    val secretBotIds by remember {
        derivedStateOf { store.secrets.mapNotNullTo(HashSet()) { it.botId?.takeIf(String::isNotEmpty) } }
    }
    val approvalBotIds by remember {
        derivedStateOf { store.approvals.mapNotNullTo(HashSet()) { it.botId?.takeIf(String::isNotEmpty) } }
    }
    val questionBotIds by remember {
        derivedStateOf { store.questions.mapNotNullTo(HashSet()) { it.botId?.takeIf(String::isNotEmpty) } }
    }

    fun handleDragStart(key: String) {
        draggingKey = key
        dragOffsetY = 0f
        dropTargetGroupId = null
        haptic.performHapticFeedback(HapticFeedbackType.LongPress)
    }

    fun handleDragDelta(key: String, deltaY: Float) {
        if (draggingKey != key) return
        dragOffsetY += deltaY
        val visible = listState.layoutInfo.visibleItemsInfo
        val current = visible.firstOrNull { it.key == key } ?: return
        val centerY = current.offset + current.size / 2f + dragOffsetY
        val hovered = visible.firstOrNull { info ->
            info.key != key && centerY >= info.offset && centerY <= info.offset + info.size
        } ?: run {
            dropTargetGroupId = null
            return
        }
        val targetKey = hovered.key as? String ?: return
        val offsetDiff = (hovered.offset - current.offset).toFloat()

        when {
            key.startsWith("pinned_") && targetKey.startsWith("pinned_") -> {
                dropTargetGroupId = null
                val draggedId = key.removePrefix("pinned_")
                val targetId = targetKey.removePrefix("pinned_")
                store.reorderPinned(draggedId, targetId)
                dragOffsetY -= offsetDiff
                haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
            }
            key.startsWith("bot_") && targetKey.startsWith("bot_") -> {
                dropTargetGroupId = null
                val draggedId = key.removePrefix("bot_")
                val targetId = targetKey.removePrefix("bot_")
                store.reorderManualBot(draggedId, targetId)
                dragOffsetY -= offsetDiff
                haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
            }
            key.startsWith("bot_") && (targetKey.startsWith("group_") || targetKey.startsWith("group_empty_")) -> {
                val gid = if (targetKey.startsWith("group_empty_")) {
                    targetKey.removePrefix("group_empty_")
                } else {
                    targetKey.removePrefix("group_")
                }
                dropTargetGroupId = gid
            }
            key.startsWith("group_") && targetKey.startsWith("group_") && !targetKey.startsWith("group_empty_") -> {
                dropTargetGroupId = null
                val draggedGid = key.removePrefix("group_")
                val targetGid = targetKey.removePrefix("group_")
                store.reorderManualGroup(draggedGid, BotManualEntry.group(targetGid))
                dragOffsetY -= offsetDiff
                haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
            }
            key.startsWith("group_") && targetKey.startsWith("bot_") -> {
                dropTargetGroupId = null
                val draggedGid = key.removePrefix("group_")
                val targetBotId = targetKey.removePrefix("bot_")
                val ownerGid = store.botListLayout.groupIdFor(targetBotId)
                val targetEntry = if (ownerGid != null) BotManualEntry.group(ownerGid) else BotManualEntry.bot(targetBotId)
                store.reorderManualGroup(draggedGid, targetEntry)
                dragOffsetY -= offsetDiff
                haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
            }
            else -> {
                dropTargetGroupId = null
            }
        }
    }

    fun handleDragEnd() {
        val activeKey = draggingKey
        val targetGid = dropTargetGroupId
        if (activeKey != null && activeKey.startsWith("bot_") && targetGid != null) {
            store.moveBotToGroup(activeKey.removePrefix("bot_"), targetGid)
            haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
        }
        draggingKey = null
        dragOffsetY = 0f
        dropTargetGroupId = null
    }

    fun groupHasAttention(members: List<ResolvedBotItem>): Boolean {
        val ids = members.map { it.id }.toSet()
        if (store.takeovers.any { it.botId in ids }) return true
        if (store.secrets.any { it.botId in ids }) return true
        if (store.approvals.any { it.botId in ids }) return true
        if (store.questions.any { it.botId in ids }) return true
        return members.any { it.bot.isBusy || it.bot.compacting }
    }

    fun groupHasUnread(members: List<ResolvedBotItem>): Boolean =
        members.any { (store.unread[it.id] ?: 0) > 0 }
    val dismissKeyboardOnScroll = remember(keyboardController) {
        object : NestedScrollConnection {
            override fun onPreScroll(available: Offset, source: NestedScrollSource): Offset {
                if (source == NestedScrollSource.UserInput && available.y != 0f) {
                    keyboardController?.hide()
                }
                return Offset.Zero
            }
        }
    }

    @Composable
    fun SearchBarField(modifier: Modifier = Modifier) {
        OutlinedTextField(
            value = query,
            onValueChange = { query = it },
            placeholder = {
                Text(
                    text = store.t("searchBot"),
                    color = p.mute,
                    fontSize = PebbleFont.secondary,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            },
            leadingIcon = {
                Icon(
                    painter = painterResource(PebbleIcons.Search),
                    contentDescription = null,
                    tint = p.mute,
                    modifier = Modifier.size(scaledIconDp(18.dp)),
                )
            },
            trailingIcon = if (query.isNotEmpty()) {
                {
                    IconButton(onClick = { query = "" }) {
                        Icon(
                            painter = painterResource(PebbleIcons.Close),
                            contentDescription = store.t("clear"),
                            tint = p.mute,
                            modifier = Modifier.size(scaledIconDp(16.dp)),
                        )
                    }
                }
            } else {
                null
            },
            singleLine = true,
            textStyle = TextStyle(color = p.text, fontSize = PebbleFont.secondary),
            shape = CircleShape,
            colors = pebbleFieldColors(),
            modifier = modifier.fillMaxWidth(),
        )
    }

    fun openQuickDesktop() {
        val dest = resolveQuickDesktopDestination(
            takeovers = store.takeovers,
            targets = store.desktopTargets,
            activeDesktopTarget = store.activeDesktopTarget.target,
        )
        if (dest.gridMode) {
            onOpenStandaloneDesktopGrid()
        } else {
            onOpenStandaloneDesktop(dest.target)
        }
    }

    val sortedDesktopTargets by remember(store.desktopTargets, store.takeovers) {
        derivedStateOf {
            val takeoverTargets = store.takeovers.map { it.target?.trim().orEmpty().ifEmpty { "local" } }.toSet()
            store.desktopTargets.sortedByDescending { it.id in takeoverTargets }
        }
    }

    @Composable
    fun DesktopTargetsDropdownMenu(
        expanded: Boolean,
        onDismiss: () -> Unit,
    ) {
        if (!expanded) return
        val takeoverTargets = store.takeovers.map { it.target?.trim().orEmpty().ifEmpty { "local" } }.toSet()
        DropdownMenu(
            expanded = true,
            onDismissRequest = onDismiss,
            containerColor = p.card,
        ) {
            sortedDesktopTargets.forEach { tr ->
                val label = tr.name?.trim().orEmpty().ifEmpty {
                    if (tr.id == "local") store.t("localDesktopName") else tr.id
                }
                DropdownMenuItem(
                    text = {
                        Text(
                            text = label,
                            color = p.text,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    },
                    leadingIcon = {
                        BadgedBox(
                            badge = {
                                if (tr.id in takeoverTargets) {
                                    Badge(containerColor = p.busy)
                                }
                            },
                        ) {
                            Icon(
                                painter = painterResource(PebbleIcons.DesktopWindows),
                                contentDescription = null,
                                tint = p.text2,
                                modifier = Modifier.size(scaledIconDp(18.dp)),
                            )
                        }
                    },
                    onClick = {
                        onDismiss()
                        onOpenStandaloneDesktop(tr.id)
                    },
                )
            }
            HorizontalDivider(color = p.s2)
            DropdownMenuItem(
                text = { Text(store.t("stageAllScreens"), color = p.text) },
                leadingIcon = {
                    Icon(
                        painter = painterResource(PebbleIcons.Devices),
                        contentDescription = null,
                        tint = p.text2,
                        modifier = Modifier.size(scaledIconDp(18.dp)),
                    )
                },
                onClick = {
                    onDismiss()
                    onOpenStandaloneDesktopGrid()
                },
            )
        }
    }

    @Composable
    fun DesktopShortcutIconButton(
        tint: Color,
        tag: String,
    ) {
        Box {
            IconButton(
                onClick = {
                    if (store.desktopTargets.size > 1) {
                        desktopMenuOpen = true
                    } else {
                        openQuickDesktop()
                    }
                },
                enabled = store.isConnected,
                modifier = Modifier.testTag(tag),
            ) {
                BadgedBox(
                    badge = {
                        if (store.takeovers.isNotEmpty()) {
                            Badge(containerColor = p.busy)
                        }
                    },
                ) {
                    Icon(
                        painter = painterResource(PebbleIcons.DesktopWindows),
                        contentDescription = store.t("remoteDesktop"),
                        tint = if (store.isConnected) tint else p.mute,
                        modifier = Modifier.size(scaledIconDp(20.dp)),
                    )
                }
            }
            DesktopTargetsDropdownMenu(
                expanded = desktopMenuOpen,
                onDismiss = { desktopMenuOpen = false },
            )
        }
    }

    @Composable
    fun SortMenuAction() {
        Box {
            IconButton(onClick = { sortMenuOpen = true }) {
                Icon(
                    painter = painterResource(PebbleIcons.SwapVert),
                    contentDescription = store.t("sortBots"),
                    tint = p.text2,
                    modifier = Modifier.size(scaledIconDp(20.dp)),
                )
            }
            if (sortMenuOpen) {
                DropdownMenu(
                    expanded = true,
                    onDismissRequest = { sortMenuOpen = false },
                    containerColor = p.card,
                ) {
                    DropdownMenuItem(
                        text = { Text(store.t("sortByRecent"), color = p.text) },
                        trailingIcon = {
                            if (store.sortMode == BotSortMode.RECENT) {
                                Icon(painterResource(PebbleIcons.Check), contentDescription = null, tint = p.accent, modifier = Modifier.size(scaledIconDp(16.dp)))
                            }
                        },
                        onClick = {
                            store.updateSortMode(BotSortMode.RECENT)
                            sortMenuOpen = false
                        },
                    )
                    DropdownMenuItem(
                        text = { Text(store.t("sortManual"), color = p.text) },
                        trailingIcon = {
                            if (store.sortMode == BotSortMode.MANUAL) {
                                Icon(painterResource(PebbleIcons.Check), contentDescription = null, tint = p.accent, modifier = Modifier.size(scaledIconDp(16.dp)))
                            }
                        },
                        onClick = {
                            store.updateSortMode(BotSortMode.MANUAL)
                            sortMenuOpen = false
                        },
                    )
                    HorizontalDivider(color = p.s2)
                    DropdownMenuItem(
                        text = { Text(store.t("botGroupNew"), color = p.text) },
                        leadingIcon = {
                            Icon(painterResource(PebbleIcons.Folder), contentDescription = null, tint = p.text2, modifier = Modifier.size(scaledIconDp(18.dp)))
                        },
                        onClick = {
                            sortMenuOpen = false
                            createGroupForBotId = null
                            createGroupOpen = true
                        },
                    )
                }
            }
        }
    }

    fun LazyListScope.botListItems(includeSearchBar: Boolean) {
        if (includeSearchBar) {
            item(key = "search_bar", contentType = "search_bar") {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(top = 2.dp, bottom = 6.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    SearchBarField(modifier = Modifier.weight(1f))
                    SortMenuAction()
                }
            }
        }
        if (store.connState == ConnState.CONNECTING || store.connState == ConnState.ERROR) {
            item(key = "connection_notice", contentType = "banner") {
                val isErr = store.connState == ConnState.ERROR
                Surface(
                    color = if (isErr) p.pink else p.s1,
                    shape = PebbleDimens.rowShape,
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(bottom = 4.dp),
                ) {
                    Column(
                        modifier = Modifier.padding(horizontal = 12.dp, vertical = 10.dp),
                        verticalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            if (!isErr) {
                                CircularProgressIndicator(
                                    modifier = Modifier.size(16.dp),
                                    strokeWidth = 2.dp,
                                    color = p.text2,
                                )
                            }
                            Text(
                                text = if (isErr) {
                                    store.connError.ifEmpty { store.t("connFailed") }
                                } else {
                                    store.t("connectingHost")
                                },
                                color = if (isErr) p.pinkInk else p.text2,
                                fontSize = PebbleFont.secondary,
                                fontWeight = if (isErr) FontWeight.Medium else FontWeight.Normal,
                                maxLines = 3,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f),
                            )
                            if (!isErr) {
                                TextButton(
                                    onClick = onOpenConnect,
                                    contentPadding = PaddingValues(horizontal = 8.dp),
                                ) {
                                    Text(
                                        text = store.t("switchHost"),
                                        color = p.text2,
                                        fontSize = PebbleFont.caption,
                                        fontWeight = FontWeight.Medium,
                                    )
                                }
                            }
                        }
                        if (isErr) {
                            FlowRow(
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                                verticalArrangement = Arrangement.spacedBy(6.dp),
                            ) {
                                Button(
                                    onClick = { scope.launch { store.reconnect() } },
                                    colors = ButtonDefaults.buttonColors(
                                        containerColor = p.accent,
                                        contentColor = p.onAccent,
                                    ),
                                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                                ) {
                                    Text(
                                        text = store.t("retry"),
                                        fontSize = PebbleFont.caption,
                                        fontWeight = FontWeight.SemiBold,
                                    )
                                }
                                OutlinedButton(
                                    onClick = onOpenConnect,
                                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                                ) {
                                    Text(
                                        text = store.t("switchHost"),
                                        color = p.text,
                                        fontSize = PebbleFont.caption,
                                        fontWeight = FontWeight.Medium,
                                    )
                                }
                            }
                        }
                    }
                }
            }
        }
        if (store.showCompatBanner) {
            item(key = "compat_notice", contentType = "banner") {
                val req = store.isClientUpgradeRequired
                Surface(
                    color = if (req) p.pink else p.s1,
                    shape = PebbleDimens.rowShape,
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(bottom = 4.dp),
                ) {
                    Row(
                        modifier = Modifier.padding(horizontal = 12.dp, vertical = 10.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        Text(
                            text = store.t(if (req) "clientUpgradeRequired" else "clientUpdateHint"),
                            color = if (req) p.pinkInk else p.text2,
                            fontSize = PebbleFont.secondary,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f),
                        )
                        if (!req) {
                            TextButton(
                                onClick = { store.dismissCompatBanner() },
                                contentPadding = PaddingValues(horizontal = 8.dp),
                            ) {
                                Text(store.t("dismiss"), color = p.text2, fontSize = PebbleFont.caption, fontWeight = FontWeight.Medium)
                            }
                        }
                    }
                }
            }
        }

        if (store.showUpdateBanner) {
            val latest = store.updateStatus?.latest
            val ver = latest?.tag?.takeIf { it.isNotBlank() } ?: "v${latest?.version.orEmpty()}"
            item(key = "update_notice", contentType = "banner") {
                Surface(
                    color = p.s1,
                    shape = PebbleDimens.rowShape,
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(bottom = 4.dp),
                ) {
                    Row(
                        modifier = Modifier.padding(horizontal = 12.dp, vertical = 10.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Text(
                            text = store.t("updateBannerText", mapOf("version" to ver)),
                            color = p.text2,
                            fontSize = PebbleFont.secondary,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f),
                        )
                        if (!latest?.url.isNullOrBlank()) {
                            val releaseUrl = latest.url
                            TextButton(
                                onClick = { store.onOpenExternalUrl?.invoke(releaseUrl) },
                                contentPadding = PaddingValues(horizontal = 8.dp),
                            ) {
                                Text(store.t("updateBannerView"), color = p.accent, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold)
                            }
                        }
                        TextButton(
                            onClick = { store.dismissUpdateBanner() },
                            contentPadding = PaddingValues(horizontal = 8.dp),
                        ) {
                            Text(store.t("dismiss"), color = p.text2, fontSize = PebbleFont.caption, fontWeight = FontWeight.Medium)
                        }
                    }
                }
            }
        }

        val totalRoutineErrs = store.totalRoutineErrors
        if (totalRoutineErrs > 0) {
            item(key = "routine_errors_notice", contentType = "banner") {
                Surface(
                    color = p.pink,
                    shape = PebbleDimens.rowShape,
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(bottom = 4.dp)
                        .testTag("botlist.routine_errors_banner"),
                ) {
                    Row(
                        modifier = Modifier.padding(horizontal = 12.dp, vertical = 10.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Text(
                            text = store.t("rtBannerErrors", mapOf("n" to totalRoutineErrs)),
                            color = p.pinkInk,
                            fontSize = PebbleFont.secondary,
                            fontWeight = FontWeight.Medium,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f),
                        )
                        TextButton(
                            onClick = onOpenRoutines,
                            contentPadding = PaddingValues(horizontal = 8.dp),
                        ) {
                            Text(store.t("updateBannerView"), color = p.pinkInk, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold)
                        }
                    }
                }
            }
        }

        val to = if (compact) store.takeovers.firstOrNull() else null
        if (to != null) {
            val botLabel = to.botName.orEmpty().trim()
            val titleText = if (botLabel.isEmpty()) store.t("takeoverTitle") else "${store.t("takeoverTitle")} · $botLabel"
            val reasonText = to.reason.orEmpty().trim()
            item(key = "takeover_${to.id}", contentType = "banner") {
                Surface(
                    color = p.s1,
                    shape = PebbleDimens.rowShape,
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(bottom = 4.dp),
                ) {
                    Row(
                        modifier = Modifier.padding(horizontal = 12.dp, vertical = 6.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Icon(painterResource(PebbleIcons.PanTool), contentDescription = null, tint = p.busyInk, modifier = Modifier.size(scaledIconDp(16.dp)))
                        Row(
                            modifier = Modifier.weight(1f),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(4.dp),
                        ) {
                            Text(
                                text = titleText,
                                color = p.text,
                                fontSize = PebbleFont.secondary,
                                fontWeight = FontWeight.SemiBold,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                            if (reasonText.isNotEmpty()) {
                                Text(
                                    text = "·",
                                    color = p.mute,
                                    fontSize = PebbleFont.secondary,
                                )
                                Text(
                                    text = reasonText,
                                    color = p.text2,
                                    fontSize = PebbleFont.secondary,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                    modifier = Modifier.weight(1f),
                                )
                            }
                        }
                        TextButton(
                            onClick = { onOpenDesktop(StageStateOps.resolveTakeoverTarget(to), to.botId) },
                            contentPadding = PaddingValues(horizontal = 8.dp),
                        ) {
                            Text(store.t("handleAction"), color = p.text, fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                        }
                    }
                }
            }
        }

        val showConnBanner = store.connState == ConnState.CONNECTING || store.connState == ConnState.ERROR

        fun LazyListScope.emitBotRow(
            itemKey: String,
            entry: ResolvedBotItem,
            pinned: Boolean,
            draggable: Boolean,
        ) {
            item(key = itemKey, contentType = "bot_row") {
                val bot = entry.bot
                val isUnread = (store.unread[bot.id] ?: 0) > 0
                val parentSelected = !compact && selectedBotId == bot.id
                val isDragging = draggingKey == itemKey
                BotListRow(
                    store = store,
                    bot = bot,
                    index = entry.rawIndex,
                    selected = parentSelected,
                    pinned = pinned,
                    isUnread = isUnread,
                    hasTakeover = bot.id in takeoverBotIds,
                    hasSecret = bot.id in secretBotIds,
                    hasApproval = bot.id in approvalBotIds,
                    hasQuestion = bot.id in questionBotIds,
                    showDragHandle = draggable,
                    onDragStart = { handleDragStart(itemKey) },
                    onDragDelta = { delta -> handleDragDelta(itemKey, delta) },
                    onDragEnd = { handleDragEnd() },
                    onClick = { onSelectBot(bot.id) },
                    onTogglePin = {
                        haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                        store.togglePin(bot.id)
                    },
                    onToggleUnread = {
                        haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                        store.toggleUnread(bot.id)
                    },
                    onMoveToGroup = { moveBotToGroupId = bot.id },
                    onDelete = if (store.bots.size > 1 && !bot.isPrimary) {
                        {
                            confirm = ConfirmItem(
                                title = store.t("deleteBotTitle", mapOf("name" to bot.displayName)),
                                message = store.t("deleteBotDesc"),
                            ) {
                                scope.launch {
                                    runCatching {
                                        store.deleteBot(bot.id)
                                        onDeletedBot(bot.id)
                                    }
                                }
                            }
                        }
                    } else null,
                    modifier = Modifier
                        .animateItem(placementSpec = BotListPlacementSpring)
                        .zIndex(if (isDragging) 2f else 0f)
                        .graphicsLayer {
                            if (isDragging) {
                                translationY = dragOffsetY
                                scaleX = 1.02f
                                scaleY = 1.02f
                                shadowElevation = 10f
                            }
                        },
                )
            }
        }

        if (resolved.isEmpty) {
            if (query.isNotEmpty() || !showConnBanner) {
                item(key = "empty", contentType = "empty") {
                    val emptyText = when {
                        query.isNotEmpty() -> store.t("noMatchedBots")
                        store.connState == ConnState.CONNECTING -> store.t("connectingHost")
                        store.connState == ConnState.ERROR -> store.connError.ifEmpty { store.t("connFailed") }
                        else -> store.t("noBotsYet")
                    }
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(horizontal = 24.dp, vertical = 48.dp),
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        Icon(
                            painter = painterResource(if (query.isEmpty()) PebbleIcons.Chat else PebbleIcons.Search),
                            contentDescription = null,
                            tint = p.mute,
                            modifier = Modifier.size(scaledIconDp(28.dp)),
                        )
                        Text(
                            text = emptyText,
                            color = p.mute,
                            fontSize = PebbleFont.body,
                        )
                    }
                }
            }
        } else if (resolved.isSearching) {
            resolved.searchResults.forEach { entry ->
                emitBotRow(
                    itemKey = "search_${entry.id}",
                    entry = entry,
                    pinned = entry.id in store.botListLayout.pinnedIds,
                    draggable = false,
                )
            }
        } else {
            val canReorderPinned = resolved.pinned.size > 1
            resolved.pinned.forEach { entry ->
                emitBotRow(
                    itemKey = "pinned_${entry.id}",
                    entry = entry,
                    pinned = true,
                    draggable = canReorderPinned,
                )
            }
            if (resolved.showPinnedDivider) {
                item(key = "pinned_divider", contentType = "pinned_divider") {
                    BotListPinnedDivider(modifier = Modifier.animateItem(placementSpec = BotListPlacementSpring))
                }
            }
            if (store.sortMode == BotSortMode.RECENT) {
                resolved.recentUnpinned.forEach { entry ->
                    emitBotRow(
                        itemKey = "recent_${entry.id}",
                        entry = entry,
                        pinned = false,
                        draggable = false,
                    )
                }
            } else {
                resolved.manualItems.forEach { manualItem ->
                    when (manualItem) {
                        is ResolvedManualItem.BotEntry -> {
                            emitBotRow(
                                itemKey = "bot_${manualItem.item.id}",
                                entry = manualItem.item,
                                pinned = false,
                                draggable = true,
                            )
                        }
                        is ResolvedManualItem.GroupEntry -> {
                            val group = manualItem.group
                            val members = manualItem.members
                            val headerKey = "group_${group.id}"
                            item(key = headerKey, contentType = "group_header") {
                                val isDragging = draggingKey == headerKey
                                BotGroupHeaderRow(
                                    store = store,
                                    group = group,
                                    memberCount = members.size,
                                    hasAttention = groupHasAttention(members),
                                    hasUnread = groupHasUnread(members),
                                    isDropTarget = dropTargetGroupId == group.id,
                                    showDragHandle = true,
                                    onToggle = {
                                        haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                                        store.toggleBotGroupCollapsed(group.id)
                                    },
                                    onRename = { renameGroupTarget = group },
                                    onDissolve = {
                                        haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                                        store.dissolveBotGroup(group.id)
                                    },
                                    onDragStart = { handleDragStart(headerKey) },
                                    onDragDelta = { delta -> handleDragDelta(headerKey, delta) },
                                    onDragEnd = { handleDragEnd() },
                                    modifier = Modifier
                                        .padding(top = 4.dp)
                                        .animateItem(placementSpec = BotListPlacementSpring)
                                        .zIndex(if (isDragging) 2f else 0f)
                                        .graphicsLayer {
                                            if (isDragging) {
                                                translationY = dragOffsetY
                                                scaleX = 1.02f
                                                scaleY = 1.02f
                                                shadowElevation = 8f
                                            }
                                        },
                                )
                            }
                            if (!group.collapsed) {
                                if (members.isEmpty()) {
                                    item(key = "group_empty_${group.id}", contentType = "group_empty") {
                                        BotGroupEmptyDropRow(
                                            hint = store.t("botGroupEmptyHint"),
                                            isDropTarget = dropTargetGroupId == group.id,
                                            modifier = Modifier.animateItem(placementSpec = BotListPlacementSpring),
                                        )
                                    }
                                } else {
                                    members.forEach { member ->
                                        emitBotRow(
                                            itemKey = "bot_${member.id}",
                                            entry = member,
                                            pinned = false,
                                            draggable = true,
                                        )
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    }

    if (compact) {
        val topBarScrollBehavior = TopAppBarDefaults.pinnedScrollBehavior()
        LaunchedEffect(scrolledTop) {
            if (!scrolledTop) {
                topBarScrollBehavior.state.contentOffset = 0f
            }
        }
        Scaffold(
            modifier = Modifier.fillMaxSize(),
            containerColor = p.page,
            topBar = {
                TopAppBar(
                    scrollBehavior = topBarScrollBehavior,
                    colors = pebbleTopAppBarColors(containerColor = p.page, scrolledContainerColor = p.card),
                    title = {
                        Text(
                            text = "Pebble",
                            color = p.text,
                            fontSize = PebbleFont.title,
                            fontWeight = FontWeight.Bold,
                            maxLines = 1,
                        )
                    },
                    actions = {
                        DesktopShortcutIconButton(
                            tint = p.text,
                            tag = "botlist.toolbar.desktop",
                        )
                        if (onCreateBot != null) {
                            IconButton(
                                onClick = onCreateBot,
                                modifier = Modifier.testTag("botlist.toolbar.newbot"),
                            ) {
                                Icon(
                                    painter = painterResource(PebbleIcons.Add),
                                    contentDescription = store.t("newBot"),
                                    tint = p.text,
                                    modifier = Modifier.size(scaledIconDp(20.dp)),
                                )
                            }
                        }
                        IconButton(
                            onClick = onOpenSettings,
                            modifier = Modifier.testTag("botlist.toolbar.settings"),
                        ) {
                            Icon(
                                painter = painterResource(PebbleIcons.Settings),
                                contentDescription = store.t("settings"),
                                tint = p.text,
                                modifier = Modifier.size(scaledIconDp(20.dp)),
                            )
                        }
                    },
                )
            },
        ) { innerPadding ->
            PullToRefreshBox(
                isRefreshing = refreshing,
                onRefresh = {
                    refreshing = true
                    scope.launch {
                        runCatching {
                            if (store.isConnected) store.refreshBots() else store.reconnect()
                        }
                        refreshing = false
                    }
                },
                modifier = Modifier
                    .fillMaxSize()
                    .padding(innerPadding),
            ) {
                LazyColumn(
                    state = listState,
                    modifier = Modifier
                        .fillMaxSize()
                        .nestedScroll(topBarScrollBehavior.nestedScrollConnection)
                        .nestedScroll(dismissKeyboardOnScroll),
                    contentPadding = PaddingValues(start = 12.dp, end = 12.dp, top = 4.dp, bottom = 16.dp),
                    verticalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    botListItems(includeSearchBar = true)
                }
            }
        }
    } else {
        Column(
            modifier = Modifier
                .fillMaxSize()
                .background(p.card),
        ) {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .statusBarsPadding()
                    .padding(start = 16.dp, end = 6.dp, top = 6.dp, bottom = 2.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(
                    text = "Pebble",
                    color = p.text,
                    fontSize = PebbleFont.title,
                    fontWeight = FontWeight.Bold,
                    maxLines = 1,
                    modifier = Modifier.weight(1f),
                )
                if (onCreateBot != null) {
                    IconButton(
                        onClick = onCreateBot,
                        modifier = Modifier.testTag("sidebar.toolbar.newbot"),
                    ) {
                        Icon(
                            painter = painterResource(PebbleIcons.Add),
                            contentDescription = store.t("newBot"),
                            tint = p.text,
                            modifier = Modifier.size(scaledIconDp(20.dp)),
                        )
                    }
                }
            }
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 12.dp, vertical = 6.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                SearchBarField(modifier = Modifier.weight(1f))
                SortMenuAction()
            }

            ScrollEdgeDivider(visible = scrolledTop)

            PullToRefreshBox(
                isRefreshing = refreshing,
                onRefresh = {
                    refreshing = true
                    scope.launch {
                        runCatching {
                            if (store.isConnected) store.refreshBots() else store.reconnect()
                        }
                        refreshing = false
                    }
                },
                modifier = Modifier.weight(1f).fillMaxWidth(),
            ) {
                LazyColumn(
                    state = listState,
                    modifier = Modifier
                        .fillMaxSize()
                        .nestedScroll(dismissKeyboardOnScroll),
                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                    verticalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    botListItems(includeSearchBar = false)
                    item(key = "bottom_spacer", contentType = "spacer") {
                        Spacer(Modifier.height(8.dp))
                    }
                }
            }

            ScrollEdgeDivider(visible = scrolledBottom)
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .navigationBarsPadding()
                    .padding(horizontal = 10.dp, vertical = 6.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Box {
                    TextButton(
                        onClick = {
                            if (store.desktopTargets.size > 1) {
                                desktopMenuOpen = true
                            } else {
                                openQuickDesktop()
                            }
                        },
                        enabled = store.isConnected,
                        colors = ButtonDefaults.textButtonColors(
                            contentColor = p.text,
                            disabledContentColor = p.mute,
                        ),
                        contentPadding = PaddingValues(horizontal = 8.dp, vertical = 6.dp),
                        modifier = Modifier.testTag("sidebar.footer.desktop"),
                    ) {
                        BadgedBox(
                            badge = {
                                if (store.takeovers.isNotEmpty()) {
                                    Badge(containerColor = p.busy)
                                }
                            },
                        ) {
                            Icon(
                                painter = painterResource(PebbleIcons.DesktopWindows),
                                contentDescription = null,
                                modifier = Modifier.size(scaledIconDp(17.dp)),
                            )
                        }
                        Spacer(Modifier.width(6.dp))
                        Text(
                            text = store.t("remoteDesktop"),
                            fontSize = PebbleFont.secondary,
                            fontWeight = FontWeight.Medium,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                    DesktopTargetsDropdownMenu(
                        expanded = desktopMenuOpen,
                        onDismiss = { desktopMenuOpen = false },
                    )
                }
                Spacer(Modifier.weight(1f))
                TextButton(
                    onClick = onOpenSettings,
                    colors = ButtonDefaults.textButtonColors(contentColor = p.text2),
                    contentPadding = PaddingValues(horizontal = 8.dp, vertical = 6.dp),
                    modifier = Modifier.testTag("sidebar.footer.settings"),
                ) {
                    Icon(painterResource(PebbleIcons.Settings), contentDescription = null, modifier = Modifier.size(scaledIconDp(17.dp)))
                    Spacer(Modifier.width(5.dp))
                    Text(
                        text = store.t("settings"),
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.Medium,
                        maxLines = 1,
                    )
                }
            }
        }
    }
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun BotListRow(
    store: PebbleStore,
    bot: BotStatus,
    index: Int,
    selected: Boolean,
    pinned: Boolean,
    isUnread: Boolean,
    hasTakeover: Boolean,
    hasSecret: Boolean,
    hasApproval: Boolean,
    hasQuestion: Boolean,
    showDragHandle: Boolean,
    onDragStart: () -> Unit,
    onDragDelta: (Float) -> Unit,
    onDragEnd: () -> Unit,
    onClick: () -> Unit,
    onTogglePin: () -> Unit,
    onToggleUnread: () -> Unit,
    onMoveToGroup: () -> Unit,
    onDelete: (() -> Unit)?,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    var menuOpen by remember { mutableStateOf(false) }

    val lastMsg = store.last[bot.id]
    val unreadCount = store.unread[bot.id] ?: 0
    val tool = store.tools[bot.id].orEmpty()
    val liveLastTool = store.liveTurns[bot.id]?.lastTool.orEmpty()
    val previewColor = when {
        hasTakeover || hasSecret || hasApproval || hasQuestion || bot.isBusy -> p.busyInk
        bot.routineErrorCount > 0 -> p.danger
        lastMsg != null -> p.text2
        else -> p.mute
    }
    val lastMsgPreview = remember(lastMsg, store.langRevision) {
        lastMsg?.let { formatLastMessagePreview(it) { key -> store.t(key) } }.orEmpty()
    }
    val shortTime = remember(lastMsg?.createdAt, store.langRevision) {
        formatShortTime(lastMsg?.createdAt)
    }
    val preview = when {
        hasTakeover -> store.t("takeoverWaitingBadge")
        hasSecret -> store.t("secretWaitingBadge")
        hasApproval -> store.t("approvalWaitingBadge")
        hasQuestion -> store.t("questionWaitingBadge")
        bot.isBusy -> when {
            bot.compacting -> store.t("ctxCompactingStatus")
            liveLastTool.isNotEmpty() -> store.t("callingTool", mapOf("tool" to liveLastTool))
            tool.isNotEmpty() -> store.t("callingTool", mapOf("tool" to tool))
            else -> store.t("processing")
        }
        bot.routineErrorCount > 0 -> store.t("rtBannerErrors", mapOf("n" to bot.routineErrorCount))
        lastMsg != null -> lastMsgPreview
        else -> bot.description.orEmpty()
    }

    Box(modifier = modifier) {
        val largeFont = LocalDensity.current.fontScale >= 1.3f
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .heightIn(min = 56.dp)
                .testTag("bot.row.${bot.id}")
                .clip(PebbleDimens.rowShape)
                .background(if (selected) p.sel else Color.Transparent)
                .combinedClickable(
                    onClick = onClick,
                    onLongClick = { menuOpen = true },
                )
                .padding(start = 10.dp, end = if (showDragHandle) 0.dp else 10.dp, top = 10.dp, bottom = 10.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            BotAvatar(
                id = bot.id,
                size = 40.dp,
                index = index,
                avatar = bot.avatar,
                color = bot.color,
                busy = bot.isBusy,
            )

            Column(
                modifier = Modifier.weight(1f),
                verticalArrangement = Arrangement.spacedBy(2.dp),
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    Row(
                        modifier = Modifier.weight(1f),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(4.dp),
                    ) {
                        Text(
                            text = bot.displayName,
                            color = p.text,
                            fontSize = PebbleFont.body,
                            fontWeight = FontWeight.SemiBold,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f, fill = false),
                        )
                        if (bot.trimmedTag.isNotEmpty()) {
                            BotTagBadge(tag = bot.trimmedTag, onSelected = selected)
                        }
                    }
                    Text(
                        text = shortTime,
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        style = TextStyle(fontFeatureSettings = "tnum"),
                        maxLines = 1,
                    )
                }

                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    Text(
                        text = preview,
                        color = previewColor,
                        fontSize = PebbleFont.secondary,
                        maxLines = if (largeFont) 2 else 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f),
                    )
                    if (unreadCount > 0) {
                        val unreadDesc = store.t("unreadMessages")
                        Box(
                            modifier = Modifier
                                .padding(end = 2.dp)
                                .size(8.dp)
                                .clip(CircleShape)
                                .background(p.danger)
                                .semantics { contentDescription = unreadDesc },
                        )
                    }
                }
            }

            if (showDragHandle) {
                BotDragHandle(
                    contentDescription = store.t("sortManual"),
                    onDragStart = onDragStart,
                    onDragDelta = onDragDelta,
                    onDragEnd = onDragEnd,
                )
            }
        }

        if (menuOpen) {
            DropdownMenu(
                expanded = true,
                onDismissRequest = { menuOpen = false },
                containerColor = p.card,
            ) {
                DropdownMenuItem(
                    text = { Text(store.t(if (pinned) "unpinBot" else "pinBot"), color = p.text) },
                    leadingIcon = { Icon(painterResource(PebbleIcons.PushPin), contentDescription = null, tint = p.text2, modifier = Modifier.size(18.dp)) },
                    onClick = {
                        menuOpen = false
                        onTogglePin()
                    },
                )
                DropdownMenuItem(
                    text = { Text(store.t(if (isUnread) "markRead" else "markUnread"), color = p.text) },
                    leadingIcon = {
                        Icon(painterResource(if (isUnread) PebbleIcons.MarkEmailRead else PebbleIcons.MarkEmailUnread),
                            contentDescription = null,
                            tint = p.text2,
                            modifier = Modifier.size(18.dp),
                        )
                    },
                    onClick = {
                        menuOpen = false
                        onToggleUnread()
                    },
                )
                DropdownMenuItem(
                    text = { Text(store.t("botGroupMoveTo"), color = p.text) },
                    leadingIcon = {
                        Icon(painterResource(PebbleIcons.Folder), contentDescription = null, tint = p.text2, modifier = Modifier.size(18.dp))
                    },
                    onClick = {
                        menuOpen = false
                        onMoveToGroup()
                    },
                )
                if (onDelete != null) {
                    HorizontalDivider(color = p.s2)
                    DropdownMenuItem(
                        text = { Text(store.t("delete"), color = p.danger) },
                        leadingIcon = { Icon(painterResource(PebbleIcons.DeleteOutline), contentDescription = null, tint = p.danger, modifier = Modifier.size(18.dp)) },
                        onClick = {
                            menuOpen = false
                            onDelete()
                        },
                    )
                }
            }
        }
    }
}
