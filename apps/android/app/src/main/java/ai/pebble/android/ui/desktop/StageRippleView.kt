package ai.pebble.android.ui.desktop

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.runtime.derivedStateOf
import ai.pebble.android.ui.theme.ScrollEdgeDivider
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilterChip
import androidx.compose.material3.FilterChipDefaults
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Slider
import androidx.compose.material3.SliderDefaults
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.BotTask
import ai.pebble.android.data.getChatDraft
import ai.pebble.android.data.rippleDraftKey
import ai.pebble.android.data.setChatDraft
import ai.pebble.android.data.HubException
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.Ripple
import ai.pebble.android.data.RipplePost
import ai.pebble.android.data.errText
import ai.pebble.android.data.formatShortTime
import ai.pebble.android.ui.chat.CompactRoutingBadge
import ai.pebble.android.ui.chat.MarkdownText
import ai.pebble.android.ui.chat.formatTaskRouting
import ai.pebble.android.ui.chat.isSubBotRunning
import ai.pebble.android.ui.chat.parentBotColorHex
import ai.pebble.android.ui.chat.rippleStatusColors
import ai.pebble.android.ui.chat.rippleStatusText
import ai.pebble.android.ui.chat.subBotAvatarSeed
import ai.pebble.android.ui.chat.taskStatusColors
import ai.pebble.android.ui.chat.taskStatusText
import ai.pebble.android.ui.settings.GlobalModelInputWithMenu
import ai.pebble.android.ui.settings.ModelInputWithMenu
import ai.pebble.android.ui.settings.harnessLabelForSelection
import ai.pebble.android.ui.settings.installedHarnessList
import ai.pebble.android.ui.settings.orderedGlobalHarnesses
import ai.pebble.android.ui.theme.BotAvatar
import ai.pebble.android.ui.theme.ConfirmAlertDialog
import ai.pebble.android.ui.theme.ConfirmItem
import ai.pebble.android.ui.theme.LoadingContent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.StatusTextBanner
import ai.pebble.android.ui.theme.TagPill
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import java.util.Locale
import kotlin.math.PI
import kotlin.math.cos
import kotlin.math.roundToInt
import kotlin.math.sin

private enum class RippleSubTab { BOARD, MEMBERS, GRAPH }

