package ai.pebble.android.ui.bots

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.HarnessInfo
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.ui.settings.ModelInputWithMenu
import ai.pebble.android.ui.theme.BotAccent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.PebbleSwitch
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.pebbleFieldColors
import kotlinx.coroutines.launch

@Composable
internal fun BotTechDetailsCard(
    store: PebbleStore,
    botId: String,
    pal: BotAccent,
    active: BotStatus?,
    detail: BotStatus?,
    loading: Boolean,
    harnesses: List<HarnessInfo>,
    effectiveDefaultModelRaw: String,
    canBindDesktop: Boolean,
    canIsolateBrowser: Boolean,
    desktopTargetOptions: List<Pair<String, String>>,
    projectTargetOptions: List<Pair<String, String>>,
    browserModeOptions: List<Pair<String, String>>,
    editHarness: String,
    onEditHarnessChange: (String) -> Unit,
    editModel: String,
    onEditModelChange: (String) -> Unit,
    editPermMode: String,
    onEditPermModeChange: (String) -> Unit,
    editWorkspaceSandbox: Boolean,
    onEditWorkspaceSandboxChange: (Boolean) -> Unit,
    editDesktopTarget: String,
    onEditDesktopTargetChange: (String) -> Unit,
    editProjectTarget: String,
    onEditProjectTargetChange: (String) -> Unit,
    editBrowserMode: String,
    onEditBrowserModeChange: (String) -> Unit,
    editPrivate: Boolean,
    onEditPrivateChange: (Boolean) -> Unit,
    editRecentMessages: String,
    onEditRecentMessagesChange: (String) -> Unit,
    recentMessagesPlaceholder: String,
    editInst: String,
    onEditInstChange: (String) -> Unit,
    onClose: () -> Unit,
    onOpenFiles: (String) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    var techOpen by remember(botId) { mutableStateOf(false) }
    var harnessMenuOpen by remember(botId) { mutableStateOf(false) }
    var loadingModels by remember(botId) { mutableStateOf(false) }
    var screenMenuOpen by remember(botId) { mutableStateOf(false) }
    var projectMenuOpen by remember(botId) { mutableStateOf(false) }
    var browserMenuOpen by remember(botId) { mutableStateOf(false) }
    var permMenuOpen by remember(botId) { mutableStateOf(false) }

    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .clip(PebbleDimens.rowShape)
                    .clickable { techOpen = !techOpen }
                    .padding(horizontal = 4.dp, vertical = 6.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(store.t("techDetails"), color = p.text, fontSize = PebbleFont.body, fontWeight = FontWeight.Medium, modifier = Modifier.weight(1f))
                Icon(painterResource(if (techOpen) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore), contentDescription = null, tint = p.mute)
            }
            AnimatedVisibility(visible = techOpen) {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Box(modifier = Modifier.fillMaxWidth()) {
                        val currentHarnessLabel = ai.pebble.android.ui.settings.harnessLabelForSelection(editHarness, store)
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(PebbleDimens.rowShape)
                                .clickable(enabled = harnesses.isNotEmpty()) { harnessMenuOpen = true }
                                .padding(vertical = 8.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Text(store.t("statHarness"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                            Text(currentHarnessLabel, color = if (harnesses.isEmpty()) p.mute else p.text2, fontSize = PebbleFont.secondary)
                            if (harnesses.isNotEmpty()) {
                                Icon(painterResource(PebbleIcons.ExpandMore), contentDescription = null, tint = p.mute, modifier = Modifier.size(18.dp))
                            }
                        }
                        DropdownMenu(
                            expanded = harnessMenuOpen,
                            onDismissRequest = { harnessMenuOpen = false },
                            containerColor = p.card,
                        ) {
                            harnesses.forEach { h ->
                                DropdownMenuItem(
                                    text = { Text(h.title, color = p.text, fontSize = PebbleFont.body) },
                                    trailingIcon = if (editHarness == h.id) {
                                        { Icon(painterResource(PebbleIcons.Check), contentDescription = null, tint = pal.accent, modifier = Modifier.size(16.dp)) }
                                    } else {
                                        null
                                    },
                                    onClick = {
                                        harnessMenuOpen = false
                                        if (h.id != editHarness) {
                                            onEditHarnessChange(h.id)
                                            onEditModelChange("")
                                            onEditPermModeChange(store.clampPermissionMode(editPermMode, h.id))
                                            if (!store.supportsNativeSandbox(h.id)) {
                                                onEditWorkspaceSandboxChange(false)
                                            }
                                            scope.launch { runCatching { store.loadModels(h.id) } }
                                        }
                                    },
                                )
                            }
                        }
                    }
                    Text(store.t("statModel"), color = p.text2, fontSize = PebbleFont.secondary)
                    ModelInputWithMenu(
                        value = editModel,
                        placeholder = store.t("inheritDefaultPh"),
                        harness = editHarness,
                        candidates = store.models[editHarness].orEmpty(),
                        loading = loadingModels,
                        onLoadCandidates = {
                            if (editHarness.isNotEmpty() && !loadingModels) {
                                loadingModels = true
                                scope.launch {
                                    try {
                                        store.loadModels(editHarness)
                                    } finally {
                                        loadingModels = false
                                    }
                                }
                            }
                        },
                        onRefreshCandidates = {
                            if (editHarness.isNotEmpty() && !loadingModels) {
                                loadingModels = true
                                scope.launch {
                                    try {
                                        store.loadModels(editHarness, force = true)
                                    } finally {
                                        loadingModels = false
                                    }
                                }
                            }
                        },
                        onValueChange = { onEditModelChange(it) },
                        store = store,
                        title = store.t("statModel"),
                        resolvedDefaultModel = effectiveDefaultModelRaw,
                        accentColor = pal.accent,
                    )
                    val permModes = store.supportedPermissionModes(editHarness)
                    val activePermMode = store.clampPermissionMode(editPermMode, editHarness)
                    if (permModes.size <= 1) {
                        val onlyMode = permModes.firstOrNull() ?: "auto"
                        Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            DetailRow(store.t("permMode"), store.t("permMode_$onlyMode"))
                            Text(
                                store.t("permModeUnsupported", mapOf("mode" to store.t("permMode_$onlyMode"))),
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                            )
                        }
                    } else {
                        Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Box(modifier = Modifier.fillMaxWidth()) {
                                Row(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .clip(PebbleDimens.rowShape)
                                        .clickable { permMenuOpen = true }
                                        .padding(vertical = 8.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    Text(store.t("permMode"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                                    Text(
                                        text = store.t("permMode_$activePermMode"),
                                        color = p.text2,
                                        fontSize = PebbleFont.secondary,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                    Icon(painterResource(PebbleIcons.ExpandMore), contentDescription = null, tint = p.mute, modifier = Modifier.size(18.dp))
                                }
                                DropdownMenu(
                                    expanded = permMenuOpen,
                                    onDismissRequest = { permMenuOpen = false },
                                    containerColor = p.card,
                                ) {
                                    permModes.forEach { m ->
                                        DropdownMenuItem(
                                            text = { Text(store.t("permMode_$m"), color = p.text, fontSize = PebbleFont.body) },
                                            trailingIcon = {
                                                if (activePermMode == m) {
                                                    Icon(painterResource(PebbleIcons.Check), contentDescription = null, tint = pal.accent, modifier = Modifier.size(16.dp))
                                                }
                                            },
                                            onClick = {
                                                onEditPermModeChange(m)
                                                permMenuOpen = false
                                            },
                                        )
                                    }
                                }
                            }
                            Text(store.t("permDesc_$activePermMode"), color = p.mute, fontSize = PebbleFont.caption)
                        }
                    }
                    val sandboxSupported = store.supportsNativeSandbox(editHarness)
                    Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(12.dp),
                        ) {
                            Text(
                                text = store.t("botWorkspaceSandbox"),
                                color = if (sandboxSupported) p.text else p.mute,
                                fontSize = PebbleFont.body,
                                modifier = Modifier.weight(1f),
                            )
                            PebbleSwitch(
                                checked = sandboxSupported && editWorkspaceSandbox,
                                enabled = sandboxSupported,
                                onCheckedChange = { onEditWorkspaceSandboxChange(it) },
                            )
                        }
                        Text(
                            text = store.t(if (sandboxSupported) "botWorkspaceSandboxHint" else "botWorkspaceSandboxUnsupported"),
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                        )
                    }
                    val archivedText = store.t("archivedCount", mapOf("n" to (active?.archivedSessions ?: 0))) +
                        if (active?.privateSessions == true) store.t("privateTag") else ""
                    DetailRow(store.t("statArchived"), archivedText)
                    Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Text(store.t("workspaceDir"), color = p.text2, fontSize = PebbleFont.secondary)
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(PebbleDimens.rowShape)
                                .clickable {
                                    onClose()
                                    onOpenFiles(botId)
                                }
                                .padding(vertical = 4.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            Text(
                                text = active?.workspace ?: "-",
                                color = pal.accent,
                                fontSize = PebbleFont.secondary,
                                fontFamily = MonoFont,
                                maxLines = 1,
                                overflow = TextOverflow.MiddleEllipsis,
                                modifier = Modifier.weight(1f),
                            )
                            Icon(
                                painter = painterResource( PebbleIcons.Folder),
                                contentDescription = store.t("workspaceFiles"),
                                tint = pal.accent,
                                modifier = Modifier.size(16.dp),
                            )
                        }
                    }
                    Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Box(modifier = Modifier.fillMaxWidth()) {
                            val currentProjectLabel = projectTargetOptions.firstOrNull { it.first == editProjectTarget }?.second ?: editProjectTarget
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .clip(PebbleDimens.rowShape)
                                    .clickable { projectMenuOpen = true }
                                    .padding(vertical = 8.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                Text(store.t("botProjectTarget"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                                Text(
                                    text = currentProjectLabel,
                                    color = p.text2,
                                    fontSize = PebbleFont.secondary,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                    modifier = Modifier.widthIn(max = 170.dp),
                                )
                                Icon(painterResource(PebbleIcons.ExpandMore), contentDescription = null, tint = p.mute, modifier = Modifier.size(18.dp))
                            }
                            DropdownMenu(
                                expanded = projectMenuOpen,
                                onDismissRequest = { projectMenuOpen = false },
                                containerColor = p.card,
                            ) {
                                projectTargetOptions.forEach { (id, label) ->
                                    DropdownMenuItem(
                                        text = { Text(label, color = p.text, fontSize = PebbleFont.body) },
                                        trailingIcon = {
                                            if (editProjectTarget == id) {
                                                Icon(painterResource(PebbleIcons.Check), contentDescription = null, tint = pal.accent, modifier = Modifier.size(16.dp))
                                            }
                                        },
                                        onClick = {
                                            onEditProjectTargetChange(id)
                                            projectMenuOpen = false
                                        },
                                    )
                                }
                            }
                        }
                        Text(store.t("botProjectTargetHint"), color = p.mute, fontSize = PebbleFont.caption)
                    }
                    if (canBindDesktop) {
                        Box(modifier = Modifier.fillMaxWidth()) {
                            val currentScreenLabel = desktopTargetOptions.firstOrNull { it.first == editDesktopTarget }?.second ?: editDesktopTarget
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .clip(PebbleDimens.rowShape)
                                    .clickable { screenMenuOpen = true }
                                    .padding(vertical = 8.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                Text(store.t("botDesktopTarget"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                                Text(
                                    text = currentScreenLabel,
                                    color = p.text2,
                                    fontSize = PebbleFont.secondary,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                    modifier = Modifier.widthIn(max = 170.dp),
                                )
                                Icon(painterResource(PebbleIcons.ExpandMore), contentDescription = null, tint = p.mute, modifier = Modifier.size(18.dp))
                            }
                            DropdownMenu(
                                expanded = screenMenuOpen,
                                onDismissRequest = { screenMenuOpen = false },
                                containerColor = p.card,
                            ) {
                                desktopTargetOptions.forEach { (id, label) ->
                                    DropdownMenuItem(
                                        text = { Text(label, color = p.text, fontSize = PebbleFont.body) },
                                        trailingIcon = {
                                            if (editDesktopTarget == id) {
                                                Icon(painterResource(PebbleIcons.Check), contentDescription = null, tint = pal.accent, modifier = Modifier.size(16.dp))
                                            }
                                        },
                                        onClick = {
                                            onEditDesktopTargetChange(id)
                                            screenMenuOpen = false
                                        },
                                    )
                                }
                            }
                        }
                    }
                    if (canIsolateBrowser) {
                        Box(modifier = Modifier.fillMaxWidth()) {
                            val currentBrowserLabel = browserModeOptions.firstOrNull { it.first == editBrowserMode }?.second ?: editBrowserMode
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .clip(PebbleDimens.rowShape)
                                    .clickable { browserMenuOpen = true }
                                    .padding(vertical = 8.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                Text(store.t("botBrowserMode"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                                Text(
                                    text = currentBrowserLabel,
                                    color = p.text2,
                                    fontSize = PebbleFont.secondary,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                    modifier = Modifier.widthIn(max = 170.dp),
                                )
                                Icon(painterResource(PebbleIcons.ExpandMore), contentDescription = null, tint = p.mute, modifier = Modifier.size(18.dp))
                            }
                            DropdownMenu(
                                expanded = browserMenuOpen,
                                onDismissRequest = { browserMenuOpen = false },
                                containerColor = p.card,
                            ) {
                                browserModeOptions.forEach { (id, label) ->
                                    DropdownMenuItem(
                                        text = { Text(label, color = p.text, fontSize = PebbleFont.body) },
                                        trailingIcon = {
                                            if (editBrowserMode == id) {
                                                Icon(painterResource(PebbleIcons.Check), contentDescription = null, tint = pal.accent, modifier = Modifier.size(16.dp))
                                            }
                                        },
                                        onClick = {
                                            onEditBrowserModeChange(id)
                                            browserMenuOpen = false
                                        },
                                    )
                                }
                            }
                        }
                    }
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Text(store.t("privateSessions"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                        PebbleSwitch(checked = editPrivate, onCheckedChange = { onEditPrivateChange(it) })
                    }
                    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        Text(store.t("botRecentMessagesLabel"), color = p.text2, fontSize = PebbleFont.secondary)
                        OutlinedTextField(
                            value = editRecentMessages,
                            onValueChange = { next ->
                                onEditRecentMessagesChange(next.filter { it.isDigit() }.take(3))
                            },
                            placeholder = {
                                Text(
                                    text = recentMessagesPlaceholder,
                                    fontFamily = MonoFont,
                                    fontSize = PebbleFont.secondary,
                                )
                            },
                            trailingIcon = if (editRecentMessages.isNotEmpty()) {
                                {
                                    IconButton(onClick = { onEditRecentMessagesChange("") }) {
                                        Icon(
                                            painter = painterResource(PebbleIcons.Close),
                                            contentDescription = store.t("clear"),
                                            tint = p.mute,
                                            modifier = Modifier.size(16.dp),
                                        )
                                    }
                                }
                            } else {
                                null
                            },
                            singleLine = true,
                            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                            textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                            shape = PebbleDimens.rowShape,
                            colors = pebbleFieldColors(),
                            modifier = Modifier.fillMaxWidth(),
                        )
                        Text(
                            text = store.t("botRecentMessagesHint"),
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                        )
                    }
                    Text("AGENTS.md", color = p.text2, fontSize = PebbleFont.secondary)
                    if (loading && detail == null) {
                        CircularProgressIndicator(modifier = Modifier.size(20.dp), strokeWidth = 2.dp, color = p.accent)
                    } else {
                        OutlinedTextField(
                            value = editInst,
                            onValueChange = { onEditInstChange(it) },
                            placeholder = { Text(store.t("agentsPh"), fontFamily = MonoFont) },
                            textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                            minLines = 5,
                            maxLines = 16,
                            shape = PebbleDimens.rowShape,
                            colors = pebbleFieldColors(),
                            modifier = Modifier.fillMaxWidth(),
                        )
                    }
                }
            }
        }
    }
}
