package ai.pebble.android.ui.chat

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.LiveTurn
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.formatClockTime
import ai.pebble.android.data.formatDurationMs
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import kotlinx.coroutines.delay
import java.time.Instant

/**
 * Collapsible live-progress card mirroring the agent reply bubble anatomy:
 * collapsed pill shows the live activity + tool-call count + duration; the
 * expanded body lists tool steps chronologically plus any streamed text.
 * Expand state is keyed via [expandKey] in `store.expandedReplyKeys` so it
 * survives live updates and carries over to the persisted `agent_reply`.
 */
@Composable
internal fun LiveTurnCard(
    store: PebbleStore,
    liveTurn: LiveTurn,
    inSidebar: Boolean,
    expandKey: String = liveTurn.turnId,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val resolvedKey = expandKey.ifEmpty { "live_default" }
    val expanded = store.expandedReplyKeys[resolvedKey] == true
    var nowMs by remember(resolvedKey) { mutableLongStateOf(System.currentTimeMillis()) }
    LaunchedEffect(resolvedKey) {
        while (true) {
            delay(1000L)
            nowMs = System.currentTimeMillis()
        }
    }

    val steps = liveTurn.steps.orEmpty()
    val lastTool = liveTurn.lastTool.orEmpty()
    val metaParts = buildList {
        if (liveTurn.toolCount > 0) {
            add(store.t("msgToolCalls", mapOf("count" to liveTurn.toolCount)))
        }
        val elapsed = if (liveTurn.startedAt > 0L) (nowMs - liveTurn.startedAt).coerceAtLeast(0L) else 0L
        if (elapsed >= 1000L) {
            val dur = formatDurationMs(elapsed.toDouble())
            if (dur.isNotEmpty()) add(store.t("msgDuration", mapOf("dur" to dur)))
        }
    }
    val pillMeta = metaParts.joinToString(" \u00b7 ")

    Column(
        modifier = modifier
            .padding(end = if (inSidebar) 8.dp else 24.dp)
            .widthIn(max = 680.dp)
            .testTag("chat.liveTurn.card"),
        horizontalAlignment = Alignment.Start,
        verticalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        Surface(
            color = p.s1,
            shape = CircleShape,
            modifier = Modifier
                .clip(CircleShape)
                .clickable { store.expandedReplyKeys[resolvedKey] = !expanded }
                .testTag("chat.liveTurn.toggle"),
        ) {
            Row(
                modifier = Modifier.padding(horizontal = 10.dp, vertical = 5.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(5.dp),
            ) {
                CircularProgressIndicator(
                    modifier = Modifier.size(12.dp),
                    strokeWidth = 1.5.dp,
                    color = p.busy,
                )
                Text(
                    text = if (lastTool.isNotEmpty()) {
                        store.t("callingTool", mapOf("tool" to lastTool))
                    } else {
                        store.t("processing")
                    },
                    color = p.text2,
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.Medium,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f, fill = false),
                )
                if (pillMeta.isNotEmpty()) {
                    Text(
                        text = "\u00b7 $pillMeta",
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                Icon(
                    painter = painterResource(if (expanded) PebbleIcons.ExpandMore else PebbleIcons.ChevronRight),
                    contentDescription = store.t(if (expanded) "agentReplyCollapse" else "agentReplyExpand"),
                    tint = p.mute,
                    modifier = Modifier.size(14.dp),
                )
            }
        }

        AnimatedVisibility(visible = expanded) {
            val text = liveTurn.text.orEmpty().trim()
            Surface(
                color = p.s1,
                shape = RoundedCornerShape(16.dp),
            ) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = if (inSidebar) 12.dp else 16.dp, vertical = if (inSidebar) 9.dp else 10.dp),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    if (steps.isNotEmpty()) {
                        Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                            steps.forEach { step ->
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    Canvas(modifier = Modifier.size(6.dp)) {
                                        drawCircle(color = p.busy, radius = size.minDimension / 2f)
                                    }
                                    Text(
                                        text = step.tool.ifEmpty { store.t("processing") },
                                        color = p.text2,
                                        fontSize = PebbleFont.caption,
                                        fontFamily = MonoFont,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                        modifier = Modifier.weight(1f),
                                    )
                                    if (step.createdAt > 0L) {
                                        val ts = formatClockTime(Instant.ofEpochMilli(step.createdAt).toString())
                                        if (ts.isNotEmpty()) {
                                            Text(
                                                text = ts,
                                                color = p.mute,
                                                fontSize = PebbleFont.caption,
                                                fontFamily = MonoFont,
                                            )
                                        }
                                    }
                                }
                            }
                        }
                    }
                    if (text.isNotEmpty()) {
                        MarkdownText(text = text)
                    } else if (steps.isEmpty()) {
                        Text(
                            text = store.t("processing"),
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                        )
                    }
                }
            }
        }
    }
}
