package ai.pebble.android.ui.settings

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.Text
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
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.NodeInfo
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.ProjectMount
import ai.pebble.android.data.ProjectStatus
import ai.pebble.android.data.ProjectSyncResult
import ai.pebble.android.data.ProjectView
import ai.pebble.android.data.SyncProjectRequest
import ai.pebble.android.data.formatStamp
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.LoadingContent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.PebblePalette
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionFooter
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.TagPill
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.launch
import java.util.Locale

data class ProjectRefOption(
    val fullRef: String,
    val label: String,
    val shortSha: String,
)

enum class ProjectCreateMode {
    LOCAL,
    REMOTE,
    EMPTY,
}

internal fun slugifyProjectId(raw: String): String {
    var lower = raw.trim().lowercase(Locale.ROOT)
    if (lower.endsWith(".git")) {
        lower = lower.removeSuffix(".git")
    }
    val sb = StringBuilder()
    var prevDash = false
    for (ch in lower) {
        val isAlnum = (ch in 'a'..'z') || (ch in '0'..'9')
        if (isAlnum) {
            sb.append(ch)
            prevDash = false
        } else if (sb.isNotEmpty() && !prevDash) {
            sb.append('-')
            prevDash = true
        }
    }
    var slug = sb.toString().trim('-', '_', '.')
    if (slug.length > 64) {
        slug = slug.take(64).trimEnd('-', '_', '.')
    }
    return slug
}

internal fun resolveProjectSummaryStatus(
    view: ProjectView,
    mirror: ProjectStatus?,
    busy: Boolean,
): String {
    if (busy) return "busy"
    if (view.mounts.any { it.lastError.isNotBlank() }) return "error"
    val comps = mirror?.comparisons.orEmpty()
    if (comps.any { it.diverged || it.nodes.any { n -> n.status == "diverged" } }) return "diverged"
    if (comps.any { c -> c.nodes.any { it.status == "ahead" } }) return "ahead"
    if (comps.any { c -> c.nodes.any { it.status == "behind" } }) return "behind"
    if (view.mounts.isNotEmpty() && view.mounts.none { it.online }) return "offline"
    return "synced"
}

internal fun projectStatusColors(status: String, p: PebblePalette): Pair<Color, Color> = when (status) {
    "synced" -> p.sage to p.sageInk
    "ahead", "behind" -> p.lilac to p.lilacInk
    "diverged", "error" -> p.pink to p.pinkInk
    "busy", "deferred" -> p.s1 to p.busy
    "offline" -> p.s2 to p.text2
    else -> p.s1 to p.text2
}

internal fun formatDeltaLabel(ahead: Int, behind: Int, t: (String, Map<String, Any>) -> String): String = when {
    ahead > 0 && behind > 0 -> t("projectAheadBehind", mapOf("ahead" to ahead, "behind" to behind))
    ahead > 0 -> t("projectAheadOnly", mapOf("ahead" to ahead))
    behind > 0 -> t("projectBehindOnly", mapOf("behind" to behind))
    else -> ""
}

internal fun collectProjectRefs(mirror: ProjectStatus?): List<ProjectRefOption> {
    if (mirror == null) return emptyList()
    val out = ArrayList<ProjectRefOption>()
    val seen = HashSet<String>()
    fun addRef(fullRef: String, label: String, shortSha: String) {
        if (fullRef.isBlank() || !seen.add(fullRef)) return
        out.add(ProjectRefOption(fullRef = fullRef, label = label, shortSha = shortSha))
    }
    mirror.upstream?.branches?.forEach { ref ->
        addRef(ref.fullRef, "upstream/${ref.name}", ref.displayShortSha)
    }
    mirror.nodes.forEach { node ->
        node.branches.forEach { ref ->
            addRef(ref.fullRef, "${node.nodeId}/${ref.name}", ref.displayShortSha)
        }
        node.wipRefs.forEach { ref ->
            addRef(ref.fullRef, "${node.nodeId}/wip/${ref.name}", ref.displayShortSha)
        }
    }
    mirror.upstream?.tags?.forEach { ref ->
        addRef(ref.fullRef, "upstream/tag/${ref.name}", ref.displayShortSha)
    }
    mirror.nodes.forEach { node ->
        node.tags.forEach { ref ->
            addRef(ref.fullRef, "${node.nodeId}/tag/${ref.name}", ref.displayShortSha)
        }
    }
    return out
}

