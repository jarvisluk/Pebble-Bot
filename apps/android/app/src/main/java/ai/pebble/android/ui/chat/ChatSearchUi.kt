package ai.pebble.android.ui.chat

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.scaleIn
import androidx.compose.animation.scaleOut
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutVertically
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Badge
import androidx.compose.material3.BadgedBox
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.ListItem
import androidx.compose.material3.ListItemDefaults
import androidx.compose.material3.SmallFloatingActionButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextField
import androidx.compose.material3.TextFieldDefaults
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarScrollBehavior
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.formatShortTime
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebblePalette
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.pebbleTopAppBarColors

internal sealed interface ChatSearchStatus {
    data object Idle : ChatSearchStatus
    data object Loading : ChatSearchStatus
    data object Done : ChatSearchStatus
    data object Failed : ChatSearchStatus
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun ChatSearchTopBar(
    store: PebbleStore,
    query: String,
    onQueryChange: (String) -> Unit,
    position: ChatSearchPosition?,
    canStep: Boolean,
    onOlder: () -> Unit,
    onNewer: () -> Unit,
    onSubmit: () -> Unit,
    onFieldFocused: () -> Unit,
    onClose: () -> Unit,
    scrollBehavior: TopAppBarScrollBehavior? = null,
) {
    val p = LocalPalette.current
    val focusRequester = remember { FocusRequester() }
    val keyboardController = LocalSoftwareKeyboardController.current
    LaunchedEffect(Unit) {
        runCatching { focusRequester.requestFocus() }
        keyboardController?.show()
    }
    TopAppBar(
        scrollBehavior = scrollBehavior,
        colors = pebbleTopAppBarColors(containerColor = p.page, scrolledContainerColor = p.card),
        navigationIcon = {
            IconButton(onClick = onClose) {
                Icon(painterResource(PebbleIcons.ArrowBack), contentDescription = store.t("close"), tint = p.text)
            }
        },
        title = {
            TextField(
                value = query,
                onValueChange = onQueryChange,
                singleLine = true,
                placeholder = {
                    Text(
                        store.t("chatSearchPh"),
                        color = p.mute,
                        fontSize = PebbleFont.body,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                },
                trailingIcon = if (query.isNotEmpty()) {
                    {
                        IconButton(onClick = {
                            onQueryChange("")
                            runCatching { focusRequester.requestFocus() }
                        }) {
                            Icon(
                                painterResource(PebbleIcons.Close),
                                contentDescription = store.t("clear"),
                                tint = p.mute,
                            )
                        }
                    }
                } else null,
                textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body),
                keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search),
                keyboardActions = KeyboardActions(onSearch = { onSubmit() }),
                colors = TextFieldDefaults.colors(
                    focusedContainerColor = Color.Transparent,
                    unfocusedContainerColor = Color.Transparent,
                    disabledContainerColor = Color.Transparent,
                    focusedIndicatorColor = Color.Transparent,
                    unfocusedIndicatorColor = Color.Transparent,
                    cursorColor = p.text,
                ),
                modifier = Modifier
                    .fillMaxWidth()
                    .focusRequester(focusRequester)
                    .onFocusChanged { if (it.isFocused) onFieldFocused() }
                    .semantics { contentDescription = store.t("chatSearch") },
            )
        },
        actions = {
            if (position != null) {
                Text(
                    text = position.label,
                    color = p.text2,
                    fontSize = PebbleFont.secondary,
                    maxLines = 1,
                    modifier = Modifier.padding(horizontal = 4.dp),
                )
            }
            IconButton(onClick = onOlder, enabled = canStep) {
                Icon(
                    painterResource(PebbleIcons.ExpandLess),
                    contentDescription = store.t("chatSearchOlder"),
                    tint = if (canStep) p.text else p.mute,
                )
            }
            IconButton(onClick = onNewer, enabled = canStep) {
                Icon(
                    painterResource(PebbleIcons.ExpandMore),
                    contentDescription = store.t("chatSearchNewer"),
                    tint = if (canStep) p.text else p.mute,
                )
            }
        },
    )
}

