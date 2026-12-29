package ai.pebble.android.ui.settings

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Checkbox
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.RadioButton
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
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.VaultDedupGroup
import ai.pebble.android.data.VaultDedupMergeRequest
import ai.pebble.android.data.VaultDedupMergeResponse
import ai.pebble.android.data.VaultDedupPreviewRequest
import ai.pebble.android.data.VaultDedupPreviewResponse
import ai.pebble.android.data.VaultDedupScanResponse
import ai.pebble.android.data.VaultDuplicateDetectedPayload
import ai.pebble.android.data.VaultFieldDiff
import ai.pebble.android.data.VaultItemSummary
import ai.pebble.android.data.buildInitialFieldSelections
import ai.pebble.android.data.formatRefMigrationParts
import ai.pebble.android.data.formatVaultDedupError
import ai.pebble.android.data.formatVaultFieldLabel
import ai.pebble.android.data.formatVaultMatchReason
import ai.pebble.android.data.lockedProtectedWinnerId
import ai.pebble.android.data.pickDefaultWinnerId
import ai.pebble.android.ui.theme.LoadingContent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.StatusIndicator
import ai.pebble.android.ui.theme.StatusTextBanner
import ai.pebble.android.ui.theme.TagPill
import kotlinx.coroutines.launch

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
internal fun VaultDedupWizardSheet(
    store: PebbleStore,
    items: List<VaultItemSummary>,
    protectedItemIds: Map<String, String>,
    boundRefCounts: Map<String, Int>,
    onDismiss: () -> Unit,
    onToast: (String) -> Unit,
    onMutated: () -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)

    var scanning by remember { mutableStateOf(true) }
    var scanResult by remember { mutableStateOf<VaultDedupScanResponse?>(null) }
    var safePreview by remember { mutableStateOf<VaultDedupPreviewResponse?>(null) }
    var mergingAllSafe by remember { mutableStateOf(false) }
    var busyGroupId by remember { mutableStateOf<String?>(null) }
    var busyUnignoreKey by remember { mutableStateOf<String?>(null) }
    var showIgnored by remember { mutableStateOf(false) }
    var activeGroup by remember { mutableStateOf<VaultDedupGroup?>(null) }
    var confirmSafeAllOpen by remember { mutableStateOf(false) }
    var errMsg by remember { mutableStateOf("") }

    val itemTitleById = remember(items) { items.associate { it.id to it.title } }
    val translate: (String, Map<String, Any>) -> String = remember(store, store.langRevision) {
        { k, vars -> store.t(k, vars) }
    }

    fun notifyMergeToast(res: VaultDedupMergeResponse) {
        val refs = res.refMigrations.totalRefs
        val key = if (res.sshConfigSynced) "vaultDedupMergeSuccessSshToast" else "vaultDedupMergeSuccessToast"
        onToast(
            store.t(
                key,
                mapOf(
                    "groups" to res.mergedGroups,
                    "removed" to res.eliminatedItems,
                    "refs" to refs,
                ),
            ),
        )
    }

    fun runScan() {
        scope.launch {
            scanning = true
            errMsg = ""
            try {
                val scan = store.scanVaultDuplicates()
                scanResult = scan
                safePreview = if (scan.safeGroups.isNotEmpty()) {
                    runCatching {
                        store.previewVaultMerge(VaultDedupPreviewRequest(mode = "safe_all"))
                    }.getOrNull()
                } else {
                    null
                }
            } catch (err: Throwable) {
                errMsg = formatVaultDedupError(err, translate)
            } finally {
                scanning = false
            }
        }
    }

    LaunchedEffect(Unit) {
        runScan()
    }

    val safeGroups = scanResult?.safeGroups.orEmpty()
    val conflictGroups = scanResult?.conflictGroups.orEmpty()
    val ignoredPairs = scanResult?.ignoredPairs.orEmpty()
    val safeRefParts = remember(safePreview, store.langRevision) {
        formatRefMigrationParts(safePreview?.refMigrations, translate)
    }

    ModalBottomSheet(
        onDismissRequest = { if (!mergingAllSafe && activeGroup == null) onDismiss() },
        sheetState = sheetState,
        containerColor = p.card,
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .verticalScroll(rememberScrollState())
                .navigationBarsPadding()
                .padding(horizontal = 20.dp, vertical = 12.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(
                    text = store.t("vaultDedupTitle"),
                    color = p.text,
                    fontSize = PebbleFont.title,
                    fontWeight = FontWeight.Bold,
                    modifier = Modifier.weight(1f),
                )
                OutlinedButton(
                    onClick = { runScan() },
                    enabled = !scanning && !mergingAllSafe,
                ) {
                    LoadingContent(loading = scanning, color = p.text) {
                        Text(store.t("vaultDedupRescanBtn"), fontSize = PebbleFont.caption, color = p.text)
                    }
                }
            }

            if (errMsg.isNotEmpty()) {
                StatusTextBanner(text = errMsg, error = true)
            }

            when {
                scanning && scanResult == null -> {
                    Text(
                        text = store.t("vaultDedupScanning"),
                        color = p.mute,
                        fontSize = PebbleFont.secondary,
                    )
                }

                scanResult != null -> {
                    val summary = scanResult!!.summary
                    Text(
                        text = store.t(
                            "vaultDedupSummaryLine",
                            mapOf(
                                "scanned" to summary.totalScanned,
                                "safe" to summary.safeGroups,
                                "conflict" to summary.conflictGroups,
                                "reducible" to summary.reducibleItems,
                            ),
                        ),
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                    )

                    if (safeGroups.isEmpty() && conflictGroups.isEmpty()) {
                        Column(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(PebbleDimens.rowShape)
                                .background(p.s1)
                                .padding(14.dp),
                            verticalArrangement = Arrangement.spacedBy(4.dp),
                        ) {
                            Text(
                                text = store.t("vaultDedupEmptyTitle"),
                                color = p.text,
                                fontSize = PebbleFont.body,
                                fontWeight = FontWeight.SemiBold,
                            )
                            Text(
                                text = store.t("vaultDedupEmptyDesc"),
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                            )
                        }
                    }

                    if (safeGroups.isNotEmpty()) {
                        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                            Text(
                                text = store.t("vaultDedupSafeSectionTitle", mapOf("n" to safeGroups.size)),
                                color = p.text,
                                fontSize = PebbleFont.cardTitle,
                                fontWeight = FontWeight.SemiBold,
                            )
                            Text(
                                text = store.t("vaultDedupSafeSectionDesc"),
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                            )
                            safePreview?.let { prev ->
                                Column(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .clip(PebbleDimens.rowShape)
                                        .background(p.s1)
                                        .padding(12.dp),
                                    verticalArrangement = Arrangement.spacedBy(4.dp),
                                ) {
                                    Text(
                                        text = store.t(
                                            "vaultDedupSafePreviewLine",
                                            mapOf(
                                                "groups" to prev.totalMergedGroups,
                                                "removed" to prev.totalRemovedItems,
                                                "refs" to prev.refMigrations.totalRefs,
                                            ),
                                        ),
                                        color = p.text,
                                        fontSize = PebbleFont.secondary,
                                        fontWeight = FontWeight.Medium,
                                    )
                                    safeRefParts.forEach { part ->
                                        Text(
                                            text = "• $part",
                                            color = p.text2,
                                            fontSize = PebbleFont.caption,
                                        )
                                    }
                                }
                            }
                            Button(
                                onClick = { confirmSafeAllOpen = true },
                                enabled = !mergingAllSafe && !scanning,
                                colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                                modifier = Modifier.fillMaxWidth(),
                            ) {
                                LoadingContent(loading = mergingAllSafe, color = p.onAccent) {
                                    Text(
                                        text = if (mergingAllSafe) {
                                            store.t("vaultDedupMergingAllSafe")
                                        } else {
                                            store.t("vaultDedupMergeAllSafeBtn", mapOf("n" to safeGroups.size))
                                        },
                                        fontSize = PebbleFont.secondary,
                                        fontWeight = FontWeight.SemiBold,
                                    )
                                }
                            }
                            safeGroups.forEach { group ->
                                VaultDedupGroupCard(
                                    store = store,
                                    group = group,
                                    isSafe = true,
                                    boundRefCounts = boundRefCounts,
                                    busy = mergingAllSafe || busyGroupId == group.groupId,
                                    translate = translate,
                                    onCompare = { activeGroup = group },
                                    onIgnore = null,
                                )
                            }
                        }
                    }

                    if (conflictGroups.isNotEmpty()) {
                        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                            if (safeGroups.isNotEmpty()) HorizontalDivider(color = p.s2)
                            Text(
                                text = store.t("vaultDedupConflictSectionTitle", mapOf("n" to conflictGroups.size)),
                                color = p.text,
                                fontSize = PebbleFont.cardTitle,
                                fontWeight = FontWeight.SemiBold,
                            )
                            Text(
                                text = store.t("vaultDedupConflictSectionDesc"),
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                            )
                            conflictGroups.forEach { group ->
                                VaultDedupGroupCard(
                                    store = store,
                                    group = group,
                                    isSafe = false,
                                    boundRefCounts = boundRefCounts,
                                    busy = mergingAllSafe || busyGroupId == group.groupId,
                                    translate = translate,
                                    onCompare = { activeGroup = group },
                                    onIgnore = {
                                        if (busyGroupId != null) return@VaultDedupGroupCard
                                        busyGroupId = group.groupId
                                        errMsg = ""
                                        scope.launch {
                                            try {
                                                store.ignoreVaultDuplicateGroup(
                                                    itemIds = group.items.map { it.id },
                                                    matchKeyDigest = group.matchKeyDigest,
                                                )
                                                onToast(store.t("vaultDedupIgnoredToast"))
                                                runScan()
                                            } catch (err: Throwable) {
                                                errMsg = formatVaultDedupError(err, translate)
                                            } finally {
                                                busyGroupId = null
                                            }
                                        }
                                    },
                                )
                            }
                        }
                    }

                    if (ignoredPairs.isNotEmpty()) {
                        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                            HorizontalDivider(color = p.s2)
                            TextButton(
                                onClick = { showIgnored = !showIgnored },
                                modifier = Modifier.fillMaxWidth(),
                            ) {
                                Text(
                                    text = store.t("vaultDedupIgnoredSectionTitle", mapOf("n" to ignoredPairs.size)),
                                    color = p.text2,
                                    fontSize = PebbleFont.secondary,
                                    fontWeight = FontWeight.Medium,
                                    modifier = Modifier.weight(1f),
                                )
                                Icon(
                                    painter = painterResource(if (showIgnored) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore),
                                    contentDescription = null,
                                    tint = p.mute,
                                    modifier = Modifier.size(18.dp),
                                )
                            }
                            if (showIgnored) {
                                ignoredPairs.forEach { pair ->
                                    val key = "${pair.itemIdMin}:${pair.itemIdMax}"
                                    val nameA = itemTitleById[pair.itemIdMin] ?: pair.itemIdMin
                                    val nameB = itemTitleById[pair.itemIdMax] ?: pair.itemIdMax
                                    Row(
                                        modifier = Modifier
                                            .fillMaxWidth()
                                            .clip(PebbleDimens.rowShape)
                                            .background(p.s1)
                                            .padding(horizontal = 12.dp, vertical = 8.dp),
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                                    ) {
                                        Text(
                                            text = "$nameA / $nameB",
                                            color = p.text,
                                            fontSize = PebbleFont.secondary,
                                            maxLines = 2,
                                            overflow = TextOverflow.Ellipsis,
                                            modifier = Modifier.weight(1f),
                                        )
                                        OutlinedButton(
                                            onClick = {
                                                if (busyUnignoreKey != null) return@OutlinedButton
                                                busyUnignoreKey = key
                                                errMsg = ""
                                                scope.launch {
                                                    try {
                                                        store.unignoreVaultDuplicatePair(pair.itemIdMin, pair.itemIdMax)
                                                        onToast(store.t("vaultDedupUnignoredToast"))
                                                        runScan()
                                                    } catch (err: Throwable) {
                                                        errMsg = formatVaultDedupError(err, translate)
                                                    } finally {
                                                        busyUnignoreKey = null
                                                    }
                                                }
                                            },
                                            enabled = busyUnignoreKey != key,
                                            contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                                        ) {
                                            Text(store.t("vaultDedupUnignoreBtn"), fontSize = PebbleFont.caption, color = p.text)
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }

            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.End,
            ) {
                TextButton(onClick = onDismiss, enabled = !mergingAllSafe) {
                    Text(store.t("close"), color = p.text2, fontSize = PebbleFont.secondary)
                }
            }
            Spacer(Modifier.height(8.dp))
        }
    }

    if (confirmSafeAllOpen && safeGroups.isNotEmpty()) {
        val groupsCount = safePreview?.totalMergedGroups ?: safeGroups.size
        val removedCount = safePreview?.totalRemovedItems
            ?: safeGroups.sumOf { (it.items.size - 1).coerceAtLeast(0) }
        val refsCount = safePreview?.refMigrations?.totalRefs
            ?: safeGroups.sumOf { it.refMigrations?.totalRefs ?: 0 }
        AlertDialog(
            onDismissRequest = { if (!mergingAllSafe) confirmSafeAllOpen = false },
            containerColor = p.card,
            titleContentColor = p.text,
            textContentColor = p.text2,
            title = {
                Text(
                    text = store.t("vaultDedupSafeConfirmTitle"),
                    fontSize = PebbleFont.title,
                    fontWeight = FontWeight.Bold,
                )
            },
            text = {
                Text(
                    text = store.t(
                        "vaultDedupSafeConfirmBody",
                        mapOf(
                            "groups" to groupsCount,
                            "removed" to removedCount,
                            "refs" to refsCount,
                        ),
                    ),
                    fontSize = PebbleFont.body,
                )
            },
            confirmButton = {
                Button(
                    onClick = {
                        confirmSafeAllOpen = false
                        if (mergingAllSafe) return@Button
                        mergingAllSafe = true
                        errMsg = ""
                        scope.launch {
                            try {
                                val res = store.mergeVaultItems(VaultDedupMergeRequest(mode = "safe_all"))
                                notifyMergeToast(res)
                                onMutated()
                                runScan()
                            } catch (err: Throwable) {
                                errMsg = formatVaultDedupError(err, translate)
                            } finally {
                                mergingAllSafe = false
                            }
                        }
                    },
                    colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                ) {
                    Text(
                        text = store.t("vaultDedupMergeAllSafeBtn", mapOf("n" to groupsCount)),
                        fontWeight = FontWeight.SemiBold,
                    )
                }
            },
            dismissButton = {
                TextButton(onClick = { confirmSafeAllOpen = false }) {
                    Text(store.t("cancel"), color = p.text2)
                }
            },
        )
    }

    activeGroup?.let { grp ->
        VaultMergeCompareSheet(
            store = store,
            items = grp.items,
            recommendedWinnerId = grp.recommendedWinnerId,
            matchKeyDigest = grp.matchKeyDigest,
            canIgnore = grp.tier == "conflict",
            protectedItemIds = protectedItemIds,
            boundRefCounts = boundRefCounts,
            onDismiss = { activeGroup = null },
            onMerged = { res ->
                activeGroup = null
                notifyMergeToast(res)
                onMutated()
                runScan()
            },
            onIgnored = {
                activeGroup = null
                onToast(store.t("vaultDedupIgnoredToast"))
                runScan()
            },
        )
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun VaultDedupGroupCard(
    store: PebbleStore,
    group: VaultDedupGroup,
    isSafe: Boolean,
    boundRefCounts: Map<String, Int>,
    busy: Boolean,
    translate: (String, Map<String, Any>) -> String,
    onCompare: () -> Unit,
    onIgnore: (() -> Unit)?,
) {
    val p = LocalPalette.current
    val tierLabel = when (group.tier) {
        "safe_identical" -> store.t("vaultDedupTierIdentical")
        "safe_enrichable" -> store.t("vaultDedupTierEnrichable")
        else -> store.t("vaultDedupTierConflict")
    }
    val diffFields = if (isSafe) group.enrichableFields else group.conflictFields
    val refsCount = group.refMigrations?.totalRefs ?: 0
    val isProtected = group.protectedItemIds.isNotEmpty()
    val metaParts = buildList {
        add(formatVaultMatchReason(group.matchReason, translate))
        if (diffFields.isNotEmpty()) {
            add(diffFields.joinToString(", ") { formatVaultFieldLabel(it, translate) })
        }
        if (refsCount > 0) {
            add(store.t("vaultBoundRefsCount", mapOf("n" to refsCount)))
        }
    }

    Surface(
        color = p.s1,
        shape = PebbleDimens.rowShape,
        modifier = Modifier.fillMaxWidth(),
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(12.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                Text(
                    text = group.items.joinToString(" / ") { it.title },
                    color = p.text,
                    fontSize = PebbleFont.body,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f),
                )
                StatusIndicator(
                    text = tierLabel,
                    color = if (isSafe) p.sageInk else p.busyInk,
                    showDot = true,
                )
            }

            if (isProtected) {
                TagPill(
                    text = store.t("vaultSystemManagedBadge"),
                    bg = p.quotaWarn,
                    fg = p.quotaWarnInk,
                )
            }

            if (metaParts.isNotEmpty()) {
                Text(
                    text = metaParts.joinToString(" · "),
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                )
            }

            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                group.items.forEach { it ->
                    val itemRefs = group.refUsageByItemId[it.id] ?: boundRefCounts[it.id] ?: 0
                    val sub = buildList {
                        val u = it.username?.takeIf { s -> s.isNotBlank() } ?: it.subtitle?.takeIf { s -> s.isNotBlank() }
                        if (!u.isNullOrBlank()) add(u)
                        it.targetNodeId?.takeIf { s -> s.isNotBlank() }?.let(::add)
                        if (itemRefs > 0) add(store.t("vaultBoundRefsCount", mapOf("n" to itemRefs)))
                    }.joinToString(" · ")
                    Surface(
                        color = p.card,
                        shape = PebbleDimens.rowShape,
                    ) {
                        Column(
                            modifier = Modifier.padding(horizontal = 8.dp, vertical = 5.dp),
                            verticalArrangement = Arrangement.spacedBy(1.dp),
                        ) {
                            Text(
                                text = it.title,
                                color = p.text,
                                fontSize = PebbleFont.caption,
                                fontWeight = FontWeight.SemiBold,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                            if (sub.isNotEmpty()) {
                                Text(
                                    text = sub,
                                    color = p.mute,
                                    fontSize = PebbleFont.caption,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                        }
                    }
                }
            }

            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                if (isSafe) {
                    OutlinedButton(
                        onClick = onCompare,
                        enabled = !busy,
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                    ) {
                        Text(store.t("vaultDedupInspectBtn"), fontSize = PebbleFont.caption, color = p.text)
                    }
                } else {
                    FilledTonalButton(
                        onClick = onCompare,
                        enabled = !busy,
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                    ) {
                        Text(store.t("vaultDedupCompareMergeBtn"), fontSize = PebbleFont.caption)
                    }
                    if (onIgnore != null) {
                        OutlinedButton(
                            onClick = onIgnore,
                            enabled = !busy,
                            contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                        ) {
                            Text(store.t("vaultDedupIgnoreBtn"), fontSize = PebbleFont.caption, color = p.text2)
                        }
                    }
                }
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
internal fun VaultMergeCompareSheet(
    store: PebbleStore,
    items: List<VaultItemSummary>,
    recommendedWinnerId: String? = null,
    matchKeyDigest: String? = null,
    canIgnore: Boolean = false,
    protectedItemIds: Map<String, String>,
    boundRefCounts: Map<String, Int>,
    onDismiss: () -> Unit,
    onMerged: (VaultDedupMergeResponse) -> Unit,
    onIgnored: (() -> Unit)? = null,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)

    val itemIds = remember(items) { items.map { it.id } }
    val itemIdsKey = remember(itemIds) { itemIds.joinToString(",") }
    val lockedWinner = remember(items, protectedItemIds) {
        lockedProtectedWinnerId(items, protectedItemIds)
    }
    val translate: (String, Map<String, Any>) -> String = remember(store, store.langRevision) {
        { k, vars -> store.t(k, vars) }
    }

    var winnerId by remember(itemIdsKey, recommendedWinnerId) {
        mutableStateOf(pickDefaultWinnerId(items, recommendedWinnerId, protectedItemIds, boundRefCounts))
    }
    var fieldSelections by remember(itemIdsKey) { mutableStateOf<Map<String, String>>(emptyMap()) }
    var seededDefaults by remember(itemIdsKey) { mutableStateOf(false) }
    var revealSecrets by remember(itemIdsKey) { mutableStateOf(false) }
    var confirmSameSlot by remember(itemIdsKey) { mutableStateOf(false) }
    var preview by remember(itemIdsKey) { mutableStateOf<VaultDedupPreviewResponse?>(null) }
    var loading by remember(itemIdsKey) { mutableStateOf(false) }
    var merging by remember(itemIdsKey) { mutableStateOf(false) }
    var ignoring by remember(itemIdsKey) { mutableStateOf(false) }
    var errMsg by remember(itemIdsKey) { mutableStateOf("") }

    LaunchedEffect(itemIdsKey, winnerId, lockedWinner, fieldSelections, revealSecrets, confirmSameSlot) {
        if (itemIds.size < 2) return@LaunchedEffect
        loading = true
        errMsg = ""
        try {
            val res = store.previewVaultMerge(
                VaultDedupPreviewRequest(
                    mode = "manual",
                    itemIds = itemIds,
                    winnerId = lockedWinner.ifBlank { winnerId }.ifBlank { null },
                    fieldSelections = fieldSelections.takeIf { it.isNotEmpty() },
                    revealSecrets = revealSecrets,
                    confirmSystemManagedSameSlot = confirmSameSlot,
                ),
            )
            preview = res
            val firstPlan = res.groups.firstOrNull()
            if (!seededDefaults && firstPlan != null && firstPlan.fieldDiffs.isNotEmpty()) {
                val defaults = buildInitialFieldSelections(firstPlan.fieldDiffs)
                seededDefaults = true
                if (defaults.isNotEmpty()) {
                    fieldSelections = defaults + fieldSelections
                }
            }
        } catch (err: Throwable) {
            errMsg = formatVaultDedupError(err, translate)
        } finally {
            loading = false
        }
    }

    val plan = preview?.groups?.firstOrNull()
    val fieldDiffs: List<VaultFieldDiff> = plan?.fieldDiffs.orEmpty()
    val hasSensitiveDiff = remember(fieldDiffs) { fieldDiffs.any { it.sensitive } }
    val conflictDiffs = remember(fieldDiffs) { fieldDiffs.filter { it.conflict } }
    val needsSameSlotConfirm = remember(preview) {
        preview?.warnings?.any { it.code == "system_managed_same_slot" } == true
    }
    val unresolvedConflictCount = remember(conflictDiffs, fieldSelections) {
        conflictDiffs.count { fd -> fieldSelections[fd.field].isNullOrBlank() }
    }
    val effectiveWinnerId = lockedWinner.ifBlank { plan?.winnerId.orEmpty().ifBlank { winnerId } }
    val refParts = remember(plan, store.langRevision) {
        formatRefMigrationParts(plan?.refMigrations, translate)
    }

    val canSubmit = !loading &&
        !merging &&
        !ignoring &&
        plan != null &&
        unresolvedConflictCount == 0 &&
        (!needsSameSlotConfirm || confirmSameSlot)

    ModalBottomSheet(
        onDismissRequest = { if (!merging && !ignoring) onDismiss() },
        sheetState = sheetState,
        containerColor = p.card,
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .verticalScroll(rememberScrollState())
                .navigationBarsPadding()
                .padding(horizontal = 20.dp, vertical = 12.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Text(
                text = store.t("vaultMergeTitle"),
                color = p.text,
                fontSize = PebbleFont.title,
                fontWeight = FontWeight.Bold,
            )

            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(
                    text = store.t("vaultMergeKeepLabel"),
                    color = p.text,
                    fontSize = PebbleFont.cardTitle,
                    fontWeight = FontWeight.SemiBold,
                    modifier = Modifier.weight(1f),
                )
                if (hasSensitiveDiff) {
                    OutlinedButton(
                        onClick = { revealSecrets = !revealSecrets },
                        enabled = !loading && !merging,
                        contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                    ) {
                        Text(
                            text = store.t(if (revealSecrets) "vaultMergeHideSecrets" else "vaultMergeRevealSecrets"),
                            fontSize = PebbleFont.caption,
                            color = p.text,
                        )
                    }
                }
            }

            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .selectableGroup(),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                items.forEach { it ->
                    val isSelected = effectiveWinnerId == it.id
                    val isProtected = !protectedItemIds[it.id].isNullOrBlank()
                    val isEnabled = !(lockedWinner.isNotBlank() && lockedWinner != it.id) && !merging
                    val refs = boundRefCounts[it.id] ?: 0
                    val subParts = buildList {
                        it.subtitle?.takeIf { s -> s.isNotBlank() }?.let(::add)
                        it.targetNodeId?.takeIf { s -> s.isNotBlank() }?.let(::add)
                        if (refs > 0) add(store.t("vaultBoundRefsCount", mapOf("n" to refs)))
                    }
                    Surface(
                        color = if (isSelected) p.sel else p.s1,
                        shape = PebbleDimens.rowShape,
                        border = if (isSelected) BorderStroke(1.dp, p.accent) else null,
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .heightIn(min = 48.dp)
                                .selectable(
                                    selected = isSelected,
                                    enabled = isEnabled,
                                    role = Role.RadioButton,
                                    onClick = { winnerId = it.id },
                                )
                                .padding(horizontal = 12.dp, vertical = 8.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            RadioButton(
                                selected = isSelected,
                                onClick = null,
                                enabled = isEnabled,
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
                                        text = it.title,
                                        color = if (isEnabled) p.text else p.mute,
                                        fontSize = PebbleFont.body,
                                        fontWeight = FontWeight.SemiBold,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                        modifier = Modifier.weight(1f, fill = false),
                                    )
                                    if (isProtected) {
                                        TagPill(
                                            text = store.t("vaultSystemManagedBadge"),
                                            bg = p.quotaWarn,
                                            fg = p.quotaWarnInk,
                                        )
                                    }
                                }
                                if (subParts.isNotEmpty()) {
                                    Text(
                                        text = subParts.joinToString(" · "),
                                        color = p.mute,
                                        fontSize = PebbleFont.caption,
                                        maxLines = 2,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                            }
                        }
                    }
                }
            }

            if (lockedWinner.isNotBlank()) {
                Text(
                    text = store.t("vaultMergeKeepLockedHint"),
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                )
            }

            HorizontalDivider(color = p.s2)

            when {
                loading && plan == null -> {
                    Text(text = store.t("loading"), color = p.mute, fontSize = PebbleFont.secondary)
                }

                fieldDiffs.isEmpty() -> {
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(PebbleDimens.rowShape)
                            .background(p.s1)
                            .padding(12.dp),
                    ) {
                        Text(
                            text = store.t("vaultMergeNoDiffHint"),
                            color = p.text2,
                            fontSize = PebbleFont.caption,
                        )
                    }
                }

                else -> {
                    Text(
                        text = store.t("vaultMergeDiffOnlyHint"),
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                    )
                    if (conflictDiffs.isNotEmpty()) {
                        FlowRow(
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                            verticalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            items.forEach { src ->
                                OutlinedButton(
                                    onClick = {
                                        val next = fieldSelections.toMutableMap()
                                        for (fd in conflictDiffs) {
                                            if (fd.valuesByItemId.containsKey(src.id)) {
                                                next[fd.field] = src.id
                                            }
                                        }
                                        fieldSelections = next
                                    },
                                    enabled = !merging,
                                    contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                                ) {
                                    Text(
                                        text = store.t("vaultMergeKeepAllFrom", mapOf("title" to src.title)),
                                        fontSize = PebbleFont.caption,
                                        color = p.text,
                                    )
                                }
                            }
                        }
                    }

                    fieldDiffs.forEach { fd ->
                        val selectedSource = fieldSelections[fd.field].orEmpty()
                        val isUnresolved = fd.conflict && selectedSource.isBlank()
                        Surface(
                            color = p.s1,
                            shape = PebbleDimens.rowShape,
                            border = if (isUnresolved) BorderStroke(1.dp, p.busyInk) else null,
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Column(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .padding(12.dp),
                                verticalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    Text(
                                        text = formatVaultFieldLabel(fd.field, translate),
                                        color = p.text,
                                        fontSize = PebbleFont.secondary,
                                        fontWeight = FontWeight.SemiBold,
                                        modifier = Modifier.weight(1f),
                                    )
                                    StatusIndicator(
                                        text = store.t(if (fd.conflict) "vaultMergeFieldConflict" else "vaultMergeFieldEnrich"),
                                        color = if (fd.conflict && isUnresolved) p.busyInk else p.sageInk,
                                        showDot = true,
                                    )
                                }

                                Column(
                                    modifier = if (fd.conflict) Modifier.fillMaxWidth().selectableGroup() else Modifier.fillMaxWidth(),
                                    verticalArrangement = Arrangement.spacedBy(6.dp),
                                ) {
                                    items.forEach { it ->
                                        val rawVal = fd.valuesByItemId[it.id].orEmpty()
                                        val isEmpty = rawVal.trim().isEmpty()
                                        val displayVal = if (isEmpty) store.t("vaultMergeEmptyVal") else rawVal
                                        if (fd.conflict) {
                                            val picked = selectedSource == it.id
                                            Surface(
                                                color = if (picked) p.sel else p.card,
                                                shape = PebbleDimens.rowShape,
                                                border = if (picked) BorderStroke(1.dp, p.accent) else null,
                                                modifier = Modifier.fillMaxWidth(),
                                            ) {
                                                Row(
                                                    modifier = Modifier
                                                        .fillMaxWidth()
                                                        .heightIn(min = 48.dp)
                                                        .selectable(
                                                            selected = picked,
                                                            enabled = !merging,
                                                            role = Role.RadioButton,
                                                            onClick = {
                                                                fieldSelections = fieldSelections + (fd.field to it.id)
                                                            },
                                                        )
                                                        .padding(horizontal = 10.dp, vertical = 6.dp),
                                                    verticalAlignment = Alignment.CenterVertically,
                                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                                ) {
                                                    RadioButton(
                                                        selected = picked,
                                                        onClick = null,
                                                        enabled = !merging,
                                                    )
                                                    Column(
                                                        modifier = Modifier.weight(1f),
                                                        verticalArrangement = Arrangement.spacedBy(2.dp),
                                                    ) {
                                                        Text(
                                                            text = it.title,
                                                            color = p.mute,
                                                            fontSize = PebbleFont.caption,
                                                            fontWeight = FontWeight.Medium,
                                                        )
                                                        Text(
                                                            text = displayVal,
                                                            color = if (isEmpty) p.mute else p.text,
                                                            fontSize = PebbleFont.caption,
                                                            fontFamily = MonoFont,
                                                            maxLines = 4,
                                                            overflow = TextOverflow.Ellipsis,
                                                        )
                                                    }
                                                }
                                            }
                                        } else {
                                            Surface(
                                                color = p.card,
                                                shape = PebbleDimens.rowShape,
                                                modifier = Modifier.fillMaxWidth(),
                                            ) {
                                                Column(
                                                    modifier = Modifier
                                                        .fillMaxWidth()
                                                        .padding(horizontal = 10.dp, vertical = 6.dp),
                                                    verticalArrangement = Arrangement.spacedBy(2.dp),
                                                ) {
                                                    Text(
                                                        text = it.title,
                                                        color = p.mute,
                                                        fontSize = PebbleFont.caption,
                                                        fontWeight = FontWeight.Medium,
                                                    )
                                                    Text(
                                                        text = displayVal,
                                                        color = if (isEmpty) p.mute else p.text,
                                                        fontSize = PebbleFont.caption,
                                                        fontFamily = MonoFont,
                                                        maxLines = 4,
                                                        overflow = TextOverflow.Ellipsis,
                                                    )
                                                }
                                            }
                                        }
                                    }
                                }

                                if (!fd.conflict && !fd.mergedPreview.isNullOrBlank()) {
                                    Text(
                                        text = store.t("vaultMergeAutoResult", mapOf("value" to fd.mergedPreview)),
                                        color = p.text2,
                                        fontSize = PebbleFont.caption,
                                    )
                                }
                            }
                        }
                    }
                }
            }

            if (plan != null) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(PebbleDimens.rowShape)
                        .background(p.s1)
                        .padding(12.dp),
                    verticalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    Text(
                        text = store.t("vaultRefMigrateTitle", mapOf("n" to plan.refMigrations.totalRefs)),
                        color = p.text,
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.SemiBold,
                    )
                    if (refParts.isNotEmpty()) {
                        refParts.forEach { part ->
                            Text(text = "• $part", color = p.text2, fontSize = PebbleFont.caption)
                        }
                    } else {
                        Text(text = store.t("vaultRefMigrateNone"), color = p.mute, fontSize = PebbleFont.caption)
                    }
                    if (plan.kind == "ssh_key") {
                        Text(text = store.t("vaultRefMigrateSshSync"), color = p.mute, fontSize = PebbleFont.caption)
                    }
                }
            }

            if (needsSameSlotConfirm) {
                Surface(
                    color = p.quotaWarn,
                    shape = PebbleDimens.rowShape,
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(12.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        preview?.warnings.orEmpty().forEach { w ->
                            if (w.message.isNotBlank()) {
                                Text(
                                    text = w.message,
                                    color = p.quotaWarnInk,
                                    fontSize = PebbleFont.caption,
                                )
                            }
                        }
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Checkbox(
                                checked = confirmSameSlot,
                                onCheckedChange = { confirmSameSlot = it },
                                enabled = !merging,
                            )
                            Text(
                                text = store.t("vaultMergeConfirmSameSlot"),
                                color = p.quotaWarnInk,
                                fontSize = PebbleFont.caption,
                                modifier = Modifier.weight(1f),
                            )
                        }
                    }
                }
            }

            if (unresolvedConflictCount > 0) {
                Text(
                    text = store.t("vaultMergeUnresolvedHint"),
                    color = p.busyInk,
                    fontSize = PebbleFont.caption,
                )
            }

            if (errMsg.isNotEmpty()) {
                StatusTextBanner(text = errMsg, error = true)
            }

            FlowRow(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                if (canIgnore) {
                    OutlinedButton(
                        onClick = {
                            if (merging || ignoring) return@OutlinedButton
                            ignoring = true
                            errMsg = ""
                            scope.launch {
                                try {
                                    store.ignoreVaultDuplicateGroup(itemIds, matchKeyDigest)
                                    onIgnored?.invoke()
                                } catch (err: Throwable) {
                                    errMsg = formatVaultDedupError(err, translate)
                                } finally {
                                    ignoring = false
                                }
                            }
                        },
                        enabled = !merging && !ignoring,
                    ) {
                        Text(store.t("vaultDedupIgnoreBtn"), fontSize = PebbleFont.secondary, color = p.text2)
                    }
                }
                TextButton(onClick = onDismiss, enabled = !merging && !ignoring) {
                    Text(store.t("cancel"), color = p.text2, fontSize = PebbleFont.secondary)
                }
                Button(
                    onClick = {
                        if (!canSubmit) return@Button
                        merging = true
                        errMsg = ""
                        scope.launch {
                            try {
                                val res = store.mergeVaultItems(
                                    VaultDedupMergeRequest(
                                        mode = "manual",
                                        itemIds = itemIds,
                                        winnerId = effectiveWinnerId.ifBlank { null },
                                        fieldSelections = fieldSelections.takeIf { it.isNotEmpty() },
                                        confirmSystemManagedSameSlot = if (confirmSameSlot) true else null,
                                    ),
                                )
                                onMerged(res)
                            } catch (err: Throwable) {
                                errMsg = formatVaultDedupError(err, translate)
                            } finally {
                                merging = false
                            }
                        }
                    },
                    enabled = canSubmit,
                    colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                ) {
                    LoadingContent(loading = merging, color = p.onAccent) {
                        Text(
                            text = store.t(if (merging) "vaultMergeApplying" else "vaultMergeApplyBtn"),
                            fontSize = PebbleFont.secondary,
                            fontWeight = FontWeight.SemiBold,
                        )
                    }
                }
            }
            Spacer(Modifier.height(8.dp))
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun VaultPreWriteDuplicateCard(
    store: PebbleStore,
    conflict: VaultDuplicateDetectedPayload,
    busy: Boolean,
    onAction: (mode: String, targetId: String?) -> Unit,
    modifier: Modifier = Modifier,
) {
    val top = conflict.candidates.firstOrNull() ?: return
    val p = LocalPalette.current
    val translate: (String, Map<String, Any>) -> String = remember(store, store.langRevision) {
        { k, vars -> store.t(k, vars) }
    }
    val metaLine = remember(top, store.langRevision) {
        buildList {
            add(formatVaultMatchReason(top.matchReason, translate))
            top.existing.subtitle?.takeIf { it.isNotBlank() }?.let(::add)
            if (top.conflictFields.isNotEmpty()) {
                add(top.conflictFields.joinToString(", ") { formatVaultFieldLabel(it, translate) })
            }
        }.joinToString(" · ")
    }
    val recommendMerge = conflict.recommendedAction == "merge_enrich"

    Surface(
        color = p.s1,
        shape = PebbleDimens.rowShape,
        border = BorderStroke(1.dp, p.busyInk),
        modifier = modifier.fillMaxWidth(),
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(12.dp),
            verticalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            Text(
                text = store.t("vaultPreWriteDupTitle"),
                color = p.text,
                fontSize = PebbleFont.secondary,
                fontWeight = FontWeight.SemiBold,
            )
            Text(
                text = store.t("vaultPreWriteDupDesc", mapOf("title" to top.existing.title)),
                color = p.text2,
                fontSize = PebbleFont.caption,
            )
            if (metaLine.isNotEmpty()) {
                Text(
                    text = metaLine,
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                )
            }
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                if (!recommendMerge) {
                    Button(
                        onClick = { onAction("overwrite", top.existing.id) },
                        enabled = !busy,
                        colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                    ) {
                        Text(store.t("vaultPreWriteActionOverwrite"), fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold)
                    }
                    OutlinedButton(
                        onClick = { onAction("merge_enrich", top.existing.id) },
                        enabled = !busy,
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                    ) {
                        Text(store.t("vaultPreWriteActionMergeEnrich"), fontSize = PebbleFont.caption, color = p.text)
                    }
                } else {
                    OutlinedButton(
                        onClick = { onAction("overwrite", top.existing.id) },
                        enabled = !busy,
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                    ) {
                        Text(store.t("vaultPreWriteActionOverwrite"), fontSize = PebbleFont.caption, color = p.text)
                    }
                    Button(
                        onClick = { onAction("merge_enrich", top.existing.id) },
                        enabled = !busy,
                        colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                    ) {
                        Text(store.t("vaultPreWriteActionMergeEnrich"), fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold)
                    }
                }
                OutlinedButton(
                    onClick = { onAction("create_new", null) },
                    enabled = !busy,
                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                ) {
                    Text(store.t("vaultPreWriteActionCreateNew"), fontSize = PebbleFont.caption, color = p.text2)
                }
            }
        }
    }
}
