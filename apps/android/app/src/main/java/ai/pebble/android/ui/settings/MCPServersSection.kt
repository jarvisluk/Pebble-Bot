package ai.pebble.android.ui.settings

import ai.pebble.android.data.PebbleStore
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleSwitch
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionFooter
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.TagPill
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.launch
import kotlinx.serialization.Serializable

@Serializable
private data class MCPServerSummaryItem(
    val id: String = "",
    val endpointKey: String = "",
    val canonicalEndpoint: String = "",
    val perHostCredential: Boolean = false,
    val nodeId: String = "",
    val sourceNode: String = "",
    val serverId: String = "",
    val serverName: String = "",
    val sourceHarness: String = "",
    val identityId: String = "",
    val identityLabel: String = "",
    val toolCount: Int = 0,
    val status: String = "",
    val allowed: Boolean = true,
    val denied: Boolean = false,
    val availableNodes: List<String> = emptyList(),
    val remoteBlocked: Boolean = false,
)

@Serializable
private data class MCPServersResponse(
    val servers: List<MCPServerSummaryItem> = emptyList(),
)

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun MCPServersSection(store: PebbleStore) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    var servers by remember { mutableStateOf<List<MCPServerSummaryItem>>(emptyList()) }
    var loading by remember { mutableStateOf(false) }
    var busyId by remember { mutableStateOf<String?>(null) }

    suspend fun reload() {
        if (!store.isConnected) return
        loading = true
        try {
            val resp = store.api.call<MCPServersResponse>("/api/mcp/servers")
            servers = resp.servers
        } catch (_: Throwable) {
            servers = emptyList()
        } finally {
            loading = false
        }
    }

    LaunchedEffect(store.isConnected) {
        reload()
    }

    Row(
        modifier = Modifier.fillMaxWidth().padding(horizontal = 4.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.SpaceBetween,
    ) {
        SectionHeader(store.t("mcpServersTitle"))
        TextButton(
            onClick = { scope.launch { reload() } },
            enabled = !loading,
            contentPadding = PaddingValues(horizontal = 8.dp),
        ) {
            Text(
                text = store.t("mcpServersRefreshBtn"),
                color = p.accent,
                fontSize = PebbleFont.caption,
                fontWeight = FontWeight.SemiBold,
            )
        }
    }
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            if (servers.isEmpty()) {
                Text(
                    text = store.t("mcpServersEmpty"),
                    color = p.mute,
                    fontSize = PebbleFont.secondary,
                )
            } else {
                servers.forEachIndexed { idx, srv ->
                    if (idx > 0) CardDivider()
                    val displayName = srv.serverName.ifBlank { srv.serverId }
                    val srcNode = srv.sourceNode.ifBlank { srv.nodeId }
                    val sourceParts = listOf(srcNode, srv.sourceHarness)
                        .filter { it.isNotBlank() }
                        .joinToString(" · ")
                    val idLabel = srv.identityLabel.ifBlank { srv.identityId.ifBlank { "default" } }
                    val metaParts = buildList {
                        add(store.t("mcpServersSourceLbl", mapOf("source" to sourceParts)))
                        add(store.t("mcpServersIdentityLbl", mapOf("identity" to idLabel)))
                        if (srv.availableNodes.size > 1) {
                            add(store.t("mcpServersNodesLbl", mapOf("nodes" to srv.availableNodes.joinToString(", "))))
                        }
                    }
                    Row(
                        modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        Column(
                            modifier = Modifier.weight(1f),
                            verticalArrangement = Arrangement.spacedBy(3.dp),
                        ) {
                            FlowRow(
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                                verticalArrangement = Arrangement.spacedBy(4.dp),
                            ) {
                                Text(
                                    text = displayName,
                                    color = p.text,
                                    fontSize = PebbleFont.body,
                                    fontWeight = FontWeight.SemiBold,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                if (srv.remoteBlocked) {
                                    TagPill(
                                        text = store.t("mcpServersRemoteBlocked"),
                                        bg = p.s2,
                                        fg = p.text2,
                                    )
                                }
                                if (srv.toolCount > 0) {
                                    Text(
                                        text = store.t("mcpServersToolsCount", mapOf("count" to srv.toolCount)),
                                        color = p.mute,
                                        fontSize = PebbleFont.caption,
                                    )
                                }
                            }
                            Text(
                                text = metaParts.joinToString(" · "),
                                color = p.text2,
                                fontSize = PebbleFont.caption,
                                maxLines = 2,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                        PebbleSwitch(
                            checked = srv.allowed && !srv.denied,
                            enabled = busyId != srv.id,
                            onCheckedChange = { next ->
                                busyId = srv.id
                                scope.launch {
                                    try {
                                        val reqBody = buildMap<String, Any?> {
                                            if (srv.endpointKey.isNotBlank()) put("endpointKey", srv.endpointKey)
                                            put("serverName", displayName)
                                            if (srv.serverId.isNotBlank()) put("serverId", srv.serverId)
                                            put("enabled", next)
                                        }
                                        val resp = store.api.call<MCPServersResponse>(
                                            path = "/api/mcp/servers",
                                            method = "PATCH",
                                            body = reqBody,
                                        )
                                        servers = resp.servers
                                        store.showToast(
                                            store.t(
                                                if (next) "mcpServerEnabledToast" else "mcpServerDisabledToast",
                                                mapOf("name" to displayName),
                                            ),
                                        )
                                    } catch (_: Throwable) {
                                        store.showToast(store.t("mcpServersUpdateFailed"))
                                    } finally {
                                        busyId = null
                                    }
                                }
                            },
                        )
                    }
                }
            }
        }
    }
    SectionFooter(store.t("mcpServersDesc"))
}
