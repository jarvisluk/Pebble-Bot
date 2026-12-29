package ai.pebble.android.ui.settings
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement; import androidx.compose.foundation.layout.Column; import androidx.compose.foundation.layout.Row; import androidx.compose.foundation.layout.fillMaxWidth; import androidx.compose.foundation.layout.heightIn; import androidx.compose.foundation.layout.padding; import androidx.compose.foundation.layout.size; import androidx.compose.material3.ExperimentalMaterial3Api; import androidx.compose.material3.Icon; import androidx.compose.material3.IconButton; import androidx.compose.material3.OutlinedTextField; import androidx.compose.material3.SegmentedButton; import androidx.compose.material3.SegmentedButtonDefaults; import androidx.compose.material3.SingleChoiceSegmentedButtonRow; import androidx.compose.material3.Text
import androidx.compose.runtime.Composable; import androidx.compose.runtime.LaunchedEffect; import androidx.compose.runtime.getValue; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.remember; import androidx.compose.runtime.setValue; import androidx.compose.ui.Alignment; import androidx.compose.ui.Modifier; import androidx.compose.ui.draw.clip; import androidx.compose.ui.res.painterResource; import androidx.compose.ui.text.TextStyle; import androidx.compose.ui.text.font.FontWeight; import androidx.compose.ui.text.style.TextOverflow; import androidx.compose.ui.unit.dp; import ai.pebble.android.data.PebbleStore; import ai.pebble.android.data.isBotCustomHarness; import ai.pebble.android.data.resolveEffectiveBotHarness; import ai.pebble.android.data.resolveEffectiveBotModel; import ai.pebble.android.ui.nav.PebbleRouter; import ai.pebble.android.ui.theme.BotAvatar; import ai.pebble.android.ui.theme.CardDivider; import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleDimens; import ai.pebble.android.ui.theme.PebbleFont; import ai.pebble.android.ui.theme.PebbleIcons; import ai.pebble.android.ui.theme.SectionCard; import ai.pebble.android.ui.theme.SectionHeader; import ai.pebble.android.ui.theme.pebbleFieldColors

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun BotsSettingsTab(
    store: PebbleStore,
    router: PebbleRouter,
    onOpenCreateBot: () -> Unit,
) {
    val p = LocalPalette.current
    var query by remember { mutableStateOf("") }
    var trashLoading by remember { mutableStateOf(false) }

    LaunchedEffect(store.isConnected) {
        if (store.isConnected) {
            trashLoading = true
            runCatching { store.loadTrashedBots() }
            trashLoading = false
        }
    }

    val trashCount = store.trashedBots.size
    val subTabs = listOf(
        BotsSubTab.ACTIVE to store.t("botsSubActive"),
        BotsSubTab.TRASH to if (trashCount > 0) "${store.t("botsSubTrash")} ($trashCount)" else store.t("botsSubTrash"),
    )
    ai.pebble.android.ui.theme.PebbleSegmentedSelector(
        options = subTabs,
        selected = router.botsSubTab,
        onSelect = { router.botsSubTab = it },
    )

    if (router.botsSubTab == BotsSubTab.TRASH) {
        BotTrashSection(store = store, trashLoading = trashLoading)
        return
    }

    val primaryId = store.settings?.primaryBotId ?: store.bots.firstOrNull { it.isPrimary }?.id.orEmpty()
    val nodeNames = remember(store.nodes) {
        store.nodes.associate { n -> n.id to n.name.orEmpty().trim().ifEmpty { n.id } }
    }
    val harnessTitles = remember(store.settings?.harnesses) {
        store.settings?.harnesses.orEmpty().associate { h -> h.id to h.title }
    }
    val defaultHarness = store.settings?.defaultHarness.orEmpty().trim()
    val trimmedQuery = query.trim().lowercase()
    val filteredBots = remember(store.bots, trimmedQuery, nodeNames) {
        store.bots.mapIndexedNotNull { idx, b ->
            if (trimmedQuery.isEmpty()) {
                idx to b
            } else {
                val rawTarget = (b.projectTarget ?: b.desktopTarget).orEmpty().removePrefix("host:").trim()
                val devName = nodeNames[rawTarget] ?: rawTarget
                val hay = "${b.displayName} ${b.id} ${b.tag.orEmpty()} ${b.description.orEmpty()} ${b.model.orEmpty()} ${b.harness.orEmpty()} $devName".lowercase()
                if (hay.contains(trimmedQuery)) idx to b else null
            }
        }
    }

    SectionHeader(store.t("botsActiveCount", mapOf("n" to filteredBots.size)))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            if (store.bots.size > 3) {
                OutlinedTextField(
                    value = query,
                    onValueChange = { query = it },
                    placeholder = { Text(store.t("botsSearchPh"), fontSize = PebbleFont.secondary) },
                    singleLine = true,
                    trailingIcon = if (query.isNotEmpty()) {
                        {
                            IconButton(onClick = { query = "" }) {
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
                    shape = PebbleDimens.rowShape,
                    colors = pebbleFieldColors(),
                    textStyle = TextStyle(fontSize = PebbleFont.secondary, color = p.text),
                    modifier = Modifier.fillMaxWidth(),
                )
            }

            if (filteredBots.isEmpty()) {
                Text(store.t("noBotsInSettings"), color = p.mute, fontSize = PebbleFont.body)
            } else {
                filteredBots.forEachIndexed { listIdx, (origIdx, bot) ->
                    if (listIdx > 0) CardDivider()
                    val isCustomHarness = isBotCustomHarness(bot, store.settings)
                    val rawModel = bot.model.orEmpty().trim()
                    val isCustomModel = bot.modelInherited != true && rawModel.isNotEmpty()
                    val effectiveH = resolveEffectiveBotHarness(bot, store.settings).ifEmpty { defaultHarness }
                    val hLabel = if (effectiveH.isEmpty()) "" else (harnessTitles[effectiveH] ?: effectiveH)
                    val effModel = resolveEffectiveBotModel(bot, store.settings)
                    val rawTarget = (bot.projectTarget ?: bot.desktopTarget).orEmpty().removePrefix("host:").trim()
                    val devLabel = if (rawTarget.isNotEmpty() && rawTarget != "local") (nodeNames[rawTarget] ?: rawTarget) else ""
                    val engineModelPart = if (!isCustomHarness && !isCustomModel) {
                        val cur = listOf(hLabel, effModel).filter { it.isNotEmpty() }.joinToString(" · ")
                        if (cur.isNotEmpty()) store.t("followGlobalCurrent", mapOf("current" to cur)) else store.t("followGlobalDefault")
                    } else {
                        listOf(
                            if (hLabel.isNotEmpty()) {
                                if (isCustomHarness) "$hLabel (${store.t("botCustomHarnessOverride")})" else hLabel
                            } else {
                                ""
                            },
                            if (isCustomModel) rawModel else store.t("botsFollowDefault"),
                        ).filter { it.isNotEmpty() }.joinToString(" · ")
                    }
                    val metaParts = listOf(engineModelPart, devLabel).filter { it.isNotEmpty() }
                    val isPrimary = bot.id == primaryId || bot.isPrimary

                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .heightIn(min = 48.dp)
                            .clip(PebbleDimens.rowShape)
                            .clickable { router.requestOpenBotInfo(bot.id) }
                            .padding(vertical = 6.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        BotAvatar(id = bot.id, size = 28.dp, index = origIdx, avatar = bot.avatar, color = bot.color)
                        Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Row(
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                            ) {
                                Text(
                                    text = bot.displayName,
                                    color = p.text,
                                    fontSize = PebbleFont.body,
                                    fontWeight = FontWeight.Medium,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                val tag = bot.tag.orEmpty().trim()
                                if (tag.isNotEmpty()) {
                                    Text(
                                        text = tag,
                                        color = p.text2,
                                        fontSize = PebbleFont.caption,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                                if (isPrimary) {
                                    Text(
                                        text = "· ${store.t("primaryBotLabel")}",
                                        color = p.sageInk,
                                        fontSize = PebbleFont.caption,
                                        fontWeight = FontWeight.Medium,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                            }
                            if (metaParts.isNotEmpty()) {
                                Text(
                                    text = metaParts.joinToString(" · "),
                                    color = p.mute,
                                    fontSize = PebbleFont.caption,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                        }
                        Icon(
                            painter = painterResource(PebbleIcons.ChevronRight),
                            contentDescription = null,
                            tint = p.mute,
                            modifier = Modifier.size(18.dp),
                        )
                    }
                }
            }

            CardDivider()
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .heightIn(min = 48.dp)
                    .clip(PebbleDimens.rowShape)
                    .clickable(onClick = onOpenCreateBot)
                    .padding(vertical = 6.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Icon(painterResource(PebbleIcons.Add), contentDescription = null, tint = p.accent, modifier = Modifier.size(18.dp))
                Text(store.t("newBot"), color = p.accent, fontSize = PebbleFont.body, fontWeight = FontWeight.Medium)
            }
        }
    }
}
