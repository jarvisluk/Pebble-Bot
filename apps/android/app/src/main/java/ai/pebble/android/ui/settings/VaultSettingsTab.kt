package ai.pebble.android.ui.settings

import android.net.Uri
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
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
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.FilterChip
import androidx.compose.material3.FilterChipDefaults
import androidx.compose.material3.Icon
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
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
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.VaultExportRequest
import ai.pebble.android.data.VaultExportResult
import ai.pebble.android.data.VaultImportRequest
import ai.pebble.android.data.VaultImportResult
import ai.pebble.android.data.VaultInstallAgentResult
import ai.pebble.android.data.VaultItemSummary
import ai.pebble.android.data.VaultRevealedItem
import ai.pebble.android.data.VaultUpsertInput
import ai.pebble.android.ui.nav.PebbleRouter
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.ConfirmItem
import ai.pebble.android.ui.theme.LoadingContent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.PebbleSwitch
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.StatusIndicator
import ai.pebble.android.ui.theme.StatusTextBanner
import ai.pebble.android.ui.theme.copyToClipboard
import ai.pebble.android.ui.theme.pebbleFieldColors
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

private enum class VaultFilter(val raw: String, val labelKey: String) {
    ALL("all", "vaultFilterAll"),
    SYSTEM("system_key", "vaultFilterSystem"),
    SSH("ssh_key", "vaultFilterSsh"),
    LOGIN("website_login", "vaultFilterLogin"),
}

private enum class VaultEditorCategory(val raw: String, val labelKey: String) {
    WEBSITE_LOGIN("website_login", "vaultKindWebsiteLogin"),
    SSH_KEY("ssh_key", "vaultKindSshKey"),
    API_ENV("api_env", "vaultKindApiEnv"),
    OS_PASSWORD("os_password", "vaultKindOsPassword"),
}

internal fun parseVaultEnvText(text: String): Map<String, String> {
    val out = LinkedHashMap<String, String>()
    for (rawLine in text.lineSequence()) {
        var line = rawLine.trim()
        if (line.isEmpty() || line.startsWith("#")) continue
        if (line.startsWith("export ")) {
            line = line.removePrefix("export ").trim()
        }
        val eq = line.indexOf('=')
        if (eq <= 0) continue
        val key = line.substring(0, eq).trim()
        var value = line.substring(eq + 1).trim()
        if (value.length >= 2 &&
            ((value.startsWith("\"") && value.endsWith("\"")) ||
                (value.startsWith("'") && value.endsWith("'")))
        ) {
            value = value.substring(1, value.length - 1)
        }
        if (key.isNotEmpty()) {
            out[key] = value
        }
    }
    return out
}

internal fun formatVaultEnvText(env: Map<String, String>?): String {
    if (env.isNullOrEmpty()) return ""
    return env.keys.sorted().joinToString("\n") { k -> "$k=${env[k].orEmpty()}" }
}

