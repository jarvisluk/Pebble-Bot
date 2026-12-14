package ai.pebble.android.ui.bots

import ai.pebble.android.data.BotGroup
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.scaledIconDp
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.spring
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.gestures.detectDragGestures
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

@Composable
internal fun BotListPinnedDivider(modifier: Modifier = Modifier) {
    val p = LocalPalette.current
    HorizontalDivider(
        thickness = 1.dp,
        color = p.s2,
        modifier = modifier
            .fillMaxWidth()
            .padding(horizontal = 10.dp, vertical = 5.dp),
    )
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
internal fun BotGroupHeaderRow(
    store: PebbleStore,
    group: BotGroup,
    memberCount: Int,
    hasAttention: Boolean,
    hasUnread: Boolean,
    isDropTarget: Boolean,
    showDragHandle: Boolean,
    onToggle: () -> Unit,
    onRename: () -> Unit,
    onDissolve: () -> Unit,
    onDragStart: () -> Unit,
    onDragDelta: (Float) -> Unit,
    onDragEnd: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    var menuOpen by remember { mutableStateOf(false) }
    val rotation by animateFloatAsState(
        targetValue = if (group.collapsed) 0f else 90f,
        animationSpec = spring(dampingRatio = 0.85f, stiffness = 420f),
        label = "groupChevron",
    )
    val toggleDesc = "${group.name}, ${store.t(if (group.collapsed) "botGroupExpand" else "botGroupCollapse")}"
    val shape = RoundedCornerShape(10.dp)

    Box(modifier = modifier) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .heightIn(min = 48.dp)
                .testTag("bot.group.${group.id}")
                .clip(shape)
                .background(if (isDropTarget) p.sel else Color.Transparent)
                .border(
                    width = if (isDropTarget) 1.5.dp else 0.dp,
                    color = if (isDropTarget) p.accent else Color.Transparent,
                    shape = shape,
                )
                .combinedClickable(
                    onClick = onToggle,
                    onLongClick = { menuOpen = true },
                )
                .semantics { contentDescription = toggleDesc }
                .padding(start = 10.dp, end = if (showDragHandle) 0.dp else 10.dp, top = 4.dp, bottom = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            Icon(
                painter = painterResource(PebbleIcons.ChevronRight),
                contentDescription = null,
                tint = p.mute,
                modifier = Modifier
                    .size(scaledIconDp(16.dp))
                    .rotate(rotation),
            )
            Text(
                text = group.name,
                color = p.text2,
                fontSize = PebbleFont.caption,
                fontWeight = FontWeight.SemiBold,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f, fill = false),
            )
            if (group.collapsed && memberCount > 0) {
                Text(
                    text = memberCount.toString(),
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                    style = TextStyle(fontFeatureSettings = "tnum"),
                    maxLines = 1,
                )
            }
            Box(modifier = Modifier.weight(1f))
            if (group.collapsed) {
                if (hasAttention) {
                    Box(
                        modifier = Modifier
                            .size(7.dp)
                            .clip(CircleShape)
                            .background(p.busy),
                    )
                } else if (hasUnread) {
                    Box(
                        modifier = Modifier
                            .size(7.dp)
                            .clip(CircleShape)
                            .background(p.danger),
                    )
                }
            }
            if (showDragHandle) {
                BotDragHandle(
                    contentDescription = store.t("sortManual"),
                    onDragStart = onDragStart,
                    onDragDelta = onDragDelta,
                    onDragEnd = onDragEnd,
                )
            }
        }

        if (menuOpen) {
            DropdownMenu(
                expanded = true,
                onDismissRequest = { menuOpen = false },
                containerColor = p.card,
            ) {
                DropdownMenuItem(
                    text = { Text(store.t("botGroupRename"), color = p.text) },
                    onClick = {
                        menuOpen = false
                        onRename()
                    },
                )
                DropdownMenuItem(
                    text = { Text(store.t("botGroupDissolve"), color = p.text) },
                    onClick = {
                        menuOpen = false
                        onDissolve()
                    },
                )
            }
        }
    }
}

@Composable
internal fun BotGroupEmptyDropRow(
    hint: String,
    isDropTarget: Boolean,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val shape = RoundedCornerShape(10.dp)
    Box(
        modifier = modifier
            .fillMaxWidth()
            .padding(horizontal = 4.dp, vertical = 2.dp)
            .clip(shape)
            .background(if (isDropTarget) p.sel else Color.Transparent)
            .border(1.dp, if (isDropTarget) p.accent else p.s2, shape)
            .padding(horizontal = 12.dp, vertical = 10.dp),
    ) {
        Text(
            text = hint,
            color = if (isDropTarget) p.text else p.mute,
            fontSize = PebbleFont.caption,
        )
    }
}

