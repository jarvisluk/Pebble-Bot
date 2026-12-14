package ai.pebble.android.ui.desktop

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.BotTask
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.Ripple
import ai.pebble.android.ui.chat.CompactRoutingBadge
import ai.pebble.android.ui.chat.formatTaskRouting
import ai.pebble.android.ui.chat.rippleStatusColors
import ai.pebble.android.ui.chat.rippleStatusText
import ai.pebble.android.ui.chat.taskDeviceLabel
import ai.pebble.android.ui.chat.taskStatusColors
import ai.pebble.android.ui.chat.taskStatusText
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.TagPill
import ai.pebble.android.ui.theme.scaledIconDp

@Composable
internal fun StageNewTabView(
    store: PebbleStore,
    botId: String,
    canUseFiles: Boolean,
    canUseTerminal: Boolean = false,
    inWideStage: Boolean,
    onOpenTerminal: (() -> Unit)? = null,
    onOpenFiles: () -> Unit,
    onOpenAllScreens: () -> Unit,
    onOpenDesktop: (target: String?, label: String?) -> Unit,
    onOpenTask: (BotTask) -> Unit,
    onOpenRipple: (Ripple) -> Unit = {},
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    var showingSubBots by remember(botId) { mutableStateOf(false) }

    val allTasks = store.tasks[botId].orEmpty()
    val orderedTasks = allTasks.filter { it.isActive } + allTasks.filter { it.isTerminal }
    val allRipples = store.ripples[botId].orEmpty()
    val orderedRipples = allRipples.filter { it.isActive } + allRipples.filterNot { it.isActive }
    val totalSubBotItems = orderedTasks.size + orderedRipples.size
    val activeSubBotItems = orderedTasks.count { it.isActive } + orderedRipples.count { it.isActive }
    val subBotsSummary = when {
        totalSubBotItems == 0 -> store.t("stageSubBotsTabDesc")
        activeSubBotItems > 0 -> store.t(
            "stageSubBotsActiveSummary",
            mapOf("active" to activeSubBotItems, "total" to totalSubBotItems),
        )
        else -> store.t("stageSubBotsSummary", mapOf("total" to totalSubBotItems))
    }
    val onlineScreens = store.desktopTargets.filter { it.isOnline }

    Box(
        modifier = modifier
            .fillMaxSize()
            .background(if (inWideStage) p.card else p.page)
            .verticalScroll(rememberScrollState())
            .padding(24.dp),
        contentAlignment = Alignment.TopCenter,
    ) {
        Column(
            modifier = Modifier
                .widthIn(max = 460.dp)
                .fillMaxWidth(),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            if (!showingSubBots) {
                Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Text(
                        text = store.t("stageNewTab"),
                        color = p.text,
                        fontSize = PebbleFont.hero,
                        fontWeight = FontWeight.Bold,
                    )
                    Text(
                        text = store.t("stageNewTabSubtitle"),
                        color = p.text2,
                        fontSize = PebbleFont.body,
                    )
                }

                if (canUseTerminal && onOpenTerminal != null) {
                    StageLauncherCard(
                        icon = PebbleIcons.Code,
                        title = store.t("stageTerminalTab"),
                        description = store.t("stageTerminalTabDesc"),
                        inWideStage = inWideStage,
                        onClick = onOpenTerminal,
                    )
                }

                if (canUseFiles) {
                    StageLauncherCard(
                        icon = PebbleIcons.Folder,
                        title = store.t("stageFilesTab"),
                        description = store.t("stageFilesTabDesc"),
                        inWideStage = inWideStage,
                        onClick = onOpenFiles,
                    )
                }

                StageLauncherCard(
                    icon = PebbleIcons.Devices,
                    title = store.t("stageAllScreens"),
                    description = store.t("stageAllScreensDesc"),
                    inWideStage = inWideStage,
                    onClick = onOpenAllScreens,
                )

                StageLauncherCard(
                    icon = PebbleIcons.DesktopWindows,
                    title = store.t("stageDesktopTab"),
                    description = store.t("stageDesktopTabDesc"),
                    inWideStage = inWideStage,
                    onClick = { onOpenDesktop(null, null) },
                )

                if (totalSubBotItems > 0) {
                    StageLauncherCard(
                        icon = PebbleIcons.List,
                        title = store.t("stageTasksSection"),
                        description = subBotsSummary,
                        inWideStage = inWideStage,
                        onClick = { showingSubBots = true },
                    )
                }

                if (onlineScreens.size > 1) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(top = 6.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Text(
                            text = store.t("stageOnlineScreens"),
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                            fontWeight = FontWeight.SemiBold,
                            modifier = Modifier.weight(1f),
                        )
                        TagPill("${onlineScreens.size}", p.s1, p.text2)
                    }

                    onlineScreens.forEach { scr ->
                        val shape = RoundedCornerShape(16.dp)
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(shape)
                                .background(if (inWideStage) p.s1 else p.card)
                                .border(0.5.dp, p.s2, shape)
                                .clickable { onOpenDesktop(scr.id, scr.displayName) }
                                .padding(horizontal = 16.dp, vertical = 12.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(12.dp),
                        ) {
                            Box(
                                modifier = Modifier
                                    .size(scaledIconDp(34.dp, maxScale = 1.35f))
                                    .clip(RoundedCornerShape(10.dp))
                                    .background(if (inWideStage) p.card else p.s1),
                                contentAlignment = Alignment.Center,
                            ) {
                                Icon(
                                    painter = painterResource(PebbleIcons.DesktopWindows),
                                    contentDescription = null,
                                    tint = p.text,
                                    modifier = Modifier.size(scaledIconDp(18.dp, maxScale = 1.35f)),
                                )
                            }
                            Column(
                                modifier = Modifier.weight(1f),
                                verticalArrangement = Arrangement.spacedBy(2.dp),
                            ) {
                                Text(
                                    text = scr.displayName,
                                    color = p.text,
                                    fontSize = PebbleFont.cardTitle,
                                    fontWeight = FontWeight.SemiBold,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                Text(
                                    text = if (scr.isSleeping) store.t("screenStatusAsleep") else store.t("online"),
                                    color = p.text2,
                                    fontSize = PebbleFont.caption,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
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
            } else {
                FilledTonalButton(onClick = { showingSubBots = false }) {
                    Icon(
                        painter = painterResource(PebbleIcons.ArrowBackIosNew),
                        contentDescription = null,
                        modifier = Modifier.size(14.dp),
                    )
                    Spacer(modifier = Modifier.width(6.dp))
                    Text(
                        text = store.t("stageNewTab"),
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.SemiBold,
                    )
                }

                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(
                        text = store.t("stageTasksSection"),
                        color = p.text,
                        fontSize = PebbleFont.hero,
                        fontWeight = FontWeight.Bold,
                        modifier = Modifier.weight(1f),
                    )
                    TagPill("$totalSubBotItems", p.s1, p.text2)
                }

                if (orderedRipples.isEmpty() && orderedTasks.isEmpty()) {
                    Text(
                        text = store.t("stageSubBotsEmpty"),
                        color = p.mute,
                        fontSize = PebbleFont.body,
                        modifier = Modifier.padding(vertical = 24.dp),
                    )
                }

                if (orderedRipples.isNotEmpty()) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(top = 4.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Text(
                            text = store.t("stageRipplesSection"),
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                            fontWeight = FontWeight.SemiBold,
                            modifier = Modifier.weight(1f),
                        )
                        TagPill("${orderedRipples.size}", p.s1, p.text2)
                    }

                    orderedRipples.forEach { ripple ->
                        val (fg, bg) = rippleStatusColors(ripple.status, p)
                        val memberCount = ripple.members?.size ?: 0
                        val postCount = ripple.postCount ?: 0
                        val meta = listOfNotNull(
                            if (memberCount > 0) store.t("rippleMembersCount", mapOf("n" to memberCount)) else null,
                            if (postCount > 0) store.t("ripplePostsCount", mapOf("n" to postCount)) else null,
                        ).joinToString(" · ")
                        val shape = RoundedCornerShape(16.dp)
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(shape)
                                .background(if (inWideStage) p.s1 else p.card)
                                .border(0.5.dp, p.s2, shape)
                                .clickable { onOpenRipple(ripple) }
                                .padding(horizontal = 16.dp, vertical = 12.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(12.dp),
                        ) {
                            Box(
                                modifier = Modifier
                                    .size(scaledIconDp(34.dp, maxScale = 1.35f))
                                    .clip(RoundedCornerShape(10.dp))
                                    .background(if (inWideStage) p.card else p.s1),
                                contentAlignment = Alignment.Center,
                            ) {
                                Icon(
                                    painter = painterResource(PebbleIcons.Hub),
                                    contentDescription = null,
                                    tint = p.text,
                                    modifier = Modifier.size(scaledIconDp(18.dp, maxScale = 1.35f)),
                                )
                            }
                            Column(
                                modifier = Modifier.weight(1f),
                                verticalArrangement = Arrangement.spacedBy(2.dp),
                            ) {
                                Text(
                                    text = ripple.displayTitle,
                                    color = p.text,
                                    fontSize = PebbleFont.cardTitle,
                                    fontWeight = FontWeight.SemiBold,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                if (meta.isNotEmpty()) {
                                    Text(
                                        text = meta,
                                        color = p.text2,
                                        fontSize = PebbleFont.caption,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                            }
                            TagPill(rippleStatusText(ripple.status, store), bg, fg)
                        }
                    }
                }

                if (orderedTasks.isNotEmpty()) {
                    if (orderedRipples.isNotEmpty()) {
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .padding(top = 6.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Text(
                                text = store.t("stageTasksSection"),
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                                fontWeight = FontWeight.SemiBold,
                                modifier = Modifier.weight(1f),
                            )
                            TagPill("${orderedTasks.size}", p.s1, p.text2)
                        }
                    }

                    orderedTasks.forEach { task ->
                        val (fg, bg) = taskStatusColors(task.status, p)
                        val routing = formatTaskRouting(task.placement, task.deviceId, store.nodes, store::t)
                        val dev = taskDeviceLabel(task.deviceId, store.nodes) ?: store.t("taskDeviceLocal")
                        val meta = listOfNotNull(
                            routing?.summary?.takeIf { it != routing.badgeText } ?: if (routing == null) dev else null,
                            task.harness?.takeIf { it.isNotEmpty() },
                        ).joinToString(" · ")
                        val shape = RoundedCornerShape(16.dp)
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(shape)
                                .background(if (inWideStage) p.s1 else p.card)
                                .border(0.5.dp, p.s2, shape)
                                .clickable { onOpenTask(task) }
                                .padding(horizontal = 16.dp, vertical = 12.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(12.dp),
                        ) {
                            Box(
                                modifier = Modifier
                                    .size(scaledIconDp(34.dp, maxScale = 1.35f))
                                    .clip(RoundedCornerShape(10.dp))
                                    .background(if (inWideStage) p.card else p.s1),
                                contentAlignment = Alignment.Center,
                            ) {
                                Icon(
                                    painter = painterResource(PebbleIcons.List),
                                    contentDescription = null,
                                    tint = p.text,
                                    modifier = Modifier.size(scaledIconDp(18.dp, maxScale = 1.35f)),
                                )
                            }
                            Column(
                                modifier = Modifier.weight(1f),
                                verticalArrangement = Arrangement.spacedBy(3.dp),
                            ) {
                                Text(
                                    text = task.displayTitle,
                                    color = p.text,
                                    fontSize = PebbleFont.cardTitle,
                                    fontWeight = FontWeight.SemiBold,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                if (routing != null || meta.isNotEmpty()) {
                                    Row(
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                                    ) {
                                        if (routing != null) {
                                            CompactRoutingBadge(routing)
                                        }
                                        if (meta.isNotEmpty()) {
                                            Text(
                                                text = meta,
                                                color = p.text2,
                                                fontSize = PebbleFont.caption,
                                                maxLines = 1,
                                                overflow = TextOverflow.Ellipsis,
                                                modifier = Modifier.weight(1f, fill = false),
                                            )
                                        }
                                    }
                                }
                            }
                            TagPill(taskStatusText(task.status, store), bg, fg)
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun StageLauncherCard(
    icon: Int,
    title: String,
    description: String,
    inWideStage: Boolean,
    onClick: () -> Unit,
) {
    val p = LocalPalette.current
    val shape = RoundedCornerShape(16.dp)
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .clip(shape)
            .background(if (inWideStage) p.s1 else p.card)
            .border(0.5.dp, p.s2, shape)
            .clickable(onClick = onClick)
            .padding(horizontal = 16.dp, vertical = 14.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(14.dp),
    ) {
        Box(
            modifier = Modifier
                .size(scaledIconDp(38.dp, maxScale = 1.35f))
                .clip(RoundedCornerShape(10.dp))
                .background(if (inWideStage) p.card else p.s1),
            contentAlignment = Alignment.Center,
        ) {
            Icon(
                painter = painterResource(icon),
                contentDescription = null,
                tint = p.text,
                modifier = Modifier.size(scaledIconDp(20.dp, maxScale = 1.35f)),
            )
        }
        Column(
            modifier = Modifier.weight(1f),
            verticalArrangement = Arrangement.spacedBy(2.dp),
        ) {
            Text(
                text = title,
                color = p.text,
                fontSize = PebbleFont.cardTitle,
                fontWeight = FontWeight.SemiBold,
            )
            Text(
                text = description,
                color = p.text2,
                fontSize = PebbleFont.secondary,
            )
        }
        Icon(
            painter = painterResource(PebbleIcons.ChevronRight),
            contentDescription = null,
            tint = p.mute,
            modifier = Modifier.size(18.dp),
        )
    }
}
