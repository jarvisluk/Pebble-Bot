package ai.pebble.android.ui.bots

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
import androidx.compose.foundation.lazy.itemsIndexed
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
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import ai.pebble.android.data.BotSortMode
import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.BotTask
import ai.pebble.android.data.ConnState
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.totalRoutineErrors
import ai.pebble.android.data.Ripple
import ai.pebble.android.data.formatLastMessagePreview
import ai.pebble.android.data.formatShortTime
import ai.pebble.android.ui.chat.SidebarSubBotTree
import ai.pebble.android.ui.chat.isSubBotRunning
import ai.pebble.android.ui.desktop.StageStateOps
import ai.pebble.android.ui.chat.parentBotColorHex
import ai.pebble.android.ui.chat.subBotAvatarSeed
import ai.pebble.android.ui.chat.subBotLabel
import ai.pebble.android.ui.chat.taskStatusColors
import ai.pebble.android.ui.chat.taskStatusText
import ai.pebble.android.ui.chat.visibleSubBotsForSidebar
import ai.pebble.android.ui.nav.resolveQuickDesktopDestination
import ai.pebble.android.ui.theme.BotAvatar
import ai.pebble.android.ui.theme.BotTagBadge
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.ConfirmAlertDialog
import ai.pebble.android.ui.theme.ConfirmItem
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleDimens
import kotlinx.coroutines.launch
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.expandVertically
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.shrinkVertically
import androidx.compose.ui.res.painterResource
import ai.pebble.android.ui.theme.PebbleIcons

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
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
    var collapsedTrees by remember { mutableStateOf<Set<String>>(emptySet()) }
    var confirm by remember { mutableStateOf<ConfirmItem?>(null) }

    val orderedBots by remember(store) {
        derivedStateOf {
            val q = query.trim().lowercase()
            val pinnedIndex = HashMap<String, Int>(store.pinnedIds.size * 2).apply {
                store.pinnedIds.forEachIndexed { idx, id -> put(id, idx) }
            }
            val manualIndex = HashMap<String, Int>(store.manualOrder.size * 2).apply {
                store.manualOrder.forEachIndexed { idx, id -> put(id, idx) }
            }
            val indexed = store.bots.mapIndexed { idx, bot -> idx to bot }.filter { (_, b) ->
                q.isEmpty() || b.displayName.lowercase().contains(q) || b.trimmedTag.lowercase().contains(q) || b.id.lowercase().contains(q) ||
                    b.description.orEmpty().lowercase().contains(q)
            }
            indexed.sortedWith { a, b ->
                val aPinned = pinnedIndex[a.second.id]
                val bPinned = pinnedIndex[b.second.id]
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
                        val ma = manualIndex[a.second.id]
                        val mb = manualIndex[b.second.id]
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
    val keyboardController = LocalSoftwareKeyboardController.current
    val haptic = LocalHapticFeedback.current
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
        val takeoverTargets = store.takeovers.map { it.target?.trim().orEmpty().ifEmpty { "local" } }.toSet()
        DropdownMenu(
            expanded = expanded,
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
            DropdownMenu(
                expanded = sortMenuOpen,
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
            }
        }
    }

    fun LazyListScope.botListItems(includeSearchBar: Boolean) {
        if (includeSearchBar) {
            item(key = "search_bar") {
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
            item(key = "connection_notice") {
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
            item(key = "compat_notice") {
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
            item(key = "update_notice") {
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
            item(key = "routine_errors_notice") {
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
            item(key = "takeover_${to.id}") {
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
        if (orderedBots.isEmpty()) {
            if (query.isNotEmpty() || !showConnBanner) {
                item(key = "empty") {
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
        } else {
            itemsIndexed(orderedBots, key = { _, (_, b) -> "bot_${b.id}" }) { pos, (rawIdx, bot) ->
                val pinned = bot.id in store.pinnedIds
                val isUnread = (store.unread[bot.id] ?: 0) > 0
                val showMove = store.sortMode == BotSortMode.MANUAL && query.isEmpty() && !pinned && orderedBots.size > 1
                val tree = visibleSubBotsForSidebar(
                    tasks = store.tasks[bot.id].orEmpty(),
                    ripples = store.ripples[bot.id].orEmpty(),
                )
                val expanded = !tree.isEmpty && bot.id !in collapsedTrees
                val parentSelected = !compact && selectedBotId == bot.id && activeStageTaskId == null && activeStageRippleId == null
                Column(
                    modifier = Modifier.fillMaxWidth(),
                    verticalArrangement = Arrangement.spacedBy(2.dp),
                ) {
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
                        onTogglePin = {
                            haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                            store.togglePin(bot.id)
                        },
                        onToggleUnread = {
                            haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                            store.toggleUnread(bot.id)
                        },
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
                    )
                    AnimatedVisibility(
                        visible = expanded,
                        enter = expandVertically() + fadeIn(),
                        exit = shrinkVertically() + fadeOut(),
                    ) {
                        SubBotTreeSection(
                            store = store,
                            bot = bot,
                            tree = tree,
                            compact = compact,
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
                    item(key = "bottom_spacer") {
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

@Composable
private fun SubBotTreeSection(
    store: PebbleStore,
    bot: BotStatus,
    tree: SidebarSubBotTree,
    compact: Boolean,
    activeTaskId: String?,
    activeRippleId: String?,
    onSelectSubBot: (BotTask) -> Unit,
    onSelectRipple: (Ripple) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .height(IntrinsicSize.Min)
            .padding(start = 20.dp, end = 0.dp, bottom = 4.dp),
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
                val selected = !compact && activeRippleId == rp.id
                val isIdle = rp.id in tree.idleRippleIds
                if (isIdle) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        Row(
                            modifier = Modifier
                                .weight(1f)
                                .heightIn(min = 48.dp)
                                .clip(RoundedCornerShape(10.dp))
                                .background(if (selected) p.sel else Color.Transparent)
                                .clickable { onSelectRipple(rp) }
                                .padding(horizontal = 8.dp, vertical = 6.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Box(
                                modifier = Modifier
                                    .size(scaledIconDp(24.dp, maxScale = 1.35f))
                                    .clip(CircleShape)
                                    .background(p.s1),
                                contentAlignment = Alignment.Center,
                            ) {
                                Icon(
                                    painter = painterResource(PebbleIcons.Hub),
                                    contentDescription = null,
                                    tint = p.mute,
                                    modifier = Modifier.size(scaledIconDp(14.dp, maxScale = 1.35f)),
                                )
                            }
                            Column(modifier = Modifier.weight(1f)) {
                                Text(
                                    text = rp.displayTitle,
                                    color = p.text2,
                                    fontSize = PebbleFont.secondary,
                                    fontWeight = FontWeight.SemiBold,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                Text(
                                    text = if (members.isEmpty()) {
                                        store.t("subBotIdleBadge")
                                    } else {
                                        "${store.t("subBotIdleBadge")} · ${store.t("subBotIdleMembersHint", mapOf("n" to members.size))}"
                                    },
                                    color = p.mute,
                                    fontSize = PebbleFont.caption,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                        }
                        OutlinedButton(
                            onClick = {
                                scope.launch {
                                    runCatching {
                                        store.updateRipple(rp.id, status = "completed", cleanupWorktrees = true)
                                    }
                                }
                            },
                            contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                        ) {
                            Text(
                                text = store.t("subBotEndAction"),
                                fontSize = PebbleFont.caption,
                                fontWeight = FontWeight.SemiBold,
                                maxLines = 1,
                            )
                        }
                    }
                } else {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(RoundedCornerShape(10.dp))
                            .background(if (selected) p.sel else Color.Transparent)
                            .clickable { onSelectRipple(rp) }
                            .padding(horizontal = 8.dp, vertical = 6.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Box(
                            modifier = Modifier
                                .size(scaledIconDp(24.dp, maxScale = 1.35f))
                                .clip(CircleShape)
                                .background(p.s1),
                            contentAlignment = Alignment.Center,
                        ) {
                            Icon(
                                painter = painterResource(PebbleIcons.Hub),
                                contentDescription = null,
                                tint = p.text2,
                                modifier = Modifier.size(scaledIconDp(14.dp, maxScale = 1.35f)),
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
                            selected = !compact && activeTaskId == tk.id,
                            onClick = { onSelectSubBot(tk) },
                        )
                    }
                }
            }
            tree.standalone.forEach { tk ->
                SubBotTreeRow(
                    store = store,
                    task = tk,
                    selected = !compact && activeTaskId == tk.id,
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
            .background(if (selected) p.sel else Color.Transparent)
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
    val hasSecret = store.secrets.any { it.botId == bot.id }
    val hasApproval = store.approvals.any { it.botId == bot.id }
    val hasQuestion = store.questions.any { it.botId == bot.id }
    val previewColor = when {
        hasTakeover || hasSecret || hasApproval || hasQuestion || bot.isBusy -> p.busyInk
        bot.routineErrorCount > 0 -> p.danger
        lastMsg != null -> p.text2
        else -> p.mute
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
        lastMsg != null -> formatLastMessagePreview(lastMsg) { store.t(it) }
        else -> bot.description.orEmpty()
    }

    Box {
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
                .padding(horizontal = 10.dp, vertical = 10.dp),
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
                        if (pinned) {
                            Icon(
                                painter = painterResource(PebbleIcons.PushPin),
                                contentDescription = null,
                                tint = p.mute,
                                modifier = Modifier.size(scaledIconDp(13.dp)),
                            )
                        }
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
                        text = formatShortTime(lastMsg?.createdAt),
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
                    if (hasSubTree && onToggleTree != null) {
                        TextButton(
                            onClick = onToggleTree,
                            contentPadding = PaddingValues(horizontal = 6.dp, vertical = 0.dp),
                            modifier = Modifier.heightIn(min = 28.dp),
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
                                modifier = Modifier.size(scaledIconDp(16.dp)),
                            )
                        }
                    }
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

            if (showMoveControls) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    IconButton(
                        onClick = onMoveUp,
                        enabled = canMoveUp,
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