@Composable
internal fun BotDragHandle(
    contentDescription: String,
    onDragStart: () -> Unit,
    onDragDelta: (Float) -> Unit,
    onDragEnd: () -> Unit,
) {
    val p = LocalPalette.current
    Box(
        modifier = Modifier
            .size(48.dp)
            .semantics { this.contentDescription = contentDescription }
            .pointerInput(Unit) {
                detectDragGestures(
                    onDragStart = { onDragStart() },
                    onDragEnd = { onDragEnd() },
                    onDragCancel = { onDragEnd() },
                    onDrag = { change, dragAmount ->
                        change.consume()
                        onDragDelta(dragAmount.y)
                    },
                )
            },
        contentAlignment = Alignment.Center,
    ) {
        Icon(
            painter = painterResource(PebbleIcons.SwapVert),
            contentDescription = null,
            tint = p.mute,
            modifier = Modifier.size(scaledIconDp(16.dp)),
        )
    }
}

@Composable
internal fun BotGroupNameDialog(
    title: String,
    placeholder: String,
    initialValue: String,
    confirmLabel: String,
    cancelLabel: String,
    onDismiss: () -> Unit,
    onConfirm: (String) -> Unit,
) {
    val p = LocalPalette.current
    var text by remember(initialValue) { mutableStateOf(initialValue) }
    AlertDialog(
        onDismissRequest = onDismiss,
        containerColor = p.card,
        title = { Text(title, color = p.text, fontSize = PebbleFont.cardTitle, fontWeight = FontWeight.SemiBold) },
        text = {
            OutlinedTextField(
                value = text,
                onValueChange = { text = it },
                placeholder = { Text(placeholder, color = p.mute, fontSize = PebbleFont.secondary) },
                singleLine = true,
                textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body),
                modifier = Modifier.fillMaxWidth(),
            )
        },
        confirmButton = {
            TextButton(
                onClick = { onConfirm(text) },
                enabled = text.trim().isNotEmpty(),
            ) {
                Text(confirmLabel, color = if (text.trim().isNotEmpty()) p.text else p.mute, fontWeight = FontWeight.SemiBold)
            }
        },
        dismissButton = {
            TextButton(onClick = onDismiss) {
                Text(cancelLabel, color = p.text2)
            }
        },
    )
}

@Composable
internal fun BotMoveToGroupDialog(
    store: PebbleStore,
    groups: List<BotGroup>,
    currentGroupId: String?,
    onDismiss: () -> Unit,
    onSelectGroup: (String?) -> Unit,
    onCreateNewGroup: () -> Unit,
) {
    val p = LocalPalette.current
    AlertDialog(
        onDismissRequest = onDismiss,
        containerColor = p.card,
        title = { Text(store.t("botGroupMoveTo"), color = p.text, fontSize = PebbleFont.cardTitle, fontWeight = FontWeight.SemiBold) },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                groups.forEach { group ->
                    val isCurrent = currentGroupId == group.id
                    TextButton(
                        onClick = { onSelectGroup(group.id) },
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.SpaceBetween,
                        ) {
                            Text(group.name, color = p.text, fontSize = PebbleFont.body)
                            if (isCurrent) {
                                Icon(
                                    painter = painterResource(PebbleIcons.Check),
                                    contentDescription = null,
                                    tint = p.accent,
                                    modifier = Modifier.size(scaledIconDp(16.dp)),
                                )
                            }
                        }
                    }
                }
                if (currentGroupId != null) {
                    HorizontalDivider(color = p.s2)
                    TextButton(
                        onClick = { onSelectGroup(null) },
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        Text(store.t("botGroupRemoveFrom"), color = p.text2, fontSize = PebbleFont.body, modifier = Modifier.fillMaxWidth())
                    }
                }
                HorizontalDivider(color = p.s2)
                TextButton(
                    onClick = onCreateNewGroup,
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Text(store.t("botGroupNew"), color = p.text, fontSize = PebbleFont.body, fontWeight = FontWeight.Medium, modifier = Modifier.fillMaxWidth())
                }
            }
        },
        confirmButton = {},
        dismissButton = {
            TextButton(onClick = onDismiss) {
                Text(store.t("cancel"), color = p.text2)
            }
        },
    )
}
