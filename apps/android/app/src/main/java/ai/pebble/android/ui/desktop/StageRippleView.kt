package ai.pebble.android.ui.desktop

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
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
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Checkbox
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilledIconButton
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.IconButtonDefaults
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.BotTask
import ai.pebble.android.data.HubException
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.Ripple
import ai.pebble.android.data.RipplePost
import ai.pebble.android.data.chatDraftSyncToken
import ai.pebble.android.data.errText
import ai.pebble.android.data.formatShortTime
import ai.pebble.android.data.getChatDraft
import ai.pebble.android.data.rippleDraftKey
import ai.pebble.android.data.setChatDraft
import ai.pebble.android.ui.chat.isSubBotBlocked
import ai.pebble.android.ui.chat.isSubBotRunning
import ai.pebble.android.ui.chat.parentBotColorHex
import ai.pebble.android.ui.chat.rippleStatusText
import ai.pebble.android.ui.chat.subBotAvatarSeed
import ai.pebble.android.ui.chat.taskStatusText
import ai.pebble.android.ui.settings.GlobalModelInputWithMenu
import ai.pebble.android.ui.settings.ModelInputWithMenu
import ai.pebble.android.ui.settings.harnessLabelForSelection
import ai.pebble.android.ui.settings.installedHarnessList
import ai.pebble.android.ui.settings.orderedGlobalHarnesses
import ai.pebble.android.ui.theme.BotAvatar
import ai.pebble.android.ui.theme.LoadingContent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.StatusTextBanner
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import java.util.Locale

private fun isReviewerRole(role: String?): Boolean {
    val r = role.orEmpty().trim().lowercase(Locale.ROOT)
    return r == "reviewer" || r == "verifier"
}

private fun canLandMember(m: BotTask): Boolean =
    m.isolation == "worktree" &&
        !m.worktreePath.isNullOrBlank() &&
        (m.status == "completed" || m.status == "waiting" || m.status == "paused_quota")

private val rippleCodeFenceRegex = Regex("```[\\s\\S]*?```")
private val rippleMdCharsRegex = Regex("[#>*_`]")
private val rippleWhitespaceRegex = Regex("\\s+")

private fun firstReadableLine(raw: String?, maxLen: Int = 110): String {
    val cleaned = raw.orEmpty()
        .replace(rippleCodeFenceRegex, " ")
        .replace(rippleMdCharsRegex, " ")
        .replace(rippleWhitespaceRegex, " ")
        .trim()
    if (cleaned.isEmpty()) return ""
    return if (cleaned.length <= maxLen) cleaned else cleaned.take(maxLen - 1) + "…"
}

