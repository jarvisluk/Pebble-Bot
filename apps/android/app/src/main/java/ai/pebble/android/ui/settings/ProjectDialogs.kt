package ai.pebble.android.ui.settings

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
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
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Checkbox
import androidx.compose.material3.CheckboxDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilterChip
import androidx.compose.material3.FilterChipDefaults
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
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
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.AttachProjectRequest
import ai.pebble.android.data.CheckoutProjectRequest
import ai.pebble.android.data.CreateProjectRequest
import ai.pebble.android.data.NodeInfo
import ai.pebble.android.data.NodeWorkspace
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.ProjectConfig
import ai.pebble.android.data.ProjectDiffResult
import ai.pebble.android.data.ProjectInitialMountRequest
import ai.pebble.android.data.ProjectLogEntry
import ai.pebble.android.data.ProjectRelay
import ai.pebble.android.data.ProjectStatus
import ai.pebble.android.data.ProjectSyncPolicy
import ai.pebble.android.data.ProjectUpstream
import ai.pebble.android.data.ProjectView
import ai.pebble.android.data.UpdateProjectRequest
import ai.pebble.android.data.formatStamp
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.LoadingContent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.StatusTextBanner
import ai.pebble.android.ui.theme.TagPill
import ai.pebble.android.ui.theme.copyToClipboard
import ai.pebble.android.ui.theme.pebbleFieldColors
import kotlinx.coroutines.launch

data class ProjectHistoryTarget(
    val project: ProjectView,
    val mirror: ProjectStatus?,
    val initialRef: String? = null,
    val initialDiffFrom: String? = null,
    val initialDiffTo: String? = null,
    val openDiffTab: Boolean = false,
)

private val AUTO_FF_MODES = listOf("off", "non_current", "clean_current")

internal fun validateProjectForm(
    isEdit: Boolean,
    mode: ProjectCreateMode,
    projectId: String,
    localPath: String,
    upstreamUrl: String,
    relayMode: String,
    relayUrl: String,
    upstreamIntervalMinRaw: String,
    syncIntervalSecRaw: String,
): String? {
    if (!isEdit && projectId.trim().isEmpty()) return "projectIdRequired"
    if (!isEdit && mode == ProjectCreateMode.LOCAL && localPath.trim().isEmpty()) return "projectPathRequired"
    if (!isEdit && mode == ProjectCreateMode.REMOTE && upstreamUrl.trim().isEmpty()) return "projectUpstreamRequired"
    if (relayMode == "external" && relayUrl.trim().isEmpty()) return "projectRelayUrlRequired"
    if (upstreamUrl.trim().isNotEmpty() && upstreamIntervalMinRaw.trim().isNotEmpty()) {
        val v = upstreamIntervalMinRaw.trim().toIntOrNull()
        if (v == null || v <= 0) return "projectIntervalInvalid"
    }
    if (syncIntervalSecRaw.trim().isNotEmpty()) {
        val v = syncIntervalSecRaw.trim().toIntOrNull()
        if (v == null || v <= 0) return "projectIntervalInvalid"
    }
    return null
}

@Composable
private fun TargetNodeDropdown(
    store: PebbleStore,
    selectedNodeId: String,
    onSelectNodeId: (String) -> Unit,
) {
    val p = LocalPalette.current
    var expanded by remember { mutableStateOf(false) }
    val localLabel = store.t("projectLocalHostOption")
    val currentLabel = if (selectedNodeId == "local") {
        localLabel
    } else {
        val node = store.nodes.firstOrNull { it.id == selectedNodeId }
        node?.name?.takeIf { it.isNotBlank() } ?: selectedNodeId
    }

    Box(modifier = Modifier.fillMaxWidth()) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .clip(PebbleDimens.rowShape)
                .background(p.s1)
                .clickable { expanded = true }
                .padding(horizontal = 12.dp, vertical = 10.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Text(
                text = store.t("projectTargetNodeLabel"),
                color = p.text2,
                fontSize = PebbleFont.secondary,
                modifier = Modifier.weight(1f),
            )
            Text(
                text = currentLabel,
                color = p.text,
                fontSize = PebbleFont.secondary,
                fontWeight = FontWeight.Medium,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            Icon(
                painter = painterResource(PebbleIcons.ArrowDropDown),
                contentDescription = null,
                tint = p.mute,
                modifier = Modifier.size(18.dp),
            )
        }
        DropdownMenu(
            expanded = expanded,
            onDismissRequest = { expanded = false },
            containerColor = p.card,
        ) {
            DropdownMenuItem(
                text = { Text(localLabel, color = p.text, fontSize = PebbleFont.body) },
                trailingIcon = if (selectedNodeId == "local") {
                    { Icon(painterResource(PebbleIcons.Check), contentDescription = null, tint = p.accent, modifier = Modifier.size(16.dp)) }
                } else null,
                onClick = {
                    onSelectNodeId("local")
                    expanded = false
                },
            )
            store.nodes.forEach { node ->
                val label = node.name?.takeIf { it.isNotBlank() } ?: node.id
                val statusTag = store.t(if (node.connected == true) "online" else "offline")
                DropdownMenuItem(
                    text = {
                        Text(
                            text = "$label ($statusTag)",
                            color = p.text,
                            fontSize = PebbleFont.body,
                        )
                    },
                    trailingIcon = if (selectedNodeId == node.id) {
                        { Icon(painterResource(PebbleIcons.Check), contentDescription = null, tint = p.accent, modifier = Modifier.size(16.dp)) }
                    } else null,
                    onClick = {
                        onSelectNodeId(node.id)
                        expanded = false
                    },
                )
            }
        }
    }
}

