package ai.pebble.android.ui.chat

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.QueuedItem
import ai.pebble.android.ui.theme.BotAccent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import kotlinx.coroutines.launch

private const val MAX_COLLAPSED_QUEUE = 3

@Composable
internal fun QueuedTray(
    store: PebbleStore,
    items: List<QueuedItem>,
    queuedCount: Int,
    queueHeld: Boolean,
    running: Boolean,
    supportsSteer: Boolean,
    pal: BotAccent,
    onResume: (suspend () -> Unit)?,
    onSteerItem: (suspend (Long) -> Unit)?,
    onEditItem: (suspend (Long, String) -> Unit)?,
    onDeleteItem: (suspend (Long) -> Unit)?,
    onError: (String) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    var expanded by remember { mutableStateOf(false) }
    var editingId by remember { mutableStateOf<Long?>(null) }
    var editDraft by remember { mutableStateOf("") }
    var busyId by remember { mutableStateOf<Long?>(null) }
    var resuming by remember { mutableStateOf(false) }

    val count = if (items.isNotEmpty()) items.size else queuedCount
    if (count <= 0 && !queueHeld) return

    if (items.isEmpty()) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Surface(
                color = p.s1,
                shape = CircleShape,
                modifier = Modifier.testTag("chat.composer.queuedPill"),
            ) {
                Row(
                    modifier = Modifier.padding(horizontal = 10.dp, vertical = 4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    Box(
                        modifier = Modifier
                            .size(6.dp)
                            .background(p.busy, CircleShape),
                    )
                    Text(
                        text = store.t("queueCount", mapOf("n" to count)),
                        color = p.text2,
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.Medium,
                        maxLines = 1,
                    )
                }
            }
        }
        return
    }

    val visible = if (expanded) items else items.take(MAX_COLLAPSED_QUEUE)
    val hiddenCount = (items.size - visible.size).coerceAtLeast(0)

    Surface(
        color = p.card,
        shape = RoundedCornerShape(14.dp),
        border = BorderStroke(1.dp, if (queueHeld) p.busy.copy(alpha = 0.45f) else p.s2),
        modifier = Modifier
            .fillMaxWidth()
            .testTag("chat.composer.queueTray"),
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 10.dp, vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                Box(
                    modifier = Modifier
                        .size(6.dp)
                        .background(p.busy, CircleShape),
                )
                Text(
                    text = if (queueHeld) store.t("queuePaused") else store.t("queueCount", mapOf("n" to items.size)),
                    color = p.text2,
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                )
                if (queueHeld && items.isNotEmpty()) {
                    Text(
                        text = "· ${store.t("queueCount", mapOf("n" to items.size))}",
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        maxLines = 1,
                    )
                }
                Spacer(modifier = Modifier.weight(1f))
                if (items.size > MAX_COLLAPSED_QUEUE) {
                    TextButton(
                        onClick = { expanded = !expanded },
                        contentPadding = PaddingValues(horizontal = 6.dp, vertical = 0.dp),
                        modifier = Modifier.heightIn(min = 28.dp),
                    ) {
                        Text(
                            text = if (expanded) store.t("queueCollapse") else store.t("queueShowMore", mapOf("n" to hiddenCount)),
                            color = p.text2,
                            fontSize = PebbleFont.caption,
                        )
                    }
                }
                if (queueHeld && onResume != null) {
                    Button(
                        onClick = {
                            if (resuming) return@Button
                            resuming = true
                            scope.launch {
                                runCatching { onResume() }.onFailure { onError(it.message ?: store.t("sendFailed")) }
                                resuming = false
                            }
                        },
                        enabled = !resuming,
                        contentPadding = PaddingValues(horizontal = 10.dp, vertical = 2.dp),
                        colors = ButtonDefaults.buttonColors(
                            containerColor = pal.accent,
                            contentColor = pal.onAccent,
                        ),
                        modifier = Modifier.heightIn(min = 28.dp),
                    ) {
                        Text(store.t("sendResume"), fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold)
                    }
                }
            }

            visible.forEach { item ->
                val isEditing = editingId == item.id
                val isBusy = busyId == item.id
                val steerLabel = if (running && !supportsSteer) {
                    store.t("sendSteerQueuedFront")
                } else {
                    store.t("queueSteerNow")
                }

                if (isEditing) {
                    Column(
                        modifier = Modifier.fillMaxWidth(),
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        OutlinedTextField(
                            value = editDraft,
                            onValueChange = { editDraft = it },
                            singleLine = true,
                            placeholder = { Text(store.t("queueEditing"), fontSize = PebbleFont.secondary) },
                            modifier = Modifier.fillMaxWidth(),
                        )
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.spacedBy(6.dp, Alignment.End),
                        ) {
                            TextButton(
                                onClick = {
                                    editingId = null
                                    editDraft = ""
                                },
                                enabled = !isBusy,
                            ) {
                                Text(store.t("queueCancelEdit"), fontSize = PebbleFont.caption)
                            }
                            Button(
                                onClick = {
                                    val trimmed = editDraft.trim()
                                    if (trimmed.isEmpty() || onEditItem == null || isBusy) return@Button
                                    busyId = item.id
                                    scope.launch {
                                        runCatching { onEditItem(item.id, trimmed) }
                                            .onSuccess {
                                                editingId = null
                                                editDraft = ""
                                            }
                                            .onFailure { onError(it.message ?: store.t("sendFailed")) }
                                        busyId = null
                                    }
                                },
                                enabled = !isBusy && editDraft.trim().isNotEmpty(),
                                colors = ButtonDefaults.buttonColors(
                                    containerColor = pal.accent,
                                    contentColor = pal.onAccent,
                                ),
                                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                            ) {
                                Text(store.t("queueSaveEdit"), fontSize = PebbleFont.caption)
                            }
                        }
                    }
                } else {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        if (item.mode == "queued_front") {
                            Surface(color = p.s2, shape = CircleShape) {
                                Text(
                                    text = store.t("queueFrontBadge"),
                                    color = p.text,
                                    fontSize = PebbleFont.caption,
                                    fontWeight = FontWeight.SemiBold,
                                    modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp),
                                )
                            }
                        }
                        Text(
                            text = item.text.ifEmpty { "[${item.mediaCount.coerceAtLeast(1)}]" },
                            color = p.text,
                            fontSize = PebbleFont.secondary,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f),
                        )
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            if (onSteerItem != null) {
                                IconButton(
                                    onClick = {
                                        if (isBusy) return@IconButton
                                        busyId = item.id
                                        scope.launch {
                                            runCatching { onSteerItem(item.id) }
                                                .onFailure { onError(it.message ?: store.t("sendFailed")) }
                                            busyId = null
                                        }
                                    },
                                    enabled = !isBusy,
                                ) {
                                    Icon(
                                        painter = painterResource(PebbleIcons.ArrowUpward),
                                        contentDescription = steerLabel,
                                        tint = p.text2,
                                        modifier = Modifier.size(16.dp),
                                    )
                                }
                            }
                            if (onEditItem != null) {
                                IconButton(
                                    onClick = {
                                        editingId = item.id
                                        editDraft = item.text
                                    },
                                    enabled = !isBusy,
                                ) {
                                    Icon(
                                        painter = painterResource(PebbleIcons.Tune),
                                        contentDescription = store.t("queueEdit"),
                                        tint = p.text2,
                                        modifier = Modifier.size(16.dp),
                                    )
                                }
                            }
                            if (onDeleteItem != null) {
                                IconButton(
                                    onClick = {
                                        if (isBusy) return@IconButton
                                        busyId = item.id
                                        scope.launch {
                                            runCatching { onDeleteItem(item.id) }
                                                .onFailure { onError(it.message ?: store.t("sendFailed")) }
                                            busyId = null
                                        }
                                    },
                                    enabled = !isBusy,
                                ) {
                                    Icon(
                                        painter = painterResource(PebbleIcons.Close),
                                        contentDescription = store.t("queueDelete"),
                                        tint = p.text2,
                                        modifier = Modifier.size(16.dp),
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