@OptIn(ExperimentalLayoutApi::class, ExperimentalMaterial3Api::class)
@Composable
fun VaultSettingsTab(
    store: PebbleStore,
    router: PebbleRouter,
    onError: (String) -> Unit,
    onSaved: (String) -> Unit,
    onConfirm: (ConfirmItem) -> Unit,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()

    var filter by remember { mutableStateOf(VaultFilter.ALL) }
    var query by remember { mutableStateOf("") }
    val revealedMap = remember { mutableStateMapOf<String, VaultRevealedItem>() }
    var revealingId by remember { mutableStateOf<String?>(null) }
    var installingAgent by remember { mutableStateOf(false) }
    var agentInstallInfo by remember { mutableStateOf<VaultInstallAgentResult?>(null) }

    var showEditor by remember { mutableStateOf(false) }
    var editingItem by remember { mutableStateOf<VaultItemSummary?>(null) }
    var initialEditorCategory by remember { mutableStateOf(VaultEditorCategory.WEBSITE_LOGIN) }

    var showImportSheet by remember { mutableStateOf(false) }
    var showExportSheet by remember { mutableStateOf(false) }
    var pendingExportContent by remember { mutableStateOf<String?>(null) }

    val saveExportLauncher = rememberLauncherForActivityResult(
        ActivityResultContracts.CreateDocument("*/*"),
    ) { uri: Uri? ->
        val content = pendingExportContent
        pendingExportContent = null
        if (uri == null || content == null) return@rememberLauncherForActivityResult
        runCatching {
            context.contentResolver.openOutputStream(uri)?.bufferedWriter(Charsets.UTF_8)?.use {
                it.write(content)
            }
        }.onSuccess {
            onError("")
            onSaved(store.t("vaultExportedToast"))
        }.onFailure { err ->
            onError(err.message ?: store.t("vaultExportTitle"))
        }
    }

    LaunchedEffect(store.isConnected, store.activeServer?.id, store.vaultRefreshSeq) {
        if (!store.isConnected || !store.supports("vault")) return@LaunchedEffect
        runCatching {
            store.refreshVault(quiet = store.vaultItems.isNotEmpty())
        }.onFailure { err ->
            onError(err.message ?: "")
        }
        runCatching { store.refreshNodes() }
    }

    val hasRevealedTotp = revealedMap.values.any { it.item.hasTotp }
    LaunchedEffect(hasRevealedTotp) {
        if (!hasRevealedTotp) return@LaunchedEffect
        while (true) {
            delay(5000)
            val ids = revealedMap.values.filter { it.item.hasTotp }.map { it.item.id }
            if (ids.isEmpty()) break
            for (id in ids) {
                runCatching { store.revealVaultItem(id) }.getOrNull()?.let { fresh ->
                    if (revealedMap.containsKey(id)) {
                        revealedMap[id] = fresh
                    }
                }
            }
        }
    }

    if (!store.isConnected) {
        SectionCard {
            Text(
                text = store.t("notConnectedHost"),
                color = p.mute,
                fontSize = PebbleFont.body,
                modifier = Modifier.padding(16.dp),
            )
        }
        return
    }

    if (!store.supports("vault")) {
        SectionCard {
            Text(
                text = store.t("vaultNotSupported"),
                color = p.mute,
                fontSize = PebbleFont.body,
                modifier = Modifier.padding(16.dp),
            )
        }
        return
    }

    val filteredItems = remember(store.vaultItems, filter, query) {
        val q = query.trim().lowercase()
        store.vaultItems.filter { item ->
            if (filter != VaultFilter.ALL && item.kind != filter.raw) return@filter false
            if (q.isEmpty()) return@filter true
            val hay = buildString {
                append(item.title).append(' ')
                append(item.subtitle.orEmpty()).append(' ')
                append(item.username.orEmpty()).append(' ')
                append(item.url.orEmpty()).append(' ')
                append(item.sshHost.orEmpty()).append(' ')
                append(item.targetNodeId.orEmpty()).append(' ')
                append(item.sshFingerprint.orEmpty()).append(' ')
                append(item.hosts.joinToString(" ")).append(' ')
                append(item.envKeys.joinToString(" "))
            }.lowercase()
            hay.contains(q)
        }
    }

    fun categoryLabel(item: VaultItemSummary): String = when (item.kind) {
        "ssh_key" -> store.t("vaultKindSshKey")
        "website_login" -> store.t("vaultKindWebsiteLogin")
        else -> if (item.subkind == "os_password") store.t("vaultKindOsPassword") else store.t("vaultKindApiEnv")
    }

    fun copyValue(text: String) {
        if (text.isEmpty()) return
        copyToClipboard(context, text)
        onError("")
        onSaved(store.t("copied"))
    }

    val subTabs = listOf(
        VaultSubTab.CREDENTIALS to store.t("vaultSubCredentials"),
        VaultSubTab.BRIDGE to store.t("vaultSubBridge"),
    )
    SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
        subTabs.forEachIndexed { idx, (sub, label) ->
            SegmentedButton(
                selected = router.vaultSubTab == sub,
                onClick = { router.vaultSubTab = sub },
                shape = SegmentedButtonDefaults.itemShape(idx, subTabs.size),
                label = {
                    Text(
                        text = label,
                        fontSize = PebbleFont.secondary,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                },
            )
        }
    }

    if (router.vaultSubTab == VaultSubTab.BRIDGE) {
        SectionHeader(store.t("vaultExternalTitle"))
        SectionCard {
            Column(
                modifier = Modifier.padding(16.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Text(store.t("vaultExternalToggle"), color = p.text, fontSize = PebbleFont.body)
                        Text(store.t("vaultExternalToggleDesc"), color = p.mute, fontSize = PebbleFont.caption)
                    }
                    PebbleSwitch(
                        checked = store.vaultStatus?.externalAgentEnabled ?: true,
                        onCheckedChange = { enabled ->
                            scope.launch {
                                runCatching { store.updateVaultConfig(externalAgentEnabled = enabled) }
                                    .onFailure { onError(it.message ?: "") }
                            }
                        },
                    )
                }

                CardDivider()

                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Text(store.t("vaultSshAgentToggle"), color = p.text, fontSize = PebbleFont.body)
                        val sockPath = store.vaultStatus?.sshAgentSockPath
                        if (!sockPath.isNullOrBlank() && store.vaultStatus?.sshAgentSockEnabled == true) {
                            Text(
                                text = "SSH_AUTH_SOCK=$sockPath",
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                                fontFamily = MonoFont,
                            )
                        } else {
                            Text(store.t("vaultSshAgentDesc"), color = p.mute, fontSize = PebbleFont.caption)
                        }
                    }
                    PebbleSwitch(
                        checked = store.vaultStatus?.sshAgentSockEnabled ?: false,
                        onCheckedChange = { enabled ->
                            scope.launch {
                                runCatching { store.updateVaultConfig(sshAgentSockEnabled = enabled) }
                                    .onFailure { onError(it.message ?: "") }
                            }
                        },
                    )
                }

                CardDivider()

                FilledTonalButton(
                    onClick = {
                        if (installingAgent) return@FilledTonalButton
                        installingAgent = true
                        scope.launch {
                            runCatching { store.installVaultExternalAgent() }
                                .onSuccess { res ->
                                    agentInstallInfo = res
                                    onError("")
                                    onSaved(store.t("vaultInstallAgentDone"))
                                }
                                .onFailure { onError(it.message ?: "") }
                            installingAgent = false
                        }
                    },
                    enabled = !installingAgent,
                ) {
                    LoadingContent(loading = installingAgent, color = p.text) {
                        Text(store.t("vaultInstallAgentBtn"), fontSize = PebbleFont.secondary)
                    }
                }

                agentInstallInfo?.let { info ->
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(PebbleDimens.rowShape)
                            .background(p.s1)
                            .padding(12.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Text(
                                text = store.t("vaultMcpSnippetLabel"),
                                color = p.text2,
                                fontSize = PebbleFont.caption,
                                fontWeight = FontWeight.SemiBold,
                                modifier = Modifier.weight(1f),
                            )
                            TextButton(onClick = { copyValue(info.mcpConfigJson) }) {
                                Text(store.t("copy"), fontSize = PebbleFont.caption, color = p.text)
                            }
                        }
                        SelectionContainer {
                            Text(
                                text = info.mcpConfigJson,
                                color = p.text,
                                fontSize = PebbleFont.caption,
                                fontFamily = MonoFont,
                            )
                        }
                    }
                }
            }
        }
        Text(
            text = store.t("vaultExternalDesc"),
            color = p.mute,
            fontSize = PebbleFont.caption,
            lineHeight = PebbleFont.caption * 1.4f,
            modifier = Modifier.padding(horizontal = 14.dp, vertical = 2.dp),
        )
        return
    }

    Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
        SectionCard {
            Column(
                modifier = Modifier.padding(16.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        text = store.t("vaultTitle"),
                        color = p.text,
                        fontSize = PebbleFont.cardTitle,
                        fontWeight = FontWeight.SemiBold,
                    )
                    Spacer(Modifier.weight(1f))
                    Text(
                        text = store.t("vaultCount", mapOf("n" to store.vaultItems.size)),
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.Medium,
                    )
                }

                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Button(
                        onClick = {
                            editingItem = null
                            initialEditorCategory = when (filter) {
                                VaultFilter.SSH -> VaultEditorCategory.SSH_KEY
                                VaultFilter.SYSTEM -> VaultEditorCategory.API_ENV
                                else -> VaultEditorCategory.WEBSITE_LOGIN
                            }
                            showEditor = true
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
                        Spacer(Modifier.size(4.dp))
                        Text(store.t("vaultAdd"), fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                    }

                    FilledTonalButton(onClick = { showImportSheet = true }) {
                        Text(store.t("vaultImport"), fontSize = PebbleFont.secondary)
                    }

                    FilledTonalButton(
                        onClick = { showExportSheet = true },
                        enabled = store.vaultItems.isNotEmpty(),
                    ) {
                        Text(store.t("vaultExport"), fontSize = PebbleFont.secondary)
                    }

                    OutlinedButton(
                        onClick = {
                            scope.launch {
                                runCatching { store.refreshVault(quiet = false) }
                                    .onFailure { onError(it.message ?: "") }
                            }
                        },
                        enabled = !store.vaultLoading,
                    ) {
                        LoadingContent(loading = store.vaultLoading, color = p.text) {
                            Text(store.t("refresh"), fontSize = PebbleFont.secondary, color = p.text)
                        }
                    }
                }

                val filterEntries = VaultFilter.entries
                SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                    filterEntries.forEachIndexed { idx, tab ->
                        SegmentedButton(
                            selected = filter == tab,
                            onClick = { filter = tab },
                            shape = SegmentedButtonDefaults.itemShape(idx, filterEntries.size),
                            label = {
                                Text(
                                    text = store.t(tab.labelKey),
                                    fontSize = PebbleFont.caption,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            },
                        )
                    }
                }

                OutlinedTextField(
                    value = query,
                    onValueChange = { query = it },
                    singleLine = true,
                    placeholder = {
                        Text(store.t("vaultSearchPh"), color = p.mute, fontSize = PebbleFont.secondary)
                    },
                    leadingIcon = {
                        Icon(
                            painter = painterResource(PebbleIcons.Search),
                            contentDescription = null,
                            tint = p.mute,
                            modifier = Modifier.size(18.dp),
                        )
                    },
                    textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body),
                    shape = PebbleDimens.rowShape,
                    colors = pebbleFieldColors(),
                    modifier = Modifier.fillMaxWidth(),
                )
            }
        }

        Text(
            text = store.t("vaultDesc"),
            color = p.mute,
            fontSize = PebbleFont.caption,
            lineHeight = PebbleFont.caption * 1.4f,
            modifier = Modifier.padding(horizontal = 14.dp),
        )

        SectionCard {
            when {
                store.vaultLoading && store.vaultItems.isEmpty() -> {
                    Text(
                        text = store.t("loading"),
                        color = p.mute,
                        fontSize = PebbleFont.secondary,
                        modifier = Modifier.padding(16.dp),
                    )
                }
                store.vaultItems.isEmpty() -> {
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(16.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Icon(
                                painter = painterResource(PebbleIcons.VpnKey),
                                contentDescription = null,
                                tint = p.text2,
                                modifier = Modifier.size(18.dp),
                            )
                            Text(
                                text = store.t("vaultEmptyTitle"),
                                color = p.text,
                                fontSize = PebbleFont.body,
                                fontWeight = FontWeight.SemiBold,
                            )
                        }
                        Text(
                            text = store.t("vaultEmptyDesc"),
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                            lineHeight = PebbleFont.caption * 1.4f,
                        )
                    }
                }
                filteredItems.isEmpty() -> {
                    Text(
                        text = store.t("vaultEmptyFiltered"),
                        color = p.mute,
                        fontSize = PebbleFont.secondary,
                        modifier = Modifier.padding(16.dp),
                    )
                }
                else -> {
                    Column {
                        filteredItems.forEachIndexed { idx, item ->
                            if (idx > 0) CardDivider()
                            val revealed = revealedMap[item.id]
                            val metaParts = buildList {
                                add(categoryLabel(item))
                                if (item.hasTotp) add(store.t("vaultBadgeTotp"))
                                item.subtitle?.takeIf { it.isNotBlank() }?.let(::add)
                                item.targetNodeId?.takeIf { it.isNotBlank() }?.let(::add)
                                item.lastUsedBy?.takeIf { it.isNotBlank() }?.let {
                                    add(store.t("vaultLastUsed", mapOf("actor" to it)))
                                }
                            }

                            Column(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .padding(horizontal = 16.dp, vertical = 12.dp),
                                verticalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    Text(
                                        text = item.title,
                                        color = p.text,
                                        fontSize = PebbleFont.body,
                                        fontWeight = FontWeight.SemiBold,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                        modifier = Modifier.weight(1f),
                                    )
                                    StatusIndicator(
                                        text = store.t(if (item.autoApprove) "vaultBadgeAuto" else "vaultBadgeConfirm"),
                                        color = if (item.autoApprove) p.sageInk else p.mute,
                                        showDot = item.autoApprove,
                                    )
                                }

                                Text(
                                    text = metaParts.joinToString(" · "),
                                    color = p.mute,
                                    fontSize = PebbleFont.caption,
                                    maxLines = 2,
                                    overflow = TextOverflow.Ellipsis,
                                )

                                FlowRow(
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                    verticalArrangement = Arrangement.spacedBy(6.dp),
                                ) {
                                    if (item.kind == "ssh_key" && !item.sshPublicKey.isNullOrBlank()) {
                                        OutlinedButton(
                                            onClick = { copyValue(item.sshPublicKey) },
                                            contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                                        ) {
                                            Text(store.t("vaultCopyPub"), fontSize = PebbleFont.caption, color = p.text)
                                        }
                                    }

                                    OutlinedButton(
                                        onClick = {
                                            if (revealed != null) {
                                                revealedMap.remove(item.id)
                                            } else {
                                                revealingId = item.id
                                                scope.launch {
                                                    runCatching { store.revealVaultItem(item.id) }
                                                        .onSuccess { revealedMap[item.id] = it }
                                                        .onFailure { onError(it.message ?: "") }
                                                    revealingId = null
                                                }
                                            }
                                        },
                                        enabled = revealingId != item.id,
                                        contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                                    ) {
                                        Text(
                                            text = store.t(if (revealed != null) "vaultHide" else "vaultReveal"),
                                            fontSize = PebbleFont.caption,
                                            color = p.text,
                                        )
                                    }

                                    OutlinedButton(
                                        onClick = {
                                            editingItem = item
                                            showEditor = true
                                        },
                                        contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                                    ) {
                                        Text(store.t("vaultActionEdit"), fontSize = PebbleFont.caption, color = p.text)
                                    }

                                    OutlinedButton(
                                        onClick = {
                                            onConfirm(
                                                ConfirmItem(
                                                    title = store.t("vaultDeleteConfirmTitle"),
                                                    message = store.t("vaultDeleteConfirmBody", mapOf("title" to item.title)),
                                                    destructive = true,
                                                    onConfirm = {
                                                        scope.launch {
                                                            runCatching { store.deleteVaultItem(item.id) }
                                                                .onSuccess {
                                                                    revealedMap.remove(item.id)
                                                                    onError("")
                                                                    onSaved(store.t("vaultDeletedToast"))
                                                                }
                                                                .onFailure { onError(it.message ?: "") }
                                                        }
                                                    },
                                                ),
                                            )
                                        },
                                        contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                                    ) {
                                        Text(store.t("vaultActionDelete"), fontSize = PebbleFont.caption, color = p.danger)
                                    }
                                }

                                if (revealed != null) {
                                    VaultRevealedCard(
                                        store = store,
                                        revealed = revealed,
                                        onCopy = ::copyValue,
                                    )
                                }
                            }
                        }
                    }
                }
            }
        }
    }

    if (showEditor) {
        VaultEditorBottomSheet(
            store = store,
            initialCategory = initialEditorCategory,
            editingItem = editingItem,
            onDismiss = { showEditor = false },
            onSavedItem = { savedItem ->
                showEditor = false
                revealedMap.remove(savedItem.id)
                onError("")
                onSaved(store.t("vaultSavedToast"))
                if (editingItem == null && savedItem.kind == "ssh_key" && !savedItem.sshPublicKey.isNullOrBlank()) {
                    scope.launch {
                        runCatching { store.revealVaultItem(savedItem.id) }
                            .onSuccess { revealedMap[savedItem.id] = it }
                    }
                }
            },
        )
    }

    if (showImportSheet) {
        VaultImportBottomSheet(
            store = store,
            onDismiss = { showImportSheet = false },
            onImported = { res ->
                showImportSheet = false
                onError("")
                onSaved(
                    store.t(
                        "vaultImportSuccess",
                        mapOf("added" to res.added, "updated" to res.updated, "skipped" to res.skipped),
                    ),
                )
            },
        )
    }

    if (showExportSheet) {
        VaultExportBottomSheet(
            store = store,
            onDismiss = { showExportSheet = false },
            onExportReady = { res ->
                showExportSheet = false
                pendingExportContent = res.content
                saveExportLauncher.launch(res.filename.ifBlank { "backup.pebble-vault" })
            },
        )
    }
}