@Composable
private fun WorkspaceDropdown(
    store: PebbleStore,
    node: NodeInfo?,
    selectedWorkspaceId: String,
    onSelectWorkspace: (NodeWorkspace?) -> Unit,
) {
    val workspaces = node?.workspaces.orEmpty()
    if (workspaces.isEmpty()) return
    val p = LocalPalette.current
    var expanded by remember { mutableStateOf(false) }
    val selectedWs = workspaces.firstOrNull { it.id == selectedWorkspaceId }
    val currentLabel = selectedWs?.let { it.name.ifBlank { it.id } } ?: store.t("projectWorkspaceCustom")

    Box(modifier = Modifier.fillMaxWidth()) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .clip(PebbleDimens.rowShape)
                .background(p.s1)
                .clickable { expanded = true }
                .padding(horizontal = 12.dp, vertical = 10.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Text(
                text = store.t("projectWorkspaceLabel"),
                color = p.text2,
                fontSize = PebbleFont.secondary,
                modifier = Modifier.weight(1f),
            )
            Text(
                text = currentLabel,
                color = p.text,
                fontSize = PebbleFont.secondary,
                fontWeight = FontWeight.Medium,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            Icon(
                painter = painterResource(PebbleIcons.ArrowDropDown),
                contentDescription = null,
                tint = p.mute,
                modifier = Modifier.size(18.dp),
            )
        }
        DropdownMenu(
            expanded = expanded,
            onDismissRequest = { expanded = false },
            containerColor = p.card,
        ) {
            DropdownMenuItem(
                text = { Text(store.t("projectWorkspaceCustom"), color = p.text, fontSize = PebbleFont.body) },
                trailingIcon = if (selectedWorkspaceId.isEmpty()) {
                    { Icon(painterResource(PebbleIcons.Check), contentDescription = null, tint = p.accent, modifier = Modifier.size(16.dp)) }
                } else null,
                onClick = {
                    onSelectWorkspace(null)
                    expanded = false
                },
            )
            workspaces.forEach { ws ->
                DropdownMenuItem(
                    text = {
                        Column {
                            Text(ws.name.ifBlank { ws.id }, color = p.text, fontSize = PebbleFont.body)
                            Text(
                                text = ws.path,
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                                fontFamily = MonoFont,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    },
                    trailingIcon = if (selectedWorkspaceId == ws.id) {
                        { Icon(painterResource(PebbleIcons.Check), contentDescription = null, tint = p.accent, modifier = Modifier.size(16.dp)) }
                    } else null,
                    onClick = {
                        onSelectWorkspace(ws)
                        expanded = false
                    },
                )
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
internal fun ProjectFormSheet(
    store: PebbleStore,
    initial: ProjectConfig?,
    onDismiss: () -> Unit,
    onSavedProject: (ProjectView) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val isEdit = initial != null

    var mode by remember { mutableStateOf(ProjectCreateMode.LOCAL) }
    var name by remember(initial?.id) { mutableStateOf(initial?.name.orEmpty()) }
    var projectId by remember(initial?.id) { mutableStateOf(initial?.id.orEmpty()) }
    var idTouched by remember(initial?.id) { mutableStateOf(isEdit) }
    var description by remember(initial?.id) { mutableStateOf(initial?.description.orEmpty()) }
    var defaultBranch by remember(initial?.id) { mutableStateOf(initial?.defaultBranch.orEmpty()) }

    // Initial mount (Local Attach mode)
    var targetNodeId by remember { mutableStateOf("local") }
    var workspaceId by remember { mutableStateOf("") }
    var localPath by remember { mutableStateOf("") }

    // Upstream config
    var upstreamUrl by remember(initial?.id) { mutableStateOf(initial?.upstream?.url.orEmpty()) }
    var upstreamCredEnv by remember(initial?.id) { mutableStateOf(initial?.upstream?.credEnvVar.orEmpty()) }
    var upstreamMirrorFetch by remember(initial?.id) {
        mutableStateOf(initial?.upstream?.mirrorFetch ?: true)
    }
    var upstreamIntervalMin by remember(initial?.id) {
        val sec = initial?.upstream?.effectiveIntervalSec ?: 300
        mutableStateOf(((sec + 59) / 60).coerceAtLeast(1).toString())
    }

    // Relay config
    var relayMode by remember(initial?.id) { mutableStateOf(initial?.relay?.effectiveMode ?: "hub_mirror") }
    var relayUrl by remember(initial?.id) { mutableStateOf(initial?.relay?.url.orEmpty()) }
    var relayCredEnv by remember(initial?.id) { mutableStateOf(initial?.relay?.credEnvVar.orEmpty()) }
    var refNamespace by remember(initial?.id) { mutableStateOf(initial?.relay?.effectiveRefNamespace ?: "refs/nodes") }

    // Sync policy
    var autoPush by remember(initial?.id) { mutableStateOf(initial?.sync?.isAutoPush ?: true) }
    var autoFetch by remember(initial?.id) { mutableStateOf(initial?.sync?.isAutoFetch ?: true) }
    var syncIntervalSec by remember(initial?.id) {
        mutableStateOf((initial?.sync?.effectiveIntervalSec ?: 60).toString())
    }
    var autoFastForward by remember(initial?.id) {
        mutableStateOf(initial?.sync?.effectiveAutoFastForward ?: "off")
    }
    var shadowWip by remember(initial?.id) { mutableStateOf(initial?.sync?.shadowWip ?: false) }

    var submitting by remember { mutableStateOf(false) }
    var err by remember { mutableStateOf("") }

    val selectedNode = remember(targetNodeId, store.nodes) {
        store.nodes.firstOrNull { it.id == targetNodeId }
    }

    fun submit() {
        err = ""
        val validationKey = validateProjectForm(
            isEdit = isEdit,
            mode = mode,
            projectId = projectId,
            localPath = localPath,
            upstreamUrl = upstreamUrl,
            relayMode = relayMode,
            relayUrl = relayUrl,
            upstreamIntervalMinRaw = upstreamIntervalMin,
            syncIntervalSecRaw = syncIntervalSec,
        )
        if (validationKey != null) {
            err = store.t(validationKey)
            return
        }
        val upMin = upstreamIntervalMin.trim().toIntOrNull() ?: 5
        val syncSec = syncIntervalSec.trim().toIntOrNull() ?: 60
        val relay = ProjectRelay(
            mode = relayMode,
            url = if (relayMode == "external") relayUrl.trim() else "",
            refNamespace = refNamespace.trim().ifEmpty { "refs/nodes" },
            credEnvVar = if (relayMode == "external") relayCredEnv.trim() else "",
        )
        val trimmedUpstream = upstreamUrl.trim()
        val upstream = if (trimmedUpstream.isNotEmpty()) {
            ProjectUpstream(
                url = trimmedUpstream,
                mirrorFetch = upstreamMirrorFetch,
                intervalSec = upMin * 60,
                credEnvVar = upstreamCredEnv.trim(),
            )
        } else if (isEdit) {
            ProjectUpstream(url = "", mirrorFetch = false, intervalSec = upMin * 60, credEnvVar = "")
        } else {
            null
        }
        val syncPolicy = ProjectSyncPolicy(
            autoPush = autoPush,
            autoFetch = autoFetch,
            intervalSec = syncSec,
            shadowWip = shadowWip,
            autoFastForward = autoFastForward,
        )

        submitting = true
        scope.launch {
            try {
                val saved = if (initial != null) {
                    store.updateProject(
                        id = initial.id,
                        req = UpdateProjectRequest(
                            name = name.trim(),
                            description = description.trim(),
                            defaultBranch = defaultBranch.trim(),
                            relay = relay,
                            upstream = upstream,
                            sync = syncPolicy,
                        ),
                    )
                } else {
                    val mount = if (mode == ProjectCreateMode.LOCAL) {
                        ProjectInitialMountRequest(
                            nodeId = targetNodeId,
                            workspaceId = workspaceId,
                            path = localPath.trim(),
                        )
                    } else {
                        null
                    }
                    store.createProject(
                        CreateProjectRequest(
                            id = projectId.trim(),
                            name = name.trim(),
                            description = description.trim(),
                            defaultBranch = defaultBranch.trim(),
                            relay = relay,
                            upstream = upstream,
                            sync = syncPolicy,
                            initialMount = mount,
                        ),
                    )
                }
                onSavedProject(saved)
            } catch (e: Throwable) {
                err = store.projectErrorText(e)
            } finally {
                submitting = false
            }
        }
    }

    ModalBottomSheet(
        onDismissRequest = { if (!submitting) onDismiss() },
        sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
        containerColor = p.page,
    ) {
        Box(
            modifier = Modifier.fillMaxWidth().imePadding().navigationBarsPadding(),
            contentAlignment = Alignment.TopCenter,
        ) {
            Column(
                modifier = Modifier
                    .widthIn(max = 640.dp)
                    .fillMaxWidth()
                    .padding(horizontal = 16.dp),
            ) {
                // Header Row
                Row(
                    modifier = Modifier.fillMaxWidth().padding(bottom = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        text = store.t(if (isEdit) "projectEditTitle" else "projectAdd"),
                        color = p.text,
                        fontSize = PebbleFont.title,
                        fontWeight = FontWeight.Bold,
                        modifier = Modifier.weight(1f),
                    )
                    TextButton(onClick = onDismiss, enabled = !submitting) {
                        Text(store.t("cancel"), color = p.text2, fontSize = PebbleFont.body)
                    }
                    Button(
                        onClick = ::submit,
                        enabled = !submitting,
                        colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                        contentPadding = PaddingValues(horizontal = 14.dp, vertical = 6.dp),
                    ) {
                        LoadingContent(loading = submitting, color = p.onAccent) {
                            val submitKey = when {
                                isEdit -> "projectSaveSubmit"
                                mode == ProjectCreateMode.LOCAL -> "projectAttachSubmit"
                                else -> "projectCreateSubmit"
                            }
                            Text(store.t(submitKey), fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                        }
                    }
                }

                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .verticalScroll(rememberScrollState())
                        .padding(bottom = 24.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    if (err.isNotEmpty()) {
                        StatusTextBanner(err, error = true)
                    }

                    // Creation Mode Selector
                    if (!isEdit) {
                        val modes = listOf(
                            ProjectCreateMode.LOCAL to store.t("projectModeLocal"),
                            ProjectCreateMode.REMOTE to store.t("projectModeRemote"),
                            ProjectCreateMode.EMPTY to store.t("projectModeEmpty"),
                        )
                        SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                            modes.forEachIndexed { idx, (m, lbl) ->
                                SegmentedButton(
                                    selected = mode == m,
                                    onClick = {
                                        mode = m
                                        err = ""
                                    },
                                    shape = SegmentedButtonDefaults.itemShape(idx, modes.size),
                                    label = {
                                        Text(
                                            text = lbl,
                                            fontSize = PebbleFont.caption,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                    },
                                )
                            }
                        }
                        val modeHint = when (mode) {
                            ProjectCreateMode.LOCAL -> store.t("projectModeLocalHint")
                            ProjectCreateMode.REMOTE -> store.t("projectModeRemoteHint")
                            ProjectCreateMode.EMPTY -> store.t("projectModeEmptyHint")
                        }
                        Text(modeHint, color = p.mute, fontSize = PebbleFont.caption)
                    }

                    // Local Mount Section (Create + Local mode)
                    if (!isEdit && mode == ProjectCreateMode.LOCAL) {
                        SectionCard {
                            Column(
                                modifier = Modifier.padding(14.dp),
                                verticalArrangement = Arrangement.spacedBy(10.dp),
                            ) {
                                TargetNodeDropdown(
                                    store = store,
                                    selectedNodeId = targetNodeId,
                                    onSelectNodeId = { next ->
                                        targetNodeId = next
                                        workspaceId = ""
                                    },
                                )
                                WorkspaceDropdown(
                                    store = store,
                                    node = selectedNode,
                                    selectedWorkspaceId = workspaceId,
                                    onSelectWorkspace = { ws ->
                                        if (ws == null) {
                                            workspaceId = ""
                                        } else {
                                            workspaceId = ws.id
                                            localPath = ws.path
                                            if (name.isBlank()) name = ws.name.ifBlank { ws.id }
                                            if (!idTouched) projectId = slugifyProjectId(ws.name.ifBlank { ws.id })
                                            if (defaultBranch.isBlank() && !ws.defaultBranch.isNullOrBlank()) {
                                                defaultBranch = ws.defaultBranch
                                            }
                                        }
                                    },
                                )
                                OutlinedTextField(
                                    value = localPath,
                                    onValueChange = { next ->
                                        localPath = next
                                        if (!idTouched && projectId.isBlank()) {
                                            val base = next.trim().trimEnd('/', '\\').substringAfterLast('/').substringAfterLast('\\')
                                            if (base.isNotBlank()) projectId = slugifyProjectId(base)
                                        }
                                    },
                                    label = { Text(store.t("projectLocalPathLabel"), fontSize = PebbleFont.caption) },
                                    placeholder = { Text(store.t("projectLocalPathPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                                    singleLine = true,
                                    textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                                    shape = PebbleDimens.rowShape,
                                    colors = pebbleFieldColors(),
                                    modifier = Modifier.fillMaxWidth(),
                                )
                            }
                        }
                    }

                    // Core Identity Fields
                    SectionCard {
                        Column(
                            modifier = Modifier.padding(14.dp),
                            verticalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            OutlinedTextField(
                                value = name,
                                onValueChange = { next ->
                                    name = next
                                    if (!idTouched) {
                                        projectId = slugifyProjectId(next)
                                    }
                                },
                                label = { Text(store.t("projectNameLabel"), fontSize = PebbleFont.caption) },
                                placeholder = { Text(store.t("projectNamePh"), fontSize = PebbleFont.secondary) },
                                singleLine = true,
                                textStyle = TextStyle(fontSize = PebbleFont.body),
                                shape = PebbleDimens.rowShape,
                                colors = pebbleFieldColors(),
                                modifier = Modifier.fillMaxWidth(),
                            )
                            OutlinedTextField(
                                value = projectId,
                                onValueChange = { next ->
                                    idTouched = true
                                    projectId = next
                                },
                                enabled = !isEdit,
                                label = { Text(store.t("projectIdLabel"), fontSize = PebbleFont.caption) },
                                placeholder = { Text(store.t("projectIdPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                                supportingText = {
                                    Text(store.t("projectIdHint"), color = p.mute, fontSize = PebbleFont.caption)
                                },
                                singleLine = true,
                                textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                                shape = PebbleDimens.rowShape,
                                colors = pebbleFieldColors(),
                                modifier = Modifier.fillMaxWidth(),
                            )
                            OutlinedTextField(
                                value = description,
                                onValueChange = { description = it },
                                label = { Text(store.t("projectDescLabel"), fontSize = PebbleFont.caption) },
                                placeholder = { Text(store.t("projectDescPh"), fontSize = PebbleFont.secondary) },
                                minLines = 1,
                                maxLines = 3,
                                textStyle = TextStyle(fontSize = PebbleFont.body),
                                shape = PebbleDimens.rowShape,
                                colors = pebbleFieldColors(),
                                modifier = Modifier.fillMaxWidth(),
                            )
                            OutlinedTextField(
                                value = defaultBranch,
                                onValueChange = { defaultBranch = it },
                                label = { Text(store.t("projectDefaultBranchLabel"), fontSize = PebbleFont.caption) },
                                placeholder = { Text(store.t("projectDefaultBranchPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                                singleLine = true,
                                textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                                shape = PebbleDimens.rowShape,
                                colors = pebbleFieldColors(),
                                modifier = Modifier.fillMaxWidth(),
                            )
                        }
                    }

                    // Upstream Repository Section
                    SectionHeader(store.t("projectUpstreamSection"))
                    SectionCard {
                        Column(
                            modifier = Modifier.padding(14.dp),
                            verticalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            OutlinedTextField(
                                value = upstreamUrl,
                                onValueChange = { next ->
                                    upstreamUrl = next
                                    if (!idTouched && projectId.isBlank()) {
                                        val tail = next.trim().trimEnd('/').substringAfterLast('/').substringAfterLast(':')
                                        val guessed = slugifyProjectId(tail)
                                        if (guessed.isNotBlank()) projectId = guessed
                                    }
                                },
                                label = { Text(store.t("projectUpstreamUrlLabel"), fontSize = PebbleFont.caption) },
                                placeholder = { Text(store.t("projectUpstreamUrlPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                                supportingText = {
                                    Text(store.t("projectUpstreamUrlHint"), color = p.mute, fontSize = PebbleFont.caption)
                                },
                                singleLine = true,
                                textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                                shape = PebbleDimens.rowShape,
                                colors = pebbleFieldColors(),
                                modifier = Modifier.fillMaxWidth(),
                            )
                            if (upstreamUrl.trim().isNotEmpty() || (!isEdit && mode == ProjectCreateMode.REMOTE)) {
                                OutlinedTextField(
                                    value = upstreamCredEnv,
                                    onValueChange = { upstreamCredEnv = it },
                                    label = { Text(store.t("projectUpstreamCredEnvLabel"), fontSize = PebbleFont.caption) },
                                    placeholder = { Text(store.t("projectUpstreamCredEnvPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                                    supportingText = {
                                        Text(store.t("projectCredEnvHint"), color = p.mute, fontSize = PebbleFont.caption)
                                    },
                                    singleLine = true,
                                    textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                                    shape = PebbleDimens.rowShape,
                                    colors = pebbleFieldColors(),
                                    modifier = Modifier.fillMaxWidth(),
                                )
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    verticalAlignment = Alignment.CenterVertically,
                                ) {
                                    Text(
                                        text = store.t("projectUpstreamMirrorToggle"),
                                        color = p.text,
                                        fontSize = PebbleFont.secondary,
                                        modifier = Modifier.weight(1f),
                                    )
                                    PebbleSwitch(
                                        checked = upstreamMirrorFetch,
                                        onCheckedChange = { upstreamMirrorFetch = it },
                                    )
                                }
                                OutlinedTextField(
                                    value = upstreamIntervalMin,
                                    onValueChange = { upstreamIntervalMin = it.filter(Char::isDigit) },
                                    label = { Text(store.t("projectUpstreamIntervalLabel"), fontSize = PebbleFont.caption) },
                                    placeholder = { Text(store.t("projectUpstreamIntervalPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                                    singleLine = true,
                                    textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                                    shape = PebbleDimens.rowShape,
                                    colors = pebbleFieldColors(),
                                    modifier = Modifier.fillMaxWidth(),
                                )
                            }
                        }
                    }

                    // Sync Relay Section
                    SectionHeader(store.t("projectRelaySection"))
                    SectionCard {
                        Column(
                            modifier = Modifier.padding(14.dp),
                            verticalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            Text(store.t("projectRelayModeLabel"), color = p.text2, fontSize = PebbleFont.secondary)
                            val relayModes = listOf(
                                "hub_mirror" to store.t("projectRelay_hub_mirror"),
                                "external" to store.t("projectRelay_external"),
                            )
                            SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                                relayModes.forEachIndexed { idx, (key, lbl) ->
                                    SegmentedButton(
                                        selected = relayMode == key,
                                        onClick = { relayMode = key },
                                        shape = SegmentedButtonDefaults.itemShape(idx, relayModes.size),
                                        label = {
                                            Text(
                                                text = lbl,
                                                fontSize = PebbleFont.caption,
                                                maxLines = 1,
                                                overflow = TextOverflow.Ellipsis,
                                            )
                                        },
                                    )
                                }
                            }
                            Text(
                                text = store.t(if (relayMode == "external") "projectRelayExternalHint" else "projectRelayHubHint"),
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                            )
                            if (relayMode == "external") {
                                OutlinedTextField(
                                    value = relayUrl,
                                    onValueChange = { relayUrl = it },
                                    label = { Text(store.t("projectRelayUrlLabel"), fontSize = PebbleFont.caption) },
                                    placeholder = { Text(store.t("projectRelayUrlPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                                    singleLine = true,
                                    textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                                    shape = PebbleDimens.rowShape,
                                    colors = pebbleFieldColors(),
                                    modifier = Modifier.fillMaxWidth(),
                                )
                                OutlinedTextField(
                                    value = relayCredEnv,
                                    onValueChange = { relayCredEnv = it },
                                    label = { Text(store.t("projectRelayCredEnvLabel"), fontSize = PebbleFont.caption) },
                                    placeholder = { Text(store.t("projectRelayCredEnvPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                                    supportingText = {
                                        Text(store.t("projectCredEnvHint"), color = p.mute, fontSize = PebbleFont.caption)
                                    },
                                    singleLine = true,
                                    textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                                    shape = PebbleDimens.rowShape,
                                    colors = pebbleFieldColors(),
                                    modifier = Modifier.fillMaxWidth(),
                                )
                            }
                            OutlinedTextField(
                                value = refNamespace,
                                onValueChange = { refNamespace = it },
                                label = { Text(store.t("projectRefNamespaceLabel"), fontSize = PebbleFont.caption) },
                                placeholder = { Text(store.t("projectRefNamespacePh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                                supportingText = {
                                    Text(store.t("projectRefNamespaceHint"), color = p.mute, fontSize = PebbleFont.caption)
                                },
                                singleLine = true,
                                textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                                shape = PebbleDimens.rowShape,
                                colors = pebbleFieldColors(),
                                modifier = Modifier.fillMaxWidth(),
                            )
                        }
                    }

                    // Sync Policy Section
                    SectionHeader(store.t("projectSyncSection"))
                    SectionCard {
                        Column(
                            modifier = Modifier.padding(14.dp),
                            verticalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                Text(
                                    text = store.t("projectAutoPushToggle"),
                                    color = p.text,
                                    fontSize = PebbleFont.secondary,
                                    modifier = Modifier.weight(1f),
                                )
                                PebbleSwitch(checked = autoPush, onCheckedChange = { autoPush = it })
                            }
                            CardDivider()
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                Text(
                                    text = store.t("projectAutoFetchToggle"),
                                    color = p.text,
                                    fontSize = PebbleFont.secondary,
                                    modifier = Modifier.weight(1f),
                                )
                                PebbleSwitch(checked = autoFetch, onCheckedChange = { autoFetch = it })
                            }
                            CardDivider()
                            OutlinedTextField(
                                value = syncIntervalSec,
                                onValueChange = { syncIntervalSec = it.filter(Char::isDigit) },
                                label = { Text(store.t("projectSyncIntervalLabel"), fontSize = PebbleFont.caption) },
                                placeholder = { Text(store.t("projectSyncIntervalPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                                singleLine = true,
                                textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                                shape = PebbleDimens.rowShape,
                                colors = pebbleFieldColors(),
                                modifier = Modifier.fillMaxWidth(),
                            )
                            CardDivider()
                            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                                Text(store.t("projectAutoFFLabel"), color = p.text2, fontSize = PebbleFont.secondary)
                                FlowRow(
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                    verticalArrangement = Arrangement.spacedBy(6.dp),
                                ) {
                                    AUTO_FF_MODES.forEach { modeKey ->
                                        val selected = autoFastForward == modeKey
                                        FilterChip(
                                            selected = selected,
                                            onClick = { autoFastForward = modeKey },
                                            label = {
                                                Text(
                                                    text = store.t("projectAutoFF_$modeKey"),
                                                    fontSize = PebbleFont.caption,
                                                )
                                            },
                                            colors = FilterChipDefaults.filterChipColors(
                                                selectedContainerColor = p.accent,
                                                selectedLabelColor = p.onAccent,
                                            ),
                                        )
                                    }
                                }
                                Text(store.t("projectAutoFFHint"), color = p.mute, fontSize = PebbleFont.caption)
                            }
                            CardDivider()
                            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    verticalAlignment = Alignment.CenterVertically,
                                ) {
                                    Text(
                                        text = store.t("projectShadowWipToggle"),
                                        color = p.text,
                                        fontSize = PebbleFont.secondary,
                                        modifier = Modifier.weight(1f),
                                    )
                                    PebbleSwitch(checked = shadowWip, onCheckedChange = { shadowWip = it })
                                }
                                Text(store.t("projectShadowWipHint"), color = p.mute, fontSize = PebbleFont.caption)
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
internal fun AttachProjectDialog(
    store: PebbleStore,
    project: ProjectView,
    onDismiss: () -> Unit,
    onAttached: () -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    var targetNodeId by remember { mutableStateOf("local") }
    var workspaceId by remember { mutableStateOf("") }
    var localPath by remember { mutableStateOf("") }
    var syncEnabled by remember { mutableStateOf(true) }
    var submitting by remember { mutableStateOf(false) }
    var err by remember { mutableStateOf("") }

    val selectedNode = remember(targetNodeId, store.nodes) {
        store.nodes.firstOrNull { it.id == targetNodeId }
    }

    AlertDialog(
        onDismissRequest = { if (!submitting) onDismiss() },
        containerColor = p.card,
        titleContentColor = p.text,
        textContentColor = p.text2,
        title = {
            Text(
                text = store.t("projectAttachNode"),
                fontSize = PebbleFont.title,
                fontWeight = FontWeight.Bold,
            )
        },
        text = {
            Column(
                modifier = Modifier.fillMaxWidth().verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                Text(
                    text = store.t("projectAttachDesc", mapOf("name" to project.config.displayName)),
                    color = p.text2,
                    fontSize = PebbleFont.secondary,
                )
                if (err.isNotEmpty()) {
                    StatusTextBanner(err, error = true)
                }
                TargetNodeDropdown(
                    store = store,
                    selectedNodeId = targetNodeId,
                    onSelectNodeId = { next ->
                        targetNodeId = next
                        workspaceId = ""
                    },
                )
                WorkspaceDropdown(
                    store = store,
                    node = selectedNode,
                    selectedWorkspaceId = workspaceId,
                    onSelectWorkspace = { ws ->
                        if (ws == null) {
                            workspaceId = ""
                        } else {
                            workspaceId = ws.id
                            localPath = ws.path
                        }
                    },
                )
                OutlinedTextField(
                    value = localPath,
                    onValueChange = { localPath = it },
                    label = { Text(store.t("projectLocalPathLabel"), fontSize = PebbleFont.caption) },
                    placeholder = { Text(store.t("projectLocalPathPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                    singleLine = true,
                    textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                    shape = PebbleDimens.rowShape,
                    colors = pebbleFieldColors(),
                    modifier = Modifier.fillMaxWidth(),
                )
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(
                        text = store.t("projectAttachSyncEnabled"),
                        color = p.text,
                        fontSize = PebbleFont.secondary,
                        modifier = Modifier.weight(1f),
                    )
                    PebbleSwitch(checked = syncEnabled, onCheckedChange = { syncEnabled = it })
                }
            }
        },
        confirmButton = {
            Button(
                onClick = {
                    err = ""
                    if (localPath.trim().isEmpty() && workspaceId.isBlank()) {
                        err = store.t("projectPathRequired")
                        return@Button
                    }
                    submitting = true
                    scope.launch {
                        try {
                            store.attachProject(
                                id = project.config.id,
                                req = AttachProjectRequest(
                                    nodeId = targetNodeId,
                                    workspaceId = workspaceId,
                                    path = localPath.trim(),
                                    syncEnabled = syncEnabled,
                                ),
                            )
                            onAttached()
                        } catch (e: Throwable) {
                            err = store.projectErrorText(e)
                        } finally {
                            submitting = false
                        }
                    }
                },
                enabled = !submitting,
                colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
            ) {
                LoadingContent(loading = submitting, color = p.onAccent) {
                    Text(
                        text = store.t(if (submitting) "projectAttaching" else "projectAttachBtn"),
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.SemiBold,
                    )
                }
            }
        },
        dismissButton = {
            TextButton(onClick = onDismiss, enabled = !submitting) {
                Text(store.t("cancel"), color = p.text2, fontSize = PebbleFont.body)
            }
        },
    )
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun CheckoutProjectDialog(
    store: PebbleStore,
    project: ProjectView,
    mirror: ProjectStatus?,
    onDismiss: () -> Unit,
    onCheckedOut: (String) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val localLabel = store.t("projectLocalHostOption")
    val availableRefs = remember(mirror) { collectProjectRefs(mirror) }

    var targetNodeId by remember { mutableStateOf("local") }
    var targetDir by remember { mutableStateOf("") }
    var fromRef by remember { mutableStateOf("") }
    var branch by remember { mutableStateOf("") }
    var allowUpstream by remember { mutableStateOf(true) }
    var registerWorkspace by remember { mutableStateOf(true) }
    var submitting by remember { mutableStateOf(false) }
    var err by remember { mutableStateOf("") }

    AlertDialog(
        onDismissRequest = { if (!submitting) onDismiss() },
        containerColor = p.card,
        titleContentColor = p.text,
        textContentColor = p.text2,
        title = {
            Text(
                text = store.t("projectCheckoutNode"),
                fontSize = PebbleFont.title,
                fontWeight = FontWeight.Bold,
            )
        },
        text = {
            Column(
                modifier = Modifier.fillMaxWidth().verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                Text(
                    text = store.t("projectCheckoutDesc", mapOf("name" to project.config.displayName)),
                    color = p.text2,
                    fontSize = PebbleFont.secondary,
                )
                if (err.isNotEmpty()) {
                    StatusTextBanner(err, error = true)
                }
                TargetNodeDropdown(
                    store = store,
                    selectedNodeId = targetNodeId,
                    onSelectNodeId = { targetNodeId = it },
                )
                OutlinedTextField(
                    value = targetDir,
                    onValueChange = { targetDir = it },
                    label = { Text(store.t("projectCheckoutTargetPathLabel"), fontSize = PebbleFont.caption) },
                    placeholder = { Text(store.t("projectCheckoutTargetPathPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                    singleLine = true,
                    textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                    shape = PebbleDimens.rowShape,
                    colors = pebbleFieldColors(),
                    modifier = Modifier.fillMaxWidth(),
                )
                OutlinedTextField(
                    value = fromRef,
                    onValueChange = { fromRef = it },
                    label = { Text(store.t("projectCheckoutRefLabel"), fontSize = PebbleFont.caption) },
                    placeholder = { Text(store.t("projectCheckoutRefPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                    singleLine = true,
                    textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                    shape = PebbleDimens.rowShape,
                    colors = pebbleFieldColors(),
                    modifier = Modifier.fillMaxWidth(),
                )
                if (availableRefs.isNotEmpty()) {
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                        verticalArrangement = Arrangement.spacedBy(4.dp),
                    ) {
                        availableRefs.take(6).forEach { opt ->
                            FilterChip(
                                selected = fromRef == opt.fullRef,
                                onClick = { fromRef = if (fromRef == opt.fullRef) "" else opt.fullRef },
                                label = {
                                    Text(
                                        text = opt.label,
                                        fontSize = PebbleFont.caption,
                                        fontFamily = MonoFont,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                },
                                colors = FilterChipDefaults.filterChipColors(
                                    selectedContainerColor = p.accent,
                                    selectedLabelColor = p.onAccent,
                                ),
                            )
                        }
                    }
                }
                OutlinedTextField(
                    value = branch,
                    onValueChange = { branch = it },
                    label = { Text(store.t("projectCheckoutBranchLabel"), fontSize = PebbleFont.caption) },
                    placeholder = { Text(store.t("projectCheckoutBranchPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                    singleLine = true,
                    textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                    shape = PebbleDimens.rowShape,
                    colors = pebbleFieldColors(),
                    modifier = Modifier.fillMaxWidth(),
                )
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(
                        text = store.t("projectCheckoutAllowUpstream"),
                        color = p.text,
                        fontSize = PebbleFont.secondary,
                        modifier = Modifier.weight(1f),
                    )
                    PebbleSwitch(checked = allowUpstream, onCheckedChange = { allowUpstream = it })
                }
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(
                        text = store.t("projectCheckoutRegisterWorkspace"),
                        color = p.text,
                        fontSize = PebbleFont.secondary,
                        modifier = Modifier.weight(1f),
                    )
                    PebbleSwitch(checked = registerWorkspace, onCheckedChange = { registerWorkspace = it })
                }
            }
        },
        confirmButton = {
            Button(
                onClick = {
                    err = ""
                    if (targetDir.trim().isEmpty()) {
                        err = store.t("projectPathRequired")
                        return@Button
                    }
                    submitting = true
                    scope.launch {
                        try {
                            store.checkoutProject(
                                id = project.config.id,
                                req = CheckoutProjectRequest(
                                    nodeId = targetNodeId,
                                    targetDir = targetDir.trim(),
                                    workspaceName = project.config.displayName,
                                    fromRef = fromRef.trim(),
                                    branch = branch.trim(),
                                    allowUpstream = allowUpstream,
                                    registerWorkspace = registerWorkspace,
                                ),
                            )
                            val nodeLabel = resolveNodeDisplayName(targetNodeId, project.mounts, store.nodes, localLabel)
                            onCheckedOut(nodeLabel)
                        } catch (e: Throwable) {
                            err = store.projectErrorText(e)
                        } finally {
                            submitting = false
                        }
                    }
                },
                enabled = !submitting,
                colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
            ) {
                LoadingContent(loading = submitting, color = p.onAccent) {
                    Text(
                        text = store.t(if (submitting) "projectCheckingOut" else "projectCheckoutBtn"),
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.SemiBold,
                    )
                }
            }
        },
        dismissButton = {
            TextButton(onClick = onDismiss, enabled = !submitting) {
                Text(store.t("cancel"), color = p.text2, fontSize = PebbleFont.body)
            }
        },
    )
}

@Composable
private fun RefPickerDropdown(
    label: String,
    options: List<ProjectRefOption>,
    selectedRef: String,
    onSelect: (String) -> Unit,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    var expanded by remember { mutableStateOf(false) }
    val selectedOption = options.firstOrNull { it.fullRef == selectedRef }
    val display = selectedOption?.label ?: selectedRef.ifBlank { "-" }

    Box(modifier = modifier.fillMaxWidth()) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .clip(PebbleDimens.rowShape)
                .background(p.s1)
                .clickable(enabled = options.isNotEmpty()) { expanded = true }
                .padding(horizontal = 12.dp, vertical = 10.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Text(
                text = label,
                color = p.text2,
                fontSize = PebbleFont.secondary,
            )
            Text(
                text = display,
                color = p.text,
                fontSize = PebbleFont.secondary,
                fontFamily = MonoFont,
                fontWeight = FontWeight.Medium,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            Icon(
                painter = painterResource(PebbleIcons.ArrowDropDown),
                contentDescription = null,
                tint = p.mute,
                modifier = Modifier.size(18.dp),
            )
        }
        DropdownMenu(
            expanded = expanded,
            onDismissRequest = { expanded = false },
            containerColor = p.card,
        ) {
            options.forEach { opt ->
                DropdownMenuItem(
                    text = {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Text(
                                text = opt.label,
                                color = p.text,
                                fontSize = PebbleFont.secondary,
                                fontFamily = MonoFont,
                            )
                            if (opt.shortSha.isNotBlank()) {
                                Text(
                                    text = opt.shortSha,
                                    color = p.mute,
                                    fontSize = PebbleFont.caption,
                                    fontFamily = MonoFont,
                                )
                            }
                        }
                    },
                    trailingIcon = if (selectedRef == opt.fullRef) {
                        { Icon(painterResource(PebbleIcons.Check), contentDescription = null, tint = p.accent, modifier = Modifier.size(16.dp)) }
                    } else null,
                    onClick = {
                        onSelect(opt.fullRef)
                        expanded = false
                    },
                )
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun ProjectHistoryDiffSheet(
    store: PebbleStore,
    target: ProjectHistoryTarget,
    onDismiss: () -> Unit,
    onFeedback: (String) -> Unit,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    var liveMirror by remember(target) { mutableStateOf(target.mirror) }
    val refOptions = remember(liveMirror) { collectProjectRefs(liveMirror) }

    var activeTab by remember(target) { mutableIntStateOf(if (target.openDiffTab) 1 else 0) }
    var selectedRef by remember(target) {
        mutableStateOf(target.initialRef?.takeIf { it.isNotBlank() } ?: refOptions.firstOrNull()?.fullRef.orEmpty())
    }
    var diffFrom by remember(target) {
        mutableStateOf(target.initialDiffFrom?.takeIf { it.isNotBlank() } ?: refOptions.firstOrNull()?.fullRef.orEmpty())
    }
    var diffTo by remember(target) {
        mutableStateOf(
            target.initialDiffTo?.takeIf { it.isNotBlank() }
                ?: refOptions.getOrNull(1)?.fullRef
                ?: refOptions.firstOrNull()?.fullRef.orEmpty(),
        )
    }

    LaunchedEffect(target.project.config.id) {
        val fresh = runCatching { store.fetchProjectStatus(target.project.config.id) }.getOrNull()
        if (fresh != null) {
            liveMirror = fresh
            val freshRefs = collectProjectRefs(fresh)
            if (selectedRef.isBlank()) {
                selectedRef = freshRefs.firstOrNull()?.fullRef.orEmpty()
            }
            if (diffFrom.isBlank()) {
                diffFrom = freshRefs.firstOrNull()?.fullRef.orEmpty()
            }
            if (diffTo.isBlank()) {
                diffTo = freshRefs.getOrNull(1)?.fullRef ?: freshRefs.firstOrNull()?.fullRef.orEmpty()
            }
        }
    }

    var commits by remember { mutableStateOf<List<ProjectLogEntry>>(emptyList()) }
    var logLoading by remember { mutableStateOf(false) }
    var logError by remember { mutableStateOf("") }

    var diffResult by remember { mutableStateOf<ProjectDiffResult?>(null) }
    var diffLoading by remember { mutableStateOf(false) }
    var diffError by remember { mutableStateOf("") }

    LaunchedEffect(activeTab, selectedRef) {
        if (activeTab != 0 || selectedRef.isBlank()) return@LaunchedEffect
        logLoading = true
        logError = ""
        try {
            commits = store.fetchProjectLog(target.project.config.id, selectedRef, limit = 30).commits
        } catch (e: Throwable) {
            logError = store.projectErrorText(e)
            commits = emptyList()
        } finally {
            logLoading = false
        }
    }

    LaunchedEffect(activeTab, diffFrom, diffTo) {
        if (activeTab != 1 || diffFrom.isBlank() || diffTo.isBlank()) return@LaunchedEffect
        diffLoading = true
        diffError = ""
        try {
            diffResult = store.fetchProjectDiff(target.project.config.id, diffFrom, diffTo)
        } catch (e: Throwable) {
            diffError = store.projectErrorText(e)
            diffResult = null
        } finally {
            diffLoading = false
        }
    }

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
        containerColor = p.page,
    ) {
        Box(
            modifier = Modifier.fillMaxWidth().imePadding().navigationBarsPadding(),
            contentAlignment = Alignment.TopCenter,
        ) {
            Column(
                modifier = Modifier
                    .widthIn(max = 640.dp)
                    .fillMaxWidth()
                    .padding(horizontal = 16.dp),
                verticalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        text = target.project.config.displayName,
                        color = p.text,
                        fontSize = PebbleFont.title,
                        fontWeight = FontWeight.Bold,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f),
                    )
                    TextButton(onClick = onDismiss) {
                        Text(store.t("close"), color = p.accent, fontSize = PebbleFont.body)
                    }
                }

                SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                    val tabs = listOf(store.t("projectHistoryTitle"), store.t("projectDiffTitle"))
                    tabs.forEachIndexed { idx, lbl ->
                        SegmentedButton(
                            selected = activeTab == idx,
                            onClick = { activeTab = idx },
                            shape = SegmentedButtonDefaults.itemShape(idx, tabs.size),
                            label = { Text(lbl, fontSize = PebbleFont.secondary, maxLines = 1) },
                        )
                    }
                }

                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(max = 520.dp)
                        .verticalScroll(rememberScrollState())
                        .padding(bottom = 24.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    if (activeTab == 0) {
                        // History Tab
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            RefPickerDropdown(
                                label = store.t("projectHistoryRefLabel"),
                                options = refOptions,
                                selectedRef = selectedRef,
                                onSelect = { selectedRef = it },
                                modifier = Modifier.weight(1f),
                            )
                            if (selectedRef.isNotBlank()) {
                                IconButton(
                                    onClick = {
                                        copyToClipboard(context, selectedRef)
                                        onFeedback(store.t("projectRefCopied"))
                                    },
                                    modifier = Modifier.size(36.dp),
                                ) {
                                    Icon(
                                        painter = painterResource(PebbleIcons.ContentPaste),
                                        contentDescription = store.t("projectCopyRef"),
                                        tint = p.text2,
                                        modifier = Modifier.size(18.dp),
                                    )
                                }
                            }
                        }

                        if (logError.isNotEmpty()) {
                            StatusTextBanner(logError, error = true)
                        } else if (logLoading) {
                            Row(
                                modifier = Modifier.fillMaxWidth().padding(20.dp),
                                horizontalArrangement = Arrangement.Center,
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                CircularProgressIndicator(modifier = Modifier.size(18.dp), strokeWidth = 2.dp, color = p.accent)
                                Spacer(Modifier.width(8.dp))
                                Text(store.t("loading"), color = p.text2, fontSize = PebbleFont.secondary)
                            }
                        } else if (commits.isEmpty()) {
                            SectionCard {
                                Box(modifier = Modifier.fillMaxWidth().padding(16.dp)) {
                                    Text(store.t("projectHistoryEmpty"), color = p.text2, fontSize = PebbleFont.secondary)
                                }
                            }
                        } else {
                            Text(
                                text = store.t("projectHistoryLimitLabel", mapOf("n" to commits.size)),
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                            )
                            SectionCard {
                                Column(modifier = Modifier.fillMaxWidth()) {
                                    commits.forEachIndexed { idx, c ->
                                        if (idx > 0) CardDivider()
                                        Column(
                                            modifier = Modifier.fillMaxWidth().padding(12.dp),
                                            verticalArrangement = Arrangement.spacedBy(4.dp),
                                        ) {
                                            Row(
                                                modifier = Modifier.fillMaxWidth(),
                                                verticalAlignment = Alignment.CenterVertically,
                                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                                            ) {
                                                TagPill(c.displayShortSha, p.s1, p.accent)
                                                Text(
                                                    text = c.subject.ifBlank { c.displayShortSha },
                                                    color = p.text,
                                                    fontSize = PebbleFont.secondary,
                                                    fontWeight = FontWeight.SemiBold,
                                                    maxLines = 2,
                                                    overflow = TextOverflow.Ellipsis,
                                                    modifier = Modifier.weight(1f),
                                                )
                                                IconButton(
                                                    onClick = {
                                                        copyToClipboard(context, c.sha.ifBlank { c.displayShortSha })
                                                        onFeedback(store.t("projectShaCopied"))
                                                    },
                                                    modifier = Modifier.size(28.dp),
                                                ) {
                                                    Icon(
                                                        painter = painterResource(PebbleIcons.ContentPaste),
                                                        contentDescription = store.t("projectCopySha"),
                                                        tint = p.mute,
                                                        modifier = Modifier.size(15.dp),
                                                    )
                                                }
                                            }
                                            val whenText = formatStamp(c.date).ifBlank { c.date }
                                            val meta = listOf(c.author, whenText).filter { it.isNotBlank() }.joinToString(" · ")
                                            if (meta.isNotBlank()) {
                                                Text(meta, color = p.mute, fontSize = PebbleFont.caption)
                                            }
                                        }
                                    }
                                }
                            }
                        }
                    } else {
                        // Diff Tab
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            Column(
                                modifier = Modifier.weight(1f),
                                verticalArrangement = Arrangement.spacedBy(6.dp),
                            ) {
                                RefPickerDropdown(
                                    label = store.t("projectDiffFromLabel"),
                                    options = refOptions,
                                    selectedRef = diffFrom,
                                    onSelect = { diffFrom = it },
                                )
                                RefPickerDropdown(
                                    label = store.t("projectDiffToLabel"),
                                    options = refOptions,
                                    selectedRef = diffTo,
                                    onSelect = { diffTo = it },
                                )
                            }
                            IconButton(
                                onClick = {
                                    val tmp = diffFrom
                                    diffFrom = diffTo
                                    diffTo = tmp
                                },
                                enabled = diffFrom.isNotBlank() || diffTo.isNotBlank(),
                            ) {
                                Icon(
                                    painter = painterResource(PebbleIcons.SwapVert),
                                    contentDescription = store.t("projectDiffTitle"),
                                    tint = p.accent,
                                    modifier = Modifier.size(20.dp),
                                )
                            }
                        }

                        if (diffError.isNotEmpty()) {
                            StatusTextBanner(diffError, error = true)
                        } else if (diffLoading) {
                            Row(
                                modifier = Modifier.fillMaxWidth().padding(20.dp),
                                horizontalArrangement = Arrangement.Center,
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                CircularProgressIndicator(modifier = Modifier.size(18.dp), strokeWidth = 2.dp, color = p.accent)
                                Spacer(Modifier.width(8.dp))
                                Text(store.t("loading"), color = p.text2, fontSize = PebbleFont.secondary)
                            }
                        } else {
                            val diff = diffResult
                            if (diff == null || (diff.files.isEmpty() && diff.patch.isBlank())) {
                                SectionCard {
                                    Box(modifier = Modifier.fillMaxWidth().padding(16.dp)) {
                                        Text(store.t("projectDiffEmpty"), color = p.text2, fontSize = PebbleFont.secondary)
                                    }
                                }
                            } else {
                                if (diff.truncated) {
                                    StatusTextBanner(store.t("projectDiffTruncated"), error = true)
                                }
                                Text(
                                    text = store.t("projectDiffFilesChanged", mapOf("n" to diff.files.size)),
                                    color = p.mute,
                                    fontSize = PebbleFont.caption,
                                    fontWeight = FontWeight.SemiBold,
                                )
                                if (diff.files.isNotEmpty()) {
                                    SectionCard {
                                        Column(modifier = Modifier.fillMaxWidth()) {
                                            diff.files.forEachIndexed { idx, file ->
                                                if (idx > 0) CardDivider()
                                                Row(
                                                    modifier = Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 8.dp),
                                                    verticalAlignment = Alignment.CenterVertically,
                                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                                ) {
                                                    if (file.status.isNotBlank()) {
                                                        val (sBg, sFg) = when (file.status.uppercase()) {
                                                            "A" -> p.sage to p.sageInk
                                                            "D" -> p.pink to p.pinkInk
                                                            else -> p.s1 to p.text2
                                                        }
                                                        TagPill(file.status, sBg, sFg)
                                                    }
                                                    Text(
                                                        text = file.path,
                                                        color = p.text,
                                                        fontSize = PebbleFont.caption,
                                                        fontFamily = MonoFont,
                                                        maxLines = 1,
                                                        overflow = TextOverflow.Ellipsis,
                                                        modifier = Modifier.weight(1f),
                                                    )
                                                    if (file.additions > 0) {
                                                        Text(
                                                            text = "+${file.additions}",
                                                            color = p.sageInk,
                                                            fontSize = PebbleFont.caption,
                                                            fontFamily = MonoFont,
                                                        )
                                                    }
                                                    if (file.deletions > 0) {
                                                        Text(
                                                            text = "-${file.deletions}",
                                                            color = p.danger,
                                                            fontSize = PebbleFont.caption,
                                                            fontFamily = MonoFont,
                                                        )
                                                    }
                                                }
                                            }
                                        }
                                    }
                                }
                                if (diff.patch.isNotBlank()) {
                                    Box(
                                        modifier = Modifier
                                            .fillMaxWidth()
                                            .clip(PebbleDimens.rowShape)
                                            .background(p.s1)
                                            .horizontalScroll(rememberScrollState())
                                            .padding(10.dp),
                                    ) {
                                        SelectionContainer {
                                            Column(verticalArrangement = Arrangement.spacedBy(1.dp)) {
                                                diff.patch.lineSequence().take(400).forEach { line ->
                                                    val lineColor = when {
                                                        line.startsWith("+") && !line.startsWith("+++") -> p.sageInk
                                                        line.startsWith("-") && !line.startsWith("---") -> p.danger
                                                        line.startsWith("@@") -> p.lilacInk
                                                        else -> p.text2
                                                    }
                                                    Text(
                                                        text = line,
                                                        color = lineColor,
                                                        fontSize = PebbleFont.caption,
                                                        fontFamily = MonoFont,
                                                        softWrap = false,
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
            }
        }
    }
}

@Composable
internal fun RemoveProjectDialog(
    store: PebbleStore,
    project: ProjectView,
    onDismiss: () -> Unit,
    onRemoved: () -> Unit,
    onError: (String) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    var deleteMirror by remember { mutableStateOf(false) }
    var removing by remember { mutableStateOf(false) }

    AlertDialog(
        onDismissRequest = { if (!removing) onDismiss() },
        containerColor = p.card,
        titleContentColor = p.text,
        textContentColor = p.text2,
        title = {
            Text(
                text = store.t("projectRemoveTitle", mapOf("name" to project.config.displayName)),
                fontSize = PebbleFont.title,
                fontWeight = FontWeight.Bold,
            )
        },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
                Text(
                    text = store.t("projectRemoveDesc"),
                    color = p.text2,
                    fontSize = PebbleFont.body,
                )
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(PebbleDimens.rowShape)
                        .clickable(enabled = !removing) { deleteMirror = !deleteMirror }
                        .padding(vertical = 4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Checkbox(
                        checked = deleteMirror,
                        onCheckedChange = { deleteMirror = it },
                        enabled = !removing,
                        colors = CheckboxDefaults.colors(
                            checkedColor = p.danger,
                            checkmarkColor = Color.White,
                        ),
                    )
                    Text(
                        text = store.t("projectRemoveDeleteMirror"),
                        color = p.text,
                        fontSize = PebbleFont.secondary,
                        modifier = Modifier.weight(1f),
                    )
                }
            }
        },
        confirmButton = {
            TextButton(
                onClick = {
                    removing = true
                    scope.launch {
                        try {
                            store.deleteProject(project.config.id, deleteMirror = deleteMirror)
                            onRemoved()
                        } catch (e: Throwable) {
                            removing = false
                            onDismiss()
                            onError(store.projectErrorText(e))
                        }
                    }
                },
                enabled = !removing,
                colors = ButtonDefaults.textButtonColors(contentColor = p.danger),
            ) {
                LoadingContent(loading = removing, color = p.danger) {
                    Text(
                        text = store.t(if (removing) "projectRemoving" else "projectRemove"),
                        fontSize = PebbleFont.body,
                        fontWeight = FontWeight.SemiBold,
                    )
                }
            }
        },
        dismissButton = {
            TextButton(onClick = onDismiss, enabled = !removing) {
                Text(store.t("cancel"), color = p.text2, fontSize = PebbleFont.body)
            }
        },
    )
}