private data class RippleGraphNode(
    val id: String,
    val label: String,
    val task: BotTask?,
    val angle: Double,
)

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
internal fun StageRippleView(
    store: PebbleStore,
    botId: String,
    rippleId: String,
    inWideStage: Boolean,
    onOpenTask: (BotTask) -> Unit,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()

    val botIndex = store.bots.indexOfFirst { it.id == botId }
    val bot = if (botIndex >= 0) store.bots[botIndex] else null
    val pal = p.bot(botId, botIndex.coerceAtLeast(0), bot?.color)

    var tab by remember(botId, rippleId) { mutableStateOf(RippleSubTab.BOARD) }
    var fallbackRipple by remember(botId, rippleId) { mutableStateOf<Ripple?>(null) }
    var memberFilter by remember(botId, rippleId) { mutableStateOf("") }
    val draftKey = rippleDraftKey(rippleId)
    val postDraft = store.getChatDraft(draftKey)
    var posting by remember(botId, rippleId) { mutableStateOf(false) }
    var busyAction by remember(botId, rippleId) { mutableStateOf(false) }
    var err by remember(botId, rippleId) { mutableStateOf("") }
    var notice by remember(botId, rippleId) { mutableStateOf("") }
    var landConflicts by remember(botId, rippleId) { mutableStateOf<List<String>>(emptyList()) }
    var landConflictBranch by remember(botId, rippleId) { mutableStateOf<String?>(null) }
    var confirm by remember(botId, rippleId) { mutableStateOf<ConfirmItem?>(null) }
    var showCloseDialog by remember(botId, rippleId) { mutableStateOf(false) }
    var closeCleanupWorktrees by remember(botId, rippleId) { mutableStateOf(true) }
    var landMemberTarget by remember(botId, rippleId) { mutableStateOf<BotTask?>(null) }
    var landMemberRemoveWorktree by remember(botId, rippleId) { mutableStateOf(true) }
    var forceRetireTarget by remember(botId, rippleId) { mutableStateOf<Pair<String, List<String>>?>(null) }

    var showAddMember by remember(botId, rippleId) { mutableStateOf(false) }
    var addAlias by remember(botId, rippleId) { mutableStateOf("") }
    var addRole by remember(botId, rippleId) { mutableStateOf("worker") }
    var addIsolation by remember(botId, rippleId) { mutableStateOf("worktree") }
    var addHarness by remember(botId, rippleId) { mutableStateOf("") }
    var addModel by remember(botId, rippleId) { mutableStateOf("") }
    var addForkFrom by remember(botId, rippleId) { mutableStateOf("") }
    var addBrief by remember(botId, rippleId) { mutableStateOf("") }
    var addingMember by remember(botId, rippleId) { mutableStateOf(false) }
    var addErr by remember(botId, rippleId) { mutableStateOf("") }

    var switchingMember by remember(botId, rippleId) { mutableStateOf<BotTask?>(null) }
    var switchHarness by remember(botId, rippleId) { mutableStateOf("") }
    var switchModel by remember(botId, rippleId) { mutableStateOf("") }
    var switchReason by remember(botId, rippleId) { mutableStateOf("") }
    var switchingBusy by remember(botId, rippleId) { mutableStateOf(false) }
    var switchErr by remember(botId, rippleId) { mutableStateOf("") }

    var graphStep by remember(botId, rippleId) { mutableIntStateOf(0) }
    var graphPlaying by remember(botId, rippleId) { mutableStateOf(false) }

    val ripple = store.ripples[botId]?.firstOrNull { it.id == rippleId } ?: fallbackRipple
    val members = remember(store.tasks[botId], ripple?.members, rippleId) {
        val fromTasks = store.tasks[botId].orEmpty().filter { it.rippleId == rippleId }
        val base = if (fromTasks.isNotEmpty()) fromTasks else ripple?.members.orEmpty()
        base.sortedBy { it.createdAt.orEmpty() }
    }
    val posts = store.ripplePosts[rippleId].orEmpty()
    val live = ripple?.isActive == true

    val filteredPosts = remember(posts, memberFilter) {
        val f = memberFilter.trim().lowercase()
        if (f.isEmpty()) posts
        else posts.filter { post ->
            val author = (post.authorAlias ?: post.authorKind).lowercase()
            author == f || post.mentions.orEmpty().any { it.lowercase() == f || it.lowercase() == "all" }
        }
    }

    val activeMembers = remember(members) { members.filter { !it.isTerminal && it.status != "waiting" } }
    val standingByMembers = remember(members) { members.filter { it.status == "waiting" } }
    val retiredMembers = remember(members) { members.filter { it.isTerminal } }

    suspend fun refreshIncremental() {
        val lastSeq = store.ripplePosts[rippleId]?.lastOrNull()?.seq ?: 0L
        runCatching { store.fetchRipplePosts(rippleId, afterSeq = lastSeq, limit = 200) }
        runCatching { store.fetchRipple(rippleId) }.onSuccess { updated ->
            fallbackRipple = updated
            updated.members.orEmpty().forEach { store.upsertBotTask(it) }
        }
    }

    LaunchedEffect(botId, rippleId) {
        err = ""
        notice = ""
        landConflicts = emptyList()
        landConflictBranch = null
        if (rippleId.isEmpty()) return@LaunchedEffect
        runCatching {
            val fetched = store.fetchRipple(rippleId)
            fallbackRipple = fetched
            fetched.members.orEmpty().forEach { store.upsertBotTask(it) }
            store.fetchRipplePosts(rippleId, afterSeq = 0L, limit = 300)
        }.onFailure {
            err = errText(it, store.t("opFailed"))
        }
        graphStep = store.ripplePosts[rippleId].orEmpty().size
    }

    val eventSeq = store.rippleEventSeq[rippleId] ?: 0
    LaunchedEffect(eventSeq) {
        if (eventSeq > 0) refreshIncremental()
    }

    LaunchedEffect(posts.size) {
        if (graphStep == 0 || graphStep > posts.size) {
            graphStep = posts.size
        }
    }

    LaunchedEffect(graphPlaying, posts.size) {
        while (graphPlaying && posts.isNotEmpty()) {
            delay(1100L)
            if (!graphPlaying) break
            graphStep = if (graphStep >= posts.size) 1 else graphStep + 1
        }
        if (posts.isEmpty()) graphPlaying = false
    }

    val sectionBg = if (inWideStage) p.s1 else p.card
    val pageBg = if (inWideStage) p.card else p.page
    val sectionShape = RoundedCornerShape(16.dp)

    fun authorLabel(post: RipplePost): String = when (post.authorKind) {
        "coordinator" -> store.t("rippleAuthorCoordinator")
        "user" -> store.t("rippleAuthorUser")
        "system" -> store.t("rippleAuthorSystem")
        else -> {
            val a = post.authorAlias.orEmpty().trim()
            if (a.isEmpty()) post.authorKind else "@$a"
        }
    }

    fun sendBoardPost() {
        val text = postDraft.trim()
        if (text.isEmpty() || posting) return
        store.setChatDraft(draftKey, "")
        posting = true
        err = ""
        notice = ""
        landConflicts = emptyList()
        landConflictBranch = null
        scope.launch {
            runCatching { store.postRippleBoard(rippleId, text) }
                .onSuccess { graphStep = store.ripplePosts[rippleId].orEmpty().size }
                .onFailure {
                    store.setChatDraft(draftKey, text)
                    err = errText(it, store.t("opFailed"))
                }
            posting = false
        }
    }

    fun performLandMember(alias: String, removeWorktree: Boolean) {
        if (busyAction || alias.isEmpty()) return
        busyAction = true
        err = ""
        notice = ""
        landConflicts = emptyList()
        landConflictBranch = null
        scope.launch {
            try {
                val res = store.landRippleMember(rippleId, alias, removeWorktree = removeWorktree)
                notice = formatLandSuccessMessage(res, store::t)
                refreshIncremental()
            } catch (ex: CancellationException) {
                throw ex
            } catch (ex: Throwable) {
                val hubEx = ex as? HubException
                landConflicts = hubEx?.conflicts.orEmpty()
                landConflictBranch = hubEx?.branch
                err = errText(ex, store.t("taskLandFailed"))
            } finally {
                busyAction = false
            }
        }
    }

    fun retireMember(alias: String, force: Boolean) {
        if (busyAction || alias.isEmpty()) return
        busyAction = true
        err = ""
        notice = ""
        landConflicts = emptyList()
        landConflictBranch = null
        scope.launch {
            try {
                store.retireRippleMember(rippleId, alias, force = force)
                refreshIncremental()
            } catch (ex: CancellationException) {
                throw ex
            } catch (ex: Throwable) {
                if (!force && isUnlandedWorktreeError(ex)) {
                    val unlandedFiles = (ex as? HubException)?.files.orEmpty()
                    forceRetireTarget = alias to unlandedFiles
                } else {
                    err = errText(ex, store.t("opFailed"))
                }
            } finally {
                busyAction = false
            }
        }
    }

    Column(
        modifier = modifier
            .fillMaxSize()
            .background(pageBg),
    ) {
        val status = ripple?.status ?: "active"
        val (statusFg, statusBg) = rippleStatusColors(status, p)
        val meta = listOfNotNull(
            store.t("rippleMembersCount", mapOf("n" to members.size)),
            store.t("ripplePostsCount", mapOf("n" to maxOf(posts.size, ripple?.postCount ?: 0))),
            ripple?.totalCostUsd?.takeIf { it > 0.0 }?.let { String.format(Locale.US, "$%.4f", it) },
        ).joinToString(" · ")

        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 16.dp, vertical = 10.dp),
            verticalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Icon(
                    painter = painterResource(PebbleIcons.Hub),
                    contentDescription = null,
                    tint = pal.accent,
                    modifier = Modifier.size(20.dp),
                )
                Text(
                    text = ripple?.displayTitle ?: rippleId,
                    color = p.text,
                    fontSize = PebbleFont.cardTitle,
                    fontWeight = FontWeight.Bold,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f),
                )
                TagPill(rippleStatusText(status, store), statusBg, statusFg)
            }

            ripple?.goal?.trim()?.takeIf { it.isNotEmpty() }?.let { g ->
                Text(
                    text = g,
                    color = p.text2,
                    fontSize = PebbleFont.secondary,
                    maxLines = 3,
                    overflow = TextOverflow.Ellipsis,
                )
            }

            val projectDir = ripple?.workdir?.trim()?.takeIf { it.isNotEmpty() }
                ?: ripple?.repoRoot?.trim()?.takeIf { it.isNotEmpty() }
            val targetBranch = ripple?.targetBranch?.trim()?.takeIf { it.isNotEmpty() }
            if (projectDir != null || targetBranch != null) {
                Column(
                    modifier = Modifier.fillMaxWidth(),
                    verticalArrangement = Arrangement.spacedBy(3.dp),
                ) {
                    if (projectDir != null) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            Text(
                                text = store.t("rippleProjectDir"),
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                                fontWeight = FontWeight.Medium,
                            )
                            Text(
                                text = projectDir,
                                color = p.text2,
                                fontFamily = MonoFont,
                                fontSize = PebbleFont.caption,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f),
                            )
                        }
                    }
                    if (targetBranch != null) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            Text(
                                text = store.t("rippleTargetBranch"),
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                                fontWeight = FontWeight.Medium,
                            )
                            Surface(color = p.s1, shape = CircleShape) {
                                Text(
                                    text = targetBranch,
                                    color = p.text2,
                                    fontFamily = MonoFont,
                                    fontSize = PebbleFont.caption,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                    modifier = Modifier.padding(horizontal = 7.dp, vertical = 1.dp),
                                )
                            }
                        }
                    }
                }
            }

            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(
                    text = meta,
                    color = p.mute,
                    fontFamily = MonoFont,
                    fontSize = PebbleFont.caption,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f),
                )
                if (live) {
                    OutlinedButton(
                        onClick = {
                            if (!busyAction && ripple != null) {
                                busyAction = true
                                err = ""
                                notice = ""
                                landConflicts = emptyList()
                                landConflictBranch = null
                                val next = if (ripple.status == "paused") "active" else "paused"
                                scope.launch {
                                    runCatching { store.updateRipple(rippleId, status = next) }
                                        .onSuccess { fallbackRipple = it }
                                        .onFailure { err = errText(it, store.t("opFailed")) }
                                    busyAction = false
                                }
                            }
                        },
                        enabled = !busyAction,
                        contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                    ) {
                        Text(
                            text = store.t(if (status == "paused") "rippleResumeBtn" else "ripplePauseBtn"),
                            color = p.text,
                            fontSize = PebbleFont.caption,
                        )
                    }
                    OutlinedButton(
                        onClick = {
                            closeCleanupWorktrees = true
                            showCloseDialog = true
                        },
                        enabled = !busyAction,
                        contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                    ) {
                        Text(store.t("rippleCloseBtn"), color = p.danger, fontSize = PebbleFont.caption)
                    }
                }
            }
        }

        val tabs = listOf(
            RippleSubTab.BOARD to store.t("rippleTabBoard"),
            RippleSubTab.MEMBERS to store.t("rippleTabMembers"),
            RippleSubTab.GRAPH to store.t("rippleTabGraph"),
        )
        SingleChoiceSegmentedButtonRow(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 16.dp)
                .padding(bottom = 10.dp),
        ) {
            tabs.forEachIndexed { idx, (st, label) ->
                SegmentedButton(
                    selected = tab == st,
                    onClick = { tab = st },
                    shape = SegmentedButtonDefaults.itemShape(index = idx, count = tabs.size),
                    colors = SegmentedButtonDefaults.colors(
                        activeContainerColor = p.s1,
                        activeContentColor = p.text,
                        inactiveContainerColor = Color.Transparent,
                        inactiveContentColor = p.text2,
                    ),
                ) {
                    Text(
                        text = label,
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.Medium,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
        }

        val boardListState = rememberLazyListState()
        val membersScrollState = rememberScrollState()
        val graphScrollState = rememberScrollState()
        val scrolledTop by remember(tab) {
            derivedStateOf {
                when (tab) {
                    RippleSubTab.BOARD -> boardListState.canScrollBackward
                    RippleSubTab.MEMBERS -> membersScrollState.canScrollBackward
                    RippleSubTab.GRAPH -> graphScrollState.canScrollBackward
                }
            }
        }

        ScrollEdgeDivider(visible = scrolledTop)

        if (landConflicts.isNotEmpty()) {
            WorktreeLandConflictBanner(
                store = store,
                errorText = err,
                conflicts = landConflicts,
                branch = landConflictBranch,
                modifier = Modifier.padding(horizontal = 16.dp, vertical = 4.dp),
            )
        } else if (err.isNotEmpty()) {
            StatusTextBanner(text = err, error = true, modifier = Modifier.padding(horizontal = 16.dp, vertical = 4.dp))
        } else if (notice.isNotEmpty()) {
            StatusTextBanner(text = notice, error = false, modifier = Modifier.padding(horizontal = 16.dp, vertical = 4.dp))
        }

        when (tab) {
            RippleSubTab.BOARD -> {
                val aliases = listOf("coordinator") + members.mapNotNull { it.alias?.trim()?.takeIf { a -> a.isNotEmpty() } }

                LazyColumn(
                    state = boardListState,
                    modifier = Modifier
                        .weight(1f)
                        .fillMaxWidth(),
                    contentPadding = PaddingValues(horizontal = 16.dp, vertical = 10.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    item(key = "filter_chips") {
                        LazyRow(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            item(key = "filter_all") {
                                FilterChip(
                                    selected = memberFilter.isEmpty(),
                                    onClick = { memberFilter = "" },
                                    label = { Text(store.t("rippleFilterAll"), fontSize = PebbleFont.caption) },
                                    colors = FilterChipDefaults.filterChipColors(
                                        selectedContainerColor = pal.accent,
                                        selectedLabelColor = pal.onAccent,
                                    ),
                                )
                            }
                            items(aliases, key = { "filter_$it" }) { alias ->
                                FilterChip(
                                    selected = memberFilter == alias,
                                    onClick = { memberFilter = alias },
                                    label = { Text("@$alias", fontSize = PebbleFont.caption) },
                                    colors = FilterChipDefaults.filterChipColors(
                                        selectedContainerColor = pal.accent,
                                        selectedLabelColor = pal.onAccent,
                                    ),
                                )
                            }
                        }
                    }

                    if (filteredPosts.isEmpty()) {
                        item(key = "empty_board") {
                            Box(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .clip(sectionShape)
                                    .background(sectionBg)
                                    .padding(14.dp),
                            ) {
                                Text(store.t("rippleBoardEmpty"), color = p.text2, fontSize = PebbleFont.secondary)
                            }
                        }
                    } else {
                        items(filteredPosts, key = { it.seq }) { post ->
                            RipplePostCard(
                                post = post,
                                author = authorLabel(post),
                                parentBotId = botId,
                                parentColorHex = parentBotColorHex(botId, store.bots),
                                isAuthorRunning = post.authorKind == "member" && members.any { m ->
                                    (m.id == post.authorId || (!post.authorAlias.isNullOrEmpty() && m.alias == post.authorAlias)) && isSubBotRunning(m.status)
                                },
                                accent = pal.accent,
                                accentSoft = pal.soft,
                                bg = sectionBg,
                                shape = sectionShape,
                            )
                        }
                    }
                }

                if (live) {
                    val rippleInputFocus = remember(rippleId) { FocusRequester() }
                    val rippleKeyboard = LocalSoftwareKeyboardController.current
                    val rippleTapInteraction = remember { MutableInteractionSource() }
                    HorizontalDivider(color = p.s2, thickness = 0.5.dp)
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clickable(
                                interactionSource = rippleTapInteraction,
                                indication = null,
                                onClick = {
                                    runCatching { rippleInputFocus.requestFocus() }
                                    rippleKeyboard?.show()
                                },
                            )
                            .padding(horizontal = 16.dp, vertical = 10.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        OutlinedTextField(
                            value = postDraft,
                            onValueChange = { store.setChatDraft(draftKey, it) },
                            placeholder = { Text(store.t("ripplePostPlaceholder"), fontSize = PebbleFont.secondary) },
                            maxLines = 4,
                            modifier = Modifier
                                .weight(1f)
                                .heightIn(min = 48.dp)
                                .focusRequester(rippleInputFocus),
                        )
                        Button(
                            onClick = ::sendBoardPost,
                            enabled = !posting && postDraft.trim().isNotEmpty(),
                            colors = ButtonDefaults.buttonColors(containerColor = pal.accent, contentColor = pal.onAccent),
                        ) {
                            LoadingContent(loading = posting, color = pal.onAccent) {
                                Text(store.t("ripplePostSend"), fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                            }
                        }
                    }
                }
            }

            RippleSubTab.MEMBERS -> {
                Column(
                    modifier = Modifier
                        .weight(1f)
                        .fillMaxWidth()
                        .verticalScroll(membersScrollState)
                        .padding(horizontal = 16.dp, vertical = 8.dp),
                    verticalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    if (live) {
                        Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
                            Button(
                                onClick = {
                                    addErr = ""
                                    showAddMember = true
                                },
                                colors = ButtonDefaults.buttonColors(containerColor = pal.accent, contentColor = pal.onAccent),
                                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                            ) {
                                Icon(
                                    painter = painterResource(PebbleIcons.Add),
                                    contentDescription = null,
                                    modifier = Modifier.size(16.dp),
                                )
                                Spacer(Modifier.size(4.dp))
                                Text(store.t("rippleAddMemberBtn"), fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                            }
                        }
                    }

                    if (members.isEmpty()) {
                        Box(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(sectionShape)
                                .background(sectionBg)
                                .padding(14.dp),
                        ) {
                            Text(store.t("rippleMembersEmpty"), color = p.text2, fontSize = PebbleFont.secondary)
                        }
                    } else {
                        val groups = listOf(
                            store.t("rippleMembersActive") to activeMembers,
                            store.t("rippleMembersStandingBy") to standingByMembers,
                            store.t("rippleMembersRetired") to retiredMembers,
                        ).filter { it.second.isNotEmpty() }

                        groups.forEach { (groupTitle, list) ->
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                Text(
                                    text = groupTitle,
                                    color = p.mute,
                                    fontSize = PebbleFont.caption,
                                    fontWeight = FontWeight.SemiBold,
                                    modifier = Modifier.weight(1f),
                                )
                                Text(
                                    text = "${list.size}",
                                    color = p.mute,
                                    fontFamily = MonoFont,
                                    fontSize = PebbleFont.caption,
                                )
                            }

                            list.forEach { member ->
                                val (mFg, mBg) = taskStatusColors(member.status, p)
                                val routing = formatTaskRouting(member.placement, member.deviceId, store.nodes, store::t)
                                val alias = member.alias?.takeIf { it.isNotEmpty() }?.let { "@$it" } ?: member.displayTitle
                                val activeTool = if (member.status == "running") store.taskTools[member.id].orEmpty() else ""
                                val memberMeta = listOfNotNull(
                                    member.role?.takeIf { it.isNotEmpty() },
                                    member.harness?.takeIf { it.isNotEmpty() },
                                    member.model?.takeIf { it.isNotEmpty() },
                                    member.isolation?.takeIf { it.isNotEmpty() },
                                    member.effectiveWorktreeBranch?.takeIf { it.isNotEmpty() },
                                ).joinToString(" · ")

                                Column(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .clip(sectionShape)
                                        .background(sectionBg)
                                        .padding(12.dp),
                                    verticalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    Row(
                                        modifier = Modifier.fillMaxWidth(),
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                                    ) {
                                        BotAvatar(
                                            id = subBotAvatarSeed(member),
                                            size = 28.dp,
                                            color = parentBotColorHex(member.botId.ifEmpty { botId }, store.bots),
                                            busy = isSubBotRunning(member.status),
                                            subBot = true,
                                        )
                                        Text(
                                            text = alias,
                                            color = p.text,
                                            fontSize = PebbleFont.body,
                                            fontWeight = FontWeight.SemiBold,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                            modifier = Modifier.weight(1f),
                                        )
                                        TagPill(taskStatusText(member.status, store), mBg, mFg)
                                    }

                                    if (routing != null) {
                                        Row(
                                            modifier = Modifier.fillMaxWidth(),
                                            verticalAlignment = Alignment.CenterVertically,
                                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                                        ) {
                                            CompactRoutingBadge(routing)
                                            if (routing.summary != routing.badgeText) {
                                                Text(
                                                    text = routing.summary,
                                                    color = p.text2,
                                                    fontSize = PebbleFont.caption,
                                                    maxLines = 1,
                                                    overflow = TextOverflow.Ellipsis,
                                                    modifier = Modifier.weight(1f),
                                                )
                                            }
                                        }
                                    }

                                    if (memberMeta.isNotEmpty()) {
                                        Text(
                                            text = memberMeta,
                                            color = p.mute,
                                            fontFamily = MonoFont,
                                            fontSize = PebbleFont.caption,
                                            maxLines = 2,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                    }

                                    if (activeTool.isNotEmpty()) {
                                        Text(
                                            text = store.t("callingTool", mapOf("tool" to activeTool)),
                                            color = pal.accent,
                                            fontFamily = MonoFont,
                                            fontSize = PebbleFont.caption,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                    } else if (!member.error.isNullOrEmpty()) {
                                        Text(
                                            text = member.error,
                                            color = p.danger,
                                            fontSize = PebbleFont.secondary,
                                            maxLines = 2,
                                        )
                                    }

                                    FlowRow(
                                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                                        verticalArrangement = Arrangement.spacedBy(6.dp),
                                    ) {
                                        OutlinedButton(
                                            onClick = { onOpenTask(member) },
                                            contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                                        ) {
                                            Text(store.t("rippleInspectBtn"), color = p.text, fontSize = PebbleFont.caption)
                                        }

                                        val rawAlias = member.alias.orEmpty()
                                        if (rawAlias.isNotEmpty() && taskCanLand(member)) {
                                            Button(
                                                onClick = {
                                                    landMemberRemoveWorktree = true
                                                    landMemberTarget = member
                                                },
                                                enabled = !busyAction,
                                                colors = ButtonDefaults.buttonColors(containerColor = pal.accent, contentColor = pal.onAccent),
                                                contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                                            ) {
                                                Text(store.t("taskLandBtn"), fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold)
                                            }
                                        }
                                        if (rawAlias.isNotEmpty() && live) {
                                            if (member.status == "waiting" || member.status == "paused_quota") {
                                                OutlinedButton(
                                                    onClick = {
                                                        switchHarness = member.harness.orEmpty()
                                                        switchModel = member.model.orEmpty()
                                                        switchReason = ""
                                                        switchErr = ""
                                                        switchingMember = member
                                                    },
                                                    enabled = !busyAction,
                                                    contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                                                ) {
                                                    Text(store.t("rippleSwitchModelBtn"), color = p.text, fontSize = PebbleFont.caption)
                                                }
                                            }

                                            if (!member.isTerminal) {
                                                OutlinedButton(
                                                    onClick = {
                                                        confirm = ConfirmItem(
                                                            title = store.t("rippleRetireConfirmTitle", mapOf("alias" to alias)),
                                                            message = store.t("rippleRetireConfirmDesc"),
                                                            destructive = true,
                                                        ) {
                                                            retireMember(rawAlias, force = false)
                                                        }
                                                    },
                                                    enabled = !busyAction,
                                                    contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                                                ) {
                                                    Text(store.t("rippleRetireBtn"), color = p.danger, fontSize = PebbleFont.caption)
                                                }
                                            }
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }

            RippleSubTab.GRAPH -> {
                val clampedStep = graphStep.coerceIn(0, posts.size)
                val visiblePosts = if (clampedStep > 0) posts.take(clampedStep) else posts
                val activePost = if (clampedStep > 0 && clampedStep <= posts.size) posts[clampedStep - 1] else posts.lastOrNull()

                val nodes = remember(members, posts, store.langRevision) {
                    val raw = mutableListOf<Triple<String, String, BotTask?>>()
                    raw.add(Triple("coordinator", store.t("rippleAuthorCoordinator"), null))
                    if (posts.any { it.authorKind == "user" }) {
                        raw.add(Triple("user", store.t("rippleAuthorUser"), null))
                    }
                    members.forEach { m ->
                        val a = m.alias.orEmpty().trim()
                        if (a.isNotEmpty()) raw.add(Triple(a.lowercase(), "@$a", m))
                    }
                    val count = maxOf(1, raw.size)
                    raw.mapIndexed { idx, (id, label, task) ->
                        val angle = -PI / 2.0 + (2.0 * PI * idx) / count
                        RippleGraphNode(id = id, label = label, task = task, angle = angle)
                    }
                }

                Column(
                    modifier = Modifier
                        .weight(1f)
                        .fillMaxWidth()
                        .verticalScroll(graphScrollState)
                        .padding(horizontal = 16.dp, vertical = 8.dp),
                    verticalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    if (posts.isEmpty() && members.isEmpty()) {
                        Box(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(sectionShape)
                                .background(sectionBg)
                                .padding(14.dp),
                        ) {
                            Text(store.t("rippleGraphEmpty"), color = p.text2, fontSize = PebbleFont.secondary)
                        }
                    } else {
                        if (posts.isNotEmpty()) {
                            Column(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .clip(sectionShape)
                                    .background(sectionBg)
                                    .padding(12.dp),
                                verticalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    OutlinedButton(
                                        onClick = {
                                            graphPlaying = false
                                            graphStep = maxOf(1, (if (clampedStep > 0) clampedStep else posts.size) - 1)
                                        },
                                        contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                                    ) {
                                        Icon(painterResource(PebbleIcons.ArrowBackIosNew), contentDescription = store.t("rippleGraphBack"), tint = p.text, modifier = Modifier.size(14.dp))
                                    }
                                    Button(
                                        onClick = {
                                            if (!graphPlaying && graphStep >= posts.size) graphStep = 1
                                            graphPlaying = !graphPlaying
                                        },
                                        colors = ButtonDefaults.buttonColors(containerColor = pal.accent, contentColor = pal.onAccent),
                                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                                    ) {
                                        Icon(
                                            painter = painterResource(if (graphPlaying) PebbleIcons.Pause else PebbleIcons.PlayArrow),
                                            contentDescription = store.t(if (graphPlaying) "rippleGraphPause" else "rippleGraphPlay"),
                                            modifier = Modifier.size(16.dp),
                                        )
                                    }
                                    OutlinedButton(
                                        onClick = {
                                            graphPlaying = false
                                            graphStep = minOf(posts.size, clampedStep + 1)
                                        },
                                        contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                                    ) {
                                        Icon(painterResource(PebbleIcons.ChevronRight), contentDescription = store.t("rippleGraphForward"), tint = p.text, modifier = Modifier.size(16.dp))
                                    }
                                    Spacer(Modifier.weight(1f))
                                    Text(
                                        text = store.t("rippleGraphStep", mapOf("step" to clampedStep, "total" to posts.size)),
                                        color = p.mute,
                                        fontFamily = MonoFont,
                                        fontSize = PebbleFont.caption,
                                    )
                                }
                                if (posts.size > 1) {
                                    Slider(
                                        value = maxOf(1, clampedStep).toFloat(),
                                        onValueChange = { v ->
                                            graphPlaying = false
                                            graphStep = v.roundToInt().coerceIn(1, posts.size)
                                        },
                                        valueRange = 1f..posts.size.toFloat(),
                                        steps = maxOf(0, posts.size - 2),
                                        colors = SliderDefaults.colors(
                                            thumbColor = pal.accent,
                                            activeTrackColor = pal.accent,
                                        ),
                                    )
                                }
                            }
                        }

                        BoxWithConstraints(
                            modifier = Modifier
                                .fillMaxWidth()
                                .height(300.dp)
                                .clip(sectionShape)
                                .background(sectionBg),
                        ) {
                            val density = LocalDensity.current
                            val wPx = with(density) { maxWidth.toPx() }.coerceAtLeast(260f)
                            val hPx = with(density) { maxHeight.toPx() }.coerceAtLeast(260f)
                            val cx = wPx / 2f
                            val cy = hPx / 2f
                            val rx = (wPx * 0.34f).coerceAtLeast(60f)
                            val ry = (hPx * 0.34f).coerceAtLeast(60f)
                            val posById = nodes.associate { n ->
                                n.id to Offset(
                                    x = cx + (rx * cos(n.angle)).toFloat(),
                                    y = cy + (ry * sin(n.angle)).toFloat(),
                                )
                            }

                            Canvas(modifier = Modifier.fillMaxSize()) {
                                visiblePosts.forEachIndexed { idx, post ->
                                    val fromId = (post.authorAlias ?: post.authorKind).lowercase()
                                    val fromPt = posById[fromId] ?: return@forEachIndexed
                                    val targets = post.mentions.orEmpty().flatMap { m ->
                                        val lm = m.lowercase()
                                        if (lm == "all") nodes.map { it.id }.filter { it != fromId } else listOf(lm)
                                    }
                                    val isActiveEdge = activePost?.seq == post.seq
                                    val color = if (isActiveEdge) pal.accent else p.mute.copy(alpha = 0.35f)
                                    val strokeWidth = if (isActiveEdge) 4f else 2f
                                    val offset = ((idx % 3) - 1) * 18f
                                    targets.forEach { tid ->
                                        if (tid == fromId) return@forEach
                                        val toPt = posById[tid] ?: return@forEach
                                        val ctrl = Offset(
                                            x = (fromPt.x + toPt.x) / 2f + offset,
                                            y = (fromPt.y + toPt.y) / 2f - 24f + offset,
                                        )
                                        val c1 = Offset(
                                            x = fromPt.x + (2f / 3f) * (ctrl.x - fromPt.x),
                                            y = fromPt.y + (2f / 3f) * (ctrl.y - fromPt.y),
                                        )
                                        val c2 = Offset(
                                            x = toPt.x + (2f / 3f) * (ctrl.x - toPt.x),
                                            y = toPt.y + (2f / 3f) * (ctrl.y - toPt.y),
                                        )
                                        val path = Path().apply {
                                            moveTo(fromPt.x, fromPt.y)
                                            cubicTo(c1.x, c1.y, c2.x, c2.y, toPt.x, toPt.y)
                                        }
                                        drawPath(path = path, color = color, style = Stroke(width = strokeWidth))
                                    }
                                }
                            }

                            nodes.forEach { node ->
                                val pt = posById[node.id] ?: return@forEach
                                val isSender = (activePost?.authorAlias ?: activePost?.authorKind)?.lowercase() == node.id
                                val isTarget = activePost?.mentions.orEmpty().any {
                                    val lm = it.lowercase()
                                    lm == node.id || (lm == "all" && !isSender)
                                }
                                val nodeW = with(density) { 108.dp.toPx() }
                                val nodeH = with(density) { 34.dp.toPx() }
                                OutlinedButton(
                                    onClick = {
                                        if (node.task != null) {
                                            onOpenTask(node.task)
                                        } else {
                                            memberFilter = if (node.id == "coordinator") "coordinator" else ""
                                            tab = RippleSubTab.BOARD
                                        }
                                    },
                                    shape = CircleShape,
                                    colors = ButtonDefaults.outlinedButtonColors(
                                        containerColor = if (isSender) pal.accent else pageBg,
                                        contentColor = if (isSender) pal.onAccent else p.text,
                                    ),
                                    border = androidx.compose.foundation.BorderStroke(
                                        width = if (isSender || isTarget) 1.5.dp else 0.75.dp,
                                        color = if (isSender || isTarget) pal.accent else p.s2,
                                    ),
                                    contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                                    modifier = Modifier
                                        .widthIn(min = 64.dp, max = 128.dp)
                                        .offset {
                                            IntOffset(
                                                x = (pt.x - nodeW / 2f).roundToInt().coerceIn(8, (wPx - nodeW - 8).roundToInt().coerceAtLeast(8)),
                                                y = (pt.y - nodeH / 2f).roundToInt().coerceIn(8, (hPx - nodeH - 8).roundToInt().coerceAtLeast(8)),
                                            )
                                        },
                                ) {
                                    Text(
                                        text = node.label,
                                        fontSize = PebbleFont.caption,
                                        fontWeight = FontWeight.SemiBold,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                            }
                        }

                        if (activePost != null) {
                            RipplePostCard(
                                post = activePost,
                                author = authorLabel(activePost),
                                parentBotId = botId,
                                parentColorHex = parentBotColorHex(botId, store.bots),
                                isAuthorRunning = activePost.authorKind == "member" && members.any { m ->
                                    (m.id == activePost.authorId || (!activePost.authorAlias.isNullOrEmpty() && m.alias == activePost.authorAlias)) && isSubBotRunning(m.status)
                                },
                                accent = pal.accent,
                                accentSoft = pal.soft,
                                bg = sectionBg,
                                shape = sectionShape,
                            )
                        }
                    }
                }
            }
        }
    }

    ConfirmAlertDialog(item = confirm, onDismiss = { confirm = null })

    if (showCloseDialog) {
        AlertDialog(
            onDismissRequest = { showCloseDialog = false },
            containerColor = p.card,
            titleContentColor = p.text,
            textContentColor = p.text2,
            title = {
                Text(
                    text = store.t("rippleCloseConfirmTitle", mapOf("title" to (ripple?.displayTitle ?: rippleId))),
                    fontSize = PebbleFont.title,
                    fontWeight = FontWeight.Bold,
                )
            },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Text(store.t("rippleCloseConfirmDesc"), fontSize = PebbleFont.body)
                    DialogCheckboxRow(
                        checked = closeCleanupWorktrees,
                        label = store.t("rippleCloseCleanupWorktrees"),
                        onCheckedChange = { closeCleanupWorktrees = it },
                    )
                }
            },
            confirmButton = {
                TextButton(
                    onClick = {
                        val cleanup = closeCleanupWorktrees
                        showCloseDialog = false
                        if (!busyAction) {
                            busyAction = true
                            err = ""
                            notice = ""
                            landConflicts = emptyList()
                            landConflictBranch = null
                            scope.launch {
                                runCatching {
                                    store.updateRipple(
                                        rippleId = rippleId,
                                        status = "completed",
                                        cleanupWorktrees = cleanup,
                                    )
                                }
                                    .onSuccess {
                                        fallbackRipple = it
                                        refreshIncremental()
                                    }
                                    .onFailure { err = errText(it, store.t("opFailed")) }
                                busyAction = false
                            }
                        }
                    },
                    colors = ButtonDefaults.textButtonColors(contentColor = p.danger),
                ) {
                    Text(store.t("confirm"), fontWeight = FontWeight.SemiBold)
                }
            },
            dismissButton = {
                TextButton(onClick = { showCloseDialog = false }) {
                    Text(store.t("cancel"), color = p.text2)
                }
            },
        )
    }

    landMemberTarget?.let { target ->
        val rawAlias = target.alias.orEmpty()
        val targetLabel = if (rawAlias.isNotEmpty()) "@$rawAlias" else target.displayTitle
        AlertDialog(
            onDismissRequest = { landMemberTarget = null },
            containerColor = p.card,
            titleContentColor = p.text,
            textContentColor = p.text2,
            title = {
                Text(
                    text = store.t("taskLandConfirmTitle", mapOf("title" to targetLabel)),
                    fontSize = PebbleFont.title,
                    fontWeight = FontWeight.Bold,
                )
            },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Text(store.t("taskLandConfirmDesc"), fontSize = PebbleFont.body)
                    DialogCheckboxRow(
                        checked = landMemberRemoveWorktree,
                        label = store.t("taskLandRemoveWorktree"),
                        onCheckedChange = { landMemberRemoveWorktree = it },
                    )
                }
            },
            confirmButton = {
                TextButton(
                    onClick = {
                        val remove = landMemberRemoveWorktree
                        landMemberTarget = null
                        performLandMember(rawAlias, removeWorktree = remove)
                    },
                    colors = ButtonDefaults.textButtonColors(contentColor = pal.accent),
                ) {
                    Text(store.t("taskLandBtn"), fontWeight = FontWeight.SemiBold)
                }
            },
            dismissButton = {
                TextButton(onClick = { landMemberTarget = null }) {
                    Text(store.t("cancel"), color = p.text2)
                }
            },
        )
    }

    forceRetireTarget?.let { (rawAlias, unlandedFiles) ->
        AlertDialog(
            onDismissRequest = { forceRetireTarget = null },
            containerColor = p.card,
            titleContentColor = p.text,
            textContentColor = p.text2,
            title = {
                Text(
                    text = store.t("rippleRetireForceTitle", mapOf("alias" to "@$rawAlias")),
                    fontSize = PebbleFont.title,
                    fontWeight = FontWeight.Bold,
                )
            },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(store.t("rippleRetireForceDesc"), fontSize = PebbleFont.body)
                    if (unlandedFiles.isNotEmpty()) {
                        SelectionContainer {
                            Column(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .heightIn(max = 140.dp)
                                    .clip(RoundedCornerShape(10.dp))
                                    .background(p.s1)
                                    .verticalScroll(rememberScrollState())
                                    .padding(8.dp),
                                verticalArrangement = Arrangement.spacedBy(2.dp),
                            ) {
                                unlandedFiles.forEach { filePath ->
                                    Text(
                                        text = filePath,
                                        color = p.text,
                                        fontFamily = MonoFont,
                                        fontSize = PebbleFont.caption,
                                    )
                                }
                            }
                        }
                    }
                }
            },
            confirmButton = {
                TextButton(
                    onClick = {
                        forceRetireTarget = null
                        retireMember(rawAlias, force = true)
                    },
                    colors = ButtonDefaults.textButtonColors(contentColor = p.danger),
                ) {
                    Text(store.t("confirm"), fontWeight = FontWeight.SemiBold)
                }
            },
            dismissButton = {
                TextButton(onClick = { forceRetireTarget = null }) {
                    Text(store.t("cancel"), color = p.text2)
                }
            },
        )
    }

    if (showAddMember) {
        ModalBottomSheet(
            onDismissRequest = { if (!addingMember) showAddMember = false },
            sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
            containerColor = p.card,
        ) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .imePadding()
                    .verticalScroll(rememberScrollState())
                    .padding(horizontal = 20.dp)
                    .padding(bottom = 24.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                Text(
                    text = store.t("rippleAddMemberTitle"),
                    color = p.text,
                    fontSize = PebbleFont.title,
                    fontWeight = FontWeight.Bold,
                )
                if (addErr.isNotEmpty()) {
                    StatusTextBanner(text = addErr, error = true)
                }
                OutlinedTextField(
                    value = addAlias,
                    onValueChange = { addAlias = it },
                    label = { Text(store.t("rippleMemberAliasLabel"), fontSize = PebbleFont.caption) },
                    placeholder = { Text(store.t("rippleMemberAliasPh"), fontSize = PebbleFont.secondary) },
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth(),
                )
                Text(store.t("rippleMemberRoleLabel"), color = p.mute, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold)
                val roles = listOf(
                    "worker" to store.t("rippleRoleWorker"),
                    "verifier" to store.t("rippleRoleVerifier"),
                    "reviewer" to store.t("rippleRoleReviewer"),
                )
                SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                    roles.forEachIndexed { idx, (k, label) ->
                        SegmentedButton(
                            selected = addRole == k,
                            onClick = { addRole = k },
                            shape = SegmentedButtonDefaults.itemShape(index = idx, count = roles.size),
                        ) { Text(label, fontSize = PebbleFont.caption, maxLines = 1, overflow = TextOverflow.Ellipsis) }
                    }
                }
                Text(store.t("rippleMemberIsolationLabel"), color = p.mute, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold)
                val isos = listOf(
                    "worktree" to store.t("rippleIsolationWorktree"),
                    "current" to store.t("rippleIsolationShared"),
                )
                SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                    isos.forEachIndexed { idx, (k, label) ->
                        SegmentedButton(
                            selected = addIsolation == k,
                            onClick = { addIsolation = k },
                            shape = SegmentedButtonDefaults.itemShape(index = idx, count = isos.size),
                        ) { Text(label, fontSize = PebbleFont.caption, maxLines = 1, overflow = TextOverflow.Ellipsis) }
                    }
                }
                if (members.isNotEmpty()) {
                    Text(store.t("rippleMemberForkLabel"), color = p.mute, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold)
                    LazyRow(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        item(key = "fork_none") {
                            FilterChip(
                                selected = addForkFrom.isEmpty(),
                                onClick = { addForkFrom = "" },
                                label = { Text(store.t("rippleMemberForkNone"), fontSize = PebbleFont.caption) },
                            )
                        }
                        items(members.mapNotNull { it.alias?.takeIf { a -> a.isNotEmpty() } }, key = { "fork_$it" }) { a ->
                            FilterChip(
                                selected = addForkFrom == a,
                                onClick = { addForkFrom = a },
                                label = { Text("@$a", fontSize = PebbleFont.caption) },
                            )
                        }
                    }
                }
                val rippleHarnesses = installedHarnessList(store)
                val effectiveAddHarness = addHarness.trim().ifEmpty {
                    bot?.harness?.trim().orEmpty().ifEmpty { store.settings?.defaultHarness.orEmpty().trim() }
                }
                var addHarnessMenuOpen by remember { mutableStateOf(false) }
                Box(modifier = Modifier.fillMaxWidth()) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(androidx.compose.foundation.shape.RoundedCornerShape(10.dp))
                            .clickable { addHarnessMenuOpen = true }
                            .padding(horizontal = 4.dp, vertical = 8.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Text(store.t("taskHarnessLabel"), color = p.text2, fontSize = PebbleFont.secondary, modifier = Modifier.weight(1f))
                        Text(
                            text = if (addHarness.isEmpty()) store.t("taskFollowBot") else harnessLabelForSelection(addHarness, store),
                            color = p.text,
                            fontSize = PebbleFont.secondary,
                            fontWeight = FontWeight.Medium,
                        )
                        Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute)
                    }
                    DropdownMenu(
                        expanded = addHarnessMenuOpen,
                        onDismissRequest = { addHarnessMenuOpen = false },
                        containerColor = p.card,
                    ) {
                        DropdownMenuItem(
                            text = { Text(store.t("taskFollowBot"), color = p.text, fontSize = PebbleFont.body) },
                            onClick = {
                                if (addHarness.isNotEmpty()) {
                                    addHarness = ""
                                    addModel = ""
                                }
                                addHarnessMenuOpen = false
                            },
                        )
                        rippleHarnesses.forEach { h ->
                            DropdownMenuItem(
                                text = { Text(h.title, color = p.text, fontSize = PebbleFont.body) },
                                onClick = {
                                    if (h.id != addHarness) {
                                        addHarness = h.id
                                        addModel = ""
                                    }
                                    addHarnessMenuOpen = false
                                },
                            )
                        }
                    }
                }
                if (effectiveAddHarness.isEmpty()) {
                    val defH = store.settings?.defaultHarness.orEmpty().ifEmpty { rippleHarnesses.firstOrNull()?.id.orEmpty() }
                    GlobalModelInputWithMenu(
                        value = addModel,
                        placeholder = store.t("taskModelPh"),
                        harnesses = orderedGlobalHarnesses(rippleHarnesses, defH, store.models),
                        defaultHarness = defH,
                        modelsByHarness = store.models,
                        onValueChange = { addModel = it },
                        store = store,
                        label = store.t("taskModelLabel"),
                        accentColor = pal.accent,
                    )
                } else {
                    ModelInputWithMenu(
                        value = addModel,
                        placeholder = store.t("taskModelPh"),
                        harness = effectiveAddHarness,
                        onValueChange = { addModel = it },
                        store = store,
                        label = store.t("taskModelLabel"),
                        accentColor = pal.accent,
                    )
                }
                OutlinedTextField(
                    value = addBrief,
                    onValueChange = { addBrief = it },
                    label = { Text(store.t("rippleMemberBriefLabel"), fontSize = PebbleFont.caption) },
                    placeholder = { Text(store.t("rippleMemberBriefPh"), fontSize = PebbleFont.secondary) },
                    minLines = 3,
                    maxLines = 6,
                    modifier = Modifier.fillMaxWidth(),
                )
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End),
                ) {
                    TextButton(onClick = { showAddMember = false }, enabled = !addingMember) {
                        Text(store.t("cancel"), color = p.text2)
                    }
                    Button(
                        onClick = {
                            val alias = addAlias.trim()
                            val brief = addBrief.trim()
                            if (alias.isEmpty() || brief.isEmpty() || addingMember) return@Button
                            addingMember = true
                            addErr = ""
                            val body = mutableMapOf<String, Any?>(
                                "alias" to alias,
                                "role" to addRole,
                                "isolation" to addIsolation,
                                "brief" to brief,
                            )
                            addHarness.trim().takeIf { it.isNotEmpty() }?.let { body["harness"] = it }
                            addModel.trim().takeIf { it.isNotEmpty() }?.let { body["model"] = it }
                            addForkFrom.trim().takeIf { it.isNotEmpty() }?.let { body["forkFrom"] = it }
                            scope.launch {
                                runCatching { store.addRippleMembers(rippleId, body) }
                                    .onSuccess {
                                        addAlias = ""
                                        addBrief = ""
                                        addForkFrom = ""
                                        showAddMember = false
                                        refreshIncremental()
                                    }
                                    .onFailure { addErr = errText(it, store.t("opFailed")) }
                                addingMember = false
                            }
                        },
                        enabled = !addingMember && addAlias.trim().isNotEmpty() && addBrief.trim().isNotEmpty(),
                        colors = ButtonDefaults.buttonColors(containerColor = pal.accent, contentColor = pal.onAccent),
                    ) {
                        LoadingContent(loading = addingMember, color = pal.onAccent) {
                            Text(store.t("rippleMemberAddSubmit"), fontWeight = FontWeight.SemiBold)
                        }
                    }
                }
            }
        }
    }

    val swMember = switchingMember
    if (swMember != null) {
        val rawAlias = swMember.alias.orEmpty()
        AlertDialog(
            onDismissRequest = { if (!switchingBusy) switchingMember = null },
            containerColor = p.card,
            title = {
                Text(
                    store.t("rippleSwitchModelTitle", mapOf("alias" to "@$rawAlias")),
                    color = p.text,
                    fontSize = PebbleFont.title,
                    fontWeight = FontWeight.Bold,
                )
            },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    if (switchErr.isNotEmpty()) {
                        StatusTextBanner(text = switchErr, error = true)
                    }
                    val rippleHarnesses = installedHarnessList(store)
                    val effectiveSwitchHarness = switchHarness.trim().ifEmpty {
                        swMember.harness?.trim().orEmpty()
                            .ifEmpty { bot?.harness?.trim().orEmpty() }
                            .ifEmpty { store.settings?.defaultHarness.orEmpty().trim() }
                    }
                    var switchHarnessMenuOpen by remember { mutableStateOf(false) }
                    Box(modifier = Modifier.fillMaxWidth()) {
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(androidx.compose.foundation.shape.RoundedCornerShape(10.dp))
                                .clickable { switchHarnessMenuOpen = true }
                                .padding(horizontal = 4.dp, vertical = 8.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Text(store.t("taskHarnessLabel"), color = p.text2, fontSize = PebbleFont.secondary, modifier = Modifier.weight(1f))
                            Text(
                                text = if (switchHarness.isEmpty()) store.t("taskFollowBot") else harnessLabelForSelection(switchHarness, store),
                                color = p.text,
                                fontSize = PebbleFont.secondary,
                                fontWeight = FontWeight.Medium,
                            )
                            Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute)
                        }
                        DropdownMenu(
                            expanded = switchHarnessMenuOpen,
                            onDismissRequest = { switchHarnessMenuOpen = false },
                            containerColor = p.card,
                        ) {
                            DropdownMenuItem(
                                text = { Text(store.t("taskFollowBot"), color = p.text, fontSize = PebbleFont.body) },
                                onClick = {
                                    if (switchHarness.isNotEmpty()) {
                                        switchHarness = ""
                                        switchModel = ""
                                    }
                                    switchHarnessMenuOpen = false
                                },
                            )
                            rippleHarnesses.forEach { h ->
                                DropdownMenuItem(
                                    text = { Text(h.title, color = p.text, fontSize = PebbleFont.body) },
                                    onClick = {
                                        if (h.id != switchHarness) {
                                            switchHarness = h.id
                                            switchModel = ""
                                        }
                                        switchHarnessMenuOpen = false
                                    },
                                )
                            }
                        }
                    }
                    if (effectiveSwitchHarness.isEmpty()) {
                        val defH = store.settings?.defaultHarness.orEmpty().ifEmpty { rippleHarnesses.firstOrNull()?.id.orEmpty() }
                        GlobalModelInputWithMenu(
                            value = switchModel,
                            placeholder = store.t("taskModelPh"),
                            harnesses = orderedGlobalHarnesses(rippleHarnesses, defH, store.models),
                            defaultHarness = defH,
                            modelsByHarness = store.models,
                            onValueChange = { switchModel = it },
                            store = store,
                            label = store.t("taskModelLabel"),
                            allowDefault = false,
                            accentColor = pal.accent,
                        )
                    } else {
                        ModelInputWithMenu(
                            value = switchModel,
                            placeholder = store.t("taskModelPh"),
                            harness = effectiveSwitchHarness,
                            onValueChange = { switchModel = it },
                            store = store,
                            label = store.t("taskModelLabel"),
                            allowDefault = false,
                            accentColor = pal.accent,
                        )
                    }
                    OutlinedTextField(
                        value = switchReason,
                        onValueChange = { switchReason = it },
                        label = { Text(store.t("rippleSwitchReasonLabel"), fontSize = PebbleFont.caption) },
                        placeholder = { Text(store.t("rippleSwitchReasonPh"), fontSize = PebbleFont.secondary) },
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth(),
                    )
                }
            },
            confirmButton = {
                Button(
                    onClick = {
                        if (switchingBusy || rawAlias.isEmpty()) return@Button
                        switchingBusy = true
                        switchErr = ""
                        scope.launch {
                            runCatching {
                                store.switchRippleMemberModel(
                                    rippleId = rippleId,
                                    alias = rawAlias,
                                    harness = switchHarness,
                                    model = switchModel,
                                    reason = switchReason,
                                )
                            }.onSuccess {
                                switchingMember = null
                                refreshIncremental()
                            }.onFailure {
                                switchErr = errText(it, store.t("opFailed"))
                            }
                            switchingBusy = false
                        }
                    },
                    enabled = !switchingBusy && (switchHarness.trim().isNotEmpty() || switchModel.trim().isNotEmpty()),
                    colors = ButtonDefaults.buttonColors(containerColor = pal.accent, contentColor = pal.onAccent),
                ) {
                    LoadingContent(loading = switchingBusy, color = pal.onAccent) {
                        Text(store.t("confirm"), fontWeight = FontWeight.SemiBold)
                    }
                }
            },
            dismissButton = {
                TextButton(onClick = { switchingMember = null }, enabled = !switchingBusy) {
                    Text(store.t("cancel"), color = p.text2)
                }
            },
        )
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun RipplePostCard(
    post: RipplePost,
    author: String,
    parentBotId: String,
    parentColorHex: String,
    isAuthorRunning: Boolean,
    accent: Color,
    accentSoft: Color,
    bg: Color,
    shape: RoundedCornerShape,
) {
    val p = LocalPalette.current
    val isSystem = post.authorKind == "system"
    val isAccentAuthor = post.authorKind == "coordinator" || post.authorKind == "user"
    val timeStr = formatShortTime(post.createdAt)
    val stamp = if (timeStr.isEmpty()) "#${post.seq}" else "#${post.seq} · $timeStr"

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .clip(shape)
            .background(bg)
            .then(if (isSystem) Modifier.border(0.5.dp, p.s2, shape) else Modifier)
            .padding(12.dp),
        verticalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        FlowRow(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(6.dp),
            verticalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            if (post.authorKind == "coordinator" || post.authorKind == "member") {
                val isMember = post.authorKind == "member"
                val avSeed = if (isMember) {
                    val key = post.authorAlias?.takeIf { it.isNotEmpty() } ?: post.authorId ?: "${post.seq}"
                    if (parentBotId.isEmpty()) key else "$parentBotId:$key"
                } else {
                    parentBotId.ifEmpty { post.authorId ?: "coordinator" }
                }
                BotAvatar(
                    id = avSeed,
                    size = 16.dp,
                    color = parentColorHex,
                    busy = isAuthorRunning,
                    subBot = isMember,
                )
            }
            Text(
                text = author,
                color = if (isAccentAuthor) accent else if (isSystem) p.mute else p.text,
                fontSize = PebbleFont.secondary,
                fontWeight = FontWeight.SemiBold,
            )
            post.mentions.orEmpty().forEach { m ->
                Surface(color = accentSoft, shape = CircleShape) {
                    Text(
                        text = "@$m",
                        color = accent,
                        fontFamily = MonoFont,
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.Medium,
                        modifier = Modifier.padding(horizontal = 6.dp, vertical = 1.dp),
                    )
                }
            }
            Text(
                text = stamp,
                color = p.mute,
                fontFamily = MonoFont,
                fontSize = PebbleFont.caption,
            )
        }
        MarkdownText(text = post.body)
    }
}
