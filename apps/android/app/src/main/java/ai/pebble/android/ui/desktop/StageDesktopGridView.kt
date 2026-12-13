package ai.pebble.android.ui.desktop

import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Icon
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.DesktopTarget
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.TakeoverRequest
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.colorFromHex
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch

@Composable
internal fun StageDesktopGridView(
    store: PebbleStore,
    isActive: Boolean,
    isStarted: Boolean,
    onFocusTarget: (target: String, label: String, botId: String?) -> Unit,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val client = remember { DesktopGridClient() }
    var wakingTarget by remember { mutableStateOf<String?>(null) }
    var splitLayout by remember { mutableStateOf(false) }

    val targets = remember(store.desktopTargets) {
        if (store.desktopTargets.isEmpty()) {
            listOf(DesktopTarget(id = "local", name = store.t("localDesktopName"), local = true, supported = true))
        } else {
            store.desktopTargets
        }
    }

    val onlineIds = remember(targets) {
        targets.filter { it.isOnline && !it.isSleeping }.map { it.id }
    }

    val liveActive = isActive && isStarted

    LaunchedEffect(liveActive, onlineIds, store.baseURL, store.authToken, store.serverInfo) {
        client.sync(
            url = store.makeDesktopGridWsUrl(),
            token = store.authToken,
            targets = onlineIds,
            active = liveActive,
            fps = 2,
            maxDim = 480,
            expectAppPong = store.supports("desktop.v2"),
        )
    }

    LaunchedEffect(liveActive) {
        if (!liveActive) return@LaunchedEffect
        while (isActive) {
            runCatching { store.fetchDesktopDirectory() }
            delay(5000)
        }
    }

    DisposableEffect(Unit) {
        onDispose { client.dispose() }
    }

    BoxWithConstraints(
        modifier = modifier
            .fillMaxSize()
            .background(p.page),
    ) {
        val isWide = maxWidth >= 720.dp
        val columns = if (isWide && targets.size > 1) 2 else 1

        Column(
            modifier = Modifier
                .fillMaxSize()
                .verticalScroll(rememberScrollState())
                .padding(if (isWide) 12.dp else 10.dp),
            verticalArrangement = Arrangement.spacedBy(if (isWide) 10.dp else 8.dp),
        ) {
            if (isWide && targets.size > 1) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.End,
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    SingleChoiceSegmentedButtonRow {
                        SegmentedButton(
                            selected = !splitLayout,
                            onClick = { splitLayout = false },
                            shape = SegmentedButtonDefaults.itemShape(index = 0, count = 2),
                            colors = SegmentedButtonDefaults.colors(
                                activeContainerColor = p.card,
                                activeContentColor = p.text,
                                inactiveContainerColor = p.s1,
                                inactiveContentColor = p.text2,
                            ),
                        ) {
                            Text(
                                text = store.t("stageGridLayout2x2"),
                                fontSize = PebbleFont.caption,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                        SegmentedButton(
                            selected = splitLayout,
                            onClick = { splitLayout = true },
                            shape = SegmentedButtonDefaults.itemShape(index = 1, count = 2),
                            colors = SegmentedButtonDefaults.colors(
                                activeContainerColor = p.card,
                                activeContentColor = p.text,
                                inactiveContainerColor = p.s1,
                                inactiveContentColor = p.text2,
                            ),
                        ) {
                            Text(
                                text = store.t("stageGridLayoutSplit"),
                                fontSize = PebbleFont.caption,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                }
            }

            if (targets.isEmpty()) {
                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(vertical = 48.dp),
                    contentAlignment = Alignment.Center,
                ) {
                    Text(
                        text = store.t("stageGridEmpty"),
                        color = p.mute,
                        fontSize = PebbleFont.body,
                    )
                }
            } else {
                val visibleTargets = if (isWide && splitLayout) targets.take(2) else targets
                val rows = visibleTargets.chunked(columns)
                rows.forEach { rowItems ->
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(if (isWide) 10.dp else 8.dp),
                    ) {
                        rowItems.forEach { target ->
                            val takeover = store.takeovers.firstOrNull { it.target == target.id }
                            DesktopGridTile(
                                store = store,
                                target = target,
                                thumb = client.thumbs[target.id],
                                liveState = client.targetStates[target.id],
                                takeover = takeover,
                                waking = wakingTarget == target.id,
                                onFocus = { onFocusTarget(target.id, target.displayName, takeover?.botId) },
                                onWake = {
                                    wakingTarget = target.id
                                    scope.launch {
                                        runCatching {
                                            store.wakeDesktopTarget(target.id)
                                            store.fetchDesktopDirectory()
                                        }
                                        wakingTarget = null
                                    }
                                },
                                modifier = Modifier.weight(1f),
                            )
                        }
                        if (columns == 2 && rowItems.size == 1) {
                            Box(modifier = Modifier.weight(1f))
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun DesktopGridTile(
    store: PebbleStore,
    target: DesktopTarget,
    thumb: ImageBitmap?,
    liveState: String?,
    takeover: TakeoverRequest?,
    waking: Boolean,
    onFocus: () -> Unit,
    onWake: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val shape = RoundedCornerShape(14.dp)
    val isSleeping = liveState == "frozen" || liveState == "stopped" || target.isSleeping
    val isOffline = !target.isOnline || liveState == "offline"
    val isPermDenied = liveState == "permission_denied"
    val botAccentHex = remember(target.screen?.botId, store.bots) {
        val bid = target.screen?.botId
        if (bid.isNullOrBlank()) null else store.bots.firstOrNull { it.id == bid }?.color
    }
    val dotColor = remember(target, liveState, takeover, botAccentHex, p) {
        when {
            takeover != null || isOffline || isPermDenied -> p.danger
            isSleeping -> p.stageMute
            !botAccentHex.isNullOrBlank() -> colorFromHex(botAccentHex)
            target.screen?.owner == "ai" -> p.sageInk
            else -> p.stageText.copy(alpha = 0.72f)
        }
    }
    val borderColor = if (takeover != null) p.danger else Color.Transparent

    Box(
        modifier = modifier
            .aspectRatio(16f / 9f)
            .clip(shape)
            .background(p.stage)
            .then(
                if (borderColor != Color.Transparent) {
                    Modifier.border(1.5.dp, borderColor, shape)
                } else {
                    Modifier
                }
            )
            .clickable(enabled = !isOffline && !isSleeping, onClick = onFocus),
    ) {
        when {
            thumb != null && !isOffline && !isSleeping && !isPermDenied -> {
                Image(
                    bitmap = thumb,
                    contentDescription = target.displayName,
                    contentScale = ContentScale.Fit,
                    modifier = Modifier.fillMaxSize(),
                )
            }
            isSleeping -> {
                Column(
                    modifier = Modifier
                        .align(Alignment.Center)
                        .padding(12.dp),
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        text = store.t("screenStatusAsleep"),
                        color = p.stageMute,
                        fontSize = PebbleFont.secondary,
                    )
                    Button(
                        onClick = onWake,
                        enabled = !waking,
                        shape = CircleShape,
                        colors = ButtonDefaults.buttonColors(
                            containerColor = p.stageText,
                            contentColor = p.stage,
                        ),
                        contentPadding = PaddingValues(horizontal = 14.dp, vertical = 4.dp),
                    ) {
                        Text(
                            text = if (waking) store.t("screenWaking") else store.t("screenWake"),
                            fontSize = PebbleFont.caption,
                            fontWeight = FontWeight.SemiBold,
                        )
                    }
                }
            }
            isPermDenied -> {
                Text(
                    text = store.t("deskScreenRecordingDenied"),
                    color = p.stageMute,
                    fontSize = PebbleFont.secondary,
                    modifier = Modifier.align(Alignment.Center).padding(horizontal = 12.dp),
                )
            }
            isOffline -> {
                Text(
                    text = store.t("offline"),
                    color = p.stageMute,
                    fontSize = PebbleFont.secondary,
                    modifier = Modifier.align(Alignment.Center),
                )
            }
            else -> {
                Icon(
                    painter = painterResource(PebbleIcons.DesktopWindows),
                    contentDescription = null,
                    tint = p.stageMute.copy(alpha = 0.45f),
                    modifier = Modifier
                        .size(28.dp)
                        .align(Alignment.Center),
                )
            }
        }

        Row(
            modifier = Modifier
                .align(Alignment.BottomStart)
                .padding(10.dp)
                .clip(CircleShape)
                .background(Color.Black.copy(alpha = 0.56f))
                .padding(horizontal = 10.dp, vertical = 5.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            Box(
                modifier = Modifier
                    .size(7.dp)
                    .clip(CircleShape)
                    .background(dotColor),
            )
            Text(
                text = target.displayName,
                color = p.stageText,
                fontSize = PebbleFont.caption,
                fontWeight = FontWeight.Medium,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            if (target.selfControl == true) {
                Text(
                    text = store.t("deskSelfControlTag"),
                    color = p.stageMute,
                    fontSize = PebbleFont.caption,
                    maxLines = 1,
                )
            }
        }

        if (takeover != null) {
            Button(
                onClick = onFocus,
                colors = ButtonDefaults.buttonColors(
                    containerColor = Color.White,
                    contentColor = Color.Black,
                ),
                shape = CircleShape,
                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                modifier = Modifier
                    .align(Alignment.BottomEnd)
                    .padding(10.dp),
            ) {
                Text(
                    text = store.t("screenTakeoverShort"),
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.SemiBold,
                )
            }
        }
    }
}