internal fun resolveNodeDisplayName(
    nodeId: String,
    mounts: List<ProjectMount>,
    nodes: List<NodeInfo>,
    localHostLabel: String,
): String {
    if (nodeId == "local") return localHostLabel
    mounts.firstOrNull { it.nodeId == nodeId }?.nodeName?.takeIf { it.isNotBlank() }?.let { return it }
    nodes.firstOrNull { it.id == nodeId }?.name?.takeIf { it.isNotBlank() }?.let { return it }
    return nodeId
}

internal fun latestProjectSyncIso(view: ProjectView, mirror: ProjectStatus?): String {
    val candidates = buildList {
        mirror?.updatedAt?.takeIf { it.isNotBlank() }?.let { add(it) }
        mirror?.upstream?.updatedAt?.takeIf { it.isNotBlank() }?.let { add(it) }
        view.mounts.forEach { m ->
            if (m.lastSyncAt.isNotBlank()) add(m.lastSyncAt)
        }
    }
    return candidates.maxOrNull().orEmpty()
}

internal fun formatSyncFeedback(
    result: ProjectSyncResult,
    upstreamOnly: Boolean,
    t: (String, Map<String, Any>) -> String,
): Pair<String, Boolean> {
    val failedCount = result.nodes.count { !it.ok && it.error.isNotBlank() }
    if (failedCount > 0) {
        return t("projectSyncPartialToast", mapOf("failed" to failedCount)) to true
    }
    val deferredOp = result.nodes.firstNotNullOfOrNull { n ->
        when {
            n.push?.deferred == true -> n.push.busyOp.ifBlank { "git" }
            n.fetch?.deferred == true -> n.fetch.busyOp.ifBlank { "git" }
            else -> null
        }
    }
    if (deferredOp != null) {
        return t("projectSyncDeferredToast", mapOf("op" to deferredOp)) to false
    }
    if (upstreamOnly && result.upstream != null) {
        return t("projectUpstreamFetchedToast", emptyMap()) to false
    }
    return t("projectSyncedToast", emptyMap()) to false
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun ProjectsSettingsTab(
    store: PebbleStore,
    onError: (String) -> Unit,
    onSaved: (String) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()

    var selectedProjectId by remember { mutableStateOf<String?>(null) }
    var showCreateSheet by remember { mutableStateOf(false) }
    var editProject by remember { mutableStateOf<ProjectView?>(null) }
    var attachProject by remember { mutableStateOf<ProjectView?>(null) }
    var checkoutProject by remember { mutableStateOf<ProjectView?>(null) }
    var removeProject by remember { mutableStateOf<ProjectView?>(null) }
    var historyState by remember { mutableStateOf<ProjectHistoryTarget?>(null) }
    var fetchingUpstreamId by remember { mutableStateOf<String?>(null) }

    suspend fun loadAll(showError: Boolean = true) {
        if (!store.isConnected) return
        if (!store.supports("projects")) return
        coroutineScope {
            val projJob = async {
                try {
                    store.refreshProjects()
                } catch (e: Throwable) {
                    if (showError) onError(store.projectErrorText(e))
                }
            }
            val nodeJob = async { runCatching { store.refreshNodes() } }
            projJob.await()
            nodeJob.await()
        }
        val activeId = selectedProjectId
        if (activeId != null && store.projects.any { it.config.id == activeId }) {
            runCatching { store.fetchProjectStatus(activeId) }
        }
    }

    LaunchedEffect(store.activeServerId, store.authToken, store.isConnected) {
        loadAll(showError = true)
    }

    LaunchedEffect(selectedProjectId, store.isConnected) {
        val pid = selectedProjectId ?: return@LaunchedEffect
        if (!store.isConnected || !store.supports("projects")) return@LaunchedEffect
        runCatching { store.refreshProject(pid) }
        runCatching { store.fetchProjectStatus(pid) }
    }

    if (!store.isConnected) {
        SectionHeader(store.t("projectSectionTitle"))
        SectionCard {
            Box(modifier = Modifier.fillMaxWidth().padding(16.dp)) {
                Text(store.t("notConnectedHost"), color = p.mute, fontSize = PebbleFont.body)
            }
        }
        return
    }

    if (!store.supports("projects")) {
        SectionHeader(store.t("projectSectionTitle"))
        SectionCard {
            Box(modifier = Modifier.fillMaxWidth().padding(16.dp)) {
                Text(store.t("projectNotSupported"), color = p.text2, fontSize = PebbleFont.body)
            }
        }
        return
    }

    fun triggerSync(
        project: ProjectView,
        req: SyncProjectRequest,
        upstreamOnly: Boolean = false,
    ) {
        onError("")
        onSaved("")
        if (upstreamOnly) fetchingUpstreamId = project.config.id
        scope.launch {
            try {
                val res = store.syncProject(project.config.id, req)
                val (msg, isErr) = formatSyncFeedback(res, upstreamOnly) { k, vars -> store.t(k, vars) }
                if (isErr) onError(msg) else onSaved(msg)
            } catch (e: Throwable) {
                onError(store.projectErrorText(e))
            } finally {
                if (fetchingUpstreamId == project.config.id) fetchingUpstreamId = null
            }
        }
    }

    val selectedView = selectedProjectId?.let { id ->
        store.projects.firstOrNull { it.config.id == id }
    }

    if (selectedProjectId != null && selectedView == null) {
        selectedProjectId = null
    }

    if (selectedView != null) {
        val mirror = store.projectStatuses[selectedView.config.id] ?: selectedView.mirror
        ProjectDetailView(
            store = store,
            project = selectedView,
            mirror = mirror,
            syncing = selectedView.config.id in store.projectsBusy,
            fetchingUpstream = fetchingUpstreamId == selectedView.config.id,
            onBack = { selectedProjectId = null },
            onRefresh = {
                onError("")
                onSaved("")
                scope.launch {
                    try {
                        store.refreshProject(selectedView.config.id)
                        store.fetchProjectStatus(selectedView.config.id)
                    } catch (e: Throwable) {
                        onError(store.projectErrorText(e))
                    }
                }
            },
            onSyncNow = {
                triggerSync(
                    project = selectedView,
                    req = SyncProjectRequest(
                        direction = "both",
                        fetchUpstream = selectedView.config.hasUpstream,
                    ),
                )
            },
            onSyncNode = { nodeId ->
                triggerSync(
                    project = selectedView,
                    req = SyncProjectRequest(
                        nodeIds = listOf(nodeId),
                        direction = "both",
                        fetchUpstream = false,
                    ),
                )
            },
            onFetchUpstream = {
                triggerSync(
                    project = selectedView,
                    req = SyncProjectRequest(
                        direction = "fetch",
                        fetchUpstream = true,
                    ),
                    upstreamOnly = true,
                )
            },
            onAttachNode = { attachProject = selectedView },
            onCheckoutNode = { checkoutProject = selectedView },
            onInspectHistory = { ref, diffFrom, diffTo ->
                historyState = ProjectHistoryTarget(
                    project = selectedView,
                    mirror = mirror,
                    initialRef = ref,
                    initialDiffFrom = diffFrom,
                    initialDiffTo = diffTo,
                    openDiffTab = diffFrom != null && diffTo != null,
                )
            },
            onEditSettings = { editProject = selectedView },
            onRemove = { removeProject = selectedView },
            onFeedback = { onSaved(it) },
        )
    } else {
        val syncingAll = "__sync_all__" in store.projectsBusy

        SectionHeader(
            title = store.t("projectSectionTitle"),
            trailing = {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    if (store.projects.isNotEmpty()) {
                        TagPill(
                            text = store.t("projectCount", mapOf("n" to store.projects.size)),
                            bg = p.s1,
                            fg = p.text2,
                        )
                    }
                    IconButton(
                        onClick = {
                            onError("")
                            onSaved("")
                            scope.launch { loadAll(showError = true) }
                        },
                        enabled = !store.projectsLoading,
                        modifier = Modifier.size(28.dp),
                    ) {
                        Icon(
                            painter = painterResource(PebbleIcons.Refresh),
                            contentDescription = store.t("refresh"),
                            tint = p.accent,
                            modifier = Modifier.size(18.dp),
                        )
                    }
                }
            },
        )

        SectionCard {
            Column(
                modifier = Modifier.padding(14.dp),
                verticalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                Text(
                    text = store.t("projectSectionSubtitle"),
                    color = p.text2,
                    fontSize = PebbleFont.secondary,
                )
                FlowRow(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Button(
                        onClick = {
                            onError("")
                            onSaved("")
                            showCreateSheet = true
                        },
                        colors = ButtonDefaults.buttonColors(
                            containerColor = p.accent,
                            contentColor = p.onAccent,
                        ),
                        contentPadding = PaddingValues(horizontal = 14.dp, vertical = 8.dp),
                    ) {
                        Icon(
                            painter = painterResource(PebbleIcons.Add),
                            contentDescription = null,
                            modifier = Modifier.size(16.dp),
                        )
                        Spacer(Modifier.width(6.dp))
                        Text(store.t("projectAdd"), fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                    }

                    if (store.projects.isNotEmpty()) {
                        FilledTonalButton(
                            onClick = {
                                onError("")
                                onSaved("")
                                scope.launch {
                                    try {
                                        val (okCount, failCount) = store.syncAllProjects()
                                        if (failCount > 0) {
                                            onError(store.t("projectSyncPartialToast", mapOf("failed" to failCount)))
                                        } else {
                                            onSaved(store.t("projectSyncAllDoneToast", mapOf("n" to okCount)))
                                        }
                                    } catch (e: Throwable) {
                                        onError(store.projectErrorText(e))
                                    }
                                }
                            },
                            enabled = !syncingAll,
                            colors = ButtonDefaults.filledTonalButtonColors(
                                containerColor = p.s1,
                                contentColor = p.text,
                            ),
                            contentPadding = PaddingValues(horizontal = 14.dp, vertical = 8.dp),
                        ) {
                            LoadingContent(loading = syncingAll, color = p.accent) {
                                Row(
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                                ) {
                                    Icon(
                                        painter = painterResource(PebbleIcons.Refresh),
                                        contentDescription = null,
                                        modifier = Modifier.size(16.dp),
                                    )
                                    Text(
                                        text = store.t(if (syncingAll) "projectSyncing" else "projectSyncAll"),
                                        fontSize = PebbleFont.secondary,
                                        fontWeight = FontWeight.SemiBold,
                                    )
                                }
                            }
                        }
                    }
                }
            }
        }

        if (store.projectsLoading && store.projects.isEmpty()) {
            SectionCard {
                Row(
                    modifier = Modifier.fillMaxWidth().padding(24.dp),
                    horizontalArrangement = Arrangement.Center,
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    CircularProgressIndicator(
                        modifier = Modifier.size(18.dp),
                        strokeWidth = 2.dp,
                        color = p.accent,
                    )
                    Spacer(Modifier.width(10.dp))
                    Text(store.t("loading"), color = p.text2, fontSize = PebbleFont.secondary)
                }
            }
        } else if (store.projects.isEmpty()) {
            SectionCard {
                Column(
                    modifier = Modifier.fillMaxWidth().padding(horizontal = 20.dp, vertical = 28.dp),
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Icon(
                        painter = painterResource(PebbleIcons.FolderShared),
                        contentDescription = null,
                        tint = p.mute,
                        modifier = Modifier.size(32.dp),
                    )
                    Text(
                        text = store.t("projectEmptyTitle"),
                        color = p.text,
                        fontSize = PebbleFont.cardTitle,
                        fontWeight = FontWeight.SemiBold,
                        textAlign = TextAlign.Center,
                    )
                    Text(
                        text = store.t("projectEmptyDesc"),
                        color = p.text2,
                        fontSize = PebbleFont.secondary,
                        textAlign = TextAlign.Center,
                    )
                    Spacer(Modifier.height(4.dp))
                    Button(
                        onClick = {
                            onError("")
                            onSaved("")
                            showCreateSheet = true
                        },
                        colors = ButtonDefaults.buttonColors(
                            containerColor = p.accent,
                            contentColor = p.onAccent,
                        ),
                    ) {
                        Icon(
                            painter = painterResource(PebbleIcons.Add),
                            contentDescription = null,
                            modifier = Modifier.size(16.dp),
                        )
                        Spacer(Modifier.width(6.dp))
                        Text(store.t("projectAdd"), fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                    }
                }
            }
        } else {
            SectionCard {
                Column(modifier = Modifier.fillMaxWidth()) {
                    store.projects.forEachIndexed { idx, view ->
                        if (idx > 0) CardDivider()
                        val mirror = store.projectStatuses[view.config.id] ?: view.mirror
                        val isBusy = view.config.id in store.projectsBusy || syncingAll
                        ProjectListRow(
                            store = store,
                            view = view,
                            mirror = mirror,
                            busy = isBusy,
                            onOpenDetail = {
                                onError("")
                                onSaved("")
                                selectedProjectId = view.config.id
                            },
                            onSyncNow = {
                                triggerSync(
                                    project = view,
                                    req = SyncProjectRequest(
                                        direction = "both",
                                        fetchUpstream = view.config.hasUpstream,
                                    ),
                                )
                            },
                        )
                    }
                }
            }
            SectionFooter(store.t("projectOfflineCacheHint"))
        }
    }

    // Add Project Sheet
    if (showCreateSheet) {
        ProjectFormSheet(
            store = store,
            initial = null,
            onDismiss = { showCreateSheet = false },
            onSavedProject = { created ->
                showCreateSheet = false
                onError("")
                onSaved(store.t("projectCreatedToast", mapOf("name" to created.config.displayName)))
                selectedProjectId = created.config.id
            },
        )
    }

    // Edit Project Settings Sheet
    editProject?.let { target ->
        ProjectFormSheet(
            store = store,
            initial = target.config,
            onDismiss = { editProject = null },
            onSavedProject = {
                editProject = null
                onError("")
                onSaved(store.t("projectUpdatedToast"))
            },
        )
    }

    // Attach Node Dialog
    attachProject?.let { target ->
        AttachProjectDialog(
            store = store,
            project = target,
            onDismiss = { attachProject = null },
            onAttached = {
                attachProject = null
                onError("")
                onSaved(store.t("projectAttachedToast"))
            },
        )
    }

    // Checkout on Node Dialog
    checkoutProject?.let { target ->
        val mirror = store.projectStatuses[target.config.id] ?: target.mirror
        CheckoutProjectDialog(
            store = store,
            project = target,
            mirror = mirror,
            onDismiss = { checkoutProject = null },
            onCheckedOut = { nodeLabel ->
                checkoutProject = null
                onError("")
                onSaved(store.t("projectCheckedOutToast", mapOf("node" to nodeLabel)))
            },
        )
    }

    // History & Diff Sheet
    historyState?.let { target ->
        ProjectHistoryDiffSheet(
            store = store,
            target = target,
            onDismiss = { historyState = null },
            onFeedback = { onSaved(it) },
        )
    }

    // Remove Project AlertDialog
    removeProject?.let { target ->
        RemoveProjectDialog(
            store = store,
            project = target,
            onDismiss = { removeProject = null },
            onRemoved = {
                removeProject = null
                if (selectedProjectId == target.config.id) {
                    selectedProjectId = null
                }
                onError("")
                onSaved(store.t("projectRemovedToast"))
            },
            onError = { onError(it) },
        )
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun ProjectListRow(
    store: PebbleStore,
    view: ProjectView,
    mirror: ProjectStatus?,
    busy: Boolean,
    onOpenDetail: () -> Unit,
    onSyncNow: () -> Unit,
) {
    val p = LocalPalette.current
    val cfg = view.config
    val status = resolveProjectSummaryStatus(view, mirror, busy)
    val (statusBg, statusFg) = projectStatusColors(status, p)
    val isExternal = cfg.relay.effectiveMode == "external"
    val hasDirty = view.mounts.any { it.dirty }
    val hasWip = mirror?.nodes?.any { it.wipRefs.isNotEmpty() } == true
    val lastSyncIso = latestProjectSyncIso(view, mirror)
    val lastSyncText = if (lastSyncIso.isNotBlank()) {
        val stamp = formatStamp(lastSyncIso).ifBlank { lastSyncIso }
        store.t("projectLastSynced", mapOf("time" to stamp))
    } else {
        store.t("projectNeverSynced")
    }

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .padding(14.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .clip(PebbleDimens.rowShape)
                .clickable(onClick = onOpenDetail)
                .padding(vertical = 2.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Column(
                modifier = Modifier.weight(1f),
                verticalArrangement = Arrangement.spacedBy(2.dp),
            ) {
                Text(
                    text = cfg.displayName,
                    color = p.text,
                    fontSize = PebbleFont.cardTitle,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                Text(
                    text = cfg.id,
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                    fontFamily = MonoFont,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                if (cfg.description.isNotBlank()) {
                    Text(
                        text = cfg.description,
                        color = p.text2,
                        fontSize = PebbleFont.secondary,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
            Icon(
                painter = painterResource(PebbleIcons.ChevronRight),
                contentDescription = store.t("projectDetailTitle"),
                tint = p.mute,
                modifier = Modifier.size(18.dp),
            )
        }

        FlowRow(
            horizontalArrangement = Arrangement.spacedBy(6.dp),
            verticalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            TagPill(
                text = store.t("projectStatus_$status"),
                bg = statusBg,
                fg = statusFg,
            )
            TagPill(
                text = store.t(if (isExternal) "projectBadgeExternal" else "projectBadgeHubMirror"),
                bg = if (isExternal) p.lilac else p.s1,
                fg = if (isExternal) p.lilacInk else p.text2,
            )
            if (cfg.hasUpstream) {
                TagPill(
                    text = store.t("projectUpstreamBadge"),
                    bg = p.s1,
                    fg = p.text2,
                )
            }
            TagPill(
                text = store.t("projectMountsCount", mapOf("n" to view.mounts.size)),
                bg = p.s1,
                fg = p.text2,
            )
            if (hasDirty) {
                TagPill(
                    text = store.t("projectBadgeDirty"),
                    bg = p.s1,
                    fg = p.busy,
                )
            }
            if (hasWip) {
                TagPill(
                    text = store.t("projectBadgeWip"),
                    bg = p.lilac,
                    fg = p.lilacInk,
                )
            }
        }

        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Text(
                text = lastSyncText,
                color = p.mute,
                fontSize = PebbleFont.caption,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            FilledTonalButton(
                onClick = onSyncNow,
                enabled = !busy,
                colors = ButtonDefaults.filledTonalButtonColors(
                    containerColor = p.s1,
                    contentColor = p.text,
                ),
                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
            ) {
                LoadingContent(loading = busy, color = p.accent) {
                    Text(
                        text = store.t(if (busy) "projectSyncing" else "projectSyncNow"),
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.Medium,
                    )
                }
            }
        }
    }
}
