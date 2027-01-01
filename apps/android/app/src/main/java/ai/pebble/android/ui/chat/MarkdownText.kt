package ai.pebble.android.ui.chat
import androidx.compose.foundation.layout.heightIn
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.animateColorAsState
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import ai.pebble.android.data.TerminalTarget
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.compositionLocalOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.layout.Layout
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.UriHandler
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.Constraints
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.parseLoopbackHttpLink
import ai.pebble.android.i18n.L
import ai.pebble.android.ui.desktop.PebbleMotion
import ai.pebble.android.ui.desktop.SyntaxHighlighter
import ai.pebble.android.ui.desktop.rememberPebbleReducedMotion
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.PebblePalette
import ai.pebble.android.ui.theme.copyToClipboard
import coil3.compose.SubcomposeAsyncImage
import kotlinx.coroutines.delay
@Composable
fun MarkdownText(
    text: String,
    modifier: Modifier = Modifier,
    color: Color? = null,
    useCache: Boolean = true,
    selectable: Boolean = true,
    isStreaming: Boolean = false,
) {
    val p = LocalPalette.current
    val fg = color ?: p.text
    val langTag = L.lang
    val blocks = remember(text, langTag, useCache) { MarkdownParser.parse(text, useCache = useCache) }
    val closedCount = if (isStreaming) (blocks.size - 1).coerceAtLeast(0) else blocks.size
    val prewarmTrigger = remember(blocks, isStreaming, closedCount) {
        markdownPrewarmTrigger(blocks = blocks, isStreaming = isStreaming, closedCount = closedCount)
    }
    LaunchedEffect(prewarmTrigger, p, fg, langTag) {
        if (closedCount > 0 && prewarmTrigger != null) {
            MarkdownBlockCache.prewarmBlocksAsync(
                blocks = blocks,
                palette = p,
                fg = fg,
                langTag = langTag,
                closedCount = closedCount,
            )
        }
    }
    val parentUriHandler = LocalUriHandler.current
    val fileLinkHandler = LocalMarkdownFileLinkHandler.current
    val loopbackLinkHandler = LocalMarkdownLoopbackLinkHandler.current
    val imagePreviewHandler = LocalMarkdownImagePreviewHandler.current
    val msgCtx = LocalMarkdownMessageContext.current
    val interceptingUriHandler = remember(parentUriHandler, fileLinkHandler, loopbackLinkHandler, imagePreviewHandler, msgCtx) {
        object : UriHandler {
            override fun openUri(uri: String) {
                val imgRef = extractMarkdownImagePreviewUri(uri)
                if (imgRef != null) {
                    if (imagePreviewHandler != null) {
                        imagePreviewHandler.invoke(imgRef.first, imgRef.second)
                    } else if (isSafeUrl(imgRef.first)) {
                        runCatching { parentUriHandler.openUri(imgRef.first) }
                    }
                    return
                }
                if (WorkspaceLinkResolver.classifyHref(uri, allowMailto = true) == MarkdownHrefKind.FILE) {
                    fileLinkHandler?.invoke(uri)
                    return
                }
                if (loopbackLinkHandler != null && parseLoopbackHttpLink(uri) != null) {
                    loopbackLinkHandler.invoke(uri, msgCtx)
                    return
                }
                runCatching { parentUriHandler.openUri(uri) }
            }
        }
    }
    CompositionLocalProvider(LocalUriHandler provides interceptingUriHandler) {
        val content: @Composable () -> Unit = {
            Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                val lastIdx = blocks.lastIndex
                blocks.forEachIndexed { idx, block ->
                    val isStreamingBlock = isStreaming && idx == lastIdx
                    val blockKey = remember(block, idx, isStreamingBlock) {
                        markdownBlockCompositionKey(block, idx, isStreamingBlock)
                    }
                    key(blockKey, idx == 0) {
                        RenderMarkdownBlock(
                            block = block,
                            p = p,
                            fg = fg,
                            isFirst = idx == 0,
                            useCache = useCache || idx < lastIdx,
                            isStreamingBlock = isStreamingBlock,
                        )
                    }
                }
            }
        }
        if (selectable) {
            SelectionContainer(modifier = modifier) {
                content()
            }
        } else {
            Box(modifier = modifier) {
                content()
            }
        }
    }
}
@Composable
private fun RenderMarkdownBlock(
    block: MarkdownBlock,
    p: PebblePalette,
    fg: Color,
    isFirst: Boolean = true,
    useCache: Boolean,
    isStreamingBlock: Boolean = false,
) {
    when (block) {
        is MarkdownBlock.Code -> CodeCard(lang = block.lang, code = block.body, isStreaming = isStreamingBlock)
        is MarkdownBlock.Math -> MathBlockView(expr = block.expr, color = fg)
        is MarkdownBlock.Details -> DetailsBlockView(summary = block.summary, initiallyOpen = block.isOpen) {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                val subLastIdx = block.body.lastIndex
                block.body.forEachIndexed { subIdx, sub ->
                    val isSubStreaming = isStreamingBlock && subIdx == subLastIdx
                    val subKey = remember(sub, subIdx, isSubStreaming) {
                        markdownBlockCompositionKey(sub, subIdx, isSubStreaming)
                    }
                    key(subKey, subIdx == 0) {
                        RenderMarkdownBlock(
                            sub,
                            p,
                            fg,
                            isFirst = subIdx == 0,
                            useCache = useCache || (isStreamingBlock && subIdx < subLastIdx),
                            isStreamingBlock = isSubStreaming,
                        )
                    }
                }
            }
        }
        is MarkdownBlock.Heading -> {
            val size = when (block.level) {
                1 -> PebbleFont.hero
                2 -> PebbleFont.title
                3 -> PebbleFont.cardTitle
                else -> PebbleFont.body
            }
            val headColor = if (block.level >= 5) p.text2 else fg
            val inlineText = remember(block.text, p.dark, headColor, L.lang, useCache) {
                buildInlineMarkdown(block.text, p, headColor, useCache = useCache, alreadySanitized = true)
            }
            Text(
                text = inlineText,
                modifier = if (isFirst) Modifier else Modifier.padding(top = 4.dp),
                fontSize = size,
                lineHeight = size * 1.35f,
                fontWeight = FontWeight.Bold,
                color = headColor,
            )
        }
        is MarkdownBlock.Rule -> {
            HorizontalDivider(
                modifier = Modifier.padding(vertical = 4.dp),
                thickness = 1.dp,
                color = p.s3,
            )
        }
        is MarkdownBlock.Quote -> {
            val quoteText = remember(block.text, p.dark, L.lang, useCache) {
                buildInlineMarkdown(block.text, p, p.text2, useCache = useCache, alreadySanitized = true)
            }
            Row(
                modifier = Modifier.height(IntrinsicSize.Min),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                repeat(block.level.coerceIn(1, 4)) {
                    Box(
                        modifier = Modifier
                            .width(3.dp)
                            .fillMaxHeight()
                            .clip(RoundedCornerShape(2.dp))
                            .background(p.s3),
                    )
                }
                Text(
                    text = quoteText,
                    fontSize = PebbleFont.body,
                    lineHeight = PebbleFont.body * 1.52f,
                    color = p.text2,
                )
            }
        }
        is MarkdownBlock.Table -> TableBlockView(headers = block.headers, aligns = block.aligns, rows = block.rows, fg = fg, useCache = useCache)
        is MarkdownBlock.ListBlock -> {
            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                val lastItemIdx = block.items.lastIndex
                block.items.forEachIndexed { itemIdx, item ->
                    val itemKey: Any = if (isStreamingBlock && itemIdx == lastItemIdx) itemIdx else item
                    key(itemKey) {
                        val topGap = if (itemIdx > 0 && item.indent < block.items[itemIdx - 1].indent) 6.dp else 0.dp
                        Row(
                            modifier = Modifier.padding(start = (item.indent * 16).dp, top = topGap),
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                            verticalAlignment = Alignment.Top,
                        ) {
                            if (item.task) {
                                Icon(
                                    painter = painterResource(if (item.checked) PebbleIcons.CheckBox else PebbleIcons.CheckBoxOutlineBlank),
                                    contentDescription = null,
                                    tint = if (item.checked) p.accent else p.mute,
                                    modifier = Modifier
                                        .padding(top = 3.dp)
                                        .size(16.dp),
                                )
                            } else {
                                Text(
                                    text = item.marker,
                                    fontSize = PebbleFont.body,
                                    lineHeight = PebbleFont.body * 1.52f,
                                    color = p.mute,
                                )
                            }
                            val itemColor = if (item.task && item.checked) p.text2 else fg
                            val itemText = remember(item.text, p.dark, itemColor, L.lang, useCache) {
                                buildInlineMarkdown(item.text, p, itemColor, useCache = useCache, alreadySanitized = true)
                            }
                            Text(
                                text = itemText,
                                fontSize = PebbleFont.body,
                                lineHeight = PebbleFont.body * 1.52f,
                                color = itemColor,
                                textDecoration = if (item.task && item.checked) TextDecoration.LineThrough else null,
                            )
                        }
                    }
                }
            }
        }
        is MarkdownBlock.Footnote -> {
            val fnText = remember(block.text, p.dark, L.lang, useCache) {
                buildInlineMarkdown(block.text, p, p.text2, useCache = useCache, alreadySanitized = true)
            }
            Row(
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                verticalAlignment = Alignment.Top,
            ) {
                Text(
                    text = "[${block.id}]",
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.SemiBold,
                    color = p.mute,
                )
                Text(
                    text = fnText,
                    fontSize = PebbleFont.secondary,
                    lineHeight = PebbleFont.secondary * 1.45f,
                    color = p.text2,
                )
            }
        }
        is MarkdownBlock.ImageBlock -> MarkdownImageView(alt = block.alt, url = block.url)
        is MarkdownBlock.Para -> {
            val paraText = remember(block.text, p.dark, fg, L.lang, useCache) {
                buildInlineMarkdown(block.text, p, fg, useCache = useCache, alreadySanitized = true)
            }
            Text(
                text = paraText,
                fontSize = PebbleFont.body,
                lineHeight = PebbleFont.body * 1.52f,
                color = fg,
            )
        }
    }
}
@Composable
private fun DetailsBlockView(
    summary: String,
    initiallyOpen: Boolean,
    content: @Composable () -> Unit,
) {
    val p = LocalPalette.current
    var expanded by remember(summary, initiallyOpen) { mutableStateOf(initiallyOpen) }
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(12.dp))
            .background(p.s1)
            .padding(horizontal = 12.dp, vertical = 9.dp),
    ) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .heightIn(min = 48.dp)
                .clickable { expanded = !expanded },
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            Icon(
                painter = painterResource(if (expanded) PebbleIcons.KeyboardArrowDown else PebbleIcons.ChevronRight),
                contentDescription = null,
                tint = p.mute,
                modifier = Modifier.size(16.dp),
            )
            Text(
                text = summary,
                color = p.text,
                fontSize = PebbleFont.secondary,
                fontWeight = FontWeight.SemiBold,
            )
        }
        AnimatedVisibility(visible = expanded) {
            Column {
                HorizontalDivider(
                    modifier = Modifier.padding(vertical = 8.dp),
                    thickness = 1.dp,
                    color = p.s2,
                )
                content()
            }
        }
    }
}
private val TABLE_CARD_SHAPE = RoundedCornerShape(12.dp)
@Composable
private fun TableBlockView(
    headers: List<String>,
    aligns: List<TableAlign>,
    rows: List<List<String>>,
    fg: Color,
    useCache: Boolean,
) {
    val p = LocalPalette.current
    val (colCount, allRows) = remember(headers, aligns, rows) {
        val cols = maxOf(headers.size, aligns.size, rows.maxOfOrNull { it.size } ?: 0).coerceAtLeast(1)
        val combined = ArrayList<List<String>>(rows.size + 1).apply {
            add(headers)
            addAll(rows)
        }
        cols to combined
    }
    val cellDividerModifier = remember(p.s2) {
        Modifier.drawBehind {
            val stroke = 1.dp.toPx()
            val x = size.width - stroke / 2f
            drawLine(p.s2, Offset(x, 0f), Offset(x, size.height), strokeWidth = stroke)
        }
    }
    Box(
        modifier = Modifier
            .horizontalScroll(rememberScrollState())
            .clip(TABLE_CARD_SHAPE)
            .border(1.dp, p.s2, TABLE_CARD_SHAPE),
    ) {
        Layout(
            content = {
                allRows.forEachIndexed { rIdx, row ->
                    val isHeader = rIdx == 0
                    for (col in 0 until colCount) {
                        val align = aligns.getOrElse(col) { TableAlign.LEFT }
                        val cellText = row.getOrElse(col) { "" }
                        Box(
                            modifier = Modifier
                                .background(if (isHeader) p.s1 else Color.Transparent)
                                .then(if (col < colCount - 1) cellDividerModifier else Modifier)
                                .padding(horizontal = 10.dp, vertical = 7.dp),
                            contentAlignment = align.boxAlign(),
                        ) {
                            val cellInline = remember(cellText, p.dark, fg, L.lang, useCache) {
                                buildInlineMarkdown(cellText, p, fg, useCache = useCache, alreadySanitized = true)
                            }
                            Text(
                                text = cellInline,
                                fontSize = PebbleFont.secondary,
                                fontWeight = if (isHeader) FontWeight.SemiBold else FontWeight.Normal,
                                color = fg,
                                textAlign = align.textAlign(),
                                modifier = Modifier.widthIn(max = 260.dp),
                            )
                        }
                    }
                    if (rIdx < allRows.lastIndex) {
                        Box(modifier = Modifier.height(1.dp).background(p.s2))
                    }
                }
            },
        ) { measurables, _ ->
            val minCellPx = 48.dp.roundToPx()
            val maxCellPx = 260.dp.roundToPx()
            val minRowPx = 24.dp.roundToPx()
            val divH = 1.dp.roundToPx().coerceAtLeast(1)
            val rowCount = allRows.size
            val colWidths = IntArray(colCount) { minCellPx }
            val stride = colCount + 1
            for (r in 0 until rowCount) {
                val rowBase = r * stride
                for (c in 0 until colCount) {
                    val w = measurables[rowBase + c].maxIntrinsicWidth(Int.MAX_VALUE).coerceIn(minCellPx, maxCellPx)
                    if (w > colWidths[c]) colWidths[c] = w
                }
            }
            var totalW = 0
            for (c in 0 until colCount) totalW += colWidths[c]
            val dividerCount = (rowCount - 1).coerceAtLeast(0)
            val dividerConstraints = Constraints.fixed(totalW, divH)
            val rowHeights = IntArray(rowCount) { minRowPx }
            var totalH = divH * dividerCount
            for (r in 0 until rowCount) {
                val rowBase = r * stride
                for (c in 0 until colCount) {
                    val h = measurables[rowBase + c].minIntrinsicHeight(colWidths[c]).coerceAtLeast(minRowPx)
                    if (h > rowHeights[r]) rowHeights[r] = h
                }
                totalH += rowHeights[r]
            }
            val cellPlaceables = arrayOfNulls<androidx.compose.ui.layout.Placeable>(rowCount * colCount)
            val dividerPlaceables = if (dividerCount > 0) arrayOfNulls<androidx.compose.ui.layout.Placeable>(dividerCount) else null
            for (r in 0 until rowCount) {
                val rowBase = r * stride
                val outBase = r * colCount
                val rowH = rowHeights[r]
                for (c in 0 until colCount) {
                    cellPlaceables[outBase + c] = measurables[rowBase + c].measure(
                        Constraints.fixed(colWidths[c], rowH),
                    )
                }
                if (dividerPlaceables != null && r < dividerCount) {
                    dividerPlaceables[r] = measurables[rowBase + colCount].measure(dividerConstraints)
                }
            }
            layout(totalW, totalH) {
                var y = 0
                for (r in 0 until rowCount) {
                    val outBase = r * colCount
                    var x = 0
                    for (c in 0 until colCount) {
                        cellPlaceables[outBase + c]?.placeRelative(x, y)
                        x += colWidths[c]
                    }
                    y += rowHeights[r]
                    if (dividerPlaceables != null && r < dividerCount) {
                        dividerPlaceables[r]?.placeRelative(0, y)
                        y += divH
                    }
                }
            }
        }
    }
}
@Composable
private fun MarkdownImageView(alt: String, url: String) {
    val p = LocalPalette.current
    val uriHandler = LocalUriHandler.current
    val imagePreviewHandler = LocalMarkdownImagePreviewHandler.current
    val mediaStore = LocalMarkdownMediaStore.current
    val cleanUrl = url.trim()
    val label = if (alt.isEmpty()) L.t("mdImageFallback") else L.t("mdImageFallbackAlt", mapOf("alt" to alt))
    val isAuthMedia = remember(cleanUrl) { cleanUrl.startsWith("/api/media/") && !cleanUrl.contains("..") }
    val safeUrl = remember(cleanUrl) { isSafeUrl(cleanUrl) }
    val clickLabel = L.t("imgPreviewTitle")
    if (isAuthMedia && mediaStore != null) {
        val thumbPath = remember(cleanUrl) {
            val sep = if (cleanUrl.contains("?")) "&" else "?"
            "$cleanUrl${sep}thumb=640"
        }
        AuthMediaImage(
            store = mediaStore,
            path = thumbPath,
            contentScale = ContentScale.Fit,
            modifier = Modifier
                .widthIn(max = 320.dp)
                .heightIn(max = 280.dp)
                .clip(RoundedCornerShape(12.dp))
                .then(
                    if (imagePreviewHandler != null) {
                        Modifier.clickable(
                            role = androidx.compose.ui.semantics.Role.Button,
                            onClickLabel = clickLabel,
                        ) { imagePreviewHandler.invoke(cleanUrl, alt) }
                    } else {
                        Modifier
                    },
                ),
        )
    } else if (safeUrl) {
        SubcomposeAsyncImage(
            model = cleanUrl,
            contentDescription = alt.ifEmpty { L.t("imageAltFallback") },
            contentScale = ContentScale.Fit,
            modifier = Modifier
                .widthIn(max = 320.dp)
                .heightIn(max = 280.dp)
                .clip(RoundedCornerShape(12.dp))
                .then(
                    if (imagePreviewHandler != null) {
                        Modifier.clickable(
                            role = androidx.compose.ui.semantics.Role.Button,
                            onClickLabel = clickLabel,
                        ) { imagePreviewHandler.invoke(cleanUrl, alt) }
                    } else {
                        Modifier
                    },
                ),
            loading = {
                Box(
                    modifier = Modifier
                        .size(width = 180.dp, height = 110.dp)
                        .clip(RoundedCornerShape(12.dp))
                        .background(p.s1),
                    contentAlignment = Alignment.Center,
                ) {
                    CircularProgressIndicator(modifier = Modifier.size(20.dp), strokeWidth = 2.dp, color = p.mute)
                }
            },
            error = {
                Box(
                    modifier = Modifier
                        .heightIn(min = 48.dp)
                        .clip(RoundedCornerShape(8.dp))
                        .background(p.s1)
                        .clickable {
                            if (imagePreviewHandler != null) {
                                imagePreviewHandler.invoke(cleanUrl, alt)
                            } else {
                                runCatching { uriHandler.openUri(cleanUrl) }
                            }
                        }
                        .padding(horizontal = 10.dp, vertical = 5.dp),
                    contentAlignment = Alignment.Center,
                ) {
                    Text(
                        text = label,
                        color = p.accent,
                        fontSize = PebbleFont.secondary,
                    )
                }
            },
        )
    } else {
        Text(
            text = label,
            color = p.text2,
            fontSize = PebbleFont.secondary,
            modifier = Modifier
                .clip(RoundedCornerShape(8.dp))
                .background(p.s1)
                .padding(horizontal = 10.dp, vertical = 5.dp),
        )
    }
}
data class RunCodeBlockHandler(
    val targets: List<TerminalTarget> = emptyList(),
    val onRun: (code: String, target: String?) -> Unit,
) {
    operator fun invoke(code: String, target: String? = null) = onRun(code, target)
}
val LocalRunCodeBlock = compositionLocalOf<RunCodeBlockHandler?> { null }
internal fun isRunnableShellLang(lang: String): Boolean {
    val n = lang.length
    var s = 0
    while (s < n && lang[s].isWhitespace()) s += 1
    var e = s
    while (e < n && !lang[e].isWhitespace()) e += 1
    return when (e - s) {
        2 -> lang.regionMatches(s, "sh", 0, 2, ignoreCase = true)
        3 -> lang.regionMatches(s, "zsh", 0, 3, ignoreCase = true) ||
            lang.regionMatches(s, "cmd", 0, 3, ignoreCase = true)
        4 -> lang.regionMatches(s, "bash", 0, 4, ignoreCase = true) ||
            lang.regionMatches(s, "fish", 0, 4, ignoreCase = true) ||
            lang.regionMatches(s, "pwsh", 0, 4, ignoreCase = true)
        5 -> lang.regionMatches(s, "shell", 0, 5, ignoreCase = true)
        7 -> lang.regionMatches(s, "console", 0, 7, ignoreCase = true)
        10 -> lang.regionMatches(s, "powershell", 0, 10, ignoreCase = true)
        else -> false
    }
}
@Composable
fun CodeCard(
    lang: String,
    code: String,
    modifier: Modifier = Modifier,
    isStreaming: Boolean = false,
) {
    val p = LocalPalette.current
    val reducedMotion = rememberPebbleReducedMotion()
    val context = LocalContext.current
    val onRun = LocalRunCodeBlock.current
    var copied by remember { mutableStateOf(false) }
    val copyColor by animateColorAsState(
        targetValue = if (copied) p.sageInk else p.text2,
        animationSpec = PebbleMotion.fastTween(reducedMotion),
        label = "markdown_code_copy_color",
    )
    LaunchedEffect(copied) {
        if (copied) {
            delay(1500)
            copied = false
        }
    }
    Column(
        modifier = modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(12.dp))
            .background(p.s2.copy(alpha = if (p.dark) 0.6f else 0.7f)),
    ) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 12.dp, vertical = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            Text(
                text = lang.ifEmpty { "code" },
                color = p.mute,
                fontSize = PebbleFont.secondary,
                modifier = Modifier.weight(1f),
            )
            val haptic = LocalHapticFeedback.current
            if (onRun != null && isRunnableShellLang(lang)) {
                val targets = onRun.targets
                if (targets.size > 1) {
                    var menuExpanded by remember { mutableStateOf(false) }
                    Box {
                        Box(
                            modifier = Modifier
                                .heightIn(min = 48.dp)
                                .clip(RoundedCornerShape(6.dp))
                                .clickable {
                                    haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                                    menuExpanded = true
                                }
                                .padding(horizontal = 8.dp),
                            contentAlignment = Alignment.Center,
                        ) {
                            Text(
                                text = L.t("terminalRun"),
                                color = p.text2,
                                fontSize = PebbleFont.secondary,
                                fontWeight = FontWeight.SemiBold,
                            )
                        }
                        DropdownMenu(
                            expanded = menuExpanded,
                            onDismissRequest = { menuExpanded = false },
                        ) {
                            DropdownMenuItem(
                                text = {
                                    Text(
                                        text = L.t("terminalTargetLabel"),
                                        color = p.mute,
                                        fontSize = PebbleFont.caption,
                                        fontWeight = FontWeight.SemiBold,
                                    )
                                },
                                enabled = false,
                                onClick = {},
                            )
                            targets.forEach { item ->
                                val label = if (item.local) "${item.displayName} · ${L.t("terminalTargetLocal")}" else item.displayName
                                DropdownMenuItem(
                                    text = { Text(text = label, fontSize = PebbleFont.secondary) },
                                    onClick = {
                                        menuExpanded = false
                                        haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                                        onRun(code, item.id)
                                    },
                                )
                            }
                        }
                    }
                } else {
                    Box(
                        modifier = Modifier
                            .heightIn(min = 48.dp)
                            .clip(RoundedCornerShape(6.dp))
                            .clickable {
                                haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                                onRun(code, targets.firstOrNull()?.id)
                            }
                            .padding(horizontal = 8.dp),
                        contentAlignment = Alignment.Center,
                    ) {
                        Text(
                            text = L.t("terminalRun"),
                            color = p.text2,
                            fontSize = PebbleFont.secondary,
                            fontWeight = FontWeight.SemiBold,
                        )
                    }
                }
            }
            Box(
                modifier = Modifier
                    .heightIn(min = 48.dp)
                    .clip(RoundedCornerShape(6.dp))
                    .clickable {
                        haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                        copyToClipboard(context, code)
                        copied = true
                    }
                    .padding(horizontal = 8.dp),
                contentAlignment = Alignment.Center,
            ) {
                Text(
                    text = if (copied) L.t("copied") else L.t("copy"),
                    color = copyColor,
                    fontSize = PebbleFont.secondary,
                    fontWeight = FontWeight.SemiBold,
                )
            }
        }
        Box(
            modifier = Modifier
                .fillMaxWidth()
                .horizontalScroll(rememberScrollState())
                .padding(start = 12.dp, end = 12.dp, bottom = 12.dp),
        ) {
            val highlighted = remember(code, lang, p, isStreaming) {
                if (isStreaming) {
                    SyntaxHighlighter.highlightStreamingIncremental(code, lang, p)
                } else {
                    MarkdownBlockCache.getOrComputeCode(lang, code, p)
                }
            }
            Text(
                text = highlighted,
                fontFamily = MonoFont,
                fontSize = PebbleFont.secondary,
                lineHeight = PebbleFont.secondary * 1.4f,
                color = p.text,
            )
        }
    }
}
