package ai.pebble.android.ui.settings

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.ProjectBranchComparison
import ai.pebble.android.data.ProjectBranchNodeComparison
import ai.pebble.android.data.ProjectStatus
import ai.pebble.android.data.ProjectView
import ai.pebble.android.data.formatStamp
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.LoadingContent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionFooter
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.StatusTextBanner
import ai.pebble.android.ui.theme.TagPill
import ai.pebble.android.ui.theme.copyToClipboard

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun ProjectDetailView(
    store: PebbleStore,
    project: ProjectView,
    mirror: ProjectStatus?,
    syncing: Boolean,
    fetchingUpstream: Boolean,
    onBack: () -> Unit,
    onRefresh: () -> Unit,
    onSyncNow: () -> Unit,
    onSyncNode: (String) -> Unit,
    onFetchUpstream: () -> Unit,
    onAttachNode: () -> Unit,
    onCheckoutNode: () -> Unit,
    onInspectHistory: (ref: String?, diffFrom: String?, diffTo: String?) -> Unit,
    onEditSettings: () -> Unit,
    onRemove: () -> Unit,
    onFeedback: (String) -> Unit,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val cfg = project.config
    val status = resolveProjectSummaryStatus(project, mirror, syncing)
    val (statusBg, statusFg) = projectStatusColors(status, p)
    val isExternal = cfg.relay.effectiveMode == "external"
    val localHostLabel = store.t("projectLocalHostOption")
    val effectiveRootCommit = cfg.rootCommit.ifBlank { mirror?.rootCommit.orEmpty() }
    val effectiveDefaultBranch = cfg.defaultBranch.ifBlank { mirror?.defaultBranch.orEmpty() }
    val upstreamUpdatedAt = mirror?.upstream?.updatedAt.orEmpty()

    // Back & Refresh Bar
    Row(
        modifier = Modifier.fillMaxWidth(),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.SpaceBetween,
    ) {
        TextButton(
            onClick = onBack,
            contentPadding = PaddingValues(horizontal = 8.dp, vertical = 4.dp),
        ) {
            Icon(
                painter = painterResource(PebbleIcons.ArrowBack),
                contentDescription = store.t("projectBackToList"),
                tint = p.accent,
                modifier = Modifier.size(18.dp),
            )
            Spacer(Modifier.width(4.dp))
            Text(
                text = store.t("projectBackToList"),
                color = p.accent,
                fontSize = PebbleFont.body,
                fontWeight = FontWeight.Medium,
            )
        }
        IconButton(
            onClick = onRefresh,
            enabled = !syncing,
            modifier = Modifier.size(32.dp),
        ) {
            Icon(
                painter = painterResource(PebbleIcons.Refresh),
                contentDescription = store.t("refresh"),
                tint = p.accent,
                modifier = Modifier.size(18.dp),
            )
        }
    }

    // Header & Actions Card
    SectionCard {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(
                    text = cfg.displayName,
                    color = p.text,
                    fontSize = PebbleFont.title,
                    fontWeight = FontWeight.Bold,
                )
                Text(
                    text = cfg.id,
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                    fontFamily = MonoFont,
                )
                if (cfg.description.isNotBlank()) {
                    Text(
                        text = cfg.description,
                        color = p.text2,
                        fontSize = PebbleFont.secondary,
                    )
                }
            }

            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                TagPill(store.t("projectStatus_$status"), statusBg, statusFg)
                TagPill(
                    text = store.t(if (isExternal) "projectBadgeExternal" else "projectBadgeHubMirror"),
                    bg = if (isExternal) p.lilac else p.s1,
                    fg = if (isExternal) p.lilacInk else p.text2,
                )
                if (cfg.hasUpstream) {
                    TagPill(store.t("projectUpstreamBadge"), p.s1, p.text2)
                }
                if (mirror != null && !mirror.exists && !isExternal) {
                    TagPill(store.t("projectMirrorMissing"), p.pink, p.pinkInk)
                }
            }

            CardDivider()

            FlowRow(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Button(
                    onClick = onSyncNow,
                    enabled = !syncing,
                    colors = ButtonDefaults.buttonColors(
                        containerColor = p.accent,
                        contentColor = p.onAccent,
                    ),
                    contentPadding = PaddingValues(horizontal = 14.dp, vertical = 6.dp),
                ) {
                    LoadingContent(loading = syncing && !fetchingUpstream, color = p.onAccent) {
                        Text(
                            text = store.t(if (syncing && !fetchingUpstream) "projectSyncing" else "projectSyncNow"),
                            fontSize = PebbleFont.secondary,
                            fontWeight = FontWeight.SemiBold,
                        )
                    }
                }

                if (cfg.hasUpstream) {
                    FilledTonalButton(
                        onClick = onFetchUpstream,
                        enabled = !syncing,
                        colors = ButtonDefaults.filledTonalButtonColors(
                            containerColor = p.s1,
                            contentColor = p.text,
                        ),
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                    ) {
                        LoadingContent(loading = fetchingUpstream, color = p.accent) {
                            Text(
                                text = store.t(if (fetchingUpstream) "projectFetchingUpstream" else "projectFetchUpstream"),
                                fontSize = PebbleFont.secondary,
                            )
                        }
                    }
                }

                OutlinedButton(
                    onClick = onAttachNode,
                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                ) {
                    Text(store.t("projectAttachNode"), fontSize = PebbleFont.secondary, color = p.text)
                }

                OutlinedButton(
                    onClick = onCheckoutNode,
                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                ) {
                    Text(store.t("projectCheckoutNode"), fontSize = PebbleFont.secondary, color = p.text)
                }

                OutlinedButton(
                    onClick = { onInspectHistory(null, null, null) },
                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                ) {
                    Text(store.t("projectInspectHistory"), fontSize = PebbleFont.secondary, color = p.text)
                }

                OutlinedButton(
                    onClick = onEditSettings,
                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                ) {
                    Text(store.t("projectEditSettings"), fontSize = PebbleFont.secondary, color = p.text)
                }

                TextButton(
                    onClick = onRemove,
                    colors = ButtonDefaults.textButtonColors(contentColor = p.danger),
                    contentPadding = PaddingValues(horizontal = 10.dp, vertical = 6.dp),
                ) {
                    Text(store.t("projectRemove"), fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium)
                }
            }
        }
    }

    // Metadata Card
    SectionHeader(store.t("projectDetailTitle"))
    SectionCard {
        Column(modifier = Modifier.fillMaxWidth()) {
            var hasRow = false
            if (effectiveDefaultBranch.isNotBlank()) {
                ProjectMetaRow(
                    label = store.t("projectDefaultBranchLabel"),
                    value = effectiveDefaultBranch,
                    copyDesc = store.t("copy"),
                    mono = true,
                    showTopDivider = hasRow,
                )
                hasRow = true
            }
            if (effectiveRootCommit.isNotBlank()) {
                ProjectMetaRow(
                    label = store.t("projectRootCommitLabel"),
                    value = effectiveRootCommit.take(12),
                    copyDesc = store.t("copy"),
                    mono = true,
                    showTopDivider = hasRow,
                    onCopy = {
                        copyToClipboard(context, effectiveRootCommit)
                        onFeedback(store.t("projectShaCopied"))
                    },
                )
                hasRow = true
            }
            if (cfg.canonicalOrigin.isNotBlank()) {
                ProjectMetaRow(
                    label = store.t("projectCanonicalOriginLabel"),
                    value = cfg.canonicalOrigin,
                    copyDesc = store.t("copy"),
                    mono = true,
                    showTopDivider = hasRow,
                )
                hasRow = true
            }
            val relaySummary = buildString {
                append(store.t("projectRelay_${cfg.relay.effectiveMode}"))
                if (isExternal && cfg.relay.url.isNotBlank()) {
                    append(" · ")
                    append(cfg.relay.url)
                }
                append(" (")
                append(cfg.relay.effectiveRefNamespace)
                append(")")
            }
            ProjectMetaRow(
                label = store.t("projectRelaySection"),
                value = relaySummary,
                copyDesc = store.t("copy"),
                mono = isExternal,
                showTopDivider = hasRow,
            )
            hasRow = true
            if (cfg.hasUpstream) {
                val upUrl = cfg.upstream?.url.orEmpty()
                val fetchedLabel = if (upstreamUpdatedAt.isNotBlank()) {
                    val stamp = formatStamp(upstreamUpdatedAt).ifBlank { upstreamUpdatedAt }
                    store.t("projectUpstreamLastFetched", mapOf("time" to stamp))
                } else {
                    store.t("projectUpstreamNeverFetched")
                }
                ProjectMetaRow(
                    label = store.t("projectUpstreamSection"),
                    value = "$upUrl\n$fetchedLabel",
                    copyDesc = store.t("copy"),
                    showTopDivider = hasRow,
                )
            }
            val autoFfLabel = store.t("projectAutoFF_${cfg.sync.effectiveAutoFastForward}")
            val syncSummary = "${cfg.sync.effectiveIntervalSec}s · $autoFfLabel" +
                if (cfg.sync.shadowWip) " · ${store.t("projectBadgeWip")}" else ""
            ProjectMetaRow(
                label = store.t("projectSyncSection"),
                value = syncSummary,
                copyDesc = store.t("copy"),
                showTopDivider = hasRow,
            )
        }
    }

    // Upstream Status Card
    mirror?.upstream?.let { up ->
        SectionHeader(store.t("projectUpstreamStatusTitle"))
        SectionCard {
            Column(
                modifier = Modifier.padding(14.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    TagPill(
                        text = store.t(
                            "projectUpstreamBranchesCount",
                            mapOf("branches" to up.branches.size, "tags" to up.tags.size),
                        ),
                        bg = p.s1,
                        fg = p.text2,
                    )
                    val upTime = if (up.updatedAt.isNotBlank()) {
                        val stamp = formatStamp(up.updatedAt).ifBlank { up.updatedAt }
                        store.t("projectUpstreamLastFetched", mapOf("time" to stamp))
                    } else {
                        store.t("projectUpstreamNeverFetched")
                    }
                    Text(
                        text = upTime,
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f),
                    )
                }
                up.branches.take(8).forEachIndexed { idx, ref ->
                    if (idx > 0) CardDivider()
                    Row(
                        modifier = Modifier.fillMaxWidth().padding(vertical = 4.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Text(
                                text = ref.name,
                                color = p.text,
                                fontSize = PebbleFont.secondary,
                                fontFamily = MonoFont,
                                fontWeight = FontWeight.SemiBold,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                            if (ref.subject.isNotBlank()) {
                                Text(
                                    text = ref.subject,
                                    color = p.text2,
                                    fontSize = PebbleFont.caption,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                        }
                        TextButton(
                            onClick = { onInspectHistory(ref.fullRef, null, null) },
                            contentPadding = PaddingValues(horizontal = 8.dp, vertical = 2.dp),
                        ) {
                            Text(
                                text = ref.displayShortSha,
                                color = p.accent,
                                fontSize = PebbleFont.caption,
                                fontFamily = MonoFont,
                            )
                        }
                    }
                }
            }
        }
    }

    // Mounted Nodes Card
    SectionHeader(
        title = store.t("projectMountsTitle"),
        trailing = {
            TagPill(
                text = store.t("projectMountsCount", mapOf("n" to project.mounts.size)),
                bg = p.s1,
                fg = p.text2,
            )
        },
    )
    SectionCard {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            if (project.mounts.isEmpty()) {
                Text(
                    text = store.t("projectMountsEmpty"),
                    color = p.text2,
                    fontSize = PebbleFont.secondary,
                )
            } else {
                project.mounts.forEachIndexed { idx, mount ->
                    if (idx > 0) CardDivider()
                    val nodeLabel = resolveNodeDisplayName(mount.nodeId, project.mounts, store.nodes, localHostLabel)
                    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            Text(
                                text = nodeLabel,
                                color = p.text,
                                fontSize = PebbleFont.cardTitle,
                                fontWeight = FontWeight.SemiBold,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f),
                            )
                            if (mount.dirty) {
                                TagPill(store.t("projectBadgeDirty"), p.s1, p.busy)
                            }
                            if (!mount.syncEnabled) {
                                TagPill(store.t("projectMountSyncPaused"), p.s2, p.text2)
                            }
                            TagPill(
                                text = store.t(if (mount.online) "online" else "offline"),
                                bg = if (mount.online) p.sage else p.s2,
                                fg = if (mount.online) p.sageInk else p.text2,
                            )
                        }
                        if (mount.path.isNotBlank()) {
                            Text(
                                text = mount.path,
                                color = p.text2,
                                fontSize = PebbleFont.caption,
                                fontFamily = MonoFont,
                                maxLines = 2,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            val branchPart = mount.currentBranch.takeIf { it.isNotBlank() }?.let {
                                store.t("projectMountBranch", mapOf("branch" to it))
                            }.orEmpty()
                            val syncPart = if (mount.lastSyncAt.isNotBlank()) {
                                val stamp = formatStamp(mount.lastSyncAt).ifBlank { mount.lastSyncAt }
                                store.t("projectLastSynced", mapOf("time" to stamp))
                            } else {
                                store.t("projectNeverSynced")
                            }
                            val metaLine = listOf(branchPart, syncPart).filter { it.isNotBlank() }.joinToString(" · ")
                            Text(
                                text = metaLine,
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                                maxLines = 2,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f),
                            )
                            if (mount.online) {
                                TextButton(
                                    onClick = { onSyncNode(mount.nodeId) },
                                    enabled = !syncing,
                                    contentPadding = PaddingValues(horizontal = 8.dp, vertical = 2.dp),
                                ) {
                                    Text(
                                        text = store.t("projectSyncNow"),
                                        color = p.accent,
                                        fontSize = PebbleFont.secondary,
                                        fontWeight = FontWeight.Medium,
                                    )
                                }
                            }
                        }
                        if (mount.lastError.isNotBlank()) {
                            Text(
                                text = mount.lastError,
                                color = p.danger,
                                fontSize = PebbleFont.caption,
                            )
                        }
                    }
                }
            }
        }
    }

    // Branches & Nodes Sync Matrix Card
    val comparisons = mirror?.comparisons.orEmpty()
    val totalTags = (mirror?.upstream?.tags?.size ?: 0) + (mirror?.nodes?.sumOf { it.tags.size } ?: 0)
    val allWipRefs = mirror?.nodes.orEmpty().flatMap { node ->
        node.wipRefs.map { ref -> node.nodeId to ref }
    }
    val hasDiverged = comparisons.any { it.diverged }

    SectionHeader(
        title = store.t("projectBranchesTitle"),
        trailing = {
            Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                if (comparisons.isNotEmpty()) {
                    TagPill(
                        text = store.t("projectBranchesCount", mapOf("n" to comparisons.size)),
                        bg = p.s1,
                        fg = p.text2,
                    )
                }
                if (totalTags > 0) {
                    TagPill(
                        text = store.t("projectTagsCount", mapOf("n" to totalTags)),
                        bg = p.s1,
                        fg = p.text2,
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
            if (hasDiverged) {
                StatusTextBanner(
                    text = store.t("projectDivergedWarning"),
                    error = true,
                )
            }

            if (mirror == null || !mirror.exists) {
                Text(
                    text = store.t(if (isExternal) "projectBranchesEmpty" else "projectMirrorMissing"),
                    color = p.text2,
                    fontSize = PebbleFont.secondary,
                )
            } else if (comparisons.isEmpty()) {
                Text(
                    text = store.t("projectBranchesEmpty"),
                    color = p.text2,
                    fontSize = PebbleFont.secondary,
                )
            } else {
                BoxWithConstraints(modifier = Modifier.fillMaxWidth()) {
                    val wide = maxWidth >= 520.dp
                    Column(
                        modifier = Modifier.fillMaxWidth(),
                        verticalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        comparisons.forEachIndexed { cIdx, comp ->
                            if (cIdx > 0) CardDivider()
                            BranchComparisonBlock(
                                store = store,
                                comp = comp,
                                wide = wide,
                                resolveNodeName = { nid ->
                                    resolveNodeDisplayName(nid, project.mounts, store.nodes, localHostLabel)
                                },
                                onCopySha = { sha ->
                                    copyToClipboard(context, sha)
                                    onFeedback(store.t("projectShaCopied"))
                                },
                                onInspectRef = { fullRef ->
                                    onInspectHistory(fullRef, null, null)
                                },
                                onCompareBaseline = { baseRef, nodeRef ->
                                    onInspectHistory(nodeRef, baseRef, nodeRef)
                                },
                            )
                        }
                    }
                }
            }

            if (allWipRefs.isNotEmpty()) {
                CardDivider()
                Text(
                    text = store.t("projectWipRefsLabel"),
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.SemiBold,
                )
                allWipRefs.forEach { (nodeId, ref) ->
                    val nodeLabel = resolveNodeDisplayName(nodeId, project.mounts, store.nodes, localHostLabel)
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        TagPill(store.t("projectBadgeWip"), p.lilac, p.lilacInk)
                        Column(modifier = Modifier.weight(1f)) {
                            Text(
                                text = "$nodeLabel · ${ref.name}",
                                color = p.text,
                                fontSize = PebbleFont.secondary,
                                fontFamily = MonoFont,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                            if (ref.subject.isNotBlank()) {
                                Text(
                                    text = ref.subject,
                                    color = p.text2,
                                    fontSize = PebbleFont.caption,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                        }
                        TextButton(
                            onClick = { onInspectHistory(ref.fullRef, null, null) },
                            contentPadding = PaddingValues(horizontal = 8.dp, vertical = 2.dp),
                        ) {
                            Text(
                                text = ref.displayShortSha,
                                color = p.accent,
                                fontSize = PebbleFont.caption,
                                fontFamily = MonoFont,
                            )
                        }
                    }
                }
            }
        }
    }
    SectionFooter(store.t("projectOfflineCacheHint"))
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun BranchComparisonBlock(
    store: PebbleStore,
    comp: ProjectBranchComparison,
    wide: Boolean,
    resolveNodeName: (String) -> String,
    onCopySha: (String) -> Unit,
    onInspectRef: (String) -> Unit,
    onCompareBaseline: (String, String) -> Unit,
) {
    val p = LocalPalette.current
    val baselineDisplay = if (comp.baselineName == "upstream") {
        store.t("projectUpstreamBadge")
    } else {
        resolveNodeName(comp.baselineName)
    }

    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Text(
                text = comp.branch,
                color = p.text,
                fontSize = PebbleFont.body,
                fontFamily = MonoFont,
                fontWeight = FontWeight.SemiBold,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            if (comp.baselineName.isNotBlank()) {
                Text(
                    text = store.t("projectBaselineLabel", mapOf("name" to baselineDisplay)),
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            if (comp.diverged) {
                TagPill(store.t("projectStatus_diverged"), p.pink, p.pinkInk)
            }
        }

        if (comp.nodes.isEmpty()) {
            if (comp.baselineRef.isNotBlank()) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        text = baselineDisplay,
                        color = p.text2,
                        fontSize = PebbleFont.secondary,
                        modifier = Modifier.weight(1f),
                    )
                    TextButton(
                        onClick = { onInspectRef(comp.baselineRef) },
                        contentPadding = PaddingValues(horizontal = 8.dp, vertical = 2.dp),
                    ) {
                        Text(
                            text = comp.baselineSha.take(7),
                            color = p.accent,
                            fontSize = PebbleFont.caption,
                            fontFamily = MonoFont,
                        )
                    }
                }
            }
            return
        }

        if (wide) {
            Row(
                modifier = Modifier.fillMaxWidth().padding(vertical = 2.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(store.t("projectColNode"), color = p.mute, fontSize = PebbleFont.caption, modifier = Modifier.weight(1.4f))
                Text(store.t("projectColHead"), color = p.mute, fontSize = PebbleFont.caption, modifier = Modifier.weight(0.9f))
                Text(store.t("projectColDelta"), color = p.mute, fontSize = PebbleFont.caption, modifier = Modifier.weight(0.9f))
                Text(store.t("projectColStatus"), color = p.mute, fontSize = PebbleFont.caption, modifier = Modifier.weight(1.0f))
            }
        }

        comp.nodes.forEach { node ->
            BranchNodeRow(
                store = store,
                node = node,
                nodeDisplayName = resolveNodeName(node.nodeId),
                baselineRef = comp.baselineRef,
                wide = wide,
                onCopySha = onCopySha,
                onInspectRef = onInspectRef,
                onCompareBaseline = onCompareBaseline,
            )
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun BranchNodeRow(
    store: PebbleStore,
    node: ProjectBranchNodeComparison,
    nodeDisplayName: String,
    baselineRef: String,
    wide: Boolean,
    onCopySha: (String) -> Unit,
    onInspectRef: (String) -> Unit,
    onCompareBaseline: (String, String) -> Unit,
) {
    val p = LocalPalette.current
    val (bg, fg) = projectStatusColors(node.status, p)
    val delta = formatDeltaLabel(node.ahead, node.behind) { k, vars -> store.t(k, vars) }
    val canDiff = baselineRef.isNotBlank() && node.fullRef.isNotBlank() && baselineRef != node.fullRef

    if (wide) {
        Row(
            modifier = Modifier.fillMaxWidth().padding(vertical = 2.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Text(
                text = nodeDisplayName,
                color = p.text,
                fontSize = PebbleFont.secondary,
                fontWeight = FontWeight.Medium,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1.4f),
            )
            Row(
                modifier = Modifier.weight(0.9f),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                TextButton(
                    onClick = { onInspectRef(node.fullRef) },
                    contentPadding = PaddingValues(horizontal = 4.dp, vertical = 0.dp),
                ) {
                    Text(
                        text = node.displayShortSha,
                        color = p.accent,
                        fontSize = PebbleFont.caption,
                        fontFamily = MonoFont,
                    )
                }
                IconButton(
                    onClick = { onCopySha(node.sha.ifBlank { node.displayShortSha }) },
                    modifier = Modifier.size(24.dp),
                ) {
                    Icon(
                        painter = painterResource(PebbleIcons.ContentPaste),
                        contentDescription = store.t("projectCopySha"),
                        tint = p.mute,
                        modifier = Modifier.size(14.dp),
                    )
                }
            }
            Text(
                text = delta.ifBlank { "-" },
                color = p.text2,
                fontSize = PebbleFont.caption,
                fontFamily = MonoFont,
                modifier = Modifier.weight(0.9f),
            )
            Row(
                modifier = Modifier.weight(1.0f),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                TagPill(store.t("projectStatus_${node.status}"), bg, fg)
                if (canDiff) {
                    TextButton(
                        onClick = { onCompareBaseline(baselineRef, node.fullRef) },
                        contentPadding = PaddingValues(horizontal = 6.dp, vertical = 0.dp),
                    ) {
                        Text(store.t("projectDiffTitle"), fontSize = PebbleFont.caption, color = p.accent)
                    }
                }
            }
        }
    } else {
        Column(
            modifier = Modifier.fillMaxWidth().padding(vertical = 4.dp),
            verticalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                Text(
                    text = nodeDisplayName,
                    color = p.text,
                    fontSize = PebbleFont.secondary,
                    fontWeight = FontWeight.Medium,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f),
                )
                if (delta.isNotBlank()) {
                    TagPill(delta, p.s1, p.text2)
                }
                TagPill(store.t("projectStatus_${node.status}"), bg, fg)
            }
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                verticalArrangement = Arrangement.Center,
            ) {
                TextButton(
                    onClick = { onInspectRef(node.fullRef) },
                    contentPadding = PaddingValues(horizontal = 6.dp, vertical = 0.dp),
                ) {
                    Text(
                        text = "${store.t("projectColHead")}: ${node.displayShortSha}",
                        color = p.accent,
                        fontSize = PebbleFont.caption,
                        fontFamily = MonoFont,
                    )
                }
                TextButton(
                    onClick = { onCopySha(node.sha.ifBlank { node.displayShortSha }) },
                    contentPadding = PaddingValues(horizontal = 6.dp, vertical = 0.dp),
                ) {
                    Text(store.t("projectCopySha"), color = p.text2, fontSize = PebbleFont.caption)
                }
                if (canDiff) {
                    TextButton(
                        onClick = { onCompareBaseline(baselineRef, node.fullRef) },
                        contentPadding = PaddingValues(horizontal = 6.dp, vertical = 0.dp),
                    ) {
                        Text(store.t("projectDiffTitle"), color = p.accent, fontSize = PebbleFont.caption)
                    }
                }
            }
        }
    }
}

@Composable
private fun ProjectMetaRow(
    label: String,
    value: String,
    copyDesc: String,
    mono: Boolean = false,
    showTopDivider: Boolean = false,
    onCopy: (() -> Unit)? = null,
) {
    val p = LocalPalette.current
    if (showTopDivider) CardDivider()
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .padding(horizontal = 14.dp, vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Text(
            text = label,
            color = p.text2,
            fontSize = PebbleFont.secondary,
            modifier = Modifier.weight(0.42f),
        )
        Text(
            text = value,
            color = p.text,
            fontSize = PebbleFont.secondary,
            fontFamily = if (mono) MonoFont else null,
            maxLines = 2,
            overflow = TextOverflow.Ellipsis,
            modifier = Modifier.weight(0.58f),
        )
        if (onCopy != null) {
            IconButton(
                onClick = onCopy,
                modifier = Modifier.size(28.dp),
            ) {
                Icon(
                    painter = painterResource(PebbleIcons.ContentPaste),
                    contentDescription = copyDesc,
                    tint = p.mute,
                    modifier = Modifier.size(16.dp),
                )
            }
        }
    }
}