@Composable
private fun VaultRevealedCard(
    store: PebbleStore,
    revealed: VaultRevealedItem,
    onCopy: (String) -> Unit,
) {
    val p = LocalPalette.current
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .clip(PebbleDimens.rowShape)
            .background(p.s1)
            .padding(12.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        revealed.totpCode?.takeIf { it.isNotBlank() }?.let { code ->
            VaultSecretRow(
                label = store.t("vaultTotpLive", mapOf("seconds" to (revealed.totpRemainingSec ?: 0))),
                value = code,
                copyTitle = store.t("vaultCopyTotp"),
                emphasize = true,
                onCopy = { onCopy(code) },
            )
        }
        revealed.secret.password?.takeIf { it.isNotEmpty() }?.let { pw ->
            VaultSecretRow(
                label = store.t("vaultFieldPassword"),
                value = pw,
                copyTitle = store.t("copy"),
                onCopy = { onCopy(pw) },
            )
        }
        revealed.secret.env?.takeIf { it.isNotEmpty() }?.let { env ->
            env.keys.sorted().forEach { key ->
                val v = env[key].orEmpty()
                VaultSecretRow(
                    label = key,
                    value = v,
                    copyTitle = store.t("copy"),
                    onCopy = { onCopy(v) },
                )
            }
        }
        revealed.item.sshPublicKey?.takeIf { it.isNotBlank() }?.let { pub ->
            VaultSecretRow(
                label = store.t("vaultPublicKey"),
                value = pub,
                copyTitle = store.t("copy"),
                onCopy = { onCopy(pub) },
            )
        }
        revealed.secret.privateKey?.takeIf { it.isNotBlank() }?.let { priv ->
            val preview = priv.lineSequence().take(2).joinToString(" ") + "…"
            VaultSecretRow(
                label = store.t("vaultPrivateKey"),
                value = preview,
                copyTitle = store.t("copy"),
                onCopy = { onCopy(priv) },
            )
        }
        revealed.secret.note?.takeIf { it.isNotBlank() }?.let { note ->
            Text(text = note, color = p.text2, fontSize = PebbleFont.caption)
        }
    }
}

