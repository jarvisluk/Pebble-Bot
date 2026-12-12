package ai.pebble.android.ui.settings

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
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
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.MeshStatus
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.PebblePalette
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionFooter
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.StatusTextBanner
import ai.pebble.android.ui.theme.TagPill
import ai.pebble.android.ui.theme.copyToClipboard

internal val NODE_PRIORITY_TIERS: List<String> = listOf("primary", "standard", "on_demand", "client_only")

internal fun normalizeNodePriorityTier(raw: String?): String = when (raw?.trim()?.lowercase()) {
    "primary" -> "primary"
    "standard" -> "standard"
    "on_demand" -> "on_demand"
    "client_only" -> "client_only"
    else -> "standard"
}

internal fun nodePriorityLabelKey(tier: String?): String = when (normalizeNodePriorityTier(tier)) {
    "primary" -> "nodePriorityPrimary"
    "on_demand" -> "nodePriorityOnDemand"
    "client_only" -> "nodePriorityClientOnly"
    else -> "nodePriorityStandard"
}

internal fun nodePriorityDescKey(tier: String?): String = when (normalizeNodePriorityTier(tier)) {
    "primary" -> "nodePriorityPrimaryDesc"
    "on_demand" -> "nodePriorityOnDemandDesc"
    "client_only" -> "nodePriorityClientOnlyDesc"
    else -> "nodePriorityStandardDesc"
}

internal fun nodePriorityTierText(tier: String?, t: (String) -> String): String =
    t(nodePriorityLabelKey(tier))

internal fun nodePriorityTierDesc(tier: String?, t: (String) -> String): String =
    t(nodePriorityDescKey(tier))

internal fun shortMeshPeerId(peerId: String?): String {
    val clean = peerId.orEmpty().trim()
    return if (clean.length <= 20) clean else "${clean.take(10)}…${clean.takeLast(6)}"
}

internal fun nodePriorityColors(tier: String?, p: PebblePalette): Pair<Color, Color> =
    when (normalizeNodePriorityTier(tier)) {
        "primary" -> p.sageInk to p.sage
        "on_demand" -> p.lilacInk to p.lilac
        "client_only" -> p.mute to p.s2
        else -> p.text2 to p.s1
    }

@Composable
internal fun NodePriorityBadge(
    store: PebbleStore,
    tier: String?,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val (fg, bg) = nodePriorityColors(tier, p)
    TagPill(
        text = nodePriorityTierText(tier, store::t),
        bg = bg,
        fg = fg,
        modifier = modifier,
    )
}

@Composable
internal fun NodePriorityPickerRow(
    store: PebbleStore,
    currentTier: String?,
    enabled: Boolean = true,
    saving: Boolean = false,
    onSelectTier: (String) -> Unit,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val normalized = normalizeNodePriorityTier(currentTier)
    var menuOpen by remember { mutableStateOf(false) }

    Column(
        modifier = modifier.fillMaxWidth(),
        verticalArrangement = Arrangement.spacedBy(2.dp),
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Text(
                text = store.t("nodePriorityLabel"),
                color = p.text,
                fontSize = PebbleFont.body,
                modifier = Modifier.weight(1f),
            )
            if (saving) {
                CircularProgressIndicator(
                    modifier = Modifier.size(16.dp),
                    strokeWidth = 2.dp,
                    color = p.accent,
                )
            }
            Box {
                TextButton(
                    onClick = { menuOpen = true },
                    enabled = enabled && !saving,
                    contentPadding = PaddingValues(horizontal = 8.dp, vertical = 4.dp),
                ) {
                    Text(
                        text = nodePriorityTierText(normalized, store::t),
                        color = if (enabled) p.text else p.mute,
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.Medium,
                    )
                    Spacer(Modifier.width(2.dp))
                    Icon(
                        painter = painterResource(PebbleIcons.ExpandMore),
                        contentDescription = store.t("nodePriorityLabel"),
                        tint = p.mute,
                        modifier = Modifier.size(16.dp),
                    )
                }
                DropdownMenu(
                    expanded = menuOpen,
                    onDismissRequest = { menuOpen = false },
                    containerColor = p.card,
                ) {
                    NODE_PRIORITY_TIERS.forEach { tier ->
                        val selected = tier == normalized
                        DropdownMenuItem(
                            text = {
                                Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                    Text(
                                        text = nodePriorityTierText(tier, store::t),
                                        color = p.text,
                                        fontSize = PebbleFont.body,
                                        fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Normal,
                                    )
                                    Text(
                                        text = nodePriorityTierDesc(tier, store::t),
                                        color = p.mute,
                                        fontSize = PebbleFont.caption,
                                        maxLines = 2,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                            },
                            trailingIcon = if (selected) {
                                {
                                    Icon(
                                        painter = painterResource(PebbleIcons.Check),
                                        contentDescription = null,
                                        tint = p.accent,
                                        modifier = Modifier.size(16.dp),
                                    )
                                }
                            } else {
                                null
                            },
                            onClick = {
                                menuOpen = false
                                if (tier != normalized) {
                                    onSelectTier(tier)
                                }
                            },
                        )
                    }
                }
            }
        }
        Text(
            text = nodePriorityTierDesc(normalized, store::t),
            color = p.mute,
            fontSize = PebbleFont.caption,
        )
    }
}