private fun memberDisplayName(m: BotTask): String {
    val alias = m.alias.orEmpty().trim()
    val title = m.title.orEmpty().trim()
    if (title.isNotEmpty() && title != "@$alias" && title != alias) return title
    if (alias.isNotEmpty()) return alias
    return m.displayTitle
}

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

    var fallbackRipple by remember(botId, rippleId) { mutableStateOf<Ripple?>(null) }
    val draftKey = rippleDraftKey(rippleId)
    var postDraft by remember(draftKey) { mutableStateOf(store.getChatDraft(draftKey)) }
    val draftSyncToken = store.chatDraftSyncToken(draftKey)
    LaunchedEffect(draftKey, draftSyncToken) {
        val stored = store.getChatDraft(draftKey)
        if (postDraft != stored) {
            postDraft = stored
        }
    }
    var posting by remember(botId, rippleId) { mutableStateOf(false) }
    var busyAction by remember(botId, rippleId) { mutableStateOf(false) }
    var err by remember(botId, rippleId) { mutableStateOf("") }
    var notice by remember(botId, rippleId) { mutableStateOf("") }
    var landConflicts by remember(botId, rippleId) { mutableStateOf<List<String>>(emptyList()) }
    var landConflictBranch by remember(botId, rippleId) { mutableStateOf<String?>(null) }

    var timelineOpen by remember(botId, rippleId) { mutableStateOf(false) }
    var moreMenuOpen by remember(botId, rippleId) { mutableStateOf(false) }
    var showDetailsDialog by remember(botId, rippleId) { mutableStateOf(false) }
    var showCloseDialog by remember(botId, rippleId) { mutableStateOf(false) }
    var closeCleanupWorktrees by remember(botId, rippleId) { mutableStateOf(true) }
    var landMemberTarget by remember(botId, rippleId) { mutableStateOf<BotTask?>(null) }
    var landMemberRemoveWorktree by remember(botId, rippleId) { mutableStateOf(true) }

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

    val ripple = store.ripples[botId]?.firstOrNull { it.id == rippleId } ?: fallbackRipple
    val members = remember(store.tasks[botId], ripple?.members, rippleId) {
        val fromTasks = store.tasks[botId].orEmpty().filter { it.rippleId == rippleId }
        val base = if (fromTasks.isNotEmpty()) fromTasks else ripple?.members.orEmpty()
        base.sortedBy { it.createdAt.orEmpty() }
    }
    val posts = store.ripplePosts[rippleId].orEmpty()
    val live = ripple?.isActive == true

    val workers = remember(members) { members.filter { !isReviewerRole(it.role) } }
    val reviews = remember(members) { members.filter { isReviewerRole(it.role) } }
    val blockedMembers = remember(members) { members.filter { isSubBotBlocked(it.status) } }
    val landableMembers = remember(members) { members.filter { canLandMember(it) } }
    val completedWorkersCount = remember(workers) { workers.count { it.status == "completed" } }
    val runningReviewsCount = remember(reviews) { reviews.count { isSubBotRunning(it.status) } }
    val runningAnyCount = remember(members) { members.count { isSubBotRunning(it.status) } }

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
    }

    val eventSeq = store.rippleEventSeq[rippleId] ?: 0
    LaunchedEffect(eventSeq) {
        if (eventSeq > 0) refreshIncremental()
    }

    val sectionBg = if (inWideStage) p.s1 else p.card
    val pageBg = if (inWideStage) p.card else p.page
    val sectionShape = RoundedCornerShape(16.dp)

    fun authorLabel(post: RipplePost): String = when (post.authorKind) {
        "coordinator" -> store.t("rippleAuthorCoordinator")
        "user" -> store.t("rippleAuthorUser")
        "system" -> store.t("rippleAuthorSystem")
        else -> post.authorAlias.orEmpty().trim().ifEmpty { post.authorKind }
    }

    fun memberSummaryLine(m: BotTask): String {
        if (m.status == "failed" && !m.error.isNullOrBlank()) {
            return firstReadableLine(m.error)
        }
        val activeTool = store.taskTools[m.id].orEmpty().trim()
        if (isSubBotRunning(m.status)) {
            if (activeTool.isNotEmpty()) {
                return store.t("callingTool", mapOf("tool" to activeTool))
            }
            if (!m.liveText.isNullOrBlank()) {
                return firstReadableLine(m.liveText)
            }
        }
        if (!m.output.isNullOrBlank()) {
            return firstReadableLine(m.output)
        }
        val prompt = firstReadableLine(m.prompt)
        if (prompt.isNotEmpty() && !prompt.startsWith("[Ripple Member Session]")) {
            return prompt
        }
        return store.t("rippleNoSummary")
    }

    fun sendBoardPost() {
        val text = postDraft.trim()
        if (text.isEmpty() || posting) return
        postDraft = ""
        store.setChatDraft(draftKey, "")
        posting = true
        err = ""
        notice = ""
        landConflicts = emptyList()
        landConflictBranch = null
        scope.launch {
            runCatching { store.postRippleBoard(rippleId, text) }
                .onSuccess {
                    timelineOpen = true
                    refreshIncremental()
                }
                .onFailure {
                    postDraft = text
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

    fun performLandAll() {
        if (busyAction || landableMembers.isEmpty()) return
        busyAction = true
        err = ""
        notice = ""
        landConflicts = emptyList()
        landConflictBranch = null
        scope.launch {
            var mergedCount = 0
            try {
                for (m in landableMembers) {
                    val alias = m.alias.orEmpty().trim()
                    if (alias.isEmpty()) continue
                    try {
                        store.landRippleMember(rippleId, alias, removeWorktree = true)
                        mergedCount += 1
                    } catch (ex: CancellationException) {
                        throw ex
                    } catch (ex: Throwable) {
                        val hubEx = ex as? HubException
                        landConflicts = hubEx?.conflicts.orEmpty()
                        landConflictBranch = hubEx?.branch
                        err = errText(ex, store.t("taskLandFailed"))
                        break
                    }
                }
                if (mergedCount > 0) {
                    notice = store.t("rippleMergeDoneAll", mapOf("n" to mergedCount))
                }
                refreshIncremental()
            } finally {
                busyAction = false
            }
        }
    }

    val status = ripple?.status ?: "active"
    val headerStatus: Pair<String, Color> = when {
        !live -> rippleStatusText(status, store) to if (status == "completed") p.sageInk else p.mute
        blockedMembers.isNotEmpty() ->
            store.t("rippleBlockedCount", mapOf("n" to blockedMembers.size)) to p.busyInk
        workers.isNotEmpty() || runningReviewsCount > 0 -> {
            val parts = buildList {
                if (workers.isNotEmpty()) {
                    add(
                        store.t(
                            "rippleProgressSummary",
                            mapOf("done" to completedWorkersCount, "total" to workers.size),
                        ),
                    )
                }
                if (runningReviewsCount > 0) {
                    add(store.t("rippleReviewingCount", mapOf("n" to runningReviewsCount)))
                }
            }
            parts.joinToString(" · ") to if (runningAnyCount > 0) p.sageInk else p.mute
        }
        else -> rippleStatusText(status, store) to if (status == "paused") p.busyInk else p.sageInk
    }

    Column(
        modifier = modifier
            .fillMaxSize()
            .background(pageBg),
    ) {
        LazyColumn(
            modifier = Modifier
                .weight(1f)
                .fillMaxWidth(),
            contentPadding = PaddingValues(horizontal = 16.dp, vertical = 14.dp),
            verticalArrangement = Arrangement.spacedBy(14.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            item(key = "header") {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .widthIn(max = 760.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Text(
                            text = ripple?.displayTitle ?: rippleId,
                            color = p.text,
                            fontSize = PebbleFont.title,
                            fontWeight = FontWeight.Bold,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f),
                        )

                        if (live) {
                            TextButton(
                                onClick = {
                                    closeCleanupWorktrees = true
                                    showCloseDialog = true
                                },
                                enabled = !busyAction,
                            ) {
                                Text(
                                    text = store.t("rippleCloseBtn"),
                                    color = p.danger,
                                    fontSize = PebbleFont.secondary,
                                    fontWeight = FontWeight.SemiBold,
                                )
                            }
                        }

                        Box {
                            IconButton(
                                onClick = { moreMenuOpen = true },
                                enabled = !busyAction,
                            ) {
                                Icon(
                                    painter = painterResource(PebbleIcons.MoreVert),
                                    contentDescription = store.t("rippleMoreActions"),
                                    tint = p.text2,
                                )
                            }
                            DropdownMenu(
                                expanded = moreMenuOpen,
                                onDismissRequest = { moreMenuOpen = false },
                                containerColor = p.card,
                            ) {
                                DropdownMenuItem(
                                    text = {
                                        Text(
                                            store.t("rippleDetailsTitle"),
                                            color = p.text,
                                            fontSize = PebbleFont.body,
                                        )
                                    },
                                    onClick = {
                                        moreMenuOpen = false
                                        showDetailsDialog = true
                                    },
                                )
                                if (live) {
                                    DropdownMenuItem(
                                        text = {
                                            Text(
                                                if (status == "paused") store.t("rippleResumeBtn") else store.t("ripplePauseBtn"),
                                                color = p.text,
                                                fontSize = PebbleFont.body,
                                            )
                                        },
                                        onClick = {
                                            moreMenuOpen = false
                                            if (busyAction) return@DropdownMenuItem
                                            busyAction = true
                                            err = ""
                                            notice = ""
                                            val nextStatus = if (status == "paused") "active" else "paused"
                                            scope.launch {
                                                runCatching { store.updateRipple(rippleId, status = nextStatus) }
                                                    .onSuccess { fallbackRipple = it }
                                                    .onFailure { err = errText(it, store.t("opFailed")) }
                                                busyAction = false
                                            }
                                        },
                                    )
                                    DropdownMenuItem(
                                        text = {
                                            Text(
                                                store.t("rippleAddMemberBtn"),
                                                color = p.text,
                                                fontSize = PebbleFont.body,
                                            )
                                        },
                                        onClick = {
                                            moreMenuOpen = false
                                            addErr = ""
                                            showAddMember = true
                                        },
                                    )
                                }
                            }
                        }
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

                    FlowRow(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                        verticalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            Box(
                                modifier = Modifier
                                    .size(6.dp)
                                    .clip(CircleShape)
                                    .background(headerStatus.second),
                            )
                            Text(
                                text = headerStatus.first,
                                color = headerStatus.second,
                                fontSize = PebbleFont.caption,
                                fontWeight = FontWeight.SemiBold,
                            )
                        }
                        if (members.isNotEmpty()) {
                            Text(
                                text = store.t("rippleSubTasksCount", mapOf("n" to members.size)),
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                            )
                        }
                        if (landableMembers.size > 1) {
                            Button(
                                onClick = { performLandAll() },
                                enabled = !busyAction,
                                colors = ButtonDefaults.buttonColors(
                                    containerColor = p.accent,
                                    contentColor = p.onAccent,
                                ),
                            ) {
                                Text(
                                    text = store.t("rippleLandAllAction", mapOf("n" to landableMembers.size)),
                                    fontSize = PebbleFont.caption,
                                    fontWeight = FontWeight.SemiBold,
                                )
                            }
                        }
                    }
                }
            }

            if (landConflicts.isNotEmpty()) {
                item(key = "conflict") {
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .widthIn(max = 760.dp)
                            .clip(RoundedCornerShape(12.dp))
                            .background(p.pink)
                            .padding(12.dp),
                        verticalArrangement = Arrangement.spacedBy(4.dp),
                    ) {
                        Text(
                            text = store.t("taskLandConflictTitle", mapOf("n" to landConflicts.size)),
                            color = p.pinkInk,
                            fontSize = PebbleFont.secondary,
                            fontWeight = FontWeight.SemiBold,
                        )
                        landConflictBranch?.takeIf { it.isNotBlank() }?.let { br ->
                            Text(
                                text = "${store.t("taskWorktreeBranch")}: $br",
                                color = p.text2,
                                fontFamily = MonoFont,
                                fontSize = PebbleFont.caption,
                            )
                        }
                        if (err.isNotEmpty()) {
                            Text(text = err, color = p.text2, fontSize = PebbleFont.caption)
                        }
                        SelectionContainer {
                            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                landConflicts.forEach { file ->
                                    Text(
                                        text = file,
                                        color = p.text,
                                        fontFamily = MonoFont,
                                        fontSize = PebbleFont.caption,
                                    )
                                }
                            }
                        }
                    }
                }
            } else if (err.isNotEmpty()) {
                item(key = "err") {
                    Box(modifier = Modifier.fillMaxWidth().widthIn(max = 760.dp)) {
                        StatusTextBanner(text = err, error = true)
                    }
                }
            } else if (notice.isNotEmpty()) {
                item(key = "notice") {
                    Box(modifier = Modifier.fillMaxWidth().widthIn(max = 760.dp)) {
                        StatusTextBanner(text = notice, error = false)
                    }
                }
            }

            if (blockedMembers.isNotEmpty()) {
                item(key = "attention") {
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .widthIn(max = 760.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        Text(
                            text = store.t("rippleAttentionTitle"),
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                            fontWeight = FontWeight.SemiBold,
                            modifier = Modifier.padding(horizontal = 4.dp),
                        )
                        blockedMembers.forEach { member ->
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .clip(sectionShape)
                                    .background(sectionBg)
                                    .clickable { onOpenTask(member) }
                                    .padding(horizontal = 14.dp, vertical = 12.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(10.dp),
                            ) {
                                Box(
                                    modifier = Modifier
                                        .size(7.dp)
                                        .clip(CircleShape)
                                        .background(p.busy),
                                )
                                Column(
                                    modifier = Modifier.weight(1f),
                                    verticalArrangement = Arrangement.spacedBy(2.dp),
                                ) {
                                    Text(
                                        text = "${memberDisplayName(member)} · ${taskStatusText(member.status, store)}",
                                        color = p.text,
                                        fontSize = PebbleFont.secondary,
                                        fontWeight = FontWeight.SemiBold,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                    Text(
                                        text = memberSummaryLine(member),
                                        color = p.text2,
                                        fontSize = PebbleFont.caption,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                                Text(
                                    text = store.t("rippleAttentionAction"),
                                    color = p.busyInk,
                                    fontSize = PebbleFont.caption,
                                    fontWeight = FontWeight.SemiBold,
                                )
                            }
                        }
                    }
                }
            }

            if (members.isEmpty()) {
                item(key = "empty") {
                    Box(
                        modifier = Modifier
                            .fillMaxWidth()
                            .widthIn(max = 760.dp)
                            .clip(sectionShape)
                            .background(sectionBg)
                            .padding(vertical = 24.dp, horizontal = 16.dp),
                        contentAlignment = Alignment.Center,
                    ) {
                        Text(
                            text = store.t("rippleMembersEmpty"),
                            color = p.mute,
                            fontSize = PebbleFont.secondary,
                        )
                    }
                }
            } else {
                if (workers.isNotEmpty()) {
                    item(key = "workers_group") {
                        RippleTaskGroupCard(
                            title = store.t("rippleSectionWorkers"),
                            items = workers,
                            store = store,
                            botId = botId,
                            accent = pal.accent,
                            sectionBg = sectionBg,
                            sectionShape = sectionShape,
                            busyAction = busyAction,
                            summaryOf = ::memberSummaryLine,
                            onOpenTask = onOpenTask,
                            onRequestLand = { m ->
                                landMemberRemoveWorktree = true
                                landMemberTarget = m
                            },
                        )
                    }
                }
                if (reviews.isNotEmpty()) {
                    item(key = "reviews_group") {
                        RippleTaskGroupCard(
                            title = store.t("rippleSectionReviews"),
                            items = reviews,
                            store = store,
                            botId = botId,
                            accent = pal.accent,
                            sectionBg = sectionBg,
                            sectionShape = sectionShape,
                            busyAction = busyAction,
                            summaryOf = ::memberSummaryLine,
                            onOpenTask = onOpenTask,
                            onRequestLand = { m ->
                                landMemberRemoveWorktree = true
                                landMemberTarget = m
                            },
                        )
                    }
                }
            }

            item(key = "timeline") {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .widthIn(max = 760.dp),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .heightIn(min = 48.dp)
                            .clip(RoundedCornerShape(10.dp))
                            .clickable { timelineOpen = !timelineOpen }
                            .padding(horizontal = 4.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Text(
                            text = store.t("rippleTimelineTitle", mapOf("n" to posts.size)),
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                            fontWeight = FontWeight.SemiBold,
                            modifier = Modifier.weight(1f),
                        )
                        Text(
                            text = if (timelineOpen) store.t("rippleTimelineCollapse") else store.t("rippleTimelineExpand"),
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                            fontWeight = FontWeight.SemiBold,
                        )
                    }

                    if (timelineOpen) {
                        if (posts.isEmpty()) {
                            Text(
                                text = store.t("rippleBoardEmpty"),
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                                modifier = Modifier.padding(horizontal = 4.dp),
                            )
                        } else {
                            Column(
                                modifier = Modifier.padding(horizontal = 4.dp),
                                verticalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                posts.forEach { post ->
                                    Row(
                                        modifier = Modifier.fillMaxWidth(),
                                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                                    ) {
                                        Text(
                                            text = formatShortTime(post.createdAt),
                                            color = p.mute,
                                            fontFamily = MonoFont,
                                            fontSize = PebbleFont.caption,
                                        )
                                        Text(
                                            text = authorLabel(post),
                                            color = p.text,
                                            fontSize = PebbleFont.secondary,
                                            fontWeight = FontWeight.SemiBold,
                                        )
                                        Text(
                                            text = firstReadableLine(post.body, maxLen = 200),
                                            color = p.text2,
                                            fontSize = PebbleFont.secondary,
                                            modifier = Modifier.weight(1f),
                                        )
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }

        if (live) {
            Box(
                modifier = Modifier
                    .fillMaxWidth()
                    .background(pageBg)
                    .imePadding()
                    .padding(horizontal = 16.dp, vertical = 10.dp),
                contentAlignment = Alignment.Center,
            ) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .widthIn(max = 760.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    OutlinedTextField(
                        value = postDraft,
                        onValueChange = {
                            postDraft = it
                            store.setChatDraft(draftKey, it)
                        },
                        placeholder = {
                            Text(
                                text = store.t("rippleSteerPlaceholder"),
                                color = p.mute,
                                fontSize = PebbleFont.secondary,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        },
                        maxLines = 3,
                        shape = RoundedCornerShape(24.dp),
                        modifier = Modifier.weight(1f),
                    )
                    FilledIconButton(
                        onClick = { sendBoardPost() },
                        enabled = !posting && postDraft.trim().isNotEmpty(),
                        colors = IconButtonDefaults.filledIconButtonColors(
                            containerColor = pal.accent,
                            contentColor = pal.onAccent,
                        ),
                    ) {
                        LoadingContent(loading = posting, color = pal.onAccent) {
                            Icon(
                                painter = painterResource(PebbleIcons.ArrowUpward),
                                contentDescription = store.t("ripplePostSend"),
                            )
                        }
                    }
                }
            }
        }
    }

    if (showDetailsDialog && ripple != null) {
        val projectDir = ripple.workdir?.trim()?.takeIf { it.isNotEmpty() }
            ?: ripple.repoRoot?.trim()?.takeIf { it.isNotEmpty() }
        val targetBranch = ripple.targetBranch?.trim()?.takeIf { it.isNotEmpty() }

        AlertDialog(
            onDismissRequest = { showDetailsDialog = false },
            containerColor = p.card,
            title = {
                Text(
                    text = store.t("rippleDetailsTitle"),
                    color = p.text,
                    fontSize = PebbleFont.title,
                    fontWeight = FontWeight.Bold,
                )
            },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    if (projectDir != null) {
                        RippleDetailRow(
                            label = store.t("rippleProjectDir"),
                            value = projectDir,
                        )
                    }
                    if (targetBranch != null) {
                        RippleDetailRow(
                            label = store.t("rippleTargetBranch"),
                            value = targetBranch,
                        )
                    }
                    RippleDetailRow(
                        label = store.t("rippleTurnsLabel"),
                        value = "${ripple.totalTurns ?: 0}/${ripple.maxTurns ?: 0}",
                    )
                    ripple.totalCostUsd?.takeIf { it > 0.0 }?.let { cost ->
                        RippleDetailRow(
                            label = store.t("rippleCostLabel"),
                            value = String.format(Locale.US, "$%.4f", cost),
                        )
                    }
                }
            },
            confirmButton = {
                TextButton(onClick = { showDetailsDialog = false }) {
                    Text(store.t("done"), color = p.text, fontWeight = FontWeight.SemiBold)
                }
            },
        )
    }

    if (showCloseDialog) {
        val titleText = ripple?.displayTitle ?: rippleId
        AlertDialog(
            onDismissRequest = { if (!busyAction) showCloseDialog = false },
            containerColor = p.card,
            title = {
                Text(
                    text = store.t("rippleCloseConfirmTitle", mapOf("title" to titleText)),
                    color = p.text,
                    fontSize = PebbleFont.title,
                    fontWeight = FontWeight.Bold,
                )
            },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Text(
                        text = store.t("rippleCloseConfirmDesc"),
                        color = p.text2,
                        fontSize = PebbleFont.secondary,
                    )
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .heightIn(min = 48.dp)
                            .clip(RoundedCornerShape(10.dp))
                            .clickable(enabled = !busyAction) {
                                closeCleanupWorktrees = !closeCleanupWorktrees
                            },
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Checkbox(
                            checked = closeCleanupWorktrees,
                            onCheckedChange = { closeCleanupWorktrees = it },
                            enabled = !busyAction,
                        )
                        Text(
                            text = store.t("rippleCloseCleanupWorktrees"),
                            color = p.text,
                            fontSize = PebbleFont.secondary,
                        )
                    }
                }
            },
            confirmButton = {
                Button(
                    onClick = {
                        if (busyAction) return@Button
                        busyAction = true
                        err = ""
                        notice = ""
                        scope.launch {
                            runCatching {
                                store.updateRipple(
                                    rippleId,
                                    status = "completed",
                                    cleanupWorktrees = closeCleanupWorktrees,
                                )
                            }.onSuccess {
                                fallbackRipple = it
                                showCloseDialog = false
                                refreshIncremental()
                            }.onFailure {
                                showCloseDialog = false
                                err = errText(it, store.t("opFailed"))
                            }
                            busyAction = false
                        }
                    },
                    enabled = !busyAction,
                    colors = ButtonDefaults.buttonColors(
                        containerColor = p.danger,
                        contentColor = Color.White,
                    ),
                ) {
                    LoadingContent(loading = busyAction, color = Color.White) {
                        Text(store.t("rippleCloseBtn"), fontWeight = FontWeight.SemiBold)
                    }
                }
            },
            dismissButton = {
                TextButton(onClick = { showCloseDialog = false }, enabled = !busyAction) {
                    Text(store.t("cancel"), color = p.text2)
                }
            },
        )
    }

    val landTarget = landMemberTarget
    if (landTarget != null) {
        val rawAlias = landTarget.alias.orEmpty()
        val displayAlias = if (rawAlias.isEmpty()) landTarget.displayTitle else "@$rawAlias"
        AlertDialog(
            onDismissRequest = { if (!busyAction) landMemberTarget = null },
            containerColor = p.card,
            title = {
                Text(
                    text = store.t("taskLandConfirmTitle", mapOf("title" to displayAlias)),
                    color = p.text,
                    fontSize = PebbleFont.title,
                    fontWeight = FontWeight.Bold,
                )
            },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Text(
                        text = store.t("taskLandConfirmDesc"),
                        color = p.text2,
                        fontSize = PebbleFont.secondary,
                    )
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .heightIn(min = 48.dp)
                            .clip(RoundedCornerShape(10.dp))
                            .clickable(enabled = !busyAction) {
                                landMemberRemoveWorktree = !landMemberRemoveWorktree
                            },
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Checkbox(
                            checked = landMemberRemoveWorktree,
                            onCheckedChange = { landMemberRemoveWorktree = it },
                            enabled = !busyAction,
                        )
                        Text(
                            text = store.t("taskLandRemoveWorktree"),
                            color = p.text,
                            fontSize = PebbleFont.secondary,
                        )
                    }
                }
            },
            confirmButton = {
                Button(
                    onClick = {
                        landMemberTarget = null
                        performLandMember(rawAlias, landMemberRemoveWorktree)
                    },
                    enabled = !busyAction && rawAlias.isNotEmpty(),
                    colors = ButtonDefaults.buttonColors(
                        containerColor = p.accent,
                        contentColor = p.onAccent,
                    ),
                ) {
                    Text(store.t("taskLandBtn"), fontWeight = FontWeight.SemiBold)
                }
            },
            dismissButton = {
                TextButton(onClick = { landMemberTarget = null }, enabled = !busyAction) {
                    Text(store.t("cancel"), color = p.text2)
                }
            },
        )
    }

    if (showAddMember) {
        val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
        ModalBottomSheet(
            onDismissRequest = { if (!addingMember) showAddMember = false },
            sheetState = sheetState,
            containerColor = p.card,
        ) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .imePadding()
                    .verticalScroll(rememberScrollState())
                    .padding(horizontal = 20.dp)
                    .padding(bottom = 28.dp),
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
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    var roleMenuOpen by remember { mutableStateOf(false) }
                    Box(modifier = Modifier.weight(1f)) {
                        OutlinedButton(
                            onClick = { roleMenuOpen = true },
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            val roleLabel = when (addRole) {
                                "reviewer" -> store.t("rippleRoleReviewer")
                                "verifier" -> store.t("rippleRoleVerifier")
                                else -> store.t("rippleRoleWorker")
                            }
                            Text(roleLabel, color = p.text, fontSize = PebbleFont.secondary, maxLines = 1)
                        }
                        DropdownMenu(
                            expanded = roleMenuOpen,
                            onDismissRequest = { roleMenuOpen = false },
                            containerColor = p.card,
                        ) {
                            listOf(
                                "worker" to store.t("rippleRoleWorker"),
                                "reviewer" to store.t("rippleRoleReviewer"),
                                "verifier" to store.t("rippleRoleVerifier"),
                            ).forEach { (id, lbl) ->
                                DropdownMenuItem(
                                    text = { Text(lbl, color = p.text, fontSize = PebbleFont.body) },
                                    onClick = {
                                        addRole = id
                                        roleMenuOpen = false
                                    },
                                )
                            }
                        }
                    }

                    var isoMenuOpen by remember { mutableStateOf(false) }
                    Box(modifier = Modifier.weight(1f)) {
                        OutlinedButton(
                            onClick = { isoMenuOpen = true },
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            val isoLabel = if (addIsolation == "current") {
                                store.t("rippleIsolationShared")
                            } else {
                                store.t("rippleIsolationWorktree")
                            }
                            Text(isoLabel, color = p.text, fontSize = PebbleFont.secondary, maxLines = 1)
                        }
                        DropdownMenu(
                            expanded = isoMenuOpen,
                            onDismissRequest = { isoMenuOpen = false },
                            containerColor = p.card,
                        ) {
                            listOf(
                                "worktree" to store.t("rippleIsolationWorktree"),
                                "current" to store.t("rippleIsolationShared"),
                            ).forEach { (id, lbl) ->
                                DropdownMenuItem(
                                    text = { Text(lbl, color = p.text, fontSize = PebbleFont.body) },
                                    onClick = {
                                        addIsolation = id
                                        isoMenuOpen = false
                                    },
                                )
                            }
                        }
                    }
                }

                val rippleHarnesses = installedHarnessList(store)
                val effectiveAddHarness = addHarness.trim().ifEmpty {
                    bot?.harness?.trim().orEmpty()
                        .ifEmpty { store.settings?.defaultHarness.orEmpty().trim() }
                }
                var addHarnessMenuOpen by remember { mutableStateOf(false) }
                Box(modifier = Modifier.fillMaxWidth()) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .heightIn(min = 48.dp)
                            .clip(RoundedCornerShape(10.dp))
                            .clickable { addHarnessMenuOpen = true }
                            .padding(horizontal = 4.dp),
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
}

