package ai.pebble.android.ui.settings

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.FilterChip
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
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.VaultFieldDiff
import ai.pebble.android.data.VaultResolveConflictRequest
import ai.pebble.android.data.VaultSyncConflict
import ai.pebble.android.data.formatVaultFieldLabel
import ai.pebble.android.ui.theme.LoadingContent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.StatusTextBanner
import ai.pebble.android.ui.theme.pebbleFieldColors
import kotlinx.coroutines.launch

private fun conflictValueForSide(diff: VaultFieldDiff, side: String, revision: String): String {
    val map = diff.valuesByItemId
    map[side]?.let { return it }
    if (revision.isNotBlank()) {
        map[revision]?.let { return it }
    }
    return ""
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
internal fun VaultSyncConflictsSheet(
    store: PebbleStore,
    initialConflicts: List<VaultSyncConflict>,
    onDismiss: () -> Unit,
    onResolvedToast: (String) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)

    var conflicts by remember { mutableStateOf(initialConflicts) }
    var selectedId by remember { mutableStateOf(initialConflicts.firstOrNull()?.conflictId.orEmpty()) }
    var revealSecrets by remember { mutableStateOf(false) }
    var loading by remember { mutableStateOf(false) }
    var resolving by remember { mutableStateOf(false) }
    var errorMessage by remember { mutableStateOf("") }
    var copyTitle by remember { mutableStateOf("") }
    val fieldChoices = remember { mutableStateMapOf<String, String>() }

    val activeConflict = conflicts.firstOrNull { it.conflictId == selectedId } ?: conflicts.firstOrNull()

    fun seedChoices(c: VaultSyncConflict?) {
        fieldChoices.clear()
        copyTitle = ""
        if (c == null) return
        for (diff in c.fieldDiffs) {
            fieldChoices[diff.field] = if (diff.defaultSource == "remote") "remote" else "local"
        }
    }

    suspend fun reload(reveal: Boolean) {
        loading = true
        errorMessage = ""
        try {
            val list = store.listVaultConflicts(reveal = reveal)
            conflicts = list
            if (list.none { it.conflictId == selectedId }) {
                selectedId = list.firstOrNull()?.conflictId.orEmpty()
            }
            val current = list.firstOrNull { it.conflictId == selectedId } ?: list.firstOrNull()
            seedChoices(current)
        } catch (err: Throwable) {
            errorMessage = err.message ?: store.t("vaultSyncConflictsTitle")
        } finally {
            loading = false
        }
    }

    LaunchedEffect(revealSecrets) {
        reload(revealSecrets)
    }

    LaunchedEffect(activeConflict?.conflictId) {
        seedChoices(activeConflict)
    }

    fun resolveConflict(strategy: String) {
        val current = activeConflict ?: return
        if (resolving) return
        scope.launch {
            resolving = true
            errorMessage = ""
            try {
                val trimmedCopy = copyTitle.trim()
                val req = VaultResolveConflictRequest(
                    strategy = strategy,
                    fieldSelections = if (strategy == "merge_fields") fieldChoices.toMap() else null,
                    copyTitle = if (strategy == "save_as_copy" && trimmedCopy.isNotEmpty()) trimmedCopy else null,
                )
                store.resolveVaultConflict(current.conflictId, req)
                onResolvedToast(store.t("vaultConflictResolvedToast"))
                val remaining = runCatching { store.listVaultConflicts(reveal = revealSecrets) }.getOrDefault(emptyList())
                conflicts = remaining
                if (remaining.isEmpty()) {
                    onDismiss()
                } else {
                    selectedId = remaining.first().conflictId
                    seedChoices(remaining.first())
                }
            } catch (err: Throwable) {
                errorMessage = err.message ?: store.t("vaultSyncConflictsTitle")
            } finally {
                resolving = false
            }
        }
    }

    ModalBottomSheet(
        onDismissRequest = { if (!resolving) onDismiss() },
        sheetState = sheetState,
        containerColor = p.card,
        contentWindowInsets = { WindowInsets(0, 0, 0, 0) },
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .navigationBarsPadding()
                .imePadding()
                .padding(horizontal = 16.dp, vertical = 8.dp)
                .verticalScroll(rememberScrollState()),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(
                    text = store.t("vaultSyncConflictsTitle"),
                    color = p.text,
                    fontSize = PebbleFont.title,
                    fontWeight = FontWeight.SemiBold,
                    modifier = Modifier.weight(1f),
                )
                OutlinedButton(
                    onClick = { revealSecrets = !revealSecrets },
                    enabled = !loading && !resolving,
                ) {
                    Text(
                        text = store.t(if (revealSecrets) "vaultConflictHideSecrets" else "vaultConflictRevealSecrets"),
                        fontSize = PebbleFont.caption,
                        color = p.text,
                    )
                }
                TextButton(
                    onClick = { if (!resolving) onDismiss() },
                    enabled = !resolving,
                ) {
                    Text(store.t("close"), fontSize = PebbleFont.secondary, color = p.text2)
                }
            }

            if (errorMessage.isNotBlank()) {
                StatusTextBanner(text = errorMessage, error = true)
            }

            if (loading && conflicts.isEmpty()) {
                LoadingContent(loading = true, color = p.accent) {
                    Text(store.t("loading"), color = p.mute, fontSize = PebbleFont.secondary)
                }
            } else if (activeConflict == null) {
                Text(
                    text = store.t("vaultSyncConflictsEmpty"),
                    color = p.mute,
                    fontSize = PebbleFont.secondary,
                )
            } else {
                if (conflicts.size > 1) {
                    FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        for (c in conflicts) {
                            FilterChip(
                                selected = c.conflictId == activeConflict.conflictId,
                                onClick = { selectedId = c.conflictId },
                                label = { Text(c.title.ifBlank { c.itemId }, fontSize = PebbleFont.caption, maxLines = 1, overflow = TextOverflow.Ellipsis) },
                            )
                        }
                    }
                }

                val localHost = activeConflict.localVersion.originHost?.trim().orEmpty().ifEmpty { store.t("vaultConflictLocalVersion") }
                val remoteHost = activeConflict.remoteVersion.originHost?.trim().orEmpty().ifEmpty { store.t("vaultConflictRemoteVersion") }
                val canMerge = !activeConflict.localVersion.isDeleted && !activeConflict.remoteVersion.isDeleted && activeConflict.fieldDiffs.isNotEmpty()
                val canCopy = !activeConflict.localVersion.isDeleted && !activeConflict.remoteVersion.isDeleted

                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(PebbleDimens.rowShape)
                        .background(p.s1)
                        .padding(12.dp),
                    verticalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    Text(
                        text = activeConflict.title.ifBlank { activeConflict.itemId },
                        color = p.text,
                        fontSize = PebbleFont.cardTitle,
                        fontWeight = FontWeight.SemiBold,
                    )
                    Text(
                        text = "${store.t("vaultConflictLocalVersion")}: $localHost · ${store.t("vaultConflictUpdatedAt", mapOf("time" to activeConflict.localVersion.updatedAt))}",
                        color = p.text2,
                        fontSize = PebbleFont.caption,
                    )
                    Text(
                        text = "${store.t("vaultConflictRemoteVersion")}: $remoteHost · ${store.t("vaultConflictUpdatedAt", mapOf("time" to activeConflict.remoteVersion.updatedAt))}",
                        color = p.text2,
                        fontSize = PebbleFont.caption,
                    )
                }

                Text(
                    text = store.t("vaultConflictDiffFields"),
                    color = p.text,
                    fontSize = PebbleFont.secondary,
                    fontWeight = FontWeight.SemiBold,
                )

                if (activeConflict.fieldDiffs.isEmpty()) {
                    Text(store.t("vaultConflictNoDiffs"), color = p.mute, fontSize = PebbleFont.secondary)
                } else {
                    for (diff in activeConflict.fieldDiffs) {
                        val lVal = conflictValueForSide(diff, "local", activeConflict.localVersion.revision)
                        val rVal = conflictValueForSide(diff, "remote", activeConflict.remoteVersion.revision)
                        val picked = fieldChoices[diff.field] ?: "local"
                        Column(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(PebbleDimens.rowShape)
                                .background(p.s1)
                                .padding(10.dp)
                                .selectableGroup(),
                            verticalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            Text(
                                text = formatVaultFieldLabel(diff.field) { k, vars -> store.t(k, vars) },
                                color = if (diff.conflict) p.busyInk else p.text,
                                fontSize = PebbleFont.caption,
                                fontWeight = FontWeight.SemiBold,
                            )
                            Surface(
                                color = if (picked == "local") p.sel else p.card,
                                shape = PebbleDimens.rowShape,
                                border = BorderStroke(1.dp, if (picked == "local") p.accent else p.s2),
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .heightIn(min = 48.dp)
                                    .selectable(
                                        selected = picked == "local",
                                        enabled = canMerge && !resolving,
                                        role = Role.RadioButton,
                                        onClick = { fieldChoices[diff.field] = "local" },
                                    ),
                            ) {
                                Column(modifier = Modifier.padding(10.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                    Text(store.t("vaultConflictLocalVersion"), color = p.text2, fontSize = PebbleFont.caption, fontWeight = FontWeight.Medium)
                                    Text(lVal.ifEmpty { "—" }, color = p.text, fontSize = PebbleFont.caption, fontFamily = MonoFont)
                                }
                            }
                            Surface(
                                color = if (picked == "remote") p.sel else p.card,
                                shape = PebbleDimens.rowShape,
                                border = BorderStroke(1.dp, if (picked == "remote") p.accent else p.s2),
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .heightIn(min = 48.dp)
                                    .selectable(
                                        selected = picked == "remote",
                                        enabled = canMerge && !resolving,
                                        role = Role.RadioButton,
                                        onClick = { fieldChoices[diff.field] = "remote" },
                                    ),
                            ) {
                                Column(modifier = Modifier.padding(10.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                    Text(store.t("vaultConflictRemoteVersion"), color = p.text2, fontSize = PebbleFont.caption, fontWeight = FontWeight.Medium)
                                    Text(rVal.ifEmpty { "—" }, color = p.text, fontSize = PebbleFont.caption, fontFamily = MonoFont)
                                }
                            }
                        }
                    }
                }

                if (canCopy) {
                    OutlinedTextField(
                        value = copyTitle,
                        onValueChange = { copyTitle = it },
                        label = { Text(store.t("vaultConflictCopyTitleLabel"), fontSize = PebbleFont.caption) },
                        singleLine = true,
                        enabled = !resolving,
                        colors = pebbleFieldColors(),
                        modifier = Modifier.fillMaxWidth(),
                    )
                }

                FlowRow(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    OutlinedButton(
                        onClick = { resolveConflict("keep_local") },
                        enabled = !resolving,
                    ) { Text(store.t("vaultConflictKeepLocal"), fontSize = PebbleFont.secondary, color = p.text) }

                    OutlinedButton(
                        onClick = { resolveConflict("keep_remote") },
                        enabled = !resolving,
                    ) { Text(store.t("vaultConflictKeepRemote"), fontSize = PebbleFont.secondary, color = p.text) }

                    if (canMerge) {
                        Button(
                            onClick = { resolveConflict("merge_fields") },
                            enabled = !resolving,
                            colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                        ) { Text(store.t("vaultConflictMergeFields"), fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold) }
                    }

                    if (canCopy) {
                        FilledTonalButton(
                            onClick = { resolveConflict("save_as_copy") },
                            enabled = !resolving,
                        ) { Text(store.t("vaultConflictSaveAsCopy"), fontSize = PebbleFont.secondary) }
                    }
                }
            }
            Spacer(Modifier.heightIn(min = 12.dp))
        }
    }
}