@Composable
internal fun LocalNodePrioritySection(
    store: PebbleStore,
    saving: Boolean,
    onSelectTier: (String) -> Unit,
) {
    val p = LocalPalette.current
    val node = store.settings?.node
    val hostName = node?.name?.takeIf { it.isNotBlank() }
        ?: store.activeServer?.label?.takeIf { it.isNotBlank() }
        ?: store.t("localDesktopName")
    val tier = normalizeNodePriorityTier(node?.priorityTier)

    SectionHeader(store.t("nodePriorityLabel"))
    SectionCard {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(
                    text = hostName,
                    color = p.text,
                    fontSize = PebbleFont.cardTitle,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f),
                )
                NodePriorityBadge(store = store, tier = tier)
            }
            CardDivider()
            NodePriorityPickerRow(
                store = store,
                currentTier = tier,
                enabled = store.isConnected,
                saving = saving,
                onSelectTier = onSelectTier,
            )
        }
    }
    SectionFooter(store.t("nodePriorityHint"))
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun PeerMeshStatusSection(
    store: PebbleStore,
    mesh: MeshStatus?,
    refreshing: Boolean,
    onRefresh: () -> Unit,
    onCopied: (String) -> Unit,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val enabled = mesh?.enabled == true
    val peerId = mesh?.peerId?.trim().orEmpty()
    val connectedPeers = mesh?.connectedPeers.orEmpty().filter { it.isNotBlank() }
    val eventLogCount = mesh?.eventLogCount ?: 0L
    val errText = mesh?.error?.trim().orEmpty()

    SectionHeader(
        title = store.t("networkMeshTitle"),
        trailing = {
            IconButton(
                onClick = onRefresh,
                enabled = !refreshing,
                modifier = Modifier.size(28.dp),
            ) {
                Icon(
                    painter = painterResource(PebbleIcons.Refresh),
                    contentDescription = store.t("refresh"),
                    tint = p.accent,
                    modifier = Modifier.size(18.dp),
                )
            }
        },
    )
    SectionCard {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(
                    text = store.t("networkMeshTitle"),
                    color = p.text,
                    fontSize = PebbleFont.body,
                    fontWeight = FontWeight.Medium,
                    modifier = Modifier.weight(1f),
                )
                TagPill(
                    text = store.t(if (enabled) "enabled" else "tailcatDisabled"),
                    bg = if (enabled) p.sage else p.s2,
                    fg = if (enabled) p.sageInk else p.text2,
                )
            }

            if (errText.isNotEmpty()) {
                StatusTextBanner(text = errText, error = true)
            }

            if (peerId.isNotEmpty()) {
                CardDivider()
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Column(
                        modifier = Modifier.weight(1f),
                        verticalArrangement = Arrangement.spacedBy(2.dp),
                    ) {
                        Text(
                            text = store.t("networkMeshPeerId"),
                            color = p.text2,
                            fontSize = PebbleFont.caption,
                        )
                        SelectionContainer {
                            Text(
                                text = shortMeshPeerId(peerId),
                                color = p.text,
                                fontSize = PebbleFont.secondary,
                                fontFamily = MonoFont,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                    TextButton(
                        onClick = {
                            copyToClipboard(context, peerId)
                            onCopied(store.t("copied"))
                        },
                        contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                    ) {
                        Text(
                            text = store.t("copy"),
                            color = p.accent,
                            fontSize = PebbleFont.secondary,
                            fontWeight = FontWeight.Medium,
                        )
                    }
                }
            }

            CardDivider()
            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        text = store.t("networkMeshConnectedPeers"),
                        color = p.text2,
                        fontSize = PebbleFont.body,
                        modifier = Modifier.weight(1f),
                    )
                    Text(
                        text = "${connectedPeers.size}",
                        color = if (connectedPeers.isNotEmpty()) p.sageInk else p.text2,
                        fontSize = PebbleFont.body,
                        fontFamily = MonoFont,
                        fontWeight = FontWeight.SemiBold,
                    )
                }
                if (connectedPeers.isNotEmpty()) {
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        connectedPeers.forEach { pid ->
                            TagPill(
                                text = shortMeshPeerId(pid),
                                bg = p.s1,
                                fg = p.text2,
                            )
                        }
                    }
                }
            }

            CardDivider()
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(
                    text = store.t("networkMeshEventLogSync"),
                    color = p.text2,
                    fontSize = PebbleFont.body,
                    modifier = Modifier.weight(1f),
                )
                Text(
                    text = "$eventLogCount",
                    color = p.text,
                    fontSize = PebbleFont.body,
                    fontFamily = MonoFont,
                    fontWeight = FontWeight.Medium,
                )
            }
        }
    }
}