@Composable
private fun RippleTaskGroupCard(
    title: String,
    items: List<BotTask>,
    store: PebbleStore,
    botId: String,
    accent: Color,
    sectionBg: Color,
    sectionShape: RoundedCornerShape,
    busyAction: Boolean,
    summaryOf: (BotTask) -> String,
    onOpenTask: (BotTask) -> Unit,
    onRequestLand: (BotTask) -> Unit,
) {
    val p = LocalPalette.current

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .widthIn(max = 760.dp),
        verticalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(
                text = title,
                color = p.mute,
                fontSize = PebbleFont.caption,
                fontWeight = FontWeight.SemiBold,
                modifier = Modifier.weight(1f),
            )
            Text(
                text = "${items.size}",
                color = p.mute,
                fontSize = PebbleFont.caption,
            )
        }

        Column(
            modifier = Modifier
                .fillMaxWidth()
                .clip(sectionShape)
                .background(sectionBg),
        ) {
            items.forEachIndexed { idx, member ->
                if (idx > 0) {
                    HorizontalDivider(
                        modifier = Modifier.padding(start = 52.dp, end = 14.dp),
                        thickness = 0.5.dp,
                        color = p.s2,
                    )
                }
                val running = isSubBotRunning(member.status)
                val blocked = isSubBotBlocked(member.status)
                val statusColor = when {
                    running -> p.sageInk
                    blocked -> p.busyInk
                    member.status == "failed" || member.status == "cancelled" -> p.danger
                    else -> p.mute
                }
                val showLand = canLandMember(member)
                val isRev = isReviewerRole(member.role)

                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Row(
                        modifier = Modifier
                            .weight(1f)
                            .clickable { onOpenTask(member) }
                            .padding(horizontal = 14.dp, vertical = 12.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        BotAvatar(
                            id = subBotAvatarSeed(member),
                            size = 28.dp,
                            color = parentBotColorHex(member.botId.ifEmpty { botId }, store.bots),
                            busy = running,
                            subBot = true,
                        )
                        Column(
                            modifier = Modifier.weight(1f),
                            verticalArrangement = Arrangement.spacedBy(2.dp),
                        ) {
                            Row(
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                            ) {
                                Text(
                                    text = memberDisplayName(member),
                                    color = p.text,
                                    fontSize = PebbleFont.body,
                                    fontWeight = FontWeight.SemiBold,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                if (isRev) {
                                    Text(
                                        text = if (member.role == "verifier") {
                                            store.t("rippleRoleVerifier")
                                        } else {
                                            store.t("rippleRoleReviewer")
                                        },
                                        color = accent,
                                        fontSize = PebbleFont.caption,
                                        fontWeight = FontWeight.SemiBold,
                                        maxLines = 1,
                                    )
                                }
                            }
                            Text(
                                text = summaryOf(member),
                                color = p.text2,
                                fontSize = PebbleFont.secondary,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }

                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(5.dp),
                        ) {
                            if (running || blocked) {
                                Box(
                                    modifier = Modifier
                                        .size(6.dp)
                                        .clip(CircleShape)
                                        .background(if (blocked) p.busy else p.sageInk),
                                )
                            }
                            Text(
                                text = taskStatusText(member.status, store),
                                color = statusColor,
                                fontSize = PebbleFont.caption,
                                fontWeight = FontWeight.SemiBold,
                                maxLines = 1,
                            )
                        }
                    }

                    if (showLand) {
                        TextButton(
                            onClick = { onRequestLand(member) },
                            enabled = !busyAction,
                            modifier = Modifier.padding(end = 6.dp),
                        ) {
                            Text(
                                text = store.t("taskLandBtn"),
                                color = p.text,
                                fontSize = PebbleFont.caption,
                                fontWeight = FontWeight.SemiBold,
                            )
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun RippleDetailRow(
    label: String,
    value: String,
) {
    val p = LocalPalette.current
    Row(
        modifier = Modifier.fillMaxWidth(),
        horizontalArrangement = Arrangement.spacedBy(10.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(
            text = label,
            color = p.mute,
            fontSize = PebbleFont.caption,
            fontWeight = FontWeight.Medium,
        )
        Spacer(modifier = Modifier.weight(1f))
        SelectionContainer {
            Text(
                text = value,
                color = p.text,
                fontFamily = MonoFont,
                fontSize = PebbleFont.caption,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }
    }
}
