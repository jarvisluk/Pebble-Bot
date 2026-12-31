package ai.pebble.android.ui.settings

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.OutlinedButton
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
import androidx.compose.ui.unit.dp
import ai.pebble.android.BuildConfig
import ai.pebble.android.data.CLIENT_PROTOCOL
import ai.pebble.android.data.ClientDiagnosticsLogger
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.ui.nav.PebbleRouter
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.ConfirmItem
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionFooter
import ai.pebble.android.ui.theme.SectionHeader
import kotlinx.coroutines.launch

private data class DiagHostOption(
    val id: String,
    val name: String,
    val isSelf: Boolean,
    val offline: Boolean,
)

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun DeveloperDiagSettingsTab(
    store: PebbleStore,
    router: PebbleRouter,
    onError: (String) -> Unit,
    onSaved: (String) -> Unit,
    onConfirm: (ConfirmItem) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()

    val selfHostId = store.effectiveSelfHostId.trim()
    val selfHostName = (store.settings?.node?.name ?: store.settings?.onboarding?.deviceName ?: selfHostId)
        .trim()
        .ifEmpty { store.t("devicesCurrentConnectedBadge") }

    val hostOptions = remember(store.nodes, selfHostId, selfHostName) {
        val list = mutableListOf<DiagHostOption>()
        val seen = HashSet<String>()
        if (selfHostId.isNotEmpty()) {
            seen.add(selfHostId)
            list.add(DiagHostOption(id = selfHostId, name = selfHostName, isSelf = true, offline = false))
        }
        store.nodes.forEach { n ->
            val id = n.id.trim()
            if (id.isNotEmpty() && seen.add(id)) {
                val label = (n.name ?: n.hostname ?: id).trim().ifEmpty { id }
                list.add(DiagHostOption(id = id, name = label, isSelf = id == selfHostId, offline = n.connected != true))
            }
        }
        list
    }

    var selectedHostId by remember { mutableStateOf("") }
    var hostMenuOpen by remember { mutableStateOf(false) }
    var showDebugLogs by remember { mutableStateOf(false) }
    var diagUploading by remember { mutableStateOf(false) }
    var diagNotice by remember { mutableStateOf("") }

    val effectiveHost = hostOptions.firstOrNull { it.id == selectedHostId }
        ?: hostOptions.firstOrNull()
        ?: DiagHostOption(id = selfHostId, name = selfHostName, isSelf = true, offline = false)

    val peerIdParam = if (effectiveHost.isSelf || effectiveHost.id.isBlank()) null else effectiveHost.id

    SettingsScopeHint(store.t("diagScopeHint"))

    val subTabs = listOf(
        DiagnosticsSubTab.LOGS to store.t("diagSubLogs"),
        DiagnosticsSubTab.CACHE to store.t("diagSubCache"),
        DiagnosticsSubTab.EVAL to store.t("diagSubEval"),
    )
    ai.pebble.android.ui.theme.PebbleSegmentedSelector(
        options = subTabs,
        selected = router.diagnosticsSubTab,
        onSelect = { router.diagnosticsSubTab = it },
    )

    when (router.diagnosticsSubTab) {
        DiagnosticsSubTab.LOGS -> {
            val srvVer = store.serverInfo?.version.orEmpty().trim()
            val srvCommit = store.serverInfo?.commit.orEmpty().trim()
            val serverVerDisplay = when {
                srvVer.isNotEmpty() && srvCommit.isNotEmpty() && srvCommit != "unknown" -> "$srvVer (${srvCommit.take(8)})"
                srvVer.isNotEmpty() -> srvVer
                else -> "—"
            }

            SectionHeader(store.t("diagSystemInfoSection"))
            SectionCard {
                Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    if (hostOptions.size > 1) {
                        Box(modifier = Modifier.fillMaxWidth()) {
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .heightIn(min = 48.dp)
                                    .clip(PebbleDimens.rowShape)
                                    .clickable { hostMenuOpen = true }
                                    .padding(vertical = 6.dp),
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                Text(store.t("diagTargetHostLabel"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                                Text(effectiveHost.name, color = p.text2, fontSize = PebbleFont.secondary)
                                Icon(
                                    painterResource(PebbleIcons.ExpandMore),
                                    contentDescription = null,
                                    tint = p.mute,
                                    modifier = Modifier.size(18.dp),
                                )
                            }
                            DropdownMenu(
                                expanded = hostMenuOpen,
                                onDismissRequest = { hostMenuOpen = false },
                                containerColor = p.card,
                            ) {
                                hostOptions.forEach { h ->
                                    val suffix = when {
                                        h.isSelf -> " (${store.t("devicesCurrentConnectedBadge")})"
                                        h.offline -> " (${store.t("offline")})"
                                        else -> ""
                                    }
                                    DropdownMenuItem(
                                        text = { Text("${h.name}$suffix", color = p.text, fontSize = PebbleFont.body) },
                                        onClick = {
                                            selectedHostId = h.id
                                            hostMenuOpen = false
                                        },
                                    )
                                }
                            }
                        }
                        CardDivider()
                    }
                    Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                        Text(store.t("appVersionLbl"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                        Text("v${BuildConfig.VERSION_NAME} (${BuildConfig.VERSION_CODE})", color = p.text2, fontSize = PebbleFont.secondary, fontFamily = MonoFont)
                    }
                    CardDivider()
                    Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                        Text(store.t("clientVersionLbl"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                        Text("v$CLIENT_PROTOCOL", color = p.text2, fontSize = PebbleFont.secondary, fontFamily = MonoFont)
                    }
                    CardDivider()
                    Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                        Text(store.t("serverVersionLbl"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                        Text(serverVerDisplay, color = p.text2, fontSize = PebbleFont.secondary, fontFamily = MonoFont)
                    }
                }
            }

            if (!store.isConnected || store.supports("debug.logs")) {
                val canSyncDebugLogs = store.isConnected && store.supports("debug.logs") && !effectiveHost.offline
                SectionHeader(store.t("debugLogsSection"))
                SectionCard {
                    Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                        FlowRow(
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                            verticalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            Button(
                                onClick = { showDebugLogs = true },
                                enabled = !effectiveHost.offline,
                                colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                            ) {
                                Text(store.t("debugLogsOpenBtn"), fontSize = PebbleFont.secondary)
                            }
                            OutlinedButton(
                                onClick = {
                                    scope.launch {
                                        diagUploading = true
                                        diagNotice = ""
                                        val n = ClientDiagnosticsLogger.flushNow(includeRecentIfEmpty = true)
                                        diagNotice = store.t("debugLogsUploaded", mapOf("n" to n))
                                        diagUploading = false
                                    }
                                },
                                enabled = canSyncDebugLogs && !diagUploading,
                            ) {
                                Text(store.t("debugLogsUploadBtn"), fontSize = PebbleFont.secondary)
                            }
                        }
                        if (diagNotice.isNotEmpty()) {
                            Text(diagNotice, color = p.text2, fontSize = PebbleFont.caption)
                        }
                    }
                }
                SectionFooter(store.t("debugLogsDesc"))
                if (showDebugLogs) {
                    DiagnosticsLogsSheet(
                        store = store,
                        initialSourceId = effectiveHost.id.ifBlank { null },
                        onDismiss = { showDebugLogs = false },
                    )
                }
            }

            if (store.isConnected) {
                ConfigSnapshotsSection(
                    store = store,
                    peerId = peerIdParam,
                    readOnly = effectiveHost.offline,
                )
            }
        }
        DiagnosticsSubTab.CACHE -> {
            if (store.isConnected) {
                ContextDiagnosticsSection(
                    store = store,
                    onError = onError,
                    onSaved = onSaved,
                    onConfirm = onConfirm,
                )
            } else {
                SectionCard {
                    Text(store.t("notConnectedHost"), color = p.mute, fontSize = PebbleFont.body, modifier = Modifier.padding(16.dp))
                }
            }
        }
        DiagnosticsSubTab.EVAL -> {
            if (store.isConnected) {
                val allHarnesses = settingsHarnessList(store)
                HarnessEvalCard(store = store, harnesses = allHarnesses, onError = onError)
            } else {
                SectionCard {
                    Text(store.t("notConnectedHost"), color = p.mute, fontSize = PebbleFont.body, modifier = Modifier.padding(16.dp))
                }
            }
        }
    }
}
