package ai.pebble.android.ui.bots

import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.ui.input.nestedscroll.nestedScroll
import ai.pebble.android.ui.theme.ScrollEdgeDivider
import ai.pebble.android.ui.theme.pebbleTopAppBarColors
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import ai.pebble.android.data.BotSortMode
import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.BotTask
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.Ripple
import ai.pebble.android.data.formatLastMessagePreview
import ai.pebble.android.data.formatShortTime
import ai.pebble.android.ui.chat.SidebarSubBotTree
import ai.pebble.android.ui.chat.isSubBotRunning
import ai.pebble.android.ui.chat.parentBotColorHex
import ai.pebble.android.ui.chat.subBotAvatarSeed
import ai.pebble.android.ui.chat.subBotLabel
import ai.pebble.android.ui.chat.taskStatusColors
import ai.pebble.android.ui.chat.taskStatusText
import ai.pebble.android.ui.chat.visibleSubBotsForSidebar
import ai.pebble.android.ui.theme.BotAvatar
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.ConfirmAlertDialog
import ai.pebble.android.ui.theme.ConfirmItem
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleDimens
import kotlinx.coroutines.launch
import androidx.compose.ui.res.painterResource
import ai.pebble.android.ui.theme.PebbleIcons

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun BotListScreen(
    store: PebbleStore,
    selectedBotId: String?,
    compact: Boolean,
    activeStageTaskId: String? = null,
    activeStageRippleId: String? = null,
    onSelectBot: (String) -> Unit,
    onSelectSubBot: (String, BotTask) -> Unit = { _, _ -> },
    onSelectRipple: (String, Ripple) -> Unit = { _, _ -> },
    onDeletedBot: (String) -> Unit,
    onOpenSettings: () -> Unit,
    onOpenDesktop: (String) -> Unit,
    onCreateBot: (() -> Unit)? = null,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()

    var query by remember { mutableStateOf("") }
    var refreshing by remember { mutableStateOf(false) }
    var sortMenuOpen by remember { mutableStateOf(false) }
    var collapsedTrees by remember { mutableStateOf<Set<String>>(emptySet()) }
    var confirm by remember { mutableStateOf<ConfirmItem?>(null) }

    val orderedBots by remember(store) {
        derivedStateOf {
            val q = query.trim().lowercase()
            val indexed = store.bots.mapIndexed { idx, bot -> idx to bot }.filter { (_, b) ->
                q.isEmpty() || b.displayName.lowercase().contains(q) || b.id.lowercase().contains(q) ||
                    b.description.orEmpty().lowercase().contains(q)
            }
            indexed.sortedWith { a, b ->
                val aPinned = store.pinnedIds.indexOf(a.second.id).takeIf { it >= 0 }
                val bPinned = store.pinnedIds.indexOf(b.second.id).takeIf { it >= 0 }
                if (aPinned != null && bPinned != null) return@sortedWith aPinned.compareTo(bPinned)
                if (aPinned != null) return@sortedWith -1
                if (bPinned != null) return@sortedWith 1
                when (store.sortMode) {
                    BotSortMode.RECENT -> {
                        val ta = store.last[a.second.id]?.createdAt.orEmpty()
                        val tb = store.last[b.second.id]?.createdAt.orEmpty()
                        if (ta != tb) return@sortedWith tb.compareTo(ta)
                        a.first.compareTo(b.first)
                    }
                    BotSortMode.MANUAL -> {
                        val ma = store.manualOrder.indexOf(a.second.id).takeIf { it >= 0 }
                        val mb = store.manualOrder.indexOf(b.second.id).takeIf { it >= 0 }
                        if (ma != null && mb != null) return@sortedWith ma.compareTo(mb)
                        if (ma != null) return@sortedWith -1
                        if (mb != null) return@sortedWith 1
                        a.first.compareTo(b.first)
                    }
                }
            }
        }
    }

    fun moveBot(botId: String, delta: Int) {
        val ids = orderedBots.map { it.second.id }.toMutableList()
        val idx = ids.indexOf(botId)
        val target = idx + delta
        if (idx < 0 || target !in ids.indices) return
        ids.removeAt(idx)
        ids.add(target, botId)
        store.moveManualOrder(ids)
    }

    ConfirmAlertDialog(item = confirm, onDismiss = { confirm = null })

    val listState = rememberLazyListState()
    val scrolledTop by remember { derivedStateOf { listState.canScrollBackward } }
    val scrolledBottom by remember { derivedStateOf { listState.canScrollForward } }
    val topBarScrollBehavior = TopAppBarDefaults.pinnedScrollBehavior()

    Column(
        modifier = Modifier
            .fillMaxSize()
            .background(if (compact) p.page else p.card)
            .then(if (compact) Modifier.nestedScroll(topBarScrollBehavior.nestedScrollConnection) else Modifier),
    ) {
        if (compact) {
            TopAppBar(
                scrollBehavior = topBarScrollBehavior,
                colors = pebbleTopAppBarColors(containerColor = p.page, scrolledContainerColor = p.card),
                navigationIcon = {
                    Box {
                        IconButton(onClick = { sortMenuOpen = true }) {
                            Icon(painterResource(PebbleIcons.SwapVert), contentDescription = store.t("sortBots"), tint = p.text)
                        }
                        DropdownMenu(
                            expanded = sortMenuOpen,
                            onDismissRequest = { sortMenuOpen = false },
                            containerColor = p.card,
                        ) {
                            DropdownMenuItem(
                                text = { Text(store.t("sortByRecent"), color = p.text) },
                                trailingIcon = {
                                    if (store.sortMode == BotSortMode.RECENT) {
                                        Icon(painterResource(PebbleIcons.Check), contentDescription = null, tint = p.accent, modifier = Modifier.size(16.dp))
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
                                        Icon(painterResource(PebbleIcons.Check), contentDescription = null, tint = p.accent, modifier = Modifier.size(16.dp))
                                    }
                                },
                                onClick = {
                                    store.updateSortMode(BotSortMode.MANUAL)
                                    sortMenuOpen = false
                                },
                            )
                        }
                    }
                },
                title = {},
                actions = {
                    IconButton(onClick = onOpenSettings) {
                        Icon(painterResource(PebbleIcons.Settings), contentDescription = store.t("settings"), tint = p.text)
                    }
                },
            )
        } else {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .statusBarsPadding()
                    .padding(horizontal = 12.dp, vertical = 10.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                Surface(
                    color = p.s1,
                    shape = RoundedCornerShape(10.dp),
                    modifier = Modifier
                        .weight(1f)
                        .height(36.dp),
                ) {
                    Row(
                        modifier = Modifier
                            .fillMaxSize()
                            .padding(horizontal = 10.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        Icon(painterResource(PebbleIcons.Search), contentDescription = null, tint = p.mute, modifier = Modifier.size(17.dp))
                        Box(modifier = Modifier.weight(1f)) {
                            if (query.isEmpty()) {
                                Text(store.t("searchBot"), color = p.mute, fontSize = PebbleFont.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis)
                            }
                            BasicTextField(
                                value = query,
                                onValueChange = { query = it },
                                singleLine = true,
                                textStyle = TextStyle(color = p.text, fontSize = PebbleFont.secondary),
                                cursorBrush = SolidColor(p.accent),
                                modifier = Modifier.fillMaxWidth(),
                            )
                        }
                        if (query.isNotEmpty()) {
                            Icon(
                                painter = painterResource( PebbleIcons.Close),
                                contentDescription = store.t("clear"),
                                tint = p.mute,
                                modifier = Modifier
                                    .size(16.dp)
                                    .clickable { query = "" },
                            )
                        }
                    }
                }
                Box {
                    IconButton(
                        onClick = { sortMenuOpen = true },
                        modifier = Modifier.size(34.dp),
                    ) {
                        Icon(painterResource(PebbleIcons.SwapVert), contentDescription = store.t("sortBots"), tint = p.text2, modifier = Modifier.size(19.dp))
                    }
                    DropdownMenu(
                        expanded = sortMenuOpen,
                        onDismissRequest = { sortMenuOpen = false },
                        containerColor = p.card,
                    ) {
                        DropdownMenuItem(
                            text = { Text(store.t("sortByRecent"), color = p.text) },
                            trailingIcon = {
                                if (store.sortMode == BotSortMode.RECENT) {
                                    Icon(painterResource(PebbleIcons.Check), contentDescription = null, tint = p.accent, modifier = Modifier.size(16.dp))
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
                                    Icon(painterResource(PebbleIcons.Check), contentDescription = null, tint = p.accent, modifier = Modifier.size(16.dp))
                                }
                            },
                            onClick = {
                                store.updateSortMode(BotSortMode.MANUAL)
                                sortMenuOpen = false
                            },
                        )
                    }
                }
            }
        }

        if (!compact) {
            ScrollEdgeDivider(visible = scrolledTop)
        }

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
                    .let { if (compact) it.navigationBarsPadding() else it },
                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                verticalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                if (compact) {
                    // Search bar
                    item(key = "search") {
                        Surface(
                            color = p.card,
                            shape = RoundedCornerShape(12.dp),
                            modifier = Modifier
                                .fillMaxWidth()
                                .height(40.dp),
                        ) {
                            Row(
                                modifier = Modifier
                                    .fillMaxSize()
                                    .padding(horizontal = 12.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                Icon(painterResource(PebbleIcons.Search), contentDescription = null, tint = p.mute, modifier = Modifier.size(18.dp))
                                Box(modifier = Modifier.weight(1f)) {
                                    if (query.isEmpty()) {
                                        Text(store.t("searchBot"), color = p.mute, fontSize = PebbleFont.body)
                                    }
                                    BasicTextField(
                                        value = query,
                                        onValueChange = { query = it },
                                        singleLine = true,
                                        textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body),
                                        cursorBrush = SolidColor(p.accent),
                                        modifier = Modifier.fillMaxWidth(),
                                    )
                                }
                                if (query.isNotEmpty()) {
                                    Icon(
                                        painter = painterResource( PebbleIcons.Close),
                                        contentDescription = store.t("clear"),
                                        tint = p.mute,
                                        modifier = Modifier
                                            .size(18.dp)
                                            .clickable { query = "" },
                                    )
                                }
                            }
                        }
                    }
                }

                // Compatibility notice banner
                if (store.showCompatBanner) {
                    item(key = "compat_notice") {
                        val req = store.isClientUpgradeRequired
                        Surface(
                            color = if (req) p.pink else p.s1,
                            shape = RoundedCornerShape(16.dp),
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Row(
                                modifier = Modifier.padding(horizontal = 14.dp, vertical = 10.dp),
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

                // Update available notice banner
                if (store.showUpdateBanner) {
                    val latest = store.updateStatus?.latest
                    val ver = latest?.tag?.takeIf { it.isNotBlank() } ?: "v${latest?.version.orEmpty()}"
                    item(key = "update_notice") {
                        Surface(
                            color = p.s1,
                            shape = RoundedCornerShape(16.dp),
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Row(
                                modifier = Modifier.padding(horizontal = 14.dp, vertical = 10.dp),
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

                // Active takeover alert banner
                val to = store.takeovers.firstOrNull()
                if (to != null) {
                    item(key = "takeover_${to.id}") {
                        Surface(
                            color = p.pink,
                            shape = RoundedCornerShape(16.dp),
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(RoundedCornerShape(16.dp))
                                .clickable { onOpenDesktop(to.target ?: "local") },
                        ) {
                            Row(
                                modifier = Modifier.padding(horizontal = 14.dp, vertical = 10.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(10.dp),
                            ) {
                                Icon(painterResource(PebbleIcons.PanTool), contentDescription = null, tint = p.pinkInk, modifier = Modifier.size(18.dp))
                                Text(
                                    text = store.t(
                                        "takeoverBanner",
                                        mapOf("bot" to (to.botName ?: to.botId ?: "Bot"), "reason" to to.reason.orEmpty()),
                                    ),
                                    color = p.pinkInk,
                                    fontSize = PebbleFont.secondary,
                                    fontWeight = FontWeight.Medium,
                                    maxLines = 2,
                                    overflow = TextOverflow.Ellipsis,
                                    modifier = Modifier.weight(1f),
                                )
                                TextButton(
                                    onClick = { onOpenDesktop(to.target ?: "local") },
                                    contentPadding = PaddingValues(horizontal = 8.dp),
                                ) {
                                    Text(store.t("handleAction"), color = p.pinkInk, fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                                }
                            }
                        }
                    }
                }

                // Bots card
                if (orderedBots.isEmpty()) {
                    item(key = "empty") {
                        Text(
                            text = if (query.isEmpty()) store.t("noBotsYet") else store.t("noMatchedBots"),
                            color = p.mute,
                            fontSize = PebbleFont.body,
                            modifier = Modifier.padding(horizontal = 8.dp, vertical = 20.dp),
                        )
                    }
                } else {
                    item(key = "bots_card") {
                        Surface(
                            color = p.card,
                            shape = PebbleDimens.cardShape,
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Column(modifier = Modifier.fillMaxWidth()) {
                                orderedBots.forEachIndexed { pos, (rawIdx, bot) ->
                                    if (pos > 0) {
                                        HorizontalDivider(
                                            modifier = Modifier.padding(start = 64.dp, end = 14.dp),
                                            thickness = 0.5.dp,
                                            color = p.s2,
                                        )
                                    }
                                    val pinned = bot.id in store.pinnedIds
                                    val isUnread = (store.unread[bot.id] ?: 0) > 0
                                    val showMove = store.sortMode == BotSortMode.MANUAL && query.isEmpty() && !pinned && orderedBots.size > 1
                                    val tree = visibleSubBotsForSidebar(
                                        tasks = store.tasks[bot.id].orEmpty(),
                                        ripples = store.ripples[bot.id].orEmpty(),
                                    )
                                    val expanded = !tree.isEmpty && bot.id !in collapsedTrees
                                    val parentSelected = selectedBotId == bot.id && activeStageTaskId == null && activeStageRippleId == null
                                    BotListRow(
                                        store = store,
                                        bot = bot,
                                        index = rawIdx,
                                        selected = parentSelected,
                                        pinned = pinned,
                                        isUnread = isUnread,
                                        subBotCount = tree.totalSubCount,
                                        hasSubTree = !tree.isEmpty,
                                        treeExpanded = expanded,
                                        onToggleTree = if (tree.isEmpty) null else {
                                            {
                                                collapsedTrees = if (bot.id in collapsedTrees) {
                                                    collapsedTrees - bot.id
                                                } else {
                                                    collapsedTrees + bot.id
                                                }
                                            }
                                        },
                                        showMoveControls = showMove,
                                        canMoveUp = pos > 0 && orderedBots[pos - 1].second.id !in store.pinnedIds,
                                        canMoveDown = pos < orderedBots.lastIndex,
                                        onMoveUp = { moveBot(bot.id, -1) },
                                        onMoveDown = { moveBot(bot.id, 1) },
                                        onClick = { onSelectBot(bot.id) },
                                        onTogglePin = { store.togglePin(bot.id) },
                                        onToggleUnread = { store.toggleUnread(bot.id) },
                                        onDelete = if (store.bots.size > 1) {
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
                                    )
                                    if (expanded) {
                                        SubBotTreeSection(
                                            store = store,
                                            bot = bot,
                                            tree = tree,
                                            activeTaskId = activeStageTaskId,
                                            activeRippleId = activeStageRippleId,
                                            onSelectSubBot = { tk -> onSelectSubBot(bot.id, tk) },
                                            onSelectRipple = { rp -> onSelectRipple(bot.id, rp) },
                                        )
                                    }
                                }
                            }
                        }
                    }
                }

                item(key = "bottom_spacer") {
                    Spacer(Modifier.height(12.dp))
                }
            }
        }
        if (!compact) {
            ScrollEdgeDivider(visible = scrolledBottom)
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .navigationBarsPadding()
                    .padding(horizontal = 14.dp, vertical = 10.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Row(
                    modifier = Modifier
                        .clip(RoundedCornerShape(8.dp))
                        .clickable { onCreateBot?.invoke() }
                        .padding(horizontal = 6.dp, vertical = 6.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(5.dp),
                ) {
                    Icon(painterResource(PebbleIcons.Add), contentDescription = null, tint = p.text, modifier = Modifier.size(17.dp))
                    Text(store.t("newBot"), color = p.text, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium)
                }
                Spacer(Modifier.weight(1f))
                Row(
                    modifier = Modifier
                        .clip(RoundedCornerShape(8.dp))
                        .clickable { onOpenSettings() }
                        .padding(horizontal = 6.dp, vertical = 6.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(5.dp),
                ) {
                    Icon(painterResource(PebbleIcons.Settings), contentDescription = null, tint = p.text2, modifier = Modifier.size(17.dp))
                    Text(store.t("settings"), color = p.text2, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium)
                }
            }
        }
    }
}

@Composable
private fun SubBotTreeSection(
    store: PebbleStore,
    bot: BotStatus,
    tree: SidebarSubBotTree,
    activeTaskId: String?,
    activeRippleId: String?,
    onSelectSubBot: (BotTask) -> Unit,
    onSelectRipple: (Ripple) -> Unit,
) {
    val p = LocalPalette.current
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .height(IntrinsicSize.Min)
            .padding(start = 24.dp, end = 10.dp, bottom = 8.dp),
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Box(
            modifier = Modifier
                .width(1.dp)
                .fillMaxHeight()
                .padding(vertical = 4.dp)
                .background(p.s2),
        )
        Column(
            modifier = Modifier.weight(1f),
            verticalArrangement = Arrangement.spacedBy(2.dp),
        ) {
            tree.activeRipples.forEach { rp ->
                val members = tree.tasksByRipple[rp.id].orEmpty().ifEmpty { rp.members.orEmpty() }
                val selected = activeRippleId == rp.id
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(RoundedCornerShape(10.dp))
                        .background(if (selected) p.sel else p.card)
                        .clickable { onSelectRipple(rp) }
                        .padding(horizontal = 8.dp, vertical = 6.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Box(
                        modifier = Modifier
                            .size(24.dp)
                            .clip(CircleShape)
                            .background(p.s1),
                        contentAlignment = Alignment.Center,
                    ) {
                        Icon(
                            painter = painterResource(PebbleIcons.Hub),
                            contentDescription = null,
                            tint = p.text2,
                            modifier = Modifier.size(14.dp),
                        )
                    }
                    Text(
                        text = rp.displayTitle,
                        color = p.text,
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.SemiBold,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f),
                    )
                    Text(
                        text = "${rp.activeCount ?: 0}/${members.size}",
                        color = p.mute,
                        fontFamily = MonoFont,
                        fontSize = PebbleFont.caption,
                    )
                }
                members.forEach { tk ->
                    SubBotTreeRow(
                        store = store,
                        task = tk,
                        selected = activeTaskId == tk.id,
                        onClick = { onSelectSubBot(tk) },
                    )
                }
            }
            tree.standalone.forEach { tk ->
                SubBotTreeRow(
                    store = store,
                    task = tk,
                    selected = activeTaskId == tk.id,
                    onClick = { onSelectSubBot(tk) },
                )
            }
        }
    }
}

@Composable
private fun SubBotTreeRow(
    store: PebbleStore,
    task: BotTask,
    selected: Boolean,
    onClick: () -> Unit,
) {
    val p = LocalPalette.current
    val running = isSubBotRunning(task.status)
    val (fg, _) = taskStatusColors(task.status, p)
    val activeTool = if (running) store.taskTools[task.id].orEmpty() else ""
    val statusLine = if (activeTool.isNotEmpty()) {
        store.t("taskRunningTool", mapOf("tool" to activeTool))
    } else {
        taskStatusText(task.status, store)
    }
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(10.dp))
            .background(if (selected) p.sel else p.card)
            .clickable(onClick = onClick)
            .padding(horizontal = 8.dp, vertical = 6.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        BotAvatar(
            id = subBotAvatarSeed(task),
            size = 24.dp,
            color = parentBotColorHex(task.botId, store.bots),
            busy = running,
            subBot = true,
        )
        Column(
            modifier = Modifier.weight(1f),
            verticalArrangement = Arrangement.spacedBy(1.dp),
        ) {
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                Text(
                    text = subBotLabel(task),
                    color = p.text,
                    fontSize = PebbleFont.secondary,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f, fill = false),
                )
                task.role?.takeIf { it.isNotEmpty() }?.let { role ->
                    Text(
                        text = role,
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        maxLines = 1,
                    )
                }
            }
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(5.dp),
            ) {
                Box(
                    modifier = Modifier
                        .size(6.dp)
                        .clip(CircleShape)
                        .background(fg),
                )
                Text(
                    text = statusLine,
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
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
    subBotCount: Int = 0,
    hasSubTree: Boolean = false,
    treeExpanded: Boolean = true,
    onToggleTree: (() -> Unit)? = null,
    showMoveControls: Boolean,
    canMoveUp: Boolean,
    canMoveDown: Boolean,
    onMoveUp: () -> Unit,
    onMoveDown: () -> Unit,
    onClick: () -> Unit,
    onTogglePin: () -> Unit,
    onToggleUnread: () -> Unit,
    onDelete: (() -> Unit)?,
) {
    val p = LocalPalette.current
    var menuOpen by remember { mutableStateOf(false) }

    val lastMsg = store.last[bot.id]
    val unreadCount = store.unread[bot.id] ?: 0
    val tool = store.tools[bot.id].orEmpty()
    val liveLastTool = store.liveTurns[bot.id]?.lastTool.orEmpty()
    val hasTakeover = store.takeovers.any { it.botId == bot.id }
    val hasApproval = store.approvals.any { it.botId == bot.id }
    val hasQuestion = store.questions.any { it.botId == bot.id }
    val previewColor = when {
        hasTakeover -> p.danger
        hasApproval || hasQuestion || bot.isBusy -> p.busy
        else -> p.text2
    }
    val preview = when {
        hasTakeover -> store.t("takeoverWaitingBadge")
        hasApproval -> store.t("approvalWaitingBadge")
        hasQuestion -> store.t("questionWaitingBadge")
        bot.isBusy -> when {
            bot.compacting -> store.t("ctxCompactingStatus")
            liveLastTool.isNotEmpty() -> store.t("callingTool", mapOf("tool" to liveLastTool))
            tool.isNotEmpty() -> store.t("callingTool", mapOf("tool" to tool))
            else -> store.t("thinking")
        }
        lastMsg != null -> formatLastMessagePreview(lastMsg) { store.t(it) }
        else -> bot.description.orEmpty()
    }

    Box {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .testTag("bot.row.${bot.id}")
                .background(if (selected) p.sel else p.card)
                .combinedClickable(
                    onClick = onClick,
                    onLongClick = { menuOpen = true },
                )
                .padding(horizontal = 14.dp, vertical = 12.dp),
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
                verticalArrangement = Arrangement.spacedBy(3.dp),
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Row(
                        modifier = Modifier.weight(1f),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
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
                        if (pinned) {
                            Icon(
                                painter = painterResource( PebbleIcons.PushPin),
                                contentDescription = null,
                                tint = p.mute,
                                modifier = Modifier.size(13.dp),
                            )
                        }
                    }
                    Text(
                        text = formatShortTime(lastMsg?.createdAt),
                        color = p.mute,
                        fontSize = PebbleFont.caption,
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
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f),
                    )
                    if (hasSubTree && onToggleTree != null) {
                        TextButton(
                            onClick = onToggleTree,
                            contentPadding = PaddingValues(horizontal = 6.dp, vertical = 0.dp),
                            modifier = Modifier.height(24.dp),
                        ) {
                            if (subBotCount > 0) {
                                Text(
                                    text = "$subBotCount",
                                    color = p.text2,
                                    fontFamily = MonoFont,
                                    fontSize = PebbleFont.caption,
                                    fontWeight = FontWeight.SemiBold,
                                )
                            }
                            Icon(
                                painter = painterResource(if (treeExpanded) PebbleIcons.ExpandMore else PebbleIcons.ChevronRight),
                                contentDescription = store.t(if (treeExpanded) "subBotCollapse" else "subBotExpand"),
                                tint = p.text2,
                                modifier = Modifier.size(16.dp),
                            )
                        }
                    }
                    if (unreadCount > 0) {
                        Box(
                            modifier = Modifier
                                .clip(CircleShape)
                                .background(p.lilac)
                                .padding(horizontal = 7.dp, vertical = 2.dp),
                            contentAlignment = Alignment.Center,
                        ) {
                            Text(
                                text = "$unreadCount",
                                color = p.lilacInk,
                                fontSize = PebbleFont.caption,
                                fontWeight = FontWeight.Bold,
                            )
                        }
                    }
                }
            }

            if (showMoveControls) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    IconButton(
                        onClick = onMoveUp,
                        enabled = canMoveUp,
                        modifier = Modifier.size(30.dp),
                    ) {
                        Icon(painterResource( PebbleIcons.ArrowUpward),
                            contentDescription = store.t("moveUp"),
                            tint = if (canMoveUp) p.text2 else p.mute.copy(alpha = 0.35f),
                            modifier = Modifier.size(16.dp),
                        )
                    }
                    IconButton(
                        onClick = onMoveDown,
                        enabled = canMoveDown,
                        modifier = Modifier.size(30.dp),
                    ) {
                        Icon(painterResource( PebbleIcons.ArrowDownward),
                            contentDescription = store.t("moveDown"),
                            tint = if (canMoveDown) p.text2 else p.mute.copy(alpha = 0.35f),
                            modifier = Modifier.size(16.dp),
                        )
                    }
                }
            }
        }

        DropdownMenu(
            expanded = menuOpen,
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