@Composable
private fun VaultSecretRow(
    label: String,
    value: String,
    copyTitle: String,
    emphasize: Boolean = false,
    onCopy: () -> Unit,
) {
    val p = LocalPalette.current
    Row(
        modifier = Modifier.fillMaxWidth(),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(text = label, color = p.mute, fontSize = PebbleFont.caption, fontWeight = FontWeight.Medium)
            SelectionContainer {
                Text(
                    text = value,
                    color = p.text,
                    fontSize = if (emphasize) PebbleFont.body else PebbleFont.caption,
                    fontWeight = if (emphasize) FontWeight.SemiBold else FontWeight.Normal,
                    fontFamily = MonoFont,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
        TextButton(onClick = onCopy) {
            Text(copyTitle, fontSize = PebbleFont.caption, color = p.text)
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
private fun VaultEditorBottomSheet(
    store: PebbleStore,
    initialCategory: VaultEditorCategory,
    editingItem: VaultItemSummary?,
    onDismiss: () -> Unit,
    onSavedItem: (VaultItemSummary) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)

    var category by remember {
        mutableStateOf(
            when (editingItem?.kind) {
                "ssh_key" -> VaultEditorCategory.SSH_KEY
                "website_login" -> VaultEditorCategory.WEBSITE_LOGIN
                "system_key" -> if (editingItem.subkind == "os_password") VaultEditorCategory.OS_PASSWORD else VaultEditorCategory.API_ENV
                else -> initialCategory
            },
        )
    }
    var title by remember { mutableStateOf(editingItem?.title.orEmpty()) }
    var url by remember { mutableStateOf(editingItem?.url.orEmpty()) }
    var username by remember { mutableStateOf(editingItem?.username.orEmpty()) }
    var password by remember { mutableStateOf("") }
    var totpSecret by remember { mutableStateOf("") }
    var envText by remember { mutableStateOf("") }
    var sshGenerate by remember { mutableStateOf(editingItem == null) }
    var privateKey by remember { mutableStateOf("") }
    var passphrase by remember { mutableStateOf("") }
    var sshHost by remember { mutableStateOf(editingItem?.sshHost.orEmpty()) }
    var sshPort by remember { mutableStateOf((editingItem?.sshPort ?: 22).toString()) }
    var targetNodeId by remember { mutableStateOf(editingItem?.targetNodeId.orEmpty()) }
    var note by remember { mutableStateOf("") }
    var autoApprove by remember { mutableStateOf(editingItem?.autoApprove ?: true) }
    var saving by remember { mutableStateOf(false) }
    var formError by remember { mutableStateOf("") }
    var categoryMenuOpen by remember { mutableStateOf(false) }
    var nodeMenuOpen by remember { mutableStateOf(false) }

    val nodeOptions = remember(store.serverInfo?.hostId, store.nodes) {
        val list = ArrayList<Pair<String, String>>()
        val seen = HashSet<String>()
        store.serverInfo?.hostId?.takeIf { it.isNotBlank() }?.let { selfId ->
            seen.add(selfId)
            list.add(selfId to selfId)
        }
        store.nodes.forEach { n ->
            if (seen.add(n.id)) {
                list.add(n.id to (n.name?.takeIf { it.isNotBlank() } ?: n.id))
            }
        }
        list
    }

    LaunchedEffect(editingItem?.id) {
        val item = editingItem ?: return@LaunchedEffect
        runCatching { store.revealVaultItem(item.id) }.getOrNull()?.let { rev ->
            password = rev.secret.password.orEmpty()
            totpSecret = rev.secret.totpSecret.orEmpty()
            envText = formatVaultEnvText(rev.secret.env)
            privateKey = rev.secret.privateKey.orEmpty()
            passphrase = rev.secret.passphrase.orEmpty()
            note = rev.secret.note.orEmpty()
        }
    }

    ModalBottomSheet(
        onDismissRequest = { if (!saving) onDismiss() },
        sheetState = sheetState,
        containerColor = p.card,
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .verticalScroll(rememberScrollState())
                .navigationBarsPadding()
                .imePadding()
                .padding(horizontal = 20.dp, vertical = 12.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Text(
                text = store.t(if (editingItem != null) "vaultEdit" else "vaultAdd"),
                color = p.text,
                fontSize = PebbleFont.title,
                fontWeight = FontWeight.Bold,
            )

            if (formError.isNotEmpty()) {
                StatusTextBanner(text = formError, error = true)
            }

            if (editingItem == null) {
                Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Text(store.t("vaultKindLabel"), color = p.mute, fontSize = PebbleFont.caption, fontWeight = FontWeight.Medium)
                    OutlinedButton(onClick = { categoryMenuOpen = true }, modifier = Modifier.fillMaxWidth()) {
                        Text(store.t(category.labelKey), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                        Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute)
                    }
                    DropdownMenu(expanded = categoryMenuOpen, onDismissRequest = { categoryMenuOpen = false }) {
                        VaultEditorCategory.entries.forEach { cat ->
                            DropdownMenuItem(
                                text = { Text(store.t(cat.labelKey), fontSize = PebbleFont.body) },
                                onClick = {
                                    category = cat
                                    categoryMenuOpen = false
                                },
                            )
                        }
                    }
                }
            }

            OutlinedTextField(
                value = title,
                onValueChange = { title = it },
                singleLine = true,
                label = { Text(store.t("vaultFieldTitle"), fontSize = PebbleFont.caption) },
                placeholder = { Text(store.t("vaultFieldTitlePh"), fontSize = PebbleFont.secondary, color = p.mute) },
                textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body),
                colors = pebbleFieldColors(),
                modifier = Modifier.fillMaxWidth(),
            )

            if (category == VaultEditorCategory.WEBSITE_LOGIN) {
                OutlinedTextField(
                    value = url,
                    onValueChange = { url = it },
                    singleLine = true,
                    label = { Text(store.t("vaultFieldUrl"), fontSize = PebbleFont.caption) },
                    placeholder = { Text("https://github.com", fontSize = PebbleFont.secondary, color = p.mute) },
                    textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body),
                    colors = pebbleFieldColors(),
                    modifier = Modifier.fillMaxWidth(),
                )
                OutlinedTextField(
                    value = username,
                    onValueChange = { username = it },
                    singleLine = true,
                    label = { Text(store.t("vaultFieldUsername"), fontSize = PebbleFont.caption) },
                    textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body),
                    colors = pebbleFieldColors(),
                    modifier = Modifier.fillMaxWidth(),
                )
                OutlinedTextField(
                    value = password,
                    onValueChange = { password = it },
                    singleLine = true,
                    visualTransformation = PasswordVisualTransformation(),
                    label = { Text(store.t("vaultFieldPassword"), fontSize = PebbleFont.caption) },
                    placeholder = if (editingItem != null) {
                        { Text(store.t("vaultFieldPasswordKeepPh"), fontSize = PebbleFont.secondary, color = p.mute) }
                    } else {
                        null
                    },
                    textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body, fontFamily = MonoFont),
                    colors = pebbleFieldColors(),
                    modifier = Modifier.fillMaxWidth(),
                )
                OutlinedTextField(
                    value = totpSecret,
                    onValueChange = { totpSecret = it },
                    singleLine = true,
                    label = { Text(store.t("vaultFieldTotp"), fontSize = PebbleFont.caption) },
                    placeholder = { Text(store.t("vaultFieldTotpPh"), fontSize = PebbleFont.secondary, color = p.mute) },
                    textStyle = TextStyle(color = p.text, fontSize = PebbleFont.secondary, fontFamily = MonoFont),
                    colors = pebbleFieldColors(),
                    modifier = Modifier.fillMaxWidth(),
                )
            }

            if (category == VaultEditorCategory.OS_PASSWORD || category == VaultEditorCategory.API_ENV) {
                Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Text(store.t("vaultFieldTargetNode"), color = p.mute, fontSize = PebbleFont.caption)
                    OutlinedButton(onClick = { nodeMenuOpen = true }, modifier = Modifier.fillMaxWidth()) {
                        val currentLabel = if (targetNodeId.isBlank()) {
                            store.t("vaultAllNodes")
                        } else {
                            nodeOptions.firstOrNull { it.first == targetNodeId }?.second ?: targetNodeId
                        }
                        Text(currentLabel, color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                        Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute)
                    }
                    DropdownMenu(expanded = nodeMenuOpen, onDismissRequest = { nodeMenuOpen = false }) {
                        DropdownMenuItem(
                            text = { Text(store.t("vaultAllNodes"), fontSize = PebbleFont.body) },
                            onClick = {
                                targetNodeId = ""
                                nodeMenuOpen = false
                            },
                        )
                        nodeOptions.forEach { (nid, label) ->
                            DropdownMenuItem(
                                text = { Text(label, fontSize = PebbleFont.body) },
                                onClick = {
                                    targetNodeId = nid
                                    nodeMenuOpen = false
                                },
                            )
                        }
                    }
                }
            }

            if (category == VaultEditorCategory.OS_PASSWORD) {
                OutlinedTextField(
                    value = username,
                    onValueChange = { username = it },
                    singleLine = true,
                    label = { Text(store.t("vaultFieldUsername"), fontSize = PebbleFont.caption) },
                    textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body),
                    colors = pebbleFieldColors(),
                    modifier = Modifier.fillMaxWidth(),
                )
                OutlinedTextField(
                    value = password,
                    onValueChange = { password = it },
                    singleLine = true,
                    visualTransformation = PasswordVisualTransformation(),
                    label = { Text(store.t("vaultFieldPassword"), fontSize = PebbleFont.caption) },
                    textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body, fontFamily = MonoFont),
                    colors = pebbleFieldColors(),
                    modifier = Modifier.fillMaxWidth(),
                )
            }

            if (category == VaultEditorCategory.API_ENV) {
                OutlinedTextField(
                    value = envText,
                    onValueChange = { envText = it },
                    minLines = 4,
                    maxLines = 8,
                    label = { Text(store.t("vaultFieldEnvText"), fontSize = PebbleFont.caption) },
                    placeholder = { Text(store.t("vaultFieldEnvPh"), fontSize = PebbleFont.secondary, color = p.mute) },
                    textStyle = TextStyle(color = p.text, fontSize = PebbleFont.caption, fontFamily = MonoFont),
                    colors = pebbleFieldColors(),
                    modifier = Modifier.fillMaxWidth(),
                )
            }

            if (category == VaultEditorCategory.SSH_KEY) {
                if (editingItem == null) {
                    val sshModes = listOf(
                        true to store.t("vaultFieldSshModeGen"),
                        false to store.t("vaultFieldSshModeImport"),
                    )
                    SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                        sshModes.forEachIndexed { idx, (gen, label) ->
                            SegmentedButton(
                                selected = sshGenerate == gen,
                                onClick = { sshGenerate = gen },
                                shape = SegmentedButtonDefaults.itemShape(idx, sshModes.size),
                                label = {
                                    Text(
                                        text = label,
                                        fontSize = PebbleFont.caption,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                },
                            )
                        }
                    }
                }
                if (editingItem != null || !sshGenerate) {
                    OutlinedTextField(
                        value = privateKey,
                        onValueChange = { privateKey = it },
                        minLines = 4,
                        maxLines = 8,
                        label = { Text(store.t("vaultFieldPrivateKey"), fontSize = PebbleFont.caption) },
                        textStyle = TextStyle(color = p.text, fontSize = PebbleFont.caption, fontFamily = MonoFont),
                        colors = pebbleFieldColors(),
                        modifier = Modifier.fillMaxWidth(),
                    )
                    OutlinedTextField(
                        value = passphrase,
                        onValueChange = { passphrase = it },
                        singleLine = true,
                        visualTransformation = PasswordVisualTransformation(),
                        label = { Text(store.t("vaultFieldPassphrase"), fontSize = PebbleFont.caption) },
                        textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body, fontFamily = MonoFont),
                        colors = pebbleFieldColors(),
                        modifier = Modifier.fillMaxWidth(),
                    )
                }
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    OutlinedTextField(
                        value = username,
                        onValueChange = { username = it },
                        singleLine = true,
                        label = { Text(store.t("vaultFieldUsername"), fontSize = PebbleFont.caption) },
                        textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body),
                        colors = pebbleFieldColors(),
                        modifier = Modifier.weight(1f),
                    )
                    OutlinedTextField(
                        value = sshPort,
                        onValueChange = { sshPort = it },
                        singleLine = true,
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                        label = { Text(store.t("vaultFieldSshPort"), fontSize = PebbleFont.caption) },
                        textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body, fontFamily = MonoFont),
                        colors = pebbleFieldColors(),
                        modifier = Modifier.weight(0.5f),
                    )
                }
                OutlinedTextField(
                    value = sshHost,
                    onValueChange = { sshHost = it },
                    singleLine = true,
                    label = { Text(store.t("vaultFieldSshHost"), fontSize = PebbleFont.caption) },
                    textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body),
                    colors = pebbleFieldColors(),
                    modifier = Modifier.fillMaxWidth(),
                )
            }

            OutlinedTextField(
                value = note,
                onValueChange = { note = it },
                singleLine = true,
                label = { Text(store.t("vaultFieldNote"), fontSize = PebbleFont.caption) },
                textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body),
                colors = pebbleFieldColors(),
                modifier = Modifier.fillMaxWidth(),
            )

            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Text(store.t("vaultAutoApprove"), color = p.text, fontSize = PebbleFont.body)
                    Text(store.t("vaultAutoApproveDesc"), color = p.mute, fontSize = PebbleFont.caption)
                }
                PebbleSwitch(checked = autoApprove, onCheckedChange = { autoApprove = it })
            }

            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.End,
                verticalAlignment = Alignment.CenterVertically,
            ) {
                TextButton(onClick = onDismiss, enabled = !saving) {
                    Text(store.t("cancel"), color = p.text2, fontSize = PebbleFont.secondary)
                }
                Spacer(Modifier.size(8.dp))
                Button(
                    onClick = {
                        if (saving) return@Button
                        saving = true
                        formError = ""
                        val kind = when (category) {
                            VaultEditorCategory.WEBSITE_LOGIN -> "website_login"
                            VaultEditorCategory.SSH_KEY -> "ssh_key"
                            else -> "system_key"
                        }
                        val subkind = when (category) {
                            VaultEditorCategory.API_ENV, VaultEditorCategory.OS_PASSWORD -> category.raw
                            else -> null
                        }
                        val input = VaultUpsertInput(
                            kind = kind,
                            subkind = subkind,
                            title = title.trim(),
                            url = if (category == VaultEditorCategory.WEBSITE_LOGIN) url.trim() else null,
                            username = if (category != VaultEditorCategory.API_ENV) username.trim() else null,
                            password = if ((category == VaultEditorCategory.WEBSITE_LOGIN || category == VaultEditorCategory.OS_PASSWORD) &&
                                (editingItem == null || password.isNotEmpty())
                            ) password else null,
                            totpSecret = if (category == VaultEditorCategory.WEBSITE_LOGIN) totpSecret.trim() else null,
                            env = if (category == VaultEditorCategory.API_ENV) parseVaultEnvText(envText) else null,
                            generateSsh = if (category == VaultEditorCategory.SSH_KEY && editingItem == null && sshGenerate) true else null,
                            privateKey = if (category == VaultEditorCategory.SSH_KEY && (editingItem != null || !sshGenerate) && privateKey.isNotBlank()) privateKey else null,
                            passphrase = if (category == VaultEditorCategory.SSH_KEY && (editingItem != null || !sshGenerate)) passphrase else null,
                            sshHost = if (category == VaultEditorCategory.SSH_KEY) sshHost.trim() else null,
                            sshPort = if (category == VaultEditorCategory.SSH_KEY) (sshPort.toIntOrNull() ?: 22) else null,
                            targetNodeId = targetNodeId.trim(),
                            note = note,
                            autoApprove = autoApprove,
                        )
                        scope.launch {
                            runCatching {
                                if (editingItem != null) {
                                    store.updateVaultItem(editingItem.id, input)
                                } else {
                                    store.createVaultItem(input)
                                }
                            }.onSuccess { saved ->
                                onSavedItem(saved)
                            }.onFailure { err ->
                                formError = err.message ?: ""
                            }
                            saving = false
                        }
                    },
                    enabled = !saving,
                    colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                ) {
                    Text(
                        text = store.t(if (saving) "saving" else "save"),
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.SemiBold,
                    )
                }
            }
            Spacer(Modifier.height(8.dp))
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun VaultImportBottomSheet(
    store: PebbleStore,
    onDismiss: () -> Unit,
    onImported: (VaultImportResult) -> Unit,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)

    var content by remember { mutableStateOf("") }
    var filename by remember { mutableStateOf("") }
    var passphrase by remember { mutableStateOf("") }
    var dotEnvMode by remember { mutableStateOf("split") }
    var groupTitle by remember { mutableStateOf("") }
    var onConflict by remember { mutableStateOf("skip") }
    var preview by remember { mutableStateOf<VaultImportResult?>(null) }
    var busy by remember { mutableStateOf(false) }
    var formError by remember { mutableStateOf("") }

    val openDocLauncher = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri ->
        if (uri == null) return@rememberLauncherForActivityResult
        runCatching {
            context.contentResolver.openInputStream(uri)?.bufferedReader(Charsets.UTF_8)?.use { it.readText() }
        }.getOrNull()?.let { text ->
            content = text
            filename = uri.lastPathSegment?.substringAfterLast('/') ?: "import"
            preview = null
            formError = ""
        }
    }

    fun runImport(dryRun: Boolean) {
        if (busy || content.isBlank()) return
        busy = true
        formError = ""
        val req = VaultImportRequest(
            content = content,
            filename = filename.ifBlank { null },
            passphrase = passphrase.ifEmpty { null },
            keyPassphrase = passphrase.ifEmpty { null },
            title = groupTitle.ifBlank { null },
            dotEnvMode = dotEnvMode,
            onConflict = onConflict,
            dryRun = dryRun,
        )
        scope.launch {
            runCatching { store.importVaultItems(req) }
                .onSuccess { res ->
                    if (dryRun) {
                        preview = res
                    } else {
                        onImported(res)
                    }
                }
                .onFailure { err ->
                    formError = err.message ?: ""
                }
            busy = false
        }
    }

    ModalBottomSheet(
        onDismissRequest = { if (!busy) onDismiss() },
        sheetState = sheetState,
        containerColor = p.card,
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .verticalScroll(rememberScrollState())
                .navigationBarsPadding()
                .imePadding()
                .padding(horizontal = 20.dp, vertical = 12.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Text(
                text = store.t("vaultImportTitle"),
                color = p.text,
                fontSize = PebbleFont.title,
                fontWeight = FontWeight.Bold,
            )

            if (formError.isNotEmpty()) {
                StatusTextBanner(text = formError, error = true)
            }

            OutlinedButton(onClick = { openDocLauncher.launch(arrayOf("*/*")) }) {
                Text(
                    text = filename.ifBlank { store.t("vaultImportFileBtn") },
                    fontSize = PebbleFont.secondary,
                    color = p.text,
                )
            }

            OutlinedTextField(
                value = content,
                onValueChange = {
                    content = it
                    preview = null
                },
                minLines = 4,
                maxLines = 8,
                placeholder = { Text(store.t("vaultImportContentPh"), fontSize = PebbleFont.secondary, color = p.mute) },
                textStyle = TextStyle(color = p.text, fontSize = PebbleFont.caption, fontFamily = MonoFont),
                colors = pebbleFieldColors(),
                modifier = Modifier.fillMaxWidth(),
            )

            OutlinedTextField(
                value = passphrase,
                onValueChange = {
                    passphrase = it
                    preview = null
                },
                singleLine = true,
                visualTransformation = PasswordVisualTransformation(),
                label = { Text(store.t("vaultImportPassphrase"), fontSize = PebbleFont.caption) },
                textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body, fontFamily = MonoFont),
                colors = pebbleFieldColors(),
                modifier = Modifier.fillMaxWidth(),
            )

            Text(store.t("vaultDotEnvModeLabel"), color = p.mute, fontSize = PebbleFont.caption)
            val envModes = listOf(
                "split" to store.t("vaultDotEnvSplit"),
                "group" to store.t("vaultDotEnvGroup"),
            )
            SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                envModes.forEachIndexed { idx, (m, label) ->
                    SegmentedButton(
                        selected = dotEnvMode == m,
                        onClick = {
                            dotEnvMode = m
                            preview = null
                        },
                        shape = SegmentedButtonDefaults.itemShape(idx, envModes.size),
                        label = {
                            Text(
                                text = label,
                                fontSize = PebbleFont.caption,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        },
                    )
                }
            }

            if (dotEnvMode == "group") {
                OutlinedTextField(
                    value = groupTitle,
                    onValueChange = { groupTitle = it },
                    singleLine = true,
                    label = { Text(store.t("vaultFieldTitle"), fontSize = PebbleFont.caption) },
                    textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body),
                    colors = pebbleFieldColors(),
                    modifier = Modifier.fillMaxWidth(),
                )
            }

            Text(store.t("vaultConflictLabel"), color = p.mute, fontSize = PebbleFont.caption)
            val conflictModes = listOf(
                "skip" to store.t("vaultConflictSkip"),
                "overwrite" to store.t("vaultConflictOverwrite"),
            )
            SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                conflictModes.forEachIndexed { idx, (m, label) ->
                    SegmentedButton(
                        selected = onConflict == m,
                        onClick = { onConflict = m },
                        shape = SegmentedButtonDefaults.itemShape(idx, conflictModes.size),
                        label = {
                            Text(
                                text = label,
                                fontSize = PebbleFont.caption,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        },
                    )
                }
            }

            preview?.let { pv ->
                Text(
                    text = store.t(
                        "vaultImportSummary",
                        mapOf("format" to pv.detectedFormat, "total" to pv.total, "conflicts" to pv.conflicts),
                    ),
                    color = p.text,
                    fontSize = PebbleFont.secondary,
                    fontWeight = FontWeight.Medium,
                )
            }

            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.End,
                verticalAlignment = Alignment.CenterVertically,
            ) {
                TextButton(onClick = onDismiss, enabled = !busy) {
                    Text(store.t("cancel"), color = p.text2, fontSize = PebbleFont.secondary)
                }
                Spacer(Modifier.size(8.dp))
                Button(
                    onClick = { runImport(dryRun = preview == null) },
                    enabled = !busy && content.isNotBlank(),
                    colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                ) {
                    Text(
                        text = preview?.let { store.t("vaultApplyImportBtn", mapOf("count" to it.total)) }
                            ?: store.t("vaultPreviewBtn"),
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.SemiBold,
                    )
                }
            }
            Spacer(Modifier.height(8.dp))
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
private fun VaultExportBottomSheet(
    store: PebbleStore,
    onDismiss: () -> Unit,
    onExportReady: (VaultExportResult) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)

    var format by remember { mutableStateOf("pebble_vault") }
    var mode by remember { mutableStateOf("cluster_kem") }
    var passphrase by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var formError by remember { mutableStateOf("") }
    var formatMenuOpen by remember { mutableStateOf(false) }

    val canExport = !busy && !(format == "pebble_vault" && mode == "passphrase" && passphrase.isBlank())

    ModalBottomSheet(
        onDismissRequest = { if (!busy) onDismiss() },
        sheetState = sheetState,
        containerColor = p.card,
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .verticalScroll(rememberScrollState())
                .navigationBarsPadding()
                .imePadding()
                .padding(horizontal = 20.dp, vertical = 12.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Text(
                text = store.t("vaultExportTitle"),
                color = p.text,
                fontSize = PebbleFont.title,
                fontWeight = FontWeight.Bold,
            )

            if (formError.isNotEmpty()) {
                StatusTextBanner(text = formError, error = true)
            }

            val formatOptions = listOf(
                "pebble_vault" to "vaultExportFormatVault",
                "csv" to "vaultExportFormatCsv",
                "dotenv" to "vaultExportFormatDotEnv",
            )
            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Text(store.t("vaultExportFormatLabel"), color = p.mute, fontSize = PebbleFont.caption)
                OutlinedButton(onClick = { formatMenuOpen = true }, modifier = Modifier.fillMaxWidth()) {
                    val curKey = formatOptions.firstOrNull { it.first == format }?.second ?: "vaultExportFormatVault"
                    Text(store.t(curKey), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                    Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute)
                }
                DropdownMenu(expanded = formatMenuOpen, onDismissRequest = { formatMenuOpen = false }) {
                    formatOptions.forEach { (fmt, key) ->
                        DropdownMenuItem(
                            text = { Text(store.t(key), fontSize = PebbleFont.body) },
                            onClick = {
                                format = fmt
                                formatMenuOpen = false
                            },
                        )
                    }
                }
            }

            if (format == "pebble_vault") {
                Text(store.t("vaultExportModeLabel"), color = p.mute, fontSize = PebbleFont.caption)
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    listOf(
                        "cluster_kem" to "vaultExportModeCluster",
                        "passphrase" to "vaultExportModePassphrase",
                        "plain" to "vaultExportModePlain",
                    ).forEach { (m, key) ->
                        FilterChip(
                            selected = mode == m,
                            onClick = { mode = m },
                            label = { Text(store.t(key), fontSize = PebbleFont.caption) },
                            colors = FilterChipDefaults.filterChipColors(
                                selectedContainerColor = p.sel,
                                selectedLabelColor = p.text,
                                labelColor = p.text2,
                            ),
                        )
                    }
                }
                if (mode == "passphrase") {
                    OutlinedTextField(
                        value = passphrase,
                        onValueChange = { passphrase = it },
                        singleLine = true,
                        visualTransformation = PasswordVisualTransformation(),
                        label = { Text(store.t("vaultExportPassphrasePh"), fontSize = PebbleFont.caption) },
                        textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body, fontFamily = MonoFont),
                        colors = pebbleFieldColors(),
                        modifier = Modifier.fillMaxWidth(),
                    )
                }
                if (mode == "plain") {
                    Text(
                        text = store.t("vaultExportPlainWarn"),
                        color = p.busyInk,
                        fontSize = PebbleFont.caption,
                    )
                }
            }

            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.End,
                verticalAlignment = Alignment.CenterVertically,
            ) {
                TextButton(onClick = onDismiss, enabled = !busy) {
                    Text(store.t("cancel"), color = p.text2, fontSize = PebbleFont.secondary)
                }
                Spacer(Modifier.size(8.dp))
                Button(
                    onClick = {
                        if (!canExport) return@Button
                        busy = true
                        formError = ""
                        val req = VaultExportRequest(
                            format = format,
                            mode = if (format == "pebble_vault") mode else null,
                            passphrase = if (format == "pebble_vault" && mode == "passphrase") passphrase else null,
                        )
                        scope.launch {
                            runCatching { store.exportVaultItems(req) }
                                .onSuccess { res -> onExportReady(res) }
                                .onFailure { err -> formError = err.message ?: "" }
                            busy = false
                        }
                    },
                    enabled = canExport,
                    colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                ) {
                    Text(
                        text = store.t("vaultExportDownloadBtn"),
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.SemiBold,
                    )
                }
            }
            Spacer(Modifier.height(8.dp))
        }
    }
}