@Composable
internal fun ChatSearchResults(
    store: PebbleStore,
    botName: String,
    query: String,
    status: ChatSearchStatus,
    hits: List<ChatSearchHit>,
    current: Int,
    onSelect: (Int) -> Unit,
) {
    val p = LocalPalette.current
    Surface(color = p.page, modifier = Modifier.fillMaxSize()) {
        Column(modifier = Modifier.fillMaxSize()) {
            if (status == ChatSearchStatus.Loading) {
                LinearProgressIndicator(modifier = Modifier.fillMaxWidth(), color = p.text2, trackColor = p.s1)
            }
            val message = when {
                status == ChatSearchStatus.Failed -> store.t("chatSearchFailed")
                status == ChatSearchStatus.Done && hits.isEmpty() -> store.t("chatSearchNoResults")
                else -> null
            }
            if (message != null) {
                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(top = 48.dp, start = 24.dp, end = 24.dp),
                    contentAlignment = Alignment.Center,
                ) {
                    Text(message, color = p.mute, fontSize = PebbleFont.body)
                }
            } else {
                val resultsListState = rememberLazyListState()
                LaunchedEffect(query) {
                    if (resultsListState.firstVisibleItemIndex != 0 || resultsListState.firstVisibleItemScrollOffset != 0) {
                        resultsListState.scrollToItem(0)
                    }
                }
                LazyColumn(state = resultsListState, modifier = Modifier.fillMaxSize()) {
                    itemsIndexed(hits, key = { i, h -> "${h.hit.messageId}_$i" }) { i, h ->
                        ChatSearchResultRow(
                            store = store,
                            botName = botName,
                            query = query,
                            hit = h,
                            selected = i == current,
                            onClick = { onSelect(i) },
                        )
                        HorizontalDivider(thickness = 0.5.dp, color = p.s2)
                    }
                }
            }
        }
    }
}

@Composable
private fun ChatSearchResultRow(
    store: PebbleStore,
    botName: String,
    query: String,
    hit: ChatSearchHit,
    selected: Boolean,
    onClick: () -> Unit,
) {
    val p = LocalPalette.current
    val h = hit.hit
    val sender = when {
        h.role == "user" -> store.t("chatSearchYou")
        else -> searchHitPeerId(h)?.let { peer -> store.bots.firstOrNull { it.id == peer }?.displayName ?: peer } ?: botName
    }
    val time = formatShortTime(h.createdAt)
    val excerpt = remember(h.excerpt, query, p) { highlightedExcerpt(h.excerpt.orEmpty(), query, p) }
    ListItem(
        headlineContent = {
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                Text(
                    text = sender,
                    color = p.text,
                    fontSize = PebbleFont.secondary,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f, fill = false),
                )
                if (time.isNotEmpty()) {
                    Text("\u00b7 $time", color = p.mute, fontSize = PebbleFont.caption, maxLines = 1)
                }
            }
        },
        supportingContent = {
            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Text(
                    text = excerpt,
                    color = p.text2,
                    fontSize = PebbleFont.secondary,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
                if (!hit.loaded) {
                    Text(store.t("chatSearchNotLoaded"), color = p.mute, fontSize = PebbleFont.caption, maxLines = 1)
                }
            }
        },
        colors = ListItemDefaults.colors(containerColor = if (selected) p.sel else p.page),
        modifier = Modifier
            .fillMaxWidth()
            .then(if (hit.loaded) Modifier.clickable(onClick = onClick) else Modifier.alpha(0.6f)),
    )
}

private fun highlightedExcerpt(text: String, query: String, p: PebblePalette): AnnotatedString {
    val ranges = highlightRanges(text, query)
    if (ranges.isEmpty()) return AnnotatedString(text)
    return buildAnnotatedString {
        append(text)
        for (r in ranges) {
            addStyle(SpanStyle(color = p.text, fontWeight = FontWeight.SemiBold, background = p.sel), r.first, r.last + 1)
        }
    }
}

@Composable
internal fun JumpToLatestButton(
    store: PebbleStore,
    visible: Boolean,
    count: Int,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
) {
    AnimatedVisibility(
        visible = visible,
        enter = fadeIn() + scaleIn(initialScale = 0.85f) + slideInVertically { it / 2 },
        exit = fadeOut() + scaleOut(targetScale = 0.85f) + slideOutVertically { it / 2 },
        modifier = modifier,
    ) {
        JumpToLatestFab(store = store, count = count, onClick = onClick)
    }
}

@Composable
private fun JumpToLatestFab(
    store: PebbleStore,
    count: Int,
    onClick: () -> Unit,
) {
    val p = LocalPalette.current
    val label = if (count > 0) store.t("jumpToLatestNew", mapOf("count" to count)) else store.t("jumpToLatest")
    BadgedBox(
        modifier = Modifier.padding(top = 6.dp, end = 6.dp),
        badge = {
            if (count > 0) {
                Badge(containerColor = p.danger, contentColor = Color.White) {
                    Text(jumpBadgeLabel(count), fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold)
                }
            }
        },
    ) {
        SmallFloatingActionButton(
            onClick = onClick,
            containerColor = p.card,
            contentColor = p.text,
            modifier = Modifier.semantics { contentDescription = label },
        ) {
            Icon(painterResource(PebbleIcons.ArrowDownward), contentDescription = null)
        }
    }
}
